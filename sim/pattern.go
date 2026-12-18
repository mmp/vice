// sim/pattern.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"cmp"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
)

// PatternPhase identifies which leg of the traffic pattern an aircraft is on.
type PatternPhase int

const (
	PatternUpwind PatternPhase = iota
	PatternCrosswind
	PatternDownwind
	PatternBase
	PatternFinal
	PatternRollout // on runway after touchdown
)

// PatternAircraft tracks a single aircraft doing touch-and-gos.
type PatternAircraft struct {
	ADSBCallsign av.ADSBCallsign
	Phase        PatternPhase
}

// PatternState tracks pattern aircraft at a single airport.
type PatternState struct {
	Aircraft  []PatternAircraft // max 2
	NextSpawn Time
}

// nominalPatternSpawnRate is the rate (aircraft per hour) for pattern spawns
// before the VFR departure rate scale is applied.
const nominalPatternSpawnRate float32 = 5

// patternSpawnRate returns nominalPatternSpawnRate scaled by
// VFRDepartureRateScale, so the slider controls pattern activity the same way
// it controls regular VFR departures.
func (lc *LaunchConfig) patternSpawnRate() float32 {
	return scaleRate(nominalPatternSpawnRate, lc.VFRDepartureRateScale)
}

// vfrRunwayId returns the id of the airport's VFR runway, or "" if it has
// none.
func (s *Sim) vfrRunwayId(airport av.ICAOAirportCode) av.RunwayID {
	if rwy, _, ok := s.vfrRunway(airport); ok {
		return rwy.Id
	}
	return ""
}

// vfrRunway returns the runway VFR traffic uses at the given airport, along
// with its opposite end. Like the IFR runway configuration, it doesn't change
// during the sim: airports with VFR departures have theirs chosen when the sim
// is created and any other airport the first time it's needed there, so that
// pattern aircraft, VFR departures, and VFR arrivals always agree on it.
func (s *Sim) vfrRunway(airport av.ICAOAirportCode) (rwy, opp av.Runway, ok bool) {
	rwy, ok = s.State.VFRRunways[airport]
	if !ok {
		faaAP, found := db.DB.Airports[airport]
		if !found {
			return av.Runway{}, av.Runway{}, false
		}
		wind := s.wxModel.Lookup(faaAP.Location, float32(faaAP.Elevation), s.State.SimTime.Time()).WindDirection()
		if rwy, ok = s.State.selectVFRRunway(faaAP, wind); !ok {
			return av.Runway{}, av.Runway{}, false
		}
		s.State.VFRRunways[airport] = rwy
	}
	opp, ok = av.LookupOppositeRunway(db.Lookups{}, airport, rwy.Id)
	return rwy, opp, ok
}

// selectVFRRunway returns the runway VFR traffic uses at ap. Where the
// scenario has runways in use there, it is the shortest of them, which leaves
// the longer ones to the IFR traffic; between two of the same length, it is
// the one more nearly into the wind. Elsewhere it is the runway most nearly
// into the wind.
func (ss *CommonState) selectVFRRunway(ap db.Airport, wind math.TrueHeading) (av.Runway, bool) {
	var active []av.Runway
	addRunway := func(airport av.ICAOAirportCode, id av.RunwayID) {
		id = id.Base()
		if airport != ap.Id || slices.ContainsFunc(active, func(r av.Runway) bool { return r.Id == id }) {
			return
		}
		if _, ok := ap.RunwayLength(id); !ok {
			return
		}
		if i := slices.IndexFunc(ap.Runways, func(r av.Runway) bool { return r.Id == id }); i != -1 {
			active = append(active, ap.Runways[i])
		}
	}
	for _, r := range ss.DepartureRunways {
		addRunway(r.Airport, r.Runway)
	}
	for _, r := range ss.ArrivalRunways {
		addRunway(r.Airport, r.Runway)
	}

	if len(active) == 0 {
		rwy, _ := ap.SelectBestRunway(wind, ss.MagneticVariation)
		if rwy == nil {
			return av.Runway{}, false
		}
		return *rwy, true
	}

	windHeading := math.TrueToMagnetic(wind, ss.MagneticVariation)
	length := func(r av.Runway) float32 {
		l, _ := ap.RunwayLength(r.Id)
		return l
	}
	return slices.MinFunc(active, func(a, b av.Runway) int {
		return cmp.Or(cmp.Compare(length(a), length(b)),
			cmp.Compare(math.HeadingDifference(windHeading, a.Heading), math.HeadingDifference(windHeading, b.Heading)))
	}), true
}

