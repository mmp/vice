// stars/fdb.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"fmt"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

func (sp *Scope) buildFullDatablock(ctx *scope.Context, trk sim.Track, sfp *sim.FlightPlan, color renderer.RGB,
	brightness scope.Brightness, altitude, sp1, groundspeed, handoffId, handoffTCP, actype string,
	pilotReportedAltitude, beaconator, beaconMismatch, displayBeaconCode bool) *fullDatablock {
	fa := ctx.FacilityAdaptation
	state := sp.TrackState[trk.ADSBCallsign]
	db := sp.fdbArena.AllocClear()

	// Line 0
	// Field 0: special conditions, safety alerts (red), cautions (yellow)
	alerts := sp.getDatablockAlerts(ctx, trk, FullDatablock)
	copy(db.field0[:], alerts[:])

	// Line 1
	// Field 1: ACID (or squawk if beaconator)
	if beaconator && state.track.Mode != av.TransponderModeStandby {
		formatDBText(db.field1[:], state.track.Squawk.String(), color, false)
	} else {
		formatDBText(db.field1[:], string(sfp.ACID), color, false)
	}

	// Field 2: various symbols for inhibited stuff
	if state != nil { // FIXME: these should live in FlightPlan
		if state.InhibitMSAW || sfp.DisableMSAW {
			if sfp.DisableCA {
				formatDBText(db.field2[:], "+", color, false)
			} else {
				formatDBText(db.field2[:], "*", color, false)
			}
		} else if sfp.DisableCA || sfp.MCISuppressedCode != 0 {
			formatDBText(db.field2[:], STARSTriangleCharacter, color, false)
		}
	}

	// Field 8: point out, rejected pointout, redirected
	// handoffs... Some flash, some don't.
	if state != nil {
		outbound := ctx.OutboundPointOuts(sfp)
		if len(ctx.InboundPointOuts(sfp)) > 0 {
			formatDBText(db.field8[:], "PO", color, false)
		} else if len(outbound) > 0 {
			id := outbound[0].ToController
			if len(id) > 1 && id[0] >= '0' && id[0] <= '9' {
				id = id[1:]
			}
			formatDBText(db.field8[:], "PO"+string(id), color, false)
		} else if ctx.InterpolatedSimTime.Before(state.UNFlashingEndTime) {
			formatDBText(db.field8[:], "UN", color, true)
		} else if state.POFlashingEndTime.After(ctx.InterpolatedSimTime) {
			formatDBText(db.field8[:], "PO", color, true)
		} else if sfp.RedirectedHandoff.ShowRDIndicator(ctx.UserPrimaryPosition(), state.RDIndicatorEnd, ctx.InterpolatedSimTime) {
			formatDBText(db.field8[:], "RD", color, false)
		}
	}

	// Line 2
	// Fields 3 and 4: altitude/scratchpad/handoff, populated per clock phase.
	field3Length := util.Select(fa.Datablocks.AllowLongScratchpad, 4, 3)
	fmtPad := func(s string) string {
		for len([]rune(s)) < field3Length {
			s += " "
		}
		return s
	}
	writeAlt34 := func(phase int) {
		if pilotReportedAltitude {
			formatDBText(db.field34[phase][:], fmtPad(altitude+"*"), color, false)
		} else {
			formatDBText(db.field34[phase][:], fmtPad(altitude)+handoffId, color, false)
		}
	}
	// Fields 3 and 4 keep their columns when they are blank, so that field 5
	// does not move.
	for phase := range db.field34 {
		formatDBText(db.field34[phase][:], fmtPad("")+" ", color, false)
	}
	sp2 := sfp.SecondaryScratchpad
	sp2OnLine2 := sp2 != "" && !fa.Datablocks.FDB.Scratchpad2OnLine3

	// When MSAW or CA is active, or the track is coasting or frozen, altitude
	// is forced into all clock phases, overriding the normal timesharing of
	// scratchpad/handoff TCP.
	forceAlt := db.hasAlertInField0('L', 'A') || db.hasAlertInField0('C', 'A') || coastOrFrozen(trk, sfp)

	// Phase 1: altitude
	if altitude != "" || handoffId != " " {
		writeAlt34(0)
	}

	// Phase 2: scratchpad 1 → scratchpad 2 → altitude
	if forceAlt {
		writeAlt34(1)
	} else if sp1 != "" {
		formatDBText(db.field34[1][:], fmtPad(sp1)+handoffId, color, false)
	} else if sp2OnLine2 {
		// TODO: confirm no handoffId here
		formatDBText(db.field34[1][:], fmtPad(sp2)+"+", color, false)
	} else if altitude != "" || handoffId != " " {
		writeAlt34(1)
	}

	// Phase 3: handoffTCP → scratchpad 2 → scratchpad 1 → altitude
	if forceAlt {
		writeAlt34(2)
	} else if handoffTCP != "" && !fa.Datablocks.FDB.DisplayFacilityOnly {
		formatDBText(db.field34[2][:], fmtPad(handoffTCP)+handoffId, color, false)
	} else if sp2OnLine2 {
		formatDBText(db.field34[2][:], fmtPad(sp2)+"+", color, false)
	} else if sp1 != "" {
		formatDBText(db.field34[2][:], fmtPad(sp1)+handoffId, color, false)
	} else if altitude != "" || handoffId != " " {
		writeAlt34(2)
	}

	// Phase 4: when altitude is forced, it goes here too (normally blank).
	if forceAlt {
		writeAlt34(3)
	}
	// Otherwise intentionally blank. In real STARS, all FDB_L2_C1 rules use explicit clock_phase
	// 1/2/3 guards with no unguarded fallthrough, so phase 4 only shows all-phases overrides
	// (frozen, coast, AMB, NAT). Unlike PDB which has an unguarded mode-c fallthrough rule.

	// Field 5: speed/actype/reqalt, populated per clock phase.
	sp.fillFDBField5(ctx, trk, sfp, db, color, groundspeed, actype)

	// Field 6: ATPA/beacon, populated per clock phase.
	sp.fillFDBField6(ctx, trk, sfp, db, color, brightness, beaconMismatch, displayBeaconCode)

	// Field 7: assigned alt/sp2/beacon mismatch, populated per clock phase.
	sp.fillFDBField7(ctx, trk, sfp, db, color, beaconMismatch)

	return db
}

