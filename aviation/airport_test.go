// aviation/airport_test.go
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

func TestTrafficRouteSetUnmarshal(t *testing.T) {
	var ts TrafficRouteSet
	if err := json.Unmarshal([]byte(`"MERIT ROBUC3"`), &ts); err != nil {
		t.Fatalf("bare string: %v", err)
	}
	if len(ts) != 1 || ts[0].Route != "MERIT ROBUC3" || ts[0].Aircraft != 0 {
		t.Errorf("bare string gave %+v", ts)
	}

	if err := json.Unmarshal([]byte(`[
		{"route": "ELVAE WHITE Q409 CUUDA3", "aircraft": "jet"},
		{"route": "DIALO V276 SIE", "aircraft": ["prop", "turboprop"]}
	]`), &ts); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(ts) != 2 || ts[0].Aircraft != AircraftClassHeavyJet|AircraftClassNonheavyJet ||
		ts[1].Aircraft != AircraftClassProp|AircraftClassTurboprop {
		t.Errorf("list gave %+v", ts)
	}
}

func TestTrafficRouteSetRoutes(t *testing.T) {
	seedTestPerformance(t)

	ts := TrafficRouteSet{
		{Route: "JETRT", Aircraft: AircraftClassHeavyJet | AircraftClassNonheavyJet},
		{Route: "SLOWRT", Aircraft: AircraftClassProp | AircraftClassTurboprop},
		{Route: "ANYRT"},
	}
	for _, tc := range []struct {
		acType string
		want   []string
	}{
		{"B738", []string{"JETRT", "ANYRT"}},
		{"C172", []string{"SLOWRT", "ANYRT"}},
		{"ZZZZ", []string{"ANYRT"}},
	} {
		if got := ts.Routes(testLocator{}, tc.acType); !slices.Equal(got, tc.want) {
			t.Errorf("Routes(testLocator{}, %s) = %v, want %v", tc.acType, got, tc.want)
		}
	}
}

func TestExitRoutesUnmarshal(t *testing.T) {
	var er ExitRoutes
	if err := json.Unmarshal([]byte(`{"sid": "LGA7", "cleared_altitude": 5000}`), &er); err != nil {
		t.Fatalf("single route: %v", err)
	}
	if len(er) != 1 || er[0].SID != "LGA7" || er[0].ClearedAltitude != 5000 || er[0].Aircraft != 0 {
		t.Errorf("single route gave %+v", er[0])
	}

	if err := json.Unmarshal([]byte(`[
		{"sid": "LGA7", "cleared_altitude": 2000, "aircraft": ["prop", "turboprop"]},
		{"sid": "LGA7", "cleared_altitude": 4000}
	]`), &er); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(er) != 2 || er[0].Aircraft != AircraftClassProp|AircraftClassTurboprop ||
		er[1].Aircraft != 0 || er[1].ClearedAltitude != 4000 {
		t.Errorf("list gave %+v, %+v", er[0], er[1])
	}
}

func TestExitRoutesForAircraft(t *testing.T) {
	seedTestPerformance(t)

	slow := &ExitRoute{ClearedAltitude: 2000, Aircraft: AircraftClassProp | AircraftClassTurboprop}
	heavy := &ExitRoute{ClearedAltitude: 4000, Aircraft: AircraftClassHeavyJet}
	er := ExitRoutes{slow, heavy}

	for _, tc := range []struct {
		acType string
		want   *ExitRoute
	}{
		{"C172", slow},
		{"DH8D", slow},
		{"B77W", heavy},
		{"B738", nil}, // nonheavy jets have nowhere to go
		{"ZZZZ", nil},
	} {
		if got := er.ForAircraft(testLocator{}, tc.acType); got != tc.want {
			t.Errorf("ForAircraft(testLocator{}, %s) = %+v, want %+v", tc.acType, got, tc.want)
		}
	}

	// A route with no "aircraft" takes everything that is left.
	any := &ExitRoute{ClearedAltitude: 5000}
	if got := append(er, any).ForAircraft(testLocator{}, "B738"); got != any {
		t.Errorf("catch-all route: got %+v, want %+v", got, any)
	}

	routes := ExitRoutesForAircraft(testLocator{}, map[ExitID]ExitRoutes{"NORTH": er, "SOUTH": {any}}, "B738")
	if len(routes) != 1 || routes["SOUTH"] != any {
		t.Errorf("exits with no route for the aircraft should drop out; got %+v", routes)
	}
}

// A misspelled member must be reported as such however the routes are given.
func TestExitRoutesCheckJSONErrors(t *testing.T) {
	for _, js := range []string{
		`{"clered_altitude": 5000}`,
		`[{"sid": "LGA7", "cleared_altitude": 5000}, {"clered_altitude": 5000}]`,
	} {
		var value any
		if err := json.Unmarshal([]byte(js), &value); err != nil {
			t.Fatalf("%s: %v", js, err)
		}

		var e util.ErrorLogger
		var er ExitRoutes
		er.CheckJSONErrors(value, &e)
		if !strings.Contains(e.String(), "clered_altitude") {
			t.Errorf("%s: got errors %q, expected the misspelled member to be named", js, e.String())
		}
	}
}

func TestRouteReachesExit(t *testing.T) {
	wps := func(fixes ...string) WaypointArray {
		return util.MapSlice(fixes, func(f string) Waypoint { return Waypoint{Fix: f} })
	}

	oldDB := testDB
	testDB = testDatabase{
		Airways: make(map[string][]Airway),
		Airports: map[ICAOAirportCode]testAirport{
			"KEWR": {SIDs: map[string]SID{
				"CUTTN3": { // the scenario declares the stale CUTTN2
					Common:             wps("ZORRO", "HANKO"),
					EnrouteTransitions: map[string]WaypointArray{"MGM": wps("ZORRO", "HANKO", "CUTTN", "MGM")},
				},
			}},
		},
	}
	t.Cleanup(func() { testDB = oldDB })

	ap := &Airport{
		DepartureRoutes: map[RunwayID]map[ExitID]ExitRoutes{
			"22R": {
				"WHITE": {{SID: "PORTT4"}},
				"HANKO": {{SID: "CUTTN2"}},
				"BNA":   {{SID: "PENCL2"}},
				"OCN.D": {{}},
			},
		},
	}

	for _, tc := range []struct {
		route string
		want  bool
	}{
		{"KEWR ELVAE NECCK WHITE Q409 CRPLR", true}, // exit fix mid-route
		{"CUTTN2 CUTTN MGM MEI", true},              // resumes past the exit on the SID's path
		{"KEWR CUTTN J75 MGM", true},                // same, with no SID token at all
		{"CUTTN2 KEWR CUTTN MGM MEI", true},         // the airport's id behind the SID token
		{"CUTTN2 ZORRO V1 MGM", true},               // leaves the SID before the exit; it lies ahead
		{"CUTTN2 IGB MEI", false},                   // names the SID but never touches its charted path
		{"OCN V23 LAX", true},                       // suffixed exit id
		{"KEWR DIALO V276 SIE", false},              // no exit anywhere
		{"KATL PENCL2 BNA J75 IGB", true},           // SID and exit both named
	} {
		if got := ap.routeReachesExit(testLocator{}, tc.route, "KEWR"); got != tc.want {
			t.Errorf("routeReachesExit(%q) = %v, want %v", tc.route, got, tc.want)
		}
	}
}

