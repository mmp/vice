// sim/schedule.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/traffic"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

const (
	// scenarioScheduleHorizon is how much scenario-generated traffic the
	// schedule holds ahead of the sim's clock; consumption extends it as the
	// clock approaches its end.
	scenarioScheduleHorizon = 8 * time.Hour

	// scheduleExtendLead is how far before the schedule runs out it is
	// extended.
	scheduleExtendLead = time.Hour

	// callsignReuseWindow is how close together two scheduled flights may not
	// share a callsign. Flights further apart than this are two different
	// real-world flights; deduplicating across the whole schedule would starve
	// airlines specified with a fixed callsign.
	callsignReuseWindow = 3 * time.Hour

	// parkedSpawnDelay pushes a published flight's spawn far enough out that
	// it never comes due while its direction's rate scale is zero. The
	// schedule is the only copy of the flights, so they are parked rather
	// than dropped: raising the scale restores their times from the data.
	parkedSpawnDelay = 365 * 24 * time.Hour
)

// FlightSchedule is the authoritative pregenerated queue of the IFR traffic a
// sim will fly, serialized with it. All traffic sources feed it: scenario
// traffic is sampled ahead over scenarioScheduleHorizon, published (timetable
// or historical) traffic is queued in full when the sim is created. The slices
// are kept sorted by (SpawnTime, Callsign).
type FlightSchedule struct {
	Departures  []ScheduledDeparture
	Arrivals    []ScheduledArrival
	Overflights []ScheduledOverflight

	// ScenarioGeneratedUntil is how far the scenario-sourced entries reach;
	// consumption extends the schedule when the clock nears it.
	ScenarioGeneratedUntil Time
}

// ScheduledFlight is the identity and timing every queued entry carries. It
// holds no Aircraft and no allocated resources (squawk, flight plan, list
// index): those are all created when the flight spawns, so discarding an entry
// frees nothing.
type ScheduledFlight struct {
	Callsign         string
	AircraftType     string
	DepartureAirport av.ICAOAirportCode
	ArrivalAirport   av.ICAOAirportCode
	Source           TrafficSource
	SpawnTime        Time

	// Published entries retain the flight data's Day/Minute so that a rate
	// scale change can rewrite SpawnTime in place; SpawnOffset survives such
	// rewrites and carries recycle shifts and manual-to-automatic rebases.
	Day         uint16
	Minute      int
	SpawnOffset time.Duration

	// Airline lets a scenario entry resample its callsign if it clashes when
	// the flight is created; zero for published entries, whose real callsigns
	// are not resampled.
	Airline av.AirlineSpecifier
}

// ScheduledDeparture is a queued IFR departure. Scenario entries carry their
// sampled runway, category, and departure route; published entries resolve
// their runway when they spawn, so Runway is empty and DepartureIndex unused.
type ScheduledDeparture struct {
	ScheduledFlight
	Runway         av.RunwayID
	Category       string
	DepartureIndex int // into State.Airports[DepartureAirport].Departures
}

// ScheduledArrival is a queued arrival. The flow and arrival index are
// resolved at generation for both sources; the remaining fields carry a
// published flight's placement.
type ScheduledArrival struct {
	ScheduledFlight
	Group string
	Index int // into State.InboundFlows[Group].Arrivals

	// FiledRoute, Substitute, Cruise, and How record how a published flight
	// was fitted into the scenario; see placeArrival.
	FiledRoute string
	Substitute av.ICAOAirportCode
	Cruise     CruiseLimits
	How        string

	// DropReason, when non-empty, marks a published arrival with no
	// placement; it stays queued so the drop is reported when its spawn time
	// comes around rather than in a heap at launch.
	DropReason string
}

// ScheduledOverflight is a queued overflight; overflights are rate-based
// scenario traffic under every traffic source.
type ScheduledOverflight struct {
	ScheduledFlight
	Group string
	Index int // into State.InboundFlows[Group].Overflights
}

func compareScheduledFlights(a, b ScheduledFlight) int {
	if c := a.SpawnTime.Compare(b.SpawnTime); c != 0 {
		return c
	}
	return strings.Compare(a.Callsign, b.Callsign)
}

func (fs *FlightSchedule) sortDepartures() {
	slices.SortStableFunc(fs.Departures, func(a, b ScheduledDeparture) int {
		return compareScheduledFlights(a.ScheduledFlight, b.ScheduledFlight)
	})
}

func (fs *FlightSchedule) sortArrivals() {
	slices.SortStableFunc(fs.Arrivals, func(a, b ScheduledArrival) int {
		return compareScheduledFlights(a.ScheduledFlight, b.ScheduledFlight)
	})
}

func (fs *FlightSchedule) sortOverflights() {
	slices.SortStableFunc(fs.Overflights, func(a, b ScheduledOverflight) int {
		return compareScheduledFlights(a.ScheduledFlight, b.ScheduledFlight)
	})
}

func (fs *FlightSchedule) sortEntries() {
	fs.sortDepartures()
	fs.sortArrivals()
	fs.sortOverflights()
}

// generateSchedule builds the schedule from scratch starting at the sim's
// current time, which for a new sim is the start of prespawn. published is
// what publishedFlights read for the launch config's traffic source.
func (s *Sim) generateSchedule(published []traffic.Flight) {
	now := s.State.SimTime
	until := now.Add(scenarioScheduleHorizon)
	s.Schedule = FlightSchedule{ScenarioGeneratedUntil: until}

	if s.State.LaunchConfig.TrafficSource == TrafficSourceScenario {
		s.generateScenarioDepartures(now, until)
		s.generateScenarioArrivals(now, until)
	} else {
		s.generatePublishedFlights(published)
	}
	// Overflights are rate-based under every source: neither timetables nor
	// historical data cover them.
	s.generateScenarioOverflights(now, until)

	s.Schedule.sortEntries()
}

// extendSchedule generates the next chunk of scenario traffic when the sim's
// clock nears the end of what has been generated. Published entries were
// queued in full at creation, so only the scenario-sourced kinds extend.
// Each extended slice is cloned first: the generators append and the sorts
// permute in place, and a shallow copy of the Sim may be serialized outside
// its lock (see deleteScheduledEntry).
func (s *Sim) extendSchedule() {
	if s.State.SimTime.Before(s.Schedule.ScenarioGeneratedUntil.Add(-scheduleExtendLead)) {
		return
	}
	from := s.Schedule.ScenarioGeneratedUntil
	until := from.Add(scenarioScheduleHorizon)

	if s.State.LaunchConfig.TrafficSource == TrafficSourceScenario {
		s.Schedule.Departures = slices.Clone(s.Schedule.Departures)
		s.generateScenarioDepartures(from, until)
		s.Schedule.sortDepartures()

		s.Schedule.Arrivals = slices.Clone(s.Schedule.Arrivals)
		s.generateScenarioArrivals(from, until)
		s.Schedule.sortArrivals()
	}

	s.Schedule.Overflights = slices.Clone(s.Schedule.Overflights)
	s.generateScenarioOverflights(from, until)
	s.Schedule.sortOverflights()

	s.Schedule.ScenarioGeneratedUntil = until
}

