// cmd/sttreview/server_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mmp/vice/util"
)

func TestSave(t *testing.T) {
	r := testReport("2026-11-24/150405.000-1", "s", 0, "american one twenty three descend and maintain five thousand",
		"AAL123 D50")
	it := decodeItem(newDecoder(nil), r, false, nil, nil)
	if it.current != "AAL123 D50" {
		t.Fatalf("decoded %q", it.current)
	}
	other := decodeItem(newDecoder(nil), testReport("2026-11-24/150410.000-2", "s", 5,
		"american one twenty three descend and maintain five thousand", "AAL123 D50"), false, nil, nil)

	it.sample = true
	dir := t.TempDir()
	labelsDir := filepath.Join(dir, "labels")
	dismissedPath := filepath.Join(dir, "dismissed.json")
	s := newServer([]*item{it, other}, labelsDir, filepath.Join(dir, "flagged"), dismissedPath, make(map[string]string),
		filepath.Join(dir, "ignored.json"), make(map[string]string))
	h := s.handler()
	post := func(url string, a answer) *httptest.ResponseRecorder {
		b, _ := json.Marshal(a)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, url, bytes.NewReader(b)))
		return w
	}

	if w := post("/api/save", answer{ID: r.ID, Answer: "DAL1 D50"}); w.Code != http.StatusBadRequest {
		t.Errorf("saved an answer for an aircraft not in the context: %d", w.Code)
	}
	w := post("/api/save", answer{ID: r.ID, Answer: "AAL123  D40", Note: "minor deviation: said five thousand"})
	var res saved
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	if res.Passes || res.Path != reportFilePath(labelsDir, r.ID) {
		t.Errorf("an answer the decoder does not give went to %s, passes %v", res.Path, res.Passes)
	}
	labels, err := readReportFiles(labelsDir, func(l label) string { return l.Report })
	if err != nil {
		t.Fatal(err)
	}
	if l := labels[r.ID]; len(labels) != 1 || l.Callsign != "AAL123" || l.Command != "D40" || l.Note == "" ||
		!l.Sample {
		t.Errorf("saved %+v", labels)
	}

	if w := post("/api/dismiss", answer{ID: other.report.ID}); w.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", w.Code, w.Body)
	}
	b, err := os.ReadFile(dismissedPath)
	if err != nil || !bytes.Contains(b, []byte(other.report.ID)) {
		t.Errorf("dismissed file %s, %v", b, err)
	}
	if len(s.items) != 0 {
		t.Errorf("%d transmissions left after saving one and dismissing the other", len(s.items))
	}

	// Undo takes back the dismissal, then the save, and puts both
	// transmissions back in order.
	for range 2 {
		if w := post("/api/undo", answer{}); w.Code != http.StatusOK {
			t.Fatalf("undo: %d %s", w.Code, w.Body)
		}
	}
	if len(s.items) != 2 || s.items[0] != it || s.items[1] != other {
		t.Errorf("after undo the list is %v", s.items)
	}
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Errorf("undo left the label %s", res.Path)
	}
	if b, err := os.ReadFile(dismissedPath); err != nil || bytes.Contains(b, []byte(other.report.ID)) {
		t.Errorf("undo left the dismissal: %s, %v", b, err)
	}
	if w := post("/api/undo", answer{}); w.Code != http.StatusBadRequest {
		t.Errorf("undo with nothing to undo: %d", w.Code)
	}
}

