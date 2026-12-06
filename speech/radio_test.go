// speech/radio_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"

	"github.com/vmihailenco/msgpack/v5"
)

// A queued transmission is saved to the user's config and read back, so every
// argument type must survive JSON with its type intact; Args is []any, which
// would otherwise return numbers as float64 and named string types as strings.
// It also travels as msgpack, in a sim sent to a server or saved in a session
// log, and has to come back from that intact too.
func TestTransmissionArgsRoundTrip(t *testing.T) {
	db.DB = &db.StaticDatabase{
		Airports:  map[av.ICAOAirportCode]db.Airport{"KJFK": {Name: "John F Kennedy International"}},
		Navaids:   map[string]db.Navaid{"MERIT": {Name: "MERIT"}},
		Callsigns: map[string]string{"AAL": "American"},
	}

	ar := av.MakeAtAltitudeRestriction(8000)
	rt := RadioTransmission{
		Strings: []PhraseFormatString{"{alt} {num} {spd} {hdg} {gf} {mach}", "{airport} {fix} {ch}",
			"{beacon} {freq} {callsign} {altrest}", "{rp} {airway}"},
		Args: [][]any{
			{3000, 5, float32(210), math.MagneticHeading(90), 12, float32(0.75)},
			{av.ICAOAirportCode("KJFK"), "MERIT", "B"},
			{av.Squawk(0o1234), av.NewFrequency(118.9), CallsignArg{Callsign: "AAL123"}, &ar},
			{"Dumbarton bridge", "V1"},
		},
		Type: RadioTransmissionContact,
	}

	b, err := json.Marshal(rt)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var got RadioTransmission
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if !reflect.DeepEqual(rt, got) {
		t.Errorf("round trip changed the transmission:\n got %#v\nwant %#v", got, rt)
	}

	mb, err := msgpack.Marshal(rt)
	if err != nil {
		t.Fatalf("msgpack marshal: %v", err)
	}
	var mgot RadioTransmission
	if err := msgpack.Unmarshal(mb, &mgot); err != nil {
		t.Fatalf("msgpack unmarshal: %v", err)
	}
	if !reflect.DeepEqual(rt, mgot) {
		t.Errorf("msgpack round trip changed the transmission:\n got %#v\nwant %#v", mgot, rt)
	}

	// Rendering the recovered transmission must give the same text; a lost type
	// would leave a formatter with an argument it can't handle.
	for seed := uint64(1); seed <= 20; seed++ {
		r, rgot := rand.Make(), rand.Make()
		r.Seed(seed)
		rgot.Seed(seed)

		want, err := rt.Render(r)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		rd, err := got.Render(rgot)
		if err != nil {
			t.Fatalf("seed %d: recovered transmission: %v", seed, err)
		}
		if rd != want {
			t.Errorf("seed %d: recovered transmission rendered %+v, want %+v", seed, rd, want)
		}
	}
}

// Marshalling has to fail on a type it can't decode; writing something that
// won't read back would corrupt the saved sim instead.
func TestTransmissionUnsaveableArg(t *testing.T) {
	rt := RadioTransmission{
		Strings: []PhraseFormatString{"{num}"},
		Args:    [][]any{{int64(3)}},
	}
	if _, err := json.Marshal(rt); err == nil {
		t.Error("expected an error marshalling an int64 argument")
	}
}

// A mistyped argument is reported and renders nothing, rather than panicking in
// the formatter's type assertion. The error names the phrase that failed, which
// is what the sim shows the controller in place of the lost transmission.
func TestMistypedArgReported(t *testing.T) {
	rt := MakeContactTransmission("departing {airport}", "KFRG") // want an ICAOAirportCode
	r := rand.Make()

	rd, err := rt.Render(r)
	if rd != (Rendering{}) || err == nil {
		t.Errorf("Render with a bad argument = %+v, %v; want nothing and an error", rd, err)
	} else if !strings.Contains(err.Error(), "departing {airport}") {
		t.Errorf("Render error %q doesn't name the phrase that failed", err)
	}
}

