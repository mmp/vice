// sim/adaptation_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// validateCoordinationLists runs the STARS adaptation validation over a set of
// coordination lists and returns the accumulated error text.
func validateCoordinationLists(lists []CoordinationList) string {
	fc := &FacilityConfig{ControlPositions: map[TCP]*av.Controller{"1M": {}, "1L": {}}}
	fc.FacilityAdaptation.Lists.Coordination = lists
	var e util.ErrorLogger
	fc.validateSTARSAdaptation(&e)
	return e.String()
}
func TestCoordinationListOwnerTCP(t *testing.T) {
	// Two owner-scoped lists for one airport: valid split.
	if out := validateCoordinationLists([]CoordinationList{
		{Name: "M", Id: "BM", Airports: []av.ICAOAirportCode{"KBOS"}, OwnerTCP: "1M"},
		{Name: "L", Id: "BL", Airports: []av.ICAOAirportCode{"KBOS"}, OwnerTCP: "1L"},
	}); strings.Contains(out, "would appear in both") || strings.Contains(out, "multiple \"lists.coordination\" entries for") {
		t.Errorf("distinct owner-scoped lists should be valid, got:\n%s", out)
	}
	// Catch-all + owner-scoped for the same airport: valid (catch-all = remainder).
	if out := validateCoordinationLists([]CoordinationList{
		{Name: "all", Id: "BA", Airports: []av.ICAOAirportCode{"KBOS"}},
		{Name: "M", Id: "BM", Airports: []av.ICAOAirportCode{"KBOS"}, OwnerTCP: "1M"},
	}); strings.Contains(out, "multiple") {
		t.Errorf("catch-all + owner-scoped should be valid (remainder), got:\n%s", out)
	}
	// Two catch-all lists for the same airport: error.
	if out := validateCoordinationLists([]CoordinationList{
		{Name: "a1", Id: "A1", Airports: []av.ICAOAirportCode{"KBOS"}},
		{Name: "a2", Id: "A2", Airports: []av.ICAOAirportCode{"KBOS"}},
	}); !strings.Contains(out, "multiple catch-all") {
		t.Errorf("two catch-all lists should error, got:\n%s", out)
	}
	// Two lists with the same (airport, owner_tcp): overlap error.
	if out := validateCoordinationLists([]CoordinationList{
		{Name: "M1", Id: "B1", Airports: []av.ICAOAirportCode{"KBOS"}, OwnerTCP: "1M"},
		{Name: "M2", Id: "B2", Airports: []av.ICAOAirportCode{"KBOS"}, OwnerTCP: "1M"},
	}); !strings.Contains(out, `multiple "lists.coordination" entries for "owner_tcp"`) {
		t.Errorf("duplicate (airport, owner_tcp) should error, got:\n%s", out)
	}
	// owner_tcp not a known control position.
	if out := validateCoordinationLists([]CoordinationList{
		{Name: "X", Id: "BX", Airports: []av.ICAOAirportCode{"KBOS"}, OwnerTCP: "9Z"},
	}); !strings.Contains(out, `"owner_tcp" "9Z" is not in "control_positions"`) {
		t.Errorf("unknown owner_tcp should error, got:\n%s", out)
	}
}

