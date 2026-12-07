// cmd/importflights/endpoints_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"slices"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
)

func TestParseAirportList(t *testing.T) {
	for _, tc := range []struct {
		value    string
		expected []av.ICAOAirportCode
	}{
		{"['KMSP']", []av.ICAOAirportCode{"KMSP"}},
		{"['KACT', 'KAUS', 'KBBD']", []av.ICAOAirportCode{"KACT", "KAUS", "KBBD"}},
		{`["KMSP", "KATL"]`, []av.ICAOAirportCode{"KMSP", "KATL"}},
		{"-", nil},
		{"", nil},
		{"[]", nil},
		{"['KMSP', 'X23']", []av.ICAOAirportCode{"KMSP"}}, // three-character ids aren't ICAO codes
	} {
		if got := parseAirportList(tc.value); !slices.Equal(got, tc.expected) {
			t.Errorf("parseAirportList(%q) = %v, expected %v", tc.value, got, tc.expected)
		}
	}
}

func TestParseRoute(t *testing.T) {
	for _, tc := range []struct {
		value    string
		expected []av.ICAOAirportCode
	}{
		{"KMSP-KSTL", []av.ICAOAirportCode{"KMSP", "KSTL"}},
		{"KMSP-KAUS-KMSP", []av.ICAOAirportCode{"KMSP", "KAUS", "KMSP"}},
		{"-", nil},
		{"", nil},
		{"KMSP-", []av.ICAOAirportCode{"KMSP"}},
	} {
		if got := parseRoute(tc.value); !slices.Equal(got, tc.expected) {
			t.Errorf("parseRoute(%q) = %v, expected %v", tc.value, got, tc.expected)
		}
	}
}

// The three ways an end of a track comes out. at is the aircraft operating at
// the airport.
func at(airport av.ICAOAirportCode) endpoint { return endpoint{airport: airport, atAirport: true} }

// near is an end the flight didn't operate at but began or finished beside, so
// it still says where the far end of someone else's flight was; crossing is one
// the track was only passing, which says nothing at all.
func near(airport av.ICAOAirportCode) endpoint { return endpoint{airport: airport} }
func crossing(airport av.ICAOAirportCode) endpoint {
	return endpoint{airport: airport, enroute: true}
}

func TestResolveEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name                string
		origin, destination trackEnd
		route               []av.ICAOAirportCode
		minRunway           float32
		from, to            endpoint
	}{
		{
			name: "both known", origin: noTrack("KMSP"), destination: noTrack("KSTL"),
			from: at("KMSP"), to: at("KSTL"),
		},
		{
			name: "both known, itinerary ignored", origin: noTrack("KMSP"),
			destination: noTrack("KSTL"), route: []av.ICAOAirportCode{"KORD", "KATL"},
			from: at("KMSP"), to: at("KSTL"),
		},
		{
			name: "origin picked from itinerary", origin: noTrack("KACT", "KAUS", "KBBD"),
			destination: noTrack("KMSP"), route: []av.ICAOAirportCode{"KAUS", "KMSP"},
			from: at("KAUS"), to: at("KMSP"),
		},
		{
			name: "leg picked from round trip", origin: noTrack("KMSP"),
			destination: noTrack("KBOI", "KTWF"), route: []av.ICAOAirportCode{"KMSP", "KBOI", "KMSP"},
			from: at("KMSP"), to: at("KBOI"),
		},
		{
			name: "no track, single leg itinerary", route: []av.ICAOAirportCode{"KMSP", "KSTL"},
			from: at("KMSP"), to: at("KSTL"),
		},
		{
			name: "no track, ambiguous round trip", route: []av.ICAOAirportCode{"KMSP", "KAUS", "KMSP"},
		},
		{
			name:   "ambiguous both ends, nothing to place them with",
			origin: noTrack("KACT", "KAUS"), destination: noTrack("KMSP", "KSTL"),
		},
		{
			// The origin is certain even though the itinerary is about some
			// other flight, so the departure survives; nothing says which of
			// the two destinations it flew to.
			name: "itinerary disagrees with the track", origin: noTrack("KMSP"),
			destination: noTrack("KSTL", "KORD"), route: []av.ICAOAirportCode{"KATL", "KMCO"},
			from: at("KMSP"),
		},
		{
			name: "nothing at all",
		},
		{
			// The flight this whole change is about: a general aviation
			// departure from a cluster of airports, with no itinerary to say
			// which one.
			name:   "clustered origin, on the ground",
			origin: onGround(vanNuys, "KBUR", "KVNY", "KWHP"), destination: noTrack("KMSP"),
			from: at("KVNY"), to: at("KMSP"),
		},
		{
			name:   "clustered origin, low over the field",
			origin: aloft(vanNuys, 1500, "KBUR", "KVNY", "KWHP"), destination: noTrack("KMSP"),
			from: at("KVNY"), to: at("KMSP"),
		},
		{
			// High enough that the track could have started anywhere, so Van
			// Nuys is only good enough to be the far end of someone else's
			// flight.
			name:   "clustered origin, at altitude",
			origin: aloft(vanNuys, 6000, "KBUR", "KVNY", "KWHP"), destination: noTrack("KMSP"),
			from: near("KVNY"), to: at("KMSP"),
		},
		{
			// Without the itinerary coming first this would resolve to Van
			// Nuys, fail the guard, and lose a Burbank departure we have today.
			name:   "itinerary outranks the nearest airport",
			origin: aloft(vanNuys, 6000, "KBUR", "KVNY", "KWHP"), destination: noTrack("KLAS"),
			route: []av.ICAOAirportCode{"KBUR", "KLAS"}, from: at("KBUR"), to: at("KLAS"),
		},
		{
			name:        "both ends ambiguous, each placed on its own",
			origin:      onGround(vanNuys, "KBUR", "KVNY", "KWHP"),
			destination: onGround(minneapolis, "KMSP", "KORD"),
			from:        at("KVNY"), to: at("KMSP"),
		},
		{
			name:   "a candidate the airport database doesn't have is passed over",
			origin: onGround(vanNuys, "KZZZ", "KVNY"), destination: noTrack("KMSP"),
			from: at("KVNY"), to: at("KMSP"),
		},
		{
			// An airport with no neighbors is the one applicable airport for
			// everything that crosses over it, so a lone candidate still has to
			// be at a height something operating there could be at.
			name:   "lone candidate at cruise",
			origin: aloft(vanNuys, 37000, "KVNY"), destination: noTrack("KMSP"),
			from: crossing("KVNY"), to: at("KMSP"),
		},
		{
			name:   "lone candidate climbing out",
			origin: aloft(vanNuys, 5000, "KVNY"), destination: noTrack("KMSP"),
			from: at("KVNY"), to: at("KMSP"),
		},
		{
			// Low enough not to be enroute, but far enough away that the track
			// stopped somewhere else entirely. Minneapolis is the only airport
			// the source found, and the flight never reached it.
			name:   "lone candidate a long way off",
			origin: onGround(vanNuys, "KVNY"), destination: aloft(offMinneapolis, 10000, "KMSP"),
			from: at("KVNY"), to: crossing("KMSP"),
		},
		{
			// Coverage ended on final to Harrisburg's runway 13, low over
			// Capital City a few miles out. The itinerary says Harrisburg, and
			// a track that ended in the air has nothing to say against it.
			name:   "low over a small field on another airport's final",
			origin: noTrack("KORD"), destination: aloft(harrisburgFinal13, 1100, "KMDT", "KCXY"),
			route: []av.ICAOAirportCode{"KORD", "KMDT"}, from: at("KORD"), to: at("KMDT"),
		},
		{
			name:   "on the ground at the small field despite the itinerary",
			origin: noTrack("KORD"), destination: onGround(capitalCity, "KMDT", "KCXY"),
			route: []av.ICAOAirportCode{"KORD", "KMDT"}, from: at("KORD"), to: at("KCXY"),
		},
		{
			// Without an itinerary the nearest airport is all there is to go on.
			name:   "low over a small field with no itinerary",
			origin: noTrack("KORD"), destination: aloft(harrisburgFinal13, 1100, "KMDT", "KCXY"),
			from: at("KORD"), to: at("KCXY"),
		},
		{
			// Capital City's 5,000-foot runway is too short for a heavy, and
			// Harrisburg is close enough that the track plausibly ended there.
			name:   "a heavy low over a small field with no itinerary",
			origin: noTrack("KORD"), destination: aloft(harrisburgFinal13, 1100, "KMDT", "KCXY"),
			minRunway: 5200, from: at("KORD"), to: at("KMDT"),
		},
		{
			name:   "a large jet low over a small field with no itinerary",
			origin: noTrack("KORD"), destination: aloft(harrisburgFinal13, 1100, "KMDT", "KCXY"),
			minRunway: 3700, from: at("KORD"), to: at("KCXY"),
		},
		{
			// Harrisburg is more than five miles off, so nothing says the
			// flight was going there.
			name:   "a heavy low over a small field with no long runway nearby",
			origin: noTrack("KORD"), destination: aloft(westOfCapitalCity, 1100, "KMDT", "KCXY"),
			minRunway: 5200, from: at("KORD"), to: at("KCXY"),
		},
		{
			// Los Angeles to Mexico City, whose track fades over Sonora with
			// Guaymas the one airport underneath. The itinerary knows where it
			// was going and the track has nothing to say against it.
			name:   "the far end faded mid-flight",
			origin: onGround(vanNuys, "KVNY"), destination: aloft(minneapolis, 35000, "KMSP"),
			route: []av.ICAOAirportCode{"KVNY", "KLAS"}, from: at("KVNY"), to: at("KLAS"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to := resolveEndpoints(tc.origin, tc.destination, tc.route, testAirports, tc.minRunway)
			if from != tc.from || to != tc.to {
				t.Errorf("got %+v -> %+v, expected %+v -> %+v", from, to, tc.from, tc.to)
			}
		})
	}
}

