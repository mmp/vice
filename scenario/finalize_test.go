// scenario/finalize_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// A location written in a scenario or facility configuration may name a fix as
// well as give a latitude-longitude, and which fixes exist isn't known until
// the scenario is finalized. So the JSON-facing field holds text until then: a
// math.Point2LL that JSON writes into directly can only take the lat-long
// spellings, which silently drops the names the documentation offers.
func TestLocationFieldsAreTextUntilFinalized(t *testing.T) {
	// Fields that hold an already-resolved location. They have a JSON name
	// because the sim is serialized to clients and into the config file, not
	// because anyone writes them by hand.
	resolved := map[string]bool{
		"aviation.Waypoint.Location": true,
	}

	pointType := reflect.TypeFor[math.Point2LL]()

	// bottom gives the type a field holds once slices, arrays, maps and
	// pointers are peeled away, stopping at Point2LL since it is itself an
	// array.
	var bottom func(t reflect.Type) reflect.Type
	bottom = func(t reflect.Type) reflect.Type {
		if t == pointType {
			return t
		}
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			return bottom(t.Elem())
		}
		return t
	}

	var found []string
	seen := make(map[reflect.Type]bool)

	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		if t = bottom(t); t.Kind() != reflect.Struct || t == pointType || seen[t] {
			return
		}
		seen[t] = true

		for f := range t.Fields() {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if f.PkgPath != "" || name == "-" { // JSON can't write it
				continue
			}
			if bottom(f.Type) == pointType {
				// An untagged field is written only under its Go name, which
				// is the serialized form rather than anything hand-written.
				if name == "" {
					continue
				}
				pkg := t.PkgPath()
				if i := strings.LastIndex(pkg, "/"); i != -1 {
					pkg = pkg[i+1:]
				}
				found = append(found, pkg+"."+t.Name()+"."+f.Name)
				continue
			}
			walk(f.Type)
		}
	}

	walk(reflect.TypeFor[Group]())
	walk(reflect.TypeFor[sim.FacilityConfig]())

	for _, f := range found {
		if !resolved[f] {
			t.Errorf("%s is a math.Point2LL that JSON writes into; it should be an "+
				"av.ScenarioPoint2LL resolved when the scenario is finalized", f)
		}
	}
}

