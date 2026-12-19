// sim/launch.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// LaunchFlight identifies the flight a launch control slot is showing; the
// launch and recycle RPCs pass it back. A callsign alone is ambiguous: a
// turnaround flies it in both directions, and real traffic can fly it more
// than once a day, so the direction and the flight data's day and minute pin
// down which queued flight is meant. Day and Minute are zero for sampled
// scenario flights, which are unique by callsign. Runway is the departure
// slot's runway: a published flight may fit more than one, and it launches
// from the one whose slot was clicked.
type LaunchFlight struct {
	VFRRouteAirport av.ICAOAirportCode // Set for a specific scenario route.
	VFRRouteIndex   int
	Callsign        av.ADSBCallsign
	Departure       bool
	Runway          av.RunwayID
	Day             uint16
	Minute          int

	// AircraftTypeOverride replaces the aircraft type the slot's pending
	// flight was sampled with. It is empty for ordinary launches; facility
	// engineering sets it to fly a procedure with a particular aircraft's
	// performance. The type still has to have a route to the flight's exit,
	// so an override the departure can't be flown with is an error.
	AircraftTypeOverride string

	// ImmediateTakeoff starts a departure rolling the moment it is launched,
	// with none of the wait at the gate, the hold for release, or the
	// departure sequence it would otherwise spend minutes in. Facility
	// engineering launches one aircraft at a time to watch it fly a
	// procedure, where all of that is beside the point.
	ImmediateTakeoff bool
}

// DepartureLaunchSlot is one departure slot in the launch control window,
// with the pending flight if one is ready; Callsign is empty when none is.
// Scenario slots are per (airport, runway, category); published traffic flies
// whatever category its data holds, so its slots are per runway with Category
// empty. VFR slots are per airport, marked by Rules.
type DepartureLaunchSlot struct {
	LaunchFlight
	Airport      av.ICAOAirportCode
	Category     string
	Rules        av.FlightRules
	AircraftType string
	Exit         string
	Destination  av.ICAOAirportCode
	Position     math.Point2LL
}

// InboundLaunchSlot is one arrival or overflight slot; Airport is
// "overflights" for overflight slots, matching InboundFlowRates.
type InboundLaunchSlot struct {
	LaunchFlight
	Group        string
	Airport      string
	AircraftType string
	Position     math.Point2LL
}

