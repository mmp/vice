// nav/alt_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

func TestAssignAltitudeDelaysVerticalGuidance(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
	})

	f.AssignAltitude(3000)
	if f.nav.Altitude.Assigned == nil || *f.nav.Altitude.Assigned != 3000 {
		t.Fatalf("expected Assigned=3000, got %v", f.nav.Altitude.Assigned)
	}
	if f.nav.Altitude.ActiveAssigned != nil {
		t.Fatalf("expected no active assigned altitude before delay, got %.0f", *f.nav.Altitude.ActiveAssigned)
	}
	if f.nav.Altitude.ActivateAt.IsZero() {
		t.Fatal("expected delayed altitude activation")
	}

	wxs := f.weather(f.nav.FlightState.Altitude)
	f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)
	f.AssertLevelFlight()

	f.simTime = f.nav.Altitude.ActivateAt
	wxs = f.weather(f.nav.FlightState.Altitude)
	f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)

	if f.nav.Altitude.ActiveAssigned == nil || *f.nav.Altitude.ActiveAssigned != 3000 {
		t.Fatalf("expected ActiveAssigned=3000 after delay, got %v", f.nav.Altitude.ActiveAssigned)
	}
	if !f.nav.Altitude.ActivateAt.IsZero() {
		t.Fatalf("expected activation time to be cleared, got %v", f.nav.Altitude.ActivateAt)
	}
	f.AssertDescending()
}

func TestAssignAltitudeKeepsPreviousActiveAltitudeDuringDelay(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
	})
	f.nav.setAssignedAltitude(5000)

	f.AssignAltitude(3000)
	target, _, _ := f.nav.TargetAltitude()
	if target != 5000 {
		t.Fatalf("expected previous active assigned altitude 5000 during delay, got %.0f", target)
	}

	f.simTime = f.nav.Altitude.ActivateAt
	f.nav.UpdateWithWeather(f.callsign, f.weather(f.nav.FlightState.Altitude), nil, f.rules, f.simTime, false)
	target, _, _ = f.nav.TargetAltitude()
	if target != 3000 {
		t.Fatalf("expected new assigned altitude 3000 after delay, got %.0f", target)
	}
}

func TestAssignAltitudeKeepsSTARDescentDuringDelay(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
	})

	for range 300 {
		wxs := f.weather(f.nav.FlightState.Altitude)
		f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)
		f.simTime = f.simTime.Add(time.Second)
		if f.nav.FlightState.AltitudeRate < -50 {
			break
		}
	}
	if f.nav.FlightState.AltitudeRate >= -50 {
		t.Fatal("expected STAR descent to have started before assigning altitude")
	}

	f.AssignAltitude(3000)
	target, _, _ := f.nav.TargetAltitude()
	if target == 3000 {
		t.Fatal("expected STAR target, not pending controller altitude, during delay")
	}
	if target == f.nav.FlightState.Altitude {
		t.Fatalf("expected STAR descent to continue during delay, target %.0f current %.0f",
			target, f.nav.FlightState.Altitude)
	}
}

func TestSayAltitudeReportsPendingAssignedAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
	})

	f.AssignAltitude(3000)
	intent, ok := f.nav.SayAltitude().(speech.ReportAltitudeIntent)
	if !ok {
		t.Fatalf("expected ReportAltitudeIntent, got %T", intent)
	}
	if intent.Assigned == nil || *intent.Assigned != 3000 {
		t.Fatalf("expected say altitude to report Assigned=3000, got %v", intent.Assigned)
	}
	if intent.Direction != speech.AltitudeDescend {
		t.Fatalf("expected descent direction, got %v", intent.Direction)
	}
}

func TestExpediteDuringAssignedAltitudeDelay(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
	})

	f.AssignAltitude(3000)
	intent := f.nav.ExpediteDescent()
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("expected expedite to apply to pending assigned altitude, got unable: %v", intent)
	}
	if f.nav.Altitude.Rate != RateExpedite {
		t.Fatalf("expected expedite rate to be saved during delay, got %v", f.nav.Altitude.Rate)
	}

	f.simTime = f.nav.Altitude.ActivateAt.Add(time.Second)
	f.nav.UpdateWithWeather(f.callsign, f.weather(f.nav.FlightState.Altitude), nil, f.rules, f.simTime, false)
	if f.nav.Altitude.Rate != RateExpedite {
		t.Fatalf("expected expedite rate after delayed activation, got %v", f.nav.Altitude.Rate)
	}
	f.AssertDescending()
}

// An expedite given while an altitude waits on a speed change is read back
// as an expedite, so that it merges with the altitude's readback.
func TestExpediteAltitudeAfterSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
	})
	f.AssignSpeed(180)
	f.nav.AssignAltitude(3000, true, f.simTime, 0)

	intent, ok := f.nav.ExpediteDescent().(speech.AltitudeIntent)
	if !ok || !intent.Expedite || intent.Altitude != 3000 || intent.AfterSpeed == nil {
		t.Fatalf("expected an expedited descent to 3,000 after the speed change, got %+v", intent)
	}
	if a := f.nav.Altitude.AfterSpeed; a == nil || a.Rate != RateExpedite {
		t.Fatalf("expected the altitude after speed to be expedited, got %+v", a)
	}
}

// While the pilot reacts to a higher altitude, an aircraft climbing to its
// cleared altitude keeps climbing to it rather than leveling off.
func TestAssignAltitudeContinuesClimbToClearedAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  2000,
		InitialSpeed:     250,
		ClearedAltitude:  5000,
	})
	f.nav.FinalAltitude = 23000
	f.StepUntil("climbing", func() bool { return f.nav.FlightState.AltitudeRate > 500 })

	f.AssignAltitude(7000)
	if f.nav.Altitude.ActivateAt.IsZero() {
		t.Fatal("expected a reaction delay")
	}
	for f.nav.FlightState.Altitude < 6900 {
		alt := f.nav.FlightState.Altitude
		f.Step(1)
		if f.nav.FlightState.Altitude <= alt {
			t.Fatalf("climb paused at %.0f", alt)
		}
	}
}

// Until the pilot acts on an altitude assignment, the aircraft keeps flying
// its earlier clearance: one level at its climb via's "except maintain"
// altitude doesn't start up toward the SID's restrictions above it.
func TestPendingAltitudeKeepsClearedAltitude(t *testing.T) {
	f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500, ClearedAltitude: 5000})
	// Past BOTLL's at-or-below 5,000, only GRAYN's at-or-above 11,000 is ahead.
	f.StepUntil("level at 5000 past BOTLL", func() bool {
		return f.nav.Waypoints[0].Fix == "MMUGS" && f.nav.FlightState.Altitude == 5000 &&
			f.nav.FlightState.AltitudeRate == 0
	})

	f.AssignAltitude(3000)
	if f.nav.Altitude.ActivateAt.IsZero() {
		t.Fatal("expected a reaction delay for a level aircraft")
	}
	for f.simTime.Before(f.nav.Altitude.ActivateAt) {
		f.Step(1)
		f.AssertAltitudeNear(5000, 1)
	}

	f.Step(1)
	if f.nav.Altitude.Cleared != nil {
		t.Errorf("expected the assignment to replace the cleared altitude, got %+v", *f.nav.Altitude.Cleared)
	}
	f.Step(10)
	f.AssertDescending()
}

// TestSTARDescentMeetsRestrictions verifies that an aircraft descending
// via a STAR meets altitude restrictions at each fix.
func TestSTARDescentMeetsRestrictions(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star LEFER/a4000/star ROSLY/a3000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
	})

	f.AtFix("DETGY", func(f *FlightTest) {
		f.AssertAltitudeNear(7000, 100)
	})
	// HAUPT and LEFER have large course changes, so they are sequenced well
	// before the fix (~2.4nm at HAUPT) when the fly-by turn begins, while
	// the descent profile reaches the restriction at the fix itself; the
	// tolerances allow for the descent still to come at sequencing. Also,
	// HAUPT is only 5.6nm from DETGY, and the descent algorithm's ramp-up
	// period (~13s) consumes nearly 1nm of that distance, limiting
	// achievable precision at closely-spaced fixes.
	f.AtFix("HAUPT", func(f *FlightTest) {
		f.AssertAltitudeNear(6000, 350)
	})
	f.AtFix("LEFER", func(f *FlightTest) {
		f.AssertAltitudeNear(4000, 250)
	})
	f.AtFix("ROSLY", func(f *FlightTest) {
		f.AssertAltitudeNear(3000, 100)
	})

	f.Run()
}

// TestDescentPreservedOnApproachTransition verifies that a controller-
// assigned descent continues through the transition to approach mode
// (regression test for ecfa0ce7).
//
// Scenario: aircraft is descending via STAR, controller assigns "descend
// to 3000" and clears the approach. The aircraft must not level off when
// the approach waypoints are spliced in — it should continue descending.
func TestDescentPreservedOnApproachTransition(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000/star LEFER/a4000/star ROSLY/a3000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})

	f.AtFix("HAUPT", func(f *FlightTest) {
		f.ExpectApproach("I22L")
		f.AssignAltitude(3000)
		f.ClearedApproach("I22L")
	})

	// Bug ecfa0ce7: after passing approach fixes, clearAltitudeForApproach
	// must preserve the assigned 3000 as a Cleared altitude so descent
	// continues through the approach transition.
	f.AtFix("LEFER", func(f *FlightTest) {
		if c := f.nav.Altitude.Cleared; c == nil || *c != (ClearedAltitude{Altitude: 3000}) {
			t.Errorf("tick %d: expected Cleared=3000 preserved after approach transition, got %v",
				f.tick, f.nav.Altitude.Cleared)
		}
		f.AssertAltitudeBelow(3800)
		f.AssertDescending()
	})

	f.Run()
}

// TestApproachAtOrAboveDescentTarget verifies that "at or above"
// restrictions on approach waypoints are treated as descent targets,
// not as already-satisfied constraints (regression test for eb46d623).
//
// Scenario: aircraft is cleared for I22L approach at 5000 ft with NO
// assigned altitude. The approach fix ROSLY has "at or above 3000".
// Without the fix, the aircraft stays at 5000 because the restriction
// is "satisfied". With the fix, "at or above" is converted to "at 3000"
// on a cleared approach, driving descent.
func TestApproachAtOrAboveDescentTarget(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "LEFER/a4000/star ROSLY/a3000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
	})

	f.ExpectApproach("I22L")
	// No AssignAltitude — descent must be driven purely by the
	// approach "at or above" restriction being treated as a target.
	f.ClearedApproach("I22L")

	// ROSLY is on the I22L approach with "at or above 3000". With the
	// fix, it's treated as "at 3000", driving descent from 5000.
	// Without the fix, 5000 satisfies "at or above 3000" so no descent.
	calls := 0
	f.BeforeFix("ROSLY", func(f *FlightTest) {
		calls++
		if calls > 30 {
			f.AssertDescending()
		}
	})

	f.Run()
}

// TestApproachDescendsIntoFAFOnGlidepath covers an aircraft cleared for an
// ILS on the localizer above the final approach fix's altitude: it holds
// its altitude until it meets a 3 degree path to the FAF, as on a
// glideslope, and follows it down, rather than holding on until it has to
// dive.
func TestApproachDescendsIntoFAFOnGlidepath(t *testing.T) {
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

	// ZALPO, the FAF, is at or above 1,800.
	pathStart := (3000 - 1800) / ftPerNMOnGlideslope
	f.StepUntil("reached the FAF", func() bool {
		d, ok := f.nav.routeDistanceToFix("ZALPO")
		if !ok {
			return true
		}
		fs := &f.nav.FlightState
		if d > pathStart+0.5 && fs.Altitude < 3000 {
			t.Fatalf("started down %.1f nm before the FAF, ahead of the 3 degree path", d)
		}
		if d < pathStart-0.5 && fs.Altitude == 3000 {
			t.Fatalf("still level %.1f nm before the FAF, behind the 3 degree path", d)
		}
		if gradient := -fs.AltitudeRate / (fs.GS / 60); gradient > 1.2*ftPerNMOnGlideslope {
			t.Fatalf("descending at %.0f ft/nm %.1f nm before the FAF", gradient, d)
		}
		return false
	})
	f.AssertAltitudeNear(1800, 50)
}

