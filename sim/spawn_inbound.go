// sim/spawn_inbound.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"cmp"
	"fmt"
	gomath "math"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// createScheduledArrival creates the arrival a schedule entry describes, for
// both scenario and published entries. Vice resolves the STAR, initial
// controller, altitude, and spawn geometry from the scenario; the flow and
// arrival index were resolved when the entry was generated. All resource
// allocation--squawk, flight plan, list index--happens here; the flight
// counts as launched from its flow once launchInbound enters it in the sim.
func (s *Sim) createScheduledArrival(e ScheduledArrival) (*Aircraft, error) {
	inboundFlow, ok := s.State.InboundFlows[e.Group]
	if !ok {
		return nil, fmt.Errorf("unknown inbound flow %s", e.Group)
	}
	if e.Index < 0 || e.Index >= len(inboundFlow.Arrivals) {
		return nil, fmt.Errorf("%s: no arrival route in %s", e.Callsign, e.Group)
	}
	arr := &inboundFlow.Arrivals[e.Index]

	// The flight plan keeps the real origin even when another airport's route
	// is being flown.
	ac, err := s.newScheduledAircraft(&e.ScheduledFlight, "arrival")
	if err != nil {
		return nil, err
	}

	if err := ac.InitializeArrival(s.State.Airports[e.ArrivalAirport], arr,
		s.State.ActiveArrivalRunways(e.ArrivalAirport), e.Cruise, s.PilotDelays,
		s.State.NmPerLongitude, s.State.MagneticVariation,
		s.wxModel, s.State.SimTime, s.Rand, s.lg); err != nil {
		return nil, err
	}
	var filedRoute string
	if e.Source != TrafficSourceScenario {
		// The flight files the route the pair is really flown on; within the
		// facility it still flies the scenario's arrival geometry.
		filedRoute = e.FiledRoute
		s.log("%s: arrival %s->%s via %s %s (%s)", ac.ADSBCallsign, e.DepartureAirport, e.ArrivalAirport,
			e.Group, util.Select(arr.STAR == "", arr.FlightStripDisplayRoute, arr.STAR), e.How)
	}

	if err := s.finalizeArrival(ac, arr, filedRoute, e.Group); err != nil {
		return nil, err
	}
	ac.ArrivalFlow, ac.ArrivalIndex = e.Group, e.Index
	s.joinHoldingStack(ac)
	return ac, nil
}

// finalizeArrival builds the arrival's NAS flight plan with controller
// assignments and registers it with STARS. filedRoute, if set, is the route
// the flight files in place of the one the arrival displays.
func (s *Sim) finalizeArrival(ac *Aircraft, arr *av.Arrival, filedRoute string, group string) error {
	nasFp := s.initFlightPlan(ac, av.FlightTypeArrival)
	switch {
	case filedRoute != "":
		nasFp.Route = rerouteSTAR(filedRoute, ac.ArrivalAirport, arr)
	case arr.FlightStripDisplayRoute != "":
		nasFp.Route = arr.FlightStripDisplayRoute
	case arr.STAR != "":
		nasFp.Route = "/. " + arr.STAR
	}
	nasFp.EntryFix = ""
	nasFp.ExitFix = db.AirportDisplayId(ac.ArrivalAirport)
	unidentified := arr.InitialController == av.NoInitialController
	if !unidentified && arr.InitialController != "" {
		nasFp.TrackingController = arr.InitialController
		nasFp.OwningTCW = s.tcwForPosition(arr.InitialController)
		ac.ControllerFrequency = arr.InitialController
	}
	nasFp.InboundHandoffController = s.InboundAssignments[group]
	nasFp.Scratchpad = arr.Scratchpad
	nasFp.SecondaryScratchpad = arr.SecondaryScratchpad
	nasFp.RNAV = s.State.FacilityAdaptation.Datablocks.DisplayRNAVSymbol && arr.IsRNAV

	if db.DB.IsARTCC(s.State.Facility) {
		assigned, _ := ac.Nav.AssignedAltitude()
		nasFp.setInboundERAMAltitudes(arr.Route(ac.ArrivalAirport), assigned, arr.ClearedAltitude,
			ac.Nav.FlightState.Altitude)
		nasFp.applyERAMEntries(arr.ERAM)
	}

	// Pseudo-ERAM coordination derives the entry fix; the STARS fix-pair
	// pipeline then reassigns the pair and assigns the owning position,
	// overriding the inbound-flow default above.
	s.deriveERAMFixPair(&nasFp, ac)
	s.applyFixPairAssignment(&nasFp, "")
	if !unidentified && arr.InitialController == "" && nasFp.InboundHandoffController != "" {
		nasFp.TrackingController = nasFp.InboundHandoffController
		nasFp.OwningTCW = s.tcwForPosition(nasFp.TrackingController)
		ac.ControllerFrequency = nasFp.TrackingController
	}
	nasFp.applyAutoScratchpad(s.State.FacilityAdaptation.AutoScratchpadAssignment, s.State.ConfigurationId)

	ac.maybeSetGoAround(s.State.LaunchConfig.GoAroundRate, s.Rand)
	s.requestApproachAtSpawn(ac)

	// Decide at creation whether this pilot will spontaneously report field in sight, how close
	// to landing they have to be to do so, and whether they will also request the visual approach.
	// One draw decides both kinds of volunteering, so every pilot who volunteers when expecting an
	// instrument approach also does when expecting a visual one.
	r := s.Rand.Float32()
	ac.Sightings.Volunteers = r < visualFieldProb
	ac.Sightings.VolunteersExpectingVisual = r < expectedVisualFieldProb
	if ac.Sightings.VolunteersExpectingVisual {
		ac.Sightings.WillRequestVisualApproach = s.Rand.Float32() < visualRequestProb
		ac.Sightings.FieldReportDistance = s.Rand.Float32Range(minFieldReportDistance, maxFieldReportDistance)
	}

	if err := s.ERAMComputer.AssignSquawk(ac, &nasFp, s.Rand); err != nil {
		return err
	}
	if unidentified {
		// The flight plan keeps its code for the controller to assign.
		ac.Squawk = av.NoAssignedCodeSquawk
	}
	// An arrival that enters already owned by a human gets its strip now;
	// others get theirs when a virtual controller hands them off.
	s.giveFlightStrip(&nasFp, nasFp.TrackingController)

	return s.associateAtSpawn(ac, nasFp)
}

