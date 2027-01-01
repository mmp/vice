// sim/fixpair_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/util"
)

func TestMatchACIDPattern(t *testing.T) {
	for _, tc := range []struct {
		pattern, acid string
		want          bool
	}{
		{"*", "AAL123", true},
		{"", "AAL123", true},
		{"AAL***", "AAL123", true},  // literal prefix + any
		{"AALddd", "AAL123", true},  // digit class
		{"AALddd", "AAL12A", false}, // last not a digit
		{"aaaddd", "AAL123", true},  // letter+digit classes
		{"aaaddd", "AA1123", false}, // third not a letter
		{"AAL123", "AAL123", true},  // exact literal
		{"AAL124", "AAL123", false}, // literal mismatch
		{"AAL12", "AAL123", false},  // length mismatch
		{"DAL*", "DAL9", true},      // uppercase D is literal, not digit-meta
		{"dAL9", "9AL9", true},      // lowercase d = digit class
		{"dAL9", "AAL9", false},     // first not a digit
		// A trailing run of '*'s matches zero or more characters.
		{"Nd*****", "N123AB", true},    // shorter than the pattern
		{"Nd*****", "N1", true},        // trailing stars all match nothing
		{"Nd*****", "N", false},        // fixed prefix unsatisfied
		{"FDX****", "FDX9", true},      // 4-char callsign vs 7-char pattern
		{"FDX****", "FDX12345", false}, // longer than the pattern
		{"AAL*23", "AAL123", true},     // mid-pattern '*' is a single character
		{"AAL*23", "AAL23", false},     // ...and cannot match nothing
	} {
		if got := matchACIDPattern(tc.pattern, tc.acid); got != tc.want {
			t.Errorf("matchACIDPattern(%q, %q) = %v, want %v", tc.pattern, tc.acid, got, tc.want)
		}
	}
}
func TestLevelBandUnmarshal(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want LevelBand
	}{
		{`"*"`, LevelBand{Any: true}},
		{`""`, LevelBand{Any: true}},
		{`"VFR"`, LevelBand{VFR: true}},
		{`"otp"`, LevelBand{OTP: true}},
		{`[0,180]`, LevelBand{HasRange: true, Range: [2]int{0, 180}}},
	} {
		var lb LevelBand
		if err := json.Unmarshal([]byte(tc.in), &lb); err != nil {
			t.Errorf("Unmarshal(%s): %v", tc.in, err)
			continue
		}
		if lb != tc.want {
			t.Errorf("Unmarshal(%s) = %+v, want %+v", tc.in, lb, tc.want)
		}
	}
	var lb LevelBand
	if err := json.Unmarshal([]byte(`"nonsense"`), &lb); err == nil {
		t.Errorf("Unmarshal of invalid level_band should have errored")
	}
}
func TestLevelBandMatches(t *testing.T) {
	for _, tc := range []struct {
		lb   LevelBand
		in   FixPairInput
		want bool
	}{
		{LevelBand{Any: true}, FixPairInput{Level: 350}, true},
		{LevelBand{}, FixPairInput{Level: 350}, true}, // unspecified = any
		{LevelBand{HasRange: true, Range: [2]int{0, 180}}, FixPairInput{Level: 120}, true},
		{LevelBand{HasRange: true, Range: [2]int{0, 180}}, FixPairInput{Level: 181}, false},
		{LevelBand{VFR: true}, FixPairInput{VFR: true}, true},
		{LevelBand{VFR: true}, FixPairInput{VFR: false}, false},
		{LevelBand{OTP: true}, FixPairInput{OTP: true}, true},
	} {
		if got := tc.lb.matches(tc.in); got != tc.want {
			t.Errorf("LevelBand %+v matches %+v = %v, want %v", tc.lb, tc.in, got, tc.want)
		}
	}
}
func TestFixPairReassign(t *testing.T) {
	cfg := &FixPairConfiguration{
		Reassignments: []FixPairReassignment{
			// Low arrivals from PVA get rewritten to ROB->BOS.
			{
				FpFixPair: [2]string{"PVA", "*"}, TypeOfFlight: "A",
				AltBands:       LevelBand{HasRange: true, Range: [2]int{0, 180}},
				DerivedFixPair: [2]string{"ROB", "BOS"},
			},
			// A specific callsign keeps its entry but changes exit.
			{
				ACID:           "AALddd",
				DerivedFixPair: [2]string{"*", "BOS"},
			},
		},
	}
	for _, tc := range []struct {
		name string
		in   FixPairInput
		want FixPair
	}{
		{
			"low PVA arrival reassigned",
			FixPairInput{Entry: "PVA", Exit: "KBOS", FlightType: av.FlightTypeArrival, Level: 120},
			FixPair{Entry: "ROB", Exit: "BOS"},
		},
		{
			"high PVA arrival not reassigned by first rule",
			FixPairInput{Entry: "PVA", Exit: "KBOS", FlightType: av.FlightTypeArrival, Level: 350, ACID: "UAL55"},
			FixPair{Entry: "PVA", Exit: "KBOS"},
		},
		{
			"AAL callsign keeps entry, derives exit",
			FixPairInput{Entry: "GDM", Exit: "KBOS", FlightType: av.FlightTypeArrival, Level: 350, ACID: "AAL123"},
			FixPair{Entry: "GDM", Exit: "BOS"},
		},
		{
			"first match wins (low AAL PVA hits rule 1 not rule 2)",
			FixPairInput{Entry: "PVA", Exit: "KBOS", FlightType: av.FlightTypeArrival, Level: 100, ACID: "AAL123"},
			FixPair{Entry: "ROB", Exit: "BOS"},
		},
	} {
		if got := cfg.Reassign(tc.in, nil); got != tc.want {
			t.Errorf("%s: Reassign = %+v, want %+v", tc.name, got, tc.want)
		}
	}
	// Nil config is a no-op passthrough.
	var nilCfg *FixPairConfiguration
	if got := nilCfg.Reassign(FixPairInput{Entry: "A", Exit: "B"}, nil); got != (FixPair{Entry: "A", Exit: "B"}) {
		t.Errorf("nil Reassign changed the pair: %+v", got)
	}
}
func TestMatchACTypeClass(t *testing.T) {
	classes := map[string][]string{
		"J": {"A320", "B738"},
		"T": {"PC12", "SF34"},
	}
	for _, tc := range []struct {
		field, acType string
		want          bool
	}{
		{"*", "A320", true},
		{"", "C172", true},
		{"J", "A320", true},  // class member
		{"J", "C172", false}, // not in the class
		{"T", "PC12", true},
		{"T", "A320", false},
		{"X", "A320", false}, // undefined class matches nothing
	} {
		if got := matchACTypeClass(classes, tc.field, tc.acType); got != tc.want {
			t.Errorf("matchACTypeClass(%q,%q) = %v, want %v", tc.field, tc.acType, got, tc.want)
		}
	}
	// Wired through a reassignment: a J-class rule fires for a member type only.
	cfg := &FixPairConfiguration{Reassignments: []FixPairReassignment{
		{FpFixPair: [2]string{"SRQ", "*"}, ACType: "J", DerivedFixPair: [2]string{"*", "BLR"}},
	}}
	if got := cfg.Reassign(FixPairInput{Entry: "SRQ", Exit: "*", ACType: "A320"}, classes); got.Exit != "BLR" {
		t.Errorf("A320 SRQ should reassign exit to BLR, got %+v", got)
	}
	if got := cfg.Reassign(FixPairInput{Entry: "SRQ", Exit: "*", ACType: "C172"}, classes); got.Exit == "BLR" {
		t.Errorf("C172 SRQ should not match the J-class rule, got %+v", got)
	}
}
func TestFixPairActiveRunway(t *testing.T) {
	cfg := &FixPairConfiguration{Reassignments: []FixPairReassignment{
		{FpFixPair: [2]string{"PVA", "*"}, ActiveRunway: "KBOS/27", DerivedFixPair: [2]string{"ROB", "*"}},
	}}
	on27 := FixPairInput{Entry: "PVA", Exit: "BOS", ActiveRunways: []string{"KBOS/27", "KBOS/22L"}}
	if got := cfg.Reassign(on27, nil); got.Entry != "ROB" {
		t.Errorf("active runway 27 should reassign entry to ROB, got %+v", got)
	}
	on4 := FixPairInput{Entry: "PVA", Exit: "BOS", ActiveRunways: []string{"KBOS/4R", "KBOS/9"}}
	if got := cfg.Reassign(on4, nil); got.Entry != "PVA" {
		t.Errorf("runway 27 rule should not fire on a 4R/9 config, got %+v", got)
	}
	// The airport qualifies the runway: 27 at some other airport the facility
	// works is a different runway and must not fire the rule.
	elsewhere := FixPairInput{Entry: "PVA", Exit: "BOS", ActiveRunways: []string{"KMHT/27", "KBOS/4R"}}
	if got := cfg.Reassign(elsewhere, nil); got.Entry != "PVA" {
		t.Errorf("27 at another airport should not fire a KBOS/27 rule, got %+v", got)
	}
}
func TestFixPairDepartureRunway(t *testing.T) {
	// departure_runway matches the flight's own runway, unlike active_runway
	// which matches the scenario's active-runway list: with both 35L and 36R
	// active, the rules split departures by the runway each one actually uses.
	cfg := &FixPairConfiguration{Reassignments: []FixPairReassignment{
		{FpFixPair: [2]string{"DFW", "*"}, TypeOfFlight: "P", DepartureRunway: "36R", DerivedFixPair: [2]string{"DF1", "*"}},
		{FpFixPair: [2]string{"DFW", "*"}, TypeOfFlight: "P", DepartureRunway: "35L", DerivedFixPair: [2]string{"DF2", "*"}},
	}}
	both := []string{"KDFW/35L", "KDFW/36R"}
	east := FixPairInput{Entry: "DFW", Exit: "MLC", FlightType: av.FlightTypeDeparture,
		ActiveRunways: both, DepartureRunway: "36R"}
	if got := cfg.Reassign(east, nil); got.Entry != "DF1" {
		t.Errorf("36R departure should derive DF1, got %+v", got)
	}
	west := FixPairInput{Entry: "DFW", Exit: "MLC", FlightType: av.FlightTypeDeparture,
		ActiveRunways: both, DepartureRunway: "35L"}
	if got := cfg.Reassign(west, nil); got.Entry != "DF2" {
		t.Errorf("35L departure should derive DF2, got %+v", got)
	}
	// Unset criterion matches any runway; arrivals carry no departure runway.
	anyCfg := &FixPairConfiguration{Reassignments: []FixPairReassignment{
		{FpFixPair: [2]string{"DFW", "*"}, DerivedFixPair: [2]string{"DF3", "*"}},
	}}
	arr := FixPairInput{Entry: "DFW", Exit: "BOS", FlightType: av.FlightTypeArrival}
	if got := anyCfg.Reassign(arr, nil); got.Entry != "DF3" {
		t.Errorf("unset departure_runway should match any flight, got %+v", got)
	}
	if got := cfg.Reassign(arr, nil); got.Entry != "DFW" {
		t.Errorf("runway-specific rules should not fire for an arrival, got %+v", got)
	}
}
func TestFixPairLevel(t *testing.T) {
	// Departures use the requested altitude; arrivals/overflights the assigned
	// altitude, each falling back to the other when unset.
	dep := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, RequestedAltitude: 24000, AssignedAltitude: 10000}
	if lvl := fixPairLevel(dep); lvl != 240 {
		t.Errorf("departure level = %d, want 240 (requested)", lvl)
	}
	arr := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, RequestedAltitude: 35000, AssignedAltitude: 11000}
	if lvl := fixPairLevel(arr); lvl != 110 {
		t.Errorf("arrival level = %d, want 110 (assigned)", lvl)
	}
	ovf := &FlightPlan{TypeOfFlight: av.FlightTypeOverflight, RequestedAltitude: 24000}
	if lvl := fixPairLevel(ovf); lvl != 240 {
		t.Errorf("overflight level = %d, want 240 (requested fallback)", lvl)
	}
}
func TestResolveEndpoint(t *testing.T) {
	fa := &FacilityAdaptation{
		SignificantPoints: map[string]SignificantPoint{
			"ROBUCC": {ShortName: "ROB"},
			"SAYCH":  {}, // short name defaults to SAY
			"PVA":    {},
		},
		Airports: map[string]*FixPairAirport{"BOS": {}},
	}
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"*", true},
		{"", true},
		{"PVA", true},     // 3-char significant point by name
		{"ROB", true},     // longer point's short name
		{"SAY", true},     // longer point's defaulted short name
		{"BOS", true},     // airport
		{"ROBUCC", false}, // full name longer than a flight plan fix carries
		{"ZZZ", false},
	} {
		if got := fa.ResolveEndpoint(tc.id); got != tc.want {
			t.Errorf("ResolveEndpoint(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestExpandPlanGroups(t *testing.T) {
	var e util.ErrorLogger
	tcp := map[string]TCP{"FOO,BAR": "1A", "BAZ": "1B", "*": "1C"}
	expandPlanGroups(tcp, &e)
	if e.HaveErrors() {
		t.Errorf("unexpected errors: %v", slices.Collect(e.Errors()))
	}
	want := map[string]TCP{"FOO": "1A", "BAR": "1A", "BAZ": "1B", "*": "1C"}
	if !maps.Equal(tcp, want) {
		t.Errorf("expanded = %v, want %v", tcp, want)
	}

	// A plan appearing under two keys is an error.
	var e2 util.ErrorLogger
	expandPlanGroups(map[string]TCP{"FOO,BAR": "1A", "FOO": "1B"}, &e2)
	if !e2.HaveErrors() {
		t.Errorf("duplicate plan across keys should error")
	}
}

func TestFixPairFixID(t *testing.T) {
	fa := &FacilityAdaptation{
		SignificantPoints: map[string]SignificantPoint{
			"ROBUCC": {ShortName: "ROB"},
			"SAYCH":  {},
		},
	}
	for _, tc := range []struct{ fix, want string }{
		{"PVA", "PVA"},           // short fixes pass through
		{"ROBUCC", "ROB"},        // adapted short name
		{"SAYCH", "SAY"},         // defaulted short name
		{"UNADAPTD", "UNADAPTD"}, // not a significant point
	} {
		if got := fa.FixPairFixID(tc.fix); got != tc.want {
			t.Errorf("FixPairFixID(%q) = %q, want %q", tc.fix, got, tc.want)
		}
	}
}
func TestFixPairAssignTCP(t *testing.T) {
	cfg := &FixPairConfiguration{
		Plans: map[string]string{"CNE": "Northeast flow", "CSW": "Southwest flow"},
		Assignments: FixPairAssignments{
			Arrival: []FixPairAssignmentRow{
				{FixPair: [2]string{"ROB", "BOS"}, TCP: map[string]TCP{"CNE": "1M", "CSW": "1M"}},
				{FixPair: [2]string{"PVA", "BOS"}, TCP: map[string]TCP{"CNE": "1L", "CSW": "1U"}},
				{FixPair: [2]string{"*", "BOS"}, TCP: map[string]TCP{"CNE": "1D", "CSW": "1D"}}, // catch-all
			},
			Departure: []FixPairAssignmentRow{
				{FixPair: [2]string{"BOS", "*"}, TCP: map[string]TCP{"CNE": "1D", "CSW": "1D"}},
			},
		},
	}
	for _, tc := range []struct {
		name    string
		pair    FixPair
		ft      av.TypeOfFlight
		plan    string
		wantTCP TCP
		wantOK  bool
	}{
		{"ROB/BOS arrival on CNE", FixPair{"ROB", "BOS"}, av.FlightTypeArrival, "CNE", "1M", true},
		{"PVA/BOS arrival on CSW (plan differs)", FixPair{"PVA", "BOS"}, av.FlightTypeArrival, "CSW", "1U", true},
		{"unknown entry falls to catch-all", FixPair{"ZZZ", "BOS"}, av.FlightTypeArrival, "CNE", "1D", true},
		{"departure BOS->anywhere", FixPair{"BOS", "PVD"}, av.FlightTypeDeparture, "CNE", "1D", true},
		{"no overflight rows", FixPair{"NNN", "BOS"}, av.FlightTypeOverflight, "CNE", "", false},
		{"exit mismatch, no row", FixPair{"ROB", "LGA"}, av.FlightTypeArrival, "CNE", "", false},
		{"unknown plan yields no tcp", FixPair{"ROB", "BOS"}, av.FlightTypeArrival, "XXX", "", false},
	} {
		gotTCP, gotOK := cfg.AssignTCP(tc.pair, tc.ft, tc.plan)
		if gotTCP != tc.wantTCP || gotOK != tc.wantOK {
			t.Errorf("%s: AssignTCP = (%q, %v), want (%q, %v)", tc.name, gotTCP, gotOK, tc.wantTCP, tc.wantOK)
		}
	}
}
func TestFixPairValidate(t *testing.T) {
	fa := &FacilityAdaptation{
		SignificantPoints:    map[string]SignificantPoint{"ROB": {}, "PVA": {}},
		Airports:             map[string]*FixPairAirport{"BOS": {}},
		Configurations:       map[string]*FacilityConfiguration{"CNE": {}},
		TCPAssignmentClasses: map[string][]string{"J": {"A320"}},
	}
	ctrl := map[TCP]*av.Controller{"1M": {}, "1D": {}}
	validCount := func(c *FixPairConfiguration) int {
		var e util.ErrorLogger
		c.validate(fa, ctrl, &e)
		n := 0
		for range e.Errors() {
			n++
		}
		return n
	}
	// A clean configuration produces no errors.
	good := &FixPairConfiguration{
		Plans: map[string]string{"CNE": "flow"},
		Reassignments: []FixPairReassignment{
			{FpFixPair: [2]string{"PVA", "*"}, TypeOfFlight: "A", ACType: "J",
				ActiveRunway: "KBOS/22L", DerivedFixPair: [2]string{"ROB", "BOS"}},
		},
		Assignments: FixPairAssignments{
			Arrival: []FixPairAssignmentRow{{FixPair: [2]string{"ROB", "BOS"}, TCP: map[string]TCP{"CNE": "1M"}}},
		},
	}
	if n := validCount(good); n != 0 {
		t.Errorf("valid config reported %d errors", n)
	}
	// Each of these introduces exactly one problem.
	bad := &FixPairConfiguration{
		Plans: map[string]string{"CNE": "flow", "ZZZ": "not a config id"}, // plan not in Configurations
		Reassignments: []FixPairReassignment{
			{TypeOfFlight: "Z"},                      // bad type_of_flight
			{FpFixPair: [2]string{"NOPE", "*"}},      // unknown fp fix
			{DerivedFixPair: [2]string{"*", "GONE"}}, // unknown derived fix
			{ACType: "X"},                            // undefined aircraft type class
			{ActiveRunway: "22L"},                    // active_runway missing its airport
			{ActiveRunway: "KZZZ/22L"},               // active_runway names an unknown airport
			{ActiveRunway: "KBOS/99"},                // no such runway at the airport
		},
		Assignments: FixPairAssignments{
			Arrival: []FixPairAssignmentRow{
				{FixPair: [2]string{"ROB", "BOS"}, TCP: map[string]TCP{"CNE": "9Z"}}, // tcp not a control position
				{FixPair: [2]string{"ROB", "BOS"}, TCP: map[string]TCP{"XXX": "1M"}}, // plan not in Plans
				{FixPair: [2]string{"ZZZ", "BOS"}, TCP: map[string]TCP{"CNE": "1D"}}, // unknown entry endpoint
				{FixPair: [2]string{"ROB", "BOS"}},                                   // no tcp assignments
			},
		},
	}
	if n := validCount(bad); n != 12 {
		t.Errorf("bad config reported %d errors, want 12", n)
	}
}
func TestLevelBandRoundTrip(t *testing.T) {
	for _, lb := range []LevelBand{
		{Any: true}, {VFR: true}, {OTP: true},
		{HasRange: true, Range: [2]int{0, 100}},
		{HasRange: true, Range: [2]int{50, 999}},
	} {
		b, err := json.Marshal(lb)
		if err != nil {
			t.Fatalf("Marshal(%+v): %v", lb, err)
		}
		var got LevelBand
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("Unmarshal(%s): %v", b, err)
			continue
		}
		if got != lb {
			t.Errorf("round-trip %+v -> %s -> %+v", lb, b, got)
		}
	}
}
func TestAssignTCPStarFallback(t *testing.T) {
	cfg := &FixPairConfiguration{Assignments: FixPairAssignments{
		Arrival: []FixPairAssignmentRow{
			{FixPair: [2]string{"ROB", "BOS"}, TCP: map[string]TCP{"CO1": "1M", "*": "1D"}},
		},
	}}
	// Active plan not in the tcp map falls back to "*".
	if tcp, ok := cfg.AssignTCP(FixPair{"ROB", "BOS"}, av.FlightTypeArrival, "EAR"); !ok || tcp != "1D" {
		t.Errorf("EAR (not a key) should fall back to *: got %q, %v", tcp, ok)
	}
	// Exact plan match still wins over "*".
	if tcp, _ := cfg.AssignTCP(FixPair{"ROB", "BOS"}, av.FlightTypeArrival, "CO1"); tcp != "1M" {
		t.Errorf("CO1 should match exactly: got %q", tcp)
	}
}

// TestApplyFixPairAssignment exercises the sim-side consumption of the fix-pair
// table: applyFixPairAssignment reads the facility's
// FixPairConfiguration and the active plan (ConfigurationId) and sets the owning
// position. It also verifies a "*"/"*" catch-all row assigns every arrival,
// including ones whose coordination fix is not otherwise in the table.
func TestApplyFixPairAssignment(t *testing.T) {
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s := NewTestSim(lg)
	s.State.ConfigurationId = "CNE"
	s.ControlPositions = map[TCP]*av.Controller{"1D": {}, "1L": {}, "1M": {}, "1U": {}, "9V": {}}
	s.State.FacilityAdaptation.FixPairConfiguration = &FixPairConfiguration{
		Plans: map[string]string{"CNE": "Northeast", "CSW": "Southwest"},
		Assignments: FixPairAssignments{
			Arrival: []FixPairAssignmentRow{
				{FixPair: [2]string{"PVA", "BOS"}, TCP: map[string]TCP{"CNE": "1L", "CSW": "1U"}},
				{FixPair: [2]string{"*", "*"}, TCP: map[string]TCP{"CNE": "1U", "CSW": "1U"}}, // catch-all
			},
		},
	}
	for _, tc := range []struct {
		name  string
		entry string
		want  TCP
	}{
		{"specific row wins", "PVA", "1L"},
		{"catch-all for unlisted fix", "ZZZ", "1U"},
		{"catch-all even with empty entry", "", "1U"},
	} {
		fp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, EntryFix: tc.entry, ExitFix: "BOS"}
		if !s.applyFixPairAssignment(fp, "") {
			t.Errorf("%s: applyFixPairAssignment returned false", tc.name)
			continue
		}
		if fp.InboundHandoffController != tc.want {
			t.Errorf("%s: InboundHandoffController = %q, want %q", tc.name, fp.InboundHandoffController, tc.want)
		}
	}
	// Departures: the fix-pair sets the OWNER (TrackingController/OwningTCW) when
	// the departure is owned by a human position, not just the handoff target.
	s.ScenarioDefaultConsolidation = PositionConsolidation{"1D": {"1L"}} // 9V is virtual (not in tree)
	s.State.FacilityAdaptation.FixPairConfiguration.Assignments.Departure = []FixPairAssignmentRow{
		{FixPair: [2]string{"BOS", "*"}, TCP: map[string]TCP{"CNE": "1L"}},
	}
	// Human-owned departure: owner becomes the fix-pair position.
	dep := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "BOS", ExitFix: "ORW", TrackingController: "1D"}
	if !s.applyFixPairAssignment(dep, "") {
		t.Errorf("human departure: applyFixPairAssignment returned false")
	}
	if dep.TrackingController != "1L" || dep.InboundHandoffController != "1L" {
		t.Errorf("human departure: owner=%q handoff=%q, want both 1L", dep.TrackingController, dep.InboundHandoffController)
	}
	// Virtual (auto-release) departure: owner stays virtual; only a missing handoff is set.
	vdep := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "BOS", ExitFix: "ORW", TrackingController: "9V"}
	if !s.applyFixPairAssignment(vdep, "") {
		t.Errorf("virtual departure: applyFixPairAssignment returned false")
	}
	if vdep.TrackingController != "9V" {
		t.Errorf("virtual departure: owner = %q, want unchanged 9V", vdep.TrackingController)
	}
	if vdep.InboundHandoffController != "1L" {
		t.Errorf("virtual departure: handoff = %q, want 1L", vdep.InboundHandoffController)
	}
	// Virtual departure with an explicit exit-route handoff target keeps it.
	vdepHO := &FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "BOS", ExitFix: "ORW",
		TrackingController: "9V", InboundHandoffController: "1M"}
	if !s.applyFixPairAssignment(vdepHO, "") {
		t.Errorf("virtual departure with explicit handoff: applyFixPairAssignment returned false")
	}
	if vdepHO.TrackingController != "9V" || vdepHO.InboundHandoffController != "1M" {
		t.Errorf("virtual departure with explicit handoff: owner=%q handoff=%q, want 9V and 1M",
			vdepHO.TrackingController, vdepHO.InboundHandoffController)
	}
	// Reassignment derives a pair without overwriting the flight plan's actual
	// fixes; the derived pair drives the table match and the row's RNAV flag.
	s.State.FacilityAdaptation.Datablocks.DisplayRNAVSymbol = true
	s.State.FacilityAdaptation.FixPairConfiguration = &FixPairConfiguration{
		Reassignments: []FixPairReassignment{
			{FpFixPair: [2]string{"PVA", "*"}, DerivedFixPair: [2]string{"ROB", "*"}},
		},
		Assignments: FixPairAssignments{
			Arrival: []FixPairAssignmentRow{
				{FixPair: [2]string{"ROB", "BOS"}, TCP: map[string]TCP{"*": "1M"}, RNAV: true},
			},
		},
	}
	rfp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, EntryFix: "PVA", ExitFix: "BOS"}
	if !s.applyFixPairAssignment(rfp, "") {
		t.Errorf("reassigned arrival: applyFixPairAssignment returned false")
	}
	if rfp.EntryFix != "PVA" || rfp.DerivedEntryFix != "ROB" {
		t.Errorf("entry = %q derived = %q, want actual PVA with derived ROB", rfp.EntryFix, rfp.DerivedEntryFix)
	}
	if rfp.DerivedExitFix != "" {
		t.Errorf("derived exit = %q, want unset (no substitution)", rfp.DerivedExitFix)
	}
	if rfp.InboundHandoffController != "1M" {
		t.Errorf("reassigned arrival owner = %q, want 1M", rfp.InboundHandoffController)
	}
	if !rfp.RNAV {
		t.Errorf("RNAV fix-pair row should mark the flight RNAV")
	}

	// A row whose TCP isn't among the loaded control positions is skipped
	// (excess adaptation is tolerated), keeping the caller's assignment.
	s.State.FacilityAdaptation.FixPairConfiguration = &FixPairConfiguration{
		Assignments: FixPairAssignments{
			Arrival: []FixPairAssignmentRow{
				{FixPair: [2]string{"PVA", "*"}, TCP: map[string]TCP{"*": "7X"}}, // 7X not loaded
			},
		},
	}
	xfp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, EntryFix: "PVA", ExitFix: "BOS",
		InboundHandoffController: "1L"}
	if s.applyFixPairAssignment(xfp, "") {
		t.Errorf("row with unloaded TCP should not assign")
	}
	if xfp.InboundHandoffController != "1L" {
		t.Errorf("unloaded-TCP row clobbered InboundHandoffController: %q", xfp.InboundHandoffController)
	}

	// No fix_pair_configuration adapted: the pipeline is a no-op (keeps whatever
	// the inbound-flow default set), so shipped facilities are unaffected.
	s.State.FacilityAdaptation.FixPairConfiguration = nil
	fp := &FlightPlan{TypeOfFlight: av.FlightTypeArrival, EntryFix: "PVA", ExitFix: "BOS",
		InboundHandoffController: "9Z"}
	if s.applyFixPairAssignment(fp, "") {
		t.Errorf("applyFixPairAssignment should be a no-op with no config")
	}
	if fp.InboundHandoffController != "9Z" {
		t.Errorf("no-op case clobbered InboundHandoffController: %q", fp.InboundHandoffController)
	}
}