// patternBuilder creates waypoints offset from a runway threshold.
// It replaces the duplicated offset/addpt closures across the generators.
type patternBuilder struct {
	threshold       math.Point2LL
	depHdg, leftHdg math.TrueHeading
	elevation       int
	ceiling         int
}

// newPatternBuilder makes a builder for the pattern at a runway. ceiling is
// the highest altitude the pattern may use, which at a field under a Class B
// or C shelf or other airspace squeezes its upper legs down rather than
// putting them in the airspace.
func newPatternBuilder(rwy av.Runway, elevation, ceiling int,
	magneticVariation float32) patternBuilder {
	depHdg := math.MagneticToTrue(rwy.Heading, magneticVariation)
	return patternBuilder{
		threshold: rwy.Threshold,
		depHdg:    depHdg,
		leftHdg:   math.NormalizeHeading(depHdg - 90),
		elevation: elevation,
		ceiling:   ceiling,
	}
}

func (b patternBuilder) waypoint(name string, along, lateral, deltaAlt float32, speed int16, phase uint8) av.Waypoint {
	p := math.Offset2LL(b.threshold, b.depHdg, along)
	if lateral != 0 {
		p = math.Offset2LL(p, b.leftHdg, lateral)
	}
	alt := min(float32(b.elevation)+deltaAlt, float32(b.ceiling))
	wp := av.Waypoint{
		Fix:      name,
		Location: p,
		VFRPhase: phase,
	}
	wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(alt))
	if speed != 0 {
		wp.SetSpeedRestriction(av.MakeAtSpeedRestriction(float32(speed)))
	}
	return wp
}

// patternSpeed is the speed, in knots, that the traffic pattern's legs are
// flown at and that its dimensions are drawn for.
const patternSpeed = 70

// patternScale returns how much larger than drawn an aircraft with perf
// flies the traffic pattern. One that can't slow to patternSpeed turns on a
// wider circle and needs room in proportion to it: the pattern is scaled by
// the aircraft's turn radius at the slowest it flies over its radius at
// patternSpeed.
func patternScale(perf av.AircraftPerformance) float32 {
	speed := max(patternSpeed, perf.MinimumSpeed())
	return nav.PatternTurnRadius(speed) / nav.PatternTurnRadius(patternSpeed)
}

// patternTurnRadius returns the radius in nm of the turns of a traffic
// pattern drawn for patternSpeed and multiplied by scale.
func patternTurnRadius(scale float32) float32 {
	return scale * nav.PatternTurnRadius(patternSpeed)
}

// patternDimensions returns the size of the traffic pattern in nm, drawn
// for the pattern's turns at patternSpeed and multiplied by scale: offset,
// from the runway centerline to downwind, which is also the length of the
// crosswind and base legs, and final, from the threshold to the base leg.
//
// The pattern's corners are its waypoints, so each 90 degree turn starts
// a turn radius before its corner and ends a turn radius after it. A leg
// four turn radii long leaves two, about 20 seconds of flying, between
// rolling out of the turn at one end and rolling into the turn at the
// other. Downwind is then 0.78 nm from the runway, within the half to one
// mile of the Airplane Flying Handbook (FAA-H-8083-3C, chapter 8). Final
// is as long, so the turn onto it ends three turn radii from the runway.
func patternDimensions(scale float32) (offset, final float32) {
	r := patternTurnRadius(scale)
	return 4 * r, 4 * r
}