// TestArrivalMakesRestrictionAfterIntermediateFixes covers a descent to an
// "at" restriction across several fixes with floors, through 10,000 feet,
// as on the KSAN arrivals to LUCKI. Planned at the full descent rate, the
// aircraft eased into each fix's planned altitude, had to start down again
// at the full rate, and crossed LUCKI high.
func TestArrivalMakesRestrictionAfterIntermediateFixes(t *testing.T) {
	for _, typ := range []string{"A21N", "E75L"} {
		t.Run(typ, func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints: "TRIXI/a12000-14000/star HSKER/a8700+/star BARET/a8000+/star " +
					"HNAHH/a6100+/star LUCKI/a6000/star LYNDI/a5000+/star",
				DepartureAirport: "KDFW",
				ArrivalAirport:   "KSAN",
				AircraftType:     typ,
				InitialAltitude:  14000,
				InitialSpeed:     270,
			})
			f.AtFix("LUCKI", func(f *FlightTest) {
				f.AssertAltitudeNear(6000, 100)
			})
			f.Run()
		})
	}
}

// TestApproachHonorsCrossingRestrictionBeforeSteepLeg verifies that an
// aircraft cleared for an approach honors the restrictions at the start of
// the approach rather than diving for a downstream one.
//
// Scenario: a C310 (1200 fpm descent) is cleared straight-in for the KHWD
// RNAV 28L with "cross JOBUS at 5,700". The BOGRE-HUZBY leg on final is
// only 1.1 nm for 360 ft; when the reverse walk charged a descent-rate
// ramp-up on every leg it judged that leg unflyable, gave up, and made
// BOGRE/1360 the target, so the aircraft started down through 5,700 some
// 20 nm before JOBUS.
func TestApproachHonorsCrossingRestrictionBeforeSteepLeg(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SUNOL JOBUS",
		DepartureAirport: "KLVK",
		ArrivalAirport:   "KHWD",
		AircraftType:     "C310",
		InitialAltitude:  6500,
		InitialSpeed:     170,
	})

	f.ExpectApproach("R28L")
	ar := av.MakeAtAltitudeRestriction(5700)
	f.nav.CrossFixAt("JOBUS", &ar, nil, f.temp())
	f.ClearedStraightInApproach("R28L")

	f.BeforeFix("JOBUS", func(f *FlightTest) {
		f.AssertAltitudeAbove(5650)
	})
	f.AtFix("JOBUS", func(f *FlightTest) {
		f.AssertAltitudeNear(5700, 100)
	})

	f.Run()
}

// TestUnflyableLegKeepsEarlierRestrictions verifies that a leg the aircraft
// can't fly doesn't excuse the restrictions before it: the reverse walk must
// keep looking upstream for the restriction that binds first.
//
// SAJUL and DETGY are 21.75 nm apart, DETGY and HAUPT only 5.57 nm; an A320
// at 250 kts can't lose 5,000 ft in that second leg. The aircraft must still
// descend to 11,000 for SAJUL rather than targeting the unreachable DETGY.
func TestUnflyableLegKeepsEarlierRestrictions(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "CAMRN/star SAJUL/a11000/star DETGY/a9000/star HAUPT/a4000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  13000,
		InitialSpeed:     250,
	})

	target, ok := f.nav.findAltitudeTarget()
	if !ok {
		t.Fatal("no altitude target")
	}
	if target.fix != "SAJUL" || target.altitude != 11000 {
		t.Errorf("expected SAJUL/11000 altitude target, got %s/%.0f", target.fix, target.altitude)
	}

	f.AtFix("SAJUL", func(f *FlightTest) {
		f.AssertAltitudeNear(11000, 150)
	})

	f.Run()
}

// TestAssignedAltitudeOverridesSTAR verifies that a controller-assigned
// altitude takes priority over STAR restrictions.
func TestAssignedAltitudeOverridesSTAR(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
	})

	// Assign 5000 immediately — should override the 10000/7000 restrictions.
	f.AssignAltitude(5000)

	// At DETGY (charted restriction 7000), the aircraft should be at
	// 5000 — the assigned altitude — not leveled at 7000.
	f.AtFix("DETGY", func(f *FlightTest) {
		f.AssertAltitudeNear(5000, 100)
	})

	f.Run()
}

func TestAltitudeTargetStopsAtQueuedHold(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT/a6000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	hold := altitudeTargetTestHold("DETGY")
	if intent := f.nav.HoldAtFix(f.callsign, "DETGY", &hold); intent != nil {
		if _, ok := intent.(speech.UnableIntent); ok {
			t.Fatalf("unexpected unable intent: %v", intent)
		}
	}
	if f.nav.Heading.Hold != nil {
		t.Fatal("expected hold to be queued, not active")
	}

	if target, ok := f.nav.findAltitudeTarget(); ok {
		t.Fatalf("expected no altitude target past queued hold, got %.0f at %s", target.altitude, target.fix)
	}
}

func TestAltitudeTargetStopsAtActiveHold(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "DETGY HAUPT/a6000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	hold := altitudeTargetTestHold("DETGY")
	if intent := f.nav.HoldAtFix(f.callsign, "DETGY", &hold); intent != nil {
		if _, ok := intent.(speech.UnableIntent); ok {
			t.Fatalf("unexpected unable intent: %v", intent)
		}
	}
	if f.nav.Heading.Hold == nil {
		t.Fatal("expected active hold")
	}

	if target, ok := f.nav.findAltitudeTarget(); ok {
		t.Fatalf("expected no altitude target past active hold, got %.0f at %s", target.altitude, target.fix)
	}
}

func TestAltitudeTargetIncludesHoldingFixRestriction(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "DETGY/a8000 HAUPT/a6000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	hold := altitudeTargetTestHold("DETGY")
	if intent := f.nav.HoldAtFix(f.callsign, "DETGY", &hold); intent != nil {
		if _, ok := intent.(speech.UnableIntent); ok {
			t.Fatalf("unexpected unable intent: %v", intent)
		}
	}

	target, ok := f.nav.findAltitudeTarget()
	if !ok {
		t.Fatal("expected altitude target at holding fix")
	}
	if target.fix != "DETGY" || target.altitude != 8000 {
		t.Fatalf("expected target 8000 at DETGY, got %.0f at %s", target.altitude, target.fix)
	}
}

func altitudeTargetTestHold(fix string) av.Hold {
	return av.Hold{
		Fix:           fix,
		InboundCourse: 180,
		TurnDirection: av.TurnRight,
		LegMinutes:    1,
	}
}

// TestAltitudeTargetCoincidentWaypointsAtRest verifies that two restricted
// waypoints at the same spot don't give a NaN target when the aircraft has
// no groundspeed, as at the start of a VFR departure's takeoff roll where
// an MVA waypoint may sit on the runway threshold.
func TestAltitudeTargetCoincidentWaypointsAtRest(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "DETGY/a5500+ DETGY/a6000+ HAUPT/a2000-2500",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "C172",
		InitialAltitude:  5000,
		InitialSpeed:     0,
	})

	target, ok := f.nav.findAltitudeTarget()
	if !ok {
		t.Fatal("expected an altitude target")
	}
	if target.altitude != target.altitude { // NaN check
		t.Fatalf("NaN altitude target at %s", target.fix)
	}
}

// TestAltitudeTargetLevelAtMetRestriction verifies that an aircraft already
// at an "at" restriction ahead stays level until that fix, both when nothing
// ahead remains unmet and when later restrictions pin it there, rather than
// leaving for a cleared altitude above it or an except-maintain floor below.
func TestAltitudeTargetLevelAtMetRestriction(t *testing.T) {
	for _, route := range []string{"DETGY/a5000 HAUPT/a5000", "DETGY/a5000 HAUPT/a3000"} {
		for _, cleared := range []float32{11000, 3000} {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        route,
				DepartureAirport: "KMCO",
				ArrivalAirport:   "KJFK",
				AircraftType:     "A320",
				InitialAltitude:  5000,
				InitialSpeed:     250,
				ClearedAltitude:  cleared,
				ClearedFloor:     cleared < 5000,
			})

			target, ok := f.nav.findAltitudeTarget()
			if !ok || !target.level || target.fix != "DETGY" || target.altitude != 5000 {
				t.Errorf("%s cleared %.0f: got target %+v (ok %v), want level at 5000 until DETGY",
					route, cleared, target, ok)
			}
			if alt, _, _ := f.nav.TargetAltitude(); alt != 5000 {
				t.Errorf("%s cleared %.0f: TargetAltitude = %.0f, want 5000", route, cleared, alt)
			}
		}
	}
}

// TestDirectAfterMetRestrictionDoesNotClimb verifies that an arrival that
// crossed an "at" fix and descended below it for the next one holds its
// altitude when sent direct to a fix with no restriction ahead, rather than
// climbing back to the restriction it already met.
func TestDirectAfterMetRestrictionDoesNotClimb(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	f.StepUntil("descended below 9000 past SAJUL", func() bool { return f.nav.FlightState.Altitude < 9000 })
	f.DirectFix("HAUPT")

	prev := f.nav.FlightState.Altitude
	for range 180 {
		f.Step(1)
		if alt := f.nav.FlightState.Altitude; alt > prev {
			t.Fatalf("tick %d: climbed from %.0f to %.0f after going direct HAUPT", f.tick, prev, alt)
		}
		prev = f.nav.FlightState.Altitude
	}
}

// TestNotTimeYetDoesNotClimbToRestrictionBehind verifies that the restriction
// carried from the fix behind the aircraft doesn't pull it back up when its
// descent to the next fix tapers off just short of it, as happened to
// arrivals crossing GREKO/a1900 after N040.55.25/a2000 into LGA.
func TestNotTimeYetDoesNotClimbToRestrictionBehind(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a1900",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  1910,
		InitialSpeed:     180,
	})
	behind := av.MakeAtAltitudeRestriction(2000)
	f.nav.Altitude.Restriction = &behind
	f.nav.FlightState.Position = math.Offset2LL(f.nav.Waypoints[0].Location, 0, 5)

	if alt, _, _ := f.nav.TargetAltitude(); alt > 1910 {
		t.Errorf("TargetAltitude = %.0f, want no climb above 1910", alt)
	}
}

// TestVFRStraightInStaysAboveField flies a VFR straight-in like the ones
// sim generates and verifies the aircraft never goes below the field, where
// it used to sink 15-70' after touching down on its way back toward cruise,
// and never climbs once it has started down.
func TestVFRStraightInStaysAboveField(t *testing.T) {
	const cruise = 4500
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY",
		DepartureAirport: "KJFK",
		ArrivalAirport:   "KJFK",
		AircraftType:     "C172",
		InitialAltitude:  cruise,
		InitialSpeed:     90,
		ClearedAltitude:  cruise,
	})

	rwy, ok := av.LookupRunway(db.Lookups{}, "KJFK", "22L")
	if !ok {
		t.Fatal("unknown runway KJFK/22L")
	}
	elev := float32(db.DB.Airports["KJFK"].Elevation)
	magVar := f.nav.FlightState.MagneticVariation
	rwyTrue := math.MagneticToTrue(rwy.Heading, magVar)
	along := func(dist float32) math.Point2LL {
		return math.Offset2LL(rwy.Threshold, rwyTrue, dist)
	}
	waypoint := func(fix string, dist, agl, speed float32) av.Waypoint {
		wp := av.Waypoint{Fix: fix, Location: along(dist), VFRPhase: av.VFRPhaseStraightIn}
		wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(elev + agl))
		wp.SetSpeedRestriction(av.MakeAtSpeedRestriction(speed))
		return wp
	}
	f.nav.Waypoints = []av.Waypoint{
		waypoint("_pat_lineup", -2, 300, 70),
		waypoint("_pat_threshold", 0, 0, 60),
		waypoint("_pat_end", 1, 0, 60),
	}

	// Coming off the VFR route's last leg at circuit height, with that
	// leg's window carried forward.
	f.nav.FlightState.Position = along(-6)
	f.nav.FlightState.Heading = math.TrueToMagnetic(rwyTrue, magVar)
	f.nav.FlightState.Altitude = elev + 1500
	window := av.MakeRangeAltitudeRestriction(elev+1500, elev+2000)
	f.nav.Altitude.Restriction = &window

	if _, _, geometric := f.nav.TargetAltitude(); !geometric {
		t.Error("expected a steady glidepath descent from the start, not level until a late dive")
	}

	descending := false
	prev := f.nav.FlightState.Altitude
	f.StepUntil("passed the end of the runway", func() bool {
		alt := f.nav.FlightState.Altitude
		if alt < elev {
			t.Fatalf("altitude %.0f below field elevation %.0f", alt, elev)
		}
		if descending && alt > prev {
			t.Fatalf("climbed from %.0f to %.0f after starting down", prev, alt)
		}
		descending = descending || alt < prev
		prev = alt
		// Passing its last waypoint leaves the aircraft on a heading; sim
		// deletes it there.
		return f.nav.Heading.Assigned != nil
	})
}

