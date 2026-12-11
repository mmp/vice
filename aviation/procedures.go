// aviation/procedures.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// STAR

// STAR is a standard terminal arrival route as coded in the FAA CIFP.
type STAR struct {
	// Transitions is keyed by enroute transition name, each with the
	// common route spliced onto its end.
	Transitions map[string]WaypointArray
	// Common is the route every enroute and runway transition shares. A
	// flight that joins the STAR at its start without a transition flies
	// it alone.
	Common WaypointArray
	// RunwayWaypoints is keyed by runway, each starting where the common
	// route ends.
	RunwayWaypoints map[RunwayID]WaypointArray
}

// ProcedureBase strips a SID or STAR's revision number: CUUDA3 and CUUDA4 are
// revisions of the same arrival.
func ProcedureBase(name string) string {
	return strings.TrimRight(name, "0123456789")
}

// TokenNamesAirport reports whether a route token names the airport, as
// either its ICAO id or its FAA local identifier.
func TokenNamesAirport(db Database, token string, icao ICAOAirportCode) bool {
	if token == string(icao) {
		return true
	}
	faa, ok := db.AirportFAACode(icao)
	return ok && token == string(faa)
}

// TokenNamesProcedure reports whether a route token names a SID or a STAR:
// it ends with a revision digit and isn't an airway.
func TokenNamesProcedure(db Database, token string) bool {
	if token == "" {
		return false
	}
	if c := token[len(token)-1]; c < '0' || c > '9' {
		return false
	}
	_, airway := db.Airways(token)
	return !airway
}

// TrimDepartureAirportTokens removes from the head of a filed route the
// tokens that name the departure airport itself--pilots file "OGG LNY ..."
// out of PHOG, naming the airport rather than a fix to fly--skipping over a
// leading procedure token, since filings render the SID ahead of them. A
// token leading onto an airway that reaches a further fix stays: it is the
// airway's entry, the airport's id doubling as its VOR's.
//
// This and TrimDestinationAirportTokens are for normalizing a published route
// that stays as text; code that goes on to match the route's fixes wants the
// WaypointArray pair below. The two pairs carry the same rules and have to
// stay in step: waypoints parsed by RouteWaypoints can't be rendered back to
// a route string (see RouteString), so neither pair can be written in terms
// of the other.
func TrimDepartureAirportTokens(db Database, fields []string, icao ICAOAirportCode) []string {
	i, skippedProcedure := 0, false
	for i < len(fields) {
		// The airport comes first: plenty of ids end in a digit, and one of
		// those names the airport rather than a procedure.
		if TokenNamesAirport(db, fields[i], icao) {
			if i+2 < len(fields) {
				if _, ok := db.Airways(fields[i+1]); ok {
					break
				}
			}
			fields = slices.Delete(fields, i, i+1)
			continue
		}
		if skippedProcedure || !TokenNamesProcedure(db, fields[i]) {
			break
		}
		skippedProcedure = true
		i++
	}
	return fields
}

// TrimDestinationAirportTokens is TrimDepartureAirportTokens's mirror for the
// other end of the route: it removes trailing tokens that name the
// destination airport, skipping over a trailing procedure token. A token
// ending an airway that reaches back to an entry fix stays: it is the
// airway's exit, as the ITO in "... V16 UPP V2 ITO" into PHTO.
func TrimDestinationAirportTokens(db Database, fields []string, icao ICAOAirportCode) []string {
	last, skippedProcedure := len(fields)-1, false
	for last >= 0 {
		if TokenNamesAirport(db, fields[last], icao) {
			if last >= 2 {
				if _, ok := db.Airways(fields[last-1]); ok {
					break
				}
			}
			fields = slices.Delete(fields, last, last+1)
			last--
			continue
		}
		if skippedProcedure || !TokenNamesProcedure(db, fields[last]) {
			break
		}
		skippedProcedure = true
		last--
	}
	return fields
}

// TrimDepartureAirportWaypoints removes the leading waypoints that name the
// departure airport, as TrimDepartureAirportTokens does for a route that is
// still text; this is the form for code that matches the route's fixes.
func TrimDepartureAirportWaypoints(db Database, wps WaypointArray, icao ICAOAirportCode) WaypointArray {
	i, skippedProcedure := 0, false
	for i < len(wps) {
		if TokenNamesAirport(db, wps[i].Fix, icao) {
			if wps[i].Airway() != "" && i+1 < len(wps) {
				break
			}
			wps = slices.Delete(wps, i, i+1)
			continue
		}
		if skippedProcedure || !TokenNamesProcedure(db, wps[i].Fix) {
			break
		}
		skippedProcedure = true
		i++
	}
	return wps
}

