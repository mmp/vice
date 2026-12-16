// nav/maneuver.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"fmt"
	"slices"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// Lateral maneuvers: legs flown on a heading, a track or toward a point
// until a condition is met, and the procedure turns and holds built from
// them.

// ManeuverCompleteType discriminates maneuver completion conditions.
type ManeuverCompleteType int

const (
	UntilHeading                ManeuverCompleteType = iota // done when aircraft heading ≈ Until.Heading
	UntilTime                                               // done after Until.Seconds elapsed (lazy start)
	UntilDist                                               // done after Until.Dist nm flown (lazy start)
	UntilFix                                                // done when ETA to Until.Fix < 2s
	UntilIntercept                                          // done when shouldTurnToIntercept fires for course through Fix
	UntilControllerIntervention                             // never completes; lasts until controller issues a new instruction
	UntilImmediate                                          // completes on the first check; the maneuver exists only to fire its actions
	UntilAltitude                                           // done at or above (AtOrAbove) or at or below Until.Altitude
	UntilDME                                                // done at or beyond (AtOrAbove) or within Until.DMEDistance from Until.DMEFix
	UntilRadial                                             // done when crossing the Until.Radial radial of Fix
	UntilAbeam                                              // done when abeam Fix along the inbound Until.InterceptCourse
)

// ManeuverComplete encapsulates the completion condition for a lateral
// maneuver. Type selects the condition; the relevant field(s) provide
// its parameters. Time and distance conditions capture their start
// state lazily on first check.
type ManeuverComplete struct {
	Type     ManeuverCompleteType
	Heading  math.MagneticHeading // target heading (UntilHeading)
	Seconds  float32              // duration in seconds (UntilTime)
	Dist     float32              // distance in nm (UntilDist)
	Fix      math.Point2LL        // target fix (UntilFix, UntilIntercept, UntilRadial, UntilAbeam)
	Altitude int                  // target altitude (UntilAltitude)

	// UntilAltitude, UntilDME: done at or above the altitude / at or beyond
	// the distance if set, else at or below / within.
	AtOrAbove bool

	// UntilRadial: the radial of Fix to cross, the variation it is
	// referenced to (the navaid's station declination), and the fix's name,
	// for Summary.
	Radial          math.MagneticHeading
	RadialVariation float32
	RadialFix       string

	// UntilIntercept: inbound course to intercept and turn direction for the
	// intercept turn. UntilAbeam: the course inbound to Fix.
	InterceptCourse   math.MagneticHeading
	InterceptTurn     av.TurnDirection
	InterceptFix      string // name of Fix, for Summary
	InterceptOutbound bool   // the course leads away from Fix rather than to it

	// UntilDME: DME distance from a fix.
	DMEDistance     float32
	DMEFix          math.Point2LL
	DMEFixElevation int

	// Lazy-init start state for time/distance/radial conditions.
	Start    Time          // captured on first Done() call (UntilTime)
	StartPos math.Point2LL // captured on first Done() call (UntilDist, UntilRadial)
}

func (mc *ManeuverComplete) Done(nav *Nav, simTime Time, wxs wx.Sample, targetHdg math.MagneticHeading) bool {
	switch mc.Type {
	case UntilHeading:
		return math.HeadingDifference(nav.FlightState.Heading, targetHdg) < 1
	case UntilTime:
		if mc.Start.IsZero() {
			mc.Start = simTime
		}
		return float32(simTime.Sub(mc.Start).Seconds()) >= mc.Seconds
	case UntilDist:
		if mc.StartPos.IsZero() {
			mc.StartPos = nav.FlightState.Position
		}
		return math.NMDistance2LL(mc.StartPos, nav.FlightState.Position) >= mc.Dist
	case UntilFix:
		return nav.ETA(mc.Fix) < 2
	case UntilIntercept:
		// Turn as soon as the aircraft will reach the course, even if it is
		// predicted to overshoot: the tick at which the predicted rollout is
		// clean is easily skipped for a tight intercept. While the aircraft
		// is still turning onto the leg's heading, though, a crossing that
		// would be a major overshoot isn't the intercept--a turn through the
		// course, as when a departure's turn crosses it nearly
		// perpendicular--so the turn continues and
		// turnToInterceptIfHeadingMisses joins the course from the far side.
		r, reaches := nav.shouldTurnToIntercept(mc.Fix, mc.InterceptCourse, mc.InterceptTurn, wxs)
		if r == turnToInterceptMajorOvershoot &&
			math.HeadingDifference(nav.FlightState.Heading, targetHdg) >= 1 {
			return false
		}
		return reaches && r != turnToInterceptWait
	case UntilControllerIntervention:
		return false
	case UntilImmediate:
		return true
	case UntilAltitude:
		return mc.reached(nav.FlightState.Altitude, float32(mc.Altitude))
	case UntilDME:
		dist := math.DMEDistance(nav.FlightState.Position, nav.FlightState.Altitude,
			mc.DMEFix, float32(mc.DMEFixElevation))
		return mc.reached(dist, mc.DMEDistance)
	case UntilRadial:
		if mc.StartPos.IsZero() {
			mc.StartPos = nav.FlightState.Position
		}
		// The aircraft has crossed the radial when it is on the other side
		// of the radial's line from where it started, provided it is out
		// along the radial from the fix: the radial extends from the fix in
		// one direction only, so crossing the reciprocal doesn't count.
		nmPerLongitude := nav.FlightState.NmPerLongitude
		f := math.LL2NM(mc.Fix, nmPerLongitude)
		dir := math.HeadingVector(math.MagneticToTrue(mc.Radial, mc.RadialVariation))
		f1 := math.Add2f(f, dir)
		p := math.LL2NM(nav.FlightState.Position, nmPerLongitude)
		crossed := math.Sign(math.SignedPointLineDistance(p, f, f1)) !=
			math.Sign(math.SignedPointLineDistance(math.LL2NM(mc.StartPos, nmPerLongitude), f, f1))
		return crossed && math.Dot(math.Sub2f(p, f), dir) > 0
	case UntilAbeam:
		fs := &nav.FlightState
		dir := math.HeadingVector(math.MagneticToTrue(mc.InterceptCourse, fs.MagneticVariation))
		v := math.Sub2f(math.LL2NM(fs.Position, fs.NmPerLongitude), math.LL2NM(mc.Fix, fs.NmPerLongitude))
		return nav.ETA(mc.Fix) < 2 || math.Dot(v, dir) >= 0
	default:
		panic(fmt.Sprintf("unhandled ManeuverCompleteType: %d", mc.Type))
	}
}

