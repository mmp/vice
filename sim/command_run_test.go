// sim/command_run_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// sim/control_test.go
// Copyright (c) 2025 Matthew Murphy. All rights reserved.

package sim

import (
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
)

// TestRunControlCommandsStaysOnFrequency checks that a pilot who asks for part of a
// transmission again or refuses part of it stays on the controller's frequency.
func TestRunControlCommandsStaysOnFrequency(t *testing.T) {
	tests := []struct {
		name         string
		commands     string
		wantTower    bool
		wantAltitude bool
		wantReadback string
	}{
		{name: "accepted", commands: "D20 TO", wantTower: true, wantAltitude: true},
		{name: "say again", commands: "SAYAGAIN/FIX TO"},
		{name: "commands after say again", commands: "SAYAGAIN/HEADING D20"},
		{name: "commands before say again", commands: "D20 SAYAGAIN/HEADING", wantAltitude: true},
		{name: "refused direct", commands: "DBOGUS D20 TO", wantAltitude: true, wantReadback: "isn't a valid fix"},
		{name: "refused speed until", commands: "S170/UBOGUS TO/118300", wantReadback: "isn't a valid fix"},
		{name: "refused before frequency change approved", commands: "DBOGUS FC"},
		{name: "refused before radar service terminated", commands: "DBOGUS RST"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTestSim(log.New(true, "error", t.TempDir()))
			ac := MakeTestAircraft("AAL123", "22L")
			ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
			ac.Nav.Approach.Cleared = true
			s.Aircraft[ac.ADSBCallsign] = ac
			freq := ac.ControllerFrequency

			res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, tc.commands, 0, 0, "")
			if res.Error != nil {
				t.Fatalf("%s: %v", tc.commands, res.Error)
			}
			if !strings.Contains(res.ReadbackSpokenText, tc.wantReadback) {
				t.Errorf("%s: readback %q does not contain %q", tc.commands, res.ReadbackSpokenText, tc.wantReadback)
			}
			if ac.Instructions.SentToAirportFrequency != tc.wantTower {
				t.Errorf("%s: contacted tower = %v, want %v", tc.commands, ac.Instructions.SentToAirportFrequency, tc.wantTower)
			}
			if !tc.wantTower && ac.ControllerFrequency != freq {
				t.Errorf("%s: frequency = %q, want %q", tc.commands, ac.ControllerFrequency, freq)
			}
			if got := ac.Nav.Altitude.Assigned != nil; got != tc.wantAltitude {
				t.Errorf("%s: altitude assigned = %v, want %v", tc.commands, got, tc.wantAltitude)
			}
		})
	}

	s := NewTestSim(log.New(true, "error", t.TempDir()))
	s.State.Controllers = map[ControlPosition]*av.Controller{"2B": {}}
	if !s.changesFrequency("CT2B") {
		t.Error("CT2B: contacting a controller should change frequency")
	}
	if s.changesFrequency("CTTL") {
		t.Error("CTTL: clearing an approach should not change frequency")
	}
}

// TestAdvisoriesNeedPilotOnFrequency checks that a pilot who has been sent
// to another controller does not answer a wake turbulence or traffic
// advisory from the one they left.
func TestAdvisoriesNeedPilotOnFrequency(t *testing.T) {
	for _, cmd := range []string{"CWT", "TRAFFIC/12/5/40", "TRAFFIC/INSIGHT", "VISSEP", "APPROVED"} {
		t.Run(cmd, func(t *testing.T) {
			s := NewTestSim(log.New(true, "error", t.TempDir()))
			delete(s.PrivilegedTCWs, E2ETCW())
			ac := MakeTestAircraft("AAL123", "22L")
			ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
			s.Aircraft[ac.ADSBCallsign] = ac

			// A frequency change takes the pilot off the frequency at once.
			ac.ControllerFrequency = ""

			res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, cmd, 0, 0, "")
			if res.Error != av.ErrOtherControllerHasTrack {
				t.Errorf("%s: error = %v, want %v", cmd, res.Error, av.ErrOtherControllerHasTrack)
			}
			if res.ReadbackSpokenText != "" {
				t.Errorf("%s: off-frequency pilot read back %q", cmd, res.ReadbackSpokenText)
			}
		})
	}
}

