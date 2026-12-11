// aviation/arrival.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

type InboundFlow struct {
	Arrivals    []Arrival    `json:"arrivals"`
	Overflights []Overflight `json:"overflights"`
}

// HasHumanHandoff returns true if any arrival or overflight in the flow
// has a waypoint with HumanHandoff set.
func (f InboundFlow) HasHumanHandoff() bool {
	for _, ar := range f.Arrivals {
		if slices.ContainsFunc(ar.RoutesAndRunwayTransitions(), WaypointArray.HasHumanHandoff) {
			return true
		}
	}
	for _, of := range f.Overflights {
		if of.Waypoints.HasHumanHandoff() {
			return true
		}
	}
	return false
}

// InitialControllers returns a list of all initial controllers specified
// for arrivals and overflights in this flow.
func (f InboundFlow) InitialControllers() []ControlPosition {
	c := make(map[ControlPosition]struct{})
	for _, ar := range f.Arrivals {
		if ar.InitialController != "" && ar.InitialController != NoInitialController {
			c[ar.InitialController] = struct{}{}
		}
	}
	for _, of := range f.Overflights {
		if of.InitialController != "" {
			c[of.InitialController] = struct{}{}
		}
	}
	return slices.Collect(maps.Keys(c))
}

// NoInitialController is the "initial_controller" of an arrival that spawns
// with no controller. Its flight plan waits unassociated while it squawks
// NoAssignedCodeSquawk. At its handoff, the pilot calls the controller with
// its position, and the controller radar identifies it and assigns the
// flight plan's code.
const NoInitialController ControlPosition = "none"

type Arrival struct {
	// Set by scenario finalization; only relaxes current-chart comparisons for explicit routes.
	HistoricalProcedure bool

	Waypoints       util.OneOf[WaypointArray, map[ICAOAirportCode]WaypointArray] `json:"waypoints"`
	RunwayWaypoints map[ICAOAirportCode]map[RunwayID]WaypointArray               `json:"runway_waypoints"` // Airport -> runway -> waypoints
	SpawnWaypoint   string                                                       `json:"spawn"`            // if "waypoints" aren't specified
	CruiseAltitudes util.SingleOrArray[int]                                      `json:"cruise_altitude"`
	STAR            string                                                       `json:"star"`

	IsSTAR *bool `json:"is_star"`

	// WaypointActions amends the fixes of a route taken from the CIFP.
	WaypointActions map[string]string `json:"waypoint_actions"`

	// STARFeeds are the STARs whose traffic the arrival takes; this is useful e.g. for getting
	// real-world traffic wired up for finals scenarios since we generally get traffic after they've
	// flown STARs in that case.
	STARFeeds []string `json:"star_feeds"`

	// FlightStripDisplayRoute is shown on flight strips and nowhere else; the
	// aircraft flies Waypoints.
	FlightStripDisplayRoute string `json:"flight_strip_route"`

	InitialController   ControlPosition             `json:"initial_controller"`
	InitialAltitudes    util.SingleOrArray[int]     `json:"initial_altitude"`
	AssignedAltitudes   util.SingleOrArray[float32] `json:"assigned_altitude"`
	ClearedAltitude     float32                     `json:"cleared_altitude"`
	InitialSpeed        Airspeed                    `json:"initial_speed"`
	SpeedRestriction    SpeedRestriction            `json:"speed_restriction"`
	Scratchpad          string                      `json:"scratchpad"`
	SecondaryScratchpad string                      `json:"secondary_scratchpad"`
	Description         string                      `json:"description"`
	CoordinationFix     string                      `json:"coordination_fix"`
	IsRNAV              bool                        `json:"is_rnav"`

	// HoldingFix is where center holds the arrival when the controller asks
	// it to. Finalize defaults it to the first fix past the spawn point.
	HoldingFix string `json:"holding_fix"`

	// ERAM gives the data block entries the flight arrives with; ERAM
	// facilities only.
	ERAM *ERAMEntries `json:"eram"`

	// Aircraft restricts which types of flights the arrival carries; it's
	// used when selecting arrivals with real-world traffic.
	Aircraft AircraftClass `json:"aircraft,omitempty"`

	ExpectApproach util.OneOf[string, map[ICAOAirportCode]string] `json:"expect_approach"`

	// ExpectRunway is the runway the arrival's aircraft are expecting.
	ExpectRunway util.OneOf[string, map[ICAOAirportCode]string] `json:"expect_runway"`

	// Airports the arrival brings traffic to, in sorted order. Required,
	// except for an arrival that names a STAR the FAA CIFP charts for some of
	// the scenario's airports: it takes those. Every airport in Airlines must
	// be named here.
	Airports []ICAOAirportCode `json:"airports"`

	// Airport -> arrival airlines. Optional: without it the scenario can't
	// generate its own arrivals here, but published traffic still can.
	Airlines map[ICAOAirportCode][]ArrivalAirline `json:"airlines"`
}

// Route returns the route that the aircraft into the given airport fly.
func (ar *Arrival) Route(icao ICAOAirportCode) WaypointArray {
	if ar.Waypoints.A != nil {
		return *ar.Waypoints.A
	} else if ar.Waypoints.B != nil {
		return (*ar.Waypoints.B)[icao]
	}
	return nil
}

// AllRoutes returns the arrival's routes: its one route, or the route to
// each of its airports in sorted airport order. It does not include the
// runway transitions.
func (ar *Arrival) AllRoutes() []WaypointArray {
	if ar.Waypoints.A != nil {
		return []WaypointArray{*ar.Waypoints.A}
	} else if ar.Waypoints.B != nil {
		return slices.Collect(util.SortedMapValues(*ar.Waypoints.B))
	}
	return nil
}

// FirstWaypoint returns the waypoint where the arrival's aircraft spawn. All
// of the arrival's routes start with it.
func (ar *Arrival) FirstWaypoint() (Waypoint, bool) {
	for _, wps := range ar.AllRoutes() {
		if len(wps) > 0 {
			return wps[0], true
		}
	}
	return Waypoint{}, false
}

// SpeedFloor returns the slowest indicated airspeed, in knots, that the
// arrival's speed restriction and the speed restrictions on its route to icao
// all allow, or 0 if none of them sets a floor.
func (ar *Arrival) SpeedFloor(icao ICAOAirportCode) float32 {
	return speedFloor(ar.SpeedRestriction, ar.Route(icao))
}

// AssignedAltitudeAt returns the altitude assigned to an arrival that spawns
// at its i'th initial altitude, or 0 if it has none.
func (ar *Arrival) AssignedAltitudeAt(i int) float32 {
	return spawnAssignedAltitude(ar.AssignedAltitudes, i)
}

// ServedSTARs returns the STARs whose traffic the arrival takes, in the order
// they were given.
func (ar Arrival) ServedSTARs() []string {
	if len(ar.STARFeeds) > 0 {
		return ar.STARFeeds
	}
	if ar.STAR != "" {
		return []string{ar.STAR}
	}
	return nil
}

