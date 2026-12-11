// aviation/procedures_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"strings"
	"testing"
)

func TestRouteSTAR(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{
		Airports: map[ICAOAirportCode]testAirport{
			"KSAN": {Id: "KSAN", LocalCode: "SAN", STARs: map[string]STAR{"LUCKI1": {}}},
			"KJFK": {Id: "KJFK", LocalCode: "JFK", STARs: map[string]STAR{"LENDY6": {}, "PARCH4": {}}},
			"KFLL": {Id: "KFLL", LocalCode: "FLL", STARs: map[string]STAR{"CUUDA4": {}}},
		},
		Airways: map[string][]Airway{"Q86": nil, "J121": nil},
	}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route       string
		icao        ICAOAirportCode
		star, entry string
	}{
		{"KORD PIPPN PWE PLNDL Q86 TTRUE LUCKI1 KSAN", "KSAN", "LUCKI1", "TTRUE"},
		// The route files a stale revision of the STAR.
		{"KORD TTRUE LUCKI2 KSAN", "KSAN", "LUCKI1", "TTRUE"},
		// The token ahead of the STAR is an airway, not an entry fix.
		{"KORD PWE Q86 LUCKI1 KSAN", "KSAN", "LUCKI1", ""},
		// No trailing airport token, and the airport in its 3-letter form.
		{"PMM ELX LENDY6", "KJFK", "LENDY6", "ELX"},
		{"EWR WHITE Q409 MAJIK CUUDA3 FLL", "KFLL", "CUUDA4", "MAJIK"},
		// Routes that end with a plain fix or an airway name no STAR.
		{"CAMRN ROBER KJFK", "KJFK", "", ""},
		{"LGA V16 J121 KJFK", "KJFK", "", ""},
		// A procedure the airport doesn't chart names no STAR.
		{"KORD TTRUE LUCKI1 KJFK", "KJFK", "", ""},
	} {
		star, entry := RouteSTAR(testLocator{}, tc.route, tc.icao)
		if star != tc.star || entry != tc.entry {
			t.Errorf("RouteSTAR(testLocator{}, %q, %s) = %q, %q; want %q, %q",
				tc.route, tc.icao, star, entry, tc.star, tc.entry)
		}
	}
}

func TestTrimDepartureAirportTokens(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{
		Airports: map[ICAOAirportCode]testAirport{
			"5A8":  {Id: "5A8", LocalCode: "5A8"},
			"KDRA": {Id: "KDRA", LocalCode: "NV65"},
			"KJFK": {Id: "KJFK", LocalCode: "JFK"},
			"KMTJ": {Id: "KMTJ", LocalCode: "MTJ"},
			"KOAK": {Id: "KOAK", LocalCode: "OAK"},
			"KSEA": {Id: "KSEA", LocalCode: "SEA"},
			"PABE": {Id: "PABE", LocalCode: "BET"},
			"PANC": {Id: "PANC", LocalCode: "ANC"},
			"PHKO": {Id: "PHKO", LocalCode: "KOA"},
			"PHOG": {Id: "PHOG", LocalCode: "OGG"},
		},
		Airways: map[string][]Airway{"J133": nil, "J501": nil, "V5": nil, "V23": nil, "V361": nil},
	}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route string
		icao  ICAOAirportCode
		want  string
	}{
		{"KJFK DEEZZ6 CANDR J60 DJB", "KJFK", "DEEZZ6 CANDR J60 DJB"},
		// The origin's id sits behind the SID token.
		{"MAUI5 OGG LNY JULLE5", "PHOG", "MAUI5 LNY JULLE5"},
		{"OGG LNY JULLE5", "PHOG", "LNY JULLE5"},
		{"OAK6 OAK DEDHD RBL LMT HAWKZ8", "KOAK", "OAK6 DEDHD RBL LMT HAWKZ8"},
		{"BET GASTO", "PABE", "GASTO"},
		// The first BET names the airport; the second is the VOR, J501's entry.
		{"BET BET J501 SQA AMOTT4", "PABE", "BET J501 SQA AMOTT4"},
		// The id doubles as the VOR that enters the airway.
		{"MTJ2 MTJ V361 ICIES V484 HAQHY SSKII4", "KMTJ", "MTJ2 MTJ V361 ICIES V484 HAQHY SSKII4"},
		{"KOA V5 MYNAH V11 UPP", "PHKO", "KOA V5 MYNAH V11 UPP"},
		// An airway with nothing after it can never expand, so its entry is
		// no reason to keep the airport token.
		{"MONTN2 SEA V23", "KSEA", "MONTN2 V23"},
		// TED is a navaid on Anchorage's field, not an id of the airport; it
		// is flown (the TURN8 initial climb goes to it) and stays.
		{"TED SQA VIDDA V319 WEEKE BET", "PANC", "TED SQA VIDDA V319 WEEKE BET"},
		{"ANC TED ELLAM OMSUN", "PANC", "TED ELLAM OMSUN"},
		{"TED", "PANC", "TED"},
		// Plenty of airport ids end in a digit; one of those names the
		// airport, not a procedure.
		{"NV65 BTY MISEN", "KDRA", "BTY MISEN"},
		{"5A8 AKN", "5A8", "AKN"},
		{"", "PHOG", ""},
	} {
		got := strings.Join(TrimDepartureAirportTokens(testLocator{}, strings.Fields(tc.route), tc.icao), " ")
		if got != tc.want {
			t.Errorf("TrimDepartureAirportTokens(testLocator{}, %q, %s) = %q, want %q", tc.route, tc.icao, got, tc.want)
		}
	}
}

