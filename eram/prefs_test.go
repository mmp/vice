// eram/prefs_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"testing"

	"github.com/mmp/vice/client"
	"github.com/mmp/vice/sim"
)

func TestResetAppliesAdaptedAltitudeLimits(t *testing.T) {
	// stateFor returns the state for a user signed in to sector 08 with the
	// given limits adapted for that position.
	stateFor := func(limits sim.AltitudeLimits) client.SimState {
		var ss client.SimState
		ss.UserTCW = "08"
		ss.FacilityAdaptation.Positions = map[sim.ControlPosition]*sim.PositionAdaptation{
			"08": {AltitudeLimits: limits},
		}
		return ss
	}

	// Nothing adapted: the filters let everything through and stay combined.
	p := makeDefaultPreferences()
	p.Reset(stateFor(sim.AltitudeLimits{}))
	if p.AltitudeLimits.Targets != sim.UnrestrictedAltitudeLimits ||
		p.AltitudeLimits.LDBs != sim.UnrestrictedAltitudeLimits || p.AltitudeLimits.Split {
		t.Errorf("unadapted: got %+v", p.AltitudeLimits)
	}

	// A combined filter is applied to both and stays combined.
	p = makeDefaultPreferences()
	p.Reset(stateFor(sim.AltitudeLimits{Combined: [2]int{0, 230}}))
	if p.AltitudeLimits.Targets != [2]int{0, 230} || p.AltitudeLimits.LDBs != [2]int{0, 230} ||
		p.AltitudeLimits.Split {
		t.Errorf("combined: got %+v", p.AltitudeLimits)
	}

	// Filters that differ come up split.
	p = makeDefaultPreferences()
	p.Reset(stateFor(sim.AltitudeLimits{Targets: [2]int{240, 999}, LDBs: [2]int{50, 180}}))
	if p.AltitudeLimits.Targets != [2]int{240, 999} || p.AltitudeLimits.LDBs != [2]int{50, 180} ||
		!p.AltitudeLimits.Split {
		t.Errorf("split: got %+v", p.AltitudeLimits)
	}

	// A filter the controller adapts on its own splits from the unrestricted one.
	p = makeDefaultPreferences()
	p.Reset(stateFor(sim.AltitudeLimits{Targets: [2]int{240, 999}}))
	if p.AltitudeLimits.Targets != [2]int{240, 999} ||
		p.AltitudeLimits.LDBs != sim.UnrestrictedAltitudeLimits || !p.AltitudeLimits.Split {
		t.Errorf("targets only: got %+v", p.AltitudeLimits)
	}

	// Reset also brings the scope range along; with nothing adapted it is the default.
	if p.Range != defaultERAMRange {
		t.Errorf("range: got %v, expected %v", p.Range, float32(defaultERAMRange))
	}
}