// ServesSTAR reports whether the arrival takes the STAR's traffic, whatever
// revision of it is named.
func (ar Arrival) ServesSTAR(star string) bool {
	return slices.ContainsFunc(ar.ServedSTARs(), func(s string) bool { return ProcedureBase(s) == ProcedureBase(star) })
}

// starAirports returns the airports among those given that the FAA CIFP charts
// the named STAR for, in sorted order. A STAR serving several airports is
// recorded once under each of them, so the ones whose entry has it are the ones
// it is charted for.
func starAirports(db Database, star string, airports map[ICAOAirportCode]*Airport) []ICAOAirportCode {
	var icaos []ICAOAirportCode
	for icao := range airports {
		if _, ok := db.AirportSTARs(icao)[star]; ok {
			icaos = append(icaos, icao)
		}
	}
	slices.Sort(icaos)
	return icaos
}

///////////////////////////////////////////////////////////////////////////
// Arrival

// starRunMargin is how many more of its legs in a row a STAR must have the
// arrival flying before the one it names is called wrong. The STARs into an
// airport converge on the same last fixes, so one leg more than the named one
// is no evidence; two is.
const starRunMargin = 2

// followedSTAR finds the STAR that a hand-written route flies, so that
// Finalize can catch an arrival whose "star" is missing or names the wrong
// STAR. Scenario authors often copy "star" from one arrival to the next, and
// traffic matching uses "star" to give real-world flights to arrivals.
//
// It compares the route with each STAR at the arrival's airports and counts
// the longest run of consecutive legs that the route and the STAR share. It
// returns the STAR with the longest run, the length of that run, and the
// longest run that the route shares with the STAR in "star". A STAR needs a
// run of three legs, or two legs that cover half of the route, to count. The
// result is "" if no STAR counts, or if two STARs tie: the STARs into an
// airport often end on the same fixes.
func (ar *Arrival) followedSTAR(db Database, route WaypointArray) (best string, bestRun, namedRun int) {
	var fixes []string
	for _, wp := range route {
		// Waypoints synthesized during deserialization are no part of a STAR.
		if !strings.HasPrefix(wp.Fix, "_") {
			fixes = append(fixes, wp.Fix)
		}
	}
	if len(fixes) == 0 {
		return "", 0, 0
	}

	tied := false
	for _, icao := range ar.Airports {
		for _, name := range util.SortedMapKeys(db.AirportSTARs(icao)) {
			run, shared := 0, 0
			score := func(wps WaypointArray) {
				run = max(run, sharedRun(fixes, wps))
				shared = max(shared, sharedFixes(fixes, wps))
			}
			// The runway transitions count as much as the transitions in: an
			// arrival that starts inside the facility flies only those.
			star := db.AirportSTARs(icao)[name]
			for _, wps := range star.Transitions {
				score(wps)
			}
			score(star.Common)
			for _, wps := range star.RunwayWaypoints {
				score(wps)
			}
			if ProcedureBase(name) == ProcedureBase(ar.STAR) {
				namedRun = max(namedRun, run)
			}
			if follows := run >= 3 || (run >= 2 && 2*shared >= len(fixes)); !follows {
				continue
			}
			if run > bestRun {
				best, bestRun, tied = name, run, false
			} else if run == bestRun && name != best {
				tied = true
			}
		}
	}
	if tied {
		return "", 0, namedRun
	}
	return best, bestRun, namedRun
}

// sharedRun is the longest stretch of the fixes that the waypoints also pass
// over in the same order with nothing in between: the arrival flying the
// STAR's own legs rather than happening to cross it.
func sharedRun(fixes []string, wps WaypointArray) int {
	best := 0
	for i := range fixes {
		for j := range wps {
			n := 0
			for i+n < len(fixes) && j+n < len(wps) && fixes[i+n] == wps[j+n].Fix {
				n++
			}
			best = max(best, n)
		}
	}
	return best
}

// onServedSTAR reports whether the fix is on a transition, the common route,
// or a runway transition of one of the STARs the arrival serves.
func (ar *Arrival) onServedSTAR(db Database, fix string) bool {
	hasFix := func(_ string, wps WaypointArray) bool { return wps.containsFix(fix) }
	runwayHasFix := func(_ RunwayID, wps WaypointArray) bool { return wps.containsFix(fix) }
	for _, name := range ar.ServedSTARs() {
		for _, icao := range ar.Airports {
			if star, ok := db.AirportSTARs(icao)[name]; ok && (util.MapContains(star.Transitions, hasFix) ||
				star.Common.containsFix(fix) || util.MapContains(star.RunwayWaypoints, runwayHasFix)) {
				return true
			}
		}
	}
	return false
}

// sharedFixes is how many of the fixes the waypoints also pass over.
func sharedFixes(fixes []string, wps WaypointArray) int {
	n := 0
	for _, fix := range fixes {
		if slices.ContainsFunc(wps, func(wp Waypoint) bool { return wp.Fix == fix }) {
			n++
		}
	}
	return n
}

// visualApproachPrefix starts the "expect_approach" of an arrival whose
// aircraft expect the visual approach to the runway that follows it.
const visualApproachPrefix = "VIS"

// ExpectedApproach returns the id of the approach that the arrival's
// aircraft into icao have been told to expect, or "" if there is none. The
// visual approach to a runway is "_VIS" and the runway, the id the
// controller's command for it gives.
func (ar *Arrival) ExpectedApproach(icao ICAOAirportCode) string {
	var id string
	if ar.ExpectApproach.A != nil {
		id = *ar.ExpectApproach.A
	} else if ar.ExpectApproach.B != nil {
		id = (*ar.ExpectApproach.B)[icao]
	}
	if rwy, ok := strings.CutPrefix(id, visualApproachPrefix); ok {
		return "_VIS" + rwy
	}
	return id
}

// approachRunway returns the runway of the approach that the arrival's
// aircraft landing at the airport expect, or "" if they expect none.
func (ar *Arrival) approachRunway(airports map[ICAOAirportCode]*Airport, icao ICAOAirportCode) RunwayID {
	id := ar.ExpectedApproach(icao)
	if rwy, ok := strings.CutPrefix(id, "_VIS"); ok {
		return RunwayID(rwy)
	}
	if ap, ok := airports[icao]; ok {
		if appr, ok := ap.Approaches[id]; ok {
			return appr.Runway
		}
	}
	return ""
}

// ExpectedRunway returns the runway that the arrival's aircraft landing at
// the airport expect, or "" if they expect none.
func (ar *Arrival) ExpectedRunway(icao ICAOAirportCode) RunwayID {
	if ar.ExpectRunway.A != nil {
		return RunwayID(*ar.ExpectRunway.A)
	} else if ar.ExpectRunway.B != nil {
		return RunwayID((*ar.ExpectRunway.B)[icao])
	}
	return ""
}

// ActiveRunwayTransition returns the transition to the active runways at the
// airport, if the ones that the arrival has transitions to all share one. It
// returns nil otherwise.
func (ar *Arrival) ActiveRunwayTransition(icao ICAOAirportCode, activeRunways []RunwayID) WaypointArray {
	var transition WaypointArray
	for _, rwy := range activeRunways {
		wps, ok := ar.RunwayWaypoints[icao][rwy]
		if !ok {
			continue
		}
		if transition != nil && !wps.sameRoute(transition) {
			return nil
		}
		transition = wps
	}
	return transition
}

