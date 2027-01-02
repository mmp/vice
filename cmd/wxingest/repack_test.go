// cmd/wxingest/repack_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"io"
	"maps"
	"testing"
	"time"
)

func TestRepackRadarAndVerify(t *testing.T) {
	sb := &memBackend{objects: map[string][]byte{
		"archive/WX/PHL/2026-08-01T00:00:00Z.gob": []byte("phl-aug-1"),
		"archive/WX/PHL/2026-08-15T12:00:00Z.gob": []byte("phl-aug-2"),
		"archive/WX/PHL/2026-09-01T00:00:00Z.gob": []byte("phl-sep-1"),
		"archive/WX/ZNY/2026-08-02T05:00:00Z.gob": []byte("zny-aug-1"),
	}}
	now := time.Date(2026, time.September, 15, 0, 0, 0, 0, time.UTC)

	if err := repackRadarThrough(sb, false, now); err != nil {
		t.Fatalf("repack failed: %v", err)
	}

	wantZips := map[string]map[string]string{
		"archive/radar/PHL-2026-08.zip": {
			"PHL/2026-08-01T00:00:00Z.gob": "phl-aug-1",
			"PHL/2026-08-15T12:00:00Z.gob": "phl-aug-2",
		},
		"archive/radar/PHL-2026-09.zip": {
			"PHL/2026-09-01T00:00:00Z.gob": "phl-sep-1",
		},
		"archive/radar/ZNY-2026-08.zip": {
			"ZNY/2026-08-02T05:00:00Z.gob": "zny-aug-1",
		},
	}

	for zipPath, wantEntries := range wantZips {
		raw, ok := sb.objects[zipPath]
		if !ok {
			t.Fatalf("missing repacked zip %s", zipPath)
		}
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatalf("open %s: %v", zipPath, err)
		}
		got := make(map[string]string)
		for _, f := range zr.File {
			if f.Method != zip.Store {
				t.Errorf("%s (%s): method = %d, want Store", zipPath, f.Name, f.Method)
			}
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			got[f.Name] = string(b)
		}
		if !maps.Equal(got, wantEntries) {
			t.Errorf("%s entries = %v, want %v", zipPath, got, wantEntries)
		}
	}

	// Rerunning repack should skip already-complete zips (no extra stores).
	storesBefore := len(sb.log)
	if err := repackRadarThrough(sb, false, now); err != nil {
		t.Fatalf("second repack failed: %v", err)
	}
	if len(sb.log) != storesBefore {
		t.Errorf("second repack wrote %d objects, want 0", len(sb.log)-storesBefore)
	}

	// Verify should succeed on intact zips.
	if err := repackRadarThrough(sb, true, now); err != nil {
		t.Fatalf("verify failed: %v", err)
	}

	// Replace a zip with a valid zip containing same-length different bytes
	// (valid internal ZIP CRC32, matching name and size) and confirm -verify
	// catches the CRC32C content mismatch against archive/WX/.
	origZip := sb.objects["archive/radar/ZNY-2026-08.zip"]
	sb.objects["archive/radar/ZNY-2026-08.zip"] = makeTestZip(t, map[string][]byte{
		"ZNY/2026-08-02T05:00:00Z.gob": []byte("DIFFERENT"), // same 9-byte length as "zny-aug-1"
	})
	if err := repackRadarThrough(sb, true, now); err == nil {
		t.Error("verify did not catch same-length wrong-content entry")
	}

	// Corrupt a byte inside the original zip payload and confirm -verify also
	// catches internal ZIP CRC corruption.
	corrupted := bytes.Clone(origZip)
	idx := bytes.Index(corrupted, []byte("zny-aug-1"))
	if idx < 0 {
		t.Fatal("could not locate payload in uncompressed zip")
	}
	corrupted[idx] = 'X'
	sb.objects["archive/radar/ZNY-2026-08.zip"] = corrupted
	if err := repackRadarThrough(sb, true, now); err == nil {
		t.Error("verify did not catch corrupted ZIP CRC")
	}
}
