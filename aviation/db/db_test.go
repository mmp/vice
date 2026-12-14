// aviation/db/db_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

func TestCustomAirportRunwayStarts(t *testing.T) {
	InitDB()
	_, custom := parseAirports()
	for _, id := range util.SortedMapKeys(custom) {
		ap, ok := DB.Airports[id]
		if !ok || len(ap.Runways) != len(custom[id].Runways) {
			t.Errorf("%s: custom airport runways missing from database", id)
			continue
		}
		for _, rwy := range ap.Runways {
			if rwy.Start.IsZero() || rwy.Start != rwy.Threshold {
				t.Errorf("%s runway %s: start %v, want threshold %v", id, rwy.Id, rwy.Start, rwy.Threshold)
			}
		}
	}
}

// The FAA's facility data says which TRACON provides approach control at an
// airport; one a center handles has none.
func TestAirportTRACON(t *testing.T) {
	InitDB()
	for id, want := range map[av.ICAOAirportCode]string{
		"KFXE": "MIA", // towered satellite
		"X51":  "MIA", // no tower and no ICAO code
		"KSAN": "SCT",
		"KTEB": "PHL", // the Newark area moved to Philadelphia
		"KADM": "",    // Fort Worth Center provides approach control
		"K0A9": "TRI", // the facility data knows it by its FAA id, 0A9
	} {
		if got := DB.Airports[id].TRACON; got != want {
			t.Errorf("%s: TRACON %q, want %q", id, got, want)
		}
	}
}

// The FAA's facility data says which airports have a control tower and,
// for a part-time one, when it is open. A scenario's hours take the place
// of the FAA's.
func TestTowerOperating(t *testing.T) {
	InitDB()
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	noon := time.Date(2026, 7, 1, 12, 0, 0, 0, ny)
	night := time.Date(2026, 7, 1, 23, 30, 0, 0, ny)
	summerEvening := time.Date(2026, 7, 1, 20, 30, 0, 0, ny)
	winterEvening := time.Date(2026, 12, 1, 20, 30, 0, 0, ny)
	scenarioHours, err := av.ParseTowerHours("0800-1700")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		airport av.ICAOAirportCode
		hours   av.TowerHours
		at      time.Time
		want    bool
		comment string
	}{
		{"KJFK", nil, night, true, "open around the clock"},
		{"KMMK", nil, noon, false, "no tower"},
		{"K0A9", nil, noon, false, "no tower, by its FAA id 0A9 in the facility data"},
		{"KHVN", nil, noon, true, "open 0600-2200"},
		{"KHVN", nil, night, false, "closed after 2200"},
		{"KHFD", nil, night, true, "open 0600-0000"},
		{"KHFD", nil, night.Add(time.Hour), false, "closed after midnight"},
		{"KBVY", nil, summerEvening, true, "open until 2100 from May 15 to Oct 31"},
		{"KBVY", nil, winterEvening, false, "open until 2000 from Nov 1 to May 14"},
		{"KAAC", nil, noon, true, "not in the FAA's data"},
		{"KMMK", scenarioHours, noon, true, "the scenario's hours"},
		{"KJFK", scenarioHours, night, false, "the scenario's hours"},
	} {
		if got := DB.TowerOperating(tc.airport, tc.hours, tc.at); got != tc.want {
			t.Errorf("%s at %s (%s): tower operating %v, want %v", tc.airport, tc.at.Format("Jan 2 15:04"),
				tc.comment, got, tc.want)
		}
	}
}

func TestAirportTimeZone(t *testing.T) {
	InitDB()

	// Airports where a guess from longitude alone, or from the state the
	// airport is in, gets the zone wrong.
	for _, tc := range []struct {
		airport av.ICAOAirportCode
		want    string
	}{
		{"KJFK", "America/New_York"},
		{"KATL", "America/New_York"},
		{"KTRI", "America/New_York"}, // east Tennessee, not Central
		{"KLSF", "America/New_York"}, // Fort Benning, hard against the Central line
		{"KEUF", "America/Chicago"},  // Eufaula, the Alabama side of the same line
		{"KVPS", "America/Chicago"},  // the Florida panhandle
		{"KGYY", "America/Chicago"},  // northwest Indiana
		{"KORD", "America/Chicago"},
		{"KMSP", "America/Chicago"},
		{"KDEN", "America/Denver"},
		{"KBOI", "America/Boise"},
		{"KPHX", "America/Phoenix"}, // no daylight saving time
		{"KLAX", "America/Los_Angeles"},
		{"KSDM", "America/Los_Angeles"}, // on the Mexican border
		{"KDTW", "America/Detroit"},
		{"KIND", "America/Indiana/Indianapolis"},
		{"PANC", "America/Anchorage"},
		{"PHNL", "Pacific/Honolulu"},
	} {
		loc, ok := DB.AirportTimeZone(tc.airport)
		if !ok {
			t.Errorf("%s: no time zone", tc.airport)
		} else if loc.String() != tc.want {
			t.Errorf("%s: got %s, want %s", tc.airport, loc, tc.want)
		}
	}

	if _, ok := DB.AirportTimeZone("XXXX"); ok {
		t.Errorf("unknown airport returned a time zone")
	}
}