func TestParseTrackEnd(t *testing.T) {
	// A track end the source data has nothing for blanks every one of its
	// columns together.
	if e := parseTrackEnd("-", "-", "-", "-"); e.candidates != nil || e.hasPosition ||
		e.hasHeight || e.onGround {
		t.Errorf("an empty track end came out as %+v", e)
	}

	e := parseTrackEnd("['KVNY']", "34.21", "-118.49", "ground")
	if !slices.Equal(e.candidates, []av.ICAOAirportCode{"KVNY"}) {
		t.Errorf("candidates = %v", e.candidates)
	}
	if !e.hasPosition || e.position != (math.Point2LL{-118.49, 34.21}) {
		t.Errorf("position = %v, %v", e.position, e.hasPosition)
	}
	if !e.onGround || e.hasHeight {
		t.Errorf("an aircraft on the ground came out as %+v", e)
	}

	if e := parseTrackEnd("['KVNY']", "34.21", "-118.49", "5675"); !e.hasHeight ||
		e.height != 5675 || e.onGround {
		t.Errorf("an airborne aircraft came out as %+v", e)
	}

	// strconv reads "nan" as a number, and a NaN latitude would poison every
	// distance it was measured against.
	if v, ok := parseFloat("nan"); ok {
		t.Errorf(`parseFloat("nan") = %v, %v; expected it to be refused`, v, ok)
	}
	if e := parseTrackEnd("['KVNY']", "nan", "nan", "nan"); e.hasPosition || e.hasHeight {
		t.Errorf("a track end of NaNs came out as %+v", e)
	}
}

