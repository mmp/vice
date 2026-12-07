// aviation/route.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// WaypointArray

type WaypointArray []Waypoint

// containsFix reports whether the route passes over the named fix.
func (wa WaypointArray) containsFix(fix string) bool {
	return slices.ContainsFunc(wa, func(wp Waypoint) bool { return wp.Fix == fix })
}

// HasHumanHandoff returns true if any waypoint has HumanHandoff set.
func (wa WaypointArray) HasHumanHandoff() bool {
	return slices.ContainsFunc(wa, Waypoint.HasHumanHandoff)
}

// HandoffControllers returns the positions the route names as handoff targets
// in any of its waypoints' action groups. These are the /hoXX handoffs, which
// name where the track goes; the bare /ho of HasHumanHandoff leaves that to
// whoever is working the flow.
func (wa WaypointArray) HandoffControllers() []ControlPosition {
	var controllers []ControlPosition
	add := func(pos ControlPosition) {
		if pos != "" && !slices.Contains(controllers, pos) {
			controllers = append(controllers, pos)
		}
	}
	for _, wp := range wa {
		for _, group := range wp.ActionGroups() {
			add(group.Actions.HandoffController)
		}
	}
	return controllers
}

func (wa WaypointArray) Encode() string {
	var entries []string
	for i, w := range wa {
		var s strings.Builder
		s.WriteString(w.Fix)
		if ar := w.AltitudeRestriction(); ar != nil {
			s.WriteString("/a" + ar.Encoded())
		}
		if sr := w.SpeedRestriction(); sr != nil {
			s.WriteString("/s" + sr.Encoded())
		}
		if pt := w.ProcedureTurn(); pt != nil {
			if pt.Type == PTStandard45 {
				if !pt.RightTurns {
					s.WriteString("/lpt45")
				} else {
					s.WriteString("/pt45")
				}
			} else {
				if !pt.RightTurns {
					s.WriteString("/lhilpt")
				} else {
					s.WriteString("/hilpt")
				}
			}
			if pt.MinuteLimit != 0 {
				s.WriteString(fmt.Sprintf("%.1fmin", pt.MinuteLimit))
			} else if pt.NmLimit != 0 {
				s.WriteString(fmt.Sprintf("%.1fnm", pt.NmLimit))
			}
			if pt.Entry180NoPT {
				s.WriteString("/nopt180")
			}
			if pt.ExitAltitude != 0 {
				s.WriteString(fmt.Sprintf("/pta%d", pt.ExitAltitude))
			}
		}
		if w.IAF() {
			s.WriteString("/iaf")
		}
		if w.IF() {
			s.WriteString("/if")
		}
		if w.FAF() {
			s.WriteString("/faf")
		}
		if w.NoPT() {
			s.WriteString("/nopt")
		}
		if w.FlyOver() {
			s.WriteString("/flyover")
		}
		if arc := w.Arc(); arc != nil {
			switch arc.Direction {
			case DMEArcDirectionClockwise:
				s.WriteString("/rarc")
			case DMEArcDirectionCounterClockwise:
				s.WriteString("/larc")
			default:
				s.WriteString("/arc")
			}
			if arc.Fix != "" {
				s.WriteString(strconv.FormatFloat(float64(arc.Radius), 'f', -1, 32) + arc.Fix)
			} else {
				s.WriteString(strconv.FormatFloat(float64(arc.Length), 'f', -1, 32))
			}
		}
		for _, group := range w.ActionGroups() {
			s.WriteString(group.Encoded())
		}
		if aw := w.Airway(); aw != "" {
			s.WriteString("/airway" + aw)
		}
		if w.OnSID() {
			s.WriteString("/sid")
		}
		if w.OnSTAR() {
			s.WriteString("/star")
		}
		if w.OnApproach() {
			s.WriteString("/appr")
		}
		if w.AirworkRadius() != 0 {
			s.WriteString(fmt.Sprintf("/airwork%dnm%dm", w.AirworkRadius(), w.AirworkMinutes()))
		}
		if w.Radius() != 0 {
			s.WriteString(fmt.Sprintf("/radius%.1f", w.Radius()))
		}
		if w.Shift() != 0 {
			s.WriteString(fmt.Sprintf("/shift%.1f", w.Shift()))
		}

		// The turn direction to the next fix is given on the fix before it.
		if i+1 < len(wa) {
			switch wa[i+1].Turn() {
			case TurnLeft:
				s.WriteString("/ld")
			case TurnRight:
				s.WriteString("/rd")
			}
		}

		entries = append(entries, s.String())
	}

	return strings.Join(entries, " ")
}

