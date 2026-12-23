// swim/encode.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package swim

import (
	"bytes"
	"cmp"
	"compress/flate"
	"encoding/binary"
	"hash/crc32"
	"hash/maphash"
	"slices"
	"strings"
	"time"

	"github.com/vmihailenco/msgpack/v5"
)

// Message is one message from a feed.
type Message struct {
	Sent        time.Time
	Destination string
	Payload     string
}

// Encoder accumulates messages for one file. It keeps only their encoded form,
// so its memory use depends on the number of subjects in the messages more
// than on the number of messages. It is not safe for concurrent use.
type Encoder struct {
	feed    *Feed
	parser  xmlParser
	times   timeParser
	base    int64 // Unix time of the first message
	records int64

	fields   []*field
	columns  []*column
	subjects map[string]int32
	list     []subject
	cells    slabs[cell]
	rates    slabs[rate]
	hashes   slabs[uint64]
	chunks   slabs[chunk]
	seed     maphash.Seed

	destination, sent, unparsed *node

	// Scratch space for the current record.
	lastCell int32
	touched  []*column
	shape    []byte
	open     []openElement
	split    []event
	extra    []event
	keys     []string
	keyBuf   []byte
}

// subject is an aircraft or anything else that records describe.
type subject struct {
	key         string
	records     int32
	first, last int32 // cells
}

// cell is what the encoder keeps for one column of one subject. There are
// millions of them, so the encoded values are in a shared list of chunks, and
// state that few columns need is kept elsewhere.
type cell struct {
	prev       int64 // the last number, or 1 + the index of the last text
	run        uint32
	head, tail uint32 // chunks
	size       uint32 // of the encoded values
	column     int32
	next       int32 // the subject's next cell
	state      int32 // index in rates or hashes
	used       bool
}

const chunkSize = 12

type chunk struct {
	data [chunkSize]byte
	next uint32
}

const (
	slabBits = 12
	slabSize = 1 << slabBits
)

// slabs is an array that grows without copying its elements or allocating
// many more than it needs. Index 0 is never used.
type slabs[T any] struct {
	slabs [][]T
	n     int
}

func (s *slabs[T]) add() int32 {
	s.n++
	if s.n>>slabBits == len(s.slabs) {
		s.slabs = append(s.slabs, make([]T, slabSize))
	}
	return int32(s.n)
}

func (s *slabs[T]) at(i int32) *T { return &s.slabs[i>>slabBits][i&(slabSize-1)] }

// openElement is an element whose end the encoder hasn't reached.
type openElement struct {
	node  *node
	start int // where it starts in the shape

	// The last child element, and the number of times it occurred in a row.
	child                *node
	childStart, childEnd int
	childCount           int64
	childCountIndex      int
}

func NewEncoder(feed *Feed) *Encoder {
	e := &Encoder{
		feed:     feed,
		times:    timeParser{dates: make(map[string]int64)},
		subjects: make(map[string]int32),
		seed:     maphash.MakeSeed(),
	}
	t := newTree(feed)
	e.parser.tree = t
	e.keys = make([]string, len(t.keyNames))
	root := t.nodes[0]
	e.addColumn(e.addField(t.child(root, "#shape"), 0), textKind, 0, false)
	e.addColumn(e.addField(t.child(root, "#counts"), 0), numberKind, 0, true)
	e.destination = t.child(root, "#destination")
	e.sent = t.child(root, "#sent")
	e.unparsed = t.child(root, "#unparsed")
	return e
}

// Records returns the number of records added so far.
func (e *Encoder) Records() int { return int(e.records) }

// Add adds a message. A payload that isn't valid XML is stored as it is, and
// Add returns the reason.
func (e *Encoder) Add(m Message) error {
	topic := strings.Split(m.Destination, "/")
	if len(topic) < 9 {
		topic = append(topic, make([]string, 9-len(topic))...)
	}
	if strings.TrimSpace(m.Payload) == "" || (e.feed.status != nil && e.feed.status(topic)) {
		return nil
	}

	if e.records == 0 {
		e.base = m.Sent.Unix()
	}
	events, err := e.parser.parse(m.Payload)
	if err != nil {
		events = []event{{node: e.unparsed, text: m.Payload, kind: textValue}}
	}
	destination := ""
	if e.feed.topic != nil {
		destination = strings.TrimRight(strings.Join(e.feed.topic(topic), "/"), "/")
	}
	e.split = e.parser.tree.splitRecords(events, e.split, func(events []event) {
		e.extra = e.extra[:0]
		if destination != "" {
			e.extra = append(e.extra, event{node: e.destination, text: destination, kind: textValue})
		}
		if !slices.ContainsFunc(events, func(ev event) bool { return ev.node.clock && ev.kind == textValue }) {
			e.extra = append(e.extra, event{node: e.sent, text: m.Sent.UTC().Format(secondsLayout), kind: textValue})
		}
		e.addRecord(e.subject(events, m.Destination), e.extra, events)
	})
	return err
}