// rerouteSTAR amends a filed route whose STAR differs from the arrival's STAR
// to end with the arrival's STAR instead, as ATC does when it reroutes a
// flight (including star_feeds that merge another STAR onto this one). ERAM
// coordination and fix pairs then see the STAR that the flight flies.
func rerouteSTAR(route string, airport av.ICAOAirportCode, arr *av.Arrival) string {
	if star, _ := av.RouteSTAR(db.Lookups{}, route, airport); star == "" || arr.STAR == "" || star == arr.STAR {
		return route
	}
	filed, _ := av.RouteFiledSTAR(db.Lookups{}, route, airport)
	fields := strings.Fields(route)
	fields[slices.Index(fields, filed)] = arr.STAR
	return strings.Join(fields, " ")
}

// Published arrivals come when their data says, so each inbound flow spaces
// them into a single stream the way a center delivers one. Like a string of
// aircraft joined by springs, each gap opens up to arrivalTrailNM miles in
// trail, closing up toward minArrivalTrailNM only as far as the arrivals due
// over the next arrivalLookahead need to launch within maxArrivalHold of
// their data times. minArrivalTrailNM is a hard floor: when the data has more
// arrivals than fit at that spacing, they launch more than maxArrivalHold
// late. Nothing outside the flow has a say in when its arrivals launch.
// Scenario arrivals are spaced by their flow's rate instead.
const (
	minArrivalTrailNM = 6
	arrivalTrailNM    = 10
	maxArrivalHold    = 3 * time.Minute
	arrivalLookahead  = 30 * time.Minute
)

// ArrivalLaunch is the last arrival launched from an inbound flow. Its true
// airspeed at the spawn point says how long it takes to open up the trail
// behind it.
type ArrivalLaunch struct {
	Time Time
	TAS  float32
}

func (l ArrivalLaunch) timeToFly(nm float32) time.Duration {
	return time.Duration(nm / l.TAS * float32(time.Hour))
}

// arrivalFlowSpaced reports whether the inbound flow may launch its next
// arrival. The flow's queued arrivals follow its last launch at an even
// spacing: the widest, up to arrivalTrailNM, that launches the kth of them no
// later than maxArrivalHold past its data time. minArrivalTrailNM is a hard
// floor: when even that can't keep them within maxArrivalHold, they go at
// minArrivalTrailNM and launch later.
func (s *Sim) arrivalFlowSpaced(group string) bool {
	last, ok := s.ArrivalLaunches[group]
	if !ok {
		return true
	}
	elapsed := s.State.SimTime.Sub(last.Time)
	minTrail := last.timeToFly(minArrivalTrailNM)
	if elapsed < minTrail {
		return false
	}
	lc := &s.State.LaunchConfig
	trail := last.timeToFly(arrivalTrailNM)
	horizon := s.State.SimTime.Add(arrivalLookahead)
	k := 0
	for _, e := range s.Schedule.Arrivals {
		if e.SpawnTime.After(horizon) {
			break
		}
		if e.Group == group && e.DropReason == "" && lc.landsArrivals(group, e.ArrivalAirport) {
			k++
			trail = min(trail, e.SpawnTime.Add(maxArrivalHold).Sub(last.Time)/time.Duration(k))
		}
	}
	return elapsed >= trail
}