// joinableApproaches returns the approaches the arrival's aircraft into icao
// may be cleared for: the one "expect_approach" gives them, and any that land
// on a runway the arrival has "runway_waypoints" for, since a controller can
// send them to one of those instead.
func (ar *Arrival) joinableApproaches(ap *Airport, icao ICAOAirportCode) []*Approach {
	var approaches []*Approach
	if appr, ok := ap.Approaches[ar.ExpectedApproach(icao)]; ok {
		approaches = append(approaches, appr)
	}
	for _, rwy := range util.SortedMapKeys(ar.RunwayWaypoints[icao]) {
		for _, appr := range ap.ApproachesToRunway(rwy) {
			if !slices.Contains(approaches, appr) {
				approaches = append(approaches, appr)
			}
		}
	}
	return approaches
}

// approachRoute returns the route that the arrival's aircraft landing at the
// airport fly when they expect the approach.
func (ar *Arrival) approachRoute(icao ICAOAirportCode, appr *Approach) WaypointArray {
	return ar.runwayRoute(icao, appr.Runway)
}

// runwayRoute returns the route that the arrival's aircraft landing at the
// airport fly when they expect the runway: the arrival's route, with the
// transition to the runway spliced in where the two meet.
func (ar *Arrival) runwayRoute(icao ICAOAirportCode, rwy RunwayID) WaypointArray {
	route := ar.Route(icao)
	rwywp, ok := ar.RunwayWaypoints[icao][rwy]
	if !ok || len(rwywp) == 0 || len(route) == 0 {
		return route
	}
	wps := slices.Concat(route[:len(route)-1], rwywp)
	wps[len(route)-1] = rwywp[0].CarryOverActions(route[len(route)-1])
	return wps
}

// starWaypointsFrom returns a copy of the first of the STAR's routes that
// passes over fix, starting there. The transitions in come first, ahead of
// the common route, since where a transition joins it the transition's record
// for the fix carries the restrictions for arriving there. An arrival may
// also start on one of the runway transitions off the end, as a scenario's
// finals do.
func starWaypointsFrom(star STAR, fix string, e *util.ErrorLogger) WaypointArray {
	routes := slices.Collect(util.SortedMapValues(star.Transitions))
	routes = append(routes, star.Common)
	routes = append(routes, slices.Collect(util.SortedMapValues(star.RunwayWaypoints))...)
	for _, wps := range routes {
		idx := slices.IndexFunc(wps, func(w Waypoint) bool { return w.Fix == fix })
		if idx == -1 {
			continue
		}
		if idx == len(wps)-1 {
			e.ErrorString("Only have one waypoint on STAR: %q. 2 or more are necessary for navigation", fix)
		}
		return wps[idx:].Clone()
	}
	return nil
}

// starRunwayWaypoints returns a copy of the STAR's transition to the runway.
// One charted for parallel runways, "16B", serves each of them, but not a
// runway with no side letter.
func starRunwayWaypoints(star STAR, rwy RunwayID) (WaypointArray, bool) {
	if wps, ok := star.RunwayWaypoints[rwy]; ok {
		return wps.Clone(), true
	}
	if n := len(rwy); n > 1 && strings.ContainsRune("LCR", rune(rwy[n-1])) {
		if wps, ok := star.RunwayWaypoints[rwy[:n-1]+"B"]; ok {
			return wps.Clone(), true
		}
	}
	return nil, false
}

// takeSTARWaypoints sets the arrival's route to each of its airports, and the
// runway transitions that follow it, from the arrival's STAR at that airport.
// A STAR that serves several airports can have a different route at each of
// them. Each route starts at spawnPoint. It logs an error for each airport
// that has no such route. The waypoints have no locations yet: Finalize
// locates them after it adds "waypoint_actions", because an action can name a
// fix that also needs a location.
func (ar *Arrival) takeSTARWaypoints(db Database, spawnPoint string, e *util.ErrorLogger) {
	routes := make(map[ICAOAirportCode]WaypointArray)
	for _, icao := range ar.Airports {
		if !db.IsPublishedAirport(icao) {
			e.ErrorString("airport %q not found in database", icao)
			continue
		}

		star, ok := db.AirportSTARs(icao)[ar.STAR]
		if !ok {
			e.ErrorString("STAR %q not available for %s. Options: %s", ar.STAR, icao,
				strings.Join(util.SortedMapKeys(db.AirportSTARs(icao)), ", "))
			continue
		}

		star.Check(db, e)

		wps := starWaypointsFrom(star, spawnPoint, e)
		if len(wps) == 0 {
			e.ErrorString("Couldn't find waypoint %s in any of the %s STAR's routes for %s", spawnPoint, ar.STAR, icao)
			continue
		}
		routes[icao] = wps

		for _, rwy := range db.AirportRunways(icao) {
			wps, ok := starRunwayWaypoints(star, rwy.Id)
			if !ok {
				continue
			}
			if ar.RunwayWaypoints == nil {
				ar.RunwayWaypoints = make(map[ICAOAirportCode]map[RunwayID]WaypointArray)
			}
			if ar.RunwayWaypoints[icao] == nil {
				ar.RunwayWaypoints[icao] = make(map[RunwayID]WaypointArray)
			}
			ar.RunwayWaypoints[icao][rwy.Id] = wps
		}
	}
	if len(routes) > 0 {
		ar.Waypoints = util.OneOf[WaypointArray, map[ICAOAirportCode]WaypointArray]{B: &routes}
	}
}

// RoutesAndRunwayTransitions returns the arrival's routes followed by its
// runway transitions, in a deterministic order.
func (ar *Arrival) RoutesAndRunwayTransitions() []WaypointArray {
	routes := ar.AllRoutes()
	for _, icao := range util.SortedMapKeys(ar.RunwayWaypoints) {
		for _, rwy := range util.SortedMapKeys(ar.RunwayWaypoints[icao]) {
			routes = append(routes, ar.RunwayWaypoints[icao][rwy])
		}
	}
	return routes
}