func exitTestAirport() *Airport {
	return &Airport{
		DepartureRoutes: map[RunwayID]map[ExitID]ExitRoutes{
			"22R": {"WHITE": {{}}, "HANKO": {{}}, "DEEZZ": {{SID: "DEEZZ6.CANDR"}},
				"WHTIE": {{}}, "VFRN": {{}}},
			"13L": {"WHITE": {{}}, "OCN.D": {{}}, "OCN.T": {{}}},
		},
		Departures: []Departure{
			{Exit: "WHITE"},  // on both runways
			{Exit: "OCN.D"},  // on one of the two
			{Exit: "CANDR"},  // on neither: the route is keyed by its SID name
			{Exit: "HANKO."}, // Base() matches a route but the full id doesn't
		},
		ExitCategories: map[ExitID]string{
			"WHITE": "North",
			"CANDR": "DEEZZ", // used by a departure, so not dead
			"HANKO": "North",
			"OCN":   "West",           // the base fix of two exits
			"OCN.T": "West.Turboprop", // one variant overriding it
			"GLYDE": "South",          // named by no route and no departure
			"VFRN":  "VFR",            // a pseudo-gate the airport means to have
		},
	}
}

func TestCheckExits(t *testing.T) {
	var e util.ErrorLogger
	// WHTIE is the misspelling; VFRN is a pseudo-gate that names no fix on purpose.
	loc := testLocator{"WHITE": {}, "HANKO": {}, "OCN": {}, "CANDR": {}, "GLYDE": {}, "DEEZZ": {}}
	exitTestAirport().checkExits(loc, &e)

	for _, want := range []string{
		`departure exit "CANDR": no runway`,
		`departure exit "HANKO.": no runway`,
		`"exit_categories" exit "GLYDE" is used by no`,
		`"departure_routes" exit "WHTIE" names no fix`,
	} {
		if !strings.Contains(e.String(), want) {
			t.Errorf("expected an error containing %q; got %q", want, e.String())
		}
	}
	// "OCN" is used: it is the base fix of exits that take its category. VFRN
	// names no fix but the airport gives it a category, so it stands.
	for _, unwanted := range []string{"WHITE", "OCN", `"CANDR" is used`, "DEEZZ", "VFRN"} {
		if strings.Contains(e.String(), unwanted) {
			t.Errorf("unexpected error mentioning %q: %q", unwanted, e.String())
		}
	}
}

func TestExitCategory(t *testing.T) {
	ap := exitTestAirport()
	for exit, want := range map[ExitID]string{
		"WHITE":  "North",          // exact
		"OCN.D":  "West",           // no category of its own; takes its base fix's
		"OCN.T":  "West.Turboprop", // its own category wins over its base fix's
		"HANKO.": "North",          // an empty suffix still resolves to the base fix
		"DEEZZ":  "",               // categorized under the fix the SID leads to
		"BUZRD":  "",               // unknown
	} {
		if got := ap.ExitCategory(exit); got != want {
			t.Errorf("ExitCategory(%q) = %q, want %q", exit, got, want)
		}
	}
}

// initializeTestExitRoute runs er.initialize for a departure off a 2nm
// east-facing KXXX runway 9. route, if non-empty, gives the route's
// waypoints, located out ahead of the runway (except the departure end,
// KXXX-27); the route's ClimboutActions, if any, is parsed and applied.
// testDB must already map KXXX.
func initializeTestExitRoute(t *testing.T, er ExitRoute, route string) ExitRoute {
	t.Helper()
	er, e := tryInitializeTestExitRoute(t, er, route)
	if e.HaveErrors() {
		t.Fatal(e.String())
	}
	return er
}

// tryInitializeTestExitRoute is initializeTestExitRoute for cases that expect
// initialize to report errors; failures before it still stop the test.
func tryInitializeTestExitRoute(t *testing.T, er ExitRoute, route string) (ExitRoute, *util.ErrorLogger) {
	t.Helper()

	const nmPerLongitude = 60
	at := func(p [2]float32) math.Point2LL {
		return math.NM2LL([2]float32{100 + p[0], 100 + p[1]}, nmPerLongitude)
	}
	r := Runway{Id: "9", Heading: 90, Threshold: at([2]float32{0, 0}), Start: at([2]float32{0, 0})}
	rend := Runway{Id: "27", Heading: 270, Threshold: at([2]float32{2, 0}), Start: at([2]float32{2, 0})}

	if route != "" {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatal(err)
		}
		for i := range wps {
			if wps[i].Fix == "KXXX-27" {
				wps[i].Location = rend.Threshold
			} else {
				wps[i].Location = at([2]float32{float32(4 + i), 0})
			}
		}
		er.Waypoints = wps
	}
	var override Waypoint
	if er.ClimboutActions != "" {
		var err error
		if override, err = er.parseClimboutActions(); err != nil {
			t.Fatal(err)
		}
	}
	var e util.ErrorLogger
	er.initialize(testLocator{}, "KXXX", "9", r, rend, nmPerLongitude, 0, nil, override, &e)
	return er, &e
}

