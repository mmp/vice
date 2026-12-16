// sim/inspect_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
)

func TestFlightRecordingAt(t *testing.T) {
	start := NewSimTime(time.Date(2026, time.June, 13, 15, 0, 0, 0, time.UTC))
	r := FlightRecording{
		Start:    start,
		Interval: 5 * time.Second,
		Samples:  []FlightSample{{Altitude: 1000}, {Altitude: 2000}, {Altitude: 4000}},
	}

	for _, tc := range []struct {
		at       time.Duration
		altitude float32
		ok       bool
	}{
		{at: -time.Second},
		{at: 0, altitude: 1000, ok: true},
		{at: 2500 * time.Millisecond, altitude: 1500, ok: true},
		{at: 6 * time.Second, altitude: 2400, ok: true},
		{at: 10 * time.Second, altitude: 4000, ok: true},
		{at: 11 * time.Second},
	} {
		s, ok := r.At(start.Add(tc.at))
		if ok != tc.ok || math.Abs(s.Altitude-tc.altitude) > 1 {
			t.Errorf("%s: got %.0f, %v; want %.0f, %v", tc.at, s.Altitude, ok, tc.altitude, tc.ok)
		}
	}
}

// All of the VFR traffic flies for the whole hour that is recorded, also where
// the airports are an hour ahead or behind.
func TestPeakVFRTime(t *testing.T) {
	s := NewTestSim(testLogger())
	seedLongIslandAirports(t, s)
	airports := map[av.ICAOAirportCode]*av.Airport{"KAAA": s.State.Airports["KAAA"]}

	for day := 1; day <= 7; day++ {
		now := longIslandTime(t, day, 20)
		peak := peakVFRTime(now, airports)
		if d := now.Sub(peak); d < 0 || d >= 7*24*time.Hour {
			t.Errorf("%s: the peak, %s, isn't on the last Saturday", now, peak)
		}
		for _, at := range []time.Duration{-time.Hour, 0, 2*time.Hour - time.Second} {
			if share := vfrTimeShare(peak.Add(at)); share != (vfrShare{local: 1, crossCountry: 1}) {
				t.Errorf("%s: %+v of the traffic flies", peak.Add(at), share)
			}
		}
	}
}
