// nav/fix_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"fmt"
	"slices"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
)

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

// TestCrossDistanceFromFixAtDirectionUnable verifies that
// CrossDistanceFromFixAt returns unable when the direction is wrong.
func TestCrossDistanceFromFixAtDirectionUnable(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	// Determine the actual approach direction (SAJUL→DETGY), then pick the opposite.
	fixLoc := f.nav.Waypoints[1].Location   // DETGY
	priorLoc := f.nav.Waypoints[0].Location // SAJUL
	approachHeading := math.TrueToMagnetic(
		math.Heading2LL(fixLoc, priorLoc),
		f.nav.FlightState.MagneticVariation,
	)
	oppositeDir := math.ShortCompass(math.OppositeHeading(approachHeading))
	dir, err := math.ParseCardinalOrdinalDirection(oppositeDir)
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	ar := av.MakeAtAltitudeRestriction(5000)
	intent := f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar, nil, f.temp())
	AssertUnable(t, intent)
}

// TestCrossDistanceFromFixAtDistanceUnable verifies that
// CrossDistanceFromFixAt returns unable when the distance exceeds the segment.
func TestCrossDistanceFromFixAtDistanceUnable(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	// Determine the correct direction.
	fixLoc := f.nav.Waypoints[1].Location
	priorLoc := f.nav.Waypoints[0].Location
	approachHeading := math.TrueToMagnetic(
		math.Heading2LL(fixLoc, priorLoc),
		f.nav.FlightState.MagneticVariation,
	)
	approachDir := math.ShortCompass(approachHeading)
	dir, err := math.ParseCardinalOrdinalDirection(approachDir)
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	// Distance of 9999 miles should exceed any segment.
	ar := av.MakeAtAltitudeRestriction(5000)
	intent := f.nav.CrossDistanceFromFixAt("DETGY", 9999, dir, &ar, nil, f.temp())
	AssertUnable(t, intent)
}

// TestCrossDistanceFromFixAtNotInRoute verifies that an unknown fix returns unable.
func TestCrossDistanceFromFixAtNotInRoute(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	ar := av.MakeAtAltitudeRestriction(5000)
	intent := f.nav.CrossDistanceFromFixAt("BOGUS", 5, math.West, &ar, nil, f.temp())
	AssertUnable(t, intent)
}

// TestCrossDistanceFromFixAtInsertsWaypoint verifies that a synthetic waypoint
// is inserted at the correct position in the route.
func TestCrossDistanceFromFixAtInsertsWaypoint(t *testing.T) {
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
	approachHeading := math.TrueToMagnetic(
		math.Heading2LL(fixLoc, priorLoc),
		f.nav.FlightState.MagneticVariation,
	)
	approachDir := math.ShortCompass(approachHeading)
	dir, err := math.ParseCardinalOrdinalDirection(approachDir)
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	wpsBefore := len(f.nav.Waypoints)
	ar := av.MakeAtAltitudeRestriction(5000)
	intent := f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar, nil, f.temp())
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable: %v", intent)
	}

	// Waypoints should have one more entry.
	if len(f.nav.Waypoints) != wpsBefore+1 {
		t.Errorf("expected %d waypoints, got %d", wpsBefore+1, len(f.nav.Waypoints))
	}

	// The synthetic waypoint should be before DETGY (at index 1).
	if f.nav.Waypoints[1].Fix[0] != '_' {
		t.Errorf("expected synthetic waypoint (underscore prefix) at index 1, got %q",
			f.nav.Waypoints[1].Fix)
	}
	if !f.nav.Waypoints[1].OnSTAR() {
		t.Errorf("expected synthetic waypoint to preserve STAR membership")
	}
	if f.nav.Waypoints[2].Fix != "DETGY" {
		t.Errorf("expected DETGY at index 2, got %q", f.nav.Waypoints[2].Fix)
	}
}

