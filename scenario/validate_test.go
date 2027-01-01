// scenario/validate_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// TestCheckRouteRevisions checks that the procedure names a scenario writes
// out itself are reported when they carry a revision the CIFP no longer
// charts, and left alone when current or when nothing of their name is
// charted, as with an NRS waypoint that starts like a procedure name.
func TestCheckRouteRevisions(t *testing.T) {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KXYZ": {SIDs: map[string]av.SID{"CLIMB5": {}}, STARs: map[string]av.STAR{"DSCND3": {}}},
			"KABC": {STARs: map[string]av.STAR{"ARRVE4": {}}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	sg := &Group{
		Airports: map[av.ICAOAirportCode]*av.Airport{"KXYZ": {
			DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
				"27": {"CLIMB": {{SID: "CLIMB4"}}, "OTHER": {{SID: "CLIMB5"}, {SID: "VECTR2"}}},
			},
			Departures: []av.Departure{
				{Destination: "KABC", WaypointsString: "CLIMB4 CLIMB J60 KD66Y"},
				{Destination: "KABC", WaypointsString: "CLIMB5 CLIMB J60 ARRVE3"},
				{Destination: "KABC", WaypointsString: "CLIMB5 CLIMB J60 ARRVE4"},
				{Destination: "KDEF", WaypointsString: "CLIMB5 CLIMB J60 ARRVE3"},
			},
		}},
		InboundFlows: map[string]*av.InboundFlow{
			"EAST": {Arrivals: []av.Arrival{
				{Airports: []av.ICAOAirportCode{"KXYZ"}, FlightStripDisplayRoute: "ABC DSCND2"},
				{Airports: []av.ICAOAirportCode{"KXYZ"}, FlightStripDisplayRoute: "ABC DSCND3"},
			}},
			"OVER": {Overflights: []av.Overflight{
				{Airlines: []av.OverflightAirline{{ArrivalAirport: "KABC"}}, FlightStripDisplayRoute: "ABC ARRVE2"},
				{Airlines: []av.OverflightAirline{{ArrivalAirport: "KABC"}}, FlightStripDisplayRoute: "ABC ARRVE4"},
			}},
		},
	}

	var e util.ErrorLogger
	checkRouteRevisions(sg, &e)
	errs := strings.Split(strings.TrimSpace(e.String()), "\n")
	want := []string{"CLIMB4 isn't a SID", "CLIMB4 isn't a SID", "ARRVE3 isn't a STAR", "DSCND2 isn't a STAR",
		"ARRVE2 isn't a STAR"}
	if len(errs) != len(want) {
		t.Fatalf("got %d errors, want %d:\n%s", len(errs), len(want), e.String())
	}
	for i, w := range want {
		if !strings.Contains(errs[i], w) {
			t.Errorf("error %d: %q doesn't report %q", i, errs[i], w)
		}
	}
}

// TestCheckDepartureAssignments checks that a departure_assignments entry
// is reported when no departure or go-around can look it up: one naming an
// exit rather than a SID, a SID no route flies, or a SID whose departures
// start with a virtual controller in every scenario.
func TestCheckDepartureAssignments(t *testing.T) {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KXYZ": {Runways: []av.Runway{{Id: "9"}, {Id: "27"}}},
			"KABC": {Runways: []av.Runway{{Id: "4"}}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	sg := &Group{
		Airports: map[av.ICAOAirportCode]*av.Airport{
			"KXYZ": {DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
				"27_SOUTH": {
					"CLIMB": {{SID: "CLIMB5"}},
					"TOWER": {{SID: "VECTR2", DepartureController: "1T"}},
				},
			}},
			"KABC": {DepartureController: "1T", DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
				"4": {"CLIMB": {{SID: "CLIMB5"}}},
			}},
		},
		Scenarios: map[string]*Scenario{"S": {ControllerConfiguration: sim.ControllerConfiguration{
			DefaultConsolidation: sim.PositionConsolidation{"1D": nil},
		}}},
	}
	sg.FacilityConfig.ControlPositions = map[sim.TCP]*av.Controller{"1D": {}, "1T": {}}
	sg.FacilityConfig.FacilityAdaptation.Configurations = map[string]*sim.FacilityConfiguration{
		"C": {DepartureAssignments: map[string]sim.TCP{
			"KXYZ":          "1D", // go-arounds and departures
			"KXYZ/CLIMB5":   "1D",
			"KXYZ/27_SOUTH": "1D", // the departure runway as scenarios name it
			"KXYZ/9":        "1D", // go-arounds land on it
			"KXYZ/CLIMB":    "1D", // an exit, not a SID
			"KXYZ/QUAKE2":   "1D", // flown nowhere
			"KXYZ/VECTR2":   "1D", // its departures start with the virtual 1T
			"KABC/CLIMB5":   "1D", // so do KABC's
			"KJKL":          "1D", // not one of the facility's airports
		}},
	}

	var e util.ErrorLogger
	checkDepartureAssignments(map[string]map[string]*Group{"TST": {"G": sg}}, &e)
	var got []string
	for line := range strings.SplitSeq(strings.TrimSpace(e.String()), "\n") {
		if _, spec, ok := strings.Cut(line, "departure_assignments: "); ok {
			spec, _, _ = strings.Cut(spec, " matches")
			got = append(got, spec)
		}
	}
	want := []string{`"KABC/CLIMB5"`, `"KJKL"`, `"KXYZ/CLIMB"`, `"KXYZ/QUAKE2"`, `"KXYZ/VECTR2"`}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v\n%s", got, want, e.String())
	}
}