func TestAssignDepartureControllerFixPairVirtualVsHuman(t *testing.T) {
	makeSim := func(consolidation PositionConsolidation) *Sim {
		lg := log.New(true, "error", t.TempDir())
		s := NewTestSim(lg)
		s.State.ConfigurationId = "STD"
		s.ScenarioDefaultConsolidation = consolidation
		s.ControlPositions = map[TCP]*av.Controller{
			"1L": {}, "2J": {}, "3N": {},
		}
		s.State.Controllers = map[ControlPosition]*av.Controller{
			"1L": {}, "2J": {}, "3N": {},
		}
		s.State.FacilityAdaptation.FixPairConfiguration = &FixPairConfiguration{
			Plans: map[string]string{"STD": "Standard"},
			Assignments: FixPairAssignments{
				Departure: []FixPairAssignmentRow{
					{FixPair: [2]string{"LGA", "*"}, TCP: map[string]TCP{"*": "1L"}},
				},
			},
		}
		return s
	}

	t.Run("omitted departure_controller resolves to virtual TCP", func(t *testing.T) {
		s := makeSim(PositionConsolidation{"2J": nil}) // 1L is virtual
		ac := MakeTestAircraft("AAL1", "13")
		ac.CruiseAltitude = 25000
		ac.HoldForRelease = true
		fp := FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "LGA", ExitFix: "MER"}

		s.assignDepartureController(ac, &fp, &av.Airport{HoldForRelease: true}, &av.ExitRoute{}, "KLGA", "13")

		if fp.TrackingController != "1L" || ac.ControllerFrequency != "1L" {
			t.Errorf("tracking=%q freq=%q, want both 1L", fp.TrackingController, ac.ControllerFrequency)
		}
		if ac.DepartureContactAltitude != -1 {
			t.Errorf("DepartureContactAltitude = %v, want -1 for virtual departure", ac.DepartureContactAltitude)
		}
		if ac.HoldForRelease {
			t.Errorf("HoldForRelease = true, want false for virtual departure")
		}
	})

	t.Run("omitted departure_controller resolves to human TCP", func(t *testing.T) {
		s := makeSim(PositionConsolidation{"1L": nil}) // 1L is human
		ac := MakeTestAircraft("AAL2", "13")
		ac.CruiseAltitude = 25000
		ac.HoldForRelease = true
		fp := FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "LGA", ExitFix: "MER"}

		s.assignDepartureController(ac, &fp, &av.Airport{HoldForRelease: true}, &av.ExitRoute{}, "KLGA", "13")

		if fp.TrackingController != "1L" || fp.InboundHandoffController != "1L" {
			t.Errorf("tracking=%q inbound=%q, want both 1L", fp.TrackingController, fp.InboundHandoffController)
		}
		if ac.DepartureContactAltitude <= 0 {
			t.Errorf("DepartureContactAltitude = %v, want > 0 for human departure", ac.DepartureContactAltitude)
		}
		if !ac.HoldForRelease {
			t.Errorf("HoldForRelease = false, want true for human departure")
		}
	})

	t.Run("explicit virtual departure_controller overrides fix pair", func(t *testing.T) {
		s := makeSim(PositionConsolidation{"1L": nil}) // 1L is human, 3N is virtual
		ac := MakeTestAircraft("AAL3", "13")
		ac.CruiseAltitude = 25000
		ac.HoldForRelease = true
		fp := FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "LGA", ExitFix: "MER"}

		s.assignDepartureController(ac, &fp, &av.Airport{}, &av.ExitRoute{DepartureController: "3N"}, "KLGA", "13")

		if fp.TrackingController != "3N" || ac.ControllerFrequency != "3N" {
			t.Errorf("tracking=%q freq=%q, want both 3N", fp.TrackingController, ac.ControllerFrequency)
		}
		if fp.InboundHandoffController != "1L" {
			t.Errorf("InboundHandoffController = %q, want 1L from fix pair", fp.InboundHandoffController)
		}
		if ac.DepartureContactAltitude != -1 {
			t.Errorf("DepartureContactAltitude = %v, want -1", ac.DepartureContactAltitude)
		}
	})

	t.Run("ERAM virtual departure records first human handoff target", func(t *testing.T) {
		lg := log.New(true, "error", t.TempDir())
		s := NewTestSim(lg)
		s.ScenarioDefaultConsolidation = PositionConsolidation{"46": nil}
		s.ControlPositions = map[TCP]*av.Controller{"96": {}, "72": {}, "46": {}, "48": {}}
		s.State.Controllers = map[ControlPosition]*av.Controller{"96": {}, "72": {}, "46": {}, "48": {}}

		ac := MakeTestAircraft("AAL4", "17R")
		ac.CruiseAltitude = 35000
		fp := FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "DFW", ExitFix: "BLECO"}
		route := &av.ExitRoute{
			DepartureController: "96",
			Waypoints:           testWaypoints(t, "FIXA/ho72 FIXB/ho46 FIXC/ho48"),
		}
		s.assignDepartureController(ac, &fp, &av.Airport{}, route, "KDFW", "17R")

		if fp.TrackingController != "96" {
			t.Errorf("TrackingController = %q, want 96", fp.TrackingController)
		}
		if fp.InboundHandoffController != "46" {
			t.Errorf("InboundHandoffController = %q, want 46", fp.InboundHandoffController)
		}
	})

	t.Run("STARS virtual departure with named human handoff records human inbound", func(t *testing.T) {
		s := makeSim(PositionConsolidation{"3N": nil}) // 1L is virtual (matches fix pair), 3N is human
		ac := MakeTestAircraft("AAL5", "13")
		ac.CruiseAltitude = 25000
		fp := FlightPlan{TypeOfFlight: av.FlightTypeDeparture, EntryFix: "LGA", ExitFix: "MER"}
		route := &av.ExitRoute{
			Waypoints: testWaypoints(t, "FIXA/ho3N"),
		}
		s.assignDepartureController(ac, &fp, &av.Airport{}, route, "KLGA", "13")

		if fp.TrackingController != "1L" || ac.ControllerFrequency != "1L" {
			t.Errorf("tracking=%q freq=%q, want both 1L", fp.TrackingController, ac.ControllerFrequency)
		}
		if fp.InboundHandoffController != "3N" {
			t.Errorf("InboundHandoffController = %q, want 3N", fp.InboundHandoffController)
		}
	})
}

