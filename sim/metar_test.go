// sim/metar_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/wx"
)

// setStationMETAR makes m the report in force at the station, which becomes one
// of the sim's weather stations and one whose report it shows.
func setStationMETAR(s *Sim, icao av.ICAOAirportCode, m wx.METAR) {
	if s.METAR == nil {
		s.METAR = make(map[av.ICAOAirportCode][]wx.METAR)
	}
	s.METAR[icao] = []wx.METAR{m}
	if _, ok := slices.BinarySearch(s.WeatherStations, icao); !ok {
		s.WeatherStations = append(s.WeatherStations, icao)
		slices.Sort(s.WeatherStations)
	}
	if s.State.METAR == nil {
		s.State.METAR = make(map[av.ICAOAirportCode]wx.METAR)
	}
	s.State.METAR[icao] = m
}

// clearStationMETAR removes the station's reports.
func clearStationMETAR(s *Sim, icao av.ICAOAirportCode) {
	delete(s.METAR, icao)
	s.WeatherStations = slices.DeleteFunc(s.WeatherStations, func(st av.ICAOAirportCode) bool { return st == icao })
	delete(s.State.METAR, icao)
}

// clearAllStationMETAR removes every station's reports.
func clearAllStationMETAR(s *Sim) {
	clear(s.METAR)
	s.WeatherStations = nil
	clear(s.State.METAR)
}

// An airport's weather is its own station's, or else that of the station
// nearest to it.
func TestMETARStationFor(t *testing.T) {
	db.InitDB()
	stations := []av.ICAOAirportCode{"KBOS", "KISP", "KJFK"}
	for airport, want := range map[av.ICAOAirportCode]av.ICAOAirportCode{
		"KJFK": "KJFK", // its own
		"KHWV": "KISP", // Brookhaven, on Long Island
		"KBED": "KBOS", // Bedford, outside Boston
	} {
		if got, ok := metarStationFor(stations, airport); !ok || got != want {
			t.Errorf("%s: station %s, want %s", airport, got, want)
		}
	}
	if _, ok := metarStationFor(nil, "KJFK"); ok {
		t.Error("a station from none")
	}
}

// Until the start time the report in force at the start time stands, so that
// prespawn sees the weather the sim starts in; after it, the one in force.
func TestMETARAt(t *testing.T) {
	db.InitDB()
	start := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	s := NewTestSim(testLogger())
	s.StartTime = NewSimTime(start)
	s.METAR = map[av.ICAOAirportCode][]wx.METAR{"KJFK": {
		{ICAO: "KJFK", Time: start.Add(-2 * time.Hour), Raw: "KJFK 1SM OVC004"},
		{ICAO: "KJFK", Time: start.Add(-time.Hour), Raw: "KJFK 10SM BKN050"},
		{ICAO: "KJFK", Time: start.Add(time.Hour), Raw: "KJFK 2SM OVC006"},
	}}
	s.WeatherStations = []av.ICAOAirportCode{"KJFK"}

	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{start.Add(-90 * time.Minute), "KJFK 10SM BKN050"}, // prespawn
		{start, "KJFK 10SM BKN050"},
		{start.Add(2 * time.Hour), "KJFK 2SM OVC006"},
	} {
		s.State.SimTime = NewSimTime(tc.at)
		if m, ok := s.metarAt("KJFK"); !ok || m.Raw != tc.want {
			t.Errorf("at %s: %q, want %q", tc.at.Format("15:04"), m.Raw, tc.want)
		}
	}
}

// A station an ERAM controller asks to see is shown but plays no part in
// the sim's weather.
func TestAddMETARIsShownOnly(t *testing.T) {
	db.InitDB()
	s := NewTestSim(testLogger())
	setStationMETAR(s, "KJFK", wx.METAR{ICAO: "KJFK", Raw: "KJFK 10SM BKN050"})

	if err := s.AddMETAR("KISP", []wx.METAR{{ICAO: "KISP", Raw: "KISP 1/4SM FG VV002"}}); err != nil {
		t.Fatal(err)
	}
	if m, ok := s.State.METAR["KISP"]; !ok || m.Raw != "KISP 1/4SM FG VV002" {
		t.Errorf("KISP shows %q", m.Raw)
	}
	if !slices.Equal(s.WeatherStations, []av.ICAOAirportCode{"KJFK"}) {
		t.Errorf("weather stations %v, want only KJFK", s.WeatherStations)
	}
	// Brookhaven is next to Islip but takes JFK's weather.
	if m, _ := s.airportMETAR("KHWV"); m.Raw != "KJFK 10SM BKN050" {
		t.Errorf("KHWV weather %q, want KJFK's", m.Raw)
	}
}
