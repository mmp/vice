// sim/goaround.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"cmp"
	"fmt"
	"log/slog"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// GoAround is the go-around state of an aircraft that the sim and the
// tower decide: whether the pilot plans to go around, the tower's spacing
// decisions, and what the pilot reports after a go-around.
type GoAround struct {
	// Distance is the distance from the end of the approach at which the
	// aircraft goes around; nil if it does not plan to.
	Distance *float32
	// SentForSpacing is set when tower sends the aircraft around for
	// spacing. It affects the contact message.
	SentForSpacing bool
	// SpacingDeclined is set when a spacing check rolled "no go-around".
	// It prevents a new roll on every tick.
	SpacingDeclined bool
	// OnRunwayHeading is set when the pilot or the tower started a
	// go-around on runway heading instead of an assigned heading. Only
	// such a go-around has the pilot report it.
	OnRunwayHeading bool
}

// GoAround has an aircraft that is cleared for an approach go around. It stays
// on the controller's frequency.
func (s *Sim) GoAround(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if !ac.Nav.Approach.Cleared {
				return speech.MakeUnableIntent("unable. We're not cleared for an approach")
			}
			proc := s.getGoAroundProcedureForAircraft(ac)
			// An aircraft far out on the approach can be above the
			// procedure's altitude; it doesn't descend to go around.
			altitude := max(float32(proc.Altitude), 100*math.Round(ac.Altitude()/100))
			s.cancelFutureFrequencyChange(callsign)
			s.startGoAround(ac, proc, altitude, "")
			return speech.GoAroundIntent{}
		})
}

// goAround has the aircraft go around on the pilot's or the tower's
// initiative and contact the go-around controller at the end of the runway.
func (s *Sim) goAround(ac *Aircraft) {
	if ac.Nav.Approach.Assigned == nil {
		s.lg.Warn("goAround called without assigned approach",
			slog.String("callsign", string(ac.ADSBCallsign)))
		return
	}

	proc := s.getGoAroundProcedureForAircraft(ac)
	contact := proc.HandoffController
	if contact == "" {
		contact = s.getGoAroundController(ac)
	}
	ac.GoAround.OnRunwayHeading = proc.IsRunwayHeading
	s.startGoAround(ac, proc, float32(proc.Altitude), contact)
}

// startGoAround has the aircraft fly the go-around procedure at the given
// altitude. At the end of the runway, it contacts the given controller,
// unless that is empty.
func (s *Sim) startGoAround(ac *Aircraft, proc *GoAroundProcedure, altitude float32, contact TCP) {
	approach := ac.Nav.Approach.Assigned
	airport := ac.ArrivalAirport
	runway := approach.Runway

	ac.Instructions.WentAround = true
	ac.Instructions.SentToAirportFrequency = false
	ac.AskedForAirportFrequency = false
	ac.GoAround.SpacingDeclined = false

	// Waypoint at the opposite threshold recording who to contact when it's reached.
	wp := av.Waypoint{
		Location:       approach.OppositeThreshold,
		Flags:          av.WaypointFlagFlyOver | av.WaypointFlagHasAltRestriction,
		AltRestriction: av.MakeAtAltitudeRestriction(altitude),
		Extra: &av.WaypointExtra{
			ActionGroups: []av.WaypointActionGroup{{Actions: av.WaypointActions{
				Heading:                   av.WaypointHeadingAction{Heading: int16(proc.Heading)},
				GoAroundContactController: contact,
			}}},
		},
	}

	ac.Nav.GoAroundWithProcedure(altitude, wp)

	holdRunways := append([]av.RunwayID{runway}, proc.HoldDepartures...)
	if contact == "" {
		contact = TCP(ac.ControllerFrequency)
	}
	s.holdDeparturesForGoAround(airport, holdRunways, contact)
}

// getGoAroundController returns the TCP that handles a go-around for the given
// aircraft: the go_around_assignments for its airport and runway or for its
// airport, else the [XYZ, *] fix-pair departure rule (STARS) or
// departure_assignments (ERAM), else the controller tracking it. Its frequency
// is the last resort, since after "contact tower" that is the tower's, which
// no controller in the sim works.
func (s *Sim) getGoAroundController(ac *Aircraft) TCP {
	airport := ac.ArrivalAirport
	var runway av.RunwayID
	if ac.Nav.Approach.Assigned != nil {
		runway = ac.Nav.Approach.Assigned.Runway
	}

	// Check go_around_assignments for specific runway
	if runway != "" {
		if tcp, ok := s.GoAroundAssignments[string(airport)+"/"+string(runway)]; ok {
			return tcp
		}
		if base := runway.Base(); base != runway {
			if tcp, ok := s.GoAroundAssignments[string(airport)+"/"+string(base)]; ok {
				return tcp
			}
		}
	}

	// Check go_around_assignments for airport
	if tcp, ok := s.GoAroundAssignments[string(airport)]; ok {
		return tcp
	}

	if cfg := s.State.FacilityAdaptation.FixPairConfiguration; cfg != nil {
		if tcp, ok := cfg.GoAroundTCP(airport, s.State.ConfigurationId); ok {
			if _, ok := s.ControlPositions[tcp]; ok {
				return tcp
			}
		}
	} else if tcp := s.GetDepartureController(airport, runway, ""); tcp != "" {
		return tcp
	}

	fp := ac.FlightPlan
	if fp == nil {
		fp = s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
	}
	if fp != nil && fp.TrackingController != "" {
		return fp.TrackingController
	}

	return TCP(ac.ControllerFrequency)
}

