// aviation/routeparse_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"slices"
	"strings"
	"testing"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

func TestParseWaypointActionGroups(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("_EWR4_4La/h039/@a500+/r055/@IEZA-D4.0+/l290/ho5W")
	if err != nil {
		t.Fatal(err)
	}
	if len(wps) != 1 {
		t.Fatalf("expected 1 waypoint, got %d", len(wps))
	}

	groups := wps[0].ActionGroups()
	if len(groups) != 3 {
		t.Fatalf("expected 3 action groups, got %d", len(groups))
	}
	if groups[0].Actions.Heading.Heading != 39 {
		t.Errorf("expected first heading 39, got %d", groups[0].Actions.Heading.Heading)
	}
	if groups[0].Until.Type != WaypointActionAltitude || groups[0].Until.Altitude != 500 {
		t.Fatalf("unexpected altitude action group: %+v", groups[0])
	}

	if groups[1].Actions.Heading.Turn != TurnRight || groups[1].Actions.Heading.Heading != 55 {
		t.Errorf("expected right turn to heading 55, got turn %v heading %d",
			groups[1].Actions.Heading.Turn, groups[1].Actions.Heading.Heading)
	}
	if groups[1].Until.Type != WaypointActionDME || groups[1].Until.DMEFix != "IEZA" || groups[1].Until.DMEDistance != 4 {
		t.Fatalf("unexpected DME action group: %+v", groups[1])
	}

	if groups[2].Actions.Heading.Turn != TurnLeft || groups[2].Actions.Heading.Heading != 290 {
		t.Errorf("expected left turn to heading 290, got turn %v heading %d",
			groups[2].Actions.Heading.Turn, groups[2].Actions.Heading.Heading)
	}
	if groups[2].Actions.HandoffController != "5W" {
		t.Fatalf("expected final action group handoff to 5W, got %+v", groups[2].Actions)
	}
	if groups[2].Until.Type != WaypointActionNoTermination {
		t.Fatalf("unexpected final action group: %+v", groups[2])
	}
}

func TestParseCourseTermination(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("RNGRR/h200/@crs220 WAVEY")
	if err != nil {
		t.Fatal(err)
	}

	groups := wps[0].ActionGroups()
	if len(groups) != 1 {
		t.Fatalf("expected 1 action group, got %d", len(groups))
	}
	if groups[0].Actions.Heading.Heading != 200 || groups[0].Actions.Heading.Track {
		t.Errorf("expected heading 200, got %+v", groups[0].Actions.Heading)
	}
	if groups[0].Until.Type != WaypointActionCourse || groups[0].Until.Course != 220 {
		t.Fatalf("unexpected course action group: %+v", groups[0])
	}

	encoded := WaypointArray(wps).Encode()
	if !strings.Contains(encoded, "RNGRR/h200/@crs220") {
		t.Fatalf("expected encoded route to round-trip /@crs, got %q", encoded)
	}
}

func TestParseRadialCourseTermination(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("KSEA-34R/h164/@crsSEA-R161 NEVJO")
	if err != nil {
		t.Fatal(err)
	}

	groups := wps[0].ActionGroups()
	if len(groups) != 1 {
		t.Fatalf("expected 1 action group, got %d", len(groups))
	}
	until := groups[0].Until
	if until.Type != WaypointActionCourse || until.Course != 161 || until.CourseFix != "SEA" {
		t.Fatalf("unexpected course action group: %+v", groups[0])
	}

	if encoded := WaypointArray(wps).Encode(); !strings.Contains(encoded, "KSEA-34R/h164/@crsSEA-R161") {
		t.Fatalf("expected encoded route to round-trip /@crs<navaid>-R, got %q", encoded)
	}

	loc := testLocator{
		"KSEA-34R": {-122.308, 47.431},
		"NEVJO":    {-122.310, 47.252},
		"SEA":      {-122.310, 47.435},
	}
	// Without a station declination, the course is referenced to the area's
	// variation.
	wps = wps.InitializeLocations(loc, 40.7, -15, false, nil)
	if v := wps[0].ActionGroups()[0].Until.CourseFixVariation; v != -15 {
		t.Errorf("expected the course to be referenced to the area's variation -15, got %g", v)
	}

	// A VOR's radials are referenced to its station declination instead.
	wps = wps.InitializeLocations(declinationLocator{loc, map[string]float32{"SEA": -19}}, 40.7, -15, false, nil)
	if v := wps[0].ActionGroups()[0].Until.CourseFixVariation; v != -19 {
		t.Errorf("expected the course to be referenced to SEA's declination -19, got %g", v)
	}

	e := &util.ErrorLogger{}
	wps.InitializeLocations(testLocator{"KSEA-34R": {-122.308, 47.431}, "NEVJO": {-122.310, 47.252}}, 40.7, 0, false, e)
	if !e.HaveErrors() {
		t.Error("expected an error for an unknown course navaid")
	}
}

