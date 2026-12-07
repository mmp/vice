// cmd/vice/starttime.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"slices"
	"time"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// airportClock is the clock the new sim UI shows times on: the local one where
// the scenario is flown, which is how a controller working it thinks about the
// time of day. It falls back to Zulu only for a scenario that can't be placed
// in a time zone at all.
type airportClock struct {
	loc   *time.Location
	local bool
}

// makeScenarioClock is the clock for a scenario. Its airports aren't
// necessarily all in one time zone--A80 spans Eastern and Central--so the zone
// comes from where the scenario is centered rather than from any one of them.
// An ARTCC can be centered out over water, though (ZJX's center is in the Gulf),
// and then its airports are all there is to go on.
func makeScenarioClock(spec *scenario.Spec) airportClock {
	if loc, ok := util.TimeZoneAt(spec.Center.Latitude(), spec.Center.Longitude()); ok {
		return airportClock{loc: loc, local: true}
	}
	for _, airport := range spec.AllAirports() {
		if loc, ok := db.DB.AirportTimeZone(airport); ok {
			return airportClock{loc: loc, local: true}
		}
	}
	return airportClock{loc: time.UTC}
}

// format gives t on the clock, tagging the layout so that which clock it is on
// is never in doubt.
func (c airportClock) format(t time.Time, layout string) string {
	return t.In(c.loc).Format(layout + util.Select(c.local, "L", "Z"))
}

// startOfDay is midnight at the start of the day t falls on.
func (c airportClock) startOfDay(t time.Time) time.Time {
	t = t.In(c.loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, c.loc)
}

// onDay is the instant with t's time of day on the clock but on the day
// starting at day. Seconds are dropped, matching the picker's minute
// granularity.
func (c airportClock) onDay(t, day time.Time) time.Time {
	t, day = t.In(c.loc), day.In(c.loc)
	return time.Date(day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0, 0, c.loc).UTC()
}

// getValidFullDays returns a sorted list of days at the airport where the whole
// day, midnight to midnight on its clock, is covered by intervals. Only those
// can be started in: any time of day on one of them has weather for it.
func getValidFullDays(intervals []util.TimeInterval, clock airportClock) []time.Time {
	var days []time.Time

	for _, interval := range intervals {
		// Start at midnight of the first day that could be fully covered
		// (the day after the interval starts, if it doesn't start at midnight)
		day := clock.startOfDay(interval.Start())
		if day.Before(interval.Start()) {
			day = day.AddDate(0, 0, 1)
		}

		// Daylight saving time makes some days 23 or 25 hours long, so the next
		// midnight comes from the calendar rather than from adding 24 hours.
		for {
			nextDay := day.AddDate(0, 0, 1)
			if nextDay.After(interval.End()) {
				break
			}
			days = append(days, day)
			day = nextDay
		}
	}

	return days
}

// dayWindows returns the [fromHour, toHour) slice of each day on the clock.
// The hours follow the day's own wall clock, so windows on daylight saving
// transition days still start and end at the named hours.
func dayWindows(days []time.Time, clock airportClock, fromHour, toHour int) []util.TimeInterval {
	return util.MapSlice(days, func(d time.Time) util.TimeInterval {
		d = d.In(clock.loc)
		from := time.Date(d.Year(), d.Month(), d.Day(), fromHour, 0, 0, 0, clock.loc)
		to := time.Date(d.Year(), d.Month(), d.Day(), toHour, 0, 0, 0, clock.loc)
		return util.TimeInterval{from, to}
	})
}

// validStartDays returns the local days a sim may start on: whole days on the
// scenario's clock covered by weather and, for historical traffic, by flight
// data with at least a day left to fly, so that a sim started near the end of
// a stretch still has traffic to work. A stretch with less than that in it is
// no use to anyone and drops out.
func (c *NewSimConfiguration) validStartDays(spec *scenario.Spec) []time.Time {
	if spec == nil {
		return nil
	}

	intervals := c.availableWXIntervals
	if spec.LaunchConfig.TrafficSource == sim.TrafficSourceHistorical {
		intervals = util.IntersectIntervals(intervals, trimHistoricalFlightIntervals(spec))
	}

	return getValidFullDays(intervals, makeScenarioClock(spec))
}

// Default sim start times are picked between these local hours at the primary
// airport, so that nobody inadvertently runs a sim in the middle of the night
// and wonders where the traffic is.
const (
	defaultStartLocalHourMin = 7  // 7am
	defaultStartLocalHourMax = 19 // 7pm
)

