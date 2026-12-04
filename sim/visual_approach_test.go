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
	rwy, ok := av.LookupRunway(db.Lookups{}, airport, runway)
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
						Runway: runway,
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
	sim.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 10SM BKN050"}
	sim.State.Airports["KJFK"] = &av.Airport{
		Location: airportLoc,
		Approaches: map[string]*av.Approach{
			"V" + runway: {Type: av.ChartedVisualApproach, Runway: runway, Waypoints: testApproachWaypoints("KJFK", runway, airportLoc)},
			"I" + runway: {Type: av.ILSApproach, Runway: runway, Waypoints: testApproachWaypoints("KJFK", runway, airportLoc)},
		},
	}
	sim.Aircraft[callsign] = ac

	return &VisualScenario{t: t, Sim: sim, AC: ac, callsign: callsign, tcw: tcw}
}

// SetMETAR replaces the METAR for KJFK.
func (vs *VisualScenario) SetMETAR(raw string) {
	vs.Sim.State.METAR["KJFK"] = wx.METAR{Raw: raw}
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
	vs.AC.VolunteersSightings = true
	vs.AC.FieldReportDistance = limit
	vs.AC.Nav.Approach.Assigned = vs.Sim.State.Airports["KJFK"].Approaches[vs.AC.Nav.Approach.AssignedId]
}

// CheckSpontaneousFieldInSight runs the once-a-second spontaneous field in
// sight check for up to five minutes, stopping once the pilot reports.
func (vs *VisualScenario) CheckSpontaneousFieldInSight() {
	for range 300 {
		if vs.AC.FieldInSight {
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
	for i := range ac.SeenTraffic {
		if ac.SeenTraffic[i].Callsign == callsign {
			return &ac.SeenTraffic[i]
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
	s.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 10SM BKN050"}
	s.State.Airports["KJFK"] = &av.Airport{
		Location: airportLoc,
		Approaches: map[string]*av.Approach{
			"V13L": {Type: av.ChartedVisualApproach, Runway: runway, Waypoints: testApproachWaypoints("KJFK", runway, airportLoc)},
		},
	}
	return s
}

func TestCheckVisualEligibility(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}

	// Set up db.DB so ceiling checks can look up airport elevation.
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	tests := []struct {
		name      string
		sim       *Sim
		ac        *Aircraft
		wantField bool
	}{
		{
			name:      "VMC, close, facing airport, charted visual exists",
			sim:       makeVisualTestSim(airportLoc, "13L"),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180), // 5nm north, heading south
			wantField: true,
		},
		{
			name:      "Too far from airport (30nm)",
			sim:       makeVisualTestSim(airportLoc, "13L"),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 30.0 / 60}, 180),
			wantField: false,
		},
		{
			name:      "Facing away from airport",
			sim:       makeVisualTestSim(airportLoc, "13L"),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 0), // heading north, away
			wantField: false,
		},
		{
			name: "IMC conditions",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				s.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 1SM OVC003"} // 1SM vis, 300ft ceiling
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180),
			wantField: false,
		},
		{
			name: "No charted visual for assigned runway, still field in sight",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "31R") // visual exists for 31R, not 13L
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180),
			wantField: true,
		},
		{
			// No METAR (e.g. a newly added TRACON whose weather hasn't been
			// ingested) is treated as VMC rather than IMC, so a close aircraft
			// facing the field can see it.
			name: "No METAR available — assume VMC",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				delete(s.State.METAR, "KJFK")
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180),
			wantField: true,
		},
		{
			// The VMC assumption for missing METAR still honors the clear-day
			// visual range cap, so an aircraft beyond it can't see the field.
			name: "No METAR available — still out of range",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				delete(s.State.METAR, "KJFK")
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 30.0 / 60}, 180),
			wantField: false,
		},
		{
			name: "Nil assigned approach — still sees field, just no runway",
			sim:  makeVisualTestSim(airportLoc, "13L"),
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180)
				ac.Nav.Approach.Assigned = nil
				return ac
			}(),
			wantField: true,
		},
		{
			name: "Low visibility, aircraft beyond vis range",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				s.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 5SM BKN050"} // 5SM vis
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 8.0 / 60}, 180), // 8nm out > 5SM
			wantField: false,
		},
		{
			name: "Good visibility, aircraft within vis range",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				s.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 10SM BKN050"} // 10SM vis
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 8.0 / 60}, 180), // 8nm out < 10SM
			wantField: true,
		},
		{
			name: "3SM visibility, aircraft at 5nm — beyond vis",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				s.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 3SM BKN050"} // 3SM vis, VMC ceiling
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180), // 5nm > 3SM
			wantField: false,
		},
		{
			name: "VMC surface but aircraft above ceiling",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				s.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 10SM BKN030"} // 3000ft ceiling, VMC
				return s
			}(),
			ac:        makeVisualTestAircraftAlt(math.Point2LL{0, 5.0 / 60}, 180, 4000), // above ceiling (elev 0 + 3000)
			wantField: false,
		},
		{
			name: "VMC surface, aircraft below ceiling",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				s.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 10SM BKN050"} // 5000ft ceiling
				return s
			}(),
			ac:        makeVisualTestAircraftAlt(math.Point2LL{0, 5.0 / 60}, 180, 3000), // below ceiling (elev 0 + 5000)
			wantField: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			elig := tt.sim.checkAirportVisibility(tt.ac)
			if elig.Visible != tt.wantField {
				t.Errorf("Visible = %v, want %v", elig.Visible, tt.wantField)
			}
		})
	}
}

