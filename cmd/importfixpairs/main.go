// cmd/importfixpairs/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// Imports STARS DMS fix-pair adaptation dumps into a facility configuration.
// Input is the text dumps of the three DMS fix-pair windows, given in any
// order and identified by the table sections they contain:
//
//   - "Fix Pair Configurations (1 of 2)": the FIXPAIRS table (fix pairs in
//     sequential match order, with flight type and RNAV route flag)
//   - "Fix Pair Configurations (2 of 2)": the CONFIGURATION table (the
//     facility's configuration plans) and the FIXPAIRS_TCP table (the owning
//     TCP per fix pair and plan)
//   - "Fix Pair Reassignment": the FIXPAIR_REASSIGNMENT table (derived fix
//     pair rules; its columns continue in a second table joined by row)
//   - "Significant Points" (optional): the FIX table, whose adapted locations
//     resolve fixes the fix pairs reference
//
// The tables are combined into a "fix_pair_configuration" block that replaces
// any existing one in the target config's "facility_adaptations", preserving
// the rest of the file. A facility with a single configuration plan gets its
// TCPs keyed by "*" (the plan is always in effect); with several plans the
// TCPs are keyed by plan id, which must then be renamed by hand to the vice
// configuration ids the scenarios use. The FIXPAIRS table's Terminal Sector,
// From Facility, and partial-resectorization Fix Pair Id columns have no vice
// counterpart and are dropped, as are fix pairs whose TCPs are not control
// positions of the target facility.
//
// Fixes the fix pairs reference but the config doesn't adapt are resolved
// into new "significant_points" / "airports" entries where possible: from the
// significant points dump when one is given, and otherwise from the nav
// database (navaids and fixes become empty entries, which vice locates at
// load; airports get their name and location). A derived location is only
// accepted within -range nm of the facility center, guarding against a
// same-named fix elsewhere in the country. STARS-internal derived fixes
// (pseudo fixes with no real-world location) can only come from a significant
// points dump; without one they are reported for hand adaptation.
//
// After writing, the config is validated the same way vice validates it at
// load and remaining problems are reported.
//
// Must be run from the top of a vice checkout so that the resources are found.
//
// Usage:
//
//	importfixpairs [-dryrun] -config resources/configurations/ZNY/N90.json dump.txt...
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

