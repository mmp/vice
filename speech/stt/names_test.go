// speech/stt/names_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"testing"

	"github.com/mmp/vice/math"
)

func TestSpelledFixNames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "direct fix with thats spelling",
			transcript: "American 123 proceed direct Deer Park thats delta papa kilo",
			aircraft: map[string]Aircraft{
				"American 123": {
					Callsign: "AAL123",
					State:    "arrival",
					Fixes: map[string]string{
						"deer park": "DPK",
						"merit":     "MERIT",
					},
				},
			},
			expected: "AAL123 DDPK",
		},
		{
			name:       "direct fix with spelling no trigger word",
			transcript: "Delta 456 direct Cameron charlie alpha mike romeo november",
			aircraft: map[string]Aircraft{
				"Delta 456": {
					Callsign: "DAL456",
					State:    "arrival",
					Fixes: map[string]string{
						"cameron": "CAMRN",
						"merit":   "MERIT",
					},
				},
			},
			expected: "DAL456 DCAMRN",
		},
		{
			name:       "spelling corrects garbled fix name",
			transcript: "United 789 direct Cameroon thats charlie alpha mike romeo november",
			aircraft: map[string]Aircraft{
				"United 789": {
					Callsign: "UAL789",
					State:    "arrival",
					Fixes: map[string]string{
						"cameron": "CAMRN",
					},
				},
			},
			expected: "UAL789 DCAMRN",
		},
		{
			name:       "spelling with spelled trigger word",
			transcript: "Southwest 100 proceed direct carmel spelled charlie alpha romeo mike lima",
			aircraft: map[string]Aircraft{
				"Southwest 100": {
					Callsign: "SWA100",
					State:    "arrival",
					Fixes: map[string]string{
						"carmel": "CARML",
					},
				},
			},
			expected: "SWA100 DCARML",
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

func TestExtractFix(t *testing.T) {
	fixes := map[string]string{
		"jenny":     "JENNY",
		"deer park": "DPK",
		"pucky":     "PUCKY",
		"gayel":     "GAYEL",
		"snine":     "SNINE",
		"S Four":    "SFOUR",
	}

	tests := []struct {
		name         string
		tokens       []Token
		expectedFix  string
		expectedCons int
	}{
		{
			name: "exact match",
			tokens: []Token{
				{Text: "jenny", Type: TokenWord},
			},
			expectedFix:  "JENNY",
			expectedCons: 1,
		},
		{
			name: "multi-word fix",
			tokens: []Token{
				{Text: "deer", Type: TokenWord},
				{Text: "park", Type: TokenWord},
			},
			expectedFix:  "DPK",
			expectedCons: 2,
		},
		{
			name: "fuzzy match",
			tokens: []Token{
				{Text: "jenney", Type: TokenWord},
			},
			expectedFix:  "JENNY",
			expectedCons: 1,
		},
		{
			name: "vowel normalization (gail -> gayel)",
			tokens: []Token{
				{Text: "gail", Type: TokenWord},
			},
			expectedFix:  "GAYEL",
			expectedCons: 1,
		},
		{
			// Normalization digitizes the spoken number, so the fix's
			// number word is only recoverable by spelling it back out.
			name: "digitized number word (s 9 -> snine)",
			tokens: []Token{
				{Text: "s", Type: TokenWord},
				{Text: "9", Type: TokenNumber, Value: 9},
			},
			expectedFix:  "SNINE",
			expectedCons: 2,
		},
		{
			name: "digitized number word matching a spelled-out name (s 4 -> S Four)",
			tokens: []Token{
				{Text: "s", Type: TokenWord},
				{Text: "4", Type: TokenNumber, Value: 4},
			},
			expectedFix:  "SFOUR",
			expectedCons: 2,
		},
		{
			name:         "number that isn't a fix",
			tokens:       []Token{{Text: "180", Type: TokenNumber, Value: 180}},
			expectedFix:  "",
			expectedCons: 0,
		},
		{
			name:         "no match",
			tokens:       []Token{{Text: "xyz", Type: TokenWord}},
			expectedFix:  "",
			expectedCons: 0,
		},
		{
			name:         "empty tokens",
			tokens:       []Token{},
			expectedFix:  "",
			expectedCons: 0,
		},
		// Spelling correction tests
		{
			name: "spelling with thats trigger - deer park thats delta papa kilo",
			tokens: []Token{
				{Text: "deer", Type: TokenWord},
				{Text: "park", Type: TokenWord},
				{Text: "thats", Type: TokenWord},
				{Text: "delta", Type: TokenWord},
				{Text: "papa", Type: TokenWord},
				{Text: "kilo", Type: TokenWord},
			},
			expectedFix:  "DPK",
			expectedCons: 6, // all tokens consumed
		},
		{
			name: "spelling confirms match - jenny thats juliet echo november november yankee",
			tokens: []Token{
				{Text: "jenny", Type: TokenWord},
				{Text: "thats", Type: TokenWord},
				{Text: "juliet", Type: TokenWord},
				{Text: "echo", Type: TokenWord},
				{Text: "november", Type: TokenWord},
				{Text: "november", Type: TokenWord},
				{Text: "yankee", Type: TokenWord},
			},
			expectedFix:  "JENNY",
			expectedCons: 7, // all tokens consumed
		},
		{
			name: "spelling without trigger - pucky papa uniform charlie kilo yankee",
			tokens: []Token{
				{Text: "pucky", Type: TokenWord},
				{Text: "papa", Type: TokenWord},
				{Text: "uniform", Type: TokenWord},
				{Text: "charlie", Type: TokenWord},
				{Text: "kilo", Type: TokenWord},
				{Text: "yankee", Type: TokenWord},
			},
			expectedFix:  "PUCKY",
			expectedCons: 6, // all tokens consumed
		},
		{
			name: "spelling overrides garbled spoken name",
			tokens: []Token{
				{Text: "deerpak", Type: TokenWord}, // garbled "deer park"
				{Text: "thats", Type: TokenWord},
				{Text: "delta", Type: TokenWord},
				{Text: "papa", Type: TokenWord},
				{Text: "kilo", Type: TokenWord},
			},
			expectedFix:  "DPK",
			expectedCons: 5, // all tokens consumed
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fix, _, consumed := extractFix(tt.tokens, fixes)
			if fix != tt.expectedFix {
				t.Errorf("extractFix() fix = %q, want %q", fix, tt.expectedFix)
			}
			if consumed != tt.expectedCons {
				t.Errorf("extractFix() consumed = %d, want %d", consumed, tt.expectedCons)
			}
		})
	}
}

