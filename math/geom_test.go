// math/geom_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package math

import (
	"testing"

	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

func TestPointInPolygon(t *testing.T) {
	type testCase struct {
		name     string
		point    Point2LL
		polygon  []Point2LL
		expected bool
	}

	testCases := []testCase{
		{
			name:     "PointInsideSimpleSquare",
			point:    Point2LL{1, 1},
			polygon:  []Point2LL{{0, 0}, {0, 2}, {2, 2}, {2, 0}},
			expected: true,
		},
		{
			name:     "PointToLeftOfQuad",
			point:    Point2LL{-.2, 0.2},
			polygon:  []Point2LL{{.01, 1}, {20, 2}, {20, -2}, {.01, -1}},
			expected: false,
		},
		{
			name:     "PointOutsideSimpleSquare",
			point:    Point2LL{3, 3},
			polygon:  []Point2LL{{0, 0}, {0, 2}, {2, 2}, {2, 0}},
			expected: false,
		},
		{
			name:     "PointByVertex",
			point:    Point2LL{-0.001, 0},
			polygon:  []Point2LL{{0, 0}, {0, 2}, {2, 2}, {2, 0}},
			expected: false,
		},
		{
			name:     "PointOnEdge",
			point:    Point2LL{1, -.001},
			polygon:  []Point2LL{{0, 0}, {0, 2}, {2, 2}, {2, 0}},
			expected: false,
		},
		{
			name:     "PointInsideComplexPolygon",
			point:    Point2LL{3, 3},
			polygon:  []Point2LL{{0, 0}, {0, 6}, {6, 6}, {6, 0}, {3, 3}},
			expected: true,
		},
		{
			name:     "PointOutsideComplexPolygon",
			point:    Point2LL{7, 7},
			polygon:  []Point2LL{{0, 0}, {0, 6}, {6, 6}, {6, 0}, {3, 3}},
			expected: false,
		},
		{
			name:     "NoVertices",
			point:    Point2LL{0, 0},
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := PointInPolygon2LL(tc.point, tc.polygon)
			if result != tc.expected {
				t.Errorf("Expected %v, got %v for point %v and polygon %v",
					tc.expected, result, tc.point, tc.polygon)
			}

			pts := util.MapSlice(tc.polygon, func(p Point2LL) [2]float32 { return p })
			if got := PointInPolygon(tc.point, pts); got != tc.expected {
				t.Errorf("PointInPolygon: expected %v, got %v", tc.expected, got)
			}
		})
	}
}

// BenchmarkPointInPolygon tests points against a polygon with the median
// number of vertices of an MVA chart's.
func BenchmarkPointInPolygon(b *testing.B) {
	pts := make([][2]float32, 116)
	for i := range pts {
		angle := 2 * Pi * float32(i) / float32(len(pts))
		pts[i] = Scale2f(SinCos(angle), 1+0.3*Sin(7*angle))
	}
	i := 0
	for b.Loop() {
		i++
		PointInPolygon([2]float32{0.2, float32(i%100)/50 - 1}, pts)
	}
}

func TestSegmentIntersectsPolygonEdges2LL(t *testing.T) {
	square := []Point2LL{{0, 0}, {0, 2}, {2, 2}, {2, 0}}
	// An L whose notch is the square from (1, 1) to (2, 2).
	ell := []Point2LL{{0, 0}, {0, 2}, {1, 2}, {1, 1}, {2, 1}, {2, 0}}

	for _, tc := range []struct {
		name    string
		a, b    Point2LL
		polygon []Point2LL
		want    bool
	}{
		{"through", Point2LL{-1, 1}, Point2LL{3, 1}, square, true},
		{"misses", Point2LL{-1, 3}, Point2LL{3, 2.5}, square, false},
		{"starts inside", Point2LL{1, 1}, Point2LL{3, 3}, square, true},
		{"ends inside", Point2LL{3, 3}, Point2LL{1, 1}, square, true},
		{"entirely inside", Point2LL{0.5, 0.5}, Point2LL{1.5, 1.5}, square, false},
		{"a point inside", Point2LL{1, 1}, Point2LL{1, 1}, square, false},
		{"touches a corner", Point2LL{-1, 3}, Point2LL{1, 1}, []Point2LL{{0, 0}, {0, 2}, {-2, 2}}, true},
		{"across the notch", Point2LL{1.2, 1.5}, Point2LL{1.8, 1.5}, ell, false},
		{"into the notch and through", Point2LL{1.5, 1.5}, Point2LL{1.5, -1}, ell, true},
		{"along an edge's line past it", Point2LL{0, 3}, Point2LL{0, 4}, square, false},
		{"no vertices", Point2LL{-1, 1}, Point2LL{3, 1}, nil, false},
	} {
		if got := SegmentIntersectsPolygonEdges2LL(tc.a, tc.b, tc.polygon); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}

	// A segment that starts outside the polygon and has a point inside it
	// must cross an edge.
	r := rand.Make()
	for range 256 {
		coord := func() float32 { return -1 + 4*r.Float32() }
		a, b := Point2LL{coord(), coord()}, Point2LL{coord(), coord()}
		for _, poly := range [][]Point2LL{square, ell} {
			if PointInPolygon2LL(a, poly) {
				continue
			}
			sampled := false
			for i := range 1000 {
				sampled = sampled || PointInPolygon2LL(Lerp2f(float32(i)/999, a, b), poly)
			}
			if sampled && !SegmentIntersectsPolygonEdges2LL(a, b, poly) {
				t.Errorf("segment %v-%v passes into %v but crosses no edge", a, b, poly)
			}
		}
	}
}

