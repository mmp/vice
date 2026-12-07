// eram/flightplan_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
)

func makeCFRTestHarness(n int) *trackTestHarness {
	db.InitDB()
	InitCommands()
	h := makeTrackTestHarness()
	for i := range n {
		cs := av.ADSBCallsign(fmt.Sprintf("AAL%d", i+1))
		h.addTrack(&sim.Track{
			RadarTrack: av.RadarTrack{ADSBCallsign: cs, Mode: av.TransponderModeAltitude, TransponderAltitude: 35000},
			FlightPlan: &sim.FlightPlan{ACID: sim.ACID(cs), CID: fmt.Sprintf("%03d", i+1), TrackingController: "15",
				AircraftType: "B738", EquipmentSuffix: "L", AssignedSquawk: 0o2301, CruiseSpeed: 450,
				AssignedAltitude: 35000, DepartureAirport: "KBOS", Route: "SSOXS SEY PARCH4", ArrivalAirport: "KJFK",
				CoordinationFix: "SEY", CoordinationTime: sim.NewSimTime(h.start)},
		})
	}
	h.frame(0)
	return h
}

// QF readouts go to the CFR view while it is displayed, and to the RA
// otherwise or with QF R (2.10, 4.2.3). The view keeps the newest ENTRIES
// of them and drops those of flights that are gone.
func TestCFREntries(t *testing.T) {
	h := makeCFRTestHarness(12)
	ps := h.ep.currentPrefs()
	qf := func(cmd string) CommandStatus {
		t.Helper()
		status, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		return status
	}

	if status := qf("QF AAL1"); len(status.responseArea) == 0 || len(h.ep.CFREntries) != 0 {
		t.Errorf("QF with the CFR view suppressed: RA %q, CFR %v", status.responseArea, h.ep.CFREntries)
	}
	ps.CFR.Visible = true
	if status := qf("QF AAL1"); len(status.responseArea) != 0 || !slices.Equal(h.ep.CFREntries, []sim.ACID{"AAL1"}) {
		t.Errorf("QF with the CFR view displayed: RA %q, CFR %v", status.responseArea, h.ep.CFREntries)
	}
	if status := qf("QF R AAL2"); len(status.responseArea) == 0 || len(h.ep.CFREntries) != 1 {
		t.Errorf("QF R: RA %q, CFR %v", status.responseArea, h.ep.CFREntries)
	}

	for i := 2; i <= 12; i++ {
		qf(fmt.Sprintf("QF AAL%d", i))
	}
	if len(h.ep.CFREntries) != 10 || h.ep.CFREntries[0] != "AAL3" {
		t.Errorf("after 12 readouts the view has %v, want AAL3 through AAL12", h.ep.CFREntries)
	}
	ps.CFR.Entries = 2
	h.ep.trimCFREntries()
	if !slices.Equal(h.ep.CFREntries, []sim.ACID{"AAL11", "AAL12"}) {
		t.Errorf("with ENTRIES 2 the view has %v, want the newest two", h.ep.CFREntries)
	}

	delete(h.ctx.Client.State.Tracks, "AAL11")
	h.frame(0)
	if !slices.Equal(h.ep.CFREntries, []sim.ACID{"AAL12"}) {
		t.Errorf("after AAL11 left the view has %v", h.ep.CFREntries)
	}
}

// The FILTERS toggles suppress columns, routes past RTE characters are cut
// short, and SHOW FIELDS shows everything (4.2.3).
func TestCFRLayout(t *testing.T) {
	h := makeCFRTestHarness(1)
	ps := h.ep.currentPrefs()
	h.ep.CFREntries = []sim.ACID{"AAL1"}

	l := h.ep.layoutCFR(h.ctx)
	e := l.entries[0]
	line := l.line("  "+e.flid, e.columns, e.route)
	if want := "  001 AAL1(15) B738/L 2301 450 SEY E1200 350 KBOS..SSOXS..SEY.PARCH4.KJFK"; line != want {
		t.Errorf("entry %q, want %q", line, want)
	}
	labels := l.labels(true)
	for _, c := range [][2]string{{"TYP", "B738"}, {"BCN", "2301"}, {"TIM", "E1200"}, {"RTE/RMK", "KBOS"}} {
		if strings.Index(labels, c[0]) != strings.Index(line, c[1]) {
			t.Errorf("label %s isn't over %s:\n%s\n%s", c[0], c[1], labels, line)
		}
	}

	ps.CFR.ShowCID, ps.CFR.ShowFix, ps.CFR.ShowTime = false, false, false
	ps.CFR.RouteChars = 30
	h.ctx.Client.State.Tracks["AAL1"].FlightPlan.Route = "SSOXS SEY HTO DPK PARCH4"
	l = h.ep.layoutCFR(h.ctx)
	e = l.entries[0]
	if got, want := l.line("  "+e.flid, e.columns, e.route), "  AAL1(15) B738/L 2301 450 350 KBOS..SSOXS..SEY..HTO..DPK.PAR"; got != want ||
		!e.truncated {
		t.Errorf("filtered entry %q truncated %v, want %q truncated", got, e.truncated, want)
	}

	h.ep.CFRShowFields = true
	l = h.ep.layoutCFR(h.ctx)
	if e = l.entries[0]; len(l.columns) != len(cfrColumns) || e.truncated || !strings.HasPrefix(e.flid, "001 ") {
		t.Errorf("SHOW FIELDS: %d columns, truncated %v, FLID %q", len(l.columns), e.truncated, e.flid)
	}
}

