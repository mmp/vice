// math/geom.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package math

import (
	"cmp"
	"iter"
	gomath "math"
	"slices"
	"sort"
)

///////////////////////////////////////////////////////////////////////////
// Extent2D

// Extent2D represents a 2D bounding box with the two vertices at its
// opposite minimum and maximum corners.
type Extent2D struct {
	P0, P1 [2]float32
}

// EmptyExtent2D returns an Extent2D representing an empty bounding box.
func EmptyExtent2D() Extent2D {
	// Degenerate bounds
	return Extent2D{P0: [2]float32{1e30, 1e30}, P1: [2]float32{-1e30, -1e30}}
}

// Extent2DFromPoints returns an Extent2D that bounds all of the provided
// points.
func Extent2DFromPoints(pts [][2]float32) Extent2D {
	e := EmptyExtent2D()
	for _, p := range pts {
		for d := range 2 {
			if p[d] < e.P0[d] {
				e.P0[d] = p[d]
			}
			if p[d] > e.P1[d] {
				e.P1[d] = p[d]
			}
		}
	}
	return e
}

// Extent2DFromP2LLs returns an Extent2D that bounds all of the provided
// points.
func Extent2DFromP2LLs(pts []Point2LL) Extent2D {
	return Extent2DFromSeq(slices.Values(pts))
}

func Extent2DFromSeq(it iter.Seq[Point2LL]) Extent2D {
	e := EmptyExtent2D()
	for p := range it {
		for d := range 2 {
			if p[d] < e.P0[d] {
				e.P0[d] = p[d]
			}
			if p[d] > e.P1[d] {
				e.P1[d] = p[d]
			}
		}
	}
	return e
}

func (e Extent2D) Width() float32 {
	return e.P1[0] - e.P0[0]
}

func (e Extent2D) Height() float32 {
	return e.P1[1] - e.P0[1]
}

func (e Extent2D) Center() [2]float32 {
	return [2]float32{(e.P0[0] + e.P1[0]) / 2, (e.P0[1] + e.P1[1]) / 2}
}

// Expand expands the extent by the given distance in all directions.
func (e Extent2D) Expand(d float32) Extent2D {
	return Extent2D{
		P0: [2]float32{e.P0[0] - d, e.P0[1] - d},
		P1: [2]float32{e.P1[0] + d, e.P1[1] + d}}
}

func (e Extent2D) Inside(p [2]float32) bool {
	return p[0] >= e.P0[0] && p[0] <= e.P1[0] && p[1] >= e.P0[1] && p[1] <= e.P1[1]
}

// Overlaps returns true if the two provided Extent2Ds overlap.
func Overlaps(a Extent2D, b Extent2D) bool {
	x := (a.P1[0] >= b.P0[0]) && (a.P0[0] <= b.P1[0])
	y := (a.P1[1] >= b.P0[1]) && (a.P0[1] <= b.P1[1])
	return x && y
}

// Intersect returns the rectangle that is the intersection of a and b. If
// the inputs do not overlap, the returned extent has P1 < P0 and IsEmpty
// returns true.
func Intersect(a, b Extent2D) Extent2D {
	return Extent2D{
		P0: [2]float32{max(a.P0[0], b.P0[0]), max(a.P0[1], b.P0[1])},
		P1: [2]float32{min(a.P1[0], b.P1[0]), min(a.P1[1], b.P1[1])},
	}
}

// IsEmpty returns true if the extent has no positive area; i.e., its
// width or height is zero or negative.
func (e Extent2D) IsEmpty() bool {
	return e.P1[0] <= e.P0[0] || e.P1[1] <= e.P0[1]
}

// Corners returns the 4 corners of the associated box in counter-clockwise order.
func (e Extent2D) Corners() [][2]float32 {
	return [][2]float32{e.P0, {e.P1[0], e.P0[1]}, e.P1, {e.P0[0], e.P1[1]}}
}

func Union(e Extent2D, p [2]float32) Extent2D {
	e.P0[0] = min(e.P0[0], p[0])
	e.P0[1] = min(e.P0[1], p[1])
	e.P1[0] = max(e.P1[0], p[0])
	e.P1[1] = max(e.P1[1], p[1])
	return e
}

