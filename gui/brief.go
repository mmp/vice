// gui/brief.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package gui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/brief"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
)

// Brief holds a brief's parse cache and the choices the reader has made in
// it: which option each configuration selector is set to, which headings are
// collapsed, and which controller airspace has been toggled off on each map.
type Brief struct {
	markdown             string
	selectedConfigs      map[string]string // group name -> currently-selected option name
	closedHeadings       map[string]struct{}
	disabledAirspaceTCPs map[string]map[string]bool // map label -> TCPs the user has toggled off
	videoMapCache        *videoMapCache
	parsed               *brief.ParsedMarkdown // cached parse output; nil => re-parse next frame
	parseGen             int                   // state.GenerationIndex at last parse; re-parse when state advances
	inlineTokensCache    map[ast.Node]inlineRender
}

// Draw renders the brief for the current sim, resetting the reader's
// choices whenever the brief itself changes.
func (b *Brief) Draw(markdown string, p platform.Platform, baseFontSize int, state *client.SimState,
	controlClient *client.ControlClient, lg *log.Logger) {
	if b.markdown != markdown {
		b.markdown = markdown
		b.selectedConfigs = brief.GetInitialConfigSelections(markdown)
		b.closedHeadings = make(map[string]struct{})
		b.disabledAirspaceTCPs = make(map[string]map[string]bool)
		b.parsed = nil
		b.inlineTokensCache = nil
		if b.videoMapCache == nil {
			b.videoMapCache = newVideoMapCache()
		}
	}

	if b.markdown != "" {
		b.render(b.markdown, p, baseFontSize, state, controlClient, lg)
	}
}

// Invalidate forces the brief to be re-parsed and re-rendered on the next
// Draw; callers use it after reloading the brief's source from disk.
func (b *Brief) Invalidate() { b.markdown = "" }

// Constants for map drawing
const (
	mapPaddingFactor     = float32(0.1)  // Expand map bounds by 10%
	maxMapAspectRatio    = float32(1.8)  // Cap rendered map aspect ratio (the longer side ≤ this × the shorter)
	minMapExtentNm       = float32(2.0)  // Minimum width/height in NM when fitting to content (handles single-point annotations)
	arrowheadSize        = float32(10.0) // Arrow wing length in pixels
	arrowheadAngle       = float32(0.4)  // Arrow wing angle in radians
	fixCircleRadius      = float32(5.0)  // Fix marker radius in pixels
	waypointCircleRadius = float32(4.0)  // Waypoint marker radius in pixels
	labelOffsetPixels    = float32(8.0)  // Label offset from shape in pixels
	fixLabelOffset       = float32(15.0) // Fix label offset in pixels
)

// Color constants for map drawing
var (
	videoMapColor   = imgui.Vec4{X: 0.3, Y: 0.3, Z: 0.4, W: 1.0} // Dark blue/gray for map lines
	annotationColor = imgui.Vec4{X: 0.0, Y: 0.6, Z: 0.0, W: 1.0} // Mid-green for annotations
	mapTextColor    = imgui.Vec4{X: 1.0, Y: 1.0, Z: 1.0, W: 1.0} // White for text
	mapBgColor      = imgui.Vec4{X: 0.1, Y: 0.1, Z: 0.1, W: 1.0} // Dark gray background
	errorTextColor  = imgui.Vec4{X: 1.0, Y: 0.3, Z: 0.3, W: 1.0} // Red for errors
)

// calculateColumnWidths scans a table and returns the maximum text width for each column
func calculateColumnWidths(tableNode *extast.Table, source []byte) []float32 {
	// First, count columns from first row
	numCols := 0
	if firstChild := tableNode.FirstChild(); firstChild != nil {
		if header, ok := firstChild.(*extast.TableHeader); ok {
			for c := header.FirstChild(); c != nil; c = c.NextSibling() {
				numCols++
			}
		} else if row, ok := firstChild.(*extast.TableRow); ok {
			for c := row.FirstChild(); c != nil; c = c.NextSibling() {
				numCols++
			}
		}
	}

	if numCols == 0 {
		return nil
	}

	columnWidths := make([]float32, numCols)

	// Walk all rows and calculate max width for each column
	for child := tableNode.FirstChild(); child != nil; child = child.NextSibling() {
		var cells []ast.Node
		if header, ok := child.(*extast.TableHeader); ok {
			for c := header.FirstChild(); c != nil; c = c.NextSibling() {
				cells = append(cells, c)
			}
		} else if row, ok := child.(*extast.TableRow); ok {
			for c := row.FirstChild(); c != nil; c = c.NextSibling() {
				cells = append(cells, c)
			}
		}

		for colIdx, cell := range cells {
			if colIdx >= numCols {
				break
			}
			text := extractText(cell, source)
			textWidth := imgui.CalcTextSize(text).X
			columnWidths[colIdx] = max(columnWidths[colIdx], textWidth)
		}
	}

	// Add padding to each column
	for i := range columnWidths {
		columnWidths[i] += 10 // padding on each side
	}

	return columnWidths
}

