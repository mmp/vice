// sim/handoff_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/util"
)

func newHandoffTestSim() *Sim {
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s := NewTestSim(lg)
	// IsLocalController requires a Controllers entry with no FacilityIdentifier.
	s.State.Controllers = map[ControlPosition]*av.Controller{
		"125.0": {},
		"1B":    {},
		"N56":   {FacilityIdentifier: "N", Position: "56"},
	}
	s.Handoffs = make(map[ACID]Handoff)
	return s
}

// newHandoffTestTrack returns an associated aircraft owned by 125.0 at the
// TEST TCW, squawking a discrete code so that it is AHOP-eligible.
func newHandoffTestTrack(s *Sim, acid ACID) (*Aircraft, *FlightPlan) {
	ac := MakeTestAircraft(av.ADSBCallsign(acid), "22L")
	ac.Squawk = 0o1234
	fp := &FlightPlan{ACID: acid, TypeOfFlight: av.FlightTypeArrival,
		TrackingController: "125.0", OwningTCW: "TEST"}
	ac.AssociateFlightPlan(fp)
	s.Aircraft[ac.ADSBCallsign] = ac
	return ac, fp
}

// Pending point outs live on the flight plan, where clients see them with
// every state update. A virtual controller acknowledges one made to it; one
// made to a human position waits there for the human, however long ago it
// was made.
func TestVirtualControllerPointOuts(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	s := NewTestSim(lg)
	s.STARSComputer = makeSTARSComputer("TEST")
	s.ScenarioDefaultConsolidation = PositionConsolidation{TCP("2A"): nil}

	human, owner, other := TCP("2A"), TCP("14"), TCP("15")
	s.ControlPositions = map[TCP]*av.Controller{human: {}, owner: {}, other: {}}
	s.State.Controllers = map[ControlPosition]*av.Controller{
		human: {Position: "2A"}, owner: {Position: "14"}, other: {Position: "15"}}

	ac := MakeTestAircraft("AAL123", "13L")
	ac.ControllerFrequency = owner
	s.Aircraft[ac.ADSBCallsign] = ac

	acid := ACID(ac.ADSBCallsign)
	if _, err := s.STARSComputer.CreateFlightPlan(FlightPlan{ACID: acid, TrackingController: owner}); err != nil {
		t.Fatalf("CreateFlightPlan: %v", err)
	}
	fp := s.STARSComputer.takeFlightPlanByACID(acid)
	ac.AssociateFlightPlan(fp)

	for _, to := range []TCP{human, other} {
		s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{PointOut: to}})
	}
	if len(fp.PointOuts) != 2 {
		t.Fatalf("expected point outs to %s and %s on the flight plan, got %+v", human, other, fp.PointOuts)
	}

	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()

	s.State.SimTime = s.State.SimTime.Add(time.Minute)
	s.lastSimUpdate = s.State.SimTime // skip the once-a-second aircraft update
	s.updateState()

	if len(fp.PointOuts) != 1 || fp.PointOuts[0].FromController != owner || fp.PointOuts[0].ToController != human {
		t.Errorf("expected only the point out to %s to remain pending, got %+v", human, fp.PointOuts)
	}
	if !slices.Contains(fp.PointOutHistory, other) {
		t.Errorf("expected %s in the point out history, got %v", other, fp.PointOutHistory)
	}
	if !slices.ContainsFunc(sub.Get(), func(e Event) bool {
		return e.Type == AcknowledgedPointOutEvent && e.ACID == acid && e.FromController == other && e.ToController == owner
	}) {
		t.Errorf("no acknowledgment from %s was posted", other)
	}
}

// A receiver acknowledges point outs from multiple sectors one at a time, or
// all at once.
func TestAcknowledgePointOutFromSector(t *testing.T) {
	s := NewTestSim(testLogger())
	ac := MakeTestAircraft("AAL123", "13L")
	ac.AssociateFlightPlan(&FlightPlan{ACID: "AAL123", TrackingController: "14", PointOuts: []PointOut{
		{FromController: "14", ToController: "125.0"},
		{FromController: "15", ToController: "125.0"},
	}})
	s.Aircraft[ac.ADSBCallsign] = ac
	fp := ac.FlightPlan

	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()

	if err := s.AcknowledgePointOut("TEST", "AAL123", "14"); err != nil {
		t.Fatalf("acknowledge 14: %v", err)
	}
	if len(fp.PointOuts) != 1 || fp.PointOuts[0].FromController != "15" {
		t.Errorf("after acknowledging 14: got point outs %+v, want only the one from 15", fp.PointOuts)
	}
	if !slices.ContainsFunc(sub.Get(), func(e Event) bool {
		return e.Type == AcknowledgedPointOutEvent && e.FromController == "125.0" && e.ToController == "14"
	}) {
		t.Errorf("no acknowledgment of the point out from 14 was posted")
	}
	if err := s.AcknowledgePointOut("TEST", "AAL123", "14"); err != av.ErrNotPointedOutToMe {
		t.Errorf("acknowledge 14 again: got %v, want %v", err, av.ErrNotPointedOutToMe)
	}

	fp.PointOuts = append(fp.PointOuts, PointOut{FromController: "16", ToController: "125.0"})
	if err := s.AcknowledgePointOut("TEST", "AAL123", ""); err != nil {
		t.Fatalf("acknowledge all: %v", err)
	}
	if len(fp.PointOuts) != 0 {
		t.Errorf("after acknowledging all: got point outs %+v", fp.PointOuts)
	}
}

