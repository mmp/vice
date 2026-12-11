// scope/route_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scope

import (
	gomath "math"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/util"
)

// The tests use 60 nm per degree of longitude and no magnetic variation,
// so nm coordinates are (longitude, latitude) times 60 and magnetic
// headings are true.
const testNmPerLongitude = 60

func testWalker(rc RouteDrawContext) *routeWalker {
	return newRouteWalker(testNmPerLongitude, 0, rc, renderer.GetColoredLinesDrawBuilder(), renderer.RGB{}, NewDrawnRoutes())
}

func fixAt(name string, x, y float32, groups ...av.WaypointActionGroup) av.Waypoint {
	wp := av.Waypoint{Fix: name, Location: math.NM2LL([2]float32{x, y}, testNmPerLongitude)}
	if len(groups) > 0 {
		wp.InitExtra().ActionGroups = groups
	}
	return wp
}

func heading(h int16) av.WaypointActions {
	return av.WaypointActions{Heading: av.WaypointHeadingAction{Heading: h}}
}

func nmPoint(x, y float32) math.Point2LL { return math.NM2LL([2]float32{x, y}, testNmPerLongitude) }

// labelAt returns where the label with the given text was placed.
func labelAt(t *testing.T, w *routeWalker, text string) [2]float32 {
	t.Helper()
	for _, l := range w.labels {
		if l.text == text {
			return l.p
		}
	}
	var texts []string
	for _, l := range w.labels {
		texts = append(texts, l.text)
	}
	t.Fatalf("no label %q; have %v", text, texts)
	return [2]float32{}
}

func expectNear(t *testing.T, what string, p, want [2]float32, tol float32) {
	t.Helper()
	if math.Distance2f(p, want) > tol {
		t.Errorf("%s: got %v, want %v", what, p, want)
	}
}

func TestDistanceTrigger(t *testing.T) {
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, 0, av.WaypointActionGroup{
			Actions: heading(90),
			Until:   av.WaypointActionTermination{Type: av.WaypointActionDistance, Distance: 5},
		}),
		fixAt("B", 20, 0),
	})
	expectNear(t, "@d5.0", labelAt(t, w, "@d5.0"), [2]float32{5, 0}, 0.05)
	expectNear(t, "pen", w.pen.p, [2]float32{20, 0}, 0.05)
}

// distanceAfterTurn walks A/h090/@d5/h<hdg>/@d<dist>/tc and returns the
// walker, for a trigger whose distance is measured from the turn's start.
func distanceAfterTurn(hdg int16, dist float32) *routeWalker {
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, 0,
			av.WaypointActionGroup{Actions: heading(90),
				Until: av.WaypointActionTermination{Type: av.WaypointActionDistance, Distance: 5}},
			av.WaypointActionGroup{Actions: heading(hdg),
				Until: av.WaypointActionTermination{Type: av.WaypointActionDistance, Distance: dist}},
			av.WaypointActionGroup{Actions: av.WaypointActions{TransferComms: true}}),
	})
	return w
}

// expectDistanceFromTurn checks that the label is the given distance from
// (5, 0), where the turn onto the second heading starts.
func expectDistanceFromTurn(t *testing.T, w *routeWalker, text string, dist float32) [2]float32 {
	t.Helper()
	p := labelAt(t, w, text)
	if d := math.Distance2f(p, [2]float32{5, 0}); math.Abs(d-dist) > 0.05 {
		t.Errorf("%s: %v is %.2fnm from the turn's start, want %.2f", text, p, d, dist)
	}
	return p
}

func TestDistanceTriggerMidTurn(t *testing.T) {
	// The 110 degree turn to 200 carries the aircraft 0.5nm from where it
	// started well before it rolls out, so the trigger is met on the turn.
	w := distanceAfterTurn(200, 0.5)
	expectNear(t, "@d5.0/h200", labelAt(t, w, "@d5.0/h200"), [2]float32{5, 0}, 0.05)
	p := expectDistanceFromTurn(t, w, "@d0.5/tc", 0.5)
	if p[1] >= 0 {
		t.Errorf("@d0.5/tc: %v is not right of the eastbound leg", p)
	}
}