// addWaypointActions applies "waypoint_actions" to the routes taken from the
// CIFP. A fix may be on the arrival's own route, on the runway transitions off
// the end of it, or--where the two meet--on both, so the actions go onto every
// route that passes over it. An offset at the fix where the arrival's own
// route ends therefore goes onto the transitions alone, a different point on
// each, as they run on to different fixes.
//
// The offsets are measured along the STAR's legs as charted, so spawnT is only
// used to reject a point the arrival spawns past; applySpawnOffset moves the
// first waypoint afterwards.
func (ar *Arrival) addWaypointActions(spawnPoint string, spawnT float32, e *util.ErrorLogger) {
	for _, key := range util.SortedMapKeys(ar.WaypointActions) {
		fix, offset, err := parseWaypointActionKey(key)
		if err != nil {
			e.ErrorString(`"waypoint_actions" %q: %v`, key, err)
			continue
		}

		// A route carries the actions if it passes over the fix, and, for an
		// offset, if it has a fix after it to measure the offset to.
		carries := func(wps WaypointArray) bool {
			return wps.containsFix(fix) && (offset == 0 || wps.hasOffsetLeg(fix))
		}
		routes := ar.RoutesAndRunwayTransitions()
		if !slices.ContainsFunc(routes, func(wps WaypointArray) bool { return wps.containsFix(fix) }) {
			e.ErrorString(`"waypoint_actions" %q: %s is not in the route %s or in any of the STAR's `+
				`runway transitions`, key, fix,
				strings.Join(util.MapSlice(ar.AllRoutes(), WaypointArray.RouteString), " / "))
			continue
		}
		if !slices.ContainsFunc(routes, carries) {
			e.ErrorString(`"waypoint_actions" %q: %s ends the route and every one of the STAR's runway `+
				`transitions it is on, so there is no following fix to measure the offset to`, key, fix)
			continue
		}
		if offset != 0 && fix == spawnPoint && offset <= spawnT {
			if offset == spawnT {
				e.ErrorString(`"waypoint_actions" %q: the arrival spawns at this point; %q takes the `+
					`actions where it spawns`, key, fix)
			} else {
				e.ErrorString(`"waypoint_actions" %q: the arrival spawns %s of the way along %s's leg `+
					`and never reaches this point; %q takes the actions where it spawns`,
					key, formatOffset(spawnT), fix, fix)
			}
			continue
		}

		reported := false
		ar.eachRouteAndRunwayTransition(e, func(wps WaypointArray) WaypointArray {
			if !carries(wps) {
				return wps
			}
			amended, err := wps.applyActions(fix, offset, ar.WaypointActions[key])
			if err != nil {
				// The routes differ only in what follows the fix, so an error
				// at it is generally the same for each; report the first.
				if !reported {
					e.ErrorString(`"waypoint_actions" %q: %v`, key, err)
					reported = true
				}
				return wps
			}
			return amended
		})
	}
}

// resolveHoldingFix checks the arrival's "holding_fix". If the arrival gives
// none, it sets it to the first fix after the spawn point where center can
// hold the aircraft on all of the arrival's routes. Center holds all of an
// arrival's aircraft in one stack, so the fix must be on every route, and the
// aircraft must reach it before the route assigns a heading.
func (ar *Arrival) resolveHoldingFix(db Database, e *util.ErrorLogger) {
	routes := ar.AllRoutes()
	if len(routes) == 0 {
		return
	}

	if ar.HoldingFix == "" {
		first := routes[0]
		for i := 1; i < len(first) && !first[i-1].AssignsHeading(); i++ {
			fix := first[i].Fix
			if db.IsNavaidOrFix(fix) &&
				!slices.ContainsFunc(routes, func(wps WaypointArray) bool { return holdingFixProblem(wps, fix) != "" }) {
				ar.HoldingFix = fix
				return
			}
		}
		return
	}

	onRoutes := true
	for wps := range ar.routesToValidate(e) {
		if problem := holdingFixProblem(wps, ar.HoldingFix); problem != "" {
			e.ErrorString(`"holding_fix" %q %s`, ar.HoldingFix, problem)
			onRoutes = false
		}
	}
	if onRoutes && !db.IsNavaidOrFix(ar.HoldingFix) {
		e.ErrorString(`"holding_fix" %q isn't a published fix or navaid`, ar.HoldingFix)
	}
}

// holdingFixProblem returns why center can't hold aircraft that fly the route
// at fix, or "" if it can.
func holdingFixProblem(route WaypointArray, fix string) string {
	i := slices.IndexFunc(route, func(wp Waypoint) bool { return wp.Fix == fix })
	switch {
	case i == -1:
		return "isn't on the arrival's route"
	case i == 0:
		return "is where the arrival spawns"
	default:
		if j := slices.IndexFunc(route[:i], Waypoint.AssignsHeading); j != -1 {
			return fmt.Sprintf("is after %s, where the route assigns a heading", route[j].Fix)
		}
		return ""
	}
}

// handedOff reports whether the route to icao or one of icao's runway
// transitions says where the track goes, so that vice need not add a handoff
// to a human of its own.
func (ar *Arrival) handedOff(icao ICAOAirportCode) bool {
	routes := append([]WaypointArray{ar.Route(icao)}, slices.Collect(maps.Values(ar.RunwayWaypoints[icao]))...)
	return slices.ContainsFunc(routes, hasHandoff)
}

// hasHandoff reports whether the route hands the track off, to a human or to
// a virtual controller.
func hasHandoff(wps WaypointArray) bool {
	return wps.HasHumanHandoff() || len(wps.HandoffControllers()) > 0
}

// addAutomaticHandoff hands the aircraft to a human halfway from where it
// spawns to the next fix of the route, unless "waypoint_actions" already says
// where the track goes, as a fully-virtual arrival does when it only hands off
// between virtual controllers. The halfway point is measured along the charted
// leg like any other offset, so it accounts for the "spawn" offset that
// applySpawnOffset applies later.
//
// When each airport has its own route, a handoff in "waypoint_actions" can be
// on the route to one airport but not another. Each airport's route then gets
// the automatic handoff unless that route or one of that airport's runway
// transitions has a handoff. When one route serves every airport, it gets the
// automatic handoff unless it or any of the runway transitions has a handoff.
func (ar *Arrival) addAutomaticHandoff(spawnT float32) {
	if ar.Waypoints.A != nil {
		if !slices.ContainsFunc(ar.RoutesAndRunwayTransitions(), hasHandoff) {
			wps := addSpawnHandoff(*ar.Waypoints.A, spawnT)
			ar.Waypoints.A = &wps
		}
	} else if ar.Waypoints.B != nil {
		routes := make(map[ICAOAirportCode]WaypointArray)
		for icao, wps := range util.SortedMap(*ar.Waypoints.B) {
			if !ar.handedOff(icao) {
				wps = addSpawnHandoff(wps, spawnT)
			}
			routes[icao] = wps
		}
		ar.Waypoints.B = &routes
	}
}

// addSpawnHandoff adds a handoff to a human to the route, halfway from the
// spawn point to the next fix, and returns the route.
func addSpawnHandoff(wps WaypointArray, spawnT float32) WaypointArray {
	handoff := WaypointActions{HumanHandoff: true}
	next := wps.nextChartedFix(0)
	// An arrival that joins the STAR at the end of a route, or on a DME arc--no
	// point between whose fixes is on it--is handed off where it spawns.
	if next == len(wps) || wps[0].Arc() != nil {
		// empty string -> to human
		wps[0].MergeActions(handoff)
		return wps
	}

	t := (1 + spawnT) / 2
	// A fraction this close to the handoff's is the same place on the leg--a
	// foot or so along the longest of them--and the two are not bit-identical
	// in any case: "spawn" 0.32 gives a midpoint of 0.65999997 where the key
	// "@0.66" parses to 0.66.
	const samePoint = 1e-5
	if i := slices.IndexFunc(wps[1:next],
		func(wp Waypoint) bool { return math.Abs(wp.LegOffset()-t) < samePoint }); i != -1 {
		// A "waypoint_actions" offset already puts a point there, which takes
		// the handoff rather than the route carrying two waypoints in one
		// place.
		wps[1+i].MergeActions(handoff)
		return wps
	}

	return wps.insertAlongLeg(0, t, Waypoint{
		Fix:   "_handoff",
		Extra: &WaypointExtra{ActionGroups: []WaypointActionGroup{{Actions: handoff}}},
	})
}

