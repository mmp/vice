// sim/approach.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"hash/fnv"
	"maps"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
)

// hasApproach reports whether the aircraft's arrival airport has an approach
// the scenario identifies as id.
func (s *Sim) hasApproach(callsign av.ADSBCallsign, id string) bool {
	ac, ok := s.Aircraft[callsign]
	if !ok {
		return false
	}
	ap, ok := s.State.Airports[ac.ArrivalAirport]
	return ok && ap != nil && ap.Approaches[id] != nil
}

func (s *Sim) ExpectApproach(tcw TCW, callsign av.ADSBCallsign, approach string) (speech.CommandIntent, error) {
	var ap *av.Airport
	if ac, ok := s.Aircraft[callsign]; ok {
		ap = s.State.Airports[ac.ArrivalAirport]
		if ap == nil {
			return nil, av.ErrUnknownAirport
		}
	}

	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			approach, unable := s.nameVisualRunway(ac, approach)
			if unable != nil {
				return unable
			}
			return ac.ExpectApproach(approach, ap, !s.towerOperating(ac.ArrivalAirport))
		})
}

// ExpectRunway tells the pilot to expect the runway. The aircraft flies its
// arrival's transition to the runway if the arrival has one.
func (s *Sim) ExpectRunway(tcw TCW, callsign av.ADSBCallsign, runway av.RunwayID) (speech.CommandIntent, error) {
	if ac, ok := s.Aircraft[callsign]; ok && s.State.Airports[ac.ArrivalAirport] == nil {
		return nil, av.ErrUnknownAirport
	}

	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			rwy, ok := av.LookupRunway(db.Lookups{}, ac.ArrivalAirport, runway)
			if !ok {
				return speech.MakeUnableIntent("unable. We don't know that runway")
			}
			return ac.ExpectRunway(rwy.Id)
		})
}

func (s *Sim) ClearedApproach(tcw TCW, callsign av.ADSBCallsign, approach string, straightIn bool,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			approach, unable := s.resolveClearedApproach(ac, approach, "")
			if unable != nil {
				return unable
			}
			var following *nav.FollowTraffic
			if id, visual := strings.CutPrefix(approach, "_VIS"); visual {
				rwy, _, _ := strings.Cut(id, "/LAHSO")
				// Pilot must have the field or approach-cleared preceding
				// traffic in sight before accepting a visual approach clearance.
				if traffic, seen := s.recentApproachTrafficInSightForRunway(ac, av.RunwayID(rwy)); traffic != nil {
					seen.FollowingOnVisualApproach = true
					following = &nav.FollowTraffic{
						Position: traffic.Position(),
						Route:    traffic.Nav.Waypoints,
					}
				} else if !ac.Sightings.FieldInSight && !ac.Sightings.RequestedVisualApproach {
					return speech.MakeUnableIntent("unable, we don't have the field in sight")
				}

				// Spontaneous "field in sight" / requested-visual / approach-traffic-
				// in-sight allows bare CVA without a preceding EVA: synthesize the
				// visual assignment so nav.ClearedApproach has the references it
				// needs. The tower may have opened or closed since the pilot was
				// told to expect the approach.
				toAirport := !s.towerOperating(ac.ArrivalAirport)
				if ac.Nav.Approach.AssignedId != approach || ac.Nav.Approach.ToAirport != toAirport {
					ap := s.State.Airports[ac.ArrivalAirport]
					if ap == nil {
						return speech.MakeUnableIntent("unable, we can't accept a visual approach there")
					}
					intent := ac.ExpectApproach(approach, ap, toAirport)
					if _, unable := intent.(speech.Refusal); unable {
						return intent
					}
				}
			} else if unable := s.refuseChartedVisualClearance(ac, approach); unable != nil {
				return unable
			} else {
				ac.expectApproachFedByRoute(approach, "", s.State.Airports[ac.ArrivalAirport])
			}

			if straightIn {
				return ac.ClearedStraightInApproach(approach, s.State.SimTime, delayReduction, following)
			} else {
				return ac.ClearedApproach(approach, s.State.SimTime, delayReduction, following)
			}
		})
}