// TestExecutionOrder checks that an altitude given after an approach
// clearance in the same transmission runs before the clearance.
func TestExecutionOrder(t *testing.T) {
	s := NewTestSim(log.New(true, "error", t.TempDir()))
	s.State.Controllers = map[ControlPosition]*av.Controller{"2B": {}}

	tests := []struct {
		commands  string
		want      []int
		clearance bool
	}{
		{"CI22L A30", []int{1, 0}, true},
		{"A30 CI22L", []int{0, 1}, true},
		{"L090 CI22L D30 S180", []int{0, 2, 1, 3}, true},
		{"CVA26 D50 C40", []int{1, 2, 0}, true},
		{"CSI A30", []int{1, 0}, true},
		{"CTTL A30", []int{1, 0}, true},
		{"CT2B A30", []int{0, 1}, false},
		{"CAC C40", []int{0, 1}, false},
		{"AMATTY/CI22L A30", []int{0, 1}, false},
		{"CMATTY/A30 A40", []int{0, 1}, false},
	}
	for _, tc := range tests {
		got, clearance := s.executionOrder(strings.Fields(tc.commands))
		if !slices.Equal(got, tc.want) || clearance != tc.clearance {
			t.Errorf("%s: order %v, clearance %v, want %v, %v", tc.commands, got, clearance, tc.want, tc.clearance)
		}
	}
}

// TestRunControlCommandsAltitudeWithClearanceAgain checks that an altitude
// given to an aircraft established on its approach cancels the clearance,
// unless the same transmission clears it for the approach again.
func TestRunControlCommandsAltitudeWithClearanceAgain(t *testing.T) {
	for _, tc := range []struct {
		commands string
		cancels  bool
	}{
		{"D20", true},
		{"D20 CI22L", false},
		{"CI22L D20", false},
	} {
		s := NewTestSim(log.New(true, "error", t.TempDir()))
		ac := MakeTestAircraft("AAL123", "22L")
		ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
		ac.Nav.Approach.Assigned.FullName = "ILS Runway 22L"
		ac.Nav.Approach.Cleared = true
		ac.Nav.Approach.PassedApproachFix = true
		s.Aircraft[ac.ADSBCallsign] = ac

		res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, tc.commands, 0, 0, "")
		if res.Error != nil {
			t.Fatalf("%s: %v", tc.commands, res.Error)
		}
		if got := strings.Contains(res.ReadbackSpokenText, "cancels our approach clearance"); got != tc.cancels {
			t.Errorf("%s: readback %q, want the cancellation %v", tc.commands, res.ReadbackSpokenText, tc.cancels)
		}
		if ac.Nav.Approach.Cleared == tc.cancels {
			t.Errorf("%s: cleared %v, want %v", tc.commands, ac.Nav.Approach.Cleared, !tc.cancels)
		}
	}
}

// TestRunControlCommandsReadsBackInSpokenOrder checks that an altitude run
// before the approach clearance it followed is still read back after it.
func TestRunControlCommandsReadsBackInSpokenOrder(t *testing.T) {
	s := NewTestSim(log.New(true, "error", t.TempDir()))
	ac := MakeTestAircraft("AAL123", "22L")
	ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
	ac.Nav.Approach.Assigned.FullName = "ILS Runway 22L"
	hdg := math.MagneticHeading(220)
	ac.Nav.Heading.Assigned = &hdg
	s.Aircraft[ac.ADSBCallsign] = ac

	res := s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, "CI22L A40", 0, 0, "")
	if res.Error != nil {
		t.Fatal(res.Error)
	}
	rb := strings.ToLower(res.ReadbackSpokenText)
	cleared, altitude := strings.Index(rb, "cleared"), strings.Index(rb, "thousand")
	if cleared < 0 || altitude < cleared {
		t.Errorf("readback %q: want the clearance, then the altitude", res.ReadbackSpokenText)
	}
	if want := (ControlTransmission{Commands: "CI22L A40"}); ac.ControlTransmissions[0] != want {
		t.Errorf("recorded %+v, want %+v", ac.ControlTransmissions[0], want)
	}
}

// TestRunControlCommandsRecordsTransmissions checks that each transmission's
// commands are recorded up to any that fails, along with the transcript of
// spoken ones.
func TestRunControlCommandsRecordsTransmissions(t *testing.T) {
	s := NewTestSim(log.New(true, "error", t.TempDir()))
	ac := MakeTestAircraft("AAL123", "22L")
	ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
	s.Aircraft[ac.ADSBCallsign] = ac

	run := func(commands, transcript string) error {
		return s.RunAircraftControlCommands(E2ETCW(), ac.ADSBCallsign, commands, 0, 0, transcript).Error
	}
	if err := run("L090 D20", ""); err != nil {
		t.Fatal(err)
	}
	if err := run("S210", "american 123 reduce speed to 210"); err != nil {
		t.Fatal(err)
	}
	if err := run("R120 J C50", ""); err == nil {
		t.Error("R120 J C50: expected an error")
	}
	if err := run("J", ""); err == nil {
		t.Error("J: expected an error")
	}

	want := []ControlTransmission{
		{Commands: "L090 D20"},
		{Commands: "S210", Transcript: "american 123 reduce speed to 210"},
		{Commands: "R120"},
	}
	if !slices.Equal(ac.ControlTransmissions, want) {
		t.Errorf("got transmissions %+v, want %+v", ac.ControlTransmissions, want)
	}
}

