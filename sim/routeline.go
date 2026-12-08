// sim/routeline.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"

	"github.com/mmp/vice/math"
)

// RouteLineStart is where ERAM has the aircraft on its route: abeam the target
// for a FLAT track. ERAM can't trust a free track's ground speed, so its start
// moves on along the route at filed TAS + winds.
type RouteLineStart struct {
	Pos   math.Point2LL   // on the route
	From  math.Point2LL   // start of the leg Pos is on
	Ahead []math.Point2LL // the route's points after Pos
	Free  bool            // the track was not FLAT at the last update
}

// routeLineFlatNM is how close to its route a target counts as FLAT (Vice has no
// track modes). About 5nm on the real scope.
const routeLineFlatNM = 5

// routePoints returns the cleared route, even if the pilot hasn't reacted yet.
func (ac *Aircraft) routePoints() []math.Point2LL {
	var points []math.Point2LL
	for _, wp := range ac.Nav.AssignedWaypoints() {
		if !wp.Location.IsZero() {
			points = append(points, wp.Location)
		}
	}
	return points
}

// updateRouteLineStart moves the line's start abeam a FLAT track's target, or a
// free track's on along the route by hoursFlown.
func (s *Sim) updateRouteLineStart(ac *Aircraft, hoursFlown float32) {
	route := ac.routePoints()
	start := &ac.RouteLine
	acPos := ac.Nav.FlightState.Position

	isSuffix := func(tail, list []math.Point2LL) bool {
		return len(tail) <= len(list) && slices.Equal(tail, list[len(list)-len(tail):])
	}
	switch {
	case len(route) == 0:
		*start = RouteLineStart{}
		return
	case len(start.Ahead) > 0 && isSuffix(start.Ahead, route):
		// The start is on the aircraft's leg, or past it when vectored
	case len(start.Ahead) > 0 && isSuffix(route, start.Ahead):
		// The aircraft is past the start, or went direct without an amendment,
		// which ERAM doesn't know about. Keep the route ERAM has.
	case len(start.Ahead) > 0 && slices.Contains(route, start.Ahead[0]):
		// Points added or removed (a crossing restriction, an approach), but the
		// start's next point is still on the route
		start.Ahead = route[slices.Index(route, start.Ahead[0]):]
	default:
		// First sight, or the start's next point is off the route: restart at the target
		*start = RouteLineStart{Pos: acPos, From: acPos, Ahead: route}
		return
	}

	// Legs are measured in nm on a flat projection around the target.
	nmPerLongitude := math.NMPerLongitudeAt(acPos)
	toNM := func(p math.Point2LL) [2]float32 { return math.LL2NM(p, nmPerLongitude) }
	targetNM := toNM(acPos)
	// How far along the leg (0 to 1) the point abeam the target is, and the
	// target's distance from it in nm
	abeam := func(legStart, legEnd math.Point2LL) (frac, distNM float32) {
		startNM, endNM := toNM(legStart), toNM(legEnd)
		leg := math.Sub2f(endNM, startNM)
		if lengthSq := math.Dot(leg, leg); lengthSq > 0 {
			frac = math.Clamp(math.Dot(math.Sub2f(targetNM, startNM), leg)/lengthSq, 0, 1)
		}
		return frac, math.Distance2f(targetNM, math.Lerp2f(frac, startNM, endNM))
	}

	// FLAT track: abeam the target on the nearer of this leg and the next, else on
	// the first leg further on within routeLineFlatNM. Ties keep the earlier leg,
	// for routes that double back.
	legStart := start.From
	bestLeg, bestDistNM, bestFrac := -1, float32(routeLineFlatNM), float32(0)
	for i := 0; i < len(start.Ahead) && (i < 2 || bestLeg == -1); i++ {
		if frac, distNM := abeam(legStart, start.Ahead[i]); distNM < bestDistNM {
			bestLeg, bestDistNM, bestFrac = i, distNM, frac
		}
		legStart = start.Ahead[i]
	}
	if bestLeg > 0 {
		start.From, start.Ahead = start.Ahead[bestLeg-1], start.Ahead[bestLeg:]
	}
	if bestLeg == -1 || (bestLeg == 0 && bestFrac <= 0) {
		// The aircraft may have rejoined behind a start that went on while it was
		// vectored. Look back as far as the leg from its last passed point.
		behind := route
		if wp := ac.Nav.PassedWaypoint; !wp.Location.IsZero() {
			behind = append([]math.Point2LL{wp.Location}, route...)
		}
		for i := 1; i < len(behind); i++ {
			if frac, distNM := abeam(behind[i-1], behind[i]); distNM < bestDistNM {
				bestLeg, bestDistNM, bestFrac = i, distNM, frac
				start.From, start.Ahead = behind[i-1], behind[i:]
			}
		}
	}
	if bestLeg != -1 {
		start.Free = false
		if bestFrac >= 1 && len(start.Ahead) > 1 {
			// Abeam the end of the leg, so past its point
			start.Pos, start.From, start.Ahead = start.Ahead[0], start.Ahead[0], start.Ahead[1:]
		} else {
			start.Pos = math.NM2LL(math.Lerp2f(bestFrac, toNM(start.From), toNM(start.Ahead[0])), nmPerLongitude)
		}
		return
	}

	// Free track: move on along the route at filed TAS + winds, stopping at the route's end
	start.Free = true
	groundSpeed := s.filedGroundSpeed(ac)
	for hoursFlown > 0 {
		next := start.Ahead[0]
		course := math.Heading2LL(start.Pos, next)
		speed := groundSpeed(start.Pos, course)
		distNM := math.NMDistance2LL(start.Pos, next)
		if distNM > speed*hoursFlown {
			start.Pos = math.Offset2LL(start.Pos, course, speed*hoursFlown)
			return
		}
		hoursFlown -= distNM / speed
		start.Pos, start.From = next, next
		if len(start.Ahead) == 1 {
			return
		}
		start.Ahead = start.Ahead[1:]
	}
}

// routeLinePoints returns the QU line's start and the route points after it.
func (ac *Aircraft) routeLinePoints() (math.Point2LL, []math.Point2LL) {
	if start := ac.RouteLine; len(start.Ahead) > 0 {
		return start.Pos, start.Ahead
	}
	return ac.Nav.FlightState.Position, ac.routePoints()
}
