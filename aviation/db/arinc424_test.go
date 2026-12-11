// aviation/db/arinc424_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	"encoding/json"
	"fmt"
	"maps"
	gomath "math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// TestParseHoldingPattern tests the parsing of holding pattern records from actual CIFP data.
// Holds are embedded in procedure waypoints with HF, HA, or HM path terminators.
func TestParseHoldingPattern(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		procName string // procedure name to pass to extractHoldsFromSSA
		wantHold av.Hold
		wantOk   bool
	}{
		{
			name:     "KJFK ILS 04R missed approach hold at DPK (HM, time-based)",
			line:     "SUSAP KJFKK6FI04R  I      070DPK  K6D 0VE  L   HM                     2581T010    + 04000                           0 NS   300201709",
			procName: "I04R",
			wantHold: av.Hold{
				Fix:             "DPK",
				InboundCourse:   258.1,
				TurnDirection:   av.TurnLeft,
				LegLengthNM:     0,
				LegMinutes:      1.0,
				MinimumAltitude: 4000,
				MaximumAltitude: 0,
				HoldingSpeed:    0,
				Procedure:       "I04R",
			},
			wantOk: true,
		},
		{
			name:     "KJFK ILS 04L missed approach hold at DUFFY (HM, time-based, right turn)",
			line:     "SUSAP KJFKK6FI04L  I      060DUFFYK6PC0EE  L   HM                     2420T010    + 03000                           0 NS   300131310",
			procName: "I04L",
			wantHold: av.Hold{
				Fix:             "DUFFY",
				InboundCourse:   242.0,
				TurnDirection:   av.TurnLeft,
				LegLengthNM:     0,
				LegMinutes:      1.0,
				MinimumAltitude: 3000,
				MaximumAltitude: 0,
				HoldingSpeed:    0,
				Procedure:       "I04L",
			},
			wantOk: true,
		},
		{
			name:     "invalid record - not HF/HA/HM terminator",
			line:     "SUSAP KJFKK6FI04R  I      060DPK  K6D 0VY      CF DPK K6      0000000004100080D   + 04000                           0 NS   300191212",
			procName: "I04R",
			wantHold: av.Hold{},
			wantOk:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create properly formatted 134-byte line (132 chars + \r + \n)
			line := make([]byte, 134)
			copy(line, tt.line)
			// Pad with spaces up to column 132
			for i := len(tt.line); i < 132; i++ {
				line[i] = ' '
			}
			line[132] = '\r'
			line[133] = '\n'

			// Parse the SSA record and extract holds
			rec := parseSSA(line)
			gotHold, gotOk := extractHoldsFromSSA(rec, tt.procName, "IAP")

			if gotOk != tt.wantOk {
				t.Errorf("extractHoldsFromSSA() ok = %v, want %v", gotOk, tt.wantOk)
			}

			if gotOk && !holdsEqual(gotHold, tt.wantHold) {
				t.Errorf("extractHoldsFromSSA() mismatch\ngot:  %+v\nwant: %+v", gotHold, tt.wantHold)
			}
		})
	}
}

func holdsEqual(a, b av.Hold) bool {
	const epsilon = 0.01
	return a.Fix == b.Fix &&
		gomath.Abs(float64(a.InboundCourse-b.InboundCourse)) < epsilon &&
		a.TurnDirection == b.TurnDirection &&
		gomath.Abs(float64(a.LegLengthNM-b.LegLengthNM)) < epsilon &&
		gomath.Abs(float64(a.LegMinutes-b.LegMinutes)) < epsilon &&
		a.MinimumAltitude == b.MinimumAltitude &&
		a.MaximumAltitude == b.MaximumAltitude &&
		a.HoldingSpeed == b.HoldingSpeed &&
		a.Procedure == b.Procedure
}

func TestParseARINC424LocalizerNavaid(t *testing.T) {
	line := []byte(strings.Repeat(" ", 132))
	copy(line[0:], "SUSA")
	line[4] = 'P'
	copy(line[6:], "KEWR")
	copy(line[10:], "K6")
	line[12] = 'I'
	copy(line[13:], "IEZA")
	line[21] = '1' // continuation record number: primary record
	copy(line[32:], "N40414355")
	copy(line[41:], "W074094163")
	result := ParseARINC424(strings.NewReader(string(line) + "\r\n"))

	nav, ok := result.Navaids["IEZA"]
	if !ok {
		t.Fatal("expected IEZA localizer navaid")
	}
	if nav.Type != "LOC" {
		t.Fatalf("expected LOC navaid type, got %q", nav.Type)
	}
	if nav.Location.IsZero() {
		t.Fatal("expected IEZA localizer location")
	}
}

func TestParseARINC424StationDeclination(t *testing.T) {
	for _, tc := range []struct {
		subsection  byte
		field       string
		declination float32
		ok          bool
	}{
		{' ', "E0150", -15, true},
		{' ', "W0120", 12, true},
		{' ', "T0000", 0, true},  // oriented to true north
		{' ', "G0000", 0, false}, // oriented to grid north: no usable declination
		{'B', "W0120", 0, false}, // an NDB's record has its local variation here
	} {
		line := []byte(strings.Repeat(" ", 132))
		copy(line[0:], "SUSA")
		line[4] = 'D'
		line[5] = tc.subsection
		copy(line[13:], "SMO")
		line[21] = '1'
		copy(line[32:], "N34003700")
		copy(line[41:], "W118272400")
		copy(line[74:], tc.field)
		copy(line[93:], "SANTA MONICA")

		result := ParseARINC424(strings.NewReader(string(line) + "\r\n"))
		nav, ok := result.Navaids["SMO"]
		if !ok {
			t.Fatalf("%q: expected SMO navaid", tc.field)
		}
		if nav.HasDeclination != tc.ok || nav.Declination != tc.declination {
			t.Errorf("%q: expected declination %g, %v; got %g, %v", tc.field, tc.declination, tc.ok,
				nav.Declination, nav.HasDeclination)
		}
	}
}

func TestParseARINC424DMENavaidElevation(t *testing.T) {
	line := []byte(strings.Repeat(" ", 132))
	copy(line[0:], "SUSA")
	line[4] = 'D'
	line[5] = ' '
	copy(line[13:], "IEZA")
	line[21] = '1'
	copy(line[51:], "IEZA")
	copy(line[55:], "N40414355")
	copy(line[64:], "W074094163")
	copy(line[79:], "00033")
	copy(line[93:], "NEWARK LIBERTY INTL")

	result := ParseARINC424(strings.NewReader(string(line) + "\r\n"))

	nav, ok := result.Navaids["IEZA"]
	if !ok {
		t.Fatal("expected IEZA DME navaid")
	}
	if nav.Type != "DME" {
		t.Fatalf("expected DME navaid type, got %q", nav.Type)
	}
	if !nav.HasDME {
		t.Fatal("expected IEZA DME data")
	}
	if !nav.HasDMEElevation {
		t.Fatal("expected IEZA DME elevation")
	}
	if nav.DMEElevation != 33 {
		t.Fatalf("expected IEZA DME elevation 33, got %d", nav.DMEElevation)
	}
	if nav.DMELocation.IsZero() {
		t.Fatal("expected IEZA DME location")
	}

	db := StaticDatabase{Navaids: result.Navaids}
	location, elevation, ok := db.LookupDME("ieza")
	if !ok {
		t.Fatal("expected IEZA DME lookup")
	}
	if location.IsZero() {
		t.Fatal("expected IEZA DME lookup location")
	}
	if elevation != 33 {
		t.Fatalf("expected IEZA DME lookup elevation 33, got %d", elevation)
	}
}

func TestParseARINC424LocalizerDoesNotOverwriteDME(t *testing.T) {
	dme := []byte(strings.Repeat(" ", 132))
	copy(dme[0:], "SUSA")
	dme[4] = 'D'
	dme[5] = ' '
	copy(dme[13:], "IEZA")
	dme[21] = '1'
	copy(dme[51:], "IEZA")
	copy(dme[55:], "N40414355")
	copy(dme[64:], "W074094163")
	copy(dme[79:], "00033")

	loc := []byte(strings.Repeat(" ", 132))
	copy(loc[0:], "SUSA")
	loc[4] = 'P'
	copy(loc[6:], "KEWR")
	copy(loc[10:], "K6")
	loc[12] = 'I'
	copy(loc[13:], "IEZA")
	loc[21] = '1'
	copy(loc[32:], "N40400000")
	copy(loc[41:], "W074000000")

	result := ParseARINC424(strings.NewReader(string(dme) + "\r\n" + string(loc) + "\r\n"))

	nav, ok := result.Navaids["IEZA"]
	if !ok {
		t.Fatal("expected IEZA navaid")
	}
	if nav.Type != "DME" {
		t.Fatalf("expected localizer record to preserve DME navaid type, got %q", nav.Type)
	}
	if !nav.HasDMEElevation || nav.DMEElevation != 33 {
		t.Fatalf("expected preserved DME elevation 33, got %d", nav.DMEElevation)
	}
}

