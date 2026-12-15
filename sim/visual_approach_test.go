// sim/visual_approach_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/wx"
)

// VisualScenario is a test helper for stepping through multi-stage visual
// approach flows. It sets up a minimal Sim with one aircraft and lets
// tests issue commands and inspect both intents and pending transmissions.
type VisualScenario struct {
	t   *testing.T
	Sim *Sim
	AC  *Aircraft

	callsign av.ADSBCallsign
	tcw      TCW
}

// testApproachWaypoints builds a minimal straight-in reference route for the
// given runway: a 25nm extended-final waypoint back along the runway
// reciprocal, then the threshold. The runway must already be registered via
// setupTestRunway.
func testApproachWaypoints(airport av.ICAOAirportCode, runway string, airportLoc math.Point2LL) []av.WaypointArray {
	rwy, ok := av.LookupRunway(db.Lookups{}, airport, av.RunwayID(runway))
	if !ok {
		return []av.WaypointArray{{{Fix: "RW" + runway, Location: airportLoc}}}
	}
	rwyTrue := math.MagneticToTrue(rwy.Heading, 0)
	reciprocal := math.TrueHeading(math.NormalizeHeading(float32(rwyTrue) + 180))
	extendedFinal := math.Offset2LL(airportLoc, reciprocal, 25)
	return []av.WaypointArray{{
		{Fix: "FAF" + runway, Location: extendedFinal},
		{Fix: "RW" + runway, Location: airportLoc},
	}}
}

// NewVisualScenario creates a scenario with an airport at the given location,
// VMC METAR, and a single aircraft positioned at acPos heading in the given
// direction. The aircraft has an ILS approach assigned for the given runway.
func NewVisualScenario(t *testing.T, airportLoc math.Point2LL, runway string, acPos math.Point2LL, heading math.MagneticHeading) *VisualScenario {
	t.Helper()

	callsign := av.ADSBCallsign("AAL123")
	tcw := TCW("TEST")
	freq := ControlPosition("125.0")

	ac := &Aircraft{
		ADSBCallsign:        callsign,
		TypeOfFlight:        av.FlightTypeArrival,
		ControllerFrequency: freq,
		ArrivalAirport:      "KJFK",
		Nav: nav.Nav{
			Instructions: nav.Instructions{
				Approach: nav.Approach{
					AssignedId: "I" + runway,
					Assigned: &av.Approach{
						Type:   av.ILSApproach,
						Runway: av.RunwayID(runway),
					},
				},
			},
			Perf: db.DB.AircraftPerformance["A320"],
			FlightState: nav.FlightState{
				Position:                acPos,
				Heading:                 heading,
				Altitude:                3000,
				IAS:                     180,
				NmPerLongitude:          52,
				MagneticVariation:       0,
				ArrivalAirport:          av.Waypoint{Fix: "KJFK"},
				ArrivalAirportLocation:  airportLoc,
				ArrivalAirportElevation: 13,
			},
		},
	}

	// Create a discard logger for tests.
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	sim := NewTestSim(lg)
	setStationMETAR(sim, "KJFK", wx.METAR{Raw: "KJFK 10SM BKN050"})
	sim.State.Airports["KJFK"] = &av.Airport{
		Location: airportLoc,
		Approaches: map[string]*av.Approach{
			"V" + runway: {Type: av.ChartedVisualApproach, Runway: av.RunwayID(runway), Waypoints: testApproachWaypoints("KJFK", runway, airportLoc)},
			"I" + runway: {Type: av.ILSApproach, Runway: av.RunwayID(runway), Waypoints: testApproachWaypoints("KJFK", runway, airportLoc)},
		},
	}
	sim.Aircraft[callsign] = ac

	return &VisualScenario{t: t, Sim: sim, AC: ac, callsign: callsign, tcw: tcw}
}

// SetMETAR replaces the METAR for KJFK.
func (vs *VisualScenario) SetMETAR(raw string) {
	setStationMETAR(vs.Sim, "KJFK", wx.METAR{Raw: raw})
}

// SetPosition moves the aircraft.
func (vs *VisualScenario) SetPosition(pos math.Point2LL) {
	vs.AC.Nav.FlightState.Position = pos
}

// SetAltitude changes the aircraft altitude.
func (vs *VisualScenario) SetAltitude(alt float32) {
	vs.AC.Nav.FlightState.Altitude = alt
}