// subject returns the index of the subject that a record describes.
func (e *Encoder) subject(events []event, destination string) int32 {
	clear(e.keys)
	for _, ev := range events {
		if k := ev.node.key; k >= 0 && ev.kind == textValue && e.keys[k] == "" {
			e.keys[k] = ev.text
		}
	}
	e.keyBuf = e.keyBuf[:0]
	names := e.parser.tree.keyNames
	value := func(name string) string { return e.keys[slices.Index(names, name)] }
	i := slices.IndexFunc(e.feed.keys, func(alternative []string) bool {
		return !slices.ContainsFunc(alternative, func(name string) bool { return value(name) == "" })
	})
	if i >= 0 {
		for _, name := range e.feed.keys[i] {
			e.keyBuf = append(append(e.keyBuf, value(name)...), '/')
		}
	} else {
		e.keyBuf = append(e.keyBuf, destination...)
	}
	e.keyBuf = append(e.keyBuf, byte('0'+i+1))

	s, ok := e.subjects[string(e.keyBuf)]
	if !ok {
		s = int32(len(e.list))
		key := string(e.keyBuf)
		e.subjects[key] = s
		e.list = append(e.list, subject{key: key})
	}
	return s
}

func (e *Encoder) addRecord(subj int32, extra, events []event) {
	e.list[subj].records++
	first := e.list[subj].records == 1
	e.records++
	e.lastCell = 0
	e.touched = e.touched[:0]
	e.shape = e.shape[:0]
	e.open = append(e.open[:0], openElement{childEnd: -1})
	counts := e.columns[countsColumn]
	counts.begin(e.records)

	for _, ev := range extra {
		e.addValue(ev)
	}
	var skip *node
	for _, ev := range events {
		if skip != nil {
			if ev.kind == endElement && ev.node == skip {
				skip = nil
			}
			continue
		}
		omit := ev.node.drop || (ev.node.once && !first)
		switch ev.kind {
		case startElement:
			if omit {
				skip = ev.node
				continue
			}
			e.open = append(e.open, openElement{node: ev.node, start: len(e.shape), childEnd: -1})
			e.shape = binary.AppendUvarint(append(e.shape, shapeStart), uint64(ev.node.id))
		case endElement:
			e.endElement()
		case textValue:
			if !omit {
				e.addValue(ev)
			}
		}
	}

	for _, c := range e.touched {
		e.encodeValues(subj, c)
	}
	e.encodeList(subj, counts)
	shape := e.columns[shapeColumn]
	shape.begin(e.records)
	shape.texts = append(shape.texts, string(e.shape))
	e.encodeText(subj, shape)

	// Texts are parts of messages, which would otherwise stay in memory.
	for _, c := range e.touched {
		clear(c.texts)
		if c.repeated != nil {
			clear(c.repeated.texts)
		}
	}
}

// endElement ends the innermost open element. If it has the same shape as the
// element before it, the shape keeps only the first and counts them.
func (e *Encoder) endElement() {
	el := e.open[len(e.open)-1]
	e.open = e.open[:len(e.open)-1]
	parent := &e.open[len(e.open)-1]
	e.shape = append(e.shape, shapeEnd)

	counts := e.columns[countsColumn]
	if parent.child == el.node && parent.childEnd == el.start &&
		bytes.Equal(shapeWithoutRepeat(e.shape[parent.childStart:parent.childEnd], parent.childCount), e.shape[el.start:]) {
		e.shape = e.shape[:el.start]
		if parent.childCount++; parent.childCount == 2 {
			e.shape = append(e.shape, shapeRepeat)
			parent.childEnd = len(e.shape)
			parent.childCountIndex = len(counts.numbers)
			counts.numbers = append(counts.numbers, 0)
		}
		counts.numbers[parent.childCountIndex] = parent.childCount
		return
	}
	parent.child, parent.childStart, parent.childEnd, parent.childCount = el.node, el.start, len(e.shape), 1
}

func shapeWithoutRepeat(shape []byte, count int64) []byte {
	if count > 1 {
		return shape[:len(shape)-1]
	}
	return shape
}

