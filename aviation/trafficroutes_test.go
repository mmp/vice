// aviation/trafficroutes_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestTrafficRouteSetUnmarshal(t *testing.T) {
	var ts TrafficRouteSet
	if err := json.Unmarshal([]byte(`"MERIT ROBUC3"`), &ts); err != nil {
		t.Fatalf("bare string: %v", err)
	}
	if len(ts) != 1 || ts[0].Route != "MERIT ROBUC3" || ts[0].Aircraft != 0 {
		t.Errorf("bare string gave %+v", ts)
	}

	if err := json.Unmarshal([]byte(`[
		{"route": "ELVAE WHITE Q409 CUUDA3", "aircraft": "jet"},
		{"route": "DIALO V276 SIE", "aircraft": ["prop", "turboprop"]}
	]`), &ts); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(ts) != 2 || ts[0].Aircraft != AircraftClassHeavyJet|AircraftClassNonheavyJet ||
		ts[1].Aircraft != AircraftClassProp|AircraftClassTurboprop {
		t.Errorf("list gave %+v", ts)
	}
}

func TestTrafficRouteSetRoutes(t *testing.T) {
	seedTestPerformance(t)

	ts := TrafficRouteSet{
		{Route: "JETRT", Aircraft: AircraftClassHeavyJet | AircraftClassNonheavyJet},
		{Route: "SLOWRT", Aircraft: AircraftClassProp | AircraftClassTurboprop},
		{Route: "ANYRT"},
	}
	for _, tc := range []struct {
		acType string
		want   []string
	}{
		{"B738", []string{"JETRT", "ANYRT"}},
		{"C172", []string{"SLOWRT", "ANYRT"}},
		{"ZZZZ", []string{"ANYRT"}},
	} {
		if got := ts.Routes(testLocator{}, tc.acType); !slices.Equal(got, tc.want) {
			t.Errorf("Routes(testLocator{}, %s) = %v, want %v", tc.acType, got, tc.want)
		}
	}
}

func TestHourRanges(t *testing.T) {
	for _, tc := range []struct {
		encoded string
		hours   []int
	}{
		{"", nil},
		{"5", []int{5}},
		{"6-9", []int{6, 7, 8, 9}},
		{"0-2,22-23", []int{0, 1, 2, 22, 23}},
		{"3,11-12,23", []int{3, 11, 12, 23}},
	} {
		var h HourRanges
		for _, hour := range tc.hours {
			h.Add(hour)
		}
		if got := h.String(); got != tc.encoded {
			t.Errorf("hours %v encoded as %q, want %q", tc.hours, got, tc.encoded)
		}

		var rt HourRanges
		if err := json.Unmarshal([]byte(`"`+tc.encoded+`"`), &rt); err != nil {
			t.Errorf("%q: %v", tc.encoded, err)
		} else if rt != h {
			t.Errorf("%q decoded to %b, want %b", tc.encoded, rt, h)
		}

		for hour := range 24 {
			want := false
			for _, in := range tc.hours {
				want = want || in == hour
			}
			if got := h.Contains(hour); got != want {
				t.Errorf("%q Contains(%d) = %v, want %v", tc.encoded, hour, got, want)
			}
		}
	}

	var h HourRanges
	if err := json.Unmarshal([]byte(`"25"`), &h); err == nil {
		t.Errorf("hour 25 did not error")
	}
}