// generateScenarioDepartures samples IFR departures per runway over [from,
// until) at the launch config's rates and appends them to the schedule.
func (s *Sim) generateScenarioDepartures(from, until Time) {
	lc := &s.State.LaunchConfig
	for _, airport := range util.SortedMapKeys(lc.DepartureRates) {
		for _, runway := range util.SortedMapKeys(lc.DepartureRates[airport]) {
			rates := lc.DepartureRates[airport][runway]
			rate := sumRateMap(rates, lc.DepartureRateScale)
			if rate == 0 {
				continue
			}
			skipped := 0
			for t := from.Add(randomInitialWait(rate, s.Rand)); t.Before(until); t = t.Add(randomWait(rate, false, s.Rand)) {
				category, _ := pickWeighted(rates, lc.DepartureRateScale, s.Rand)
				if entry, ok := s.sampleScenarioDeparture(airport, runway, category, t); ok {
					s.Schedule.Departures = append(s.Schedule.Departures, entry)
				} else {
					skipped++
				}
			}
			if skipped > 0 {
				s.lg.Warnf("%s/%s: unable to sample a valid departure for %d spawn slots",
					airport, runway, skipped)
			}
		}
	}
}

func (s *Sim) sampleScenarioDeparture(airport av.ICAOAirportCode, runway av.RunwayID, category string,
	t Time) (ScheduledDeparture, bool) {
	ap, rwy, exitRoutes, err := s.State.departureConfiguration(airport, runway, category)
	if err != nil {
		return ScheduledDeparture{}, false
	}

	// Sample uniformly, minding the category, if specified. The scenario's own
	// generator needs airlines to fly; a departure without them is there for
	// published traffic.
	idx := rand.SampleFiltered(s.Rand, ap.Departures,
		func(d av.Departure) bool {
			_, ok := exitRoutes[d.Exit]
			return ok && len(d.Airlines) > 0 &&
				(rwy.Category == "" || rwy.Category == ap.ExitCategory(d.Exit))
		})
	if idx == -1 {
		return ScheduledDeparture{}, false
	}
	dep := &ap.Departures[idx]

	flight, ok := sampleScheduledAircraft(s, dep.Airlines,
		func(al av.DepartureAirline) av.AirlineSpecifier { return al.AirlineSpecifier },
		func(al av.DepartureAirline) (av.ICAOAirportCode, av.ICAOAirportCode) { return airport, dep.Destination },
		s.scheduledClashCallsigns(t))
	if !ok {
		return ScheduledDeparture{}, false
	}

	// The airline decides the aircraft type, so only now can the routes it
	// flies be worked out; the exit may have none for it.
	routes := av.ExitRoutesForAircraft(db.Lookups{}, ap.DepartureRoutes[runway], flight.AircraftType)
	if _, ok := routes[dep.Exit]; !ok {
		return ScheduledDeparture{}, false
	}

	flight.Source = TrafficSourceScenario
	flight.SpawnTime = t
	return ScheduledDeparture{
		ScheduledFlight: flight,
		Runway:          runway,
		Category:        category,
		DepartureIndex:  idx,
	}, true
}

// generateScenarioArrivals samples arrivals per inbound flow over [from,
// until) at the launch config's rates, compressing the waits inside arrival
// push windows the same way runtime spawning used to.
func (s *Sim) generateScenarioArrivals(from, until Time) {
	lc := &s.State.LaunchConfig
	pushes := s.scenarioPushWindows(from, until)
	inPush := func(t Time) bool {
		return slices.ContainsFunc(pushes, func(w pushWindow) bool {
			return !t.Before(w.start) && t.Before(w.end)
		})
	}

	for _, group := range util.SortedMapKeys(lc.InboundFlowRates) {
		rates := make(map[string]float32)
		for airport, rate := range lc.InboundFlowRates[group] {
			if airport != "overflights" {
				rates[airport] = rate
			}
		}
		rateSum := sumRateMap(rates, lc.InboundFlowRateScale)
		if rateSum == 0 {
			continue
		}
		skipped := 0
		for t := from.Add(randomInitialWait(rateSum, s.Rand)); t.Before(until); t = t.Add(randomWait(rateSum, inPush(t), s.Rand)) {
			airport, _ := pickWeighted(rates, lc.InboundFlowRateScale, s.Rand)
			if entry, ok := s.sampleScenarioArrival(group, av.ICAOAirportCode(airport), t); ok {
				s.Schedule.Arrivals = append(s.Schedule.Arrivals, entry)
			} else {
				skipped++
			}
		}
		if skipped > 0 {
			s.lg.Warnf("%s: unable to sample a valid arrival for %d spawn slots", group, skipped)
		}
	}
}

func (s *Sim) sampleScenarioArrival(group string, airport av.ICAOAirportCode, t Time) (ScheduledArrival, bool) {
	flow, ok := s.State.InboundFlows[group]
	if !ok {
		return ScheduledArrival{}, false
	}

	// Select a random arrival route that serves this airport. The scenario's
	// own generator needs airlines to fly; a route that only lists the airport
	// is there for published traffic.
	idx := rand.SampleFiltered(s.Rand, flow.Arrivals, func(ar av.Arrival) bool {
		return len(ar.Airlines[airport]) > 0
	})
	if idx == -1 {
		return ScheduledArrival{}, false
	}
	arr := &flow.Arrivals[idx]

	flight, ok := sampleScheduledAircraft(s, arr.Airlines[airport],
		func(al av.ArrivalAirline) av.AirlineSpecifier { return al.AirlineSpecifier },
		func(al av.ArrivalAirline) (av.ICAOAirportCode, av.ICAOAirportCode) { return al.Airport, airport },
		s.scheduledClashCallsigns(t))
	if !ok {
		return ScheduledArrival{}, false
	}

	flight.Source = TrafficSourceScenario
	flight.SpawnTime = t
	return ScheduledArrival{ScheduledFlight: flight, Group: group, Index: idx}, true
}

// generateScenarioOverflights samples overflights per flow over [from, until).
func (s *Sim) generateScenarioOverflights(from, until Time) {
	lc := &s.State.LaunchConfig
	for _, group := range util.SortedMapKeys(lc.InboundFlowRates) {
		rate := scaleRate(lc.InboundFlowRates[group]["overflights"], lc.InboundFlowRateScale)
		if rate == 0 {
			continue
		}
		skipped := 0
		for t := from.Add(randomInitialWait(rate, s.Rand)); t.Before(until); t = t.Add(randomWait(rate, false, s.Rand)) {
			if entry, ok := s.sampleScenarioOverflight(group, t); ok {
				s.Schedule.Overflights = append(s.Schedule.Overflights, entry)
			} else {
				skipped++
			}
		}
		if skipped > 0 {
			s.lg.Warnf("%s: unable to sample a valid overflight for %d spawn slots", group, skipped)
		}
	}
}

