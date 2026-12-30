// cmd/wxingest/main_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/wx"
)

func TestShardOwnsPartition(t *testing.T) {
	defer func(idx, count int) { taskIndex, taskCount = idx, count }(taskIndex, taskCount)

	// With a single task, everything is owned.
	taskIndex, taskCount = 0, 1
	if !shardOwns("scrape/WX/PHL/2026-08-25T12:00:00Z.gob") {
		t.Error("single task must own all work")
	}

	// With multiple tasks, each key is owned by exactly one task and the
	// keys are reasonably balanced across tasks.
	taskCount = 4
	const nKeys = 10000
	counts := make(map[int]int)
	for i := range nKeys {
		key := fmt.Sprintf("scrape/WX/PHL/%d.gob", i)
		owners := 0
		for taskIndex = range taskCount {
			if shardOwns(key) {
				owners++
				counts[taskIndex]++
			}
		}
		if owners != 1 {
			t.Fatalf("%s owned by %d tasks", key, owners)
		}
	}
	for idx, n := range counts {
		if n < nKeys/taskCount/2 {
			t.Errorf("task %d owns only %d of %d keys; poor balance", idx, n, nKeys)
		}
	}
}

func TestCloudLogEntry(t *testing.T) {
	msg := "HNL at \"12Z\": <bad>\nsecond line"
	entry := cloudLogEntry("ERROR", msg)

	// A line break would make Cloud Logging see two entries, neither of them JSON.
	if strings.Contains(entry, "\n") {
		t.Errorf("entry has a line break: %q", entry)
	}

	var got map[string]string
	if err := json.Unmarshal([]byte(entry), &got); err != nil {
		t.Fatalf("%q: %v", entry, err)
	}
	if got["severity"] != "ERROR" || got["message"] != msg {
		t.Errorf("got %v, want severity ERROR and message %q", got, msg)
	}
}

func TestIngestCutoff(t *testing.T) {
	now := time.Date(2026, time.December, 30, 15, 30, 0, 0, time.UTC)

	got, err := ingestCutoff(now, "")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2025, time.December, 30, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("default cutoff = %v, want %v", got, want)
	}

	got, err = ingestCutoff(now, "2026-03-15")
	if err != nil {
		t.Fatal(err)
	}
	want = time.Date(2026, time.March, 15, 0, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("explicit cutoff = %v, want %v", got, want)
	}

	if _, err := ingestCutoff(now, "not-a-date"); err == nil {
		t.Error("expected error for invalid -since")
	}
}

func TestPrecipCutoff(t *testing.T) {
	initZstdEncoders()
	db.InitDB()

	cutoff := time.Date(2025, time.December, 30, 0, 0, 0, 0, time.UTC)
	oldTime := time.Date(2025, time.November, 1, 12, 0, 0, 0, time.UTC)
	newTime := time.Date(2026, time.January, 2, 12, 0, 0, 0, time.UTC)

	sb := &memBackend{objects: make(map[string][]byte)}
	oldPrecipPath := wx.BuildObjectPath("precip", "PHL", oldTime)
	newPrecipPath := wx.BuildObjectPath("precip", "PHL", newTime)
	sb.objects[newPrecipPath] = []byte("new")

	// Scraped precip before cutoff is still ingested, archived, and deleted
	// from scrape/WX/ so nothing is left behind in scrape/; the manifest
	// enforces the cutoff.
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var gobBuf bytes.Buffer
	if err := gob.NewEncoder(&gobBuf).Encode(struct {
		PNG        []byte
		Resolution int
		Latitude   float32
		Longitude  float32
		Source     string
		NX, NY     int
		Bounds     math.Extent2D
	}{PNG: pngBuf.Bytes(), Source: "iem", NX: 2, NY: 2}); err != nil {
		t.Fatal(err)
	}
	oldScraped := "scrape/WX/PHL/" + oldTime.Format(time.RFC3339) + ".gob"
	sb.objects[oldScraped] = gobBuf.Bytes()
	if _, err := processPrecip(sb, oldScraped); err != nil {
		t.Fatal(err)
	}
	if _, ok := sb.objects[oldScraped]; ok {
		t.Error("old scraped precip was not deleted from scrape/")
	}
	if _, ok := sb.objects[oldPrecipPath]; !ok {
		t.Error("old scraped precip was not stored under precip/")
	}
	if _, ok := sb.objects["archive/WX/PHL/"+oldTime.Format(time.RFC3339)+".gob"]; !ok {
		t.Error("old scraped precip was not archived")
	}

	if err := generatePrecipManifest(sb, cutoff); err != nil {
		t.Fatal(err)
	}
	if _, ok := sb.objects[oldPrecipPath]; !ok {
		t.Error("old precip object should remain in storage")
	}

	var raw wx.RawManifest
	if err := sb.ReadObject(wx.ManifestPath("precip"), &raw); err != nil {
		t.Fatal(err)
	}
	manifest := wx.MakeManifest(raw)
	if ts, ok := manifest.GetTimestamps("PHL"); !ok || !slices.EqualFunc(ts, []time.Time{newTime}, time.Time.Equal) {
		t.Errorf("PHL precip manifest = %v, want [%v]", ts, newTime)
	}
}

func TestIngestTFRsCutoff(t *testing.T) {
	cutoff := time.Date(2025, time.December, 30, 0, 0, 0, 0, time.UTC)

	makeTFRXML := func(name, eff, exp string) []byte {
		return fmt.Appendf(nil, `<XNOTAM-Update><Group><Add><Not>
			<NotUid><txtLocalName>%s</txtLocalName></NotUid>
			<dateEffective>%s</dateEffective>
			<dateExpire>%s</dateExpire>
			<codeTimeZone>UTC</codeTimeZone>
			<codeFacility>ZDC</codeFacility>
			<TfrNot><codeType>91.137</codeType><TFRAreaGroup>
				<abdMergedArea>
					<Avx><geoLat>38.0N</geoLat><geoLong>77.0W</geoLong></Avx>
					<Avx><geoLat>39.0N</geoLat><geoLong>77.0W</geoLong></Avx>
					<Avx><geoLat>39.0N</geoLat><geoLong>76.0W</geoLong></Avx>
				</abdMergedArea>
			</TFRAreaGroup></TfrNot>
		</Not></Add></Group></XNOTAM-Update>`, name, eff, exp)
	}

	sb := &memBackend{objects: map[string][]byte{
		"scrape/tfrs/expired.xml":     makeTFRXML("EXPIRED", "2025-06-01T00:00:00", "2025-06-02T00:00:00"),
		"scrape/tfrs/longrunning.xml": makeTFRXML("LONG", "2024-01-01T00:00:00", "2027-01-01T00:00:00"),
		"scrape/tfrs/recent.xml":      makeTFRXML("RECENT", "2026-06-01T00:00:00", "2026-06-02T00:00:00"),
	}}

	if err := ingestTFRs(sb, cutoff); err != nil {
		t.Fatal(err)
	}

	tfrs, err := wx.LoadCompressedTFRs(bytes.NewReader(sb.objects[wx.TFRFilename]))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tfr := range tfrs {
		names = append(names, tfr.LocalName)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"LONG", "RECENT"}) {
		t.Errorf("stored TFRs = %v, want [LONG RECENT]", names)
	}
}
