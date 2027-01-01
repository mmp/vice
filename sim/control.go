// sim/control.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"log/slog"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// CommandOverride specifies whether a command logic override (STARS "OK" or
// ERAM "/OK", "/TT") was entered to bypass track ownership checks on a command.
type CommandOverride int

const (
	NoCommandOverride CommandOverride = iota
	WithCommandOverride
)

// TCWCanCommandAircraft returns true if the TCW can issue ATC commands to an aircraft
// (altitude, heading, speed, etc.). This is true if the TCW is privileged or controls
// the position whose frequency the aircraft is tuned to.
func (s *Sim) TCWCanCommandAircraft(tcw TCW, ac *Aircraft) bool {
	return s.PrivilegedTCWs[tcw] ||
		(ac != nil && s.State.TCWControlsPosition(tcw, ac.ControllerFrequency))
}

// TCWCanModifyTrack returns true if the TCW can act on the track as its owner:
// hand it off, recall a handoff, delete it, or reposition it. This is true if
// the TCW is privileged, owns the track, or controls the TrackingController
// position (consolidation-aware).
func (s *Sim) TCWCanModifyTrack(tcw TCW, fp *FlightPlan) bool {
	return s.PrivilegedTCWs[tcw] ||
		fp.OwningTCW == tcw ||
		s.State.TCWControlsPosition(tcw, fp.TrackingController)
}

// tcwHandedOutTrack returns true if the TCW controls the last local position
// to own a track that an external facility now owns.
func (s *Sim) tcwHandedOutTrack(tcw TCW, fp *FlightPlan) bool {
	return s.State.IsExternalController(fp.TrackingController) &&
		s.State.TCWControlsPosition(tcw, fp.LastLocalController)
}

// TCWCanPointOut returns true if the TCW can point out the track: it owns
// the track, or it handed the track out to the external facility that owns
// it now (STARS 6.12.1).
func (s *Sim) TCWCanPointOut(tcw TCW, fp *FlightPlan) bool {
	return s.TCWCanModifyTrack(tcw, fp) || s.tcwHandedOutTrack(tcw, fp)
}

// TCWCanModifyFlightPlan returns true if the TCW can modify flight plan
// fields such as the scratchpads and the assigned altitude: it owns the
// track, the track is pending to it, or it handed the track out to the
// external facility that owns it now (STARS 5.6.3).
func (s *Sim) TCWCanModifyFlightPlan(tcw TCW, fp *FlightPlan) bool {
	return s.TCWCanModifyTrack(tcw, fp) ||
		s.tcwHandedOutTrack(tcw, fp) ||
		s.State.TCWControlsPosition(tcw, fp.HandoffReceiver()) ||
		s.State.TCWControlsPosition(tcw, s.State.PendingInboundOwner(fp))
}

func (s *Sim) dispatchAircraftCommand(tcw TCW, callsign av.ADSBCallsign, check func(tcw TCW, ac *Aircraft) error,
	cmd func(tcw TCW, ac *Aircraft) speech.CommandIntent) (speech.CommandIntent, error) {
	s.lastControlCommandTime = time.Now()

	if ac, ok := s.Aircraft[callsign]; !ok {
		return nil, av.ErrNoAircraftForCallsign
	} else if _, ok := s.State.CurrentConsolidation[tcw]; !ok {
		return nil, ErrUnknownController
	} else {
		if check != nil {
			if err := check(tcw, ac); err != nil {
				return nil, err
			}
		}

		defer ac.commandsFrom(string(tcw), true)()
		preAc := *ac
		intent := cmd(tcw, ac)

		s.lg.Info("dispatch_command", slog.String("adsb_callsign", string(ac.ADSBCallsign)),
			slog.Any("prepost_aircraft", []Aircraft{preAc, *ac}),
			slog.Any("intent", intent))

		return intent, nil
	}
}

// dispatchControlledAircraftCommand dispatches a command to an aircraft if the
// TCW controls the position whose frequency the aircraft is tuned to.
func (s *Sim) dispatchControlledAircraftCommand(tcw TCW, callsign av.ADSBCallsign,
	cmd func(tcw TCW, ac *Aircraft) speech.CommandIntent) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign, s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			ac.LastInstructionTime = s.State.SimTime
			ac.LastInstructionFrequency = ac.ControllerFrequency
			return cmd(tcw, ac)
		})
}

// checkCanCommand returns an error unless the TCW can talk to the pilot:
// a pilot who has left the controller's frequency does not hear them.
func (s *Sim) checkCanCommand(tcw TCW, ac *Aircraft) error {
	if !s.TCWCanCommandAircraft(tcw, ac) {
		return av.ErrOtherControllerHasTrack
	}
	return nil
}

