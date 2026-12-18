// nav/approach_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"fmt"
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// twoWayVisualApproach returns a visual to runway 36, with the threshold at
// the origin and the final running north, built from two references: a
// straight-in from ARCHI down the final and a feeder from SIDBY that joins
// the final at HEMAN from the southeast.
func twoWayVisualApproach() *av.Approach {
	nmPerLong := float32(60)
	wp := func(fix string, x, y float32) av.Waypoint {
		return av.Waypoint{Fix: fix, Location: math.NM2LL([2]float32{x, y}, nmPerLong)}
	}
	final := av.WaypointArray{wp("HEMAN", 0, -8), wp("FAF36", 0, -5), wp("RW36", 0, 0)}
	return &av.Approach{
		Id:                "_VIS36",
		Type:              av.VisualApproach,
		Runway:            "36",
		Threshold:         math.NM2LL([2]float32{0, 0}, nmPerLong),
		OppositeThreshold: math.NM2LL([2]float32{0, 1}, nmPerLong),
		Waypoints: []av.WaypointArray{
			slices.Concat(av.WaypointArray{wp("ARCHI", 0, -20)}, final.Clone()),
			slices.Concat(av.WaypointArray{wp("SIDBY", 3, -14)}, final.Clone()),
		},
	}
}

func TestChartedVisualClearancePreservesActiveArc(t *testing.T) {
	route := parseRoute(t, "WODDI/a4000+/s210/arc2.1CFXMP WGNRR/a2600+/arc2.1CFXMP TOUDD/a1900+/faf RECTR/a1100+ BRRAD/a730/arc1.3CFXMN FLUDS/a560 ENNEF/a370/arc1.3CFVXW JAIOH/a240", 0)
	for i, wp := range route {
		if wp.Arc() == nil {
			continue
		}
		for _, phase := range []string{"joining", "mid arc", "near endpoint", "pending direct"} {
			t.Run(wp.Fix+"/"+phase, func(t *testing.T) {
				arc := wp.Arc()
				n := Nav{
					Instructions: Instructions{
						Heading:   Heading{Arc: arc, JoiningArc: phase == "joining"},
						Waypoints: route[i+1:].Clone(),
						Approach: Approach{
							AssignedId: "V25R",
							Assigned: &av.Approach{
								Type:      av.ChartedVisualApproach,
								Runway:    "25",
								Waypoints: []av.WaypointArray{route},
							},
						},
					},
					FlightState: FlightState{
						Position:       wp.Location,
						Heading:        arc.InitialHeading,
						NmPerLongitude: math.NMPerLongitudeAt(wp.Location),
						ArrivalAirport: av.Waypoint{Fix: "KSBA"},
					},
				}
				if phase == "mid arc" {
					nmPerLong := n.FlightState.NmPerLongitude
					center := math.LL2NM(arc.Center, nmPerLong)
					mid := math.LL2NM(math.Lerp2f(0.5, wp.Location, route[i+1].Location), nmPerLong)
					radial := math.Normalize2f(math.Sub2f(mid, center))
					n.FlightState.Position = math.NM2LL(math.Add2f(center, math.Scale2f(radial, arc.Radius)), nmPerLong)
				}
				if phase == "near endpoint" {
					n.FlightState.Position = route[i+1].Location
				}
				if phase == "pending direct" {
					n.DeferredNavHeading = &DeferredNavHeading{Waypoints: route[i+1:].Clone()}
				}

				if intent := n.ClearedApproach("V25R", nil, Time{}, 0, false, ""); !n.Approach.Cleared {
					t.Fatalf("clearance failed: %v", intent)
				}
				want := append(util.MapSlice(route[i+1:], func(wp av.Waypoint) string { return wp.Fix }), "KSBA")
				if phase == "pending direct" {
					// The direct, with the approach spliced in, is still
					// waiting on the pilot; the arc is flown until then.
					if !n.hasDeferredRoute() {
						t.Fatal("pending direct did not stay pending")
					}
					fixes := util.MapSlice(n.DeferredNavHeading.Waypoints, func(wp av.Waypoint) string { return wp.Fix })
					if !slices.Equal(fixes, want) {
						t.Errorf("pending route = %v, want %v", fixes, want)
					}
					return
				}
				if n.Heading.Arc != arc || n.Heading.JoiningArc != (phase == "joining") {
					t.Errorf("active arc state changed: %+v", n.Heading)
				}
				if fixes := navRouteFixes(&n); !slices.Equal(fixes, want) {
					t.Errorf("route = %v, want %v", fixes, want)
				}
			})
		}
	}
}

// squareChartedVisualApproach returns a charted visual whose track runs
// around a 10 nm square: north from A to B, east to C, south to D and west
// back to A.
func squareChartedVisualApproach() *av.Approach {
	nmPerLong := float32(60)
	return &av.Approach{
		Id:                "V09",
		Type:              av.ChartedVisualApproach,
		Runway:            "09",
		Threshold:         math.NM2LL([2]float32{5, -5}, nmPerLong),
		OppositeThreshold: math.NM2LL([2]float32{6, -5}, nmPerLong),
		Waypoints: []av.WaypointArray{{
			{Fix: "A", Location: math.NM2LL([2]float32{-5, -5}, nmPerLong)},
			{Fix: "B", Location: math.NM2LL([2]float32{-5, 5}, nmPerLong)},
			{Fix: "C", Location: math.NM2LL([2]float32{5, 5}, nmPerLong)},
			{Fix: "D", Location: math.NM2LL([2]float32{5, -5}, nmPerLong)},
		}},
	}
}

// TestChartedVisualInterceptsLegAhead checks that a charted visual cleared on
// a heading leaves the aircraft on the heading to join the leg ahead of it:
// heading 150 from inside the square meets the leg from C to D.
func TestChartedVisualInterceptsLegAhead(t *testing.T) {
	n := interceptTestNav([2]float32{2.5, 4.5}, 150, squareChartedVisualApproach())

	if intent := n.prepareForApproach(false, ""); intent != nil {
		t.Fatalf("unexpected unable intent: %v", intent)
	}
	if n.Approach.InterceptState != InitialHeading {
		t.Fatalf("InterceptState = %d, want InitialHeading", n.Approach.InterceptState)
	}
	course, ok := n.selectInterceptCourse(stdWx(n))
	if !ok {
		t.Fatal("expected a course")
	}
	if course.Route[course.Index].Fix != "C" {
		t.Errorf("course = %+v, want the leg from C", course)
	}
	if fixes := navRouteFixes(n); len(fixes) < 2 || fixes[0] != "intercept" || fixes[1] != "D" {
		t.Errorf("route = %v, want the chart from the join", fixes)
	}
}

// TestChartedVisualInterceptsFromAssignedHeading checks that a charted visual
// cleared to an aircraft that is still turning onto its intercept heading
// joins where the vector takes it rather than where it currently points:
// turning right from 060 to 090 it meets the leg from C to D, which heading
// 060 would have passed above.
func TestChartedVisualInterceptsFromAssignedHeading(t *testing.T) {
	n := interceptTestNav([2]float32{-2.5, 0}, 90, squareChartedVisualApproach())
	n.FlightState.Heading = 60

	if intent := n.prepareForApproach(false, ""); intent != nil {
		t.Fatalf("unexpected unable intent: %v", intent)
	}
	course, ok := n.selectInterceptCourse(stdWx(n))
	if !ok {
		t.Fatal("expected a course")
	}
	if course.Route[course.Index].Fix != "C" {
		t.Errorf("course = %+v, want the leg from C", course)
	}
}

// TestChartedVisualNotOnCourseComesAround checks that a pilot whose heading
// meets none of the chart's legs, and who is pointed at none of its fixes,
// comes around to the chart's final on their own: heading 090 from east of
// the square, past the runway's far end, they get onto a downwind north of
// it and fly in to the threshold at D.
func TestChartedVisualNotOnCourseComesAround(t *testing.T) {
	n := interceptTestNav([2]float32{10, 0}, 90, squareChartedVisualApproach())

	if intent := n.prepareForApproach(false, ""); intent != nil {
		t.Fatalf("unexpected intent: %v", intent)
	}
	fixes := navRouteFixes(n)
	if len(fixes) < 3 || fixes[0] != "_09_DOWNWIND" || fixes[len(fixes)-2] != "D" {
		t.Fatalf("route = %v, want it to start on a downwind and end at D", fixes)
	}
}

