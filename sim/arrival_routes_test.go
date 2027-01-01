// sim/arrival_routes_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"errors"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// oneRoute gives an arrival the route into every airport it serves.
func oneRoute(wps av.WaypointArray) util.OneOf[av.WaypointArray, map[av.ICAOAirportCode]av.WaypointArray] {
	return util.OneOf[av.WaypointArray, map[av.ICAOAirportCode]av.WaypointArray]{A: &wps}
}

// testCandidates makes the arrivals into candidates the way candidateArrivals
// would, all in one inbound flow.
func testCandidates(arrivals []av.Arrival) []candidateArrival {
	candidates := make([]candidateArrival, len(arrivals))
	for i := range arrivals {
		candidates[i] = candidateArrival{group: "TEST", index: i, arr: &arrivals[i]}
	}
	return candidates
}

// placeArrivalTestSim builds a Sim landing the given arrivals at the airport in
// one "TEST" inbound flow.
func placeArrivalTestSim(airport av.ICAOAirportCode, arrivals []av.Arrival, ap *av.Airport) *Sim {
	s := NewTestSim(testLogger())
	s.State.NmPerLongitude = 45
	s.State.InboundFlows = map[string]*av.InboundFlow{"TEST": {Arrivals: arrivals}}
	s.State.LaunchConfig.InboundFlowEnabled = map[string]map[string]bool{"TEST": {string(airport): true}}
	if ap != nil {
		s.State.Airports = map[av.ICAOAirportCode]*av.Airport{airport: ap}
	}
	return s
}

// The route database says how a city pair is really flown--KORF to KJFK
// arrives on the CAMRN--which is enough to place a published arrival on the
// STAR the scenario works even though nothing names the origin.
func TestPlaceArrivalFilesTheRealRoute(t *testing.T) {
	db.InitDB()

	arrivals := []av.Arrival{
		{STAR: "LENDY8", Airports: []av.ICAOAirportCode{"KJFK"}},
		{STAR: "CAMRN5", Airports: []av.ICAOAirportCode{"KJFK"}},
	}
	s := placeArrivalTestSim("KJFK", arrivals, nil)

	placement, err := s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if err != nil {
		t.Fatalf("placeArrival found no way to fly KORF->KJFK: %v", err)
	}
	if placement.index != 1 {
		t.Errorf("placed on arrival %d, expected the CAMRN5 at 1", placement.index)
	}
	if !strings.Contains(placement.filedRoute, "CAMRN") {
		t.Errorf("filed route %q doesn't mention the CAMRN", placement.filedRoute)
	}
}

// A route whose STAR no active arrival flies drops the flight rather than
// shoehorning it onto another flow: a scenario working one gate of an airport
// must not be handed every flight bound for the others.
func TestPlaceArrivalDropsInactiveSTAR(t *testing.T) {
	db.InitDB()

	arrivals := []av.Arrival{
		{STAR: "PARCH4", Airports: []av.ICAOAirportCode{"KJFK"}},
	}
	s := placeArrivalTestSim("KJFK", arrivals, nil)

	// KORF to KJFK really arrives on the CAMRN, which this scenario doesn't
	// work.
	_, err := s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if !errors.Is(err, errArrivalSTARInactive) {
		t.Errorf("placeArrival = %v, expected the flight dropped for its inactive STAR", err)
	}
}

// A final takes traffic from every STAR that funnels into it: once a flight is
// on the final, which STAR it flew is no part of the work left. An arrival
// naming its feeds takes them all, without flying any of them itself.
func TestPlaceArrivalTakesSTARFeeds(t *testing.T) {
	db.InitDB()

	arrivals := []av.Arrival{
		{STARFeeds: []string{"PARCH4"}, Airports: []av.ICAOAirportCode{"KJFK"}},
		{STARFeeds: []string{"CAMRN5", "LENDY8"}, Airports: []av.ICAOAirportCode{"KJFK"}},
	}
	s := placeArrivalTestSim("KJFK", arrivals, nil)

	// KORF to KJFK really arrives on the CAMRN.
	placement, err := s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if err != nil {
		t.Fatalf("placeArrival found no way to fly KORF->KJFK: %v", err)
	}
	if placement.index != 1 {
		t.Errorf("placed on arrival %d, expected the final fed by the CAMRN at 1", placement.index)
	}
}

