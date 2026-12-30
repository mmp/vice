// aviation/overflight_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"testing"

	"github.com/mmp/vice/util"
)

// A route made only of airway names leaves takeAirways with nothing to fold
// them onto, so finalizing has to report that and stop rather than index into
// the empty result.
func TestOverflightAllAirwayRouteReportsRatherThanPanics(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airways: map[string][]Airway{"J80": nil, "J81": nil}}
	t.Cleanup(func() { testDB = oldDB })

	for _, route := range []string{"J80", "J80 J81"} {
		wps, err := parseWaypoints(route)
		if err != nil {
			t.Errorf("%s: %v", route, err)
			continue
		}

		of := Overflight{Waypoints: wps}
		var e util.ErrorLogger
		of.Finalize(testLocator{}, 60, 0, nil, nil, func(string) bool { return true }, &e)

		if !e.HaveErrors() {
			t.Errorf("%s: expected an error, got none", route)
		}
	}
}

func TestCheckFlightStripRoute(t *testing.T) {
	for route, wantError := range map[string]bool{
		"":                    false,
		"FIXAA FIXBB STARR1":  false,
		"/. FIXAA STARR1":     false,
		"FIXAA/a100 FIXBB/ho": true,
	} {
		var e util.ErrorLogger
		checkFlightStripRoute(route, &e)
		if e.HaveErrors() != wantError {
			t.Errorf("%q: errors %q, want error = %v", route, e.String(), wantError)
		}
	}
}
