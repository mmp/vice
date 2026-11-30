// nav/speed_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/wx"
)

// TestViaProcedureSpeedOverridesPublished verifies that a speed assigned
// with climb via SID or descend via STAR, the "except maintain (speed)"
// form, replaces the procedure's published speeds, and that a plain via
// instruction cancels an assigned speed.
func TestViaProcedureSpeedOverridesPublished(t *testing.T) {
	newArrival := func(t *testing.T) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL/a10000/s250/star DETGY/a7000/s210/star HAUPT/a6000/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  11000,
			InitialSpeed:     250,
			AssignedAltitude: 11000,
		})
	}

	t.Run("STAR", func(t *testing.T) {
		f := newArrival(t)
		f.AfterTicks(10, func(f *FlightTest) {
			f.DescendViaSTAR()
			f.AssignSpeed(240)
		})
		f.AtFix("DETGY", func(f *FlightTest) { f.AssertSpeedNear(240, 10) })
		f.Run()
	})

	t.Run("PlainViaCancelsAssignedSpeed", func(t *testing.T) {
		f := newArrival(t)
		f.AfterTicks(10, func(f *FlightTest) {
			f.AssignSpeed(240)
			f.DescendViaSTAR()
			if f.nav.Speed.Assigned != nil {
				t.Errorf("expected descend via STAR to cancel the assigned speed, got %v", f.nav.Speed.Assigned)
			}
		})
		f.AtFix("DETGY", func(f *FlightTest) { f.AssertSpeedNear(210, 15) })
		f.Run()
	})

	t.Run("SID", func(t *testing.T) {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "IAH TTAPS/a4000-/s210 BOTLL/a5000- MMUGS GRAYN/a11000+ YOKEM SBI LLA",
			DepartureAirport: "KIAH",
			ArrivalAirport:   "KMCO",
			AircraftType:     "B739",
			InitialAltitude:  2500,
			InitialSpeed:     210,
			ClearedAltitude:  5000,
			OnSID:            true,
		})
		f.nav.FinalAltitude = 35000
		f.nav.FlightState.InitialDepartureClimb = true
		f.ClimbViaSID()
		f.AssignSpeed(250)

		f.AtFix("BOTLL", func(f *FlightTest) { f.AssertSpeedNear(250, 10) })
		f.Run()
	})
}

// TestSTARSpeedRestrictions verifies that STAR speed restrictions are
// respected at each fix (regression test for 9ae3110c).
func TestSTARSpeedRestrictions(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/s250/star DETGY/a7000/s210/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     280,
	})

	// Before DETGY: the SAJUL/s250 restriction should slow the aircraft.
	calls := 0
	f.BeforeFix("DETGY", func(f *FlightTest) {
		calls++
		if calls > 30 {
			f.AssertSpeedBelow(255)
		}
	})

	f.AtFix("DETGY", func(f *FlightTest) {
		f.AssertSpeedNear(210, 15)
	})

	f.Run()
}

// TestSpeedStepDownDoesNotAccelerate verifies that an aircraft slowing for
// a fix's speed restriction doesn't speed back up to the higher one carried
// from the fix before while it waits to slow further.
func TestSpeedStepDownDoesNotAccelerate(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "BOOVE/s280 SHMPP/s280 CURLE/s270 MOWWW/s240",
		DepartureAirport: "KLAX",
		ArrivalAirport:   "KDFW",
		AircraftType:     "A321",
		InitialAltitude:  15000,
		InitialSpeed:     280,
		AssignedAltitude: 15000,
		OnSTAR:           true,
	})

	ias := f.nav.FlightState.IAS
	f.BetweenFixes("SHMPP", "MOWWW", func(f *FlightTest) {
		if f.nav.FlightState.IAS > ias {
			f.t.Errorf("accelerated from %.2f to %.2f", ias, f.nav.FlightState.IAS)
		}
		ias = f.nav.FlightState.IAS
	})
	f.AtFix("CURLE", func(f *FlightTest) { f.AssertSpeedNear(270, 2) })
	f.Run()
}

// TestCrossFixAtSpeedCarriesForward verifies that a crossing speed the
// controller gives for a fix is held after the fix: told to cross JAMIE at
// 210 where 230 is charted, the aircraft doesn't speed back up to 230 past
// JAMIE. It is held as an assigned speed, so a later via clearance cancels
// it and restores the charted speed, and a speed instruction given after it
// takes precedence.
func TestCrossFixAtSpeedCarriesForward(t *testing.T) {
	const next = "N037.35.18.411,W076.13.00.468"
	newFlight := func(t *testing.T) *FlightTest {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "ZJAAY ARICE JAMIE/s230 " + next,
			DepartureAirport: "KBOS",
			ArrivalAirport:   "KRIC",
			AircraftType:     "A320",
			InitialAltitude:  7000,
			InitialSpeed:     250,
			OnSTAR:           true,
		})
		sr := av.MakeAtSpeedRestriction(210)
		f.nav.CrossFixAt("JAMIE", nil, &sr, f.temp())
		return f
	}

	t.Run("HeldPastFix", func(t *testing.T) {
		f := newFlight(t)
		f.BetweenFixes(next, "KRIC", func(f *FlightTest) { f.AssertSpeedNear(210, 5) })
		f.Run()
	})

	t.Run("DescendViaRestoresCharted", func(t *testing.T) {
		f := newFlight(t)
		f.AtFix("JAMIE", func(f *FlightTest) { f.DescendViaSTAR() })
		f.BetweenFixes(next, "KRIC", func(f *FlightTest) { f.AssertSpeedNear(230, 5) })
		f.Run()
	})

	t.Run("LaterSpeedKept", func(t *testing.T) {
		f := newFlight(t)
		f.AssignSpeed(190)
		f.BetweenFixes("JAMIE", "KRIC", func(f *FlightTest) { f.AssertSpeedBelow(195) })
		f.Run()
	})
}

// TestSpeed250Below10000 verifies that aircraft decelerate to 250kt or
// below when descending through 10000 ft.
func TestSpeed250Below10000(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  12000,
		InitialSpeed:     280,
	})

	// At DETGY (7000), the aircraft has descended through 10000 and
	// should have slowed to 250 or below.
	f.AtFix("DETGY", func(f *FlightTest) {
		f.AssertSpeedBelow(255)
	})

	f.Run()
}

// TestExpediteDescentSlowsTo250 verifies that an aircraft expediting a
// descent from above 10,000 feet at more than 250 knots still slows to 250
// before descending through it: an expedited descent otherwise holds the
// aircraft's speed.
func TestExpediteDescentSlowsTo250(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  12000,
		InitialSpeed:     280,
		AssignedAltitude: 12000,
	})
	f.AssignAltitude(6000)
	f.ExpediteDescent()

	f.StepUntil("descended below 10,000 feet", func() bool { return f.nav.FlightState.Altitude < 10000 })
	f.AssertSpeedBelow(251)
}