// reached reports whether current is at or above target, or at or below it
// for a condition that isn't AtOrAbove.
func (mc *ManeuverComplete) reached(current, target float32) bool {
	if mc.AtOrAbove {
		return current >= target
	}
	return current <= target
}

// LateralManeuver describes a single phase of flight: fly a heading,
// track, or dynamically selected point until a condition is met. A
// sequence of LateralManeuvers forms a procedure turn, hold circuit, or
// ordered heading-leg instruction.
type LateralManeuver struct {
	Heading        math.MagneticHeading // heading to fly
	Track          math.MagneticHeading // if non-zero, wind-corrected heading via headingForTrack
	TrackFrom      math.Point2LL        // if non-zero, Track is this point's radial; the aircraft joins and follows it
	TrackVariation float32              // the variation TrackFrom's radial is referenced to
	TrackFromFix   string               // name of TrackFrom, for Summary
	FlyToward      math.Point2LL        // if non-zero, heading = bearing to this point each tick
	Turn           av.TurnDirection
	Until          ManeuverComplete
	// ProcedureTurnAltitude, if non-zero, is the completion altitude of
	// the procedure turn this maneuver is part of; the maneuver begins as
	// the aircraft crosses the procedure turn fix outbound.
	ProcedureTurnAltitude float32
	Waypoint              av.Waypoint // the one whose action groups gave the maneuver, if any
	Actions               av.WaypointActions
	// ResumeFix, if set, names the route fix the maneuver joins the leg to:
	// when it completes, the route is taken up from there. Until then the
	// route is left as it is, in case the join is cancelled.
	ResumeFix string
}

func (m *LateralManeuver) String() string {
	var action string
	if !m.FlyToward.IsZero() {
		action = "fly toward fix"
	} else if !m.TrackFrom.IsZero() {
		action = fmt.Sprintf("track the %s %03d radial", m.TrackFromFix, int(m.Track))
	} else if m.Track != 0 {
		action = fmt.Sprintf("fly track %03d", int(m.Track))
	} else {
		action = fmt.Sprintf("fly heading %03d", int(m.Heading))
	}

	var until string
	switch m.Until.Type {
	case UntilHeading:
		until = fmt.Sprintf("until heading %03d", int(m.Until.Heading))
	case UntilTime:
		until = fmt.Sprintf("for %.0fs", m.Until.Seconds)
	case UntilDist:
		until = fmt.Sprintf("for %.1fnm", m.Until.Dist)
	case UntilFix:
		until = "until fix"
	case UntilIntercept:
		// A VOR radial's course in the sim's magnetic frame is rarely whole.
		until = fmt.Sprintf("until intercept %03d", int(math.Round(float32(m.Until.InterceptCourse))))
		if m.Until.InterceptFix != "" {
			until += util.Select(m.Until.InterceptOutbound, " course from ", " course to ") + m.Until.InterceptFix
		}
	case UntilControllerIntervention:
		until = "until controller intervention"
	case UntilImmediate:
		until = "then continue on route"
	case UntilAltitude:
		until = fmt.Sprintf("until altitude %d%s", m.Until.Altitude, util.Select(m.Until.AtOrAbove, "+", "-"))
	case UntilDME:
		until = fmt.Sprintf("until DME %.1f%s", m.Until.DMEDistance, util.Select(m.Until.AtOrAbove, "+", "-"))
	case UntilRadial:
		until = fmt.Sprintf("until crossing the %s %03d radial", m.Until.RadialFix, int(m.Until.Radial))
	case UntilAbeam:
		until = "until abeam fix"
	}

	if until != "" {
		return action + " " + until
	}
	return action
}

