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
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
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

	intervals := atmosIngestIntervals(metar, precip, []string{"LTS", "P31", "ZJX"}, time.Time{})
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

func TestAtmosCutoff(t *testing.T) {
	initZstdEncoders()
	db.InitDB()

	day := func(d int) time.Time { return time.Date(2026, time.January, d, 0, 0, 0, 0, time.UTC) }
	every := func(start, end time.Time, step time.Duration) []time.Time {
		var times []time.Time
		for tm := start; !tm.After(end); tm = tm.Add(step) {
			times = append(times, tm)
		}
		return times
	}

	metar := every(day(1), day(6), time.Hour)
	precip, err := wx.MakeManifestFromMap(map[string][]time.Time{
		"P31": every(day(1), day(6), 5*time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}

	cutoff := day(4)
	intervals := atmosIngestIntervals(metar, precip, []string{"P31"}, cutoff)
	wantIvs := []util.TimeInterval{{day(4), day(6)}}
	if got := intervals["P31"]; !slices.EqualFunc(got, wantIvs, func(a, b util.TimeInterval) bool {
		return a[0].Equal(b[0]) && a[1].Equal(b[1])
	}) {
		t.Fatalf("intervals = %v, want %v", got, wantIvs)
	}

	sb := &memBackend{objects: make(map[string][]byte)}
	// Store grids before and after cutoff, plus an average only for newTime.
	// Only post-cutoff averages should be seen by listIngestedAtmos and
	// storeAtmosSeries.
	makeGrid := func() wx.AtmosByPointSOA {
		ap := wx.MakeAtmosByPoint()
		ap.SampleStacks[math.Point2LL{-82.5, 28.0}] = &wx.AtmosSampleStack{}
		soa, err := ap.ToSOA()
		if err != nil {
			t.Fatal(err)
		}
		return soa
	}
	oldTime, newTime := day(2), day(4)
	oldGridPath := wx.BuildObjectPath("atmos", "P31", oldTime)
	newGridPath := wx.BuildObjectPath("atmos", "P31", newTime)
	if _, err := sb.StoreObject(oldGridPath, makeGrid()); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.StoreObject(newGridPath, makeGrid()); err != nil {
		t.Fatal(err)
	}

	// A grid with no average must not be reported as ingested so that the next
	// run ingests it again.
	existing, err := listIngestedAtmos(sb, intervals)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := existing[newTime]; ok {
		t.Errorf("listIngestedAtmos reported %v as ingested despite missing average", newTime)
	}

	// Store both pre-cutoff and post-cutoff averages.
	if _, err := sb.StoreObject(wx.BuildObjectPath("atmos-avg", "P31", oldTime), &wx.AtmosSampleStack{}); err != nil {
		t.Fatal(err)
	}
	if _, err := sb.StoreObject(wx.BuildObjectPath("atmos-avg", "P31", newTime), &wx.AtmosSampleStack{}); err != nil {
		t.Fatal(err)
	}

	existing, err = listIngestedAtmos(sb, intervals)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := existing[oldTime]; ok {
		t.Errorf("listIngestedAtmos returned pre-cutoff time %v", oldTime)
	}
	if !slices.Equal(existing[newTime], []string{"P31"}) {
		t.Errorf("listIngestedAtmos[%v] = %v, want [P31]", newTime, existing[newTime])
	}
	if _, ok := sb.objects[oldGridPath]; !ok {
		t.Error("old atmos grid should remain in storage")
	}

	if err := storeAtmosSeries("P31", sb, cutoff); err != nil {
		t.Fatal(err)
	}
	var seriesSOA wx.AtmosByTimeSOA
	if err := sb.ReadObject(wx.AtmosSeriesPath("P31"), &seriesSOA); err != nil {
		t.Fatal(err)
	}
	series := seriesSOA.ToAOS()
	if _, ok := series.SampleStacks[oldTime]; ok {
		t.Error("atmos series included pre-cutoff average")
	}
	if _, ok := series.SampleStacks[newTime]; !ok {
		t.Error("atmos series missing post-cutoff average")
	}
}

type readTrackingBackend struct {
	*memBackend
	reads []string
}

func (r *readTrackingBackend) ReadObject(path string, result any) error {
	r.reads = append(r.reads, path)
	return r.memBackend.ReadObject(path, result)
}

func TestAtmosSeriesIncrementalUpdate(t *testing.T) {
	initZstdEncoders()
	db.InitDB()

	day := func(d int) time.Time { return time.Date(2026, time.January, d, 0, 0, 0, 0, time.UTC) }
	t1, t2, t3 := day(1), day(2), day(3)

	makeStack := func(temp float32) *wx.AtmosSampleStack {
		var s wx.AtmosSampleStack
		for i := range wx.NumSampleLevels {
			s.Levels[i] = wx.AtmosSample{
				UComponent: 5,
				VComponent: -3,
				Height:     float32(100 + 300*i),
			}
		}
		_ = temp
		return &s
	}

	mem := &memBackend{objects: make(map[string][]byte)}
	for _, tm := range []time.Time{t1, t2} {
		if _, err := mem.StoreObject(wx.BuildObjectPath("atmos-avg", "P31", tm), makeStack(15)); err != nil {
			t.Fatal(err)
		}
	}

	// Build initial series covering t1 and t2.
	if err := storeAtmosSeries("P31", mem, t1); err != nil {
		t.Fatal(err)
	}

	// Add t3 and advance cutoff to t2; update should drop t1 and read only t3.
	if _, err := mem.StoreObject(wx.BuildObjectPath("atmos-avg", "P31", t3), makeStack(20)); err != nil {
		t.Fatal(err)
	}
	tb := &readTrackingBackend{memBackend: mem}
	if err := storeAtmosSeries("P31", tb, t2); err != nil {
		t.Fatal(err)
	}

	wantReads := []string{
		wx.AtmosSeriesPath("P31"),
		wx.BuildObjectPath("atmos-avg", "P31", t3),
	}
	if !slices.Equal(tb.reads, wantReads) {
		t.Errorf("reads = %v, want %v", tb.reads, wantReads)
	}

	var seriesSOA wx.AtmosByTimeSOA
	if err := mem.ReadObject(wx.AtmosSeriesPath("P31"), &seriesSOA); err != nil {
		t.Fatal(err)
	}
	series := seriesSOA.ToAOS()
	if _, ok := series.SampleStacks[t1]; ok {
		t.Error("pre-cutoff t1 was not dropped from series")
	}
	for _, tm := range []time.Time{t2, t3} {
		if _, ok := series.SampleStacks[tm]; !ok {
			t.Errorf("series missing %v", tm)
		}
	}
}

func TestListIngestedAtmosSinceEarlierThanSeries(t *testing.T) {
	initZstdEncoders()
	db.InitDB()

	day := func(d int) time.Time { return time.Date(2026, time.January, d, 0, 0, 0, 0, time.UTC) }
	t1, t2, t3 := day(1), day(3), day(4)

	mem := &memBackend{objects: make(map[string][]byte)}
	// Store averages for t1, t2, t3, but build the series starting at t2 only.
	for _, tm := range []time.Time{t1, t2, t3} {
		if _, err := mem.StoreObject(wx.BuildObjectPath("atmos-avg", "P31", tm), &wx.AtmosSampleStack{}); err != nil {
			t.Fatal(err)
		}
	}
	// Initial series has only t2 (t3 written after the last rollup, t1 before series start).
	at := wx.AtmosByTime{SampleStacks: map[time.Time]*wx.AtmosSampleStack{t2: {}}}
	soa, err := at.ToSOA()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mem.StoreObject(wx.AtmosSeriesPath("P31"), soa); err != nil {
		t.Fatal(err)
	}

	intervals := map[string][]util.TimeInterval{
		"P31": {{t1, day(5)}},
	}
	existing, err := listIngestedAtmos(mem, intervals)
	if err != nil {
		t.Fatal(err)
	}
	for _, tm := range []time.Time{t1, t2, t3} {
		if !slices.Equal(existing[tm], []string{"P31"}) {
			t.Errorf("existing[%v] = %v, want [P31]", tm, existing[tm])
		}
	}
}