// eachRouteAndRunwayTransition replaces each of the arrival's routes and each
// of the STAR's runway transitions with what f makes of it.
func (ar *Arrival) eachRouteAndRunwayTransition(e *util.ErrorLogger, f func(wps WaypointArray) WaypointArray) {
	ar.forEachRoute(e, f)
	ar.eachRunwayTransition(e, f)
}

// forEachRoute replaces each of the arrival's routes with what f makes of it.
// When each airport has its own route, errors that f logs to e name the
// airport. forEachRoute stores the results in a new slice or map, not the
// existing one, because a copy of the Arrival points to the same one.
func (ar *Arrival) forEachRoute(e *util.ErrorLogger, f func(wps WaypointArray) WaypointArray) {
	if ar.Waypoints.A != nil {
		wps := f(*ar.Waypoints.A)
		ar.Waypoints.A = &wps
	} else if ar.Waypoints.B != nil {
		routes := make(map[ICAOAirportCode]WaypointArray)
		for icao, wps := range util.SortedMap(*ar.Waypoints.B) {
			e.Push("Airport " + string(icao))
			routes[icao] = f(wps)
			e.Pop()
		}
		ar.Waypoints.B = &routes
	}
}

// routesToValidate returns the arrival's routes for checks that log errors
// to e. When each airport has its own route, the errors that a check logs
// for a route name the airport.
func (ar *Arrival) routesToValidate(e *util.ErrorLogger) iter.Seq[WaypointArray] {
	return func(yield func(WaypointArray) bool) {
		if ar.Waypoints.A != nil {
			yield(*ar.Waypoints.A)
		} else if ar.Waypoints.B != nil {
			for icao, wps := range util.SortedMap(*ar.Waypoints.B) {
				e.Push("Airport " + string(icao))
				more := yield(wps)
				e.Pop()
				if !more {
					return
				}
			}
		}
	}
}

// eachRunwayTransition replaces each of the STAR's runway transitions with
// what f makes of it, with the error logger scoped to the airport and runway
// the transition serves.
func (ar *Arrival) eachRunwayTransition(e *util.ErrorLogger, f func(wps WaypointArray) WaypointArray) {
	for _, icao := range util.SortedMapKeys(ar.RunwayWaypoints) {
		e.Push("Airport " + string(icao))
		for _, rwy := range util.SortedMapKeys(ar.RunwayWaypoints[icao]) {
			e.Push("Runway " + string(rwy))
			ar.RunwayWaypoints[icao][rwy] = f(ar.RunwayWaypoints[icao][rwy])
			e.Pop()
		}
		e.Pop()
	}
}

// checkSpawnLeg logs an error if a "spawn" offset puts the aircraft on legs
// that differ between the arrival's airports. The offset moves the aircraft
// along the leg from the spawn fix to the next fix, so if the routes to the
// airports continue to different fixes, the aircraft would spawn at a
// different point for each airport. All of an arrival's routes must start at
// the same point. A route that ends at the spawn fix has no leg to compare;
// starWaypointsFrom logged an error for it.
func (ar *Arrival) checkSpawnLeg(spawnPoint string, e *util.ErrorLogger) {
	var legs []string
	next := make(map[string]bool)
	for _, icao := range ar.Airports {
		wps := ar.Route(icao)
		if i := wps.nextChartedFix(0); i < len(wps) {
			legs = append(legs, string(icao)+" to "+wps[i].Fix)
			next[wps[i].Fix] = true
		}
	}
	if len(next) > 1 {
		e.ErrorString(`"spawn" %q: the routes leave %s on different legs (%s), so the aircraft would spawn at a `+
			`different point for each airport. Spawn the arrival at a fix before the routes divide, or give `+
			`each airport its own arrival.`, ar.SpawnWaypoint, spawnPoint, strings.Join(legs, ", "))
	}
}

// applySpawnOffset moves the arrival's first waypoint the given fraction of
// the way along the leg after it, where "spawn" says the aircraft appears. The
// waypoint is moved rather than replaced so that it keeps the fix's altitude
// and speed restrictions, and its name takes the prefix synthesized waypoints
// have, since the aircraft no longer crosses the fix the CIFP charts.
func (ar *Arrival) applySpawnOffset(t float32) {
	if t == 0 {
		return
	}
	ar.forEachRoute(nil, func(wps WaypointArray) WaypointArray {
		if next := wps.nextChartedFix(0); next < len(wps) {
			wps[0].Location = math.Lerp2f(t, wps[0].Location, wps[next].Location)
			wps[0].Fix = "_" + wps[0].Fix
		}
		return wps
	})
}

// sameRunwayTransitions reports whether the two sets of runway transitions
// cover the same airports and runways with routes that match.
func sameRunwayTransitions(a, b map[ICAOAirportCode]map[RunwayID]WaypointArray,
	match func(WaypointArray, WaypointArray) bool) bool {
	return maps.EqualFunc(a, b, func(x, y map[RunwayID]WaypointArray) bool {
		return maps.EqualFunc(x, y, match)
	})
}