// targetHeading computes this maneuver's current target heading, considering
// FlyToward, TrackFrom, Track, and fixed Heading in priority order.
func (m *LateralManeuver) targetHeading(nav *Nav, wxs wx.Sample) math.MagneticHeading {
	target := m.FlyToward
	if !m.TrackFrom.IsZero() {
		target = nav.radialSteeringPoint(m.TrackFrom, m.Track, m.TrackVariation)
	}
	if !target.IsZero() {
		hdg := math.TrueToMagnetic(
			math.Heading2LL(nav.FlightState.Position, target),
			nav.FlightState.MagneticVariation)
		return nav.headingForTrack(hdg, wxs)
	} else if m.Track != 0 {
		return nav.headingForTrack(m.Track, wxs)
	}
	return m.Heading
}

// turnDirection returns the direction the aircraft turns to take up the
// maneuver's track or heading.
func (m *LateralManeuver) turnDirection(nav *Nav, wxs wx.Sample) av.TurnDirection {
	if m.Waypoint.Fix == "" {
		return m.Turn
	}
	return nav.routeTurn(util.Select(m.Track != 0, m.Track, m.Heading), m.Turn, wxs)
}

// radialSteeringPoint returns the point to steer toward to join the given
// radial of fix and follow it outbound: a point on the radial ahead of the
// aircraft's projection onto it, at least 2nm ahead and farther when the
// aircraft is farther off the radial so that it converges at 45 degrees or
// less and then settles onto it. From behind the fix, the aircraft goes to
// the fix first. The radial is referenced to the given variation.
func (nav *Nav) radialSteeringPoint(fix math.Point2LL, radial math.MagneticHeading, variation float32) math.Point2LL {
	nmPerLongitude := nav.FlightState.NmPerLongitude
	f := math.LL2NM(fix, nmPerLongitude)
	dir := math.HeadingVector(math.MagneticToTrue(radial, variation))
	v := math.Sub2f(math.LL2NM(nav.FlightState.Position, nmPerLongitude), f)
	along := math.Dot(v, dir)
	if along < 0 {
		return fix
	}
	across := math.Abs(math.Dot(v, [2]float32{-dir[1], dir[0]}))
	return math.NM2LL(math.Add2f(f, math.Scale2f(dir, along+max(2, across))), nmPerLongitude)
}

func turnToTrack(track math.MagneticHeading, turn av.TurnDirection) LateralManeuver {
	return LateralManeuver{
		Track: track,
		Turn:  turn,
		Until: ManeuverComplete{Type: UntilHeading, Heading: track},
	}
}

func turnToHeading(heading math.MagneticHeading, turn av.TurnDirection) LateralManeuver {
	return LateralManeuver{
		Heading: heading,
		Turn:    turn,
		Until:   ManeuverComplete{Type: UntilHeading, Heading: heading},
	}
}

func flyHeadingForTime(heading math.MagneticHeading, seconds float32) LateralManeuver {
	return LateralManeuver{
		Heading: heading,
		Until:   ManeuverComplete{Type: UntilTime, Seconds: seconds},
	}
}

func flyHeadingForDistance(heading math.MagneticHeading, dist float32) LateralManeuver {
	return LateralManeuver{
		Heading: heading,
		Until:   ManeuverComplete{Type: UntilDist, Dist: dist},
	}
}

func flyHeadingUntilIntercept(heading math.MagneticHeading, turn av.TurnDirection,
	fix math.Point2LL, interceptCourse math.MagneticHeading) LateralManeuver {
	return LateralManeuver{
		Heading: heading,
		Turn:    turn,
		Until: ManeuverComplete{
			Type:            UntilIntercept,
			Fix:             fix,
			InterceptCourse: interceptCourse,
			InterceptTurn:   turn,
		},
	}
}

func flyTowardFix(fix math.Point2LL) LateralManeuver {
	return LateralManeuver{
		FlyToward: fix,
		Until:     ManeuverComplete{Type: UntilFix, Fix: fix},
	}
}

// flyInboundToFix flies toward fix once established on its inbound course,
// until the aircraft reaches the fix or passes abeam it.
func flyInboundToFix(fix math.Point2LL, inbound math.MagneticHeading) LateralManeuver {
	return LateralManeuver{
		FlyToward: fix,
		Until:     ManeuverComplete{Type: UntilAbeam, Fix: fix, InterceptCourse: inbound},
	}
}

