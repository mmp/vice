// platform/audio/silence_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package audio

import (
	"slices"
	"testing"
	"time"
)

// square returns a square wave with the given amplitude and offset.
func square(d time.Duration, amplitude, offset int16) []int16 {
	s := make([]int16, d*InputSampleRate/time.Second)
	for i := range s {
		s[i] = offset + amplitude
		if i/8%2 == 1 {
			s[i] = offset - amplitude
		}
	}
	return s
}

func TestEndsInSilence(t *testing.T) {
	const ms = time.Millisecond
	const required = 160 * ms

	for _, tc := range []struct {
		name               string
		background, speech int16
		offset             int16
		trailing           time.Duration
		expect             bool
	}{
		{"digital silence", 0, 4000, 0, 200 * ms, true},
		{"soft speaker", 4, 200, 0, 200 * ms, true},
		{"constant offset", 4, 200, 2000, 200 * ms, true},
		{"noisy microphone", 800, 4000, 0, 200 * ms, true},
		{"still talking", 10, 4000, 0, 0, false},
		{"still talking over noise", 800, 4000, 0, 0, false},
		{"too short a silence", 10, 4000, 0, 120 * ms, false},
		{"nothing but digital silence", 0, 0, 0, 200 * ms, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			samples := slices.Concat(
				square(300*ms, tc.background, tc.offset),
				square(1500*ms, tc.speech, tc.offset),
				square(tc.trailing, tc.background, tc.offset))
			if got := EndsInSilence(samples, required); got != tc.expect {
				t.Errorf("got %v, expected %v", got, tc.expect)
			}
		})
	}

	if EndsInSilence(square(100*ms, 0, 0), required) {
		t.Error("a recording shorter than the silence cannot end in it")
	}
	if EndsInSilence(nil, required) {
		t.Error("an empty recording cannot end in silence")
	}
}

func TestMeasureReception(t *testing.T) {
	for _, tc := range []struct {
		name               string
		background, speech int16
		offset             int16
		expect             Reception
	}{
		{"digital silence", 0, 0, 0, ReceivedNothing},
		{"muted with a constant offset", 1, 1, 2000, ReceivedNothing},
		{"room noise", 20, 20, 0, ReceivedBackground},
		{"speech lost in loud noise", 2000, 4000, 0, ReceivedBackground},
		{"soft speaker", 1, 13, 0, ReceivedSpeech},
		{"speaker over noise", 800, 4000, 0, ReceivedSpeech},
		{"noise gate", 0, 4000, 0, ReceivedSpeech},
	} {
		t.Run(tc.name, func(t *testing.T) {
			samples := slices.Concat(
				square(300*time.Millisecond, tc.background, tc.offset),
				square(1500*time.Millisecond, tc.speech, tc.offset),
				square(200*time.Millisecond, tc.background, tc.offset))
			if got := MeasureReception(samples); got != tc.expect {
				t.Errorf("got %v, expected %v", got, tc.expect)
			}
		})
	}

	if got := MeasureReception(nil); got != ReceivedNothing {
		t.Errorf("empty recording: got %v, expected %v", got, ReceivedNothing)
	}
}

func BenchmarkEndsInSilence(b *testing.B) {
	samples := square(10*time.Second, 4000, 0)
	for b.Loop() {
		EndsInSilence(samples, 160*time.Millisecond)
	}
}
