// cmd/importfixpairs/adaptation_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"strings"
	"testing"
)

func TestBuildAdaptation(t *testing.T) {
	a, warnings := testAdaptation(t)

	// Window-1 order within buckets; "~~~" becomes "*"; RNAV carried; the
	// "*"-type pair lands in all three buckets; the pair with no TCP (1004)
	// is dropped.
	wantArrival := [][2]string{{"ARD", "EWR"}, {"ARD", "*"}, {"ANY", "*"}}
	if len(a.arrival) != len(wantArrival) {
		t.Fatalf("arrival rows = %d, want %d", len(a.arrival), len(wantArrival))
	}
	for i, want := range wantArrival {
		if a.arrival[i].fixPair != want {
			t.Errorf("arrival[%d] = %v, want %v", i, a.arrival[i].fixPair, want)
		}
	}
	if !a.arrival[0].rnav || a.arrival[1].rnav {
		t.Errorf("rnav flags wrong: %v %v", a.arrival[0].rnav, a.arrival[1].rnav)
	}
	if len(a.departure) != 2 || a.departure[0].fixPair != [2]string{"JFK", "*"} || a.departure[1].fixPair != [2]string{"ANY", "*"} {
		t.Errorf("departure rows = %+v", a.departure)
	}
	if len(a.overflight) != 2 {
		t.Errorf("overflight rows = %+v", a.overflight)
	}

	// A single configuration plan keys the TCPs by "*" with no plans map.
	if a.plans != nil {
		t.Errorf("single-plan facility should have no plans map, got %v", a.plans)
	}
	if tcp := a.arrival[0].tcp["*"]; tcp != "4P" {
		t.Errorf(`arrival[0] tcp["*"] = %q, want 4P`, tcp)
	}

	// Reassignments are ordered by seq_id and joined with the continuation
	// table's columns by row; the AHO row is skipped with a warning.
	rows := a.reassignments
	if len(rows) != 2 {
		t.Fatalf("reassignment rows = %d, want 2", len(rows))
	}
	if !hasWarning(warnings, "non-TCP") {
		t.Errorf("expected a warning about the skipped AHO condition, got %v", warnings)
	}
	if rows[0].seq != 0 || rows[0].acClass != "J" || rows[0].acid != "Nd*****" ||
		rows[0].activeRunway != "22L" || rows[0].dfix1 != "AR1" || rows[0].dfix2 != "*" {
		t.Errorf("reassignment[0] = %+v", rows[0])
	}
	if rows[1].seq != 1 || rows[1].dfix1 != "AR2" || rows[1].activeRunway != "*" {
		t.Errorf("reassignment[1] = %+v", rows[1])
	}

	// The dropped pair and the referenced aircraft type class are warned about.
	if !hasWarning(warnings, "1004") || !hasWarning(warnings, "tcp_assignment_classes") {
		t.Errorf("expected warnings about dropped pair 1004 and type class J, got %v", warnings)
	}
}

func hasWarning(warnings []string, substr string) bool {
	for _, w := range warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}