func TestInitialHeading(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{
		Airways:  make(map[string][]Airway),
		Airports: map[ICAOAirportCode]testAirport{"KXXX": {Elevation: 313}},
	}
	t.Cleanup(func() { testDB = oldDB })

	initialized := func(t *testing.T, er ExitRoute, route string) string {
		t.Helper()
		return initializeTestExitRoute(t, er, route).Waypoints.Encode()
	}

	// The tower's heading is flown from the mid-runway waypoint, after the
	// centerline track to 400' above the field. It supersedes the SID's own
	// legs from the departure end.
	er := ExitRoute{ClearedAltitude: 5000, InitialHeading: 345}
	if got, want := initialized(t, er, "KXXX-27/h011/@a820+/h011 RIGNZ/a3000+ JCOBY"),
		"9/sid 9-mid/t090/@a713+/h345/sid RIGNZ/a3000+/sid JCOBY/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// A SID that starts at a fix rather than the departure end keeps it.
	if got, want := initialized(t, er, "BUTRZ/a3000+ CLTCH KERRK"),
		"9/sid 9-mid/t090/@a713+/h345/sid BUTRZ/a3000+/sid CLTCH/sid KERRK/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// Without an initial heading, a charted transition's initial legs are
	// flown once the aircraft is 400' up.
	er = ExitRoute{ClearedAltitude: 5000}
	if got, want := initialized(t, er, "KXXX-27/h284/@a513+ GNNRR/a2500+"),
		"9/sid 9-mid/t090/@a713+/h284/@a513+/sid GNNRR/a2500+/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// The departure end waypoint's restrictions come along with its actions.
	if got, want := initialized(t, er, "KXXX-27/a1500-/h284 GNNRR/a2500+"),
		"9/sid 9-mid/a1500-/t090/@a713+/h284/sid GNNRR/a2500+/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// A route with no waypoints of its own still tracks the centerline.
	if got, want := initialized(t, ExitRoute{ClearedAltitude: 5000, InitialHeading: 345}, ""),
		"9/sid 9-mid/t090/@a713+/h345/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// Sim actions at the departure end survive an initial heading: the
	// charted legs are superseded but the actions run at 400' with the turn.
	er = ExitRoute{ClearedAltitude: 5000, InitialHeading: 345}
	if got, want := initialized(t, er, "KXXX-27/h011/@a820+/hoC35 RIGNZ/a3000+ JCOBY"),
		"9/sid 9-mid/t090/@a713+/h345/hoC35/sid RIGNZ/a3000+/sid JCOBY/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// A departure-end waypoint that only carries sim actions keeps them as
	// their own group, flown once the aircraft is 400' up.
	er = ExitRoute{ClearedAltitude: 5000}
	if got, want := initialized(t, er, "KXXX-27/hoC35 GNNRR/a2500+"),
		"9/sid 9-mid/t090/@a713+/hoC35/sid GNNRR/a2500+/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestClimboutActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{
		Airways:  make(map[string][]Airway),
		Airports: map[ICAOAirportCode]testAirport{"KXXX": {Elevation: 313}},
	}
	t.Cleanup(func() { testDB = oldDB })

	initialized := func(t *testing.T, er ExitRoute, route string) string {
		t.Helper()
		return initializeTestExitRoute(t, er, route).Waypoints.Encode()
	}

	// A bare heading is equivalent to "initial_heading": it supersedes the
	// SID's own legs from the departure end.
	er := ExitRoute{ClearedAltitude: 5000, ClimboutActions: "h345"}
	if got, want := initialized(t, er, "KXXX-27/h011/@a820+/h011 RIGNZ/a3000+ JCOBY"),
		"9/sid 9-mid/t090/@a713+/h345/sid RIGNZ/a3000+/sid JCOBY/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := initialized(t, er, "BUTRZ/a3000+ CLTCH KERRK"),
		"9/sid 9-mid/t090/@a713+/h345/sid BUTRZ/a3000+/sid CLTCH/sid KERRK/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := initialized(t, ExitRoute{ClearedAltitude: 5000, ClimboutActions: "h345"}, ""),
		"9/sid 9-mid/t090/@a713+/h345/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// Further actions come along with the turn, and a /tc marks the route as
	// waiting to contact departure.
	ir := initializeTestExitRoute(t, ExitRoute{ClearedAltitude: 5000, ClimboutActions: "h280/tc"}, "")
	if got, want := ir.Waypoints.Encode(), "9/sid 9-mid/t090/@a713+/h280/tc/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if !ir.WaitToContactDeparture {
		t.Errorf("WaitToContactDeparture not set for override with /tc")
	}

	// A trigger splits the actions into ordered groups: fly heading 170 and
	// only contact departure a mile from the turn. The heading is
	// respecified after the trigger, since a triggered group's heading ends
	// with it.
	er = ExitRoute{ClearedAltitude: 5000, ClimboutActions: "h170/@d1.0/h170/tc"}
	if got, want := initialized(t, er, ""),
		"9/sid 9-mid/t090/@a713+/h170/@d1.0/h170/tc/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// Sim actions at the departure end run at 400' with the turn, merged
	// into the override's first group; the charted legs are superseded.
	er = ExitRoute{ClearedAltitude: 5000, ClimboutActions: "h345/tc"}
	if got, want := initialized(t, er, "KXXX-27/h011/@a820+/hoC35 RIGNZ/a3000+ JCOBY"),
		"9/sid 9-mid/t090/@a713+/h345/hoC35/tc/sid RIGNZ/a3000+/sid JCOBY/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// An override without a heading leaves the charted legs alone and its
	// actions follow them.
	er = ExitRoute{ClearedAltitude: 5000, ClimboutActions: "tc"}
	if got, want := initialized(t, er, "KXXX-27/h284/@a513+ GNNRR/a2500+"),
		"9/sid 9-mid/t090/@a713+/h284/@a513+/tc/sid GNNRR/a2500+/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// The override's restrictions apply at the midpoint, superseding any
	// from departure-end waypoints.
	er = ExitRoute{ClearedAltitude: 5000, ClimboutActions: "h345/s210"}
	if got, want := initialized(t, er, "KXXX-27/a1500-/h284 GNNRR/a2500+"),
		"9/sid 9-mid/a1500-/s210/t090/@a713+/h345/sid GNNRR/a2500+/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// A /ld or /rd gives the turn made turning on course at the end of the
	// climbout; its flag lands on the first fix of the route, which encodes
	// it on the midpoint waypoint before it.
	er = ExitRoute{ClearedAltitude: 5000, ClimboutActions: "h345/ld"}
	if got, want := initialized(t, er, "BUTRZ/a3000+ CLTCH KERRK"),
		"9/sid 9-mid/t090/@a713+/h345/sid/ld BUTRZ/a3000+/sid CLTCH/sid KERRK/sid"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// With no route waypoints there is no fix to turn to.
	_, e := tryInitializeTestExitRoute(t, ExitRoute{ClearedAltitude: 5000, ClimboutActions: "h345/ld"}, "")
	if s := e.String(); !strings.Contains(s, "no fix of the route to turn to") {
		t.Errorf("expected an error for /ld with no route; got: %s", s)
	}

	// Options must be a single /-separated set.
	er = ExitRoute{ClimboutActions: "h345 tc"}
	if _, err := er.parseClimboutActions(); err == nil {
		t.Errorf("no error for climbout actions with multiple waypoints")
	}
	er = ExitRoute{ClimboutActions: "h999"}
	if _, err := er.parseClimboutActions(); err == nil {
		t.Errorf("no error for climbout actions with invalid heading")
	}

	// The parsed waypoint is named so that errors from the checks it goes
	// through carry the "climbout_actions" label.
	er = ExitRoute{ClimboutActions: "hoZZZ"}
	if wp, err := er.parseClimboutActions(); err != nil {
		t.Fatal(err)
	} else {
		var e util.ErrorLogger
		WaypointArray{wp}.checkBasics(&e, nil, func(string) bool { return true })
		if s := e.String(); !strings.Contains(s, "climbout_actions") {
			t.Errorf("expected the error to name climbout_actions: %s", s)
		}
	}
}

