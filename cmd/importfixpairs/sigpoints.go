// cmd/importfixpairs/sigpoints.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/sim"
)

///////////////////////////////////////////////////////////////////////////
// Fix resolution

// dumpPoint is one row of a Significant Points dump's FIX table.
type dumpPoint struct {
	name        string
	shortName   string
	description string
	simOnly     bool
	location    math.Point2LL
}

// parseSigPoints extracts the FIX table of a Significant Points dump, when
// one was among the inputs.
func parseSigPoints(sections []section) ([]dumpPoint, error) {
	var pts []dumpPoint
	for _, s := range sections {
		if s.name != "FIX" {
			continue
		}
		header, rows, err := joinedRows(s)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			get := func(name string) string {
				i, err2 := col(header, name)
				if err2 != nil && err == nil {
					err = fmt.Errorf("section %s: %v", s.name, err2)
				}
				if err2 != nil {
					return ""
				}
				return row[i]
			}
			loc, ok := parseDMS(get("Latitude"), get("N/S"), get("Longitude"), get("E/W"))
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			pts = append(pts, dumpPoint{
				name:        get("Name"),
				shortName:   get("Short Name"),
				description: get("Description"),
				simOnly:     get("SIM Only") == "Y",
				location:    loc,
			})
		}
	}
	return pts, nil
}

// parseDMS converts the dumps' ddmmss latitude / dddmmss longitude columns
// and their hemisphere indicators to a position.
func parseDMS(lat, ns, lon, ew string) (math.Point2LL, bool) {
	dms := func(s string, degDigits int) (float32, bool) {
		if len(s) != degDigits+4 {
			return 0, false
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			return 0, false
		}
		deg, min, sec := v/10000, (v/100)%100, v%100
		if min >= 60 || sec >= 60 {
			return 0, false
		}
		return float32(deg) + float32(min)/60 + float32(sec)/3600, true
	}
	la, ok := dms(lat, 2)
	if !ok {
		return math.Point2LL{}, false
	}
	lo, ok := dms(lon, 3)
	if !ok {
		return math.Point2LL{}, false
	}
	if ns == "S" {
		la = -la
	}
	if ew == "W" {
		lo = -lo
	}
	return math.Point2LL{lo, la}, true
}

// filterTCPs drops TCP assignments that don't name a control position of the
// target facility, and fix pairs left with no assignment at all.
func filterTCPs(a *adaptation, positions map[sim.TCP]*av.Controller) []string {
	if len(positions) == 0 {
		return []string{`config has no "control_positions"; TCP assignments not checked`}
	}
	unknown := make(map[string]bool)
	dropped := 0
	filter := func(rows []assignmentEntry) []assignmentEntry {
		kept := rows[:0]
		for _, e := range rows {
			for plan, tcp := range e.tcp {
				if _, ok := positions[sim.TCP(tcp)]; !ok {
					unknown[tcp] = true
					delete(e.tcp, plan)
				}
			}
			if len(e.tcp) == 0 {
				dropped++
				continue
			}
			kept = append(kept, e)
		}
		return kept
	}
	a.arrival = filter(a.arrival)
	a.departure = filter(a.departure)
	a.overflight = filter(a.overflight)
	if len(unknown) == 0 {
		return nil
	}
	return []string{fmt.Sprintf(`%d TCPs are not in "control_positions" (%s); %d fix pairs dropped`,
		len(unknown), strings.Join(slices.Sorted(mapKeys(unknown)), " "), dropped)}
}

// referencedFixes returns the fix ids the adaptation references, sorted.
func referencedFixes(a *adaptation) []string {
	refs := make(map[string]bool)
	add := func(ids ...string) {
		for _, id := range ids {
			if id != "" && id != "*" {
				refs[id] = true
			}
		}
	}
	for _, rows := range [][]assignmentEntry{a.arrival, a.departure, a.overflight} {
		for _, e := range rows {
			add(e.fixPair[0], e.fixPair[1])
		}
	}
	for _, r := range a.reassignments {
		add(r.fix1, r.fix2, r.dfix1, r.dfix2)
	}
	return slices.Sorted(mapKeys(refs))
}

// locate resolves a position string or fix name via the nav database.
func locate(s string) (math.Point2LL, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return math.Point2LL{}, false
	}
	if p, err := math.ParseLatLong([]byte(s)); err == nil {
		return p, true
	}
	if n, ok := db.DB.Navaids[s]; ok {
		return n.Location, true
	}
	if ap, ok := db.DB.LookupICAOAirport(av.ICAOAirportCode(s)); ok {
		return ap.Location, true
	}
	if ap, ok := db.DB.LookupFAAAirport(av.FAAAirportCode(s)); ok {
		return ap.Location, true
	}
	if f, ok := db.DB.Fixes[s]; ok {
		return f.Location, true
	}
	return math.Point2LL{}, false
}

