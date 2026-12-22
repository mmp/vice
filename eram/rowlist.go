// eram/rowlist.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"strings"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// RowList — vertical-stack layout helper for a View body

// RowList is package-internal. applyRowSource constructs one per column,
// calls Measure to learn the body height, then Draw / TextExtents during
// the View's Body callback.
type RowList struct {
	Font       *renderer.Font
	LineHeight float32

	TopPad    float32 // above each row's content
	BottomGap float32 // below each row's content

	// List-level padding applied once at the top/bottom of the whole list
	// (in addition to per-row TopPad/BottomGap).
	ListTopPad    float32
	ListBottomPad float32

	// Width is the wrap width for body text and is also the assumed render
	// width — Draw uses the body extent for placement but expects its width
	// to match this value.
	Width float32

	// BadgeColumn is the width of the badge column at the left of the
	// list, if it reserves one: the rows' text starts after it whether or
	// not they have badges.
	BadgeColumn float32

	Rows []Row

	// MaxLines caps the total wrapped body lines rendered. The last visible
	// row is truncated mid-content if needed; subsequent rows are dropped.
	// 0 = unlimited.
	MaxLines int

	// SkipLines is the number of the first row's wrapped body lines that
	// are scrolled off the top. The row's badge, label, and AfterDraw
	// belong to its first line and go with it.
	SkipLines int

	// HighlightColor is the fill drawn behind rows with Row.Toggled=true
	// (multi-row toggle highlight, e.g. check list views). Independent of
	// Row.Selected.
	HighlightColor renderer.RGB

	// Populated by Measure.
	measured     []measuredRow
	visibleCount int
}

type measuredRow struct {
	lines     []string // wrapped body; empty if Centered or no Body
	height    float32
	continued bool // the row's first line is scrolled off
}

// labelGapChars is the gap between a row's label and the start of its body
// text, in font characters.
const labelGapChars = 3

// bodyAvailChars returns the body wrap widths in characters for the first
// line (after badge + label + label gap) and continuation lines (after badge
// only).
func (l *RowList) bodyAvailChars(r Row) (firstChars, contChars int) {
	cw := charWidth(l.Font)
	leadingPx := max(float32(titleBarButtonPad), l.BadgeColumn)
	if r.Badge != nil {
		leadingPx = r.Badge.Width + rowBadgeGap
	}
	contChars = int((l.Width - leadingPx - titleBarButtonPad) / cw)
	firstChars = contChars
	if r.Label != "" {
		firstChars -= len(r.Label) + labelGapChars
	}
	return
}

// wrap returns r's body word-wrapped to fit Width, or nil if r is Centered
// or has no Body.
func (l *RowList) wrap(r Row) []string {
	if r.Centered || r.Body == "" {
		return nil
	}
	firstChars, contChars := l.bodyAvailChars(r)
	if lines := wrapWords(r.Body, firstChars, contChars); len(lines) > 0 {
		return lines
	}
	return []string{r.Body}
}

// lineCount returns the number of lines r takes; a spacer takes none.
func (l *RowList) lineCount(r Row) int {
	if r.SpacerHeight > 0 {
		return 0
	}
	return max(len(l.wrap(r)), 1)
}

// Measure pre-wraps each row's body to fit Width and returns the height of
// the visible portion (after SkipLines and MaxLines truncation). Must be
// called before Draw / TextExtents.
func (l *RowList) Measure() float32 {
	l.measured = make([]measuredRow, len(l.Rows))
	for i, r := range l.Rows {
		if r.SpacerHeight > 0 {
			l.measured[i].height = r.SpacerHeight
			continue
		}
		lines := l.wrap(r)
		if i == 0 && l.SkipLines > 0 {
			lines = lines[l.SkipLines:]
			l.measured[i].continued = true
		}
		l.measured[i].lines = lines
		l.measured[i].height = l.TopPad + float32(max(len(lines), 1))*l.LineHeight + l.BottomGap
	}

	// Truncate at MaxLines wrapped body lines (spacers are free).
	l.visibleCount = len(l.Rows)
	if l.MaxLines > 0 {
		used := 0
		for i, m := range l.measured {
			if l.Rows[i].SpacerHeight > 0 {
				continue
			}
			n := max(len(m.lines), 1)
			if used+n <= l.MaxLines {
				used += n
				continue
			}
			keep := l.MaxLines - used
			if keep <= 0 {
				l.visibleCount = i
				break
			}
			if len(m.lines) > keep {
				l.measured[i].lines = m.lines[:keep]
			}
			l.measured[i].height = l.TopPad + float32(keep)*l.LineHeight + l.BottomGap
			l.visibleCount = i + 1
			break
		}
	}

	return util.ReduceSlice(l.measured[:l.visibleCount], l.ListTopPad+l.ListBottomPad,
		func(m measuredRow, h float32) float32 { return h + m.height })
}

// iterRows walks the visible rows top-down, computing each row's full
// extent (full body width × row height) and invoking fn.
func (l *RowList) iterRows(body math.Extent2D, fn func(i int, m measuredRow, ext math.Extent2D)) {
	rowTop := body.P1[1] - l.ListTopPad
	for i := range l.visibleCount {
		m := l.measured[i]
		rowBottom := rowTop - m.height
		fn(i, m, math.Extent2D{
			P0: [2]float32{body.P0[0], rowBottom},
			P1: [2]float32{body.P1[0], rowTop},
		})
		rowTop = rowBottom
	}
}

