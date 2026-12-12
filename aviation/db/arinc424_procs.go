// aviation/db/arinc424_procs.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// The route types of a STAR's common route and of its runway transitions
// (ARINC 424 5.7); the others are enroute transitions.
const (
	starCommonRouteTypes = "258M"
	starRunwayRouteTypes = "369S"
)

// parseSTAR assembles a STAR from its records. Their route type says which
// part of the STAR they code. The common route's transition identifier is
// no guide: it is blank when the STAR has runway transitions and otherwise
// names the runways the common route serves, ALL or RW28B, say (ARINC 424
// 5.11, notes 2 and 3).
func parseSTAR(recs []ssaRecord, navaids map[string]Navaid) *av.STAR {
	transitions := parseTransitions(recs, navaids,
		func(r ssaRecord) bool { return false },                                          // log
		func(r ssaRecord) bool { return r.continuation != '0' && r.continuation != '1' }, // skip continuation records
		func(r ssaRecord, transitions map[string]av.WaypointArray) bool { return false }) // terminate

	// A STAR's parts don't share transition identifiers, so the identifier
	// gives the route type.
	routeTypes := make(map[string]byte)
	for _, rec := range recs {
		routeTypes[rec.transition] = rec.routeType
	}

	// A runway transition for all runways continues the common route.
	isRunwayTransition := func(t string) bool { return strings.IndexByte(starRunwayRouteTypes, routeTypes[t]) != -1 }
	allRunways := func(t string) bool { return isRunwayTransition(t) && t == "ALL" }

	star := av.MakeSTAR()
	for t, wps := range transitions {
		if strings.IndexByte(starCommonRouteTypes, routeTypes[t]) != -1 {
			star.Common = wps
		}
	}
	for t, wps := range transitions {
		if !allRunways(t) {
			continue
		}
		if len(star.Common) == 0 {
			star.Common = wps
		} else if sp := spliceTransition(star.Common, wps); sp != nil {
			star.Common = sp
		}
	}
	for t, wps := range transitions {
		switch rt := routeTypes[t]; {
		case strings.IndexByte(starCommonRouteTypes, rt) != -1 || allRunways(t):
		case isRunwayTransition(t):
			rwy := cifpRunwayID(t)
			if _, ok := star.RunwayWaypoints[rwy]; ok {
				panic(string(rwy) + " runway already seen?")
			}
			star.RunwayWaypoints[rwy] = wps
		case len(star.Common) == 0:
			star.Transitions[t] = wps
		default:
			// A transition that doesn't end on the common route has no way
			// onto it.
			if sp := spliceTransition(wps, star.Common); sp != nil {
				star.Transitions[t] = sp
			}
		}
	}

	return star
}

// parseSID assembles a SID from its records. Runway transitions are keyed by
// the airport's runways; a transition coded for both parallels (RW04B)
// applies to each that has none of its own.
func parseSID(recs []ssaRecord, icao av.ICAOAirportCode, runways []av.Runway, navaids map[string]Navaid) *av.SID {
	sid := av.MakeSID()

	// Group the records by transition, in file order. The key includes the
	// route type since the common route and an enroute transition may both
	// have an empty transition identifier.
	var keys []string
	byTransition := make(map[string][]ssaRecord)
	for _, rec := range recs {
		if rec.continuation != '0' && rec.continuation != '1' {
			continue
		}
		if rec.routeType == '0' { // engine-out SID
			continue
		}
		key := string(rec.routeType) + rec.transition
		if _, ok := byTransition[key]; !ok {
			keys = append(keys, key)
		}
		byTransition[key] = append(byTransition[key], rec)
	}

	bothParallels := make(map[av.RunwayID]av.WaypointArray)
	for _, key := range keys {
		routeType, transition := key[0], key[1:]
		// ARINC 424 section 5.11. A runway-specific common route also
		// serves as the runway transition when it is the first SID segment.
		common := strings.ContainsRune("25M", rune(routeType))
		runwayTransition := strings.ContainsRune("14FT", rune(routeType)) ||
			common && strings.HasPrefix(transition, "RW")
		wps, ok := parseSIDLegs(byTransition[key], navaids, runwayTransition)
		if !ok || len(wps) == 0 {
			continue
		}

		switch {
		case runwayTransition:
			for _, rwy := range sidTransitionRunways(transition, runways) {
				r := wps.Clone()
				if r[0].Fix == "" {
					r[0].Fix = string(icao) + "-" + string(rwy.Opposite())
				}
				if strings.HasSuffix(transition, "B") {
					bothParallels[rwy] = r
				} else {
					sid.RunwayTransitions[rwy] = r
				}
			}
		case common:
			sid.Common = wps
		default:
			sid.EnrouteTransitions[transition] = wps
		}
	}
	for rwy, wps := range bothParallels {
		if _, ok := sid.RunwayTransitions[rwy]; !ok {
			sid.RunwayTransitions[rwy] = wps
		}
	}

	for name, wps := range sid.EnrouteTransitions {
		sid.EnrouteTransitions[name] = av.SpliceSIDTransition(sid.Common, wps)
	}

	return sid
}