// generatePatternLap generates waypoints for one traffic pattern circuit.
// The returned waypoints start at the rollout point (mid-runway) and end
// at the threshold with a Delete flag.
// Touch-and-go handling is done in the Delete handler in updateState.
//
// The distances are in nautical miles, so the pattern has a realistic size
// regardless of runway length, and are multiplied by scale (see
// patternScale). Standard left traffic.
func generatePatternLap(rwy, opp av.Runway, elevation, ceiling int, scale,
	magneticVariation float32) []av.Waypoint {
	b := newPatternBuilder(rwy, elevation, ceiling, magneticVariation)
	rwyLen := math.NMDistance2LL(rwy.Threshold, opp.Threshold)
	offset, final := patternDimensions(scale)
	// The crosswind turn starts past the departure end of the runway.
	upwindExt := offset / 2

	wps := make([]av.Waypoint, 0, 7)

	wps = append(wps, b.waypoint("_pat_rollout", rwyLen/2, 0, 0, patternSpeed, av.VFRPhaseRollout))
	wps = append(wps, b.waypoint("_pat_upwind", rwyLen+upwindExt, 0, 200, patternSpeed, av.VFRPhaseUpwind))
	wps = append(wps, b.waypoint("_pat_crosswind", rwyLen+upwindExt, offset, 500, patternSpeed, av.VFRPhaseCrosswind))
	wps = append(wps, b.downwindAndBase(offset, final)...)

	// Threshold (touchdown). Touch-and-go vs full-stop is handled in
	// the Delete handler by checking TouchAndGosRemaining.
	threshold := b.waypoint("_pat_threshold", 0, 0, 0, 60, av.VFRPhaseFinal)
	threshold.MergeActions(av.WaypointActions{Delete: true})
	wps = append(wps, threshold)

	return wps
}

// downwindAndBase returns the pattern's waypoints from downwind abeam the
// threshold to the turn onto final. That turn's corner is on the extended
// centerline, so the aircraft rolls out of it lined up with the runway.
// The aircraft holds pattern altitude until abeam the threshold and then
// descends steadily to the runway (Airplane Flying Handbook, chapter 8).
func (b patternBuilder) downwindAndBase(offset, final float32) []av.Waypoint {
	// The height above the field on that descent with dist nm left to fly.
	descent := func(dist float32) float32 {
		return vfrPatternAltitude * dist / (final + offset + final)
	}
	return []av.Waypoint{
		b.waypoint("_pat_downwind", 0, offset, vfrPatternAltitude, patternSpeed, av.VFRPhaseDownwind),
		b.waypoint("_pat_late_dw", -final, offset, descent(offset+final), patternSpeed, av.VFRPhaseDownwind),
		b.waypoint("_pat_base", -final, 0, descent(final), 65, av.VFRPhaseBase),
	}
}

// spawnPatternAircraft attempts to spawn pattern traffic at airports with VFR activity.
func (s *Sim) spawnPatternAircraft() {
	now := s.State.SimTime

	for name, ps := range util.SortedMap(s.PatternState) {
		if len(ps.Aircraft) >= 2 {
			continue
		}
		if now.Before(ps.NextSpawn) {
			continue
		}

		ap, ok := s.State.Airports[name]
		if !ok || ap.VFRRateSum() == 0 {
			continue
		}

		// Don't add pattern traffic while arrivals are holding, waiting to
		// get into the pattern; let them in first.
		if s.orbitingArrivals(name) > 0 {
			continue
		}

		if !s.airportIsVMC(name) {
			continue
		}

		faaAP, ok := db.DB.Airports[name]
		if !ok {
			continue
		}

		// A field with airspace down over its pattern has nowhere to fly
		// one.
		patternCeiling, ok := s.vfrTerminalCeiling(faaAP)
		if !ok {
			continue
		}

		rwy, opp, ok := s.vfrRunway(name)
		if !ok {
			continue
		}

		if !s.canLaunchPattern(name, rwy) {
			continue
		}

		// Sample a non-jet GA aircraft
		var ac *Aircraft
		for range 20 {
			ac = s.sampleAircraft(av.AirlineSpecifier{ICAO: "N", Fleet: ap.VFR.Randoms.Fleet}, name, name,
				s.currentCallsigns(), s.lg)
			if ac == nil {
				continue
			}
			perf, ok := db.DB.AircraftPerformance[ac.AircraftType]
			if !ok {
				ac = nil
				continue
			}
			if perf.Engine.AircraftType == "J" {
				ac = nil
				continue
			}
			break
		}
		if ac == nil {
			ps.NextSpawn = now.Add(randomWait(s.State.LaunchConfig.patternSpawnRate(), false, s.Rand))
			continue
		}

		ac.Squawk = 0o1200
		ac.FlightRules = av.FlightRulesVFR
		ac.CruiseAltitude = faaAP.Elevation + vfrPatternAltitude

		touchAndGos := s.Rand.IntRange(2, 5)      // 2-5 total laps
		ac.TouchAndGosRemaining = touchAndGos - 1 // first lap is in progress, remaining are after

		wps := generatePatternLap(rwy, opp, faaAP.Elevation, patternCeiling,
			patternScale(db.DB.AircraftPerformance[ac.AircraftType]), s.State.MagneticVariation)

		err := ac.InitializeVFRDeparture(ap, rwy.Id, wps, s.PilotDelays, false, s.State.NmPerLongitude,
			s.State.MagneticVariation, s.wxModel, now, s.Rand, s.lg)
		if err != nil {
			s.lg.Warn("failed to initialize pattern aircraft", slog.Any("error", err))
			ps.NextSpawn = now.Add(randomWait(s.State.LaunchConfig.patternSpawnRate(), false, s.Rand))
			continue
		}

		s.addAircraft(*ac)

		// Record as a departure for sequencing
		depac := makeDepartureAircraft(ac, now, 0 /* no wait at the gate */)
		depac.LaunchTime = now
		for _, depState := range s.samePavementRunways(name, rwy.Id) {
			depState.LastDeparture = &depac
		}

		ps.Aircraft = append(ps.Aircraft, PatternAircraft{
			ADSBCallsign: ac.ADSBCallsign,
			Phase:        PatternUpwind,
		})

		ps.NextSpawn = now.Add(randomWait(s.State.LaunchConfig.patternSpawnRate(), false, s.Rand))

		s.lg.Info("spawned pattern aircraft",
			slog.String("callsign", string(ac.ADSBCallsign)),
			slog.String("airport", string(name)),
			slog.Int("touch_and_gos", touchAndGos))
	}
}

