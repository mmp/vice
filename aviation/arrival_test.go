// aviation/arrival_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// An arrival that spells out its waypoints rather than naming a STAR to take
// them from is still recognizably on one, so long as it flies the STAR's own
// legs and the STARs into the airport haven't converged by the time it starts.
func TestFollowedSTAR(t *testing.T) {
	star := func(fixes ...string) STAR {
		var wps WaypointArray
		for _, f := range fixes {
			wps = append(wps, Waypoint{Fix: f})
		}
		return STAR{Common: wps}
	}

	// Two STARs that come in from different directions and merge for the last
	// two fixes, as the STARs into an airport tend to; MIPP4 also has a runway
	// transition off the end of it.
	mipp4 := star("MIPP", "LIZZI", "BEUTY", "APPLE", "PROUD")
	mipp4.RunwayWaypoints = map[RunwayID]WaypointArray{
		"13": star("PROUD", "KRANN", "CRADL", "ETHYN").Common,
	}

	oldDB := testDB
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{
		"KTST": {Id: "KTST", STARs: map[string]STAR{
			"MIPP4":  mipp4,
			"PROUD2": star("HOLEY", "BRAND", "KORRY", "APPLE", "PROUD"),
		}},
		"KNOS": {Id: "KNOS"},
	}}
	t.Cleanup(func() { testDB = oldDB })

	arrival := func(airport ICAOAirportCode, fixes ...string) *Arrival {
		var wps WaypointArray
		for _, f := range fixes {
			wps = append(wps, Waypoint{Fix: f})
		}
		return &Arrival{Airports: []ICAOAirportCode{airport}, Waypoints: oneRoute(wps)}
	}

	for _, tc := range []struct {
		name string
		arr  *Arrival
		want string
	}{
		{
			name: "runs along one of the STARs",
			arr:  arrival("KTST", "LIZZI", "BEUTY", "APPLE", "PROUD"),
			want: "MIPP4",
		},
		{
			name: "carries on past the end of the STAR",
			arr:  arrival("KTST", "_handoff", "HOLEY", "BRAND", "KORRY", "APPLE", "PROUD", "RWY13"),
			want: "PROUD2",
		},
		{
			name: "one leg and hardly anything else",
			arr:  arrival("KTST", "BEUTY", "APPLE"),
			want: "MIPP4",
		},
		{
			name: "one leg of a route that is mostly elsewhere",
			arr:  arrival("KTST", "OWNWY", "BEUTY", "APPLE", "ELSEW", "RWY13"),
			want: "",
		},
		{
			name: "joins the STAR at one fix and leaves again",
			arr:  arrival("KTST", "LIZZI", "OWNWY", "RWY13"),
			want: "",
		},
		{
			name: "crosses one fix of a STAR it doesn't start on",
			arr:  arrival("KTST", "OWNWY", "KORRY", "RWY13"),
			want: "",
		},
		{
			// The shape of an arrival down an airway to a STAR's last fix: the
			// two fixes it has in common are a leg of the STAR, but it flies
			// its own way between them.
			name: "crosses two fixes of a STAR without flying the leg",
			arr:  arrival("KTST", "BEUTY", "OWNWY", "APPLE", "RWY13"),
			want: "",
		},
		{
			name: "flies only the runway transition off the end",
			arr:  arrival("KTST", "KRANN", "CRADL", "ETHYN"),
			want: "MIPP4",
		},
		{
			name: "only on the part the STARs share",
			arr:  arrival("KTST", "APPLE", "PROUD"),
			want: "",
		},
		{
			name: "one fix in common is a coincidence",
			arr:  arrival("KTST", "PROUD", "ELSEW"),
			want: "",
		},
		{
			name: "airport has no STARs",
			arr:  arrival("KNOS", "LIZZI", "BEUTY", "APPLE", "PROUD"),
			want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _, _ := tc.arr.followedSTAR(testLocator{}, *tc.arr.Waypoints.A); got != tc.want {
				t.Errorf("followedSTAR = %q, want %q", got, tc.want)
			}
		})
	}

	// The count of the named STAR's legs is what says whether the arrival is
	// on the STAR it claims; the fixes the two share at the end are not.
	for _, tc := range []struct {
		name              string
		star              string
		fixes             []string
		bestRun, namedRun int
	}{
		{
			name: "names the STAR it flies", star: "MIPP4",
			fixes: []string{"LIZZI", "BEUTY", "APPLE", "PROUD"}, bestRun: 4, namedRun: 4,
		},
		{
			name: "names the other one", star: "PROUD2",
			fixes: []string{"LIZZI", "BEUTY", "APPLE", "PROUD"}, bestRun: 4, namedRun: 2,
		},
		{
			name: "names one it never touches", star: "PROUD2",
			fixes: []string{"MIPP", "LIZZI", "BEUTY"}, bestRun: 3, namedRun: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ar := arrival("KTST", tc.fixes...)
			ar.STAR = tc.star
			_, run, named := ar.followedSTAR(testLocator{}, *ar.Waypoints.A)
			if run != tc.bestRun || named != tc.namedRun {
				t.Errorf("runs = (%d, %d), want (%d, %d)", run, named, tc.bestRun, tc.namedRun)
			}
		})
	}
}

// An arrival that names none of the airports it serves takes them from the FAA
// CIFP's entry for its STAR, and must name them itself if that isn't an option.
func TestArrivalAirports(t *testing.T) {
	fixes := []string{"MIPP", "LIZZI", "BEUTY", "APPLE", "PROUD"}
	var wps WaypointArray
	loc := testLocator{}
	dbFixes := make(map[string]bool)
	for i, f := range fixes {
		p := math.Point2LL{float32(-73 - i), float32(40 + i)}
		wps = append(wps, Waypoint{Fix: f})
		loc[f] = p
		dbFixes[f] = true
	}
	mipp4 := STAR{Common: wps}

	oldDB := testDB
	// MIPP4 serves two of the three airports; the CIFP records it once under
	// each of them.
	testDB = testDatabase{
		Airports: map[ICAOAirportCode]testAirport{
			"KTST": {Id: "KTST", STARs: map[string]STAR{"MIPP4": mipp4}},
			"KNOS": {Id: "KNOS", STARs: map[string]STAR{"MIPP4": mipp4}},
			"KOTH": {Id: "KOTH"},
		},
		Fixes: dbFixes,
	}
	t.Cleanup(func() { testDB = oldDB })

	scenarioAirports := map[ICAOAirportCode]*Airport{"KTST": {}, "KNOS": {}, "KOTH": {}}
	controlPositions := map[ControlPosition]*Controller{"1T": {}}

	for _, tc := range []struct {
		name string
		arr  Arrival
		want []ICAOAirportCode
		err  string
	}{
		{
			name: "takes the airports from the STAR",
			arr:  Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP"},
			want: []ICAOAirportCode{"KNOS", "KTST"},
		},
		{
			name: "airports given win over the STAR's",
			arr:  Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP", Airports: []ICAOAirportCode{"KTST"}},
			want: []ICAOAirportCode{"KTST"},
		},
		{
			name: "airports given are sorted",
			arr:  Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP", Airports: []ICAOAirportCode{"KTST", "KNOS"}},
			want: []ICAOAirportCode{"KNOS", "KTST"},
		},
		{
			name: "airlines don't imply the airports",
			arr: Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP",
				Airlines: map[ICAOAirportCode][]ArrivalAirline{"KNOS": nil}},
			want: []ICAOAirportCode{"KNOS", "KTST"},
		},
		{
			name: "airlines into an airport the arrival doesn't serve",
			arr: Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP", Airports: []ICAOAirportCode{"KTST"},
				Airlines: map[ICAOAirportCode][]ArrivalAirline{"KNOS": nil}},
			err: `"airlines" gives airlines into "KNOS"`,
		},
		{
			name: "an airport the scenario hasn't got",
			arr:  Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP", Airports: []ICAOAirportCode{"KNIL"}},
			err:  `arrival airport "KNIL" unknown`,
		},
		{
			name: "must name the airports without a STAR to go on",
			arr:  Arrival{FlightStripDisplayRoute: "MIPP LIZZI", Waypoints: oneRoute(wps)},
			err:  `must name the airports the arrival serves`,
		},
		{
			name: "a STAR the CIFP hasn't got is no help either",
			arr:  Arrival{STAR: "NOPE1", Waypoints: oneRoute(wps)},
			err:  `STAR "NOPE1" isn't charted`,
		},
		{
			name: "spelling out the waypoints doesn't excuse an uncharted STAR",
			arr:  Arrival{STAR: "MIPP4", Waypoints: oneRoute(wps), Airports: []ICAOAirportCode{"KOTH"}},
			err:  `"star" "MIPP4" isn't charted for any of the airports the arrival serves: KOTH`,
		},
		{
			name: "one of the airports having the STAR is enough",
			arr:  Arrival{STAR: "MIPP4", Waypoints: oneRoute(wps), Airports: []ICAOAirportCode{"KOTH", "KTST"}},
			want: []ICAOAirportCode{"KOTH", "KTST"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var e util.ErrorLogger
			arr := tc.arr
			arr.InitialController = "1T"
			arr.InitialAltitudes = []int{10000}
			arr.InitialSpeed = MakeIAS(250)
			arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
				func(string) bool { return true }, &e)

			if tc.err != "" {
				if !strings.Contains(e.String(), tc.err) {
					t.Errorf("expected an error matching %q; got: %s", tc.err, e.String())
				}
			} else if !slices.Equal(arr.Airports, tc.want) {
				t.Errorf("Airports = %v, want %v (errors: %s)", arr.Airports, tc.want, e.String())
			}
		})
	}

	// An arrival that takes its waypoints from a STAR no airport in the
	// scenario is charted for can't be built at all, and says so once rather
	// than once per airport.
	t.Run("no waypoints and an uncharted STAR", func(t *testing.T) {
		var e util.ErrorLogger
		arr := Arrival{STAR: "NOPE1", SpawnWaypoint: "MIPP", InitialController: "1T",
			InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
			func(string) bool { return true }, &e)

		if !strings.Contains(e.String(), `STAR "NOPE1" isn't charted`) {
			t.Errorf("didn't get the expected error; got: %s", e.String())
		}
		if n := strings.Count(e.String(), "isn't charted"); n != 1 {
			t.Errorf("reported the uncharted STAR %d times, want 1: %s", n, e.String())
		}
	})
}

