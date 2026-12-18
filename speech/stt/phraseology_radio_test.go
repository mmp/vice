// speech/stt/phraseology_radio_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"strings"
	"testing"
)

func TestATISInformation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "atis acknowledgment",
			transcript: "Delta 200 Boston Approach information Bravo is current",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival"},
			},
			expected: "DAL200 ATIS/B",
		},
		{
			// Regression: the leading "at" of the "at {fix} cleared {approach}"
			// (and "at {fix} {speed}") handlers fuzzy-matched the word "ATIS",
			// letting those handlers hijack the "ATIS information Mike is current"
			// phrase whenever a following word collided with a route fix. Here the
			// fix "MYNEE" collides with the spoken "Mike", so the whole ATIS phrase
			// was consumed into a phantom "AMYNEE/..." command and the ATIS
			// acknowledgment was lost. "atis" must not match "at".
			name:       "atis phrase not hijacked by at-fix when a word collides with a fix",
			transcript: "Spirit Winds Fifty Nine Twenty Six Norcal Approach ATIS Information Mike is current the Oakland Altimator Three Zero Zero Six expect ILS runway three zero approach",
			aircraft: map[string]Aircraft{
				"Spirit Wings Fifty Nine Twenty Six": {
					Callsign: "NKS5926",
					State:    "arrival",
					Fixes:    map[string]string{"Mike": "MYNEE"},
					CandidateApproaches: map[string]string{
						"ILS Runway 30": "I30",
					},
					ApproachFixes: map[string]map[string]string{"I30": {"Mynee": "MYNEE"}},
				},
			},
			expected: "NKS5926 ATIS/M EI30",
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

func TestSayAgainCommands(t *testing.T) {
	t.Parallel()

	// Tests for SAYAGAIN commands - generated when STT recognizes command keywords
	// but fails to extract the associated value (e.g., garbled heading/altitude)
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "garbled heading after valid command",
			transcript: "American 123 descend and maintain five thousand fly heading blark bling",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", Altitude: 10000, State: "arrival"},
			},
			expected: "AAL123 D50 SAYAGAIN/HEADING",
		},
		{
			name:       "garbled altitude after callsign",
			transcript: "Delta 456 climb and maintain mumble jumble",
			aircraft: map[string]Aircraft{
				"Delta 456": {Callsign: "DAL456", Altitude: 5000, State: "departure"},
			},
			expected: "DAL456 SAYAGAIN/ALTITUDE",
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

func TestTransponderCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "squawk code",
			transcript: "Southwest 900 squawk one two zero zero",
			aircraft: map[string]Aircraft{
				"Southwest 900": {Callsign: "SWA900", State: "departure"},
			},
			expected: "SWA900 SQ1200",
		},
		{
			name:       "ident",
			transcript: "Spirit 111 ident",
			aircraft: map[string]Aircraft{
				"Spirit 111": {Callsign: "NKS111", State: "vfr flight following"},
			},
			expected: "NKS111 ID",
		},
		{
			name:       "squawk altitude",
			transcript: "Delta 222 squawk altitude",
			aircraft: map[string]Aircraft{
				"Delta 222": {Callsign: "DAL222", State: "departure"},
			},
			expected: "DAL222 SQA",
		},
		{
			name:       "transponder on",
			transcript: "Delta 222 transponder on",
			aircraft: map[string]Aircraft{
				"Delta 222": {Callsign: "DAL222", State: "departure"},
			},
			expected: "DAL222 SQON",
		},
		{
			name:       "squawk normal",
			transcript: "Delta 222 squawk normal",
			aircraft: map[string]Aircraft{
				"Delta 222": {Callsign: "DAL222", State: "departure"},
			},
			expected: "DAL222 SQON",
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

func TestHandoffCommands(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "contact tower",
			transcript: "American 222 contact tower",
			aircraft: map[string]Aircraft{
				"American 222": {Callsign: "AAL222", State: "on approach"},
			},
			expected: "AAL222 TO",
		},
		{
			name:       "frequency change with frequency",
			transcript: "Delta 500 contact Los Angeles Center one three two point four",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight"},
			},
			expected: "DAL500 FC",
		},
		{
			name:       "frequency change before the handoff",
			transcript: "Delta 500 contact Los Angeles Center one three two point four",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight", TrackedByUser: true},
			},
			expected: "",
		},
		{
			name:       "cleared for the approach and not handed off",
			transcript: "American 222 contact approach",
			aircraft: map[string]Aircraft{
				"American 222": {Callsign: "AAL222", State: "cleared approach", TrackedByUser: true},
			},
			expected: "AAL222 FC",
		},
		{
			name:       "facility and sign-off",
			transcript: "Delta 500 Boston Center good day",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight"},
			},
			expected: "DAL500 FC",
		},
		{
			name:       "facility and sign-off before the handoff",
			transcript: "Delta 500 Boston Center good day",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight", TrackedByUser: true},
			},
			expected: "",
		},
		{
			name:       "facility and greeting",
			transcript: "Delta 500 Boston Center good evening",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight"},
			},
			expected: "",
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