// canLaunchPattern checks whether it's safe to put a pattern aircraft on the
// runway at the given airport.
func (s *Sim) canLaunchPattern(airport av.ICAOAirportCode, rwy av.Runway) bool {
	// Check recent departures on same runway
	for _, state := range s.samePavementRunways(airport, rwy.Id) {
		if state.LastDeparture != nil && s.State.SimTime.Sub(state.LastDeparture.LaunchTime) < 90*time.Second {
			return false
		}
	}

	if util.SeqContainsFunc(maps.Values(s.Aircraft), func(ac *Aircraft) bool { return ac.onShortFinal(rwy.Id) }) {
		return false
	}

	// Check for other pattern aircraft on upwind or rollout
	if ps, ok := s.PatternState[airport]; ok {
		for _, pa := range ps.Aircraft {
			if pa.Phase == PatternUpwind || pa.Phase == PatternRollout {
				return false
			}
		}
	}

	// Check for VFR arrivals about to land.
	for cs, ac := range s.Aircraft {
		if ac.ArrivalAirport != airport || s.isPatternAircraft(airport, cs) ||
			len(ac.Nav.Waypoints) == 0 {
			continue
		}
		switch ac.Nav.Waypoints[0].VFRPhase {
		case av.VFRPhaseBase, av.VFRPhaseFinal, av.VFRPhaseStraightIn:
			return false
		}
	}

	return true
}

// updatePatternPhases updates the phase of each pattern aircraft based on
// which waypoint they are heading toward.
func (s *Sim) updatePatternPhases() {
	for _, ps := range s.PatternState {
		for i := range ps.Aircraft {
			pa := &ps.Aircraft[i]
			ac, ok := s.Aircraft[pa.ADSBCallsign]
			if !ok {
				continue
			}

			if len(ac.Nav.Waypoints) == 0 {
				continue
			}

			switch ac.Nav.Waypoints[0].VFRPhase {
			case av.VFRPhaseRollout:
				pa.Phase = PatternRollout
			case av.VFRPhaseUpwind:
				pa.Phase = PatternUpwind
			case av.VFRPhaseCrosswind:
				pa.Phase = PatternCrosswind
			case av.VFRPhaseDownwind:
				pa.Phase = PatternDownwind
			case av.VFRPhaseBase:
				pa.Phase = PatternBase
			case av.VFRPhaseFinal:
				pa.Phase = PatternFinal
			}
		}
	}
}

// relievePatternPressure makes pattern aircraft wrap up their session
// (full-stop on their current lap) when arrivals are holding, waiting to
// enter the pattern.
func (s *Sim) relievePatternPressure() {
	for airport, ps := range s.PatternState {
		if len(ps.Aircraft) == 0 || s.orbitingArrivals(airport) == 0 {
			continue
		}
		for _, pa := range ps.Aircraft {
			if ac, ok := s.Aircraft[pa.ADSBCallsign]; ok && ac.TouchAndGosRemaining > 0 {
				ac.TouchAndGosRemaining = 0
				s.lg.Info("pattern aircraft wrapping up for waiting arrivals",
					slog.String("callsign", string(ac.ADSBCallsign)),
					slog.String("airport", string(airport)))
			}
		}
	}
}