// TestImmediateInstructions checks that a pilot told to act immediately, as
// in a traffic alert, or to expedite the turn, starts the turn sooner than
// one given the same instruction plainly.
func TestImmediateInstructions(t *testing.T) {
	delay := func(commands string) time.Duration {
		s, callsign := newCommandTestSim(t)
		ac := s.Aircraft[callsign]
		ac.Nav.Delays = nav.RealisticPilotDelays
		if r := s.RunControlCommands(E2ETCW(), callsign, commands, 0, 0, "", false); r.Error != nil {
			t.Fatalf("%s: %v", commands, r.Error)
		}
		if ac.Nav.DeferredNavHeading == nil {
			t.Fatalf("%s: no pending heading", commands)
		}
		return ac.Nav.DeferredNavHeading.Time.Sub(s.State.SimTime.NavTime())
	}
	r := nav.RealisticPilotDelays.HeadingFromLNAV
	if plain := delay("L180"); plain < r.Min || plain > r.Max {
		t.Errorf("turn started after %s, want %s to %s", plain, r.Min, r.Max)
	}
	if immediate := delay("IMMEDIATE L180"); immediate < r.Min-immediateDelayReduction || immediate > r.Max-immediateDelayReduction {
		t.Errorf("immediate turn started after %s, want %s to %s", immediate,
			r.Min-immediateDelayReduction, r.Max-immediateDelayReduction)
	}
	if expedited := delay("L180/X"); expedited < r.Min-immediateDelayReduction || expedited > r.Max-immediateDelayReduction {
		t.Errorf("expedited turn started after %s, want %s to %s", expedited,
			r.Min-immediateDelayReduction, r.Max-immediateDelayReduction)
	}
}

// TestScriptedCommandsLeaveRollbackHistoryAlone checks that waypoint commands
// do not displace what the controller at the TCW last transmitted: a rollback
// must still undo the controller's own instruction, not the scenario's.
func TestScriptedCommandsLeaveRollbackHistoryAlone(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	s := NewTestSim(lg)
	for _, cs := range []av.ADSBCallsign{"AAL111", "AAL222"} {
		s.Aircraft[cs] = MakeTestAircraft(cs, "22L")
	}

	if res := s.RunAircraftControlCommands(E2ETCW(), "AAL111", "L010", 0, 0, ""); res.Error != nil {
		t.Fatal(res.Error)
	}
	if res := s.RunScriptedControlCommands(E2ETCW(), "AAL222", "L040"); res.Error != nil {
		t.Fatal(res.Error)
	}
	s.RunAircraftControlCommands(E2ETCW(), "AAL111", "ROLLBACK", 0, 0, "")

	if _, ok := s.Aircraft["AAL111"].Nav.AssignedHeading(); ok {
		t.Error("rollback did not undo the controller's own transmission")
	}
	if hdg, ok := s.Aircraft["AAL222"].Nav.AssignedHeading(); !ok || hdg != 40 {
		t.Errorf("rollback undid the scripted command: heading = %v (ok=%v), want 40", hdg, ok)
	}
}

// Undoing "standby" or "report cancellation of IFR" undoes what they did
// to the pilot's calls.
func TestUncontrolledCommandsCorrected(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, rwy, _ := departureQueueSim(now)
	s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
	rwy.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now)}
	s.processHeldDepartures(rwy, now)

	if r := s.RunControlCommands(E2ETCW(), "N123AB", "STBY", 0, 0, "", true); r.Error != nil {
		t.Fatal(r.Error)
	}
	if err := s.rollbackLastCommand(E2ETCW()); err != nil {
		t.Fatal(err)
	}
	s.processHeldDepartures(rwy, now)
	if got := pendingTypes(s, "N123AB"); len(got) != 1 || got[0] != PendingTransmissionReleaseRequest {
		t.Errorf("pending %v after undoing standby; want the release request", got)
	}

	ac := MakeTestAircraft("AAL123", "18")
	ac.ArrivalAirport = "KMMK"
	ac.Nav.Approach.Cleared = true
	s.Aircraft[ac.ADSBCallsign] = ac
	// Some pilots cancel at once; repeat until one does.
	for range 100 {
		if r := s.RunControlCommands(E2ETCW(), "AAL123", "REPCIFR", 0, 0, "", true); r.Error != nil {
			t.Fatal(r.Error)
		}
		canceled := len(pendingTypes(s, "AAL123")) > 0
		if err := s.rollbackLastCommand(E2ETCW()); err != nil {
			t.Fatal(err)
		}
		if got := pendingTypes(s, "AAL123"); len(got) != 0 {
			t.Fatalf("pending %v after undoing the instruction to report cancellation; want none", got)
		}
		if canceled {
			return
		}
	}
	t.Error("no pilot canceled IFR at once")
}
