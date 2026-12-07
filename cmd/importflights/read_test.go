// cmd/importflights/read_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"maps"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/traffic"
)

// A type the aircraft database doesn't have is imported all the same and
// counted, so that the report says what to add to openscope-aircraft.json. A
// row with no type at all is skipped.
func TestUnknownAircraftTypes(t *testing.T) {
	imp := makeTestImporter(t)
	row := flightRow{
		Callsign:            "DAL88",
		AircraftType:        " b738 ",
		OriginTime:          "2026-03-30 14:04:59",
		OriginAirports:      "['KMSP']",
		DestinationTime:     "2026-03-30 16:00:00",
		DestinationAirports: "['KORD']",
		Route:               "-",
	}
	imp.processRow(&row)
	row.AircraftType = "E45X"
	imp.processRow(&row)
	row.AircraftType = "-"
	imp.processRow(&row)

	if got := imp.unknownTypes["E45X"]; got != 1 {
		t.Errorf("E45X counted %d times, expected 1", got)
	}
	if _, ok := imp.unknownTypes["B738"]; ok {
		t.Errorf("B738 is in the aircraft database but was counted as unknown")
	}
	if imp.missingAircraftType != 1 {
		t.Errorf("missingAircraftType = %d, expected 1", imp.missingAircraftType)
	}

	types := make(map[string]int)
	for _, r := range imp.buckets[bucket{cell: cellOf("KMSP"), departure: true}] {
		types[imp.symbols.string(r.acType)]++
	}
	if got := map[string]int{"B738": 1, "E45X": 1}; !maps.Equal(types, got) {
		t.Errorf("imported types %v, expected %v", types, got)
	}
}

// The source data resolves a track's aircraft type from the registration and
// gets it wrong for the occasional airframe, so a flight that a callsign
// otherwise flies with a jet is sometimes recorded with a piston single or a
// helicopter. Those records take the type the callsign otherwise flies.
func TestRepairSuspectTypes(t *testing.T) {
	imp := makeTestImporter(t)
	row := flightRow{
		OriginTime:          "2026-03-30 14:04:59",
		OriginAirports:      "['KMSP']",
		DestinationTime:     "2026-03-30 16:00:00",
		DestinationAirports: "['KORD']",
		Route:               "-",
	}
	fly := func(callsign, aircraftType string, n int) {
		row.Callsign, row.AircraftType = callsign, aircraftType
		for range n {
			imp.processRow(&row)
		}
	}
	fly("DAL88", "B738", 3)
	fly("DAL88", "C172", 1)
	fly("DAL88", "B06", 1)
	// A type the aircraft database doesn't have is as suspect as a piston or a
	// helicopter: nothing an airline flies is missing from it.
	fly("DAL88", "ERCO", 1)
	// The callsign flies the piston single, so it keeps it, and so does the
	// jet it flew the once.
	fly("DAL99", "C172", 2)
	fly("DAL99", "B738", 1)
	// A callsign whose prefix isn't an airline's is one no sim flies.
	fly("ZZZ11", "B738", 2)
	fly("ZZZ11", "C172", 1)

	imp.repairSuspectTypes()

	types := make(map[string]map[string]int)
	for _, r := range imp.buckets[bucket{cell: cellOf("KMSP"), departure: true}] {
		callsign := imp.symbols.string(r.callsign)
		if types[callsign] == nil {
			types[callsign] = make(map[string]int)
		}
		types[callsign][imp.symbols.string(r.acType)]++
	}

	for callsign, expected := range map[string]map[string]int{
		"DAL88": {"B738": 6},
		"DAL99": {"C172": 2, "B738": 1},
		"ZZZ11": {"B738": 2, "C172": 1},
	} {
		if !maps.Equal(types[callsign], expected) {
			t.Errorf("%s flew %v, expected %v", callsign, types[callsign], expected)
		}
	}

	// Twice each: every row files a departure at KMSP and an arrival at KORD.
	if expected := map[string]int64{"C172": 2, "B06": 2, "ERCO": 2}; !maps.Equal(imp.repairedTypes, expected) {
		t.Errorf("repaired %v, expected %v", imp.repairedTypes, expected)
	}
}

func TestParseTime(t *testing.T) {
	got, ok := parseTime("2026-03-30 02:04:09")
	if !ok {
		t.Fatalf("failed to parse timestamp")
	}
	if expected := time.Date(2026, time.March, 30, 2, 4, 9, 0, time.UTC); !got.Equal(expected) {
		t.Errorf("got %v, expected %v", got, expected)
	}

	if _, ok := parseTime("-"); ok {
		t.Errorf(`parsed "-" as a time`)
	}
}