// AirportAdvisory issues an AP command and returns the intent.
func (vs *VisualScenario) AirportAdvisory(oclock, miles int) speech.CommandIntent {
	vs.t.Helper()
	intent, err := vs.Sim.AirportAdvisory(vs.tcw, vs.callsign, oclock, miles)
	if err != nil {
		vs.t.Fatalf("AirportAdvisory(%d,%d) error: %v", oclock, miles, err)
	}
	return intent
}

// ClearedVisual issues a CVA command and returns the intent. Issues an
// ExpectApproach for the synthesized visual first if the aircraft has not
// already been told to expect this visual, since the new clearance flow
// requires Assigned/VisualReferences to be set up.
func (vs *VisualScenario) ClearedVisual(runway string) (speech.CommandIntent, error) {
	vs.t.Helper()
	id := "_VIS" + runway
	if vs.AC.Nav.Approach.AssignedId != id {
		_, _ = vs.Sim.ExpectApproach(vs.tcw, vs.callsign, id)
	}
	return vs.Sim.ClearedApproach(vs.tcw, vs.callsign, id, true, 0)
}

// AdvanceTime moves sim time forward by d.
func (vs *VisualScenario) AdvanceTime(d time.Duration) {
	vs.Sim.State.SimTime = vs.Sim.State.SimTime.Add(d)
}

// CheckDelayedFieldInSight runs the delayed field-in-sight processor.
func (vs *VisualScenario) CheckDelayedFieldInSight() {
	vs.Sim.processFutureFieldChecks()
}

// ReportsFieldWithin makes the pilot one who spontaneously reports the field
// in sight once within limit track miles of landing on the expected ILS.
func (vs *VisualScenario) ReportsFieldWithin(limit float32) {
	vs.AC.Sightings.Volunteers = true
	vs.AC.Sightings.FieldReportDistance = limit
	vs.AC.Nav.Approach.Assigned = vs.Sim.State.Airports["KJFK"].Approaches[vs.AC.Nav.Approach.AssignedId]
}

// CheckSpontaneousFieldInSight runs the once-a-second spontaneous field in
// sight check for up to five minutes, stopping once the pilot reports.
func (vs *VisualScenario) CheckSpontaneousFieldInSight() {
	for range 300 {
		if vs.AC.Sightings.FieldInSight {
			return
		}
		vs.Sim.checkSpontaneousFieldInSight(vs.AC)
	}
}

// PendingTransmissions returns all pending transmission types for this aircraft.
func (vs *VisualScenario) PendingTransmissions() []PendingTransmissionType {
	var types []PendingTransmissionType
	for _, pcs := range vs.Sim.PendingContacts {
		for _, pc := range pcs {
			if pc.ADSBCallsign == vs.callsign {
				types = append(types, pc.Type)
			}
		}
	}
	return types
}

// HasPendingTransmission checks if a specific transmission type is pending.
func (vs *VisualScenario) HasPendingTransmission(txType PendingTransmissionType) bool {
	return slices.Contains(vs.PendingTransmissions(), txType)
}

// ClearPendingTransmissions removes all pending transmissions.
func (vs *VisualScenario) ClearPendingTransmissions() {
	vs.Sim.PendingContacts = make(map[TCP][]PendingContact)
}

func requireSeenTraffic(t *testing.T, ac *Aircraft, callsign av.ADSBCallsign) *SeenAircraft {
	t.Helper()
	for i := range ac.Sightings.Traffic {
		if ac.Sightings.Traffic[i].Callsign == callsign {
			return &ac.Sightings.Traffic[i]
		}
	}
	t.Fatalf("missing sighting for %s", callsign)
	return nil
}

// ExpectFieldInSight asserts the intent is LookForFieldFound.
func (vs *VisualScenario) ExpectFieldInSight(intent speech.CommandIntent) {
	vs.t.Helper()
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		vs.t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}
	if fi != speech.LookForFieldFound {
		vs.t.Errorf("expected LookForFieldFound, got %v", fi)
	}
}

// ExpectLooking asserts the intent is LookForFieldLooking.
func (vs *VisualScenario) ExpectLooking(intent speech.CommandIntent) {
	vs.t.Helper()
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		vs.t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}
	if fi != speech.LookForFieldLooking {
		vs.t.Errorf("expected LookForFieldLooking, got %v", fi)
	}
}

// ExpectIMC asserts the intent is LookForFieldLookingIMC.
func (vs *VisualScenario) ExpectIMC(intent speech.CommandIntent) {
	vs.t.Helper()
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		vs.t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}
	if fi != speech.LookForFieldLookingIMC {
		vs.t.Errorf("expected LookForFieldLookingIMC, got %v", fi)
	}
}

