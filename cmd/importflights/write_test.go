// cmd/importflights/write_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mmp/vice/traffic"
)

func TestFlightDataFilename(t *testing.T) {
	if got := flightDataFilename("N40W074"); got != "N40W074.flt" {
		t.Errorf("got %q, expected N40W074.flt", got)
	}
}
func TestDaysInMonth(t *testing.T) {
	for _, tc := range []struct {
		year     int
		month    time.Month
		expected int
	}{
		{2026, time.January, 31},
		{2026, time.February, 28},
		{2024, time.February, 29},
		{2026, time.April, 30},
	} {
		if got := daysInMonth(tc.year, tc.month); got != tc.expected {
			t.Errorf("%d-%02d: got %d, expected %d", tc.year, tc.month, got, tc.expected)
		}
	}
}

func TestWriteFlightData(t *testing.T) {
	imp := makeTestImporter(t)
	sym := imp.symbols

	april10 := traffic.FlightDataDayNumber(time.Date(2026, time.April, 10, 0, 0, 0, 0, time.UTC))
	duplicate := record{airport: sym.id("KMSP"), callsign: sym.id("DAL1234"), other: sym.id("KSFO"),
		acType: sym.id("B737"), day: april10, minute: 6*60 + 30}
	arrival := record{airport: sym.id("KMSP"), callsign: sym.id("UAL99"), other: sym.id("KSFO"),
		acType: sym.id("B737"), day: april10, minute: 7 * 60}
	imp.buckets[bucket{cell: cellOf("KMSP"), departure: true}] = []record{duplicate, duplicate}
	imp.buckets[bucket{cell: cellOf("KMSP")}] = []record{arrival}

	// A flight in a month the source data barely covers, which leaves its cell
	// with nothing and so no file at all.
	sparse := record{airport: sym.id("KORD"), callsign: sym.id("AAL1"), other: sym.id("KSFO"),
		acType: sym.id("B737"), minute: 6 * 60,
		day: traffic.FlightDataDayNumber(time.Date(2026, time.March, 31, 0, 0, 0, 0, time.UTC))}
	imp.buckets[bucket{cell: cellOf("KORD"), departure: true}] = []record{sparse}

	imp.daysPresent["2026-03"] = map[string]bool{"2026-03-31": true}
	imp.daysPresent["2026-04"] = make(map[string]bool)
	for day := 1; day <= 30; day++ {
		imp.daysPresent["2026-04"][fmt.Sprintf("2026-04-%02d", day)] = true
	}

	// A file left over from an earlier import that this one has nothing for.
	dir := t.TempDir()
	stale := filepath.Join(dir, "N90"+traffic.FlightDataExtension)
	if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := writeFlightData(dir, imp, 0.9, false); err != nil {
		t.Fatalf("writeFlightData: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("a file this import has no flights for was left behind")
	}
	if _, err := os.Stat(filepath.Join(dir, cellOf("KORD")+traffic.FlightDataExtension)); !os.IsNotExist(err) {
		t.Errorf("wrote a file for a cell whose only flights were dropped")
	}

	data, err := os.ReadFile(filepath.Join(dir, cellOf("KMSP")+traffic.FlightDataExtension))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	flights, err := traffic.DecodeFlights(data)
	if err != nil {
		t.Fatalf("DecodeFlights: %v", err)
	}

	// One departure, with its duplicate dropped, and one arrival.
	expected := []traffic.Flight{
		{Airport: "KMSP", Callsign: "DAL1234", Other: "KSFO", AircraftType: "B737",
			Day: april10, Minute: 6*60 + 30, Departure: true},
		{Airport: "KMSP", Callsign: "UAL99", Other: "KSFO", AircraftType: "B737",
			Day: april10, Minute: 7 * 60},
	}
	if !slices.Equal(flights, expected) {
		t.Errorf("got %+v, expected %+v", flights, expected)
	}

	metadata, err := os.ReadFile(filepath.Join(dir, traffic.FlightDataMetadataName))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.Contains(string(metadata), "2026-04-10T06:30:00Z") {
		t.Errorf("metadata doesn't cover the flights that were written: %s", metadata)
	}
}

func TestDropSparseFlights(t *testing.T) {
	flights := []traffic.Flight{
		{Callsign: "DAL1", Day: traffic.FlightDataDayNumber(
			time.Date(2026, time.March, 31, 0, 0, 0, 0, time.UTC))},
		{Callsign: "DAL2", Day: traffic.FlightDataDayNumber(
			time.Date(2026, time.April, 10, 0, 0, 0, 0, time.UTC))},
	}

	daysPresent := map[string]map[string]bool{"2026-03": {"2026-03-31": true}, "2026-04": {}}
	for day := 1; day <= 30; day++ {
		daysPresent["2026-04"][fmt.Sprintf("2026-04-%02d", day)] = true
	}

	kept, dropped := dropSparseFlights(flights, coveredMonths(daysPresent, 0.9))
	if len(kept) != 1 || kept[0].Callsign != "DAL2" {
		t.Errorf("kept %+v, expected only the April flight", kept)
	}
	if dropped["2026-03"] != 1 {
		t.Errorf("dropped = %v, expected one March flight", dropped)
	}
}
