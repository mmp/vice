// sim/traffic_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/traffic"
	"github.com/mmp/vice/util"
)

// publishedProviderTestSim builds the minimal Sim the published-traffic provider needs:
// the user-selected start time, the sim clock rewound for prespawn (which is
// when the provider is first built), a "TEST" inbound flow into KMSP, and two
// departure runways there with a gate apiece. The aviation database is swapped
// for a synthetic one with no city-pair routes, so every flight places through
// the great-circle gate and the tests stay independent of the real route data.
//
// The flow's rate is zero on purpose: that is how much traffic the scenario's own
// generator makes and has no bearing on published arrivals, which arrive when the
// data says. Listing the flow at all is what makes it a way into KMSP, so it is
// enabled here exactly as MakeLaunchConfig would leave it.
func publishedProviderTestSim(t *testing.T, start Time) *Sim {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KMSP": {Id: "KMSP", Location: math.Point2LL{-93.2, 44.9}},
			"KATL": {Id: "KATL", Location: math.Point2LL{-84.4, 33.6}},
			"KORD": {Id: "KORD", Location: math.Point2LL{-87.9, 42.0}},
			"KDEN": {Id: "KDEN", Location: math.Point2LL{-104.7, 39.9}},
		},
		Fixes: map[string]db.Fix{
			"DEPSE": {Id: "DEPSE", Location: math.Point2LL{-92.0, 44.0}},
			"DEPSW": {Id: "DEPSW", Location: math.Point2LL{-94.5, 44.0}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	s := NewTestSim(testLogger())
	s.Selection.StartTime = start.Time()
	s.State.NmPerLongitude = 45
	s.State.SimTime = NewSimTime(start.Time().Add(-PrespawnDuration))
	s.State.LaunchConfig = LaunchConfig{
		// The tests all start at 14:00, which is where their timetables' days
		// start too.
		TimetableStartMinute:        14 * 60,
		PublishedArrivalRateScale:   1,
		PublishedDepartureRateScale: 1,
		InboundFlowRates:            map[string]map[string]float32{"TEST": {"KMSP": 0}},
		InboundFlowEnabled:          map[string]map[string]bool{"TEST": {"KMSP": true}},
		DepartureEnabled: map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool{
			"KMSP": {"12L": {"": true}, "30R": {"": true}},
		},
	}
	s.State.Airports = map[av.ICAOAirportCode]*av.Airport{
		"KMSP": {
			DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
				"12L": {"DEPSE": {{}}},
				"30R": {"DEPSW": {{}}},
			},
		},
	}
	s.State.DepartureRunways = []DepartureRunway{
		{Airport: "KMSP", Runway: "12L"},
		{Airport: "KMSP", Runway: "30R"},
	}
	// Two gates, so that each of the origins above has one pointing plausibly
	// its way.
	s.State.InboundFlows = map[string]*av.InboundFlow{
		"TEST": {
			Arrivals: []av.Arrival{
				{
					Airports:  []av.ICAOAirportCode{"KMSP"},
					Waypoints: oneRoute(av.WaypointArray{{Fix: "GATSE", Location: math.Point2LL{-92.5, 44.0}}}),
				},
				{
					Airports:  []av.ICAOAirportCode{"KMSP"},
					Waypoints: oneRoute(av.WaypointArray{{Fix: "GATWE", Location: math.Point2LL{-95.5, 44.7}}}),
				},
			},
		},
	}
	return s
}

// testFlight is one published flight on a fixed day, named the way the flight
// data names them: the facility airport it operates at and the airport at the
// other end.
func testFlight(callsign string, airport, other av.ICAOAirportCode, departure bool, hour, minute int) traffic.Flight {
	return traffic.Flight{
		Airport:      airport,
		Callsign:     callsign,
		Other:        other,
		AircraftType: "C560",
		Day:          traffic.FlightDataDayNumber(time.Date(2026, time.July, 14, 0, 0, 0, 0, time.UTC)),
		Minute:       hour*60 + minute,
		Departure:    departure,
	}
}

func flightNames(flights []traffic.Flight) []string {
	names := make([]string, len(flights))
	for i, f := range flights {
		direction := "arrives"
		if f.Departure {
			direction = "departs"
		}
		names[i] = fmt.Sprintf("%s %s %s", f.Callsign, direction, f.Airport)
	}
	return names
}