// chartedSTARRoute reports whether the arrival's hand-written route and
// runway transitions are the CIFP's STAR as charted, so that naming the STAR
// and where it joins would fly it the same way, and returns the
// "waypoint_actions" that give its own actions at the STAR's fixes.
//
// If the arrival serves one airport and has no "runway_waypoints", its route
// may also continue along one of the STAR's runway transitions, as aircraft
// that expect that runway fly it. Then it also returns the runway.
// approachRunway is the runway of the approach that the aircraft expect, or
// "" if they expect none; they fly the transition to that runway.
func (ar *Arrival) chartedSTARRoute(db Database, nmPerLongitude float32, magneticVariation float32,
	approachRunway RunwayID) (actions map[string]string, runway RunwayID, ok bool) {
	first, ok := ar.FirstWaypoint()
	if ar.STAR == "" || !ok {
		return nil, "", false
	}
	// Without a handoff of its own on the route to each airport, the arrival
	// would pick up the one vice adds partway along the first leg of a route
	// taken from the CIFP.
	if slices.ContainsFunc(ar.Airports, func(icao ICAOAirportCode) bool { return !ar.handedOff(icao) }) {
		return nil, "", false
	}

	var scratch util.ErrorLogger
	charted := Arrival{STAR: ar.STAR, Airports: ar.Airports}
	charted.takeSTARWaypoints(db, first.Fix, &scratch)
	if scratch.HaveErrors() || len(charted.AllRoutes()) == 0 {
		return nil, "", false
	}
	locate := func(wps WaypointArray) WaypointArray {
		return wps.InitializeLocations(db, nmPerLongitude, magneticVariation, false, &scratch)
	}
	charted.eachRouteAndRunwayTransition(&scratch, locate)
	if scratch.HaveErrors() {
		return nil, "", false
	}

	if len(ar.Airports) == 1 && len(ar.RunwayWaypoints) == 0 {
		icao := ar.Airports[0]
		runways := util.SortedMapKeys(charted.RunwayWaypoints[icao])
		if approachRunway != "" {
			runways = []RunwayID{approachRunway}
		}
		if i := slices.IndexFunc(runways, func(rwy RunwayID) bool {
			_, ok := charted.RunwayWaypoints[icao][rwy]
			return ok && ar.Route(icao).sameCourse(charted.runwayRoute(icao, rwy))
		}); i != -1 {
			runway = runways[i]
		}
	}
	// The route the charted arrival's aircraft fly into the airport.
	flown := func(icao ICAOAirportCode) WaypointArray {
		if runway != "" {
			return charted.runwayRoute(icao, runway)
		}
		return charted.Route(icao)
	}
	// The route to each airport must be the same as the STAR's route to it.
	// Its runway transitions must be too, unless the route runs on along
	// one of them.
	sameRoutes := func(match func(WaypointArray, WaypointArray) bool) bool {
		return !slices.ContainsFunc(ar.Airports, func(icao ICAOAirportCode) bool {
			return !match(ar.Route(icao), flown(icao))
		}) && (runway != "" || sameRunwayTransitions(ar.RunwayWaypoints, charted.RunwayWaypoints, match))
	}
	if !sameRoutes(WaypointArray.sameCourse) {
		return nil, "", false
	}

	actions = make(map[string]string)
	ok = true
	for _, icao := range ar.Airports {
		ok = ok && ar.Route(icao).addedActions(flown(icao), actions)
	}
	for _, icao := range util.SortedMapKeys(ar.RunwayWaypoints) {
		for _, rwy := range util.SortedMapKeys(ar.RunwayWaypoints[icao]) {
			ok = ok && ar.RunwayWaypoints[icao][rwy].addedActions(charted.RunwayWaypoints[icao][rwy], actions)
		}
	}
	if !ok {
		return nil, "", false
	}

	// Only redundant if the STAR with those actions is the arrival's route
	// exactly, not just closely: one entry adds its actions to every route
	// the fix is on, which is not always what the waypoints say.
	charted.WaypointActions = actions
	// No spawn point to give: addedActions derives its keys from waypoints the
	// route flies over, so none of them carries an offset.
	charted.addWaypointActions("", 0, &scratch)
	if scratch.HaveErrors() || !sameRoutes(WaypointArray.sameRoute) {
		return nil, "", false
	}
	return actions, runway, true
}

// checkChartedSTARRoute reports an arrival that spells out the STAR it names
// as the CIFP charts it, perhaps with one of its runway transitions; it
// should say where it joins the STAR instead. approachRunway is as for
// chartedSTARRoute.
func (ar *Arrival) checkChartedSTARRoute(db Database, nmPerLongitude float32, magneticVariation float32,
	approachRunway RunwayID, e *util.ErrorLogger) {
	actions, runway, ok := ar.chartedSTARRoute(db, nmPerLongitude, magneticVariation, approachRunway)
	if !ok {
		return
	}

	first, _ := ar.FirstWaypoint()
	give := []string{fmt.Sprintf(`"spawn": %q`, first.Fix)}
	if len(actions) > 0 {
		encoded, _ := json.Marshal(actions)
		give = append(give, fmt.Sprintf(`"waypoint_actions": %s`, encoded))
	}
	if runway != "" && approachRunway == "" {
		give = append(give, fmt.Sprintf(`"expect_runway": %q`, runway))
	}
	spelled := `"waypoints"`
	if len(ar.RunwayWaypoints) > 0 {
		spelled = `"waypoints" and "runway_waypoints"`
	}
	procedure := ar.STAR + " STAR"
	if runway != "" {
		procedure += " and its runway " + string(runway) + " transition"
	}
	e.ErrorString(`%s fly the %s as the CIFP charts it; drop them and give %s`,
		spelled, procedure, strings.Join(give, " and "))
}

