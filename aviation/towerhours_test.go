// aviation/towerhours_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestParseTowerHours(t *testing.T) {
	daily := func(open, close int) TowerPeriod { return TowerPeriod{Open: open, Close: close, Days: allWeekdays} }
	seasonal := func(open, close int, from, until MonthDay) TowerPeriod {
		p := daily(open, close)
		p.From, p.Until = from, until
		return p
	}
	on := func(p TowerPeriod, days Weekdays) TowerPeriod {
		p.Days = days
		return p
	}
	utc := func(p TowerPeriod) TowerPeriod {
		p.UTC, p.EarlierInDST = true, true
		return p
	}
	clock := func(p TowerPeriod, c ClockRule) TowerPeriod {
		p.Clock = c
		return p
	}
	for _, tc := range []struct {
		hours string
		want  TowerHours
	}{
		{"0700-2200", TowerHours{daily(420, 1320)}},
		{"0645 - 2130", TowerHours{daily(405, 1290)}},
		{"24", TowerHours{daily(0, 1440)}},
		{"1500-0700Z++", TowerHours{utc(daily(900, 420))}},
		{"0700-2100 MON-FRI; 0800-1700 SAT & SUN",
			TowerHours{on(daily(420, 1260), monFri), on(daily(480, 1020), satSun)}},
		// Days before the times
		{"SUN-FRI 0530-0030 SAT 0530-0000",
			TowerHours{on(daily(330, 30), 0b0111111), on(daily(330, 0), 0b1000000)}},
		{"0600-2200 MAY 15-SEP 30; 0600-2100 OCT 1-MAY 14", TowerHours{
			seasonal(360, 1320, MonthDay{time.May, 15}, MonthDay{time.September, 30}),
			seasonal(360, 1260, MonthDay{time.October, 1}, MonthDay{time.May, 14})}},
		{"0700-2100 15 MAY-31 OCT; 0700-2000 01 NOV-14 MAY", TowerHours{
			seasonal(420, 1260, MonthDay{time.May, 15}, MonthDay{time.October, 31}),
			seasonal(420, 1200, MonthDay{time.November, 1}, MonthDay{time.May, 14})}},
		{"0700-2100 OCT-APR", TowerHours{seasonal(420, 1260, MonthDay{time.October, 1}, MonthDay{time.April, 31})}},
		{"SEP 1-30 0700-1900", TowerHours{seasonal(420, 1140, MonthDay{time.September, 1}, MonthDay{time.September, 30})}},
		// A span over days is a period on each day.
		{"0700 MON TO 2300 FRI", TowerHours{on(daily(420, 1440), 1<<time.Monday), on(daily(0, 1440), 1<<time.Tuesday),
			on(daily(0, 1440), 1<<time.Wednesday), on(daily(0, 1440), 1<<time.Thursday), on(daily(0, 1380), 1<<time.Friday)}},
		{"OPR H24 FR 1400Z++ SAT THRU 0600Z++ SUN",
			TowerHours{utc(on(daily(840, 1440), 1<<time.Saturday)), utc(on(daily(0, 360), 1<<time.Sunday))}},
		{"0730-1930 MON-FRI; CLSD SAT-SUN.", TowerHours{on(daily(450, 1170), monFri)}},
		{"0800-1700 EXCPT SAT-SUN & HOLIDAYS", TowerHours{on(daily(480, 1020), monFri)}},
		{"0700 - 2100  EST; 0700 - 2200  EDT",
			TowerHours{clock(daily(420, 1260), StandardTimeOnly), clock(daily(420, 1320), DaylightTimeOnly)}},
		{"1300-0500Z++ MON-FRI, 1500-2300Z++ SAT,SUN;  CLSD HOL EXC BY NOTAM.",
			TowerHours{utc(on(daily(780, 300), monFri)), utc(on(daily(900, 1380), satSun))}},
		// The day after the comma starts the next period.
		{"1530-0700Z++ MON-FRI, SAT 1800-0200Z++",
			TowerHours{utc(on(daily(930, 420), monFri)), utc(on(daily(1080, 120), 1<<time.Saturday))}},
		{"24 HRS. SEE FLIP AP/1 SUPPLEMENT ARPT INFO.", TowerHours{daily(0, 1440)}},
	} {
		got, err := ParseTowerHours(tc.hours)
		if err != nil {
			t.Errorf("%q: %v", tc.hours, err)
		} else if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", tc.hours, got, tc.want)
		}
	}

	for _, hours := range []string{"BY NOTAM", "IREG", "MON-FRI", "0800-SS MON-FRI", "2500-0600",
		"0800-2000; OPRS SAT BFR MEMORIAL DAY TO SUN AFT LABOR DAY"} {
		if got, err := ParseTowerHours(hours); err == nil {
			t.Errorf("%q: parsed as %+v; want an error", hours, got)
		}
	}
}

