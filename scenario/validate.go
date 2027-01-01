// scenario/validate.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"fmt"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// checkArrivalSpawnAltitude flags an arrival whose initial altitude is
// too high to meet its first "at or below" restriction given the distance
// to that waypoint. Assumes 2500 fpm descent at 250 kts ground speed. If
// multiple spawn altitudes are configured, each is checked, except those
// that come with an assigned altitude.
func checkArrivalSpawnAltitude(arr av.Arrival, e *util.ErrorLogger) {
	for _, route := range arr.AllRoutes() {
		checkRouteSpawnAltitude(arr, route, e)
	}
}

// checkSpawnDistance reports an inbound route whose aircraft spawn farther
// from the facility's center than an ARTCC's or a TRACON's traffic plausibly
// comes from. A misspelled fix that names one far away is the usual cause.
func checkSpawnDistance(sg *Group, spawn av.Waypoint, e *util.ErrorLogger) {
	limit := util.Select(db.DB.IsARTCC(sg.facility()), float32(1000), float32(300))
	if d := math.NMDistance2LL(spawn.Location, sg.FacilityConfig.FacilityAdaptation.Center.Point2LL); d > limit {
		// A "spawn" offset prefixes the fix's name with "_".
		fix := strings.TrimPrefix(spawn.Fix, "_")
		e.ErrorString("aircraft spawn at %q, %.0f nm from the facility's center; they must spawn within %.0f nm%s",
			fix, d, limit, av.SuggestFixes(sg, fix, math.Point2LL{}))
	}
}

// checkRouteSpawnAltitude checks the arrival's initial altitudes against one
// of its routes.
func checkRouteSpawnAltitude(arr av.Arrival, route av.WaypointArray, e *util.ErrorLogger) {
	for i, alt := range arr.InitialAltitudes {
		if arr.AssignedAltitudeAt(i) > 0 {
			continue
		}
		spawnAlt := float32(alt)
		dist := float32(0)

		for i, wp := range route {
			if i > 0 {
				dist += math.NMDistance2LL(route[i-1].Location, wp.Location)
			}
			if wp.Flags&av.WaypointFlagHasAltRestriction == 0 {
				continue
			}
			restr := wp.AltRestriction

			// Only care about "at or below" constraints that require descent.
			upperBound := restr.Range[1]
			if upperBound == av.MaxAltitude || spawnAlt <= upperBound {
				continue
			}

			// Conservative estimate: 2500 fpm descent at 250 kts ground speed.
			const descentRate = 2500
			const gs = 250
			eta := float32(dist) / gs * 3600 // seconds
			maxDescent := float32(descentRate) * eta / 60

			needed := spawnAlt - upperBound
			if needed > maxDescent {
				e.ErrorString("arrival %s spawns at %.0f ft but restriction [%.0f,%.0f] at %s is %.1f nm away "+
					"(need %.0f ft descent, max achievable ~%.0f ft)",
					arr.STAR, spawnAlt,
					restr.Range[0], restr.Range[1], wp.Fix, dist,
					needed, maxDescent)
			}

			// Only check the first altitude restriction that requires descent.
			break
		}
	}
}

// checkERAMEntriesUnused reports "eram" data block entries in a TRACON
// scenario group, where the flight plan fields they set are never displayed.
func checkERAMEntriesUnused(sg *Group, e *util.ErrorLogger) {
	if sg.ARTCC != "" {
		return
	}

	const unused = `"eram" data block entries are only used at ARTCC facilities`

	for _, name := range util.SortedMapKeys(sg.InboundFlows) {
		flow := sg.InboundFlows[name]
		if slices.ContainsFunc(flow.Arrivals, func(ar av.Arrival) bool { return ar.ERAM != nil }) ||
			slices.ContainsFunc(flow.Overflights, func(of av.Overflight) bool { return of.ERAM != nil }) {
			e.Push("Inbound flow " + name)
			e.ErrorString(unused)
			e.Pop()
		}
	}

	for _, icao := range util.SortedMapKeys(sg.Airports) {
		for _, rwy := range util.SortedMapKeys(sg.Airports[icao].DepartureRoutes) {
			exits := sg.Airports[icao].DepartureRoutes[rwy]
			for _, exit := range util.SortedMapKeys(exits) {
				if slices.ContainsFunc(exits[exit], func(er *av.ExitRoute) bool { return er.ERAM != nil }) {
					e.Push(fmt.Sprintf("Airport %s runway %s exit %s", icao, rwy, exit))
					e.ErrorString(unused)
					e.Pop()
				}
			}
		}
	}
}

// checkFlowNameRevisions reports an inbound flow whose name carries a STAR
// revision the FAA CIFP doesn't chart. The name is only a label--the arrivals'
// "star" is what they fly and is validated exactly--so nothing else notices it
// going stale, and it is what the arrivals list shows the controller.
func checkFlowNameRevisions(name string, airports map[av.ICAOAirportCode]*av.Airport, e *util.ErrorLogger) {
	for _, token := range strings.FieldsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		proc, ok := leadingProcedureName(token)
		if !ok {
			continue
		}
		if current := currentRevisions(proc, chartedSTARs(maps.Keys(airports))); current != nil {
			e.ErrorString("%s in the name isn't a STAR the FAA CIFP charts; the current revision is %s",
				proc, strings.Join(current, ", "))
		}
	}
}

