// swim/decode.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package swim

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"strings"

	"github.com/vmihailenco/msgpack/v5"
)

// EventKind says what an Event is.
type EventKind uint8

const (
	StartElement EventKind = iota
	EndElement
	Value // the text of the enclosing element, or an attribute
)

// Event is one step through the XML of a decoded record. Paths have the names
// of the elements from the root, separated by slashes, without namespaces. An
// element with an xsi:type has it after a colon, and an attribute has an "@".
type Event struct {
	Kind EventKind
	Path string
	Text string
}

// Record is one record from a file. Texts are the same as in the message,
// with these exceptions: numbers don't have trailing zeros after the decimal
// point, a zero may have the other sign, and a time in whole seconds may have
// ".000" added.
type Record struct {
	// Subject identifies the aircraft or other subject of the record in the
	// file. The records of a subject are consecutive and in order.
	Subject int
	// Events are valid until the callback returns.
	Events []Event
}

// Decode calls f with each record of a file. It stops at the first error that
// f returns.
func Decode(data []byte, f func(Record) error) error {
	d, err := newDecoder(data)
	if err != nil {
		return err
	}
	for subj := 0; len(d.counts.b) > 0; subj++ {
		for _, c := range d.columns {
			c.decoderState = decoderState{prev: c.initial(d.base)}
		}
		for range d.counts.uvarint() {
			if err := f(Record{Subject: subj, Events: d.record()}); err != nil {
				return err
			}
		}
	}
	return nil
}

type decoder struct {
	base    int64
	paths   []string
	columns []*decoderColumn
	counts  reader // the number of records of each subject
	shapes  map[string][]shapeElement

	n      int64 // the number of the current record
	events []Event
	next   []*decoderColumn // columns with values in this record
}

type decoderColumn struct {
	column
	path     string
	stream   reader
	repeated *decoderColumn

	decoderState

	count int // of values in this record
	taken int // of those, how many are in the events
}

// decoderState is a column's state for the current subject.
type decoderState struct {
	prev        int64
	run         uint64
	rate        rate
	lastNumbers []int64
	lastTexts   []string
}

// reader reads a decompressed stream. The file's checksum was already
// verified, so running out of data is a bug.
type reader struct{ b []byte }

func (r *reader) uvarint() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		panic("swim: read past the end of a stream")
	}
	r.b = r.b[n:]
	return v
}

