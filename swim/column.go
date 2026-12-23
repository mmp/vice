// swim/column.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package swim

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// A file holds these streams, each compressed separately:
//
//   - the number of records of each subject
//   - for each column, the encoded values of the first subject's records,
//     then of the second's, and so on
//   - for each column of text, its distinct strings
//
// The first two columns are special. One is the shape of each record: its
// elements and the columns of its values, without the values. The other is
// the number of repetitions of each run of elements that the shape holds once.

// valueKind is how a column stores its values.
type valueKind uint8

const (
	textKind   valueKind = iota
	numberKind           // a decimal number times 10^scale
	timeKind             // seconds from the Unix epoch, times 10^scale
	numKinds
)

// field is one path that has values. A path whose values are pairs of numbers
// has a field for each part.
type field struct {
	id         int32
	node       *node
	part       int
	ref, clock *field // for predictor

	// How many values so far looked like numbers or times, and how many didn't.
	numbers, texts int
	columns        [numKinds]*column // the ones in use, by kind

	second *field // for the second part of a pair

	// The column with the field's values in a record. They can be used to
	// predict the values of the fields after it in the same record only.
	known       *column
	knownRecord int64
}

func (f *field) setKnown(c *column, record int64) { f.known, f.knownRecord = c, record }

// valuesIn returns the column with the field's values in the current record,
// if it is before the point that the encoder or decoder has reached.
func (f *field) valuesIn(record int64) (*column, bool) {
	if f == nil || f.known == nil || f.knownRecord != record {
		return nil, false
	}
	return f.known, true
}

// column is a sequence of values with one representation. The encoder picks a
// value's column by how the value is written: a field gets a new column when
// a value has more decimal places than the ones before it, and when it
// repeats within a record for the first time.
type column struct {
	id    int32
	field *field
	kind  valueKind
	scale int
	list  bool // for records where the field has several values

	repeated *column // the same column for lists

	// The values in the current record.
	record  int64
	numbers []int64
	texts   []string

	strings []string // distinct texts
	index   map[string]uint32
}

// A token of a column that isn't a list is 0 if the value is as predicted, and
// then the number of consecutive times that this was so. Otherwise, for
// numbers and times it is the zigzag encoding of the difference from the
// prediction. For texts it is one more than the index of the string, or two
// more if the field has a reference, in which case 0 stands for the
// reference's text and sameText for the subject's last text.
const sameText = 1

// The values of a list in a record start with one of these.
const (
	listUnchanged   = iota // followed by the number of consecutive times
	listValues             // each number is relative to the one before it
	listOfReference        // the same values as the field's reference has
)

// begin prepares the column for a new record's values.
func (c *column) begin(record int64) {
	if c.record != record {
		c.record = record
		c.numbers, c.texts = c.numbers[:0], c.texts[:0]
	}
}

// reference returns the reference column's values in this record, if they
// are stored in the same way as c's.
func (c *column) reference(record int64) (*column, bool) {
	r, ok := c.field.ref.valuesIn(record)
	return r, ok && r.kind == c.kind && r.scale == c.scale && r.list == c.list
}

// now returns the time in milliseconds from the field's clock.
func (c *column) now(record int64) (int64, bool) {
	t, ok := c.field.clock.valuesIn(record)
	if !ok || t.kind != timeKind || t.list {
		return 0, false
	}
	return t.numbers[0] * pow10[3-t.scale], true
}

// initial returns the value that a subject's first one is relative to.
func (c *column) initial(base int64) int64 {
	if c.kind == timeKind {
		return base * pow10[c.scale]
	}
	return 0
}

// predict returns the expected value, given the subject's previous one.
func (c *column) predict(prev int64, r *rate, record int64) int64 {
	if ref, ok := c.reference(record); ok {
		return ref.numbers[0]
	}
	if now, ok := c.now(record); ok {
		return r.predict(prev, now)
	}
	return prev
}

// update tells the rate about a new value, if the column uses one.
func (c *column) update(prev, v int64, r *rate, record int64) {
	if now, ok := c.now(record); ok {
		r.update(prev, v, now)
	}
}

// rate predicts a value that changes steadily. It is in integers so that the
// decoder's predictions are the same as the encoder's on every CPU.
type rate struct {
	time  int64 // of the last value, in ms
	perMS int64 // change per ms, times 2^20
	n     int32
}

// maxRateGap is the longest time in ms to extrapolate over.
const maxRateGap = 60000

func (r *rate) predict(prev, now int64) int64 {
	if dt := now - r.time; r.n >= 2 && dt > 0 && dt < maxRateGap {
		return prev + (r.perMS*dt+1<<19)>>20
	}
	return prev
}

func (r *rate) update(prev, v, now int64) {
	if dt := now - r.time; r.n > 0 && dt > 0 {
		r.perMS = ((v - prev) << 20) / dt
	}
	r.time = now
	r.n++
}

func zigzag(v int64) uint64   { return uint64(v<<1) ^ uint64(v>>63) }
func unzigzag(u uint64) int64 { return int64(u>>1) ^ -int64(u&1) }

