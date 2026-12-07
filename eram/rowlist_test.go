// eram/rowlist_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"
)

// The first row's lines that are scrolled off are dropped and the rest are
// drawn as continuation lines; MaxLines counts the lines shown.
func TestRowListSkipLines(t *testing.T) {
	ep := makeRowTestScope()
	font := ep.ERAMFont(2)
	rows := wrappingRows(2)
	l := RowList{Font: font, LineHeight: lineHeight(font), Width: float32(26) * charWidth(font),
		Rows: rows, MaxLines: 4, SkipLines: 1}
	l.Measure()

	first, second := l.wrap(rows[0]), l.wrap(rows[1])
	if len(first) != 3 || len(second) != 3 {
		t.Fatalf("rows wrapped to %q and %q; want 3 lines each", first, second)
	}
	if l.visibleCount != 2 || !l.measured[0].continued || l.measured[1].continued ||
		!slices.Equal(l.measured[0].lines, first[1:]) || !slices.Equal(l.measured[1].lines, second[:2]) {
		t.Errorf("got %d rows shown, %+v; want the last 2 lines of %q and the first 2 of %q",
			l.visibleCount, l.measured, first, second)
	}
}