// updateStartTimeForRunways picks a start time for the scenario, sampling
// weather to match the filter when METAR is available and falling back to a
// time drawn purely from historical traffic coverage when it isn't (e.g. a
// facility whose weather hasn't been ingested yet).
func (c *NewSimConfiguration) updateStartTimeForRunways(spec *scenario.Spec) {
	c.weatherFilterError = ""
	if spec == nil {
		return
	}
	clock := makeScenarioClock(spec)

	if start, ok := c.weatherStartTime(spec, clock); ok {
		c.StartTime = start
		return
	}
	if c.weatherFilterError != "" {
		// The filter matched nothing; leave the previous start time in place
		// rather than jumping to an arbitrary one.
		return
	}
	if spec.LaunchConfig.TrafficSource != sim.TrafficSourceHistorical {
		c.weatherFilterError = "No weather data available for this facility"
		return
	}

	start, ok := historicalTrafficStartTime(spec, clock)
	if !ok {
		c.weatherFilterError = "No weather or historical traffic data available for this facility"
		return
	}
	c.weatherFilterError = "No weather data available for this facility; " +
		"start time chosen from historical traffic coverage only"
	c.StartTime = start
}

// weatherStartTime samples a start time whose METAR matches the current
// weather filter, preferring the scenario's local daytime hours before
// falling back to any hour. It returns false with no error set when there's
// simply no METAR to sample from; it sets weatherFilterError and returns
// false when METAR exists but none of it matches the filter.
func (c *NewSimConfiguration) weatherStartTime(spec *scenario.Spec, clock airportClock) (time.Time, bool) {
	if c.airportMETAR == nil {
		return time.Time{}, false
	}

	airports, _ := c.metarAirportsByTraffic(spec)
	if len(airports) == 0 {
		return time.Time{}, false
	}
	apMETAR := c.airportMETAR[airports[0]]
	if len(apMETAR) == 0 {
		return time.Time{}, false
	}
	days := c.validStartDays(spec)
	if len(days) == 0 {
		return time.Time{}, false
	}

	// Sample a METAR matching the combined weather filter (ground winds +
	// winds aloft), preferring the daytime hours of the valid days: a sim
	// inadvertently started in the middle of the night has hardly any traffic
	// to work. Each valid day is covered midnight to midnight, so its daytime
	// slice is covered too. If the weather filter only matches at night, the
	// weather wins and the whole days are sampled instead.
	sample := func(windows []util.TimeInterval) *wx.METAR {
		return wx.SampleWeatherWithFilter(apMETAR, c.atmosByTime, windows, &c.weatherFilter,
			c.windsAloftAltitudes, spec.MagneticVariation)
	}
	var m *wx.METAR
	var windows []util.TimeInterval
	if clock.local {
		windows = dayWindows(days, clock, defaultStartLocalHourMin, defaultStartLocalHourMax)
		m = sample(windows)
	}
	if m == nil {
		windows = dayWindows(days, clock, 0, 24)
		m = sample(windows)
	}
	if m == nil {
		c.weatherFilterError = "No weather matching filters found"
		return time.Time{}, false
	}

	// Start at a random time between the sampled METAR and the next one,
	// staying inside the window the METAR was drawn from.
	startTime := m.Time.UTC()
	end := m.Time
	if i := slices.IndexFunc(windows, func(iv util.TimeInterval) bool { return iv.Contains(m.Time) }); i != -1 {
		end = windows[i].End()
	}
	idx, _ := slices.BinarySearchFunc(apMETAR, m.Time, func(m wx.METAR, t time.Time) int {
		return m.Time.Compare(t)
	})
	if idx+1 < len(apMETAR) && apMETAR[idx+1].Time.Before(end) {
		end = apMETAR[idx+1].Time
	}
	startTime = startTime.Add(rand.Make().DurationRange(0, end.Sub(m.Time)))

	return startTime, true
}

// trimHistoricalFlightIntervals holds back the last 24h of each of the
// scenario's flight-data stretches, so a sim started within what's left still
// has a day of traffic to fly.
func trimHistoricalFlightIntervals(spec *scenario.Spec) []util.TimeInterval {
	flights := util.MapSlice(spec.HistoricalFlightIntervals, func(iv util.TimeInterval) util.TimeInterval {
		return util.TimeInterval{iv[0], iv[1].Add(-24 * time.Hour)}
	})
	return util.FilterSliceInPlace(flights, func(iv util.TimeInterval) bool {
		return iv[0].Before(iv[1])
	})
}

// historicalTrafficStartTime picks a start time purely from when historical
// flight data is available, ignoring weather entirely. It's the fallback for
// a facility whose traffic is historical but whose weather hasn't been
// ingested, so a sim still starts somewhere traffic actually flies rather
// than at the zero time. Like the weather path, it keeps to local daytime
// hours where the scenario's time zone is known.
func historicalTrafficStartTime(spec *scenario.Spec, clock airportClock) (time.Time, bool) {
	days := getValidFullDays(trimHistoricalFlightIntervals(spec), clock)
	if len(days) == 0 {
		return time.Time{}, false
	}

	fromHour, toHour := defaultStartLocalHourMin, defaultStartLocalHourMax
	if !clock.local {
		fromHour, toHour = 0, 24
	}
	windows := dayWindows(days, clock, fromHour, toHour)

	iv, ok := rand.SampleWeighted(rand.Make(), windows, util.TimeInterval.Duration)
	if !ok {
		return time.Time{}, false
	}
	return iv.Start().Add(rand.Make().DurationRange(0, iv.Duration())), true
}
