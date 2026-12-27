// sim/flightplan_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"io"
	"log/slog"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/log"
)

// Amending a flight plan's beacon code gives its old code back to the pool
// and takes the new one out of it, so the pool can't hand the new code to
// another flight. A code another flight plan has is refused.
func TestModifyFlightPlanAmendsSquawk(t *testing.T) {
	s := NewTestSim(testLogger())
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = makeERAMComputer("ZNY", s.LocalCodePool)
	s.STARSComputer = makeSTARSComputer("N90")
	pool := s.ERAMComputer.SquawkCodePool

	addFlight := func(acid ACID, sq av.Squawk) *FlightPlan {
		if err := pool.Take(sq); err != nil {
			t.Fatalf("%s: %v", acid, err)
		}
		ac := MakeTestAircraft(av.ADSBCallsign(acid), "22L")
		fp := &FlightPlan{ACID: acid, PlanType: RemoteEnroute, AssignedSquawk: sq, TrackingController: "125.0"}
		ac.AssociateFlightPlan(fp)
		s.Aircraft[ac.ADSBCallsign] = ac
		return fp
	}
	aal := addFlight("AAL123", 0o2301)
	addFlight("JBU456", 0o2302)

	var spec FlightPlanSpecifier
	spec.SquawkAssignment.Set("3301")
	if err := s.ModifyFlightPlan("TEST", "AAL123", spec, NoCommandOverride); err != nil {
		t.Fatalf("ModifyFlightPlan: %v", err)
	}
	if aal.AssignedSquawk != 0o3301 {
		t.Errorf("assigned squawk %s, want 3301", aal.AssignedSquawk)
	}
	if pool.IsAssigned(0o2301) {
		t.Error("previous code 2301 was not returned to the pool")
	}
	if !pool.IsAssigned(0o3301) {
		t.Error("new code 3301 was not taken from the pool")
	}

	spec.SquawkAssignment.Set("2302")
	if err := s.ModifyFlightPlan("TEST", "AAL123", spec, NoCommandOverride); err != ErrDuplicateBeacon {
		t.Errorf("JBU456's code: got %v, want %v", err, ErrDuplicateBeacon)
	}
	if aal.AssignedSquawk != 0o3301 {
		t.Errorf("refused amendment changed the code to %s", aal.AssignedSquawk)
	}
}

// Deleting a flight plan's beacon code gives it back to the pool.
func TestModifyFlightPlanDeletesSquawk(t *testing.T) {
	s := NewTestSim(testLogger())
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = makeERAMComputer("ZNY", s.LocalCodePool)
	pool := s.ERAMComputer.SquawkCodePool
	if err := pool.Take(0o2301); err != nil {
		t.Fatal(err)
	}
	ac := MakeTestAircraft("AAL123", "22L")
	fp := &FlightPlan{ACID: "AAL123", PlanType: RemoteEnroute, AssignedSquawk: 0o2301}
	ac.AssociateFlightPlan(fp)
	s.Aircraft[ac.ADSBCallsign] = ac

	var spec FlightPlanSpecifier
	spec.SquawkAssignment.Set("")
	if err := s.ModifyFlightPlan("TEST", "AAL123", spec, NoCommandOverride); err != nil {
		t.Fatalf("ModifyFlightPlan: %v", err)
	}
	if fp.AssignedSquawk != 0 {
		t.Errorf("assigned squawk %s, want none", fp.AssignedSquawk)
	}
	if pool.IsAssigned(0o2301) {
		t.Error("deleted code 2301 was not returned to the pool")
	}
}

