// aviation/db/arinc424_ssa.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

type ssaRecord struct {
	icao                   string
	id                     string
	routeType              byte
	transition             string
	fix                    string
	fixRegion              string // 5.14
	fixSection             string // 5.4 and 5.5: "DB" for an enroute NDB, "PN" for a terminal one
	turnDirectionValid     byte
	pathAndTermination     string
	waypointDescription    []byte
	continuation           byte
	turnDirection          byte
	recommendedNavaid      string
	navaidRegion           string
	navaidSection          string
	arcRadius              []byte
	theta                  []byte
	rho                    []byte
	outboundMagneticCourse []byte
	routeDistance          []byte
	altDescrip             byte
	alt0, alt1             []byte
	speed                  []byte
	centerFix              []byte
	speedLimitType         byte
	routeQualifier2        byte
}

func (r ssaRecord) Print() {
	fmt.Printf("icao %s id %s fix %5s.%5s %s desc [%s] alt %s/%s[%c] speed %s[%c] turn valid [%c] arc %s dist %s "+
		"center fix %s rho %s outbound mag %s recommended navaid %s\n",
		r.icao, r.id, r.fix, r.transition, string(r.pathAndTermination), string(r.waypointDescription),
		string(r.alt0), string(r.alt1), r.altDescrip, string(r.speed), r.speedLimitType,
		r.turnDirectionValid, string(r.arcRadius), string(r.routeDistance), string(r.centerFix),
		string(r.rho), string(r.outboundMagneticCourse), r.recommendedNavaid)
}

func parseSSA(line []byte) ssaRecord {
	return ssaRecord{
		icao:                   string(line[6:10]),
		id:                     strings.TrimSpace(string(line[13:19])),
		routeType:              line[19], // 5.7
		continuation:           line[38],
		transition:             strings.TrimSpace(string(line[20:25])),
		fix:                    strings.TrimSpace(string(line[29:34])),
		fixRegion:              string(line[34:36]),
		fixSection:             string(line[36:38]),
		waypointDescription:    line[39:43],
		turnDirectionValid:     line[49],
		pathAndTermination:     string(line[47:49]), // 5.21, p188
		turnDirection:          line[43],
		recommendedNavaid:      strings.TrimSpace(string(line[50:54])),
		navaidRegion:           string(line[54:56]),
		navaidSection:          string(line[78:80]),
		arcRadius:              line[56:62],
		theta:                  line[62:66], // 5.24: the radial of the recommended navaid
		rho:                    line[66:70],
		outboundMagneticCourse: line[70:74],
		routeDistance:          line[74:78],
		altDescrip:             line[82], // sec 5.29
		alt0:                   line[84:89],
		alt1:                   line[89:94],
		speed:                  line[99:102],
		centerFix:              line[106:111],
		speedLimitType:         line[117], // 5.261
		routeQualifier2:        line[119], // 5.7
	}
}

// compassLocator is an NDB with a one- or two-letter identifier, almost
// always a compass locator at an outer marker. Its identifier repeats across
// the country, so vice refers to it by its name, which is the name of the
// fix it is charted at.
type compassLocator struct {
	name     string
	location math.Point2LL
}

// compassLocatorKey is how a procedure record identifies a compass locator:
// a terminal NDB (section PN) by its airport and an enroute NDB (DB) by its
// ICAO region.
type compassLocatorKey struct {
	terminal bool
	scope    string
	id       string
}

