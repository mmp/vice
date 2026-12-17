// speech/stt/approach_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"testing"
)

// Once "visual" is heard, the words name a visual approach and no other:
// here the expected ILS is ruled out, and both visual runways fit "one
// zero", so the pilot asks for the approach again.
func TestVisualHeardRulesOutOtherApproaches(t *testing.T) {
	t.Parallel()

	aircraft := map[string]Aircraft{
		"Southwest 818": {
			Callsign:            "SWA818",
			State:               "arrival",
			AssignedApproach:    "ILS Y Runway 10R",
			CandidateApproaches: map[string]string{"ILS Y Runway 10R": "I0R", "RNAV Y Runway 10L": "RY0L"},
			CandidateVisualApproaches: map[string]string{
				"visual approach runway one zero left":  "10L",
				"visual approach runway one zero right": "10R",
			},
		},
	}
	result, err := NewTranscriber(nil).DecodeTranscript(aircraft, "Southwest 818 expect the visual approach runway one zero", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "SWA818 SAYAGAIN/APPROACH"; result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

func TestVisualApproachSTTPatterns(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
	}{
		{
			name: "cleared visual approach produces CVA",
			tokens: []Token{
				{Text: "cleared", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "13", Type: TokenNumber, Value: 13},
				{Text: "left", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway one three left":          "13L",
					"visual approach runway one three left": "13L",
					"visual one three left":                 "13L",
				},
			},
			expected: []string{"CVA13L"},
		},
		{
			name: "cleared visual without runway keyword",
			tokens: []Token{
				{Text: "cleared", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "26", Type: TokenNumber, Value: 26},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway two six":          "26",
					"visual approach runway two six": "26",
					"visual two six":                 "26",
				},
			},
			expected: []string{"CVA26"},
		},
		{
			name: "expect visual approach produces EVA not charted visual",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "22", Type: TokenNumber, Value: 22},
				{Text: "left", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateApproaches: map[string]string{
					"Visual belmont Runway 22L": "VB2L", // charted visual — should NOT match
					"ILS Runway 22L":            "I22L",
				},
				CandidateVisualApproaches: map[string]string{
					"visual runway two two left":          "22L",
					"visual approach runway two two left": "22L",
					"visual two two left":                 "22L",
				},
			},
			expected: []string{"EVA22L"},
		},
		{
			name: "expect visual approach without left/right",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "31", Type: TokenNumber, Value: 31},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway three one":          "31",
					"visual approach runway three one": "31",
					"visual three one":                 "31",
				},
			},
			expected: []string{"EVA31"},
		},
		{
			name: "vectors visual approach produces EVA",
			tokens: []Token{
				{Text: "vectors", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "31", Type: TokenNumber, Value: 31},
				{Text: "right", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway three one right":          "31R",
					"visual approach runway three one right": "31R",
					"visual three one right":                 "31R",
				},
			},
			expected: []string{"EVA31R"},
		},
		{
			name: "vectors for the visual approach",
			tokens: []Token{
				{Text: "vectors", Type: TokenWord},
				{Text: "for", Type: TokenWord},
				{Text: "the", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "4", Type: TokenNumber, Value: 4},
				{Text: "right", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway four right":          "4R",
					"visual approach runway four right": "4R",
					"visual four right":                 "4R",
				},
			},
			expected: []string{"EVA4R"},
		},
		{
			name: "visual approach rejects inactive runway",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "31", Type: TokenNumber, Value: 31},
				{Text: "right", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway two two left":          "22L",
					"visual approach runway two two left": "22L",
					"visual two two left":                 "22L",
				},
			},
			expected: []string{"SAYAGAIN/APPROACH"},
		},
		{
			name: "visual approach LAHSO",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "22", Type: TokenNumber, Value: 22},
				{Text: "left", Type: TokenWord},
				{Text: "land", Type: TokenWord},
				{Text: "hold", Type: TokenWord},
				{Text: "short", Type: TokenWord},
				{Text: "26", Type: TokenNumber, Value: 26},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway two two left":          "22L",
					"visual approach runway two two left": "22L",
					"visual two two left":                 "22L",
				},
				LAHSORunways: []string{"26"},
			},
			expected: []string{"EVA22L/LAHSO26"},
		},
		{
			// "expect Mount Vernon visual runway one" — the charted visual
			// approach name precedes "visual", so this must match the
			// charted-visual code (MTV) via the {approach} parser, not be
			// stolen by the priority-17 {visual_approach} pattern.
			name: "expect named charted visual emits charted code",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "Mount", Type: TokenWord},
				{Text: "Vernon", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "1", Type: TokenNumber, Value: 1},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateApproaches: map[string]string{
					"Mount Vernon Visual Runway 1": "MTV",
				},
				CandidateVisualApproaches: map[string]string{
					"visual runway one":          "1",
					"visual approach runway one": "1",
					"visual one":                 "1",
				},
			},
			expected: []string{"EMTV"},
		},
		{
			name: "cleared named charted visual emits charted code",
			tokens: []Token{
				{Text: "cleared", Type: TokenWord},
				{Text: "Mount", Type: TokenWord},
				{Text: "Vernon", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "1", Type: TokenNumber, Value: 1},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateApproaches: map[string]string{
					"Mount Vernon Visual Runway 1": "MTV",
				},
				CandidateVisualApproaches: map[string]string{
					"visual runway one":          "1",
					"visual approach runway one": "1",
					"visual one":                 "1",
				},
			},
			expected: []string{"CMTV"},
		},
		{
			name: "vectors named charted visual emits charted code",
			tokens: []Token{
				{Text: "vectors", Type: TokenWord},
				{Text: "Mount", Type: TokenWord},
				{Text: "Vernon", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "1", Type: TokenNumber, Value: 1},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateApproaches: map[string]string{
					"Mount Vernon Visual Runway 1": "MTV",
				},
				CandidateVisualApproaches: map[string]string{
					"visual runway one":          "1",
					"visual approach runway one": "1",
					"visual one":                 "1",
				},
			},
			expected: []string{"EMTV"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands, _ := ParseCommands(tt.tokens, tt.ac)
			if len(commands) != len(tt.expected) {
				t.Errorf("ParseCommands() got %v, want %v", commands, tt.expected)
				return
			}
			for i := range commands {
				if commands[i] != tt.expected[i] {
					t.Errorf("ParseCommands()[%d] = %q, want %q", i, commands[i], tt.expected[i])
				}
			}
		})
	}
}

