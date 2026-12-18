// nav/nav_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/wx"
)

// TestCommandValidation verifies that invalid commands produce UnableIntents.
func TestCommandValidation(t *testing.T) {
	makeNav := func(t *testing.T) *FlightTest {
		t.Helper()
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  11000,
			InitialSpeed:     250,
		})
	}

	t.Run("AltitudeAboveCeiling", func(t *testing.T) {
		f := makeNav(t)
		intent := f.nav.AssignAltitude(99000, false, f.simTime, 0)
		AssertUnable(t, intent)
	})

	t.Run("SpeedBelowLanding", func(t *testing.T) {
		f := makeNav(t)
		sr := av.MakeAtSpeedRestriction(80)
		intent := f.nav.AssignSpeed(&sr, false, f.temp())
		AssertUnable(t, intent)
	})

	t.Run("DirectFixInvalid", func(t *testing.T) {
		f := makeNav(t)
		intent := f.nav.DirectFix("ZZZZZZ", av.TurnClosest, f.simTime, 0)
		AssertUnable(t, intent)
	})

	t.Run("CrossFixNotInRoute", func(t *testing.T) {
		f := makeNav(t)
		ar := av.MakeAtAltitudeRestriction(5000)
		intent := f.nav.CrossFixAt("NOTINROUTE", &ar, nil, f.temp())
		AssertUnable(t, intent)
	})

	t.Run("ClearedApproachWithoutExpect", func(t *testing.T) {
		f := makeNav(t)
		intent := f.nav.ClearedApproach("I22L", nil, f.simTime, 0, false, "")
		AssertUnable(t, intent)
	})

	t.Run("DescendViaSTARNotOnSTAR", func(t *testing.T) {
		// Create a nav without OnSTAR waypoints
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL DETGY HAUPT",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  11000,
			InitialSpeed:     250,
		})
		intent := f.nav.DescendViaSTAR("", nil, nil, f.simTime, 0)
		AssertUnable(t, intent)
	})

	t.Run("ExpediteDescentWhenLevel", func(t *testing.T) {
		// Aircraft at 11000, no assigned descent — level flight
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL DETGY HAUPT",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  11000,
			InitialSpeed:     250,
			AssignedAltitude: 11000,
		})
		intent := f.nav.ExpediteDescent()
		AssertUnable(t, intent)
	})
}

// TestStartAirborneBelowCruise checks that an aircraft that spawns in flight
// starts at the highest initial altitude at or below both its cruise altitude
// and its ceiling, and at the lowest when none is.
func TestStartAirborneBelowCruise(t *testing.T) {
	alts := []int{17000, 11000, 12000, 9000}
	for _, tc := range []struct {
		name             string
		cruise, ceiling  float32
		expectedAltitude int
	}{
		{name: "cruise above all", cruise: 20000, ceiling: 41000, expectedAltitude: 17000},
		{name: "cruise between", cruise: 16000, ceiling: 41000, expectedAltitude: 12000},
		{name: "cruise at one", cruise: 11000, ceiling: 41000, expectedAltitude: 11000},
		{name: "ceiling below cruise", cruise: 20000, ceiling: 11500, expectedAltitude: 11000},
		{name: "cruise below all", cruise: 8000, ceiling: 41000, expectedAltitude: 9000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &Nav{Rand: rand.Make(), FinalAltitude: tc.cruise}
			n.Perf.Ceiling = tc.ceiling
			n.Perf.Speed.MaxTAS = 130

			i := n.startAirborne(alts, av.Airspeed{Value: 120}, &wx.Model{}, Time{})
			if alts[i] != tc.expectedAltitude {
				t.Errorf("spawned at %d, expected %d", alts[i], tc.expectedAltitude)
			}
			if n.FlightState.Altitude != float32(alts[i]) {
				t.Errorf("altitude %.0f, expected %d", n.FlightState.Altitude, alts[i])
			}
		})
	}
}

// The phase of flight moves forward with what the aircraft does. An
// expected approach makes it an arrival too, until a rollback takes the
// approach away again.
func TestFlightPhase(t *testing.T) {
	n := &Nav{FinalAltitude: 7000}
	check := func(what string, want FlightPhase) {
		t.Helper()
		if got := n.Phase(); got != want {
			t.Errorf("%s: phase %v, want %v", what, got, want)
		}
	}

	n.FlightState.Altitude = 3000
	n.updateProgress(nil)
	check("climbing", PhaseDeparture)

	n.FlightState.Altitude = 6950
	n.updateProgress(nil)
	check("at cruise", PhaseEnroute)

	n.Approach.Assigned = &av.Approach{Runway: "24"}
	check("expecting an approach", PhaseArrival)
	n.Approach = Approach{}
	check("approach rolled back", PhaseEnroute)

	star := av.Waypoint{Fix: "STARS"}
	star.SetOnSTAR(true)
	n.updateProgress(&star)
	check("passed a STAR fix", PhaseArrival)

	n.FlightState.Altitude = 3000
	n.updateProgress(nil)
	check("descending", PhaseArrival)
}