// TestExpediteHoldsSpeedAboveTenThousand verifies that an expedited descent
// that stays above 10,000 feet holds the aircraft's speed as usual, taking
// up an assigned speed once it levels off: only the 250 knot limit below
// 10,000 feet overrides the expedite.
func TestExpediteHoldsSpeedAboveTenThousand(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  12000,
		InitialSpeed:     260,
		AssignedAltitude: 12000,
	})
	f.AssignSpeed(250)
	f.AssignAltitude(11000)
	f.ExpediteDescent()

	minIAS := f.nav.FlightState.IAS
	f.StepUntil("leveled at 11,000 feet", func() bool {
		if f.nav.FlightState.Altitude <= 11050 {
			return true
		}
		minIAS = min(minIAS, f.nav.FlightState.IAS)
		return false
	})
	if minIAS < 259 {
		t.Errorf("slowed to %.0f knots during the expedited descent", minIAS)
	}
	f.StepUntil("slowed to 250 knots", func() bool { return f.nav.FlightState.IAS <= 250 })
}

// TestAssignedSpeedThroughTenThousand verifies that an aircraft descending
// through 10,000 feet with an assigned speed flies 250 knots or less below
// it. An assignment that 250 knots satisfies stays in effect; one that it
// doesn't is canceled.
func TestAssignedSpeedThroughTenThousand(t *testing.T) {
	for _, c := range []struct {
		speed string
		kept  bool
	}{
		{"250+", true},
		{"280-", true},
		{"240-280", true},
		{"260+", false},
	} {
		t.Run(c.speed, func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "SAJUL DETGY HAUPT",
				DepartureAirport: "KMCO",
				ArrivalAirport:   "KJFK",
				AircraftType:     "A320",
				InitialAltitude:  12000,
				InitialSpeed:     280,
				AssignedAltitude: 12000,
			})
			sr, err := av.ParseSpeedRestriction(c.speed)
			if err != nil {
				t.Fatal(err)
			}
			f.nav.AssignSpeed(sr, false, f.temp())
			f.AssignAltitude(6000)

			f.StepUntil("descended to 7,000 feet", func() bool {
				if fs := f.nav.FlightState; fs.Altitude < 10000 && fs.IAS > 250 {
					t.Fatalf("%.0f knots at %.0f feet", fs.IAS, fs.Altitude)
				}
				return f.nav.FlightState.Altitude < 7000
			})
			if kept := f.nav.Speed.Assigned != nil; kept != c.kept {
				t.Errorf("assignment kept: got %v, want %v", kept, c.kept)
			}
		})
	}
}

// TestAssignedSpeedAtTenThousand verifies that the 250 knot limit applies
// only below 10,000 feet: an aircraft level at 10,000 feet keeps its speed
// under an "or greater" assignment, then slows before it descends below.
func TestAssignedSpeedAtTenThousand(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     280,
		AssignedAltitude: 10000,
	})
	sr := av.MakeAtOrAboveSpeedRestriction(250)
	f.nav.AssignSpeed(&sr, false, f.temp())
	f.Step(30)
	f.AssertSpeedNear(280, 2)

	f.AssignAltitude(6000)
	f.StepUntil("descended below 10,000 feet", func() bool { return f.nav.FlightState.Altitude < 10000 })
	f.AssertSpeedBelow(251)
}

// TestExpediteWithAssignedSpeedSlowsTo250 verifies that an aircraft
// expediting a descent through 10,000 feet slows to 250 knots or less
// before it descends below when its assigned speed is less than 250. The
// speed is within 20 knots of the aircraft's, so the descent doesn't wait
// for it.
func TestExpediteWithAssignedSpeedSlowsTo250(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     260,
		AssignedAltitude: 11000,
	})
	f.AssignAltitude(6000)
	f.ExpediteDescent()
	f.AssignSpeed(245)

	f.StepUntil("descended below 10,000 feet", func() bool { return f.nav.FlightState.Altitude < 10000 })
	f.AssertSpeedBelow(251)
}

// TestChartedSpeedBelowTenThousand verifies that a charted speed above 250
// knots isn't flown below 10,000 feet: an aircraft the controller has taken
// below the altitudes charted with it stays at 250, both on the way to the
// fix and past it.
func TestChartedSpeedBelowTenThousand(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a11000-12000/s270/star DETGY/a6000/star HAUPT/a5000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
		AssignedAltitude: 8000,
		OnSTAR:           true,
	})
	f.BeforeFix("DETGY", func(f *FlightTest) { f.AssertSpeedBelow(250) })
	f.Run()
}

// TestControllerCrossingSpeedBelowTenThousand verifies that a controller's
// crossing speed above 250 knots is flown below 10,000 feet.
func TestControllerCrossingSpeedBelowTenThousand(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
		AssignedAltitude: 8000,
		OnSTAR:           true,
	})
	sr := av.MakeAtSpeedRestriction(280)
	f.nav.CrossFixAt("DETGY", nil, &sr, f.temp())
	f.AtFix("DETGY", func(f *FlightTest) { f.AssertSpeedNear(280, 5) })
	f.Run()
}

// TestSpeedInstructionLimits verifies that a pilot refuses an assigned or
// crossing speed that the aircraft can't fly but accepts a range it can fly
// part of.
func TestSpeedInstructionLimits(t *testing.T) {
	newFlight := func(t *testing.T) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL/star DETGY/star HAUPT/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  8000,
			InitialSpeed:     250,
			AssignedAltitude: 8000,
		})
	}
	for _, c := range []struct {
		speed  string
		unable bool
	}{
		{"400", true},
		{"400-", false},
		{"100", true},
		{"100+", false},
		{"280", false},
	} {
		t.Run(c.speed, func(t *testing.T) {
			sr, err := av.ParseSpeedRestriction(c.speed)
			if err != nil {
				t.Fatal(err)
			}

			f := newFlight(t)
			_, unable := f.nav.AssignSpeed(sr, false, f.temp()).(speech.UnableIntent)
			if unable != c.unable {
				t.Errorf("AssignSpeed: unable %v, want %v", unable, c.unable)
			}

			f = newFlight(t)
			_, unable = f.nav.CrossFixAt("DETGY", nil, sr, f.temp()).(speech.UnableIntent)
			if unable != c.unable {
				t.Errorf("CrossFixAt: unable %v, want %v", unable, c.unable)
			}

			f = newFlight(t)
			hdg := math.TrueToMagnetic(math.Heading2LL(f.nav.Waypoints[1].Location, f.nav.Waypoints[0].Location),
				f.nav.FlightState.MagneticVariation)
			dir, err := math.ParseCardinalOrdinalDirection(math.ShortCompass(hdg))
			if err != nil {
				t.Fatal(err)
			}
			_, unable = f.nav.CrossDistanceFromFixAt("DETGY", 2, dir, nil, sr, f.temp()).(speech.UnableIntent)
			if unable != c.unable {
				t.Errorf("CrossDistanceFromFixAt: unable %v, want %v", unable, c.unable)
			}
		})
	}
}

