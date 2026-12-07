// speech/stt/tokens_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"slices"
	"testing"
)

func TestTokenize(t *testing.T) {
	for _, tt := range []struct {
		transcript string
		expected   []string
	}{
		{"American 123", []string{"american", "123"}},
		{"turn left, disregard. Turn right", []string{"turn", "left", "disregard", "turn", "right"}},
		{"1-1-thousand", []string{"1", "1", "thousand"}},
		{"@ cameron descend", []string{"at", "cameron", "descend"}},
		{"alaska8383", []string{"alaska", "8383"}},
		{"runway 22L", []string{"runway", "22", "left"}},
		{"Lufthansa 4WJ", []string{"lufthansa", "4", "w", "j"}},
		{"tower 118.7", []string{"tower", "118", "point", "7"}},
		{"eleven o'clock", []string{"eleven", "oclock"}},
		{"Allegéne two", []string{"allegene", "two"}},
		{"", nil},
		// A loop of the recognizer collapses...
		{"x ray x ray x ray jet", []string{"x", "ray", "jet"}},
		// ...but repeated digits are content, spelled out or not.
		{"november three three three mike echo", []string{"november", "three", "three", "three", "mike", "echo"}},
		{"november 3 3 3 mike echo", []string{"november", "3", "3", "3", "mike", "echo"}},
	} {
		if got := tokenTexts(tokenize(tt.transcript)); !slices.Equal(got, tt.expected) && len(got)+len(tt.expected) > 0 {
			t.Errorf("tokenize(%q) = %v, want %v", tt.transcript, got, tt.expected)
		}
	}
}