// makeTwoFeederChartedVisualNav returns a Nav at pos (in nm) that expects a
// charted visual to runway 09 with two feeder legs, from A1 in the northwest
// and from B1 in the southwest, that merge at J before the final through F to
// the threshold T.
func makeTwoFeederChartedVisualNav(pos [2]float32, hdg math.MagneticHeading) *Nav {
	nmPerLong := float32(60)
	wp := func(fix string, x, y float32) av.Waypoint {
		return av.Waypoint{Fix: fix, Location: math.NM2LL([2]float32{x, y}, nmPerLong)}
	}
	final := av.WaypointArray{wp("J", 0, 0), wp("F", 5, 0), wp("T", 10, 0)}
	return &Nav{
		Instructions: Instructions{
			Approach: Approach{
				AssignedId: "V09",
				Assigned: &av.Approach{
					Type:      av.ChartedVisualApproach,
					Runway:    "09",
					Threshold: wp("T", 10, 0).Location,
					Waypoints: []av.WaypointArray{
						slices.Concat(av.WaypointArray{wp("A1", -5, 5)}, final.Clone()),
						slices.Concat(av.WaypointArray{wp("B1", -5, -5)}, final.Clone()),
					},
				},
			},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: FlightState{
			Position:       math.NM2LL(pos, nmPerLong),
			Heading:        hdg,
			IAS:            210,
			NmPerLongitude: nmPerLong,
			ArrivalAirport: wp("KTEST", 11, 0),
		},
	}
}

// TestChartedVisualInterceptsFeederOnHeading checks that a heading that
// crosses one of a charted visual's feeder legs joins that leg.
func TestChartedVisualInterceptsFeederOnHeading(t *testing.T) {
	hdg := math.MagneticHeading(80)
	n := makeTwoFeederChartedVisualNav([2]float32{-5, -3}, hdg)
	n.Heading = Heading{Assigned: &hdg}

	n.FlightState.IAS = 180
	n.Perf = db.DB.AircraftPerformance["A320"]

	if intent, unable := n.prepareForApproach(false, "").(speech.UnableIntent); unable {
		t.Fatalf("unexpected unable intent: %v", intent)
	}
	if n.Approach.InterceptState != InitialHeading {
		t.Fatalf("InterceptState = %d, want InitialHeading", n.Approach.InterceptState)
	}
	course, ok := n.selectInterceptCourse(stdWx(n))
	if !ok {
		t.Fatal("expected a course")
	}
	if course.Route[0].Fix != "B1" || course.Index != 0 {
		t.Errorf("course = %+v, want the B1-J leg", course)
	}
	want := []string{"J", "F", "T"}
	if fixes := util.MapSlice(course.Route[course.Index+1:], func(wp av.Waypoint) string { return wp.Fix }); !slices.Equal(fixes, want) {
		t.Errorf("route after the join = %v, want %v", fixes, want)
	}
}

// TestChartedVisualJoinsFeederAtNextWaypoint checks that an aircraft whose
// route takes it to the first fix of one of the feeder legs joins there.
func TestChartedVisualJoinsFeederAtNextWaypoint(t *testing.T) {
	n := makeTwoFeederChartedVisualNav([2]float32{-8, -8}, 45)
	b1 := n.Approach.Assigned.Waypoints[1][0]
	n.Waypoints = []av.Waypoint{b1, n.FlightState.ArrivalAirport}

	if intent, unable := n.prepareForApproach(false, "").(speech.UnableIntent); unable {
		t.Fatalf("unexpected unable intent: %v", intent)
	}
	want := []string{"B1", "J", "F", "T", "KTEST"}
	if fixes := navRouteFixes(n); !slices.Equal(fixes, want) {
		t.Fatalf("route = %v, want %v", fixes, want)
	}
}

// TestChartedVisualJoinsFeederItIsPointedAt checks the fallback join when the
// aircraft's heading intercepts none of the legs: it joins the feeder it is
// pointed at, even though it is also pointed close enough to the fix where the
// legs merge for that to be a candidate on the other feeder's route.
func TestChartedVisualJoinsFeederItIsPointedAt(t *testing.T) {
	// B1 is 3° off the nose, J is 22° off, and A1 is 60° off; the heading
	// passes just south of B1, so there is no intercept.
	n := makeTwoFeederChartedVisualNav([2]float32{-8, -6}, 75)

	if intent, unable := n.prepareForApproach(false, "").(speech.UnableIntent); unable {
		t.Fatalf("unexpected unable intent: %v", intent)
	}
	want := []string{"B1", "J", "F", "T", "KTEST"}
	if fixes := navRouteFixes(n); !slices.Equal(fixes, want) {
		t.Fatalf("route = %v, want %v", fixes, want)
	}
}

// TestChartedVisualClearedAtPassedFeederFix checks that the clearance a
// /clearapp route action gives at a feeder's first fix, which the aircraft
// has just crossed, continues along that feeder. Here the feeder is a
// downwind leg flown away from the airport, the last waypoint of the
// aircraft's route, so where the aircraft is headed says nothing about where
// it joins.
func TestChartedVisualClearedAtPassedFeederFix(t *testing.T) {
	nmPerLong := float32(60)
	wp := func(fix string, x, y float32) av.Waypoint {
		return av.Waypoint{Fix: fix, Location: math.NM2LL([2]float32{x, y}, nmPerLong)}
	}
	final := av.WaypointArray{wp("J", 0, 0), wp("F", 5, 0), wp("T", 10, 0)}
	airport := wp("KTEST", 11, 0)
	n := &Nav{
		Instructions: Instructions{
			Waypoints: []av.Waypoint{airport},
			Approach: Approach{
				AssignedId: "V09",
				Assigned: &av.Approach{
					Type:   av.ChartedVisualApproach,
					Runway: "09",
					Waypoints: []av.WaypointArray{
						slices.Concat(av.WaypointArray{wp("A1", -5, 5)}, final.Clone()),
						slices.Concat(av.WaypointArray{wp("D1", 6, -3), wp("D2", 0, -3)}, final.Clone()),
					},
				},
			},
		},
		FlightState: FlightState{
			Position:       math.NM2LL([2]float32{5.7, -3}, nmPerLong),
			Heading:        270,
			NmPerLongitude: nmPerLong,
			ArrivalAirport: airport,
		},
	}

	intent := n.ClearedApproach("", nil, Time{}, 0, false, "D1")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected unable intent: %v", intent)
	}
	want := []string{"D2", "J", "F", "T", "KTEST"}
	if fixes := navRouteFixes(n); !slices.Equal(fixes, want) {
		t.Fatalf("route = %v, want %v", fixes, want)
	}
}

// TestDirectToApproachFixNoDescentWithoutClearance verifies that going
// direct to a fix on the approach does NOT cause descent unless the
// approach has been cleared (regression test for 36b2bd31).
//
// ROSLY is on the I22L approach. When the aircraft's route does not
// include ROSLY, DirectFix finds it via the approach waypoints (source =
// waypointSourceApproach) and sets InterceptState = OnApproachCourse
// without enabling altitude restrictions.
func TestDirectToApproachFixNoDescentWithoutClearance(t *testing.T) {
	// Route does NOT include ROSLY so that DirectFix will find it on the approach.
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000, // hold at 5000
	})

	f.ExpectApproach("I22L")
	// Direct to ROSLY — which is on the I22L approach but not in our route
	f.DirectFix("ROSLY")

	f.AfterTicks(20, func(f *FlightTest) {
		// InterceptState should be OnApproachCourse (tracking laterally)
		if f.nav.Approach.InterceptState != OnApproachCourse {
			t.Errorf("expected OnApproachCourse, got %d", f.nav.Approach.InterceptState)
		}
		// Should NOT be cleared
		if f.nav.Approach.Cleared {
			t.Errorf("approach should not be cleared")
		}
	})

	// After 100 ticks without clearance, altitude should be roughly unchanged
	f.AfterTicks(100, func(f *FlightTest) {
		f.AssertAltitudeNear(5000, 200)
	})

	// Now clear the approach
	f.AfterTicks(101, func(f *FlightTest) {
		f.ClearedApproach("I22L")
	})

	// Give enough time for the descent to start after clearance at tick 101.
	// At tick 200 the aircraft should be descending.
	f.AfterTicks(200, func(f *FlightTest) {
		f.AssertAltitudeBelow(5000)
	})

	f.AtFix("ROSLY", func(f *FlightTest) {
		// After clearance and descent, should be below 5000
	})

	f.Run()
}

// TestCrossingAltitudeWithApproachClearanceFromLevel: a level aircraft told
// "direct ROSLY, cross ROSLY at 4,000, cleared ILS 22L" keeps its altitude
// until it is on a 3 degree path to ROSLY, because the crossing leaves the
// descent to the pilot's discretion.
func TestCrossingAltitudeWithApproachClearanceFromLevel(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  6000,
		InitialSpeed:     210,
		AssignedAltitude: 6000,
		InitialHeading:   180,
	})

	f.ExpectApproach("I22L")
	f.DirectFix("ROSLY")
	ar := av.MakeAtAltitudeRestriction(4000)
	f.nav.CrossFixAt("ROSLY", &ar, nil, f.temp())
	f.ClearedApproach("I22L")

	f.AfterTicks(60, func(f *FlightTest) {
		f.AssertAltitudeNear(6000, 10)
		f.AssertLevelFlight()
	})
	f.BeforeFix("ROSLY", func(f *FlightTest) {
		f.AssertAltitudeAbove(3950)
	})
	f.AtFix("ROSLY", func(f *FlightTest) {
		f.AssertAltitudeNear(4000, 50)
	})

	f.Run()
}

// TestCrossingAltitudeFinishesControllerDescent: "descend and maintain
// 5,000", then "cross ROSLY at 4,000" before the pilot starts down. The
// aircraft finishes the descent to 5,000, levels there, and descends again
// in time to cross ROSLY at 4,000, with or without an approach clearance.
func TestCrossingAltitudeFinishesControllerDescent(t *testing.T) {
	for _, cleared := range []bool{false, true} {
		t.Run(util.Select(cleared, "cleared", "uncleared"), func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "HAUPT/a6000 LEFER/a4000",
				DepartureAirport: "KMCO",
				ArrivalAirport:   "KJFK",
				AircraftType:     "A320",
				InitialAltitude:  7000,
				InitialSpeed:     210,
				AssignedAltitude: 7000,
				InitialHeading:   180,
			})

			f.ExpectApproach("I22L")
			f.DirectFix("ROSLY")
			f.AssignAltitude(5000)
			ar := av.MakeAtAltitudeRestriction(4000)
			f.nav.CrossFixAt("ROSLY", &ar, nil, f.temp())
			if cleared {
				f.ClearedApproach("I22L")
			}

			levelTicks := 0
			f.BeforeFix("ROSLY", func(f *FlightTest) {
				f.AssertAltitudeAbove(3950)
				if fs := f.nav.FlightState; math.Abs(fs.Altitude-5000) < 10 && fs.AltitudeRate == 0 {
					levelTicks++
				}
			})
			f.AtFix("ROSLY", func(f *FlightTest) {
				f.AssertAltitudeNear(4000, 50)
			})
			f.Run()

			if levelTicks < 30 {
				t.Errorf("level at 5,000 for %d s, expected at least 30", levelTicks)
			}
		})
	}
}

// TestAtFixClearedApproach verifies that "at fix, cleared approach"
// activates the approach clearance when the aircraft passes the named fix
// (regression test for 61db003f).
func TestAtFixClearedApproach(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})

	f.ExpectApproach("I22L")
	f.AtFixCleared("ROSLY", "I22L", false)

	// Before ROSLY: approach should NOT be cleared
	f.BeforeFix("ROSLY", func(f *FlightTest) {
		if f.nav.Approach.Cleared {
			t.Errorf("tick %d: approach should not be cleared before ROSLY", f.tick)
		}
	})

	// After ROSLY: the at-fix clearance should have fired
	f.AtFix("ROSLY", func(f *FlightTest) {
		if !f.nav.Approach.Cleared {
			t.Errorf("approach should be cleared after passing ROSLY")
		}
	})

	f.Run()
}

