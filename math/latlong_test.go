// math/latlong_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// math/latlong_test.go

package math

import (
	"math/rand/v2"
	"testing"
)

func TestPathBytesRoundtrip(t *testing.T) {
	cases := []struct {
		name string
		pts  []Point2LL
	}{
		{
			name: "empty",
			pts:  nil,
		},
		{
			name: "single",
			pts:  []Point2LL{{-73.78, 40.64}},
		},
		{
			name: "ZNY-area polyline",
			pts: []Point2LL{
				{-73.78, 40.64}, {-73.79, 40.65}, {-73.80, 40.66},
				{-73.81, 40.67}, {-73.82, 40.66}, {-73.81, 40.65},
			},
		},
		{
			name: "zeros and negatives",
			pts: []Point2LL{
				{0, 0}, {-180, 90}, {180, -90}, {0, 0},
			},
		},
		{
			name: "small deltas",
			pts: func() []Point2LL {
				pts := make([]Point2LL, 100)
				for i := range pts {
					pts[i] = Point2LL{
						-73.78 + float32(i)*0.0001,
						40.64 + float32(i)*0.00007,
					}
				}
				return pts
			}(),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			enc := EncodePathBytes(nil, tc.pts)
			if len(enc) != 8*len(tc.pts) {
				t.Fatalf("encoded length %d, want %d", len(enc), 8*len(tc.pts))
			}
			got := make([]Point2LL, len(tc.pts))
			n, err := DecodePathBytes(enc, got)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if n != len(enc) {
				t.Errorf("DecodePathBytes consumed %d, want %d", n, len(enc))
			}
			for i := range tc.pts {
				if got[i] != tc.pts[i] {
					t.Errorf("pt %d: got %v, want %v", i, got[i], tc.pts[i])
				}
			}
		})
	}
}

// TestPathBytesAppendsToExisting verifies the append-semantics: encoding
// onto a non-empty buffer preserves the existing bytes and DecodePathBytes
// only reads the trailing path region.
func TestPathBytesAppendsToExisting(t *testing.T) {
	pts := []Point2LL{{-73.78, 40.64}, {-73.79, 40.65}, {-73.80, 40.66}}
	prefix := []byte{0xDE, 0xAD, 0xBE, 0xEF}

	out := EncodePathBytes(prefix, pts)
	if len(out) != len(prefix)+8*len(pts) {
		t.Fatalf("length after append: %d, want %d", len(out), len(prefix)+8*len(pts))
	}
	for i, b := range prefix {
		if out[i] != b {
			t.Errorf("prefix byte %d: got %x, want %x", i, out[i], b)
		}
	}

	got := make([]Point2LL, len(pts))
	n, err := DecodePathBytes(out[len(prefix):], got)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if n != 8*len(pts) {
		t.Errorf("consumed %d, want %d", n, 8*len(pts))
	}
	for i := range pts {
		if got[i] != pts[i] {
			t.Errorf("pt %d: got %v, want %v", i, got[i], pts[i])
		}
	}
}

// TestPathBytesShortStream confirms DecodePathBytes reports an error
// rather than reading past the end of the input.
func TestPathBytesShortStream(t *testing.T) {
	pts := []Point2LL{{1, 2}, {3, 4}, {5, 6}}
	enc := EncodePathBytes(nil, pts)
	out := make([]Point2LL, len(pts))
	if _, err := DecodePathBytes(enc[:len(enc)-1], out); err == nil {
		t.Error("expected error for truncated stream, got nil")
	}
}

// TestPathBytesFuzzy throws a long randomized path through the codec to
// catch any bit-cast / byte-split / delta arithmetic mistakes.
func TestPathBytesFuzzy(t *testing.T) {
	r := rand.New(rand.NewPCG(42, 0xa5a5a5a5))
	for trial := range 32 {
		n := 1 + r.IntN(500)
		pts := make([]Point2LL, n)
		// Walk randomly so adjacent values are similar (the realistic case).
		cur := Point2LL{-100 + 200*r.Float32(), -80 + 160*r.Float32()}
		for i := range pts {
			cur[0] += (r.Float32() - 0.5) * 0.01
			cur[1] += (r.Float32() - 0.5) * 0.01
			pts[i] = cur
		}
		enc := EncodePathBytes(nil, pts)
		got := make([]Point2LL, n)
		if _, err := DecodePathBytes(enc, got); err != nil {
			t.Fatalf("trial %d: decode: %v", trial, err)
		}
		for i := range pts {
			if got[i] != pts[i] {
				t.Errorf("trial %d pt %d: got %v, want %v", trial, i, got[i], pts[i])
				break
			}
		}
	}
}

