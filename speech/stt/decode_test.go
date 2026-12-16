// speech/stt/decode_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"slices"
	"testing"
)

// decodeFor decodes the words as a transmission to a single aircraft and
// returns the commands.
func decodeFor(ac Aircraft, words string) string {
	ac.Callsign = "AAL123"
	out, _ := NewTranscriber(nil).DecodeCommandsForCallsign(map[string]Aircraft{"AAL123": ac}, words, "AAL123")
	return out
}

func TestSimilarity(t *testing.T) {
	for _, tt := range []struct {
		heard, target string
		least, most   float32
	}{
		{"american", "american", 1, 1},
		{"amurican", "american", 0.8, 1},
		{"deltta", "delta", 0.9, 1},
		{"tree", "three", 0.85, 1},
		{"won", "one", 0.85, 1},
		{"tepart", "depart", 0.85, 1},
		{"decend", "descend", 0.85, 1},
		{"flighting", "fly heading", 0.7, 1},
		{"safe", "say", 0.75, 1},
		// A known confusion that sound does not explain.
		{"tarom", "tower", 0.85, 0.85},
		// The small words are heard exactly or not at all.
		{"in", "at", 0, 0},
		{"cat", "dog", 0, 0.55},
		{"xyz", "depart", 0, 0.55},
		{"maximum", "minimum", 0, 0.75},
	} {
		if got := Similarity(tt.heard, tt.target); got < tt.least || got > tt.most {
			t.Errorf("Similarity(%q, %q) = %.2f, want %.2f to %.2f", tt.heard, tt.target, got, tt.least, tt.most)
		}
	}
}

// TestMisheardPhraseology checks the readings of words of the phraseology
// that the recognizer wrote as other words.
func TestMisheardPhraseology(t *testing.T) {
	t.Parallel()

	approaches := map[string]string{"ILS Runway 22": "I22", "RNAV Runway 22": "R22"}
	departure := Aircraft{Altitude: 3000, State: "departure"}
	cruise := Aircraft{Altitude: 30000, State: "overflight"}
	arrival := Aircraft{Altitude: 6000, State: "arrival", CandidateApproaches: approaches}
	expecting := arrival
	expecting.AssignedApproach = "RNAV Runway 22"
	for _, tt := range []struct {
		name     string
		ac       Aircraft
		words    string
		expected string
	}{
		{"radar contact before an instruction", departure,
			"tampa departure rail of contact climber maintain one two thousand", "C120"},
		{"radar contact alone", departure, "tampa departure red eye contact", ""},
		{"contact and one word before an instruction", departure,
			"radio contact climb and maintain one two thousand", "C120"},
		{"radar contact is no turn", departure, "right on contact climb and maintain one two thousand", "C120"},
		{"a handoff, then a speed", arrival,
			"contact tower one one eight point three maintain one seven zero knots", "TO/118300 S170"},
		{"a facility and its frequency", cruise, "oakland center one two seven point nine five", "FC"},
		{"flight level in the flight levels", cruise, "maintain vital two four zero", "A240"},
		{"a speed in the flight levels", cruise, "maintain two four zero knots", "S240"},
		{"three digits below the flight levels", arrival, "maintain vital two four zero", "S240"},
		{"flight level two niner zero as 2900", Aircraft{Altitude: 24000}, "climb and maintain flight level 2900", "C290"},
		{"flight level, not understood, as 2900", Aircraft{Altitude: 24000}, "climb and maintain federal 2900", "C290"},
		{"one two thousand as 1200", departure, "climb and maintain 1200", "C120"},
		{"heading as I think", arrival, "turn left i think two zero zero", "L200"},
		{"heading as on", arrival, "turn left on 330", "L330"},
		{"heading as at in", arrival, "turn right at in two nine zero", "R290"},
		{"hundred and tens", arrival, "reduce speed to two hundred ten", "S210"},
		{"approach not understood, one expected", expecting, "cleared dials approach", "C"},
		{"approach not understood, none expected", arrival, "cleared dials approach", "SAYAGAIN/APPROACH"},
		{"another kind of approach than the one expected", expecting, "cleared ils approach", "CI22"},
		{"kind of approach not understood", arrival, "expect the islands two two approach", "EI22"},
		{"kind of approach not heard", arrival, "expect two two approach", "EI22"},
		{"and before the distance to the airport", arrival,
			"airport at your twelve o'clock and seven miles report the airport in sight", "AP/12/7"},
		{"flight level of traffic as five level", cruise,
			"traffic twelve o'clock one zero miles southbound boeing seventy seven five level three three zero",
			"TRAFFIC/12/10/330"},
	} {
		if got := decodeFor(tt.ac, tt.words); got != tt.expected {
			t.Errorf("%s: %q: got %q, want %q", tt.name, tt.words, got, tt.expected)
		}
	}
}

