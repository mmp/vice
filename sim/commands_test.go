// sim/commands_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
)

// TestSayAircraftType checks that a pilot says the type of aircraft they are
// flying.
func TestSayAircraftType(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	s.Aircraft[callsign].AircraftType = "C172"
	said := make(map[string]bool)
	for range 100 {
		res := s.RunControlCommands(E2ETCW(), callsign, "SAC", 0, 0, "", false)
		if res.Error != nil {
			t.Fatal(res.Error)
		}
		answer, _, _ := strings.Cut(res.ReadbackSpokenText, ",")
		said[strings.ToLower(answer)] = true
	}
	want := map[string]bool{"we're a skyhawk": true, "skyhawk": true,
		"we're a cessna one seventy-two": true, "cessna one seventy-two": true}
	if !maps.Equal(said, want) {
		t.Errorf("said %v, want %v", said, want)
	}
}

// TestDescendViaDropsAltitudeRequest checks that a pilot waiting to ask for
// an altitude says nothing after a descend via clearance.
func TestDescendViaDropsAltitudeRequest(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.STAR = "PARCH3"
	for i := range ac.Nav.Waypoints {
		ac.Nav.Waypoints[i].SetOnSTAR(true)
	}
	s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionRequestAltitude)
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	if s.NextPilotTransmission(E2ETCW()) == nil {
		t.Fatal("no altitude request waiting")
	}
	if res := s.RunControlCommands(E2ETCW(), callsign, "DVS", 0, 0, "", false); res.Error != nil {
		t.Fatal(res.Error)
	}
	if pt := s.NextPilotTransmission(E2ETCW()); pt != nil {
		t.Errorf("pilot still says %q", pt.Written)
	}
}

// An approved change to the advisory frequency at a fix ends with the
// approach clearance it came with, as a tower contact does; a frequency
// change to the next controller at a fix doesn't depend on it.
func TestAdvisoryAtFixEndsWithClearance(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.ArrivalAirport = "KMMK"
	ac.FlightPlan.TrackingController = "125.0"
	ac.Nav.Approach.Cleared = true
	if res := s.RunControlCommands(E2ETCW(), callsign, "AROSLY/FC", 0, 0, "", false); res.Error != nil {
		t.Fatal(res.Error)
	}
	if fc := ac.Instructions.ConditionalContact; fc == nil || !fc.AirportFrequency {
		t.Fatalf("contact at ROSLY %+v; want one to the airport's frequency", fc)
	}
	s.RunControlCommands(E2ETCW(), callsign, "CAC", 0, 0, "", false)
	ac.dropVoidAirportContact()
	if ac.Instructions.ConditionalContact != nil {
		t.Error("the change to advisory at ROSLY outlived the approach clearance")
	}

	ac.Instructions.ConditionalContact = &ConditionalContact{Fix: "ROSLY", Command: "FC", TCW: E2ETCW()}
	ac.dropVoidAirportContact()
	if ac.Instructions.ConditionalContact == nil {
		t.Error("a frequency change to the next controller ended with the approach clearance")
	}
}

// TestTowerContactAtFixEndsWithClearance checks that a tower contact at a fix
// stands while the approach clearance it came with does, and ends with it.
func TestTowerContactAtFixEndsWithClearance(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach.Cleared = true
	if res := s.RunControlCommands(E2ETCW(), callsign, "AROSLY/TO", 0, 0, "", false); res.Error != nil {
		t.Fatal(res.Error)
	}
	ac.dropVoidAirportContact()
	if ac.Instructions.ConditionalContact == nil {
		t.Fatal("tower contact at ROSLY dropped while cleared")
	}
	s.RunControlCommands(E2ETCW(), callsign, "CAC", 0, 0, "", false)
	ac.dropVoidAirportContact()
	if ac.Instructions.ConditionalContact != nil {
		t.Errorf("tower contact at %s outlived the approach clearance", ac.Instructions.ConditionalContact.Fix)
	}
}

