// wx/resources.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"

	"github.com/klauspost/compress/zstd"
	"github.com/vmihailenco/msgpack/v5"
)

// The TFRs, loaded asynchronously at startup via Init(). The channel is
// closed when loading completes; callers block on it if the data isn't ready
// yet.
var tfrCache struct {
	done chan struct{}
	tfrs []av.TFR
	err  error
}

// bundledMETAR holds the bundled METAR months that have been read, by path;
// nil for a month that the resources don't have.
var bundledMETAR struct {
	mu     sync.Mutex
	months map[string]*METARMonth
}

// The bundled manifests are loaded on first use. The atmos manifest lists the
// times of both the bundled averaged profiles and the full grids in GCS, which
// are the same: each profile is the average of one grid. The precip manifest
// lists the radar images in GCS.
var (
	bundledAtmosManifest  = sync.OnceValues(func() (*Manifest, error) { return loadBundledManifest("atmos") })
	bundledPrecipManifest = sync.OnceValues(func() (*Manifest, error) { return loadBundledManifest("precip") })
)

func loadBundledManifest(prefix string) (*Manifest, error) {
	path := "wx/" + ManifestPath(prefix)
	f, err := fs.ReadFile(util.GetResourcesFS(), path)
	if err != nil {
		return nil, err
	}
	m, err := LoadManifest(bytes.NewReader(f))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

var wxInitOnce sync.Once

func Init() {
	wxInitOnce.Do(initResources)
}

func initResources() {
	tfrCache.done = make(chan struct{})
	go func() {
		defer close(tfrCache.done)
		f, err := fs.ReadFile(util.GetResourcesFS(), "wx/"+TFRFilename)
		if err != nil {
			tfrCache.err = err
			return
		}
		tfrCache.tfrs, tfrCache.err = LoadCompressedTFRs(bytes.NewReader(f))
	}()
}

///////////////////////////////////////////////////////////////////////////
// Resource availability intervals

const (
	metarIntervalTolerance  = 75 * time.Minute
	precipIntervalTolerance = 40 * time.Minute
)

// METARIntervals converts METAR timestamps to time intervals suitable for weather data.
func METARIntervals(times []time.Time) []util.TimeInterval {
	return util.FindTimeIntervals(times, metarIntervalTolerance)
}

// PrecipIntervals converts precipitation timestamps to time intervals suitable for weather data.
func PrecipIntervals(times []time.Time) []util.TimeInterval {
	return util.FindTimeIntervals(times, precipIntervalTolerance)
}

// AtmosIntervals converts a facility's atmosphere timestamps to time
// intervals suitable for weather data; data is continuous if it comes as
// often as the facility's grids are issued.
func AtmosIntervals(facility string, times []time.Time) []util.TimeInterval {
	return util.FindTimeIntervals(times, AtmosInterval(facility)+5*time.Minute)
}

// MergeAndAlignToMidnight merges multiple sets of time intervals and aligns them to
// full 24-hour periods starting and ending at midnight UTC (0000Z).
func MergeAndAlignToMidnight(intervals ...[]util.TimeInterval) []util.TimeInterval {
	if len(intervals) == 0 {
		return nil
	}

	iv := util.IntersectAllIntervals(intervals...)

	iv = util.MapSlice(iv, func(ti util.TimeInterval) util.TimeInterval {
		// Make sure we're in UTC.
		ti = util.TimeInterval{ti[0].UTC(), ti[1].UTC()}

		// Ensure that all intervals start and end at 0000Z by
		// advancing the start and pulling back the end as needed. Note
		// that this may give us some invalid intervals, but we will
		// cull those shortly.
		start := ti.Start().Truncate(24 * time.Hour)
		if !ti.Start().Equal(start) {
			// Interval doesn't start at midnight, so this day isn't fully covered
			start = start.Add(24 * time.Hour)
		}
		end := ti.End().Truncate(24 * time.Hour)

		return util.TimeInterval{start, end}
	})

	iv = util.FilterSliceInPlace(iv, func(in util.TimeInterval) bool {
		return in.Start().Before(in.End())
	})

	return iv
}

// FullDataDays computes time intervals where both METAR and precip have
// continuous coverage, aligned to full 24-hour periods at midnight UTC.
func FullDataDays(metar, precip []time.Time) []util.TimeInterval {
	return MergeAndAlignToMidnight(METARIntervals(metar), PrecipIntervals(precip))
}

///////////////////////////////////////////////////////////////////////////
// Resource data access

// bundledMETARMonth returns the bundled reports from the month that t falls
// in, or nil if there are none.
func bundledMETARMonth(t time.Time) (*METARMonth, error) {
	bundledMETAR.mu.Lock()
	defer bundledMETAR.mu.Unlock()

	p := METARMonthPath(t)
	if m, ok := bundledMETAR.months[p]; ok {
		return m, nil
	}

	var m *METARMonth
	b, err := fs.ReadFile(util.GetResourcesFS(), "wx/"+p)
	if err == nil {
		if m, err = ReadMETARMonth(bytes.NewReader(b)); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if bundledMETAR.months == nil {
		bundledMETAR.months = make(map[string]*METARMonth)
	}
	bundledMETAR.months[p] = m
	return m, nil
}

// bundledMETARMonths returns the first day of each month that the bundled
// resources have reports from, in order.
func bundledMETARMonths() ([]time.Time, error) {
	entries, err := fs.ReadDir(util.GetResourcesFS(), "wx/metar")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var months []time.Time
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".msgpack"); ok {
			if t, err := time.Parse("2006-01", name); err == nil {
				months = append(months, t)
			}
		}
	}
	slices.SortFunc(months, time.Time.Compare)
	return months, nil
}