// TestCrossDistanceFromFixAtUsesDeferredWaypoints verifies that when a
// deferred route exists, the synthetic waypoint is inserted into that route
// rather than the current nav.Waypoints slice.
func TestCrossDistanceFromFixAtUsesDeferredWaypoints(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	origNavLen := len(f.nav.Waypoints)
	deferred := append([]av.Waypoint(nil), f.nav.Waypoints[1:]...)
	f.nav.DeferredNavHeading = &DeferredNavHeading{Waypoints: deferred}

	fixLoc := deferred[0].Location
	priorLoc := f.nav.FlightState.Position
	approachHeading := math.TrueToMagnetic(
		math.Heading2LL(fixLoc, priorLoc),
		f.nav.FlightState.MagneticVariation,
	)
	dir, err := math.ParseCardinalOrdinalDirection(math.ShortCompass(approachHeading))
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	ar := av.MakeAtAltitudeRestriction(5000)
	intent := f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar, nil, f.temp())
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable: %v", intent)
	}

	if len(f.nav.Waypoints) != origNavLen {
		t.Fatalf("expected nav.Waypoints length %d, got %d", origNavLen, len(f.nav.Waypoints))
	}
	if len(f.nav.DeferredNavHeading.Waypoints) != len(deferred)+1 {
		t.Fatalf("expected deferred waypoints length %d, got %d",
			len(deferred)+1, len(f.nav.DeferredNavHeading.Waypoints))
	}
	if f.nav.DeferredNavHeading.Waypoints[0].Fix[0] != '_' {
		t.Fatalf("expected synthetic waypoint inserted at deferred index 0, got %q",
			f.nav.DeferredNavHeading.Waypoints[0].Fix)
	}
	if !f.nav.DeferredNavHeading.Waypoints[0].OnSTAR() {
		t.Fatalf("expected deferred synthetic waypoint to preserve STAR membership")
	}
	if f.nav.DeferredNavHeading.Waypoints[1].Fix != "DETGY" {
		t.Fatalf("expected DETGY after synthetic waypoint, got %q",
			f.nav.DeferredNavHeading.Waypoints[1].Fix)
	}
}

func TestCrossDistanceFromFixAtIgnoresEmptyDeferredRoute(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	origNavLen := len(f.nav.Waypoints)
	f.nav.DeferredNavHeading = &DeferredNavHeading{}

	fixLoc := f.nav.Waypoints[1].Location
	priorLoc := f.nav.Waypoints[0].Location
	approachHeading := math.TrueToMagnetic(
		math.Heading2LL(fixLoc, priorLoc),
		f.nav.FlightState.MagneticVariation,
	)
	dir, err := math.ParseCardinalOrdinalDirection(math.ShortCompass(approachHeading))
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	ar := av.MakeAtAltitudeRestriction(5000)
	intent := f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar, nil, f.temp())
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable: %v", intent)
	}

	if len(f.nav.Waypoints) != origNavLen+1 {
		t.Fatalf("expected nav.Waypoints length %d, got %d", origNavLen+1, len(f.nav.Waypoints))
	}
	if len(f.nav.DeferredNavHeading.Waypoints) != 0 {
		t.Fatalf("expected empty deferred route to remain empty, got %d waypoints", len(f.nav.DeferredNavHeading.Waypoints))
	}
}