func (sp *Scope) fillFDBField5(ctx *scope.Context, trk sim.Track, sfp *sim.FlightPlan, db *fullDatablock,
	color renderer.RGB, groundspeed, actype string) {
	state := sp.TrackState[trk.ADSBCallsign]
	rulesCategory := flightRulesIndicator(sfp)
	rulesCategory += util.Select(sfp.CWTCategory != "", sfp.CWTCategory, " ")
	rulesCategory += " "

	inhibitACType := sfp.InhibitACTypeDisplay ||
		(state != nil && state.InhibitACTypeDisplay != nil && *state.InhibitACTypeDisplay)
	forceACType := ctx.InterpolatedSimTime.Before(sfp.ForceACTypeDisplayEndTime) ||
		(state != nil && ctx.InterpolatedSimTime.Before(state.ForceACTypeDisplayEndTime))
	ident := state.track.Ident
	hasForceACType := forceACType && !inhibitACType && actype != "" && !ident
	showACType := !ident && actype != "" && !inhibitACType

	// Helper: write groundspeed + indicators (IF/HL/ID + rules/CWT).
	writeGSRules := func(field []dbChar) {
		if state == nil {
			return
		}
		if trk.IsUnsupportedDB() {
			// No radar return, so show 00 for speed with CWT/flight rules,
			// or HL for a flight in hold (5.4.5).
			idx := formatDBText(field, util.Select(sfp.HoldState, "HL", "00"), color, false)
			formatDBText(field[idx:], rulesCategory, color, false)
			return
		}
		// The speed slot shows a blinking "IF" on an interfacility transfer
		// error (FDB_L2_SPEED, xfer_error_flag != ho_if_err_ok), else "HL" when
		// holding, else the groundspeed. The trailing indicator (ident, or
		// flight-rules + CWT) follows it in every case.
		speed := util.Select(state.IFFlashing, "IF", util.Select(sfp.HoldState, "HL", groundspeed))
		idx := formatDBText(field, speed, color, state.IFFlashing)
		if ident {
			formatDBText(field[idx:], "ID", color, true)
		} else {
			formatDBText(field[idx:], rulesCategory, color, false)
		}
	}

	// Helper: write aircraft type + RNAV indicator.
	writeACType := func(field []dbChar) {
		rnav := util.Select(sfp.RNAV, "^", " ")
		formatDBText(field, actype+rnav, color, false)
	}

	// Helper: write requested altitude if adapted and available.
	writeReqAlt := func(field []dbChar) bool {
		if ident || forceACType {
			return false
		}
		if state != nil && state.DisplayRequestedAltitude != nil && !*state.DisplayRequestedAltitude {
			return false
		}
		if state == nil || (state.DisplayRequestedAltitude == nil && !sp.displayRequestedAltitude(ctx)) {
			return false
		}
		if alt := sfp.RequestedAltitude; alt != 0 {
			// FIXME: 2-67: with 2-char TCPs, the "R" goes in the
			// second place in field 4 when requested altitude is
			// being displayed--i.e., it is always in the 5th
			// column of this row of the datablock.
			formatDBText(field, fmt.Sprintf("R%03d ", alt/100), color, false)
			return true
		}
		return false
	}

	// Phase 1: forceACType → actype. Otherwise: GS + indicators.
	if hasForceACType {
		writeACType(db.field5[0][:])
	} else {
		writeGSRules(db.field5[0][:])
	}

	// Phase 2: forceACType → actype. Otherwise: actype → GS.
	if hasForceACType || showACType {
		writeACType(db.field5[1][:])
	} else {
		writeGSRules(db.field5[1][:])
	}

	// Phase 3: forceACType → actype. Otherwise: reqalt → actype → GS.
	if hasForceACType {
		writeACType(db.field5[2][:])
	} else if !writeReqAlt(db.field5[2][:]) {
		if showACType {
			writeACType(db.field5[2][:])
		} else {
			writeGSRules(db.field5[2][:])
		}
	}

	// Phase 4: same as phase 2.
	copy(db.field5[3][:], db.field5[1][:])
}

