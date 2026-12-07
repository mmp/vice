// aviation/locate_test.go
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

// suggestingLocator is a testLocator that offers the same alternatives to
// any fix it can't locate.
type suggestingLocator struct {
	testLocator
	similar []string
}

func (sl suggestingLocator) Similar(fix string) []string { return sl.similar }

func TestInitializeLocationsSuggestsFixes(t *testing.T) {
	loc := testLocator{
		"JFK":   {-73.779, 40.640},
		"MREI":  {-73.900, 40.800},  // ~11nm from JFK
		"MERIT": {-73.130, 41.380},  // ~50nm
		"MERIK": {-118.408, 33.943}, // across the country
	}
	locate := func(loc Locator) string {
		var e util.ErrorLogger
		WaypointArray{{Fix: "JFK"}, {Fix: "MREIT"}}.InitializeLocations(loc, 45, 0, false, &e)
		return e.String()
	}

	msg := locate(suggestingLocator{loc, []string{"MERIK", "MERIT", "MREIS", "MREI"}})
	if !strings.Contains(msg, "Did you mean: MREI (") {
		t.Errorf("expected the nearest alternative MREI to be offered first, got %q", msg)
	}
	if !strings.Contains(msg, " MERIT (") {
		t.Errorf("expected MERIT to be offered, got %q", msg)
	}
	if strings.Contains(msg, "MERIK") || strings.Contains(msg, "MREIS") {
		t.Errorf("expected no distant or unlocatable alternatives, got %q", msg)
	}

	if msg := locate(loc); !strings.Contains(msg, "unable to locate waypoint") || strings.Contains(msg, "Did you mean") {
		t.Errorf("expected an unknown-waypoint error with no alternatives, got %q", msg)
	}

	// With no location to measure from, all of the alternatives are offered
	// as the locator gives them.
	var e util.ErrorLogger
	p := ScenarioPoint2LL{String: "MREIT"}
	p.Resolve(suggestingLocator{loc, []string{"MERIK", "MERIT"}}, "center", &e)
	if msg := e.String(); !strings.HasSuffix(msg, `unknown point "MREIT" in "center". Did you mean: MERIK MERIT`) {
		t.Errorf("expected MERIK and MERIT to be offered, got %q", msg)
	}
}

func TestInitializeActionGroupDMEFix(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: make(map[string][]Airway)}
	t.Cleanup(func() { testDB = oldDB })

	wps, err := parseWaypoints("_EWR4_4La/r055/@IEZA-D4.0+/l290")
	if err != nil {
		t.Fatal(err)
	}

	loc := testLocator{
		"_EWR4_4La": {-74.161563, 40.695431},
		"IEZA":      {-74.161563, 40.695431},
	}
	wps = wps.InitializeLocations(loc, 45, 0, false, nil)

	groups := wps[0].ActionGroups()
	if len(groups) == 0 {
		t.Fatal("expected action groups")
	}
	if groups[0].Until.DMEFixLocation.IsZero() {
		t.Fatal("expected initialized DME fix location")
	}
	if groups[0].Until.DMEFixElevation != 33 {
		t.Fatalf("expected initialized DME fix elevation 33, got %d", groups[0].Until.DMEFixElevation)
	}
}

// An airway names the fixes between the waypoints on either side of it, so a
// route can neither begin nor end with one and a fix modifier has nothing to
// attach to. None of that is known when the route string is parsed, since it
// takes the published airways, so takeAirways is what reports it.
func TestTakeAirwayErrors(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: map[string][]Airway{"V16": nil, "V17": nil}}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct{ route, want string }{
		{"V16 ALPHA", "can't begin"},
		{"V16 V17 ALPHA", "can't begin"},
		{"ALPHA V16", "can't end"},
		{"ALPHA V16/a100 BRAVO", "fix modifiers"},
		// A turn is carried on the fix turned to, so one written before an
		// airway has no fix left to apply to.
		{"ALPHA/ld V16 BRAVO", "/ld or /rd"},
		// An airway is carried on the fix it leaves, so a second in a row
		// would overwrite the first.
		{"ALPHA V16 V17 BRAVO", "another airway"},
	} {
		wps, err := parseWaypoints(tc.route)
		if err != nil {
			t.Errorf("%s: %v", tc.route, err)
			continue
		}

		var e util.ErrorLogger
		wps.takeAirways(testLocator{}, &e)

		errs := slices.Collect(e.Errors())
		if !slices.ContainsFunc(errs, func(s string) bool { return strings.Contains(s, tc.want) }) {
			t.Errorf("%s: expected an error mentioning %q, got %v", tc.route, tc.want, errs)
		}
	}
}

// A filed route can name the same fix on both sides of an airway, which names
// no stretch of it. Walking from one to the other would run off the front of
// the airway looking for a fix it started on.
func TestAirwayBetweenSameFix(t *testing.T) {
	airway := Airway{
		Name:  "T314",
		Fixes: []AirwayFix{{Fix: "BAF"}, {Fix: "GDM"}, {Fix: "MANCH"}},
	}
	if wps, ok := airway.WaypointsBetween("GDM", "GDM"); ok {
		t.Errorf("WaypointsBetween(GDM, GDM) = %v, true; want nil, false", wps)
	}

	oldDB := testDB
	testDB = testDatabase{Airways: map[string][]Airway{"T314": {airway}}}
	t.Cleanup(func() { testDB = oldDB })

	loc := testLocator{
		"ORH":   math.Point2LL{-71.87, 42.27},
		"GDM":   math.Point2LL{-72.54, 42.58},
		"MANCH": math.Point2LL{-71.51, 42.87},
		"MHT":   math.Point2LL{-71.44, 42.93},
	}
	wps := RouteWaypoints(loc, "ORH GDM T314 GDM MANCH MHT", nil).
		InitializeLocations(loc, 45, 0, true /* allowSlop */, nil)

	var got []string
	for _, wp := range wps {
		got = append(got, wp.Fix)
	}
	want := []string{"ORH", "GDM", "GDM", "MANCH", "MHT"}
	if !slices.Equal(got, want) {
		t.Errorf("route waypoints = %v, want %v", got, want)
	}
}
