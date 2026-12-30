// cmd/wxpackage/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
	"golang.org/x/sync/errgroup"

	"cloud.google.com/go/storage"
	"github.com/klauspost/compress/zstd"
	"github.com/vmihailenco/msgpack/v5"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

var (
	dateRange      = flag.String("dates", "", "Date range to package (format: 2025-08-01/2025-09-01). Mutually exclusive with -since.")
	since          = flag.String("since", "", "Earliest UTC date to package (format: 2006-01-02); defaults to one year before the run started")
	outputDir      = flag.String("output", "resources/wx", "Output directory for packaged weather data")
	facilitiesFile = flag.String("facilities", "facilities.json", "`file` with the airport and facility list written by \"viceserver -wxfacilities\"")
)

// gcsReadTimeout is the per-operation timeout for individual GCS reads.
const gcsReadTimeout = 2 * time.Minute

func packageDateRange(now time.Time, dateRangeFlag, sinceFlag string) (time.Time, time.Time, error) {
	if dateRangeFlag != "" && sinceFlag != "" {
		return time.Time{}, time.Time{}, errors.New("-dates and -since cannot both be specified")
	}
	if dateRangeFlag != "" {
		dates := strings.Split(dateRangeFlag, "/")
		if len(dates) != 2 {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid -dates format %q (expected 2025-08-01/2025-09-01)", dateRangeFlag)
		}
		startDate, err := time.Parse(time.DateOnly, dates[0])
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid start date: %w", err)
		}
		endDate, err := time.Parse(time.DateOnly, dates[1])
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid end date: %w", err)
		}
		return startDate.UTC(), endDate.UTC(), nil
	}
	if sinceFlag != "" {
		startDate, err := time.Parse(time.DateOnly, sinceFlag)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid -since date: %w", err)
		}
		return startDate.UTC(), now.UTC(), nil
	}
	return now.UTC().AddDate(-1, 0, 0).Truncate(24 * time.Hour), now.UTC(), nil
}