// TestClearedApproachSpeedBelowTenThousand verifies that an approach
// clearance, which ends an assigned speed, leaves an aircraft below 10,000
// feet that was assigned more than 250 knots to slow to 250.
func TestClearedApproachSpeedBelowTenThousand(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/a4000/star ROSLY/a3000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  6000,
		InitialSpeed:     250,
		AssignedAltitude: 6000,
	})
	f.AssignSpeed(280)
	f.StepUntil("sped up to 280 knots", func() bool { return f.nav.FlightState.IAS >= 280 })

	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")
	f.StepUntil("slowed to 250 knots", func() bool { return f.nav.FlightState.IAS <= 250 })
	// Closer in, it would slow for the approach anyway.
	if d, ok := f.nav.approachDistanceRemaining(); !ok || d < 10 {
		t.Errorf("slowed to 250 knots only %.1f nm from the end of the approach", d)
	}
}

// TestAfterFixSpeed verifies that "after fix, maintain speed" fires
// when the aircraft passes the named fix (regression test for 3155bf14).
func TestAfterFixSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	f.AfterFixSpeed("DETGY", 210)

	// Before DETGY: speed should stay near 250
	f.BeforeFix("DETGY", func(f *FlightTest) {
		f.AssertSpeedAbove(240)
	})

	// After DETGY the after-fix speed fires and the aircraft decelerates
	f.AtFix("HAUPT", func(f *FlightTest) {
		f.AssertSpeedNear(210, 15)
	})

	f.Run()
}

func TestAssignSpeedUntilPreservesRangeRestriction(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	until := &speech.SpeedUntil{Fix: "DETGY"}

	above := av.MakeAtOrAboveSpeedRestriction(250)
	aboveIntent, ok := f.nav.AssignSpeedUntil(&above, until, f.temp()).(speech.SpeedIntent)
	if !ok {
		t.Fatalf("expected SpeedIntent for at-or-above speed until, got %T", aboveIntent)
	}
	if aboveIntent.Type != speech.SpeedAtOrAbove || aboveIntent.Until != until {
		t.Fatalf("expected at-or-above speed until intent, got %+v", aboveIntent)
	}

	below := av.MakeAtOrBelowSpeedRestriction(210)
	belowIntent, ok := f.nav.AssignSpeedUntil(&below, until, f.temp()).(speech.SpeedIntent)
	if !ok {
		t.Fatalf("expected SpeedIntent for at-or-below speed until, got %T", belowIntent)
	}
	if belowIntent.Type != speech.SpeedAtOrBelow || belowIntent.Until != until {
		t.Fatalf("expected at-or-below speed until intent, got %+v", belowIntent)
	}
}

func TestAssignedAtOrAboveSpeedDoesNotAccelerateWhenAlreadyCompliant(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "B38M",
		InitialAltitude:  3000,
		InitialSpeed:     210,
		OnSTAR:           true,
	})

	sr := av.MakeAtOrAboveSpeedRestriction(190)
	f.nav.AssignSpeed(&sr, false, f.temp())

	targetAltitude, _, _ := f.nav.TargetAltitude()
	targetSpeed, _ := f.nav.TargetSpeed(targetAltitude, f.rules, f.weather(f.nav.FlightState.Altitude), nil, false)
	if targetSpeed != f.nav.FlightState.IAS {
		t.Fatalf("target speed = %.0f, want current compliant speed %.0f", targetSpeed, f.nav.FlightState.IAS)
	}
}

func TestAssignedAtOrBelowSpeedDoesNotAccelerateWhenAlreadyCompliant(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "B38M",
		InitialAltitude:  3000,
		InitialSpeed:     190,
		OnSTAR:           true,
	})

	sr := av.MakeAtOrBelowSpeedRestriction(210)
	f.nav.AssignSpeed(&sr, false, f.temp())

	targetAltitude, _, _ := f.nav.TargetAltitude()
	targetSpeed, _ := f.nav.TargetSpeed(targetAltitude, f.rules, f.weather(f.nav.FlightState.Altitude), nil, false)
	if targetSpeed != f.nav.FlightState.IAS {
		t.Fatalf("target speed = %.0f, want current compliant speed %.0f", targetSpeed, f.nav.FlightState.IAS)
	}
}

// TestVisualApproachSpeedUntilFiveMileFinal verifies that "maintain X
// until 5 mile final" holds the assigned speed until the aircraft is
// inside 5 NM of the runway threshold on a visual approach. Regression
// for a bug where the speed restriction was cancelled ~3 NM early
// because visual-approach routes didn't terminate with the arrival
// airport (so DistanceToEndOfApproach measured to the _3NM_FINAL
// waypoint instead of the threshold).
func TestVisualApproachSpeedUntilFiveMileFinal(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	// setupClearedVisual lays down [intercept (10nm), _22L_3NM_FINAL (3nm),
	// threshold, arrival airport]. Simulate the aircraft having already
	// passed the intercept fix so the remaining route is
	// [3NM_FINAL, threshold, airport].
	intercept := f.nav.Waypoints[0].Location
	final3 := f.nav.Waypoints[1].Location
	f.nav.Waypoints = f.nav.Waypoints[1:]

	// Position the aircraft 7 NM from the threshold (4 NM before 3NM_FINAL).
	pos7 := math.Point2LL(math.Lerp2f(4.0/7.0, final3, intercept))
	f.nav.FlightState.Position = pos7

	if d, err := f.nav.DistanceToEndOfApproach(); err != nil {
		t.Fatalf("DistanceToEndOfApproach error: %v", err)
	} else if d < 6.5 || d > 7.5 {
		t.Fatalf("at 7 NM final: DistanceToEndOfApproach = %.2f, want ~7", d)
	}

	sr := av.MakeAtSpeedRestriction(210)
	f.nav.AssignSpeedUntil(&sr, &speech.SpeedUntil{MileFinal: 5}, f.temp())
	if f.nav.Speed.Assigned == nil {
		t.Fatal("AssignSpeedUntil should store the speed restriction")
	}

	targetAltitude, _, _ := f.nav.TargetAltitude()
	spd, _ := f.nav.TargetSpeed(targetAltitude, f.rules, f.weather(f.nav.FlightState.Altitude), nil, false)
	if f.nav.Speed.Assigned == nil {
		t.Fatal("speed restriction cleared too early at 7 NM from threshold")
	}
	if spd < 205 || spd > 215 {
		t.Errorf("at 7 NM final: target speed = %.0f, want ~210", spd)
	}

	// Move to 4 NM from threshold (1 NM before 3NM_FINAL); the hardcoded
	// "inside 5 mile final" cancellation should now fire.
	pos4 := math.Point2LL(math.Lerp2f(1.0/7.0, final3, intercept))
	f.nav.FlightState.Position = pos4
	if d, err := f.nav.DistanceToEndOfApproach(); err != nil {
		t.Fatalf("DistanceToEndOfApproach error: %v", err)
	} else if d < 3.5 || d > 4.5 {
		t.Fatalf("at 4 NM final: DistanceToEndOfApproach = %.2f, want ~4", d)
	}

	f.Step(1)
	if f.nav.Speed.Assigned != nil {
		t.Errorf("speed restriction should be cleared inside 5 NM final, still set to %v", f.nav.Speed.Assigned)
	}
}

