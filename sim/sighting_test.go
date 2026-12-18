// sim/sighting_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/wx"
)

// TestTrafficNoFactorDropsInSightCall checks that a pilot waiting to call
// traffic in sight says nothing after "traffic no longer observed".
func TestTrafficNoFactorDropsInSightCall(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionTrafficInSight)
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	s.RunControlCommands(E2ETCW(), callsign, "TRAFFIC/NOMORE", 0, 0, "", false)
	if pt := s.NextPilotTransmission(E2ETCW()); pt != nil {
		t.Errorf("pilot still says %q", pt.Written)
	}
}

func TestVisualRequestBearingFilter(t *testing.T) {
	// Airport at (0, 0). Place aircraft 5nm north (latitude +5/60 degrees),
	// so the bearing from aircraft to airport is ~180° (due south).
	airportLoc := math.Point2LL{0, 0}
	acPos := math.Point2LL{0, 5.0 / 60} // 5nm north

	tests := []struct {
		name               string
		heading            math.MagneticHeading
		shouldBePastFilter bool // true = bearing difference <= 120
	}{
		{"Heading south toward airport", 180, true},
		{"Heading southwest", 225, true},
		{"Heading southeast", 135, true},
		{"Heading east (abeam)", 90, true},            // 90° off nose
		{"Heading west (abeam)", 270, true},           // 90° off nose
		{"Heading north away from airport", 0, false}, // 180° off nose
		{"Heading NNE away", 30, false},               // 150° off nose
		{"Heading NNW away", 330, false},              // 150° off nose
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bearing := math.TrueToMagnetic(math.Heading2LL(acPos, airportLoc), 0)
			diff := math.HeadingDifference(tt.heading, bearing)
			pastFilter := diff <= 120

			if pastFilter != tt.shouldBePastFilter {
				t.Errorf("heading=%.0f bearing=%.0f diff=%.0f: got pastFilter=%v, want %v",
					tt.heading, bearing, diff, pastFilter, tt.shouldBePastFilter)
			}
		})
	}
}

func TestAirportAdvisoryAccuracyCheck(t *testing.T) {
	// Airport at (0, 0). Aircraft 5nm north heading south → airport is at 12 o'clock.
	// Actual bearing from ac to airport ≈ 180°.
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})

	tests := []struct {
		name        string
		oclock      int
		miles       int
		wantLooking bool // true if pilot should say "looking" (bad direction)
	}{
		{
			name:        "Accurate direction (12 o'clock, airport ahead)",
			oclock:      12,
			miles:       5,
			wantLooking: false, // May get field or looking based on probability, but not forced looking
		},
		{
			name:        "Way off direction (6 o'clock = behind, 180° error)",
			oclock:      6,
			miles:       5,
			wantLooking: true, // >30° error → always looking
		},
		{
			name:        "Moderately off direction (3 o'clock = right, ~90° error)",
			oclock:      3,
			miles:       5,
			wantLooking: true, // >30° error → always looking
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sim := makeVisualTestSim(airportLoc, "13L")
			ac := makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180) // 5nm north heading south

			intent := sim.handleAirportAdvisory(ac, tt.oclock, tt.miles)
			fi, ok := intent.(speech.LookForFieldIntent)
			if !ok {
				t.Fatalf("expected LookForFieldIntent, got %T", intent)
			}

			if tt.wantLooking {
				if fi != speech.LookForFieldLooking {
					t.Errorf("expected LookForFieldLooking for bad direction, got %v", fi)
				}
			}
		})
	}
}

func TestAirportAdvisoryIMC(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	sim := makeVisualTestSim(airportLoc, "13L")
	setStationMETAR(sim, "KJFK", wx.METAR{Raw: "KJFK 1SM OVC003"}) // IMC

	ac := makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180)
	intent := sim.handleAirportAdvisory(ac, 6, 5)
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}
	if fi != speech.LookForFieldLookingIMC {
		t.Errorf("expected LookForFieldLookingIMC, got %v", fi)
	}
}