func TestFixNames(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		fixes    map[string]string
		words    string
		expected string
	}{
		// Where only a fix can be said, a word that faintly resembles one
		// fix and no other is that fix.
		{"faint name after cleared", map[string]string{"Biggy": "BIGGY", "Copes": "COPES", "Modena": "MXE"},
			"cleared up bergy climb and maintain one seven thousand", "DBIGGY C170"},
		{"faint name that two fixes resemble", map[string]string{"Vocus": "VOCUS", "Boston": "KBOS"},
			"maintain one seven zero knots until voci", "S170"},
		{"faint name of a fix that was named before", map[string]string{"Vocus": "VOCUS", "Boston": "KBOS"},
			"two miles from vocus maintain one seven zero knots until voci", "S170/UVOCUS"},
		// A word that sounds like a whole name is not another name cut
		// short.
		{"whole name over a name cut short", map[string]string{"Berei": "BEREI", "Bruin": "BRUWN"},
			"proceed direct brea", "DBEREI"},
		// An identifier that starts with consonants that cannot be said
		// together.
		{"identifier read as a word", map[string]string{"Shee": "KSHEE", "Cashen": "CASHN"},
			"turn left direct kishi", "LDKSHEE"},
		{"altitude at a fix without a verb", map[string]string{"Ladle": "LADLE"},
			"direct ladle at ladle six thousand", "DLADLE ALADLE/D60"},
		{"proceed direct written as one word", map[string]string{"Greki": "GREKI"},
			"procedure at greki descend and maintain six thousand", "DGREKI D60"},
		// The recognizer writes an identifier with letters left out.
		{"identifier with letters left out", map[string]string{"Gwyn": "GYWNN", "Chicken": "CHKNN", "Riddle": "RIDDL"},
			"proceed direct gwn", "DGYWNN"},
		{"letters that two identifiers hold", map[string]string{"Gwyn": "GYWNN", "Gowns": "GOWNS"},
			"proceed direct gwn", "SAYAGAIN/FIX"},
		// The heading after "depart" is for after the fix, so it is not
		// flown when the fix is not known.
		{"depart and a fix", map[string]string{"Sweet": "SWEET", "Bolts": "BOLTS"},
			"depart sweet heading zero nine zero", "DSWEET/H090"},
		{"depart with no fix written", map[string]string{"Sweet": "SWEET", "Bolts": "BOLTS"},
			"depart heading one eight zero", "SAYAGAIN/FIX"},
		{"depart and a fix that was not understood", map[string]string{"Sweet": "SWEET", "Bolts": "BOLTS"},
			"depart marshaller heading zero nine zero", "SAYAGAIN/FIX"},
		{"depart joined to the fix", map[string]string{"Cliffy": "CLIFY", "Bolts": "BOLTS"},
			"departy heading one zero five", "SAYAGAIN/FIX"},
		// A controller who stumbles says a word again and goes on.
		{"a word of the clearance said again", map[string]string{"Boss": "BOSSS", "Cord": "CORDE"},
			"at bos cleared iah cleared approach", "ABOSSS/C"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ac := Aircraft{State: "arrival", Altitude: 10000, AircraftType: "B738", Fixes: tt.fixes}
			if got := decodeFor(ac, tt.words); got != tt.expected {
				t.Errorf("%q: got %q, want %q", tt.words, got, tt.expected)
			}
		})
	}
}