func (s *Sim) sampleScenarioOverflight(group string, t Time) (ScheduledOverflight, bool) {
	flow, ok := s.State.InboundFlows[group]
	if !ok || len(flow.Overflights) == 0 {
		return ScheduledOverflight{}, false
	}
	idx := s.Rand.Intn(len(flow.Overflights))
	of := &flow.Overflights[idx]
	if len(of.Airlines) == 0 {
		return ScheduledOverflight{}, false
	}

	flight, ok := sampleScheduledAircraft(s, of.Airlines,
		func(al av.OverflightAirline) av.AirlineSpecifier { return al.AirlineSpecifier },
		func(al av.OverflightAirline) (av.ICAOAirportCode, av.ICAOAirportCode) {
			return al.DepartureAirport, al.ArrivalAirport
		},
		s.scheduledClashCallsigns(t))
	if !ok {
		return ScheduledOverflight{}, false
	}

	flight.Source = TrafficSourceScenario
	flight.SpawnTime = t
	return ScheduledOverflight{ScheduledFlight: flight, Group: group, Index: idx}, true
}

// pushWindow is one arrival push, precomputed over the generation window.
type pushWindow struct {
	start, end Time
}

// scenarioPushWindows lays out the arrival pushes over [from, until),
// following the schedule the runtime push machine used to keep: the first
// push starts within the first push-frequency interval, and each subsequent
// one a jittered frequency after the last one ends.
func (s *Sim) scenarioPushWindows(from, until Time) []pushWindow {
	lc := &s.State.LaunchConfig
	if !lc.ArrivalPushes {
		return nil
	}
	freq := time.Duration(lc.ArrivalPushFrequencyMinutes) * time.Minute
	length := time.Duration(lc.ArrivalPushLengthMinutes) * time.Minute

	var windows []pushWindow
	start := from.Add(s.Rand.DurationRange(1*time.Minute, freq+1*time.Minute))
	for start.Before(until) {
		end := start.Add(length)
		windows = append(windows, pushWindow{start: start, end: end})
		start = end.Add(freq + s.Rand.DurationRange(-2*time.Minute, 2*time.Minute))
	}
	return windows
}

// scheduledClashCallsigns collects the callsigns a flight scheduled at t may
// not use: everything the sim is currently flying or holds a flight plan for,
// plus the scheduled flights within callsignReuseWindow of t.
func (s *Sim) scheduledClashCallsigns(t Time) []av.ADSBCallsign {
	callsigns := s.currentCallsigns()
	within := func(f *ScheduledFlight) bool {
		d := f.SpawnTime.Sub(t)
		return d < callsignReuseWindow && d > -callsignReuseWindow
	}
	for i := range s.Schedule.Departures {
		if within(&s.Schedule.Departures[i].ScheduledFlight) {
			callsigns = append(callsigns, av.ADSBCallsign(s.Schedule.Departures[i].Callsign))
		}
	}
	for i := range s.Schedule.Arrivals {
		if within(&s.Schedule.Arrivals[i].ScheduledFlight) {
			callsigns = append(callsigns, av.ADSBCallsign(s.Schedule.Arrivals[i].Callsign))
		}
	}
	for i := range s.Schedule.Overflights {
		if within(&s.Schedule.Overflights[i].ScheduledFlight) {
			callsigns = append(callsigns, av.ADSBCallsign(s.Schedule.Overflights[i].Callsign))
		}
	}
	return callsigns
}

// sampleScheduledAircraft samples an airline and from it an aircraft type and
// callsign for a scheduled flight, avoiding the given callsigns. It is the
// schedule-generation counterpart of filterAndSampleAircraft, returning the
// flight's identity rather than an Aircraft.
func sampleScheduledAircraft[T any](s *Sim, airlines []T, specifier func(T) av.AirlineSpecifier,
	airports func(T) (av.ICAOAirportCode, av.ICAOAirportCode), clash []av.ADSBCallsign) (ScheduledFlight, bool) {
	available := make([]T, 0, len(airlines))
	for _, al := range airlines {
		spec := specifier(al)
		if spec.Callsign == "" || !av.CallsignClashesWithExisting(clash, spec.Callsign, s.EnforceUniqueCallsignSuffix) {
			available = append(available, al)
		}
	}
	if len(available) == 0 {
		return ScheduledFlight{}, false
	}

	airline := rand.SampleSlice(s.Rand, available)
	spec := specifier(airline)
	dep, arr := airports(airline)
	var actype, callsign string
	if spec.Callsign != "" {
		callsign = strings.ToUpper(strings.TrimSpace(spec.Callsign))
		actype = spec.SampleAcType(db.Lookups{}, s.Rand, dep, arr, s.lg)
	} else {
		actype, callsign = spec.SampleAcTypeAndCallsign(db.Lookups{}, s.Rand, clash, s.EnforceUniqueCallsignSuffix, dep, arr, s.lg)
	}
	if actype == "" || callsign == "" {
		return ScheduledFlight{}, false
	}

	return ScheduledFlight{
		Callsign:         callsign,
		AircraftType:     actype,
		DepartureAirport: dep,
		ArrivalAirport:   arr,
		Airline:          spec,
	}, true
}

// pickWeighted deterministically samples a key with probability proportional
// to its scaled rate, iterating the map in sorted order so that schedule
// generation is reproducible for a given random-number stream. It returns the
// scaled rate sum; the key is empty when the sum is zero.
func pickWeighted(rates map[string]float32, scale float32, r *rand.Rand) (string, float32) {
	sum := sumRateMap(rates, scale)
	if sum == 0 {
		return "", 0
	}

	u := r.Float32Range(0, sum)
	var accum float32
	var picked string
	for _, key := range util.SortedMapKeys(rates) {
		rate := scaleRate(rates[key], scale)
		if rate == 0 {
			continue
		}
		picked = key
		accum += rate
		if u < accum {
			break
		}
	}
	return picked, sum
}

// generatePublishedFlights queues the published traffic a non-scenario source
// flies: the whole selected timetable day, or the historical flights over the
// sim's window.
func (s *Sim) generatePublishedFlights(flights []traffic.Flight) {
	switch s.State.LaunchConfig.TrafficSource {
	case TrafficSourceHistorical:
		// Historical published times are when the aircraft actually took off,
		// so a departure needs the spawn lead to push back and taxi.
		s.schedulePublishedFlights(flights, flightSpawnLead)

	case TrafficSourceTimetable:
		// A timetable's published departure times are pushback times, so
		// departures spawn at them directly.
		s.schedulePublishedFlights(flights, 0)
	}
}

