// sim/routeline_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
)

// The test route runs south from 5nm south of the aircraft: ONE, then a
// mile on to each of TWO, THREE, FOUR and KJFK.

// A vectored aircraft's line start keeps to the route at filed TAS (radar ground
// speed if none is filed), passes fixes the aircraft doesn't, and stops at the
// route's end.
func TestRouteLineStartFreeTrack(t *testing.T) {
	for _, tc := range []struct {
		name              string
		filedTAS, radarGS int
	}{
		{"filed", 390, 200},
		{"no filed speed", 0, 390},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ac := makeFlightPlanDirectSim()
			route := ac.routePoints()
			s.updateRouteLineStart(ac, 1./3600) // first sight: at the target
			if ac.RouteLine.Pos != ac.Nav.FlightState.Position || len(ac.RouteLine.Ahead) != len(route) {
				t.Fatalf("start %v, %d points ahead; want the target and the whole route", ac.RouteLine.Pos,
					len(ac.RouteLine.Ahead))
			}

			// 6nm east of the route, too far for FLAT. 390 knots in calm air for a
			// minute is 6.5nm: past ONE and TWO, halfway to THREE.
			ac.FlightPlan.CruiseSpeed = tc.filedTAS
			ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
			ac.Nav.FlightState.GS = float32(tc.radarGS)
			s.updateRouteLineStart(ac, 1./60)
			want := math.Offset2LL(route[1], 180, 0.5)
			if d := math.NMDistance2LL(ac.RouteLine.Pos, want); d > 0.05 || len(ac.RouteLine.Ahead) != 3 {
				t.Errorf("start %.2fnm from halfway TWO to THREE with %d points ahead, want there with THREE FOUR KJFK ahead",
					d, len(ac.RouteLine.Ahead))
			}

			// The vectored aircraft hasn't passed ONE, but the line starts past it
			start, ahead := ac.routeLinePoints()
			if ac.Nav.Waypoints[0].Fix != "ONE" || start != ac.RouteLine.Pos || len(ahead) != 3 {
				t.Errorf("line starts at %v with %d points ahead, the aircraft next at %s", start, len(ahead),
					ac.Nav.Waypoints[0].Fix)
			}

			// A crossing restriction adds a point between FOUR and KJFK.
			// The start stays where it is.
			cross := av.Waypoint{Fix: "_CROSSING", Location: math.Offset2LL(route[3], 180, 0.5)}
			ac.Nav.Waypoints = slices.Insert(ac.Nav.Waypoints, 4, cross)
			pos := ac.RouteLine.Pos
			s.updateRouteLineStart(ac, 0)
			if want := []math.Point2LL{route[2], route[3], cross.Location, route[4]}; ac.RouteLine.Pos != pos ||
				!slices.Equal(ac.RouteLine.Ahead, want) {
				t.Errorf("start %v with %v ahead, want %v with %v ahead", ac.RouteLine.Pos, ac.RouteLine.Ahead, pos, want)
			}

			// Two more minutes reach KJFK, the route's end, where it stays
			s.updateRouteLineStart(ac, 2./60)
			s.updateRouteLineStart(ac, 1./60)
			if start, ahead := ac.routeLinePoints(); start != route[4] || len(ahead) != 1 || !ac.RouteLine.Free {
				t.Errorf("start %v with %d points ahead, free %v; want KJFK %v, free", start, len(ahead),
					ac.RouteLine.Free, route[4])
			}
		})
	}
}

// A FLAT track's line start goes abeam the target, whatever its speed.
func TestRouteLineStartFlatTrack(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	route := ac.routePoints()
	s.updateRouteLineStart(ac, 1./3600)

	// 4nm east of the route, halfway from TWO to THREE, slower than filed
	abeam := math.Offset2LL(route[1], 180, 0.5)
	ac.FlightPlan.CruiseSpeed = 390
	ac.Nav.FlightState.Position = math.Offset2LL(abeam, 90, 4)
	ac.Nav.FlightState.GS = 60
	// The start only looks at its leg and the next, so it takes two updates:
	// past ONE and TWO, then abeam the target.
	for range 2 {
		s.updateRouteLineStart(ac, 1./3600)
	}
	if d := math.NMDistance2LL(ac.RouteLine.Pos, abeam); d > 0.05 || ac.RouteLine.Free {
		t.Errorf("start %.2fnm from abeam the target, free %v; want abeam it, FLAT", d, ac.RouteLine.Free)
	}
}