// ReadyInbound is an arrival or overflight that has been created, resources
// and all, and waits at its spawn point to enter the sim until it is
// separated from its flow's last launch. The flow creates nothing else from
// its schedule in the meantime.
type ReadyInbound struct {
	Aircraft *Aircraft
	Since    Time // when it was created
}

// readyInbound has ac wait at its spawn point as its inbound flow's next
// launch.
func (s *Sim) readyInbound(group string, ac *Aircraft) {
	if s.ReadyInbounds == nil {
		s.ReadyInbounds = make(map[string]ReadyInbound)
	}
	s.ReadyInbounds[group] = ReadyInbound{Aircraft: ac, Since: s.State.SimTime}
}

// discardReadyInbounds deletes the waiting aircraft that discard picks out,
// freeing the flight plan, squawk, and strip each one holds.
func (s *Sim) discardReadyInbounds(reason DeleteReason, discard func(group string, ac *Aircraft) bool) {
	// In order, since deleting returns list indices and strip CIDs to the
	// lists they are handed out from.
	for _, group := range util.SortedMapKeys(s.ReadyInbounds) {
		if ac := s.ReadyInbounds[group].Aircraft; discard(group, ac) {
			delete(s.ReadyInbounds, group)
			s.deleteAircraft(ac, reason)
		}
	}
}

// launchReadyInbounds launches each inbound flow's ready aircraft once it is
// separated from the flow's last launch. However long one waits pushes the
// flow's later scenario arrivals and overflights back by as much, so that
// the spacing their rates give them counts from when it launched. Published
// arrivals need no push: their miles in trail already count from the last
// arrival's launch.
func (s *Sim) launchReadyInbounds() {
	for _, group := range util.SortedMapKeys(s.ReadyInbounds) {
		r := s.ReadyInbounds[group]
		if !s.inboundSeparated(group, r.Aircraft) {
			continue
		}
		delete(s.ReadyInbounds, group)
		s.launchInbound(group, r.Aircraft)
		if d := s.State.SimTime.Sub(r.Since); d > 0 {
			s.delayInboundFlow(group, d)
		}
	}
}

// inboundSeparated reports whether ac, waiting at its spawn point, is far
// enough behind its flow's last launch: the wake turbulence separation their
// categories need, but no less than minimum radar separation.
func (s *Sim) inboundSeparated(group string, ac *Aircraft) bool {
	lead, ok := s.Aircraft[s.InboundLaunches[group]]
	if !ok {
		return true // the flow has launched nothing, or it has left the sim
	}
	// 7110.65 5-5-4: 5 miles en route and 3 in a terminal facility.
	radar := util.Select(db.DB.IsARTCC(s.State.Facility), float32(5), float32(3))
	sep := max(av.CWTDirectlyBehindSeparation(lead.CWT(), ac.CWT()), radar)
	return math.NMDistance2LL(lead.Position(), ac.Position()) >= sep
}

// launchInbound enters ac in the sim as its inbound flow's last launch.
func (s *Sim) launchInbound(group string, ac *Aircraft) {
	s.addAircraft(*ac)
	if s.InboundLaunches == nil {
		s.InboundLaunches = make(map[string]av.ADSBCallsign)
	}
	s.InboundLaunches[group] = ac.ADSBCallsign
	if ac.ArrivalFlow != "" {
		if s.ArrivalLaunches == nil {
			s.ArrivalLaunches = make(map[string]ArrivalLaunch)
		}
		s.ArrivalLaunches[group] = ArrivalLaunch{Time: s.State.SimTime, TAS: ac.TAS(s.temperatureAt(ac))}
	}
}

// delayInboundFlow pushes the inbound flow's queued scenario arrivals and
// overflights later by d.
func (s *Sim) delayInboundFlow(group string, d time.Duration) {
	horizon := s.Schedule.ScenarioGeneratedUntil
	s.Schedule.Arrivals = delayScheduled(s.Schedule.Arrivals,
		func(e *ScheduledArrival) *ScheduledFlight { return &e.ScheduledFlight },
		func(e *ScheduledArrival) bool { return e.Group == group }, d, horizon)
	s.Schedule.sortArrivals()
	s.Schedule.Overflights = delayScheduled(s.Schedule.Overflights,
		func(e *ScheduledOverflight) *ScheduledFlight { return &e.ScheduledFlight },
		func(e *ScheduledOverflight) bool { return e.Group == group }, d, horizon)
	s.Schedule.sortOverflights()
}