// TestCrossDistanceFromFixAtReplacement verifies that altitude and speed/mach
// synthetic waypoints are independent and replace correctly.
func TestCrossDistanceFromFixAtReplacement(t *testing.T) {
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
	approachHeading := math.TrueToMagnetic(
		math.Heading2LL(fixLoc, priorLoc),
		f.nav.FlightState.MagneticVariation,
	)
	dir, _ := math.ParseCardinalOrdinalDirection(math.ShortCompass(approachHeading))

	// 1. Initial command: both altitude and speed.
	ar1 := av.MakeAtAltitudeRestriction(8000)
	sr1 := av.MakeAtSpeedRestriction(230)
	f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar1, &sr1, f.temp())

	// Original waypoints: SAJUL, DETGY, HAUPT, KJFK (4)
	// After adding one combined synthetic waypoint: SAJUL, _DETGY/5W, DETGY, HAUPT, KJFK (5)
	if len(f.nav.Waypoints) != 5 {
		t.Fatalf("expected 5 waypoints, got %d", len(f.nav.Waypoints))
	}
	expected5 := fmt.Sprintf("_DETGY/5%s", dir.ShortString())
	if f.nav.Waypoints[1].Fix != expected5 {
		t.Errorf("expected %s at index 1, got %q", expected5, f.nav.Waypoints[1].Fix)
	}
	if f.nav.Waypoints[1].AltitudeRestriction() == nil || f.nav.Waypoints[1].SpeedRestriction() == nil {
		t.Fatalf("expected combined synthetic waypoint to carry both altitude and speed restrictions")
	}

	// 2. Update only altitude.
	ar2 := av.MakeAtAltitudeRestriction(9000)
	f.nav.CrossDistanceFromFixAt("DETGY", 7, dir, &ar2, nil, f.temp())

	// The 5-mile waypoint should retain only speed; altitude moves to the 7-mile waypoint.
	if len(f.nav.Waypoints) != 6 {
		t.Fatalf("expected 6 waypoints after altitude update, got %d", len(f.nav.Waypoints))
	}
	expected7 := fmt.Sprintf("_DETGY/7%s", dir.ShortString())
	if f.nav.Waypoints[1].Fix != expected7 {
		t.Errorf("expected %s at index 1, got %q", expected7, f.nav.Waypoints[1].Fix)
	}
	if f.nav.Waypoints[1].AltitudeRestriction() == nil || f.nav.Waypoints[1].SpeedRestriction() != nil {
		t.Fatalf("expected 7-mile waypoint to carry only altitude restriction")
	}
	if f.nav.Waypoints[2].Fix != expected5 {
		t.Errorf("expected %s at index 2, got %q", expected5, f.nav.Waypoints[2].Fix)
	}
	if f.nav.Waypoints[2].AltitudeRestriction() != nil || f.nav.Waypoints[2].SpeedRestriction() == nil {
		t.Fatalf("expected 5-mile waypoint to carry only speed restriction")
	}

	// 3. Update only speed.
	sr2 := av.MakeAtSpeedRestriction(210)
	f.nav.CrossDistanceFromFixAt("DETGY", 6, dir, nil, &sr2, f.temp())

	// The old 5-mile speed waypoint should be gone, replaced by a 6-mile speed waypoint.
	if len(f.nav.Waypoints) != 6 {
		t.Fatalf("expected 6 waypoints after speed update, got %d", len(f.nav.Waypoints))
	}
	expected6 := fmt.Sprintf("_DETGY/6%s", dir.ShortString())
	if f.nav.Waypoints[1].Fix != expected7 {
		t.Errorf("expected %s at index 1, got %q", expected7, f.nav.Waypoints[1].Fix)
	}
	if f.nav.Waypoints[2].Fix != expected6 {
		t.Errorf("expected %s at index 2, got %q", expected6, f.nav.Waypoints[2].Fix)
	}
	if f.nav.Waypoints[1].AltitudeRestriction() == nil || f.nav.Waypoints[1].SpeedRestriction() != nil {
		t.Fatalf("expected 7-mile waypoint to carry only altitude restriction")
	}
	if f.nav.Waypoints[2].AltitudeRestriction() != nil || f.nav.Waypoints[2].SpeedRestriction() == nil {
		t.Fatalf("expected 6-mile waypoint to carry only speed restriction")
	}
}