// TrimDestinationAirportWaypoints removes the trailing waypoints that name
// the destination airport: TrimDepartureAirportWaypoints's mirror, and the
// WaypointArray form of TrimDestinationAirportTokens.
func TrimDestinationAirportWaypoints(db Database, wps WaypointArray, icao ICAOAirportCode) WaypointArray {
	last, skippedProcedure := len(wps)-1, false
	for last >= 0 {
		if TokenNamesAirport(db, wps[last].Fix, icao) {
			if last >= 1 && wps[last-1].Airway() != "" {
				break
			}
			wps = slices.Delete(wps, last, last+1)
			last--
			continue
		}
		if skippedProcedure || !TokenNamesProcedure(db, wps[last].Fix) {
			break
		}
		skippedProcedure = true
		last--
	}
	return wps
}

// RouteFiledSTAR returns the STAR a filed route into the airport ends with,
// as the route names it, whether or not the CIFP charts it, along with the
// fix filed ahead of it on the route, or empty strings if it names none.
func RouteFiledSTAR(db Database, route string, icao ICAOAirportCode) (star, entry string) {
	fields := strings.Fields(route)
	if n := len(fields); n > 0 && TokenNamesAirport(db, fields[n-1], icao) {
		fields = fields[:n-1]
	}
	n := len(fields)
	if n == 0 || !TokenNamesProcedure(db, fields[n-1]) {
		return "", ""
	}
	if n > 1 {
		if _, ok := db.Airways(fields[n-2]); !ok {
			entry = fields[n-2]
		}
	}
	return fields[n-1], entry
}

// RouteSTAR returns the STAR a filed route into the airport ends with, under
// the name the current CIFP charts it, along with the fix filed ahead of it
// on the route, or empty strings if it names none. A route may carry a stale
// revision--CUUDA3 where the cycle has CUUDA4--so procedures match on their
// base names.
func RouteSTAR(db Database, route string, icao ICAOAirportCode) (star, entry string) {
	filed, entry := RouteFiledSTAR(db, route, icao)
	if filed == "" {
		return "", ""
	}

	names := util.SortedMapKeys(db.AirportSTARs(icao))
	i := slices.IndexFunc(names, func(name string) bool { return ProcedureBase(name) == ProcedureBase(filed) })
	if i == -1 {
		return "", ""
	}
	return names[i], entry
}

// AltitudeFloor returns the highest "at or above" crossing restriction along
// the route. Cruise is the top of a flight's profile, so it can be no lower.
func (wa WaypointArray) AltitudeFloor() int {
	var floor float32
	for _, wp := range wa {
		if ar := wp.AltitudeRestriction(); ar != nil {
			floor = max(floor, ar.Range[0])
		}
	}
	return int(floor)
}

// transitionFloor returns the AltitudeFloor of the part of a SID or STAR that
// a filed route flies. fields holds the words of the filed route text, such as
// fix names, airway names and DCT, in order of distance from the procedure's
// name. The route joins or leaves the procedure at the farthest fix in the
// first unbroken run of words that name fixes on the procedure. flown returns
// the part of one of the procedure's routes that the flight flies, given the
// index of that fix. If no word names a fix on the procedure, the flight may
// fly any transition or the common route alone, so the floor is the lowest of
// their floors.
func transitionFloor(transitions map[string]WaypointArray, common WaypointArray, fields []string,
	flown func(wps WaypointArray, i int) WaypointArray) int {
	routes := slices.Collect(maps.Values(transitions))
	if len(common) > 0 {
		routes = append(routes, common)
	}
	meet := ""
	for _, f := range fields {
		if slices.ContainsFunc(routes, func(wps WaypointArray) bool { return wps.containsFix(f) }) {
			meet = f
		} else if meet != "" {
			break
		}
	}
	floor := -1
	for _, wps := range routes {
		if meet != "" {
			i := slices.IndexFunc(wps, func(wp Waypoint) bool { return wp.Fix == meet })
			if i == -1 {
				continue
			}
			wps = flown(wps, i)
		}
		if f := wps.AltitudeFloor(); floor == -1 || f < floor {
			floor = f
		}
	}
	return max(floor, 0)
}

