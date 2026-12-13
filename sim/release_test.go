// sim/release_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// holdDeparture registers an IFR departure from XTST that holds for a
// release, asking for it at request, and returns its queue entry.
func holdDeparture(s *Sim, callsign av.ADSBCallsign, request Time) DepartureAircraft {
	dep := stageDeparture(s, callsign, "FOO", Time{})
	dep.RequestReleaseTime = request
	ac := s.Aircraft[callsign]
	ac.DepartureAirport = "XTST"
	ac.Instructions.Release.Hold = true
	s.STARSComputer.AddHeldDeparture(ac)
	return dep
}

func TestProcessHeldDeparturesCullsDuringPrespawn(t *testing.T) {
	now := NewSimTime(time.Now())
	s, rwy9, _ := departureQueueSim(now)

	// HLD1 is ready to ask for its release; HLD2 won't be for another minute.
	rwy9.Held = []DepartureAircraft{holdDeparture(s, "HLD1", now), holdDeparture(s, "HLD2", now.Add(time.Minute))}

	s.prespawnVirtualOnly = true
	s.processHeldDepartures(rwy9, now)

	if len(rwy9.Held) != 1 || rwy9.Held[0].ADSBCallsign != "HLD2" {
		t.Errorf("processHeldDepartures: held %v; want HLD2 alone",
			util.MapSlice(rwy9.Held, func(dep DepartureAircraft) av.ADSBCallsign { return dep.ADSBCallsign }))
	}
	if _, ok := s.Aircraft["HLD1"]; ok {
		t.Error("processHeldDepartures: didn't delete the departure with nobody to release it")
	}
	if len(s.STARSComputer.HoldForRelease) != 1 {
		t.Errorf("processHeldDepartures: %d in the release list; want 1",
			len(s.STARSComputer.HoldForRelease))
	}

	// Once the user is in charge, a departure waits for a release rather
	// than getting one from the sim.
	s.prespawnVirtualOnly = false
	now = now.Add(time.Minute)
	s.State.SimTime = now
	s.processHeldDepartures(rwy9, now)

	if len(rwy9.Held) != 1 || len(rwy9.ReleasedIFR) != 0 {
		t.Errorf("processHeldDepartures: held %d, holding short %d; want 1 and 0",
			len(rwy9.Held), len(rwy9.ReleasedIFR))
	}
	if !rwy9.Held[0].ReleaseRequested {
		t.Error("processHeldDepartures: didn't ask for a release")
	}
	if s.Aircraft["HLD2"].Instructions.Release.Released {
		t.Error("processHeldDepartures: released a departure the controller didn't")
	}
}

func TestProcessHeldDeparturesAnnouncesReleaseRequests(t *testing.T) {
	now := NewSimTime(time.Now())
	s, rwy9, _ := departureQueueSim(now)
	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()

	messages := func() []Event {
		return util.FilterSlice(sub.Get(), func(e Event) bool { return e.Type == StatusMessageEvent })
	}
	hold := func(callsign av.ADSBCallsign) DepartureAircraft {
		s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans,
			&FlightPlan{ACID: ACID(callsign), InboundHandoffController: "1D"})
		return holdDeparture(s, callsign, now)
	}

	rwy9.Held = []DepartureAircraft{hold("HLD1")}
	s.processHeldDepartures(rwy9, now)
	if m := messages(); len(m) != 1 || m[0].ToController != "1D" || !strings.Contains(m[0].WrittenText, "HLD1") {
		t.Errorf("processHeldDepartures: posted %v; want HLD1's release request to 1D", m)
	}

	s.processHeldDepartures(rwy9, now.Add(time.Second))
	if m := messages(); len(m) != 0 {
		t.Errorf("processHeldDepartures: announced a release request again: %v", m)
	}

	// A coordination list shows the request on the scope.
	s.State.FacilityAdaptation.Lists.Coordination = []CoordinationList{{Airports: []av.ICAOAirportCode{"XTST"}}}
	rwy9.Held = append(rwy9.Held, hold("HLD2"))
	s.processHeldDepartures(rwy9, now.Add(time.Second))
	if !rwy9.Held[1].ReleaseRequested {
		t.Error("processHeldDepartures: didn't ask for HLD2's release")
	}
	if m := messages(); len(m) != 0 {
		t.Errorf("processHeldDepartures: announced a request a coordination list shows: %v", m)
	}
}

