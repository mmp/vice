// sim/launch_config_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"errors"
	"maps"
	gomath "math"
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
)

func TestMakeLaunchConfigTrafficSourceDefaults(t *testing.T) {
	lc := MakeLaunchConfig(nil, 1, 0, nil, nil, false)

	if lc.TrafficSource != TrafficSourceScenario {
		t.Fatalf("TrafficSource = %v, want TrafficSourceScenario", lc.TrafficSource)
	}
	if lc.TimetableID != "" {
		t.Fatalf("TimetableID = %q, want empty", lc.TimetableID)
	}
	if lc.TimetableStartMinute != 0 {
		t.Fatalf("TimetableStartMinute = %d, want 0", lc.TimetableStartMinute)
	}
	if lc.PublishedArrivalRateScale != 1 {
		t.Fatalf(
			"PublishedArrivalRateScale = %f, want 1",
			lc.PublishedArrivalRateScale,
		)
	}

	if lc.PublishedDepartureRateScale != 1 {
		t.Fatalf(
			"PublishedDepartureRateScale = %f, want 1",
			lc.PublishedDepartureRateScale,
		)
	}
}

// Departure enables mirror whether each runway's default rate is non-zero.
// Inbound flows don't: every flow a scenario lists for an airport is a way into
// it whatever its rate, since the enables are what published arrivals consult
// and those arrive when their data says. Overflights are left out entirely;
// they stay randomly generated.
func TestMakeLaunchConfigEnabledDefaults(t *testing.T) {
	dep := []DepartureRunway{
		{Airport: "KJFK", Runway: "13R", Category: "North", DefaultRate: 6},
		{Airport: "KJFK", Runway: "13R", Category: "Water", DefaultRate: 0},
		{Airport: "KLGA", Runway: "13", Category: "", DefaultRate: 10},
	}
	inbound := map[string]map[string]float32{
		"PROUD": {"KLGA": 20, "KJFK": 0},
		"CAMRN": {"KJFK": 15, "overflights": 5},
	}

	lc := MakeLaunchConfig(dep, 1, 0, nil, inbound, false)

	depWant := map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool{
		"KJFK": {"13R": {"North": true, "Water": false}},
		"KLGA": {"13": {"": true}},
	}
	if !departureEnabledEqual(lc.DepartureEnabled, depWant) {
		t.Errorf("DepartureEnabled = %v, want %v", lc.DepartureEnabled, depWant)
	}

	inboundWant := map[string]map[string]bool{
		// KJFK is listed at rate zero and is enabled all the same.
		"PROUD": {"KLGA": true, "KJFK": true},
		"CAMRN": {"KJFK": true},
	}
	for flow, want := range inboundWant {
		for ap, enabled := range want {
			if lc.InboundFlowEnabled[flow][ap] != enabled {
				t.Errorf("InboundFlowEnabled[%s][%s] = %v, want %v",
					flow, ap, lc.InboundFlowEnabled[flow][ap], enabled)
			}
		}
	}
	if _, ok := lc.InboundFlowEnabled["CAMRN"]["overflights"]; ok {
		t.Errorf("InboundFlowEnabled should not include overflights")
	}
}

// departureEnabledEqual reports whether two airport -> runway -> category ->
// enabled maps hold the same values.
func departureEnabledEqual(a, b map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool) bool {
	return maps.EqualFunc(a, b, func(a, b map[av.RunwayID]map[string]bool) bool {
		return maps.EqualFunc(a, b, maps.Equal)
	})
}

func TestDepartureEnabledEqual(t *testing.T) {
	a := map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool{
		"KJFK": {"13R": {"North": true, "Water": false}},
	}
	b := map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool{
		"KJFK": {"13R": {"North": true, "Water": false}},
	}
	if !departureEnabledEqual(a, b) {
		t.Errorf("equal maps reported unequal")
	}

	b["KJFK"]["13R"]["Water"] = true
	if departureEnabledEqual(a, b) {
		t.Errorf("maps with different values reported equal")
	}

	b["KJFK"]["13R"]["Water"] = false
	b["KJFK"]["31L"] = map[string]bool{"North": true}
	if departureEnabledEqual(a, b) {
		t.Errorf("maps with different keys reported equal")
	}
}