func TestDisregardHandling(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "disregard cancels previous",
			transcript: "American 100 turn left no disregard turn right heading two seven zero",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "AAL100 R270",
		},
		// Correction with command type preservation tests
		{
			name:       "correction preserves heading context",
			transcript: "American 100 fly heading two seven zero correction two niner zero join localizer",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "AAL100 H290 I",
		},
		{
			name:       "correction preserves speed context",
			transcript: "American 100 reduce speed to two one zero correction one niner zero then descend and maintain four thousand",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival", Altitude: 5000},
			},
			expected: "AAL100 S190 TD40",
		},
		{
			name:       "correction preserves altitude context",
			transcript: "American 100 descend and maintain five thousand correction four thousand speed two one zero",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival", Altitude: 6000},
			},
			expected: "AAL100 D40 S210",
		},
		{
			name:       "correction with turn left keeps the turn direction",
			transcript: "American 100 turn left heading one eight zero correction two zero zero speed one eight zero",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "AAL100 L200 S180",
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

func TestNegativeThatWasForFullParse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "negative that was for with new command",
			transcript: "Negative that was for United 123. United 123, turn left heading 270",
			aircraft: map[string]Aircraft{
				"Delta 456":  {Callsign: "DAL456", State: "arrival"},
				"United 123": {Callsign: "UAL123", State: "arrival"},
			},
			expected: "UAL123 CORRECTION L270",
		},
		{
			name:       "no that was for with altitude",
			transcript: "No that was for Southwest 221. Southwest 221, descend and maintain 8000",
			aircraft: map[string]Aircraft{
				"American 789":  {Callsign: "AAL789", Altitude: 12000, State: "arrival"},
				"Southwest 221": {Callsign: "SWA221", Altitude: 12000, State: "arrival"},
			},
			expected: "SWA221 CORRECTION D80",
		},
		{
			name:       "negative was for (shorter form)",
			transcript: "Negative was for Delta 88. Delta 88, climb and maintain niner thousand",
			aircraft: map[string]Aircraft{
				"JetBlue 100": {Callsign: "JBU100", Altitude: 5000, State: "departure"},
				"Delta 88":    {Callsign: "DAL88", Altitude: 3000, State: "departure"},
			},
			expected: "DAL88 CORRECTION C90",
		},
		{
			name:       "negative that was for with multiple commands",
			transcript: "Negative that was for Frontier 900. Frontier 900, turn right heading 180, descend and maintain 6000",
			aircraft: map[string]Aircraft{
				"United 452":   {Callsign: "UAL452", Altitude: 10000, State: "arrival"},
				"Frontier 900": {Callsign: "FFT900", Altitude: 10000, State: "arrival"},
			},
			expected: "FFT900 CORRECTION R180 D60",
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

func TestNegativeWithoutCallsign(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "negative heading",
			transcript: "negative heading 320",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", State: "arrival", LastAddressed: true},
			},
			expected: "UAL123 CORRECTION H320",
		},
		{
			name:       "negative descend and maintain",
			transcript: "negative descend and maintain 4000",
			aircraft: map[string]Aircraft{
				"Delta 456": {Callsign: "DAL456", Altitude: 10000, State: "arrival", LastAddressed: true},
			},
			expected: "DAL456 CORRECTION D40",
		},
		{
			name:       "negative multiple commands",
			transcript: "negative fly heading 320 descend and maintain 4000",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", Altitude: 10000, State: "arrival", LastAddressed: true},
			},
			expected: "UAL123 CORRECTION H320 D40",
		},
		{
			name:       "bare negative not actionable",
			transcript: "negative",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", State: "arrival"},
			},
			expected: "",
		},
		{
			name:       "negative roger not actionable",
			transcript: "negative roger",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", State: "arrival"},
			},
			expected: "",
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

