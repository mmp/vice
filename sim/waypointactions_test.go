// sim/waypointactions_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// testERAMControllers returns the controllers of an ERAM facility, 39, and
// of the TRACON beneath it, N5W.
func testERAMControllers() map[ControlPosition]*av.Controller {
	return map[ControlPosition]*av.Controller{
		"39":  {Position: "39", ERAMFacility: true},
		"N5W": {Position: "5W", FacilityIdentifier: "N"},
	}
}

// TestVirtualControllerAltitudeEntries checks that the altitudes a virtual
// ERAM controller assigns along a route show up in the data block the way the
// entries that controller would have made do: a climb that stops short of the
// aircraft's altitude is an interim altitude and everything else amends the
// assigned altitude. TRACON controllers can't make the entries.
func TestVirtualControllerAltitudeEntries(t *testing.T) {
	const cruise = 35000

	sidWaypoint := func() av.Waypoint {
		wp := av.Waypoint{Fix: "MERIT"}
		wp.SetOnSID(true)
		return wp
	}
	starWaypoint := func(restriction float32) av.Waypoint {
		wp := av.Waypoint{Fix: "LENDY"}
		wp.SetOnSTAR(true)
		if restriction != 0 {
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(restriction))
		}
		return wp
	}
	approachWaypoint := av.Waypoint{Fix: "APP"}
	approachWaypoint.SetOnApproach(true)
	approachWaypoint.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(3000))

	for _, tc := range []struct {
		name             string
		facility         string
		frequency        ControlPosition
		approachCleared  bool
		waypoints        []av.Waypoint
		actions          av.WaypointActions
		assignedAltitude int
		interimAltitude  int
	}{
		{
			name:             "climb short of the assigned altitude is interim",
			actions:          av.WaypointActions{ClimbAltitude: 17000},
			assignedAltitude: cruise,
			interimAltitude:  17000,
		},
		{
			name:             "climb to the assigned altitude clears the interim",
			actions:          av.WaypointActions{ClimbAltitude: cruise},
			assignedAltitude: cruise,
		},
		{
			name:             "descent amends the assigned altitude",
			actions:          av.WaypointActions{DescendAltitude: 24000},
			assignedAltitude: 24000,
		},
		{
			name:             "climb via the SID except an altitude is interim",
			waypoints:        []av.Waypoint{sidWaypoint()},
			actions:          av.WaypointActions{ClimbViaSID: true, ExceptAltitude: 23000},
			assignedAltitude: cruise,
			interimAltitude:  23000,
		},
		{
			name:             "climb via the SID goes to the filed altitude",
			waypoints:        []av.Waypoint{sidWaypoint()},
			actions:          av.WaypointActions{ClimbViaSID: true},
			assignedAltitude: cruise,
		},
		{
			name:             "descend via the STAR takes the procedure's bottom",
			waypoints:        []av.Waypoint{starWaypoint(11000)},
			actions:          av.WaypointActions{DescendViaSTAR: true},
			assignedAltitude: 11000,
		},
		{
			name:             "descend via ignores an uncleared approach",
			waypoints:        []av.Waypoint{starWaypoint(11000), approachWaypoint},
			actions:          av.WaypointActions{DescendViaSTAR: true},
			assignedAltitude: 11000,
		},
		{
			name:             "descend via includes a cleared approach",
			waypoints:        []av.Waypoint{starWaypoint(11000), approachWaypoint},
			approachCleared:  true,
			actions:          av.WaypointActions{DescendViaSTAR: true},
			assignedAltitude: 3000,
		},
		{
			name:             "descend via with no applicable restrictions preserves the entry",
			waypoints:        []av.Waypoint{starWaypoint(0), approachWaypoint},
			actions:          av.WaypointActions{DescendViaSTAR: true},
			assignedAltitude: cruise,
		},
		{
			name:             "descend via the STAR except an altitude amends it",
			waypoints:        []av.Waypoint{starWaypoint(11000)},
			actions:          av.WaypointActions{DescendViaSTAR: true, ExceptAltitude: 19000},
			assignedAltitude: 19000,
		},
		{
			name:             "a via with no procedure ahead changes nothing",
			actions:          av.WaypointActions{ClimbViaSID: true, ExceptAltitude: 23000},
			assignedAltitude: cruise,
		},
		{
			name:             "an aircraft a human is working is left alone",
			frequency:        "2A",
			actions:          av.WaypointActions{DescendAltitude: 24000},
			assignedAltitude: cruise,
		},
		{
			name:             "a TRACON controller's climb leaves the entries alone",
			frequency:        "N5W",
			actions:          av.WaypointActions{ClimbAltitude: 17000},
			assignedAltitude: cruise,
		},
		{
			name:             "STARS leaves the fields to the controller",
			facility:         "N90",
			actions:          av.WaypointActions{DescendAltitude: 24000},
			assignedAltitude: cruise,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTestSim(testLogger())
			s.State.Facility = "ZNY"
			if tc.facility != "" {
				s.State.Facility = tc.facility
			}
			s.ScenarioDefaultConsolidation = PositionConsolidation{TCP("2A"): nil}
			s.State.Controllers = testERAMControllers()

			ac := MakeTestAircraft("AAL123", "13L")
			ac.Nav.Perf.Ceiling = 41000
			ac.Nav.FlightState.Altitude = cruise
			ac.Nav.Waypoints = tc.waypoints
			ac.Nav.Approach.Cleared = tc.approachCleared
			ac.CruiseAltitude = cruise
			ac.ControllerFrequency = util.Select(tc.frequency != "", tc.frequency, "39")
			ac.FlightPlan = &FlightPlan{ACID: "AAL123", AssignedAltitude: cruise}
			s.Aircraft[ac.ADSBCallsign] = ac

			s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: tc.actions})

			if got := ac.FlightPlan.AssignedAltitude; got != tc.assignedAltitude {
				t.Errorf("assigned altitude: got %d, expected %d", got, tc.assignedAltitude)
			}
			if got := ac.FlightPlan.InterimAlt; got != tc.interimAltitude {
				t.Errorf("interim altitude: got %d, expected %d", got, tc.interimAltitude)
			}
			if got := ac.FlightPlan.InterimType; got != InterimNormal {
				t.Errorf("interim type: got %s, expected T", got)
			}
		})
	}
}