func (wa *WaypointArray) UnmarshalJSON(b []byte) error {
	if len(b) >= 2 && b[0] == '"' && b[len(b)-1] == '"' {
		// Handle the string encoding used in scenario JSON files
		wp, err := parseWaypoints(string(b[1 : len(b)-1]))
		if err == nil {
			*wa = wp
		}
		return err
	} else {
		// Otherwise unmarshal it normally
		var wp []Waypoint
		err := json.Unmarshal(b, &wp)
		if err == nil {
			*wa = wp
		}
		return err
	}
}

// Clone returns a copy of the waypoints that shares nothing with the
// original, so that initializing the copy leaves the original untouched.
func (wa WaypointArray) Clone() WaypointArray {
	wps := util.DuplicateSlice(wa)
	for i := range wps {
		wps[i] = wps[i].Clone()
	}
	return wps
}

// RouteString renders the waypoints back to a route string. A run of them
// sharing an airway collapses to its two ends.
func (wa WaypointArray) RouteString() string {
	var r []string
	airway := ""
	for _, wp := range wa {
		wpAirway := wp.Airway()
		if airway != "" && wpAirway == airway {
			// This fix was automatically added for an airway so don't include it here.
			continue
		}
		r = append(r, wp.Fix)

		if wpAirway != airway {
			if wpAirway != "" {
				r = append(r, wpAirway)
			}
			airway = wpAirway
		}
	}
	return strings.Join(r, " ")
}

func (wa WaypointArray) CheckDeparture(e *util.ErrorLogger, elevation int, controllers map[ControlPosition]*Controller, checkScratchpads func(string) bool) {
	defer e.CheckDepth(e.CurrentDepth())

	wa.checkBasics(e, controllers, checkScratchpads)
	wa.checkClearedToFiledAltitude(e)

	var lastMin float32 // previous minimum altitude restriction
	var minFix string

	for _, wp := range wa {
		e.Push(wp.Fix)
		if wp.IAF() || wp.IF() || wp.FAF() {
			e.ErrorString("Unexpected IAF/IF/FAF specification in departure")
		}
		for _, group := range wp.ActionGroups() {
			// @a altitudes are MSL, so one at or below the field elevation is
			// met the moment the aircraft starts rolling. Almost always a
			// missing factor of 100.
			if group.Until.Type == WaypointActionAltitude && group.Until.Altitude <= elevation {
				sign := util.Select(group.Until.AtOrAbove, "+", "-")
				e.ErrorString("/@a%d%s is at or below the %d' field elevation, so it takes effect immediately. Is it supposed to be /@a%d%s?",
					group.Until.Altitude, sign, elevation, group.Until.Altitude*100, sign)
			}
			if alt := group.Actions.ClimbAltitude; alt != 0 && alt <= elevation {
				e.ErrorString("/c%d is at or below the %d' field elevation", alt, elevation)
			}
			if alt := group.Actions.DescendAltitude; alt != 0 && alt <= elevation {
				e.ErrorString("/d%d is at or below the %d' field elevation", alt, elevation)
			}
		}
		if war := wp.AltitudeRestriction(); war != nil {
			checkAltitudeRange(e, *war)
			if war.Range[0] != 0 {
				if lastMin != 0 && war.Range[0] < lastMin {
					// our minimum must be >= the previous minimum
					e.ErrorString("Minimum altitude %s is lower than previous fix %s's minimum %s",
						FormatAltitude(war.Range[0]), minFix, FormatAltitude(lastMin))
				}
				lastMin = war.Range[0]
				minFix = wp.Fix
			}
		}

		e.Pop()
	}
}

