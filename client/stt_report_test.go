// client/stt_report_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import "testing"

// The recognizer's samples are the microphone's over 32768. A report has the
// microphone's.
func TestPCM16(t *testing.T) {
	for v := -32768; v <= 32767; v++ {
		if got := pcm16([]float32{float32(v) / 32768})[0]; got != int16(v) {
			t.Fatalf("%d became %d", v, got)
		}
	}
	if got := pcm16([]float32{1, 2, -2}); got[0] != 32767 || got[1] != 32767 || got[2] != -32768 {
		t.Errorf("samples out of range became %v", got)
	}
}