// TestVirtualControllerInterimAltitudeCleared checks that an interim altitude
// a virtual controller entered earlier doesn't outlive the clearance that
// replaced it.
func TestVirtualControllerInterimAltitudeCleared(t *testing.T) {
	s := NewTestSim(testLogger())
	s.State.Facility = "ZNY"
	s.ScenarioDefaultConsolidation = PositionConsolidation{TCP("2A"): nil}
	s.State.Controllers = testERAMControllers()

	ac := MakeTestAircraft("AAL123", "13L")
	ac.Nav.Perf.Ceiling = 41000
	ac.CruiseAltitude = 35000
	ac.ControllerFrequency = "39"
	ac.FlightPlan = &FlightPlan{ACID: "AAL123", AssignedAltitude: 35000}
	s.Aircraft[ac.ADSBCallsign] = ac

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{ClimbAltitude: 17000}})
	if ac.FlightPlan.InterimAlt != 17000 {
		t.Fatalf("expected an interim altitude of 17000, got %d", ac.FlightPlan.InterimAlt)
	}

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{ClimbAltitude: 35000}})
	if ac.FlightPlan.InterimAlt != 0 {
		t.Errorf("the interim altitude outlived the climb to the assigned altitude: %d",
			ac.FlightPlan.InterimAlt)
	}
}

// TestClearedToFiledAltitudeAction checks that /cfiled ends the route's hold
// on the aircraft's altitude whether a virtual controller or a human is
// working it.
func TestClearedToFiledAltitudeAction(t *testing.T) {
	for _, frequency := range []ControlPosition{"39", "2A"} {
		t.Run(string(frequency), func(t *testing.T) {
			s := NewTestSim(testLogger())
			s.State.Facility = "ZNY"
			s.ScenarioDefaultConsolidation = PositionConsolidation{TCP("2A"): nil}
			s.State.Controllers = testERAMControllers()

			ac := MakeTestAircraft("AAL123", "13L")
			ac.ControllerFrequency = frequency
			ac.Nav.RouteAltitudeActions = true
			ac.FlightPlan = &FlightPlan{ACID: "AAL123"}
			s.Aircraft[ac.ADSBCallsign] = ac

			s.applyWaypointActionEvent(ac, av.WaypointActionEvent{
				Actions: av.WaypointActions{ClearedToFiledAltitude: true}})

			if ac.Nav.RouteAltitudeActions {
				t.Error("expected /cfiled to clear the route's altitude actions")
			}
		})
	}
}

// TestClearApproachActionJoinsAtItsFix verifies that the sim hands a
// /clearapp action the fix it fired at. nav drops that fix from the route
// before the sim runs the action, so on an arrival that ends there it is all
// that connects the aircraft to the approach; without it the aircraft carries
// on to the airport at its current altitude.
func TestClearApproachActionJoinsAtItsFix(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	s := NewTestSim(lg)
	s.STARSComputer = makeSTARSComputer("TEST")

	ac := MakeTestAircraft("AAL123", "13L")
	s.Aircraft[ac.ADSBCallsign] = ac

	iaf := av.Waypoint{Fix: "IAFXX", Location: [2]float32{0, 4.0 / 60}}
	faf := av.Waypoint{Fix: "FAFXX", Location: [2]float32{0, 2.0 / 60}}
	ac.Nav.Approach.Assigned.Waypoints = []av.WaypointArray{{iaf, faf}}
	// The arrival ended at IAFXX, which nav has just passed and removed.
	ac.Nav.Waypoints = []av.Waypoint{ac.Nav.FlightState.ArrivalAirport}

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{
		Waypoint: iaf,
		Actions:  av.WaypointActions{ClearApproach: true},
	})

	if !ac.Nav.Approach.Cleared {
		t.Fatal("the aircraft was not cleared for the approach")
	}
	if ac.Nav.Waypoints[0].Fix != faf.Fix {
		fixes := make([]string, len(ac.Nav.Waypoints))
		for i, wp := range ac.Nav.Waypoints {
			fixes[i] = wp.Fix
		}
		t.Errorf("expected the approach to pick up after %s at %s, got %v", iaf.Fix, faf.Fix, fixes)
	}
}