func (wa WaypointArray) checkBasics(e *util.ErrorLogger, controllers map[ControlPosition]*Controller, checkScratchpad func(string) bool) {
	defer e.CheckDepth(e.CurrentDepth())

	checkFeet := func(qualifier string, alt int) {
		if alt > 0 && float32(alt) < minCrossingAltitude {
			hundredsOfFeetError(e, fmt.Sprintf("/%s%d", qualifier, alt), fmt.Sprintf("/%s%d", qualifier, alt*100))
		}
	}

	for i, wp := range wa {
		e.Push(wp.Fix)
		if sr := wp.SpeedRestriction(); sr != nil {
			checkSpeedRange(e, *sr)
		}

		if pt := wp.ProcedureTurn(); pt != nil {
			checkFeet("pta", pt.ExitAltitude)
		}

		if wp.AirworkMinutes() > 0 {
			if ar := wp.AltitudeRestriction(); ar == nil {
				e.ErrorString(`Must provide altitude range via "/aXXX-YYY" with /airwork`)
			} else if ar.Range[0] == 0 || ar.Range[1] == MaxAltitude {
				e.ErrorString(`Must provide top and bottom in altitude range "/aXXX-YYY" with /airwork`)
			} else if ar.Range[1]-ar.Range[0] < 2000 {
				e.ErrorString("Must provide at least 2,000' of altitude range with /airwork")
			}
		}

		for _, group := range wp.ActionGroups() {
			if !wa.atEnd(i) {
				checkFeet("c", group.Actions.ClimbAltitude)
				checkFeet("d", group.Actions.DescendAltitude)
			}
			if po := group.Actions.PointOut; po != "" {
				if !util.MapContains(controllers,
					func(_ ControlPosition, ctrl *Controller) bool {
						return ctrl.PositionId() == po
					}) {
					e.ErrorString("No controller found with id %q for point out", po)
				}
			}
			if hc := group.Actions.HandoffController; hc != "" {
				if !util.MapContains(controllers,
					func(_ ControlPosition, ctrl *Controller) bool {
						return ctrl.PositionId() == ControlPosition(hc)
					}) {
					e.ErrorString("No controller found with id %q for handoff", hc)
				}
			}
			if !checkScratchpad(group.Actions.PrimaryScratchpad) {
				e.ErrorString("%s: invalid primary_scratchpad", group.Actions.PrimaryScratchpad)
			}
			if !checkScratchpad(group.Actions.SecondaryScratchpad) {
				e.ErrorString("%s: invalid secondary scratchpad", group.Actions.SecondaryScratchpad)
			}
		}

		if i == 0 && wp.Shift() > 0 {
			e.ErrorString("Can't specify /shift at the first fix in a route")
		}
		if wp.Radius() > 0 && wp.Shift() > 0 {
			e.ErrorString("Can't specify both /radius and /shift at the same fix")
		}
		if wp.FlyOver() {
			wa.checkTurnAfterFlyOver(i, e)
		}

		e.Pop()
	}
}

// flyOverCheckSpeed is the speed, in knots, that checkTurnAfterFlyOver
// assumes. Slower than nearly any aircraft flies a route, it makes the turn
// radius small, so a turn that's too tight for it is too tight for all of
// them.
const flyOverCheckSpeed = 180

// checkTurnAfterFlyOver reports a /flyover fix at wa[i] followed by a fix the
// aircraft can't turn to after flying over it: one inside the circle a
// standard rate turn toward it flies at flyOverCheckSpeed. Procedure turns,
// headings, and DME arcs leave the fix some other way than toward the next
// fix, so they aren't checked.
func (wa WaypointArray) checkTurnAfterFlyOver(i int, e *util.ErrorLogger) {
	j := wa.nextChartedFix(i)
	if i == 0 || j == len(wa) || wa[i].ProcedureTurn() != nil || wa[j].Arc() != nil {
		return
	}
	if _, ok := wa[i].HeadingAction(); ok {
		return
	}
	prev, wp, next := wa[i-1].Location, wa[i].Location, wa[j].Location
	if prev.IsZero() || wp.IsZero() || next.IsZero() {
		return
	}

	inbound := math.Heading2LL(prev, wp)
	turn := math.HeadingSignedTurn(inbound, math.Heading2LL(wp, next))
	switch wa[j].Turn() {
	case TurnRight:
		turn = util.Select(turn < 0, turn+360, turn)
	case TurnLeft:
		turn = util.Select(turn > 0, turn-360, turn)
	}
	if math.Abs(turn) >= 180 {
		return
	}

	// A fix at distance d and turn angle θ is inside the circle of radius r
	// the turn flies if d < 2 r sin θ. A standard rate turn is 3 degrees a
	// second.
	r := float32(flyOverCheckSpeed) / 3600 / math.Radians(float32(3))
	dist := math.NMDistance2LL(wp, next)
	if need := 2 * r * math.Sin(math.Radians(math.Abs(turn))); dist < need {
		e.ErrorString("the %.0f degree turn to %s %.2fnm after this /flyover fix needs %.2fnm even at %d knots",
			math.Abs(turn), wa[j].Fix, dist, need, flyOverCheckSpeed)
	}
}