// Union returns the extent that bounds both e and b. The union with
// EmptyExtent2D is the other extent.
func (e Extent2D) Union(b Extent2D) Extent2D {
	return Extent2D{
		P0: [2]float32{min(e.P0[0], b.P0[0]), min(e.P0[1], b.P0[1])},
		P1: [2]float32{max(e.P1[0], b.P1[0]), max(e.P1[1], b.P1[1])},
	}
}

// ClosestPointInBox returns the closest point to p that is inside the
// Extent2D.  (If p is already inside it, then it is returned.)
func (e Extent2D) ClosestPointInBox(p [2]float32) [2]float32 {
	return [2]float32{Clamp(p[0], e.P0[0], e.P1[0]), Clamp(p[1], e.P0[1], e.P1[1])}
}

// IntersectRay find the intersections of the ray with given origin and
// direction with the Extent2D.  The returned Boolean value indicates
// whether an intersection was found.  If true, the two returned
// floating-point values give the parametric distances along the ray where
// the intersections occurred.
func (e Extent2D) IntersectRay(org, dir [2]float32) (bool, float32, float32) {
	t0, t1 := float32(0), float32(1e30)
	tx0 := (e.P0[0] - org[0]) / dir[0]
	tx1 := (e.P1[0] - org[0]) / dir[0]
	tx0, tx1 = min(tx0, tx1), max(tx0, tx1)
	t0 = max(t0, tx0)
	t1 = min(t1, tx1)

	ty0 := (e.P0[1] - org[1]) / dir[1]
	ty1 := (e.P1[1] - org[1]) / dir[1]
	ty0, ty1 = min(ty0, ty1), max(ty0, ty1)
	t0 = max(t0, ty0)
	t1 = min(t1, ty1)

	return t0 < t1, t0, t1
}

func (e Extent2D) Offset(p [2]float32) Extent2D {
	return Extent2D{P0: Add2f(e.P0, p), P1: Add2f(e.P1, p)}
}

func (e Extent2D) Scale(s float32) Extent2D {
	return Extent2D{P0: Scale2f(e.P0, s), P1: Scale2f(e.P1, s)}
}

func (e Extent2D) Lerp(p [2]float32) [2]float32 {
	return [2]float32{Lerp(p[0], e.P0[0], e.P1[0]), Lerp(p[1], e.P0[1], e.P1[1])}
}

///////////////////////////////////////////////////////////////////////////
// Geometry

// LineLineIntersect returns the intersection point of the two lines
// specified by the vertices (p1f, p2f) and (p3f, p4f).  An additional
// returned Boolean value indicates whether a valid intersection was found.
// (There's no intersection for parallel lines, and none may be found in
// cases with tricky numerics.)
func LineLineIntersect(p1f, p2f, p3f, p4f [2]float32) ([2]float32, bool) {
	// It's important to do this in float64, given differences of
	// similar-ish values...
	p1 := [2]float64{float64(p1f[0]), float64(p1f[1])}
	p2 := [2]float64{float64(p2f[0]), float64(p2f[1])}
	p3 := [2]float64{float64(p3f[0]), float64(p3f[1])}
	p4 := [2]float64{float64(p4f[0]), float64(p4f[1])}

	d12 := [2]float64{p1[0] - p2[0], p1[1] - p2[1]}
	d34 := [2]float64{p3[0] - p4[0], p3[1] - p4[1]}
	denom := d12[0]*d34[1] - d12[1]*d34[0]
	if gomath.Abs(denom) < 1e-5 { // TODO: threshold?
		return [2]float32{}, false
	}
	numx := (p1[0]*p2[1]-p1[1]*p2[0])*(p3[0]-p4[0]) - (p1[0]-p2[0])*(p3[0]*p4[1]-p3[1]*p4[0])
	numy := (p1[0]*p2[1]-p1[1]*p2[0])*(p3[1]-p4[1]) - (p1[1]-p2[1])*(p3[0]*p4[1]-p3[1]*p4[0])

	return [2]float32{float32(numx / denom), float32(numy / denom)}, true
}

// SegmentSegmentIntersect returns the intersection point of the two line segments
// specified by the vertices (p1, p2) and (p3, p4). An additional returned Boolean
// value indicates whether a valid intersection was found within both segments.
func SegmentSegmentIntersect(p1, p2, p3, p4 [2]float32) ([2]float32, bool) {
	// First check if the infinite lines intersect
	p, ok := LineLineIntersect(p1, p2, p3, p4)
	if !ok {
		return [2]float32{}, false
	}

	// See if the intersection point is within the bounding boxes of both segments.
	b0 := Extent2DFromPoints([][2]float32{p1, p2})
	b1 := Extent2DFromPoints([][2]float32{p3, p4})

	return p, b0.Inside(p) && b1.Inside(p)
}

