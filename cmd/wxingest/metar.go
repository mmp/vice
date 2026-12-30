// cmd/wxingest/metar.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"cloud.google.com/go/storage"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"golang.org/x/sync/errgroup"
)

// metarBatchBytes is about how much scraped METAR ingest reads before it
// merges it into the months; it keeps ingest's memory from growing with the
// backlog in scrape/metar.
const metarBatchBytes = 512 << 20

// ingestMETAR merges the scraped METAR into the monthly METAR objects, one
// batch of scraped objects at a time. An object that arrives while ingest
// runs is left for the next run.
//
// Nothing is deleted until what replaces it is stored, so a run that stops
// partway loses nothing. A batch's objects are zipped into archive/metar as
// they are read. Then the months are stored, then the manifest, and only then
// are the objects deleted; the next run merges a batch that stopped short
// again. If there is no manifest, the months are built from archive/metar
// first, and the manifest is stored only once that is done, so a rebuild that
// stops short is started over. Deleting the manifest thus rebuilds the months.
func ingestMETAR(sb StorageBackend, cutoff time.Time) error {
	if taskCount > 1 {
		return errors.New("METAR ingest must run as a single task")
	}

	if *manifestsOnly {
		return rebuildMETARManifest(sb, cutoff)
	}

	manifest, err := readMETARManifest(sb)
	if err != nil {
		return err
	}
	var pruned bool
	if manifest == nil {
		LogInfo("No METAR manifest; building the monthly METAR objects from archive/metar")
		manifest = wx.NewManifest()
		if err := rebuildMETARFromArchive(sb, manifest, cutoff); err != nil {
			return err
		}
		if err := storeMETARManifest(sb, manifest); err != nil {
			return err
		}
	} else if !cutoff.IsZero() {
		manifest, pruned, err = manifest.Filter(func(t time.Time) bool { return !t.Before(cutoff) })
		if err != nil {
			return err
		}
	}

	if err := foldRenamedStations(sb, manifest, cutoff); err != nil {
		return err
	}

	scraped, err := sb.List("scrape/metar/")
	if err != nil {
		return err
	}
	batches := batchScrapedMETAR(scraped)
	LogInfo("Ingesting %d scraped METAR objects in %d batches", len(scraped), len(batches))

	runStart := time.Now().UTC()
	for i, batch := range batches {
		archivePath := fmt.Sprintf("archive/metar/%s-%03d.zip", runStart.Format(time.RFC3339), i)
		if err := ingestMETARBatch(sb, manifest, batch, archivePath, cutoff); err != nil {
			return err
		}
		LogInfo("Ingested METAR batch %d of %d", i+1, len(batches))
	}
	if len(batches) == 0 && pruned {
		if err := storeMETARManifest(sb, manifest); err != nil {
			return err
		}
	}
	return nil
}

