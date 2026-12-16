// sim/release.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// Release is a departure's release: whether it holds for one, and the
// release the controller gave.
type Release struct {
	Hold         bool
	Uncontrolled bool // departing an airport without an operating tower; the pilot calls for the release
	Released     bool
	// Time is when the departure was released. A VFR departure has it set
	// when it launches.
	Time              Time
	EarliestDeparture Time // a release time; zero if released to go at once
	VoidTime          Time // zero if the release has no void time
	MissedVoidTime    bool
	NextCall          Time // when a pilot waiting for a release next calls for it
}

func (s *Sim) processHeldDepartures(depState *RunwayLaunchState, now Time) {
	if s.prespawnVirtualOnly {
		s.cullHeldDepartures(depState, now)
		return
	}

	for i, held := range depState.Held {
		if now.Before(held.RequestReleaseTime) {
			break // FIFO
		}

		ac := s.Aircraft[held.ADSBCallsign]
		if ac.Instructions.Release.Uncontrolled {
			// The pilots wait at the runway in turn, and the first in
			// line calls for its release.
			if i == 0 {
				if !held.ReleaseRequested {
					depState.Held[i].ReleaseRequested = true
					depState.Held[i].ReleaseDelay = s.uncontrolledReleaseDelay()
				}
				s.callForRelease(ac)
			}
			continue
		}

		if !held.ReleaseRequested {
			depState.Held[i].ReleaseRequested = true
			depState.Held[i].ReleaseDelay = s.Rand.DurationRange(20*time.Second, 120*time.Second)
			s.announceReleaseRequest(ac)
		}
	}

	if len(depState.Held) > 0 && depState.Held[0].ReleaseRequested {
		dep := depState.Held[0]
		ac := s.Aircraft[dep.ADSBCallsign]
		// The pilot at an airport without an operating tower changes to the
		// advisory frequency before taking the runway.
		if ac.Instructions.Release.Released && now.After(ac.Instructions.Release.Time.Add(dep.ReleaseDelay)) &&
			!now.Before(ac.Instructions.Release.EarliestDeparture) && s.pendingFrequencyExit(ac.ADSBCallsign) == nil {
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
	if ac.Instructions.Release.Released || s.State.FacilityAdaptation.HasCoordinationList(ac.DepartureAirport) {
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
		ac.Instructions.Release.Released = true
		ac.Instructions.Release.Time = s.State.SimTime
		s.publish()
		return nil
	} else {
		return err
	}
}

// decideRelease decides how an IFR departure leaving the gate gets its
// release, from its final controller assignments and the tower's status
// now. A virtual departure controller releases it at once. At an airport
// without an operating tower, the departure always needs a release (7110.65
// 4-3-4), and its pilot calls the departure controller for it. Otherwise
// the scenario says whether it holds for release.
func (s *Sim) decideRelease(ac *Aircraft) {
	fp := s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
	if fp == nil || s.isVirtualController(fp.TrackingController) || s.isVirtualController(fp.InboundHandoffController) {
		ac.Instructions.Release.Hold = false
		ac.Instructions.Release.Uncontrolled = false
		return
	}
	ac.Instructions.Release.Uncontrolled = !s.towerOperating(ac.DepartureAirport)
	if ac.Instructions.Release.Uncontrolled {
		ac.Instructions.Release.Hold = true
		// The pilot reports the heading they fly, which a heading given
		// before takeoff may have changed.
		ac.ReportDepartureHeading = true
	}
}

// waitingForRelease reports whether the aircraft is a departure on the
// ground waiting for its release.
func (ac *Aircraft) waitingForRelease() bool {
	return ac.WaitingForLaunch && ac.Instructions.Release.Hold && !ac.Instructions.Release.Released
}

// holdingShortWithoutTower reports whether the aircraft is an IFR departure
// on the ground at an airport without an operating tower, released or not,
// that hasn't started its takeoff roll.
func (ac *Aircraft) holdingShortWithoutTower() bool {
	return ac.WaitingForLaunch && ac.Instructions.Release.Uncontrolled
}

// releasedFrequencyStay is how long the pilot of an uncontrolled departure
// stays on the controller's frequency after the release if the controller
// doesn't approve the change to the advisory frequency. It leaves time for the
// readback and for the controller to approve the change after it.
const releasedFrequencyStay = 20 * time.Second

// uncontrolledReleaseDelay returns the least time an uncontrolled departure
// takes after its release to start its takeoff roll: the pilot is at the
// runway, and goes once they have read the release back and left the
// frequency.
func (s *Sim) uncontrolledReleaseDelay() time.Duration {
	return s.Rand.DurationRange(5*time.Second, 10*time.Second)
}

// callForRelease has the pilot of an uncontrolled departure call the
// departure controller for the release, if it is time for them to and
// they aren't waiting to make the call already.
func (s *Sim) callForRelease(ac *Aircraft) {
	if s.prespawn || !ac.waitingForRelease() || s.State.SimTime.Before(ac.Instructions.Release.NextCall) ||
		s.hasPendingContact(ac.ADSBCallsign, PendingTransmissionReleaseRequest) {
		return
	}
	fp := s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
	if fp == nil {
		return
	}
	tcp := fp.InboundHandoffController
	s.cancelFutureFrequencyChange(ac.ADSBCallsign)
	s.setControllerFrequency(ac, ControlPosition(tcp))
	s.addPendingContact(PendingContact{
		ADSBCallsign: ac.ADSBCallsign,
		TCP:          tcp,
		ReadyTime:    s.State.SimTime,
		Type:         PendingTransmissionReleaseRequest,
	})
}

// releaseRequestTransmission is what the pilot of an uncontrolled
// departure says when calling for the release.
func (s *Sim) releaseRequestTransmission(ac *Aircraft) *speech.RadioTransmission {
	rt := speech.MakeContactTransmission("")
	if ac.Instructions.Release.MissedVoidTime {
		rt.Add("[we didn't make our void time|we weren't able to get off by the void time]")
		rt.Add("[request a new release|request another release] [at {airport}|]", ac.DepartureAirport)
		return rt
	}
	rt.Add("[short of|holding short|number one for] runway {rwy} at {airport}",
		string(ac.DepartureRunway.Base()), ac.DepartureAirport)
	rt.Add("[ready for release|ready to go|request IFR release]")
	return rt
}

// UncontrolledRelease is a release that the controller gives an
// uncontrolled departure (7110.65 4-3-4): the earliest time it may go, if
// any, and when it is void if the aircraft isn't off.
type UncontrolledRelease struct {
	At   MinutesOrZulu
	Void MinutesOrZulu
}

// MinutesOrZulu is a time a controller gives a pilot: a number of minutes
// from now or a UTC time of day.
type MinutesOrZulu struct {
	Minutes int
	Zulu    int // HHMM; -1 if the time was given in minutes or not at all
}

var noMinutesOrZulu = MinutesOrZulu{Zulu: -1}

// from returns the time t gives, counting from now, or the zero Time if it
// gives none.
func (t MinutesOrZulu) from(now Time) Time {
	switch {
	case t.Minutes > 0:
		return now.Add(time.Duration(t.Minutes) * time.Minute)
	case t.Zulu >= 0:
		return nextZuluTime(now, t.Zulu)
	default:
		return Time{}
	}
}

// ReleaseForDeparture releases an uncontrolled departure whose pilot has
// called for its release. The pilot then changes to the advisory frequency,
// and the controller can't reach them until they check in after takeoff or
// call for another release.
func (s *Sim) ReleaseForDeparture(tcw TCW, callsign av.ADSBCallsign, rel UncontrolledRelease) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if !ac.holdingShortWithoutTower() {
				return speech.MakeUnableIntent("we're not waiting for a release")
			}

			now := s.State.SimTime
			at, void := rel.At.from(now), rel.Void.from(now)
			if !at.IsZero() && !void.IsZero() && !void.After(at) {
				return speech.MakeUnableIntent("unable, the void time is before our release time")
			}
			// A release given again before the takeoff roll, as in a
			// correction, replaces the first.
			if ac.Instructions.Release.Released && !s.withdrawRelease(ac) {
				return speech.MakeUnableIntent("we're not waiting for a release")
			}

			ac.Instructions.Release.Released = true
			ac.Instructions.Release.Time = now
			ac.Instructions.Release.EarliestDeparture = at
			ac.Instructions.Release.VoidTime = void
			ac.Instructions.Release.MissedVoidTime = false
			s.dropPendingContacts(callsign, PendingTransmissionReleaseRequest)
			s.cancelFutureFrequencyChange(callsign)
			s.switchFrequencyAt(ac, "", now.Add(releasedFrequencyStay))

			intent := speech.ReleaseIntent{AtMinutes: rel.At.Minutes, VoidMinutes: rel.Void.Minutes}
			if rel.At.Zulu >= 0 {
				intent.AtTime = at.Time()
			}
			if rel.Void.Zulu >= 0 {
				intent.VoidTime = void.Time()
			}
			return intent
		})
}