func TestParseCourseTerminationErrors(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct{ route, want string }{
		{"RNGRR/h200/@crs220/l290 WAVEY", "/@crs must be the last trigger"},
		{"RNGRR/h200/@crs220", "has no following fix"},
		{"RNGRR/h200/@crs0 WAVEY", "heading must be between 1-360"},
		{"RNGRR/h200/@crsabc WAVEY", "expected a course after crs"},
		{"RNGRR/h200/@crsHLN-R WAVEY", "expected a radial after HLN-R"},
		{"RNGRR/h200/@crsHLN-R400 WAVEY", "heading must be between 1-360"},
		{"RNGRR/h0 WAVEY", "heading must be between 1-360"},
	} {
		_, err := parseWaypoints(tc.route)
		if err == nil {
			t.Errorf("%s: expected an error", tc.route)
		} else if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected error %q to include %q", tc.route, err, tc.want)
		}
	}
}

func TestParseLegacyModifierAfterActionGroup(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("_EWR4_4La/h039/@a500+/r055/radius2.0/land")
	if err != nil {
		t.Fatal(err)
	}
	if len(wps[0].ActionGroups()) != 2 {
		t.Fatalf("expected 2 action groups, got %d", len(wps[0].ActionGroups()))
	}
	if wps[0].Radius() != 2 {
		t.Fatalf("expected legacy radius modifier to apply after action group, got %.1f", wps[0].Radius())
	}
	if !wps[0].HasLandAction() {
		t.Fatal("expected legacy land modifier to apply after action group")
	}
}

func TestParseActionGroupClearApproachAndDuplicateAltitudes(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("_EWR4_4La/h039/@a500+/r055/clearapp")
	if err != nil {
		t.Fatal(err)
	}
	groups := wps[0].ActionGroups()
	if len(groups) != 2 {
		t.Fatalf("expected 2 action groups, got %d", len(groups))
	}
	if !groups[1].Actions.ClearApproach {
		t.Fatal("expected clearapp in final action group")
	}

	if _, err := parseWaypoints("_EWR4_4La/h039/@a500+/c5000/c10000"); err == nil {
		t.Fatal("expected duplicate climb altitude action to fail")
	}
	if _, err := parseWaypoints("_EWR4_4La/h039/@a500+/d5000/d10000"); err == nil {
		t.Fatal("expected duplicate descend altitude action to fail")
	}
}

func TestParseInterceptApproachFlag(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("AROSLY/intercept FORDS")
	if err != nil {
		t.Fatal(err)
	}
	if !wps[0].HasInterceptApproachAction() {
		t.Fatal("expected /intercept to set the InterceptApproach action")
	}
	if wps[1].HasInterceptApproachAction() {
		t.Fatal("expected /intercept to apply only to its waypoint")
	}

	encoded := WaypointArray(wps).Encode()
	if !strings.Contains(encoded, "AROSLY/intercept") {
		t.Fatalf("expected encoded route to round-trip /intercept, got %q", encoded)
	}
}

// TestSequencedRemovalActions checks that /delete, /land and /intercept join
// the action group they are written in rather than applying to the whole fix,
// so that a trigger can hold them off.
func TestSequencedRemovalActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, route := range []string{"AROSLY/delete FORDS", "AROSLY/land FORDS", "AROSLY/intercept FORDS"} {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatal(err)
		}
		if got := wps.Encode(); got != route {
			t.Errorf("got %q, want %q", got, route)
		}
	}

	const held = "AROSLY/ph/@a4000+/delete FORDS"
	wps, err := parseWaypoints(held)
	if err != nil {
		t.Fatal(err)
	}
	groups := wps[0].ActionGroups()
	if len(groups) != 2 {
		t.Fatalf("expected 2 action groups, got %d", len(groups))
	}
	if groups[0].Actions.Delete {
		t.Error("/delete after the trigger landed in the group before it")
	}
	if !groups[1].Actions.Delete {
		t.Error("/delete didn't land in the group after the trigger")
	}
	if got := wps.Encode(); got != held {
		t.Errorf("got %q, want %q", got, held)
	}
}

func TestParseActionGroupErrorIncludesWaypointContext(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	_, err := parseWaypoints("KJFK-13R/h314/@4 SKORR")
	if err == nil {
		t.Fatal("expected invalid action termination")
	}
	for _, want := range []string{"KJFK-13R/h314/@4", "/@4", "unknown trigger"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("expected error %q to include %q", err, want)
		}
	}
}

// A /@d trigger is a distance flown in nautical miles; it round-trips and
// takes no + or - since distance flown only increases.
func TestParseDistanceTrigger(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	route := "NETAA/t338/@d7.9/lt208/@crs178 REYLO"
	wps, err := parseWaypoints(route)
	if err != nil {
		t.Fatal(err)
	}
	if got := wps.Encode(); got != route {
		t.Errorf("expected %q to round-trip, got %q", route, got)
	}
	groups := wps[0].ActionGroups()
	if len(groups) != 2 {
		t.Fatalf("expected 2 action groups, got %d", len(groups))
	}
	if until := groups[0].Until; until.Type != WaypointActionDistance || until.Distance != 7.9 {
		t.Errorf("expected a 7.9nm distance termination, got %+v", until)
	}

	for _, tc := range []struct{ route, want string }{
		{"NETAA/t338/@d REYLO", "unknown trigger"},
		{"NETAA/t338/@d0 REYLO", "must be positive"},
		{"NETAA/t338/@d7.9+ REYLO", "invalid distance"},
		{"NETAA/t338/@dx REYLO", "invalid distance"},
	} {
		_, err := parseWaypoints(tc.route)
		if err == nil {
			t.Errorf("%s: expected an error", tc.route)
		} else if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected error %q to include %q", tc.route, err, tc.want)
		}
	}
}