func (e *Encoder) addField(n *node, part int) *field {
	f := n.field
	if f != nil && part == 1 {
		f = f.second
	}
	if f != nil {
		return f
	}
	f = &field{id: int32(len(e.fields)), node: n, part: part}
	e.fields = append(e.fields, f)
	if part == 0 {
		n.field = f
	} else {
		n.field.second = f
	}
	if p, ok := e.feed.predictors[n.path()]; ok {
		if p.ref != "" {
			f.ref = e.fieldAt(p.ref, part)
		}
		if p.clock != "" {
			f.clock = e.fieldAt(p.clock, 0)
		}
	}
	return f
}

// fieldAt returns the field for a path, which there may be no values for yet.
func (e *Encoder) fieldAt(path string, part int) *field {
	n := e.parser.tree.nodes[0]
	for name := range strings.SplitSeq(path, "/") {
		n = e.parser.tree.child(n, name)
	}
	if part == 1 {
		e.addField(n, 0)
	}
	return e.addField(n, part)
}

func (e *Encoder) addColumn(f *field, kind valueKind, scale int, list bool) *column {
	c := &column{id: int32(len(e.columns)), field: f, kind: kind, scale: scale, list: list}
	if kind == textKind {
		c.index = make(map[string]uint32)
	}
	e.columns = append(e.columns, c)
	return c
}

// number is a value that a column of numbers or times can hold.
type number struct {
	v     int64
	scale int
	kind  valueKind
}

func (e *Encoder) parseNumber(s string) (number, bool) {
	if v, scale, ok := parseNumber(s); ok {
		return number{v, scale, numberKind}, true
	}
	v, scale, ok := e.times.parse(s)
	return number{v, scale, timeKind}, ok
}

// addValue adds a value to the current record: its column to the shape, and
// the value itself to the column.
func (e *Encoder) addValue(ev event) {
	f := e.addField(ev.node, 0)
	if n, ok := e.parseNumber(ev.text); ok {
		if f.numbers++; f.numbers >= f.texts {
			e.shape = binary.AppendUvarint(append(e.shape, shapeValue), uint64(e.addNumber(f, n).id))
			return
		}
	} else if p, n0, n1, ok := e.parsePair(ev.text); ok {
		if f.numbers++; f.numbers >= f.texts {
			c0, c1 := e.addNumber(f, n0), e.addNumber(e.addField(ev.node, 1), n1)
			op := byte(shapePair)
			if p.signed {
				op = shapeSignedPair
			}
			e.shape = append(e.shape, op, p.separator)
			e.shape = binary.AppendUvarint(binary.AppendUvarint(e.shape, uint64(c0.id)), uint64(c1.id))
			return
		}
	} else {
		f.texts++
	}

	// Most of the values of some fields are codes that aren't numbers, such
	// as 0A3. The ones that look like numbers go with the others.
	c := e.columnFor(f, textKind, 0)
	c.texts = append(c.texts, ev.text)
	e.shape = binary.AppendUvarint(append(e.shape, shapeValue), uint64(c.id))
}

func (e *Encoder) parsePair(s string) (pair, number, number, bool) {
	p, ok := splitPair(s)
	if !ok {
		return pair{}, number{}, number{}, false
	}
	n0, ok0 := e.parseNumber(p.first)
	n1, ok1 := e.parseNumber(p.second)
	return p, n0, n1, ok0 && ok1
}

func (e *Encoder) addNumber(f *field, n number) *column {
	c := e.columnFor(f, n.kind, n.scale)
	c.numbers = append(c.numbers, n.v*pow10[c.scale-n.scale])
	return c
}

// columnFor returns the field's column of the given kind, with at least the
// given scale, ready for a value in the current record.
func (e *Encoder) columnFor(f *field, kind valueKind, scale int) *column {
	c := f.columns[kind]
	if c == nil || c.scale < scale {
		c = e.addColumn(f, kind, scale, false)
		f.columns[kind] = c
	}
	if c.record != e.records {
		c.begin(e.records)
		e.touched = append(e.touched, c)
	}
	return c
}

// encodeValues encodes the values that the current record has for a column.
func (e *Encoder) encodeValues(subj int32, c *column) {
	if len(c.numbers) <= 1 && len(c.texts) <= 1 {
		if c.kind == textKind {
			e.encodeText(subj, c)
		} else {
			e.encodeNumber(subj, c)
		}
		c.field.setKnown(c, e.records)
		return
	}

	if c.repeated == nil {
		c.repeated = e.addColumn(c.field, c.kind, c.scale, true)
	}
	l := c.repeated
	l.begin(e.records)
	l.numbers = append(l.numbers, c.numbers...)
	l.texts = append(l.texts, c.texts...)
	e.encodeList(subj, l)
	l.field.setKnown(l, e.records)
}