// TestAirspaceAwarenessController verifies how a rule is matched against a
// flight plan: a rule names a fix in full while the flight plan carries the
// fix's 3-character id, so the two are compared after shortening the rule's
// name. Altitude and aircraft type gate the match, and a later rule is
// considered when an earlier one is only a partial match.
func TestAirspaceAwarenessController(t *testing.T) {
	fa := FacilityAdaptation{
		SignificantPoints: map[string]SignificantPoint{"BOSOX": {ShortName: "BOX"}, "ROBUCC": {}},
		AirspaceAwareness: []AirspaceAwareness{
			{Fix: []string{"BOSOX"}, AltitudeRange: [2]int{11000, 99000}, ReceivingController: "C18"},
			{Fix: []string{"ROBUCC"}, AircraftType: []string{"J"}, ReceivingController: "C37"},
			{Fix: []string{"ALL"}, ReceivingController: "1Z"},
		},
	}

	for _, tc := range []struct {
		name string
		fp   FlightPlan
		want string
	}{
		{"adapted fix matches by its short name",
			FlightPlan{ExitFix: "BOX", RequestedAltitude: 20000, AircraftType: "B738"}, "C18"},
		{"a plan carrying the rule's full name does not match it",
			FlightPlan{ExitFix: "BOSOX", RequestedAltitude: 20000, AircraftType: "B738"}, "1Z"},
		{"altitude below the range falls through",
			FlightPlan{ExitFix: "BOX", RequestedAltitude: 8000, AircraftType: "B738"}, "1Z"},
		{"short name defaults to the first three characters",
			FlightPlan{ExitFix: "ROB", AircraftType: "B738"}, "C37"},
		{"aircraft type gates the match",
			FlightPlan{ExitFix: "ROB", AircraftType: "C172"}, "1Z"},
		{"an unadapted fix takes the wildcard",
			FlightPlan{ExitFix: "PVD", RequestedAltitude: 20000, AircraftType: "B738"}, "1Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tcp, ok := fa.AirspaceAwarenessController("", &tc.fp); !ok || tcp != tc.want {
				t.Errorf("got %q ok=%v, want %q/true", tcp, ok, tc.want)
			}
		})
	}

	// With no wildcard rule adapted, a flight nothing names goes unmatched and
	// the C handoff is rejected rather than sent somewhere arbitrary.
	noWildcard := FacilityAdaptation{
		SignificantPoints: fa.SignificantPoints,
		AirspaceAwareness: fa.AirspaceAwareness[:1],
	}
	fp := FlightPlan{ExitFix: "PVD", RequestedAltitude: 20000, AircraftType: "B738"}
	if tcp, ok := noWildcard.AirspaceAwarenessController("", &fp); ok {
		t.Errorf("unmatched fix returned %q, want no match", tcp)
	}
}

// fixLocator knows one fix and nothing else.
type fixLocator struct {
	enroute.DBLocator
	fix string
	pos math.Point2LL
}

func (fl fixLocator) Locate(s string) (math.Point2LL, bool) {
	if s == fl.fix {
		return fl.pos, true
	}
	return math.Point2LL{}, false
}

// A filter region is a piece of airspace whose center is usually given by the
// name of a fix, which is only resolved when the adaptation is finalized. A
// list that finalizing overlooks leaves its regions centered at (0,0), where
// they quietly cover nothing. The lists are found by reflection so that one
// added later is covered here without being remembered.
func TestFacilityAdaptationFinalizesEveryFilterList(t *testing.T) {
	var fa FacilityAdaptation
	filters := reflect.ValueOf(&fa.Filters).Elem()

	var lists []string
	for i := range filters.NumField() {
		field := filters.Field(i)
		if field.Type() != reflect.TypeFor[FilterRegions]() {
			continue
		}
		name := filters.Type().Field(i).Name
		lists = append(lists, name)
		field.Set(reflect.ValueOf(FilterRegions{{
			AirspaceVolume: av.AirspaceVolume{
				Id:     name,
				Type:   av.AirspaceVolumeCircle,
				Radius: 5,
				Center: av.ScenarioPoint2LL{String: "FIXAA"},
			},
		}}))
	}
	if len(lists) == 0 {
		t.Fatal("no lists of filter regions found in the adaptation")
	}

	loc := fixLocator{fix: "FIXAA", pos: math.Point2LL{-73.78, 40.64}}
	var e util.ErrorLogger
	fa.Finalize(loc, &e)

	for _, name := range lists {
		center := filters.FieldByName(name).Index(0).FieldByName("Center").FieldByName("Point2LL").Interface()
		if center != loc.pos {
			t.Errorf("filters %q: center is %v, want %v", name, center, loc.pos)
		}
	}
}

