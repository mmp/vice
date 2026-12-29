// sim/handoff.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"log/slog"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

func (s *Sim) RepositionTrack(tcw TCW, acid ACID, callsign av.ADSBCallsign, p math.Point2LL, override CommandOverride) error {
	s.lastControlCommandTime = time.Now()

	// If associating with an active track, validate the target aircraft
	// BEFORE taking the flight plan from its source. This prevents orphaning
	// the flight plan if the target is invalid.
	var targetAC *Aircraft
	if callsign != "" {
		ac, ok := s.Aircraft[callsign]
		if !ok {
			return ErrNoMatchingFlight
		}
		if ac.IsAssociated() {
			return ErrTrackIsActive
		}
		targetAC = ac
	}

	// Find the corresponding flight plan.
	var fp *FlightPlan
	// First look for the referenced flight plan in associated aircraft.
	for _, ac := range s.Aircraft {
		if ac.IsAssociated() && ac.FlightPlan.ACID == acid {
			if override == NoCommandOverride && !s.TCWCanModifyTrack(tcw, ac.FlightPlan) {
				return av.ErrOtherControllerHasTrack
			} else if ac.FlightPlan.HandoffController != "" {
				return ErrTrackIsBeingHandedOff
			} else {
				fp = ac.DisassociateFlightPlan()
				break
			}
		}
	}
	if fp == nil {
		// Try unsupported DBs and coasting tracks if we didn't find it there.
		for i, sfp := range s.STARSComputer.FlightPlans {
			if (!sfp.Location.IsZero() || sfp.IsCoasting()) && sfp.ACID == acid {
				if override == NoCommandOverride && !s.TCWCanModifyTrack(tcw, sfp) {
					return av.ErrOtherControllerHasTrack
				} else if sfp.HandoffController != "" {
					return ErrTrackIsBeingHandedOff
				} else {
					fp = sfp
					s.STARSComputer.FlightPlans = slices.Delete(s.STARSComputer.FlightPlans, i, i+1)
					break
				}
			}
		}
	}
	if fp == nil {
		return ErrNoMatchingFlightPlan
	}
	fp.Location = math.Point2LL{}
	// The controller places the flight, so it no longer coasts or awaits
	// its coast termination.
	fp.Coast = nil
	fp.DeleteTime = Time{}

	// These are cleared when a track is repositioned.
	if fp.Rules == av.FlightRulesIFR {
		fp.DisableMSAW = false
		fp.DisableCA = false
		// TODO: clear CA inhibit pair
	}

	if targetAC != nil { // Associating it with an active track
		s.associateFlightPlan(targetAC, fp)
		if s.State.IsLocalController(fp.TrackingController) {
			fp.LastLocalController = fp.TrackingController
		}

		s.eventStream.Post(Event{
			Type: FlightPlanAssociatedEvent,
			ACID: fp.ACID,
		})
	} else { // Creating / moving an unsupported DB.
		fp.Location = p
		if fp.OwningTCW == "" {
			fp.OwningTCW = tcw
		}
		s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, fp)
	}
	s.publish()
	return nil
}

