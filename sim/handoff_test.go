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
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/speech"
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
			if ac.Instructions.SentToAirportFrequency != tc.wantTower {
				t.Errorf("contacted tower = %v, want %v", ac.Instructions.SentToAirportFrequency, tc.wantTower)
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
		progress nav.FlightPhase
		to       TCP
		ends     bool
	}{
		{nav.PhaseDeparture, "N56", true},
		{nav.PhaseEnroute, "N56", true},
		{nav.PhaseArrival, "N56", false},
		{nav.PhaseDeparture, "126.0", false},
	} {
		t.Run(c.progress.String()+" to "+string(c.to), func(t *testing.T) {
			s := makeCorrectionSim()
			s.ScenarioDefaultConsolidation = PositionConsolidation{"125.0": {"126.0"}}
			s.ControlPositions = map[TCP]*av.Controller{"125.0": {}, "126.0": {}, "N56": {}}
			uploads := 0
			s.SetTraces(navtrace.NewUploadSession("TEST", "test", "", func([]byte) { uploads++ }))

			ac := s.Aircraft["UAL123"]
			// Only the arrival has been told to expect an approach.
			ac.Nav.FlightState.Progress = c.progress
			if c.progress != nav.PhaseArrival {
				ac.Nav.Approach = nav.Approach{}
			}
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

// newInterfacilityTestSim returns a sim where TCW1 works 1A, TCW2 works 2B,
// and N56 is a virtual controller at an external facility, along with an
// arrival that N56 tracks and that will be handed off to 1A. If handoffAhead
// is set, the aircraft has a /ho fix ahead on its route.
func newInterfacilityTestSim(t *testing.T, handoffAhead bool) (*Sim, *Aircraft, *FlightPlan) {
	s := NewTestSim(log.New(true, "error", t.TempDir()))
	s.PrivilegedTCWs = map[TCW]bool{}
	s.ScenarioDefaultConsolidation = PositionConsolidation{"1A": nil, "2B": nil}
	s.ControlPositions = map[TCP]*av.Controller{"1A": {}, "2B": {}, "N56": {}}
	s.State.Controllers = map[ControlPosition]*av.Controller{
		"1A":  {Position: "1A"},
		"2B":  {Position: "2B"},
		"N56": {Position: "56", FacilityIdentifier: "N"},
	}
	s.State.CurrentConsolidation = map[TCW]*TCPConsolidation{
		"TCW1": {PrimaryTCP: "1A"},
		"TCW2": {PrimaryTCP: "2B"},
	}

	ac := MakeTestAircraft("AAL123", "13L")
	ac.ControllerFrequency = "N56"
	if handoffAhead {
		wp := av.Waypoint{Fix: "FOOBR"}
		wp.MergeActions(av.WaypointActions{HumanHandoff: true})
		ac.Nav.Waypoints = av.WaypointArray{wp}
	}
	fp := &FlightPlan{
		ACID:                     ACID(ac.ADSBCallsign),
		TypeOfFlight:             av.FlightTypeArrival,
		TrackingController:       "N56",
		OwningTCW:                "N56",
		InboundHandoffController: "1A",
	}
	ac.AssociateFlightPlan(fp)
	s.Aircraft[ac.ADSBCallsign] = ac
	return s, ac, fp
}

// The pending owner of an inbound interfacility track can amend its flight
// plan and take control of it before the handoff (STARS 5.1.4, 5.6.3); the
// pilot still calls at the handoff point. Other positions can do neither.
func TestTakeControlOfInterfacilityTrack(t *testing.T) {
	s, ac, fp := newInterfacilityTestSim(t, true)

	if !s.TCWCanModifyFlightPlan("TCW1", fp) {
		t.Errorf("pending owner cannot modify the flight plan")
	}
	if s.TCWCanModifyTrack("TCW1", fp) {
		t.Errorf("pending owner can act on the track as its owner")
	}
	if s.TCWCanModifyFlightPlan("TCW2", fp) {
		t.Errorf("another position can modify the flight plan")
	}
	if err := s.AcceptHandoff("TCW2", fp.ACID, NoCommandOverride); err != av.ErrNotBeingHandedOffToMe {
		t.Errorf("another position taking control: got %v, want %v", err, av.ErrNotBeingHandedOffToMe)
	}

	if err := s.AcceptHandoff("TCW1", fp.ACID, NoCommandOverride); err != nil {
		t.Fatalf("AcceptHandoff: %v", err)
	}
	if fp.TrackingController != "1A" || fp.OwningTCW != "TCW1" || fp.LastLocalController != "1A" {
		t.Errorf("after take control: tracking %q owner %q last local %q, want 1A, TCW1, 1A",
			fp.TrackingController, fp.OwningTCW, fp.LastLocalController)
	}
	if len(s.FutureFrequencyChanges) != 0 || ac.ControllerFrequency != "N56" {
		t.Fatalf("pilot left N56 before the handoff point: %+v", s.FutureFrequencyChanges)
	}

	s.applyWaypointActionEvent(ac, av.WaypointActionEvent{Actions: av.WaypointActions{HumanHandoff: true}})
	if fp.HandoffController != "" {
		t.Errorf("N56 offered a handoff to %q after 1A took control", fp.HandoffController)
	}
	if len(s.FutureFrequencyChanges) != 1 || s.FutureFrequencyChanges[0].TCP != "1A" {
		t.Errorf("expected one frequency change to 1A at the handoff point, got %+v", s.FutureFrequencyChanges)
	}
	if ac.CallOwnerAtHandoff {
		t.Errorf("CallOwnerAtHandoff still set after the handoff point")
	}
}

// With no handoff point ahead, the pilot calls as soon as the pending owner
// takes control, as after an accepted handoff.
func TestTakeControlWithoutHandoffPoint(t *testing.T) {
	s, _, fp := newInterfacilityTestSim(t, false)
	if err := s.AcceptHandoff("TCW1", fp.ACID, NoCommandOverride); err != nil {
		t.Fatalf("AcceptHandoff: %v", err)
	}
	if len(s.FutureFrequencyChanges) != 1 || s.FutureFrequencyChanges[0].TCP != "1A" {
		t.Errorf("expected one frequency change to 1A, got %+v", s.FutureFrequencyChanges)
	}
}

// A position that handed a track out to an external facility can still amend
// its flight plan and point it out (STARS 5.6.3, 6.12.1) but can no longer
// hand it off or delete it.
func TestHandedOutTrackPermissions(t *testing.T) {
	s, _, fp := newInterfacilityTestSim(t, false)
	fp.LastLocalController = "1A"

	if !s.TCWCanModifyFlightPlan("TCW1", fp) || !s.TCWCanPointOut("TCW1", fp) {
		t.Errorf("previous owner cannot amend or point out the track")
	}
	if s.TCWCanModifyTrack("TCW1", fp) {
		t.Errorf("previous owner can act on the track as its owner")
	}
	if err := s.HandoffTrack("TCW1", fp.ACID, "2B", NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Errorf("previous owner handoff: got %v, want %v", err, av.ErrOtherControllerHasTrack)
	}
	if s.State.PendingInboundOwner(fp) != "" {
		t.Errorf("handed-out track has pending owner %q", s.State.PendingInboundOwner(fp))
	}
	if s.TCWCanModifyFlightPlan("TCW2", fp) || s.TCWCanPointOut("TCW2", fp) {
		t.Errorf("another position can amend or point out the track")
	}
}

func TestUncontrolledArrivalFrequencyChange(t *testing.T) {
	db.InitDB()
	s := NewTestSim(testLogger())
	ac := MakeTestAircraft("N123AB", "18")
	ac.ArrivalAirport = "KMMK"
	ac.FlightRules = av.FlightRulesIFR
	s.Aircraft[ac.ADSBCallsign] = ac

	// There's no tower to go to, and an IFR aircraft not cleared for an
	// approach doesn't leave the frequency.
	for _, cmd := range []string{"TO", "FC"} {
		intent, err := s.runOneControlCommand(E2ETCW(), "N123AB", cmd, 0)
		if _, unable := intent.(speech.Refusal); err != nil || !unable {
			t.Errorf("%s: %#v, %v; want unable", cmd, intent, err)
		}
	}

	ac.Nav.Approach.Cleared = true
	intent, err := s.runOneControlCommand(E2ETCW(), "N123AB", "FC", 0)
	if c, ok := intent.(speech.ContactIntent); err != nil || !ok || c.Type != speech.ContactAdvisory {
		t.Fatalf("FC: %#v, %v; want a change to advisory", intent, err)
	}
	if ex := s.pendingFrequencyExit("N123AB"); ex == nil {
		t.Error("FC: the pilot isn't leaving the frequency")
	}
	if !ac.Instructions.SentToAirportFrequency {
		t.Error("FC: the pilot will still ask to change to advisory")
	}

	intent, err = s.runOneControlCommand(E2ETCW(), "N123AB", "REPCIFR", 0)
	if _, ok := intent.(speech.ReportIFRCancellationIntent); err != nil || !ok {
		t.Errorf("REPCIFR: %#v, %v", intent, err)
	}
}

// A pilot who cancels IFR as the controller approves the change to the
// advisory frequency reports the cancellation before leaving the
// frequency, and is VFR from then on.
func TestCancelIFRBeforeAdvisory(t *testing.T) {
	db.InitDB()
	s := NewTestSim(testLogger())
	ac := MakeTestAircraft("N123AB", "18")
	ac.ArrivalAirport = "KMMK"
	ac.FlightRules = av.FlightRulesIFR
	ac.Nav.Approach.Cleared = true
	s.Aircraft[ac.ADSBCallsign] = ac
	s.addPendingContact(PendingContact{ADSBCallsign: "N123AB", TCP: "125.0", ReadyTime: s.State.SimTime,
		Type: PendingTransmissionCancelIFR})

	if intent, err := s.runOneControlCommand(E2ETCW(), "N123AB", "FC", 0); err != nil {
		t.Fatal(err)
	} else if c, ok := intent.(speech.ContactIntent); !ok || c.Type != speech.ContactAdvisory {
		t.Fatalf("FC: %#v; want a change to advisory", intent)
	}
	if s.pendingFrequencyExit("N123AB") != nil {
		t.Error("the pilot leaves before canceling IFR")
	}
	pc := s.PendingContacts["125.0"][0]
	if !s.contactApplies(pc) {
		t.Fatal("the cancellation no longer applies")
	}

	// Had the controller cancelled the approach clearance instead, the
	// pilot would have stayed.
	if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "CAC", 0); err != nil {
		t.Fatal(err)
	} else if ac.Instructions.SentToAirportFrequency || s.contactApplies(pc) {
		t.Errorf("after CAC: sent to advisory %v, cancellation applies %v; want neither", ac.Instructions.SentToAirportFrequency,
			s.contactApplies(pc))
	}
	ac.Nav.Approach.Cleared = true
	if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "FC", 0); err != nil {
		t.Fatal(err)
	}
	pt, err := s.renderContact(pc)
	if err != nil {
		t.Fatal(err)
	}
	s.deliverContact(pc, *pt)
	if ac.FlightRules != av.FlightRulesVFR {
		t.Error("still IFR after canceling")
	}
	if s.pendingFrequencyExit("N123AB") == nil {
		t.Error("the pilot doesn't leave the frequency after canceling")
	}
}

// Whether an arrival goes to the tower or to the advisory frequency depends
// on whether the airport's tower is open when the pilot changes frequency,
// for a change now and for one to make at a fix.
func TestPartTimeTowerFrequencyChange(t *testing.T) {
	db.InitDB()
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		at    time.Time
		tower bool
	}{
		{time.Date(2026, 7, 1, 12, 0, 0, 0, ny), true},
		{time.Date(2026, 7, 1, 23, 30, 0, 0, ny), false}, // KHVN's tower closes at 2200
	} {
		arrival := func() (*Sim, *Aircraft) {
			s := NewTestSim(testLogger())
			s.State.SimTime = NewSimTime(tc.at)
			ac := MakeTestAircraft("AAL123", "20")
			ac.ArrivalAirport = "KHVN"
			ac.FlightRules = av.FlightRulesIFR
			ac.Nav.Approach.Cleared = true
			s.Aircraft[ac.ADSBCallsign] = ac
			return s, ac
		}

		s, _ := arrival()
		intent, _ := s.runOneControlCommand(E2ETCW(), "AAL123", "TO", 0)
		if _, tower := intent.(speech.ContactTowerIntent); tower != tc.tower {
			t.Errorf("%s TO: %#v", tc.at.Format("15:04"), intent)
		}

		s, ac := arrival()
		intent, _ = s.runOneControlCommand(E2ETCW(), "AAL123", "FC", 0)
		c, advisory := intent.(speech.ContactIntent)
		if _, tower := intent.(speech.ContactTowerIntent); tower != tc.tower || advisory != !tc.tower ||
			advisory && c.Type != speech.ContactAdvisory {
			t.Errorf("%s FC: %#v", tc.at.Format("15:04"), intent)
		}

		later := s.laterContactReadback(E2ETCW(), ac, "FC", "FAF")
		c, advisory = later.(speech.ContactIntent)
		if _, tower := later.(speech.ContactTowerIntent); tower != tc.tower || advisory != !tc.tower ||
			advisory && (c.Type != speech.ContactAdvisory || c.AtFix != "FAF") {
			t.Errorf("%s FC at the FAF: %#v", tc.at.Format("15:04"), later)
		}
		if later := s.laterContactReadback(E2ETCW(), ac, "TO", "FAF"); !tc.tower {
			if _, unable := later.(speech.Refusal); !unable {
				t.Errorf("%s TO at the FAF: %#v; want unable", tc.at.Format("15:04"), later)
			}
		}
	}
}