// refillPendingLaunches keeps a sampled flight ready in each manual launch
// slot that draws from the scenario's own traffic: scenario IFR slots, VFR
// slots, and overflight slots. Published slots need no filling--they show the
// schedule's queue heads. Pending flights are identities only; nothing is
// allocated until they launch, so they can be discarded freely.
func (s *Sim) refillPendingLaunches() {
	lc := &s.State.LaunchConfig
	now := s.State.SimTime

	if lc.DepartureMode == LaunchManual {
		if lc.TrafficSource == TrafficSourceScenario {
			if s.PendingDepartures == nil {
				s.PendingDepartures = make(map[string]*ScheduledDeparture)
			}
			for _, airport := range util.SortedMapKeys(lc.DepartureRates) {
				for _, runway := range util.SortedMapKeys(lc.DepartureRates[airport]) {
					for _, category := range util.SortedMapKeys(lc.DepartureRates[airport][runway]) {
						key := string(airport) + "/" + string(runway) + "/" + category
						if s.PendingDepartures[key] == nil {
							if e, ok := s.sampleScenarioDeparture(airport, runway, category, now); ok {
								s.PendingDepartures[key] = &e
							}
						}
					}
				}
			}
		}

		if s.PendingVFR == nil {
			s.PendingVFR = make(map[av.ICAOAirportCode]*Aircraft)
		}
		// Initialized separately: PendingVFR is serialized and the retry
		// timers are not, so a reloaded sim arrives with only the former.
		if s.vfrSampleRetries == nil {
			s.vfrSampleRetries = make(map[av.ICAOAirportCode]vfrRetry)
		}
		for _, airport := range util.SortedMapKeys(lc.VFRAirportRates) {
			retry := s.vfrSampleRetries[airport]
			if s.PendingVFR[airport] != nil || now.Before(retry.next) {
				continue
			}
			ac, err := s.sampleVFRDeparture(airport)
			if ac != nil {
				s.PendingVFR[airport] = ac
				delete(s.vfrSampleRetries, airport)
				continue
			}
			// The slider does not set the rate of manual launches, so the
			// interval comes from the airport's own rate.
			ap, _ := s.currentVFRTraffic().departing(airport)
			wait := vfrRetryWait(err, randomWait(ap.rate, false, s.Rand), &retry.wait)
			retry.next = now.Add(wait)
			s.vfrSampleRetries[airport] = retry
		}
	}

	if lc.ArrivalMode == LaunchManual && lc.TrafficSource == TrafficSourceScenario {
		if s.PendingArrivals == nil {
			s.PendingArrivals = make(map[string]*ScheduledArrival)
		}
		for _, group := range util.SortedMapKeys(lc.InboundFlowRates) {
			for _, airport := range util.SortedMapKeys(lc.InboundFlowRates[group]) {
				if airport == "overflights" {
					continue
				}
				key := group + "/" + airport
				if s.PendingArrivals[key] == nil {
					if e, ok := s.sampleScenarioArrival(group, av.ICAOAirportCode(airport), now); ok {
						s.PendingArrivals[key] = &e
					}
				}
			}
		}
	}

	if lc.OverflightMode == LaunchManual {
		if s.PendingOverflights == nil {
			s.PendingOverflights = make(map[string]*ScheduledOverflight)
		}
		for _, group := range util.SortedMapKeys(lc.InboundFlowRates) {
			if _, ok := lc.InboundFlowRates[group]["overflights"]; !ok {
				continue
			}
			if s.PendingOverflights[group] == nil {
				if e, ok := s.sampleScenarioOverflight(group, now); ok {
					s.PendingOverflights[group] = &e
				}
			}
		}
	}
}

// currentLaunchSlots returns the launch control slots for the current
// publication generation, rebuilding them when the sim has changed since they
// were last built.
func (s *Sim) currentLaunchSlots() ([]DepartureLaunchSlot, []InboundLaunchSlot) {
	if !s.launchSlotsBuilt || s.launchSlotGen != s.pubGen {
		s.launchDepartureSlots, s.launchInboundSlots = s.buildLaunchSlots()
		s.launchSlotGen, s.launchSlotsBuilt = s.pubGen, true
	}
	return s.launchDepartureSlots, s.launchInboundSlots
}