func CheckApproaches(e *util.ErrorLogger, wps []WaypointArray, requireFAF bool, controllers map[ControlPosition]*Controller,
	checkScratchpad func(string) bool) {
	defer e.CheckDepth(e.CurrentDepth())

	foundFAF := false
	for _, w := range wps {
		w.checkBasics(e, controllers, checkScratchpad)
		w.checkDescending(e)

		if len(w) < 2 {
			e.ErrorString("must have at least two waypoints in an approach")
		}

		for _, wp := range w {
			if wp.FAF() {
				foundFAF = true
			}
		}
	}
	if requireFAF && !foundFAF {
		e.ErrorString("No /faf specifier found in approach")
	}
}

// minCrossingAltitude is the lowest altitude we accept in a route qualifier
// away from the runway. Route altitudes are in feet, so a lower one is
// almost always a missing factor of 100.
const minCrossingAltitude float32 = 500

// minRouteAltitude and maxRouteAltitude bound the altitudes we accept in a
// route's crossing restrictions; outside them, the value is a typo rather
// than a restriction. The floor allows for fields below sea level: the
// lowest runway threshold in the CIFP is KCLR's, at -145'.
const (
	minRouteAltitude float32 = -1000
	maxRouteAltitude float32 = 50000
)

// atEnd reports whether the i'th waypoint is where the route effectively
// ends: the aircraft is at the runway there, so low altitudes are expected.
func (wa WaypointArray) atEnd(i int) bool {
	return i+1 == len(wa) || wa[i].HasDeleteAction() || wa[i+1].HasDeleteAction()
}

func hundredsOfFeetError(e *util.ErrorLogger, given, scaled string) {
	e.ErrorString("%s is below %s, which is almost certainly not intended. Is it supposed to be %s?",
		given, FormatAltitude(minCrossingAltitude), scaled)
}

// minRouteSpeed and maxRouteSpeed bound the airspeeds we accept in scenarios,
// both initial speeds and crossing restrictions; outside them the value is a
// typo rather than an airspeed. The floor leaves room for light GA, which
// spawns off the runway as slow as 60 knots.
const (
	minRouteSpeed = 50
	maxRouteSpeed = 350
)

// minMach and maxMach bound Mach numbers, which are otherwise exempt from the
// knots range; "M8500" parses as Mach 85 and is as much a typo as the rest.
// The ceiling covers Concorde, the only supersonic type in the performance
// database, which tops out at Mach 2.04.
const (
	minMach = 0.3
	maxMach = 2.5
)

func checkSpeed(e *util.ErrorLogger, what string, speed Airspeed) {
	if speed.IsMach {
		if speed.Value < minMach || speed.Value > maxMach {
			e.ErrorString("%s %s: Mach must be between %g and %g", what, speed, minMach, maxMach)
		}
	} else if speed.Value < minRouteSpeed || speed.Value > maxRouteSpeed {
		e.ErrorString("%s %s: speeds must be between %d and %d knots", what, speed, minRouteSpeed, maxRouteSpeed)
	}
}

// checkAssignedAltitudes reports an "assigned_altitude" that does not pair
// up with "initial_altitude": it gives either one altitude for all spawns or
// one for each initial altitude.
func checkAssignedAltitudes(assigned []float32, initial []int, e *util.ErrorLogger) {
	if len(assigned) > 1 && len(assigned) != len(initial) {
		e.ErrorString(`"assigned_altitude" gives %d altitudes but "initial_altitude" gives %d`,
			len(assigned), len(initial))
	}
}

// spawnAssignedAltitude returns the altitude assigned to a flight that
// spawns at the i'th of its initial altitudes, or 0 if it has none.
func spawnAssignedAltitude(assigned []float32, i int) float32 {
	switch len(assigned) {
	case 0:
		return 0
	case 1:
		return assigned[0]
	default:
		return assigned[i]
	}
}