// Each kind of assigned altitude replaces whatever kind the flight had, and
// the data block shows no single altitude for VFR and VFR-on-top ones.
func TestFlightPlanUpdateReplacesAssignedAltitude(t *testing.T) {
	s := NewTestSim(testLogger())
	fp := &FlightPlan{AltitudeBlock: [2]int{20000, 25000}}

	var vfr FlightPlanSpecifier
	vfr.AssignedAltitude.Set(10500)
	vfr.AssignedAltitudeQualifier.Set(VFRAltitude)
	fp.Update(vfr, s)
	if fp.HasAltitudeBlock() || fp.AssignedAltitudeQualifier != VFRAltitude || fp.DataBlockAltitude() != 0 {
		t.Errorf("VFR/105: got %+v, data block altitude %d", fp, fp.DataBlockAltitude())
	}

	var hard FlightPlanSpecifier
	hard.AssignedAltitude.Set(30000)
	fp.Update(hard, s)
	if fp.AssignedAltitudeQualifier != PlainAltitude || fp.DataBlockAltitude() != 30000 {
		t.Errorf("hard altitude: got qualifier %v, data block altitude %d", fp.AssignedAltitudeQualifier,
			fp.DataBlockAltitude())
	}

	var block FlightPlanSpecifier
	block.AltitudeBlock.Set([2]int{20000, 25000})
	fp.Update(block, s)
	if fp.AssignedAltitude != 0 || fp.DataBlockAltitude() != 0 {
		t.Errorf("block: got altitude %d, data block altitude %d", fp.AssignedAltitude, fp.DataBlockAltitude())
	}
}

// A local interim altitude coexists with an interim or procedure altitude
// and is displayed in place of it; the interim and procedure altitudes
// replace each other.
func TestFlightPlanUpdateLocalInterimAltitude(t *testing.T) {
	s := NewTestSim(testLogger())
	fp := &FlightPlan{AssignedAltitude: 30000}
	check := func(entry string, alt int, typ InterimAltType) {
		t.Helper()
		if a, ty := fp.DisplayedInterimAltitude(); a != alt || ty != typ || fp.DataBlockAltitude() != alt {
			t.Errorf("%s: displayed %d%s, data block altitude %d; want %d%s", entry, a, ty,
				fp.DataBlockAltitude(), alt, typ)
		}
	}

	var local FlightPlanSpecifier
	local.LocalInterimAlt.Set(20000)
	fp.Update(local, s)
	check("L200", 20000, InterimLocal)

	var procedure FlightPlanSpecifier
	procedure.InterimAlt.Set(18000)
	procedure.InterimType.Set(InterimProcedure)
	fp.Update(procedure, s)
	check("P180 over L200", 20000, InterimLocal)

	var deleteLocal FlightPlanSpecifier
	deleteLocal.LocalInterimAlt.Set(0)
	fp.Update(deleteLocal, s)
	check("delete L", 18000, InterimProcedure)

	var interim FlightPlanSpecifier
	interim.InterimAlt.Set(19000)
	interim.InterimType.Set(InterimNormal)
	fp.Update(interim, s)
	check("190 over P180", 19000, InterimNormal)
}

// An entry sets a scratchpad even to the text it already has, which an ERAM
// entry of the current heading or speed does; only STARS undoes a re-entered
// scratchpad, and its client does that.
func TestFlightPlanUpdateSetsScratchpads(t *testing.T) {
	s := NewTestSim(testLogger())
	fp := &FlightPlan{Scratchpad: "240", SecondaryScratchpad: "S250"}

	var spec FlightPlanSpecifier
	spec.Scratchpad.Set("250")
	spec.SecondaryScratchpad.Set("S250")
	for range 2 {
		fp.Update(spec, s)
		if fp.Scratchpad != "250" || fp.PriorScratchpad != "240" || fp.SecondaryScratchpad != "S250" {
			t.Errorf("got scratchpads %q (prior %q) and %q, want 250 (prior 240) and S250",
				fp.Scratchpad, fp.PriorScratchpad, fp.SecondaryScratchpad)
		}
	}
}

