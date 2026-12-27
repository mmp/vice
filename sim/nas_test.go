// sim/nas_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// A surface tracking filter discards the reports of an unassociated target
// inside it unless the target squawks an SPC.
func TestSurfaceTrackingFilterVisibility(t *testing.T) {
	s := newHandoffTestSim()
	s.State.FacilityAdaptation.Filters.SurfaceTracking = FilterRegions{{AirspaceVolume: bigCircle()}}
	ac, _ := newHandoffTestTrack(s, "TST400")

	if !s.isRadarVisible(ac) {
		t.Error("associated track inside the filter is not visible")
	}

	ac.DisassociateFlightPlan()
	if s.isRadarVisible(ac) {
		t.Error("unassociated track inside the filter is visible")
	}

	ac.Squawk = 0o7700
	ac.Mode = av.TransponderModeAltitude
	if !s.isRadarVisible(ac) {
		t.Error("unassociated track squawking 7700 inside the filter is not visible")
	}

	ac.Mode = av.TransponderModeStandby
	if s.isRadarVisible(ac) {
		t.Error("unassociated track in standby inside the filter is visible")
	}
}

// An arrival whose arrival drop filter starts inside the surface tracking
// filter is dropped there and then loses its track.
func TestArrivalDropInsideSurfaceTrackingFilter(t *testing.T) {
	s := newHandoffTestSim()
	s.STARSComputer = makeSTARSComputer("TEST")
	s.State.FacilityAdaptation.Filters.SurfaceTracking = FilterRegions{{AirspaceVolume: bigCircle()}}
	s.State.FacilityAdaptation.Filters.ArrivalDrop = FilterRegions{{AirspaceVolume: bigCircle()}}
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.ExitFix = "JFK"

	s.STARSComputer.Update(s)

	if ac.IsAssociated() {
		t.Fatal("arrival inside the arrival drop filter is still associated")
	}
	if fp.DeleteTime.IsZero() {
		t.Error("dropped flight plan has no delete time")
	}
	if s.isRadarVisible(ac) {
		t.Error("dropped arrival inside the surface tracking filter is visible")
	}
}

// The arrival drop filter keeps a plan without an exit fix, such as the one
// a controller enters for a VFR aircraft on flight following.
func TestArrivalDropKeepsPlanWithoutExitFix(t *testing.T) {
	s := newHandoffTestSim()
	s.STARSComputer = makeSTARSComputer("TEST")
	s.State.FacilityAdaptation.Filters.ArrivalDrop = FilterRegions{{AirspaceVolume: bigCircle()}}
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.Rules = av.FlightRulesVFR

	s.STARSComputer.Update(s)

	if !ac.IsAssociated() {
		t.Error("plan without an exit fix was dropped in the arrival drop filter")
	}
}

// A local flight's plan becomes an arrival plan when it is acquired, which
// may be inside the arrival filter of the airport it is climbing out of. The
// filter keeps it: only an arriving aircraft's plan is dropped there.
func TestArrivalDropKeepsLocalDeparture(t *testing.T) {
	s := newHandoffTestSim()
	s.STARSComputer = makeSTARSComputer("TEST")
	s.State.FacilityAdaptation.Filters.ArrivalDrop = FilterRegions{{AirspaceVolume: bigCircle()}}
	ac, fp := newHandoffTestTrack(s, "TST400")
	makeTestDeparture(ac, "13L")
	fp.ExitFix, fp.LocalArrival = "ACK", true

	s.STARSComputer.Update(s)

	if !ac.IsAssociated() {
		t.Error("local flight climbing out was dropped in the arrival drop filter")
	}
}

// A suspended flight plan is not eligible for automatic deletion: the arrival
// drop filter leaves it associated.
func TestArrivalDropKeepsSuspendedFlightPlan(t *testing.T) {
	s := newSuspendTestSim()
	s.State.FacilityAdaptation.Filters.ArrivalDrop = FilterRegions{{AirspaceVolume: bigCircle()}}
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.ExitFix, fp.Suspended = "JFK", true
	s.STARSComputer.Update(s)
	if !ac.IsAssociated() || !fp.DeleteTime.IsZero() {
		t.Error("arrival drop filter dropped a suspended flight plan")
	}
}

