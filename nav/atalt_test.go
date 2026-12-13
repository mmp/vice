// nav/atalt_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
)

// TestAssignLateralAtAltitude checks when a heading or direct-to given for an
// altitude starts, and the pilot's answer when the aircraft will not pass
// the altitude.
func TestAssignLateralAtAltitude(t *testing.T) {
	makeFlight := func(t *testing.T) *FlightTest {
		t.Helper()
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL DETGY HAUPT",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  11000,
			InitialSpeed:     250,
		})
	}
	heading := func(hdg math.MagneticHeading, turn av.TurnDirection) LateralInstruction {
		return LateralInstruction{Heading: hdg, Turn: turn}
	}
	assignedHeading := func(f *FlightTest) (math.MagneticHeading, bool) {
		if h := f.nav.Heading.Assigned; h != nil {
			return *h, true
		}
		return 0, false
	}
	// stepUntilStarted steps until started reports that the instruction
	// started and checks that it did so in the second the aircraft
	// descended through alt.
	stepUntilStarted := func(t *testing.T, f *FlightTest, alt float32, started func() bool) {
		t.Helper()
		prev := f.nav.FlightState.Altitude
		f.StepUntil("started the instruction", func() bool {
			if started() {
				return true
			}
			prev = f.nav.FlightState.Altitude
			return false
		})
		if cur := f.nav.FlightState.Altitude; prev < alt || cur > alt {
			t.Errorf("started descending from %.0f to %.0f, want it to pass %.0f", prev, cur, alt)
		}
	}
	headingStarted := func(f *FlightTest) func() bool {
		return func() bool { _, ok := assignedHeading(f); return ok }
	}

	t.Run("LeavingCurrentAltitude", func(t *testing.T) {
		f := makeFlight(t)
		assertNotUnable(t, f.nav.AssignAltitude(5000, false, f.simTime, 0))
		intent := f.nav.AssignLateralAtAltitude(11000, true, heading(90, av.TurnRight), f.simTime, 0)
		if _, ok := intent.(speech.AtAltitudeIntent); !ok {
			t.Fatalf("got %T, want AtAltitudeIntent", intent)
		}
		stepUntilStarted(t, f, 11000, headingStarted(f))
		if hdg, ok := assignedHeading(f); !ok || hdg != 90 || *f.nav.Heading.Turn != av.TurnRight {
			t.Errorf("heading %v (%v), want right 090 just after leaving 11,000", hdg, ok)
		}
		if f.nav.LateralAtAltitude != nil {
			t.Errorf("AtAltitude still set after it started")
		}
	})

	t.Run("ReachingOnTheWay", func(t *testing.T) {
		f := makeFlight(t)
		assertNotUnable(t, f.nav.AssignAltitude(5000, false, f.simTime, 0))
		assertNotUnable(t, f.nav.AssignLateralAtAltitude(8000, false, LateralInstruction{Fix: "HAUPT"}, f.simTime, 0))
		stepUntilStarted(t, f, 8000, func() bool { return f.nav.Waypoints[0].Fix == "HAUPT" })
		if f.nav.Waypoints[0].Fix != "HAUPT" || f.nav.DeferredNavHeading != nil {
			t.Errorf("not direct HAUPT on reaching 8,000: route %s", f.nav.Waypoints.Encode())
		}
	})

	t.Run("TurnByDegreesFromHeadingWhenStarted", func(t *testing.T) {
		f := makeFlight(t)
		assertNotUnable(t, f.nav.AssignAltitude(5000, false, f.simTime, 0))
		assertNotUnable(t, f.nav.AssignLateralAtAltitude(9000, true, LateralInstruction{Degrees: 30, Turn: av.TurnLeft},
			f.simTime, 0))
		before := f.nav.FlightState.Heading
		stepUntilStarted(t, f, 9000, headingStarted(f))
		hdg, ok := assignedHeading(f)
		if want := math.OffsetHeading(before, -30); !ok || math.HeadingDifference(hdg, want) > 3 {
			t.Errorf("heading %.0f, want about %.0f", hdg, want)
		}
	})

	t.Run("ReachingTheAssignedAltitude", func(t *testing.T) {
		f := makeFlight(t)
		f.nav.AssignAltitude(9000, false, f.simTime, 0)
		assertNotUnable(t, f.nav.AssignLateralAtAltitude(9000, false, heading(90, av.TurnClosest), f.simTime, 0))
		stepUntilStarted(t, f, 9000, headingStarted(f))
	})

	t.Run("JustLeftStartsNow", func(t *testing.T) {
		f := makeFlight(t)
		f.nav.AssignAltitude(5000, false, f.simTime, 0)
		f.nav.FlightState.Altitude = 10950
		intent := f.nav.AssignLateralAtAltitude(11000, true, heading(180, av.TurnClosest), f.simTime, 0)
		if _, ok := intent.(speech.HeadingIntent); !ok || f.nav.LateralAtAltitude != nil {
			t.Fatalf("got %T, want the plain HeadingIntent", intent)
		}
	})

	t.Run("ReachingCurrentAltitudeStartsNow", func(t *testing.T) {
		f := makeFlight(t)
		intent := f.nav.AssignLateralAtAltitude(11000, false, heading(180, av.TurnClosest), f.simTime, 0)
		if _, ok := intent.(speech.HeadingIntent); !ok {
			t.Fatalf("got %T, want the plain HeadingIntent", intent)
		}
		if f.nav.LateralAtAltitude != nil || f.nav.DeferredNavHeading == nil || f.nav.DeferredNavHeading.Heading.Assigned == nil {
			t.Errorf("heading not given as if alone")
		}
	})

	t.Run("NotPassing", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			assigned float32
			alt      float32
			leaving  bool
			target   bool
		}{
			{"LevelLeaving", 0, 11000, true, false},
			{"LevelReaching", 0, 9000, false, false},
			{"LeavingTheAssignedAltitude", 5000, 5000, true, true},
			{"AlreadyPassed", 5000, 12000, true, true},
			{"BeyondTheAssignedAltitude", 5000, 4000, false, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := makeFlight(t)
				if tc.assigned != 0 {
					f.nav.AssignAltitude(tc.assigned, false, f.simTime, 0)
				}
				intent := f.nav.AssignLateralAtAltitude(tc.alt, tc.leaving, heading(90, av.TurnClosest), f.simTime, 0)
				np, ok := intent.(speech.NotPassingAltitudeIntent)
				if !ok {
					t.Fatalf("got %T, want NotPassingAltitudeIntent", intent)
				}
				if (np.Target != nil) != tc.target {
					t.Errorf("target %v, want one: %v", np.Target, tc.target)
				}
				if f.nav.LateralAtAltitude != nil {
					t.Errorf("AtAltitude set for an altitude the aircraft won't pass")
				}
			})
		}
	})

	t.Run("InvalidFix", func(t *testing.T) {
		f := makeFlight(t)
		f.nav.AssignAltitude(5000, false, f.simTime, 0)
		AssertUnable(t, f.nav.AssignLateralAtAltitude(8000, true, LateralInstruction{Fix: "ZZZZZZ"}, f.simTime, 0))
		if f.nav.LateralAtAltitude != nil {
			t.Errorf("AtAltitude set for an invalid fix")
		}
	})

	t.Run("PresentHeadingWhenStarted", func(t *testing.T) {
		f := makeFlight(t)
		assertNotUnable(t, f.nav.AssignAltitude(5000, false, f.simTime, 0))
		assertNotUnable(t, f.nav.AssignLateralAtAltitude(9000, false, LateralInstruction{Present: true}, f.simTime, 0))
		stepUntilStarted(t, f, 9000, headingStarted(f))
		if hdg, _ := assignedHeading(f); math.HeadingDifference(hdg, f.nav.FlightState.Heading) > 1 {
			t.Errorf("assigned heading %.0f, flying %.0f", hdg, f.nav.FlightState.Heading)
		}
	})

	t.Run("AltitudeStoppingShortCancelsIt", func(t *testing.T) {
		f := makeFlight(t)
		f.nav.AssignAltitude(5000, false, f.simTime, 0)
		assertNotUnable(t, f.nav.AssignLateralAtAltitude(7000, false, heading(90, av.TurnClosest), f.simTime, 0))
		f.nav.AssignAltitude(8000, false, f.simTime, 0)
		f.Step(1)
		if f.nav.LateralAtAltitude != nil {
			t.Errorf("descent to 8,000 did not cancel the heading on reaching 7,000")
		}

		f = makeFlight(t)
		f.nav.AssignAltitude(5000, false, f.simTime, 0)
		assertNotUnable(t, f.nav.AssignLateralAtAltitude(7000, false, heading(90, av.TurnClosest), f.simTime, 0))
		f.nav.AssignAltitude(6000, false, f.simTime, 0)
		f.Step(1)
		if f.nav.LateralAtAltitude == nil {
			t.Errorf("descent to 6,000 canceled the heading on reaching 7,000")
		}
	})

	t.Run("LaterInstructionsReplaceIt", func(t *testing.T) {
		f := makeFlight(t)
		f.nav.AssignAltitude(5000, false, f.simTime, 0)
		f.nav.AssignLateralAtAltitude(8000, true, heading(90, av.TurnClosest), f.simTime, 0)
		f.nav.AssignLateralAtAltitude(9000, false, heading(120, av.TurnClosest), f.simTime, 0)
		if a := f.nav.LateralAtAltitude; a == nil || a.Trigger.Altitude != 9000 || a.Lateral.Heading != 120 {
			t.Errorf("second instruction did not replace the first: %+v", a)
		}
		f.nav.AssignHeading(200, av.TurnClosest, f.simTime, 0)
		if f.nav.LateralAtAltitude != nil {
			t.Errorf("heading did not cancel the instruction for an altitude")
		}
		f.nav.AssignLateralAtAltitude(9000, false, heading(120, av.TurnClosest), f.simTime, 0)
		f.nav.DirectFix("HAUPT", av.TurnClosest, f.simTime, 0)
		if f.nav.LateralAtAltitude != nil {
			t.Errorf("direct-to did not cancel the instruction for an altitude")
		}
	})
}