// TestAtFixInterceptFixNotOnApproach verifies that "at FIX intercept the
// localizer" is refused when the fix isn't on the assigned approach: there
// would be nothing to join when the aircraft got there and the failure at
// that point goes unreported.
func TestAtFixInterceptFixNotOnApproach(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "CAMRN/a6000 KRSTL/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectApproach("I22L")
	if intent := f.AtFixIntercept("CAMRN"); intent == nil {
		t.Fatal("AtFixIntercept at a fix not on the approach did not return unable")
	} else if _, ok := intent.(speech.UnableIntent); !ok {
		t.Fatalf("AtFixIntercept returned %+v, want unable", intent)
	}
	if f.nav.Approach.AtFixInterceptFix != "" {
		t.Errorf("AtFixInterceptFix = %q, want \"\"", f.nav.Approach.AtFixInterceptFix)
	}
}

// TestAtFixFixNotInRoute verifies that an aircraft flying its route refuses
// "at FIX" approach instructions for a fix that isn't on that route rather
// than leaving the route to go to the fix.
func TestAtFixFixNotInRoute(t *testing.T) {
	for _, c := range []struct {
		name  string
		issue func(f *FlightTest) speech.CommandIntent
	}{
		{"cleared", func(f *FlightTest) speech.CommandIntent { return f.AtFixCleared("ROSLY", "I22L", false) }},
		{"intercept", func(f *FlightTest) speech.CommandIntent { return f.AtFixIntercept("ROSLY") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        "HAUPT/a6000 LEFER/a4000",
				DepartureAirport: "KMCO",
				ArrivalAirport:   "KJFK",
				AircraftType:     "A320",
				InitialAltitude:  5000,
				InitialSpeed:     210,
				AssignedAltitude: 5000,
			})
			f.ExpectApproach("I22L")

			assertUnable(t, c.issue(f), "not in our route")
			if dh := f.nav.DeferredNavHeading; dh != nil {
				t.Errorf("pending route %v, want the route left alone", waypointFixes(dh.Waypoints))
			}
			if a := f.nav.Approach; a.AtFixInterceptFix != "" || a.AtFixClearedRoute != nil {
				t.Errorf("at-fix instruction armed after unable: intercept %q, cleared route %v",
					a.AtFixInterceptFix, waypointFixes(a.AtFixClearedRoute))
			}
		})
	}
}

// TestAtFixInterceptAfterDirect covers "direct ROSLY, intercept the
// localizer" given to a vectored aircraft, which speech recognition turns
// into DROSLY AROSLY/I: the pending direct puts ROSLY on the route, so the
// at-fix intercept arms without changing it.
func TestAtFixInterceptAfterDirect(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})
	f.ExpectApproach("I22L")
	f.AssignHeading(180, av.TurnClosest)
	f.Step(10)

	f.DirectFix("ROSLY")
	dh := f.nav.DeferredNavHeading
	assertNotUnable(t, f.AtFixIntercept("ROSLY"))
	if f.nav.DeferredNavHeading != dh {
		t.Error("at-fix intercept replaced the pending direct")
	}

	f.AtFix("ROSLY", func(f *FlightTest) {
		if f.nav.Approach.InterceptState != OnApproachCourse {
			t.Errorf("InterceptState = %d, want OnApproachCourse", f.nav.Approach.InterceptState)
		}
		if len(f.nav.Waypoints) == 0 || f.nav.Waypoints[0].Fix != "ZALPO" {
			t.Errorf("next waypoint = %v, want ZALPO", navRouteFixes(f.nav))
		}
	})
	f.Run()
}

// localizerInterceptFlight returns an aircraft expecting the KJFK ILS 22L
// that is flying heading hdg from dist nm out along the final approach
// course, offset lateral nm from it, at 3000. route follows its starting
// point in its route.
func localizerInterceptFlight(t *testing.T, dist, lateral float32, hdg int, route string) *FlightTest {
	t.Helper()
	pos := LookupApproachGeometry(t, "KJFK", "I22L").ThresholdOffset(dist, lateral)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " " + route,
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   float32(hdg),
		AssignedAltitude: 3000,
	})
	f.AssignHeading(hdg, av.TurnClosest)
	f.Step(10)
	f.ExpectApproach("I22L")
	return f
}

// TestAtFixOnHeading verifies that an aircraft on a heading refuses "at FIX"
// approach instructions that don't apply to it and stays on the heading,
// whether or not the fix is on its route. An aircraft that was intercepting
// goes on to join the localizer.
func TestAtFixOnHeading(t *testing.T) {
	cleared := func(f *FlightTest) speech.CommandIntent { return f.AtFixCleared("ROSLY", "I22L", false) }
	intercept := func(f *FlightTest) speech.CommandIntent { return f.AtFixIntercept("ROSLY") }
	interceptApproach := func(f *FlightTest) speech.CommandIntent { return f.InterceptApproach() }
	clearApproach := func(f *FlightTest) speech.CommandIntent {
		return f.nav.ClearedApproach("I22L", nil, f.simTime, 0, false, "")
	}

	for _, c := range []struct {
		name  string
		setup func(f *FlightTest) speech.CommandIntent
		issue func(f *FlightTest) speech.CommandIntent
		want  string
	}{
		{"heading/cleared", nil, cleared, "on a heading"},
		{"heading/intercept", nil, intercept, "on a heading"},
		{"intercepting/intercept", interceptApproach, intercept, "already intercepting"},
		{"cleared/cleared", clearApproach, cleared, "already cleared"},
		{"cleared/intercept", clearApproach, intercept, "already cleared"},
	} {
		for _, r := range []struct{ name, route string }{
			{"ROSLY on route", "HAUPT/a6000 LEFER/a4000 ROSLY/a3000"},
			{"ROSLY off route", "HAUPT/a6000 LEFER/a4000"},
		} {
			t.Run(c.name+"/"+r.name, func(t *testing.T) {
				f := localizerInterceptFlight(t, 20, -4, 192, r.route)
				if c.setup != nil {
					assertNotUnable(t, c.setup(f))
				}
				state := f.nav.Approach.InterceptState
				f.Step(5)

				assertUnable(t, c.issue(f), c.want)
				if dh := f.nav.DeferredNavHeading; dh != nil {
					t.Errorf("pending route %v, want the aircraft left on its heading", waypointFixes(dh.Waypoints))
				}
				if a := f.nav.Approach; a.AtFixInterceptFix != "" || a.AtFixClearedRoute != nil {
					t.Errorf("at-fix instruction armed after unable: intercept %q, cleared route %v",
						a.AtFixInterceptFix, waypointFixes(a.AtFixClearedRoute))
				}

				if state == NotIntercepting {
					f.Step(60)
					if hdg := f.nav.Heading.Assigned; hdg == nil || *hdg != 192 {
						t.Errorf("assigned heading %v, want 192", hdg)
					}
					return
				}
				f.StepUntil("joined the localizer", func() bool {
					if f.nav.Requests.Vectors {
						t.Fatal("aircraft requested vectors")
					}
					return f.nav.Approach.InterceptState == OnApproachCourse
				})
			})
		}
	}
}

// atFixClearanceMoments are the points in a localizer intercept at which
// the at-fix clearance tests issue the clearance: on the intercept heading,
// and in the turn onto the localizer, once the aircraft's assigned heading
// is the course itself.
var atFixClearanceMoments = []struct {
	name    string
	advance func(f *FlightTest)
}{
	{"intercept heading", func(f *FlightTest) {}},
	{"capture turn", func(f *FlightTest) {
		f.StepUntil("turning to join", func() bool { return f.nav.Approach.InterceptState == TurningToJoin })
	}},
}

// TestAtFixClearedWhileIntercepting covers "fly heading 192, intercept the
// localizer; at ROSLY cleared ILS 22L": the aircraft joins the localizer
// at its altitude and descends only once the clearance takes effect at
// ROSLY.
func TestAtFixClearedWhileIntercepting(t *testing.T) {
	for _, m := range atFixClearanceMoments {
		t.Run(m.name, func(t *testing.T) {
			f := localizerInterceptFlight(t, 20, -4, 192, "HAUPT/a6000 LEFER/a4000")
			assertNotUnable(t, f.InterceptApproach())
			m.advance(f)
			assertNotUnable(t, f.AtFixCleared("ROSLY", "I22L", false))

			f.BeforeFix("ROSLY", func(f *FlightTest) {
				if f.nav.Approach.Cleared {
					t.Fatalf("tick %d: cleared before ROSLY", f.tick)
				}
				if alt := f.nav.FlightState.Altitude; alt < 2950 {
					t.Fatalf("tick %d: descended to %.0f before ROSLY", f.tick, alt)
				}
			})
			f.AtFix("ROSLY", func(f *FlightTest) {
				if !f.nav.Approach.Cleared {
					t.Error("not cleared at ROSLY")
				}
				if len(f.nav.Waypoints) == 0 || f.nav.Waypoints[0].Fix != "ZALPO" {
					t.Errorf("next waypoint = %v, want ZALPO", navRouteFixes(f.nav))
				}
			})
			f.AtFix("ZALPO", func(f *FlightTest) {
				f.AssertAltitudeBelow(2500)
			})
			f.Run()
		})
	}
}

// TestAtFixClearedBehindIntercept verifies that an aircraft intercepting
// from a heading refuses "at FIX cleared" for a fix it will already be past
// when it joins the localizer, and accepts it for one ahead of the join.
func TestAtFixClearedBehindIntercept(t *testing.T) {
	for _, m := range atFixClearanceMoments {
		t.Run(m.name, func(t *testing.T) {
			f := localizerInterceptFlight(t, 16, -4, 192, "HAUPT/a6000 LEFER/a4000")
			assertNotUnable(t, f.InterceptApproach())
			m.advance(f)

			assertUnable(t, f.AtFixCleared("ROSLY", "I22L", false), "won't cross")
			if f.nav.Approach.AtFixClearedRoute != nil {
				t.Errorf("at-fix clearance armed after unable: %v", waypointFixes(f.nav.Approach.AtFixClearedRoute))
			}
			assertNotUnable(t, f.AtFixCleared("ZALPO", "I22L", false))
		})
	}
}

