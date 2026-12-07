// cmd/importfixpairs/parse.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"slices"
	"strings"
)

///////////////////////////////////////////////////////////////////////////
// Report parsing

// A DMS dump is a series of sections, each introduced by a
// "******* NAME *******" banner and holding one or more pipe-delimited
// tables. A table starts with a header row whose first cell is "#."; when a
// section's columns don't fit one table, they continue in a second table
// whose rows correspond one-to-one with the first's.
type table struct {
	header []string
	rows   [][]string
}

type section struct {
	name   string
	tables []table
}

func parseReport(text string) []section {
	var sections []section
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		if name, ok := sectionBanner(line); ok {
			sections = append(sections, section{name: name})
			continue
		}
		if !strings.HasPrefix(line, "|") || len(sections) == 0 {
			continue
		}
		cells := splitRow(line)
		s := &sections[len(sections)-1]
		if len(cells) > 0 && cells[0] == "#." {
			s.tables = append(s.tables, table{header: cells})
		} else if len(s.tables) > 0 && !allBlank(cells) {
			t := &s.tables[len(s.tables)-1]
			t.rows = append(t.rows, cells)
		}
	}
	return sections
}

// sectionBanner matches "******* NAME *******" lines.
func sectionBanner(line string) (string, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "*******") || !strings.HasSuffix(line, "*******") {
		return "", false
	}
	name := strings.TrimSpace(strings.Trim(line, "*"))
	return name, name != ""
}

func splitRow(line string) []string {
	cells := strings.Split(strings.Trim(line, "|"), "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

func allBlank(cells []string) bool {
	return !slices.ContainsFunc(cells, func(s string) bool { return s != "" })
}

// joinedRows combines a section's tables into one set of rows: a single table
// is returned as-is, and a continuation table contributes additional columns
// to the corresponding row of the first.
func joinedRows(s section) (header []string, rows [][]string, err error) {
	if len(s.tables) == 0 {
		return nil, nil, fmt.Errorf("section %s: no tables", s.name)
	}
	header = s.tables[0].header
	rows = s.tables[0].rows
	for _, t := range s.tables[1:] {
		if len(t.rows) != len(rows) {
			return nil, nil, fmt.Errorf("section %s: continuation table has %d rows, want %d",
				s.name, len(t.rows), len(rows))
		}
		header = append(header, t.header...)
		for i := range rows {
			rows[i] = append(rows[i], t.rows[i]...)
		}
	}
	return header, rows, nil
}

// col returns the index of the named column. Header cells may be truncated to
// the column width, so a header that is a prefix of the requested name also
// matches.
func col(header []string, name string) (int, error) {
	for i, h := range header {
		if h == name || (h != "" && strings.HasPrefix(name, h)) {
			return i, nil
		}
	}
	return 0, fmt.Errorf("column %q not found in header %v", name, header)
}

// wild maps the dumps' "~~~" any-value marker to our "*".
func wild(s string) string {
	if s == "~~~" {
		return "*"
	}
	return s
}
