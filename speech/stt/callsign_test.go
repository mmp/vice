// speech/stt/callsign_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"testing"
)

func TestCallsignMatchingPriority(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "exact flight number beats fuzzy airline with wrong number",
			transcript: "Detva 5778 turn 10 degrees left",
			aircraft: map[string]Aircraft{
				"Delta 2991":    {Callsign: "DAL2991", State: "arrival"},
				"Endeavor 5778": {Callsign: "EDV5778", State: "arrival"},
			},
			expected: "EDV5778 T10L",
		},
		{
			name:       "exact airline and number beats number-only match",
			transcript: "Delta 2991 turn left heading 270",
			aircraft: map[string]Aircraft{
				"Delta 2991":    {Callsign: "DAL2991", State: "arrival"},
				"Endeavor 2991": {Callsign: "EDV2991", State: "arrival"},
			},
			expected: "DAL2991 L270",
		},
		{
			name:       "garbage word between airline and flight number",
			transcript: "JetBlue leaf thirteen cleared ILS runway four right approach",
			aircraft: map[string]Aircraft{
				"JetBlue eight 13": {Callsign: "JBU813", State: "arrival",
					CandidateApproaches: map[string]string{"ILS Runway 4R": "I4R"},
					AssignedApproach:    "ILS Runway 4R"},
				"JetBlue 44 86": {Callsign: "JBU4486", State: "arrival",
					CandidateApproaches: map[string]string{"ILS Runway 4R": "I4R"},
					AssignedApproach:    "ILS Runway 4R"},
			},
			expected: "JBU813 CI4R",
		},
		{
			name:       "exact callsign ignores digits later in the transmission",
			transcript: "American three thirteen contact miami center one three two point two",
			aircraft: map[string]Aircraft{
				"American three 13": {Callsign: "AAL313", State: "overflight"},
				"American 31 92":    {Callsign: "AAL3192", State: "overflight"},
			},
			expected: "AAL313 FC",
		},
		{
			name:       "exact callsign with several aircraft matching the trailing digit",
			transcript: "American three thirteen contact miami center one three two point two",
			aircraft: map[string]Aircraft{
				"American three 13": {Callsign: "AAL313", State: "overflight"},
				"American 31 92":    {Callsign: "AAL3192", State: "overflight"},
				"American 31 72":    {Callsign: "AAL3172", State: "overflight"},
			},
			expected: "AAL313 FC",
		},
		{
			name:       "group form hundreds are part of the flight number",
			transcript: "united eleven hundred climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"United 11 hundred": {Callsign: "UAL1100", Altitude: 5000, State: "departure"},
				"United 11":         {Callsign: "UAL11", Altitude: 5000, State: "departure"},
			},
			expected: "UAL1100 C100",
		},
		{
			name:       "two-digit group before hundred",
			transcript: "united twenty five hundred climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"United 25 hundred": {Callsign: "UAL2500", Altitude: 5000, State: "departure"},
				"United 25":         {Callsign: "UAL25", Altitude: 5000, State: "departure"},
			},
			expected: "UAL2500 C100",
		},
		{
			name:       "flight number without hundred stays short",
			transcript: "united eleven climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"United 11 hundred": {Callsign: "UAL1100", Altitude: 5000, State: "departure"},
				"United 11":         {Callsign: "UAL11", Altitude: 5000, State: "departure"},
			},
			expected: "UAL11 C100",
		},
		{
			name:       "registration with no digits",
			transcript: "Charlie Golf Alpha Bravo Charlie climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"charlie golf alpha brahvo charlie": {Callsign: "CGABC", Altitude: 5000, State: "overflight"},
				"november one two alpha brahvo":     {Callsign: "N12AB", Altitude: 5000, State: "overflight"},
			},
			expected: "CGABC C100",
		},
		{
			name:       "registration with no digits shortened to its last letters",
			transcript: "alpha bravo charlie turn left heading two seven zero",
			aircraft: map[string]Aircraft{
				"charlie golf alpha brahvo charlie": {Callsign: "CGABC", Altitude: 5000, State: "overflight"},
				"november one two alpha brahvo":     {Callsign: "N12AB", Altitude: 5000, State: "overflight"},
			},
			expected: "CGABC L270",
		},
		{
			name:       "N-number beside a registration with no digits",
			transcript: "November one two alpha bravo climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"charlie golf alpha brahvo charlie": {Callsign: "CGABC", Altitude: 5000, State: "overflight"},
				"november one two alpha brahvo":     {Callsign: "N12AB", Altitude: 5000, State: "overflight"},
			},
			expected: "N12AB C100",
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

