// cmd/vice/starttime_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"slices"
	"testing"
	"time"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// day is an instant in UTC, as the weather and flight coverage intervals are.
func day(month time.Month, d, hour int) time.Time {
	return time.Date(2026, month, d, hour, 0, 0, 0, time.UTC)
}

// jfk places a scenario solidly in America/New_York.
var jfk = math.Point2LL{-73.78, 40.64}

func newYork(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// localDays is the run of local midnights from day first to day last inclusive.
func localDays(loc *time.Location, month time.Month, first, last int) []time.Time {
	var days []time.Time
	for d := first; d <= last; d++ {
		days = append(days, time.Date(2026, month, d, 0, 0, 0, 0, loc))
	}
	return days
}

func TestValidStartDays(t *testing.T) {
	loc := newYork(t)

	for _, tc := range []struct {
		name     string
		source   sim.TrafficSource
		wx       []util.TimeInterval
		flights  []util.TimeInterval
		expected []time.Time
	}{
		{
			// May 1 0000Z is the evening of April 30 in New York and May 10
			// 0000Z the evening of May 9, so the whole local days inside the
			// coverage are May 1 through May 8. Counting UTC days instead gave
			// nine, one of which the calendar could never offer--the bug that
			// snapped start times to midnight.
			name:     "whole local days only",
			source:   sim.TrafficSourceScenario,
			wx:       []util.TimeInterval{{day(time.May, 1, 0), day(time.May, 10, 0)}},
			expected: localDays(loc, time.May, 1, 8),
		},
		{
			// Only historical traffic comes from the flight data, so nothing
			// else has any reason to be narrowed by it.
			name:     "scenario traffic ignores the flight data",
			source:   sim.TrafficSourceScenario,
			wx:       []util.TimeInterval{{day(time.May, 1, 0), day(time.May, 10, 0)}},
			flights:  []util.TimeInterval{{day(time.May, 4, 0), day(time.May, 5, 0)}},
			expected: localDays(loc, time.May, 1, 8),
		},
		{
			// The May 2026 outage: the data stops on the 4th and comes back
			// mid-afternoon on the 7th. With a day held back from each stretch
			// so a sim started at its end still has traffic to fly, only May 1
			// and 2 remain whole local days.
			name:   "a gap in the flight data is not offered",
			source: sim.TrafficSourceHistorical,
			wx:     []util.TimeInterval{{day(time.May, 1, 0), day(time.May, 10, 0)}},
			flights: []util.TimeInterval{
				{day(time.May, 1, 0), day(time.May, 4, 23)},
				{day(time.May, 7, 18), day(time.May, 10, 0)},
			},
			expected: localDays(loc, time.May, 1, 2),
		},
		{
			// A sim started here would run out of traffic immediately.
			name:     "a stretch shorter than a day drops out",
			source:   sim.TrafficSourceHistorical,
			wx:       []util.TimeInterval{{day(time.May, 1, 0), day(time.May, 10, 0)}},
			flights:  []util.TimeInterval{{day(time.May, 4, 0), day(time.May, 4, 18)}},
			expected: nil,
		},
		{
			name:     "no weather leaves nothing to offer",
			source:   sim.TrafficSourceHistorical,
			wx:       nil,
			flights:  []util.TimeInterval{{day(time.May, 1, 0), day(time.May, 10, 0)}},
			expected: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &NewSimConfiguration{availableWXIntervals: tc.wx}
			spec := &scenario.Spec{Center: jfk, HistoricalFlightIntervals: tc.flights}
			spec.LaunchConfig.TrafficSource = tc.source

			got := c.validStartDays(spec)
			if len(got) != len(tc.expected) {
				t.Fatalf("got %v, expected %v", got, tc.expected)
			}
			for i := range got {
				if !got[i].Equal(tc.expected[i]) {
					t.Errorf("day %d: got %v, expected %v", i, got[i], tc.expected[i])
				}
			}
		})
	}
}