func TestAtFixInterceptSkipsRouteHeadingAtApproachFix(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "ERNEI/a7000-8000 GOSHI/a6000/s210/h035",
		DepartureAirport: "KDCA",
		ArrivalAirport:   "KBOS",
		AircraftType:     "B738",
		InitialAltitude:  6000,
		InitialSpeed:     210,
		AssignedAltitude: 6000,
	})
	f.SetWind(360, 27)
	f.ExpectApproach("I4R")
	f.AtFixIntercept("GOSHI")

	f.AtFix("GOSHI", func(f *FlightTest) {
		if f.nav.Heading.Assigned != nil {
			t.Fatalf("at-fix intercept left aircraft on heading %03.0f, want LNAV", *f.nav.Heading.Assigned)
		}
		if f.nav.Approach.InterceptState != OnApproachCourse {
			t.Fatalf("InterceptState = %d, want OnApproachCourse", f.nav.Approach.InterceptState)
		}
		if len(f.nav.Waypoints) == 0 || f.nav.Waypoints[0].Fix != "WINNI" {
			t.Fatalf("next waypoint = %v, want WINNI", f.nav.Waypoints)
		}
	})

	f.Run()
}

// TestApproachWindCorrectionOnLocalizer verifies that an aircraft tracks
// the extended centerline closely despite crosswind. The bug (216f11fa)
// caused the aircraft to drift off the localizer because TurningToJoin
// flew the raw runway heading without crabbing into the wind.
func TestApproachWindCorrectionOnLocalizer(t *testing.T) {
	// Position northwest of the localizer (left of outbound course).
	// The westerly wind pushes the aircraft east toward the centerline.
	apg := LookupApproachGeometry(t, "KJFK", "I22L")
	pos := apg.ThresholdOffset(12, -3)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  3000,
		InitialSpeed:     180,
		InitialHeading:   180,
	})

	// Strong crosswind from the west — 40kt creates a crab angle (~11°)
	// that exceeds the old heading tolerance of 10° in shouldTurnToIntercept.
	f.SetWind(270, 40)
	f.ExpectApproach("I22L")
	f.ClearedApproach("I22L")

	// Once established on the approach (OnApproachCourse), the aircraft
	// should stay within 0.1nm of the extended centerline despite
	// the crosswind. Without the wind correction fix, it drifts to
	// ~1.9nm before slowly oscillating back.
	for tick := 200; tick <= 800; tick += 10 {
		f.AfterTicks(tick, func(f *FlightTest) {
			if f.nav.Approach.InterceptState == OnApproachCourse {
				f.AssertOnFinalApproachCourse(0.1)
			}
		})
	}

	f.Run()
}

// TestDirectFixRevokesApproachClearance verifies that giving a "direct fix"
// to an aircraft that has been cleared for an approach implicitly revokes
// the approach clearance: the aircraft continues to fly the approach
// waypoints laterally but does not descend via approach altitude
// restrictions.
func TestDirectFixRevokesApproachClearance(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	// This sequence must run after the first tick so the random state
	// and deferred-heading timing match the intended scenario.
	f.AfterTicks(1, func(f *FlightTest) {
		f.ExpectApproach("I22L")
		// 1. Direct to ROSLY (on the I22L approach)
		f.DirectFix("ROSLY")
		// 2. Clear the approach
		f.ClearedApproach("I22L")
		// 3. Direct to ROSLY again — revokes the approach clearance
		f.DirectFix("ROSLY")
	})

	// InterceptState should be NotIntercepting (approach revoked)
	f.AfterTicks(20, func(f *FlightTest) {
		if f.nav.Approach.InterceptState != NotIntercepting {
			t.Errorf("expected NotIntercepting after second direct fix, got %d",
				f.nav.Approach.InterceptState)
		}
	})

	// Altitude should remain near 5000 — no approach descent
	f.AfterTicks(150, func(f *FlightTest) {
		f.AssertAltitudeNear(5000, 200)
	})

	f.Run()
}

// TestUnclearedApproachRestrictionsIgnored verifies that an approach's
// altitude and speed restrictions apply only once the aircraft is cleared
// for the approach, where a STAR's apply as the aircraft flies it.
func TestUnclearedApproachRestrictionsIgnored(t *testing.T) {
	newFlight := func(t *testing.T, procedure string) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "HAUPT LEFER/a4000/s200/" + procedure + " ROSLY/a3000/" + procedure,
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  7000,
			InitialSpeed:     250,
		})
	}

	t.Run("STAR", func(t *testing.T) {
		f := newFlight(t, "star")
		f.AtFix("LEFER", func(f *FlightTest) {
			f.AssertAltitudeBelow(5000)
			f.AssertSpeedBelow(215)
		})
		f.AtFix("ROSLY", func(f *FlightTest) {
			f.AssertAltitudeNear(3000, 100)
			f.AssertSpeedBelow(205)
		})
		f.Run()
	})

	t.Run("UnclearedApproach", func(t *testing.T) {
		f := newFlight(t, "appr")
		f.AtFix("LEFER", func(f *FlightTest) {
			f.AssertAltitudeNear(7000, 50)
			f.AssertSpeedAbove(240)
			if f.nav.Altitude.Restriction != nil || f.nav.Speed.Restriction != nil {
				t.Errorf("expected no restrictions carried from LEFER, got altitude %v speed %v",
					f.nav.Altitude.Restriction, f.nav.Speed.Restriction)
			}
		})
		f.AtFix("ROSLY", func(f *FlightTest) { f.AssertAltitudeNear(7000, 50) })
		f.Run()
	})

	t.Run("SyntheticSpeedCrossing", func(t *testing.T) {
		f := newFlight(t, "appr")
		fix := f.nav.Waypoints[1]
		hdg := math.TrueToMagnetic(
			math.Heading2LL(fix.Location, f.nav.FlightState.Position),
			f.nav.FlightState.MagneticVariation)
		dir, err := math.ParseCardinalOrdinalDirection(math.ShortCompass(hdg))
		if err != nil {
			t.Fatal(err)
		}
		sr := av.MakeAtSpeedRestriction(210)
		intent := f.nav.CrossDistanceFromFixAt("LEFER", 2, dir, nil, &sr, f.temp())
		if _, ok := intent.(speech.UnableIntent); ok {
			t.Fatalf("unexpected unable: %v", intent)
		}
		wp := f.nav.Waypoints[1]
		if !wp.SyntheticCrossing() || !wp.OnApproach() {
			t.Fatalf("expected a synthetic approach crossing, got %v", wp)
		}
		f.AtFix(wp.Fix, func(f *FlightTest) {
			f.AssertSpeedNear(210, 5)
			if r := f.nav.Speed.Restriction; r == nil || *r != sr {
				t.Errorf("expected crossing speed to remain in effect, got %v", r)
			}
		})
		f.AtFix("LEFER", func(f *FlightTest) {
			f.AssertSpeedNear(210, 5)
			f.AssertAltitudeNear(7000, 50)
		})
		f.Run()
	})

	// Cancelling the clearance leaves the aircraft on the approach's
	// waypoints, no longer intercepting.
	t.Run("CancelledClearance", func(t *testing.T) {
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
		f.nav.CancelApproachClearance()
		f.AtFix("ZALPO", func(f *FlightTest) { f.AssertAltitudeNear(7000, 50) })
		f.Run()
	})
}

// TestClearedApproachAfterVectorEstablishmentSkipsProcedureTurn is a
// regression test for a bug where an aircraft vectored to intercept an ILS,
// allowed to establish on the localizer, and only then cleared for the
// approach (without "straight in") would fly the procedure turn at the next
// fix ahead on the route even though it was already established via
// vectors. The clearance's own setup logic couldn't tell that apart from a
// cold "cleared direct to an approach fix," which should fly the PT.
func TestClearedApproachAfterVectorEstablishmentSkipsProcedureTurn(t *testing.T) {
	// KFLL's ILS 28R has FUZYY 12.4nm from the threshold, with a procedure
	// turn defined on one of the transitions through it. Positioning well
	// outside that and vectoring to intercept leaves FUZYY ahead of the
	// aircraft once it establishes on the localizer.
	apg := LookupApproachGeometry(t, "KFLL", "I28R")
	pos := apg.ThresholdOffset(20, -5)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString(),
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KFLL",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		InitialHeading:   250,
	})
	f.ExpectApproach("I28R")
	f.InterceptApproach()

	cleared := false
	for tick := 30; tick <= 1200; tick += 10 {
		tick := tick
		f.AfterTicks(tick, func(f *FlightTest) {
			if cleared || f.nav.Approach.InterceptState != OnApproachCourse {
				return
			}
			cleared = true
			if !f.nav.Approach.NoPT {
				t.Errorf("expected NoPT once established on the localizer via vectors, before clearance")
			}
			if intent := f.nav.ClearedApproach("I28R", nil, f.simTime, 0, false, ""); intent == nil {
				t.Fatal("no intent from the approach clearance")
			}
			if !f.nav.Approach.Cleared {
				t.Error("not cleared for the approach")
			}
			if !f.nav.Approach.NoPT {
				t.Error("NoPT should still be set: the aircraft was already established via vectors, " +
					"so no procedure turn should be flown despite the clearance omitting straight-in")
			}
			if len(f.nav.Heading.Maneuvers) != 0 {
				t.Errorf("expected no procedure turn maneuvers to be synthesized, got %+v", f.nav.Heading.Maneuvers)
			}
		})
	}

	f.AfterTicks(1200, func(f *FlightTest) {
		if !cleared {
			t.Fatal("aircraft never established on the localizer (InterceptState never reached OnApproachCourse)")
		}
	})

	f.Run()

	if !cleared {
		t.Fatal("aircraft never established on the localizer (InterceptState never reached OnApproachCourse)")
	}
}

