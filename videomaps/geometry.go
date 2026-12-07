// videomaps/geometry.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package videomaps

import (
	"encoding/binary"
	"fmt"
	gomath "math"
	"slices"

	"github.com/mmp/vice/math"
)

// Geometry payload layout (one per STARS or ERAM map). All in a single
// flate-compressed stream shared by every map in the file; each map's
// payload is addressed by (GeomOffset, GeomLen) in the wire header.
//
//   [NumLines uvarint]
//     per line preamble: [NumPoints uvarint][Style u8][Thickness u8][BCGIndex u8]
//   [Combined path bytes for ALL lines: math.EncodePathBytes over the
//    concatenated point streams — the delta state is *chained* across
//    line boundaries, so the first point of line N+1 deltas against the
//    last point of line N. Adjacent lines in the same map are usually
//    spatially close, so the inter-line delta is small.]
//   [NumSymbols uvarint]
//     per symbol: [x f32][y f32][Style u8][Size u8][BCGIndex u8]
//   [NumLabels uvarint]
//     per label: [x f32][y f32][Size u8][Flags u8][XOffset i8][YOffset i8][BCGIndex u8]
//                [text: uvarint length + UTF-8 bytes]
//
// The whole geometry region is wrapped in a single shared
// flate.BestCompression writer at the file level so the redundancy in
// the high-order bytes is exploited across maps.
//
// There is no per-payload version byte; the entire file's layout is
// identified by the magic prefix (mapLibraryMagic). If the geometry shape
// ever needs to change, bump the magic suffix ("VMV1" → "VMV2").

// encodeGeometry serializes a single map's features to a self-contained
// payload (no flate; the caller wraps the whole geometry region).
func encodeGeometry(lines []Line, symbols []Symbol, labels []Label) []byte {
	var b []byte

	// All line preambles first, then a single chained path stream.
	b = appendUvarint(b, uint64(len(lines)))
	var totalPts int
	for _, l := range lines {
		b = appendUvarint(b, uint64(len(l.Points)))
		b = append(b, byte(l.Style), l.Thickness, l.BCGIndex)
		totalPts += len(l.Points)
	}
	if totalPts > 0 {
		all := make([]math.Point2LL, 0, totalPts)
		for _, l := range lines {
			all = append(all, l.Points...)
		}
		b = math.EncodePathBytes(b, all)
	}

	b = appendUvarint(b, uint64(len(symbols)))
	for _, s := range symbols {
		b = appendFloat32(b, s.P[0])
		b = appendFloat32(b, s.P[1])
		b = append(b, byte(s.Style), s.Size, s.BCGIndex)
	}

	b = appendUvarint(b, uint64(len(labels)))
	for _, l := range labels {
		b = appendFloat32(b, l.P[0])
		b = appendFloat32(b, l.P[1])
		var flags byte
		if l.Underline {
			flags |= 0x01
		}
		if l.Opaque {
			flags |= 0x02
		}
		b = append(b, l.Size, flags, byte(l.XOffset), byte(l.YOffset), l.BCGIndex)
		b = appendUvarint(b, uint64(len(l.Text)))
		b = append(b, l.Text...)
	}

	return b
}

// decodeGeometry parses one map's payload out of the shared decompressed
// geometry region. (offset, length) come from the wire header. It drops
// the symbols and labels at invalid locations and splits lines around
// them, dropping the pieces that draw nothing.
func decodeGeometry(region []byte, offset, length uint32) ([]Line, []Symbol, []Label, error) {
	if uint64(offset)+uint64(length) > uint64(len(region)) {
		return nil, nil, nil, fmt.Errorf("geometry slice out of bounds: offset=%d len=%d region=%d",
			offset, length, len(region))
	}
	if length == 0 {
		return nil, nil, nil, nil
	}
	d := &payloadReader{buf: region[offset : offset+length]}

	lines, err := decodeLines(d)
	if err != nil {
		return nil, nil, nil, err
	}

	numSymbols, err := d.uvarint()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("num symbols: %w", err)
	}
	var symbols []Symbol
	if numSymbols > 0 {
		symbols = make([]Symbol, numSymbols)
	}
	for i := range symbols {
		x, err := d.float32()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("symbol %d: x: %w", i, err)
		}
		y, err := d.float32()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("symbol %d: y: %w", i, err)
		}
		attrs, err := d.byteN(3)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("symbol %d: attrs: %w", i, err)
		}
		symbols[i] = Symbol{
			P:        math.Point2LL{x, y},
			Style:    SymbolStyle(attrs[0]),
			Size:     attrs[1],
			BCGIndex: attrs[2],
		}
	}

	numLabels, err := d.uvarint()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("num labels: %w", err)
	}
	var labels []Label
	if numLabels > 0 {
		labels = make([]Label, numLabels)
	}
	for i := range labels {
		x, err := d.float32()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("label %d: x: %w", i, err)
		}
		y, err := d.float32()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("label %d: y: %w", i, err)
		}
		attrs, err := d.byteN(5)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("label %d: attrs: %w", i, err)
		}
		tlen, err := d.uvarint()
		if err != nil {
			return nil, nil, nil, fmt.Errorf("label %d: text length: %w", i, err)
		}
		text, err := d.byteN(int(tlen))
		if err != nil {
			return nil, nil, nil, fmt.Errorf("label %d: text: %w", i, err)
		}
		labels[i] = Label{
			P:         math.Point2LL{x, y},
			Size:      attrs[0],
			Underline: attrs[1]&0x01 != 0,
			Opaque:    attrs[1]&0x02 != 0,
			XOffset:   int8(attrs[2]),
			YOffset:   int8(attrs[3]),
			BCGIndex:  attrs[4],
			Text:      string(text),
		}
	}

	symbols = slices.DeleteFunc(symbols, func(s Symbol) bool { return !validLocation(s.P) })
	labels = slices.DeleteFunc(labels, func(l Label) bool { return !validLocation(l.P) })
	return lines, symbols, labels, nil
}

