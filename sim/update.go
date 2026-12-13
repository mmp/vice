// sim/update.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"log/slog"
	"slices"
	"time"

	"github.com/brunoga/deep"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

func (s *Sim) GetStateUpdate(tcw TCW) StateUpdate {
	return s.snapshot(tcw)
}

// snapshot builds and deep-copies a StateUpdate for the given TCW.
func (s *Sim) snapshot(tcw TCW) StateUpdate {
	s.State.GenerationIndex = int(s.pubGen)

	update := StateUpdate{
		DynamicState:          s.State.DynamicState,
		DerivedState:          makeDerivedState(s),
		FlightStripACIDs:      s.flightStripACIDsForTCW(tcw),
		NextPilotTransmission: s.NextPilotTransmission(tcw),
	}

	// While it seemed that this could be skipped, this is actually necessary
	// to avoid races: although another copy is made as it's marshaled to be
	// returned from RPC call, there may be other updates to the sim state
	// between this function returning and that happening.
	return deep.MustCopy(update)
}

// GetUserState returns a deep copy of the simulation state for a client.
// Server-only fields (like Airport.Departures) are pruned to reduce bandwidth.
func (s *Sim) GetUserState() *UserState {
	state := UserState{
		CommonState:  *s.State,
		DerivedState: makeDerivedState(s),
	}

	// Make a deep copy so that any state changes after the lock is released aren't included.
	state = deep.MustCopy(state)

	// Prune server-only fields not needed by clients.
	for _, ap := range state.Airports {
		ap.Departures = nil
	}

	return &state
}

///////////////////////////////////////////////////////////////////////////
// Simulation

func (s *Sim) Update() {
	if !util.DebuggerIsRunning() {
		startUpdate := time.Now()
		defer func() {
			if d := time.Since(startUpdate); d > 200*time.Millisecond {
				s.lg.Warn("unexpectedly long Sim Update() call", slog.Duration("duration", d),
					slog.Any("sim", s))
			}
		}()

		if time.Since(s.lastControlCommandTime) > 15*time.Minute && !s.State.Paused {
			s.eventStream.Post(Event{
				Type:        StatusMessageEvent,
				WrittenText: "Pausing sim due to inactivity.",
			})

			s.State.Paused = true
			s.publish()
		}
	}

	if !s.State.Paused && !s.pausedByServer {
		// Figure out how much time has passed since the last update:
		// wallclock time is scaled by the sim rate, then we add in any
		// time from the last update that wasn't accounted for.
		elapsed := time.Since(s.lastSimUpdateTime)
		elapsed = time.Duration(s.State.SimRate * float32(elapsed))
		s.lastSimUpdateTime = time.Now()
		if s.Step(elapsed) {
			// Don't bother with these Check()s if we didn't change any aircraft state
			for _, ac := range s.Aircraft {
				ac.Check(s.lg)
			}
			s.publish()
		}
	} else if time.Since(s.lastPublishTime) >= 1100*time.Millisecond {
		// If the sim is paused, keep on publishing updates so that the client doesn't think the
		// server has crashed.
		s.publish()
	}
}

// Step advances the simulation by the given elapsed time duration.
func (s *Sim) Step(elapsed time.Duration) bool {
	elapsed += s.updateTimeSlop

	// Run the sim for this many seconds
	ns := int(elapsed.Truncate(time.Second).Seconds())
	if ns > 10 {
		s.lg.Warn("unexpected hitch in update rate", slog.Duration("elapsed", elapsed),
			slog.Int("steps", ns), slog.Duration("slop", s.updateTimeSlop))
	}

	// Cap steps to prevent runaway when sim rate is high and updates are slow.
	const maxSteps = 10
	ns = min(ns, maxSteps)

	for range ns {
		s.State.SimTime = s.State.SimTime.Add(time.Second)
		s.updateState()
	}

	// If we were capped, discard excess time to prevent accumulation.
	s.updateTimeSlop = elapsed - time.Duration(ns)*time.Second
	if s.updateTimeSlop > time.Second {
		s.updateTimeSlop = 0
	}

	if ns > 0 {
		// Don't bother with this if we didn't change any aircraft state
		s.CheckLeaks()
	}

	return ns > 0
}

