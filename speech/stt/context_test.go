// speech/stt/context_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"maps"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/speech"
)

// The names of the reporting points on an aircraft's track are what the
// {reporting_point} slot matches, lowercased as transcripts are; each gives
// the point's identifier for the RP command.
func TestBuildAircraftContextReportingPoints(t *testing.T) {
	state := &sim.UserState{}
	state.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{"TEST": {PrimaryTCP: "TEST"}}
	state.Tracks = map[av.ADSBCallsign]*sim.Track{
		"AAL123": {
			RadarTrack:          av.RadarTrack{ADSBCallsign: "AAL123"},
			ControllerFrequency: "TEST",
			ReportingPoints: []av.ReportingPoint{
				{Id: "BRIDGE", Names: []string{"Dumbarton bridge", "bridge"}},
				{Id: "STADIUM", Names: []string{"stadium"}},
			},
		},
	}

	ctx := NewTranscriber(nil).BuildAircraftContext(state, "TEST")
	want := map[string]string{
		"dumbarton bridge": "BRIDGE",
		"bridge":           "BRIDGE",
		"stadium":          "STADIUM",
	}
	if len(ctx) == 0 {
		t.Fatal("empty aircraft context")
	}
	for spoken, ac := range ctx {
		if !maps.Equal(ac.ReportingPoints, want) {
			t.Errorf("%s: reporting points %v, want %v", spoken, ac.ReportingPoints, want)
		}
	}
}

// TestUpdateSpokenNames checks that a recorded context gets the names that
// the pronunciation files give its fixes and aircraft types now.
func TestUpdateSpokenNames(t *testing.T) {
	addresses := typeAddresses("N123AB", "C172")
	if len(addresses) == 0 {
		t.Fatal("the pronunciation files have no name for a C172")
	}
	recorded := map[string]Aircraft{
		"American 123": {
			Callsign:      "AAL123",
			Fixes:         map[string]string{"an old name": "MERIT", "an old airport": "KJFK"},
			ApproachFixes: map[string]map[string]string{"I4L": {"another old name": "ROSLY"}},
		},
		"november one two three alpha bravo": {Callsign: "N123AB", AircraftType: "C172"},
		"an old type three alpha bravo": {Callsign: "N123AB/T", AircraftType: "C172", LastAddressed: true,
			AddressingForm: sim.AddressingFormTypeTrailing3},
	}
	got := UpdateSpokenNames(recorded)

	ac := got["American 123"]
	if want := spokenFixes([]string{"KJFK", "MERIT"}); !maps.Equal(ac.Fixes, want) {
		t.Errorf("fixes %v, want %v", ac.Fixes, want)
	}
	if want := map[string]string{speech.GetFixTelephony("ROSLY"): "ROSLY"}; !maps.Equal(ac.ApproachFixes["I4L"], want) {
		t.Errorf("approach fixes %v, want %v", ac.ApproachFixes["I4L"], want)
	}

	if _, ok := got["an old type three alpha bravo"]; ok {
		t.Error("the entry under the old name of the type is still there")
	}
	if ac, ok := got["november one two three alpha bravo"]; !ok || ac.Callsign != "N123AB" {
		t.Errorf("the entry by callsign is %+v, %v", ac, ok)
	}
	for _, address := range addresses {
		ac, ok := got[address]
		if !ok || ac.Callsign != "N123AB/T" || ac.AddressingForm != sim.AddressingFormTypeTrailing3 || !ac.LastAddressed {
			t.Errorf("%q: %+v, %v", address, ac, ok)
		}
	}
	if len(got) != 2+len(addresses) {
		t.Errorf("%d entries, want %d", len(got), 2+len(addresses))
	}
}