// patternConflictsWithLaunch returns true if any pattern aircraft at the
// given airport is in a phase that should block departures.
func (s *Sim) patternConflictsWithLaunch(airport av.ICAOAirportCode) bool {
	ps, ok := s.PatternState[airport]
	if !ok {
		return false
	}

	for _, pa := range ps.Aircraft {
		switch pa.Phase {
		case PatternFinal, PatternBase, PatternRollout:
			return true
		case PatternUpwind:
			// Block if the aircraft is still close to the threshold
			if ac, ok := s.Aircraft[pa.ADSBCallsign]; ok {
				rwy, _, rok := s.vfrRunway(airport)
				if rok && math.NMDistance2LL(ac.Position(), rwy.Threshold) < 1 {
					return true
				}
			}
		}
	}

	return false
}

// resetPatternLap replaces the aircraft's waypoints with a new pattern lap.
// Called after a touch-and-go when TouchAndGosRemaining > 0.
func (s *Sim) resetPatternLap(ac *Aircraft) {
	airport := ac.DepartureAirport

	faaAP, ok := db.DB.Airports[airport]
	if !ok {
		s.lg.Warn("no FAA airport for pattern reset", slog.String("airport", string(airport)))
		return
	}

	rwy, opp, ok := s.vfrRunway(airport)
	if !ok {
		s.lg.Warn("no runway for pattern reset", slog.String("airport", string(airport)))
		return
	}

	ceiling, _ := s.vfrTerminalCeiling(faaAP)
	// The nav assigns a heading when it passes the last waypoint, which
	// happens when _pat_threshold is the only waypoint remaining after the
	// touch-and-go; flying the new lap from the runway drops it.
	ac.Nav.FlyFromRunway(generatePatternLap(rwy, opp, faaAP.Elevation, ceiling, patternScale(ac.Nav.Perf),
		s.State.MagneticVariation))

	// Reset FirstSeen so that when the aircraft climbs back out of the
	// surface tracking filter, it goes through the tentative track stage
	// again (just a position symbol for 1-2 sweeps before the full track).
	ac.FirstSeen = Time{}
}

// recordPatternTouchAndGo records a touch-and-go for departure sequencing.
func (s *Sim) recordPatternTouchAndGo(ac *Aircraft, airport av.ICAOAirportCode, rwyId av.RunwayID) {
	for _, state := range s.samePavementRunways(airport, av.RunwayID(rwyId)) {
		state.LastArrivalLandingTime = s.State.SimTime
		state.LastArrivalFlightRules = av.FlightRulesVFR

		depac := DepartureAircraft{
			ADSBCallsign: ac.ADSBCallsign,
			LaunchTime:   s.State.SimTime,
		}
		state.LastDeparture = &depac
	}
}

// sequenceVFRLanding is called when a VFR arrival passes its
// SequenceVFRLanding waypoint. It either sends the aircraft into the
// pattern or puts it in an orbit to wait its turn.
func (s *Sim) sequenceVFRLanding(ac *Aircraft) {
	airport := ac.ArrivalAirport

	if !s.arrivalsMustHold(airport) {
		s.enterPattern(ac, airport)
		return
	}

	if isHoldingArrival(ac) {
		// Already orbiting; keep flying the current orbit and recheck at
		// its next waypoint. A lap's worth of waypoints runs out at the end
		// of it, though, and an aircraft that reaches the last one is left
		// on a fixed heading by updateWaypoints -- flying away from the
		// field at cruise altitude for as long as the pattern stays busy.
		// Send it around again instead.
		if len(ac.Nav.Waypoints) <= 1 {
			if wps := s.generateOrbitWaypoints(airport); len(wps) > 0 {
				ac.Nav.FlyRoute(wps)
			}
		}
		return
	}

	wps := s.generateOrbitWaypoints(airport)
	if len(wps) == 0 {
		return
	}
	ac.Nav.FlyRoute(wps)
	if ac.HoldingSince.IsZero() {
		ac.HoldingSince = s.State.SimTime
	}
	s.lg.Info("VFR arrival entering orbit",
		slog.String("callsign", string(ac.ADSBCallsign)),
		slog.String("airport", string(airport)))
}