// A directive with no argument left is reported rather than silently dropped.
func TestMissingArgReported(t *testing.T) {
	rt := MakeContactTransmission("climbing {alt} for {alt}", 3000)
	if rd, err := rt.Render(rand.Make()); rd != (Rendering{}) || err == nil {
		t.Errorf("Render with a missing argument = %+v, %v; want nothing and an error", rd, err)
	}
}

// The displayed and spoken forms of a transmission pick the same phrasing,
// including after a snippet whose spoken form made random choices of its own.
func TestRenderPicksOnePhrasing(t *testing.T) {
	rt := MakeContactTransmission("[what altitude should we maintain|what altitude do you want us at]")
	rt.Add("{spd}", 210)
	rt.Add("[alpha|bravo|charlie]")

	for seed := uint64(1); seed <= 100; seed++ {
		r := rand.Make()
		r.Seed(seed)
		rd, err := rt.Render(r)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		for _, alts := range [][]string{{"what altitude should we maintain", "what altitude do you want us at"},
			{"alpha", "bravo", "charlie"}} {
			for _, a := range alts {
				if strings.Contains(rd.Written, a) != strings.Contains(rd.Spoken, a) {
					t.Errorf("seed %d: written %q and spoken %q differ on %q", seed, rd.Written, rd.Spoken, a)
				}
			}
		}
	}
}

// An aircraft at an airport below sea level reports zero rather than a
// negative altitude.
func TestAltitudeBelowSeaLevel(t *testing.T) {
	for _, alt := range []any{-5, float32(-114.6), -1200} {
		rd, err := MakeContactTransmission("at {alt}", alt).Render(rand.Make())
		if err != nil {
			t.Fatalf("%v: %v", alt, err)
		}
		if rd.Written != "at 0" || rd.Spoken != "at zero hundred." {
			t.Errorf("%v: written %q spoken %q, want \"at 0\" and \"at zero hundred.\"", alt, rd.Written, rd.Spoken)
		}
	}
}

// An empty alternative in the middle of a phrase leaves no double space
// behind in either rendering.
func TestRenderCollapsesEmptyAlternative(t *testing.T) {
	rt := MakeContactTransmission("on the arrival [at|] {alt}", 12000)
	for seed := uint64(1); seed <= 20; seed++ {
		r := rand.Make()
		r.Seed(seed)
		rd, err := rt.Render(r)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if strings.Contains(rd.Written, "  ") || strings.Contains(rd.Spoken, "  ") {
			t.Errorf("seed %d: double space in written %q or spoken %q", seed, rd.Written, rd.Spoken)
		}
	}
}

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

// Flight numbers are spoken in group form (7110.65 2-4-20a.2).
func TestFlightNumberSpoken(t *testing.T) {
	for id, want := range map[string]string{
		"52":   "52",
		"100":  "one hundred",
		"101":  "one zero one",
		"110":  "one 10",
		"1000": "one thousand",
		"1004": "10 zero four",
		"1100": "11 hundred",
		"1101": "11 zero one",
		"2000": "two thousand",
		"2500": "25 hundred",
		"3015": "30 15",
		// Military serial numbers are said digit by digit per 2-4-17a Numbers Usage.
		"61234": "six one two three four",
	} {
		if got := sayFlightNumber(id); got != want {
			t.Errorf("%s: spoken as %q, want %q", id, got, want)
		}
	}
}

