// sim/approach_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"maps"
	"regexp"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/wx"
)

// TestClearanceLeftToExpectedApproach checks the clearances that leave the
// approach or its runway to the one the aircraft expects.
func TestClearanceLeftToExpectedApproach(t *testing.T) {
	run := func(s *Sim, callsign av.ADSBCallsign, command string) *Aircraft {
		s.RunControlCommands(E2ETCW(), callsign, command, 0, 0, "", false)
		return s.Aircraft[callsign]
	}

	for command, cleared := range map[string]bool{"CRWY22L": true, "CSIRWY22L": true, "CRWY4R": false, "AROSLY/CRWY4R": false} {
		s, callsign := newCommandTestSim(t)
		if ac := run(s, callsign, command); ac.Nav.Approach.EffectivelyCleared() != cleared {
			t.Errorf("%s: cleared %v for the expected ILS 22L, want %v", command, !cleared, cleared)
		}
	}

	t.Run("CVA with no expected approach", func(t *testing.T) {
		s, callsign := newCommandTestSim(t)
		ac := s.Aircraft[callsign]
		ac.Nav.Approach = nav.Approach{}
		ac.Sightings.FieldInSight = true
		if run(s, callsign, "CVA"); ac.Nav.Approach.Cleared {
			t.Errorf("CVA with no runway to take was not refused")
		}
	})

	// CVA is the visual to the expected approach's runway, and C for an
	// expected visual is the clearance for that visual.
	for _, fieldInSight := range []bool{false, true} {
		readback := func(expect, command string) string {
			s, callsign := newCommandTestSim(t)
			s.Aircraft[callsign].Sightings.FieldInSight = fieldInSight
			if expect != "" {
				run(s, callsign, expect)
			}
			return s.RunControlCommands(E2ETCW(), callsign, command, 0, 0, "", false).ReadbackSpokenText
		}
		if cva, want := readback("", "CVA"), readback("", "CVA22L"); cva != want {
			t.Errorf("field in sight %v: CVA reads back %q, CVA22L %q", fieldInSight, cva, want)
		}
		if c, want := readback("EVA22L", "C"), readback("EVA22L", "CVA22L"); c != want {
			t.Errorf("field in sight %v: C reads back %q, CVA22L %q", fieldInSight, c, want)
		}
	}
}

// TestClearanceHoldShort checks that a clearance with a hold-short runway
// passes the runway on to the pilot.
func TestClearanceHoldShort(t *testing.T) {
	for _, command := range []string{"CI22L/LAHSO4R", "C/LAHSO4R", "CRWY22L/LAHSO4R"} {
		s, callsign := newCommandTestSim(t)
		approach, straightIn, ok := s.parseApproachClearance(command)
		if !ok {
			t.Fatalf("%s is not a clearance", command)
		}
		intent, err := s.ClearedApproach(E2ETCW(), callsign, approach, straightIn, 0)
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		if ci, ok := intent.(speech.ClearedApproachIntent); !ok || ci.LAHSORunway != "4R" {
			t.Errorf("%s: got %#v, want a clearance holding short of 4R", command, intent)
		}
	}
}

// TestClearanceWithoutExpect checks that an aircraft told to expect no
// approach takes a clearance for one that its route leads onto, and only
// that. Cleared for "the approach" after RWY, it takes one to that runway.
func TestClearanceWithoutExpect(t *testing.T) {
	tests := []struct {
		name     string
		command  string
		heading  bool
		accepted bool
		runway   av.RunwayID // the runway the aircraft was told to expect
	}{
		{"route leads onto the approach", "CI22L", false, true, ""},
		{"straight in", "CSII22L", false, true, ""},
		{"at a fix of the approach", "AROSLY/CI22L", false, true, ""},
		{"at a fix off the approach", "AWAVEY/CI22L", false, false, ""},
		{"on a heading", "CI22L", true, false, ""},
		{"no approach named", "C", false, true, ""},
		{"no approach named, on a heading", "C", true, false, ""},
		{"runway named", "CRWY22L", false, true, ""},
		{"runway with no approach the route leads onto", "CRWY4R", false, false, ""},
		{"at a fix with no approach named", "AROSLY/C", false, true, ""},
		{"at a fix with the runway named", "AROSLY/CRWY22L", false, true, ""},
		{"at a fix off the approach with no approach named", "AWAVEY/C", false, false, ""},
		{"no approach named, its runway expected", "C", false, true, "22L"},
		{"no approach named, another runway expected", "C", false, false, "4R"},
		{"runway named over the expected one", "CRWY22L", false, true, "4R"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, callsign := newCommandTestSim(t)
			ac := s.Aircraft[callsign]
			ac.Nav.Approach = nav.Approach{ExpectedRunway: tt.runway}
			if tt.heading {
				hdg := math.MagneticHeading(270)
				ac.Nav.Heading = nav.Heading{Assigned: &hdg}
			}
			s.RunControlCommands(E2ETCW(), callsign, tt.command, 0, 0, "", false)
			if accepted := ac.Nav.Approach.EffectivelyCleared(); accepted != tt.accepted {
				t.Errorf("%s: cleared %v, want %v", tt.command, accepted, tt.accepted)
			}
			if !tt.accepted && ac.Nav.Approach.Assigned != nil {
				t.Errorf("%s: refused clearance left the aircraft expecting %s", tt.command, ac.Nav.Approach.AssignedId)
			}
		})
	}
}

