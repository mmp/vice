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

	levels := frameLevels(samples)
	speech, background := speechAndBackground(levels)
	// Quiet is within 8dB of the background, but at least 12dB below speech;
	// anything 25dB below speech is always quiet.
	quiet := math.Clamp(2.5*background, speech/18, speech/4)

	nframes := (nsilent + silenceFrame - 1) / silenceFrame
	return !slices.ContainsFunc(levels[len(levels)-nframes:], func(l float32) bool { return l > quiet })
}

// Reception is what the microphone picked up during a transmission.
type Reception int

const (
	// ReceivedNothing means that there was no sound, not even the faint
	// noise of a working microphone.
	ReceivedNothing Reception = iota
	// ReceivedBackground means that nothing stood out from the background
	// noise.
	ReceivedBackground
	// ReceivedSpeech means that something stood out from the background
	// noise as speech does.
	ReceivedSpeech
)

// MeasureReception returns what the microphone picked up in a transmission
// recorded at InputSampleRate. Speech is judged only against the
// background, because the recognizer understands a quiet voice as long as
// the background is quieter still.
func MeasureReception(samples []int16) Reception {
	// A muted or blocked microphone can still give samples that are a few
	// steps from a constant.
	const deadRange = 6
	if len(samples) < silenceFrame || int(slices.Max(samples))-int(slices.Min(samples)) <= deadRange {
		return ReceivedNothing
	}
	// The recognizer seldom understands speech less than 9dB above the
	// background.
	if speech, background := speechAndBackground(frameLevels(samples)); speech <= 2.8*background {
		return ReceivedBackground
	}
	return ReceivedSpeech
}

// frameLevels returns the level of each frame of the samples. The frames
// line up with the end of the samples.
func frameLevels(samples []int16) []float32 {
	var levels []float32
	for frame := range slices.Chunk(samples[len(samples)%silenceFrame:], silenceFrame) {
		levels = append(levels, rmsLevel(frame))
	}
	return levels
}

// speechAndBackground returns the levels of the speech and of the
// background noise in a transmission with the given frame levels.
func speechAndBackground(levels []float32) (speech, background float32) {
	sorted := slices.Sorted(slices.Values(levels))
	return sorted[95*(len(sorted)-1)/100], sorted[(len(sorted)-1)/10]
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