func TestFinalizeInboundOptionalInitialController(t *testing.T) {
	makeSim := func(consolidation PositionConsolidation) *Sim {
		lg := log.New(true, "error", t.TempDir())
		s := NewTestSim(lg)
		s.STARSComputer = makeSTARSComputer("TEST")
		s.ERAMComputer = makeERAMComputer("ZNY", s.LocalCodePool)
		s.State.ConfigurationId = "JFF"
		s.ScenarioDefaultConsolidation = consolidation
		s.ControlPositions = map[TCP]*av.Controller{"2A": {}, "2G": {}}
		s.State.Controllers = map[ControlPosition]*av.Controller{"2A": {}, "2G": {}}
		s.State.CurrentConsolidation = map[TCW]*TCPConsolidation{
			"TCW_2A": {PrimaryTCP: "2A"},
		}
		if consolidation.IsHumanPosition("2G") {
			s.State.CurrentConsolidation["TCW_2G"] = &TCPConsolidation{PrimaryTCP: "2G"}
		}
		s.State.FacilityAdaptation.FixPairConfiguration = &FixPairConfiguration{
			Plans: map[string]string{"JFF": "JFK Finals"},
			Assignments: FixPairAssignments{
				Arrival: []FixPairAssignmentRow{
					{FixPair: [2]string{"*", "JFK"}, TCP: map[string]TCP{"*": "2G"}},
				},
				Overflight: []FixPairAssignmentRow{
					{FixPair: [2]string{"*", "*"}, TCP: map[string]TCP{"*": "2G"}},
				},
			},
		}
		return s
	}

	t.Run("arrival with omitted initial_controller resolves virtual TCP from fix pair", func(t *testing.T) {
		s := makeSim(PositionConsolidation{"2A": nil}) // 2G is virtual
		ac := MakeTestAircraft("AAL10", "22L")
		ac.ArrivalAirport = "KJFK"
		arr := &av.Arrival{Airports: []av.ICAOAirportCode{"KJFK"}}
		if err := s.finalizeArrival(ac, arr, "", "FLOW"); err != nil {
			t.Fatalf("finalizeArrival: %v", err)
		}
		if !ac.IsAssociated() {
			t.Fatal("expected arrival owned by virtual 2G to associate at spawn")
		}
		if ac.FlightPlan.TrackingController != "2G" || ac.ControllerFrequency != "2G" {
			t.Errorf("tracking=%q freq=%q, want both 2G", ac.FlightPlan.TrackingController, ac.ControllerFrequency)
		}
	})

	t.Run("arrival with omitted initial_controller resolves human TCP from fix pair", func(t *testing.T) {
		s := makeSim(PositionConsolidation{"2A": nil, "2G": nil}) // 2G is human
		ac := MakeTestAircraft("AAL11", "22L")
		ac.ArrivalAirport = "KJFK"
		arr := &av.Arrival{Airports: []av.ICAOAirportCode{"KJFK"}}
		if err := s.finalizeArrival(ac, arr, "", "FLOW"); err != nil {
			t.Fatalf("finalizeArrival: %v", err)
		}
		if ac.ControllerFrequency != "2G" {
			t.Errorf("freq = %q, want 2G", ac.ControllerFrequency)
		}
		fp := s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
		if fp == nil || fp.TrackingController != "2G" {
			t.Errorf("unassociated fp = %+v, want TrackingController=2G", fp)
		}
	})

	t.Run("overflight with omitted initial_controller resolves TCP from fix pair", func(t *testing.T) {
		s := makeSim(PositionConsolidation{"2A": nil}) // 2G is virtual
		ac := MakeTestAircraft("AAL12", "22L")
		of := &av.Overflight{TypeOfFlight: av.FlightTypeOverflight}
		if err := s.finalizeOverflight(ac, of, "FLOW"); err != nil {
			t.Fatalf("finalizeOverflight: %v", err)
		}
		if !ac.IsAssociated() {
			t.Fatal("expected overflight owned by virtual 2G to associate at spawn")
		}
		if ac.FlightPlan.TrackingController != "2G" || ac.ControllerFrequency != "2G" {
			t.Errorf("tracking=%q freq=%q, want both 2G", ac.FlightPlan.TrackingController, ac.ControllerFrequency)
		}
	})
}