const briefDrawWidth = 800

// render draws the brief's markdown with imgui.
func (b *Brief) render(source string, p platform.Platform, baseFontSize int, state *client.SimState,
	controlClient *client.ControlClient, lg *log.Logger) {
	selectedConfigs, closedHeadings, mapCache := b.selectedConfigs, b.closedHeadings, b.videoMapCache
	if state == nil {
		return
	}

	// Re-parse the brief only on explicit triggers (new content, Ctrl-R, a radio-button click) or
	// ~1/second when a fresh state update advances GenerationIndex.
	if b.parsed == nil || state.GenerationIndex > b.parseGen {
		b.parsed = brief.ParseMarkdown([]byte(source), brief.ParseOptions{
			SelectedConfig: func(group string) string { return selectedConfigs[group] },
			IsActiveAirport: func(icao string) bool {
				return slices.ContainsFunc(state.DepartureRunways,
					func(rwy sim.DepartureRunway) bool { return rwy.Airport == av.ICAOAirportCode(icao) }) ||
					slices.ContainsFunc(state.ArrivalRunways,
						func(rwy sim.ArrivalRunway) bool { return rwy.Airport == av.ICAOAirportCode(icao) })
			},
			MatchesUserTCP: func(pattern string) bool {
				tcps := state.GetPositionsForTCW(state.UserTCW)
				return slices.ContainsFunc(tcps, func(tcp sim.ControlPosition) bool {
					return brief.MatchesTCPPattern(string(tcp), pattern)
				})
			},
		})
		b.parseGen = state.GenerationIndex

		// inlineTokensCache is keyed by ast.Node pointers from the parse just replaced; drop it so
		// we don't return tokens for stale nodes.
		b.inlineTokensCache = nil
	}
	if b.parsed == nil {
		return
	}

	// Display preprocessor-level errors at the top. Block-scoped errors are embedded in the AST as
	// *brief.ErrorNode and render inline.
	if errs := b.parsed.ParseErrors(); len(errs) > 0 {
		imgui.PushStyleColorVec4(imgui.ColText, errorTextColor)
		imgui.Text("Brief preprocessor errors:")
		for _, err := range errs {
			imgui.BulletText(err)
		}
		imgui.PopStyleColor()
		imgui.Spacing()
		imgui.Separator()
		imgui.Spacing()
	}

	// Use preprocessed markdown for rendering
	preprocessedSource := b.parsed.Source()
	preprocessedNode := b.parsed.AST()

	dpiScale := util.Select(runtime.GOOS == "windows", p.DPIScale(), float32(1))
	width := dpiScale * briefDrawWidth

	// Fonts used by renderInline for styled inline content (paragraphs and list items). The regular
	// variant matches what imgui.Text would use; the others let *italic*, **bold**, ***bold
	// italic***, and `code` render with actual style switching instead of literal markup.
	inlineFonts := briefInlineFonts{
		regular:    GetFont(Fonts.RobotoRegular, baseFontSize),
		italic:     GetFont(Fonts.RobotoItalic, baseFontSize),
		bold:       GetFont(Fonts.RobotoBold, baseFontSize),
		boldItalic: GetFont(Fonts.RobotoBoldItalic, baseFontSize),
		mono:       GetFont(Fonts.RobotoMono, baseFontSize),
	}

	// Track which heading levels are currently collapsed
	var skippingUntilLevel int

	// Track which tables have been successfully started with BeginTable
	tablesStarted := make(map[ast.Node]bool)
	drewTableHeader := make(map[ast.Node]bool)
	tableColumnWidths := make(map[ast.Node][]float32)
	tableHeaderColumnIndex := make(map[ast.Node]int)
	tableWraps := make(map[ast.Node]bool) // Table is in stretch+wrap mode
	lastTableTotalWidth := float32(0)     // Track last table width for caption centering

	// Track context during walk
	var listDepth int
	var inListItem bool
	var level2Indented bool

	// headingIDStack tracks the levels of headings for which we've pushed
	// imgui IDs. This creates a hierarchical ID context so that widgets
	// under identically-named subsections (e.g. "## LGA Area" under two
	// different top-level sections) get unique imgui IDs.
	var headingIDStack []int
	var headingTextStack []string

	imgui.PushIDStr("##brief")
	defer imgui.PopID()
	defer func() {
		// Ensure we unindent at the end if still indented
		if level2Indented {
			imgui.Unindent()
		}
		// Pop any remaining heading IDs
		for range headingIDStack {
			imgui.PopID()
		}
	}()

	// Walk the preprocessed AST and render each node
	_ = ast.Walk(preprocessedNode, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		// If we're skipping content, check if this is a heading that ends the skip
		if skippingUntilLevel > 0 {
			if entering {
				if heading, ok := n.(*ast.Heading); ok && heading.Level <= skippingUntilLevel {
					// Found a heading at same or higher level - stop skipping
					skippingUntilLevel = 0
				} else {
					// Still skipping
					return ast.WalkSkipChildren, nil
				}
			} else {
				// Also skip on leaving to maintain balanced push/pop
				return ast.WalkContinue, nil
			}
		}

		switch n := n.(type) {
		case *ast.Document:
			// Nothing to do for document node
			return ast.WalkContinue, nil

		case *ast.Heading:
			if entering {
				// Manage indentation based on heading level transitions
				if n.Level == 1 && level2Indented {
					// Transitioning from level 2 back to level 1 - unindent
					imgui.Unindent()
					level2Indented = false
				} else if n.Level == 2 && !level2Indented {
					// Entering level 2 section - indent
					imgui.Indent()
					level2Indented = true
				}

				text := extractText(n, preprocessedSource)

				// Pop IDs for headings at same or deeper level, then push a new ID for this
				// heading's section. This ensures that identically-named subsections under
				// different parents get unique imgui IDs.
				for len(headingIDStack) > 0 && headingIDStack[len(headingIDStack)-1] >= n.Level {
					imgui.PopID()
					headingIDStack = headingIDStack[:len(headingIDStack)-1]
					headingTextStack = headingTextStack[:len(headingTextStack)-1]
				}
				parentPath := strings.Join(headingTextStack, "\x1f")
				sectionKey := text
				if parentPath != "" {
					sectionKey = parentPath + "\x1f" + text
				}
				imgui.PushIDStr(sectionKey)
				headingIDStack = append(headingIDStack, n.Level)
				headingTextStack = append(headingTextStack, text)

				// Top two levels are collapsible, expanded by default
				if n.Level <= 2 {
					_, isClosed := closedHeadings[sectionKey]
					isOpen := !isClosed

					// Set the state for this item based on our map; use CondAlways to ensure our
					// map always controls the state
					imgui.SetNextItemOpenV(isOpen, imgui.CondAlways)

					// Draw the collapsing header
					headerOpen := imgui.CollapsingHeaderBoolPtr(text, nil)

					if !headerOpen {
						// If collapsed, skip all content until next heading at same/higher level
						skippingUntilLevel = n.Level
					}

					// Update the map: if closed, add to map; if open, remove from map
					if headerOpen {
						delete(closedHeadings, sectionKey)
					} else {
						closedHeadings[sectionKey] = struct{}{}
					}
				} else {
					imgui.Text(text)
					imgui.Spacing()
				}
			}
			return ast.WalkSkipChildren, nil

		case *ast.Paragraph:
			if entering {
				// Calculate wrap width based on list depth
				indentWidth := float32(listDepth * 20) // Approximate indent per level
				wrapWidth := width - indentWidth

				b.renderInline(n, preprocessedSource, inlineFonts, wrapWidth)

				// If this was the first content in a list item, clear the flag
				if inListItem {
					inListItem = false
				} else {
					// Only add spacing if not in a list item (to avoid extra space after first paragraph)
					if listDepth == 0 {
						imgui.Spacing()
					}
				}
				return ast.WalkSkipChildren, nil
			}

		case *ast.List:
			if entering {
				listDepth++
				// A list should never be inline with a bullet, even if it's the first content
				if inListItem {
					inListItem = false
					// Break the line to ensure nested list doesn't appear inline with parent bullet
					imgui.Dummy(imgui.Vec2{X: 0, Y: 0})
				} else if listDepth > 1 {
					imgui.Spacing()
				}
			} else {
				listDepth--
				// Add spacing after list only if at top level
				if listDepth == 0 {
					imgui.Spacing()
				}
			}

		case *ast.ListItem:
			if entering {
				imgui.Indent()

				// Add bullet or number
				parent := n.Parent()
				if list, ok := parent.(*ast.List); ok {
					if list.IsOrdered() {
						// Ordered list - show number
						itemNum := 1
						for c := parent.FirstChild(); c != nil && c != n; c = c.NextSibling() {
							itemNum++
						}
						imgui.Text(fmt.Sprintf("%d.", itemNum))
					} else {
						// Unordered list - show bullet
						imgui.Bullet()
					}
				}

				imgui.SameLine()

				// Check if this list item has direct text content (no Paragraph wrapper)
				// This can happen with tight lists
				hasTextChild := false
				for child := n.FirstChild(); child != nil; child = child.NextSibling() {
					if _, ok := child.(*ast.Text); ok {
						hasTextChild = true
						break
					}
					if _, ok := child.(*ast.Paragraph); ok {
						break // Has paragraph, normal flow will handle it
					}
				}

				if hasTextChild {
					// Render inline children directly (handles emphasis and code spans)
					indentWidth := float32(listDepth * 20)
					wrapWidth := width - indentWidth
					b.renderInline(n, preprocessedSource, inlineFonts, wrapWidth)
					return ast.WalkSkipChildren, nil
				}

				inListItem = true // Next content should be inline with bullet
			}

			if !entering {
				imgui.Unindent()
			}

		case *ast.Text:
			// Text nodes outside paragraphs (e.g., in headings, list items without paragraph wrapper)
			if entering {
				text := string(n.Segment.Value(preprocessedSource))
				if inListItem {
					inListItem = false
				}
				imgui.Text(text)
			}

		case *ast.CodeBlock, *ast.FencedCodeBlock:
			if entering {
				// Render code block using monospace font
				text := extractText(n, preprocessedSource)
				PushFont(inlineFonts.mono)
				imgui.TextUnformatted(text)
				PopFont()
				imgui.Spacing()
				return ast.WalkSkipChildren, nil
			}

		case *ast.ThematicBreak:
			if entering {
				imgui.Separator()
				imgui.Spacing()
			}

		case *ast.Blockquote:
			if entering {
				imgui.Indent()
				// TODO: Could add a vertical line or background color
			} else {
				imgui.Unindent()
			}

		case *brief.DocMapNode:
			if entering {
				// Draw the annotated map inline
				imgui.Spacing()

				// Calculate actual map width based on percentage
				mapWidth := width
				if n.DocMap.Width > 0 && n.DocMap.Width < 100 {
					mapWidth = width * float32(n.DocMap.Width) / 100.0
				}

				// Save the current cursor X position to restore after drawing
				savedCursorX := imgui.CursorPosX()

				// Center the map if it's smaller than available width
				if mapWidth < width {
					centerOffset := (width - mapWidth) / 2.0
					imgui.SetCursorPosX(imgui.CursorPosX() + centerOffset)
				}

				disabledTCPs := b.disabledAirspaceTCPs[n.Label]
				mapErrs := drawAnnotatedMap(n.DocMap, n.Label, mapWidth, mapCache, state, controlClient, inlineFonts.italic, disabledTCPs, p, lg)

				// Restore cursor X position before rendering any error so it
				// aligns with the brief's main column rather than with the
				// centered map label.
				imgui.SetCursorPosX(savedCursorX)

				// When more than one TCP's airspace would draw, offer a
				// 3-column checkbox table so the user can toggle individual
				// TCPs off. All start enabled; "disabled" is the persisted set.
				if airspaceTCPs := collectMapAirspaceTCPs(n.DocMap, state); len(airspaceTCPs) > 1 {
					if disabledTCPs == nil {
						disabledTCPs = make(map[string]bool)
						b.disabledAirspaceTCPs[n.Label] = disabledTCPs
					}
					imgui.PushIDStr(fmt.Sprintf("airspace-tcps-%s", n.Label))
					if imgui.BeginTableV(fmt.Sprintf("##airspace-tcp-table-%s", n.Label), 3,
						imgui.TableFlagsNoSavedSettings|imgui.TableFlagsSizingStretchProp, imgui.Vec2{}, 0) {
						for i, tcp := range airspaceTCPs {
							if i%3 == 0 {
								imgui.TableNextRow()
							}
							imgui.TableNextColumn()
							enabled := !disabledTCPs[tcp]
							if imgui.Checkbox(tcp, &enabled) {
								if enabled {
									delete(disabledTCPs, tcp)
								} else {
									disabledTCPs[tcp] = true
								}
							}
						}
						imgui.EndTable()
					}
					imgui.PopID()
				}

				if len(mapErrs) > 0 {
					imgui.PushStyleColorVec4(imgui.ColText, errorTextColor)
					for _, err := range mapErrs {
						imgui.BulletText(err.Error())
					}
					imgui.PopStyleColor()
				}
				imgui.Spacing()
			}
			return ast.WalkSkipChildren, nil

		case *brief.ConfigurationsNode:
			if entering {
				// Render radio buttons for configuration options in a table
				imgui.Spacing()

				// Find which option is currently selected by name
				sel := selectedConfigs[n.Name]
				selectedIndex := int32(0)
				for i, opt := range n.Options {
					if opt.Name == sel {
						selectedIndex = int32(i)
						break
					}
				}

				// Create unique ID for this configurations node using its name
				imgui.PushIDStr(fmt.Sprintf("config-%s", n.Name))

				// Render radio buttons in a 3-column table
				const ncol = 3
				if imgui.BeginTableV(fmt.Sprintf("##config-table-%s", n.Name), ncol,
					imgui.TableFlagsNoSavedSettings|imgui.TableFlagsSizingStretchProp, imgui.Vec2{}, 0) {
					for i, option := range n.Options {
						if i%ncol == 0 {
							imgui.TableNextRow()
						}
						imgui.TableNextColumn()
						if imgui.RadioButtonIntPtr(option.Label, &selectedIndex, int32(i)) {
							// Update the selections and force a re-parse in the next frame.
							selectedConfigs[n.Name] = option.Name
							b.parsed = nil
							b.inlineTokensCache = nil
						}
					}
					imgui.EndTable()
				}

				imgui.PopID()
				imgui.Spacing()
			}
			return ast.WalkSkipChildren, nil

		case *extast.Table:
			if entering {
				// Calculate column widths by scanning table content
				columnWidths := calculateColumnWidths(n, preprocessedSource)
				numCols := len(columnWidths)

				if numCols > 0 {
					imgui.Spacing()
					// Store column widths for use when setting up columns
					tableColumnWidths[n] = columnWidths
					tableHeaderColumnIndex[n] = 0

					// Calculate total content width
					totalWidth := util.ReduceSlice(columnWidths, 0, func(w, total float32) float32 { return total + w })

					// Store for caption centering
					lastTableTotalWidth = totalWidth

					// Base flags for all tables
					flags := imgui.TableFlagsNoSavedSettings | imgui.TableFlagsRowBg | imgui.TableFlagsBorders

					if totalWidth <= width {
						// Content fits - size columns to their content, center
						// the table, and don't expand to fill available width.
						flags |= imgui.TableFlagsSizingFixedFit | imgui.TableFlagsNoHostExtendX
						centerOffset := (width - totalWidth) / 2.0
						imgui.SetCursorPosX(imgui.CursorPosX() + centerOffset)
					} else {
						// Content exceeds width - stretch columns
						// proportionally to their natural width and wrap cell
						// text. (ScrollX would need an explicit outer_size.y
						// and produces a poor reading experience for prose.)
						flags |= imgui.TableFlagsSizingStretchProp
						tableWraps[n] = true
					}

					if imgui.BeginTableV(fmt.Sprintf("##table-%p", n), int32(numCols), flags, imgui.Vec2{X: 0, Y: 0}, 0.0) {
						tablesStarted[n] = true
					}
				}
			} else if tablesStarted[n] {
				// Only call EndTable if we successfully called BeginTable
				imgui.EndTable()
				imgui.Spacing()
				delete(tablesStarted, n)
				delete(tableColumnWidths, n)
				delete(tableHeaderColumnIndex, n)
				delete(tableWraps, n)
				delete(drewTableHeader, n)
			}

		case *extast.TableRow:
			if entering {
				// Find parent table to check if it was started
				var tableNode *extast.Table
				for p := n.Parent(); p != nil; p = p.Parent() {
					if t, ok := p.(*extast.Table); ok {
						tableNode = t
						break
					}
				}
				if tableNode != nil && tablesStarted[tableNode] {
					imgui.TableNextRow()
				}
			}
			return ast.WalkContinue, nil

		case *extast.TableCell:
			if entering {
				// Find the parent table node to check if it was started
				var tableNode *extast.Table
				for p := n.Parent(); p != nil; p = p.Parent() {
					if t, ok := p.(*extast.Table); ok {
						tableNode = t
						break
					}
				}

				// Only render cell if parent table was successfully started
				if tableNode != nil && tablesStarted[tableNode] {
					// Check if this is a header cell
					// Header cells have TableHeader as parent, body cells have TableRow as parent
					isHeader := false
					if parent := n.Parent(); parent != nil {
						if _, ok := parent.(*extast.TableHeader); ok {
							isHeader = true
						}
					}

					text := extractText(n, preprocessedSource)
					wrap := tableWraps[tableNode]
					if isHeader {
						// Set column sizing: stretch with column width as
						// weight when wrapping, otherwise fixed pixel width.
						colIdx := tableHeaderColumnIndex[tableNode]
						columnWidths := tableColumnWidths[tableNode]
						if colIdx < len(columnWidths) {
							colFlag := imgui.TableColumnFlagsWidthFixed
							if wrap {
								colFlag = imgui.TableColumnFlagsWidthStretch
							}
							imgui.TableSetupColumnV(text, colFlag, columnWidths[colIdx], 0)
							tableHeaderColumnIndex[tableNode] = colIdx + 1
						} else {
							imgui.TableSetupColumn(text)
						}
					} else {
						if !drewTableHeader[tableNode] {
							imgui.TableHeadersRow()
							drewTableHeader[tableNode] = true
						}

						imgui.TableNextColumn()
						if wrap {
							imgui.TextWrapped(text)
						} else {
							imgui.Text(text)
						}
					}
				}

				return ast.WalkSkipChildren, nil
			}

		case *brief.TableCaption:
			if entering {
				// Render caption centered in gray italic below the table
				PushFont(inlineFonts.italic)
				captionWidth := imgui.CalcTextSize(n.Caption).X

				// Center the caption relative to the table width (or available width if table is wider)
				tableWidth := lastTableTotalWidth
				if tableWidth <= 0 {
					tableWidth = width
				}

				// Center caption relative to table
				if captionWidth < tableWidth {
					// If table was centered, caption should align with it
					if tableWidth < width {
						// Table was centered, so center caption within table
						tableCenterOffset := (width - tableWidth) / 2.0
						captionCenterOffset := (tableWidth - captionWidth) / 2.0
						imgui.SetCursorPosX(imgui.CursorPosX() + tableCenterOffset + captionCenterOffset)
					} else {
						// Table spans full width, center caption within available width
						centerOffset := (width - captionWidth) / 2.0
						imgui.SetCursorPosX(imgui.CursorPosX() + centerOffset)
					}
				}

				imgui.PushStyleColorU32(imgui.ColText, 0xff999999)
				imgui.TextUnformatted(n.Caption)
				imgui.PopStyleColor()
				PopFont()
				imgui.Spacing()
			}
			return ast.WalkSkipChildren, nil

		case *brief.ErrorNode:
			if entering {
				imgui.PushStyleColorVec4(imgui.ColText, errorTextColor)
				imgui.BulletText(n.Message)
				imgui.PopStyleColor()
			}
			return ast.WalkSkipChildren, nil

		default:
			// For unhandled node types, continue walking
			return ast.WalkContinue, nil
		}

		return ast.WalkContinue, nil
	})
}

