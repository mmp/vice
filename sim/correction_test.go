// sim/correction_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brunoga/deep"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// makeCorrectionSim builds a sim with two ordinary (unprivileged) TCWs, so
// that command authority follows the aircraft's frequency.
func makeCorrectionSim() *Sim {
	s := NewTestSim(&log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	s.STARSComputer = makeSTARSComputer("TEST")
	clear(s.PrivilegedTCWs)
	s.State.CurrentConsolidation["OTHER"] = &TCPConsolidation{PrimaryTCP: "126.0"}
	for _, cs := range []av.ADSBCallsign{"UAL123", "DAL456", "N123AB"} {
		ac := MakeTestAircraft(cs, "22L")
		ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
		s.Aircraft[cs] = ac
	}
	s.Aircraft["DAL456"].ControllerFrequency = "126.0"
	return s
}

func runCorrectionCommand(t *testing.T, s *Sim, tcw TCW, callsign av.ADSBCallsign, commands string) {
	t.Helper()
	if res := s.RunAircraftControlCommands(tcw, callsign, commands, 0, 0, ""); res.Error != nil {
		t.Fatalf("%s: %s %s: %v", tcw, callsign, commands, res.Error)
	}
}

func assertHeading(t *testing.T, s *Sim, callsign av.ADSBCallsign, want int) {
	t.Helper()
	if h, ok := s.Aircraft[callsign].Nav.AssignedHeading(); !ok || int(h) != want {
		t.Errorf("%s: assigned heading = %v (ok=%v), want %d", callsign, h, ok, want)
	}
}

func TestCorrectionHistoryPerTCW(t *testing.T) {
	s := makeCorrectionSim()
	runCorrectionCommand(t, s, E2ETCW(), "UAL123", "L010 D20 ATIS/V")
	runCorrectionCommand(t, s, "OTHER", "DAL456", "R090")

	// A correction that re-addresses a different aircraft undoes everything the
	// previous transmission did, on this TCW only.
	runCorrectionCommand(t, s, E2ETCW(), "N123AB/T", "CORRECTION L030")
	if _, ok := s.Aircraft["UAL123"].Nav.AssignedHeading(); ok {
		t.Error("wrong recipient retained its heading")
	}
	if ac := s.Aircraft["UAL123"]; ac.Nav.Altitude.Assigned != nil || ac.Instructions.ReportedATIS != "" {
		t.Error("wrong recipient retained altitude or ATIS")
	}
	assertHeading(t, s, "DAL456", 90)
	assertHeading(t, s, "N123AB", 30)
	if ac := s.Aircraft["N123AB"]; ac.LastAddressingForm != AddressingFormTypeTrailing3 {
		t.Error("correction lost type/trailing-three addressing")
	}

	// One that names the same aircraft amends what it was told; nothing is undone.
	runCorrectionCommand(t, s, E2ETCW(), "N123AB/T", "CORRECTION L050")
	assertHeading(t, s, "N123AB", 50)

	runCorrectionCommand(t, s, E2ETCW(), "N123AB", "ROLLBACK")
	assertHeading(t, s, "N123AB", 30)
	runCorrectionCommand(t, s, E2ETCW(), "N123AB", "ROLLBACK")
	assertHeading(t, s, "N123AB", 30)

	// The undone transmissions stay in each aircraft's record, marked.
	for cs, want := range map[av.ADSBCallsign][]ControlTransmission{
		"UAL123": {{Commands: "L010 D20 ATIS/V", RolledBack: true}},
		"DAL456": {{Commands: "R090"}},
		"N123AB": {{Commands: "L030"}, {Commands: "L050", RolledBack: true}},
	} {
		if got := s.Aircraft[cs].ControlTransmissions; !slices.Equal(got, want) {
			t.Errorf("%s: got transmissions %+v, want %+v", cs, got, want)
		}
	}
}

// TestCorrectionAfterAcknowledgement checks that a transmission carrying no commands
// still becomes what a following correction revises.
func TestCorrectionAfterAcknowledgement(t *testing.T) {
	s := makeCorrectionSim()
	runCorrectionCommand(t, s, E2ETCW(), "UAL123", "L010")
	runCorrectionCommand(t, s, E2ETCW(), "N123AB", "")
	runCorrectionCommand(t, s, E2ETCW(), "N123AB", "CORRECTION L020")
	assertHeading(t, s, "UAL123", 10)
	assertHeading(t, s, "N123AB", 20)
}

// TestLastAddressedCallsign covers what makeDerivedState publishes for clients to
// attribute a correction that names no aircraft.
func TestLastAddressedCallsign(t *testing.T) {
	s := makeCorrectionSim()
	if cs := s.lastAddressedCallsign(E2ETCW()); cs != "" {
		t.Errorf("nothing transmitted yet: %q", cs)
	}
	runCorrectionCommand(t, s, E2ETCW(), "UAL123", "L010")
	if cs := s.lastAddressedCallsign(E2ETCW()); cs != "UAL123" {
		t.Errorf("after transmitting: %q", cs)
	}
	if cs := s.lastAddressedCallsign("OTHER"); cs != "" {
		t.Errorf("another TCW: %q", cs)
	}
	// An aircraft the controller can no longer command is no longer theirs to correct.
	s.Aircraft["UAL123"].ControllerFrequency = "126.0"
	if cs := s.lastAddressedCallsign(E2ETCW()); cs != "" {
		t.Errorf("after leaving the frequency: %q", cs)
	}

	// The form the controller has been using rides along, so that a correction goes
	// back to them the same way.
	runCorrectionCommand(t, s, E2ETCW(), "N123AB/T", "L020")
	if cs := s.lastAddressedCallsign(E2ETCW()); cs != "N123AB/T" {
		t.Errorf("type/trailing-three addressing: %q", cs)
	}
}

func TestCorrectionFrequencyTransfer(t *testing.T) {
	for _, transfer := range []string{"controller", "tower", "radar services terminated"} {
		t.Run(transfer, func(t *testing.T) {
			s := makeCorrectionSim()
			ac := s.Aircraft["UAL123"]
			runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "L010 D20")
			switch transfer {
			case "controller":
				s.contactController("125.0", ac, "126.0", 0)
			case "tower":
				ac.Nav.Approach.Cleared = true
				runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "TO")
			case "radar services terminated":
				if _, err := s.RadarServicesTerminated(E2ETCW(), ac.ADSBCallsign, 0); err != nil {
					t.Fatal(err)
				}
			}
			if transfer != "controller" {
				// The pilot leaves the frequency a few seconds after the
				// readback.
				s.State.SimTime = s.State.SimTime.Add(10 * time.Second)
				s.processFutureFrequencyChanges()
			}

			res := s.RunAircraftControlCommands(E2ETCW(), "UAL123", "CORRECTION L020", 0, 0, "")
			if !errors.Is(res.Error, av.ErrOtherControllerHasTrack) {
				t.Fatalf("correction after leaving frequency: %v", res.Error)
			}
			if res := s.RunAircraftControlCommands(E2ETCW(), "UAL123", "ROLLBACK", 0, 0, ""); res.Error != nil {
				t.Fatal(res.Error)
			}
			assertHeading(t, s, "UAL123", 10)

			if transfer == "controller" {
				s.State.SimTime = s.State.SimTime.Add(time.Minute)
				s.processFutureFrequencyChanges()
				runCorrectionCommand(t, s, "OTHER", ac.ADSBCallsign, "L080")
				runCorrectionCommand(t, s, "OTHER", ac.ADSBCallsign, "ROLLBACK")
				assertHeading(t, s, "UAL123", 10)
			}

			// Coming back does not revive what the controller said before the transfer.
			s.setControllerFrequency(ac, "125.0")
			runCorrectionCommand(t, s, E2ETCW(), "UAL123", "ROLLBACK")
			assertHeading(t, s, "UAL123", 10)
		})
	}
}

