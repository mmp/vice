// sim/vfr_routes.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"cmp"
	"fmt"
	"iter"
	"slices"
	"strconv"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// vfrCeiling returns the highest altitude a VFR flight can be at anywhere in
// the given latitude-longitude bounds and stay under the airspace it avoids.
func (s *Sim) vfrCeiling(area math.Extent2D) int {
	// Each sample finds the airspace within spacing of it, which covers the
	// points between it and its neighbors.
	const spacing float32 = 0.5
	dlat, dlon := spacing/math.NMPerLatitude, spacing/s.State.NmPerLongitude
	ceiling := maxVFRAltitude
	for lat := area.P0[1]; lat <= area.P1[1]; lat += dlat {
		for lon := area.P0[0]; lon <= area.P1[0]; lon += dlon {
			for _, vol := range s.vfrAirspace.Near(math.Point2LL{lon, lat}, spacing) {
				ceiling = min(ceiling, underFloor(vol.Floor))
			}
		}
	}
	return ceiling
}

// vfrPatternAltitude is how far above the field a VFR aircraft flies the
// pattern. vfrPatternMinRoom is the least room it can be squeezed into: below
// that the airspace is down around the base and final legs and there is no
// pattern left to fly.
const vfrPatternAltitude = 1000

const vfrPatternMinRoom = 500

// vfrArrivalArea is where VFR arrivals maneuver at a field: the pattern, the
// 45-degree entry that joins it, the straight-in if they may fly one, and the
// orbit they hold in while the pattern is full. ceiling is the highest
// altitude at which all of it is under the airspace that VFR flights avoid:
// arrivals maneuver at every altitude from the pattern up to it, so they stay
// under the airspace over where they fly rather than passing over it as a
// route may.
// It is zero where there is no room above the pattern for that: entering
// such a field means entering the airspace, which is not something we fly,
// so no VFR is sent there.
type vfrArrivalArea struct {
	orbit      math.Point2LL // the orbit's center before it is scattered
	straightIn bool
	ceiling    int
}

// vfrTerminalCeiling returns the ceiling of the arrival area at ap and
// whether VFR arrivals can go there.
func (s *Sim) vfrTerminalCeiling(ap db.Airport) (int, bool) {
	area := s.vfrArrivalArea(ap)
	return area.ceiling, area.ceiling > 0
}

// vfrArrivalArea returns the arrival area at ap. It depends only on the
// airspace and the field's VFR runway, so it is worked out once per airport.
func (s *Sim) vfrArrivalArea(ap db.Airport) vfrArrivalArea {
	if area, ok := s.vfrArrivalAreas[ap.Id]; ok {
		return area
	}
	area := s.makeVFRArrivalArea(ap)
	s.vfrArrivalAreas[ap.Id] = area
	return area
}

