// eram/dbmenu_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// The altitude menu's FP row shows the assigned altitude in the form it was
// assigned, whenever there is an interim altitude or the assigned altitude
// is not a single altitude.
func TestAltitudeMenuFPLabel(t *testing.T) {
	for _, tc := range []struct {
		name string
		fp   sim.FlightPlan
		want string // "" when the row is not shown
	}{
		{"single altitude", sim.FlightPlan{AssignedAltitude: 35000}, ""},
		{"interim", sim.FlightPlan{AssignedAltitude: 35000, InterimAlt: 24000}, "FP 350"},
		{"local interim", sim.FlightPlan{AssignedAltitude: 35000, LocalInterimAlt: 24000}, "FP 350"},
		{"descending via a STAR", sim.FlightPlan{PerceivedAssigned: 9000, InterimAlt: 11000}, "FP 090"},
		{"block", sim.FlightPlan{AltitudeBlock: [2]int{22000, 23000}}, "FP 220B230"},
		{"block and interim", sim.FlightPlan{AltitudeBlock: [2]int{22000, 23000}, InterimAlt: 21000}, "FP 220B230"},
		{"VFR", sim.FlightPlan{AssignedAltitudeQualifier: sim.VFRAltitude}, "FP VFR"},
		{"VFR-on-top", sim.FlightPlan{AssignedAltitude: 10500, AssignedAltitudeQualifier: sim.OTPAltitude},
			"FP OTP/105"},
	} {
		label, ok := altitudeMenuFPLabel(&tc.fp)
		if ok != (tc.want != "") || label != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.name, label, ok, tc.want)
		}
	}
}

// The altitude menu's interim row shows the interim or procedure altitude
// under a local interim altitude.
func TestAltitudeMenuInterimLabel(t *testing.T) {
	for _, tc := range []struct {
		name string
		fp   sim.FlightPlan
		want string // "" when the row is not shown
	}{
		{"interim", sim.FlightPlan{AssignedAltitude: 35000, InterimAlt: 28000}, ""},
		{"local interim", sim.FlightPlan{AssignedAltitude: 35000, LocalInterimAlt: 24000}, ""},
		{"local interim over interim", sim.FlightPlan{AssignedAltitude: 35000, InterimAlt: 28000,
			LocalInterimAlt: 24000}, "280T"},
		{"local interim over procedure", sim.FlightPlan{InterimAlt: 18000, InterimType: sim.InterimProcedure,
			LocalInterimAlt: 20000}, "180P"},
	} {
		label, ok := altitudeMenuInterimLabel(&tc.fp)
		if ok != (tc.want != "") || label != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.name, label, ok, tc.want)
		}
	}
}

// The altitude menu lists altitudes 1,000 feet apart up to FL410 and 2,000
// feet apart above it.
func TestAltitudeMenuAlts(t *testing.T) {
	for i := 1; i < len(altitudeMenuAlts); i++ {
		hi, lo := altitudeMenuAlts[i-1], altitudeMenuAlts[i]
		if step := util.Select(lo >= 410, 20, 10); hi-lo != step {
			t.Errorf("%03d follows %03d; expected a step of %d", lo, hi, step)
		}
	}
	if first, last := altitudeMenuAlts[0], altitudeMenuAlts[len(altitudeMenuAlts)-1]; first != 590 || last != 10 {
		t.Errorf("list runs from %03d to %03d; expected 590 to 010", first, last)
	}
}

