// wx/metarmonth_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/mmp/vice/util"
)

// Reports come back exactly as they went in, including the ones whose groups
// can't be stored as changes: negative zero temperatures, an impossible time,
// doubled spaces, and another station's identifier.
func TestMETARMonthRoundTrip(t *testing.T) {
	start := time.Date(2026, time.November, 30, 22, 0, 0, 0, time.UTC)
	raws := []string{
		"METAR KJFK 302251Z 14014G21KT 10SM SCT044 BKN060 15/12 A3019 RMK AO2 SLP223 T01500122 58024 $",
		"SPECI KJFK 302302Z 14016G24KT 3SM -RA BR BKN012 OVC020 14/13 A3017 RMK AO2 P0002 T01440128",
		"KJFK 302351Z 15012KT 1 1/2SM R04R/2200VP6000FT RA BR OVC008 M00/M00 A2999 RMK AO2 SLP999 T10001000",
		"METAR KJFK 010051Z 15012KT 10SM CLR 02/M01 A2998 RMK AO2 SLP001 T00221011",
		"METAR KJFK 302460Z  VRB03KT 10SM CLR 02/ A2998 RMK KLGA AO2",
		"",
		"METAR KJFK 010151Z COR 18005KT P6SM FEW250 03/M02 A3001 RMK AO2 SLP158 T00281017 10033 20006 400331006",
	}
	var records []METARRecord
	for i, raw := range raws {
		records = append(records, METARRecord{Time: start.Add(time.Duration(i) * 30 * time.Minute), Raw: raw})
	}

	m := NewMETARMonth()
	if err := m.SetRecords("KJFK", records); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatal(err)
	}
	read, err := ReadMETARMonth(&buf)
	if err != nil {
		t.Fatal(err)
	}
	got, err := read.Records("KJFK")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(got, records, func(a, b METARRecord) bool { return a.Time.Equal(b.Time) && a.Raw == b.Raw }) {
		t.Errorf("records changed:\n got  %q\n want %q", got, records)
	}

	if err := m.SetRecords("KLGA", []METARRecord{{Time: start, Raw: "KLGA 302251Z\nCLR"}}); err == nil {
		t.Error("a report with a newline was accepted")
	}
}

// The same reports give the same bytes, whatever order the stations were
// added in.
func TestMETARMonthDeterministic(t *testing.T) {
	r := []METARRecord{{Time: time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC), Raw: "METAR KJFK 010051Z 15012KT 10SM CLR 02/M01 A2998"}}
	write := func(stations ...string) []byte {
		m := NewMETARMonth()
		for _, st := range stations {
			if err := m.SetRecords(st, r); err != nil {
				t.Fatal(err)
			}
		}
		var buf bytes.Buffer
		if err := m.Write(&buf); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	if !bytes.Equal(write("KJFK", "KLGA", "KEWR"), write("KEWR", "KJFK", "KLGA")) {
		t.Error("the bytes depend on the order the stations were added in")
	}
}

// A subset keeps only the stations asked for, and an alias reads as though
// the reports were made at the alias.
func TestMETARMonthSubsetAndAlias(t *testing.T) {
	when := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	m := NewMETARMonth()
	for _, st := range []string{"KOKC", "KTIK"} {
		if err := m.SetRecords(st, []METARRecord{{Time: when, Raw: "METAR " + st + " 010052Z 18010KT 10SM CLR 20/10 A3001"}}); err != nil {
			t.Fatal(err)
		}
	}

	s := m.Subset([]string{"KOKC", "KJFK"})
	s.Alias("KAAC", "KOKC")
	if got := s.Stations(); !slices.Equal(got, []string{"KAAC", "KOKC"}) {
		t.Errorf("stations %v, want KAAC and KOKC", got)
	}
	rs, err := s.Records("KAAC")
	if err != nil || len(rs) != 1 || rs[0].Raw != "METAR KAAC 010052Z 18010KT 10SM CLR 20/10 A3001" {
		t.Errorf("KAAC reports %q, %v", rs, err)
	}
}

func TestMETARWindow(t *testing.T) {
	start := time.Date(2024, time.January, 15, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name    string
		reports []time.Duration
		want    []time.Duration
	}{
		{name: "empty"},
		{
			name:    "all reports precede start",
			reports: []time.Duration{-2 * time.Hour, -time.Hour},
			want:    []time.Duration{-time.Hour},
		},
		{
			name:    "next report at window end",
			reports: []time.Duration{-2 * time.Hour, -time.Hour, time.Hour},
			want:    []time.Duration{-time.Hour},
		},
		{
			name:    "preceding and in-window reports",
			reports: []time.Duration{-2 * time.Hour, -time.Hour, 30 * time.Minute, time.Hour},
			want:    []time.Duration{-time.Hour, 30 * time.Minute},
		},
		{
			name:    "report at start replaces preceding",
			reports: []time.Duration{-time.Hour, 0, 30 * time.Minute, time.Hour},
			want:    []time.Duration{0, 30 * time.Minute},
		},
		{
			name:    "only reports outside window",
			reports: []time.Duration{time.Hour, 2 * time.Hour},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var rs []METARRecord
			for _, offset := range tt.reports {
				rs = append(rs, METARRecord{Time: start.Add(offset)})
			}
			lo, hi := metarWindow(rs, start, time.Hour)
			got := rs[lo:hi]
			if len(got) != len(tt.want) {
				t.Fatalf("got %d reports, want %d", len(got), len(tt.want))
			}
			for i, offset := range tt.want {
				if want := start.Add(offset); !got[i].Time.Equal(want) {
					t.Errorf("report %d time = %v, want %v", i, got[i].Time, want)
				}
			}
		})
	}
}