func TestTrimDestinationAirportTokens(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{
		Airports: map[ICAOAirportCode]testAirport{
			"KDRA": {Id: "KDRA", LocalCode: "NV65"},
			"KPDX": {Id: "KPDX", LocalCode: "PDX"},
			"PABE": {Id: "PABE", LocalCode: "BET"},
			"PADL": {Id: "PADL", LocalCode: "DLG"},
			"PHTO": {Id: "PHTO", LocalCode: "ITO"},
		},
		Airways: map[string][]Airway{"J501": nil, "V2": nil, "V16": nil, "V319": nil},
	}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct{ route, icao, want string }{
		{"TRUKN2 GRTFL MACHU TMBRS4 PDX", "KPDX", "TRUKN2 GRTFL MACHU TMBRS4"},
		// The token ends an airway: it is V2's exit fix and stays.
		{"PALAY3 LNY V16 UPP V2 ITO", "PHTO", "PALAY3 LNY V16 UPP V2 ITO"},
		// The last BET names the airport; with it gone the next one does
		// too, and neither ends an airway.
		{"TED SQA VIDDA V319 WEEKE BET BET", "PABE", "TED SQA VIDDA V319 WEEKE"},
		// The second BET is J501's exit and stays.
		{"TED J501 BET BET", "PABE", "TED J501 BET"},
		{"ENA DLG DLG", "PADL", "ENA"},
		{"DLG", "PADL", ""},
		// A digit-ending id at the end of the route names the airport, not a
		// procedure.
		{"BTY MISEN NV65", "KDRA", "BTY MISEN"},
		{"", "PHTO", ""},
	} {
		got := strings.Join(TrimDestinationAirportTokens(testLocator{}, strings.Fields(tc.route), ICAOAirportCode(tc.icao)), " ")
		if got != tc.want {
			t.Errorf("TrimDestinationAirportTokens(testLocator{}, %q, %s) = %q, want %q", tc.route, tc.icao, got, tc.want)
		}
	}
}