// rowContentLayout returns the x positions for a non-Centered, non-Spacer
// row: labelX is where the label / continuation body lines start, after
// the row's badge or the list's badge column; bodyX is where the first
// wrapped body line starts (after the label and label-gap, if any).
func (l *RowList) rowContentLayout(r Row, body math.Extent2D) (labelX, bodyX float32) {
	switch {
	case r.Badge != nil:
		labelX = body.P0[0] + r.Badge.Width + 2*titleBarButtonPad
	case l.BadgeColumn > 0:
		labelX = body.P0[0] + l.BadgeColumn
	default:
		labelX = body.P0[0] + titleBarButtonPad
	}
	bodyX = labelX
	if r.Label != "" {
		bodyX += float32(len(r.Label)+labelGapChars) * charWidth(l.Font)
	}
	return
}

// forBodyTextBits invokes fn(string, position) for each rendered text span
// (label + each wrapped body line) in row r.
func (l *RowList) forBodyTextBits(r Row, m measuredRow, labelX, bodyX, baseY float32, fn func(s string, pos [2]float32)) {
	if r.Label != "" && !m.continued {
		fn(r.Label, [2]float32{labelX, baseY})
	}
	for j, line := range m.lines {
		lx := bodyX
		if j > 0 || m.continued {
			lx = labelX
		}
		fn(line, [2]float32{lx, baseY - float32(j)*l.LineHeight})
	}
}

// inkUnionOf returns the bounding box of all the ink forBodyTextBits would
// render for row r, in window coords.
func (l *RowList) inkUnionOf(r Row, m measuredRow, labelX, bodyX, baseY float32) math.Extent2D {
	inkUnion := math.EmptyExtent2D()
	l.forBodyTextBits(r, m, labelX, bodyX, baseY, func(s string, pos [2]float32) {
		ink := l.Font.InkBounds(s, 0)
		if ink.IsEmpty() {
			return
		}
		inkUnion = inkUnion.Union(ink.Offset(pos))
	})
	return inkUnion
}

// Draw renders the visible rows into body. Measure must have been called
// first.
func (l *RowList) Draw(body math.Extent2D, b *ViewBuilders) {
	if l.measured == nil {
		panic("RowList.Draw: Measure must be called first")
	}
	by := cellHeight(l.Font)
	// lineSlack centers each text line in its line cell so the rendered
	// text has equal slack above and below.
	lineSlack := (l.LineHeight - by) / 2

	l.iterRows(body, func(i int, m measuredRow, rowExt math.Extent2D) {
		r := l.Rows[i]
		if r.SpacerHeight > 0 {
			return
		}
		if r.Badge != nil && !m.continued {
			e := l.badgeExtent(r.Badge, rowExt)
			addQuad(b.Trid, e, r.Badge.Border)
			addQuad(b.Trid, e.Expand(-1), r.Badge.Fill)
		}
		contentTop := rowExt.P1[1] - l.TopPad
		style := renderer.TextStyle{Font: l.Font, Color: r.Color}

		if r.Centered {
			tw := float32(len(r.Label)) * charWidth(l.Font)
			x := body.P0[0] + (body.Width()-tw)/2
			y := contentTop - lineSlack
			b.Td.AddText(r.Label, [2]float32{x, y}, style)
			if r.AfterDraw != nil {
				r.AfterDraw(rowExt, [2]float32{x, y}, b)
			}
			return
		}

		baseY := contentTop - lineSlack
		labelX, bodyX := l.rowContentLayout(r, body)

		// Toggle highlight: a clean bar across the full row extent, drawn
		// behind text. Independent of selection — text color stays as-is.
		if r.Toggled && l.HighlightColor != (renderer.RGB{}) {
			addQuad(b.Trid, rowExt, l.HighlightColor)
		}

		// Selection highlight is drawn behind the text, so compute the
		// tight ink box first and recolor style before the draw pass.
		if r.Selected {
			ink := l.inkUnionOf(r, m, labelX, bodyX, baseY)
			if !ink.IsEmpty() {
				addQuad(b.Trid, ink.Expand(1), colors.popup.backgroundGrey)
				style.Color = colors.popup.backgroundBlack
			}
		}

		l.forBodyTextBits(r, m, labelX, bodyX, baseY, func(s string, pos [2]float32) {
			b.Td.AddText(s, pos, style)
		})
		if r.AfterDraw != nil && !m.continued {
			r.AfterDraw(rowExt, [2]float32{labelX, baseY}, b)
		}
	})
}

// badgeExtent returns where a badge goes on the row with extent rowExt:
// at its left, centered vertically on its first line's "0" glyph ink. At
// larger fonts the layout cell has noticeably more space below the glyph
// than the badge does, so it is aligned to the ink rather than the cell.
func (l *RowList) badgeExtent(badge *Badge, rowExt math.Extent2D) math.Extent2D {
	lineSlack := (l.LineHeight - cellHeight(l.Font)) / 2
	ink := l.Font.InkBounds("0", 0)
	y := rowExt.P1[1] - l.TopPad - lineSlack + (ink.P0[1]+ink.P1[1])/2
	x := rowExt.P0[0] + titleBarButtonPad
	return math.Extent2D{
		P0: [2]float32{x, y - badge.Height/2},
		P1: [2]float32{x + badge.Width, y + badge.Height/2},
	}
}

// wrapWords word-wraps text so the first line fits firstChars and continuation
// lines fit contChars. ERAM uses fixed-width fonts, so char count == pixel
// width / charWidth. Splits on whitespace; runs of multiple spaces collapse
// to one space between words. ASCII only.
func wrapWords(text string, firstChars, contChars int) []string {
	var lines []string
	var cur string
	isFirst := true
	for word := range strings.FieldsSeq(text) {
		avail := firstChars
		if !isFirst {
			avail = contChars
		}
		test := cur
		if test != "" {
			test += " "
		}
		test += word
		if len(test) > avail && cur != "" {
			lines = append(lines, cur)
			cur = word
			isFirst = false
		} else {
			cur = test
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}