// enterPattern sends a VFR arrival to the runway, either straight in or via
// a 45-degree entry to downwind depending on the angle it's coming from,
// whether the final is clear, and whether the field's arrival area has room
// for a straight-in.
func (s *Sim) enterPattern(ac *Aircraft, airport av.ICAOAirportCode) {
	rwy, opp, ok := s.vfrRunway(airport)
	if !ok {
		s.lg.Warn("enterPattern: no runway", slog.String("airport", string(airport)))
		return
	}
	faaAP, ok := db.DB.Airports[airport]
	if !ok {
		return
	}

	area := s.vfrArrivalArea(faaAP)
	ceiling := area.ceiling
	hdgToRwy := math.Heading2LL(ac.Position(), rwy.Threshold)
	if area.straightIn && math.HeadingDifference(hdgToRwy, math.MagneticToTrue(rwy.Heading, s.State.MagneticVariation)) <= 60 &&
		s.finalClear(airport) {
		ac.Nav.FlyRoute(generateStraightInWaypoints(rwy, faaAP.Elevation, ceiling,
			s.State.MagneticVariation))
		s.lg.Info("VFR arrival straight-in",
			slog.String("callsign", string(ac.ADSBCallsign)),
			slog.String("airport", string(airport)))
	} else {
		ac.Nav.FlyRoute(generatePatternEntryWaypoints(rwy, opp, faaAP.Elevation, ceiling, patternScale(ac.Nav.Perf),
			s.State.MagneticVariation))
		s.lg.Info("VFR arrival 45-to-downwind",
			slog.String("callsign", string(ac.ADSBCallsign)),
			slog.String("airport", string(airport)))
	}
	ac.HoldingSince = Time{}
}

// admitHoldingArrivals lets the arrival that has been waiting the longest
// into the pattern at each airport where there's now room for one. Orbiting
// aircraft only reconsider when they reach an orbit waypoint, so without
// this a later arrival would regularly take the slot out from under an
// aircraft that had been holding for much longer.
func (s *Sim) admitHoldingArrivals() {
	for _, ac := range s.holdingArrivalsToAdmit() {
		s.enterPattern(ac, ac.ArrivalAirport)
	}
}

// holdingArrivalsToAdmit returns the arrival that has been holding the
// longest at each airport where the pattern is currently clear for one to
// enter, ordered by callsign.
func (s *Sim) holdingArrivalsToAdmit() []*Aircraft {
	airports := make(map[av.ICAOAirportCode]any)
	for _, ac := range s.Aircraft {
		if isHoldingArrival(ac) {
			airports[ac.ArrivalAirport] = nil
		}
	}

	var admit []*Aircraft
	for airport := range airports {
		if !s.patternClearForEntry(airport) {
			continue
		}
		if ac := s.longestHoldingArrival(airport); ac != nil {
			admit = append(admit, ac)
		}
	}
	slices.SortFunc(admit, func(a, b *Aircraft) int { return cmp.Compare(a.ADSBCallsign, b.ADSBCallsign) })

	return admit
}

// isPatternAircraft reports whether the callsign is one of the airport's
// pattern (touch-and-go) aircraft. Note that TouchAndGosRemaining can't be
// used for this: it is 0 during a pattern aircraft's last lap.
func (s *Sim) isPatternAircraft(airport av.ICAOAirportCode, callsign av.ADSBCallsign) bool {
	ps, ok := s.PatternState[airport]
	if !ok {
		return false
	}
	return slices.ContainsFunc(ps.Aircraft,
		func(pa PatternAircraft) bool { return pa.ADSBCallsign == callsign })
}

// isHoldingArrival returns true if the aircraft is flying an orbit, waiting
// for its turn to enter the pattern.
func isHoldingArrival(ac *Aircraft) bool {
	return len(ac.Nav.Waypoints) > 0 && ac.Nav.Waypoints[0].VFRPhase == av.VFRPhaseOrbit
}

// orbitingArrivals returns the number of VFR arrivals that are holding in
// an orbit, waiting to enter the pattern at the given airport.
func (s *Sim) orbitingArrivals(airport av.ICAOAirportCode) int {
	n := 0
	for _, ac := range s.Aircraft {
		if ac.ArrivalAirport == airport && isHoldingArrival(ac) {
			n++
		}
	}
	return n
}