// A VFR pilot is supposed to be clear of the clouds, so in IMC they look for
// what the controller calls rather than saying they're in the clouds.
func TestVFRInIMCKeepsLooking(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	setStationMETAR(sim, "KJFK", wx.METAR{ICAO: "KJFK", Raw: "KJFK 1/2SM FG OVC002"})
	addTraffic(sim, ac, "DAL456", -2, 0, 0) // 2 NM ahead

	trafficCall := func() speech.TrafficAdvisoryResponse {
		return sim.handleTrafficAdvisory(ac, 12, 2, int(ac.Altitude()), false).(speech.TrafficAdvisoryIntent).Response
	}
	inquiry := func() speech.TrafficAdvisoryResponse {
		clear(sim.FutureTrafficChecks)
		return sim.handleTrafficInSightInquiry(ac).(speech.TrafficAdvisoryIntent).Response
	}

	if got := trafficCall(); got != speech.TrafficResponseIMC {
		t.Errorf("IFR traffic call: got %v, want IMC", got)
	}
	if got := inquiry(); got != speech.TrafficResponseIMC {
		t.Errorf("IFR traffic inquiry: got %v, want IMC", got)
	}
	if got := sim.handleAirportAdvisory(ac, 12, 5); got != speech.LookForFieldLookingIMC {
		t.Errorf("IFR airport advisory: got %v, want looking IMC", got)
	}

	ac.FlightRules = av.FlightRulesVFR
	if got := trafficCall(); got != speech.TrafficResponseLooking {
		t.Errorf("VFR traffic call: got %v, want looking", got)
	}
	if got := inquiry(); got != speech.TrafficResponseLooking {
		t.Errorf("VFR traffic inquiry: got %v, want looking", got)
	}
	if got := sim.handleAirportAdvisory(ac, 12, 5); got != speech.LookForFieldLooking {
		t.Errorf("VFR airport advisory: got %v, want looking", got)
	}
}

func TestAirportAdvisoryTooFar(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	sim := makeVisualTestSim(airportLoc, "13L")

	// Aircraft 30nm north, beyond visualMaxDistance. Use correct direction (12 o'clock)
	// so we isolate the distance check from the bearing error check.
	ac := makeVisualTestAircraft(math.Point2LL{0, 30.0 / 60}, 180)
	intent := sim.handleAirportAdvisory(ac, 12, 30)
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}
	if fi != speech.LookForFieldLooking {
		t.Errorf("expected LookForFieldLooking for too-far airport, got %v", fi)
	}
}

func TestAirportAdvisoryAboveCeiling(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	sim := makeVisualTestSim(airportLoc, "13L")
	setStationMETAR(sim, "KJFK", wx.METAR{Raw: "KJFK 10SM BKN030"}) // 3000ft ceiling, VMC

	// Aircraft at 4000ft, above ceiling (elev 0 + 3000 = 3000).
	ac := makeVisualTestAircraftAlt(math.Point2LL{0, 5.0 / 60}, 180, 4000)
	intent := sim.handleAirportAdvisory(ac, 12, 5)
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}
	if fi != speech.LookForFieldLookingIMC {
		t.Errorf("expected LookForFieldLookingIMC for aircraft above ceiling, got %v", fi)
	}
}

func TestAirportAdvisoryLowVisibility(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	sim := makeVisualTestSim(airportLoc, "13L")
	setStationMETAR(sim, "KJFK", wx.METAR{Raw: "KJFK 5SM BKN050"}) // 5SM visibility, no obscuration phenomena

	// Aircraft at 8nm, beyond 5SM visibility → "looking" with out-of-range reason
	// (reduced surface vis alone without an obscuration phenomenon is "too far", not "obscured").
	ac := makeVisualTestAircraft(math.Point2LL{0, 8.0 / 60}, 180)
	intent := sim.handleAirportAdvisory(ac, 12, 8)
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}
	if fi != speech.LookForFieldLooking {
		t.Errorf("expected LookForFieldLooking for aircraft beyond visibility range, got %v", fi)
	}
}

func TestAirportAdvisoryObscuration(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	sim := makeVisualTestSim(airportLoc, "13L")
	metar := wx.METAR{Raw: "KJFK 10SM HZ BKN050"}
	setStationMETAR(sim, "KJFK", metar)

	ac := makeVisualTestAircraft(math.Point2LL{}, 180)
	distanceNM := metar.EffectiveVisualRange(ac.Altitude(), 0) + 1
	ac.Nav.FlightState.Position = math.Point2LL{0, distanceNM / 60}

	intent := sim.handleAirportAdvisory(ac, 12, int(distanceNM+0.5))
	fi, ok := intent.(speech.LookForFieldIntent)
	if !ok {
		t.Fatalf("expected LookForFieldIntent, got %T", intent)
	}
	if fi != speech.LookForFieldLookingObscured {
		t.Errorf("expected LookForFieldLookingObscured for obscured field, got %v", fi)
	}
}

func TestFutureFieldCheckRetriesWhenFieldNotVisible(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	sim := makeVisualTestSim(airportLoc, "13L")
	sim.State.SimTime = NewSimTime(time.Now())

	ac := makeVisualTestAircraft(math.Point2LL{0, 30.0 / 60}, 180) // 30nm — beyond effective range
	sim.Aircraft = map[av.ADSBCallsign]*Aircraft{"AAL123": ac}
	sim.PendingContacts = make(map[TCP][]PendingContact)

	originalCheckTime := sim.State.SimTime.Add(-time.Second)
	sim.FutureFieldChecks = map[av.ADSBCallsign]*FutureFieldCheck{
		ac.ADSBCallsign: {Time: originalCheckTime},
	}

	sim.processFutureFieldChecks()
	if ac.Sightings.FieldInSight {
		t.Fatal("aircraft beyond effective range should not report field in sight")
	}
	if len(sim.FutureFieldChecks) != 1 {
		t.Fatalf("not-yet-visible field check should be rescheduled, got %d checks", len(sim.FutureFieldChecks))
	}
	f, ok := sim.FutureFieldChecks[ac.ADSBCallsign]
	if !ok {
		t.Fatalf("not-yet-visible field check should remain queued for %s", ac.ADSBCallsign)
	}
	if !f.Time.After(originalCheckTime) {
		t.Fatalf("rescheduled check time %v should be after original time %v",
			f.Time, originalCheckTime)
	}
}