// A flag needs a note, takes the transmission out of the list, and can be
// undone.
func TestFlag(t *testing.T) {
	r := testReport("2026-11-22/021356.331-1913", "s", 0, "american one twenty three expect rnav runway one", "AAL123")
	it := decodeItem(newDecoder(nil), r, false, nil, nil)
	dir := t.TempDir()
	flaggedDir := filepath.Join(dir, "flagged")
	s := newServer([]*item{it}, filepath.Join(dir, "labels"), flaggedDir, filepath.Join(dir, "dismissed.json"),
		make(map[string]string), filepath.Join(dir, "ignored.json"), make(map[string]string))
	h := s.handler()
	post := func(url string, a answer) *httptest.ResponseRecorder {
		b, _ := json.Marshal(a)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, url, bytes.NewReader(b)))
		return w
	}

	if w := post("/api/flag", answer{ID: r.ID}); w.Code != http.StatusBadRequest {
		t.Errorf("flagged with no note: %d", w.Code)
	}
	if w := post("/api/flag", answer{ID: r.ID, Note: "RNAV runway 1 is not in the context"}); w.Code != http.StatusOK {
		t.Fatalf("flag: %d %s", w.Code, w.Body)
	}
	flags, err := readReportFiles(flaggedDir, func(f investigation) string { return f.Report })
	if err != nil || len(flags) != 1 || flags[r.ID].Note == "" || len(s.items) != 0 {
		t.Fatalf("flags %v, %v; %d left in the list", flags, err, len(s.items))
	}

	if w := post("/api/undo", answer{}); w.Code != http.StatusOK || len(s.items) != 1 {
		t.Fatalf("undo: %d, %d in the list", w.Code, len(s.items))
	}
	if flags, err := readReportFiles(flaggedDir, func(f investigation) string { return f.Report }); err != nil ||
		len(flags) != 0 {
		t.Errorf("undo left flags %v, %v", flags, err)
	}
}

// An ignore takes out all of the reporter's transmissions, by the reporter
// ID or else the session ID, and an undo puts them back where they were.
func TestIgnore(t *testing.T) {
	transcript := "american one twenty three descend and maintain five thousand"
	var items []*item
	add := func(id, session, reporter string) {
		r := testReport(id, session, len(items), transcript, "AAL123 D50")
		r.ReporterID = reporter
		items = append(items, &item{report: r})
	}
	add("d/1", "s1", "alice")
	add("d/2", "s2", "")
	add("d/3", "s3", "alice")
	add("d/4", "s2", "")
	add("d/5", "s4", "bob")
	dir := t.TempDir()
	ignoredPath := filepath.Join(dir, "ignored.json")
	s := newServer(slices.Clone(items), filepath.Join(dir, "labels"), filepath.Join(dir, "flagged"),
		filepath.Join(dir, "dismissed.json"), make(map[string]string), ignoredPath, make(map[string]string))
	h := s.handler()
	post := func(url string, a answer) *httptest.ResponseRecorder {
		b, _ := json.Marshal(a)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, url, bytes.NewReader(b)))
		return w
	}
	left := func() []string {
		return util.MapSlice(s.items, func(it *item) string { return it.report.ID })
	}

	if w := post("/api/ignore", answer{ID: "d/3"}); w.Code != http.StatusOK {
		t.Fatalf("ignore: %d %s", w.Code, w.Body)
	}
	if w := post("/api/ignore", answer{ID: "d/4"}); w.Code != http.StatusOK {
		t.Fatalf("ignore: %d %s", w.Code, w.Body)
	}
	if got := left(); !slices.Equal(got, []string{"d/5"}) {
		t.Errorf("left %v, want d/5", got)
	}
	ignored := make(map[string]string)
	if err := readJSON(ignoredPath, &ignored); err != nil || len(ignored) != 2 || ignored["alice"] == "" ||
		ignored["s2"] == "" {
		t.Errorf("ignored file %v, %v", ignored, err)
	}

	if w := post("/api/undo", answer{}); w.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	if w := post("/api/undo", answer{}); w.Code != http.StatusOK {
		t.Fatalf("undo: %d %s", w.Code, w.Body)
	}
	if got := left(); !slices.Equal(got, []string{"d/1", "d/2", "d/3", "d/4", "d/5"}) {
		t.Errorf("undo left %v, want the original order", got)
	}
	ignored = make(map[string]string)
	if err := readJSON(ignoredPath, &ignored); err != nil || len(ignored) != 0 {
		t.Errorf("undo left the ignored file %v, %v", ignored, err)
	}
}
