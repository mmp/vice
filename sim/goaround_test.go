// sim/goaround_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
)

func TestGetGoAroundController(t *testing.T) {
	sidDepartures := map[string]TCP{"KIND/DAWNN1": "1E", "KIND/ROCKY1": "1W"}
	runwayDepartures := map[string]TCP{"KIND/5L": "1W", "KIND/23R": "1E"}

	tests := []struct {
		name       string
		goArounds  map[string]TCP
		departures map[string]TCP
		fixPairs   *FixPairConfiguration
		configId   string
		fp         *FlightPlan // associated with the aircraft
		stars      *FlightPlan // in the STARS computer, unassociated
		want       TCP
	}{
		{
			name:       "runway go-around assignment",
			goArounds:  map[string]TCP{"KIND/5L": "1S", "KIND": "1N"},
			departures: map[string]TCP{"KIND": "1E"},
			fp:         &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want:       "1S",
		},
		{
			name:       "airport go-around assignment",
			goArounds:  map[string]TCP{"KIND/23R": "1S", "KIND": "1N"},
			departures: map[string]TCP{"KIND": "1E"},
			fp:         &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want:       "1N",
		},
		{
			name:       "airport departure assignment",
			departures: map[string]TCP{"KIND": "1E"},
			fp:         &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want:       "1E",
		},
		{
			name:       "runway departure assignment",
			departures: runwayDepartures,
			fp:         &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want:       "1W",
		},
		{
			name:       "SID departure assignments: tracking controller",
			departures: sidDepartures,
			fp:         &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want:       "1B",
		},
		{
			name:     "fix-pair wildcard departure rule",
			configId: "STD",
			fixPairs: &FixPairConfiguration{
				Assignments: FixPairAssignments{
					Departure: []FixPairAssignmentRow{
						{FixPair: [2]string{"IND", "DAW"}, TCP: map[string]TCP{"STD": "1W"}},
						{FixPair: [2]string{"IND", "*"}, TCP: map[string]TCP{"STD": "1E"}},
					},
				},
			},
			fp:   &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want: "1E",
		},
		{
			name:      "go-around assignment overrides fix-pair wildcard",
			goArounds: map[string]TCP{"KIND": "1N"},
			configId:  "STD",
			fixPairs: &FixPairConfiguration{
				Assignments: FixPairAssignments{
					Departure: []FixPairAssignmentRow{
						{FixPair: [2]string{"IND", "*"}, TCP: map[string]TCP{"STD": "1E"}},
					},
				},
			},
			fp:   &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want: "1N",
		},
		{
			name:     "fix-pair specific-only rows fall back to tracking controller",
			configId: "STD",
			fixPairs: &FixPairConfiguration{
				Assignments: FixPairAssignments{
					Departure: []FixPairAssignmentRow{
						{FixPair: [2]string{"IND", "DAW"}, TCP: map[string]TCP{"STD": "1W"}},
					},
				},
			},
			fp:   &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want: "1B",
		},
		{
			name:       "unassociated flight plan's tracking controller",
			departures: sidDepartures,
			stars:      &FlightPlan{ACID: "DAL49", TrackingController: "1B"},
			want:       "1B",
		},
		{
			name:       "no flight plan: frequency",
			departures: sidDepartures,
			want:       "_TOWER",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &Sim{
				GoAroundAssignments:  tc.goArounds,
				DepartureAssignments: tc.departures,
				ControlPositions: map[TCP]*av.Controller{
					"1B": {Position: "1B"},
					"1D": {Position: "1D"},
					"1E": {Position: "1E"},
					"1G": {Position: "1G"},
					"1W": {Position: "1W"},
				},
				STARSComputer: makeSTARSComputer("IND"),
				State: &CommonState{
					StaticState: StaticState{
						ConfigurationId: tc.configId,
						FacilityAdaptation: FacilityAdaptation{
							FixPairConfiguration: tc.fixPairs,
						},
					},
				},
			}
			if tc.stars != nil {
				s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, tc.stars)
			}

			ac := &Aircraft{
				ADSBCallsign:        "DAL49",
				FlightPlan:          tc.fp,
				ControllerFrequency: "_TOWER", // after "contact tower"
			}
			ac.ArrivalAirport = "KIND"
			ac.Nav.Approach.Assigned = &av.Approach{Runway: "5L"}

			if got := s.getGoAroundController(ac); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGoAround checks that an aircraft cleared for an approach goes around on
// the controller's instruction, stays on the controller's frequency, and takes
// the instructions that follow, and that others refuse.
func TestGoAround(t *testing.T) {
	newSim := func(t *testing.T) (*Sim, *Aircraft) {
		s, callsign := newCommandTestSim(t)
		rwy, ok := av.LookupRunway(db.Lookups{}, "KJFK", "22L")
		opp, oppOk := av.LookupOppositeRunway(db.Lookups{}, "KJFK", "22L")
		if !ok || !oppOk {
			t.Fatal("KJFK 22L not found")
		}
		ac := s.Aircraft[callsign]
		ac.ArrivalAirport = "KJFK"
		ac.Nav.FlightState.ArrivalAirport.Fix = "KJFK"
		ac.Nav.FlightState.Altitude = 1500
		ac.Nav.Approach.Assigned.Threshold = rwy.Threshold
		ac.Nav.Approach.Assigned.OppositeThreshold = opp.Threshold
		return s, ac
	}
	run := func(t *testing.T, s *Sim, ac *Aircraft, commands string) string {
		res := s.RunControlCommands(E2ETCW(), ac.ADSBCallsign, commands, 0, 0, "", true)
		if res.Error != nil {
			t.Fatal(res.Error)
		}
		return res.ReadbackSpokenText
	}

	t.Run("not cleared", func(t *testing.T) {
		s, ac := newSim(t)
		if rb := run(t, s, ac, "GOA"); ac.Instructions.WentAround || !strings.Contains(rb, "unable") {
			t.Errorf("went around without a clearance: %q", rb)
		}
	})

	t.Run("cleared", func(t *testing.T) {
		s, ac := newSim(t)
		hdg := math.MagneticHeading(250)
		ac.Nav.Heading = nav.Heading{Assigned: &hdg}
		ac.Nav.Approach.Cleared = true
		freq := ac.ControllerFrequency
		if rb := run(t, s, ac, "GOA"); !strings.Contains(rb, "going around") {
			t.Errorf("readback %q", rb)
		}
		if !ac.Instructions.WentAround || ac.Nav.Approach.EffectivelyCleared() || ac.Nav.Heading.Assigned != nil {
			t.Errorf("the aircraft is still on the approach or its heading: %+v", ac.Nav.Instructions)
		}
		if alt, _, _ := ac.Nav.TargetAltitude(); alt != 2000 {
			t.Errorf("altitude %.0f, want 2000", alt)
		}
		h, ok := ac.Nav.Waypoints[0].HeadingAction()
		if !ok || h.Heading == 0 {
			t.Error("no heading at the end of the runway")
		}
		for _, g := range ac.Nav.Waypoints[0].ActionGroups() {
			if g.Actions.GoAroundContactController != "" {
				t.Error("the pilot will leave the controller's frequency")
			}
		}
		if ac.ControllerFrequency != freq {
			t.Errorf("on frequency %q, want %q", ac.ControllerFrequency, freq)
		}
	})

	t.Run("above the go-around altitude", func(t *testing.T) {
		s, ac := newSim(t)
		ac.Nav.FlightState.Altitude = 4020
		ac.Nav.Approach.Cleared = true
		run(t, s, ac, "GOA")
		if alt, _, _ := ac.Nav.TargetAltitude(); alt != 4000 {
			t.Errorf("altitude %.0f, want 4000", alt)
		}
	})

	t.Run("with instructions", func(t *testing.T) {
		for _, commands := range []string{"GOA HRWY A30", "GOA A30 HRWY"} {
			s, ac := newSim(t)
			ac.Nav.Approach.Cleared = true
			rb := run(t, s, ac, commands)
			if strings.Contains(rb, "unable") || !strings.Contains(rb, "runway heading") {
				t.Errorf("%s: readback %q", commands, rb)
			}
			if hdg, ok := ac.Nav.AssignedHeading(); !ok || math.HeadingDifference(hdg, 224) > 15 {
				t.Errorf("%s: assigned heading %v %v", commands, hdg, ok)
			}
		}
	})

	t.Run("pending tower switch", func(t *testing.T) {
		s, ac := newSim(t)
		ac.Nav.Approach.Cleared = true
		s.FutureFrequencyChanges = []FutureFrequencyChange{{ADSBCallsign: ac.ADSBCallsign}}
		run(t, s, ac, "GOA")
		if len(s.FutureFrequencyChanges) > 0 {
			t.Error("the pilot will still switch to tower")
		}
	})

	t.Run("undone", func(t *testing.T) {
		s, ac := newSim(t)
		ac.Nav.Approach.Cleared = true
		run(t, s, ac, "GOA")
		run(t, s, ac, "ROLLBACK")
		if ac.Instructions.WentAround || !ac.Nav.Approach.Cleared {
			t.Error("the go-around was not undone")
		}
	})
}

// Tower sends an arrival around for spacing only once its pilot is on the
// tower frequency, not while switching to it.
func TestSpacingGoAroundWaitsForTower(t *testing.T) {
	s := NewTestSim(testLogger())
	s.STARSComputer = makeSTARSComputer("TEST")
	s.State.LaunchConfig.EnableTowerGoArounds = true
	front, trailing := MakeTestAircraft("UAL123", "22L"), MakeTestAircraft("DAL456", "22L")
	front.Nav.FlightState.Position = [2]float32{0, 1.0 / 60}
	trailing.Nav.FlightState.Position = [2]float32{0, 1.5 / 60}
	for _, ac := range []*Aircraft{front, trailing} {
		ac.AircraftType = "A320"
		ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
		ac.Nav.Approach.Cleared = true
		ac.Instructions.SentToAirportFrequency = true
		s.Aircraft[ac.ADSBCallsign] = ac
	}

	s.checkFinalApproachSpacing()
	if trailing.GoAround.SentForSpacing {
		t.Error("sent around before switching to the tower")
	}
	front.ControllerFrequency, trailing.ControllerFrequency = towerFrequency, towerFrequency
	s.checkFinalApproachSpacing()
	if !trailing.GoAround.SentForSpacing {
		t.Error("not sent around on the tower frequency")
	}
}
