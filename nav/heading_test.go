// nav/heading_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
)

// TestHeadingAfterAltitudeDeferredBySpeedDoesNotRequestAltitude verifies
// that when a controller issues "descend and maintain X" followed by a
// speed reduction large enough to defer the altitude into AfterSpeed mode,
// then issues a heading off the STAR, the pilot does NOT ask "what altitude
// do you want us at?" — the altitude is still assigned, just deferred.
func TestHeadingAfterAltitudeDeferredBySpeedDoesNotRequestAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star LEFER/a4000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  9000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	f.AssignAltitude(3000)
	if f.nav.Altitude.Assigned == nil || *f.nav.Altitude.Assigned != 3000 {
		t.Fatalf("expected Assigned=3000 after AssignAltitude, got %v", f.nav.Altitude.Assigned)
	}

	// Speed delta of 60kt > 20kt threshold, which moves the assigned
	// altitude into AfterSpeed and clears Altitude.Assigned.
	f.AssignSpeed(190)
	if f.nav.Altitude.AfterSpeed == nil || f.nav.Altitude.AfterSpeed.Altitude != 3000 {
		t.Fatalf("expected AfterSpeed=3000 after AssignSpeed, got %v", f.nav.Altitude.AfterSpeed)
	}
	if f.nav.Altitude.Assigned != nil {
		t.Fatalf("expected Assigned=nil after deferral, got %v", *f.nav.Altitude.Assigned)
	}

	f.AssignHeading(310, av.TurnRight)

	if f.nav.Requests.Altitude {
		t.Error("pilot should not request altitude after heading: 3000 was already assigned (deferred via AfterSpeed)")
	}
}

// TestHeadingOffSTARWithNoAltitudeRequestsAltitude is the positive control
// for TestHeadingAfterAltitudeDeferredBySpeedDoesNotRequestAltitude: with
// no altitude assigned at all, the pilot should ask.
func TestHeadingOffSTARWithNoAltitudeRequestsAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star LEFER/a4000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  9000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	f.AssignHeading(310, av.TurnRight)

	if !f.nav.Requests.Altitude {
		t.Error("pilot should request altitude when vectored off STAR with no assigned altitude")
	}
}

// TestHeadingAheadOfSTARRequestsAltitudeAndLevels verifies that an arrival
// vectored before it reaches its STAR does what it would on the STAR: it
// asks for an altitude and levels off rather than descending toward the
// STAR's restrictions.
func TestHeadingAheadOfSTARRequestsAltitudeAndLevels(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "RST ZZIPR WELCM TEEOO MITEE/star BHAWK/a21000-26000/star STNLE/a17000-21000/star",
		DepartureAirport: "KMSP",
		ArrivalAirport:   "KORD",
		AircraftType:     "A320",
		InitialAltitude:  35000,
		InitialSpeed:     300,
	})
	f.StepUntil("descending", func() bool { return f.nav.FlightState.AltitudeRate < -500 })
	if f.nav.Waypoints[0].OnSTAR() {
		t.Fatalf("%s: expected to still be ahead of the STAR", f.nav.Waypoints[0].Fix)
	}

	f.AssignHeading(int(f.nav.FlightState.Heading), av.TurnClosest)
	if !f.nav.Requests.Altitude {
		t.Error("pilot should request altitude when vectored ahead of the STAR with no assigned altitude")
	}

	f.Step(60)
	leveled := f.nav.FlightState.Altitude
	f.Step(120)
	f.AssertAltitudeNear(leveled, 50)
}

// TestTurnDegrees checks that a turn by a number of degrees turns from the
// present heading and reads back what the heading cancels.
func TestTurnDegrees(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT LEFER ROSLY",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")
	start := f.nav.FlightState.Heading

	intent, ok := f.nav.TurnDegrees(30, av.TurnLeft, f.simTime, 0).(speech.HeadingIntent)
	if !ok {
		t.Fatalf("got %T, want a HeadingIntent", intent)
	}
	want := math.OffsetHeading(start, -30)
	if intent.Type != speech.HeadingTurnLeft || intent.Degrees != 30 || intent.Heading != want {
		t.Errorf("intent %+v, want a 30 degree left turn to %.0f", intent, want)
	}
	if !intent.CancelsApproach || f.nav.Approach.Cleared {
		t.Errorf("the turn should cancel the approach clearance and say so: %+v", intent)
	}

	intent, ok = f.nav.TurnDegrees(20, av.TurnRight, f.simTime, 0).(speech.HeadingIntent)
	if !ok || intent.Type != speech.HeadingTurnRight || intent.CancelsApproach {
		t.Errorf("intent %+v, want a right turn that cancels nothing", intent)
	}
}

// TestRunwayHeadingLeavesApproach checks that an aircraft cleared for an
// approach that is told to fly runway heading leaves the approach for the
// heading, however it was flying it, and that one that was not cleared
// refuses.
func TestRunwayHeadingLeavesApproach(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	newFlight := func(t *testing.T) *FlightTest {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        apg.ThresholdOffset(14, 0).DMSString() + " LEFER ROSLY",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  3000,
			InitialSpeed:     210,
			AssignedAltitude: 3000,
		})
		f.ExpectApproach("I22L")
		return f
	}
	runwayHeading := func(f *FlightTest) speech.CommandIntent {
		return f.nav.FlyRunwayHeading("KJFK", "", f.simTime, 0)
	}
	want := math.TrueToMagnetic(apg.RunwayHeading, apg.MagneticVariation)

	for _, tc := range []struct {
		name    string
		setUp   func(f *FlightTest)
		cancels bool
	}{
		{"on the approach", func(f *FlightTest) {
			f.ClearedApproach("I22L")
			f.Step(20)
		}, true},
		{"intercepting from a heading", func(f *FlightTest) {
			f.AssignHeading(250, av.TurnClosest)
			f.Step(20)
			f.ClearedApproach("I22L")
		}, true},
		{"at a fix", func(f *FlightTest) { assertNotUnable(t, f.AtFixCleared("ROSLY", "I22L", false)) }, true},
		{"after the clearance is cancelled", func(f *FlightTest) {
			f.ClearedApproach("I22L")
			f.nav.CancelApproachClearance()
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlight(t)
			tc.setUp(f)
			intent, ok := runwayHeading(f).(speech.HeadingIntent)
			if !ok {
				t.Fatalf("the pilot refused runway heading")
			}
			if intent.CancelsApproach != tc.cancels {
				t.Errorf("readback cancels approach: %v, want %v", intent.CancelsApproach, tc.cancels)
			}
			if f.nav.Approach.EffectivelyCleared() {
				t.Error("the clearance survived")
			}
			f.Step(120)
			if d := math.HeadingDifference(f.nav.FlightState.Heading, want); d > 1 {
				t.Errorf("flying heading %.0f, want %.0f", f.nav.FlightState.Heading, want)
			}
		})
	}

	t.Run("not cleared", func(t *testing.T) { AssertUnable(t, runwayHeading(newFlight(t))) })
}
