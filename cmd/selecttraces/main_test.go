// cmd/selecttraces/main_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"encoding/json"
	"testing"

	"github.com/mmp/vice/navtrace"
)

// TestPatchTrace checks that a via clearance recorded without the
// procedure's name gets an empty one, and that a patched trace and other
// commands stay as they are.
func TestPatchTrace(t *testing.T) {
	args := func(a ...string) []json.RawMessage {
		var r []json.RawMessage
		for _, s := range a {
			r = append(r, json.RawMessage(s))
		}
		return r
	}
	tr := &navtrace.Trace{Records: []navtrace.Record{
		{Command: &navtrace.Command{Name: "DescendViaSTAR", Args: args("null", `"t"`, "0")}},
		{Command: &navtrace.Command{Name: "ClimbViaSID", Args: args("10000", `"t"`, "0")}},
		{Command: &navtrace.Command{Name: "ClimbViaSID", Args: args(`"PORTE4"`, "null", `"t"`, "0")}},
		{Command: &navtrace.Command{Name: "AssignHeading", Args: args("270", "0", `"t"`)}},
		{Tick: &navtrace.Tick{}},
	}}
	patchTrace(tr)

	want := [][]string{
		{`""`, "null", `"t"`, "0"},
		{`""`, "10000", `"t"`, "0"},
		{`"PORTE4"`, "null", `"t"`, "0"},
		{"270", "0", `"t"`},
	}
	for i, w := range want {
		got := tr.Records[i].Command.Args
		if len(got) != len(w) {
			t.Fatalf("%s: got %d arguments, want %d", tr.Records[i].Command.Name, len(got), len(w))
		}
		for j := range w {
			if string(got[j]) != w[j] {
				t.Errorf("%s: argument %d is %s, want %s", tr.Records[i].Command.Name, j, got[j], w[j])
			}
		}
	}
}

// TestPatchTraceProcedureTurnAltitude checks that the fields a procedure
// turn's maneuvers no longer have are removed from the header's Nav, and
// that the rest of it stays as it was.
func TestPatchTraceProcedureTurnAltitude(t *testing.T) {
	tr := &navtrace.Trace{Header: navtrace.Header{Nav: json.RawMessage(
		`{"Heading":{"Maneuvers":[{"Heading":328.5,"AssignAltitude":null,"ClearAltitudeOnFinal":false},` +
			`{"Heading":103,"AssignAltitude":2000,"ClearAltitudeOnFinal":true}]},"Altitude":{"Assigned":3000}}`)}}
	patchTrace(tr)

	want := `{"Altitude":{"Assigned":3000},"Heading":{"Maneuvers":[{"Heading":328.5},{"Heading":103}]}}`
	if got := string(tr.Header.Nav); got != want {
		t.Errorf("patched Nav is %s, want %s", got, want)
	}
}
