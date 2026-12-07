// stars/cursor.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"image"
	"image/color"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
)

func (sp *Scope) drawMouseCursor(ctx *scope.Context, mouseOverDCB bool) {
	if mouseOverDCB {
		// scope/scope.go already called ClearCursorOverride this frame, so
		// the OS will draw imgui's standard arrow.
		return
	}
	ps := sp.currentPrefs()
	if sp.hideMouseCursor { // auto home
		if ctx.Mouse != nil && ctx.Mouse.Pos != ps.CursorHome {
			sp.hideMouseCursor = false // it moved
		}
		if sp.hideMouseCursor {
			imgui.SetMouseCursor(imgui.MouseCursorNone)
			return
		}
	}
	if sp.activeSpinner != nil || sp.commandMode == CommandModePlaceCenter {
		// These both enter the platform's mouseDeltaMode (see
		// drawDCBMouseDeltaButton and drawDCBSpinner), which hides the OS
		// cursor for us. Just leave the override clear.
		return
	}

	// STARS Operators Manual 4-74: FDB brightness is used for the cursor
	fg := ps.Brightness.FullDatablocks.ScaleRGB(sp.Colors.Cursor)
	bg := ps.Brightness.BackgroundContrast.ScaleRGB(sp.Colors.Background)
	if c := sp.crossCursor(ctx.Platform, ps.CharSize.Datablocks, fg, bg); c != nil {
		c.SetOverride()
	}
}

// crossCursor returns the OS cursor for the "+" at the given size, building
// it on first use. The cache is invalidated when fg or bg change.
func (sp *Scope) crossCursor(p platform.Platform, sizeIdx int, fg, bg renderer.RGB) platform.Cursor {
	if fg != sp.crossFg || bg != sp.crossBg {
		for i, c := range sp.crossCursors {
			if c != nil {
				c.Destroy()
			}
			sp.crossCursors[i] = nil
		}
		sp.crossFg, sp.crossBg = fg, bg
	}
	sizeIdx = min(4, sizeIdx)
	if sp.crossCursors[sizeIdx] == nil {
		img, hot := rasterizeStarsCross(sizeIdx, fg, bg)
		c, err := p.CreateCursorFromImage(img, hot[0], hot[1])
		if err != nil {
			return nil
		}
		sp.crossCursors[sizeIdx] = c
	}
	return sp.crossCursors[sizeIdx]
}

// rasterizeStarsCross composites the "+" foreground glyph over its wider
// mask outline. Returns the image and the hotspot (the center of the cross).
// sizeIdx is the user's CharSize.Datablocks value; valid range is [0,4].
func rasterizeStarsCross(sizeIdx int, fg, bg renderer.RGB) (*image.RGBA, [2]int) {
	gi := 2 * min(4, sizeIdx)
	fgG := starsCursors.Glyphs[gi]
	bgG := starsCursors.Glyphs[gi+1] // mask: larger, sets the image size
	W, H := bgG.Bounds[0], bgG.Bounds[1]
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	bgG.Rasterize(img, 0, 0, rgbToRGBA(bg))
	dx := (W - fgG.Bounds[0]) / 2
	dy := (H - fgG.Bounds[1]) / 2
	fgG.Rasterize(img, dx, dy, rgbToRGBA(fg))
	return img, [2]int{W / 2, H / 2}
}

func rgbToRGBA(c renderer.RGB) color.RGBA {
	clamp := func(v float32) uint8 {
		return uint8(math.Clamp(v*255+0.5, 0, 255))
	}
	return color.RGBA{R: clamp(c.R), G: clamp(c.G), B: clamp(c.B), A: 255}
}