// TestDepartureRouteAlongSID covers the check that a departure's route not
// continue along its exit's SID past the exit fix.
func TestDepartureRouteAlongSID(t *testing.T) {
	wps := func(fixes ...string) WaypointArray {
		return util.MapSlice(fixes, func(f string) Waypoint { return Waypoint{Fix: f} })
	}

	oldDB := testDB
	testDB = testDatabase{
		Airports: map[ICAOAirportCode]testAirport{
			"KXXX": {SIDs: map[string]SID{
				// An MSP SCHEP1-style SID: vectors to the first fix, so no
				// runway transitions.
				"AAAAA1": {
					Common:             wps("HUGIR", "MCONL", "SCHEP"),
					EnrouteTransitions: map[string]WaypointArray{"RXANN": wps("HUGIR", "MCONL", "SCHEP", "RXANN")},
				},
				// An MSP COULT7-style SID whose vectored portion overflies a
				// fix (TAXEE) the CIFP doesn't chart.
				"BBBBB2": {
					Common:             wps("COULT"),
					EnrouteTransitions: map[string]WaypointArray{"DLL": wps("COULT", "LMFRY", "DLL")},
				},
				// An MSP WLSTN7-style SID whose fixes are all in its runway
				// transitions.
				"CCCCC3": {
					RunwayTransitions:  map[string]WaypointArray{"9": wps("KXXX-27", "SNINE", "DWIYT", "WLSTN")},
					EnrouteTransitions: map[string]WaypointArray{"GRB": wps("WLSTN", "GRB")},
				},
			}},
		},
	}
	t.Cleanup(func() { testDB = oldDB })

	ap := &Airport{
		DepartureRoutes: map[RunwayID]map[ExitID]ExitRoutes{
			"9": {
				"HUGIR.JET": ExitRoutes{&ExitRoute{SID: "AAAAA1"}},
				"RXANN.JET": ExitRoutes{&ExitRoute{SID: "AAAAA1"}},
				"TAXEE":     ExitRoutes{&ExitRoute{SID: "BBBBB2"}},
				"SNINE":     ExitRoutes{&ExitRoute{SID: "CCCCC3"}},
				"NOSID":     ExitRoutes{&ExitRoute{}},
			},
		},
	}

	for _, tc := range []struct {
		name  string
		exit  ExitID
		route string
		want  string // expected new exit in the error, "" for no error
	}{
		{name: "SID fixes spelled past the exit", exit: "HUGIR.JET",
			route: "HUGIR MCONL SCHEP RXANN TEYOU LLUKY", want: "RXANN"},
		{name: "route leaves the SID at the exit", exit: "RXANN.JET",
			route: "RXANN TEYOU LLUKY", want: ""},
		{name: "restrictions on the route's fixes", exit: "HUGIR.JET",
			route: "HUGIR MCONL/a9000+ SCHEP RXANN TEYOU", want: "RXANN"},
		{name: "leaving the SID at the next charted fix is fine", exit: "HUGIR.JET",
			route: "HUGIR MCONL DIRCT", want: ""},
		{name: "two charted fixes past the exit", exit: "HUGIR.JET",
			route: "HUGIR MCONL SCHEP DIRCT", want: "SCHEP"},
		{name: "an exit the CIFP doesn't chart", exit: "TAXEE",
			route: "TAXEE COULT LMFRY DLL DABJU", want: "DLL"},
		{name: "fixes from the runway transition", exit: "SNINE",
			route: "SNINE DWIYT WLSTN GRB", want: "GRB"},
		{name: "an exit whose route names no SID", exit: "NOSID",
			route: "NOSID MCONL SCHEP", want: ""},
		{name: "an off-SID fix right after the exit", exit: "HUGIR.JET",
			route: "HUGIR DIRCT SCHEP", want: ""},
		{name: "the exit ends the route", exit: "HUGIR.JET",
			route: "TONCE HUGIR", want: ""},
	} {
		var e util.ErrorLogger
		dep := Departure{Exit: tc.exit, WaypointsString: tc.route}
		var err error
		if dep.Waypoints, err = parseWaypoints(tc.route); err != nil {
			t.Fatalf("%s: %v", tc.route, err)
		}
		ap.checkDepartureRouteAlongSID(testLocator{}, "KXXX", &dep, &e)
		if tc.want == "" {
			if e.HaveErrors() {
				t.Errorf("%s: unexpected error: %s", tc.name, e.String())
			}
		} else if !e.HaveErrors() {
			t.Errorf("%s: no error returned", tc.name)
		} else if s := e.String(); !strings.Contains(s, "make "+tc.want+" the exit") {
			t.Errorf("%s: error doesn't advise exit %s: %s", tc.name, tc.want, s)
		}
	}
}

