// aviation/waypoint_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"strings"
	"testing"

	"github.com/mmp/vice/util"
)

func TestWaypointActionTerminationEncoded(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, s := range []string{"/@a500+", "/@a3000-", "/@IEZA-D4.0+", "/@ILSQ-D2.3-", "/@crs220", "/@HLN-R322", "/@d7.9"} {
		wps, err := parseWaypoints("FIX/h039" + s + " NEXT/h100")
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		groups := wps[0].ActionGroups()
		if got := groups[0].Until.Encoded(); got != s {
			t.Errorf("%s: encoded as %q", s, got)
		}
		if got := groups[0].Encoded(); got != "/h039"+s {
			t.Errorf("%s: group encoded as %q", s, got)
		}
		if got := wps[1].ActionGroups()[0].Until.Encoded(); got != "" {
			t.Errorf("%s: open-ended group encoded as %q", s, got)
		}
	}
}

func TestEncodeTurnDirection(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route             string
		turn, headingTurn TurnDirection
	}{
		{"KDLS-25/h120/@LTJ-R165/tLTJ-R165/@a4000+/ld LTJ", TurnLeft, TurnClosest},
		{"SKORR/rd WAVEY/a3000+ SHIPP", TurnRight, TurnClosest},
		{"SKORR/rd WAVEY/ph", TurnRight, TurnClosest},
		// The turn toward a fix and the turn onto its heading are separate.
		{"SKORR WAVEY/l090", TurnClosest, TurnLeft},
		{"SKORR/rd WAVEY/l090", TurnRight, TurnLeft},
	} {
		wps, err := parseWaypoints(tc.route)
		if err != nil {
			t.Fatalf("%s: %v", tc.route, err)
		}
		h, _ := wps[1].HeadingAction()
		if wps[1].Turn() != tc.turn || h.Turn != tc.headingTurn {
			t.Errorf("%s: got turn %v and heading turn %v, want %v and %v", tc.route,
				wps[1].Turn(), h.Turn, tc.turn, tc.headingTurn)
		}
		if got := wps.Encode(); got != tc.route {
			t.Errorf("expected %q to round-trip, got %q", tc.route, got)
		}
	}
}

func TestEncodeTriggerRoundTrip(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, route := range []string{
		"KHLN-23/h054/@a4277+/l274/@HLN-R322/tHLN-R322/@a8100+/rd PXR",
		"KEWR-4L/h219/@a500+/l190/@ILSQ-D2.3+/r220/c10000",
		"KDVT-7R/h254/@a1878+/r060/@PXR-R336/tPXR-R336/@a4000+/ld PXR",
		"RNGRR/h200/@crs220 WAVEY",
		"KJFK-4L/ho5E/@a2500+ PONAE",
	} {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		if got := wps.Encode(); got != route {
			t.Errorf("expected %q to round-trip, got %q", route, got)
		}
	}
}

// TestCarryOverProcedureActions checks that flattening action groups keeps
// only the last of /c, /d, /cvs, and /dvs.
func TestCarryOverProcedureActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route string
		want  WaypointActions
	}{
		{route: "HUNNN/dvs/@a5000-/d4000", want: WaypointActions{DescendAltitude: 4000}},
		{route: "HUNNN/d4000/@a5000-/dvs", want: WaypointActions{DescendViaSTAR: true}},
		{route: "HUNNN/cvs/@a5000+/c8000", want: WaypointActions{ClimbAltitude: 8000}},
		{route: "HUNNN/c8000/@a5000+/cvs", want: WaypointActions{ClimbViaSID: true}},
		{route: "HUNNN/cv13000/@a5000+/c8000", want: WaypointActions{ClimbAltitude: 8000}},
		{route: "HUNNN/cv13000/@a5000+/dvs", want: WaypointActions{DescendViaSTAR: true}},
		{route: "HUNNN/cvs/@a5000+/dv4000", want: WaypointActions{DescendViaSTAR: true, ExceptAltitude: 4000}},
	} {
		t.Run(tc.route, func(t *testing.T) {
			prev, err := parseWaypoints(tc.route)
			if err != nil {
				t.Fatal(err)
			}

			wp := Waypoint{Fix: "HUNNN"}.CarryOverActions(prev[0])
			groups := wp.ActionGroups()
			if len(groups) != 1 {
				t.Fatalf("expected 1 action group, got %d", len(groups))
			}
			if a := groups[0].Actions; a != tc.want {
				t.Errorf("got %+v, want %+v", a, tc.want)
			}
		})
	}
}