func (e *Encoder) encodeNumber(subj int32, c *column) {
	cl := e.cell(subj, c)
	if !cl.used {
		cl.used = true
		cl.prev = c.initial(e.base)
	}
	r := &rate{}
	if c.field.clock != nil {
		r = e.rates.at(cl.state)
	}
	v := c.numbers[0]
	e.putToken(cl, zigzag(v-c.predict(cl.prev, r, e.records)))
	c.update(cl.prev, v, r, e.records)
	cl.prev = v
}

func (e *Encoder) encodeText(subj int32, c *column) {
	cl := e.cell(subj, c)
	s := c.texts[0]
	token := uint64(0)
	if c.field.ref != nil {
		if ref, ok := c.reference(e.records); ok && ref.texts[0] == s {
			e.putToken(cl, 0)
			return
		}
		token = sameText
	}
	if cl.prev == 0 || c.strings[cl.prev-1] != s {
		cl.prev = int64(c.intern(s)) + 1
		token += uint64(cl.prev)
	}
	e.putToken(cl, token)
}

// intern returns the index of a string in the column's distinct strings.
func (c *column) intern(s string) uint32 {
	i, ok := c.index[s]
	if !ok {
		i = uint32(len(c.strings))
		s = strings.Clone(s)
		c.strings = append(c.strings, s)
		c.index[s] = i
	}
	return i
}

func (e *Encoder) encodeList(subj int32, c *column) {
	cl := e.cell(subj, c)
	var h maphash.Hash
	h.SetSeed(e.seed)
	for _, v := range c.numbers {
		maphash.WriteComparable(&h, v)
	}
	for _, s := range c.texts {
		maphash.WriteComparable(&h, s)
	}
	last := e.hashes.at(cl.state)
	if cl.used && *last == h.Sum64() {
		cl.run++
		return
	}
	*last = h.Sum64()
	e.endRun(cl)

	prev := cl.prev
	if !cl.used {
		cl.used = true
		prev = c.initial(e.base)
	}
	if len(c.numbers) > 0 {
		cl.prev = c.numbers[0]
	}
	if ref, ok := c.reference(e.records); ok && slices.Equal(ref.numbers, c.numbers) && slices.Equal(ref.texts, c.texts) {
		e.putUvarint(cl, listOfReference)
		return
	}
	e.putUvarint(cl, listValues)
	if c == e.columns[countsColumn] {
		e.putUvarint(cl, uint64(len(c.numbers)))
	}
	for _, v := range c.numbers {
		e.putUvarint(cl, zigzag(v-prev))
		prev = v
	}
	for _, s := range c.texts {
		e.putUvarint(cl, uint64(c.intern(s)))
	}
}

// cell returns a subject's cell for a column, adding it if there is none.
func (e *Encoder) cell(subj int32, c *column) *cell {
	// The records of a subject mostly have the same columns in the same
	// order, so start from the last cell used.
	s := &e.list[subj]
	start := s.first
	if e.lastCell != 0 {
		start = e.cells.at(e.lastCell).next
	}
	find := func(from, to int32) *cell {
		for i := from; i != to && i != 0; {
			cl := e.cells.at(i)
			if cl.column == c.id {
				e.lastCell = i
				return cl
			}
			i = cl.next
		}
		return nil
	}
	if cl := find(start, 0); cl != nil {
		return cl
	}
	if cl := find(s.first, start); cl != nil {
		return cl
	}

	i := e.cells.add()
	cl := e.cells.at(i)
	cl.column = c.id
	if c.list {
		cl.state = e.hashes.add()
	} else if c.field.clock != nil {
		cl.state = e.rates.add()
	}
	if s.first == 0 {
		s.first = i
	} else {
		e.cells.at(s.last).next = i
	}
	s.last, e.lastCell = i, i
	return cl
}

func (e *Encoder) putToken(cl *cell, token uint64) {
	if token == 0 {
		cl.run++
		return
	}
	e.endRun(cl)
	e.putUvarint(cl, token)
}

func (e *Encoder) endRun(cl *cell) {
	if cl.run > 0 {
		e.putUvarint(cl, 0)
		e.putUvarint(cl, uint64(cl.run))
		cl.run = 0
	}
}

func (e *Encoder) putUvarint(cl *cell, v uint64) {
	var buf [binary.MaxVarintLen64]byte
	for _, b := range buf[:binary.PutUvarint(buf[:], v)] {
		i := cl.size % chunkSize
		if i == 0 {
			next := uint32(e.chunks.add())
			if cl.size == 0 {
				cl.head = next
			} else {
				e.chunks.at(int32(cl.tail)).next = next
			}
			cl.tail = next
		}
		e.chunks.at(int32(cl.tail)).data[i] = b
		cl.size++
	}
}

