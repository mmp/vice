// aviation/approach.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

type ApproachType int

const (
	UnknownApproach ApproachType = iota
	ILSApproach
	RNAVApproach
	ChartedVisualApproach
	VisualApproach
	LocalizerApproach
	VORApproach
	LDAApproach
	NDBApproach
)

func (at ApproachType) String() string {
	return []string{"Unknown", "ILS", "RNAV", "Charted Visual", "Visual", "Localizer", "VOR", "LDA", "NDB"}[at]
}

// HasLocalizer reports whether the approach is flown on a localizer: a
// straight course to intercept, which may be offset from the runway.
func (at ApproachType) HasLocalizer() bool {
	return at == ILSApproach || at == LocalizerApproach || at == LDAApproach
}

func (at ApproachType) MarshalJSON() ([]byte, error) {
	switch at {
	case UnknownApproach:
		return []byte(`"Unknown"`), nil
	case ILSApproach:
		return []byte(`"ILS"`), nil
	case RNAVApproach:
		return []byte(`"RNAV"`), nil
	case ChartedVisualApproach:
		return []byte(`"ChartedVisual"`), nil
	case VisualApproach:
		return []byte(`"Visual"`), nil
	case LocalizerApproach:
		return []byte(`"Localizer"`), nil
	case VORApproach:
		return []byte(`"VOR"`), nil
	case LDAApproach:
		return []byte(`"LDA"`), nil
	case NDBApproach:
		return []byte(`"NDB"`), nil
	default:
		return nil, fmt.Errorf("unhandled approach type in MarshalJSON()")
	}
}

func (at *ApproachType) UnmarshalJSON(b []byte) error {
	switch string(b) {
	case `"Unknown"`:
		*at = UnknownApproach
		return nil

	case `"ILS"`:
		*at = ILSApproach
		return nil

	case `"RNAV"`:
		*at = RNAVApproach
		return nil

	case `"ChartedVisual"`:
		*at = ChartedVisualApproach
		return nil

	case `"Visual"`:
		*at = VisualApproach
		return nil

	case `"Localizer"`:
		*at = LocalizerApproach
		return nil

	case `"VOR"`:
		*at = VORApproach
		return nil

	case `"LDA"`:
		*at = LDAApproach
		return nil

	case `"NDB"`:
		*at = NDBApproach
		return nil

	default:
		return fmt.Errorf("%s: unknown approach_type", string(b))
	}
}

type Approach struct {
	Id        string          `json:"cifp_id"`
	FullName  string          `json:"full_name"`
	Type      ApproachType    `json:"type"`
	Runway    RunwayID        `json:"runway"`
	Waypoints []WaypointArray `json:"waypoints"`

	// CirclingOnly is set for CIFP approaches that have only circle-to-land
	// minimums.
	CirclingOnly bool

	// ReportingPoints are the charted visual landmarks that a pilot
	// expecting a charted visual approach may report in sight, keyed by the
	// identifier the RP command names them by.
	ReportingPoints map[string]*ReportingPoint `json:"reporting_points,omitempty"`

	LocalizerLocation math.Point2LL

	// Set in Airport Finalize()
	Threshold         math.Point2LL
	OppositeThreshold math.Point2LL
	ATPAVolumeId      string
}

// ReportingPoint is a landmark on a charted visual approach, e.g. the
// Dumbarton bridge.
type ReportingPoint struct {
	// Names are the names pilots and controllers use for the landmark
	// ("Dumbarton bridge", "bridge"). The first is its full name, which
	// pilots use when they bring it up themselves.
	Names    []string         `json:"names"`
	Location ScenarioPoint2LL `json:"location"`

	// Set in Airport Finalize() from its key in the approach's reporting
	// points.
	Id string
}

// Name returns the reporting point's full name.
func (rp ReportingPoint) Name() string {
	return rp.Names[0]
}

// maxReportingPointDistance bounds how far from its airport (in nm) a
// reporting point may be; it catches mistyped locations.
const maxReportingPointDistance = 50