// resolveClearedApproach returns the approach that a clearance is for, as
// ClearedApproach and AtFixCleared take it, filling in what the controller
// left out. A visual approach with no runway named (_VIS) is to the runway
// that visualRunway gives. A clearance with no approach named, which may
// name its runway (RWY and the runway), leaves the approach to the pilot
// (7110.65 4-8-1a). The pilot flies the approach they expect if it is to
// that runway, and otherwise refuses. A pilot who expects none takes the
// one that choosePilotsApproach finds, to the runway they were told to
// expect (RWY) if the clearance names none. An expected visual approach is
// named, so that what it requires of the pilot applies.
func (s *Sim) resolveClearedApproach(ac *Aircraft, approach, fix string) (string, speech.CommandIntent) {
	id, _, _ := strings.Cut(approach, "/LAHSO")
	lahso := approach[len(id):]
	if id == "_VIS" {
		return s.nameVisualRunway(ac, approach)
	}
	assigned := ac.Nav.Approach.Assigned

	rwy, runwayNamed := strings.CutPrefix(id, "RWY")
	runway := av.RunwayID(rwy)
	if id != "" && !runwayNamed {
		return approach, nil
	}
	if assigned != nil {
		if runwayNamed && assigned.Runway != runway {
			return "", speech.MakeUnableIntent("unable. We were told to expect the {appr} approach.", assigned.FullName)
		}
		if strings.HasPrefix(ac.Nav.Approach.AssignedId, "_VIS") {
			return ac.Nav.Approach.AssignedId + lahso, nil
		}
		return lahso, nil
	}
	if !runwayNamed {
		runway = ac.Nav.Approach.ExpectedRunway
	}
	return s.choosePilotsApproach(ac, runway, fix) + lahso, nil
}

// nameVisualRunway adds the runway that visualRunway gives to a visual
// approach for which the controller named no runway (_VIS). It returns
// other approaches as they are.
func (s *Sim) nameVisualRunway(ac *Aircraft, approach string) (string, speech.CommandIntent) {
	rest, ok := strings.CutPrefix(approach, "_VIS")
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/LAHSO")) {
		return approach, nil
	}
	rwy := s.visualRunway(ac)
	if rwy == "" {
		return "", speech.MakeUnableIntent("unable. Which runway is the visual approach for?")
	}
	return "_VIS" + string(rwy) + rest, nil
}

// visualRunway returns the runway of a visual approach for which the
// controller named no runway. It is the runway of the approach that the
// pilot expects. At an airport without an operating tower, ATC clears a
// visual approach to the airport only (7110.65 7-4-3c4), and a pilot who
// expects no approach chooses a runway in use for arrivals. It returns ""
// if there is none.
func (s *Sim) visualRunway(ac *Aircraft) av.RunwayID {
	if appr := ac.Nav.Approach.Assigned; appr != nil {
		return appr.Runway
	}
	if runways := s.State.ActiveArrivalRunways(ac.ArrivalAirport); len(runways) > 0 && !s.towerOperating(ac.ArrivalAirport) {
		return runways[0]
	}
	return ""
}

// choosePilotsApproach returns the instrument approach that a pilot who
// expects none flies when cleared for "the approach": the first, in order
// of identifier, that the aircraft's route leads onto, through fix if it
// is given. It is to runway, or if runway is "", to a runway in use for
// arrivals. It returns "" if there is none.
func (s *Sim) choosePilotsApproach(ac *Aircraft, runway av.RunwayID, fix string) string {
	ap := s.State.Airports[ac.ArrivalAirport]
	if ap == nil {
		return ""
	}
	inUse := s.State.ActiveArrivalRunways(ac.ArrivalAirport)
	toRunway := func(r av.RunwayID) bool {
		if runway != "" {
			return r == runway
		}
		return len(inUse) == 0 || slices.Contains(inUse, r)
	}
	for _, id := range slices.Sorted(maps.Keys(ap.Approaches)) {
		appr := ap.Approaches[id]
		if appr.Type == av.VisualApproach || appr.Type == av.ChartedVisualApproach || !toRunway(appr.Runway) {
			continue
		}
		if ac.Nav.RouteFeedsApproach(appr, ac.STARRunwayWaypoints[appr.Runway], fix) {
			return id
		}
	}
	return ""
}