func TestPointSegmentDistance(t *testing.T) {
	refSampled := func(p, v, w [2]float32) float32 {
		const n = 16384
		dmin := float32(1e30)
		for i := range n {
			t := float32(i) / float32(n-1)
			pp := Lerp2f(t, v, w)
			dmin = min(dmin, Distance2f(pp, p))
		}
		return dmin
	}

	cases := []struct {
		p, v, w [2]float32
		dist    float32
	}{
		{p: [2]float32{1, 1}, v: [2]float32{0, 0}, w: [2]float32{2, 2}, dist: 0},
		{p: [2]float32{-2, -2}, v: [2]float32{-1, -1}, w: [2]float32{2, 2}, dist: 1.414214},
	}

	for _, c := range cases {
		ref := c.dist
		if ref < 0 {
			ref = refSampled(c.p, c.v, c.w)
		}

		d := PointSegmentDistance(c.p, c.v, c.w)
		if Abs(d-ref) > .001 {
			t.Errorf("p %v v %v w %v expected %f got %f", c.p, c.v, c.w, ref, d)
		}
	}

	// Do some randoms
	r := rand.Make()
	for range 32 {
		r := func() float32 { return -10 + 20*r.Float32() }
		p := [2]float32{r(), r()}
		v := [2]float32{r(), r()}
		w := [2]float32{r(), r()}
		ref := refSampled(p, v, w)
		d := PointSegmentDistance(p, v, w)
		if Abs(d-ref) > .001 {
			t.Errorf("p %v v %v w %v expected %f got %f", p, v, w, ref, d)
		}
	}
}

func TestSegmentSegmentIntersect(t *testing.T) {
	type Test struct {
		name     string
		p1, p2   [2]float32
		p3, p4   [2]float32
		expected bool
		point    [2]float32 // expected intersection point if intersects
	}

	tests := []Test{
		{
			name:     "intersecting segments",
			p1:       [2]float32{0, 0},
			p2:       [2]float32{4, 4},
			p3:       [2]float32{0, 4},
			p4:       [2]float32{4, 0},
			expected: true,
			point:    [2]float32{2, 2},
		},
		{
			name:     "non-intersecting segments",
			p1:       [2]float32{0, 0},
			p2:       [2]float32{1, 1},
			p3:       [2]float32{2, 2},
			p4:       [2]float32{3, 3},
			expected: false,
		},
		{
			name:     "parallel segments",
			p1:       [2]float32{0, 0},
			p2:       [2]float32{2, 0},
			p3:       [2]float32{0, 1},
			p4:       [2]float32{2, 1},
			expected: false,
		},
		{
			name:     "segments that would intersect if extended",
			p1:       [2]float32{0, 0},
			p2:       [2]float32{1, 0},
			p3:       [2]float32{2, -1},
			p4:       [2]float32{2, 1},
			expected: false,
		},
		{
			name:     "runway intersection example",
			p1:       [2]float32{0, 0},  // Runway 1 start
			p2:       [2]float32{10, 0}, // Runway 1 end
			p3:       [2]float32{5, -5}, // Runway 2 start
			p4:       [2]float32{5, 5},  // Runway 2 end
			expected: true,
			point:    [2]float32{5, 0},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			point, intersects := SegmentSegmentIntersect(test.p1, test.p2, test.p3, test.p4)

			if intersects != test.expected {
				t.Errorf("Expected intersection %v, got %v", test.expected, intersects)
			}

			if test.expected && intersects {
				const tolerance = 1e-5
				if Abs(point[0]-test.point[0]) > tolerance || Abs(point[1]-test.point[1]) > tolerance {
					t.Errorf("Expected intersection point %v, got %v", test.point, point)
				}
			}
		})
	}
}

