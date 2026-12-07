// cmd/vice/wxpicker_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"testing"
	"time"
)

func TestValidateAndAdjustDatePreservesTime(t *testing.T) {
	loc := newYork(t)
	clock := airportClock{loc: loc, local: true}
	validDays := localDays(loc, time.May, 5, 6)

	// A date on a valid day is left alone.
	date := time.Date(2026, time.May, 5, 9, 30, 0, 0, loc).UTC()
	if validateAndAdjustDate(&date, clock, validDays) {
		t.Errorf("date on a valid day was adjusted to %v", date)
	}

	// One on an invalid day moves to the nearest valid day at the same time
	// of day.
	date = time.Date(2026, time.May, 9, 9, 30, 0, 0, loc).UTC()
	if !validateAndAdjustDate(&date, clock, validDays) {
		t.Error("date on an invalid day was not adjusted")
	}
	if expected := time.Date(2026, time.May, 6, 9, 30, 0, 0, loc); !date.Equal(expected) {
		t.Errorf("got %v, expected %v", date, expected)
	}
}