// buildLaunchSlots enumerates the launch control slots for whichever kinds
// are in manual mode and fills each with its pending flight: the sampled
// pending entry for scenario and VFR slots, the schedule's next queued flight
// for published slots.
func (s *Sim) buildLaunchSlots() ([]DepartureLaunchSlot, []InboundLaunchSlot) {
	lc := &s.State.LaunchConfig
	var departures []DepartureLaunchSlot
	var inbounds []InboundLaunchSlot

	if lc.DepartureMode == LaunchManual {
		if lc.TrafficSource == TrafficSourceScenario {
			for _, airport := range util.SortedMapKeys(lc.DepartureRates) {
				for _, runway := range util.SortedMapKeys(lc.DepartureRates[airport]) {
					for _, category := range util.SortedMapKeys(lc.DepartureRates[airport][runway]) {
						slot := DepartureLaunchSlot{
							LaunchFlight: LaunchFlight{Departure: true, Runway: runway},
							Airport:      airport,
							Category:     category,
							Rules:        av.FlightRulesIFR,
							Position:     departureStartPosition(airport, runway),
						}
						if e := s.PendingDepartures[string(airport)+"/"+string(runway)+"/"+category]; e != nil {
							slot.Callsign = av.ADSBCallsign(e.Callsign)
							slot.AircraftType = e.AircraftType
							if ap := s.State.Airports[airport]; ap != nil &&
								e.DepartureIndex >= 0 && e.DepartureIndex < len(ap.Departures) {
								slot.Exit = string(ap.Departures[e.DepartureIndex].Exit)
							}
						}
						departures = append(departures, slot)
					}
				}
			}
		} else {
			for _, airport := range util.SortedMapKeys(lc.DepartureEnabled) {
				for _, runway := range util.SortedMapKeys(lc.DepartureEnabled[airport]) {
					categories := lc.enabledDepartureCategories(airport, runway)
					if len(categories) == 0 {
						continue
					}
					slot := DepartureLaunchSlot{
						LaunchFlight: LaunchFlight{Departure: true, Runway: runway},
						Airport:      airport,
						Rules:        av.FlightRulesIFR,
						Position:     departureStartPosition(airport, runway),
					}
					// The next queued flight this runway's gates fly; a flight
					// bound for another runway's gate is stepped over, as at
					// spawn.
					for i := range s.Schedule.Departures {
						e := &s.Schedule.Departures[i]
						if e.Source == TrafficSourceScenario || e.DepartureAirport != airport {
							continue
						}
						rwy, _, choice, err := s.State.resolvePublishedDepartureRunway(e,
							s.routedPairsIndex(), s.DepartureState[airport])
						if err != nil || rwy != runway {
							continue
						}
						slot.Callsign = av.ADSBCallsign(e.Callsign)
						slot.Day, slot.Minute = e.Day, e.Minute
						slot.AircraftType = e.AircraftType
						slot.Exit = string(choice.candidate.dep.Exit)
						break
					}
					departures = append(departures, slot)
				}
			}
		}

		for _, airport := range util.SortedMapKeys(lc.VFRAirportRates) {
			slot := DepartureLaunchSlot{
				LaunchFlight: LaunchFlight{Departure: true, Runway: s.State.VFRRunways[airport].Id},
				Airport:      airport,
				Rules:        av.FlightRulesVFR,
			}
			if ac := s.PendingVFR[airport]; ac != nil {
				slot.Callsign = ac.ADSBCallsign
				slot.AircraftType = ac.AircraftType
				slot.Destination = ac.ArrivalAirport
				slot.Position = ac.Position()
			}
			departures = append(departures, slot)
		}
	}

	if lc.ArrivalMode == LaunchManual {
		scenario := lc.TrafficSource == TrafficSourceScenario
		for _, group := range util.SortedMapKeys(lc.InboundFlowRates) {
			for _, airport := range util.SortedMapKeys(lc.InboundFlowRates[group]) {
				if airport == "overflights" {
					continue
				}
				if !scenario && !lc.InboundFlowEnabled[group][airport] {
					continue
				}
				slot := InboundLaunchSlot{Group: group, Airport: airport}
				if scenario {
					if e := s.PendingArrivals[group+"/"+airport]; e != nil {
						slot.Callsign = av.ADSBCallsign(e.Callsign)
						slot.AircraftType = e.AircraftType
						slot.Position = s.arrivalSpawnPosition(e)
					}
				} else if i := slices.IndexFunc(s.Schedule.Arrivals, func(e ScheduledArrival) bool {
					return e.Group == group && string(e.ArrivalAirport) == airport && e.DropReason == ""
				}); i != -1 {
					e := &s.Schedule.Arrivals[i]
					slot.Callsign = av.ADSBCallsign(e.Callsign)
					slot.Day, slot.Minute = e.Day, e.Minute
					slot.AircraftType = e.AircraftType
					slot.Position = s.arrivalSpawnPosition(e)
				}
				inbounds = append(inbounds, slot)
			}
		}
	}

	if lc.OverflightMode == LaunchManual {
		for _, group := range util.SortedMapKeys(lc.InboundFlowRates) {
			if _, ok := lc.InboundFlowRates[group]["overflights"]; !ok {
				continue
			}
			slot := InboundLaunchSlot{Group: group, Airport: "overflights"}
			if e := s.PendingOverflights[group]; e != nil {
				slot.Callsign = av.ADSBCallsign(e.Callsign)
				slot.AircraftType = e.AircraftType
				if flow, ok := s.State.InboundFlows[group]; ok &&
					e.Index >= 0 && e.Index < len(flow.Overflights) &&
					len(flow.Overflights[e.Index].Waypoints) > 0 {
					slot.Position = flow.Overflights[e.Index].Waypoints[0].Location
				}
			}
			inbounds = append(inbounds, slot)
		}
	}

	return departures, inbounds
}