// createScheduledOverflight creates the overflight a schedule entry describes;
// the overflight route was sampled when the entry was generated.
func (s *Sim) createScheduledOverflight(e ScheduledOverflight) (*Aircraft, error) {
	flow, ok := s.State.InboundFlows[e.Group]
	if !ok {
		return nil, fmt.Errorf("unknown inbound flow %s", e.Group)
	}
	if e.Index < 0 || e.Index >= len(flow.Overflights) {
		return nil, fmt.Errorf("%s: no overflight route in %s", e.Callsign, e.Group)
	}
	of := &flow.Overflights[e.Index]

	ac, err := s.newScheduledAircraft(&e.ScheduledFlight, "overflight")
	if err != nil {
		return nil, err
	}

	if err := ac.InitializeOverflight(of, s.PilotDelays, s.State.NmPerLongitude, s.State.MagneticVariation,
		s.wxModel, s.State.SimTime, s.Rand, s.lg); err != nil {
		return nil, err
	}

	return ac, s.finalizeOverflight(ac, of, e.Group)
}

// finalizeOverflight builds the overflight's NAS flight plan with
// controller assignments and registers it with STARS.
func (s *Sim) finalizeOverflight(ac *Aircraft, of *av.Overflight, group string) error {
	nasFp := s.initFlightPlan(ac, av.FlightTypeOverflight)
	nasFp.Route = util.Select(of.FlightStripDisplayRoute != "", of.FlightStripDisplayRoute, of.Waypoints.RouteString())
	nasFp.EntryFix = "" // TODO
	nasFp.ExitFix = ""  // TODO
	if of.InitialController != "" {
		nasFp.TrackingController = of.InitialController
		nasFp.OwningTCW = s.tcwForPosition(of.InitialController)
		ac.ControllerFrequency = of.InitialController
	}
	nasFp.InboundHandoffController = s.InboundAssignments[group]
	nasFp.Scratchpad = of.Scratchpad
	nasFp.SecondaryScratchpad = of.SecondaryScratchpad
	nasFp.RNAV = s.State.FacilityAdaptation.Datablocks.DisplayRNAVSymbol && of.IsRNAV
	nasFp.TypeOfFlight = of.TypeOfFlight
	if db.DB.IsARTCC(s.State.Facility) {
		assigned, _ := ac.Nav.AssignedAltitude()
		nasFp.setInboundERAMAltitudes(of.Waypoints, assigned, 0, ac.Nav.FlightState.Altitude)
		nasFp.applyERAMEntries(of.ERAM)
	}

	// Pseudo-ERAM coordination then the STARS fix-pair pipeline; overrides the
	// inbound-flow default above when adapted.
	s.deriveERAMFixPair(&nasFp, ac)
	s.applyFixPairAssignment(&nasFp, "")
	if of.InitialController == "" && nasFp.InboundHandoffController != "" {
		nasFp.TrackingController = nasFp.InboundHandoffController
		nasFp.OwningTCW = s.tcwForPosition(nasFp.TrackingController)
		ac.ControllerFrequency = nasFp.TrackingController
	}
	nasFp.applyAutoScratchpad(s.State.FacilityAdaptation.AutoScratchpadAssignment, s.State.ConfigurationId)

	if err := s.ERAMComputer.AssignSquawk(ac, &nasFp, s.Rand); err != nil {
		return err
	}

	// An overflight that enters already owned by a human gets its strip now;
	// others get theirs when a virtual controller hands them off.
	s.giveFlightStrip(&nasFp, nasFp.TrackingController)

	return s.associateAtSpawn(ac, nasFp)
}

// setInboundERAMAltitudes enters the hard altitude an inbound flight arrives
// with at an ERAM facility: the altitude the previous controller cleared it
// to. Conflict alert treats a level flight as free to go anywhere between its
// altitude and this one, so it has to match the clearance. In order of
// precedence, that is the assigned altitude, the "except maintain" altitude
// of a descend via, or the bottom of the route's restrictions; a flight with
// none of these holds its spawn altitude.
func (fp *FlightPlan) setInboundERAMAltitudes(wps av.WaypointArray, assigned, cleared, spawnAlt float32) {
	lowest, ok := findLowestWaypointAltitude(wps, spawnAlt)
	if ok {
		fp.PerceivedAssigned = lowest
	}
	switch {
	case assigned > 0:
		fp.AssignedAltitude = int(assigned)
	case cleared > 0:
		fp.AssignedAltitude = int(cleared)
	case ok:
		fp.AssignedAltitude = lowest
	default:
		fp.AssignedAltitude = int(spawnAlt)
	}
}

// findLowestWaypointAltitude finds the lowest altitude restriction target from
// the waypoints: the bottom of the procedure they make up, which is the
// altitude an ERAM data block shows for a flight descending it. Returns the
// altitude and true if found, or 0 and false if no restrictions exist.
func findLowestWaypointAltitude(wps av.WaypointArray, initialAlt float32) (int, bool) {
	lowestAlt := gomath.MaxInt
	for _, wp := range wps {
		if wp.AltitudeRestriction() == nil {
			continue
		}
		if target := int(wp.AltitudeRestriction().TargetAltitude(initialAlt)); target < lowestAlt {
			lowestAlt = target
		}
	}
	if lowestAlt == gomath.MaxInt {
		return 0, false
	}
	return lowestAlt, true
}

