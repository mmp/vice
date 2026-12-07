// cmd/sttreview/category_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"testing"

	"github.com/mmp/vice/speech/stt"
)

func TestCommandShape(t *testing.T) {
	ac := stt.Aircraft{
		Callsign:            "AAL123",
		Fixes:               map[string]string{"mysh": "MYSHN", "camrn": "CAMRN", "rn": "RN"},
		CandidateApproaches: map[string]string{"ILS Runway 22L": "I22L"},
	}
	for cmd, want := range map[string]string{
		"CMYSHN/A62":   "C<fix>/A#",
		"CCAMRN/A30+":  "C<fix>/A#+",
		"S170/UCAMRN":  "S#/U<fix>",
		"ACAMRN/CI22L": "A<fix>/C<appr>",
		"EI22L":        "E<appr>",
		"EVA25L":       "EVA#",
		"DVS":          "DVS",
		"SQ1234":       "SQ#",
		"ATIS/Q":       "ATIS/<letter>",
	} {
		if got := commandShape(cmd, ac); got != want {
			t.Errorf("%s: got %s, want %s", cmd, got, want)
		}
	}
}