// TestPlausibility checks the instructions that are rejected, or asked
// about, because the aircraft cannot do them.
func TestPlausibility(t *testing.T) {
	t.Parallel()

	approaches := map[string]string{"ILS Runway 22L": "I22L"}
	for _, tt := range []struct {
		name     string
		ac       Aircraft
		words    string
		expected string
	}{
		{"descend below", Aircraft{Altitude: 12000, State: "arrival"}, "descend and maintain eight thousand", "D80"},
		{"descend to an altitude above", Aircraft{Altitude: 10000, State: "arrival"},
			"descend and maintain one five thousand", "SAYAGAIN/ALTITUDE"},
		{"climb above", Aircraft{Altitude: 5000, State: "departure"}, "climb and maintain one zero thousand", "C100"},
		{"climb to an altitude below", Aircraft{Altitude: 10000, State: "departure"},
			"climb and maintain five thousand", "SAYAGAIN/ALTITUDE"},
		{"expedite climb for an arrival", Aircraft{Altitude: 10000, State: "arrival"}, "expedite climb", "AGAIN"},
		{"expedite descent for a departure", Aircraft{Altitude: 10000, State: "departure"}, "expedite descent", "AGAIN"},
		{"expedite descent for a departure that lands here",
			Aircraft{Altitude: 10000, State: "departure", CandidateApproaches: approaches}, "expedite descent", "ED"},
		{"contact tower", Aircraft{State: "arrival"}, "contact tower", "TO"},
		{"climb via for an arrival", Aircraft{State: "arrival"}, "climb via the sid", "AGAIN"},
		{"climb via for a departure", Aircraft{State: "departure"}, "climb via the sid", "CVS"},
		{"climb via except above", Aircraft{State: "departure", Altitude: 3000},
			"climb via the sid except maintain one zero thousand", "CVS/A100"},
		{"climb via except below", Aircraft{State: "departure", Altitude: 5000},
			"climb via the sid except maintain two thousand", "SAYAGAIN/ALTITUDE"},
		{"descend via except below", Aircraft{State: "arrival", Altitude: 25000},
			"descend via the star except maintain one two thousand", "DVS/A120"},
		{"descend via except above", Aircraft{State: "arrival", Altitude: 12000},
			"descend via the star except maintain one five thousand", "SAYAGAIN/ALTITUDE"},
		{"altitude discretion for an arrival", Aircraft{State: "arrival"}, "altitude your discretion", "AGAIN"},
		{"altitude discretion for VFR", Aircraft{State: "vfr flight following"}, "altitude your discretion", "VFR/A"},
		{"heading survives a bad descent", Aircraft{Altitude: 10000, State: "arrival"},
			"turn left heading two seven zero descend and maintain one five thousand", "L270 SAYAGAIN/ALTITUDE"},
		{"speed limit", Aircraft{State: "arrival", AircraftType: "B738"}, "do not exceed two five zero knots", "S250-"},
		{"speed floor", Aircraft{State: "arrival", AircraftType: "B738"}, "maintain two five zero knots or greater", "S250+"},
		{"speed limit until", Aircraft{State: "arrival", AircraftType: "B738"},
			"maintain one eight zero knots or less until five dme", "S180-/U5DME"},
		// The count before "thousand" is one or two digits or one word.
		{"tens word before the count", Aircraft{Altitude: 12000, State: "arrival"}, "seventy six thousand", "A60"},
		{"number before the count", Aircraft{Altitude: 10000, State: "arrival"}, "seventeen five thousand", "A50"},
		{"flight level said as thousands", Aircraft{Altitude: 5000, State: "arrival"}, "maintain two four thousand", "A40"},
		{"three digits before thousand", Aircraft{Altitude: 21000, State: "arrival"},
			"descend one three four thousand", "SAYAGAIN/ALTITUDE"},
		{"number before knots is a speed", Aircraft{Altitude: 4000, State: "arrival"}, "maintain blark two knots", "SAYAGAIN/SPEED"},
		// A climb to an altitude below the aircraft, with a verb that was
		// not heard as such: the altitude is in doubt when the verb is all
		// that came before it, and the verb is when it came among words
		// that were not understood.
		{"misheard climb", Aircraft{Altitude: 6000, State: "arrival"}, "claimed five thousand", "SAYAGAIN/ALTITUDE"},
		{"misheard climb among garbled words", Aircraft{Altitude: 6000, State: "arrival"},
			"the cinema claimed five thousand", "A50"},
		// Headings are multiples of five, and are said as three digits.
		{"heading with a stray word", Aircraft{State: "arrival"}, "turn latin two zero zero and maintain three thousand", "H200 A30"},
		{"fly without heading", Aircraft{State: "departure", Altitude: 2500}, "flight in three six zero", "H360"},
		// No speed limit ends inside five miles from the runway.
		{"speed until four mile final", Aircraft{State: "arrival", AircraftType: "B738"},
			"maintain one eight zero knots until fire mile final", "S180/U5"},
		{"speed until a distance that was not understood", Aircraft{State: "arrival", AircraftType: "B738"},
			"speed one eight zero until final mile final", "S180/U5"},
		{"speed until, corrected", Aircraft{State: "arrival", AircraftType: "B738"},
			"speed one eight zero knots until eight miles correction seven miles", "S180/U7"},
		// A side after the runway number is the runway's.
		{"side that is not the expected approach's", Aircraft{State: "arrival", AssignedApproach: "ILS Runway 22R",
			CandidateApproaches: map[string]string{"ILS Runway 22L": "I2L", "ILS Runway 22R": "I2R"}},
			"cleared ils runway two two left", "CI2L"},
		{"runway number with one digit misheard", Aircraft{State: "arrival", AssignedApproach: "ILS Runway 31R",
			CandidateApproaches: map[string]string{"ILS Runway 31L": "I1L", "ILS Runway 31R": "I1R"}},
			"cleared ils runway two one left approach", "CI1L"},
		{"runway before the kind", Aircraft{State: "arrival",
			CandidateApproaches: map[string]string{"ILS Runway 4R": "I4R", "RNAV Z Runway 4R": "Z4R"}},
			"expect runway four right rnav zulu approach", "EZ4R"},
		{"abbreviation written in capitals", Aircraft{State: "arrival", AssignedApproach: "ILS Runway 10R",
			CandidateApproaches: map[string]string{"ILS Runway 10L": "I0L", "ILS Runway 10R": "I0R"}},
			"cleared the ALS one zero right approach", "CI0R"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := decodeFor(tt.ac, tt.words); got != tt.expected {
				t.Errorf("%q: got %q, want %q", tt.words, got, tt.expected)
			}
		})
	}
}