func TestRouteAltitudeFloor(t *testing.T) {
	atOrAbove := func(fix string, alt float32) Waypoint {
		wp := Waypoint{Fix: fix}
		wp.SetAltitudeRestriction(MakeAtOrAboveAltitudeRestriction(alt))
		return wp
	}
	atOrBelow := func(fix string, alt float32) Waypoint {
		wp := Waypoint{Fix: fix}
		wp.SetAltitudeRestriction(MakeAtOrBelowAltitudeRestriction(alt))
		return wp
	}

	oldDB := testDB
	testDB = testDatabase{
		Airports: map[ICAOAirportCode]testAirport{
			"KSNA": {Id: "KSNA", SIDs: map[string]SID{
				"FINZZ3": {EnrouteTransitions: map[string]WaypointArray{
					"MISEN": {atOrBelow("STREL", 5000), atOrAbove("FINZZ", 10000),
						atOrAbove("ZOOMM", 16000), {Fix: "MISEN"}},
					"NNAVY": {atOrAbove("FINZZ", 10000), {Fix: "NNAVY"}},
				}},
				"HAWWC3": {EnrouteTransitions: map[string]WaypointArray{
					"IKAYE": {atOrBelow("PIJIN", 4000), {Fix: "IKAYE"}},
				}},
			}},
			"KLAS": {Id: "KLAS", STARs: map[string]STAR{
				"RNDRZ4": {
					Transitions: map[string]WaypointArray{
						"MISEN": {atOrAbove("MISEN", 24000), atOrAbove("WATEV", 19000)},
						"EED":   {{Fix: "EED"}, atOrAbove("ZELMA", 19000)},
					},
					// Descent restrictions off the STAR's runway transitions
					// are no constraint on where the flight cruises.
					RunwayWaypoints: map[RunwayID]WaypointArray{
						"RWY19B": {atOrAbove("BUETY", 30000)},
					},
				},
			}},
			// A SID and a STAR with nothing but a common route.
			"KABQ": {Id: "KABQ", SIDs: map[string]SID{
				"ATOMK3": {Common: WaypointArray{atOrAbove("TKILA", 11500), {Fix: "FIREY"}, {Fix: "ATOMK"}}},
			}},
			"KSFO": {Id: "KSFO", STARs: map[string]STAR{
				"SERFR4": {Common: WaypointArray{{Fix: "SERFR"}, atOrAbove("NRRLI", 20000), atOrAbove("FOLET", 8000)}},
			}},
			"KCLT": {Id: "KCLT", STARs: map[string]STAR{
				"BANKR8": {
					Transitions: map[string]WaypointArray{
						"PONZE": {{Fix: "PONZE"}, atOrAbove("TRAKS", 27000), atOrAbove("CRDET", 17000),
							atOrAbove("BANKR", 13000), {Fix: "DEBBT"}},
					},
					Common: WaypointArray{atOrAbove("BANKR", 13000), {Fix: "DEBBT"}},
				},
			}},
			// The CIFP covers no procedures outside the US.
			"EGLL": {Id: "EGLL"},
			// JFK's STARs are open routes with no crossing restrictions.
			"KJFK": {Id: "KJFK", STARs: map[string]STAR{
				"PARCH4": {Transitions: map[string]WaypointArray{"ENE": {{Fix: "ENE"}, {Fix: "PARCH"}}}},
			}},
		},
		Airways: map[string][]Airway{"J146": nil},
	}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route    string
		from, to ICAOAirportCode
		floor    int
	}{
		// The SID requires 16,000 and the STAR 24,000.
		{"FINZZ3 MISEN RNDRZ4", "KSNA", "KLAS", 24000},
		// The route files a stale revision of the SID.
		{"FINZZ2 MISEN RNDRZ4", "KSNA", "KLAS", 24000},
		// An airway between the entry fix and the STAR doesn't hide it.
		{"FINZZ3 MISEN J146 RNDRZ4", "KSNA", "KLAS", 24000},
		// Meeting the STAR nowhere, every way of flying it is at or above the
		// lowest transition's floor.
		{"FINZZ3 NNAVY BLAZN RNDRZ4", "KSNA", "KLAS", 19000},
		// Only the SID has anything to say.
		{"FINZZ3 NNAVY BLAZN LAS", "KSNA", "KLAS", 10000},
		// Leaving the SID partway along a transition, the flight meets only
		// the restrictions up to there.
		{"FINZZ3 ZOOMM BLAZN", "KSNA", "KJFK", 16000},
		{"FINZZ3 FINZZ BLAZN", "KSNA", "KJFK", 10000},
		// Joining the STAR partway along a transition, the flight meets only
		// the restrictions from there on; joining at the common route, only
		// the common route's.
		{"PONZE BANKR8", "KGSP", "KCLT", 27000},
		{"CRDET BANKR BANKR8", "KCAE", "KCLT", 17000},
		{"SOTHH BANKR BANKR8", "KGSP", "KCLT", 13000},
		// A SID with only at-or-below restrictions is no floor at all.
		{"HAWWC3 IKAYE", "KSNA", "KSFO", 0},
		// With no transitions, the common route is the only way to fly the
		// procedure.
		{"ATOMK3 ATOMK", "KABQ", "KLAS", 11500},
		{"ALLRY TUSKY SERFR SERFR4", "EGLL", "KSFO", 20000},
		// No CIFP procedures at the origin, and an open-route STAR.
		{"ALLRY TUSKY ENE PARCH4", "EGLL", "KJFK", 0},
		// A route naming no procedure at all.
		{"BIGGY MIDDL TEUFL", "KJFK", "KLAS", 0},
	} {
		if floor := RouteAltitudeFloor(testLocator{}, tc.route, tc.from, tc.to); floor != tc.floor {
			t.Errorf("%q %s->%s: floor = %d, want %d", tc.route, tc.from, tc.to, floor, tc.floor)
		}
	}
}