// TestAssignSpeedAtAltitude checks speed instructions given for an
// altitude.
func TestAssignSpeedAtAltitude(t *testing.T) {
	makeFlight := func(t *testing.T, alt float32) *FlightTest {
		t.Helper()
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL DETGY HAUPT",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  alt,
			InitialSpeed:     250,
		})
	}
	speed := func(kts float32) SpeedInstruction {
		sr := av.MakeAtSpeedRestriction(kts)
		return SpeedInstruction{Restriction: &sr}
	}

	t.Run("ReachingReducesThere", func(t *testing.T) {
		f := makeFlight(t, 11000)
		f.nav.AssignAltitude(5000, false, f.simTime, 0)
		intent := f.nav.AssignSpeedAtAltitude(8000, false, speed(210), f.temp())
		if _, ok := intent.(speech.AtAltitudeIntent); !ok {
			t.Fatalf("got %T, want AtAltitudeIntent", intent)
		}
		prev := f.nav.FlightState.Altitude
		f.StepUntil("took the speed", func() bool {
			if f.nav.Speed.Assigned != nil {
				return true
			}
			prev = f.nav.FlightState.Altitude
			return false
		})
		if prev < 8000 || f.nav.FlightState.Altitude > 8000 {
			t.Errorf("took the speed descending from %.0f to %.0f, want it to pass 8,000", prev, f.nav.FlightState.Altitude)
		}
		if sr := f.nav.Speed.Assigned; sr == nil || sr.Speed().Value != 210 || f.nav.Speed.AtAltitude != nil {
			t.Errorf("speed %v on reaching 8,000, want 210", sr)
		}
	})

	t.Run("LaterSpeedReplacesIt", func(t *testing.T) {
		f := makeFlight(t, 11000)
		f.nav.AssignAltitude(5000, false, f.simTime, 0)
		assertNotUnable(t, f.nav.AssignSpeedAtAltitude(8000, false, speed(210), f.temp()))
		sr := av.MakeAtSpeedRestriction(230)
		f.nav.AssignSpeed(&sr, false, f.temp())
		if f.nav.Speed.AtAltitude != nil {
			t.Errorf("speed assignment did not cancel the speed for 8,000")
		}
	})

	t.Run("ResumePublished", func(t *testing.T) {
		f := makeFlight(t, 11000)
		f.nav.AssignAltitude(5000, false, f.simTime, 0)
		sr := av.MakeAtSpeedRestriction(230)
		f.nav.AssignSpeed(&sr, false, f.temp())
		assertNotUnable(t, f.nav.AssignSpeedAtAltitude(10000, true,
			SpeedInstruction{Type: speech.SpeedResumePublished}, f.temp()))
		if f.nav.Speed.Assigned == nil {
			t.Fatalf("speed for an altitude replaced the speed assigned before it")
		}
		f.StepUntil("left 10,000", func() bool { return f.nav.Speed.AtAltitude == nil })
		if f.nav.Speed.Assigned != nil || f.nav.FlightState.Altitude >= 10000 || f.nav.FlightState.Altitude < 9900 {
			t.Errorf("at %.0f, assigned speed %v", f.nav.FlightState.Altitude, f.nav.Speed.Assigned)
		}
	})

	t.Run("MachWaitsForTransition", func(t *testing.T) {
		f := makeFlight(t, 20000)
		f.nav.AssignAltitude(30000, false, f.simTime, 0)
		mach := av.SpeedRestriction{NavigationRestriction: av.NavigationRestriction{Range: [2]float32{0.76, 0.76}}, IsMach: true}
		assertNotUnable(t, f.nav.AssignSpeedAtAltitude(23000, false, SpeedInstruction{Restriction: &mach}, f.temp()))
		f.StepUntil("took the Mach number", func() bool { return f.nav.Speed.AtAltitude == nil })
		if sr := f.nav.Speed.Assigned; sr == nil || !sr.IsMach || f.nav.FlightState.Altitude < av.MachTransitionAltitude {
			t.Errorf("at %.0f, assigned speed %v", f.nav.FlightState.Altitude, sr)
		}
	})

	// At FL240 the A320 is limited to Mach 0.77, so it takes 0.78 once it
	// climbs to where it can fly it.
	t.Run("RefusedSpeedWaitsWhileClimbing", func(t *testing.T) {
		f := makeFlight(t, 20000)
		f.nav.AssignAltitude(30000, false, f.simTime, 0)
		mach := av.SpeedRestriction{NavigationRestriction: av.NavigationRestriction{Range: [2]float32{0.78, 0.78}}, IsMach: true}
		assertNotUnable(t, f.nav.AssignSpeedAtAltitude(23000, false, SpeedInstruction{Restriction: &mach}, f.temp()))
		f.StepUntil("took the Mach number", func() bool { return f.nav.Speed.AtAltitude == nil })
		if sr := f.nav.Speed.Assigned; sr == nil || !sr.IsMach || f.nav.FlightState.Altitude <= 24100 {
			t.Errorf("at %.0f, assigned speed %v", f.nav.FlightState.Altitude, sr)
		}
	})

	t.Run("MachBelowTransition", func(t *testing.T) {
		f := makeFlight(t, 11000)
		f.nav.AssignAltitude(20000, false, f.simTime, 0)
		mach := av.SpeedRestriction{NavigationRestriction: av.NavigationRestriction{Range: [2]float32{0.78, 0.78}}, IsMach: true}
		AssertUnable(t, f.nav.AssignSpeedAtAltitude(15000, false, SpeedInstruction{Restriction: &mach}, f.temp()))
	})
}

