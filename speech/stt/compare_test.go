// speech/stt/compare_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"testing"
)

func TestCommandsEquivalentExpectedApproachAndTurns(t *testing.T) {
	ac := Aircraft{
		Callsign:            "AAL1",
		Heading:             250,
		AssignedApproach:    "ILS Runway 24R",
		CandidateApproaches: map[string]string{"ILS Runway 24R": "I4R", "ILS Runway 25L": "I5L"},
	}
	aircraft := map[string]Aircraft{"American 1": ac}
	for _, tt := range []struct {
		expected, actual string
		want             bool
	}{
		{"AAL1 C", "AAL1 CI4R", true},
		{"AAL1 CI4R", "AAL1 C", true},
		{"AAL1 C", "AAL1 CI5L", false},
		{"AAL1 AFIXIT/C", "AAL1 AFIXIT/CI4R", true},
		{"AAL1 H270", "AAL1 R270", true}, // right is the shorter turn from 250
		{"AAL1 L270", "AAL1 H270", false},
		{"AAL1 H100", "AAL1 L100", true},
		{"AAL1 R100", "AAL1 L100", false},
	} {
		if got := CommandsEquivalent(tt.expected, tt.actual, aircraft); got != tt.want {
			t.Errorf("CommandsEquivalent(%q, %q) = %v, want %v", tt.expected, tt.actual, got, tt.want)
		}
	}
}

// TestCommandsEquivalentMessages checks that outputs for more than one
// aircraft compare message by message, each with its own aircraft.
func TestCommandsEquivalentMessages(t *testing.T) {
	aircraft := map[string]Aircraft{
		"American 1": {Callsign: "AAL1", AssignedApproach: "ILS Runway 24R",
			CandidateApproaches: map[string]string{"ILS Runway 24R": "I4R"}},
		"Cessna 345": {Callsign: "N345", State: stateVFR},
	}
	for _, tt := range []struct {
		expected, actual string
		want             bool
	}{
		{"N345 UN // AAL1 C", "N345 UN // AAL1 CI4R", true},
		{"N345 UN // AAL1 C", "AAL1 CI4R", false},
		{"N345 UN", "N345 UN // AAL1 CI4R", false},
		{"N345 UN // AAL1 C", "N345 UN // AAL1 D50", false},
		{"N345/T UN // AAL1 C", "N345 UN // AAL1 C", false},
	} {
		if got := CommandsEquivalent(tt.expected, tt.actual, aircraft); got != tt.want {
			t.Errorf("CommandsEquivalent(%q, %q) = %v, want %v", tt.expected, tt.actual, got, tt.want)
		}
	}

	// The /T of each message's callsign counts only when the transcript
	// states the form of address.
	tf := TestFile{Transcript: "unable break american 1 cleared ILS", Callsign: "N345/T", Command: "UN // AAL1 C"}
	if !tf.Matches("N345 UN // AAL1 CI4R", aircraft) {
		t.Errorf("expected %q to match %q", "N345 UN // AAL1 CI4R", tf.Expected())
	}
}
