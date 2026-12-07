// util/fs_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"io/fs"
	"slices"
	"testing"
	"testing/fstest"
)

func TestOverlayFS(t *testing.T) {
	o := overlayFS{
		base: fstest.MapFS{
			"scenarios/abe.json":          {Data: []byte("base abe")},
			"scenarios/n90.json":          {Data: []byte("base n90")},
			"configurations/ZNY/N90.json": {Data: []byte("base N90 config")},
		},
		overlay: fstest.MapFS{
			"scenarios/N90.json":          {Data: []byte("overlay n90")},
			"scenarios/new.json":          {Data: []byte("overlay new")},
			"configurations/zny/n90.json": {Data: []byte("overlay N90 config")},
		},
		opened: &pathSet{},
	}

	for path, want := range map[string]string{
		"scenarios/abe.json":          "base abe",
		"scenarios/n90.json":          "overlay n90",
		"scenarios/N90.json":          "overlay n90",
		"scenarios/new.json":          "overlay new",
		"configurations/ZNY/N90.json": "overlay N90 config",
	} {
		if b, err := fs.ReadFile(o, path); err != nil {
			t.Errorf("%s: %v", path, err)
		} else if string(b) != want {
			t.Errorf("%s: got %q, want %q", path, b, want)
		}
	}

	// Replaced files and directories keep the base's spelling.
	var paths []string
	err := fs.WalkDir(o, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			paths = append(paths, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"configurations/ZNY/N90.json", "scenarios/abe.json", "scenarios/n90.json", "scenarios/new.json"}
	if !slices.Equal(paths, want) {
		t.Errorf("walk found %v, want %v", paths, want)
	}

	fi, err := o.Stat("scenarios/n90.json")
	if err != nil {
		t.Fatal(err)
	}
	if fi.Name() != "n90.json" || fi.Size() != int64(len("overlay n90")) {
		t.Errorf("Stat gave %q with size %d, want the overlay's n90.json", fi.Name(), fi.Size())
	}

	if _, err := o.Open("scenarios/missing.json"); err == nil {
		t.Error("opened a file in neither file system")
	}
}