// TestClearedApproachDirectToFixStillFliesProcedureTurn checks the case
// adjacent to TestClearedApproachAfterVectorEstablishmentSkipsProcedureTurn:
// an aircraft sent direct to an approach fix that has a procedure turn,
// then cleared for the approach without "straight in", should still fly
// the procedure turn, exactly as a cold "cleared direct to an approach fix"
// would. InterceptState reads OnApproachCourse here too (DirectFix uses it
// to gate altitude before clearance), but NoPT must not be forced true.
func TestClearedApproachDirectToFixStillFliesProcedureTurn(t *testing.T) {
	apg := LookupApproachGeometry(t, "KFLL", "I28R")
	pos := apg.ThresholdOffset(40, 0)

	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString(),
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KFLL",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
	})
	f.ExpectApproach("I28R")
	f.DirectFix("FUZYY")

	if f.nav.Approach.InterceptState != OnApproachCourse {
		t.Fatalf("expected InterceptState OnApproachCourse after DirectFix to an approach fix, got %d",
			f.nav.Approach.InterceptState)
	}
	if f.nav.Approach.NoPT {
		t.Error("NoPT should not be set yet: not cleared, and FUZYY has a procedure turn")
	}

	if intent := f.nav.ClearedApproach("I28R", nil, f.simTime, 0, false, ""); intent == nil {
		t.Fatal("no intent from the approach clearance")
	}
	if !f.nav.Approach.Cleared {
		t.Error("not cleared for the approach")
	}
	if f.nav.Approach.NoPT {
		t.Error("expected the procedure turn to fly: direct to an approach fix, cleared without straight-in")
	}
	if len(f.nav.Heading.Maneuvers) == 0 {
		t.Error("expected a procedure turn maneuver to be synthesized")
	}
}

// TestApproachClearanceCancelsFixSpeeds verifies that an approach clearance
// supersedes the speeds the controller assigned at fixes ahead, as it does
// the aircraft's assigned speed.
func TestApproachClearanceCancelsFixSpeeds(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "DETGY/a7000 HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})

	f.ExpectApproach("I22L")
	crossing := av.MakeAtSpeedRestriction(250)
	f.nav.CrossFixAt("LEFER", nil, &crossing, f.temp())
	after := av.MakeAtSpeedRestriction(230)
	f.nav.AfterFixSpeed("HAUPT", &after)

	f.ClearedApproach("I22L")
	if !f.nav.Approach.Cleared {
		t.Fatal("not cleared for the approach")
	}
	for fix, nfa := range f.nav.FixAssignments {
		if nfa.Arrive.Speed != nil || nfa.Depart.Speed != nil {
			t.Errorf("%s: speed assignment survived the approach clearance: %+v", fix, nfa)
		}
	}

	f.BetweenFixes("LEFER", "ROSLY", func(f *FlightTest) {
		if sr := f.nav.Speed.Assigned; sr != nil {
			t.Fatalf("assigned %v past LEFER after the approach clearance", *sr)
		}
	})
	f.Run()
}

// TestClearedApproachJoinsAtPassedFix verifies that the clearance a /clearapp
// route action asks for joins the approach at the fix the action fired at. The
// sim issues it after nav has already dropped that fix from the route, so on
// an arrival that ends at the fix it is the only thing left tying the route to
// the approach; without it the aircraft flies to the airport at its arrival
// altitude.
func TestClearedApproachJoinsAtPassedFix(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "DETGY/a7000 HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})

	f.ExpectApproach("I22L")

	f.AtFix("ROSLY", func(f *FlightTest) {
		if fixes := routeFixes(f); len(fixes) != 1 || fixes[0] != "KJFK" {
			t.Fatalf("expected only the airport left in the route, got %v", fixes)
		}

		if intent := f.ClearedApproachAtPassedFix("I22L", "ROSLY"); intent == nil {
			t.Fatal("no intent from the approach clearance")
		}
		if !f.nav.Approach.Cleared {
			t.Error("not cleared for the approach")
		}
		if fixes := routeFixes(f); fixes[0] != "ZALPO" {
			t.Errorf("expected the approach to pick up after ROSLY at ZALPO, got %v", fixes)
		}
		if !f.nav.Approach.PassedApproachFix {
			t.Error("crossing ROSLY should count as passing an approach fix")
		}
		if f.nav.Altitude.Restriction != nil {
			t.Errorf("ROSLY's altitude restriction should not survive the clearance: %+v",
				f.nav.Altitude.Restriction)
		}
	})

	// Reaching ZALPO at all means the approach was joined; it is only on the
	// route because the clearance put it there.
	f.AtFix("ZALPO", func(f *FlightTest) {
		f.AssertAltitudeBelow(2900)
	})

	f.Run()
}

// TestClearedApproachFallsBackToRouteFix verifies that a /clearapp fix that
// isn't on the approach leaves the join to the scan over the rest of the
// route, as a controller-issued clearance uses.
func TestClearedApproachFallsBackToRouteFix(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "CAMRN/a13000 DETGY/a7000 HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  13000,
		InitialSpeed:     250,
	})

	f.ExpectApproach("I22L")

	f.AtFix("CAMRN", func(f *FlightTest) {
		if intent := f.ClearedApproachAtPassedFix("I22L", "CAMRN"); intent == nil {
			t.Fatal("no intent from the approach clearance")
		}
		if !f.nav.Approach.Cleared {
			t.Error("not cleared for the approach")
		}
		if fixes := routeFixes(f); fixes[0] != "DETGY" {
			t.Errorf("expected the approach joined at DETGY, got %v", fixes)
		}
		// CAMRN isn't on the approach, so crossing it doesn't license a
		// descent the way an approach fix does.
		if f.nav.Approach.PassedApproachFix {
			t.Error("CAMRN is not an approach fix")
		}
	})

	f.AtFix("ZALPO", func(f *FlightTest) {
		f.AssertAltitudeBelow(2900)
	})

	f.Run()
}

// TestClearApproachAtArrivalEndJoinsILS is the reported case: the KLAX HLYWD1
// arrival ends at SEAVU with /clearapp, and SEAVU is the IAF of the ILS 25L
// transition the aircraft has to pick up there.
func TestClearApproachAtArrivalEndJoinsILS(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "NEILE/a14000+ SEAVU/a12000-14000/s270",
		DepartureAirport: "KSFO",
		ArrivalAirport:   "KLAX",
		AircraftType:     "A320",
		InitialAltitude:  14000,
		InitialSpeed:     270,
		OnSTAR:           true,
	})

	f.ExpectApproach("I25L")

	f.AtFix("SEAVU", func(f *FlightTest) {
		if intent := f.ClearedApproachAtPassedFix("I25L", "SEAVU"); intent == nil {
			t.Fatal("no intent from the approach clearance")
		}
		if !f.nav.Approach.Cleared {
			t.Error("not cleared for the approach")
		}
		if fixes := routeFixes(f); fixes[0] != "KRAIN" {
			t.Errorf("expected the approach to pick up after SEAVU at KRAIN, got %v", fixes)
		}
	})

	f.AtFix("FUELR", func(f *FlightTest) {
		f.AssertAltitudeBelow(12000)
	})

	f.Run()
}

// TestClearApproachBeforeArrivalEndJoinsILS covers the KBWI RAVNN9 shape: the
// arrival's /clearapp is at ZARTZ, an IAF of the ILS 15R, and WEXUM follows it
// as the continuation for an aircraft that wasn't cleared. The clearance joins
// the transition at ZARTZ and WEXUM goes away with the rest of the route.
func TestClearApproachBeforeArrivalEndJoinsILS(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "LURRL HUNNN ZARTZ/a4000/s210 WEXUM/a4000",
		DepartureAirport: "KATL",
		ArrivalAirport:   "KBWI",
		AircraftType:     "A320",
		InitialAltitude:  4000,
		InitialSpeed:     210,
		OnSTAR:           true,
	})

	f.ExpectApproach("I15R")

	f.AtFix("ZARTZ", func(f *FlightTest) {
		if intent := f.ClearedApproachAtPassedFix("I15R", "ZARTZ"); intent == nil {
			t.Fatal("no intent from the approach clearance")
		}
		if !f.nav.Approach.Cleared {
			t.Error("not cleared for the approach")
		}
		fixes := routeFixes(f)
		if fixes[0] != "XPRTO" {
			t.Errorf("expected the approach to pick up after ZARTZ at XPRTO, got %v", fixes)
		}
		if slices.Contains(fixes, "WEXUM") {
			t.Errorf("WEXUM is the not-cleared continuation and should be gone, got %v", fixes)
		}
	})

	// Reaching the FAF means the transition was flown.
	f.AtFix("KEVVN", func(f *FlightTest) {
		f.AssertAltitudeBelow(3000)
	})

	f.Run()
}

// TestInterceptJoinsApproachFixFurtherAlongRoute verifies that "intercept" uses
// the same route scan the approach clearance does: the approach fix doesn't
// have to be the next one on the route, it just has to be on it.
func TestInterceptJoinsApproachFixFurtherAlongRoute(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "CAMRN/a13000 DETGY/a7000 HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  13000,
		InitialSpeed:     250,
	})

	f.ExpectApproach("I22L")

	intent := f.InterceptApproach()
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("intercept refused with CAMRN still ahead of the approach: %+v", intent)
	}

	fixes := routeFixes(f)
	if fixes[0] != "CAMRN" || fixes[1] != "DETGY" {
		t.Errorf("expected the approach spliced in at DETGY, got %v", fixes)
	}
	if !slices.Contains(fixes, "ZALPO") {
		t.Errorf("the approach's own fixes should follow DETGY, got %v", fixes)
	}
}