// routeSID returns the SID a route out of the airport begins with, under the
// name the current CIFP charts it, along with the index of the field naming
// it. A route may carry a stale revision--DOTSS2 where the cycle has
// DOTSS3--so procedures match on their base names.
func routeSID(db Database, fields []string, icao ICAOAirportCode) (SID, int, bool) {
	i := 0
	if len(fields) > 0 && TokenNamesAirport(db, fields[0], icao) {
		i = 1
	}
	if i >= len(fields) || !TokenNamesProcedure(db, fields[i]) {
		return SID{}, 0, false
	}
	for name, sid := range util.SortedMap(db.AirportSIDs(icao)) {
		if ProcedureBase(name) == ProcedureBase(fields[i]) {
			return sid, i, true
		}
	}
	return SID{}, 0, false
}

// RouteAltitudeFloor returns the lowest altitude that a flight filing the
// route can cruise at. This is the highest "at or above" restriction on the
// parts of the route's SID and STAR that the flight flies. It is 0 if the
// route names no SID or STAR, or if those procedures have no such restriction.
func RouteAltitudeFloor(db Database, route string, departureAirport, arrivalAirport ICAOAirportCode) int {
	fields := strings.Fields(route)
	floor := 0

	if sid, i, ok := routeSID(db, fields, departureAirport); ok {
		floor = max(floor, transitionFloor(sid.EnrouteTransitions, sid.Common, fields[i+1:],
			func(wps WaypointArray, i int) WaypointArray { return wps[:i+1] }))
	}

	end := len(fields)
	if end > 0 && TokenNamesAirport(db, fields[end-1], arrivalAirport) {
		end--
	}
	if star, _ := RouteSTAR(db, route, arrivalAirport); star != "" && end > 0 {
		before := slices.Clone(fields[:end-1])
		slices.Reverse(before)
		s := db.AirportSTARs(arrivalAirport)[star]
		floor = max(floor, transitionFloor(s.Transitions, s.Common, before,
			func(wps WaypointArray, i int) WaypointArray { return wps[i:] }))
	}

	return floor
}

func (s STAR) Check(db Database, e *util.ErrorLogger) {
	defer e.CheckDepth(e.CurrentDepth())

	check := func(wps WaypointArray) {
		for _, wp := range wps {
			if !db.IsNavaidOrFix(wp.Fix) {
				e.ErrorString("fix %s not found in navaid database", wp.Fix)
			}
		}
	}
	for _, wps := range s.Transitions {
		check(wps)
	}
	check(s.Common)
	for _, wps := range s.RunwayWaypoints {
		check(wps)
	}
}

func MakeSTAR() *STAR {
	return &STAR{
		Transitions:     make(map[string]WaypointArray),
		RunwayWaypoints: make(map[RunwayID]WaypointArray),
	}
}

const routePrintFormat = "%-13s: %s\n"

// CIFPRoute is one coded route of a procedure: the name it is flown under,
// its encoded waypoints, and the waypoints themselves. The waypoints hold no
// locations: they come from the CIFP, which names its fixes rather than
// placing them, so a caller that draws them must run InitializeLocations on
// a copy first.
type CIFPRoute struct {
	Name      string
	Route     string
	Waypoints WaypointArray
}

// Routes returns the STAR's transitions, common route, and runway routes.
func (s STAR) Routes(name string) []CIFPRoute {
	var routes []CIFPRoute
	for tr, wps := range util.SortedMap(s.Transitions) {
		routes = append(routes, CIFPRoute{Name: name + "." + tr, Route: wps.Encode(), Waypoints: wps})
	}
	if len(s.Common) > 0 {
		routes = append(routes, CIFPRoute{Name: name, Route: s.Common.Encode(), Waypoints: s.Common})
	}
	for rwy, wps := range util.SortedMap(s.RunwayWaypoints) {
		routes = append(routes, CIFPRoute{Name: name + ".RWY" + string(rwy), Route: wps.Encode(), Waypoints: wps})
	}
	return routes
}

func (s STAR) Print(name string) {
	for _, r := range s.Routes(name) {
		fmt.Printf(routePrintFormat, r.Name, r.Route)
	}
}

///////////////////////////////////////////////////////////////////////////
// SID