// RaySegmentIntersect returns the intersection point of the ray org+dir*t with the
// segment p0+(p1-p0)*u. The returned values include the ray parameter t and the
// segment parameter u.
func RaySegmentIntersect(org, dir, p0, p1 [2]float32) ([2]float32, float32, float32, bool) {
	org64 := [2]float64{float64(org[0]), float64(org[1])}
	dir64 := [2]float64{float64(dir[0]), float64(dir[1])}
	p064 := [2]float64{float64(p0[0]), float64(p0[1])}
	p164 := [2]float64{float64(p1[0]), float64(p1[1])}

	seg64 := [2]float64{p164[0] - p064[0], p164[1] - p064[1]}
	denom := dir64[0]*seg64[1] - dir64[1]*seg64[0]
	if gomath.Abs(denom) < 1e-5 {
		return [2]float32{}, 0, 0, false
	}

	diff64 := [2]float64{p064[0] - org64[0], p064[1] - org64[1]}
	rayT64 := (diff64[0]*seg64[1] - diff64[1]*seg64[0]) / denom
	segT64 := (diff64[0]*dir64[1] - diff64[1]*dir64[0]) / denom

	const epsilon = 1e-4
	if rayT64 < -epsilon || segT64 < -epsilon || segT64 > 1+epsilon {
		return [2]float32{}, 0, 0, false
	}

	rayT := float32(rayT64)
	segT := float32(segT64)
	rayT = max(rayT, 0)
	segT = Clamp(segT, 0, 1)
	return [2]float32{
		float32(org64[0] + dir64[0]*float64(rayT)),
		float32(org64[1] + dir64[1]*float64(rayT)),
	}, rayT, segT, true
}

// RayCircleIntersect returns the parameters t0 <= t1 where the ray
// org+dir*t crosses the circle; ok is false if the ray's line misses it. A
// negative parameter is behind the origin.
func RayCircleIntersect(org, dir, center [2]float32, radius float32) (t0, t1 float32, ok bool) {
	// Solve |org + dir*t - center|^2 = radius^2 for t.
	d := Sub2f(org, center)
	a := Dot(dir, dir)
	b := 2 * Dot(d, dir)
	c := Dot(d, d) - radius*radius
	disc := b*b - 4*a*c
	if a == 0 || disc < 0 {
		return 0, 0, false
	}
	sq := Sqrt(disc)
	return (-b - sq) / (2 * a), (-b + sq) / (2 * a), true
}

// RayRouteIntersection describes a single point where a ray crosses a
// polyline segment. Index is the segment index in the polyline (the segment
// runs from route[Index] to route[Index+1]); SegT is the 0..1 parameter along
// that segment. Callers that need the nautical-mile distance from the ray
// origin compute it from (origin, Location) via NMDistance2LL.
type RayRouteIntersection struct {
	Index    int
	SegT     float32
	Location Point2LL
}

// IntersectRayWithRoute returns all segments of the polyline route that the
// ray from origin along the given true heading crosses, in route order.
// Internally converts to a local NM frame anchored at origin so the caller
// does not need to supply nmPerLongitude.
func IntersectRayWithRoute(origin Point2LL, heading TrueHeading, route []Point2LL) []RayRouteIntersection {
	if len(route) < 2 {
		return nil
	}
	nmPerLong := NMPerLongitudeAt(origin)
	originNM := LL2NM(origin, nmPerLong)
	dir := HeadingVector(heading)

	var hits []RayRouteIntersection
	for i := range len(route) - 1 {
		p0 := LL2NM(route[i], nmPerLong)
		p1 := LL2NM(route[i+1], nmPerLong)
		pi, _, segT, ok := RaySegmentIntersect(originNM, dir, p0, p1)
		if !ok {
			continue
		}
		hits = append(hits, RayRouteIntersection{
			Index:    i,
			SegT:     segT,
			Location: NM2LL(pi, nmPerLong),
		})
	}
	return hits
}

// SegmentCrossing describes a point where two polylines cross. TA and TB
// are the parametric positions along each polyline: segment index plus the
// 0-1 fraction along that segment.
type SegmentCrossing struct {
	TA, TB   float32
	Location Point2LL
}