func TestTowerHoursOperating(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, ny)
	}
	for _, tc := range []struct {
		hours string
		at    time.Time
		want  bool
	}{
		// 1200-0400Z, an hour earlier in daylight time: 0700-2300 local all
		// year.
		{"1200-0400Z++", at(time.July, 1, 22, 30), true},
		{"1200-0400Z++", at(time.July, 1, 23, 30), false},
		{"1200-0400Z++", at(time.December, 1, 22, 30), true},
		{"1200-0400Z++", at(time.December, 1, 23, 30), false},
		{"1200-0400Z++", at(time.December, 1, 6, 30), false},
		// After midnight, a period belongs to the day it opened.
		{"0700-0100 MON-FRI", at(time.July, 4, 0, 30), true},  // Saturday, Friday's period
		{"0700-0100 MON-FRI", at(time.July, 6, 0, 30), false}, // Monday, Sunday's
		{"0700-2000 NOV 1-MAY 14", at(time.January, 10, 12, 0), true},
		{"0700-2000 NOV 1-MAY 14", at(time.June, 10, 12, 0), false},
		{"0700-2100 EST; 0700-2200 EDT", at(time.July, 1, 21, 30), true},
		{"0700-2100 EST; 0700-2200 EDT", at(time.December, 1, 21, 30), false},
	} {
		hours, err := ParseTowerHours(tc.hours)
		if err != nil {
			t.Fatalf("%q: %v", tc.hours, err)
		}
		if got := hours.Operating(tc.at, ny); got != tc.want {
			t.Errorf("%q at %s: open %v, want %v", tc.hours, tc.at.Format("Mon Jan 2 15:04 MST"), got, tc.want)
		}
	}
}

// A scenario gives an airport's tower hours as text, and a saved sim stores
// the periods.
func TestTowerHoursJSON(t *testing.T) {
	var ap Airport
	if err := json.Unmarshal([]byte(`{"tower_hours": "0700-2100 MON-FRI, 0800-1800 SAT-SUN"}`), &ap); err != nil {
		t.Fatal(err)
	}
	want, _ := ParseTowerHours("0700-2100 MON-FRI, 0800-1800 SAT-SUN")
	if !reflect.DeepEqual(ap.TowerHours, want) {
		t.Fatalf("tower hours %+v, want %+v", ap.TowerHours, want)
	}

	saved, err := json.Marshal(ap)
	if err != nil {
		t.Fatal(err)
	}
	var restored Airport
	if err := json.Unmarshal(saved, &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.TowerHours, want) {
		t.Errorf("restored tower hours %+v, want %+v", restored.TowerHours, want)
	}

	// An airport without scenario hours saves them as null.
	var none, restoredNone Airport
	if saved, err := json.Marshal(none); err != nil {
		t.Fatal(err)
	} else if err := json.Unmarshal(saved, &restoredNone); err != nil || restoredNone.TowerHours != nil {
		t.Errorf("restored tower hours %+v, %v; want none", restoredNone.TowerHours, err)
	}

	if err := json.Unmarshal([]byte(`{"tower_hours": "BY NOTAM"}`), &ap); err == nil {
		t.Error(`"BY NOTAM": no error`)
	}
}