// readMETARManifest returns the METAR manifest, or nil if there is none.
func readMETARManifest(sb StorageBackend) (*wx.Manifest, error) {
	p := wx.ManifestPath("metar")
	var raw wx.RawManifest
	if err := sb.ReadObject(p, &raw); errors.Is(err, storage.ErrObjectNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return wx.MakeManifest(raw), nil
}

func storeMETARManifest(sb StorageBackend, manifest *wx.Manifest) error {
	return storeManifest(sb, manifest, wx.ManifestPath("metar"), "metar-manifest.msgpack.zst")
}

// listMETARMonths returns the paths of the monthly METAR objects.
func listMETARMonths(sb StorageBackend) ([]string, error) {
	objects, err := sb.List("metar/")
	if err != nil {
		return nil, err
	}
	var months []string
	for p := range objects {
		if name, ok := strings.CutSuffix(path.Base(p), ".msgpack"); ok {
			if _, err := time.Parse("2006-01", name); err == nil {
				months = append(months, p)
			}
		}
	}
	slices.Sort(months)
	return months, nil
}

// batchScrapedMETAR splits the scraped objects into batches of about
// metarBatchBytes, in the order of the times in their names, so that a batch's
// reports fall in few months.
func batchScrapedMETAR(scraped map[string]int64) [][]string {
	// The objects are scrape/metar/<ICAO>/<time>.txt.
	when := func(p string) time.Time {
		t, _ := time.Parse(time.RFC3339, strings.TrimSuffix(path.Base(p), ".txt"))
		return t
	}
	paths := util.SortedMapKeys(scraped)
	slices.SortStableFunc(paths, func(a, b string) int { return when(a).Compare(when(b)) })

	var batches [][]string
	var batch []string
	var size int64
	for _, p := range paths {
		batch = append(batch, p)
		size += scraped[p]
		if size >= metarBatchBytes {
			batches = append(batches, batch)
			batch, size = nil, 0
		}
	}
	if len(batch) > 0 {
		batches = append(batches, batch)
	}
	return batches
}

// ingestMETARBatch reads the scraped objects, zipping them into archivePath
// as it goes, merges their reports into the months, stores the manifest, and
// deletes the objects. An object that can't be decoded is archived and
// deleted with the rest, so that it isn't read again on every run; one that
// can't be read is left.
func ingestMETARBatch(sb StorageBackend, manifest *wx.Manifest, paths []string, archivePath string, cutoff time.Time) error {
	type scrapedObject struct {
		path string
		b    []byte
	}
	objectsCh := make(chan scrapedObject)

	// The zip is written as the objects are read, rather than holding all of
	// them until the end.
	pr, pw := io.Pipe()
	zipDone := make(chan error, 1)
	go func() {
		zw := zip.NewWriter(pw)
		var err error
		for obj := range objectsCh {
			if err != nil {
				continue // drain
			}
			var w io.Writer
			if w, err = zw.Create(obj.path); err == nil {
				_, err = w.Write(obj.b)
			}
		}
		if err == nil {
			err = zw.Close()
		}
		pw.CloseWithError(err)
		zipDone <- err
	}()
	storeDone := make(chan error, 1)
	go func() {
		_, err := sb.Store(archivePath, pr)
		pr.CloseWithError(err)
		storeDone <- err
	}()

	records := make(metarByMonth)
	var archived []string
	var mu sync.Mutex // protects records and archived
	var eg errgroup.Group
	eg.SetLimit(*nWorkers)
	for _, p := range paths {
		eg.Go(func() error {
			b, err := readWithRetry(sb, p)
			if err != nil {
				LogError("%s: read: %v", p, err)
				return nil
			}
			recs, err := decodeScrapedMETAR(b)
			if err != nil {
				LogError("%s: %v", p, err)
			}
			objectsCh <- scrapedObject{path: p, b: b}

			mu.Lock()
			defer mu.Unlock()
			archived = append(archived, p)
			records.add(recs)
			return nil
		})
	}
	eg.Wait()
	close(objectsCh)
	if err := errors.Join(<-zipDone, <-storeDone); err != nil {
		return fmt.Errorf("%s: %w", archivePath, err)
	}

	if err := mergeMETARRecords(sb, manifest, records, cutoff, false); err != nil {
		return err
	}
	if err := storeMETARManifest(sb, manifest); err != nil {
		return err
	}

	// Only now that the reports are safely in the months and the manifest.
	eg = errgroup.Group{}
	eg.SetLimit(*nWorkers)
	for _, p := range archived {
		eg.Go(func() error {
			if err := sb.Delete(p); err != nil {
				LogError("%s: %v", p, err)
			}
			return nil
		})
	}
	eg.Wait()
	LogInfo("Archived %d scraped METAR objects to %s", len(archived), archivePath)
	return nil
}

// rebuildMETARFromArchive builds the monthly METAR objects from the zipped
// scraped objects in archive/metar, one zip at a time.
func rebuildMETARFromArchive(sb StorageBackend, manifest *wx.Manifest, cutoff time.Time) error {
	zips, err := sb.List("archive/metar/")
	if err != nil {
		return err
	}
	var archiveCutoff time.Time
	if !cutoff.IsZero() {
		// Keep a day of margin before the start of cutoff's month so a zip
		// archived just before month end whose routine reports round to 0000Z
		// of the new month is never skipped.
		c := cutoff.UTC()
		archiveCutoff = time.Date(c.Year(), c.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	}
	for _, zp := range util.SortedMapKeys(zips) {
		if !strings.HasSuffix(zp, ".zip") {
			continue
		}
		if !archiveCutoff.IsZero() {
			if t, ok := parseMETARArchiveZipTime(zp); ok && t.Before(archiveCutoff) {
				continue
			}
		}
		b, err := readWithRetry(sb, zp)
		if err != nil {
			return fmt.Errorf("%s: %w", zp, err)
		}
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return fmt.Errorf("%s: %w", zp, err)
		}

		// A zip may hold more than a batch's worth.
		records := make(metarByMonth)
		var size uint64
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			if size += f.UncompressedSize64; size >= metarBatchBytes {
				if err := mergeMETARRecords(sb, manifest, records, cutoff, true); err != nil {
					return err
				}
				records, size = make(metarByMonth), f.UncompressedSize64
			}
			r, err := f.Open()
			if err != nil {
				return fmt.Errorf("%s: %s: %w", zp, f.Name, err)
			}
			eb, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				return fmt.Errorf("%s: %s: %w", zp, f.Name, err)
			}
			recs, err := decodeScrapedMETAR(eb)
			if err != nil {
				LogError("%s: %s: %v", zp, f.Name, err)
			}
			records.add(recs)
		}

		if err := mergeMETARRecords(sb, manifest, records, cutoff, true); err != nil {
			return err
		}
		LogInfo("%s: merged", zp)
	}
	return nil
}