// Note that ac may be nil, but flight plan will not be!
func (s *Sim) dispatchFlightPlanCommand(tcw TCW, acid ACID, check func(tcw TCW, fp *FlightPlan, ac *Aircraft) error,
	cmd func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent) (speech.CommandIntent, error) {
	s.lastControlCommandTime = time.Now()

	fp, ac, _ := s.getFlightPlanForACID(acid)
	if fp == nil {
		return nil, ErrNoMatchingFlightPlan
	}
	// ac may or may not be nil; we'll pass it along if we have it

	if _, ok := s.State.CurrentConsolidation[tcw]; !ok {
		return nil, ErrUnknownController
	}

	if check != nil {
		if err := check(tcw, fp, ac); err != nil {
			return nil, err
		}
	}

	if ac != nil {
		defer ac.commandsFrom(string(tcw), true)()
	}
	preFp := *fp
	intent := cmd(tcw, fp, ac)

	s.lg.Info("dispatch_fp_command", slog.String("acid", string(fp.ACID)),
		slog.Any("prepost_fp", []FlightPlan{preFp, *fp}),
		slog.Any("intent", intent))

	return intent, nil
}

func (s *Sim) dispatchTrackedFlightPlanCommand(tcw TCW, acid ACID, check func(tcw TCW, fp *FlightPlan, ac *Aircraft) error,
	cmd func(tcw TCW, fp *FlightPlan, ac *Aircraft)) error {
	_, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			if !s.TCWCanModifyTrack(tcw, fp) {
				return av.ErrOtherControllerHasTrack
			}
			if check != nil {
				return check(tcw, fp, ac)
			}
			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			cmd(tcw, fp, ac)
			// No radio transmissions for these
			return nil
		})
	return err
}

func (s *Sim) DeleteAircraft(tcw TCW, callsign av.ADSBCallsign) error {
	_, err := s.dispatchAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) error { return nil },
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			s.eventStream.Post(Event{
				Type:        StatusMessageEvent,
				WrittenText: fmt.Sprintf("%s deleted %s", tcw, ac.ADSBCallsign),
			})

			s.deleteAircraft(ac, DeleteByController)

			return nil
		})
	return err
}

// DeleteReason is why an aircraft left the sim.
type DeleteReason int

const (
	DeleteLanded DeleteReason = iota
	DeleteAtWaypoint
	DeleteCulled // flew beyond the distance the sim follows aircraft to
	DeleteByController
	DeletePrespawn   // culled while the sim prespawned its traffic
	DeleteRateChange // a flight waiting to launch, dropped by a launch config change
)

func (r DeleteReason) String() string {
	switch r {
	case DeleteLanded:
		return "landed"
	case DeleteAtWaypoint:
		return "deleted at waypoint"
	case DeleteCulled:
		return "culled"
	case DeleteByController:
		return "deleted by controller"
	case DeletePrespawn:
		return "culled in prespawn"
	case DeleteRateChange:
		return "dropped by rate change"
	default:
		return "(unhandled delete reason)"
	}
}

// losesTarget reports whether the aircraft left the sim on its own, so that
// the tracker stops receiving its reports.
func (r DeleteReason) losesTarget() bool {
	return r == DeleteLanded || r == DeleteAtWaypoint || r == DeleteCulled
}