// TestRadarServiceTerminatedLeavesShortly checks that a pilot told "radar
// service terminated" stays on the frequency for a few seconds after the
// readback, and that a correction in that time keeps them on it.
func TestRadarServiceTerminatedLeavesShortly(t *testing.T) {
	s := makeCorrectionSim()
	ac := s.Aircraft["UAL123"]
	frequency := ac.ControllerFrequency
	runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "RST")
	if ac.ControllerFrequency != frequency {
		t.Fatalf("left the frequency for %q at once", ac.ControllerFrequency)
	}
	runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "ROLLBACK")
	s.State.SimTime = s.State.SimTime.Add(10 * time.Second)
	s.processFutureFrequencyChanges()
	if ac.ControllerFrequency != frequency {
		t.Errorf("left the frequency for %q after the correction", ac.ControllerFrequency)
	}

	runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "RST")
	s.State.SimTime = s.State.SimTime.Add(10 * time.Second)
	s.processFutureFrequencyChanges()
	if ac.ControllerFrequency != "" {
		t.Errorf("still on %q 10 seconds after radar service terminated", ac.ControllerFrequency)
	}
}

// TestRollbackAfterRadarServiceTerminated checks that undoing a
// transmission after "radar service terminated" leaves the pilot's
// departure from the frequency in place.
func TestRollbackAfterRadarServiceTerminated(t *testing.T) {
	s := makeCorrectionSim()
	ac := s.Aircraft["UAL123"]
	runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "RST")
	runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "L020")
	runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "ROLLBACK")
	s.State.SimTime = s.State.SimTime.Add(10 * time.Second)
	s.processFutureFrequencyChanges()
	if ac.ControllerFrequency != "" {
		t.Errorf("still on %q 10 seconds after radar service terminated", ac.ControllerFrequency)
	}
}