// TestExpectApproachCarriesRouteActionsOntoApproach covers the runway-waypoint
// splice. The approach's waypoint takes over at the shared fix, so the route's
// own instructions for that fix have to come across with it -- from any of its
// action groups, not just the first -- while the approach keeps saying how the
// fix is flown. The runway waypoints belong to the scenario's arrival and are
// shared by every aircraft flying it, so the merge must not reach into them.
func TestExpectApproachCarriesRouteActionsOntoApproach(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		// Everything after /@a5000- is a second action group, so a splice
		// that only looked at the first would drop all of it.
		Waypoints: "DETGY/a7000 LEFER/a4000/s210/h220/@a5000-/ho/po2B/tc/spspXYZ" +
			"/cpsp/ssspQR/cssp/d3000/clearapp/intercept/nopt",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})

	// A runway transition whose LEFER carries an action of its own, so it
	// already has the Extra that the merge would otherwise write through.
	runwayWaypoints := map[av.RunwayID]av.WaypointArray{
		"22L": parseRoute(t, "LEFER/a3000/s180/flyover/h200 ROSLY/a3000",
			f.nav.FlightState.MagneticVariation),
	}
	before := runwayWaypoints["22L"][:1].Encode()

	f.expectApproachAt(f.makeAirport(), "I22L", runwayWaypoints)

	if after := runwayWaypoints["22L"][:1].Encode(); after != before {
		t.Errorf("the scenario's runway waypoint was modified: before %q, after %q", before, after)
	}

	idx := slices.IndexFunc(f.nav.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "LEFER" })
	if idx == -1 {
		t.Fatalf("LEFER is not in the route: %v", routeFixes(f))
	}
	joined := f.nav.Waypoints[idx]

	var got av.WaypointActions
	for _, group := range joined.ActionGroups() {
		if group.Actions.ClearApproach {
			got.ClearApproach = true
		}
		if group.Actions.HumanHandoff {
			got.HumanHandoff = true
		}
		if group.Actions.TransferComms {
			got.TransferComms = true
		}
		if group.Actions.ClearPrimaryScratchpad {
			got.ClearPrimaryScratchpad = true
		}
		if group.Actions.ClearSecondaryScratchpad {
			got.ClearSecondaryScratchpad = true
		}
		if group.Actions.HandoffController != "" {
			got.HandoffController = group.Actions.HandoffController
		}
		if group.Actions.PointOut != "" {
			got.PointOut = group.Actions.PointOut
		}
		if group.Actions.PrimaryScratchpad != "" {
			got.PrimaryScratchpad = group.Actions.PrimaryScratchpad
		}
		if group.Actions.SecondaryScratchpad != "" {
			got.SecondaryScratchpad = group.Actions.SecondaryScratchpad
		}
		if group.Actions.DescendAltitude != 0 {
			got.DescendAltitude = group.Actions.DescendAltitude
		}
	}

	want := av.WaypointActions{
		HumanHandoff: true, PointOut: "2B", TransferComms: true,
		PrimaryScratchpad: "XYZ", ClearPrimaryScratchpad: true,
		SecondaryScratchpad: "QR", ClearSecondaryScratchpad: true,
		DescendAltitude: 3000, ClearApproach: true,
	}
	if got != want {
		t.Errorf("actions carried onto the approach's LEFER:\n got %+v\nwant %+v", got, want)
	}
	if !joined.HasInterceptApproachAction() {
		t.Error("/intercept did not carry over")
	}
	if !joined.NoPT() {
		t.Error("/nopt did not carry over")
	}

	// The approach says how the fix is flown: its restrictions and flyover
	// stand, and the route's heading does not come along to fight it.
	if ar := joined.AltitudeRestriction(); ar == nil || ar.Range[0] != 3000 {
		t.Errorf("expected the approach's 3000 restriction, got %v", ar)
	}
	if sr := joined.SpeedRestriction(); sr == nil || sr.Range[0] != 180 {
		t.Errorf("expected the approach's 180 kt restriction, got %v", sr)
	}
	if !joined.FlyOver() {
		t.Error("the approach's /flyover was lost")
	}
	if h, ok := joined.HeadingAction(); !ok || h.Heading != 200 {
		t.Errorf("expected the approach's heading 200, got %v (set %v)", h.Heading, ok)
	}
}

// TestClearedApproachCarriesRouteActionsOntoApproach covers the same
// carry-over on the other splice: a controller-issued clearance joins the
// approach at a fix still ahead of the aircraft, replacing the route's
// waypoint there with the approach's. The handoff the route asked for at that
// fix has to survive, or the aircraft is never handed off.
func TestClearedApproachCarriesRouteActionsOntoApproach(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "CAMRN/a13000 DETGY/a7000/ho LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  13000,
		InitialSpeed:     250,
	})

	f.ExpectApproach("I22L")

	f.AtFix("CAMRN", func(f *FlightTest) {
		f.ClearedApproach("I22L")

		if fixes := routeFixes(f); fixes[0] != "DETGY" {
			t.Fatalf("expected the approach joined at DETGY, got %v", fixes)
		}
		if !f.nav.Waypoints[0].HasHumanHandoff() {
			t.Errorf("DETGY's /ho was dropped by the splice: %q",
				f.nav.Waypoints[:1].Encode())
		}
	})

	f.AtFix("ZALPO", func(f *FlightTest) {
		f.AssertAltitudeBelow(2900)
	})

	f.Run()
}

// An offset localizer is flown along its own course rather than the runway's
// extended centerline: KSLC's LDA 35 is 5 degrees off runway 35. Having
// captured the course, the aircraft tracks it to the FAF rather than joining
// the centerline and then turning to the fixes.
func TestOffsetLocalizerFliesItsCourse(t *testing.T) {
	apg := LookupApproachGeometry(t, "KSLC", "X35")
	// 14 nm south of the threshold and 2.5 nm east of the runway centerline,
	// heading 320 to intercept the LDA course from the east.
	pos := apg.ThresholdOffset(14, -2.5)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " PEDLE/a10000 KERNN/a6100",
		DepartureAirport: "KLAS",
		ArrivalAirport:   "KSLC",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     180,
		InitialHeading:   320,
	})
	f.ExpectApproach("X35")
	f.ClearedApproach("X35")

	ap := f.nav.Approach.Assigned
	if ap.Type != av.LDAApproach {
		t.Fatalf("X35 is typed %s, want LDA", ap.Type)
	}
	// Too slight an offset for a turn onto the runway centerline.
	for _, route := range ap.Waypoints {
		if slices.ContainsFunc(route, func(wp av.Waypoint) bool { return wp.Fix == "_35_LOC_TURN" }) {
			t.Errorf("route %s turns onto the centerline, 5 degrees off the localizer", route.Encode())
		}
	}
	nmPerLong := f.nav.FlightState.NmPerLongitude
	lda := ap.FinalApproachCourseLine(nmPerLong, f.nav.FlightState.MagneticVariation)
	if d := math.HeadingDifference(math.Heading2LL(lda[0], lda[1]), ap.RunwayHeading()); d < 4 || d > 6 {
		t.Fatalf("LDA course is %.1f degrees off the runway, expected about 5", d)
	}
	runway := [2]math.Point2LL{ap.Threshold, ap.OppositeThreshold}

	f.StepUntil("captured the LDA course", func() bool { return f.nav.Approach.InterceptState == OnApproachCourse })
	if d := math.Abs(f.nav.signedCourseLineDistance(lda)); d > 0.2 {
		t.Errorf("captured %.2f nm from the LDA course", d)
	}

	// Established, the aircraft tracks the LDA course to the FAF, where it is
	// well off the runway centerline.
	for f.nav.Waypoints[0].Fix == "KERNN" {
		if d := math.Abs(f.nav.signedCourseLineDistance(lda)); d > 0.15 {
			t.Fatalf("%.2f nm from the LDA course at %.1f nm from the threshold", d,
				math.NMDistance2LL(f.nav.FlightState.Position, ap.Threshold))
		}
		f.Step(1)
	}
	if d := math.Abs(f.nav.signedCourseLineDistance(runway)); d < 0.35 {
		t.Errorf("at the FAF the aircraft is %.2f nm from the runway centerline; the LDA course is 0.46 nm off", d)
	}
}

// A localizer back course is flown like any other localizer approach, from a
// vector on either side of the course: KSNA's localizer back course 2L.
func TestBackCourseApproachFromVectors(t *testing.T) {
	apg := LookupApproachGeometry(t, "KSNA", "B2L")
	for _, lateral := range []float32{2.5, -2.5} {
		// 12 nm out, pointed at the course 7 nm out: about a 27 degree intercept.
		pos := apg.ThresholdOffset(12, lateral)
		aim := apg.ThresholdOffset(7, 0)
		hdg := math.TrueToMagnetic(math.Heading2LL(pos, aim), apg.MagneticVariation)
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        pos.DMSString() + " NEWPO WUNAD",
			DepartureAirport: "KSFO",
			ArrivalAirport:   "KSNA",
			AircraftType:     "A320",
			InitialAltitude:  3000,
			InitialSpeed:     180,
			InitialHeading:   float32(hdg),
		})
		f.ExpectApproach("B2L")
		f.ClearedApproach("B2L")

		ap := f.nav.Approach.Assigned
		if ap.Type != av.LocalizerApproach {
			t.Fatalf("B2L is typed %s, want Localizer", ap.Type)
		}
		f.StepUntil("established on the back course", func() bool { return f.nav.Approach.InterceptState == OnApproachCourse })
		f.StepUntil("reached short final", func() bool {
			return f.nav.Waypoints[0].Fix == "_2L_THRESHOLD" && math.NMDistance2LL(f.nav.FlightState.Position, ap.Threshold) < 1
		})
		if alt := f.nav.FlightState.Altitude; alt > 600 {
			t.Errorf("from %.1f nm abeam: %.0f feet a mile from the threshold", lateral, alt)
		}
	}
}

// An aircraft vectored to join its final less than 2nm outside the FAF
// joins it rather than asking for vectors: 7110.65 5-9-1 has controllers
// vector that close in good weather or at the pilot's request. Here a 20
// degree intercept from half a mile off PHNL's LDA 26L meets it 1.6nm
// outside the FAF, HEFTL.
func TestInterceptCloseToFAF(t *testing.T) {
	secil, _ := db.DB.LookupWaypoint("SECIL")
	heftl, _ := db.DB.LookupWaypoint("HEFTL")
	magVar, err := db.DB.MagneticGrid.Lookup(heftl)
	if err != nil {
		t.Fatal(err)
	}
	course := math.Heading2LL(secil, heftl)

	pos := math.Offset2LL(heftl, math.OppositeHeading(course), 3)
	pos = math.Offset2LL(pos, math.OffsetHeading(course, -90), 0.5)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " SECIL HEFTL",
		DepartureAirport: "KLAX",
		ArrivalAirport:   "PHNL",
		AircraftType:     "B738",
		InitialAltitude:  1500,
		InitialSpeed:     180,
		InitialHeading:   float32(math.TrueToMagnetic(math.OffsetHeading(course, 20), magVar)),
	})
	f.ExpectApproach("X26L")
	f.ClearedApproach("X26L")

	f.StepUntil("joined the approach", func() bool {
		if f.nav.Requests.Vectors {
			t.Fatalf("requested vectors %.1fnm from HEFTL", math.NMDistance2LL(f.nav.FlightState.Position, heftl))
		}
		return f.nav.Approach.InterceptState == OnApproachCourse
	})
	if d := math.NMDistance2LL(f.nav.FlightState.Position, heftl); d > 2 {
		t.Errorf("joined %.1fnm from HEFTL, expected within 2nm", d)
	}
}