// TestActionGroupHeading covers the three ways a waypoint's action groups can
// steer the aircraft. nav flies them and scenario validation reads them, so
// the two agree only as long as both go through here.
func TestActionGroupHeading(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		name string
		fix  string
		want ActionGroupHeadingKind
	}{
		{name: "no actions at all", fix: "WEXUM", want: ActionGroupHeadingNone},
		{name: "a lone open group with no heading", fix: "WEXUM/clearapp", want: ActionGroupHeadingNone},
		{name: "a lone open heading", fix: "WEXUM/h330/clearapp", want: ActionGroupHeadingAssigned},
		{name: "the present heading", fix: "WEXUM/ph", want: ActionGroupHeadingAssigned},
		{name: "a heading that ends at a termination", fix: "WEXUM/h330/@a5000-", want: ActionGroupHeadingManeuvers},
		{name: "a heading in a later group", fix: "WEXUM/h330/@d1/h340", want: ActionGroupHeadingManeuvers},
		{name: "a tracked course", fix: "WEXUM/t330", want: ActionGroupHeadingManeuvers},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wps, err := parseWaypoints(tc.fix)
			if err != nil {
				t.Fatal(err)
			}
			if _, got := ActionGroupHeading(wps[0].ActionGroups()); got != tc.want {
				t.Errorf("ActionGroupHeading = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestSpliceRoutes(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: map[string][]Airway{"Q167": nil}}
	t.Cleanup(func() { testDB = oldDB })

	parse := func(route string) WaypointArray {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		// Routes are spliced once they are finalized, which is where an
		// airway entry is folded into the fix it leaves.
		var e util.ErrorLogger
		wps = wps.takeAirways(testLocator{}, &e)
		if e.HaveErrors() {
			t.Fatalf("%s: unexpected errors", route)
		}
		return wps
	}
	fixes := func(wps WaypointArray) string {
		return strings.Join(util.MapSlice(wps, func(wp Waypoint) string { return wp.Fix }), " ")
	}

	// Routes that don't meet at a fix are joined as they are.
	if got := fixes(SpliceRoutes(parse("BUCYK JSTER SSOXS"), parse("BUZRD SEY"))); got != "BUCYK JSTER SSOXS BUZRD SEY" {
		t.Errorf("unexpected spliced route %q", got)
	}

	// The fix they share becomes one waypoint that keeps the exit route's
	// restriction and the airway the departure's route leaves it on.
	base, next := parse("BUCYK JSTER SSOXS/a10000-/flyover"), parse("SSOXS Q167 RIFLE")
	wps := SpliceRoutes(base, next)
	if got := fixes(wps); got != "BUCYK JSTER SSOXS RIFLE" {
		t.Errorf("unexpected spliced route %q", got)
	}
	if ssoxs := wps[2]; ssoxs.Airway() != "Q167" {
		t.Errorf("expected the merged fix to keep airway Q167, got %q", ssoxs.Airway())
	} else if ar := ssoxs.AltitudeRestriction(); ar == nil || ar.Range != [2]float32{0, 10000} {
		t.Errorf("unexpected merged altitude restriction %+v", ar)
	} else if !ssoxs.FlyOver() {
		t.Error("expected the merged fix to still be a flyover")
	}
	if base[2].Airway() != "" || next[0].Fix != "SSOXS" {
		t.Error("expected the routes being spliced to be left alone")
	}

	// Restrictions both of them give become the range that satisfies each,
	// unless there is no such range, where the exit route's governs.
	wps = SpliceRoutes(parse("JSTER SSOXS/a5000+/s250-"), parse("SSOXS/a13000-/s280- BUZRD"))
	if ar := wps[1].AltitudeRestriction(); ar == nil || ar.Range != [2]float32{5000, 13000} {
		t.Errorf("unexpected merged altitude restriction %+v", ar)
	}
	if sr := wps[1].SpeedRestriction(); sr == nil || sr.Range != [2]float32{0, 250} {
		t.Errorf("unexpected merged speed restriction %+v", sr)
	}
	wps = SpliceRoutes(parse("JSTER SSOXS/a15000+"), parse("SSOXS/a13000- BUZRD"))
	if ar := wps[1].AltitudeRestriction(); ar == nil || ar.Range != [2]float32{15000, MaxAltitude} {
		t.Errorf("unexpected merged altitude restriction %+v", ar)
	}

	// The departure route's actions run after the exit route's own.
	wps = SpliceRoutes(parse("JSTER SSOXS/h090/@a5000+/ho2J"), parse("SSOXS/ho5W BUZRD"))
	groups := wps[1].ActionGroups()
	if len(groups) != 3 {
		t.Fatalf("expected 3 action groups, got %+v", groups)
	}
	if groups[0].Until.Altitude != 5000 || groups[1].Actions.HandoffController != "2J" ||
		groups[2].Actions.HandoffController != "5W" {
		t.Errorf("unexpected merged action groups %+v", groups)
	}

	// A route that names the shared fix more than once collapses into it too.
	if got := fixes(SpliceRoutes(parse("JSTER SPLNT"), parse("SPLNT SPLNT STOKD"))); got != "JSTER SPLNT STOKD" {
		t.Errorf("unexpected spliced route %q", got)
	}
}

func TestShareActionGroups(t *testing.T) {
	parse := func(route string) WaypointArray {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		return wps
	}
	a := parse("AAA/ho72 BBB CCC/h090/@a5000+/ho72 DDD/delete")
	b := parse("EEE/ho72 FFF/ho73 GGG/delete")
	encodedA, encodedB := a.Encode(), b.Encode()

	shared := make(map[WaypointActionGroup][]WaypointActionGroup)
	a.shareActionGroups(shared)
	b.shareActionGroups(shared)

	if a.Encode() != encodedA || b.Encode() != encodedB {
		t.Errorf("sharing changed the routes: %q, %q", a.Encode(), b.Encode())
	}
	sameGroups := func(x, y Waypoint) bool { return &x.ActionGroups()[0] == &y.ActionGroups()[0] }
	if !sameGroups(a[0], b[0]) || !sameGroups(a[3], b[2]) {
		t.Error("expected waypoints with the same lone action group to share it")
	}
	if sameGroups(b[0], b[1]) {
		t.Error("expected waypoints with different actions to keep their own groups")
	}
	if len(shared) != 3 {
		t.Errorf("expected 3 shared groups, got %d", len(shared))
	}

	// A clone is what gets modified, and it leaves the sharers alone.
	c := b.Clone()
	c[0].Extra.ActionGroups[0].Actions.HandoffController = "99"
	c[2].Extra.ActionGroups = append(c[2].Extra.ActionGroups, WaypointActionGroup{})
	if a.Encode() != encodedA || b.Encode() != encodedB {
		t.Errorf("modifying a clone changed the routes: %q, %q", a.Encode(), b.Encode())
	}

	// So does an append to one sharer's groups.
	b[2].Extra.ActionGroups = append(b[2].Extra.ActionGroups,
		WaypointActionGroup{Actions: WaypointActions{TransferComms: true}})
	if a.Encode() != encodedA {
		t.Errorf("appending to a waypoint's groups changed another route: %q", a.Encode())
	}
}
