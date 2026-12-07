// gui/briefmap.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package gui

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/AllenDang/cimgui-go/imgui"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/brief"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/videomaps"
)

// findVideoMapsFromLibrary extracts the requested video maps by name from a library.
// The returned slice carries VideoMap by value; the struct's heavy payload
// (Lines/Symbols/Labels) is slice-backed and shared with the library, so the copy is cheap.
func findVideoMapsFromLibrary(library *videomaps.Library, mapNames []string) ([]videomaps.STARSMap, []error) {
	if library == nil {
		return nil, nil
	}

	videoMaps := make([]videomaps.STARSMap, 0, len(mapNames))
	var errs []error
	for _, mapName := range mapNames {
		if m, ok := library.Maps[mapName]; ok {
			videoMaps = append(videoMaps, m)
		} else {
			errs = append(errs, fmt.Errorf("%s: video map not found in library", mapName))
		}
	}
	return videoMaps, errs
}

// videoMapCache holds cached video map libraries to avoid reloading on every frame.
type videoMapCache struct {
	libraries map[string]*videomaps.Library // file path -> loaded library
	errors    map[string]error              // file path -> load error
}

// newVideoMapCache creates a new empty video map cache.
func newVideoMapCache() *videoMapCache {
	return &videoMapCache{
		libraries: make(map[string]*videomaps.Library),
		errors:    make(map[string]error),
	}
}

// loadVideoMapLibrary memoizes ControlClient.LoadVideoMapLibrary so a brief
// only does the local-load / RPC dance once per file per session. Returns a
// nil library (without error) if the brief block has no file or no map names.
func loadVideoMapLibrary(briefMap *brief.VideoMapBlock, cache *videoMapCache,
	controlClient *client.ControlClient) (*videomaps.Library, error) {
	if briefMap.File == "" || len(briefMap.Maps) == 0 {
		return nil, nil
	}

	if lib, ok := cache.libraries[briefMap.File]; ok {
		return lib, nil
	}
	if err, ok := cache.errors[briefMap.File]; ok {
		return nil, err
	}

	lib, err := controlClient.LoadVideoMapLibrary(briefMap.File)
	if err != nil {
		cache.errors[briefMap.File] = err
		return nil, err
	}
	cache.libraries[briefMap.File] = lib
	return lib, nil
}

// formatAltitudeRange formats a floor/ceiling pair as "low-high" in hundreds of feet, matching the
// convention used for ControllerAirspaceVolume.Label.
func formatAltitudeRange(low, high int) string {
	if low == high {
		return fmt.Sprintf("%d", low/100)
	}
	return fmt.Sprintf("%d-%d", low/100, high/100)
}

// resolveAirspaceTCPs returns the TCPs an airspace annotation should draw.  An explicit list in the
// annotation is used as-is; otherwise the user's consolidated positions are returned.
func resolveAirspaceTCPs(ann brief.MapAnnotation, state *client.SimState) []sim.ControlPosition {
	if len(ann.AirspaceTCPs) > 0 {
		tcps := make([]sim.ControlPosition, len(ann.AirspaceTCPs))
		for i, t := range ann.AirspaceTCPs {
			tcps[i] = sim.ControlPosition(t)
		}
		return tcps
	}
	return state.GetPositionsForTCW(state.UserTCW)
}

// collectMapAirspaceTCPs returns the sorted union of TCPs across all
// AnnotationAirspace entries in briefMap. Used to drive the per-map
// "which TCPs to show" checkbox row.
func collectMapAirspaceTCPs(briefMap *brief.VideoMapBlock, state *client.SimState) []string {
	seen := make(map[string]struct{})
	for _, ann := range briefMap.Annotations {
		if ann.Type != brief.AnnotationAirspace {
			continue
		}
		for _, tcp := range resolveAirspaceTCPs(ann, state) {
			seen[string(tcp)] = struct{}{}
		}
	}
	return util.SortedMapKeys(seen)
}