func (s *Sim) HandoffTrack(tcw TCW, acid ACID, toTCP TCP, override CommandOverride) error {
	if _, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			if override == NoCommandOverride && !s.TCWCanModifyTrack(tcw, fp) {
				return av.ErrOtherControllerHasTrack
			}
			// Resolve the target TCP - it may be consolidated to another controller
			resolvedTCP := s.State.ResolveController(toTCP)
			if _, ok := s.State.Controllers[resolvedTCP]; !ok {
				return av.ErrNoController
			} else if resolvedTCP == s.State.ResolveController(fp.TrackingController) ||
				toTCP == fp.TrackingController ||
				(override == NoCommandOverride && s.State.TCWControlsPosition(tcw, toTCP)) ||
				(override == WithCommandOverride && s.State.TCWControlsPosition(fp.OwningTCW, toTCP)) {
				// Can't handoff to a position that already owns the track
				return av.ErrInvalidController
			} else if ac != nil {
				// Disallow handoff if there's a beacon code mismatch.
				squawkingSPC, _ := ac.Squawk.IsSPC()
				if ac.Squawk != ac.FlightPlan.AssignedSquawk && !squawkingSPC {
					return ErrBeaconMismatch
				}
			}

			// Can't hand off a local flight plan to an external facility.
			toCtrl := s.State.Controllers[resolvedTCP]
			if toCtrl.IsExternal() &&
				(fp.PlanType == LocalNonEnroute || fp.PlanType == RemoteNonEnroute) {
				return ErrIllegalTrackLocalFP
			}

			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			// Pass the original toTCP so HandoffTrackController records the actual target position
			s.handoffTrack(fp, toTCP)
			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Sim) handoffTrack(fp *FlightPlan, toTCP TCP) {
	s.eventStream.Post(Event{
		Type:           OfferedHandoffEvent,
		ACID:           fp.ACID,
		FromController: fp.TrackingController,
		ToController:   toTCP,
	})

	s.handOffFlightStrip(fp, toTCP)
	fp.HandoffController = toTCP

	// Resolve the target TCP - it may be consolidated to another controller
	resolvedTCP := s.State.ResolveController(toTCP)
	if _, ok := s.State.Controllers[resolvedTCP]; !ok {
		s.lg.Errorf("Unable to handoff %s: to controller %q (resolved: %q) not found", fp.ACID, toTCP, resolvedTCP)
	}

	// Add them to the auto-accept map even if the target controller is
	// currently signed in; this way, if they sign off in the interim, we
	// still end up accepting it automatically.
	s.Handoffs[fp.ACID] = Handoff{
		AutoAcceptTime: s.State.SimTime.Add(s.Rand.DurationRange(4*time.Second, 14*time.Second)),
	}
	// A departure handed between two virtual controllers will likely never
	// talk to a human, so send it on course, mainly so it climbs to cruise.
	resolvedFrom := s.State.ResolveController(fp.TrackingController)
	if s.isVirtualController(resolvedFrom) && s.isVirtualController(resolvedTCP) {
		if callsign, ok := s.callsignForACID(fp.ACID); ok {
			if s.Aircraft[callsign].goesOnCourseForVirtual() {
				s.enqueueDepartOnCourse(callsign)
			}
		} else if fp.TypeOfFlight == av.FlightTypeDeparture {
			// The handoff came before the track associated (departures tag
			// up a few seconds after leaving the surface tracking filter);
			// send it on course when it does.
			if s.DeferredOnCourse == nil {
				s.DeferredOnCourse = make(map[ACID]bool)
			}
			s.DeferredOnCourse[fp.ACID] = true
		}
	}
}

func (s *Sim) ContactTrackingController(tcw TCW, acid ACID, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, sfp *FlightPlan, ac *Aircraft) error {
			if ac == nil {
				return av.ErrNoAircraftForCallsign
			}
			if !s.TCWCanCommandAircraft(tcw, ac) {
				return av.ErrOtherControllerHasTrack
			}
			return nil
		},
		func(tcw TCW, sfp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			return s.contactController(tcw, ac, sfp.TrackingController, delayReduction)
		})
}

// contactDestination is where "frequency change approved" sends the pilot.
type contactDestination int

const (
	toTrackingController contactDestination = iota
	toTower
	toAdvisory
)

// frequencyChangeTo returns where FC sends the pilot: to the controller
// tracking the aircraft, unless the controller the pilot is talking to
// still has the track of an aircraft that is landing. Then the pilot goes
// to the airport's frequency: the advisory frequency where no tower
// operates, or the tower once cleared for an approach. STT also sometimes
// gives FC for a garbled "contact tower".
func (s *Sim) frequencyChangeTo(ac *Aircraft) contactDestination {
	switch {
	case s.trackHandedOff(ac):
		return toTrackingController
	case s.landingWithoutTower(ac):
		return toAdvisory
	case ac.Nav.Approach.Cleared:
		return toTower
	default:
		return toTrackingController
	}
}

// ChangeFrequency sends the pilot to the next frequency: the advisory
// frequency for a departure holding short at an airport without an operating
// tower, and otherwise as frequencyChangeTo says.
func (s *Sim) ChangeFrequency(tcw TCW, callsign av.ADSBCallsign, delayReduction time.Duration) (speech.CommandIntent, error) {
	if ac, ok := s.Aircraft[callsign]; ok {
		if ac.holdingShortWithoutTower() {
			return s.dispatchControlledAircraftCommand(tcw, callsign,
				func(tcw TCW, ac *Aircraft) speech.CommandIntent {
					// The pilot comes back on their own to call for a
					// release or to check in after takeoff.
					s.cancelFutureFrequencyChange(callsign)
					s.leaveFrequency(ac, delayReduction)
					return speech.ContactIntent{Type: speech.ContactAdvisory}
				})
		}
		switch s.frequencyChangeTo(ac) {
		case toAdvisory:
			return s.dispatchControlledAircraftCommand(tcw, callsign,
				func(tcw TCW, ac *Aircraft) speech.CommandIntent {
					return s.changeToAdvisory(ac, delayReduction)
				})
		case toTower:
			return s.ContactTower(tcw, callsign, av.Frequency(0), delayReduction)
		}
	}
	return s.ContactTrackingController(tcw, ACID(callsign), delayReduction)
}

