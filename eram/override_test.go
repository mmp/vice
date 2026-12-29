// eram/override_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/sim"
)

// TestERAMCommandOverrideParsing checks that ERAM /OK and /TT command override
// forms parse into the expected handler and sim.CommandOverride value, while
// invalid forms are rejected. The command specifications are mirrored here
// with recording handlers because the registered handlers issue RPC calls on
// ctx.Client, which has no server connection in unit tests.
func TestERAMCommandOverrideParsing(t *testing.T) {
	h := makeTrackTestHarness()
	h.ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{
		"1A": {Position: "1A", ERAMFacility: true},
		"2B": {Position: "2B", ERAMFacility: true},
		"08": {Position: "08", ERAMFacility: true},
		"21": {Position: "21", ERAMFacility: true},
	}
	h.ctx.Client.State.Fixes = map[string]math.Point2LL{"TEAKK": {-73, 40}, "GNATT": {-72, 40}}
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123", Location: math.Point2LL{-73, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123", TrackingController: "2B", OwningTCW: "TCW2"},
	})
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "UAL456", Location: math.Point2LL{-73.5, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "UAL456", CID: "456", TrackingController: "2B", OwningTCW: "TCW2"},
	})
	h.frame(0)

	var gotAction string
	var gotOverride sim.CommandOverride
	var gotFixes []string

	record := func(name string, ov sim.CommandOverride) {
		gotAction = name
		gotOverride = ov
	}

	cmds := []userCommand{}
	add := func(spec string, fn any) {
		for s := range splitCommands(spec) {
			cmds = append(cmds, makeUserCommand(s, fn))
		}
	}

	// Mirror the registered override-capable commands from registerOpsCommands.
	add("QQ [ERAM_ALT_I] [TRACK]|QQ [TT] [ERAM_ALT_I] [TRACK]|QQ [ERAM_ALT_I] [TT] [TRACK]",
		func(ov sim.CommandOverride, alt InterimAltitude, trk *sim.Track) { record("QQ_SET", ov) })
	add("QQ [OK] [ERAM_ALT_I] [TRACK]|QQ [ERAM_ALT_I] [OK] [TRACK]",
		func(ov sim.CommandOverride, alt InterimAltitude, trk *sim.Track) error {
			if alt.Type != sim.InterimLocal {
				return ErrCommandFormat
			}
			record("QQ_SET_LOCAL", ov)
			return nil
		})
	add("QQ L [TRACK]|QQ [OK|TT] L [TRACK]|QQ L [OK|TT] [TRACK]",
		func(ov sim.CommandOverride, trk *sim.Track) { record("QQ_CLR_LOCAL", ov) })
	add("QQ [TRACK]|QQ [TT] [TRACK]",
		func(ov sim.CommandOverride, trk *sim.Track) { record("QQ_CLR", ov) })

	add("QZ [ERAM_ALT_A] [TRACK]|QZ [OK] [ERAM_ALT_A] [TRACK]|QZ [ERAM_ALT_A] [OK] [TRACK]",
		func(ov sim.CommandOverride, alt int, trk *sim.Track) { record("QZ_ALT", ov) })
	add("QZ [ALT_BLOCK] [TRACK]|QZ [OK] [ALT_BLOCK] [TRACK]|QZ [ALT_BLOCK] [OK] [TRACK]",
		func(ov sim.CommandOverride, blk [2]int, trk *sim.Track) { record("QZ_BLK", ov) })
	add("QZ [ALT_VFR] [TRACK]|QZ [OK] [ALT_VFR] [TRACK]|QZ [ALT_VFR] [OK] [TRACK]",
		func(ov sim.CommandOverride, alt altitudeEntry, trk *sim.Track) { record("QZ_VFR", ov) })

	add("QX [TRACK]",
		func(trk *sim.Track) { record("QX", sim.NoCommandOverride) })

	add("QU [TRACK]", func(trk *sim.Track) { record("QU_DISP", sim.NoCommandOverride) })
	add("QU /M [TRACK]", func(trk *sim.Track) { record("QU_MAX", sim.NoCommandOverride) })
	add("QU [FIXES_AND_TRACK]", func(ft fixesAndTrack) {
		gotFixes = ft.fixes
		record("QU_AMEND", ft.override)
	})

	add("QB [BCN_LIST]", func(codes []av.Squawk) { record("QB_BCN", sim.NoCommandOverride) })
	add("QB [FP_LIST]", func(ov sim.CommandOverride, fps []*sim.FlightPlan) {
		record("QB_CODE", ov)
	})
	add("QB [OK] [FP]", func(ov sim.CommandOverride, fp *sim.FlightPlan) {
		record("QB_CODE", ov)
	})
	add("QB [EQ_SUFFIX] [FP_LIST]", func(ov sim.CommandOverride, suffix string, fps []*sim.FlightPlan) {
		record("QB_QUAL", ov)
	})
	add("QB [OK] [EQ_SUFFIX] [FP]|QB [EQ_SUFFIX] [OK] [FP]",
		func(ov sim.CommandOverride, suffix string, fp *sim.FlightPlan) {
			record("QB_QUAL", ov)
		})

	add("QS [HSF_TEXT] [TRACK]|QS [OK] [HSF_TEXT] [TRACK]|QS [HSF_TEXT] [OK] [TRACK]",
		func(ov sim.CommandOverride, txt string, trk *sim.Track) { record("QS_TXT", ov) })
	add("QS [HSF_SPEED] [TRACK]|QS [OK] [HSF_SPEED] [TRACK]|QS [HSF_SPEED] [OK] [TRACK]",
		func(ov sim.CommandOverride, spd string, trk *sim.Track) { record("QS_SPD", ov) })
	add("QS [HSF_HDG] [TRACK]|QS [OK] [HSF_HDG] [TRACK]|QS [HSF_HDG] [OK] [TRACK]",
		func(ov sim.CommandOverride, hdg string, trk *sim.Track) { record("QS_HDG", ov) })
	add("QS [HSF_HDG][HSF_SPEED] [TRACK]|QS [OK] [HSF_HDG][HSF_SPEED] [TRACK]|QS [HSF_HDG][HSF_SPEED] [OK] [TRACK]",
		func(ov sim.CommandOverride, hdg, spd string, trk *sim.Track) { record("QS_HDG_SPD", ov) })
	add("QS */ [TRACK]|QS [OK] */ [TRACK]|QS */ [OK] [TRACK]",
		func(ov sim.CommandOverride, trk *sim.Track) { record("QS_DEL_HDG", ov) })
	add("QS /* [TRACK]|QS [OK] /* [TRACK]|QS /* [OK] [TRACK]",
		func(ov sim.CommandOverride, trk *sim.Track) { record("QS_DEL_SPD", ov) })
	add("QS * [TRACK]|QS [OK] * [TRACK]|QS * [OK] [TRACK]",
		func(ov sim.CommandOverride, trk *sim.Track) { record("QS_DEL_ALL", ov) })
	add("QS [TRACK]", func(trk *sim.Track) { record("QS_TOGGLE", sim.NoCommandOverride) })

	add("[TRACK]|QN [TRACK]|[OK] [TRACK]|QN [OK] [TRACK]",
		func(ov sim.CommandOverride, trk *sim.Track) { record("DEFAULT_TRK", ov) })
	add("[SECTOR_ID] [TRACK]|[OK] [SECTOR_ID] [TRACK]|[SECTOR_ID] [OK] [TRACK]|"+
		"QN [SECTOR_ID] [TRACK]|QN [OK] [SECTOR_ID] [TRACK]|QN [SECTOR_ID] [OK] [TRACK]|"+
		"QZ [SECTOR_ID] [TRACK]|QZ [OK] [SECTOR_ID] [TRACK]|QZ [SECTOR_ID] [OK] [TRACK]",
		func(ov sim.CommandOverride, sector string, trk *sim.Track) { record("HO_INIT", ov) })

	validCases := []struct {
		input      string
		wantAction string
		wantOv     sim.CommandOverride
		wantFixes  []string
	}{
		// QZ assigned altitude, block, VFR/OTP
		{"QZ 240 AAL123", "QZ_ALT", sim.NoCommandOverride, nil},
		{"QZ /OK 240 AAL123", "QZ_ALT", sim.WithCommandOverride, nil},
		{"QZ 240 /OK 123", "QZ_ALT", sim.WithCommandOverride, nil},
		{"QZ /OK 220B240 123", "QZ_BLK", sim.WithCommandOverride, nil},
		{"QZ 220B240 /OK AAL123", "QZ_BLK", sim.WithCommandOverride, nil},
		{"QZ /OK VFR/100 123", "QZ_VFR", sim.WithCommandOverride, nil},
		{"QZ OTP/350 /OK AAL123", "QZ_VFR", sim.WithCommandOverride, nil},

		// QQ interim, procedure, local interim
		{"QQ 130 123", "QQ_SET", sim.NoCommandOverride, nil},
		{"QQ /TT 130 123", "QQ_SET", sim.WithCommandOverride, nil},
		{"QQ 130 /TT 123", "QQ_SET", sim.WithCommandOverride, nil},
		{"QQ /TT P130 123", "QQ_SET", sim.WithCommandOverride, nil},
		{"QQ P130 /TT 123", "QQ_SET", sim.WithCommandOverride, nil},
		{"QQ /TT L130 123", "QQ_SET", sim.WithCommandOverride, nil},
		{"QQ /OK L130 123", "QQ_SET_LOCAL", sim.WithCommandOverride, nil},
		{"QQ L130 /OK 123", "QQ_SET_LOCAL", sim.WithCommandOverride, nil},
		{"QQ L 123", "QQ_CLR_LOCAL", sim.NoCommandOverride, nil},
		{"QQ /OK L 123", "QQ_CLR_LOCAL", sim.WithCommandOverride, nil},
		{"QQ L /OK 123", "QQ_CLR_LOCAL", sim.WithCommandOverride, nil},
		{"QQ /TT L 123", "QQ_CLR_LOCAL", sim.WithCommandOverride, nil},
		{"QQ L /TT 123", "QQ_CLR_LOCAL", sim.WithCommandOverride, nil},
		{"QQ 123", "QQ_CLR", sim.NoCommandOverride, nil},
		{"QQ /TT 123", "QQ_CLR", sim.WithCommandOverride, nil},

		// QX drop track (no /OK needed or accepted per ERAM Table B-1 / 6.1)
		{"QX AAL123", "QX", sim.NoCommandOverride, nil},

		// QU route display & route amendment
		{"QU 123", "QU_DISP", sim.NoCommandOverride, nil},
		{"QU /M 123", "QU_MAX", sim.NoCommandOverride, nil},
		{"QU TEAKK 123", "QU_AMEND", sim.NoCommandOverride, []string{"TEAKK"}},
		{"QU /OK TEAKK 123", "QU_AMEND", sim.WithCommandOverride, []string{"TEAKK"}},
		{"QU TEAKK /OK 123", "QU_AMEND", sim.WithCommandOverride, []string{"TEAKK"}},
		{"QU /OK TEAKK GNATT AAL123", "QU_AMEND", sim.WithCommandOverride, []string{"TEAKK", "GNATT"}},

		// QB beacon code list, discrete code, qualifier modification
		{"QB 1234", "QB_BCN", sim.NoCommandOverride, nil},
		{"QB AAL123/UAL456", "QB_CODE", sim.NoCommandOverride, nil},
		{"QB /OK AAL123", "QB_CODE", sim.WithCommandOverride, nil},
		{"QB L AAL123/UAL456", "QB_QUAL", sim.NoCommandOverride, nil},
		{"QB /OK L AAL123", "QB_QUAL", sim.WithCommandOverride, nil},
		{"QB L /OK 123", "QB_QUAL", sim.WithCommandOverride, nil},

		// QS 4th line HSF
		{"QS `LOWFUEL AAL123", "QS_TXT", sim.NoCommandOverride, nil},
		{"QS /OK `LOWFUEL AAL123", "QS_TXT", sim.WithCommandOverride, nil},
		{"QS `LOWFUEL /OK 123", "QS_TXT", sim.WithCommandOverride, nil},
		{"QS /S250 AAL123", "QS_SPD", sim.NoCommandOverride, nil},
		{"QS /OK /S250 AAL123", "QS_SPD", sim.WithCommandOverride, nil},
		{"QS /250 /OK 123", "QS_SPD", sim.WithCommandOverride, nil},
		{"QS 280 AAL123", "QS_HDG", sim.NoCommandOverride, nil},
		{"QS /OK 280 AAL123", "QS_HDG", sim.WithCommandOverride, nil},
		{"QS 280 /OK 123", "QS_HDG", sim.WithCommandOverride, nil},
		{"QS 330/81 AAL123", "QS_HDG_SPD", sim.NoCommandOverride, nil},
		{"QS /OK 330/81 AAL123", "QS_HDG_SPD", sim.WithCommandOverride, nil},
		{"QS 330/81 /OK 123", "QS_HDG_SPD", sim.WithCommandOverride, nil},
		{"QS /OK */ 123", "QS_DEL_HDG", sim.WithCommandOverride, nil},
		{"QS */ /OK 123", "QS_DEL_HDG", sim.WithCommandOverride, nil},
		{"QS /OK /* 123", "QS_DEL_SPD", sim.WithCommandOverride, nil},
		{"QS /* /OK 123", "QS_DEL_SPD", sim.WithCommandOverride, nil},
		{"QS /OK * 123", "QS_DEL_ALL", sim.WithCommandOverride, nil},
		{"QS * /OK 123", "QS_DEL_ALL", sim.WithCommandOverride, nil},
		{"QS 123", "QS_TOGGLE", sim.NoCommandOverride, nil},

		// Default / QN / QZ handoff accept and initiate
		{"123", "DEFAULT_TRK", sim.NoCommandOverride, nil},
		{"QN 123", "DEFAULT_TRK", sim.NoCommandOverride, nil},
		{"/OK 123", "DEFAULT_TRK", sim.WithCommandOverride, nil},
		{"QN /OK AAL123", "DEFAULT_TRK", sim.WithCommandOverride, nil},
		{"21 123", "HO_INIT", sim.NoCommandOverride, nil},
		{"21 /OK 123", "HO_INIT", sim.WithCommandOverride, nil},
		{"/OK 21 123", "HO_INIT", sim.WithCommandOverride, nil},
		{"QN 08 /OK 123", "HO_INIT", sim.WithCommandOverride, nil},
		{"QN /OK 08 123", "HO_INIT", sim.WithCommandOverride, nil},
		{"QZ 08 /OK 123", "HO_INIT", sim.WithCommandOverride, nil},
		{"QZ /OK 08 AAL123", "HO_INIT", sim.WithCommandOverride, nil},
	}

	for _, tc := range validCases {
		gotAction, gotOverride, gotFixes = "", sim.NoCommandOverride, nil
		_, err, handled := h.ep.dispatchCommand(h.ctx, cmds, &CommandInput{text: tc.input})
		if !handled || err != nil {
			t.Errorf("%q: handled=%v err=%v; want handled=true err=nil", tc.input, handled, err)
			continue
		}
		if gotAction != tc.wantAction || gotOverride != tc.wantOv {
			t.Errorf("%q: got (%s, %v), want (%s, %v)", tc.input, gotAction, gotOverride, tc.wantAction, tc.wantOv)
		}
		if tc.wantFixes != nil && !slices.Equal(gotFixes, tc.wantFixes) {
			t.Errorf("%q: got fixes %v, want %v", tc.input, gotFixes, tc.wantFixes)
		}
	}

	// Commands that must be rejected.
	invalidCases := []string{
		"QQ /OK 130 123",         // regular interim uses /TT, not /OK
		"QQ 130 /OK 123",         // regular interim uses /TT, not /OK
		"QQ /OK P130 123",        // procedure alt uses /TT, not /OK
		"QQ /OK 123",             // clear interim uses /TT, not /OK
		"QZ /TT 240 123",         // assigned alt uses /OK, not /TT
		"QX /OK AAL123",          // drop track takes no /OK (Table B-1, 6.1)
		"QU /OK 123",             // route display does not accept /OK
		"QU /OK /OK TEAKK 123",   // duplicate /OK
		"QU /TT TEAKK 123",       // route amendment uses /OK, not /TT
		"QB /OK AAL123/UAL456",   // multi-FLID /OK disallowed (2.15.2)
		"QB /OK L AAL123/UAL456", // multi-FLID /OK disallowed (2.15.2)
		"QS /OK 123",             // HSF display toggle does not accept /OK
		"/OK",                    // bare /OK without track
		"QN /OK",                 // bare QN /OK without track
	}
	for _, input := range invalidCases {
		gotAction = ""
		_, err, handled := h.ep.dispatchCommand(h.ctx, cmds, &CommandInput{text: input})
		if handled && err == nil {
			t.Errorf("%q: unexpectedly succeeded as %s", input, gotAction)
		}
	}
}