// briefMapProjection captures the lat/lon → canvas mapping for a brief video map. lat/lon points
// project to nm offsets from `center`, then are rotated by -magVar so magnetic north points up.
// `bounds` is the visible region expressed in those rotated-nm coordinates; storing bounds in the
// rotated frame (rather than as a lat/lon bbox) keeps the canvas tight to the actual content even
// when the content's principal axis is diagonal.
type briefMapProjection struct {
	center   math.Point2LL
	nmPerLon float32
	// sin/cos of magVar (cached so equal-comparison still works on the
	// struct and we don't recompute per call).
	sinMagVar, cosMagVar float32
	bounds               math.Extent2D // in rotated-nm coordinates
}

func (p briefMapProjection) latLonToRotNm(ll math.Point2LL) (float32, float32) {
	dx := (ll[0] - p.center[0]) * p.nmPerLon
	dy := (ll[1] - p.center[1]) * math.NMPerLatitude
	return p.cosMagVar*dx + p.sinMagVar*dy, p.cosMagVar*dy - p.sinMagVar*dx
}

func (p briefMapProjection) rotNmToLatLon(rotX, rotY float32) math.Point2LL {
	dx := p.cosMagVar*rotX - p.sinMagVar*rotY
	dy := p.cosMagVar*rotY + p.sinMagVar*rotX
	return math.Point2LL{p.center[0] + dx/p.nmPerLon, p.center[1] + dy/math.NMPerLatitude}
}

// calculateMapProjection builds the lat/lon → canvas projection for a
// brief video map. If briefMap.Extent is set, the projection spans that
// explicit lat/lon rectangle (rotated bounding box). Otherwise the
// projection is fit to the content (annotations + airspace, falling back
// to video map lines), padded, and aspect-capped.
func calculateMapProjection(briefMap *brief.VideoMapBlock, videoMaps []videomaps.STARSMap, state *client.SimState) (briefMapProjection, error) {
	useExplicitExtent := briefMap.Extent != [2]math.Point2LL{}

	center := state.GetInitialCenter()
	proj := briefMapProjection{
		center:    center,
		nmPerLon:  math.NMPerLongitudeAt(center),
		sinMagVar: math.Sin(math.Radians(state.MagneticVariation)),
		cosMagVar: math.Cos(math.Radians(state.MagneticVariation)),
	}

	// Build the rotated-nm bbox of all content in a single pass. Tight: no
	// wasted space from the axis-aligned-lat/lon-bbox-of-rotated-rectangle
	// effect.
	rotBounds := math.EmptyExtent2D()
	sawContent := false
	extend := func(ll math.Point2LL) {
		rotX, rotY := proj.latLonToRotNm(ll)
		rotBounds = math.Union(rotBounds, [2]float32{rotX, rotY})
		sawContent = true
	}

	if useExplicitExtent {
		e := math.Extent2DFromP2LLs([]math.Point2LL{briefMap.Extent[0], briefMap.Extent[1]})
		extend(math.Point2LL{e.P0[0], e.P0[1]})
		extend(math.Point2LL{e.P1[0], e.P0[1]})
		extend(math.Point2LL{e.P0[0], e.P1[1]})
		extend(math.Point2LL{e.P1[0], e.P1[1]})
	} else {
		sawAnnotation := false
		for _, ann := range briefMap.Annotations {
			for _, v := range ann.Vertices {
				extend(v.Point)
				sawAnnotation = true
			}
			if ann.Type == brief.AnnotationAirspace {
				for _, tcp := range resolveAirspaceTCPs(ann, state) {
					for _, vols := range state.Airspace[tcp] {
						for _, vol := range vols {
							for _, pts := range vol.Boundaries {
								for _, p := range pts {
									extend(p.Point2LL)
									sawAnnotation = true
								}
							}
						}
					}
				}
			}
		}
		if !sawAnnotation {
			for _, vm := range videoMaps {
				b := vm.Bounds()
				extend(math.Point2LL{b.P0[0], b.P0[1]})
				extend(math.Point2LL{b.P1[0], b.P0[1]})
				extend(math.Point2LL{b.P0[0], b.P1[1]})
				extend(math.Point2LL{b.P1[0], b.P1[1]})
			}
		}
	}

	if !sawContent {
		return briefMapProjection{}, fmt.Errorf("invalid map bounds")
	}

	if !useExplicitExtent {
		// Enforce a minimum extent so a single fix:/point: annotation (which
		// produces a zero-area bbox) still renders with sensible margin
		// instead of failing the bounds check below.
		if w := rotBounds.Width(); w < minMapExtentNm {
			d := (minMapExtentNm - w) / 2
			rotBounds.P0[0] -= d
			rotBounds.P1[0] += d
		}
		if h := rotBounds.Height(); h < minMapExtentNm {
			d := (minMapExtentNm - h) / 2
			rotBounds.P0[1] -= d
			rotBounds.P1[1] += d
		}

		// Padding (10% per side) and an aspect-ratio cap so highly
		// elongated content doesn't produce an absurdly tall or wide pane.
		padX := rotBounds.Width() * mapPaddingFactor
		padY := rotBounds.Height() * mapPaddingFactor
		rotBounds.P0[0] -= padX
		rotBounds.P1[0] += padX
		rotBounds.P0[1] -= padY
		rotBounds.P1[1] += padY

		w, h := rotBounds.Width(), rotBounds.Height()
		if w > 0 && h > 0 {
			if w*maxMapAspectRatio < h {
				d := (h/maxMapAspectRatio - w) / 2
				rotBounds.P0[0] -= d
				rotBounds.P1[0] += d
			} else if h*maxMapAspectRatio < w {
				d := (w/maxMapAspectRatio - h) / 2
				rotBounds.P0[1] -= d
				rotBounds.P1[1] += d
			}
		}
	}

	if rotBounds.Width() <= 0 || rotBounds.Height() <= 0 {
		return briefMapProjection{}, fmt.Errorf("invalid map bounds")
	}

	proj.bounds = rotBounds
	return proj, nil
}

