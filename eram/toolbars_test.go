// eram/toolbars_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"testing"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/util"
)

// The altitude limits panel is displayed beside the ALT LIM button that was
// clicked most recently, in the toolbar or torn off, never both.
func TestAltitudeLimitsPanel(t *testing.T) {
	ep, ctx := makeToolbarTestScope()
	altLim := toolbarButtonID(t, ep, altitudeLimitsButtonLabel(ep))
	ep.currentPrefs().TornOffButtons = map[string][2]float32{altLim: {100, 600}}
	ep.handleToolbarInput(ctx)

	open := func(inst *toolbarInstance) {
		pb := placedButton{button: ep.toolbarButtonByID(altLim), instance: inst}
		ep.toggleToolbarMenu(&pb)
		ep.handleToolbarInput(ctx)
	}
	open(&ep.toolbar.main)
	if len(ep.toolbar.layout.main.levels) != 2 || ep.toolbar.layout.main.levels[1].panel == nil {
		t.Fatal("the panel isn't displayed in the toolbar")
	}
	open(ep.toolbar.tornOff[0])
	if len(ep.openMenus(&ep.toolbar.main)) != 0 {
		t.Error("opening the torn-off button's panel left the toolbar's displayed")
	}
	if torn := ep.toolbar.layout.tornOff[0]; len(torn.levels) != 2 || torn.levels[1].panel == nil {
		t.Error("the panel isn't displayed beside the torn-off button")
	}
}

// [Enter] in the altitude limits sub-entry box locks a valid entry, brings
// the previous setting back when nothing was entered, and shows INVALID
// for anything else (3.14).
func TestAltitudeLimitsEnter(t *testing.T) {
	ep, ctx := makeToolbarTestScope()
	ps := ep.currentPrefs()
	enter := func(buf string) {
		ep.altLimits.field, ep.altLimits.buf = altitudeLimitsCombined, buf
		ctx.Keyboard.Pressed = map[imgui.Key]any{imgui.KeyEnter: nil}
		altitudeLimitsPanel{}.keyboard(ep, ctx)
	}
	check := func(entry string, field altitudeLimitsField, invalid bool) {
		t.Helper()
		if ep.altLimits.field != field || ep.altLimits.invalid != invalid ||
			ps.AltitudeLimits.Targets != [2]int{100, 230} || ps.AltitudeLimits.LDBs != [2]int{100, 230} {
			t.Errorf("%q: got field %v, invalid %v, limits %+v", entry, ep.altLimits.field, ep.altLimits.invalid,
				ps.AltitudeLimits)
		}
	}

	enter("100B230")
	check("100B230", altitudeLimitsNone, false)
	enter("")
	check("", altitudeLimitsNone, false)
	enter("230B100")
	check("230B100", altitudeLimitsCombined, true)
}

// The check lists are separate views (4.3.6, 4.3.7): displaying one
// leaves the other and its popup menu displayed, and hiding one closes its
// popup menu.
func TestCheckListsAreSeparateViews(t *testing.T) {
	ep, _ := makeToolbarTestScope()
	ps := ep.currentPrefs()
	click := func(text string) {
		t.Helper()
		if err := ep.toolbarButtonByID(toolbarButtonID(t, ep, text)).click(ep, toolbarClick{}); err != nil {
			t.Fatal(err)
		}
	}

	click("POS\nCHECK")
	click("EMERG\nCHECK")
	if !ps.PosCheck.Visible || !ps.EmergCheck.Visible {
		t.Errorf("after EMERG CHECK: POS CHECK displayed %v, EMERG CHECK displayed %v; want both",
			ps.PosCheck.Visible, ps.EmergCheck.Visible)
	}
	click("POS\nCHECK")
	if ps.PosCheck.Visible || !ps.EmergCheck.Visible {
		t.Errorf("after POS CHECK again: POS CHECK displayed %v, EMERG CHECK displayed %v; want only EMERG CHECK",
			ps.PosCheck.Visible, ps.EmergCheck.Visible)
	}
}