// holdUncontrolledDeparture adds a departure from an airport without a tower
// to the release queue, ready to call 125.0 for its release at request.
func holdUncontrolledDeparture(s *Sim, callsign av.ADSBCallsign, request Time) DepartureAircraft {
	dep := holdDeparture(s, callsign, request)
	ac := s.Aircraft[callsign]
	ac.DepartureAirport = "KMMK"
	ac.DepartureRunway = "18"
	ac.TypeOfFlight = av.FlightTypeDeparture
	ac.Instructions.Release.Uncontrolled = true
	ac.WaitingForLaunch = true
	ac.Instructions.Release.NextCall = request
	ac.Nav.Perf.Speed.V2 = 120 // so that it is on the ground
	ac.Nav.FlightState.InitialDepartureClimb = true
	s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans,
		&FlightPlan{ACID: ACID(callsign), InboundHandoffController: "125.0"})
	return dep
}

func pendingTypes(s *Sim, callsign av.ADSBCallsign) []PendingTransmissionType {
	var types []PendingTransmissionType
	for _, pc := range s.PendingContacts["125.0"] {
		if pc.ADSBCallsign == callsign {
			types = append(types, pc.Type)
		}
	}
	return types
}

func TestUncontrolledDepartureRelease(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, rwy9, _ := departureQueueSim(now)
	s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy9}
	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()

	rwy9.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now),
		holdUncontrolledDeparture(s, "N456CD", now)}

	// The first in line calls the departure controller; the one behind it
	// waits its turn, and nothing is posted in place of the call.
	s.processHeldDepartures(rwy9, now)
	if got := pendingTypes(s, "N123AB"); len(got) != 1 || got[0] != PendingTransmissionReleaseRequest {
		t.Fatalf("N123AB pending %v; want a release request", got)
	}
	if got := pendingTypes(s, "N456CD"); len(got) != 0 {
		t.Errorf("N456CD pending %v; want none", got)
	}
	if ac := s.Aircraft["N123AB"]; ac.ControllerFrequency != "125.0" {
		t.Errorf("N123AB on %q; want 125.0", ac.ControllerFrequency)
	}
	if msgs := util.FilterSlice(sub.Get(), func(e Event) bool { return e.Type == StatusMessageEvent }); len(msgs) != 0 {
		t.Errorf("posted %v; the pilot calls instead", msgs)
	}

	// The controller can talk to the pilot, though radar doesn't see the
	// aircraft on the ground.
	if _, ok := makeDerivedState(s).OnFrequency["N123AB"]; !ok {
		t.Error("N123AB isn't published as on the frequency")
	}

	pc := s.PendingContacts["125.0"][0]
	pt, err := s.renderContact(pc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pt.Written, "runway 18") || !strings.Contains(pt.Written, "KMMK") {
		t.Errorf("release request %q; want the runway and the airport", pt.Written)
	}

	// Told to stand by, the pilot waits five minutes to call again.
	if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "STBY", 0); err != nil {
		t.Fatal(err)
	}
	if got := pendingTypes(s, "N123AB"); len(got) != 0 {
		t.Errorf("pending %v after standby; want none", got)
	}
	s.processHeldDepartures(rwy9, now.Add(4*time.Minute))
	s.State.SimTime = now.Add(4 * time.Minute)
	s.processHeldDepartures(rwy9, s.State.SimTime)
	if got := pendingTypes(s, "N123AB"); len(got) != 0 {
		t.Errorf("called again after four minutes: %v", got)
	}

	// "Go ahead" brings the request at once.
	if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "GA", 0); err != nil {
		t.Fatal(err)
	}
	if got := pendingTypes(s, "N123AB"); len(got) != 1 {
		t.Errorf("pending %v after go ahead; want the request again", got)
	}

	intent, err := s.runOneControlCommand(E2ETCW(), "N123AB", "REL10", 0)
	if err != nil {
		t.Fatal(err)
	}
	if rel, ok := intent.(speech.ReleaseIntent); !ok || rel.VoidMinutes != 10 {
		t.Errorf("REL10 readback %#v; want a release void in 10 minutes", intent)
	}
	ac := s.Aircraft["N123AB"]
	if !ac.Instructions.Release.Released || !ac.Instructions.Release.VoidTime.Equal(s.State.SimTime.Add(10*time.Minute)) {
		t.Errorf("released %v, void %v", ac.Instructions.Release.Released, ac.Instructions.Release.VoidTime)
	}
	if got := pendingTypes(s, "N123AB"); len(got) != 0 {
		t.Errorf("pending %v after the release; want none", got)
	}
	// A heading given on the ground is for after takeoff.
	if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "H120", 0); err != nil {
		t.Fatal(err)
	}
	if ac.Nav.Heading.Assigned != nil || ac.Nav.LateralAtAltitude == nil {
		t.Errorf("H120 on the ground: assigned %v, on departure %v; want it for after takeoff",
			ac.Nav.Heading.Assigned, ac.Nav.LateralAtAltitude)
	}

	// The pilot goes once they have read back.
	later := s.State.SimTime.Add(15 * time.Second)
	s.processHeldDepartures(rwy9, later)
	if len(rwy9.ReleasedIFR) != 1 || rwy9.ReleasedIFR[0].ADSBCallsign != "N123AB" {
		t.Fatalf("holding short %v; want N123AB", rwy9.ReleasedIFR)
	}

	// Still on the ground past the void time, the release is void, and the
	// pilot calls for another.
	void := s.State.SimTime.Add(11 * time.Minute)
	s.State.SimTime = void
	s.voidMissedReleases(rwy9, void)
	if len(rwy9.ReleasedIFR) != 0 || rwy9.Held[0].ADSBCallsign != "N123AB" {
		t.Fatalf("holding short %v, held %v; want N123AB back in front", rwy9.ReleasedIFR, rwy9.Held)
	}
	if ac.Instructions.Release.Released || !ac.Instructions.Release.MissedVoidTime {
		t.Errorf("released %v, missed void time %v", ac.Instructions.Release.Released, ac.Instructions.Release.MissedVoidTime)
	}
	s.State.SimTime = void.Add(time.Minute)
	s.processHeldDepartures(rwy9, s.State.SimTime)
	pt, err = s.renderContact(s.PendingContacts["125.0"][0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pt.Written, "void time") {
		t.Errorf("new request %q; want the missed void time", pt.Written)
	}
}