// vertexAnnotationText returns the formatted "↑ N" or "↓ N" altitude label
// for a waypoint annotation, or "" if it carries no altitude. The line/arrow
// draw path and expandBoundsForLabels both call this so the displayed text
// (and therefore the measured width) can't drift between measure and draw.
func vertexAnnotationText(ann *brief.WaypointAnnotation) string {
	if ann == nil {
		return ""
	}
	if ann.ClimbAltitude > 0 {
		return fmt.Sprintf("%s %d", Icons.ArrowUp, ann.ClimbAltitude)
	}
	if ann.DescentAltitude > 0 {
		return fmt.Sprintf("%s %d", Icons.ArrowDown, ann.DescentAltitude)
	}
	return ""
}

// labelTopLeftAndSize returns ann's label top-left pixel position (under the
// supplied lat/lon → pixel transform) and its (maxLineWidth, totalHeight)
// pixel extent. Returns false if ann has no label or no usable anchor.
// drawAnnotatedMap and expandBoundsForLabels both call this so positions
// stay in sync between the measure pass and the draw pass.
func labelTopLeftAndSize(ann brief.MapAnnotation, latLonToScreen func(math.Point2LL) imgui.Vec2) (imgui.Vec2, imgui.Vec2, bool) {
	if len(ann.Label) == 0 {
		return imgui.Vec2{}, imgui.Vec2{}, false
	}
	w := util.ReduceMax(slices.Values(ann.Label), 0, func(line string) float32 { return imgui.CalcTextSize(line).X })
	size := imgui.Vec2{X: w, Y: float32(len(ann.Label)) * imgui.TextLineHeight()}

	switch ann.Type {
	case brief.AnnotationPoint:
		if len(ann.Vertices) == 0 {
			return imgui.Vec2{}, size, false
		}
		c := latLonToScreen(ann.Vertices[0].Point)
		return imgui.Vec2{X: c.X - size.X/2, Y: c.Y - size.Y/2}, size, true
	case brief.AnnotationFix:
		if len(ann.Vertices) == 0 {
			return imgui.Vec2{}, size, false
		}
		c := latLonToScreen(ann.Vertices[0].Point)
		return imgui.Vec2{X: c.X + fixLabelOffset, Y: c.Y + fixLabelOffset}, size, true
	case brief.AnnotationLine, brief.AnnotationArrow, brief.AnnotationPolygon:
		if len(ann.Vertices) == 0 {
			return imgui.Vec2{}, size, false
		}
		b := math.EmptyExtent2D()
		for _, v := range ann.Vertices {
			p := latLonToScreen(v.Point)
			b = math.Union(b, [2]float32{p.X, p.Y})
		}
		c := b.Center()
		return imgui.Vec2{X: c[0] + labelOffsetPixels, Y: c[1] + labelOffsetPixels}, size, true
	}
	return imgui.Vec2{}, size, false
}