// PHNL's RNAV (RNP) 26L reaches its FAF, KUHIO, on a course 45 degrees off
// the runway and curves onto the runway after it. An aircraft vectored to
// join that course shallowly from inside the curve, on a heading that would
// carry it on to cross the runway's extended centerline a mile out, joins
// the approach's own course and flies the curve.
func TestRNAVFinalOffsetFromRunway(t *testing.T) {
	secil, _ := db.DB.LookupWaypoint("SECIL")
	kuhio, _ := db.DB.LookupWaypoint("KUHIO")
	magVar, err := db.DB.MagneticGrid.Lookup(kuhio)
	if err != nil {
		t.Fatal(err)
	}
	course := math.Heading2LL(secil, kuhio)

	pos := math.Offset2LL(kuhio, math.OppositeHeading(course), 12)
	pos = math.Offset2LL(pos, math.OffsetHeading(course, 90), 0.5)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        pos.DMSString() + " SECIL KUHIO",
		DepartureAirport: "KLAX",
		ArrivalAirport:   "PHNL",
		AircraftType:     "B738",
		InitialAltitude:  3000,
		InitialSpeed:     210,
		InitialHeading:   float32(math.TrueToMagnetic(math.OffsetHeading(course, -5), magVar)),
	})
	f.ExpectApproach("R26L")
	f.ClearedApproach("R26L")

	f.StepUntil("joined the approach", func() bool {
		if f.nav.Requests.Vectors {
			t.Fatal("requested vectors")
		}
		return f.nav.Approach.InterceptState == OnApproachCourse
	})
	want := []string{"SECIL", "KUHIO", "IBICU", "NALII", "_26L_THRESHOLD", "PHNL"}
	if got := navRouteFixes(f.nav); !slices.Equal(got, want) {
		t.Errorf("route after joining the approach = %v, want %v", got, want)
	}
}

// PHNL's LDA 26L doesn't point at its runway: the localizer course passes
// 0.9nm from the threshold on its way to a visual turn to the runway, 14
// degrees off the line from the FAF to the threshold. An aircraft vectored to
// join it near SECIL, the intermediate fix, captures the localizer itself and
// flies the step-down fix ONODE and the FAF HEFTL on it. It then turns onto
// the runway where the localizer crosses its extended centerline, lining up
// with it a mile out.
func TestLDACoursePassingWideOfThreshold(t *testing.T) {
	secil, _ := db.DB.LookupWaypoint("SECIL")
	heftl, _ := db.DB.LookupWaypoint("HEFTL")
	nmPerLong := math.NMPerLongitudeAt(heftl)
	course := math.Heading2LL(secil, heftl)

	// The headings the reporting user gave, from 7nm before HEFTL and 0.6nm
	// left of the localizer.
	for _, hdg := range []float32{315, 330} {
		t.Run(fmt.Sprintf("heading %.0f", hdg), func(t *testing.T) {
			pos := math.Offset2LL(heftl, math.OppositeHeading(course), 7)
			pos = math.Offset2LL(pos, math.OffsetHeading(course, -90), 0.6)
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        pos.DMSString() + " SECIL HEFTL",
				DepartureAirport: "KLAX",
				ArrivalAirport:   "PHNL",
				AircraftType:     "B738",
				InitialAltitude:  3000,
				InitialSpeed:     180,
				InitialHeading:   hdg,
			})
			f.ExpectApproach("X26L")
			f.ClearedApproach("X26L")

			ap := f.nav.Approach.Assigned
			loc := ap.FinalApproachCourseLine(nmPerLong, f.nav.FlightState.MagneticVariation)
			if d := math.HeadingDifference(math.Heading2LL(loc[0], loc[1]), course); d > 0.1 {
				t.Fatalf("localizer course is %.2f degrees off the line through SECIL and HEFTL", d)
			}

			f.StepUntil("captured the localizer", func() bool {
				if f.nav.Requests.Vectors {
					t.Fatal("requested vectors")
				}
				return f.nav.Approach.InterceptState == OnApproachCourse
			})
			want := []string{"ONODE", "HEFTL", "_26L_LOC_TURN", "_26L_THRESHOLD", "PHNL"}
			if got := navRouteFixes(f.nav); !slices.Equal(got, want) {
				t.Errorf("route after joining the approach = %v, want %v", got, want)
			}
			for f.nav.Waypoints[0].Fix != "_26L_THRESHOLD" {
				if d := math.Abs(f.nav.signedCourseLineDistance(loc)); d > 0.15 {
					t.Fatalf("%.2fnm off the localizer before %s", d, f.nav.Waypoints[0].Fix)
				}
				f.Step(1)
			}

			f.StepUntil("reached the threshold", func() bool { return f.nav.Waypoints[0].Fix == "PHNL" })
			runway := [2]math.Point2LL{ap.Threshold, ap.OppositeThreshold}
			rwyHdg := math.TrueToMagnetic(ap.RunwayHeading(), f.nav.FlightState.MagneticVariation)
			if d := math.HeadingDifference(f.nav.FlightState.Heading, rwyHdg); d > 3 {
				t.Errorf("heading %.0f at the threshold, want the runway's %.0f", f.nav.FlightState.Heading, rwyHdg)
			}
			if d := math.Abs(f.nav.signedCourseLineDistance(runway)); d > 0.05 {
				t.Errorf("%.2fnm off the runway centerline at the threshold", d)
			}
		})
	}
}

// TestApproachEstablishment covers when an aircraft cleared for an approach
// is established on it and what an altitude assignment means before and
// after: HIRBO is a fix of the arrival and HAUPT the first fix of the ILS
// 22L at KJFK.
func TestApproachEstablishment(t *testing.T) {
	cleared := func(t *testing.T, assigned float32) *FlightTest {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "HIRBO HAUPT LEFER ROSLY",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  9000,
			InitialSpeed:     210,
			AssignedAltitude: assigned,
		})
		f.ExpectApproach("I22L")
		f.ClearedApproach("I22L")
		return f
	}
	nextFix := func(f *FlightTest, fix string) {
		f.t.Helper()
		f.StepUntil("on to "+fix, func() bool { return f.nav.Waypoints[0].Fix == fix })
	}
	assign := func(f *FlightTest, alt float32) speech.AltitudeIntent {
		f.t.Helper()
		intent, ok := f.nav.AssignAltitude(alt, false, f.simTime, 0).(speech.AltitudeIntent)
		if !ok {
			f.t.Fatalf("assigning %.0f: got %T, want an AltitudeIntent", alt, intent)
		}
		return intent
	}

	t.Run("ArrivalFixDoesNotEstablish", func(t *testing.T) {
		f := cleared(t, 9000)
		nextFix(f, "HAUPT")
		if f.nav.EstablishedOnApproach() {
			t.Error("passing HIRBO, a fix of the arrival, established the aircraft")
		}
		if a := f.nav.Altitude.Assigned; a == nil || *a != 9000 {
			t.Errorf("assigned altitude %v, want the 9000 kept until established", a)
		}
		f.AssertAltitudeNear(9000, 1)

		nextFix(f, "LEFER")
		if !f.nav.EstablishedOnApproach() {
			t.Error("passing HAUPT did not establish the aircraft")
		}
		if f.nav.Altitude.Assigned != nil {
			t.Errorf("the 9000 should give way to the approach once established: %+v", f.nav.Altitude)
		}
	})

	t.Run("AltitudeBeforeEstablishedReplacesIt", func(t *testing.T) {
		f := cleared(t, 9000)
		if intent := assign(f, 8000); intent.CancelsApproach {
			t.Error("an altitude before the aircraft is established cancelled the clearance")
		}
		if !f.nav.Approach.Cleared {
			t.Error("expected the clearance to stand")
		}
		f.StepUntil("down to 8000", func() bool { return f.nav.FlightState.Altitude <= 8000 })
		if f.nav.EstablishedOnApproach() {
			t.Fatal("the aircraft was established before it got down to 8000")
		}
		f.Step(5)
		f.AssertAltitudeNear(8000, 1)
	})

	t.Run("AltitudeAfterEstablishedCancels", func(t *testing.T) {
		f := cleared(t, 9000)
		nextFix(f, "LEFER")
		intent := assign(f, 7000)
		if !intent.CancelsApproach {
			t.Error("the readback should say that the altitude cancels the approach clearance")
		}
		if f.nav.Approach.Cleared {
			t.Error("expected the altitude to cancel the approach clearance")
		}
		if a := f.nav.Altitude.Assigned; a == nil || *a != 7000 {
			t.Errorf("assigned altitude %v, want 7000", a)
		}
	})

	// An altitude given with a clearance the aircraft already has is taken
	// as given before it: the clearance stands, and the approach takes over
	// once the pilot acts on the altitude.
	t.Run("AltitudeWithClearanceAgain", func(t *testing.T) {
		f := cleared(t, 9000)
		nextFix(f, "LEFER")
		intent, ok := f.nav.AssignAltitudeBeforeClearance(5000, f.simTime, 0).(speech.AltitudeIntent)
		if !ok || intent.CancelsApproach {
			t.Errorf("got %+v, want an altitude that does not cancel the clearance", intent)
		}
		f.ClearedApproach("I22L")
		if !f.nav.Approach.Cleared {
			t.Fatal("expected the clearance to stand")
		}
		f.StepUntil("the pilot acted on the 5000", func() bool { return f.nav.Altitude.ActivateAt.IsZero() })
		if f.nav.Altitude.Assigned != nil {
			t.Errorf("the 5000 should give way to the approach: %+v", f.nav.Altitude)
		}
		if c := f.nav.Altitude.Cleared; c == nil || c.Altitude != 5000 {
			t.Errorf("cleared altitude %+v, want the descent to 5000 kept", c)
		}
	})

	// A controller's descent the aircraft is still finishing on the
	// approach is restated, not changed.
	t.Run("RestatedDescentKeepsClearance", func(t *testing.T) {
		f := cleared(t, 5000)
		nextFix(f, "LEFER")
		if c := f.nav.Altitude.Cleared; c == nil || c.Altitude != 5000 || f.nav.FlightState.Altitude <= 5000 {
			t.Fatalf("expected an unfinished descent to 5000 at %.0f, got %+v", f.nav.FlightState.Altitude, c)
		}
		before := f.nav.Altitude
		intent := assign(f, 5000)
		if intent.CancelsApproach || !f.nav.Approach.Cleared {
			t.Error("restating the descent cancelled the clearance")
		}
		if intent.Direction != speech.AltitudeDescend {
			t.Errorf("readback direction %v, want a descent", intent.Direction)
		}
		if f.nav.Altitude != before {
			t.Errorf("restating changed the altitude state from %+v to %+v", before, f.nav.Altitude)
		}
	})
}

