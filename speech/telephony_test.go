// speech/telephony_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/rand"
)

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
		{"Visual Runway NE", "Visual runway northeast"},
		{"Visual Runway 4W", "Visual runway four water"},
		{"Visual Runway 4 STOL", "Visual runway four stol"},
		{"Visual Runway 071", "Visual runway zero seven one"},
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
