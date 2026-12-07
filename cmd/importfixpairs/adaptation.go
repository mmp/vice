// cmd/importfixpairs/adaptation.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

///////////////////////////////////////////////////////////////////////////
// Semantic extraction

type fixPairRow struct {
	id         string // fixpair_id, joining the FIXPAIRS and FIXPAIRS_TCP tables
	entry      string
	exit       string
	flightType string // A | P | E | *
	rnav       bool
}

type reassignRow struct {
	seq          int
	rtype        string // TCP | AHO
	fix1, fix2   string
	lower, upper string
	acClass      string
	acid         string
	flightType   string
	activeRunway string
	dfix1, dfix2 string
}

type assignmentEntry struct {
	fixPair [2]string
	tcp     map[string]string // plan id (or "*") -> TCP
	rnav    bool
}

type adaptation struct {
	arrival, departure, overflight []assignmentEntry
	plans                          map[string]string // plan id -> name; nil for a single-plan facility
	reassignments                  []reassignRow     // ordered TCP-type rules
}

func (a *adaptation) total() int {
	return len(a.arrival) + len(a.departure) + len(a.overflight)
}

func buildAdaptation(sections []section) (*adaptation, []string, error) {
	var fixPairs []fixPairRow
	var planIds []string
	planNames := make(map[string]string)
	tcps := make(map[string]map[string]string) // fixpair_id -> plan -> TCP
	var reassign []reassignRow
	var warnings []string
	facilities := make(map[string]bool)

	for _, s := range sections {
		header, rows, err := joinedRows(s)
		if err != nil {
			return nil, nil, err
		}
		get := func(row []string, name string) string {
			i, err2 := col(header, name)
			if err2 != nil && err == nil {
				err = fmt.Errorf("section %s: %v", s.name, err2)
			}
			if err2 != nil {
				return ""
			}
			return row[i]
		}
		switch s.name {
		case "FIXPAIRS":
			for _, row := range rows {
				facilities[get(row, "Facility Id")] = true
				fixPairs = append(fixPairs, fixPairRow{
					id:         get(row, "fixpair_id"),
					entry:      wild(get(row, "Entry Fix")),
					exit:       wild(get(row, "Exit Fix")),
					flightType: wild(get(row, "Flight Type")),
					rnav:       get(row, "RNAV Route") == "Y",
				})
			}
		case "CONFIGURATION":
			for _, row := range rows {
				facilities[get(row, "Facility ID")] = true
				id := get(row, "Config ID")
				planIds = append(planIds, id)
				planNames[id] = get(row, "Config Name")
			}
		case "FIXPAIRS_TCP":
			for _, row := range rows {
				id := get(row, "fixpair_id")
				if tcps[id] == nil {
					tcps[id] = make(map[string]string)
				}
				tcps[id][get(row, "Config ID")] = get(row, "Logical TCP")
			}
		case "FIXPAIRS_RNAV":
			if len(rows) > 0 {
				warnings = append(warnings, fmt.Sprintf("FIXPAIRS_RNAV: %d RNAV delete region entries ignored (not supported)", len(rows)))
			}
		case "FIXPAIR_REASSIGNMENT":
			for _, row := range rows {
				seq, _ := strconv.Atoi(get(row, "seq_id"))
				facilities[get(row, "Terminal Area Id")] = true
				reassign = append(reassign, reassignRow{
					seq:          seq,
					rtype:        get(row, "Reassignment Type"),
					fix1:         wild(get(row, "FP-Fix 1")),
					fix2:         wild(get(row, "FP-Fix 2")),
					lower:        wild(get(row, "Lower Band")),
					upper:        wild(get(row, "Upper Band")),
					acClass:      wild(get(row, "A/C Type Class")),
					acid:         wild(get(row, "ACID")),
					flightType:   wild(get(row, "Type of Flight")),
					activeRunway: wild(get(row, "Active Runway")),
					dfix1:        wild(get(row, "Derived-Fix 1")),
					dfix2:        wild(get(row, "Derived-Fix 2")),
				})
			}
		}
		if err != nil {
			return nil, nil, err
		}
	}

	if len(fixPairs) == 0 {
		return nil, nil, fmt.Errorf("no FIXPAIRS table found in the input files")
	}
	if len(tcps) == 0 {
		return nil, nil, fmt.Errorf("no FIXPAIRS_TCP table found in the input files")
	}
	if len(facilities) > 1 {
		return nil, nil, fmt.Errorf("input mixes multiple facilities: %s", strings.Join(slices.Sorted(mapKeys(facilities)), ", "))
	}

	a := &adaptation{}

	// A single configuration plan is always in effect, so key its TCPs by "*"
	// rather than requiring a matching vice configuration id. With several
	// plans, keep the plan ids; they must be renamed to the vice
	// configuration ids the target facility's scenarios select.
	singlePlan := len(planIds) <= 1
	if !singlePlan {
		a.plans = planNames
		warnings = append(warnings, fmt.Sprintf("%d configuration plans (%s): vice requires plan ids to be "+
			`configuration ids of the target facility; rename them in "plans" and the per-row "tcp" keys`,
			len(planIds), strings.Join(planIds, ", ")))
	}

	// The FIXPAIRS table order is the sequential match order; carry it into
	// the per-flight-type tables.
	for _, fp := range fixPairs {
		planTCPs := tcps[fp.id]
		if len(planTCPs) == 0 {
			warnings = append(warnings, fmt.Sprintf("fix pair %s (%s/%s): no TCP assignment; row dropped",
				fp.id, fp.entry, fp.exit))
			continue
		}
		entry := assignmentEntry{fixPair: [2]string{fp.entry, fp.exit}, rnav: fp.rnav, tcp: make(map[string]string)}
		for plan, tcp := range planTCPs {
			if singlePlan {
				plan = "*"
			}
			entry.tcp[plan] = tcp
		}
		var buckets []*[]assignmentEntry
		switch fp.flightType {
		case "A":
			buckets = []*[]assignmentEntry{&a.arrival}
		case "P":
			buckets = []*[]assignmentEntry{&a.departure}
		case "E":
			buckets = []*[]assignmentEntry{&a.overflight}
		case "*":
			// Flight type not checked: the pair applies to all three tables.
			buckets = []*[]assignmentEntry{&a.arrival, &a.departure, &a.overflight}
		default:
			warnings = append(warnings, fmt.Sprintf("fix pair %s (%s/%s): unknown flight type %q; row dropped",
				fp.id, fp.entry, fp.exit, fp.flightType))
			continue
		}
		for _, b := range buckets {
			*b = append(*b, entry)
		}
	}

	slices.SortStableFunc(reassign, func(x, y reassignRow) int { return x.seq - y.seq })
	acClasses := make(map[string]bool)
	skippedAHO := 0
	for _, r := range reassign {
		// Only TCP-type conditions apply in vice; AHO conditions drive
		// BGS interfacility auto-handoff, which isn't modeled.
		if r.rtype != "TCP" {
			skippedAHO++
			continue
		}
		a.reassignments = append(a.reassignments, r)
		if r.acClass != "*" && r.acClass != "" {
			acClasses[r.acClass] = true
		}
	}
	if skippedAHO > 0 {
		warnings = append(warnings, fmt.Sprintf("%d non-TCP reassignment conditions skipped (auto-handoff is not modeled)", skippedAHO))
	}
	if len(acClasses) > 0 {
		warnings = append(warnings, fmt.Sprintf(`reassignment rules reference aircraft type classes (%s): define them in "tcp_assignment_classes"`,
			strings.Join(slices.Sorted(mapKeys(acClasses)), ", ")))
	}

	return a, warnings, nil
}

func mapKeys[K comparable, V any](m map[K]V) func(func(K) bool) {
	return func(yield func(K) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