// An IFR arrival that lands at an airport without a tower and hasn't
// canceled cancels afterward with the controller who told the pilot to
// report it, within 12 minutes of landing.
func TestGroundIFRCancellation(t *testing.T) {
	db.InitDB()
	s := NewTestSim(testLogger())
	s.STARSComputer = makeSTARSComputer("TEST")
	ac := MakeTestAircraft("N123AB", "18")
	ac.ArrivalAirport, ac.FlightRules = "KMMK", av.FlightRulesIFR
	ac.Nav.FlightState.IAS = 120
	s.Aircraft[ac.ADSBCallsign] = ac
	if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "REPCIFR", 0); err != nil {
		t.Fatal(err)
	}
	tcp := s.State.PrimaryPositionForTCW(E2ETCW())
	if ac.Instructions.IFRCancellationTCP != tcp {
		t.Fatalf("REPCIFR recorded %q; want %q", ac.Instructions.IFRCancellationTCP, tcp)
	}

	landed := s.State.SimTime
	s.deleteAircraft(ac, DeleteLanded)
	if len(s.GroundIFRCancellations) != 1 {
		t.Fatalf("%d cancellations queued; want 1", len(s.GroundIFRCancellations))
	}
	c := s.GroundIFRCancellations[0]
	if d := c.Time.Sub(landed); c.TCP != tcp || d < 30*time.Second || d > 12*time.Minute {
		t.Errorf("cancellation to %q %s after landing; want %q within 30s to 12m", c.TCP, d, tcp)
	}

	sub := s.eventStream.Subscribe()
	defer sub.Unsubscribe()
	s.State.SimTime = c.Time
	s.processGroundIFRCancellations()
	if len(s.GroundIFRCancellations) != 0 || !slices.ContainsFunc(sub.Get(), func(e Event) bool {
		return e.Type == StatusMessageEvent && e.ToController == tcp && e.WrittenText == "N123AB canceled IFR at MMK"
	}) {
		t.Error("no cancellation message once it was due")
	}
}