// lookupEitherAirportId resolves an airport id that a facility config or the
// significant points dump may write in either form.
func lookupEitherAirportId(db *db.StaticDatabase, id string) (db.Airport, bool) {
	if ap, ok := db.LookupICAOAirport(av.ICAOAirportCode(id)); ok {
		return ap, true
	}
	return db.LookupFAAAirport(av.FAAAirportCode(id))
}

// resolveFixes works out "significant_points" and "airports" entries for
// referenced fixes the config doesn't adapt: from the significant points dump
// first, then the nav database. Navaids and fixes from the database become
// empty entries whose locations vice resolves at load; airports carry their
// name and location. A derived location is accepted only within maxNM of the
// facility center so a same-named fix elsewhere in the country can't slip in.
func resolveFixes(refs []string, fa *sim.FacilityAdaptation, dump []dumpPoint,
	center math.Point2LL, haveCenter bool, maxNM float32) (sigEntries, airportEntries, warnings []string) {
	inRange := func(p math.Point2LL) bool {
		return !haveCenter || math.NMDistance2LL(center, p) <= maxNM
	}
	shortNames := make(map[string]bool)
	for _, sp := range fa.SignificantPoints {
		if sp.ShortName != "" {
			shortNames[sp.ShortName] = true
		}
	}
	adapted := func(id string) bool {
		if _, ok := fa.SignificantPoints[id]; ok && len(id) <= 3 {
			return true
		}
		if _, ok := fa.Airports[id]; ok {
			return true
		}
		return shortNames[id]
	}
	var underivable, outOfRange []string
	for _, id := range refs {
		if adapted(id) {
			continue
		}
		if pt, ok := dumpLookup(dump, id); ok {
			if !inRange(pt.location) {
				outOfRange = append(outOfRange, id)
				continue
			}
			sigEntries = append(sigEntries, formatSigPoint(pt))
		} else if db := db.DB; db == nil { // uninitialized in tests
			underivable = append(underivable, id)
		} else if n, ok := db.Navaids[id]; ok && inRange(n.Location) {
			sigEntries = append(sigEntries, jsonStr(id)+": {}")
		} else if ap, ok := lookupEitherAirportId(db, id); ok && inRange(ap.Location) {
			airportEntries = append(airportEntries, formatAirport(id, ap))
		} else if f, ok := db.Fixes[id]; ok && inRange(f.Location) {
			sigEntries = append(sigEntries, jsonStr(id)+": {}")
		} else {
			underivable = append(underivable, id)
		}
	}
	if len(outOfRange) > 0 {
		warnings = append(warnings, fmt.Sprintf("%d fixes in the significant points dump are farther than %.0f nm from the facility center and were not added: %s",
			len(outOfRange), maxNM, strings.Join(outOfRange, " ")))
	}
	if len(underivable) > 0 {
		warnings = append(warnings, fmt.Sprintf(`%d fixes have no derivable location and need "significant_points" entries by hand: %s`,
			len(underivable), strings.Join(underivable, " ")))
	}
	return sigEntries, airportEntries, warnings
}

// dumpLookup finds the dump row a fix-pair endpoint id refers to: a point
// whose (at most 3-character) name or short name is the id. Points usable
// outside the simulator are preferred.
func dumpLookup(dump []dumpPoint, id string) (dumpPoint, bool) {
	var best dumpPoint
	found := false
	for _, pt := range dump {
		if (len(pt.name) <= 3 && pt.name == id) || pt.shortName == id {
			if !found || (best.simOnly && !pt.simOnly) {
				best, found = pt, true
			}
		}
	}
	return best, found
}

func formatSigPoint(pt dumpPoint) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s: {", jsonStr(pt.name))
	if pt.shortName != "" {
		fmt.Fprintf(&sb, "\"short_name\": %s, ", jsonStr(pt.shortName))
	}
	if pt.description != "" {
		fmt.Fprintf(&sb, "\"description\": %s, ", jsonStr(pt.description))
	}
	fmt.Fprintf(&sb, "\"location\": %s}", jsonStr(pt.location.DMSString()))
	return sb.String()
}

func formatAirport(id string, ap db.Airport) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s: {", jsonStr(id))
	if ap.Name != "" {
		fmt.Fprintf(&sb, "\"name\": %s, ", jsonStr(ap.Name))
	}
	fmt.Fprintf(&sb, "\"location\": %s}", jsonStr(ap.Location.DMSString()))
	return sb.String()
}