func flyTrackForTime(track math.MagneticHeading, seconds float32) LateralManeuver {
	return LateralManeuver{
		Track: track,
		Until: ManeuverComplete{Type: UntilTime, Seconds: seconds},
	}
}

func flyTrackUntilIntercept(track math.MagneticHeading, turn av.TurnDirection,
	fix math.Point2LL, interceptCourse math.MagneticHeading) LateralManeuver {
	return LateralManeuver{
		Track: track,
		Turn:  turn,
		Until: ManeuverComplete{
			Type:            UntilIntercept,
			Fix:             fix,
			InterceptCourse: interceptCourse,
			InterceptTurn:   turn,
		},
	}
}

func oppositeTurnDirection(turn av.TurnDirection) av.TurnDirection {
	return util.Select(turn == av.TurnRight, av.TurnLeft, av.TurnRight)
}

// An established heading that would meet its course at less than
// minInterceptAngle degrees while more than shallowInterceptOffset nm away
// from it joins too far out to be useful; the aircraft turns to a 45 degree
// intercept instead.
const shallowInterceptOffset = 2 // nm

// turnToInterceptIfHeadingMisses checks an UntilIntercept maneuver flying a
// plain heading or track once the aircraft is established on it: if it would
// miss the course--diverging from or paralleling it, crossing it only beyond
// the fix, or converging at a glancing angle from well off it--the maneuver
// is retargeted to meet the course at 45 degrees, as a pilot would when a
// charted heading doesn't work out. It reports whether it retargeted the
// maneuver; mid-turn geometry is transient, so nothing is considered until
// the aircraft is on the heading.
func (nav *Nav) turnToInterceptIfHeadingMisses(m *LateralManeuver, targetHdg math.MagneticHeading, wxs wx.Sample) bool {
	if m.Until.Type != UntilIntercept || !m.FlyToward.IsZero() || !m.TrackFrom.IsZero() {
		return false
	}
	fs := &nav.FlightState
	if math.HeadingDifference(fs.Heading, targetHdg) >= 1 {
		return false
	}

	p := math.LL2NM(fs.Position, fs.NmPerLongitude)
	f := math.LL2NM(m.Until.Fix, fs.NmPerLongitude)
	cdir := math.HeadingVector(math.MagneticToTrue(m.Until.InterceptCourse, fs.MagneticVariation))
	v := nav.groundVelocity(wxs)

	// The course leads to the fix, so the track must cross it short of the
	// fix; an outbound course extends beyond the fix instead. 500nm covers
	// anything in range, as in reachesRadial.
	seg0, seg1 := math.Sub2f(f, math.Scale2f(cdir, 500)), f
	if m.Until.InterceptOutbound {
		seg0, seg1 = f, math.Add2f(f, math.Scale2f(cdir, 500))
	}
	_, _, _, crosses := math.RaySegmentIntersect(p, v, seg0, seg1)

	track := math.TrueToMagnetic(math.VectorHeading(v), fs.MagneticVariation)
	d := math.SignedPointLineDistance(p, f, math.Add2f(f, cdir))
	shallow := math.HeadingDifference(track, m.Until.InterceptCourse) < minInterceptAngle &&
		math.Abs(d) > shallowInterceptOffset
	if crosses && !shallow {
		return false
	}

	// Turn to meet the course at 45 degrees from this side of it.
	intercept := math.OffsetHeading(m.Until.InterceptCourse, util.Select(d > 0, -45, 45))
	if m.Track != 0 {
		m.Track = intercept
	} else {
		m.Heading = intercept
	}
	m.Turn = av.TurnClosest
	return true
}

type maneuverResult struct {
	heading   math.MagneticHeading
	turn      av.TurnDirection
	completed bool
}

// flyManeuvers returns the active maneuver's heading and turn direction. It
// advances to the next maneuver when the completion condition is met. When
// the last maneuver completes, it clears the maneuver slice.
func (nav *Nav) flyManeuvers(maneuvers *[]LateralManeuver, wxs wx.Sample, simTime Time) maneuverResult {
	m := &(*maneuvers)[0]
	heading := m.targetHeading(nav, wxs)
	if nav.turnToInterceptIfHeadingMisses(m, heading, wxs) {
		heading = m.targetHeading(nav, wxs)
	}

	if m.Until.Done(nav, simTime, wxs, heading) {
		*maneuvers = (*maneuvers)[1:]
		if m.ResumeFix != "" {
			nav.resumeRouteAt(m.ResumeFix, m.Until.InterceptCourse)
		}
		if len(*maneuvers) == 0 {
			return maneuverResult{heading: heading, turn: m.turnDirection(nav, wxs), completed: true}
		}
		// Recompute heading for the new maneuver
		m = &(*maneuvers)[0]
		if m.ProcedureTurnAltitude != 0 {
			nav.crossProcedureTurnFixOutbound(m.ProcedureTurnAltitude)
		}
		if event := waypointActionEvent(m.Waypoint, m.Actions); event != nil {
			nav.PendingWaypointActionEvents = append(nav.PendingWaypointActionEvents, *event)
		}
		heading = m.targetHeading(nav, wxs)
	}

	return maneuverResult{heading: heading, turn: m.turnDirection(nav, wxs)}
}