// Distance from the runway threshold at which a pilot who still hasn't been
// sent to the airport's frequency asks about it. Jets cover the last few
// miles faster, so they ask further out.
const (
	jetAirportFrequencyDistance   = 5
	otherAirportFrequencyDistance = 3
)

// shouldAskForAirportFrequency reports whether an aircraft is far enough
// along the approach that not having been sent to the airport's frequency
// is worth a radio call. The distance check matters for visual approaches,
// where the FAF marker is a synthetic glideslope anchor that may sit many
// miles from the runway.
func shouldAskForAirportFrequency(ac *Aircraft) bool {
	appr := ac.Nav.Approach.Assigned
	if appr == nil || !ac.Nav.Approach.Cleared || !ac.Nav.Approach.PassedFAF {
		return false
	}

	d := float32(otherAirportFrequencyDistance)
	if ac.Nav.Perf.Engine.AircraftType == "J" {
		d = jetAirportFrequencyDistance
	}
	return math.NMDistance2LL(ac.Position(), appr.Threshold) <= d
}

// separate so time management can be outside this so we can do the prespawn stuff...
func (s *Sim) updateState() {
	now := s.State.SimTime

	s.wxModel.Advance(s.State.SimTime.Time())

	for acid, ho := range util.SortedMap(s.Handoffs) {
		if !now.After(ho.AutoAcceptTime) && !s.prespawn {
			continue
		}
		delete(s.Handoffs, acid)

		fp, ac, _ := s.getFlightPlanForACID(acid)
		if fp == nil {
			continue
		}
		if ac == nil {
			// A departure's track tags up a few seconds after it leaves the
			// surface tracking filter, which the auto-accept can beat; until
			// then the flight plan is reachable only by ACID, which is the
			// aircraft's callsign.
			ac = s.Aircraft[av.ADSBCallsign(acid)]
		}

		if rh := fp.RedirectedHandoff; rh.RedirectedTo != "" && s.isVirtualController(rh.RedirectedTo) {
			// Automated accept of a redirected handoff
			s.lg.Debug("automatic redirected handoff accept", slog.String("acid", string(fp.ACID)),
				slog.String("from", string(rh.OriginalOwner)),
				slog.String("to", string(rh.RedirectedTo)))
			s.acceptRedirectedHandoff(fp, ac, s.tcwForPosition(rh.RedirectedTo))
		} else if fp.HandoffController != "" && s.isVirtualController(fp.HandoffController) {
			// Automated accept
			s.eventStream.Post(Event{
				Type:           AcceptedHandoffEvent,
				FromController: fp.TrackingController,
				ToController:   fp.HandoffController,
				ACID:           fp.ACID,
			})
			s.lg.Debug("automatic handoff accept", slog.String("acid", string(fp.ACID)),
				slog.String("from", string(fp.TrackingController)),
				slog.String("to", string(fp.HandoffController)))

			previousTrackingController := fp.TrackingController
			newTrackingController := fp.HandoffController

			fp.TrackingController = newTrackingController
			if s.State.IsLocalController(fp.TrackingController) {
				fp.LastLocalController = fp.TrackingController
			}
			fp.OwningTCW = s.tcwForPosition(fp.TrackingController)
			fp.HandoffController = ""
			fp.HandoffWasAutomatic = false
			fp.PointOuts = nil

			if ac != nil {
				haveTransferComms := slices.ContainsFunc(ac.Nav.Waypoints,
					func(wp av.Waypoint) bool { return wp.HasTransferCommsAction() })
				if !haveTransferComms && s.isVirtualController(previousTrackingController) {
					s.virtualControllerTransferComms(ac, TCP(previousTrackingController), TCP(newTrackingController))
				}
			}
		}
	}

	for fp := range s.flightPlans() {
		if len(fp.PointOuts) == 0 {
			continue
		}
		fp.PointOuts = util.FilterSlice(fp.PointOuts, func(po PointOut) bool {
			if now.After(po.AcceptTime) && s.isVirtualController(po.ToController) {
				// Note that "to" and "from" are swapped in the event, since the ack is coming from
				// the "to" controller of the original point out.
				s.eventStream.Post(Event{
					Type:           AcknowledgedPointOutEvent,
					FromController: po.ToController,
					ToController:   po.FromController,
					ACID:           fp.ACID,
				})
				s.lg.Debug("automatic pointout accept", slog.String("acid", string(fp.ACID)),
					slog.String("by", string(po.ToController)), slog.String("to", string(po.FromController)))

				fp.AddPointOutHistory(po.ToController)
				return false // cull it
			}
			return true // keep
		})
	}

	// Update the simulation state once a second.
	if now.Sub(s.lastSimUpdate) >= time.Second {
		s.lastSimUpdate = now

		for _, callsign := range util.SortedMapKeys(s.Aircraft) {
			ac, ok := s.Aircraft[callsign]
			if !ok {
				// Gone already: a scripted control command run for an
				// aircraft earlier in the order can delete another one.
				continue
			}
			if ac.Instructions.Release.Hold && !ac.Instructions.Release.Released {
				// nvm...
				continue
			}
			if ac.WaitingForLaunch {
				continue
			}

			arrivalMETAR := s.State.METAR[ac.ArrivalAirport]
			updateResult := ac.Update(s.wxModel, s.State.SimTime, &arrivalMETAR, s.bravoAirspace, nil /* s.lg*/)
			passedWaypoint := updateResult.PassedWaypoint
			ac.refreshSeenTraffic(now, s.Aircraft)

			if ac.IsAssociated() {
				requests := ac.Nav.TakePilotRequests()
				if requests.ApproachClearance {
					s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionRequestApproachClearance)
				}
				if requests.GoAround {
					s.goAround(ac)
				}
				if requests.Vectors {
					s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionRequestVectors)
				}
				if requests.Altitude {
					s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionRequestAltitude)
				}
			}

			if ac.IsAssociated() && !ac.Instructions.SentToAirportFrequency && !ac.Instructions.AskedForAirportFrequency &&
				shouldAskForAirportFrequency(ac) {
				// Close to the runway and still not sent to the airport's
				// frequency: ask about it.
				ac.Instructions.AskedForAirportFrequency = true
				s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionRequestAirportFrequency)
			}

			if ac.FirstSeen.IsZero() && s.isRadarVisible(ac) {
				ac.FirstSeen = s.State.SimTime
			}

			if passedWaypoint != nil {
				for tcp, wpCommands := range util.SortedMap(s.waypointCommands) {
					if cmds, ok := wpCommands[passedWaypoint.Fix]; ok {
						// Execute waypoint commands using the waypoint commands controller (typically an instructor)
						nav.NavLog(string(callsign), s.State.SimTime.NavTime(), nav.NavLogCommand, "aircraft=%s fix=%s commands=%s", callsign, passedWaypoint.Fix, cmds)
						s.lg.Infof("Waypoint commands: Aircraft %s passed %s, executing: %s", callsign, passedWaypoint.Fix, cmds)
						result := s.RunScriptedControlCommands(TCW(tcp), callsign, cmds)
						if result.Error != nil {
							nav.NavLog(string(callsign), s.State.SimTime.NavTime(), nav.NavLogCommand, "aircraft=%s error=%v remaining=%s", callsign, result.Error,
								result.RemainingInput)
							s.lg.Errorf("Waypoint command execution failed: %v (remaining: %s)", result.Error, result.RemainingInput)
						} else {
							nav.NavLog(string(callsign), s.State.SimTime.NavTime(), nav.NavLogCommand, "aircraft=%s success", callsign)
						}

						// Log updated route and waypoint state after commands
						nav.LogRoute(string(callsign), s.State.SimTime.NavTime(), ac.Nav.Waypoints)
						nav.NavLog(string(callsign), s.State.SimTime.NavTime(), nav.NavLogCommand,
							"aircraft=%s post-cmd nwaypoints=%d approach_cleared=%v approach_id=%s",
							callsign, len(ac.Nav.Waypoints), ac.Nav.Approach.Cleared, ac.Nav.Approach.AssignedId)
					}
				}
			}

			if passedWaypoint != nil {
				s.contactAtPassedFix(ac, passedWaypoint.Fix)
			}
			s.contactAtAltitude(ac)

			deletedByAction := false
			for _, event := range updateResult.ActionEvents {
				if s.applyWaypointActionEvent(ac, event) {
					deletedByAction = true
					break
				}
			}
			if deletedByAction {
				continue
			}

			if passedWaypoint != nil && passedWaypoint.SequenceVFRLanding() {
				s.sequenceVFRLanding(ac)
			}

			// Possibly go around
			if ac.Instructions.GoAround.Distance != nil {
				if d, err := ac.DistanceToEndOfApproach(); err == nil && d < *ac.Instructions.GoAround.Distance {
					s.lg.Debug("randomly going around")
					ac.Instructions.GoAround.Distance = nil // only go around once
					s.goAround(ac)
				}
			}

			// Cull any departures withn ~5NM of their first /tc point
			culled := false
			if s.prespawnVirtualOnly && ac.IsDeparture() && ac.DepartureContactAltitude == 0 {
				for _, wp := range ac.Nav.Waypoints {
					if wp.HasTransferCommsAction() {
						if math.NMDistance2LLFast(ac.Position(), wp.Location, ac.NmPerLongitude()) < 5 {
							s.deleteAircraft(ac, DeletePrespawn)
							culled = true
						}
						break
					}
				}
			}
			if culled {
				continue
			}

			// Possibly contact the departure controller
			if ac.IsDeparture() && ((ac.DepartureContactAltitude > 0 && ac.Nav.FlightState.Altitude >= ac.DepartureContactAltitude) || (ac.DepartureContactAltitude == 0 && ac.EmergencyState != nil)) {
				fp := ac.FlightPlan
				if fp == nil {
					fp = s.STARSComputer.lookupFlightPlanBySquawk(ac.Squawk)
				}
				if fp != nil {
					// During the virtual-only part of prespawn, cull departures that would
					// contact a human controller rather than initiating the contact.
					if s.prespawnVirtualOnly && !s.isVirtualController(fp.InboundHandoffController) {
						s.deleteAircraft(ac, DeletePrespawn)
						continue
					}

					if !s.prespawn {
						// Time to check in
						// Use the original InboundHandoffController position for the radio event,
						// not the resolved position. This ensures TCWControlsPosition checks
						// correctly match when the user has that position consolidated.
						s.contactDeparture(ac, fp)
					}
				}
			}

			// Cull far-away aircraft
			if math.NMDistance2LL(ac.Position(), s.State.Center) > s.State.FacilityAdaptation.CullDistance(s.State.Facility) {
				s.lg.Debug("culled far-away aircraft", slog.String("adsb_callsign", string(callsign)))
				s.deleteAircraft(ac, DeleteCulled)
			}

			// Enqueue a spontaneous "field in sight" or reporting point "in
			// sight" transmission if the pilot wants to report and it is
			// currently visible.
			s.checkSpontaneousFieldInSight(ac)
			s.checkSpontaneousReportingPoint(ac)
			s.checkReportEstablished(ac)
			ac.dropVoidAirportContact()
			s.dropVoidAirportSwitch(ac)
		}

		s.possiblyRequestFlightFollowing()

		s.processFutureFrequencyChanges()
		s.processGroundIFRCancellations()
		s.processVirtualControllerContacts()
		s.cullStaleContacts()

		s.processFutureOnCourse()
		s.processFutureSquawkChanges()
		s.processFutureFieldChecks()
		s.processFutureTrafficChecks()

		s.updateEmergencies()

		s.checkFinalApproachSpacing()

		s.updatePatternPhases()
		s.relievePatternPressure()
		s.admitHoldingArrivals()
		s.updateHoldingStacks()
		s.spawnAircraft()

		s.STARSComputer.Update(s)

		s.processInterfacilityVFR(s.State.SimTime)

		// Advance METAR: drop old entries when sim time passes the next one's report time
		for ap, metar := range s.METAR {
			for len(metar) > 1 && s.State.SimTime.Time().After(metar[1].Time) {
				metar = metar[1:]
			}
			s.METAR[ap] = metar
			if len(metar) > 0 {
				if s.State.METAR == nil {
					s.State.METAR = make(map[av.ICAOAirportCode]wx.METAR)
				}
				old := s.State.METAR[ap]
				if old.Raw != "" && old.Raw != metar[0].Raw {
					if cur, ok := s.State.ATISLetter[ap]; ok {
						s.State.ATISLetter[ap] = string(rune((cur[0]-'A'+1)%26 + 'A'))
						s.ATISChangedTime[ap] = s.State.SimTime
					}
				}
				s.State.METAR[ap] = metar[0]
			}
		}
	}
}