func TestCorrectionPrivilegedTCW(t *testing.T) {
	s := makeCorrectionSim()
	s.PrivilegedTCWs[E2ETCW()] = true
	// DAL456 is tuned to another position, but an instructor may command it
	// and so must be able to correct what they said.
	runCorrectionCommand(t, s, E2ETCW(), "DAL456", "L010")
	runCorrectionCommand(t, s, E2ETCW(), "DAL456", "CORRECTION L030")
	assertHeading(t, s, "DAL456", 30)
	runCorrectionCommand(t, s, E2ETCW(), "DAL456", "ROLLBACK")
	assertHeading(t, s, "DAL456", 10)
}

func TestCorrectionMissingContext(t *testing.T) {
	s := makeCorrectionSim()
	// Nothing to undo: the instruction still has to reach the aircraft.
	runCorrectionCommand(t, s, E2ETCW(), "UAL123", "CORRECTION L020")
	assertHeading(t, s, "UAL123", 20)

	s.ClearSTTCommands(E2ETCW())
	runCorrectionCommand(t, s, E2ETCW(), "UAL123", "ROLLBACK")
	assertHeading(t, s, "UAL123", 20)
}

// rollbackState is the state of an aircraft that undoing a transmission
// restores: the aircraft less what the pilot said and saw, and its entries
// in the sim's queues.
type rollbackState struct {
	Aircraft Aircraft
	Queued   aircraftQueues
	// Held and Released are the callsigns in the runway's queues of
	// departures waiting for a release and released.
	Held     []av.ADSBCallsign
	Released []av.ADSBCallsign
}

func captureRollbackState(s *Sim, callsign av.ADSBCallsign) rollbackState {
	ac := deep.MustCopy(*s.Aircraft[callsign])
	ac.ControlTransmissions = nil
	ac.LastRadioTransmission, ac.LastInstructionTime, ac.LastInstructionFrequency = Time{}, Time{}, ""
	ac.LastAddressingForm = AddressingFormFull
	ac.Sightings = Sightings{}
	ac.IdentStartTime, ac.IdentEndTime = Time{}, Time{}
	st := rollbackState{Aircraft: ac, Queued: s.queuedFor(callsign)}
	if rwy := s.DepartureState[ac.DepartureAirport][ac.DepartureRunway]; rwy != nil {
		callsign := func(dep DepartureAircraft) av.ADSBCallsign { return dep.ADSBCallsign }
		st.Held, st.Released = util.MapSlice(rwy.Held, callsign), util.MapSlice(rwy.ReleasedIFR, callsign)
	}
	return st
}