// TestReportEstablished checks that a pilot told to report established says
// so once they are, and that one not cleared for an approach says so.
func TestReportEstablished(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	res := s.RunControlCommands(E2ETCW(), callsign, "REPEST", 0, 0, "", false)
	if got := strings.ToLower(res.ReadbackSpokenText); !strings.Contains(got, "not cleared") {
		t.Errorf("read back %q, want that the aircraft is not cleared for an approach", got)
	}

	ac.Nav.Approach.Cleared = true
	s.RunControlCommands(E2ETCW(), callsign, "REPEST", 0, 0, "", false)
	if !ac.Instructions.ReportEstablished {
		t.Fatal("not waiting to report established")
	}
	s.checkReportEstablished(ac)
	if len(s.PendingContacts) != 0 && len(s.PendingContacts[TCP(ac.ControllerFrequency)]) != 0 {
		t.Error("reported established before the aircraft was")
	}

	ac.Nav.Approach.InterceptState = nav.OnApproachCourse
	s.checkReportEstablished(ac)
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	pt := s.NextPilotTransmission(E2ETCW())
	if pt == nil || !strings.Contains(strings.ToLower(pt.Written), "established") {
		t.Fatalf("next call %+v, want the report of being established", pt)
	}
	if ac.Instructions.ReportEstablished {
		t.Error("still waiting to report established after the report")
	}
}

// queueEstablishedReport has the pilot of the command test sim's aircraft,
// cleared for the approach and told to report established, become
// established and wait to say so.
func queueEstablishedReport(t *testing.T) (*Sim, *Aircraft) {
	t.Helper()
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach.Cleared = true
	s.RunControlCommands(E2ETCW(), callsign, "REPEST", 0, 0, "", false)
	ac.Nav.Approach.InterceptState = nav.OnApproachCourse
	s.checkReportEstablished(ac)
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	if s.NextPilotTransmission(E2ETCW()) == nil {
		t.Fatal("no report of being established waiting")
	}
	return s, ac
}

// TestEstablishedReportDroppedOffApproach checks that a pilot waiting to
// report established says nothing once an instruction takes the aircraft
// off the approach.
func TestEstablishedReportDroppedOffApproach(t *testing.T) {
	for _, cmd := range []string{"CAC", "H270", "A40", "DWAVEY", "RST"} {
		s, ac := queueEstablishedReport(t)
		if res := s.RunControlCommands(E2ETCW(), ac.ADSBCallsign, cmd, 0, 0, "", false); res.Error != nil {
			t.Fatalf("%s: %v", cmd, res.Error)
		}
		if pt := s.NextPilotTransmission(E2ETCW()); pt != nil {
			t.Errorf("%s: pilot still says %q", cmd, pt.Written)
		}
	}
}

// TestReportEstablishedEndsWithFrequencyChange checks that a pilot asked to
// report established does not report to the next controller.
func TestReportEstablishedEndsWithFrequencyChange(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach.Cleared = true
	s.RunControlCommands(E2ETCW(), callsign, "REPEST", 0, 0, "", false)
	s.setControllerFrequency(ac, "3C")
	ac.Nav.Approach.InterceptState = nav.OnApproachCourse
	s.checkReportEstablished(ac)
	if len(s.PendingContacts["3C"]) != 0 {
		t.Errorf("reported established to the next controller: %+v", s.PendingContacts["3C"])
	}
}