// TestInquiriesAndInformation covers questions that the pilot answers and
// information that asks nothing of them, and headings flown until the pilot
// can go direct.
func TestInquiriesAndInformation(t *testing.T) {
	t.Parallel()

	ac := map[string]Aircraft{
		"American 870": {
			Callsign:            "AAL870",
			Altitude:            11000,
			State:               "arrival",
			STAR:                "CAMRN4",
			Fixes:               map[string]string{"camrn": "CAMRN", "Sky Harbor": "KPHX", "Phoenix": "KPHX"},
			CandidateApproaches: map[string]string{"ILS Runway 22 Left": "I2L"},
			AssignedApproach:    "ILS Runway 22 Left",
		},
		"Delta 123": {
			Callsign: "DAL123",
			Altitude: 4000,
			State:    "departure",
			SID:      "SKORR5",
			Fixes:    map[string]string{"skorr": "SKORR", "wavey": "WAVEY", "beads": "BEADS"},
		},
	}
	tests := []struct {
		name, transcript, expected string
	}{
		{"are you with me", "American 870 are you with me", "AAL870 UP"},
		{"you with me", "American 870 you with me", "AAL870 UP"},
		{"you up", "American 870 you up", "AAL870 UP"},
		{"are you there", "American 870 are you there", "AAL870 UP"},
		{"words between are not the question", "American 870 are you doing there", "AAL870 AGAIN"},
		{"heading when able direct", "Delta 123 turn left heading one five zero when able proceed direct beads", "DAL123 L150/DBEADS"},
		{"when able turn direct", "Delta 123 turn right heading three zero zero when able turn left direct wavey", "DAL123 R300/LDWAVEY"},
		{"fly heading when able direct", "Delta 123 fly heading two seven zero when able direct skorr", "DAL123 H270/DSKORR"},
		{"when able without a heading", "Delta 123 when able proceed direct beads", "DAL123 DBEADS"},
		{"landing direction", "American 870 descend via the camrn four arrival kennedy landing south kennedy altimeter three zero zero six",
			"AAL870 DVS/LS"},
		{"runway transition", "American 870 descend via the camrn four arrival runway two two left transition", "AAL870 DVS/R22L"},
		{"runway transition with an exception", "American 870 descend via the camrn four arrival runway two two left transition except maintain one zero thousand",
			"AAL870 DVS/A100/R22L"},
		{"landing direction without a descend via", "American 870 descend and maintain one zero thousand kennedy landing south", "AAL870 D100"},
		{"landing direction alone", "American 870 landing north", ""},
		{"traffic no factor", "American 870 traffic no factor", "AAL870 TRAFFIC/NOMORE"},
		{"traffic no factor before an instruction", "American 870 traffic no factor descend and maintain four thousand", "AAL870 TRAFFIC/NOMORE D40"},
		{"traffic no longer observed", "American 870 traffic no longer observed", "AAL870 TRAFFIC/NOMORE"},
		// A value to say again does not get the "then" of the instruction
		// it stands for: a descent from 11,000 to 12,000 fails its check.
		{"say again after then", "American 870 reduce speed to two one zero then descend and maintain one two thousand",
			"AAL870 S210 SAYAGAIN/ALTITUDE"},
		{"garbled no factor", "American 870 you'll be climbing above that traffic there'll be no vector", ""},
		{"clock traffic no longer observed", "American 870 two o'clock traffic no longer observed", "AAL870 TRAFFIC/NOMORE"},
		{"in sight follow-up", "American 870 do you have it in sight", "AAL870 TRAFFIC"},
		{"in sight follow-up without do you", "American 870 have him in sight", "AAL870 TRAFFIC"},
		{"follow that traffic", "American 870 follow that traffic", "AAL870 TRAFFIC"},
		{"advise field in sight", "American 870 advise when you have the field in sight", "AAL870 AP"},
		{"advise airport in sight", "American 870 advise when you have the airport in sight", "AAL870 AP"},
		{"advise field in sight with position", "American 870 advise when you have the field in sight at your ten o'clock and one seven miles", "AAL870 AP/10/17"},
		{"expect higher", "American 870 expect higher in five miles", "AAL870 ROGER"},
		{"will give you higher", "American 870 will give you higher in about five miles", "AAL870 ROGER"},
		{"have lower for you", "American 870 i'll have lower for you in two minutes", "AAL870 ROGER"},
		{"say flight level", "American 870 say flight level", "AAL870 SA"},
		{"after a fix direct", "American 870 after camrn proceed direct sky harbor", "AAL870 DCAMRN/DKPHX"},
		{"squawk VFR", "American 870 squawk VFR", "AAL870 SQ1200"},
		{"radar service terminated squawk VFR", "American 870 radar service terminated squawk VFR frequency change approved", "AAL870 RST"},
		{"radar service terminated squawk 1200", "American 870 radar service terminated squawk one two zero zero", "AAL870 RST"},
		{"resume appropriate VFR altitudes", "American 870 resume appropriate VFR altitudes", "AAL870 VFR/A"},
		{"expect lower", "American 870 expect lower in two minutes", "AAL870 ROGER"},
		{"expect lower after an instruction", "American 870 descend and maintain one zero thousand expect lower in one zero miles", "AAL870 D100"},
		{"say approach request", "American 870 say approach request", "AAL870 SAYAPP"},
		{"say aircraft type", "American 870 say aircraft type", "AAL870 SAC"},
		{"say type aircraft", "American 870 say type aircraft", "AAL870 SAC"},
		{"say type of aircraft", "American 870 say type of aircraft", "AAL870 SAC"},
		{"say your type", "American 870 say your type", "AAL870 SAC"},
		{"what type aircraft", "American 870 what type aircraft are you", "AAL870 SAC"},
		{"what is your aircraft type", "American 870 what is your aircraft type", "AAL870 SAC"},
		{"what's your aircraft type", "American 870 what's your aircraft type", "AAL870 SAC"},
		{"say type after an instruction", "American 870 descend and maintain one zero thousand say type aircraft", "AAL870 D100 SAC"},
		{"say altitude is not say type", "American 870 say altitude", "AAL870 SA"},
		{"report established", "American 870 report established", "AAL870 REPEST"},
		{"report established on the localizer", "American 870 report established on the localizer", "AAL870 REPEST"},
		{"report airport name in sight with position", "American 870 report Sky Harbor in sight ten o'clock one two miles", "AAL870 AP/10/12"},
		{"airport name position report in sight", "American 870 Phoenix Sky Harbor ten o'clock twelve miles report in sight", "AAL870 AP/10/12"},
		{"advise airport name in sight", "American 870 advise when you have Sky Harbor in sight", "AAL870 AP"},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result, _ := provider.DecodeTranscript(ac, tt.transcript, ""); result != tt.expected {
				t.Errorf("%q: got %q, want %q", tt.transcript, result, tt.expected)
			}
		})
	}
}