// finalizeReportingPoints resolves the locations of the approach's reporting
// points and checks them, given the location of its airport.
func (ap *Approach) finalizeReportingPoints(loc Locator, airport math.Point2LL, e *util.ErrorLogger) {
	if len(ap.ReportingPoints) > 0 && ap.Type != ChartedVisualApproach {
		e.ErrorString(`"reporting_points" can only be given for "ChartedVisual" approaches`)
	}

	// Identifiers and names each have to pick out a single reporting point:
	// identifiers for RP commands, which are typed in upper case, and names
	// for speech recognition.
	ids := make(map[string]string)   // lowercased identifier -> identifier
	named := make(map[string]string) // lowercased name -> identifier
	for id, rp := range util.SortedMap(ap.ReportingPoints) {
		e.Push("Reporting point " + id)
		rp.Id = id

		if id == "" || strings.ContainsFunc(id, unicode.IsSpace) || strings.Contains(id, "/") {
			e.ErrorString(`identifier must be a single word without "/"`)
		}
		if other, ok := ids[strings.ToLower(id)]; ok {
			e.ErrorString("identifier differs from %q only in case", other)
		}
		ids[strings.ToLower(id)] = id

		if len(rp.Names) == 0 {
			e.ErrorString(`Must specify "names"`)
		} else if slices.Contains(rp.Names, "") {
			e.ErrorString(`"names" cannot include an empty name`)
		}
		for _, name := range rp.Names {
			if other, ok := named[strings.ToLower(name)]; ok && other != id {
				e.ErrorString("%q is also a name of reporting point %s", name, other)
			}
			named[strings.ToLower(name)] = id
		}

		if rp.Location.String == "" && rp.Location.IsZero() {
			e.ErrorString(`Must specify "location"`)
		} else {
			rp.Location.Resolve(loc, "location", e)
			if d := math.NMDistance2LL(rp.Location.Point2LL, airport); !rp.Location.IsZero() && d > maxReportingPointDistance {
				e.ErrorString(`"location" is %.0f nm from the airport; it must be within %d nm`,
					d, maxReportingPointDistance)
			}
		}
		e.Pop()
	}
}

// DefaultFullName is the name of an approach that neither the scenario nor
// the CIFP names: its type and runway.
func (ap Approach) DefaultFullName() string {
	return ap.Type.String() + " Runway " + string(ap.Runway)
}

// InitializeWaypoints resolves waypoint locations and adds the runway
// threshold waypoint to each route, preceded by the turn onto the runway
// for a localizer well off it (see localizerTurnWaypoint). It also sets the
// OnApproach flag, Threshold, and OppositeThreshold fields.
func (ap *Approach) InitializeWaypoints(icao ICAOAirportCode, db Database, nmPerLongitude float32,
	magneticVariation float32, e *util.ErrorLogger) {
	rwy, ok := LookupRunway(db, icao, ap.Runway)
	if !ok {
		e.ErrorString(`"runway" %q is unknown. Options: %s`, ap.Runway,
			db.ValidRunways(icao))
	}
	ap.Threshold = rwy.Threshold

	if opp, ok := LookupOppositeRunway(db, icao, ap.Runway); ok {
		ap.OppositeThreshold = opp.Threshold
	} else {
		e.ErrorString("no opposite runway found for %q\n", ap.Runway)
	}

	for i := range ap.Waypoints {
		ap.Waypoints[i] =
			ap.Waypoints[i].InitializeLocations(db, nmPerLongitude, magneticVariation, false, e)

		// Add the final fix at the runway threshold.
		alt := rwy.Elevation + rwy.ThresholdCrossingHeight
		thresholdWP := Waypoint{
			Fix:      "_" + string(ap.Runway) + "_THRESHOLD",
			Location: rwy.Threshold,
			Flags:    WaypointFlagFlyOver,
		}
		thresholdWP.MergeActions(WaypointActions{Land: true})
		thresholdWP.SetAltitudeRestriction(MakeAtAltitudeRestriction(float32(alt)))
		ap.Waypoints[i] = append(ap.Waypoints[i], thresholdWP)

		for j := range ap.Waypoints[i] {
			ap.Waypoints[i][j].SetOnApproach(true)
		}
	}

	if turn, ok := ap.localizerTurnWaypoint(nmPerLongitude, magneticVariation); ok {
		turn.SetOnApproach(true)
		for i := range ap.Waypoints {
			ap.Waypoints[i] = slices.Insert(ap.Waypoints[i], len(ap.Waypoints[i])-1, turn)
		}
	}
}

