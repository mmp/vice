// sim/metar.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// The sim's METAR comes in two sets. Its weather stations are those of its
// airports and the others within its cull distance; their reports, loaded
// when the sim starts, are all that its weather is drawn from. The reports it
// shows controllers, in State.METAR, are those of its airports and of any
// station that an ERAM controller asks to see; asking adds a station to that
// set only.

// metarStations returns the stations whose weather a sim uses, sorted: those
// of its airports and the others within cull nm of center, that the bundled
// METAR has reports from in the month that t falls in.
func metarStations(airports map[av.ICAOAirportCode]*av.Airport, center math.Point2LL, cull float32,
	t time.Time) ([]av.ICAOAirportCode, error) {
	bundled, err := wx.METARStationsAt(t)
	if err != nil {
		return nil, err
	}
	return util.FilterSlice(bundled, func(st av.ICAOAirportCode) bool {
		if _, ok := airports[st]; ok {
			return true
		}
		ap, ok := db.DB.Airports[st]
		return ok && math.NMDistance2LL(ap.Location, center) <= cull
	}), nil
}

// historicalSpan returns the times that a sim starting at start draws
// historical traffic from, at the given rate scale: from the start of its
// prespawn to the end of the flight data it is launched with.
func historicalSpan(start time.Time, scale int) (time.Time, time.Time) {
	return start.Add(-time.Duration(scale) * PrespawnDuration), start.Add(time.Duration(scale) * HistoricalFlightWindow)
}

// loadWeatherStations returns the weather stations of a sim starting at
// start, sorted, and their reports over the longest span of historical
// traffic that its schedule may draw on, which covers its first day. The
// stations are those of metarStations that have reports in that span.
func loadWeatherStations(airports map[av.ICAOAirportCode]*av.Airport, center math.Point2LL, cull float32,
	start time.Time) ([]av.ICAOAirportCode, map[av.ICAOAirportCode][]wx.METAR, error) {
	stations, err := metarStations(airports, center, cull, start)
	if err != nil {
		return nil, nil, err
	}
	from, until := historicalSpan(start, MaxPublishedRateScale)
	reports, err := wx.GetMETARWindows(stations, from, until.Sub(from))
	if err != nil {
		return nil, nil, err
	}
	return util.FilterSlice(stations, func(st av.ICAOAirportCode) bool { return len(reports[st]) > 0 }), reports, nil
}

// nearestMETARStation returns the one of the stations closest to p.
func nearestMETARStation(stations []av.ICAOAirportCode, p math.Point2LL) (av.ICAOAirportCode, bool) {
	var nearest av.ICAOAirportCode
	var nearestDistance float32
	for _, st := range stations {
		if ap, ok := db.DB.Airports[st]; ok {
			if d := math.NMDistance2LL(p, ap.Location); nearest == "" || d < nearestDistance {
				nearest, nearestDistance = st, d
			}
		}
	}
	return nearest, nearest != ""
}

// metarStationFor returns the one of the stations, which are sorted, whose
// weather stands for the airport's: its own, or else the nearest.
func metarStationFor(stations []av.ICAOAirportCode, airport av.ICAOAirportCode) (av.ICAOAirportCode, bool) {
	if _, ok := slices.BinarySearch(stations, airport); ok {
		return airport, true
	}
	ap, ok := db.DB.Airports[airport]
	if !ok {
		return "", false
	}
	return nearestMETARStation(stations, ap.Location)
}

// metarIMC reports whether, by the reports of the stations, the weather at
// the airport at t was instrument conditions.
func metarIMC(stations []av.ICAOAirportCode, reports map[av.ICAOAirportCode][]wx.METAR, airport av.ICAOAirportCode,
	t time.Time) bool {
	st, ok := metarStationFor(stations, airport)
	return ok && len(reports[st]) > 0 && !wx.METARForTime(reports[st], t).IsVMC()
}

// metarAt returns the station's report in force, or false if the sim has none
// from it. Until the start time, through prespawn, the report in force at the
// start time stands.
func (s *Sim) metarAt(icao av.ICAOAirportCode) (wx.METAR, bool) {
	rs := s.METAR[icao]
	if len(rs) == 0 {
		return wx.METAR{}, false
	}
	t := s.State.SimTime.Time()
	if start := s.StartTime.Time(); t.Before(start) {
		t = start
	}
	return wx.METARForTime(rs, t), true
}

