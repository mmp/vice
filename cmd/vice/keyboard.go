// cmd/vice/keyboard.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	_ "embed"
	"strings"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/util"
	"github.com/pkg/browser"
)

var keyboardWindowVisible bool
var selectedCommandTypes string

func uiToggleShowKeyboardWindow() {
	keyboardWindowVisible = !keyboardWindowVisible
}

var primaryAcCommands = [][3]string{
	{"*H_hdg", `"Fly heading _hdg_." If no heading is given, "fly present heading".`,
		"*H050*, *H*"},
	{"*HRWY*", `"Fly runway heading". For an aircraft that was cleared for an approach or went around,
or a departure within 3 miles of the end of its runway.`, "*HRWY*"},
	{"*D_fix", `"Proceed direct _fix_".`, "*DWAVEY*"},
	{"*LD_fix", `"Proceed left direct _fix_".`, "*LDHAYES*"},
	{"*RD_fix", `"Proceed right direct _fix_".`, "*RDHAYES*"},
	{"*C_alt", `"Climb and maintain _alt_".`, "*C170*"},
	{"*TC_alt", `"After reaching speed _kts_, climb and maintain _alt_", where _kts_ is a previously-assigned speed.`, "*TC170*"},
	{"*D_alt", `"Descend and maintain _alt_".`, "*D20*"},
	{"[*T*]*D_alt*/PD[_alt2*]", `"Descend at pilot's discretion, maintain _alt_" [promptly to _alt2_ first]. Also *C* and *A*.
With *T*, after reaching a previously-assigned speed.`, "*D60/PD*, *D240/PD280*, *TD60/PD*"},
	{"*TD_alt", `"Descend and maintain _alt_ after reaching _kts_ knots", where _kts_ is a previously-assigned
speed. (*TD* = 'then descend')`, "*TD20*"},
	{"*S_kts", `"Reduce/increase speed to _kts_."
If no speed is given, "cancel speed restrictions".`, "*S210*, *S*"},
	{"*TS_kts", `"After reaching _alt_, reduce/increase speed to _kts_", where _alt_ is a previously-assigned
altitude. (*TS* = 'then speed')`, "*TS210*"},
	{"*M_mach", `"Maintain mach _mach_." Given as two digits (e.g., 78 for mach 0.78). Append *+* for "or greater", *-* for "or less".`, "*M78*, *M78+*"},
	{"*E_appr", `"Expect the _appr_ approach."`, "*EI2L*"},
	{"*E*", `"Standby; re-issue expect for the assigned approach."`, "*E*"},
	{"*EVA[_rwy_]*", `"Expect visual approach [runway _rwy_]." No _rwy_ at untowered airports.`, "*EVA13L*, *EVA*"},
	{"*RWY_rwy*", `"Expect runway _rwy_."`, "*RWY30L*"},
	{"*C_appr", `"Cleared _appr_ approach."`, "*CI2L*"},
	{"*C*", `"Cleared for the approach that was previously assigned."`, "*C*"},
	{"*GOA*", `"Go around."`, "*GOA*"},
	{"*TO*", `"Contact tower"`, "*TO*"},
	{"*FC*", `"Contact _ctrl_ on _freq_, where _ctrl_ is the controller who has the track and _freq_ is their frequency."`, "*FC*"},
	{"*CT_tcp*", `"Contact the controller identified by TCP _tcp_."`, "*CT2J*"},
	{"*X*", "(Deletes the aircraft.)", "*X*"},
}

