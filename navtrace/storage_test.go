// navtrace/storage_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package navtrace

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/nav"
)

// An UploadStore passes each trace it saves to finished.
func TestUploadStoreFinished(t *testing.T) {
	var uploads [][]byte
	s := NewUploadSession("PHL", "test", "", func(trace []byte) { uploads = append(uploads, trace) })
	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	w := s.Begin(Aircraft{Callsign: "AAL3", Rules: av.FlightRulesIFR, Flight: av.FlightTypeArrival, Time: now})
	w.Start(&nav.Nav{})
	w.SetOrigin("1N", true)
	w.Command("ExpediteDescent")
	if err := w.End("landed", now.Add(time.Minute)); err != nil || len(uploads) != 1 {
		t.Fatalf("%d uploads, %v", len(uploads), err)
	}

	var finished []string
	store := NewUploadStore(t.TempDir(), func(path string) { finished = append(finished, path) }, discardLogger())
	store.Save(uploads[0])
	store.Save(uploads[0][:len(uploads[0])-20])
	if len(finished) != 1 {
		t.Fatalf("finished %v; want the one complete trace", finished)
	}
	if _, err := Load(finished[0]); err != nil {
		t.Error(err)
	}
}

func TestSaveUploadRefuses(t *testing.T) {
	var uploads [][]byte
	s := NewUploadSession("PHL", "test", "", func(trace []byte) { uploads = append(uploads, trace) })
	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	w := s.Begin(Aircraft{Callsign: "AAL3", Rules: av.FlightRulesIFR, Flight: av.FlightTypeArrival, Time: now})
	w.Start(&nav.Nav{})
	w.SetOrigin("1N", true)
	w.Command("ExpediteDescent")
	if err := w.End("landed", now.Add(time.Minute)); err != nil || len(uploads) != 1 {
		t.Fatalf("%d uploads, %v", len(uploads), err)
	}
	trace := uploads[0]

	dir := t.TempDir()
	if _, err := saveUpload(dir, trace[:len(trace)-20]); err == nil {
		t.Error("saved a truncated trace")
	}
	if _, err := saveUpload(dir, []byte("not a trace")); err == nil {
		t.Error("saved something that isn't gzipped")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("files left after refusals: %v", entries)
	}
}

func TestSave(t *testing.T) {
	dir := t.TempDir()
	s, err := NewSession(dir, "PHL", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	w := s.Begin(Aircraft{Callsign: "DAL1", Rules: av.FlightRulesIFR, Flight: av.FlightTypeArrival, Time: now})
	w.Start(&nav.Nav{})
	w.Command("ExpediteDescent")
	w.Update(nav.UpdateRecord{Time: nav.NewTime(now.Add(time.Second))})
	if err := w.End("landed", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}

	tr, err := Load(w.Path())
	if err != nil {
		t.Fatal(err)
	}
	tr.Records[1].Tick.Altitude = 1234
	path := filepath.Join(dir, "copy"+Ext)
	if err := tr.Save(path); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Header.Callsign != "DAL1" || len(again.Records) != 3 || again.Records[1].Tick.Altitude != 1234 ||
		again.End() == nil {
		t.Errorf("saved trace reads back as %+v", again)
	}
	if tmp, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(tmp) > 0 {
		t.Errorf("temporary files left: %v", tmp)
	}
}
