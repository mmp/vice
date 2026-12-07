// cmd/importfixpairs/format.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

///////////////////////////////////////////////////////////////////////////
// JSON generation

// formatAdaptation renders the "fix_pair_configuration" member with the given
// base indentation (the member indent inside "facility_adaptations"), without
// a trailing comma or newline.
func formatAdaptation(a *adaptation, indent string) string {
	var sb strings.Builder
	in2, in3, in4 := indent+"  ", indent+"    ", indent+"      "

	fmt.Fprintf(&sb, "%s\"fix_pair_configuration\": {\n", indent)
	if len(a.plans) > 0 {
		fmt.Fprintf(&sb, "%s\"plans\": {\n", in2)
		for i, id := range slices.Sorted(mapKeys(a.plans)) {
			fmt.Fprintf(&sb, "%s%s: %s%s\n", in3, jsonStr(id), jsonStr(a.plans[id]), comma(i < len(a.plans)-1))
		}
		fmt.Fprintf(&sb, "%s},\n", in2)
	}
	if len(a.reassignments) > 0 {
		fmt.Fprintf(&sb, "%s\"fix_pair_reassignment\": [\n", in2)
		for i, r := range a.reassignments {
			fmt.Fprintf(&sb, "%s%s%s\n", in3, formatReassignment(r), comma(i < len(a.reassignments)-1))
		}
		fmt.Fprintf(&sb, "%s],\n", in2)
	}
	fmt.Fprintf(&sb, "%s\"fix_pair_assignments\": {\n", in2)
	buckets := []struct {
		name string
		rows []assignmentEntry
	}{{"arrival", a.arrival}, {"departure", a.departure}, {"overflight", a.overflight}}
	buckets = slices.DeleteFunc(buckets, func(b struct {
		name string
		rows []assignmentEntry
	}) bool {
		return len(b.rows) == 0
	})
	for bi, b := range buckets {
		fmt.Fprintf(&sb, "%s%s: [\n", in3, jsonStr(b.name))
		for i, row := range b.rows {
			fmt.Fprintf(&sb, "%s%s%s\n", in4, formatAssignment(row), comma(i < len(b.rows)-1))
		}
		fmt.Fprintf(&sb, "%s]%s\n", in3, comma(bi < len(buckets)-1))
	}
	fmt.Fprintf(&sb, "%s}\n", in2)
	fmt.Fprintf(&sb, "%s}", indent)
	return sb.String()
}

func formatAssignment(e assignmentEntry) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "{\"fix_pair\": [%s, %s], \"tcp\": {", jsonStr(e.fixPair[0]), jsonStr(e.fixPair[1]))
	for i, plan := range slices.Sorted(mapKeys(e.tcp)) {
		fmt.Fprintf(&sb, "%s%s: %s", comma(i > 0)+ifStr(i > 0, " "), jsonStr(plan), jsonStr(e.tcp[plan]))
	}
	sb.WriteString("}")
	if e.rnav {
		sb.WriteString(", \"rnav\": true")
	}
	sb.WriteString("}")
	return sb.String()
}

// formatReassignment renders one reassignment rule, omitting any-valued
// criteria so the adaptation reads like the meaningful subset.
func formatReassignment(r reassignRow) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "{\"fp_fix_pair\": [%s, %s]", jsonStr(r.fix1), jsonStr(r.fix2))
	if bands := formatLevelBand(r.lower, r.upper); bands != "" {
		fmt.Fprintf(&sb, ", \"alt_bands\": %s", bands)
	}
	if r.acClass != "*" && r.acClass != "" {
		fmt.Fprintf(&sb, ", \"ac_type\": %s", jsonStr(r.acClass))
	}
	if r.acid != "*" && r.acid != "" {
		fmt.Fprintf(&sb, ", \"acid\": %s", jsonStr(r.acid))
	}
	if r.flightType != "*" && r.flightType != "" {
		fmt.Fprintf(&sb, ", \"type_of_flight\": %s", jsonStr(r.flightType))
	}
	if r.activeRunway != "*" && r.activeRunway != "" {
		fmt.Fprintf(&sb, ", \"active_runway\": %s", jsonStr(r.activeRunway))
	}
	fmt.Fprintf(&sb, ", \"derived_fix_pair\": [%s, %s]}", jsonStr(r.dfix1), jsonStr(r.dfix2))
	return sb.String()
}

// formatLevelBand renders a Lower/Upper Band pair: "" for any (omitted),
// "VFR"/"OTP" for the altitude codes, or a [lo, hi] range in hundreds of
// feet. A blank upper bound with a numeric lower means an exact level.
func formatLevelBand(lower, upper string) string {
	switch lower {
	case "", "*":
		return ""
	case "VFR", "OTP":
		return jsonStr(lower)
	}
	lo, err := strconv.Atoi(lower)
	if err != nil {
		return jsonStr(lower) // let config validation report it
	}
	hi := lo
	if upper != "" && upper != "*" {
		if h, err := strconv.Atoi(upper); err == nil {
			hi = h
		}
	}
	return fmt.Sprintf("[%d, %d]", lo, hi)
}

func jsonStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func comma(b bool) string {
	return ifStr(b, ",")
}

func ifStr(b bool, s string) string {
	if b {
		return s
	}
	return ""
}