// checkRouteRevisions reports the SID and STAR names that a scenario writes
// out itself and that carry a revision the FAA CIFP doesn't chart: the "sid"
// of a departure route, a SID or a destination's STAR named in a departure's
// "waypoints", and a STAR in an arrival's or overflight's "flight_strip_route".
// As with flow names, these are labels that the controller sees on flight
// strips, while what is flown comes from the waypoints or matches procedures by
// their base names, so nothing else notices them going stale.
func checkRouteRevisions(sg *Group, e *util.ErrorLogger) {
	// A token is checked only if it is a whole procedure name; NRS
	// waypoints such as KD66Y start like one.
	check := func(token, kind string, charted iter.Seq[string], where string) {
		if proc, ok := leadingProcedureName(token); ok && proc == token {
			if current := currentRevisions(proc, charted); current != nil {
				e.ErrorString("%s: %s isn't a %s the FAA CIFP charts; the current revision is %s",
					where, proc, kind, strings.Join(current, ", "))
			}
		}
	}

	for icao, ap := range util.SortedMap(sg.Airports) {
		e.Push("Airport " + string(icao))
		sids := maps.Keys(db.DB.Airports[icao].SIDs)
		named := make(map[string]bool) // a SID many routes share is reported once
		for _, exits := range util.SortedMap(ap.DepartureRoutes) {
			for _, routes := range util.SortedMap(exits) {
				for _, er := range routes {
					if sid, _, _ := strings.Cut(er.SID, "."); !named[sid] {
						named[sid] = true
						check(sid, "SID", sids, `"sid"`)
					}
				}
			}
		}
		for _, dep := range ap.Departures {
			where := fmt.Sprintf("departure to %s %q", dep.Destination, dep.WaypointsString)
			for token := range strings.FieldsSeq(dep.WaypointsString) {
				check(token, "SID", sids, where)
				check(token, "STAR", chartedSTARs(slices.Values([]av.ICAOAirportCode{dep.Destination})), where)
			}
		}
		e.Pop()
	}

	for name, flow := range util.SortedMap(sg.InboundFlows) {
		e.Push("Inbound flow " + name)
		for _, ar := range flow.Arrivals {
			for token := range strings.FieldsSeq(ar.FlightStripDisplayRoute) {
				check(token, "STAR", chartedSTARs(slices.Values(ar.Airports)), `"flight_strip_route"`)
			}
		}
		for _, of := range flow.Overflights {
			destinations := util.MapSlice(of.Airlines, func(al av.OverflightAirline) av.ICAOAirportCode { return al.ArrivalAirport })
			for token := range strings.FieldsSeq(of.FlightStripDisplayRoute) {
				check(token, "STAR", chartedSTARs(slices.Values(destinations)), `"flight_strip_route"`)
			}
		}
		e.Pop()
	}
}

// currentRevisions returns the revisions of proc's procedure among charted
// when proc itself isn't one of them: the names that a stale revision should
// be updated to. It returns nil when proc is charted and when nothing of its
// name is, as when the token naming it isn't a procedure at all.
func currentRevisions(proc string, charted iter.Seq[string]) []string {
	var current []string
	for name := range charted {
		if name == proc {
			return nil
		}
		if av.ProcedureBase(name) == av.ProcedureBase(proc) {
			current = append(current, name)
		}
	}
	slices.Sort(current)
	return slices.Compact(current)
}

// chartedSTARs returns the STARs the FAA CIFP charts at the airports.
func chartedSTARs(airports iter.Seq[av.ICAOAirportCode]) iter.Seq[string] {
	return func(yield func(string) bool) {
		for icao := range airports {
			for star := range db.DB.Airports[icao].STARs {
				if !yield(star) {
					return
				}
			}
		}
	}
}

// leadingProcedureName returns the SID or STAR name at the start of a token:
// two to five letters and the revision number after them, as in the LAIKS3 of
// an inbound flow named LAIKS3S.
func leadingProcedureName(token string) (string, bool) {
	n := 0
	for n < len(token) && token[n] >= 'A' && token[n] <= 'Z' {
		n++
	}
	if n < 2 || n > 5 || n == len(token) || token[n] < '0' || token[n] > '9' {
		return "", false
	}
	return token[:n+1], true
}

// checkInboundAssignments reports an "inbound_assignments" entry in a facility
// config that names no inbound flow. An assignment a single scenario doesn't
// use is fine--the config covers every flow in the facility--but one that no
// scenario group of the facility defines at all is left over from a renamed
// flow and quietly assigns nothing.
func checkInboundAssignments(scenarioGroups map[string]map[string]*Group, e *util.ErrorLogger) {
	for facility, groups := range util.SortedMap(scenarioGroups) {
		flows := make(map[string]struct{})
		for _, sg := range groups {
			for name := range sg.InboundFlows {
				flows[name] = struct{}{}
			}
		}

		// The groups of a facility carry copies of the same config, so
		// gather the dead names before reporting any of them.
		dead := make(map[string]map[string]struct{}) // configuration id -> flow names
		for _, sg := range groups {
			for id, config := range sg.FacilityConfig.FacilityAdaptation.Configurations {
				for flow := range config.InboundAssignments {
					if _, ok := flows[flow]; ok {
						continue
					}
					if dead[id] == nil {
						dead[id] = make(map[string]struct{})
					}
					dead[id][flow] = struct{}{}
				}
			}
		}

		for _, id := range util.SortedMapKeys(dead) {
			for _, flow := range util.SortedMapKeys(dead[id]) {
				e.ErrorString(`%s: configurations: %s: inbound_assignments: %q names no inbound flow`,
					facility, id, flow)
			}
		}
	}
}