func TestAirportAdvisorySTTPatterns(t *testing.T) {
	t.Parallel()

	provider := NewTranscriber(nil)

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "basic airport advisory",
			transcript: "American 123 airport twelve o'clock eight miles",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP/12/8",
		},
		{
			name:       "field advisory",
			transcript: "American 123 field eleven o'clock six miles",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP/11/6",
		},
		{
			name:       "natural airport advisory",
			transcript: "American 123 the airport is at your eleven o'clock eight miles",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP/11/8",
		},
		{
			name:       "airport name before o'clock position",
			transcript: "American 123 kennedy at your eleven o'clock eight miles",
			aircraft: map[string]Aircraft{
				"American 123": {
					Callsign: "AAL123",
					State:    "arrival",
					Altitude: 5000,
					Fixes:    map[string]string{"kennedy": "KJFK"},
				},
			},
			expected: "AAL123 AP/11/8",
		},
		{
			name:       "do you have the field in sight",
			transcript: "American 123 do you have the field in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "do you have the airport in sight",
			transcript: "American 123 do you have the airport in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "you have the field in sight (do garbled)",
			transcript: "American 123 you have the field in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "do you have the field (no in sight suffix)",
			transcript: "American 123 do you have the field",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "do you have the airport (no in sight suffix)",
			transcript: "American 123 do you have the airport",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "report the field in sight",
			transcript: "American 123 report the field in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "do you have the airport by name",
			transcript: "American 123 do you have kennedy in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000,
					Fixes: map[string]string{"kennedy": "KJFK"}},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "report the airport by name in sight",
			transcript: "American 123 report kennedy in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000,
					Fixes: map[string]string{"kennedy": "KJFK"}},
			},
			expected: "AAL123 AP",
		},
	}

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

