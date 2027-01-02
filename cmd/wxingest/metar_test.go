// cmd/wxingest/metar_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"github.com/klauspost/compress/zstd"
	"github.com/vmihailenco/msgpack/v5"
)

// memBackend is a StorageBackend that holds its objects in memory and lists
// and reads them as GCS does. It logs its stores and deletes in order.
type memBackend struct {
	mu      sync.Mutex
	objects map[string][]byte
	log     []string
}

func (m *memBackend) List(path string) (map[string]int64, error) {
	return m.ListRange(path, "", "")
}

func (m *memBackend) ListFrom(path, startOffset string) (map[string]int64, error) {
	return m.ListRange(path, startOffset, "")
}

func (m *memBackend) ListRange(path, startOffset, endOffset string) (map[string]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := make(map[string]int64)
	for p, b := range m.objects {
		// GCSBackend.List leaves out an object named the path itself.
		if strings.HasPrefix(p, path) && p != path && p >= startOffset &&
			(endOffset == "" || p < endOffset) {
			l[p] = int64(len(b))
		}
	}
	return l, nil
}

func (m *memBackend) ListWithCRC(path string) (map[string]ListedObject, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := make(map[string]ListedObject)
	for p, b := range m.objects {
		if strings.HasPrefix(p, path) && p != path {
			l[p] = ListedObject{Size: int64(len(b)), CRC32C: crc32.Checksum(b, crc32cTable)}
		}
	}
	return l, nil
}

func (m *memBackend) ListPrefixes(prefix string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := make(map[string]struct{})
	for p := range m.objects {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok {
			continue
		}
		if dir, _, ok := strings.Cut(rest, "/"); ok {
			seen[prefix+dir+"/"] = struct{}{}
		}
	}
	var prefixes []string
	for p := range seen {
		prefixes = append(prefixes, p)
	}
	slices.Sort(prefixes)
	return prefixes, nil
}

func (m *memBackend) ChanList(ctx context.Context, path string, ch chan<- string) error {
	l, _ := m.List(path)
	for p := range l {
		ch <- p
	}
	return nil
}

func (m *memBackend) OpenRead(path string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[path]
	if !ok {
		return nil, storage.ErrObjectNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *memBackend) OpenRange(path string, offset, length int64) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objects[path]
	if !ok {
		return nil, storage.ErrObjectNotExist
	}
	if offset < 0 || offset > int64(len(b)) {
		return nil, fmt.Errorf("%s: range offset %d out of bounds (size %d)", path, offset, len(b))
	}
	end := int64(len(b))
	if length >= 0 && offset+length < end {
		end = offset + length
	}
	return io.NopCloser(bytes.NewReader(b[offset:end])), nil
}

func (m *memBackend) ReadObject(path string, result any) error {
	r, err := m.OpenRead(path)
	if err != nil {
		return err
	}
	zr, err := zstd.NewReader(r)
	if err != nil {
		return err
	}
	defer zr.Close()
	return msgpack.NewDecoder(zr).Decode(result)
}

func (m *memBackend) Store(path string, r io.Reader) (int64, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[path] = b
	m.log = append(m.log, "store "+path)
	return int64(len(b)), nil
}

func (m *memBackend) StoreObject(path string, object any) (int64, error) {
	b, err := encodeObject(object)
	if err != nil {
		return 0, err
	}
	return m.Store(path, bytes.NewReader(b))
}

func (m *memBackend) Copy(dst, src string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b, ok := m.objects[src]; ok {
		m.objects[dst] = slices.Clone(b)
	}
	m.log = append(m.log, "copy "+src+" -> "+dst)
	return nil
}

func (m *memBackend) Delete(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, path)
	m.log = append(m.log, "delete "+path)
	return nil
}

func (m *memBackend) Close() {}