// TestChartedSIDRoute covers the check that a departure route spelling out
// the SID it names as the CIFP charts it should name the SID and give only
// what it adds to it.
func TestChartedSIDRoute(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	const nmPerLongitude = 60
	at := func(p [2]float32) math.Point2LL {
		return math.NM2LL([2]float32{100 + p[0], 100 + p[1]}, nmPerLongitude)
	}
	r := Runway{Id: "9", Heading: 90, Threshold: at([2]float32{0, 0}), Start: at([2]float32{0, 0})}
	rend := Runway{Id: "27", Heading: 270, Threshold: at([2]float32{2, 0}), Start: at([2]float32{2, 0})}

	route := func(s string) WaypointArray {
		wps, err := parseWaypoints(s)
		if err != nil {
			t.Fatal(err)
		}
		return wps
	}
	// BUTRZ4 leaves runway 9 on a charted heading; GNNRR2 has no runway
	// transition, so a route flying it needs a tower heading of its own.
	butrz4 := SID{
		RunwayTransitions: map[string]WaypointArray{"9": route("KXXX-27/h011/@a820+")},
		Common:            route("BUTRZ/a3000+"),
		EnrouteTransitions: map[string]WaypointArray{
			"CLTCH": route("BUTRZ/a3000+ CLTCH"), "KERRK": route("BUTRZ/a3000+ KERRK")},
	}
	gnnrr2 := SID{
		Common:             route("GNNRR/a2500+"),
		EnrouteTransitions: map[string]WaypointArray{"CLTCH": route("GNNRR/a2500+ CLTCH")},
	}
	testDB.Airports = map[ICAOAirportCode]testAirport{
		"KXXX": {Elevation: 313, SIDs: map[string]SID{"BUTRZ4": butrz4, "GNNRR2": gnnrr2}},
	}

	loc := testLocator{"KXXX-27": rend.Threshold, "BUTRZ": at([2]float32{6, 0}),
		"GNNRR": at([2]float32{6, 2}), "CLTCH": at([2]float32{10, 0}), "KERRK": at([2]float32{10, 4})}

	for _, tc := range []struct {
		name  string
		sid   string
		route string
		want  string // the error's advice; "" for no error
	}{
		{
			name:  "the SID off the runway as charted",
			sid:   "BUTRZ4",
			route: "KXXX-27/h011/@a820+ BUTRZ/a3000+ CLTCH",
			want:  `drop them and let "sid" give the route`,
		},
		{
			name:  "an enroute transition named in the SID",
			sid:   "BUTRZ4.KERRK",
			route: "KXXX-27/h011/@a820+ BUTRZ/a3000+ KERRK",
			want:  `drop them and let "sid" give the route`,
		},
		{
			name:  "actions of its own along the SID",
			sid:   "BUTRZ4",
			route: "KXXX-27/h011/@a820+ BUTRZ/a3000+/hoC35 CLTCH/spspAB",
			want:  `drop them and give "waypoint_actions": {"BUTRZ":"hoC35","CLTCH":"spspAB"}`,
		},
		{
			name:  "a tower heading where the CIFP charts no runway transition",
			sid:   "GNNRR2",
			route: "KXXX-27/h345 GNNRR/a2500+ CLTCH",
			want:  `drop them and give "initial_heading": 345`,
		},
		{
			name:  "a tower heading and actions",
			sid:   "GNNRR2",
			route: "KXXX-27/h345 GNNRR/a2500+/hoC35 CLTCH",
			want:  `drop them and give "initial_heading": 345 and "waypoint_actions": {"GNNRR":"hoC35"}`,
		},
		{
			// "initial_heading" only stands in for an uncharted transition,
			// but a "waypoint_actions" value can replace the charted legs.
			name:  "a tower heading over a charted runway transition",
			sid:   "BUTRZ4",
			route: "KXXX-27/h345 BUTRZ/a3000+ CLTCH",
			want:  `drop them and give "waypoint_actions": {"KXXX-27":"h345"}`,
		},
		{
			name:  "a restriction the CIFP hasn't got",
			sid:   "GNNRR2",
			route: "KXXX-27/h345 GNNRR/a4000 CLTCH",
		},
		{
			name:  "a fix the SID hasn't got",
			sid:   "GNNRR2",
			route: "KXXX-27/h345 GNNRR/a2500+ KERRK CLTCH",
		},
		{
			name:  "a turn direction, which an initial heading can't give",
			sid:   "GNNRR2",
			route: "KXXX-27/r345 GNNRR/a2500+ CLTCH",
		},
		{
			name:  "a restriction at the departure end, which has nowhere to go",
			sid:   "GNNRR2",
			route: "KXXX-27/a1500-/h345 GNNRR/a2500+ CLTCH",
		},
		{
			name:  "a route that names no SID",
			route: "KXXX-27/h011/@a820+ BUTRZ/a3000+ CLTCH",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var e util.ErrorLogger
			er := ExitRoute{SID: tc.sid, ClearedAltitude: 5000}
			er.Waypoints = route(tc.route).InitializeLocations(loc, nmPerLongitude, 0, true, &e)
			if e.HaveErrors() {
				t.Fatal(e.String())
			}
			er.checkChartedSIDRoute(loc, "KXXX", "9", []ExitID{"CLTCH"}, r, rend, loc, nmPerLongitude, 0, &e)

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

			// Following the advice must fly the hand-written route: apply its
			// "waypoint_actions" to the SID from the CIFP and compare, past
			// any departure-end waypoints an "initial_heading" stands in for.
			actions := make(map[string]string)
			if _, after, ok := strings.Cut(advice, `"waypoint_actions": `); ok {
				obj := after[:strings.Index(after, "}")+1]
				if err := json.Unmarshal([]byte(obj), &actions); err != nil {
					t.Fatalf("%s: %v", obj, err)
				}
			}
			initialHeading := strings.Contains(advice, `"initial_heading": `)

			sid, transition, _ := strings.Cut(tc.sid, ".")
			charted, err := sidWaypoints(loc, "KXXX", sid, transition, "9", "CLTCH", initialHeading)
			if err != nil {
				t.Fatal(err)
			}
			var scratch util.ErrorLogger
			amend := ExitRoute{WaypointActions: actions}
			amended := amend.amendSIDWaypoints(charted, &scratch)
			amended = amended.InitializeLocations(loc, nmPerLongitude, 0, true, &scratch)
			if scratch.HaveErrors() {
				t.Fatal(scratch.String())
			}
			hand := er.Waypoints
			for initialHeading && len(hand) > 0 && atDepartureEnd(hand[0], r, rend, nmPerLongitude) {
				hand = hand[1:]
			}
			if !amended.sameRoute(hand) {
				t.Errorf("the advice flies %q, not the route's %q", amended.Encode(), hand.Encode())
			}
		})
	}
}