func TestMatchCallsignDirect(t *testing.T) {
	tests := []struct {
		name          string
		tokens        []Token
		aircraft      map[string]Aircraft
		expectedCS    string
		expectedConf  float64
		expectedCons  int
		expectNoMatch bool
	}{
		{
			name: "exact airline and number match",
			tokens: []Token{
				{Text: "american", Type: TokenWord},
				{Text: "5936", Type: TokenNumber, Value: 5936},
			},
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936"},
			},
			expectedCS:   "AAL5936",
			expectedConf: 0.9,
			expectedCons: 2,
		},
		{
			name: "digit tokens for flight number",
			tokens: []Token{
				{Text: "delta", Type: TokenWord},
				{Text: "4", Type: TokenWord},
				{Text: "4", Type: TokenWord},
				{Text: "2", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"Delta 442": {Callsign: "DAL442"},
			},
			expectedCS:   "DAL442",
			expectedConf: 0.9,
			expectedCons: 4,
		},
		{
			name: "multi-word airline",
			tokens: []Token{
				{Text: "china", Type: TokenWord},
				{Text: "southern", Type: TokenWord},
				{Text: "940", Type: TokenNumber, Value: 940},
			},
			aircraft: map[string]Aircraft{
				"China Southern 940": {Callsign: "CSN940"},
			},
			expectedCS:   "CSN940",
			expectedConf: 0.9,
			expectedCons: 3,
		},
		{
			name: "fuzzy airline match",
			tokens: []Token{
				{Text: "amurican", Type: TokenWord}, // fuzzy
				{Text: "100", Type: TokenNumber, Value: 100},
			},
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100"},
			},
			expectedCS:   "AAL100",
			expectedConf: 0.5,
			expectedCons: 2,
		},
		{
			name: "skip garbage at start",
			tokens: []Token{
				{Text: "lass", Type: TokenWord}, // garbage
				{Text: "delta", Type: TokenWord},
				{Text: "100", Type: TokenNumber, Value: 100},
			},
			aircraft: map[string]Aircraft{
				"Delta 100": {Callsign: "DAL100"},
			},
			expectedCS:   "DAL100",
			expectedConf: 0.5,
			expectedCons: 3,
		},
		{
			name: "no match returns empty",
			tokens: []Token{
				{Text: "xyz", Type: TokenWord},
				{Text: "999", Type: TokenNumber, Value: 999},
			},
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100"},
			},
			expectNoMatch: true,
		},
		{
			name:          "empty tokens",
			tokens:        []Token{},
			aircraft:      map[string]Aircraft{"American 100": {Callsign: "AAL100"}},
			expectNoMatch: true,
		},
		{
			name: "empty aircraft",
			tokens: []Token{
				{Text: "american", Type: TokenWord},
				{Text: "100", Type: TokenNumber, Value: 100},
			},
			aircraft:      map[string]Aircraft{},
			expectNoMatch: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match, remaining := MatchCallsign(tt.tokens, tt.aircraft)

			if tt.expectNoMatch {
				if match.Callsign != "" {
					t.Errorf("MatchCallsign() expected no match, got %q", match.Callsign)
				}
				return
			}

			if match.Callsign != tt.expectedCS {
				t.Errorf("MatchCallsign() callsign = %q, want %q", match.Callsign, tt.expectedCS)
			}
			if match.Confidence < tt.expectedConf {
				t.Errorf("MatchCallsign() confidence = %.2f, want >= %.2f",
					match.Confidence, tt.expectedConf)
			}
			if match.Consumed != tt.expectedCons {
				t.Errorf("MatchCallsign() consumed = %d, want %d", match.Consumed, tt.expectedCons)
			}
			expectedRemaining := len(tt.tokens) - tt.expectedCons
			if len(remaining) != expectedRemaining {
				t.Errorf("MatchCallsign() remaining = %d tokens, want %d",
					len(remaining), expectedRemaining)
			}
		})
	}
}