// publishedFlights reads the flights lc's traffic source flies from the
// resources: the historical flights at its airports over the sim's window, or
// its timetable's day of flights. It returns none for scenario traffic, and
// when there are none to be had it posts the reason.
func (s *Sim) publishedFlights(lc *LaunchConfig) []traffic.Flight {
	switch lc.TrafficSource {
	case TrafficSourceHistorical:
		// This asks for the most the sim could ever reach, since the rate
		// scale can be raised while the sim runs and the schedule is built
		// only once.
		flights, err := s.State.historicalFlights(lc, s.StartTime.Time(), MaxPublishedRateScale)
		if err != nil {
			s.lg.Errorf("%v", err)
		}
		if len(flights) == 0 {
			s.log("Traffic source: historical, but no flights were found for %s from %s",
				s.State.Facility, s.StartTime.Time().Format("2006-01-02 15:04Z"))
			return nil
		}
		s.log("Traffic source: historical, %d flights found for %s from %s",
			len(flights), s.State.Facility, s.StartTime.Time().Format("2006-01-02 15:04Z"))
		return flights

	case TrafficSourceTimetable:
		catalog, err := traffic.LoadAirportTimetables(lc.TimetableAirport)
		if err != nil {
			s.log("Timetable traffic: %v", err)
			return nil
		}
		timetable, ok := catalog.Find(lc.TimetableAirport, lc.TimetableID)
		if !ok {
			s.log("Timetable traffic: timetable %q not found for %s", lc.TimetableID, lc.TimetableAirport)
			return nil
		}
		s.log("Traffic source: timetable %q for %s", timetable.Name, timetable.Airport)
		return timetableFlights(s.StartTime, timetable, lc)

	default:
		return nil
	}
}

// PublishedFlightsFor returns the published flights SetLaunchConfig needs to
// rebuild the schedule for lc, reading them from the resources, or nil if lc
// keeps the traffic source the sim is flying. Since that depends on the
// sim's current config, no other launch config change may come between this
// and the SetLaunchConfig call it is for.
func (s *Sim) PublishedFlightsFor(lc LaunchConfig) []traffic.Flight {
	if !trafficSourceChanged(&lc, &s.State.LaunchConfig) {
		return nil
	}
	return s.publishedFlights(&lc)
}

// trafficSourceChanged reports whether going from old to lc changes where the
// sim's traffic comes from, so that its schedule has to be built again.
func trafficSourceChanged(lc, old *LaunchConfig) bool {
	return lc.TrafficSource != old.TrafficSource || lc.TimetableID != old.TimetableID ||
		lc.TimetableAirport != old.TimetableAirport || lc.TimetableStartMinute != old.TimetableStartMinute
}

// schedulePublishedFlights queues published flights in time order; departures
// spawn departureSpawnLead ahead of their published times and arrivals
// flightSpawnLead ahead of theirs. Arrivals the scenario has no way to fly
// stay in the queue with the reason, to be reported when their spawn times
// come around.
func (s *Sim) schedulePublishedFlights(flights []traffic.Flight, departureSpawnLead time.Duration) {
	routed := makeRoutedPairs()

	flights, rotorcraft := dropRotorcraft(flights)
	// One real flight must enter the sim once, however many records it left in
	// the data: the second aircraft to reach the runway under a callsign is
	// turned away, and there is no second callsign to give it.
	flights, repeated := dropRepeatedRecords(flights)
	flights, returned := dropReturnedLegs(flights)

	missed, unplaceable := 0, 0
	// Why the arrivals that can't be flown can't be, so that a scenario losing
	// a stream says which one rather than only how many.
	dropped := make(map[string]int)
	earliest := s.StartTime.Add(-PrespawnDuration)
	if s.State.SimTime.After(earliest) {
		earliest = s.State.SimTime
	}

	start := s.StartTime.Time()
	departureScale := math.Clamp(s.State.LaunchConfig.PublishedDepartureRateScale, 0, MaxPublishedRateScale)
	arrivalScale := math.Clamp(s.State.LaunchConfig.PublishedArrivalRateScale, 0, MaxPublishedRateScale)

	nDepartures, nArrivals := 0, 0
	for _, flight := range flights {
		lead, scale := flightSpawnLead, arrivalScale
		if flight.Departure {
			lead, scale = departureSpawnLead, departureScale
		}
		var spawn Time
		if scale == 0 {
			// This direction flies nothing for now.
			spawn = earliest.Add(parkedSpawnDelay)
		} else {
			spawn = NewSimTime(publishedTrafficTime(flight.Time(), start, scale).Add(-lead))
			// A flight whose spawn time has already gone by has been missed.
			// Prespawn rewinds the clock before the selected start time, so compare
			// against where the clock actually begins. Releasing a backlog all at
			// once would swamp the runways rather than fill them.
			if spawn.Before(earliest) {
				missed++
				continue
			}
		}

		sf := ScheduledFlight{
			Callsign:     flight.Callsign,
			AircraftType: flight.AircraftType,
			Source:       s.State.LaunchConfig.TrafficSource,
			SpawnTime:    spawn,
			Day:          flight.Day,
			Minute:       flight.Minute,
		}

		if flight.Departure {
			sf.DepartureAirport, sf.ArrivalAirport = flight.Airport, flight.Other
			s.Schedule.Departures = append(s.Schedule.Departures, ScheduledDeparture{ScheduledFlight: sf})
			nDepartures++
			continue
		}

		sf.DepartureAirport, sf.ArrivalAirport = flight.Other, flight.Airport
		placement, err := s.State.placeArrival(flight.Airport, flight.Other, flight.AircraftType, routed)
		entry := ScheduledArrival{
			ScheduledFlight: sf,
			Group:           placement.group,
			Index:           placement.index,
			FiledRoute:      placement.filedRoute,
			Substitute:      placement.substitute,
			Cruise:          placement.cruise,
			How:             placement.how,
		}
		if err != nil {
			unplaceable++
			dropped[err.Error()]++
			entry.DropReason = err.Error()
		}
		s.Schedule.Arrivals = append(s.Schedule.Arrivals, entry)
		nArrivals++
	}

	if len(flights) > 0 {
		lead, scale := flightSpawnLead, arrivalScale
		if flights[0].Departure {
			lead, scale = departureSpawnLead, departureScale
		}
		if scale > 0 {
			s.log("Published traffic: clock starts %s, first flight %s spawns %s",
				earliest.Time().Format("2006-01-02 15:04:05Z"),
				flights[0].Time().Format("2006-01-02 15:04:05Z"),
				publishedTrafficTime(flights[0].Time(), start, scale).Add(-lead).Format("2006-01-02 15:04:05Z"))
		}
	}
	summary := fmt.Sprintf("Published traffic: %d departures, %d arrivals to fly",
		nDepartures, nArrivals-unplaceable)
	if unplaceable > 0 {
		summary += fmt.Sprintf("; %d arrivals have no route to fly and will be dropped", unplaceable)
	}
	if missed > 0 {
		summary += fmt.Sprintf("; skipped %d flights already due before the clock starts", missed)
	}
	if rotorcraft > 0 {
		summary += fmt.Sprintf("; left out %d helicopter flights", rotorcraft)
	}
	if repeated > 0 {
		summary += fmt.Sprintf("; merged %d flights the data records more than once", repeated)
	}
	if returned > 0 {
		summary += fmt.Sprintf("; %d arrivals from another of the facility's airports are flying as departures", returned)
	}
	s.log("%s", summary)
	for _, reason := range util.SortedMapKeys(dropped) {
		s.log("Unflyable arrivals: %d x %s", dropped[reason], reason)
	}
}

///////////////////////////////////////////////////////////////////////////
// Consumption

// deleteScheduledEntry removes entries[i] without disturbing the original
// backing array: a shallow copy of the Sim is marshaled outside its lock when
// a client saves, so schedule mutations always build fresh slices.
func deleteScheduledEntry[T any](entries []T, i int) []T {
	return append(entries[:i:i], entries[i+1:]...)
}