// checkAssignedArrivalsHandOff reports the arrivals of a flow that
// "inbound_assignments" gives to a human position but whose route never hands
// them off. That position's scope shows them as its own from the start, yet
// the handoff never comes. A flow that virtual controllers work all the way
// needs no assignment, so it isn't reported. Overflights are exempt: a flow
// may mix ones that only pass through with ones that the human works.
func checkAssignedArrivalsHandOff(sg *Group, s *Scenario, e *util.ErrorLogger) {
	isHuman := s.ControllerConfiguration.DefaultConsolidation.IsHumanPosition
	for name, rates := range util.SortedMap(s.InboundFlowDefaultRates) {
		flow, ok := sg.InboundFlows[name]
		tcp := s.ControllerConfiguration.InboundAssignments[name]
		if !ok || !isHuman(tcp) {
			continue
		}
		for _, ar := range flow.Arrivals {
			if isHuman(ar.InitialController) {
				continue
			}
			for _, icao := range ar.Airports {
				if _, ok := rates[string(icao)]; !ok || ar.HandedOff(icao) {
					continue
				}
				e.ErrorString(`inbound flow %q is assigned to %q in "inbound_assignments" but the %s arrival `+
					`with route %q is never handed off. Add a "/ho" to the route or, if virtual controllers `+
					`work the flow all the way, remove its assignment`, name, tcp, icao, ar.Route(icao).RouteString())
			}
		}
	}
}