// drawCenteredLabel draws a text label centered horizontally within the given width.
// If font is non-nil it is pushed for both width measurement and drawing.
func drawCenteredLabel(label string, width, initialCursorX float32, font *Font) {
	if label == "" {
		return
	}
	if font != nil {
		PushFont(font)
		defer PopFont()
	}
	textSize := imgui.CalcTextSize(label)
	imgui.SetCursorPosX(initialCursorX + (width-textSize.X)/2)
	imgui.Text(label)
	// After Text(), cursor moves to new line - restore X position
	imgui.SetCursorPosX(initialCursorX)
}

// briefInlineFonts groups the proportional + monospace fonts used by renderInline to style inline
// markdown emphasis and code spans.
type briefInlineFonts struct {
	regular, italic, bold, boldItalic, mono *Font
}

// pickFont selects the appropriate font for the current emphasis state.  Mono takes priority (code
// spans aren't styled bold/italic). Otherwise the bold and italic flags combine into one of the
// four proportional variants.
func (f briefInlineFonts) pickFont(bold, italic, mono bool) *Font {
	switch {
	case mono:
		return f.mono
	case bold && italic:
		return f.boldItalic
	case bold:
		return f.bold
	case italic:
		return f.italic
	default:
		return f.regular
	}
}

// inlineToken is a single word (plus optional trailing whitespace) drawn
// in a particular font. forceBreak is set for hard line breaks.
type inlineToken struct {
	text       string
	font       *Font
	forceBreak bool
}