// TestCrossDistanceFromFixAtRejectsOrthogonalDirection verifies that
// orthogonal directions are rejected instead of being mapped onto the route leg.
func TestCrossDistanceFromFixAtRejectsOrthogonalDirection(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	fixLoc := f.nav.Waypoints[1].Location
	priorLoc := f.nav.Waypoints[0].Location
	approachHeading := math.TrueToMagnetic(
		math.Heading2LL(fixLoc, priorLoc),
		f.nav.FlightState.MagneticVariation,
	)
	orthogonalDir := math.ShortCompass(math.OffsetHeading(approachHeading, 90))
	dir, err := math.ParseCardinalOrdinalDirection(orthogonalDir)
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	ar := av.MakeAtAltitudeRestriction(5000)
	intent := f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar, nil, f.temp())
	AssertUnable(t, intent)
}

// TestCrossDistanceFromFixAtUsesUnderscoreNamedPriorWaypoint verifies that a
// real prior waypoint with an underscore-prefixed name is still used as the leg start.
func TestCrossDistanceFromFixAtUsesUnderscoreNamedPriorWaypoint(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	f.nav.Waypoints[0].Fix = "_THRESHOLD_HELPER"

	fixLoc := f.nav.Waypoints[1].Location
	priorLoc := f.nav.Waypoints[0].Location
	approachHeading := math.TrueToMagnetic(
		math.Heading2LL(fixLoc, priorLoc),
		f.nav.FlightState.MagneticVariation,
	)
	dir, err := math.ParseCardinalOrdinalDirection(math.ShortCompass(approachHeading))
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	ar := av.MakeAtAltitudeRestriction(5000)
	intent := f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar, nil, f.temp())
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable: %v", intent)
	}

	if len(f.nav.Waypoints) < 3 {
		t.Fatalf("expected inserted synthetic waypoint")
	}
	if !f.nav.Waypoints[1].SyntheticCrossing() {
		t.Fatalf("expected synthetic waypoint at index 1, got %q", f.nav.Waypoints[1].Fix)
	}
	if got := math.NMDistance2LL(f.nav.Waypoints[1].Location, f.nav.Waypoints[2].Location); got < 4.5 || got > 5.5 {
		t.Fatalf("expected synthetic waypoint about 5nm before DETGY on the actual leg, got %.2f", got)
	}
}

// TestCrossDMEAtRequiresVisualApproach verifies that CrossDMEAt returns
// Unable when the aircraft isn't cleared for a visual approach.
func TestCrossDMEAtRequiresVisualApproach(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	ar := av.MakeAtAltitudeRestriction(3000)
	AssertUnable(t, f.nav.CrossDMEAt(10, &ar, nil, f.temp()))

	// Also unable when an ILS approach is expected but no visual clearance.
	f.ExpectApproach("I22L")
	AssertUnable(t, f.nav.CrossDMEAt(10, &ar, nil, f.temp()))

	// And unable when cleared for a non-visual approach whose ID happens to
	// start with "V" (e.g., a VOR approach) — the check must be type-based,
	// not a brittle prefix match.
	f.nav.Approach.Assigned = &av.Approach{
		Id:     "V22L",
		Type:   av.VORApproach,
		Runway: "22L",
	}
	f.nav.Approach.AssignedId = "V22L"
	f.nav.Approach.Cleared = true
	AssertUnable(t, f.nav.CrossDMEAt(10, &ar, nil, f.temp()))
}

// TestCrossDMEAtOutOfRange verifies that distances outside [1, 30] are rejected.
func TestCrossDMEAtOutOfRange(t *testing.T) {
	f := setupClearedVisual(t, "22L")
	ar := av.MakeAtAltitudeRestriction(3000)
	AssertUnable(t, f.nav.CrossDMEAt(0, &ar, nil, f.temp()))
	AssertUnable(t, f.nav.CrossDMEAt(-5, &ar, nil, f.temp()))
	AssertUnable(t, f.nav.CrossDMEAt(31, &ar, nil, f.temp()))
}