// TestSayApproachRequest checks that a pilot asks for an approach to a runway
// in use, the same one each time, mostly an ILS or a visual, and a visual only
// when the weather allows one.
func TestSayApproachRequest(t *testing.T) {
	s, _ := newCommandTestSim(t)
	ap := s.State.Airports["KJFK"]
	maps.Copy(ap.Approaches, map[string]*av.Approach{
		"R22L": {Type: av.RNAVApproach, Runway: "22L", FullName: "RNAV Runway 22L"},
		"V22L": {Type: av.VORApproach, Runway: "22L", FullName: "VOR Runway 22L"},
		"I4R":  {Type: av.ILSApproach, Runway: "4R", FullName: "ILS Runway 4R"},
	})
	s.State.ArrivalRunways = []ArrivalRunway{{Airport: "KJFK", Runway: "22L"}}

	requests := func() map[string]int {
		counts := make(map[string]int)
		for i := range 300 {
			ac := MakeTestAircraft(av.ADSBCallsign(fmt.Sprintf("AAL%d", i)), "22L")
			_, r := s.requestedApproach(ac)
			if _, again := s.requestedApproach(ac); r != again {
				t.Fatalf("%s asked for %q, then for something else", ac.ADSBCallsign, r)
			} else {
				counts[r]++
			}
		}
		return counts
	}

	counts := requests()
	if counts["ILS Runway 4R"] > 0 || counts[""] > 0 {
		t.Errorf("requests %v include an approach to a runway not in use", counts)
	}
	preferred := counts["ILS Runway 22L"] + counts["Visual Approach Runway 22L"]
	if preferred < 2*counts["RNAV Runway 22L"] || counts["RNAV Runway 22L"] < counts["VOR Runway 22L"] {
		t.Errorf("requests %v, want mostly the ILS or the visual, then the RNAV", counts)
	}

	setStationMETAR(s, "KJFK", wx.METAR{ICAO: "KJFK", Raw: "KJFK 1SM OVC004"})
	if counts := requests(); counts["Visual Approach Runway 22L"] > 0 {
		t.Errorf("requests %v include a visual in IMC", counts)
	}

	// Nor a visual approach that the scenario configures.
	ap.Approaches["VIS22L"] = &av.Approach{Type: av.VisualApproach, Runway: "22L", FullName: "Visual Runway 22L"}
	if counts := requests(); counts["Visual Runway 22L"] > 0 {
		t.Errorf("requests %v include a configured visual in IMC", counts)
	}
}

// An arrival that hasn't been radar identified asks for its approach in the
// position report it gives on first contact. A visual approach to an
// airport without a tower, KMMK, is to the airport, not a runway.
func TestPositionCheckInRequestsApproach(t *testing.T) {
	db.InitDB()
	for _, tt := range []struct {
		airport  av.ICAOAirportCode
		approach string
		want     string
	}{
		{"KMMK", "_VIS18", `visual( approach)? (at|into) KMMK`},
		{"KJFK", "_VIS22L", `Visual Approach Runway 22L (at|into) KJFK`},
	} {
		s := NewTestSim(testLogger())
		ac := MakeTestAircraft("N123AB", "18")
		ac.ArrivalAirport = tt.airport
		ac.ApproachRequest = tt.approach
		s.Aircraft[ac.ADSBCallsign] = ac
		pt, err := s.renderContact(PendingContact{ADSBCallsign: "N123AB", TCP: "125.0",
			Type: PendingTransmissionPositionCheckIn, RequestsApproach: true})
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(tt.want).MatchString(pt.Written) {
			t.Errorf("check-in %q; want the request %q", pt.Written, tt.want)
		}
	}
}

// A pilot who already expects an approach, from the scenario or an earlier
// controller, asks for no other.
func TestApproachRequestKeepsExpectedApproach(t *testing.T) {
	db.InitDB()
	s := NewTestSim(testLogger())
	s.State.Airports["KMMK"] = &av.Airport{}
	ac := MakeTestAircraft("N123AB", "18")
	ac.ArrivalAirport = "KMMK"
	ac.FlightRules = av.FlightRulesIFR
	s.Aircraft[ac.ADSBCallsign] = ac

	s.requestApproachAtSpawn(ac)
	if s.requestApproachOnContact(ac, "125.0", "") || ac.ApproachRequest != "" || ac.Nav.Approach.AssignedId != "I18" {
		t.Errorf("request %q, expecting %q; want no request and still I18", ac.ApproachRequest, ac.Nav.Approach.AssignedId)
	}
}