func (ar *Arrival) Finalize(db Database, nmPerLongitude float32, magneticVariation float32,
	airports map[ICAOAirportCode]*Airport, controlPositions map[ControlPosition]*Controller, checkScratchpad func(string) bool,
	e *util.ErrorLogger) {
	defer e.CheckDepth(e.CurrentDepth())

	explicitRoute := len(ar.AllRoutes()) > 0
	historicalManual := ar.HistoricalProcedure && explicitRoute

	if ar.IsSTAR == nil {
		ar.IsSTAR = new(true)
	}

	if ar.FlightStripDisplayRoute != "" {
		r := strings.TrimPrefix(strings.TrimPrefix(ar.FlightStripDisplayRoute, "/."), "./")
		for word := range strings.FieldsSeq(r) {
			if strings.Contains(word, "/") {
				e.ErrorString(`"flight_strip_route" word %q contains a slash; did you mean "waypoints"?`, word)
			}
		}
	}

	switch {
	case ar.FlightStripDisplayRoute != "":
		e.Push("FlightStripDisplayRoute " + ar.FlightStripDisplayRoute)
	case ar.STAR != "":
		e.Push("Route " + ar.STAR)
	default:
		e.Push("Spawn " + ar.SpawnWaypoint)
	}
	defer e.Pop()

	if len(ar.Airports) == 0 {
		// An arrival that names no airports of its own serves the ones the FAA
		// charts its STAR for.
		if ar.STAR == "" {
			e.ErrorString(`must name the airports the arrival serves in "airports"`)
			return
		}
		ar.Airports = starAirports(db, ar.STAR, airports)
		if len(ar.Airports) == 0 {
			e.ErrorString("STAR %q isn't charted for any of the scenario's airports; "+
				`name the airports it serves in "airports"`, ar.STAR)
			return
		}
	} else {
		// Only the airports the scenario gives itself need checking;
		// starAirports picks from the scenario's own to begin with.
		slices.Sort(ar.Airports)
		for _, icao := range ar.Airports {
			if _, ok := airports[icao]; !ok {
				e.ErrorString("arrival airport %q unknown", icao)
			}
		}
	}

	for _, icao := range util.SortedMapKeys(ar.Airlines) {
		if !slices.Contains(ar.Airports, icao) {
			e.ErrorString(`"airlines" gives airlines into %q, which isn't one of the arrival's "airports"`, icao)
		}
	}

	if !historicalManual && ar.STAR != "" && explicitRoute {
		if !slices.ContainsFunc(ar.Airports, func(icao ICAOAirportCode) bool {
			_, ok := db.AirportSTARs(icao)[ar.STAR]
			return ok
		}) {
			e.ErrorString(`"star" %q isn't charted for any of the airports the arrival serves: %s`,
				ar.STAR, strings.Join(util.MapSlice(ar.Airports, func(icao ICAOAirportCode) string { return string(icao) }), ", "))
		}
	}

	if !explicitRoute {
		// STAR details are coming from the FAA CIFP; make sure
		// everything is ok so we don't get into trouble when we
		// spawn arrivals...
		if ar.STAR == "" {
			e.ErrorString(`must provide "star" if "waypoints" aren't given`)
			return
		}
		if ar.SpawnWaypoint == "" {
			e.ErrorString(`must specify "spawn" if "waypoints" aren't given with arrival`)
			return
		}

		spawnPoint, spawnTString, ok := strings.Cut(ar.SpawnWaypoint, "@")
		spawnT := float32(0)
		if ok {
			st, err := strconv.ParseFloat(spawnTString, 32)
			switch {
			case err != nil:
				e.ErrorString(`"spawn" offset %q: %v`, spawnTString, err)
			// Written so that a NaN, which ParseFloat returns without an
			// error, is rejected along with the out-of-range values.
			case !(st >= 0 && st < 1):
				e.ErrorString(`"spawn" offset %q: must be at least 0 and less than 1`, spawnTString)
			default:
				spawnT = float32(st)
			}
		}

		ar.takeSTARWaypoints(db, spawnPoint, e)
		if len(ar.AllRoutes()) == 0 {
			// takeSTARWaypoints logged an error for each airport.
			return
		}
		if spawnT > 0 {
			ar.checkSpawnLeg(spawnPoint, e)
		}

		// Before the handoff, so that one given at an offset counts as the
		// arrival's own.
		ar.addWaypointActions(spawnPoint, spawnT, e)
		ar.addAutomaticHandoff(spawnT)

		ar.forEachRoute(e, func(wps WaypointArray) WaypointArray {
			wps = wps.InitializeLocations(db, nmPerLongitude, magneticVariation, false, e)
			for i := range wps {
				wps[i].SetOnSTAR(true)
			}
			return wps
		})
		ar.eachRunwayTransition(e, func(wps WaypointArray) WaypointArray {
			wps = wps.InitializeLocations(db, nmPerLongitude, magneticVariation, false, e)
			for i := range wps {
				wps[i].SetOnSTAR(true)
			}
			wps.checkBasics(e, controlPositions, checkScratchpad)
			wps.checkProcedureActions(e)
			return wps
		})

		ar.applySpawnOffset(spawnT)
	} else {
		if len(ar.WaypointActions) > 0 {
			e.ErrorString(`"waypoint_actions" applies only to a route taken from the CIFP; ` +
				`put the actions in "waypoints"`)
		}
		if ar.Waypoints.B != nil {
			for _, icao := range util.SortedMapKeys(*ar.Waypoints.B) {
				if !slices.Contains(ar.Airports, icao) {
					e.ErrorString(`"waypoints" gives a route into %q, which isn't one of the arrival's "airports"`, icao)
				}
			}
			for _, icao := range ar.Airports {
				if _, ok := (*ar.Waypoints.B)[icao]; !ok {
					e.ErrorString(`"waypoints" gives no route into %q`, icao)
				}
			}
		}
		if slices.ContainsFunc(ar.AllRoutes(), func(wps WaypointArray) bool { return len(wps) < 2 }) {
			e.ErrorString(
				`must provide at least two "waypoints" for arrival ` +
					`(even if "runway_waypoints" are provided)`,
			)
			return
		}
		if ar.SpawnWaypoint != "" {
			e.ErrorString(`"spawn" cannot be specified if "waypoints" are provided`)
			return
		}

		ar.forEachRoute(e, func(wps WaypointArray) WaypointArray {
			wps = wps.InitializeLocations(db, nmPerLongitude, magneticVariation, false, e)

			// Mark the waypoints that are on the STAR. An enroute arrival often
			// starts at fixes before the STAR, so the marking starts at the
			// first waypoint on a STAR that the arrival serves. If no waypoint
			// is on one, mark them all: a historical scenario can name a STAR
			// that the current CIFP no longer has.
			start := slices.IndexFunc(wps, func(wp Waypoint) bool { return ar.onServedSTAR(db, wp.Fix) })
			if start == -1 {
				start = 0
			}
			for i := start; i < len(wps); i++ {
				wps[i].SetOnSTAR(true)
			}
			return wps
		})
		routes := ar.AllRoutes()
		if slices.ContainsFunc(routes, func(wps WaypointArray) bool { return len(wps) == 0 }) {
			// InitializeLocations returns an empty route only if every
			// waypoint names an airway. takeAirways logged an error for that.
			return
		}
		if slices.ContainsFunc(routes, func(wps WaypointArray) bool { return wps[0].Fix != routes[0][0].Fix }) {
			e.ErrorString(`the routes in "waypoints" must all start at the same fix`)
		}

		for ap, rwywp := range ar.RunwayWaypoints {
			e.Push("Airport " + string(ap))

			if err := db.CheckAirport("runway waypoints", ap); err != nil {
				e.Error(err)
				e.Pop()
				continue
			}

			for rwy, wp := range rwywp {
				e.Push("Runway " + string(rwy))

				if _, ok := LookupRunway(db, ap, rwy); !ok {
					e.ErrorString("runway %q is unknown. Options: %s", rwy, db.ValidRunways(ap))
				}

				wp = wp.InitializeLocations(db, nmPerLongitude, magneticVariation, false, e)
				if len(wp) == 0 {
					// InitializeLocations returns an empty route only if every
					// waypoint names an airway. takeAirways logged an error for that.
					e.Pop()
					continue
				}

				for i := range wp {
					wp[i].SetOnSTAR(true)
				}
				wp.checkProcedureActions(e)

				if route := ar.Route(ap); len(route) > 0 {
					last := route[len(route)-1]
					if wp[0].Fix != last.Fix {
						e.ErrorString(
							`initial "runway_waypoints" fix must match ` +
								`last "waypoints" fix`,
						)
					}

					// For the check, splice together the last common
					// waypoint and the runway waypoints.  This will give
					// us a repeated first fix, but this way we can check
					// compliance with restrictions at that fix...
					ewp := append([]Waypoint{last}, wp...)
					approachAssigned := ar.ExpectApproach.A != nil || ar.ExpectApproach.B != nil
					WaypointArray(ewp).CheckArrival(e, controlPositions, approachAssigned, checkScratchpad)
				}

				e.Pop()
			}
			e.Pop()
		}

		if !historicalManual && *ar.IsSTAR {
			ar.checkChartedSTARRoute(db, nmPerLongitude, magneticVariation, ar.approachRunway(airports, ar.Airports[0]), e)
		}
	}

	for wps := range ar.routesToValidate(e) {
		wps.checkProcedureActions(e)
	}
	ar.resolveHoldingFix(db, e)

	// Which STAR the waypoints fly: one the arrival doesn't name it should,
	// and one it does name should be the one they fly.
	if !historicalManual && *ar.IsSTAR {
		for wps := range ar.routesToValidate(e) {
			star, run, namedRun := ar.followedSTAR(db, wps)
			switch {
			case ar.STAR == "" && star != "":
				// An arrival that gives "star_feeds" takes traffic from several STARs
				// and flies the stretch they share, so there is no one STAR to ask it
				// to name.
				if len(ar.STARFeeds) == 0 {
					e.ErrorString(`the arrival's waypoints follow the %s STAR; give it in "star"`, star)
				}
			case ar.STAR != "" && star != "" && ProcedureBase(star) != ProcedureBase(ar.STAR) &&
				run-namedRun >= starRunMargin:
				e.ErrorString(`"star" is %s but the waypoints fly %d of the %s STAR's legs in a row and %d of %s's`,
					ar.STAR, run, star, namedRun, ar.STAR)
			}
		}
	}
	for _, star := range ar.STARFeeds {
		if !slices.ContainsFunc(ar.Airports, func(icao ICAOAirportCode) bool {
			_, ok := db.AirportSTARs(icao)[star]
			return ok
		}) {
			e.ErrorString(`"star_feeds" %q isn't charted for any of the airports the arrival serves: %s`,
				star, strings.Join(util.MapSlice(ar.Airports, func(icao ICAOAirportCode) string { return string(icao) }), ", "))
		}
	}

	approachAssigned := ar.ExpectApproach.A != nil || ar.ExpectApproach.B != nil
	for wps := range ar.routesToValidate(e) {
		wps.CheckArrival(e, controlPositions, approachAssigned, checkScratchpad)
	}

	var airlines []routedAirline
	for icao, als := range util.SortedMap(ar.Airlines) {
		var into []routedAirline
		for _, al := range als {
			into = append(into, routedAirline{al.AirlineSpecifier, al.Airport, icao})
		}
		checkAirlineSpeeds(db, into, ar.SpeedFloor(icao), e)
		airlines = append(airlines, into...)
	}
	checkAirlineCeilings(db, airlines, ar.InitialAltitudes, e)

	for _, arrivalAirport := range ar.Airports {
		e.Push("Arrival airport " + string(arrivalAirport))
		for i := range ar.Airlines[arrivalAirport] {
			ar.Airlines[arrivalAirport][i].Check(db, e)
			if err := db.CheckAirport("departure", ar.Airlines[arrivalAirport][i].Airport); err != nil {
				e.Error(err)
			}
		}
		if ap, ok := airports[arrivalAirport]; ok {
			for _, appr := range ar.joinableApproaches(ap, arrivalAirport) {
				ar.approachRoute(arrivalAirport, appr).checkApproachJoins(appr, e)
			}
		}
		e.Pop()
	}

	// The arrival airports were checked above, so a missing one is not
	// reported again.
	checkExpected := func(airport ICAOAirportCode, id string) {
		ap, ok := airports[airport]
		if !ok {
			return
		}
		if rwy, ok := strings.CutPrefix(id, visualApproachPrefix); ok {
			// A visual approach is flown by reference to the airport's
			// other approaches to the runway.
			if _, ok := LookupRunway(db, airport, RunwayID(rwy)); !ok {
				e.ErrorString(`arrival airport %q doesn't have a runway %q for "expect_approach" %q`, airport, rwy, id)
			} else if len(ap.ApproachesToRunway(RunwayID(rwy))) == 0 {
				e.ErrorString(`arrival airport %q has no approach to runway %q for the visual approach in "expect_approach"`,
					airport, rwy)
			}
		} else if _, ok := ap.Approaches[id]; !ok {
			e.ErrorString(`arrival airport %q doesn't have a %q approach for "expect_approach"`, airport, id)
		}
	}
	ar.checkExpectations("expect_approach", ar.ExpectApproach, checkExpected, e)
	ar.checkExpectedRunways(db, e)

	if len(ar.InitialAltitudes) == 0 {
		e.ErrorString(`must specify at least one "initial_altitude"`)
	} else {
		// Make sure no possible initial altitude is below any of the
		// altitude restrictions.
		for _, alt := range ar.InitialAltitudes {
			a := float32(alt)
			for _, wps := range ar.AllRoutes() {
				for _, wp := range wps {
					if wp.AltitudeRestriction() != nil &&
						wp.AltitudeRestriction().TargetAltitude(a) > a {
						e.ErrorString(`"initial_altitude" %d is below altitude restriction at %q`, alt, wp.Fix)
					}
				}
			}
		}
	}

	checkAssignedAltitudes(ar.AssignedAltitudes, ar.InitialAltitudes, e)

	if ar.InitialSpeed.IsZero() {
		e.ErrorString(`must specify "initial_speed"`)
	} else {
		checkSpeed(e, `"initial_speed"`, ar.InitialSpeed)
	}

	if !ar.SpeedRestriction.IsZero() {
		checkSpeedRange(e, ar.SpeedRestriction)
	}

	if ar.InitialController == "" {
		e.ErrorString(`"initial_controller" missing`)
	} else if _, ok := controlPositions[ar.InitialController]; !ok && ar.InitialController != NoInitialController {
		e.ErrorString(`controller %q not found for "initial_controller"`, ar.InitialController)
	}

	if !checkScratchpad(ar.Scratchpad) {
		e.ErrorString("%s: invalid scratchpad", ar.Scratchpad)
	}
	if !checkScratchpad(ar.SecondaryScratchpad) {
		e.ErrorString("%s: invalid secondary scratchpad", ar.SecondaryScratchpad)
	}

	if ar.ERAM != nil {
		ar.ERAM.CheckInbound(len(ar.AssignedAltitudes) > 0, ar.Scratchpad, ar.SecondaryScratchpad, e)
	}
}