// backgroundRateConfig is a launch config with traffic at two airports, one of
// which the scenario flies purely for realism.
func backgroundRateConfig() *LaunchConfig {
	return &LaunchConfig{
		DepartureRateScale:   1,
		InboundFlowRateScale: 1,
		DepartureRates: map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{
			"KMSP": {"30L": {"": 20}},
			"KSTP": {"32": {"": 5}},
		},
		DepartureBackground: map[av.ICAOAirportCode]map[av.RunwayID]map[string]bool{
			"KSTP": {"32": {"": true}},
		},
		InboundFlowRates: map[string]map[string]float32{
			"WORKED":     {"KMSP": 30, "overflights": 4},
			"BACKGROUND": {"KMSP": 12, "overflights": 6},
		},
		InboundFlowBackground: map[string]map[string]bool{
			"BACKGROUND": {"KMSP": true, "overflights": true},
		},
	}
}

// The Worked rates leave out the traffic nobody works; the Total ones, which
// bound what the sim generates, count all of it.
func TestWorkedRatesExcludeBackgroundTraffic(t *testing.T) {
	lc := backgroundRateConfig()

	for _, test := range []struct {
		name       string
		total      float32
		worked     float32
		wantTotal  float32
		wantWorked float32
	}{
		{"departures", lc.TotalDepartureRate(), lc.WorkedDepartureRate(), 25, 20},
		{"arrivals", lc.TotalArrivalRate(), lc.WorkedArrivalRate(), 42, 30},
		{"overflights", lc.TotalOverflightRate(), lc.WorkedOverflightRate(), 10, 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.total != test.wantTotal {
				t.Errorf("total %s rate = %v, want %v", test.name, test.total, test.wantTotal)
			}
			if test.worked != test.wantWorked {
				t.Errorf("worked %s rate = %v, want %v", test.name, test.worked, test.wantWorked)
			}
		})
	}

	// The rate scales apply to both alike.
	lc.DepartureRateScale, lc.InboundFlowRateScale = 2, 2
	if got := lc.WorkedDepartureRate(); got != 40 {
		t.Errorf("scaled worked departure rate = %v, want 40", got)
	}
	if got := lc.WorkedArrivalRate(); got != 60 {
		t.Errorf("scaled worked arrival rate = %v, want 60", got)
	}
}

// WorkedAirportRates splits the worked departure and arrival rates by airport,
// applying the rate scales and leaving out background traffic, overflights, and
// with them any airport with nothing worked at all.
func TestWorkedAirportRates(t *testing.T) {
	lc := backgroundRateConfig()

	if got, want := lc.WorkedAirportRates(), map[av.ICAOAirportCode]float32{"KMSP": 50}; !maps.Equal(got, want) {
		t.Errorf("WorkedAirportRates = %v, want %v", got, want)
	}

	lc.DepartureRateScale, lc.InboundFlowRateScale = 2, 2
	if got, want := lc.WorkedAirportRates(), map[av.ICAOAirportCode]float32{"KMSP": 100}; !maps.Equal(got, want) {
		t.Errorf("scaled WorkedAirportRates = %v, want %v", got, want)
	}
}

// A config nobody classified--one built without a scenario to walk--has to go on
// reporting all of its traffic rather than none of it.
func TestWorkedRatesWithoutClassification(t *testing.T) {
	lc := backgroundRateConfig()
	lc.DepartureBackground, lc.InboundFlowBackground = nil, nil

	if got, want := lc.WorkedDepartureRate(), lc.TotalDepartureRate(); got != want {
		t.Errorf("worked departure rate = %v, want the total %v", got, want)
	}
	if got, want := lc.WorkedArrivalRate(), lc.TotalArrivalRate(); got != want {
		t.Errorf("worked arrival rate = %v, want the total %v", got, want)
	}
	if got, want := lc.WorkedOverflightRate(), lc.TotalOverflightRate(); got != want {
		t.Errorf("worked overflight rate = %v, want the total %v", got, want)
	}
}