// IntersectPolylines returns all points where the polylines a and b cross,
// in order along a.
func IntersectPolylines(a, b []Point2LL) []SegmentCrossing {
	if len(a) < 2 || len(b) < 2 {
		return nil
	}
	nmPerLong := NMPerLongitudeAt(a[0])
	aNM := make([][2]float32, len(a))
	for i, p := range a {
		aNM[i] = LL2NM(p, nmPerLong)
	}
	bNM := make([][2]float32, len(b))
	for i, p := range b {
		bNM[i] = LL2NM(p, nmPerLong)
	}

	var crossings []SegmentCrossing
	for i := range len(aNM) - 1 {
		dir := Sub2f(aNM[i+1], aNM[i])
		for j := range len(bNM) - 1 {
			p, rayT, segT, ok := RaySegmentIntersect(aNM[i], dir, bNM[j], bNM[j+1])
			// The ray parameter is in units of the a segment's length, so
			// also require the crossing to be within the segment.
			const epsilon = 1e-4
			if !ok || rayT > 1+epsilon {
				continue
			}
			crossings = append(crossings, SegmentCrossing{
				TA:       float32(i) + min(rayT, 1),
				TB:       float32(j) + segT,
				Location: NM2LL(p, nmPerLong),
			})
		}
	}
	slices.SortFunc(crossings, func(x, y SegmentCrossing) int { return cmp.Compare(x.TA, y.TA) })
	return crossings
}

// RayRayMinimumDistance takes two rays p0+d0*t and p1+d1*t and returns the
// value of t where their distance is minimized.
func RayRayMinimumDistance(p0, d0, p1, d1 [2]float32) float32 {
	/*
			Mathematica:
				f[t_] := {ax, ay} + {bx, by} * t
				g[t_] := {cx, cy} + {dx, dy} * t
				d2 = Dot[f[t] - g[t], f[t] - g[t]]
				Solve[D[d2, t] == 0, t]
				CForm[...]
		Then substitute ax -> p0[0], etc.
	*/
	t := (d0[0]*p1[0] + d0[1]*p1[1] - p1[0]*d1[0] + p0[0]*(-d0[0]+d1[0]) - p1[1]*d1[1] + p0[1]*(-d0[1]+d1[1])) /
		((d0[0] * d0[0]) + (d0[1] * d0[1]) - 2*d0[0]*d1[0] + (d1[0] * d1[0]) - 2*d0[1]*d1[1] + (d1[1] * d1[1]))

	return t
}

// SignedPointLineDistance returns the signed distance from the point p to
// the infinite line defined by (p0, p1) where points to the right of the
// line have negative distances.
func SignedPointLineDistance(p, p0, p1 [2]float32) float32 {
	// https://en.wikipedia.org/wiki/Distance_from_a_point_to_a_line
	dx, dy := p1[0]-p0[0], p1[1]-p0[1]
	sq := dx*dx + dy*dy
	if sq == 0 {
		return float32(gomath.Inf(1))
	}
	return (dx*(p0[1]-p[1]) - dy*(p0[0]-p[0])) / Sqrt(sq)
}

// PointLineDistance returns the minimum distance from the point p to the infinite line defined by (p0, p1).
func PointLineDistance(p, p0, p1 [2]float32) float32 {
	return Abs(SignedPointLineDistance(p, p0, p1))
}

// Return minimum distance between line segment vw and point p
// https://stackoverflow.com/a/1501725
func PointSegmentDistance(p, v, w [2]float32) float32 {
	l := Sub2f(v, w)
	l2 := Dot(l, l)
	if l2 == 0 {
		return Length2f(Sub2f(p, v))
	}
	t := Clamp(Dot(Sub2f(p, v), Sub2f(w, v))/l2, 0, 1)
	proj := Add2f(v, Scale2f(Sub2f(w, v), t))
	return Distance2f(p, proj)
}

// ClosestPointOnLine returns the closest point on the (infinite) line to
// the given point p.
func ClosestPointOnLine(line [2][2]float32, p [2]float32) [2]float32 {
	x1, y1 := line[0][0], line[0][1]
	x2, y2 := line[1][0], line[1][1]

	t := (((p[0] - x1) * (x2 - x1)) + ((p[1] - y1) * (y2 - y1))) / ((x2-x1)*(x2-x1) + (y2-y1)*(y2-y1))

	return [2]float32{Lerp(t, x1, x2), Lerp(t, y1, y2)}
}