// arrivalsMustHold returns true if an arrival reaching its sequencing point
// at the given airport has to go into an orbit rather than heading for the
// runway: either there's no room in the pattern or another arrival is
// already holding, in which case that one goes first (admitHoldingArrivals
// lets it in when the pattern clears).
func (s *Sim) arrivalsMustHold(airport av.ICAOAirportCode) bool {
	return !s.patternClearForEntry(airport) || s.longestHoldingArrival(airport) != nil
}

// longestHoldingArrival returns the VFR arrival that has been holding the
// longest for a slot in the pattern at the given airport, or nil if none is
// holding. Ties are broken by callsign so that the result doesn't depend on
// map iteration order.
func (s *Sim) longestHoldingArrival(airport av.ICAOAirportCode) *Aircraft {
	var longest *Aircraft
	for _, ac := range s.Aircraft {
		if ac.ArrivalAirport != airport || !isHoldingArrival(ac) {
			continue
		}
		if longest == nil {
			longest = ac
		} else if c := ac.HoldingSince.Compare(longest.HoldingSince); c < 0 ||
			(c == 0 && ac.ADSBCallsign < longest.ADSBCallsign) {
			longest = ac
		}
	}
	return longest
}

// patternClearForEntry returns true if no pattern aircraft is on downwind
// and no other VFR arrival is still on the downwind portion of a pattern
// entry. Traffic on base or final is acceptable — the arrival joins at the
// start of downwind and those aircraft will have cleared by the time it
// gets there.
func (s *Sim) patternClearForEntry(airport av.ICAOAirportCode) bool {
	if ps, ok := s.PatternState[airport]; ok {
		for _, pa := range ps.Aircraft {
			if pa.Phase == PatternDownwind {
				return false
			}
		}
	}

	// Block if another VFR arrival is on the downwind portion of a
	// pattern entry to this airport; once it has turned base there is
	// room for the next one to enter behind it.
	for cs, ac := range s.Aircraft {
		if ac.ArrivalAirport == airport && !s.isPatternAircraft(airport, cs) &&
			len(ac.Nav.Waypoints) > 0 &&
			ac.Nav.Waypoints[0].VFRPhase == av.VFRPhaseDownwind {
			return false
		}
	}

	return true
}

// finalClear returns true if no pattern aircraft or VFR arrival is on
// base, final, or a straight-in approach to this airport.
func (s *Sim) finalClear(airport av.ICAOAirportCode) bool {
	if ps, ok := s.PatternState[airport]; ok {
		for _, pa := range ps.Aircraft {
			if pa.Phase == PatternBase || pa.Phase == PatternFinal {
				return false
			}
		}
	}

	for cs, ac := range s.Aircraft {
		if ac.ArrivalAirport != airport || s.isPatternAircraft(airport, cs) ||
			len(ac.Nav.Waypoints) == 0 {
			continue
		}
		switch ac.Nav.Waypoints[0].VFRPhase {
		case av.VFRPhaseStraightIn, av.VFRPhaseBase, av.VFRPhaseFinal:
			return false
		}
	}

	return true
}

// A VFR arrival holding for the pattern orbits vfrOrbitRadius nm around the
// orbit center of the field's arrival area, give or take vfrOrbitScatter nm
// each way. The center is vfrOrbitOffset nm right of the runway threshold
// unless the airspace there leaves less room than elsewhere. vfrOrbitReach is
// how far from the center the orbit can go, and vfrOrbitClearance is how far
// it stays from the pattern, its entries, and the straight-in.
const (
	vfrOrbitOffset    = 3
	vfrOrbitScatter   = 0.25
	vfrOrbitRadius    = 0.75
	vfrOrbitReach     = vfrOrbitRadius + vfrOrbitScatter*math.Sqrt2
	vfrOrbitClearance = 0.3
)

