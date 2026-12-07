// nav/report_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/wx"
)

func TestContactMessageIncludesCrossFixAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	ar := av.MakeAtAltitudeRestriction(8000)
	f.nav.CrossFixAt("DETGY", &ar, nil, f.temp())

	written := strings.ToLower(writtenForTest(t, f.nav.ContactMessage("", "", false, false), f.nav.Rand))
	if !strings.Contains(written, "cross") || !strings.Contains(written, "detgy") || !strings.Contains(written, "8,000") {
		t.Fatalf("contact message missing cross-fix altitude restriction: %q", written)
	}
}

func TestContactMessageIncludesCrossFixSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	sr := av.MakeAtSpeedRestriction(230)
	f.nav.CrossFixAt("DETGY", nil, &sr, f.temp())

	written := strings.ToLower(writtenForTest(t, f.nav.ContactMessage("", "", false, false), f.nav.Rand))
	if !strings.Contains(written, "cross") || !strings.Contains(written, "detgy") || !strings.Contains(written, "230 knots") {
		t.Fatalf("contact message missing cross-fix speed restriction: %q", written)
	}
}

func TestContactMessageIncludesCrossDMEAltitude(t *testing.T) {
	f := setupClearedVisual(t, "22L")

	ar := av.MakeAtAltitudeRestriction(3000)
	f.nav.CrossDMEAt(5, &ar, nil, f.temp())

	written := strings.ToLower(writtenForTest(t, f.nav.ContactMessage("", "", false, false), f.nav.Rand))
	if !strings.Contains(written, "cross") || !strings.Contains(written, "5 dme") ||
		!strings.Contains(written, "3,000") {
		t.Fatalf("contact message missing cross-DME restriction: %q", written)
	}
}

func TestContactMessageIncludesCrossDistanceAltitudeAndSpeed(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  10000,
		InitialSpeed:     250,
	})

	fixLoc := f.nav.Waypoints[1].Location
	priorLoc := f.nav.Waypoints[0].Location
	approachHeading := math.Heading2LL(fixLoc, priorLoc)
	dir, err := math.ParseCardinalOrdinalDirection(math.ShortCompass(approachHeading))
	if err != nil {
		t.Fatalf("failed to parse direction: %v", err)
	}

	ar := av.MakeAtAltitudeRestriction(8000)
	sr := av.MakeAtSpeedRestriction(230)
	f.nav.CrossDistanceFromFixAt("DETGY", 5, dir, &ar, &sr, f.temp())

	written := strings.ToLower(writtenForTest(t, f.nav.ContactMessage("", "", false, false), f.nav.Rand))
	if !strings.Contains(written, "cross") || !strings.Contains(written, "detgy") ||
		!strings.Contains(written, "8,000") || !strings.Contains(written, "230 knots") {
		t.Fatalf("contact message missing cross-distance restriction: %q", written)
	}
}

// TestContactMessageAheadOfSTAR verifies that an arrival reports being on
// its STAR only once the next fix is on it.
func TestContactMessageAheadOfSTAR(t *testing.T) {
	for _, tc := range []struct {
		route  string
		onSTAR bool
	}{
		{route: "RST ZZIPR/star WELCM/star BHAWK/a21000-26000/star", onSTAR: false},
		{route: "RST/star ZZIPR/star WELCM/star BHAWK/a21000-26000/star", onSTAR: true},
	} {
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        tc.route,
			DepartureAirport: "KMSP",
			ArrivalAirport:   "KORD",
			AircraftType:     "A320",
			InitialAltitude:  35000,
			InitialSpeed:     300,
			AssignedAltitude: 31000,
		})
		written := strings.ToLower(writtenForTest(t, f.nav.ContactMessage("FYTTE7", "", true, false), f.nav.Rand))
		if strings.Contains(written, "fytte7") != tc.onSTAR || !strings.Contains(written, "fl310") {
			t.Errorf("%s: contact message %q: want FL310, on the STAR %v", tc.route, written, tc.onSTAR)
		}
	}
}

// TestContactMessageReportsViaExceptAltitude verifies that the altitude
// excepted from a climb via SID or descend via STAR is reported on initial
// contact (AIM 5-2-9, 5-4-1), and that an arrival held at it reports its
// altitude rather than descending.
func TestContactMessageReportsViaExceptAltitude(t *testing.T) {
	newArrival := func(t *testing.T, initialAltitude float32) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  initialAltitude,
			InitialSpeed:     250,
		})
	}
	check := func(t *testing.T, rt *speech.RadioTransmission, r *rand.Rand, want, unwanted string) {
		t.Helper()
		written := strings.ToLower(writtenForTest(t, rt, r))
		if !strings.Contains(written, want) || (unwanted != "" && strings.Contains(written, unwanted)) {
			t.Errorf("contact message %q: want %q without %q", written, want, unwanted)
		}
	}

	t.Run("ArrivalDescending", func(t *testing.T) {
		f := newArrival(t, 11000)
		f.DescendViaSTARExcept(8000)
		check(t, f.nav.ContactMessage("DETGY1", "", false, false), f.nav.Rand, "11,000 for 8,000 descending via", "")
	})

	t.Run("ArrivalHeld", func(t *testing.T) {
		f := newArrival(t, 8000)
		f.DescendViaSTARExcept(8000)
		check(t, f.nav.ContactMessage("DETGY1", "", false, false), f.nav.Rand, "8,000", "descending")
	})

	t.Run("Departure", func(t *testing.T) {
		f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500})
		f.ClimbViaSIDExcept(10000)
		check(t, f.nav.DepartureMessage("SKORR5", false), f.nav.Rand, "2,500 for 10,000 climbing via", "")
	})

	t.Run("DepartureToCruise", func(t *testing.T) {
		f := newDepartureOnSID(t, ArrivalConfig{InitialAltitude: 2500})
		f.ClimbViaSID()
		check(t, f.nav.DepartureMessage("SKORR5", false), f.nav.Rand, "climbing via", " for ")
	})
}