// TestApproachLandingRequiresClearance checks that an approach's runway lands
// only an aircraft cleared for the approach: one whose clearance was
// cancelled flies over it, neither landing nor going around.
func TestApproachLandingRequiresClearance(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())

	for _, tc := range []struct {
		name     string
		cleared  bool
		altitude float32
	}{
		{name: "cleared", cleared: true, altitude: 100},
		{name: "cancelled", cleared: false, altitude: 100},
		{name: "cancelled and high", cleared: false, altitude: 6000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTestSim(lg)
			s.STARSComputer = makeSTARSComputer("TEST")

			ac := MakeTestAircraft("AAL123", "13L")
			ac.Nav.FlightState.Altitude = tc.altitude
			ac.Nav.Approach.Cleared = tc.cleared
			s.Aircraft[ac.ADSBCallsign] = ac

			threshold := av.Waypoint{Fix: "_13L_THRESHOLD"}
			threshold.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(100))
			threshold.SetOnApproach(true)

			s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Waypoint: threshold,
				Actions: av.WaypointActions{Land: true}})

			if _, ok := s.Aircraft[ac.ADSBCallsign]; ok == tc.cleared {
				t.Errorf("aircraft present = %v, want %v", ok, !tc.cleared)
			}
			if ac.Instructions.WentAround {
				t.Error("the aircraft went around")
			}
		})
	}
}

// TestRemovalActionsApplyToHumanControlledAircraft checks that /delete and
// /land take effect however the aircraft is being worked: unlike the handoffs
// and scratchpad settings alongside them, they are not instructions a virtual
// controller issues, so a human's aircraft is removed too.
func TestRemovalActionsApplyToHumanControlledAircraft(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())

	for _, tc := range []struct {
		name     string
		actions  av.WaypointActions
		altitude float32
		want     bool // the aircraft should be gone
	}{
		{name: "delete", actions: av.WaypointActions{Delete: true}, altitude: 3000, want: true},
		{name: "land", actions: av.WaypointActions{Land: true}, altitude: 100, want: true},
		{name: "land too high", actions: av.WaypointActions{Land: true}, altitude: 3000, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTestSim(lg)
			s.STARSComputer = makeSTARSComputer("TEST")

			ac := MakeTestAircraft("AAL123", "13L")
			ac.Nav.FlightState.Altitude = tc.altitude
			s.Aircraft[ac.ADSBCallsign] = ac

			threshold := av.Waypoint{Fix: "_13L_THRESHOLD"}
			threshold.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(100))

			s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Waypoint: threshold, Actions: tc.actions})

			if _, ok := s.Aircraft[ac.ADSBCallsign]; ok == tc.want {
				t.Errorf("aircraft present = %v, want %v", ok, !tc.want)
			}
		})
	}
}

// TestTransferCommsBeforeAssociation verifies that a departure reaching a /tc
// waypoint before its track tags up is still sent to the departure controller.
// Transfer of comms points can sit a half mile past the departure end, which a
// departure reaches well within the flight plan acquisition delay; dropping the
// action there left the aircraft on nobody's frequency, unable to check in and
// unable to be commanded, with nothing to retry it.
func TestTransferCommsBeforeAssociation(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	s := NewTestSim(lg)
	s.STARSComputer = makeSTARSComputer("TEST")

	dep := TCP("125.0")
	ac := MakeTestAircraft("AAL123", "13L")
	makeTestDeparture(ac, "13L")
	ac.ControllerFrequency = "" // hasn't been sent to anyone yet
	s.Aircraft[ac.ADSBCallsign] = ac

	if _, err := s.STARSComputer.CreateFlightPlan(FlightPlan{
		ACID:                     ACID(ac.ADSBCallsign),
		InboundHandoffController: dep,
	}); err != nil {
		t.Fatalf("CreateFlightPlan: %v", err)
	}

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{TransferComms: true}})

	if ac.ControllerFrequency != dep {
		t.Errorf("expected the pilot on %s, got %q", dep, ac.ControllerFrequency)
	}
	if ac.DepartureContactAltitude != -1 {
		t.Errorf("expected DepartureContactAltitude -1 (contacted), got %v", ac.DepartureContactAltitude)
	}

	// The check-in itself waits until the track tags up.
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	if pc := sayNextContact(s, []TCP{dep}); pc != nil {
		t.Fatalf("offered %s's check-in before its track associated", pc.ADSBCallsign)
	}

	ac.AssociateFlightPlan(s.STARSComputer.takeFlightPlanByACID(ACID(ac.ADSBCallsign)))
	if pc := sayNextContact(s, []TCP{dep}); pc == nil {
		t.Error("expected the check-in once the track associated")
	}
}