func TestReportingPointSTTPatterns(t *testing.T) {
	t.Parallel()

	provider := NewTranscriber(nil)

	expecting := map[string]Aircraft{
		"American 123": {
			Callsign: "AAL123",
			State:    "arrival",
			Altitude: 5000,
			Fixes:    map[string]string{"kennedy": "KJFK", "san francisco": "KSFO"},
			ReportingPoints: map[string]string{
				"dumbarton":        "BRIDGE",
				"bridge":           "BRIDGE",
				"dumbarton bridge": "BRIDGE",
				"stadium":          "STADIUM",
				"san mateo bridge": "SMBRIDGE",
			},
		},
	}

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "reporting point advisory",
			transcript: "American 123 the dumbarton bridge is at your three o'clock three miles report in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/3/3/BRIDGE",
		},
		{
			name:       "short name",
			transcript: "American 123 the bridge is at your two o'clock five miles",
			aircraft:   expecting,
			expected:   "AAL123 RP/2/5/BRIDGE",
		},
		{
			name:       "garbled name",
			transcript: "American 123 the dumb barton bridge is at your three o'clock three miles report in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/3/3/BRIDGE",
		},
		{
			name:       "name restated in the report request",
			transcript: "American 123 dumbarton bridge three o'clock three miles report the bridge in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/3/3/BRIDGE",
		},
		{
			name:       "report in sight",
			transcript: "American 123 report the bridge in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/BRIDGE",
		},
		{
			name:       "in sight inquiry",
			transcript: "American 123 do you have the dumbarton bridge in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/BRIDGE",
		},
		{
			name:       "report another landmark in sight",
			transcript: "American 123 report the stadium in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/STADIUM",
		},
		{
			name:       "another landmark inquiry",
			transcript: "American 123 do you have the stadium in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/STADIUM",
		},
		{
			name:       "airport advisory while expecting a charted visual",
			transcript: "American 123 the airport is at your eleven o'clock eight miles",
			aircraft:   expecting,
			expected:   "AAL123 AP/11/8",
		},
		{
			name:       "named airport while expecting a charted visual",
			transcript: "American 123 kennedy at your eleven o'clock eight miles",
			aircraft:   expecting,
			expected:   "AAL123 AP/11/8",
		},
		{
			name:       "report the field in sight while expecting a charted visual",
			transcript: "American 123 report the field in sight",
			aircraft:   expecting,
			expected:   "AAL123 AP",
		},
		{
			// An exact airport name beats a landmark whose name resembles it.
			name:       "airport named like a landmark",
			transcript: "American 123 San Francisco at your eleven o'clock eight miles",
			aircraft:   expecting,
			expected:   "AAL123 AP/11/8",
		},
		{
			name:       "airport named like a landmark inquiry",
			transcript: "American 123 do you have San Francisco in sight",
			aircraft:   expecting,
			expected:   "AAL123 AP",
		},
		{
			name:       "report airport named like a landmark in sight",
			transcript: "American 123 report San Francisco in sight",
			aircraft:   expecting,
			expected:   "AAL123 AP",
		},
		{
			name:       "landmark named like an airport",
			transcript: "American 123 the San Mateo bridge is at your eleven o'clock eight miles",
			aircraft:   expecting,
			expected:   "AAL123 RP/11/8/SMBRIDGE",
		},
	}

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

	// Without an expected charted visual, there's nothing to call. Nor is a
	// landmark taken for the airport: "at" once matched the fix EDDYY
	// ("Eddie") in the named-airport pattern.
	notExpecting := map[string]Aircraft{
		"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000,
			Fixes: map[string]string{"eddie": "EDDYY"}},
	}
	for _, transcript := range []string{
		"American 123 the dumbarton bridge is at your three o'clock three miles report in sight",
		"American 123 cement plant is at your eleven o'clock seven miles report in sight",
		"American 123 report the bridge in sight",
	} {
		if result, err := provider.DecodeTranscript(notExpecting, transcript, ""); err != nil ||
			strings.Contains(result, "RP") || strings.Contains(result, "AP") {
			t.Errorf("%q: got %q (err %v), want no RP or AP command", transcript, result, err)
		}
	}
}