// TestSTARRunwayTransition checks which runway transition of a STAR a
// descend via clearance names by the direction of landing: one for an
// arrival runway in use, and otherwise the first in runway order.
func TestSTARRunwayTransition(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	wps := av.WaypointArray{{Fix: "ROSLY"}}
	ac.STARRunwayWaypoints = map[av.RunwayID]av.WaypointArray{"22L": wps, "22R": wps, "4R": wps}

	pick := func(runway av.RunwayID, landing string) av.RunwayID {
		tr, unable := s.starRunwayTransition(ac, runway, landing)
		if unable != nil {
			return "unable"
		}
		return tr.Runway
	}
	if got := pick("", "south"); got != "22L" {
		t.Errorf("landing south: got %s, want 22L", got)
	}
	s.State.ArrivalRunways = []ArrivalRunway{{Airport: "KJFK", Runway: "22R"}}
	if got := pick("", "south"); got != "22R" {
		t.Errorf("landing south with 22R in use: got %s, want 22R", got)
	}
	if got := pick("", "north"); got != "4R" {
		t.Errorf("landing north: got %s, want 4R", got)
	}
	if got := pick("", "west"); got != "unable" {
		t.Errorf("landing west: got %s, want unable", got)
	}
	if got := pick("31L", ""); got != "unable" {
		t.Errorf("runway 31L: got %s, want unable", got)
	}

	ac.STARRunwayWaypoints = nil
	if got := pick("", "west"); got != "" {
		t.Errorf("a STAR without runway transitions: got %q, want no runway", got)
	}
}

// TestContactAtFix checks that a frequency change given for a fix happens
// when the aircraft passes the fix, and that "FAF" names the final approach
// fix of the approach.
func TestContactAtFix(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ils := *ac.Nav.Approach.Assigned
	ils.Waypoints = []av.WaypointArray{slices.Clone(ils.Waypoints[0])}
	ils.Waypoints[0][0].SetFAF(true)
	ac.Nav.Approach.Assigned, ac.Nav.Approach.Cleared = &ils, true

	intent, err := s.runOneControlCommand(E2ETCW(), callsign, "AFAF/TO/118100", 0)
	if err != nil {
		t.Fatal(err)
	}
	if ti, ok := intent.(speech.ContactTowerIntent); !ok || ti.AtFix != "ROSLY" {
		t.Fatalf("got %T %+v, want contact tower at ROSLY", intent, intent)
	}
	frequency := ac.ControllerFrequency

	s.contactAtPassedFix(ac, "CAMRN")
	if ac.Instructions.SentToAirportFrequency || ac.ControllerFrequency != frequency {
		t.Fatal("changed frequency at CAMRN")
	}
	s.contactAtPassedFix(ac, "ROSLY")
	toTower := slices.ContainsFunc(s.FutureFrequencyChanges, func(fc FutureFrequencyChange) bool {
		return fc.ADSBCallsign == callsign && fc.TCP == towerFrequency
	})
	if !ac.Instructions.SentToAirportFrequency || !toTower || ac.Instructions.ConditionalContact != nil {
		t.Errorf("at ROSLY: contacted tower %v, switching to tower %v, pending %+v",
			ac.Instructions.SentToAirportFrequency, toTower, ac.Instructions.ConditionalContact)
	}
}

// TestContactAtPassedFix checks that a frequency change can't be given for
// a fix the aircraft has already passed, including the final approach fix.
func TestContactAtPassedFix(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ils := *ac.Nav.Approach.Assigned
	ils.Waypoints = []av.WaypointArray{slices.Clone(ils.Waypoints[0])}
	ils.Waypoints[0][0].SetFAF(true)
	ac.Nav.Approach.Assigned, ac.Nav.Approach.Cleared = &ils, true
	ac.Nav.Waypoints = ac.Nav.Waypoints[slices.IndexFunc(ac.Nav.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "ROSLY" })+1:]
	ac.Nav.Approach.PassedApproachFix, ac.Nav.Approach.PassedFAF = true, true

	for _, command := range []string{"AFAF/TO", "AROSLY/TO", "ACAMRN/FC"} {
		intent, err := s.runOneControlCommand(E2ETCW(), callsign, command, 0)
		if _, ok := intent.(speech.UnableIntent); err != nil || !ok {
			t.Errorf("%s: got %T %+v, %v, want unable", command, intent, intent, err)
		}
	}
	if ac.Instructions.ConditionalContact != nil {
		t.Errorf("pending frequency change %+v at a passed fix", ac.Instructions.ConditionalContact)
	}
	if _, err := s.runOneControlCommand(E2ETCW(), callsign, "AWAVEY/TO", 0); err != nil || ac.Instructions.ConditionalContact == nil {
		t.Errorf("WAVEY, still ahead: err %v, pending %+v", err, ac.Instructions.ConditionalContact)
	}
}

// TestAtAltitudeReadback checks the readback of a heading to start on
// leaving an altitude that the descent given with it passes.
func TestAtAltitudeReadback(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	res := s.RunControlCommands(E2ETCW(), callsign, "D40 LV50/R010", 0, 0, "", false)
	text := res.ReadbackSpokenText
	if !strings.Contains(text, "zero one zero") ||
		!(strings.Contains(text, "leaving") || strings.Contains(text, "passing")) {
		t.Errorf("readback %q does not give the heading on leaving 5,000", text)
	}
	if a := s.Aircraft[callsign].Nav.LateralAtAltitude; a == nil || a.Trigger.Altitude != 5000 || !a.Trigger.Leaving || a.Trigger.Climbing {
		t.Errorf("aircraft's instruction for 5,000 is %+v", a)
	}
}