// makeVFRArrivalArea finds the arrival area at ap. The orbit goes where
// there is the most room under the airspace, up to pattern altitude, and
// where arrivals can fly a straight-in if there is such a place, as close as
// possible to vfrOrbitOffset nm right of the runway threshold.
// The candidates for it are 1.5 to 4nm from the middle of the runway, every
// 15 degrees around it, where the scattered orbit stays clear of the
// pattern, the entries, and the straight-in. Arrivals fly the straight-in
// only if it and the way to it from the orbit are under the airspace too.
func (s *Sim) makeVFRArrivalArea(ap db.Airport) vfrArrivalArea {
	rwy, opp, ok := s.vfrRunway(ap.Id)
	if !ok {
		return vfrArrivalArea{ceiling: maxVFRAltitude}
	}
	magneticVariation, nmPerLongitude := s.State.MagneticVariation, s.State.NmPerLongitude
	depHdg := math.MagneticToTrue(rwy.Heading, magneticVariation)
	usual := math.Offset2LL(rwy.Threshold, depHdg+90, vfrOrbitOffset)

	ceilingUnder := func(vols []*av.AirspaceVolume) int {
		return util.ReduceMin(slices.Values(vols), maxVFRAltitude, func(vol *av.AirspaceVolume) int {
			return underFloor(vol.Floor)
		})
	}
	ceilingAlong := func(wps []av.Waypoint) int {
		ceiling := maxVFRAltitude
		for i := 1; i < len(wps); i++ {
			ceiling = min(ceiling, ceilingUnder(s.vfrAirspace.Crossed(wps[i-1].Location, wps[i].Location)))
		}
		return ceiling
	}

	lap := generatePatternLap(rwy, opp, ap.Elevation, maxVFRAltitude, 1, magneticVariation)
	entry := generatePatternEntryWaypoints(rwy, opp, ap.Elevation, maxVFRAltitude, 1, magneticVariation)
	straightIn := generateStraightInWaypoints(rwy, ap.Elevation, maxVFRAltitude, magneticVariation)
	lowest := ap.Elevation + vfrPatternMinRoom
	patternCeiling := min(ceilingAlong(lap), ceilingAlong(entry))
	if patternCeiling < lowest {
		return vfrArrivalArea{orbit: usual}
	}
	straightInCeiling := ceilingAlong(straightIn)

	var flown [][2][2]float32
	for _, wps := range [][]av.Waypoint{lap, entry, straightIn} {
		for i := 1; i < len(wps); i++ {
			flown = append(flown, [2][2]float32{math.LL2NM(wps[i-1].Location, nmPerLongitude),
				math.LL2NM(wps[i].Location, nmPerLongitude)})
		}
	}
	clearOfFlown := func(p math.Point2LL) bool {
		pnm := math.LL2NM(p, nmPerLongitude)
		return !slices.ContainsFunc(flown, func(seg [2][2]float32) bool {
			return math.PointSegmentDistance(pnm, seg[0], seg[1]) < vfrOrbitReach+vfrOrbitClearance
		})
	}

	candidates := []math.Point2LL{usual}
	mid := math.Point2LL(math.Lerp2f(0.5, rwy.Threshold, opp.Threshold))
	for d := float32(1.5); d <= 4; d += 0.25 {
		for hdg := 0; hdg < 360; hdg += 15 {
			candidates = append(candidates, math.Offset2LL(mid, depHdg+math.TrueHeading(hdg), d))
		}
	}
	slices.SortStableFunc(candidates, func(a, b math.Point2LL) int {
		return cmp.Compare(math.NMDistance2LL(a, usual), math.NMDistance2LL(b, usual))
	})

	// More room, up to pattern altitude, matters most, and then being able to
	// fly a straight-in; the candidates are in order of distance from the
	// usual place, so the first of the best is the closest to it.
	fullRoom := ap.Elevation + vfrPatternAltitude
	better := func(a, b vfrArrivalArea) bool {
		return cmp.Or(cmp.Compare(min(a.ceiling, fullRoom), min(b.ceiling, fullRoom)),
			cmp.Compare(util.Select(a.straightIn, 1, 0), util.Select(b.straightIn, 1, 0))) > 0
	}
	best := vfrArrivalArea{orbit: usual}
	for _, c := range candidates {
		if !clearOfFlown(c) {
			continue
		}
		area := vfrArrivalArea{
			orbit: c,
			ceiling: min(patternCeiling, ceilingUnder(s.vfrAirspace.Near(c, vfrOrbitReach)),
				s.vfrOrbitExitCeiling(c, entry[0].Location)),
		}
		if area.ceiling < lowest {
			continue
		}
		if ceiling := min(straightInCeiling, s.vfrOrbitExitCeiling(c, straightIn[0].Location)); ceiling >= lowest {
			area.straightIn = true
			area.ceiling = min(area.ceiling, ceiling)
		}
		if better(area, best) {
			best = area
		}
		if best.ceiling >= fullRoom && best.straightIn {
			break
		}
	}
	return best
}