func TestCautionWakeTurbulenceSTTPatterns(t *testing.T) {
	t.Parallel()

	provider := NewTranscriber(nil)

	tests := []struct {
		name       string
		transcript string
		expected   string
	}{
		{
			name:       "wake advisory only",
			transcript: "American 123 caution wake turbulence following a heavy triple seven",
			expected:   "AAL123 CWT",
		},
		{
			name:       "wake advisory followed by altitude",
			transcript: "American 123 caution wake turbulence following a heavy triple seven descend and maintain two thousand",
			expected:   "AAL123 CWT D20",
		},
		{
			name:       "wake advisory followed by heading",
			transcript: "American 123 caution wake turbulence following an Airbus A320 turn left heading two seven zero",
			expected:   "AAL123 CWT L270",
		},
		{
			name:       "garbled following aircraft type still produces wake advisory",
			transcript: "American 123 caution wake turbulence following a seven seventy seven descend and maintain two thousand",
			expected:   "AAL123 CWT D20",
		},
	}

	aircraft := map[string]Aircraft{
		"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(aircraft, tt.transcript, "")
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

// TestAlertImmediately covers alerts that tell the pilot to act immediately
// (7110.65 2-1-6, 5-9-7), whose instructions are marked so.
func TestAlertImmediately(t *testing.T) {
	t.Parallel()

	aircraft := map[string]Aircraft{"American 100": {Callsign: "AAL100", State: "arrival", Altitude: 6000}}
	tests := []struct{ transcript, expected string }{
		{"traffic alert American 100 turn right immediately heading two seven zero climb and maintain eight thousand",
			"AAL100 IMMEDIATE R270 C80"},
		{"American 100 traffic alert advise you turn left heading one eight zero immediately", "AAL100 IMMEDIATE L180"},
		// "Immediately" without an alert is an ordinary instruction.
		{"American 100 turn left heading one eight zero immediately", "AAL100 L180"},
		{"correction American 100 traffic alert turn left heading one eight zero immediately", "AAL100 CORRECTION IMMEDIATE L180"},
	}
	provider := NewTranscriber(nil)
	for _, tt := range tests {
		if got, _ := provider.DecodeTranscript(aircraft, tt.transcript, ""); got != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, got, tt.expected)
		}
	}
}