// TestVisualApproachToAirport checks the visual approach with no runway
// said, which is the form at an airport without an operating tower
// (7110.65 7-4-2 and 7-4-3c4). A runway said but not understood is not
// taken for no runway.
func TestVisualApproachToAirport(t *testing.T) {
	t.Parallel()

	aircraft := map[string]Aircraft{
		"November 12345": {
			Callsign: "N12345",
			State:    "arrival",
			Altitude: 6000,
			Fixes:    map[string]string{"meriden": "KMMK"},
			CandidateVisualApproaches: map[string]string{
				"visual approach runway two zero": "20",
			},
		},
	}
	tests := []struct {
		transcript, expected string
	}{
		{"November 12345 expect visual approach", "N12345 EVA"},
		{"November 12345 expect the visual approach into meriden", "N12345 EVA"},
		{"November 12345 turn left heading two four zero vector for visual approach to meriden", "N12345 L240 EVA"},
		{"November 12345 vectors for the visual approach descend and maintain three thousand", "N12345 EVA D30"},
		{"November 12345 cleared visual approach to meriden", "N12345 CVA"},
		{"November 12345 cleared visual approach into the meriden airport", "N12345 CVA"},
		{"November 12345 cleared visual approach", "N12345 CVA"},
		{"November 12345 cleared visual approach maintain three thousand", "N12345 CVA A30"},
		{"November 12345 expect visual approach runway two zero", "N12345 EVA20"},
	}
	provider := NewTranscriber(nil)
	for _, tt := range tests {
		if result, _ := provider.DecodeTranscript(aircraft, tt.transcript, ""); result != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, result, tt.expected)
		}
	}
}

