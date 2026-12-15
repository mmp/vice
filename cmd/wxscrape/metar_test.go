// cmd/wxscrape/metar_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// The first two reports are as the AWC's data API gave them; the rest check
// the AWC's handling of special cases.
func TestMakeAWCMETAR(t *testing.T) {
	for _, tc := range []struct {
		icao, metarType, raw string
		obs                  time.Time
		want                 string
	}{
		{
			"KJFK", "METAR", "KJFK 141451Z 14014G21KT 10SM SCT044 BKN060 BKN120 OVC200 15/12 A3019 RMK AO2 SLP223 T01500122 58024 $",
			time.Date(2026, 12, 14, 14, 51, 0, 0, time.UTC),
			`{"icaoId":"KJFK","obsTime":1797259860,"reportTime":"2026-12-14T15:00:00.000Z","temp":15,"dewp":12.2,"wdir":140,"wspd":14,"wgst":21,"altim":1022.4,"metarType":"METAR","rawOb":"METAR KJFK 141451Z 14014G21KT 10SM SCT044 BKN060 BKN120 OVC200 15/12 A3019 RMK AO2 SLP223 T01500122 58024 $"}`,
		},
		{
			"KPTD", "METAR", "KPTD 141535Z AUTO 00000KT 4SM -RA BR BKN027 BKN032 OVC050 09/09 A2998 RMK AO2",
			time.Date(2026, 12, 14, 15, 35, 0, 0, time.UTC),
			`{"icaoId":"KPTD","obsTime":1797262500,"reportTime":"2026-12-14T15:35:00.000Z","temp":9,"dewp":9,"wdir":0,"wspd":0,"altim":1015.3,"metarType":"METAR","rawOb":"METAR KPTD 141535Z AUTO 00000KT 4SM -RA BR BKN027 BKN032 OVC050 09/09 A2998 RMK AO2"}`,
		},
		{
			// A special keeps its time; no dewpoint.
			"KPTD", "SPECI", "KPTD 141552Z VRB03KT 1/2SM FG VV002 M02/ A2990 RMK AO2",
			time.Date(2026, 12, 14, 15, 52, 0, 0, time.UTC),
			`{"icaoId":"KPTD","obsTime":1797263520,"reportTime":"2026-12-14T15:52:00.000Z","temp":-2,"wdir":"VRB","wspd":3,"altim":1012.6,"metarType":"SPECI","rawOb":"SPECI KPTD 141552Z VRB03KT 1/2SM FG VV002 M02/ A2990 RMK AO2"}`,
		},
		{
			// The correction fixed the main group but not the T group; a
			// direction past 360 is variable; the altimeter is a typo.
			"KPTD", "METAR", "KPTD 141253Z COR 39009G18KT 10SM CLR 08/M03 A2005 RMK AO2 T01001033",
			time.Date(2026, 12, 14, 12, 53, 0, 0, time.UTC),
			`{"icaoId":"KPTD","obsTime":1797252780,"reportTime":"2026-12-14T13:00:00.000Z","temp":8,"dewp":-3,"wdir":"VRB","wspd":9,"wgst":18,"metarType":"METAR","rawOb":"METAR KPTD 141253Z COR 39009G18KT 10SM CLR 08/M03 A2005 RMK AO2 T01001033"}`,
		},
	} {
		b, err := json.Marshal(makeAWCMETAR(tc.icao, tc.metarType, tc.raw, tc.obs))
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != tc.want {
			t.Errorf("%s:\n got  %s\n want %s", tc.raw, b, tc.want)
		}
	}
}

// An AWOS's reports at :15 and :35 are routine though IEM calls them
// specials; an ASOS's special at :07 is a special.
func TestRegularSpecialMinutes(t *testing.T) {
	var awos, asos []iemReport
	for h := range 24 {
		hour := time.Date(2026, 12, 14, h, 0, 0, 0, time.UTC)
		awos = append(awos, iemReport{obs: hour.Add(15 * time.Minute), special: true},
			iemReport{obs: hour.Add(35 * time.Minute), special: true},
			iemReport{obs: hour.Add(55 * time.Minute)})
		asos = append(asos, iemReport{obs: hour.Add(51 * time.Minute)})
	}
	asos = append(asos, iemReport{obs: time.Date(2026, 12, 14, 6, 7, 0, 0, time.UTC), special: true})

	if got := regularSpecialMinutes(awos); len(got) != 2 || !got[15] || !got[35] {
		t.Errorf("AWOS: regular minutes %v, expected 15 and 35", got)
	}
	if got := regularSpecialMinutes(asos); len(got) != 0 {
		t.Errorf("ASOS: regular minutes %v, expected none", got)
	}
}

func TestPlausibleStationChange(t *testing.T) {
	for _, tc := range []struct {
		before, n int
		want      bool
	}{
		{0, 2500, true},     // nothing to compare against
		{2500, 2510, true},  // a few new stations
		{2500, 2300, true},  // 8% fewer
		{2500, 1200, false}, // half of them gone
		{2500, 3000, false}, // 20% more
	} {
		if got := plausibleStationChange(tc.before, tc.n); got != tc.want {
			t.Errorf("%d -> %d: got %v, expected %v", tc.before, tc.n, got, tc.want)
		}
	}
}

// A report holding a quote or a comma is read whole, and a garbled one, as
// IEM has a few of, is dropped; these are from IEM's November 2026 data.
func TestReadIEMRows(t *testing.T) {
	body := "station,valid,metar\r\n" +
		"NFE,2026-11-26 00:58,KNFE 260058Z AUTj5\x10\"E33KT 4SM -RA BR OVC016 14/12 A3024 RMK AO2 PK WN@/z\x02\x15\x14&(NSLP242 P0001 T01390122\r\n" +
		"NXP,2026-11-13 17:54,KNXP 131754Z AUTO 00000KT 10SMm3 z\x02 %\x02j RJ\x13*S080 T01940044 10194 20117 56005 $\n" +
		"NFE,2026-11-26 01:58,KNFE 260158Z AUTO 03012KT 4SM -RA BR OVC016 14/12 A3024 RMK AO2 \"QUOTED\", TEXT\n"
	var rows [][]string
	if st := readIEMRows("test", strings.NewReader(body), &rows); st != StatusSuccess {
		t.Fatalf("status %v", st)
	}
	want := [][]string{{"NFE", "2026-11-26 01:58", `KNFE 260158Z AUTO 03012KT 4SM -RA BR OVC016 14/12 A3024 RMK AO2 "QUOTED", TEXT`}}
	if !slices.EqualFunc(rows, want, slices.Equal) {
		t.Errorf("rows %q, want %q", rows, want)
	}

	if st := readIEMRows("test", strings.NewReader("<html>busy</html>\n"), &rows); st != StatusTransientFailure {
		t.Errorf("status %v for a response without the header", st)
	}
}