// An FM leg is a course from the fix, which the aircraft flies as a ground
// track; a VM leg is a magnetic heading. Both are the last leg of a runway
// transition here: KIAH NNCEE2 ends with a 267 course off HOWLN and KIAH
// OHIIO4 with a 265 heading off PNUUT.
func TestParseARINC424CourseVersusHeadingLegs(t *testing.T) {
	lines := []string{
		"SUSAP KIAHK4ENNCEE26RW09  010BEDLMK4PC0E       IF                                 + 10000     18000250                     218872312",
		"SUSAP KIAHK4ENNCEE26RW09  060HOWLNK4PC0EY      TF                                   06000          210                     218922312",
		"SUSAP KIAHK4ENNCEE26RW09  070HOWLNK4PC0EE      FM AEX K4      239717392672    D                                            218932312",
		"SUSAP KIAHK4EOHIIO43RW09  010PNUUTK4EA0E       IF                                             18000                        219071707",
		"SUSAP KIAHK4EOHIIO43RW09  020KIAH K4PA0AE      VM                     2650                                                 219081707",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	for _, tc := range []struct {
		star    string
		fix     string
		heading int16
		isTrack bool
	}{
		{star: "NNCEE2", fix: "HOWLN", heading: 267, isTrack: true},
		{star: "OHIIO4", fix: "PNUUT", heading: 265, isTrack: false},
	} {
		wps := result.Airports["KIAH"].STARs[tc.star].RunwayWaypoints["9"]
		if len(wps) == 0 {
			t.Errorf("%s: no runway 9 waypoints", tc.star)
			continue
		}
		wp := wps[len(wps)-1]
		if wp.Fix != tc.fix {
			t.Errorf("%s: expected last fix %q, got %q", tc.star, tc.fix, wp.Fix)
		}
		h, ok := wp.HeadingAction()
		if !ok || h.Heading != tc.heading {
			t.Errorf("%s/%s: expected heading %d, got %+v", tc.star, wp.Fix, tc.heading, h)
		}
		if h.Track != tc.isTrack {
			t.Errorf("%s/%s: expected track %v, got %v", tc.star, wp.Fix, tc.isTrack, h.Track)
		}
	}
}

// A VI leg is a heading flown until the course of the following CF leg to its
// fix is intercepted, at which point the aircraft goes direct to that fix.
// KSAN SHAMU1 leaves SHAMU on a 135 heading and joins the 075 course to SARGS
// rather than turning direct to it. SARGS is 8nm out on the MZB 255 radial and
// the leg flies it inbound, so the trigger gives that radial: it names the
// line, and SARGS the direction along it.
func TestParseARINC424CourseIntercept(t *testing.T) {
	lines := []string{
		"SUSAD        MZB   K2011780VTHW N32465595W117133152    N32465595W117133152E0150000102     NARMISSION BAY                   256332208",
		"SUSAP KSANK2ESHAMU13RW09  010SHAMUK2PC0E       IF                                             18000                        081981310",
		"SUSAP KSANK2ESHAMU13RW09  020         0        VI                     1350                                                 081990804",
		"SUSAP KSANK2ESHAMU13RW09  030SARGSK2EA0EE      CF MZB K2      2550008007500055D                                            082002103",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	wps := result.Airports["KSAN"].STARs["SHAMU1"].RunwayWaypoints["9"]
	if got, want := av.WaypointArray(wps).Encode(), "SHAMU/h135/@crsMZB-R255 SARGS"; got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}

	groups := wps[0].ActionGroups()
	if len(groups) != 1 {
		t.Fatalf("expected one action group at SHAMU, got %d", len(groups))
	}
	if hdg := groups[0].Actions.Heading; hdg.Heading != 135 || hdg.Track {
		t.Errorf("expected heading 135, got %+v", hdg)
	}
	if until := groups[0].Until; until.Type != av.WaypointActionCourse || until.Course != 255 ||
		until.CourseFix != "MZB" {
		t.Errorf("expected a course termination on the MZB 255 radial, got %+v", until)
	}
}

// The HUSKR transition of the KLNK ILS 18-Y flies a 199 heading off HUSKR to
// intercept the 177 localizer course to ESACO. Its LNK transition instead
// reverses course with an FC/CI pair: a 357 track from JUSAM for 5.3nm, then
// a right turn to 147 to intercept the localizer.
// A runway's threshold is the CIFP's landing threshold point; its takeoff
// roll starts the displaced threshold distance short of that, along the
// runway. KSLC 35's threshold is displaced 324 feet and 17's isn't.
func TestParseARINC424RunwayStart(t *testing.T) {
	pad := func(s string) string { return s + strings.Repeat(" ", 132-len(s)) }
	lines := []string{
		pad("SUSAP KSLCK2GRW17    0095961690 N40475610W111574346         +1269804222000055150IIBNT2"),
		pad("SUSAP KSLCK2GRW35    0095963490 N40462450W111574345         +1271304227032455150IIUTJ1"),
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	runways := result.Airports["KSLC"].Runways
	rwy := func(id string) av.Runway {
		i := slices.IndexFunc(runways, func(r av.Runway) bool { return string(r.Id) == id })
		if i == -1 {
			t.Fatalf("no runway %s in %v", id, runways)
		}
		return runways[i]
	}
	r17, r35 := rwy("17"), rwy("35")
	if r17.Start != r17.Threshold {
		t.Errorf("17: start %v, want its threshold %v", r17.Start, r17.Threshold)
	}
	if d := math.NMDistance2LL(r35.Start, r35.Threshold); gomath.Abs(float64(d-324*math.FeetToNauticalMiles)) > 0.001 {
		t.Errorf("35: start is %.4f nm from the threshold, want %.4f", d, 324*math.FeetToNauticalMiles)
	}
	// The start is behind the threshold on the runway's line.
	along := math.Heading2LL(r35.Threshold, r17.Threshold)
	back := math.Heading2LL(r35.Threshold, r35.Start)
	if math.HeadingDifference(along, back) < 179 {
		t.Errorf("35: start is %.1f true from the threshold; the runway runs %.1f", back, along)
	}
}

// Approaches are typed and named by the route type letter that starts their
// CIFP identifier; a kind vice doesn't know is left out.
func TestParseARINC424ApproachTypes(t *testing.T) {
	// The final approach of KLNK's ILS Y 18, with its identifier and route
	// type replaced.
	records := func(letter byte) string {
		lines := []string{
			"SUSAP KLNKK3F%c18   %c      010ESACOK3PC0E  I    IF IOCZK3      35730110        PI  J 032000290018000                 0 NS   439882110",
			"SUSAP KLNKK3F%c18   %c      020CLONEK3PC0E  F    CF IOCZK3      3573007217700038PI  H 0290002837        -300LNK   K3D 0 NS   439892110",
			"SUSAP KLNKK3F%c18   %c      030RW18 K3PG0GY M    CF IOCZK3      3573002317700049PI    01250             -300          0 NS   439902110",
		}
		var s string
		for _, l := range lines {
			s += fmt.Sprintf(l, letter, letter) + "\r\n"
		}
		return s
	}

	for _, tc := range []struct {
		letter byte
		typ    av.ApproachType
		name   string
	}{
		{'I', av.ILSApproach, "ILS Runway 18"},
		{'L', av.LocalizerApproach, "Localizer Runway 18"},
		{'B', av.LocalizerApproach, "Localizer Back Course Runway 18"},
		{'X', av.LDAApproach, "LDA Runway 18"},
		{'R', av.RNAVApproach, "RNAV Runway 18"},
		{'H', av.RNAVApproach, "RNAV Runway 18"},
		{'P', av.RNAVApproach, "GPS Runway 18"},
		{'V', av.VORApproach, "VOR Runway 18"},
		{'S', av.VORApproach, "VOR Runway 18"},
		{'D', av.VORApproach, "VOR DME Runway 18"},
		{'N', av.NDBApproach, "NDB Runway 18"},
		{'Q', av.NDBApproach, "NDB DME Runway 18"},
		{'T', av.UnknownApproach, ""}, // TACAN: not in the FAA's file, so not handled
	} {
		result := ParseARINC424(strings.NewReader(records(tc.letter)))
		approaches := result.Airports["KLNK"].Approaches
		if tc.typ == av.UnknownApproach {
			if len(approaches) != 0 {
				t.Errorf("%c: expected no approach, got %v", tc.letter, approaches)
			}
			continue
		}
		id := string(tc.letter) + "18"
		if tc.letter == 'H' {
			id = "R18"
		}
		appr, ok := approaches[id]
		if !ok {
			t.Errorf("%c: no %s approach in %v", tc.letter, id, approaches)
		} else if appr.Type != tc.typ {
			t.Errorf("%c: type %s, expected %s", tc.letter, appr.Type, tc.typ)
		} else if appr.FullName != tc.name {
			t.Errorf("%c: named %q, expected %q", tc.letter, appr.FullName, tc.name)
		}
	}
}

func TestParseARINC424ApproachCourseIntercept(t *testing.T) {
	lines := []string{
		"SUSAP KLNKK3FI18-Y AHUSKR 010HUSKRK3EA0E  A    IF                                             18000                 0 NS   439802110",
		"SUSAP KLNKK3FI18-Y AHUSKR 020         0        VI                     1990        + 03200                           0 NS   439812110",
		"SUSAP KLNKK3FI18-Y AHUSKR 030ESACOK3PC0EE B    CF IOCZK3      3573011017730055PI  + 03200                           0 NS   439822110",
		"SUSAP KLNKK3FI18-Y ALNK   010LNK  K3D 0V  A    IF                                 + 03200     18000                 0 NS   439832110",
		"SUSAP KLNKK3FI18-Y ALNK   020JUSAMK3PC0E       TF                                 + 03200                           0 NS   439842110",
		"SUSAP KLNKK3FI18-Y ALNK   030JUSAMK3PC0E       FC LNK K3      3208012035700053D   + 03200                           0 NS   439852301",
		"SUSAP KLNKK3FI18-Y ALNK   040         0    R   CIY                    1470                                          0 NS   439862301",
		"SUSAP KLNKK3FI18-Y ALNK   050ESACOK3PC0EE B    CF IOCZK3      3573011017730072PI  + 03200                           0 NS   439872110",
		"SUSAP KLNKK3FI18-Y I      010ESACOK3PC0E  I    IF IOCZK3      35730110        PI  J 032000290018000                 0 NS   439882110",
		"SUSAP KLNKK3FI18-Y I      020CLONEK3PC0E  F    CF IOCZK3      3573007217700038PI  H 0290002837        -300LNK   K3D 0 NS   439892110",
		"SUSAP KLNKK3FI18-Y I      030RW18 K3PG0GY M    CF IOCZK3      3573002317700049PI    01250             -300          0 NS   439902110",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	appr, ok := result.Airports["KLNK"].Approaches["IY18"]
	if !ok {
		t.Fatalf("expected KLNK IY18 approach, got %v", result.Airports["KLNK"].Approaches)
	}
	if appr.FullName != "ILS Y Runway 18" {
		t.Errorf("named %q, expected \"ILS Y Runway 18\"", appr.FullName)
	}

	transition := func(fix string) av.WaypointArray {
		idx := slices.IndexFunc(appr.Waypoints, func(wps av.WaypointArray) bool { return wps[0].Fix == fix })
		if idx == -1 {
			t.Fatalf("no %s transition in %v", fix, appr.Waypoints)
		}
		return appr.Waypoints[idx]
	}

	if got := transition("HUSKR").Encode(); !strings.Contains(got, "HUSKR/iaf/h199/@crs177 ") {
		t.Errorf("expected HUSKR to intercept the 177 course, got %q", got)
	}

	want := "LNK/a3200+/iaf JUSAM/a3200+/t357/@d5.3/rt147/@crs177 ESACO/a3200+/if CLONE/a2900+/faf"
	if got := transition("LNK").Encode(); got != want {
		t.Errorf("LNK transition: expected %q, got %q", want, got)
	}
}

// FC/CI course reversals in the other two shapes the CIFP uses, and the
// feeder transitions that begin with an FC leg. KDDC ILS 14's FLACK
// transition ends at its CI, which intercepts the common route's course to
// RAVEN; the transition splices onto the common route there, skipping WEROM.
// KPMD VOR 25's PMD transition begins with the FC, so PMD is its first fix.
// PANC ILS 7L's ENA transition is the common case: an FC from the navaid
// collinear with the CF that follows it, flown as direct to the CF's fix.
func TestParseARINC424CourseReversal(t *testing.T) {
	lines := []string{
		"SUSAP KDDCK3FI14   AEARPP 010EARPPK3EA0E  A    IF                                             18000                 0 DS   655832207",
		"SUSAP KDDCK3FI14   AEARPP 020WEROMK3PC0EE BL   AF DDC K3      323301400763    D   + 04600                           0 DS   655842207",
		"SUSAP KDDCK3FI14   AFLACK 010FLACKK3EA0E       IF                                             18000                 0 NS   655852207",
		"SUSAP KDDCK3FI14   AFLACK 020DDC  K3D 0V  A    TF                                 + 04400                           0 NS   655862207",
		"SUSAP KDDCK3FI14   AFLACK 030OWENJK3PC0E       TF                                 + 04400                           0 NS   655872207",
		"SUSAP KDDCK3FI14   AFLACK 040OWENJK3PC0E       FC DDC K3      3560010030600063D   + 04400                           0 NS   655882301",
		"SUSAP KDDCK3FI14   AFLACK 050         0 E  L   CIY                    1760        + 04400                           0 NS   655892301",
		"SUSAP KDDCK3FI14   I      010WEROMK3PC0E  I    IF IDDCK3      32580201        PI  J 046000440018000                 0 NS   655922207",
		"SUSAP KDDCK3FI14   I      020RAVENK3PC0E  F    CF IDDCK3      3258006714600134PI  H 0440004400            DDC   K3D 0 NS   655932207",
		"SUSAP KDDCK3FI14   I      030RW14 K3PG0GY M    CF IDDCK3      3258001214600055PI    02623             -300          0 NS   655942207",
		"SUSAP KPMDK2FS25   APMD   010PMD  K2D 0V  A    FC PMD K2      0000000007000135D   + 05200     18000                 0 DS   905902204",
		"SUSAP KPMDK2FS25   APMD   020         0    R   CIY                    1751                                          0 DS   905912506",
		"SUSAP KPMDK2FS25   APMD   030CIVOKK2PC0EE BR   CFYPMD K2      0851012026510014D   + 05200                           0 DS   905922204",
		"SUSAP KPMDK2FS25   S      010CIVOKK2PC0E  I    IF PMD K2      08510120        D   + 05200     18000                 0 DS   905932204",
		"SUSAP KPMDK2FS25   S      011WUGITK2PC0E       CF PMD K2      0851007026510050D   + 04300                           0 DS   905942204",
		"SUSAP KPMDK2FS25   S      020THEROK2PC0E  F    CF PMD K2      0851004026510030D   + 04000                 PMD   K2D 0 DS   905952204",
		"SUSAP KPMDK2FS25   S      030EKOTYK2PC0EY M    CF PMD K2      0851000326510022D     02807             -304          0 DS   905972204",
		"SCANP PANCPAFI07L  AENA   010ENA  PAD 0V  A    FC ENA PA      0000000001140367D   + 02000     18000                 0 DS   105491202",
		"SCANP PANCPAFI07L  AENA   020AINKKPAPC0EE B    CF ITGNPA      2539016801140020PI  + 02000                           0 DS   105501802",
		"SCANP PANCPAFI07L  I      010AINKKPAPC0E  I    IF ITGNPA      25390168        PI  J 020000160018000                 0 DS   105511802",
		"SCANP PANCPAFI07L  I      011WUGSIPAPC0E       CF ITGNPA      2539012007400049PI  B 0330001600                      0 DS   105522310",
		"SCANP PANCPAFI07L  I      020WEBBIPAPC0E  F    CF ITGNPA      2539006407400056PI  H 0160001600            TED   PAD 0 DS   105531911",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	for _, tc := range []struct {
		airport        av.ICAOAirportCode
		approach, want string
	}{
		{"KDDC", "I14", "FLACK DDC/a4400+/iaf OWENJ/a4400+/t306/@d6.3/lt176/@crs146 RAVEN/a4400+/faf"},
		{"KPMD", "S25", "PMD/a5200+/iaf/t070/@d13.5/rt175/@crs265 CIVOK/a5200+/if WUGIT/a4300+ THERO/a4000+/faf"},
		{"PANC", "I7L", "ENA/a2000+/iaf AINKK/a2000+/if WUGSI/a1600-3300 WEBBI/a1600+/faf"},
	} {
		appr, ok := result.Airports[tc.airport].Approaches[tc.approach]
		if !ok {
			t.Fatalf("expected %s %s approach, got %v", tc.airport, tc.approach, result.Airports[tc.airport].Approaches)
		}
		first, _, _ := strings.Cut(tc.want, " ")
		first, _, _ = strings.Cut(first, "/")
		idx := slices.IndexFunc(appr.Waypoints, func(wps av.WaypointArray) bool { return wps[0].Fix == first })
		if idx == -1 {
			t.Errorf("%s %s: no transition starting at %s in %v", tc.airport, tc.approach, first, appr.Waypoints)
		} else if got := appr.Waypoints[idx].Encode(); got != tc.want {
			t.Errorf("%s %s: expected %q, got %q", tc.airport, tc.approach, tc.want, got)
		}
	}
}

// RF legs give the arc's center fix and its radius in thousandths of a
// nautical mile; both are used rather than searching for a circle that
// matches the leg's length.
func TestParseARINC424ConstantRadiusArc(t *testing.T) {
	lines := []string{
		"SUSAP KIAHK4FH09-Y AHOWLN 010HOWLNK4PC0E  B    IF                                   06000     18000210              A-FS   222171406",
		"SUSAP KIAHK4FH09-Y AHOWLN 020TEXXNK4PC0E    010TF                                 + 06000                           A FS   222181406",
		"SUSAP KIAHK4FH09-Y AHOWLN 030HHOOGK4PC0E   R010RF       0025402672    34520035    + 04900                 CFBSR K4PCA FS   222191406",
		"SUSAP KIAHK4FH09-Y AHOWLN 040SAYNOK4PC0EE  R010RF       0025403452    08690045    + 03000                 CFBSR K4PCA FS   222201406",
		"SUSAP KIAHK4FH09-Y H      010SAYNOK4PC0E  I    IF                                 + 03000     18000                 A FS   222261406",
		"SUSAP KIAHK4FH09-Y H      020HYWAYK4PC1E  F 010TF                                 + 02000                 RW09  K4PGA FS   222271406",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	appr, ok := result.Airports["KIAH"].Approaches["RY9"]
	if !ok {
		t.Fatalf("expected KIAH RY9 approach, got %v", result.Airports["KIAH"].Approaches)
	}
	var arc *av.DMEArc
	for _, wps := range appr.Waypoints {
		if idx := slices.IndexFunc(wps, func(wp av.Waypoint) bool { return wp.Fix == "TEXXN" }); idx != -1 {
			arc = wps[idx].Arc()
		}
	}
	if arc == nil {
		t.Fatalf("expected an arc at TEXXN in %v", appr.Waypoints)
	}
	if arc.Fix != "CFBSR" {
		t.Errorf("expected arc center fix CFBSR, got %q", arc.Fix)
	}
	if arc.Radius != 2.54 {
		t.Errorf("expected arc radius 2.54, got %f", arc.Radius)
	}
	if arc.Direction != av.DMEArcDirectionClockwise {
		t.Errorf("expected clockwise arc, got %v", arc.Direction)
	}
}

// The KJFK DEEZZ6 leaves 31L/R on a heading to 520' and then via SKORR to
// YNKEE, where it ends in vectors; 4L/R climb to 520' before vectors. The
// common route and enroute transitions pick up at DEEZZ.
func TestParseARINC424SID(t *testing.T) {
	lines := []string{
		"SUSAP KJFKK6AJFK     0     145YHN40382374W073464329W013000013         1800018000C    MNAR    JOHN F KENNEDY INTL           300791912",
		"SUSAP KJFKK6DDEEZZ64RW04L 010         0        VA                     0438        + 00520     18000       KJFK  K6PA       301432603",
		"SUSAP KJFKK6DDEEZZ64RW04L 020PONAEK6PC0EY      DF                                                                          301442603",
		"SUSAP KJFKK6DDEEZZ64RW04L 030         0 E      VM                     0990                                                 301452603",
		"SUSAP KJFKK6DDEEZZ64RW04R 010         0        VA                     0438        + 00520     18000                        301462603",
		"SUSAP KJFKK6DDEEZZ64RW04R 020         0 E      VM                     0990                                                 301472603",
		"SUSAP KJFKK6DDEEZZ64RW31B 010         0        VA                     3138        + 00520     18000                        301482603",
		"SUSAP KJFKK6DDEEZZ64RW31B 020SKORRK6PC0E   L   DF                                 + 02500          210               -     301492603",
		"SUSAP KJFKK6DDEEZZ64RW31B 030CESIDK6PC0E       TF                                 + 02500          250               -     301502603",
		"SUSAP KJFKK6DDEEZZ64RW31B 040YNKEEK6PC0E       TF                                                                          301512603",
		"SUSAP KJFKK6DDEEZZ64RW31B 050YNKEEK6PC0EE      FM CCC K6      254205491870    D                                            301522603",
		"SUSAP KJFKK6DDEEZZ65      010DEEZZK6EA0E       IF                                             18000                        301532603",
		"SUSAP KJFKK6DDEEZZ65      020HEEROK6EA0EE      TF                                                                          301542603",
		"SUSAP KJFKK6DDEEZZ66CANDR 010HEEROK6EA0E       IF                                             18000                        301552603",
		"SUSAP KJFKK6DDEEZZ66CANDR 020KURNLK6EA0E       TF                                                                          301562603",
		"SUSAP KJFKK6DDEEZZ66CANDR 030CANDRK6EA0EE      TF                                                                          301572603",
		"SUSAP KJFKK6DDEEZZ66TOWIN 010HEEROK6EA0E       IF                                             18000                        301582603",
		"SUSAP KJFKK6DDEEZZ66TOWIN 020KURNLK6EA0E       TF                                                                          301592603",
		"SUSAP KJFKK6DDEEZZ66TOWIN 030CANDRK6EA0E       TF                                                                          301602603",
		"SUSAP KJFKK6DDEEZZ66TOWIN 040TOWINK6EA0EE      TF                                                                          301612603",
		"SUSAP KJFKK6GRW04L   0120790440 N40372318W073470505         -0028300012046057200IIHIQ1                                     305401709",
		"SUSAP KJFKK6GRW04R   0084000440 N40373154W073461324         -0028400012000053200IIJFK3                                     305412308",
		"SUSAP KJFKK6GRW13L   0100001340 N40392337W073471475         -0027900013090758200IITLK2                                     305422504",
		"SUSAP KJFKK6GRW13R   0145111340 N40384378W073483739         -0028100013204455200R                                          305432506",
		"SUSAP KJFKK6GRW22L   0084002240 N40384285W073451750         -0028300012000053200IIIWY3                                     305442308",
		"SUSAP KJFKK6GRW22R   0120792240 N40383276W073461069         -0028100013342459200IIJOC1                                     305452308",
		"SUSAP KJFKK6GRW31L   0145113140 N40375728W073465479         -0028100013326458200IIMOH1                                     305462308",
		"SUSAP KJFKK6GRW31R   0100003140 N40384260W073454483         -0028100013102742200IIRTH1                                     305472504",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	sid, ok := result.Airports["KJFK"].SIDs["DEEZZ6"]
	if !ok {
		t.Fatalf("expected KJFK DEEZZ6 SID, got %v", result.Airports["KJFK"].SIDs)
	}

	runways := map[av.RunwayID]string{
		"4L":  "KJFK-22R/h044/@a520+ PONAE/flyover/h099",
		"4R":  "KJFK-22L/h044/@a520+/h099",
		"31L": "KJFK-13R/h314/@a520+/ld SKORR/a2500+/s210- CESID/a2500+/s250- YNKEE/t187",
		"31R": "KJFK-13L/h314/@a520+/ld SKORR/a2500+/s210- CESID/a2500+/s250- YNKEE/t187",
	}
	if len(sid.RunwayTransitions) != len(runways) {
		t.Errorf("expected runway transitions for %v, got %v", slices.Sorted(maps.Keys(runways)),
			slices.Sorted(maps.Keys(sid.RunwayTransitions)))
	}
	for rwy, want := range runways {
		if got := sid.RunwayTransitions[rwy].Encode(); got != want {
			t.Errorf("runway %s: expected %q, got %q", rwy, want, got)
		}
	}
	if skorr := sid.RunwayTransitions["31L"][1]; skorr.Turn() != av.TurnLeft {
		t.Errorf("expected a left turn to SKORR, got %v", skorr.Turn())
	}

	if got := sid.Common.Encode(); got != "DEEZZ HEERO" {
		t.Errorf("expected common route DEEZZ HEERO, got %q", got)
	}
	if got := sid.EnrouteTransitions["TOWIN"].Encode(); got != "DEEZZ HEERO KURNL CANDR TOWIN" {
		t.Errorf("expected the TOWIN transition to start with the common route, got %q", got)
	}

	for _, tc := range []struct {
		runway                 av.RunwayID
		transition, exit, want string
	}{
		{"31L", "", "CANDR", "KJFK-13R/h314/@a520+/ld SKORR/a2500+/s210- CESID/a2500+/s250- YNKEE/t187 DEEZZ HEERO KURNL CANDR"},
		{"31L", "", "TOWIN", "KJFK-13R/h314/@a520+/ld SKORR/a2500+/s210- CESID/a2500+/s250- YNKEE/t187 DEEZZ HEERO KURNL CANDR TOWIN"},
		{"4R", "", "HEERO", "KJFK-22L/h044/@a520+/h099 DEEZZ HEERO"},
		{"4L", "", "SKORR", "KJFK-22R/h044/@a520+ PONAE/flyover/h099 DEEZZ HEERO"},
		{"31R", "", "SKORR", "KJFK-13L/h314/@a520+/ld SKORR/a2500+/s210-"},
		// An explicit transition is flown even though no fix of the route is the exit.
		{"4R", "TOWIN", "WHATE", "KJFK-22L/h044/@a520+/h099 DEEZZ HEERO KURNL CANDR TOWIN"},
		// An explicit transition still ends at the exit when the exit is on it.
		{"31L", "TOWIN", "KURNL", "KJFK-13R/h314/@a520+/ld SKORR/a2500+/s210- CESID/a2500+/s250- YNKEE/t187 DEEZZ HEERO KURNL"},
	} {
		wps, err := sid.Waypoints(tc.runway, tc.transition, tc.exit)
		if err != nil {
			t.Errorf("%s/%s: %v", tc.runway, tc.exit, err)
		} else if got := wps.Encode(); got != tc.want {
			t.Errorf("%s/%s: expected %q, got %q", tc.runway, tc.exit, tc.want, got)
		}
	}
	if _, err := sid.Waypoints("13L", "", "CANDR"); err == nil {
		t.Errorf("expected an error for a runway the SID doesn't serve")
	}
	if _, err := sid.Waypoints("31L", "CANDER", "CANDR"); err == nil {
		t.Errorf("expected an error for an unknown enroute transition")
	}
}

// runwayTransition is a SID runway transition and the waypoints it is
// expected to encode to.
type runwayTransition struct {
	airport av.ICAOAirportCode
	sid     string
	runway  av.RunwayID
	want    string
}

func checkRunwayTransitions(t *testing.T, result ARINC424Result, tests []runwayTransition) {
	t.Helper()
	for _, tc := range tests {
		sid, ok := result.Airports[tc.airport].SIDs[tc.sid]
		if !ok {
			t.Fatalf("expected %s %s SID, got %v", tc.airport, tc.sid, result.Airports[tc.airport].SIDs)
		}
		wps, ok := sid.RunwayTransitions[tc.runway]
		if !ok {
			t.Errorf("%s %s: no runway %s transition; have %v", tc.airport, tc.sid, tc.runway,
				slices.Sorted(maps.Keys(sid.RunwayTransitions)))
		} else if got := wps.Encode(); got != tc.want {
			t.Errorf("%s %s runway %s: expected %q, got %q", tc.airport, tc.sid, tc.runway, tc.want, got)
		}
	}
}

// SID legs to and along radials: DALLS1's headings to the LTJ 165 radial
// (VR) then a course to an altitude along it, DVT3's climb on the PXR 336
// radial from wherever the runway heading ends (FA after VA) and after a
// heading to intercept it (VI/FA), SUMMA2's headings to intercept courses
// that are the SEA VOR's radials (VI/CF with theta equal to the course),
// and FLOUT5's enroute transition that starts with a track from the fix it
// begins at (FC).
func TestParseARINC424SIDRadials(t *testing.T) {
	lines := []string{
		"SUSAP KDLSK1ADLS     0     050YHN45370968W121100579E015000247         1800018000C    MNAR    COLUMBIA GORGE RGNL/THE DALLES731961303",
		"SUSAP KDLSK1DDALLS11RW07  010         0        CA                     0690        + 00647     18000                        732021313",
		"SUSAP KDLSK1DDALLS11RW07  020         0        VR LTJ K1      1650    1200    D                                            732031313",
		"SUSAP KDLSK1DDALLS11RW07  030         0        CA                     1650        + 04000                                  732041313",
		"SUSAP KDLSK1DDALLS11RW07  040LTJ  K1D 0VE  L   DF                                                                          732052007",
		"SUSAP KDLSK1DDALLS11RW13  010         0        VR LTJ K1      1650    1296    D               18000                        732061313",
		"SUSAP KDLSK1DDALLS11RW13  020         0        CA                     1650        + 04000                                  732071313",
		"SUSAP KDLSK1DDALLS11RW13  030LTJ  K1D 0VE  L   DF                                                                          732082007",
		"SUSAP KDLSK1DDALLS11RW31  010         0        CA                     3060        + 00647     18000                        732091313",
		"SUSAP KDLSK1DDALLS11RW31  020         0    L   VRYLTJ K1      1650    1200    D                                            732101313",
		"SUSAP KDLSK1DDALLS11RW31  030         0        CA                     1650        + 04000                                  732111313",
		"SUSAP KDLSK1DDALLS11RW31  040LTJ  K1D 0VE  L   DF                                                                          732122007",
		"SUSAP KDLSK1GRW07    0046470730 N45371505W121103468               00212044050100D                                          732261303",
		"SUSAP KDLSK1GRW13    0050971300 N45372309W121102275               00211020050100D                                          732271313",
		"SUSAP KDLSK1GRW25    0046472530 N45371642W121093828               00243019643100I                                          732281702",
		"SUSAP KDLSK1GRW31    0050973100 N45364368W121094284               00239000050100D                                          732291313",
		"SUSAP KDVTK2ADVT     0     081YHN33411790W112045720E012001478         1800018000C    MNAR    PHOENIX DEER VALLEY           784940810",
		"SUSAP KDVTK2DDVT3  1RW07B 010         0        VA                     0740        + 02200     18000       PXR   K2D        785142308",
		"SUSAP KDVTK2DDVT3  1RW07B 020PXR  K2D 0V   L   FAYPXR K2      000000003360    D   + 04000                                  785152308",
		"SUSAP KDVTK2DDVT3  1RW07B 030PXR  K2D 0VE  L   DF                                                                          785162308",
		"SUSAP KDVTK2DDVT3  1RW25B 010         0        VA                     2540        + 01878     18000                        785172308",
		"SUSAP KDVTK2DDVT3  1RW25B 020         0    R   VIY                    0600                                                 785182308",
		"SUSAP KDVTK2DDVT3  1RW25B 030PXR  K2D 0V       FA PXR K2      000000003360    D   + 04000                                  785192308",
		"SUSAP KDVTK2DDVT3  1RW25B 040PXR  K2D 0VE  L   DF                                                                          785202308",
		"SUSAP KDVTK2GRW07L   0045000740 N33412098W112052203         +0414001455000051075V                                          786901705",
		"SUSAP KDVTK2GRW07R   0081960740 N33411322W112053597         +0411001445089842100R                                          786911705",
		"SUSAP KDVTK2GRW25L   0081962540 N33411761W112042062         +0420201475091640100R                                          786922302",
		"SUSAP KDVTK2GRW25R   0045002540 N33412407W112042890         +0420601477000048075V                                          786931612",
		"SUSAD        SEA   K1011680VTHW N47260734W122183462    N47260734W122183462E0190003482     NARSEATTLE                       258351702",
		"SUSAP KSEAK1ASEA     0     119YHN47265960W122184240E016000432         1800018000C    MNAR    SEATTLE-TACOMA INTL           120411807",
		"SUSAP KSEAK1DSUMMA21RW16L 010         0        VI                     1640                    18000                        123352002",
		"SUSAP KSEAK1DSUMMA21RW16L 020NEVJOK1PC0E       CF SEA K1      1610011016100130D                                            123362002",
		"SUSAP KSEAK1DSUMMA21RW16L 030         0        VI                     1310                                                 123372002",
		"SUSAP KSEAK1DSUMMA21RW16L 040SUMMAK1EA0EE      CF SEA K1      1458050814580320D                                            123382002",
		"SUSAP KSEAK1GRW16L   0119011640 N47274966W122182790         +0108800432000056150IISNQ3                                     128822004",
		"SUSAP KSEAK1GRW34R   0119013440 N47255222W122182894         +0082800347000060150IISEA2                                     128862501",
		"SUSAP KSBAK2ASBA     0     060YHN34253429W119502937E014000014         1800018000C    MNAR    SANTA BARBARA MUNI            093472309",
		"SUSAP KSBAK2DFLOUT53GVO   010FLOUTK2PC0E       FC GVO K2      1413017832100150D   + 06000     18000                        093881310",
		"SUSAP KSBAK2DFLOUT53GVO   020GVO  K2D 0VE      CF GVO K2      0000000032100030D                                            093890804",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	checkRunwayTransitions(t, result, []runwayTransition{
		{"KDLS", "DALLS1", "7", "KDLS-25/t069/@a647+/h120/@LTJ-R165/tLTJ-R165/@a4000+/ld LTJ"},
		{"KDLS", "DALLS1", "13", "KDLS-31/h130/@LTJ-R165/tLTJ-R165/@a4000+/ld LTJ"},
		{"KDLS", "DALLS1", "31", "KDLS-13/t306/@a647+/l120/@LTJ-R165/tLTJ-R165/@a4000+/ld LTJ"},
		{"KDVT", "DVT3", "7L", "KDVT-25R/h074/@a2200+/ltPXR-R336/@a4000+/ld PXR"},
		{"KDVT", "DVT3", "7R", "KDVT-25L/h074/@a2200+/ltPXR-R336/@a4000+/ld PXR"},
		{"KDVT", "DVT3", "25L", "KDVT-7R/h254/@a1878+/r060/@PXR-R336/tPXR-R336/@a4000+/ld PXR"},
		{"KDVT", "DVT3", "25R", "KDVT-7L/h254/@a1878+/r060/@PXR-R336/tPXR-R336/@a4000+/ld PXR"},
		{"KSEA", "SUMMA2", "16L", "KSEA-34R/h164/@crsSEA-R161 NEVJO/h131/@crsSEA-R146 SUMMA"},
	})

	flout5 := result.Airports["KSBA"].SIDs["FLOUT5"]
	if got, want := flout5.EnrouteTransitions["GVO"].Encode(), "FLOUT/t321/@d15.0 GVO"; got != want {
		t.Errorf("FLOUT5 GVO transition: expected %q, got %q", want, got)
	}
}

// A CF leg's course has to be joined when the leg before it leaves the
// aircraft somewhere other than a fix: BEACH4 climbs on a heading to 1400
// and then turns right onto the OGG 195 radial, its runway 20 transition
// flies the same radial from the runway, SKYL1 turns onto the OAK 125
// radial--and then flies direct to SIWBI, since that leg starts at SIXDY--
// and HLN5 comes back to HLN on a course that is no navaid's radial.
func TestParseARINC424SIDCourseToFix(t *testing.T) {
	lines := []string{
		"SPACD        OGG   PH011510VTH  N20542330W156251543    N20542330W156251543E0110000242     NARMAUI                          197302012",
		"SPACP PHOGPHAOGG     0     069YHN20535514W156254965E011000055         1800018000C    MNAR    KAHULUI                       234972011",
		"SPACP PHOGPHDBEACH41RW02  010         0        VA                     0240        + 01400     18000                        235481509",
		"SPACP PHOGPHDBEACH41RW02  020BEACHPHEA0EE  R   CFYOGG PH      1950014919500210D                                            235492002",
		"SPACP PHOGPHDBEACH41RW20  010BEACHPHEA0EE      CF OGG PH      1950014919500150D               18000                        235522002",
		"SPACP PHOGPHGRW02    0069980240 N20532091W156261075         +0032600055000062150IIOGG1                                     237912201",
		"SPACP PHOGPHGRW20    0069982040 N20541774W156252844         +0019800014000055150R                                          237932011",
		"SUSAD        OAK   K2011680VDHW N37433333W122132493    N37433333W122132493E0170000132     NAROAKLAND                       256712213",
		"SUSAP KOAKK2AOAK     0     105YHN37431654W122131614E014000009         1800018000C    MNAR    OAKLAND SAN FRANCISCO BAY     715532510",
		"SUSAP KOAKK2DSKYL1 1RW10B 010         0        VA                     0982        + 00409     18000                        717531909",
		"SUSAP KOAKK2DSKYL1 1RW10B 020SIXDYK2PC0E       CF OAK K2      1250006012500050D   B 0300001900                             717541909",
		"SUSAP KOAKK2DSKYL1 1RW10B 030SIWBIK2PC0E       CF OAK K2      1350015013500092D   + 05000                                  717551909",
		"SUSAP KOAKK2DSKYL1 1RW10B 040SIZXOK2PC0E       TF                                 + 09000                                  717561909",
		"SUSAP KOAKK2DSKYL1 1RW10B 050WAGESK2PC0EE      TF                                 + FL200                                  717571909",
		"SUSAP KOAKK2GRW10L   0054570980 N37434969W122131985         -0030800006000049150R                                          721782213",
		"SUSAP KOAKK2GRW10R   0062130980 N37434335W122133325         -0030100008000050150R                                          721792407",
		"SUSAD        HLN   K1011770VTHW N46362456W111571251    N46362456W111571251E0120038262     NARHELENA                        253922302",
		"SUSAP KHLNK1AHLN     0     090YHN46362420W111585980E012003877         1800018000C    MNAR    HELENA RGNL                   114772302",
		"SUSAP KHLNK1DHLN5  1RW05  010         0        VA                     0543        + 04277     18000                        115352302",
		"SUSAP KHLNK1DHLN5  1RW05  020         0    L   VIY                    3140                                                 115362302",
		"SUSAP KHLNK1DHLN5  1RW05  030HLN  K1D 0V       FA HLN K1      000000003400    D   + 08100                                  115372302",
		"SUSAP KHLNK1DHLN5  1RW05  040HLN  K1D 0VE  L   CFYHLN K1      0000000016000150D                                            115382302",
		"SUSAP KHLNK1GRW05    0046440540 N46362015W111595080         +1168603877000040075V                                          118612302",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	checkRunwayTransitions(t, result, []runwayTransition{
		{"PHOG", "BEACH4", "2", "PHOG-20/h024/@a1400+/rt195/@crsOGG-R195 BEACH"},
		{"PHOG", "BEACH4", "20", "PHOG-2/t195/@crsOGG-R195 BEACH"},
		{"KOAK", "SKYL1", "10L",
			"KOAK-28R/h098/@a409+/t125/@crsOAK-R125 SIXDY/a1900-3000 SIWBI/a5000+ SIZXO/a9000+ WAGES/a20000+"},
		{"KHLN", "HLN5", "5", "KHLN-23/h054/@a4277+/l314/@HLN-R340/tHLN-R340/@a8100+/lt160/@crs160 HLN"},
	})
}

// Every route in the CIFP has to survive being encoded in the scenario
// waypoint syntax and parsed back, since that is how "vice -routes" shows
// them and how scenarios reproduce them.
func TestCIFPRoutesRoundTrip(t *testing.T) {
	InitDB()

	// Emptied of everything it held, a waypoint's Extra is no different
	// from no Extra at all.
	normalize := func(wps av.WaypointArray) av.WaypointArray {
		wps = wps.Clone()
		for i := range wps {
			wps[i].Location = math.Point2LL{}
			if e := wps[i].Extra; e != nil {
				if len(e.ActionGroups) == 0 {
					e.ActionGroups = nil
				}
				if reflect.DeepEqual(*e, av.WaypointExtra{}) {
					wps[i].Extra = nil
				}
			}
		}
		return wps
	}

	failures := 0
	check := func(label string, wps av.WaypointArray) {
		if len(wps) == 0 || failures >= 20 {
			return
		}
		encoded := wps.Encode()
		// The route string is parsed the way scenario JSON is.
		var parsed av.WaypointArray
		err := json.Unmarshal([]byte(strconv.Quote(encoded)), &parsed)
		if err != nil {
			t.Errorf("%s: %q: %v", label, encoded, err)
			failures++
		} else if reencoded := parsed.Encode(); reencoded != encoded {
			t.Errorf("%s: %q re-encodes as %q", label, encoded, reencoded)
			failures++
		} else if a, b := normalize(wps), normalize(parsed); !reflect.DeepEqual(a, b) {
			t.Errorf("%s: %q parses back to different waypoints:\n%+v\n%+v", label, encoded, a, b)
			failures++
		}
	}

	for _, icao := range util.SortedMapKeys(DB.Airports) {
		ap := DB.Airports[icao]
		for name, sid := range ap.SIDs {
			for rwy, wps := range sid.RunwayTransitions {
				check(string(icao)+" "+name+" runway "+string(rwy), wps)
			}
			check(string(icao)+" "+name, sid.Common)
			for tr, wps := range sid.EnrouteTransitions {
				check(string(icao)+" "+name+" "+tr, wps)
			}
		}
		for name, star := range ap.STARs {
			for tr, wps := range star.Transitions {
				check(string(icao)+" "+name+" "+tr, wps)
			}
			check(string(icao)+" "+name, star.Common)
			for rwy, wps := range star.RunwayWaypoints {
				check(string(icao)+" "+name+" runway "+string(rwy), wps)
			}
		}
		for name, appr := range ap.Approaches {
			for i, wps := range appr.Waypoints {
				check(fmt.Sprintf("%s %s #%d", icao, name, i), wps)
			}
		}
	}
}

// A fly-over waypoint that ends a route type is coded B rather than Y: the
// KDAL FINGR1 transitions end by flying over FINGR. The common route's record
// for FINGR has the heading flown from it, which the transitions take on
// where they join it.
func TestParseARINC424FlyOverEndOfRoute(t *testing.T) {
	lines := []string{
		"SUSAP KDALK4EFINGR11BYP   010BYP  K4D 0V       IF                                             18000                        638292512",
		"SUSAP KDALK4EFINGR11BYP   020FINGRK4EA0EB      TF                                                                          638302512",
		"SUSAP KDALK4EFINGR12ALL   010FINGRK4EA0E       IF                                             18000                        638712512",
		"SUSAP KDALK4EFINGR12ALL   020KDAL K4PA0AE      VM                     2300                                                 638722512",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	star := result.Airports["KDAL"].STARs["FINGR1"]
	if got, want := star.Transitions["BYP"].Encode(), "BYP FINGR/flyover/h230"; got != want {
		t.Errorf("expected BYP transition %q, got %q", want, got)
	}
	if got, want := star.Common.Encode(), "FINGR/h230"; got != want {
		t.Errorf("expected the common route %q, got %q", want, got)
	}
}

// A STAR's records say which part of it they code by their route type; the
// common route's transition identifier only names the runways it serves.
// KSMF FEVTA1's common route is left blank, since it has runway transitions,
// and it has no enroute transitions to carry it. KRNO RYANN2 has nothing but
// a common route, named for the runway 17 parallels.
func TestParseARINC424STARCommonRoute(t *testing.T) {
	lines := []string{
		"SUSAP KSMFK2EFEVTA15      010FEVTAK2EA0E       IF                                             18000                        196092605",
		"SUSAP KSMFK2EFEVTA15      020ISYOHK2PC0E       TF                                                                          196102605",
		"SUSAP KSMFK2EFEVTA15      030ELKOEK2PC0EB      TF                                   04000                                  196112605",
		"SUSAP KSMFK2EFEVTA16RW17B 010ELKOEK2PC0E       IF                                   04000     18000                        196122605",
		"SUSAP KSMFK2EFEVTA16RW17B 020ELKOEK2PC0EE      FM BAM K2      230624993400    D                                            196132605",
		"SUSAP KSMFK2EFEVTA16RW35B 010ELKOEK2PC0E       IF                                   04000     18000                        196142605",
		"SUSAP KSMFK2EFEVTA16RW35B 020ELKOEK2PC0EE      FM BAM K2      230624993400    D                                            196152605",
		"SUSAP KRNOK2ERYANN22RW17B 010MVA  K2D 0V       IF                                             18000                        038002211",
		"SUSAP KRNOK2ERYANN22RW17B 020YERINK2EA0E       TF                                                                          038012211",
		"SUSAP KRNOK2ERYANN22RW17B 030RYANNK2EA0E       TF                                                                          038022211",
		"SUSAP KRNOK2ERYANN22RW17B 040FMG  K2D 0VE      TF                                                                          038032211",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	fevta1 := result.Airports["KSMF"].STARs["FEVTA1"]
	if got, want := fevta1.Common.Encode(), "FEVTA ISYOH ELKOE/a4000/flyover"; got != want {
		t.Errorf("FEVTA1: expected the common route %q, got %q", want, got)
	}
	if got, want := fevta1.RunwayWaypoints["17B"].Encode(), "ELKOE/a4000/t340"; got != want {
		t.Errorf("FEVTA1: expected the 17B runway transition %q, got %q", want, got)
	}
	if len(fevta1.Transitions) != 0 {
		t.Errorf("FEVTA1: expected no enroute transitions, got %v", fevta1.Transitions)
	}

	ryann2 := result.Airports["KRNO"].STARs["RYANN2"]
	if got, want := ryann2.Common.Encode(), "MVA YERIN RYANN FMG"; got != want {
		t.Errorf("RYANN2: expected the common route %q, got %q", want, got)
	}
	if len(ryann2.RunwayWaypoints) != 0 {
		t.Errorf("RYANN2: expected no runway transitions, got %v", ryann2.RunwayWaypoints)
	}
}

// Where a STAR transition joins the common route, the common route's record
// for the fix fills in what the transition's lacks: KCLT BANKR8's PONZE
// transition reaches BANKR without the 270 knot limit the common route gives
// it.
func TestParseARINC424STARJunctionSpeed(t *testing.T) {
	lines := []string{
		"SUSAP KCLTK7EBANKR84PONZE 040CRDETK7PC0E       TF                                 + 17000                                  521762609",
		"SUSAP KCLTK7EBANKR84PONZE 050BANKRK7PC0EE      TF                                 B FL22013000                             521772609",
		"SUSAP KCLTK7EBANKR85      010BANKRK7PC0E       IF                                 B FL2201300018000270                     521782609",
		"SUSAP KCLTK7EBANKR85      020DEBBTK7PC0EE      TF                                 B FL21012000     250                     521792609",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	got := result.Airports["KCLT"].STARs["BANKR8"].Transitions["PONZE"].Encode()
	if want := "CRDET/a17000+ BANKR/a13000-22000/s270 DEBBT/a12000-21000/s250"; got != want {
		t.Errorf("expected PONZE transition %q, got %q", want, got)
	}
}

// A SID transition starts at the last fix of the route before it. The KTVL
// RICHY7 runway 36 transition passes RICHY on the way out to SWR and again
// on the way back, climbing, before the enroute transitions begin there.
func TestParseARINC424SIDTransitionAfterLoop(t *testing.T) {
	lines := []string{
		"SUSAD        SWR   K2011320VDLW N39104916W120161060    N39104916W120161060E0160088501     NARPALISADES                     258822308",
		"SUSAP KTVLK2DRICHY72RW36  010         0        VI                     3430                    18000                        361362304",
		"SUSAP KTVLK2DRICHY72RW36  020RICHYK2EA0E       CF SWR K2      1170016029700020D   + 08300                                  361372304",
		"SUSAP KTVLK2DRICHY72RW36  030SWR  K2D 0V       TF                                 + 11000                                  361382304",
		"SUSAP KTVLK2DRICHY72RW36  040RICHYK2EA0EE  L   CFYSWR K2      1170016011700160D   + 13000                                  361392304",
		"SUSAP KTVLK2DRICHY73MARRI 010RICHYK2EA0E       IF                                 + 13000     18000                        361432102",
		"SUSAP KTVLK2DRICHY73MARRI 020MARRIK2EA0EE      TF                                   13000                                  361442102",
		"SUSAP KTVLK2GRW18    0085411770 N38541146W119593341         +1882706255080060100RITVL0                                     361781909",
		"SUSAP KTVLK2GRW36    0085413570 N38531648W119594954         +1885106263203350100D                                          361792102",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	sid := result.Airports["KTVL"].SIDs["RICHY7"]
	wps, err := sid.Waypoints("36", "MARRI", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := wps.Encode(), "KTVL-18/h343/@crsSWR-R117 RICHY/a8300+ SWR/a11000+/ld RICHY/a13000+ MARRI/a13000"; got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

// MAZ is both a VOR/DME and an NDB in Puerto Rico, a third of a mile apart.
// The VOR is kept whichever record comes first.
func TestParseARINC424NDBDoesNotReplaceVOR(t *testing.T) {
	vor := "SLAMD        MAZ   TJ011060VDLW N18152323W067090372    N18152323W067090372W0100000181     NARMAYAGUEZ                      184082609"
	ndb := "SLAMDB       MAZ   TJ002540H MW N18151353W067090895                       W0100           NARMAYAGUEZ                      184241703"
	for _, lines := range [][]string{{vor, ndb}, {ndb, vor}} {
		result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))
		nav := result.Navaids["MAZ"]
		if nav.Type != "VOR" || !nav.HasDME || !nav.HasDeclination {
			t.Errorf("expected the MAZ VOR/DME, got %+v", nav)
		}
	}
}

// Altitude descriptions the FAA's file doesn't use yet (5.29): @ is the
// same as blank, C is at or above the second altitude, and Y is at or below
// the first with the vertical path's altitude in the second.
func TestParseARINC424AltitudeDescriptions(t *testing.T) {
	for _, tc := range []struct {
		desc       byte
		alt0, alt1 string
		want       string
	}{
		{'@', "02500", "     ", "SKORR/a2500"},
		{'C', "     ", "03000", "SKORR/a3000+"},
		{'Y', "02500", "02300", "SKORR/a2500-"},
	} {
		line := []byte("SUSAP KJFKK6DDEEZZ64RW31B 020SKORRK6PC0E       DF                                                                          301492603\r\n")
		line[82] = tc.desc
		copy(line[84:], tc.alt0)
		copy(line[89:], tc.alt1)
		rec := parseSSA(line)
		wp, _, _ := rec.GetWaypoint()
		if got := (av.WaypointArray{wp}).Encode(); got != tc.want {
			t.Errorf("%c: expected %q, got %q", tc.desc, tc.want, got)
		}
	}
}

// The KPDX VOR-A has only circle-to-land minimums; the KLNK ILS 18 has
// straight-in minimums.
func TestParseARINC424CirclingOnlyApproach(t *testing.T) {
	lines := []string{
		"SUSAP KPDXK1FVOR-A ABTG   010BTG  K1D 0VE AR   PI BTG K1      0000000028400100D   + 04200     18000                 0 NC   861082204",
		"SUSAP KPDXK1FVOR-A S      010ROARKK1EA0E  I    IF BTG K1      32920100        D   + 02400     18000                 0 NC   861092204",
		"SUSAP KPDXK1FVOR-A S      020BTG  K1D 0V  F    CF BTG K1      0000000014920100D   + 02400                 BTG  AK1D 0 NC   861102204",
		"SUSAP KPDXK1FVOR-A S      021ZOLILK1PC0E S     CF BTG K1      1606006016060060D   + 00980                           0 NC   861112204",
		"SUSAP KPDXK1FVOR-A S      030FISUMK1PC0EY M    CF BTG K1      1606009116060031D     00031              000          0 NC   861122204",
		"SUSAP KLNKK3FI18   I      010ESACOK3PC0E  I    IF IOCZK3      35730110        PI  J 032000290018000                 0 NS   439882110",
		"SUSAP KLNKK3FI18   I      020CLONEK3PC0E  F    CF IOCZK3      3573007217700038PI  H 0290002837        -300LNK   K3D 0 NS   439892110",
		"SUSAP KLNKK3FI18   I      030RW18 K3PG0GY M    CF IOCZK3      3573002317700049PI    01250             -300          0 NS   439902110",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	if appr, ok := result.Airports["KPDX"].Approaches["VAOR"]; !ok || !appr.CirclingOnly {
		t.Errorf("expected the KPDX VOR-A to be circling only, got %+v", appr)
	}
	if appr, ok := result.Airports["KLNK"].Approaches["I18"]; !ok || appr.CirclingOnly {
		t.Errorf("expected the KLNK ILS 18 to have straight-in minimums, got %+v", appr)
	}
}

// PHNL's LDA 26L names its localizer, I-EPC, at its FAF. The approach gets
// the localizer antenna's location, not that of the DME that shares its
// identifier, though both are listed before the localizer.
func TestParseARINC424ApproachLocalizer(t *testing.T) {
	lines := []string{
		"SPACD PHNLPH IEPC  PH010910 ITW                    IEPCN21193700W157542599E0110000240     NARDANIEL K INOUYE INTL          197372010",
		"SPACP PHNLPHFX26L  X      010SECILPHPC0E  I    IF IEPCPH      12400105        PI  + 03000     18000                 0 DS   233672002",
		"SPACP PHNLPHFX26L  X      011ONODEPHPC0E       CF IEPCPH      1240005630400049PI  + 01800                           0 DS   233682002",
		"SPACP PHNLPHFX26L  X      020HEFTLPHPC0E  F    CF IEPCPH      1240004430400013PI  + 01400                 HNL   PHD 0 DS   233692002",
		"SPACP PHNLPHFX26L  X      030YUYXEPHPC0EY M    CF IEPCPH      1240002230400022PI    00646             -310          0 DS   233702002",
		"SPACP PHNLPHIIEPC0   010910RW26LN21193508W1575428323040                   9999-    0500   E0110                            233862102",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	loc := result.Airports["PHNL"].Approaches["X26L"].LocalizerLocation
	want := parseLatLong([]byte("N21193508"), []byte("W157542832"))
	if loc != want {
		t.Errorf("expected localizer at %v, got %v", want, loc)
	}
	if dme := result.Navaids["IEPC"]; dme.Location == want {
		t.Errorf("expected the IEPC navaid to be the DME, got %+v", dme)
	}
}

// Class C airspace at KABI: a 5nm surface area with a notch cut out of its
// northeast side, and two halves of the 10nm shelf with different floors,
// divided by a chord. The KMFD Class D is a 5.4nm circle and the
// New York Class B's areas are filed under the airspace's name.
func TestParseARINC424ClassAirspace(t *testing.T) {
	lines := []string{
		"SUSAUCK4AKABI PAC  A00100     G N32262144W099390000                              GND  A05800MABILENE REGIONAL AIRPORT      633351809",
		"SUSAUCK4AKABI PAC  A00200     R N32253585W099350682N32244000W09940550000500793                                             633361809",
		"SUSAUCK4AKABI PAC  A00300     GEN32292431W099390000                                                                        633371809",
		"SUSAUCK4AKABI PAC  B00400     R N32285127W099513917N32244000W09940550001002948   03600M05800MABILENE REGIONAL AIRPORT      633381809",
		"SUSAUCK4AKABI PAC  B00500     GEN32242430W099290651                                                                        633391809",
		"SUSAUCK4AKABI PAC  C00600     R N32242430W099290651N32244000W09940550001000914   04300M05800MABILENE REGIONAL AIRPORT      633401809",
		"SUSAUCK4AKABI PAC  C00700     GEN32285127W099513917                                                                        633411809",
		"SUSAUCK5ZKMFD PAD  A00100     CE                   N40491710W0823059900054       GND  A03800MMANSFIELD                     669972605",
		"SUSAUCK6TKJFK PAB  A00100     R N40394857W074144423N40413000W07409590000402450   GND  A07000MNEW YORK AREA A               675701703",
		"SUSAUCK6TKJFK PAB  A00200     R N40373237W074104232N40413000W07409590000401879                                             675711703",
		"SUSAUCK6TKJFK PAB  A00300     REN40383887W074133952N40413000W07409590000402245                                             675721703",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	abi := result.CharlieAirspace["ABILENE REGIONAL AIRPORT"]
	if len(abi) != 3 {
		t.Fatalf("expected 3 Abilene Class C volumes, got %d", len(abi))
	}
	for i, limits := range [][2]int{{0, 5800}, {3600, 5800}, {4300, 5800}} {
		if abi[i].Floor != limits[0] || abi[i].Ceiling != limits[1] {
			t.Errorf("volume %d: expected %d-%d, got %d-%d", i, limits[0], limits[1], abi[i].Floor, abi[i].Ceiling)
		}
	}

	center := parseLatLong([]byte("N32244000"), []byte("W099405500"))
	inside := func(vols []av.AirspaceVolume, hdg math.TrueHeading, dist float32, alt int) bool {
		p := math.Offset2LL(center, hdg, dist)
		return slices.ContainsFunc(vols, func(v av.AirspaceVolume) bool { return v.Inside(p, alt) })
	}
	for _, tc := range []struct {
		hdg    math.TrueHeading
		dist   float32
		alt    int
		inside bool
	}{
		{90, 4.5, 1000, true},   // in the surface area
		{90, 5.5, 1000, false},  // under the shelf
		{90, 5.5, 4500, true},   // in the shelf
		{90, 10.5, 4500, false}, // beyond it
		{270, 4.5, 1000, true},  // on the other side of the surface area
		{50, 4.5, 1000, false},  // in its notch
		{0, 7, 4000, true},      // the northern half's floor is 3600
		{180, 7, 4000, false},   // and the southern half's is 4300
	} {
		if got := inside(abi, tc.hdg, tc.dist, tc.alt); got != tc.inside {
			t.Errorf("%.0f/%.1fnm at %d: expected inside %v", tc.hdg, tc.dist, tc.alt, tc.inside)
		}
	}

	mfd := result.DeltaAirspace["MANSFIELD"]
	if len(mfd) != 1 {
		t.Fatalf("expected one Mansfield Class D volume, got %d", len(mfd))
	}
	mfdCenter := parseLatLong([]byte("N40491710"), []byte("W082305990"))
	for _, tc := range []struct {
		dist   float32
		inside bool
	}{{5.3, true}, {5.5, false}} {
		p := math.Offset2LL(mfdCenter, 45, tc.dist)
		if got := mfd[0].Inside(p, 2000); got != tc.inside {
			t.Errorf("Mansfield %.1fnm: expected inside %v", tc.dist, tc.inside)
		}
	}

	if ny := result.BravoAirspace["NEW YORK"]; len(ny) != 1 || ny[0].Ceiling != 7000 {
		t.Errorf("expected the New York Class B area A, got %v", slices.Sorted(maps.Keys(result.BravoAirspace)))
	}
}

// R-5402 is a rhumb line closed by a clockwise arc, with its controlling
// agency in a continuation record between them, and is active continuously;
// the Gap A Low MOA starts with a counterclockwise arc. Both floors are
// above ground level.
func TestParseARINC424SpecialUseAirspace(t *testing.T) {
	lines := []string{
		"SUSAURK3R5402      A00101LC   H N47450000W098471900                              00500A09999MR-5402                        827911703",
		"SUSAURK3R5402      A00102C                                                                         FAA MINNEAPOLIS ARTCC   827921703",
		"SUSAURK3R5402      A00200L    REN47450000W098312500N47403100W09839220000700501                                             827931703",
		"SUSAURK1MGAP A L   A00101L    L N45575900W105592300N46225600W10557127002501835   00500A11999MGAP A LOW MOA                 715501703",
		"SUSAURK1MGAP A L   A00102C                                                                         FAA DENVER ARTCC        715511703",
		"SUSAURK1MGAP A L   A00200L    G N45592400W105450700                                                                        715521703",
		"SUSAURK1MGAP A L   A00300L    G N44471200W105304100                                                                        715531703",
		"SUSAURK1MGAP A L   A00400L    GEN44481100W105450300                                                                        715541703",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))

	if len(result.SpecialUseAirspace) != 2 {
		t.Fatalf("expected 2 special use airspaces, got %d", len(result.SpecialUseAirspace))
	}
	r5402, moa := result.SpecialUseAirspace[0], result.SpecialUseAirspace[1]
	if r5402.Type != RestrictedArea || r5402.Designation != "5402" || moa.Type != MilitaryOperationsArea ||
		moa.Designation != "GAP A L" {
		t.Fatalf("unexpected airspaces %+v and %+v", r5402, moa)
	}
	v := r5402.Volumes[0]
	if v.Description != "R-5402" || v.Floor != 500 || !v.FloorAGL || v.Ceiling != 9999 || v.CeilingAGL ||
		!v.ActiveContinuously {
		t.Errorf("unexpected R-5402 volume %s %d-%d agl %v/%v continuous %v", v.Description, v.Floor, v.Ceiling,
			v.FloorAGL, v.CeilingAGL, v.ActiveContinuously)
	}
	if moa.Volumes[0].ActiveContinuously {
		t.Error("the Gap A Low MOA is active continuously")
	}

	// R-5402's southern boundary is the arc, 7nm from its origin; its
	// northern is the line of latitude through its two corners.
	origin := parseLatLong([]byte("N47403100"), []byte("W098392200"))
	for _, tc := range []struct {
		hdg    math.TrueHeading
		dist   float32
		inside bool
	}{{180, 6.8, true}, {180, 7.2, false}, {0, 4.0, true}, {0, 4.6, false}} {
		p := math.Offset2LL(origin, tc.hdg, tc.dist)
		if got := v.Covers(p); got != tc.inside {
			t.Errorf("R-5402 %.0f/%.1fnm: expected inside %v", tc.hdg, tc.dist, tc.inside)
		}
	}
}

func TestCIFPRunwayIdentifiers(t *testing.T) {
	InitDB()
	for _, tc := range []struct {
		airport      av.ICAOAirportCode
		id, opposite av.RunwayID
	}{
		{"KAPF", "NE", "SW"}, {"13FD", "NW", "SE"},
		{"KBDU", "8G", "26G"}, {"2M8", "18U", "36U"},
		{"PAAQ", "16S", "34S"}, {"2VI2", "2W", "20W"},
		{"KLRF", "071", "251"}, {"KMGE", "110", "290"},
	} {
		r, ok := av.LookupRunway(Lookups{}, tc.airport, tc.id)
		if !ok || r.Id != tc.id {
			t.Errorf("%s runway %s: got %q", tc.airport, tc.id, r.Id)
		}
		opp, ok := av.LookupOppositeRunway(Lookups{}, tc.airport, tc.id)
		if !ok || opp.Id != tc.opposite || opp.Id.Opposite() != r.Id {
			t.Errorf("%s runway %s: opposite %q, want %s", tc.airport, tc.id, opp.Id, tc.opposite)
		}
	}

	runways := []av.Runway{{Id: "4"}, {Id: "4C"}, {Id: "4L"}, {Id: "4R"}, {Id: "4W"}, {Id: "NE"}, {Id: "041"}}
	for transition, want := range map[string][]av.RunwayID{
		"RW04B": {"4C", "4L", "4R"}, "RW04": {"4"}, "RW04W": {"4W"}, "NE": {"NE"}, "RW041": {"041"},
	} {
		if got := sidTransitionRunways(transition, runways); !slices.Equal(got, want) {
			t.Errorf("%s selects %v, want %v", transition, got, want)
		}
	}
}

func TestARINCApproachRunwayAndVariant(t *testing.T) {
	for _, tc := range []struct {
		id     string
		runway av.RunwayID
		name   string
	}{
		{"I02C", "2C", "ILS Runway 2C"}, {"I02CZ", "2C", "ILS Z Runway 2C"},
		{"N08T", "8T", "NDB Runway 8T"}, {"R26-W", "26", "RNAV W Runway 26"},
		{"V08-C", "8", "VOR C Runway 8"}, {"I18L1", "18L", "ILS 1 Runway 18L"},
		{"R027", "", ""},
	} {
		line := fmt.Sprintf("SUSAP KLNKK3F%-6s%c      010ESACOK3PC0E  I    IF IOCZK3      35730110        PI  J 032000290018000                 0 NS   439882110\r\n", tc.id, tc.id[0])
		result := ParseARINC424(strings.NewReader(line))
		ap := result.Airports["KLNK"].Approaches[tidyFAAApproachId(tc.id)]
		if ap.Runway != tc.runway || ap.FullName != tc.name {
			t.Errorf("%s: runway %q, name %q; want %q, %q", tc.id, ap.Runway, ap.FullName, tc.runway, tc.name)
		}
	}
}

func TestCIFPTrueRunwayBearing(t *testing.T) {
	lines := []string{
		"SUSAP 13FDK7A        0     173NWN27593919W081323764W006800078         1800018000P    MNAR    CHERRY POCKETS FISH CAMP      828532605",
		"SUSAP 13FDK7GRW34T   017302347T N27573597W081301408               00060000050300D                                          828542108",
	}
	result := ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))
	r := result.Airports["13FD"].Runways[0]
	if r.Id != "34T" || r.Heading != 353.8 {
		t.Errorf("got runway %q heading %v, want 34T at 353.8 magnetic", r.Id, r.Heading)
	}
}