// TestCheckAssignedArrivalsHandOff checks that an arrival is reported when
// its flow is assigned to a human position but its route has no handoff, and
// that arrivals and overflights that need none are left alone.
func TestCheckAssignedArrivalsHandOff(t *testing.T) {
	route := func(handoff av.WaypointActions) av.WaypointArray {
		fix := av.Waypoint{Fix: "BBBBB"}
		fix.MergeActions(handoff)
		return av.WaypointArray{{Fix: "AAAAA"}, fix}
	}
	arrival := func(initial av.ControlPosition, handoff av.WaypointActions) av.Arrival {
		wps := route(handoff)
		return av.Arrival{
			Waypoints:         util.OneOf[av.WaypointArray, map[av.ICAOAirportCode]av.WaypointArray]{A: &wps},
			InitialController: initial,
			Airports:          []av.ICAOAirportCode{"KXYZ"},
		}
	}
	none := av.WaypointActions{}
	arrivals := func(ar ...av.Arrival) *av.InboundFlow { return &av.InboundFlow{Arrivals: ar} }

	onTransition := arrival("C10", none)
	onTransition.RunwayWaypoints = map[av.ICAOAirportCode]map[av.RunwayID]av.WaypointArray{
		"KXYZ": {"9": route(av.WaypointActions{HumanHandoff: true})},
	}
	unlaunched := arrival("C10", none)
	unlaunched.Airports = []av.ICAOAirportCode{"KABC"}

	sg := &Group{InboundFlows: map[string]*av.InboundFlow{
		"MISSING":    arrivals(arrival("C10", none)),
		"MIXED":      arrivals(arrival("C10", av.WaypointActions{HumanHandoff: true}), arrival("C10", none)),
		"HANDOFF":    arrivals(arrival("C10", av.WaypointActions{HumanHandoff: true})),
		"NAMED":      arrivals(arrival("C10", av.WaypointActions{HandoffController: "1T"})),
		"TRANSITION": arrivals(onTransition),
		"HUMAN":      arrivals(arrival("1D", none)),
		"VIRTUAL":    arrivals(arrival("C10", none)),
		"UNASSIGNED": arrivals(arrival("C10", none)),
		"UNUSED":     arrivals(arrival("C10", none)),
		"UNLAUNCHED": arrivals(unlaunched),
		"OVERFLIGHT": {Overflights: []av.Overflight{{Waypoints: route(none), InitialController: "C10"}}},
	}}
	s := &Scenario{
		ControllerConfiguration: sim.ControllerConfiguration{
			DefaultConsolidation: sim.PositionConsolidation{"1D": nil},
			InboundAssignments:   map[string]sim.TCP{"VIRTUAL": "1T"},
		},
		InboundFlowDefaultRates: map[string]map[string]float32{},
	}
	for name := range sg.InboundFlows {
		if name != "VIRTUAL" && name != "UNASSIGNED" {
			s.ControllerConfiguration.InboundAssignments[name] = "1D"
		}
		if name != "UNUSED" {
			s.InboundFlowDefaultRates[name] = map[string]float32{"KXYZ": 1, "overflights": 1}
		}
	}

	var e util.ErrorLogger
	checkAssignedArrivalsHandOff(sg, s, &e)
	var got []string
	for line := range strings.SplitSeq(strings.TrimSpace(e.String()), "\n") {
		if _, flow, ok := strings.Cut(line, "inbound flow "); ok {
			flow, _, _ = strings.Cut(flow, " is assigned")
			got = append(got, flow)
		}
	}
	if want := []string{`"MISSING"`, `"MIXED"`}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v\n%s", got, want, e.String())
	}
}