// departureStartPosition returns where departures from the runway start
// their takeoff roll.
func departureStartPosition(airport av.ICAOAirportCode, runway av.RunwayID) math.Point2LL {
	if rwy, ok := av.LookupRunway(db.Lookups{}, airport, runway.Base()); ok {
		return rwy.Start
	}
	return math.Point2LL{}
}

func (s *Sim) arrivalSpawnPosition(e *ScheduledArrival) math.Point2LL {
	if flow, ok := s.State.InboundFlows[e.Group]; ok && e.Index >= 0 && e.Index < len(flow.Arrivals) {
		if first, ok := flow.Arrivals[e.Index].FirstWaypoint(); ok {
			return first.Location
		}
	}
	return math.Point2LL{}
}

// LaunchAircraft launches the flight a launch control slot is showing: the
// aircraft is created--resources and all--and enters the sim, and the slot
// refills. A published flight may launch ahead of its scheduled time.
func (s *Sim) LaunchAircraft(tcw TCW, flight LaunchFlight) error {
	// Refill the emptied slot in the same update, so it never shows blank.
	defer func() {
		s.refillPendingLaunches()
		s.publish()
	}()

	if flight.Departure {
		if airport := flight.VFRRouteAirport; airport != "" {
			ap := s.State.Airports[airport]
			i := flight.VFRRouteIndex
			if ap == nil || i < 0 || i >= len(ap.VFR.Routes) {
				return ErrNoMatchingFlight
			}
			r := ap.VFR.Routes[i]
			for _, location := range []av.ICAOAirportCode{airport, r.Destination} {
				if !s.airportIsVMC(location) {
					return fmt.Errorf("%s: weather does not permit a VFR departure", location)
				}
			}
			ac, err := s.createUncontrolledVFRDeparture(airport, r.Destination, r.Fleet, r.Waypoints, s.currentCallsigns(), flight.AircraftTypeOverride)
			if err != nil {
				return fmt.Errorf("%s route %q: %w", airport, r.Name, err)
			}
			s.addAircraft(*ac)
			return nil
		}
		for key, ac := range s.PendingVFR {
			if ac.ADSBCallsign == flight.Callsign {
				delete(s.PendingVFR, key)
				s.addAircraft(*ac)
				return nil
			}
		}

		for key, e := range s.PendingDepartures {
			if av.ADSBCallsign(e.Callsign) == flight.Callsign {
				delete(s.PendingDepartures, key)
				dep := *e
				applyTypeOverride(&dep.ScheduledFlight, flight)
				ac, err := s.createScenarioIFRDeparture(dep)
				if err != nil {
					return err
				}
				s.launchDeparture(ac, e.Runway, flight)
				return nil
			}
		}

		if i := findScheduledPublished(s.Schedule.Departures,
			func(e *ScheduledDeparture) *ScheduledFlight { return &e.ScheduledFlight }, flight); i != -1 {
			e := s.Schedule.Departures[i]
			// The flight launches from the runway whose slot was clicked; it
			// may fit others too.
			categories := s.State.LaunchConfig.enabledDepartureCategories(e.DepartureAirport, flight.Runway)
			if len(categories) == 0 {
				return fmt.Errorf("%s/%s: runway is not launching departures",
					e.DepartureAirport, flight.Runway)
			}
			// A flight that can't be created is dropped, as it is when
			// launched automatically, so that the slot moves on.
			s.Schedule.Departures = deleteScheduledEntry(s.Schedule.Departures, i)
			ac, err := s.createPublishedIFRDeparture(e, flight.Runway, categories)
			if err != nil {
				return err
			}
			s.launchDeparture(ac, flight.Runway, flight)
			return nil
		}

		return ErrNoMatchingFlight
	}

	for key, e := range s.PendingArrivals {
		if av.ADSBCallsign(e.Callsign) == flight.Callsign {
			delete(s.PendingArrivals, key)
			arr := *e
			applyTypeOverride(&arr.ScheduledFlight, flight)
			ac, err := s.createScheduledArrival(arr)
			if err != nil {
				return err
			}
			s.launchInbound(arr.Group, ac)
			return nil
		}
	}

	for key, e := range s.PendingOverflights {
		if av.ADSBCallsign(e.Callsign) == flight.Callsign {
			delete(s.PendingOverflights, key)
			of := *e
			applyTypeOverride(&of.ScheduledFlight, flight)
			ac, err := s.createScheduledOverflight(of)
			if err != nil {
				return err
			}
			s.launchInbound(of.Group, ac)
			return nil
		}
	}

	if i := findScheduledPublished(s.Schedule.Arrivals,
		func(e *ScheduledArrival) *ScheduledFlight { return &e.ScheduledFlight }, flight); i != -1 {
		e := s.Schedule.Arrivals[i]
		// Dropped if it can't be created, as for a departure.
		s.Schedule.Arrivals = deleteScheduledEntry(s.Schedule.Arrivals, i)
		ac, err := s.createScheduledArrival(e)
		if err != nil {
			return err
		}
		s.launchInbound(e.Group, ac)
		return nil
	}

	return ErrNoMatchingFlight
}