// FC sends an aircraft cleared for the approach to the tower unless its track
// has been handed off, in which case it goes to the new owner. Privileges
// don't change that: an instructor working traffic hands tracks off too.
func TestFrequencyChangeAfterApproachClearance(t *testing.T) {
	for _, tc := range []struct {
		name       string
		owner      TCP
		cleared    bool
		privileged bool
		wantTower  bool
	}{
		{name: "cleared", owner: "125.0", cleared: true, wantTower: true},
		{name: "cleared, owned by a consolidated position", owner: "2C", cleared: true, wantTower: true},
		{name: "cleared, no owner", cleared: true, wantTower: true},
		{name: "cleared, handed off", owner: "2B", cleared: true},
		{name: "handed off", owner: "2B"},
		{name: "instructor, cleared", owner: "125.0", cleared: true, privileged: true, wantTower: true},
		{name: "instructor, cleared, handed off", owner: "2B", cleared: true, privileged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewTestSim(testLogger())
			s.SetPrivilegedTCW(E2ETCW(), tc.privileged)
			s.State.CurrentConsolidation[E2ETCW()].SecondaryTCPs = []SecondaryTCP{{TCP: "2C"}}
			s.State.Controllers = map[ControlPosition]*av.Controller{"2B": {Position: "2B"}}
			ac := MakeTestAircraft("AAL123", "22L")
			ac.Nav.Approach.Cleared = tc.cleared
			ac.AssociateFlightPlan(&FlightPlan{ACID: "AAL123", TrackingController: tc.owner})
			s.Aircraft[ac.ADSBCallsign] = ac

			if _, err := s.runOneControlCommand(E2ETCW(), ac.ADSBCallsign, "FC", 0); err != nil {
				t.Fatal(err)
			}
			if ac.GotContactTower != tc.wantTower {
				t.Errorf("contacted tower = %v, want %v", ac.GotContactTower, tc.wantTower)
			}
			toOwner := slices.ContainsFunc(s.FutureFrequencyChanges,
				func(fc FutureFrequencyChange) bool { return fc.ADSBCallsign == ac.ADSBCallsign && fc.TCP == "2B" })
			if toOwner == tc.wantTower {
				t.Errorf("switching to 2B = %v, want %v", toOwner, !tc.wantTower)
			}
		})
	}
}

// An aircraft sent to a position consolidated to the controller's own TCW
// stays on frequency.
func TestContactConsolidatedPosition(t *testing.T) {
	for _, command := range []string{"FC", "CT2C"} {
		s := NewTestSim(testLogger())
		s.State.CurrentConsolidation[E2ETCW()].SecondaryTCPs = []SecondaryTCP{{TCP: "2C"}}
		s.State.Controllers = map[ControlPosition]*av.Controller{"2C": {Position: "2C"}}
		ac := MakeTestAircraft("AAL123", "22L")
		ac.AssociateFlightPlan(&FlightPlan{ACID: "AAL123", TrackingController: "2C"})
		s.Aircraft[ac.ADSBCallsign] = ac
		freq := ac.ControllerFrequency

		if _, err := s.runOneControlCommand(E2ETCW(), ac.ADSBCallsign, command, 0); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		if ac.ControllerFrequency != freq || len(s.FutureFrequencyChanges) > 0 {
			t.Errorf("%s: aircraft left %s's frequency", command, freq)
		}
	}
}

// When a human controller sends a departure or an overflight to a virtual
// controller, a local sim uploads its trace then; an arrival's trace runs
// until the aircraft leaves the sim. A handoff to a position that a human
// may staff, as another center sector in an ARTCC scenario, isn't the end.
func TestContactVirtualControllerEndsUploadedTrace(t *testing.T) {
	for _, c := range []struct {
		flight av.TypeOfFlight
		to     TCP
		ends   bool
	}{
		{av.FlightTypeDeparture, "N56", true},
		{av.FlightTypeOverflight, "N56", true},
		{av.FlightTypeArrival, "N56", false},
		{av.FlightTypeDeparture, "126.0", false},
	} {
		t.Run(c.flight.String()+" to "+string(c.to), func(t *testing.T) {
			s := makeCorrectionSim()
			s.ScenarioDefaultConsolidation = PositionConsolidation{"125.0": {"126.0"}}
			s.ControlPositions = map[TCP]*av.Controller{"125.0": {}, "126.0": {}, "N56": {}}
			uploads := 0
			s.SetTraces(navtrace.NewUploadSession("TEST", "test", "", func([]byte) { uploads++ }))

			ac := s.Aircraft["UAL123"]
			ac.TypeOfFlight = c.flight
			runCorrectionCommand(t, s, E2ETCW(), ac.ADSBCallsign, "H270")
			s.contactController(E2ETCW(), ac, c.to, 0)
			if want := util.Select(c.ends, 1, 0); uploads != want {
				t.Errorf("%d uploads after the contact, want %d", uploads, want)
			}

			s.deleteAircraft(ac, DeleteLanded)
			if uploads != 1 {
				t.Errorf("%d uploads after the aircraft left the sim, want 1", uploads)
			}
		})
	}
}