// bundledMETARRecords returns each airport's bundled reports from the months
// that t0 and t1 and the ones between them fall in, in time order.
func bundledMETARRecords(airports []av.ICAOAirportCode, t0, t1 time.Time) (map[av.ICAOAirportCode][]METARRecord, error) {
	records := make(map[av.ICAOAirportCode][]METARRecord)
	t0 = t0.UTC()
	first := time.Date(t0.Year(), t0.Month(), 1, 0, 0, 0, 0, time.UTC)
	for month := first; !month.After(t1); month = month.AddDate(0, 1, 0) {
		m, err := bundledMETARMonth(month)
		if err != nil {
			return nil, err
		}
		if m == nil {
			continue
		}
		for _, ap := range airports {
			rs, err := m.Records(string(ap))
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", ap, month.Format("2006-01"), err)
			}
			records[ap] = append(records[ap], rs...)
		}
	}
	return records, nil
}

// GetMETARWindows returns, for each of the airports, the bundled METAR
// reports that cover the d-long window that opens at start: the last report
// at or before start, then each later one within d of it. It leaves out the
// airports that have no reports for the window.
func GetMETARWindows(airports []av.ICAOAirportCode, start time.Time, d time.Duration) (map[av.ICAOAirportCode][]METAR, error) {
	records, err := bundledMETARRecords(airports, start, start.Add(d))
	if err != nil {
		return nil, err
	}
	// The report in force at start may be from the month before.
	earlier := util.FilterSlice(airports, func(ap av.ICAOAirportCode) bool {
		rs := records[ap]
		return len(rs) == 0 || rs[0].Time.After(start)
	})
	if len(earlier) > 0 {
		s := start.UTC()
		lastMonth := time.Date(s.Year(), s.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
		prev, err := bundledMETARRecords(earlier, lastMonth, lastMonth)
		if err != nil {
			return nil, err
		}
		for ap, rs := range prev {
			records[ap] = append(rs, records[ap]...)
		}
	}

	windows := make(map[av.ICAOAirportCode][]METAR)
	for ap, rs := range records {
		if lo, hi := metarWindow(rs, start, d); hi > lo {
			windows[ap] = makeMETARs(string(ap), rs, lo, hi)
		}
	}
	return windows, nil
}

// metarWindow returns the range of the reports, which are in time order,
// that cover the d-long window that opens at start: the last report at or
// before start, then each later one within d of it.
func metarWindow(rs []METARRecord, start time.Time, d time.Duration) (int, int) {
	// The index of the first report after start.
	i, _ := slices.BinarySearchFunc(rs, start, func(r METARRecord, t time.Time) int {
		return util.Select(r.Time.After(t), 1, -1)
	})
	j := i
	for j < len(rs) && rs[j].Time.Sub(start) < d {
		j++
	}
	return max(i-1, 0), j
}

// GetMETARHistory returns all of the bundled METAR reports from each of the
// airports, in time order. It leaves out the airports that have none.
func GetMETARHistory(airports []av.ICAOAirportCode) (map[av.ICAOAirportCode][]METAR, error) {
	months, err := bundledMETARMonths()
	if err != nil || len(months) == 0 {
		return nil, err
	}
	records, err := bundledMETARRecords(airports, months[0], months[len(months)-1])
	if err != nil {
		return nil, err
	}

	history := make(map[av.ICAOAirportCode][]METAR)
	for ap, rs := range records {
		if len(rs) > 0 {
			history[ap] = makeMETARs(string(ap), rs, 0, len(rs))
		}
	}
	return history, nil
}

// METARAirports returns the airports that the bundled resources have METAR
// reports for.
func METARAirports() ([]av.ICAOAirportCode, error) {
	months, err := bundledMETARMonths()
	if err != nil {
		return nil, err
	}
	airports := make(map[av.ICAOAirportCode]bool)
	for _, month := range months {
		m, err := bundledMETARMonth(month)
		if err != nil {
			return nil, err
		}
		for _, st := range m.Stations() {
			airports[av.ICAOAirportCode(st)] = true
		}
	}
	return util.SortedMapKeys(airports), nil
}

// NearestMETARStation returns the airport itself if it is one of the stations
// and otherwise the station closest to it.
func NearestMETARStation(airport av.ICAOAirportCode, stations []av.ICAOAirportCode) (av.ICAOAirportCode, bool) {
	if slices.Contains(stations, airport) {
		return airport, true
	}
	ap, ok := db.DB.Airports[airport]
	if !ok {
		return "", false
	}
	var nearest av.ICAOAirportCode
	var nearestDistance float32
	for _, station := range stations {
		if sp, ok := db.DB.Airports[station]; ok {
			if d := math.NMDistance2LL(ap.Location, sp.Location); nearest == "" || d < nearestDistance {
				nearest, nearestDistance = station, d
			}
		}
	}
	return nearest, nearest != ""
}

var facilityIntervals struct {
	mu sync.Mutex
	m  map[string][]util.TimeInterval
}

// FacilityTimeIntervals returns the days that the bundled manifests have both
// atmospheric data and radar for the facility; sims for it should start
// within them. It returns nil if the manifests have neither for the facility.
func FacilityTimeIntervals(facility string) []util.TimeInterval {
	facilityIntervals.mu.Lock()
	defer facilityIntervals.mu.Unlock()

	if iv, ok := facilityIntervals.m[facility]; ok {
		return iv
	}

	atmos, err := bundledAtmosManifest()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
	}
	precip, err := bundledPrecipManifest()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
	}

	iv := facilityTimeIntervals(atmos, precip, facility)
	if facilityIntervals.m == nil {
		facilityIntervals.m = make(map[string][]util.TimeInterval)
	}
	facilityIntervals.m[facility] = iv
	return iv
}