func TestDistanceTriggerMidTurnLeft(t *testing.T) {
	w := distanceAfterTurn(340, 0.5)
	p := expectDistanceFromTurn(t, w, "@d0.5/tc", 0.5)
	if p[1] <= 0 {
		t.Errorf("@d0.5/tc: %v is not left of the eastbound leg", p)
	}
}

func TestDistanceTriggerBeyondTurn(t *testing.T) {
	// 2.5nm is farther than the turn's 1.6nm chord, so the aircraft rolls
	// out on 200 and the trigger is met on the leg that follows.
	w := distanceAfterTurn(200, 2.5)
	expectDistanceFromTurn(t, w, "@d2.5/tc", 2.5)
	if d := math.Abs(signedTurn(w.pen.dir, w.headingVector(200))); d > 1 {
		t.Errorf("pen heading is %.1f degrees off 200", d)
	}
}

func TestDMETrigger(t *testing.T) {
	dme := func(d float32, atOrAbove bool) av.WaypointActionTermination {
		return av.WaypointActionTermination{Type: av.WaypointActionDME, DMEFix: "FIX", DMEDistance: d,
			DMEFixLocation: nmPoint(0, 0), AtOrAbove: atOrAbove}
	}

	// Inside the circle, at or beyond: the far crossing.
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", -1, 0, av.WaypointActionGroup{Actions: heading(90), Until: dme(3, true)}),
		fixAt("B", 20, 0),
	})
	expectNear(t, "@FIX-D3.0+", labelAt(t, w, "@FIX-D3.0+"), [2]float32{3, 0}, 0.05)

	// Outside the circle, within: the near crossing.
	w = testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", -10, 0, av.WaypointActionGroup{Actions: heading(90), Until: dme(3, false)}),
		fixAt("B", 20, 0),
	})
	expectNear(t, "@FIX-D3.0-", labelAt(t, w, "@FIX-D3.0-"), [2]float32{-3, 0}, 0.05)

	// Outside, at or beyond: met at the fix, so it labels the fix.
	w = testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", -10, 0, av.WaypointActionGroup{Actions: heading(90), Until: dme(3, true)}),
		fixAt("B", 20, 0),
	})
	if w.fixes[0].actions != "h090/@FIX-D3.0+" {
		t.Errorf("fix actions %q", w.fixes[0].actions)
	}

	// A heading that misses the circle: indeterminate.
	w = testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", -10, 5, av.WaypointActionGroup{Actions: heading(90), Until: dme(3, false)}),
		fixAt("B", 20, 0),
	})
	expectNear(t, "@FIX-D3.0-?", labelAt(t, w, "@FIX-D3.0-?"), [2]float32{-10 + indeterminateLegLength, 5}, 0.05)
}

func TestRadialTrigger(t *testing.T) {
	radial := func(r int16) av.WaypointActionTermination {
		return av.WaypointActionTermination{Type: av.WaypointActionRadial, RadialFix: "FIX", Radial: r,
			RadialFixLocation: nmPoint(0, 5)}
	}

	// The 180 radial from a fix 5nm north of the leg crosses it at the origin.
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", -10, 0, av.WaypointActionGroup{Actions: heading(90), Until: radial(180)}),
		fixAt("B", 20, 0),
	})
	expectNear(t, "@FIX-R180", labelAt(t, w, "@FIX-R180"), [2]float32{0, 0}, 0.05)

	// The reciprocal radial doesn't count.
	w = testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", -10, 0, av.WaypointActionGroup{Actions: heading(90), Until: radial(360)}),
		fixAt("B", 20, 0),
	})
	labelAt(t, w, "@FIX-R360?")
}

