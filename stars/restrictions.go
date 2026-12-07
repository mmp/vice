// stars/restrictions.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"fmt"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/util"
)

var restrictionAreaStipple [32]uint32 = [32]uint32{
	0b10001000100010001000100010001000,
	0,
	0b00100010001000100010001000100010,
	0,
	0b10001000100010001000100010001000,
	0,
	0b00100010001000100010001000100010,
	0,
	0b10001000100010001000100010001000,
	0,
	0b00100010001000100010001000100010,
	0,
	0b10001000100010001000100010001000,
	0,
	0b00100010001000100010001000100010,
	0,
	0b10001000100010001000100010001000,
	0,
	0b00100010001000100010001000100010,
	0,
	0b10001000100010001000100010001000,
	0,
	0b00100010001000100010001000100010,
	0,
	0b10001000100010001000100010001000,
	0,
	0b00100010001000100010001000100010,
	0,
	0b10001000100010001000100010001000,
	0,
	0b00100010001000100010001000100010,
	0,
}

var restrictionAreaHighDPIStipple [32]uint32 = [32]uint32{
	0b11000000110000001100000011000000,
	0b11000000110000001100000011000000,
	0,
	0,
	0b00001100000011000000110000001100,
	0b00001100000011000000110000001100,
	0,
	0,
	0b11000000110000001100000011000000,
	0b11000000110000001100000011000000,
	0,
	0,
	0b00001100000011000000110000001100,
	0b00001100000011000000110000001100,
	0,
	0,
	0b11000000110000001100000011000000,
	0b11000000110000001100000011000000,
	0,
	0,
	0b00001100000011000000110000001100,
	0b00001100000011000000110000001100,
	0,
	0,
	0b11000000110000001100000011000000,
	0b11000000110000001100000011000000,
	0,
	0,
	0b00001100000011000000110000001100,
	0b00001100000011000000110000001100,
	0,
	0,
}

func (sp *Scope) drawWIPRestrictionArea(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	ra := sp.wipRestrictionArea
	if ra == nil {
		return
	}
	ld := renderer.GetLinesDrawBuilder()
	defer renderer.ReturnLinesDrawBuilder(ld)
	var trid *renderer.TrianglesDrawBuilder

	if ra.CircleRadius > 0 {
		if ra.Shaded {
			trid = renderer.GetTrianglesDrawBuilder()
			defer renderer.ReturnTrianglesDrawBuilder(trid)
			trid.AddLatLongCircle(ra.CircleCenter.Point2LL, ctx.NmPerLongitude, ra.CircleRadius, 90)
		}
		ld.AddLatLongCircle(ra.CircleCenter.Point2LL, ctx.NmPerLongitude, ra.CircleRadius, 90)
	} else if len(ra.Vertices) > 0 && len(ra.Vertices[0]) > 0 {
		verts := sp.wipRestrictionArea.Vertices[0]
		for i := range len(verts) - 1 {
			ld.AddLine(verts[i], verts[i+1])
		}

		if ctx.Mouse != nil {
			sp.wipRestrictionAreaMouseMoved = sp.wipRestrictionAreaMouseMoved ||
				(ctx.Mouse.Pos != sp.wipRestrictionAreaMousePos)
			// Only draw the line to the mouse cursor if it has moved since we started entering
			if sp.wipRestrictionAreaMouseMoved && sp.previewAreaInput == "" {
				pm := transforms.LatLongFromWindowP(ctx.Mouse.Pos)
				ld.AddLine(verts[len(verts)-1], pm)
			}
		}
	}

	transforms.LoadLatLongViewingMatrices(cb)
	cb.LineWidth(1, ctx.DPIScale)
	ps := sp.currentPrefs()
	color := ps.Brightness.VideoGroupB.ScaleRGB(sp.Colors.MapB[0])
	cb.SetRGB(color)

	ld.GenerateCommands(cb)
	if trid != nil {
		cb.EnablePolygonStipple()
		trid.GenerateCommands(cb)
		cb.DisablePolygonStipple()
	}
}

func (sp *Scope) getRestrictionArea(ctx *scope.Context, idx int, userOnly bool) (av.RestrictionArea, bool) {
	if userOnly && idx > av.MaxRestrictionAreas {
		return av.RestrictionArea{}, false
	}
	ra, ok := ctx.Client.State.RestrictionAreas[idx]
	return ra, ok
}

