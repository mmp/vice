// aviation/holds_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"testing"

	"github.com/mmp/vice/math"
)

func TestHoldEntry(t *testing.T) {
	for _, tc := range []struct {
		name         string
		turn         TurnDirection
		headingToFix math.MagneticHeading
		want         HoldEntry
	}{
		{
			name:         "right direct",
			turn:         TurnRight,
			headingToFix: 100,
			want:         HoldEntryDirect,
		},
		{
			name:         "right parallel",
			turn:         TurnRight,
			headingToFix: 330,
			want:         HoldEntryParallel,
		},
		{
			name:         "right teardrop",
			turn:         TurnRight,
			headingToFix: 250,
			want:         HoldEntryTeardrop,
		},
		{
			name:         "left direct",
			turn:         TurnLeft,
			headingToFix: 20,
			want:         HoldEntryDirect,
		},
		{
			name:         "left parallel",
			turn:         TurnLeft,
			headingToFix: 220,
			want:         HoldEntryParallel,
		},
		{
			name:         "left teardrop",
			turn:         TurnLeft,
			headingToFix: 310,
			want:         HoldEntryTeardrop,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hold := Hold{InboundCourse: 90, TurnDirection: tc.turn}
			if got := hold.Entry(tc.headingToFix); got != tc.want {
				t.Fatalf("Entry(%v) = %v, want %v", tc.headingToFix, got, tc.want)
			}
		})
	}
}

func TestProcedureTurnLegLimit(t *testing.T) {
	for _, tc := range []struct {
		pt          ProcedureTurn
		appr        ApproachType
		nm, minutes float32
	}{
		{ProcedureTurn{NmLimit: 6}, ILSApproach, 6, 0},
		{ProcedureTurn{MinuteLimit: 2}, RNAVApproach, 0, 2},
		{ProcedureTurn{}, ILSApproach, 0, 1},
		{ProcedureTurn{}, LocalizerApproach, 0, 1},
		{ProcedureTurn{}, VORApproach, 0, 1},
		{ProcedureTurn{}, LDAApproach, 0, 1},
		{ProcedureTurn{}, NDBApproach, 0, 1},
		{ProcedureTurn{NmLimit: 6}, LDAApproach, 6, 0},
		{ProcedureTurn{MinuteLimit: 2}, NDBApproach, 0, 2},
		{ProcedureTurn{}, RNAVApproach, 4, 0},
		{ProcedureTurn{}, VisualApproach, 0, 0},
	} {
		nm, minutes := tc.pt.LegLimit(tc.appr)
		if nm != tc.nm || minutes != tc.minutes {
			t.Errorf("%+v %v: got %v nm, %v minutes; want %v, %v", tc.pt, tc.appr, nm, minutes, tc.nm, tc.minutes)
		}
	}
}