// generateOrbitWaypoints returns 4 waypoints forming a left circle around
// the orbit center of the airport's arrival area near TPA. The center and
// altitude are randomized slightly so multiple arrivals don't stack on top
// of each other.
func (s *Sim) generateOrbitWaypoints(airport av.ICAOAirportCode) []av.Waypoint {
	rwy, _, ok := s.vfrRunway(airport)
	if !ok {
		return nil
	}
	faaAP, ok := db.DB.Airports[airport]
	if !ok {
		return nil
	}
	area := s.vfrArrivalArea(faaAP)

	// Randomize altitude ±200ft around TPA, staying under any airspace over
	// the orbit.
	tpa := float32(faaAP.Elevation+vfrPatternAltitude) + float32(s.Rand.Intn(401)-200)
	if area.ceiling > 0 {
		tpa = min(tpa, float32(area.ceiling))
	}

	depHdg := math.MagneticToTrue(rwy.Heading, s.State.MagneticVariation)
	lateralDist := s.Rand.Float32Range(-vfrOrbitScatter, vfrOrbitScatter)
	alongDist := s.Rand.Float32Range(-vfrOrbitScatter, vfrOrbitScatter)
	center := math.Offset2LL(area.orbit, depHdg+90, lateralDist)
	center = math.Offset2LL(center, depHdg, alongDist)

	wps := make([]av.Waypoint, 4)
	for i, hdg := range []math.TrueHeading{0, 90, 180, 270} {
		p := math.Offset2LL(center, hdg, vfrOrbitRadius)
		wp := av.Waypoint{
			Fix:      fmt.Sprintf("_orbit_%d", i+1),
			Location: p,
			VFRPhase: av.VFRPhaseOrbit,
		}
		wp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(tpa))
		wp.SetSpeedRestriction(av.MakeAtSpeedRestriction(70))
		wps[i] = wp
	}
	// Re-evaluate at every orbit waypoint so an open entry slot isn't left
	// unused for a full lap; sequenceVFRLanding keeps the current orbit
	// going if the pattern is still busy.
	for i := range wps {
		wps[i].SetSequenceVFRLanding(true)
	}
	return wps
}

// generatePatternEntryWaypoints returns waypoints for a standard 45-degree
// entry to downwind abeam the middle of the runway (AIM 4-3-3), using the
// same dimensions as generatePatternLap, likewise multiplied by scale. The
// last waypoint has the Delete flag set.
func generatePatternEntryWaypoints(rwy, opp av.Runway, elevation, ceiling int,
	scale, magneticVariation float32) []av.Waypoint {
	b := newPatternBuilder(rwy, elevation, ceiling, magneticVariation)
	rwyLen := math.NMDistance2LL(rwy.Threshold, opp.Threshold)
	offset, final := patternDimensions(scale)
	// The 45-degree leg starts 1.5 turn radii out from downwind. A longer
	// one reaches into airspace near some fields that leaves them no room
	// for VFR arrivals. An arrival that has to turn most of the way around
	// onto it, from across the field, joins downwind directly instead.
	enter := 1.5 * patternTurnRadius(scale)

	wps := make([]av.Waypoint, 0, 6)

	wps = append(wps, b.waypoint("_pat_enter45", rwyLen/2+enter, offset+enter, 1200, patternSpeed, av.VFRPhaseDownwind))
	wps = append(wps, b.waypoint("_pat_midfield", rwyLen/2, offset, 1000, patternSpeed, av.VFRPhaseDownwind))
	wps = append(wps, b.downwindAndBase(offset, final)...)

	threshold := b.waypoint("_pat_threshold", 0, 0, 0, 60, av.VFRPhaseFinal)
	threshold.MergeActions(av.WaypointActions{Delete: true})
	wps = append(wps, threshold)

	return wps
}

// generateStraightInWaypoints returns waypoints for a straight-in approach:
// a lineup point 2nm out at 300' AGL, the threshold, and a runway end point.
// The last waypoint has the Delete flag set.
func generateStraightInWaypoints(rwy av.Runway, elevation, ceiling int,
	magneticVariation float32) []av.Waypoint {
	b := newPatternBuilder(rwy, elevation, ceiling, magneticVariation)

	wps := make([]av.Waypoint, 0, 3)
	wps = append(wps, b.waypoint("_pat_lineup", -2, 0, 300, 70, av.VFRPhaseStraightIn))
	wps = append(wps, b.waypoint("_pat_threshold", 0, 0, 0, 60, av.VFRPhaseStraightIn))

	end := b.waypoint("_pat_end", 1, 0, 0, 60, av.VFRPhaseStraightIn)
	end.MergeActions(av.WaypointActions{Delete: true})
	wps = append(wps, end)

	return wps
}