// vfrOrbitExitCeiling returns the highest altitude that is under the airspace
// VFR flights avoid everywhere between the orbit centered at orbit, including
// its scatter, and entry: an arrival can leave any point of it for entry.
// Those paths fill a disk that shrinks from vfrOrbitReach at the orbit center
// to zero at the entry. Each interval of it is covered with a disk at its
// midpoint, using the interval's largest radius plus half its length so
// there are no gaps. The 0.25nm spacing keeps Near's radius below its 2nm
// limit.
func (s *Sim) vfrOrbitExitCeiling(orbit, entry math.Point2LL) int {
	ceiling := maxVFRAltitude
	distance := math.NMDistance2LL(orbit, entry)
	n := max(1, int(math.Ceil(distance/0.25)))
	for i := range n {
		p := math.Point2LL(math.Lerp2f((float32(i)+0.5)/float32(n), orbit, entry))
		radius := (1-float32(i)/float32(n))*vfrOrbitReach + distance/(2*float32(n))
		for _, vol := range s.vfrAirspace.Near(p, radius) {
			ceiling = min(ceiling, underFloor(vol.Floor))
		}
	}
	return ceiling
}

// underFloor returns the altitude a VFR flight flies under airspace with the
// given floor.
func underFloor(floor int) int {
	return (floor - vfrShelfBuffer) / vfrShelfIncrement * vfrShelfIncrement
}

// clearAltitude returns the highest altitude at or below alt at which a VFR
// flight is clear of the given volumes, treating them as if they were
// stacked over one point. The flight passes over the volumes whose ceilings
// are below it and that passOver allows, and under the rest. It returns zero
// if there is no such altitude above the ground.
func clearAltitude(vols []*av.AirspaceVolume, alt int, passOver func(*av.AirspaceVolume) bool) int {
	for alt > 0 {
		// Drop only as far as the highest floor in the way requires.
		floor, blocked := 0, false
		for _, v := range vols {
			inWay := alt > v.Floor-vfrShelfBuffer && (alt-vfrShelfBuffer < v.Ceiling || !passOver(v))
			if inWay && (!blocked || v.Floor > floor) {
				floor, blocked = v.Floor, true
			}
		}
		if !blocked {
			break
		}
		alt = underFloor(floor)
	}
	return alt
}

// vfrClimbGradient is how many feet a VFR flight is assumed to climb in each
// nm. It is a low estimate, below what light aircraft manage (about 550 for a
// C172), so that slow climbers can do what is asked of them. It is used to
// decide whether a flight near its departure or destination is high enough to
// pass over airspace, and how far ahead of rising terrain a flight has to
// start climbing.
const vfrClimbGradient = 300

// vfrPassOver returns a function that reports whether a VFR flight between
// depap and arrap is sure to be high enough to pass over a volume, given
// vfrClimbGradient: whether everywhere over it the flight is at least
// vfrShelfBuffer above its ceiling. The flight goes under or around a volume
// it may not have climbed above, rather than climbing through it.
func vfrPassOver(depap, arrap db.Airport, cruise int) func(*av.AirspaceVolume) bool {
	return func(v *av.AirspaceVolume) bool {
		lowest := func(ap db.Airport) float32 {
			d := math.NMDistance2LL(v.PolygonBounds.ClosestPointInBox(ap.Location), ap.Location)
			return float32(ap.Elevation) + vfrClimbGradient*d
		}
		low := int(min(float32(cruise), lowest(depap), lowest(arrap)))
		return low-vfrShelfBuffer >= v.Ceiling
	}
}

// routePoint is a point along a VFR route.
type routePoint struct {
	loc math.Point2LL
	wp  int // index in the route's waypoints, or -1 for a point sampled along a leg
}

// sampleRoute returns the waypoints of a route, with points about a mile
// apart along the legs between them.
func sampleRoute(wps []av.Waypoint) []routePoint {
	pts := []routePoint{{wps[0].Location, 0}}
	for i := 1; i < len(wps); i++ {
		for p := range legSamples(wps[i-1].Location, wps[i].Location) {
			pts = append(pts, routePoint{p, -1})
		}
		pts = append(pts, routePoint{wps[i].Location, i})
	}
	return pts
}

// legSamples yields points about a mile apart along the leg from a to b,
// excluding both ends.
func legSamples(a, b math.Point2LL) iter.Seq[math.Point2LL] {
	return func(yield func(math.Point2LL) bool) {
		n := max(1, int(math.NMDistance2LL(a, b)+0.5))
		for i := range n {
			if !yield(math.Lerp2f(float32(i+1)/float32(n+1), a, b)) {
				return
			}
		}
	}
}

