// wx/metarmonth.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mmp/vice/util"

	"github.com/vmihailenco/msgpack/v5"
)

// METARRecord is a METAR as it is stored: when it was reported and its text.
type METARRecord struct {
	Time time.Time
	Raw  string
}

// METARMonthPath returns the path, under the weather data, of the file that
// holds the reports from the month that t falls in.
func METARMonthPath(t time.Time) string {
	return path.Join("metar", t.UTC().Format("2006-01")+".msgpack")
}

// METARMonth holds a month of reports from a set of stations. Each station's
// reports are compressed on their own, so that a reader decodes only the
// stations it wants. Only their text is kept: everything that vice reads from
// a report comes from it. Within a station, the groups that change from one
// report to the next are gathered into columns, and the numeric ones are
// stored as the change from the report before, which roughly halves what they
// compress to. A METARMonth is safe for concurrent use.
type METARMonth struct {
	mu    sync.Mutex
	blobs map[string][]byte
}

func NewMETARMonth() *METARMonth {
	return &METARMonth{blobs: make(map[string][]byte)}
}

// metarMonthStation is how a station's reports are written in a month's file.
type metarMonthStation struct {
	Station string
	Blob    []byte
}

// ReadMETARMonth reads a month's reports as Write writes them.
func ReadMETARMonth(r io.Reader) (*METARMonth, error) {
	var stations []metarMonthStation
	if err := msgpack.NewDecoder(r).Decode(&stations); err != nil {
		return nil, err
	}
	m := NewMETARMonth()
	for _, s := range stations {
		m.blobs[s.Station] = s.Blob
	}
	return m, nil
}

// Write writes the month's reports. The same reports always give the same
// bytes.
func (m *METARMonth) Write(w io.Writer) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	stations := make([]metarMonthStation, 0, len(m.blobs))
	for _, st := range util.SortedMapKeys(m.blobs) {
		stations = append(stations, metarMonthStation{Station: st, Blob: m.blobs[st]})
	}
	return msgpack.NewEncoder(w).Encode(stations)
}

// Stations returns the stations that the month has reports from, sorted.
func (m *METARMonth) Stations() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return util.SortedMapKeys(m.blobs)
}

func (m *METARMonth) Has(station string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.blobs[station]
	return ok
}

func (m *METARMonth) Remove(station string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blobs, station)
}

// Records returns the station's reports in time order, or none if the month
// has none from it.
func (m *METARMonth) Records(station string) ([]METARRecord, error) {
	m.mu.Lock()
	b, ok := m.blobs[station]
	m.mu.Unlock()
	if !ok {
		return nil, nil
	}
	return decodeMETARBlob(station, b)
}