func TestFacilityConfigRejectsSTARSAssignments(t *testing.T) {
	makeFC := func(tcp TCP) *FacilityConfig {
		return &FacilityConfig{
			ControlPositions: map[TCP]*av.Controller{
				tcp: {Position: string(tcp), Frequency: 120000, RadioName: "Test"},
			},
			FacilityAdaptation: FacilityAdaptation{
				Configurations: map[string]*FacilityConfiguration{
					"A": {
						DefaultConsolidation: PositionConsolidation{tcp: nil},
						InboundAssignments:   map[string]TCP{"ARR1": tcp},
						DepartureAssignments: map[string]TCP{"KJFK": tcp},
					},
				},
			},
		}
	}

	// STARS facility rejects inbound_assignments and departure_assignments.
	var e util.ErrorLogger
	makeFC("1A").validateAdaptation(false, &e)
	if !e.HaveErrors() {
		t.Fatalf("expected errors for STARS config with inbound/departure assignments")
	}
	errStr := e.String()
	for _, want := range []string{"inbound_assignments", "departure_assignments"} {
		if !strings.Contains(errStr, want) {
			t.Errorf("expected error mentioning %q, got:\n%s", want, errStr)
		}
	}

	// ERAM/ARTCC facility still allows them.
	var eramErr util.ErrorLogger
	makeFC("01").validateAdaptation(true, &eramErr)
	if eramErr.HaveErrors() {
		t.Errorf("unexpected errors for ARTCC config:\n%s", eramErr.String())
	}

	// AllowLegacySTARSAssignments lets cmd/gofixpairs load legacy TRACON configs.
	AllowLegacySTARSAssignments = true
	t.Cleanup(func() { AllowLegacySTARSAssignments = false })
	var legacyErr util.ErrorLogger
	makeFC("1A").validateAdaptation(false, &legacyErr)
	if legacyErr.HaveErrors() {
		t.Errorf("unexpected errors when AllowLegacySTARSAssignments=true:\n%s", legacyErr.String())
	}
}