// stationMETAR returns the airport's own report in force, if it is one of
// the sim's weather stations.
func (s *Sim) stationMETAR(icao av.ICAOAirportCode) (wx.METAR, bool) {
	if _, ok := slices.BinarySearch(s.WeatherStations, icao); !ok {
		return wx.METAR{}, false
	}
	return s.metarAt(icao)
}

// arrivalMETAR returns the report in force at the aircraft's arrival
// airport, or nil if it isn't one of the sim's weather stations.
func (s *Sim) arrivalMETAR(ac *Aircraft) *wx.METAR {
	if m, ok := s.stationMETAR(ac.ArrivalAirport); ok {
		return &m
	}
	return nil
}

// nearestMETAR returns the report in force and the elevation of the weather
// station closest to pos. It returns a zero METAR if there are no stations.
func (s *Sim) nearestMETAR(pos math.Point2LL) (wx.METAR, float32) {
	st, ok := nearestMETARStation(s.WeatherStations, pos)
	if !ok {
		return wx.METAR{}, 0
	}
	m, _ := s.metarAt(st)
	return m, float32(db.DB.Airports[st].Elevation)
}

// airportMETAR returns the airport's report and its elevation or, if it
// isn't a weather station, those of the station nearest to it. It returns a
// zero METAR if there are no stations.
func (s *Sim) airportMETAR(icao av.ICAOAirportCode) (wx.METAR, float32) {
	ap, ok := db.DB.Airports[icao]
	if !ok {
		return wx.METAR{}, 0
	}
	if m, ok := s.stationMETAR(icao); ok {
		return m, float32(ap.Elevation)
	}
	return s.nearestMETAR(ap.Location)
}

// airportIsVMC reports whether the weather at the airport, as airportMETAR
// gives it, allows VFR flight.
func (s *Sim) airportIsVMC(icao av.ICAOAirportCode) bool {
	metar, _ := s.airportMETAR(icao)
	return metar.IsVMC()
}

// updateShownMETAR shows the report in force of each station that the sim
// shows, and moves an airport's ATIS letter on when its report changes.
func (s *Sim) updateShownMETAR() {
	for ap, shown := range s.State.METAR {
		m, ok := s.metarAt(ap)
		if !ok {
			continue
		}
		if shown.Raw != "" && shown.Raw != m.Raw {
			if cur, ok := s.State.ATISLetter[ap]; ok {
				s.State.ATISLetter[ap] = string(rune((cur[0]-'A'+1)%26 + 'A'))
				s.ATISChangedTime[ap] = s.State.SimTime
			}
		}
		s.State.METAR[ap] = m
	}
}

// METARWindow reads the day of the airport's METAR reports that starts at the
// sim's current time from the bundled resources: what AddMETAR adds for it.
// It returns no reports for an airport the resources have none for.
func (s *Sim) METARWindow(icao av.ICAOAirportCode) ([]wx.METAR, error) {
	windows, err := wx.GetMETARWindows([]av.ICAOAirportCode{icao}, s.SimTime().Time(), 24*time.Hour)
	if err != nil {
		return nil, err
	}
	return windows[icao], nil
}

// AddMETAR shows the airport's reports, given by metar unless the sim
// already has them, in future state updates' DynamicState.METAR. They don't
// become part of the sim's weather. Returns av.ErrUnknownAirport if the ICAO
// is not in the aviation database; silently no-ops when there are no reports
// or when the airport's reports are already shown.
func (s *Sim) AddMETAR(icao av.ICAOAirportCode, metar []wx.METAR) error {
	if _, ok := db.DB.LookupICAOAirport(icao); !ok {
		return av.ErrUnknownAirport
	}
	if _, ok := s.State.METAR[icao]; ok {
		return nil
	}
	if len(s.METAR[icao]) == 0 {
		if len(metar) == 0 {
			return nil
		}
		s.METAR[icao] = metar
	}

	m, _ := s.metarAt(icao)
	s.State.METAR[icao] = m
	s.ATISChangedTime[icao] = NewSimTime(m.Time)

	s.publish()
	return nil
}