// A departure released for a later time waits until then to start its
// takeoff roll; one whose void time is before its release time can't go.
func TestUncontrolledReleaseTime(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, rwy, _ := departureQueueSim(now)
	s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
	rwy.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now)}
	s.processHeldDepartures(rwy, now)

	intent, err := s.runOneControlCommand(E2ETCW(), "N123AB", "REL@1430Z/1420Z", 0)
	if _, unable := intent.(speech.Refusal); err != nil || !unable {
		t.Errorf("REL@1430Z/1420Z: %#v, %v; want unable", intent, err)
	}

	intent, err = s.runOneControlCommand(E2ETCW(), "N123AB", "REL@5/10", 0)
	if rel, ok := intent.(speech.ReleaseIntent); err != nil || !ok || rel.AtMinutes != 5 || rel.VoidMinutes != 10 {
		t.Fatalf("REL@5/10: %#v, %v", intent, err)
	}
	s.processHeldDepartures(rwy, now.Add(time.Minute))
	if len(rwy.ReleasedIFR) != 0 {
		t.Error("holding short a minute after a release for five minutes from now")
	}
	s.processHeldDepartures(rwy, now.Add(5*time.Minute+time.Second))
	if len(rwy.ReleasedIFR) != 1 {
		t.Error("not holding short at the release time")
	}
}

func TestNextZuluTime(t *testing.T) {
	now := NewSimTime(time.Date(2026, 7, 1, 23, 50, 0, 0, time.UTC))
	for hhmm, want := range map[int]time.Time{
		2355: time.Date(2026, 7, 1, 23, 55, 0, 0, time.UTC),
		5:    time.Date(2026, 7, 2, 0, 5, 0, 0, time.UTC),
		2345: time.Date(2026, 7, 1, 23, 45, 0, 0, time.UTC), // just passed
	} {
		if got := nextZuluTime(now, hhmm).Time(); !got.Equal(want) {
			t.Errorf("nextZuluTime(%04d) = %s, want %s", hhmm, got, want)
		}
	}
}