// makeVisualTestAircraft creates an arrival aircraft with an ILS approach
// assigned, on frequency, positioned at the given location heading in the
// given direction. Its arrival airport is at the origin (the zero
// ArrivalAirportLocation), matching makeVisualTestSim. Suitable for
// canReportFieldInSight tests.
func makeVisualTestAircraft(pos math.Point2LL, heading math.MagneticHeading) *Aircraft {
	return makeVisualTestAircraftAlt(pos, heading, 3000) // default 3000ft MSL
}

func makeVisualTestAircraftAlt(pos math.Point2LL, heading math.MagneticHeading, altitude float32) *Aircraft {
	return &Aircraft{
		ADSBCallsign:        "AAL123",
		TypeOfFlight:        av.FlightTypeArrival,
		ControllerFrequency: "125.0",
		ArrivalAirport:      "KJFK",
		Nav: nav.Nav{
			Instructions: nav.Instructions{
				Approach: nav.Approach{
					AssignedId: "I13L",
					Assigned: &av.Approach{
						Type:   av.ILSApproach,
						Runway: "13L",
					},
				},
			},
			FlightState: nav.FlightState{
				Position:          pos,
				Heading:           heading,
				Altitude:          altitude,
				NmPerLongitude:    52, // ~40°N
				MagneticVariation: 0,
			},
		},
	}
}

// makeVisualTestSim creates a minimal Sim with a KJFK airport at the given
// location, a VMC METAR, and a charted visual approach for the given runway.
func makeVisualTestSim(airportLoc math.Point2LL, runway string) *Sim {
	s := NewTestSim(testLogger())
	setStationMETAR(s, "KJFK", wx.METAR{Raw: "KJFK 10SM BKN050"})
	s.State.Airports["KJFK"] = &av.Airport{
		Location: airportLoc,
		Approaches: map[string]*av.Approach{
			"V13L": {Type: av.ChartedVisualApproach, Runway: av.RunwayID(runway), Waypoints: testApproachWaypoints("KJFK", runway, airportLoc)},
		},
	}
	return s
}

// setupTestRunway installs a minimal runway into the global aviation DB
// for the duration of the test, then removes it on cleanup.
func setupTestRunway(t *testing.T, icao av.ICAOAirportCode, rwy av.Runway) {
	t.Helper()
	setupTestRunways(t, icao, []av.Runway{rwy})
}

func setupTestRunways(t *testing.T, icao av.ICAOAirportCode, runways []av.Runway) {
	t.Helper()
	old, hadAirport := db.DB.Airports[icao]
	ap := db.Airport{Id: icao, Runways: runways}
	db.DB.Airports[icao] = ap
	t.Cleanup(func() {
		if hadAirport {
			db.DB.Airports[icao] = old
		} else {
			delete(db.DB.Airports, icao)
		}
	})
}

func wpNames(wps []av.Waypoint) []string {
	names := make([]string, len(wps))
	for i, wp := range wps {
		names[i] = wp.Fix
	}
	return names
}

// A visual approach accepted on the strength of having the preceding traffic
// in sight must survive the controller restating the clearance: the pilot
// keeps that traffic in sight all the way in, so the sighting behind the
// clearance doesn't age out the way a routine traffic call does.
func TestScenarioCVARestatedWhileFollowingTraffic(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{3.0 / 52, -8.0 / 60}, 360)

	traffic := makeVisualTestAircraft(math.NM2LL([2]float32{-4, -4.2}, 52), 360)
	traffic.ADSBCallsign = "AAL5207"
	traffic.Nav.FlightState.ArrivalAirport = av.Waypoint{Fix: "KJFK"}
	traffic.Nav.Approach.Cleared = true
	rw36 := av.Waypoint{Fix: "RW36", Location: airportLoc}
	traffic.Nav.Approach.Assigned = &av.Approach{
		Type:      av.RNAVApproach,
		Runway:    "36",
		Waypoints: []av.WaypointArray{{rw36}},
	}
	rw36.MergeActions(av.WaypointActions{Land: true})
	traffic.Nav.Waypoints = av.WaypointArray{rw36, traffic.Nav.FlightState.ArrivalAirport}
	vs.Sim.Aircraft[traffic.ADSBCallsign] = traffic

	vs.AC.Sightings.RecordTraffic(traffic.ADSBCallsign, vs.Sim.State.SimTime)

	intent, err := vs.ClearedVisual("36")
	if err != nil {
		t.Fatalf("ClearedVisual error: %v", err)
	}
	if _, ok := intent.(speech.ClearedApproachIntent); !ok {
		t.Fatalf("expected ClearedApproachIntent, got %T", intent)
	}
	if !requireSeenTraffic(t, vs.AC, traffic.ADSBCallsign).FollowingOnVisualApproach {
		t.Fatal("expected the sighting behind the clearance to be marked")
	}

	// Long past the point where a routine sighting would have expired.
	vs.AdvanceTime(5 * time.Minute)
	vs.AC.refreshSeenTraffic(vs.Sim.State.SimTime, vs.Sim.Aircraft)
	requireSeenTraffic(t, vs.AC, traffic.ADSBCallsign)

	intent, err = vs.ClearedVisual("36")
	if err != nil {
		t.Fatalf("restated ClearedVisual error: %v", err)
	}
	if u, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("restated CVA refused: %s", u.Message)
	}
}