// sidTransitionRunways returns the airport's runways a SID runway transition
// applies to: RW04L is 4L, RW04 is 4, and RW04B is each of the parallels
// 4L, 4R, and 4C.
func sidTransitionRunways(transition string, runways []av.Runway) []av.RunwayID {
	id := cifpRunwayID(transition)
	var ids []av.RunwayID
	for _, r := range runways {
		if id != "" && (r.Id == id || r.Id.ParallelTransition() == id) {
			ids = append(ids, r.Id)
		}
	}
	return ids
}

// parseSIDLegs converts the legs of one SID transition to waypoints. Legs
// that end somewhere other than a fix--a heading to an altitude, a course
// to a DME distance, a track from a fix for a distance, a heading to
// intercept a course or cross a radial, vectors--become action groups on
// the waypoint they are flown from, as does a course to a fix that the
// aircraft has to join. A runway transition's first leg is flown from the
// runway's departure end, returned as a waypoint with an empty Fix for the
// caller to name.
// Transitions with legs vice can't fly are reported as not ok.
func parseSIDLegs(recs []ssaRecord, navaids map[string]Navaid, runwayTransition bool) (wps av.WaypointArray, ok bool) {
	// from returns the waypoint the next leg is flown from.
	from := func() *av.Waypoint {
		if len(wps) == 0 {
			wps = append(wps, av.Waypoint{})
		}
		return &wps[len(wps)-1]
	}
	heading := func(rec ssaRecord, track bool) av.WaypointHeadingAction {
		return av.WaypointHeadingAction{
			Heading: parseMagneticCourse(rec.outboundMagneticCourse),
			Track:   track,
			Turn:    turnDirection(rec.turnDirection),
		}
	}
	// fromFix returns the waypoint a leg from the record's fix is flown from
	// and the track that flies it. The aircraft is at the fix if the
	// previous leg terminates there or if the transition starts there.
	// Otherwise--on the runway, or wherever a heading to an altitude
	// ended--the leg's course is the fix's radial, which it joins from
	// where it is.
	fromFix := func(rec ssaRecord) (*av.Waypoint, av.WaypointHeadingAction) {
		h := heading(rec, true)
		if n := len(wps); n > 0 && wps[n-1].Fix == rec.fix {
			return &wps[n-1], h
		} else if n == 0 && !runwayTransition {
			wps = append(wps, av.Waypoint{Fix: rec.fix})
			return &wps[0], h
		}
		h.Fix = rec.fix
		return from(), h
	}
	// radialNavaid returns the navaid whose radial a preceding VR/CR leg
	// ended on if the given course continues along it.
	radialNavaid := func(i int, course int16) string {
		if i == 0 {
			return ""
		}
		prev := recs[i-1]
		if (prev.pathAndTermination == "VR" || prev.pathAndTermination == "CR") &&
			!empty(prev.theta) && parseMagneticCourse(prev.theta) == course {
			return prev.recommendedNavaid
		}
		return ""
	}
	// joinsCourse reports whether the i'th leg's course has to be joined from
	// wherever the aircraft is rather than being flown as the direct route to
	// the fix: the leg before it ended at an altitude, a DME distance, a
	// distance flown, or a radial instead of at a fix, or it is the first leg
	// of a runway transition and so is flown from the runway. VI and CI legs
	// bring the aircraft onto the following course themselves, vectors leave
	// that to the controller, and a leg that continues the course already
	// being flown is joined already.
	joinsCourse := func(i int) bool {
		if empty(recs[i].outboundMagneticCourse) {
			return false
		}
		if i == 0 {
			return runwayTransition
		}
		prev := recs[i-1]
		switch prev.pathAndTermination {
		case "VA", "CA", "FA", "VD", "CD", "FD", "FC", "VR", "CR":
			return parseMagneticCourse(prev.outboundMagneticCourse) !=
				parseMagneticCourse(recs[i].outboundMagneticCourse)
		default:
			return false
		}
	}
	// legStart returns the waypoint the i'th record's leg is flown from and
	// the heading action that flies it, for legs that are a heading (V),
	// a course (C), or a track from a fix (F).
	legStart := func(i int) (*av.Waypoint, av.WaypointHeadingAction) {
		rec := recs[i]
		switch rec.pathAndTermination[0] {
		case 'F':
			return fromFix(rec)
		case 'C':
			h := heading(rec, true)
			h.Fix = radialNavaid(i, h.Heading)
			return from(), h
		default:
			return from(), heading(rec, false)
		}
	}
	addGroup := func(wp *av.Waypoint, group av.WaypointActionGroup) {
		wp.InitExtra().ActionGroups = append(wp.ActionGroups(), group)
	}

	// A speed limit on a leg that doesn't end at a fix applies until the
	// next fix, so it is carried to that fix's waypoint.
	var legSpeed *av.SpeedRestriction
	addFix := func(wp av.Waypoint) {
		if legSpeed != nil {
			if wp.SpeedRestriction() == nil {
				wp.SetSpeedRestriction(*legSpeed)
			}
			legSpeed = nil
		}
		wps = append(wps, wp)
	}
	noteLegSpeed := func(rec ssaRecord) {
		if sr, ok := rec.speedRestriction(); ok {
			legSpeed = &sr
		}
	}

	for i, rec := range recs {
		pt := rec.pathAndTermination
		switch pt {
		case "IF":
			switch rec.waypointDescription[0] { // 5.17
			case 'G': // the runway
				from()
			case 'A': // the airport: where a vector SID's enroute transitions begin
			default:
				// After vectors from a fix, the route may start again at
				// that fix; it is already the last waypoint.
				if n := len(wps); n > 0 && wps[n-1].Fix == rec.fix {
					break
				}
				wp, _, _ := rec.GetWaypoint()
				addFix(wp)
			}

		case "TF", "DF", "HA", "HM":
			// Holds to an altitude and manual-termination holds are flown
			// through as plain fixes.
			wp, _, _ := rec.GetWaypoint()
			wp.SetTurn(turnDirection(rec.turnDirection))
			addFix(wp)

		case "CF": // a course to a fix
			wp, _, _ := rec.GetWaypoint()
			if joinsCourse(i) {
				start, h := legStart(i)
				addGroup(start, av.WaypointActionGroup{
					Actions: av.WaypointActions{Heading: h},
					Until:   rec.courseTermination(navaids),
				})
			} else {
				wp.SetTurn(turnDirection(rec.turnDirection))
			}
			addFix(wp)

		case "AF", "RF":
			wp, arc, _ := rec.GetWaypoint()
			if n := len(wps); n > 0 {
				wps[n-1].InitExtra().Arc = arc
			}
			addFix(wp)

		case "VA", "CA", "FA": // to an altitude
			if empty(rec.alt0) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			wp, h := legStart(i)
			addGroup(wp, av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: h},
				Until:   av.WaypointActionTermination{Type: av.WaypointActionAltitude, Altitude: parseAltitude(rec.alt0), AtOrAbove: true},
			})
			noteLegSpeed(rec)

		case "VD", "CD", "FD": // to a DME distance from a navaid
			dmeFix := rec.recommendedNavaid
			if dmeFix == "" || empty(rec.routeDistance) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			wp, h := legStart(i)
			addGroup(wp, av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: h},
				Until: av.WaypointActionTermination{
					Type:        av.WaypointActionDME,
					DMEFix:      dmeFix,
					DMEDistance: float32(parseInt(rec.routeDistance)) / 10,
					AtOrAbove:   true,
				},
			})
			noteLegSpeed(rec)

		case "FC": // a track from the fix for a distance
			if empty(rec.routeDistance) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			wp, h := legStart(i)
			addGroup(wp, av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: h},
				Until: av.WaypointActionTermination{
					Type:     av.WaypointActionDistance,
					Distance: float32(parseInt(rec.routeDistance)) / 10,
				},
			})
			noteLegSpeed(rec)

		case "VI", "CI": // to intercept the following leg
			if i+1 == len(recs) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			next := recs[i+1]
			hdg := heading(rec, pt == "CI")
			if next.pathAndTermination == "IF" {
				// No course follows to intercept: the next leg starts
				// anew at its fix, so the heading is flown until the
				// controller vectors the aircraft there, as with VM.
				addGroup(from(), av.WaypointActionGroup{Actions: av.WaypointActions{Heading: hdg}})
				noteLegSpeed(rec)
				continue
			}
			if empty(next.outboundMagneticCourse) {
				return nil, false
			}
			crs := parseMagneticCourse(next.outboundMagneticCourse)
			switch next.pathAndTermination {
			case "CF": // a course to a fix
				if hdg.Heading != crs {
					// If it's parallel to the course, it's the course; direct to
					// the fix is the same thing.
					addGroup(from(), av.WaypointActionGroup{
						Actions: av.WaypointActions{Heading: hdg},
						Until:   next.courseTermination(navaids),
					})
				}
			case "FA", "FC", "FD", "FM": // a course from a fix: its radial
				// Nearly parallel to the radial, the heading might cross it
				// far away or not at all; the following leg joins the radial
				// from wherever the aircraft is anyway.
				if math.HeadingDifference(float32(hdg.Heading), float32(crs)) > 5 {
					addGroup(from(), av.WaypointActionGroup{
						Actions: av.WaypointActions{Heading: hdg},
						Until:   av.WaypointActionTermination{Type: av.WaypointActionRadial, Radial: crs, RadialFix: next.fix},
					})
				}
			default:
				return nil, false
			}
			noteLegSpeed(rec)

		case "VR", "CR": // to a radial of a navaid
			navaid := rec.recommendedNavaid
			if navaid == "" || empty(rec.theta) || empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			addGroup(from(), av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: heading(rec, pt == "CR")},
				Until: av.WaypointActionTermination{
					Type:      av.WaypointActionRadial,
					Radial:    parseMagneticCourse(rec.theta),
					RadialFix: navaid,
				},
			})
			noteLegSpeed(rec)

		case "VM", "FM": // vectors
			if empty(rec.outboundMagneticCourse) {
				return nil, false
			}
			wp, h := legStart(i)
			addGroup(wp, av.WaypointActionGroup{Actions: av.WaypointActions{Heading: h}})

		default:
			return nil, false
		}
	}

	if len(wps) > 0 && wps[0].Fix == "" && !runwayTransition {
		// Only a runway transition can start somewhere other than a fix.
		return nil, false
	}

	return wps, true
}