// testPerformance is an aircraft database holding just the types the tests fly,
// each with the engine class that repairSuspectTypes works from.
var testPerformance = map[string]av.AircraftPerformance{
	"A306": performanceWithEngine("J", "H"),
	"B738": performanceWithEngine("J", "L"),
	"C172": performanceWithEngine("P", "S"),
	"B06":  performanceWithEngine("H", "S"),
}

func performanceWithEngine(class, weightClass string) av.AircraftPerformance {
	var perf av.AircraftPerformance
	perf.Engine.AircraftType = class
	perf.WeightClass = weightClass
	return perf
}

// cellOf is where testAirports puts an airport's flights.
func cellOf(airport av.ICAOAirportCode) string {
	return traffic.FlightDataCell(testAirports[airport].Location)
}

// makeTestImporter builds an importer over testAirports, with no resource
// loading involved.
func makeTestImporter(t *testing.T) *importer {
	t.Helper()
	imp, err := makeImporter(testAirports, testPerformance, map[string]av.Airline{"DAL": {}})
	if err != nil {
		t.Fatalf("makeImporter: %v", err)
	}
	return imp
}

// A callsign whose prefix isn't in the airline database is counted so that the
// report can list what's missing from openscope-airlines.json.
func TestUnknownAirlineCallsigns(t *testing.T) {
	imp := makeTestImporter(t)
	row := flightRow{
		Callsign:            "ZZZ123",
		AircraftType:        "B738",
		OriginTime:          "2026-03-30 14:04:59",
		OriginAirports:      "['KMSP']",
		DestinationTime:     "2026-03-30 16:00:00",
		DestinationAirports: "['KORD']",
		Route:               "-",
	}
	imp.processRow(&row)
	row.Callsign = "DAL88"
	imp.processRow(&row)

	if got := imp.unknownAirlines["ZZZ"]; got != 1 {
		t.Errorf("ZZZ counted %d times, expected 1", got)
	}
	if _, ok := imp.unknownAirlines["DAL"]; ok {
		t.Errorf("DAL is in the airline database but was counted as unknown")
	}
}

// A heavy filed at a 5,000-foot field is reported, while a large jet there and
// a heavy at the big airport next door are not.
func TestShortRunwayRecords(t *testing.T) {
	imp := makeTestImporter(t)
	const when = "2026-03-30 14:04:59"
	imp.add(cellOf("KCXY"), "KCXY", "KORD", "UPS2072", "A306", when, false)
	imp.add(cellOf("KCXY"), "KCXY", "KORD", "DAL88", "B738", when, false)
	imp.add(cellOf("KMDT"), "KMDT", "KORD", "UPS2072", "A306", when, true)

	expected := map[string]int64{"KCXY  4991 ft arrival   A306": 1}
	if got := imp.shortRunwayRecords(); !maps.Equal(got, expected) {
		t.Errorf("got %v, expected %v", got, expected)
	}
}

// The times in the source data are UTC and that is how they are recorded, so a
// record is just the timestamp split into a day and a minute of the day.
func TestRecordTime(t *testing.T) {
	for _, tc := range []struct {
		name     string
		utc      string
		date     string
		expected uint16
	}{
		{
			// The seconds are dropped rather than rounded.
			name: "afternoon", utc: "2026-03-30 14:04:59", date: "2026-03-30",
			expected: 14*60 + 4,
		},
		{
			name: "midnight", utc: "2026-01-01 00:00:00", date: "2026-01-01",
			expected: 0,
		},
		{
			name: "last minute of the year", utc: "2025-12-31 23:59:00", date: "2025-12-31",
			expected: 23*60 + 59,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			imp := makeTestImporter(t)
			imp.add(cellOf("KMSP"), "KMSP", "KORD", "DAL1234", "B738", tc.utc, true)

			key := bucket{cell: cellOf("KMSP"), departure: true}
			records := imp.buckets[key]
			if len(records) != 1 {
				t.Fatalf("expected one record in %v, got %d (buckets %v)", key, len(records), imp.buckets)
			}
			if got := traffic.FlightDataDate(records[0].day).Format("2006-01-02"); got != tc.date {
				t.Errorf("got date %s, expected %s", got, tc.date)
			}
			if records[0].minute != tc.expected {
				t.Errorf("got minute %d, expected %d", records[0].minute, tc.expected)
			}
		})
	}
}

