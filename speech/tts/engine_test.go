// speech/tts/engine_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package tts

import (
	"testing"

	"github.com/mmp/vice/math"
)

// TestKokoroTempo checks that kokoroTempo passes through the measured
// tempos and never slows down as the requested speed goes up.
func TestKokoroTempo(t *testing.T) {
	for _, m := range kokoroTempos {
		if got := kokoroTempo(m.speed); math.Abs(got-m.tempo) > 1e-5 {
			t.Errorf("speed %.2f: got tempo %.4f, want %.4f", m.speed, got, m.tempo)
		}
	}

	prev := kokoroTempo(0.7)
	for speed := float32(0.71); speed <= 3; speed += 0.01 {
		tempo := kokoroTempo(speed)
		if tempo < prev {
			t.Errorf("tempo drops from %.4f to %.4f at speed %.2f", prev, tempo, speed)
		}
		prev = tempo
	}
}
