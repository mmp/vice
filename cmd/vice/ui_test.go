// cmd/vice/ui_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"slices"
	"testing"

	"github.com/mmp/vice/platform/audio"
)

func TestMicMonitor(t *testing.T) {
	tone := func(n int, amplitude int16) []int16 {
		s := make([]int16, n)
		for i := range s {
			s[i] = amplitude
			if i/8%2 == 1 {
				s[i] = -amplitude
			}
		}
		return s
	}
	const second = audio.InputSampleRate
	recordings := map[rune][]int16{
		'0': tone(2*second, 0),
		'b': tone(2*second, 20),
		's': slices.Concat(tone(second/2, 20), tone(second, 2000), tone(second/2, 20)),
		'.': tone(second/4, 0), // a tap of the key
	}

	for _, tc := range []struct {
		name          string
		transmissions string // '|' changes the microphone
		warnings      []int  // indices in transmissions
	}{
		{"working", "ssssss", nil},
		{"no sound", "00", []int{1}},
		{"only background", "bbb", []int{2}},
		{"background, then no sound", "bb0", []int{2}},
		{"speech in between", "0sbbs0", nil},
		{"taps do not count", "0...0", []int{4}},
		{"only taps", "......", nil},
		{"warns once", "000000", []int{1}},
		{"warns again after speech", "00s00", []int{1, 4}},
		{"warns again for another microphone", "00|00", []int{1, 4}},
		{"changed in time", "0|0s", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m micMonitor
			mic := "a"
			var warnings []int
			for i, c := range tc.transmissions {
				if c == '|' {
					mic = "b"
				} else if _, warn := m.add(mic, recordings[c]); warn {
					warnings = append(warnings, i)
				}
			}
			if !slices.Equal(warnings, tc.warnings) {
				t.Errorf("got warnings at %v, expected %v", warnings, tc.warnings)
			}
		})
	}
}