// TestUnidentifiedArrivalCallsAtHandoff verifies that an arrival spawned
// with no controller calls the handoff controller at its /ho with its
// position from the nearest fix of its route, before its track associates,
// and that the track associates once the pilot squawks the flight plan's
// code.
func TestUnidentifiedArrivalCallsAtHandoff(t *testing.T) {
	s := newHandoffTestSim()
	s.STARSComputer = makeSTARSComputer("TEST")
	s.ScenarioDefaultConsolidation = PositionConsolidation{"125.0": nil}
	s.ControlPositions = map[TCP]*av.Controller{"125.0": {}}

	fix, ok := db.DB.LookupWaypoint("JFK")
	if !ok {
		t.Fatal("JFK not in the database")
	}
	nmPerLongitude := math.NMPerLongitudeAt(fix)
	s.State.NmPerLongitude = nmPerLongitude

	ac := MakeTestAircraft("AAL123", "13L")
	ac.ControllerFrequency = ""
	ac.Squawk = av.NoAssignedCodeSquawk
	ac.Mode = av.TransponderModeAltitude
	ac.Nav.FlightState.Position = math.Offset2LL(fix, 270, 5)
	ac.Nav.FlightState.NmPerLongitude = nmPerLongitude
	ac.Nav.FlightState.Altitude = 8000
	ac.Nav.Waypoints = av.WaypointArray{{Fix: "JFK", Location: fix}}
	s.Aircraft[ac.ADSBCallsign] = ac

	if _, err := s.STARSComputer.CreateFlightPlan(FlightPlan{
		ACID:                     ACID(ac.ADSBCallsign),
		TypeOfFlight:             av.FlightTypeArrival,
		InboundHandoffController: "125.0",
		AssignedSquawk:           0o4321,
	}); err != nil {
		t.Fatalf("CreateFlightPlan: %v", err)
	}

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HumanHandoff: true}})

	fp := s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
	if fp.TrackingController != "125.0" {
		t.Errorf("expected 125.0 to take the flight plan, got %q", fp.TrackingController)
	}

	s.State.SimTime = s.State.SimTime.Add(15 * time.Second)
	s.processFutureFrequencyChanges()
	pt := s.NextPilotTransmission(E2ETCW())
	if pt == nil {
		t.Fatal("expected the pilot to call before the track associated")
	}
	if !strings.Contains(pt.Written, "5 miles West of Kennedy") || !strings.Contains(pt.Written, "8,000") {
		t.Errorf("expected the position and altitude in %q", pt.Written)
	}

	ac.Squawk = fp.AssignedSquawk
	s.STARSComputer.Update(s)
	if !ac.IsAssociated() {
		t.Error("track did not associate after squawking the flight plan's code")
	}
}

// TestTransferCommsWaitsForHandoffAccept verifies that an arrival passing its
// /tc fix stays with the virtual controller until the human accepts the
// handoff, and then switches. The inbound position is consolidated under
// another primary position, so the handoff target differs from the position
// that the human's TCW is signed in at.
func TestTransferCommsWaitsForHandoffAccept(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tracker ControlPosition // the virtual controller with the track
	}{
		{name: "pilot with the tracking controller", tracker: "N56"},
		// An earlier handoff between virtual controllers, accepted while the
		// /tc was still ahead, left the pilot with the first of them.
		{name: "pilot with an earlier controller", tracker: "N57"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lg := log.New(true, "error", t.TempDir())
			s := NewTestSim(lg)
			s.ScenarioDefaultConsolidation = PositionConsolidation{"1A": {"1B"}}
			s.ControlPositions = map[TCP]*av.Controller{"1A": {}, "1B": {}, "N56": {}, "N57": {}}
			s.State.Controllers = map[ControlPosition]*av.Controller{"1A": {}, "1B": {}, "N56": {}, "N57": {}}
			s.State.CurrentConsolidation = map[TCW]*TCPConsolidation{
				"TCW1": {PrimaryTCP: "1A", SecondaryTCPs: []SecondaryTCP{{TCP: "1B"}}},
			}

			ac := MakeTestAircraft("AAL123", "13L")
			ac.ControllerFrequency = "N56"
			fp := &FlightPlan{
				ACID:                     ACID(ac.ADSBCallsign),
				TypeOfFlight:             av.FlightTypeArrival,
				TrackingController:       tc.tracker,
				InboundHandoffController: "1B",
			}
			ac.AssociateFlightPlan(fp)
			s.Aircraft[ac.ADSBCallsign] = ac

			s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HumanHandoff: true}})
			if fp.HandoffController != "1B" {
				t.Fatalf("expected a handoff to 1B, got %q", fp.HandoffController)
			}

			s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{TransferComms: true}})
			if len(s.FutureFrequencyChanges) != 0 {
				t.Fatalf("comms transferred before the handoff was accepted: %+v", s.FutureFrequencyChanges)
			}
			if ac.ControllerFrequency != tc.tracker {
				t.Fatalf("expected the pilot with %s until the accept, got %q", tc.tracker, ac.ControllerFrequency)
			}

			if err := s.AcceptHandoff("TCW1", fp.ACID, NoCommandOverride); err != nil {
				t.Fatalf("AcceptHandoff: %v", err)
			}
			if len(s.FutureFrequencyChanges) != 1 || s.FutureFrequencyChanges[0].TCP != "1B" {
				t.Errorf("expected one frequency change to 1B after the accept, got %+v", s.FutureFrequencyChanges)
			}
		})
	}
}

