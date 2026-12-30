// cmd/wxpackage/main_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"testing"
	"time"
)

func TestPackageDateRange(t *testing.T) {
	now := time.Date(2026, time.December, 30, 14, 30, 0, 0, time.UTC)

	// Default: one year before now (UTC midnight) through now.
	start, end, err := packageDateRange(now, "", "")
	if err != nil {
		t.Fatal(err)
	}
	wantStart := time.Date(2025, time.December, 30, 0, 0, 0, 0, time.UTC)
	if !start.Equal(wantStart) || !end.Equal(now) {
		t.Errorf("default = [%v, %v], want [%v, %v]", start, end, wantStart, now)
	}

	// Explicit -since.
	start, end, err = packageDateRange(now, "", "2026-02-01")
	if err != nil {
		t.Fatal(err)
	}
	wantStart = time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC)
	if !start.Equal(wantStart) || !end.Equal(now) {
		t.Errorf("-since = [%v, %v], want [%v, %v]", start, end, wantStart, now)
	}

	// Explicit -dates.
	start, end, err = packageDateRange(now, "2025-08-01/2025-09-01", "")
	if err != nil {
		t.Fatal(err)
	}
	wantStart = time.Date(2025, time.August, 1, 0, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2025, time.September, 1, 0, 0, 0, 0, time.UTC)
	if !start.Equal(wantStart) || !end.Equal(wantEnd) {
		t.Errorf("-dates = [%v, %v], want [%v, %v]", start, end, wantStart, wantEnd)
	}

	// Mutually exclusive flags.
	if _, _, err := packageDateRange(now, "2025-08-01/2025-09-01", "2025-08-01"); err == nil {
		t.Error("expected error when both -dates and -since are set")
	}
}