// A VFR flight goes around airspace that it can neither pass over nor fly
// under by following a polygon with vfrDetourSides sides that stays
// vfrDetourMargin nm from it. If going around would make its route more than
// vfrMaxDetour times as long, it goes somewhere else instead.
const (
	vfrDetourSides  = 16
	vfrDetourMargin = 1
	vfrMaxDetour    = 1.5
)

// detourAroundAirspace routes a VFR flight around airspace that it avoids
// and can neither fly under nor pass over. Where a leg runs into such
// airspace, the waypoints inside a detourPolygon around it are replaced with
// the polygon's vertices along the shorter way around. If that path runs
// into more airspace, the polygon grows to take it in and the path is found
// again. It reports false if there is no way around: the polygon takes in the
// departure runway or the route's last waypoint, airspace blocks the way from
// that waypoint to the field, or the detours make the route too long.
func (s *Sim) detourAroundAirspace(wps []av.Waypoint, cruise int, depap, arrap db.Airport) ([]av.Waypoint, bool) {
	nmPerLongitude := s.State.NmPerLongitude
	passOver := vfrPassOver(depap, arrap, cruise)
	// inWay returns the volumes along the leg from a to b that the flight
	// must go around. It treats them as if they were stacked over one point;
	// if that leaves no room to fly under them, the flight goes around the
	// volumes that leave no room under them on their own and under the rest.
	// Going around higher shelves as well would take in fields that lie
	// under a shelf between pieces of airspace that come down to the
	// surface. Only if no one volume is that low is every volume below the
	// cruise altitude in the way. The room is measured above the higher of
	// the two fields: a flight held lower than that seldom gets down in time.
	minFloor := max(depap.Elevation, arrap.Elevation) + minVFRShelfRoom
	inWay := func(a, b math.Point2LL) []*av.AirspaceVolume {
		vols := s.vfrAirspace.Crossed(a, b)
		if clearAltitude(vols, cruise, passOver) >= minFloor {
			return nil
		}
		low := util.FilterSlice(vols, func(v *av.AirspaceVolume) bool {
			return clearAltitude([]*av.AirspaceVolume{v}, cruise, passOver) < minFloor
		})
		if len(low) > 0 {
			return low
		}
		return util.FilterSlice(vols, func(v *av.AirspaceVolume) bool { return v.Floor-vfrShelfBuffer < cruise })
	}
	pathLength := func(path []math.Point2LL) float32 {
		var l float32
		for i := 1; i < len(path); i++ {
			l += math.NMDistance2LL(path[i-1], path[i])
		}
		return l
	}
	routeLength := func(wps []av.Waypoint) float32 {
		return pathLength(util.MapSlice(wps, func(wp av.Waypoint) math.Point2LL { return wp.Location }))
	}
	maxLength := vfrMaxDetour * routeLength(wps)

	detourWpNum := 0
	for i := 0; i+1 < len(wps); i++ {
		blocking := inWay(wps[i].Location, wps[i+1].Location)
		if len(blocking) == 0 {
			continue
		}

		poly := makeDetourPolygon(blocking, nmPerLongitude)
		for {
			start, end := i, i+1
			inside := func(j int) bool { return poly.contains(math.LL2NM(wps[j].Location, nmPerLongitude)) }
			for start > 0 && inside(start) {
				start--
			}
			for end < len(wps) && inside(end) {
				end++
			}
			if start == 0 || end == len(wps) {
				return nil, false
			}

			a, b := wps[start].Location, wps[end].Location
			path := []math.Point2LL{a}
			if anm, bnm := math.LL2NM(a, nmPerLongitude), math.LL2NM(b, nmPerLongitude); poly.intersects(anm, bnm) {
				for _, p := range poly.around(anm, bnm) {
					path = append(path, math.NM2LL(p, nmPerLongitude))
				}
			}
			path = append(path, b)
			if pathLength(path) > maxLength {
				return nil, false
			}

			var more []*av.AirspaceVolume
			for j := 1; j < len(path); j++ {
				for _, v := range inWay(path[j-1], path[j]) {
					if !slices.Contains(blocking, v) && !slices.Contains(more, v) {
						more = append(more, v)
					}
				}
			}
			if len(more) > 0 {
				blocking = append(blocking, more...)
				poly = makeDetourPolygon(blocking, nmPerLongitude)
				continue
			}

			detour := util.MapSlice(path[1:len(path)-1], func(p math.Point2LL) av.Waypoint {
				detourWpNum++
				return av.Waypoint{Fix: "_detour" + strconv.Itoa(detourWpNum), Location: p}
			})
			wps = slices.Concat(wps[:start+1], detour, wps[end:])
			i = start + len(detour)
			break
		}
	}
	if len(inWay(wps[len(wps)-1].Location, arrap.Location)) > 0 {
		return nil, false
	}
	return wps, routeLength(wps) <= maxLength
}