// TestDirectSpeedCancelsAfterFixSpeed verifies that a direct speed
// assignment clears any pending after-fix speed (regression test for 3155bf14).
func TestDirectSpeedCancelsAfterFixSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	f.AfterFixSpeed("DETGY", 210)

	// After setting after-fix, assign a direct speed — should clear it
	f.AfterTicks(30, func(f *FlightTest) {
		f.AssignSpeed(230)
		// The after-fix speed for DETGY should be cleared
		nfa := f.nav.FixAssignments["DETGY"]
		if nfa.Depart.Speed != nil {
			t.Errorf("after-fix speed for DETGY should be nil after direct speed assignment, got %v", nfa.Depart.Speed)
		}
	})

	f.AtFix("DETGY", func(f *FlightTest) {
		// Should be near 230 (the direct assignment), not 210
		f.AssertSpeedNear(230, 15)
	})

	f.Run()
}

// TestCompoundSpeed verifies multi-segment speed assignments
// (regression test for fa6cd545).
func TestCompoundSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star ROSLY/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     280,
		OnSTAR:           true,
	})

	sr250 := av.MakeAtSpeedRestriction(250)
	sr210 := av.MakeAtSpeedRestriction(210)
	sr180 := av.MakeAtSpeedRestriction(180)
	f.CompoundSpeed([]speech.CompoundSpeedSegment{
		{Speed: &sr250, UntilFix: "DETGY"},
		{Speed: &sr210, UntilFix: "HAUPT"},
		{Speed: &sr180},
	})

	// Before DETGY: speed should be decelerating toward 250
	calls := 0
	f.BeforeFix("DETGY", func(f *FlightTest) {
		calls++
		if calls > 30 {
			f.AssertSpeedBelow(255)
		}
	})

	// At HAUPT: the 210 segment has been active since DETGY
	f.AtFix("HAUPT", func(f *FlightTest) {
		f.AssertSpeedNear(210, 15)
	})

	// After HAUPT: the 180 segment kicks in
	f.AtFix("LEFER", func(f *FlightTest) {
		f.AssertSpeedNear(180, 15)
	})

	f.Run()
}

// TestAfterFixDescendAltitude verifies "after fix, descend and maintain"
// (regression test for 9274cf11).
func TestAfterFixDescendAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star LEFER/a4000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
	})

	f.AfterFixAltitude("DETGY", 5000)

	// At DETGY: the after-fix altitude should be assigned
	f.AtFix("DETGY", func(f *FlightTest) {
		if f.nav.Altitude.Assigned == nil || *f.nav.Altitude.Assigned != 5000 {
			t.Errorf("at DETGY: expected assigned altitude 5000, got %v", f.nav.Altitude.Assigned)
		}
	})

	// At HAUPT: aircraft should have descended past the charted 6000
	// toward the assigned 5000. (HAUPT has a large course change, so it is
	// sequenced ~2.4nm before the fix when the fly-by turn begins, with
	// some of the descent still to come.)
	f.AtFix("HAUPT", func(f *FlightTest) {
		f.AssertAltitudeNear(5000, 350)
	})

	f.Run()
}

// TestDeferredSpeedHoldsCurrentSpeed verifies that a speed reduction
// deferred by a subsequent altitude assignment ("reduce speed to 180",
// then "descend and maintain 6,000") is flown by holding the current speed
// during the descent rather than accelerating back to the default speed
// profile.
func TestDeferredSpeedHoldsCurrentSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	var deferredIAS float32
	f.AfterTicks(5, func(f *FlightTest) {
		f.AssignSpeed(180)
	})
	f.AfterTicks(25, func(f *FlightTest) {
		// Still more than 20kts from 180, so the reduction is deferred.
		f.AssignAltitude(6000)
		if f.nav.Speed.AfterAltitude == nil {
			t.Fatalf("speed assignment was not deferred by the descent")
		}
		deferredIAS = f.nav.FlightState.IAS
	})

	f.BeforeFix("DETGY", func(f *FlightTest) {
		if deferredIAS > 0 {
			f.AssertSpeedBelow(deferredIAS + 1)
		}
	})

	// Once level at 6,000, the deferred reduction takes effect.
	f.AfterTicks(300, func(f *FlightTest) {
		f.AssertAltitudeNear(6000, 50)
		f.AssertSpeedNear(180, 5)
	})

	f.Run()
}

// TestThenSpeedHoldsCurrentSpeed verifies the same for an explicitly
// deferred assignment: "descend and maintain 6,000, then reduce speed to
// 180".
func TestThenSpeedHoldsCurrentSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     210,
		OnSTAR:           true,
	})

	var deferredIAS float32
	f.AfterTicks(5, func(f *FlightTest) {
		f.AssignAltitude(6000)
		f.AssignSpeedAfterAltitude(180)
		deferredIAS = f.nav.FlightState.IAS
	})

	f.BeforeFix("DETGY", func(f *FlightTest) {
		if deferredIAS > 0 {
			f.AssertSpeedBelow(deferredIAS + 1)
		}
	})

	f.AfterTicks(300, func(f *FlightTest) {
		f.AssertAltitudeNear(6000, 50)
		f.AssertSpeedNear(180, 5)
	})

	f.Run()
}

// TestSpeedNotDeferredWhenLevel verifies that restating the altitude an
// aircraft is already level at does not defer an in-progress speed
// reduction; there is no level off to defer it to, so it would never take
// effect.
func TestSpeedNotDeferredWhenLevel(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	f.AfterTicks(5, func(f *FlightTest) {
		f.AssignSpeed(180)
	})
	f.AfterTicks(25, func(f *FlightTest) {
		f.AssignAltitude(8000)
		if f.nav.Speed.AfterAltitude != nil {
			t.Errorf("speed assignment deferred to the current altitude")
		}
	})

	f.AfterTicks(150, func(f *FlightTest) {
		f.AssertSpeedNear(180, 5)
	})

	f.Run()
}