// A heading given before takeoff, "on departure, fly heading 240" or a
// plain "fly heading 240", starts once the aircraft is 400' above the field
// and is still flown after the runway's centerline track ends there.
func TestLateralOnDeparture(t *testing.T) {
	for name, assign := range map[string]func(n *Nav, simTime Time) speech.CommandIntent{
		"on departure": func(n *Nav, simTime Time) speech.CommandIntent {
			return n.assignLateralOnDeparture(LateralInstruction{Heading: 240, Turn: av.TurnClosest})
		},
		"heading": func(n *Nav, simTime Time) speech.CommandIntent {
			return n.AssignHeading(240, av.TurnClosest, simTime, 0)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := makeCenterlineDeparture(t, nil)
			assertNotUnable(t, assign(d.nav, d.simTime))

			var aglAssigned float32 = -1
			for range 200 {
				d.nav.UpdateWithWeather("TEST001", d.wxs, nil, av.FlightRulesIFR, d.simTime, false)
				d.simTime = d.simTime.Add(time.Second)
				if aglAssigned < 0 && d.nav.Heading.Assigned != nil {
					aglAssigned = d.nav.FlightState.Altitude - float32(d.elevation)
				}
			}
			if aglAssigned < 400 || aglAssigned > 500 {
				t.Errorf("took the heading at %.0f' above the field; want 400'", aglAssigned)
			}
			if h := d.nav.Heading.Assigned; h == nil || *h != 240 {
				t.Errorf("assigned heading %v; want 240", h)
			} else if math.HeadingDifference(d.nav.FlightState.Heading, 240) > 5 {
				t.Errorf("flying %.0f; want 240", d.nav.FlightState.Heading)
			}
		})
	}
}

// "Climb via SID" before takeoff drops a heading given for after takeoff,
// so the aircraft flies its SID from the runway.
func TestClimbViaSIDOnDeparture(t *testing.T) {
	d := makeCenterlineDeparture(t, nil)
	for i := range d.nav.Waypoints {
		d.nav.Waypoints[i].SetOnSID(true)
	}
	assertNotUnable(t, d.nav.AssignHeading(240, av.TurnClosest, d.simTime, 0))
	assertNotUnable(t, d.nav.ClimbViaSID("PIKES3", nil, d.simTime, 0))
	if d.nav.LateralAtAltitude != nil {
		t.Error("still has the heading for after takeoff")
	}
	for range 200 {
		d.nav.UpdateWithWeather("TEST001", d.wxs, nil, av.FlightRulesIFR, d.simTime, false)
		d.simTime = d.simTime.Add(time.Second)
	}
	if h, ok := d.nav.AssignedHeading(); ok {
		t.Errorf("flying heading %.0f after takeoff; want the SID", h)
	}
}
