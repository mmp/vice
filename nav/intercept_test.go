// nav/intercept_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
)

// TestInterceptCourseFinalOverFeeder checks that a vector toward the final
// joins the final, even though it crosses a feeder on the way there: from
// southeast of SIDBY, heading 345 meets the SIDBY feeder 9 nm out and the
// final 7 nm out.
func TestInterceptCourseFinalOverFeeder(t *testing.T) {
	n := interceptTestNav([2]float32{3, -18}, 345, twoWayVisualApproach())
	n.Perf.Category.CWT = "F"

	course, ok := n.selectInterceptCourse(stdWx(n))
	if !ok {
		t.Fatal("expected a course")
	}
	if !course.Final {
		t.Errorf("joined the leg from %s, want the final", course.Route[course.Index].Fix)
	}
}

// TestInterceptCourseTurnThroughCourseFarOff checks that a turn passing
// through the final's heading 7 nm from the final doesn't count as rolling
// out on it there: the aircraft joins the final where its heading after
// the turn meets it.
func TestInterceptCourseTurnThroughCourseFarOff(t *testing.T) {
	n := interceptTestNav([2]float32{7, -18}, 330, twoWayVisualApproach())
	n.FlightState.Heading = 60
	n.Perf.Category.CWT = "F"

	course, ok := n.selectInterceptCourse(stdWx(n))
	if !ok || !course.Final {
		t.Fatalf("course = %+v, found %v; want the final", course, ok)
	}
	if join := math.LL2NM(course.Join, 60); join[1] < -8 {
		t.Errorf("joins %.1f nm out; want where heading 330 meets the final, about 4 nm out", -join[1])
	}
}

// TestInterceptCourseFeederWhenFinalTooSteep checks that a heading that
// would meet the final at 60 degrees joins the feeder it crosses at 33
// degrees instead.
func TestInterceptCourseFeederWhenFinalTooSteep(t *testing.T) {
	n := interceptTestNav([2]float32{6, -12}, 300, twoWayVisualApproach())
	n.Perf.Category.CWT = "F"

	course, ok := n.selectInterceptCourse(stdWx(n))
	if !ok {
		t.Fatal("expected a course")
	}
	if course.Final || course.Route[course.Index].Fix != "SIDBY" {
		t.Errorf("course = %+v, want the SIDBY feeder", course)
	}
}

// TestInterceptCourseStabilizedFinal checks that a jet is not joined to a
// final 2 nm from the threshold, where a small aircraft is.
func TestInterceptCourseStabilizedFinal(t *testing.T) {
	for cwt, want := range map[string]bool{"F": false, "I": true} {
		n := interceptTestNav([2]float32{4, -9}, 330, twoWayVisualApproach())
		n.Perf.Category.CWT = cwt
		course, ok := n.selectInterceptCourse(stdWx(n))
		if ok != want {
			t.Errorf("CWT %s: course found = %v, want %v", cwt, ok, want)
		}
		if ok && !course.Final {
			t.Errorf("CWT %s: course = %+v, want the final", cwt, course)
		}
	}
}

// TestInterceptCourseRejectsDetour checks that a leg that would carry the
// aircraft well beyond its straight-line distance to the threshold isn't
// joined: 4 nm from the threshold, heading 225 meets the base leg of a
// dogleg approach that then runs 18 nm around to the runway.
func TestInterceptCourseRejectsDetour(t *testing.T) {
	nmPerLong := float32(60)
	ap := &av.Approach{
		Id:        "_VIS36",
		Type:      av.VisualApproach,
		Runway:    "36",
		Threshold: math.NM2LL([2]float32{0, 0}, nmPerLong),
		Waypoints: []av.WaypointArray{{
			{Fix: "BASE0", Location: math.NM2LL([2]float32{3, -12}, nmPerLong)},
			{Fix: "BASE1", Location: math.NM2LL([2]float32{-6, -12}, nmPerLong)},
			{Fix: "DOGLEG0", Location: math.NM2LL([2]float32{-6, -6}, nmPerLong)},
			{Fix: "DOGLEG1", Location: math.NM2LL([2]float32{0, -6}, nmPerLong)},
			{Fix: "RW36", Location: math.NM2LL([2]float32{0, 0}, nmPerLong)},
		}},
	}
	n := interceptTestNav([2]float32{3, -3}, 225, ap)
	n.Perf.Category.CWT = "F"

	if course, ok := n.selectInterceptCourse(stdWx(n)); ok {
		t.Errorf("course = %+v, want none", course)
	}
}