func (sp *Scope) drawRestrictionAreas(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	sp.drawWIPRestrictionArea(ctx, transforms, cb)

	ps := sp.currentPrefs()
	draw := make(map[int]av.RestrictionArea)
	for idx, s := range ps.RestrictionAreaSettings {
		if !s.Visible {
			continue
		}
		if ra, ok := ctx.Client.State.RestrictionAreas[idx]; ok {
			draw[idx] = ra
		}
	}

	if len(draw) == 0 {
		return
	}

	transforms.LoadLatLongViewingMatrices(cb)
	cb.LineWidth(1, ctx.DPIScale)

	// Draw the geometric bits before the text
	ld := renderer.GetLinesDrawBuilder()
	defer renderer.ReturnLinesDrawBuilder(ld)
	trid := renderer.GetTrianglesDrawBuilder()
	defer renderer.ReturnTrianglesDrawBuilder(trid)

	if ctx.DPIScale > 1.5 {
		cb.PolygonStipple(restrictionAreaHighDPIStipple)
	} else {
		cb.PolygonStipple(restrictionAreaStipple)
	}

	for _, ra := range util.SortedMap(draw) {
		ld.Reset()
		trid.Reset()

		cidx := math.Clamp(ra.Color-1, 0, len(sp.Colors.RestrictionAreaGeom)-1) // 1-based indexing
		color := ps.Brightness.VideoGroupB.ScaleRGB(sp.Colors.RestrictionAreaGeom[cidx])
		cb.SetRGB(color)

		if ra.CircleRadius > 0 {
			if ra.Shaded {
				trid.AddLatLongCircle(ra.CircleCenter.Point2LL, ctx.NmPerLongitude, ra.CircleRadius, 90)
			}
			ld.AddLatLongCircle(ra.CircleCenter.Point2LL, ctx.NmPerLongitude, ra.CircleRadius, 90)
		} else {
			for _, loop := range ra.Vertices {
				if nv := len(loop); nv > 0 {
					for i := range nv - 1 {
						ld.AddLine(loop[i], loop[i+1])
					}
					if ra.Closed {
						ld.AddLine(loop[nv-1], loop[0])
					}
				}
			}
			if ra.Shaded {
				for _, tri := range ra.Tris {
					trid.AddTriangle(tri[0], tri[1], tri[2])
				}
			}
		}
		if ra.Shaded {
			cb.EnablePolygonStipple()
			trid.GenerateCommands(cb)
			cb.DisablePolygonStipple()
		}
		ld.GenerateCommands(cb)
	}

	// Draw text
	td := renderer.GetTextDrawBuilder()
	defer renderer.ReturnTextDrawBuilder(td)
	font := sp.systemFont(ctx, ps.CharSize.Lists)
	halfSeconds := time.Now().UnixMilli() / 500
	blinkDim := halfSeconds&1 == 0
	color := ps.Brightness.VideoGroupB.ScaleRGB(sp.Colors.RestrictionAreaText)

	for idx, ra := range util.SortedMap(draw) {
		var text string
		if !ra.HideId {
			text = fmt.Sprintf("[%d]", idx)
		}

		settings := ps.RestrictionAreaSettings[idx]
		if ra.Text[0] != "" && !settings.HideText {
			indent := len(text)
			text += strings.ToUpper(ra.Text[0])
			if ra.Text[1] != "" {
				text += "\n"
				if indent > 0 {
					text += fmt.Sprintf("%*c", indent, ' ')
				}
				text += strings.ToUpper(ra.Text[1])
			}
		}

		p := transforms.WindowFromLatLongP(ra.TextPosition.Point2LL)
		blinking := settings.ForceBlinkingText || (ra.BlinkingText && !settings.StopBlinkingText)
		if blinking && blinkDim {
			td.AddTextCentered(text, p, renderer.TextStyle{Font: font, Color: color.Scale(0.5)})
		} else {
			td.AddTextCentered(text, p, renderer.TextStyle{Font: font, Color: color})
		}
	}
	transforms.LoadWindowViewingMatrices(cb)
	td.GenerateCommands(cb)
}