// TestExpediteAltitude checks that an expedite or good rate given with an
// altitude comes after the altitude's command, which would otherwise cancel
// it, and that only "through" makes the altitude where the rate ends.
func TestExpediteAltitude(t *testing.T) {
	t.Parallel()

	arrival := Aircraft{Altitude: 8000, AssignedAltitude: 4000, State: "arrival"}
	level := Aircraft{Altitude: 6000, AssignedAltitude: 6000, State: "arrival"}
	departure := Aircraft{Altitude: 5000, State: "departure"}
	for _, tt := range []struct {
		name     string
		ac       Aircraft
		words    string
		expected string
	}{
		{"to an altitude", arrival, "expedite to four thousand", "D40 ED"},
		{"altitude alone", arrival, "expedite four thousand", "D40 ED"},
		{"down to an altitude", arrival, "expedite down to four thousand", "D40 ED"},
		{"descent to an altitude", arrival, "expedite descent to four thousand", "D40 ED"},
		{"your descent to an altitude", arrival, "expedite your descent to four thousand", "D40 ED"},
		{"descent and an altitude", arrival, "expedite descent four thousand", "D40 ED"},
		{"descent, then the altitude", arrival, "expedite descent descend and maintain four thousand", "D40 ED"},
		{"descent through an altitude", arrival, "expedite descent through six thousand", "ED60"},
		{"best rate to an altitude", arrival, "best rate descent to four thousand", "D40 ED"},
		{"from level flight", level, "expedite to four thousand", "D40 ED"},
		{"climb to an altitude", departure, "expedite climb to one zero thousand", "C100 EC"},
		{"up to an altitude", departure, "expedite up to one zero thousand", "C100 EC"},
		{"after maintaining an altitude above", departure, "maintain one zero thousand expedite", "A100 EC"},
		{"after maintaining an altitude below", arrival, "maintain four thousand expedite", "A40 ED"},
		{"altitude restated with the expedite", departure,
			"climb and maintain one five thousand expedite up to one five thousand", "C150 EC"},
		{"good rate to an altitude", arrival, "good rate to four thousand", "D40 GRD"},
		{"good rate down to an altitude", arrival, "good rate down to four thousand", "D40 GRD"},
		{"good rate of descent to an altitude", arrival, "good rate of descent to four thousand", "D40 GRD"},
		{"good rate through an altitude", arrival, "good rate through six thousand", "GR60"},
		{"good rate of climb to an altitude", departure, "good rate of climb to one zero thousand", "C100 GRC"},
		{"good rate, then the altitude", arrival, "good rate of descent descend and maintain four thousand", "D40 GRD"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := decodeFor(tt.ac, tt.words); got != tt.expected {
				t.Errorf("%q: got %q, want %q", tt.words, got, tt.expected)
			}
		})
	}
}