// collectInlineTokens walks the inline subtree of n and returns a flat
// list of word-sized tokens carrying their font. Each token has any
// trailing whitespace from the source attached, so adjacent tokens
// render without gaps.
func collectInlineTokens(n ast.Node, source []byte, fonts briefInlineFonts) []inlineToken {
	var tokens []inlineToken

	// Track current emphasis state by counting active wrappers. Goldmark
	// gives us properly-nested Emphasis nodes, so a counter handles
	// arbitrary nesting (***x*** parses as a bold containing an italic).
	var boldDepth, italicDepth, monoDepth int

	emit := func(text string) {
		if text == "" {
			return
		}
		font := fonts.pickFont(boldDepth > 0, italicDepth > 0, monoDepth > 0)
		// Split into whitespace-terminated tokens. Each token keeps its trailing whitespace so
		// inter-word spacing is preserved.
		for len(text) > 0 {
			// Find end of next word (run of non-space chars), then end of trailing space run.
			i := 0
			for i < len(text) && text[i] != ' ' && text[i] != '\t' && text[i] != '\n' {
				i++
			}
			j := i
			for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\n') {
				j++
			}
			tokens = append(tokens, inlineToken{text: text[:j], font: font})
			text = text[j:]
		}
	}

	_ = ast.Walk(n, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		switch node := node.(type) {
		case *ast.Text:
			if entering {
				emit(string(node.Segment.Value(source)))
				if node.HardLineBreak() {
					tokens = append(tokens, inlineToken{forceBreak: true})
				} else if node.SoftLineBreak() {
					emit(" ")
				}
			}

		case *ast.String:
			if entering {
				emit(string(node.Value))
			}

		case *ast.Emphasis:
			if entering {
				if node.Level >= 2 {
					boldDepth++
				} else {
					italicDepth++
				}
			} else {
				if node.Level >= 2 {
					boldDepth--
				} else {
					italicDepth--
				}
			}

		case *ast.CodeSpan:
			// Render the contents in monospace with no backticks.
			if entering {
				monoDepth++
			} else {
				monoDepth--
			}
		}
		return ast.WalkContinue, nil
	})

	return tokens
}