// associateAtSpawn registers nasFp with the STARS computer and, if the
// tracking controller is virtual, immediately associates it with ac so it
// never appears in UnassociatedFlightPlans / the STARS FLIGHT PLAN list.
// External-facility-owned flight plans stay unassociated until the handoff
// into the facility completes.
func (s *Sim) associateAtSpawn(ac *Aircraft, nasFp FlightPlan) error {
	created, err := s.STARSComputer.CreateFlightPlan(nasFp)
	if err != nil {
		return err
	}
	if !s.isVirtualController(created.TrackingController) {
		return nil
	}
	fp := s.STARSComputer.takeFlightPlanByACID(created.ACID)
	if fp == nil {
		return nil
	}
	if s.State.IsLocalController(fp.TrackingController) {
		fp.LastLocalController = fp.TrackingController
	}
	ac.AssociateFlightPlan(fp)
	s.eventStream.Post(Event{
		Type: FlightPlanAssociatedEvent,
		ACID: fp.ACID,
	})
	return nil
}

///////////////////////////////////////////////////////////////////////////
// Holding

// maxHeldArrivals is how many arrivals a holding stack takes; arrivals that
// would join a full one wait to spawn.
const maxHeldArrivals = 5

// holdingAreaNM is how far from its fix a hold takes an aircraft: a 1.5
// minute leg at 265 knots and the turn at its end.
const holdingAreaNM = 9

// HoldingStack is a virtual controller's stack of arrivals holding at a
// fix, 1,000' apart. Each arrival joins at the top, and those already
// there step down to make room for it; when the holding ends, they leave
// from the bottom up.
type HoldingStack struct {
	Hold     av.Hold
	Location math.Point2LL
	// Top is the altitude the newest arrival holds at: no higher than any
	// of the arrivals would hold at on its own, so none climbs to join.
	Top float32
	// Floor is the lowest altitude the hold may be flown at: its charted
	// minimum and 1,000' above the terrain.
	Floor float32
	// Aircraft are the arrivals in the stack in the order they joined, so
	// the first is at the bottom.
	Aircraft []HeldArrival
	// Left is the last arrival to leave; the next one is cleared out of
	// the hold once it is clear of the fix.
	Left av.ADSBCallsign
}

// HeldArrival is an arrival in a holding stack.
type HeldArrival struct {
	Callsign av.ADSBCallsign
	Altitude float32
	// JoinAssigned is the altitude the arrival was assigned when it joined
	// the stack, or 0 if it had none.
	JoinAssigned float32
	Released     bool // it has been cleared out of the hold
	// HandoffTo is the controller center hands the arrival off to on its
	// way out of the hold, if it held back a handoff for the hold.
	HandoffTo TCP
}

// holdingNoticeNM is how far from its holding fix an arrival must be for
// center to have time to tell it to hold there.
const holdingNoticeNM = 1

// hasRoom reports whether the stack can take another arrival with its top
// at top.
func (hs *HoldingStack) hasRoom(top float32) bool {
	n := len(hs.Aircraft)
	return n < maxHeldArrivals && top-1000*float32(n) >= hs.Floor
}

// findArrivalHoldFixes finds the fix where center can hold each of the
// flows' arrivals. Center holds an arrival only if its holding fix is on all
// of its routes. positions and consolidation are the scenario's control
// positions and default consolidation, which say who is a virtual controller;
// fa, ec, activePlan, and activeRunways resolve the initial controller when
// an arrival omits initial_controller and relies on fix pairs.
func findArrivalHoldFixes(flows map[string]*av.InboundFlow, positions map[TCP]*av.Controller,
	consolidation PositionConsolidation, fa *FacilityAdaptation, ec *enroute.Coordination,
	activePlan string, activeRunways []string) map[string]map[int]string {
	fixes := make(map[string]map[int]string)
	for name, flow := range flows {
		for i := range flow.Arrivals {
			arr := &flow.Arrivals[i]
			virtual := arrivalStartsVirtual(arr, positions, consolidation, fa, ec, activePlan, activeRunways)
			if !slices.ContainsFunc(arr.AllRoutes(), func(route av.WaypointArray) bool {
				return arrivalHoldFix(arr, route, virtual) == -1
			}) {
				if fixes[name] == nil {
					fixes[name] = make(map[int]string)
				}
				fixes[name][i] = arr.HoldingFix
			}
		}
	}
	return fixes
}

