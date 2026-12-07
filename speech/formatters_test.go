// speech/formatters_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/rand"
)

// {dctrl} and {actrl} rename the position in a controller's radio name so that
// a departure is handed to "departure" and an arrival to "approach", whichever
// way the controller happens to be named.
func TestControllerPositionRenaming(t *testing.T) {
	for _, test := range []struct{ phrase, radioName, want string }{
		{"{dctrl}", "New York Approach", "New York Departure"},
		{"{dctrl}", "new york approach", "new york departure"},
		{"{dctrl}", "Boston Departure", "Boston Departure"},
		{"{actrl}", "Boston Departure", "Boston Approach"},
		{"{actrl}", "boston departure", "boston approach"},
		{"{actrl}", "New York Approach", "New York Approach"},
	} {
		rt := MakeContactTransmission(test.phrase, &av.Controller{RadioName: test.radioName})
		rd, err := rt.Render(rand.Make())
		if err != nil {
			t.Errorf("%s with %q: %v", test.phrase, test.radioName, err)
		} else if rd.Written != test.want {
			t.Errorf("%s with %q = %q, want %q", test.phrase, test.radioName, rd.Written, test.want)
		}
	}
}

// A nil controller is reported rather than panicking in the formatter.
func TestNilControllerArgReported(t *testing.T) {
	rt := MakeContactTransmission("{actrl}", (*av.Controller)(nil))
	if rd, err := rt.Render(rand.Make()); rd != (Rendering{}) || err == nil {
		t.Errorf("Render with a nil controller = %+v, %v; want nothing and an error", rd, err)
	}
}

func TestFrequencySpoken(t *testing.T) {
	// Each frequency should give exactly these spoken forms, in particular
	// keeping the leading zero of fractions below .10.
	for _, fs := range []struct {
		f       av.Frequency
		spokens []string
	}{
		{f: av.Frequency(127050), spokens: []string{"27 zero five", "one 27 point zero five",
			"27 point zero five", "one two seven point zero five"}},
		{f: av.Frequency(118075), spokens: []string{"18 zero seven", "one 18 point zero seven",
			"18 point zero seven", "one one eight point zero seven"}},
		{f: av.Frequency(121900), spokens: []string{"21 90", "one 21 point 9", "21 point 9",
			"one two one point niner"}},
		{f: av.Frequency(133450), spokens: []string{"33 45", "one 33 point 45", "33 point 45",
			"one three three point four five"}},
		{f: av.Frequency(128000), spokens: []string{"28 zero", "one 28 point zero", "28 point zero",
			"one two eight point zero"}},
	} {
		r := rand.Make()
		var got []string
		for seed := range 100 {
			r.Seed(uint64(seed))
			s, err := (FrequencySnippetFormatter{}).Spoken(r, fs.f)
			if err != nil {
				t.Fatalf("%v: %v", fs.f, err)
			}
			if !slices.Contains(got, s) {
				got = append(got, s)
			}
		}
		slices.Sort(got)
		want := slices.Sorted(slices.Values(fs.spokens))
		if !slices.Equal(got, want) {
			t.Errorf("Frequency %s spoken forms %q; expected %q", fs.f, got, want)
		}
	}
}

func TestAirwaySpoken(t *testing.T) {
	r := rand.Make()
	for id, want := range map[string]string{
		"V1":   "victor one",
		"V16":  "victor 16",
		"J80":  "jay 80",
		"T123": "tango one 23",
		"Q42":  "cue 42",
		"V1R":  "victor one Romeo",
	} {
		got, err := AirwaySnippetFormatter{}.Spoken(r, id)
		if err != nil {
			t.Errorf("%s: %v", id, err)
		} else if got != want {
			t.Errorf("%s: spoken as %q, want %q", id, got, want)
		}
	}
}

func TestApproachSpokenAcronyms(t *testing.T) {
	for _, tc := range []struct{ name, prefix string }{
		{"ILS Runway 22L", "I L S"},
		{"RNAV Z Runway 13L", "r-nav zulu"},
		{"LDA Runway 35", "L D eigh"},
		{"VOR DME Runway 23L", "V O R D M E"},
		{"TACAN Runway 36", "tacan"},
		{"VOR/DME Runway 31", "V O R D M E"},
		{"HI-TACAN Runway 36", "high tacan"},
		{"RNAV-A (Circling) Runway 34", "r-nav alpha"},
		{"RNAV (GPS)-C (Circling) Runway 31", "r-nav charlie"},
		{"RNAV Visual Runway 25 (TF)", "r-nav Visual"},
	} {
		got, err := (ApproachSnippetFormatter{}).Spoken(rand.Make(), tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(got, tc.prefix+" ") {
			t.Errorf("%q: got %q, want it to start with %q", tc.name, got, tc.prefix)
		}
	}
}

// TestAircraftTypeArticle checks that the article before each way to say or
// write an aircraft type suits how it is said.
func TestAircraftTypeArticle(t *testing.T) {
	for name, want := range map[string]string{
		"skyhawk":               "a",
		"king air ninety":       "a",
		"B E thirty-six":        "a",
		"T-B-M":                 "a",
		"Boeing 737-800":        "a",
		"CRJ 900":               "a",
		"PC 12":                 "a",
		"Honda-jet":             "a",
		"Airbus A320":           "an",
		"aerostar":              "an",
		"Embraer 175":           "an",
		"R-V ten":               "an",
		"S-R 22":                "an",
		"M 20":                  "an",
		"I-A-I westwind":        "an",
		"E-R-J one thirty-five": "an",
		"MD 500":                "an",
	} {
		if got := indefiniteArticle(name); got != want {
			t.Errorf("%q: got %q, want %q", name, got, want)
		}
	}
}