// TestCheckATISAirports checks that an "atis_airports" list may name any
// airport that some scenario using it flies, across the facility's groups,
// and that an airport no such scenario flies, or one listed twice, is
// reported.
func TestCheckATISAirports(t *testing.T) {
	flying := func(departure, arrival av.ICAOAirportCode) *Spec {
		return &Spec{LaunchConfig: sim.LaunchConfig{
			DepartureRates:   map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{departure: nil},
			InboundFlowRates: map[string]map[string]float32{"FLOW": {string(arrival): 1, "overflights": 1}},
		}}
	}
	fa := sim.FacilityAdaptation{
		ATISAirports: []av.ICAOAirportCode{"KDEP", "KARR", "KTWO", "KNON"},
		Configurations: map[string]*sim.FacilityConfiguration{
			"PLN": {},
			"OWN": {ATISAirports: []av.ICAOAirportCode{"KOWN", "KOWN", "KTWO"}},
		},
	}
	group := func(scenarios map[string]*Scenario) *Group {
		return &Group{FacilityConfig: sim.FacilityConfig{FacilityAdaptation: fa}, Scenarios: scenarios}
	}
	groups := map[string]*Group{
		"G1": group(map[string]*Scenario{
			"facility": {ConfigurationString: "PLN"},
			"config":   {ConfigurationString: "OWN"},
		}),
		"G2": group(map[string]*Scenario{
			"facility": {ConfigurationString: "PLN"},
			"scenario": {ConfigurationString: "OWN", ATISAirports: []av.ICAOAirportCode{"KTWO", "KDEP"}},
		}),
	}
	catalogs := map[string]map[string]*Catalog{"TST": {
		"G1": {Scenarios: map[string]*Spec{"facility": flying("KDEP", "KARR"), "config": flying("KOWN", "KOWN")}},
		"G2": {Scenarios: map[string]*Spec{"facility": flying("KTWO", "KTWO"), "scenario": flying("KTWO", "KTWO")}},
	}}

	var e util.ErrorLogger
	checkATISAirports(map[string]map[string]*Group{"TST": groups}, catalogs, &e)
	got := util.MapSlice(slices.Collect(e.Errors()), func(s string) string { return strings.TrimPrefix(s, ": ") })
	unflown := " is not an IFR departure or arrival airport of any scenario that uses this list"
	want := []string{
		`TST/G2/scenario: "atis_airports": KDEP` + unflown,
		`TST: configurations: OWN: "atis_airports": KOWN is listed more than once`,
		`TST: configurations: OWN: "atis_airports": KTWO` + unflown,
		`TST: facility_adaptations: "atis_airports": KNON` + unflown,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A polygon written longitude first lands thousands of miles from the
// facility and is reported; a significant point may name a far-off
// destination and is not.
func TestCheckLocationsNearFacility(t *testing.T) {
	sg := &Group{Name: "test", TRACON: "BHM"}
	fa := &sg.FacilityConfig.FacilityAdaptation
	fa.Center.Point2LL = math.Point2LL{-86.75, 33.56}
	fa.MaxDistance = 200
	fa.Filters.InhibitCA = sim.FilterRegions{{AirspaceVolume: av.AirspaceVolume{
		Type: av.AirspaceVolumePolygon,
		Vertices: []math.Point2LL{
			{-86.89, 33.53}, {-86.64, 33.67}, {-86.58, 33.61}, // correct
			{33.46, -86.83}, // longitude first
		},
	}}}
	fa.SignificantPoints = map[string]sim.SignificantPoint{
		"DVV": {Location: av.ScenarioPoint2LL{Point2LL: math.Point2LL{-104.62, 39.89}}},
	}

	var e util.ErrorLogger
	checkLocations(sg, &e)
	errs := e.String()
	if !strings.Contains(errs, "InhibitCA[0].AirspaceVolume.Vertices[3]") {
		t.Errorf("expected the longitude-first vertex to be reported, got %q", errs)
	}
	if strings.Contains(errs, "Vertices[0]") || strings.Contains(errs, "SignificantPoints") {
		t.Errorf("unexpected errors: %q", errs)
	}
}

// A location written as a name that resolves far from the facility is likely a
// misspelling, so the error offers the similarly-spelled fixes nearby.
func TestCheckLocationsSuggestsNearbyFixes(t *testing.T) {
	far := math.Point2LL{-81.36, 28.80}
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Fixes: map[string]db.Fix{
			"PAOLA": {Id: "PAOLA", Location: far},
			"PAOLE": {Id: "PAOLE", Location: math.Point2LL{-94.8, 38.6}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	sg := &Group{Name: "test", TRACON: "MCI"}
	fa := &sg.FacilityConfig.FacilityAdaptation
	fa.Center.Point2LL = math.Point2LL{-94.71, 39.30}
	fa.MaxDistance = 200
	fa.RestrictionAreas = map[int]av.RestrictionArea{
		1: {TextPosition: av.ScenarioPoint2LL{String: "PAOLA", Point2LL: far}},
	}

	var e util.ErrorLogger
	checkLocations(sg, &e)
	if errs := e.String(); !strings.Contains(errs, `"PAOLA"`) || !strings.Contains(errs, "Did you mean: PAOLE") {
		t.Errorf("expected PAOLA to be reported with PAOLE suggested, got %q", errs)
	}
}

// TestCheckSpawnDistance checks that aircraft may spawn up to 300 nm from a
// TRACON's center and 1,000 nm from an ARTCC's, and that an error for a spawn
// beyond that offers the similarly-spelled fix that was likely meant.
func TestCheckSpawnDistance(t *testing.T) {
	center := math.Point2LL{-94.71, 39.30}
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		ARTCCs: map[string]db.ARTCC{"ZKC": {}},
		Fixes:  map[string]db.Fix{"PAOLE": {Id: "PAOLE", Location: math.Point2LL{-94.8, 38.6}}},
	}
	t.Cleanup(func() { db.DB = oldDB })

	for _, c := range []struct {
		sg      *Group
		nmNorth float32
		want    bool
	}{
		{&Group{TRACON: "MCI"}, 290, false},
		{&Group{TRACON: "MCI"}, 310, true},
		{&Group{ARTCC: "ZKC"}, 990, false},
		{&Group{ARTCC: "ZKC"}, 1010, true},
	} {
		c.sg.FacilityConfig.FacilityAdaptation.Center.Point2LL = center
		spawn := av.Waypoint{Fix: "PAOLA", Location: math.Point2LL{center[0], center[1] + c.nmNorth/60}}

		var e util.ErrorLogger
		checkSpawnDistance(c.sg, spawn, &e)
		errs := e.String()
		if got := errs != ""; got != c.want {
			t.Errorf("%s at %.0f nm: got error %q, want one: %v", c.sg.facility(), c.nmNorth, errs, c.want)
		}
		if c.want && !strings.Contains(errs, "Did you mean: PAOLE") {
			t.Errorf("%s at %.0f nm: expected PAOLE to be suggested, got %q", c.sg.facility(), c.nmNorth, errs)
		}
	}
}

// TestCheckExitVariants checks that a runway launching two categories' routes
// to one gate is reported when the routes admit the same aircraft, since
// published traffic would then be placed on whichever sorts first.
func TestCheckExitVariants(t *testing.T) {
	jets := av.AircraftClassHeavyJet | av.AircraftClassNonheavyJet
	props := av.AircraftClassProp | av.AircraftClassTurboprop
	vectors := av.ExitRoutes{{SID: "LOGAN4"}}
	ap := &av.Airport{
		DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
			"22R": {
				"HYLND.P":   {{SID: "LOGAN4"}},
				"HYLND.J":   {{SID: "HYLND7"}},
				"SSOXS.P":   {{SID: "LOGAN4", Aircraft: props}},
				"SSOXS.J":   {{SID: "SSOXS7", Aircraft: jets}},
				"LBSTA.P":   {{SID: "LOGAN4", Aircraft: props}},
				"LBSTA.J":   {{SID: "LBSTA8", Aircraft: jets | av.AircraftClassTurboprop}},
				"DUNKK.HYA": vectors,
				"DUNKK.MVY": vectors,
				"BLZZR.J":   {{SID: "BLZZR6"}},
			},
		},
		ExitCategories: map[av.ExitID]string{
			"HYLND.P": "PROP", "HYLND.J": "JET",
			"SSOXS.P": "PROP", "SSOXS.J": "JET",
			"LBSTA.P": "PROP", "LBSTA.J": "JET",
			"DUNKK.HYA": "PROP", "DUNKK.MVY": "JET",
			"BLZZR.J": "JET",
		},
	}

	var e util.ErrorLogger
	checkExitVariants(ap, "22R", map[string]bool{"PROP": true, "JET": true}, &e)
	errs := e.String()
	for _, want := range []string{
		`"HYLND.J" (JET) and "HYLND.P" (PROP) both take prop, turboprop, jet to HYLND`,
		`"LBSTA.J" (JET) and "LBSTA.P" (PROP) both take turboprop to LBSTA`,
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("expected an error containing %q; got %q", want, errs)
		}
	}
	// SSOXS's routes are restricted to disjoint classes; DUNKK's variants share
	// one route; BLZZR has one route.
	for _, unwanted := range []string{"SSOXS", "DUNKK", "BLZZR"} {
		if strings.Contains(errs, unwanted) {
			t.Errorf("unexpected error mentioning %s: %q", unwanted, errs)
		}
	}

	// A scenario launching only one of the categories has nothing to choose.
	e = util.ErrorLogger{}
	checkExitVariants(ap, "22R", map[string]bool{"JET": true}, &e)
	if e.HaveErrors() {
		t.Errorf("unexpected errors with one category launched: %q", e.String())
	}

	// A runway launched with no category flies its exits as one flow, where
	// exit ids rather than category names order the routes.
	e = util.ErrorLogger{}
	checkExitVariants(ap, "22R", map[string]bool{"": true}, &e)
	if e.HaveErrors() {
		t.Errorf("unexpected errors with every exit launched as one flow: %q", e.String())
	}
}

func TestValidateSTARSFixPairCoverage(t *testing.T) {
	db.InitDB()

	hoWP := av.Waypoint{Fix: "FIXA", Location: math.Point2LL{-73.8, 40.6}}
	hoWP.MergeActions(av.WaypointActions{HumanHandoff: true})
	arrWps := av.WaypointArray{hoWP}

	makeSG := func(fpCfg *sim.FixPairConfiguration, coord *enroute.Coordination) (*Group, *Scenario) {
		sg := &Group{
			FacilityConfig: sim.FacilityConfig{
				ControlPositions: map[sim.TCP]*av.Controller{
					"1A": {Position: "1A"},
					"1D": {Position: "1D"},
					"1E": {Position: "1E"},
				},
				FacilityAdaptation: sim.FacilityAdaptation{
					SignificantPoints: map[string]sim.SignificantPoint{
						"MERIT": {},
						"BETTE": {},
					},
					FixPairConfiguration: fpCfg,
				},
			},
			ERAMCoordination: coord,
			Airports: map[av.ICAOAirportCode]*av.Airport{
				"KJFK": {
					DepartureRoutes: map[av.RunwayID]map[av.ExitID]av.ExitRoutes{
						"13R": {
							"MERIT": {{Waypoints: av.WaypointArray{{Fix: "MERIT", Location: math.Point2LL{-73.5, 41.0}}}}},
							"BETTE": {{Waypoints: av.WaypointArray{{Fix: "BETTE", Location: math.Point2LL{-73.2, 40.5}}}}},
						},
					},
				},
			},
			InboundFlows: map[string]*av.InboundFlow{
				"ARR_FLOW": {
					Arrivals: []av.Arrival{{
						InitialController: "C10",
						Airports:          []av.ICAOAirportCode{"KJFK"},
						Waypoints:         util.OneOf[av.WaypointArray, map[av.ICAOAirportCode]av.WaypointArray]{A: &arrWps},
					}},
				},
			},
		}
		s := &Scenario{
			ConfigurationString: "PLN",
			ControllerConfiguration: sim.ControllerConfiguration{
				DefaultConsolidation: sim.PositionConsolidation{"1A": {"1D", "1E"}},
			},
			InboundFlowDefaultRates: map[string]map[string]float32{
				"ARR_FLOW": {"KJFK": 10},
			},
			DepartureRunways: []sim.DepartureRunway{
				{Airport: "KJFK", Runway: "13R"},
			},
			ArrivalRunways: []sim.ArrivalRunway{
				{Airport: "KJFK", Runway: "13L"},
			},
		}
		return sg, s
	}

	// Missing arrival row, missing departure row (BETTE), and split departure controllers
	// (JFK/MER -> 1D, JFK/BET -> 1E) without [JFK, *] or go_around_assignments.
	sg, s := makeSG(&sim.FixPairConfiguration{
		Assignments: sim.FixPairAssignments{
			Departure: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"JFK", "MER"}, TCP: map[string]sim.TCP{"PLN": "1D"}},
			},
		},
	}, nil)
	var e util.ErrorLogger
	validateSTARSFixPairCoverage(sg, s, &e)
	errStr := e.String()
	if !strings.Contains(errStr, `inbound flow "ARR_FLOW"`) {
		t.Errorf("expected missing arrival fix-pair error, got:\n%s", errStr)
	}
	if !strings.Contains(errStr, `departure KJFK/13R exit BETTE`) {
		t.Errorf("expected missing departure fix-pair error, got:\n%s", errStr)
	}

	// Complete arrival and split departure coverage with wildcard entry rows
	// still flags ambiguous go-around when [JFK, *] and go_around_assignments are absent.
	sg, s = makeSG(&sim.FixPairConfiguration{
		Assignments: sim.FixPairAssignments{
			Arrival: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"*", "JFK"}, TCP: map[string]sim.TCP{"PLN": "1A"}},
			},
			Departure: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"*", "MER"}, TCP: map[string]sim.TCP{"PLN": "1D"}},
				{FixPair: [2]string{"*", "BET"}, TCP: map[string]sim.TCP{"PLN": "1E"}},
			},
		},
	}, nil)
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if !strings.Contains(e.String(), "multiple departure controllers (1D, 1E)") {
		t.Errorf("expected ambiguous go-around error for split wildcard departures, got:\n%s", e.String())
	}

	// Adding go_around_assignments resolves the ambiguity.
	s.ControllerConfiguration.GoAroundAssignments = map[string]sim.TCP{"KJFK": "1D"}
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if e.HaveErrors() {
		t.Errorf("unexpected errors with go_around_assignments set:\n%s", e.String())
	}

	// A virtual departure with a bare /ho still requires a matching fix pair.
	sg, s = makeSG(&sim.FixPairConfiguration{
		Assignments: sim.FixPairAssignments{
			Arrival: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"*", "JFK"}, TCP: map[string]sim.TCP{"PLN": "1A"}},
			},
			Departure: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"JFK", "MER"}, TCP: map[string]sim.TCP{"PLN": "1D"}},
			},
		},
	}, nil)
	sg.FacilityConfig.ControlPositions["9V"] = &av.Controller{Position: "9V"}
	betteWP := av.Waypoint{Fix: "BETTE", Location: math.Point2LL{-73.2, 40.5}}
	betteWP.MergeActions(av.WaypointActions{HumanHandoff: true})
	sg.Airports["KJFK"].DepartureRoutes["13R"]["BETTE"] = av.ExitRoutes{{
		DepartureController: "9V",
		Waypoints:           av.WaypointArray{betteWP},
	}}
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if !strings.Contains(e.String(), `departure KJFK/13R exit BETTE`) {
		t.Errorf("expected missing fix-pair error for virtual departure with bare /ho, got:\n%s", e.String())
	}

	// Aircraft-class-restricted arrival: a prop-only coordination rule must fail
	// for a jet-only arrival and pass for a prop-only arrival.
	propOnlyCoord := &enroute.Coordination{
		Coord: &enroute.ArtsCoordEntry{
			RouteBased: []enroute.RouteRule{{
				Type:  "waypoints",
				ID:    "FIXA",
				Fixes: []enroute.CoordFix{{Fix: "PRO", Engine: []string{"prop"}}},
			}},
		},
	}
	propOnlyFP := &sim.FixPairConfiguration{
		Assignments: sim.FixPairAssignments{
			Arrival: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"PRO", "JFK"}, TCP: map[string]sim.TCP{"PLN": "1A"}},
			},
			Departure: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"JFK", "*"}, TCP: map[string]sim.TCP{"PLN": "1D"}},
			},
		},
	}
	sg, s = makeSG(propOnlyFP, propOnlyCoord)
	sg.InboundFlows["ARR_FLOW"].Arrivals[0].Aircraft = av.AircraftClassHeavyJet | av.AircraftClassNonheavyJet
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if !strings.Contains(e.String(), `inbound flow "ARR_FLOW"`) {
		t.Errorf("expected jet-only arrival to fail against prop-only rule, got:\n%s", e.String())
	}

	sg.InboundFlows["ARR_FLOW"].Arrivals[0].Aircraft = av.AircraftClassProp
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if e.HaveErrors() {
		t.Errorf("expected prop-only arrival to pass against prop-only rule, got:\n%s", e.String())
	}

	// Nil fpCfg must ignore inactive airports/overflights in a shared flow.
	sg, s = makeSG(nil, nil)
	explicitWP := av.Waypoint{Fix: "FIXA", Location: math.Point2LL{-73.8, 40.6}}
	explicitWP.MergeActions(av.WaypointActions{HandoffController: "1A"})
	explicitWps := av.WaypointArray{explicitWP}
	sg.InboundFlows["ARR_FLOW"] = &av.InboundFlow{
		Arrivals: []av.Arrival{
			{
				InitialController: "C10",
				Airports:          []av.ICAOAirportCode{"KJFK"},
				Waypoints:         util.OneOf[av.WaypointArray, map[av.ICAOAirportCode]av.WaypointArray]{A: &explicitWps},
			},
			{
				InitialController: "C10",
				Airports:          []av.ICAOAirportCode{"KLGA"},
				Waypoints:         util.OneOf[av.WaypointArray, map[av.ICAOAirportCode]av.WaypointArray]{A: &arrWps},
			},
		},
		Overflights: []av.Overflight{{
			InitialController: "C10",
			Waypoints:         arrWps,
		}},
	}
	s.DepartureRunways = nil
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if e.HaveErrors() {
		t.Errorf("expected inactive /ho routes to be ignored when fpCfg is nil, got:\n%s", e.String())
	}

	// Overflight dest_airport from airlines is passed to coordination.
	destCoord := &enroute.Coordination{
		Coord: &enroute.ArtsCoordEntry{
			RouteBased: []enroute.RouteRule{{
				Type: "waypoints",
				ID:   "FIXA",
				Fixes: []enroute.CoordFix{
					{Fix: "DST", DestAirport: []string{"KTEB"}},
				},
			}},
		},
	}
	destFP := &sim.FixPairConfiguration{
		Assignments: sim.FixPairAssignments{
			Arrival: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"DST", "*"}, TCP: map[string]sim.TCP{"PLN": "1A"}},
			},
		},
	}
	sg, s = makeSG(destFP, destCoord)
	sg.InboundFlows["ARR_FLOW"] = &av.InboundFlow{
		Overflights: []av.Overflight{{
			InitialController: "C10",
			TypeOfFlight:      av.FlightTypeArrival,
			Waypoints:         arrWps,
			Airlines:          []av.OverflightAirline{{ArrivalAirport: "KTEB"}},
		}},
	}
	s.InboundFlowDefaultRates = map[string]map[string]float32{"ARR_FLOW": {"overflights": 10}}
	s.DepartureRunways = nil
	s.ArrivalRunways = nil
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if e.HaveErrors() {
		t.Errorf("expected overflight with dest_airport KTEB to match coordination rule, got:\n%s", e.String())
	}

	// Departure with multiple configured altitudes checks every altitude.
	altCoord := &enroute.Coordination{
		Coord: &enroute.ArtsCoordEntry{
			RouteBased: []enroute.RouteRule{{
				Type: "waypoints",
				ID:   "MERIT",
				Fixes: []enroute.CoordFix{
					{Fix: "LOW", Altitude: [2]int{0, 220}},
					{Fix: "HIG", Altitude: [2]int{230, 600}},
				},
			}},
		},
	}
	lowOnlyFP := &sim.FixPairConfiguration{
		Assignments: sim.FixPairAssignments{
			Departure: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"JFK", "LOW"}, TCP: map[string]sim.TCP{"PLN": "1D"}},
			},
		},
	}
	sg, s = makeSG(lowOnlyFP, altCoord)
	s.InboundFlowDefaultRates = nil
	s.ArrivalRunways = nil
	sg.Airports["KJFK"].DepartureRoutes["13R"] = map[av.ExitID]av.ExitRoutes{
		"MERIT": {{Waypoints: av.WaypointArray{{Fix: "MERIT", Location: math.Point2LL{-73.5, 41.0}}}}},
	}
	sg.Airports["KJFK"].Departures = []av.Departure{{
		Exit:        "MERIT",
		Destination: "KBOS",
		Altitudes:   []int{18000, 30000},
	}}
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if !strings.Contains(e.String(), "fix pair [JFK, HIG]") {
		t.Errorf("expected missing FL300 departure altitude coverage error, got:\n%s", e.String())
	}

	// Departure route selection order: a jet-only first route shields an
	// unrestricted fallback route from being validated for jets.
	sg, s = makeSG(propOnlyFP, &enroute.Coordination{
		Coord: &enroute.ArtsCoordEntry{
			RouteBased: []enroute.RouteRule{{
				Type: "waypoints",
				ID:   "BETTE",
				Fixes: []enroute.CoordFix{
					{Fix: "PRO", Engine: []string{"prop"}},
				},
			}},
		},
	})
	sg.FacilityConfig.FacilityAdaptation.FixPairConfiguration = &sim.FixPairConfiguration{
		Assignments: sim.FixPairAssignments{
			Departure: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"JFK", "MER"}, TCP: map[string]sim.TCP{"PLN": "1D"}},
				{FixPair: [2]string{"JFK", "PRO"}, TCP: map[string]sim.TCP{"PLN": "1D"}},
			},
		},
	}
	s.InboundFlowDefaultRates = nil
	s.ArrivalRunways = nil
	sg.Airports["KJFK"].DepartureRoutes["13R"] = map[av.ExitID]av.ExitRoutes{
		"MERIT": {
			{
				Aircraft:  av.AircraftClassHeavyJet | av.AircraftClassNonheavyJet | av.AircraftClassTurboprop,
				Waypoints: av.WaypointArray{{Fix: "MERIT", Location: math.Point2LL{-73.5, 41.0}}},
			},
			{
				// Unrestricted fallback: only props reach this route via ForAircraft.
				Waypoints: av.WaypointArray{{Fix: "BETTE", Location: math.Point2LL{-73.2, 40.5}}},
			},
		},
	}
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if e.HaveErrors() {
		t.Errorf("expected ForAircraft route order to skip jets on fallback route, got:\n%s", e.String())
	}

	// Local arrival airport with approaches (even without an active arrival
	// runway) skips coordination and uses destination airport as ExitFix.
	sg, s = makeSG(&sim.FixPairConfiguration{
		Assignments: sim.FixPairAssignments{
			Departure: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"JFK", "LGA"}, TCP: map[string]sim.TCP{"PLN": "1D"}},
			},
		},
	}, &enroute.Coordination{
		Coord: &enroute.ArtsCoordEntry{
			RouteBased: []enroute.RouteRule{{
				Type:  "waypoints",
				ID:    "MERIT",
				Fixes: []enroute.CoordFix{{Fix: "BAD"}},
			}},
		},
	})
	sg.Airports["KLGA"] = &av.Airport{
		Approaches: map[string]*av.Approach{"I22": {}},
	}
	sg.Airports["KJFK"].DepartureRoutes["13R"] = map[av.ExitID]av.ExitRoutes{
		"MERIT": {{Waypoints: av.WaypointArray{{Fix: "MERIT", Location: math.Point2LL{-73.5, 41.0}}}}},
	}
	sg.Airports["KJFK"].Departures = []av.Departure{{
		Exit:        "MERIT",
		Destination: "KLGA",
	}}
	s.InboundFlowDefaultRates = nil
	s.ArrivalRunways = nil
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if e.HaveErrors() {
		t.Errorf("expected local arrival airport with approaches to match [JFK, LGA], got:\n%s", e.String())
	}

	// Arrival filed CruiseAltitudes overrides spawn altitude and checks all
	// configured cruise altitudes.
	cruiseFP := &sim.FixPairConfiguration{
		Reassignments: []sim.FixPairReassignment{
			{
				FpFixPair:      [2]string{"*", "JFK"},
				DerivedFixPair: [2]string{"CRZ", "JFK"},
				AltBands:       sim.LevelBand{HasRange: true, Range: [2]int{280, 350}},
			},
		},
		Assignments: sim.FixPairAssignments{
			Arrival: []sim.FixPairAssignmentRow{
				{FixPair: [2]string{"CRZ", "JFK"}, TCP: map[string]sim.TCP{"PLN": "1A"}},
			},
		},
	}
	sg, s = makeSG(cruiseFP, nil)
	sg.InboundFlows["ARR_FLOW"].Arrivals[0].InitialAltitudes = util.SingleOrArray[int]{10000}
	sg.InboundFlows["ARR_FLOW"].Arrivals[0].CruiseAltitudes = util.SingleOrArray[int]{30000}
	s.DepartureRunways = nil
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if e.HaveErrors() {
		t.Errorf("expected arrival with CruiseAltitudes 30000 to match FL280-350 rule, got:\n%s", e.String())
	}

	sg.InboundFlows["ARR_FLOW"].Arrivals[0].CruiseAltitudes = util.SingleOrArray[int]{30000, 18000}
	e = util.ErrorLogger{}
	validateSTARSFixPairCoverage(sg, s, &e)
	if !strings.Contains(e.String(), `inbound flow "ARR_FLOW"`) {
		t.Errorf("expected second CruiseAltitude 18000 to fail FL280-350-only rule, got:\n%s", e.String())
	}
}
