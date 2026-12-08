// sim/eram.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// This file is the glue between the sim and the enroute package's pseudo-ERAM
// coordination: it extracts what the engine needs from sim types and writes
// the derived entry/exit fix back to the NAS flight plan. It also holds the
// flight plan amendments that controllers make from the ERAM scope.

// coordAttrsFor derives the coordination match attributes for a flight. The
// engine tokens come from the aircraft-performance database's engine type
// (J=jet, T=turboprop, anything else=prop); nav is "conventional" for
// non-RNAV flights.
func coordAttrsFor(nasFp *FlightPlan, ac *Aircraft, destAirport av.ICAOAirportCode) enroute.Attrs {
	nav := "conventional"
	if nasFp.RNAV {
		nav = "rnav"
	}
	return enroute.Attrs{
		Engine:        engineClass(nasFp.AircraftType),
		Nav:           nav,
		ACType:        nasFp.AircraftType,
		DestAirport:   string(destAirport),
		AssignedLevel: assignedLevelForCoord(nasFp, ac),
	}
}

// assignedLevelForCoord returns the altitude (hundreds of feet) ARTS
// coordination compares against a fix's altitude range for the default
// "Assigned" altitude_kind: the flight's operational level. For departures
// climbing to their filed altitude, that's fixPairLevel's requested-altitude
// case. For arrivals/overflights it's FlightPlan.AssignedAltitude when
// already known (set for ERAM-facility spawns), else the altitude implied by
// the aircraft's route/waypoint restrictions — the actual nav/route assigned
// altitude, still meaningful for a TRACON-facility spawn even though STARS
// hasn't set AssignedAltitude there — else fixPairLevel's cruise fallback.
func assignedLevelForCoord(nasFp *FlightPlan, ac *Aircraft) int {
	if nasFp.TypeOfFlight == av.FlightTypeDeparture {
		return fixPairLevel(nasFp)
	}
	if nasFp.AssignedAltitude != 0 {
		return nasFp.AssignedAltitude / 100
	}
	if alt, ok := findLowestWaypointAltitude(ac.Nav.Waypoints, ac.Nav.FlightState.Altitude); ok {
		return alt / 100
	}
	return fixPairLevel(nasFp)
}

// makeTrajectory builds the trajectory model for a spawning aircraft, with
// its vertical envelope capped by any matching adapted restrictions.
func (s *Sim) makeTrajectory(ac *Aircraft, nasFp *FlightPlan) *enroute.Trajectory {
	cruiseAlt := float32(ac.CruiseAltitude)
	fieldElev := cruiseAlt // overflight: level at the filed altitude
	switch nasFp.TypeOfFlight {
	case av.FlightTypeDeparture:
		fieldElev = ac.Nav.FlightState.DepartureAirportElevation
	case av.FlightTypeArrival:
		fieldElev = ac.Nav.FlightState.ArrivalAirportElevation
	}
	traj := enroute.MakeTrajectory(ac.Nav.Waypoints, nasFp.TypeOfFlight, nasFp.AircraftType,
		cruiseAlt, fieldElev)
	if ec := s.State.ERAMCoordination; ec != nil && len(ec.Restrictions) > 0 {
		arrivalAirport := ac.ArrivalAirport
		traj.ApplyRestrictions(ec.Restrictions, nasFp.Route, arrivalAirport,
			coordAttrsFor(nasFp, ac, arrivalAirport))
	}
	return traj
}

