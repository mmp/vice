// sim/inspect.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"errors"
	"fmt"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/traffic"
	"github.com/mmp/vice/util"
)

// This is what a facility engineering tool asks about a scenario. Two of the
// four answers here are reports on the real-world data vice flies--which of a
// city pair's routes the scenario can fly, and what it would do with each
// flight a published traffic source holds. Both hang off CommonState rather
// than the Sim, so a tool holding the scenario state can run them against the
// route databases and flight data on its own disk; both come from the placement
// code the sim itself runs, so what they report is what would happen. The other
// two are recordings, which do take a sim, since something has to fly the
// aircraft: one of a launched flight from end to end, and one of an hour of the
// scenario's VFR traffic.

///////////////////////////////////////////////////////////////////////////
// City pair routes

// RouteUse is what a scenario does with one real-world route: the exit a
// departure leaves through, the STAR an arrival comes in on and the inbound
// flows that fly it, or the reason the scenario can't fly the route at all.
type RouteUse struct {
	Exit     av.ExitID
	STAR     string
	Flows    []string
	Rerouted bool
	Problem  string
}

// PairRoute is one way a directed airport pair is flown, taken from the
// scenario's own "traffic_routes", the scraped filings, or the FAA route
// databases, together with what the scenario would do with it.
type PairRoute struct {
	Route        string
	Source       string // "scenario", "scraped", or the FAA database's route type
	Aircraft     string // the classes the route is limited to; empty for all of them
	RNAVRequired bool
	DepartureFix string
	Filings      int // scraped: how often the route was filed
	MinAltitude  int // scraped: the filed cruise altitudes
	MaxAltitude  int
	Hours        string // scraped: the local hours it was filed at

	DepartureUse RouteUse
	ArrivalUse   RouteUse
}

// PairRoutes is every route between one directed airport pair. IsDeparture and
// IsArrival say which ends of the pair the scenario flies, and so which of each
// route's two uses were filled in; Notes says why an end it does fly still has
// nothing to fly the routes on.
type PairRoutes struct {
	From, To    av.ICAOAirportCode
	IsDeparture bool
	IsArrival   bool
	Notes       []string
	Routes      []PairRoute
}

// RoutesForPair returns the ways a directed airport pair is really flown and
// what the scenario does with each of them.
func (ss *CommonState) RoutesForPair(from, to av.ICAOAirportCode) PairRoutes {
	from, to = traffic.NormalizeAirportCode(from), traffic.NormalizeAirportCode(to)
	pr := PairRoutes{From: from, To: to}

	// A pair the scenario flies an end of still needs something to fly the
	// routes on there: a runway it is launching, or a flow it is landing.
	departureAirports, arrivalAirports := ss.LaunchConfig.IFRAirports()
	var exits []candidateDeparture
	var arrivals []candidateArrival
	if departureAirports[from] {
		if exits = ss.modeledExits(from); len(exits) > 0 {
			pr.IsDeparture = true
		} else {
			pr.Notes = append(pr.Notes, "No departure runway at "+string(from)+" is enabled.")
		}
	}
	if arrivalAirports[to] {
		if arrivals = ss.candidateArrivals(to, false); len(arrivals) > 0 {
			pr.IsArrival = true
		} else {
			pr.Notes = append(pr.Notes, "No enabled inbound flow lands at "+string(to)+".")
		}
	}

	scenarioRoutes := func(routes av.TrafficRouteSet) {
		for _, r := range routes {
			pr.Routes = append(pr.Routes, PairRoute{Route: r.Route, Source: "scenario",
				Aircraft: r.Aircraft.String()})
		}
	}
	if ap, ok := ss.Airports[from]; ok {
		scenarioRoutes(ap.TrafficRoutes.Departures[to])
	}
	if ap, ok := ss.Airports[to]; ok {
		scenarioRoutes(ap.TrafficRoutes.Arrivals[from])
	}
	for _, r := range db.DB.ScrapedRoutesBetween(from, to) {
		pr.Routes = append(pr.Routes, PairRoute{Route: r.Route, Source: "scraped",
			Aircraft: r.Aircraft.String(), Filings: r.Count, MinAltitude: r.MinAltitude,
			MaxAltitude: r.MaxAltitude, Hours: r.Hours.String()})
	}
	for _, r := range faaFallbackRoutes(from, to) {
		pr.Routes = append(pr.Routes, PairRoute{Route: r.Route, Source: r.Type, Aircraft: r.Aircraft,
			RNAVRequired: r.RNAVRequired, DepartureFix: r.DepartureFix})
	}

	for i := range pr.Routes {
		r := &pr.Routes[i]
		if pr.IsDeparture {
			r.DepartureUse = departureRouteUse(from, to, r.Route, r.DepartureFix, exits)
		}
		if pr.IsArrival {
			r.ArrivalUse = arrivalRouteUse(to, from, r.Route, arrivals)
		}
	}
	return pr
}