// TestArrivalSTARWaypoints checks that an arrival's waypoints are flagged as
// on its STAR from the first of the STAR's fixes onward.
func TestArrivalSTARWaypoints(t *testing.T) {
	loc := testLocator{}
	dbFixes := make(map[string]bool)
	var star WaypointArray
	for i, f := range []string{"AHEAD", "MIPP", "LIZZI", "BEUTY", "APPLE"} {
		loc[f] = math.Point2LL{float32(-73 - i), float32(40 + i)}
		dbFixes[f] = true
		if f != "AHEAD" {
			star = append(star, Waypoint{Fix: f})
		}
	}

	oldDB := testDB
	testDB = testDatabase{
		Airports: map[ICAOAirportCode]testAirport{
			"KTST": {Id: "KTST", STARs: map[string]STAR{"MIPP4": {Common: star}}},
		},
		Fixes: dbFixes,
	}
	t.Cleanup(func() { testDB = oldDB })

	scenarioAirports := map[ICAOAirportCode]*Airport{"KTST": {}}
	controlPositions := map[ControlPosition]*Controller{"1T": {}}

	for _, tc := range []struct {
		name      string
		arr       Arrival
		unflagged int // leading waypoints that aren't on the STAR
	}{
		{
			name:      "waypoints starting ahead of the STAR",
			arr:       Arrival{STAR: "MIPP4", Waypoints: oneRoute(WaypointArray{{Fix: "AHEAD"}, {Fix: "MIPP"}, {Fix: "LIZZI"}})},
			unflagged: 1,
		},
		{
			name: "waypoints starting on the STAR",
			arr:  Arrival{STAR: "MIPP4", Waypoints: oneRoute(WaypointArray{{Fix: "MIPP"}, {Fix: "LIZZI"}, {Fix: "BEUTY"}})},
		},
		{
			name: "spawning partway along the STAR's first leg",
			arr:  Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP@0.5"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var e util.ErrorLogger
			arr := tc.arr
			arr.Airports = []ICAOAirportCode{"KTST"}
			arr.InitialController = "1T"
			arr.InitialAltitudes = []int{10000}
			arr.InitialSpeed = MakeIAS(250)
			arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
				func(string) bool { return true }, &e)
			if e.HaveErrors() {
				t.Fatal(e.String())
			}

			for i, wp := range arr.Route("KTST") {
				if wp.OnSTAR() != (i >= tc.unflagged) {
					t.Errorf("%s: OnSTAR = %v, want %v", wp.Fix, wp.OnSTAR(), i >= tc.unflagged)
				}
			}
		})
	}
}

// An arrival that spawns where an enroute transition joins the common route
// takes the transition's record for the fix, which has the restrictions for
// arriving there: KSMF SUUTR4's NURAY transition reaches SUUTR at 280 knots,
// which the common route's record for SUUTR leaves out. An arrival that
// spawns on the common route of a STAR with no transitions flies it from
// there.
func TestSTARWaypointsFrom(t *testing.T) {
	route := func(s string) WaypointArray {
		wps, err := parseWaypoints(s)
		if err != nil {
			t.Fatal(err)
		}
		return wps
	}
	suutr4 := STAR{
		Transitions:     map[string]WaypointArray{"NURAY": route("NURAY SUUTR/a24000-26000/s280 FOOLZ SLUIC")},
		Common:          route("SUUTR/a24000-26000 FOOLZ SLUIC"),
		RunwayWaypoints: map[RunwayID]WaypointArray{"17B": route("SLUIC BAM")},
	}
	fevta1 := STAR{
		Common:          route("FEVTA ISYOH ELKOE/a4000"),
		RunwayWaypoints: map[RunwayID]WaypointArray{"17B": route("ELKOE/a4000/h340")},
	}

	for _, tc := range []struct {
		star STAR
		fix  string
		want string
	}{
		{suutr4, "SUUTR", "SUUTR/a24000-26000/s280 FOOLZ SLUIC"},
		{suutr4, "FOOLZ", "FOOLZ SLUIC"},
		{fevta1, "FEVTA", "FEVTA ISYOH ELKOE/a4000"},
		{fevta1, "ISYOH", "ISYOH ELKOE/a4000"},
	} {
		var e util.ErrorLogger
		if got := starWaypointsFrom(tc.star, tc.fix, &e).Encode(); got != tc.want {
			t.Errorf("from %s: got %q, want %q", tc.fix, got, tc.want)
		}
		if e.HaveErrors() {
			t.Errorf("from %s: %s", tc.fix, e.String())
		}
	}
}

// TestStarRunwayWaypoints covers which runways a STAR's runway transitions
// serve: their own, and for one charted for parallel runways, each of them.
func TestStarRunwayWaypoints(t *testing.T) {
	route := func(s string) WaypointArray {
		wps, err := parseWaypoints(s)
		if err != nil {
			t.Fatal(err)
		}
		return wps
	}
	cavlr7 := STAR{RunwayWaypoints: map[RunwayID]WaypointArray{
		"1B":  route("CAVLR UVVAA"),
		"19B": route("CAVLR KASDY TRING"),
		"30":  route("CAVLR KASDY COINZ"),
	}}
	for _, tc := range []struct {
		rwy  RunwayID
		want string
	}{
		{"30", "CAVLR KASDY COINZ"},
		{"1L", "CAVLR UVVAA"},
		{"1C", "CAVLR UVVAA"},
		{"19R", "CAVLR KASDY TRING"},
		// Runway 12 has no side letter, so "1B" isn't its transition.
		{"12", ""},
		{"4W", ""},
	} {
		wps, ok := starRunwayWaypoints(cavlr7, tc.rwy)
		if got := wps.Encode(); got != tc.want || ok != (tc.want != "") {
			t.Errorf("runway %s: got %q, %v; want %q", tc.rwy, got, ok, tc.want)
		}
	}
}