// TestInterceptCourseJFK13L is a regression test for the VIV3852 case:
// aircraft south of BUZON-TELEX, heading 040°, cleared for the JFK 13L
// visual. The two reference routes (northern: BUZON-TELEX-CAXUN; southern:
// ASALT-CNRSE-LEISA-SILJY-ROBJE) both end at RW13L. The aircraft's heading
// crosses BUZON-TELEX about 9 nm from the threshold, which is where it
// joins rather than on a synthesized 3 nm final that visually looked like
// joining the southern reference.
// TestSelectVisualApproachRouteJFK13L is a regression test for the VIV3852
// case: aircraft south of BUZON-TELEX, heading 040°, cleared for the JFK
// 13L visual. The two reference routes (northern: BUZON-TELEX-CAXUN; southern:
// ASALT-CNRSE-LEISA-SILJY-ROBJE) both end at RW13L. The aircraft's heading
// crosses BUZON-TELEX with distanceToThreshold ~9 nm — previously rejected
// by a `> 8` cap, falling through to a synthesized 3-NM final that visually
// looked like joining the southern reference. The fix is selecting the
// northern intercept.
func TestInterceptCourseJFK13L(t *testing.T) {
	faa, ok := db.DB.Airports["KJFK"]
	if !ok {
		t.Fatal("KJFK not in aviation DB")
	}
	nmPerLong := math.NMPerLongitudeAt(faa.Location)
	magVar, err := db.DB.MagneticGrid.Lookup(faa.Location)
	if err != nil {
		t.Fatalf("magnetic grid lookup: %v", err)
	}

	northern := parseRoute(t, "BUZON/a2900/iaf TELEX/a2100+/if CAXUN/a1500+/faf", magVar)
	southern := parseRoute(t, "ASALT/if/a3000/s210 CNRSE/a2000+/faf LEISA/a1246+ SILJY/a835+ ROBJE/a450+", magVar)
	rwy, ok := av.LookupRunway(db.Lookups{}, "KJFK", "13L")
	if !ok {
		t.Fatal("KJFK 13L not found")
	}
	thresholdWP := av.Waypoint{Fix: "RW13L", Location: rwy.Threshold}
	northern = append(northern, thresholdWP)
	southern = append(southern, thresholdWP)

	ref := &av.Approach{
		Id:        "_VIS13L",
		Type:      av.VisualApproach,
		Runway:    "13L",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{southern, northern},
	}

	// Aircraft south of BUZON-TELEX line, roughly between BUZON and TELEX,
	// heading 040° toward the segment. Position is in NM offsets from BUZON.
	var buzon math.Point2LL
	for _, wp := range northern {
		if wp.Fix == "BUZON" {
			buzon = wp.Location
		}
	}
	bNM := math.LL2NM(buzon, nmPerLong)
	n := interceptTestNav([2]float32{}, 40, ref)
	n.FlightState.Position = math.NM2LL([2]float32{bNM[0] + 1.76, bNM[1] - 0.69}, nmPerLong)
	n.FlightState.NmPerLongitude = nmPerLong
	n.FlightState.MagneticVariation = magVar
	n.Perf.Category.CWT = "F" // commercial jet (A320)

	course, ok := n.selectInterceptCourse(stdWx(n))
	if !ok {
		t.Fatal("expected a course")
	}
	if course.Final || course.Route[0].Fix != "BUZON" || course.Index != 0 {
		t.Errorf("course = %+v, want the BUZON-TELEX leg of the northern reference", course)
	}
}