// vfrDetourNormals are the outward normals of the sides of a detourPolygon,
// counterclockwise.
var vfrDetourNormals = func() [vfrDetourSides][2]float32 {
	var n [vfrDetourSides][2]float32
	for k := range n {
		a := math.Radians(float32(k) * 360 / vfrDetourSides)
		n[k] = [2]float32{math.Cos(a), math.Sin(a)}
	}
	return n
}()

// detourPolygon is a convex polygon, in nm, around airspace a VFR flight
// detours around. Each side is perpendicular to one of vfrDetourNormals and
// lies vfrDetourMargin past the farthest the airspace reaches in that
// direction.
type detourPolygon [vfrDetourSides]float32

func makeDetourPolygon(vols []*av.AirspaceVolume, nmPerLongitude float32) detourPolygon {
	var d detourPolygon
	first := true
	for _, vol := range vols {
		for _, v := range vol.Vertices {
			p := math.LL2NM(v, nmPerLongitude)
			for k, n := range vfrDetourNormals {
				if reach := math.Dot(p, n) + vfrDetourMargin; first || reach > d[k] {
					d[k] = reach
				}
			}
			first = false
		}
	}
	return d
}

// sees reports whether side k faces p: p lies outside the line along it.
func (d detourPolygon) sees(p [2]float32, k int) bool {
	k = (k + vfrDetourSides) % vfrDetourSides
	return math.Dot(p, vfrDetourNormals[k]) >= d[k]
}

func (d detourPolygon) contains(p [2]float32) bool {
	for k := range d {
		if d.sees(p, k) {
			return false
		}
	}
	return true
}

// vertex returns the vertex where side k meets side k+1.
func (d detourPolygon) vertex(k int) [2]float32 {
	k1 := (k + 1) % vfrDetourSides
	n0, n1 := vfrDetourNormals[k], vfrDetourNormals[k1]
	det := n0[0]*n1[1] - n0[1]*n1[0]
	return [2]float32{(d[k]*n1[1] - n0[1]*d[k1]) / det, (n0[0]*d[k1] - d[k]*n1[0]) / det}
}

// intersects reports whether the segment from a to b passes through the
// polygon.
func (d detourPolygon) intersects(a, b [2]float32) bool {
	// Clip the segment's parametric range to each side's half-plane.
	t0, t1 := float32(0), float32(1)
	ab := math.Sub2f(b, a)
	for k, n := range vfrDetourNormals {
		room, rate := d[k]-math.Dot(a, n), math.Dot(ab, n)
		switch {
		case rate > 0:
			t1 = min(t1, room/rate)
		case rate < 0:
			t0 = max(t0, room/rate)
		case room <= 0:
			return false
		}
	}
	return t0 < t1
}