// trackHandedOff reports whether ac's track is owned by a controller other
// than the one ac is talking to. TCWCanModifyTrack doesn't answer this: it
// is true of every track for a privileged TCW, including an instructor
// working traffic who has handed this one off.
func (s *Sim) trackHandedOff(ac *Aircraft) bool {
	return ac.IsAssociated() && ac.FlightPlan.TrackingController != "" &&
		s.tcwForPosition(ac.FlightPlan.TrackingController) != s.tcwForPosition(ac.ControllerFrequency)
}

// ContactController sends the aircraft to toTCP's frequency. It needs no
// track, so a controller can redirect a VFR that called for flight following
// before anyone tracks it.
func (s *Sim) ContactController(tcw TCW, callsign av.ADSBCallsign, toTCP TCP, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return s.contactController(tcw, ac, toTCP, delayReduction)
		})
}

func (s *Sim) contactController(tcw TCW, ac *Aircraft, toTCP TCP, delayReduction time.Duration) speech.CommandIntent {
	// toTCP may be a position consolidated to the controller's TCW, so
	// don't compare it to the primary position alone.
	if s.State.TCWControlsPosition(tcw, toTCP) {
		return speech.MakeUnableIntent("Unable, we are already on your frequency")
	}
	fromTCP := s.State.PrimaryPositionForTCW(tcw)

	// Immediately respond to the current controller that we're
	// changing frequency.
	var intent speech.ContactIntent
	if octrl, ok := s.State.Controllers[toTCP]; ok {
		intent = speech.ContactIntent{
			Type:         speech.ContactController,
			ToController: octrl,
			Frequency:    octrl.Frequency,
			IsDeparture:  ac.Phase() == nav.PhaseDeparture,
		}
	} else {
		intent = speech.ContactIntent{
			Type: speech.ContactGoodbye,
		}
	}

	// The strip goes along with the aircraft unless the controller has
	// already pushed it somewhere.
	if fp := s.aircraftFlightPlan(ac); fp != nil && s.State.TCWControlsPosition(tcw, fp.StripOwner) {
		fp.StripOwner = toTCP
	}

	// A departure or overflight is done with the human controllers once
	// one sends it to a virtual controller; an arrival's trace runs until
	// it lands.
	if ac.trace != nil && ac.Phase() != nav.PhaseArrival && s.isVirtualController(toTCP) {
		if err := ac.trace.HandOff(string(toTCP), s.State.SimTime.Time()); err != nil {
			s.lg.Errorf("%s: trace: %v", ac.ADSBCallsign, err)
		}
	}

	// Cancel any in-progress frequency switch and take away the
	// current controller's ability to issue control commands.
	s.cancelFutureFrequencyChange(ac.ADSBCallsign)
	s.setControllerFrequency(ac, "")

	// A human explicitly directing the pilot supersedes any virtual
	// controller deferred contact chain.
	delete(s.DeferredContacts, ac.ADSBCallsign)

	s.enqueueControllerContact(ac, toTCP, ControlPosition(fromTCP), delayReduction)

	return intent
}