func main() {
	configPath := flag.String("config", "", "facility configuration `file` to add the fix pairs to")
	dryRun := flag.Bool("dryrun", false, "print the generated adaptation without modifying the config")
	rangeNM := flag.Float64("range", 200, "maximum distance in `nm` from the facility center for a derived fix location")
	flag.Parse()

	if *configPath == "" || flag.NArg() == 0 {
		fmt.Fprintf(os.Stderr, "usage: importfixpairs [-dryrun] -config <config.json> <dump.txt...>\n")
		os.Exit(1)
	}

	db.InitDB()

	var sections []section
	for _, path := range flag.Args() {
		b, err := os.ReadFile(path)
		if err != nil {
			fatalf("%v", err)
		}
		sections = append(sections, parseReport(string(b))...)
	}

	adaptation, warnings, err := buildAdaptation(sections)
	if err != nil {
		fatalf("%v", err)
	}
	dumpPoints, err := parseSigPoints(sections)
	if err != nil {
		fatalf("%v", err)
	}

	contents, err := os.ReadFile(*configPath)
	if err != nil {
		fatalf("%v", err)
	}
	var fc sim.FacilityConfig
	if err := json.Unmarshal(contents, &fc); err != nil {
		fatalf("%s: %v", *configPath, err)
	}

	warnings = append(warnings, filterTCPs(adaptation, fc.ControlPositions)...)

	center, haveCenter := locate(fc.FacilityAdaptation.Center.String)
	if !haveCenter {
		warnings = append(warnings, fmt.Sprintf("config center %q not resolvable; derived fix locations are not range-checked",
			fc.FacilityAdaptation.Center.String))
	}
	sigEntries, airportEntries, resolveWarnings := resolveFixes(referencedFixes(adaptation),
		&fc.FacilityAdaptation, dumpPoints, center, haveCenter, float32(*rangeNM))
	warnings = append(warnings, resolveWarnings...)

	// Merge the resolved fixes first and splice the fix-pair block last so it
	// always lands at the head of "facility_adaptations": that keeps a re-run
	// on an already-imported config byte-identical.
	updated := contents
	if len(sigEntries) > 0 {
		if updated, err = insertIntoAdaptationMember(updated, "significant_points", sigEntries); err != nil {
			fatalf("%s: %v", *configPath, err)
		}
	}
	if len(airportEntries) > 0 {
		if updated, err = insertIntoAdaptationMember(updated, "airports", airportEntries); err != nil {
			fatalf("%s: %v", *configPath, err)
		}
	}
	updated, block, err := spliceConfig(updated, adaptation)
	if err != nil {
		fatalf("%s: %v", *configPath, err)
	}
	if !json.Valid(updated) {
		fatalf("%s: splicing produced invalid JSON; is the existing adaptation well-formed?", *configPath)
	}

	if *dryRun {
		fmt.Println(block)
		for _, member := range []struct {
			name    string
			entries []string
		}{{"significant_points", sigEntries}, {"airports", airportEntries}} {
			if len(member.entries) > 0 {
				fmt.Printf("%s:\n", member.name)
				for _, e := range member.entries {
					fmt.Printf("  %s\n", e)
				}
			}
		}
	} else {
		if err := os.WriteFile(*configPath, updated, 0o644); err != nil {
			fatalf("%s: %v", *configPath, err)
		}
		fmt.Printf("Wrote %d fix pairs (%d arrival, %d departure, %d overflight), %d reassignment rules, "+
			"%d significant points, and %d airports to %s\n",
			adaptation.total(), len(adaptation.arrival), len(adaptation.departure), len(adaptation.overflight),
			len(adaptation.reassignments), len(sigEntries), len(airportEntries), *configPath)
		warnings = append(warnings, validateConfig(*configPath, updated)...)
	}

	for _, w := range warnings {
		fmt.Printf("warning: %s\n", w)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

///////////////////////////////////////////////////////////////////////////
// Validation

// validateConfig runs the updated config through the same checks vice applies
// at load and returns the problems found. Endpoint errors are expected until
// the referenced significant points and airports are adapted.
func validateConfig(path string, contents []byte) []string {
	var e util.ErrorLogger
	for _, d := range util.FindDuplicateJSONKeys(contents) {
		e.ErrorString("duplicate JSON key %q in %s", d.Key, d.Path)
	}
	util.CheckJSON[sim.FacilityConfig](contents, &e)
	var fc sim.FacilityConfig
	if err := json.Unmarshal(contents, &fc); err != nil {
		e.Error(err)
	} else {
		fc.Finalize(path, &e)
	}
	if !e.HaveErrors() {
		return nil
	}
	// The same unresolved fix or TCP recurs in every row that references it;
	// summarize those and pass everything else through.
	unresolvedFixes := make(map[string]bool)
	unresolvedTCPs := make(map[string]bool)
	var warnings []string
	for err := range e.Errors() {
		if id, ok := errorId(err, `fix "`, `" is not an adapted significant point or airport`); ok {
			unresolvedFixes[id] = true
		} else if id, ok := errorId(err, `entry "`, `" is not an adapted significant point or airport`); ok {
			unresolvedFixes[id] = true
		} else if id, ok := errorId(err, `exit "`, `" is not an adapted significant point or airport`); ok {
			unresolvedFixes[id] = true
		} else if id, ok := errorId(err, `tcp "`, `" (plan`); ok {
			unresolvedTCPs[id] = true
		} else {
			warnings = append(warnings, err)
		}
	}
	if len(unresolvedFixes) > 0 {
		warnings = append(warnings, fmt.Sprintf(`%d fixes need "significant_points" (or "airports") entries: %s`,
			len(unresolvedFixes), strings.Join(slices.Sorted(mapKeys(unresolvedFixes)), " ")))
	}
	if len(unresolvedTCPs) > 0 {
		warnings = append(warnings, fmt.Sprintf(`%d TCPs are not in "control_positions": %s`,
			len(unresolvedTCPs), strings.Join(slices.Sorted(mapKeys(unresolvedTCPs)), " ")))
	}
	return warnings
}

// errorId extracts the quoted id from a validation message containing
// prefix<id>suffix.
func errorId(err, prefix, suffix string) (string, bool) {
	_, after, ok := strings.Cut(err, prefix)
	if !ok {
		return "", false
	}
	rest := after
	before, _, ok := strings.Cut(rest, suffix)
	if !ok {
		return "", false
	}
	return before, true
}
