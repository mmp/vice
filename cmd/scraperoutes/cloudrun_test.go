// cmd/scraperoutes/cloudrun_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"path"
	"path/filepath"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
)

// A task's results replace what the database holds for a pair unless that was
// fetched more recently--by a local run while the tasks were at it, say.
func TestMergeResults(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "db.json")
	writeRouteSets(dbPath, map[string]av.ScrapedRouteSet{
		"KSFO-KPDX": {Updated: "2026-01-01"},
		"KSFO-KLAX": {Updated: "2026-03-01", Routes: []av.ScrapedRoute{{Route: "NEWER", Count: 9}}},
		"KSFO-KSEA": {Updated: "2026-01-01"},
	})
	writePlan(dir, []pair{{from: "KSFO", to: "KPDX"}, {from: "KSFO", to: "KLAX"}, {from: "KSFO", to: "KSAN"}},
		time.Second)
	if err := (dirShared(dir)).write(path.Join(resultsDir, "task-000.json"), []byte(`{
		"KSFO-KPDX": {"updated": "2026-02-01", "routes": [{"route": "FETCHED", "count": 5}]},
		"KSFO-KLAX": {"updated": "2026-02-01", "routes": [{"route": "OLDER", "count": 5}]}
	}`)); err != nil {
		t.Fatal(err)
	}

	mergeResults(dir, dbPath, false)

	sets := readRouteSets(dbPath)
	for key, want := range map[string]string{"KSFO-KPDX": "FETCHED", "KSFO-KLAX": "NEWER", "KSFO-KSEA": ""} {
		var got string
		if routes := sets[key].Routes; len(routes) > 0 {
			got = routes[0].Route
		}
		if got != want {
			t.Errorf("%s: route %q, want %q", key, got, want)
		}
	}
}
