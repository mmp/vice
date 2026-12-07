// util/resources_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestLoadResourceBytesDoesNotOverallocate guards the uncompressed path
// against going back through io.ReadAll, whose doubling buffer holds a second
// copy of the file and leaves slack in the result. That costs over a gigabyte
// of transient heap for the speech models.
func TestLoadResourceBytesDoesNotOverallocate(t *testing.T) {
	// Big enough that io.ReadAll's doubling overshoots by kilobytes;
	// a couple-KB file lands within a few bytes either way.
	const path = "airport_artccs.json"

	want, err := fs.Stat(GetResourcesFS(), path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}

	b := LoadResourceBytes(path)
	if int64(len(b)) != want.Size() {
		t.Errorf("%s: got %d bytes, want %d", path, len(b), want.Size())
	}
	// fs.ReadFile allocates one spare byte to see EOF; a growing buffer
	// overshoots by a fraction of the file size, which for a model is
	// tens of megabytes.
	if cap(b) > len(b)+64 {
		t.Errorf("%s: cap %d exceeds len %d; the file was copied through a growing buffer",
			path, cap(b), len(b))
	}
}

func TestMirrorResourceDirs(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "Configurations"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := MirrorResourceDirs(dir); err != nil {
		t.Fatal(err)
	}

	for _, d := range []string{"videomaps", "briefs/ZNY", "traffic/timetables", "Configurations/ZNY"} {
		if !IsDir(filepath.Join(dir, filepath.FromSlash(d))) {
			t.Errorf("%s wasn't created", d)
		}
	}
	if IsDir(filepath.Join(dir, "models")) {
		t.Error("models was mirrored")
	}

	// A directory that already exists with its name in a different case is
	// used rather than having a second copy made.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(FilterSlice(entries, func(e os.DirEntry) bool { return strings.EqualFold(e.Name(), "configurations") })); n != 1 {
		t.Errorf("%d configurations directories, want 1", n)
	}

	// An overlay directory that has been removed isn't made again.
	gone := filepath.Join(t.TempDir(), "gone")
	if err := MirrorResourceDirs(gone); err == nil {
		t.Error("no error for a missing overlay directory")
	}
	if _, err := os.Stat(gone); err == nil {
		t.Error("the missing overlay directory was made")
	}
}

func TestUnreadOverlayFiles(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"scenarios/abe.json", "scenarios/n90.jsn", "scenario/n90.json",
		"scenarios/abe.json~", "scenarios/#abe.json#", ".DS_Store", ".git/config"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	SetResourcesOverlay(dir)
	t.Cleanup(func() { SetResourcesOverlay("") })

	if _, err := fs.ReadFile(GetResourcesFS(), "scenarios/ABE.json"); err != nil {
		t.Fatal(err)
	}
	// Listing a directory doesn't read the files in it.
	if _, err := fs.ReadDir(GetResourcesFS(), "scenarios"); err != nil {
		t.Fatal(err)
	}

	unread, err := UnreadOverlayFiles()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"scenario/n90.json", "scenarios/n90.jsn"}; !slices.Equal(unread, want) {
		t.Errorf("unread files %v, want %v", unread, want)
	}
}