// The counts drive both whether the rate UI offers a section at all and how
// wide its table is, so they have to leave out the same traffic the Worked
// rates do.
func TestWorkedFlowCounts(t *testing.T) {
	lc := backgroundRateConfig()

	if got, want := lc.WorkedDepartureCounts(), map[av.ICAOAirportCode]int{"KMSP": 1}; !maps.Equal(got, want) {
		t.Errorf("WorkedDepartureCounts = %v, want %v", got, want)
	}
	if got, want := lc.WorkedInboundFlowCounts(), map[av.ICAOAirportCode]int{"KMSP": 1}; !maps.Equal(got, want) {
		t.Errorf("WorkedInboundFlowCounts = %v, want %v", got, want)
	}
	if got, want := lc.WorkedOverflightGroups(), []string{"WORKED"}; !slices.Equal(got, want) {
		t.Errorf("WorkedOverflightGroups = %v, want %v", got, want)
	}
	if !lc.HaveWorkedDepartures() || !lc.HaveWorkedArrivals() || !lc.HaveWorkedOverflights() {
		t.Errorf("config with worked traffic reported as having none")
	}

	// A scenario whose airport is all departures for virtual controllers--an
	// arrival position's, say--offers no departures to configure at all.
	lc.DepartureBackground["KMSP"] = map[av.RunwayID]map[string]bool{"30L": {"": true}}
	if got := lc.WorkedDepartureCounts(); len(got) != 0 {
		t.Errorf("WorkedDepartureCounts = %v, want none", got)
	}
	if lc.HaveWorkedDepartures() {
		t.Errorf("config with only background departures reported as having some")
	}
}

// A config nobody classified counts all of its flows, as it did before any of
// this.
func TestWorkedFlowCountsWithoutClassification(t *testing.T) {
	lc := backgroundRateConfig()
	lc.DepartureBackground, lc.InboundFlowBackground = nil, nil

	if got, want := lc.WorkedDepartureCounts(), map[av.ICAOAirportCode]int{"KMSP": 1, "KSTP": 1}; !maps.Equal(got, want) {
		t.Errorf("WorkedDepartureCounts = %v, want %v", got, want)
	}
	if got, want := lc.WorkedInboundFlowCounts(), map[av.ICAOAirportCode]int{"KMSP": 2}; !maps.Equal(got, want) {
		t.Errorf("WorkedInboundFlowCounts = %v, want %v", got, want)
	}
	if got, want := lc.WorkedOverflightGroups(), []string{"BACKGROUND", "WORKED"}; !slices.Equal(got, want) {
		t.Errorf("WorkedOverflightGroups = %v, want %v", got, want)
	}
}

// Schedule generation steps through time at the configured rates, and a rate
// that is negative or not a number never gets anywhere. A client can send any
// launch config, so these have to be turned away.
func TestLaunchConfigValidate(t *testing.T) {
	if err := backgroundRateConfig().Validate(); err != nil {
		t.Errorf("valid config: %v", err)
	}

	atLimit := backgroundRateConfig()
	atLimit.DepartureRates["KMSP"]["30L"][""] = MaxLaunchRate - 5
	if err := atLimit.Validate(); err != nil {
		t.Errorf("config at the rate limit: %v", err)
	}

	for _, test := range []struct {
		name   string
		modify func(lc *LaunchConfig)
	}{
		{"negative arrival rate", func(lc *LaunchConfig) { lc.InboundFlowRates["WORKED"]["KMSP"] = -3 }},
		{"negative overflight rate", func(lc *LaunchConfig) { lc.InboundFlowRates["WORKED"]["overflights"] = -1 }},
		{"negative departure rate", func(lc *LaunchConfig) { lc.DepartureRates["KMSP"]["30L"][""] = -1 }},
		{"NaN rate scale", func(lc *LaunchConfig) { lc.InboundFlowRateScale = float32(gomath.NaN()) }},
		{"infinite VFR rate", func(lc *LaunchConfig) {
			lc.VFRAirportRates = map[av.ICAOAirportCode]float32{"KFCM": float32(gomath.Inf(1))}
		}},
		{"negative VFF request rate", func(lc *LaunchConfig) { lc.VFFRequestRate = -1 }},
		{"too many arrivals", func(lc *LaunchConfig) { lc.InboundFlowRates["WORKED"]["KMSP"] = MaxLaunchRate }},
		{"too many departures", func(lc *LaunchConfig) { lc.DepartureRateScale = 10 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			lc := backgroundRateConfig()
			test.modify(lc)
			if err := lc.Validate(); !errors.Is(err, ErrInvalidLaunchConfig) {
				t.Errorf("error is %v, want %v", err, ErrInvalidLaunchConfig)
			}
		})
	}
}