func TestScenarioCVAFollowTrafficUsesTrafficRoute(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{3.0 / 52, -8.0 / 60}, 360)
	vs.AC.Nav.Approach.Assigned = &av.Approach{
		Type:   av.ILSApproach,
		Runway: "36",
		Waypoints: []av.WaypointArray{{
			{Fix: "ILS36", Location: math.NM2LL([2]float32{0, -10}, 52)},
			{Fix: "RW36", Location: airportLoc},
		}},
	}

	trafficPos := math.NM2LL([2]float32{-4, -4.2}, 52)
	traffic := makeVisualTestAircraft(trafficPos, 360)
	traffic.ADSBCallsign = "AAL5207"
	traffic.Nav.FlightState.ArrivalAirport = av.Waypoint{Fix: "KJFK"}
	traffic.Nav.Approach.Cleared = true
	zadud := av.Waypoint{Fix: "ZADUD", Location: math.NM2LL([2]float32{-6, -5}, 52)}
	wirko := av.Waypoint{Fix: "WIRKO", Location: math.NM2LL([2]float32{-2, -2.5}, 52)}
	rw36 := av.Waypoint{Fix: "RW36", Location: airportLoc}
	traffic.Nav.Approach.Assigned = &av.Approach{
		Type:   av.RNAVApproach,
		Runway: "36",
		Waypoints: []av.WaypointArray{{
			zadud,
			wirko,
			rw36,
		}},
	}
	rw36.MergeActions(av.WaypointActions{Land: true})
	traffic.Nav.Waypoints = av.WaypointArray{wirko, rw36, traffic.Nav.FlightState.ArrivalAirport}
	vs.Sim.Aircraft[traffic.ADSBCallsign] = traffic

	vs.AC.Sightings.RecordTraffic(traffic.ADSBCallsign, vs.Sim.State.SimTime)

	intent, err := vs.ClearedVisual("36")
	if err != nil {
		t.Fatalf("ClearedVisual error: %v", err)
	}
	if _, ok := intent.(speech.ClearedApproachIntent); !ok {
		t.Fatalf("expected ClearedApproachIntent, got %T", intent)
	}
	if len(vs.AC.Nav.Waypoints) == 0 || vs.AC.Nav.Waypoints[0].Fix != "_36_FOLLOW_TRAFFIC" {
		t.Fatalf("expected follow-traffic route, got %v", wpNames(vs.AC.Nav.Waypoints))
	}
	if d := math.NMDistance2LLFast(vs.AC.Nav.Waypoints[0].Location, trafficPos, 52); d > 0.01 {
		t.Fatalf("follow-traffic waypoint %.2fnm from traffic position", d)
	}
	if got := wpNames(vs.AC.Nav.Waypoints); !slices.Equal(got, []string{"_36_FOLLOW_TRAFFIC", "WIRKO", "RW36", "KJFK"}) {
		t.Fatalf("route = %v, want traffic position followed by traffic's remaining route", got)
	}
}