func arrivalStartsVirtual(arr *av.Arrival, positions map[TCP]*av.Controller,
	consolidation PositionConsolidation, fa *FacilityAdaptation, ec *enroute.Coordination,
	activePlan string, activeRunways []string) bool {
	if arr.InitialController != "" {
		return isVirtualPosition(positions, consolidation, arr.InitialController)
	}
	if fa == nil || fa.FixPairConfiguration == nil {
		return false
	}
	routeStr := ArrivalRouteString(arr)
	for _, icao := range arr.Airports {
		baseWps := arr.Route(icao)
		wps := append(baseWps.Clone(), av.Waypoint{})
		var fieldElev float32
		if ap, ok := db.DB.Airports[icao]; ok {
			wps[len(wps)-1] = av.Waypoint{Fix: string(icao), Location: ap.Location}
			fieldElev = float32(ap.Elevation)
		} else {
			wps = wps[:len(wps)-1]
		}
		var acTypes []string
		for _, al := range arr.Airlines[icao] {
			for _, ac := range al.Aircraft(db.Lookups{}) {
				if arr.Aircraft.Matches(db.Lookups{}, ac.ICAO) && !slices.Contains(acTypes, ac.ICAO) {
					acTypes = append(acTypes, ac.ICAO)
				}
			}
		}
		if len(acTypes) == 0 {
			acTypes = []string{""}
		}
		levels := InboundAssignedLevels(baseWps, arr.AssignedAltitudes, arr.InitialAltitudes)
		for _, acType := range acTypes {
			for _, lvl := range levels {
				fpLvl := lvl.AssignedLevel
				cruiseAlt := lvl.InitAlt
				if len(arr.CruiseAltitudes) > 0 && arr.CruiseAltitudes[0] > 0 {
					fpLvl = arr.CruiseAltitudes[0] / 100
					cruiseAlt = float32(arr.CruiseAltitudes[0])
				}
				_, tcp, ok := ResolveFixPair(fa, ec, activePlan, FixPairQuery{
					FlightType:    av.FlightTypeArrival,
					Waypoints:     wps,
					Route:         routeStr,
					ExitFix:       db.AirportDisplayId(icao),
					DestAirport:   icao,
					IsRNAV:        arr.IsRNAV,
					ACType:        acType,
					AssignedLevel: lvl.AssignedLevel,
					FixPairLevel:  fpLvl,
					CruiseAlt:     cruiseAlt,
					FieldElev:     fieldElev,
					ActiveRunways: activeRunways,
				})
				if ok && isVirtualPosition(positions, consolidation, tcp) {
					return true
				}
			}
		}
	}
	return false
}

// arrivalHoldFix returns the index of the arrival's holding fix in its route,
// or -1 if center can't hold it because a human controller works it from the
// start. virtual is whether its initial controller is a virtual one.
func arrivalHoldFix(arr *av.Arrival, route av.WaypointArray, virtual bool) int {
	if arr.HoldingFix == "" || !virtual {
		return -1
	}
	return slices.IndexFunc(route, func(wp av.Waypoint) bool { return wp.Fix == arr.HoldingFix })
}

// arrivalHold returns the hold that arrivals flying the route fly at its ith
// waypoint when the stack's top is at alt: one charted there, preferably
// for alt, or else a standard hold on the course into the fix.
func (s *Sim) arrivalHold(route av.WaypointArray, i int, alt float32) av.Hold {
	fix := route[i].Fix
	holds := db.DB.EnrouteHolds[fix]
	if j := slices.IndexFunc(holds, func(h av.Hold) bool {
		return alt >= float32(h.MinimumAltitude) && (h.MaximumAltitude == 0 || alt <= float32(h.MaximumAltitude))
	}); j != -1 {
		return holds[j]
	} else if len(holds) > 0 {
		return holds[0]
	}

	course := math.Heading2LL(route[i-1].Location, route[i].Location)
	return av.Hold{
		Fix:           fix,
		InboundCourse: math.TrueToMagnetic(course, s.State.MagneticVariation),
		TurnDirection: av.TurnRight,
	}
}

// holdingStackFull reports whether the arrival would join a holding stack
// that has no room for it.
func (s *Sim) holdingStackFull(group string, index int) bool {
	fix, ok := s.State.ArrivalHoldFixes[group][index]
	if !ok {
		return false
	}
	hs, ok := s.HoldingStacks[fix]
	return ok && !hs.hasRoom(hs.Top)
}