// readCompassLocators returns the compass locators among the CIFP's NDB
// records. A locator whose name is not one word cannot be a fix name, so it
// is left out.
func readCompassLocators(data []byte) map[compassLocatorKey]compassLocator {
	locators := make(map[compassLocatorKey]compassLocator)
	for line := range bytes.Lines(data) {
		if len(line) < 123 || line[0] != 'S' || string(line[4:6]) != "DB" && string(line[4:6]) != "PN" {
			continue
		}
		if line[21] != '0' && line[21] != '1' {
			continue
		}
		id := strings.TrimSpace(string(line[13:17]))
		name := strings.TrimSpace(string(line[93:123]))
		if len(id) > 2 || name == "" || !util.IsAllLetters(name) || empty(line[32:51]) {
			continue
		}
		key := compassLocatorKey{terminal: line[4] == 'P', scope: string(line[19:21]), id: id}
		if key.terminal {
			key.scope = strings.TrimSpace(string(line[6:10]))
		}
		locators[key] = compassLocator{name: name, location: parseLatLong(line[32:41], line[41:51])}
	}
	return locators
}

// lookupCompassLocator returns the compass locator that a record of a
// procedure at the airport refers to by identifier, region, and section, if
// the identifier is one.
func lookupCompassLocator(locators map[compassLocatorKey]compassLocator, icao, id, region, section string) (compassLocator, bool) {
	if len(id) == 0 || len(id) > 2 {
		return compassLocator{}, false
	}
	key := compassLocatorKey{scope: region, id: id}
	if section == "PN" {
		key = compassLocatorKey{terminal: true, scope: strings.TrimSpace(icao), id: id}
	}
	l, ok := locators[key]
	return l, ok
}

// speedRestriction returns the record's speed limit, if it has one. 5.72, 5.261
func (r ssaRecord) speedRestriction() (av.SpeedRestriction, bool) {
	if empty(r.speed) {
		return av.SpeedRestriction{}, false
	}
	speed := float32(parseInt(r.speed))
	switch r.speedLimitType {
	case '+':
		return av.MakeAtOrAboveSpeedRestriction(speed), true
	case '-':
		return av.MakeAtOrBelowSpeedRestriction(speed), true
	default:
		return av.MakeAtSpeedRestriction(speed), true
	}
}

// courseTermination returns the trigger for a heading flown until the
// record's course to its fix is intercepted. A leg whose bearing from its
// recommended VHF navaid (theta) is its course, or the reciprocal of it,
// lies along that navaid's radial: the radial names the line, which is
// referenced to the station's declination rather than the local variation,
// and the fix the leg leads to gives the direction along it.
func (r ssaRecord) courseTermination(navaids map[string]Navaid) av.WaypointActionTermination {
	crs := parseMagneticCourse(r.outboundMagneticCourse)
	navaid := r.recommendedNavaid
	if n, ok := navaids[navaid]; ok && n.HasDeclination && !empty(r.theta) {
		opposite := crs + 180
		if opposite > 360 {
			opposite -= 360
		}
		if theta := parseMagneticCourse(r.theta); theta == crs || theta == opposite {
			return av.WaypointActionTermination{Type: av.WaypointActionCourse, Course: theta, CourseFix: navaid}
		}
	}
	return av.WaypointActionTermination{Type: av.WaypointActionCourse, Course: crs}
}

func turnDirection(td byte) av.TurnDirection {
	switch td {
	case 'L':
		return av.TurnLeft
	case 'R':
		return av.TurnRight
	default:
		return av.TurnClosest
	}
}

func turnDirectionToArcDirection(td byte) av.DMEArcDirection {
	switch td {
	case 'R':
		return av.DMEArcDirectionClockwise
	case 'L':
		return av.DMEArcDirectionCounterClockwise
	default:
		return av.DMEArcDirectionUnset
	}
}

