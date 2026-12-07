// wx/filter_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import "testing"

func TestWindSpecifierWeatherFilter(t *testing.T) {
	type bounds struct{ min, max *int }
	n := func(v int) *int { return &v }
	tests := []struct {
		ws      WindSpecifier
		dir     bounds
		spd     bounds
		rules   FlightRulesFilter
		wantErr bool
	}{
		{ws: WindSpecifier{}},
		{ws: WindSpecifier{Direction: "200-360"}, dir: bounds{n(200), n(360)}},
		{ws: WindSpecifier{Direction: "275-015"}, dir: bounds{n(275), n(15)}},
		{ws: WindSpecifier{Speed: "10+"}, spd: bounds{n(10), nil}},
		{ws: WindSpecifier{Speed: "8-"}, spd: bounds{nil, n(8)}},
		{ws: WindSpecifier{Speed: "5-15"}, spd: bounds{n(5), n(15)}},
		{ws: WindSpecifier{FlightRules: "VMC"}, rules: FlightRulesVMC},
		{ws: WindSpecifier{FlightRules: "IMC"}, rules: FlightRulesIMC},
		{ws: WindSpecifier{Direction: "30-120", Speed: "10+", FlightRules: "IMC"},
			dir: bounds{n(30), n(120)}, spd: bounds{n(10), nil}, rules: FlightRulesIMC},
		{ws: WindSpecifier{Direction: "90-300"}, wantErr: true},
		{ws: WindSpecifier{Direction: "270"}, wantErr: true},
		{ws: WindSpecifier{Direction: "10-20-30"}, wantErr: true},
		{ws: WindSpecifier{Speed: "15-5"}, wantErr: true},
		{ws: WindSpecifier{Speed: "10"}, wantErr: true},
		{ws: WindSpecifier{Speed: "x+"}, wantErr: true},
		{ws: WindSpecifier{FlightRules: "VFR"}, wantErr: true},
	}

	equal := func(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	for _, tt := range tests {
		wf, err := tt.ws.WeatherFilter()
		if tt.wantErr {
			if err == nil {
				t.Errorf("%+v: expected an error", tt.ws)
			}
			continue
		}
		if err != nil {
			t.Errorf("%+v: unexpected error: %v", tt.ws, err)
			continue
		}
		if !equal(wf.WindDirMin, tt.dir.min) || !equal(wf.WindDirMax, tt.dir.max) {
			t.Errorf("%+v: direction %v-%v, expected %v-%v", tt.ws, wf.WindDirMin, wf.WindDirMax, tt.dir.min, tt.dir.max)
		}
		if !equal(wf.WindSpeedMin, tt.spd.min) || !equal(wf.WindSpeedMax, tt.spd.max) {
			t.Errorf("%+v: speed %v-%v, expected %v-%v", tt.ws, wf.WindSpeedMin, wf.WindSpeedMax, tt.spd.min, tt.spd.max)
		}
		if wf.FlightRules != tt.rules {
			t.Errorf("%+v: flight rules %v, expected %v", tt.ws, wf.FlightRules, tt.rules)
		}
	}
}