// A pilot who won't land in the sim's airspace is unable to look for their
// destination; one who will looks for it, even before being told to expect
// an approach.
func TestAirportAdvisoryUnableWhenNotLandingHere(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})

	for _, tc := range []struct {
		name     string
		progress nav.FlightPhase
		dest     av.ICAOAirportCode
		unable   bool
	}{
		{"departure out of the sim", nav.PhaseDeparture, "KXYZ", true},
		{"overflight", nav.PhaseEnroute, "KXYZ", true},
		{"local departure", nav.PhaseDeparture, "KJFK", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
			vs.AC.Nav.FlightState.Progress, vs.AC.ArrivalAirport = tc.progress, tc.dest
			vs.AC.Nav.Approach = nav.Approach{}

			if _, ok := vs.AirportAdvisory(12, 5).(speech.UnableIntent); ok != tc.unable {
				t.Errorf("AP advisory unable = %v, want %v", ok, tc.unable)
			}

			intent, err := vs.Sim.AirportInSightInquiry(vs.tcw, vs.callsign)
			if err != nil {
				t.Fatalf("AirportInSightInquiry error: %v", err)
			}
			if _, ok := intent.(speech.UnableIntent); ok != tc.unable {
				t.Errorf("bare AP unable = %v, want %v", ok, tc.unable)
			}

			if tc.unable && len(vs.Sim.FutureFieldChecks) != 0 {
				t.Errorf("no FutureFieldCheck should be queued, got %d", len(vs.Sim.FutureFieldChecks))
			}
		})
	}
}

// AP inquiry must purge any queued FutureFieldCheck even when the aircraft
// already has the field in sight (the early-return path).
func TestAirportInSightInquiryClearsFutureFieldCheckEvenIfAlreadyInSight(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	vs.AC.Sightings.FieldInSight = true
	vs.Sim.FutureFieldChecks = map[av.ADSBCallsign]*FutureFieldCheck{
		vs.callsign: {Time: vs.Sim.State.SimTime.Add(10 * time.Second)},
	}

	intent, err := vs.Sim.AirportInSightInquiry(vs.tcw, vs.callsign)
	if err != nil {
		t.Fatalf("AirportInSightInquiry error: %v", err)
	}
	vs.ExpectFieldInSight(intent)
	if len(vs.Sim.FutureFieldChecks) != 0 {
		t.Fatalf("queued FutureFieldCheck should be cleared, got %d", len(vs.Sim.FutureFieldChecks))
	}
}

func TestScenarioAPInIMC(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.SetMETAR("KJFK 1SM OVC003") // IMC

	intent := vs.AirportAdvisory(12, 5)
	vs.ExpectIMC(intent)
}

func TestScenarioAPBadDirection(t *testing.T) {
	// Airport is south, but controller says 6 o'clock (behind).
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	intent := vs.AirportAdvisory(6, 5) // 6 o'clock = behind = wrong
	vs.ExpectLooking(intent)
}

func TestScenarioAboveCeilingIMC(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.SetMETAR("KJFK 10SM BKN030") // 3000ft ceiling, VMC surface
	vs.SetAltitude(4000)            // above ceiling

	intent := vs.AirportAdvisory(12, 5)
	vs.ExpectIMC(intent) // Aircraft in clouds → IMC response
}

func TestScenarioSpontaneousFieldInSight(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	// 5nm north of the field, about 18 track miles from landing by way of
	// the point 10nm out on the final from the northwest.
	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.ReportsFieldWithin(20)

	vs.CheckSpontaneousFieldInSight()

	if !vs.AC.Sightings.FieldInSight {
		t.Error("expected FieldInSight once eligibility holds")
	}
	if !vs.HasPendingTransmission(PendingTransmissionSpontaneousFieldInSight) {
		t.Error("expected PendingTransmissionSpontaneousFieldInSight to be enqueued")
	}
}

