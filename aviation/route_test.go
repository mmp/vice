// aviation/route_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"strings"
	"testing"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

func TestCheckArrivalInterceptRequiresApproach(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("AROSLY/intercept FORDS")
	if err != nil {
		t.Fatal(err)
	}

	var e util.ErrorLogger
	WaypointArray(wps).CheckArrival(&e, nil, false, func(string) bool { return true })
	if !e.HaveErrors() {
		t.Fatal("expected error when /intercept is used without an assigned approach")
	}

	var ok util.ErrorLogger
	WaypointArray(wps).CheckArrival(&ok, nil, true, func(string) bool { return true })
	if ok.HaveErrors() {
		t.Fatalf("expected no error when an approach is assigned, got errors")
	}
}

// TestCheckTurnAfterFlyOver checks that a /flyover fix followed by a fix too
// close to turn to is an error, and that the same turn with room for it
// isn't.
func TestCheckTurnAfterFlyOver(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	origin := math.Point2LL{-75, 40}
	nmPerLongitude := math.NMPerLongitudeAt(origin)
	at := func(x, y float32) math.Point2LL {
		return math.NM2LL(math.Add2f(math.LL2NM(origin, nmPerLongitude), [2]float32{x, y}), nmPerLongitude)
	}
	check := func(dist float32) bool {
		wps, err := parseWaypoints("AAA BBB/flyover CCC")
		if err != nil {
			t.Fatal(err)
		}
		// North to BBB, then 61 degrees right to CCC.
		wps[0].Location = at(0, -5)
		wps[1].Location = at(0, 0)
		v := math.SinCos(math.Radians(float32(61)))
		wps[2].Location = at(dist*v[0], dist*v[1])

		var e util.ErrorLogger
		wps.CheckArrival(&e, nil, false, func(string) bool { return true })
		return e.HaveErrors()
	}

	if !check(0.6) {
		t.Error("expected an error for a 61 degree turn to a fix 0.6nm past the /flyover fix")
	}
	if check(3) {
		t.Error("expected no error for a 61 degree turn to a fix 3nm past the /flyover fix")
	}
}

func TestCheckArrivalCatchesHundredsOfFeetAltitudes(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	check := func(route string) bool {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatal(err)
		}
		var e util.ErrorLogger
		WaypointArray(wps).CheckArrival(&e, nil, false, func(string) bool { return true })
		return e.HaveErrors()
	}

	if !check("CCC/a120 ROBER/a50 ZULAB/a1800 KJFK-31R/a100") {
		t.Error("expected errors for altitude restrictions given in hundreds of feet")
	}
	if !check("CAMRN/a120+ MEALS/a300- ZULAB/a1800 KJFK-31L/a100") {
		t.Error("expected errors for at or above/below restrictions in hundreds of feet")
	}
	if check("CCC/a12000 ROBER/a5000 ZULAB/a1800 KJFK-31R/a100") {
		t.Error("unexpected errors for altitude restrictions in feet")
	}
	if check("CCC/a12000 ROBER/a5000 ZULAB/a001/s130 KJFK-31R/delete") {
		t.Error("unexpected errors at the deletion waypoint and the one before it")
	}
}

func TestCheckBasicsCatchesHundredsOfFeetAltitudes(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	errors := func(route string) string {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatal(err)
		}
		var e util.ErrorLogger
		WaypointArray(wps).CheckOverflight(&e, nil, func(string) bool { return true })
		return e.String()
	}

	if errs := errors("CAMRN/d200 ZULAB/d1800 KJFK-31L/d100"); !strings.Contains(errs, "/d200 is below") ||
		!strings.Contains(errs, "/d20000") || strings.Contains(errs, "/d100 ") {
		t.Errorf("expected only /d200 to be flagged, got %q", errs)
	}
	if errs := errors("MERIT/c300 KLGA-4/c1500"); !strings.Contains(errs, "/c300 is below") ||
		!strings.Contains(errs, "/c30000") {
		t.Errorf("expected /c300 to be flagged, got %q", errs)
	}
	if errs := errors("CAMRN/d2000 ZULAB/d1800 KJFK-31L/d100"); errs != "" {
		t.Errorf("unexpected errors for altitudes in feet: %q", errs)
	}
	if errs := errors("DHP GLRIA/a3000+/lhilpt1.0min/pta45/iaf PIANA/a3000+/faf VEPCO/a2000+"); !strings.Contains(errs, "/pta45 is below") ||
		!strings.Contains(errs, "/pta4500") {
		t.Errorf("expected /pta45 to be flagged, got %q", errs)
	}
	if errs := errors("DHP GLRIA/a3000+/lhilpt1.0min/pta3000/iaf PIANA/a3000+/faf VEPCO/a2000+"); errs != "" {
		t.Errorf("unexpected errors for procedure turn altitude in feet: %q", errs)
	}
}