func TestNMDistanceToSegment2LL(t *testing.T) {
	// Point2LL is [longitude, latitude].
	a, b := Point2LL{0, 0}, Point2LL{10, 0}
	oneDegree := NMDistance2LL(Point2LL{0, 0}, Point2LL{0, 1})

	cases := []struct {
		name    string
		p, a, b Point2LL
		want    float32
	}{
		{name: "abeam", p: Point2LL{5, 1}, a: a, b: b, want: oneDegree},
		{name: "abeam south", p: Point2LL{5, -1}, a: a, b: b, want: oneDegree},
		{name: "past b", p: Point2LL{15, 0}, a: a, b: b, want: 5 * oneDegree},
		{name: "before a", p: Point2LL{-5, 0}, a: a, b: b, want: 5 * oneDegree},
		{name: "on segment", p: Point2LL{3, 0}, a: a, b: b, want: 0},
		{name: "at endpoint", p: a, a: a, b: b, want: 0},
		{name: "degenerate segment", p: Point2LL{5, 1}, a: a, b: a,
			want: NMDistance2LL(Point2LL{5, 1}, a)},
		{name: "near antipodal", p: Point2LL{179, -1}, a: Point2LL{0, 0}, b: Point2LL{1, 1},
			want: NMDistance2LL(Point2LL{179, -1}, Point2LL{1, 1})},
	}
	for _, c := range cases {
		got := NMDistanceToSegment2LL(c.p, c.a, c.b)
		if Abs(got-c.want) > 1 {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
		// The segment is undirected.
		if rev := NMDistanceToSegment2LL(c.p, c.b, c.a); Abs(rev-got) > 0.1 {
			t.Errorf("%s: reversed segment gave %v, forward gave %v", c.name, rev, got)
		}
	}
}

// TestOffset2LL checks that Offset2LL and Heading2LL agree, that offsetting
// back along the opposite heading returns to the start, and that the
// distance is close to the great-circle distance.
func TestOffset2LL(t *testing.T) {
	for _, lat := range []float32{0, 21.3, 40.6, 61.2} {
		p := Point2LL{-100, lat}
		for hdg := TrueHeading(0); hdg < 360; hdg += 15 {
			q := Offset2LL(p, hdg, 30)
			if h := Heading2LL(p, q); HeadingDifference(h, hdg) > 1e-3 {
				t.Errorf("lat %.1f heading %.0f: Heading2LL gives %.4f", lat, hdg, h)
			}
			if back := Offset2LL(q, OppositeHeading(hdg), 30); Abs(back[0]-p[0]) > 1e-5 || Abs(back[1]-p[1]) > 1e-5 {
				t.Errorf("lat %.1f heading %.0f: offsetting back gives %v, want %v", lat, hdg, back, p)
			}
			if d := NMDistance2LL(p, q); Abs(d-30) > 0.05 {
				t.Errorf("lat %.1f heading %.0f: %.3fnm from the start, want 30", lat, hdg, d)
			}
		}
	}
}

func TestParseLatLong(t *testing.T) {
	type LL struct {
		str string
		pos Point2LL
	}
	latlongs := []LL{
		{str: "N40.37.58.400, W073.46.17.000", pos: Point2LL{-73.771385, 40.6328888}}, // JFK VOR
		{str: "N40.37.58.4,W073.46.17.000", pos: Point2LL{-73.771385, 40.6328888}},    // JFK VOR
		{str: "40.6328888, -73.771385", pos: Point2LL{-73.771385, 40.6328888}},        // JFK VOR
		{str: "+403758.400-0734617.000", pos: Point2LL{-73.7713928, 40.632885}},       // JFK VOR
		{str: "N000.00.00.1234,E001.00.00.000", pos: Point2LL{1, 0.1234 / 3600}},
		{str: "S000.00.00.12,W001.00.00.000", pos: Point2LL{-1, -0.12 / 3600}},
		{str: "+003000.000-0003000.000", pos: Point2LL{-0.5, 0.5}},
		{str: "-003000.000+0003000.000", pos: Point2LL{0.5, -0.5}},
	}

	for _, ll := range latlongs {
		p, err := ParseLatLong([]byte(ll.str))
		if err != nil {
			t.Errorf("%s: unexpected error: %v", ll.str, err)
		}
		if p[0] != ll.pos[0] {
			t.Errorf("%s: got %.9g for latitude, expected %.9g", ll.str, p[0], ll.pos[0])
		}
		if p[1] != ll.pos[1] {
			t.Errorf("%s: got %.9g for longitude, expected %.9g", ll.str, p[1], ll.pos[1])
		}
	}

	for _, ll := range []LL{
		{str: "4037N/07346W", pos: Point2LL{-73.76666667, 40.616667}},
		{str: "1234S/12016E", pos: Point2LL{120.2666667, -12.5666667}},
	} {
		p, err := ParseLatLong([]byte(ll.str))
		if err != nil {
			t.Errorf("%s: unexpected error: %v", ll.str, err)
		}
		if Abs(p[0]-ll.pos[0]) > 1e-5 {
			t.Errorf("%s: got %.9g for latitude, expected %.9g", ll.str, p[0], ll.pos[0])
		}
		if Abs(p[1]-ll.pos[1]) > 1e-5 {
			t.Errorf("%s: got %.9g for longitude, expected %.9g", ll.str, p[1], ll.pos[1])
		}
	}

	for _, invalid := range []string{
		"E40.37.58.400, W073.46.17.000",
		"40.37.58.400, W073.46.17.000",
		"N40.37.58.400, -73.22",
		"N40.37.58.400, W073.46.17",
		"40632N/12345W",
		"632N/12345W",
		"4062N/12435W",
		"4062N/01245X",
	} {
		if _, err := ParseLatLong([]byte(invalid)); err == nil {
			t.Errorf("%s: no error was returned for invalid latlong string!", invalid)
		}
	}
}

func TestDMEDistance(t *testing.T) {
	a := Point2LL{-73, 40}
	b := Point2LL{-73, 40}
	if got := DMEDistance(a, NauticalMilesToFeet, b, 0); Abs(got-1) > 1e-5 {
		t.Fatalf("expected 1nm vertical DME, got %.6f", got)
	}

	b = Point2LL{a[0] + 3/NMPerLongitudeAt(a), a[1]}
	if got := DMEDistance(a, 4*NauticalMilesToFeet, b, 0); Abs(got-5) > 1e-2 {
		t.Fatalf("expected 3-4-5 DME distance, got %.6f", got)
	}
}