// QF reads out the flight plan's aircraft data, with the number of aircraft
// and the heavy indicator, and its route from the departure airport to the
// destination. A flight not reporting ADS-B gets the non-ADS-B indicator
// (2.13).
func TestFlightPlanReadout(t *testing.T) {
	db.InitDB()
	InitCommands()
	ep := &Scope{
		prefSet:    &PreferenceSet{Current: *makeDefaultPreferences()},
		TrackState: map[av.ADSBCallsign]*TrackState{"AAL123": {}},
	}
	ctx := &scope.Context{Client: &client.ControlClient{}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{
		"AAL123": {
			RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123", Mode: av.TransponderModeAltitude},
			FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123", TrackingController: "15", AircraftType: "B744",
				AircraftCount: 2, EquipmentSuffix: "L", AssignedSquawk: 0o2301, CruiseSpeed: 480,
				AssignedAltitude: 35000, DepartureAirport: "KBOS", Route: "SSOXS SEY PARCH4", ArrivalAirport: "KJFK"},
		},
	}

	status, err, _ := ep.tryExecuteUserCommand(ctx, "QF AAL123", nil, nil)
	want := []string{"0000", "123 AAL123(15) 2H/B744/L 2301 480 350 KBOS..SSOXS..SEY.PARCH4.KJFK"}
	if err != nil || !slices.Equal(status.responseArea, want) {
		t.Errorf("QF AAL123: got %q, error %v; want %q", status.responseArea, err, want)
	}

	ctx.Client.State.Tracks["AAL123"].Mode = av.TransponderModeOn
	status, err, _ = ep.tryExecuteUserCommand(ctx, "QF AAL123", nil, nil)
	want[1] = nonADSBMark + " " + want[1]
	if err != nil || !slices.Equal(status.responseArea, want) {
		t.Errorf("QF AAL123 without Mode C: got %q, error %v; want %q", status.responseArea, err, want)
	}
}

// Readouts show routes in the NAS form: ".." between points flown direct,
// "." on either side of an airway or a procedure, and "./." after the
// departure airport of a route from present position (figures 2-32 and
// 4-253).
func TestFormatRoute(t *testing.T) {
	db.InitDB()
	ctx := &scope.Context{Client: &client.ControlClient{}}
	for _, tc := range []struct {
		dep, route, arr, want string
	}{
		{"KPHL", "PTW PTW320 SARAA J64 HLC J80 OAL MOD3", "KSFO", "KPHL..PTW.PTW320.SARAA.J64.HLC.J80.OAL.MOD3.KSFO"},
		{"KATL", "/. ROA205050 ROA HAR", "KPIT", "KATL./.ROA205050..ROA..HAR..KPIT"},
		{"KJFK", "DEEZZ5 CANDR J60 PSB", "KORD", "KJFK.DEEZZ5.CANDR.J60.PSB..KORD"},
		{"KORD", "./.CVG.V70.VHP", "KIND", "KORD./.CVG.V70.VHP..KIND"},
		{"KMSP", "CSHEL DCT KMSP", "KMSP", "KMSP..CSHEL..KMSP"},
	} {
		fp := sim.FlightPlan{DepartureAirport: av.ICAOAirportCode(tc.dep), Route: tc.route,
			ArrivalAirport: av.ICAOAirportCode(tc.arr)}
		if got := formatRoute(&fp, &ctx.Client.State); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.route, got, tc.want)
		}
	}
}

func TestParseAltitudeBlock(t *testing.T) {
	for _, s := range []string{"000B999", "100B230", "234B400", "050B050", "230B100"} {
		block, ok := parseAltitudeBlock(s, 3)
		if !ok {
			t.Errorf("%q: rejected", s)
		} else if got := formatAltitudeBlock(block); got != s {
			t.Errorf("%q: formatted back as %q", s, got)
		}
	}

	// Malformed entries are rejected, so QD gives FORMAT.
	for _, s := range []string{"", "100B23", "100B2300", "90B110", "AAAAAAA", "100X230", "10BB230",
		"1 0B230", "100B", "B230"} {
		if _, ok := parseAltitudeBlock(s, 3); ok {
			t.Errorf("%q: accepted", s)
		}
	}

	// A QZ block altitude may have two digits on either side, (d)ddB(d)dd.
	for s, want := range map[string][2]int{"90B110": {90, 110}, "50B70": {50, 70}, "100B230": {100, 230}} {
		if block, ok := parseAltitudeBlock(s, 2); !ok || block != want {
			t.Errorf("%q: got %v, %v; want %v", s, block, ok, want)
		}
	}
	for _, s := range []string{"5B70", "90B1100", "90B", "B110"} {
		if _, ok := parseAltitudeBlock(s, 2); ok {
			t.Errorf("%q: accepted as a QZ block", s)
		}
	}
}