// spliceTransition joins a STAR or approach transition onto the common route
// at the fix the transition ends at. Each of them has a record for that fix;
// the transition's comes first, so its procedure turn and restrictions are
// kept, and the common route's fills in what it lacks, such as a speed
// limit, the arc or heading that leaves the fix, and the fix's role in the
// approach.
func spliceTransition(tr av.WaypointArray, base av.WaypointArray) av.WaypointArray {
	idx := slices.IndexFunc(base, func(wp av.Waypoint) bool { return wp.Fix == tr[len(tr)-1].Fix })
	if idx == -1 {
		return nil
	}
	return spliceTransitionAt(tr, base, idx)
}

// spliceTransitionAt joins the transition onto base at base[idx], the fix
// where the transition ends, as spliceTransition does.
func spliceTransitionAt(tr av.WaypointArray, base av.WaypointArray, idx int) av.WaypointArray {
	n := len(tr)
	tr[n-1] = tr[n-1].MergeWith(base[idx])
	return append(tr, base[idx+1:]...)
}

// fixLocation looks up a fix's location in the fixes map, falling back to navaids.
func fixLocation(name string, fixes map[string]Fix, navaids map[string]Navaid) (math.Point2LL, bool) {
	if f, ok := fixes[name]; ok {
		return f.Location, true
	}
	if n, ok := navaids[name]; ok {
		return n.Location, true
	}
	return math.Point2LL{}, false
}