func TestMatchCallsignGACallsigns(t *testing.T) {
	tests := []struct {
		name         string
		tokens       []Token
		aircraft     map[string]Aircraft
		expectedCS   string
		expectedCons int
	}{
		{
			name: "november N-number",
			tokens: []Token{
				{Text: "november", Type: TokenWord},
				{Text: "1", Type: TokenWord},
				{Text: "2", Type: TokenWord},
				{Text: "3", Type: TokenWord},
				{Text: "a", Type: TokenWord},
				{Text: "b", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"November 123AB": {Callsign: "N123AB"},
			},
			expectedCS:   "N123AB",
			expectedCons: 6,
		},
		{
			name: "N prefix",
			tokens: []Token{
				{Text: "n", Type: TokenWord},
				{Text: "3", Type: TokenWord},
				{Text: "4", Type: TokenWord},
				{Text: "5", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"November 345": {Callsign: "N345"},
			},
			expectedCS:   "N345",
			expectedCons: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match, _ := MatchCallsign(tt.tokens, tt.aircraft)
			if match.Callsign != tt.expectedCS {
				t.Errorf("MatchCallsign() = %q, want %q", match.Callsign, tt.expectedCS)
			}
			if match.Consumed != tt.expectedCons {
				t.Errorf("MatchCallsign() consumed = %d, want %d", match.Consumed, tt.expectedCons)
			}
		})
	}
}

func TestMatchCallsignWithSuffix(t *testing.T) {
	tests := []struct {
		name         string
		tokens       []Token
		aircraft     map[string]Aircraft
		expectedCS   string
		expectedCons int
	}{
		{
			name: "heavy suffix consumed",
			tokens: []Token{
				{Text: "lufthansa", Type: TokenWord},
				{Text: "4wj", Type: TokenWord},
				{Text: "heavy", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"Lufthansa 4WJ heavy": {Callsign: "DLH4WJ"},
			},
			expectedCS:   "DLH4WJ",
			expectedCons: 3,
		},
		{
			name: "super suffix consumed",
			tokens: []Token{
				{Text: "emirates", Type: TokenWord},
				{Text: "100", Type: TokenNumber, Value: 100},
				{Text: "super", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"Emirates 100 super": {Callsign: "UAE100"},
			},
			expectedCS:   "UAE100",
			expectedCons: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match, _ := MatchCallsign(tt.tokens, tt.aircraft)
			if match.Callsign != tt.expectedCS {
				t.Errorf("MatchCallsign() = %q, want %q", match.Callsign, tt.expectedCS)
			}
			if match.Consumed != tt.expectedCons {
				t.Errorf("MatchCallsign() consumed = %d, want %d", match.Consumed, tt.expectedCons)
			}
		})
	}
}

func TestFlightNumberOnlyFallback(t *testing.T) {
	tests := []struct {
		name        string
		tokens      []Token
		aircraft    map[string]Aircraft
		expectedCS  string
		expectMatch bool
	}{
		{
			name: "unique flight number matches",
			tokens: []Token{
				{Text: "garbled", Type: TokenWord},
				{Text: "5936", Type: TokenNumber, Value: 5936},
			},
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936"},
			},
			expectedCS:  "AAL5936",
			expectMatch: true,
		},
		{
			name: "completely garbled input with no flight number",
			tokens: []Token{
				{Text: "xyz", Type: TokenWord},
				{Text: "abc", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100"},
			},
			expectMatch: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match, _ := MatchCallsign(tt.tokens, tt.aircraft)
			if tt.expectMatch {
				if match.Callsign != tt.expectedCS {
					t.Errorf("MatchCallsign() = %q, want %q", match.Callsign, tt.expectedCS)
				}
			} else {
				if match.Callsign != "" {
					t.Errorf("MatchCallsign() expected no match, got %q", match.Callsign)
				}
			}
		})
	}
}

// TestCallsignRequest covers asking the aircraft heard last, whose callsign
// was not understood, to say it.
func TestCallsignRequest(t *testing.T) {
	aircraft := map[string]Aircraft{
		"American 870": {Callsign: "AAL870", State: "arrival", Altitude: 9000},
		"Delta 123":    {Callsign: "DAL123", State: "arrival", Altitude: 7000, LastHeard: true},
	}
	provider := NewTranscriber(nil)
	for _, transcript := range []string{
		"last aircraft say callsign again",
		"last aircraft state callsign",
		"aircraft calling say again your call sign",
	} {
		if got, _ := provider.DecodeTranscript(aircraft, transcript, ""); got != "DAL123 CALLSIGN" {
			t.Errorf("%q: got %q, want %q", transcript, got, "DAL123 CALLSIGN")
		}
	}

	// With a callsign, the request is a misrecognition, and the
	// instructions are for the aircraft named.
	transcript := "American 870 turn left heading one eight zero say callsign again"
	if got, _ := provider.DecodeTranscript(aircraft, transcript, ""); got != "AAL870 L180" {
		t.Errorf("%q: got %q, want %q", transcript, got, "AAL870 L180")
	}

	delta := aircraft["Delta 123"]
	delta.LastHeard = false
	aircraft["Delta 123"] = delta
	if got, _ := provider.DecodeTranscript(aircraft, "last aircraft say callsign again", ""); got != "" {
		t.Errorf("with no aircraft heard: got %q, want silence", got)
	}
}

func TestCallsignRepairs(t *testing.T) {
	t.Parallel()

	aircraft := map[string]Aircraft{
		"JetBlue 40 95":                         {Callsign: "JBU4095", State: "arrival", Altitude: 9000},
		"JetBlue 87 67":                         {Callsign: "JBU8767", State: "arrival", Altitude: 9000},
		"KLM 31 romeo heavy":                    {Callsign: "KLM31R", State: "arrival", Altitude: 9000},
		"Speedbird six 48 heavy":                {Callsign: "BAW648", State: "arrival", Altitude: 9000},
		"Southwest 59 85":                       {Callsign: "SWA5985", State: "arrival", Altitude: 9000},
		"Air Canada 64 heavy":                   {Callsign: "ACA64", State: "arrival", Altitude: 9000},
		"november four eight two juliet yankee": {Callsign: "N482JY", State: "arrival", Altitude: 9000},
		"november niner niner one zero zulu":    {Callsign: "N9910Z", State: "arrival", Altitude: 9000},
	}
	for _, tt := range []struct{ transcript, expected string }{
		// "Fourteen" for "forty".
		{"JetBlue fourteen ninety five descend and maintain four thousand", "JBU4095 D40"},
		// A word inside the identifier that was not understood.
		{"KLM three mar romeo descend and maintain four thousand", "KLM31R D40"},
		// The only aircraft with its name, and an identifier that resembles
		// what was heard.
		{"Speedbird six five four descend and maintain four thousand", "BAW648 D40"},
		// The identifier alone, exact, after a name that was not understood.
		{"Hurricane Anavis sixty four heavy descend and maintain four thousand", "ACA64 D40"},
		// The identifier shortened to its last characters.
		{"two juliett yankee descend and maintain four thousand", "N482JY D40"},
		// "Zero" for "zulu".
		{"november one zero zero descend and maintain four thousand", "N9910Z D40"},
		// A resemblance alone, with a first word that may be a name, is not
		// enough.
		{"Fozo six nine six five descend and maintain four thousand", ""},
	} {
		if got, _ := NewTranscriber(nil).DecodeTranscript(aircraft, tt.transcript, ""); got != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, got, tt.expected)
		}
	}
}