func applyTypeOverride(f *ScheduledFlight, flight LaunchFlight) {
	if flight.AircraftTypeOverride != "" {
		f.AircraftType = flight.AircraftTypeOverride
	}
}

func (s *Sim) launchDeparture(ac *Aircraft, runway av.RunwayID, flight LaunchFlight) {
	if flight.ImmediateTakeoff {
		// Clearing the flag rather than releasing the aircraft is what keeps
		// it out of the release lists and the rest of the machinery a held
		// departure goes through; from here on it is an ordinary departure.
		ac.HoldForRelease = false
	} else if ac.FlightRules == av.FlightRulesIFR {
		s.decideRelease(ac)
	}
	if ac.HoldForRelease {
		// Clicking the launch slot stands in for the wait at the gate.
		s.addDepartureToPool(ac, runway, 0)
	} else {
		s.addAircraft(*ac)
		s.printDepartureStrip(ac)
	}
}

// RecycleLaunchAircraft discards the flight a launch control slot is showing
// so that the slot moves on to the next one. Nothing was allocated for it, so
// nothing is freed. Recycling a published flight removes it from the schedule
// and pulls the rest of its flow earlier by the gap it leaves, so that
// switching back to automatic launches doesn't sit through a hole.
func (s *Sim) RecycleLaunchAircraft(tcw TCW, flight LaunchFlight) error {
	// Refill the emptied slot in the same update, so it never shows blank.
	defer func() {
		s.refillPendingLaunches()
		s.publish()
	}()

	if flight.Departure {
		for key, ac := range s.PendingVFR {
			if ac.ADSBCallsign == flight.Callsign {
				delete(s.PendingVFR, key)
				return nil
			}
		}
		for key, e := range s.PendingDepartures {
			if av.ADSBCallsign(e.Callsign) == flight.Callsign {
				delete(s.PendingDepartures, key)
				return nil
			}
		}

		if i := findScheduledPublished(s.Schedule.Departures,
			func(e *ScheduledDeparture) *ScheduledFlight { return &e.ScheduledFlight }, flight); i != -1 {
			e := s.Schedule.Departures[i]
			// The recycled flight's flow is the clicked slot's runway: the
			// flights that runway's gates fly.
			categories := s.State.LaunchConfig.enabledDepartureCategories(e.DepartureAirport, flight.Runway)
			sameFlow := func(o *ScheduledDeparture) bool {
				if o.Source == TrafficSourceScenario || o.DepartureAirport != e.DepartureAirport {
					return false
				}
				if len(categories) == 0 {
					// The runway is no longer launching; treat the airport as one flow.
					return true
				}
				rwy, _, _, ferr := s.State.resolvePublishedDepartureRunway(o, s.routedPairsIndex(),
					s.DepartureState[o.DepartureAirport])
				return ferr == nil && rwy == flight.Runway
			}
			s.Schedule.Departures = removeScheduledAndShift(s.Schedule.Departures, i,
				func(o *ScheduledDeparture) *ScheduledFlight { return &o.ScheduledFlight }, sameFlow)
			s.Schedule.sortDepartures()
			return nil
		}

		return ErrNoMatchingFlight
	}

	for key, e := range s.PendingArrivals {
		if av.ADSBCallsign(e.Callsign) == flight.Callsign {
			delete(s.PendingArrivals, key)
			return nil
		}
	}
	for key, e := range s.PendingOverflights {
		if av.ADSBCallsign(e.Callsign) == flight.Callsign {
			delete(s.PendingOverflights, key)
			return nil
		}
	}

	if i := findScheduledPublished(s.Schedule.Arrivals,
		func(e *ScheduledArrival) *ScheduledFlight { return &e.ScheduledFlight }, flight); i != -1 {
		e := s.Schedule.Arrivals[i]
		s.Schedule.Arrivals = removeScheduledAndShift(s.Schedule.Arrivals, i,
			func(o *ScheduledArrival) *ScheduledFlight { return &o.ScheduledFlight },
			func(o *ScheduledArrival) bool {
				return o.Source != TrafficSourceScenario && o.Group == e.Group &&
					o.ArrivalAirport == e.ArrivalAirport
			})
		s.Schedule.sortArrivals()
		return nil
	}

	return ErrNoMatchingFlight
}

