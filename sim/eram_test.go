// sim/eram_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
)

// flightPlanDirectOrigin is where ONE is in makeFlightPlanDirectSim: an FRD
// needs the magnetic variation where its fix is, which vice only has for
// North America.
var flightPlanDirectOrigin = math.Point2LL{-73.5, 40.5}

// makeFlightPlanDirectSim returns a sim with one associated aircraft on its
// own navigation along ONE TWO THREE FOUR to KJFK, 5nm north of ONE and on
// the frequency of the controller at E2ETCW, with its check-in still pending.
// ALPHA is a scenario fix off the route.
func makeFlightPlanDirectSim() (*Sim, *Aircraft) {
	o := flightPlanDirectOrigin
	s := NewTestSim(testLogger())
	s.State.NmPerLongitude = math.NMPerLongitudeAt(o)
	s.State.Fixes = map[string]math.Point2LL{"ALPHA": {o[0] + 0.1, o[1] + 0.2}}

	ac := MakeTestAircraft("AAL123", "22L")
	ac.Nav.Approach = nav.Approach{}
	ac.Nav.FlightState.Position = math.Point2LL{o[0], o[1] + 5.0/60}
	for i, fix := range []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"} {
		ac.Nav.Waypoints = append(ac.Nav.Waypoints, av.Waypoint{Fix: fix, Location: math.Point2LL{o[0], o[1] - float32(i)/60}})
	}
	ac.AssociateFlightPlan(&FlightPlan{ACID: "AAL123", ArrivalAirport: "KJFK", TrackingController: "125.0",
		OwningTCW: E2ETCW()})
	s.Aircraft[ac.ADSBCallsign] = ac

	s.PendingContacts["125.0"] = []PendingContact{{ADSBCallsign: ac.ADSBCallsign, TCP: "125.0",
		Type: PendingTransmissionArrival, ReadyTime: s.State.SimTime.Add(time.Minute)}}
	return s, ac
}

// routeFixes returns the fixes of the route the aircraft has been cleared on,
// which a direct-to it hasn't yet reacted to may have replaced.
func routeFixes(ac *Aircraft) []string {
	return util.MapSlice(ac.Nav.AssignedWaypoints(), func(wp av.Waypoint) string { return wp.Fix })
}

// presentPositionFRD returns the FRD FlightPlanDirect should start the flight
// plan's route with: the aircraft's position off ONE, 5nm away.
func presentPositionFRD(t *testing.T, ac *Aircraft) string {
	frd, ok := db.FormatFRD("ONE", flightPlanDirectOrigin, ac.Position())
	if !ok || !strings.HasSuffix(frd, "005") {
		t.Fatalf("FRD for the aircraft's position is %q", frd)
	}
	return frd
}