var secondaryAcCommands = [][3]string{
	{"*L_hdg", `"Turn left heading _hdg_."`, "*L130*"},
	{"*T_deg*L", `"Turn _deg_ degrees left."`, "*T10L*"},
	{"*R_hdg", `"Turn right heading _hdg_".`, "*R210*"},
	{"*T_deg*R", `"Turn _deg_ degrees right".`, "*T20R*"},
	{"*D_fix*/H_hdg", `"Depart _fix_ heading _hdg_".`, "*DLENDY/H180*"},
	{"*D_fix*/D_fix2", `"Depart _fix_ direct _fix2_".`, "*DLENDY/DWAVEY*"},
	{"*I_fix*/_radial*[O]", `"Intercept the _fix_ _radial_ radial", inbound unless *O* is appended for outbound.`,
		"*IRBV/065*, *ICAMRN/040O*"},
	{"*J_airway*", `"Join _airway_": fly the assigned heading until intercepting the route's stretch of the airway.`, "*JV1*, *JJ80*"},
	{"*RSID*/*RSTAR*", `"Resume the SID/STAR": fly the assigned heading until intercepting the procedure.`, "*RSTAR*"},
	{"*ERSID*/*ERSTAR*[/_fix]", `"Expect to resume the SID/STAR [at _fix_]."`, "*ERSTAR/CAMRN*"},
	{"*L_hdg*/D_fix", `"Turn left heading _hdg_, when able proceed direct _fix_." Also *H* and *R*, and *LD*/*RD* for the direct.`, "*L120/DWAVEY*"},
	{"*LV_alt*/_cmd", `"Leaving _alt_, ...": run _cmd_ on leaving _alt_: _cmd_ must be a heading/ direct, a speed, *FC* or *TO*. Also *RC* for "reaching".`,
		"*LV30/H010*, *LV100/S300*"},
	{"*RC_alt*/_cmd", `"Reaching _alt_, ...": run _cmd_ on reaching _alt_`,
		"*RC100/DWAVEY*"},
	{"*H_hdg*/J", `"Heading _hdg_ to join": a new heading for a join already given. Also *L_hdg*/J* and *R_hdg*/J*.`, "*H120/J*"},
	{"*H_fix*", `"Hold at _fix_ (published hold)".`, "*HJIMEE*"},
	{"*H_fix*/[opts]",
		`"Hold at _fix_ (controller-specified)." Options: *L*/*R* (turns), *xxNM*/*xxM* (legs), *Rxxx* (radial, req'd).`, "*HJIMEE/L/5NM/R090*"},
	{"*C_fix*/A_alt*/S_kts*/M_mach*",
		`"Cross _fix_ at _alt_ / _kts_ knots / mach." Any combination of *A*, *S*, and *M* may be specified.`, "*CCAMRN/A110+*"},
	{"*C_fix*/_dist__dir*/A_alt*/S_kts*/M_mach*",
		`"Cross _dist_ miles _dir_ of _fix_ at _alt_ / _kts_ knots / mach." _dir_ is N/S/E/W/NE/NW/SE/SW.`, "*CDETGY/5W/A30*"},
	{"*ED[_alt]*", `"Expedite descent", optionally through an altitude.`, "*ED*, *ED50*"},
	{"*EC[_alt]*", `"Expedite climb", optionally through an altitude.`, "*EC*, *EC50*"},
	{"*GRD*/*GRC*", `"Good rate" descent/climb. Faster than normal, not as fast as expedite.`, "*GRD*"},
	{"*GR_alt*", `"Good rate" through an altitude. Direction inferred.`, "*GR50*"},
	{"*SMIN*", `"Maintain slowest practical speed".`, "*SMIN*"},
	{"*SMAX*", `"Maintain maximum forward speed".`, "*SMAX*"},
	{"*SPRES*", `"Maintain present speed".`, "*SPRES*"},
	{"*SPUB*", `"Resume published speed": published speed restrictions apply again.`, "*SPUB*"},
	{"*S-_kts*/*S+_kts*", `"Reduce/increase speed _kts_ knots." Also *TS-_kts* after an altitude.`, "*S-20*, *S+10*"},
	{"*S_kts*+", `"Maintain _kts_ knots or greater" (speed floor).`, "*S180+*"},
	{"*S_kts*-", `"Do not exceed _kts_ knots" (speed ceiling).`, "*S180-*"},
	{"*S_kts*/U_spec", `"Maintain _kts_ knots until _spec_." _spec_ may be a fix name, *FAF*, a number (mile final), or a number followed by DME.`, "*S210/U5*, *S210/U5DME*, *S210/UROSLY*, *S170/UFAF*"},
	{"*S_kts*/U_fix*/_kts*[/U_fix*/_kts*]...", `Compound speed: multiple speed segments separated by fixes. Each may have +/-.`, "*S250+/UFIX1/210-/UFIX2/180+*"},
	{"*TM_mach", `"After reaching _alt_, maintain mach _mach_", where _alt_ is a previously-assigned altitude.`, "*TM78*"},
	{"*SS*", `"Say airspeed".`, "*SS*"},
	{"*SI*", `"Say indicated airspeed" (always responds with indicated airspeed, even above transition altitude).`, "*SI*"},
	{"*SM*", `"Say mach number" (only works above transition altitude).`, "*SM*"},
	{"*SA*", `"Say altitude".`, "*SA*"},
	{"*SH*", `"Say heading".`, "*SH*"},
	{"*SQ_code", `"Squawk _code_."`, "*SQ1200*"},
	{"*SQS", `"Squawk standby."`, "*SQS*"},
	{"*SQA", `"Squawk altitude."`, "*SQA*"},
	{"*SQON", `"Squawk on."`, "*SSON*"},
	{"*A_fix*/C[_appr]", `"At _fix_, cleared [_appr_] approach." (approach is optional)`, "*AROSLY/C*"},
	{"*A_fix*/I", `"At _fix_, intercept the localizer."`, "*AROSLY/I*"},
	{"*A_fix*/S_kts[+|-]", `"After _fix_, maintain _kts_ knots." Append *+* for "or greater", *-* for "or less".`, "*AROSLY/S230*, *ACAMRN/S210+*"},
	{"*A_fix*/C_alt", `"After _fix_, climb and maintain _alt_."`, "*AROSLY/C50*"},
	{"*A_fix*/D_alt", `"After _fix_, descend and maintain _alt_."`, "*AROSLY/D30*"},
	{"*A_fix*/TO*[/_freq*]/*A_fix*/FC*", `"Contact tower/the next controller at _fix_." *FAF* is the final approach fix.`, "*AROSLY/TO*, *AFAF/TO*"},
	{"*CAC*", `"Cancel approach clearance".`, "*CAC*"},
	{"*SAYAPP*", `"Say approach request."`, "*SAYAPP*"},
	{"*REPEST*", `"Report established": the pilot calls once established on the approach.`, "*REPEST*"},
	{"*CSI_appr", `"Cleared straight-in _appr_ approach."`, "*CSII6*"},
	{"*I*", `"Intercept the localizer."`, "*I*"},
	{"*CVA[_rwy_]*", `"Cleared visual approach [runway _rwy_]." No _rwy_ at untowered airports. Requires field in sight, visual request, or traffic in sight.`, "*CVA13L*, *CVA*"},
	{"*CDME_nm*/A_alt*", `"Cross _nm_ DME at _alt_" on a cleared visual approach. Append *+* for "or above", *-* for "or below". Combine with *S_spd* for a speed.`, "*CDME10/A30+*"},
	{"*AP/_oclock_/_miles_*", `"Airport, _oclock_ o'clock, _miles_ miles." Pilot responds with field in sight or looking.`, "*AP/12/5*"},
	{"*RP[/_oclock_/_miles_][/_id_]*", `"(Charted visual landmark) is at your _oclock_ o'clock, _miles_ miles, report in sight." _id_ is the landmark's identifier; *RP* alone asks if it is in sight.`, "*RP/3/3*, *RP/BRIDGE*"},
	{"*ID*", `"Ident."`, "*ID*"},
	{"*CVS*", `"Climb via the SID"`, "*CVS*"},
	{"*CVS/A_alt*", `"Climb via the SID, except maintain _alt_."`, "*CVS/A100*"},
	{"*DVS*", `"Descend via the STAR"`, "*DVS*"},
	{"*DVS/A_alt*", `"Descend via the STAR, except maintain _alt_."`, "*DVS/A120*"},
	{"*DVS/R_rwy*/*DVS/L_dir*", `"Descend via the STAR, runway _rwy_ transition" or "landing _dir_" (N/S/E/W).`, "*DVS/R22L*, *DVS/LS*"},
	{"*VISSEP*", `"Maintain visual separation".`, "*VISSEP*"},
	{"*RON*", `"Resume own navigation" (VFR)`, "*RON*"},
	{"*POC*", `"Proceed on course"`, "*POC*"},
	{"*VFR*", `"Maintain VFR" (VFR)`, "*VFR*"},
	{"*VFR/A_alt*[-]", `"Maintain VFR at _alt_", or with *-*, "at or below _alt_" (VFR)`, "*VFR/A45-*"},
	{"*VFR/A*", `"VFR, altitude your discretion" (VFR)`, "*VFR/A*"},
	{"*A_alt*", `"Maintain _alt_`, "*A120*"},
	{"*ATIS/_ltr*", `"Advise you have information _ltr_." If the pilot already reported the correct ATIS, no readback.`, "*ATIS/B*"},
	{"*RST*", `"Radar services terminated, squawk VFR, frequency change approved" (VFR)`, "*RST*"},
	{"*GA*", `"Go ahead" (VFR) - respond to abbreviated VFR request`, "*GA*"},
	{"*UP*", `"Are you with me?": a pilot waiting to call makes the call; others reply with their callsign.`, "*UP*"},
	{"*ROGER*", `The pilot replies "roger", as to "expect higher in five miles".`, "*ROGER*"},
	{"*SAC*", `"Say aircraft type."`, "*SAC*"},
	{"*CALLSIGN*", `The pilot says their callsign, as to "last aircraft, say callsign again".`, "*CALLSIGN*"},
	{"*P*", `Pauses/unpauses the sim`, "*P*"},
	{"*/_message*", `Displays a message to all controllers`, "*/DINNER TIME 2A CLOSED*"},
}