// departureRouteUse says which of the scenario's exits a route out of one of
// its airports leaves through. Aircraft type has no say here: whether a route
// goes out a gate the scenario models is a question about the scenario, and a
// route the databases hold is flown by whatever really files it.
func departureRouteUse(from, to av.ICAOAirportCode, route, departureFix string,
	candidates []candidateDeparture) RouteUse {
	if c, ok := departureExit(route, from, to, departureFix, candidates); ok {
		return RouteUse{Exit: c.dep.Exit}
	}
	return RouteUse{Problem: "no modeled exit"}
}

// modeledExits collects a candidate departure for every exit the scenario's
// enabled departure flows at an airport model. It is compatibleDepartures
// without the aircraft type: where that picks the route a particular aircraft
// flies to each exit, this one asks only which exits are there at all.
func (ss *CommonState) modeledExits(airport av.ICAOAirportCode) []candidateDeparture {
	lc := &ss.LaunchConfig
	var candidates []candidateDeparture
	for _, runway := range util.SortedMapKeys(lc.DepartureEnabled[airport]) {
		for _, category := range lc.enabledDepartureCategories(airport, runway) {
			ap, rwy, allRoutes, err := ss.departureConfiguration(airport, runway, category)
			if err != nil {
				continue
			}
			exitRoutes := make(map[av.ExitID]*av.ExitRoute, len(allRoutes))
			for exit, routes := range allRoutes {
				if len(routes) > 0 && (rwy.Category == "" || rwy.Category == ap.ExitCategory(exit)) {
					exitRoutes[exit] = routes[0]
				}
			}
			exits := util.SortedMapKeys(exitRoutes)
			// One backing array per category, so the pointers stay valid as
			// the slice below grows.
			synthesized := make([]av.Departure, len(exits))
			for i, exit := range exits {
				synthesized[i] = av.Departure{Exit: exit}
				candidates = append(candidates, candidateDeparture{ap, rwy, exitRoutes, &synthesized[i]})
			}
		}
	}
	return candidates
}

// arrivalRouteUse says which of the scenario's inbound flows a route into one
// of its airports comes in on. A route that ends with a STAR belongs to the
// flows that fly it, or else to those that ATC would reroute it onto; one with
// no STAR--GA and terminal-en-route traffic--comes in through the gate nearest
// its origin. Which arrival of a flow ends up carrying a particular aircraft is
// settled at spawn, when there is an aircraft to settle it for; what matters
// here is that some flow flies the route at all.
func arrivalRouteUse(to, from av.ICAOAirportCode, route string, candidates []candidateArrival) RouteUse {
	star, _ := av.RouteSTAR(db.Lookups{}, route, to)
	if star == "" {
		if c, ok := nearestSpawnToOrigin(candidates, to, from); ok {
			return RouteUse{Flows: []string{c.group}}
		}
		return RouteUse{Problem: "nothing comes in from " + string(from)}
	}

	flows := make(map[string]bool)
	for _, c := range candidates {
		if c.arr.ServesSTAR(star) {
			flows[c.group] = true
		}
	}
	rerouted := len(flows) == 0
	if rerouted {
		for _, c := range reroutedArrivals(candidates, to, star) {
			flows[c.group] = true
		}
	}
	if len(flows) == 0 {
		return RouteUse{STAR: star, Problem: "no arrival flies the " + star}
	}
	return RouteUse{STAR: star, Flows: util.SortedMapKeys(flows), Rerouted: rerouted}
}