// MASTER TOOLBAR hides and shows the main toolbar.
func TestMasterToolbarButton(t *testing.T) {
	ep, ctx := makeToolbarTestScope()
	button := ep.toolbarButtonByID(toolbarButtonID(t, ep, "MASTER\nTOOLBAR"))
	for _, displayed := range []bool{false, true} {
		if err := button.click(ep, toolbarClick{}); err != nil {
			t.Fatal(err)
		}
		ep.handleToolbarInput(ctx)
		if (ep.toolbar.layout.main != nil) != displayed {
			t.Errorf("main toolbar displayed: %v, want %v", ep.toolbar.layout.main != nil, displayed)
		}
	}
}

// MASTER RAISE puts the main toolbar over the torn-off buttons and the
// views, and reads MASTER LOWER while it does; lowered, the toolbar is
// under both.
func TestMasterRaise(t *testing.T) {
	ep, ctx := makeToolbarTestScope()
	ps := ep.currentPrefs()
	ep.handleToolbarInput(ctx)
	bright := placedButtonFace(t, ep, ep.toolbar.layout.main, "BRIGHT")
	// FONT torn off and dropped exactly over BRIGHT.
	ps.TornOffButtons = map[string][2]float32{toolbarButtonID(t, ep, "FONT"): {bright.P0[0] - toolbarTabWidth - toolbarTabGap, bright.P1[1]}}
	raise := ep.toolbarButtonByID(toolbarButtonID(t, ep, "MASTER\nRAISE"))
	over := bright.Center()

	ep.handleToolbarInput(ctx)
	if hit := ep.toolbarHitAt(over); hit.button == nil || hit.button.button.text(ep) != "FONT" {
		t.Errorf("lowered: the torn-off FONT isn't over BRIGHT: %+v", hit)
	}
	ps.TornOffButtons = nil
	ep.viewExtents = []math.Extent2D{{P0: bright.P0, P1: bright.P1}}
	ep.handleToolbarInput(ctx)
	if hit := ep.toolbarHitAt(over); hit.button != nil {
		t.Errorf("lowered: a view over BRIGHT doesn't cover it: %+v", hit)
	}

	if err := raise.click(ep, toolbarClick{}); err != nil {
		t.Fatal(err)
	}
	if text := raise.text(ep); text != "MASTER\nLOWER" {
		t.Errorf("raised button reads %q", text)
	}
	ps.TornOffButtons = map[string][2]float32{toolbarButtonID(t, ep, "FONT"): {bright.P0[0] - toolbarTabWidth - toolbarTabGap, bright.P1[1]}}
	ep.viewExtents = []math.Extent2D{{P0: bright.P0, P1: bright.P1}}
	ep.handleToolbarInput(ctx)
	if hit := ep.toolbarHitAt(over); hit.button == nil || hit.button.button.text(ep) != "BRIGHT" {
		t.Errorf("raised: BRIGHT isn't over the torn-off FONT and the view: %+v", hit)
	}
}

// The LINE 4 brightness keeps its sign at zero (figure 3-17).
func TestLine4BrightnessLabel(t *testing.T) {
	ep, _ := makeToolbarTestScope()
	ep.currentPrefs().Brightness.Line4 = 0
	toolbarButtonID(t, ep, "LINE 4\n-0")
	ep.currentPrefs().Brightness.Line4 = 6
	toolbarButtonID(t, ep, "LINE 4\n-6")
}

// PREFSET shows the initials of the controller signed in (3.16).
func TestPrefsetInitials(t *testing.T) {
	ep, _ := makeToolbarTestScope()
	ep.initials = "PC"
	toolbarButtonID(t, ep, "PREFSET\nPC")
}

// lockingPlatform records the extent the cursor is locked in.
type lockingPlatform struct {
	platform.Platform
	locked *math.Extent2D
}

func (p lockingPlatform) StartCaptureMouse(e math.Extent2D) { *p.locked = e }
func (p lockingPlatform) EndCaptureMouse()                  { *p.locked = math.Extent2D{} }