// TestArrivalApproachRoutes covers the pairing behind the /clearapp and
// /intercept checks: which approaches an arrival's aircraft may be cleared for,
// and the route each of them is flying when the clearance comes.
func TestArrivalApproachRoutes(t *testing.T) {
	i15r := &Approach{FullName: "ILS Runway 15R", Runway: "15R"}
	rz15r := &Approach{FullName: "RNAV Z Runway 15R", Runway: "15R"}
	i33l := &Approach{FullName: "ILS Runway 33L", Runway: "33L"}
	i10 := &Approach{FullName: "ILS Runway 10", Runway: "10"}
	ap := &Airport{Approaches: map[string]*Approach{"I5R": i15r, "RZ5R": rz15r, "I3L": i33l, "I10": i10}}

	id := "I5R"
	arr := Arrival{
		Airports:       []ICAOAirportCode{"KBWI"},
		ExpectApproach: util.OneOf[string, map[ICAOAirportCode]string]{A: &id},
		Waypoints:      oneRoute(WaypointArray{{Fix: "RAVNN"}, {Fix: "CAPKO"}}),
		RunwayWaypoints: map[ICAOAirportCode]map[RunwayID]WaypointArray{
			"KBWI": {
				"15R": {{Fix: "CAPKO"}, {Fix: "ZARTZ"}},
				"33L": {{Fix: "CAPKO"}, {Fix: "KOOLZ"}},
			},
		},
	}

	// The expected approach comes first, then the rest of what a controller
	// could send them to given the runways the arrival has waypoints for.
	// ILS 10 isn't one of them.
	want := []*Approach{i15r, rz15r, i33l}
	if got := arr.joinableApproaches(ap, "KBWI"); !slices.Equal(got, want) {
		t.Errorf("joinableApproaches = %v, want %v",
			util.MapSlice(got, func(a *Approach) string { return a.FullName }),
			util.MapSlice(want, func(a *Approach) string { return a.FullName }))
	}

	for _, tc := range []struct {
		appr *Approach
		want []string
	}{
		{appr: i15r, want: []string{"RAVNN", "CAPKO", "ZARTZ"}},
		{appr: i33l, want: []string{"RAVNN", "CAPKO", "KOOLZ"}},
		// No waypoints for runway 10, so they stay on the arrival's own route.
		{appr: i10, want: []string{"RAVNN", "CAPKO"}},
	} {
		t.Run(tc.appr.FullName, func(t *testing.T) {
			got := util.MapSlice(arr.approachRoute("KBWI", tc.appr),
				func(wp Waypoint) string { return wp.Fix })
			if !slices.Equal(got, tc.want) {
				t.Errorf("approachRoute = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestArrivalExpectedApproach covers the approach ids that "expect_approach"
// gives, including "VIS" and a runway for the visual approach to it.
func TestArrivalExpectedApproach(t *testing.T) {
	str := func(s string) *string { return &s }
	for _, tc := range []struct {
		name   string
		expect util.OneOf[string, map[ICAOAirportCode]string]
		icao   ICAOAirportCode
		want   string
	}{
		{name: "none", icao: "KPHX", want: ""},
		{name: "approach", expect: util.OneOf[string, map[ICAOAirportCode]string]{A: str("I5L")}, icao: "KPHX", want: "I5L"},
		{name: "visual", expect: util.OneOf[string, map[ICAOAirportCode]string]{A: str("VIS25L")}, icao: "KPHX", want: "_VIS25L"},
		{name: "visual by airport", icao: "KSNA", want: "_VIS20R",
			expect: util.OneOf[string, map[ICAOAirportCode]string]{B: &map[ICAOAirportCode]string{"KSNA": "VIS20R", "KFUL": "R24"}}},
		{name: "other airport", icao: "KLGB", want: "",
			expect: util.OneOf[string, map[ICAOAirportCode]string]{B: &map[ICAOAirportCode]string{"KSNA": "VIS20R"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			arr := Arrival{ExpectApproach: tc.expect}
			if got := arr.ExpectedApproach(tc.icao); got != tc.want {
				t.Errorf("ExpectedApproach(%s) = %q, want %q", tc.icao, got, tc.want)
			}
		})
	}
}

// TestArrivalExpectedRunways covers the checks of "expect_runway": the
// runway must be one of the airport's, and "expect_approach" can't also give
// the airport's runway.
func TestArrivalExpectedRunways(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{
		"KSJC": {Id: "KSJC", Runways: []Runway{{Id: "30L"}, {Id: "30R"}, {Id: "12L"}, {Id: "12R"}}},
		"KSFO": {Id: "KSFO", Runways: []Runway{{Id: "28L"}, {Id: "28R"}}},
	}}
	t.Cleanup(func() { testDB = oldDB })

	str := func(s string) *string { return &s }
	transitions := map[ICAOAirportCode]map[RunwayID]WaypointArray{
		"KSJC": {"30L": {{Fix: "SILCN"}, {Fix: "BRINY"}}, "30R": {{Fix: "SILCN"}, {Fix: "BRINY"}}},
		"KSFO": {"28L": {{Fix: "SILCN"}, {Fix: "ARCHI"}}},
	}
	for _, tc := range []struct {
		name     string
		airports []ICAOAirportCode
		runway   util.OneOf[string, map[ICAOAirportCode]string]
		approach util.OneOf[string, map[ICAOAirportCode]string]
		want     string // a substring of the error, or "" for none
	}{
		{name: "transition", airports: []ICAOAirportCode{"KSJC"}, runway: util.OneOf[string, map[ICAOAirportCode]string]{A: str("30L")}},
		{name: "no transition", airports: []ICAOAirportCode{"KSJC"}, runway: util.OneOf[string, map[ICAOAirportCode]string]{A: str("12L")}},
		{name: "no such runway", airports: []ICAOAirportCode{"KSJC"},
			runway: util.OneOf[string, map[ICAOAirportCode]string]{A: str("29")}, want: "Options: 30L, 30R, 12L, 12R"},
		{name: "a runway written another way", airports: []ICAOAirportCode{"KSJC"},
			runway: util.OneOf[string, map[ICAOAirportCode]string]{A: str("30L.ILS")}, want: "has no runway"},
		{name: "by airport", airports: []ICAOAirportCode{"KSFO", "KSJC"},
			runway: util.OneOf[string, map[ICAOAirportCode]string]{B: &map[ICAOAirportCode]string{"KSFO": "28L", "KSJC": "30R"}}},
		{name: "one runway for two airports", airports: []ICAOAirportCode{"KSFO", "KSJC"},
			runway: util.OneOf[string, map[ICAOAirportCode]string]{A: str("30L")}, want: "multiple arrival airports"},
		{name: "airport not served", airports: []ICAOAirportCode{"KSJC"},
			runway: util.OneOf[string, map[ICAOAirportCode]string]{B: &map[ICAOAirportCode]string{"KSFO": "28L"}}, want: "not in arrival airports"},
		{name: "with an approach", airports: []ICAOAirportCode{"KSJC"},
			runway:   util.OneOf[string, map[ICAOAirportCode]string]{A: str("30L")},
			approach: util.OneOf[string, map[ICAOAirportCode]string]{A: str("I30L")}, want: "already gives the runway"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			arr := Arrival{Airports: tc.airports, ExpectRunway: tc.runway, ExpectApproach: tc.approach, RunwayWaypoints: transitions}
			var e util.ErrorLogger
			arr.checkExpectedRunways(testLocator{}, &e)
			switch {
			case tc.want == "" && e.HaveErrors():
				t.Errorf("unexpected errors: %s", e.String())
			case tc.want != "" && !strings.Contains(e.String(), tc.want):
				t.Errorf("errors %q do not include %q", e.String(), tc.want)
			}
		})
	}
}

// TestArrivalActiveRunwayTransition covers the transition that the active
// runways determine: the one that all of them with transitions share.
func TestArrivalActiveRunwayTransition(t *testing.T) {
	withHeading, err := parseWaypoints("BRINY LUYOS/h185")
	if err != nil {
		t.Fatal(err)
	}
	ar := Arrival{RunwayWaypoints: map[ICAOAirportCode]map[RunwayID]WaypointArray{
		"KSJC": {
			"30L": {{Fix: "BRINY"}, {Fix: "LUYOS"}},
			"30R": {{Fix: "BRINY"}, {Fix: "LUYOS"}},
			"12R": {{Fix: "BRINY"}, {Fix: "ZORSA"}},
			"35":  withHeading,
		},
	}}
	for _, tc := range []struct {
		name   string
		active []RunwayID
		want   string
	}{
		{name: "the same fixes, flown differently", active: []RunwayID{"30L", "35"}},
		{name: "one transition", active: []RunwayID{"30L", "30R"}, want: "BRINY LUYOS"},
		{name: "a runway without a transition", active: []RunwayID{"29", "30R"}, want: "BRINY LUYOS"},
		{name: "two transitions", active: []RunwayID{"30L", "12R"}},
		{name: "none active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ar.ActiveRunwayTransition("KSJC", tc.active).Encode(); got != tc.want {
				t.Errorf("ActiveRunwayTransition() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestArrivalApproachRouteCarriesSharedFixActions covers the fix where the
// runway waypoints take over from the arrival's own: the runway waypoint's
// copy of it carries none of the arrival's instructions, so the splice has to
// bring them across the way ExpectApproach does at runtime.
func TestArrivalApproachRouteCarriesSharedFixActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("RAVNN CAPKO/clearapp/intercept/nopt")
	if err != nil {
		t.Fatal(err)
	}
	arr := Arrival{
		Waypoints: oneRoute(wps),
		RunwayWaypoints: map[ICAOAirportCode]map[RunwayID]WaypointArray{
			"KBWI": {"15R": {{Fix: "CAPKO"}, {Fix: "ZARTZ"}}},
		},
	}

	route := arr.approachRoute("KBWI", &Approach{Runway: "15R"})
	shared := len(wps) - 1
	if route[shared].Fix != "CAPKO" {
		t.Fatalf("expected the runway waypoints to take over at CAPKO, got %q", route[shared].Fix)
	}
	if !slices.ContainsFunc(route[shared].ActionGroups(),
		func(g WaypointActionGroup) bool { return g.Actions.ClearApproach }) {
		t.Error("the shared fix's /clearapp didn't come across")
	}
	if !route[shared].HasInterceptApproachAction() {
		t.Error("the shared fix's /intercept didn't come across")
	}
	if !route[shared].NoPT() {
		t.Error("the shared fix's /nopt didn't come across")
	}
}

// TestChartedSTARRoute covers the check that an arrival spelling out the STAR
// it names as the CIFP charts it should say where it joins the STAR instead.
func TestChartedSTARRoute(t *testing.T) {
	fixes := []string{"MIPP", "LIZZI", "BEUTY", "APPLE", "PROUD", "KRANN", "ETHYN", "SNEDE",
		"WEMAR", "TOOLE", "GARDY"}
	loc := testLocator{}
	dbFixes := make(map[string]bool)
	for i, f := range fixes {
		p := math.Point2LL{float32(-73 - i), float32(40 + i)}
		loc[f] = p
		dbFixes[f] = true
	}
	oldDB := testDB
	testDB = testDatabase{Fixes: dbFixes, Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	route := func(s string) WaypointArray {
		wps, err := parseWaypoints(s)
		if err != nil {
			t.Fatal(err)
		}
		return wps
	}
	// MIPP4 is charted with runway transitions; WEMAR1 has none, so an
	// arrival flying it gives no "runway_waypoints" either.
	mipp4 := STAR{
		Common:          route("MIPP LIZZI BEUTY/a9000 APPLE PROUD"),
		RunwayWaypoints: map[RunwayID]WaypointArray{"13": route("PROUD KRANN ETHYN"), "31": route("PROUD SNEDE")},
	}
	wemar1 := STAR{Common: route("WEMAR TOOLE GARDY")}
	testDB.Airports = map[ICAOAirportCode]testAirport{
		"KTST": {Id: "KTST", STARs: map[string]STAR{"MIPP4": mipp4, "WEMAR1": wemar1},
			Runways: []Runway{{Id: "13"}, {Id: "31"}}},
	}

	const transitions13, transitions31 = "PROUD KRANN ETHYN", "PROUD SNEDE"
	for _, tc := range []struct {
		name      string
		star      string
		waypoints string
		rwy13     string
		rwy31     string
		approach  RunwayID // the runway of the approach to expect
		want      string   // the error's advice; "" for no error
	}{
		{
			name:      "the STAR and a runway transition",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD KRANN ETHYN",
			want: `"waypoints" fly the MIPP4 STAR and its runway 13 transition as the CIFP charts it; ` +
				`drop them and give "spawn": "MIPP" and "waypoint_actions": {"BEUTY":"ho"} and "expect_runway": "13"`,
		},
		{
			name:      "the transition to the runway of the approach to expect",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD SNEDE",
			approach:  "31",
			want: `"waypoints" fly the MIPP4 STAR and its runway 31 transition as the CIFP charts it; ` +
				`drop them and give "spawn": "MIPP" and "waypoint_actions": {"BEUTY":"ho"}`,
		},
		{
			name:      "the transition to another runway than the approach's",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD SNEDE",
			approach:  "13",
		},
		{
			name:      "an action on the runway transition",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD SNEDE/spspAB",
			want:      `"waypoint_actions": {"BEUTY":"ho","SNEDE":"spspAB"} and "expect_runway": "31"`,
		},
		{
			name:      "partway along a runway transition",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD KRANN",
		},
		{
			name:      "the STAR as charted, runway transitions and all",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD",
			rwy13:     transitions13,
			rwy31:     transitions31,
			want: `"waypoints" and "runway_waypoints" fly the MIPP4 STAR as the CIFP charts it; ` +
				`drop them and give "spawn": "MIPP" and "waypoint_actions": {"BEUTY":"ho"}`,
		},
		{
			name:      "joining the STAR partway along it",
			star:      "MIPP4",
			waypoints: "BEUTY/a9000/ho APPLE PROUD",
			rwy13:     transitions13,
			rwy31:     transitions31,
			want:      `drop them and give "spawn": "BEUTY"`,
		},
		{
			name:      "a STAR the CIFP charts no runway transitions for",
			star:      "WEMAR1",
			waypoints: "WEMAR TOOLE/ho GARDY",
			want: `"waypoints" fly the WEMAR1 STAR as the CIFP charts it; ` +
				`drop them and give "spawn": "WEMAR" and "waypoint_actions": {"TOOLE":"ho"}`,
		},
		{
			name:      "an action where the runway transitions branch off goes on each",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD/spspAB",
			rwy13:     "PROUD/spspAB KRANN ETHYN",
			rwy31:     "PROUD/spspAB SNEDE",
			want:      `"waypoint_actions": {"BEUTY":"ho","PROUD":"spspAB"}`,
		},
		{
			name:      "an action at a shared fix on only one of the routes",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD/spspAB",
			rwy13:     transitions13,
			rwy31:     transitions31,
		},
		{
			name:      "no handoff, so it would pick up the one vice adds",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000 APPLE PROUD",
			rwy13:     transitions13,
			rwy31:     transitions31,
		},
		{
			name:      "runway transitions it would newly gain",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD",
		},
		{
			name:      "a restriction the CIFP leaves open",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE/a7000 PROUD",
			rwy13:     transitions13,
			rwy31:     transitions31,
		},
		{
			name:      "a fix the transition hasn't got",
			star:      "MIPP4",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE KRANN PROUD",
			rwy13:     transitions13,
			rwy31:     transitions31,
		},
		{
			name:      "an arrival that names no STAR",
			waypoints: "MIPP LIZZI BEUTY/a9000/ho APPLE PROUD",
			rwy13:     transitions13,
			rwy31:     transitions31,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var e util.ErrorLogger
			locate := func(s string) WaypointArray {
				return route(s).InitializeLocations(loc, 45, 0, false, &e)
			}
			ar := Arrival{STAR: tc.star, Airports: []ICAOAirportCode{"KTST"}, Waypoints: oneRoute(locate(tc.waypoints))}
			if tc.rwy13 != "" || tc.rwy31 != "" {
				ar.RunwayWaypoints = map[ICAOAirportCode]map[RunwayID]WaypointArray{
					"KTST": {"13": locate(tc.rwy13), "31": locate(tc.rwy31)},
				}
			}
			if e.HaveErrors() {
				t.Fatal(e.String())
			}

			ar.checkChartedSTARRoute(loc, 45, 0, tc.approach, &e)
			if tc.want == "" {
				if e.HaveErrors() {
					t.Errorf("unexpected error: %s", e.String())
				}
				return
			}
			advice := e.String()
			if !strings.Contains(advice, tc.want) {
				t.Errorf("expected advice %q; got: %s", tc.want, advice)
				return
			}

			// Following the advice must fly the hand-written routes: take the
			// STAR from the CIFP at the advised spawn, apply the advised
			// "waypoint_actions", and compare.
			_, after, ok := strings.Cut(advice, `"spawn": "`)
			if !ok {
				t.Fatalf("no spawn in the advice: %s", advice)
			}
			spawn := after[:strings.Index(after, `"`)]
			actions := make(map[string]string)
			if _, after, ok := strings.Cut(advice, `"waypoint_actions": `); ok {
				obj := after[:strings.Index(after, "}")+1]
				if err := json.Unmarshal([]byte(obj), &actions); err != nil {
					t.Fatalf("%s: %v", obj, err)
				}
			}

			var scratch util.ErrorLogger
			charted := Arrival{STAR: tc.star, Airports: ar.Airports, WaypointActions: actions}
			charted.takeSTARWaypoints(testLocator{}, spawn, &scratch)
			charted.eachRouteAndRunwayTransition(&scratch, func(wps WaypointArray) WaypointArray {
				return wps.InitializeLocations(loc, 45, 0, false, &scratch)
			})
			charted.addWaypointActions(spawn, 0, &scratch)
			if scratch.HaveErrors() {
				t.Fatal(scratch.String())
			}
			runway := tc.approach
			if _, after, ok := strings.Cut(advice, `"expect_runway": "`); ok {
				if tc.approach != "" {
					t.Errorf("advice gives \"expect_runway\" with an approach to expect: %s", advice)
				}
				runway = RunwayID(after[:strings.Index(after, `"`)])
			}
			flown := charted.Route("KTST")
			if runway != "" {
				flown = charted.runwayRoute("KTST", runway)
			}
			if !flown.sameRoute(ar.Route("KTST")) {
				t.Errorf("the advice flies %q, not the route's %q", flown.Encode(), ar.Route("KTST").Encode())
			}
			if runway == "" && !sameRunwayTransitions(ar.RunwayWaypoints, charted.RunwayWaypoints, WaypointArray.sameRoute) {
				t.Errorf("the advice's runway transitions differ from \"runway_waypoints\"")
			}
		})
	}

	// "is_star" defaults to true, which checks hand-written waypoints against
	// the CIFP's STARs; false allows them to match one, named or not.
	for _, tc := range []struct {
		name   string
		star   string
		isSTAR *bool
		want   string // the error reported; none if empty
	}{
		{name: "names the STAR, unset", star: "WEMAR1", want: "as the CIFP charts it"},
		{name: "names the STAR, true", star: "WEMAR1", isSTAR: new(true), want: "as the CIFP charts it"},
		{name: "names the STAR, false", star: "WEMAR1", isSTAR: new(false)},
		{name: "names no STAR, unset", want: "follow the WEMAR1 STAR"},
		{name: "names no STAR, true", isSTAR: new(true), want: "follow the WEMAR1 STAR"},
		{name: "names no STAR, false", isSTAR: new(false)},
		{name: "names another STAR, unset", star: "MIPP4", want: `"star" is MIPP4`},
		{name: "names another STAR, true", star: "MIPP4", isSTAR: new(true), want: `"star" is MIPP4`},
		{name: "names another STAR, false", star: "MIPP4", isSTAR: new(false)},
	} {
		var e util.ErrorLogger
		ar := Arrival{STAR: tc.star, IsSTAR: tc.isSTAR, Waypoints: oneRoute(route("WEMAR TOOLE/ho GARDY")),
			Airports: []ICAOAirportCode{"KTST"}, InitialController: "1T",
			InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		ar.Finalize(loc, 45, 0, map[ICAOAirportCode]*Airport{"KTST": {}},
			map[ControlPosition]*Controller{"1T": {Position: "1T"}}, func(string) bool { return true }, &e)
		if got := e.String(); e.HaveErrors() != (tc.want != "") || !strings.Contains(got, tc.want) {
			t.Errorf("%s: got errors %q, want %q", tc.name, got, tc.want)
		}
		if ar.IsSTAR == nil {
			t.Errorf("%s: IsSTAR still nil after Finalize", tc.name)
		}
	}
}

// TestArrivalWaypointActions covers "waypoint_actions" on an arrival that
// takes its route from the CIFP: where the actions land, what is rejected,
// and that the STAR in the database is left as it was.
func TestArrivalWaypointActions(t *testing.T) {
	fixes := []string{"MIPP", "LIZZI", "BEUTY", "APPLE", "PROUD", "KRANN", "ETHYN", "SNEDE", "XYZ"}
	loc := declinationLocator{testLocator{}, map[string]float32{"XYZ": 11}}
	dbFixes := make(map[string]bool)
	for i, f := range fixes {
		p := math.Point2LL{float32(-73 - i), float32(40 + i)}
		loc.testLocator[f] = p
		dbFixes[f] = true
	}
	oldDB := testDB
	testDB = testDatabase{Fixes: dbFixes, Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	route := func(s string) WaypointArray {
		wps, err := parseWaypoints(s)
		if err != nil {
			t.Fatal(err)
		}
		return wps
	}

	mipp4 := STAR{
		Common:          route("MIPP LIZZI BEUTY APPLE PROUD"),
		RunwayWaypoints: map[RunwayID]WaypointArray{"13": route("PROUD KRANN ETHYN"), "31": route("PROUD SNEDE")},
	}
	testDB.Airports = map[ICAOAirportCode]testAirport{
		"KTST": {Id: "KTST", STARs: map[string]STAR{"MIPP4": mipp4}, Runways: []Runway{{Id: "13"}, {Id: "31"}}},
	}

	scenarioAirports := map[ICAOAirportCode]*Airport{"KTST": {}}
	controlPositions := map[ControlPosition]*Controller{"1T": {Position: "1T"}, "C35": {Position: "C35"}}

	const baseline = "MIPP/star _handoff/ho/star LIZZI/star BEUTY/star APPLE/star PROUD/star"
	for _, tc := range []struct {
		name    string
		spawn   string // "" for MIPP, the start of the transition in
		actions map[string]string
		want    string // encoded route; "" to keep the baseline
		want13  string // encoded runway 13 transition; "" for the STAR's own
		want31  string
		err     string
	}{
		{
			name: "no actions gets the automatic handoff",
			want: baseline,
		},
		{
			name:    "a handoff of its own replaces the automatic one",
			actions: map[string]string{"BEUTY": "ho"},
			want:    "MIPP/star LIZZI/star BEUTY/ho/star APPLE/star PROUD/star",
		},
		{
			name:    "handing off to a virtual controller also replaces it",
			actions: map[string]string{"LIZZI": "hoC35"},
			want:    "MIPP/star LIZZI/hoC35/star BEUTY/star APPLE/star PROUD/star",
		},
		{
			name:    "several actions at a fix",
			actions: map[string]string{"BEUTY": "ho/spspABC"},
			want:    "MIPP/star LIZZI/star BEUTY/ho/spspABC/star APPLE/star PROUD/star",
		},
		{
			name:    "comma-separated actions are rejected",
			actions: map[string]string{"BEUTY": "ho,spspABC"},
			err:     "not commas",
		},
		{
			name:    "an action on a fix past the runway split",
			actions: map[string]string{"KRANN": "h090"},
			want13:  "PROUD/star KRANN/h090/star ETHYN/star",
		},
		{
			name:    "spawning on a runway transition",
			spawn:   "KRANN",
			actions: map[string]string{"ETHYN": "ho"},
			want:    "KRANN/star ETHYN/ho/star",
			want13:  "PROUD/star KRANN/star ETHYN/ho/star",
		},
		{
			name:    "an action where the runway transitions branch off goes on each",
			actions: map[string]string{"PROUD": "ho"},
			want:    "MIPP/star LIZZI/star BEUTY/star APPLE/star PROUD/ho/star",
			want13:  "PROUD/ho/star KRANN/star ETHYN/star",
			want31:  "PROUD/ho/star SNEDE/star",
		},
		{
			name:    "a fix on no route at all",
			actions: map[string]string{"NOPE": "ho"},
			err:     "NOPE is not in the route",
		},
		{
			name:    "/flyover marks the fix flown over",
			actions: map[string]string{"BEUTY": "flyover"},
			want:    "MIPP/star _handoff/ho/star LIZZI/star BEUTY/flyover/star APPLE/star PROUD/star",
		},
		{
			name:    "/ld turns at the fix, so its flag lands on the next one",
			actions: map[string]string{"BEUTY": "ld"},
			want:    "MIPP/star _handoff/ho/star LIZZI/star BEUTY/star/ld APPLE/star PROUD/star",
		},
		{
			name:    "a turn past the runway split",
			actions: map[string]string{"KRANN": "rd"},
			want13:  "PROUD/star KRANN/star/rd ETHYN/star",
		},
		{
			name:    "a turn at a fix that ends the route",
			actions: map[string]string{"PROUD": "ld"},
			err:     "no following fix to turn to",
		},
		{
			name:    "a property the CIFP route owns",
			actions: map[string]string{"BEUTY": "iaf"},
			err:     "only actions",
		},
		{
			name:    "/delete is",
			actions: map[string]string{"PROUD": "delete"},
			want:    "MIPP/star _handoff/ho/star LIZZI/star BEUTY/star APPLE/star PROUD/delete/star",
			want13:  "PROUD/delete/star KRANN/star ETHYN/star",
			want31:  "PROUD/delete/star SNEDE/star",
		},
		{
			name:    "a key with a trigger",
			actions: map[string]string{"BEUTY/@a5000+": "ho"},
			err:     "triggers go in the value",
		},
		{
			name:    "an unknown controller on the arrival's own route",
			actions: map[string]string{"BEUTY": "hoZZZ"},
			err:     "No controller found with id",
		},
		{
			name:    "an unknown controller past the runway split",
			actions: map[string]string{"KRANN": "hoZZZ"},
			err:     "No controller found with id",
		},
		{
			name:    "an offset along a leg",
			actions: map[string]string{"BEUTY@0.5": "ho"},
			want:    "MIPP/star LIZZI/star BEUTY/star _BEUTY-APPLE@0.5/ho/star APPLE/star PROUD/star",
		},
		{
			name:    "an offset past the runway split",
			actions: map[string]string{"KRANN@0.5": "h090"},
			want13:  "PROUD/star KRANN/star _KRANN-ETHYN@0.5/h090/star ETHYN/star",
		},
		{
			// The arrival's own route ends at PROUD, so the point is only on
			// the transitions--and in a different place on each, since they
			// run to different fixes. It is still the arrival's handoff, so
			// the automatic one goes away.
			name:    "an offset where the runway transitions branch off",
			actions: map[string]string{"PROUD@0.5": "ho"},
			want:    "MIPP/star LIZZI/star BEUTY/star APPLE/star PROUD/star",
			want13:  "PROUD/star _PROUD-KRANN@0.5/ho/star KRANN/star ETHYN/star",
			want31:  "PROUD/star _PROUD-SNEDE@0.5/ho/star SNEDE/star",
		},
		{
			// The same for a handoff at a fix only one of the transitions has.
			name:    "a handoff on a runway transition alone",
			actions: map[string]string{"KRANN": "hoC35"},
			want:    "MIPP/star LIZZI/star BEUTY/star APPLE/star PROUD/star",
			want13:  "PROUD/star KRANN/hoC35/star ETHYN/star",
		},
		{
			// The handoff would go exactly where the offset puts its point, so
			// that point takes it rather than the route carrying two waypoints
			// in one place.
			name:    "an offset halfway along the first leg takes the handoff",
			actions: map[string]string{"MIPP@0.5": "spspABC"},
			want: "MIPP/star _MIPP-LIZZI@0.5/ho/spspABC/star LIZZI/star BEUTY/star " +
				"APPLE/star PROUD/star",
		},
		{
			name:    "an offset on the first leg keeps the handoff ahead of it",
			actions: map[string]string{"MIPP@0.6": "spspABC"},
			want: "MIPP/star _handoff/ho/star _MIPP-LIZZI@0.6/spspABC/star LIZZI/star BEUTY/star " +
				"APPLE/star PROUD/star",
		},
		{
			// Halfway from the spawn point to LIZZI is 0.66 of MIPP's leg, but
			// float32 makes it 0.65999997; the offset still takes the handoff
			// rather than the two landing a foot apart.
			name:    "an offset at the midpoint the spawn offset can't name exactly",
			spawn:   "MIPP@0.32",
			actions: map[string]string{"MIPP@0.66": "spspABC"},
			want: "_MIPP/star _MIPP-LIZZI@0.66/ho/spspABC/star LIZZI/star BEUTY/star " +
				"APPLE/star PROUD/star",
		},
		{
			name:    "an offset at a fix that ends every route it is on",
			spawn:   "KRANN",
			actions: map[string]string{"ETHYN@0.5": "ho"},
			err:     "no following fix to measure the offset to",
		},
		{
			name:    "an offset at a fix on no route at all",
			actions: map[string]string{"NOPE@0.5": "ho"},
			err:     "NOPE is not in the route",
		},
		{
			// The points put along a runway transition are checked along with
			// the fixes the CIFP gives it.
			name:    "a handoff at an offset to an unknown controller",
			actions: map[string]string{"KRANN@0.5": "hoZZZ"},
			err:     "No controller found with id",
		},
		{
			name:    "an offset whose actions don't parse",
			actions: map[string]string{"BEUTY@0.5": "zzz"},
			err:     "unknown fix modifier",
		},
		{
			name:    "an offset that isn't a number",
			actions: map[string]string{"BEUTY@nan": "ho"},
			err:     "must be greater than 0 and less than 1",
		},
		{
			// The offset is measured along the leg the CIFP charts, not along
			// what is left of it after the arrival spawns partway down it.
			name:    "an offset at the fix the arrival spawns along",
			spawn:   "MIPP@0.3",
			actions: map[string]string{"MIPP@0.6": "ho"},
			want:    "_MIPP/star _MIPP-LIZZI@0.6/ho/star LIZZI/star BEUTY/star APPLE/star PROUD/star",
		},
		{
			name:    "an offset behind the point the arrival spawns at",
			spawn:   "MIPP@0.6",
			actions: map[string]string{"MIPP@0.3": "ho"},
			err:     "never reaches this point",
		},
		{
			name:    "an offset at the point the arrival spawns at",
			spawn:   "MIPP@0.6",
			actions: map[string]string{"MIPP@0.6": "ho"},
			err:     "the arrival spawns at this point",
		},
		{
			name:  "a spawn offset out of range",
			spawn: "MIPP@1.5",
			err:   `"spawn" offset "1.5": must be at least 0 and less than 1`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var e util.ErrorLogger
			arr := Arrival{STAR: "MIPP4", SpawnWaypoint: util.Select(tc.spawn == "", "MIPP", tc.spawn),
				WaypointActions:   tc.actions,
				InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
			arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
				func(string) bool { return true }, &e)

			if tc.err != "" {
				if !strings.Contains(e.String(), tc.err) {
					t.Errorf("expected an error matching %q; got: %s", tc.err, e.String())
				}
				return
			}
			if e.HaveErrors() {
				t.Fatalf("unexpected errors: %s", e.String())
			}

			want := util.Select(tc.want == "", baseline, tc.want)
			if got := arr.Route("KTST").Encode(); got != want {
				t.Errorf("route = %q, want %q", got, want)
			}
			for rwy, want := range map[RunwayID]string{
				"13": util.Select(tc.want13 == "", "PROUD/star KRANN/star ETHYN/star", tc.want13),
				"31": util.Select(tc.want31 == "", "PROUD/star SNEDE/star", tc.want31),
			} {
				if got := arr.RunwayWaypoints["KTST"][rwy].Encode(); got != want {
					t.Errorf("runway %s = %q, want %q", rwy, got, want)
				}
			}
		})
	}

	// A heading action that tracks a navaid's radial has to be located along
	// with the rest of the route, so the actions go on before the locations
	// are resolved.
	t.Run("an action naming a fix of its own is located", func(t *testing.T) {
		var e util.ErrorLogger
		arr := Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP",
			WaypointActions:   map[string]string{"APPLE": "tXYZ-R090", "KRANN": "tXYZ-R090"},
			InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
			func(string) bool { return true }, &e)
		if e.HaveErrors() {
			t.Fatalf("unexpected errors: %s", e.String())
		}

		for fix, wps := range map[string]WaypointArray{
			"APPLE": arr.Route("KTST"),
			"KRANN": arr.RunwayWaypoints["KTST"]["13"],
		} {
			i := slices.IndexFunc(wps, func(wp Waypoint) bool { return wp.Fix == fix })
			if i == -1 {
				t.Fatalf("%s not in %s", fix, wps.Encode())
			}
			h := wps[i].ActionGroups()[0].Actions.Heading
			if h.FixLocation != loc.testLocator["XYZ"] {
				t.Errorf("%s: radial fix at %v, want %v", fix, h.FixLocation, loc.testLocator["XYZ"])
			}
			if h.FixVariation != 11 {
				t.Errorf("%s: radial variation %v, want the station's 11", fix, h.FixVariation)
			}
		}
	})

	t.Run("an offset point is interpolated along the leg", func(t *testing.T) {
		var e util.ErrorLogger
		arr := Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP",
			WaypointActions:   map[string]string{"BEUTY@0.25": "ho"},
			InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
			func(string) bool { return true }, &e)
		if e.HaveErrors() {
			t.Fatalf("unexpected errors: %s", e.String())
		}

		route := arr.Route("KTST")
		i := slices.IndexFunc(route, func(wp Waypoint) bool { return wp.Fix == "_BEUTY-APPLE@0.25" })
		if i == -1 {
			t.Fatalf("no offset point in %s", route.Encode())
		}
		want := math.Point2LL(math.Lerp2f(0.25, loc.testLocator["BEUTY"], loc.testLocator["APPLE"]))
		if got := route[i].Location; !samePosition(got, want) {
			t.Errorf("location %s, want %s", got.DDString(), want.DDString())
		}
	})

	// The automatic handoff is made halfway along the first charted leg; a
	// point put on that leg by "waypoint_actions" mustn't draw it in.
	t.Run("the automatic handoff ignores points put on the first leg", func(t *testing.T) {
		var e util.ErrorLogger
		arr := Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP",
			WaypointActions:   map[string]string{"MIPP@0.1": "spspABC"},
			InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
			func(string) bool { return true }, &e)
		if e.HaveErrors() {
			t.Fatalf("unexpected errors: %s", e.String())
		}

		route := arr.Route("KTST")
		i := slices.IndexFunc(route, func(wp Waypoint) bool { return wp.Fix == "_handoff" })
		if i == -1 {
			t.Fatalf("no handoff point in %s", route.Encode())
		}
		want := math.Point2LL(math.Lerp2f(0.5, loc.testLocator["MIPP"], loc.testLocator["LIZZI"]))
		if got := route[i].Location; !samePosition(got, want) {
			t.Errorf("handoff at %s, want %s", got.DDString(), want.DDString())
		}
	})

	// KOTH's MIPP4 leaves BEUTY for SIDEY where KTST's goes on to APPLE.
	twoAirports := func(t *testing.T) map[ICAOAirportCode]*Airport {
		loc.testLocator["SIDEY"] = math.Point2LL{-75.5, 42.5}
		testDB.Fixes["SIDEY"] = true
		testDB.Airports["KOTH"] = testAirport{Id: "KOTH",
			STARs: map[string]STAR{"MIPP4": {Common: route("MIPP LIZZI BEUTY SIDEY")}}}
		t.Cleanup(func() { delete(testDB.Airports, "KOTH") })
		return map[ICAOAirportCode]*Airport{"KTST": {}, "KOTH": {}}
	}

	t.Run("a handoff on one airport's route leaves the automatic one on the others", func(t *testing.T) {
		airports := twoAirports(t)
		var e util.ErrorLogger
		arr := Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP", Airports: []ICAOAirportCode{"KOTH", "KTST"},
			WaypointActions:   map[string]string{"APPLE": "ho"},
			InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, airports, controlPositions, func(string) bool { return true }, &e)
		if e.HaveErrors() {
			t.Fatalf("unexpected errors: %s", e.String())
		}

		for icao, want := range map[ICAOAirportCode]string{
			"KTST": "MIPP/star LIZZI/star BEUTY/star APPLE/ho/star PROUD/star",
			"KOTH": "MIPP/star _handoff/ho/star LIZZI/star BEUTY/star SIDEY/star",
		} {
			if got := arr.Route(icao).Encode(); got != want {
				t.Errorf("%s: route = %q, want %q", icao, got, want)
			}
		}
	})

	t.Run("a spawn offset on legs that differ between airports", func(t *testing.T) {
		airports := twoAirports(t)
		var e util.ErrorLogger
		arr := Arrival{STAR: "MIPP4", SpawnWaypoint: "BEUTY@0.5", Airports: []ICAOAirportCode{"KOTH", "KTST"},
			InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, airports, controlPositions, func(string) bool { return true }, &e)
		if want := "the routes leave BEUTY on different legs (KOTH to SIDEY, KTST to APPLE)"; !strings.Contains(e.String(), want) {
			t.Errorf("expected an error containing %q; got: %s", want, e.String())
		}
	})

	// No point between the fixes of a DME arc is on it, so there is nowhere
	// along the first leg to put the handoff; it is made where the arrival
	// spawns instead.
	t.Run("the arrival joins the STAR on a DME arc", func(t *testing.T) {
		old := testDB.Airports["KTST"].STARs["MIPP4"]
		testDB.Airports["KTST"].STARs["MIPP4"] = STAR{
			Common:          route("MIPP/larc80XYZ LIZZI BEUTY APPLE PROUD"),
			RunwayWaypoints: mipp4.RunwayWaypoints,
		}
		t.Cleanup(func() { testDB.Airports["KTST"].STARs["MIPP4"] = old })

		var e util.ErrorLogger
		arr := Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP",
			InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
			func(string) bool { return true }, &e)
		if e.HaveErrors() {
			t.Fatalf("unexpected errors: %s", e.String())
		}

		want := "MIPP/larc80XYZ/ho/star LIZZI/star BEUTY/star APPLE/star PROUD/star"
		if got := arr.Route("KTST").Encode(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	// The spawn point keeps the fix's altitude and speed restrictions: the
	// aircraft is put on the leg past the fix, not given a clean slate.
	t.Run("a spawn offset keeps the fix's restrictions", func(t *testing.T) {
		old := testDB.Airports["KTST"].STARs["MIPP4"]
		testDB.Airports["KTST"].STARs["MIPP4"] = STAR{
			Common:          route("MIPP/a11000+/s250 LIZZI BEUTY APPLE PROUD"),
			RunwayWaypoints: mipp4.RunwayWaypoints,
		}
		t.Cleanup(func() { testDB.Airports["KTST"].STARs["MIPP4"] = old })

		var e util.ErrorLogger
		arr := Arrival{STAR: "MIPP4", SpawnWaypoint: "MIPP@0.4",
			InitialController: "1T", InitialAltitudes: []int{11000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
			func(string) bool { return true }, &e)
		if e.HaveErrors() {
			t.Fatalf("unexpected errors: %s", e.String())
		}

		spawn := arr.Route("KTST")[0]
		if spawn.Fix != "_MIPP" {
			t.Fatalf("spawn point is %q in %s", spawn.Fix, arr.Route("KTST").Encode())
		}
		if ar := spawn.AltitudeRestriction(); ar == nil || ar.Range[0] != 11000 {
			t.Errorf("spawn altitude restriction %v, want 11000+", ar)
		}
		if sr := spawn.SpeedRestriction(); sr == nil || sr.Range[1] != 250 {
			t.Errorf("spawn speed restriction %v, want 250", sr)
		}
		want := math.Point2LL(math.Lerp2f(0.4, loc.testLocator["MIPP"], loc.testLocator["LIZZI"]))
		if got := spawn.Location; !samePosition(got, want) {
			t.Errorf("spawn at %s, want %s", got.DDString(), want.DDString())
		}
	})

	// Actions are added to a copy of the CIFP's route: writing through to the
	// database would give every other arrival on the STAR the same ones.
	t.Run("the STAR in the database is untouched", func(t *testing.T) {
		star := testDB.Airports["KTST"].STARs["MIPP4"]
		for _, wps := range []WaypointArray{star.Common, star.RunwayWaypoints["13"],
			star.RunwayWaypoints["31"]} {
			for _, wp := range wps {
				if len(wp.ActionGroups()) > 0 {
					t.Errorf("%s picked up %s", wp.Fix, WaypointArray{wp}.Encode())
				}
			}
		}
	})

	t.Run("not allowed with waypoints of its own", func(t *testing.T) {
		var e util.ErrorLogger
		arr := Arrival{STAR: "MIPP4", Waypoints: oneRoute(route("MIPP LIZZI BEUTY APPLE PROUD")),
			Airports: []ICAOAirportCode{"KTST"}, WaypointActions: map[string]string{"BEUTY": "ho"},
			InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
		arr.Finalize(loc, 45, 0, scenarioAirports, controlPositions,
			func(string) bool { return true }, &e)

		if !strings.Contains(e.String(), "applies only to a route taken from the CIFP") {
			t.Errorf("didn't get the expected error; got: %s", e.String())
		}
	})
}

// An arrival holds at its "holding_fix", which must be a fix on its route
// past the spawn point that it reaches before the route assigns a heading.
// Without one, it holds at the first fix past the spawn point, even one
// after its handoff.
func TestArrivalHoldingFix(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Fixes: map[string]bool{"HAYED": true, "RACKI": true, "PENNS": true}}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route, holdingFix string
		want              string // the holding fix after resolving it
		err               string
	}{
		{route: "HAYED RACKI PENNS", want: "RACKI"},
		{route: "HAYED/ho RACKI PENNS", want: "RACKI"},
		{route: "N040.00.00.000,W074.00.00.000 N040.10.00.000,W074.10.00.000/ho RACKI PENNS", want: "RACKI"},
		{route: "HAYED/h090 RACKI PENNS"},
		{route: "HAYED RACKI PENNS", holdingFix: "PENNS", want: "PENNS"},
		{route: "HAYED/ho RACKI PENNS", holdingFix: "PENNS", want: "PENNS"},
		{route: "HAYED RACKI PENNS", holdingFix: "SWEET", err: `"holding_fix" "SWEET" isn't on the arrival's route`},
		{route: "HAYED RACKI PENNS", holdingFix: "HAYED", err: `"holding_fix" "HAYED" is where the arrival spawns`},
		{route: "HAYED N040.10.00.000,W074.10.00.000 PENNS", holdingFix: "N040.10.00.000,W074.10.00.000",
			err: "isn't a published fix or navaid"},
		{route: "HAYED RACKI/h090 PENNS", holdingFix: "PENNS",
			err: `"holding_fix" "PENNS" is after RACKI, where the route assigns a heading`},
	} {
		wps, err := parseWaypoints(tc.route)
		if err != nil {
			t.Fatalf("%s: %v", tc.route, err)
		}
		ar := Arrival{Waypoints: oneRoute(wps), HoldingFix: tc.holdingFix}
		var e util.ErrorLogger
		ar.resolveHoldingFix(testLocator{}, &e)
		if tc.err != "" {
			if !strings.Contains(e.String(), tc.err) {
				t.Errorf("%s holding at %q: errors %q, expected %q", tc.route, tc.holdingFix, e.String(), tc.err)
			}
		} else if e.HaveErrors() {
			t.Errorf("%s holding at %q: unexpected errors %s", tc.route, tc.holdingFix, e.String())
		} else if ar.HoldingFix != tc.want {
			t.Errorf("%s holding at %q: resolved to %q, expected %q", tc.route, tc.holdingFix, ar.HoldingFix, tc.want)
		}
	}
}

func TestHistoricalArrivalValidation(t *testing.T) {
	old := testDB
	t.Cleanup(func() { testDB = old })
	loc := testLocator{"FIRST": {-93, 45}, "SECOND": {-93.1, 45}, "THIRD": {-93.2, 45}, "FOURTH": {-93.3, 45}, "FAR": {-80, 25}}
	wps := WaypointArray{{Fix: "FIRST"}, {Fix: "SECOND"}, {Fix: "THIRD"}, {Fix: "FOURTH"}}
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{"KTST": {Id: "KTST", STARs: map[string]STAR{"CURRENT1": {Common: wps}}}}, Fixes: map[string]bool{"FIRST": true, "SECOND": true, "THIRD": true, "FOURTH": true, "FAR": true}}
	airports := map[ICAOAirportCode]*Airport{"KTST": {}}
	controls := map[ControlPosition]*Controller{"1T": {}}
	for _, tc := range []struct {
		name string
		edit func(*Arrival)
		want string
	}{
		{"retired explicit route", func(*Arrival) {}, ""},
		{"normal scenario remains strict", func(a *Arrival) { a.HistoricalProcedure = false }, `isn't charted`},
		{"still needs explicit route for retired STAR", func(a *Arrival) {
			a.Waypoints = util.OneOf[WaypointArray, map[ICAOAirportCode]WaypointArray]{}
			a.SpawnWaypoint = "FIRST"
		}, `STAR "RETIRED1" not available`},
		{"unknown waypoint", func(a *Arrival) { (*a.Waypoints.A)[1].Fix = "UNKNOWN" }, "unable to locate waypoint"},
		{"implausible leg", func(a *Arrival) { (*a.Waypoints.A)[1].Fix = "FAR" }, "suspiciously far"},
		{"missing speed", func(a *Arrival) { a.InitialSpeed = MakeIAS(0) }, "initial_speed"},
		{"missing altitude", func(a *Arrival) { a.InitialAltitudes = nil }, "initial_altitude"},
		{"unknown controller", func(a *Arrival) { a.InitialController = "NONE" }, "initial_controller"},
		{"missing airport", func(a *Arrival) { a.Airports = nil }, "name the airports"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := Arrival{HistoricalProcedure: true, STAR: "RETIRED1", Waypoints: oneRoute(append(WaypointArray(nil), wps...)), Airports: []ICAOAirportCode{"KTST"}, InitialController: "1T", InitialAltitudes: []int{10000}, InitialSpeed: MakeIAS(250)}
			tc.edit(&a)
			var e util.ErrorLogger
			a.Finalize(loc, 45, 0, airports, controls, func(string) bool { return true }, &e)
			if tc.want == "" {
				if e.HaveErrors() {
					t.Fatal(e.String())
				}
				for _, wp := range a.Route("KTST") {
					if !wp.OnSTAR() {
						t.Fatal("manual STAR marker lost")
					}
					if wp.Location == (math.Point2LL{}) {
						t.Fatal("waypoint not resolved")
					}
				}
			} else if !strings.Contains(e.String(), tc.want) {
				t.Fatalf("expected %q; got %s", tc.want, e.String())
			}
		})
	}
}

// An arrival's "waypoints" and its "runway_waypoints" are both routes a
// scenario writes by hand, so either can name only airways and be left empty
// once takeAirways has had them.
func TestArrivalAllAirwayRouteReportsRatherThanPanics(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{
		Airports: map[ICAOAirportCode]testAirport{"KJFK": {Id: "KJFK", LocalCode: "JFK"}},
		Airways:  map[string][]Airway{"J80": nil, "J81": nil},
	}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct{ waypoints, runwayWaypoints string }{
		{"J80", "ROBER CAMRN"},
		{"J80 J81", "ROBER CAMRN"},
		{"CAMRN ROBER", "J80 J81"},
	} {
		wps, err := parseWaypoints(tc.waypoints)
		if err != nil {
			t.Errorf("%s: %v", tc.waypoints, err)
			continue
		}
		rwps, err := parseWaypoints(tc.runwayWaypoints)
		if err != nil {
			t.Errorf("%s: %v", tc.runwayWaypoints, err)
			continue
		}

		ar := Arrival{
			Airports:  []ICAOAirportCode{"KJFK"},
			Waypoints: oneRoute(wps),
			RunwayWaypoints: map[ICAOAirportCode]map[RunwayID]WaypointArray{
				"KJFK": {"31L": rwps},
			},
		}
		var e util.ErrorLogger
		ar.Finalize(testLocator{}, 60, 0, nil, nil, func(string) bool { return true }, &e)

		if !e.HaveErrors() {
			t.Errorf("%q / %q: expected an error, got none", tc.waypoints, tc.runwayWaypoints)
		}
	}
}

// oneRoute gives an arrival the route into every airport it serves.
func oneRoute(wps WaypointArray) util.OneOf[WaypointArray, map[ICAOAirportCode]WaypointArray] {
	return util.OneOf[WaypointArray, map[ICAOAirportCode]WaypointArray]{A: &wps}
}