// Only the airports the FAA controls get flights of their own; everywhere else
// is at most the far end of somebody else's.
func TestOnlyFAAAirportsAreImported(t *testing.T) {
	imp := makeTestImporter(t)
	row := flightRow{
		Callsign:            "DAL88",
		AircraftType:        "B738",
		OriginTime:          "2026-03-30 14:04:59",
		OriginAirports:      "['KMSP']",
		DestinationTime:     "2026-03-30 16:00:00",
		DestinationAirports: "['CYYZ']",
		Route:               "-",
	}
	imp.processRow(&row)

	// The departure from KMSP is kept; the arrival at Toronto is not.
	if n := len(imp.buckets[bucket{cell: cellOf("KMSP"), departure: true}]); n != 1 {
		t.Errorf("KMSP has %d departures, expected 1", n)
	}
	if n := len(imp.buckets[bucket{cell: cellOf("CYYZ")}]); n != 0 {
		t.Errorf("CYYZ has %d arrivals, expected none", n)
	}

	// Neither end ours is nothing to import at all.
	row.OriginAirports = "['CYYZ']"
	row.DestinationAirports = "['CYUL']"
	imp.processRow(&row)
	if imp.notFAAAirport != 1 {
		t.Errorf("notFAAAirport = %d, expected 1", imp.notFAAAirport)
	}
}

// A flight whose origin could be any of a cluster of airports still records the
// landing at the destination it names outright: losing the takeoff is no reason
// to lose the landing with it.
func TestAmbiguousOriginStillArrives(t *testing.T) {
	imp := makeTestImporter(t)
	row := flightRow{
		Callsign: "DAL88", AircraftType: "B738",
		OriginTime:     "2026-03-30 14:04:59",
		OriginAirports: "['KBUR', 'KVNY', 'KWHP']",
		OriginLatitude: "34.21", OriginLongitude: "-118.49", OriginAltitude: "6000",
		DestinationTime:     "2026-03-30 16:00:00",
		DestinationAirports: "['KMSP']",
		DestinationLatitude: "44.88", DestinationLongitude: "-93.22",
		DestinationAltitude: "ground",
		Route:               "nan",
	}
	imp.processRow(&row)

	if n := len(imp.buckets[bucket{cell: cellOf("KVNY"), departure: true}]); n != 0 {
		t.Errorf("KVNY has %d departures; the track was too high to say it was there", n)
	}
	arrivals := imp.buckets[bucket{cell: cellOf("KMSP")}]
	if len(arrivals) != 1 {
		t.Fatalf("KMSP has %d arrivals, expected 1", len(arrivals))
	}
	if got := imp.symbols.string(arrivals[0].other); got != "KVNY" {
		t.Errorf("arrived from %q, expected KVNY", got)
	}
	if imp.notAtItsAirport != 1 {
		t.Errorf("notAtItsAirport = %d, expected 1", imp.notAtItsAirport)
	}
}

// The same flight seen on the ground at Van Nuys is recorded as departing it.
// This is the traffic the import used to throw away for want of an itinerary.
func TestDepartureFromClusteredAirport(t *testing.T) {
	imp := makeTestImporter(t)
	row := flightRow{
		Callsign: "DAL88", AircraftType: "B738",
		OriginTime:     "2026-03-30 14:04:59",
		OriginAirports: "['KBUR', 'KVNY', 'KWHP']",
		OriginLatitude: "34.21", OriginLongitude: "-118.49", OriginAltitude: "ground",
		DestinationTime:     "2026-03-30 16:00:00",
		DestinationAirports: "['KMSP']",
		DestinationLatitude: "44.88", DestinationLongitude: "-93.22",
		DestinationAltitude: "ground",
		Route:               "nan",
	}
	imp.processRow(&row)

	departures := imp.buckets[bucket{cell: cellOf("KVNY"), departure: true}]
	if len(departures) != 1 {
		t.Fatalf("KVNY has %d departures, expected 1", len(departures))
	}
	if got := imp.symbols.string(departures[0].airport); got != "KVNY" {
		t.Errorf("departed %q, expected KVNY", got)
	}
	if imp.notAtItsAirport != 0 {
		t.Errorf("notAtItsAirport = %d, expected none", imp.notAtItsAirport)
	}
}