// TestSIDOffsetActions covers "waypoint_actions" that place their actions at
// a point along one of the SID's legs.
func TestSIDOffsetActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	const nmPerLongitude = 60
	at := func(p [2]float32) math.Point2LL {
		return math.NM2LL([2]float32{100 + p[0], 100 + p[1]}, nmPerLongitude)
	}
	rend := Runway{Id: "27", Heading: 270, Threshold: at([2]float32{2, 0}), Start: at([2]float32{2, 0})}

	route := func(s string) WaypointArray {
		wps, err := parseWaypoints(s)
		if err != nil {
			t.Fatal(err)
		}
		return wps
	}
	butrz4 := SID{
		RunwayTransitions:  map[string]WaypointArray{"9": route("KXXX-27/h011/@a820+")},
		Common:             route("BUTRZ/a3000+"),
		EnrouteTransitions: map[string]WaypointArray{"CLTCH": route("BUTRZ/a3000+ CLTCH")},
	}
	testDB.Airports = map[ICAOAirportCode]testAirport{
		"KXXX": {Elevation: 313, SIDs: map[string]SID{"BUTRZ4": butrz4}},
	}
	loc := testLocator{"KXXX-27": rend.Threshold, "BUTRZ": at([2]float32{6, 0}),
		"CLTCH": at([2]float32{10, 0})}

	amended := func(t *testing.T, actions map[string]string, e *util.ErrorLogger) WaypointArray {
		t.Helper()
		er := ExitRoute{SID: "BUTRZ4", ClearedAltitude: 5000, WaypointActions: actions}
		wps, err := sidWaypoints(loc, "KXXX", "BUTRZ4", "CLTCH", "9", "CLTCH", false)
		if err != nil {
			t.Fatal(err)
		}
		wps = er.amendSIDWaypoints(wps, e)
		return wps.InitializeLocations(loc, nmPerLongitude, 0, true, e)
	}

	t.Run("a point along a leg", func(t *testing.T) {
		var e util.ErrorLogger
		wps := amended(t, map[string]string{"BUTRZ@0.25": "hoC35"}, &e)
		if e.HaveErrors() {
			t.Fatal(e.String())
		}
		want := "KXXX-27/h011/@a820+ BUTRZ/a3000+ _BUTRZ-CLTCH@0.25/hoC35 CLTCH"
		if got := wps.Encode(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		if got, want := wps[2].Location, at([2]float32{7, 0}); !samePosition(got, want) {
			t.Errorf("location %s, want %s", got.DDString(), want.DDString())
		}
	})

	// The departure end waypoint is stripped once the aircraft is flying the
	// runway centerline to 400', but a point out along its leg is a fix of the
	// route like any other.
	t.Run("a point along the leg off the runway", func(t *testing.T) {
		var e util.ErrorLogger
		er := ExitRoute{SID: "BUTRZ4", ClearedAltitude: 5000}
		er.Waypoints = amended(t, map[string]string{"KXXX-27@0.5": "hoC35"}, &e)
		if e.HaveErrors() {
			t.Fatal(e.String())
		}
		r := Runway{Id: "9", Heading: 90, Threshold: at([2]float32{0, 0}), Start: at([2]float32{0, 0})}
		er.initialize(loc, "KXXX", "9", r, rend, nmPerLongitude, 0, nil, Waypoint{}, &e)
		if e.HaveErrors() {
			t.Fatal(e.String())
		}
		want := "9/sid 9-mid/t090/@a713+/h011/@a820+/sid _KXXX-27-BUTRZ@0.5/hoC35/sid BUTRZ/a3000+/sid CLTCH/sid"
		if got := er.Waypoints.Encode(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	// A point that lands in the window the departure end of the runway claims
	// would be stripped with it rather than flown where it was asked for.
	t.Run("a point at the departure end of the runway", func(t *testing.T) {
		var e util.ErrorLogger
		er := ExitRoute{SID: "BUTRZ4", ClearedAltitude: 5000}
		er.Waypoints = amended(t, map[string]string{"KXXX-27@0.05": "hoC35"}, &e)
		if e.HaveErrors() {
			t.Fatal(e.String())
		}
		r := Runway{Id: "9", Heading: 90, Threshold: at([2]float32{0, 0}), Start: at([2]float32{0, 0})}
		er.initialize(loc, "KXXX", "9", r, rend, nmPerLongitude, 0, nil, Waypoint{}, &e)
		if !strings.Contains(e.String(), "departure end of the runway") {
			t.Errorf("didn't get the expected error; got: %s", e.String())
		}
	})

	t.Run("a point along the leg after the exit", func(t *testing.T) {
		var e util.ErrorLogger
		amended(t, map[string]string{"CLTCH@0.5": "hoC35"}, &e)
		if !strings.Contains(e.String(), "ends the route") {
			t.Errorf("didn't get the expected error; got: %s", e.String())
		}
	})

	// A SID's own fixes are resolved with slop; a fix an action names is no
	// different at an offset than at the fix itself.
	t.Run("a fix the actions name is resolved with the same slop as the route", func(t *testing.T) {
		var e util.ErrorLogger
		amended(t, map[string]string{"BUTRZ@0.5": "tNOPE-R090"}, &e)
		if e.HaveErrors() {
			t.Errorf("unexpected errors: %s", e.String())
		}
	})
}

func TestExitRouteFirstFixBehindRunway(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{"KXXX": {Elevation: 313}}}
	t.Cleanup(func() { testDB = oldDB })

	const nmPerLongitude = 60
	// A 2 nm runway running east, away from the origin so that no location
	// reads as unset.
	at := func(p [2]float32) math.Point2LL {
		return math.NM2LL([2]float32{100 + p[0], 100 + p[1]}, nmPerLongitude)
	}
	r := Runway{Id: "9", Heading: 90, Threshold: at([2]float32{0, 0}), Start: at([2]float32{0, 0})}
	rend := Runway{Id: "27", Heading: 270, Threshold: at([2]float32{2, 0}), Start: at([2]float32{2, 0})}
	for _, tc := range []struct {
		name string
		at   [2]float32 // nm east, north of the threshold
		bad  bool
	}{
		// The departure end itself is taken for the runway rather than a fix.
		{name: "departure end", at: [2]float32{2, 0}},
		{name: "just past the departure end", at: [2]float32{2.3, 0}},
		{name: "short of the departure end", at: [2]float32{1.6, 0}, bad: true},
		{name: "abeam, short of the departure end", at: [2]float32{1.5, 1}, bad: true},
		{name: "threshold", at: [2]float32{0, 0}, bad: true},
		{name: "well behind the threshold", at: [2]float32{-1, 0}},
	} {
		var e util.ErrorLogger
		er := ExitRoute{ClearedAltitude: 5000, Waypoints: WaypointArray{{Fix: "FIRST", Location: at(tc.at)}}}
		er.initialize(testLocator{}, "KXXX", "9", r, rend, nmPerLongitude, 0, nil, Waypoint{}, &e)
		if e.HaveErrors() != tc.bad {
			t.Errorf("%s: errors %v, want error %v", tc.name, e.String(), tc.bad)
		}
	}
}

func seedTestPerformance(t *testing.T) {
	perf := func(engine, weight string) AircraftPerformance {
		var p AircraftPerformance
		p.Engine.AircraftType = engine
		p.WeightClass = weight
		return p
	}

	oldDB := testDB
	testDB = testDatabase{AircraftPerformance: map[string]AircraftPerformance{
		"B738": perf("J", "L"),
		"B77W": perf("J", "H"),
		"A388": perf("J", "J"),
		"C172": perf("P", "L"),
		"DH8D": perf("T", "L"),
	}}
	t.Cleanup(func() { testDB = oldDB })
}

func TestCheckReportingPoints(t *testing.T) {
	airport := math.Point2LL{-122.375, 37.619} // KSFO
	bridge := func(modify func(*ReportingPoint)) *ReportingPoint {
		rp := &ReportingPoint{
			Names:    []string{"Dumbarton bridge", "bridge"},
			Location: ScenarioPoint2LL{Point2LL: math.Point2LL{-122.115, 37.507}},
		}
		modify(rp)
		return rp
	}
	unchanged := func(*ReportingPoint) {}

	for _, c := range []struct {
		name string
		typ  ApproachType
		id   string
		rp   *ReportingPoint
		want string // expected in the error; "" for none
	}{
		{"valid", ChartedVisualApproach, "BRIDGE", bridge(unchanged), ""},
		{"not a charted visual", ILSApproach, "BRIDGE", bridge(unchanged), `only be given for "ChartedVisual"`},
		{"identifier with a space", ChartedVisualApproach, "DUMBARTON BRIDGE", bridge(unchanged), "single word"},
		{"identifier with a slash", ChartedVisualApproach, "DUMBARTON/BRIDGE", bridge(unchanged), "single word"},
		{"empty identifier", ChartedVisualApproach, "", bridge(unchanged), "single word"},
		{"no names", ChartedVisualApproach, "BRIDGE", bridge(func(rp *ReportingPoint) { rp.Names = nil }), `Must specify "names"`},
		{"empty name", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Names = append(rp.Names, "") }), "empty name"},
		{"no location", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Location = ScenarioPoint2LL{} }), `"location"`},
		{"far from the airport", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Location = ScenarioPoint2LL{Point2LL: math.Point2LL{-73.271, 40.675}} }),
			"nm from the airport"},
		{"fix location", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Location = ScenarioPoint2LL{String: "DUMBO"} }), ""},
		{"unknown fix location", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Location = ScenarioPoint2LL{String: "DUMBX"} }), `unknown point "DUMBX"`},
	} {
		var e util.ErrorLogger
		appr := Approach{Type: c.typ, ReportingPoints: map[string]*ReportingPoint{c.id: c.rp}}
		appr.finalizeReportingPoints(testLocator{"DUMBO": {-122.12, 37.51}}, airport, &e)
		if c.want == "" {
			if e.HaveErrors() {
				t.Errorf("%s: unexpected error: %s", c.name, e.String())
			} else if c.rp.Location.IsZero() {
				t.Errorf("%s: location wasn't resolved", c.name)
			} else if c.rp.Id != c.id {
				t.Errorf("%s: identifier %q, want %q", c.name, c.rp.Id, c.id)
			}
		} else if !strings.Contains(e.String(), c.want) {
			t.Errorf("%s: got error %q, want one mentioning %q", c.name, e.String(), c.want)
		}
	}

	// Neither identifiers nor names can be shared, whatever their case.
	for _, c := range []struct {
		name   string
		points map[string]*ReportingPoint
		want   string
	}{
		{"shared name", map[string]*ReportingPoint{
			"BRIDGE":   bridge(unchanged),
			"SANMATEO": bridge(func(rp *ReportingPoint) { rp.Names = []string{"San Mateo bridge", "Bridge"} }),
		}, `"Bridge" is also a name of reporting point BRIDGE`},
		{"identifiers differing in case", map[string]*ReportingPoint{
			"BRIDGE": bridge(unchanged),
			"bridge": bridge(func(rp *ReportingPoint) { rp.Names = []string{"San Mateo bridge"} }),
		}, `differs from "BRIDGE" only in case`},
	} {
		var e util.ErrorLogger
		appr := Approach{Type: ChartedVisualApproach, ReportingPoints: c.points}
		appr.finalizeReportingPoints(testLocator{}, airport, &e)
		if !strings.Contains(e.String(), c.want) {
			t.Errorf("%s: got error %q, want one mentioning %q", c.name, e.String(), c.want)
		}
	}
}