// A target rejoining its route ahead of a free track's line start is FLAT again,
// with the start abeam it.
func TestRouteLineStartRejoin(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	// Points 20nm apart, so the target rejoins two legs ahead of the start
	one := ac.Nav.Waypoints[0].Location
	ac.Nav.Waypoints = ac.Nav.Waypoints[:4]
	for i := range ac.Nav.Waypoints {
		ac.Nav.Waypoints[i].Location = math.Offset2LL(one, 180, float32(20*i))
	}
	ac.FlightPlan.CruiseSpeed = 390
	ac.Nav.FlightState.Position = one
	s.updateRouteLineStart(ac, 1./3600)

	// Vectored 10nm off the route
	ac.Nav.FlightState.Position = math.Offset2LL(math.Offset2LL(one, 180, 10), 90, 10)
	s.updateRouteLineStart(ac, 1./60)
	if !ac.RouteLine.Free {
		t.Fatalf("start %.1fnm from ONE, FLAT; want free", math.NMDistance2LL(ac.RouteLine.Pos, one))
	}

	// Back on the route between THREE and FOUR, 50nm from ONE
	ac.Nav.FlightState.Position = math.Offset2LL(one, 180, 50)
	s.updateRouteLineStart(ac, 1./3600)
	if d := math.NMDistance2LL(ac.RouteLine.Pos, ac.Nav.FlightState.Position); d > 0.05 || ac.RouteLine.Free {
		t.Errorf("start %.1fnm from the target, free %v; want abeam it, FLAT", d, ac.RouteLine.Free)
	}
}

// A target rejoining behind a free track's line start, on the leg from its last
// passed point, is FLAT again with the start abeam it.
func TestRouteLineStartRejoinBehind(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	// Points 10nm apart
	one := ac.Nav.Waypoints[0].Location
	ac.Nav.Waypoints = ac.Nav.Waypoints[:4]
	for i := range ac.Nav.Waypoints {
		ac.Nav.Waypoints[i].Location = math.Offset2LL(one, 180, float32(10*i))
	}
	ac.FlightPlan.CruiseSpeed = 390
	ac.Nav.FlightState.Position = one
	s.updateRouteLineStart(ac, 1./3600)

	// Past ONE, then vectored 10nm off for three minutes; the start goes 19.5nm, past TWO
	ac.Nav.PassedWaypoint, ac.Nav.Waypoints = ac.Nav.Waypoints[0], ac.Nav.Waypoints[1:]
	ac.Nav.FlightState.Position = math.Offset2LL(one, 90, 10)
	s.updateRouteLineStart(ac, 3./60)

	// Back on the route 6nm past ONE, 4nm before TWO
	ac.Nav.FlightState.Position = math.Offset2LL(one, 180, 6)
	s.updateRouteLineStart(ac, 1./3600)
	if d := math.NMDistance2LL(ac.RouteLine.Pos, ac.Nav.FlightState.Position); d > 0.05 || ac.RouteLine.Free {
		t.Errorf("start %.1fnm from the target, free %v; want abeam it, FLAT", d, ac.RouteLine.Free)
	}
}

// QU direct restarts the line at the target and sends the scope the amended route
// from there.
func TestRouteLineStartAmended(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	s.updateRouteLineStart(ac, 1./3600)
	ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
	ac.Nav.FlightState.GS = 360
	s.updateRouteLineStart(ac, 1./60)

	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()
	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, false); err != nil {
		t.Fatal(err)
	}
	route := ac.routePoints()
	var line []math.Point2LL
	for _, e := range sub.Get() {
		if e.Type == FlightPlanDirectEvent {
			line = e.WaypointInfo
		}
	}
	if want := append([]math.Point2LL{ac.Nav.FlightState.Position}, route...); !slices.Equal(line, want) {
		t.Errorf("QU THREE drew %v, want from the target through %v", line, route)
	}

	s.updateRouteLineStart(ac, 1./3600)
	if ac.RouteLine.Pos != ac.Nav.FlightState.Position {
		t.Errorf("start %v after QU THREE, want the target %v", ac.RouteLine.Pos, ac.Nav.FlightState.Position)
	}
}

// A FLAT track's route line starts at the radar ground speed and a free track's
// at the filed one.
func TestRouteLineGroundSpeed(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	ac.FlightPlan.CruiseSpeed = 240
	ac.Nav.FlightState.GS = 480
	s.updateRouteLineStart(ac, 1./3600) // first sight
	s.updateRouteLineStart(ac, 1./3600) // on the route, so FLAT
	if gs := s.routeLineGroundSpeed(ac)(ac.Nav.FlightState.Position, 180, 0); math.Abs(gs-480) > 0.5 {
		t.Errorf("FLAT track: the line starts at %v knots, want the radar 480", gs)
	}

	// Turned 6nm off the route: a free track
	ac.Nav.FlightState.Position = math.Offset2LL(ac.Nav.FlightState.Position, 90, 6)
	s.updateRouteLineStart(ac, 1./3600)
	if gs := s.routeLineGroundSpeed(ac)(ac.Nav.FlightState.Position, 180, 0); math.Abs(gs-240) > 0.5 {
		t.Errorf("free track: the line starts at %v knots, want the filed 240", gs)
	}
}
