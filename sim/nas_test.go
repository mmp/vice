// sim/nas_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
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
// drop filter leaves it associated, and it outlives its aircraft unless the
// controller deleted the aircraft.
func TestSuspendedFlightPlanIsNotDeletedAutomatically(t *testing.T) {
	s := newSuspendTestSim()
	s.State.FacilityAdaptation.Filters.ArrivalDrop = FilterRegions{{AirspaceVolume: bigCircle()}}
	ac, fp := newHandoffTestTrack(s, "TST400")
	fp.ExitFix, fp.Suspended = "JFK", true
	s.STARSComputer.Update(s)
	if !ac.IsAssociated() || !fp.DeleteTime.IsZero() {
		t.Error("arrival drop filter dropped a suspended flight plan")
	}

	for _, tc := range []struct {
		suspended bool
		reason    DeleteReason
		kept      bool
	}{
		{true, DeleteLanded, true},
		{true, DeleteAtWaypoint, true},
		{true, DeleteByController, false},
		{false, DeleteLanded, false},
	} {
		s := newSuspendTestSim()
		ac, fp := newHandoffTestTrack(s, "TST400")
		fp.Suspended = tc.suspended
		s.deleteAircraft(ac, tc.reason)

		kept := s.STARSComputer.lookupFlightPlanByACID("TST400")
		if (kept != nil) != tc.kept || kept != nil && !kept.DeleteTime.IsZero() {
			t.Errorf("suspended %v, %s: kept %+v; want kept %v with no delete time",
				tc.suspended, tc.reason, kept, tc.kept)
		}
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

// Deleting all aircraft also deletes the suspended flight plans of aircraft
// that already left.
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