// spawnScheduledFlights creates the scheduled flights that have come due, one
// per flow per tick, for each kind whose launches are automatic. Arrivals and
// overflights that have been created launch once they are separated, whatever
// the mode.
func (s *Sim) spawnScheduledFlights() {
	s.spawnScheduledDepartures()
	s.spawnScheduledArrivals()
	s.spawnScheduledOverflights()
	s.launchReadyInbounds()
}

// departureGateDelay is how long a departure waits at the gate before it is
// ready to taxi. Each traffic source's times mean something different, so this
// is where the source is turned into a wait and stops mattering.
func departureGateDelay(source TrafficSource, r *rand.Rand) time.Duration {
	switch source {
	case TrafficSourceHistorical:
		// Historical departures are spawned flightSpawnLead ahead of the time
		// they actually took off, so the wait at the gate is what is left of
		// that after allowing for the taxi out.
		return flightSpawnLead - flightTaxiAllowance

	case TrafficSourceTimetable:
		// A timetable's published departure times are pushback; taxi out takes a
		// while longer.
		return r.DurationRange(10*time.Minute, 21*time.Minute)

	default:
		return 5 * time.Minute
	}
}

func (s *Sim) spawnScheduledDepartures() {
	if s.State.LaunchConfig.DepartureMode != LaunchAutomatic {
		return
	}
	now := s.State.SimTime
	spawned := make(map[string]bool) // airport/runway launched this tick

	for i := 0; i < len(s.Schedule.Departures); {
		e := s.Schedule.Departures[i]
		if e.SpawnTime.After(now) {
			break
		}

		if e.Source == TrafficSourceScenario {
			key := string(e.DepartureAirport) + "/" + string(e.Runway)
			depState := s.DepartureState[e.DepartureAirport][e.Runway]
			if depState == nil {
				s.Schedule.Departures = deleteScheduledEntry(s.Schedule.Departures, i)
				continue
			}
			// A backed-up gate defers the entry rather than losing it; it
			// spawns once the queue drains.
			if spawned[key] || len(depState.Gate) >= maxGateDepartures {
				i++
				continue
			}
			ac, err := s.createScenarioIFRDeparture(e)
			if err != nil {
				s.lg.Warnf("%s: unable to create IFR departure: %v", e.Callsign, err)
				s.Schedule.Departures = deleteScheduledEntry(s.Schedule.Departures, i)
				continue
			}
			s.addDepartureToPool(ac, e.Runway, departureGateDelay(e.Source, s.Rand))
			spawned[key] = true
			s.Schedule.Departures = deleteScheduledEntry(s.Schedule.Departures, i)
			continue
		}

		runway, categories, _, err := s.State.resolvePublishedDepartureRunway(&e, s.routedPairsIndex(),
			s.DepartureState[e.DepartureAirport])
		if err != nil {
			// The flight is due and no runway the scenario is launching can
			// fly it. It is dropped, as an arrival whose flow is switched off
			// is, rather than piling up to launch all at once should a runway
			// that would fly it be switched on.
			s.log("%s: dropped departure %s->%s (%s): %v", e.Callsign, e.DepartureAirport,
				e.ArrivalAirport, e.AircraftType, s.State.departureDropReason(&e, s.routedPairsIndex(), err))
			s.Schedule.Departures = deleteScheduledEntry(s.Schedule.Departures, i)
			continue
		}
		key := string(e.DepartureAirport) + "/" + string(runway)
		depState := s.DepartureState[e.DepartureAirport][runway]
		if depState == nil {
			s.Schedule.Departures = deleteScheduledEntry(s.Schedule.Departures, i)
			continue
		}
		// A backed-up gate defers the entry rather than losing it, as for
		// scenario traffic.
		if spawned[key] || len(depState.Gate) >= maxGateDepartures {
			i++
			continue
		}

		ac, err := s.createPublishedIFRDeparture(e, runway, categories)
		if errors.Is(err, errCallsignInUse) {
			s.noteCallsignClash(e.Callsign, err)
		} else if err != nil {
			s.lg.Warnf("%s: unable to create published departure: %v", e.Callsign, err)
		} else {
			s.addDepartureToPool(ac, runway, departureGateDelay(e.Source, s.Rand))
			spawned[key] = true
		}
		s.Schedule.Departures = deleteScheduledEntry(s.Schedule.Departures, i)
	}
}

func (s *Sim) spawnScheduledArrivals() {
	if s.State.LaunchConfig.ArrivalMode != LaunchAutomatic {
		return
	}
	lc := &s.State.LaunchConfig
	now := s.State.SimTime
	blocked := make(map[string]bool) // flows whose published arrivals wait for spacing this tick

	for i := 0; i < len(s.Schedule.Arrivals); {
		e := s.Schedule.Arrivals[i]
		if e.SpawnTime.After(now) {
			break
		}

		if e.DropReason != "" {
			// No placement was found when the flight was queued; report the
			// drop now that it would have spawned.
			s.log("%s: dropped arrival %s->%s (%s): %s", e.Callsign,
				e.DepartureAirport, e.ArrivalAirport, e.AircraftType, e.DropReason)
			s.Schedule.Arrivals = deleteScheduledEntry(s.Schedule.Arrivals, i)
			continue
		}

		if e.Source != TrafficSourceScenario && !lc.landsArrivals(e.Group, e.ArrivalAirport) {
			s.discardPublishedArrival(e.ArrivalAirport, e.Group)
			s.Schedule.Arrivals = deleteScheduledEntry(s.Schedule.Arrivals, i)
			continue
		}

		// A flow creates nothing while the last aircraft it created waits
		// at its spawn point for separation. Scenario arrivals were spaced
		// by their flow's rate when they were generated. Published ones come
		// when the data says, so they wait in order to satisfy MIT
		// requirements.
		if _, ok := s.ReadyInbounds[e.Group]; ok {
			i++
			continue
		}
		// One that would join a full holding stack waits until there's
		// room for it.
		if s.holdingStackFull(e.Group, e.Index) {
			i++
			continue
		}
		if e.Source != TrafficSourceScenario && (blocked[e.Group] || !s.arrivalFlowSpaced(e.Group)) {
			blocked[e.Group] = true
			i++
			continue
		}

		ac, err := s.createScheduledArrival(e)
		if errors.Is(err, errCallsignInUse) {
			s.noteCallsignClash(e.Callsign, err)
		} else if err != nil {
			s.lg.Errorf("%s: unable to create arrival: %v", e.Callsign, err)
		} else {
			s.readyInbound(e.Group, ac)
		}
		s.Schedule.Arrivals = deleteScheduledEntry(s.Schedule.Arrivals, i)
	}
}

func (s *Sim) spawnScheduledOverflights() {
	if s.State.LaunchConfig.OverflightMode != LaunchAutomatic {
		return
	}
	now := s.State.SimTime

	for i := 0; i < len(s.Schedule.Overflights); {
		e := s.Schedule.Overflights[i]
		if e.SpawnTime.After(now) {
			break
		}
		// As for arrivals, a flow creates nothing while the last aircraft
		// it created waits at its spawn point.
		if _, ok := s.ReadyInbounds[e.Group]; ok {
			i++
			continue
		}

		ac, err := s.createScheduledOverflight(e)
		if err != nil {
			s.lg.Errorf("%s: unable to create overflight: %v", e.Callsign, err)
		} else {
			s.readyInbound(e.Group, ac)
		}
		s.Schedule.Overflights = deleteScheduledEntry(s.Schedule.Overflights, i)
	}
}