func TestCanReportFieldInSight(t *testing.T) {
	tests := []struct {
		name string
		ac   *Aircraft
		want bool
	}{
		{
			name: "Eligible arrival with ILS assigned",
			ac: func() *Aircraft {
				return makeVisualTestAircraft(math.Point2LL{}, 180)
			}(),
			want: true,
		},
		{
			name: "Departure aircraft",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.TypeOfFlight = av.FlightTypeDeparture
				return ac
			}(),
			want: false,
		},
		{
			name: "Already has field in sight",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.FieldInSight = true
				return ac
			}(),
			want: false,
		},
		{
			name: "Already requested visual",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.RequestedVisualApproach = true
				return ac
			}(),
			want: false,
		},
		{
			name: "Not on frequency",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.ControllerFrequency = ""
				return ac
			}(),
			want: false,
		},
		{
			name: "No approach assigned",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.Approach.AssignedId = ""
				ac.Nav.Approach.Assigned = nil
				return ac
			}(),
			want: false,
		},
		{
			name: "Approach already cleared",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.Approach.Cleared = true
				return ac
			}(),
			want: false,
		},
		{
			name: "Expecting a charted visual approach",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.Approach.Assigned = &av.Approach{
					Type:   av.ChartedVisualApproach,
					Runway: "13L",
				}
				return ac
			}(),
			want: false,
		},
		{
			name: "Expecting a visual approach",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.Approach.Assigned = &av.Approach{
					Type:   av.VisualApproach,
					Runway: "13L",
				}
				return ac
			}(),
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ac.canReportFieldInSight(); got != tt.want {
				t.Errorf("canReportFieldInSight() = %v, want %v", got, tt.want)
			}
		})
	}
}

