// cmd/wxingest/metar_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"context"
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
// and reads them as GCS does.
type memBackend struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (m *memBackend) List(path string) (map[string]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := make(map[string]int64)
	for p, b := range m.objects {
		// GCSBackend.List leaves out an object named the path itself.
		if strings.HasPrefix(p, path) && p != path {
			l[p] = int64(len(b))
		}
	}
	return l, nil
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
	return int64(len(b)), nil
}

func (m *memBackend) StoreObject(path string, object any) (int64, error) {
	b, err := encodeObject(object)
	if err != nil {
		return 0, err
	}
	return m.Store(path, bytes.NewReader(b))
}

func (m *memBackend) Copy(dst, src string) error { return nil }

func (m *memBackend) Delete(path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, path)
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

	if err := ingestMETAR(sb); err != nil {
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
// reports handed to the current identifier.
func TestFoldRenamedStations(t *testing.T) {
	initZstdEncoders()
	db.InitDB()
	sb := &memBackend{objects: make(map[string][]byte)}

	when := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	month := wx.NewMETARMonth()
	if err := month.SetRecords("KPBI", []wx.METARRecord{{Time: when, Raw: "KPBI 011153Z 09008KT 10SM FEW030 30/24 A3001"}}); err != nil {
		t.Fatal(err)
	}
	if err := storeMETARMonth(sb, wx.METARMonthPath(when), month); err != nil {
		t.Fatal(err)
	}
	manifest := wx.NewManifest()
	if err := manifest.SetFacilityTimestamps("KPBI", []time.Time{when}); err != nil {
		t.Fatal(err)
	}
	if err := storeManifest(sb, manifest, wx.ManifestPath("metar"), ""); err != nil {
		t.Fatal(err)
	}

	if err := ingestMETAR(sb); err != nil {
		t.Fatal(err)
	}

	m, err := readMETARMonth(sb, wx.METARMonthPath(when))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Stations(); !slices.Equal(got, []string{"KDJT"}) {
		t.Errorf("stations %v, want KDJT", got)
	}
	if rs, _ := m.Records("KDJT"); len(rs) != 1 || rs[0].Raw != "KDJT 011153Z 09008KT 10SM FEW030 30/24 A3001" {
		t.Errorf("KDJT reports %q", rs)
	}
}