func TestParseMultipleRestrictionsIsError(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	_, err := parseWaypoints("BACAS/a10000-/a8000+/s210 FRING")
	if err == nil {
		t.Fatal("expected error for multiple altitude restrictions on one fix")
	}
	for _, want := range []string{"BACAS/a10000-/a8000+/s210", "multiple altitude restrictions"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("expected error %q to include %q", err, want)
		}
	}

	if _, err := parseWaypoints("BACAS/a8000-10000/s210 FRING"); err != nil {
		t.Fatalf("unexpected error for altitude range: %v", err)
	}

	_, err = parseWaypoints("BACAS/a8000-10000/s250/s250 FRING")
	if err == nil {
		t.Fatal("expected error for multiple speed restrictions on one fix")
	}
	if !strings.Contains(err.Error(), "multiple speed restrictions") {
		t.Fatalf("unexpected error %q", err)
	}
}

// A real-world route from the city-pair database is space-separated fix and
// airway identifiers, with none of the "/" modifiers the scenario route parser
// understands. Every waypoint that survives has a location to fly to.
func TestRouteWaypoints(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: map[string][]Airway{
		"Q75": {{Name: "Q75", Fixes: []AirwayFix{{Fix: "BIGGY"}, {Fix: "MIDDL"}, {Fix: "TEUFL"}}}},
	}}
	t.Cleanup(func() { testDB = oldDB })

	loc := testLocator{
		"BIGGY": math.Point2LL{-74.5, 40.4},
		"MIDDL": math.Point2LL{-75.5, 39.4},
		"TEUFL": math.Point2LL{-76.5, 38.4},
		"TPA":   math.Point2LL{-82.5, 28.0},
	}

	// SLI341/019 is a radial/DME fix: the database has a handful and none of
	// them can be placed, so they drop out rather than derailing the route.
	wps := RouteWaypoints(testLocator{}, "BIGGY Q75 TEUFL DADES2 SLI341/019 TPA", nil).
		InitializeLocations(loc, 45, 12, true /* allowSlop */, nil)

	var got []string
	for _, wp := range wps {
		if wp.Location.IsZero() {
			t.Errorf("waypoint %q has no location", wp.Fix)
		}
		got = append(got, wp.Fix)
	}
	want := []string{"BIGGY", "MIDDL", "TEUFL", "TPA"}
	if !slices.Equal(got, want) {
		t.Errorf("route waypoints = %v, want %v", got, want)
	}
}

// A route written by hand that names two airways in a row has lost the fix
// where they meet, and only the first of them can be flown. The published
// routes are mended by cmd/importroutes, so one that reaches here is a
// mistake to report.
func TestRouteWaypointsDoubledAirway(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: map[string][]Airway{"V16": nil, "V17": nil, "V23": nil}}
	t.Cleanup(func() { testDB = oldDB })

	var e util.ErrorLogger
	var got []string
	for _, wp := range RouteWaypoints(testLocator{}, "ALPHA V16 V17 BRAVO V23 CHRLI", &e) {
		if name := wp.Airway(); name != "" {
			got = append(got, wp.Fix+" "+name)
		} else {
			got = append(got, wp.Fix)
		}
	}
	// The doubled V17 is dropped; the single V23 after it still attaches.
	want := []string{"ALPHA V16", "BRAVO V23", "CHRLI"}
	if !slices.Equal(got, want) {
		t.Errorf("route waypoints = %v, want %v", got, want)
	}

	errs := slices.Collect(e.Errors())
	if !slices.ContainsFunc(errs, func(s string) bool { return strings.Contains(s, "another airway") }) {
		t.Errorf("expected an error mentioning a doubled airway, got %v", errs)
	}
}