// TestCIFPAirportsAreInAirportsDatabase catches the signature of an airport the
// FAA has re-identified: the CIFP picks the new identifier up on the next AIRAC
// cycle, while airports.csv.zst goes on listing the old one, and the merge in
// doInitDB leaves the new one with no name and no country. That in turn makes
// FAAControlled false, drops the airport's flights on import, and has the
// airport spelled out rather than said on the radio -- all silently. Refresh
// airports.csv.zst from https://ourairports.com/data/, and add the change to
// RenamedAirports so the historical data still finds the airport.
func TestCIFPAirportsAreInAirportsDatabase(t *testing.T) {
	InitDB()

	_, custom := parseAirports()

	for _, id := range util.SortedMapKeys(DB.Airports) {
		ap := DB.Airports[id]
		// Runways only come from the CIFP or from custom_airports.json, whose
		// made-up airports have no name or country by design. Only the
		// contiguous US uses four-character K identifiers; elsewhere in the
		// FAA's regions the CIFP mixes ICAO ids with local ones like TX15
		// that ourairports reasonably has no gps_code for.
		if len(ap.Runways) == 0 || len(id) != 4 || id[0] != 'K' {
			continue
		}
		if _, ok := custom[id]; ok {
			continue
		}
		if ap.Name == "" || ap.Country == "" {
			t.Errorf("%s: in the CIFP but not the airports database (name %q, country %q)", id, ap.Name, ap.Country)
		}
	}
}

// TestRunwayThresholdsMatchHeadings catches a runway whose Threshold is the end
// the aircraft rolls toward rather than the end it lands on. Nothing else does:
// LookupOppositeRunway pairs runways by name, so a reversed pair still resolves,
// and ExitRoute.initialize's "first fix is behind the aircraft" check turns
// itself off when the heading and the geometry disagree by more than 45
// degrees--which is exactly what a reversed pair looks like. Downstream, the
// takeoff roll direction, the approach's runway heading, and the landing
// waypoint all come out reciprocal.
//
// The comparison is a true bearing against a magnetic heading, so the tolerance
// has to absorb the magnetic variation. Applying a modern variation instead
// would be worse rather than tighter: the FAA's declared variation at remote
// Alaskan fields is decades stale--the CIFP still carries 30 degrees east at
// PACR and L20, against about 17 today--and their published runway bearings
// follow the stale value, so the WMM grid manufactures ten degrees of
// disagreement at a few hundred runway ends there. The worst legitimate case in
// the database is 30 degrees; a reversed pair is 180.
func TestRunwayThresholdsMatchHeadings(t *testing.T) {
	InitDB()

	for _, id := range util.SortedMapKeys(DB.Airports) {
		for _, rwy := range DB.Airports[id].Runways {
			opp, ok := av.LookupOppositeRunway(Lookups{}, id, rwy.Id)
			if !ok {
				continue
			}
			brg := math.Heading2LL(rwy.Threshold, opp.Threshold)
			if d := math.HeadingDifference(float32(brg), float32(rwy.Heading)); d > 45 {
				t.Errorf("%s: runway %s has heading %.0f but its threshold bears %.0f toward runway %s's; "+
					"off by %.0f degrees, so the thresholds are probably at the wrong ends",
					id, rwy.Id, float32(rwy.Heading), float32(brg), opp.Id, d)
			}
		}
	}
}

func TestPronunciationsASCII(t *testing.T) {
	InitDB()
	var e util.ErrorLogger
	DB.Say.CheckASCII(&e)
	for err := range e.Errors() {
		t.Error(err)
	}

	bad := Pronunciations{Fixes: map[string]string{"TYMAN": "Tyман"}}
	var be util.ErrorLogger
	bad.CheckASCII(&be)
	if want := `sayfix.json: "Tyман": only ASCII characters are allowed`; be.String() != want {
		t.Errorf("got %q, want %q", be.String(), want)
	}
}
