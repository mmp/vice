// wx/manifest_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"slices"
	"testing"
	"time"
)

func TestManifestFilter(t *testing.T) {
	t0 := time.Date(2025, time.June, 1, 0, 0, 0, 0, time.UTC)
	cutoff := time.Date(2025, time.December, 30, 0, 0, 0, 0, time.UTC)
	t1 := time.Date(2025, time.December, 30, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)

	m, err := MakeManifestFromMap(map[string][]time.Time{
		"OLD":  {t0},
		"BOTH": {t0, t1, t2},
		"NEW":  {t1, t2},
	})
	if err != nil {
		t.Fatal(err)
	}

	filtered, changed, err := m.Filter(func(tm time.Time) bool { return !tm.Before(cutoff) })
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Error("expected changed=true when older timestamps were dropped")
	}
	if _, ok := filtered.GetTimestamps("OLD"); ok {
		t.Error("OLD should be omitted when all its timestamps are dropped")
	}
	for _, fac := range []string{"BOTH", "NEW"} {
		got, ok := filtered.GetTimestamps(fac)
		if !ok || !slices.EqualFunc(got, []time.Time{t1, t2}, time.Time.Equal) {
			t.Errorf("%s: got %v, want [%v %v]", fac, got, t1, t2)
		}
	}

	// Filtering again with the same predicate should report no change.
	_, changed, err = filtered.Filter(func(tm time.Time) bool { return !tm.Before(cutoff) })
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Error("expected changed=false when nothing was dropped")
	}
}