// TestBareHandoffSkipsHumanTrack verifies that a bare /ho leaves alone a
// track that a human already took from an earlier named handoff, rather than
// offering the human a handoff from themselves.
func TestBareHandoffSkipsHumanTrack(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	s := NewTestSim(lg)
	s.ScenarioDefaultConsolidation = PositionConsolidation{"1A": {"1B"}}
	s.ControlPositions = map[TCP]*av.Controller{"1A": {}, "1B": {}, "N56": {}}

	ac := MakeTestAircraft("AAL123", "13L")
	ac.ControllerFrequency = "N56" // the /tc is still ahead
	fp := &FlightPlan{
		ACID:                     ACID(ac.ADSBCallsign),
		TypeOfFlight:             av.FlightTypeArrival,
		TrackingController:       "1B",
		InboundHandoffController: "1B",
	}
	ac.AssociateFlightPlan(fp)
	s.Aircraft[ac.ADSBCallsign] = ac

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HumanHandoff: true}})
	if fp.HandoffController != "" {
		t.Errorf("offered a handoff to %q on a track 1B already owns", fp.HandoffController)
	}
}

// TestVirtualHandoffAcceptBeforeAssociation verifies that a departure handed
// off between virtual controllers before its track tags up is still moved to
// the accepting controller's frequency. Routes put a named handoff at the
// departure end, which is flown at 400' AGL, well inside the flight plan
// acquisition delay; leaving the pilot on the old frequency strands every later
// transfer of comms, since those are keyed on the frequency the pilot is
// supposed to be on.
func TestVirtualHandoffAcceptBeforeAssociation(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	s := NewTestSim(lg)
	s.STARSComputer = makeSTARSComputer("TEST")
	s.ScenarioDefaultConsolidation = PositionConsolidation{TCP("2A"): nil}

	dep, next := TCP("D1D"), TCP("14")
	s.ControlPositions = map[TCP]*av.Controller{"2A": {}, dep: {}, next: {}}
	s.State.Controllers = map[ControlPosition]*av.Controller{"2A": {}, dep: {}, next: {}}

	ac := MakeTestAircraft("AAL123", "13L")
	makeTestDeparture(ac, "13L")
	ac.ControllerFrequency = dep // released by a virtual departure controller
	ac.DepartureContactAltitude = -1
	s.Aircraft[ac.ADSBCallsign] = ac

	if _, err := s.STARSComputer.CreateFlightPlan(FlightPlan{
		ACID:               ACID(ac.ADSBCallsign),
		TypeOfFlight:       av.FlightTypeDeparture,
		TrackingController: dep,
	}); err != nil {
		t.Fatalf("CreateFlightPlan: %v", err)
	}

	// The route's /ho14 at the departure end, before the track associates.
	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{
		Actions: av.WaypointActions{HandoffController: next}})

	fp := s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
	if fp.HandoffController != next {
		t.Fatalf("expected a handoff to %s, got %q", next, fp.HandoffController)
	}

	// The other virtual controller accepts while the track is still untagged.
	s.State.SimTime = s.State.SimTime.Add(time.Minute)
	s.lastSimUpdate = s.State.SimTime // skip the once-a-second aircraft update
	s.updateState()

	if fp.TrackingController != next {
		t.Fatalf("expected %s to own the track, got %q", next, fp.TrackingController)
	}
	if ac.ControllerFrequency != ControlPosition(next) {
		t.Errorf("expected the pilot on %s, got %q", next, ac.ControllerFrequency)
	}
}