// refuseChartedVisualClearance returns the pilot's refusal of a clearance for
// the charted visual approach they are expecting if they don't have what they
// need in sight to fly it: one of its landmarks, preceding traffic landing the
// same runway, or the field. (7110.65 7-4-5 only allows the first two, but
// there's no harm in the field.) It returns nil if the pilot can accept the
// clearance or if approach isn't the charted visual they are expecting; a
// clearance restated after they have been cleared needs nothing new.
func (s *Sim) refuseChartedVisualClearance(ac *Aircraft, approach string) speech.CommandIntent {
	appr := ac.Nav.Approach.Assigned
	id, _, _ := strings.Cut(approach, "/LAHSO")
	if appr == nil || appr.Type != av.ChartedVisualApproach || (id != "" && id != ac.Nav.Approach.AssignedId) ||
		ac.Nav.Approach.EffectivelyCleared() {
		return nil
	}

	if ac.Sightings.FieldInSight || ac.Sightings.RequestedVisualApproach {
		return nil
	}
	if seen := ac.Sightings.ReportingPoint; seen != nil && appr.ReportingPoints[seen.Id] != nil {
		return nil
	}
	if traffic, _ := s.recentApproachTrafficInSightForRunway(ac, appr.Runway); traffic != nil {
		return nil
	}

	// Name the landmark the controller would most likely call.
	if rp := ac.calledReportingPoint("", 0, 0); rp != nil {
		return speech.MakeUnableIntent("unable, {rp} not in sight", rp.Name())
	}
	return speech.MakeUnableIntent("unable, we don't have the field in sight")
}

// SayApproachRequest has an IFR arrival say which approach it would like.
func (s *Sim) SayApproachRequest(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if ac.FlightRules != av.FlightRulesIFR {
				return speech.MakeUnableIntent("unable. We're VFR")
			}
			if !s.landsHere(ac) {
				return notLandingHere
			}
			if ac.ApproachRequest == "" {
				ac.ApproachRequest, _ = s.requestedApproach(ac)
			}
			return s.approachRequestIntent(ac)
		})
}

// ReportEstablished asks the pilot of an aircraft cleared for an approach
// to report established on it. One that already is reports so at once.
func (s *Sim) ReportEstablished(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if !ac.Nav.Approach.EffectivelyCleared() {
				return speech.MakeUnableIntent("we're not cleared for an approach")
			}
			if ac.Nav.EstablishedOnApproach() {
				return ac.establishedReport()
			}
			ac.Instructions.ReportEstablished = true
			return speech.EstablishedIntent{}
		})
}

// establishedReport is a pilot's report that they are established on the
// approach they are cleared for.
func (ac *Aircraft) establishedReport() speech.EstablishedIntent {
	e := speech.EstablishedIntent{Established: true}
	if appr := ac.Nav.Approach.Assigned; appr != nil {
		e.Localizer = appr.Type.HasLocalizer()
		e.Final = appr.Type != av.VisualApproach && appr.Type != av.ChartedVisualApproach
	}
	return e
}

// checkReportEstablished has a pilot who was asked to report established
// call the controller once they are. A cancelled clearance cancels the
// request.
func (s *Sim) checkReportEstablished(ac *Aircraft) {
	if !ac.Instructions.ReportEstablished {
		return
	}
	if !ac.Nav.Approach.EffectivelyCleared() {
		ac.Instructions.ReportEstablished = false
	} else if ac.Nav.EstablishedOnApproach() {
		ac.Instructions.ReportEstablished = false
		s.enqueuePilotTransmission(ac.ADSBCallsign, TCP(ac.ControllerFrequency), PendingTransmissionEstablished)
	}
}

// InterceptApproach has the aircraft intercept the approach it expects. One
// that was told to expect a runway (RWY) and no approach first expects the
// approach that runwayInterceptApproach finds: "expect runway 28R ...
// intercept the localizer".
func (s *Sim) InterceptApproach(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if rwy := ac.Nav.Approach.ExpectedRunway; ac.Nav.Approach.Assigned == nil && rwy != "" {
				id := s.runwayInterceptApproach(ac, rwy)
				if id == "" {
					return speech.MakeUnableIntent("unable. We don't have an approach to runway " + string(rwy))
				}
				ap := s.State.Airports[ac.ArrivalAirport]
				if intent := ac.ExpectApproach(id, ap, !s.towerOperating(ac.ArrivalAirport)); ac.Nav.Approach.Assigned == nil {
					return intent
				}
			}
			return ac.InterceptApproach()
		})
}

