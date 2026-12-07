// aviation/aviation_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"testing"
)

func TestFrequencyFormat(t *testing.T) {
	type FS struct {
		f Frequency
		s string
	}

	for _, fs := range []FS{{f: Frequency(121900), s: "121.900"},
		{f: Frequency(130050), s: "130.050"},
		{f: Frequency(128000), s: "128.000"},
	} {
		if fs.f.String() != fs.s {
			t.Errorf("Frequency String() %q; expected %q", fs.f.String(), fs.s)
		}
	}
}

func TestFormatAltitude(t *testing.T) {
	for _, tc := range []struct {
		alt  float32
		want string
	}{
		{-1000, "-1,000"},
		{-145, "-200"}, // KCLR's runway 8 threshold
		{-85, "-100"},  // KTRM's runway 30 threshold
		{0, "0"},
		{500, "500"},
		{999, "900"},
		{1600, "1,600"},
		{3457, "3,400"},
		{17999, "17,900"},
		{18000, "FL180"},
		{35000, "FL350"},
	} {
		if got := FormatAltitude(tc.alt); got != tc.want {
			t.Errorf("FormatAltitude(%g) = %q, want %q", tc.alt, got, tc.want)
		}
	}
}
