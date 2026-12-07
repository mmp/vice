// eram/cmdops_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/sim"
)

// Toggling the on-frequency indicator of a flight shown as an LDB expands it
// to an FDB, where the indicator is drawn.
func TestToggleVCIExpandsLDB(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	trk := &sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123", Mode: av.TransponderModeAltitude,
			TransponderAltitude: 20000, Location: math.Point2LL{-73, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123", TrackingController: "2B", OwningTCW: "TCW2"},
	}
	h.addTrack(trk)
	h.frame(0)
	if dt := h.ep.datablockType(h.ctx, *trk); dt != LimitedDatablock {
		t.Fatalf("got datablock type %v, want a limited datablock", dt)
	}

	if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, "//AAL123", nil, nil); err != nil {
		t.Fatalf("//AAL123: %v", err)
	}
	if dt := h.ep.datablockType(h.ctx, *trk); dt != FullDatablock || !h.ep.TrackState["AAL123"].DisplayVCI {
		t.Errorf("//AAL123: got datablock type %v and VCI %v, want a full datablock with the VCI", dt,
			h.ep.TrackState["AAL123"].DisplayVCI)
	}
}

// The on-frequency indicator is toggled by QN // and QZ //, and by // with
// QN implied (5.1.1.1, 2.15.1).
func TestToggleVCIPrefixes(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123"},
	})
	h.frame(0)

	for i, cmd := range []string{"QN // AAL123", "QN //AAL123", "QZ // AAL123", "QZ //AAL123", "// AAL123"} {
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil); err != nil {
			t.Errorf("%s: %v", cmd, err)
		}
		if got, want := h.ep.TrackState["AAL123"].DisplayVCI, i%2 == 0; got != want {
			t.Errorf("%s: got VCI %v, want %v", cmd, got, want)
		}
	}
}

// Handoffs and data block offsets may be entered with QN or QZ, and the
// implied command with QN (2.15.1, Appendix B).
func TestQNQZPrefixes(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123", TrackingController: "1A", OwningTCW: "TCW1"},
	})
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "UAL456"},
		FlightPlan: &sim.FlightPlan{ACID: "UAL456", CID: "456", TrackingController: "2B", OwningTCW: "TCW2"},
	})
	h.frame(0)
	state := h.ep.TrackState["AAL123"]
	state.LeaderLineLength = new(1)

	for _, tc := range []struct {
		cmd       string
		direction math.CardinalOrdinalDirection
		length    int
	}{
		{"QZ 8 AAL123", math.North, 1},
		{"QN 2 /123", math.South, 1},
		{"QZ /3 /123", math.South, 3},
		{"QN 9/2 AAL123", math.NorthEast, 2},
	} {
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, tc.cmd, nil, nil); err != nil {
			t.Errorf("%s: %v", tc.cmd, err)
		} else if *state.LeaderLineDirection != tc.direction || *state.LeaderLineLength != tc.length {
			t.Errorf("%s: got direction %v length %d, want %v %d", tc.cmd, *state.LeaderLineDirection,
				*state.LeaderLineLength, tc.direction, tc.length)
		}
	}

	// A handoff to a sector that is not signed on is rejected by the
	// handoff command.
	for _, cmd := range []string{"QZ 9Z AAL123", "QN 9Z /123"} {
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil); err != ErrSectorNotActive {
			t.Errorf("%s: got error %v, want %v", cmd, err, ErrSectorNotActive)
		}
	}

	if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, "QN UAL456", nil, nil); err != nil || !h.ep.TrackState["UAL456"].EFDB {
		t.Errorf("QN UAL456: got FDB %v, error %v; want an FDB", h.ep.TrackState["UAL456"].EFDB, err)
	}
}

// QX is refused for another sector's track, naming the sector that has
// control.
func TestDropTrackOfAnotherSector(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{"2B": {Position: "2B"}}
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123", TrackingController: "2B"},
	})
	h.frame(0)

	_, err, _ := h.ep.tryExecuteUserCommand(h.ctx, "QX AAL123", nil, nil)
	if want := "SECTOR 2B HAS CONTROL\nDROP TRACK AAL123"; err == nil || err.Error() != want {
		t.Errorf("QX AAL123: got error %v, want %q", err, want)
	}
}

// LB reports its function as RANGE/BEARING/FIX, which distinguishes it from
// LA's RANGE/BEARING (3.12.2, figure 3-29).
func TestRangeBearingFixFeedback(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.ctx.Client.State.Fixes = map[string]math.Point2LL{"ABC": {-72, 40}}
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123", Location: math.Point2LL{-73, 40}, Groundspeed: 300},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123"},
	})
	h.frame(0)

	for _, cmd := range []string{"LB ABC AAL123", "LB ABC/250 AAL123"} {
		status, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil)
		if want := []string{"ACCEPT", "RANGE/BEARING/FIX"}; err != nil || !slices.Equal(status.feedbackArea, want) {
			t.Errorf("%s: got %q, error %v; want %q", cmd, status.feedbackArea, err, want)
		}
	}
}