func TestAltitudeLimitsFilters(t *testing.T) {
	unrestricted := UnrestrictedAltitudeLimits
	for _, c := range []struct {
		limits        AltitudeLimits
		targets, ldbs [2]int
	}{
		// Nothing adapted: everything gets through both filters.
		{AltitudeLimits{}, unrestricted, unrestricted},
		// The combined form sets the two of them.
		{AltitudeLimits{Combined: [2]int{0, 230}}, [2]int{0, 230}, [2]int{0, 230}},
		// One of the individual ones leaves the other unrestricted.
		{AltitudeLimits{Targets: [2]int{240, 999}}, [2]int{240, 999}, unrestricted},
		{AltitudeLimits{LDBs: [2]int{50, 180}}, unrestricted, [2]int{50, 180}},
		{AltitudeLimits{Targets: [2]int{240, 999}, LDBs: [2]int{50, 180}}, [2]int{240, 999}, [2]int{50, 180}},
	} {
		targets, ldbs := c.limits.Filters()
		if targets != c.targets || ldbs != c.ldbs {
			t.Errorf("%+v: got targets %v, LDBs %v; expected %v and %v", c.limits, targets, ldbs,
				c.targets, c.ldbs)
		}
		if adapted := c.limits.Adapted(); adapted != (c.limits != AltitudeLimits{}) {
			t.Errorf("%+v: Adapted() returned %v", c.limits, adapted)
		}
	}
}

func TestAltitudeLimitsValidate(t *testing.T) {
	countErrors := func(limits AltitudeLimits) int {
		var e util.ErrorLogger
		limits.Validate(&e)
		n := 0
		for range e.Errors() {
			n++
		}
		return n
	}

	for _, limits := range []AltitudeLimits{
		{},
		{Combined: [2]int{0, 999}},
		{Targets: [2]int{240, 999}, LDBs: [2]int{50, 180}},
		{Targets: [2]int{100, 100}},
	} {
		if n := countErrors(limits); n != 0 {
			t.Errorf("%+v: reported %d errors", limits, n)
		}
	}

	for _, limits := range []AltitudeLimits{
		// The combined form is exclusive with the individual ones.
		{Combined: [2]int{0, 230}, Targets: [2]int{0, 100}},
		{Combined: [2]int{0, 230}, LDBs: [2]int{0, 100}},
		// Inverted ranges.
		{Combined: [2]int{230, 100}},
		{LDBs: [2]int{230, 100}},
		// Written in feet rather than hundreds of feet.
		{Combined: [2]int{0, 23000}},
		{Targets: [2]int{-100, 230}},
	} {
		if countErrors(limits) == 0 {
			t.Errorf("%+v: accepted", limits)
		}
	}
}

func TestValidateAdaptationPositions(t *testing.T) {
	for _, isARTCC := range []bool{false, true} {
		fc := &FacilityConfig{ControlPositions: map[TCP]*av.Controller{"07": {}, "08": {}, "09": {}}}
		fa := &fc.FacilityAdaptation
		fa.Configurations = map[string]*FacilityConfiguration{}
		fa.Positions = map[ControlPosition]*PositionAdaptation{
			"07":    {FlightFollowingAirspace: []av.AirspaceVolume{{}}},
			"08,09": {},
			"10":    {},
		}

		var e util.ErrorLogger
		fc.validateAdaptation(isARTCC, &e)

		if keys := util.SortedMapKeys(fa.Positions); !slices.Equal(keys, []ControlPosition{"07", "08", "09", "10"}) {
			t.Errorf("ARTCC %v: positions %v after expansion", isARTCC, keys)
		}
		errs := e.String()
		if !strings.Contains(errs, `"10" in "controllers" not defined`) {
			t.Errorf("ARTCC %v: unknown position not reported: %s", isARTCC, errs)
		}
		for _, tcp := range []string{"07", "08", "09"} {
			if strings.Contains(errs, `"`+tcp+`" in "controllers"`) {
				t.Errorf("ARTCC %v: position %s reported: %s", isARTCC, tcp, errs)
			}
		}
		if id := fa.Positions["07"].FlightFollowingAirspace[0].Id; id != "FF071" {
			t.Errorf("ARTCC %v: flight following airspace id %q, expected FF071", isARTCC, id)
		}
	}
}