// TestSendRouteCoordinates checks the route lines QU draws. None of the
// route's points are fixes or navaids in the database, as with the latitude
// and longitude points and FRDs of filed routes.
func TestSendRouteCoordinates(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	ac.Nav.FlightState.GS = 225
	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()
	qu := func(minutes int) Event {
		t.Helper()
		if err := s.SendRouteCoordinates(E2ETCW(), "AAL123", minutes); err != nil {
			t.Fatal(err)
		}
		events := sub.Get()
		i := slices.IndexFunc(events, func(e Event) bool { return e.Type == FixCoordinatesEvent })
		if i == -1 {
			t.Fatalf("QU %d posted no route coordinates", minutes)
		}
		return events[i]
	}

	route := util.MapSlice(ac.Nav.Waypoints, func(wp av.Waypoint) math.Point2LL { return wp.Location })
	if e := qu(-1); !slices.Equal(e.WaypointInfo, route) || e.RouteTruncated {
		t.Errorf("QU /M drew %v, truncated %v, want the whole route %v", e.WaypointInfo, e.RouteTruncated, route)
	}

	// No filed TAS, so radar ground speed.
	// Two minutes at 225 knots is 7.5nm, 5nm to ONE, a mile on to each of
	// TWO and THREE and half a mile toward FOUR. The line is cut short of
	// the route's end, so the scope draws no X.
	want := math.Offset2LL(route[2], 180, 0.5)
	e := qu(2)
	if got := e.WaypointInfo; len(got) != 4 || !slices.Equal(got[:3], route[:3]) ||
		math.NMDistance2LL(got[3], want) > 0.05 || !e.RouteTruncated {
		t.Errorf("QU 2 drew %v, truncated %v, want ONE TWO THREE and the end at %v, truncated", got, e.RouteTruncated, want)
	}

	// Three minutes is 11.25nm, past the end of the 9nm route
	if e := qu(3); !slices.Equal(e.WaypointInfo, route) || e.RouteTruncated {
		t.Errorf("QU 3 drew %v, truncated %v, want the whole route %v", e.WaypointInfo, e.RouteTruncated, route)
	}

	// Calm air. Radar 480 fading to filed 240 averages 440 knots over the
	// first minute: 7.33nm, a third of a mile past THREE.
	ac.FlightPlan.CruiseSpeed = 240
	ac.Nav.FlightState.GS = 480
	want = math.Offset2LL(route[2], 180, 1./3)
	if got := qu(1).WaypointInfo; len(got) != 4 || math.NMDistance2LL(got[3], want) > 0.05 {
		t.Errorf("QU 1 from a radar 480 knots drew %v, want the end at %v", got, want)
	}

	// Radar 60 fading to filed 120: 4.5nm in the fade, then 2nm, half a mile past TWO
	ac.FlightPlan.CruiseSpeed = 120
	ac.Nav.FlightState.GS = 60
	want = math.Offset2LL(route[1], 180, 0.5)
	if got := qu(4).WaypointInfo; len(got) != 3 || math.NMDistance2LL(got[2], want) > 0.05 {
		t.Errorf("QU 4 from a radar 60 knots drew %v, want the end at %v", got, want)
	}
}

// TestFlightPlanDirect checks that QU ALPHA THREE amends the route to ALPHA
// THREE FOUR KJFK, with the flight plan's route starting at an FRD off ONE and
// leaving off the destination, as flight plan routes do, and,
// when the controller asks for it, clears the pilot direct: the pilot reads
// it back and doesn't check in again afterward.
func TestFlightPlanDirect(t *testing.T) {
	for _, issueDirect := range []bool{false, true} {
		s, ac := makeFlightPlanDirectSim()
		frd := presentPositionFRD(t, ac)
		sub := s.eventStream.Subscribe()

		callsign, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA", "THREE"}, issueDirect, NoCommandOverride)
		events := sub.Get()
		sub.Unsubscribe()
		if err != nil {
			t.Fatalf("issueDirect %v: %v", issueDirect, err)
		}

		if got := routeFixes(ac); !slices.Equal(got, []string{"ALPHA", "THREE", "FOUR", "KJFK"}) {
			t.Errorf("issueDirect %v: route is %v, want [ALPHA THREE FOUR KJFK]", issueDirect, got)
		}
		if route, want := ac.FlightPlan.Route, "/. "+frd+" ALPHA THREE FOUR"; route != want {
			t.Errorf("issueDirect %v: flight plan route is %q, want %q", issueDirect, route, want)
		}
		spoke := slices.ContainsFunc(events, func(e Event) bool {
			return e.Type == RadioTransmissionEvent && e.ADSBCallsign == "AAL123"
		})
		if spoke != issueDirect || (readback != "") != issueDirect {
			t.Errorf("issueDirect %v: readback %q, transmission posted %v", issueDirect, readback, spoke)
		}
		if issueDirect && callsign != "AAL123" {
			t.Errorf("readback is attributed to %q", callsign)
		}
		if pending := s.hasPendingCheckIn(ac.ADSBCallsign); pending == issueDirect {
			t.Errorf("issueDirect %v: check-in still pending %v", issueDirect, pending)
		}
	}
}