// joinHoldingStack has the arrival hold at its holding fix if center is
// holding arrivals there or still has some there in its stack. It joins
// the stack at the top, holding at its altitude or lower if it is to cross
// the fix lower, and the arrivals already there step down to make room. It
// returns false if the arrival doesn't join: one that there is no room for
// flies on.
func (s *Sim) joinHoldingStack(ac *Aircraft) bool {
	flow, ok := s.State.InboundFlows[ac.ArrivalFlow]
	if !ok {
		return false
	}
	arr := &flow.Arrivals[ac.ArrivalIndex]
	route := arr.Route(ac.ArrivalAirport)
	initCtrl := arr.InitialController
	if initCtrl == "" {
		initCtrl = ac.ControllerFrequency
	}
	i := arrivalHoldFix(arr, route, s.isVirtualController(initCtrl))
	if i == -1 {
		return false
	}
	fix := route[i].Fix
	hs, ok := s.HoldingStacks[fix]
	if !ok && !s.State.LaunchConfig.ArrivalHolds[fix] {
		return false
	}

	alt := ac.Altitude()
	if ar := route[i].AltitudeRestriction(); ar != nil {
		alt = min(alt, ar.Range[1])
	}
	if !ok {
		hold := s.arrivalHold(route, i, alt)
		terrain := s.terrain.HighestTerrainIn(math.BoundLatLongCircle(route[i].Location, holdingAreaNM))
		hs = &HoldingStack{
			Hold:     hold,
			Location: route[i].Location,
			Top:      alt,
			Floor:    float32(max(hold.MinimumAltitude, terrain+1000)),
		}
	}
	top := min(hs.Top, alt)
	if !hs.hasRoom(top) {
		return false
	}

	hs.Top = top
	n := len(hs.Aircraft)
	for j := range hs.Aircraft {
		s.lowerHeldArrival(&hs.Aircraft[j], top-1000*float32(n-j))
	}
	joinAssigned, _ := ac.Nav.AssignedAltitude()
	ac.Nav.HoldAtFix(string(ac.ADSBCallsign), fix, &hs.Hold)
	s.assignHoldingAltitude(ac, top)
	hs.Aircraft = append(hs.Aircraft, HeldArrival{Callsign: ac.ADSBCallsign, Altitude: top,
		JoinAssigned: joinAssigned})

	if s.HoldingStacks == nil {
		s.HoldingStacks = make(map[string]*HoldingStack)
	}
	s.HoldingStacks[fix] = hs
	return true
}

// holdArrivalsInFlight has center hold the arrivals in flight to a fix
// where it is holding that are still more than holdingNoticeNM from the
// fix and that no human controller has accepted. Center withdraws a
// handoff to a human that it has offered for one of them and makes it
// again when the arrival leaves the hold. The arrivals closest to the fix join the stack
// first, so that they hold at the bottom.
func (s *Sim) holdArrivalsInFlight() {
	type candidate struct {
		ac   *Aircraft
		dist float32
	}
	var candidates []candidate
	for ac := range util.SortedMapValues(s.Aircraft) {
		fix, ok := s.State.ArrivalHoldFixes[ac.ArrivalFlow][ac.ArrivalIndex]
		if !ok || !s.State.LaunchConfig.ArrivalHolds[fix] || s.heldArrival(ac.ADSBCallsign) != nil {
			continue
		}
		if fp := ac.FlightPlan; fp == nil || !s.isVirtualController(fp.TrackingController) {
			continue
		}
		i := slices.IndexFunc(ac.Nav.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == fix })
		if i == -1 {
			continue
		}
		if d := math.NMDistance2LL(ac.Position(), ac.Nav.Waypoints[i].Location); d > holdingNoticeNM {
			candidates = append(candidates, candidate{ac: ac, dist: d})
		}
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return cmp.Compare(a.dist, b.dist) })

	for _, c := range candidates {
		fp := c.ac.FlightPlan
		offeredTo := fp.HandoffController
		if !s.joinHoldingStack(c.ac) || offeredTo == "" || s.isVirtualController(offeredTo) {
			continue
		}
		s.withdrawHandoff(fp)
		s.heldArrival(c.ac.ADSBCallsign).HandoffTo = offeredTo
	}
}

// heldArrival returns the aircraft's entry in a holding stack, or nil if it
// is in none.
func (s *Sim) heldArrival(callsign av.ADSBCallsign) *HeldArrival {
	for _, hs := range s.HoldingStacks {
		if i := slices.IndexFunc(hs.Aircraft, func(h HeldArrival) bool { return h.Callsign == callsign }); i != -1 {
			return &hs.Aircraft[i]
		}
	}
	return nil
}

// deferHandoff holds back the handoff to a human controller that the
// aircraft's route makes at fix if the aircraft is to hold at a later fix.
// Center makes it when the aircraft is on its way out of the hold. It
// returns true if it held back the handoff.
func (s *Sim) deferHandoff(ac *Aircraft, fix string, to TCP) bool {
	h := s.heldArrival(ac.ADSBCallsign)
	if h == nil || s.isVirtualController(to) {
		return false
	}
	holdFix := s.State.ArrivalHoldFixes[ac.ArrivalFlow][ac.ArrivalIndex]
	if fix == holdFix || !ac.Nav.HoldingAt(holdFix) {
		return false
	}
	h.HandoffTo = to
	return true
}