// runwayFit is a runway a published departure could leave from, with the
// exit and route it would fly there and what the scenario asks the runway to
// launch.
type runwayFit struct {
	runway     av.RunwayID
	categories []string
	choice     departureChoice
	rate       float32 // the scenario's rate for the category the flight goes out in
	taken      int     // published departures already sent to this runway in that category
}

// share returns how far along its portion of the airport's published
// departures the runway already is. The smallest share goes next, so runways
// that suit a flight equally well fill in proportion to their rates.
func (f runwayFit) share() float32 {
	if f.rate == 0 {
		return float32(f.taken)
	}
	return float32(f.taken) / f.rate
}

// resolvePublishedDepartureRunway finds the runway a published departure leaves from, along with
// the exit and route it flies there: of the runways the scenario is launching, the one whose gates
// suit the flight best. Runways that suit it equally well share it out in proportion to their
// rates, so that the airport's whole flow doesn't go out the first of them; depState is the launch
// state of the airport's runways, which a caller with no sim running doesn't have.
func (ss *CommonState) resolvePublishedDepartureRunway(e *ScheduledDeparture, routed routedPairs,
	depState map[av.RunwayID]*RunwayLaunchState) (av.RunwayID, []string, departureChoice, error) {
	lc := &ss.LaunchConfig
	var fits []runwayFit
	var fitChoice departureChoice
	var fitErr error
	launching := false
	for _, runway := range util.SortedMapKeys(lc.DepartureEnabled[e.DepartureAirport]) {
		categories := lc.enabledDepartureCategories(e.DepartureAirport, runway)
		if len(categories) == 0 {
			continue
		}
		launching = true
		choice, err := ss.findPublishedDeparture(e.DepartureAirport, runway, categories,
			e.ArrivalAirport, e.AircraftType, routed.destinationsByOrigin)
		if err != nil {
			fitErr, fitChoice = err, choice
			continue
		}
		category := choice.candidate.rwy.Category
		f := runwayFit{runway: runway, categories: categories, choice: choice,
			rate: lc.DepartureRates[e.DepartureAirport][runway][category]}
		if st := depState[runway]; st != nil {
			f.taken = st.PublishedDepartures[category]
		}
		fits = append(fits, f)
	}

	if len(fits) == 0 {
		if !launching {
			return "", nil, departureChoice{}, fmt.Errorf("no runway at %s is launching departures",
				e.DepartureAirport)
		}
		return "", nil, fitChoice, fitErr
	}

	bestFit := slices.MinFunc(fits, func(a, b runwayFit) int { return cmp.Compare(a.choice.fit, b.choice.fit) })
	fits = util.FilterSlice(fits, func(f runwayFit) bool { return f.choice.fit == bestFit.choice.fit })
	if rated := util.FilterSlice(fits, func(f runwayFit) bool { return f.rate > 0 }); len(rated) > 0 {
		fits = rated
	}

	// MinFunc keeps the first of equal elements, so ties fall to the first
	// runway in sorted order.
	f := slices.MinFunc(fits, func(a, b runwayFit) int { return cmp.Compare(a.share(), b.share()) })
	return f.runway, f.categories, f.choice, nil
}

// departureDropReason says why a published departure no runway the scenario
// is launching can fly is dropped: errFlowDisabled when a runway the scenario
// has switched off would fly it, and otherwise err, what kept the launching
// runways from flying it.
func (ss *CommonState) departureDropReason(e *ScheduledDeparture, routed routedPairs, err error) error {
	for runway, categories := range util.SortedMap(ss.LaunchConfig.DepartureEnabled[e.DepartureAirport]) {
		if _, ferr := ss.findPublishedDeparture(e.DepartureAirport, runway, util.SortedMapKeys(categories),
			e.ArrivalAirport, e.AircraftType, routed.destinationsByOrigin); ferr == nil {
			return fmt.Errorf("%w: runway %s", errFlowDisabled, runway)
		}
	}
	return err
}

// noteCallsignClash reports a published flight discarded because its callsign
// was in use, the first time each one turns up.
func (s *Sim) noteCallsignClash(callsign string, err error) {
	if s.discardedClashes == nil {
		s.discardedClashes = make(map[string]int)
	}
	if s.discardedClashes[callsign] == 0 {
		s.log("Dropping due to callsign clash %v", err)
	}
	s.discardedClashes[callsign]++
}

// discardPublishedArrival counts an arrival dropped because the scenario
// lands no traffic at its airport, reporting the first one so the reason is
// visible without a line per flight.
func (s *Sim) discardPublishedArrival(airport av.ICAOAirportCode, group string) {
	if s.discardedArrivals == nil {
		s.discardedArrivals = make(map[av.ICAOAirportCode]int)
	}
	if s.discardedArrivals[airport] == 0 {
		s.log("Discarding published arrivals at %s: %s lands no traffic there", airport, group)
	}
	s.discardedArrivals[airport]++
}

// routedPairsIndex returns the cached route-database index, building it on
// first use.
func (s *Sim) routedPairsIndex() routedPairs {
	if s.routed == nil {
		routed := makeRoutedPairs()
		s.routed = &routed
	}
	return *s.routed
}

///////////////////////////////////////////////////////////////////////////
// Launch config changes