// removeScheduledAndShift removes entries[i] and pulls the later entries of
// its flow earlier by the gap between it and the next one, carrying the shift
// in SpawnOffset so a published rate-scale rewrite keeps it.
func removeScheduledAndShift[T any](entries []T, i int,
	flight func(*T) *ScheduledFlight, sameFlow func(*T) bool) []T {
	removed := flight(&entries[i]).SpawnTime
	var delta time.Duration
	for j := i + 1; j < len(entries); j++ {
		if sameFlow(&entries[j]) {
			delta = flight(&entries[j]).SpawnTime.Sub(removed)
			break
		}
	}

	kept := deleteScheduledEntry(entries, i)
	if delta > 0 {
		for j := i; j < len(kept); j++ {
			if sameFlow(&kept[j]) {
				f := flight(&kept[j])
				f.SpawnTime = f.SpawnTime.Add(-delta)
				f.SpawnOffset -= delta
			}
		}
	}
	return kept
}

// findScheduledPublished finds the published schedule entry a launch control
// slot is showing. The flight data's day and minute pick out the right one
// when the same callsign is flown more than once in the same direction; a
// slot gone stale--its flight launched or recycled by someone else--matches
// nothing rather than the wrong flight.
func findScheduledPublished[T any](entries []T, flightOf func(*T) *ScheduledFlight,
	flight LaunchFlight) int {
	return slices.IndexFunc(entries, func(e T) bool {
		f := flightOf(&e)
		return f.Source != TrafficSourceScenario && av.ADSBCallsign(f.Callsign) == flight.Callsign &&
			f.Day == flight.Day && f.Minute == flight.Minute
	})
}

// clearPendingLaunches discards every pending manual-launch flight; nothing
// was allocated for them. Called when launches switch back to automatic or
// the traffic source changes, so stale samples don't linger.
func (s *Sim) clearPendingLaunches() {
	s.PendingDepartures = nil
	s.PendingArrivals = nil
	s.PendingOverflights = nil
	s.PendingVFR = nil
	s.vfrSampleRetries = nil
}