func (s *Sim) AcceptHandoff(tcw TCW, acid ACID, override CommandOverride) error {
	callerCtrl := s.State.Controllers[s.State.PrimaryPositionForTCW(tcw)]
	isERAM := callerCtrl != nil && callerCtrl.ERAMFacility

	if _, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			if fp.RedirectedHandoff.RedirectedTo != "" {
				// Once redirected, the handoff can only be accepted (or
				// recalled) via the redirected handoff path.
				return av.ErrNotBeingHandedOffToMe
			}
			// Check if the caller's TCW controls the HandoffTrackController TCP (consolidation-aware)
			if s.State.TCWControlsPosition(tcw, fp.HandoffController) {
				return nil
			}
			if _, ok := s.findInboundPointOut(fp, tcw); ok {
				// Point out where the recipient decided to take it as a handoff instead.
				return nil
			}
			if s.State.TCWControlsPosition(tcw, s.State.PendingInboundOwner(fp)) {
				// 5.1.4 Take control of interfacility track
				return nil
			}
			if override == WithCommandOverride && (fp.HandoffController != "" || s.State.PendingInboundOwner(fp) != "") {
				if isERAM && s.State.TCWControlsPosition(tcw, fp.TrackingController) {
					// In ERAM, /OK accepts a handoff for the entering sector;
					// the current owner cannot accept its own track.
					return av.ErrNotBeingHandedOffToMe
				}
				return nil
			}
			return av.ErrNotBeingHandedOffToMe
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			// The new tracking controller should be the HandoffTrackController (the target TCP),
			// not the acceptor's primary TCP. This preserves correct ownership when accepting
			// handoffs to consolidated secondary positions. In ERAM, a sector other than the
			// designated receiver accepting with /OK takes the handoff itself (Table 5-4, K-dd).
			newTrackingController := fp.HandoffController
			takingControl := false
			if po, ok := s.findInboundPointOut(fp, tcw); ok {
				// Point out accepted as handoff - use the point-out target
				newTrackingController = po.ToController
			} else if isERAM && override == WithCommandOverride &&
				!s.State.TCWControlsPosition(tcw, fp.HandoffController) &&
				!s.State.TCWControlsPosition(tcw, s.State.PendingInboundOwner(fp)) {
				newTrackingController = s.State.PrimaryPositionForTCW(tcw)
				if fp.HandoffController == "" {
					takingControl = true
				}
				s.handOffFlightStrip(fp, TCP(newTrackingController))
			} else if newTrackingController == "" {
				newTrackingController = s.State.PendingInboundOwner(fp)
				takingControl = true
				// No handoff was offered, so the strip did not move with one.
				s.handOffFlightStrip(fp, TCP(newTrackingController))
			}

			s.eventStream.Post(Event{
				Type:            AcceptedHandoffEvent,
				ACID:            fp.ACID,
				FromController:  fp.TrackingController,
				ToController:    newTrackingController,
				HandoffOverride: isERAM && override == WithCommandOverride,
			})

			previousTrackingController := fp.TrackingController

			delete(s.Handoffs, fp.ACID)
			fp.HandoffController = ""
			fp.HandoffWasAutomatic = false
			fp.TrackingController = newTrackingController
			if s.State.IsLocalController(newTrackingController) {
				fp.LastLocalController = newTrackingController
			}
			if s.State.TCWControlsPosition(tcw, newTrackingController) {
				fp.OwningTCW = tcw // The accepting TCW owns the track
			} else {
				// Force-accepted via command logic override: ownership goes to the designated receiver.
				fp.OwningTCW = s.tcwForPosition(newTrackingController)
			}

			// Clean up if a point out was accepted as a handoff
			fp.PointOuts = nil

			if ac != nil {
				haveTransferComms := slices.ContainsFunc(ac.Nav.Waypoints,
					func(wp av.Waypoint) bool { return wp.HasTransferCommsAction() })
				if !haveTransferComms && s.isVirtualController(previousTrackingController) {
					handoffAhead := ac.Nav.Waypoints.HasHumanHandoff() || len(ac.Nav.Waypoints.HandoffControllers()) > 0
					if takingControl && handoffAhead {
						// The external facility still sends the pilot over
						// where it would have handed off the track.
						ac.CallOwnerAtHandoff = true
					} else {
						// For a handoff from a virtual controller, transfer
						// comms only if the pilot is on the virtual's
						// frequency; otherwise defer until they arrive.
						s.virtualControllerTransferComms(ac, TCP(previousTrackingController), TCP(newTrackingController))
					}
				}
			}
			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

// withdrawHandoff withdraws the handoff offered for the flight plan.
func (s *Sim) withdrawHandoff(fp *FlightPlan) {
	delete(s.Handoffs, fp.ACID)
	fp.HandoffController = ""
	fp.RedirectedHandoff = RedirectedHandoff{}
}

func (s *Sim) CancelHandoff(tcw TCW, acid ACID) error {
	if err := s.dispatchTrackedFlightPlanCommand(tcw, acid, nil,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) {
			// Recalling an *automatic* handoff makes the track ineligible for further auto-handoff
			// (STARS 5.1.17, p. 5-33).
			if fp.HandoffWasAutomatic {
				fp.AutoHandoffInhibited = true
				fp.HandoffWasAutomatic = false
			}
			s.withdrawHandoff(fp)
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Sim) RedirectHandoff(tcw TCW, acid ACID, controller TCP, override CommandOverride) error {
	if _, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			primaryTCP := s.State.PrimaryPositionForTCW(tcw)
			if fp.HandoffController == "" {
				return av.ErrNotBeingHandedOffToMe
			} else if override == NoCommandOverride && !s.State.TCWControlsPosition(tcw, fp.HandoffReceiver()) {
				return av.ErrNotBeingHandedOffToMe
			} else if octrl, ok := s.State.Controllers[controller]; !ok {
				return av.ErrNoController
			} else if toTCP := TCP(octrl.PositionId()); toTCP == fp.TrackingController ||
				toTCP == fp.HandoffReceiver() ||
				(override == NoCommandOverride && s.State.TCWControlsPosition(tcw, toTCP)) ||
				(override == WithCommandOverride && s.State.TCWControlsPosition(s.tcwForPosition(fp.HandoffReceiver()), toTCP)) {
				// Can't redirect to the current receiver or the controller who initiated the handoff
				return av.ErrInvalidController
			} else if ctrl, ok := s.State.Controllers[primaryTCP]; !ok {
				return ErrUnknownController
			} else if octrl.FacilityIdentifier != ctrl.FacilityIdentifier {
				// Can't redirect to an interfacility position
				return av.ErrInvalidFacility
			} else if ac == nil || ac.IsUnassociated() {
				return ErrTrackIsNotActive
			}
			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			octrl := s.State.Controllers[controller]
			rh := &fp.RedirectedHandoff
			rh.OriginalOwner = fp.TrackingController
			redirector := fp.HandoffReceiver()
			if rh.ShouldFallbackToHandoff(redirector, TCP(octrl.PositionId())) {
				fp.HandoffController = rh.Redirector[0]
				*rh = RedirectedHandoff{}
			} else {
				rh.AddRedirector(redirector)
				rh.RedirectedTo = TCP(octrl.PositionId())
			}

			s.updateHandoffAutoAccept(fp)
			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Sim) updateHandoffAutoAccept(fp *FlightPlan) {
	if s.isVirtualController(fp.HandoffReceiver()) {
		// A virtual controller accepts the handoff after a short delay.
		s.Handoffs[fp.ACID] = Handoff{
			AutoAcceptTime: s.State.SimTime.Add(s.Rand.DurationRange(4*time.Second, 14*time.Second)),
		}
	} else {
		delete(s.Handoffs, fp.ACID)
	}
}

func (s *Sim) AcceptRedirectedHandoff(tcw TCW, acid ACID, override CommandOverride) error {
	if _, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			rh := &fp.RedirectedHandoff
			if rh.RedirectedTo == "" {
				return av.ErrNotBeingHandedOffToMe
			}
			if override == NoCommandOverride && !s.State.TCWControlsPosition(tcw, rh.RedirectedTo) &&
				!s.State.TCWControlsPosition(tcw, rh.GetLastRedirector()) {
				return av.ErrNotBeingHandedOffToMe
			}
			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			rh := &fp.RedirectedHandoff
			if s.State.TCWControlsPosition(tcw, rh.RedirectedTo) { // Accept
				s.acceptRedirectedHandoff(fp, ac, tcw)
			} else if s.State.TCWControlsPosition(tcw, rh.GetLastRedirector()) { // Recall (only the last redirector is able to recall)
				if len(rh.Redirector) > 1 { // Multiple redirected handoff, recall & still show "RD"
					rh.RedirectedTo = rh.Redirector[len(rh.Redirector)-1]
				} else { // One redirect took place, clear the RD and show it as a normal handoff
					fp.HandoffController = rh.Redirector[len(rh.Redirector)-1]
					*rh = RedirectedHandoff{}
				}
				s.updateHandoffAutoAccept(fp)
			} else if override == WithCommandOverride {
				// 5.1.10 Force-accept redirected handoff to designated receiver
				s.acceptRedirectedHandoff(fp, ac, s.tcwForPosition(rh.RedirectedTo))
			}

			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

// acceptRedirectedHandoff updates the flight plan for an accepted redirected
// handoff, whether accepted by a human controller or automatically by a
// virtual one. owningTCW is the TCW that takes ownership of the track. Comms
// follow the original handoff: if a virtual controller is talking to the
// aircraft, it sends it to the controller the handoff was first offered to,
// who can then pass it along to the accepting controller with an FC.
func (s *Sim) acceptRedirectedHandoff(fp *FlightPlan, ac *Aircraft, owningTCW TCW) {
	rh := &fp.RedirectedHandoff

	// Events are encoded for the RPC reply after the sim lock has been
	// released, so the slices in them must not alias live sim state.
	s.eventStream.Post(Event{
		Type:           AcceptedRedirectedHandoffEvent,
		FromController: rh.OriginalOwner,
		ToController:   rh.RedirectedTo,
		Redirectors:    slices.Clone(rh.Redirector),
		ACID:           fp.ACID,
	})

	previousTrackingController := fp.TrackingController
	offeredToController := fp.HandoffController

	delete(s.Handoffs, fp.ACID)
	fp.HandoffController = ""
	fp.HandoffWasAutomatic = false
	fp.TrackingController = rh.RedirectedTo
	if s.State.IsLocalController(rh.RedirectedTo) {
		fp.LastLocalController = rh.RedirectedTo
	}
	fp.OwningTCW = owningTCW
	fp.PointOuts = nil
	*rh = RedirectedHandoff{}

	if ac != nil {
		haveTransferComms := slices.ContainsFunc(ac.Nav.Waypoints,
			func(wp av.Waypoint) bool { return wp.HasTransferCommsAction() })
		if !haveTransferComms && s.isVirtualController(previousTrackingController) && offeredToController != "" {
			s.virtualControllerTransferComms(ac, previousTrackingController, offeredToController)
		}
	}
}

func (s *Sim) ForceQL(tcw TCW, acid ACID, controller TCP) error {
	if _, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			if _, ok := s.State.Controllers[controller]; !ok {
				return av.ErrNoController
			}
			// Per 6.12.6: force QL to the owning TCW's display requires
			// that the entering TCW owns the flight and ForceQLToSelf is adapted.
			if s.State.TCWControlsPosition(fp.OwningTCW, ControlPosition(controller)) {
				if !s.State.FacilityAdaptation.Datablocks.ForceQLToSelf || fp.OwningTCW != tcw {
					return ErrIllegalPosition
				}
			}
			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			octrl := s.State.Controllers[controller]
			s.eventStream.Post(Event{
				Type:           ForceQLEvent,
				FromController: s.State.PrimaryPositionForTCW(tcw),
				ToController:   TCP(octrl.PositionId()),
				ACID:           acid,
			})

			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Sim) PointOut(fromTCW TCW, acid ACID, toTCP TCP) error {
	if _, err := s.dispatchFlightPlanCommand(fromTCW, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			if !s.TCWCanPointOut(tcw, fp) {
				return av.ErrOtherControllerHasTrack
			} else if octrl, ok := s.State.Controllers[toTCP]; !ok {
				return av.ErrNoController
			} else if octrl.IsExternal() && (fp.PlanType == LocalNonEnroute || fp.PlanType == RemoteNonEnroute) {
				// Can't point out a local flight plan to an external facility.
				return ErrIllegalTrackLocalFP
			} else if s.State.TCWControlsPosition(fromTCW, toTCP) {
				// Can't point out to ourself (including consolidated positions)
				return av.ErrInvalidController
			} else if fp.HandoffController != "" {
				// Can't point out if it's being handed off
				return ErrTrackIsBeingHandedOff
			}
			// STARS (per 6.12.1 / 6.12.7) rejects any PO initiation while a
			// track already has an active PO. ERAM permits concurrent POs.
			fromCtrl := s.State.Controllers[s.State.PrimaryPositionForTCW(fromTCW)]
			if fromCtrl != nil && !fromCtrl.ERAMFacility && len(fp.PointOuts) > 0 {
				return ErrTrackHasActivePointOut
			}
			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			fromTCP := s.State.PrimaryPositionForTCW(fromTCW)
			ctrl := s.State.Controllers[fromTCP]
			octrl := s.State.Controllers[toTCP]
			s.pointOut(fp, ctrl, octrl)
			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Sim) pointOut(fp *FlightPlan, from *av.Controller, to *av.Controller) {
	// Don't have duplicate entries in the PointOut slice for a repeated p/o.
	if !slices.ContainsFunc(fp.PointOuts, func(po PointOut) bool {
		return po.FromController == from.PositionId() && po.ToController == to.PositionId()
	}) {
		fp.PointOuts = append(fp.PointOuts, PointOut{
			FromController: from.PositionId(),
			ToController:   to.PositionId(),
			AcceptTime:     s.State.SimTime.Add(s.Rand.DurationRange(4*time.Second, 14*time.Second)),
		})
	}
}

// findInboundPointOut returns the first pending PointOut whose ToController is
// controlled by tcw (an inbound point out the caller can act on).
func (s *Sim) findInboundPointOut(fp *FlightPlan, tcw TCW) (PointOut, bool) {
	for _, po := range fp.PointOuts {
		if s.State.TCWControlsPosition(tcw, po.ToController) {
			return po, true
		}
	}
	return PointOut{}, false
}

// AcknowledgePointOut acknowledges the flight's point outs to tcw from the
// position from, or all of its point outs to tcw if from is empty.
func (s *Sim) AcknowledgePointOut(tcw TCW, acid ACID, from ControlPosition) error {
	acknowledged := func(po PointOut) bool {
		return s.State.TCWControlsPosition(tcw, po.ToController) && (from == "" || po.FromController == from)
	}

	if _, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			if !slices.ContainsFunc(fp.PointOuts, acknowledged) {
				return av.ErrNotPointedOutToMe
			}
			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			for _, po := range util.FilterSlice(fp.PointOuts, acknowledged) {
				// As with auto accepts, "to" and "from" are swapped in
				// the event since they are w.r.t. the original point out.
				s.eventStream.Post(Event{
					Type:           AcknowledgedPointOutEvent,
					FromController: po.ToController,
					ToController:   po.FromController,
					ACID:           acid,
				})
				fp.AddPointOutHistory(po.ToController)
			}

			fp.PointOuts = slices.DeleteFunc(fp.PointOuts, acknowledged)

			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Sim) RecallPointOut(tcw TCW, acid ACID) error {
	fromTCW := func(po PointOut) bool { return s.State.TCWControlsPosition(tcw, po.FromController) }

	if _, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			if !slices.ContainsFunc(fp.PointOuts, fromTCW) {
				return av.ErrNotPointedOutByMe
			}
			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			fp.PointOuts = slices.DeleteFunc(fp.PointOuts, fromTCW)
			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Sim) RejectPointOut(tcw TCW, acid ACID) error {
	toTCW := func(po PointOut) bool { return s.State.TCWControlsPosition(tcw, po.ToController) }

	if _, err := s.dispatchFlightPlanCommand(tcw, acid,
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) error {
			if !slices.ContainsFunc(fp.PointOuts, toTCW) {
				return av.ErrNotPointedOutToMe
			}
			return nil
		},
		func(tcw TCW, fp *FlightPlan, ac *Aircraft) speech.CommandIntent {
			for _, po := range util.FilterSlice(fp.PointOuts, toTCW) {
				// As with auto accepts, "to" and "from" are swapped in
				// the event since they are w.r.t. the original point out.
				s.eventStream.Post(Event{
					Type:           RejectedPointOutEvent,
					FromController: po.ToController,
					ToController:   po.FromController,
					ACID:           acid,
				})
			}

			fp.PointOuts = slices.DeleteFunc(fp.PointOuts, toTCW)

			return nil
		}); err != nil {
		return err
	}
	s.publish()
	return nil
}

type Handoff struct {
	AutoAcceptTime    Time
	ReceivingFacility string // only for auto accept
}

type PointOut struct {
	FromController ControlPosition
	ToController   ControlPosition
	AcceptTime     Time
}

type RedirectedHandoff struct {
	OriginalOwner ControlPosition   // Controller position
	Redirector    []ControlPosition // Redirecting controllers
	RedirectedTo  ControlPosition
}

// HandoffReceiver returns the position that a handoff in progress goes to,
// after any redirection, or "" if there is no handoff.
func (fp *FlightPlan) HandoffReceiver() ControlPosition {
	if fp.RedirectedHandoff.RedirectedTo != "" {
		return fp.RedirectedHandoff.RedirectedTo
	}
	return fp.HandoffController
}

func (rd *RedirectedHandoff) GetLastRedirector() ControlPosition {
	if length := len(rd.Redirector); length > 0 {
		return rd.Redirector[length-1]
	} else {
		return ""
	}
}

func (rd *RedirectedHandoff) ShowRDIndicator(pos ControlPosition, RDIndicatorEnd, simTime Time) bool {
	// Show "RD" to the redirect target, last redirector until the RD is accepted.
	// Show "RD" to the original owner up to 30 seconds after the RD is accepted.
	return pos != "" && (rd.RedirectedTo == pos || rd.GetLastRedirector() == pos ||
		rd.OriginalOwner == pos || RDIndicatorEnd.After(simTime))
}

func (rd *RedirectedHandoff) ShouldFallbackToHandoff(ctrl, octrl ControlPosition) bool {
	// True if the 2nd redirector redirects back to the 1st redirector
	return (len(rd.Redirector) == 1 || ((len(rd.Redirector) > 1) && rd.Redirector[1] == ctrl)) && octrl == rd.Redirector[0]
}

func (rd *RedirectedHandoff) AddRedirector(pos ControlPosition) {
	if len(rd.Redirector) == 0 || rd.Redirector[len(rd.Redirector)-1] != pos {
		// Don't append the same controller multiple times
		// (the case in which the last redirector recalls and then redirects again)
		rd.Redirector = append(rd.Redirector, pos)
	}
}

// FutureOnCourse represents a departure that will be instructed to proceed
// on its filed route at a future time after the initial climbout delay.
type FutureOnCourse struct {
	ADSBCallsign av.ADSBCallsign
	Time         Time
}

func (s *Sim) enqueueDepartOnCourse(callsign av.ADSBCallsign) {
	wait := s.Rand.DurationRange(10*time.Second, 25*time.Second)
	s.FutureOnCourse = append(s.FutureOnCourse,
		FutureOnCourse{ADSBCallsign: callsign, Time: s.State.SimTime.Add(wait)})
}

func (s *Sim) processFutureOnCourse() {
	s.FutureOnCourse = util.FilterSliceInPlace(s.FutureOnCourse,
		func(oc FutureOnCourse) bool {
			if s.State.SimTime.After(oc.Time) {
				// The flight may have started its arrival while it waited.
				if ac, ok := s.Aircraft[oc.ADSBCallsign]; ok && ac.goesOnCourseForVirtual() {
					s.lg.Info("departing on course", slog.String("adsb_callsign", string(ac.ADSBCallsign)),
						slog.Int("final_altitude", ac.CruiseAltitude))
					// Clear temporary altitude, unless the route's altitude
					// actions govern the aircraft's altitude and it isn't
					// climbing to cruise.
					if ac.FlightPlan != nil && !ac.Nav.RouteAltitudeActions {
						ac.FlightPlan.clearInterimAltitudes()
					}
					if s.isVirtualController(ac.ControllerFrequency) {
						defer ac.commandsFrom(string(ac.ControllerFrequency), false)()
					}
					ac.DepartOnCourse(s.State.SimTime, s.lg)
				}
				return false
			}
			return true
		})
}

// towerOperating reports whether the airport's control tower is open at the
// current sim time, by the scenario's "tower_hours" for the airport or else
// by the FAA data. An airport the FAA data doesn't list is taken to have
// one.
func (s *Sim) towerOperating(icao av.ICAOAirportCode) bool {
	var hours av.TowerHours
	if ap, ok := s.State.Airports[icao]; ok {
		hours = ap.TowerHours
	}
	return db.DB.TowerOperating(icao, hours, s.State.SimTime.Time())
}

// landingWithoutTower reports whether the aircraft is flying to an airport
// whose tower isn't operating now, so that its pilot goes to the advisory
// frequency at the end.
func (s *Sim) landingWithoutTower(ac *Aircraft) bool {
	return ac.IsAirborne() && !s.towerOperating(ac.ArrivalAirport)
}

// dropVoidAirportSwitch keeps on the frequency an IFR pilot sent to the
// airport's frequency who has yet to leave, once the approach clearance
// that allowed the switch has ended: by CAC, or by a vector that cancels
// it. That includes a pilot about to report canceling IFR.
func (s *Sim) dropVoidAirportSwitch(ac *Aircraft) {
	if ac.Instructions.SentToAirportFrequency && ac.towerContactRefusal() != nil {
		ac.Instructions.SentToAirportFrequency = false
		s.cancelFutureFrequencyChange(ac.ADSBCallsign)
	}
}

// changeToAdvisory approves an arrival's change to the advisory frequency
// of an airport without an operating tower (7110.65 4-8-8). An IFR aircraft
// needs an approach clearance first. The pilot leaves the frequency once
// they have read back, or once they have canceled IFR if they are about to.
func (s *Sim) changeToAdvisory(ac *Aircraft, delayReduction time.Duration) speech.CommandIntent {
	if unable := ac.towerContactRefusal(); unable != nil {
		return unable
	}
	ac.Instructions.SentToAirportFrequency = true
	s.cancelFutureFrequencyChange(ac.ADSBCallsign)
	if !s.hasPendingContact(ac.ADSBCallsign, PendingTransmissionCancelIFR) {
		s.leaveFrequency(ac, delayReduction)
	}
	return speech.ContactIntent{Type: speech.ContactAdvisory}
}