// An aircraft that sees the field but has to fly past it and turn around
// to land doesn't report it until it is close to landing.
func TestScenarioSpontaneousFieldInSightWaitsUntilCloseToLanding(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	// 5nm southeast of the field, headed for it, landing toward the
	// southeast: 25 track miles from landing.
	vs := NewVisualScenario(t, airportLoc, "13L", math.Offset2LL(airportLoc, 130, 5), 310)
	vs.ReportsFieldWithin(20)
	if !vs.Sim.checkAirportVisibility(vs.AC).Visible {
		t.Fatal("the field should be visible")
	}

	vs.CheckSpontaneousFieldInSight()
	if vs.AC.Sightings.FieldInSight || len(vs.PendingTransmissions()) > 0 {
		t.Fatal("reported the field in sight 25 track miles from landing")
	}

	// Turned onto the final 8nm out: 12 track miles.
	vs.SetPosition(math.Offset2LL(airportLoc, 310, 8))
	vs.AC.Nav.FlightState.Heading = 130
	vs.CheckSpontaneousFieldInSight()
	if !vs.HasPendingTransmission(PendingTransmissionSpontaneousFieldInSight) {
		t.Error("expected PendingTransmissionSpontaneousFieldInSight on the final")
	}
}

// Once the controller has issued "at FIX, cleared approach", the aircraft
// must not also spontaneously volunteer "field in sight" or request the
// visual — even though Approach.Cleared only flips when the aircraft
// actually crosses the fix.
func TestScenarioSpontaneousFieldInSightSuppressedByAtFixClearance(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.ReportsFieldWithin(20)
	vs.AC.Nav.Approach.AtFixClearedRoute = []av.Waypoint{{Fix: "FAF13L", Location: airportLoc}}

	vs.CheckSpontaneousFieldInSight()

	if vs.AC.Sightings.FieldInSight {
		t.Error("FieldInSight should not be set after at-fix approach clearance")
	}
	if vs.HasPendingTransmission(PendingTransmissionSpontaneousFieldInSight) {
		t.Error("PendingTransmissionSpontaneousFieldInSight should not be enqueued after at-fix approach clearance")
	}
}

func TestScenarioSpontaneousVisualRequest(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.ReportsFieldWithin(20)
	vs.AC.Sightings.WillRequestVisualApproach = true

	vs.CheckSpontaneousFieldInSight()

	if !vs.AC.Sightings.FieldInSight {
		t.Error("expected FieldInSight")
	}
	if !vs.AC.Sightings.RequestedVisualApproach {
		t.Error("expected RequestedVisualApproach")
	}
	if !vs.HasPendingTransmission(PendingTransmissionRequestVisual) {
		t.Error("expected PendingTransmissionRequestVisual to be enqueued")
	}
}

// A pilot who will request the visual approach keeps looking for the
// field until they see it.
func TestScenarioVisualRequestWaitsForField(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.SetMETAR("KJFK 1SM FG OVC003") // IMC + obscuration
	vs.ReportsFieldWithin(20)
	vs.AC.Sightings.WillRequestVisualApproach = true

	vs.CheckSpontaneousFieldInSight()
	if vs.AC.Sightings.FieldInSight || vs.AC.Sightings.RequestedVisualApproach {
		t.Fatal("should not request visual when field not visible")
	}

	vs.SetMETAR("KJFK 10SM BKN050")
	vs.CheckSpontaneousFieldInSight()
	if !vs.HasPendingTransmission(PendingTransmissionRequestVisual) {
		t.Error("expected PendingTransmissionRequestVisual once the field is visible")
	}
}

// A pilot told to expect the visual approach reports the field in sight
// but has no need to request the visual.
func TestScenarioSpontaneousFieldInSightExpectingVisual(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.AC.Sightings.VolunteersExpectingVisual = true
	vs.AC.Sightings.WillRequestVisualApproach = true
	vs.AC.Sightings.FieldReportDistance = 20
	vs.AC.Nav.Approach.AssignedId = "_VIS13L"
	vs.AC.Nav.Approach.Assigned = &av.Approach{
		Id:        "_VIS13L",
		Type:      av.VisualApproach,
		Runway:    "13L",
		Waypoints: testApproachWaypoints("KJFK", "13L", airportLoc),
	}

	vs.CheckSpontaneousFieldInSight()

	if vs.AC.Sightings.RequestedVisualApproach || vs.HasPendingTransmission(PendingTransmissionRequestVisual) {
		t.Error("requested the visual approach it already expects")
	}
	if !vs.HasPendingTransmission(PendingTransmissionSpontaneousFieldInSight) {
		t.Error("expected PendingTransmissionSpontaneousFieldInSight to be enqueued")
	}
}

// addTrafficAtBearing places traffic rangeNM from the asker along a true bearing,
// with an altitude offset (negative = below).
func addTrafficAtBearing(sim *Sim, ac *Aircraft, callsign av.ADSBCallsign, bearing math.TrueHeading,
	rangeNM, dAlt float32) *Aircraft {
	traffic := makeVisualTestAircraft(
		math.Offset2LL(ac.Position(), bearing, rangeNM), 180)
	traffic.ADSBCallsign = callsign
	traffic.Nav.FlightState.Altitude = ac.Altitude() + dAlt
	sim.Aircraft[callsign] = traffic
	return traffic
}