func checkSpeedRange(e *util.ErrorLogger, sr SpeedRestriction) {
	if sr.IsMach {
		checkSpeed(e, "speed restriction", sr.Speed())
		return
	}
	// A zero lower bound or a MaxRestrictionSpeed upper bound means unbounded
	// rather than an airspeed to check.
	unreasonable := func(s float32) bool { return s < minRouteSpeed || s > maxRouteSpeed }
	if (sr.Range[0] != 0 && unreasonable(sr.Range[0])) ||
		(sr.Range[1] != MaxRestrictionSpeed && unreasonable(sr.Range[1])) {
		e.ErrorString("invalid speed restriction %s: speeds must be between %d and %d knots",
			sr.Encoded(), minRouteSpeed, maxRouteSpeed)
	}
}

func checkAltitudeRange(e *util.ErrorLogger, ar AltitudeRestriction) {
	unreasonable := func(alt float32) bool {
		return alt < minRouteAltitude || alt >= maxRouteAltitude
	}
	if unreasonable(ar.Range[0]) || (ar.Range[1] != MaxAltitude && unreasonable(ar.Range[1])) {
		e.ErrorString("Invalid altitude restriction %q: altitudes must be between %s and FL500",
			ar.Encoded(), FormatAltitude(minRouteAltitude))
	}
}

func (wa WaypointArray) CheckArrival(e *util.ErrorLogger, ctrl map[ControlPosition]*Controller, approachAssigned bool,
	checkScratchpad func(string) bool) {
	defer e.CheckDepth(e.CurrentDepth())

	wa.checkBasics(e, ctrl, checkScratchpad)
	wa.checkDescending(e)
	wa.rejectClearedToFiledAltitude(e, "arrivals")
	haveHO := false

	for i, wp := range wa {
		e.Push(wp.Fix)
		if wp.IAF() || wp.IF() || wp.FAF() {
			e.ErrorString("Unexpected IAF/IF/FAF specification in arrival")
		}
		if ar := wp.AltitudeRestriction(); ar != nil && !wa.atEnd(i) {
			alt := ar.Range[0]
			if ar.Range[1] != MaxAltitude {
				alt = max(alt, ar.Range[1])
			}
			if alt > 0 && alt < minCrossingAltitude {
				scaled := *ar
				scaled.Range[0] *= 100
				if scaled.Range[1] != MaxAltitude {
					scaled.Range[1] *= 100
				}
				hundredsOfFeetError(e, "/a"+ar.Encoded(), "/a"+scaled.Encoded())
			}
		}
		for _, group := range wp.ActionGroups() {
			if group.Actions.ClearApproach && !approachAssigned {
				e.ErrorString("/clearapp specified but no approach has been assigned")
			}
			if group.Actions.InterceptApproach && !approachAssigned {
				e.ErrorString("/intercept specified but no approach has been assigned")
			}
			if group.Actions.HumanHandoff {
				haveHO = true
			}
			if group.Actions.TransferComms && !haveHO {
				e.ErrorString("Must have /ho to handoff to a human controller before /tc")
			}
		}
		e.Pop()
	}
}

// checkApproachJoins reports /clearapp and /intercept actions the aircraft
// won't be able to act on. Both join appr by looking for a fix that the route
// and the approach share, so something from the action's own fix onward has
// to be on it. An open-ended heading action is the exception: the aircraft
// keeps that heading until a controller intervenes and is vectored to the
// approach course, so it needs no shared fix.
func (wa WaypointArray) checkApproachJoins(appr *Approach, e *util.ErrorLogger) {
	defer e.CheckDepth(e.CurrentDepth())

	onApproach := func(fix string) bool {
		return slices.ContainsFunc(appr.Waypoints, func(route WaypointArray) bool {
			return slices.ContainsFunc(route, func(wp Waypoint) bool { return wp.Fix == fix })
		})
	}

	onHeading := false
	for i, wp := range wa {
		if _, kind := ActionGroupHeading(wp.ActionGroups()); kind == ActionGroupHeadingAssigned {
			onHeading = true
		}
		if onHeading {
			continue
		}

		var action string
		if slices.ContainsFunc(wp.ActionGroups(), func(g WaypointActionGroup) bool { return g.Actions.ClearApproach }) {
			action = "/clearapp"
		} else if wp.HasInterceptApproachAction() {
			action = "/intercept"
		} else {
			continue
		}

		if slices.ContainsFunc(wa[i:], func(wp Waypoint) bool { return onApproach(wp.Fix) }) {
			continue
		}

		e.Push(wp.Fix)
		e.ErrorString("%s can't join the %s: neither this fix nor any after it is on it",
			action, appr.FullName)
		e.Pop()
	}
}

