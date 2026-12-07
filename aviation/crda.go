// aviation/crda.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"slices"
	"strconv"
	"strings"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// CRDAPair describes a one-directional ghosting relationship between two
// CRDA regions. Aircraft flying through SourceRegion's qualification volume
// have ghost data blocks plotted on GhostRegion's centerline; to ghost in
// both directions, define two pairs with the roles swapped.
type CRDAPair struct {
	SourceRegion             string  `json:"source_region"`
	GhostRegion              string  `json:"ghost_region"`
	SourceLeaderDirectionStr string  `json:"source_leader_direction"`
	GhostLeaderDirectionStr  string  `json:"ghost_leader_direction"`
	TieSymbol                string  `json:"tie_symbol"`
	StaggerSymbol            string  `json:"stagger_symbol"`
	TieOffset                float32 `json:"tie_offset"`

	// Set during deserialize.
	SourceLeaderDirection math.CardinalOrdinalDirection
	GhostLeaderDirection  math.CardinalOrdinalDirection
	ConvergencePoint      math.Point2LL
}

type GhostTrack struct {
	ADSBCallsign        ADSBCallsign
	Position            math.Point2LL
	Groundspeed         int
	LeaderLineDirection math.CardinalOrdinalDirection
	TrackId             string
}

func (ar *CRDARegion) Inside(p math.Point2LL, alt float32, nmPerLongitude float32) (lateral, vertical bool) {
	pNM := math.LL2NM(p, nmPerLongitude)
	dist, perpOffset, _ := ar.Path.Project(pNM)

	// Lateral check: must be within [NearDistance, NearDistance+RegionLength]
	// and within interpolated half-width at that distance
	if dist < ar.NearDistance || dist > ar.NearDistance+ar.RegionLength {
		return
	}
	t := (dist - ar.NearDistance) / ar.RegionLength
	halfWidth := math.Lerp(t, ar.NearHalfWidth, ar.FarHalfWidth)
	if math.Abs(perpOffset) > halfWidth {
		return
	}
	lateral = true

	// Vertical check
	if dist > ar.DescentPointDistance {
		vertical = alt <= ar.DescentPointAltitude+ar.AboveAltitudeTolerance &&
			alt >= ar.DescentPointAltitude-ar.BelowAltitudeTolerance
	} else if ar.DescentPointDistance > ar.NearDistance {
		vt := (dist - ar.NearDistance) / (ar.DescentPointDistance - ar.NearDistance)
		approachAlt := math.Lerp(vt, ar.ReferencePointAltitude, ar.DescentPointAltitude)
		vertical = alt <= approachAlt+ar.AboveAltitudeTolerance &&
			alt >= approachAlt-ar.BelowAltitudeTolerance
	}
	return
}

func (ar *CRDARegion) TryMakeGhost(trk RadarTrack, heading float32,
	scratchpad string, forceGhost bool, offset float32, leaderDirection math.CardinalOrdinalDirection,
	nmPerLongitude float32, other *CRDARegion) *GhostTrack {
	// Start with lateral extent since even if it's forced, the aircraft still must be inside it.
	lat, vert := ar.Inside(trk.Location, float32(trk.TrueAltitude), nmPerLongitude)
	if !lat {
		return nil
	}

	if !forceGhost {
		// Heading must be in range
		pNM := math.LL2NM(trk.Location, nmPerLongitude)
		_, _, pathHeading := ar.Path.Project(pNM)
		if math.HeadingDifference(heading, pathHeading) > ar.HeadingTolerance {
			return nil
		}

		// Check vertical extent
		if !vert {
			return nil
		}

		if len(ar.ScratchpadPatterns) > 0 {
			if !slices.ContainsFunc(ar.ScratchpadPatterns,
				func(pat string) bool { return strings.Contains(scratchpad, pat) }) {
				return nil
			}
		}
	}

	// Project aircraft onto source path
	pNM := math.LL2NM(trk.Location, nmPerLongitude)
	pathDist, perpOffset, _ := ar.Path.Project(pNM)

	// Compute distance from convergence point
	convDist := ar.DistToConvergence + (ar.Path.Length - pathDist)

	// Map to target path: find the point at the same convergence distance
	targetDist := other.Path.Length - convDist + other.DistToConvergence
	ghostPt, ghostHeading := other.Path.PointAtDistance(targetDist)

	// Apply perpendicular offset (preserve aircraft's offset from centerline)
	perpRad := math.Radians(ghostHeading - 90)
	perpVec := math.SinCos(perpRad)
	ghostPt = math.Add2f(ghostPt, math.Scale2f(perpVec, perpOffset))

	// Apply tie offset along forward direction
	if offset != 0 {
		fwdRad := math.Radians(ghostHeading)
		fwdVec := math.SinCos(fwdRad)
		ghostPt = math.Add2f(ghostPt, math.Scale2f(fwdVec, offset))
	}

	return &GhostTrack{
		ADSBCallsign:        trk.ADSBCallsign,
		Position:            math.NM2LL(ghostPt, nmPerLongitude),
		Groundspeed:         int(trk.Groundspeed),
		LeaderLineDirection: leaderDirection,
	}
}