// TestFlightPlanDirectNeedsTrackControl checks that a controller without
// control of the track can't amend its route, and that one who has it but
// isn't talking to the pilot amends it without a radio call.
func TestFlightPlanDirectNeedsTrackControl(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	delete(s.PrivilegedTCWs, E2ETCW())
	ac.FlightPlan.TrackingController, ac.FlightPlan.OwningTCW = "126.0", "OTHER"

	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, true, NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Errorf("amending another controller's track: got %v, want ErrOtherControllerHasTrack", err)
	}
	if got := routeFixes(ac); !slices.Equal(got, []string{"ONE", "TWO", "THREE", "FOUR", "KJFK"}) {
		t.Errorf("refused amendment changed the route to %v", got)
	}

	// With command override (/OK), a controller without track control can amend
	// the route; the pilot is on another frequency so no radio call is made.
	ac.ControllerFrequency = "126.0"
	if _, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA", "FOUR"}, true, WithCommandOverride); err != nil {
		t.Fatalf("amending another controller's track with override: %v", err)
	} else if readback != "" {
		t.Errorf("override amendment on another frequency read back %q", readback)
	}
	if got := routeFixes(ac); !slices.Equal(got, []string{"ALPHA", "FOUR", "KJFK"}) {
		t.Errorf("override route is %v, want [ALPHA FOUR KJFK]", got)
	}

	// Restore route and verify own-track amendment without override.
	s, ac = makeFlightPlanDirectSim()
	delete(s.PrivilegedTCWs, E2ETCW())
	ac.FlightPlan.TrackingController, ac.FlightPlan.OwningTCW = "125.0", E2ETCW()
	ac.ControllerFrequency = "126.0"
	_, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"THREE"}, true, NoCommandOverride)
	if err != nil {
		t.Fatalf("amending own track: %v", err)
	}
	if got := routeFixes(ac); !slices.Equal(got, []string{"THREE", "FOUR", "KJFK"}) {
		t.Errorf("route is %v, want [THREE FOUR KJFK]", got)
	}
	if readback != "" {
		t.Errorf("pilot on another frequency read back %q", readback)
	}
}

// TestFlightPlanDirectToLocation checks that QU can take the aircraft through
// a location given as an FRD off a scenario fix, which ends up in the flight
// plan's route as entered.
func TestFlightPlanDirectToLocation(t *testing.T) {
	s, ac := makeFlightPlanDirectSim()
	frd := presentPositionFRD(t, ac)

	if _, _, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA090030", "FOUR"}, false, NoCommandOverride); err != nil {
		t.Fatal(err)
	}
	if wp := ac.Nav.Waypoints[0]; wp.Fix != "ALPHA090030" {
		t.Errorf("first waypoint is %s, want ALPHA090030", wp.Fix)
	} else if d := math.NMDistance2LL(wp.Location, s.State.Fixes["ALPHA"]); math.Abs(d-30) > 0.3 {
		t.Errorf("ALPHA090030 is %.1fnm from ALPHA", d)
	}
	if route, want := ac.FlightPlan.Route, "/. "+frd+" ALPHA090030 FOUR"; route != want {
		t.Errorf("flight plan route is %q, want %q", route, want)
	}
}

// TestFlightPlanDirectAmendsPendingRoute checks that QU amends the route of a
// direct-to the pilot hasn't reacted to yet, which is what the aircraft will
// fly: the pilot can then be cleared direct to the amendment's first fix, and
// the amendment isn't lost when the earlier clearance takes effect.
func TestFlightPlanDirectAmendsPendingRoute(t *testing.T) {
	for _, issueDirect := range []bool{false, true} {
		s, ac := makeFlightPlanDirectSim()
		if _, err := s.DirectFix(E2ETCW(), ac.ADSBCallsign, "TWO", av.TurnClosest, 0); err != nil {
			t.Fatal(err)
		}

		_, readback, err := s.FlightPlanDirect(E2ETCW(), "AAL123", []string{"ALPHA", "THREE"}, issueDirect, NoCommandOverride)
		if err != nil {
			t.Fatalf("issueDirect %v: %v", issueDirect, err)
		}
		if got := routeFixes(ac); !slices.Equal(got, []string{"ALPHA", "THREE", "FOUR", "KJFK"}) {
			t.Errorf("issueDirect %v: cleared route is %v, want [ALPHA THREE FOUR KJFK]", issueDirect, got)
		}
		if strings.Contains(readback, "unable") {
			t.Errorf("issueDirect %v: pilot read back %q", issueDirect, readback)
		}
	}
}