///////////////////////////////////////////////////////////////////////////
// Procedure turns

func (nav *Nav) flyProcedureTurnIfNecessary() {
	wp := nav.AssignedWaypoints()
	if !nav.Approach.Cleared || len(wp) < 2 || wp[0].ProcedureTurn() == nil || nav.Approach.NoPT {
		return
	}

	pt := wp[0].ProcedureTurn()
	if pt.Entry180NoPT {
		inboundHeading := math.Heading2LL(wp[0].Location, wp[1].Location)

		acFixHeading := math.Heading2LL(nav.FlightState.Position, wp[0].Location)

		if math.HeadingDifference(acFixHeading, inboundHeading) < 90 {
			return
		}
	}

	// Ensure the approach waypoints are in nav.Waypoints (not just in
	// DeferredNavHeading) so they're available after the PT completes.
	nav.Waypoints = wp
	nav.DeferredNavHeading = nil

	var maneuvers []LateralManeuver
	switch pt.Type {
	case av.PTRacetrack:
		maneuvers = makeRacetrackManeuver(nav, wp)
	case av.PTStandard45:
		maneuvers = makeStandard45Maneuver(nav, wp)
	default:
		panic("Unhandled procedure turn type")
	}

	// The first maneuver flies to the fix, so the second begins as the
	// aircraft crosses it outbound.
	maneuvers[1].ProcedureTurnAltitude = float32(pt.ExitAltitude)
	nav.Heading = Heading{Maneuvers: maneuvers}
}

// crossProcedureTurnFixOutbound applies a procedure turn's completion
// altitude as the aircraft crosses the procedure turn fix outbound, when
// the descent to it may begin (AIM 5-4-9a2). The fix stays first on the
// route, to be crossed again inbound, and the altitude becomes its
// restriction for that crossing, as the CIFP codes it on the fix's second
// instance. The restriction is also carried as one is past any fix, so
// the aircraft descends to the altitude during the turn.
func (nav *Nav) crossProcedureTurnFixOutbound(alt float32) {
	if len(nav.Waypoints) == 0 || nav.Waypoints[0].ProcedureTurn() == nil {
		return
	}
	nav.Waypoints = slices.Clone(nav.Waypoints)
	fix := &nav.Waypoints[0]
	fix.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(alt))
	nav.carryRestrictions(*fix)
}

func makeStandard45Maneuver(nav *Nav, wp []av.Waypoint) []LateralManeuver {
	pt := wp[0].ProcedureTurn()
	fixLoc := wp[0].Location
	magVar := nav.FlightState.MagneticVariation

	inboundHdg := math.TrueToMagnetic(math.Heading2LL(wp[0].Location, wp[1].Location), magVar)
	outboundHdg := math.OppositeHeading(inboundHdg)
	awayHdg := math.OffsetHeading(outboundHdg, util.Select(pt.RightTurns, -45, 45))
	reverseHdg := math.OppositeHeading(awayHdg)
	turn := av.TurnDirection(util.Select(pt.RightTurns, av.TurnRight, av.TurnLeft))

	// The turn outbound goes toward the maneuvering side, the side of the
	// outbound course the procedure turn is flown on (AIM 5-4-9a1), which
	// is the procedure turn's own turn direction. An aircraft already
	// heading within 90 degrees of outbound makes the short turn instead.
	acFixHdg := math.TrueToMagnetic(math.Heading2LL(nav.FlightState.Position, fixLoc), magVar)
	outboundTurn := util.Select(math.HeadingDifference(acFixHdg, outboundHdg) > 90, turn, av.TurnClosest)

	// After the short turn the aircraft may be on the non-maneuvering side,
	// so it joins the outbound course to get back (AIM 5-4-9a1). A turn
	// toward the maneuvering side ends there, abeam or behind the fix,
	// and the outbound heading keeps it there.
	outbound := outboundLeg(nav, pt, outboundHdg, 1.2)
	if outboundTurn == av.TurnClosest {
		outbound = outboundTrackLeg(nav, pt, outboundHdg, 1.2)
		outbound.TrackFrom, outbound.TrackFromFix, outbound.TrackVariation = fixLoc, wp[0].Fix, magVar
	}

	return []LateralManeuver{
		flyTowardFix(fixLoc),
		turnToHeading(outboundHdg, outboundTurn),
		outbound,
		turnToHeading(awayHdg, av.TurnClosest),
		outboundLeg(nav, pt, awayHdg, 1),
		turnToHeading(reverseHdg, turn),
		flyHeadingUntilIntercept(reverseHdg, av.TurnClosest, fixLoc, inboundHdg),
	}
}