// TestCrossFixAtAltitude verifies that "cross fix at altitude"
// assignments are respected when the restriction differs from charted.
func TestCrossFixAtAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	// "Cross DETGY at 8000" — controller raises the charted 7000
	// restriction to 8000. The aircraft must level at 8000, not
	// descend through to the charted 7000.
	ar := av.MakeAtAltitudeRestriction(8000)
	f.nav.CrossFixAt("DETGY", &ar, nil, f.temp())

	f.AtFix("DETGY", func(f *FlightTest) {
		f.AssertAltitudeNear(8000, 100)
	})

	f.Run()
}

// TestCrossFixBelowArrivalRestriction flies a RIC arrival told to cross
// JAMIE at 7,000, below the 12,000 charted there; it used to climb back to
// 12,000 once past JAMIE. An arrival only climbs when told to, so after
// JAMIE it ignores charted restrictions above it but still descends for
// ones below it.
func TestCrossFixBelowArrivalRestriction(t *testing.T) {
	for _, tc := range []struct {
		name        string
		restriction string // at the fix after JAMIE
		alt         float32
	}{
		{name: "NoneAfter", alt: 7000},
		{name: "ChartedAboveAfter", restriction: "/a10000", alt: 7000},
		{name: "ChartedBelowAfter", restriction: "/a5000", alt: 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "CAANO PAJET ZJAAY ARICE JAMIE/a12000 N037.35.18.411,W076.13.00.468" + tc.restriction,
				DepartureAirport: "KBOS",
				ArrivalAirport:   "KRIC",
				AircraftType:     "A320",
				InitialAltitude:  16000,
				InitialSpeed:     280,
				OnSTAR:           true,
			})
			ar := av.MakeAtAltitudeRestriction(7000)
			f.nav.CrossFixAt("JAMIE", &ar, nil, f.temp())

			f.AtFix("JAMIE", func(f *FlightTest) { f.AssertAltitudeNear(7000, 100) })
			f.BetweenFixes("JAMIE", "KRIC", func(f *FlightTest) { f.AssertAltitudeBelow(7100) })
			f.AtFix("KRIC", func(f *FlightTest) { f.AssertAltitudeNear(tc.alt, 50) })
			f.Run()
		})
	}
}

// TestDescendViaBelowArrivalRestrictions verifies that an arrival given
// "descend via" while below the STAR's next restriction holds its altitude
// rather than climbing to it, then descends for the one after that. (HAUPT
// is too close to DETGY to reach its altitude by HAUPT.)
func TestDescendViaBelowArrivalRestrictions(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/a7000/star HAUPT/a5000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  6000,
		InitialSpeed:     250,
		AssignedAltitude: 6000,
	})
	f.DescendViaSTAR()

	f.BeforeFix("DETGY", func(f *FlightTest) { f.AssertAltitudeNear(6000, 10) })
	f.AtFix("KJFK", func(f *FlightTest) { f.AssertAltitudeNear(5000, 50) })
	f.Run()
}

// TestCrossDistanceFromFixAtAltitude verifies that "cross N miles dir of fix
// at altitude" causes the aircraft to descend to the correct altitude at
// the synthetic waypoint position.
func TestCrossDistanceFromFixAtAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	// Find the correct approach direction.
	fixLoc := f.nav.Waypoints[1].Location
	priorLoc := f.nav.Waypoints[0].Location
	approachHeading := math.Heading2LL(fixLoc, priorLoc)
	approachDir := math.ShortCompass(approachHeading)
	dir, err := math.ParseCardinalOrdinalDirection(approachDir)
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	// "Cross 5 miles [dir] of DETGY at 8000"
	ar := av.MakeAtAltitudeRestriction(8000)
	intent := f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar, nil, f.temp())
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable: %v", intent)
	}

	// The synthetic waypoint name starts with underscore.
	syntheticFix := f.nav.Waypoints[1].Fix
	f.AtFix(syntheticFix, func(f *FlightTest) {
		f.AssertAltitudeNear(8000, 150)
	})

	f.Run()
}

func TestCrossDistanceFromApproachFixAtAltitudeBeforeClearance(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "B763",
		InitialAltitude:  12000,
		InitialSpeed:     250,
	})

	f.ExpectApproach("I22L")
	f.DirectFix("ROSLY")

	assignedWps := f.nav.AssignedWaypoints()
	roslyIdx := slices.IndexFunc(assignedWps, func(wp av.Waypoint) bool { return wp.Fix == "ROSLY" })
	if roslyIdx == -1 {
		t.Fatalf("expected ROSLY in route, got %v", av.WaypointArray(assignedWps).Encode())
	}
	fixLoc := assignedWps[roslyIdx].Location
	priorLoc := f.nav.FlightState.Position
	if roslyIdx > 0 {
		priorLoc = assignedWps[roslyIdx-1].Location
	}
	approachHeading := math.Heading2LL(fixLoc, priorLoc)
	dir, err := math.ParseCardinalOrdinalDirection(math.ShortCompass(approachHeading))
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	ar := av.MakeAtAltitudeRestriction(3000)
	intent := f.nav.CrossDistanceFromFixAt("ROSLY", 5, dir, &ar, nil, f.temp())
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable: %v", intent)
	}

	f.AfterTicks(30, func(f *FlightTest) {
		if f.nav.FlightState.Altitude >= 12000 {
			f.t.Fatalf("expected aircraft to start descending for controller crossing restriction; altitude %.0f", f.nav.FlightState.Altitude)
		}
	})

	f.Run()
}

// TestDescendViaSTAR verifies that DescendViaSTAR clears assigned
// altitude and lets the aircraft follow charted restrictions.
func TestDescendViaSTAR(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		AssignedAltitude: 11000, // held at 11000
	})

	// Verify the aircraft is held at 11000 before DVS.
	f.AfterTicks(30, func(f *FlightTest) {
		f.AssertAltitudeNear(11000, 50)
		f.DescendViaSTAR()
	})

	// After DVS, aircraft should descend to meet DETGY's 7000 restriction.
	f.AtFix("DETGY", func(f *FlightTest) {
		f.AssertAltitudeNear(7000, 100)
	})

	f.Run()
}

// TestDescendViaSTARExceptAfterFix verifies "descend via the arrival,
// except after SAJUL maintain one zero thousand" (7110.65 4-5-7): the
// aircraft meets the STAR's restrictions to SAJUL and holds 10,000 after
// it, below which the STAR would take it.
func TestDescendViaSTARExceptAfterFix(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000+/star DETGY/a7000/star HAUPT/a6000/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  13000,
		InitialSpeed:     250,
		AssignedAltitude: 13000,
	})
	f.DescendViaSTAR()
	f.AfterFixAltitude("SAJUL", 10000)
	f.AtFix("HAUPT", func(f *FlightTest) { f.AssertAltitudeNear(10000, 100) })
	f.Run()
}

// TestDescendViaSTARRunwayTransition verifies that "descend via the
// arrival, runway 22L transition" splices the transition into the route at
// the fix it shares with it, and that one with no fix ahead is refused.
func TestDescendViaSTARRunwayTransition(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		AssignedAltitude: 11000,
	})
	magVar, _ := db.DB.MagneticGrid.Lookup(f.nav.FlightState.Position)
	transition := parseRoute(t, "HAUPT/a6000/star LEFER/a5000/star ROSLY/a4000/star", magVar)

	intent := f.nav.DescendViaSTAR("", nil, &RunwayTransition{Runway: "22L", Waypoints: transition}, f.simTime, 0)
	assertNotUnable(t, intent)
	fixes := util.MapSlice(f.nav.AssignedWaypoints(), func(wp av.Waypoint) string { return wp.Fix })
	if i := slices.Index(fixes, "HAUPT"); i < 0 || i+2 >= len(fixes) || fixes[i+1] != "LEFER" || fixes[i+2] != "ROSLY" {
		t.Errorf("route %v does not continue HAUPT LEFER ROSLY", fixes)
	}

	elsewhere := parseRoute(t, "CAMRN/star ZALPO/star", magVar)
	intent = f.nav.DescendViaSTAR("", nil, &RunwayTransition{Runway: "4R", Waypoints: elsewhere}, f.simTime, 0)
	AssertUnable(t, intent)
}

// TestDescendViaSTARAtPassedFix verifies that a /dvs route action at the
// fix before the STAR starts the descent right away, with no deferred
// return to the route.
func TestDescendViaSTARAtPassedFix(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000 DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		AssignedAltitude: 11000,
	})

	f.AtFix("SAJUL", func(f *FlightTest) {
		if !f.nav.DescendViaSTARAtPassedFix(nil) {
			t.Fatal("expected /dvs to apply at the fix before the STAR")
		}
		if f.nav.Altitude.Assigned != nil {
			t.Error("expected the assigned altitude to be cancelled")
		}
		if f.nav.DeferredNavHeading != nil {
			t.Error("expected no deferred heading change")
		}
	})

	f.AtFix("DETGY", func(f *FlightTest) {
		f.AssertAltitudeNear(7000, 100)
	})

	f.AtFix("HAUPT", func(f *FlightTest) {
		if f.nav.DescendViaSTARAtPassedFix(nil) {
			t.Error("expected /dvs to be refused with no STAR fixes ahead")
		}
	})

	f.Run()
}

// TestDescendViaSTARExceptMaintain verifies that "descend via STAR except
// maintain" stops the descent at the exception altitude, above the STAR's
// lower restrictions, until a plain "descend via STAR" lifts it, that an
// exception below the last restriction continues the descent past it, and
// that an aircraft already below the exception climbs back to it.
func TestDescendViaSTARExceptMaintain(t *testing.T) {
	newFlight := func(t *testing.T) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  11000,
			InitialSpeed:     250,
			AssignedAltitude: 11000,
		})
	}

	t.Run("LevelsAtException", func(t *testing.T) {
		f := newFlight(t)
		f.AfterTicks(10, func(f *FlightTest) {
			f.DescendViaSTARExcept(8000)
			if c := f.nav.Altitude.Cleared; f.nav.Altitude.Assigned != nil || c == nil ||
				*c != (ClearedAltitude{Altitude: 8000, IsFloor: true}) {
				t.Fatalf("expected cleared altitude 8000 and no assigned altitude, got %+v", f.nav.Altitude)
			}
		})
		f.BetweenFixes("SAJUL", "HAUPT", func(f *FlightTest) { f.AssertAltitudeAbove(7900) })
		f.AtFix("HAUPT", func(f *FlightTest) { f.AssertAltitudeNear(8000, 100) })
		f.Run()
	})

	// DETGY and HAUPT are too close together for the aircraft to reach
	// HAUPT's altitude by HAUPT; it holds the last restriction, or descends
	// on to a lower cleared altitude, by the airport.
	t.Run("PlainDescendViaLiftsException", func(t *testing.T) {
		f := newFlight(t)
		f.AfterTicks(10, func(f *FlightTest) { f.DescendViaSTARExcept(8000) })
		f.AtFix("DETGY", func(f *FlightTest) {
			f.AssertAltitudeNear(8000, 100)
			f.DescendViaSTAR()
			if f.nav.Altitude.Cleared != nil {
				t.Errorf("expected a plain descend via to clear the cleared altitude, got %.0f", f.nav.Altitude.Cleared.Altitude)
			}
		})
		f.AtFix("KJFK", func(f *FlightTest) { f.AssertAltitudeNear(6000, 100) })
		f.Run()
	})

	t.Run("ContinuesBelowLastRestriction", func(t *testing.T) {
		f := newFlight(t)
		f.AfterTicks(10, func(f *FlightTest) { f.DescendViaSTARExcept(4000) })
		f.AtFix("DETGY", func(f *FlightTest) { f.AssertAltitudeNear(7000, 100) })
		f.AtFix("KJFK", func(f *FlightTest) { f.AssertAltitudeNear(4000, 100) })
		f.Run()
	})

	t.Run("ClimbsBackToException", func(t *testing.T) {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL/a7000/star DETGY/a6000/star HAUPT/a5000/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  7900,
			InitialSpeed:     250,
		})
		alt := float32(8000)
		if _, unable := f.nav.DescendViaSTAR("", &alt, nil, f.simTime, 0).(speech.UnableIntent); unable {
			t.Fatal("expected descend via except maintain above the aircraft to be accepted")
		}
		f.AtFix("DETGY", func(f *FlightTest) { f.AssertAltitudeNear(8000, 50) })
		f.AtFix("HAUPT", func(f *FlightTest) { f.AssertAltitudeNear(8000, 50) })
		f.Run()
	})

	t.Run("KeepsPublishedSpeedRestriction", func(t *testing.T) {
		f := newFlight(t)
		sr := av.MakeAtSpeedRestriction(210)
		f.nav.Speed.Restriction = &sr
		f.DescendViaSTAR()
		if f.nav.Speed.Restriction == nil || *f.nav.Speed.Restriction != sr {
			t.Errorf("expected descend via to keep the published speed restriction, got %+v", f.nav.Speed)
		}
	})
}