func TestReportingPointUnmarshal(t *testing.T) {
	var appr Approach
	if err := json.Unmarshal([]byte(`{"type": "ChartedVisual", "reporting_points": {"BRIDGE": {
		"names": ["Dumbarton bridge", "bridge", "Dumbarton"], "location": "N037.30.25.200,W122.06.54.000"}}}`),
		&appr); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	rp, ok := appr.ReportingPoints["BRIDGE"]
	if !ok || len(appr.ReportingPoints) != 1 {
		t.Fatalf("got reporting points %v, want just BRIDGE", appr.ReportingPoints)
	}
	if !slices.Equal(rp.Names, []string{"Dumbarton bridge", "bridge", "Dumbarton"}) || rp.Name() != "Dumbarton bridge" {
		t.Errorf("got names %v, full name %q", rp.Names, rp.Name())
	}
	if d := math.NMDistance2LL(rp.Location.Point2LL, math.Point2LL{-122.115, 37.507}); d > 0.1 {
		t.Errorf("location %v is %.2f nm from where it should be", rp.Location, d)
	}
}

// A route's final STAR has to be one the CIFP charts at the airport or, in a
// historical scenario, one of the scenario's arrivals flies, matched by its
// base name either way.
func TestTrafficRouteSTARs(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{
		"KTST": {Id: "KTST", Location: math.Point2LL{-93, 45}, Runways: []Runway{{Id: "12"}},
			STARs: map[string]STAR{"CURRENT1": {}}},
		"KORD": {Id: "KORD"},
	}}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route      string
		historical []string
		ok         bool
	}{
		{"SHONN CURRENT2", nil, true},
		{"SHONN RETIRED3", nil, false},
		{"SHONN RETIRED3", []string{"RETIRED3"}, true},
		{"SHONN RETIRED2", []string{"RETIRED3"}, true},
		{"SHONN RETIERD3", []string{"RETIRED3"}, false},
		{"SHONN CURRENT1", []string{"RETIRED3"}, true},
	} {
		ap := &Airport{TrafficRoutes: TrafficRoutes{Arrivals: map[ICAOAirportCode]TrafficRouteSet{
			"KORD": {{Route: tc.route}}}}}
		var e util.ErrorLogger
		ap.Finalize("KTST", testLocator{"SHONN": {-94, 45}}, 45, 0, nil, nil, nil,
			func(string) bool { return true }, tc.historical, &e)
		if ok := !strings.Contains(e.String(), "matches no STAR"); ok != tc.ok {
			t.Errorf("%q with historical STARs %v: accepted %v, expected %v: %s", tc.route,
				tc.historical, ok, tc.ok, e.String())
		}
	}
}

// testFinal returns an approach to runway 35 whose final approach course
// flies the given true course through the threshold.
func testFinal(typ ApproachType, thr35, thr17 math.Point2LL, course math.TrueHeading) *Approach {
	back := math.OppositeHeading(course)
	faf := Waypoint{Fix: "FAF", Location: math.Offset2LL(thr35, back, 5)}
	faf.SetFAF(true)
	return &Approach{Type: typ, Runway: "35", Threshold: thr35, OppositeThreshold: thr17,
		Waypoints: []WaypointArray{{
			{Fix: "IF", Location: math.Offset2LL(thr35, back, 10)},
			faf,
			{Fix: "MAP", Location: math.Offset2LL(thr35, back, 0.5)},
		}}}
}

// An approach flown on a localizer follows the line from its FAF to the
// threshold, which may be offset from the runway; a visual approach follows
// the runway's centerline; any other follows its own route through the FAF.
func TestFinalApproachCourseLine(t *testing.T) {
	thr35 := math.Point2LL{-111.96, 40.77}
	nmPerLongitude := math.NMPerLongitudeAt(thr35)
	thr17 := math.Offset2LL(thr35, 0, 1.5)

	for _, tc := range []struct {
		name   string
		appr   *Approach
		course math.TrueHeading
	}{
		{"ILS", testFinal(ILSApproach, thr35, thr17, 1), 1},
		{"offset LDA", testFinal(LDAApproach, thr35, thr17, 355), 355},
		{"offset RNAV", testFinal(RNAVApproach, thr35, thr17, 355), 355},
		{"offset VOR", testFinal(VORApproach, thr35, thr17, 10), 10},
		{"visual follows the runway", testFinal(VisualApproach, thr35, thr17, 10), 0},
		{"charted visual follows the runway", testFinal(ChartedVisualApproach, thr35, thr17, 10), 0},
	} {
		course := tc.appr.FinalApproachCourse(nmPerLongitude, -11)
		if math.HeadingDifference(course, tc.course) > 0.1 {
			t.Errorf("%s: course %.1f, expected %.1f", tc.name, course, tc.course)
		}
		if line := tc.appr.FinalApproachCourseLine(nmPerLongitude, -11); tc.appr.Type.HasLocalizer() && line[1] != thr35 {
			t.Errorf("%s: course line ends at %v, expected the threshold", tc.name, line[1])
		}
	}

	// An RNAV final that turns at the FAF follows the leg into the FAF as far
	// as the FAF.
	turning := testFinal(RNAVApproach, thr35, thr17, 0)
	turning.Waypoints[0][0].Location = math.Offset2LL(turning.Waypoints[0][1].Location, 150, 5)
	if line := turning.FinalApproachCourseLine(nmPerLongitude, -11); line[1] != turning.Waypoints[0][1].Location {
		t.Errorf("turning at the FAF: course line ends at %v, expected the FAF", line[1])
	}
	if course := turning.FinalApproachCourse(nmPerLongitude, -11); math.HeadingDifference(course, 330) > 0.1 {
		t.Errorf("turning at the FAF: course %.1f, expected 330", course)
	}

	// One that reaches the FAF on an RF leg has no straight final.
	curved := testFinal(RNAVApproach, thr35, thr17, 0)
	curved.Waypoints[0][0].Extra = &WaypointExtra{Arc: &DMEArc{}}
	if line := curved.FinalApproachCourseLine(nmPerLongitude, -11); line != [2]math.Point2LL{} {
		t.Errorf("RF leg into the FAF: course line %v, expected none", line)
	}

	// Without a FAF there is no final approach course to follow.
	noFAF := testFinal(ILSApproach, thr35, thr17, 355)
	noFAF.Waypoints[0][1].SetFAF(false)
	if line := noFAF.FinalApproachCourseLine(nmPerLongitude, -11); line != [2]math.Point2LL{} {
		t.Errorf("without a FAF: course line %v, expected none", line)
	}
}