func TestParseRadialTermination(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	const route = "KDLS-25/t069/@a647+/h120/@LTJ-R165/tLTJ-R165/@a4000+ LTJ"
	wps, err := parseWaypoints(route)
	if err != nil {
		t.Fatal(err)
	}
	if got := wps.Encode(); got != route {
		t.Errorf("expected the route to round-trip, got %q", got)
	}

	groups := wps[0].ActionGroups()
	if len(groups) != 3 {
		t.Fatalf("expected 3 action groups, got %d", len(groups))
	}
	if groups[1].Actions.Heading.Heading != 120 || groups[1].Actions.Heading.Track {
		t.Errorf("expected heading 120, got %+v", groups[1].Actions.Heading)
	}
	if groups[1].Until.Type != WaypointActionRadial || groups[1].Until.Radial != 165 || groups[1].Until.RadialFix != "LTJ" {
		t.Fatalf("unexpected radial action group: %+v", groups[1])
	}
	if h := groups[2].Actions.Heading; h.Heading != 165 || !h.Track || h.Fix != "LTJ" {
		t.Errorf("expected the LTJ 165 radial to be tracked, got %+v", h)
	}
	if groups[2].Until.Type != WaypointActionAltitude || groups[2].Until.Altitude != 4000 {
		t.Fatalf("unexpected altitude action group: %+v", groups[2])
	}

	loc := testLocator{
		"KDLS-25": {-121.16, 45.62},
		"LTJ":     {-121.10, 45.71},
	}
	wps = wps.InitializeLocations(loc, 45, -15, false, nil)
	groups = wps[0].ActionGroups()
	if groups[1].Until.RadialFixLocation.IsZero() {
		t.Error("expected initialized radial fix location")
	}
	if groups[2].Actions.Heading.FixLocation.IsZero() {
		t.Error("expected initialized tracked radial fix location")
	}
	// Without a station declination, the radial is referenced to the area's
	// variation.
	if v := groups[1].Until.RadialFixVariation; v != -15 {
		t.Errorf("expected the radial to be referenced to the area's variation -15, got %g", v)
	}
	if v := groups[2].Actions.Heading.FixVariation; v != -15 {
		t.Errorf("expected the tracked radial to be referenced to the area's variation -15, got %g", v)
	}

	// A VOR's radials are referenced to its station declination instead.
	wps = wps.InitializeLocations(declinationLocator{loc, map[string]float32{"LTJ": -21}}, 45, -15, false, nil)
	groups = wps[0].ActionGroups()
	if v := groups[1].Until.RadialFixVariation; v != -21 {
		t.Errorf("expected the radial to be referenced to LTJ's declination -21, got %g", v)
	}
	if v := groups[2].Actions.Heading.FixVariation; v != -21 {
		t.Errorf("expected the tracked radial to be referenced to LTJ's declination -21, got %g", v)
	}

	e := &util.ErrorLogger{}
	wps.InitializeLocations(testLocator{"KDLS-25": {-121.16, 45.62}}, 45, 0, false, e)
	if !e.HaveErrors() {
		t.Error("expected an error for an unknown radial navaid")
	}
}

func TestParseRadialTrack(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	// A radial to track is a heading action with the navaid as its fix.
	for _, tc := range []struct {
		route string
		turn  TurnDirection
	}{
		{"KSNS-8/tSNS-R255", TurnClosest},
		{"KSNS-8/ltSNS-R255", TurnLeft},
		{"KSNS-8/rtSNS-R255", TurnRight},
	} {
		wps, err := parseWaypoints(tc.route)
		if err != nil {
			t.Fatalf("%s: %v", tc.route, err)
		}
		if got := wps.Encode(); got != tc.route {
			t.Errorf("expected %q to round-trip, got %q", tc.route, got)
		}
		groups := wps[0].ActionGroups()
		if len(groups) != 1 {
			t.Fatalf("%s: expected 1 action group, got %d", tc.route, len(groups))
		}
		if h := groups[0].Actions.Heading; h.Heading != 255 || !h.Track || h.Fix != "SNS" || h.Turn != tc.turn {
			t.Errorf("%s: unexpected heading action %+v", tc.route, h)
		}
		if groups[0].Until.Type != WaypointActionNoTermination {
			t.Errorf("%s: unexpected termination %+v", tc.route, groups[0].Until)
		}
	}
}

func TestParseRadialErrors(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct{ route, want string }{
		{"KSNS-8/hSNS-R255", "can only be tracked"},
		{"KSNS-8/lSNS-R255", "can only be tracked"},
		{"KSNS-8/h084/@a484+/rSNS-R255", "can only be tracked"},
		{"KDLS-25/h120/@LTJ-R", "expected a radial after LTJ-R"},
		{"KDLS-25/h120/@-R165", "expected a radial as NAVAID-R"},
		{"KDLS-25/h120/@LTJ-R0", "heading must be between 1-360"},
	} {
		_, err := parseWaypoints(tc.route)
		if err == nil {
			t.Errorf("%s: expected an error", tc.route)
		} else if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected error %q to include %q", tc.route, err, tc.want)
		}
	}
}

func TestParseArcDirection(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		route     string
		direction DMEArcDirection
		radius    float32
	}{
		{"TOMDY/arc7SSI SAUSE", DMEArcDirectionUnset, 7},
		{"TOMDY/larc7SSI SAUSE", DMEArcDirectionCounterClockwise, 7},
		{"TOMDY/rarc2.54SSI SAUSE", DMEArcDirectionClockwise, 2.54},
		{"WUPMA/rarc7.5 ALABE", DMEArcDirectionClockwise, 0},
	} {
		wps, err := parseWaypoints(tc.route)
		if err != nil {
			t.Fatalf("%s: %v", tc.route, err)
		}
		arc := wps[0].Arc()
		if arc == nil {
			t.Fatalf("%s: expected an arc", tc.route)
		}
		if arc.Direction != tc.direction || arc.Radius != tc.radius {
			t.Errorf("%s: got arc %+v", tc.route, *arc)
		}
		if got := wps.Encode(); got != tc.route {
			t.Errorf("expected %q to round-trip, got %q", tc.route, got)
		}
	}
}