// TestClimbViaSIDExceptMaintain verifies that "climb via SID except
// maintain" climbs through the SID's restrictions to the exception altitude,
// whether it is below or above them, that an aircraft already above the
// exception descends to it, and that a plain "climb via SID" after an
// interim altitude reinstates the restrictions and climbs to cruise.
func TestClimbViaSIDExceptMaintain(t *testing.T) {
	t.Run("LevelsAtException", func(t *testing.T) {
		f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500, ClearedAltitude: 5000})
		f.ClimbViaSIDExcept(8000)
		if c := f.nav.Altitude.Cleared; f.nav.Altitude.Assigned != nil || c == nil || *c != (ClearedAltitude{Altitude: 8000}) {
			t.Fatalf("expected cleared altitude 8000 and no assigned altitude, got %+v", f.nav.Altitude)
		}

		f.BeforeFix("TTAPS", func(f *FlightTest) { f.AssertAltitudeBelow(4000) })
		f.BeforeFix("BOTLL", func(f *FlightTest) { f.AssertAltitudeBelow(5000) })
		// GRAYN's at-or-above 11,000 is above the exception; the climb stops short of it.
		f.AtFix("GRAYN", func(f *FlightTest) { f.AssertAltitudeNear(8000, 100) })
		f.Run()
	})

	t.Run("ClimbsAboveRestrictions", func(t *testing.T) {
		f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500, ClearedAltitude: 5000})
		f.ClimbViaSIDExcept(14000)

		f.BeforeFix("BOTLL", func(f *FlightTest) { f.AssertAltitudeBelow(5000) })
		f.AtFix("GRAYN", func(f *FlightTest) { f.AssertAltitudeAbove(11000) })
		f.AtFix("SBI", func(f *FlightTest) { f.AssertAltitudeNear(14000, 100) })
		f.Run()
	})

	// The scenario's cleared altitude is an earlier controller's "climb via
	// SID except maintain"; a plain climb via SID lifts it, and the climb
	// continues past the last restriction to cruise.
	t.Run("PlainClimbViaCancelsClearedAltitude", func(t *testing.T) {
		f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500, ClearedAltitude: 5000})
		f.ClimbViaSID()
		if c := f.nav.Altitude.Cleared; f.nav.Altitude.Assigned != nil || c == nil || *c != (ClearedAltitude{Altitude: 35000}) {
			t.Fatalf("expected the cruise altitude as the cleared altitude, got %+v", f.nav.Altitude)
		}

		f.BeforeFix("TTAPS", func(f *FlightTest) { f.AssertAltitudeBelow(4000) })
		f.BeforeFix("BOTLL", func(f *FlightTest) { f.AssertAltitudeBelow(5000) })
		f.AtFix("GRAYN", func(f *FlightTest) { f.AssertAltitudeAbove(11000) })
		f.AtFix("SBI", func(f *FlightTest) { f.AssertAltitudeAbove(14000) })
		f.Run()
	})

	t.Run("PlainClimbViaCancelsAssignedAltitude", func(t *testing.T) {
		f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500, AssignedAltitude: 10000})
		f.AfterTicks(5, func(f *FlightTest) {
			f.ClimbViaSID()
			if c := f.nav.Altitude.Cleared; f.nav.Altitude.Assigned != nil || c == nil || *c != (ClearedAltitude{Altitude: 35000}) {
				t.Fatalf("expected the cruise altitude as the cleared altitude, got %+v", f.nav.Altitude)
			}
		})

		f.BeforeFix("TTAPS", func(f *FlightTest) { f.AssertAltitudeBelow(4000) })
		f.BeforeFix("BOTLL", func(f *FlightTest) { f.AssertAltitudeBelow(5000) })
		f.AtFix("SBI", func(f *FlightTest) { f.AssertAltitudeAbove(14000) })
		f.Run()
	})

	t.Run("DescendsToException", func(t *testing.T) {
		f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 7000, AssignedAltitude: 7000})
		alt := float32(4000)
		if _, unable := f.nav.ClimbViaSID("", &alt, f.simTime, 0).(speech.UnableIntent); unable {
			t.Fatal("expected climb via except maintain below the aircraft to be accepted")
		}
		f.AtFix("GRAYN", func(f *FlightTest) { f.AssertAltitudeNear(4000, 50) })
		f.AtFix("SBI", func(f *FlightTest) { f.AssertAltitudeNear(4000, 50) })
		f.Run()
	})

	t.Run("ViaAheadOfProcedure", func(t *testing.T) {
		// Only the fixes from BOTLL on are on the SID.
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "IAH TTAPS/a4000- BOTLL/a5000-/sid MMUGS/sid GRAYN/a11000+/sid YOKEM SBI LLA",
			DepartureAirport: "KIAH",
			ArrivalAirport:   "KMCO",
			AircraftType:     "B739",
			InitialAltitude:  2500,
			InitialSpeed:     210,
			ClearedAltitude:  5000,
		})
		f.nav.FinalAltitude = 35000
		f.nav.FlightState.InitialDepartureClimb = true

		if intent := f.nav.ClimbViaSID("", nil, f.simTime, 0); intent == nil {
			t.Fatal("expected climb via SID to be accepted with the SID's fixes ahead")
		} else if _, unable := intent.(speech.UnableIntent); unable {
			t.Fatalf("expected climb via SID to be accepted with the SID's fixes ahead, got %v", intent)
		}
		f.AtFix("GRAYN", func(f *FlightTest) { f.AssertAltitudeAbove(11000) })
		f.Run()
	})
}

// TestClearedApproachLiftsExceptFloor verifies that an approach clearance
// lets an aircraft descend below its "descend via STAR except maintain"
// altitude to the approach's altitudes.
func TestClearedApproachLiftsExceptFloor(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000/star LEFER/a4000/star ROSLY/a3000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})
	f.DescendViaSTARExcept(5000)

	f.AtFix("HAUPT", func(f *FlightTest) {
		f.ExpectApproach("I22L")
		f.ClearedApproach("I22L")
	})
	f.AtFix("ROSLY", func(f *FlightTest) { f.AssertAltitudeBelow(4000) })
	f.AtFix("ZALPO", func(f *FlightTest) { f.AssertAltitudeNear(1800, 100) })
	f.Run()
}

// TestClearedApproachWhileDescendingKeepsDescending verifies that an aircraft
// cleared for an approach while it is descending below a 3 degree path to the
// final approach fix keeps descending in a straight line to the fix, rather
// than leveling off until it meets the path.
func TestClearedApproachWhileDescendingKeepsDescending(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT LEFER/a4000/star ROSLY/a3000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  6000,
		InitialSpeed:     210,
	})
	f.DescendViaSTAR()
	f.ExpectApproach("I22L")
	f.StepUntil("descending", func() bool { return f.nav.FlightState.AltitudeRate < -500 })
	f.ClearedApproach("I22L")

	dist, ok := f.nav.routeDistanceToFix("ZALPO")
	if !ok || f.nav.FlightState.Altitude-1800 > dist*ftPerNMOnGlideslope-500 {
		t.Fatalf("expected the aircraft well below a 3 degree path to ZALPO, got %.0f ft %.1f nm out",
			f.nav.FlightState.Altitude, dist)
	}
	f.StepUntil("passed ZALPO", func() bool {
		if f.nav.FlightState.AltitudeRate > -50 {
			t.Fatalf("leveled off at %.0f ft before ZALPO", f.nav.FlightState.Altitude)
		}
		return f.nav.Approach.PassedFAF
	})
	f.AssertAltitudeNear(1800, 100)
}

// TestClearedAltitudeFloorsDescent verifies that an arrival cleared to an
// altitude above some of its STAR's restrictions levels off there rather
// than descending through it, and that a /dvs action at the fix where it is
// handed off lets it continue via the STAR.
func TestClearedAltitudeFloorsDescent(t *testing.T) {
	newFlight := func(t *testing.T, route string) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        route,
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  11000,
			InitialSpeed:     250,
			ClearedAltitude:  8000,
			ClearedFloor:     true,
		})
	}

	t.Run("LevelsAtClearedAltitude", func(t *testing.T) {
		f := newFlight(t, "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star")
		f.AtFix("DETGY", func(f *FlightTest) { f.AssertAltitudeNear(8000, 100) })
		f.AtFix("HAUPT", func(f *FlightTest) { f.AssertAltitudeNear(8000, 100) })
		f.Run()
	})

	t.Run("DescendViaAtHandoffFixContinues", func(t *testing.T) {
		f := newFlight(t, "SAJUL/a10000/ho/dvs/star DETGY/a7000/star HAUPT/a6000/star")
		f.AtFix("SAJUL", func(f *FlightTest) {
			if !f.nav.DescendViaSTARAtPassedFix(nil) {
				t.Fatal("expected /dvs to apply with the STAR ahead")
			}
		})
		f.AtFix("DETGY", func(f *FlightTest) { f.AssertAltitudeNear(7000, 100) })
		f.AtFix("KJFK", func(f *FlightTest) { f.AssertAltitudeNear(6000, 100) })
		f.Run()
	})
}

// TestRejoinSTARAfterVectorHoldsAltitude verifies that an arrival vectored
// off a STAR and cleared direct to a fix on it holds the altitude it was
// vectored at, its clearance limit off the procedure, until it is cleared
// to descend via again.
func TestRejoinSTARAfterVectorHoldsAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000-15000/star DETGY/a8000+/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  15000,
		InitialSpeed:     280,
	})
	// Descend on the STAR, then vector off it.
	f.StepUntil("started the STAR descent", func() bool { return f.nav.FlightState.AltitudeRate < -50 })
	f.AssignHeading(360, av.TurnClosest)
	f.Step(30)
	if c := f.nav.Altitude.Cleared; c == nil || !c.IsFloor {
		t.Fatalf("expected the altitude to be held as a floor once the heading took effect, got %+v", c)
	}
	held := f.nav.Altitude.Cleared.Altitude

	// Back on the STAR, the aircraft holds that altitude.
	f.DirectFixWithTurn("DETGY", av.TurnClosest)
	f.Step(120)
	if next := f.nav.Waypoints[0].Fix; next != "DETGY" {
		t.Fatalf("expected to be direct DETGY, next fix is %s", next)
	}
	f.AssertAltitudeNear(held, 100)
	f.AssertNotDescending()

	// Until it is cleared to descend via again.
	f.DescendViaSTAR()
	f.StepUntil("resumed the descent after descend via", func() bool { return f.nav.FlightState.AltitudeRate < -50 })
}