func makeRacetrackManeuver(nav *Nav, wp []av.Waypoint) []LateralManeuver {
	pt := wp[0].ProcedureTurn()
	fixLoc := wp[0].Location
	magVar := nav.FlightState.MagneticVariation

	inboundHdg := math.TrueToMagnetic(math.Heading2LL(wp[0].Location, wp[1].Location), magVar)
	outboundHdg := math.OppositeHeading(inboundHdg)

	acFixHdg := math.TrueToMagnetic(math.Heading2LL(nav.FlightState.Position, fixLoc), magVar)

	ptTurn := av.TurnDirection(util.Select(pt.RightTurns, av.TurnRight, av.TurnLeft))
	entry := av.Hold{InboundCourse: inboundHdg, TurnDirection: ptTurn}.Entry(acFixHdg)
	maneuvers := racetrackEntryManeuvers(entry, fixLoc, inboundHdg, ptTurn,
		func(track math.MagneticHeading) LateralManeuver {
			return outboundTrackLeg(nav, pt, track, 1)
		})

	if entry != av.HoldEntryDirect {
		// The parallel and teardrop entries end established inbound, which
		// completes the course reversal (AIM 5-4-9).
		maneuvers[len(maneuvers)-1].ResumeFix = wp[1].Fix
		return maneuvers
	}

	return append(maneuvers,
		turnToHeading(outboundHdg, ptTurn),
		outboundLeg(nav, pt, outboundHdg, 1),
		turnToHeading(inboundHdg, ptTurn))
}

func racetrackEntryManeuvers(entry av.HoldEntry, fix math.Point2LL, inbound math.MagneticHeading,
	turn av.TurnDirection, entryLeg func(math.MagneticHeading) LateralManeuver) []LateralManeuver {
	outbound := math.OppositeHeading(inbound)

	maneuvers := []LateralManeuver{
		flyTowardFix(fix),
	}

	// The intercept leg can join the inbound course from either side when
	// turnToInterceptIfHeadingMisses retargets it, so the turn onto the
	// course is the shorter one rather than the hold's direction.
	switch entry {
	case av.HoldEntryDirect:
		return maneuvers

	case av.HoldEntryParallel:
		intercept := math.OffsetHeading(inbound, util.Select(turn == av.TurnRight, -40, 40))
		return append(maneuvers,
			turnToTrack(outbound, av.TurnClosest),
			entryLeg(outbound),
			turnToTrack(intercept, oppositeTurnDirection(turn)),
			flyTrackUntilIntercept(intercept, turn, fix, inbound),
			turnToTrack(inbound, av.TurnClosest),
			flyInboundToFix(fix, inbound))

	case av.HoldEntryTeardrop:
		teardrop := math.OffsetHeading(inbound, util.Select(turn == av.TurnRight, 150, -150))
		base := math.OppositeHeading(teardrop)
		return append(maneuvers,
			turnToTrack(teardrop, av.TurnClosest),
			entryLeg(teardrop),
			turnToTrack(base, turn),
			flyTrackUntilIntercept(base, turn, fix, inbound),
			turnToTrack(inbound, av.TurnClosest),
			flyInboundToFix(fix, inbound))

	default:
		panic(fmt.Sprintf("unhandled hold entry type: %d", entry))
	}
}

// outboundLeg returns a LateralManeuver for the outbound leg of a
// procedure turn, using the correct completion condition based on what was
// specified: UntilDist if a distance was given, UntilTime if a time was
// given. scale multiplies the extent (e.g. 1.5 for teardrop legs).
func outboundLeg(nav *Nav, pt *av.ProcedureTurn, heading math.MagneticHeading, scale float32) LateralManeuver {
	return LateralManeuver{
		Heading: heading,
		Turn:    av.TurnClosest,
		Until:   procedureTurnLegCompletion(nav, pt, scale),
	}
}

func outboundTrackLeg(nav *Nav, pt *av.ProcedureTurn, track math.MagneticHeading, scale float32) LateralManeuver {
	return LateralManeuver{
		Track: track,
		Turn:  av.TurnClosest,
		Until: procedureTurnLegCompletion(nav, pt, scale),
	}
}

func procedureTurnLegCompletion(nav *Nav, pt *av.ProcedureTurn, scale float32) ManeuverComplete {
	nm, minutes := pt.LegLimit(nav.Approach.Assigned.Type)
	switch {
	case nm > 0:
		return ManeuverComplete{Type: UntilDist, Dist: nm * scale}
	case minutes > 0:
		return ManeuverComplete{Type: UntilTime, Seconds: minutes * 60 * scale}
	default:
		panic(fmt.Sprintf("unhandled approach type: %s", nav.Approach.Assigned.Type))
	}
}