// TestAtAltitudeSpeedAndContact checks speed instructions and frequency
// changes given for an altitude that the descent given with them passes.
func TestAtAltitudeSpeedAndContact(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	res := s.RunControlCommands(E2ETCW(), callsign, "D30 LV50/S210 RC40/FC", 0, 0, "", false)
	if a := ac.Nav.Speed.AtAltitude; a == nil || a.Trigger.Altitude != 5000 || a.Speed.Restriction == nil {
		t.Errorf("speed for 5,000 is %+v; readback %q", a, res.ReadbackSpokenText)
	}
	c := ac.Instructions.ConditionalContact
	if c == nil || c.Altitude == nil || c.Altitude.Altitude != 4000 || c.Altitude.Leaving || c.Command != "FC" {
		t.Fatalf("contact on reaching 4,000 is %+v; readback %q", c, res.ReadbackSpokenText)
	}

	// The contact is made on reaching 4,000.
	ac.Nav.FlightState.Altitude = 4500
	s.contactAtAltitude(ac)
	if ac.Instructions.ConditionalContact == nil {
		t.Fatalf("contact on reaching 4,000 made at 4,500")
	}
	ac.Nav.FlightState.Altitude = 4000
	s.contactAtAltitude(ac)
	changes := slices.ContainsFunc(s.FutureFrequencyChanges, func(fc FutureFrequencyChange) bool {
		return fc.ADSBCallsign == callsign
	})
	if ac.Instructions.ConditionalContact != nil || !changes {
		t.Errorf("contact on reaching 4,000 not made at 4,000")
	}

	// It is dropped once the aircraft is told to stop above 4,000.
	s, callsign = newCommandTestSim(t)
	ac = s.Aircraft[callsign]
	s.RunControlCommands(E2ETCW(), callsign, "D30 RC40/FC", 0, 0, "", false)
	s.RunControlCommands(E2ETCW(), callsign, "A45", 0, 0, "", false)
	s.contactAtAltitude(ac)
	if ac.Instructions.ConditionalContact != nil {
		t.Errorf("contact on reaching 4,000 outlived the altitude 4,500")
	}
}

// TestProcedureReadsBackName checks that the readback of a climb via or a
// descend via names the aircraft's SID or STAR, and says "the departure" or
// "the arrival" for a route that names none.
func TestProcedureReadsBackName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		onSID bool
		want  string
	}{
		{name: "SERFR4", want: "descend via the SERFR4"},
		{name: "", want: "descending via the arrival"},
		{name: "PORTE4", onSID: true, want: "climb via the PORTE4"},
		{name: "", onSID: true, want: "climbing via the departure"},
	} {
		ac := MakeTestAircraft("UAL1299", "28L")
		ac.Nav.FinalAltitude = 35000
		wp := av.Waypoint{Fix: "EPICK"}
		var intent speech.CommandIntent
		if tc.onSID {
			ac.SID = tc.name
			wp.SetOnSID(true)
			ac.Nav.Waypoints = []av.Waypoint{wp}
			intent = ac.ClimbViaSID(nil, Time{}, 0)
		} else {
			ac.STAR = tc.name
			wp.SetOnSTAR(true)
			ac.Nav.Waypoints = []av.Waypoint{wp}
			intent = ac.DescendViaSTAR(nil, nil, Time{}, 0)
		}

		r := rand.Make()
		rd, err := speech.RenderIntents([]speech.CommandIntent{intent}, r).Render(r)
		if err != nil {
			t.Fatalf("%q: %v", tc.name, err)
		}
		if !strings.HasPrefix(rd.Written, tc.want) {
			t.Errorf("%q: readback %q does not start with %q", tc.name, rd.Written, tc.want)
		}
	}
}

// A departure told to go direct to the airport it left asks for the fix
// again: the fix was misheard.
func TestDirectFixToDepartureAirportAsksAgain(t *testing.T) {
	ac := &Aircraft{DepartureAirport: "KTPA", DepartureRunway: "1L", ArrivalAirport: "KDFW"}
	intent := ac.DirectFix("ktpa", av.TurnClosest, Time{}, 0)
	if intent != (speech.SayAgainIntent{CommandType: speech.SayAgainFix}) {
		t.Errorf("got %#v, want a request to say the fix again", intent)
	}

	// An aircraft that entered the sim in flight may be sent to the airport
	// it came from.
	ac.DepartureRunway = ""
	if ac.isDepartureAirport("KTPA") {
		t.Error("an aircraft that entered in flight was refused its origin airport")
	}
}