// around returns the vertices of the shorter way around the polygon from a
// to b, two points outside it on either side.
func (d detourPolygon) around(a, b [2]float32) [][2]float32 {
	const n = vfrDetourSides
	// A point outside the polygon sees a consecutive run of its sides. A path
	// around the polygon from the point leaves it at the vertex at one end of
	// that run.
	seen := func(p [2]float32) (first, last int) {
		for k := range n {
			if d.sees(p, k) && !d.sees(p, k-1) {
				first = k
			}
			if d.sees(p, k) && !d.sees(p, k+1) {
				last = k
			}
		}
		return
	}
	walk := func(from, to, step int) [][2]float32 {
		var path [][2]float32
		for k := from; ; k = (k + step + n) % n {
			path = append(path, d.vertex(k))
			if k == to {
				return path
			}
		}
	}
	length := func(path [][2]float32) float32 {
		l := math.Distance2f(a, path[0]) + math.Distance2f(path[len(path)-1], b)
		for i := 1; i < len(path); i++ {
			l += math.Distance2f(path[i-1], path[i])
		}
		return l
	}

	// Going counterclockwise, the path leaves a at the vertex after the last
	// side a sees and reaches b from the vertex before the first side b sees.
	// Going clockwise is the mirror image.
	af, al := seen(a)
	bf, bl := seen(b)
	ccw := walk(al, (bf+n-1)%n, 1)
	cw := walk((af+n-1)%n, bl, -1)
	return util.Select(length(ccw) < length(cw), ccw, cw)
}

// adjustRouteForShelves holds a VFR route under the airspace it crosses and
// doesn't pass over: the shelves of Class B and C airspace and the like. A
// waypoint beneath a shelf is restricted to the altitude flown under it and, where the
// shelf over a leg changes, waypoints are added so that the aircraft is down
// before it passes under a lower one and stays down until it is out from
// under it. Everywhere else the route keeps its cruise altitude, so a shelf
// near one end of the route doesn't hold the whole flight under it. It
// reports false where there is no room to fly under a shelf at all: the
// field is too close below it, or, if checkTerrain is set, it is below the
// floor that vfrFloor keeps the flight above, so the flight has to go
// somewhere else.
func (s *Sim) adjustRouteForShelves(wps []av.Waypoint, cruise int, depap, arrap db.Airport,
	checkTerrain bool) ([]av.Waypoint, bool) {
	pts := sampleRoute(wps)

	// The altitude to fly at each point: the cruise altitude, or over or
	// under the airspace there.
	passOver := vfrPassOver(depap, arrap, cruise)
	ceiling := util.MapSlice(pts, func(p routePoint) int {
		return clearAltitude(slices.Collect(s.vfrAirspace.Over(p.loc)), cruise, passOver)
	})

	// A shelf's edge lies somewhere between two adjacent points, so at each
	// of them the aircraft must be under the lower of the two: down before
	// the first point beneath a lower shelf and still down at the first
	// point past it.
	held := make([]int, len(pts))
	for i := range pts {
		held[i] = ceiling[i]
		if i > 0 {
			held[i] = min(held[i], ceiling[i-1])
		}
		if i+1 < len(pts) {
			held[i] = min(held[i], ceiling[i+1])
		}
	}

	for i, p := range pts {
		if held[i] == cruise {
			continue
		}
		dDep, dArr := math.NMDistance2LL(p.loc, depap.Location), math.NMDistance2LL(p.loc, arrap.Location)
		nearer := util.Select(dDep < dArr, depap, arrap)
		if held[i] < nearer.Elevation+minVFRShelfRoom {
			return nil, false
		}
		if !checkTerrain {
			continue
		}
		if floor, ok := s.vfrFloor(p.loc, depap, arrap); ok && held[i] < floor {
			return nil, false
		}
	}

	hold := func(wp *av.Waypoint, alt int) {
		if wp.AltitudeRestriction() == nil {
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(alt)))
			return
		}
		wp.AltRestriction.Range[1] = min(wp.AltRestriction.Range[1], float32(alt))
		wp.AltRestriction.Range[0] = min(wp.AltRestriction.Range[0], wp.AltRestriction.Range[1])
	}

	result := make([]av.Waypoint, 0, len(wps)+4)
	shelfWpNum := 0
	for i, p := range pts {
		if p.wp != -1 {
			wp := wps[p.wp]
			if held[i] < cruise {
				hold(&wp, held[i])
			}
			result = append(result, wp)
			continue
		}
		// Between waypoints, only the ends of a stretch held at one altitude
		// need a waypoint: the aircraft must be down by the first and stay
		// down through the last.
		if held[i] == cruise || (held[i] == held[i-1] && held[i] == held[i+1]) {
			continue
		}
		shelfWpNum++
		wp := av.Waypoint{
			Fix:      fmt.Sprintf("_shelf%d@%d", shelfWpNum, held[i]),
			Location: p.loc,
		}
		wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(held[i])))
		result = append(result, wp)
	}
	return result, true
}