// TestRNAVApproachViaHeading verifies that an aircraft on a heading can
// intercept the T-leg of an RNAV approach (BLINZ→DEBYE) and descend
// when cleared.
func TestRNAVApproachViaHeading(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "N040.55.22.265,W073.32.11.726",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KFRG",
		AircraftType:     "A320",
		InitialAltitude:  2500,
		InitialSpeed:     180,
		InitialHeading:   120,
	})
	f.ExpectApproach("R19")
	f.ClearedApproach("R19")

	f.AtFix("MOIRE", func(f *FlightTest) {
		f.AssertAltitudeNear(1500, 200)
	})
	f.Run()
}

// TestRNAVInterceptNoDescent verifies that an aircraft given an intercept
// command (without approach clearance) tracks the lateral course but does
// not descend.
func TestRNAVInterceptNoDescent(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "N040.55.22.265,W073.32.11.726",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KFRG",
		AircraftType:     "A320",
		InitialAltitude:  2500,
		InitialSpeed:     180,
		InitialHeading:   120,
	})
	f.ExpectApproach("R19")
	f.InterceptApproach()

	f.AtFix("MOIRE", func(f *FlightTest) {
		f.AssertAltitudeNear(2500, 50)
	})
	f.Run()
}

// TestLocalizerFlythroughSteepIntercept verifies that an aircraft on a
// heading that creates a >45° intercept angle is detected as an overshoot
// after it flies through the localizer, and requests vectors (since the
// heading is too far from the approach course for recovery).
func TestLocalizerFlythroughSteepIntercept(t *testing.T) {
	// Position 10nm out, 2nm right of outbound
	// Aircraft heading 280° (~56° intercept)
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(10, -2)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   280,
	})
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	// After the aircraft crosses through the localizer, overshoot detection
	// fires. The heading check should fail → request vectors.
	f.AfterTicks(300, func(f *FlightTest) {
		if f.nav.Approach.InterceptState != NotIntercepting {
			t.Errorf("expected NotIntercepting, got %d", f.nav.Approach.InterceptState)
		}
		if !f.nav.Requests.Vectors {
			t.Errorf("expected Requests.Vectors to be set")
		}
	})

	f.Run()
}

// TestOvershootPreservesSpeed verifies that after the pilot announces an
// overshoot and requests vectors, the aircraft holds its current IAS rather
// than accelerating to the default 250 below 10k.
func TestOvershootPreservesSpeed(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(10, -2)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   280,
	})
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	f.AfterTicks(300, func(f *FlightTest) {
		if !f.nav.Approach.Abandoned {
			t.Errorf("expected Approach.Abandoned to be set after overshoot")
		}
		if f.nav.FlightState.IAS > 200 {
			t.Errorf("IAS %.0f: expected speed to be held near 180 after overshoot, not climbing toward 250",
				f.nav.FlightState.IAS)
		}
	})

	f.Run()
}

// TestLocalizerFlythroughLateTurn verifies that an aircraft with a
// reasonable intercept angle (~24°) but positioned very close to the
// localizer (0.3nm) overshoots because it crosses through before or
// during the turn, and then recovers
func TestLocalizerFlythroughLateTurn(t *testing.T) {
	// Position 8nm out, only 0.3nm left of outbound (NW side).
	// Heading 200° (~24° intercept) crosses through quickly.
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(8, 0.3)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   250,
	})
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	// The aircraft overshoots but recovery criteria are met:
	// heading ~24° < 45°, well within capture cone at ~10nm from antenna,
	// well before FAF. Should eventually establish on the localizer.
	for tick := 200; tick <= 800; tick += 50 {
		f.AfterTicks(tick, func(f *FlightTest) {
			if f.nav.Approach.InterceptState == OnApproachCourse {
				f.AssertOnFinalApproachCourse(0.05)
			}
		})
	}

	// By ZALPO the aircraft should have recovered and be on the approach.
	f.AtFix("ZALPO", func(f *FlightTest) {
		if f.nav.Approach.InterceptState != OnApproachCourse {
			t.Errorf("expected OnApproachCourse after recovery, got %d", f.nav.Approach.InterceptState)
		}
		if f.nav.Requests.Vectors {
			t.Errorf("RequestVectors should not be set after successful recovery")
		}
	})

	f.Run()
}