// TestLikelyFix checks the fix that the prior gives for words that tell
// too little by sound.
func TestLikelyFix(t *testing.T) {
	t.Parallel()

	// north returns the point nm nautical miles north of the aircraft.
	at := math.Point2LL{-80, 35}
	north := func(nm float32) math.Point2LL { return math.Point2LL{at[0], at[1] + nm/60} }
	fixes := map[string]string{"Fiton": "FITON", "Mrpit": "MRPIT", "Hookz": "HOOKZ", "Carwn": "CARWN"}

	// A departure on the heading leg of its SID, with FITON first on its
	// route and near.
	leg := Aircraft{State: stateDeparture, Altitude: 3000, HeadingLeg: true, Position: at, Fixes: fixes,
		RouteWaypoints: []Waypoint{{Fix: "FITON", Location: north(12)}, {Fix: "MRPIT", Location: north(40)},
			{Fix: "HOOKZ", Location: north(90)}, {Fix: "CARWN", Location: north(200)}}}
	// The same aircraft with no position or route in its context.
	bare := Aircraft{State: stateDeparture, Altitude: 3000, Fixes: fixes}
	// One that flies its route, with FITON last on it and far.
	far := leg
	far.HeadingLeg = false
	far.RouteWaypoints = []Waypoint{{Fix: "CARWN", Location: north(12)}, {Fix: "MRPIT", Location: north(40)},
		{Fix: "HOOKZ", Location: north(90)}, {Fix: "FITON", Location: north(200)}}

	// An arrival cleared for an approach whose final approach fix is WOODY.
	cleared := Aircraft{State: stateClearedApproach, Altitude: 4000, Position: at,
		Fixes:          map[string]string{"Adcock": "ADCOK", "Gray": "GRAYY", "Woody": "WOODY"},
		RouteWaypoints: []Waypoint{{Fix: "GRAYY", Location: north(4)}, {Fix: "WOODY", Location: north(9)}},
		ApproachWaypoints: [][]Waypoint{{{Fix: "ADCOK", Location: north(-8), IAF: true}, {Fix: "GRAYY", Location: north(4), IF: true},
			{Fix: "WOODY", Location: north(9), FAF: true}}}}

	// A departure whose route has a fix that the context gives no name for.
	unnamed := Aircraft{State: stateDeparture, Altitude: 9000, AssignedHeading: 360, Position: at,
		Fixes:          map[string]string{"VOLUNTEER": "VXV"},
		RouteWaypoints: []Waypoint{{Fix: "VXV", Location: north(15)}, {Fix: "SITTR", Location: north(60)}}}

	// A departure with a fix whose identifier starts with the letter that
	// was heard.
	letter := Aircraft{State: stateDeparture, Altitude: 5000, Position: at,
		Fixes: map[string]string{"Efram": "EFFRM", "Mishin": "MISHN", "John Wayne Orange County": "KSNA"},
		RouteWaypoints: []Waypoint{{Fix: "EFFRM", Location: north(5)}, {Fix: "MISHN", Location: north(30)},
			{Fix: "KSNA", Location: north(110)}}}

	for _, tt := range []struct {
		name     string
		ac       Aircraft
		words    string
		expected string
	}{
		{"the first fix after a heading leg", leg, "cleared direct flight", "DFITON"},
		{"a letter is not the start of a name", letter, "direct to k wang", "SAYAGAIN/FIX"},
		{"no position in the context", bare, "cleared direct flight", "SAYAGAIN/FIX"},
		{"a fix that is last on the route and far", far, "cleared direct flight", "SAYAGAIN/FIX"},
		{"the final approach fix after until", cleared, "maintain one seven zero knots until willicle", "S170/UWOODY"},
		{"a route fix with no name to say", unnamed, "direct sitter", "SAYAGAIN/FIX"},
	} {
		if got := decodeFor(tt.ac, tt.words); got != tt.expected {
			t.Errorf("%s: %q: got %q, want %q", tt.name, tt.words, got, tt.expected)
		}
	}
}