// Test position identification detection
func TestPositionIdentification(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		transcript       string
		aircraft         map[string]Aircraft
		radioName        string
		expected         string
		expectPositionID bool
	}{
		{
			name:       "new york departure exact match",
			transcript: "Encore 208 New York departure",
			aircraft: map[string]Aircraft{
				"Encore 208": {Callsign: "WEN208", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "new york approach when radio is departure (interchangeable)",
			transcript: "Encore 208 New York approach",
			aircraft: map[string]Aircraft{
				"Encore 208": {Callsign: "WEN208", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "position ID with radar contact suffix",
			transcript: "Delta 100 New York departure radar contact",
			aircraft: map[string]Aircraft{
				"Delta 100": {Callsign: "DAL100", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "fuzzy facility match",
			transcript: "American 5936 neww york departure",
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "no position ID - actual command",
			transcript: "Encore 208 climb and maintain 8000",
			aircraft: map[string]Aircraft{
				"Encore 208": {Callsign: "WEN208", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "WEN208 C80",
			expectPositionID: false,
		},
		{
			name:       "position ID without radio name",
			transcript: "Encore 208 New York departure",
			aircraft: map[string]Aircraft{
				"Encore 208": {Callsign: "WEN208", State: "departure"},
			},
			radioName:        "", // No radio name - still detect position ID
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "radar contact in middle with commands after",
			transcript: "JetBlue 2655 New York departure radar contact direct BETTE",
			aircraft: map[string]Aircraft{
				"JetBlue 2655": {Callsign: "JBU2655", State: "departure", Fixes: map[string]string{"Betty": "BETTE"}},
			},
			radioName:        "New York Departure",
			expected:         "JBU2655 DBETTE",
			expectPositionID: false,
		},
		{
			name:       "position ID prefix followed by direct and climb commands",
			transcript: "JetBlue 25 New York departure proceed direct Wavy climb and maintain 12000",
			aircraft: map[string]Aircraft{
				"JetBlue 25": {Callsign: "JBU25", State: "departure", Fixes: map[string]string{"Wavey": "WAVEY"}},
			},
			radioName:        "New York Approach",
			expected:         "JBU25 DWAVEY C120",
			expectPositionID: false,
		},
		{
			name:       "roger only - no command",
			transcript: "Delta 88 roger",
			aircraft: map[string]Aircraft{
				"Delta 88": {Callsign: "DAL88", Altitude: 3000, State: "departure"},
			},
			radioName: "New York Departure",
			expected:  "",
		},
		{
			name:       "roger followed by command",
			transcript: "Delta 88 roger climb and maintain niner thousand",
			aircraft: map[string]Aircraft{
				"Delta 88": {Callsign: "DAL88", Altitude: 3000, State: "departure"},
			},
			radioName: "New York Departure",
			expected:  "DAL88 C90",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, tt.radioName)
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

func TestUncontrolledAirportCommands(t *testing.T) {
	t.Parallel()

	departure := map[string]Aircraft{
		"November one two three alpha bravo": {Callsign: "N123AB", State: "departure", Altitude: 120,
			Fixes: map[string]string{"Madison": "MAD"}},
	}
	onSID := map[string]Aircraft{
		"November one two three alpha bravo": {Callsign: "N123AB", State: "departure", Altitude: 120, SID: "PIKES3"},
	}
	arrival := map[string]Aircraft{
		"November one two three alpha bravo": {Callsign: "N123AB", State: "cleared approach", Altitude: 2500,
			TrackedByUser: true},
	}
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{"release", "november one two three alpha bravo released for departure", departure, "N123AB REL"},
		{"release void in minutes", "november one two three alpha bravo released for departure if not off in ten minutes advise new york approach of intentions within fifteen minutes",
			departure, "N123AB REL10"},
		{"release void at a time", "november one two three alpha bravo released for departure clearance void if not off by one four three five time now one four two five",
			departure, "N123AB REL1435Z"},
		{"release with departure instructions", "november one two three alpha bravo released for departure void if not off in ten minutes on departure fly heading one two zero climb and maintain three thousand",
			departure, "N123AB REL10 H120 C30"},
		{"release with a direct", "november one two three alpha bravo released for departure on departure direct madison",
			departure, "N123AB REL DMAD"},
		{"release time", "november one two three alpha bravo released for departure at one four three five time now one four three two",
			departure, "N123AB REL@1435Z"},
		{"release time in digits with zulu", "november one two three alpha bravo released for departure at 1 4 3 5 zulu",
			departure, "N123AB REL@1435Z"},
		{"release in minutes", "november one two three alpha bravo released for departure in five minutes if not off in fifteen minutes advise new york approach of intentions within twenty minutes",
			departure, "N123AB REL@5/15"},
		{"release time and void time", "november one two three alpha bravo released for departure at one four three five clearance void if not off by one four four five",
			departure, "N123AB REL@1435Z/1445Z"},
		{"release climbing via the SID", "november one two three alpha bravo released for departure climb via sid",
			onSID, "N123AB REL CVS"},
		{"release climbing via the named SID", "november one two three alpha bravo released for departure climb via the pikes three departure",
			onSID, "N123AB REL CVS"},
		{"release flying the SID", "november one two three alpha bravo released for departure fly the sid",
			onSID, "N123AB REL CVS"},
		{"release flying the named SID", "november one two three alpha bravo released for departure fly the pikes three departure",
			onSID, "N123AB REL CVS"},
		{"release heard as release", "november three six seven one mike release for departure",
			map[string]Aircraft{"November three six seven one mike": {Callsign: "N3671M", State: "departure", Altitude: 120}},
			"N3671M REL"},
		{"release in minutes heard as release", "november one two three alpha bravo release for departure in five minutes",
			departure, "N123AB REL@5"},
		{"hold for release", "november one two three alpha bravo hold for release", departure, "N123AB HFR"},
		{"hold for release with a delay", "november one two three alpha bravo hold for release expect ten minutes departure delay",
			departure, "N123AB HFR10"},
		{"corrected to hold for release", "november one two three alpha bravo released for departure in five minutes correction hold for release",
			departure, "N123AB HFR"},
		{"standby with minutes", "november one two three alpha bravo standby two minutes for inbound traffic",
			departure, "N123AB STBY2"},
		{"standby with a delay", "november one two three alpha bravo stand by for release expect five minutes departure delay",
			departure, "N123AB STBY5"},
		{"standby", "november one two three alpha bravo standby", departure, "N123AB STBY"},
		{"stand by for release", "november one two three alpha bravo stand by for release", departure, "N123AB STBY"},
		{"release time not understood", "november one two three alpha bravo released for departure at one four three",
			departure, "N123AB SAYAGAIN/TIME"},
		{"void time missing before a heading", "november one two three alpha bravo released for departure clearance void if not off by fly heading one two zero",
			departure, "N123AB SAYAGAIN/TIME H120"},
		{"corrected release", "november one two three alpha bravo released for departure in five minutes void if not off in ten minutes correction released for departure in seven minutes void if not off in fifteen minutes",
			departure, "N123AB REL@7/15"},
		{"void time not understood", "november one two three alpha bravo released for departure clearance void if not off by one four",
			departure, "N123AB SAYAGAIN/TIME"},
		{"report cancellation", "november one two three alpha bravo report cancellation of IFR this frequency or with flight service",
			arrival, "N123AB REPCIFR"},
		{"report cancellation in the air or on the ground", "november one two three alpha bravo report your cancellation in the air or on the ground",
			arrival, "N123AB REPCIFR"},
		{"change to advisory", "november one two three alpha bravo change to advisory frequency approved", arrival, "N123AB FC"},
		{"cancellation received", "november one two three alpha bravo IFR cancellation received squawk VFR frequency change approved",
			arrival, "N123AB SQ1200 FC"},
		{"radar service terminated", "november one two three alpha bravo radar services terminated squawk VFR frequency change approved",
			arrival, "N123AB RST"},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestUnable checks that "unable" refuses a VFR pilot's request for flight
// following: with their callsign, or alone when they called last, and that
// a message to another aircraft can follow it.
func TestUnable(t *testing.T) {
	t.Parallel()

	vfr := func(lastHeard bool) Aircraft {
		return Aircraft{Callsign: "N345", State: stateVFR, LastHeard: lastHeard}
	}
	united := Aircraft{Callsign: "UAL123", State: "arrival", Altitude: 8000}
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{"with the callsign", "Cessna 345 unable",
			map[string]Aircraft{"Cessna 345": vfr(false)}, "N345 UN"},
		{"to a pilot without a request", "United 123 unable",
			map[string]Aircraft{"United 123": united}, ""},
		{"alone to the pilot heard last", "unable",
			map[string]Aircraft{"Cessna 345": vfr(true), "United 123": united}, "N345 UN"},
		{"alone when the pilot heard last has no request", "unable",
			map[string]Aircraft{"Cessna 345": vfr(false), "United 123": {Callsign: "UAL123", State: "arrival", LastHeard: true}}, ""},
		{"then break and another aircraft", "unable break united 123 descend and maintain five thousand",
			map[string]Aircraft{"Cessna 345": vfr(true), "United 123": united}, "N345 UN // UAL123 D50"},
		{"then break break and another aircraft", "unable break break united 123 descend and maintain five thousand",
			map[string]Aircraft{"Cessna 345": vfr(true), "United 123": united}, "N345 UN // UAL123 D50"},
		{"then another aircraft without a break", "unable united 123 descend and maintain five thousand",
			map[string]Aircraft{"Cessna 345": vfr(true), "United 123": united}, "N345 UN // UAL123 D50"},
		{"with the callsign, then break break and another aircraft",
			"Cessna 345 unable break break united 123 descend and maintain five thousand",
			map[string]Aircraft{"Cessna 345": vfr(false), "United 123": united}, "N345 UN // UAL123 D50"},
		{"then the callsign of the pilot heard last", "unable cessna 345 remain outside the class bravo",
			map[string]Aircraft{"Cessna 345": vfr(true), "United 123": united}, "N345 UN"},
		{"then an alert", "unable break break united 123 traffic alert turn right immediately heading two seven zero",
			map[string]Aircraft{"Cessna 345": vfr(true), "United 123": united}, "N345 UN // UAL123 IMMEDIATE R270"},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("DecodeTranscript(%q) = %q, want %q", tt.transcript, result, tt.expected)
			}
		})
	}
}

// TestInconclusiveMessages checks that an output for more than one
// aircraft is inconclusive if any of its messages is.
func TestInconclusiveMessages(t *testing.T) {
	for decoded, want := range map[string]bool{
		"":                        true,
		"N345 UN":                 false,
		"N345 UN // UAL123 D50":   false,
		"N345 UN // UAL123 AGAIN": true,
	} {
		if got := Inconclusive(decoded); got != want {
			t.Errorf("Inconclusive(%q) = %v, want %v", decoded, got, want)
		}
	}
}