// When an aircraft leaves the sim on its own, the track of a flight that a
// human tracks, or that is suspended, coasts; otherwise its flight plan is
// deleted.
func TestLostTargetCoasts(t *testing.T) {
	db.InitDB()
	for _, tc := range []struct {
		name      string
		facility  string
		virtual   bool
		suspended bool
		reason    DeleteReason
		coasts    bool
	}{
		{"landed", "", false, false, DeleteLanded, true},
		{"deleted at a waypoint", "", false, false, DeleteAtWaypoint, true},
		{"culled", "", false, false, DeleteCulled, true},
		{"deleted by the controller", "", false, false, DeleteByController, false},
		{"suspended, deleted by the controller", "", false, true, DeleteByController, false},
		{"tracked by a virtual controller", "", true, false, DeleteLanded, false},
		{"ERAM", "ZNY", false, false, DeleteLanded, false},
	} {
		s := newSuspendTestSim()
		s.State.Facility = tc.facility
		ac, fp := newHandoffTestTrack(s, "TST400")
		fp.Suspended = tc.suspended
		if tc.virtual {
			s.ControlPositions = map[TCP]*av.Controller{"125.0": {}}
		}
		s.deleteAircraft(ac, tc.reason)

		kept := s.STARSComputer.lookupFlightPlanByACID("TST400")
		if coasts := kept != nil && kept.Coast != nil; coasts != tc.coasts {
			t.Errorf("%s: coasts %v; want %v", tc.name, coasts, tc.coasts)
		}
	}
}

// A coasting track moves on from the last report for 30 seconds, then
// coasts out into the Coast/Suspend list, and its flight plan is terminated
// 10 minutes later.
func TestCoastPhases(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	ac.Nav.FlightState.GS = 120
	start := s.State.SimTime
	s.deleteAircraft(ac, DeleteLanded)
	c := fp.Coast

	// 120 knots for 15 seconds is half a mile; it stops at coast-out, 1 nm.
	for _, tc := range []struct {
		after time.Duration
		nm    float32
	}{{15 * time.Second, 0.5}, {30 * time.Second, 1}, {2 * time.Minute, 1}} {
		if d := math.NMDistance2LL(c.LastReport.Location, c.Position(start.Add(tc.after), 0)); math.Abs(d-tc.nm) > 0.01 {
			t.Errorf("%s after the target was lost, it coasted %.2f nm; want %.2f", tc.after, d, tc.nm)
		}
	}

	s.State.SimTime = start.Add(29 * time.Second)
	s.STARSComputer.Update(s)
	if c.CoastedOut {
		t.Fatal("coasted out before 30 seconds")
	}
	if trk, ok := makeDerivedState(s).Tracks["TST400"]; !ok || !trk.IsCoasting() ||
		trk.Location != c.Position(s.State.SimTime, s.State.MagneticVariation) {
		t.Errorf("published coasting track %+v", trk)
	}
	s.State.SimTime = start.Add(30 * time.Second)
	s.STARSComputer.Update(s)
	if !c.CoastedOut || c.Frozen || !fp.Location.IsZero() || fp.CoastSuspendTime != s.State.SimTime {
		t.Fatalf("at 30 seconds: coasted out %v, frozen %v, location %v, listed at %v",
			c.CoastedOut, c.Frozen, fp.Location, fp.CoastSuspendTime)
	}
	if _, ok := makeDerivedState(s).Tracks["TST400"]; ok {
		t.Error("the coasted-out track is still published")
	}

	s.State.SimTime = start.Add(30*time.Second + coastTerminationInterval - time.Second)
	s.STARSComputer.Update(s)
	if s.STARSComputer.lookupFlightPlanByACID("TST400") == nil {
		t.Fatal("flight plan terminated early")
	}
	s.State.SimTime = start.Add(30*time.Second + coastTerminationInterval + time.Second)
	s.STARSComputer.Update(s)
	if s.STARSComputer.lookupFlightPlanByACID("TST400") != nil {
		t.Error("flight plan was not terminated 10 minutes after coast-out")
	}
}

// A suspended flight that coasted out stays in the Coast/Suspend list.
func TestSuspendedCoastIsNotTerminated(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.Suspended = true
	start := s.State.SimTime
	s.deleteAircraft(ac, DeleteLanded)

	s.State.SimTime = start.Add(30 * time.Second)
	s.STARSComputer.Update(s)
	s.State.SimTime = start.Add(time.Hour)
	s.STARSComputer.Update(s)
	if s.STARSComputer.lookupFlightPlanByACID("TST400") == nil {
		t.Error("suspended flight plan was terminated")
	}
}