func (sp *Scope) fillFDBField6(ctx *scope.Context, trk sim.Track, sfp *sim.FlightPlan, db *fullDatablock,
	color renderer.RGB, brightness scope.Brightness, beaconMismatch, displayBeaconCode bool) {
	if trk.IsUnsupportedDB() {
		return
	}
	state := sp.TrackState[trk.ADSBCallsign]

	// Helper: try to write ATPA content (*TPA, NOWGT, or intrail distance).
	writeATPA := func(field []dbChar) bool {
		if state.DisplayATPAWarnAlert != nil && !*state.DisplayATPAWarnAlert {
			formatDBText(field, "*TPA", color, false)
			return true
		}
		if state.IntrailDistance != 0 && sp.currentPrefs().DisplayATPAInTrailDist && !state.InhibitDisplayInTrailDist {
			distColor := color
			if state.ATPAStatus == ATPAStatusWarning {
				distColor = sp.Colors.ATPAWarning
			} else if state.ATPAStatus == ATPAStatusAlert {
				distColor = sp.Colors.ATPAAlert
			}
			if sfp.CWTCategory == "" {
				formatDBText(field, "NOWGT", distColor, false)
			} else {
				formatDBText(field, fmt.Sprintf("%.2f", state.IntrailDistance), distColor, false)
			}
			return true
		}
		return false
	}

	// Helper: try to write beacon code content (display beacon, mismatch, or duplicate).
	writeBeacon := func(field []dbChar) bool {
		if displayBeaconCode {
			formatDBText(field, state.track.Squawk.String(), brightness.ScaleRGB(sp.Colors.TextWarning), true)
			return true
		}
		if beaconMismatch {
			formatDBText(field, state.track.Squawk.String(), color, false)
			return true
		}
		if _, ok := sp.DuplicateBeacons[state.track.Squawk]; ok && state.DBAcknowledged != state.track.Squawk {
			formatDBText(field, "DB", color, false)
			return true
		}
		return false
	}

	// Phase 1: ATPA first → beacon
	if !writeATPA(db.field6[0][:]) {
		writeBeacon(db.field6[0][:])
	}

	// Phase 2: ATPA first → beacon (same priority as phase 1)
	if !writeATPA(db.field6[1][:]) {
		writeBeacon(db.field6[1][:])
	}

	// Phase 3: beacon first → ATPA (priority inversion)
	if !writeBeacon(db.field6[2][:]) {
		writeATPA(db.field6[2][:])
	}

	// Phase 4: blank
}