func TestCheckDepartureAltitudesBelowFieldElevation(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	errors := func(route string, elevation int) string {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatal(err)
		}
		var e util.ErrorLogger
		WaypointArray(wps).CheckDeparture(&e, elevation, nil, func(string) bool { return true })
		return e.String()
	}

	if errs := errors("KDEN-16R/h170/c3000 ROCKI", 5434); !strings.Contains(errs, "/c3000 is at or below the 5434' field elevation") {
		t.Errorf("expected /c3000 to be flagged at Denver, got %q", errs)
	}
	if errs := errors("KDEN-16R/h170/c7000 ROCKI/d5000", 5434); !strings.Contains(errs, "/d5000 is at or below") {
		t.Errorf("expected /d5000 to be flagged at Denver, got %q", errs)
	}
	if errs := errors("KDEN-16R/h170/c7000 ROCKI/d10000", 5434); errs != "" {
		t.Errorf("unexpected errors: %q", errs)
	}
}

// TestCheckApproachJoins covers the load-time check that /clearapp and
// /intercept can reach the approach: something from the action's fix onward
// has to be on it, unless a heading has the aircraft vectored to it instead.
func TestCheckApproachJoins(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	ils := &Approach{
		FullName:  "ILS Runway 15R",
		Waypoints: []WaypointArray{{{Fix: "ZARTZ"}, {Fix: "XPRTO"}, {Fix: "KEVVN"}}},
	}

	for _, tc := range []struct {
		name  string
		route string
		err   bool
	}{
		{name: "the action's own fix is on the approach", route: "HUNNN ZARTZ/clearapp WEXUM"},
		{name: "a fix further along is on the approach", route: "HUNNN/clearapp ZARTZ WEXUM"},
		{name: "nothing from the action onward reaches it", route: "HUNNN ZARTZ WEXUM/clearapp", err: true},
		{name: "/intercept has the same reach", route: "HUNNN ZARTZ WEXUM/intercept", err: true},
		{name: "an open-ended heading is vectored to the approach", route: "HUNNN/h330 LURRL WEXUM/clearapp"},
		{name: "the action's own waypoint gives the heading", route: "HUNNN LURRL WEXUM/h330/clearapp"},
		{name: "a terminated heading comes back to the route",
			route: "HUNNN/h330/@a5000- LURRL WEXUM/clearapp", err: true},
		{name: "an open-ended track is not an assigned heading",
			route: "HUNNN/tABC-R090 LURRL WEXUM/clearapp", err: true},
		{name: "a later action group heading is not an assigned heading",
			route: "HUNNN ZARTZ WEXUM/h330/@d1/h340/clearapp", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wps, err := parseWaypoints(tc.route)
			if err != nil {
				t.Fatal(err)
			}

			var e util.ErrorLogger
			wps.checkApproachJoins(ils, &e)

			if e.HaveErrors() != tc.err {
				t.Errorf("got errors %v, want %v: %s", e.HaveErrors(), tc.err, e.String())
			}
		})
	}
}

func TestCheckProcedureActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		name  string
		route string
		err   bool
	}{
		{name: "the fix before the STAR", route: "HUNNN/dvs ZARTZ/star WEXUM/star"},
		{name: "a fix on the STAR", route: "HUNNN ZARTZ/star/dvs WEXUM/star"},
		{name: "a later action group", route: "HUNNN/h330/@a5000-/dvs ZARTZ/star"},
		{name: "the last fix of the STAR", route: "HUNNN ZARTZ/star WEXUM/star/dvs", err: true},
		{name: "two fixes before the STAR", route: "HUNNN/dvs ZARTZ WEXUM/star"},
		{name: "no STAR ahead", route: "HUNNN/dvs ZARTZ WEXUM", err: true},
		{name: "descending via a SID", route: "HUNNN/dvs ZARTZ/sid", err: true},
		{name: "the fix before the SID", route: "HUNNN/cvs ZARTZ/sid WEXUM/sid"},
		{name: "a fix on the SID", route: "HUNNN/sid/cvs ZARTZ/sid"},
		{name: "the last fix of the SID", route: "HUNNN/sid ZARTZ/sid/cvs WEXUM", err: true},
		{name: "climbing via a STAR", route: "HUNNN/cvs ZARTZ/star", err: true},
		{name: "/cv with the SID ahead", route: "HUNNN/cv5000 ZARTZ/sid"},
		{name: "/dv on a SID", route: "HUNNN/dv5000 ZARTZ/sid", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wps, err := parseWaypoints(tc.route)
			if err != nil {
				t.Fatal(err)
			}

			var e util.ErrorLogger
			wps.checkProcedureActions(&e)

			if e.HaveErrors() != tc.err {
				t.Errorf("got errors %v, want %v: %s", e.HaveErrors(), tc.err, e.String())
			}
		})
	}
}

func TestCheckClearedToFiledAltitude(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		name  string
		route string
		err   bool
	}{
		{name: "after a climb", route: "HUNNN/c10000 ZARTZ/c19000/ho/cfiled"},
		{name: "after a climb at an earlier fix", route: "HUNNN/c19000 ZARTZ/cfiled"},
		{name: "after /cvs", route: "HUNNN/cvs ZARTZ/cfiled"},
		{name: "in a later action group", route: "HUNNN/h330/@a3000+/c10000/@a9000+/r040/cfiled"},
		{name: "no altitude action", route: "HUNNN/ho ZARTZ/cfiled", err: true},
		{name: "altitude action at a later fix", route: "HUNNN/c10000/cfiled ZARTZ/c19000", err: true},
		{name: "altitude action in a later group", route: "HUNNN/c10000/cfiled/@a9000+/c19000", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wps, err := parseWaypoints(tc.route)
			if err != nil {
				t.Fatal(err)
			}

			var e util.ErrorLogger
			wps.checkClearedToFiledAltitude(&e)

			if e.HaveErrors() != tc.err {
				t.Errorf("got errors %v, want %v: %s", e.HaveErrors(), tc.err, e.String())
			}
		})
	}

	wps, err := parseWaypoints("HUNNN/c10000 ZARTZ/cfiled")
	if err != nil {
		t.Fatal(err)
	}
	var e util.ErrorLogger
	wps.rejectClearedToFiledAltitude(&e, "arrivals")
	if !e.HaveErrors() {
		t.Error("expected an error for /cfiled outside a departure")
	}
}

func TestCheckArrivalTransferCommsHandoff(t *testing.T) {
	ctrls := map[ControlPosition]*Controller{"2A": {}}
	for _, tc := range []struct {
		name  string
		route string
		err   bool
	}{
		{name: "bare /ho before /tc", route: "HUNNN/ho ZARTZ/tc"},
		{name: "named /hoPOS before /tc", route: "HUNNN/ho2A ZARTZ/tc"},
		{name: "no handoff before /tc", route: "HUNNN ZARTZ/tc", err: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wps, err := parseWaypoints(tc.route)
			if err != nil {
				t.Fatal(err)
			}
			var e util.ErrorLogger
			wps.CheckArrival(&e, ctrls, false, func(string) bool { return true })
			if e.HaveErrors() != tc.err {
				t.Errorf("got errors %v, want %v: %s", e.HaveErrors(), tc.err, e.String())
			}
		})
	}
}