// TestApproachFixInjection tests that when an aircraft is told to expect an approach,
// the fixes from that approach become available for subsequent commands.
func TestApproachFixInjection(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "expect approach then direct to approach fix",
			transcript: "Delta 123 expect I L S runway two two left direct rosly",
			aircraft: map[string]Aircraft{
				"Delta 123": {
					Callsign: "DAL123",
					State:    "arrival",
					Fixes:    map[string]string{}, // ROSLY not in aircraft's route
					CandidateApproaches: map[string]string{
						"ILS Runway 22L": "I22L",
					},
					ApproachFixes: map[string]map[string]string{
						"I22L": {
							"rosly": "ROSLY",
							"torby": "TORBY",
						},
					},
				},
			},
			expected: "DAL123 EI22L DROSLY",
		},
		{
			name:       "expect approach with LAHSO then direct to approach fix",
			transcript: "United 456 vectors ILS runway two eight center land hold short two two direct MERIT",
			aircraft: map[string]Aircraft{
				"United 456": {
					Callsign: "UAL456",
					State:    "arrival",
					Fixes:    map[string]string{}, // MERIT not in route
					CandidateApproaches: map[string]string{
						"ILS Runway 28C": "I28C",
					},
					ApproachFixes: map[string]map[string]string{
						"I28C": {
							"merit": "MERIT",
							"camrn": "CAMRN",
						},
					},
					LAHSORunways: []string{"22"},
				},
			},
			expected: "UAL456 EI28C/LAHSO22 DMERIT",
		},
		{
			name:       "approach fix does not override existing aircraft fix",
			transcript: "Southwest 789 expect RNAV runway three six direct merit",
			aircraft: map[string]Aircraft{
				"Southwest 789": {
					Callsign: "SWA789",
					State:    "arrival",
					Fixes: map[string]string{
						"merit": "MRIT1", // Aircraft already has MERIT in route (different code)
					},
					CandidateApproaches: map[string]string{
						"RNAV Runway 36": "R36",
					},
					ApproachFixes: map[string]map[string]string{
						"R36": {
							"merit": "MERIT", // Approach also has a fix spelled "merit"
						},
					},
				},
			},
			expected: "SWA789 ER36 DMRIT1", // Should use the original aircraft's fix, not the approach's
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestAssignedApproachPreference tests that when an aircraft has an assigned approach,
// approach clearances prefer matching that approach when the direction is ambiguous.
func TestAssignedApproachPreference(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "garbled direction prefers assigned approach",
			transcript: "JetBlue 1695 at Bunker cleared I L S runway one zero at approach",
			aircraft: map[string]Aircraft{
				"JetBlue 6095": {
					Callsign: "JBU6095",
					State:    "arrival",
					Fixes: map[string]string{
						"bunker": "BUNKR",
					},
					CandidateApproaches: map[string]string{
						"ILS Runway 10L": "I0L",
						"ILS Runway 10R": "I0R",
					},
					AssignedApproach: "ILS Runway 10R", // Expecting 10 Right
				},
			},
			expected: "JBU6095 ABUNKR/CI0R", // Should match 10R, not 10L
		},
		{
			name:       "explicit direction overrides assigned approach",
			transcript: "Delta 456 cleared ILS runway two eight left approach",
			aircraft: map[string]Aircraft{
				"Delta 456": {
					Callsign: "DAL456",
					State:    "arrival",
					CandidateApproaches: map[string]string{
						"ILS Runway 28L": "I28L",
						"ILS Runway 28C": "I28C",
						"ILS Runway 28R": "I28R",
					},
					AssignedApproach: "ILS Runway 28C", // Expected center, but pilot said left
				},
			},
			expected: "DAL456 CI28L", // Should match what was actually said (left)
		},
		{
			name:       "no assigned approach uses alphabetical tiebreaker",
			transcript: "United 789 cleared ILS runway three six approach",
			aircraft: map[string]Aircraft{
				"United 789": {
					Callsign: "UAL789",
					State:    "arrival",
					CandidateApproaches: map[string]string{
						"ILS Runway 36L": "I36L",
						"ILS Runway 36R": "I36R",
					},
					AssignedApproach: "", // No assigned approach
				},
			},
			expected: "UAL789 CI36L", // Alphabetically earlier (L < R)
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestApproachTypeNames checks that each kind of approach a scenario names
// is the one picked when the controller says its name, among the other
// approaches to its runway at the airport.
func TestApproachTypeNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		approaches map[string]string
		expected   string
	}{
		{
			name:       "LDA as one word",
			transcript: "Delta 123 HCF approach expect LDA runway two six left approach",
			approaches: map[string]string{"LDA Runway 26L": "L6L", "RNAV Runway 26L": "R6L"},
			expected:   "DAL123 EL6L",
		},
		{
			name:       "LDA clearance",
			transcript: "Delta 123 cleared LDA runway two six left approach",
			approaches: map[string]string{"LDA Runway 26L": "L6L", "RNAV Runway 26L": "R6L"},
			expected:   "DAL123 CL6L",
		},
		{
			name:       "LDA spelled out",
			transcript: "Delta 123 expect L D A runway two six left approach",
			approaches: map[string]string{"LDA Runway 26L": "L6L", "RNAV Runway 26L": "R6L"},
			expected:   "DAL123 EL6L",
		},
		{
			name:       "VOR is not the word for",
			transcript: "Delta 123 expect VOR runway one zero left approach",
			approaches: map[string]string{"VOR Runway 10L": "V0L", "ILS Runway 10L": "I0L", "RNAV Y Runway 10L": "RY0L"},
			expected:   "DAL123 EV0L",
		},
		{
			name:       "localizer rather than the ILS",
			transcript: "Delta 123 cleared localizer runway one approach",
			approaches: map[string]string{"Localizer Runway 1": "L1", "ILS Runway 1": "I1"},
			expected:   "DAL123 CL1",
		},
		{
			name:       "localizer variant",
			transcript: "Delta 123 expect localizer zulu runway two two approach",
			approaches: map[string]string{"Localizer Z Runway 22": "LZ22", "ILS Z Runway 22": "IZ22", "RNAV Y Runway 22": "RY22"},
			expected:   "DAL123 ELZ22",
		},
		{
			name:       "GLS spelled out",
			transcript: "Delta 123 expect G L S runway two eight right approach",
			approaches: map[string]string{"GLS Runway 28R": "G8R", "ILS Runway 28R": "I8R"},
			expected:   "DAL123 EG8R",
		},
		{
			name:       "GLS as one word",
			transcript: "Delta 123 expect GLS runway two eight right approach",
			approaches: map[string]string{"GLS Runway 28R": "G8R", "ILS Runway 28R": "I8R"},
			expected:   "DAL123 EG8R",
		},
		{
			name:       "RNP qualifier",
			transcript: "Delta 123 expect RNAV RNP runway four approach",
			approaches: map[string]string{"RNAV RNP Runway 4": "RNP4", "RNAV Runway 4": "R4"},
			expected:   "DAL123 ERNP4",
		},
		{
			name:       "runway is not a qualifier",
			transcript: "Delta 123 expect RNAV runway four approach",
			approaches: map[string]string{"RNAV RNP Runway 4": "RNP4", "RNAV Runway 4": "R4"},
			expected:   "DAL123 ER4",
		},
		{
			name:       "qualifier after the type",
			transcript: "Delta 123 expect localizer DME echo runway one five approach",
			approaches: map[string]string{"Localizer DME Echo Runway 15": "LDE", "Localizer DME Runway 15": "L15"},
			expected:   "DAL123 ELDE",
		},
		{
			name:       "RNAV visual",
			transcript: "Delta 123 expect RNAV visual runway eight right approach",
			approaches: map[string]string{"RNAV Visual Runway 8 Right": "RV8R", "RNAV Runway 8R": "R8R"},
			expected:   "DAL123 ERV8R",
		},
		{
			name:       "unqualified name over a qualified one",
			transcript: "Delta 123 expect ILS runway three two approach",
			approaches: map[string]string{"High ILS Runway 32": "HI2", "ILS Runway 32": "I32"},
			expected:   "DAL123 EI32",
		},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			aircraft := map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival", Altitude: 6000, CandidateApproaches: tt.approaches},
			}
			result, err := provider.DecodeTranscript(aircraft, tt.transcript, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestApproachKindAlone checks that an approach named by its kind alone is
// the expected one when other approaches share the kind, and that the
// command then leaves the approach to the expected one.
func TestApproachKindAlone(t *testing.T) {
	t.Parallel()

	approaches := map[string]string{"ILS Runway 24R": "I4R", "ILS Runway 25L": "I5L", "RNAV Y Runway 24R": "RY4R"}
	expecting := Aircraft{Altitude: 6000, State: "arrival", CandidateApproaches: approaches,
		AssignedApproach: "ILS Runway 24R", Fixes: map[string]string{"circus": "CRCUS"}}
	for _, tt := range []struct{ words, expected string }{
		{"cleared ils approach", "C"},
		{"cleared straight in ils approach", "CSI"},
		{"at circus cleared ils approach", "ACRCUS/C"},
		{"expect the ils approach", "EI4R"},
		{"cleared rnav approach", "CRY4R"},
		{"cleared ils runway two five left approach", "CI5L"},
	} {
		if got := decodeFor(expecting, tt.words); got != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.words, got, tt.expected)
		}
	}
}

