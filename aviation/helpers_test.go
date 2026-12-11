// aviation/helpers_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mmp/vice/math"
)

type testLocator map[string]math.Point2LL

func (tl testLocator) Locate(fix string) (math.Point2LL, bool) {
	p, ok := tl[fix]
	return p, ok
}

func (tl testLocator) Declination(fix string) (float32, bool) {
	return 0, false
}

// The test locator knows no airways; tests that need one set testDB.Airways.

// declinationLocator is a testLocator whose navaids have station declinations.
type declinationLocator struct {
	testLocator
	declinations map[string]float32
}

func (dl declinationLocator) Declination(fix string) (float32, bool) {
	d, ok := dl.declinations[fix]
	return d, ok
}

func (tl testLocator) LocateDME(fix string) (math.Point2LL, int, bool) {
	p, ok := tl[fix]
	return p, 33, ok
}

// samePosition reports whether two lat-longs are the same point to within a
// hundredth of a mile. Comparing them exactly is hostage to the compiler's
// freedom to fuse a multiply into the following add, which it takes on arm64
// but not on amd64: a point interpolated along a leg then lands an ulp or two
// from the same point computed any other way.
func samePosition(a, b math.Point2LL) bool {
	return math.NMDistance2LL(a, b) < 0.01
}

// testDatabase stands in for the published data in this package's tests,
// which can't reach for the real one: it lives in a package that imports
// this one.
type testDatabase struct {
	Airports            map[ICAOAirportCode]testAirport
	Airways             map[string][]Airway
	Fixes               map[string]bool
	Navaids             map[string]bool
	AircraftPerformance map[string]AircraftPerformance
	Airlines            map[string]Airline
}

type testAirport struct {
	Id         ICAOAirportCode
	Name       string
	Country    string
	ARTCC      string
	Location   math.Point2LL
	Elevation  int
	LocalCode  FAAAirportCode
	Runways    []Runway
	Approaches map[string]Approach
	SIDs       map[string]SID
	STARs      map[string]STAR
}

// testDB is what testLocator answers from; tests set it and restore it.
var testDB testDatabase

func (tl testLocator) AirportLocation(icao ICAOAirportCode) (math.Point2LL, bool) {
	ap, ok := testDB.Airports[icao]
	return ap.Location, ok
}

func (tl testLocator) IsPublishedAirport(icao ICAOAirportCode) bool {
	_, ok := testDB.Airports[icao]
	return ok
}

func (tl testLocator) AirportElevation(icao ICAOAirportCode) int {
	return testDB.Airports[icao].Elevation
}

func (tl testLocator) AirportRunways(icao ICAOAirportCode) []Runway {
	return testDB.Airports[icao].Runways
}

func (tl testLocator) AirportApproaches(icao ICAOAirportCode) map[string]Approach {
	return testDB.Airports[icao].Approaches
}

func (tl testLocator) AirportSIDs(icao ICAOAirportCode) map[string]SID {
	return testDB.Airports[icao].SIDs
}

func (tl testLocator) AirportSTARs(icao ICAOAirportCode) map[string]STAR {
	return testDB.Airports[icao].STARs
}

func (tl testLocator) ValidRunways(icao ICAOAirportCode) string {
	var ids []string
	for _, r := range testDB.Airports[icao].Runways {
		ids = append(ids, string(r.Id))
	}
	return strings.Join(ids, ", ")
}

func (tl testLocator) AirportFAACode(icao ICAOAirportCode) (FAAAirportCode, bool) {
	ap, ok := testDB.Airports[icao]
	return ap.LocalCode, ok && ap.LocalCode != ""
}

func (tl testLocator) IsNavaidOrFix(fix string) bool {
	return testDB.Navaids[fix] || testDB.Fixes[fix]
}

func (tl testLocator) CheckAirport(role string, id ICAOAirportCode) error {
	if _, ok := testDB.Airports[id]; ok {
		return nil
	}
	return fmt.Errorf("%s airport %q unknown", role, id)
}

func (tl testLocator) Airways(name string) ([]Airway, bool) {
	aw, ok := testDB.Airways[name]
	return aw, ok
}

func (tl testLocator) Airline(icao string) (Airline, bool) {
	al, ok := testDB.Airlines[icao]
	return al, ok
}

func (tl testLocator) AircraftPerformance(acType string) (AircraftPerformance, bool) {
	p, ok := testDB.AircraftPerformance[acType]
	return p, ok
}

func (tl testLocator) IsGAFleet(name string) bool {
	_, ok := testDB.Airlines["N"].Fleets[name]
	return ok
}

func (tl testLocator) GAFleetNames() []string {
	return slices.Collect(maps.Keys(testDB.Airlines["N"].Fleets))
}

func (tl testLocator) InClassBOrC(p math.Point2LL, alt int) bool { return false }

func seedTestPerformance(t *testing.T) {
	perf := func(engine, weight string) AircraftPerformance {
		var p AircraftPerformance
		p.Engine.AircraftType = engine
		p.WeightClass = weight
		return p
	}

	oldDB := testDB
	testDB = testDatabase{AircraftPerformance: map[string]AircraftPerformance{
		"B738": perf("J", "L"),
		"B77W": perf("J", "H"),
		"A388": perf("J", "J"),
		"C172": perf("P", "L"),
		"DH8D": perf("T", "L"),
	}}
	t.Cleanup(func() { testDB = oldDB })
}