// TestLocalArrival checks which flights STARS turns from departures into
// arrivals when they are acquired: those whose exit fix is an airport the
// sim lands IFR flights at and that the departure airport's TRACON works.
func TestLocalArrival(t *testing.T) {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		TRACONs: map[string]db.TRACON{"T75": {}},
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KDEP": {Id: "KDEP", LocalCode: "DEP", TRACON: "T75"},
			"KLCL": {Id: "KLCL", LocalCode: "LCL", TRACON: "T75"},
			"KNOA": {Id: "KNOA", LocalCode: "NOA", TRACON: "T75"}, // no approaches
			"KOTH": {Id: "KOTH", LocalCode: "OTH", TRACON: "OTH"}, // another TRACON's
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	s := NewTestSim(testLogger())
	s.State.Facility = "T75"
	approaches := map[string]*av.Approach{"I30": {}}
	s.State.Airports = map[av.ICAOAirportCode]*av.Airport{
		"KDEP": {Approaches: approaches},
		"KLCL": {Approaches: approaches},
		"KNOA": {},
		"KOTH": {Approaches: approaches},
	}

	for _, tc := range []struct {
		facility string
		exit     string
		local    bool
	}{
		{"T75", "LCL", true},
		{"T75", "NOA", false},
		{"T75", "OTH", false},
		{"T75", "GATE", false},
		{"ZMP", "LCL", false}, // a center scenario has no STARS
	} {
		s.State.Facility = tc.facility
		fp := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, DepartureAirport: "KDEP", ExitFix: tc.exit}
		s.associateFlightPlan(&Aircraft{}, fp)
		want := util.Select(tc.local, av.FlightTypeArrival, av.FlightTypeDeparture)
		if fp.TypeOfFlight != want || fp.LocalArrival != tc.local {
			t.Errorf("%s, exit %s: type %v, local arrival %v; want %v, %v", tc.facility, tc.exit,
				fp.TypeOfFlight, fp.LocalArrival, want, tc.local)
		}
	}

	// A plan that a controller entered names its departure airport only by
	// its entry fix.
	s.State.Facility = "T75"
	entered := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "DEP", ExitFix: "LCL"}
	s.associateFlightPlan(&Aircraft{}, entered)
	if entered.TypeOfFlight != av.FlightTypeArrival || !entered.LocalArrival {
		t.Errorf("entered plan: type %v, local arrival %v; want an arrival", entered.TypeOfFlight, entered.LocalArrival)
	}

	// An arrival plan is left as it is.
	fp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, DepartureAirport: "KDEP", ExitFix: "LCL"}
	s.associateFlightPlan(&Aircraft{}, fp)
	if fp.LocalArrival {
		t.Error("arrival plan marked as a local arrival")
	}
}

// TestDeriveERAMFixPairNormalizesFix verifies that a coordination fix an
// arts_coordination rule names in full is stored on the flight plan as the
// 3-character id flight plans carry, so that the fix pairs, adapted fix
// criteria, and airspace awareness rules matching against it can.
func TestDeriveERAMFixPairNormalizesFix(t *testing.T) {
	coordSim := func(points map[string]SignificantPoint, fix string) *Sim {
		s := NewTestSim(testLogger())
		s.State.ERAMCoordination = &enroute.Coordination{
			Coord: &enroute.ArtsCoordEntry{
				RouteBased: []enroute.RouteRule{{Type: "string", ID: fix, DefaultFix: fix}},
			},
		}
		s.State.FacilityAdaptation = FacilityAdaptation{SignificantPoints: points}
		return s
	}

	for _, tc := range []struct {
		name   string
		points map[string]SignificantPoint
		fix    string
		want   string
	}{
		{"adapted short name", map[string]SignificantPoint{"BOSOX": {ShortName: "BOX"}}, "BOSOX", "BOX"},
		{"short name defaults to the first three characters",
			map[string]SignificantPoint{"ROBUCC": {}}, "ROBUCC", "ROB"},
		{"unadapted fix is left alone", nil, "ROBUCC", "ROBUCC"},
		{"already a 3-character id", map[string]SignificantPoint{"PVD": {}}, "PVD", "PVD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := coordSim(tc.points, tc.fix)

			ac := &Aircraft{DepartureAirport: "KBOS", ArrivalAirport: "KORD"}
			fp := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, Route: tc.fix}
			if res := s.deriveERAMFixPair(fp, ac); !res.OK || res.Fix != tc.want {
				t.Errorf("departure: got fix=%q ok=%v, want %q/true", res.Fix, res.OK, tc.want)
			}
			if fp.ExitFix != tc.want {
				t.Errorf("departure ExitFix = %q, want %q", fp.ExitFix, tc.want)
			}

			// An arrival's coordination fix lands on the entry side and is
			// normalized the same way.
			arrAc := &Aircraft{DepartureAirport: "KORD", ArrivalAirport: "KBOS"}
			arrFp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, Route: tc.fix}
			s.deriveERAMFixPair(arrFp, arrAc)
			if arrFp.EntryFix != tc.want {
				t.Errorf("arrival EntryFix = %q, want %q", arrFp.EntryFix, tc.want)
			}
		})
	}
}