func main() {
	flag.Parse()

	startDate, endDate, err := packageDateRange(time.Now(), *dateRange, *since)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}

	fac, err := wx.ReadFacilities(*facilitiesFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	facilities := slices.Concat(fac.TRACONs, fac.ARTCCs)

	fmt.Printf("Found %d active airports across %d facilities (TRACONs + ARTCCs)\n", len(fac.Airports), len(facilities))

	// Initialize GCS client. Use VICE_GCS_CREDENTIALS when set; otherwise
	// fall back to Application Default Credentials (e.g. the attached
	// service account on Cloud Run).
	ctx := context.Background()
	var opts []option.ClientOption
	if credsJSON := os.Getenv("VICE_GCS_CREDENTIALS"); credsJSON != "" {
		opts = append(opts, option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(credsJSON)))
	}
	client, err := storage.NewClient(ctx, opts...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create GCS client: %v", err)
		os.Exit(1)
	}
	defer client.Close()

	bucket := client.Bucket("vice-wx")

	fmt.Printf("Processing weather data from %s to %s\n", startDate.Format(time.DateOnly), endDate.Format(time.DateOnly))

	// Create output directories
	atmosDir := filepath.Join(*outputDir, "atmos")
	if err := os.MkdirAll(atmosDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create atmos directory: %v", err)
		os.Exit(1)
	}

	// Process METAR data
	fmt.Printf("Processing METAR data for the towered airports and %d scenario IFR airports\n", len(fac.Airports))
	if err := processMETAR(ctx, bucket, fac.Airports, startDate, endDate, *outputDir); err != nil {
		fmt.Printf("Failed to process METAR: %v\n", err)
		os.Exit(1)
	}

	// Process TFR data
	fmt.Printf("Processing TFR data for %d ARTCCs\n", len(fac.ARTCCs))
	if err := processTFRs(ctx, bucket, fac.ARTCCs, startDate, endDate, *outputDir); err != nil {
		fmt.Printf("Failed to process TFRs: %v\n", err)
		os.Exit(1)
	}

	// Process atmospheric data
	fmt.Printf("Processing atmospheric data for %d facilities\n", len(facilities))
	if err := processAtmos(ctx, bucket, facilities, startDate, endDate, atmosDir); err != nil {
		fmt.Printf("Failed to process atmospheric data: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Packaging precipitation manifest\n")
	if err := processPrecipManifest(ctx, bucket, startDate, endDate, *outputDir); err != nil {
		fmt.Printf("Failed to package precipitation manifest: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Weather package created successfully in %s\n", *outputDir)
}

// gcsNewReader opens a GCS object for reading with a per-operation timeout
// and retries with exponential backoff on transient failures. The returned
// reader's context is kept alive until Close is called.
func gcsNewReader(ctx context.Context, bucket *storage.BucketHandle, path string) (io.ReadCloser, error) {
	var r *storage.Reader
	var cancel context.CancelFunc
	err := retry(ctx, 3, 10*time.Second, func() error {
		var readCtx context.Context
		readCtx, cancel = context.WithTimeout(ctx, gcsReadTimeout)

		var err error
		r, err = bucket.Object(path).NewReader(readCtx)
		if err != nil {
			cancel()
			return err
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", path, err)
	}
	return &readerWithCancel{ReadCloser: r, cancel: cancel}, nil
}

// readerWithCancel wraps a ReadCloser and calls cancel when closed,
// ensuring the context stays alive for the duration of the read.
type readerWithCancel struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (r *readerWithCancel) Close() error {
	err := r.ReadCloser.Close()
	r.cancel()
	return err
}

// processMETAR writes a file of METAR for each month that ingest has
// reports from, between start and end: the reports of the airports with a
// control tower, of the given airports, and for each fictional airport, those
// of its substitute. A month whose reports haven't changed is written with
// the same bytes. The bundled months that it didn't write are removed.
func processMETAR(ctx context.Context, bucket *storage.BucketHandle, airports []string, start, end time.Time, outputDir string) error {
	db.InitDB()
	stations := bundledMETARStations(airports)

	var months []string
	it := bucket.Objects(ctx, &storage.Query{Prefix: "metar/"})
	for {
		attrs, err := it.Next()
		if errors.Is(err, iterator.Done) {
			break
		} else if err != nil {
			return err
		}
		name, ok := strings.CutSuffix(path.Base(attrs.Name), ".msgpack")
		if !ok {
			continue
		}
		if t, err := time.Parse("2006-01", name); err == nil && t.Before(end) && t.AddDate(0, 1, 0).After(start) {
			months = append(months, attrs.Name)
		}
	}
	slices.Sort(months)

	written := make(map[string]bool)
	for _, p := range months {
		r, err := gcsNewReader(ctx, bucket, p)
		if err != nil {
			return err
		}
		month, err := wx.ReadMETARMonth(r)
		r.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}

		bundled := bundleMETARMonth(month, stations)
		var buf bytes.Buffer
		if err := bundled.Write(&buf); err != nil {
			return err
		}
		outPath := filepath.Join(outputDir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(outPath, buf.Bytes(), 0644); err != nil {
			return err
		}
		written[outPath] = true
		fmt.Printf("%s: %d stations, %s\n", p, len(bundled.Stations()), util.ByteCount(int64(buf.Len())))
	}

	// The months outside the range.
	old, _ := filepath.Glob(filepath.Join(outputDir, "metar", "*.msgpack"))
	for _, f := range old {
		if !written[f] {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// bundledMETARStations returns the stations whose METAR is bundled: those of
// the airports with a control tower, of the given airports, and of the real
// airports that stand in for fictional ones.
func bundledMETARStations(airports []string) []string {
	stations := slices.Clone(airports)
	for icao := range db.DB.Airports {
		if db.DB.HasTower(icao) {
			stations = append(stations, string(icao))
		}
	}
	stations = append(stations, slices.Collect(maps.Values(wx.METARSubstitutes))...)
	slices.Sort(stations)
	return slices.Compact(stations)
}

// bundleMETARMonth returns the month's reports from the stations, with each
// fictional airport given those of its substitute.
func bundleMETARMonth(month *wx.METARMonth, stations []string) *wx.METARMonth {
	bundled := month.Subset(stations)
	for fictional, donor := range wx.METARSubstitutes {
		bundled.Alias(fictional, donor)
	}
	return bundled
}

func processTFRs(ctx context.Context, bucket *storage.BucketHandle, artccs []string, start, end time.Time, outputDir string) error {
	// Download the full TFR file
	r, err := gcsNewReader(ctx, bucket, wx.TFRFilename)
	if err != nil {
		return err
	}
	defer r.Close()

	allTFRs, err := wx.LoadCompressedTFRs(r)
	if err != nil {
		return err
	}

	// Filter: keep TFRs whose [Effective, Expire] overlaps the date range
	// AND whose ARTCC is one we package weather for.
	var filtered []av.TFR
	for _, tfr := range allTFRs {
		if !slices.Contains(artccs, tfr.ARTCC) {
			continue
		}
		// Check time overlap: TFR is relevant if Effective < end AND Expire > start
		if tfr.Effective.Before(end) && tfr.Expire.After(start) {
			filtered = append(filtered, tfr)
		}
	}

	// Write filtered TFRs
	outputPath := filepath.Join(outputDir, wx.TFRFilename)
	f, err := os.Create(outputPath)
	if err != nil {
		return err
	}

	if err := wx.SaveCompressedTFRs(filtered, f); err != nil {
		f.Close()
		return fmt.Errorf("failed to save TFR file: %w", err)
	}

	if err := f.Close(); err != nil {
		return err
	}

	fmt.Printf("Wrote TFR data: %d TFRs (from %d total) for %d ARTCCs\n", len(filtered), len(allTFRs), len(artccs))
	return nil
}

func processAtmos(ctx context.Context, bucket *storage.BucketHandle, facilities []string, startDate, endDate time.Time, outputDir string) error {
	packaged := make(map[string][]time.Time)
	var mu sync.Mutex

	eg, ctx := errgroup.WithContext(ctx)
	eg.SetLimit(16)
	for _, facilityID := range facilities {
		eg.Go(func() error {
			times, err := processFacilityAtmos(ctx, bucket, facilityID, startDate, endDate, outputDir)
			if err != nil {
				return err
			}
			if len(times) > 0 {
				mu.Lock()
				packaged[facilityID] = times
				mu.Unlock()
			}
			return nil
		})
	}

	if err := eg.Wait(); err != nil {
		return err
	}
	return writePackagedAtmosManifest(packaged, outputDir)
}

// processFacilityAtmos writes the facility's bundled atmospheric data from
// the series object that "wxingest atmosseries" rolled its hourly averaged
// profiles up into, and returns the timestamps it packaged.
func processFacilityAtmos(ctx context.Context, bucket *storage.BucketHandle, facilityID string, startDate, endDate time.Time, outputDir string) ([]time.Time, error) {
	seriesPath := wx.AtmosSeriesPath(facilityID)

	r, err := gcsNewReader(ctx, bucket, seriesPath)
	if errors.Is(err, storage.ErrObjectNotExist) {
		fmt.Printf("%s: no atmospheric data, skipping\n", facilityID)
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	zr, err := zstd.NewReader(r)
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("zstd decompress %s: %w", seriesPath, err)
	}

	var seriesSOA wx.AtmosByTimeSOA
	err = msgpack.NewDecoder(zr).Decode(&seriesSOA)
	zr.Close()
	r.Close()
	if err != nil {
		return nil, fmt.Errorf("msgpack decode %s: %w", seriesPath, err)
	}

	facilityAtmos := seriesSOA.ToAOS()
	maps.DeleteFunc(facilityAtmos.SampleStacks, func(t time.Time, _ *wx.AtmosSampleStack) bool {
		return t.Before(startDate) || t.After(endDate)
	})
	if len(facilityAtmos.SampleStacks) == 0 {
		fmt.Printf("%s: no atmospheric data in the requested date range, skipping\n", facilityID)
		return nil, nil
	}

	facilityAtmosSOA, err := facilityAtmos.ToSOA()
	if err != nil {
		return nil, err
	}

	outputPath := filepath.Join(outputDir, facilityID+".msgpack.zst")
	f, err := os.Create(outputPath)
	if err != nil {
		return nil, err
	}
	zw, err := zstd.NewWriter(f)
	if err != nil {
		return nil, err
	} else if err := msgpack.NewEncoder(zw).Encode(facilityAtmosSOA); err != nil {
		return nil, err
	} else if err := zw.Close(); err != nil {
		return nil, err
	} else if err := f.Close(); err != nil {
		return nil, err
	}

	times := slices.Collect(maps.Keys(facilityAtmos.SampleStacks))
	fmt.Printf("Wrote atmospheric data for %s: %d entries\n", facilityID, len(times))

	return times, nil
}

func writePackagedAtmosManifest(packaged map[string][]time.Time, outputDir string) error {
	manifest := wx.NewManifest()
	for facility, times := range packaged {
		if err := manifest.SetFacilityTimestamps(facility, times); err != nil {
			return fmt.Errorf("%s: set manifest timestamps: %w", facility, err)
		}
	}

	path := filepath.Join(outputDir, wx.ManifestFilename)
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := manifest.Save(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	fmt.Printf("Wrote atmosphere manifest: %s\n", path)
	return nil
}

// processPrecipManifest packages the precipitation manifest restricted to
// [startDate, endDate]. The GCS weather backend finds radar images through
// it, and the start-time picker requires radar coverage. It isn't filtered by
// the facility list: that list leaves out facilities whose atmospheric data
// is excluded, like HNL, but whose scenarios still show radar.
func processPrecipManifest(ctx context.Context, bucket *storage.BucketHandle, startDate, endDate time.Time, outputDir string) error {
	r, err := gcsNewReader(ctx, bucket, wx.ManifestPath("precip"))
	if err != nil {
		return err
	}
	defer r.Close()

	manifest, err := wx.LoadManifest(r)
	if err != nil {
		return err
	}

	filtered, _, err := manifest.Filter(func(t time.Time) bool {
		return !t.Before(startDate) && !t.After(endDate)
	})
	if err != nil {
		return err
	}

	path := filepath.Join(outputDir, wx.ManifestPath("precip"))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := filtered.Save(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	fmt.Printf("Wrote precipitation manifest for %d facilities: %s\n", filtered.Count(), path)
	return nil
}

// retry calls fn up to attempts times with exponential backoff starting at sleep.
// It stops early if ctx is cancelled.
func retry(ctx context.Context, attempts int, sleep time.Duration, fn func() error) error {
	var err error
	for range attempts {
		if err = fn(); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		fmt.Printf("retryable error (will retry in %s): %v\n", sleep, err)
		time.Sleep(sleep)
		sleep *= 2
	}
	return err
}