// TestWaypointScratchpadBeforeAssociation verifies that a waypoint's scratchpad
// command reaches the flight plan before the track tags up--the scratchpad
// lives on the flight plan, which is reachable by ACID either way--and that it
// still leaves alone the scratchpad of an aircraft a human is working.
func TestWaypointScratchpadBeforeAssociation(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	s := NewTestSim(lg)
	s.STARSComputer = makeSTARSComputer("TEST")
	s.ScenarioDefaultConsolidation = PositionConsolidation{TCP("2A"): nil}

	ac := MakeTestAircraft("AAL123", "13L")
	makeTestDeparture(ac, "13L")
	ac.ControllerFrequency = ""
	s.Aircraft[ac.ADSBCallsign] = ac

	if _, err := s.STARSComputer.CreateFlightPlan(FlightPlan{ACID: ACID(ac.ADSBCallsign)}); err != nil {
		t.Fatalf("CreateFlightPlan: %v", err)
	}

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{PrimaryScratchpad: "GRB"}})

	sfp := s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
	if sfp.Scratchpad != "GRB" {
		t.Errorf("expected scratchpad GRB on the unassociated flight plan, got %q", sfp.Scratchpad)
	}

	// Once a human is working the aircraft, the route leaves the scratchpad be.
	ac.ControllerFrequency = "2A"
	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{PrimaryScratchpad: "MSP"}})
	if sfp.Scratchpad != "GRB" {
		t.Errorf("route overwrote the scratchpad of an aircraft a human is working: %q", sfp.Scratchpad)
	}
}

// TestWaypointClimbActionUnderHumanControl verifies that a route's /c is
// issued while a virtual controller is working the aircraft and left to the
// human once the aircraft is on their frequency.
func TestWaypointClimbActionUnderHumanControl(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	s := NewTestSim(lg)
	s.STARSComputer = makeSTARSComputer("TEST")
	s.ScenarioDefaultConsolidation = PositionConsolidation{TCP("2A"): nil}

	ac := MakeTestAircraft("AAL123", "13L")
	ac.Nav.Perf.Ceiling = 41000
	ac.ControllerFrequency = ""
	s.Aircraft[ac.ADSBCallsign] = ac

	assigned := func() float32 {
		if alt := ac.Nav.Altitude.Assigned; alt != nil {
			return *alt
		}
		return 0
	}

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{ClimbAltitude: 5000}})
	if assigned() != 5000 {
		t.Fatalf("expected the route's climb to 5000 to be assigned, got %.0f", assigned())
	}

	ac.ControllerFrequency = "2A"
	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{ClimbAltitude: 7000}})
	if assigned() != 5000 {
		t.Errorf("route changed the altitude of an aircraft a human is working: %.0f", assigned())
	}
}