// runwayInterceptApproach returns the approach that a pilot who expects
// runway and no approach intercepts when told to intercept the localizer
// or the approach: one flown on a localizer to the runway, an ILS before a
// localizer and a localizer before an LDA, and otherwise the approach that
// choosePilotsApproach finds. It returns "" if there is none.
func (s *Sim) runwayInterceptApproach(ac *Aircraft, runway av.RunwayID) string {
	ap := s.State.Airports[ac.ArrivalAirport]
	if ap == nil {
		return ""
	}
	preference := []av.ApproachType{av.ILSApproach, av.LocalizerApproach, av.LDAApproach}
	best := ""
	for _, id := range slices.Sorted(maps.Keys(ap.Approaches)) {
		appr := ap.Approaches[id]
		if appr.Runway != runway || !appr.Type.HasLocalizer() {
			continue
		}
		if best == "" || slices.Index(preference, appr.Type) < slices.Index(preference, ap.Approaches[best].Type) {
			best = id
		}
	}
	if best != "" {
		return best
	}
	return s.choosePilotsApproach(ac, runway, "")
}

// InterceptNamedApproach has the aircraft expect the approach, unless it
// already does, and intercept it: "intercept the RNAV runway 15R approach".
func (s *Sim) InterceptNamedApproach(tcw TCW, callsign av.ADSBCallsign, approach string) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			ap := s.State.Airports[ac.ArrivalAirport]
			ea, unable := ac.Nav.ResolveApproach(ap, approach)
			if unable != nil {
				return unable
			}
			if ac.Nav.Approach.Assigned != ea.Approach {
				if intent := ac.ExpectApproach(approach, ap, !s.towerOperating(ac.ArrivalAirport)); ac.Nav.Approach.Assigned != ea.Approach {
					return intent
				}
			}
			return ac.InterceptApproach()
		})
}

func (s *Sim) CancelApproachClearance(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			intent := ac.CancelApproachClearance()
			s.dropVoidAirportSwitch(ac)
			return intent
		})
}

// recentApproachTrafficInSightForRunway returns the traffic most recently
// reported in sight by ac that is landing the same runway at the same airport,
// together with ac's sighting of it. The pilot keeps it for as long as they can
// still see it out the window, however long ago the controller called it.
func (s *Sim) recentApproachTrafficInSightForRunway(ac *Aircraft, runway av.RunwayID) (*Aircraft, *SeenAircraft) {
	for i := len(ac.Sightings.Traffic) - 1; i >= 0; i-- {
		seen := &ac.Sightings.Traffic[i]
		traffic, ok := s.Aircraft[seen.Callsign]
		if !ok || !traffic.Nav.Approach.Cleared || traffic.Nav.Approach.Assigned == nil {
			continue
		}
		if traffic.ArrivalAirport != ac.ArrivalAirport {
			continue
		}
		if !ac.canSeeTraffic(traffic) {
			continue
		}
		if av.RunwayID(traffic.Nav.Approach.Assigned.Runway).SameRunway(av.RunwayID(runway)) {
			return traffic, seen
		}
	}
	return nil, nil
}

// requestApproachAtSpawn has an IFR arrival to an airport without an
// operating tower that starts out on a human controller's frequency expect
// the approach it would ask for: it never calls to ask.
func (s *Sim) requestApproachAtSpawn(ac *Aircraft) {
	if ac.FlightRules != av.FlightRulesIFR || !s.landingWithoutTower(ac) || ac.ControllerFrequency == "" ||
		s.isVirtualController(ac.ControllerFrequency) || ac.Nav.Approach.Assigned != nil {
		return
	}
	if ac.ApproachRequest, _ = s.requestedApproach(ac); ac.ApproachRequest != "" {
		s.expectApproachRequest(ac)
	}
}

// requestApproachOnContact decides the approach that an arrival checking in
// with tcp asks for, and reports whether it asks for one. An IFR arrival to
// an airport without an operating tower asks in its arrival's call (see
// callsAsArrival), unless it already expects an approach.
func (s *Sim) requestApproachOnContact(ac *Aircraft, tcp TCP, fromPos ControlPosition) bool {
	if ac.FlightRules != av.FlightRulesIFR || ac.Nav.Approach.Assigned != nil || !s.landingWithoutTower(ac) ||
		!s.callsAsArrival(ac, tcp, fromPos) {
		return false
	}
	if ac.ApproachRequest == "" {
		ac.ApproachRequest, _ = s.requestedApproach(ac)
	}
	return ac.ApproachRequest != ""
}