// A flight whose ADS-B track came in pieces is recorded once per piece, so it
// must be flown once rather than as several aircraft sharing a callsign.
func TestDropRepeatedRecords(t *testing.T) {
	for _, test := range []struct {
		name    string
		flights []traffic.Flight
		want    []string
	}{
		{
			name: "the same departure recorded twice a minute apart",
			flights: []traffic.Flight{
				testFlight("JTL881", "KORD", "KBMG", true, 11, 33),
				testFlight("JTL881", "KORD", "KBMG", true, 11, 34),
			},
			want: []string{"JTL881 departs KORD"},
		},
		{
			name: "repeats that disagree about the other airport are still one flight",
			flights: []traffic.Flight{
				testFlight("UAL219", "KORD", "PHNL", true, 14, 55),
				testFlight("UAL219", "KORD", "KHAF", true, 14, 55),
			},
			want: []string{"UAL219 departs KORD"},
		},
		{
			name: "a turnaround is two operations, not a repeat",
			flights: []traffic.Flight{
				testFlight("AAL2151", "KMSP", "KCLT", false, 17, 7),
				testFlight("AAL2151", "KMSP", "KCLT", true, 17, 47),
			},
			want: []string{"AAL2151 arrives KMSP", "AAL2151 departs KMSP"},
		},
		{
			name: "the same operation hours later is a second flight",
			flights: []traffic.Flight{
				testFlight("N435FG", "KMDW", "KJAX", true, 8, 0),
				testFlight("N435FG", "KMDW", "KJAX", true, 18, 6),
			},
			want: []string{"N435FG departs KMDW", "N435FG departs KMDW"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			kept, dropped := dropRepeatedRecords(test.flights)
			if got := flightNames(kept); !slices.Equal(got, test.want) {
				t.Errorf("kept %v, want %v", got, test.want)
			}
			if want := len(test.flights) - len(test.want); dropped != want {
				t.Errorf("dropped %d, want %d", dropped, want)
			}
		})
	}
}

// A flight between two of a facility's airports is recorded at both ends, so it
// must be flown once--as its departure--rather than as two aircraft sharing a
// callsign.
func TestDropReturnedLegs(t *testing.T) {
	for _, test := range []struct {
		name    string
		flights []traffic.Flight
		want    []string
	}{
		{
			name: "leg recorded at both ends flies as its departure",
			flights: []traffic.Flight{
				testFlight("N5367H", "KARR", "KDPA", true, 20, 43),
				testFlight("N5367H", "KDPA", "KARR", false, 20, 50),
			},
			want: []string{"N5367H departs KARR"},
		},
		{
			name: "arrival from outside the facility is untouched",
			flights: []traffic.Flight{
				testFlight("DAL1", "KMSP", "KATL", false, 14, 12),
			},
			want: []string{"DAL1 arrives KMSP"},
		},
		{
			name: "each leg of a round trip is recognized on its own",
			flights: []traffic.Flight{
				testFlight("N37RD", "KLOT", "KARR", true, 16, 33),
				testFlight("N37RD", "KARR", "KLOT", false, 16, 45),
				testFlight("N37RD", "KARR", "KLOT", true, 17, 21),
				testFlight("N37RD", "KLOT", "KARR", false, 17, 32),
			},
			want: []string{"N37RD departs KLOT", "N37RD departs KARR"},
		},
		{
			name: "the same callsign flown again hours later is a separate flight",
			flights: []traffic.Flight{
				testFlight("JLG426", "KMDW", "KDPA", true, 10, 0),
				testFlight("JLG426", "KDPA", "KMDW", false, 16, 0),
			},
			want: []string{"JLG426 departs KMDW", "JLG426 arrives KDPA"},
		},
		{
			name: "a departure elsewhere doesn't stand in for the arrival's own",
			flights: []traffic.Flight{
				testFlight("EJA610", "KORD", "KMDW", true, 2, 28),
				testFlight("EJA610", "KDPA", "KARR", false, 2, 44),
			},
			want: []string{"EJA610 departs KORD", "EJA610 arrives KDPA"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			kept, dropped := dropReturnedLegs(test.flights)
			if got := flightNames(kept); !slices.Equal(got, test.want) {
				t.Errorf("kept %v, want %v", got, test.want)
			}
			if want := len(test.flights) - len(test.want); dropped != want {
				t.Errorf("dropped %d, want %d", dropped, want)
			}
		})
	}
}

///////////////////////////////////////////////////////////////////////////
// Traffic preview

// previewStart is the start time the preview tests select; testFlight's flights
// are on the same day.
var previewStart = time.Date(2026, time.July, 14, 14, 0, 0, 0, time.UTC)

// previewLaunchConfig flies historical traffic to and from KMSP with every flow
// the preview consults switched on. The rates are zero because they say how much
// traffic the scenario's own generator would make, which has no bearing on
// published traffic; listing the flows at all is what makes them ways in and out.
func previewLaunchConfig() *LaunchConfig {
	return &LaunchConfig{
		TrafficSource:               TrafficSourceHistorical,
		PublishedArrivalRateScale:   1,
		PublishedDepartureRateScale: 1,
		DepartureRates:              map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{"KMSP": {"30L": {"": 0}}},
		DepartureEnabled:            map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool{"KMSP": {"30L": {"": true}}},
		InboundFlowRates:            map[string]map[string]float32{"TEST": {"KMSP": 0}},
		InboundFlowEnabled:          map[string]map[string]bool{"TEST": {"KMSP": true}},
	}
}