// TestSharedIdentifier checks what is made of a callsign when two aircraft
// on the frequency have the identifier that was said.
func TestSharedIdentifier(t *testing.T) {
	aircraft := map[string]Aircraft{
		"Southwest six 33":   {Callsign: "SWA633", State: "arrival", Altitude: 9000},
		"Fedex six 33 heavy": {Callsign: "FDX633", State: "arrival", Altitude: 9000},
		"Alaska 10":          {Callsign: "ASA10", State: "arrival", Altitude: 9000},
		"Snake 10":           {Callsign: "SNAKE10", State: "arrival", Altitude: 9000},
	}
	for _, tt := range []struct{ transcript, expected string }{
		// The name that was said.
		{"southwest six thirty three descend and maintain four thousand", "SWA633 D40"},
		// A word that resembles one name and not the other.
		{"oscar ten descend and maintain four thousand", "ASA10 D40"},
		// A word that resembles neither name more than the other, and no
		// word at all: one of the aircraft asks which was meant.
		{"sata six thirty three descend and maintain four thousand", "FDX633 SAYAGAIN/CALLSIGN"},
		{"six thirty three descend and maintain four thousand", "FDX633 SAYAGAIN/CALLSIGN"},
	} {
		if got, _ := NewTranscriber(nil).DecodeTranscript(aircraft, tt.transcript, ""); got != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, got, tt.expected)
		}
	}
}