func TestCourseTrigger(t *testing.T) {
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, -5, av.WaypointActionGroup{
			Actions: heading(45),
			Until:   av.WaypointActionTermination{Type: av.WaypointActionCourse, Course: 90},
		}),
		fixAt("B", 10, 0),
	})
	// The turn starts a lead before the crossing at (5, 0) and rolls out
	// on the course, so the route arrives at B heading east.
	expectNear(t, "@crs090", labelAt(t, w, "@crs090"), [2]float32{5, 0}, 0.5)
	expectNear(t, "inbound to B", w.fixes[1].inbound, [2]float32{1, 0}, 0.02)
	expectNear(t, "pen", w.pen.p, [2]float32{10, 0}, 0.05)
}

// A course given as a radial names the line only, so giving the reciprocal
// of the course draws the same leg as TestCourseTrigger: the next fix says
// which way along the line the aircraft flies.
func TestCourseTriggerInboundRadial(t *testing.T) {
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, -5, av.WaypointActionGroup{
			Actions: heading(45),
			Until: av.WaypointActionTermination{Type: av.WaypointActionCourse, Course: 270,
				CourseFix: "FIX"},
		}),
		fixAt("B", 10, 0),
	})
	expectNear(t, "@crsFIX-R270", labelAt(t, w, "@crsFIX-R270"), [2]float32{5, 0}, 0.5)
	expectNear(t, "inbound to B", w.fixes[1].inbound, [2]float32{1, 0}, 0.02)
	expectNear(t, "pen", w.pen.p, [2]float32{10, 0}, 0.05)
}

// A leg that starts out on its course--a SID whose charted heading is the
// runway's and whose course is the radial the runway lies along--turns onto
// the course where it is rather than at a 45 degree intercept, even though
// the heading diverges and never crosses the course's line short of the fix.
func TestCourseTriggerAlreadyOnCourse(t *testing.T) {
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, 0.05, av.WaypointActionGroup{
			Actions: heading(89),
			Until:   av.WaypointActionTermination{Type: av.WaypointActionCourse, Course: 90},
		}),
		fixAt("B", 10, 0),
	})
	if got, want := w.fixes[0].actions, "h089/@crs090"; got != want {
		t.Errorf("expected the trigger to go with A's label as %q, got %q", want, got)
	}
	expectNear(t, "inbound to B", w.fixes[1].inbound, [2]float32{1, 0}, 0.02)
	expectNear(t, "pen", w.pen.p, [2]float32{10, 0}, 0.05)
}

func TestAltitudeTrigger(t *testing.T) {
	rc := RouteDrawContext{Departure: true, FieldElevation: 0, ClearedAltitude: 5000}
	altitude := func(alt int, atOrAbove bool) av.WaypointActionGroup {
		return av.WaypointActionGroup{
			Actions: heading(360),
			Until:   av.WaypointActionTermination{Type: av.WaypointActionAltitude, Altitude: alt, AtOrAbove: atOrAbove},
		}
	}

	// The profile holds field elevation until the runway's midpoint, then
	// climbs 700 ft/nm: 700' at the departure end and 1000' 0.43nm past it.
	w := testWalker(rc)
	w.walk([]av.Waypoint{fixAt("4L", 0, 0), fixAt("4L-mid", 0, 1), fixAt("KXXX-22", 0, 2, altitude(1000, true)), fixAt("B", 0, 20)})
	expectNear(t, "@a1000+", labelAt(t, w, "@a1000+"), [2]float32{0, 2 + 300.0/700}, 0.05)

	// Descending to an altitude while climbing can't be placed.
	w = testWalker(rc)
	w.walk([]av.Waypoint{fixAt("4L", 0, 0), fixAt("4L-mid", 0, 1), fixAt("KXXX-22", 0, 2, altitude(200, false)), fixAt("B", 0, 20)})
	labelAt(t, w, "@a200-?")

	// Already above the altitude: met at the fix.
	w = testWalker(RouteDrawContext{InitialAltitude: 3000})
	w.walk([]av.Waypoint{fixAt("A", 0, 0, altitude(1000, true)), fixAt("B", 0, 20)})
	if w.fixes[0].actions != "h360/@a1000+" {
		t.Errorf("fix actions %q", w.fixes[0].actions)
	}

	// An arrival with no pinned altitude can't place it either.
	w = testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{fixAt("A", 0, 0, altitude(5000, true)), fixAt("B", 0, 20)})
	labelAt(t, w, "@a5000+?")
}