// Returns the vertex coordinates of an equilateral triangle centered at
// the origin with specified height.
func EquilateralTriangleVertices(height float32) [3][2]float32 {
	const InvSqrt3 = 0.577350269189626
	return [3][2]float32{
		{0, height * 2 / 3},
		{height * InvSqrt3, -height / 3},
		{-height * InvSqrt3, -height / 3},
	}
}

// PointInPolygon checks whether the given point is inside the given polygon;
// it assumes that the last vertex does not repeat the first one, and so includes
// the edge from pts[len(pts)-1] to pts[0] in its test.
func PointInPolygon(p [2]float32, pts [][2]float32) bool {
	if len(pts) == 0 {
		return false
	}
	inside := false
	p0 := pts[len(pts)-1]
	for _, p1 := range pts {
		if (p0[1] <= p[1] && p[1] < p1[1]) || (p1[1] <= p[1] && p[1] < p0[1]) {
			x := p0[0] + (p[1]-p0[1])*(p1[0]-p0[0])/(p1[1]-p0[1])
			if x > p[0] {
				inside = !inside
			}
		}
		p0 = p1
	}
	return inside
}

// LatLonger is a value that denotes a point on the Earth. A Point2LL is one
// itself; so is a type that embeds one to carry something alongside it, such
// as the text the point was written as in a scenario.
type LatLonger interface {
	LatLong() Point2LL
}

func (p Point2LL) LatLong() Point2LL { return p }

func PointInPolygon2LL[T LatLonger](p Point2LL, pts []T) bool {
	if len(pts) == 0 {
		return false
	}
	inside := false
	p0 := pts[len(pts)-1].LatLong()
	for _, pt := range pts {
		p1 := pt.LatLong()
		if (p0[1] <= p[1] && p[1] < p1[1]) || (p1[1] <= p[1] && p[1] < p0[1]) {
			x := p0[0] + (p[1]-p0[1])*(p1[0]-p0[0])/(p1[1]-p0[1])
			if x > p[0] {
				inside = !inside
			}
		}
		p0 = p1
	}
	return inside
}

// SegmentIntersectsPolygonEdges2LL reports whether the segment from a to b
// crosses or touches any edge of the polygon.
func SegmentIntersectsPolygonEdges2LL(a, b Point2LL, pts []Point2LL) bool {
	if len(pts) == 0 {
		return false
	}
	p0 := pts[len(pts)-1]
	for _, p1 := range pts {
		if segmentsIntersect(a, b, p0, p1) {
			return true
		}
		p0 = p1
	}
	return false
}

// segmentsIntersect reports whether the segments (p1, p2) and (p3, p4) have
// a point in common, including where one ends on the other.
func segmentsIntersect(p1, p2, p3, p4 [2]float32) bool {
	if max(p1[0], p2[0]) < min(p3[0], p4[0]) || max(p3[0], p4[0]) < min(p1[0], p2[0]) ||
		max(p1[1], p2[1]) < min(p3[1], p4[1]) || max(p3[1], p4[1]) < min(p1[1], p2[1]) {
		return false
	}
	// Each segment's ends are on opposite sides of the other's line, or on it.
	side := func(a, b, p [2]float32) float32 { return (b[0]-a[0])*(p[1]-a[1]) - (b[1]-a[1])*(p[0]-a[0]) }
	return side(p1, p2, p3)*side(p1, p2, p4) <= 0 && side(p3, p4, p1)*side(p3, p4, p2) <= 0
}

var (
	// So that we can efficiently draw circles with various tessellations,
	// circlePoints caches vertex positions of a unit circle at the origin
	// for specified tessellation rates.
	circlePoints map[int][][2]float32
)

// CirclePoints returns the vertices for a unit circle at the origin
// with the given number of segments; it creates the vertex slice if this
// tessellation rate hasn't been seen before and otherwise returns a
// preexisting one.
func CirclePoints(nsegs int) [][2]float32 {
	if circlePoints == nil {
		circlePoints = make(map[int][][2]float32)
	}
	if _, ok := circlePoints[nsegs]; !ok {
		// Evaluate the vertices of the circle to initialize a new slice.
		var pts [][2]float32
		for d := range nsegs {
			angle := Radians(float32(d) / float32(nsegs) * 360)
			pt := [2]float32{Sin(angle), Cos(angle)}
			pts = append(pts, pt)
		}
		circlePoints[nsegs] = pts
	}

	// One way or another, it's now available in the map.
	return circlePoints[nsegs]
}

