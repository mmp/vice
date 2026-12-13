// sim/release.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
)

func (s *Sim) processHeldDepartures(depState *RunwayLaunchState, now Time) {
	if s.prespawnVirtualOnly {
		s.cullHeldDepartures(depState, now)
		return
	}

	for i, held := range depState.Held {
		if now.Before(held.RequestReleaseTime) {
			break // FIFO
		}

		if !held.ReleaseRequested {
			depState.Held[i].ReleaseRequested = true
			depState.Held[i].ReleaseDelay = s.Rand.DurationRange(20*time.Second, 120*time.Second)
			s.announceReleaseRequest(s.Aircraft[held.ADSBCallsign])
		}
	}

	if len(depState.Held) > 0 && depState.Held[0].ReleaseRequested {
		dep := depState.Held[0]
		ac := s.Aircraft[dep.ADSBCallsign]
		if ac.Released && now.After(ac.ReleaseTime.Add(dep.ReleaseDelay)) {
			depState.Held[0].QueuedTime = now
			depState.ReleasedIFR = append(depState.ReleasedIFR, depState.Held[0])
			depState.Held = depState.Held[1:]
		}
	}
}

// announceReleaseRequest tells the departure controller that a departure has
// asked for its release. Airports with a STARS coordination list show the
// request there; for the others, this message is the controller's only cue.
func (s *Sim) announceReleaseRequest(ac *Aircraft) {
	if ac.Released || s.State.FacilityAdaptation.HasCoordinationList(ac.DepartureAirport) {
		return
	}
	fp := s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
	if fp == nil {
		return
	}
	s.eventStream.Post(Event{
		Type:         StatusMessageEvent,
		ToController: fp.InboundHandoffController,
		WrittenText: fmt.Sprintf("%s at %s requests release", ac.ADSBCallsign,
			db.AirportDisplayId(ac.DepartureAirport)),
	})
}

// cullHeldDepartures deletes the departures that have reached the point of
// asking for a release while the sim is warming itself up. There is nobody
// to ask, and a release handed out here would still be in force when the
// user takes over, so they go the way of a handoff to a human who hasn't
// signed on yet. Nothing is lost by it: a departure that still holds for
// release has a human departure controller, so updateState deletes it a few
// hundred feet after takeoff regardless.
func (s *Sim) cullHeldDepartures(depState *RunwayLaunchState, now Time) {
	for len(depState.Held) > 0 {
		dep := depState.Held[0]
		if now.Before(dep.RequestReleaseTime) {
			break // FIFO
		}
		s.deleteAircraft(s.Aircraft[dep.ADSBCallsign], DeletePrespawn)
		depState.Held = depState.Held[1:]
	}
}

func (s *Sim) ReleaseDeparture(tcw TCW, callsign av.ADSBCallsign) error {
	s.lastControlCommandTime = time.Now()

	ac, ok := s.Aircraft[callsign]
	if !ok {
		return av.ErrNoAircraftForCallsign
	}
	fp := s.STARSComputer.lookupFlightPlanByACID(ACID(callsign))
	if fp == nil {
		return ErrNoMatchingFlightPlan
	}
	if !s.State.TCWControlsPosition(tcw, fp.InboundHandoffController) {
		return ErrInvalidDepartureController
	}

	if err := s.STARSComputer.ReleaseDeparture(callsign); err == nil {
		ac.Released = true
		ac.ReleaseTime = s.State.SimTime
		s.publish()
		return nil
	} else {
		return err
	}
}
