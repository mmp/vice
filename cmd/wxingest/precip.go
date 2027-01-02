// cmd/wxingest/precip.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/gob"
	"errors"
	"fmt"
	"image/png"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"golang.org/x/sync/errgroup"
)

// maxConcurrentPrecipZips bounds how many scraped radar batch zips are held
// in memory at once, while individual images fan out across *nWorkers.
const maxConcurrentPrecipZips = 8

func ingestPrecip(sb StorageBackend, cutoff time.Time) error {
	if *manifestsOnly {
		return generatePrecipManifest(sb, cutoff)
	}

	eg, ctx := errgroup.WithContext(context.Background())

	ch := make(chan string)
	eg.Go(func() error {
		defer close(ch)
		return sb.ChanList(ctx, "scrape/WX/", ch)
	})

	var totalBytes, totalObjects, totalZips atomic.Int64
	var nErrors atomic.Int64
	imgSem := make(chan struct{}, max(*nWorkers, 1))
	zipWorkers := min(max(*nWorkers, 1), maxConcurrentPrecipZips)

	for range zipWorkers {
		eg.Go(func() error {
			for zipPath := range ch {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}

				if !shardOwns(zipPath) {
					continue
				}

				n, nobj, err := processPrecipBatch(sb, zipPath, imgSem)
				if err != nil {
					LogError("%s: %v", zipPath, err)
					nErrors.Add(1)
					continue
				}

				nb := totalBytes.Add(n)
				tot := totalObjects.Add(nobj)
				nz := totalZips.Add(1)
				if nz%50 == 0 {
					LogInfo("Processed %d WX batches (%d images, %s) so far", nz, tot, util.ByteCount(nb))
				}
			}
			return nil
		})
	}

	err := eg.Wait()
	LogInfo("Ingested %s of WX stored in %d objects from %d batches",
		util.ByteCount(totalBytes.Load()), totalObjects.Load(), totalZips.Load())
	if ne := nErrors.Load(); ne > 0 {
		LogError("%d batches had errors and were skipped; they remain in scrape/ for the next run", ne)
	}
	if err != nil {
		return err
	}

	if inCloudRunJob() {
		// Manifest generation is deferred to a single -manifests-only
		// execution after all of the job's tasks complete.
		return nil
	}

	return generatePrecipManifest(sb, cutoff)
}

func processPrecipBatch(sb StorageBackend, zipPath string, imgSem chan struct{}) (int64, int64, error) {
	if !strings.HasSuffix(zipPath, ".zip") {
		return 0, 0, fmt.Errorf("unexpected non-zip object in scrape/WX/")
	}

	rawZip, err := readWithRetry(sb, zipPath)
	if err != nil {
		return 0, 0, err
	}

	zr, err := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
	if err != nil {
		return 0, 0, fmt.Errorf("open zip: %w", err)
	}

	var totalBytes, totalObjects atomic.Int64
	var storeMu sync.Mutex
	var storeErr error

	var wg sync.WaitGroup
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		wg.Go(func() {
			imgSem <- struct{}{}
			defer func() { <-imgSem }()

			facilityID, t, wxp, err := decodePrecipEntry(f)
			if err != nil {
				// Log and archive unreadable entries with the rest of the batch,
				// matching METAR's handling so one bad image does not pin the zip.
				LogError("%s (%s): %v", zipPath, f.Name, err)
				return
			}

			objpath := wx.BuildObjectPath("precip", facilityID, t)
			n, err := sb.StoreObject(objpath, wxp)
			if err != nil {
				LogError("%s (%s -> %s): store failed: %v", zipPath, f.Name, objpath, err)
				storeMu.Lock()
				storeErr = errors.Join(storeErr, err)
				storeMu.Unlock()
				return
			}

			totalBytes.Add(n)
			totalObjects.Add(1)
		})
	}
	wg.Wait()

	if storeErr != nil {
		return totalBytes.Load(), totalObjects.Load(), fmt.Errorf("one or more precip stores failed: %w", storeErr)
	}

	// Archive only once all decodable images in the batch are stored.
	archivePath := path.Join("archive/radar", strings.TrimPrefix(zipPath, "scrape/WX/"))
	if err := sb.Copy(archivePath, zipPath); err != nil {
		return totalBytes.Load(), totalObjects.Load(), err
	}
	if err := sb.Delete(zipPath); err != nil {
		return totalBytes.Load(), totalObjects.Load(), err
	}

	return totalBytes.Load(), totalObjects.Load(), nil
}