// A track in hold coasts out frozen as an unsupported data block. Taking it
// out of hold leaves it frozen; removing it from the display puts it in the
// Coast/Suspend list; hold puts it back at its coasted-out position.
func TestHoldFreezesCoastedOutTrack(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	ac.Nav.FlightState.GS = 120
	fp.HoldState = true
	start := s.State.SimTime
	s.deleteAircraft(ac, DeleteLanded)
	s.State.SimTime = start.Add(30 * time.Second)
	s.STARSComputer.Update(s)

	c := fp.Coast
	at := c.CoastedOutPosition(s.State.MagneticVariation)
	if !c.Frozen || fp.Location != at {
		t.Fatalf("frozen %v at %v; want frozen at %v", c.Frozen, fp.Location, at)
	}

	hold := func(on bool) {
		var spec FlightPlanSpecifier
		spec.HoldState.Set(on)
		fp.Update(spec, s)
	}
	hold(false)
	if fp.Location != at {
		t.Error("out of hold, the frozen data block moved")
	}

	var remove FlightPlanSpecifier
	remove.Location.Set(math.Point2LL{})
	remove.HoldState.Set(false)
	s.State.SimTime = start.Add(time.Minute)
	fp.Update(remove, s)
	if !fp.Location.IsZero() || fp.CoastSuspendTime != s.State.SimTime {
		t.Errorf("removed frozen flight at %v, listed at %v; want it listed now", fp.Location, fp.CoastSuspendTime)
	}

	hold(true)
	if fp.Location != at || !c.Frozen {
		t.Errorf("in hold again at %v, frozen %v; want frozen at %v", fp.Location, c.Frozen, at)
	}
}

// Hold takes a coasted-out flight that is not frozen out of the Coast/Suspend
// list as an unsupported data block, and out of hold it returns to the list.
func TestHoldMovesCoastedOutFlight(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	start := s.State.SimTime
	s.deleteAircraft(ac, DeleteLanded)
	s.State.SimTime = start.Add(30 * time.Second)
	s.STARSComputer.Update(s)

	var spec FlightPlanSpecifier
	spec.HoldState.Set(true)
	fp.Update(spec, s)
	if fp.Location != fp.Coast.CoastedOutPosition(s.State.MagneticVariation) || fp.Coast.Frozen {
		t.Errorf("in hold at %v, frozen %v; want an unsupported data block that is not frozen", fp.Location, fp.Coast.Frozen)
	}

	spec.HoldState.Set(false)
	fp.Update(spec, s)
	if !fp.Location.IsZero() {
		t.Error("out of hold, it stayed an unsupported data block")
	}
}

func newSuspendTestSim() *Sim {
	s := newHandoffTestSim()
	s.STARSComputer = makeSTARSComputer("TEST")
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = &ERAMComputer{SquawkCodePool: av.MakeEnrouteSquawkCodePool(s.LocalCodePool)}
	return s
}

// A suspended flight takes a tab line number from the shared pool if it has
// none, so its Coast/Suspend list number is unique among all lists.
func TestSuspendAssignsTabLineNumber(t *testing.T) {
	s := newSuspendTestSim()
	pending, err := s.STARSComputer.CreateFlightPlan(FlightPlan{ACID: "AAL1"})
	if err != nil {
		t.Fatal(err)
	}
	_, fp := newHandoffTestTrack(s, "N123AB")

	var spec FlightPlanSpecifier
	spec.Suspended.Set(true)
	fp.Update(spec, s)
	if fp.ListIndex == UnsetSTARSListIndex || fp.ListIndex == pending.ListIndex {
		t.Errorf("suspended flight has tab line %d; pending flight has %d", fp.ListIndex, pending.ListIndex)
	}
	if fp.CoastSuspendTime != s.State.SimTime {
		t.Errorf("entered the Coast/Suspend list at %v; want %v", fp.CoastSuspendTime, s.State.SimTime)
	}

	idx := fp.ListIndex
	spec.Suspended.Set(false)
	fp.Update(spec, s)
	spec.Suspended.Set(true)
	fp.Update(spec, s)
	if fp.ListIndex != idx {
		t.Errorf("suspending again changed the tab line from %d to %d", idx, fp.ListIndex)
	}
}

