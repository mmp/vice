// platform/audio/silence.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package audio

import (
	"slices"
	"time"

	"github.com/mmp/vice/math"
)

// silenceFrame is the number of samples in each frame whose level is
// measured (16ms at InputSampleRate).
const silenceFrame = 256

// EndsInSilence returns whether at least the last d of a transmission
// recorded at InputSampleRate is quiet. Microphone levels and background
// noise vary too much for a fixed threshold, so a frame is judged against
// the transmission's own speech and background levels.
func EndsInSilence(samples []int16, d time.Duration) bool {
	nsilent := int(d * InputSampleRate / time.Second)
	if len(samples) < max(nsilent, silenceFrame) {
		return false
	}

	// The frames line up with the end of the recording.
	samples = samples[len(samples)%silenceFrame:]
	var levels []float32
	for frame := range slices.Chunk(samples, silenceFrame) {
		levels = append(levels, rmsLevel(frame))
	}

	sorted := slices.Sorted(slices.Values(levels))
	speech := sorted[95*(len(sorted)-1)/100]
	background := sorted[(len(sorted)-1)/10]
	// Quiet is within 8dB of the background, but at least 12dB below speech;
	// anything 25dB below speech is always quiet.
	quiet := math.Clamp(2.5*background, speech/18, speech/4)

	nframes := (nsilent + silenceFrame - 1) / silenceFrame
	return !slices.ContainsFunc(levels[len(levels)-nframes:], func(l float32) bool { return l > quiet })
}

// rmsLevel returns the root mean square of the samples, not counting any
// constant offset that the microphone adds.
func rmsLevel(samples []int16) float32 {
	var sum, sumSq int64
	for _, s := range samples {
		sum += int64(s)
		sumSq += int64(s) * int64(s)
	}
	n := int64(len(samples))
	return math.Sqrt(float32(n*sumSq-sum*sum)) / float32(n)
}