// minLocalizerTurn is how far, in degrees, a localizer has to be off its
// runway for aircraft to turn onto the runway where the localizer crosses its
// extended centerline. Smaller offsets aren't noticeable at the threshold.
const minLocalizerTurn = 10

// localizerTurnWaypoint returns a waypoint where the approach's localizer
// crosses its runway's extended centerline, if the localizer is well off
// the runway and crosses it between the approach's last fix and the
// threshold. Aircraft fly the localizer and turn onto the centerline there;
// PHNL's LDA 26L is 45 degrees off its runway, and the turn starts just past
// its missed approach point, as a pilot's visual turn to the runway would.
// It is a fly-by fix: the leg after it runs down the centerline, so the turn
// rolls out on it. The approach's routes must already end at the threshold.
func (ap *Approach) localizerTurnWaypoint(nmPerLongitude, magneticVariation float32) (Waypoint, bool) {
	if ap.LocalizerLocation.IsZero() || ap.Threshold.IsZero() || ap.OppositeThreshold.IsZero() {
		return Waypoint{}, false
	}
	wps, _ := ap.FAFSegment(magneticVariation)
	if len(wps) < 2 {
		return Waypoint{}, false
	}
	course := ap.FinalApproachCourseLine(nmPerLongitude, magneticVariation)
	if math.HeadingDifference(math.Heading2LL(course[0], course[1]),
		ap.RunwayHeading()) < minLocalizerTurn {
		return Waypoint{}, false
	}

	nm := func(p math.Point2LL) [2]float32 { return math.LL2NM(p, nmPerLongitude) }
	threshold, opposite := nm(ap.Threshold), nm(ap.OppositeThreshold)
	p, ok := math.LineLineIntersect(nm(course[0]), nm(course[1]), threshold, opposite)
	if !ok {
		return Waypoint{}, false
	}
	pastLastFix := math.Dot(math.Sub2f(p, nm(wps[len(wps)-2].Location)), math.Sub2f(nm(course[1]), nm(course[0]))) > 0
	shortOfThreshold := math.Dot(math.Sub2f(p, threshold), math.Sub2f(opposite, threshold)) < 0
	if !pastLastFix || !shortOfThreshold {
		return Waypoint{}, false
	}
	return Waypoint{Fix: "_" + string(ap.Runway) + "_LOC_TURN", Location: math.NM2LL(p, nmPerLongitude)}, true
}

// FAFSegment returns the route that carries the approach's final through
// its FAF and the index of the FAF in it. Routes can join at the FAF from
// different directions, some of them on RF legs (KBUF's RNAV Z 23), so the
// one taken arrives on a straight leg most in line with the final: for a
// visual approach, the runway, which the pilot lines up with; for any
// other, the leg that leaves the FAF. A route whose FAF begins it or is also
// its IF or IAF, as when a feeder leads to a procedure turn, is taken only
// if no route leads to the FAF directly, and then from the FAF to the fix
// after it.
func (ap *Approach) FAFSegment(magneticVariation float32) (WaypointArray, int) {
	type candidate struct {
		wps     WaypointArray
		faf     int
		shifted bool    // the leg considered leaves the FAF rather than reaching it
		curved  bool    // that leg is an RF leg or flown on a heading
		offset  float32 // degrees between that leg and the final
	}
	better := func(a, b candidate) bool {
		if a.shifted != b.shifted {
			return !a.shifted
		}
		if a.curved != b.curved {
			return !a.curved
		}
		return a.offset < b.offset
	}

	visual := ap.Type == VisualApproach || ap.Type == ChartedVisualApproach
	var best candidate
	for _, wps := range ap.Waypoints {
		fafIdx := slices.IndexFunc(wps, func(wp Waypoint) bool { return wp.FAF() })
		if fafIdx == -1 {
			continue
		}
		c := candidate{wps: wps, faf: fafIdx}
		if fafIdx == 0 || wps[fafIdx].IF() || wps[fafIdx].IAF() {
			// The fix before the FAF may be some random feeder, so take the
			// course from the FAF instead.
			c.faf, c.shifted = fafIdx+1, true
		}
		_, onHeading := wps[c.faf-1].HeadingAction()
		c.curved = wps[c.faf-1].Arc() != nil || onHeading

		in := math.Heading2LL(wps[c.faf-1].Location, wps[c.faf].Location)
		if visual {
			c.offset = math.HeadingDifference(in, ap.RunwayHeading())
		} else if c.faf+1 < len(wps) {
			c.offset = math.HeadingDifference(in, math.Heading2LL(wps[c.faf].Location, wps[c.faf+1].Location))
		}
		if best.wps == nil || better(c, best) {
			best = c
		}
	}
	return best.wps, best.faf
}