// In turn mode the heading menu lists the eleven turns of 5 to 55 degrees,
// two to a row as figures 16-2 and 16-3 show.
func TestHeadingMenuTurnRows(t *testing.T) {
	want := [][2]string{{"50L", "55L"}, {"40L", "45L"}, {"30L", "35L"}, {"20L", "25L"}, {"10L", "15L"}, {"", "5L"}}
	if got := headingMenuRows(true, false); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A stored heading gives the closest listed value current value emphasis.
func TestHeadingMenuCurrentValue(t *testing.T) {
	for _, tc := range []struct {
		heading string
		lt, rt  bool
		want    string
	}{
		{"245", false, false, "245"},
		{"247", false, false, "245"},
		{"248", false, false, "250"},
		{"358", false, false, "360"},
		{"002", false, false, "360"},
		{"003", false, false, "005"},
		{"000", false, false, ""},
		{"361", false, false, ""},
		{"45", false, false, ""},
		{"PH", false, false, ""},
		{"30L", false, false, ""},
		{"30L", true, false, "30L"},
		{"23L", true, false, "25L"},
		{"22L", true, false, "20L"},
		{"4L", true, false, ""},
		{"75L", true, false, ""},
		{"30R", true, false, ""},
		{"53R", false, true, "55R"},
	} {
		if got := headingMenuCurrentValue(tc.heading, tc.lt, tc.rt); got != tc.want {
			t.Errorf("%q (LT %v, RT %v): got %q, want %q", tc.heading, tc.lt, tc.rt, got, tc.want)
		}
	}
}

// The speed menu opens in the units of the assigned speed or, with none, in
// Mach at or above FL290.
func TestSpeedMenuOpensInMach(t *testing.T) {
	for _, tc := range []struct {
		name string
		fp   sim.FlightPlan
		want bool
	}{
		{"FL350", sim.FlightPlan{AssignedAltitude: 35000}, true},
		{"FL290", sim.FlightPlan{AssignedAltitude: 29000}, true},
		{"FL280", sim.FlightPlan{AssignedAltitude: 28000}, false},
		{"interim below FL290", sim.FlightPlan{AssignedAltitude: 35000, InterimAlt: 28000}, false},
		{"block", sim.FlightPlan{AltitudeBlock: [2]int{30000, 34000}}, true},
		{"assigned speed", sim.FlightPlan{AssignedAltitude: 35000, SecondaryScratchpad: "S250"}, false},
		{"assigned Mach", sim.FlightPlan{AssignedAltitude: 28000, SecondaryScratchpad: "M78"}, true},
	} {
		if got := speedMenuOpensInMach(&tc.fp); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The speed menu lists 400 to 70 knots and Mach .99 to .61.
func TestSpeedMenuValues(t *testing.T) {
	for _, tc := range []struct {
		mach        bool
		n           int
		first, last speedValue
	}{
		{false, 34, speedValue{"S400", "400"}, speedValue{"S070", "70"}},
		{true, 39, speedValue{"M99", ".99"}, speedValue{"M61", ".61"}},
	} {
		v := speedMenuValues(tc.mach)
		if len(v) != tc.n || v[0] != tc.first || v[len(v)-1] != tc.last {
			t.Errorf("Mach %v: got %d values from %v to %v; want %d from %v to %v", tc.mach, len(v), v[0],
				v[len(v)-1], tc.n, tc.first, tc.last)
		}
	}
}

// A menu starts the cursor on the pick area the manual gives (4.2.1.3.1,
// 16.1.1, 16.3), on the FP pick area or current value of the altitude and
// speed menus, or else on the close button, and the held click that opened
// the menu doesn't select that pick area.
func TestMenuOpeningCursor(t *testing.T) {
	type open func(ep *Scope, ctx *scope.Context, trk *sim.Track, host math.Extent2D)
	openAltimSetMenu := func(ep *Scope, ctx *scope.Context, _ *sim.Track, host math.Extent2D) {
		ep.openViewMenu(ctx, "altim-set", altimSetMenu{}, host)
	}
	for _, tc := range []struct {
		name string
		open open
		fp   sim.FlightPlan
		row  int // 18-pixel menu row of the cursor; the title bar is row 0
		left bool
	}{
		{"altitude FP", (*Scope).openAltitudeMenu, sim.FlightPlan{AssignedAltitude: 37000, InterimAlt: 29000}, 1, false},
		// The pick list centers the current altitude on its fourth row.
		{"altitude current", (*Scope).openAltitudeMenu, sim.FlightPlan{AssignedAltitude: 23000}, 6, true},
		{"altitude none", (*Scope).openAltitudeMenu, sim.FlightPlan{}, 0, false},
		{"heading current", (*Scope).openHeadingMenu, sim.FlightPlan{Scratchpad: "245"}, 5, false},
		{"heading 30L", (*Scope).openHeadingMenu, sim.FlightPlan{Scratchpad: "60L"}, 4, true},
		{"heading none", (*Scope).openHeadingMenu, sim.FlightPlan{}, 0, false},
		{"free text", (*Scope).openFreeTextMenu, sim.FlightPlan{Scratchpad: "HELLO"}, 2, false},
		{"speed current", (*Scope).openSpeedMenu, sim.FlightPlan{AssignedAltitude: 23000, SecondaryScratchpad: "S250"},
			5, true},
		{"speed none", (*Scope).openSpeedMenu, sim.FlightPlan{AssignedAltitude: 23000}, 0, false},
		{"ALTIM SET", openAltimSetMenu, sim.FlightPlan{}, 8, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ep := makeRowTestScope()
			ctx := makeTrackTestHarness().ctx
			ctx.DrawExtent = math.Extent2D{P1: [2]float32{1600, 900}}
			ctx.Platform = warpingPlatform{}
			fp := tc.fp
			fp.ACID = "SWA3736"
			trk := &sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: "SWA3736"}, FlightPlan: &fp}
			ctx.Client.State.Tracks[trk.ADSBCallsign] = trk

			host := math.Extent2D{P0: [2]float32{400, 400}, P1: [2]float32{460, 440}}
			ctx.Mouse = &platform.MouseState{Pos: host.Center()}
			ctx.Mouse.Down[platform.MouseButtonPrimary] = true
			tc.open(ep, ctx, trk, host)
			var cb renderer.CommandBuffer
			ep.popup.draw(ep, ctx, scope.GetTransformations(ctx.DrawExtent, 45, math.Point2LL{-73, 40}, 100, 0), &cb)
			if ep.popup == nil {
				t.Fatal("the held opening click selected a pick area")
			}

			e, p := ep.popupExtent, ctx.Mouse.Pos
			row, left := int((e.P1[1]-p[1])/18), p[0] < e.Center()[0]
			if !e.Inside(p) || row != tc.row || left != tc.left {
				t.Errorf("cursor at %v in menu %v: row %d, left %v; want row %d, left %v", p, e, row, left,
					tc.row, tc.left)
			}
		})
	}
}