// decodeLines reads the line-block: all preambles first, then a single
// chained path stream covering every line's points.
func decodeLines(d *payloadReader) ([]Line, error) {
	numLines, err := d.uvarint()
	if err != nil {
		return nil, fmt.Errorf("num lines: %w", err)
	}
	if numLines == 0 {
		return nil, nil
	}
	counts := make([]int, numLines)
	styles := make([][3]byte, numLines)
	totalPts := 0
	for i := range counts {
		n, err := d.uvarint()
		if err != nil {
			return nil, fmt.Errorf("line %d: num points: %w", i, err)
		}
		style, err := d.byteN(3)
		if err != nil {
			return nil, fmt.Errorf("line %d: header: %w", i, err)
		}
		counts[i], styles[i] = int(n), [3]byte(style)
		totalPts += int(n)
	}
	if totalPts == 0 {
		return nil, nil
	}
	all := make([]math.Point2LL, totalPts)
	if err := d.readPath(all); err != nil {
		return nil, fmt.Errorf("chained path: %w", err)
	}
	// Carve `all` into per-line subslices (no copy; lines share backing array).
	lines := make([]Line, 0, numLines)
	pos := 0
	for i, n := range counts {
		l := Line{Style: LineStyle(styles[i][0]), Thickness: styles[i][1], BCGIndex: styles[i][2]}
		lines = appendValidRuns(lines, l, all[pos:pos+n])
		pos += n
	}
	return lines, nil
}

// appendValidRuns appends a copy of l to lines for each run of pts between
// invalid locations, unless the run's points are all at one location and
// so draw nothing.
func appendValidRuns(lines []Line, l Line, pts []math.Point2LL) []Line {
	start := 0
	for i := 0; i <= len(pts); i++ {
		if i < len(pts) && validLocation(pts[i]) {
			continue
		}
		if run := pts[start:i:i]; slices.ContainsFunc(run, func(p math.Point2LL) bool { return p != run[0] }) {
			l.Points = run
			lines = append(lines, l)
		}
		start = i + 1
	}
	return lines
}

// validLocation reports whether p could be a location in a map. Bad source
// data has coordinates out of range, and zeros for missing ones, which put
// points on the equator or the prime meridian and shapes around where they
// cross. No facility's maps come within a degree of either.
func validLocation(p math.Point2LL) bool {
	lon, lat := math.Abs(p[0]), math.Abs(p[1])
	return lon >= 1 && lon <= 180 && lat >= 1 && lat <= 90
}

// ---------- low-level helpers -------------------------------------------

func appendUvarint(b []byte, x uint64) []byte {
	var tmp [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(tmp[:], x)
	return append(b, tmp[:n]...)
}

func appendFloat32(b []byte, f float32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], gomath.Float32bits(f))
	return append(b, tmp[:]...)
}

// payloadReader is a tiny cursor over a byte slice with the operations
// used by decodeGeometry.
type payloadReader struct {
	buf []byte
	pos int
}

func (r *payloadReader) byteN(n int) ([]byte, error) {
	if r.pos+n > len(r.buf) {
		return nil, fmt.Errorf("short read: want %d, have %d", n, len(r.buf)-r.pos)
	}
	out := r.buf[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *payloadReader) uvarint() (uint64, error) {
	x, n := binary.Uvarint(r.buf[r.pos:])
	if n <= 0 {
		return 0, fmt.Errorf("malformed uvarint at offset %d", r.pos)
	}
	r.pos += n
	return x, nil
}

func (r *payloadReader) float32() (float32, error) {
	if r.pos+4 > len(r.buf) {
		return 0, fmt.Errorf("short read for float32 at offset %d", r.pos)
	}
	u := binary.LittleEndian.Uint32(r.buf[r.pos:])
	r.pos += 4
	return gomath.Float32frombits(u), nil
}

// readPath decodes len(out) points from the cursor using
// math.DecodePathBytes (consumes 8*len(out) bytes).
func (r *payloadReader) readPath(out []math.Point2LL) error {
	n, err := math.DecodePathBytes(r.buf[r.pos:], out)
	if err != nil {
		return err
	}
	r.pos += n
	return nil
}