func TestOpenEndedHeading(t *testing.T) {
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, 0, av.WaypointActionGroup{Actions: heading(90)}),
		fixAt("B", 10, 10),
	})
	if w.fixes[0].actions != "h090" {
		t.Errorf("fix actions %q", w.fixes[0].actions)
	}
	if w.disconnected {
		t.Errorf("still disconnected after reaching B")
	}
	expectNear(t, "pen", w.pen.p, [2]float32{10, 10}, 0.05)
	// The route resumes at B from the end of the stub.
	expectNear(t, "inbound to B", w.fixes[1].inbound, direction([2]float32{stubLength, 0}, [2]float32{10, 10}), 0.01)
}

func TestRadialJoin(t *testing.T) {
	// Track the 090 radial of a fix 3nm north of A: join it 3nm ahead of
	// A's projection onto it, then follow it until the trigger.
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, 0, av.WaypointActionGroup{
			Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{Heading: 90, Track: true, Fix: "FIX", FixLocation: nmPoint(-5, 3)}},
			Until:   av.WaypointActionTermination{Type: av.WaypointActionDistance, Distance: 10},
		}),
		fixAt("B", 30, 3),
	})
	p := labelAt(t, w, "@d10.0")
	if math.Abs(p[1]-3) > 0.05 {
		t.Errorf("trigger not on the radial: %v", p)
	}
	if math.Abs(math.Distance2f(p, [2]float32{0, 0})-10) > 0.05 {
		t.Errorf("trigger not 10nm from the group's start: %v", p)
	}
}

func TestRadialJoinFromBehindFix(t *testing.T) {
	// A departure that is airborne just short of the navaid its radial
	// starts at--as the SEA VORTAC sits by the departure end of KSEA's
	// 16L--steers to the navaid, and the turn toward it carries the
	// aircraft past. It then takes up the radial from there rather than
	// turning back to the navaid.
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0.07, 0.155, av.WaypointActionGroup{
			Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{Heading: 180, Track: true, Fix: "FIX", FixLocation: nmPoint(0, 0)}},
			Until:   av.WaypointActionTermination{Type: av.WaypointActionDistance, Distance: 10},
		}),
		fixAt("B", 0, -30),
	})
	p := labelAt(t, w, "@d10.0")
	if math.Abs(p[0]) > 0.25 {
		t.Errorf("trigger not on the radial: %v", p)
	}
	if p[1] > 0 {
		t.Errorf("trigger not past the navaid on the radial: %v", p)
	}
}

