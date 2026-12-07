// sim/strips.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"log/slog"

	av "github.com/mmp/vice/aviation"
)

// allocateStripCID picks a random free CID in 000-999 and marks it used.
func (s *Sim) allocateStripCID() int {
	if len(s.AvailableStripCIDs) > 0 {
		cid := s.AvailableStripCIDs[0]
		s.AvailableStripCIDs = s.AvailableStripCIDs[1:]
		return cid
	}
	return s.Rand.Intn(1000)
}

// freeStripCID releases a CID back to the pool.
func (s *Sim) freeStripCID(cid int) {
	s.AvailableStripCIDs = append(s.AvailableStripCIDs, cid)
}

// printsFlightStrip reports whether the flight gets a flight strip: IFR
// flights and VFR departures that aren't local do. None does if it departs an
// airport that doesn't print departure strips or arrives at one that doesn't
// print arrival strips. The airports decide rather than the type of flight,
// since a departure to a nearby airport may be handled as an arrival.
func (s *Sim) printsFlightStrip(fp *FlightPlan) bool {
	if fp.Rules != av.FlightRulesIFR && (fp.PlanType == LocalNonEnroute || fp.TypeOfFlight != av.FlightTypeDeparture) {
		return false
	}
	if ap, ok := s.State.Airports[fp.DepartureAirport]; ok && ap.PrintDepartureStrips != nil && !*ap.PrintDepartureStrips {
		return false
	}
	if ap, ok := s.State.Airports[fp.ArrivalAirport]; ok && ap.PrintArrivalStrips != nil && !*ap.PrintArrivalStrips {
		return false
	}
	return true
}

// giveFlightStrip moves the flight's strip to a human position, printing the
// strip first if the flight doesn't have one yet. Virtual positions never get
// strips.
func (s *Sim) giveFlightStrip(fp *FlightPlan, tcp ControlPosition) {
	if !s.ScenarioDefaultConsolidation.IsHumanPosition(tcp) || !s.printsFlightStrip(fp) {
		return
	}
	if fp.StripOwner == "" {
		fp.StripCID = s.allocateStripCID()
		s.lg.Debug("created flight strip", slog.String("acid", string(fp.ACID)), slog.String("owner", string(tcp)))
	}
	fp.StripOwner = tcp
}

// printDepartureStrip gives a departure's strip to its controller as it
// starts its takeoff roll. A departure that starts out with a virtual
// controller gets its strip when that controller hands it off instead.
func (s *Sim) printDepartureStrip(ac *Aircraft) {
	if fp := s.aircraftFlightPlan(ac); fp != nil {
		s.giveFlightStrip(fp, fp.TrackingController)
	}
}

// handOffFlightStrip gives the strip to the position that a virtual
// controller is handing the track to. Human controllers push their own
// strips, or the strip goes along when they switch the aircraft's frequency.
func (s *Sim) handOffFlightStrip(fp *FlightPlan, toTCP TCP) {
	if s.isVirtualController(fp.TrackingController) {
		s.giveFlightStrip(fp, toTCP)
	}
}

// flightStripACIDsForTCW returns the ACIDs of all flight plans with strips
// owned by TCPs controlled by the given TCW.
func (s *Sim) flightStripACIDsForTCW(tcw TCW) []ACID {
	var result []ACID
	for _, ac := range s.Aircraft {
		if ac.IsAssociated() && s.State.TCWControlsPosition(tcw, ac.FlightPlan.StripOwner) {
			result = append(result, ac.FlightPlan.ACID)
		}
	}
	for _, fp := range s.STARSComputer.FlightPlans {
		if s.State.TCWControlsPosition(tcw, fp.StripOwner) {
			result = append(result, fp.ACID)
		}
	}
	return result
}

// PushFlightStrip moves a flight strip to the given TCP.
func (s *Sim) PushFlightStrip(tcw TCW, acid ACID, toTCP TCP) error {
	fp, _, _ := s.getFlightPlanForACID(acid)
	if fp == nil || !s.State.TCWControlsPosition(tcw, fp.StripOwner) {
		return ErrNoMatchingFlight
	}

	fp.StripOwner = ControlPosition(toTCP)
	s.publish()
	return nil
}

// AnnotateFlightStrip updates the annotations on a flight strip.
func (s *Sim) AnnotateFlightStrip(tcw TCW, acid ACID, annotations [9]string) error {
	fp, _, _ := s.getFlightPlanForACID(acid)
	if fp == nil || !s.State.TCWControlsPosition(tcw, fp.StripOwner) {
		return ErrNoMatchingFlight
	}

	fp.StripAnnotations = annotations
	s.publish()
	return nil
}