func TestCheckApproachBelowSeaLevelThreshold(t *testing.T) {
	// KTRM's runway 30 threshold is 130' below sea level, so with a 45'
	// threshold crossing height the approach's final fix sits at -85'.
	check := func(thresholdAltitude float32) string {
		wps := WaypointArray{{Fix: "JULLY"}, {Fix: "TEDSE"}, {Fix: "_30_THRESHOLD"}}
		wps[0].SetAltitudeRestriction(MakeAtAltitudeRestriction(3000))
		wps[1].SetFAF(true)
		wps[1].SetAltitudeRestriction(MakeAtAltitudeRestriction(1600))
		wps[2].SetAltitudeRestriction(MakeAtAltitudeRestriction(thresholdAltitude))

		var e util.ErrorLogger
		CheckApproaches(&e, []WaypointArray{wps}, true, nil, func(string) bool { return true })
		return e.String()
	}

	if errs := check(-85); errs != "" {
		t.Errorf("unexpected errors for a below sea level threshold: %q", errs)
	}
	if errs := check(-5000); !strings.Contains(errs, "Invalid altitude restriction") {
		t.Errorf("expected -5000' to be rejected, got %q", errs)
	}
}

func TestCheckSpeedRange(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	errors := func(route string) string {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatal(err)
		}
		var e util.ErrorLogger
		WaypointArray(wps).CheckOverflight(&e, nil, func(string) bool { return true })
		return e.String()
	}

	for _, route := range []string{"CAMRN/s20 ZULAB", "CAMRN/s400 ZULAB", "CAMRN/s180-400 ZULAB"} {
		if errs := errors(route); !strings.Contains(errs, "speeds must be between 50 and 350 knots") {
			t.Errorf("%s: expected the speed to be rejected, got %q", route, errs)
		}
	}

	for _, route := range []string{"CAMRN/s130 ZULAB", "CAMRN/s350 ZULAB", "CAMRN/s250- ZULAB",
		"CAMRN/s210+ ZULAB", "CAMRN/s180-210 ZULAB", "CAMRN/sM78 ZULAB"} {
		if errs := errors(route); errs != "" {
			t.Errorf("%s: unexpected errors %q", route, errs)
		}
	}

	if errs := errors("CAMRN/sM8500 ZULAB"); !strings.Contains(errs, "Mach must be between") {
		t.Errorf("expected Mach 85 to be rejected, got %q", errs)
	}
}

func TestCheckAssignedAltitudes(t *testing.T) {
	initial := []int{10000, 12000, 14000}
	for _, tc := range []struct {
		assigned []float32
		ok       bool
	}{
		{ok: true},
		{assigned: []float32{8000}, ok: true},
		{assigned: []float32{8000, 9000, 11000}, ok: true},
		{assigned: []float32{8000, 9000}},
		{assigned: []float32{8000, 9000, 11000, 12000}},
	} {
		e := &util.ErrorLogger{}
		checkAssignedAltitudes(tc.assigned, initial, e)
		if e.HaveErrors() == tc.ok {
			t.Errorf("%v: errors %q, expected ok %v", tc.assigned, e.String(), tc.ok)
		}
	}
}

func TestCheckSpeed(t *testing.T) {
	errors := func(a Airspeed) string {
		var e util.ErrorLogger
		checkSpeed(&e, `"initial_speed"`, a)
		return e.String()
	}

	for _, spd := range []Airspeed{MakeIAS(20), MakeIAS(400), MakeMach(85)} {
		if errs := errors(spd); errs == "" {
			t.Errorf("%s: expected an error", spd)
		}
	}
	for _, spd := range []Airspeed{MakeIAS(50), MakeIAS(60), MakeIAS(250), MakeIAS(350), MakeMach(.85)} {
		if errs := errors(spd); errs != "" {
			t.Errorf("%s: unexpected error %q", spd, errs)
		}
	}
}