func TestRecentApproachTrafficInSightForRunwaySkipsNewerWrongRunway(t *testing.T) {
	vs := NewVisualScenario(t, math.Point2LL{0, 0}, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	matching := makeVisualTestAircraft(math.Point2LL{0, 4.0 / 60}, 180)
	matching.ADSBCallsign = "DAL456"
	matching.Nav.Approach.Cleared = true
	matching.Nav.Approach.Assigned.Runway = "13L"
	vs.Sim.Aircraft[matching.ADSBCallsign] = matching

	wrongRunway := makeVisualTestAircraft(math.Point2LL{0, 3.5 / 60}, 180)
	wrongRunway.ADSBCallsign = "UAL789"
	wrongRunway.Nav.Approach.Cleared = true
	wrongRunway.Nav.Approach.Assigned.Runway = "22"
	vs.Sim.Aircraft[wrongRunway.ADSBCallsign] = wrongRunway

	vs.AC.Sightings.Traffic = []SeenAircraft{
		{Callsign: matching.ADSBCallsign, SightedTime: vs.Sim.State.SimTime.Add(-20 * time.Second)},
		{Callsign: wrongRunway.ADSBCallsign, SightedTime: vs.Sim.State.SimTime.Add(-5 * time.Second)},
	}

	traffic, seen := vs.Sim.recentApproachTrafficInSightForRunway(vs.AC, "13L")
	if traffic == nil {
		t.Fatal("expected to find older matching-runway traffic")
	}
	if traffic.ADSBCallsign != matching.ADSBCallsign {
		t.Fatalf("got %s, want %s", traffic.ADSBCallsign, matching.ADSBCallsign)
	}
	if seen == nil || seen.Callsign != matching.ADSBCallsign {
		t.Fatalf("got sighting %v, want one of %s", seen, matching.ADSBCallsign)
	}
}

func TestRecentApproachTrafficInSightRejectsOtherAirport(t *testing.T) {
	vs := NewVisualScenario(t, math.Point2LL{0, 0}, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	traffic := makeVisualTestAircraft(math.Point2LL{0, 4.0 / 60}, 180)
	traffic.ADSBCallsign = "DAL456"
	traffic.ArrivalAirport = "KLGA"
	traffic.Nav.Approach.Cleared = true
	traffic.Nav.Approach.Assigned.Runway = "13L"
	vs.Sim.Aircraft[traffic.ADSBCallsign] = traffic

	vs.AC.Sightings.RecordTraffic(traffic.ADSBCallsign, vs.Sim.State.SimTime)

	if got, _ := vs.Sim.recentApproachTrafficInSightForRunway(vs.AC, "13L"); got != nil {
		t.Errorf("expected traffic landing another airport to be rejected, got %s", got.ADSBCallsign)
	}
}

func TestScenarioCVAAcceptedLongAfterTrafficReport(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{3.0 / 52, -8.0 / 60}, 360)

	traffic := makeVisualTestAircraft(math.NM2LL([2]float32{-4, -4.2}, 52), 360)
	traffic.ADSBCallsign = "AAL5207"
	traffic.Nav.FlightState.ArrivalAirport = av.Waypoint{Fix: "KJFK"}
	traffic.Nav.Approach.Cleared = true
	rw36 := av.Waypoint{Fix: "RW36", Location: airportLoc}
	traffic.Nav.Approach.Assigned = &av.Approach{
		Type:      av.RNAVApproach,
		Runway:    "36",
		Waypoints: []av.WaypointArray{{rw36}},
	}
	rw36.MergeActions(av.WaypointActions{Land: true})
	traffic.Nav.Waypoints = av.WaypointArray{rw36, traffic.Nav.FlightState.ArrivalAirport}
	vs.Sim.Aircraft[traffic.ADSBCallsign] = traffic

	// The pilot reported the traffic three minutes ago and has been staring at it since;
	// working the other final for that long must not cost the controller the clearance.
	vs.AC.Sightings.RecordTraffic(traffic.ADSBCallsign, vs.Sim.State.SimTime.Add(-3*time.Minute))
	vs.AC.refreshSeenTraffic(vs.Sim.State.SimTime, vs.Sim.Aircraft)

	intent, err := vs.ClearedVisual("36")
	if err != nil {
		t.Fatalf("ClearedVisual error: %v", err)
	}
	if u, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("CVA refused long after the traffic report: %s", u.Message)
	}
	if _, ok := intent.(speech.ClearedApproachIntent); !ok {
		t.Fatalf("expected ClearedApproachIntent, got %T", intent)
	}
}