// awcJSON returns the AWC data API's JSON for reports given as report time
// and text.
func awcJSON(icao string, reports ...string) []byte {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < len(reports); i += 2 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"icaoId":"` + icao + `","reportTime":"` + reports[i] + `","rawOb":"` + reports[i+1] + `"}`)
	}
	b.WriteString("]")
	return []byte(b.String())
}

// The first run builds the months from the archive; later batches merge the
// scraped reports into them, across a month boundary and without duplicates,
// and archive and delete every scraped object, the unreadable one too.
func TestIngestMETAR(t *testing.T) {
	initZstdEncoders()
	db.InitDB()
	sb := &memBackend{objects: make(map[string][]byte)}

	// An archived run, from before KPBI became KDJT, in the AWC's older
	// time format.
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	w, _ := zw.Create("scrape/metar/KPBI/2026-08-01T12:00:00Z.txt")
	w.Write(awcJSON("KPBI", "2026-08-01 12:00:00", "KPBI 011153Z 09008KT 10SM FEW030 30/24 A3001"))
	zw.Close()
	sb.objects["archive/metar/2026-08-02T00:00:00Z.zip"] = zb.Bytes()

	sb.objects["scrape/metar/KDJT/2026-12-01T01:00:00Z.txt"] = awcJSON("KDJT",
		"2026-11-30T23:00:00.000Z", "METAR KDJT 302253Z 10010KT 10SM FEW030 25/20 A3010",
		"2026-12-01T00:00:00.000Z", "METAR KDJT 302353Z 10009KT 10SM FEW030 24/20 A3011")
	// Overlaps the one before, as consecutive fetches do.
	sb.objects["scrape/metar/KDJT/2026-12-01T02:00:00Z.txt"] = awcJSON("KDJT",
		"2026-12-01T00:00:00.000Z", "METAR KDJT 302353Z 10009KT 10SM FEW030 24/20 A3011",
		"2026-12-01T01:00:00.000Z", "METAR KDJT 010053Z 11008KT 10SM FEW030 24/20 A3011")
	sb.objects["scrape/metar/KJFK/2026-12-01T02:00:00Z.txt"] = []byte("<html>not JSON</html>")
	// Merges into the month that the archive built.
	sb.objects["scrape/metar/KDJT/2026-08-02T00:00:00Z.txt"] = awcJSON("KDJT",
		"2026-08-01T13:00:00.000Z", "METAR KDJT 011253Z 09009KT 10SM FEW030 31/24 A3001")

	if err := ingestMETAR(sb, time.Time{}); err != nil {
		t.Fatal(err)
	}

	got := make(map[string][]string)
	for _, p := range []string{"metar/2026-08.msgpack", "metar/2026-11.msgpack", "metar/2026-12.msgpack"} {
		m, err := readMETARMonth(sb, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range m.Stations() {
			rs, err := m.Records(st)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range rs {
				got[p] = append(got[p], st+" "+r.Time.Format(time.RFC3339)+" "+r.Raw)
			}
		}
	}
	want := map[string][]string{
		"metar/2026-08.msgpack": {
			"KDJT 2026-08-01T12:00:00Z KDJT 011153Z 09008KT 10SM FEW030 30/24 A3001",
			"KDJT 2026-08-01T13:00:00Z METAR KDJT 011253Z 09009KT 10SM FEW030 31/24 A3001",
		},
		"metar/2026-11.msgpack": {"KDJT 2026-11-30T23:00:00Z METAR KDJT 302253Z 10010KT 10SM FEW030 25/20 A3010"},
		"metar/2026-12.msgpack": {
			"KDJT 2026-12-01T00:00:00Z METAR KDJT 302353Z 10009KT 10SM FEW030 24/20 A3011",
			"KDJT 2026-12-01T01:00:00Z METAR KDJT 010053Z 11008KT 10SM FEW030 24/20 A3011",
		},
	}
	for p, w := range want {
		if !slices.Equal(got[p], w) {
			t.Errorf("%s:\n got  %q\n want %q", p, got[p], w)
		}
	}

	if left, _ := sb.List("scrape/metar/"); len(left) != 0 {
		t.Errorf("scraped objects left behind: %v", util.SortedMapKeys(left))
	}

	var raw wx.RawManifest
	if err := sb.ReadObject(wx.ManifestPath("metar"), &raw); err != nil {
		t.Fatal(err)
	}
	manifest := wx.MakeManifest(raw)
	if ts, ok := manifest.GetTimestamps("KDJT"); !ok || len(ts) != 5 {
		t.Errorf("manifest has %d KDJT times, want 5", len(ts))
	}
	if _, ok := manifest.GetTimestamps("KPBI"); ok {
		t.Error("manifest still has KPBI")
	}

	archives, _ := sb.List("archive/metar/")
	var archived []string
	for p, size := range archives {
		if p == "archive/metar/2026-08-02T00:00:00Z.zip" {
			continue
		}
		zr, err := zip.NewReader(bytes.NewReader(sb.objects[p]), size)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range zr.File {
			archived = append(archived, f.Name)
		}
	}
	slices.Sort(archived)
	if want := []string{"scrape/metar/KDJT/2026-08-02T00:00:00Z.txt", "scrape/metar/KDJT/2026-12-01T01:00:00Z.txt",
		"scrape/metar/KDJT/2026-12-01T02:00:00Z.txt", "scrape/metar/KJFK/2026-12-01T02:00:00Z.txt"}; !slices.Equal(archived, want) {
		t.Errorf("archived %q, want %q", archived, want)
	}
}

// Batches follow the times in the objects' names, so that a batch's reports
// fall in few months, and close at about metarBatchBytes.
func TestBatchScrapedMETAR(t *testing.T) {
	scraped := map[string]int64{
		"scrape/metar/KJFK/2026-12-02T00:00:00Z.txt":      metarBatchBytes / 2,
		"scrape/metar/KPTD/2026-11-01T00:00:00Z.txt":      metarBatchBytes / 2,
		"scrape/metar/KLGA/2026-12-01T00:00:00-08:00.txt": metarBatchBytes / 2,
	}
	got := batchScrapedMETAR(scraped)
	want := [][]string{
		{"scrape/metar/KPTD/2026-11-01T00:00:00Z.txt", "scrape/metar/KLGA/2026-12-01T00:00:00-08:00.txt"},
		{"scrape/metar/KJFK/2026-12-02T00:00:00Z.txt"},
	}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("batches %q, want %q", got, want)
	}
}

// Months ingested before a station's re-identification was known have its
// reports handed to the current identifier, also when a run that stopped
// partway already handed over some of them.
func TestFoldRenamedStations(t *testing.T) {
	initZstdEncoders()
	db.InitDB()
	sb := &memBackend{objects: make(map[string][]byte)}

	// August was folded by a run that stopped before September and before
	// it stored the manifest.
	aug, sep := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC), time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	for _, r := range []struct {
		station string
		when    time.Time
		raw     string
	}{
		{"KDJT", aug, "KDJT 011153Z 09008KT 10SM FEW030 30/24 A3001"},
		{"KPBI", sep, "KPBI 011153Z 10008KT 10SM FEW030 31/24 A3002"},
	} {
		month := wx.NewMETARMonth()
		if err := month.SetRecords(r.station, []wx.METARRecord{{Time: r.when, Raw: r.raw}}); err != nil {
			t.Fatal(err)
		}
		if err := storeMETARMonth(sb, wx.METARMonthPath(r.when), month); err != nil {
			t.Fatal(err)
		}
	}
	manifest := wx.NewManifest()
	if err := manifest.SetFacilityTimestamps("KPBI", []time.Time{aug, sep}); err != nil {
		t.Fatal(err)
	}
	if err := storeMETARManifest(sb, manifest); err != nil {
		t.Fatal(err)
	}

	if err := ingestMETAR(sb, time.Time{}); err != nil {
		t.Fatal(err)
	}

	for when, raw := range map[time.Time]string{
		aug: "KDJT 011153Z 09008KT 10SM FEW030 30/24 A3001",
		sep: "KDJT 011153Z 10008KT 10SM FEW030 31/24 A3002",
	} {
		m, err := readMETARMonth(sb, wx.METARMonthPath(when))
		if err != nil {
			t.Fatal(err)
		}
		if got := m.Stations(); !slices.Equal(got, []string{"KDJT"}) {
			t.Errorf("%s: stations %v, want KDJT", when.Format("2006-01"), got)
		}
		if rs, _ := m.Records("KDJT"); len(rs) != 1 || rs[0].Raw != raw {
			t.Errorf("%s: KDJT reports %q, want %q", when.Format("2006-01"), rs, raw)
		}
	}

	m, err := readMETARManifest(sb)
	if err != nil {
		t.Fatal(err)
	}
	if ts, ok := m.GetTimestamps("KDJT"); !ok || !slices.EqualFunc(ts, []time.Time{aug, sep}, time.Time.Equal) {
		t.Errorf("manifest KDJT times %v, want %v and %v", ts, aug, sep)
	}
	if _, ok := m.GetTimestamps("KPBI"); ok {
		t.Error("manifest still has KPBI")
	}
}

// A rebuild from the archive that stopped before it stored the manifest is
// done again, over the months it already stored, and the manifest covers
// everything in them.
func TestIngestMETARRedoesRebuild(t *testing.T) {
	initZstdEncoders()
	db.InitDB()
	sb := &memBackend{objects: make(map[string][]byte)}

	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	for i, name := range []string{"scrape/metar/KJFK/2026-08-01T12:00:00Z.txt", "scrape/metar/KJFK/2026-09-01T12:00:00Z.txt"} {
		w, _ := zw.Create(name)
		w.Write(awcJSON("KJFK", fmt.Sprintf("2026-0%d-01T12:00:00.000Z", 8+i),
			fmt.Sprintf("METAR KJFK 011151Z 3601%dKT 10SM CLR 20/10 A3001", i)))
	}
	zw.Close()
	sb.objects["archive/metar/2026-09-02T00:00:00Z.zip"] = zb.Bytes()

	// The stopped run stored August only.
	aug := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	month := wx.NewMETARMonth()
	if err := month.SetRecords("KJFK", []wx.METARRecord{{Time: aug, Raw: "METAR KJFK 011151Z 36010KT 10SM CLR 20/10 A3001"}}); err != nil {
		t.Fatal(err)
	}
	if err := storeMETARMonth(sb, wx.METARMonthPath(aug), month); err != nil {
		t.Fatal(err)
	}

	if err := ingestMETAR(sb, time.Time{}); err != nil {
		t.Fatal(err)
	}

	for _, p := range []string{"metar/2026-08.msgpack", "metar/2026-09.msgpack"} {
		m, err := readMETARMonth(sb, p)
		if err != nil {
			t.Fatal(err)
		}
		if rs, _ := m.Records("KJFK"); len(rs) != 1 {
			t.Errorf("%s: %d KJFK reports, want 1", p, len(rs))
		}
	}
	m, err := readMETARManifest(sb)
	if err != nil {
		t.Fatal(err)
	}
	if ts, _ := m.GetTimestamps("KJFK"); len(ts) != 2 {
		t.Errorf("manifest has %d KJFK times, want 2", len(ts))
	}
}

// A batch's scraped objects are deleted only after the months and the
// manifest that hold their reports are stored.
func TestIngestMETARStoresBeforeDeleting(t *testing.T) {
	initZstdEncoders()
	db.InitDB()
	sb := &memBackend{objects: make(map[string][]byte)}
	if err := storeMETARManifest(sb, wx.NewManifest()); err != nil {
		t.Fatal(err)
	}
	sb.objects["scrape/metar/KJFK/2026-12-01T02:00:00Z.txt"] = awcJSON("KJFK",
		"2026-12-01T01:00:00.000Z", "METAR KJFK 010051Z 36010KT 10SM CLR 20/10 A3001")
	sb.log = nil

	if err := ingestMETAR(sb, time.Time{}); err != nil {
		t.Fatal(err)
	}

	stores := func(p string) int { return slices.Index(sb.log, "store "+p) }
	deleted := slices.Index(sb.log, "delete scrape/metar/KJFK/2026-12-01T02:00:00Z.txt")
	if deleted < 0 || stores("metar/2026-12.msgpack") < 0 || stores(wx.ManifestPath("metar")) < 0 ||
		stores("metar/2026-12.msgpack") > deleted || stores(wx.ManifestPath("metar")) > deleted {
		t.Errorf("stores and deletes in the order %q", sb.log)
	}
}

// With no months, -manifests-only stores no manifest, which would tell the
// next ingest that the months were built.
func TestRebuildMETARManifestWithoutMonths(t *testing.T) {
	initZstdEncoders()
	sb := &memBackend{objects: make(map[string][]byte)}
	if err := rebuildMETARManifest(sb, time.Time{}); err == nil {
		t.Error("no error with no months")
	}
	if m, err := readMETARManifest(sb); m != nil || err != nil {
		t.Errorf("manifest %v, error %v; want none", m, err)
	}
}

func TestIngestMETARCutoff(t *testing.T) {
	initZstdEncoders()
	db.InitDB()
	sb := &memBackend{objects: make(map[string][]byte)}

	// Populate an old month, a boundary month, and a recent month, plus a
	// manifest spanning all of them.
	oldTime := time.Date(2025, 8, 10, 12, 0, 0, 0, time.UTC)
	boundaryBefore := time.Date(2025, 12, 10, 12, 0, 0, 0, time.UTC)
	boundaryAt := time.Date(2025, 12, 30, 0, 0, 0, 0, time.UTC)
	recentTime := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cutoff := time.Date(2025, 12, 30, 0, 0, 0, 0, time.UTC)

	storeMonth := func(records []wx.METARRecord) {
		m := wx.NewMETARMonth()
		if err := m.SetRecords("KJFK", records); err != nil {
			t.Fatal(err)
		}
		if err := storeMETARMonth(sb, wx.METARMonthPath(records[0].Time), m); err != nil {
			t.Fatal(err)
		}
	}
	storeMonth([]wx.METARRecord{{Time: oldTime, Raw: "METAR KJFK 101151Z 36010KT 10SM CLR 20/10 A3001"}})
	storeMonth([]wx.METARRecord{
		{Time: boundaryBefore, Raw: "METAR KJFK 101151Z 36010KT 10SM CLR 10/05 A3001"},
		{Time: boundaryAt, Raw: "METAR KJFK 292351Z 36010KT 10SM CLR 05/00 A3001"},
	})
	storeMonth([]wx.METARRecord{{Time: recentTime, Raw: "METAR KJFK 011151Z 36010KT 10SM CLR 22/12 A3001"}})

	manifest, err := wx.MakeManifestFromMap(map[string][]time.Time{
		"KJFK": {oldTime, boundaryBefore, boundaryAt, recentTime},
		"KOLD": {oldTime},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := storeMETARManifest(sb, manifest); err != nil {
		t.Fatal(err)
	}

	// Run ingestMETAR with no scraped files: it should prune the manifest
	// without deleting the pre-cutoff monthly file from storage.
	if err := ingestMETAR(sb, cutoff); err != nil {
		t.Fatal(err)
	}

	if _, ok := sb.objects["metar/2025-08.msgpack"]; !ok {
		t.Error("old monthly METAR file should remain in storage")
	}

	got, err := readMETARManifest(sb)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.GetTimestamps("KOLD"); ok {
		t.Error("KOLD should have been pruned from METAR manifest")
	}
	if ts, ok := got.GetTimestamps("KJFK"); !ok || !slices.EqualFunc(ts, []time.Time{boundaryAt, recentTime}, time.Time.Equal) {
		t.Errorf("KJFK manifest times = %v, want [%v %v]", ts, boundaryAt, recentTime)
	}

	// rebuildMETARManifest with cutoff should produce the same pruned manifest.
	if err := rebuildMETARManifest(sb, cutoff); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := readMETARManifest(sb)
	if err != nil {
		t.Fatal(err)
	}
	if ts, ok := rebuilt.GetTimestamps("KJFK"); !ok || !slices.EqualFunc(ts, []time.Time{boundaryAt, recentTime}, time.Time.Equal) {
		t.Errorf("rebuilt KJFK manifest times = %v, want [%v %v]", ts, boundaryAt, recentTime)
	}
}

// A correction is kept over the report it corrects, whichever arrives first.
func TestMergeMETARPrefersCorrections(t *testing.T) {
	when := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)
	original := wx.METARRecord{Time: when, Raw: "METAR KPWK 051352Z 02007KT 9SM BKN005 OVC011 10/09 A3002 RMK AO2 SLP167 T01000094"}
	corrected := wx.METARRecord{Time: when, Raw: "METAR KPWK 051352Z COR VRB07KT 9SM BKN005 OVC011 10/09 A3002 RMK AO2 SLP167 T01000094"}
	for _, rs := range [][2]wx.METARRecord{{original, corrected}, {corrected, original}} {
		if got := mergeMETAR(rs[:1], rs[1:]); len(got) != 1 || got[0].Raw != corrected.Raw {
			t.Errorf("merged %q, want the correction", got)
		}
	}
}

// Every observation is kept, in the order taken, also when several share a
// report time; repeats of one observation are dropped. The reports are from
// the scrape.
func TestMergeMETARKeepsEachObservation(t *testing.T) {
	at := func(s string) time.Time {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			panic(err)
		}
		return t
	}
	for _, tc := range []struct {
		name string
		in   []wx.METARRecord
		want []string
	}{
		{
			name: "a special on the hour",
			in: []wx.METARRecord{
				{Time: at("2026-12-05T04:00:00Z"), Raw: "SPECI KABE 050400Z 00000KT 4SM -RA BR BKN006 OVC012 11/10 A3009"},
				{Time: at("2026-12-05T04:00:00Z"), Raw: "METAR KABE 050351Z 00000KT 2 1/2SM +RA BR BKN006 OVC011 11/10 A3010"},
				{Time: at("2026-12-05T04:00:00Z"), Raw: "METAR KABE 050351Z 00000KT 2 1/2SM +RA BR BKN006 OVC011 11/10 A3010"},
			},
			want: []string{
				"METAR KABE 050351Z 00000KT 2 1/2SM +RA BR BKN006 OVC011 11/10 A3010",
				"SPECI KABE 050400Z 00000KT 4SM -RA BR BKN006 OVC012 11/10 A3009",
			},
		},
		{
			name: "across the end of a month",
			in: []wx.METARRecord{
				{Time: at("2026-12-01T00:00:00Z"), Raw: "SPECI KABE 010000Z 00000KT 4SM -RA OVC012 11/10 A3009"},
				{Time: at("2026-12-01T00:00:00Z"), Raw: "METAR KABE 302351Z 00000KT 2SM +RA OVC011 11/10 A3010"},
			},
			want: []string{
				"METAR KABE 302351Z 00000KT 2SM +RA OVC011 11/10 A3010",
				"SPECI KABE 010000Z 00000KT 4SM -RA OVC012 11/10 A3009",
			},
		},
		{
			name: "a correction with its own time",
			in: []wx.METARRecord{
				{Time: at("2026-12-02T12:00:00Z"), Raw: "METAR KADS 021149Z COR 17005KT 10SM OVC011 15/14 A3004"},
				{Time: at("2026-12-02T12:00:00Z"), Raw: "METAR KADS 021147Z 17005KT 10SM SKC 15/14 A3004"},
			},
			want: []string{
				"METAR KADS 021147Z 17005KT 10SM SKC 15/14 A3004",
				"METAR KADS 021149Z COR 17005KT 10SM OVC011 15/14 A3004",
			},
		},
		{
			name: "two texts of one observation",
			in: []wx.METARRecord{
				{Time: at("2026-12-02T21:00:00Z"), Raw: "METAR KLYH 022054Z 21003KT 10SM CLR 14/03 A3022 RMK AO2 "},
				{Time: at("2026-12-02T21:00:00Z"), Raw: "METAR KLYH 022054Z 21003KT 10SM CLR 14/03 A3022 RMK AO2"},
			},
			want: []string{"METAR KLYH 022054Z 21003KT 10SM CLR 14/03 A3022 RMK AO2"},
		},
		{
			name: "a garbled time comes first",
			in: []wx.METARRecord{
				{Time: at("2026-12-02T15:00:00Z"), Raw: "SPECI KNUC 021500Z 28016G23KT 10SM FEW023 17/12 A2968"},
				{Time: at("2026-12-02T15:00:00Z"), Raw: "METAR KNUC 021}6Z AUTO 29015KT 10SM FEW027 17/12 A2967"},
			},
			want: []string{
				"METAR KNUC 021}6Z AUTO 29015KT 10SM FEW027 17/12 A2967",
				"SPECI KNUC 021500Z 28016G23KT 10SM FEW023 17/12 A2968",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := util.MapSlice(mergeMETAR(tc.in[:1], tc.in[1:]), func(r wx.METARRecord) string { return r.Raw })
			if !slices.Equal(got, tc.want) {
				t.Errorf("merged\n %q\nwant\n %q", got, tc.want)
			}
		})
	}
}