// TestVectorKeepsIssuedAltitude verifies that an aircraft vectored off its
// route keeps flying to an altitude it has been issued, rather than holding
// the altitude it was at when it turned.
func TestVectorKeepsIssuedAltitude(t *testing.T) {
	turnLeft := func(f *FlightTest, degrees float32) {
		f.AssignHeading(int(math.OffsetHeading(f.nav.FlightState.Heading, -degrees)), av.TurnLeft)
		f.Step(15)
	}

	// "Fly heading, maintain 3000 until established, cleared ILS", then a
	// turn at 4000 that still intercepts. A heading given to an aircraft
	// already on one leaves the approach clearance in place.
	t.Run("TurnWhileVectoredToFinal", func(t *testing.T) {
		apg := LookupApproachGeometry(t, "KJFK", "I22L")
		course := math.TrueToMagnetic(apg.RunwayHeading, apg.MagneticVariation)
		pos := apg.ThresholdOffset(25, -5)
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        pos.DMSString() + " HAUPT LEFER ROSLY",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  5000,
			InitialSpeed:     210,
			InitialHeading:   float32(math.OffsetHeading(course, -30)),
		})
		f.ExpectApproach("I22L")
		f.AssignHeading(int(math.OffsetHeading(course, -30)), av.TurnClosest)
		f.Step(20)
		f.AssignAltitude(3000)
		f.ClearedApproach("I22L")
		f.StepUntil("descended to 4,000", func() bool { return f.nav.FlightState.Altitude <= 4000 })

		turnLeft(f, 10)
		if !f.nav.Approach.Cleared {
			t.Error("expected the approach clearance to stand")
		}
		f.Step(60)
		f.AssertAltitudeNear(3000, 50)
	})

	// "Descend and maintain 3000, cleared ILS" on the route: once the
	// aircraft joins the approach and the pilot acts on the altitude, the
	// 3000 is carried as its cleared altitude. A heading takes it off the
	// approach, cancelling the clearance, and it continues down to 3000.
	t.Run("TurnOffJoinedApproach", func(t *testing.T) {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL DETGY HAUPT LEFER ROSLY",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  7000,
			InitialSpeed:     210,
		})
		f.ExpectApproach("I22L")
		f.AssignAltitude(3000)
		f.ClearedApproach("I22L")
		f.StepUntil("passed a fix on the approach with the altitude in effect", func() bool {
			return f.nav.Approach.PassedApproachFix && f.nav.Altitude.ActivateAt.IsZero()
		})

		turnLeft(f, 10)
		if f.nav.Approach.Cleared {
			t.Error("expected the heading to cancel the approach clearance")
		}
		if c := f.nav.Altitude.Cleared; c == nil || *c != (ClearedAltitude{Altitude: 3000}) {
			t.Fatalf("expected the cleared altitude 3000 to be kept, got %+v", c)
		}
		f.Step(180)
		f.AssertAltitudeNear(3000, 50)
	})

	for _, tc := range []struct {
		name    string
		cleared float32 // scenario cleared_altitude; 0 = issue "descend via except maintain 8000"
	}{
		{name: "DescendViaExcept"},
		{name: "ScenarioClearedAltitude", cleared: 8000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
				DepartureAirport: "KMCO",
				ArrivalAirport:   "KJFK",
				AircraftType:     "A320",
				InitialAltitude:  11000,
				InitialSpeed:     250,
				ClearedAltitude:  tc.cleared,
				ClearedFloor:     true,
			})
			if tc.cleared == 0 {
				f.DescendViaSTARExcept(8000)
			}
			f.StepUntil("started the STAR descent", func() bool { return f.nav.FlightState.AltitudeRate < -50 })

			turnLeft(f, 10)
			if c := f.nav.Altitude.Cleared; c == nil || *c != (ClearedAltitude{Altitude: 8000, IsFloor: true}) {
				t.Fatalf("expected the cleared altitude 8000 to be kept, got %+v", c)
			}
			if f.nav.Requests.Altitude {
				t.Error("expected no altitude request with an altitude issued")
			}
			f.Step(120)
			f.AssertAltitudeNear(8000, 50)
		})
	}
}

// TestVectorOffApproachAfterCompletedDescent verifies that a completed descent
// clearance does not cause a climb when the aircraft is vectored off an approach.
// The aircraft is cleared late and high, so it passes ROSLY above its assigned
// 3000, which is kept until the next fix, and the approach then takes it
// below 3000 before it gets there.
func TestVectorOffApproachAfterCompletedDescent(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT LEFER ROSLY",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})
	f.ExpectApproach("I22L")
	f.StepUntil("passed LEFER", func() bool { return f.nav.Waypoints[0].Fix == "ROSLY" })
	f.AssignAltitude(3000)
	f.ClearedApproach("I22L")
	f.StepUntil("descended below the preserved clearance", func() bool {
		return f.nav.FlightState.Altitude <= 2900
	})
	if c := f.nav.Altitude.Cleared; c == nil || c.Altitude != 3000 {
		t.Fatalf("expected the completed descent clearance to remain until the next fix, got %+v", c)
	}

	f.AssignHeading(int(math.OffsetHeading(f.nav.FlightState.Heading, -30)), av.TurnLeft)
	f.Step(15)
	if f.nav.Approach.Cleared {
		t.Error("expected the heading to cancel the approach clearance")
	}
	if !f.nav.Requests.Altitude {
		t.Error("expected the pilot to ask for an altitude")
	}
	c := f.nav.Altitude.Cleared
	if c == nil || !c.IsFloor || c.Altitude > 2900 {
		t.Fatalf("expected the altitude at the turn to be held, got %+v", c)
	}
	f.Step(60)
	f.AssertAltitudeNear(c.Altitude, 50)
}

// TestVectorOffLocalizerHoldsAltitude verifies that an aircraft established
// on the localizer of a cleared approach, with no altitude issued, holds its
// altitude and asks for one when it is vectored off, as it does off a STAR.
func TestVectorOffLocalizerHoldsAltitude(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(14, -2)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT LEFER ROSLY",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   190,
	})
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")
	f.StepUntil("established on the localizer", func() bool {
		return f.nav.Approach.InterceptState == OnApproachCourse && f.nav.Heading.Assigned == nil
	})
	f.StepUntil("started down the approach", func() bool { return f.nav.FlightState.AltitudeRate < -50 })

	f.AssignHeading(int(math.OffsetHeading(f.nav.FlightState.Heading, -30)), av.TurnLeft)
	f.Step(15)
	if f.nav.Approach.Cleared {
		t.Error("expected the heading to cancel the approach clearance")
	}
	if !f.nav.Requests.Altitude {
		t.Error("expected the pilot to ask for an altitude")
	}
	c := f.nav.Altitude.Cleared
	if c == nil || !c.IsFloor {
		t.Fatalf("expected the altitude to be held once the heading took effect, got %+v", c)
	}
	f.Step(60)
	f.AssertAltitudeNear(c.Altitude, 50)
	f.AssertNotDescending()
}

// TestDescentContinuesAfterMissedRestriction verifies that an aircraft
// continues descending after missing an altitude restriction at a fix,
// rather than leveling off (regression test for 3c74afba).
//
// Scenario: aircraft starts at DETGY at 7500 (500ft above the 7000
// restriction) and immediately passes it. The next fix (HAUPT at 6500)
// is close but the altitude difference is small enough that geometric
// descent hasn't started ("Not time yet"). The carried restriction from
// DETGY should drive descent toward 7000 in the interim.
func TestDescentContinuesAfterMissedRestriction(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		// HAUPT's restriction is set to 6500 (not the charted 6000) so
		// the geometric rate from 7500 to 6500 stays below the "start
		// descent" threshold, exercising the carried-restriction fallback.
		Waypoints:        "DETGY/a7000/star HAUPT/a6500/star LEFER/a4000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7500,
		InitialSpeed:     180,
	})

	// Aircraft passes DETGY immediately at 7500 (missing the 7000
	// restriction). The geometric descent to HAUPT/6500 hasn't started
	// yet. Without the fix, the aircraft levels at 7500. With the fix,
	// the carried restriction from DETGY drives descent toward 7000.
	calls := 0
	f.BetweenFixes("DETGY", "HAUPT", func(f *FlightTest) {
		calls++
		if calls > 20 {
			f.AssertDescending()
		}
	})

	f.AtFix("HAUPT", func(f *FlightTest) {})
	f.Run()
}

// TestSpeedAssignmentPausesDescentWhenLarge verifies that a large speed
// change (>20kt) during descent causes the aircraft to pause descent
// until speed is achieved (regression test for 756909b6).
func TestSpeedAssignmentPausesDescentWhenLarge(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	f.AssignAltitude(3000)

	assignedSpeed := false
	assignedTick := -1
	f.BeforeFix("HAUPT", func(f *FlightTest) {
		if assignedSpeed {
			return
		}
		if f.nav.Altitude.ActiveAssigned == nil {
			return
		}
		f.AssertDescending()
		f.AssignSpeed(180)
		assignedSpeed = true
		assignedTick = f.tick
	})

	// Shortly after the speed assignment, descent should be paused
	f.BeforeFix("HAUPT", func(f *FlightTest) {
		if !assignedSpeed || f.tick == assignedTick {
			return
		}
		if f.nav.Altitude.AfterSpeed == nil {
			return
		}
		f.AssertNotDescending()
	})

	f.AtFix("HAUPT", func(f *FlightTest) {
		// Eventually the aircraft should be descending again
		f.AssertAltitudeBelow(8000)
	})

	f.Run()
}

func TestAltitudeAfterSpeedDelaysAfterSpeedReached(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
	})
	f.AssignSpeed(180)
	intent := f.nav.AssignAltitude(3000, true, f.simTime, 0)
	if altIntent, ok := intent.(speech.AltitudeIntent); !ok || altIntent.AfterSpeed == nil || *altIntent.AfterSpeed != av.MakeIAS(180) {
		t.Fatalf("expected altitude after speed intent, got %T: %v", intent, intent)
	}

	for range 300 {
		wxs := f.weather(f.nav.FlightState.Altitude)
		f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)
		f.simTime = f.simTime.Add(time.Second)
		if f.nav.Altitude.AfterSpeed == nil {
			break
		}
	}
	if f.nav.Altitude.AfterSpeed != nil {
		t.Fatal("expected speed condition to schedule altitude assignment")
	}
	if f.nav.Altitude.Assigned == nil || *f.nav.Altitude.Assigned != 3000 {
		t.Fatalf("expected Assigned=3000 after speed reached, got %v", f.nav.Altitude.Assigned)
	}
	if f.nav.Altitude.ActiveAssigned != nil {
		t.Fatalf("expected altitude to remain inactive after speed reached, got %.0f", *f.nav.Altitude.ActiveAssigned)
	}
	if f.nav.Altitude.ActivateAt.IsZero() {
		t.Fatal("expected delayed activation after speed reached")
	}
	f.AssertLevelFlight()

	f.simTime = f.nav.Altitude.ActivateAt.Add(time.Second)
	f.nav.UpdateWithWeather(f.callsign, f.weather(f.nav.FlightState.Altitude), nil, f.rules, f.simTime, false)
	if f.nav.Altitude.ActiveAssigned == nil || *f.nav.Altitude.ActiveAssigned != 3000 {
		t.Fatalf("expected ActiveAssigned=3000 after delayed activation, got %v", f.nav.Altitude.ActiveAssigned)
	}
	f.AssertDescending()
}

// TestSmallSpeedChangeDuringDescentContinues verifies that a small speed
// change (<=20kt) during descent does NOT pause the descent.
func TestSmallSpeedChangeDuringDescentContinues(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	f.AssignAltitude(3000)

	f.AfterTicks(10, func(f *FlightTest) {
		f.AssertDescending()
		// Small speed change — only 10kt delta
		f.AssignSpeed(240)
	})

	f.AfterTicks(12, func(f *FlightTest) {
		if f.nav.Altitude.AfterSpeed != nil {
			t.Errorf("tick %d: AfterSpeed should NOT be set for small speed change", f.tick)
		}
	})

	f.AtFix("DETGY", func(f *FlightTest) {
		// Descent should have continued
		f.AssertAltitudeBelow(7500)
	})

	f.Run()
}

// TestExpediteDescentThroughAltitude verifies that ExpediteDescentThrough
// applies RateExpedite above the "through" altitude and reverts to
// RateNormal below it (regression test for 3888830d).
func TestExpediteDescentThroughAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	f.AssignAltitude(3000)
	f.ExpediteDescentThrough(7000)

	// Above 7000: rate should be expedite
	f.AfterTicks(20, func(f *FlightTest) {
		if f.nav.FlightState.Altitude > 7000 {
			if f.nav.Altitude.Rate != RateExpedite {
				t.Errorf("tick %d: expected RateExpedite above 7000, got %d (alt=%.0f)",
					f.tick, f.nav.Altitude.Rate, f.nav.FlightState.Altitude)
			}
		}
	})

	// Check multiple ticks: after passing through 7000 but still above
	// the target (3000), rate should have reverted to RateNormal.
	// Without the fix, rate stays RateExpedite all the way down.
	for tick := 40; tick <= 150; tick += 5 {
		tickCopy := tick
		f.AfterTicks(tickCopy, func(f *FlightTest) {
			alt := f.nav.FlightState.Altitude
			if alt < 6800 && alt > 3500 {
				if f.nav.Altitude.Rate != RateNormal {
					t.Errorf("tick %d: expected RateNormal below 7000 (alt=%.0f), got %d",
						f.tick, alt, f.nav.Altitude.Rate)
				}
			}
		})
	}

	f.AtFix("DETGY", func(f *FlightTest) {
		// Just reach the fix
	})

	f.Run()
}