// TestAssignedSpeedIsFlown verifies that the fastest speed an aircraft
// accepts is the speed it actually flies: its groundspeed matches the TAS
// for its IAS rather than being held to its cruise speed.
func TestAssignedSpeedIsFlown(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "C172",
		InitialAltitude:  5000,
		InitialSpeed:     100,
		AssignedAltitude: 5000,
	})

	maxIAS := 10 * math.Floor(f.nav.maxIAS(f.temp())/10)
	over := av.MakeAtSpeedRestriction(maxIAS + 10)
	AssertUnable(t, f.nav.AssignSpeed(&over, false, f.temp()))

	sr := av.MakeAtSpeedRestriction(maxIAS)
	if intent, ok := f.nav.AssignSpeed(&sr, false, f.temp()).(speech.UnableIntent); ok {
		t.Fatalf("%.0f knots: unexpected unable: %v", maxIAS, intent)
	}

	f.AfterTicks(120, func(f *FlightTest) {
		f.AssertSpeedNear(maxIAS, 1)
		tas := av.IASToTAS(f.nav.FlightState.IAS, f.nav.FlightState.Altitude, f.temp())
		if tas <= f.nav.Perf.Speed.CruiseTAS {
			t.Errorf("TAS %.1f for %.0f KIAS should exceed the %.0f knot cruise TAS", tas, maxIAS, f.nav.Perf.Speed.CruiseTAS)
		}
		if math.Abs(f.nav.FlightState.GS-tas) > 1 {
			t.Errorf("groundspeed %.1f doesn't match TAS %.1f in calm wind", f.nav.FlightState.GS, tas)
		}
	})
	f.Run()
}

// TestJetMaxSpeedBelowCrossover verifies that jets are limited by the
// estimated V_MO at low altitude rather than their maximum TAS converted to
// IAS.
func TestJetMaxSpeedBelowCrossover(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
		AssignedAltitude: 10000,
	})

	if m := f.nav.maxIAS(f.temp()); m < 300 || m > 360 {
		t.Errorf("A320 maximum IAS at 10,000': got %.1f, want 300-360", m)
	}
	fast := av.MakeAtSpeedRestriction(400)
	AssertUnable(t, f.nav.AssignSpeed(&fast, false, f.temp()))
	ok := av.MakeAtSpeedRestriction(300)
	if intent, unable := f.nav.AssignSpeed(&ok, false, f.temp()).(speech.UnableIntent); unable {
		t.Errorf("300 knots: unexpected unable: %v", intent)
	}
}

// TestSlowestPracticalBelowMinSpeed verifies that an aircraft whose
// performance data has a minimum speed above its landing speed can still
// slow to the speed it was cleared for.
func TestSlowestPracticalBelowMinSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "B732",
		InitialAltitude:  5000,
		InitialSpeed:     180,
		AssignedAltitude: 5000,
	})
	if f.nav.Perf.Speed.Min <= f.nav.Perf.Speed.Landing+5 {
		t.Fatalf("B732 performance data no longer has min %.0f above landing+5 %.0f",
			f.nav.Perf.Speed.Min, f.nav.Perf.Speed.Landing+5)
	}

	f.nav.MaintainSlowestPractical()
	f.AfterTicks(120, func(f *FlightTest) {
		f.AssertSpeedNear(f.nav.Perf.Speed.Landing+5, 1)
	})
	f.Run()
}

// TestMachAssignmentLimits verifies that Mach assignments are limited by
// what the aircraft can actually fly and that an accepted Mach number is
// reached.
func TestMachAssignmentLimits(t *testing.T) {
	flight := func(acType string, alt, mach float32) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL DETGY HAUPT",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     acType,
			InitialAltitude:  alt,
			InitialSpeed:     av.MachToIAS(mach, alt),
			AssignedAltitude: alt,
		})
	}
	assign := func(f *FlightTest, mach float32) speech.CommandIntent {
		sr := av.MakeMachRestriction(mach)
		return f.nav.AssignSpeed(&sr, false, f.temp())
	}
	accepted := func(f *FlightTest, mach float32) {
		t.Helper()
		if intent, ok := assign(f, mach).(speech.UnableIntent); ok {
			t.Errorf("M%.2f: unexpected unable: %v", mach, intent)
		}
	}

	// The C56X's maximum TAS is reached at about M0.64 at FL350, well
	// below its maximum Mach number.
	f := flight("C56X", 35000, .60)
	AssertUnable(t, assign(f, .70))
	AssertUnable(t, assign(f, .65))
	accepted(f, .64)
	f.AfterTicks(120, func(f *FlightTest) {
		if m := f.nav.Mach(); math.Abs(m-.64) > .005 {
			t.Errorf("C56X at FL350: got M%.3f, want M0.64", m)
		}
	})
	f.Run()

	// When the maximum Mach number is the limit, it is accepted exactly.
	f = flight("A320", 35000, .78)
	accepted(f, .83)
	AssertUnable(t, assign(f, .84))

	// Mach may be assigned at FL240 and above.
	accepted(flight("A320", 24000, .60), .65)
	AssertUnable(t, assign(flight("A320", 23000, .60), .65))
}

// TestMachAssignmentDefersClimb verifies that a climb deferred until an
// assigned Mach number is reached isn't left pending indefinitely.
func TestMachAssignmentDefersClimb(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "C56X",
		InitialAltitude:  35000,
		InitialSpeed:     av.MachToIAS(.55, 35000),
		AssignedAltitude: 35000,
	})
	f.AssignAltitude(39000)
	f.AssignMach("M64")
	if f.nav.Altitude.AfterSpeed == nil {
		t.Fatal("expected the climb to be deferred until the speed change completes")
	}

	f.AfterTicks(600, func(f *FlightTest) {
		f.AssertAltitudeAbove(36000)
	})
	f.Run()
}

// TestAltitudeAfterMach verifies that an altitude assigned to follow an
// assigned Mach number is flown once the aircraft reaches it, and right
// away if the aircraft is already there.
func TestAltitudeAfterMach(t *testing.T) {
	flight := func(mach float32) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL DETGY HAUPT",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  33000,
			InitialSpeed:     av.MachToIAS(mach, 33000),
			AssignedAltitude: 33000,
		})
	}

	f := flight(.74)
	f.AssignMach("M78")
	intent := f.nav.AssignAltitude(37000, true, f.simTime, 0)
	if ai, ok := intent.(speech.AltitudeIntent); !ok || ai.AfterSpeed == nil || *ai.AfterSpeed != av.MakeMach(.78) {
		t.Fatalf("expected a climb after reaching M0.78, got %T: %v", intent, intent)
	}
	f.AfterTicks(600, func(f *FlightTest) {
		f.AssertAltitudeAbove(34000)
	})
	f.Run()

	f = flight(.78)
	f.AssignMach("M78")
	f.nav.AssignAltitude(37000, true, f.simTime, 0)
	if f.nav.Altitude.AfterSpeed != nil {
		t.Error("climb deferred though the aircraft is already at the assigned Mach number")
	}
}