// A pending point out is shown from the flight plan alone, so a scope that
// was not signed on when it was made--during prespawn, say--still shows it,
// and the receiver's FDB stays after it is acknowledged until QP <FLID>.
// Once the user's point out is acknowledged, its indicator stays as a white
// "A" until dismissed.
func TestPointOutIndicator(t *testing.T) {
	h := makeTrackTestHarness()
	inbound := &sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1", Mode: av.TransponderModeAltitude,
			TransponderAltitude: 20000, Location: math.Point2LL{-73, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "AAL1", OwningTCW: "TCW2",
			PointOuts: []sim.PointOut{{FromController: "2B", ToController: "1A"}}},
	}
	outbound := &sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "UAL2", Mode: av.TransponderModeAltitude,
			TransponderAltitude: 20000, Location: math.Point2LL{-73.5, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "UAL2",
			PointOuts: []sim.PointOut{{FromController: "1A", ToController: "2B"}}},
	}
	h.addTrack(inbound)
	h.addTrack(outbound)
	h.frame(0)

	glyph := func(trk *sim.Track) rune {
		ch, _, _ := h.ep.pointOutIndicatorGlyph(h.ctx, trk)
		return ch
	}

	if g := glyph(inbound); g != 'P' {
		t.Errorf("inbound point out: got indicator %q, want 'P'", g)
	}
	ps := h.ep.currentPrefs()
	ps.Brightness.FDB, ps.Brightness.Text = 90, 40
	if _, c, _ := h.ep.pointOutIndicatorGlyph(h.ctx, inbound); c != ps.Brightness.Text.ScaleRGB(colors.yellow) {
		t.Errorf("inbound point out: indicator color %v is not at the TEXT brightness", c)
	}
	if dt := h.ep.datablockType(h.ctx, *inbound); dt != FullDatablock {
		t.Errorf("inbound point out: got datablock type %v, want a full datablock", dt)
	}
	if g := glyph(outbound); g != 'P' {
		t.Errorf("outbound point out: got indicator %q, want 'P'", g)
	}
	if _, err := h.ep.requestSuppressDatablock(h.ctx, inbound); err == nil {
		t.Errorf("QP cleared the FDB lock of a pending point out")
	}

	h.ep.handlePointOutIndicatorClick(h.ctx, *outbound, math.Extent2D{})
	if h.ep.popup == nil {
		t.Errorf("clicking a pending outbound point out did not open the pop-up")
	}
	h.ep.popup = nil

	inbound.FlightPlan.PointOuts = nil
	outbound.FlightPlan.PointOuts = nil
	h.frame(time.Second, sim.Event{Type: sim.AcknowledgedPointOutEvent, ACID: "UAL2",
		FromController: "2B", ToController: "1A"})
	if g := glyph(outbound); g != 'A' {
		t.Errorf("acknowledged point out: got indicator %q, want 'A'", g)
	}

	if dt := h.ep.datablockType(h.ctx, *inbound); dt != FullDatablock {
		t.Errorf("acknowledged inbound point out: got datablock type %v, want a full datablock", dt)
	}
	if _, err := h.ep.requestSuppressDatablock(h.ctx, inbound); err != nil {
		t.Errorf("QP of an acknowledged point out: %v", err)
	}
	if dt := h.ep.datablockType(h.ctx, *inbound); dt != LimitedDatablock {
		t.Errorf("after QP: got datablock type %v, want a limited datablock", dt)
	}

	h.ep.handlePointOutIndicatorClick(h.ctx, *outbound, math.Extent2D{})
	if h.ep.pointOutIndicatorActive(h.ctx, outbound) {
		t.Errorf("dismissed acknowledgment is still shown")
	}

	// QP <FLID> requests the FDB again and then suppresses it.
	for _, want := range []DatablockType{FullDatablock, LimitedDatablock} {
		if _, err := h.ep.requestSuppressDatablock(h.ctx, inbound); err != nil {
			t.Errorf("QP: %v", err)
		}
		if dt := h.ep.datablockType(h.ctx, *inbound); dt != want {
			t.Errorf("after QP: got datablock type %v, want %v", dt, want)
		}
	}
}