// TestTransferCommsChainedHandoffs verifies that /tc respects chained handoffs
// (including named /hoPOS whose target differs from InboundHandoffController)
// and always sends the pilot to the first human controller in the chain so each
// owning controller speaks to the pilot in turn.
func TestTransferCommsChainedHandoffs(t *testing.T) {
	newSim := func() *Sim {
		lg := log.New(true, "error", t.TempDir())
		s := NewTestSim(lg)
		s.STARSComputer = makeSTARSComputer("TEST")
		s.ScenarioDefaultConsolidation = PositionConsolidation{"2A": nil, "2B": nil}
		s.ControlPositions = map[TCP]*av.Controller{
			"C56": {}, "2K": {}, "2G": {}, "2A": {}, "2B": {},
		}
		s.State.Controllers = map[ControlPosition]*av.Controller{
			"C56": {}, "2K": {}, "2G": {}, "2A": {}, "2B": {},
		}
		s.State.CurrentConsolidation = map[TCW]*TCPConsolidation{
			"TCW_2A": {PrimaryTCP: "2A"},
			"TCW_2B": {PrimaryTCP: "2B"},
		}
		return s
	}

	tcWaypoint := func() av.Waypoint {
		var wp av.Waypoint
		wp.Fix = "TCPT"
		wp.MergeActions(av.WaypointActions{TransferComms: true})
		return wp
	}

	t.Run("virtual A to human B to human C before /tc contacts B", func(t *testing.T) {
		s := newSim()
		ac := MakeTestAircraft("AAL123", "13L")
		ac.ControllerFrequency = "2K"
		ac.Nav.Waypoints = av.WaypointArray{tcWaypoint()}
		fp := &FlightPlan{
			ACID:                     ACID(ac.ADSBCallsign),
			TypeOfFlight:             av.FlightTypeArrival,
			TrackingController:       "2K",
			InboundHandoffController: "2G", // fix pair differs from /ho2A
		}
		ac.AssociateFlightPlan(fp)
		s.Aircraft[ac.ADSBCallsign] = ac

		// 2K (virtual) hands off to 2A (human) via /ho2A.
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HandoffController: "2A"}})
		if err := s.AcceptHandoff("TCW_2A", fp.ACID, NoCommandOverride); err != nil {
			t.Fatalf("2A AcceptHandoff: %v", err)
		}
		if len(s.FutureFrequencyChanges) != 0 {
			t.Fatalf("comms transferred before /tc: %+v", s.FutureFrequencyChanges)
		}

		// 2A immediately hands off to 2B (human) and 2B accepts before /tc.
		if err := s.HandoffTrack("TCW_2A", fp.ACID, "2B", NoCommandOverride); err != nil {
			t.Fatalf("2A HandoffTrack to 2B: %v", err)
		}
		if err := s.AcceptHandoff("TCW_2B", fp.ACID, NoCommandOverride); err != nil {
			t.Fatalf("2B AcceptHandoff: %v", err)
		}

		// Crossing /tc pops the waypoint and triggers the deferred transfer to 2A.
		ac.Nav.Waypoints = nil
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{TransferComms: true}})
		if len(s.FutureFrequencyChanges) != 1 || s.FutureFrequencyChanges[0].TCP != "2A" {
			t.Errorf("expected contact to 2A (controller B), got %+v", s.FutureFrequencyChanges)
		}
	})

	t.Run("virtual A to virtual V to human B to human C before /tc contacts B", func(t *testing.T) {
		s := newSim()
		ac := MakeTestAircraft("AAL456", "13L")
		ac.ControllerFrequency = "C56"
		ac.Nav.Waypoints = av.WaypointArray{tcWaypoint()}
		fp := &FlightPlan{
			ACID:                     ACID(ac.ADSBCallsign),
			TypeOfFlight:             av.FlightTypeArrival,
			TrackingController:       "C56",
			InboundHandoffController: "2G",
		}
		ac.AssociateFlightPlan(fp)
		s.Aircraft[ac.ADSBCallsign] = ac

		// C56 -> 2K (virtual) auto-accepts while /tc is ahead.
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HandoffController: "2K"}})
		s.State.SimTime = s.State.SimTime.Add(time.Minute)
		s.lastSimUpdate = s.State.SimTime
		s.updateState()
		if fp.TrackingController != "2K" {
			t.Fatalf("expected 2K to auto-accept, got %q", fp.TrackingController)
		}
		if ac.ControllerFrequency != "C56" {
			t.Fatalf("expected pilot still on C56 before /tc, got %q", ac.ControllerFrequency)
		}

		// 2K -> 2A (human) accepted, then 2A -> 2B (human) accepted before /tc.
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HandoffController: "2A"}})
		if err := s.AcceptHandoff("TCW_2A", fp.ACID, NoCommandOverride); err != nil {
			t.Fatalf("2A AcceptHandoff: %v", err)
		}
		if err := s.HandoffTrack("TCW_2A", fp.ACID, "2B", NoCommandOverride); err != nil {
			t.Fatalf("2A HandoffTrack to 2B: %v", err)
		}
		if err := s.AcceptHandoff("TCW_2B", fp.ACID, NoCommandOverride); err != nil {
			t.Fatalf("2B AcceptHandoff: %v", err)
		}

		// At /tc, pilot walks C56 -> 2K -> 2A and stops at 2A.
		ac.Nav.Waypoints = nil
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{TransferComms: true}})
		if len(s.FutureFrequencyChanges) != 1 || s.FutureFrequencyChanges[0].TCP != "2A" {
			t.Errorf("expected contact to 2A (controller B), got %+v", s.FutureFrequencyChanges)
		}
	})

	t.Run("virtual A to virtual V accepted before /tc, human B accepts after /tc", func(t *testing.T) {
		s := newSim()
		ac := MakeTestAircraft("AAL789", "13L")
		ac.ControllerFrequency = "C56"
		ac.Nav.Waypoints = av.WaypointArray{tcWaypoint()}
		fp := &FlightPlan{
			ACID:                     ACID(ac.ADSBCallsign),
			TypeOfFlight:             av.FlightTypeArrival,
			TrackingController:       "C56",
			InboundHandoffController: "2G",
		}
		ac.AssociateFlightPlan(fp)
		s.Aircraft[ac.ADSBCallsign] = ac

		// C56 -> 2K auto-accepts before /tc.
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HandoffController: "2K"}})
		s.State.SimTime = s.State.SimTime.Add(time.Minute)
		s.lastSimUpdate = s.State.SimTime
		s.updateState()

		// 2K offers /ho2A, not yet accepted when /tc is crossed.
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HandoffController: "2A"}})
		ac.Nav.Waypoints = nil
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{TransferComms: true}})

		if ac.ControllerFrequency != "2K" {
			t.Fatalf("expected pilot advanced to 2K at /tc, got %q", ac.ControllerFrequency)
		}
		if len(s.FutureFrequencyChanges) != 0 {
			t.Fatalf("comms transferred before 2A accepted: %+v", s.FutureFrequencyChanges)
		}

		// Now 2A accepts; comms immediately transfer from 2K to 2A.
		if err := s.AcceptHandoff("TCW_2A", fp.ACID, NoCommandOverride); err != nil {
			t.Fatalf("2A AcceptHandoff: %v", err)
		}
		if len(s.FutureFrequencyChanges) != 1 || s.FutureFrequencyChanges[0].TCP != "2A" {
			t.Errorf("expected contact to 2A after accept, got %+v", s.FutureFrequencyChanges)
		}
	})
}