// A negative arrival rate once had regenerating the schedule step backward
// through time forever with the sim locked, which wedged the server.
func TestSetLaunchConfigRejectsInvalidRates(t *testing.T) {
	start := NewSimTime(time.Date(2026, time.July, 14, 14, 0, 0, 0, time.UTC))
	s := scenarioScheduleTestSim(start)
	s.generateSchedule(nil)
	arrivals := len(s.Schedule.Arrivals)

	lc := s.State.LaunchConfig
	lc.InboundFlowRates = map[string]map[string]float32{"TEST": {"KMSP": -3, "overflights": 10}}
	if err := s.SetLaunchConfig("", lc, nil); !errors.Is(err, ErrInvalidLaunchConfig) {
		t.Errorf("error is %v, want %v", err, ErrInvalidLaunchConfig)
	}
	if r := s.State.LaunchConfig.InboundFlowRates["TEST"]["KMSP"]; r != 20 {
		t.Errorf("arrival rate %v after the rejected config, want 20", r)
	}
	if n := len(s.Schedule.Arrivals); n != arrivals {
		t.Errorf("%d scheduled arrivals after the rejected config, want %d", n, arrivals)
	}
}

// A rate for a runway or VFR airport the sim doesn't launch from has no
// launch state to update, and once dereferenced a nil one.
func TestSetLaunchConfigRejectsUnknownRunways(t *testing.T) {
	start := NewSimTime(time.Date(2026, time.July, 14, 14, 0, 0, 0, time.UTC))
	for _, tc := range []struct {
		name   string
		modify func(lc *LaunchConfig)
	}{
		{"unknown airport", func(lc *LaunchConfig) {
			lc.DepartureRates = map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{"KXXX": {"4": {"": 10}}}
		}},
		{"unknown runway", func(lc *LaunchConfig) {
			lc.DepartureRates = map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{"KMSP": {"4": {"": 10}}}
		}},
		{"unknown VFR airport", func(lc *LaunchConfig) {
			lc.VFRAirportRates = map[av.ICAOAirportCode]float32{"KXXX": 10}
		}},
		{"airport without VFR traffic", func(lc *LaunchConfig) {
			lc.VFRAirportRates = map[av.ICAOAirportCode]float32{"KMSP": 10}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scenarioScheduleTestSim(start)
			s.DepartureState["KMSP"] = map[av.RunwayID]*RunwayLaunchState{"12L": {IFRSpawnRate: 30}}

			lc := s.State.LaunchConfig
			tc.modify(&lc)
			if err := s.SetLaunchConfig("", lc, nil); !errors.Is(err, ErrInvalidLaunchConfig) {
				t.Errorf("error is %v, want %v", err, ErrInvalidLaunchConfig)
			}
			if r := s.State.LaunchConfig.DepartureRates["KMSP"]["12L"][""]; r != 30 {
				t.Errorf("departure rate %v after the rejected config, want 30", r)
			}
		})
	}
}

// Raising a runway's departure rate once culled its waiting departures to
// a sixth of the new hourly rate, leaving the runway idle until
// replacements were through the gate. Only lowering it culls.
func TestDepartureRateChangeCullsOnlyWhenLowered(t *testing.T) {
	start := NewSimTime(time.Date(2026, time.July, 14, 14, 0, 0, 0, time.UTC))
	s := scenarioScheduleTestSim(start)
	s.generateSchedule(nil)
	depState := &RunwayLaunchState{IFRSpawnRate: 30, PublishedDepartures: make(map[string]int)}
	s.DepartureState["KMSP"] = map[av.RunwayID]*RunwayLaunchState{"12L": depState}
	for _, callsign := range []av.ADSBCallsign{"TST1", "TST2", "TST3", "TST4", "TST5", "TST6", "TST7", "TST8"} {
		s.Aircraft[callsign] = &Aircraft{ADSBCallsign: callsign}
		depState.Gate = append(depState.Gate, DepartureAircraft{ADSBCallsign: callsign})
	}

	setRate := func(r float32) {
		t.Helper()
		lc := s.State.LaunchConfig
		lc.DepartureRates = map[av.ICAOAirportCode]map[av.RunwayID]map[string]float32{"KMSP": {"12L": {"": r}}}
		if err := s.SetLaunchConfig("", lc, nil); err != nil {
			t.Fatal(err)
		}
	}

	setRate(36)
	if n := len(depState.Gate); n != 8 {
		t.Errorf("%d departures at the gate after raising the rate, want 8", n)
	}

	setRate(12)
	if n := len(depState.Gate); n != 2 {
		t.Errorf("%d departures at the gate after lowering the rate to 12, want 2", n)
	}
	if n := len(s.Aircraft); n != 2 {
		t.Errorf("%d aircraft after lowering the rate to 12, want 2", n)
	}
}
