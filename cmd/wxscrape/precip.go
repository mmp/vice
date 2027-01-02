// cmd/wxscrape/precip.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sync"
	"time"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
)

const (
	// precipRefetch is how often each facility's radar image is refetched;
	// a facility with no returns waits six of those instead of one.
	precipRefetch = 5 * time.Minute
	// precipBatchInterval is how often scraped radar images are zipped and
	// uploaded as a single object.
	precipBatchInterval = 5 * time.Minute
	// precipOverdue covers the quiet cycle, a full retry budget, and one
	// batch interval before markFetched runs.
	precipOverdue = 55 * time.Minute

	// precipMaxUnsentBytes caps memory held by failed batches waiting to
	// upload, keeping wxscrape within the e2-small's RAM alongside swimscrape.
	precipMaxUnsentBytes = 128 << 20

	// precipShutdownTimeout bounds how long SIGTERM waits for pending batches
	// to finish uploading.
	precipShutdownTimeout = 60 * time.Second
)

type precipUploadFunc func(ctx context.Context, objPath string, b []byte) error

type precipEntry struct {
	facility string
	name     string
	when     time.Time
	raw      []byte
}

type precipBatch struct {
	path       string
	zipBytes   []byte
	facilities []string
	count      int
}

// precipBatcher accumulates scraped radar gobs and uploads them every
// interval as an uncompressed zip under scrape/WX/<start>.zip.
type precipBatcher struct {
	cat            *category
	upload         precipUploadFunc
	interval       time.Duration
	maxUnsentBytes int
	initialBackoff time.Duration
	maxBackoff     time.Duration
	shutdownWait   time.Duration

	mu             sync.Mutex
	stopped        bool
	currentStart   time.Time
	lastBatchStart time.Time
	current        []precipEntry
	unsent         []precipBatch
	unsentBytes    int

	notify     chan struct{}
	stopping   chan struct{}
	uploadCtx  context.Context
	cancelUp   context.CancelFunc
	flusherWG  sync.WaitGroup
	uploaderWG sync.WaitGroup
}

func startPrecipBatcher(cat *category, upload precipUploadFunc, interval time.Duration, maxUnsentBytes int) *precipBatcher {
	uploadCtx, cancelUp := context.WithCancel(context.Background())
	b := &precipBatcher{
		cat:            cat,
		upload:         upload,
		interval:       interval,
		maxUnsentBytes: maxUnsentBytes,
		initialBackoff: 2 * time.Second,
		maxBackoff:     30 * time.Second,
		shutdownWait:   precipShutdownTimeout,
		notify:         make(chan struct{}, 1),
		stopping:       make(chan struct{}),
		uploadCtx:      uploadCtx,
		cancelUp:       cancelUp,
	}
	b.flusherWG.Go(b.flushLoop)
	b.uploaderWG.Go(b.uploadLoop)
	return b
}

func (b *precipBatcher) add(facility string, when time.Time, raw []byte) {
	when = when.UTC()
	entry := precipEntry{
		facility: facility,
		name:     path.Join(facility, when.Format(time.RFC3339)+".gob"),
		when:     when,
		raw:      raw,
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopped {
		return
	}
	if len(b.current) == 0 {
		b.currentStart = when
	}
	b.current = append(b.current, entry)
}

func (b *precipBatcher) flushLoop() {
	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			b.flush()
		case <-b.stopping:
			b.flush()
			return
		}
	}
}

func (b *precipBatcher) flush() {
	b.mu.Lock()
	entries := b.current
	start := b.currentStart
	b.current = nil
	b.currentStart = time.Time{}
	if len(entries) == 0 {
		b.mu.Unlock()
		return
	}

	// Ensure distinct object names even if a flush and shutdown occur in the
	// same second; DoesNotExist treats a duplicate name as already uploaded.
	start = start.UTC().Truncate(time.Second)
	if !b.lastBatchStart.IsZero() && !start.After(b.lastBatchStart) {
		start = b.lastBatchStart.Add(time.Second)
	}
	b.lastBatchStart = start
	b.mu.Unlock()

	zipBytes, err := encodePrecipZip(entries)
	if err != nil {
		b.cat.recordFailure("precip batch zip failed: %v", err)
		return
	}

	facSet := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		facSet[e.facility] = struct{}{}
	}

	batch := precipBatch{
		path:       path.Join("scrape", "WX", start.Format(time.RFC3339)+".zip"),
		zipBytes:   zipBytes,
		facilities: slices.Sorted(maps.Keys(facSet)),
		count:      len(entries),
	}

	b.mu.Lock()
	b.unsent = append(b.unsent, batch)
	b.unsentBytes += len(batch.zipBytes)
	for b.unsentBytes > b.maxUnsentBytes && len(b.unsent) > 1 {
		dropped := b.unsent[0]
		b.unsent = b.unsent[1:]
		b.unsentBytes -= len(dropped.zipBytes)
		b.cat.recordFailure("precip unsent queue exceeded %s; dropped %s (%d images, %s)",
			util.ByteCount(int64(b.maxUnsentBytes)), dropped.path, dropped.count, util.ByteCount(int64(len(dropped.zipBytes))))
	}
	b.mu.Unlock()

	select {
	case b.notify <- struct{}{}:
	default:
	}
}