// Associating a new flight plan with a track applies the entry once: the
// scratchpads stay as entered, one beacon code leaves the pool, and the
// tracking controller's workstation owns the track.
func TestAssociateFlightPlanAppliesSpecOnce(t *testing.T) {
	s := NewTestSim(testLogger())
	s.STARSComputer = makeSTARSComputer("TEST")
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = &ERAMComputer{SquawkCodePool: av.MakeEnrouteSquawkCodePool(s.LocalCodePool)}
	s.State.Controllers = map[ControlPosition]*av.Controller{"125.0": {Position: "125.0"}}
	ac := MakeTestAircraft("N123AB", "13L")
	s.Aircraft[ac.ADSBCallsign] = ac

	var spec FlightPlanSpecifier
	spec.ACID.Set("N123AB")
	spec.Scratchpad.Set("ABC")
	spec.SecondaryScratchpad.Set("22L")
	spec.TypeOfFlight.Set(av.FlightTypeArrival)
	spec.TrackingController.Set("125.0")
	spec.SquawkAssignment.Set("+")
	if err := s.AssociateFlightPlan("TEST", ac.ADSBCallsign, spec); err != nil {
		t.Fatalf("AssociateFlightPlan: %v", err)
	}

	fp := ac.FlightPlan
	if fp.Scratchpad != "ABC" || fp.SecondaryScratchpad != "22L" {
		t.Errorf("got scratchpads %q and %q, want ABC and 22L", fp.Scratchpad, fp.SecondaryScratchpad)
	}
	if fp.OwningTCW != "TEST" {
		t.Errorf("got owner %q, want TEST", fp.OwningTCW)
	}
	var assigned []av.Squawk
	for sq := av.Squawk(0); sq <= 0o7777; sq++ {
		if s.LocalCodePool.IsAssigned(sq) {
			assigned = append(assigned, sq)
		}
	}
	if len(assigned) != 1 || assigned[0] != fp.AssignedSquawk {
		t.Errorf("codes taken from the pool: %v, want only the flight plan's %s", assigned, fp.AssignedSquawk)
	}
}

// Reassigning a flight plan's beacon code draws a new code from the pool and
// gives the old one back. An unassociated flight plan, like one waiting for
// its aircraft to be radar identified, gets a new code too.
func TestModifyFlightPlanReassignsSquawk(t *testing.T) {
	s := NewTestSim(testLogger())
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = makeERAMComputer("ZNY", s.LocalCodePool)
	s.STARSComputer = makeSTARSComputer("N90")
	pool := s.ERAMComputer.SquawkCodePool
	if err := pool.Take(0o2301); err != nil {
		t.Fatal(err)
	}
	fp := &FlightPlan{ACID: "AAL123", PlanType: RemoteEnroute, AssignedSquawk: 0o2301, OwningTCW: "TEST"}
	s.STARSComputer.FlightPlans = []*FlightPlan{fp}

	var spec FlightPlanSpecifier
	spec.ReassignSquawk.Set(true)
	if err := s.ModifyFlightPlan("TEST", "AAL123", spec, NoCommandOverride); err != nil {
		t.Fatalf("ModifyFlightPlan: %v", err)
	}
	if fp.AssignedSquawk == 0o2301 || fp.AssignedSquawk == av.NoAssignedCodeSquawk {
		t.Errorf("assigned squawk %s, want a new discrete code", fp.AssignedSquawk)
	}
	if pool.IsAssigned(0o2301) {
		t.Error("previous code 2301 was not returned to the pool")
	}
	if !pool.IsAssigned(fp.AssignedSquawk) {
		t.Errorf("new code %s was not taken from the pool", fp.AssignedSquawk)
	}
}