// A group that a report lacks is taken from the nearest earlier report that
// has it or, failing that, the nearest later one, also from outside the
// reports asked for; one that no report has stays missing.
func TestMakeMETARsFillsMissingGroups(t *testing.T) {
	start := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	raws := []string{
		"KMER 011155Z 27005KT 10SM CLR 20/10 A3001",
		"KMER 011255Z 28006KT 10SM CLR 21/10",       // no altimeter
		"KMER 011355Z /////KT 10SM CLR 22/11 A3003", // garbled wind
		"KMER 011455Z 29008KT 10SM CLR A3004",       // no temperatures
	}
	var rs []METARRecord
	for i, raw := range raws {
		rs = append(rs, METARRecord{Time: start.Add(time.Duration(i) * time.Hour), Raw: raw})
	}

	// The second through the fourth, so the second's altimeter comes from
	// the first, outside the window.
	got := makeMETARs("KMER", rs, 1, 4)
	if got[0].Altimeter_inHg() < 30.00 || got[0].Altimeter_inHg() > 30.02 {
		t.Errorf("second report altimeter %.2f, want the first's 30.01", got[0].Altimeter_inHg())
	}
	if got[1].WindDir == nil || *got[1].WindDir != 280 || got[1].WindSpeed != 6 {
		t.Errorf("third report wind %v/%d, want the second's 280/6", got[1].WindDir, got[1].WindSpeed)
	}
	if got[2].Temperature.Celsius() != 22 || got[2].Dewpoint.Celsius() != 11 {
		t.Errorf("fourth report temperatures %.0f/%.0f, want the third's 22/11", got[2].Temperature.Celsius(),
			got[2].Dewpoint.Celsius())
	}
	for i, m := range got {
		if m.Raw != raws[i+1] {
			t.Errorf("report %d text changed to %q", i+1, m.Raw)
		}
	}

	// With nothing earlier, the first report takes the next one's.
	rs[0].Raw = "KMER 011155Z 27005KT 10SM CLR"
	if m := makeMETARs("KMER", rs, 0, 1)[0]; m.Temperature.Celsius() != 21 || m.Altimeter_inHg() < 30.02 {
		t.Errorf("first report %.0f C, %.2f inHg, want the later reports' 21 C and 30.03", m.Temperature.Celsius(),
			m.Altimeter_inHg())
	}

	// A station that never gives a group.
	never := []METARRecord{{Time: start, Raw: "KMER 011155Z 27005KT 10SM CLR"}}
	if m := makeMETARs("KMER", never, 0, 1)[0]; m.Altimeter != 0 {
		t.Errorf("altimeter %.1f from nowhere", m.Altimeter)
	}
}

// Of reports for the same time, which the months keep in the order they were
// taken, only the last is returned: it is the one in force. The month keeps
// all of them.
func TestMakeMETARsKeepsLastOfSameTime(t *testing.T) {
	hour := time.Date(2026, 12, 5, 4, 0, 0, 0, time.UTC)
	rs := []METARRecord{
		{Time: hour.Add(-time.Hour), Raw: "METAR KABE 050251Z 00000KT 3SM RA OVC011 11/10 A3010"},
		{Time: hour, Raw: "METAR KABE 050351Z 00000KT 2 1/2SM +RA BR BKN006 OVC011 11/10 A3010"},
		{Time: hour, Raw: "SPECI KABE 050400Z 00000KT 4SM -RA BR BKN006 OVC012 11/10 A3009"},
	}
	m := NewMETARMonth()
	if err := m.SetRecords("KABE", rs); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Records("KABE"); err != nil || !slices.Equal(got, rs) {
		t.Fatalf("month gave back %v, %v", got, err)
	}

	for _, start := range []time.Time{hour.Add(-time.Hour), hour} {
		lo, hi := metarWindow(rs, start, 2*time.Hour)
		got := util.MapSlice(makeMETARs("KABE", rs, lo, hi), func(m METAR) string { return m.Raw })
		if want := rs[2].Raw; got[len(got)-1] != want || slices.Contains(got, rs[1].Raw) {
			t.Errorf("from %s: %q, want it to end with only %q", start.Format("15:04"), got, want)
		}
	}
}