// expectApproachRequest has the pilot expect the approach they request;
// the controller who hears the request need not say to expect it.
func (s *Sim) expectApproachRequest(ac *Aircraft) {
	if ap := s.State.Airports[ac.ArrivalAirport]; ap != nil {
		ac.ExpectApproach(ac.ApproachRequest, ap, !s.towerOperating(ac.ArrivalAirport))
	}
}

// addApproachRequest adds the pilot's request for their approach to what
// they say on first contact: "request the RNAV 20 into Meriden".
func (s *Sim) addApproachRequest(rt *speech.RadioTransmission, ac *Aircraft) {
	req := s.approachRequestIntent(ac)
	if req.ToAirport {
		rt.Add("[request the|looking for the|we'd like the] "+speech.VisualApproachToAirport+" [into|at] {airport}",
			ac.ArrivalAirport)
	} else if req.Approach != "" {
		rt.Add("[request the|looking for the|we'd like the|] {appr} [into|at] {airport}", req.Approach, ac.ArrivalAirport)
	}
}

// approachRequestIntent returns the pilot's request for the approach that
// they ask for (ApproachRequest), which names no approach if the airport
// has none by its id. A visual approach to an airport without an operating
// tower is to the airport, not a runway (7110.65 7-4-3c4).
func (s *Sim) approachRequestIntent(ac *Aircraft) speech.ApproachRequestIntent {
	if rwy, ok := strings.CutPrefix(ac.ApproachRequest, "_VIS"); ok {
		return speech.ApproachRequestIntent{
			Approach:  "Visual Approach Runway " + rwy,
			ToAirport: !s.towerOperating(ac.ArrivalAirport),
		}
	}
	if ap := s.State.Airports[ac.ArrivalAirport]; ap != nil {
		if appr, ok := ap.Approaches[ac.ApproachRequest]; ok {
			return speech.ApproachRequestIntent{Approach: appr.FullName}
		}
	}
	return speech.ApproachRequestIntent{}
}

// requestedApproach returns the scenario id and the full name of the
// approach a pilot asks for: one to a runway in use for arrivals, or a
// visual approach to one if the weather allows it. If there is none, as in
// instrument conditions with only visual approaches to the runways in use,
// the pilot asks for an instrument approach to another runway. Pilots mostly
// ask for an ILS or a visual, less often for an RNAV, and rarely for
// anything else. A pilot asked again asks for the same approach. It returns
// "" if there is none.
func (s *Sim) requestedApproach(ac *Aircraft) (id, name string) {
	ap := s.State.Airports[ac.ArrivalAirport]
	if ap == nil {
		return "", ""
	}
	weight := func(t av.ApproachType) int {
		switch t {
		case av.ILSApproach, av.VisualApproach, av.ChartedVisualApproach:
			return 6
		case av.RNAVApproach:
			return 3
		default:
			return 1
		}
	}
	type option struct {
		id, name string
		weight   int
	}
	var options []option
	vmc := s.airportIsVMC(ac.ArrivalAirport)
	runways := s.State.ActiveArrivalRunways(ac.ArrivalAirport)
	if vmc {
		for _, rwy := range runways {
			options = append(options, option{"_VIS" + string(rwy), "Visual Approach Runway " + string(rwy),
				weight(av.VisualApproach)})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(ap.Approaches)) {
		appr := ap.Approaches[id]
		visual := appr.Type == av.VisualApproach || appr.Type == av.ChartedVisualApproach
		if slices.Contains(runways, appr.Runway) && (vmc || !visual) {
			options = append(options, option{id, appr.FullName, weight(appr.Type)})
		}
	}
	// With no approach to a runway in use that the weather allows, the
	// pilot asks for an instrument approach to another runway.
	if len(options) == 0 {
		for _, id := range slices.Sorted(maps.Keys(ap.Approaches)) {
			if appr := ap.Approaches[id]; appr.Type != av.VisualApproach && appr.Type != av.ChartedVisualApproach {
				options = append(options, option{id, appr.FullName, weight(appr.Type)})
			}
		}
	}
	slices.SortStableFunc(options, func(a, b option) int { return strings.Compare(a.name, b.name) })

	h := fnv.New64a()
	h.Write([]byte(ac.ADSBCallsign))
	o, _ := rand.SampleWeighted(rand.New(h.Sum64()), options, func(o option) int { return o.weight })
	return o.id, o.name
}