///////////////////////////////////////////////////////////////////////////
// Holds

type FlyHold struct {
	Hold        av.Hold
	FixLocation math.Point2LL
	Entry       av.HoldEntry
	Maneuvers   []LateralManeuver
	Cancel      bool // when set, we end the hold after the last leg
}

func (nav *Nav) HoldAtFix(callsign string, fix string, hold *av.Hold) speech.CommandIntent {
	defer nav.record("HoldAtFix", callsign, fix, hold)()
	if _, ok := nav.lookup().Waypoint(fix); !ok {
		return speech.MakeUnableIntent("unable. {fix} isn't a valid fix", fix)
	} else if !nav.fixInRoute(fix) {
		return speech.MakeUnableIntent("unable. {fix} isn't in our route", fix)
	}

	// Use controller-specified hold if provided, otherwise look up published hold
	var h av.Hold
	if hold != nil {
		// Controller-specified hold
		h = *hold
	} else {
		// Published hold
		holds, ok := nav.lookup().Holds(fix)
		if !ok || len(holds) == 0 {
			return speech.MakeUnableIntent("unable. no published hold at {fix}", fix)
		}
		h = holds[0]
	}

	if len(nav.Waypoints) > 0 && nav.Waypoints[0].Fix == h.Fix && nav.Heading.Assigned == nil {
		// We're already direct to it for the next fix; get started.
		nav.Heading = Heading{Hold: nav.makeFlyHold(callsign, h)}
	} else if nav.hasDeferredRoute() && nav.DeferredNavHeading.Waypoints[0].Fix == h.Fix {
		nav.DeferredNavHeading.Heading.Hold = nav.makeFlyHold(callsign, h)
	} else {
		// It's a later fix. Queue it up; we'll return to it when it's the next waypoint upcoming.
		// Clobber any altitude or heading assignments associated with the fix.
		nav.FixAssignments[h.Fix] = FixAssignment{Hold: &h}
	}

	nav.leaveApproach()

	turnDir := util.Select(h.TurnDirection == av.TurnRight, "right", "left")
	var legLength string
	if h.LegLengthNM > 0 {
		legLength = fmt.Sprintf("%g mile", h.LegLengthNM)
	} else {
		legLength = fmt.Sprintf("%g minute", h.LegMinutes)
	}

	return speech.NavigationIntent{
		Type:          speech.NavHold,
		Fix:           h.Fix,
		HoldDirection: turnDir,
		HoldLegLength: legLength,
	}
}

func (nav *Nav) makeFlyHold(callsign string, hold av.Hold) *FlyHold {
	// Calculate heading from aircraft's current position to fix
	pHold, _ := nav.lookup().Waypoint(hold.Fix)
	hdg := math.TrueToMagnetic(math.Heading2LL(nav.FlightState.Position, pHold),
		nav.FlightState.MagneticVariation)

	NavLog(callsign, Time{}, NavLogHold, "makeFlyHold: headingToFix=%.1f hold_inbound=%.1f turn=%s -> %s",
		hdg, hold.InboundCourse, hold.TurnDirection, hold.Entry(hdg).String())

	fh := &FlyHold{
		Hold:        hold,
		FixLocation: pHold,
		Entry:       hold.Entry(hdg),
	}
	fh.Maneuvers = fh.entryManeuvers()
	return fh
}

// holdAtNextFix starts the hold the controller assigned at the next
// waypoint, if there is one.
func (nav *Nav) holdAtNextFix(callsign string) {
	if len(nav.Waypoints) == 0 {
		return
	}
	if nfa, ok := nav.FixAssignments[nav.Waypoints[0].Fix]; ok && nfa.Hold != nil {
		nav.Heading = Heading{Hold: nav.makeFlyHold(callsign, *nfa.Hold)}
	}
}

// HoldingAt reports whether the aircraft is flying a hold at fix or will
// enter one when it reaches the fix.
func (nav *Nav) HoldingAt(fix string) bool {
	if hold := nav.Heading.Hold; hold != nil {
		return hold.Hold.Fix == fix
	}
	nfa, ok := nav.FixAssignments[fix]
	return ok && nfa.Hold != nil && nav.fixInRoute(fix)
}

// LeaveHold has the aircraft finish the lap of its hold at fix that it is
// flying and resume its route when it next reaches the fix. If it hasn't
// reached the hold yet, it flies on past the fix.
func (nav *Nav) LeaveHold(fix string) {
	defer nav.record("LeaveHold", fix)()
	if hold := nav.Heading.Hold; hold != nil && hold.Hold.Fix == fix {
		hold.Cancel = true
	}
	if nfa, ok := nav.FixAssignments[fix]; ok && nfa.Hold != nil {
		nfa.Hold = nil
		nav.FixAssignments[fix] = nfa
	}
}