// TestListedPositions verifies that the scenario's "listed_positions" beats
// its configuration's, which beats the facility's, that only the winning one
// is used, and that its positions are resolved to canonical TCPs.
func TestListedPositions(t *testing.T) {
	sg := &Group{
		FacilityConfig: sim.FacilityConfig{
			ControlPositions: map[sim.TCP]*av.Controller{"4J": {}, "4T": {}, "5E": {}, "N902K": {}},
			HandoffIDs:       []sim.HandoffID{{ID: "N90", StarsID: "N90", SingleCharStarsID: "N"}},
			FacilityAdaptation: sim.FacilityAdaptation{
				ListedPositions: map[sim.TCP]string{"4J": "tower"},
			},
		},
	}

	for _, tc := range []struct {
		name     string
		scenario map[sim.TCP]string
		config   map[sim.TCP]string
		want     map[sim.TCP]string
		wantErr  string
	}{
		{"scenario wins", map[sim.TCP]string{"4T": ""}, map[sim.TCP]string{"5E": "departures"}, map[sim.TCP]string{"4T": ""}, ""},
		{"configuration next", map[sim.TCP]string{}, map[sim.TCP]string{"5E": "departures"}, map[sim.TCP]string{"5E": "departures"}, ""},
		{"then the facility", nil, nil, map[sim.TCP]string{"4J": "tower"}, ""},
		{"short prefix resolves", map[sim.TCP]string{"N2K": "arrivals"}, nil, map[sim.TCP]string{"N902K": "arrivals"}, ""},
		{"unknown position", nil, map[sim.TCP]string{"5E": "", "9Z": ""}, map[sim.TCP]string{"5E": ""}, `configuration "FIN"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Scenario{ConfigurationString: "FIN", ListedPositions: tc.scenario}
			var e util.ErrorLogger
			got := s.listedPositions(sg, &sim.FacilityConfiguration{ListedPositions: tc.config}, &e)
			if !maps.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			errs := slices.Collect(e.Errors())
			if tc.wantErr == "" && len(errs) > 0 {
				t.Errorf("unexpected errors: %v", errs)
			} else if tc.wantErr != "" && (len(errs) != 1 || !strings.Contains(errs[0], tc.wantErr) || !strings.Contains(errs[0], "9Z")) {
				t.Errorf("errors %v, want one naming 9Z and %s", errs, tc.wantErr)
			}
		})
	}

	sg.FacilityConfig.FacilityAdaptation.ListedPositions = nil
	var e util.ErrorLogger
	if got := (&Scenario{}).listedPositions(sg, &sim.FacilityConfiguration{}, &e); got != nil {
		t.Errorf("got %v with no listed_positions anywhere, want nil", got)
	}
}

// TestATISAirports verifies that the scenario's "atis_airports" beats its
// configuration's, which beats the facility's.
func TestATISAirports(t *testing.T) {
	sg := &Group{FacilityConfig: sim.FacilityConfig{FacilityAdaptation: sim.FacilityAdaptation{
		ATISAirports: []av.ICAOAirportCode{"KFAC"},
		Configurations: map[string]*sim.FacilityConfiguration{
			"CFG":  {ATISAirports: []av.ICAOAirportCode{"KCFG"}},
			"NONE": {},
		},
	}}}

	for _, tc := range []struct {
		name     string
		scenario Scenario
		want     []av.ICAOAirportCode
		wantFrom string
	}{
		{"scenario wins", Scenario{ConfigurationString: "CFG", ATISAirports: []av.ICAOAirportCode{"KSCN"}},
			[]av.ICAOAirportCode{"KSCN"}, ""},
		{"configuration next", Scenario{ConfigurationString: "CFG"}, []av.ICAOAirportCode{"KCFG"}, "configurations: CFG"},
		{"then the facility", Scenario{ConfigurationString: "NONE"}, []av.ICAOAirportCode{"KFAC"}, "facility_adaptations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, from := tc.scenario.atisAirports(sg)
			if !slices.Equal(got, tc.want) || from != tc.wantFrom {
				t.Errorf("got %v from %q, want %v from %q", got, from, tc.want, tc.wantFrom)
			}
		})
	}

	sg.FacilityConfig.FacilityAdaptation.ATISAirports = nil
	if got, _ := (&Scenario{ConfigurationString: "NONE"}).atisAirports(sg); got != nil {
		t.Errorf("got %v with no atis_airports anywhere, want nil", got)
	}
}

// An arrival's expected runway must be one of the arrival runways of each
// scenario that uses it.
func TestCheckExpectedRunway(t *testing.T) {
	str := func(s string) *string { return &s }
	s := &Scenario{ArrivalRunways: []sim.ArrivalRunway{
		{Airport: "KSJC", Runway: "30L"},
		{Airport: "KSJC", Runway: "30R.ILS"},
		{Airport: "KSFO", Runway: "28L"},
	}}
	for _, tc := range []struct {
		name    string
		airport av.ICAOAirportCode
		runway  *string
		wantErr bool
	}{
		{name: "none expected", airport: "KSJC"},
		{name: "in use", airport: "KSJC", runway: str("30L")},
		{name: "in use with a suffix", airport: "KSJC", runway: str("30R")},
		{name: "not in use", airport: "KSJC", runway: str("12R"), wantErr: true},
		{name: "in use at another airport", airport: "KSJC", runway: str("28L"), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ar := &av.Arrival{ExpectRunway: util.OneOf[string, map[av.ICAOAirportCode]string]{A: tc.runway}}
			var e util.ErrorLogger
			s.checkExpectedRunway(ar, tc.airport, &e)
			if e.HaveErrors() != tc.wantErr {
				t.Errorf("errors %q; want an error: %v", e.String(), tc.wantErr)
			}
		})
	}
}