// A runway said alone assigns it; said with the words of an approach
// instruction, it is that approach's runway.
func TestArrivalRunway(t *testing.T) {
	t.Parallel()

	aircraft := map[string]Aircraft{
		"Southwest 28 67": {
			Callsign: "SWA2867",
			State:    "arrival",
			STAR:     "SILCN3",
			Altitude: 12000,
			Fixes:    map[string]string{"silicon": "SILCN"},
			CandidateApproaches: map[string]string{
				"ILS Runway 30L": "I0L", "RNAV Z Runway 30L": "RZ0L", "ILS Runway 30R": "I0R",
			},
			CandidateVisualApproaches: map[string]string{
				"visual approach runway three zero left":  "30L",
				"visual approach runway three zero right": "30R",
			},
		},
	}
	tests := []struct {
		name, transcript, expected string
	}{
		{"runway alone", "Southwest 28 67 norcal approach roger runway three zero left", "SWA2867 RWY30L"},
		{"runway and a descent", "Southwest 28 67 runway three zero right descend and maintain one zero thousand", "SWA2867 RWY30R D100"},
		{"after expect", "Southwest 28 67 expect runway three zero left", "SWA2867 EI0L"},
		{"after an approach kind", "Southwest 28 67 ILS runway three zero left", "SWA2867 EI0L"},
		{"visual approach to the runway", "Southwest 28 67 expect the visual approach to runway three zero left", "SWA2867 EVA30L"},
		{"the runway's localizer", "Southwest 28 67 turn left heading three two zero intercept the runway three zero left localizer",
			"SWA2867 L320 I"},
		{"the side must fit", "Southwest 28 67 runway three zero", "SWA2867 AGAIN"},
		{"a runway not in use", "Southwest 28 67 runway two eight left", "SWA2867 AGAIN"},
		{"descend via with the runway", "Southwest 28 67 descend via the silicon three arrival runway three zero left",
			"SWA2867 DVS/R30L"},
		{"cleared to land", "Southwest 28 67 runway three zero left cleared to land", "SWA2867 AGAIN"},
		{"traffic's runway", "Southwest 28 67 traffic twelve o'clock five miles departing runway three zero left",
			"SWA2867 TRAFFIC/12/5/UNK"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := NewTranscriber(nil).DecodeTranscript(aircraft, tt.transcript, "")
			if err != nil {
				t.Fatal(err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestRunwayDesignators(t *testing.T) {
	t.Parallel()

	aircraft := map[string]Aircraft{"Delta 123": {
		Callsign: "DAL123", State: "arrival",
		CandidateVisualApproaches: map[string]string{
			"visual runway four": "4", "visual runway four water": "4W",
			"visual runway northeast": "NE", "visual runway west": "W",
			"visual runway zero seven one": "071", "visual runway seven": "7",
			"visual runway four stol": "4S",
		},
		CandidateApproaches: map[string]string{"RNAV Runway 4W": "R4W", "RNAV Runway 4": "R4"},
		LAHSORunways:        []string{"SE"},
	}}
	for transcript, want := range map[string]string{
		"runway four water":     "RWY4W",
		"runway 4W":             "RWY4W",
		"runway west":           "RWYW",
		"runway zero seven one": "RWY071",
		"runway four stol":      "RWY4S",
		"expect the visual approach runway north east":                   "EVANE",
		"expect the rnav runway four water approach":                     "ER4W",
		"expect visual runway four water hold short of runway northwest": "EVA4W/LAHSONW",
		"cleared approach runway northeast":                              "CRWYNE",
		"descend via the arrival runway four water transition":           "DVS/R4W",
	} {
		got, err := NewTranscriber(nil).DecodeTranscript(aircraft, "Delta 123 "+transcript, "")
		if err != nil || got != "DAL123 "+want {
			t.Errorf("%q: got %q, %v; want DAL123 %s", transcript, got, err, want)
		}
	}
}
