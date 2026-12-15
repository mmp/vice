// wx/metar_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"math"
	"testing"
)

func TestEffectiveVisualRangeSurface(t *testing.T) {
	// 3 SM surface vis, ground level → ~3 SM in NM.
	m := METAR{Raw: "KJFK 3SM BKN050"}
	got := m.EffectiveVisualRange(0, 0)
	want := float32(3 * 0.8690)
	if math.Abs(float64(got-want)) > 0.1 {
		t.Errorf("EffectiveVisualRange(3SM, 0, 0) = %.3f, want ~%.3f", got, want)
	}
}

func TestEffectiveVisualRangeAltitudeBonus(t *testing.T) {
	// At altitude the slant-path integral expands effective range beyond surface vis.
	m := METAR{Raw: "KJFK 3SM BKN080"}
	surface := m.EffectiveVisualRange(0, 0)
	aloft := m.EffectiveVisualRange(5000, 0)
	if aloft <= surface {
		t.Errorf("expected altitude bonus: surface=%.2f aloft=%.2f", surface, aloft)
	}
}

func TestEffectiveVisualRangeCap(t *testing.T) {
	// 10SM at high altitude should be capped at maxVisualRangeNM (25 NM).
	m := METAR{Raw: "KJFK 10SM CLR"}
	got := m.EffectiveVisualRange(20000, 0)
	if got > maxVisualRangeNM {
		t.Errorf("EffectiveVisualRange exceeded cap: %.2f > %.2f", got, float32(maxVisualRangeNM))
	}
	if got < maxVisualRangeNM-0.1 {
		t.Errorf("expected cap at %.2f NM for 10SM + high altitude, got %.2f", float32(maxVisualRangeNM), got)
	}
}

func TestEffectiveVisualRangeObscurationPenalty(t *testing.T) {
	clear := METAR{Raw: "KJFK 5SM BKN050"}
	haze := METAR{Raw: "KJFK 5SM HZ BKN050"}
	if haze.EffectiveVisualRange(0, 0) >= clear.EffectiveVisualRange(0, 0) {
		t.Errorf("expected obscuration penalty: clear=%.2f haze=%.2f",
			clear.EffectiveVisualRange(0, 0), haze.EffectiveVisualRange(0, 0))
	}
}

func TestEffectiveVisualRangeUnparseable(t *testing.T) {
	// Missing visibility field → conservative cap.
	m := METAR{Raw: "KJFK BKN050"}
	if got := m.EffectiveVisualRange(0, 0); got != maxVisualRangeNM {
		t.Errorf("unparseable visibility: got %.2f, want %.2f", got, float32(maxVisualRangeNM))
	}
}

func TestMETARObservation(t *testing.T) {
	cases := []struct {
		raw, want string
	}{
		{"KJFK 061351Z 18017G25KT 10SM", "KJFK 061351Z 18017G25KT 10SM"},
		{"KJFK 061351Z 18017G25KT 10SM RMK AO2 SLP985 T01440111", "KJFK 061351Z 18017G25KT 10SM"},
		{"", ""},
	}
	for _, c := range cases {
		m := METAR{Raw: c.raw}
		if got := m.Observation(); got != c.want {
			t.Errorf("Observation(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestMETARFlightConditions(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		vis     float32 // -1 if none
		ceiling int     // 0 if none
		vmc     bool
	}{
		{"station id ending in SM", "KISM 241356Z 17006KT 10SM CLR 29/25 A3015 RMK AO2 SLP210", 10, 0, true},
		{"low and broken", "KJFK 061351Z 18017G25KT 2SM BR BKN008 OVC015 12/11 A2985", 2, 800, false},
		{"whole and fractional miles", "KJFK 061351Z 18017KT 1 1/2SM BR OVC004 12/11 A2985", 1.5, 400, false},
		{"less than a quarter mile", "KJFK 061351Z 00000KT M1/4SM FG VV001 12/12 A2985", 0.25, 100, false},
		{"more than six miles", "KBOI 211720Z 13008KT P6SM SKC", 6, 0, true},
		{"cloud type after the height", "KJFK 061351Z 18017KT 10SM BKN030CB 22/18 A2985", 10, 3000, true},
		{"no visibility reported", "KFDK 250215Z AUTO 00000KT CLR 27/21 A3009 RMK AO2", -1, 0, true},
		{"no visibility under a low ceiling", "KNSI 231302Z AUTO 30003KT BKN008 BKN100 16/16 A2982", -1, 800, false},
		{"BKN in the remarks", "KEKM 250015Z 33005KT 10SM SCT021 19/17 A2998 RMK AO2 SCT V BKN", 10, 0, true},
		{"layer without a height", "KJFK 061351Z AUTO 18017KT 10SM BKN/// OVC050 22/18 A2985", 10, 5000, true},
		{"no report", "", -1, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := METAR{Raw: c.raw}
			vis, err := m.Visibility()
			if c.vis < 0 {
				if err == nil {
					t.Errorf("Visibility = %.2f, want none", vis)
				}
			} else if err != nil || math.Abs(float64(vis-c.vis)) > 1e-4 {
				t.Errorf("Visibility = %.2f, %v; want %.2f", vis, err, c.vis)
			}
			if ceil, ok := m.Ceiling(); ceil != c.ceiling || ok != (c.ceiling > 0) {
				t.Errorf("Ceiling = %d, %v; want %d", ceil, ok, c.ceiling)
			}
			if vmc := m.IsVMC(); vmc != c.vmc {
				t.Errorf("IsVMC = %v, want %v", vmc, c.vmc)
			}
		})
	}
}

func TestMETARSkyAndPrecipitation(t *testing.T) {
	for _, tc := range []struct {
		name, raw     string
		clear, precip bool
	}{
		{"clear", "KJFK 061351Z 18007KT 10SM CLR 22/18 A2985", true, false},
		{"few clouds", "KJFK 061351Z 18007KT 10SM FEW050 22/18 A2985", false, false},
		{"light rain", "KJFK 061351Z 18007KT 5SM -RA BR OVC020 12/11 A2985", false, true},
		{"rain and snow", "KJFK 061351Z 18007KT 5SM RASN OVC020 01/M01 A2985", false, true},
		{"heavy thunderstorm with rain", "KJFK 061351Z 18007KT 2SM +TSRA BKN030CB 22/18 A2985", false, true},
		{"dry thunderstorm", "KJFK 061351Z 18007KT 10SM TS BKN060CB 32/12 A2985", false, true},
		{"showers in the vicinity", "KJFK 061351Z 18007KT 10SM VCSH SCT040 22/18 A2985", false, false},
		{"blowing snow", "KJFK 061351Z 32027KT 5SM BLSN CLR M05/M10 A2985", true, false},
		{"freezing fog", "KJFK 061351Z 00000KT 1/4SM FZFG VV001 M05/M05 A2985", false, false},
		{"rain in the remarks", "KJFK 061351Z 18007KT 10SM CLR 22/18 A2985 RMK AO2 RAB05E20 OVC", true, false},
		{"no report", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := METAR{Raw: tc.raw}
			if c := m.IsClear(); c != tc.clear {
				t.Errorf("IsClear = %v, want %v", c, tc.clear)
			}
			if p := m.HasPrecipitation(); p != tc.precip {
				t.Errorf("HasPrecipitation = %v, want %v", p, tc.precip)
			}
		})
	}
}