// FinalApproachCourseLine returns two points along the approach's final
// approach course, in the direction of landing. An approach flown on a
// localizer follows the line from its FAF to the localizer antenna, since a
// localizer may be offset from its runway: KSLC 35's LDA is 5 degrees off,
// and PHNL 26L's crosses 0.9nm from the threshold on its way to a visual
// turn to the runway. A fix before the FAF may sit off the course, and a
// step-down fix after it gives too short a baseline. Hand-written approaches
// have no localizer data, so theirs follow the line from the FAF to the
// threshold. A visual approach ends with the pilot lining up with the runway
// by eye, so its final is the runway's extended centerline. Any other
// approach's final is the straight stretch of its own route through the FAF
// (see finalRun), so an RNAV final that is offset from its runway or curves
// onto it is flown as charted; one that reaches its FAF on an RF leg has no
// straight final, and the line is zero.
func (ap *Approach) FinalApproachCourseLine(nmPerLongitude, magneticVariation float32) [2]math.Point2LL {
	switch {
	case ap.Type == VisualApproach || ap.Type == ChartedVisualApproach:
		return [2]math.Point2LL{ap.Threshold, ap.OppositeThreshold}
	case ap.Type.HasLocalizer():
		if wps, _ := ap.FAFSegment(magneticVariation); wps != nil {
			if i := slices.IndexFunc(wps, func(wp Waypoint) bool { return wp.FAF() }); i != -1 {
				if !ap.LocalizerLocation.IsZero() {
					return [2]math.Point2LL{wps[i].Location, ap.LocalizerLocation}
				}
				return [2]math.Point2LL{wps[i].Location, ap.Threshold}
			}
		}
	}
	return ap.finalRun(nmPerLongitude, magneticVariation)
}

// finalRun returns the ends of the straight stretch of the approach's route
// through its FAF: the leg into the FAF, and the legs before and after it
// that continue along its course. PHNL's RNAV (RNP) 26L runs 45 degrees off
// its runway to the FAF and turns there, so its stretch ends at the FAF; a
// straight-in approach's runs on to the threshold. It returns a zero line
// if the leg into the FAF is an RF leg or flown on a heading.
func (ap *Approach) finalRun(nmPerLongitude, magneticVariation float32) [2]math.Point2LL {
	wps, faf := ap.FAFSegment(magneticVariation)
	if wps == nil {
		return [2]math.Point2LL{}
	}
	straight := func(i int) bool { // the leg from wps[i] to wps[i+1]
		_, heading := wps[i].HeadingAction()
		return !heading && wps[i].Arc() == nil
	}
	if !straight(faf - 1) {
		return [2]math.Point2LL{}
	}

	line := [2]math.Point2LL{wps[faf-1].Location, wps[faf].Location}
	along := func(i int) bool {
		return straight(i) && LegAlongCourse(line, wps[i].Location, wps[i+1].Location, nmPerLongitude)
	}
	start, end := faf-1, faf
	for start > 0 && along(start-1) {
		start--
	}
	for end+1 < len(wps) && along(end) {
		end++
	}
	return [2]math.Point2LL{wps[start].Location, wps[end].Location}
}