// HoldDepartureForRelease tells the pilot of a departure from an airport
// without an operating tower to hold for release (7110.65 4-3-4b). It
// withdraws a release given before the takeoff roll. The pilot calls for the
// release again after the expected delay, or after five minutes if none is
// given.
func (s *Sim) HoldDepartureForRelease(tcw TCW, callsign av.ADSBCallsign, minutes int) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if !ac.Instructions.Release.Uncontrolled {
				return speech.MakeUnableIntent("we're not waiting for a release")
			}
			if !ac.WaitingForLaunch {
				return speech.MakeUnableIntent(util.Select(ac.IsAirborne(), "unable, we're airborne",
					"unable, we're already rolling"))
			}
			if ac.Instructions.Release.Released {
				s.withdrawRelease(ac)
			}
			s.deferReleaseCall(ac, minutes)
			return speech.HoldForReleaseIntent{Minutes: minutes}
		})
}

// deferReleaseCall has a pilot waiting for a release call for it again
// after the given minutes, or after five if none are given.
func (s *Sim) deferReleaseCall(ac *Aircraft, minutes int) {
	s.dropPendingContacts(ac.ADSBCallsign, PendingTransmissionReleaseRequest)
	ac.Instructions.Release.NextCall = s.State.SimTime.Add(time.Duration(util.Select(minutes > 0, minutes, 5)) * time.Minute)
}