// TestLocalizerNearlyParallelCaptures covers an aircraft vectored within the
// capture tolerance of the localizer on a heading a couple of degrees off
// it: it is established at once rather than left to drift onto the course.
func TestLocalizerNearlyParallelCaptures(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	// Right of the outbound course, so a turn right toward it converges.
	hdg := math.TrueToMagnetic(math.OffsetHeading(apg.RunwayHeading, 2), apg.MagneticVariation)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        apg.ThresholdOffset(10, 0.15).DMSString(),
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   float32(hdg),
	})
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	f.Step(5)
	if f.nav.Approach.InterceptState != OnApproachCourse {
		t.Errorf("intercept state %d after 5 s, want established on the localizer", f.nav.Approach.InterceptState)
	}
}

// TestLocalizerOvershootRecovery verifies that after an overshoot, the
// recovery does not oscillate back and forth across the localizer. The
// aircraft is placed 0.5nm NW of the localizer with a ~24° intercept;
// it overshoots, receives a recovery heading, and the shouldTurnToIntercept
// mid-turn check switches it to the runway heading before re-crossing,
// resulting in a smooth capture with at most 2 centerline crossings.
func TestLocalizerOvershootRecovery(t *testing.T) {
	// Position 10nm out, 0.5nm left of outbound (NW side).
	// Heading 200° (~24° intercept) crosses through the localizer,
	// triggering overshoot recovery via handleLocalizerOvershoot.
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(10, -0.5)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   200,
	})
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	var prevSD float32
	crossings := 0

	for tick := 2; tick <= 800; tick++ {
		f.AfterTicks(tick, func(f *FlightTest) {
			sd := f.SignedCenterlineDistance()

			if tick <= 10 || tick%10 == 0 {
				var assignedHdg float32
				if f.nav.Heading.Assigned != nil {
					assignedHdg = float32(*f.nav.Heading.Assigned)
				}
				t.Logf("tick=%d state=%d hdg=%.0f sd=%.3f assignedHdg=%.0f reqVec=%v",
					tick, f.nav.Approach.InterceptState,
					f.nav.FlightState.Heading, sd,
					assignedHdg,
					f.nav.Requests.Vectors)
			}

			// Count centerline crossings to detect oscillation.
			if tick > 5 && prevSD != 0 &&
				math.Sign(sd) != math.Sign(prevSD) &&
				math.Abs(sd) > 0.02 && math.Abs(prevSD) > 0.02 {
				crossings++
				t.Logf("tick=%d centerline crossing #%d: sd %.3f → %.3f",
					tick, crossings, prevSD, sd)
			}
			prevSD = sd
		})
	}

	f.AtFix("ZALPO", func(f *FlightTest) {
		if f.nav.Approach.InterceptState != OnApproachCourse {
			t.Errorf("expected OnApproachCourse by ZALPO, got %d", f.nav.Approach.InterceptState)
		}
		if f.nav.Requests.Vectors {
			t.Errorf("RequestVectors should not be set after successful recovery")
		}
		// One or two crossings are OK (converging to centerline);
		// three or more indicates oscillation.
		if crossings > 2 {
			t.Errorf("oscillation detected: %d centerline crossings (expected ≤ 2)", crossings)
		}
	})

	f.Run()
}