func TestMaintainingVisualSeparationPersistsUntilTrafficNoLongerVisible(t *testing.T) {
	vs := NewVisualScenario(t, math.Point2LL{0, 0}, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	traffic := makeVisualTestAircraft(math.Point2LL{0, 4.0 / 60}, 180)
	traffic.ADSBCallsign = "DAL456"
	vs.Sim.Aircraft[traffic.ADSBCallsign] = traffic

	vs.AC.Sightings.Traffic = []SeenAircraft{{
		Callsign:                    traffic.ADSBCallsign,
		SightedTime:                 vs.Sim.State.SimTime.Add(-2 * time.Minute),
		MaintainingVisualSeparation: true,
	}}

	vs.AC.refreshSeenTraffic(vs.Sim.State.SimTime, vs.Sim.Aircraft)
	if len(vs.AC.Sightings.Traffic) != 1 {
		t.Fatal("maintaining visual separation should persist while the traffic remains visible")
	}

	traffic.Nav.FlightState.Position = math.Point2LL{0, 6.0 / 60}
	vs.AC.refreshSeenTraffic(vs.Sim.State.SimTime, vs.Sim.Aircraft)
	if len(vs.AC.Sightings.Traffic) != 0 {
		t.Fatal("maintaining visual separation should clear once the traffic is no longer visible")
	}
}

// === Scenario tests using VisualScenario helper ===

func TestScenarioCVAPastRunwayFliesPattern(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	oppositeLoc := math.Point2LL{0, 1.0 / 60}
	setupTestRunways(t, "KJFK", []av.Runway{
		{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13},
		{Id: "18", Heading: 180, Threshold: oppositeLoc, Elevation: 13},
	})

	// North of the runway 36 threshold and heading north, past the runway:
	// the pilot gets onto a downwind and flies the pattern back to it.
	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{0, 1.0 / 60}, 360)
	vs.AC.Sightings.FieldInSight = true
	vs.AC.Nav.Approach.Assigned = nil
	vs.AC.Nav.Approach.AssignedId = ""

	intent, err := vs.ClearedVisual("36")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if u, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("CVA past the runway refused: %v", u)
	}
	if fixes := wpNames(vs.AC.Nav.Waypoints); len(fixes) == 0 || fixes[0] != "_36_DOWNWIND" {
		t.Fatalf("route = %v, want it to start on a downwind", fixes)
	}
	if vs.AC.Instructions.GoAround.WentAround {
		t.Fatal("CVA past the runway should not trigger a go-around")
	}
}

func TestScenarioAPThenClearedVisual(t *testing.T) {
	// Full flow: AP advisory → field in sight → CVA clearance.
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13})

	// Aircraft 5nm south heading north — on extended centerline for runway 36.
	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{0, -5.0 / 60}, 360)

	// Issue AP: 12 o'clock, 5 miles. Should get field in sight or looking.
	intent := vs.AirportAdvisory(12, 5)
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}

	if fi == speech.LookForFieldFound {
		// Great — pilot sees the field. Should accept CVA now.
		intent, err := vs.ClearedVisual("36")
		if err != nil {
			t.Fatalf("ClearedVisual error: %v", err)
		}
		if intent == nil {
			t.Fatal("expected non-nil intent from CVA")
		}
	} else if fi == speech.LookForFieldLooking {
		// Pilot is looking — advance time and check delayed callback.
		vs.AdvanceTime(25 * time.Second)
		vs.CheckDelayedFieldInSight()

		if vs.AC.Sightings.FieldInSight {
			// Now CVA should work.
			intent, err := vs.ClearedVisual("36")
			if err != nil {
				t.Fatalf("ClearedVisual after delayed field: %v", err)
			}
			if intent == nil {
				t.Fatal("expected non-nil intent from CVA after delayed field")
			}
		}
	}
}

// An aircraft that is already cleared for an approach still has to look for
// the field like anyone else: answering "field in sight" without recording it
// left the following CVA refused with "we don't have the field in sight".
func TestScenarioAPWhileClearedForApproach(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{0, -5.0 / 60}, 360)
	vs.AC.Nav.Approach.Cleared = true

	fi, ok := vs.AirportAdvisory(12, 5).(speech.LookForFieldIntent)
	if !ok {
		t.Fatal("expected a LookForFieldIntent")
	}
	if fi != speech.LookForFieldFound {
		return // the pilot didn't pick it up this time; nothing more to check
	}
	if !vs.AC.Sightings.FieldInSight {
		t.Fatal(`pilot answered "field in sight" without FieldInSight being set`)
	}

	intent, err := vs.ClearedVisual("36")
	if err != nil {
		t.Fatalf("ClearedVisual error: %v", err)
	}
	if u, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("CVA refused after the pilot reported the field: %s", u.Message)
	}
}

// Being cleared for the ILS doesn't let a pilot see through an overcast.
func TestScenarioAPWhileClearedForApproachInIMC(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{0, -5.0 / 60}, 360)
	vs.AC.Nav.Approach.Cleared = true
	vs.SetMETAR("KJFK 1/4SM OVC002")

	if fi, ok := vs.AirportAdvisory(12, 5).(speech.LookForFieldIntent); !ok || fi != speech.LookForFieldLookingIMC {
		t.Fatalf("expected LookForFieldLookingIMC, got %#v", fi)
	}
	if vs.AC.Sightings.FieldInSight {
		t.Error("FieldInSight should not be set in IMC")
	}
}