// SetRecords replaces the station's reports with records, which must be in
// time order and must not include a newline or NUL in their text.
func (m *METARMonth) SetRecords(station string, records []METARRecord) error {
	if len(records) == 0 {
		m.Remove(station)
		return nil
	}

	b, err := encodeMETARBlob(station, records)
	if err != nil {
		return fmt.Errorf("%s: %w", station, err)
	}
	// The encoding is meant to give back exactly what it was given; check.
	check, err := decodeMETARBlob(station, b)
	if err != nil {
		return fmt.Errorf("%s: %w", station, err)
	}
	if !slices.EqualFunc(records, check, func(a, b METARRecord) bool { return a.Time.Equal(b.Time) && a.Raw == b.Raw }) {
		return fmt.Errorf("%s: reports changed in encoding", station)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.blobs[station] = b
	return nil
}

// Subset returns the month's reports from the given stations.
func (m *METARMonth) Subset(stations []string) *METARMonth {
	m.mu.Lock()
	defer m.mu.Unlock()

	s := NewMETARMonth()
	for _, st := range stations {
		if b, ok := m.blobs[st]; ok {
			s.blobs[st] = b
		}
	}
	return s
}

// Alias gives alias the reports of station, as they would read if they had
// been made at alias.
func (m *METARMonth) Alias(alias, station string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b, ok := m.blobs[station]; ok {
		m.blobs[alias] = b
	}
}

///////////////////////////////////////////////////////////////////////////
// Encoding a station's reports

// Each token of a report is of a kind, given by a byte in the report's shape.
// A token that is the same in every report it appears in is given by its
// kind alone. The other kinds have a column of their own, which holds each
// token as written or, for the numeric ones, as the change from the token of
// the same kind in the report before.
var metarFixedTokens = map[string]byte{
	"METAR": 'M', "SPECI": 'S', "RMK": 'K', "AUTO": 'u', "COR": 'c', "AO1": '1', "AO2": '2', "$": '$',
	"NOSPECI": 'n', "CLR": 'L',
}

// metarFixedKinds gives the token of each fixed kind, indexed by kind.
var metarFixedKinds = func() (k [256]string) {
	for tok, kind := range metarFixedTokens {
		k[kind] = tok
	}
	return
}()

// metarStationToken is the kind of a token that is the station's identifier.
const metarStationToken = 'I'

// metarColumns are the kinds that have a column, in the order the columns
// are written.
const metarColumns = "ZtAPTWvVRCwx?"

const metarOtherToken = '?' // anything that is none of the other kinds

// metarDeltaKind is a numeric kind of token, stored as the change in its
// values from the token of its kind in the report before.
type metarDeltaKind struct {
	n int // how many values a token has: one or two
	// parse returns the token's values, or false if it isn't of the kind.
	parse func(tok string) ([2]int, bool)
	// format appends the token with the given values to b.
	format func(b []byte, v [2]int) []byte
}

var metarDeltaKinds = map[byte]metarDeltaKind{
	// The day, hour, and minute that the report was taken, as minutes.
	'Z': {
		n: 1,
		parse: func(tok string) ([2]int, bool) {
			if len(tok) != 7 || tok[6] != 'Z' || !allDigits(tok[:6]) {
				return [2]int{}, false
			}
			return [2]int{atoi(tok[:2])*1440 + atoi(tok[2:4])*60 + atoi(tok[4:6])}, true
		},
		format: func(b []byte, v [2]int) []byte {
			b = appendPadded(b, v[0]/1440, 2)
			b = appendPadded(b, v[0]%1440/60, 2)
			b = appendPadded(b, v[0]%60, 2)
			return append(b, 'Z')
		},
	},
	// The temperature and dewpoint in whole degrees: 25/18, M02/M05.
	't': {
		n: 2,
		parse: func(tok string) ([2]int, bool) {
			temp, dew, ok := strings.Cut(tok, "/")
			t, tok1 := metarWholeCelsius(temp)
			d, tok2 := metarWholeCelsius(dew)
			if !ok || !tok1 || !tok2 {
				return [2]int{}, false
			}
			return [2]int{int(t), int(d)}, true
		},
		format: func(b []byte, v [2]int) []byte {
			b = appendMETARCelsius(b, v[0])
			b = append(b, '/')
			return appendMETARCelsius(b, v[1])
		},
	},
	// The altimeter setting in hundredths of an inch of mercury: A3012.
	'A': {
		n: 1,
		parse: func(tok string) ([2]int, bool) {
			if len(tok) != 5 || tok[0] != 'A' || !allDigits(tok[1:]) {
				return [2]int{}, false
			}
			return [2]int{atoi(tok[1:])}, true
		},
		format: func(b []byte, v [2]int) []byte { return appendPadded(append(b, 'A'), v[0], 4) },
	},
	// The sea level pressure's last three digits, in tenths of a hectopascal:
	// SLP132.
	'P': {
		n: 1,
		parse: func(tok string) ([2]int, bool) {
			if len(tok) != 6 || !strings.HasPrefix(tok, "SLP") || !allDigits(tok[3:]) {
				return [2]int{}, false
			}
			return [2]int{atoi(tok[3:])}, true
		},
		format: func(b []byte, v [2]int) []byte { return appendPadded(append(b, "SLP"...), v[0], 3) },
	},
	// The temperature and dewpoint in tenths, a leading 1 marking a negative
	// one: T01500122 is 15.0 and 12.2 degrees.
	'T': {
		n: 2,
		parse: func(tok string) ([2]int, bool) {
			if len(tok) != 9 || tok[0] != 'T' || !allDigits(tok[1:]) {
				return [2]int{}, false
			}
			return [2]int{metarTenths(tok[1:5]), metarTenths(tok[5:9])}, true
		},
		format: func(b []byte, v [2]int) []byte {
			b = appendMETARTenths(append(b, 'T'), v[0])
			return appendMETARTenths(b, v[1])
		},
	},
}

// metarDeltaKindOf gives each numeric kind, indexed by kind, for decoding.
var metarDeltaKindOf = func() (k [256]*metarDeltaKind) {
	for kind, dk := range metarDeltaKinds {
		k[kind] = &dk
	}
	return
}()

// The kinds whose tokens are stored as written, with the patterns that match
// them, in the order they're tried.
var metarLiteralKinds = []struct {
	kind byte
	re   *regexp.Regexp
}{
	{'W', regexp.MustCompile(`^(\d{3}|VRB)\d{2,3}(G\d{2,3})?KT$`)},
	{'v', regexp.MustCompile(`^\d{3}V\d{3}$`)},
	{'V', regexp.MustCompile(`^[MP]?\d+(/\d+)?SM$`)},
	{'R', regexp.MustCompile(`^R\d{2}[LCR]?/`)},
	{'C', regexp.MustCompile(`^((FEW|SCT|BKN|OVC|VV)\d{3}(CB|TCU)?|SKC)$`)},
	{'x', regexp.MustCompile(`^([124567]\d{4}|4\d{8}|P\d{4})$`)},
	{'w', regexp.MustCompile(`^[-+]?(VC)?(MI|PR|BC|DR|BL|SH|TS|FZ)?(DZ|RA|SN|SG|IC|PL|GR|GS|UP|BR|FG|FU|VA|DU|SA|HZ|PY|PO|SQ|FC|SS|DS)+$`)},
}

// appendPadded appends v, which is not negative, with at least width digits.
func appendPadded(b []byte, v, width int) []byte {
	for d := 10; width > 1; width-- {
		if v < d {
			b = append(b, '0')
		}
		d *= 10
	}
	return strconv.AppendInt(b, int64(v), 10)
}

func appendMETARCelsius(b []byte, t int) []byte {
	if t < 0 {
		return appendPadded(append(b, 'M'), -t, 2)
	}
	return appendPadded(b, t, 2)
}

// metarTenths reads a T group temperature, such as 1056 for -5.6 degrees, as
// tenths of a degree.
func metarTenths(s string) int {
	return util.Select(s[0] == '1', -1, 1) * atoi(s[1:])
}

func appendMETARTenths(b []byte, t int) []byte {
	if t < 0 {
		return appendPadded(append(b, '1'), -t, 3)
	}
	return appendPadded(append(b, '0'), t, 3)
}

// encodeMETARBlob encodes a station's reports: the shape of each report, its
// time, and then the columns, each a list of lines, separated by NULs and
// compressed. A token of a numeric kind that its formatting wouldn't write the
// same way, such as M00/M00, is stored with the other tokens.
func encodeMETARBlob(station string, records []METARRecord) ([]byte, error) {
	var shapes, times []string
	columns := make(map[byte][]string)
	prev := make(map[byte][2]int)
	var prevTime int64

	for i, r := range records {
		if strings.ContainsAny(r.Raw, "\n\x00") {
			return nil, fmt.Errorf("%q: newline or NUL in report", r.Raw)
		}
		if i > 0 && r.Time.Before(records[i-1].Time) {
			return nil, errors.New("reports out of time order")
		}
		t := r.Time.Unix()
		times = append(times, strconv.FormatInt(t-prevTime, 10))
		prevTime = t

		var shape []byte
		for tok := range strings.SplitSeq(r.Raw, " ") {
			if k, ok := metarFixedTokens[tok]; ok {
				shape = append(shape, k)
				continue
			}
			if tok == station {
				shape = append(shape, metarStationToken)
				continue
			}
			kind, value := classifyMETARToken(tok, prev)
			shape = append(shape, kind)
			columns[kind] = append(columns[kind], value)
		}
		shapes = append(shapes, string(shape))
	}

	parts := []string{strings.Join(shapes, "\n"), strings.Join(times, "\n")}
	for _, kind := range []byte(metarColumns) {
		parts = append(parts, strings.Join(columns[kind], "\n"))
	}

	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(fw, strings.Join(parts, "\x00")); err != nil {
		return nil, err
	}
	if err := fw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// classifyMETARToken returns the kind of tok and what its column holds for
// it, updating prev, the values of the numeric kinds in the report before.
func classifyMETARToken(tok string, prev map[byte][2]int) (byte, string) {
	for _, kind := range []byte("ZtAPT") {
		dk := metarDeltaKinds[kind]
		v, ok := dk.parse(tok)
		if !ok || string(dk.format(nil, v)) != tok {
			continue
		}
		p := prev[kind]
		delta := strconv.Itoa(v[0] - p[0])
		if dk.n == 2 {
			delta += "," + strconv.Itoa(v[1]-p[1])
		}
		prev[kind] = v
		return kind, delta
	}

	for _, lk := range metarLiteralKinds {
		if lk.re.MatchString(tok) {
			return lk.kind, tok
		}
	}
	return metarOtherToken, tok
}

// decodeMETARBlob decodes the reports that encodeMETARBlob encoded.
func decodeMETARBlob(station string, b []byte) ([]METARRecord, error) {
	fr := flate.NewReader(bytes.NewReader(b))
	defer fr.Close()
	payload, err := io.ReadAll(fr)
	if err != nil {
		return nil, err
	}

	parts := strings.Split(string(payload), "\x00")
	if len(parts) != 2+len(metarColumns) {
		return nil, fmt.Errorf("%d parts in encoded reports, expected %d", len(parts), 2+len(metarColumns))
	}
	shapes := strings.Split(parts[0], "\n")
	times := strings.Split(parts[1], "\n")
	if len(shapes) != len(times) {
		return nil, fmt.Errorf("%d shapes but %d times", len(shapes), len(times))
	}
	var columns [256][]string
	for i, kind := range []byte(metarColumns) {
		columns[kind] = strings.Split(parts[2+i], "\n")
	}

	var next [256]int // the next unused line of each column
	var prev [256][2]int
	var t int64

	records := make([]METARRecord, len(shapes))
	var buf []byte
	for i, shape := range shapes {
		dt, err := strconv.ParseInt(times[i], 10, 64)
		if err != nil {
			return nil, err
		}
		t += dt

		buf = buf[:0]
		for j, kind := range []byte(shape) {
			if j > 0 {
				buf = append(buf, ' ')
			}
			if tok := metarFixedKinds[kind]; tok != "" {
				buf = append(buf, tok...)
				continue
			}
			if kind == metarStationToken {
				buf = append(buf, station...)
				continue
			}

			col := columns[kind]
			if next[kind] >= len(col) {
				return nil, fmt.Errorf("column %c runs out", kind)
			}
			value := col[next[kind]]
			next[kind]++

			dk := metarDeltaKindOf[kind]
			if dk == nil {
				buf = append(buf, value...)
				continue
			}
			v := prev[kind]
			first, second, _ := strings.Cut(value, ",")
			d0, err := strconv.Atoi(first)
			if err != nil {
				return nil, err
			}
			v[0] += d0
			if dk.n == 2 {
				d1, err := strconv.Atoi(second)
				if err != nil {
					return nil, err
				}
				v[1] += d1
			}
			prev[kind] = v
			buf = dk.format(buf, v)
		}
		records[i] = METARRecord{Time: time.Unix(t, 0).UTC(), Raw: string(buf)}
	}
	return records, nil
}