// In instrument conditions, a pilot whose runways in use have only visual
// approaches asks for an instrument approach to another runway.
func TestApproachRequestOffVisualOnlyRunway(t *testing.T) {
	s, _ := newCommandTestSim(t)
	ap := s.State.Airports["KJFK"]
	ap.Approaches = map[string]*av.Approach{
		"VIS22L": {Type: av.VisualApproach, Runway: "22L", FullName: "Visual Runway 22L"},
		"I4R":    {Type: av.ILSApproach, Runway: "4R", FullName: "ILS Runway 4R"},
	}
	s.State.ArrivalRunways = []ArrivalRunway{{Airport: "KJFK", Runway: "22L"}}
	ac := MakeTestAircraft("N123AB", "22L")

	if id, _ := s.requestedApproach(ac); id == "I4R" {
		t.Errorf("asked for %s in visual conditions; want an approach to 22L", id)
	}
	setStationMETAR(s, "KJFK", wx.METAR{ICAO: "KJFK", Raw: "KJFK 1SM OVC004"})
	if id, _ := s.requestedApproach(ac); id != "I4R" {
		t.Errorf("asked for %q in instrument conditions; want I4R", id)
	}
}

// TestVisualApproachToAirport checks a visual approach for which the
// controller names no runway. KMMK has no tower, so ATC clears the visual
// approach to the airport (7110.65 7-4-3c4): a pilot who expects no
// approach chooses the runway and does not say it. KJFK has a tower, and
// there the visual approach is to the runway of the expected approach.
func TestVisualApproachToAirport(t *testing.T) {
	untowered := func(t *testing.T) (*Sim, *Aircraft) {
		s, callsign := newCommandTestSim(t)
		ac := s.Aircraft[callsign]
		ac.ArrivalAirport = "KMMK"
		ac.Nav.FlightState.ArrivalAirport = av.Waypoint{Fix: "KMMK"}
		ac.Nav.Approach = nav.Approach{}
		s.State.Airports["KMMK"] = &av.Airport{}
		s.State.ArrivalRunways = []ArrivalRunway{{Airport: "KMMK", Runway: "18"}}
		return s, ac
	}
	// The readback of a visual approach to the airport ends with the
	// approach, before the callsign: "cleared visual approach, November..."
	toAirport := regexp.MustCompile(`visual( approach)?,`)
	readback := func(s *Sim, ac *Aircraft, command string) string {
		res := s.RunControlCommands(E2ETCW(), ac.ADSBCallsign, command, 0, 0, "", false)
		if res.Error != nil {
			t.Fatalf("%s: %v", command, res.Error)
		}
		return strings.ToLower(res.ReadbackSpokenText)
	}

	t.Run("expect", func(t *testing.T) {
		s, ac := untowered(t)
		rb := readback(s, ac, "EVA")
		if ac.Nav.Approach.AssignedId != "_VIS18" || !toAirport.MatchString(rb) {
			t.Errorf("EVA: expecting %q, read back %q; want the visual to 18 with no runway said", ac.Nav.Approach.AssignedId, rb)
		}
	})
	t.Run("cleared", func(t *testing.T) {
		s, ac := untowered(t)
		ac.Sightings.FieldInSight = true
		rb := readback(s, ac, "CVA")
		if !ac.Nav.Approach.Cleared || !toAirport.MatchString(rb) {
			t.Errorf("CVA: cleared %v, read back %q; want cleared with no runway said", ac.Nav.Approach.Cleared, rb)
		}
	})
	t.Run("cleared for a visual expected from the scenario", func(t *testing.T) {
		s, ac := untowered(t)
		ac.ExpectApproach("_VIS36", s.State.Airports["KMMK"], false)
		ac.Sightings.FieldInSight = true
		rb := readback(s, ac, "CVA")
		if ac.Nav.Approach.AssignedId != "_VIS36" || !ac.Nav.Approach.Cleared || !toAirport.MatchString(rb) {
			t.Errorf("CVA: cleared %v for %q, read back %q; want the visual to 36 with no runway said",
				ac.Nav.Approach.Cleared, ac.Nav.Approach.AssignedId, rb)
		}
	})
	t.Run("towered", func(t *testing.T) {
		s, callsign := newCommandTestSim(t)
		ac := s.Aircraft[callsign]
		rb := readback(s, ac, "EVA")
		if ac.Nav.Approach.AssignedId != "_VIS22L" || !strings.Contains(rb, "two two left") {
			t.Errorf("EVA: expecting %q, read back %q; want the visual to 22L with the runway said", ac.Nav.Approach.AssignedId, rb)
		}

		ac.Nav.Approach = nav.Approach{}
		if readback(s, ac, "EVA"); ac.Nav.Approach.Assigned != nil {
			t.Errorf("EVA with no expected approach: expecting %q; want a refusal", ac.Nav.Approach.AssignedId)
		}
	})
}