// deriveERAMFixPair runs the pseudo-ERAM coordination for a spawning flight and
// writes the derived entry/exit onto the NAS flight plan. It is a no-op unless
// the sim has a resolved ERAM coordination entry (loaded from the ARTCC host).
//
// The coordination fix is the boundary-crossing fix, so it lands on the
// boundary side of the pair (the other side is the local airport, already
// filled at spawn):
// - arrival: coordination fix -> EntryFix (ExitFix stays the arrival airport)
// - departure: coordination fix -> ExitFix (EntryFix stays the departure airport)
// - overflight: coordination fix -> EntryFix (ExitFix left for the assignment "*")
func (s *Sim) deriveERAMFixPair(nasFp *FlightPlan, ac *Aircraft) enroute.Result {
	ec := s.State.ERAMCoordination
	if ec == nil || ec.Coord == nil {
		return enroute.Result{}
	}
	destAirport := ac.ArrivalAirport
	// Fully-contained (internal) flight: a departure whose destination is a
	// local facility airport never leaves the ARTS airspace, so its
	// coordination (exit) fix is the destination airport itself, not a
	// boundary-crossing route/zone partition. Skip route/zone selection
	// entirely; there is no interfacility handoff.
	if nasFp.TypeOfFlight == av.FlightTypeDeparture && s.State.Airports[destAirport] != nil {
		exit := db.AirportDisplayId(destAirport) // KCPP -> CPP, matching how EntryFix strips it
		nasFp.ExitFix = exit
		nasFp.CoordinationFix = exit
		// The exit fix is a local-arrival airport; the caller reclassifies the
		// flight plan to an arrival after ownership is assigned. TypeOfFlight
		// stays Departure here so the departure fix-pair owner is used.
		nasFp.LocalArrival = true
		return enroute.Result{Fix: exit, OK: true}
	}
	traj := s.makeTrajectory(ac, nasFp)
	attrs := coordAttrsFor(nasFp, ac, destAirport)
	res := enroute.DeriveCoordinationFix(ec.Coord, traj, attrs, nasFp.TypeOfFlight, nasFp.Route)
	if !res.OK {
		return res
	}
	// Coordination rules name a fix in full, while a flight plan carries
	// 3-character fix ids; store the id so the fix pairs, adapted fix criteria,
	// and airspace awareness rules that match against it can.
	res.Fix = s.State.FacilityAdaptation.FixPairFixID(res.Fix)
	switch nasFp.TypeOfFlight {
	case av.FlightTypeArrival, av.FlightTypeOverflight:
		nasFp.EntryFix = res.Fix
	case av.FlightTypeDeparture:
		nasFp.ExitFix = res.Fix
	}
	nasFp.CoordinationFix = res.Fix
	return res
}

// engineClass returns the adaptation engine vocabulary for an aircraft type.
func engineClass(acType string) string {
	switch db.DB.AircraftPerformance[acType].Engine.AircraftType {
	case "J":
		return "jet"
	case "T":
		return "turboprop"
	default:
		return "prop"
	}
}

// TODO: Migrate to ERAM computer.
func (s *Sim) SendRouteCoordinates(tcw TCW, acid ACID, minutes int) (err error) {
	defer func() {
		if err == nil {
			s.publish()
		}
	}()

	ac := s.Aircraft[av.ADSBCallsign(acid)]
	if ac == nil {
		return av.ErrNoAircraftForCallsign
	}

	// ERAM times the line by filed TAS + winds aloft, faded in from radar ground speed
	groundSpeed := s.routeLineGroundSpeed(ac)

	// The line runs through every point of the route, including latitude
	// and longitude points and FRDs, which are not in the database.
	// It starts at RouteLineStart, where ERAM has the aircraft on its route.
	lineStart, waypointPairs := ac.routeLinePoints()

	if minutes == -1 {
		s.eventStream.Post(Event{
			Type:         FixCoordinatesEvent,
			ACID:         acid,
			WaypointInfo: append([]math.Point2LL{lineStart}, waypointPairs...),
			ToController: s.State.PrimaryPositionForTCW(tcw),
		})
		return nil
	}

	// Calculate the total flight time required to be shown, in hours
	requiredHours := float32(minutes) / 60

	// Build the path from the route line's start
	currentPos := lineStart
	var elapsedHours float32
	futureWaypoints := []math.Point2LL{lineStart}
	var truncated bool

	for _, wp := range waypointPairs {
		currentPos, elapsedHours = flyRouteLeg(currentPos, wp, groundSpeed, elapsedHours, requiredHours)

		if elapsedHours >= requiredHours {
			// The endpoint is somewhere along this leg
			truncated = true
			futureWaypoints = append(futureWaypoints, currentPos)
			break
		}

		futureWaypoints = append(futureWaypoints, wp)
	}

	s.eventStream.Post(Event{
		Type:           FixCoordinatesEvent,
		ACID:           acid,
		WaypointInfo:   futureWaypoints,
		RouteTruncated: truncated,
		ToController:   s.State.PrimaryPositionForTCW(tcw),
	})
	return nil
}