func TestRaySegmentIntersect(t *testing.T) {
	type Test struct {
		name     string
		org      [2]float32
		dir      [2]float32
		p0, p1   [2]float32
		expected bool
		point    [2]float32
		rayT     float32
		segT     float32
	}

	tests := []Test{
		{
			name:     "ray crosses segment ahead",
			org:      [2]float32{0, 0},
			dir:      [2]float32{1, 0},
			p0:       [2]float32{2, -1},
			p1:       [2]float32{2, 1},
			expected: true,
			point:    [2]float32{2, 0},
			rayT:     2,
			segT:     0.5,
		},
		{
			name:     "segment is behind ray origin",
			org:      [2]float32{0, 0},
			dir:      [2]float32{1, 0},
			p0:       [2]float32{-2, -1},
			p1:       [2]float32{-2, 1},
			expected: false,
		},
		{
			name:     "line intersection falls outside segment",
			org:      [2]float32{0, 0},
			dir:      [2]float32{1, 0},
			p0:       [2]float32{2, 2},
			p1:       [2]float32{2, 3},
			expected: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			point, rayT, segT, ok := RaySegmentIntersect(test.org, test.dir, test.p0, test.p1)
			if ok != test.expected {
				t.Fatalf("expected intersection %v, got %v", test.expected, ok)
			}
			if !ok {
				return
			}

			const tolerance = 1e-5
			if Abs(point[0]-test.point[0]) > tolerance || Abs(point[1]-test.point[1]) > tolerance {
				t.Fatalf("expected point %v, got %v", test.point, point)
			}
			if Abs(rayT-test.rayT) > tolerance {
				t.Fatalf("expected rayT %f, got %f", test.rayT, rayT)
			}
			if Abs(segT-test.segT) > tolerance {
				t.Fatalf("expected segT %f, got %f", test.segT, segT)
			}
		})
	}
}

func TestIntersectRayWithRoute(t *testing.T) {
	// Anchor at the equator so nmPerLongitude is ~60 (same scale as latitude).
	// A 0.01° step is ~0.6nm; these tests don't care about exact distances,
	// only counts and segment indices.
	route := []Point2LL{
		{-0.10, 0},
		{0.10, 0},
		{0.10, 0.20},
	}

	t.Run("straight route crossed once", func(t *testing.T) {
		// Ray from just above the first segment, heading south (180°), crosses segment 0.
		hits := IntersectRayWithRoute(Point2LL{0, 0.05}, 180, route)
		if len(hits) != 1 {
			t.Fatalf("expected 1 hit, got %d", len(hits))
		}
		if hits[0].Index != 0 {
			t.Errorf("expected segment 0, got %d", hits[0].Index)
		}
		if Abs(hits[0].SegT-0.5) > 1e-3 {
			t.Errorf("expected segT ~0.5, got %f", hits[0].SegT)
		}
	})

	t.Run("ray misses route", func(t *testing.T) {
		// Ray going north from far west — doesn't cross any segment.
		hits := IntersectRayWithRoute(Point2LL{-0.50, -0.10}, 0, route)
		if len(hits) != 0 {
			t.Errorf("expected 0 hits, got %d", len(hits))
		}
	})

	t.Run("ray crosses two segments (L-shape)", func(t *testing.T) {
		// Ray from southwest heading northeast should cross both segment 0 (horizontal)
		// and segment 1 (vertical).
		hits := IntersectRayWithRoute(Point2LL{-0.05, -0.05}, 45, route)
		if len(hits) != 2 {
			t.Fatalf("expected 2 hits, got %d", len(hits))
		}
		if hits[0].Index != 0 || hits[1].Index != 1 {
			t.Errorf("expected hits on segments 0 and 1, got %d and %d", hits[0].Index, hits[1].Index)
		}
	})

	t.Run("origin on segment endpoint", func(t *testing.T) {
		// Ray originating at a segment endpoint heading along the segment.
		hits := IntersectRayWithRoute(Point2LL{-0.10, 0}, 90, route)
		if len(hits) == 0 {
			t.Fatal("expected at least one hit")
		}
	})

	t.Run("too-short route returns nil", func(t *testing.T) {
		hits := IntersectRayWithRoute(Point2LL{0, 0}, 90, []Point2LL{{0, 0}})
		if hits != nil {
			t.Errorf("expected nil, got %v", hits)
		}
	})
}