// A pilot's inclination to volunteer sightings follows the approach they
// expect: visual approaches of either kind use the expecting-visual draw.
func TestVolunteersSightings(t *testing.T) {
	ac := makeVisualTestAircraft(math.Point2LL{}, 180)
	ac.VolunteersSightingsExpectingVisual = true
	if ac.volunteersSightings() {
		t.Error("volunteers sightings while expecting an ILS")
	}
	for _, typ := range []av.ApproachType{av.VisualApproach, av.ChartedVisualApproach} {
		ac.Nav.Approach.Assigned = &av.Approach{Type: typ, Runway: "13L"}
		if !ac.volunteersSightings() {
			t.Errorf("doesn't volunteer sightings while expecting a %s approach", typ)
		}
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

// visualApproachTo returns the visual approach to rwy that the sim
// synthesizes from references: the runway's geometry and every reference
// route.
func visualApproachTo(rwy av.Runway, references ...*av.Approach) *av.Approach {
	var routes []av.WaypointArray
	for _, ref := range references {
		routes = append(routes, ref.Waypoints...)
	}
	return &av.Approach{
		Id:                "_VIS" + rwy.Id,
		Type:              av.VisualApproach,
		Runway:            rwy.Id,
		FullName:          "Visual Approach Runway " + rwy.Id,
		Threshold:         rwy.Threshold,
		OppositeThreshold: math.Offset2LL(rwy.Threshold, math.TrueHeading(rwy.Heading), 1),
		Waypoints:         routes,
	}
}

func fafWaypoint(fix string, loc math.Point2LL) av.Waypoint {
	wp := av.Waypoint{Fix: fix, Location: loc}
	wp.SetFAF(true)
	return wp
}

// onHeading puts n on the assigned heading hdg, flying at 180 knots as an
// A320, as a vectored aircraft that the intercept logic can predict a turn
// for.
func onHeading(n *nav.Nav, hdg math.MagneticHeading) {
	db.InitDB()
	n.Perf = db.DB.AircraftPerformance["A320"]
	n.FlightState.IAS = 180
	n.FlightState.Heading = hdg
	n.Heading.Assigned = &hdg
}

// directTo puts n on its way direct to wp, a fix of one of its visual
// approach's references.
func directTo(n *nav.Nav, wp av.Waypoint) {
	n.Waypoints = []av.Waypoint{wp, n.FlightState.ArrivalAirport}
}

func TestVisualApproachWaypoints(t *testing.T) {
	// Runway 36 at (0,0), heading 360 (north). Centerline extends south.
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	// Test positions sit near lat=0, so nmPerLong must match
	// math.NMPerLongitudeAt(pos) ≈ 60 for the ray/route helpers to project
	// coordinates consistently with the rest of the nav pipeline.
	nmPerLong := float32(60)

	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	tests := []struct {
		name         string
		pos          math.Point2LL
		heading      math.MagneticHeading
		assigned     *math.MagneticHeading
		deferredFix  *math.Point2LL // "direct {fix}" the pilot hasn't turned for yet
		wantNil      bool           // expect go-around (nil)
		wantFirstFix string
	}{
		{
			name:         "Aligned on centerline, 8nm south",
			pos:          math.Point2LL{0, -8.0 / 60}, // 8nm south
			heading:      360,                         // heading north
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			name:         "Slightly offset (1nm east), 8nm south",
			pos:          math.Point2LL{1.0 / nmPerLong, -8.0 / 60}, // 1nm east, 8nm south
			heading:      360,
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			name:         "Offset 3nm east, pointed at field — FAF first",
			pos:          math.Point2LL{3.0 / nmPerLong, -8.0 / 60},
			heading:      360,
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			// A downwind: the aircraft turns base right away onto the
			// final abeam it.
			name:         "Offset 3nm west, pointed away from field — turn base",
			pos:          math.Point2LL{-3.0 / nmPerLong, -8.0 / 60},
			heading:      180,
			wantFirstFix: "_36_FINAL_TURN",
		},
		{
			name:         "Assigned heading intercepts inside FAF — FAF first",
			pos:          math.Point2LL{3.0 / nmPerLong, -5.0 / 60},
			heading:      360,
			assigned:     ptr(math.MagneticHeading(315)),
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			// The fix isn't one of the reference's, so the aircraft isn't
			// joining the reference there; it flies to the final.
			name:         "Pending direct to a point on final — fly to the 3 nm final",
			pos:          math.Point2LL{3.0 / nmPerLong, -8.0 / 60},
			heading:      90, // pointed away from the final
			deferredFix:  &math.Point2LL{0, -6.0 / 60},
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			// Past the runway and flying away from it, the aircraft gets
			// onto a downwind and flies the pattern back to the final.
			name:         "Behind threshold, flying away — downwind",
			pos:          math.Point2LL{0, 1.0 / 60}, // 1nm north of threshold
			heading:      360,
			wantFirstFix: "_36_DOWNWIND",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := nav.Nav{
				Instructions: nav.Instructions{
					Approach: nav.Approach{
						AssignedId: "_VIS36",
						Assigned: &av.Approach{
							Type:     av.VisualApproach,
							Runway:   "36",
							FullName: "Visual Approach Runway 36",
						},
					},
				},
				Perf: db.DB.AircraftPerformance["A320"],
				FlightState: nav.FlightState{
					Position:          tt.pos,
					Heading:           tt.heading,
					Altitude:          2500,
					IAS:               180,
					NmPerLongitude:    nmPerLong,
					MagneticVariation: 0,
					ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
				},
			}
			if tt.assigned != nil {
				onHeading(&n, *tt.assigned)
				n.FlightState.Heading = tt.heading
			}
			if tt.deferredFix != nil {
				n.DeferredNavHeading = &nav.DeferredNavHeading{
					Waypoints: []av.Waypoint{{Fix: "DCTFIX", Location: *tt.deferredFix}},
				}
			}

			n.Approach.AssignedId = "_VIS36"
			n.Approach.Assigned = visualApproachTo(rwy, reference)
			n.Approach.VisualReferences = []*av.Approach{reference}
			intent := n.ClearedVisualApproach(nil, "")
			if tt.wantNil {
				if _, unable := intent.(speech.UnableIntent); !unable {
					t.Fatalf("expected UnableIntent, got %T: %v", intent, intent)
				}
				return
			}
			if _, unable := intent.(speech.UnableIntent); unable {
				t.Fatalf("unexpected UnableIntent: %v", intent)
			}

			wps := n.Waypoints
			if len(wps) < 2 {
				t.Fatalf("expected at least 2 waypoints, got %d: %v", len(wps), wpNames(wps))
			}
			if wps[0].Fix != tt.wantFirstFix {
				t.Errorf("first waypoint = %q, want %q; all waypoints: %v", wps[0].Fix, tt.wantFirstFix, wpNames(wps))
			}
			if tt.wantFirstFix == "_36_FINAL_TURN" && wps[1].Fix != "_36_3NM_FINAL" {
				t.Errorf("second waypoint = %q, want _36_3NM_FINAL; all waypoints: %v", wps[1].Fix, wpNames(wps))
			}

			if tt.wantFirstFix == "_36_FINAL_TURN" {
				if finalNM := math.LL2NM(wps[0].Location, nmPerLong); math.Abs(finalNM[0]) > 0.05 || math.Abs(finalNM[1]+8) > 0.05 {
					t.Errorf("final turn = %.2f, %.2f; want abeam the aircraft at 0.00, -8.00", finalNM[0], finalNM[1])
				}
			}

			// The threshold (with Land set) should be second-to-last,
			// followed by the arrival airport.
			if got := wps[len(wps)-1].Fix; got != "KTEST" {
				t.Errorf("last waypoint = %q, want arrival airport KTEST", got)
			}
			threshold := wps[len(wps)-2]
			if threshold.Fix != "_36_THRESHOLD" {
				t.Errorf("penultimate waypoint = %q, want _36_THRESHOLD", threshold.Fix)
			}
			if !threshold.HasLandAction() {
				t.Error("threshold waypoint should have Land=true")
			}
			if !threshold.FlyOver() {
				t.Error("threshold waypoint should have FlyOver=true")
			}

			// 3nm final should be 3 nm from the threshold on the centerline
			// and have an "at" altitude restriction.
			var final3nm av.Waypoint
			for _, wp := range wps {
				if wp.Fix == "_36_3NM_FINAL" {
					final3nm = wp
				}
			}
			if p := math.LL2NM(final3nm.Location, nmPerLong); math.Abs(p[0]) > 0.05 || math.Abs(p[1]+3) > 0.05 {
				t.Errorf("3nm final = %.2f, %.2f; want 0.00, -3.00", p[0], p[1])
			}
			if alt := final3nm.AltitudeRestriction(); alt == nil {
				t.Error("3nm final should have an altitude restriction")
			} else if alt.Range[0] == 0 || alt.Range[0] != alt.Range[1] {
				t.Errorf("3nm final altitude should be 'at' (range[0]==range[1]), got %v", alt.Range)
			}
		})
	}
}

func TestVisualApproachWaypointsUseReferenceApproachDogleg(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.VORApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			{Fix: "ASALT", Location: math.NM2LL([2]float32{-6, -8}, nmPerLong)},
			{Fix: "ZADUD", Location: math.NM2LL([2]float32{-6, -3}, nmPerLong)},
			{Fix: "WIRKO", Location: math.NM2LL([2]float32{-2, -3}, nmPerLong)},
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	n := nav.Nav{
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: nav.FlightState{
			Position:          math.NM2LL([2]float32{-9, -5}, nmPerLong),
			Heading:           180,
			IAS:               180,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	_ = n.ClearedVisualApproach(nil, "")

	// Flying away from the runway with no reference fix in reach of a
	// pattern and no straight final to turn onto, the aircraft turns to
	// its projection onto the nearest reference and flies the dogleg from
	// there.
	if len(n.Waypoints) < 5 {
		t.Fatalf("expected projection, intermediate dogleg fixes, 3nm final, and threshold; got %v", wpNames(n.Waypoints))
	}
	if n.Waypoints[0].Fix != "_36_PROJECTION" {
		t.Fatalf("first waypoint = %q, want projection; route %v", n.Waypoints[0].Fix, wpNames(n.Waypoints))
	}
	projectionNM := math.LL2NM(n.Waypoints[0].Location, nmPerLong)
	if math.Abs(projectionNM[0]-(-6)) > 0.05 || math.Abs(projectionNM[1]-(-5)) > 0.05 {
		t.Fatalf("projection = %.2f, %.2f; want near -6, -5", projectionNM[0], projectionNM[1])
	}
	if n.Waypoints[1].Fix != "ZADUD" || n.Waypoints[2].Fix != "WIRKO" {
		t.Fatalf("expected dogleg fixes after projection, got %v", wpNames(n.Waypoints))
	}
	finalIdx := slices.IndexFunc(n.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "_36_3NM_FINAL" })
	if finalIdx == -1 {
		t.Fatalf("missing route-equivalent 3nm final in %v", wpNames(n.Waypoints))
	}
	finalNM := math.LL2NM(n.Waypoints[finalIdx].Location, nmPerLong)
	if math.Abs(finalNM[0]-(-1.66)) > 0.1 || math.Abs(finalNM[1]-(-2.50)) > 0.1 {
		t.Fatalf("3nm final = %.2f, %.2f; want a point along the WIRKO-threshold segment, not runway centerline",
			finalNM[0], finalNM[1])
	}
}

// TestVisualApproachFAFIsThe3NMFinal checks that the 3 nm final is a visual's
// final approach fix wherever the aircraft is against the 3 degree path at
// its join, and that the join carries no altitude of its own: the aircraft
// descends in one straight line to the 3 nm final.
func TestVisualApproachFAFIsThe3NMFinal(t *testing.T) {
	for _, tc := range []struct {
		name      string
		elevation int
		joinNM    float32 // the join's distance from the threshold
		altitude  float32
	}{
		{name: "above the path", elevation: 0, joinNM: 8, altitude: 5000},
		{name: "below the path", elevation: 100, joinNM: 14, altitude: 3000},
		{name: "low", elevation: 0, joinNM: 6, altitude: 800},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rwy := av.Runway{
				Id:                      "36",
				Heading:                 360,
				Threshold:               math.Point2LL{0, 0},
				Elevation:               tc.elevation,
				ThresholdCrossingHeight: 50,
			}
			setupTestRunway(t, "KTEST", rwy)

			nmPerLong := float32(60)
			joinFix := av.Waypoint{Fix: "JOIN36", Location: math.Point2LL{0, -tc.joinNM / 60}}
			reference := &av.Approach{
				Type:      av.ILSApproach,
				Runway:    "36",
				Threshold: rwy.Threshold,
				Waypoints: []av.WaypointArray{{
					fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
					joinFix,
					{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
				}},
			}

			// Flying direct to JOIN36, 1 nm short of it on the centerline.
			n := nav.Nav{
				FlightState: nav.FlightState{
					Position:          math.Point2LL{1.0 / nmPerLong, -(tc.joinNM + 1) / 60},
					Altitude:          tc.altitude,
					NmPerLongitude:    nmPerLong,
					MagneticVariation: 0,
					ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
				},
			}
			directTo(&n, joinFix)

			n.Approach.AssignedId = "_VIS36"
			n.Approach.Assigned = visualApproachTo(rwy, reference)
			n.Approach.VisualReferences = []*av.Approach{reference}
			intent := n.ClearedVisualApproach(nil, "")
			if _, unable := intent.(speech.UnableIntent); unable {
				t.Fatalf("unexpected UnableIntent: %v", intent)
			}

			join := n.Waypoints[0]
			if join.FAF() {
				t.Errorf("join waypoint %q should not be the FAF; got %v", join.Fix, wpNames(n.Waypoints))
			}
			if ar := join.AltitudeRestriction(); ar != nil {
				t.Errorf("join altitude = %v, want none", ar.Range)
			}

			finalIdx := slices.IndexFunc(n.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "_36_3NM_FINAL" })
			if finalIdx == -1 {
				t.Fatalf("expected _36_3NM_FINAL waypoint; got %v", wpNames(n.Waypoints))
			}
			if !n.Waypoints[finalIdx].FAF() {
				t.Error("_36_3NM_FINAL should be the FAF")
			}
			if ar := n.Waypoints[finalIdx].AltitudeRestriction(); ar == nil {
				t.Error("_36_3NM_FINAL should have an altitude restriction")
			} else if want := float32(tc.elevation + 900); ar.Range[0] != want || ar.Range[1] != want {
				t.Errorf("_36_3NM_FINAL altitude = %v, want at %.0f (elev+900)", ar.Range, want)
			}
		})
	}
}