// TestGoodRateDescentFasterThanNormal verifies that GoodRateDescent
// causes more altitude loss per tick than normal descent.
func TestGoodRateDescentFasterThanNormal(t *testing.T) {
	makeTestFlight := func() *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  10000,
			InitialSpeed:     250,
			OnSTAR:           true,
		})
	}

	runForTicks := func(f *FlightTest, ticks int) {
		for range ticks {
			wxs := f.weather(f.nav.FlightState.Altitude)
			f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)
			f.simTime = f.simTime.Add(1e9)
		}
	}

	// Normal rate
	fNormal := makeTestFlight()
	fNormal.nav.AssignAltitude(3000, false, fNormal.simTime, 0)
	runForTicks(fNormal, 120)
	normalAlt := fNormal.nav.FlightState.Altitude

	// Good rate
	fGood := makeTestFlight()
	fGood.nav.AssignAltitude(3000, false, fGood.simTime, 0)
	fGood.nav.GoodRateDescent()
	runForTicks(fGood, 120)
	goodAlt := fGood.nav.FlightState.Altitude

	// Good rate should have descended more (lower altitude)
	if goodAlt >= normalAlt {
		t.Errorf("good rate alt %.0f should be lower than normal rate alt %.0f", goodAlt, normalAlt)
	}
}

// TestAtmosClimbFactorNoNaN verifies that atmosClimbFactor does not
// return NaN or Inf at high altitudes (regression test for b51ae87d).
func TestAtmosClimbFactorNoNaN(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "B738",
		InitialAltitude:  35000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	for _, alt := range []float32{35000, 40000, 45000} {
		f.nav.FlightState.Altitude = alt
		wxs := wx.MakeStandardSampleForAltitude(alt)
		factor := atmosClimbFactor(f.nav.Perf, wxs)

		if factor != factor { // NaN check
			t.Errorf("atmosClimbFactor(alt=%.0f) returned NaN", alt)
		}
		if factor < 0.5 || factor > 1.0 {
			t.Errorf("atmosClimbFactor(alt=%.0f) = %.3f, expected [0.5, 1.0]", alt, factor)
		}
	}
}

// TestCrossDMEAtAltitude verifies that a "cross N DME at altitude" restriction
// on a cleared visual approach drives descent to that altitude by the time
// the aircraft reaches the synthetic waypoint.
func TestCrossDMEAtAltitude(t *testing.T) {
	f := setupClearedVisual(t, "22L")
	f.nav.FlightState.Altitude = 4000

	ar := av.MakeAtAltitudeRestriction(3000)
	if _, ok := f.nav.CrossDMEAt(5, &ar, nil, f.temp()).(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable")
	}

	f.AtFix("_22L_5DME", func(f *FlightTest) {
		f.AssertAltitudeNear(3000, 150)
	})

	f.Run()
}

// TestClearedVisualBeginsDescentImmediately verifies that an aircraft cleared
// for an uncharted visual approach gets a geometric descent target right away,
// rather than waiting for the geometricRate-vs-descent/2 gate to clear. The
// pre-fix code held level here because (4000-900)/9nm at 200 kts is ~1150 fpm,
// which is below half an A320's max descent rate.
func TestClearedVisualBeginsDescentImmediately(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	target, rate, geometric := f.nav.TargetAltitude()

	rwy, _ := av.LookupRunway(db.Lookups{}, "KJFK", "22L")
	wantAlt := float32(rwy.Elevation) + 900
	if target != wantAlt {
		t.Errorf("target altitude = %.0f, want %.0f (3-nm-final restriction)", target, wantAlt)
	}
	if rate <= 0 {
		t.Errorf("descent rate = %.0f, want positive", rate)
	}
	if !geometric {
		t.Error("expected geometric=true for cleared-visual descent")
	}
}

// TestClearedVisualHonorsAssignedAltitude verifies that an active
// controller-assigned altitude still shadows the geometric descent target —
// the cleared-visual gate must not bypass activeAssignedAltitude.
func TestClearedVisualHonorsAssignedAltitude(t *testing.T) {
	f := setupClearedVisual(t, "22L")
	alt := float32(3500)
	f.nav.Altitude.ActiveAssigned = &alt
	f.nav.Altitude.Assigned = &alt

	target, _, geometric := f.nav.TargetAltitude()
	if target != 3500 {
		t.Errorf("target = %.0f, want 3500 (assigned altitude overrides geometric)", target)
	}
	if geometric {
		t.Error("geometric should be false while an assigned altitude is active")
	}
}

// TestClearedVisualDescendsContinuously simulates the visual approach and
// verifies the aircraft starts descending early and stays descending — no
// "wait for the centerline then dump altitude" hold.
func TestClearedVisualDescendsContinuously(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	// One tick to get the descent moving — AltitudeRate ramps up from 0.
	f.AfterTicks(15, func(f *FlightTest) {
		f.AssertDescending()
	})
	// Halfway through the approach, the aircraft should be well below 4000 ft.
	// With pre-fix behavior the required rate (~1150 fpm) was below descent/2
	// and the aircraft would have held 4000 throughout this segment.
	f.AfterTicks(90, func(f *FlightTest) {
		f.AssertAltitudeBelow(3000)
		f.AssertDescending()
	})

	f.Run()
}

// TestClearedVisualDescentEndsAtAssignedAltitude covers a visual cleared
// while the aircraft descends to an assigned altitude: it finishes that
// descent, then follows the visual's profile rather than holding the
// assigned altitude to the 3 nm final (issue #1016).
func TestClearedVisualDescentEndsAtAssignedAltitude(t *testing.T) {
	rwy, ok := av.LookupRunway(db.Lookups{}, "KBHM", "6")
	if !ok {
		t.Fatal("unknown runway KBHM/6")
	}
	outbound := math.OppositeHeading(math.MagneticToTrue(rwy.Heading, 0))
	at := func(dist float32) math.Point2LL {
		p := math.Offset2LL(rwy.Threshold, outbound, dist)
		return math.Offset2LL(p, math.OffsetHeading(outbound, 90), 4)
	}

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        at(10).DMSString() + " " + at(4).DMSString(),
		DepartureAirport: "KLGA",
		ArrivalAirport:   "KBHM",
		AircraftType:     "E145",
		InitialAltitude:  4500,
		InitialSpeed:     180,
		AssignedAltitude: 3000,
	})
	f.nav.FlightState.Position = at(12)
	f.ExpectVisualApproach("6")
	if intent, unable := f.ClearedVisualApproach("6").(speech.UnableIntent); unable {
		t.Fatalf("unable to clear the visual: %v", intent)
	}
	if f.nav.Waypoints[0].Fix != "_6_3NM_FINAL" {
		t.Fatalf("expected the route to the 3 nm final, got %v", routeFixes(f))
	}

	f.AtFix("_6_3NM_FINAL", func(f *FlightTest) {
		f.AssertAltitudeNear(float32(rwy.Elevation)+900, 100)
	})
	f.Run()
}

// TestClearedVisualProfileReleasesAssignedAltitude covers a visual cleared
// while the aircraft is still well above its assigned altitude and slowing
// down, which eases the descent off: once the visual's profile is below the
// assigned altitude, the aircraft follows the profile instead.
func TestClearedVisualProfileReleasesAssignedAltitude(t *testing.T) {
	rwy, ok := av.LookupRunway(db.Lookups{}, "KBHM", "6")
	if !ok {
		t.Fatal("unknown runway KBHM/6")
	}
	outbound := math.OppositeHeading(math.MagneticToTrue(rwy.Heading, 0))
	at := func(dist float32) math.Point2LL {
		p := math.Offset2LL(rwy.Threshold, outbound, dist)
		return math.Offset2LL(p, math.OffsetHeading(outbound, 90), 4)
	}

	assigned := float32(rwy.Elevation) + 1650
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        at(8).DMSString() + " " + at(4).DMSString(),
		DepartureAirport: "KLGA",
		ArrivalAirport:   "KBHM",
		AircraftType:     "A306",
		InitialAltitude:  assigned + 950,
		InitialSpeed:     210,
		AssignedAltitude: assigned,
	})
	f.nav.FlightState.Position = at(8)
	f.ExpectVisualApproach("6")
	if intent, unable := f.ClearedVisualApproach("6").(speech.UnableIntent); unable {
		t.Fatalf("unable to clear the visual: %v", intent)
	}

	f.StepUntil("released its assigned altitude", func() bool { return f.nav.Altitude.Assigned == nil })
	if f.nav.FlightState.Altitude < assigned {
		t.Errorf("the profile should take over before the aircraft reaches its assigned altitude")
	}
	f.StepUntil("reached the 3 nm final", func() bool {
		d, _ := f.nav.approachDistanceRemaining()
		if above := f.nav.FlightState.Altitude - f.nav.visualProfileAltitude(d); above > 200 {
			t.Fatalf("%.0f feet above the visual's profile %.1f nm out", above, d)
		}
		return f.nav.Waypoints[0].Fix != "_6_3NM_FINAL"
	})
}

// newVectoredVisualFlight returns an A320 at alt, with that altitude
// assigned, on a heading that converges with the KJFK 22L final at angle
// degrees from dist nm out and lateral nm off it, cleared for the visual.
func newVectoredVisualFlight(t *testing.T, dist, lateral, angle, alt float32) *FlightTest {
	t.Helper()
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	hdg := math.OffsetHeading(math.TrueToMagnetic(apg.RunwayHeading, apg.MagneticVariation), -angle)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        apg.ThresholdOffset(dist, lateral).DMSString() + " HAUPT LEFER ROSLY",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  alt,
		InitialSpeed:     250,
		AssignedAltitude: alt,
		InitialHeading:   float32(hdg),
	})
	f.ExpectVisualApproach("22L")
	f.AssignHeading(int(hdg), av.TurnClosest)
	f.Step(20)
	if intent, unable := f.ClearedVisualApproach("22L").(speech.UnableIntent); unable {
		t.Fatalf("unable to clear the visual: %v", intent)
	}
	return f
}

// glidepathAltitude returns the altitude of the KJFK 22L 3 degree path
// abeam the aircraft.
func glidepathAltitude(f *FlightTest) float32 {
	rwy, _ := av.LookupRunway(db.Lookups{}, "KJFK", "22L")
	d := math.NMDistance2LL(f.nav.FlightState.Position, rwy.Threshold)
	return float32(rwy.Elevation+rwy.ThresholdCrossingHeight) + d*ftPerNMOnGlideslope
}

// TestVectoredVisualHoldsAltitudeUntilDescentNeeded covers a visual cleared
// on a heading that joins the final well ahead: the aircraft holds its
// assigned altitude until it has to start down, then meets the 3 degree
// path where it joins.
func TestVectoredVisualHoldsAltitudeUntilDescentNeeded(t *testing.T) {
	f := newVectoredVisualFlight(t, 20, -4, 20, 4000)
	if f.nav.Altitude.Assigned != nil {
		t.Errorf("the clearance should leave the altitude to the visual's profile: %+v", f.nav.Altitude)
	}

	f.Step(60)
	f.AssertAltitudeNear(4000, 1)

	f.StepUntil("joined the final", func() bool { return !f.nav.clearedForVisualOnHeading() })
	f.AssertAltitudeNear(glidepathAltitude(f), 200)
}

// TestVectoredVisualHighDescendsAtOnce covers a visual cleared on a heading
// too high to wait: it starts down and slows at once and is on the 3 degree
// path by the 3 nm final.
func TestVectoredVisualHighDescendsAtOnce(t *testing.T) {
	f := newVectoredVisualFlight(t, 9, -3, 30, 5000)

	f.Step(15)
	f.AssertDescending()
	f.AssertSpeedBelow(240)

	f.StepUntil("reached the 3 nm final", func() bool {
		return len(f.nav.Waypoints) > 0 && f.nav.Waypoints[0].Fix == "_22L_THRESHOLD"
	})
	f.AssertAltitudeNear(glidepathAltitude(f), 150)
}

// chartedVisual is a Mill-Visual-shaped test procedure for KJFK 22L: a
// crossing altitude 9 nm from the threshold, an unrestricted fix at 5 nm, and
// the threshold waypoint that Approach.InitializeWaypoints appends.
type chartedVisual struct {
	airport      *av.Airport
	inbound      math.TrueHeading // true final approach course
	thresholdAlt float32
	// at returns the point the given distance from the threshold along the
	// extended centerline.
	at func(nm float32) math.Point2LL
}