func TestProcedureTurn(t *testing.T) {
	racetrack := func(entry180NoPT bool) av.Waypoint {
		wp := fixAt("F", 0, 0)
		wp.InitExtra().ProcedureTurn = &av.ProcedureTurn{Type: av.PTRacetrack, RightTurns: true, NmLimit: 4,
			ExitAltitude: 3000, Entry180NoPT: entry180NoPT}
		return wp
	}

	// Arriving from the north onto a southbound inbound course is a direct
	// entry: a right turn at the fix onto the outbound leg on the west
	// side, 4nm north, and a turn back whose apex is a turn radius beyond
	// the leg. The exit altitude applies afterward.
	w := testWalker(RouteDrawContext{InitialAltitude: 5000})
	w.walk([]av.Waypoint{fixAt("P", 0, 3), racetrack(false), fixAt("N", 0, -10)})
	b := w.ld.Bounds()
	r := (&routeProfile{altitude: 5000, known: true}).TurnRadius()
	// The outbound leg's arrow barbs reach half an arrow length past it.
	if x0, want := b.P0[0]*testNmPerLongitude, -2*r-arrowLength/2; math.Abs(x0-want) > 0.05 {
		t.Errorf("racetrack extends to %v, want %v", x0, want)
	}
	if y1 := b.P1[1] * testNmPerLongitude; math.Abs(y1-(4+r)) > 0.05 {
		t.Errorf("outbound turn extends to %v, want %v", y1, 4+r)
	}
	expectNear(t, "inbound to N", w.fixes[2].inbound, [2]float32{0, -1}, 0.01)
	if w.pen.profile.altitude != 3000 {
		t.Errorf("exit altitude not applied: %v", w.pen.profile.altitude)
	}

	// The same arrival is within the no-PT semicircle: not flown.
	w = testWalker(RouteDrawContext{InitialAltitude: 5000})
	w.walk([]av.Waypoint{fixAt("P", 0, 3), racetrack(true), fixAt("N", 0, -10)})
	labelAt(t, w, "nopt180")
	if w.pen.profile.altitude != 5000 {
		t.Errorf("procedure turn flown from the no-PT side: altitude %v", w.pen.profile.altitude)
	}

	// Arriving from the south is a teardrop or parallel entry: flown.
	w = testWalker(RouteDrawContext{InitialAltitude: 5000})
	w.walk([]av.Waypoint{fixAt("P", 1, -3), racetrack(true), fixAt("N", 0, -10)})
	if w.pen.profile.altitude != 3000 {
		t.Errorf("procedure turn not flown: altitude %v", w.pen.profile.altitude)
	}
	expectNear(t, "inbound to N", w.fixes[2].inbound, [2]float32{0, -1}, 0.01)

	// A transition that passes through F without the procedure turn and
	// labels it first does not keep the one that flies it from drawing it.
	drawn := NewDrawnRoutes()
	w = newRouteWalker(testNmPerLongitude, 0, RouteDrawContext{InitialAltitude: 5000},
		renderer.GetColoredLinesDrawBuilder(), renderer.RGB{}, drawn)
	w.walk([]av.Waypoint{fixAt("P", 0, 3), fixAt("F", 0, 0), fixAt("N", 0, -10)})
	for _, fix := range []string{"P", "F", "N"} {
		drawn.ClaimFix(fix)
	}
	w = newRouteWalker(testNmPerLongitude, 0, RouteDrawContext{InitialAltitude: 5000},
		renderer.GetColoredLinesDrawBuilder(), renderer.RGB{}, drawn)
	w.walk([]av.Waypoint{racetrack(false), fixAt("N", 0, -10)})
	if y1 := w.ld.Bounds().P1[1] * testNmPerLongitude; math.Abs(y1-(4+r)) > 0.05 {
		t.Errorf("procedure turn after a pass through its fix extends to %v, want %v", y1, 4+r)
	}

	// A second transition with the same procedure turn does not draw it again.
	w = newRouteWalker(testNmPerLongitude, 0, RouteDrawContext{InitialAltitude: 5000},
		renderer.GetColoredLinesDrawBuilder(), renderer.RGB{}, drawn)
	w.walk([]av.Waypoint{racetrack(false), fixAt("N", 0, -10)})
	if y1 := w.ld.Bounds().P1[1] * testNmPerLongitude; y1 > 0.05 {
		t.Errorf("procedure turn drawn twice: extends to %v", y1)
	}
}