type CRDARegion struct {
	Name             string  // set during deserialization from map key
	HeadingTolerance float32 `json:"heading_tolerance"`

	// Straight-line reference (mutually exclusive with ReferenceRoute)
	ReferenceLineHeading   math.MagneticHeading `json:"reference_heading"`
	ReferenceLineLength    float32              `json:"reference_length"`
	ReferencePointAltitude float32              `json:"reference_altitude"`
	ReferencePoint         ScenarioPoint2LL     `json:"reference_point"`

	// Route-based reference (mutually exclusive with straight-line fields)
	ReferenceRoute string `json:"reference_route"`

	// lateral qualification region
	NearDistance  float32 `json:"near_distance"`
	NearHalfWidth float32 `json:"near_half_width"`
	FarHalfWidth  float32 `json:"far_half_width"`
	RegionLength  float32 `json:"region_length"`

	// vertical qualification region
	DescentPointDistance   float32 `json:"descent_distance"`
	DescentPointAltitude   float32 `json:"descent_altitude"`
	AboveAltitudeTolerance float32 `json:"above_altitude_tolerance"`
	BelowAltitudeTolerance float32 `json:"below_altitude_tolerance"`

	ScratchpadPatterns []string `json:"scratchpad_patterns"`

	// Computed during Finalize
	Path              Path
	DistToConvergence float32 // distance from path end to convergence point
}

// CRDARoutePoint represents a single point in a CRDA reference route.
// Only fix names and /arc qualifiers are supported.
type CRDARoutePoint struct {
	Fix      string
	Location math.Point2LL
	Arc      *DMEArc
}