// markTBarNoPT detects T-bar approach patterns and sets Entry180NoPT on
// the procedure turn of the central fix in the base transition. A T-bar
// approach has a central IF/IAF fix with an HF racetrack, flanked by two
// IAF transitions at roughly ±90° from the final approach course.
func markTBarNoPT(transitions map[string]av.WaypointArray, recs []ssaRecord, fixes map[string]Fix, navaids map[string]Navaid) {
	base := transitions[""]
	if len(base) == 0 {
		return
	}

	// Find an HF record to get the inbound course and the central fix name.
	var hfFix string
	var inboundCourse float32
	for _, rec := range recs {
		if rec.pathAndTermination == "HF" && !empty(rec.outboundMagneticCourse) {
			hfFix = rec.fix
			inboundCourse = float32(parseInt(rec.outboundMagneticCourse)) / 10
			break
		}
	}
	if hfFix == "" {
		return
	}

	// In CIFP data, T-bar approaches have:
	//   - A self-named transition (name == fix) with the HF procedure turn
	//   - The base ("") starting at the central fix (common tail)
	//   - Two flanking IAF transitions ending at the central fix
	// Find the self-named transition containing the PT.
	selfTransition := transitions[hfFix]
	if len(selfTransition) == 0 {
		return
	}
	ptIdx := -1
	for i := range selfTransition {
		if selfTransition[i].Fix == hfFix && selfTransition[i].ProcedureTurn() != nil {
			ptIdx = i
			break
		}
	}
	if ptIdx == -1 {
		return
	}

	// Count flanking transitions: named transitions (other than the self-named
	// one) whose last fix matches the central fix.
	var flankingTransitions []string
	for t, w := range util.SortedMap(transitions) {
		if t == "" || t == hfFix || len(w) == 0 {
			continue
		}
		if w[len(w)-1].Fix == hfFix {
			flankingTransitions = append(flankingTransitions, t)
		}
	}
	if len(flankingTransitions) != 2 {
		return
	}

	// Look up the central fix location.
	centralLoc, ok := fixLocation(hfFix, fixes, navaids)
	if !ok {
		return
	}

	// Check that each flanking IAF is roughly ±90° from the inbound course.
	for _, t := range flankingTransitions {
		w := transitions[t]
		flankLoc, ok := fixLocation(w[0].Fix, fixes, navaids)
		if !ok {
			return
		}
		bearing := math.Heading2LL(centralLoc, flankLoc)
		diff := math.HeadingDifference(float32(bearing), inboundCourse)
		if diff < 80 || diff > 100 {
			return
		}
	}

	// Both flanking IAFs pass; set Entry180NoPT on the self-named transition's PT.
	selfTransition[ptIdx].InitExtra().ProcedureTurn.Entry180NoPT = true
}

