// sim/waypointactions.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"log/slog"
	"slices"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/util"
)

func (s *Sim) applyWaypointActionEvent(ac *Aircraft, event av.WaypointActionEvent) bool {
	actions := event.Actions

	// The flight plan the waypoint's actions operate on. A departure reaches
	// its transfer of comms point a few seconds before its track tags up, and
	// handoffs still happen for tracks an external facility is working, so
	// resolve it whether or not it has associated with the aircraft yet.
	sfp := ac.FlightPlan
	if sfp == nil {
		sfp = s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
	}

	if actions.GoAroundContactController != "" {
		tcp := actions.GoAroundContactController
		s.setControllerFrequency(ac, ControlPosition(tcp))

		// Clear stale pending contacts and frequency changes from before
		// the go-around so the go-around transmission takes priority.
		s.cancelFutureFrequencyChange(ac.ADSBCallsign)
		for t := range s.PendingContacts {
			s.PendingContacts[t] = slices.DeleteFunc(s.PendingContacts[t], func(pc PendingContact) bool {
				return pc.ADSBCallsign == ac.ADSBCallsign &&
					(pc.Type == PendingTransmissionDeparture || pc.Type == PendingTransmissionArrival)
			})
		}

		s.enqueuePilotTransmission(ac.ADSBCallsign, TCP(tcp), PendingTransmissionGoAround)

		// Reassociate flight plan if controller dropped it
		if sfp != nil && ac.IsUnassociated() {
			s.STARSComputer.takeFlightPlanByACID(sfp.ACID)
			sfp.DeleteTime = Time{}
			sfp.OwningTCW = s.tcwForPosition(sfp.TrackingController)
			ac.AssociateFlightPlan(sfp)
			s.eventStream.Post(Event{
				Type: FlightPlanAssociatedEvent,
				ACID: sfp.ACID,
			})
		}
		// Set up handoff from current tracker to go-around controller
		if sfp != nil && sfp.TrackingController != "" && sfp.TrackingController != TCP(tcp) {
			s.handoffTrack(sfp, TCP(tcp))
		}
	}

	// The go-around contact above applies to any aircraft; the rest are
	// instructions a virtual controller issues, and an aircraft on a human's
	// frequency is theirs to instruct.
	if !s.humanControlled(ac) {
		if s.applyVirtualControllerActions(ac, sfp, event.Waypoint.Fix, actions) {
			return true
		}
	}

	// /cfiled changes what the route's script allows, not what a controller
	// tells the pilot, so it applies however the aircraft is being worked.
	if actions.ClearedToFiledAltitude {
		ac.Nav.ClearToFiledAltitude()
	}

	// Removing the aircraft from the sim is no controller instruction, so it
	// applies however the aircraft is being worked--and last, so that a fix
	// with both /ho and /delete still hands off before the aircraft goes.
	if actions.Delete {
		s.deleteAtWaypoint(ac, event.Waypoint)
		return true
	}
	// An approach's runway is for an aircraft cleared for the approach; one
	// whose clearance was cancelled flies on over it.
	if actions.Land && (ac.Nav.Approach.Cleared || !event.Waypoint.OnApproach()) {
		return s.landAtWaypoint(ac, event.Waypoint)
	}
	return false
}

// deleteAtWaypoint carries out a /delete at wp. An aircraft in the pattern
// with touch-and-gos left goes around again instead.
func (s *Sim) deleteAtWaypoint(ac *Aircraft, wp av.Waypoint) {
	if ac.TouchAndGosRemaining > 0 {
		ac.TouchAndGosRemaining--

		runway := s.vfrRunwayId(ac.ArrivalAirport)
		s.recordPatternTouchAndGo(ac, ac.ArrivalAirport, runway)
		s.resetPatternLap(ac)
		s.lg.Debug("pattern touch-and-go", slog.String("callsign", string(ac.ADSBCallsign)),
			slog.Int("remaining", ac.TouchAndGosRemaining))
		return
	}

	reason := DeleteAtWaypoint
	if wp.VFRPhase != av.VFRPhaseNone {
		s.recordArrivalLanding(ac, s.vfrRunwayId(ac.ArrivalAirport))
		reason = DeleteLanded
	}
	s.lg.Debug("deleting aircraft at waypoint", slog.Any("waypoint", wp))
	s.deleteAircraft(ac, reason)
}

// landAtWaypoint carries out a /land at wp, going around if the aircraft is
// more than 200' above the fix's altitude restriction. It returns true if the
// aircraft landed and was deleted.
func (s *Sim) landAtWaypoint(ac *Aircraft, wp av.Waypoint) bool {
	// There should be an altitude restriction at the final approach waypoint, but
	// be careful.
	alt := wp.AltitudeRestriction()
	if alt != nil && ac.Altitude() > alt.TargetAltitude(ac.Altitude())+200 {
		s.goAround(ac)
		return false
	}

	var runway av.RunwayID
	if ac.Nav.Approach.Assigned != nil {
		runway = ac.Nav.Approach.Assigned.Runway
	} else {
		runway = s.vfrRunwayId(ac.ArrivalAirport)
	}
	s.lg.Debug("landing at waypoint", slog.Any("waypoint", wp))
	s.recordArrivalLanding(ac, runway)
	s.deleteAircraft(ac, DeleteLanded)
	return true
}