func (b *precipBatcher) nextUnsent() (precipBatch, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.unsent) == 0 {
		return precipBatch{}, false
	}
	batch := b.unsent[0]
	b.unsent = b.unsent[1:]
	b.unsentBytes -= len(batch.zipBytes)
	return batch, true
}

func (b *precipBatcher) uploadLoop() {
	for {
		batch, ok := b.nextUnsent()
		if !ok {
			select {
			case <-b.notify:
				continue
			case <-b.stopping:
				// Wait for flushLoop to enqueue the final partial batch before draining.
				b.flusherWG.Wait()
				for {
					batch, ok = b.nextUnsent()
					if !ok {
						return
					}
					if err := b.uploadWithRetry(batch); err != nil {
						b.cat.recordFailure("%s: upload failed on shutdown: %v", batch.path, err)
						return
					}
				}
			}
		}

		if err := b.uploadWithRetry(batch); err != nil {
			b.cat.recordFailure("%s: upload failed: %v", batch.path, err)
			return
		}
	}
}

func (b *precipBatcher) uploadWithRetry(batch precipBatch) error {
	for backoff := b.initialBackoff; ; backoff = min(2*backoff, b.maxBackoff) {
		err := b.upload(b.uploadCtx, batch.path, batch.zipBytes)
		if err == nil {
			LogInfo("Uploaded precip batch %s (%d images, %s)", batch.path, batch.count, util.ByteCount(int64(len(batch.zipBytes))))
			b.cat.recordUpload(batch.path)
			for _, fac := range batch.facilities {
				b.cat.markFetched(fac)
			}
			return nil
		}
		LogError("%s: %v", batch.path, err)
		select {
		case <-time.After(backoff):
		case <-b.uploadCtx.Done():
			return err
		}
	}
}

// stop flushes any buffered radar images and waits for pending uploads to
// finish, bounded by shutdownWait.
func (b *precipBatcher) stop() {
	b.mu.Lock()
	if b.stopped {
		b.mu.Unlock()
		return
	}
	b.stopped = true
	b.mu.Unlock()

	timer := time.AfterFunc(b.shutdownWait, b.cancelUp)
	defer timer.Stop()

	close(b.stopping)
	b.flusherWG.Wait()
	b.uploaderWG.Wait()
	b.cancelUp()
}

func encodePrecipZip(entries []precipEntry) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{
			Name:     e.name,
			Method:   zip.Store,
			Modified: e.when,
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(e.raw); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func uploadPrecipToGCS(bucket *storage.BucketHandle) precipUploadFunc {
	return func(ctx context.Context, objPath string, b []byte) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		w := bucket.Object(objPath).If(storage.Conditions{DoesNotExist: true}).NewWriter(ctx)
		w.ChunkSize = 0
		_, err := w.Write(b)
		if err = errors.Join(err, w.Close()); err == nil {
			return nil
		}
		// An earlier try can have saved the batch even though it returned an error.
		var apiErr *googleapi.Error
		if errors.As(err, &apiErr) && apiErr.Code == http.StatusPreconditionFailed {
			return nil
		}
		return err
	}
}

func fetchPRECIP(ctx context.Context, bucket *storage.BucketHandle, h *health) *precipBatcher {
	db.InitDB()

	// A facility that doesn't resolve is left out entirely rather than
	// registered and never fetched, which would pin the category to STALE.
	facs := make(map[string]db.Facility)
	addFacility := func(id string) {
		if fac, ok := db.DB.LookupFacility(id); !ok {
			LogError("%s: unable to find facility info", id)
		} else {
			facs[id] = fac
		}
	}
	for tracon := range db.DB.TRACONs {
		addFacility(tracon)
	}
	for artcc := range db.DB.ARTCCs {
		addFacility(artcc)
	}

	ids := slices.Sorted(maps.Keys(facs))
	c := h.add("precip", precipOverdue, ids)
	batcher := startPrecipBatcher(c, uploadPrecipToGCS(bucket), precipBatchInterval, precipMaxUnsentBytes)
	for _, id := range ids {
		go fetchFacilityPrecip(ctx, batcher, id, facs[id], c)
	}
	return batcher
}