// FAFSegment takes the route that reaches the FAF directly on a straight
// leg over one that comes to it from a procedure turn's feeder or on an RF
// leg, whatever their order and however the legs line up with the runway.
func TestFAFSegment(t *testing.T) {
	thr35 := math.Point2LL{-111.96, 40.77}
	at := func(fix string, hdg math.TrueHeading, dist float32) Waypoint {
		return Waypoint{Fix: fix, Location: math.Offset2LL(thr35, hdg, dist)}
	}
	faf := at("FAF", 180, 5)
	faf.SetFAF(true)
	mapt := at("MAP", 180, 0.5)

	ptFAF := faf
	ptFAF.SetIAF(true)
	feeder := []WaypointArray{{at("FEEDER", 90, 8), ptFAF, mapt}, {at("IF", 182, 10), faf, mapt}}

	rf := at("ARC", 180, 10)
	rf.Extra = &WaypointExtra{Arc: &DMEArc{}}
	curved := []WaypointArray{{rf, faf, mapt}, {at("IF", 182, 10), faf, mapt}}

	for name, routes := range map[string][]WaypointArray{"procedure turn feeder": feeder, "RF leg": curved} {
		ap := &Approach{Type: RNAVApproach, Runway: "35", Threshold: thr35,
			OppositeThreshold: math.Offset2LL(thr35, 0, 1.5), Waypoints: routes}
		wps, i := ap.FAFSegment(-11)
		if wps[0].Fix != "IF" || wps[i].Fix != "FAF" {
			t.Errorf("%s: got the route from %s with %s as its FAF, expected the one from IF", name, wps[0].Fix, wps[i].Fix)
		}
	}
}

// PointsBeforeThreshold measures back along each route, through any turn
// before the runway, extends a short route straight back, and falls back to
// the extended centerline for an approach without routes.
func TestPointsBeforeThreshold(t *testing.T) {
	thr35 := math.Point2LL{-111.96, 40.77}
	nmPerLongitude := math.NMPerLongitudeAt(thr35)
	at := func(fix string, from math.Point2LL, hdg math.TrueHeading, dist float32) Waypoint {
		return Waypoint{Fix: fix, Location: math.Offset2LL(from, hdg, dist)}
	}
	near := func(p, q math.Point2LL) bool { return math.NMDistance2LL(p, q) < 0.05 }

	// The final turns onto the runway 2nm out and comes from the southeast
	// before that, like PHNL's LDA 26L, with a feeder 12nm further out.
	turn := at("TURN", thr35, 180, 2)
	iaf := at("IAF", turn.Location, 135, 20)
	dogleg := &Approach{Type: LDAApproach, Runway: "35", Threshold: thr35,
		Waypoints: []WaypointArray{{iaf, at("IF", turn.Location, 135, 8), turn, at("RW35", thr35, 0, 0)}}}
	if pts := dogleg.PointsBeforeThreshold(10, nmPerLongitude); len(pts) != 1 ||
		!near(pts[0], math.Offset2LL(turn.Location, 135, 8)) {
		t.Errorf("dogleg: got %v, expected 8nm southeast of the turn", pts)
	}

	// One route is too short and extends straight back.
	short := &Approach{Type: RNAVApproach, Runway: "35", Threshold: thr35,
		Waypoints: []WaypointArray{
			{at("IF", thr35, 180, 6), at("RW35", thr35, 0, 0)},
			{at("IAF", thr35, 200, 15), at("IF", thr35, 180, 6), at("RW35", thr35, 0, 0)},
		}}
	if pts := short.PointsBeforeThreshold(10, nmPerLongitude); len(pts) != 2 || !near(pts[0], math.Offset2LL(thr35, 180, 10)) {
		t.Errorf("short route: got %v, expected the first point 10nm south", pts)
	}

	visual := &Approach{Type: VisualApproach, Runway: "35", Threshold: thr35, OppositeThreshold: math.Offset2LL(thr35, 0, 1.5)}
	if pts := visual.PointsBeforeThreshold(10, nmPerLongitude); len(pts) != 1 || !near(pts[0], math.Offset2LL(thr35, 180, 10)) {
		t.Errorf("no routes: got %v, expected 10nm out on the extended centerline", pts)
	}
}

// ILS and localizer approaches must be aligned with their runway; hand-written
// approaches of other kinds have been given those types to get localizer-style
// intercepts, and an offset localizer is an LDA.
func TestCheckCourseAlignment(t *testing.T) {
	thr35 := math.Point2LL{-111.96, 40.77}
	nmPerLongitude := math.NMPerLongitudeAt(thr35)
	thr17 := math.Offset2LL(thr35, 0, 1.5)
	final := func(typ ApproachType, course math.TrueHeading) *Approach {
		back := math.OppositeHeading(course)
		faf := Waypoint{Fix: "FAF", Location: math.Offset2LL(thr35, back, 5)}
		faf.SetFAF(true)
		return &Approach{Type: typ, Runway: "35", Threshold: thr35, OppositeThreshold: thr17,
			Waypoints: []WaypointArray{{{Fix: "IF", Location: math.Offset2LL(thr35, back, 10)}, faf}}}
	}

	for _, tc := range []struct {
		name string
		appr *Approach
		err  bool
	}{
		{"aligned ILS", final(ILSApproach, 0), false},
		{"ILS offset 3 degrees", final(ILSApproach, 3), false},
		{"ILS offset 10 degrees", final(ILSApproach, 350), true},
		{"localizer offset 10 degrees", final(LocalizerApproach, 10), true},
		{"LDA offset 10 degrees", final(LDAApproach, 10), false},
		{"VOR offset 10 degrees", final(VORApproach, 10), false},
		{"reversed", final(ILSApproach, 180), true},
	} {
		var e util.ErrorLogger
		tc.appr.checkCourseAlignment(nmPerLongitude, -11, &e)
		if e.HaveErrors() != tc.err {
			t.Errorf("%s: errors %q, expected an error: %v", tc.name, e.String(), tc.err)
		}
	}
}

func TestAverageVertexPosition(t *testing.T) {
	ra := RestrictionArea{Vertices: [][]math.Point2LL{{{-77, 38}, {-77, 39}}, {{-76, 38}, {-76, 39}}}}
	if p := ra.AverageVertexPosition(); p != (math.Point2LL{-76.5, 38.5}) {
		t.Errorf("got %v, expected the mean of the vertices", p)
	}
	if p := (&RestrictionArea{}).AverageVertexPosition(); !p.IsZero() {
		t.Errorf("got %v for an area with no vertices", p)
	}
}