func (s *Sim) deleteAircraft(ac *Aircraft, reason DeleteReason) {
	if ac.trace != nil {
		if err := ac.trace.End(reason.String(), s.State.SimTime.Time()); err != nil {
			s.lg.Errorf("%s: trace: %v", ac.ADSBCallsign, err)
		}
	}
	if reason == DeleteLanded {
		s.queueGroundIFRCancellation(ac)
	}
	s.clearAircraftSTTCommands(ac.ADSBCallsign)
	delete(s.Aircraft, ac.ADSBCallsign)
	delete(s.DeferredContacts, ac.ADSBCallsign)

	s.removeQueued(ac.ADSBCallsign, s.queuedFor(ac.ADSBCallsign))
	s.cancelFutureFieldCheck(ac.ADSBCallsign)
	s.stopLookingForTraffic(ac.ADSBCallsign)

	s.STARSComputer.HoldForRelease = slices.DeleteFunc(s.STARSComputer.HoldForRelease,
		func(a *Aircraft) bool { return ac.ADSBCallsign == a.ADSBCallsign })

	// Clean up pattern state
	for _, ps := range s.PatternState {
		ps.Aircraft = slices.DeleteFunc(ps.Aircraft, func(pa PatternAircraft) bool {
			return pa.ADSBCallsign == ac.ADSBCallsign
		})
	}
	for _, hs := range s.HoldingStacks {
		hs.Aircraft = slices.DeleteFunc(hs.Aircraft, func(h HeldArrival) bool {
			return h.Callsign == ac.ADSBCallsign
		})
	}

	fp := ac.FlightPlan
	if fp == nil {
		fp = s.STARSComputer.takeFlightPlanByACID(ACID(ac.ADSBCallsign))
	}
	if fp != nil {
		delete(s.DeferredOnCourse, fp.ACID)
		switch {
		case ac.IsAssociated() && reason.losesTarget() && s.tracksCoast(fp):
			// A pending automatic handoff still completes.
			fp.Coast = &TrackCoast{Start: s.State.SimTime, LastReport: ac.GetRadarTrack(s.State.SimTime)}
			s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, fp)
		case fp.Suspended && reason != DeleteByController:
			// A suspended flight plan is not eligible for automatic
			// deletion (STARS 2.15.2), whether or not it has a track.
			s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, fp)
		default:
			delete(s.Handoffs, fp.ACID)
			s.deleteFlightPlan(fp)
		}
	}

	s.lg.Info("deleted aircraft", slog.String("adsb_callsign", string(ac.ADSBCallsign)))
}

func (s *Sim) DeleteAllAircraft(tcw TCW) error {
	// In order, since deleting returns list indices and strip CIDs to
	// the lists they are handed out from.
	for ac := range util.SortedMapValues(s.Aircraft) {
		// Only delete airborne aircraft; leave all of the ones at the
		// gate, etc., so we don't have a bubble of no departures for a
		// long time while the departure queues refill.
		if ac.IsAirborne() {
			s.deleteAircraft(ac, DeleteByController)
		}
	}

	// Also clean up aircraft in HFR departure queues
	s.clearDepartureQueues()
	// and the arrivals and overflights waiting at their spawn points.
	s.discardReadyInbounds(DeleteByController, func(string, *Aircraft) bool { return true })
	// and the flight plans of aircraft that already left: those of coasting
	// tracks and suspended flights.
	s.STARSComputer.FlightPlans = slices.DeleteFunc(s.STARSComputer.FlightPlans, func(fp *FlightPlan) bool {
		del := fp.Coast != nil || fp.Suspended
		if del {
			s.deleteFlightPlan(fp)
		}
		return del
	})

	s.publish()
	return nil
}

func (s *Sim) clearDepartureQueues() {
	// Clear HFR (Hold For Release) departure queues to remove aircraft that are held for release
	for _, runways := range util.SortedMap(s.DepartureState) {
		for _, depState := range util.SortedMap(runways) {
			// Delete aircraft from the Held queue (HFR)
			for _, dep := range depState.Held {
				if ac, ok := s.Aircraft[dep.ADSBCallsign]; ok {
					s.deleteAircraft(ac, DeleteByController)
				}
			}

			// Clear the HFR queue
			depState.Held = nil
		}
	}
}

func (s *Sim) ShouldTriggerPilotMixUp(callsign av.ADSBCallsign) bool {
	// If pilot errors are disabled (interval == 0), never trigger mix-ups
	if s.PilotErrorInterval == 0 {
		return false
	}

	// Check if enough time has passed since the last pilot error globally
	if s.State.SimTime.Sub(s.LastPilotError) <= s.PilotErrorInterval {
		return false
	}

	// Check if we've recently communicated with this specific aircraft
	if ac, ok := s.Aircraft[callsign]; ok {
		// Don't trigger mix-up if we just communicated with this pilot
		if !ac.LastRadioTransmission.IsZero() && s.State.SimTime.Sub(ac.LastRadioTransmission) < 20*time.Second {
			return false
		}
	}

	// Update the last error time and trigger the mix-up
	s.LastPilotError = s.State.SimTime
	return true
}

// PilotMixUp is called standalone (not as part of a command batch) so it posts its own event.
// Returns the spoken text for TTS synthesis.
func (s *Sim) PilotMixUp(tcw TCW, callsign av.ADSBCallsign) (string, error) {
	intent, err := s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.PilotMixUp()
		})
	if err == nil && intent != nil {
		spokenText := s.renderAndPostReadback(callsign, tcw, []speech.CommandIntent{intent})
		s.publish()
		return spokenText, nil
	}
	return "", err
}