// TestComposeRepeatedCommands checks that a command said twice in one
// transmission is given once, in the place it was first said.
func TestComposeRepeatedCommands(t *testing.T) {
	for _, tt := range []struct{ input, expected []string }{
		{[]string{"T5R", "T5R"}, []string{"T5R"}},
		{[]string{"T10R", "A60", "T10R"}, []string{"T10R", "A60"}},
		{[]string{"FC", "TO", "TO"}, []string{"FC", "TO"}},
		{[]string{"CI2L", "H190", "CI2L"}, []string{"CI2L", "H190"}},
		{[]string{"SAYAGAIN/ALTITUDE", "H190", "SAYAGAIN/ALTITUDE"}, []string{"SAYAGAIN/ALTITUDE", "H190"}},
		{[]string{"D50", "A50", "CI26"}, []string{"D50", "CI26"}},
	} {
		if got := compose(slices.Clone(tt.input), &Aircraft{}); !slices.Equal(got, tt.expected) {
			t.Errorf("%v: got %v, want %v", tt.input, got, tt.expected)
		}
	}
}

// TestComposeClearanceIncludesIntercept checks that an intercept said with
// an approach clearance, in each of the clearance's forms, is dropped.
func TestComposeClearanceIncludesIntercept(t *testing.T) {
	for _, clearance := range []string{"C", "CI22L", "CRWY22L", "CI22L/LAHSO4R", "CVA22L/LAHSO4R"} {
		if got := compose([]string{clearance, "I"}, &Aircraft{}); !slices.Equal(got, []string{clearance}) {
			t.Errorf("%s I: got %v, want [%s]", clearance, got, clearance)
		}
	}
	// A crossing restriction is not a clearance.
	if got := compose([]string{"CROSLY/A50", "I"}, &Aircraft{}); !slices.Equal(got, []string{"CROSLY/A50", "I"}) {
		t.Errorf("CROSLY/A50 I: got %v", got)
	}
}