func (wa WaypointArray) CheckOverflight(e *util.ErrorLogger, ctrl map[ControlPosition]*Controller, checkScratchpads func(string) bool) {
	wa.checkBasics(e, ctrl, checkScratchpads)
	wa.checkProcedureActions(e)
	wa.rejectClearedToFiledAltitude(e, "overflights")
}

// checkClearedToFiledAltitude reports /cfiled actions in a departure route
// that have no effect or that a later altitude action would contradict.
// /cfiled only ends the hold of the altitude actions before it, and once it
// has, a virtual controller may climb the aircraft to cruise before a later
// altitude action is reached.
func (wa WaypointArray) checkClearedToFiledAltitude(e *util.ErrorLogger) {
	defer e.CheckDepth(e.CurrentDepth())

	haveAltitudeAction, cleared := false, false
	for _, wp := range wa {
		e.Push(wp.Fix)
		for _, group := range wp.ActionGroups() {
			if group.Actions.hasAltitudeAction() {
				if cleared {
					e.ErrorString("/c, /d, /cvs, and /dvs may not follow /cfiled")
				}
				haveAltitudeAction = true
			}
			if group.Actions.ClearedToFiledAltitude {
				if !haveAltitudeAction {
					e.ErrorString("/cfiled has no effect without an earlier /c, /d, /cvs, or /dvs")
				}
				cleared = true
			}
		}
		e.Pop()
	}
}

// rejectClearedToFiledAltitude reports /cfiled actions in a route that is
// not a departure's; only departures are climbed to cruise.
func (wa WaypointArray) rejectClearedToFiledAltitude(e *util.ErrorLogger, kind string) {
	defer e.CheckDepth(e.CurrentDepth())

	for _, wp := range wa {
		if slices.ContainsFunc(wp.ActionGroups(), func(g WaypointActionGroup) bool {
			return g.Actions.ClearedToFiledAltitude
		}) {
			e.Push(wp.Fix)
			e.ErrorString("/cfiled applies only to departures, not %s", kind)
			e.Pop()
		}
	}
}

// checkProcedureActions reports /cvs, /dvs, /cv, and /dv actions the
// aircraft won't be able to act on. The fix is behind the aircraft by the
// time its actions run, so the procedure to climb or descend via must have
// a fix still ahead. It must be called after the waypoints' OnSID and
// OnSTAR flags have been set.
func (wa WaypointArray) checkProcedureActions(e *util.ErrorLogger) {
	defer e.CheckDepth(e.CurrentDepth())

	for i, wp := range wa {
		sidAhead := slices.ContainsFunc(wa[i+1:], Waypoint.OnSID)
		starAhead := slices.ContainsFunc(wa[i+1:], Waypoint.OnSTAR)

		e.Push(wp.Fix)
		for _, group := range wp.ActionGroups() {
			if group.Actions.ClimbViaSID && !sidAhead {
				e.ErrorString("climb via SID: no fix ahead is on a SID")
			}
			if group.Actions.DescendViaSTAR && !starAhead {
				e.ErrorString("descend via STAR: no fix ahead is on a STAR")
			}
		}
		e.Pop()
	}
}

func (wa WaypointArray) checkDescending(e *util.ErrorLogger) {
	defer e.CheckDepth(e.CurrentDepth())

	// or at least, check not climbing...
	var lastMin float32
	var minFix string // last fix that established a specific minimum alt

	for _, wp := range wa {
		e.Push(wp.Fix)

		if war := wp.AltitudeRestriction(); war != nil {
			if war.Range[0] > war.Range[1] {
				e.ErrorString("Minimum altitude %s is higher than maximum %s",
					FormatAltitude(war.Range[0]), FormatAltitude(war.Range[1]))
			}

			checkAltitudeRange(e, *war)

			if war.Range[0] != 0 {
				if minFix != "" && war.Range[0] > lastMin {
					e.ErrorString("Minimum altitude %s is higher than previous fix %s's minimum %s",
						FormatAltitude(war.Range[0]), minFix, FormatAltitude(lastMin))
				}
				minFix = wp.Fix
				lastMin = war.Range[0]
			}
		}

		e.Pop()
	}

}