// inlineRender holds the per-paragraph result of analyzing inline content: either a flowing
// single-font string (fast path) or the per-token slice (slow path, used when the paragraph has
// emphasis or hard breaks).
type inlineRender struct {
	tokens []inlineToken // populated when fastText == "" fastText, if non-empty, is the
	// concatenation of every token's text for a paragraph that uses one font end-to-end and has no
	// forceBreak tokens.  Rendering it goes through imgui.TextUnformatted under a PushTextWrapPos —
	// one cgo call per paragraph instead of ~5 per visible word.
	fastText string
	fastFont *Font
}

// buildInlineRender runs collectInlineTokens and decides whether the paragraph qualifies for the
// single-AddText fast path.
func buildInlineRender(n ast.Node, source []byte, fonts briefInlineFonts) inlineRender {
	tokens := collectInlineTokens(n, source, fonts)
	if len(tokens) == 0 {
		return inlineRender{}
	}
	// Fast path eligibility: every token uses the same font and there is no forceBreak (hard line
	// break). In practice this matches most paragraphs in briefs.
	first := tokens[0].font
	ineligible := slices.ContainsFunc(tokens, func(tok inlineToken) bool { return tok.forceBreak || tok.font != first })
	if ineligible {
		return inlineRender{tokens: tokens}
	}
	var b strings.Builder
	for _, tok := range tokens {
		b.WriteString(tok.text)
	}
	// Trim trailing whitespace so the wrap-pos accounting and the final imgui.NewLine match the
	// slow path's appearance.
	return inlineRender{
		fastText: strings.TrimRight(b.String(), " \t\n"),
		fastFont: first,
	}
}

