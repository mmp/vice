// scenario/load_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/util"
)

// TestLoadResources checks that the scenarios and facility configurations
// in the resources load without errors. Without it, a broken one is only
// caught when vice is launched.
func TestLoadResources(t *testing.T) {
	db.InitDB()
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	var e util.ErrorLogger
	Load(util.GetResourcesFS(), &e, lg)
	if e.HaveErrors() {
		t.Fatalf("loading the resources:\n%s", e.String())
	}
}

// oneFacilityFS is the resources with only one facility's scenario file in
// them, since loading all of them takes seconds. It has no briefs, because a
// brief for a facility without scenarios is an error.
type oneFacilityFS struct {
	fs.StatFS
	scenarioFile string
}

func (o oneFacilityFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(o.StatFS, name)
	return slices.DeleteFunc(entries, func(e fs.DirEntry) bool {
		return name == "briefs" || (name == "scenarios" && e.Name() != o.scenarioFile)
	}), err
}

// TestLoadRereadsFacilityConfigs checks that every Load reads the facility
// configurations afresh, so that a reload picks up a file that was added to
// or removed from the overlay directory since the last one just as it does
// an edited file. The overlay's file is named in lowercase to check that it
// still replaces configurations/ZNY/ABE.json.
func TestLoadRereadsFacilityConfigs(t *testing.T) {
	db.InitDB()
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	installed, err := fs.ReadFile(util.GetResourcesFS(), "configurations/ZNY/ABE.json")
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(installed, &config); err != nil {
		t.Fatal(err)
	}
	config["disable_tfr_restriction_areas"] = json.RawMessage("true")
	contents, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	overlay := t.TempDir()
	if err := os.MkdirAll(filepath.Join(overlay, "configurations", "zny"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "configurations", "zny", "abe.json"), contents, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { util.SetResourcesOverlay("") })

	// The tables' hash follows the files' contents.
	hashes := make(map[string]string)
	tfrAreasDisabled := func(overlayDir string) bool {
		util.SetResourcesOverlay(overlayDir)
		var e util.ErrorLogger
		tables := Load(oneFacilityFS{util.GetResourcesFS(), "abe.json"}, &e, lg)
		if e.HaveErrors() {
			t.Fatalf("unexpected errors: %s", e.String())
		}
		if h, ok := hashes[overlayDir]; ok && h != tables.Hash {
			t.Errorf("the hash of unchanged scenario files changed")
		}
		hashes[overlayDir] = tables.Hash
		for _, sg := range tables.Groups["ABE"] {
			return sg.FacilityConfig.DisableTFRRestrictionAreas
		}
		t.Fatal("no ABE scenario groups")
		return false
	}

	if tfrAreasDisabled("") {
		t.Fatal("the installed ABE configuration already disables TFR restriction areas")
	}
	if !tfrAreasDisabled(overlay) {
		t.Error("an overlay set after a load wasn't used")
	}
	if unread, err := util.UnreadOverlayFiles(); err != nil || len(unread) > 0 {
		t.Errorf("the load didn't read %v from the overlay (%v)", unread, err)
	}
	if tfrAreasDisabled("") {
		t.Error("an overlay was still used after it was removed")
	}
	if hashes[""] == "" || hashes[""] == hashes[overlay] {
		t.Errorf("hash %q without the overlay and %q with it: want two different hashes", hashes[""], hashes[overlay])
	}
}