var starsCommands = [][2]string{
	{"@", `If the aircraft is an inbound handoff, accept the handoff.
If the aircraft has been handed off to another controller who has accepted
the handoff, transfer control to the other controller.`},
	{"*[F3] @", `Initiate track of an untracked aircraft.`},
	{"_id_ @", `Handoff aircraft to the controller identified by _id_.`},
	{". @", `Clear aircraft's scratchpad.`},
	{"*[F7]Y_scr_ @", `Set aircraft's scratchpad to _scr_ (3 character limit).`},
	{"+_alt_ @", `Set the temporary altitude in the aircraft's datablock to _alt_,
which must be 3 digits (e.g., *040*).`},
	{"_id_\\* @", `Point out the aircraft to the controller identified by _id_.`},
}

// draw the windows that shows the available keyboard commands
func uiDrawKeyboardWindow(c *client.ControlClient, config *Config, platform platform.Platform) {
	if !keyboardWindowVisible {
		return
	}

	imgui.SetNextWindowSizeConstraints(imgui.Vec2{300, 300}, imgui.Vec2{-1, float32(platform.WindowSize()[1]) * 19 / 20})
	applyPinWindowClass("Keyboard Command Reference", config, platform)
	imgui.BeginV("Keyboard Command Reference", &keyboardWindowVisible, imgui.WindowFlagsAlwaysAutoResize)
	drawPinButton("Keyboard Command Reference", config.UnpinnedWindows, platform)

	style := imgui.CurrentStyle()

	// Initial line with a link to the website
	imgui.Text("See the ")
	imgui.SameLineV(0, 0)
	imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{0.4, 0.6, 1, 1})
	imgui.Text("vice website")
	// Underline the link
	min, max := imgui.ItemRectMin(), imgui.ItemRectMax()
	color := imgui.CurrentStyle().Colors()[imgui.ColText]
	imgui.WindowDrawList().AddLine(imgui.Vec2{min.X, max.Y}, max, imgui.ColorU32Vec4(color))
	if imgui.IsItemHovered() && imgui.IsMouseClickedBool(imgui.MouseButton(0)) {
		browser.OpenURL("https://pharr.org/vice/")
	}
	imgui.PopStyleColor()
	imgui.SameLineV(0, 0)
	imgui.Text(" for full documentation of vice's keyboard commands.")

	imgui.Separator()

	fixedFont := gui.GetFont(gui.Fonts.RobotoMono, config.UIFontSize)
	italicFont := gui.GetFont(gui.Fonts.RobotoMonoItalic, config.UIFontSize)

	// Tighten up the line spacing
	spc := style.ItemSpacing()
	spc.Y -= 4
	imgui.PushStyleVarVec2(imgui.StyleVarItemSpacing, spc)

	// Handling of the three types of commands that may be drawn is fairly
	// hard-coded in the following; there are few enough of them that any
	// further abstraction doesn't seem worth the trouble.
	const ACControlPrimary = "Aircraft Control (Primary)"
	const ACControlSecondary = "Aircraft Control (Secondary)"
	const STARS = "STARS (Most frequently used)"

	if selectedCommandTypes == "" {
		selectedCommandTypes = ACControlPrimary
	}
	if imgui.BeginComboV("Command Group", selectedCommandTypes, imgui.ComboFlagsHeightLarge) {
		if imgui.SelectableBoolV(ACControlPrimary, selectedCommandTypes == ACControlPrimary, 0, imgui.Vec2{}) {
			selectedCommandTypes = ACControlPrimary
		}
		if imgui.SelectableBoolV(ACControlSecondary, selectedCommandTypes == ACControlSecondary, 0, imgui.Vec2{}) {
			selectedCommandTypes = ACControlSecondary
		}
		if imgui.SelectableBoolV(STARS, selectedCommandTypes == STARS, 0, imgui.Vec2{}) {
			selectedCommandTypes = STARS
		}
		imgui.EndCombo()
	}

	flags := imgui.TableFlagsBordersV | imgui.TableFlagsBordersOuterH | imgui.TableFlagsRowBg |
		imgui.TableFlagsSizingStretchProp
	if selectedCommandTypes == ACControlPrimary || selectedCommandTypes == ACControlSecondary {
		imgui.Text("\n")
		uiDrawMarkedupText(ui.font, fixedFont, italicFont, `
To issue a command to an aircraft, first type *;* to enter "TGT GEN" mode; *TG* will
appear in the preview area in the STARS window. Then enter one or more commands and click
on an aircraft to issue the commands to it. Alternatively, first enter the aircraft's
callsign with a space after it and then enter a command. Multiple commands may be given
separated by spaces.
`)
		imgui.Text("\n\n")
		uiDrawMarkedupText(ui.font, fixedFont, italicFont, `
Note that all altitudes should be specified in hundreds of feet and speed/altitude changes happen
simultaneously unless the *TC*, *TD*, or *TS* commands are used to specify the change to be done
after the first.`)
		imgui.Text("\n\n")

		if c != nil {
			var apprNames []string
			for _, rwy := range c.State.ArrivalRunways {
				ap := c.State.Airports[rwy.Airport]
				for name, appr := range util.SortedMap(ap.Approaches) {
					if appr.Runway == rwy.Runway.Base() {
						apprNames = append(apprNames, name+" ("+string(rwy.Airport)+")")
					}
				}
			}
			if len(apprNames) > 0 {
				uiDrawMarkedupText(ui.font, fixedFont, italicFont, `Active approaches: `+strings.Join(apprNames, ", "))
				imgui.Text("\n\n")
			}
		}

		if imgui.BeginTableV("control", 3, flags, imgui.Vec2{}, 0.) {
			imgui.TableSetupColumn("Command")
			imgui.TableSetupColumn("Instruction")
			imgui.TableSetupColumn("Example")
			imgui.TableHeadersRow()

			cmds := util.Select(selectedCommandTypes == ACControlPrimary, primaryAcCommands, secondaryAcCommands)
			for _, cmd := range cmds {
				imgui.TableNextRow()
				imgui.TableNextColumn()
				uiDrawMarkedupText(ui.font, fixedFont, italicFont, cmd[0])
				imgui.TableNextColumn()
				uiDrawMarkedupText(ui.font, fixedFont, italicFont, cmd[1])
				imgui.TableNextColumn()
				uiDrawMarkedupText(ui.font, fixedFont, italicFont, cmd[2])
			}
			imgui.EndTable()
		}
	} else {
		imgui.Text("\n")
		uiDrawMarkedupText(ui.font, fixedFont, italicFont, `
In the following, the mouse icon @ indicates clicking on the radar track of an aircraft on the scope.
Keyboard function keys are shown in brackets: *[F3]*.
The _id_s used to identify other controllers are 2-3 characters and are listed to the left of the
control positions in the controller list on the upper right side of the scope (unless moved).`)
		imgui.Text("\n\n")

		if imgui.BeginTableV("stars", 2, flags, imgui.Vec2{}, 0.) {
			imgui.TableSetupColumn("Command")
			imgui.TableSetupColumn("Description")
			imgui.TableHeadersRow()

			for _, cmd := range starsCommands {
				imgui.TableNextRow()
				imgui.TableNextColumn()
				uiDrawMarkedupText(ui.font, fixedFont, italicFont, cmd[0])
				imgui.TableNextColumn()
				uiDrawMarkedupText(ui.font, fixedFont, italicFont, cmd[1])
			}
			imgui.EndTable()
		}
	}

	imgui.PopStyleVar()

	imgui.End()
}