func (e *Encoder) appendCell(b []byte, cl *cell) []byte {
	for i, left := cl.head, cl.size; left > 0; {
		ch := e.chunks.at(int32(i))
		n := min(left, chunkSize)
		b = append(b, ch.data[:n]...)
		left -= n
		i = ch.next
	}
	return b
}

// fileHeader describes the streams of a file and what they mean.
type fileHeader struct {
	Feed string
	Base int64

	NodeParents []int32
	NodeNames   []string

	FieldNodes  []int32
	FieldParts  []int
	FieldRefs   []int32 // -1 for none
	FieldClocks []int32 // -1 for none

	ColumnFields []int32
	ColumnKinds  []valueKind
	ColumnScales []int
	ColumnLists  []bool

	// The compressed sizes of the streams.
	SubjectSize int
	ColumnSizes []int
	StringSizes []int
}

const fileMagic = "SWIM\x01"

// Encode returns the contents of a file with everything that has been added.
// The encoder can't be used after that.
func (e *Encoder) Encode() ([]byte, error) {
	h := fileHeader{Feed: e.feed.Name, Base: e.base}
	for _, n := range e.parser.tree.nodes {
		parent := int32(0)
		if n.parent != nil {
			parent = n.parent.id
		}
		h.NodeParents = append(h.NodeParents, parent)
		h.NodeNames = append(h.NodeNames, n.name)
	}
	fieldID := func(f *field) int32 {
		if f == nil {
			return -1
		}
		return f.id
	}
	for _, f := range e.fields {
		h.FieldNodes = append(h.FieldNodes, f.node.id)
		h.FieldParts = append(h.FieldParts, f.part)
		h.FieldRefs = append(h.FieldRefs, fieldID(f.ref))
		h.FieldClocks = append(h.FieldClocks, fieldID(f.clock))
	}

	// Sorting the subjects puts those of a facility together, and they have
	// more in common.
	slices.SortFunc(e.list, func(a, b subject) int { return cmp.Compare(a.key, b.key) })
	var counts []byte
	cells := make([][]int32, len(e.columns))
	for _, s := range e.list {
		counts = binary.AppendUvarint(counts, uint64(s.records))
		for i := s.first; i != 0; i = e.cells.at(i).next {
			e.endRun(e.cells.at(i))
			c := e.cells.at(i).column
			cells[c] = append(cells[c], i)
		}
	}

	var streams bytes.Buffer
	w, err := flate.NewWriter(nil, flate.DefaultCompression)
	if err != nil {
		return nil, err
	}
	compress := func(out *bytes.Buffer, b []byte) (int, error) {
		if len(b) == 0 {
			return 0, nil
		}
		start := out.Len()
		w.Reset(out)
		if _, err := w.Write(b); err != nil {
			return 0, err
		}
		err := w.Close()
		return out.Len() - start, err
	}

	if h.SubjectSize, err = compress(&streams, counts); err != nil {
		return nil, err
	}
	var buf []byte
	for i, c := range e.columns {
		h.ColumnFields = append(h.ColumnFields, c.field.id)
		h.ColumnKinds = append(h.ColumnKinds, c.kind)
		h.ColumnScales = append(h.ColumnScales, c.scale)
		h.ColumnLists = append(h.ColumnLists, c.list)

		buf = buf[:0]
		for _, j := range cells[i] {
			buf = e.appendCell(buf, e.cells.at(j))
		}
		n, err := compress(&streams, buf)
		if err != nil {
			return nil, err
		}
		h.ColumnSizes = append(h.ColumnSizes, n)

		buf = buf[:0]
		for _, s := range c.strings {
			buf = append(binary.AppendUvarint(buf, uint64(len(s))), s...)
		}
		if n, err = compress(&streams, buf); err != nil {
			return nil, err
		}
		h.StringSizes = append(h.StringSizes, n)
	}

	packed, err := msgpack.Marshal(h)
	if err != nil {
		return nil, err
	}
	var header bytes.Buffer
	if _, err := compress(&header, packed); err != nil {
		return nil, err
	}

	// The file is the magic number, the header with its size before it, the
	// streams, and a checksum.
	out := make([]byte, 0, len(fileMagic)+binary.MaxVarintLen64+header.Len()+streams.Len()+crc32.Size)
	out = append(out, fileMagic...)
	out = append(binary.AppendUvarint(out, uint64(header.Len())), header.Bytes()...)
	out = append(out, streams.Bytes()...)
	return binary.LittleEndian.AppendUint32(out, crc32.ChecksumIEEE(out)), nil
}