// vfrFloors returns vfrFloor at each of the points of a route between depap
// and arrap, or zero where there is none.
func (s *Sim) vfrFloors(pts []routePoint, depap, arrap db.Airport) []int {
	return util.MapSlice(pts, func(p routePoint) int {
		f, _ := s.vfrFloor(p.loc, depap, arrap)
		return f
	})
}

// vfrTerrainIncrement is the step between the altitudes of the restrictions
// adjustRouteForTerrain gives a route.
const vfrTerrainIncrement = 500

// adjustRouteForTerrain gives a VFR route the altitude restrictions that keep
// it above vfrFloor. The terrain under a point sampled along the route
// reaches toward its neighbors, so at each point the flight has to be above
// the floor there and at the points on either side: at the next
// vfrTerrainIncrement above it, which leaves room for a flight that settles
// a little below a restriction it is holding. It may have to be higher still
// to climb at vfrClimbGradient to what is needed further on. The route's
// waypoints are restricted to at or above that altitude, rounded up to
// vfrTerrainIncrement. Between them, a waypoint is added where the rounded
// altitude goes up, which the flight has to be up to by then, and where it
// goes down, which the flight has to stay up for until then. The restrictions
// are at or above rather than at, so that a flight above them stays where it
// is; whether a flight can climb to them in time is for the route's
// validation flight to find out.
func (s *Sim) adjustRouteForTerrain(wps []av.Waypoint, depap, arrap db.Airport) []av.Waypoint {
	pts := sampleRoute(wps)
	floor := s.vfrFloors(pts, depap, arrap)

	// Work back from the end of the route to find the altitude needed at
	// each point.
	need := make([]int, len(pts))
	for i := len(pts) - 1; i >= 0; i-- {
		if f := slices.Max(floor[max(i-1, 0):min(i+2, len(pts))]); f > 0 {
			need[i] = (f/vfrTerrainIncrement + 1) * vfrTerrainIncrement
		}
		if i+1 < len(pts) {
			climb := int(vfrClimbGradient * math.NMDistance2LL(pts[i].loc, pts[i+1].loc))
			need[i] = max(need[i], need[i+1]-climb)
		}
	}
	alt := util.MapSlice(need, func(n int) int {
		return min((n+vfrTerrainIncrement-1)/vfrTerrainIncrement*vfrTerrainIncrement, maxVFRAltitude)
	})

	result := make([]av.Waypoint, 0, len(wps)+8)
	terrainWpNum := 0
	for i, p := range pts {
		if p.wp != -1 {
			wp := wps[p.wp]
			if alt[i] > 0 {
				raiseAltitudeRestriction(&wp, float32(alt[i]))
			}
			result = append(result, wp)
			continue
		}
		if alt[i] <= alt[i-1] && alt[i] <= alt[i+1] {
			continue
		}
		terrainWpNum++
		wp := av.Waypoint{
			Fix:      fmt.Sprintf("_terrain%d@%d", terrainWpNum, alt[i]),
			Location: p.loc,
		}
		wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt[i])))
		result = append(result, wp)
	}
	return result
}

// raiseAltitudeRestriction makes wp's altitude restriction at least alt,
// keeping a range at least 1000' wide if it has to raise its top.
func raiseAltitudeRestriction(wp *av.Waypoint, alt float32) {
	ar := wp.AltitudeRestriction()
	if ar == nil {
		wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(alt))
		return
	}
	ar.Range[0] = max(ar.Range[0], alt)
	if ar.Range[1] != av.MaxAltitude && ar.Range[1] < ar.Range[0] {
		ar.Range[1] = ar.Range[0] + 1000
	}
}

// vfrDescentGradient returns how steeply, in feet per nm, a VFR flight in an
// aircraft with perf descends: at half its maximum rate of descent, flying
// at vfrClimboutSpeed. The nav starts a descent once it needs that rate.
func vfrDescentGradient(perf av.AircraftPerformance) float32 {
	return perf.Rate.Descent / 2 * 60 / vfrClimboutSpeed(perf)
}