// parseCRDARoute parses a CRDA reference route string into route points.
// Only fix names (resolved via loc) and /arc qualifiers are supported;
// all other waypoint qualifiers are rejected.
func parseCRDARoute(s string, loc Locator, nmPerLongitude, magneticVariation float32, e *util.ErrorLogger) []CRDARoutePoint {
	fields := strings.Fields(s)
	if len(fields) < 2 {
		e.ErrorString("reference route must have at least 2 waypoints")
		return nil
	}

	var points []CRDARoutePoint
	for _, field := range fields {
		components := strings.Split(field, "/")

		// Handle lat-long format like 4900N/05000W where "/" is part of the fix name
		if len(components) >= 2 {
			c0, c1 := components[0], components[1]
			allNumbers := func(s string) bool {
				for _, ch := range s {
					if ch < '0' || ch > '9' {
						return false
					}
				}
				return true
			}
			if len(c0) == 5 && (c0[4] == 'N' || c0[4] == 'S') &&
				len(c1) == 6 && (c1[5] == 'E' || c1[5] == 'W') &&
				allNumbers(c0[:4]) && allNumbers(c1[:5]) {
				components[0] += "/" + c1
				components = append(components[:1], components[2:]...)
			}
		}

		pt := CRDARoutePoint{Fix: components[0]}

		for _, mod := range components[1:] {
			if len(mod) == 0 {
				e.ErrorString("no modifier found after / in %q", field)
				continue
			}
			if len(mod) >= 4 && mod[:3] == "arc" {
				spec := mod[3:]
				rend := 0
				for rend < len(spec) &&
					((spec[rend] >= '0' && spec[rend] <= '9') || spec[rend] == '.') {
					rend++
				}
				if rend == 0 {
					e.ErrorString("%s: radius not found after /arc", mod)
					continue
				}
				v, err := strconv.ParseFloat(spec[:rend], 32)
				if err != nil {
					e.ErrorString("%s: invalid arc radius/length: %v", mod, err)
					continue
				}
				if rend == len(spec) {
					pt.Arc = &DMEArc{Length: float32(v)}
				} else {
					pt.Arc = &DMEArc{Fix: spec[rend:], Radius: float32(v)}
				}
			} else {
				e.ErrorString("%q: unsupported modifier in reference route (only /arc is allowed)", mod)
			}
		}

		e.Push("Fix " + pt.Fix)
		if pos, ok := loc.Locate(pt.Fix); !ok {
			e.ErrorString("unable to locate waypoint%s", SuggestFixes(loc, pt.Fix, math.Point2LL{}))
		} else {
			pt.Location = pos
		}
		e.Pop()

		points = append(points, pt)
	}

	// Initialize arcs: determine clockwise direction and resolve geometry
	for i := range points {
		if points[i].Arc == nil {
			continue
		}

		e.Push("Fix " + points[i].Fix)

		if i+1 == len(points) {
			e.ErrorString("can't have arc starting at the final waypoint")
			e.Pop()
			break
		}

		if points[i].Arc.Direction == DMEArcDirectionUnset {
			// Direction wasn't explicitly provided; infer from surrounding waypoints.
			var v0, v1 [2]float32
			p0 := math.LL2NM(points[i].Location, nmPerLongitude)
			p1 := math.LL2NM(points[i+1].Location, nmPerLongitude)
			if i > 0 {
				v0 = math.Sub2f(p0, math.LL2NM(points[i-1].Location, nmPerLongitude))
				v1 = math.Sub2f(p1, p0)
			} else {
				if i+2 == len(points) {
					e.ErrorString("must have at least one waypoint before or after arc to determine its orientation")
					e.Pop()
					continue
				}
				v0 = math.Sub2f(p1, p0)
				v1 = math.Sub2f(math.LL2NM(points[i+2].Location, nmPerLongitude), p1)
			}
			x := v0[0]*v1[1] - v0[1]*v1[0]
			points[i].Arc.Direction = util.Select(x < 0, DMEArcDirectionClockwise, DMEArcDirectionCounterClockwise)
		}

		if !points[i].Arc.Initialize(loc, points[i].Location, points[i+1].Location, nmPerLongitude, magneticVariation, e) {
			points[i].Arc = nil
		}

		e.Pop()
	}

	return points
}

// CourseLine returns a polyline for drawing the course line of this CRDA region.
func (ar *CRDARegion) CourseLine(nmPerLongitude float32) []math.Point2LL {
	polyNM := ar.Path.Polyline()
	pts := make([]math.Point2LL, len(polyNM))
	for i, p := range polyNM {
		pts[i] = math.NM2LL(p, nmPerLongitude)
	}
	return pts
}

// QualificationPolygon returns the polygon outline of the qualification
// region for drawing.
func (ar *CRDARegion) QualificationPolygon(nmPerLongitude float32) []math.Point2LL {
	// Sample points along the path within the qualification region
	// [NearDistance, NearDistance+RegionLength], building left and right edges
	steps := max(2, int(ar.RegionLength*2)) // ~0.5nm resolution
	left := make([][2]float32, steps+1)
	right := make([][2]float32, steps+1)

	for i := range steps + 1 {
		t := float32(i) / float32(steps)
		d := ar.NearDistance + t*ar.RegionLength
		halfWidth := math.Lerp(t, ar.NearHalfWidth, ar.FarHalfWidth)

		pt, hdg := ar.Path.PointAtDistance(d)
		// Perpendicular: left of heading
		perpRad := math.Radians(hdg - 90)
		perpVec := math.SinCos(perpRad)

		left[i] = math.Add2f(pt, math.Scale2f(perpVec, halfWidth))
		right[i] = math.Add2f(pt, math.Scale2f(perpVec, -halfWidth))
	}

	// Build polygon: left edge forward, right edge backward
	var poly []math.Point2LL
	for _, p := range left {
		poly = append(poly, math.NM2LL(p, nmPerLongitude))
	}
	for _, r := range slices.Backward(right) {
		poly = append(poly, math.NM2LL(r, nmPerLongitude))
	}
	return poly
}