// Each way an endpoint can come up short has its own counter, so that an import
// report says which one cost the traffic.
func TestSkipCounters(t *testing.T) {
	base := flightRow{
		Callsign: "DAL88", AircraftType: "B738",
		OriginTime:      "2026-03-30 14:04:59",
		DestinationTime: "2026-03-30 16:00:00",
		Route:           "nan",
	}
	blank := func(row *flightRow) {
		row.OriginAirports, row.OriginLatitude = "-", "-"
		row.OriginLongitude, row.OriginAltitude = "-", "-"
		row.DestinationAirports, row.DestinationLatitude = "-", "-"
		row.DestinationLongitude, row.DestinationAltitude = "-", "-"
	}

	// Neither end of the track can be placed.
	imp := makeTestImporter(t)
	row := base
	blank(&row)
	imp.processRow(&row)
	if imp.noEndpoints != 1 {
		t.Errorf("noEndpoints = %d, expected 1", imp.noEndpoints)
	}

	// The destination is ours and certain, but nothing says where the flight
	// came from, so there is no arrival to record.
	imp = makeTestImporter(t)
	row = base
	blank(&row)
	row.DestinationAirports = "['KMSP']"
	row.DestinationLatitude, row.DestinationLongitude = "44.88", "-93.22"
	row.DestinationAltitude = "ground"
	imp.processRow(&row)
	if imp.noFarEndpoint != 1 {
		t.Errorf("noFarEndpoint = %d, expected 1", imp.noFarEndpoint)
	}
	if n := len(imp.buckets[bucket{cell: cellOf("KMSP")}]); n != 0 {
		t.Errorf("KMSP has %d arrivals, expected none", n)
	}

	// The aircraft was crossing over the airport at altitude, so nothing
	// happened there to record--and nothing says where the flight that landed
	// at Chicago came from either, since the track began in the middle of it.
	imp = makeTestImporter(t)
	row = base
	blank(&row)
	row.OriginAirports = "['KMSP']"
	row.OriginLatitude, row.OriginLongitude, row.OriginAltitude = "44.88", "-93.22", "37000"
	row.DestinationAirports = "['KORD']"
	row.DestinationLatitude, row.DestinationLongitude = "41.98", "-87.90"
	row.DestinationAltitude = "ground"
	imp.processRow(&row)
	if imp.overflewItsAirport != 1 {
		t.Errorf("overflewItsAirport = %d, expected 1", imp.overflewItsAirport)
	}
	if n := len(imp.buckets[bucket{cell: cellOf("KMSP"), departure: true}]); n != 0 {
		t.Errorf("KMSP has %d departures, expected none", n)
	}
	if imp.noFarEndpoint != 1 {
		t.Errorf("noFarEndpoint = %d, expected 1", imp.noFarEndpoint)
	}
	if n := len(imp.buckets[bucket{cell: cellOf("KORD")}]); n != 0 {
		t.Errorf("KORD has %d arrivals, expected none: Minneapolis is not where it came from", n)
	}

	// The same flight with its callsign's itinerary to go on keeps the arrival:
	// a track that began at altitude contradicts nothing about where the flight
	// was really going between.
	imp = makeTestImporter(t)
	row.Route = "KLAS-KORD"
	imp.processRow(&row)
	arrivals := imp.buckets[bucket{cell: cellOf("KORD")}]
	if len(arrivals) != 1 {
		t.Fatalf("KORD has %d arrivals, expected 1", len(arrivals))
	}
	if got := imp.symbols.string(arrivals[0].other); got != "KLAS" {
		t.Errorf("arrived from %q, expected KLAS", got)
	}
}

// A made-up airport is filed alongside the real one whose traffic it borrows,
// in its own cell, and a hop between two donors arrives as one between their
// stand-ins.
func TestSubstituteAirports(t *testing.T) {
	imp := makeTestImporter(t)
	imp.add(cellOf("KEWR"), "KEWR", "KTEB", "UAL1", "B738", "2026-04-10 08:00:00", true)

	newark := imp.buckets[bucket{cell: cellOf("KEWR"), departure: true}]
	if len(newark) != 1 || imp.symbols.string(newark[0].airport) != "KEWR" ||
		imp.symbols.string(newark[0].other) != "KTEB" {
		t.Errorf("the real flight was not filed as it was flown: %+v", newark)
	}

	academy := imp.buckets[bucket{cell: cellOf("KAAC"), departure: true}]
	if len(academy) != 1 {
		t.Fatalf("the Academy has %d flights, expected 1", len(academy))
	}
	if got := imp.symbols.string(academy[0].airport); got != "KAAC" {
		t.Errorf("filed under %q, expected KAAC", got)
	}
	if got := imp.symbols.string(academy[0].other); got != "4Y3" {
		t.Errorf("bound for %q, expected 4Y3", got)
	}

	// A flight to somewhere with no stand-in keeps the real airport at the far
	// end: only the Academy's own airports are made up.
	imp.add(cellOf("KEWR"), "KEWR", "KORD", "UAL2", "B738", "2026-04-10 09:00:00", true)
	academy = imp.buckets[bucket{cell: cellOf("KAAC"), departure: true}]
	if len(academy) != 2 || imp.symbols.string(academy[1].other) != "KORD" {
		t.Errorf("bound for %q, expected KORD", imp.symbols.string(academy[1].other))
	}
}