func TestRouteProfile(t *testing.T) {
	p := routeProfile{altitude: 100, known: true, target: 3000, fieldElevation: 100}
	p.Advance(100)
	if p.altitude != 3000 {
		t.Errorf("climb overshot or fell short: %v", p.altitude)
	}
	p.Advance(1)
	if p.altitude != 3000 {
		t.Errorf("climbed past the target: %v", p.altitude)
	}

	p = routeProfile{altitude: 100, known: true, target: 3000, fieldElevation: 100}
	if d, ok := p.DistanceToAltitude(2000, true); !ok || math.Abs(d-(1500/700.0+400/650.0)) > 0.01 {
		t.Errorf("distance to 2000: %v %v", d, ok)
	}
	if _, ok := p.DistanceToAltitude(4000, true); ok {
		t.Errorf("4000 is above the target but was placed")
	}

	var wp av.Waypoint
	wp.SetAltitudeRestriction(av.AltitudeRestriction{NavigationRestriction: av.NavigationRestriction{Range: [2]float32{3000, av.MaxAltitude}}})
	p = routeProfile{}
	p.CrossFix(&wp)
	if !p.known || p.altitude != 3000 {
		t.Errorf("at or above restriction: %+v", p)
	}
	p = routeProfile{altitude: 5000, known: true}
	p.CrossFix(&wp)
	if p.altitude != 5000 {
		t.Errorf("at or above restriction lowered the estimate: %+v", p)
	}

	if r := (&routeProfile{}).TurnRadius(); math.Abs(r-0.955) > 0.01 {
		t.Errorf("turn radius at 180 knots: %v", r)
	}

	pt := &av.ProcedureTurn{}
	if l := procedureTurnLegLength(pt, av.ILSApproach, 180); l != 3 {
		t.Errorf("ILS leg length %v, want 3", l)
	}
	if l := procedureTurnLegLength(pt, av.RNAVApproach, 180); l != 4 {
		t.Errorf("RNAV leg length %v, want 4", l)
	}
	if l := procedureTurnLegLength(&av.ProcedureTurn{MinuteLimit: 2}, av.ILSApproach, 210); l != 7 {
		t.Errorf("2 minute leg length %v, want 7", l)
	}
}

func TestActionsWithoutHeading(t *testing.T) {
	// A handoff at a fix is nothing to fly: the route goes straight on.
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, 0, av.WaypointActionGroup{Actions: av.WaypointActions{HumanHandoff: true}}),
		fixAt("B", 10, 0),
	})
	if w.fixes[0].actions != "ho" {
		t.Errorf("fix actions %q", w.fixes[0].actions)
	}
	if len(w.labels) != 0 {
		t.Errorf("unexpected labels %v", w.labels)
	}
	expectNear(t, "inbound to B", w.fixes[1].inbound, [2]float32{1, 0}, 0.01)
}

func TestTriggerLabelCarriesNextActions(t *testing.T) {
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, 0,
			av.WaypointActionGroup{Actions: heading(90), Until: av.WaypointActionTermination{Type: av.WaypointActionDistance, Distance: 5}},
			av.WaypointActionGroup{Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{Heading: 180, Turn: av.TurnRight}, ClimbAltitude: 5000}}),
		fixAt("B", 20, 0),
	})
	expectNear(t, "@d5.0/r180/c5000", labelAt(t, w, "@d5.0/r180/c5000"), [2]float32{5, 0}, 0.05)
}

func TestEventOnlyTailGroupContinuesRoute(t *testing.T) {
	// A final group with only sim actions, as in A/h090/@d5/ho: the actions
	// fire at the trigger and the route goes on to B rather than showing an
	// open-ended stub.
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, 0,
			av.WaypointActionGroup{Actions: heading(90), Until: av.WaypointActionTermination{Type: av.WaypointActionDistance, Distance: 5}},
			av.WaypointActionGroup{Actions: av.WaypointActions{HumanHandoff: true}}),
		fixAt("B", 20, 10),
	})
	expectNear(t, "@d5.0/ho", labelAt(t, w, "@d5.0/ho"), [2]float32{5, 0}, 0.05)
	if w.disconnected {
		t.Error("route disconnected; expected it to continue to B")
	}
	expectNear(t, "pen", w.pen.p, [2]float32{20, 10}, 0.05)
	expectNear(t, "inbound to B", w.fixes[1].inbound, direction([2]float32{5, 0}, [2]float32{20, 10}), 0.05)
}

