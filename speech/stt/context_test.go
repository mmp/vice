// speech/stt/context_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"maps"
	"strings"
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
	state.OnFrequency = map[av.ADSBCallsign]*sim.OnFrequencyAircraft{
		"AAL123": {
			ADSBCallsign:        "AAL123",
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

// A pilot on the frequency whose track isn't associated with a flight plan,
// such as an arrival whose track was dropped near the runway or a departure
// on the ground calling for its release, keeps its type of flight and its
// aircraft type. A VFR pilot calling for flight following is still one.
func TestBuildAircraftContextWithoutFlightPlan(t *testing.T) {
	state := &sim.UserState{}
	state.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{"TEST": {PrimaryTCP: "TEST"}}
	state.OnFrequency = map[av.ADSBCallsign]*sim.OnFrequencyAircraft{
		"AAL123": {ADSBCallsign: "AAL123", ControllerFrequency: "TEST", TypeOfFlight: av.FlightTypeArrival,
			AircraftType: "B738", ClearedForApproach: true},
		"N123AB": {ADSBCallsign: "N123AB", ControllerFrequency: "TEST", TypeOfFlight: av.FlightTypeDeparture,
			AircraftType: "C172"},
		"N456CD": {ADSBCallsign: "N456CD", ControllerFrequency: "TEST", TypeOfFlight: av.FlightTypeDeparture,
			AircraftType: "C172", RequestedFlightFollowing: true},
	}

	tr := NewTranscriber(nil)
	ctx := tr.BuildAircraftContext(state, "TEST")
	states := make(map[string]string)
	typed := make(map[string]bool)
	for _, ac := range ctx {
		if ac.AddressingForm == sim.AddressingFormTypeTrailing3 {
			typed[strings.TrimSuffix(ac.Callsign, "/T")] = true
		} else {
			states[ac.Callsign] = ac.State
		}
	}
	for callsign, want := range map[string]string{"AAL123": stateClearedApproach, "N123AB": stateDeparture,
		"N456CD": stateVFR} {
		if states[callsign] != want {
			t.Errorf("%s: state %q, want %q", callsign, states[callsign], want)
		}
	}
	if !typed["N123AB"] {
		t.Error("N123AB: no type-based callsign")
	}

	if got, err := tr.DecodeTranscript(ctx, "American one twenty three go around", ""); err != nil || got != "AAL123 GOA" {
		t.Errorf("go around: %q, %v; want AAL123 GOA", got, err)
	}
}

// An approach the aircraft expects can be given to it even when its runway
// isn't in use, as an approach a pilot asks for may not be.
func TestBuildAircraftContextExpectedApproachOffActiveRunways(t *testing.T) {
	state := &sim.UserState{}
	state.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{"TEST": {PrimaryTCP: "TEST"}}
	state.Airports = map[av.ICAOAirportCode]*av.Airport{"KHWV": {Approaches: map[string]*av.Approach{
		"I6":  {Type: av.ILSApproach, Runway: "6", FullName: "ILS Runway 6"},
		"V24": {Type: av.VisualApproach, Runway: "24", FullName: "Visual Runway 24"},
	}}}
	state.ArrivalRunways = []sim.ArrivalRunway{{Airport: "KHWV", Runway: "24"}}
	state.OnFrequency = map[av.ADSBCallsign]*sim.OnFrequencyAircraft{
		"N123AB": {ADSBCallsign: "N123AB", ControllerFrequency: "TEST", TypeOfFlight: av.FlightTypeArrival,
			AircraftType: "C172", ArrivalAirport: "KHWV", Approach: "ILS Runway 6"},
	}

	tr := NewTranscriber(nil)
	ctx := tr.BuildAircraftContext(state, "TEST")
	if got, err := tr.DecodeTranscript(ctx, "November one two three alpha bravo cleared ILS runway six approach", ""); err != nil ||
		got != "N123AB CI6" {
		t.Errorf("clearance: %q, %v; want N123AB CI6", got, err)
	}
}