func decodePrecipEntry(f *zip.File) (string, time.Time, wx.Precip, error) {
	facilityID, base, ok := strings.Cut(f.Name, "/")
	if !ok || facilityID == "" || strings.Contains(base, "/") {
		return "", time.Time{}, wx.Precip{}, fmt.Errorf("unexpected entry name %q", f.Name)
	}

	t, err := time.Parse(time.RFC3339, strings.TrimSuffix(base, ".gob"))
	if err != nil {
		return "", time.Time{}, wx.Precip{}, err
	}
	t = t.UTC()

	rc, err := f.Open()
	if err != nil {
		return "", time.Time{}, wx.Precip{}, err
	}
	scraped, err := io.ReadAll(rc)
	rc.Close()
	if err != nil {
		return "", time.Time{}, wx.Precip{}, err
	}

	type WXScraped struct {
		PNG        []byte
		Resolution int
		Latitude   float32
		Longitude  float32
		Source     string
		NX, NY     int
		Bounds     math.Extent2D
	}
	var wxs WXScraped
	if err := gob.NewDecoder(bytes.NewReader(scraped)).Decode(&wxs); err != nil {
		return "", time.Time{}, wx.Precip{}, err
	}

	img, err := png.Decode(bytes.NewReader(wxs.PNG))
	if err != nil {
		return "", time.Time{}, wx.Precip{}, err
	}

	wxp := wx.Precip{
		DBZ:        util.DeltaEncode(wx.RadarImageToDBZ(img, wx.PrecipSource(wxs.Source))),
		Resolution: wxs.Resolution,
		Latitude:   wxs.Latitude,
		Longitude:  wxs.Longitude,
		NX:         wxs.NX,
		NY:         wxs.NY,
		Bounds:     wxs.Bounds,
	}
	return facilityID, t, wxp, nil
}

// generatePrecipManifest rebuilds the precip manifest from a listing of the
// precip objects at or after cutoff. The manifest is what makes the data
// reachable--it bounds the hours atmos ingests and the client looks up radar
// images through it--so an incremental update that missed a facility or a
// month would silently strand objects that are sitting in the bucket. A full
// listing is a few cents of Class A operations, which is cheap enough to not
// have to reason about what changed. Listing per facility rather than under
// precip/ alone both fans out and lets GCS skip pre-cutoff objects via
// StartOffset.
func generatePrecipManifest(sb StorageBackend, cutoff time.Time) error {
	LogInfo("Generating precip manifest")

	facilities := slices.Concat(slices.Sorted(maps.Keys(db.DB.TRACONs)), slices.Sorted(maps.Keys(db.DB.ARTCCs)))

	timestamps := make(map[string][]time.Time)
	var mu sync.Mutex

	var eg errgroup.Group
	eg.SetLimit(16)
	for _, facilityID := range facilities {
		eg.Go(func() error {
			prefix := "precip/" + facilityID + "/"
			paths, err := listFrom(sb, prefix, cutoff)
			if err != nil {
				return fmt.Errorf("failed to list %s: %w", prefix, err)
			}

			var times []time.Time
			for path := range paths {
				_, ts, err := wx.ParseWeatherObjectPath(strings.TrimPrefix(path, "precip/"))
				if err != nil {
					LogError("%s: %v", path, err)
					continue
				}
				tm := time.Unix(ts, 0).UTC()
				if !cutoff.IsZero() && tm.Before(cutoff) {
					continue
				}
				times = append(times, tm)
			}

			if len(times) == 0 {
				return nil
			}

			mu.Lock()
			defer mu.Unlock()
			timestamps[facilityID] = times
			return nil
		})
	}

	if err := eg.Wait(); err != nil {
		return err
	}

	manifest, err := wx.MakeManifestFromMap(timestamps)
	if err != nil {
		return err
	}

	LogInfo("Found %d precip objects across %d facilities", manifest.TotalEntries(), len(timestamps))

	return storeManifest(sb, manifest, wx.ManifestPath("precip"), "precip-manifest.msgpack.zst")
}