func parseApproach(recs []ssaRecord, fixes map[string]Fix, navaids map[string]Navaid) *av.Approach {
	transitions := parseTransitions(recs, navaids,
		func(r ssaRecord) bool { return false },                                          // log
		func(r ssaRecord) bool { return r.continuation != '0' && r.continuation != '1' }, // skip continuation records
		func(r ssaRecord, transitions map[string]av.WaypointArray) bool {
			if (r.fix == "" && len(transitions[""]) > 0) ||
				r.waypointDescription[0] == 'G' /* field 40: runway as waypoint */ {
				return true
			}
			if r.waypointDescription[3] == 'M' {
				// start of the missed approach
				return true
			}
			return false
		})

	appr := av.Approach{
		Id: tidyFAAApproachId(recs[0].id),
		// The final approach and missed approach records have the
		// minimums in their second route qualifier: S for straight-in and
		// C for circle-to-land.
		CirclingOnly: slices.ContainsFunc(recs, func(r ssaRecord) bool { return r.routeQualifier2 == 'C' }),
	}

	// The route type (ARINC 424 section 5.7) gives the approach's type and
	// the first words of its charted name.
	var kind string
	switch recs[0].id[0] {
	case 'I':
		appr.Type, kind = av.ILSApproach, "ILS"
	case 'L':
		appr.Type, kind = av.LocalizerApproach, "Localizer"
	case 'B':
		appr.Type, kind = av.LocalizerApproach, "Localizer Back Course"
	case 'X':
		appr.Type, kind = av.LDAApproach, "LDA"
	case 'R', 'H': // RNAV, RNAV (RNP)
		appr.Type, kind = av.RNAVApproach, "RNAV"
	case 'P':
		appr.Type, kind = av.RNAVApproach, "GPS"
	case 'V', 'S': // VOR, VOR with a VOR/DME or VORTAC
		appr.Type, kind = av.VORApproach, "VOR"
	case 'D':
		appr.Type, kind = av.VORApproach, "VOR DME"
	case 'N':
		appr.Type, kind = av.NDBApproach, "NDB"
	case 'Q':
		appr.Type, kind = av.NDBApproach, "NDB DME"
	default:
		return nil
	}

	// Section 5.10 puts the runway number in positions 2 and 3, its
	// designator in position 4, and a procedure variant after that. A
	// helicopter approach has three digits there, which can be a final
	// approach course instead of a runway, so it has no runway.
	id := recs[0].id
	helicopter := len(id) >= 4 && util.IsAllNumbers(id[1:4])
	if len(id) >= 3 && util.IsAllNumbers(id[1:3]) && !helicopter {
		end := 3
		if len(id) > 3 && strings.ContainsRune("LCRT", rune(id[3])) {
			end++
		}
		appr.Runway = cifpRunwayID(id[1:end])
		appr.FullName = kind + " "
		if variant := strings.TrimPrefix(id[end:], "-"); variant != "" {
			appr.FullName += variant + " "
		}
		appr.FullName += "Runway " + string(appr.Runway)
	}

	/*
		   Extract approach heading (now unused)
		for _, r := range recs {
			if r.waypointDescription[3] == 'F' &&
				strings.TrimSpace(string(r.outboundMagneticCourse)) != "" {
				hdg := parseInt(r.outboundMagneticCourse)
				appr.ApproachHeading = float32(hdg) / 10
			}
		}
	*/

	markTBarNoPT(transitions, recs, fixes, navaids)

	locate := func(fix string) (math.Point2LL, bool) { return fixLocation(fix, fixes, navaids) }
	for t := range util.SortedMap(transitions) {
		if t == "" {
			continue
		}
		if wps := joinApproachTransition(t, transitions, locate); wps != nil {
			appr.Waypoints = append(appr.Waypoints, wps)
		}
	}
	// With no transitions, or none that join it, the final segment is flown
	// alone, after vectors to it.
	if base := transitions[""]; len(appr.Waypoints) == 0 && len(base) > 0 {
		appr.Waypoints = []av.WaypointArray{base}
	}

	return &appr
}