// expandBoundsForLabels enlarges proj.bounds (in rotated-nm space) so that
// every annotation's label, positioned via labelTopLeftAndSize, falls inside
// the canvas. width is the rendered canvas width in pixels; canvas height is
// derived from proj.bounds. Three iterations converge well under one pixel
// since growing bounds shifts label pixel positions inward.
func expandBoundsForLabels(proj briefMapProjection, anns []brief.MapAnnotation, width float32) briefMapProjection {
	if width <= 0 {
		return proj
	}
	for range 3 {
		b := proj.bounds
		if b.Width() <= 0 || b.Height() <= 0 {
			return proj
		}
		mapHeight := width * b.Height() / b.Width()

		toCanvas := func(ll math.Point2LL) imgui.Vec2 {
			rotX, rotY := proj.latLonToRotNm(ll)
			return imgui.Vec2{
				X: (rotX - b.P0[0]) / b.Width() * width,
				Y: (1.0 - (rotY-b.P0[1])/b.Height()) * mapHeight,
			}
		}

		var overL, overR, overT, overB float32
		accumulate := func(pos, size imgui.Vec2) {
			overL = max(overL, -pos.X)
			overR = max(overR, pos.X+size.X-width)
			overT = max(overT, -pos.Y)
			overB = max(overB, pos.Y+size.Y-mapHeight)
		}
		lineHeight := imgui.TextLineHeight()
		for _, ann := range anns {
			if pos, size, ok := labelTopLeftAndSize(ann, toCanvas); ok {
				accumulate(pos, size)
			}
			// Per-vertex altitude labels (only line/arrow paths draw them).
			if ann.Type != brief.AnnotationLine && ann.Type != brief.AnnotationArrow {
				continue
			}
			for _, v := range ann.Vertices {
				text := vertexAnnotationText(v.Annotation)
				if text == "" {
					continue
				}
				c := toCanvas(v.Point)
				accumulate(
					imgui.Vec2{X: c.X + labelOffsetPixels, Y: c.Y},
					imgui.Vec2{X: imgui.CalcTextSize(text).X, Y: lineHeight},
				)
			}
		}
		if overL <= 0 && overR <= 0 && overT <= 0 && overB <= 0 {
			return proj
		}

		// Expand the rotated-nm bounds asymmetrically by the per-side
		// pixel overflow, converted back to rotated-nm.
		proj.bounds.P0[0] -= overL * b.Width() / width
		proj.bounds.P1[0] += overR * b.Width() / width
		proj.bounds.P1[1] += overT * b.Height() / mapHeight // canvas top = larger rotated Y
		proj.bounds.P0[1] -= overB * b.Height() / mapHeight
	}
	return proj
}

// drawArrowhead draws an arrowhead at the end of a line.
func drawArrowhead(drawList *imgui.DrawList, p1, p2 imgui.Vec2, color uint32) {
	// Calculate direction vector
	dx := p2.X - p1.X
	dy := p2.Y - p1.Y
	length := math.Sqrt(dx*dx + dy*dy)
	if length == 0 {
		return
	}

	// Normalize direction
	dx /= length
	dy /= length

	// Calculate arrowhead wing points using rotation
	sc := math.SinCos(arrowheadAngle)
	sin, cos := sc[0], sc[1]

	wing1 := imgui.Vec2{
		X: p2.X - arrowheadSize*(dx*cos-dy*sin),
		Y: p2.Y - arrowheadSize*(dx*sin+dy*cos),
	}

	wing2 := imgui.Vec2{
		X: p2.X - arrowheadSize*(dx*cos+dy*sin),
		Y: p2.Y - arrowheadSize*(dy*cos-dx*sin),
	}

	drawList.AddLine(p2, wing1, color)
	drawList.AddLine(p2, wing2, color)
}