// TestERAMOverrideHandlerGuards verifies handler-level checks for ERAM /OK
// commands that do not require an RPC connection.
func TestERAMOverrideHandlerGuards(t *testing.T) {
	InitCommands()
	h := makeTrackTestHarness()
	h.ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{
		"1A": {Position: "1A", ERAMFacility: true},
		"2B": {Position: "2B", ERAMFacility: true},
		"3C": {Position: "3C", ERAMFacility: true},
	}

	own := &sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL123"},
		FlightPlan: &sim.FlightPlan{ACID: "AAL123", CID: "123", TrackingController: "1A", OwningTCW: "TCW1", HandoffController: "2B"},
	}
	otherNoHO := &sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "UAL456"},
		FlightPlan: &sim.FlightPlan{ACID: "UAL456", CID: "456", TrackingController: "2B", OwningTCW: "TCW2"},
	}
	h.addTrack(own)
	h.addTrack(otherNoHO)
	h.frame(0)

	// /OK accept handoff rejects our own track and tracks not in handoff.
	for _, cmd := range []string{"/OK AAL123", "QN /OK AAL123", "/OK UAL456", "QN /OK UAL456"} {
		if _, err, handled := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil); !handled || err != ErrIllegalUserAction {
			t.Errorf("%q: got handled=%v err=%v, want true/%v", cmd, handled, err, ErrIllegalUserAction)
		}
	}

	// Non-override commands reject /OK as syntax errors.
	for _, cmd := range []string{"QP /OK AAL123", "QF /OK AAL123", "QX /OK AAL123", "QQ /OK 240 UAL456"} {
		if _, err, handled := h.ep.tryExecuteUserCommand(h.ctx, cmd, nil, nil); handled && err == nil {
			t.Errorf("%q: unexpectedly succeeded", cmd)
		}
	}

	// QB with /OK rejects multiple FLIDs (2.15.2) via executeERAMCommand -> FORMAT.
	for _, cmd := range []string{"QB /OK AAL123/UAL456", "QB /OK L AAL123/UAL456", "QB L /OK AAL123/UAL456"} {
		var inp inputText
		inp.Set(cmd)
		if _, err := h.ep.executeERAMCommand(h.ctx, inp); err != ErrCommandFormat {
			t.Errorf("%q: got err=%v, want %v", cmd, err, ErrCommandFormat)
		}
	}

	// /OK with a clicked track (slew) parses into the same accept-handoff guard.
	pos := math.Point2LL{-73, 40}
	if _, err, handled := h.ep.tryExecuteUserCommand(h.ctx, "/OK "+locationSymbol, []math.Point2LL{pos},
		[]av.ADSBCallsign{"UAL456"}); !handled || err != ErrIllegalUserAction {
		t.Errorf("/OK[SLEW] on non-handoff: got handled=%v err=%v, want true/%v", handled, err, ErrIllegalUserAction)
	}
}