func TestIntersectPolylines(t *testing.T) {
	// Anchor at the equator so nmPerLongitude is ~60 (same scale as latitude).
	t.Run("X crossing", func(t *testing.T) {
		a := []Point2LL{{-0.10, 0}, {0.10, 0}}
		b := []Point2LL{{0, -0.10}, {0, 0.10}}
		crossings := IntersectPolylines(a, b)
		if len(crossings) != 1 {
			t.Fatalf("expected 1 crossing, got %d", len(crossings))
		}
		c := crossings[0]
		if Abs(c.TA-0.5) > 1e-3 || Abs(c.TB-0.5) > 1e-3 {
			t.Errorf("expected TA and TB ~0.5, got %f and %f", c.TA, c.TB)
		}
		if Abs(c.Location[0]) > 1e-3 || Abs(c.Location[1]) > 1e-3 {
			t.Errorf("expected crossing at the origin, got %v", c.Location)
		}
	})

	t.Run("parallel polylines", func(t *testing.T) {
		a := []Point2LL{{-0.10, 0}, {0.10, 0}}
		b := []Point2LL{{-0.10, 0.05}, {0.10, 0.05}}
		if crossings := IntersectPolylines(a, b); len(crossings) != 0 {
			t.Errorf("expected no crossings, got %v", crossings)
		}
	})

	t.Run("coincident polylines", func(t *testing.T) {
		a := []Point2LL{{-0.10, 0}, {0.10, 0}}
		if crossings := IntersectPolylines(a, a); len(crossings) != 0 {
			t.Errorf("expected no crossings, got %v", crossings)
		}
	})

	t.Run("zigzag crossed twice", func(t *testing.T) {
		a := []Point2LL{{-0.10, 0}, {0.30, 0}}
		b := []Point2LL{{0, 0.05}, {0.05, -0.05}, {0.10, 0.05}}
		crossings := IntersectPolylines(a, b)
		if len(crossings) != 2 {
			t.Fatalf("expected 2 crossings, got %d", len(crossings))
		}
		if crossings[0].TA >= crossings[1].TA {
			t.Errorf("expected crossings ordered along a, got TA %f then %f",
				crossings[0].TA, crossings[1].TA)
		}
		if crossings[0].TB > 1 || crossings[1].TB < 1 {
			t.Errorf("expected crossings on b's segments 0 and 1, got TB %f and %f",
				crossings[0].TB, crossings[1].TB)
		}
	})

	t.Run("too-short polyline returns nil", func(t *testing.T) {
		a := []Point2LL{{-0.10, 0}, {0.10, 0}}
		if crossings := IntersectPolylines(a, []Point2LL{{0, 0}}); crossings != nil {
			t.Errorf("expected nil, got %v", crossings)
		}
	})
}

func TestSplitSelfIntersectingPolygon(t *testing.T) {
	approxEqual := func(a, b [2]float32) bool {
		const eps = 1e-4
		return Abs(a[0]-b[0]) < eps && Abs(a[1]-b[1]) < eps
	}

	polyContains := func(poly []Point2LL, pt [2]float32) bool {
		for _, v := range poly {
			if approxEqual(v, pt) {
				return true
			}
		}
		return false
	}

	t.Run("simple triangle", func(t *testing.T) {
		tri := []Point2LL{{0, 0}, {1, 0}, {0, 1}}
		result := SplitSelfIntersectingPolygon(tri)
		if len(result) != 1 {
			t.Fatalf("expected 1 polygon, got %d", len(result))
		}
		if len(result[0]) != 3 {
			t.Fatalf("expected 3 vertices, got %d", len(result[0]))
		}
	})

	t.Run("simple square", func(t *testing.T) {
		sq := []Point2LL{{0, 0}, {2, 0}, {2, 2}, {0, 2}}
		result := SplitSelfIntersectingPolygon(sq)
		if len(result) != 1 {
			t.Fatalf("expected 1 polygon, got %d", len(result))
		}
		if len(result[0]) != 4 {
			t.Fatalf("expected 4 vertices, got %d", len(result[0]))
		}
	})

	t.Run("bowtie", func(t *testing.T) {
		// Edges (0,0)-(2,2) and (2,0)-(0,2) cross at (1,1).
		bowtie := []Point2LL{{0, 0}, {2, 2}, {2, 0}, {0, 2}}
		result := SplitSelfIntersectingPolygon(bowtie)
		if len(result) != 2 {
			t.Fatalf("expected 2 polygons, got %d", len(result))
		}
		// Both sub-polygons should be triangles containing (1,1).
		for i, poly := range result {
			if len(poly) != 3 {
				t.Errorf("polygon %d: expected 3 vertices, got %d", i, len(poly))
			}
			if !polyContains(poly, [2]float32{1, 1}) {
				t.Errorf("polygon %d: expected intersection point (1,1)", i)
			}
		}
	})

	t.Run("figure-eight 5 vertices", func(t *testing.T) {
		// Pentagon-like shape with one crossing: edges (1,0)-(0,2) and (2,2)-(0,1) cross.
		poly := []Point2LL{{0, 0}, {1, 0}, {0, 2}, {2, 2}, {0, 1}}
		result := SplitSelfIntersectingPolygon(poly)
		if len(result) < 2 {
			t.Fatalf("expected at least 2 polygons, got %d", len(result))
		}
		// Total vertex count across all sub-polygons should exceed the
		// original because the intersection point is added to both halves.
		totalVerts := util.ReduceSlice(result, 0, func(p []Point2LL, n int) int { return n + len(p) })
		if totalVerts < len(poly)+1 {
			t.Errorf("expected more total vertices than original (%d), got %d", len(poly), totalVerts)
		}
	})
}

