// client/state_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import (
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/wx"
)

func TestGetInitialAltitudeLimits(t *testing.T) {
	unrestricted := sim.UnrestrictedAltitudeLimits

	// makeState returns the state for a user signed in to sector 08, with the
	// given limits adapted for that position and for the scenario.
	makeState := func(position, scenario sim.AltitudeLimits) SimState {
		var ss SimState
		ss.UserTCW = "08"
		ss.ScenarioAltitudeLimits = scenario
		ss.FacilityAdaptation.Positions = map[sim.ControlPosition]*sim.PositionAdaptation{
			"08": {AltitudeLimits: position},
		}
		return ss
	}

	for _, c := range []struct {
		what               string
		position, scenario sim.AltitudeLimits
		targets, ldbs      [2]int
	}{
		{"nothing adapted", sim.AltitudeLimits{}, sim.AltitudeLimits{}, unrestricted, unrestricted},
		{"scenario only", sim.AltitudeLimits{}, sim.AltitudeLimits{Combined: [2]int{0, 230}},
			[2]int{0, 230}, [2]int{0, 230}},
		{"position only", sim.AltitudeLimits{Combined: [2]int{240, 999}}, sim.AltitudeLimits{},
			[2]int{240, 999}, [2]int{240, 999}},
		// The position wins outright: the scenario's LDB filter is not mixed
		// into a position that adapts only its target filter.
		{"position wins", sim.AltitudeLimits{Targets: [2]int{240, 999}},
			sim.AltitudeLimits{LDBs: [2]int{50, 180}}, [2]int{240, 999}, unrestricted},
	} {
		ss := makeState(c.position, c.scenario)
		targets, ldbs := ss.GetInitialAltitudeLimits()
		if targets != c.targets || ldbs != c.ldbs {
			t.Errorf("%s: got targets %v, LDBs %v; expected %v and %v", c.what, targets, ldbs,
				c.targets, c.ldbs)
		}
	}

	// A position with no adaptation of its own falls through to the scenario.
	var ss SimState
	ss.UserTCW = "09"
	ss.ScenarioAltitudeLimits = sim.AltitudeLimits{LDBs: [2]int{50, 180}}
	if targets, ldbs := ss.GetInitialAltitudeLimits(); targets != unrestricted || ldbs != [2]int{50, 180} {
		t.Errorf("unadapted position: got targets %v, LDBs %v", targets, ldbs)
	}
}

// A position's altitude range follows the same precedence as the scope's
// center; a TCW that owns several positions gets the union of their ranges.
func TestGetAltitudeRange(t *testing.T) {
	makeState := func(position, scenario, area, facility [2]int) SimState {
		var ss SimState
		ss.UserTCW = "08"
		ss.ScenarioAltitudeRange = scenario
		ss.Controllers = map[sim.ControlPosition]*av.Controller{"08": {Area: "1"}}
		ss.FacilityAdaptation.AltitudeRange = facility
		ss.FacilityAdaptation.Areas = map[string]*sim.AreaAdaptation{"1": {AltitudeRange: area}}
		ss.FacilityAdaptation.Positions = map[sim.ControlPosition]*sim.PositionAdaptation{
			"08": {AltitudeRange: position},
		}
		return ss
	}

	none := [2]int{}
	low, mid, high, top := [2]int{0, 10000}, [2]int{11000, 23000}, [2]int{24000, 33000}, [2]int{34000, 60000}
	for _, c := range []struct {
		what                               string
		position, scenario, area, facility [2]int
		want                               [2]int
	}{
		{"nothing adapted", none, none, none, none, sim.DefaultAltitudeRange},
		{"facility", none, none, none, low, low},
		{"area over facility", none, none, mid, low, mid},
		{"scenario over area", none, high, mid, low, high},
		{"controller over scenario", top, high, mid, low, top},
	} {
		ss := makeState(c.position, c.scenario, c.area, c.facility)
		if got := ss.GetAltitudeRange(); got != c.want {
			t.Errorf("%s: got %v, expected %v", c.what, got, c.want)
		}
	}

	ss := makeState(top, none, none, none)
	ss.FacilityAdaptation.Positions["09"] = &sim.PositionAdaptation{AltitudeRange: mid}
	ss.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{
		"08": {PrimaryTCP: "08", SecondaryTCPs: []sim.SecondaryTCP{{TCP: "09"}}},
	}
	if got := ss.GetAltitudeRange(); got != [2]int{11000, 60000} {
		t.Errorf("consolidated: got %v, expected [11000 60000]", got)
	}
}

// The METAR that the client shows is the one in force at the sim's time,
// also after the sim runs past the span of reports that the client read
// first.
func TestMETARFollowsSimTime(t *testing.T) {
	intervals := wx.FacilityTimeIntervals("PHL")
	if len(intervals) == 0 {
		t.Fatal("PHL: no weather in the resources")
	}
	start := intervals[0].Start().Add(2 * time.Hour)

	c := &ControlClient{}
	c.State.SimTime = sim.NewSimTime(start)
	c.showMETAR([]av.ICAOAirportCode{"KPHL", "KZZZ"})
	if _, ok := c.State.METAR["KZZZ"]; ok {
		t.Error("METAR for a station that has no reports")
	}

	for _, d := range []time.Duration{0, 3 * time.Hour, metarSpan - time.Hour, metarSpan + time.Hour, 2*metarSpan + time.Hour} {
		now := start.Add(d)
		c.State.SimTime = sim.NewSimTime(now)
		c.updateMETAR()

		reports, err := wx.GetMETARWindows([]av.ICAOAirportCode{"KPHL"}, now, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		want := wx.METARForTime(reports["KPHL"], now)
		if want.Raw == "" {
			t.Fatalf("after %s: no KPHL report in the resources", d)
		}
		if got := c.State.METAR["KPHL"]; got.Raw != want.Raw {
			t.Errorf("after %s: METAR %q, want %q", d, got.Raw, want.Raw)
		}
	}
}