///////////////////////////////////////////////////////////////////////////
// Published traffic

// TrafficQuery selects the published traffic to report on: which source, when
// it starts, and which timetable when the source is one.
type TrafficQuery struct {
	Source           TrafficSource
	Start            time.Time
	TimetableAirport av.ICAOAirportCode
	TimetableID      string
}

// FlightOutcome is what becomes of a published flight in the scenario.
type FlightOutcome int

const (
	// FlightFlown: the scenario has a runway and exit, or an arrival, for it.
	FlightFlown FlightOutcome = iota
	// FlightDisabled: it is dropped because the flow that would fly it--an
	// inbound flow, or a runway's departures--is switched off.
	FlightDisabled
	// FlightDropped: nothing the scenario models can carry it.
	FlightDropped
)

// PublishedFlight is one flight of a published traffic source and what the
// scenario does with it: where it leaves from or comes in on, the route it
// files, and why it won't fly if it won't.
type PublishedFlight struct {
	Callsign     string
	AircraftType string
	Departure    bool
	From, To     av.ICAOAirportCode
	Published    time.Time

	Runway av.RunwayID // departures
	Exit   av.ExitID

	Flow         string // arrivals
	ArrivalIndex int
	STAR         string
	ReroutedFrom string             // the STAR filed, when the flight is rerouted onto the arrival's STAR
	Substitute   av.ICAOAirportCode // the origin stood in for, if any

	Route   string
	How     string // how the route and the exit or arrival were chosen
	Outcome FlightOutcome
	Problem string // why the flight won't fly, when it won't
}

// PublishedTraffic is what a published traffic source would fly in the scenario
// over the window starting at the selected time.
type PublishedTraffic struct {
	Source  TrafficSource
	Start   time.Time
	End     time.Time
	Flights []PublishedFlight
	// Excluded is what the source holds that never reaches the scenario at all:
	// helicopters, second records of one operation, and the return legs of
	// trips within the facility.
	Excluded []string
}

// PublishedTrafficReport reports what the scenario would do with every flight a
// published traffic source holds for the given start time. Reading the flight
// data off disk is the slow part; it takes a fraction of a second.
func (ss *CommonState) PublishedTrafficReport(q TrafficQuery) (PublishedTraffic, error) {
	report := PublishedTraffic{Source: q.Source, Start: q.Start}
	var flights []traffic.Flight
	switch q.Source {
	case TrafficSourceHistorical:
		report.End = q.Start.Add(HistoricalFlightWindow)
		// The weather that a sim starting then would use.
		stations, reports, err := loadWeatherStations(ss.Airports, ss.Center,
			ss.FacilityAdaptation.CullDistance(ss.Facility), q.Start)
		if err != nil {
			return PublishedTraffic{}, err
		}
		flights, err = ss.historicalFlights(&ss.LaunchConfig, q.Start, 1, func(airport av.ICAOAirportCode, t time.Time) bool {
			return metarIMC(stations, reports, airport, t)
		})
		if err != nil {
			return PublishedTraffic{}, err
		}

	case TrafficSourceTimetable:
		catalog, err := traffic.LoadAirportTimetables(util.GetResourcesFS(), q.TimetableAirport)
		if err != nil {
			return PublishedTraffic{}, err
		}
		timetable, ok := catalog.Find(q.TimetableAirport, q.TimetableID)
		if !ok {
			return PublishedTraffic{}, fmt.Errorf("timetable %q not found for %s",
				q.TimetableID, q.TimetableAirport)
		}
		minute, err := TimetableStartMinute(q.Start, q.TimetableAirport)
		if err != nil {
			return PublishedTraffic{}, err
		}
		// A timetable is a day's worth of flights however fast a sim reads
		// through them, so the report shows the whole cycle at its own pace.
		lc := ss.LaunchConfig
		lc.TimetableStartMinute = minute
		lc.PublishedDepartureRateScale, lc.PublishedArrivalRateScale = 1, 1
		report.End = q.Start.Add(24 * time.Hour)
		flights = timetableFlights(NewSimTime(q.Start), timetable, &lc)

	default:
		return PublishedTraffic{}, fmt.Errorf("%s traffic comes from the launch config's rates, "+
			"so there are no published flights to report", q.Source)
	}

	flights, rotorcraft := dropRotorcraft(flights)
	flights, repeated := dropRepeatedRecords(flights)
	flights, returned := dropReturnedLegs(flights)
	note := func(n int, format string) {
		if n > 0 {
			report.Excluded = append(report.Excluded, fmt.Sprintf(format, n))
		}
	}
	note(rotorcraft, "%d helicopter flights")
	note(repeated, "%d flights the data records more than once")
	note(returned, "%d arrivals from another of the facility's airports, flying as departures")

	routed := makeRoutedPairs()
	report.Flights = make([]PublishedFlight, len(flights))
	for i, flight := range flights {
		pf := PublishedFlight{Callsign: flight.Callsign, AircraftType: flight.AircraftType,
			Departure: flight.Departure, Published: flight.Time()}
		if flight.Departure {
			pf.From, pf.To = flight.Airport, flight.Other
			ss.reportDeparture(&pf, routed)
		} else {
			pf.From, pf.To = flight.Other, flight.Airport
			ss.reportArrival(&pf, routed)
		}
		report.Flights[i] = pf
	}
	return report, nil
}