func setupChartedVisual(f *FlightTest) chartedVisual {
	f.t.Helper()

	rwy, ok := av.LookupRunway(db.Lookups{}, "KJFK", "22L")
	if !ok {
		f.t.Fatal("unknown runway KJFK/22L")
	}

	inbound := math.MagneticToTrue(rwy.Heading, f.nav.FlightState.MagneticVariation)
	at := func(nm float32) math.Point2LL {
		return math.Offset2LL(rwy.Threshold, math.NormalizeHeading(inbound+180), nm)
	}

	crossing := av.Waypoint{Fix: "MILLO", Location: at(9)}
	crossing.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(3000))
	bend := av.Waypoint{Fix: "MILLI", Location: at(5)}
	threshold := av.Waypoint{Fix: "_22L_THRESHOLD", Location: rwy.Threshold}
	threshold.SetFlyOver(true)
	threshold.MergeActions(av.WaypointActions{Land: true})
	thresholdAlt := float32(rwy.Elevation + rwy.ThresholdCrossingHeight)
	threshold.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(thresholdAlt))

	route := av.WaypointArray{crossing, bend, threshold}
	for i := range route {
		route[i].SetOnApproach(true)
	}

	airport := &av.Airport{
		Approaches: map[string]*av.Approach{
			"MV22L": {
				Id:        "MV22L",
				FullName:  "Mill Visual Runway 22L",
				Type:      av.ChartedVisualApproach,
				Runway:    "22L",
				Threshold: rwy.Threshold,
				Waypoints: []av.WaypointArray{route},
			},
		},
	}

	return chartedVisual{airport: airport, inbound: inbound, thresholdAlt: thresholdAlt, at: at}
}

// clearChartedVisual issues the expect and the clearance, failing the test if
// the pilot won't take it.
func (f *FlightTest) clearChartedVisual(cv chartedVisual) {
	f.t.Helper()
	if intent := f.expectApproachAt(cv.airport, "MV22L", nil); intent == nil {
		f.t.Fatal("no intent from expect approach")
	}
	if intent, unable := f.nav.ClearedApproach("MV22L", nil, f.simTime, 0, false, "").(speech.UnableIntent); unable {
		f.t.Fatalf("unable to clear the charted visual: %v", intent)
	}
	if !f.nav.Approach.Cleared {
		f.t.Fatal("not cleared for the approach")
	}
}

func newChartedVisualFlight(t *testing.T) *FlightTest {
	t.Helper()
	return NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "E75L",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})
}

// TestChartedVisualDescendsFromAssignedAltitude covers the KPDX Mill Visual
// 28R report: an aircraft vectored onto a charted visual while level at an
// assigned 5000 flew the whole procedure level. Two things have to happen for
// it to come down. The clearance has to release the assigned altitude, and the
// descent has to aim for the procedure's altitudes: a cleared aircraft below
// a 3 degree path to its target stays level until it meets the path, and then
// follows it down.
//
// The aircraft joins past the chart's crossing altitude, as it did in the
// report, so the descent target is the runway threshold.
func TestChartedVisualDescendsFromAssignedAltitude(t *testing.T) {
	f := newChartedVisualFlight(t)
	cv := setupChartedVisual(f)

	// Vectored in from 10 nm right of the course abeam the 18 nm point,
	// converging at 45°, so the aircraft joins 8 nm out — past MILLO. That
	// leaves 22 nm of track miles to lose 5000 ft, below a 3 degree path, so
	// the aircraft holds 5000 until it meets the path.
	f.nav.FlightState.Position = math.Offset2LL(cv.at(18), math.NormalizeHeading(cv.inbound+90), 10)
	intercept := math.TrueToMagnetic(math.NormalizeHeading(cv.inbound-45), f.nav.FlightState.MagneticVariation)
	f.nav.FlightState.Heading = intercept
	f.nav.Heading = Heading{Assigned: &intercept}
	f.nav.Waypoints = []av.Waypoint{f.nav.FlightState.ArrivalAirport}

	f.clearChartedVisual(cv)

	if fixes := routeFixes(f); slices.Contains(fixes, "MILLO") {
		// The join is past MILLO, so its 3000 is gone and the threshold is
		// the only altitude left; the test would otherwise prove less.
		t.Fatalf("expected to join past MILLO, got %v", fixes)
	}
	if f.nav.Altitude.Assigned != nil || f.nav.Altitude.ActiveAssigned != nil {
		t.Errorf("the clearance should have released the assigned altitude: %+v", f.nav.Altitude)
	}
	// MVAs have to stop applying as well, or the descent this licenses sets
	// off MSAW the whole way down the profile.
	if !f.nav.OnApproach(true) {
		t.Error("expected the cleared charted visual to count as being on the approach")
	}

	if target, ok := f.nav.findAltitudeTarget(); !ok || target.altitude != cv.thresholdAlt {
		t.Errorf("altitude target = %+v, %v; want the threshold restriction %.0f", target, ok, cv.thresholdAlt)
	}

	f.AfterTicks(15, func(f *FlightTest) {
		f.AssertLevelFlight()
	})
	f.AfterTicks(180, func(f *FlightTest) {
		f.AssertAltitudeBelow(4500)
		f.AssertDescending()
	})

	f.Run()
}

// TestChartedVisualJoinedAtFixKeepsCrossingAltitude is the other half: an
// aircraft sent direct to the chart's first fix joins there rather than past
// it, so it has to cross the fix at the charted altitude. The join used to
// substitute a bare intercept point for the fix, which threw the restriction
// away and left the runway threshold as the only altitude on the procedure.
func TestChartedVisualJoinedAtFixKeepsCrossingAltitude(t *testing.T) {
	f := newChartedVisualFlight(t)
	cv := setupChartedVisual(f)

	// Direct MILLO from 6 nm outside it, on the final approach course.
	f.nav.FlightState.Position = cv.at(15)
	f.nav.FlightState.Heading = math.TrueToMagnetic(cv.inbound, f.nav.FlightState.MagneticVariation)
	f.nav.Waypoints = []av.Waypoint{{Fix: "MILLO", Location: cv.at(9)}, f.nav.FlightState.ArrivalAirport}

	f.clearChartedVisual(cv)

	if fixes := routeFixes(f); fixes[0] != "MILLO" {
		t.Fatalf("expected to join the chart at MILLO, got %v", fixes)
	}
	alt, _, geometric := f.nav.TargetAltitude()
	if !geometric {
		t.Error("expected a geometric descent on the cleared charted visual")
	}
	if alt != 3000 {
		t.Errorf("target altitude = %.0f, want 3000 (MILLO's charted crossing altitude)", alt)
	}

	f.AtFix("MILLO", func(f *FlightTest) {
		f.AssertAltitudeNear(3000, 150)
	})

	f.Run()
}

// TestVectorOffSTARHoldsAltitude verifies that vectoring an arrival off a
// STAR with a heading does not cause the aircraft to subsequently climb back
// to its altitude at command-issue time. Earlier code snapshotted Altitude.Cleared
// immediately when the heading was assigned, but the heading itself was deferred
// 2-4 seconds during which the aircraft kept descending along the STAR. When
// the heading finally took effect, the saved Cleared was higher than current
// and the aircraft would climb back up. The fix moves the snapshot to the
// moment the deferred heading actually takes effect.
func TestVectorOffSTARHoldsAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000-15000/star DETGY/a8000+/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  15000,
		InitialSpeed:     280,
	})

	// Tick until the STAR descent is active.
	for range 300 {
		wxs := f.weather(f.nav.FlightState.Altitude)
		f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)
		f.simTime = f.simTime.Add(time.Second)
		if f.nav.FlightState.AltitudeRate < -50 {
			break
		}
	}
	if f.nav.FlightState.AltitudeRate >= -50 {
		t.Fatal("expected STAR descent to have started before assigning heading")
	}

	altAtCommand := f.nav.FlightState.Altitude

	// Vector off the STAR. With the bug, this captures Altitude.Cleared at
	// command time; with the fix, the snapshot is deferred until the heading
	// takes effect.
	f.AssignHeading(360, av.TurnClosest)

	// At command time, Cleared must not be set yet — the deferred heading
	// hasn't taken effect.
	if f.nav.Altitude.Cleared != nil {
		t.Fatalf("expected Altitude.Cleared to remain unset at heading-command time, got %.0f",
			f.nav.Altitude.Cleared.Altitude)
	}
	if f.nav.DeferredNavHeading == nil || !f.nav.DeferredNavHeading.SnapshotAltitudeOnEffect {
		t.Fatal("expected SnapshotAltitudeOnEffect to be set on deferred heading")
	}
	deferredEffectTime := f.nav.DeferredNavHeading.Time

	// Run through the deferred window. Aircraft should keep descending along
	// the STAR; it should never climb during this window.
	for f.simTime.Before(deferredEffectTime.Add(time.Second)) {
		wxs := f.weather(f.nav.FlightState.Altitude)
		f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)
		f.simTime = f.simTime.Add(time.Second)
		if f.nav.FlightState.Altitude > altAtCommand+5 {
			t.Fatalf("aircraft climbed during deferred window: current=%.0f command-time=%.0f",
				f.nav.FlightState.Altitude, altAtCommand)
		}
	}

	// Heading should now be active, snapshot should be in place.
	if f.nav.Heading.Assigned == nil {
		t.Fatal("expected deferred heading to have taken effect")
	}
	if f.nav.Altitude.Cleared == nil {
		t.Fatal("expected Altitude.Cleared to be set after heading took effect")
	}
	snapshotAlt := f.nav.Altitude.Cleared.Altitude
	if snapshotAlt > altAtCommand+50 || snapshotAlt < altAtCommand-500 {
		t.Errorf("snapshot %.0f should be near (slightly below) command-time altitude %.0f",
			snapshotAlt, altAtCommand)
	}
	if !f.nav.Requests.Altitude {
		// RequestAltitude is set at command time and is only cleared by
		// sim-side processing (which this test does not exercise).
		t.Error("expected Requests.Altitude to remain set")
	}

	// Run several more seconds and confirm the aircraft holds the snapshot
	// altitude rather than climbing back up to the command-time altitude.
	// The earlier-snapshot bug shows up here as an upward drift back toward
	// altAtCommand.
	altAtEffect := f.nav.FlightState.Altitude
	for range 30 {
		wxs := f.weather(f.nav.FlightState.Altitude)
		f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)
		f.simTime = f.simTime.Add(time.Second)
		if f.nav.FlightState.Altitude > altAtEffect+50 {
			t.Fatalf("aircraft climbed above heading-effect altitude: current=%.0f effect-time=%.0f command-time=%.0f",
				f.nav.FlightState.Altitude, altAtEffect, altAtCommand)
		}
	}
}

// newDepartureOnSID returns a departure climbing on its filed route (no
// assigned heading) on a SID with crossing restrictions; it supplies the
// route, aircraft, and cruise altitude, so the caller sets only the altitudes
// the aircraft is flying.
func newDepartureOnSID(t *testing.T, cfg ArrivalConfig) *FlightTest {
	t.Helper()
	cfg.Waypoints = "IAH TTAPS/a4000- BOTLL/a5000- MMUGS GRAYN/a11000+ YOKEM SBI LLA"
	cfg.DepartureAirport = "KIAH"
	cfg.ArrivalAirport = "KMCO"
	cfg.AircraftType = "B739"
	cfg.InitialSpeed = 210
	cfg.OnSID = true

	f := NewArrivalFlight(t, cfg)
	f.nav.FinalAltitude = 35000
	f.nav.FlightState.InitialDepartureClimb = true
	return f
}

// TestDepartOnCourseKeepsSIDRestrictions verifies that a departure sent on
// course to cruise by a virtual controller still crosses the SID's fixes at
// their charted altitudes. Cruise is a clearance limit here, not an
// assignment: an assigned altitude would shadow the restrictions entirely in
// TargetAltitude.
func TestDepartOnCourseKeepsSIDRestrictions(t *testing.T) {
	f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500, ClearedAltitude: 5000})

	f.nav.DepartOnCourse(35000, "LLA", f.simTime)

	if f.nav.Altitude.Assigned != nil {
		t.Fatalf("expected no assigned altitude, got %.0f", *f.nav.Altitude.Assigned)
	}

	f.BeforeFix("TTAPS", func(f *FlightTest) { f.AssertAltitudeBelow(4000) })
	f.BeforeFix("BOTLL", func(f *FlightTest) { f.AssertAltitudeBelow(5000) })
	f.AtFix("GRAYN", func(f *FlightTest) { f.AssertAltitudeAbove(11000) })
	f.Run()
}