// The feeds say which STARs an arrival takes and no more; a flight off one it
// doesn't name is still dropped.
func TestPlaceArrivalDropsUnfedSTAR(t *testing.T) {
	db.InitDB()

	arrivals := []av.Arrival{
		{STARFeeds: []string{"PARCH4", "LENDY8"}, Airports: []av.ICAOAirportCode{"KJFK"}},
	}
	s := placeArrivalTestSim("KJFK", arrivals, nil)

	_, err := s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if !errors.Is(err, errArrivalSTARInactive) {
		t.Errorf("placeArrival = %v, expected the flight dropped for its unfed STAR", err)
	}
}

// sanEastArrivals are SAN's east-flow TOPGN2 arrivals: one from MOMAR and one
// from IPL.
func sanEastArrivals() []av.Arrival {
	fixes := func(names ...string) av.WaypointArray {
		return util.MapSlice(names, func(n string) av.Waypoint { return av.Waypoint{Fix: n} })
	}
	return []av.Arrival{
		{STAR: "TOPGN2", Waypoints: oneRoute(fixes("MOMAR", "DSURT", "TRIXI", "TOPGN")), Airports: []av.ICAOAirportCode{"KSAN"}},
		{STAR: "TOPGN2", Waypoints: oneRoute(fixes("IPL", "BLUZE", "GUUSE", "TOPGN")), Airports: []av.ICAOAirportCode{"KSAN"}},
	}
}

// A flight filed on a STAR that no arrival flies is rerouted onto the arrival
// whose STAR starts a transition at the same fix: SAN's LUCKI1 and TOPGN2 both
// have transitions from MOMAR and IPL. A STAR from another direction still
// drops the flight.
func TestPlaceArrivalReroutes(t *testing.T) {
	db.InitDB()

	ap := &av.Airport{TrafficRoutes: av.TrafficRoutes{
		Arrivals: map[av.ICAOAirportCode]av.TrafficRouteSet{
			"KLAS": {av.TrafficRoute{Route: "RADYR2 LVELL LUCKI1"}},
			"KSJC": {av.TrafficRoute{Route: "CNDEL5 YYUNG LAX COMIX2"}},
		},
	}}
	s := placeArrivalTestSim("KSAN", sanEastArrivals(), ap)

	placement, err := s.State.placeArrival("KSAN", "KLAS", "B738", makeRoutedPairs())
	if err != nil {
		t.Fatalf("placeArrival found no way to fly KLAS->KSAN: %v", err)
	}
	if placement.index != 0 {
		t.Errorf("placed on arrival %d, expected the TOPGN2 from MOMAR at 0", placement.index)
	}

	// The traffic report shows the reroute and the route the flight files.
	pf := PublishedFlight{From: "KLAS", To: "KSAN", AircraftType: "B738"}
	s.State.reportArrival(&pf, makeRoutedPairs())
	if pf.ReroutedFrom != "LUCKI1" || pf.Route != "RADYR2 LVELL TOPGN2" {
		t.Errorf("report has the flight rerouted from %q filing %q, expected the LUCKI1 and %q",
			pf.ReroutedFrom, pf.Route, "RADYR2 LVELL TOPGN2")
	}
	if use := arrivalRouteUse("KSAN", "KLAS", "RADYR2 LVELL LUCKI1", testCandidates(sanEastArrivals())); !use.Rerouted {
		t.Errorf("route use %+v doesn't say that the LUCKI1 is rerouted", use)
	}

	if _, err := s.State.placeArrival("KSAN", "KSJC", "B738", makeRoutedPairs()); !errors.Is(err, errArrivalSTARInactive) {
		t.Errorf("placeArrival = %v, expected the COMIX2 flight dropped", err)
	}
}