// reportDeparture fills in the runway, exit, and route a published departure
// would leave on, or why no runway the scenario is launching can fly it.
func (ss *CommonState) reportDeparture(pf *PublishedFlight, routed routedPairs) {
	e := ScheduledDeparture{ScheduledFlight: ScheduledFlight{
		Callsign:         pf.Callsign,
		AircraftType:     pf.AircraftType,
		DepartureAirport: pf.From,
		ArrivalAirport:   pf.To,
	}}
	runway, _, choice, err := ss.resolvePublishedDepartureRunway(&e, routed, nil)
	if err != nil {
		err = ss.departureDropReason(&e, routed, err)
		pf.Outcome = util.Select(errors.Is(err, errFlowDisabled), FlightDisabled, FlightDropped)
		pf.Problem, pf.Route = err.Error(), choice.route
		return
	}
	placement := ss.placement(choice, pf.From, pf.To)
	pf.Runway, pf.Exit = runway, placement.dep.Exit
	pf.Route, pf.How = placement.dep.WaypointsString, placement.how
}

// reportArrival fills in the flow and arrival a published arrival would come in
// on, or why the scenario has no way to fly it.
func (ss *CommonState) reportArrival(pf *PublishedFlight, routed routedPairs) {
	placement, err := ss.placeArrival(pf.To, pf.From, pf.AircraftType, routed)
	if err != nil {
		pf.Outcome = util.Select(errors.Is(err, errFlowDisabled), FlightDisabled, FlightDropped)
		pf.Problem, pf.Route = err.Error(), placement.filedRoute
		return
	}
	pf.Flow, pf.ArrivalIndex = placement.group, placement.index
	pf.Route, pf.How, pf.Substitute = placement.filedRoute, placement.how, placement.substitute
	if flow, ok := ss.InboundFlows[placement.group]; ok && placement.index < len(flow.Arrivals) {
		arr := &flow.Arrivals[placement.index]
		pf.STAR = arr.STAR
		if route := rerouteSTAR(pf.Route, pf.To, arr); route != pf.Route {
			pf.ReroutedFrom, _ = av.RouteFiledSTAR(db.Lookups{}, pf.Route, pf.To)
			pf.Route = route
		}
	}
}

///////////////////////////////////////////////////////////////////////////
// Flight recording

// maxRecordedFlightSeconds bounds how far a recording run drives the clock. A
// departure or arrival is flown in well under an hour; anything still airborne
// after this is going around in circles and the run stops rather than never
// returning.
const maxRecordedFlightSeconds = 4 * 60 * 60

// FlightSample is where an aircraft was at one moment of a recorded flight.
type FlightSample struct {
	Location    math.Point2LL
	Altitude    float32
	Groundspeed float32
}

// FlightRecording is an aircraft's flight, from when the run found it flying
// until the sim deleted it or the run ended. The samples are Interval apart
// starting at Start, so playback can index straight into them.
type FlightRecording struct {
	Callsign     av.ADSBCallsign
	AircraftType string
	Departure    bool

	DepartureAirport av.ICAOAirportCode
	ArrivalAirport   av.ICAOAirportCode
	SID              string
	STAR             string
	Route            string

	Start    Time
	Interval time.Duration
	Samples  []FlightSample
}