func TestExtent2DIntersect(t *testing.T) {
	a := Extent2D{P0: [2]float32{0, 0}, P1: [2]float32{10, 10}}
	b := Extent2D{P0: [2]float32{5, 5}, P1: [2]float32{15, 15}}
	got := Intersect(a, b)
	want := Extent2D{P0: [2]float32{5, 5}, P1: [2]float32{10, 10}}
	if got != want {
		t.Errorf("overlap: got %+v, want %+v", got, want)
	}
	if got.IsEmpty() {
		t.Errorf("overlap: IsEmpty=true, want false")
	}

	// Disjoint along x: result has P1[0] < P0[0].
	c := Extent2D{P0: [2]float32{20, 0}, P1: [2]float32{30, 10}}
	if r := Intersect(a, c); !r.IsEmpty() {
		t.Errorf("disjoint x: IsEmpty=false (%+v), want true", r)
	}

	// Edge-touching counts as empty (zero area).
	d := Extent2D{P0: [2]float32{10, 0}, P1: [2]float32{20, 10}}
	if r := Intersect(a, d); !r.IsEmpty() {
		t.Errorf("edge-touch: IsEmpty=false (%+v), want true", r)
	}

	// One fully containing the other returns the inner.
	inner := Extent2D{P0: [2]float32{2, 2}, P1: [2]float32{4, 4}}
	if r := Intersect(a, inner); r != inner {
		t.Errorf("contained: got %+v, want %+v", r, inner)
	}
}

func TestExtent2DUnion(t *testing.T) {
	a := Extent2D{P0: [2]float32{0, 5}, P1: [2]float32{10, 10}}
	b := Extent2D{P0: [2]float32{5, 0}, P1: [2]float32{15, 8}}
	want := Extent2D{P0: [2]float32{0, 0}, P1: [2]float32{15, 10}}
	if got := a.Union(b); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := EmptyExtent2D().Union(a); got != a {
		t.Errorf("with an empty extent: got %+v, want %+v", got, a)
	}
	if got := a.Union(EmptyExtent2D()); got != a {
		t.Errorf("with an empty extent: got %+v, want %+v", got, a)
	}
}

func TestRayCircleIntersect(t *testing.T) {
	// Origin inside the circle: one root behind, one ahead.
	t0, t1, ok := RayCircleIntersect([2]float32{-1, 0}, [2]float32{1, 0}, [2]float32{0, 0}, 3)
	if !ok || Abs(t0+2) > 1e-4 || Abs(t1-4) > 1e-4 {
		t.Errorf("inside: got %v %v %v", t0, t1, ok)
	}

	// Origin outside, ray through the circle: both roots ahead.
	t0, t1, ok = RayCircleIntersect([2]float32{0, -10}, [2]float32{0, 1}, [2]float32{0, 0}, 3)
	if !ok || Abs(t0-7) > 1e-4 || Abs(t1-13) > 1e-4 {
		t.Errorf("outside: got %v %v %v", t0, t1, ok)
	}

	// Origin outside, circle behind: both roots negative.
	t0, t1, ok = RayCircleIntersect([2]float32{0, 10}, [2]float32{0, 1}, [2]float32{0, 0}, 3)
	if !ok || t0 >= 0 || t1 >= 0 {
		t.Errorf("behind: got %v %v %v", t0, t1, ok)
	}

	// Line misses the circle.
	if _, _, ok = RayCircleIntersect([2]float32{0, -10}, [2]float32{1, 0}, [2]float32{0, 0}, 3); ok {
		t.Errorf("miss: expected no intersection")
	}
}