// calcResolution returns the image resolution to fetch for a given facility.
// TRACONs use 4*radius (0.5nm/pixel), ARTCCs use 2*radius capped at 2048
// (~1nm/pixel). Only used for facilities without an entry in
// nexradCoverage.
func calcResolution(facilityID string, radius float32) int {
	if _, isARTCC := db.DB.ARTCCs[facilityID]; isARTCC {
		return min(int(2*radius), 2048)
	}
	return int(4 * radius)
}

var nexradCoverage = map[string]struct {
	TopLat, TopLon float32 // degrees; anchor of pixel (0, 0)
	Width, Height  int     // NM (and pixels, at 1 NM/px)
}{
	"ZAB": {44, -121, 1412, 1140},
	"ZAU": {50, -101, 1191, 960},
	"ZBW": {54, -83, 1105, 1260},
	"ZDC": {46, -88, 1068, 1140},
	"ZDV": {51, -119, 1466, 1320},
	"ZFW": {42, -110, 1368, 1080},
	"ZHN": {31, -167, 1056, 1140},
	"ZHU": {38, -109, 2221, 1200},
	"ZID": {47, -96, 1141, 1020},
	"ZJX": {41, -94, 1343, 1200},
	"ZKC": {46, -110, 1466, 1020},
	"ZLA": {44, -131, 1423, 1200},
	"ZLC": {52, -123, 1388, 1080},
	"ZMA": {36, -92, 2132, 1620},
	"ZME": {43, -103, 1357, 1080},
	"ZMP": {55, -111, 1852, 1320},
	"ZNY": {48, -84, 1507, 1320},
	"ZOA": {47, -134, 1322, 1140},
	"ZOB": {50, -93, 1105, 1020},
	"ZSE": {54, -136, 1487, 1200},
	"ZTL": {43, -96, 1303, 1080},
}

// fetchGeometry returns the pixel dimensions and geographic bounds to fetch
// for a facility: the nexradCoverage rectangle at ERAM's 1 NM/pixel for
// ARTCCs, else a square around the facility center (0.5 NM/pixel for
// TRACONs).
func fetchGeometry(facilityID string, fac db.Facility) (wpx, hpx int, bbox math.Extent2D) {
	if cov, ok := nexradCoverage[facilityID]; ok {
		bottomLat := cov.TopLat - float32(cov.Height)/60
		eastLon := cov.TopLon + float32(cov.Width)/(60*math.Cos(math.Radians(bottomLat)))
		bbox = math.Extent2D{
			P0: [2]float32{cov.TopLon, bottomLat},
			P1: [2]float32{eastLon, cov.TopLat},
		}
		return cov.Width, cov.Height, bbox
	}

	res := calcResolution(facilityID, fac.Radius)
	return res, res, math.BoundLatLongCircle(fac.Center(), fac.Radius)
}

