// sim/nas_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"testing"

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