// checkExpectations calls check for each airport and value that an
// "expect_approach" or "expect_runway" field, named by field, gives. A single
// value is only allowed for an arrival into a single airport.
func (ar *Arrival) checkExpectations(field string, v util.OneOf[string, map[ICAOAirportCode]string],
	check func(airport ICAOAirportCode, value string), e *util.ErrorLogger) {
	if v.A != nil {
		if len(ar.Airports) > 1 {
			e.ErrorString(`There are multiple arrival airports but only one value in %q; `+
				`give one for each of them instead`, field)
		}
		check(ar.Airports[0], *v.A)
	} else if v.B != nil {
		for _, airport := range util.SortedMapKeys(*v.B) {
			if !slices.Contains(ar.Airports, airport) {
				e.ErrorString(`airport %q is listed in %q but is not in arrival airports`, airport, field)
				continue
			}
			check(airport, (*v.B)[airport])
		}
	}
}

// checkExpectedRunways checks that each runway "expect_runway" gives is one
// of the airport's runways, at an airport for which "expect_approach" gives
// no approach.
func (ar *Arrival) checkExpectedRunways(db Database, e *util.ErrorLogger) {
	ar.checkExpectations("expect_runway", ar.ExpectRunway, func(airport ICAOAirportCode, rwy string) {
		if ar.ExpectedApproach(airport) != "" {
			e.ErrorString(`"expect_approach" already gives the runway into %q; remove "expect_runway"`, airport)
		}
		if r, ok := LookupRunway(db, airport, RunwayID(rwy)); !ok || string(r.Id) != rwy {
			e.ErrorString(`"expect_runway": %q has no runway %q. Options: %s`, airport, rwy, db.ValidRunways(airport))
		}
	}, e)
}

func (ar Arrival) GetRunwayWaypoints(airport ICAOAirportCode, rwy RunwayID) WaypointArray {
	if ap, ok := ar.RunwayWaypoints[airport]; !ok {
		return nil
	} else if wp, ok := ap[rwy]; !ok {
		return nil
	} else {
		return wp
	}
}