// TestAssignedLevelForCoord verifies that ARTS coordination's "Assigned"
// altitude compares against the flight's actual operational level rather than
// always falling back to filed cruise, per fixPairLevel, when
// FlightPlan.AssignedAltitude hasn't been set yet (as for a TRACON-facility
// spawn).
func TestAssignedLevelForCoord(t *testing.T) {
	// Departures are unaffected: same as fixPairLevel (requested altitude).
	depFp := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, RequestedAltitude: 24000, AssignedAltitude: 10000}
	if got := assignedLevelForCoord(depFp, &Aircraft{}); got != 240 {
		t.Errorf("departure = %d, want 240 (fixPairLevel unchanged)", got)
	}

	// Arrival with AssignedAltitude already known (an ERAM-facility spawn) uses it directly.
	arrFp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, AssignedAltitude: 11000, RequestedAltitude: 35000}
	if got := assignedLevelForCoord(arrFp, &Aircraft{}); got != 110 {
		t.Errorf("arrival with AssignedAltitude = %d, want 110", got)
	}

	// Arrival with no AssignedAltitude (a TRACON-facility spawn) but a
	// waypoint altitude restriction derives the nav/route level instead of
	// falling back to filed cruise.
	wp := av.Waypoint{Fix: "FIXXX"}
	wp.SetAltitudeRestriction(av.MakeAtOrBelowAltitudeRestriction(8000))
	noAssignedFp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, RequestedAltitude: 35000}
	ac := &Aircraft{Nav: nav.Nav{
		Instructions: nav.Instructions{
			Waypoints: av.WaypointArray{wp},
		},
		FlightState: nav.FlightState{Altitude: 12000},
	}}
	if got := assignedLevelForCoord(noAssignedFp, ac); got != 80 {
		t.Errorf("arrival with restriction, no AssignedAltitude = %d, want 80 (nav/route derived)", got)
	}

	// Nav assigned altitude takes precedence over lower waypoint restrictions.
	navAssigned := float32(16000)
	acAssigned := &Aircraft{Nav: nav.Nav{
		Instructions: nav.Instructions{
			Altitude:  nav.Altitude{Assigned: &navAssigned},
			Waypoints: av.WaypointArray{wp},
		},
		FlightState: nav.FlightState{Altitude: 16000},
	}}
	if got := assignedLevelForCoord(noAssignedFp, acAssigned); got != 160 {
		t.Errorf("nav assigned altitude = %d, want 160", got)
	}

	// Airborne arrival with no assigned altitude and no waypoint restrictions
	// uses its spawn altitude instead of filed cruise.
	acAirborne := &Aircraft{Nav: nav.Nav{
		FlightState: nav.FlightState{Altitude: 3000},
	}}
	if got := assignedLevelForCoord(noAssignedFp, acAirborne); got != 30 {
		t.Errorf("airborne spawn altitude = %d, want 30", got)
	}

	// No AssignedAltitude, no restrictions, and zero altitude falls back to fixPairLevel (cruise).
	noDataFp := &FlightPlan{TypeOfFlight: av.FlightTypeOverflight, RequestedAltitude: 24000}
	if got := assignedLevelForCoord(noDataFp, &Aircraft{}); got != 240 {
		t.Errorf("overflight no data = %d, want 240 (fixPairLevel fallback)", got)
	}
}