// recordArrivalLanding notes the landing for the sake of scheduling
// departures off the runway.
func (s *Sim) recordArrivalLanding(ac *Aircraft, runway av.RunwayID) {
	depState, ok := s.DepartureState[ac.ArrivalAirport]
	if !ok {
		return
	}
	for rwyID, rwyState := range depState {
		if rwyID.Base() == runway {
			rwyState.LastArrivalLandingTime = s.State.SimTime
			rwyState.LastArrivalFlightRules = ac.FlightRules
		}
	}
}

// applyVirtualControllerActions carries out the route actions a virtual
// controller working the aircraft issues at fix, which the aircraft has just
// crossed. It returns true if the aircraft was deleted.
func (s *Sim) applyVirtualControllerActions(ac *Aircraft, sfp *FlightPlan, fix string, actions av.WaypointActions) bool {
	defer ac.commandsFrom(string(ac.ControllerFrequency), false)()

	if actions.HumanHandoff {
		// Handoff from virtual controller to a human controller.
		// During prespawn uncontrolled-only phase, cull aircraft that would be handed off to humans
		// rather than initiating the handoff.
		if s.prespawnUncontrolledOnly {
			s.deleteAircraft(ac, DeletePrespawn)
			return true
		}
		if sfp == nil {
			s.lg.Errorf("%s: no flight plan for the /ho at %s", ac.ADSBCallsign, fix)
		} else if sfp.TrackingController == "" {
			s.callForRadarIdentification(ac, sfp, sfp.InboundHandoffController)
		} else if s.isVirtualController(sfp.TrackingController) &&
			!s.deferHandoff(ac, fix, sfp.InboundHandoffController) {
			// A human may already have the track from an earlier named handoff.
			s.handoffTrack(sfp, sfp.InboundHandoffController)
		}
	} else if actions.HandoffController != "" {
		// During prespawn uncontrolled-only phase, cull if handoff target is a human controller
		if s.prespawnUncontrolledOnly && !s.isVirtualController(TCP(actions.HandoffController)) {
			s.deleteAircraft(ac, DeletePrespawn)
			return true
		}
		// Only initiate the handoff if a virtual controller has the track; if
		// a human owns it, it's their call when to hand it off.
		if sfp == nil {
			s.lg.Errorf("%s: no flight plan for the /ho%s at %s", ac.ADSBCallsign,
				actions.HandoffController, fix)
		} else if sfp.TrackingController == "" {
			s.callForRadarIdentification(ac, sfp, TCP(actions.HandoffController))
		} else if s.isVirtualController(sfp.TrackingController) &&
			!s.deferHandoff(ac, fix, TCP(actions.HandoffController)) {
			s.handoffTrack(sfp, TCP(actions.HandoffController))
		}
	}
	if (actions.HumanHandoff || actions.HandoffController != "") && ac.CallOwnerAtHandoff {
		ac.CallOwnerAtHandoff = false
		if sfp != nil && sfp.TrackingController != "" && s.isVirtualController(ac.ControllerFrequency) {
			s.virtualControllerTransferComms(ac, TCP(ac.ControllerFrequency), TCP(sfp.TrackingController))
		}
	}

	if actions.ClimbAltitude != 0 {
		ac.Nav.AssignAltitudeNow(float32(actions.ClimbAltitude), false)
		s.recordVirtualAltitudeEntry(sfp, ac.ControllerFrequency, actions.ClimbAltitude, true)
	} else if actions.DescendAltitude != 0 {
		ac.Nav.AssignAltitudeNow(float32(actions.DescendAltitude), false)
		s.recordVirtualAltitudeEntry(sfp, ac.ControllerFrequency, actions.DescendAltitude, false)
	}
	var exceptAlt *float32
	if actions.ExceptAltitude != 0 {
		alt := float32(actions.ExceptAltitude)
		exceptAlt = &alt
	}
	if actions.ClimbViaSID && ac.Nav.ClimbViaSIDAtPassedFix(exceptAlt) {
		// Without an exception, the aircraft climbs to its filed altitude.
		alt := util.Select(actions.ExceptAltitude != 0, actions.ExceptAltitude, ac.CruiseAltitude)
		s.recordVirtualAltitudeEntry(sfp, ac.ControllerFrequency, alt, true)
	}
	if actions.DescendViaSTAR {
		s.issueDescendVia(ac, sfp, exceptAlt)
	}

	if actions.ClearApproach {
		ac.ClearedApproachAtPassedFix(fix, s.State.SimTime)
		if !ac.Nav.Approach.Cleared {
			s.lg.Warnf("%s: /clearapp at %s did not clear the aircraft for the %s approach",
				ac.ADSBCallsign, fix, ac.Nav.Approach.AssignedId)
		}
	}

	if actions.InterceptApproach {
		ac.InterceptApproachAtPassedFix(fix)
	}

	if actions.TransferComms {
		if sfp == nil {
			s.lg.Errorf("%s: no flight plan at the transfer of comms point", ac.ADSBCallsign)
		} else if ac.IsDeparture() && ac.DepartureContactAltitude == 0 {
			// This is a departure that hasn't contacted the departure controller yet, do it here
			s.contactDeparture(ac, sfp)
		} else if sfp.HandoffController != "" && s.isVirtualController(sfp.TrackingController) {
			// The handoff hasn't been accepted, so the virtual controller
			// keeps the aircraft until it is; accepting it transfers
			// comms. An earlier handoff between virtual controllers,
			// accepted while this fix was still ahead, left the pilot
			// with the first of them, so the pilot joins the one that
			// has the track now.
			s.setControllerFrequency(ac, ControlPosition(sfp.TrackingController))
		} else {
			// We didn't enqueue this before since we knew an
			// explicit comms handoff was coming so go ahead and
			// send them to the controller's frequency. Note that
			// we use InboundHandoffController and not
			// ac.TrackingController, since the human controller
			// may have already flashed the track to a virtual
			// controller.
			ctrl := s.State.ResolveController(sfp.InboundHandoffController)
			s.enqueueControllerContact(ac, TCP(ctrl), ac.ControllerFrequency, 0)
		}
	}

	if sfp != nil {
		if actions.PrimaryScratchpad != "" {
			sfp.Scratchpad = actions.PrimaryScratchpad
		}
		if actions.ClearPrimaryScratchpad {
			sfp.Scratchpad = ""
		}
		if actions.SecondaryScratchpad != "" {
			sfp.SecondaryScratchpad = actions.SecondaryScratchpad
		}
		if actions.ClearSecondaryScratchpad {
			sfp.SecondaryScratchpad = ""
		}
	}

	// A point out needs a controller to make it, so it is skipped for a track
	// that hasn't associated or a pilot who isn't on a frequency; nothing
	// retries it.
	if ac.IsAssociated() && actions.PointOut != "" {
		// During prespawn uncontrolled-only phase, cull if point-out target is a human controller
		// rather than initiating the point out.
		if s.prespawnUncontrolledOnly && !s.isVirtualController(actions.PointOut) {
			s.deleteAircraft(ac, DeletePrespawn)
			return true
		}

		if ctrl, ok := s.State.Controllers[TCP(actions.PointOut)]; ok {
			// Only do automatic point outs for virtual controllers
			if s.isVirtualController(ac.ControllerFrequency) {
				fromCtrl := s.State.Controllers[TCP(ac.ControllerFrequency)]
				s.pointOut(sfp, fromCtrl, ctrl)
			}
		}
	}

	return false
}