// holdDeparturesForGoAround sets GoAroundHoldUntil on the specified runways and
// posts a status message to the go-around controller.
func (s *Sim) holdDeparturesForGoAround(airport av.ICAOAirportCode, holdRunways []av.RunwayID, goAroundTCP TCP) {
	// Without an operating tower, nobody holds the departures: the pilots
	// sort it out on the advisory frequency.
	if len(holdRunways) == 0 || !s.towerOperating(airport) {
		return
	}

	depState, ok := s.DepartureState[airport]
	if !ok {
		return
	}

	holdUntil := s.State.SimTime.Add(time.Minute)

	// Set the hold state on matching runways
	for rwy, state := range depState {
		rwyBase := rwy.Base()
		for _, holdRwy := range holdRunways {
			if rwyBase == holdRwy.Base() {
				state.GoAroundHoldUntil = holdUntil
				s.lg.Info("holding departures on runway due to go-around",
					slog.String("airport", string(airport)), slog.String("runway", string(rwyBase)))
			}
		}
	}

	s.eventStream.Post(Event{
		Type:         StatusMessageEvent,
		ToController: ControlPosition(goAroundTCP),
		WrittenText:  fmt.Sprintf("%s DEPARTURES HELD FOR 1 MINUTE", airport),
	})
}

// getGoAroundProcedureForAircraft returns the go-around procedure defined for the
// aircraft's arrival airport/runway, if one exists in the scenario's arrival_runways.
func (s *Sim) getGoAroundProcedureForAircraft(ac *Aircraft) *GoAroundProcedure {
	airport := ac.ArrivalAirport
	runway := ac.Nav.Approach.Assigned.Runway

	// Find matching arrival runway with a go-around procedure
	for _, ar := range s.State.ArrivalRunways {
		if ar.Airport == airport && ar.Runway.Base() == runway && ar.GoAround != nil {
			return ar.GoAround
		}
	}

	approach := ac.Nav.Approach.Assigned
	return &GoAroundProcedure{
		Heading:           int(math.TrueToMagnetic(approach.RunwayHeading(), s.State.MagneticVariation) + 0.5),
		IsRunwayHeading:   true,
		Altitude:          1000 * int((ac.Nav.FlightState.ArrivalAirportElevation+2500)/1000),
		HandoffController: s.getGoAroundController(ac),
	}
}

// checkFinalApproachSpacing checks for spacing violations between IFR aircraft
// on the same final approach and triggers go-arounds when separation is insufficient.
func (s *Sim) checkFinalApproachSpacing() {
	if !s.State.LaunchConfig.EnableTowerGoArounds {
		return
	}

	// Group IFR aircraft with assigned approaches by airport/runway. The
	// aircraft and runways are both taken in order: a spacing bust may be
	// settled with a random draw, and they have to come in the same order
	// each run for the same aircraft to get the same draw.
	aircraftByRunway := make(map[string][]*Aircraft)
	for ac := range util.SortedMapValues(s.Aircraft) {
		// Only tower sends aircraft around, so only ones on its frequency;
		// don't include ones that have already been sent around
		// since presumably we'll have vertical separation soon if not already.
		if ac.Nav.Approach.Assigned != nil && ac.ControllerFrequency == towerFrequency && !s.landingWithoutTower(ac) &&
			!ac.GoAround.SentForSpacing {
			key := string(ac.ArrivalAirport) + "/" + string(ac.Nav.Approach.Assigned.Runway)
			aircraftByRunway[key] = append(aircraftByRunway[key], ac)
		}
	}

	for _, aircraft := range util.SortedMap(aircraftByRunway) {
		// Sort by distance to threshold (closest first)
		airport, rwy := aircraft[0].ArrivalAirport, aircraft[0].Nav.Approach.Assigned.Runway
		threshold := aircraft[0].Nav.Approach.Assigned.Threshold
		slices.SortStableFunc(aircraft, func(a, b *Aircraft) int {
			return cmp.Compare(math.NMDistance2LL(a.Position(), threshold),
				math.NMDistance2LL(b.Position(), threshold))
		})

		// Check each adjacent pair
		for i := 1; i < len(aircraft); i++ {
			front, trailing := aircraft[i-1], aircraft[i]

			// Get required separation
			eligible25nm := s.State.IsReducedSeparationEnabled(airport, rwy) &&
				math.NMDistance2LL(trailing.Position(), threshold) < av.ReducedSeparationDistance &&
				trailing.OnApproach(false) && front.OnApproach(false)
			reqSep := av.CWTApproachSeparation(front.CWT(), trailing.CWT(), eligible25nm)

			actualSep := math.NMDistance2LL(front.Position(), trailing.Position())

			majorBust := actualSep < reqSep*0.8
			minorBust := actualSep < reqSep*0.9

			// >20% violation: always go around
			// >10% but <=20% violation: 50% chance (one-time roll); skip check if already declined
			issueGoAround := majorBust || (minorBust && !trailing.GoAround.SpacingDeclined && s.Rand.Float32() < 0.5)
			if issueGoAround {
				s.goAroundForSpacing(trailing)
			} else if minorBust {
				trailing.GoAround.SpacingDeclined = true
			}
		}
	}
}

// goAroundForSpacing initiates a tower-commanded go-around for spacing violations.
func (s *Sim) goAroundForSpacing(ac *Aircraft) {
	ac.GoAround.SentForSpacing = true
	s.goAround(ac)
}

// GoAroundProcedure defines go-around parameters for a specific arrival runway.
type GoAroundProcedure struct {
	Heading           int           `json:"heading"` // degrees 1-360; 0 (or unset) means runway heading
	IsRunwayHeading   bool          // true when heading was 0 (runway heading) before resolution
	Altitude          int           `json:"altitude"`           // feet, e.g., 2000, 3000
	HandoffController TCP           `json:"handoff_controller"` // TCP (e.g., "1D")
	HoldDepartures    []av.RunwayID `json:"hold_departures"`    // runways to hold, empty = no holds
}