// fetchFacilityPrecip runs asynchronously in a goroutine and fetches radar
// images for a single facility (TRACON or ARTCC), handing them to batcher.
func fetchFacilityPrecip(ctx context.Context, batcher *precipBatcher, facilityID string,
	fac db.Facility, c *category) {
	// Spread out the requests temporally
	select {
	case <-time.After(time.Duration(rand.IntN(200)) * time.Second):
	case <-ctx.Done():
		return
	}

	ticker := time.NewTicker(precipRefetch)
	defer ticker.Stop()

	wpx, hpx, bbox := fetchGeometry(facilityID, fac)
	center := bbox.Center()

	area := wx.FacilityRegion(facilityID)

	// The weather radar image comes via a WMS GetMap request to the Iowa
	// Environmental Mesonet's NEXRAD n0q (0.5 dBZ resolution base
	// reflectivity) composites; this is the same source that backs NOAA's
	// radar map at https://www.ncei.noaa.gov/maps/radar/. No-data pixels
	// are returned fully transparent.
	//
	// Relevant background:
	// https://mesonet.agron.iastate.edu/ogc/
	// https://mesonet.agron.iastate.edu/cgi-bin/wms/nexrad/n0q.cgi?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities
	layer := map[string]string{
		"conus":  "nexrad-n0q-900913-conus",
		"alaska": "nexrad-n0q-900913-ak",
		"hawaii": "nexrad-n0q-900913-hi",
	}[area]
	params := url.Values{}
	params.Add("SERVICE", "WMS")
	params.Add("VERSION", "1.1.1")
	params.Add("REQUEST", "GetMap")
	params.Add("FORMAT", "image/png")
	params.Add("TRANSPARENT", "true")
	params.Add("STYLES", "")
	params.Add("SRS", "EPSG:4326")
	params.Add("WIDTH", fmt.Sprintf("%d", wpx))
	params.Add("HEIGHT", fmt.Sprintf("%d", hpx))
	params.Add("LAYERS", layer)
	params.Add("BBOX", fmt.Sprintf("%f,%f,%f,%f", bbox.P0[0], bbox.P0[1], bbox.P1[0], bbox.P1[1]))

	url := "https://mesonet.agron.iastate.edu/cgi-bin/wms/nexrad/n0q.cgi?" + params.Encode()

	waitTicks := func(n int) bool {
		for range n {
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return false
			}
		}
		return true
	}

	for {
		var havePrecip bool

		tryFetch := func() Status {
			if ctx.Err() != nil {
				return StatusNoData
			}
			resp, err := httpClient.Get(url)
			if err != nil {
				LogError("%s: %s: %v", facilityID, url, err)
				return StatusTransientFailure
			}
			defer resp.Body.Close()

			b, err := io.ReadAll(resp.Body)
			if err != nil {
				LogError("%s: %s: %v", facilityID, url, err)
				return StatusTransientFailure
			}

			var status Status
			havePrecip, status = func() (bool, Status) {
				// Decode and see if there's anything there: no-data
				// pixels are fully transparent, so any pixel with
				// nonzero alpha is a radar return.
				img, err := png.Decode(bytes.NewReader(b))
				if err != nil {
					LogError("%s: %s: %v", facilityID, url, err)
					return false, StatusTransientFailure
				}

				if nimg, ok := img.(*image.NRGBA); !ok {
					// This path is much slower but we'll keep it
					// around for robustness in case the image format
					// somehow changes.
					LogError("%s: %s: PNG is not an *image.NRGBA", facilityID, url)
					bounds := img.Bounds()
					for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
						for x := bounds.Min.X; x < bounds.Max.X; x++ {
							if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
								return true, StatusSuccess
							}
						}
					}
					return false, StatusSuccess
				} else {
					bounds := nimg.Rect
					stride := nimg.Stride
					pix := nimg.Pix
					for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
						for x := bounds.Min.X; x < bounds.Max.X; x++ {
							offset := (y-bounds.Min.Y)*stride + (x-bounds.Min.X)*4
							if pix[offset+3] != 0 {
								return true, StatusSuccess
							}
						}
					}
					return false, StatusSuccess
				}
			}()
			if status != StatusSuccess {
				return status
			}

			type WX struct {
				PNG        []byte
				Resolution int
				Latitude   float32
				Longitude  float32
				Source     string
				// Pixel dimensions of PNG and the geographic bounds of
				// the fetch; wxingest carries these through so displays
				// don't have to reconstruct the extent.
				NX, NY int
				Bounds math.Extent2D
			}
			blob := WX{
				PNG:        b,
				Resolution: wpx,
				Latitude:   center[1],
				Longitude:  center[0],
				Source:     string(wx.PrecipSourceIEMN0Q),
				NX:         wpx,
				NY:         hpx,
				Bounds:     bbox,
			}

			var gobBuf bytes.Buffer
			if err := gob.NewEncoder(&gobBuf).Encode(blob); err != nil {
				LogError("%s: encode gob: %v", facilityID, err)
				return StatusTransientFailure
			}

			batcher.add(facilityID, time.Now().UTC(), gobBuf.Bytes())
			return StatusSuccess
		}

		if doWithBackoff(tryFetch) {
			if ctx.Err() != nil {
				return
			}
			LogInfo("Got precip for %s have precip %v", facilityID, havePrecip)

			ticks := 1
			if !havePrecip {
				// No weather; sleep for 30 minutes rather than 5
				ticks = 6
			}
			if !waitTicks(ticks) {
				return
			}
		} else {
			c.recordFailure("%s: unable to fetch precip", facilityID)
			if !waitTicks(1) {
				return
			}
		}
	}
}