// TestCrossDMEAtInsertsWaypoint verifies that a synthetic DME waypoint is
// inserted at the correct distance from the threshold along the approach route.
func TestCrossDMEAtInsertsWaypoint(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	ar := av.MakeAtAltitudeRestriction(3000)
	intent := f.nav.CrossDMEAt(5, &ar, nil, f.temp())
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable: %v", intent)
	}

	idx := -1
	for i, wp := range f.nav.Waypoints {
		if wp.Fix == "_22L_5DME" {
			idx = i
			break
		}
	}
	if idx == -1 {
		t.Fatalf("synthetic _22L_5DME waypoint not inserted; route: %v", waypointFixes(f.nav.Waypoints))
	}
	if !f.nav.Waypoints[idx].SyntheticCrossing() {
		t.Errorf("expected synthetic waypoint flag on _22L_5DME")
	}
	if !f.nav.Waypoints[idx].OnApproach() {
		t.Errorf("expected OnApproach flag on _22L_5DME")
	}
	if ar := f.nav.Waypoints[idx].AltitudeRestriction(); ar == nil || ar.Range[0] != 3000 {
		t.Errorf("expected 3000 altitude restriction on synthetic waypoint")
	}

	threshold := f.nav.Waypoints[len(f.nav.Waypoints)-2].Location
	if d := math.NMDistance2LL(f.nav.Waypoints[idx].Location, threshold); d < 4.5 || d > 5.5 {
		t.Errorf("expected synthetic waypoint ~5nm from threshold, got %.2f", d)
	}
}

// TestCrossDMEAtExtrapolates verifies that dist beyond the route length
// causes the synthetic waypoint to be extrapolated past wp[0].
func TestCrossDMEAtExtrapolates(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	ar := av.MakeAtAltitudeRestriction(4000)
	intent := f.nav.CrossDMEAt(15, &ar, nil, f.temp())
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable: %v", intent)
	}

	if f.nav.Waypoints[0].Fix != "_22L_15DME" {
		t.Fatalf("expected _22L_15DME at index 0, got %q", f.nav.Waypoints[0].Fix)
	}
	threshold := f.nav.Waypoints[len(f.nav.Waypoints)-2].Location
	if d := math.NMDistance2LL(f.nav.Waypoints[0].Location, threshold); d < 14.5 || d > 15.5 {
		t.Errorf("expected extrapolated waypoint ~15nm from threshold, got %.2f", d)
	}
}

// TestCrossDMEAtReplacement verifies that altitude- and speed-only synthetic
// DME waypoints replace cleanly and independently.
func TestCrossDMEAtReplacement(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	ar1 := av.MakeAtAltitudeRestriction(3000)
	sr1 := av.MakeAtSpeedRestriction(210)
	f.nav.CrossDMEAt(5, &ar1, &sr1, f.temp())

	// One combined synthetic for 5 DME with both restrictions.
	found := slicesIndex(f.nav.Waypoints, "_22L_5DME")
	if found < 0 {
		t.Fatalf("expected _22L_5DME, got %v", waypointFixes(f.nav.Waypoints))
	}
	if f.nav.Waypoints[found].AltitudeRestriction() == nil || f.nav.Waypoints[found].SpeedRestriction() == nil {
		t.Fatalf("expected 5 DME waypoint to carry both restrictions")
	}

	// Update only altitude at a different distance → new 7 DME waypoint
	// carries altitude; 5 DME waypoint retains only speed.
	ar2 := av.MakeAtAltitudeRestriction(4000)
	f.nav.CrossDMEAt(7, &ar2, nil, f.temp())

	five := slicesIndex(f.nav.Waypoints, "_22L_5DME")
	seven := slicesIndex(f.nav.Waypoints, "_22L_7DME")
	if five < 0 || seven < 0 {
		t.Fatalf("expected both _22L_5DME and _22L_7DME, got %v", waypointFixes(f.nav.Waypoints))
	}
	if seven >= five {
		t.Errorf("expected _22L_7DME (farther from threshold) before _22L_5DME in route")
	}
	if f.nav.Waypoints[seven].AltitudeRestriction() == nil || f.nav.Waypoints[seven].SpeedRestriction() != nil {
		t.Errorf("expected 7 DME to carry only altitude")
	}
	if f.nav.Waypoints[five].AltitudeRestriction() != nil || f.nav.Waypoints[five].SpeedRestriction() == nil {
		t.Errorf("expected 5 DME to carry only speed")
	}

	// Replace the speed at a new 6 DME; the 5 DME speed-only waypoint should disappear.
	sr2 := av.MakeAtSpeedRestriction(190)
	f.nav.CrossDMEAt(6, nil, &sr2, f.temp())

	if idx := slicesIndex(f.nav.Waypoints, "_22L_5DME"); idx >= 0 {
		t.Errorf("expected _22L_5DME to be removed, got %v", waypointFixes(f.nav.Waypoints))
	}
	if idx := slicesIndex(f.nav.Waypoints, "_22L_6DME"); idx < 0 {
		t.Errorf("expected _22L_6DME after speed replacement")
	}
}