// LeavingHoldAt reports whether the aircraft has been told to leave its
// hold at fix and is flying the hold's last leg, toward the fix where it
// leaves.
func (nav *Nav) LeavingHoldAt(fix string) bool {
	hold := nav.Heading.Hold
	return hold != nil && hold.Hold.Fix == fix && hold.Cancel && len(hold.Maneuvers) == 1
}

// GetHeading returns the heading and turn direction for the hold's current
// leg, flying its entry and then circuits until it is cancelled.
func (fh *FlyHold) GetHeading(callsign string, nav *Nav, wxs wx.Sample, simTime Time) (math.MagneticHeading, av.TurnDirection) {
	if !fh.activateManeuvers(nav, wxs) {
		return nav.FlightState.Heading, av.TurnClosest
	}

	result := nav.flyManeuvers(&fh.Maneuvers, wxs, simTime)
	if result.completed {
		result = fh.completeManeuverSet(nav, wxs, result)
	}

	dist := math.NMDistance2LL(nav.FlightState.Position, fh.FixLocation)
	NavLog(callsign, simTime, NavLogHold, "entry=%s step=%s acHdg=%.1f targetHdg=%.1f turn=%v dist=%.1fnm",
		fh.Entry.String(), fh.currentStep(), nav.FlightState.Heading, result.heading, result.turn, dist)

	return result.heading, result.turn
}

func (fh *FlyHold) activateManeuvers(nav *Nav, wxs wx.Sample) bool {
	if len(fh.Maneuvers) > 0 {
		return true
	}
	if fh.Cancel {
		nav.Heading = Heading{}
		return false
	}
	fh.Maneuvers = fh.circuitManeuvers(nav, wxs)
	return true
}

func (fh *FlyHold) completeManeuverSet(nav *Nav, wxs wx.Sample, result maneuverResult) maneuverResult {
	if !fh.activateManeuvers(nav, wxs) {
		return result
	}
	m := &fh.Maneuvers[0]
	return maneuverResult{heading: m.targetHeading(nav, wxs), turn: m.Turn}
}

func (fh *FlyHold) currentStep() string {
	if len(fh.Maneuvers) == 0 {
		return "none"
	}
	return fh.Maneuvers[0].String()
}

func (fh *FlyHold) entryManeuvers() []LateralManeuver {
	holdTurn := fh.turnDirection()
	return racetrackEntryManeuvers(fh.Entry, fh.FixLocation, fh.Hold.InboundCourse, holdTurn,
		func(track math.MagneticHeading) LateralManeuver {
			return flyTrackForTime(track, 70)
		})
}

func (fh *FlyHold) circuitManeuvers(nav *Nav, wxs wx.Sample) []LateralManeuver {
	outbound := fh.outboundHeading(nav, wxs)
	turn := fh.turnDirection()
	// Don't turn all the way so that we don't over-turn (given tracks/wind correction) and then
	// swing back toward the fix; this way, going direct to the fix will finish the turn.
	almostInbound := math.OffsetHeading(outbound, util.Select(turn == av.TurnRight, 120, -120))

	return []LateralManeuver{
		turnToHeading(outbound, turn),
		fh.outboundLeg(nav, wxs, outbound),
		turnToHeading(almostInbound, turn),
		flyTowardFix(fh.FixLocation),
	}
}

func (fh *FlyHold) outboundHeading(nav *Nav, wxs wx.Sample) math.MagneticHeading {
	inbound := fh.Hold.InboundCourse
	outbound := math.OppositeHeading(inbound)

	inboundHeading := nav.headingForTrack(inbound, wxs)
	inboundWCA := math.HeadingSignedTurn(inbound, inboundHeading)
	outboundCorrection := math.Clamp(-3*inboundWCA, -45, 45)
	return math.OffsetHeading(outbound, outboundCorrection)
}

func (fh *FlyHold) outboundLeg(nav *Nav, wxs wx.Sample, heading math.MagneticHeading) LateralManeuver {
	if fh.Hold.LegLengthNM > 0 {
		return flyHeadingForDistance(heading, fh.Hold.LegLengthNM)
	}

	mins := fh.Hold.LegMinutes
	if mins == 0 {
		mins = float32(util.Select(nav.FlightState.Altitude < 14000, 1.0, 1.5))
	}

	inbound := math.MagneticToTrue(fh.Hold.InboundCourse, nav.FlightState.MagneticVariation)
	seconds := mins*60 + wxs.Component(inbound)*mins
	return flyHeadingForTime(heading, max(15, seconds))
}

func (fh *FlyHold) turnDirection() av.TurnDirection {
	return util.Select(fh.Hold.TurnDirection == av.TurnRight, av.TurnRight, av.TurnLeft)
}