// sameFixDistance is how close, in nm, two differently named fixes are for
// an approach transition that ends at one to join the final segment at the
// other: a navaid and the fix charted at it are surveyed apart.
const sameFixDistance = 0.3

// maxFinalCourseOffset is how far, in degrees, the bearing from the final
// segment's first fix to a station can be from the final approach course for
// the station to count as being on it.
const maxFinalCourseOffset = 10

// joinApproachTransition returns the named transition of an approach joined
// onto the approach's final segment, transitions[""], or nil if it can't be
// joined. A transition that ends where another one starts joins the final
// segment through the other.
func joinApproachTransition(name string, transitions map[string]av.WaypointArray,
	locate func(string) (math.Point2LL, bool)) av.WaypointArray {
	tr, base := transitions[name], transitions[""]
	if len(tr) == 0 || len(base) == 0 {
		return nil
	}
	if wps := joinFinalSegment(tr.Clone(), base, locate); wps != nil {
		return wps
	}
	last := tr[len(tr)-1].Fix
	for other, next := range util.SortedMap(transitions) {
		if other == "" || other == name || len(next) == 0 || next[0].Fix != last {
			continue
		}
		if wps := joinFinalSegment(next.Clone(), base, locate); wps != nil {
			return spliceTransition(tr.Clone(), wps)
		}
	}
	return nil
}