// A release given to the wrong aircraft is taken back by a correction to
// another one, and the pilot waits for their release again.
func TestUncontrolledReleaseCorrected(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, rwy9, _ := departureQueueSim(now)
	s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy9}
	rwy9.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now)}
	s.processHeldDepartures(rwy9, now)

	if r := s.RunControlCommands(E2ETCW(), "N123AB", "REL", 0, 0, "", true); r.Error != nil {
		t.Fatal(r.Error)
	}
	s.processHeldDepartures(rwy9, now.Add(15*time.Second))
	if len(rwy9.ReleasedIFR) != 1 {
		t.Fatalf("holding short %v; want N123AB", rwy9.ReleasedIFR)
	}
	if err := s.rollbackLastCommand(E2ETCW()); err != nil {
		t.Fatal(err)
	}
	if ac := s.Aircraft["N123AB"]; ac.Instructions.Release.Released || len(rwy9.Held) != 1 || len(rwy9.ReleasedIFR) != 0 {
		t.Errorf("released %v, held %d, holding short %d; want it waiting for its release",
			ac.Instructions.Release.Released, len(rwy9.Held), len(rwy9.ReleasedIFR))
	}
}

// How a departure gets its release is decided as it leaves the gate: at
// once from a virtual departure controller, whether the departure
// assignment or the fix pairs leave it with one; otherwise by the pilot's
// call where no tower is operating then, and as the scenario says where one
// is.
func TestDecideRelease(t *testing.T) {
	db.InitDB()
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	day, night := time.Date(2026, 7, 1, 12, 0, 0, 0, ny), time.Date(2026, 7, 1, 23, 30, 0, 0, ny)
	for _, tc := range []struct {
		airport                          av.ICAOAirportCode
		at                               time.Time
		tracking, releasing              TCP
		scenarioHolds, holds, pilotCalls bool
	}{
		{"KMMK", day, "125.0", "125.0", false, true, true},
		{"KMMK", day, "N56", "N56", false, false, false},   // a virtual departure controller
		{"KMMK", day, "125.0", "N56", false, false, false}, // the fix pairs give it a virtual one
		{"KHVN", day, "125.0", "125.0", false, false, false},
		{"KHVN", day, "125.0", "125.0", true, true, false},   // the tower calls for the release
		{"KHVN", night, "125.0", "125.0", false, true, true}, // the tower closes at 2200
	} {
		s := NewTestSim(testLogger())
		s.State.SimTime = NewSimTime(tc.at)
		s.STARSComputer = makeSTARSComputer("TEST")
		s.ScenarioDefaultConsolidation = PositionConsolidation{"125.0": {}}
		s.ControlPositions = map[TCP]*av.Controller{"125.0": {}, "N56": {}}
		s.STARSComputer.FlightPlans = []*FlightPlan{{ACID: "N123AB", TrackingController: tc.tracking,
			InboundHandoffController: tc.releasing}}
		ac := &Aircraft{ADSBCallsign: "N123AB", DepartureAirport: tc.airport, Instructions: Instructions{Release: Release{Hold: tc.scenarioHolds}}}
		s.decideRelease(ac)
		if ac.Instructions.Release.Hold != tc.holds || ac.Instructions.Release.Uncontrolled != tc.pilotCalls {
			t.Errorf("%+v: holds for release %v, pilot calls %v", tc, ac.Instructions.Release.Hold, ac.Instructions.Release.Uncontrolled)
		}
	}
}

// A released departure that couldn't be airborne by its void time doesn't
// start its takeoff roll, even if the void time came during the readback.
func TestUncontrolledReleaseVoidBeforeTakeoff(t *testing.T) {
	db.InitDB()
	for _, tc := range []struct {
		at    time.Duration // after 15:59:00
		voids bool
	}{{20 * time.Second, false}, {40 * time.Second, true}} {
		now := NewSimTime(time.Date(2026, 7, 1, 15, 59, 0, 0, time.UTC))
		s, rwy, _ := departureQueueSim(now)
		s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
		dep := holdUncontrolledDeparture(s, "N123AB", now)
		dep.AirborneTime = 30 * time.Second
		rwy.Held = []DepartureAircraft{dep}
		s.processHeldDepartures(rwy, now)
		if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "REL1600Z", 0); err != nil {
			t.Fatal(err)
		}

		later := now.Add(tc.at)
		s.State.SimTime = later
		s.processHeldDepartures(rwy, later)
		s.voidMissedReleases(rwy, later)
		if voided := len(rwy.ReleasedIFR) == 0; voided != tc.voids || s.Aircraft["N123AB"].Instructions.Release.MissedVoidTime != tc.voids {
			t.Errorf("at 15:59:%02d: holding short %d, missed void time %v; want voided %v", int(tc.at.Seconds()),
				len(rwy.ReleasedIFR), s.Aircraft["N123AB"].Instructions.Release.MissedVoidTime, tc.voids)
		}
	}
}

