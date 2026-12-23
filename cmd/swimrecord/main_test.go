// cmd/swimrecord/main_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build linux || darwin

package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func TestHourlyWriter(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 22, 14, 59, 30, 0, time.UTC)
	payloads := []string{"<a>one</a>", "two\nlines", "<b/>"}
	w := hourlyWriter{dir: dir}
	for i, p := range payloads {
		m := swimMessage{
			header:  recordHeader{Received: start.Add(time.Duration(i) * 20 * time.Second), Destination: "topic", PayloadKind: "string", Length: len(p)},
			payload: []byte(p),
		}
		if err := w.write(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}

	// The second message falls in the next hour, so it starts a new file.
	files, _ := filepath.Glob(filepath.Join(dir, "*.swim.zst"))
	want := []string{"2026-12-22T14-59-30Z.swim.zst", "2026-12-22T15-00-10Z.swim.zst"}
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	if !slices.Equal(names, want) {
		t.Fatalf("files %v, want %v", names, want)
	}

	var got []string
	for _, f := range files {
		for _, m := range readRecords(t, f) {
			if m.header.Destination != "topic" {
				t.Errorf("destination %q", m.header.Destination)
			}
			got = append(got, string(m.payload))
		}
	}
	if !slices.Equal(got, payloads) {
		t.Errorf("payloads %q, want %q", got, payloads)
	}
}

func readRecords(t *testing.T, path string) []swimMessage {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := zstd.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	r := bufio.NewReader(zr)

	var msgs []swimMessage
	for {
		line, err := r.ReadBytes('\n')
		if err == io.EOF {
			return msgs
		} else if err != nil {
			t.Fatal(err)
		}
		var m swimMessage
		if err := json.Unmarshal(line, &m.header); err != nil {
			t.Fatal(err)
		}
		m.payload = make([]byte, m.header.Length+1)
		if _, err := io.ReadFull(r, m.payload); err != nil {
			t.Fatal(err)
		}
		m.payload = m.payload[:m.header.Length]
		msgs = append(msgs, m)
	}
}