func TestLongArc(t *testing.T) {
	// A counterclockwise arc from A to B about a center below them sweeps
	// 224 degrees around the south; the drawing must go around it rather
	// than take the short way, so it reaches past B on the east.
	a := fixAt("A", 0, 0)
	a.InitExtra().Arc = &av.DMEArc{Center: nmPoint(0.5, -0.2), Radius: 0.539, Direction: av.DMEArcDirectionCounterClockwise}
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{a, fixAt("B", 1, 0)})
	if x1 := w.ld.Bounds().P1[0] * testNmPerLongitude; x1 < 1.02 {
		t.Errorf("arc doesn't go around: extends only to x=%v", x1)
	}
}

func TestCourseTriggerFromDivergingHeading(t *testing.T) {
	w := testWalker(RouteDrawContext{})
	w.walk([]av.Waypoint{
		fixAt("A", 0, -5, av.WaypointActionGroup{
			Actions: heading(135),
			Until:   av.WaypointActionTermination{Type: av.WaypointActionCourse, Course: 90},
		}),
		fixAt("B", 10, 0),
	})
	// Heading 135 from south of the course diverges, so the walker turns to
	// the 045 intercept and joins the course short of B, rolling out east.
	p := labelAt(t, w, "@crs090")
	if math.Abs(p[1]) > 0.5 {
		t.Errorf("trigger not on the course: %v", p)
	}
	if p[0] <= 0 || p[0] >= 10 {
		t.Errorf("trigger not between A and B: %v", p)
	}
	expectNear(t, "inbound to B", w.fixes[1].inbound, [2]float32{1, 0}, 0.02)
	expectNear(t, "pen", w.pen.p, [2]float32{10, 0}, 0.05)
}