// applyScheduleConfigChanges reconciles the schedule with a new launch
// config: regenerating what a rate change invalidates, rewriting published
// spawn times under a new rate scale, rebasing flows whose launches switch
// from manual back to automatic, and discarding the arrivals and overflights
// waiting at their spawn points that it no longer launches. Called with the
// new config already stored in s.State.LaunchConfig; published is what
// PublishedFlightsFor read for it.
func (s *Sim) applyScheduleConfigChanges(old *LaunchConfig, published []traffic.Flight) {
	lc := &s.State.LaunchConfig

	// A waiting arrival or overflight hasn't entered the sim yet, so it goes
	// along with the old schedule when the traffic source changes.
	sourceChanged := trafficSourceChanged(lc, old)
	s.discardReadyInbounds(DeleteRateChange, func(group string, ac *Aircraft) bool {
		return sourceChanged || !lc.launchesInbound(group, ac)
	})

	if sourceChanged {
		// The source's flights changed wholesale, so rebuild from scratch;
		// recycle shifts on published entries belong to the old dataset, and
		// pending manual-launch flights may be its too.
		s.generateSchedule(published)
		s.clearPendingLaunches()
	} else {
		scenario := lc.TrafficSource == TrafficSourceScenario
		ratesChanged := departureRatesChanged(lc, old)
		if scenario && ratesChanged {
			s.regenerateScenarioDepartures()
		}

		inboundRatesChanged := lc.InboundFlowRateScale != old.InboundFlowRateScale ||
			!maps.EqualFunc(lc.InboundFlowRates, old.InboundFlowRates, maps.Equal)
		pushesChanged := lc.ArrivalPushes != old.ArrivalPushes ||
			lc.ArrivalPushFrequencyMinutes != old.ArrivalPushFrequencyMinutes ||
			lc.ArrivalPushLengthMinutes != old.ArrivalPushLengthMinutes
		if scenario && (inboundRatesChanged || pushesChanged) {
			s.regenerateScenarioArrivals()
		}
		if inboundRatesChanged {
			s.regenerateScenarioOverflights()
		}

		if lc.PublishedArrivalRateScale != old.PublishedArrivalRateScale ||
			lc.PublishedDepartureRateScale != old.PublishedDepartureRateScale {
			s.rewritePublishedSpawnTimes()
		}

		// Arrival placements bake in which flows are enabled, so toggling one
		// refits the queued published arrivals. A published departure's
		// runway is resolved when it spawns and so needs nothing here, but
		// the shares that decide it do: see below.
		if !scenario && !maps.EqualFunc(lc.InboundFlowEnabled, old.InboundFlowEnabled, maps.Equal) {
			s.updatePublishedArrivalPlacements()
		}
	}

	// How far along its share of the published departures a runway is only
	// means anything against the rates that produced it, so any change to
	// the rates or to which runways are launching starts the split over.
	// Otherwise a runway newly enabled alongside one that has been working
	// all morning would take every flight until its count caught up.
	if departureRatesChanged(lc, old) ||
		!maps.EqualFunc(lc.DepartureEnabled, old.DepartureEnabled,
			func(a, b map[av.RunwayID]map[string]bool) bool { return maps.EqualFunc(a, b, maps.Equal) }) {
		for _, runways := range s.DepartureState {
			for _, depState := range runways {
				clear(depState.PublishedDepartures)
			}
		}
	}

	// Time spent in manual mode passes the schedule by, so a kind switched
	// back to automatic pushes its entries later by that stretch: every
	// flight resumes as far from launch as it was when manual mode began,
	// rather than the backlog spawning at once. The discarded pending flights
	// held no resources.
	if old.DepartureMode == LaunchAutomatic && lc.DepartureMode == LaunchManual {
		s.DepartureManualSince = s.State.SimTime
	}
	if old.DepartureMode == LaunchManual && lc.DepartureMode == LaunchAutomatic {
		if d := s.State.SimTime.Sub(s.DepartureManualSince); !s.DepartureManualSince.IsZero() && d > 0 {
			s.Schedule.Departures = shiftScheduledLater(s.Schedule.Departures,
				func(e *ScheduledDeparture) *ScheduledFlight { return &e.ScheduledFlight },
				d, s.Schedule.ScenarioGeneratedUntil)
		}
		s.DepartureManualSince = Time{}
		s.PendingDepartures, s.PendingVFR, s.nextVFRSample = nil, nil, nil
	}
	if old.ArrivalMode == LaunchAutomatic && lc.ArrivalMode == LaunchManual {
		s.ArrivalManualSince = s.State.SimTime
	}
	if old.ArrivalMode == LaunchManual && lc.ArrivalMode == LaunchAutomatic {
		if d := s.State.SimTime.Sub(s.ArrivalManualSince); !s.ArrivalManualSince.IsZero() && d > 0 {
			s.Schedule.Arrivals = shiftScheduledLater(s.Schedule.Arrivals,
				func(e *ScheduledArrival) *ScheduledFlight { return &e.ScheduledFlight },
				d, s.Schedule.ScenarioGeneratedUntil)
		}
		s.ArrivalManualSince = Time{}
		s.PendingArrivals = nil
	}
	if old.OverflightMode == LaunchAutomatic && lc.OverflightMode == LaunchManual {
		s.OverflightManualSince = s.State.SimTime
	}
	if old.OverflightMode == LaunchManual && lc.OverflightMode == LaunchAutomatic {
		if d := s.State.SimTime.Sub(s.OverflightManualSince); !s.OverflightManualSince.IsZero() && d > 0 {
			s.Schedule.Overflights = shiftScheduledLater(s.Schedule.Overflights,
				func(e *ScheduledOverflight) *ScheduledFlight { return &e.ScheduledFlight },
				d, s.Schedule.ScenarioGeneratedUntil)
		}
		s.OverflightManualSince = Time{}
		s.PendingOverflights = nil
	}

	// A kind newly switched to manual fills its slots in this same update.
	s.refillPendingLaunches()
}

// departureRatesChanged reports whether the scenario's departure rates or
// the scale applied to them differ between the two launch configurations.
func departureRatesChanged(lc, old *LaunchConfig) bool {
	return lc.DepartureRateScale != old.DepartureRateScale ||
		!maps.EqualFunc(lc.DepartureRates, old.DepartureRates,
			func(a, b map[av.RunwayID]map[string]float32) bool {
				return maps.EqualFunc(a, b, maps.Equal)
			})
}

func (s *Sim) regenerateScenarioDepartures() {
	s.Schedule.Departures = util.FilterSlice(s.Schedule.Departures,
		func(e ScheduledDeparture) bool { return e.Source != TrafficSourceScenario })
	if from, until := s.State.SimTime, s.Schedule.ScenarioGeneratedUntil; from.Before(until) {
		s.generateScenarioDepartures(from, until)
	}
	s.Schedule.sortDepartures()
}

func (s *Sim) regenerateScenarioArrivals() {
	s.Schedule.Arrivals = util.FilterSlice(s.Schedule.Arrivals,
		func(e ScheduledArrival) bool { return e.Source != TrafficSourceScenario })
	if from, until := s.State.SimTime, s.Schedule.ScenarioGeneratedUntil; from.Before(until) {
		s.generateScenarioArrivals(from, until)
	}
	s.Schedule.sortArrivals()
}

func (s *Sim) regenerateScenarioOverflights() {
	s.Schedule.Overflights = nil
	if from, until := s.State.SimTime, s.Schedule.ScenarioGeneratedUntil; from.Before(until) {
		s.generateScenarioOverflights(from, until)
	}
	s.Schedule.sortOverflights()
}