// A rerouted flight's route names the STAR it flies, including when star_feeds
// merges another STAR onto an arrival with its own STAR. A route already on
// the arrival's STAR, on no STAR at all, or on an arrival with no STAR of its
// own is filed as is.
func TestRerouteSTAR(t *testing.T) {
	db.InitDB()

	arr := sanEastArrivals()[0]
	for route, want := range map[string]string{
		"FYRBD1 MOHAK J2 HOGGZ LUCKI1":    "FYRBD1 MOHAK J2 HOGGZ TOPGN2",
		"KLAS RADYR2 LVELL LUCKI1 KSAN":   "KLAS RADYR2 LVELL TOPGN2 KSAN",
		"PGS TOPGN2":                      "PGS TOPGN2",
		"BOBKT5":                          "BOBKT5",
		"BAYLR6 TEHRU PLNDL Q86 TTRUE J2": "BAYLR6 TEHRU PLNDL Q86 TTRUE J2",
	} {
		if got := rerouteSTAR(route, "KSAN", &arr); got != want {
			t.Errorf("rerouteSTAR(%q) = %q, expected %q", route, got, want)
		}
	}

	arr.STARFeeds = []string{"TOPGN2", "LUCKI1"}
	if got := rerouteSTAR("RADYR2 LVELL LUCKI1", "KSAN", &arr); got != "RADYR2 LVELL TOPGN2" {
		t.Errorf("rerouteSTAR on fed STAR = %q, expected %q", got, "RADYR2 LVELL TOPGN2")
	}

	arr.STAR = ""
	if got := rerouteSTAR("RADYR2 LVELL LUCKI1", "KSAN", &arr); got != "RADYR2 LVELL LUCKI1" {
		t.Errorf("rerouteSTAR amended route when arr.STAR is empty: %q", got)
	}
}

// A route the scenario gives for the city pair beats whatever the route
// database says: KORF to KJFK really arrives on the CAMRN, but the scenario
// says in so many words to fly it in on the PARCH.
func TestPlaceArrivalPrefersScenarioRoute(t *testing.T) {
	db.InitDB()

	arrivals := []av.Arrival{
		{STAR: "PARCH4", Airports: []av.ICAOAirportCode{"KJFK"}},
		{STAR: "CAMRN5", Airports: []av.ICAOAirportCode{"KJFK"}},
	}
	ap := &av.Airport{TrafficRoutes: av.TrafficRoutes{
		Arrivals: map[av.ICAOAirportCode]av.TrafficRouteSet{
			"KORF": {av.TrafficRoute{Route: "ORF SIE PARCH4"}},
		},
	}}
	s := placeArrivalTestSim("KJFK", arrivals, ap)

	placement, err := s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if err != nil {
		t.Fatalf("placeArrival found no way to fly KORF->KJFK: %v", err)
	}
	if placement.index != 0 {
		t.Errorf("placed on arrival %d, expected the scenario route's PARCH4 at 0", placement.index)
	}
	if placement.how != "scenario route" {
		t.Errorf("how = %q, expected the scenario route to decide", placement.how)
	}
	if placement.filedRoute != "ORF SIE PARCH4" {
		t.Errorf("filed route = %q, expected the scenario's", placement.filedRoute)
	}
}

// An origin no route covers is flown the way the nearest airport that one does
// cover is flown: Kill Devil Hills has no route to JFK, but Norfolk 59nm away
// arrives on the CAMRN5, and that is the gate a flight from the Outer Banks
// should come in through.
func TestPlaceArrivalSubstitutesANearbyRoutedOrigin(t *testing.T) {
	db.InitDB()

	arrivals := []av.Arrival{
		{STAR: "CAMRN5", Airports: []av.ICAOAirportCode{"KJFK"}},
	}
	s := placeArrivalTestSim("KJFK", arrivals, nil)

	placement, err := s.State.placeArrival("KJFK", "KFFA", "B738", makeRoutedPairs())
	if err != nil {
		t.Fatalf("placeArrival found no way to fly KFFA->KJFK: %v", err)
	}
	if placement.index != 0 {
		t.Errorf("placed on arrival %d, expected the CAMRN5 at 0", placement.index)
	}
	if placement.substitute != "KORF" {
		t.Errorf("substitute origin = %q, expected KORF", placement.substitute)
	}
	// Norfolk's route says which gate to use and nothing more; the flight came
	// from Kill Devil Hills and must not file a route starting at ORF.
	if placement.filedRoute != "" {
		t.Errorf("filed route = %q, want the substitute's route left unfiled", placement.filedRoute)
	}

	// Zurich's nearest airport with a JFK route is Bangor, which is no neighbor
	// of it and no statement of how traffic from Europe arrives. That falls
	// through to the great-circle geometry, with no origin standing in.
	placement, err = s.State.placeArrival("KJFK", "LSZH", "B738", makeRoutedPairs())
	if err == nil && placement.substitute != "" {
		t.Errorf("substituted %q for Zurich, expected no stand-in that far off",
			placement.substitute)
	}
}