// nextZuluTime returns the UTC time hhmm that is the soonest after now,
// allowing for one that has just passed.
func nextZuluTime(now Time, hhmm int) Time {
	t := now.Time().UTC()
	z := time.Date(t.Year(), t.Month(), t.Day(), hhmm/100, hhmm%100, 0, 0, time.UTC)
	if z.Before(t.Add(-time.Hour)) {
		z = z.Add(24 * time.Hour)
	} else if z.After(t.Add(23 * time.Hour)) {
		z = z.Add(-24 * time.Hour)
	}
	return NewSimTime(z)
}

// voidMissedReleases puts the uncontrolled departures holding short that
// can't be off by their void times back to wait for a new release. The void
// time withdraws the pilot's authority to depart (7110.65 4-3-4f), so they
// call for another. A pilot who wouldn't be airborne by then doesn't start
// the takeoff roll.
func (s *Sim) voidMissedReleases(depState *RunwayLaunchState, now Time) {
	for _, dep := range slices.Clone(depState.ReleasedIFR) {
		ac := s.Aircraft[dep.ADSBCallsign]
		if !ac.Instructions.Release.Uncontrolled || ac.Instructions.Release.VoidTime.IsZero() ||
			now.Add(dep.AirborneTime).Before(ac.Instructions.Release.VoidTime) {
			continue
		}
		s.withdrawRelease(ac)
		ac.Instructions.Release.MissedVoidTime = true
		ac.Instructions.Release.NextCall = now.Add(s.Rand.DurationRange(30*time.Second, 60*time.Second))
		s.lg.Infof("%s: not off by the void time", ac.ADSBCallsign)
	}
}

// withdrawRelease has a released departure that hasn't started its takeoff
// roll wait for its release again, at the front of the line. A pilot who
// hasn't left the frequency yet stays on it. It reports whether the
// departure was still on the ground to do so.
func (s *Sim) withdrawRelease(ac *Aircraft) bool {
	if !s.holdDeparture(ac) {
		return false
	}
	s.cancelFutureFrequencyChange(ac.ADSBCallsign)
	ac.Instructions.Release.Released = false
	ac.Instructions.Release.EarliestDeparture = Time{}
	ac.Instructions.Release.VoidTime = Time{}
	return true
}

// holdDeparture puts a departure that hasn't started its takeoff roll at the
// front of the held queue, taking it from the released queue if it is there.
// It reports whether the departure was still on the ground.
func (s *Sim) holdDeparture(ac *Aircraft) bool {
	depState := s.DepartureState[ac.DepartureAirport][ac.DepartureRunway]
	if depState == nil || !ac.WaitingForLaunch {
		return false
	}
	isAc := func(dep DepartureAircraft) bool { return dep.ADSBCallsign == ac.ADSBCallsign }
	if i := slices.IndexFunc(depState.ReleasedIFR, isAc); i >= 0 {
		depState.Held = slices.Insert(depState.Held, 0, depState.ReleasedIFR[i])
		depState.ReleasedIFR = slices.Delete(depState.ReleasedIFR, i, i+1)
		return true
	}
	return slices.ContainsFunc(depState.Held, isAc)
}