// TestContactMessageOnSTARAtAssignedAltitude verifies that an arrival on a
// STAR that has leveled at its assigned altitude, give or take the few feet
// of a level-off, reports that altitude alone rather than "at 12,000 for
// 12,000", while one still descending to it reports both.
func TestContactMessageOnSTARAtAssignedAltitude(t *testing.T) {
	newArrival := func(t *testing.T, initialAltitude float32) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        "SAJUL/a10000/star DETGY/a7000/star HAUPT/a6000/star",
			DepartureAirport: "KMCO",
			ArrivalAirport:   "KJFK",
			AircraftType:     "A320",
			InitialAltitude:  initialAltitude,
			InitialSpeed:     250,
		})
	}
	written := func(t *testing.T, f *FlightTest) string {
		t.Helper()
		f.AssignAltitude(12000)
		return strings.ToLower(writtenForTest(t, f.nav.ContactMessage("DETGY1", "", false, false), f.nav.Rand))
	}

	if w := written(t, newArrival(t, 12020)); !strings.Contains(w, "12,000") || strings.Contains(w, "for 12,000") {
		t.Errorf("contact message %q: want 12,000 alone", w)
	}
	if w := written(t, newArrival(t, 13000)); !strings.Contains(w, "13,000") || !strings.Contains(w, "12,000") {
		t.Errorf("contact message %q: want 13,000 for 12,000", w)
	}
}

// TestContactMessageReportsDescentOnceStarted verifies that an aircraft
// level ahead of a lower restriction reports its altitude alone, and that it
// reports leaving it only once it has started down.
func TestContactMessageReportsDescentOnceStarted(t *testing.T) {
	newOverflight := func(t *testing.T, route string) *FlightTest {
		return NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        route,
			DepartureAirport: "KIPT",
			ArrivalAirport:   "KIAD",
			AircraftType:     "A320",
			InitialAltitude:  8000,
			InitialSpeed:     250,
		})
	}
	written := func(t *testing.T, f *FlightTest) string {
		t.Helper()
		return strings.ToLower(writtenForTest(t, f.nav.ContactMessage("", "", false, false), f.nav.Rand))
	}
	leaving := func(w string) bool { return strings.Contains(w, "leaving") || strings.Contains(w, "out of") }
	summary := func(f *FlightTest) string {
		return f.nav.Summary(f.rules, &wx.Model{}, f.simTime, rand.Make(), nil)
	}

	t.Run("RouteRestriction", func(t *testing.T) {
		f := newOverflight(t, "LIRCH BINNS HYPER SIGBE/a7000")
		if w := written(t, f); !strings.Contains(w, "8,000") || strings.Contains(w, "7,000") || leaving(w) {
			t.Errorf("level contact message %q: want 8,000 alone", w)
		}
		if s := summary(f); !strings.Contains(s, "At 8,000; will descend to 7,000") {
			t.Errorf("level summary %q: want a pending descent", s)
		}

		f.StepUntil("started descending", func() bool { return f.nav.FlightState.AltitudeRate < 0 })
		if w := written(t, f); !strings.Contains(w, "7,000") || !leaving(w) {
			t.Errorf("descending contact message %q: want leaving for 7,000", w)
		}
		if s := summary(f); !strings.Contains(s, "Descending to 7,000") {
			t.Errorf("descending summary %q: want descending to 7,000", s)
		}
	})

	t.Run("CrossingRestriction", func(t *testing.T) {
		f := newOverflight(t, "LIRCH BINNS HYPER SIGBE")
		ar := av.MakeAtAltitudeRestriction(7000)
		f.nav.CrossFixAt("SIGBE", &ar, nil, f.temp())
		if w := written(t, f); !strings.Contains(w, "cross") || !strings.Contains(w, "sigbe") ||
			!strings.Contains(w, "7,000") || leaving(w) {
			t.Errorf("level contact message %q: want 8,000 to cross SIGBE at 7,000", w)
		}

		f.StepUntil("started descending", func() bool { return f.nav.FlightState.AltitudeRate < 0 })
		if w := written(t, f); !strings.Contains(w, "sigbe") || !leaving(w) {
			t.Errorf("descending contact message %q: want leaving to cross SIGBE", w)
		}
	})
}

func TestSayAltitudeReportsPendingAssignedAltitude(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY HAUPT",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  8000,
		InitialSpeed:     250,
	})

	f.AssignAltitude(3000)
	intent, ok := f.nav.SayAltitude().(speech.ReportAltitudeIntent)
	if !ok {
		t.Fatalf("expected ReportAltitudeIntent, got %T", intent)
	}
	if intent.Assigned == nil || *intent.Assigned != 3000 {
		t.Fatalf("expected say altitude to report Assigned=3000, got %v", intent.Assigned)
	}
	if intent.Direction != speech.AltitudeDescend {
		t.Fatalf("expected descent direction, got %v", intent.Direction)
	}
}
