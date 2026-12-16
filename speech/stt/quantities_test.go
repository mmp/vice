// speech/stt/quantities_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"slices"
	"strings"
	"testing"
)

func TestQuantities(t *testing.T) {
	t.Parallel()

	jet := Aircraft{Altitude: 10000, State: "arrival", AircraftType: "B738"}
	for _, tt := range []struct{ words, expected string }{
		// Flight levels.
		{"climb and maintain flight level three five zero", "C350"},
		{"climb and maintain flight level one minor zero", "C190"},
		{"climb and maintain flight level one landing zero", "SAYAGAIN/ALTITUDE"},
		// Squawk codes are four digits.
		{"squawk one two zero zero", "SQ1200"},
		{"squawk 7700", "SQ7700"},
		{"squawk one two", "AGAIN"},
		// A turn by degrees needs "degrees" or the number before the side.
		{"turn 20 degrees left", "T20L"},
		{"turn 30 right", "T30R"},
		{"turn left 15 degrees", "T15L"},
		{"turn left 15", "L150"},
		// Frequencies.
		{"contact tower 123 point 45", "TO/123450"},
		{"contact tower 118 point 9", "TO/118900"},
		{"contact tower 120 point 0", "TO/120000"},
		{"contact tower 118 point 09", "TO/118090"},
		{"contact tower 12 point 5", "TO"},
		// A distance and direction from a fix.
		{"cross one five miles southwest of rosly at one one thousand", "CROSLY/15SW/A110"},
	} {
		ac := jet
		ac.Fixes = map[string]string{"rosly": "ROSLY"}
		if got := decodeFor(ac, tt.words); got != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.words, got, tt.expected)
		}
	}
}

// TestSecondAltitude checks that an altitude said twice in a transmission
// is given once, and that a different one said in full with its verb
// replaces the first.
func TestSecondAltitude(t *testing.T) {
	t.Parallel()

	departure := Aircraft{Altitude: 5000, State: "departure", AircraftType: "B738"}
	arrival := Aircraft{Altitude: 8000, State: "arrival", AircraftType: "B738",
		CandidateApproaches: map[string]string{"ILS Runway 26": "I26"}}
	for _, tt := range []struct {
		ac              Aircraft
		words, expected string
	}{
		{departure, "climb and maintain one five thousand climb and maintain one five thousand", "C150"},
		// Climbing via the SID assigns no altitude, so one may come with it.
		{departure, "climb via the SID climb and maintain one five thousand", "CVS C150"},
		{arrival, "descend and maintain five thousand maintain five thousand until established cleared ils runway two six",
			"D50 CI26"},
		{arrival, "descend and maintain five thousand ah let's make it descend and maintain three thousand", "D30"},
		{arrival, "descend and maintain four thousand descend and maintain three thousand", "D30"},
		{arrival, "maintain six thousand maintain four thousand until established cleared ils runway two six",
			"A40 CI26"},
		// Neither a stray number nor a misheard speed is an altitude said
		// in full.
		{arrival, "descend and maintain four thousand three thousand", "D40"},
		{arrival, "descend and maintain three thousand maintain one zero knots", "D30 SAYAGAIN/SPEED"},
	} {
		if got := decodeFor(tt.ac, tt.words); got != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.words, got, tt.expected)
		}
	}
}

// TestThousandsAreNotSpeeds checks that a number said before "thousand" or
// "hundred" is never read as a speed, even where an altitude cannot be read.
func TestThousandsAreNotSpeeds(t *testing.T) {
	t.Parallel()

	departure := Aircraft{Altitude: 5000, State: "departure", AircraftType: "B738"}
	arrival := Aircraft{Altitude: 8000, State: "arrival", AircraftType: "B738"}
	for _, tt := range []struct {
		ac    Aircraft
		words string
	}{
		{arrival, "descend and maintain four thousand maintain two five thousand"},
		{departure, "climb via the sid maintain one five thousand"},
		{arrival, "maintain speed two five thousand"},
		{arrival, "speed one five hundred"},
	} {
		got := decodeFor(tt.ac, tt.words)
		if slices.ContainsFunc(strings.Fields(got), func(cmd string) bool {
			return len(cmd) > 1 && cmd[0] == 'S' && cmd[1] >= '0' && cmd[1] <= '9'
		}) {
			t.Errorf("%q: got %q, which assigns a speed", tt.words, got)
		}
	}
}