func TestReissuedApproachClearanceDuringLocalizerCapture(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(10, -0.5)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   200,
	})

	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	reissued := false
	for tick := 1; tick <= 300; tick++ {
		f.AfterTicks(tick, func(f *FlightTest) {
			if !reissued && f.nav.Approach.InterceptState == TurningToJoin {
				state := f.nav.Approach.InterceptState
				f.ClearedApproach("I22L")
				if f.nav.Approach.InterceptState != state {
					t.Fatalf("reissued clearance changed intercept state from %d to %d",
						state, f.nav.Approach.InterceptState)
				}
				reissued = true
			}
			if f.nav.Requests.Vectors {
				t.Fatalf("tick %d: RequestVectors unexpectedly set", tick)
			}
		})
	}

	f.AtFix("ZALPO", func(f *FlightTest) {
		if !reissued {
			t.Fatal("approach clearance was never reissued during capture")
		}
		if f.nav.Approach.InterceptState != OnApproachCourse {
			t.Errorf("expected OnApproachCourse by ZALPO, got %d", f.nav.Approach.InterceptState)
		}
	})

	f.Run()
}

// TestLocalizerOvershootNearFAF verifies that an aircraft that overshoots
// the localizer too close to the FAF (within 2nm along the approach course)
// cannot recover and requests vectors instead.
func TestLocalizerOvershootNearFAF(t *testing.T) {
	// Position 1nm outbound from FAF, 0.3nm right of outbound
	// (SE = left of inbound). Too close to FAF for recovery.
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.FAFOffset(1, 0.3)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   200,
	})

	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	// The aircraft is too close to the FAF for recovery → requests vectors.
	f.AfterTicks(100, func(f *FlightTest) {
		if f.nav.Approach.InterceptState != NotIntercepting {
			t.Errorf("expected NotIntercepting, got %d", f.nav.Approach.InterceptState)
		}
		if !f.nav.Requests.Vectors {
			t.Errorf("expected RequestVectors to be set (too close to FAF)")
		}
	})

	f.Run()
}

// TestHeadingAndClearanceWhenOffHeading verifies that issuing a heading
// change together with an approach clearance does not trigger a spurious
// "unable to intercept" when the aircraft is still turning to the newly
// assigned heading. shouldTurnToIntercept must not be evaluated from the
// stale physical heading — it would simulate a fake direct turn from
// the current heading to the localizer and wrongly report a major
// overshoot.
// TestLocalizerRecoveryTurnsTowardTheCourse reproduces a reported IAH ILS 8L
// failure. Vectored onto a shallow intercept from the north of the 088 course
// and cleared in the same transmission, the aircraft turned to a recovery
// heading of 068 -- twenty degrees to the far side of the course -- and flew
// away from the localizer. The recovery side was taken from the heading
// difference, which is backwards for an ordinary converging intercept: at a
// 12 degree intercept from the north the aircraft heads right of the course
// while being left of it.
func TestLocalizerRecoveryTurnsTowardTheCourse(t *testing.T) {
	apg := LookupApproachGeometry(t, "KIAH", "I8L")
	courseMag := math.TrueToMagnetic(apg.RunwayHeading, apg.MagneticVariation)
	// Eight miles out and a third of a mile south of the centerline, on a
	// converging intercept: the mirror of the reported geometry, which had
	// the aircraft north of the course and recovering onto 068.
	pos := apg.ThresholdOffset(8, -0.35)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " KABBY/a4000 KICKM/a3000",
		DepartureAirport: "KIND",
		ArrivalAirport:   "KIAH",
		AircraftType:     "B739",
		InitialAltitude:  3000,
		InitialSpeed:     210,
		InitialHeading:   float32(math.NormalizeHeading(courseMag - 43)),
	})
	f.SetWind(180, 20)
	f.ExpectApproach("I8L")
	f.ClearedApproach("I8L")

	established := 0
	for f.tick < 600 && established == 0 {
		f.tickOnce()

		// Whatever heading the aircraft is given to join on, it has to be on
		// the side of the course that closes on it.
		sd := f.SignedCenterlineDistance()
		if f.nav.Approach.InterceptState == TurningToJoin && f.nav.Heading.Assigned != nil {
			if off := math.HeadingSignedTurn(courseMag, *f.nav.Heading.Assigned); sd*off > 0 {
				t.Fatalf("tick %d: %.2fnm off the centerline, assigned %03d against a %03d course; turning away",
					f.tick, sd, int(*f.nav.Heading.Assigned), int(courseMag))
			}
		}
		if f.nav.Approach.InterceptState == OnApproachCourse {
			established = f.tick
		}
		if f.nav.Requests.Vectors {
			t.Fatalf("tick %d: requested vectors from an ordinary 12 degree intercept", f.tick)
		}
	}
	if established == 0 {
		t.Fatalf("never established; %.2fnm off the centerline after %d seconds",
			f.SignedCenterlineDistance(), f.tick)
	}

	for range 120 {
		f.tickOnce()
		f.AssertOnFinalApproachCourse(0.3)
	}
}