// An arrival with no route anywhere near its origin comes in through the gate
// nearest the great circle it actually flies--but only a gate pointing
// plausibly toward the origin; anything else drops the flight.
func TestPlaceArrivalUsesTheGreatCircleGate(t *testing.T) {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{Airports: map[av.ICAOAirportCode]db.Airport{
		"KTST": {Id: "KTST", Location: math.Point2LL{-93.2, 44.9}},
		"KFAR": {Id: "KFAR", Location: math.Point2LL{-103.0, 44.0}}, // west of KTST
		"KSTH": {Id: "KSTH", Location: math.Point2LL{-93.2, 38.0}},  // south of KTST
	}}
	t.Cleanup(func() { db.DB = oldDB })

	arrivals := []av.Arrival{
		{Airports: []av.ICAOAirportCode{"KTST"}, Description: "north gate",
			Waypoints: oneRoute(av.WaypointArray{{Fix: "NORTH", Location: math.Point2LL{-94.0, 46.5}}})},
		{Airports: []av.ICAOAirportCode{"KTST"}, Description: "west gate",
			Waypoints: oneRoute(av.WaypointArray{{Fix: "WESTG", Location: math.Point2LL{-95.0, 44.6}}})},
	}
	s := placeArrivalTestSim("KTST", arrivals, nil)

	placement, err := s.State.placeArrival("KTST", "KFAR", "B738", routedPairs{})
	if err != nil {
		t.Fatalf("placeArrival found no way to fly KFAR->KTST: %v", err)
	}
	if placement.index != 1 {
		t.Errorf("placed on arrival %d, expected the west gate at 1", placement.index)
	}
	if placement.how != "great-circle gate" {
		t.Errorf("how = %q, expected the great-circle gate to decide", placement.how)
	}

	// Nothing comes in from the south, so a southern flight is dropped rather
	// than handed to whichever gate happens to be least wrong.
	if _, err := s.State.placeArrival("KTST", "KSTH", "B738", routedPairs{}); !errors.Is(err, errNoPlausibleArrival) {
		t.Errorf("placeArrival from the south = %v, expected the flight dropped", err)
	}
}

// A flight from another airport of the same TRACON comes in only on a route:
// placed by direction it would spawn out past the boundary, a few miles from
// where it took off. That holds for a historical scenario too, which has only
// its own routes to go on.
func TestPlaceArrivalWithinTheTRACON(t *testing.T) {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{Airports: map[av.ICAOAirportCode]db.Airport{
		"KTST": {Id: "KTST", Location: math.Point2LL{-93.2, 44.9}, TRACON: "T75"},
		"KWST": {Id: "KWST", Location: math.Point2LL{-93.6, 44.9}, TRACON: "T75"}, // west of KTST
	}}
	t.Cleanup(func() { db.DB = oldDB })

	arrivals := []av.Arrival{
		{Airports: []av.ICAOAirportCode{"KTST"}, Description: "west gate",
			Waypoints: oneRoute(av.WaypointArray{{Fix: "WESTG", Location: math.Point2LL{-95.0, 44.6}}})},
	}

	for _, historical := range []bool{false, true} {
		s := placeArrivalTestSim("KTST", arrivals, nil)
		s.State.HistoricalScenario = historical
		if _, err := s.State.placeArrival("KTST", "KWST", "B738", routedPairs{}); !errors.Is(err, errNoPlausibleArrival) {
			t.Errorf("historical %v: placeArrival = %v, expected the flight dropped", historical, err)
		}

		s.State.Airports = map[av.ICAOAirportCode]*av.Airport{"KTST": {TrafficRoutes: av.TrafficRoutes{
			Arrivals: map[av.ICAOAirportCode]av.TrafficRouteSet{"KWST": {{Route: "WESTG"}}}}}}
		if p, err := s.State.placeArrival("KTST", "KWST", "B738", routedPairs{}); err != nil || p.how != "scenario route" {
			t.Errorf("historical %v: scenario route placed %+v, %v", historical, p, err)
		}
	}
}