// TestBareHandoffVirtualTargetAndSelfHandoff verifies that a bare /ho hands off
// to a virtual InboundHandoffController without culling during prespawnVirtualOnly,
// still culls when targeting a human, and skips self-handoffs.
func TestBareHandoffVirtualTargetAndSelfHandoff(t *testing.T) {
	newSim := func(prespawnVirtualOnly bool) *Sim {
		lg := log.New(true, "error", t.TempDir())
		s := NewTestSim(lg)
		s.STARSComputer = makeSTARSComputer("TEST")
		s.ERAMComputer = makeERAMComputer("ZNY", s.LocalCodePool)
		s.prespawnVirtualOnly = prespawnVirtualOnly
		s.ScenarioDefaultConsolidation = PositionConsolidation{"2A": nil}
		s.ControlPositions = map[TCP]*av.Controller{"C56": {}, "2G": {}, "2A": {}}
		s.State.Controllers = map[ControlPosition]*av.Controller{"C56": {}, "2G": {}, "2A": {}}
		return s
	}

	t.Run("prespawnVirtualOnly keeps bare /ho to virtual fix-pair controller", func(t *testing.T) {
		s := newSim(true)
		ac := MakeTestAircraft("AAL1", "13L")
		ac.ControllerFrequency = "C56"
		fp := &FlightPlan{
			ACID:                     ACID(ac.ADSBCallsign),
			TrackingController:       "C56",
			InboundHandoffController: "2G",
		}
		ac.AssociateFlightPlan(fp)
		s.Aircraft[ac.ADSBCallsign] = ac

		deleted := s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HumanHandoff: true}})
		if deleted {
			t.Fatal("aircraft was culled during prespawnVirtualOnly despite virtual /ho target 2G")
		}
		if fp.HandoffController != "2G" {
			t.Errorf("HandoffController = %q, want 2G", fp.HandoffController)
		}
	})

	t.Run("prespawnVirtualOnly culls bare /ho to human fix-pair controller", func(t *testing.T) {
		s := newSim(true)
		ac := MakeTestAircraft("AAL2", "13L")
		ac.ControllerFrequency = "C56"
		fp := &FlightPlan{
			ACID:                     ACID(ac.ADSBCallsign),
			TrackingController:       "C56",
			InboundHandoffController: "2A",
		}
		ac.AssociateFlightPlan(fp)
		s.Aircraft[ac.ADSBCallsign] = ac

		deleted := s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HumanHandoff: true}})
		if !deleted {
			t.Fatal("expected aircraft to be culled during prespawnVirtualOnly for human /ho target 2A")
		}
	})

	t.Run("bare /ho skips self-handoff when tracker already owns target", func(t *testing.T) {
		s := newSim(false)
		ac := MakeTestAircraft("AAL3", "13L")
		ac.ControllerFrequency = "2G"
		fp := &FlightPlan{
			ACID:                     ACID(ac.ADSBCallsign),
			TrackingController:       "2G",
			InboundHandoffController: "2G",
		}
		ac.AssociateFlightPlan(fp)
		s.Aircraft[ac.ADSBCallsign] = ac

		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HumanHandoff: true}})
		if fp.HandoffController != "" {
			t.Errorf("expected no self-handoff, got HandoffController = %q", fp.HandoffController)
		}
	})

	t.Run("deleting an aircraft clears its deferred contacts", func(t *testing.T) {
		s := newSim(false)
		ac := MakeTestAircraft("AAL4", "13L")
		ac.ControllerFrequency = "C56"
		var tcWP av.Waypoint
		tcWP.Fix = "TCPT"
		tcWP.MergeActions(av.WaypointActions{TransferComms: true})
		ac.Nav.Waypoints = av.WaypointArray{tcWP}
		fp := &FlightPlan{
			ACID:               ACID(ac.ADSBCallsign),
			TrackingController: "C56",
		}
		ac.AssociateFlightPlan(fp)
		s.Aircraft[ac.ADSBCallsign] = ac

		// C56 -> 2G auto-accepts while /tc is ahead, creating a DeferredContacts entry.
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HandoffController: "2G"}})
		s.State.SimTime = s.State.SimTime.Add(time.Minute)
		s.lastSimUpdate = s.State.SimTime
		s.updateState()
		if len(s.DeferredContacts[ac.ADSBCallsign]) == 0 {
			t.Fatal("expected DeferredContacts entry while /tc is ahead")
		}

		s.deleteAircraft(ac, DeletePrespawn)
		if _, ok := s.DeferredContacts[ac.ADSBCallsign]; ok {
			t.Errorf("DeferredContacts entry survived deleteAircraft: %+v", s.DeferredContacts[ac.ADSBCallsign])
		}
	})
}