// TestJoinFromHeadingKeepsTurnDirection verifies that an aircraft told to
// turn a given way to a heading and join the localizer from it turns the
// way it was told, even when the turn is 180 degrees, and then joins.
func TestJoinFromHeadingKeepsTurnDirection(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I4R")
	courseMag := math.TrueToMagnetic(apg.RunwayHeading, apg.MagneticVariation)
	// Right of the localizer and flying away from it, so that the right
	// turn to the intercept heading is the one toward the localizer.
	pos := apg.ThresholdOffset(18, -4)
	interceptHdg := math.MagneticHeading(math.Round(float32(math.OffsetHeading(courseMag, -30))))

	for _, tc := range []struct {
		name string
		join func(*FlightTest)
	}{
		{name: "Intercept", join: func(f *FlightTest) { assertNotUnable(t, f.InterceptApproach()) }},
		{name: "Cleared", join: func(f *FlightTest) { f.ClearedApproach("I4R") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        pos.DMSString() + " ROSLY/a3000",
				DepartureAirport: "KMCO",
				ArrivalAirport:   "KJFK",
				AircraftType:     "A320",
				InitialAltitude:  3000,
				InitialSpeed:     210,
				InitialHeading:   float32(math.OppositeHeading(interceptHdg)),
			})
			f.ExpectApproach("I4R")
			f.AssignHeading(int(interceptHdg), av.TurnRight)
			tc.join(f)

			fs := &f.nav.FlightState
			f.StepUntil("rolled out on the intercept heading", func() bool {
				if fs.BankAngle < 0 {
					t.Fatalf("turned left at heading %.0f", fs.Heading)
				}
				return fs.BankAngle == 0 && math.HeadingDifference(fs.Heading, interceptHdg) < 1
			})
			f.StepUntil("established on the localizer", func() bool {
				return f.nav.Approach.InterceptState == OnApproachCourse
			})
		})
	}
}

