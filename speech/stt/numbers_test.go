// speech/stt/numbers_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"testing"
)

// longestNumber returns the digits of the reading of the transcript as a
// number that takes in the most words, preferring the best supported.
func longestNumber(transcript string) string {
	d := newDecoding(thePhraseology(), tokenize(transcript), nil)
	var best numberReading
	for _, r := range d.readNumbers(0) {
		if r.end > best.end || r.end == best.end && r.evidence > best.evidence {
			best = r
		}
	}
	return best.digits
}

func TestReadNumbers(t *testing.T) {
	for _, tt := range []struct{ transcript, expected string }{
		{"tree fower too", "342"},
		{"two seven zero", "270"},
		{"two seventy", "270"},
		{"seventy three ten", "7310"},
		{"30 11", "3011"},
		{"two hundred", "200"},
		{"zero two zero", "020"},
		// "Niner" written as "nine or".
		{"two nine or zero", "290"},
		// "One" heard as "and" between digits.
		{"two and zero", "210"},
		// A word between digits that is no number at all.
		{"one ah nine zero", "190"},
		// The second number replaces the first.
		{"two seven zero correction two niner zero", "290"},
		// "Hundred" stands for the digits that follow it.
		{"two hundred ten", "210"},
		{"two hundred seventy five", "275"},
		{"one hundred seven zero", "170"},
		// A letter and two small words are not number words.
		{"i two zero zero", ""},
		{"at in two nine zero", ""},
		{"heading", ""},
	} {
		if got := longestNumber(tt.transcript); got != tt.expected {
			t.Errorf("number in %q = %q, want %q", tt.transcript, got, tt.expected)
		}
	}
}