// TestCrossFixAtMach verifies that a Mach crossing restriction is flown as
// that Mach number rather than as an indicated airspeed.
func TestCrossFixAtMach(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  33000,
		InitialSpeed:     av.MachToIAS(.78, 33000),
		AssignedAltitude: 33000,
	})
	sr := av.MakeMachRestriction(.76)
	f.nav.CrossFixAt("HAUPT", nil, &sr, f.temp())
	f.BeforeFix("HAUPT", func(f *FlightTest) {
		if m := f.nav.Mach(); m < .755 {
			t.Fatalf("tick %d: slowed to M%.3f before HAUPT", f.tick, m)
		}
	})
	f.AfterTicks(400, func(f *FlightTest) {
		if m := f.nav.Mach(); math.Abs(m-.76) > .005 {
			t.Errorf("after HAUPT: got M%.3f, want M0.76", m)
		}
	})
	f.Run()
}

// TestMachRangeAssignment verifies that an aircraft assigned a Mach number
// or greater, or or less, keeps its speed if it complies and otherwise
// changes to the assigned Mach number.
func TestMachRangeAssignment(t *testing.T) {
	for _, test := range []struct {
		initial  float32
		assigned string
		want     float32
		typ      speech.SpeedType
	}{
		{initial: .80, assigned: "M78+", want: .80, typ: speech.SpeedAtOrAbove},
		{initial: .74, assigned: "M78+", want: .78, typ: speech.SpeedAtOrAbove},
		{initial: .74, assigned: "M78-", want: .74, typ: speech.SpeedAtOrBelow},
		{initial: .80, assigned: "M78-", want: .78, typ: speech.SpeedAtOrBelow},
	} {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL DETGY HAUPT",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  33000,
			InitialSpeed:     av.MachToIAS(test.initial, 33000),
			AssignedAltitude: 33000,
		})
		intent := f.AssignMach(test.assigned)
		if si, ok := intent.(speech.SpeedIntent); !ok || si.Speed != av.MakeMach(.78) || si.Type != test.typ {
			t.Fatalf("%s: expected a Mach .78 range intent, got %T: %v", test.assigned, intent, intent)
		}
		f.AfterTicks(120, func(f *FlightTest) {
			if m := f.nav.Mach(); math.Abs(m-test.want) > .005 {
				t.Errorf("M%.2f, %s: got M%.3f, want M%.2f", test.initial, test.assigned, m, test.want)
			}
		})
		f.Run()
	}
}

// machFlight returns an A320 level at the given altitude and Mach number.
func machFlight(t *testing.T, alt, mach float32) *FlightTest {
	return NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  alt,
		InitialSpeed:     av.MachToIAS(mach, alt),
		AssignedAltitude: alt,
	})
}

// TestMachEndsBelowMachTransition verifies that an aircraft descending
// below FL240 with an assigned Mach number returns to its usual speeds
// rather than flying the Mach number's much higher indicated airspeed.
func TestMachEndsBelowMachTransition(t *testing.T) {
	f := machFlight(t, 26000, .76)
	f.AssignMach("M76")
	f.AssignAltitude(8000)
	f.StepUntil("descended to 8,000", func() bool { return f.nav.FlightState.Altitude == 8000 })
	f.Step(120)
	if f.nav.Speed.Assigned != nil {
		t.Errorf("Mach assignment kept at 8,000: %v", f.nav.Speed.Assigned)
	}
	if ias := f.nav.FlightState.IAS; ias > 255 {
		t.Errorf("flying %.0f knots at 8,000", ias)
	}
}

// TestSpeedAfterAltitudeWithMachAssigned verifies that a speed to fly
// after reaching an altitude takes effect when the aircraft is holding an
// assigned Mach number.
func TestSpeedAfterAltitudeWithMachAssigned(t *testing.T) {
	f := machFlight(t, 33000, .78)
	mach, after := av.MakeMachRestriction(.78), av.MakeAtSpeedRestriction(250)
	alt := float32(35000)
	f.nav.Speed = Speed{Assigned: &mach, AfterAltitude: &SpeedAfterAltitude{Speed: after, Altitude: alt}}
	f.nav.setAssignedAltitude(alt)
	f.StepUntil("climbed to FL350", func() bool { return f.nav.FlightState.Altitude == alt })
	if f.nav.Speed.Assigned == nil || *f.nav.Speed.Assigned != after {
		t.Errorf("expected 250 knots assigned at FL350, got %v", f.nav.Speed.Assigned)
	}
}

// TestMachReadbacks verifies that Mach numbers are read back as Mach
// numbers by the commands that accept one besides M.
func TestMachReadbacks(t *testing.T) {
	render := func(f *FlightTest, intent speech.CommandIntent) string {
		t.Helper()
		if u, ok := intent.(speech.UnableIntent); ok {
			t.Fatalf("unexpected unable: %v", u)
		}
		return strings.ToLower(writtenForTest(t, speech.RenderIntents([]speech.CommandIntent{intent}, f.nav.Rand), f.nav.Rand))
	}
	m76 := av.MakeMachRestriction(.76)

	f := machFlight(t, 33000, .78)
	if rb := render(f, f.nav.AfterFixSpeed("HAUPT", &m76)); !strings.Contains(rb, "mach .76") {
		t.Errorf("after fix: %q", rb)
	}
	if rb := render(f, f.nav.AssignSpeedUntil(&m76, &speech.SpeedUntil{Fix: "HAUPT"}, f.temp())); !strings.Contains(rb, "mach .76 until haupt") {
		t.Errorf("until fix: %q", rb)
	}

	f = machFlight(t, 33000, .78)
	f.AssignMach("M78")
	written := strings.ToLower(writtenForTest(t, f.nav.ContactMessage("", "", false, false), f.nav.Rand))
	if !strings.Contains(written, "mach .78") || strings.Contains(written, "knots") {
		t.Errorf("contact message: %q", written)
	}
}