// drawBriefMap issues every brief videomap draw — video-map lines, all
// annotations including airspace, and the hovered-airspace tooltip — directly
// into drawList in screen coordinates. Airspace draws were previously split
// out (back when the rest was baked into a cached imgui.DrawList); now that
// everything is rebuilt every frame there's no benefit to keeping them apart.
func drawBriefMap(drawList *imgui.DrawList, briefMap *brief.VideoMapBlock, videoMaps []videomaps.STARSMap,
	state *client.SimState, disabledTCPs map[string]bool, cursorOverCanvas bool, cursorLatLon math.Point2LL, latLonToScreen func(math.Point2LL) imgui.Vec2) []error {
	videoMapColorU32 := imgui.ColorU32Vec4(videoMapColor)
	annotationColorU32 := imgui.ColorU32Vec4(annotationColor)
	highlightColorU32 := imgui.ColorU32Vec4(imgui.Vec4{X: 0.4, Y: 1.0, Z: 0.4, W: 1.0})
	textColorU32 := imgui.ColorU32Vec4(mapTextColor)

	type airspaceHit struct {
		tcp string
		vol av.ControllerAirspaceVolume
	}
	var airspaceHits []airspaceHit

	appendLabel := func(lines []string, pos imgui.Vec2) {
		labelY := pos.Y
		for _, labelLine := range lines {
			drawList.AddTextVec2(imgui.Vec2{X: pos.X, Y: labelY}, textColorU32, labelLine)
			labelY += imgui.TextLineHeight()
		}
	}

	// Reused across all polyline draws; AddPolyline takes a pointer to a
	// contiguous Vec2 array, so we project into this buffer once per polyline
	// rather than calling AddLine per segment. Pre-size to fit the longest
	// polyline across all sources so each `polyBuf = polyBuf[:0]` + appends
	// hits the existing backing array without growslice churn.
	maxPolyLen := 0
	for _, vm := range videoMaps {
		for _, line := range vm.Lines {
			maxPolyLen = max(maxPolyLen, len(line.Points))
		}
	}
	for _, ann := range briefMap.Annotations {
		maxPolyLen = max(maxPolyLen, len(ann.Vertices))
		if ann.Type == brief.AnnotationAirspace {
			for _, tcp := range resolveAirspaceTCPs(ann, state) {
				for _, vols := range state.Airspace[tcp] {
					for _, vol := range vols {
						for _, pts := range vol.Boundaries {
							maxPolyLen = max(maxPolyLen, len(pts))
						}
					}
				}
			}
		}
	}
	polyBuf := make([]imgui.Vec2, 0, maxPolyLen)
	drawPolyline := func(pts []math.Point2LL, color uint32, flags imgui.DrawFlags) {
		if len(pts) < 2 {
			return
		}
		polyBuf = polyBuf[:0]
		for _, p := range pts {
			polyBuf = append(polyBuf, latLonToScreen(p))
		}
		drawList.AddPolyline(&polyBuf[0], int32(len(polyBuf)), color, flags, 1.0)
	}
	drawAnnVertexPolyline := func(verts []brief.AnnotatedVertex, color uint32, flags imgui.DrawFlags) {
		if len(verts) < 2 {
			return
		}
		polyBuf = polyBuf[:0]
		for _, v := range verts {
			polyBuf = append(polyBuf, latLonToScreen(v.Point))
		}
		drawList.AddPolyline(&polyBuf[0], int32(len(polyBuf)), color, flags, 1.0)
	}

	for _, vm := range videoMaps {
		for _, line := range vm.Lines {
			drawPolyline(line.Points, videoMapColorU32, imgui.DrawFlagsNone)
		}
	}

	var errors []error
	for _, ann := range briefMap.Annotations {
		switch ann.Type {
		case brief.AnnotationLine, brief.AnnotationArrow:
			drawAnnVertexPolyline(ann.Vertices, annotationColorU32, imgui.DrawFlagsNone)
			for _, vertex := range ann.Vertices {
				text := vertexAnnotationText(vertex.Annotation)
				if text == "" {
					continue
				}
				pos := latLonToScreen(vertex.Point)
				drawList.AddCircleFilled(pos, waypointCircleRadius, annotationColorU32)
				drawList.AddTextVec2(imgui.Vec2{X: pos.X + labelOffsetPixels, Y: pos.Y}, textColorU32, text)
			}
			if ann.Type == brief.AnnotationArrow && len(ann.Vertices) >= 2 {
				lastIdx := len(ann.Vertices) - 1
				p1 := latLonToScreen(ann.Vertices[lastIdx-1].Point)
				p2 := latLonToScreen(ann.Vertices[lastIdx].Point)
				drawArrowhead(drawList, p1, p2, annotationColorU32)
			}
			if pos, _, ok := labelTopLeftAndSize(ann, latLonToScreen); ok {
				appendLabel(ann.Label, pos)
			}

		case brief.AnnotationPolygon:
			drawAnnVertexPolyline(ann.Vertices, annotationColorU32, imgui.DrawFlagsClosed)
			if pos, _, ok := labelTopLeftAndSize(ann, latLonToScreen); ok {
				appendLabel(ann.Label, pos)
			}

		case brief.AnnotationFix:
			if len(ann.Vertices) == 0 {
				continue
			}
			centerPt := latLonToScreen(ann.Vertices[0].Point)
			drawList.AddCircle(centerPt, fixCircleRadius, annotationColorU32)
			if pos, _, ok := labelTopLeftAndSize(ann, latLonToScreen); ok {
				appendLabel(ann.Label, pos)
			}

		case brief.AnnotationPoint:
			// "point:" only establishes a label anchor — no marker is drawn.
			if len(ann.Vertices) == 0 {
				continue
			}
			if pos, size, ok := labelTopLeftAndSize(ann, latLonToScreen); ok {
				labelY := pos.Y
				for _, labelLine := range ann.Label {
					lineWidth := imgui.CalcTextSize(labelLine).X
					labelX := pos.X + (size.X-lineWidth)/2
					drawList.AddTextVec2(imgui.Vec2{X: labelX, Y: labelY}, textColorU32, labelLine)
					labelY += imgui.TextLineHeight()
				}
			}

		case brief.AnnotationAirspace:
			for _, tcp := range resolveAirspaceTCPs(ann, state) {
				if disabledTCPs[string(tcp)] {
					continue
				}
				if tcpAirspace, ok := state.Airspace[tcp]; !ok {
					errors = append(errors, fmt.Errorf("%s: no airspace defined for TCP", tcp))
				} else {
					for _, vols := range tcpAirspace {
						for _, vol := range vols {
							hovered := cursorOverCanvas && vol.ContainsPoint(cursorLatLon)
							color := annotationColorU32
							thickness := float32(1.0)
							if hovered {
								color = highlightColorU32
								thickness = 2.5
								airspaceHits = append(airspaceHits, airspaceHit{tcp: string(tcp), vol: vol})
							}
							for _, pts := range vol.Boundaries {
								if len(pts) < 2 {
									continue
								}
								polyBuf = polyBuf[:0]
								for _, p := range pts {
									polyBuf = append(polyBuf, latLonToScreen(p.Point2LL))
								}
								// PointInPolygon2LL (the hover hit test above) treats
								// boundaries as closed, so close the ring here unless
								// it self-closes.
								flags := imgui.DrawFlagsClosed
								if pts[0].Point2LL == pts[len(pts)-1].Point2LL {
									flags = imgui.DrawFlagsNone
								}
								drawList.AddPolyline(&polyBuf[0], int32(len(polyBuf)), color, flags, thickness)
							}
						}
					}
				}
			}
		}
	}

	if len(airspaceHits) > 0 {
		sort.SliceStable(airspaceHits, func(i, j int) bool {
			if airspaceHits[i].vol.LowerLimit != airspaceHits[j].vol.LowerLimit {
				return airspaceHits[i].vol.LowerLimit < airspaceHits[j].vol.LowerLimit
			}
			return airspaceHits[i].tcp < airspaceHits[j].tcp
		})
		imgui.BeginTooltip()
		for _, h := range airspaceHits {
			imgui.Text(fmt.Sprintf("%-4s %s", h.tcp, formatAltitudeRange(h.vol.LowerLimit, h.vol.UpperLimit)))
		}
		imgui.EndTooltip()
	}

	return errors
}