// Registrations are spelled out like N-numbers whether the country prefix
// is letters like TN, a letter and a digit like P4 or a digit and a letter
// like 3A. So are callsigns with no digits like CGABC. Military and airline
// callsigns that start like a registration keep their telephony.
func TestRegistrationSpelledOut(t *testing.T) {
	airline := func(telephony string, formats ...string) av.Airline {
		var al av.Airline
		al.Callsign.Name = telephony
		al.Callsign.CallsignFormats = formats
		return al
	}
	airlines := map[string]av.Airline{"AAL": airline("American", "####"), "A": airline("A", "#####"),
		"A6": airline("Alpha Six", "@@@", "GY#"), "P4": airline("Papa Four", "@@@"), "3A": airline("Three Alpha", "@@@"),
		"TN": airline("Tango November", "###@@"), "HZ": airline("Hotel Zulu", "@@#"), "VV": airline("Navy", "#####"),
		"RP": airline("Romeo Papa", "@####"), "RPA": airline("Brickyard", "####")}
	callsigns := make(map[string]string)
	for icao, al := range airlines {
		callsigns[icao] = al.Callsign.Name
	}
	db.DB = &db.StaticDatabase{Airlines: airlines, Callsigns: callsigns}
	r := rand.Make()
	for _, tc := range []struct{ callsign, written, spoken string }{
		{"CGABC", "CGABC", "charlie golf alpha brahvo charlie"},
		{"XAABC", "XAABC", "x-ray alpha alpha brahvo charlie"},
		{"P4ABC", "P4ABC", "Pahpah four alpha brahvo charlie"},
		{"3AABC", "3AABC", "three alpha alpha brahvo charlie"},
		{"A6GY1", "A6GY1", "alpha six golf yankee one"}, // a literal GY in the format
		{"N12AB", "N12AB", "November one two alpha brahvo"},
		{"AAL12", "American 12", "American 12"},
		{"A61234", "A 61234", "A six one two three four"}, // USAF rather than the UAE's A6
		{"TN123AB", "TN123AB", "tango November one two three alpha brahvo"},
		{"HZAB1", "HZAB1", "hotel zulu alpha brahvo one"},
		{"VV12345", "Navy 12345", "Navy one two three four five"},
		{"RPC1234", "RPC1234", "Romeo Pahpah charlie one two three four"},
		{"RPA1234", "Brickyard 1234", "Brickyard 12 34"}, // Republic rather than the Philippines' RP
	} {
		arg := CallsignArg{Callsign: av.ADSBCallsign(tc.callsign)}
		if got, err := (CallsignSnippetFormatter{}).Written(arg); err != nil || got != tc.written {
			t.Errorf("%s: written as %q (%v), want %q", tc.callsign, got, err, tc.written)
		}
		if got, err := (CallsignSnippetFormatter{}).Spoken(r, arg); err != nil || got != tc.spoken {
			t.Errorf("%s: spoken as %q (%v), want %q", tc.callsign, got, err, tc.spoken)
		}
		if got := GetCallsignSpoken(tc.callsign, ""); !strings.EqualFold(got, tc.spoken) {
			t.Errorf("%s: GetCallsignSpoken() = %q, want %q", tc.callsign, got, tc.spoken)
		}
	}

	if got, want := GetCallsignSpoken("P4ABC", "B"), "pahpah four alpha brahvo charlie heavy"; got != want {
		t.Errorf("P4ABC heavy: GetCallsignSpoken() = %q, want %q", got, want)
	}
	arg := CallsignArg{Callsign: "P4ABC", IsEmergency: true}
	if got, err := (CallsignSnippetFormatter{}).Written(arg); err != nil || got != "P4ABC (emergency)" {
		t.Errorf("P4ABC emergency: written as %q (%v), want %q", got, err, "P4ABC (emergency)")
	}
}

func TestApproachTelephony(t *testing.T) {
	for _, tc := range []struct{ name, spoken string }{
		{"ILS Runway 22L", "I L S runway two two left"},
		{"RNAV Z Runway 13L", "r-nav zulu runway one three left"},
		{"LDA Runway 35", "L D eigh runway three five"},
		{"GLS Runway 28R", "G L S runway two eight right"},
		{"RNAV RNP Runway 18L", "r-nav R N P runway one eight left"},
		{"VOR DME Runway 23L", "V O R D M E runway two three left"},
		{"NDB Runway 34", "N D B runway three four"},
		{"Localizer Back Course Runway 2L", "Localizer Back Course runway two left"},
		{"RNAV (GPS)-C (Circling) Runway 31", "r-nav charlie runway three one"},
		{"RNAV Visual Runway 25 (TF)", "r-nav Visual runway two five"},
	} {
		if got := GetApproachTelephony(tc.name); got != tc.spoken {
			t.Errorf("%q: got %q, want %q", tc.name, got, tc.spoken)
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