// A release corrected before the takeoff roll replaces the first, even once
// the pilot is holding short; one given after the roll starts is refused.
func TestUncontrolledReleaseAmended(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, rwy, _ := departureQueueSim(now)
	s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
	rwy.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now)}
	s.processHeldDepartures(rwy, now)
	ac := s.Aircraft["N123AB"]

	if r := s.RunControlCommands(E2ETCW(), "N123AB", "REL@1/10", 0, 0, "", true); r.Error != nil {
		t.Fatal(r.Error)
	}
	s.State.SimTime = now.Add(2 * time.Minute)
	s.processHeldDepartures(rwy, s.State.SimTime)
	if len(rwy.ReleasedIFR) != 1 {
		t.Fatal("not holding short after the release time")
	}

	if r := s.RunControlCommands(E2ETCW(), "N123AB", correctionCommand+" REL@15/20", 0, 0, "", true); r.Error != nil {
		t.Fatal(r.Error)
	}
	if len(rwy.ReleasedIFR) != 0 || !ac.Instructions.Release.Released ||
		!ac.Instructions.Release.EarliestDeparture.Equal(s.State.SimTime.Add(15*time.Minute)) ||
		!ac.Instructions.Release.VoidTime.Equal(s.State.SimTime.Add(20*time.Minute)) {
		t.Errorf("after the correction: holding short %d, released %v, earliest %s, void %s", len(rwy.ReleasedIFR),
			ac.Instructions.Release.Released, ac.Instructions.Release.EarliestDeparture, ac.Instructions.Release.VoidTime)
	}

	ac.WaitingForLaunch = false
	if intent, err := s.runOneControlCommand(E2ETCW(), "N123AB", "REL", 0); err != nil {
		t.Fatal(err)
	} else if _, unable := intent.(speech.Refusal); !unable {
		t.Errorf("a release during the takeoff roll: %#v; want unable", intent)
	}
}

// A pilot calling for a release names the physical runway, whatever the
// runway configuration is called.
func TestReleaseRequestRunway(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, _, _ := departureQueueSim(now)
	holdUncontrolledDeparture(s, "N123AB", now)
	s.Aircraft["N123AB"].DepartureRunway = "18.LIB"
	pt, err := s.renderContact(PendingContact{ADSBCallsign: "N123AB", TCP: "125.0", Type: PendingTransmissionReleaseRequest})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pt.Spoken, "one eight") {
		t.Errorf("release request %q; want runway one eight", pt.Spoken)
	}
}

// Undoing a release that replaced another restores the first.
func TestUncontrolledReleaseAmendmentUndone(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, rwy, _ := departureQueueSim(now)
	s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
	rwy.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now)}
	s.processHeldDepartures(rwy, now)
	ac := s.Aircraft["N123AB"]

	if r := s.RunControlCommands(E2ETCW(), "N123AB", "REL@5/10", 0, 0, "", true); r.Error != nil {
		t.Fatal(r.Error)
	}
	if r := s.RunControlCommands(E2ETCW(), "N123AB", "REL@15/20", 0, 0, "", true); r.Error != nil {
		t.Fatal(r.Error)
	}
	if err := s.rollbackLastCommand(E2ETCW()); err != nil {
		t.Fatal(err)
	}
	if !ac.Instructions.Release.Released || !ac.Instructions.Release.EarliestDeparture.Equal(now.Add(5*time.Minute)) || !ac.Instructions.Release.VoidTime.Equal(now.Add(10*time.Minute)) {
		t.Errorf("released %v, earliest %s, void %s; want the first release", ac.Instructions.Release.Released, ac.Instructions.Release.EarliestDeparture,
			ac.Instructions.Release.VoidTime)
	}
}