// Deleting all aircraft also deletes the flight plans of the coasting tracks
// of aircraft that already left.
func TestDeleteAllAircraftDeletesSuspendedFlightPlans(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "N123AB")
	fp.Suspended = true
	s.deleteAircraft(ac, DeleteLanded)
	if s.STARSComputer.lookupFlightPlanByACID("N123AB") == nil {
		t.Fatal("suspended flight plan was not kept")
	}

	if err := s.DeleteAllAircraft(E2ETCW()); err != nil {
		t.Fatal(err)
	}
	if s.STARSComputer.lookupFlightPlanByACID("N123AB") != nil {
		t.Error("suspended flight plan survived deleting all aircraft")
	}
}

// A dropped flight plan that becomes active again, as an unsupported data
// block or on a track, is no longer pending deletion.
func TestReactivatedFlightPlanIsNotDeleted(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "N123AB")
	s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, ac.DisassociateFlightPlan())

	fp.DeleteTime = s.State.SimTime.Add(4 * time.Minute)
	var spec FlightPlanSpecifier
	spec.Location.Set(ac.Position())
	fp.Update(spec, s)
	if !fp.DeleteTime.IsZero() {
		t.Error("unsupported data block made from a dropped flight plan is still pending deletion")
	}

	fp.DeleteTime = s.State.SimTime.Add(4 * time.Minute)
	ac.AssociateFlightPlan(fp)
	if !fp.DeleteTime.IsZero() {
		t.Error("flight plan associated to a track is still pending deletion")
	}
}

// A coasting flight plan activated as an unsupported data block stops
// coasting, so it is not published both ways.
func TestUnsupportedDatablockEndsCoast(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	s.deleteAircraft(ac, DeleteLanded)

	var spec FlightPlanSpecifier
	spec.Location.Set(math.Point2LL{-73, 40})
	fp.Update(spec, s)
	if fp.Coast != nil {
		t.Fatal("the unsupported data block is still coasting")
	}
	tracks := makeDerivedState(s).Tracks
	if _, ok := tracks["TST400"]; ok || len(tracks) != 1 {
		t.Errorf("published tracks %v; want only the unsupported data block", util.SortedMapKeys(tracks))
	}
}

// Only the owner terminates the flight plan of a coasting track or a
// suspended flight.
func TestTerminateCoastingFlightPlanNeedsOwner(t *testing.T) {
	s := newSuspendTestSim()
	ac, _ := newHandoffTestTrack(s, "TST400")
	s.deleteAircraft(ac, DeleteLanded)

	if err := s.DeleteFlightPlan("OTHER", "TST400", NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Errorf("another TCW terminated it: %v", err)
	}
	if err := s.DeleteFlightPlan("TEST", "TST400", NoCommandOverride); err != nil || s.STARSComputer.lookupFlightPlanByACID("TST400") != nil {
		t.Errorf("the owner could not terminate it: %v", err)
	}
}

// Consolidation transfers the flight plans of tracks that coasted and of
// unsupported data blocks with those of tracks.
func TestActiveFlightPlans(t *testing.T) {
	s := newSuspendTestSim()
	_, tracked := newHandoffTestTrack(s, "TRK1")
	ac, coasting := newHandoffTestTrack(s, "CST1")
	s.deleteAircraft(ac, DeleteLanded)
	unsupported := &FlightPlan{ACID: "UNS1", Location: math.Point2LL{-73, 40}}
	pending := &FlightPlan{ACID: "PND1"}
	s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, unsupported, pending)

	got := slices.Collect(s.activeFlightPlans())
	for _, fp := range []*FlightPlan{tracked, coasting, unsupported} {
		if !slices.Contains(got, fp) {
			t.Errorf("%s is missing", fp.ACID)
		}
	}
	if slices.Contains(got, pending) {
		t.Error("a pending flight plan is active")
	}
}

// A new aircraft does not take the callsign of a coasting track, which is
// published under the old aircraft's callsign.
func TestCoastReservesCallsign(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.ACID = "N400"
	s.deleteAircraft(ac, DeleteLanded)
	if !slices.Contains(s.currentCallsigns(), "TST400") {
		t.Error("the coasting track's callsign is free")
	}
}