func (sp *Scope) fillFDBField7(ctx *scope.Context, trk sim.Track, sfp *sim.FlightPlan, db *fullDatablock,
	color renderer.RGB, beaconMismatch bool) {
	leaderLineDirection := sp.getLeaderLineDirection(ctx, trk)
	altSet := sfp.AssignedAltitude != 0
	rightJustify := leaderLineDirection >= math.South
	sp2OnLine3 := ctx.FacilityAdaptation.Datablocks.FDB.Scratchpad2OnLine3

	// With scratchpad 2 on line 3 and a westerly leader line, the assigned
	// altitude and scratchpad 2 are right-aligned in six columns of field 7.
	// Each line is right-justified, so this keeps line 3 the same length in
	// every clock phase and puts the ATPA decimal point one column left of the
	// start of the altitude/scratchpad on line 2.
	const sp2Line3Width = 6
	rightAlignStart := func(text string) int { return sp2Line3Width - len([]rune(text)) }

	// Field 7 text starts after field 6 and one blank column (Figure 2-20).

	// Helper: write assigned altitude into a field7 phase slot.
	writeAssignedAlt := func(field []dbChar) {
		if !altSet {
			return
		}
		altText := fmt.Sprintf("A%03d", sfp.AssignedAltitude/100)
		startIdx := 1
		if sp2OnLine3 && rightJustify {
			startIdx = rightAlignStart(altText)
		}
		for i, ch := range altText {
			if startIdx+i >= len(field) {
				break
			}
			field[startIdx+i] = dbChar{ch: ch, color: color}
		}
	}

	// Helper: write beacon mismatch squawk into a field7 phase slot.
	writeBeaconMismatch := func(field []dbChar) {
		if !beaconMismatch {
			return
		}
		formatDBText(field[1:], sfp.AssignedSquawk.String(), color, true)
	}

	if sp2OnLine3 {
		sp2 := sfp.SecondaryScratchpad
		sp2Set := sp2 != ""

		// Helper: write scratchpad 2 into a field7 phase slot.
		writeSP2 := func(field []dbChar) {
			if !sp2Set {
				return
			}
			runes := []rune(sp2)
			if len(runes) > 3 {
				runes = runes[:4]
			}
			for len(runes) < 4 {
				runes = append(runes, ' ')
			}
			text := string(runes) + "+"
			startIdx := util.Select(rightJustify, rightAlignStart(text), 2)
			formatDBText(field[startIdx:], text, color, false)
		}

		// Per-phase priority with SP2 timesharing.
		if beaconMismatch {
			for phase := range 4 {
				writeBeaconMismatch(db.field7[phase][:])
			}
		} else {
			// Phases 1 and 4: assigned alt → SP2
			if sp2Set && !altSet {
				for p := range 4 {
					writeSP2(db.field7[p][:])
				}
			} else {
				// Just alt or both are set; alt is in phases 1 and 4 in both cases.
				writeAssignedAlt(db.field7[0][:])
				writeAssignedAlt(db.field7[3][:])
				// SP2 in phases 2 and 3 if set; otherwise it's all alt
				if sp2Set {
					writeSP2(db.field7[1][:])
					writeSP2(db.field7[2][:])
				} else {
					writeAssignedAlt(db.field7[1][:])
					writeAssignedAlt(db.field7[2][:])
				}
			}
		}
	} else {
		// Unguarded rules apply to all phases.
		// When both assigned alt and beacon mismatch exist, timeshare
		// them: odd phases show assigned alt, even phases show mismatch.
		if beaconMismatch && altSet {
			writeAssignedAlt(db.field7[0][:])
			writeBeaconMismatch(db.field7[1][:])
			writeAssignedAlt(db.field7[2][:])
			writeBeaconMismatch(db.field7[3][:])
		} else if beaconMismatch {
			for phase := range 4 {
				writeBeaconMismatch(db.field7[phase][:])
			}
		} else {
			for phase := range 4 {
				writeAssignedAlt(db.field7[phase][:])
			}
		}
	}
}