// validateSTARSFixPairCoverage checks that every active inbound flow with a
// generic /ho, every active non-virtual departure, and every arrival runway
// with split departure ownership resolves to a valid TCP for the scenario's
// active configuration plan. When a flow restricts its aircraft classes, each
// admitted class is checked so mismatched class-specific rules are caught.
func validateSTARSFixPairCoverage(sg *Group, s *Scenario, e *util.ErrorLogger) {
	fa := &sg.FacilityConfig.FacilityAdaptation
	fpCfg := fa.FixPairConfiguration
	plan := s.ConfigurationString
	controlPositions := sg.FacilityConfig.ControlPositions
	isHuman := s.ControllerConfiguration.DefaultConsolidation.IsHumanPosition
	isVirtual := func(pos av.ControlPosition) bool {
		if pos == "" {
			return false
		}
		_, ok := controlPositions[sim.TCP(pos)]
		return ok && !isHuman(sim.TCP(pos))
	}

	if fpCfg == nil {
		for name, rates := range util.SortedMap(s.InboundFlowDefaultRates) {
			flow, ok := sg.InboundFlows[name]
			if !ok {
				continue
			}
			needsFixPair := false
			for i := range flow.Arrivals {
				ar := &flow.Arrivals[i]
				for _, icao := range ar.Airports {
					if _, ok := rates[string(icao)]; !ok {
						continue
					}
					if ar.InitialController == "" || ar.Route(icao).HasHumanHandoff() {
						needsFixPair = true
					}
					for _, rwWps := range ar.RunwayWaypoints[icao] {
						if rwWps.HasHumanHandoff() {
							needsFixPair = true
						}
					}
				}
			}
			if _, ok := rates["overflights"]; ok {
				for i := range flow.Overflights {
					of := &flow.Overflights[i]
					if of.InitialController == "" || of.Waypoints.HasHumanHandoff() {
						needsFixPair = true
					}
				}
			}
			if needsFixPair {
				e.ErrorString(`inbound flow %q needs a controller assignment but facility has no "fix_pair_configuration"`, name)
			}
		}
		for _, dr := range s.DepartureRunways {
			ap := sg.Airports[dr.Airport]
			if ap == nil || isVirtual(ap.DepartureController) {
				continue
			}
			for fix, routes := range ap.DepartureRoutes[dr.Runway] {
				if dr.Category != "" && ap.ExitCategory(fix) != dr.Category {
					continue
				}
				for _, route := range routes {
					if !isVirtual(route.DepartureController) {
						e.ErrorString(`departure %s/%s needs a controller assignment but facility has no "fix_pair_configuration"`,
							dr.Airport, dr.Runway)
						return
					}
				}
			}
		}
		return
	}

	// Pick one representative aircraft type per AircraftClass from the perf DB
	// for flows without explicit scenario airlines.
	classSamples := make(map[av.AircraftClass]string)
	for _, icao := range util.SortedMapKeys(db.DB.AircraftPerformance) {
		cls := av.AircraftClassOf(db.Lookups{}, icao)
		if cls != 0 && classSamples[cls] == "" {
			classSamples[cls] = icao
		}
	}
	sampleACTypes := func(admitted av.AircraftClass, airlineAC []av.FleetAircraft) []string {
		var types []string
		seenClass := make(map[av.AircraftClass]bool)
		for _, ac := range airlineAC {
			if !admitted.Matches(db.Lookups{}, ac.ICAO) {
				continue
			}
			cls := av.AircraftClassOf(db.Lookups{}, ac.ICAO)
			if !seenClass[cls] {
				seenClass[cls] = true
				types = append(types, ac.ICAO)
			}
		}
		if len(types) > 0 {
			return types
		}
		for _, cls := range []av.AircraftClass{
			av.AircraftClassNonheavyJet,
			av.AircraftClassHeavyJet,
			av.AircraftClassTurboprop,
			av.AircraftClassProp,
		} {
			if admitted == 0 || admitted&cls != 0 {
				if icao := classSamples[cls]; icao != "" {
					types = append(types, icao)
				}
			}
		}
		if len(types) == 0 {
			return []string{""}
		}
		return types
	}

	addVirtualController := func(tcp sim.TCP) {
		if tcp != "" && !isHuman(tcp) && !slices.Contains(s.VirtualControllers, tcp) {
			s.VirtualControllers = append(s.VirtualControllers, tcp)
		}
	}

	activeRunways := sim.ActiveRunwayIDs(s.DepartureRunways, s.ArrivalRunways)
	humanArrivalAirports := make(map[av.ICAOAirportCode]bool)

	// 1. Validate active inbound flows (arrivals and overflights).
	for name, rates := range util.SortedMap(s.InboundFlowDefaultRates) {
		flow, ok := sg.InboundFlows[name]
		if !ok {
			continue
		}
		for i := range flow.Arrivals {
			ar := &flow.Arrivals[i]
			routeStr := sim.ArrivalRouteString(ar)
			for _, icao := range ar.Airports {
				if _, ok := rates[string(icao)]; !ok {
					continue
				}
				baseWps := ar.Route(icao)
				hasGenericHO := baseWps.HasHumanHandoff()
				hasNamedHumanHO := slices.ContainsFunc(baseWps.HandoffControllers(), func(p av.ControlPosition) bool {
					return isHuman(sim.TCP(p))
				})
				for _, rwWps := range ar.RunwayWaypoints[icao] {
					if rwWps.HasHumanHandoff() {
						hasGenericHO = true
					}
					if slices.ContainsFunc(rwWps.HandoffControllers(), func(p av.ControlPosition) bool {
						return isHuman(sim.TCP(p))
					}) {
						hasNamedHumanHO = true
					}
				}
				if isHuman(sim.TCP(ar.InitialController)) || hasNamedHumanHO {
					humanArrivalAirports[icao] = true
				}
				if !hasGenericHO && ar.InitialController != "" {
					continue
				}

				wps := append(baseWps.Clone(), av.Waypoint{})
				var fieldElev float32
				if ap, ok := db.DB.Airports[icao]; ok {
					wps[len(wps)-1] = av.Waypoint{Fix: string(icao), Location: ap.Location}
					fieldElev = float32(ap.Elevation)
				} else {
					wps = wps[:len(wps)-1]
				}
				var airlineAC []av.FleetAircraft
				for _, al := range ar.Airlines[icao] {
					airlineAC = append(airlineAC, al.Aircraft(db.Lookups{})...)
				}
				levels := sim.InboundAssignedLevels(baseWps, ar.AssignedAltitudes, ar.InitialAltitudes)
				var cruiseAlts []int
				for _, ca := range ar.CruiseAltitudes {
					if ca > 0 && !slices.Contains(cruiseAlts, ca) {
						cruiseAlts = append(cruiseAlts, ca)
					}
				}
				if len(cruiseAlts) == 0 {
					cruiseAlts = []int{0}
				}
				reported := false
				for _, acType := range sampleACTypes(ar.Aircraft, airlineAC) {
					for _, lvl := range levels {
						for _, ca := range cruiseAlts {
							fpLvl := lvl.AssignedLevel
							cruiseAlt := lvl.InitAlt
							if ca > 0 {
								fpLvl = ca / 100
								cruiseAlt = float32(ca)
							}
							pair, tcp, matched := sim.ResolveFixPair(fa, sg.ERAMCoordination, plan, sim.FixPairQuery{
								FlightType:    av.FlightTypeArrival,
								Waypoints:     wps,
								Route:         routeStr,
								ExitFix:       db.AirportDisplayId(icao),
								DestAirport:   icao,
								IsRNAV:        ar.IsRNAV,
								ACType:        acType,
								AssignedLevel: lvl.AssignedLevel,
								FixPairLevel:  fpLvl,
								CruiseAlt:     cruiseAlt,
								FieldElev:     fieldElev,
								ActiveRunways: activeRunways,
							})
							if !matched {
								if !reported {
									e.ErrorString(`inbound flow %q (%s arrival): fix pair [%s, %s] has no assignment in "fix_pair_configuration" for plan %q`,
										name, icao, pair.Entry, pair.Exit, plan)
									reported = true
								}
								continue
							}
							if _, exists := controlPositions[tcp]; !exists {
								if !reported {
									e.ErrorString(`inbound flow %q (%s arrival): fix pair [%s, %s] assigns to %q which is not in "control_positions"`,
										name, icao, pair.Entry, pair.Exit, tcp)
									reported = true
								}
								continue
							}
							if isHuman(tcp) {
								humanArrivalAirports[icao] = true
							} else {
								addVirtualController(tcp)
							}
						}
					}
				}
			}
		}

		if _, ok := rates["overflights"]; ok {
			for i := range flow.Overflights {
				of := &flow.Overflights[i]
				if !of.Waypoints.HasHumanHandoff() && of.InitialController != "" {
					continue
				}
				routeStr := util.Select(of.FlightStripDisplayRoute != "", of.FlightStripDisplayRoute, of.Waypoints.RouteString())
				byDest := make(map[av.ICAOAirportCode][]av.FleetAircraft)
				for _, al := range of.Airlines {
					byDest[al.ArrivalAirport] = append(byDest[al.ArrivalAirport], al.Aircraft(db.Lookups{})...)
				}
				if len(byDest) == 0 {
					byDest[""] = nil
				}
				levels := sim.InboundAssignedLevels(of.Waypoints, of.AssignedAltitudes, of.InitialAltitudes)
				var cruiseAlts []int
				for _, ca := range of.CruiseAltitudes {
					if ca > 0 && !slices.Contains(cruiseAlts, ca) {
						cruiseAlts = append(cruiseAlts, ca)
					}
				}
				if len(cruiseAlts) == 0 {
					cruiseAlts = []int{0}
				}
				reported := false
				for _, dest := range util.SortedMapKeys(byDest) {
					for _, acType := range sampleACTypes(0, byDest[dest]) {
						for _, lvl := range levels {
							for _, ca := range cruiseAlts {
								fpLvl := lvl.AssignedLevel
								cruiseAlt := lvl.InitAlt
								if ca > 0 {
									fpLvl = ca / 100
									cruiseAlt = float32(ca)
								}
								pair, tcp, matched := sim.ResolveFixPair(fa, sg.ERAMCoordination, plan, sim.FixPairQuery{
									FlightType:    of.TypeOfFlight,
									Waypoints:     of.Waypoints,
									Route:         routeStr,
									DestAirport:   dest,
									IsRNAV:        of.IsRNAV,
									ACType:        acType,
									AssignedLevel: lvl.AssignedLevel,
									FixPairLevel:  fpLvl,
									CruiseAlt:     cruiseAlt,
									FieldElev:     cruiseAlt,
									ActiveRunways: activeRunways,
								})
								if !matched {
									if !reported {
										e.ErrorString(`inbound flow %q (overflight %d): fix pair [%s, %s] has no assignment in "fix_pair_configuration" for plan %q`,
											name, i, pair.Entry, pair.Exit, plan)
										reported = true
									}
								} else if _, exists := controlPositions[tcp]; !exists {
									if !reported {
										e.ErrorString(`inbound flow %q (overflight %d): fix pair [%s, %s] assigns to %q which is not in "control_positions"`,
											name, i, pair.Entry, pair.Exit, tcp)
										reported = true
									}
								} else {
									addVirtualController(tcp)
								}
							}
						}
					}
				}
			}
		}
	}

	// 2. Validate active non-virtual departures.
	arrivalAirports := make(map[av.ICAOAirportCode]bool)
	for _, ar := range s.ArrivalRunways {
		arrivalAirports[ar.Airport] = true
	}
	isLocalArrivalAirport := func(icao av.ICAOAirportCode) bool {
		if arrivalAirports[icao] {
			return true
		}
		ap, ok := sg.Airports[icao]
		return ok && len(ap.Approaches) > 0
	}
	sharedTRACON := func(a, b av.ICAOAirportCode) bool {
		apA, ok1 := db.DB.Airports[a]
		apB, ok2 := db.DB.Airports[b]
		return ok1 && ok2 && apA.TRACON != "" && apA.TRACON == apB.TRACON
	}

	for _, dr := range s.DepartureRunways {
		ap := sg.Airports[dr.Airport]
		if ap == nil {
			continue
		}
		apVirtual := isVirtual(ap.DepartureController)
		var depElev float32
		if depAp, ok := db.DB.Airports[dr.Airport]; ok {
			depElev = float32(depAp.Elevation)
		}
		for _, exitID := range util.SortedMapKeys(ap.DepartureRoutes[dr.Runway]) {
			if dr.Category != "" && ap.ExitCategory(exitID) != dr.Category {
				continue
			}
			exitRoutes := ap.DepartureRoutes[dr.Runway][exitID]
			for _, route := range exitRoutes {
				if (apVirtual || isVirtual(route.DepartureController)) && !route.Waypoints.HasHumanHandoff() {
					continue
				}

				type depCase struct {
					dep       *av.Departure
					localDest av.ICAOAirportCode
				}
				var cases []depCase
				seenCase := make(map[string]bool)
				for i := range ap.Departures {
					dep := &ap.Departures[i]
					if dep.Exit != exitID {
						continue
					}
					var localDest av.ICAOAirportCode
					if isLocalArrivalAirport(dep.Destination) && sharedTRACON(dr.Airport, dep.Destination) {
						localDest = dep.Destination
					}
					var airlineClasses av.AircraftClass
					for _, al := range dep.Airlines {
						for _, ac := range al.Aircraft(db.Lookups{}) {
							airlineClasses |= av.AircraftClassOf(db.Lookups{}, ac.ICAO)
						}
					}
					key := fmt.Sprintf("%s|%s|%s|%v|%d", localDest, dep.Destination, dep.WaypointsString, dep.Altitudes, airlineClasses)
					if !seenCase[key] {
						seenCase[key] = true
						cases = append(cases, depCase{dep: dep, localDest: localDest})
					}
				}
				if len(cases) == 0 {
					cases = []depCase{{}}
				}

				reported := false
				for _, dc := range cases {
					var wps []av.Waypoint
					routeStr := ""
					var dest av.ICAOAirportCode
					var airlineAC []av.FleetAircraft
					defaultLvl := 250
					if route.AssignedAltitude > 0 {
						defaultLvl = route.AssignedAltitude / 100
					} else if route.ClearedAltitude > 0 {
						defaultLvl = route.ClearedAltitude / 100
					}
					var depLvls []int
					if dc.dep != nil {
						wps = av.SpliceRoutes(route.Waypoints, dc.dep.Waypoints)
						wps = util.FilterSliceInPlace(wps, func(wp av.Waypoint) bool { return !wp.Location.IsZero() })
						routeStr = dc.dep.WaypointsString
						dest = dc.dep.Destination
						if destAp, ok := db.DB.Airports[dest]; ok {
							wps = append(wps, av.Waypoint{Fix: string(dest), Location: destAp.Location})
						}
						for _, alt := range dc.dep.Altitudes {
							if lvl := alt / 100; lvl > 0 && !slices.Contains(depLvls, lvl) {
								depLvls = append(depLvls, lvl)
							}
						}
						for _, al := range dc.dep.Airlines {
							airlineAC = append(airlineAC, al.Aircraft(db.Lookups{})...)
						}
					} else {
						wps = util.FilterSlice(route.Waypoints, func(wp av.Waypoint) bool { return !wp.Location.IsZero() })
					}
					if len(depLvls) == 0 {
						depLvls = []int{defaultLvl}
					}
					if route.SID != "" {
						if routeStr != "" {
							routeStr = route.SID + " " + routeStr
						} else {
							routeStr = route.SID
						}
					}
					exitFix := fa.FixPairFixID(exitID.Base())
					if dc.localDest != "" {
						exitFix = db.AirportDisplayId(dc.localDest)
					}

					for _, acType := range sampleACTypes(route.Aircraft, airlineAC) {
						if acType != "" && exitRoutes.ForAircraft(db.Lookups{}, acType) != route {
							continue
						}
						for _, lvl := range depLvls {
							pair, tcp, matched := sim.ResolveFixPair(fa, sg.ERAMCoordination, plan, sim.FixPairQuery{
								FlightType:       av.FlightTypeDeparture,
								Waypoints:        wps,
								Route:            routeStr,
								EntryFix:         db.AirportDisplayId(dr.Airport),
								ExitFix:          exitFix,
								DestAirport:      dest,
								IsRNAV:           route.IsRNAV,
								ACType:           acType,
								AssignedLevel:    lvl,
								FixPairLevel:     lvl,
								CruiseAlt:        float32(lvl * 100),
								FieldElev:        depElev,
								ActiveRunways:    activeRunways,
								DepartureRunway:  string(dr.Runway),
								SkipCoordination: dc.localDest != "",
							})
							if !matched {
								if !reported {
									e.ErrorString(`departure %s/%s exit %s: fix pair [%s, %s] has no assignment in "fix_pair_configuration" for plan %q`,
										dr.Airport, dr.Runway, exitID, pair.Entry, pair.Exit, plan)
									reported = true
								}
							} else if _, exists := controlPositions[tcp]; !exists {
								if !reported {
									e.ErrorString(`departure %s/%s exit %s: fix pair [%s, %s] assigns to %q which is not in "control_positions"`,
										dr.Airport, dr.Runway, exitID, pair.Entry, pair.Exit, tcp)
									reported = true
								}
							} else {
								addVirtualController(tcp)
							}
						}
					}
				}
			}
		}
	}

	// 3. Validate go-around controller resolution for arrival runways with
	// human-worked arrivals: when departures from the airport split across
	// multiple TCPs in this plan with no [XYZ, *] catch-all, require an
	// explicit go-around assignment.
	for _, ar := range s.ArrivalRunways {
		if !humanArrivalAirports[ar.Airport] {
			continue
		}
		if ar.GoAround != nil && ar.GoAround.HandoffController != "" {
			continue
		}
		ga := s.ControllerConfiguration.GoAroundAssignments
		if _, ok := ga[string(ar.Airport)+"/"+string(ar.Runway)]; ok {
			continue
		}
		if _, ok := ga[string(ar.Airport)+"/"+string(ar.Runway.Base())]; ok {
			continue
		}
		if _, ok := ga[string(ar.Airport)]; ok {
			continue
		}
		if tcp, ok := fpCfg.GoAroundTCP(ar.Airport, plan); ok {
			if _, exists := controlPositions[tcp]; exists {
				continue
			}
		}
		var depTCPs []string
		for _, tcp := range fpCfg.DepartureTCPsForAirport(ar.Airport, plan) {
			if _, exists := controlPositions[tcp]; exists {
				depTCPs = append(depTCPs, string(tcp))
			}
		}
		if len(depTCPs) > 1 {
			slices.Sort(depTCPs)
			e.ErrorString(`arrival runway %s/%s: airport %s has multiple departure controllers (%s) in plan %q and no [%s, *] fix pair or "go_around_assignments" entry`,
				ar.Airport, ar.Runway, ar.Airport, strings.Join(depTCPs, ", "), plan, db.AirportDisplayId(ar.Airport))
		}
	}
}

