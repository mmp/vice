// aviation/airport_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"strings"
	"testing"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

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

func TestNegativeVFRRates(t *testing.T) {
	oldDB := testDB
	testDB = testDatabase{Airports: map[ICAOAirportCode]testAirport{
		"KTST": {Id: "KTST", Location: math.Point2LL{-93, 45}, Runways: []Runway{{Id: "12"}}},
	}}
	t.Cleanup(func() { testDB = oldDB })

	for _, tc := range []struct {
		random, route float32
		ok            bool
	}{
		{5, 2, true},
		{-5, 20, false},
		{5, -2, false},
	} {
		ap := &Airport{}
		ap.VFR.Randoms.Rate = tc.random
		ap.VFR.Routes = []VFRRouteSpec{{Name: "shoreline", Rate: tc.route, Destination: "KTST"}}
		var e util.ErrorLogger
		ap.Finalize("KTST", testLocator{}, 45, 0, nil, nil, nil, func(string) bool { return true }, nil, &e)
		if ok := !strings.Contains(e.String(), "negative"); ok != tc.ok {
			t.Errorf("rates %.0f and %.0f: accepted %v, expected %v: %s", tc.random, tc.route, ok, tc.ok, e.String())
		}
	}
}
