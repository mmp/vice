// sim/visibility_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/wx"
)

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
				setStationMETAR(s, "KJFK", wx.METAR{Raw: "KJFK 1SM OVC003"}) // 1SM vis, 300ft ceiling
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
				clearStationMETAR(s, "KJFK")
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
				clearStationMETAR(s, "KJFK")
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
				setStationMETAR(s, "KJFK", wx.METAR{Raw: "KJFK 5SM BKN050"}) // 5SM vis
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 8.0 / 60}, 180), // 8nm out > 5SM
			wantField: false,
		},
		{
			name: "Good visibility, aircraft within vis range",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				setStationMETAR(s, "KJFK", wx.METAR{Raw: "KJFK 10SM BKN050"}) // 10SM vis
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 8.0 / 60}, 180), // 8nm out < 10SM
			wantField: true,
		},
		{
			name: "3SM visibility, aircraft at 5nm — beyond vis",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				setStationMETAR(s, "KJFK", wx.METAR{Raw: "KJFK 3SM BKN050"}) // 3SM vis, VMC ceiling
				return s
			}(),
			ac:        makeVisualTestAircraft(math.Point2LL{0, 5.0 / 60}, 180), // 5nm > 3SM
			wantField: false,
		},
		{
			name: "VMC surface but aircraft above ceiling",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				setStationMETAR(s, "KJFK", wx.METAR{Raw: "KJFK 10SM BKN030"}) // 3000ft ceiling, VMC
				return s
			}(),
			ac:        makeVisualTestAircraftAlt(math.Point2LL{0, 5.0 / 60}, 180, 4000), // above ceiling (elev 0 + 3000)
			wantField: false,
		},
		{
			name: "VMC surface, aircraft below ceiling",
			sim: func() *Sim {
				s := makeVisualTestSim(airportLoc, "13L")
				setStationMETAR(s, "KJFK", wx.METAR{Raw: "KJFK 10SM BKN050"}) // 5000ft ceiling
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

func TestEffectiveVisualRangeObscurationPenalty(t *testing.T) {
	clear := wx.METAR{Raw: "KJFK 10SM BKN050"}
	haze := wx.METAR{Raw: "KJFK 10SM HZ BKN050"}

	clearRange := clear.EffectiveVisualRange(0, 0)
	hazeRange := haze.EffectiveVisualRange(0, 0)
	if hazeRange >= clearRange {
		t.Fatalf("obscured range = %.2f, clear range = %.2f; expected obscuration penalty", hazeRange, clearRange)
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
	setStationMETAR(vs.Sim, "KJFK", wx.METAR{ICAO: "KJFK", Raw: "KJFK 1SM OVC003"})

	if elig := vs.Sim.checkAirportVisibility(vs.AC); elig.Reason != visualEligibilityIMC {
		t.Errorf("Reason = %v, want visualEligibilityIMC", elig.Reason)
	}

	// A sim with no weather at all still reads as VMC rather than IMC.
	clearAllStationMETAR(vs.Sim)
	if elig := vs.Sim.checkAirportVisibility(vs.AC); !elig.Visible {
		t.Errorf("Visible = false with no METAR, want true (reason %v)", elig.Reason)
	}
}