// TestRangeSpeedAfterAltitude verifies that an "or greater" or "or less"
// speed to fly after reaching an altitude waits for that altitude.
func TestRangeSpeedAfterAltitude(t *testing.T) {
	for _, test := range []struct {
		name          string
		flight        func(t *testing.T) *FlightTest
		altitude      float32
		speed         string
		typ           speech.SpeedType
		changedBefore func(f *FlightTest) bool // has the speed been flown early?
	}{
		{
			name:     "M76- after FL350",
			flight:   func(t *testing.T) *FlightTest { return machFlight(t, 33000, .78) },
			altitude: 35000,
			speed:    "M76-",
			typ:      speech.SpeedAtOrBelow,
			changedBefore: func(f *FlightTest) bool {
				return f.nav.Mach() < .77
			},
		},
		{
			name: "250+ after 8,000",
			flight: func(t *testing.T) *FlightTest {
				return NewArrivalFlight(t, ArrivalConfig{
					Waypoints:        "SAJUL DETGY HAUPT",
					DepartureAirport: "KMCO",
					ArrivalAirport:   "KJFK",
					AircraftType:     "A320",
					InitialAltitude:  12000,
					InitialSpeed:     230,
					AssignedAltitude: 12000,
				})
			},
			altitude: 8000,
			speed:    "250+",
			typ:      speech.SpeedAtOrAbove,
			changedBefore: func(f *FlightTest) bool {
				return f.nav.FlightState.IAS > 240
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := test.flight(t)
			f.AssignAltitude(test.altitude)
			sr, err := av.ParseSpeedRestriction(test.speed)
			if err != nil {
				t.Fatal(err)
			}

			intent := f.nav.AssignSpeed(sr, true, f.temp())
			if si, ok := intent.(speech.SpeedIntent); !ok || si.Type != test.typ ||
				si.AfterAltitude == nil || *si.AfterAltitude != test.altitude {
				t.Fatalf("expected %s after %.0f, got %T: %+v", test.speed, test.altitude, intent, intent)
			}
			if f.nav.Speed.Assigned != nil {
				t.Fatalf("speed assigned before reaching the altitude: %v", f.nav.Speed.Assigned)
			}

			f.StepUntil("reached the altitude", func() bool {
				if test.changedBefore(f) {
					t.Fatalf("flew %s at %.0f, before reaching %.0f", test.speed, f.nav.FlightState.Altitude, test.altitude)
				}
				return f.nav.FlightState.Altitude == test.altitude
			})
			if f.nav.Speed.Assigned == nil || *f.nav.Speed.Assigned != *sr {
				t.Errorf("expected %s assigned at %.0f, got %v", test.speed, test.altitude, f.nav.Speed.Assigned)
			}
		})
	}
}

// TestApproachClearanceRestrictionAheadDoesNotSpeedUp verifies that an
// approach's speed restriction ahead doesn't speed up an aircraft cleared for
// the approach, whose pilot makes their own speed adjustments, even once the
// clearance has cancelled the slower speed the controller assigned.
func TestApproachClearanceRestrictionAheadDoesNotSpeedUp(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SKORR/a7000 SAJUL/a7000 DETGY/a7000 HAUPT/a6000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})

	f.ExpectApproach("I22L")
	f.AssignSpeed(160)
	f.StepUntil("slowed to 160 knots", func() bool { return f.nav.FlightState.IAS <= 160 })
	f.ClearedApproach("I22L")
	if !f.nav.Approach.Cleared {
		t.Fatal("not cleared for the approach")
	}
	i := slices.IndexFunc(f.nav.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "DETGY" })
	if i == -1 || !f.nav.Waypoints[i].OnApproach() {
		t.Fatalf("expected the approach to take the route through DETGY, got %v", f.nav.Waypoints)
	}
	f.nav.Waypoints[i].SetSpeedRestriction(av.MakeAtOrBelowSpeedRestriction(210))

	f.BeforeFix("DETGY", func(f *FlightTest) {
		if ias := f.nav.FlightState.IAS; ias > 162 {
			t.Fatalf("sped up to %.0f knots for DETGY's restriction after the approach clearance", ias)
		}
	})
	f.Run()
}

// TestHeadingAfterApproachClearanceKeepsSpeed verifies that an aircraft
// whose approach clearance a heading cancels keeps the speed it was flying
// the approach at rather than speeding up to its en route speed.
func TestHeadingAfterApproachClearanceKeepsSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "DETGY/a7000 HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})

	f.ExpectApproach("I22L")
	f.AssignSpeed(180)
	f.StepUntil("slowed to 180 knots", func() bool { return f.nav.FlightState.IAS <= 180 })
	f.ClearedApproach("I22L")
	f.AssignHeading(180, av.TurnClosest)
	if f.nav.Approach.Cleared {
		t.Fatal("the heading should have cancelled the approach clearance")
	}

	for range 120 {
		f.Step(1)
		if ias := f.nav.FlightState.IAS; ias > 182 {
			t.Fatalf("sped up to %.0f knots after the heading cancelled the approach clearance", ias)
		}
	}
}

// TestOrGreaterSpeedKeepsMovingUntilStabilizing verifies that an aircraft
// cleared for an approach with an "or greater" speed until 5-mile final
// keeps its speed up, stays at or above the floor until 5-mile final, and
// is at its approach speed by the distance it must be stabilized at.
func TestOrGreaterSpeedKeepsMovingUntilStabilizing(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SKORR/a7000 SAJUL/a7000 DETGY/a7000 HAUPT/a6000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     250,
	})

	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")
	sr := av.MakeAtOrAboveSpeedRestriction(170)
	f.nav.AssignSpeedUntil(&sr, &speech.SpeedUntil{MileFinal: 5}, f.temp())
	approachSpeed := f.nav.approachSpeed(f.weather(f.nav.FlightState.Altitude), nil)

	for range 1800 {
		fd, ok := f.nav.approachDistanceRemaining()
		if !ok {
			t.Fatal("no distance left on the approach")
		}
		ias := f.nav.FlightState.IAS
		switch {
		case fd > 12 && ias < 245:
			t.Fatalf("slowed to %.0f knots %.1fnm out", ias, fd)
		case fd > 5 && ias < 169:
			t.Fatalf("slowed below 170 knots to %.0f %.1fnm out", ias, fd)
		case fd < stabilizedDistance:
			if ias > approachSpeed+2 {
				t.Fatalf("at %.0f knots %.1fnm out, faster than its %.0f knot approach speed", ias, fd, approachSpeed)
			}
			return
		}
		f.Step(1)
	}
	t.Fatal("never got to the distance it must be stabilized at")
}