func TestVisualApproachPreservesAssignedDescent(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               0,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	// Aircraft at 5000 ft with controller-assigned descent to 3000. The
	// clearance keeps the unfinished descent as the cleared altitude, as an
	// instrument approach does once the aircraft is established.
	assigned := float32(3000)
	n := nav.Nav{
		Instructions: nav.Instructions{
			Altitude: nav.Altitude{Assigned: &assigned},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: nav.FlightState{
			Position:          math.Point2LL{1.0 / nmPerLong, -14.0 / 60},
			Heading:           270,
			IAS:               180,
			Altitude:          5000,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	intent := n.ClearedVisualApproach(nil, "")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected UnableIntent: %v", intent)
	}

	if n.Altitude.Assigned != nil {
		t.Errorf("nav.Altitude.Assigned = %v, want nil after the visual approach clearance", *n.Altitude.Assigned)
	}
	if c := n.Altitude.Cleared; c == nil || *c != (nav.ClearedAltitude{Altitude: 3000}) {
		t.Errorf("nav.Altitude.Cleared = %+v, want the 3000 descent", c)
	}
}

func TestVisualApproachDropsNonDescentAssignment(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               0,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	// Aircraft level at 3000, with a stale "maintain 3000" assignment from earlier.
	// The visual clearance should drop that assignment so it doesn't shadow the
	// visual's profile via TargetAltitude.activeAssignedAltitude.
	maintain := float32(3000)
	n := nav.Nav{
		Instructions: nav.Instructions{
			Altitude: nav.Altitude{Assigned: &maintain, ActiveAssigned: &maintain},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: nav.FlightState{
			Position:          math.Point2LL{1.0 / nmPerLong, -14.0 / 60},
			Heading:           270,
			IAS:               180,
			Altitude:          3000,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	intent := n.ClearedVisualApproach(nil, "")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected UnableIntent: %v", intent)
	}

	if n.Altitude.Assigned != nil {
		t.Errorf("nav.Altitude.Assigned = %v, want nil for non-descent maintain assignment", *n.Altitude.Assigned)
	}
	if n.Altitude.ActiveAssigned != nil {
		t.Errorf("nav.Altitude.ActiveAssigned = %v, want nil for non-descent maintain assignment", *n.Altitude.ActiveAssigned)
	}
}

func TestVisualApproachPreservesPendingDescent(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               0,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	// Aircraft at 5000 ft; a "descend and maintain 3000" was just issued and is
	// still pending activation (Assigned=3000 but ActivateAt is in the future).
	// The visual clearance must preserve the pending descent so it activates as
	// scheduled rather than getting dropped.
	pendingDescent := float32(3000)
	currentLevel := float32(5000)
	n := nav.Nav{
		Instructions: nav.Instructions{
			Altitude: nav.Altitude{
				Assigned:       &pendingDescent,
				ActiveAssigned: &currentLevel,
				ActivateAt:     nav.NewTime(time.Now().Add(5 * time.Second)),
			},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: nav.FlightState{
			Position:          math.Point2LL{1.0 / nmPerLong, -14.0 / 60},
			Heading:           270,
			IAS:               180,
			Altitude:          5000,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	intent := n.ClearedVisualApproach(nil, "")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected UnableIntent: %v", intent)
	}

	if n.Altitude.Assigned == nil || *n.Altitude.Assigned != 3000 {
		t.Errorf("nav.Altitude.Assigned = %v, want preserved pending 3000", n.Altitude.Assigned)
	}
	if n.Altitude.ActivateAt.IsZero() {
		t.Error("nav.Altitude.ActivateAt should remain non-zero so the pending descent still activates")
	}
}

func TestVisualApproachDescentStopsAtProfileFloor(t *testing.T) {
	// High-elevation runway exaggerates the case: profile floor is 5000 + 900 =
	// 5900 ft, so a "descend and maintain 4500" assignment is below it.
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               5000,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	// Aircraft at 7000 ft assigned 4500 ft. The _3NM_FINAL anchor sits at the
	// profile floor of 5900 ft. The clearance keeps the descent, which ends at
	// that floor, as a controller's descent ends at an approach's minimums.
	belowProfile := float32(4500)
	n := nav.Nav{
		Instructions: nav.Instructions{
			Altitude: nav.Altitude{Assigned: &belowProfile, ActiveAssigned: &belowProfile},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: nav.FlightState{
			Position:          math.Point2LL{1.0 / nmPerLong, -8.0 / 60},
			Heading:           270,
			IAS:               180,
			Altitude:          7000,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	intent := n.ClearedVisualApproach(nil, "")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected UnableIntent: %v", intent)
	}

	if c := n.Altitude.Cleared; c == nil || *c != (nav.ClearedAltitude{Altitude: 4500}) {
		t.Errorf("nav.Altitude.Cleared = %+v, want the 4500 descent", c)
	}
	if alt, _, _ := n.TargetAltitude(); alt < 5900 {
		t.Errorf("target altitude %.0f, want no lower than the profile floor of 5900", alt)
	}

	// Sanity: _3NM_FINAL is the FAF. If something changes that and an
	// in-route restriction takes over, the floor above no longer comes from
	// it and the test loses its meaning — fail loudly so it's noticed.
	finalIdx := slices.IndexFunc(n.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "_36_3NM_FINAL" })
	if finalIdx == -1 || !n.Waypoints[finalIdx].FAF() {
		t.Fatalf("expected _36_3NM_FINAL with FAF; got %v", wpNames(n.Waypoints))
	}
}

func wpNames(wps []av.Waypoint) []string {
	names := make([]string, len(wps))
	for i, wp := range wps {
		names[i] = wp.Fix
	}
	return names
}

//go:fix inline
func ptr[T any](v T) *T {
	return new(v)
}

func TestVisualApproachFollowingTrafficTurnsBase(t *testing.T) {
	// Runway 36 at (0,0), heading 360 (north). Centerline extends south.
	setupTestRunway(t, "KTEST", av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	})

	nmPerLong := float32(60)                           // at latitude 0
	acPos := math.Point2LL{3.0 / nmPerLong, -8.0 / 60} // east of final, south of the threshold
	trafficPos := math.Point2LL{0, -5.0 / 60}          // traffic already established on final

	n := nav.Nav{
		Instructions: nav.Instructions{
			Approach: nav.Approach{
				AssignedId: "V36",
				Assigned:   &av.Approach{Type: av.ChartedVisualApproach, Runway: "36"},
			},
		},
		FlightState: nav.FlightState{
			Position:          acPos,
			Heading:           360,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: math.Point2LL{0, 0},
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "RW36", Location: math.Point2LL{0, 0}},
		}},
	}
	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = &av.Approach{Type: av.VisualApproach, Runway: "36", FullName: "Visual Approach Runway 36"}
	n.Approach.VisualReferences = []*av.Approach{reference}
	_ = n.ClearedVisualApproach(&nav.FollowTraffic{Position: trafficPos}, "")

	wps := n.Waypoints
	if len(wps) != 4 {
		t.Fatalf("expected follow traffic, 3nm final, threshold, airport; got %d: %v", len(wps), wpNames(wps))
	}
	if wps[0].Fix != "_36_FOLLOW_TRAFFIC" {
		t.Fatalf("first waypoint = %q, want _36_FOLLOW_TRAFFIC", wps[0].Fix)
	}

	joinNM := math.LL2NM(wps[0].Location, nmPerLong)
	if math.Abs(joinNM[0]) > 0.05 {
		t.Errorf("follow-traffic waypoint should be on centerline, x=%.2f", joinNM[0])
	}

	bearingToJoin := math.Heading2LL(acPos, wps[0].Location)
	if math.HeadingDifference(bearingToJoin, math.TrueHeading(315)) > 1 {
		t.Errorf("follow-traffic route should turn base toward traffic; bearing %.1f", bearingToJoin)
	}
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

	vs.AC.RecordSighting(traffic.ADSBCallsign, vs.Sim.State.SimTime)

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

	vs.AC.RecordSighting(traffic.ADSBCallsign, vs.Sim.State.SimTime)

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

func TestVisualApproachFollowingTrafficCopiesRemainingTrafficRoute(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KTEST", av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               airportLoc,
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	})

	nmPerLong := float32(60) // at latitude 0
	trafficPos := math.NM2LL([2]float32{0, -4}, nmPerLong)
	final3NM := av.Waypoint{Fix: "_36_3NM_FINAL", Location: math.NM2LL([2]float32{0, -3}, nmPerLong)}
	threshold := av.Waypoint{Fix: "RW36", Location: airportLoc}

	n := nav.Nav{
		FlightState: nav.FlightState{
			Position:          math.NM2LL([2]float32{3, -8}, nmPerLong),
			Heading:           360,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}
	threshold.MergeActions(av.WaypointActions{Land: true})
	trafficRoute := av.WaypointArray{final3NM, threshold, n.FlightState.ArrivalAirport}
	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = &av.Approach{Type: av.VisualApproach, Runway: "36", FullName: "Visual Approach Runway 36"}
	_ = n.ClearedVisualApproach(&nav.FollowTraffic{Position: trafficPos, Route: trafficRoute}, "")
	if got := wpNames(n.Waypoints); !slices.Equal(got, []string{"_36_FOLLOW_TRAFFIC", "_36_3NM_FINAL", "RW36", "KTEST"}) {
		t.Fatalf("route = %v, want traffic, 3nm final, threshold, airport", got)
	}
}

func TestVisualApproachFollowingTrafficRejectsNearThresholdLeader(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KTEST", av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               airportLoc,
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	})

	nmPerLong := float32(60) // at latitude 0
	trafficPos := math.NM2LL([2]float32{0, -0.4}, nmPerLong)
	threshold := av.Waypoint{Fix: "RW36", Location: airportLoc}

	n := nav.Nav{
		FlightState: nav.FlightState{
			Position:          math.NM2LL([2]float32{3, -8}, nmPerLong),
			Heading:           360,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = &av.Approach{Type: av.VisualApproach, Runway: "36", FullName: "Visual Approach Runway 36"}
	intent := n.ClearedVisualApproach(
		&nav.FollowTraffic{Position: trafficPos, Route: av.WaypointArray{threshold, n.FlightState.ArrivalAirport}},
		"")
	if _, ok := intent.(speech.UnableIntent); !ok {
		t.Fatalf("expected UnableIntent when leader is inside 0.5nm of threshold, got %T", intent)
	}
}

// TestVisualApproachFollowingLandingTrafficFliesOwnJoin checks that a pilot
// cleared to follow traffic that is about to land, too close to the runway
// to fall in behind, flies their own way to the final instead of refusing.
func TestVisualApproachFollowingLandingTrafficFliesOwnJoin(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}
	n := nav.Nav{
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: nav.FlightState{
			Position:       math.NM2LL([2]float32{0, -8}, nmPerLong),
			Heading:        360,
			IAS:            180,
			NmPerLongitude: nmPerLong,
			ArrivalAirport: av.Waypoint{Fix: "KTEST"},
		},
	}
	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}

	trafficPos := math.NM2LL([2]float32{0, -0.4}, nmPerLong)
	intent := n.ClearedVisualApproach(&nav.FollowTraffic{
		Position: trafficPos,
		Route:    av.WaypointArray{{Fix: "_36_THRESHOLD", Location: rwy.Threshold}, n.FlightState.ArrivalAirport},
	}, "")
	if u, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected unable: %v", u)
	}
	if fixes := wpNames(n.Waypoints); len(fixes) == 0 || fixes[0] != "_36_3NM_FINAL" {
		t.Fatalf("route = %v, want the aircraft's own join at the 3 nm final", fixes)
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
	sim.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 1SM OVC003"} // IMC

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
	sim.State.METAR["KJFK"] = wx.METAR{ICAO: "KJFK", Raw: "KJFK 1/2SM FG OVC002"}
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
	sim.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 10SM BKN030"} // 3000ft ceiling, VMC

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
	sim.State.METAR["KJFK"] = wx.METAR{Raw: "KJFK 5SM BKN050"} // 5SM visibility, no obscuration phenomena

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
	sim.State.METAR["KJFK"] = metar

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

func TestEffectiveVisualRangeObscurationPenalty(t *testing.T) {
	clear := wx.METAR{Raw: "KJFK 10SM BKN050"}
	haze := wx.METAR{Raw: "KJFK 10SM HZ BKN050"}

	clearRange := clear.EffectiveVisualRange(0, 0)
	hazeRange := haze.EffectiveVisualRange(0, 0)
	if hazeRange >= clearRange {
		t.Fatalf("obscured range = %.2f, clear range = %.2f; expected obscuration penalty", hazeRange, clearRange)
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
	if ac.FieldInSight {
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

func TestWithinVerticalFieldOfView(t *testing.T) {
	tests := []struct {
		name      string
		altDiffFt float32
		distNM    float32
		want      bool
	}{
		// Routine traffic-call geometry must never be blocked; the certification
		// minimum of ~17 degrees down would reject most of these.
		{"leader on the glideslope", -1100, 3, true},
		{"2000 low at a mile", -2000, 1, true},
		{"5000 low at a mile", -5000, 1, true},
		{"4000 above at 2 miles", 4000, 2, true},
		{"co-altitude alongside", 0, 0.2, true},

		// Nearly overhead or underneath: the roof and the floor are in the way.
		{"10000 low at half a mile", -10000, 0.5, false},
		{"8000 above at half a mile", 8000, 0.5, false},
		{"directly underneath", -3000, 0, false},
		{"directly overhead", 3000, 0, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := withinVerticalFieldOfView(test.altDiffFt, test.distNM); got != test.want {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestTrafficIsVisibleRejectsTrafficOverhead(t *testing.T) {
	sim, ac := makeTrafficInSightSim(t)
	// A quarter mile away and 8000 feet up: no window points there.
	traffic := addTrafficAtBearing(sim, ac, "DAL456", 180, 0.25, 8000)

	if sim.trafficIsVisible(ac, traffic) {
		t.Error("expected traffic nearly overhead to be out of the field of view")
	}
}

func TestRelativeAltitudeVisibility(t *testing.T) {
	tests := []struct {
		name      string
		altDiffFt float32
		distNM    float32
		want      float32
	}{
		{"above is against sky", 1000, 3, 1.3},
		{"co-altitude", 0, 3, 1},
		{"directly below at zero range", -1000, 0, 0.7},
		{"leader on the glideslope at 3 miles", -1100, 3, 1},
		{"leader on the glideslope at 6 miles", -1900, 6, 1},
		// Equal depression angles must score equally however far out the target is;
		// that invariance is the whole point of using the angle rather than the
		// altitude difference.
		{"14 degrees down at 2 miles", -3000, 2, 0.94985},
		{"14 degrees down at 4 miles", -6000, 4, 0.94985},
		{"steeply down into terrain", -4000, 1, 0.7},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := relativeAltitudeVisibility(test.altDiffFt, test.distNM); math.Abs(got-test.want) > 1e-4 {
				t.Errorf("got %f, want %f", got, test.want)
			}
		})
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
	ac.RecordSighting(traffic.ADSBCallsign, sim.State.SimTime.Add(-3*time.Minute))

	ac.refreshSeenTraffic(sim.State.SimTime, sim.Aircraft)
	if len(ac.SeenTraffic) != 1 {
		t.Fatal("expected a sighting of still-visible traffic to be retained past its age")
	}

	// Now put it behind the aircraft.
	traffic.Nav.FlightState.Position = math.Offset2LL(ac.Position(), 0, 2)
	ac.refreshSeenTraffic(sim.State.SimTime, sim.Aircraft)
	if len(ac.SeenTraffic) != 0 {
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
	seen := slices.ContainsFunc(vs.AC.SeenTraffic, func(s SeenAircraft) bool { return s.Callsign == "LOW1" })
	if !seen && (looking == nil || looking.TrafficCallsign != "LOW1") {
		t.Errorf("traffic 2,000 feet below matched neither a sighting nor a pending check: %+v %+v", vs.AC.SeenTraffic, looking)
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

	sighting := vs.AC.RecordSighting("DAL456", vs.Sim.State.SimTime.Add(-20*time.Second))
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
	if len(vs.AC.SeenTraffic) != 1 {
		t.Fatalf("expected prior sighting history to be preserved, got %d entries", len(vs.AC.SeenTraffic))
	}
	sighting = requireSeenTraffic(t, vs.AC, "DAL456")
	if sighting.OfferedToMaintainSeparation {
		t.Fatal("new traffic advisory should clear stale offered-to-maintain state")
	}
	if len(vs.Sim.FutureTrafficChecks) != 0 {
		t.Fatal("new traffic advisory should cancel stale delayed traffic-in-sight events")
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

	vs.AC.SeenTraffic = []SeenAircraft{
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

	vs.AC.RecordSighting(traffic.ADSBCallsign, vs.Sim.State.SimTime)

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
	vs.AC.RecordSighting(traffic.ADSBCallsign, vs.Sim.State.SimTime.Add(-3*time.Minute))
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

	vs.AC.SeenTraffic = []SeenAircraft{{
		Callsign:                    traffic.ADSBCallsign,
		SightedTime:                 vs.Sim.State.SimTime.Add(-2 * time.Minute),
		MaintainingVisualSeparation: true,
	}}

	vs.AC.refreshSeenTraffic(vs.Sim.State.SimTime, vs.Sim.Aircraft)
	if len(vs.AC.SeenTraffic) != 1 {
		t.Fatal("maintaining visual separation should persist while the traffic remains visible")
	}

	traffic.Nav.FlightState.Position = math.Point2LL{0, 6.0 / 60}
	vs.AC.refreshSeenTraffic(vs.Sim.State.SimTime, vs.Sim.Aircraft)
	if len(vs.AC.SeenTraffic) != 0 {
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
	vs.AC.FieldInSight = true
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
	if vs.AC.WentAround {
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

		if vs.AC.FieldInSight {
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
	if !vs.AC.FieldInSight {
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
	if vs.AC.FieldInSight {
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

	if !vs.AC.FieldInSight {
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

	if vs.AC.FieldInSight {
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
	vs.AC.FieldInSight = true

	intent, err := vs.ClearedVisual("99")
	if err != nil {
		t.Fatalf("expected nil error (unable is an intent, not an error), got %v", err)
	}
	if _, ok := intent.(speech.UnableIntent); !ok {
		t.Fatalf("expected UnableIntent on invalid runway, got %T", intent)
	}
	if vs.AC.WentAround {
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

func TestScenarioEVAInactiveRunwayIsUnable(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunways(t, "KJFK", []av.Runway{
		{Id: "22L", Heading: 220, Threshold: airportLoc, Elevation: 13},
		{Id: "31R", Heading: 310, Threshold: airportLoc, Elevation: 13},
	})

	vs := NewVisualScenario(t, airportLoc, "22L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.Sim.State.ArrivalRunways = []ArrivalRunway{{Airport: "KJFK", Runway: "22L"}}

	res := vs.Sim.RunAircraftControlCommands(vs.tcw, vs.callsign, "EVA31R", 0, 0, "")

	if res.Error != nil {
		t.Fatalf("expected nil error (unable is an intent, not an error), got %v", res.Error)
	}
	if !strings.Contains(strings.ToLower(res.ReadbackSpokenText), "unable") {
		t.Fatalf("expected unable readback for inactive EVA runway, got %q", res.ReadbackSpokenText)
	}
	if strings.Contains(strings.ToLower(res.ReadbackSpokenText), "expect") {
		t.Fatalf("inactive EVA runway should not produce expect readback, got %q", res.ReadbackSpokenText)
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
	vs.AC.FieldInSight = true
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
	vs.AC.FieldInSight = true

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

func TestScenarioSpontaneousFieldInSight(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc, Elevation: 13})

	// 5nm north of the field, about 18 track miles from landing by way of
	// the point 10nm out on the final from the northwest.
	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
	vs.ReportsFieldWithin(20)

	vs.CheckSpontaneousFieldInSight()

	if !vs.AC.FieldInSight {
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
	if vs.AC.FieldInSight || len(vs.PendingTransmissions()) > 0 {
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

	if vs.AC.FieldInSight {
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
	vs.AC.WillRequestVisualApproach = true

	vs.CheckSpontaneousFieldInSight()

	if !vs.AC.FieldInSight {
		t.Error("expected FieldInSight")
	}
	if !vs.AC.RequestedVisualApproach {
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
	vs.AC.WillRequestVisualApproach = true

	vs.CheckSpontaneousFieldInSight()
	if vs.AC.FieldInSight || vs.AC.RequestedVisualApproach {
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
	vs.AC.VolunteersSightingsExpectingVisual = true
	vs.AC.WillRequestVisualApproach = true
	vs.AC.FieldReportDistance = 20
	vs.AC.Nav.Approach.AssignedId = "_VIS13L"
	vs.AC.Nav.Approach.Assigned = &av.Approach{
		Id:        "_VIS13L",
		Type:      av.VisualApproach,
		Runway:    "13L",
		Waypoints: testApproachWaypoints("KJFK", "13L", airportLoc),
	}

	vs.CheckSpontaneousFieldInSight()

	if vs.AC.RequestedVisualApproach || vs.HasPendingTransmission(PendingTransmissionRequestVisual) {
		t.Error("requested the visual approach it already expects")
	}
	if !vs.HasPendingTransmission(PendingTransmissionSpontaneousFieldInSight) {
		t.Error("expected PendingTransmissionSpontaneousFieldInSight to be enqueued")
	}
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

// AP inquiry must purge any queued FutureFieldCheck even when the aircraft
// already has the field in sight (the early-return path).
func TestAirportInSightInquiryClearsFutureFieldCheckEvenIfAlreadyInSight(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	vs.AC.FieldInSight = true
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

// Visibility checks must not depend on the sim's airport list: VFR flights
// routinely land at satellite fields that aren't among the scenario's airports,
// and looking one up there previously yielded a nil airport and a crash.
func TestAirportVisibilityAirportNotInScenario(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	// A field the scenario doesn't model; the aircraft still knows where it is.
	vs.AC.ArrivalAirport = "KXYZ"

	elig := vs.Sim.checkAirportVisibility(vs.AC)
	if !elig.Visible {
		t.Errorf("Visible = false, want true (reason %v)", elig.Reason)
	}
	if math.Abs(elig.Distance-5) > 0.1 {
		t.Errorf("Distance = %f, want 5", elig.Distance)
	}

	if _, ok := vs.AirportAdvisory(12, 5).(speech.LookForFieldIntent); !ok {
		t.Error("AP should yield a LookForFieldIntent")
	}
}

// With no METAR for the arrival airport, the nearest one stands in for it.
func TestAirportVisibilityFallsBackToNearestMETAR(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})
	setupTestRunway(t, "KXYZ", av.Runway{Id: "13", Heading: 130, Threshold: airportLoc})
	vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)

	vs.AC.ArrivalAirport = "KXYZ"
	vs.Sim.State.METAR["KJFK"] = wx.METAR{ICAO: "KJFK", Raw: "KJFK 1SM OVC003"}

	if elig := vs.Sim.checkAirportVisibility(vs.AC); elig.Reason != visualEligibilityIMC {
		t.Errorf("Reason = %v, want visualEligibilityIMC", elig.Reason)
	}

	// A sim with no weather at all still reads as VMC rather than IMC.
	clear(vs.Sim.State.METAR)
	if elig := vs.Sim.checkAirportVisibility(vs.AC); !elig.Visible {
		t.Errorf("Visible = false with no METAR, want true (reason %v)", elig.Reason)
	}
}

// AP only makes sense for arrivals; asking a departure or an overflight to look
// for its destination gets an unable.
func TestAirportAdvisoryUnableForNonArrival(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KJFK", av.Runway{Id: "13L", Heading: 130, Threshold: airportLoc})

	for _, tc := range []struct {
		name string
		ft   av.TypeOfFlight
	}{
		{"departure", av.FlightTypeDeparture},
		{"overflight", av.FlightTypeOverflight},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vs := NewVisualScenario(t, airportLoc, "13L", math.Point2LL{0, 5.0 / 60}, 180)
			vs.AC.TypeOfFlight = tc.ft

			if _, ok := vs.AirportAdvisory(12, 5).(speech.UnableIntent); !ok {
				t.Error("AP advisory should be unable for a non-arrival")
			}

			intent, err := vs.Sim.AirportInSightInquiry(vs.tcw, vs.callsign)
			if err != nil {
				t.Fatalf("AirportInSightInquiry error: %v", err)
			}
			if _, ok := intent.(speech.UnableIntent); !ok {
				t.Error("bare AP should be unable for a non-arrival")
			}

			if len(vs.Sim.FutureFieldChecks) != 0 {
				t.Errorf("no FutureFieldCheck should be queued, got %d", len(vs.Sim.FutureFieldChecks))
			}
		})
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
	sim.State.METAR["KJFK"] = wx.METAR{ICAO: "KJFK", Raw: "KJFK 1/4SM BR OVC003"}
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
	ac.RecordSighting(traffic.ADSBCallsign, sim.State.SimTime)
	sim.State.METAR["KJFK"] = wx.METAR{ICAO: "KJFK", Raw: "KJFK 1/4SM BR OVC003"}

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

	ac.RecordSighting("DAL456", sim.State.SimTime.Add(-3*time.Minute))

	intent := sim.handleTrafficInSightInquiry(ac)
	ti, ok := intent.(speech.TrafficAdvisoryIntent)
	if !ok {
		t.Fatalf("expected TrafficAdvisoryIntent, got %T", intent)
	}
	if ti.Response != speech.TrafficResponseTrafficSeen {
		t.Fatalf("expected TrafficResponseTrafficSeen, got %v", ti.Response)
	}
	if n := len(ac.SeenTraffic); n != 1 {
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