// Rolling back a transmission right after it was given leaves the aircraft
// and its entries in the sim's queues as they were, for every command that
// it can take.
func TestRollbackRestoresState(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))

	arrival := func() (*Sim, av.ADSBCallsign) {
		vs := NewVisualScenario(t, math.Point2LL{0, 0}, "22L", math.Point2LL{0.1, 0.2}, 220)
		vs.AC.FlightRules = av.FlightRulesIFR
		vs.Sim.STARSComputer = makeSTARSComputer("TEST")
		vs.Sim.STARSComputer.FlightPlans = []*FlightPlan{{ACID: "AAL123", TrackingController: "125.0"}}
		return vs.Sim, vs.AC.ADSBCallsign
	}
	clearedArrival := func() (*Sim, av.ADSBCallsign) {
		s, cs := arrival()
		s.Aircraft[cs].Nav.Approach.Cleared = true
		return s, cs
	}
	uncontrolledArrival := func() (*Sim, av.ADSBCallsign) {
		s := NewTestSim(testLogger())
		s.STARSComputer = makeSTARSComputer("TEST")
		ac := MakeTestAircraft("N123AB", "18")
		ac.ArrivalAirport, ac.FlightRules = "KMMK", av.FlightRulesIFR
		ac.Nav.Approach.Cleared = true
		s.Aircraft[ac.ADSBCallsign] = ac
		return s, ac.ADSBCallsign
	}
	heldDeparture := func() (*Sim, av.ADSBCallsign) {
		s, rwy, _ := departureQueueSim(now)
		s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
		rwy.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now)}
		s.processHeldDepartures(rwy, now)
		return s, "N123AB"
	}
	releasedDeparture := func() (*Sim, av.ADSBCallsign) {
		s, cs := heldDeparture()
		if r := s.RunControlCommands(E2ETCW(), cs, "REL", 0, 0, "", false); r.Error != nil {
			t.Fatal(r.Error)
		}
		rwy := s.DepartureState["KMMK"]["18"]
		s.processHeldDepartures(rwy, now.Add(time.Minute))
		return s, cs
	}
	vfrRequest := func() (*Sim, av.ADSBCallsign) {
		s, cs := arrival()
		ac := s.Aircraft[cs]
		ac.FlightRules = av.FlightRulesVFR
		ac.Instructions.WaitingForGoAhead = true
		return s, cs
	}

	// settle has a minute pass, in which pilots make the frequency and
	// transponder changes they were told to and the sim moves released
	// departures to the released queue.
	settle := func(s *Sim) {
		s.State.SimTime = s.State.SimTime.Add(time.Minute)
		s.processFutureFrequencyChanges()
		s.processFutureSquawkChanges()
		if rwy := s.DepartureState["KMMK"]["18"]; rwy != nil {
			s.processHeldDepartures(rwy, s.State.SimTime)
		}
	}

	for _, tc := range []struct {
		name     string
		setup    func() (*Sim, av.ADSBCallsign)
		commands []string
		gap      func(*Sim) // what the sim does before the rollback
	}{
		{"arrival", arrival, []string{"L020", "D40", "S210", "L200 CI22L", "EI22L", "ATIS/V", "SQ4321", "SQS",
			"SQA", "RST", "D40 L200 CI22L REPEST"}, nil},
		{"transponder changed before the rollback", arrival, []string{"SQ4321", "SQS", "SQA"}, settle},
		{"cleared arrival", clearedArrival, []string{"GOA", "REPEST", "D30", "L040", "TO", "TO/118100"}, nil},
		{"uncontrolled arrival", uncontrolledArrival, []string{"REPCIFR", "FC", "GOA", "FC REPCIFR"}, nil},
		{"held departure", heldDeparture, []string{"REL", "REL10", "REL@5/10", "STBY", "STBY5"}, nil},
		{"departure released before the rollback", heldDeparture, []string{"REL", "REL10"}, settle},
		{"released departure", releasedDeparture, []string{"REL@5/10"}, nil},
		{"VFR request", vfrRequest, []string{"GA"}, nil},
	} {
		for _, cmd := range tc.commands {
			s, cs := tc.setup()
			before := captureRollbackState(s, cs)
			if r := s.RunAircraftControlCommands(E2ETCW(), cs, cmd, 0, 0, ""); r.Error != nil {
				t.Errorf("%s: %s: %v", tc.name, cmd, r.Error)
				continue
			}
			changed := !reflect.DeepEqual(before, captureRollbackState(s, cs))
			if tc.gap != nil {
				tc.gap(s)
			}
			s.RunAircraftControlCommands(E2ETCW(), cs, "ROLLBACK", 0, 0, "")
			// A departure that gets its earlier release back waits in the
			// held queue until the sim releases it again, and a pilot sets
			// the transponder back after the usual delay.
			settle(s)
			after := captureRollbackState(s, cs)
			if !changed {
				t.Errorf("%s: %s changed nothing that a rollback restores", tc.name, cmd)
			}
			if diff := describeRollbackDiff(before, after); diff != "" {
				t.Errorf("%s: %s: rollback left %s", tc.name, cmd, diff)
			}
		}
	}
}

// describeRollbackDiff names the parts of a that differ from b.
func describeRollbackDiff(a, b rollbackState) string {
	var diffs []string
	va, vb := reflect.ValueOf(a.Aircraft), reflect.ValueOf(b.Aircraft)
	for i := range va.NumField() {
		if f := va.Type().Field(i); f.IsExported() && !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
			diffs = append(diffs, fmt.Sprintf("%s %+v, was %+v", f.Name, vb.Field(i).Interface(), va.Field(i).Interface()))
		}
	}
	if !reflect.DeepEqual(a.Queued, b.Queued) {
		diffs = append(diffs, fmt.Sprintf("queued %+v, was %+v", b.Queued, a.Queued))
	}
	if !reflect.DeepEqual(a.Held, b.Held) || !reflect.DeepEqual(a.Released, b.Released) {
		diffs = append(diffs, fmt.Sprintf("held %v released %v, was %v %v", b.Held, b.Released, a.Held, a.Released))
	}
	return strings.Join(diffs, "; ")
}