// joinFinalSegment returns the transition tr joined onto the final segment,
// or nil if it can't be joined. Usually tr ends at one of the segment's
// fixes. Otherwise it may end at a navaid charted at one of them under
// another name, where the two are joined under the segment's name. Or it may
// end with a course reversal at a station on the final approach course,
// closer to the runway than the segment's first fix. The aircraft flies
// outbound from the station, turns around beyond that fix, and flies the
// segment inbound. A procedure turn in vice returns to the fix where it is
// flown, so the turn moves to the segment's first fix.
func joinFinalSegment(tr, base av.WaypointArray, locate func(string) (math.Point2LL, bool)) av.WaypointArray {
	if wps := spliceTransition(tr, base); wps != nil {
		return wps
	}

	n := len(tr)
	p, ok := locate(tr[n-1].Fix)
	if !ok {
		return nil
	}
	if i := slices.IndexFunc(base, func(wp av.Waypoint) bool {
		q, ok := locate(wp.Fix)
		return ok && math.NMDistance2LL(p, q) < sameFixDistance
	}); i != -1 {
		wps := spliceTransitionAt(tr, base, i)
		wps[n-1].Fix = base[i].Fix
		return wps
	}

	pt := tr[n-1].ProcedureTurn()
	if pt == nil || len(base) < 2 {
		return nil
	}
	first, ok1 := locate(base[0].Fix)
	second, ok2 := locate(base[1].Fix)
	if !ok1 || !ok2 ||
		math.HeadingDifference(math.Heading2LL(first, p), math.Heading2LL(first, second)) > maxFinalCourseOffset {
		return nil
	}
	base = base.Clone()
	base[0].InitExtra().ProcedureTurn = pt
	base[0].SetFlyOver(true)
	tr[n-1].Extra.ProcedureTurn = nil
	return append(tr, base...)
}