// rewritePublishedSpawnTimes recomputes published entries' spawn times from
// their flight data times under the current rate scales, re-applying each
// entry's accumulated SpawnOffset. A direction at scale zero has its flights
// parked far in the future rather than dropped. Entries a faster scale moves
// into the past are dropped as missed--but only for kinds spawning
// automatically: a manual queue legitimately holds overdue heads.
func (s *Sim) rewritePublishedSpawnTimes() {
	lc := &s.State.LaunchConfig
	start := s.StartTime.Time()
	now := s.State.SimTime
	departureScale := math.Clamp(lc.PublishedDepartureRateScale, 0, MaxPublishedRateScale)
	arrivalScale := math.Clamp(lc.PublishedArrivalRateScale, 0, MaxPublishedRateScale)
	missed := 0

	rewrite := func(f *ScheduledFlight, scale float32, lead time.Duration, automatic bool) bool {
		if f.Source == TrafficSourceScenario {
			return true
		}
		if scale == 0 {
			// This direction flies nothing for now; the flight is parked
			// rather than dropped, since the schedule is the data's only
			// copy and raising the scale brings it back.
			f.SpawnTime = now.Add(parkedSpawnDelay)
			return true
		}
		published := traffic.Flight{Day: f.Day, Minute: f.Minute}.Time()
		spawn := NewSimTime(publishedTrafficTime(published, start, scale).Add(-lead)).Add(f.SpawnOffset)
		if automatic && spawn.Before(now) {
			missed++
			return false
		}
		f.SpawnTime = spawn
		return true
	}

	departures := make([]ScheduledDeparture, 0, len(s.Schedule.Departures))
	for _, e := range s.Schedule.Departures {
		lead := util.Select(e.Source == TrafficSourceHistorical, flightSpawnLead, time.Duration(0))
		if rewrite(&e.ScheduledFlight, departureScale, lead, lc.DepartureMode == LaunchAutomatic) {
			departures = append(departures, e)
		}
	}
	s.Schedule.Departures = departures

	arrivals := make([]ScheduledArrival, 0, len(s.Schedule.Arrivals))
	for _, e := range s.Schedule.Arrivals {
		if rewrite(&e.ScheduledFlight, arrivalScale, flightSpawnLead, lc.ArrivalMode == LaunchAutomatic) {
			arrivals = append(arrivals, e)
		}
	}
	s.Schedule.Arrivals = arrivals

	s.Schedule.sortDepartures()
	s.Schedule.sortArrivals()
	if missed > 0 {
		s.log("Rate scale change: dropped %d published flights now in the past", missed)
	}
}

// updatePublishedArrivalPlacements redoes the fit of every queued published
// arrival to the scenario's inbound flows after the enabled flows change:
// arrivals whose flow was switched off find another way in rather than being
// dropped, and a newly enabled flow picks up the flights that belong to it.
// Spawn times, and any recycle shifts they carry, stay as they are.
func (s *Sim) updatePublishedArrivalPlacements() {
	arrivals := slices.Clone(s.Schedule.Arrivals)
	for i := range arrivals {
		e := &arrivals[i]
		if e.Source == TrafficSourceScenario {
			continue
		}
		placement, err := s.State.placeArrival(e.ArrivalAirport, e.DepartureAirport, e.AircraftType,
			s.routedPairsIndex())
		e.Group, e.Index = placement.group, placement.index
		e.FiledRoute, e.Substitute, e.How = placement.filedRoute, placement.substitute, placement.how
		e.Cruise = placement.cruise
		if err != nil {
			e.DropReason = err.Error()
		} else {
			e.DropReason = ""
		}
	}
	s.Schedule.Arrivals = arrivals
}

// shiftScheduledLater pushes every entry later by d, carrying the shift in
// SpawnOffset so that a later published rate-scale rewrite keeps it. The
// uniform shift preserves the entries' order, so no re-sort is needed.
// Scenario entries pushed past the generation horizon are dropped: extension
// generates that stretch at the configured rates, and keeping them too would
// double the traffic there.
func shiftScheduledLater[T any](entries []T, flight func(*T) *ScheduledFlight,
	d time.Duration, horizon Time) []T {
	shifted := make([]T, 0, len(entries))
	for _, e := range entries {
		f := flight(&e)
		f.SpawnTime = f.SpawnTime.Add(d)
		f.SpawnOffset += d
		if f.Source == TrafficSourceScenario && f.SpawnTime.After(horizon) {
			continue
		}
		shifted = append(shifted, e)
	}
	return shifted
}

// delayScheduled pushes the scenario entries inFlow picks out later by d,
// dropping those pushed past the generation horizon, as shiftScheduledLater
// does. Published entries keep their times. Only some entries move, so the
// result must be re-sorted.
func delayScheduled[T any](entries []T, flight func(*T) *ScheduledFlight, inFlow func(*T) bool,
	d time.Duration, horizon Time) []T {
	delayed := make([]T, 0, len(entries))
	for _, e := range entries {
		if f := flight(&e); inFlow(&e) && f.Source == TrafficSourceScenario {
			f.SpawnTime = f.SpawnTime.Add(d)
			if f.SpawnTime.After(horizon) {
				continue
			}
		}
		delayed = append(delayed, e)
	}
	return delayed
}

// historicalFlights returns the recorded flights at lc's airports over the
// window a sim starting at start reads through at the given rate scale.
// start also keys the decoded-cell cache, so the traffic preview and the sim
// the user launches from it share one decode of the data.
func (ss *CommonState) historicalFlights(lc *LaunchConfig, start time.Time, scale int) ([]traffic.Flight, error) {
	departureAirports, arrivalAirports := lc.IFRAirports()
	flights, err := traffic.ReadFlightDataCellsAround(util.GetResourcesFS(),
		traffic.FlightDataCells(departureAirports, arrivalAirports), start)
	if err != nil {
		return nil, fmt.Errorf("%s historical flight data: %w", ss.Facility, err)
	}
	from := start.Add(-time.Duration(scale) * PrespawnDuration)
	until := start.Add(time.Duration(scale) * HistoricalFlightWindow)
	flights = traffic.SelectFlights(flights, departureAirports, arrivalAirports, db.DB.Airlines, from, until)
	return dropVFRFlights(flights, from, until)
}

// dropVFRFlights removes the flights that traffic.FilesIFR says were flown
// VFR. The weather is the METAR of the flight's airport or, if it has none,
// of the nearest airport that does.
func dropVFRFlights(flights []traffic.Flight, from, until time.Time) ([]traffic.Flight, error) {
	stations, err := wx.METARAirports()
	if err != nil {
		return nil, err
	}
	reports := make(map[av.ICAOAirportCode][]wx.METAR)
	for _, f := range flights {
		if _, ok := reports[f.Airport]; ok {
			continue
		}
		station, ok := nearestMETARStation(f.Airport, stations)
		if !ok {
			reports[f.Airport] = nil
			continue
		}
		metar, err := wx.GetMETAR([]av.ICAOAirportCode{station})
		if err != nil {
			return nil, err
		}
		reports[f.Airport] = metar[station].DecodeWindow(string(station), from, until.Sub(from))
	}
	return util.FilterSlice(flights, func(f traffic.Flight) bool {
		m := reports[f.Airport]
		return traffic.FilesIFR(f, len(m) > 0 && !wx.METARForTime(m, f.Time()).IsVMC())
	}), nil
}

// nearestMETARStation returns the airport itself if it is one of the stations
// and otherwise the station closest to it.
func nearestMETARStation(airport av.ICAOAirportCode, stations []av.ICAOAirportCode) (av.ICAOAirportCode, bool) {
	if slices.Contains(stations, airport) {
		return airport, true
	}
	ap, ok := db.DB.Airports[airport]
	if !ok {
		return "", false
	}
	var nearest av.ICAOAirportCode
	var nearestDistance float32
	for _, station := range stations {
		if sp, ok := db.DB.Airports[station]; ok {
			if d := math.NMDistance2LL(ap.Location, sp.Location); nearest == "" || d < nearestDistance {
				nearest, nearestDistance = station, d
			}
		}
	}
	return nearest, nearest != ""
}