// parseMETARArchiveZipTime parses the timestamp from an archive/metar zip path
// such as "archive/metar/2026-08-02T00:00:00Z-000.zip" or "...Z.zip".
func parseMETARArchiveZipTime(zp string) (time.Time, bool) {
	base := strings.TrimSuffix(path.Base(zp), ".zip")
	if t, err := time.Parse(time.RFC3339, base); err == nil {
		return t.UTC(), true
	}
	if len(base) > 4 && base[len(base)-4] == '-' {
		if t, err := time.Parse(time.RFC3339, base[:len(base)-4]); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// monthOverlapsCutoff reports whether the monthly METAR file at p contains
// any time at or after cutoff.
func monthOverlapsCutoff(p string, cutoff time.Time) bool {
	if cutoff.IsZero() {
		return true
	}
	name, ok := strings.CutSuffix(path.Base(p), ".msgpack")
	if !ok {
		return true
	}
	t, err := time.Parse("2006-01", name)
	if err != nil {
		return true
	}
	return t.AddDate(0, 1, 0).After(cutoff)
}

func filterTimesSince(times []time.Time, cutoff time.Time) []time.Time {
	if cutoff.IsZero() {
		return times
	}
	return util.FilterSlice(times, func(t time.Time) bool { return !t.Before(cutoff) })
}

// scrapedMETAR is as much of a report from the AWC's data API as ingest keeps.
type scrapedMETAR struct {
	ICAO       string `json:"icaoId"`
	Raw        string `json:"rawOb"`
	ReportTime string `json:"reportTime"`
}

// decodeScrapedMETAR returns the reports in a scraped object, keyed by
// station. A station the FAA has re-identified is given its current
// identifier, in its reports' text as well. The reports that it can read are
// returned along with any error.
func decodeScrapedMETAR(b []byte) (map[string][]wx.METARRecord, error) {
	var scraped []scrapedMETAR
	if err := json.Unmarshal(b, &scraped); err != nil {
		return nil, err
	}

	var errs []error
	records := make(map[string][]wx.METARRecord)
	for _, s := range scraped {
		t, err := time.Parse(time.DateTime, s.ReportTime)
		if err != nil {
			t, err = time.Parse("2006-01-02T15:04:05.999Z", s.ReportTime)
		}
		if err != nil || s.ICAO == "" {
			errs = append(errs, fmt.Errorf("%s %q: unreadable report", s.ICAO, s.ReportTime))
			continue
		}

		// The month format can't hold these, and they mean nothing anyway.
		raw := strings.Map(func(r rune) rune { return util.Select(r == '\n' || r == '\r' || r == 0, ' ', r) }, s.Raw)
		st := s.ICAO
		if cur := string(db.CurrentAirportId(av.ICAOAirportCode(st))); cur != st {
			raw = strings.ReplaceAll(raw, st, cur)
			st = cur
		}
		records[st] = append(records[st], wx.METARRecord{Time: t.UTC(), Raw: raw})
	}
	return records, errors.Join(errs...)
}

// metarByMonth holds records by the path of the month they fall in, then
// by station.
type metarByMonth map[string]map[string][]wx.METARRecord

// add adds records, given by station.
func (b metarByMonth) add(records map[string][]wx.METARRecord) {
	for st, rs := range records {
		for _, r := range rs {
			p := wx.METARMonthPath(r.Time)
			if b[p] == nil {
				b[p] = make(map[string][]wx.METARRecord)
			}
			b[p][st] = append(b[p][st], r)
		}
	}
}

// mergeMETARRecords merges the records into their months, stores those
// months, and adds the times of the merged stations' reports in them since
// cutoff to the manifest. When skipOldMonths is true (used when rebuilding
// from archive/metar), months that end at or before cutoff are skipped; live
// scraped batches still store their months before deleting the scraped
// objects so a later run with an earlier -since does not miss them.
func mergeMETARRecords(sb StorageBackend, manifest *wx.Manifest, byMonth metarByMonth, cutoff time.Time, skipOldMonths bool) error {
	for _, p := range util.SortedMapKeys(byMonth) {
		if skipOldMonths && !monthOverlapsCutoff(p, cutoff) {
			continue
		}
		added := make(map[string][]time.Time)
		var mu sync.Mutex // protects added
		month, err := readMETARMonth(sb, p)
		if err != nil {
			return err
		}

		var eg errgroup.Group
		eg.SetLimit(*nWorkers)
		for st, rs := range byMonth[p] {
			eg.Go(func() error {
				existing, err := month.Records(st)
				if err != nil {
					return fmt.Errorf("%s %s: %w", p, st, err)
				}
				merged := mergeMETAR(existing, rs)
				if err := month.SetRecords(st, merged); err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}

				if ts := filterTimesSince(metarTimes(merged), cutoff); len(ts) > 0 {
					mu.Lock()
					added[st] = ts
					mu.Unlock()
				}
				return nil
			})
		}
		if err := eg.Wait(); err != nil {
			return err
		}

		if err := storeMETARMonth(sb, p, month); err != nil {
			return err
		}
		for st, ts := range added {
			if err := addMETARTimes(manifest, st, ts); err != nil {
				return err
			}
		}
	}
	return nil
}

func metarTimes(rs []wx.METARRecord) []time.Time {
	return util.MapSlice(rs, func(r wx.METARRecord) time.Time { return r.Time })
}

// addMETARTimes adds times to the station's report times in the manifest.
func addMETARTimes(manifest *wx.Manifest, station string, times []time.Time) error {
	if old, ok := manifest.GetTimestamps(station); ok {
		times = append(times, old...)
	}
	slices.SortFunc(times, time.Time.Compare)
	return manifest.SetFacilityTimestamps(station, slices.CompactFunc(times, time.Time.Equal))
}

// mergeMETAR returns the records of a and b in time order, with one report
// for each observation. Reports for the same time are in the order they were
// taken: a special taken on the hour shares its time with the routine report
// taken just before, and comes after it. Of two reports of one observation,
// it keeps a correction over the report it corrects, and otherwise the one
// whose text sorts first, so that the result doesn't depend on the order
// they arrived in.
func mergeMETAR(a, b []wx.METARRecord) []wx.METARRecord {
	type keyed struct {
		wx.METARRecord
		observed time.Time
	}
	recs := util.MapSlice(slices.Concat(a, b), func(r wx.METARRecord) keyed { return keyed{r, metarObserved(r)} })
	slices.SortFunc(recs, func(a, b keyed) int {
		if c := a.Time.Compare(b.Time); c != 0 {
			return c
		}
		if c := a.observed.Compare(b.observed); c != 0 {
			return c
		}
		if ac, bc := wx.IsMETARCorrection(a.Raw), wx.IsMETARCorrection(b.Raw); ac != bc {
			return util.Select(ac, -1, 1)
		}
		return strings.Compare(a.Raw, b.Raw)
	})
	recs = slices.CompactFunc(recs, func(a, b keyed) bool {
		return a.Time.Equal(b.Time) && a.observed.Equal(b.observed)
	})
	return util.MapSlice(recs, func(r keyed) wx.METARRecord { return r.METARRecord })
}

// metarObserved returns when the report was taken, from its DDHHMMZ group:
// the time with that day, hour, and minute closest to the report's time,
// which may be in the month before or after it. A report without the group
// gives the zero time, so it comes first among reports for its time.
func metarObserved(r wx.METARRecord) time.Time {
	body, _, _ := strings.Cut(r.Raw, " RMK ")
	for f := range strings.FieldsSeq(body) {
		g, err := time.Parse("021504Z", f)
		if err != nil {
			continue
		}
		var observed time.Time
		t := r.Time.UTC()
		for m := -1; m <= 1; m++ {
			c := time.Date(t.Year(), t.Month()+time.Month(m), g.Day(), g.Hour(), g.Minute(), 0, 0, time.UTC)
			if c.Day() == g.Day() && (observed.IsZero() || c.Sub(t).Abs() < observed.Sub(t).Abs()) {
				observed = c
			}
		}
		return observed
	}
	return time.Time{}
}

// readMETARMonth reads the monthly METAR object at p, or returns an empty
// month if there isn't one yet.
func readMETARMonth(sb StorageBackend, p string) (*wx.METARMonth, error) {
	// Whether it exists is asked of OpenRead, not List: GCS's List leaves out
	// an object whose name is the whole path it is given.
	r, err := sb.OpenRead(p)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return wx.NewMETARMonth(), nil
	} else if err == nil {
		r.Close()
	}
	b, err := readWithRetry(sb, p)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	m, err := wx.ReadMETARMonth(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	return m, nil
}

func storeMETARMonth(sb StorageBackend, p string, month *wx.METARMonth) error {
	var buf bytes.Buffer
	if err := month.Write(&buf); err != nil {
		return err
	}
	return retry(3, 10*time.Second, func() error {
		_, err := sb.Store(p, bytes.NewReader(buf.Bytes()))
		return err
	})
}

// foldRenamedStations hands the records of a station whose airport the FAA
// has re-identified to the current identifier, rewriting it in the reports'
// text so that the station reads as one continuous series across the change.
// Ingest gives new reports the current identifier as it reads them; this
// catches the months ingested before the change was known. A month's reports
// move in a single store of it, and the manifest, stored last, still lists
// the old identifier until every month is done, so a run that stops partway
// is finished by the next one.
func foldRenamedStations(sb StorageBackend, manifest *wx.Manifest, cutoff time.Time) error {
	for previous, current := range db.RenamedAirports {
		times, ok := manifest.GetTimestamps(string(previous))
		if !ok {
			continue
		}

		months := make(map[string]bool)
		for _, t := range times {
			months[wx.METARMonthPath(t)] = true
		}
		n := 0
		for _, p := range util.SortedMapKeys(months) {
			month, err := readMETARMonth(sb, p)
			if err != nil {
				return err
			}
			rs, err := month.Records(string(previous))
			if err != nil {
				return fmt.Errorf("%s %s: %w", p, previous, err)
			}
			if len(rs) > 0 {
				for i := range rs {
					rs[i].Raw = strings.ReplaceAll(rs[i].Raw, string(previous), string(current))
				}
				existing, err := month.Records(string(current))
				if err != nil {
					return fmt.Errorf("%s %s: %w", p, current, err)
				}
				if err := month.SetRecords(string(current), mergeMETAR(existing, rs)); err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}
				month.Remove(string(previous))
				if err := storeMETARMonth(sb, p, month); err != nil {
					return err
				}
				n += len(rs)
			}

			// Also for a month that an earlier run folded.
			cur, err := month.Records(string(current))
			if err != nil {
				return fmt.Errorf("%s %s: %w", p, current, err)
			}
			if ts := filterTimesSince(metarTimes(cur), cutoff); len(ts) > 0 {
				if err := addMETARTimes(manifest, string(current), ts); err != nil {
					return err
				}
			}
		}

		manifest.RemoveFacility(string(previous))
		if err := storeMETARManifest(sb, manifest); err != nil {
			return err
		}
		LogInfo("%s: folded %d METAR records into %s", previous, n, current)
	}
	return nil
}

// rebuildMETARManifest regenerates the METAR manifest from the monthly
// METAR objects; used by -manifests-only. With no months, it stores nothing:
// an empty manifest would tell the next ingest that the months are built.
func rebuildMETARManifest(sb StorageBackend, cutoff time.Time) error {
	months, err := listMETARMonths(sb)
	if err != nil {
		return err
	}
	if len(months) == 0 {
		return errors.New("no monthly METAR objects; ingest without -manifests-only builds them from archive/metar")
	}

	// A month at a time, so as not to hold every station's times at once.
	manifest := wx.NewManifest()
	for _, p := range months {
		if !monthOverlapsCutoff(p, cutoff) {
			continue
		}
		month, err := readMETARMonth(sb, p)
		if err != nil {
			return err
		}
		for _, st := range month.Stations() {
			rs, err := month.Records(st)
			if err != nil {
				return fmt.Errorf("%s %s: %w", p, st, err)
			}
			if ts := filterTimesSince(metarTimes(rs), cutoff); len(ts) > 0 {
				if err := addMETARTimes(manifest, st, ts); err != nil {
					return err
				}
			}
		}
	}
	return storeMETARManifest(sb, manifest)
}