// handOffLeavingArrival makes the handoff center held back while the
// arrival held at fix, once the arrival is on its way out of the hold.
func (s *Sim) handOffLeavingArrival(fix string, h *HeldArrival) {
	ac, ok := s.Aircraft[h.Callsign]
	if !ok || h.HandoffTo == "" || (ac.Nav.HoldingAt(fix) && !ac.Nav.LeavingHoldAt(fix)) {
		return
	}
	if fp := s.aircraftFlightPlan(ac); fp != nil && s.isVirtualController(fp.TrackingController) {
		s.handoffTrack(fp, h.HandoffTo)
	}
	h.HandoffTo = ""
}

// lowerHeldArrival has the held arrival descend to alt if it is holding
// higher; held arrivals never climb.
func (s *Sim) lowerHeldArrival(h *HeldArrival, alt float32) {
	if alt >= h.Altitude {
		return
	}
	h.Altitude = alt
	if ac := s.inboundAircraft(h.Callsign); ac != nil {
		s.assignHoldingAltitude(ac, alt)
	}
}

func (s *Sim) assignHoldingAltitude(ac *Aircraft, alt float32) {
	defer ac.commandsFrom(string(ac.ControllerFrequency), false)()
	ac.Nav.AssignAltitudeNow(alt, false)
	s.recordVirtualAltitudeEntry(ac.FlightPlan, ac.ControllerFrequency, int(alt), false)
}

// inboundAircraft returns the aircraft with the callsign, whether it is in
// the sim or waiting at its spawn point to enter it.
func (s *Sim) inboundAircraft(callsign av.ADSBCallsign) *Aircraft {
	if ac, ok := s.Aircraft[callsign]; ok {
		return ac
	}
	for _, r := range s.ReadyInbounds {
		if r.Aircraft.ADSBCallsign == callsign {
			return r.Aircraft
		}
	}
	return nil
}

// updateHoldingStacks drops the arrivals that have left their holding
// stacks and the stacks left empty. Where center has stopped holding, the
// arrivals are cleared out of the hold one at a time from the bottom; where
// it is holding, the arrivals in flight to the fix join the stack.
func (s *Sim) updateHoldingStacks() {
	for _, fix := range util.SortedMapKeys(s.HoldingStacks) {
		hs := s.HoldingStacks[fix]
		for i := range hs.Aircraft {
			s.handOffLeavingArrival(fix, &hs.Aircraft[i])
		}
		hs.Aircraft = slices.DeleteFunc(hs.Aircraft, func(h HeldArrival) bool {
			// One waiting to enter the sim is still to come.
			ac, ok := s.Aircraft[h.Callsign]
			left := ok && !ac.Nav.HoldingAt(fix)
			if left {
				hs.Left = h.Callsign
			}
			return left
		})

		if len(hs.Aircraft) == 0 {
			delete(s.HoldingStacks, fix)
		} else if !s.State.LaunchConfig.ArrivalHolds[fix] {
			s.releaseHeldArrival(fix, hs)
		}
	}
	s.holdArrivalsInFlight()
}

// releaseHeldArrival clears the arrival at the bottom of the stack out of
// the hold once the last one to leave is minArrivalTrailNM from the fix.
func (s *Sim) releaseHeldArrival(fix string, hs *HoldingStack) {
	h := &hs.Aircraft[0]
	ac, ok := s.Aircraft[h.Callsign]
	if !ok || h.Released {
		return
	}
	if prev, ok := s.Aircraft[hs.Left]; ok && math.NMDistance2LL(prev.Position(), hs.Location) < minArrivalTrailNM {
		return
	}

	defer ac.commandsFrom(string(ac.ControllerFrequency), false)()
	ac.Nav.LeaveHold(fix)
	s.resumeArrivalAltitudes(ac, h)
	h.Released = true
}

// resumeArrivalAltitudes gives a released arrival back the altitude
// clearance it had when it joined the stack, or else the one from its
// scenario definition, capped at its holding altitude.
func (s *Sim) resumeArrivalAltitudes(ac *Aircraft, h *HeldArrival) {
	if h.JoinAssigned > 0 {
		alt := min(h.JoinAssigned, h.Altitude)
		ac.Nav.AssignAltitudeNow(alt, false)
		s.recordVirtualAltitudeEntry(ac.FlightPlan, ac.ControllerFrequency, int(alt), false)
		return
	}
	var exceptAlt *float32
	if arr := &s.State.InboundFlows[ac.ArrivalFlow].Arrivals[ac.ArrivalIndex]; arr.ClearedAltitude > 0 {
		alt := min(arr.ClearedAltitude, h.Altitude)
		exceptAlt = &alt
	}
	s.issueDescendVia(ac, ac.FlightPlan, exceptAlt)
}