func TestTrafficIsVisibleRejectsTrafficOverhead(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	// A quarter mile away and 8000 feet up: no window points there.
	traffic := addTrafficAtBearing(sim, ac, "DAL456", 180, 0.25, 8000)

	if sim.trafficIsVisible(ac, traffic) {
		t.Error("expected traffic nearly overhead to be out of the field of view")
	}
}

func TestTrafficAdvisoryMatchesLongRangeCall(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	// The o'clock quantizes bearing to 30-degree steps, so a call as accurate as the
	// phraseology allows can still be 15 degrees off. At 10 miles that puts the traffic
	// well outside a fixed 2 NM radius of the called position even though the controller
	// did nothing wrong.
	traffic := addTrafficAtBearing(sim, ac, "DAL456", 195, 10, 0)

	callPos := math.Offset2LL(ac.Position(), 180, 10)
	if off := math.NMDistance2LL(callPos, traffic.Position()); off < 2.5 {
		t.Fatalf("test no longer exercises a long-range bearing error: %.2f NM off", off)
	}

	if got := sim.matchTrafficCall(ac, 12, 10, int(ac.Altitude()), false); got != traffic {
		t.Errorf("got %v, want %s", got, traffic.ADSBCallsign)
	}
}

func TestTrafficAdvisoryRejectsOffBearingAtCalledRange(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	addTrafficAtBearing(sim, ac, "DAL456", 225, 8, 0) // 45 degrees off the called 12 o'clock

	if got := sim.matchTrafficCall(ac, 12, 8, int(ac.Altitude()), false); got != nil {
		t.Errorf("expected no match, got %s", got.ADSBCallsign)
	}
}

func TestTrafficAdvisoryRejectsTrafficBehindOnShortCall(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	// The trailing aircraft on a final, 1.5 NM at the 6 o'clock. A close-in "12 o'clock,
	// one mile" call must not correlate with it: reporting the aircraft behind you in
	// sight would go on to authorize visual separation from the wrong airplane.
	addTrafficAtBearing(sim, ac, "DAL456", 0, 1.5, 0)

	if got := sim.matchTrafficCall(ac, 12, 1, int(ac.Altitude()), false); got != nil {
		t.Errorf("expected no match for traffic behind, got %s", got.ADSBCallsign)
	}
}

func TestTrafficAdvisoryRejectsWrongRangeOnBearing(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	// Dead on the called bearing but 3.5 miles short: a range-scaled circle would accept
	// this at 12 miles and pick the wrong airplane out of an in-trail sequence.
	addTrafficAtBearing(sim, ac, "DAL456", 180, 8.5, 0)

	if got := sim.matchTrafficCall(ac, 12, 12, int(ac.Altitude()), false); got != nil {
		t.Errorf("expected no match, got %s", got.ADSBCallsign)
	}
}

func TestSeenTrafficSurvivesWhileVisible(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	traffic := addTrafficAtBearing(sim, ac, "DAL456", 180, 2, 0)
	ac.Sightings.RecordTraffic(traffic.ADSBCallsign, sim.State.SimTime.Add(-3*time.Minute))

	ac.refreshSeenTraffic(sim.State.SimTime, sim.Aircraft)
	if len(ac.Sightings.Traffic) != 1 {
		t.Fatal("expected a sighting of still-visible traffic to be retained past its age")
	}

	// Now put it behind the aircraft.
	traffic.Nav.FlightState.Position = math.Offset2LL(ac.Position(), 0, 2)
	ac.refreshSeenTraffic(sim.State.SimTime, sim.Aircraft)
	if len(ac.Sightings.Traffic) != 0 {
		t.Error("expected a stale sighting to drop once the traffic is behind")
	}
}

func TestFutureTrafficInSightFiresAtDeadline(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	sim := makeVisualTestSim(airportLoc, "13L")
	sim.State.SimTime = NewSimTime(time.Now())
	sim.PendingContacts = make(map[TCP][]PendingContact)

	ac := makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180)
	traffic := makeVisualTestAircraft(math.Point2LL{0, 3.0 / 60}, 180) // 2nm ahead
	traffic.ADSBCallsign = "DAL456"
	sim.Aircraft = map[av.ADSBCallsign]*Aircraft{
		ac.ADSBCallsign:      ac,
		traffic.ADSBCallsign: traffic,
	}
	sim.Rand.Seed(1)
	sim.FutureTrafficChecks = map[av.ADSBCallsign]*FutureTrafficCheck{
		ac.ADSBCallsign: {TrafficCallsign: traffic.ADSBCallsign, Time: sim.State.SimTime.Add(-time.Second)},
	}

	sim.processFutureTrafficChecks()

	if sighting := requireSeenTraffic(t, ac, "DAL456"); sighting.OfferedToMaintainSeparation {
		t.Fatal("delayed traffic-in-sight report should not volunteer separation")
	}
	if len(sim.FutureTrafficChecks) != 0 {
		t.Fatal("fired event should be removed from queue")
	}
}