// checkDepartureAssignments reports a "departure_assignments" entry in a
// facility config that no departure or go-around in any of the facility's
// scenario groups can look up. Departures are looked up by their airport and
// SID, then airport and runway, then airport, unless the airport or route
// names a departure controller that is virtual in the scenario; go-arounds
// by airport and runway, then airport. Anything else, a SID no scenario
// flies or an exit fix in place of a SID, quietly assigns nothing.
func checkDepartureAssignments(scenarioGroups map[string]map[string]*Group, e *util.ErrorLogger) {
	for facility, groups := range util.SortedMap(scenarioGroups) {
		airports := make(map[av.ICAOAirportCode]bool)
		specs := make(map[string]bool) // "airport/SID" and "airport/runway" that departures use
		for _, sg := range groups {
			// Mirrors sim.Sim's isVirtualController.
			virtual := func(s *Scenario, ctrl av.ControlPosition) bool {
				_, ok := sg.FacilityConfig.ControlPositions[ctrl]
				return ok && !s.ControllerConfiguration.DefaultConsolidation.IsHumanPosition(ctrl)
			}
			humanTakes := func(ap *av.Airport, er *av.ExitRoute) bool {
				return util.SeqContainsFunc(maps.Values(sg.Scenarios), func(s *Scenario) bool {
					return !virtual(s, ap.DepartureController) && !virtual(s, er.DepartureController)
				})
			}

			for icao, ap := range sg.Airports {
				airports[icao] = true
				for rwy, exits := range ap.DepartureRoutes {
					specs[string(icao)+"/"+string(rwy)] = true
					for _, routes := range exits {
						for _, er := range routes {
							if humanTakes(ap, er) {
								specs[string(icao)+"/"+er.SID] = true
							}
						}
					}
				}
			}
		}
		used := func(spec string) bool {
			icao, sidOrRunway, ok := strings.Cut(spec, "/")
			if !airports[av.ICAOAirportCode(icao)] {
				return false
			}
			return !ok || specs[spec] || av.AirportHasRunway(db.Lookups{}, av.ICAOAirportCode(icao), av.RunwayID(sidOrRunway))
		}

		// The groups of a facility carry copies of the same config, so
		// gather the dead entries before reporting any of them.
		dead := make(map[string]map[string]bool) // configuration id -> specs
		for _, sg := range groups {
			for id, config := range sg.FacilityConfig.FacilityAdaptation.Configurations {
				for spec := range config.DepartureAssignments {
					if !used(spec) {
						if dead[id] == nil {
							dead[id] = make(map[string]bool)
						}
						dead[id][spec] = true
					}
				}
			}
		}

		for id, entries := range util.SortedMap(dead) {
			for spec := range util.SortedMap(entries) {
				e.ErrorString(`%s: configurations: %s: departure_assignments: %q matches no departure or go-around `+
					`that a human controller takes`, facility, id, spec)
			}
		}
	}
}