func TestCoalesceAfterFixAltitudes(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		expected []string
	}{
		{
			name:     "cross fix then descend",
			input:    []string{"CROSLY/A60", "D30"},
			expected: []string{"CROSLY/A60", "AROSLY/D30"},
		},
		{
			name:     "cross fix then climb",
			input:    []string{"CROSLY/A60", "C90"},
			expected: []string{"CROSLY/A60", "AROSLY/C90"},
		},
		{
			name:     "cross fix then maintain below is descend",
			input:    []string{"CROSLY/A60", "A50"},
			expected: []string{"CROSLY/A60", "AROSLY/D50"},
		},
		{
			name:     "cross fix then maintain above is climb",
			input:    []string{"CROSLY/A60", "A90"},
			expected: []string{"CROSLY/A60", "AROSLY/C90"},
		},
		{
			name:     "cross fix then then-descend",
			input:    []string{"CROSLY/A60", "TD30"},
			expected: []string{"CROSLY/A60", "AROSLY/D30"},
		},
		{
			name:     "standalone descend unchanged",
			input:    []string{"D30"},
			expected: []string{"D30"},
		},
		{
			name:     "cross fix then speed unchanged",
			input:    []string{"CROSLY/A60", "S210"},
			expected: []string{"CROSLY/A60", "S210"},
		},
		{
			name:     "cross fix then direct-to-fix unchanged",
			input:    []string{"CROSLY/A60", "DROSLY"},
			expected: []string{"CROSLY/A60", "DROSLY"},
		},
		{
			name:     "climb is not a crossing and the later altitude replaces it",
			input:    []string{"C90", "D30"},
			expected: []string{"D30"},
		},
		{
			name:     "cleared approach unchanged",
			input:    []string{"CI9L", "D30"},
			expected: []string{"CI9L", "D30"},
		},
		{
			name:     "cross fix at or above then descend",
			input:    []string{"CJOBAS/A57+", "D30"},
			expected: []string{"CJOBAS/A57+", "AJOBAS/D30"},
		},
		{
			name:     "cross fix at or below then climb",
			input:    []string{"CJOBAS/A57-", "C90"},
			expected: []string{"CJOBAS/A57-", "AJOBAS/C90"},
		},
		{
			name:     "only transforms immediately following command",
			input:    []string{"CROSLY/A60", "D30", "D20"},
			expected: []string{"CROSLY/A60", "AROSLY/D30", "D20"},
		},
		{
			name:     "multiple cross-fix commands",
			input:    []string{"CROSLY/A60", "D30", "CJOBAS/A57+", "D20"},
			expected: []string{"CROSLY/A60", "AROSLY/D30", "CJOBAS/A57+", "AJOBAS/D20"},
		},
		{
			name:     "single command unchanged",
			input:    []string{"CROSLY/A60"},
			expected: []string{"CROSLY/A60"},
		},
		{
			name:     "cross distance then descend unchanged",
			input:    []string{"CDETGY/5W/A30", "D20"},
			expected: []string{"CDETGY/5W/A30", "D20"},
		},
		{
			name:     "cross fix altitude and speed still coalesces",
			input:    []string{"CROSLY/A60/S250", "D20"},
			expected: []string{"CROSLY/A60/S250", "AROSLY/D20"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Make a copy so we don't modify test data
			input := make([]string, len(tt.input))
			copy(input, tt.input)
			got := compose(input, &Aircraft{})
			if len(got) != len(tt.expected) {
				t.Fatalf("got %v, want %v", got, tt.expected)
			}
			for i := range got {
				if got[i] != tt.expected[i] {
					t.Errorf("got %v, want %v", got, tt.expected)
					break
				}
			}
		})
	}
}

