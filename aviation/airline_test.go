// aviation/airline_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"strings"
	"testing"

	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

// TestCheckAirlineSpeeds checks that an airline whose aircraft include a
// type that cannot reach a flow's speed floor is reported once, naming the
// slow types, and that a fleet of fast enough types, or a flow without a
// floor, is not.
func TestCheckAirlineSpeeds(t *testing.T) {
	oldDB := testDB
	perf := func(maxTAS float32) AircraftPerformance {
		var p AircraftPerformance
		p.Speed.MaxTAS = maxTAS
		return p
	}
	testDB = testDatabase{
		AircraftPerformance: map[string]AircraftPerformance{
			"C172": perf(126), "C208": perf(185), "LJ35": perf(470),
		},
		Airlines: map[string]Airline{
			"N": {Fleets: map[string][]FleetAircraft{
				"default": {{ICAO: "C172", Count: 1}, {ICAO: "C208", Count: 1}, {ICAO: "LJ35", Count: 1}},
				"fastGA":  {{ICAO: "LJ35", Count: 1}},
			}},
		},
	}
	t.Cleanup(func() { testDB = oldDB })

	airlines := []routedAirline{{AirlineSpecifier: AirlineSpecifier{ICAO: "N"}},
		{AirlineSpecifier: AirlineSpecifier{ICAO: "N"}},
		{AirlineSpecifier: AirlineSpecifier{ICAO: "N", Fleet: "fastGA"}}}
	wps := WaypointArray{{Fix: "TSTFX"}}
	wps[0].SetSpeedRestriction(MakeAtSpeedRestriction(250))

	var e util.ErrorLogger
	checkAirlineSpeeds(testLocator{}, airlines, speedFloor(SpeedRestriction{}, wps), &e)
	want := `airline "N" fleet "default" has aircraft that cannot fly the 250 knot speed restriction: C172, C208`
	if got := strings.TrimSpace(e.String()); strings.Count(got, "\n") != 0 || !strings.Contains(got, want) {
		t.Errorf("got %q, want one error %q", got, want)
	}

	e = util.ErrorLogger{}
	checkAirlineSpeeds(testLocator{}, airlines, speedFloor(MakeAtOrBelowSpeedRestriction(250), nil), &e)
	if e.HaveErrors() {
		t.Errorf("an at or below restriction has no floor, but got %s", e.String())
	}
}

// TestCheckAirlineCeilings checks that an airline whose aircraft include a
// type with a ceiling below all of a flow's initial altitudes is reported,
// naming that type, and that a type that can fly one of them is not.
func TestCheckAirlineCeilings(t *testing.T) {
	oldDB := testDB
	perf := func(ceiling float32) AircraftPerformance {
		var p AircraftPerformance
		p.Ceiling = ceiling
		return p
	}
	testDB = testDatabase{
		AircraftPerformance: map[string]AircraftPerformance{
			"C172": perf(12500), "C208": perf(27000), "LJ35": perf(51000),
		},
		Airlines: map[string]Airline{
			"N": {Fleets: map[string][]FleetAircraft{
				"default": {{ICAO: "C172", Count: 1}, {ICAO: "C208", Count: 1}, {ICAO: "LJ35", Count: 1}},
			}},
		},
	}
	t.Cleanup(func() { testDB = oldDB })

	airlines := []routedAirline{{AirlineSpecifier: AirlineSpecifier{ICAO: "N"}}}

	var e util.ErrorLogger
	checkAirlineCeilings(testLocator{}, airlines, []int{30000, 14000}, &e)
	want := `airline "N" fleet "default" has aircraft that cannot fly the lowest initial altitude, 14000: C172`
	if got := strings.TrimSpace(e.String()); strings.Count(got, "\n") != 0 || !strings.Contains(got, want) {
		t.Errorf("got %q, want one error %q", got, want)
	}

	e = util.ErrorLogger{}
	checkAirlineCeilings(testLocator{}, airlines, []int{30000, 12000}, &e)
	if e.HaveErrors() {
		t.Errorf("every type can fly 12000, but got %s", e.String())
	}
}

// A callsign format character other than #, @ and x stands for itself.
func TestCallsignFormatLiterals(t *testing.T) {
	al := Airline{ICAO: "ERU"}
	al.Callsign.CallsignFormats = []string{"10#"}
	al.Fleets = map[string][]FleetAircraft{"default": {{ICAO: "C172", Count: 1}}}

	oldDB := testDB
	testDB = testDatabase{
		Airlines:            map[string]Airline{"ERU": al},
		AircraftPerformance: map[string]AircraftPerformance{"C172": {}},
	}
	t.Cleanup(func() { testDB = oldDB })

	_, callsign := AirlineSpecifier{ICAO: "ERU"}.SampleAcTypeAndCallsign(testLocator{}, rand.Make(), nil, false, "", "", nil)
	if len(callsign) != 6 || !strings.HasPrefix(callsign, "ERU10") {
		t.Errorf("format 10# gave callsign %q, want ERU10 and a digit", callsign)
	}
}