func newDecoder(data []byte) (*decoder, error) {
	if !strings.HasPrefix(string(data[:min(len(data), len(fileMagic))]), fileMagic) {
		return nil, errors.New("not a SWIM file, or an unsupported version")
	}
	body := len(data) - crc32.Size
	if body < len(fileMagic) || binary.LittleEndian.Uint32(data[body:]) != crc32.ChecksumIEEE(data[:body]) {
		return nil, errors.New("truncated or corrupted SWIM file")
	}
	data = data[len(fileMagic):body]

	size, n := binary.Uvarint(data)
	data = data[n:]
	inflate := func(size int) ([]byte, error) {
		if size == 0 {
			return nil, nil
		}
		b, err := io.ReadAll(flate.NewReader(bytes.NewReader(data[:size])))
		data = data[size:]
		return b, err
	}
	packed, err := inflate(int(size))
	if err != nil {
		return nil, fmt.Errorf("header: %w", err)
	}
	var h fileHeader
	if err := msgpack.Unmarshal(packed, &h); err != nil {
		return nil, fmt.Errorf("header: %w", err)
	}

	d := &decoder{base: h.Base, shapes: make(map[string][]shapeElement)}
	for i, name := range h.NodeNames {
		if p := h.NodeParents[i]; p != 0 {
			name = d.paths[p] + "/" + name
		}
		d.paths = append(d.paths, name)
	}
	fields := make([]*field, len(h.FieldNodes))
	for i := range fields {
		fields[i] = &field{}
	}
	for i, f := range fields {
		if r := h.FieldRefs[i]; r >= 0 {
			f.ref = fields[r]
		}
		if r := h.FieldClocks[i]; r >= 0 {
			f.clock = fields[r]
		}
	}

	if d.counts.b, err = inflate(h.SubjectSize); err != nil {
		return nil, fmt.Errorf("subjects: %w", err)
	}
	type format struct {
		field int32
		kind  valueKind
		scale int
	}
	single := make(map[format]*decoderColumn)
	for i, id := range h.ColumnFields {
		c := &decoderColumn{
			column: column{field: fields[id], kind: h.ColumnKinds[i], scale: h.ColumnScales[i], list: h.ColumnLists[i]},
			path:   d.paths[h.FieldNodes[id]],
		}
		if c.stream.b, err = inflate(h.ColumnSizes[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", c.path, err)
		}
		texts, err := inflate(h.StringSizes[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.path, err)
		}
		for r := (reader{texts}); len(r.b) > 0; {
			n := r.uvarint()
			c.strings = append(c.strings, string(r.b[:n]))
			r.b = r.b[n:]
		}
		fm := format{id, c.kind, c.scale}
		if !c.list {
			single[fm] = c
		} else if s, ok := single[fm]; ok {
			s.repeated = c
		}
		d.columns = append(d.columns, c)
	}
	return d, nil
}

// shapeElement is a parsed element or value of a record's shape.
type shapeElement struct {
	path     string
	children []shapeElement
	repeated bool

	// For values.
	first, second *decoderColumn
	separator     string
	signed        bool
}

// parseShape parses the shape up to the end of the enclosing element, and
// returns what is after it.
func (d *decoder) parseShape(shape []byte) ([]shapeElement, []byte) {
	r := reader{shape}
	var elements []shapeElement
	for len(r.b) > 0 {
		op := r.b[0]
		r.b = r.b[1:]
		switch op {
		case shapeStart:
			el := shapeElement{path: d.paths[r.uvarint()]}
			el.children, r.b = d.parseShape(r.b)
			elements = append(elements, el)
		case shapeEnd:
			return elements, r.b
		case shapeValue:
			c := d.columns[r.uvarint()]
			elements = append(elements, shapeElement{path: c.path, first: c})
		case shapePair, shapeSignedPair:
			sep := string(r.b[:1])
			r.b = r.b[1:]
			c0, c1 := d.columns[r.uvarint()], d.columns[r.uvarint()]
			elements = append(elements, shapeElement{path: c0.path, first: c0, second: c1, separator: sep, signed: op == shapeSignedPair})
		case shapeRepeat:
			elements[len(elements)-1].repeated = true
		}
	}
	return elements, nil
}

// record decodes the next record.
func (d *decoder) record() []Event {
	d.n++
	shape := d.columns[shapeColumn]
	shape.begin(d.n)
	d.decodeText(shape)
	elements, ok := d.shapes[shape.texts[0]]
	if !ok {
		elements, _ = d.parseShape([]byte(shape.texts[0]))
		d.shapes[shape.texts[0]] = elements
	}
	counts := d.columns[countsColumn]
	d.decodeList(counts, -1)

	// Lay out the events first, since the number of values that each column
	// has in the record determines how they are encoded.
	d.events, d.next = d.events[:0], d.next[:0]
	d.layOut(elements, &reader64{counts.numbers}, func(el *shapeElement) {
		for _, c := range []*decoderColumn{el.first, el.second} {
			if c == nil {
				continue
			}
			if c.record != d.n {
				c.begin(d.n)
				c.count, c.taken = 0, 0
				d.next = append(d.next, c)
			}
			c.count++
		}
	})
	for _, c := range d.next {
		switch {
		case c.count > 1:
			l := c.repeated
			d.decodeList(l, c.count)
			l.field.setKnown(&l.column, d.n)
			c.numbers = append(c.numbers, l.numbers...)
			c.texts = append(c.texts, l.texts...)
		case c.kind == textKind:
			d.decodeText(c)
			c.field.setKnown(&c.column, d.n)
		default:
			d.decodeNumber(c)
			c.field.setKnown(&c.column, d.n)
		}
	}
	d.events = d.events[:0]
	d.layOut(elements, &reader64{counts.numbers}, func(el *shapeElement) {
		text := el.first.take()
		if el.second != nil {
			second := el.second.take()
			if el.signed {
				text, second = addSign(text), addSign(second)
			}
			text += el.separator + second
		}
		d.events = append(d.events, Event{Kind: Value, Path: el.path, Text: text})
	})
	return d.events
}

func addSign(s string) string {
	if strings.HasPrefix(s, "-") {
		return s
	}
	return "+" + s
}

type reader64 struct{ v []int64 }

func (r *reader64) next() int64 {
	v := r.v[0]
	r.v = r.v[1:]
	return v
}

// layOut appends the events for the starts and ends of elements, with
// repetitions, and calls value for each value.
func (d *decoder) layOut(elements []shapeElement, counts *reader64, value func(*shapeElement)) {
	for i := range elements {
		el := &elements[i]
		if el.first != nil {
			value(el)
			continue
		}
		one := func() {
			d.events = append(d.events, Event{Kind: StartElement, Path: el.path})
			d.layOut(el.children, counts, value)
			d.events = append(d.events, Event{Kind: EndElement, Path: el.path})
		}
		one()
		if el.repeated {
			// The encoder notes the count when it finds the first repetition.
			one()
			for range counts.next() - 2 {
				one()
			}
		}
	}
}

// take returns the text of the column's next value in the record.
func (c *decoderColumn) take() string {
	i := c.taken
	c.taken++
	switch c.kind {
	case numberKind:
		return formatNumber(c.numbers[i], c.scale)
	case timeKind:
		return formatTime(c.numbers[i], c.scale)
	default:
		return c.texts[i]
	}
}

func (c *decoderColumn) token() uint64 {
	if c.run > 0 {
		c.run--
		return 0
	}
	t := c.stream.uvarint()
	if t == 0 {
		c.run = c.stream.uvarint() - 1
	}
	return t
}

func (d *decoder) decodeNumber(c *decoderColumn) {
	v := c.predict(c.prev, &c.rate, d.n) + unzigzag(c.token())
	c.update(c.prev, v, &c.rate, d.n)
	c.prev = v
	c.numbers = append(c.numbers, v)
}

func (d *decoder) decodeText(c *decoderColumn) {
	t := c.token()
	if c.field.ref != nil {
		if t == 0 {
			ref, _ := c.reference(d.n)
			c.texts = append(c.texts, ref.texts[0])
			return
		}
		t -= sameText
	}
	if t > 0 {
		c.prev = int64(t)
	}
	c.texts = append(c.texts, c.strings[c.prev-1])
}

// decodeList decodes a list of n values. If n is negative, the list has its
// length before it.
func (d *decoder) decodeList(c *decoderColumn, n int) {
	c.begin(d.n)
	mode := c.token()
	switch mode {
	case listUnchanged:
		c.numbers = append(c.numbers, c.lastNumbers...)
		c.texts = append(c.texts, c.lastTexts...)
	case listOfReference:
		ref, _ := c.reference(d.n)
		c.numbers = append(c.numbers, ref.numbers...)
		c.texts = append(c.texts, ref.texts...)
	case listValues:
		if n < 0 {
			n = int(c.stream.uvarint())
		}
		prev := c.prev
		for range n {
			if c.kind == textKind {
				c.texts = append(c.texts, c.strings[c.stream.uvarint()])
			} else {
				prev += unzigzag(c.stream.uvarint())
				c.numbers = append(c.numbers, prev)
			}
		}
	}
	if len(c.numbers) > 0 {
		c.prev = c.numbers[0]
	}
	c.lastNumbers = append(c.lastNumbers[:0], c.numbers...)
	c.lastTexts = append(c.lastTexts[:0], c.texts...)
}