// The point out pop-up lists the other sectors in one row. The originator's
// shows unacknowledged receivers yellow and boxed and acknowledged ones white,
// which a click removes. The receiver's shows the originators cyan and boxed
// until acknowledged, then white until removed, and its P turns white once
// all are acknowledged.
func TestPointOutPopupRow(t *testing.T) {
	h := makeTrackTestHarness()
	type seg struct {
		text  string
		color renderer.RGB
		boxed bool
	}
	segments := func(row MenuItem) []seg {
		return util.MapSlice(row.Segments, func(s MenuSegment) seg { return seg{s.Text, s.Color, s.Boxed} })
	}
	click := func(row MenuItem, text string) {
		i := slices.IndexFunc(row.Segments, func(s MenuSegment) bool { return s.Text == text })
		if i == -1 || row.Segments[i].OnClick == nil {
			t.Fatalf("no clickable %s in %+v", text, segments(row))
		}
		row.Segments[i].OnClick(MenuClickPrimary)
	}

	outbound := &sim.Track{FlightPlan: &sim.FlightPlan{ACID: "UAL2",
		PointOuts: []sim.PointOut{{FromController: "1A", ToController: "2B"}}}}
	h.ep.AckedPointOuts["UAL2"] = []sim.ControlPosition{"3C"}
	po := &pointOutPopup{acid: "UAL2", outbound: true}
	row := po.row(h.ep, h.ctx, outbound)
	want := []seg{{"2B", colors.yellow, true}, {"3C", colors.pointOut.white, false}}
	if row.Color != colors.yellow || !slices.Equal(segments(row), want) {
		t.Errorf("originator: got P %v and %+v, want yellow and %+v", row.Color, segments(row), want)
	}
	click(row, "3C")
	if len(h.ep.AckedPointOuts["UAL2"]) != 0 {
		t.Errorf("originator: acknowledged sector not removed")
	}

	inbound := &sim.Track{FlightPlan: &sim.FlightPlan{ACID: "AAL1", PointOuts: []sim.PointOut{
		{FromController: "2B", ToController: "1A"}, {FromController: "3C", ToController: "1A"}}}}
	po = &pointOutPopup{acid: "AAL1"}
	row = po.row(h.ep, h.ctx, inbound)
	want = []seg{{"2B", colors.pointOut.cyan, true}, {"3C", colors.pointOut.cyan, true}}
	if row.Color != colors.pointOut.cyan || !slices.Equal(segments(row), want) {
		t.Errorf("receiver: got P %v and %+v, want cyan and %+v", row.Color, segments(row), want)
	}

	// Acknowledging 2B takes it off the flight plan's pending point outs.
	po.originators[0].acked = true
	inbound.FlightPlan.PointOuts = inbound.FlightPlan.PointOuts[1:]
	row = po.row(h.ep, h.ctx, inbound)
	want = []seg{{"2B", colors.pointOut.white, false}, {"3C", colors.pointOut.cyan, true}}
	if row.Color != colors.pointOut.cyan || !slices.Equal(segments(row), want) {
		t.Errorf("receiver, 2B acknowledged: got P %v and %+v, want cyan and %+v", row.Color, segments(row), want)
	}

	po.originators[1].acked = true
	inbound.FlightPlan.PointOuts = nil
	row = po.row(h.ep, h.ctx, inbound)
	if row.Color != colors.pointOut.white || len(row.Segments) != 2 {
		t.Errorf("receiver, all acknowledged: got P %v and %+v, want white and two sectors", row.Color, segments(row))
	}
	click(row, "2B")
	if row = po.row(h.ep, h.ctx, inbound); len(row.Segments) != 1 || row.Segments[0].Text != "3C" {
		t.Errorf("receiver: after removing 2B got %+v", segments(row))
	}
}