func (r *ssaRecord) GetWaypoint() (wp av.Waypoint, arc *av.DMEArc, ok bool) {
	switch string(r.pathAndTermination) {
	case "FM", "VM":
		// these are headings off of the previous waypoint
		panic("shouldn't call GetWaypoint on FM Or VM record")

	case "AF", "RF": // arcs
		break

	case "HF", "PI": // procedure turns
		break

	case "IF", "TF": // initial fix, direct to fix
		break

	case "CF": // course to fix; direct unless the aircraft has to join the course
		break

	case "DF": // direct to fix from unspecified point
		break

	case "FC": // track from the fix for a distance
		break

	case "CI": // course to intercept; no fix, handled in parseTransitions
		ok = false
		return

	default:
		/*
			r.Print()
			panic(string(r.pathAndTermination) + ": unexpected pathAndTermination")
		*/
	}

	var alt0, alt1 int
	if !empty(r.alt0) {
		alt0 = parseAltitude(r.alt0)
	}
	if !empty(r.alt1) {
		alt1 = parseAltitude(r.alt1)
	}

	ok = true
	wp = av.Waypoint{Fix: r.fix}
	if sr, ok := r.speedRestriction(); ok {
		wp.SetSpeedRestriction(sr)
	}
	// 5.17: B is a fly-over waypoint that ends a route type or approach
	// transition; Y is any other.
	if r.waypointDescription[1] == 'Y' || r.waypointDescription[1] == 'B' {
		wp.SetFlyOver(true)
	}
	if r.waypointDescription[3] == 'A' || r.waypointDescription[3] == 'C' || r.waypointDescription[3] == 'D' {
		wp.SetIAF(true)
	}
	if r.waypointDescription[3] == 'B' || r.waypointDescription[3] == 'I' {
		wp.SetIF(true)
	}
	if r.waypointDescription[3] == 'F' {
		wp.SetFAF(true)
	}
	if alt0 != 0 || alt1 != 0 {
		switch r.altDescrip { // 5.29
		case ' ', '@':
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(alt0)))
		case '+':
			wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt0)))
		case '-':
			wp.SetAltitudeRestriction(av.MakeAtOrBelowAltitudeRestriction(float32(alt0)))
		case 'B': // "At or above to at or below"; The higher value will always appear first.
			wp.SetAltitudeRestriction(av.MakeRangeAltitudeRestriction(float32(alt1) /* low */, float32(alt0) /* high */))
		case 'C': // 'at or above' in second; SIDs only
			wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt1)))
		case 'G', 'I':
			// glideslope alt in second, 'at' in first
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(alt0)))
		case 'H', 'J':
			// glideslope alt in second, 'at or above' in first
			wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt0)))
		case 'V':
			// coded vertical angle alt in second, 'at or above' in first
			wp.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(float32(alt0)))
		case 'X':
			// coded vertical angle alt in second, 'at' in first
			wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(alt0)))
		case 'Y':
			// coded vertical angle alt in second, 'at or below' in first
			wp.SetAltitudeRestriction(av.MakeAtOrBelowAltitudeRestriction(float32(alt0)))
		default:
			panic("unexpected altitude description: " + string(r.altDescrip))
		}
	}

	switch r.pathAndTermination {
	case "AF": // arc to fix. w.r.t. a NAVAID
		arc = &av.DMEArc{
			Fix:       r.recommendedNavaid,
			Radius:    float32(parseInt(r.rho)) / 10,
			Direction: turnDirectionToArcDirection(r.turnDirection),
		}

	case "RF": // constant radius arc
		// The CIFP gives the arc's center fix and radius directly; radius is
		// in nautical miles with three decimal places, decimal point removed.
		arc = &av.DMEArc{
			Fix:       strings.TrimSpace(string(r.centerFix)),
			Radius:    float32(parseInt(r.arcRadius)) / 1000,
			Direction: turnDirectionToArcDirection(r.turnDirection),
		}

	case "HF", "PI": // procedure turns
		if alt0 == 0 {
			fmt.Printf("%s/%s/%s: HF no alt0?\n", r.icao, r.id, r.fix)
		}
		pt := &av.ProcedureTurn{
			Type:         av.PTType(util.Select(r.pathAndTermination == "HF", av.PTRacetrack, av.PTStandard45)),
			RightTurns:   r.turnDirection != 'L',
			ExitAltitude: alt0,
		}

		// For HF (racetrack), the route distance is the outbound leg
		// length. For PI (standard 45 PT), it's the "remain within"
		// distance from the fix, not the leg length; use defaults instead.
		if r.pathAndTermination == "HF" {
			if r.routeDistance[0] == 'T' { // it's a time
				pt.MinuteLimit = float32(parseInt(r.routeDistance[1:])) / 10
			} else {
				pt.NmLimit = float32(parseInt(r.routeDistance)) / 10
			}
		}

		wp.InitExtra().ProcedureTurn = pt
		wp.SetFlyOver(true)
	}
	return
}