// A press on CODE keeps its override in effect, with the cursor locked on
// the button, until the press is released, another trackball button is
// pressed, or the Clear key is pressed (5.1.5.5).
func TestHoldButton(t *testing.T) {
	ep, ctx := makeToolbarTestScope()
	var locked math.Extent2D
	ctx.Platform = lockingPlatform{locked: &locked}
	ep.setOpenMenus(&ep.toolbar.main, []string{toolbarButtonID(t, ep, "DB\nFIELDS")})
	ep.handleToolbarInput(ctx)
	code := placedButtonFace(t, ep, ep.toolbar.layout.main, "CODE")

	press := func(p [2]float32, button imgui.MouseButton) {
		ctx.Mouse = &platform.MouseState{Pos: p}
		ctx.Mouse.Clicked[button] = true
		ep.handleToolbarInput(ctx)
	}
	hold := func(p [2]float32) {
		ctx.Mouse = &platform.MouseState{Pos: p}
		ep.handleToolbarInput(ctx)
	}
	check := func(when string, held bool) {
		t.Helper()
		if ep.dbOverrideHeld(overrideCode) != held || locked.IsEmpty() == held {
			t.Errorf("%s: override held %v with the cursor locked in %v, want held %v",
				when, ep.dbOverrideHeld(overrideCode), locked, held)
		}
	}

	press(code.Center(), platform.MouseButtonPrimary)
	check("pressed", true)
	if h := ctx.DrawExtent.Height(); locked.P0[0] != code.P0[0] || locked.P0[1] != h-code.P1[1] {
		t.Errorf("cursor locked in %v, want CODE's face %v in window coordinates", locked, code)
	}
	hold([2]float32{800, 400})
	check("held off the button", true)
	if ep.dbOverrideHeld(overrideSpeed) || ep.dbOverrideHeld(overrideVRI) {
		t.Error("holding CODE holds another override")
	}
	ctx.Mouse = &platform.MouseState{Pos: code.Center()}
	ctx.Mouse.Released[platform.MouseButtonPrimary] = true
	ep.handleToolbarInput(ctx)
	check("released", false)

	press(code.Center(), platform.MouseButtonTertiary)
	check("pressed with TBE", true)
	press(code.Center(), platform.MouseButtonPrimary)
	check("TBP pressed too", false)

	press(code.Center(), platform.MouseButtonPrimary)
	if !ep.cancelToolbarGesture(ctx) {
		t.Error("Clear didn't report the override")
	}
	check("Clear pressed", false)
}

// STATUS and OUTAGE end the master toolbar's second row: STATUS shows the
// channel's mode and OUTAGE the user's sector, each displays and
// suppresses its view, and each is moved rather than torn off (2.5.1,
// 4.3.4, 4.3.5).
func TestStatusAndOutageButtons(t *testing.T) {
	ep, ctx := makeToolbarTestScope()
	ep.position = "15"
	ps := ep.currentPrefs()
	ep.handleToolbarInput(ctx)
	row := labelFirstLines(ep, util.FilterSlice(ep.toolbar.layout.main.levels[0].buttons,
		func(pb placedButton) bool { return pb.face.P1[1] < ep.mainToolbarOrigin()[1] }))
	if n := len(row); n < 2 || row[n-2] != "STATUS" || row[n-1] != "OUTAGE" {
		t.Errorf("second row %v, want it to end with STATUS and OUTAGE", row)
	}
	for _, c := range []struct {
		text    string
		visible *bool
	}{{"STATUS\nACTIVE", &ps.StatusView.Visible}, {"OUTAGE\n15", &ps.OutageView.Visible}} {
		b := ep.toolbarButtonByID(toolbarButtonID(t, ep, c.text))
		if !b.moveOnly {
			t.Errorf("%q can be torn off", c.text)
		}
		for _, want := range []bool{true, false} {
			if err := b.click(ep, toolbarClick{}); err != nil || *c.visible != want {
				t.Errorf("%q: view displayed %v, want %v", c.text, *c.visible, want)
			}
		}
	}
}