// A fresh TRAFFIC advisory must cancel any earlier queued "looking" event for
// the same aircraft — otherwise the pilot could later report the stale target.
func TestFutureTrafficInSightSupersededByNewAdvisory(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	// Stale event from an earlier advisory.
	vs.Sim.FutureTrafficChecks = map[av.ADSBCallsign]*FutureTrafficCheck{
		vs.callsign: {TrafficCallsign: "OLD456", Time: vs.Sim.State.SimTime.Add(10 * time.Second)},
	}

	// Any new advisory path must purge the stale entry.
	if _, err := vs.Sim.TrafficAdvisory(vs.tcw, vs.callsign, 12, 5, TrafficAltitude{Feet: int(vs.AC.Altitude())}); err != nil {
		t.Fatalf("TrafficAdvisory returned error: %v", err)
	}

	for _, f := range vs.Sim.FutureTrafficChecks {
		if f.TrafficCallsign == "OLD456" {
			t.Fatal("stale FutureTrafficInSight for OLD456 should be purged by a new advisory")
		}
	}
}

// A traffic call's altitude may be relative to the aircraft called: "one
// thousand feet below you" picks the traffic below, not the one level with
// it at the same position.
func TestTrafficAdvisoryRelativeAltitude(t *testing.T) {
	vs := NewVisualScenario(t, math.Point2LL{0, 0}, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	addTrafficAtBearing(vs.Sim, vs.AC, "LOW1", 180, 5, -2000)
	addTrafficAtBearing(vs.Sim, vs.AC, "SAME1", 180, 5, 0)

	if _, err := vs.Sim.TrafficAdvisory(vs.tcw, vs.callsign, 12, 5, TrafficAltitude{Feet: -2000, Relative: true}); err != nil {
		t.Fatalf("TrafficAdvisory returned error: %v", err)
	}
	looking := vs.Sim.FutureTrafficChecks[vs.callsign]
	seen := slices.ContainsFunc(vs.AC.Sightings.Traffic, func(s SeenAircraft) bool { return s.Callsign == "LOW1" })
	if !seen && (looking == nil || looking.TrafficCallsign != "LOW1") {
		t.Errorf("traffic 2,000 feet below matched neither a sighting nor a pending check: %+v %+v", vs.AC.Sightings.Traffic, looking)
	}
}

// "Traffic no longer observed" stops the pilot looking, so that they do not
// call the traffic in sight later.
func TestTrafficNoFactorStopsLooking(t *testing.T) {
	vs := NewVisualScenario(t, math.Point2LL{0, 0}, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.Sim.FutureTrafficChecks = map[av.ADSBCallsign]*FutureTrafficCheck{
		vs.callsign: {TrafficCallsign: "DAL456", Time: vs.Sim.State.SimTime.Add(10 * time.Second)},
	}

	intent, err := vs.Sim.TrafficNoFactor(vs.tcw, vs.callsign)
	if err != nil {
		t.Fatalf("TrafficNoFactor returned error: %v", err)
	}
	if _, ok := intent.(speech.RogerIntent); !ok {
		t.Errorf("got %T, want a roger", intent)
	}
	if len(vs.Sim.FutureTrafficChecks) != 0 {
		t.Error("the pilot is still looking for the traffic")
	}
}

func TestTrafficAdvisoryClearsOfferedStateButKeepsSightingHistory(t *testing.T) {
	vs := NewVisualScenario(t, math.Point2LL{0, 0}, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	sighting := vs.AC.Sightings.RecordTraffic("DAL456", vs.Sim.State.SimTime.Add(-20*time.Second))
	sighting.OfferedToMaintainSeparation = true
	vs.Sim.FutureTrafficChecks = map[av.ADSBCallsign]*FutureTrafficCheck{
		vs.callsign: {TrafficCallsign: "DAL456", Time: vs.Sim.State.SimTime.Add(10 * time.Second)},
	}

	intent, err := vs.Sim.TrafficAdvisory(vs.tcw, vs.callsign, 12, 5, TrafficAltitude{Feet: int(vs.AC.Altitude())})
	if err != nil {
		t.Fatalf("TrafficAdvisory returned error: %v", err)
	}
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseLooking {
		t.Fatalf("expected looking response, got %v", ti.Response)
	}
	if len(vs.AC.Sightings.Traffic) != 1 {
		t.Fatalf("expected prior sighting history to be preserved, got %d entries", len(vs.AC.Sightings.Traffic))
	}
	sighting = requireSeenTraffic(t, vs.AC, "DAL456")
	if sighting.OfferedToMaintainSeparation {
		t.Fatal("new traffic advisory should clear stale offered-to-maintain state")
	}
	if len(vs.Sim.FutureTrafficChecks) != 0 {
		t.Fatal("new traffic advisory should cancel stale delayed traffic-in-sight events")
	}
}

// makeTrafficInSightSim builds a minimal sim with an asker aircraft at
// {0, 5/60} (5nm north of the origin) heading south. Additional traffic can
// be added by the caller.
func makeTrafficInSightSim(t *testing.T) (*Sim, *Aircraft) {
	t.Helper()
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	sim := makeVisualTestSim(airportLoc, "13L")
	sim.State.SimTime = NewSimTime(time.Now())
	sim.Rand.Seed(1)

	ac := makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180)
	sim.Aircraft = map[av.ADSBCallsign]*Aircraft{ac.ADSBCallsign: ac}
	return sim, ac
}

// addTraffic places another aircraft at the given offset from the asker's
// position with an altitude offset (negative = below, positive = above).
func addTraffic(sim *Sim, ac *Aircraft, callsign av.ADSBCallsign, dLatNM, dLonNM, dAlt float32) *Aircraft {
	traffic := makeVisualTestAircraft(
		math.Point2LL{ac.Position()[0] + dLonNM/60, ac.Position()[1] + dLatNM/60},
		180)
	traffic.ADSBCallsign = callsign
	traffic.Nav.FlightState.Altitude = ac.Altitude() + dAlt
	sim.Aircraft[callsign] = traffic
	return traffic
}

func TestTrafficInSightInquiryQueuedTrafficVisible(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	traffic := addTraffic(sim, ac, "DAL456", -1, 0, 0) // 1 NM south, same altitude → in front

	sim.FutureTrafficChecks = map[av.ADSBCallsign]*FutureTrafficCheck{
		ac.ADSBCallsign: {TrafficCallsign: traffic.ADSBCallsign, Time: sim.State.SimTime.Add(15 * time.Second)},
	}

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseTrafficSeen {
		t.Errorf("expected TrafficResponseTrafficSeen, got %v", ti.Response)
	}
	if len(sim.FutureTrafficChecks) != 0 {
		t.Errorf("queued check should be removed on success, got %d", len(sim.FutureTrafficChecks))
	}
	requireSeenTraffic(t, ac, "DAL456")
}

func TestTrafficInSightInquiryQueuedTrafficNotVisible(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	// IMC at the nearest reporting station forces trafficIsVisible to return
	// false regardless of geometry. ICAO must be set so the METAR is selected
	// by nearestMETAR.
	setStationMETAR(sim, "KJFK", wx.METAR{ICAO: "KJFK", Raw: "KJFK 1/4SM BR OVC003"})
	addTraffic(sim, ac, "DAL456", -1, 0, 0)

	queued := &FutureTrafficCheck{TrafficCallsign: "DAL456", Time: sim.State.SimTime.Add(15 * time.Second)}
	sim.FutureTrafficChecks = map[av.ADSBCallsign]*FutureTrafficCheck{ac.ADSBCallsign: queued}

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseLooking {
		t.Errorf("expected TrafficResponseLooking, got %v", ti.Response)
	}
	if len(sim.FutureTrafficChecks) != 1 {
		t.Errorf("queued check should be preserved when traffic still not visible, got %d", len(sim.FutureTrafficChecks))
	}
}

func TestTrafficInSightInquiryQueuedTrafficGoneFallsThrough(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)

	// Queued entry refers to a callsign that is not in s.Aircraft. Inquiry must
	// drop the entry and fall through to the nearby search (nothing nearby →
	// where-was-it).
	sim.FutureTrafficChecks = map[av.ADSBCallsign]*FutureTrafficCheck{
		ac.ADSBCallsign: {TrafficCallsign: "GONE999", Time: sim.State.SimTime.Add(15 * time.Second)},
	}

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseWhereWasIt {
		t.Errorf("expected TrafficResponseWhereWasIt, got %v", ti.Response)
	}
	if len(sim.FutureTrafficChecks) != 0 {
		t.Errorf("orphan queued check should be removed, got %d", len(sim.FutureTrafficChecks))
	}
}

func TestTrafficInSightInquirySingleNearbyTraffic(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	addTraffic(sim, ac, "DAL456", -1, 0, 0) // 1 NM south, same altitude → in front

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseTrafficSeen {
		t.Errorf("expected TrafficResponseTrafficSeen, got %v", ti.Response)
	}
	requireSeenTraffic(t, ac, "DAL456")
}

func TestTrafficInSightInquiryNoNearbyTraffic(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseWhereWasIt {
		t.Errorf("expected TrafficResponseWhereWasIt, got %v", ti.Response)
	}
}

func TestTrafficInSightInquiryInTrailCandidatesArentAmbiguous(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	addTraffic(sim, ac, "DAL456", -1, 0, 0)   // 1 NM south, in front
	addTraffic(sim, ac, "UAL789", -2, 0.5, 0) // ~2 NM south-east, in front
	addTraffic(sim, ac, "SWA111", -1.5, 0, 0) // 1.5 NM south, in front

	// All three are within 30 degrees of each other, which is one target as far as the
	// pilot is concerned; they report the nearest.
	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseTrafficSeen {
		t.Fatalf("expected TrafficResponseTrafficSeen for in-trail candidates, got %v", ti.Response)
	}
	requireSeenTraffic(t, ac, "DAL456")
}

func TestTrafficInSightInquiryAmbiguousWhenSpreadApart(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	addTraffic(sim, ac, "DAL456", -1, 0, 0)   // 1 NM south, dead ahead
	addTraffic(sim, ac, "UAL789", -1, 1.5, 0) // 1 NM south, 1.5 NM east: ~56 degrees away

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseWhereWasIt {
		t.Errorf("expected TrafficResponseWhereWasIt for candidates in different directions, got %v",
			ti.Response)
	}
}

func TestTrafficInSightInquiryReaffirmationRespectsIMC(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	traffic := addTrafficAtBearing(sim, ac, "DAL456", 180, 2, 0)
	ac.Sightings.RecordTraffic(traffic.ADSBCallsign, sim.State.SimTime)
	setStationMETAR(sim, "KJFK", wx.METAR{ICAO: "KJFK", Raw: "KJFK 1/4SM BR OVC003"})

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseIMC {
		t.Errorf("expected TrafficResponseIMC, got %v", ti.Response)
	}
}

func TestTrafficInSightInquiryReaffirmsRecentSighting(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	addTraffic(sim, ac, "DAL456", -2, 0, 0)   // the one already reported, 2 NM ahead
	addTraffic(sim, ac, "UAL789", -0.5, 0, 0) // nearer, but never called

	ac.Sightings.RecordTraffic("DAL456", sim.State.SimTime.Add(-3*time.Minute))

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseTrafficSeen {
		t.Fatalf("expected TrafficResponseTrafficSeen, got %v", ti.Response)
	}
	if n := len(ac.Sightings.Traffic); n != 1 {
		t.Fatalf("expected the existing sighting to be reaffirmed, got %d entries", n)
	}
	seen := requireSeenTraffic(t, ac, "DAL456")
	if seen.SightedTime != sim.State.SimTime {
		t.Error("expected the reaffirmed sighting to be refreshed to now")
	}
}

func TestTrafficInSightInquiryRejectsBehind(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	// Traffic 1 NM north of the asker; asker heads south. Traffic is at the
	// 6 o'clock — outside the ±45° forward arc → not "in front".
	addTraffic(sim, ac, "DAL456", 1, 0, 0)

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseWhereWasIt {
		t.Errorf("expected TrafficResponseWhereWasIt for traffic behind, got %v", ti.Response)
	}
}

func TestTrafficInSightInquiryRejectsAltitudeOutOfBand(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	addTraffic(sim, ac, "DAL456", -1, 0, 1500) // 1500 ft above → outside ±1000

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseWhereWasIt {
		t.Errorf("expected TrafficResponseWhereWasIt for altitude out of band, got %v", ti.Response)
	}
}

func TestTrafficInSightInquiryRejectsTooFar(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	addTraffic(sim, ac, "DAL456", -4, 0, 0) // 4 NM south → outside 3 NM

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseWhereWasIt {
		t.Errorf("expected TrafficResponseWhereWasIt for traffic too far, got %v", ti.Response)
	}
}

// A pilot lands in the sim if they are arriving, or if the scenario lands
// flights like theirs at their destination: any of its airports for a VFR
// flight, and one with approaches or arrival flows for an IFR flight.
func TestLandsHere(t *testing.T) {
	s := NewTestSim(testLogger())
	s.State.Airports = map[av.ICAOAirportCode]*av.Airport{
		"KAPP": {Approaches: map[string]*av.Approach{"I24": {}}},
		"KARR": {},
		"KVFR": {},
	}
	s.State.ArrivalAirports = map[av.ICAOAirportCode]any{"KARR": nil}

	for _, tc := range []struct {
		dest     av.ICAOAirportCode
		rules    av.FlightRules
		progress nav.FlightPhase
		want     bool
	}{
		{"KAPP", av.FlightRulesIFR, nav.PhaseDeparture, true},
		{"KARR", av.FlightRulesIFR, nav.PhaseDeparture, true},
		{"KVFR", av.FlightRulesIFR, nav.PhaseDeparture, false},
		{"KVFR", av.FlightRulesVFR, nav.PhaseDeparture, true},
		{"KXYZ", av.FlightRulesIFR, nav.PhaseEnroute, false},
		{"KXYZ", av.FlightRulesIFR, nav.PhaseArrival, true},
	} {
		ac := &Aircraft{ArrivalAirport: tc.dest, FlightRules: tc.rules}
		ac.Nav.FlightState.Progress = tc.progress
		if got := s.landsHere(ac); got != tc.want {
			t.Errorf("%s %s %v: %v, want %v", tc.rules, tc.dest, tc.progress, got, tc.want)
		}
	}
}