// Retracting a transponder change leaves the pilot with the change they were
// told to make before it, whether or not they made either change already.
func TestRollbackKeepsEarlierSquawkChange(t *testing.T) {
	for _, bothMade := range []bool{false, true} {
		s := makeCorrectionSim()
		ac := s.Aircraft["UAL123"]
		runCorrectionCommand(t, s, E2ETCW(), "UAL123", "SQ1111")
		runCorrectionCommand(t, s, E2ETCW(), "UAL123", "SQ2222")
		s.FutureSquawkChanges[0].Time = s.State.SimTime
		if bothMade {
			s.FutureSquawkChanges[1].Time = s.State.SimTime
		}
		s.State.SimTime = s.State.SimTime.Add(time.Second)
		s.processFutureSquawkChanges()

		runCorrectionCommand(t, s, E2ETCW(), "UAL123", "ROLLBACK")
		s.State.SimTime = s.State.SimTime.Add(time.Minute)
		s.processFutureSquawkChanges()
		if ac.Squawk != 0o1111 {
			t.Errorf("both changes made %v: squawk %s after the rollback; want 1111", bothMade, ac.Squawk)
		}
	}
}

// Retracting the approval of a pilot's switch to the advisory frequency
// keeps them on the frequency after they report the cancellation of IFR,
// which stands.
func TestRollbackKeepsPilotAfterIFRCancellation(t *testing.T) {
	db.InitDB()
	s := NewTestSim(testLogger())
	s.STARSComputer = makeSTARSComputer("TEST")
	ac := MakeTestAircraft("N123AB", "18")
	ac.ArrivalAirport, ac.FlightRules = "KMMK", av.FlightRulesIFR
	ac.Nav.Approach.Cleared = true
	s.Aircraft[ac.ADSBCallsign] = ac
	pc := PendingContact{ADSBCallsign: "N123AB", TCP: "125.0", ReadyTime: s.State.SimTime,
		Type: PendingTransmissionCancelIFR}
	s.addPendingContact(pc)
	pc = s.PendingContacts["125.0"][0]

	runCorrectionCommand(t, s, E2ETCW(), "N123AB", "FC")
	pt, err := s.renderContact(pc)
	if err != nil {
		t.Fatal(err)
	}
	s.deliverContact(pc, *pt)
	if s.pendingFrequencyExit("N123AB") == nil {
		t.Fatal("the pilot doesn't leave the frequency after canceling")
	}

	runCorrectionCommand(t, s, E2ETCW(), "N123AB", "ROLLBACK")
	if s.pendingFrequencyExit("N123AB") != nil || ac.Instructions.SentToAirportFrequency {
		t.Error("the pilot still leaves the frequency after the rollback")
	}
	if ac.FlightRules != av.FlightRulesVFR {
		t.Error("the rollback undid the cancellation of IFR")
	}
}

// A tower switch supersedes a frequency change the pilot was told to make at
// a fix, and retracting the switch restores the one at the fix.
func TestContactTowerSupersedesContactAtFix(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach.Cleared = true
	runCorrectionCommand(t, s, E2ETCW(), callsign, "ACAMRN/FC")
	if ac.Instructions.ConditionalContact == nil {
		t.Fatal("no frequency change pending at CAMRN")
	}
	runCorrectionCommand(t, s, E2ETCW(), callsign, "TO")
	if ac.Instructions.ConditionalContact != nil {
		t.Errorf("frequency change at CAMRN %+v still pending after TO", ac.Instructions.ConditionalContact)
	}
	runCorrectionCommand(t, s, E2ETCW(), callsign, "ROLLBACK")
	if ac.Instructions.ConditionalContact == nil || slices.ContainsFunc(s.FutureFrequencyChanges, func(fc FutureFrequencyChange) bool { return fc.ADSBCallsign == callsign }) {
		t.Errorf("after the rollback: pending at CAMRN %+v, switching %v; want only the change at CAMRN",
			ac.Instructions.ConditionalContact, s.FutureFrequencyChanges)
	}
}