// Undoing a release given at once that replaced a timed one puts the
// departure back in the held queue until its release time.
func TestImmediateReleaseAmendmentUndone(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, rwy, _ := departureQueueSim(now)
	s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
	rwy.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now)}
	s.processHeldDepartures(rwy, now)

	for _, cmd := range []string{"REL@5", "REL"} {
		if r := s.RunControlCommands(E2ETCW(), "N123AB", cmd, 0, 0, "", true); r.Error != nil {
			t.Fatal(r.Error)
		}
		s.processHeldDepartures(rwy, now.Add(time.Minute))
	}
	if len(rwy.ReleasedIFR) != 1 {
		t.Fatalf("%d released; want the departure released at once", len(rwy.ReleasedIFR))
	}
	if err := s.rollbackLastCommand(E2ETCW()); err != nil {
		t.Fatal(err)
	}
	s.processHeldDepartures(rwy, now.Add(time.Minute))
	if len(rwy.Held) != 1 || len(rwy.ReleasedIFR) != 0 {
		t.Errorf("%d held, %d released; want it held until its release time", len(rwy.Held), len(rwy.ReleasedIFR))
	}
}

// Hold for release withdraws a release before the takeoff roll, and the
// pilot calls again after the expected delay. Undoing it restores the
// release. It is only for departures waiting at an airport without a tower.
func TestHoldDepartureForRelease(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	s, rwy, _ := departureQueueSim(now)
	s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
	rwy.Held = []DepartureAircraft{holdUncontrolledDeparture(s, "N123AB", now)}
	s.processHeldDepartures(rwy, now)
	ac := s.Aircraft["N123AB"]

	for _, cmd := range []string{"REL", "HFR10"} {
		if r := s.RunControlCommands(E2ETCW(), "N123AB", cmd, 0, 0, "", true); r.Error != nil {
			t.Fatal(r.Error)
		}
		s.processHeldDepartures(rwy, now.Add(time.Minute))
	}
	if ac.Instructions.Release.Released || len(rwy.Held) != 1 || !ac.Instructions.Release.NextCall.Equal(now.Add(10*time.Minute)) {
		t.Errorf("released %v, %d held, next call %s; want held, calling again in ten minutes", ac.Instructions.Release.Released,
			len(rwy.Held), ac.Instructions.Release.NextCall)
	}

	if err := s.rollbackLastCommand(E2ETCW()); err != nil {
		t.Fatal(err)
	}
	s.processHeldDepartures(rwy, now.Add(time.Minute))
	if !ac.Instructions.Release.Released || len(rwy.ReleasedIFR) != 1 {
		t.Errorf("released %v, %d in the released queue; want the release back", ac.Instructions.Release.Released, len(rwy.ReleasedIFR))
	}

	ac.Instructions.Release.Uncontrolled = false
	if intent, err := s.HoldDepartureForRelease(E2ETCW(), "N123AB", 0); err != nil {
		t.Fatal(err)
	} else if _, ok := intent.(speech.Refusal); !ok {
		t.Errorf("HFR at a towered airport: %#v; want unable", intent)
	}
}

// A departure launched by hand from an airport without an operating tower
// holds for its release, as one launched automatically does, unless it is
// launched to take off at once.
func TestManualLaunchHoldsForRelease(t *testing.T) {
	db.InitDB()
	now := NewSimTime(time.Date(2026, 7, 1, 16, 0, 0, 0, time.UTC))
	for _, immediate := range []bool{false, true} {
		s, rwy, _ := departureQueueSim(now)
		s.DepartureState["KMMK"] = map[av.RunwayID]*RunwayLaunchState{"18": rwy}
		s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans,
			&FlightPlan{ACID: "N123AB", TrackingController: "125.0", InboundHandoffController: "125.0"})
		ac := MakeTestAircraft("N123AB", "18")
		ac.Nav.Perf = db.DB.AircraftPerformance["C172"]
		ac.AircraftType, ac.FlightRules, ac.TypeOfFlight = "C172", av.FlightRulesIFR, av.FlightTypeDeparture
		ac.DepartureAirport, ac.DepartureRunway = "KMMK", "18"
		s.launchDeparture(ac, "18", LaunchFlight{ImmediateTakeoff: immediate})
		if queued := len(rwy.Gate) == 1; queued == immediate {
			t.Errorf("immediate %v: at the gate %d; want queued %v", immediate, len(rwy.Gate), !immediate)
		}
	}
}