// A vector that cancels the approach clearance before the pilot switches to
// the advisory frequency keeps the pilot on the controller's frequency, as
// CAC does.
func TestVectorCancelsAdvisorySwitch(t *testing.T) {
	db.InitDB()
	s := NewTestSim(testLogger())
	ac := MakeTestAircraft("N123AB", "18")
	ac.ArrivalAirport = "KMMK"
	ac.FlightRules = av.FlightRulesIFR
	ac.Nav.Approach.Cleared = true
	s.Aircraft[ac.ADSBCallsign] = ac

	if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "FC", 0); err != nil {
		t.Fatal(err)
	}
	if s.pendingFrequencyExit("N123AB") == nil {
		t.Fatal("FC queued no frequency change")
	}
	if _, err := s.runOneControlCommand(E2ETCW(), "N123AB", "H240", 0); err != nil {
		t.Fatal(err)
	}
	if ac.Nav.Approach.Cleared {
		t.Fatal("the vector left the approach clearance in place")
	}
	s.dropVoidAirportSwitch(ac)
	if ac.Instructions.SentToAirportFrequency || s.pendingFrequencyExit("N123AB") != nil {
		t.Errorf("sent to advisory %v, leaving %v; want the pilot to stay", ac.Instructions.SentToAirportFrequency,
			s.pendingFrequencyExit("N123AB") != nil)
	}
}