// A suspended flight plan that no longer has a track, here an unsupported
// data block, survives its aircraft's landing.
func TestSuspendedUnsupportedDatablockOutlivesAircraft(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.Suspended = true
	fp.Location = math.Point2LL{-73, 40}
	s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, ac.DisassociateFlightPlan())

	s.deleteAircraft(ac, DeleteLanded)
	if s.STARSComputer.lookupFlightPlanByACID("TST400") == nil {
		t.Error("the suspended flight plan was deleted")
	}
}

// A pending automatic handoff to a virtual controller still completes for a
// coasting track. Then, since no one would terminate it, its flight plan is
// deleted instead of freezing.
func TestCoastKeepsAutomaticHandoff(t *testing.T) {
	s := newSuspendTestSim()
	s.ControlPositions = map[TCP]*av.Controller{"N56": {}}
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.HandoffController = "N56"
	s.Handoffs["TST400"] = Handoff{AutoAcceptTime: s.State.SimTime.Add(10 * time.Second)}
	start := s.State.SimTime
	s.deleteAircraft(ac, DeleteLanded)
	if _, ok := s.Handoffs["TST400"]; !ok {
		t.Fatal("the automatic handoff was dropped")
	}

	s.State.SimTime = start.Add(11 * time.Second)
	s.updateState()
	if fp.TrackingController != "N56" {
		t.Fatalf("tracked by %q; want the handoff accepted", fp.TrackingController)
	}
	s.STARSComputer.Update(s)
	if s.STARSComputer.lookupFlightPlanByACID("TST400") != nil {
		t.Error("the flight plan of a virtual controller's coasting track was kept")
	}
}

// Unsuspending a flight that coasted out starts its termination interval
// then, not when it was suspended.
func TestUnsuspendCoastedOutStartsTermination(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	var spec FlightPlanSpecifier
	spec.Suspended.Set(true)
	fp.Update(spec, s)
	start := s.State.SimTime.Add(time.Hour)
	s.State.SimTime = start
	s.deleteAircraft(ac, DeleteLanded)
	s.State.SimTime = start.Add(30 * time.Second)
	s.STARSComputer.Update(s)

	s.State.SimTime = start.Add(time.Minute)
	spec.Suspended.Set(false)
	fp.Update(spec, s)
	s.STARSComputer.Update(s)
	if s.STARSComputer.lookupFlightPlanByACID("TST400") == nil {
		t.Fatal("deleted right after it was unsuspended")
	}
	if want := s.State.SimTime.Add(coastTerminationInterval); fp.DeleteTime != want {
		t.Errorf("deleted at %v; want %v", fp.DeleteTime, want)
	}
}

// A coasting track's flight plan is active: it takes an assigned altitude,
// and it can't be activated on another track.
func TestCoastingFlightPlanIsActive(t *testing.T) {
	s := newSuspendTestSim()
	ac, _ := newHandoffTestTrack(s, "TST400")
	s.deleteAircraft(ac, DeleteLanded)
	other, _ := newHandoffTestTrack(s, "OTH1")
	other.DisassociateFlightPlan()

	if err := s.ActivateFlightPlan("TEST", "OTH1", "TST400", nil, NoCommandOverride); err != ErrTrackIsActive {
		t.Errorf("activated on another track: %v", err)
	}
	var spec FlightPlanSpecifier
	spec.AssignedAltitude.Set(5000)
	if err := s.ModifyFlightPlan("TEST", "TST400", spec, NoCommandOverride); err != nil {
		t.Errorf("assigned altitude: %v", err)
	}
}

// Repositioning a frozen flight places it: it no longer coasts, so hold does
// not move it back to where it coasted out.
func TestRepositionEndsCoast(t *testing.T) {
	s := newSuspendTestSim()
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.HoldState = true
	start := s.State.SimTime
	s.deleteAircraft(ac, DeleteLanded)
	s.State.SimTime = start.Add(30 * time.Second)
	s.STARSComputer.Update(s)

	p := math.Point2LL{-73, 40}
	if err := s.RepositionTrack("TEST", "TST400", "", p, NoCommandOverride); err != nil {
		t.Fatal(err)
	}
	var spec FlightPlanSpecifier
	spec.HoldState.Set(false)
	fp.Update(spec, s)
	spec.HoldState.Set(true)
	fp.Update(spec, s)
	if fp.Coast != nil || fp.Location != p {
		t.Errorf("coast %+v at %v; want no coast at %v", fp.Coast, fp.Location, p)
	}
}