// requireLookingFieldCheck issues AP commands until the pilot commits to
// looking for the field and returns the queued check. Pilots sometimes decide
// not to report back at all (pilotNoReportProb), hence the retries.
func requireLookingFieldCheck(t *testing.T, vs *VisualScenario) *FutureFieldCheck {
	t.Helper()
	for range 100 {
		if fi, ok := vs.AirportAdvisory(12, 5).(speech.LookForFieldIntent); !ok || fi == speech.LookForFieldFound {
			t.Fatalf("expected the pilot to be looking, got %#v", fi)
		}
		if check, ok := vs.Sim.FutureFieldChecks[vs.callsign]; ok {
			return check
		}
	}
	t.Fatal("no delayed field check was queued")
	return nil
}

// A pilot who was asked to report the field and answered "looking" follows up
// once they find it, even though they were already cleared for an approach
// when the controller asked.
func TestScenarioPromptedFieldReportSurvivesExistingClearance(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13})

	// Heading away from the airport, so the field is behind the pilot.
	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{0, -5.0 / 60}, 180)
	vs.AC.Nav.Approach.Cleared = true

	if check := requireLookingFieldCheck(t, vs); !check.ClearedWhenAsked {
		t.Error("expected ClearedWhenAsked for an aircraft cleared before the request")
	}

	// Turn back toward the field and let the delayed check fire.
	vs.AC.Nav.FlightState.Heading = 360
	vs.AdvanceTime(pilotLookDurationMax + time.Second)
	vs.CheckDelayedFieldInSight()

	if !vs.AC.Sightings.FieldInSight {
		t.Fatal("expected the pilot to report the field once it came into view")
	}
	if !vs.HasPendingTransmission(PendingTransmissionFieldInSight) {
		t.Error("expected the field-in-sight report to be transmitted")
	}
}

// If the clearance instead arrives while the pilot is still looking, the
// report is moot and is dropped.
func TestScenarioPromptedFieldReportDroppedByLaterClearance(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "36", Heading: 360, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "36", math.Point2LL{0, -5.0 / 60}, 180)

	if check := requireLookingFieldCheck(t, vs); check.ClearedWhenAsked {
		t.Error("aircraft was not cleared when asked")
	}

	vs.AC.Nav.Approach.Cleared = true
	vs.AC.Nav.FlightState.Heading = 360
	vs.AdvanceTime(pilotLookDurationMax + time.Second)
	vs.CheckDelayedFieldInSight()

	if vs.AC.Sightings.FieldInSight {
		t.Error("expected the now-redundant field report to be dropped")
	}
	if vs.HasPendingTransmission(PendingTransmissionFieldInSight) {
		t.Error("expected no field-in-sight transmission")
	}
	if len(vs.Sim.FutureFieldChecks) != 0 {
		t.Error("expected the delayed field check to be discarded")
	}
}

func TestScenarioCVARefusedWithoutFieldInSight(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	// Try CVA without field in sight — should be refused.
	intent, err := vs.ClearedVisual("13L")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := intent.(speech.UnableIntent); !ok {
		t.Errorf("expected UnableIntent without field in sight, got %T", intent)
	}
}

func TestScenarioCVAInvalidRunwayDoesNotGoAround(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.AC.Sightings.FieldInSight = true

	intent, err := vs.ClearedVisual("99")
	if err != nil {
		t.Fatalf("expected nil error (unable is an intent, not an error), got %v", err)
	}
	if _, ok := intent.(speech.UnableIntent); !ok {
		t.Fatalf("expected UnableIntent on invalid runway, got %T", intent)
	}
	if vs.AC.Instructions.GoAround.WentAround {
		t.Fatal("invalid runway should not trigger go-around")
	}
}

func TestScenarioEVAInvalidRunwayIsUnable(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "22L", Heading: 220, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "22L", math.Point2LL{0, 5.0 / 60}, 180)
	res := vs.Sim.RunAircraftControlCommands(vs.tcw, vs.callsign, "EVA2LL", 0, 0, "")

	if res.Error != nil {
		t.Fatalf("expected nil error (unable is an intent, not an error), got %v", res.Error)
	}
	if !strings.Contains(strings.ToLower(res.ReadbackSpokenText), "unable") {
		t.Fatalf("expected unable readback for invalid EVA runway, got %q", res.ReadbackSpokenText)
	}
	if strings.Contains(strings.ToLower(res.ReadbackSpokenText), "expect") {
		t.Fatalf("invalid EVA runway should not produce expect readback, got %q", res.ReadbackSpokenText)
	}
}