// The shape of a record is a sequence of these, with their operands.
const (
	shapeStart      = iota // the start of an element: its node
	shapeEnd               // the end of an element
	shapeValue             // a value: its column
	shapePair              // a value that is a pair: the separator and both columns
	shapeSignedPair        // the same, with a sign on positive numbers too
	shapeRepeat            // the last element is repeated; see countsColumn
)

const (
	shapeColumn = iota
	countsColumn
)

const maxDecimals = 9

var pow10 = [maxDecimals + 1]int64{1, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9}

// parseNumber parses a decimal number. The number of decimals does not count
// trailing zeros. It rejects numbers that would lose anything else when they
// are formatted again, such as leading zeros.
func parseNumber(s string) (mantissa int64, decimals int, ok bool) {
	digits, negative := strings.CutPrefix(s, "-")
	if digits == "" || len(digits) > 17 || digits[0] < '0' || digits[0] > '9' {
		return 0, 0, false
	}
	if digits[0] == '0' && len(digits) > 1 && digits[1] != '.' {
		return 0, 0, false
	}
	point := -1
	for i := range len(digits) {
		ch := digits[i]
		if ch == '.' && point < 0 && i+1 < len(digits) {
			point = i
			continue
		}
		if ch < '0' || ch > '9' {
			return 0, 0, false
		}
		mantissa = mantissa*10 + int64(ch-'0')
	}
	if point >= 0 {
		decimals = len(digits) - point - 1
	}
	for decimals > 0 && mantissa%10 == 0 {
		mantissa /= 10
		decimals--
	}
	if decimals > maxDecimals || mantissa > math.MaxInt64/pow10[maxDecimals-decimals] {
		return 0, 0, false
	}
	if negative {
		mantissa = -mantissa
	}
	return mantissa, decimals, true
}

func formatNumber(v int64, scale int) string {
	for scale > 0 && v%10 == 0 {
		v /= 10
		scale--
	}
	if scale == 0 {
		return strconv.FormatInt(v, 10)
	}
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	s := strconv.FormatInt(v, 10)
	if n := scale + 1 - len(s); n > 0 {
		s = strings.Repeat("0", n) + s
	}
	return sign + s[:len(s)-scale] + "." + s[len(s)-scale:]
}

const (
	secondsLayout = "2006-01-02T15:04:05Z"
	millisLayout  = "2006-01-02T15:04:05.000Z"
)

// timeParser parses UTC times. It remembers the dates that it has seen, since
// there are few of them.
type timeParser struct {
	dates map[string]int64
}

func (p *timeParser) parse(s string) (t int64, scale int, ok bool) {
	if (len(s) != len(secondsLayout) && len(s) != len(millisLayout)) || s[10] != 'T' || s[len(s)-1] != 'Z' {
		return 0, 0, false
	}
	day, ok := p.dates[s[:10]]
	if !ok {
		d, err := time.Parse(time.DateOnly, s[:10])
		if err != nil {
			return 0, 0, false
		}
		day = d.Unix()
		p.dates[strings.Clone(s[:10])] = day
	}
	h, ok0 := twoDigits(s[11:13], 24)
	m, ok1 := twoDigits(s[14:16], 60)
	sec, ok2 := twoDigits(s[17:19], 60)
	if !ok0 || !ok1 || !ok2 || s[13] != ':' || s[16] != ':' {
		return 0, 0, false
	}
	t = day + h*3600 + m*60 + sec
	if len(s) == len(secondsLayout) {
		return t, 0, true
	}
	tens, ok0 := twoDigits(s[20:22], 100)
	ms, ok1 := twoDigits("0"+s[22:23], 10)
	return t*1000 + tens*10 + ms, 3, ok0 && ok1 && s[19] == '.'
}

func twoDigits(s string, limit int64) (int64, bool) {
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, false
	}
	v := int64(s[0]-'0')*10 + int64(s[1]-'0')
	return v, v < limit
}

func formatTime(v int64, scale int) string {
	if scale == 0 {
		return time.Unix(v, 0).UTC().Format(secondsLayout)
	}
	return time.UnixMilli(v).UTC().Format(millisLayout)
}

// pair is a value such as "42.7 -85.4" or "+121/-76".
type pair struct {
	first, second string // without plus signs
	separator     byte
	signed        bool // both have signs, even if they are positive
}

func splitPair(s string) (pair, bool) {
	i := strings.IndexAny(s, " /")
	if i <= 0 || i > 20 || i+1 == len(s) {
		return pair{}, false
	}
	p := pair{first: s[:i], second: s[i+1:], separator: s[i]}
	isSign := func(ch byte) bool { return ch == '+' || ch == '-' }
	if isSign(p.first[0]) && isSign(p.second[0]) {
		p.signed = true
		p.first, p.second = strings.TrimPrefix(p.first, "+"), strings.TrimPrefix(p.second, "+")
	}
	return p, true
}