// LC reads out the change to the ground speed that puts the aircraft over
// the fix at the given time, and its present ground speed (3.12.3, figure
// 3-30).
func TestFixTimeReadout(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.ctx.Client.State.Fixes = map[string]math.Point2LL{"ABC": {-73, 41}}
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123", Location: math.Point2LL{-73, 40}, Groundspeed: 300},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123"},
	})
	h.frame(0)

	// 60 nm to go in 15 minutes takes 240 knots.
	for _, tc := range []struct {
		cmd  string
		want []string
	}{
		{"LC ABC/1215 AAL123", []string{"ABC AT 1215Z-60K", "PRESENT SPEED 300"}},
		{"LC ABC/1210 AAL123", []string{"ABC AT 1210Z+60K", "PRESENT SPEED 300"}},
	} {
		status, err, _ := h.ep.tryExecuteUserCommand(h.ctx, tc.cmd, nil, nil)
		if err != nil || !slices.Equal(status.responseArea, tc.want) ||
			!slices.Equal(status.feedbackArea, []string{"ACCEPT", "FIX/TIME"}) {
			t.Errorf("%s: got %q %q, error %v; want %q", tc.cmd, status.feedbackArea, status.responseArea, err, tc.want)
		}
	}
}

// LD reads out the time at each fix of the route through the given one,
// and LE the change to the ground speed that reaches the fix at the given
// time; both fly the route from the track's position (3.12.4, 3.12.5).
func TestRouteFixTimeReadouts(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.ctx.Client.State.Fixes = map[string]math.Point2LL{"ABC": {-73, 41}, "DEF": {-73, 40.5}, "GHI": {-73, 42}}
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123", Location: math.Point2LL{-73, 40}, Groundspeed: 300},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123"},
		RouteFixes: []string{"ABC", "DEF", "GHI"},
	})
	h.frame(0)

	// The route doubles back: ABC is 60 nm north and DEF 30 nm back south
	// of it, 12 and 18 minutes away at 300 knots. The 90 nm to DEF in 30
	// minutes take 180 knots.
	for _, tc := range []struct {
		cmd      string
		feedback string
		want     []string
	}{
		{"LD DEF AAL123", "RTE FIX/TME RO", []string{"ABC AT 1212Z", "DEF AT 1218Z"}},
		{"LE DEF/1230 AAL123", "RTE SPEED ADJ", []string{"DEF AT 1230Z-120K", "PRESENT SPEED 300"}},
	} {
		status, err, _ := h.ep.tryExecuteUserCommand(h.ctx, tc.cmd, nil, nil)
		if err != nil || !slices.Equal(status.responseArea, tc.want) ||
			!slices.Equal(status.feedbackArea, []string{"ACCEPT", tc.feedback}) {
			t.Errorf("%s: got %q %q, error %v; want %q %q", tc.cmd, status.feedbackArea, status.responseArea, err,
				tc.feedback, tc.want)
		}
	}

	for _, cmd := range []string{"LD XYZ AAL123", "LE XYZ/1230 AAL123"} {
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil); err != ErrIllegalValue {
			t.Errorf("%s: got error %v, want %v for a fix not on the route", cmd, err, ErrIllegalValue)
		}
	}
}

// QU displays a route for 1 to 99 minutes (2.11), which may be given before
// or after the FLID.
func TestRouteDisplayMinutesRange(t *testing.T) {
	db.InitDB()
	InitCommands()
	h := makeTrackTestHarness()
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123"},
	})
	h.frame(0)

	for _, cmd := range []string{"QU 0 AAL123", "QU 100 AAL123", "QU 500 123", "QU AAL123 0", "QU 123 100"} {
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil); err != ErrIllegalValue {
			t.Errorf("%s: got error %v, want %v", cmd, err, ErrIllegalValue)
		}
	}
}

// 5 is not a data block offset direction in either keypad layout.
func TestKeypadFiveIsNoDirection(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123", Mode: av.TransponderModeAltitude,
			TransponderAltitude: 20000, Location: math.Point2LL{-73, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123", TrackingController: "1A", OwningTCW: "TCW1"},
	})
	h.frame(0)
	for _, flip := range []bool{false, true} {
		h.ep.FlipNumericKeypad = flip
		for _, cmd := range []string{"5 AAL123", "5/2 AAL123"} {
			if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil); err != ErrIllegalValue {
				t.Errorf("%q, inverted keypad %v: got %v, want %v", cmd, flip, err, ErrIllegalValue)
			}
		}
		if _, err, _ := h.ep.tryExecuteUserCommand(h.ctx, "9 AAL123", nil, nil); err != nil {
			t.Errorf("\"9 AAL123\", inverted keypad %v: %v", flip, err)
		}
	}
	if h.ep.TrackState["AAL123"].LeaderLineDirection == nil {
		t.Errorf("9 did not offset the data block")
	}
}

func TestAltitudeLimitsFilterRange(t *testing.T) {
	ep := &Scope{prefSet: &PreferenceSet{}}
	for _, limits := range [][2]int{{0, 999}, {100, 230}, {234, 400}} {
		if err := handleAltitudeLimitsFilter(ep, limits); err != nil {
			t.Errorf("%v: %v", limits, err)
		} else if f := ep.currentPrefs().AltitudeLimits; f.Targets != limits || f.LDBs != limits {
			t.Errorf("%v: filters set to %v and %v", limits, f.Targets, f.LDBs)
		}
	}

	// Degenerate and inverted ranges leave the filters as they were.
	for _, limits := range [][2]int{{0, 0}, {50, 50}, {200, 100}} {
		if err := handleAltitudeLimitsFilter(ep, limits); err != ErrInvalidAltitudeLimits {
			t.Errorf("%v: got error %v", limits, err)
		}
		if f := ep.currentPrefs().AltitudeLimits; f.Targets != [2]int{234, 400} {
			t.Errorf("%v: filter changed to %v", limits, f.Targets)
		}
	}
}