// checkATISAirports reports an "atis_airports" entry that the scenario info
// window never shows: an airport listed twice, or one that is not an IFR
// departure or arrival airport of any scenario that uses the list. A sim shows
// only the listed airports it flies, so a facility's or configuration's list
// may name airports that some of the scenarios sharing it don't.
func checkATISAirports(scenarioGroups map[string]map[string]*Group, catalogs map[string]map[string]*Catalog,
	e *util.ErrorLogger) {
	for facility, groups := range util.SortedMap(scenarioGroups) {
		// Both are keyed by where the list is given.
		lists := make(map[string][]av.ICAOAirportCode)
		flown := make(map[string]map[av.ICAOAirportCode]bool)
		for groupName, sg := range groups {
			catalog := catalogs[facility][groupName]
			if catalog == nil {
				continue
			}
			for name, s := range sg.Scenarios {
				spec, ok := catalog.Scenarios[name]
				list, from := s.atisAirports(sg)
				if !ok || len(list) == 0 {
					continue
				}

				where := facility + ": " + from
				if from == "" {
					where = fmt.Sprintf("%s/%s/%s", facility, groupName, name)
				}
				if flown[where] == nil {
					lists[where] = list
					flown[where] = make(map[av.ICAOAirportCode]bool)
				}
				departures, arrivals := spec.LaunchConfig.IFRAirports()
				maps.Copy(flown[where], departures)
				maps.Copy(flown[where], arrivals)
			}
		}

		for where, list := range util.SortedMap(lists) {
			seen := make(map[av.ICAOAirportCode]bool)
			for _, ap := range list {
				if seen[ap] {
					e.ErrorString(`%s: "atis_airports": %s is listed more than once`, where, ap)
				} else if !flown[where][ap] {
					e.ErrorString(`%s: "atis_airports": %s is not an IFR departure or arrival airport `+
						`of any scenario that uses this list`, where, ap)
				}
				seen[ap] = true
			}
		}
	}
}