// A leg within these of a final approach course is a stretch of it.
const (
	finalCourseHeadingLeeway = 5   // degrees
	FinalCourseLateralLeeway = 0.3 // nm
)

// LegAlongCourse reports whether the leg from a to b is a stretch of the
// course through line's two points: headed the same way, and with both ends
// on it.
func LegAlongCourse(line [2]math.Point2LL, a, b math.Point2LL, nmPerLongitude float32) bool {
	p0, p1 := math.LL2NM(line[0], nmPerLongitude), math.LL2NM(line[1], nmPerLongitude)
	onLine := func(p math.Point2LL) bool {
		return math.Abs(math.SignedPointLineDistance(math.LL2NM(p, nmPerLongitude), p0, p1)) < FinalCourseLateralLeeway
	}
	course := math.Heading2LL(line[0], line[1])
	return math.HeadingDifference(math.Heading2LL(a, b), course) < finalCourseHeadingLeeway &&
		onLine(a) && onLine(b)
}

// FinalApproachCourse returns the true course of the approach's final
// approach course.
func (ap *Approach) FinalApproachCourse(nmPerLongitude, magneticVariation float32) math.TrueHeading {
	line := ap.FinalApproachCourseLine(nmPerLongitude, magneticVariation)
	return math.Heading2LL(line[0], line[1])
}

// PointsBeforeThreshold returns the point dist nm of track before the end
// of each of the approach's routes, which is the runway threshold. A route
// shorter than dist is extended straight back along its first leg. An
// approach without routes gives the point on the runway's extended
// centerline.
func (ap *Approach) PointsBeforeThreshold(dist, nmPerLongitude float32) []math.Point2LL {
	var pts []math.Point2LL
	for _, wps := range ap.Waypoints {
		path := PathFromRoutePoints(util.MapSlice(wps, func(wp Waypoint) CRDARoutePoint {
			return CRDARoutePoint{Fix: wp.Fix, Location: wp.Location, Arc: wp.Arc()}
		}), nmPerLongitude)
		if len(path.Segments) > 0 {
			p, _ := path.PointAtDistance(path.Length - dist)
			pts = append(pts, math.NM2LL(p, nmPerLongitude))
		}
	}
	if len(pts) == 0 {
		pts = append(pts, math.Offset2LL(ap.Threshold, math.OppositeHeading(ap.RunwayHeading()), dist))
	}
	return pts
}

// maxLocalizerOffset is how far, in degrees, an ILS or localizer approach's
// final approach course may be from its runway: a localizer offset further
// than that is an LDA. The largest offset among the CIFP's ILS and localizer
// approaches is 3.1 degrees (KFLG's ILS 21 and KHWD's localizer 28L, among
// others).
const maxLocalizerOffset = 3.5

// checkCourseAlignment reports an ILS or localizer approach whose final
// approach course isn't aligned with its runway. Those are usually hand-written
// approaches of some other kind that were given the type so that aircraft
// would intercept them like a localizer; an aircraft cleared for one would
// otherwise join the runway's extended centerline and then turn to the fixes.
func (ap *Approach) checkCourseAlignment(nmPerLongitude, magneticVariation float32, e *util.ErrorLogger) {
	if (ap.Type != ILSApproach && ap.Type != LocalizerApproach) || ap.Threshold.IsZero() || ap.OppositeThreshold.IsZero() {
		return
	}
	offset := math.HeadingDifference(ap.FinalApproachCourse(nmPerLongitude, magneticVariation), ap.RunwayHeading())
	if offset > maxLocalizerOffset {
		e.ErrorString(`final approach course is %.0f degrees off runway %s; %s approaches must be within %.1f degrees `+
			`of the runway. Use "LDA" for an offset localizer, or the approach's actual type`, offset, ap.Runway, ap.Type, maxLocalizerOffset)
	}
}

// RunwayHeading returns the true heading of the approach's runway, from its
// threshold to the opposite runway's.
func (ap *Approach) RunwayHeading() math.TrueHeading {
	return math.Heading2LL(ap.Threshold, ap.OppositeThreshold)
}