// TestSpeedUntilFixEnds verifies that a speed assigned until a fix ends
// there.
func TestSpeedUntilFixEnds(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  9000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})
	sr := av.MakeAtSpeedRestriction(210)
	f.nav.AssignSpeedUntil(&sr, &speech.SpeedUntil{Fix: "DETGY"}, f.temp())

	f.BeforeFix("DETGY", func(f *FlightTest) {
		if f.nav.Speed.Assigned == nil {
			t.Error("speed ended before DETGY")
		}
	})
	f.AtFix("HAUPT", func(f *FlightTest) {
		if f.nav.Speed.Assigned != nil {
			t.Errorf("speed still assigned after DETGY: %v", f.nav.Speed.Assigned)
		}
		f.AssertSpeedAbove(225)
	})
	f.Run()
}

// TestSpeedUntilFAFEnds verifies that a speed assigned until the final
// approach fix ends there, before the 5 mile final where assigned speeds
// otherwise end.
func TestSpeedUntilFAFEnds(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "LEFER/a4000/star ROSLY/a3000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
	})
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")
	sr := av.MakeAtSpeedRestriction(170)
	f.nav.AssignSpeedUntil(&sr, &speech.SpeedUntil{FAF: true}, f.temp())

	f.StepUntil("passed the FAF", func() bool {
		if !f.nav.Approach.PassedFAF && f.nav.Speed.Assigned == nil {
			t.Fatal("speed ended before the FAF")
		}
		return f.nav.Approach.PassedFAF
	})
	if f.nav.Speed.Assigned != nil {
		t.Errorf("speed still assigned after the FAF: %v", f.nav.Speed.Assigned)
	}
	if fd, err := f.nav.DistanceToEndOfApproach(); err != nil || fd < 5 {
		t.Fatalf("the FAF should be outside 5 mile final to test this: %.1f nm, %v", fd, err)
	}

	f.nav.Approach.PassedFAF = true
	if intent := f.nav.AssignSpeedUntil(&sr, &speech.SpeedUntil{FAF: true}, f.temp()); !unable(intent) {
		t.Errorf("speed until the FAF after passing it: got %v, want unable", intent)
	}
}

// TestResumePublishedSpeed verifies that "resume published speed" ends an
// assigned speed and brings back the published speed that the aircraft
// carried from the last fix, which a controller's speed does not erase.
func TestResumePublishedSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/s230/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  9000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})
	f.AtFix("DETGY", func(f *FlightTest) {
		f.AssignSpeed(200)
		if r := f.nav.Speed.Restriction; r == nil || r.Speed().Value != 230 {
			t.Fatalf("published 230 knots from SAJUL not kept under the assigned speed: %v", r)
		}
		f.nav.ResumePublishedSpeed()
		if f.nav.Speed.Assigned != nil {
			t.Errorf("assigned speed not ended: %v", f.nav.Speed.Assigned)
		}
		targetAltitude, _, _ := f.nav.TargetAltitude()
		if spd, _ := f.nav.TargetSpeed(targetAltitude, f.rules, f.weather(f.nav.FlightState.Altitude), nil, false); spd != 230 {
			t.Errorf("target speed %.0f after resuming the published speed, want 230", spd)
		}
	})
	f.Run()
}

// TestAssignSpeedChange verifies "reduce speed twenty knots" and "increase
// speed ten knots": the change is from the assigned speed, or else from
// the present speed rounded to 10 knots.
func TestAssignSpeedChange(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  9000,
		InitialSpeed:     247,
		OnSTAR:           true,
	})
	assigned := func() float32 {
		spd, exact := f.nav.Speed.Assigned.ExactValue()
		if !exact {
			t.Fatalf("assigned speed %v is not exact", f.nav.Speed.Assigned)
		}
		return spd
	}

	f.nav.AssignSpeedChange(-20, false, f.temp())
	if spd := assigned(); spd != 230 {
		t.Errorf("reduce 20 knots from 247: assigned %.0f, want 230", spd)
	}
	f.nav.AssignSpeedChange(10, false, f.temp())
	if spd := assigned(); spd != 240 {
		t.Errorf("increase 10 knots from an assigned 230: assigned %.0f, want 240", spd)
	}
	if intent := f.nav.AssignSpeedChange(-150, false, f.temp()); !unable(intent) {
		t.Errorf("reduce 150 knots from 240: got %v, want unable", intent)
	}
}

// unable reports whether intent is the pilot's refusal.
func unable(intent speech.CommandIntent) bool {
	_, ok := intent.(speech.UnableIntent)
	return ok
}

// TestSpeedUntilFixDeferredForAltitude verifies that a speed given until a
// fix still ends there when an altitude assignment defers the speed change
// until the altitude is reached.
func TestSpeedUntilFixDeferredForAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})
	sr := av.MakeAtSpeedRestriction(210)
	assertNotUnable(t, f.nav.AssignSpeedUntil(&sr, &speech.SpeedUntil{Fix: "DETGY"}, f.temp()))
	f.nav.AssignAltitude(6000, false, f.simTime, 0)
	if f.nav.Speed.AfterAltitude == nil {
		t.Fatalf("the speed change did not wait on the altitude: %+v", f.nav.Speed)
	}
	f.StepUntil("passed DETGY", func() bool { return f.nav.PassedWaypoint.Fix == "DETGY" })
	if f.nav.hasIssuedSpeed() {
		t.Errorf("speed %+v is still assigned after DETGY", f.nav.Speed)
	}
}

// TestSaySpeedReportsFlownTarget verifies that "say speed" reports the
// speed the aircraft flies toward, which is within its capabilities and is
// its climb speed in a climb, not the speed of a restriction that it cannot
// fly.
func TestSaySpeedReportsFlownTarget(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "C172",
		InitialAltitude:  3000,
		InitialSpeed:     100,
	})
	sr := av.MakeAtSpeedRestriction(250)
	f.nav.Speed.Restriction = &sr

	report := func() speech.ReportSpeedIntent {
		t.Helper()
		intent, ok := f.nav.SayIndicatedSpeed(&wx.Model{}, f.rules, nil, f.simTime, nil).(speech.ReportSpeedIntent)
		if !ok {
			t.Fatalf("SayIndicatedSpeed returned %T", intent)
		}
		return intent
	}

	maxIAS := f.nav.maxIAS(f.temp())
	if r := report(); r.Assigned == nil || *r.Assigned > maxIAS {
		t.Fatalf("at %.0f knots: reported target %v, want the maximum speed %.0f", r.Current, r.Assigned, maxIAS)
	}

	f.Step(120)
	if r := report(); r.Assigned != nil {
		t.Errorf("at the maximum speed %.0f knots: reported target %.0f, want none", r.Current, *r.Assigned)
	}

	// A propeller aircraft holds its climb speed until it levels off.
	f.AssignAltitude(6000)
	f.Step(60)
	if r := report(); r.Assigned != nil {
		t.Errorf("climbing at %.0f knots: reported target %.0f, want none", r.Current, *r.Assigned)
	}
}