// checkExitVariants reports exits of one gate that a scenario launches from a
// runway in different categories through routes open to the same class of
// aircraft. Published traffic is placed on the first such route by category
// name, so the routes have to say which aircraft each takes. Variants in one
// category, or sharing one authored route, are the author's own bookkeeping
// and are left alone; so is a runway launched with no category, which flies
// all of its exits as one flow. categories is the set the runway launches.
func checkExitVariants(ap *av.Airport, runway av.RunwayID, categories map[string]bool, e *util.ErrorLogger) {
	if categories[""] {
		return
	}
	routes := ap.DepartureRoutes[runway]
	launched := util.FilterSlice(util.SortedMapKeys(routes), func(exit av.ExitID) bool {
		return categories[ap.ExitCategory(exit)]
	})

	byFix := make(map[string][]av.ExitID)
	for _, exit := range launched {
		byFix[exit.Base()] = append(byFix[exit.Base()], exit)
	}
	for _, fix := range util.SortedMapKeys(byFix) {
		exits := byFix[fix]
		for i, x := range exits {
			for _, y := range exits[i+1:] {
				if ap.ExitCategory(x) == ap.ExitCategory(y) || routes[x].Same(routes[y]) {
					continue
				}
				if shared := routes[x].Admits() & routes[y].Admits(); shared != 0 {
					e.ErrorString(`exits %q (%s) and %q (%s) both take %s to %s: give their routes "aircraft" restrictions that do not overlap`,
						x, ap.ExitCategory(x), y, ap.ExitCategory(y), shared, fix)
				}
			}
		}
	}
}