// The conflict alert floor defaults to 6,000' and may not be negative.
func TestConflictAlertFloor(t *testing.T) {
	var fa FacilityAdaptation
	if f := fa.GetConflictAlertFloor(); f != 6000 {
		t.Errorf("unadapted floor %d, expected 6000", f)
	}
	fa.ConflictAlertFloor = 4000
	if f := fa.GetConflictAlertFloor(); f != 4000 {
		t.Errorf("adapted floor %d, expected 4000", f)
	}

	fc := &FacilityConfig{}
	fc.FacilityAdaptation.Configurations = map[string]*FacilityConfiguration{}
	fc.FacilityAdaptation.ConflictAlertFloor = -1000
	var e util.ErrorLogger
	fc.validateAdaptation(true, &e)
	if !strings.Contains(e.String(), `"conflict_alert_floor"`) {
		t.Errorf("negative floor not reported: %s", e.String())
	}
}

// A configuration's macros replace the facility's rather than adding to
// them, and are validated the same way.
func TestSTARSMacrosForConfiguration(t *testing.T) {
	facility := STARSMacroSet{{Input: "[F16]A", Commands: []string{"A"}}}
	config := STARSMacroSet{{Input: "[F16]B", Commands: []string{"B"}}}
	fa := FacilityAdaptation{
		STARSMacros: facility,
		Configurations: map[string]*FacilityConfiguration{
			"MAC": {STARSMacros: config},
			"NON": {},
		},
	}
	if m := fa.STARSMacrosForConfiguration("MAC"); len(m) != 1 || m[0].Input != "[F16]B" {
		t.Errorf("configuration with macros: got %v, expected %v", m, config)
	}
	for _, id := range []string{"NON", "XXX"} {
		if m := fa.STARSMacrosForConfiguration(id); len(m) != 1 || m[0].Input != "[F16]A" {
			t.Errorf("configuration %q: got %v, expected %v", id, m, facility)
		}
	}

	fc := &FacilityConfig{FacilityAdaptation: fa}
	fc.FacilityAdaptation.Configurations["MAC"].STARSMacros = STARSMacroSet{
		{Input: "[F16]B", Commands: []string{"B"}},
		{Input: "[F16]B", Commands: []string{"C"}},
		{Input: "[F16]D"},
	}
	var e util.ErrorLogger
	fc.validateSTARSAdaptation(&e)
	errs := e.String()
	for _, want := range []string{
		`configurations: MAC / stars_macros[1]: duplicate macro input "[F16]B"`,
		"configurations: MAC / stars_macros[2]: macro must have at least one command",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("missing error %q in:\n%s", want, errs)
		}
	}
}

func TestValidateAdaptationSSRCodes(t *testing.T) {
	for _, isARTCC := range []bool{false, true} {
		fc := &FacilityConfig{}
		fc.FacilityAdaptation.Configurations = map[string]*FacilityConfiguration{}
		fc.FacilityAdaptation.SSRCodes = av.LocalSquawkCodePoolSpecifier{
			Pools: map[string]av.PoolSpecifier{
				"ifr": {Ranges: []string{"5377-5301"}},
				"vfr": {Ranges: []string{"0201-0277"}},
			},
		}

		var e util.ErrorLogger
		fc.validateAdaptation(isARTCC, &e)
		if !strings.Contains(e.String(), "ssr_codes") {
			t.Errorf("ARTCC %v: invalid ssr_codes not reported: %s", isARTCC, e.String())
		}
	}
}
