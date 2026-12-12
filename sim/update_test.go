// sim/update_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"testing"

	"github.com/mmp/vice/math"
)

// makeAirportFrequencyAircraft returns an aircraft cleared for the approach and past
// the FAF, positioned the given distance north of the runway threshold.
func makeAirportFrequencyAircraft(engineType string, distance float32) *Aircraft {
	ac := MakeTestAircraft("AAL123", "13L")
	ac.Nav.Perf.Engine.AircraftType = engineType
	ac.Nav.FlightState.Position = math.Point2LL{0, distance / 60}
	ac.Nav.Approach.Cleared = true
	ac.Nav.Approach.PassedFAF = true
	return ac
}

// TestAirportFrequencyDistanceGate verifies that the pilot only asks about
// the airport's frequency once close to the runway. Aircraft cleared for a visual approach
// cross a synthetic FAF marker that can sit far from the field, so passing it
// alone must not trigger the question.
func TestAirportFrequencyDistanceGate(t *testing.T) {
	for _, tc := range []struct {
		name     string
		engine   string
		distance float32
		want     bool
	}{
		{"jet just inside", "J", 4.5, true},
		{"jet just outside", "J", 5.5, false},
		{"jet cleared visual far out", "J", 20, false},
		{"turboprop inside jet range", "T", 4, false},
		{"turboprop just inside", "T", 2.5, true},
		{"piston just inside", "P", 2.5, true},
		{"piston just outside", "P", 3.5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldAskForAirportFrequency(makeAirportFrequencyAircraft(tc.engine, tc.distance)); got != tc.want {
				t.Errorf("shouldAskForAirportFrequency() = %v, want %v", got, tc.want)
			}
		})
	}

	// Close in, but the approach isn't underway: no question either way.
	notCleared := makeAirportFrequencyAircraft("J", 2)
	notCleared.Nav.Approach.Cleared = false
	if shouldAskForAirportFrequency(notCleared) {
		t.Error("expected no question when not cleared for the approach")
	}

	beforeFAF := makeAirportFrequencyAircraft("J", 2)
	beforeFAF.Nav.Approach.PassedFAF = false
	if shouldAskForAirportFrequency(beforeFAF) {
		t.Error("expected no question before the FAF")
	}

	noApproach := makeAirportFrequencyAircraft("J", 2)
	noApproach.Nav.Approach.Assigned = nil
	if shouldAskForAirportFrequency(noApproach) {
		t.Error("expected no question without an assigned approach")
	}
}