// parseHoldingPattern extracts a holding pattern from an EP holding pattern
// record (4.1.5).
func parseHoldingPattern(line []byte) (av.Hold, bool) {
	// Ignore continuation records
	continuation := line[38]
	if continuation != '0' && continuation != '1' {
		return av.Hold{}, false
	}

	var h av.Hold

	// Fix identifier (columns 30-34)
	h.Fix = strings.TrimSpace(string(line[29:34]))
	if h.Fix == "" {
		return av.Hold{}, false
	}

	// Inbound holding course (columns 40-43)
	courseStr := string(line[39:43])
	if strings.HasSuffix(courseStr, "T") {
		// True bearing - store as-is per design decision
		// Conversion to magnetic will be done at point of use
		if !empty(line[39:42]) {
			h.InboundCourse = math.MagneticHeading(parseInt(line[39:42]))
		}
	} else if !empty(line[39:43]) {
		h.InboundCourse = math.MagneticHeading(float32(parseInt(line[39:43])) / 10.0)
	}

	// Turn direction (column 44)
	switch line[43] {
	case 'L':
		h.TurnDirection = av.TurnLeft
	case 'R':
		h.TurnDirection = av.TurnRight
	default:
		return av.Hold{}, false // Turn direction is required
	}

	// Leg length (columns 45-47) - distance based
	if !empty(line[44:47]) {
		h.LegLengthNM = float32(parseInt(line[44:47])) / 10.0
	}

	// Leg time (columns 48-49) - time based
	if !empty(line[47:49]) {
		h.LegMinutes = float32(parseInt(line[47:49])) / 10.0
	}

	// Minimum altitude (columns 50-54) and aximum altitude (columns 55-59)
	if !empty(line[49:54]) {
		h.MinimumAltitude = parseAltitude(line[49:54])
	}
	if !empty(line[54:59]) {
		h.MaximumAltitude = parseAltitude(line[54:59])
	}

	// Holding speed (columns 60-62)
	if !empty(line[59:62]) {
		h.HoldingSpeed = parseInt(line[59:62])
	}

	return h, true
}

// extractHoldsFromSSA extracts Hold records from procedure waypoints (HF, HA, HM path terminators)
// procName is the procedure identifier (e.g., "ILS06", "CAMRN5")
// procType is the procedure type (e.g., "IAP", "STAR", "SID")
func extractHoldsFromSSA(rec ssaRecord, procName, procType string) (av.Hold, bool) {
	// Only extract from HF, HA, HM path terminators
	if rec.pathAndTermination != "HF" && rec.pathAndTermination != "HA" && rec.pathAndTermination != "HM" {
		return av.Hold{}, false
	}

	var h av.Hold
	h.Fix = rec.fix
	if h.Fix == "" {
		return av.Hold{}, false
	}

	// Turn direction
	if rec.turnDirection == 'R' {
		h.TurnDirection = av.TurnRight
	} else if rec.turnDirection == 'L' {
		h.TurnDirection = av.TurnLeft
	} else {
		return av.Hold{}, false // Turn direction is required
	}

	// Inbound magnetic course (from outboundMagneticCourse field per ARINC-424)
	if !empty(rec.outboundMagneticCourse) {
		h.InboundCourse = math.MagneticHeading(float32(parseInt(rec.outboundMagneticCourse)) / 10.0)
	}

	// Leg length or leg time (from routeDistance field)
	if !empty(rec.routeDistance) {
		if rec.routeDistance[0] == 'T' {
			// Time-based: "T" followed by time in tenths of minutes
			h.LegMinutes = float32(parseInt(rec.routeDistance[1:])) / 10.0
		} else {
			// Distance-based: nautical miles in tenths
			h.LegLengthNM = float32(parseInt(rec.routeDistance)) / 10.0
		}
	}

	// Altitude restrictions
	if !empty(rec.alt0) {
		h.MinimumAltitude = parseAltitude(rec.alt0)
	}
	if !empty(rec.alt1) {
		h.MaximumAltitude = parseAltitude(rec.alt1)
	}

	// Speed restriction
	if !empty(rec.speed) {
		h.HoldingSpeed = parseInt(rec.speed)
	}

	// Set procedure association (just the name, not the type)
	if procName != "" {
		h.Procedure = procName
	}

	return h, true
}