// TestCrossDMEAtShortRouteAfterDeletion verifies that reissuing a CDME
// command when the remaining route is just [existing_DME_synthetic, threshold]
// — which happens after the aircraft has passed all prior visual waypoints —
// returns Unable instead of panicking.
func TestCrossDMEAtShortRouteAfterDeletion(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	ar1 := av.MakeAtAltitudeRestriction(3000)
	if _, ok := f.nav.CrossDMEAt(5, &ar1, nil, f.temp()).(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable on first CDME")
	}

	// Simulate the aircraft having passed all prior waypoints: route is
	// reduced to just the synthetic DME waypoint, the threshold, and the
	// arrival airport.
	dmeIdx := slicesIndex(f.nav.Waypoints, "_22L_5DME")
	if dmeIdx < 0 {
		t.Fatalf("expected _22L_5DME in route")
	}
	threshold := len(f.nav.Waypoints) - 2
	airport := len(f.nav.Waypoints) - 1
	f.nav.Waypoints = []av.Waypoint{f.nav.Waypoints[dmeIdx], f.nav.Waypoints[threshold], f.nav.Waypoints[airport]}

	// Reissue altitude-only CDME: the deletion pass removes the 5 DME
	// synthetic (alt was its only restriction), leaving just the threshold.
	// Must return Unable, not panic.
	ar2 := av.MakeAtAltitudeRestriction(2500)
	AssertUnable(t, f.nav.CrossDMEAt(7, &ar2, nil, f.temp()))
}

// TestCrossDMEAtUsesDeferredWaypoints verifies the synthetic waypoint is
// inserted into DeferredNavHeading.Waypoints when present.
func TestCrossDMEAtUsesDeferredWaypoints(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	origLen := len(f.nav.Waypoints)
	deferred := append([]av.Waypoint(nil), f.nav.Waypoints...)
	f.nav.DeferredNavHeading = &DeferredNavHeading{Waypoints: deferred}

	ar := av.MakeAtAltitudeRestriction(3000)
	if _, ok := f.nav.CrossDMEAt(5, &ar, nil, f.temp()).(speech.UnableIntent); ok {
		t.Fatalf("unexpected unable")
	}

	if len(f.nav.Waypoints) != origLen {
		t.Errorf("expected nav.Waypoints untouched (len %d), got %d", origLen, len(f.nav.Waypoints))
	}
	if slicesIndex(f.nav.DeferredNavHeading.Waypoints, "_22L_5DME") < 0 {
		t.Errorf("expected _22L_5DME in deferred route, got %v",
			waypointFixes(f.nav.DeferredNavHeading.Waypoints))
	}
}

func slicesIndex(wps []av.Waypoint, name string) int {
	for i, wp := range wps {
		if wp.Fix == name {
			return i
		}
	}
	return -1
}