// checkLocations reports any location in the group that was written as a name
// and never resolved, or that lies implausibly far from the facility.
// Finalizing resolves locations by hand, a pass per kind of thing, so a newly
// added field--or a new list of an existing one--can be missed, and the
// location then silently reads as (0, 0). Walking the finalized group catches
// that against the scenarios as they are really written, and also catches
// locations copied from another facility or written with the latitude and
// longitude swapped or a sign dropped.
func checkLocations(sg *Group, e *util.ErrorLogger) {
	pointType := reflect.TypeFor[av.ScenarioPoint2LL]()
	volumeType := reflect.TypeFor[av.AirspaceVolume]()
	significantPointType := reflect.TypeFor[sim.SignificantPoint]()

	// Some of what a facility defines reaches past where aircraft are culled:
	// quicklook regions, an ARTCC's boundaries. None of it reaches twice as
	// far, except significant points, which may name destinations anywhere
	// (SBN's DVV for flights to Denver).
	fa := &sg.FacilityConfig.FacilityAdaptation
	maxDistance := 2 * fa.CullDistance(sg.facility())

	// The steps to the value being walked name it in an error. They are
	// formatted into a path only when there is an error, since formatting
	// one for every value walked cost more than the walk.
	var steps []locationStep
	path := func() string {
		var b strings.Builder
		for _, s := range steps {
			switch {
			case s.field != "":
				if b.Len() > 0 {
					b.WriteByte('.')
				}
				b.WriteString(s.field)
			case s.key.IsValid():
				fmt.Fprintf(&b, "[%v]", s.key.Interface())
			default:
				fmt.Fprintf(&b, "[%d]", s.index)
			}
		}
		return b.String()
	}

	// name is how the location was written, if as a name, which may be a
	// misspelling of one nearby.
	checkDistance := func(p math.Point2LL, name string) {
		d := math.NMDistance2LL(p, fa.Center.Point2LL)
		if p.IsZero() || d <= maxDistance {
			return
		}
		if name == "" {
			e.ErrorString("%s: location is %.0f nm from the facility's center", path(), d)
		} else {
			e.ErrorString("%s: %q is %.0f nm from the facility's center%s", path(), name, d,
				av.SuggestFixes(sg, name, math.Point2LL{}))
		}
	}

	// Most of a group's values are of types that can't hold a location,
	// such as strings, numbers, and plain points, and the walk skips them.
	// A type that refers back to one still being examined is taken to hold
	// a location.
	holds := make(map[reflect.Type]bool)
	var holdsLocation func(t reflect.Type) bool
	holdsLocation = func(t reflect.Type) bool {
		if h, ok := holds[t]; ok {
			return h
		}
		holds[t] = true
		h := false
		switch t.Kind() {
		case reflect.Interface:
			h = true
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			h = holdsLocation(t.Elem())
		case reflect.Struct:
			h = t == pointType || t == volumeType
			for i := 0; i < t.NumField() && !h; i++ {
				f := t.Field(i)
				h = f.IsExported() && holdsLocation(f.Type)
			}
		}
		holds[t] = h
		return h
	}

	// anywhere is set beneath a significant point.
	var walk func(v reflect.Value, anywhere bool)
	walkStep := func(s locationStep, v reflect.Value, anywhere bool) {
		steps = append(steps, s)
		walk(v, anywhere)
		steps = steps[:len(steps)-1]
	}
	walk = func(v reflect.Value, anywhere bool) {
		if !holdsLocation(v.Type()) {
			return
		}
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem(), anywhere)
			}
			return
		case reflect.Slice, reflect.Array:
			for i := range v.Len() {
				walkStep(locationStep{index: i}, v.Index(i), anywhere)
			}
			return
		case reflect.Map:
			for it := v.MapRange(); it.Next(); {
				walkStep(locationStep{key: it.Key()}, it.Value(), anywhere)
			}
			return
		case reflect.Struct:
		default:
			return
		}

		t := v.Type()
		if t == pointType {
			p := v.Interface().(av.ScenarioPoint2LL)
			if p.String != "" && p.Point2LL.IsZero() {
				e.ErrorString("%s: location %q was never resolved during finalizing", path(), p.String)
			}
			if !anywhere {
				checkDistance(p.Point2LL, p.String)
			}
			return
		}
		anywhere = anywhere || t == significantPointType
		if t == volumeType {
			// Polygon vertices are resolved into plain points; the names
			// they were written as are kept alongside.
			vol := v.Interface().(av.AirspaceVolume)
			names := vol.VertexNames()
			steps = append(steps, locationStep{field: "Vertices"})
			for i, p := range vol.Vertices {
				name := ""
				if len(names) == len(vol.Vertices) {
					name = names[i]
				}
				steps = append(steps, locationStep{index: i})
				checkDistance(p, name)
				steps = steps[:len(steps)-1]
			}
			steps = steps[:len(steps)-1]
		}

		for i := range t.NumField() {
			if f := t.Field(i); f.IsExported() {
				walkStep(locationStep{field: f.Name}, v.Field(i), anywhere)
			}
		}
	}

	walk(reflect.ValueOf(sg).Elem(), false)
}

// locationStep is one step in the path from a scenario group to a value
// within it: a struct field, a slice or array element, or a map entry.
type locationStep struct {
	field string
	index int
	key   reflect.Value
}