// countsByMinute reports the minutes an operation was counted in, leaving out
// the empty ones so that a test can name only what it expects.
func countsByMinute(counts []uint16) map[int]int {
	byMinute := make(map[int]int)
	for minute, count := range counts {
		if count > 0 {
			byMinute[minute] = int(count)
		}
	}
	return byMinute
}

func totalCount(counts []uint16) int {
	return util.ReduceSlice(counts, 0, func(c uint16, total int) int { return total + int(c) })
}

// lastCountedMinute is the last minute anything was counted in, or -1 if
// nothing was.
func lastCountedMinute(counts []uint16) int {
	last := -1
	for minute, count := range counts {
		if count > 0 {
			last = minute
		}
	}
	return last
}

func TestTrafficCountsBinsOperationsByMinute(t *testing.T) {
	pad := int(TrafficCountsPad / time.Minute)
	flights := []traffic.Flight{
		testFlight("DAL1", "KMSP", "KJFK", true, 12, 0),  // before the preview reaches back
		testFlight("DAL2", "KMSP", "KATL", true, 13, 45), // in the pad ahead of the start
		testFlight("DAL3", "KMSP", "KORD", true, 14, 0),  // at the start
		testFlight("DAL4", "KMSP", "KDEN", false, 15, 30),
		testFlight("DAL5", "KMSP", "KBOS", true, 17, 0), // past the end
	}

	departures, arrivals, _, err := TrafficCounts(util.GetResourcesFS(), previewLaunchConfig(), previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if len(departures) != TrafficCountsMinutes || len(arrivals) != TrafficCountsMinutes {
		t.Fatalf("got %d/%d counts, want %d", len(departures), len(arrivals), TrafficCountsMinutes)
	}

	if got, want := countsByMinute(departures), map[int]int{pad - 15: 1, pad: 1}; !maps.Equal(got, want) {
		t.Errorf("departures at %v, want %v", got, want)
	}
	if got, want := countsByMinute(arrivals), map[int]int{pad + 90: 1}; !maps.Equal(got, want) {
		t.Errorf("arrivals at %v, want %v", got, want)
	}
}

// The preview has to leave out what the sim will: an airport with all of its
// flows switched off flies nothing, whatever the data says it did.
func TestTrafficCountsSkipsDisabledFlows(t *testing.T) {
	flights := []traffic.Flight{
		testFlight("DAL1", "KMSP", "KORD", true, 14, 10),
		testFlight("DAL2", "KMSP", "KDEN", false, 14, 20),
	}

	noDepartures := previewLaunchConfig()
	noDepartures.DepartureEnabled["KMSP"]["30L"][""] = false
	departures, arrivals, _, err := TrafficCounts(util.GetResourcesFS(), noDepartures, previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(departures); got != 0 {
		t.Errorf("%d departures with the runway off, want 0", got)
	}
	if got := totalCount(arrivals); got != 1 {
		t.Errorf("%d arrivals with the runway off, want 1", got)
	}

	noArrivals := previewLaunchConfig()
	noArrivals.InboundFlowEnabled["TEST"]["KMSP"] = false
	departures, arrivals, _, err = TrafficCounts(util.GetResourcesFS(), noArrivals, previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(departures); got != 1 {
		t.Errorf("%d departures with the flow off, want 1", got)
	}
	if got := totalCount(arrivals); got != 0 {
		t.Errorf("%d arrivals with the flow off, want 0", got)
	}
}

// A rate scale doesn't pick and choose among the flights: they all fly, in less
// of the sim's clock. So the preview counts the same operations either way, and
// scaling up is visible in how far into the window the last one falls.
func TestTrafficCountsHonorsPublishedRateScales(t *testing.T) {
	var flights []traffic.Flight
	for i := range 40 {
		flights = append(flights, testFlight(fmt.Sprintf("DAL%d", i), "KMSP", "KORD", true, 14, 2*i))
		flights = append(flights, testFlight(fmt.Sprintf("AAL%d", i), "KMSP", "KDEN", false, 14, 2*i+1))
	}
	pad := int(TrafficCountsPad / time.Minute)

	all := previewLaunchConfig()
	departures, arrivals, _, err := TrafficCounts(util.GetResourcesFS(), all, previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(departures); got != 40 {
		t.Fatalf("%d departures at 1x, want 40", got)
	}
	if got := totalCount(arrivals); got != 40 {
		t.Fatalf("%d arrivals at 1x, want 40", got)
	}
	if got, want := lastCountedMinute(departures), pad+78; got != want {
		t.Errorf("last departure at minute %d at 1x, want %d", got, want)
	}

	none := previewLaunchConfig()
	none.PublishedDepartureRateScale = 0
	departures, arrivals, _, err = TrafficCounts(util.GetResourcesFS(), none, previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(departures); got != 0 {
		t.Errorf("%d departures at 0x, want 0", got)
	}
	if got := totalCount(arrivals); got != 40 {
		t.Errorf("%d arrivals with departures at 0x, want 40", got)
	}

	fast := previewLaunchConfig()
	fast.PublishedDepartureRateScale = 2
	departures, arrivals, _, err = TrafficCounts(util.GetResourcesFS(), fast, previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(departures); got != 40 {
		t.Errorf("%d departures at 2x, want 40", got)
	}
	if got, want := lastCountedMinute(departures), pad+39; got != want {
		t.Errorf("last departure at minute %d at 2x, want %d", got, want)
	}
	if got, want := lastCountedMinute(arrivals), pad+79; got != want {
		t.Errorf("last arrival at minute %d with departures at 2x, want %d", got, want)
	}
}

// The dedup the provider does has to happen here too, or the preview promises
// traffic the sim then merges away.
func TestTrafficCountsMergesRepeatedRecords(t *testing.T) {
	flights := []traffic.Flight{
		testFlight("DAL1", "KMSP", "KATL", true, 14, 10),
		testFlight("DAL1", "KMSP", "KORD", true, 14, 12),
	}

	departures, _, _, err := TrafficCounts(util.GetResourcesFS(), previewLaunchConfig(), previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(departures); got != 1 {
		t.Errorf("%d departures, want 1: the two records are one flight", got)
	}
}

// Scenario traffic comes at the rates the user sets, so there is nothing here to
// preview and saying so beats returning an empty plot that reads as "no traffic".
func TestTrafficCountsRejectsScenarioTraffic(t *testing.T) {
	lc := previewLaunchConfig()
	lc.TrafficSource = TrafficSourceScenario
	if _, _, _, err := TrafficCounts(util.GetResourcesFS(), lc, previewStart, nil); err == nil {
		t.Error("previewing scenario traffic succeeded, want an error")
	}
}

// Traffic the scenario flies only for realism is not the user's to work, so a
// preview of what a start time brings them leaves it out.
func TestTrafficCountsSkipsBackgroundTraffic(t *testing.T) {
	flights := []traffic.Flight{
		testFlight("DAL1", "KMSP", "KORD", true, 14, 10),
		testFlight("DAL2", "KMSP", "KDEN", false, 14, 20),
	}

	backgroundDepartures := previewLaunchConfig()
	backgroundDepartures.DepartureBackground = map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool{
		"KMSP": {"30L": {"": true}},
	}
	departures, arrivals, _, err := TrafficCounts(util.GetResourcesFS(), backgroundDepartures, previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(departures); got != 0 {
		t.Errorf("%d departures from a background flow, want 0", got)
	}
	if got := totalCount(arrivals); got != 1 {
		t.Errorf("%d arrivals, want 1: only the departures are background", got)
	}

	backgroundArrivals := previewLaunchConfig()
	backgroundArrivals.InboundFlowBackground = map[string]map[string]bool{"TEST": {"KMSP": true}}
	departures, arrivals, _, err = TrafficCounts(util.GetResourcesFS(), backgroundArrivals, previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(departures); got != 1 {
		t.Errorf("%d departures, want 1: only the arrivals are background", got)
	}
	if got := totalCount(arrivals); got != 0 {
		t.Errorf("%d arrivals into a background flow, want 0", got)
	}
}

// The per-airport totals are the same traffic the minute counts hold, just
// keyed the other way, so an airport with nothing worked--flows off or flown
// only for realism--doesn't appear at all.
func TestTrafficCountsAirportOperations(t *testing.T) {
	lc := previewLaunchConfig()
	lc.DepartureRates["KSTP"] = map[av.RunwayID]map[string]float32{"32": {"": 0}}
	lc.DepartureEnabled["KSTP"] = map[av.RunwayID]map[string]bool{"32": {"": true}}
	lc.DepartureBackground = map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool{
		"KSTP": {"32": {"": true}},
	}

	flights := []traffic.Flight{
		testFlight("DAL1", "KMSP", "KORD", true, 14, 10),
		testFlight("DAL2", "KMSP", "KDEN", false, 14, 20),
		testFlight("DAL3", "KMSP", "KATL", false, 14, 30),
		testFlight("SCX1", "KSTP", "KMDW", true, 14, 40),
	}

	departures, arrivals, operations, err := TrafficCounts(util.GetResourcesFS(), lc, previewStart, flights)
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got, want := operations, map[av.ICAOAirportCode]int{"KMSP": 3}; !maps.Equal(got, want) {
		t.Errorf("operations = %v, want %v", got, want)
	}
	if got, want := totalCount(departures)+totalCount(arrivals), 3; got != want {
		t.Errorf("minute counts total %d, want %d to match the operations", got, want)
	}
}

// An airport a background flow serves is still the user's if some other flow
// brings them traffic there.
func TestTrafficCountsKeepsAirportsWithOneWorkedFlow(t *testing.T) {
	lc := previewLaunchConfig()
	lc.InboundFlowRates["QUIET"] = map[string]float32{"KMSP": 0}
	lc.InboundFlowEnabled["QUIET"] = map[string]bool{"KMSP": true}
	lc.InboundFlowBackground = map[string]map[string]bool{"QUIET": {"KMSP": true}}

	_, arrivals, _, err := TrafficCounts(util.GetResourcesFS(), lc, previewStart,
		[]traffic.Flight{testFlight("DAL2", "KMSP", "KDEN", false, 14, 20)})
	if err != nil {
		t.Fatalf("TrafficCounts: %v", err)
	}
	if got := totalCount(arrivals); got != 1 {
		t.Errorf("%d arrivals, want 1: TEST still lands the user's traffic at KMSP", got)
	}
}

///////////////////////////////////////////////////////////////////////////
// Background traffic classification

// The classification tests below work a facility whose only human position is
// HUM; VIRT is a position the facility defines but nobody signs in to.
const (
	humanPosition   = "HUM"
	virtualPosition = "VIRT"
)

func testControlPositions() map[TCP]*av.Controller {
	return map[TCP]*av.Controller{
		humanPosition:   {Position: humanPosition},
		virtualPosition: {Position: virtualPosition},
	}
}

func testControllerConfiguration(inbound map[string]TCP) *ControllerConfiguration {
	return &ControllerConfiguration{
		DefaultConsolidation: PositionConsolidation{humanPosition: nil},
		InboundAssignments:   inbound,
	}
}

// testWaypoints runs the route through the parser the scenarios use, so that
// "/ho" and "/hoHUM" mean here what they mean there.
func testWaypoints(t *testing.T, route string) av.WaypointArray {
	t.Helper()
	encoded, err := json.Marshal(route)
	if err != nil {
		t.Fatalf("marshal %q: %v", route, err)
	}
	var waypoints av.WaypointArray
	if err := json.Unmarshal(encoded, &waypoints); err != nil {
		t.Fatalf("parse waypoints %q: %v", route, err)
	}
	return waypoints
}

func TestMarkBackgroundDepartures(t *testing.T) {
	for _, test := range []struct {
		name              string
		airportController av.ControlPosition
		routeController   av.ControlPosition
		route             string
		want              bool
	}{
		{
			name:              "flown start to finish by a virtual controller",
			airportController: virtualPosition,
			route:             "FIXA FIXB",
			want:              true,
		},
		{
			name:              "a route naming the human position outright",
			airportController: virtualPosition,
			route:             "FIXA FIXB/ho" + humanPosition,
			want:              false,
		},
		{
			name:              "a route naming another virtual position",
			airportController: virtualPosition,
			route:             "FIXA FIXB/ho" + virtualPosition,
			want:              true,
		},
		{
			name:              "virtual named handoff followed by a human named handoff",
			airportController: virtualPosition,
			route:             "FIXA/ho" + virtualPosition + " FIXB/ho" + humanPosition,
			want:              false,
		},
		{
			name:  "nobody takes it from the human who releases it",
			route: "FIXA FIXB",
			want:  false,
		},
		{
			name:            "the route, rather than the airport, gives it away",
			routeController: virtualPosition,
			route:           "FIXA FIXB",
			want:            true,
		},
		{
			// A departure controller the facility never defines is no reason to
			// keep the departure from its human, which is how the sim reads it.
			name:              "an unknown departure controller",
			airportController: "NOPE",
			route:             "FIXA FIXB",
			want:              false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			airports := map[av.ICAOAirportCode]*av.Airport{
				"KTST": {
					DepartureController: test.airportController,
					DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
						"30L": {"EXIT": {{
							DepartureController: test.routeController,
							Waypoints:           testWaypoints(t, test.route),
						}}},
					},
				},
			}
			lc := &LaunchConfig{
				DepartureRates: map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{"KTST": {"30L": {"": 10}}},
			}
			MarkBackgroundTraffic(airports, nil, testControllerConfiguration(nil), testControlPositions(), nil, "", lc)

			if got := lc.DepartureIsBackground("KTST", "30L", ""); got != test.want {
				t.Errorf("background = %v, want %v", got, test.want)
			}
		})
	}
}

// Only the exits in a category decide whether that category is background; a
// worked route in another category is somebody else's traffic.
func TestMarkBackgroundDeparturesByCategory(t *testing.T) {
	airports := map[av.ICAOAirportCode]*av.Airport{
		"KTST": {
			DepartureController: virtualPosition,
			ExitCategories:      map[av.ExitID]string{"NORTH": "North", "SOUTH": "South"},
			DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
				"30L": {
					"NORTH": {{Waypoints: testWaypoints(t, "FIXA FIXB/ho"+humanPosition)}},
					"SOUTH": {{Waypoints: testWaypoints(t, "FIXA FIXB")}},
				},
			},
		},
	}
	lc := &LaunchConfig{
		DepartureRates: map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{
			"KTST": {"30L": {"North": 10, "South": 10}},
		},
	}
	MarkBackgroundTraffic(airports, nil, testControllerConfiguration(nil), testControlPositions(), nil, "", lc)

	if lc.DepartureIsBackground("KTST", "30L", "North") {
		t.Error("the North category is handed to a human; it is not background")
	}
	if !lc.DepartureIsBackground("KTST", "30L", "South") {
		t.Error("the South category never leaves a virtual controller; it is background")
	}
}

// A runway with no route to judge is left alone: guessing wrong here hides
// traffic the user will have to work.
func TestMarkBackgroundDeparturesLeavesUnjudgedAlone(t *testing.T) {
	airports := map[av.ICAOAirportCode]*av.Airport{"KTST": {DepartureController: virtualPosition}}
	lc := &LaunchConfig{
		DepartureRates: map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{"KTST": {"30L": {"": 10}}},
	}
	MarkBackgroundTraffic(airports, nil, testControllerConfiguration(nil), testControlPositions(), nil, "", lc)

	if lc.DepartureIsBackground("KTST", "30L", "") {
		t.Error("a runway with no departure routes was called background")
	}
}

func TestMarkBackgroundInboundFlows(t *testing.T) {
	for _, test := range []struct {
		name              string
		initialController av.ControlPosition
		assignment        TCP
		route             string
		want              bool
	}{
		{
			name:              "worked from the moment it spawns",
			initialController: humanPosition,
			route:             "FIXA FIXB",
			want:              false,
		},
		{
			name:              "handed to whoever works the flow",
			initialController: virtualPosition,
			assignment:        humanPosition,
			route:             "FIXA FIXB/ho",
			want:              false,
		},
		{
			name:              "handed on, but the flow is assigned to a virtual controller",
			initialController: virtualPosition,
			assignment:        virtualPosition,
			route:             "FIXA FIXB/ho",
			want:              true,
		},
		{
			name:              "never handed anywhere",
			initialController: virtualPosition,
			route:             "FIXA FIXB",
			want:              true,
		},
		{
			name:              "handed to the human by name",
			initialController: virtualPosition,
			route:             "FIXA FIXB/ho" + humanPosition,
			want:              false,
		},
		{
			name:              "handed between virtual sectors only",
			initialController: virtualPosition,
			route:             "FIXA FIXB/ho" + virtualPosition,
			want:              true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			flows := map[string]*av.InboundFlow{
				"FLOW": {Arrivals: []av.Arrival{{
					InitialController: test.initialController,
					Airports:          []av.ICAOAirportCode{"KTST"},
					Waypoints:         oneRoute(testWaypoints(t, test.route)),
				}}},
			}
			lc := &LaunchConfig{
				InboundFlowRates: map[string]map[string]float32{"FLOW": {"KTST": 10}},
			}
			cc := testControllerConfiguration(map[string]TCP{"FLOW": test.assignment})
			MarkBackgroundTraffic(nil, flows, cc, testControlPositions(), nil, "", lc)

			if got := lc.InboundFlowIsBackground("FLOW", "KTST"); got != test.want {
				t.Errorf("background = %v, want %v", got, test.want)
			}
		})
	}
}

// Overflights ride the same flows and are judged the same way; a flow that
// brings none is not background for them.
func TestMarkBackgroundOverflights(t *testing.T) {
	flows := map[string]*av.InboundFlow{
		"OVER": {Overflights: []av.Overflight{{
			InitialController: virtualPosition,
			Waypoints:         testWaypoints(t, "FIXA FIXB"),
		}}},
		"NONE": {Arrivals: []av.Arrival{{
			InitialController: humanPosition,
			Airports:          []av.ICAOAirportCode{"KTST"},
			Waypoints:         oneRoute(testWaypoints(t, "FIXA FIXB")),
		}}},
	}
	lc := &LaunchConfig{
		InboundFlowRates: map[string]map[string]float32{
			"OVER": {"overflights": 5},
			"NONE": {"overflights": 5},
		},
	}
	MarkBackgroundTraffic(nil, flows, testControllerConfiguration(nil), testControlPositions(), nil, "", lc)

	if !lc.InboundFlowIsBackground("OVER", "overflights") {
		t.Error("overflights that stay with a virtual controller are background")
	}
	if lc.InboundFlowIsBackground("NONE", "overflights") {
		t.Error("a flow with no overflights has none to call background")
	}
}

// An arrival that doesn't serve the airport says nothing about it.
func TestMarkBackgroundInboundLeavesUnservedAirportAlone(t *testing.T) {
	flows := map[string]*av.InboundFlow{
		"FLOW": {Arrivals: []av.Arrival{{
			InitialController: virtualPosition,
			Airports:          []av.ICAOAirportCode{"KOTH"},
			Waypoints:         oneRoute(testWaypoints(t, "FIXA FIXB")),
		}}},
	}
	lc := &LaunchConfig{
		InboundFlowRates: map[string]map[string]float32{"FLOW": {"KTST": 10}},
	}
	MarkBackgroundTraffic(nil, flows, testControllerConfiguration(nil), testControlPositions(), nil, "", lc)

	if lc.InboundFlowIsBackground("FLOW", "KTST") {
		t.Error("a flow with no arrival serving KTST was called background there")
	}
}

func TestMarkBackgroundInboundFixPairs(t *testing.T) {
	flows := map[string]*av.InboundFlow{
		"GENERIC_HO": {Arrivals: []av.Arrival{{
			InitialController: virtualPosition,
			Airports:          []av.ICAOAirportCode{"KJFK"},
			Waypoints:         oneRoute(testWaypoints(t, "FIXA FIXB/ho")),
		}}},
		"VIRTUAL_ONLY": {Arrivals: []av.Arrival{{
			InitialController: virtualPosition,
			Airports:          []av.ICAOAirportCode{"KJFK"},
			Waypoints:         oneRoute(testWaypoints(t, "FIXA FIXB/ho"+virtualPosition)),
		}}},
	}

	lc := &LaunchConfig{
		InboundFlowRates: map[string]map[string]float32{
			"GENERIC_HO":   {"KJFK": 10},
			"VIRTUAL_ONLY": {"KJFK": 10},
		},
	}
	MarkBackgroundTraffic(nil, flows, testControllerConfiguration(nil), testControlPositions(), &FixPairConfiguration{}, "P", lc)
	if lc.InboundFlowIsBackground("GENERIC_HO", "KJFK") {
		t.Error("fix-pair arrival with generic /ho was called background")
	}
	if !lc.InboundFlowIsBackground("VIRTUAL_ONLY", "KJFK") {
		t.Error("fix-pair arrival handed only to a virtual controller was not called background")
	}
}

func TestMarkBackgroundDepartureFixPairs(t *testing.T) {
	airports := map[av.ICAOAirportCode]*av.Airport{
		"KLGA": {
			DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
				"13": {"EXIT": {{Waypoints: testWaypoints(t, "FIXA FIXB")}}},
			},
		},
	}
	fpCfg := &FixPairConfiguration{
		Assignments: FixPairAssignments{
			Departure: []FixPairAssignmentRow{
				{FixPair: [2]string{"LGA", "*"}, TCP: map[string]TCP{"VIRT": virtualPosition, "HUM": humanPosition}},
			},
		},
	}

	lcVirt := &LaunchConfig{
		DepartureRates: map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{"KLGA": {"13": {"": 10}}},
	}
	MarkBackgroundTraffic(airports, nil, testControllerConfiguration(nil), testControlPositions(), fpCfg, "VIRT", lcVirt)
	if !lcVirt.DepartureIsBackground("KLGA", "13", "") {
		t.Error("departure assigned to a virtual fix-pair TCP should be background")
	}

	lcHum := &LaunchConfig{
		DepartureRates: map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{"KLGA": {"13": {"": 10}}},
	}
	MarkBackgroundTraffic(airports, nil, testControllerConfiguration(nil), testControlPositions(), fpCfg, "HUM", lcHum)
	if lcHum.DepartureIsBackground("KLGA", "13", "") {
		t.Error("departure assigned to a human fix-pair TCP should not be background")
	}
}

// TestHistoricalWindowFitsFlightCells checks that the stretch of recorded time
// a sim reads through stays inside what ReadFlightDataCellsAround keeps. The
// cache holds a few days around the start rather than a whole cell, which runs
// to over a million flights; a sim that reached past them would silently fly
// less traffic than the data holds.
func TestHistoricalWindowFitsFlightCells(t *testing.T) {
	if w := MaxPublishedRateScale * HistoricalFlightWindow; w > traffic.FlightCellSpan {
		t.Errorf("sim reads %v past its start but flight cells keep only %v", w, traffic.FlightCellSpan)
	}
	if w := MaxPublishedRateScale * PrespawnDuration; w > traffic.FlightCellSpan {
		t.Errorf("sim reads %v before its start but flight cells keep only %v", w, traffic.FlightCellSpan)
	}
}

// A route seen filed only at night--noise abatement, typically--wins at
// night and loses by day; observed aircraft classes steer prop traffic onto
// the routes props really file.
func TestOrderScrapedRoutes(t *testing.T) {
	db.InitDB()

	var night av.HourRanges
	for _, hour := range []int{22, 23, 0, 1, 2, 3, 4, 5} {
		night.Add(hour)
	}
	var day av.HourRanges
	for hour := 6; hour <= 21; hour++ {
		day.Add(hour)
	}

	var sparse av.HourRanges
	for _, hour := range []int{0, 5, 9} {
		sparse.Add(hour)
	}

	routes := []av.ScrapedRoute{
		{Route: "TRUKN2 DEDHD RBL LMT HAWKZ8", Count: 116, Hours: day,
			Aircraft: av.AircraftClassHeavyJet | av.AircraftClassNonheavyJet},
		{Route: "NIITE4 MOGEE RBL LMT HAWKZ8", Count: 20, Hours: night,
			Aircraft: av.AircraftClassHeavyJet | av.AircraftClassNonheavyJet},
		{Route: "PORTE3 ORRCA SHAZM", Count: 8, Aircraft: av.AircraftClassTurboprop,
			MinAltitude: 16000, MaxAltitude: 20000, Hours: sparse},
	}

	first := func(hour int, acType string) string {
		return orderScrapedRoutes(routes, acType, hour, true)[0].Route
	}
	if got := first(14, "B738"); !strings.HasPrefix(got, "TRUKN2") {
		t.Errorf("daytime jet got %q, want the TRUKN2", got)
	}
	if got := first(2, "B738"); !strings.HasPrefix(got, "NIITE4") {
		t.Errorf("nighttime jet got %q, want the night-observed NIITE4", got)
	}
	// The turboprop route was observed at only a few scattered hours, but the
	// hours compare only among routes of matching class: it still comes first
	// at an hour no one sampled it at.
	if got := first(14, "DH8D"); !strings.HasPrefix(got, "PORTE3") {
		t.Errorf("turboprop got %q, want the turboprop-observed PORTE3", got)
	}
	// A prop has no prop-observed route; it follows the turboprops, not the
	// far more-filed jets.
	if got := first(14, "C172"); !strings.HasPrefix(got, "PORTE3") {
		t.Errorf("prop got %q, want the turboprop-observed PORTE3", got)
	}

	// With no time zone known, the hours have no say and the most-filed
	// suitable route stands.
	if got := orderScrapedRoutes(routes, "B738", 0, false)[0].Route; !strings.HasPrefix(got, "TRUKN2") {
		t.Errorf("unknown hour got %q, want the most-filed TRUKN2", got)
	}

	// The scraped classes record what was seen, not what may match: a heavy
	// jet whose pair has no heavy-observed route follows the other jets, not
	// the more-filed turboprop route.
	observed := []av.ScrapedRoute{
		{Route: "JETRT J1 FIXES", Count: 10, Aircraft: av.AircraftClassNonheavyJet},
		{Route: "TPRPT V1 FIXES", Count: 20, Aircraft: av.AircraftClassTurboprop},
	}
	if got := orderScrapedRoutes(observed, "B77W", 0, false)[0].Route; got != "JETRT J1 FIXES" {
		t.Errorf("heavy jet got %q, want the jet-observed route", got)
	}
	// With a heavy-observed route present, the heavy takes it.
	observed = append(observed, av.ScrapedRoute{Route: "HEVYT J2 FIXES", Count: 5,
		Aircraft: av.AircraftClassHeavyJet})
	if got := orderScrapedRoutes(observed, "B77W", 0, false)[0].Route; got != "HEVYT J2 FIXES" {
		t.Errorf("heavy jet got %q, want the heavy-observed route", got)
	}
}

// The sim start time is chosen in UTC; a timetable needs it as a local clock
// time at its airport. KMSP is America/Chicago.
func TestTimetableStartMinuteSummer(t *testing.T) {
	// 19:00Z on July 14 is 14:00 CDT.
	got, err := TimetableStartMinute(time.Date(2026, time.July, 14, 19, 0, 0, 0, time.UTC), "KMSP")
	if err != nil {
		t.Fatalf("TimetableStartMinute: %v", err)
	}
	if want := 14 * 60; got != want {
		t.Fatalf("TimetableStartMinute = %d, want %d", got, want)
	}
}

func TestTimetableStartMinuteWinter(t *testing.T) {
	// 20:00Z on January 14 is 14:00 CST; the same local time is an hour later
	// in UTC than it is in summer.
	got, err := TimetableStartMinute(time.Date(2026, time.January, 14, 20, 0, 0, 0, time.UTC), "KMSP")
	if err != nil {
		t.Fatalf("TimetableStartMinute: %v", err)
	}
	if want := 14 * 60; got != want {
		t.Fatalf("TimetableStartMinute = %d, want %d", got, want)
	}
}

func TestTimetableStartMinuteAcrossLocalMidnight(t *testing.T) {
	// 04:00Z on July 16 is still 23:00 CDT on July 15.
	got, err := TimetableStartMinute(time.Date(2026, time.July, 16, 4, 0, 0, 0, time.UTC), "KMSP")
	if err != nil {
		t.Fatalf("TimetableStartMinute: %v", err)
	}
	if want := 23 * 60; got != want {
		t.Fatalf("TimetableStartMinute = %d, want %d", got, want)
	}
}

func TestTimetableStartMinuteRejectsUnknownAirport(t *testing.T) {
	if _, err := TimetableStartMinute(time.Date(2026, time.July, 14, 0, 0, 0, 0, time.UTC),
		"XXXX"); err == nil {
		t.Fatal("expected unknown-airport error")
	}
}