// TestScenarioEVARunwayWithoutApproaches checks EVA to 31R, which no approach
// lands on. With its other end, 13L, in the database, the pilot expects a
// visual straight in along its extended centerline. Without it, the runway
// has no centerline, and the pilot is unable.
func TestScenarioEVARunwayWithoutApproaches(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	for _, tc := range []struct {
		name       string
		oppositeIn bool
		want, not  string // words the readback has and does not have
	}{
		{"with both ends", true, "visual approach", "unable"},
		{"without its other end", false, "unable", "visual approach"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runways := []av.Runway{
				{Id: "22L", Heading: 220, Threshold: airportLoc, Elevation: 13},
				{Id: "31R", Heading: 310, Threshold: airportLoc, Elevation: 13},
			}
			if tc.oppositeIn {
				runways = append(runways, av.Runway{Id: "13L", Heading: 130, Threshold: math.Offset2LL(airportLoc, 310, 2), Elevation: 13})
			}
			setupTestRunways(t, "KJFK", runways)

			vs := NewVisualScenario(t, airportLoc, "22L", math.Point2LL{0, 5.0 / 60}, 180)
			vs.Sim.State.ArrivalRunways = []ArrivalRunway{{Airport: "KJFK", Runway: "22L"}}

			res := vs.Sim.RunAircraftControlCommands(vs.tcw, vs.callsign, "EVA31R", 0, 0, "")
			if res.Error != nil {
				t.Fatalf("expected nil error (unable is an intent, not an error), got %v", res.Error)
			}
			if readback := strings.ToLower(res.ReadbackSpokenText); !strings.Contains(readback, tc.want) || strings.Contains(readback, tc.not) {
				t.Fatalf("readback %q, want %q and not %q", res.ReadbackSpokenText, tc.want, tc.not)
			}
		})
	}
}

// TestScenarioCVAWithoutEVASynthesizesAssignment verifies that bare CVA
// (no preceding EVA) succeeds when the pilot has spontaneously reported the
// field in sight: the sim layer bridges the gate by synthesizing the visual
// assignment so nav.ClearedApproach has the references it needs.
func TestScenarioCVAWithoutEVASynthesizesAssignment(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "22L", Heading: 220, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "22L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.AC.Sightings.FieldInSight = true
	vs.AC.Nav.Approach = nav.Approach{}

	res := vs.Sim.RunAircraftControlCommands(vs.tcw, vs.callsign, "CVA22L", 0, 0, "")
	if strings.Contains(strings.ToLower(res.ReadbackSpokenText), "unable") {
		t.Fatalf("CVA with FieldInSight=true should not be unable: %q", res.ReadbackSpokenText)
	}
	if !vs.AC.Nav.Approach.Cleared {
		t.Error("approach should be cleared after CVA")
	}
	if vs.AC.Nav.Approach.AssignedId != "_VIS22L" {
		t.Errorf("AssignedId = %q, want _VIS22L", vs.AC.Nav.Approach.AssignedId)
	}
}

// TestScenarioCVAWithoutEVANoFieldInSight verifies the gate still triggers:
// without FieldInSight or RequestedVisualApproach or in-sight approach
// traffic, bare CVA returns "unable, we don't have the field in sight".
func TestScenarioCVAWithoutEVANoFieldInSight(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "22L", Heading: 220, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "22L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.AC.Nav.Approach = nav.Approach{}

	res := vs.Sim.RunAircraftControlCommands(vs.tcw, vs.callsign, "CVA22L", 0, 0, "")
	if !strings.Contains(strings.ToLower(res.ReadbackSpokenText), "field in sight") {
		t.Fatalf("expected 'field in sight' unable, got %q", res.ReadbackSpokenText)
	}
}

func TestScenarioCVACancelsPendingInitialContact(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.AC.Sightings.FieldInSight = true

	tcp := TCP(vs.AC.ControllerFrequency)
	vs.Sim.PendingContacts[tcp] = []PendingContact{
		{
			ADSBCallsign: vs.callsign,
			TCP:          tcp,
			Type:         PendingTransmissionArrival,
			ReadyTime:    vs.Sim.State.SimTime,
		},
	}

	intent, err := vs.ClearedVisual("13L")
	if err != nil {
		t.Fatalf("ClearedVisual error: %v", err)
	}
	if intent == nil {
		t.Fatal("expected non-nil intent from CVA")
	}

	if vs.Sim.hasPendingCheckIn(vs.callsign) {
		t.Fatal("expected pending initial contact to be moot after CVA")
	}
}