// renderInline renders the inline children of n. For paragraphs without emphasis, it hands the
// whole string to imgui under a PushTextWrapPos — one cgo per paragraph. Otherwise it falls back to
// the per-token loop with manual word-wrap so adjacent runs in different fonts still flow
// correctly.
func (b *Brief) renderInline(n ast.Node, source []byte, fonts briefInlineFonts, wrapWidth float32) {
	// The result is a pure function of (n, source, fonts); the AST and source
	// are stable per parse, and fonts only change on a brief reload (which
	// clears the cache via ui.inlineTokensCache = nil).
	if b.inlineTokensCache == nil {
		b.inlineTokensCache = make(map[ast.Node]inlineRender)
	}
	r, ok := b.inlineTokensCache[n]
	if !ok {
		r = buildInlineRender(n, source, fonts)
		b.inlineTokensCache[n] = r
	}

	if r.fastText != "" {
		// Fast path: single font, no hard breaks. Let imgui handle wrapping.
		startX := imgui.CursorPosX()
		PushFont(r.fastFont)
		imgui.PushTextWrapPosV(startX + wrapWidth)
		imgui.TextUnformatted(r.fastText)
		imgui.PopTextWrapPos()
		PopFont()
		return
	}

	tokens := r.tokens
	if len(tokens) == 0 {
		return
	}

	// Zero ItemSpacing inside the paragraph so wrapped lines stack at
	// exactly lineHeight (matching what imgui.Text does with its own
	// internal wrap). We pop and emit the final NewLine outside the
	// override so the gap to the next block element uses the normal
	// item spacing.
	imgui.PushStyleVarVec2(imgui.StyleVarItemSpacing, imgui.Vec2{X: 0, Y: 0})

	startX := imgui.CursorPosX()
	maxX := startX + wrapWidth
	lineEmpty := true

	for _, tok := range tokens {
		if tok.forceBreak {
			imgui.NewLine()
			imgui.SetCursorPosX(startX)
			lineEmpty = true
			continue
		}

		// Split the token into its visible word and trailing whitespace.
		word := tok.text
		k := len(word)
		for k > 0 {
			c := word[k-1]
			if c != ' ' && c != '\t' && c != '\n' {
				break
			}
			k--
		}
		visible := word[:k]
		trailing := word[k:]

		// Skip a whitespace-only token at the start of a line: nothing
		// to draw, and it would visually indent the wrapped line.
		if visible == "" && lineEmpty {
			continue
		}

		PushFont(tok.font)
		visibleW := imgui.CalcTextSize(visible).X
		PopFont()

		// Wrap before this word if it won't fit and we're not at column 0.
		if !lineEmpty && imgui.CursorPosX()+visibleW > maxX {
			imgui.NewLine()
			imgui.SetCursorPosX(startX)
			lineEmpty = true
		}

		// Draw the word, then the trailing whitespace (if any) on the
		// same line. Use SameLineV(0,0) so imgui doesn't insert its own
		// item spacing between adjacent runs.
		PushFont(tok.font)
		if visible != "" {
			imgui.TextUnformatted(visible)
			imgui.SameLineV(0, 0)
		}
		if trailing != "" {
			imgui.TextUnformatted(trailing)
			imgui.SameLineV(0, 0)
		}
		PopFont()

		lineEmpty = false
	}

	// Restore normal item spacing, then terminate the paragraph with a
	// NewLine so the next block element gets the usual vertical gap.
	imgui.PopStyleVar()
	imgui.NewLine()
}