// TestHistoricalTrafficStartTime is the fallback for the gap
// TestValidStartDays' "no weather leaves nothing to offer" case documents:
// with no weather data at all, a start time can still be drawn from where the
// historical flight data itself covers.
func TestHistoricalTrafficStartTime(t *testing.T) {
	loc := newYork(t)
	clock := airportClock{loc: loc, local: true}

	for _, tc := range []struct {
		name    string
		flights []util.TimeInterval
		wantOK  bool
	}{
		{
			name:    "picks from flight data coverage alone",
			flights: []util.TimeInterval{{day(time.May, 1, 0), day(time.May, 10, 0)}},
			wantOK:  true,
		},
		{
			name:    "a stretch shorter than a day drops out",
			flights: []util.TimeInterval{{day(time.May, 4, 0), day(time.May, 4, 18)}},
			wantOK:  false,
		},
		{
			name:    "no flight data at all",
			flights: nil,
			wantOK:  false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := &scenario.Spec{Center: jfk, HistoricalFlightIntervals: tc.flights}

			start, ok := historicalTrafficStartTime(spec, clock)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}

			validDays := getValidFullDays(trimHistoricalFlightIntervals(spec), clock)
			dayStart := clock.startOfDay(start)
			if !slices.ContainsFunc(validDays, func(d time.Time) bool { return d.Equal(dayStart) }) {
				t.Errorf("start = %v is not on a valid day (valid: %v)", start, validDays)
			}
			if h := start.In(loc).Hour(); h < defaultStartLocalHourMin || h >= defaultStartLocalHourMax {
				t.Errorf("start = %v, expected local hour in [%d,%d)", start.In(loc),
					defaultStartLocalHourMin, defaultStartLocalHourMax)
			}
		})
	}
}

// Without a resolvable local clock there's no daytime hour range to keep to,
// so the whole day is fair game.
func TestHistoricalTrafficStartTimeNonLocal(t *testing.T) {
	clock := airportClock{loc: time.UTC, local: false}
	spec := &scenario.Spec{
		HistoricalFlightIntervals: []util.TimeInterval{{day(time.May, 1, 0), day(time.May, 10, 0)}},
	}

	seenOutsideDaytime := false
	for range 50 {
		start, ok := historicalTrafficStartTime(spec, clock)
		if !ok {
			t.Fatal("expected a start time")
		}
		if h := start.Hour(); h < defaultStartLocalHourMin || h >= defaultStartLocalHourMax {
			seenOutsideDaytime = true
		}
	}
	if !seenOutsideDaytime {
		t.Error("50 samples never fell outside 7am-7pm; expected the whole day to be sampled")
	}
}

func TestDayWindows(t *testing.T) {
	loc := newYork(t)
	clock := airportClock{loc: loc, local: true}

	// March 8 2026 is the spring-forward day (23 hours long) and November 1
	// the fall-back day (25 hours); the windows should stick to the wall
	// clock regardless.
	days := []time.Time{
		time.Date(2026, time.March, 7, 0, 0, 0, 0, loc),
		time.Date(2026, time.March, 8, 0, 0, 0, 0, loc),
		time.Date(2026, time.November, 1, 0, 0, 0, 0, loc),
	}

	daytime := dayWindows(days, clock, 7, 19)
	for i, w := range daytime {
		if h := w.Start().In(loc).Hour(); h != 7 {
			t.Errorf("window %d starts at local hour %d, expected 7", i, h)
		}
		if h := w.End().In(loc).Hour(); h != 19 {
			t.Errorf("window %d ends at local hour %d, expected 19", i, h)
		}
	}

	full := dayWindows(days, clock, 0, 24)
	for i, w := range full {
		if !w.Start().Equal(days[i]) || !w.End().Equal(days[i].AddDate(0, 0, 1)) {
			t.Errorf("window %d is %v, expected all of %v", i, w, days[i])
		}
	}
	if d := full[1].Duration(); d != 23*time.Hour {
		t.Errorf("spring-forward day is %v long, expected 23h", d)
	}
	if d := full[2].Duration(); d != 25*time.Hour {
		t.Errorf("fall-back day is %v long, expected 25h", d)
	}
}