// RouteRayIntersection extends math.RayRouteIntersection with the index of
// the WaypointArray the hit falls on.
type RouteRayIntersection struct {
	math.RayRouteIntersection
	RouteIndex int
}

// IntersectRayWithRoutes runs math.IntersectRayWithRoute on each entry in
// routes and returns all hits. Callers apply their own scoring (closest,
// earliest, turn-angle tiers, etc.).
func IntersectRayWithRoutes(origin math.Point2LL, heading math.TrueHeading, routes []WaypointArray) []RouteRayIntersection {
	var hits []RouteRayIntersection
	for ri, route := range routes {
		pts := make([]math.Point2LL, len(route))
		for i, wp := range route {
			pts[i] = wp.Location
		}
		for _, h := range math.IntersectRayWithRoute(origin, heading, pts) {
			hits = append(hits, RouteRayIntersection{RayRouteIntersection: h, RouteIndex: ri})
		}
	}
	return hits
}

func RandomizeRoute(w []Waypoint, r *rand.Rand, randomizeAltitudeRange bool, perf AircraftPerformance, nmPerLongitude float32,
	magneticVariation float32, airport ICAOAirportCode, lg *log.Logger) {
	// Random values used for altitude and position randomization
	rtheta, rrad := r.Float32(), r.Float32()
	ralt := r.Float32()

	// We use this to some random variation to the random sample after each
	// use. In this way, there's some correlation between adjacent
	// waypoints: if they're relatively high at one, they'll tend to be
	// relatively high at the next one, though the random choices still
	// vary a bit.
	jitter := func(v float32) float32 {
		v += r.Float32Range(-0.1, 0.1)
		if v < 0 {
			v = -v
		} else if v > 1 {
			v = 1 - (v - 1)
		}
		return v
	}

	for i := range w {
		wp := &w[i]
		if rad := wp.Radius(); rad > 0 {
			// Work in nm coordinates
			p := math.LL2NM(wp.Location, nmPerLongitude)

			// radius and theta
			r := math.Sqrt(rrad) * rad // equi-area mapping
			const Pi = 3.1415926535
			t := 2 * Pi * rtheta

			pp := math.Add2f(p, math.Scale2f(math.SinCos(t), r))
			wp.Location = math.NM2LL(pp, nmPerLongitude)
			wp.InitExtra().Radius = 0 // clean up

			rtheta = jitter(rtheta)
			rrad = jitter(rrad)
		} else if sh := wp.Shift(); sh > 0 {
			p0, p1 := math.LL2NM(w[i-1].Location, nmPerLongitude), math.LL2NM(w[i].Location, nmPerLongitude)
			v := math.Normalize2f(math.Sub2f(p1, p0))
			t := math.Lerp(rrad, -sh, sh)
			p := math.Add2f(p1, math.Scale2f(v, t))
			wp.Location = math.NM2LL(p, nmPerLongitude)

			wp.InitExtra().Shift = 0 // clean up

			rrad = jitter(rrad)
		}

		// Airwork maneuvers through the whole of its waypoint's range.
		if randomizeAltitudeRange && wp.AirworkMinutes() == 0 {
			if ar := wp.AltitudeRestriction(); ar != nil {
				low, high := ar.Range[0], ar.Range[1]
				// We should clamp low to be a few hundred feet AGL, but
				// hopefully we'll generally be given a full range.
				if high == MaxAltitude {
					high = low + 3000
				}
				// Cap at VFR max (17,500') since randomizeAltitudeRange is only true for VFR.
				// This prevents VFR aircraft from being assigned altitudes in Class A airspace.
				const maxVFRAltitude = 17500
				high = min(high, maxVFRAltitude)
				low = min(low, maxVFRAltitude)
				alt := math.Lerp(ralt, low, high)

				// Update the altitude restriction to just be the single altitude.
				wp.SetAltitudeRestriction(MakeAtAltitudeRestriction(alt))

				ralt = jitter(ralt)
			}
		}
	}
}