// drawAnnotatedMap draws a video map with annotations inline in the brief.
// Returns a non-nil error when the map can't be drawn (missing file, failed
// projection, etc.); the caller renders that error against its own cursor
// position so it aligns with the brief's main column rather than with the
// centered map label.
func drawAnnotatedMap(briefMap *brief.VideoMapBlock, label string, width float32, cache *videoMapCache, state *client.SimState,
	controlClient *client.ControlClient, labelFont *Font, disabledTCPs map[string]bool, p platform.Platform, lg *log.Logger) []error {
	initialCursorX := imgui.CursorPosX()
	drawCenteredLabel(label, width, initialCursorX, labelFont)

	videoMapLibrary, err := loadVideoMapLibrary(briefMap, cache, controlClient)
	if err != nil {
		return []error{fmt.Errorf("loading video map: %w", err)}
	}

	videoMaps, errs := findVideoMapsFromLibrary(videoMapLibrary, briefMap.Maps)

	// Build the lat/lon → canvas projection (rotated by -magVar so magnetic
	// north points up, matching the STARS pane).
	proj, err := calculateMapProjection(briefMap, videoMaps, state)
	if err != nil {
		return append(errs, err)
	}
	proj = expandBoundsForLabels(proj, briefMap.Annotations, width)

	b := proj.bounds
	mapHeight := width * b.Height() / b.Width()
	canvasSize := imgui.Vec2{X: width, Y: mapHeight}
	canvasPos := imgui.CursorScreenPos()
	canvasMax := imgui.Vec2{X: canvasPos.X + canvasSize.X, Y: canvasPos.Y + canvasSize.Y}

	imgui.PushStyleVarVec2(imgui.StyleVarWindowPadding, imgui.Vec2{})
	childFlags := imgui.WindowFlagsNoScrollbar | imgui.WindowFlagsNoScrollWithMouse
	if !imgui.BeginChildStrV(fmt.Sprintf("##map-%s", label), canvasSize, 0, childFlags) {
		imgui.EndChild()
		imgui.PopStyleVar()
		return errs
	}

	drawList := imgui.WindowDrawList()

	bgColor := imgui.ColorU32Vec4(mapBgColor)
	drawList.AddRectFilled(canvasPos, canvasMax, bgColor)

	// Disable line antialiasing for the brief map's polyline draws: AA fattens
	// each segment from 2 verts to 6, which dominates the secondary viewport's
	// vertex upload + draw cost (the cgo'd RenderPlatformWindowsDefault). The
	// brief is informational; jaggies don't matter. Restored before EndChild so
	// nothing else in the window inherits the change.
	const aaLineFlags = imgui.DrawListFlagsAntiAliasedLines | imgui.DrawListFlagsAntiAliasedLinesUseTex
	prevFlags := drawList.Flags()
	drawList.SetFlags(prevFlags &^ aaLineFlags)
	defer drawList.SetFlags(prevFlags)

	latLonToScreen := func(ll math.Point2LL) imgui.Vec2 {
		rotX, rotY := proj.latLonToRotNm(ll)
		return imgui.Vec2{
			X: canvasPos.X + (rotX-b.P0[0])/b.Width()*canvasSize.X,
			Y: canvasPos.Y + (1.0-(rotY-b.P0[1])/b.Height())*canvasSize.Y,
		}
	}
	screenToLatLon := func(pt imgui.Vec2) math.Point2LL {
		normX := (pt.X - canvasPos.X) / canvasSize.X
		normY := (pt.Y - canvasPos.Y) / canvasSize.Y
		rotX := b.P0[0] + normX*b.Width()
		rotY := b.P0[1] + (1.0-normY)*b.Height()
		return proj.rotNmToLatLon(rotX, rotY)
	}

	cursorOverCanvas := imgui.IsWindowHovered()
	var cursorLatLon math.Point2LL
	if cursorOverCanvas {
		cursorLatLon = screenToLatLon(imgui.MousePos())
	}

	errs = append(errs, drawBriefMap(drawList, briefMap, videoMaps, state, disabledTCPs,
		cursorOverCanvas, cursorLatLon, latLonToScreen)...)

	imgui.Dummy(canvasSize)

	if imgui.IsWindowHovered() && imgui.IsMouseReleased(imgui.MouseButtonLeft) {
		io := imgui.CurrentIO()
		if io.KeyCtrl() && io.KeyShift() {
			latLong := screenToLatLon(imgui.MousePos())
			p.GetClipboard().SetClipboard(strings.ReplaceAll(latLong.DMSString(), " ", ""))
		}
	}

	imgui.EndChild()
	imgui.PopStyleVar()

	imgui.Spacing()
	return errs
}