// A published arrival files within the band the pair's recent filings were
// seen at, and no lower than the STAR it comes in on requires.
func TestPlaceArrivalCarriesCruiseLimits(t *testing.T) {
	crossing := av.Waypoint{Fix: "MISN"}
	crossing.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(21000))

	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KTST": {Id: "KTST", Location: math.Point2LL{-93.2, 44.9}, STARs: map[string]av.STAR{
				"TSTR4": {Transitions: map[string]av.WaypointArray{"MISN": {crossing}}},
			}},
			"KFAR": {Id: "KFAR", Location: math.Point2LL{-103.0, 44.0}},
		},
		ScrapedRoutes: map[db.AirportPair][]av.ScrapedRoute{
			{From: "KFAR", To: "KTST"}: {{Route: "MISN TSTR4", Count: 100,
				MinAltitude: 8000, MaxAltitude: 34000}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	s := placeArrivalTestSim("KTST", []av.Arrival{{STAR: "TSTR4", Airports: []av.ICAOAirportCode{"KTST"}}}, nil)
	placement, err := s.State.placeArrival("KTST", "KFAR", "B738", routedPairs{})
	if err != nil {
		t.Fatalf("placeArrival found no way to fly KFAR->KTST: %v", err)
	}
	want := CruiseLimits{Floor: 21000, Low: 8000, High: 34000}
	if placement.cruise != want {
		t.Errorf("cruise = %+v, want %+v", placement.cruise, want)
	}
}

// When a pair has scraped routes, its FAA routes aren't used. Here the scraped
// route's STAR isn't active, so the flight is dropped even though the FAA
// route's STAR is. Once the scraped route is removed, the FAA route is used.
func TestPlaceArrivalScrapedRoutesReplaceFAARoutes(t *testing.T) {
	pair := db.AirportPair{From: "KFAR", To: "KTST"}
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KTST": {Id: "KTST", Location: math.Point2LL{-93.2, 44.9}, STARs: map[string]av.STAR{
				"WESTT4": {Transitions: map[string]av.WaypointArray{"MISN": {{Fix: "MISN"}}}},
				"EASTT5": {Transitions: map[string]av.WaypointArray{"NOTE": {{Fix: "NOTE"}}}},
			}},
			"KFAR": {Id: "KFAR", Location: math.Point2LL{-103.0, 44.0}},
		},
		ScrapedRoutes: map[db.AirportPair][]av.ScrapedRoute{
			pair: {{Route: "MISN WESTT4", Count: 100}},
		},
		AirportPairRoutes: map[db.AirportPair][]db.AirportPairRoute{
			pair: {{Route: "KFAR NOTE EASTT5 KTST", Type: "H"}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	s := placeArrivalTestSim("KTST", []av.Arrival{{STAR: "EASTT5", Airports: []av.ICAOAirportCode{"KTST"}}}, nil)
	if _, err := s.State.placeArrival("KTST", "KFAR", "B738", routedPairs{}); !errors.Is(err, errArrivalSTARInactive) {
		t.Errorf("placeArrival = %v, expected the flight dropped for its filings' inactive STAR", err)
	}

	delete(db.DB.ScrapedRoutes, pair)
	placement, err := s.State.placeArrival("KTST", "KFAR", "B738", routedPairs{})
	if err != nil {
		t.Fatalf("placeArrival with no filings: %v", err)
	}
	if placement.filedRoute != "KFAR NOTE EASTT5 KTST" {
		t.Errorf("filed route %q, want the FAA route once the pair has no filings", placement.filedRoute)
	}
}

// The CIFP transition a route joins a STAR at says which of the STAR's
// arrivals the flight reaches: entering LUCKI1 at TTRUE leads through MOMAR,
// not HEELX.
func TestMatchArrivalRouteWalksTheTransition(t *testing.T) {
	star := func(fixes ...string) av.WaypointArray {
		var wps av.WaypointArray
		for _, f := range fixes {
			wps = append(wps, av.Waypoint{Fix: f})
		}
		return wps
	}
	oldDB := db.DB
	db.DB = &db.StaticDatabase{Airports: map[av.ICAOAirportCode]db.Airport{
		"KTST": {Id: "KTST", STARs: map[string]av.STAR{
			"LUCKI1": {Transitions: map[string]av.WaypointArray{
				"TTRUE": star("TTRUE", "WESTF", "MOMAR", "LUCKI"),
				"SOFII": star("SOFII", "EASTF", "HEELX", "LUCKI"),
			}},
		}},
	}}
	t.Cleanup(func() { db.DB = oldDB })

	arrivals := []av.Arrival{
		{STAR: "LUCKI1", Airports: []av.ICAOAirportCode{"KTST"},
			Waypoints: oneRoute(av.WaypointArray{{Fix: "MOMAR"}, {Fix: "LUCKI"}})},
		{STAR: "LUCKI1", Airports: []av.ICAOAirportCode{"KTST"},
			Waypoints: oneRoute(av.WaypointArray{{Fix: "HEELX"}, {Fix: "LUCKI"}})},
	}
	candidates := testCandidates(arrivals)

	for _, tc := range []struct {
		route string
		want  int
	}{
		// Both arrivals fly through LUCKI, but the one joined soonest after
		// the entry fix is the flow the flight is on.
		{"KORD PWE TTRUE LUCKI1 KTST", 0},
		{"KORD PWE SOFII LUCKI1 KTST", 1},
	} {
		c, err := matchArrivalRoute(candidates, "B738", tc.route, "KTST", "KORD", false, false)
		if err != nil {
			t.Errorf("%s: %v", tc.route, err)
		} else if c.index != tc.want {
			t.Errorf("%s: matched arrival %d, expected %d", tc.route, c.index, tc.want)
		}
	}

	// A route filing a stale revision of the STAR still matches it.
	if c, err := matchArrivalRoute(candidates, "B738", "KORD TTRUE LUCKI2 KTST", "KTST", "KORD",
		false, false); err != nil {
		t.Errorf("stale revision: %v", err)
	} else if c.index != 0 {
		t.Errorf("stale revision matched arrival %d, expected 0", c.index)
	}
}

// suitableArrivals rules out the arrivals an aircraft can't fly, whether by
// the arrival's own aircraft classes, by its altitudes against the
// aircraft's ceiling, or by its speed restrictions against the aircraft's
// maximum speed.
func TestSuitableArrivals(t *testing.T) {
	db.InitDB()

	jets := av.AircraftClassHeavyJet | av.AircraftClassNonheavyJet
	arrivals := []av.Arrival{
		{Description: "any"},
		{Description: "jets only", Aircraft: jets},
		{Description: "high", InitialAltitudes: []int{30000}},
		// The filed cruise is flight-strip decoration and must not exclude
		// anything, whatever the aircraft's ceiling.
		{Description: "high filed cruise", CruiseAltitudes: []int{39000}},
		{Description: "at 250", SpeedRestriction: av.MakeAtSpeedRestriction(250)},
		{Description: "fix at 250", Waypoints: oneRoute(av.WaypointArray{{Fix: "TSTFX"}})},
		{Description: "at or below 250", SpeedRestriction: av.MakeAtOrBelowSpeedRestriction(250)},
	}
	(*arrivals[5].Waypoints.A)[0].SetSpeedRestriction(av.MakeAtSpeedRestriction(250))
	candidates := testCandidates(arrivals)

	indices := func(cs []candidateArrival) []int {
		var idx []int
		for _, c := range cs {
			idx = append(idx, c.index)
		}
		return idx
	}

	if got := indices(suitableArrivals(candidates, "B738")); len(got) != len(arrivals) {
		t.Errorf("B738 suits %v, expected all %d", got, len(arrivals))
	}
	// A Skyhawk is neither a jet nor able to reach FL300 or 250 knots, but
	// the filed cruise says nothing about what it can fly, and an at or below
	// speed sets no floor.
	if got := indices(suitableArrivals(candidates, "C172")); !slices.Equal(got, []int{0, 3, 6}) {
		t.Errorf("C172 suits %v, expected the unrestricted, filed-cruise, and at or below arrivals", got)
	}
}

// With no route for the pair, a historical scenario puts the flight on the
// gate its origin lies toward; with one, on the STAR the route names. Either
// way the arrival has to admit the aircraft, and a disabled flow drops it.
func TestHistoricalArrivalRouting(t *testing.T) {
	db.InitDB()

	arrivals := []av.Arrival{{STAR: "OLD1", Airports: []av.ICAOAirportCode{"KJFK"},
		Waypoints: oneRoute(av.WaypointArray{{Fix: "GATE", Location: math.Point2LL{-74, 39}}})}}
	s := placeArrivalTestSim("KJFK", arrivals, nil)
	s.State.HistoricalScenario = true

	p, err := s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if err != nil || p.how != "historical great-circle gate" || p.filedRoute != "" {
		t.Fatalf("no route: %+v, %v", p, err)
	}

	s.State.Airports = map[av.ICAOAirportCode]*av.Airport{"KJFK": {TrafficRoutes: av.TrafficRoutes{
		Arrivals: map[av.ICAOAirportCode]av.TrafficRouteSet{"KORF": {{Route: "GATE OLD1"}}}}}}
	p, err = s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if err != nil || p.how != "scenario route" || p.filedRoute != "GATE OLD1" {
		t.Fatalf("explicit route: %+v, %v", p, err)
	}
	delete(s.State.Airports, "KJFK")

	s.State.InboundFlows["TEST"].Arrivals[0].InitialAltitudes = []int{99999}
	_, err = s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if !errors.Is(err, errNoSuitableArrival) {
		t.Errorf("unsuitable altitude: %v", err)
	}
	s.State.InboundFlows["TEST"].Arrivals[0].InitialAltitudes = nil

	s.State.LaunchConfig.InboundFlowEnabled["TEST"]["KJFK"] = false
	_, err = s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if !errors.Is(err, errFlowDisabled) {
		t.Errorf("disabled flow: %v", err)
	}
}

// A historical scenario's routes name STARs the CIFP may no longer chart. The
// STAR is the one the route names, whichever of the airport's ids ends the
// route and whatever its revision, and the fix filed ahead of it says which of
// the arrivals flying it the flight joins.
func TestMatchHistoricalArrivalRoute(t *testing.T) {
	db.InitDB()

	wp := func(fix string, lon, lat float32) av.Waypoint {
		return av.Waypoint{Fix: fix, Location: math.Point2LL{lon, lat}}
	}
	jfk := []av.ICAOAirportCode{"KJFK"}
	merge := wp("MERGE", -74, 40.3)
	arrivals := []av.Arrival{
		// Seen from KJFK, KORF lies to the southwest; AAAAA is nearer the
		// great circle between them than BBBBB.
		{STAR: "OLD1", Airports: jfk, Waypoints: oneRoute(av.WaypointArray{wp("AAAAA", -74.5, 39), merge})},
		{STAR: "OLD1", Airports: jfk, Waypoints: oneRoute(av.WaypointArray{wp("BBBBB", -75.5, 40.3), merge})},
		// These gates all face away from KORF.
		{STAR: "NORTH1", Airports: jfk, Waypoints: oneRoute(av.WaypointArray{wp("NNNN1", -73.8, 43)})},
		{STAR: "NORTH1", Airports: jfk, Waypoints: oneRoute(av.WaypointArray{wp("NNNN2", -73, 42.5)})},
		{STAR: "OTHER1", Airports: jfk, Waypoints: oneRoute(av.WaypointArray{wp("OOOOO", -73.8, 43)})},
	}
	candidates := testCandidates(arrivals)

	for _, tc := range []struct {
		route string
		want  int
	}{
		{"AAAAA OLD1", 0},
		{"BBBBB OLD1", 1},
		{"KORF BBBBB OLD1 KJFK", 1},
		{"BBBBB OLD1 JFK", 1},
		{"BBBBB OLD2", 1},
		// Nothing names a fix of either arrival, so the one nearest the
		// great circle.
		{"CCCCC OLD1", 0},
		// A STAR the route names is flown wherever its gates face.
		{"CCCCC OTHER1", 4},
		{"CCCCC NORTH1", 2},
	} {
		c, err := matchArrivalRoute(candidates, "B738", tc.route, "KJFK", "KORF", true, false)
		if err != nil {
			t.Errorf("%s: %v", tc.route, err)
		} else if c.index != tc.want {
			t.Errorf("%s: matched arrival %d, expected %d", tc.route, c.index, tc.want)
		}
	}

	// A STAR no arrival flies drops the flight rather than leaving its gate
	// to be picked by direction.
	_, err := matchArrivalRoute(candidates, "B738", "BBBBB GONE1", "KJFK", "KORF", true, false)
	if !errors.Is(err, errArrivalSTARInactive) {
		t.Errorf("unflown STAR: %v", err)
	}
}

// A historical route to a STAR no arrival admits the aircraft on gives way to
// the pair's next route. One to a STAR only a disabled flow flies drops the
// flight as disabled rather than moving it to an active arrival.
func TestHistoricalArrivalRouteFallbacks(t *testing.T) {
	db.InitDB()

	jfk := []av.ICAOAirportCode{"KJFK"}
	arrivals := []av.Arrival{
		{STAR: "OLD1", Airports: jfk, InitialAltitudes: []int{99999}},
		{STAR: "OTHER1", Airports: jfk,
			Waypoints: oneRoute(av.WaypointArray{{Fix: "GATE", Location: math.Point2LL{-74, 39}}})},
	}
	candidates := testCandidates(arrivals)

	c, route, err := matchArrivalRoutes(candidates, "B738", []string{"GATE OLD1", "GATE OTHER1 KJFK"},
		"KJFK", "KORF", true)
	if err != nil || c.index != 1 || route != "GATE OTHER1 KJFK" {
		t.Errorf("unsuitable first route: %+v %q %v", c, route, err)
	}
	// A route naming no STAR comes in at the gate nearest the origin.
	_, route, err = matchArrivalRoutes(candidates, "B738", []string{"DIRECT", "GATE OTHER1"},
		"KJFK", "KORF", true)
	if err != nil || route != "DIRECT" {
		t.Errorf("route without a STAR: %q %v", route, err)
	}

	arrivals[0].InitialAltitudes = nil
	s := placeArrivalTestSim("KJFK", arrivals[1:], &av.Airport{TrafficRoutes: av.TrafficRoutes{
		Arrivals: map[av.ICAOAirportCode]av.TrafficRouteSet{"KORF": {{Route: "GATE OLD1"}}}}})
	s.State.HistoricalScenario = true
	s.State.InboundFlows["DISABLED"] = &av.InboundFlow{Arrivals: arrivals[:1]}
	s.State.LaunchConfig.InboundFlowEnabled["DISABLED"] = map[string]bool{"KJFK": false}
	_, err = s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if !errors.Is(err, errFlowDisabled) {
		t.Errorf("STAR only a disabled flow flies: %v", err)
	}
}

// With no route for the pair, a historical scenario drops a flight from a
// direction none of its gates face, and one no arrival admits.
func TestHistoricalArrivalDirectionAndClass(t *testing.T) {
	db.InitDB()

	arrivals := []av.Arrival{{STAR: "OLD1", Airports: []av.ICAOAirportCode{"KJFK"},
		Waypoints: oneRoute(av.WaypointArray{{Fix: "NORTH", Location: math.Point2LL{-73.8, 43}}})}}
	s := placeArrivalTestSim("KJFK", arrivals, nil)
	s.State.HistoricalScenario = true

	_, err := s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if !errors.Is(err, errNoPlausibleArrival) {
		t.Errorf("opposite direction: %v", err)
	}
	s.State.InboundFlows["TEST"].Arrivals[0].Aircraft = av.AircraftClassProp
	_, err = s.State.placeArrival("KJFK", "KORF", "B738", makeRoutedPairs())
	if !errors.Is(err, errNoSuitableArrival) {
		t.Errorf("aircraft class: %v", err)
	}
}
