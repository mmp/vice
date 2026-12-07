// speech/stt/inspect_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"testing"
)

func TestReadWords(t *testing.T) {
	for _, tt := range []struct {
		transcript string
		words      int
		kind       WordKind
		value      int
	}{
		{"8 thousand", 1, WordAltitude, 80},
		{"one two thousand five hundred", 1, WordAltitude, 125},
		{"2 7 0", 1, WordNumber, 270},
		{"heading 2 7 0", 2, WordPlain, 0},
	} {
		words := ReadWords(tt.transcript)
		if len(words) != tt.words || words[0].Kind != tt.kind || words[0].Value != tt.value {
			t.Errorf("ReadWords(%q) = %+v, want %d words starting with kind %d value %d", tt.transcript, words, tt.words,
				tt.kind, tt.value)
		}
	}
}