// Without a REPCIFR, the cancellation goes to the controller who tracked the
// aircraft, though the track was dropped short of the runway.
func TestGroundIFRCancellationAfterTrackDrop(t *testing.T) {
	db.InitDB()
	s := NewTestSim(testLogger())
	s.STARSComputer = makeSTARSComputer("TEST")
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = &ERAMComputer{SquawkCodePool: av.MakeEnrouteSquawkCodePool(s.LocalCodePool)}
	tcp := s.State.PrimaryPositionForTCW(E2ETCW())
	ac := MakeTestAircraft("N123AB", "18")
	ac.ArrivalAirport, ac.FlightRules = "KMMK", av.FlightRulesIFR
	ac.AssociateFlightPlan(&FlightPlan{ACID: "N123AB", TrackingController: tcp})
	s.Aircraft[ac.ADSBCallsign] = ac

	s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, ac.DisassociateFlightPlan())
	s.deleteAircraft(ac, DeleteLanded)
	if len(s.GroundIFRCancellations) != 1 || s.GroundIFRCancellations[0].TCP != tcp {
		t.Errorf("cancellations %+v; want one to %q", s.GroundIFRCancellations, tcp)
	}
}

// A departure handed to a virtual controller goes on course after a delay,
// unless it has started its arrival by then.
func TestOnCourseRecheckedWhenDue(t *testing.T) {
	for _, progress := range []nav.FlightPhase{nav.PhaseDeparture, nav.PhaseArrival} {
		s := newHandoffTestSim()
		ac, _ := newHandoffTestTrack(s, "TST400")
		makeTestDeparture(ac, "13L")
		ac.CruiseAltitude = 9000
		alt := float32(4000)
		ac.Nav.Altitude.Assigned = &alt

		s.enqueueDepartOnCourse(ac.ADSBCallsign)
		ac.Nav.FlightState.Progress = progress
		s.State.SimTime = s.State.SimTime.Add(time.Minute)
		s.processFutureOnCourse()

		want := util.Select(progress == nav.PhaseDeparture, float32(9000), 4000)
		if got := ac.Nav.Altitude.Assigned; got == nil || *got != want || len(s.FutureOnCourse) != 0 {
			t.Errorf("%v: assigned %v, %d queued; want %v, none queued", progress, got, len(s.FutureOnCourse), want)
		}
	}
}