// TestWalkCIFPRoutes walks every SID and approach the CIFP gives for a few
// airports, checking that the walker survives real data, and logs where
// the triggers of a few notable routes land.
func TestWalkCIFPRoutes(t *testing.T) {
	if testing.Short() {
		t.Skip("loads the aviation database")
	}
	db.InitDB()

	notable := map[string]bool{
		"KPHX BALDY3 RWY25L": true, "KPHX BROAK1 RWY25L": true, "KSAN PEBLE6 RWY27": true,
		"KSFO GAPP7 RWY1L": true, "KLAX GMN7 RWY24L": true, "KBUR ELMOO9 RWY33": true,
		"KBUR ELMOO9 RWY26": true, "KSEA SUMMA2 RWY16L": true, "KSEA SUMMA2 RWY34L": true,
	}
	// Approximate magnetic variation, west positive as vice takes it.
	magneticVariation := map[string]float32{"KPHX": -10, "KSAN": -11, "KSFO": -13, "KLAX": -12, "KBUR": -12,
		"KSEA": -15, "KEWR": 13, "KJFK": 13, "KPBF": 1, "KJAX": 6}

	var routes, triggers, indeterminate int
	walk := func(name string, wps av.WaypointArray, rc RouteDrawContext) {
		icao := av.ICAOAirportCode(name[:4])
		ap := db.DB.Airports[icao]
		nmPerLongitude := math.NMPerLongitudeAt(ap.Location)
		wps = wps.Clone().InitializeLocations(dmeLocator{}, nmPerLongitude, magneticVariation[string(icao)], true, &util.ErrorLogger{})
		w := newRouteWalker(nmPerLongitude, magneticVariation[string(icao)], rc, renderer.GetColoredLinesDrawBuilder(), renderer.RGB{}, NewDrawnRoutes())
		w.walk(wps)
		routes++

		start := w.nm(wps[0].Location)
		for _, l := range w.labels {
			if gomath.IsNaN(float64(l.p[0])) || gomath.IsNaN(float64(l.p[1])) {
				t.Errorf("%s: label %q at NaN", name, l.text)
			}
			if strings.HasPrefix(l.text, "@") {
				triggers++
				if strings.HasSuffix(l.text, "?") {
					indeterminate++
					t.Logf("indeterminate: %s: %s", name, l.text)
					if notable[name] {
						t.Errorf("%s: indeterminate trigger %s", name, l.text)
					}
				}
				if notable[name] {
					t.Logf("%s: %s at %.1fnm from the start", name, l.text, math.Distance2f(start, l.p))
				}
			}
		}
	}

	for _, icao := range []av.ICAOAirportCode{"KPHX", "KSAN", "KSFO", "KLAX", "KBUR", "KSEA", "KEWR", "KJFK", "KPBF", "KJAX"} {
		ap := db.DB.Airports[icao]
		for sidName, sid := range util.SortedMap(ap.SIDs) {
			for rwy, wps := range util.SortedMap(sid.RunwayTransitions) {
				r, ok := av.LookupRunway(db.Lookups{}, icao, rwy)
				opp, ok2 := av.LookupOppositeRunway(db.Lookups{}, icao, rwy)
				if !ok || !ok2 {
					continue
				}
				wps = withRunwayInFront(icao, rwy, r, opp, ap.Elevation,
					magneticVariation[string(icao)], wps)
				walk(string(icao)+" "+sidName+" RWY"+string(rwy), wps,
					RouteDrawContext{Departure: true, FieldElevation: ap.Elevation, ClearedAltitude: 5000})
			}
			for tr, wps := range util.SortedMap(sid.EnrouteTransitions) {
				walk(string(icao)+" "+sidName+" "+tr, wps, RouteDrawContext{})
			}
		}
		for apprName, appr := range util.SortedMap(ap.Approaches) {
			for i, wps := range appr.Waypoints {
				walk(string(icao)+" "+apprName+" "+string(rune('A'+i)), wps, RouteDrawContext{ApproachType: appr.Type})
			}
		}
	}
	t.Logf("%d routes, %d triggers, %d indeterminate", routes, triggers, indeterminate)
}

// withRunwayInFront puts the runway in front of a SID's runway transition as
// ExitRoute.initialize does: the threshold, then the midpoint, from which the
// aircraft tracks the centerline until 400' above the field and only then
// flies the transition's legs from the departure end.
func withRunwayInFront(icao av.ICAOAirportCode, rwy av.RunwayID, r, opp av.Runway, elevation int,
	magneticVariation float32, wps av.WaypointArray) av.WaypointArray {
	course := math.TrueToMagnetic(math.Heading2LL(r.Threshold, opp.Threshold), magneticVariation)
	groups := []av.WaypointActionGroup{
		{
			Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{
				Heading: int16(math.Round(float32(math.NormalizeHeading(course)))), Track: true}},
			Until: av.WaypointActionTermination{Type: av.WaypointActionAltitude,
				Altitude: elevation + 400, AtOrAbove: true},
		},
	}
	if departureEnd := string(icao) + "-" + string(rwy.Opposite()); len(wps) > 0 && wps[0].Fix == departureEnd {
		groups = append(groups, wps[0].ActionGroups()...)
		wps = wps[1:]
	}

	mid := av.Waypoint{Fix: string(rwy) + "-mid", Location: math.Lerp2f(0.5, r.Threshold, opp.Threshold)}
	mid.InitExtra().ActionGroups = groups
	return append(av.WaypointArray{{Fix: string(rwy), Location: r.Threshold}, mid}, wps...)
}

// dmeLocator locates fixes from the database, DME stations included.
type dmeLocator struct{ enroute.DBLocator }

func (dmeLocator) LocateDME(fix string) (math.Point2LL, int, bool) { return db.DB.LookupDME(fix) }