// routeLineFadeHours is how long a QU line fades from radar ground speed to filed.
const routeLineFadeHours = 3. / 60

// routeLineGroundSpeed is radar ground speed, which the velocity vector uses,
// fading to filedGroundSpeed over routeLineFadeHours.
// ERAM can't trust a free track's ground speed, so it gets filedGroundSpeed throughout.
func (s *Sim) routeLineGroundSpeed(ac *Aircraft) func(pos math.Point2LL, course math.TrueHeading, elapsedHours float32) float32 {
	radarGS := max(ac.Nav.FlightState.GS, 1)
	filedGS := s.filedGroundSpeed(ac)
	if ac.RouteLine.Free {
		return func(pos math.Point2LL, course math.TrueHeading, _ float32) float32 { return filedGS(pos, course) }
	}
	return func(pos math.Point2LL, course math.TrueHeading, elapsedHours float32) float32 {
		// 0 is all radar ground speed, 1 is all filed
		fade := math.Clamp(elapsedHours/routeLineFadeHours, 0, 1)
		return math.Lerp(fade, radarGS, filedGS(pos, course))
	}
}

// filedGroundSpeed is filed TAS + winds aloft at the assigned, else filed, else
// current altitude. Without a filed TAS it's the radar ground speed.
func (s *Sim) filedGroundSpeed(ac *Aircraft) func(pos math.Point2LL, course math.TrueHeading) float32 {
	fp := s.aircraftFlightPlan(ac)
	if fp == nil || fp.CruiseSpeed <= 0 {
		radarGS := max(ac.Nav.FlightState.GS, 1)
		return func(math.Point2LL, math.TrueHeading) float32 { return radarGS }
	}

	windAltitude := ac.Nav.FlightState.Altitude
	if fp.AssignedAltitude > 0 {
		windAltitude = float32(fp.AssignedAltitude)
	} else if fp.RequestedAltitude > 0 {
		windAltitude = float32(fp.RequestedAltitude)
	}

	// The filed TAS through each point's winds at this snapshot in time
	tas := float32(fp.CruiseSpeed)
	simTime := s.State.SimTime.Time()
	return func(pos math.Point2LL, course math.TrueHeading) float32 {
		return s.wxModel.Lookup(pos, windAltitude, simTime).GroundSpeed(tas, course)
	}
}

// flyRouteLeg flies toward legEnd until it arrives or requiredHours runs out, and
// returns where and when. Speed is resampled every 5nm, or 10 seconds in the fade.
func flyRouteLeg(pos, legEnd math.Point2LL,
	groundSpeed func(pos math.Point2LL, course math.TrueHeading, elapsedHours float32) float32,
	elapsedHours, requiredHours float32) (math.Point2LL, float32) {
	const maxStepNM = 5
	for elapsedHours < requiredHours {
		remainingNM := math.NMDistance2LL(pos, legEnd)
		if remainingNM < 0.01 {
			return legEnd, elapsedHours
		}
		course := math.Heading2LL(pos, legEnd)
		stepNM := min(remainingNM, maxStepNM)
		if elapsedHours < routeLineFadeHours {
			// Ten seconds of flight; an hour has 360 of them
			stepNM = min(remainingNM, groundSpeed(pos, course, elapsedHours)/360)
		}

		// Speed at the step's midpoint, at about when the aircraft gets there
		midpoint := math.Offset2LL(pos, course, stepNM/2)
		midpointHours := elapsedHours + stepNM/2/groundSpeed(midpoint, course, elapsedHours)
		speed := groundSpeed(midpoint, course, midpointHours)
		stepHours := stepNM / speed
		if elapsedHours+stepHours > requiredHours {
			// The time runs out during this step
			return math.Offset2LL(pos, course, speed*(requiredHours-elapsedHours)), requiredHours
		}

		elapsedHours += stepHours
		// The last step returns legEnd to prevent overshoot
		if stepNM >= remainingNM {
			return legEnd, elapsedHours
		}
		pos = math.Offset2LL(pos, course, stepNM)
	}
	return pos, elapsedHours
}