// facilityTimeIntervals intersects whichever of the atmos and precip
// manifests have the facility; either may be nil.
func facilityTimeIntervals(atmos, precip *Manifest, facility string) []util.TimeInterval {
	var intervals [][]util.TimeInterval
	if atmos != nil {
		if times, ok := atmos.GetTimestamps(facility); ok {
			intervals = append(intervals, AtmosIntervals(facility, times))
		}
	}
	if precip != nil {
		if times, ok := precip.GetTimestamps(facility); ok {
			intervals = append(intervals, PrecipIntervals(times))
		}
	}
	return MergeAndAlignToMidnight(intervals...)
}

// GetAtmosByTime returns atmospheric data for a facility from bundled resources.
func GetAtmosByTime(facility string) (*AtmosByTime, error) {
	Init()
	return loadAtmosByTime(facility)
}

// loadAtmosByTime reads and decodes atmospheric data for a single facility from disk.
func loadAtmosByTime(facility string) (*AtmosByTime, error) {
	path := "wx/atmos/" + facility + ".msgpack.zst"

	f, err := fs.ReadFile(util.GetResourcesFS(), path)
	if err != nil {
		return nil, err
	}

	zr, err := zstd.NewReader(bytes.NewReader(f), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	var atmosTimesSOA AtmosByTimeSOA
	if err := msgpack.NewDecoder(zr).Decode(&atmosTimesSOA); err != nil {
		return nil, err
	}

	atmosByTime := atmosTimesSOA.ToAOS()
	return &atmosByTime, nil
}

// GetCachedTFRsForARTCC returns TFRs from bundled resources matching the given
// ARTCC that are active at time t.
func GetCachedTFRsForARTCC(artcc string, t time.Time) ([]av.TFR, error) {
	Init()
	<-tfrCache.done
	if tfrCache.err != nil {
		return nil, tfrCache.err
	}
	return GetTFRsForARTCC(tfrCache.tfrs, artcc, t), nil
}

// GetCachedTFRsForTRACON returns TFRs from bundled resources matching the parent
// ARTCC that are active at time t and geographically near center.
func GetCachedTFRsForTRACON(artcc string, center math.Point2LL,
	rangeNm float32, t time.Time) ([]av.TFR, error) {
	Init()
	<-tfrCache.done
	if tfrCache.err != nil {
		return nil, tfrCache.err
	}
	return GetTFRsForTRACON(tfrCache.tfrs, artcc, center, rangeNm, t), nil
}