// TestLocalizerNotClosingRequestsVectors verifies that an aircraft that has
// turned to join but rolls out parallel to the localizer, too far off to
// capture, tells the controller rather than flying alongside it forever.
// Once TurningToJoin has an assigned heading, nothing else reconsiders the
// intercept: the only way out of the state is reaching the course.
func TestLocalizerNotClosingRequestsVectors(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	courseMag := math.TrueToMagnetic(apg.RunwayHeading, apg.MagneticVariation)
	pos := apg.ThresholdOffset(12, -1)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   float32(courseMag),
	})
	f.ExpectApproach("I22L")
	f.AssignHeading(int(courseMag), av.TurnClosest)
	f.ClearedApproach("I22L")

	// Stand the aircraft where a turn that rolled out short leaves it:
	// committed to joining, on the approach course heading, and a mile off
	// the localizer so that it tracks parallel to it.
	hdg := courseMag
	f.nav.Approach.InterceptState = TurningToJoin
	f.nav.Approach.Intercept = InterceptCourse{
		Line:  f.nav.Approach.Assigned.FinalApproachCourseLine(f.nav.FlightState.NmPerLongitude, apg.MagneticVariation),
		Final: true,
	}
	f.nav.Heading = Heading{Assigned: &hdg}
	f.nav.DeferredNavHeading = nil

	for f.tick < 60 && !f.nav.Requests.Vectors {
		f.tickOnce()
	}
	if !f.nav.Requests.Vectors {
		t.Errorf("flew %.2fnm off the localizer for %ds without requesting vectors",
			math.Abs(f.SignedCenterlineDistance()), f.tick)
	}
}

func TestHeadingAndClearanceWhenOffHeading(t *testing.T) {
	// Aircraft 5nm outbound, 0.3nm NW of centerline, flying outbound
	// (~044°) — close to the extended centerline but heading the opposite
	// direction from landing. Controller issues heading 200° (a ~24°
	// intercept angle against the ~224° localizer) together with approach
	// clearance. Before the fix the pilot would immediately reject with
	// "unable to intercept" on the very first tick. The turn itself carries
	// the aircraft nearly 2 nm through the localizer, so once rolled out
	// on 200 it is diverging from the course with no way back onto it, and
	// only then does it ask for vectors.
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(5, -0.3)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   44,
	})

	f.ExpectApproach("I22L")
	f.AssignHeading(200, av.TurnClosest)
	f.ClearedApproach("I22L")

	// RequestVectors must not be set while the aircraft is still turning
	// to 200°; the intercept is evaluated once it is on the heading.
	for f.tick < 300 && math.HeadingDifference(f.nav.FlightState.Heading, 200) > 5 {
		f.tickOnce()
		if f.nav.Requests.Vectors {
			t.Fatalf("tick %d: RequestVectors unexpectedly set (hdg=%.0f)",
				f.tick, f.nav.FlightState.Heading)
		}
	}
	if !f.nav.Approach.Cleared {
		t.Fatal("the clearance was given up during the turn")
	}
	for f.tick < 300 && !f.nav.Requests.Vectors {
		f.tickOnce()
	}
	if !f.nav.Requests.Vectors {
		t.Errorf("rolled out %.2fnm past the localizer and diverging without requesting vectors",
			math.Abs(f.SignedCenterlineDistance()))
	}
}

// TestLocalizerOvershootOutsideOldTwoDegreeConeRecovers verifies that a
// minor overshoot outside the old 2 degree cone is still recoverable. A
// localizer recovery envelope that narrow caused ordinary vectored final
// intercepts to be rejected, which then made the aircraft request vectors
// and drop its approach clearance.
func TestLocalizerOvershootOutsideOldTwoDegreeConeRecovers(t *testing.T) {
	// Position 8nm from threshold, 0.5nm right of outbound (SE = left
	// of inbound). This is outside the old 2° threshold cone but still a
	// normal localizer recovery.
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(8, 0.5)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   200,
	})

	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	for tick := 1; tick <= 300; tick++ {
		f.AfterTicks(tick, func(f *FlightTest) {
			if f.nav.Requests.Vectors {
				t.Fatalf("tick %d: RequestVectors unexpectedly set", tick)
			}
		})
	}

	f.AtFix("ZALPO", func(f *FlightTest) {
		if f.nav.Approach.InterceptState != OnApproachCourse {
			t.Errorf("expected OnApproachCourse after recovery, got %d", f.nav.Approach.InterceptState)
		}
		if f.nav.Requests.Vectors {
			t.Errorf("RequestVectors should not be set after successful recovery")
		}
	})

	f.Run()
}