// recordVirtualAltitudeEntry updates the flight plan's ERAM altitude fields
// to reflect an altitude a virtual controller has just assigned, as if they
// had made the corresponding keyboard entry: a climb that stops short of the
// hard altitude is an interim altitude and anything else amends the hard
// altitude. Either replaces the interim altitudes the data block showed,
// a local interim altitude included. STARS leaves both to the controller,
// so this is only done at ERAM facilities. Only ERAM controllers can make
// the entries, so altitudes a TRACON controller assigns leave them as they
// are.
func (s *Sim) recordVirtualAltitudeEntry(sfp *FlightPlan, issuer ControlPosition, alt int, climb bool) {
	ctrl, ok := s.State.Controllers[issuer]
	if sfp == nil || !db.DB.IsARTCC(s.State.Facility) || !ok || !ctrl.ERAMFacility {
		return
	}

	sfp.clearInterimAltitudes()
	if climb && sfp.AssignedAltitude != 0 && alt < sfp.AssignedAltitude {
		sfp.InterimAlt = alt
		return
	}
	sfp.assignAltitude(alt)
}

// issueDescendVia has the virtual controller that works the aircraft clear
// it to descend via its STAR, except maintain exceptAlt if it is not nil.
// It records exceptAlt in the flight plan, or otherwise the lowest altitude
// of the procedure ahead.
func (s *Sim) issueDescendVia(ac *Aircraft, sfp *FlightPlan, exceptAlt *float32) {
	if !ac.Nav.DescendViaSTARAtPassedFix(exceptAlt) {
		return
	}
	if exceptAlt != nil {
		s.recordVirtualAltitudeEntry(sfp, ac.ControllerFrequency, int(*exceptAlt), false)
	} else if alt, ok := ac.Nav.LowestProcedureAltitude(); ok {
		s.recordVirtualAltitudeEntry(sfp, ac.ControllerFrequency, int(alt), false)
	}
}