// End is the moment the aircraft was last seen.
func (r *FlightRecording) End() Time {
	return r.Start.Add(time.Duration(max(len(r.Samples)-1, 0)) * r.Interval)
}

// Index returns the index of the last sample at or before t, or of the first
// one if t is before the recording starts. The recording must have samples.
func (r *FlightRecording) Index(t Time) int {
	return math.Clamp(int(t.Sub(r.Start)/r.Interval), 0, len(r.Samples)-1)
}

// At returns where the aircraft was at t, interpolated between the samples on
// either side of it, or false if the recording doesn't cover t.
func (r *FlightRecording) At(t Time) (FlightSample, bool) {
	if len(r.Samples) == 0 || t.Before(r.Start) || t.After(r.End()) {
		return FlightSample{}, false
	}
	i := r.Index(t)
	s := r.Samples[i]
	if i+1 == len(r.Samples) {
		return s, true
	}
	next := r.Samples[i+1]
	x := float32((t.Sub(r.Start) - time.Duration(i)*r.Interval).Seconds() / r.Interval.Seconds())
	return FlightSample{
		Location:    math.Lerp2f(x, s.Location, next.Location),
		Altitude:    math.Lerp(x, s.Altitude, next.Altitude),
		Groundspeed: math.Lerp(x, s.Groundspeed, next.Groundspeed),
	}, true
}

func (r *FlightRecording) addSample(ac *Aircraft) {
	r.Samples = append(r.Samples, FlightSample{
		Location:    ac.Position(),
		Altitude:    ac.Altitude(),
		Groundspeed: ac.GS(),
	})
}

// FlightRecordings is what one recording run produced.
type FlightRecordings struct {
	Recordings []FlightRecording
	// Truncated says the run hit its limit with aircraft still flying, so
	// their recordings stop short of where they would have ended.
	Truncated bool
}

// RecordFlights runs the sim forward a second at a time until every aircraft it
// is flying has been deleted, recording where each one was at each second. It
// is how a tool watches a route be flown without having to sit through it: the
// whole flight is simulated at once and played back afterwards, which is also
// what makes going back in time possible when the sim itself only goes forward.
func (s *Sim) RecordFlights() FlightRecordings {
	var result FlightRecordings
	recordings := make(map[av.ADSBCallsign]*FlightRecording)
	seconds := 0
	for ; len(s.Aircraft) > 0; seconds++ {
		if seconds == maxRecordedFlightSeconds {
			result.Truncated = true
			break
		}
		for _, callsign := range util.SortedMapKeys(s.Aircraft) {
			ac := s.Aircraft[callsign]
			r, ok := recordings[callsign]
			if !ok {
				r = s.newRecording(ac, time.Second)
				recordings[callsign] = r
			}
			r.addSample(ac)
		}

		s.State.SimTime = s.State.SimTime.Add(time.Second)
		s.updateState()
	}

	// The clock has jumped by however long the flights took; without this the
	// sim would try to make up all of it on its next update.
	s.updateTimeSlop = 0
	s.lastSimUpdateTime = time.Now()
	s.lastControlCommandTime = time.Now()
	s.publish()

	for _, callsign := range util.SortedMapKeys(recordings) {
		result.Recordings = append(result.Recordings, *recordings[callsign])
	}
	return result
}

func (s *Sim) newRecording(ac *Aircraft, interval time.Duration) *FlightRecording {
	r := &FlightRecording{
		Callsign:         ac.ADSBCallsign,
		AircraftType:     ac.AircraftType,
		Departure:        ac.DepartedHere(),
		DepartureAirport: ac.DepartureAirport,
		ArrivalAirport:   ac.ArrivalAirport,
		SID:              ac.SID,
		STAR:             ac.STAR,
		Start:            s.State.SimTime,
		Interval:         interval,
	}
	if fp := s.aircraftFlightPlan(ac); fp != nil {
		r.Route = fp.Route
	}
	return r
}

