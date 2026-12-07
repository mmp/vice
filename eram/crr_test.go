// eram/crr_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/sim"
)

// A CRR group may be located at an airport given by its FAA identifier,
// which also labels the group (4.2.11.4.1).
func TestCRRAtAirport(t *testing.T) {
	db.InitDB()
	InitCommands()
	h := makeTrackTestHarness()

	if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, "LF //IAD", nil, nil); err != nil {
		t.Fatalf("LF //IAD: %v", err)
	}
	g, ok := h.ep.CRRGroups["IAD"]
	if !ok {
		t.Fatalf("LF //IAD: no IAD group in %v", h.ep.CRRGroups)
	}
	if want := db.DB.Airports["KIAD"].Location; g.Location != want {
		t.Errorf("LF //IAD: group at %v; want %v", g.Location, want)
	}
}

// LF with a picked point and a label creates a group there, with the
// flights that follow; it rejects the label of an existing group rather
// than adding a picked flight to the group (4.2.11.4.1, 4.2.11.4.2).
func TestCRRAtPoint(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	trackAt := math.Point2LL{-73, 40}
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1", Location: trackAt},
		FlightPlan: &sim.FlightPlan{ACID: "AAL1"},
	})
	point := math.Point2LL{-73.1, 40.1}
	lf := func(cmd string, clicks []math.Point2LL, tracks []av.ADSBCallsign) error {
		_, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, clicks, tracks)
		return err
	}

	if err := lf("LF w ABC", []math.Point2LL{point}, []av.ADSBCallsign{""}); err != nil {
		t.Fatalf("LF {point} ABC: %v", err)
	}
	if g := h.ep.CRRGroups["ABC"]; g == nil || g.Location != point || len(g.Aircraft) != 0 {
		t.Fatalf("LF {point} ABC: group %+v", g)
	}

	err := lf("LF w ABC", []math.Point2LL{trackAt}, []av.ADSBCallsign{"AAL1"})
	if err == nil || !strings.Contains(err.Error(), "ALREADY EXISTS") {
		t.Errorf("LF {AAL1} ABC with ABC existing: error %v", err)
	}
	if g := h.ep.CRRGroups["ABC"]; len(g.Aircraft) != 0 {
		t.Errorf("LF {AAL1} ABC with ABC existing: aircraft %v", g.Aircraft)
	}

	if err := lf("LF w DEF w", []math.Point2LL{point, trackAt}, []av.ADSBCallsign{"", "AAL1"}); err != nil {
		t.Fatalf("LF {point} DEF {AAL1}: %v", err)
	}
	if g := h.ep.CRRGroups["DEF"]; g == nil || g.Location != point || len(g.Aircraft) != 1 {
		t.Errorf("LF {point} DEF {AAL1}: group %+v", g)
	}
}

// CRR entries for flights not reporting ADS-B get the non-ADS-B indicator
// while the NON-ADS-B filter is on (2.13).
func TestCRRNonADSBIndicator(t *testing.T) {
	h := makeTrackTestHarness()
	for cs, mode := range map[av.ADSBCallsign]av.TransponderMode{"AAL1": av.TransponderModeAltitude,
		"N12": av.TransponderModeOn} {
		h.addTrack(&sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: cs, Mode: mode, TransponderAltitude: 5000,
			Location: math.Point2LL{-73, 40}}})
	}
	h.frame(0)
	h.ep.CRRGroups["A"] = &CRRGroup{Label: "A", Aircraft: map[av.ADSBCallsign]struct{}{"AAL1": {}, "N12": {}}}
	pos := map[av.ADSBCallsign]math.Point2LL{"AAL1": {-73, 40}, "N12": {-73, 40}}

	marked := func() []string {
		var cs []string
		for _, r := range h.ep.buildCRRList([]string{"A"}, pos).Rows {
			if r.AfterDraw != nil {
				cs = append(cs, strings.Fields(r.Label)[0])
			}
		}
		return cs
	}
	if got := marked(); !slices.Equal(got, []string{"N12"}) {
		t.Errorf("filter on: entries %v marked, want N12", got)
	}
	h.ep.currentPrefs().NonADSBIndicator = false
	if got := marked(); len(got) != 0 {
		t.Errorf("filter off: entries %v marked, want none", got)
	}
}

// The distances of a CRR group's entries are right-aligned within the view,
// so their decimal points line up whatever the lengths of the callsigns and
// the distances (figure 4-174).
func TestCRRListAlignment(t *testing.T) {
	h := makeTrackTestHarness()
	pos := map[av.ADSBCallsign]math.Point2LL{"N1": {-73.1, 40}, "SWA1233": {-75, 40}, "AAL321": {-73, 41}}
	for cs, p := range pos {
		h.addTrack(&sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: cs, Mode: av.TransponderModeAltitude,
			TransponderAltitude: 5000, Location: p}})
	}
	h.frame(0)
	h.ep.CRRGroups["A"] = &CRRGroup{Label: "A", Location: math.Point2LL{-73, 40},
		Aircraft: map[av.ADSBCallsign]struct{}{"N1": {}, "SWA1233": {}, "AAL321": {}}}

	var dots []int
	for _, r := range h.ep.buildCRRList([]string{"A"}, pos).Rows[1:] {
		if len(r.Label) != crrContentChars {
			t.Errorf("%q: %d characters, want %d", r.Label, len(r.Label), crrContentChars)
		}
		dots = append(dots, strings.Index(r.Label, "."))
	}
	if len(dots) != 3 || dots[0] != dots[1] || dots[1] != dots[2] {
		t.Errorf("decimal points at %v, want them all in one column", dots)
	}
}