func TestFlightPlanUpdateClearsDerivedFix(t *testing.T) {
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s := NewTestSim(lg)

	fp := &FlightPlan{EntryFix: "PVA", ExitFix: "BOS", DerivedEntryFix: "ROB", DerivedExitFix: "LGA"}

	// Re-affirming the same fixes leaves the derived substitutions in place.
	var spec FlightPlanSpecifier
	spec.EntryFix.Set("PVA")
	spec.ExitFix.Set("BOS")
	if err := fp.Update(spec, s); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if fp.DerivedEntryFix != "ROB" || fp.DerivedExitFix != "LGA" {
		t.Errorf("unchanged fixes should not clear derived fixes: got entry=%q exit=%q", fp.DerivedEntryFix, fp.DerivedExitFix)
	}

	// Changing the entry fix clears only the derived entry fix.
	var spec2 FlightPlanSpecifier
	spec2.EntryFix.Set("XYZ")
	if err := fp.Update(spec2, s); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if fp.DerivedEntryFix != "" {
		t.Errorf("DerivedEntryFix = %q, want cleared after entry fix change", fp.DerivedEntryFix)
	}
	if fp.DerivedExitFix != "LGA" {
		t.Errorf("DerivedExitFix = %q, want unchanged", fp.DerivedExitFix)
	}

	// Changing the exit fix clears the derived exit fix.
	var spec3 FlightPlanSpecifier
	spec3.ExitFix.Set("PVD")
	if err := fp.Update(spec3, s); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if fp.DerivedExitFix != "" {
		t.Errorf("DerivedExitFix = %q, want cleared after exit fix change", fp.DerivedExitFix)
	}
}

// TestApplyERAMEntries checks that the data block entries a scenario gives a
// flight are stored the way the ERAM commands that make them store theirs.
func TestApplyERAMEntries(t *testing.T) {
	// The data block fields the entries fill in.
	type fields struct {
		assignedAltitude     int
		interimAltitude      int
		interimType          InterimAltType
		localInterimAltitude int
		scratchpad           string
		secondaryScratchpad  string
	}

	for _, tc := range []struct {
		name     string
		entries  *av.ERAMEntries
		expected fields
	}{
		{
			name:     "no entries",
			expected: fields{assignedAltitude: 35000},
		},
		{
			name:     "assigned altitude",
			entries:  &av.ERAMEntries{AssignedAltitude: 24000},
			expected: fields{assignedAltitude: 24000},
		},
		{
			name:    "interim altitude",
			entries: &av.ERAMEntries{InterimAltitude: 17000},
			expected: fields{assignedAltitude: 35000, interimAltitude: 17000,
				interimType: InterimNormal},
		},
		{
			name:    "procedure altitude",
			entries: &av.ERAMEntries{InterimAltitude: 17000, InterimType: "procedure"},
			expected: fields{assignedAltitude: 35000, interimAltitude: 17000,
				interimType: InterimProcedure},
		},
		{
			name:     "local interim altitude",
			entries:  &av.ERAMEntries{InterimAltitude: 17000, InterimType: "local"},
			expected: fields{assignedAltitude: 35000, localInterimAltitude: 17000},
		},
		{
			name:     "heading",
			entries:  &av.ERAMEntries{Heading: 90},
			expected: fields{assignedAltitude: 35000, scratchpad: "090"},
		},
		{
			name:     "free text",
			entries:  &av.ERAMEntries{FreeText: "VIAJ121"},
			expected: fields{assignedAltitude: 35000, scratchpad: "`VIAJ121"},
		},
		{
			name:     "speed",
			entries:  &av.ERAMEntries{Speed: av.MakeIAS(280)},
			expected: fields{assignedAltitude: 35000, secondaryScratchpad: "S280"},
		},
		{
			name:     "mach",
			entries:  &av.ERAMEntries{Speed: av.MakeMach(.78)},
			expected: fields{assignedAltitude: 35000, secondaryScratchpad: "M78"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fp := FlightPlan{AssignedAltitude: 35000}
			fp.applyERAMEntries(tc.entries)

			got := fields{fp.AssignedAltitude, fp.InterimAlt, fp.InterimType, fp.LocalInterimAlt,
				fp.Scratchpad, fp.SecondaryScratchpad}
			if got != tc.expected {
				t.Errorf("got %+v, expected %+v", got, tc.expected)
			}
		})
	}
}
