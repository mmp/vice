// cmd/wxingest/atmos_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	gomath "math"
	"slices"
	"testing"
	"time"

	"github.com/mmp/squall"
	"github.com/mmp/vice/wx"
)

func TestAtmosIngestFollowsEachFacilitysRadar(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, time.January, d, 0, 0, 0, 0, time.UTC) }
	every := func(start, end time.Time, step time.Duration) []time.Time {
		var times []time.Time
		for t := start; !t.After(end); t = t.Add(step) {
			times = append(times, t)
		}
		return times
	}

	// METAR for January 1-5; P31's radar covers all of it, while ZJX's
	// starts on the 3rd. LTS has no radar.
	metar := every(day(1), day(6), time.Hour)
	precip, err := wx.MakeManifestFromMap(map[string][]time.Time{
		"P31": every(day(1), day(6), 5*time.Minute),
		"ZJX": every(day(3).Add(-time.Hour), day(6), 5*time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}

	intervals := atmosIngestIntervals(metar, precip, []string{"LTS", "P31", "ZJX"})
	if _, ok := intervals["LTS"]; ok {
		t.Errorf("LTS has no radar but got intervals %v", intervals["LTS"])
	}

	for _, tc := range []struct {
		t        time.Time
		ingested []string
		want     []string
	}{
		{day(2).Add(12 * time.Hour), nil, []string{"P31"}},
		{day(3).Add(12 * time.Hour), nil, []string{"P31", "ZJX"}},
		{day(3).Add(12 * time.Hour), []string{"P31"}, []string{"ZJX"}},
		{day(7), nil, nil},
	} {
		if got := facilitiesMissingAtmos(tc.t, intervals, tc.ingested); !slices.Equal(got, tc.want) {
			t.Errorf("%s with %v ingested: got %v, want %v", tc.t, tc.ingested, got, tc.want)
		}
	}
}

func TestHRRRIssuedOnEachRegionsSchedule(t *testing.T) {
	t0 := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		facility string
		t        time.Time
		want     bool
	}{
		{"P31", t0.Add(4 * time.Hour), true},
		{"A11", t0.Add(3 * time.Hour), true},
		{"A11", t0.Add(4 * time.Hour), false},
		{"ZAN", t0.Add(21 * time.Hour), true},
		{"HNL", t0.Add(6 * time.Hour), true},
		{"HNL", t0.Add(3 * time.Hour), false},
		{"OGG", t0.Add(9 * time.Hour), false},
		{"ZHN", t0.Add(18 * time.Hour), true},
		// RRFS, after the NAM, every three hours
		{"HNL", namRetirement.Add(3 * time.Hour), true},
		{"OGG", namRetirement.Add(9 * time.Hour), true},
		{"ZHN", namRetirement.Add(4 * time.Hour), false},
	} {
		if got := hrrrIssued(tc.facility, tc.t); got != tc.want {
			t.Errorf("%s at %s: got %v, want %v", tc.facility, tc.t, got, tc.want)
		}
	}
}

func TestHawaiiGRIB2URL(t *testing.T) {
	for _, tc := range []struct {
		t    time.Time
		want string
	}{
		// The NAM Hawaii nest's last grid
		{namRetirement.Add(-6 * time.Hour), "https://noaa-nam-pds.s3.amazonaws.com/nam.20261103/nam.t06z.hawaiinest.hiresf00.tm00.grib2"},
		// RRFS's first
		{namRetirement, "https://noaa-rrfs-ops-pds.s3.amazonaws.com/rrfs.20261103/12/rrfs.t12z.prslev.2p5km.f000.hi.grib2"},
	} {
		if got := hawaiiGRIB2URL(tc.t); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.t, got, tc.want)
		}
	}
}

func TestDewpointFromSpecificHumidity(t *testing.T) {
	for _, tc := range []struct {
		q, mb, want float32 // kg/kg, mb, Celsius
	}{
		{0.018, 1000, 23.32},
		{0.00261, 500, -13.90}, // from the NAM Hawaii nest's SPFH and DPT
		{0, 500, minDewpoint},
	} {
		if got := dewpointFromSpecificHumidity(tc.q, tc.mb).Celsius(); got < tc.want-0.05 || got > tc.want+0.05 {
			t.Errorf("q %g at %g mb: got %.2f C, want %.2f C", tc.q, tc.mb, got, tc.want)
		}
	}
}

func TestFillLevels(t *testing.T) {
	tmp := squall.ParameterID{Discipline: 0, Category: 0, Number: 0}
	const missing = 9.999e20
	// A field that is linear in log pressure, which filling reproduces
	// exactly; the second point is missing at 1000 mb.
	field := func(mb float64) []float32 {
		v := float32(250 + 10*gomath.Log(mb))
		if mb == 1000 {
			return []float32{v, missing}
		}
		return []float32{v, v}
	}
	records := func(mbs ...float64) []*squall.GRIB2 {
		var r []*squall.GRIB2
		for _, mb := range mbs {
			r = append(r, &squall.GRIB2{Parameter: tmp, Level: fmt.Sprintf("%g mb", mb), LevelValue: float32(mb * 100), Data: field(mb)})
		}
		return r
	}
	every25 := func(lo, hi float64) []float64 {
		var mbs []float64
		for mb := lo; mb <= hi; mb += 25 {
			mbs = append(mbs, mb)
		}
		return mbs
	}

	for _, tc := range []struct {
		name string
		mbs  []float64
	}{
		{"HRRR", append(every25(50, 1000), 1013.2)},
		{"NAM", append([]float64{30}, every25(50, 1000)...)},
		{"RRFS", append([]float64{50, 70}, every25(100, 1000)...)},
	} {
		filled, err := fillLevels(records(tc.mbs...), []string{"TMP"})
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if len(filled) != wx.NumSampleLevels {
			t.Errorf("%s: got %d records, want %d", tc.name, len(filled), wx.NumSampleLevels)
			continue
		}
		for _, r := range filled {
			level := wx.LevelIndexFromId([]byte(r.Level))
			mb := float64(wx.PressureFromLevelIndex(level))
			want := field(mb)[0]
			if got := r.Data[0]; gomath.Abs(float64(got-want)) > 1e-3 {
				t.Errorf("%s: %s: got %f, want %f", tc.name, r.Level, got, want)
			}
			// 1013.2 mb is extrapolated from 1000 mb if the source doesn't have it.
			wantMissing := mb == 1000 || (mb > 1000 && !slices.Contains(tc.mbs, 1013.2))
			if squall.IsMissing(r.Data[1]) != wantMissing {
				t.Errorf("%s: %s: got %f for the second point, want missing %v", tc.name, r.Level, r.Data[1], wantMissing)
			}
		}
	}

	// A file truncated after 500 mb is missing levels too far from any it
	// has to fill them in.
	if _, err := fillLevels(records(every25(500, 1000)...), []string{"TMP"}); err == nil {
		t.Error("truncated: expected an error")
	}
}