// Forms that the speech recognizer writes, and instructions around them.
func TestRecognizerForms(t *testing.T) {
	t.Parallel()

	arrival := map[string]Aircraft{
		"Southwest 510": {
			Callsign:            "SWA510",
			State:               "arrival",
			CandidateApproaches: map[string]string{"ILS Runway 30": "I30", "RNAV Y Runway 30": "RY30"},
			CandidateVisualApproaches: map[string]string{
				"visual approach runway two five left":  "25L",
				"visual approach runway one zero left":  "10L",
				"visual approach runway one zero right": "10R",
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
			name:       "rwy for runway",
			transcript: "Southwest 510 expect ILS rwy three zero",
			aircraft:   arrival,
			expected:   "SWA510 EI30",
		},
		{
			name:       "hesitation before a visual runway",
			transcript: "Southwest 510 expect a visual approach ah two five left",
			aircraft:   arrival,
			expected:   "SWA510 EVA25L",
		},
		{
			name:       "cleared visual with a runway that does not single one out",
			transcript: "Southwest 510 cleared visual approach runway one zero",
			aircraft:   arrival,
			expected:   "SWA510 SAYAGAIN/APPROACH",
		},
		{
			name:       "correction of a restarted approach clearance",
			transcript: "Southwest 510 maintain three thousand until established cleared ILS correction cleared RNAV Yankee runway three zero approach",
			aircraft:   arrival,
			expected:   "SWA510 A30 CRY30",
		},
		{
			name:       "climb via the SID with except lost",
			transcript: "United 52 climb via SID maintain flight level one niner zero",
			aircraft:   map[string]Aircraft{"United 52": {Callsign: "UAL52", State: "departure", Altitude: 4000}},
			expected:   "UAL52 CVS/A190",
		},
		{
			name:       "SID written as six",
			transcript: "United 52 climb via six",
			aircraft:   map[string]Aircraft{"United 52": {Callsign: "UAL52", State: "departure", Altitude: 4000}},
			expected:   "UAL52 CVS",
		},
		{
			name:       "one-character identifier before a distance",
			transcript: "Powergrid four seventeen miles from the marker turn left heading one three zero",
			aircraft:   map[string]Aircraft{"Powergrid four": {Callsign: "PWR4", State: "arrival", Heading: 200}},
			expected:   "PWR4 L130",
		},
		{
			name:       "exact number and part of the name beat the name and part of the number",
			transcript: "American eight sixteen heavy turn right heading zero nine zero",
			aircraft: map[string]Aircraft{
				"AmeriJet eight 16 heavy": {Callsign: "AJT816", State: "arrival", AircraftType: "B763"},
				"American 16 71":          {Callsign: "AAL1671", State: "arrival", AircraftType: "B738"},
			},
			expected: "AJT816 R090",
		},
	}
	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Fatal(err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestSTTErrorRecovery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "phonetic numbers in callsign",
			transcript: "American fife niner tree six descended and maintained 8000",
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936", Altitude: 12000, State: "arrival"},
			},
			expected: "AAL5936 D80",
		},
		{
			name:       "garbage word at start of transcript",
			transcript: "Lass China Southern 940 heavy fly heading 180",
			aircraft: map[string]Aircraft{
				"China Southern 940 heavy": {Callsign: "CSN940", State: "arrival"},
			},
			expected: "CSN940 H180",
		},
		{
			name:       "fight instead of flight (STT error)",
			transcript: "American 49 maintain fight level two one zero",
			aircraft: map[string]Aircraft{
				"American 49": {Callsign: "AAL49", Altitude: 25000, State: "overflight"},
			},
			expected: "AAL49 A210",
		},
		{
			name:       "climin instead of climb and (STT error)",
			transcript: "November 355UC proceed direct Forpe climin maintain flight level two one zero",
			aircraft: map[string]Aircraft{
				"November 355UC": {Callsign: "N355UC", Altitude: 15000, State: "overflight", Fixes: map[string]string{"Forpe": "FORPE"}},
			},
			expected: "N355UC DFORPE C210",
		},
		{
			name:       "clementine instead of climb and maintain (STT error)",
			transcript: "November 355UC Clementine 10000",
			aircraft: map[string]Aircraft{
				"November 355UC": {Callsign: "N355UC", Altitude: 5000, State: "departure"},
			},
			expected: "N355UC C100",
		},
		{
			// "niner" garbles the same way outside a flight level, where
			// the confusion entry is the only thing that recovers it.
			name:       "minor instead of niner in a heading (STT error)",
			transcript: "Frontier 5165 turn right heading two minor zero",
			aircraft: map[string]Aircraft{
				"Frontier 5165": {Callsign: "FFT5165", Altitude: 15000, State: "overflight"},
			},
			expected: "FFT5165 R290",
		},
		{
			name:       "con instead of climb (STT error)",
			transcript: "Frontier 5165 con and maintain flight level two one zero",
			aircraft: map[string]Aircraft{
				"Frontier 5165": {Callsign: "FFT5165", Altitude: 15000, State: "overflight"},
			},
			expected: "FFT5165 C210",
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

func TestEdgeCases(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "empty transcript",
			transcript: "",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "",
		},
		{
			name:       "no callsign match",
			transcript: "unintelligible static noise",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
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

func TestParseCommandsBasic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
	}{
		{
			name: "descend command",
			tokens: []Token{
				{Text: "descend", Type: TokenWord},
				{Text: "maintain", Type: TokenWord},
				{Text: "80", Type: TokenAltitude, Value: 80},
			},
			ac:       Aircraft{Altitude: 12000, State: "arrival"},
			expected: []string{"D80"},
		},
		{
			name: "climb command",
			tokens: []Token{
				{Text: "climb", Type: TokenWord},
				{Text: "90", Type: TokenAltitude, Value: 90},
			},
			ac:       Aircraft{Altitude: 5000, State: "departure"},
			expected: []string{"C90"},
		},
		{
			name: "turn left heading",
			tokens: []Token{
				{Text: "turn", Type: TokenWord},
				{Text: "left", Type: TokenWord},
				{Text: "heading", Type: TokenWord},
				{Text: "270", Type: TokenNumber, Value: 270},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"L270"},
		},
		{
			name: "turn right heading",
			tokens: []Token{
				{Text: "turn", Type: TokenWord},
				{Text: "right", Type: TokenWord},
				{Text: "heading", Type: TokenWord},
				{Text: "090", Type: TokenNumber, Value: 90},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"R090"},
		},
		{
			name: "reduce speed",
			tokens: []Token{
				{Text: "reduce", Type: TokenWord},
				{Text: "speed", Type: TokenWord},
				{Text: "250", Type: TokenNumber, Value: 250},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"S250"},
		},
		{
			name: "expedite climb",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "climb", Type: TokenWord},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"EC"},
		},
		{
			name: "expedite descent",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED"},
		},
		{
			name: "expedite descent through altitude",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED50"},
		},
		{
			name: "expedite climb through altitude",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "climb", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "100", Type: TokenAltitude, Value: 100},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"EC100"},
		},
		{
			name: "expedite descend through altitude",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "descend", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED50"},
		},
		{
			name: "expedite descent to altitude",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
				{Text: "to", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival", Altitude: 10000},
			expected: []string{"D50", "ED"},
		},
		{
			name: "best rate descent",
			tokens: []Token{
				{Text: "best", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED"},
		},
		{
			name: "best rate climb",
			tokens: []Token{
				{Text: "best", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "climb", Type: TokenWord},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"EC"},
		},
		{
			name: "best rate descent through altitude",
			tokens: []Token{
				{Text: "best", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED50"},
		},
		{
			name: "good rate descent",
			tokens: []Token{
				{Text: "good", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"GRD"},
		},
		{
			name: "good rate of climb",
			tokens: []Token{
				{Text: "good", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "of", Type: TokenWord},
				{Text: "climb", Type: TokenWord},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"GRC"},
		},
		{
			name: "good rate through altitude",
			tokens: []Token{
				{Text: "good", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"GR50"},
		},
		{
			name: "good rate to altitude",
			tokens: []Token{
				{Text: "good", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "to", Type: TokenWord},
				{Text: "100", Type: TokenAltitude, Value: 100},
			},
			ac:       Aircraft{State: "arrival", Altitude: 15000},
			expected: []string{"D100", "GRD"},
		},
		{
			name: "cross distance direction altitude",
			tokens: []Token{
				{Text: "cross", Type: TokenWord},
				{Text: "5", Type: TokenNumber, Value: 5},
				{Text: "miles", Type: TokenWord},
				{Text: "west", Type: TokenWord},
				{Text: "of", Type: TokenWord},
				{Text: "detgy", Type: TokenWord},
				{Text: "maintain", Type: TokenWord},
				{Text: "30", Type: TokenAltitude, Value: 30},
			},
			ac: Aircraft{
				State: "arrival",
				Fixes: map[string]string{"detgy": "DETGY"},
			},
			expected: []string{"CDETGY/5W/A30"},
		},
		{
			name:     "empty tokens",
			tokens:   []Token{},
			ac:       Aircraft{State: "arrival"},
			expected: nil,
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

func TestParseCommandsThenSequencing(t *testing.T) {
	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
	}{
		{
			name: "speed then descend",
			tokens: []Token{
				{Text: "reduce", Type: TokenWord},
				{Text: "speed", Type: TokenWord},
				{Text: "250", Type: TokenNumber, Value: 250},
				{Text: "then", Type: TokenWord},
				{Text: "descend", Type: TokenWord},
				{Text: "80", Type: TokenAltitude, Value: 80},
			},
			ac:       Aircraft{Altitude: 12000, State: "arrival"},
			expected: []string{"S250", "TD80"},
		},
		{
			name: "descend then speed",
			tokens: []Token{
				{Text: "descend", Type: TokenWord},
				{Text: "80", Type: TokenAltitude, Value: 80},
				{Text: "then", Type: TokenWord},
				{Text: "reduce", Type: TokenWord},
				{Text: "210", Type: TokenNumber, Value: 210},
			},
			ac:       Aircraft{Altitude: 12000, State: "arrival"},
			expected: []string{"D80", "TS210"},
		},
		{
			name: "at altitude triggers then",
			tokens: []Token{
				{Text: "at", Type: TokenWord},
				{Text: "30", Type: TokenAltitude, Value: 30},
				{Text: "reduce", Type: TokenWord},
				{Text: "speed", Type: TokenWord},
				{Text: "180", Type: TokenNumber, Value: 180},
			},
			ac:       Aircraft{Altitude: 5000, State: "arrival"},
			expected: []string{"TS180"},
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

func TestParseCommandsPriorityResolution(t *testing.T) {
	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
		desc     string
	}{
		{
			name: "descend_maintain beats descend (higher priority)",
			tokens: []Token{
				{Text: "descend", Type: TokenWord},
				{Text: "maintain", Type: TokenWord},
				{Text: "80", Type: TokenAltitude, Value: 80},
			},
			ac:       Aircraft{Altitude: 12000, State: "arrival"},
			expected: []string{"D80"},
			desc:     "Both match but descend_maintain (priority 10) wins over descend (priority 5)",
		},
		{
			name: "climb_maintain beats climb (higher priority)",
			tokens: []Token{
				{Text: "climb", Type: TokenWord},
				{Text: "maintain", Type: TokenWord},
				{Text: "100", Type: TokenAltitude, Value: 100},
			},
			ac:       Aircraft{Altitude: 5000, State: "departure"},
			expected: []string{"C100"},
			desc:     "climb_maintain (priority 10) beats climb (priority 5)",
		},
		{
			name: "turn_left_heading beats heading_only",
			tokens: []Token{
				{Text: "turn", Type: TokenWord},
				{Text: "left", Type: TokenWord},
				{Text: "heading", Type: TokenWord},
				{Text: "270", Type: TokenNumber, Value: 270},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"L270"},
			desc:     "turn_left_heading (priority 10) beats heading_only (priority 5)",
		},
		{
			name: "climb_via_sid beats climb",
			tokens: []Token{
				{Text: "climb", Type: TokenWord},
				{Text: "via", Type: TokenWord},
				{Text: "the", Type: TokenWord},
				{Text: "sid", Type: TokenWord},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"CVS"},
			desc:     "climb_via_sid (priority 15) beats climb (priority 5)",
		},
		{
			name: "present_heading beats heading_only",
			tokens: []Token{
				{Text: "present", Type: TokenWord},
				{Text: "heading", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"H"},
			desc:     "present_heading (priority 12) beats heading_only (priority 5)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands, _ := ParseCommands(tt.tokens, tt.ac)
			if len(commands) != len(tt.expected) {
				t.Errorf("%s: got %v, want %v", tt.desc, commands, tt.expected)
				return
			}
			for i := range commands {
				if commands[i] != tt.expected[i] {
					t.Errorf("%s: [%d] = %q, want %q", tt.desc, i, commands[i], tt.expected[i])
				}
			}
		})
	}
}

func BenchmarkDecodeTranscript(b *testing.B) {
	provider := NewTranscriber(nil)
	aircraft := map[string]Aircraft{
		"American 5936": {
			Callsign: "AAL5936",
			Altitude: 12000,
			State:    "arrival",
			Fixes: map[string]string{
				"deer park": "DPK",
				"jenny":     "JENNY",
			},
		},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		provider.DecodeTranscript(aircraft, "American 5936 descend and maintain 8000", "")
	}
}

func BenchmarkDecodeTranscriptComplex(b *testing.B) {
	provider := NewTranscriber(nil)
	aircraft := map[string]Aircraft{
		"JetBlue 789": {
			Callsign: "JBU789",
			Altitude: 15000,
			State:    "arrival",
		},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		provider.DecodeTranscript(aircraft, "JetBlue 789 reduce speed to two five zero then descend and maintain one zero thousand", "")
	}
}

// A word split into "cross" and a fix adds a token to the transcript, and the
// words after it are still read, through the last one.
func TestSplitCrossing(t *testing.T) {
	aircraft := map[string]Aircraft{
		"American 123": {Callsign: "AAL123", Altitude: 9000, State: "arrival", Fixes: map[string]string{"Rhodes": "RHODS"}},
	}
	got, err := NewTranscriber(nil).DecodeTranscript(aircraft, "American 123 crossroads at five thousand", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "AAL123 CRHODS/A50"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The similarity to a target of the grammar is the measured one, both when it
// is first needed and when it is looked up again.
func TestHeardTextSimilarity(t *testing.T) {
	p := thePhraseology()
	for _, text := range []string{"climb", "climate", "maintain", "the", "flighting"} {
		h := p.heardText(text)
		for target, index := range p.targets {
			w := makeVocabWord(target)
			w.index = index
			want := measureSimilarity(text, w)
			if first, again := h.similarity(w), h.similarity(w); first != want || again != want {
				t.Errorf("%q as %q: similarity %v, then %v, want %v", text, target, first, again, want)
			}
		}
	}
}
