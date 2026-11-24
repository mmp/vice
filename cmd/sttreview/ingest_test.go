// cmd/sttreview/ingest_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A directory like a mirror of the archive bucket gives the records in its
// STT reports and its slog files, gzipped or not, and nothing from its other
// files.
func TestLoadEntriesFromDirectory(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeGzip := func(name, content string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		if _, err := gz.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	record := func(transcript string) string {
		return `{"msg":"STT command","transcript":"` + transcript + `","callsign":"AAL1","command":"D50"}` + "\n"
	}

	write("stt/2026-11-24/150405.000-1.json", "{\n  \"msg\": \"STT command\",\n  \"transcript\": \"report\"\n}\n")
	write("stt/2026-11-24/150405.000-1.wav", "RIFF")
	write("stt/2026-11-24/150406.000-2.json", "{\n  \"msg\": \"STT command\",\n  \"transcript\": \"\"\n}\n")
	writeGzip("logs/slog-2026-11-23T07-09-59.635.gz", record("rotated")+`{"msg":"Hello logging"}`+"\n")
	write("logs/slog", record("current"))
	writeGzip("navtraces/session/D21_AAL1.jsonl.gz", record("trace"))

	entries, err := loadEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	var transcripts []string
	for _, e := range entries {
		transcripts = append(transcripts, e.Transcript)
	}
	slices.Sort(transcripts)
	if want := []string{"current", "report", "rotated"}; !slices.Equal(transcripts, want) {
		t.Errorf("loaded %v, want %v", transcripts, want)
	}
}