// uiDrawMarkedupText uses imgui to draw the given string, which may
// include some rudimentary markup:
//
// - @ -> draw a computer mouse icon
// - _ -> start/stop italic font
// - * -> start/stop fixed-width font
// - \ -> escape character: interpret the next character literally
//
// If italic text follows fixed-width font text (or vice versa), it is not
// necessary to denote the end of the old formatting. Thus, one may write
// "*D_alt" to have "D" fixed-width and "alt" in italics; it is not
// necessary to write "*D*_alt_".
func uiDrawMarkedupText(regularFont *gui.Font, fixedFont *gui.Font, italicFont *gui.Font, str string) {
	// regularFont is the default and starting point
	gui.PushFont(regularFont)

	// textWidth approximates the width of the given string in pixels; it
	// may slightly over-estimate the width, but that's fine since we use
	// it to decide when to wrap lines of text.
	textWidth := func(s string) float32 {
		s = strings.Trim(s, `_*\`) // remove markup characters
		gui.PushFont(fixedFont)
		sz := imgui.CalcTextSize(s)
		gui.PopFont()
		return sz.X
	}

	fixed, italic := false, false
	// Split the string into words. Note that this doesn't preserve extra
	// spacing from multiple spaces or respect embedded newlines.
	for word := range strings.FieldsSeq(str) {
		if textWidth(word) > imgui.ContentRegionAvail().X {
			// start a new line
			imgui.Text("\n")
		}

		// Rather than calling imgui.Text() for each word, we'll accumulate
		// text into s and then display it when needed (font change, new
		// line, etc..)
		var s string
		flush := func() {
			imgui.Text(s)
			imgui.SameLineV(0, 0) // prevent extra spacing after the text.
			s = ""
		}

		nextLiteral := false // should the next character be treated literally?
		for _, ch := range word {
			if nextLiteral {
				s += string(ch)
				nextLiteral = false
				continue
			}

			switch ch {
			case '@':
				s += gui.Icons.Mouse

			case '\\':
				nextLiteral = true

			case '*':
				flush() // font change
				if fixed {
					// end of fixed-width
					fixed = false
					gui.PopFont()
				} else {
					if italic {
						// end italic
						gui.PopFont()
					}
					fixed, italic = true, false
					gui.PushFont(fixedFont)
				}

			case '_':
				flush() // font change
				if italic {
					// end of italics
					italic = false
					gui.PopFont()
				} else {
					if fixed {
						// end of fixed-width
						gui.PopFont()
					}
					fixed, italic = false, true
					gui.PushFont(italicFont)
				}

			default:
				s += string(ch)
			}
		}
		s += " "
		flush()
	}

	if fixed || italic {
		gui.PopFont()
	}

	gui.PopFont() // regular font
}