// limitDescents lowers the tops of a VFR route's altitude restrictions so
// that the flight never has to descend more steeply than gradient to meet
// the restrictions after them. Without that, a flight climbing toward its
// cruise altitude may meet a shelf or the end of its route soon after and
// have to dive to get under it. Each top is lowered to at most the next top
// plus gradient times the distance to it, and a bottom left above its top
// is lowered to it. Airwork waypoints keep their altitudes, the room their
// maneuvers need, but the flight still has to get down to them.
func limitDescents(wps []av.Waypoint, gradient float32) {
	limit := float32(av.MaxAltitude)
	for i := len(wps) - 1; i >= 0; i-- {
		if i+1 < len(wps) {
			limit += gradient * math.NMDistance2LL(wps[i].Location, wps[i+1].Location)
		}
		ar := wps[i].AltitudeRestriction()
		if ar == nil {
			continue
		}
		if wps[i].AirworkMinutes() == 0 {
			ar.Range[1] = min(ar.Range[1], limit)
			ar.Range[0] = min(ar.Range[0], ar.Range[1])
		}
		limit = ar.Range[1]
	}
}

// vfrAvoids reports whether VFR traffic stays out of the volume vol of the
// special use airspace sua (AIM 3-4). Prohibited and restricted areas are
// regulatory, and warning areas hold hazards such as live fire. MOAs and
// alert areas only ask VFR pilots to take care. The CIFP codes national
// security areas, special flight rules areas, and special air traffic rules
// areas (AIM 3-5-7) as unspecified. Pilots are asked to avoid national
// security areas. VFR traffic flies through the other two by following their
// procedures, but stays out of the flight restricted zones (FRZ) and flight
// free zones (FFZ) inside them.
func vfrAvoids(sua db.SpecialUseAirspace, vol db.SpecialUseAirspaceVolume) bool {
	switch sua.Type {
	case db.ProhibitedArea, db.RestrictedArea, db.WarningArea:
		return true
	case db.UnspecifiedArea:
		procedural := strings.Contains(sua.Designation, "SFRA") || strings.Contains(sua.Designation, "SATR")
		closed := strings.Contains(vol.Description, " FRZ") || strings.Contains(vol.Description, " FFZ")
		return !procedural || closed
	default:
		return false
	}
}

// vfrAvoidedSpecialUseAirspace returns the volumes of special use airspace
// that VFR traffic stays out of. Without the terrain under them, limits above
// ground level are taken conservatively: a floor is at least as many feet
// above sea level, which keeps flights below it, and a volume with such a
// ceiling is taken to reach all the way up. A volume from the ground to 0'
// AGL holds no airspace and is left out.
func vfrAvoidedSpecialUseAirspace() []*av.AirspaceVolume {
	var vols []*av.AirspaceVolume
	for _, sua := range db.DB.SpecialUseAirspace {
		for _, v := range sua.Volumes {
			if !vfrAvoids(sua, v) || v.Ceiling == 0 {
				continue
			}
			vol := v.AirspaceVolume
			if v.CeilingAGL {
				vol.Ceiling = db.UnlimitedCeiling
			}
			vols = append(vols, &vol)
		}
	}
	return vols
}

func (s *Sim) initializeAirspaceGrids() {
	s.vfrArrivalAreas = make(map[av.ICAOAirportCode]vfrArrivalArea)
	s.vfrTakeoffs = make(map[av.ICAOAirportCode][2]math.Point2LL)
	volumes := func(a map[string][]av.AirspaceVolume) []*av.AirspaceVolume {
		var vols []*av.AirspaceVolume
		for _, volslice := range util.SortedMap(a) {
			for _, v := range volslice {
				vols = append(vols, &v)
			}
		}
		return vols
	}
	bravo := volumes(db.DB.BravoAirspace)
	s.bravoAirspace = db.MakeAirspaceGrid(bravo)
	s.vfrAirspace = db.MakeAirspaceGrid(slices.Concat(bravo, volumes(db.DB.CharlieAirspace), vfrAvoidedSpecialUseAirspace()))
	s.terrain = db.DB.Terrain.MakeGrid()
}