// segmentIntersectParam returns the parametric t,u values for the
// intersection of segments (p1,p2) and (p3,p4), plus the intersection
// point. Returns ok=false if the segments are parallel or don't intersect
// in their interiors (i.e., t and u must both be strictly between 0 and 1).
func segmentIntersectParam(p1, p2, p3, p4 Point2LL) (t, u float32, p Point2LL, ok bool) {
	// Work in float64 for numerical stability.
	ax, ay := float64(p2[0]-p1[0]), float64(p2[1]-p1[1])
	bx, by := float64(p4[0]-p3[0]), float64(p4[1]-p3[1])

	denom := ax*by - ay*bx
	if gomath.Abs(denom) < 1e-10 {
		return 0, 0, Point2LL{}, false
	}

	cx, cy := float64(p3[0]-p1[0]), float64(p3[1]-p1[1])
	tf := (cx*by - cy*bx) / denom
	uf := (cx*ay - cy*ax) / denom

	const eps = 1e-6
	if tf <= eps || tf >= 1-eps || uf <= eps || uf >= 1-eps {
		return 0, 0, Point2LL{}, false
	}

	px := float64(p1[0]) + tf*ax
	py := float64(p1[1]) + tf*ay
	return float32(tf), float32(uf), Point2LL{float32(px), float32(py)}, true
}

// SplitSelfIntersectingPolygon decomposes a possibly self-intersecting
// polygon into a slice of simple (non-self-intersecting) polygons. If the
// polygon is already simple, it is returned as a single-element slice.
func SplitSelfIntersectingPolygon(poly []Point2LL) [][]Point2LL {
	n := len(poly)
	if n < 4 {
		return [][]Point2LL{poly}
	}

	// Check all pairs of non-adjacent edges for intersection.
	for i := range n {
		inext := (i + 1) % n
		for j := i + 2; j < n; j++ {
			jnext := (j + 1) % n
			// Skip adjacent edges (they share a vertex).
			if jnext == i {
				continue
			}

			_, _, p, ok := segmentIntersectParam(poly[i], poly[inext], poly[j], poly[jnext])
			if !ok {
				continue
			}

			// Build sub-polygon 1: vertices from inext..j, then P.
			var sub1 []Point2LL
			for k := inext; ; k = (k + 1) % n {
				sub1 = append(sub1, poly[k])
				if k == j {
					break
				}
			}
			sub1 = append(sub1, p)

			// Build sub-polygon 2: vertices from jnext..i, then P.
			var sub2 []Point2LL
			for k := jnext; ; k = (k + 1) % n {
				sub2 = append(sub2, poly[k])
				if k == i {
					break
				}
			}
			sub2 = append(sub2, p)

			// Recursively split each sub-polygon.
			result := SplitSelfIntersectingPolygon(sub1)
			result = append(result, SplitSelfIntersectingPolygon(sub2)...)
			return result
		}
	}

	// No intersections found; polygon is simple.
	return [][]Point2LL{poly}
}

// https://en.wikibooks.org/wiki/Algorithm_Implementation/Geometry/Convex_hull/Monotone_chain
func ConvexHull(points [][2]float32) [][2]float32 {
	n := len(points)
	if n <= 1 {
		return slices.Clone(points)
	}

	sort.Slice(points, func(i, j int) bool {
		if points[i][0] == points[j][0] {
			return points[i][1] < points[j][1]
		}
		return points[i][0] < points[j][0]
	})

	cross := func(o, a, b [2]float32) float32 {
		return (a[0]-o[0])*(b[1]-o[1]) - (a[1]-o[1])*(b[0]-o[0])
	}

	lower := make([][2]float32, 0, n)
	for _, p := range points {
		for len(lower) >= 2 && cross(lower[len(lower)-2], lower[len(lower)-1], p) <= 0 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, p)
	}

	upper := make([][2]float32, 0, n)
	for i := n - 1; i >= 0; i-- {
		p := points[i]
		for len(upper) >= 2 && cross(upper[len(upper)-2], upper[len(upper)-1], p) <= 0 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, p)
	}

	return append(lower[:len(lower)-1], upper[:len(upper)-1]...)
}