// FlightPlanDirect amends the route of the flight with the given ACID as
// ERAM's QU <fixes> <FLID> does: the route's fixes before the last of fixes,
// which must be on the route, are removed, and the others, which may be any
// location Locate accepts, such as an FRD, are inserted ahead of it. The flight plan's
// route then starts with an FRD for the aircraft's present position. Only a
// controller with control of the track may amend it. If issueDirect is set and
// the controller is talking to the aircraft, the pilot is also cleared direct
// to the first fix; the returned callsign and spoken text are those of the
// pilot's readback.
// TODO: Migrate to ERAM computer.
func (s *Sim) FlightPlanDirect(tcw TCW, acid ACID, fixes []string, issueDirect bool) (av.ADSBCallsign, string, error) {
	fp, ac, _ := s.getFlightPlanForACID(acid)
	if fp == nil {
		return "", "", ErrNoMatchingFlightPlan
	}
	if !s.TCWCanModifyFlightPlan(tcw, fp) {
		return "", "", av.ErrOtherControllerHasTrack
	}
	if ac == nil {
		return "", "", ErrTrackIsNotActive
	}
	if len(fixes) == 0 {
		return "", "", av.ErrNoMatchingFix
	}

	prefix := make([]av.Waypoint, len(fixes)-1)
	for i := range len(fixes) - 1 {
		loc, ok := s.State.Locate(fixes[i])
		if !ok {
			return "", "", av.ErrNoMatchingFix
		}
		prefix[i] = av.Waypoint{
			Fix:      fixes[i],
			Location: loc,
		}
	}
	// The FRD is taken from the first fix of the route being replaced: the
	// one the pilot has been cleared on, even if they haven't reacted yet.
	var frd string
	old := ac.Nav.AssignedWaypoints()
	if i := slices.IndexFunc(old, isNamedFix); i != -1 {
		frd, _ = db.FormatFRD(old[i].Fix, old[i].Location, ac.Position())
	}
	// The amendment splices in at the last fix in fixes, which must be on
	// the route.
	if !ac.Nav.AmendRoute(prefix, fixes[len(fixes)-1]) {
		return "", "", av.ErrNoMatchingFix
	}
	// ERAM restarts the amended route, and its route line, at the present position
	ac.RouteLine = RouteLineStart{}
	route := av.WaypointArray(util.FilterSlice(ac.Nav.AssignedWaypoints(), func(wp av.Waypoint) bool {
		return !strings.HasPrefix(wp.Fix, "_")
	}))
	// Flight plan routes leave off the destination airport, which readouts
	// add, but the waypoints end there.
	if n := len(route); n > 0 && route[n-1].Fix == string(fp.ArrivalAirport) {
		route = route[:n-1]
	}
	// "/." marks a route that begins at the present position.
	fp.Route = "/. " + strings.TrimSpace(frd+" "+route.RouteString())

	// DirectFix fails if the controller isn't talking to the aircraft; the
	// amendment stands regardless.
	var readback string
	if issueDirect {
		if intent, err := s.DirectFix(tcw, ac.ADSBCallsign, fixes[0], av.TurnClosest,
			0 /* delay reduction */); err == nil {
			readback = s.renderAndPostReadback(ac.ADSBCallsign, tcw, []speech.CommandIntent{intent})
		}
	}

	// The scope draws the amended route like a QU line. The event gets its own copy
	// of the points, since it's encoded after the sim lock is released.
	lineStart, linePoints := ac.routeLinePoints()
	s.eventStream.Post(Event{
		Type:         FlightPlanDirectEvent,
		ACID:         acid,
		WaypointInfo: append([]math.Point2LL{lineStart}, linePoints...),
	})

	s.publish()
	return ac.ADSBCallsign, readback, nil
}

// isNamedFix reports whether wp is at a published fix, navaid, or airport, as
// opposed to a waypoint vice synthesized or one given as coordinates or an FRD.
func isNamedFix(wp av.Waypoint) bool {
	return !strings.HasPrefix(wp.Fix, "_") && len(wp.Fix) <= 5
}