// extractText extracts text content from a node and its children.
func extractText(n ast.Node, source []byte) string {
	var buf strings.Builder

	writeEmphasisMarker := func(level int) {
		if level == 1 {
			buf.WriteByte('*')
		} else if level == 2 {
			buf.WriteString("**")
		}
	}

	_ = ast.Walk(n, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			// Emit closing marker for emphasis nodes on the way back up.
			if emph, ok := node.(*ast.Emphasis); ok {
				writeEmphasisMarker(emph.Level)
			}
			return ast.WalkContinue, nil
		}

		switch node := node.(type) {
		case *ast.Text:
			segment := node.Segment
			buf.Write(segment.Value(source))
			if node.SoftLineBreak() {
				buf.WriteByte(' ')
			} else if node.HardLineBreak() {
				buf.WriteByte('\n')
			}

		case *ast.String:
			buf.Write(node.Value)

		case *ast.CodeBlock, *ast.FencedCodeBlock:
			// Code blocks store their content in Lines()
			lines := node.Lines()
			for i := range lines.Len() {
				line := lines.At(i)
				buf.Write(line.Value(source))
			}
			return ast.WalkSkipChildren, nil

		case *ast.CodeSpan:
			// Extract code span text
			buf.WriteByte('`')
			for c := node.FirstChild(); c != nil; c = c.NextSibling() {
				if text, ok := c.(*ast.Text); ok {
					buf.Write(text.Segment.Value(source))
				}
			}
			buf.WriteByte('`')

		case *ast.Emphasis:
			writeEmphasisMarker(node.Level)
		}

		return ast.WalkContinue, nil
	})

	return buf.String()
}
