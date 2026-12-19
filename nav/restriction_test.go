// nav/restriction_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

func TestViaExceptionValidation(t *testing.T) {
	for _, test := range []struct {
		name                               string
		climb                              bool
		current, filed, ceiling, exception float32
		refusal                            string
		warn                               bool
	}{
		{name: "climb above filed", climb: true, current: 5000, filed: 8000, ceiling: 39000, exception: 10000,
			refusal: "we're only filed up to 8,000"},
		{name: "climb at filed", climb: true, current: 5000, filed: 8000, ceiling: 39000, exception: 8000},
		{name: "climb above ceiling", climb: true, current: 25000, filed: 35000, ceiling: 39000, exception: 60000,
			refusal: "above our ceiling"},
		{name: "climb at ceiling", climb: true, current: 25000, filed: 39000, ceiling: 39000, exception: 39000},
		{name: "climb at current", climb: true, current: 8000, filed: 35000, ceiling: 39000, exception: 8000},
		{name: "climb 999 below", climb: true, current: 8999, filed: 35000, ceiling: 39000, exception: 8000},
		{name: "climb 1000 below", climb: true, current: 9000, filed: 35000, ceiling: 39000, exception: 8000, warn: true},
		{name: "climb 5000 below", climb: true, current: 13000, filed: 35000, ceiling: 39000, exception: 8000, warn: true},
		{name: "descend above ceiling", current: 25000, filed: 35000, ceiling: 39000, exception: 60000,
			refusal: "above our ceiling"},
		{name: "descend just above ceiling", current: 38000, filed: 39000, ceiling: 39000, exception: 39001,
			refusal: "above our ceiling"},
		{name: "descend at ceiling", current: 39000, filed: 39000, ceiling: 39000, exception: 39000},
		{name: "descend below current", current: 25000, filed: 35000, ceiling: 39000, exception: 24000},
		{name: "descend at current", current: 25000, filed: 35000, ceiling: 39000, exception: 25000},
		{name: "descend 999 above", current: 25001, filed: 35000, ceiling: 39000, exception: 26000},
		{name: "descend 1000 above", current: 25000, filed: 35000, ceiling: 39000, exception: 26000, warn: true},
		{name: "descend 4999 above", current: 25001, filed: 35000, ceiling: 39000, exception: 30000, warn: true},
		{name: "descend 5000 above", current: 25000, filed: 35000, ceiling: 39000, exception: 30000,
			refusal: "we're already at FL250"},
		{name: "descend more than 5000 above", current: 25000, filed: 35000, ceiling: 39000, exception: 31000,
			refusal: "we're already at FL250"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
				DepartureAirport: "KMCO", ArrivalAirport: "KJFK", AircraftType: "A320",
				InitialAltitude: test.current, InitialSpeed: 250, AssignedAltitude: test.current,
			})
			if test.climb {
				f = newDepartureOnSID(t, ArrivalConfig{InitialAltitude: test.current, AssignedAltitude: test.current})
			}
			f.nav.FinalAltitude = test.filed
			f.nav.Perf.Ceiling = test.ceiling
			f.AssignHeading(90, av.TurnClosest)
			sr := av.MakeAtSpeedRestriction(250)
			f.nav.Speed.Assigned = &sr
			before := *f.nav
			var intent speech.CommandIntent
			if test.climb {
				intent = f.nav.ClimbViaSID("", &test.exception, f.simTime, 0)
			} else {
				intent = f.nav.DescendViaSTAR("", &test.exception, nil, f.simTime, 0)
			}
			if test.refusal != "" {
				AssertUnable(t, intent)
				if !reflect.DeepEqual(before, *f.nav) {
					t.Fatal("refused command changed navigation state")
				}
			} else if c := f.nav.Altitude.Cleared; c == nil || c.Altitude != test.exception || c.IsFloor == test.climb {
				t.Fatalf("accepted exception not applied: %+v", f.nav.Altitude)
			}
			rt := speech.RenderIntents([]speech.CommandIntent{intent}, f.nav.Rand)
			rd, err := rt.Render(f.nav.Rand)
			if err != nil {
				t.Fatal(err)
			}
			readback := strings.ToLower(rd.Written)
			if test.refusal != "" && !strings.Contains(readback, strings.ToLower(test.refusal)) {
				t.Errorf("readback %q missing %q", rd.Written, test.refusal)
			}
			if strings.Contains(readback, "currently") != test.warn {
				t.Errorf("unexpected altitude caution in readback %q, want caution: %v", rd.Written, test.warn)
			}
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
// that an aircraft already below the exception climbs back to it. The
// exception never starts a descent before the path to the restrictions
// calls for it: the aircraft plans to cross the last "at or above" fix at
// its altitude, or at the exception if that is higher.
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

	t.Run("HoldsUntilTopOfDescent", func(t *testing.T) {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "ACK/star SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  14000,
			InitialSpeed:     280,
			AssignedAltitude: 14000,
		})
		f.DescendViaSTARExcept(12000)
		f.BeforeFix("SAJUL", func(f *FlightTest) {
			if d, ok := f.nav.routeDistanceToFix("SAJUL"); ok && d > 30 {
				f.AssertAltitudeNear(14000, 10)
			}
		})
		f.AtFix("SAJUL", func(f *FlightTest) { f.AssertAltitudeNear(12000, 100) })
		f.Run()
	})

	// The route is the T75 arrival into KSTL that spawns with "except
	// maintain one four thousand".
	for _, prespawn := range []bool{false, true} {
		t.Run(util.Select(prespawn, "PrespawnPlansToAtOrAboveFix", "PlansToAtOrAboveFix"), func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "VISQA/star CGI/star DLITE/a31000-/star FATSS/star BOOSH/a14000+/star QBALL/star",
				DepartureAirport: "KMCO",
				ArrivalAirport:   "KSTL",
				AircraftType:     "A320",
				InitialAltitude:  31000,
				InitialSpeed:     280,
				AssignedAltitude: 31000,
			})
			f.nav.Prespawn = prespawn
			f.DescendViaSTARExcept(14000)
			f.AtFix("CGI", func(f *FlightTest) { f.AssertAltitudeAbove(20000) })
			f.AtFix("BOOSH", func(f *FlightTest) { f.AssertAltitudeNear(14000, 100) })
			f.AtFix("QBALL", func(f *FlightTest) { f.AssertAltitudeNear(14000, 50) })
			f.Run()
		})
	}

	t.Run("HoldsAtAtOrAboveFix", func(t *testing.T) {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "ACK/star SAJUL/a11000+/star DETGY/star HAUPT/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  11000,
			InitialSpeed:     280,
			AssignedAltitude: 11000,
		})
		f.DescendViaSTARExcept(6000)
		f.BeforeFix("SAJUL", func(f *FlightTest) { f.AssertAltitudeNear(11000, 10) })
		f.AtFix("KJFK", func(f *FlightTest) { f.AssertAltitudeNear(6000, 100) })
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