///////////////////////////////////////////////////////////////////////////
// VFR traffic recording

const (
	// vfrRecordingDuration is how much of a scenario's peak VFR traffic is
	// recorded.
	vfrRecordingDuration = time.Hour
	// vfrRecordingInterval is the time between the samples of each flight:
	// short enough that the turns of the traffic pattern keep their shape.
	vfrRecordingInterval = 5 * time.Second
)

// VFRFlightRecording is a VFR flight from when it took off, or from when the
// run started if it was already airborne.
type VFRFlightRecording struct {
	FlightRecording
	Pattern bool // it stays in the traffic pattern of its airport
}

// VFRTrafficRecording is the VFR traffic that a scenario has from Start to End.
type VFRTrafficRecording struct {
	Start, End Time
	Flights    []VFRFlightRecording
	Runways    map[av.ICAOAirportCode]av.RunwayID // that VFR traffic used
}

// RecordPeakVFRTraffic runs the configured scenario with only its VFR traffic
// in the best conditions for it, when the traffic is at the full rates that the
// scenario gives, and records an hour of it. The run starts with the traffic
// that the scenario's prespawn puts in the air. The wind is that of the day:
// without any, every airport would use the runway that faces closest to south.
func RecordPeakVFRTraffic(config NewSimConfiguration, lg *log.Logger) VFRTrafficRecording {
	lc := &config.LaunchConfig
	lc.TrafficSource = TrafficSourceScenario
	lc.DepartureMode = LaunchAutomatic
	lc.DepartureRateScale, lc.InboundFlowRateScale, lc.EmergencyAircraftRate = 0, 0, 0
	lc.VFFRequestRate = 0

	config.StartTime = peakVFRTime(config.StartTime, config.Airports)

	s := NewSim(config, lg)
	defer s.Destroy()
	// Without reports, the weather holds no VFR traffic back.
	s.WeatherStations, s.METAR = nil, nil
	s.Activate(lg, config.WXProvider)
	s.Prespawn()

	return s.recordVFRTraffic()
}

// peakVFRTime returns 11 am on the last Saturday up to t where the airports
// with VFR departures are. VFR traffic is at its peak from then until noon, and
// it also is for the hour before and after that, so it doesn't matter if some
// of the airports are in the next time zone over.
func peakVFRTime(t time.Time, airports map[av.ICAOAirportCode]*av.Airport) time.Time {
	zone := time.UTC
	for icao, ap := range util.SortedMap(airports) {
		if z, ok := db.DB.AirportTimeZone(icao); ok && ap.VFRRateSum() > 0 {
			zone = z
			break
		}
	}
	t = t.In(zone)
	sinceSaturday := int(t.Weekday()-time.Saturday+7) % 7
	return time.Date(t.Year(), t.Month(), t.Day()-sinceSaturday, 11, 0, 0, 0, zone)
}

func (s *Sim) recordVFRTraffic() VFRTrafficRecording {
	result := VFRTrafficRecording{
		Start:   s.State.SimTime,
		End:     s.State.SimTime.Add(vfrRecordingDuration),
		Runways: make(map[av.ICAOAirportCode]av.RunwayID),
	}
	for icao, rwy := range s.State.VFRRunways {
		result.Runways[icao] = rwy.Id
	}
	recordings := make(map[*Aircraft]*VFRFlightRecording)
	var order []*VFRFlightRecording
	for {
		for callsign, ac := range util.SortedMap(s.Aircraft) {
			r, ok := recordings[ac]
			if !ok {
				if !ac.IsAirborne() {
					continue
				}
				r = &VFRFlightRecording{
					FlightRecording: *s.newRecording(ac, vfrRecordingInterval),
					Pattern:         s.isPatternAircraft(ac.DepartureAirport, callsign),
				}
				recordings[ac] = r
				order = append(order, r)
			}
			r.addSample(ac)
		}
		if !s.State.SimTime.Before(result.End) {
			break
		}
		for range vfrRecordingInterval / time.Second {
			s.State.SimTime = s.State.SimTime.Add(time.Second)
			s.updateState()
		}
	}

	result.Flights = util.MapSlice(order, func(r *VFRFlightRecording) VFRFlightRecording { return *r })
	return result
}
