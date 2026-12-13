// sim/release_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/util"
)

// holdDeparture registers an IFR departure from XTST that holds for a
// release, asking for it at request, and returns its queue entry.
func holdDeparture(s *Sim, callsign av.ADSBCallsign, request Time) DepartureAircraft {
	dep := stageDeparture(s, callsign, "FOO", Time{})
	dep.RequestReleaseTime = request
	ac := s.Aircraft[callsign]
	ac.DepartureAirport = "XTST"
	ac.HoldForRelease = true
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
	if s.Aircraft["HLD2"].Released {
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