func TestParseActionsIntoGroups(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	// Actions at a fix form a single open action group and round-trip.
	for _, route := range []string{"RNGRR/h223", "RNGRR/h223/ho5W/c5000", "KJFK-4L/ho5S/@a2500+"} {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatalf("%s: %v", route, err)
		}
		if groups := wps[0].ActionGroups(); len(groups) != 1 {
			t.Errorf("%s: expected 1 action group, got %+v", route, groups)
		}
		if got := wps.Encode(); got != route {
			t.Errorf("expected %q to round-trip, got %q", route, got)
		}
	}

	wps, err := parseWaypoints("RNGRR/h223/ho5W/c5000")
	if err != nil {
		t.Fatal(err)
	}
	actions := wps[0].ActionGroups()[0].Actions
	if actions.Heading.Heading != 223 || actions.HandoffController != "5W" || actions.ClimbAltitude != 5000 {
		t.Errorf("unexpected actions %+v", actions)
	}

	// Actions after a termination start the next group; a termination
	// ends the group the actions before it were merged into.
	wps, err = parseWaypoints("KLGB-12/h301/@a400+/ho4R/h200/@a3000+/ho6K")
	if err != nil {
		t.Fatal(err)
	}
	groups := wps[0].ActionGroups()
	if len(groups) != 3 {
		t.Fatalf("expected 3 action groups, got %+v", groups)
	}
	if g := groups[1]; g.Actions.HandoffController != "4R" || g.Actions.Heading.Heading != 200 ||
		g.Until.Type != WaypointActionAltitude || g.Until.Altitude != 3000 {
		t.Errorf("unexpected second group %+v", g)
	}
	if g := groups[2]; g.Actions.HandoffController != "6K" || g.Until.Type != WaypointActionNoTermination {
		t.Errorf("unexpected third group %+v", g)
	}
}

func TestParseTriggerErrors(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct{ route, want string }{
		{"KJFK-4L/@a2000+/l110", "trigger /@a2000+ must follow an action; use /ph"},
		{"KJFK-4L/h044/@a2000+/@a3000+", "trigger /@a3000+ must follow an action"},
		{"KJFK-4L/h044/@a70000+", "between 0 and 60000"},
		{"KJFK-4L/h044/@IEZA-D0+", "must be positive"},
		{"KJFK-4L/h044/@IEZA-Dx+", "invalid DME distance"},
		{"KJFK-4L/h044/@-D2.0+", "expected a navaid before -D"},
		{"KJFK-4L/h044/@4000", "unknown trigger"},
		{"KJFK-4L/h044/@a2000", "followed by + (at or above) or - (at or below)"},
		{"KJFK-4L/h044/@IEZA-D2.0", "followed by + (at or beyond) or - (within)"},
	} {
		_, err := parseWaypoints(tc.route)
		if err == nil {
			t.Errorf("%s: expected an error", tc.route)
		} else if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected error %q to include %q", tc.route, err, tc.want)
		}
	}
}

func TestParseTriggerFixWithHyphen(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	const route = "KJFK-4L/h044/@6A1-1-D2.0+/l110/@6A1-1-R090/ph"
	wps, err := parseWaypoints(route)
	if err != nil {
		t.Fatal(err)
	}
	groups := wps[0].ActionGroups()
	if len(groups) != 3 {
		t.Fatalf("expected 3 action groups, got %+v", groups)
	}
	if u := groups[0].Until; u.Type != WaypointActionDME || u.DMEFix != "6A1-1" || u.DMEDistance != 2 {
		t.Errorf("unexpected DME trigger %+v", u)
	}
	if u := groups[1].Until; u.Type != WaypointActionRadial || u.RadialFix != "6A1-1" || u.Radial != 90 {
		t.Errorf("unexpected radial trigger %+v", u)
	}
	if got := wps.Encode(); got != route {
		t.Errorf("expected %q to round-trip, got %q", route, got)
	}
}

func TestParseClimbDescendAltitudes(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	for _, route := range []string{"MERIT/c50", "MERIT/c0", "MERIT/d45", "MERIT/c60100", "MERIT/d1250"} {
		if _, err := parseWaypoints(route); err == nil {
			t.Errorf("%s: expected an error", route)
		} else if !strings.Contains(err.Error(), "multiple of 100 between 100 and 60000 feet") {
			t.Errorf("%s: unexpected error %q", route, err)
		}
	}

	wps, err := parseWaypoints("MERIT/c5000 ROBER/d3000")
	if err != nil {
		t.Fatal(err)
	}
	if a := wps[0].ActionGroups()[0].Actions; a.ClimbAltitude != 5000 || a.DescendAltitude != 0 {
		t.Errorf("unexpected actions %+v", a)
	}
	if a := wps[1].ActionGroups()[0].Actions; a.DescendAltitude != 3000 || a.ClimbAltitude != 0 {
		t.Errorf("unexpected actions %+v", a)
	}

	if _, err := parseWaypoints("GLRIA/a3000+/lhilpt1.0min/pta70000"); err == nil ||
		!strings.Contains(err.Error(), "between 0 and 60000 feet") {
		t.Errorf("expected a range error for /pta70000, got %v", err)
	}
}

func TestApplyActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	const route = "KSFO-10L/h284/@a513+ GNNRR/a2500+ FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"
	for _, tc := range []struct {
		key, value  string
		want        string // encoded route, or "" if an error is expected
		errContains string
	}{
		{key: "GNNRR", value: "hoC35", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+/hoC35 FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		{key: "GNNRR", value: "hoC35/po5J", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+/hoC35/po5J FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		// The value's groups replace the ones charted at the fix, so keeping
		// the charted climb means restating it.
		{key: "KSFO-10L", value: "hoC35", want: "KSFO-10L/hoC35 GNNRR/a2500+ FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		{key: "KSFO-10L", value: "h284/hoC35/@a513+", want: "KSFO-10L/h284/hoC35/@a513+ GNNRR/a2500+ FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		{key: "KSFO-10L", value: "h284/@a513+/hoC35", want: "KSFO-10L/h284/@a513+/hoC35 GNNRR/a2500+ FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		{key: "FIXXX", value: "h123/@a500+/h234/tc/@a1000+/h012", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+ FIXXX/h123/@a500+/h234/tc/@a1000+/h012 BEBOP"},
		{key: "BEBOP", value: "h090", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+ FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP/h090"},
		{key: "BEBOP", value: "delete", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+ FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP/delete"},
		{key: "BEBOP", value: "land", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+ FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP/land"},
		{key: "GNNRR", value: "intercept", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+/intercept FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		{key: "GNNRR", value: "h180/@d2.5/tc", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+/h180/@d2.5/tc FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		// /@crs may end a value when a fix follows on the route.
		{key: "GNNRR", value: "h200/@crs220", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+/h200/@crs220 FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		// Properties: /flyover is set, and a restriction replaces the charted
		// restriction of its kind.
		{key: "GNNRR", value: "flyover/ho", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+/flyover/ho FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		{key: "GNNRR", value: "a5000/s210", want: "KSFO-10L/h284/@a513+ GNNRR/a5000/s210 FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		// A value with no actions or triggers leaves the charted groups alone.
		{key: "FIXXX", value: "a5000", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+ FIXXX/a5000/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		// /ld and /rd give the turn at the fix onto the leg that follows; the
		// flag lands on the next fix, which encodes it on the fix before it.
		{key: "GNNRR", value: "ld", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+/ld FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		{key: "GNNRR", value: "ho/rd", want: "KSFO-10L/h284/@a513+ GNNRR/a2500+/ho/rd FIXXX/h123/@a500+/h234/@a1000+/h012 BEBOP"},
		{key: "NOPE", value: "hoC35", errContains: "not in the route"},
		{key: "GNNRR/@a513+", value: "hoC35", errContains: "triggers go in the value"},
		{key: "GNNRR/h090", value: "hoC35", errContains: "triggers go in the value"},
		{key: "", value: "hoC35", errContains: "no fix"},
		{key: "GNNRR", value: "", errContains: "empty value"},
		{key: "GNNRR", value: "hoC35/", errContains: "no command found after /"},
		{key: "GNNRR", value: "hoC35,po5J", errContains: "not commas"},
		{key: "GNNRR", value: "@a500+", errContains: "must follow an action"},
		{key: "GNNRR", value: "@a", errContains: "must follow an action"},
		{key: "GNNRR", value: "c123", errContains: "invalid waypoint action /c123"},
		{key: "GNNRR", value: "c7000/d3000", errContains: "cannot specify both"},
		{key: "KSFO-10L", value: "h090/h100", errContains: "multiple heading"},
		{key: "GNNRR", value: "bogus", errContains: "unknown fix modifier"},
		{key: "BEBOP", value: "h200/@crs220", errContains: "no following fix"},
		// Waypoint options that describe route structure or approach coding
		// aren't for "waypoint_actions" to give.
		{key: "GNNRR", value: "iaf", errContains: "only actions"},
		{key: "GNNRR", value: "nopt", errContains: "only actions"},
		{key: "GNNRR", value: "arc10HLN", errContains: "only actions"},
		{key: "GNNRR", value: "airwayV23", errContains: "only actions"},
		{key: "GNNRR", value: "radius2", errContains: "only actions"},
		{key: "BEBOP", value: "ld", errContains: "no following fix to turn to"},
		// Offsets get their own test below; only their keys and the options
		// their values may carry are checked here.
		{key: "GNNRR@0.5", value: "flyover/ho", errContains: `/flyover may not be specified at an "@" offset fix`},
		{key: "GNNRR@0.5", value: "a5000", errContains: `restrictions may not be specified at an "@" offset fix`},
		{key: "GNNRR@0.5", value: "ld/ho", errContains: `/ld and /rd may not be specified at an "@" offset fix`},
		{key: "GNNRR@0", value: "hoC35", errContains: "must be greater than 0 and less than 1"},
		{key: "GNNRR@1", value: "hoC35", errContains: "must be greater than 0 and less than 1"},
		{key: "GNNRR@-0.5", value: "hoC35", errContains: "must be greater than 0 and less than 1"},
		{key: "GNNRR@1.5", value: "hoC35", errContains: "must be greater than 0 and less than 1"},
		{key: "GNNRR@abc", value: "hoC35", errContains: "invalid offset"},
		// ParseFloat takes these without complaint.
		{key: "GNNRR@nan", value: "hoC35", errContains: "must be greater than 0 and less than 1"},
		{key: "GNNRR@inf", value: "hoC35", errContains: "must be greater than 0 and less than 1"},
		{key: "GNNRR@", value: "hoC35", errContains: "invalid offset"},
		{key: "@0.5", value: "hoC35", errContains: "no fix"},
		{key: "FIXXX@0.5/@a500+", value: "tc", errContains: "triggers go in the value"},
	} {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Fatal(err)
		}
		fix, offset, err := parseWaypointActionKey(tc.key)
		if err == nil {
			wps, err = wps.applyActions(fix, offset, tc.value)
		}
		if tc.errContains != "" {
			if err == nil || !strings.Contains(err.Error(), tc.errContains) {
				t.Errorf("%q %q: expected error containing %q, got %v", tc.key, tc.value, tc.errContains, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q %q: %v", tc.key, tc.value, err)
		} else if got := wps.Encode(); got != tc.want {
			t.Errorf("%q %q: got %q, want %q", tc.key, tc.value, got, tc.want)
		}
	}
}

// TestInsertOffsetActions covers "waypoint_actions" keys that place their
// actions at a point along the leg after their fix.
func TestInsertOffsetActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	// The fixes run east along a line so that the interpolated points fall
	// where arithmetic says they do.
	const nmPerLongitude = 60
	at := func(x float32) math.Point2LL { return math.NM2LL([2]float32{x, 0}, nmPerLongitude) }
	loc := declinationLocator{
		testLocator{"BLARK": at(0), "CKING": at(10), "DRIFT": at(30), "HLN": at(5)},
		map[string]float32{"HLN": 11},
	}

	route := func(t *testing.T, s string) WaypointArray {
		t.Helper()
		wps, err := parseWaypoints(s)
		if err != nil {
			t.Fatal(err)
		}
		var e util.ErrorLogger
		wps = wps.InitializeLocations(loc, nmPerLongitude, 0, false, &e)
		if e.HaveErrors() {
			t.Fatal(e.String())
		}
		return wps
	}

	// offset does with a key what the SID and arrival paths do: parse it,
	// insert the point, and then place it along with the rest of the route.
	offset := func(wps WaypointArray, key, actions string, e *util.ErrorLogger) (WaypointArray, error) {
		fix, off, err := parseWaypointActionKey(key)
		if err != nil {
			return wps, err
		}
		if wps, err = wps.applyActions(fix, off, actions); err != nil {
			return wps, err
		}
		return wps.InitializeLocations(loc, nmPerLongitude, 0, false, e), nil
	}

	insert := func(t *testing.T, wps WaypointArray, key, actions string) WaypointArray {
		t.Helper()
		var e util.ErrorLogger
		wps, err := offset(wps, key, actions, &e)
		if err != nil {
			t.Fatal(err)
		}
		if e.HaveErrors() {
			t.Fatal(e.String())
		}
		return wps
	}

	t.Run("the point goes where the offset says", func(t *testing.T) {
		wps := insert(t, route(t, "BLARK CKING DRIFT"), "CKING@.75", "hoC35")
		if got, want := wps.Encode(), "BLARK CKING _CKING-DRIFT@0.75/hoC35 DRIFT"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		if got, want := wps[2].Location, at(25); got != want {
			t.Errorf("location %s, want %s", got.DDString(), want.DDString())
		}
	})

	t.Run("several on a leg are flown in order", func(t *testing.T) {
		// The keys sort the other way round: '.' comes before '0'.
		wps := insert(t, route(t, "BLARK CKING DRIFT"), "CKING@.7", "ho")
		wps = insert(t, wps, "CKING@0.5", "spspAB")
		want := "BLARK CKING _CKING-DRIFT@0.5/spspAB _CKING-DRIFT@0.7/ho DRIFT"
		if got := wps.Encode(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("an action's own fix is located", func(t *testing.T) {
		wps := insert(t, route(t, "BLARK CKING DRIFT"), "CKING@.5", "tHLN-R090")
		h := wps[2].ActionGroups()[0].Actions.Heading
		if h.FixLocation != at(5) || h.FixVariation != 11 {
			t.Errorf("heading fix at %s variation %f", h.FixLocation.DDString(), h.FixVariation)
		}
	})

	// Every fix of every charted SID and STAR does locate, so this is the
	// defensive case: were one ever to go missing where slop keeps the route,
	// interpolating toward its zero location would put the point an ocean away
	// and, since that location isn't zero, keep it when the fix is dropped.
	t.Run("the far end of the leg is missing", func(t *testing.T) {
		away := func(x float32) math.Point2LL { return math.NM2LL([2]float32{600 + x, 2400}, nmPerLongitude) }
		slop := declinationLocator{testLocator{"BLARK": away(0), "CKING": away(10)}, nil}

		wps, err := parseWaypoints("BLARK CKING DRIFT")
		if err != nil {
			t.Fatal(err)
		}
		fix, off, err := parseWaypointActionKey("CKING@0.5")
		if err != nil {
			t.Fatal(err)
		}
		if wps, err = wps.applyActions(fix, off, "hoC35"); err != nil {
			t.Fatal(err)
		}
		var e util.ErrorLogger
		wps = wps.InitializeLocations(slop, nmPerLongitude, 0, true, &e)
		if got, want := wps.Encode(), "BLARK CKING"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	for _, tc := range []struct {
		name, key, errContains string
		arc                    bool
		airway                 string
		turn                   bool
		already                string
	}{
		{name: "no fix after it", key: "DRIFT@0.5", errContains: "ends the route"},
		{name: "not on the route", key: "NOPE@0.5", errContains: "not in the route"},
		{name: "along a DME arc", key: "CKING@0.5", arc: true, errContains: "DME arc"},
		// The airway's fixes come between the two, so the offset would not be
		// measured to the fix the key's author sees next in the route.
		{name: "along an airway", key: "CKING@0.5", airway: "V23", errContains: "V23 follows it"},
		// The turn at CKING is made toward the point, so the direction on the
		// far fix would never be consulted.
		{name: "a turn direction on the leg", key: "CKING@0.5", turn: true,
			errContains: "a point partway along it would defeat"},
		// Distinct keys, but they name the same fraction of the same leg.
		{name: "two keys on the same point", key: "CKING@0.50", already: "CKING@.5",
			errContains: "another key already puts a point there"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wps := route(t, "BLARK CKING DRIFT")
			if tc.arc {
				wps[1].InitExtra().Arc = &DMEArc{Fix: "HLN", Radius: 5}
			}
			if tc.airway != "" {
				wps[1].InitExtra().Airway = tc.airway
			}
			if tc.turn {
				wps[2].SetTurn(TurnLeft)
			}
			if tc.already != "" {
				wps = insert(t, wps, tc.already, "ho")
			}
			var e util.ErrorLogger
			if _, err := offset(wps, tc.key, "ho", &e); err == nil ||
				!strings.Contains(err.Error(), tc.errContains) {
				t.Errorf("expected error containing %q, got %v", tc.errContains, err)
			}
		})
	}
}

func TestResolveActionControllers(t *testing.T) {
	resolve := func(cp ControlPosition) ControlPosition {
		if cp == "C35" {
			return "NCT_C35"
		}
		return cp
	}
	for _, tc := range []struct{ in, want string }{
		{"hoC35", "hoNCT_C35"},
		{"hoC35/po5J", "hoNCT_C35/po5J"},
		{"tc/poC35/h090", "tc/poNCT_C35/h090"},
		{"bogus/hoC35", "bogus/hoNCT_C35"},
		// Triggers and properties pass through untouched.
		{"h284/hoC35/@a513+", "h284/hoNCT_C35/@a513+"},
		{"flyover/poC35", "flyover/poNCT_C35"},
	} {
		if got := ResolveActionControllers(tc.in, resolve); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseClearedToFiledAltitude(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("HUNNN/h330/@a5000+/c19000/ho/cfiled ZARTZ")
	if err != nil {
		t.Fatal(err)
	}
	groups := wps[0].ActionGroups()
	if len(groups) != 2 || !groups[1].Actions.ClearedToFiledAltitude || groups[0].Actions.ClearedToFiledAltitude {
		t.Errorf("expected /cfiled in the second action group, got %+v", groups)
	}
	if !groups[1].Actions.HasSimActions() {
		t.Error("expected /cfiled to be an action the sim carries out")
	}
	if encoded := wps.Encode(); !strings.Contains(encoded, "/@a5000+/ho/c19000/cfiled") {
		t.Errorf("expected encoded route to round-trip /cfiled, got %q", encoded)
	}
}

func TestParseProcedureActions(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("HUNNN/cvs ZARTZ/h330/@a5000+/dvs")
	if err != nil {
		t.Fatal(err)
	}
	if !wps[0].ActionGroups()[0].Actions.ClimbViaSID || !wps[0].HasAltitudeActions() {
		t.Error("expected /cvs to set ClimbViaSID")
	}
	if groups := wps[1].ActionGroups(); len(groups) != 2 || !groups[1].Actions.DescendViaSTAR {
		t.Errorf("expected /dvs in the second action group, got %+v", groups)
	}
	if encoded := wps.Encode(); !strings.Contains(encoded, "HUNNN/cvs") ||
		!strings.Contains(encoded, "/@a5000+/dvs") {
		t.Errorf("expected encoded route to round-trip /cvs and /dvs, got %q", encoded)
	}

	wps, err = parseWaypoints("HUNNN/cv13000 ZARTZ/h330/@a5000+/dv11000")
	if err != nil {
		t.Fatal(err)
	}
	if a := wps[0].ActionGroups()[0].Actions; !a.ClimbViaSID || a.ExceptAltitude != 13000 {
		t.Errorf("expected /cv13000 to climb via the SID except 13,000, got %+v", a)
	}
	if groups := wps[1].ActionGroups(); len(groups) != 2 ||
		groups[1].Actions != (WaypointActions{DescendViaSTAR: true, ExceptAltitude: 11000}) {
		t.Errorf("expected /dv11000 in the second action group, got %+v", groups)
	}
	if encoded := wps.Encode(); !strings.Contains(encoded, "HUNNN/cv13000") ||
		!strings.Contains(encoded, "/@a5000+/dv11000") {
		t.Errorf("expected encoded route to round-trip /cv and /dv, got %q", encoded)
	}

	for _, route := range []string{"HUNNN/c5000/cvs", "HUNNN/dvs/d5000", "HUNNN/cvs/dvs", "HUNNN/cv5000/dvs",
		"HUNNN/cvs/cv5000"} {
		if _, err := parseWaypoints(route); err == nil {
			t.Errorf("%s: expected conflicting altitude actions to fail", route)
		}
	}
}
