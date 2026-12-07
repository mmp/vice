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

// TestStartAirborneWithinCeiling checks that an aircraft that spawns in
// flight starts at one of the initial altitudes within its ceiling, drawing
// from all of them, and at the lowest when none is within it.
func TestStartAirborneWithinCeiling(t *testing.T) {
	n := &Nav{Rand: rand.Make()}
	n.Perf.Ceiling = 12500
	n.Perf.Speed.MaxTAS = 130
	alts := []int{17000, 11000, 12000, 9000}
	speed := av.Airspeed{Value: 120}

	drawn := make(map[int]bool)
	for range 200 {
		i := n.startAirborne(alts, speed, &wx.Model{}, Time{})
		if alts[i] > 12500 {
			t.Fatalf("spawned at %d, above the 12500 ceiling", alts[i])
		}
		if n.FlightState.Altitude != float32(alts[i]) {
			t.Fatalf("altitude %.0f, expected %d", n.FlightState.Altitude, alts[i])
		}
		drawn[alts[i]] = true
	}
	if len(drawn) != 3 {
		t.Errorf("drew %v, expected each of 11000, 12000, and 9000", drawn)
	}

	n.Perf.Ceiling = 8000
	if i := n.startAirborne(alts, speed, &wx.Model{}, Time{}); alts[i] != 9000 {
		t.Errorf("with every altitude above the ceiling, spawned at %d, expected the lowest, 9000", alts[i])
	}
}