// SID is a standard instrument departure as coded in the FAA CIFP.
type SID struct {
	// RunwayTransitions is keyed by runway. A transition that starts with
	// a leg flown from the runway--a heading to an altitude, say--begins at
	// the runway's departure end, named as the opposite runway's threshold:
	// KJFK-13R for a departure off 31L.
	RunwayTransitions map[RunwayID]WaypointArray
	// Common is the route every runway and enroute transition shares.
	Common WaypointArray
	// EnrouteTransitions is keyed by transition name, each with the common
	// route spliced onto its front.
	EnrouteTransitions map[string]WaypointArray
}

// MakeSID returns an empty SID with its maps allocated.
func MakeSID() *SID {
	return &SID{
		RunwayTransitions:  make(map[RunwayID]WaypointArray),
		EnrouteTransitions: make(map[string]WaypointArray),
	}
}

// Waypoints returns the SID as flown off the given runway by a departure
// leaving over the given exit fix. The route follows the runway transition
// and then the named enroute transition if one is given, or the one the
// exit lies on otherwise, ending at the exit; with no transition named and
// none leading to the exit it follows the common route to its end. An empty
// runway gives the SID from its common route on, for a departure that is
// vectored to it.
func (s SID) Waypoints(runway RunwayID, transition, exit string) (WaypointArray, error) {
	var wps WaypointArray
	if runway != "" {
		var ok bool
		if wps, ok = s.RunwayTransitions[runway]; !ok {
			if len(s.RunwayTransitions) == 0 {
				return nil, fmt.Errorf("no runway transitions in the CIFP")
			}
			return nil, fmt.Errorf("no runway transition for runway %s. Options: %s", runway,
				strings.Join(util.MapSlice(util.SortedMapKeys(s.RunwayTransitions), func(r RunwayID) string { return string(r) }), ", "))
		}
	}

	body := s.Common
	if transition != "" {
		var ok bool
		if body, ok = s.EnrouteTransitions[transition]; !ok {
			return nil, fmt.Errorf("no enroute transition %s. Options: %s", transition,
				strings.Join(util.SortedMapKeys(s.EnrouteTransitions), ", "))
		}
	} else {
		hasExit := func(wps WaypointArray) bool {
			return slices.ContainsFunc(wps, func(wp Waypoint) bool { return wp.Fix == exit })
		}
		if !hasExit(wps) && !hasExit(s.Common) {
			for _, name := range util.SortedMapKeys(s.EnrouteTransitions) {
				if hasExit(s.EnrouteTransitions[name]) {
					body = s.EnrouteTransitions[name]
					break
				}
			}
		}
	}

	route := SpliceSIDTransition(wps, body)
	if i := slices.IndexFunc(route, func(wp Waypoint) bool { return wp.Fix == exit }); i != -1 {
		route = route[:i+1]
	}
	return route, nil
}

// SpliceSIDTransition appends tr to a copy of base. A transition starts at
// the last fix of what precedes it (ARINC 424 attachment 5, 4.10), so if its
// first fix is found in base the route continues from its last occurrence
// there, with the transition's record for the fix filling in what base's
// lacks, such as the leg that leaves it.
func SpliceSIDTransition(base, tr WaypointArray) WaypointArray {
	route := base.Clone()
	if len(tr) == 0 {
		return route
	}

	idx := len(route) - 1
	for idx >= 0 && route[idx].Fix != tr[0].Fix {
		idx--
	}
	if idx == -1 {
		return append(route, tr.Clone()...)
	}

	route[idx] = route[idx].MergeWith(tr[0])
	return append(route[:idx+1], tr[1:].Clone()...)
}

// Routes returns the SID's runway transitions, common route, and enroute
// transitions.
func (s SID) Routes(name string) []CIFPRoute {
	var routes []CIFPRoute
	for rwy, wps := range util.SortedMap(s.RunwayTransitions) {
		routes = append(routes, CIFPRoute{Name: name + ".RWY" + string(rwy), Route: wps.Encode(), Waypoints: wps})
	}
	if len(s.Common) > 0 {
		routes = append(routes, CIFPRoute{Name: name, Route: s.Common.Encode(), Waypoints: s.Common})
	}
	for tr, wps := range util.SortedMap(s.EnrouteTransitions) {
		routes = append(routes, CIFPRoute{Name: name + "." + tr, Route: wps.Encode(), Waypoints: wps})
	}
	return routes
}

// Print writes the SID's routes in the scenario waypoint syntax.
func (s SID) Print(name string) {
	for _, r := range s.Routes(name) {
		fmt.Printf(routePrintFormat, r.Name, r.Route)
	}
}