// The groups are read as the AWC's data API reads them.
func TestParseMETARGroups(t *testing.T) {
	type want struct {
		dir, speed, gust     *int
		temp, dew, altimeter *float32
	}
	for _, tc := range []struct {
		name, raw string
		want      want
	}{
		{"routine report, the AWC's values",
			"METAR KJFK 141451Z 14014G21KT 10SM SCT044 BKN060 15/12 A3019 RMK AO2 SLP223 T01500122 58024 $",
			want{new(140), new(14), new(21), new(float32(15)), new(float32(12.2)), new(float32(1022.4))}},
		{"AWOS without a T group, the AWC's values",
			"METAR KPTD 141535Z AUTO 00000KT 4SM -RA BR BKN027 09/09 A2998 RMK AO2",
			want{new(0), new(0), nil, new(float32(9)), new(float32(9)), new(float32(1015.3))}},
		{"variable, below freezing, no dewpoint",
			"SPECI KPTD 141552Z VRB03KT 1/2SM FG VV002 M02/ A2990 RMK AO2",
			want{nil, new(3), nil, new(float32(-2)), nil, new(float32(1012.6))}},
		{"direction past 360 is variable; the correction missed the T group; altimeter typo",
			"KPTD 141253Z COR 39009G18KT 10SM CLR 08/M03 A2005 RMK AO2 T01001033",
			want{nil, new(9), new(18), new(float32(8)), new(float32(-3)), nil}},
		{"wind from 000 with a speed is variable",
			"KPTD 141253Z 00006KT 10SM CLR 08/M03 A3001",
			want{nil, new(6), nil, new(float32(8)), new(float32(-3)), new(float32(1016.3))}},
		{"T group without a dewpoint",
			"KPTD 141253Z 27005KT 10SM CLR 08/ A3001 RMK AO2 T0083",
			want{new(270), new(5), nil, new(float32(8.3)), nil, new(float32(1016.3))}},
		{"groups missing or garbled",
			"KPTD 141253Z AUTO 4.16666704KT 10SM CLR ///// RMK AO2",
			want{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := ParseMETARGroups(tc.raw)
			checkInt := func(what string, got, want *int) {
				if (got == nil) != (want == nil) || (got != nil && *got != *want) {
					t.Errorf("%s: got %v, want %v", what, deref(got), deref(want))
				}
			}
			checkFloat := func(what string, got, want *float32) {
				if (got == nil) != (want == nil) || (got != nil && math.Abs(float64(*got-*want)) > 1e-3) {
					t.Errorf("%s: got %v, want %v", what, deref(got), deref(want))
				}
			}
			checkInt("wind direction", g.WindDir, tc.want.dir)
			checkInt("wind speed", g.WindSpeed, tc.want.speed)
			checkInt("gust", g.WindGust, tc.want.gust)
			checkFloat("temperature", g.Temperature, tc.want.temp)
			checkFloat("dewpoint", g.Dewpoint, tc.want.dew)
			checkFloat("altimeter", g.Altimeter, tc.want.altimeter)
		})
	}
}

func deref[T any](p *T) any {
	if p == nil {
		return "nil"
	}
	return *p
}