// TestVisualApproachEstablishedAtClearance covers a visual approach, which
// the pilot flies on their own from the clearance: an altitude given with
// the clearance gives way to the visual once the pilot acts on it, and one
// given later cancels the clearance unless it restates the altitude the
// aircraft is level at.
func TestVisualApproachEstablishedAtClearance(t *testing.T) {
	// The 3 degree path is at about 5,100 ft 16 nm out.
	visual := func(t *testing.T, alt float32) *FlightTest {
		apg := LookupApproachGeometry(t, "KJFK", "I22L")
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        apg.ThresholdOffset(16, 0).DMSString() + " LEFER ROSLY",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  alt,
			InitialSpeed:     210,
			AssignedAltitude: alt,
		})
		f.ExpectVisualApproach("22L")
		return f
	}
	clearVisual := func(f *FlightTest) {
		f.t.Helper()
		if intent, unable := f.ClearedVisualApproach("22L").(speech.UnableIntent); unable {
			f.t.Fatalf("unable to clear the visual: %v", intent)
		}
	}

	t.Run("AltitudeWithClearance", func(t *testing.T) {
		f := visual(t, 6000)
		f.nav.AssignAltitude(4000, false, f.simTime, 5*time.Second)
		clearVisual(f)
		if !f.nav.EstablishedOnApproach() {
			t.Fatal("a visual should be established at its clearance")
		}
		if f.nav.Altitude.ActivateAt.IsZero() {
			t.Fatal("the pilot should still be about to act on the 4000")
		}
		f.StepUntil("the pilot acted on the 4000", func() bool { return f.nav.Altitude.ActivateAt.IsZero() })
		if f.nav.Altitude.Assigned != nil {
			t.Errorf("the 4000 should give way to the visual: %+v", f.nav.Altitude)
		}
		if c := f.nav.Altitude.Cleared; c == nil || c.Altitude != 4000 {
			t.Errorf("cleared altitude %+v, want the descent to 4000 kept", c)
		}
	})

	t.Run("LaterAltitudeCancels", func(t *testing.T) {
		f := visual(t, 3000)
		clearVisual(f)
		f.Step(10)
		intent, ok := f.nav.AssignAltitude(5000, false, f.simTime, 0).(speech.AltitudeIntent)
		if !ok || !intent.CancelsApproach || f.nav.Approach.Cleared {
			t.Errorf("an altitude after the visual clearance should cancel it: %+v, cleared %v", intent, f.nav.Approach.Cleared)
		}
	})

	t.Run("RestatedLevelAltitudeKeepsClearance", func(t *testing.T) {
		f := visual(t, 3000)
		clearVisual(f)
		f.Step(10)
		f.AssertLevelFlight()
		alt := f.nav.FlightState.Altitude
		intent, ok := f.nav.AssignAltitude(alt, false, f.simTime, 0).(speech.AltitudeIntent)
		if !ok || intent.CancelsApproach || !f.nav.Approach.Cleared {
			t.Errorf("restating %.0f should keep the visual clearance: %+v, cleared %v", alt, intent, f.nav.Approach.Cleared)
		}
		if intent.Direction != speech.AltitudeMaintain {
			t.Errorf("readback direction %v, want maintain", intent.Direction)
		}
	})
}

// TestApproachClearanceExits checks what each way of ending an approach
// clearance leaves behind. A cancel ends the clearance, including one
// waiting for its fix, and the descent state that goes with it, but the
// aircraft stays where it is on the approach's route. A vector or a missed
// intercept also takes it off the route.
func TestApproachClearanceExits(t *testing.T) {
	newFlight := func(t *testing.T, route string) *FlightTest {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        route,
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  7000,
			InitialSpeed:     210,
			AssignedAltitude: 7000,
		})
		f.ExpectApproach("I22L")
		return f
	}
	pastFAF := func(t *testing.T) *FlightTest {
		f := newFlight(t, "HAUPT LEFER ROSLY")
		f.ClearedApproach("I22L")
		f.StepUntil("past the FAF", func() bool { return f.nav.Approach.PassedFAF })
		return f
	}
	vector := func(f *FlightTest) speech.HeadingIntent {
		f.t.Helper()
		intent, ok := f.nav.AssignHeading(180, av.TurnClosest, f.simTime, 0).(speech.HeadingIntent)
		if !ok {
			f.t.Fatalf("got %T, want a HeadingIntent", intent)
		}
		return intent
	}

	t.Run("CancelKeepsPositionOnRoute", func(t *testing.T) {
		f := pastFAF(t)
		assertNotUnable(t, f.nav.CancelApproachClearance())
		a := f.nav.Approach
		if a.Cleared || a.PassedFAF || !a.Abandoned {
			t.Errorf("cleared %v passed FAF %v abandoned %v, want false false true", a.Cleared, a.PassedFAF, a.Abandoned)
		}
		if !a.PassedApproachFix {
			t.Error("a cancel should leave the aircraft past the approach's fixes")
		}
		f.ClearedApproach("I22L")
		if !f.nav.EstablishedOnApproach() {
			t.Error("cleared again on the approach's route, the aircraft should be established")
		}
		if f.nav.Approach.PassedFAF {
			t.Error("a new clearance should not start out past the FAF")
		}
	})

	t.Run("VectorLeavesApproach", func(t *testing.T) {
		f := pastFAF(t)
		if intent := vector(f); !intent.CancelsApproach {
			t.Error("the readback should say that the heading cancels the approach clearance")
		}
		a := f.nav.Approach
		if a.Cleared || a.PassedFAF || a.PassedApproachFix || a.InterceptState != NotIntercepting || !a.Abandoned {
			t.Errorf("approach state %+v, want off the approach and abandoned", a)
		}
		if f.nav.descendsOnGlidepath() {
			t.Error("a vectored aircraft should not descend as if on the glidepath")
		}
		if intent := vector(f); intent.CancelsApproach {
			t.Error("a second heading has no clearance to cancel")
		}
	})

	t.Run("VectorOffUnclearedCourse", func(t *testing.T) {
		f := newFlight(t, "HAUPT LEFER")
		f.DirectFix("ROSLY")
		if f.nav.Approach.InterceptState != OnApproachCourse {
			t.Fatalf("intercept state %v after direct to an approach fix, want OnApproachCourse", f.nav.Approach.InterceptState)
		}
		if intent := vector(f); intent.CancelsApproach {
			t.Error("an uncleared aircraft has no clearance to cancel")
		}
		if f.nav.InterceptedButNotCleared() {
			t.Error("a vectored aircraft is no longer on the approach course")
		}
	})

	t.Run("MissedInterceptLeavesApproach", func(t *testing.T) {
		f := pastFAF(t)
		f.nav.approachOvershootRequestVectors()
		a := f.nav.Approach
		if a.Cleared || a.PassedFAF || a.PassedApproachFix || a.NoPT || a.InterceptState != NotIntercepting {
			t.Errorf("approach state %+v, want off the approach", a)
		}
		if !a.Abandoned || !f.nav.Requests.Vectors {
			t.Errorf("abandoned %v vectors requested %v, want both", a.Abandoned, f.nav.Requests.Vectors)
		}
	})

	t.Run("CancelPendingAtFix", func(t *testing.T) {
		f := newFlight(t, "HAUPT LEFER ROSLY")
		assertNotUnable(t, f.AtFixCleared("ROSLY", "I22L", false))
		assertNotUnable(t, f.nav.CancelApproachClearance())
		if f.nav.Approach.AtFixClearedRoute != nil {
			t.Errorf("pending clearance at %v survived the cancel", waypointFixes(f.nav.Approach.AtFixClearedRoute))
		}
		f.StepUntil("past ROSLY", func() bool { return f.nav.Waypoints[0].Fix != "ROSLY" })
		if f.nav.Approach.Cleared {
			t.Error("the cancelled clearance took effect at ROSLY")
		}
	})

	t.Run("VectorCancelsPendingAtFix", func(t *testing.T) {
		f := newFlight(t, "HAUPT LEFER ROSLY")
		assertNotUnable(t, f.AtFixCleared("ROSLY", "I22L", false))
		if intent := vector(f); !intent.CancelsApproach {
			t.Error("the readback should say that the heading cancels the pending clearance")
		}
		if f.nav.Approach.EffectivelyCleared() {
			t.Error("the pending clearance survived the vector")
		}
	})

	t.Run("ClearanceReplacesPendingAtFix", func(t *testing.T) {
		f := newFlight(t, "HAUPT LEFER ROSLY")
		assertNotUnable(t, f.AtFixCleared("ROSLY", "I22L", false))
		f.ClearedApproach("I22L")
		if f.nav.Approach.AtFixClearedRoute != nil {
			t.Errorf("pending clearance at %v survived the clearance", waypointFixes(f.nav.Approach.AtFixClearedRoute))
		}
	})
}

// TestAtFixClearedInvalidFix verifies that AtFixCleared with a fix not on
// the approach returns an UnableIntent.
func TestAtFixClearedInvalidFix(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000/star LEFER/a4000/star ROSLY/a3000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  7000,
		InitialSpeed:     210,
	})

	f.ExpectApproach("I22L")
	intent := f.nav.AtFixCleared("BOGUS", "I22L", false)
	AssertUnable(t, intent)
}