// TestLevelOffAtSIDRestrictionIsStable verifies that an aircraft holding a
// SID's crossing restriction stays there. The restriction carried forward from
// the fix behind it is lower (SID restrictions step up), and applying it used
// to command a descent every other tick, leaving the aircraft porpoising a few
// feet either side of the restriction until it reached the fix.
func TestLevelOffAtSIDRestrictionIsStable(t *testing.T) {
	f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500, ClearedAltitude: 5000})

	f.nav.DepartOnCourse(35000, "LLA", f.simTime)

	// Between TTAPS and BOTLL the aircraft climbs from 4,000 to BOTLL's 5,000
	// and holds it: it should never descend and never exceed the restriction.
	f.BetweenFixes("TTAPS", "BOTLL", func(f *FlightTest) {
		f.AssertNotDescending()
		f.AssertAltitudeBelow(5000)
	})
	f.Run()
}

// TestDepartOnCourseKeepsAssignedAltitude verifies that a departure the
// controller has already climbed above the SID's crossing restrictions doesn't
// have them reinstated when it is sent on course; the assigned altitude
// canceled them and the aircraft must not descend to comply.
func TestDepartOnCourseKeepsAssignedAltitude(t *testing.T) {
	f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 6000, AssignedAltitude: 6000})

	f.nav.DepartOnCourse(35000, "LLA", f.simTime)

	if f.nav.Altitude.Assigned == nil || *f.nav.Altitude.Assigned != 35000 {
		t.Fatalf("expected assigned altitude 35000, got %v", f.nav.Altitude.Assigned)
	}

	f.BeforeFix("TTAPS", func(f *FlightTest) {
		f.AssertNotDescending()
		f.AssertAltitudeAbove(6000)
	})
	f.Run()
}

// TestVFRHeldUnderShelf flies the route sim builds for a VFR that passes
// under a Class B shelf: cruise, an "at" restriction where it goes under the
// shelf and another where it comes out, then cruise again. The aircraft has
// to be down by the first, stay there until the second, and climb once past
// it, both in the sim's prespawn validation flight and in the flight itself.
func TestVFRHeldUnderShelf(t *testing.T) {
	const cruise, under = 6500, 2500
	for _, tc := range []struct {
		name     string
		prespawn bool
	}{{"flight", false}, {"prespawn", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "SAJUL DETGY",
				DepartureAirport: "KJFK",
				ArrivalAirport:   "KJFK",
				AircraftType:     "C172",
				InitialAltitude:  cruise,
				InitialSpeed:     100,
				ClearedAltitude:  cruise,
			})
			f.nav.Prespawn = tc.prespawn

			origin := f.nav.FlightState.Position
			waypoint := func(fix string, dist float32, ar av.AltitudeRestriction) av.Waypoint {
				wp := av.Waypoint{Fix: fix, Location: math.Offset2LL(origin, 90, dist)}
				wp.SetAltitudeRestriction(ar)
				return wp
			}
			f.nav.Waypoints = []av.Waypoint{
				waypoint("BEFORE", 3, av.MakeAtOrAboveAltitudeRestriction(cruise)),
				waypoint("ENTRY", 30, av.MakeAtAltitudeRestriction(under)),
				waypoint("EXIT", 40, av.MakeAtAltitudeRestriction(under)),
				waypoint("AFTER", 60, av.MakeAtOrAboveAltitudeRestriction(cruise)),
				waypoint("END", 70, av.MakeAtOrBelowAltitudeRestriction(cruise)),
			}
			f.nav.FlightState.Heading = math.TrueToMagnetic(90, f.nav.FlightState.MagneticVariation)

			f.AtFix("BEFORE", func(f *FlightTest) { f.AssertAltitudeNear(cruise, 50) })
			f.AtFix("ENTRY", func(f *FlightTest) { f.AssertAltitudeNear(under, 200) })
			f.BetweenFixes("ENTRY", "EXIT", func(f *FlightTest) { f.AssertAltitudeBelow(under + 100) })
			f.AtFix("EXIT", func(f *FlightTest) { f.AssertAltitudeNear(under, 100) })
			f.AtFix("AFTER", func(f *FlightTest) { f.AssertAltitudeAbove(cruise - 100) })
			f.Run()
		})
	}
}

// "Maintain VFR at or below" brings a VFR aircraft above the altitude down
// to it; "altitude your discretion" then lets it go back to its cruise.
func TestMaintainVFRAtOrBelow(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "C172",
		InitialAltitude:  5500,
		InitialSpeed:     110,
	})
	f.rules = av.FlightRulesVFR

	assertUnable(t, f.nav.AltitudeOurDiscretion(), "never assigned")
	intent := f.nav.MaintainVFR(4500, true, f.simTime, 0)
	if v, ok := intent.(speech.VFRIntent); !ok || v.Altitude != 4500 || !v.AtOrBelow {
		t.Fatalf("got %+v, want a readback of maintaining VFR at or below 4,500", intent)
	}
	f.StepUntil("descended to 4,500", func() bool { return f.nav.FlightState.Altitude < 4550 })
	f.Step(60)
	f.AssertAltitudeNear(4500, 50)

	assertNotUnable(t, f.nav.AltitudeOurDiscretion())
	if alt, _, _ := f.nav.TargetAltitude(); alt != 5500 {
		t.Errorf("target altitude %.0f after altitude our discretion, want the cruise altitude, 5500", alt)
	}
}

// TestDescendAtPilotsDiscretion verifies a descent at the pilot's
// discretion with a path to plan to: the aircraft stays level until the 3
// degree path down to the next restriction, 3,000 at LEFER, reaches it,
// follows it, and levels at the assigned altitude above the restriction.
func TestDescendAtPilotsDiscretion(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/a3000/star ROSLY/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		AssignedAltitude: 11000,
		OnSTAR:           true,
	})
	assertNotUnable(t, f.nav.AssignAltitudeAtDiscretion(5000, nil, false, f.simTime, 0))

	f.StepUntil("descended to 5,000", func() bool {
		fs := &f.nav.FlightState
		d, _ := f.nav.routeDistanceToFix("LEFER")
		path := 3000 + d*ftPerNMOnGlideslope
		switch {
		case fs.Altitude < 4950:
			t.Fatalf("descended to %.0f, below the assigned 5,000", fs.Altitude)
		case path > fs.Altitude+300 && fs.AltitudeRate < -100:
			t.Fatalf("descending at %.0f ft, below the path at %.0f", fs.Altitude, path)
		case path < fs.Altitude-1000:
			t.Fatalf("level at %.0f ft, %.0f ft above the path", fs.Altitude, fs.Altitude-path)
		}
		return math.Abs(fs.Altitude-5000) < 50
	})
}

// TestDescendAtPilotsDiscretionAfterReaching verifies "descend now and
// maintain 5,000, pilot's discretion after reaching 9,000": the descent to
// 9,000 starts at once, and the rest waits for the path.
func TestDescendAtPilotsDiscretionAfterReaching(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/a3000/star ROSLY/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		AssignedAltitude: 11000,
		OnSTAR:           true,
	})
	after := float32(9000)
	assertNotUnable(t, f.nav.AssignAltitudeAtDiscretion(5000, &after, false, f.simTime, 0))
	f.StepUntil("reached 9,000", func() bool { return math.Abs(f.nav.FlightState.Altitude-9000) < 50 })
	if d, _ := f.nav.routeDistanceToFix("LEFER"); 3000+d*ftPerNMOnGlideslope < 9000 {
		t.Fatalf("the path to LEFER is already below 9,000 at %.1f nm, which does not test the wait", d)
	}
	f.Step(30)
	if f.nav.FlightState.AltitudeRate < -100 {
		t.Errorf("descending below 9,000 at %.0f ft/min while above the path", f.nav.FlightState.AltitudeRate)
	}

	f.nav.FlightState.Altitude = 6000
	if intent := f.nav.AssignAltitudeAtDiscretion(5000, &after, false, f.simTime, 0); !unable(intent) {
		t.Errorf("discretion after 9,000 from 6,000: got %v, want unable", intent)
	}
}

// TestPilotsDiscretionWithoutPath verifies that a descent at the pilot's
// discretion with nothing to plan to, and a climb, go at a reduced rate.
func TestPilotsDiscretionWithoutPath(t *testing.T) {
	for _, test := range []struct {
		name          string
		from, to, out float32
	}{
		{"descent", 15000, 9000, -discretionRate},
		{"climb", 9000, 15000, discretionRate},
	} {
		t.Run(test.name, func(t *testing.T) {
			// The destination is too far away to plan a descent to.
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "SAJUL DETGY HAUPT",
				DepartureAirport: "KMCO",
				ArrivalAirport:   "KLAX",
				AircraftType:     "A320",
				InitialAltitude:  test.from,
				InitialSpeed:     280,
				AssignedAltitude: test.from,
			})
			assertNotUnable(t, f.nav.AssignAltitudeAtDiscretion(test.to, nil, false, f.simTime, 0))
			f.Step(60)
			if rate := f.nav.FlightState.AltitudeRate; math.Abs(rate-test.out) > 100 {
				t.Errorf("rate %.0f ft/min, want about %.0f", rate, test.out)
			}
		})
	}
}

// discretionFlight returns an aircraft level at 11,000 at 250 knots on a
// STAR whose next restriction, 3,000 at LEFER, is far enough away that a
// descent to 5,000 at the pilot's discretion waits for the path to it.
func discretionFlight(t *testing.T) *FlightTest {
	return NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star HAUPT/star LEFER/a3000/star ROSLY/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     250,
		AssignedAltitude: 11000,
		OnSTAR:           true,
	})
}

// TestPilotsDiscretionClimbLevelsOff verifies that an aircraft stays at the
// altitude it climbed to at the pilot's discretion.
func TestPilotsDiscretionClimbLevelsOff(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KLAX",
		AircraftType:     "A320",
		InitialAltitude:  11000,
		InitialSpeed:     280,
		AssignedAltitude: 11000,
	})
	assertNotUnable(t, f.nav.AssignAltitudeAtDiscretion(15000, nil, false, f.simTime, 0))
	f.StepUntil("climbed to 15,000", func() bool { return f.nav.FlightState.Altitude == 15000 })
	for range 120 {
		f.Step(1)
		if fs := f.nav.FlightState; fs.Altitude != 15000 || fs.AltitudeRate != 0 {
			t.Fatalf("at %.0f, %.0f ft/min after the climb to 15,000", fs.Altitude, fs.AltitudeRate)
		}
	}
}

// TestPilotsDiscretionAfterSpeedChange verifies that a descent at the
// pilot's discretion that waits on a speed change still waits for the path
// once the speed change is done, whether the speed was assigned before the
// descent, with "then", or after it.
func TestPilotsDiscretionAfterSpeedChange(t *testing.T) {
	for _, test := range []struct {
		name   string
		assign func(t *testing.T, f *FlightTest)
	}{
		{"speed then descent", func(t *testing.T, f *FlightTest) {
			f.AssignSpeed(200)
			assertNotUnable(t, f.nav.AssignAltitudeAtDiscretion(5000, nil, true, f.simTime, 0))
		}},
		{"descent then speed", func(t *testing.T, f *FlightTest) {
			assertNotUnable(t, f.nav.AssignAltitudeAtDiscretion(5000, nil, false, f.simTime, 0))
			f.AssignSpeed(200)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := discretionFlight(t)
			test.assign(t, f)
			if a := f.nav.Altitude.AfterSpeed; a == nil || a.Discretion == nil {
				t.Fatalf("got altitude after speed %+v, want one at the pilot's discretion", a)
			}
			f.StepUntil("slowed to 200 and took the altitude", func() bool {
				return f.nav.Altitude.AfterSpeed == nil && f.nav.Altitude.ActivateAt.IsZero()
			})
			if f.nav.Altitude.Discretion == nil {
				t.Fatalf("the descent after the speed change is not at the pilot's discretion")
			}
			f.Step(30)
			if rate := f.nav.FlightState.AltitudeRate; rate < -100 {
				t.Errorf("descending at %.0f ft/min while above the path", rate)
			}
		})
	}
}

// TestExpediteOverridesPilotsDiscretion verifies that an aircraft waiting
// to descend at the pilot's discretion descends at once when told to
// expedite.
func TestExpediteOverridesPilotsDiscretion(t *testing.T) {
	f := discretionFlight(t)
	assertNotUnable(t, f.nav.AssignAltitudeAtDiscretion(5000, nil, false, f.simTime, 0))
	f.StepUntil("took the altitude", func() bool { return f.nav.Altitude.ActivateAt.IsZero() })
	assertNotUnable(t, f.nav.ExpediteDescent())
	f.Step(30)
	if f.nav.Altitude.Rate != RateExpedite {
		t.Errorf("rate qualifier %v, want expedite", f.nav.Altitude.Rate)
	}
	f.AssertDescending()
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