// testAirports is an airport database with just enough in it to import: a
// couple of US airports, one abroad, and the made-up ones the Academy flies,
// which carry no country of their own just as custom_airports.json leaves them.
var testAirports = map[av.ICAOAirportCode]db.Airport{
	"KMSP": {Country: "US", Elevation: 841, Location: math.Point2LL{-93.22, 44.88}},
	"KORD": {Country: "US", Elevation: 672, Location: math.Point2LL{-87.90, 41.98}},
	"KEWR": {Country: "US", Elevation: 18, Location: math.Point2LL{-74.17, 40.69}},
	"KTEB": {Country: "US", Elevation: 9, Location: math.Point2LL{-74.06, 40.85}},
	"KLAS": {Country: "US", Elevation: 2181, Location: math.Point2LL{-115.15, 36.08}},
	// Van Nuys, Burbank and Whiteman sit within a few miles of each other, so a
	// track at any of them lists all three. This is the cluster whose general
	// aviation departures used to be thrown away for want of an itinerary.
	"KVNY": {Country: "US", Elevation: 802, Location: math.Point2LL{-118.49, 34.21}},
	"KBUR": {Country: "US", Elevation: 778, Location: math.Point2LL{-118.36, 34.20}},
	"KWHP": {Country: "US", Elevation: 1003, Location: math.Point2LL{-118.41, 34.26}},
	// Capital City is under the final approach to Harrisburg's runway 13,
	// about four miles from its threshold.
	"KMDT": {Country: "US", Elevation: 310, Location: math.Point2LL{-76.7627, 40.1935},
		Runways: []av.Runway{
			{Id: "13", Start: math.Point2LL{-76.77543, 40.19815}},
			{Id: "31", Start: math.Point2LL{-76.74981, 40.18824}},
		}},
	"KCXY": {Country: "US", Elevation: 347, Location: math.Point2LL{-76.8515, 40.2171},
		Runways: []av.Runway{
			{Id: "8", Start: math.Point2LL{-76.85854, 40.21559}},
			{Id: "26", Start: math.Point2LL{-76.84159, 40.22002}},
		}},
	"CYYZ": {Country: "CA", Elevation: 569, Location: math.Point2LL{-79.63, 43.68}},
	"KAAC": {Location: math.Point2LL{-95.68, 36.17}},
	"KBRT": {Location: math.Point2LL{-95.94, 36.45}},
	"KJKE": {Location: math.Point2LL{-95.62, 35.92}},
	"4Y3":  {Location: math.Point2LL{-95.35, 36.39}},
	"4V4":  {Location: math.Point2LL{-95.39, 35.98}},
}

// The Los Angeles cluster's fields, for tracks that begin or end at them.
var (
	vanNuys     = testAirports["KVNY"].Location
	minneapolis = testAirports["KMSP"].Location
	capitalCity = testAirports["KCXY"].Location
	// Two and a half miles out on a straight-in final to Harrisburg's runway
	// 13, a mile and a quarter from Capital City.
	harrisburgFinal13 = math.Point2LL{-76.8240, 40.2171}
	// A mile and a half west of Capital City and six miles from Harrisburg.
	westOfCapitalCity = math.Point2LL{-76.8842, 40.2171}
	// Half a degree of latitude north of Minneapolis: thirty miles, far enough
	// that a track ending there ended somewhere else.
	offMinneapolis = math.Point2LL{minneapolis[0], minneapolis[1] + 0.5}
)

// onGround builds a track end for an aircraft the source data saw on the ground
// at p, near the given candidate airports.
func onGround(p math.Point2LL, candidates ...av.ICAOAirportCode) trackEnd {
	return trackEnd{candidates: candidates, position: p, hasPosition: true, onGround: true}
}

// aloft builds a track end for an aircraft seen at p, the given number of feet
// above sea level.
func aloft(p math.Point2LL, feet float32, candidates ...av.ICAOAirportCode) trackEnd {
	return trackEnd{candidates: candidates, position: p, hasPosition: true,
		height: feet, hasHeight: true}
}

// noTrack builds a track end the source data gives no position for.
func noTrack(candidates ...av.ICAOAirportCode) trackEnd {
	return trackEnd{candidates: candidates}
}