func parseTransitions(recs []ssaRecord, navaids map[string]Navaid, log func(r ssaRecord) bool,
	skip func(r ssaRecord) bool,
	terminate func(r ssaRecord, transitions map[string]av.WaypointArray) bool) map[string]av.WaypointArray {
	transitions := make(map[string]av.WaypointArray)

	// nextLeg returns the record following recs[i] in the same transition.
	nextLeg := func(i int) (ssaRecord, bool) {
		for j := i + 1; j < len(recs); j++ {
			if skip(recs[j]) {
				continue
			}
			if recs[j].transition != recs[i].transition {
				break
			}
			return recs[j], true
		}
		return ssaRecord{}, false
	}

	for i, rec := range recs {
		if log(rec) {
			rec.Print()
		}
		if skip(rec) {
			continue
		}
		if terminate(rec, transitions) {
			break
		}

		if rec.pathAndTermination == "FM" || rec.pathAndTermination == "VM" {
			hdg := parseMagneticCourse(rec.outboundMagneticCourse)
			if n := len(transitions[rec.transition]); n == 0 {
				panic("FM as first waypoint in transition?")
			} else {
				// FM is a course from the fix: the aircraft flies the ground
				// track, correcting for wind. VM is a magnetic heading, which
				// the wind is free to blow off course.
				wp := &transitions[rec.transition][n-1]
				wp.InitExtra().ActionGroups = append(wp.ActionGroups(), av.WaypointActionGroup{
					Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{
						Heading: hdg,
						Turn:    turnDirection(rec.turnDirection),
						Track:   rec.pathAndTermination == "FM",
					}},
				})
			}
		} else if rec.pathAndTermination == "VI" {
			// A heading flown until the following leg's course to its fix is
			// intercepted, after which the aircraft goes direct to that fix.
			next, ok := nextLeg(i)
			n := len(transitions[rec.transition])
			if !ok || n == 0 || next.pathAndTermination != "CF" ||
				empty(rec.outboundMagneticCourse) || empty(next.outboundMagneticCourse) {
				continue
			}
			hdg, crs := parseMagneticCourse(rec.outboundMagneticCourse),
				parseMagneticCourse(next.outboundMagneticCourse)
			if hdg == crs {
				// Parallel to the course, so it would never be intercepted.
				continue
			}

			wp := &transitions[rec.transition][n-1]
			wp.InitExtra().ActionGroups = append(wp.ActionGroups(), av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{Heading: hdg}},
				Until:   next.courseTermination(navaids),
			})
		} else if rec.pathAndTermination == "FC" {
			// A track from the fix for a distance. The fix is usually already
			// the transition's last waypoint, from a preceding IF or TF for
			// it; a transition that begins with the FC starts at its fix.
			// The leg is only flown when a CI follows it to reverse course.
			// Otherwise a CF collinear with it follows, and direct to the
			// CF's fix is the same path.
			wp, _, _ := rec.GetWaypoint()
			if n := len(transitions[rec.transition]); n == 0 || transitions[rec.transition][n-1].Fix != rec.fix {
				transitions[rec.transition] = append(transitions[rec.transition], wp)
			}
			next, ok := nextLeg(i)
			if !ok || next.pathAndTermination != "CI" || empty(rec.outboundMagneticCourse) || empty(rec.routeDistance) {
				continue
			}
			n := len(transitions[rec.transition])
			last := &transitions[rec.transition][n-1]
			last.InitExtra().ActionGroups = append(last.ActionGroups(), av.WaypointActionGroup{
				Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{
					Heading: parseMagneticCourse(rec.outboundMagneticCourse),
					Track:   true,
				}},
				Until: av.WaypointActionTermination{
					Type:     av.WaypointActionDistance,
					Distance: float32(parseInt(rec.routeDistance)) / 10,
				},
			})
		} else if rec.pathAndTermination == "CI" {
			// A course flown until the following leg's course to its fix is
			// intercepted, after which the aircraft goes direct to that fix.
			// A CI that ends its transition intercepts the common route's
			// first course to a fix; that fix is added to the transition so
			// that it splices onto the common route there.
			n := len(transitions[rec.transition])
			if n == 0 || empty(rec.outboundMagneticCourse) {
				continue
			}
			next, ok := nextLeg(i)
			endsTransition := !ok
			if endsTransition {
				idx := slices.IndexFunc(recs, func(r ssaRecord) bool {
					return r.transition == "" && r.pathAndTermination == "CF" && !skip(r)
				})
				if idx == -1 {
					continue
				}
				next = recs[idx]
			}
			if next.pathAndTermination != "CF" || empty(next.outboundMagneticCourse) {
				continue
			}
			hdg, crs := parseMagneticCourse(rec.outboundMagneticCourse),
				parseMagneticCourse(next.outboundMagneticCourse)
			if hdg != crs {
				// Parallel to the course, it would never be intercepted;
				// direct to the fix is the same thing.
				wp := &transitions[rec.transition][n-1]
				wp.InitExtra().ActionGroups = append(wp.ActionGroups(), av.WaypointActionGroup{
					Actions: av.WaypointActions{Heading: av.WaypointHeadingAction{
						Heading: hdg,
						Track:   true,
						Turn:    turnDirection(rec.turnDirection),
					}},
					Until: next.courseTermination(navaids),
				})
			}
			if endsTransition {
				wp, _, _ := next.GetWaypoint()
				transitions[rec.transition] = append(transitions[rec.transition], wp)
			}
		} else {
			wp, arc, ok := rec.GetWaypoint()
			if rec.pathAndTermination == "TF" || rec.pathAndTermination == "CF" || rec.pathAndTermination == "DF" {
				wp.SetTurn(turnDirection(rec.turnDirection))
			}
			if arc != nil {
				// it goes on the previous one...
				if n := len(transitions[rec.transition]); n == 0 {
					fmt.Printf("%s/%s/%s: no previous fix to add arc to?\n", rec.icao, rec.id, rec.fix)
				} else {
					transitions[rec.transition][n-1].InitExtra().Arc = arc
				}
			}
			if ok {
				if n := len(transitions[rec.transition]); n > 0 && wp.Fix == transitions[rec.transition][n-1].Fix {
					prev := &transitions[rec.transition][n-1]
					if wp.ProcedureTurn() != nil {
						// New waypoint has PT and same fix as previous: replace.
						transitions[rec.transition][n-1] = wp
					} else if prev.ProcedureTurn() != nil {
						// Previous has PT; new record for the same fix is the
						// inbound crossing (e.g., the FAF after a procedure
						// turn). Merge its flags into the previous waypoint
						// rather than creating a duplicate.
						if wp.FAF() {
							prev.SetFAF(true)
						}
						if wp.IAF() {
							prev.SetIAF(true)
						}
						if wp.IF() {
							prev.SetIF(true)
						}
						if ar := wp.AltitudeRestriction(); ar != nil && ar.Range[0] != 0 {
							prev.ProcedureTurn().ExitAltitude = int(ar.Range[0])
						}
					} else {
						transitions[rec.transition] = append(transitions[rec.transition], wp)
					}
				} else {
					transitions[rec.transition] = append(transitions[rec.transition], wp)
				}
			}
		}
	}

	return transitions
}
