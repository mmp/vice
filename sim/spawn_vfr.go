// sim/spawn_vfr.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/brunoga/deep"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

// vfrTerrainClearance is how far above the highest nearby terrain a VFR
// flight stays en route. It is applied here rather than built into the
// terrain data, which holds only the highest terrain within 0.5 nm, so that
// it can be tuned without rebuilding the data. Towers and antennas are not in
// that data, so the clearance has to cover them too; a real obstacle database
// would be the fix.
const vfrTerrainClearance = 1000

// Where airspace a VFR flight stays out of has its floor too low to keep
// vfrTerrainClearance under it, the flight keeps vfrShelfClearance above the
// terrain instead: about the least the regulations allow away from congested
// areas (14 CFR 91.119(c)). That applies within vfrShelfReach nm of the
// airspace, where the flight may be held down for it.
const (
	vfrShelfClearance = 500
	vfrShelfReach     = 1
)

// vfrDepartureClimbout is how far in nm from its departure runway a VFR
// flight may still be climbing away from it. The terrain data next to a
// runway can be a couple hundred feet above the field: it is rounded up, and
// the source data includes trees and buildings.
const vfrDepartureClimbout = 1

// Near its fields a VFR flight is climbing out or descending to land and
// keeps less than the full clearance above the terrain: none out to
// vfrDepartureExempt nm from its departure airport or vfrArrivalExempt nm
// from its arrival airport, then more in proportion to the distance, up to
// the full clearance at vfrDepartureRamp and vfrArrivalRamp nm.
const (
	vfrDepartureExempt = 3
	vfrDepartureRamp   = 3
	vfrArrivalExempt   = 1.5
	vfrArrivalRamp     = 5
)

// vfrClearanceScale returns the share of the full clearance above the terrain
// that a VFR flight keeps dDep nm from its departure airport and dArr nm from
// its arrival airport.
func vfrClearanceScale(dDep, dArr float32) float32 {
	ramp := func(d, exempt, full float32) float32 {
		if d <= exempt {
			return 0
		} else if d >= full {
			return 1
		}
		return (d - exempt) / (full - exempt)
	}
	return min(ramp(dDep, vfrDepartureExempt, vfrDepartureRamp), ramp(dArr, vfrArrivalExempt, vfrArrivalRamp))
}

// vfrFloor returns the lowest altitude a VFR flight from depap to arrap may
// be at p. It returns false on the departure runway and within
// vfrDepartureClimbout of it, where the flight is still taking off or
// climbing out and nothing is required. Elsewhere it keeps the share of the
// clearance vfrClearance gives that vfrClearanceScale allows. Near the
// fields, nothing keeps it clear of towers and antennas, which aren't in the
// terrain data.
func (s *Sim) vfrFloor(p math.Point2LL, depap, arrap db.Airport) (int, bool) {
	takeoff, nmPerLongitude := s.vfrTakeoff(depap), s.State.NmPerLongitude
	if math.PointSegmentDistance(math.LL2NM(p, nmPerLongitude), math.LL2NM(takeoff[0], nmPerLongitude),
		math.LL2NM(takeoff[1], nmPerLongitude)) < vfrDepartureClimbout {
		return 0, false
	}
	terrain := s.terrain.HighestTerrain(p)
	scale := vfrClearanceScale(math.NMDistance2LL(p, depap.Location), math.NMDistance2LL(p, arrap.Location))
	if scale == 0 {
		return terrain, true
	}
	return terrain + int(scale*float32(s.vfrClearance(p, terrain))), true
}

// vfrClearance returns how far above the terrain at p a VFR flight stays en
// route: vfrShelfClearance near a shelf of airspace whose floor is above the
// terrain but too low for vfrTerrainClearance, and vfrTerrainClearance
// elsewhere.
func (s *Sim) vfrClearance(p math.Point2LL, terrain int) int {
	if s.vfrAirspace.AnyNear(p, vfrShelfReach, func(v *av.AirspaceVolume) bool {
		return v.Floor > terrain && v.Floor-vfrShelfBuffer < terrain+vfrTerrainClearance
	}) {
		return vfrShelfClearance
	}
	return vfrTerrainClearance
}

// vfrTakeoff returns the runway VFR flights take off from at ap, from the
// start of the takeoff roll to its far end, or ap's location at both ends if
// there is none. Like the runway, it doesn't change during the sim, so it is
// worked out once per airport.
func (s *Sim) vfrTakeoff(ap db.Airport) [2]math.Point2LL {
	if t, ok := s.vfrTakeoffs[ap.Id]; ok {
		return t
	}
	t := [2]math.Point2LL{ap.Location, ap.Location}
	if rwy, opp, ok := s.vfrRunway(ap.Id); ok {
		t = [2]math.Point2LL{rwy.Start, opp.Start}
	}
	s.vfrTakeoffs[ap.Id] = t
	return t
}

// A VFR flight under airspace it avoids stays vfrShelfBuffer below its
// floor and then drops to the next vfrShelfIncrement, which under the usual
// 1200' and 3000' Class B shelves gives 1000' and 2500' -- what pilots fly
// there. Scud running under a shelf is ordinary VFR practice; brushing its
// floor is not, and neither is squeezing through less than minVFRShelfRoom of
// air between a field and the airspace over it. A flight passing over such
// airspace stays at least vfrShelfBuffer above its ceiling.
const (
	vfrShelfBuffer    = 200
	vfrShelfIncrement = 500
	minVFRShelfRoom   = 500
)

// Max altitude for VFR aircraft (below Class A airspace at 18,000')
const maxVFRAltitude = 17500

// vfrCloudClearance is how far below the clouds VFR flights stay (14 CFR
// 91.155).
const vfrCloudClearance = 500

// vfrCloudTop returns the highest a VFR flight between the two airports may
// fly: vfrCloudClearance under the lower of the ceilings reported at them,
// or maxVFRAltitude if neither reports one.
func (s *Sim) vfrCloudTop(depart, arrive av.ICAOAirportCode) int {
	top := maxVFRAltitude
	for _, ap := range []av.ICAOAirportCode{depart, arrive} {
		metar, elev := s.airportMETAR(ap)
		if ceiling, ok := metar.Ceiling(); ok {
			top = min(top, int(elev)+ceiling-vfrCloudClearance)
		}
	}
	return top
}

// vfrCruiseUnder returns the highest VFR cruising altitude at or below top
// for a flight on the given magnetic course over a surface at the given
// elevation: a multiple of 500', which more than 3,000' above the surface
// has to be an odd thousand plus 500' on an easterly course and an even
// thousand plus 500' on a westerly one (14 CFR 91.159).
func vfrCruiseUnder(top, surface int, course math.MagneticHeading) int {
	odd := util.Select(course < 180, 1, 0)
	alt := top / 500 * 500
	for alt > surface+3000 && (alt%1000 != 500 || alt/1000%2 != odd) {
		alt -= 500
	}
	return alt
}

// maxHoldingShortVFR bounds how many VFR departures wait for the runway at a
// time; no more are spawned until the backlog clears.
const maxHoldingShortVFR = 5

// errNoVFRDestination is returned when arrivals are backed up at every
// airport that takes VFR traffic, leaving nowhere to send a VFR departure
// at the moment.
var errNoVFRDestination = errors.New("no VFR destination airport is accepting arrivals")

// spawnVFRDepartures spawns rate-based VFR departures. VFR traffic isn't part
// of the pregenerated schedule: its destinations depend on live arrival
// congestion.
func (s *Sim) spawnVFRDepartures() {
	if s.State.LaunchConfig.DepartureMode != LaunchAutomatic {
		return
	}
	now := s.State.SimTime

	for airport, runways := range util.SortedMap(s.DepartureState) {
		for runway, depState := range util.SortedMap(runways) {
			if now.After(depState.NextVFRSpawn) {
				ac, err := s.makeNewVFRDeparture(airport, runway)
				launched := ac != nil && err == nil
				if launched {
					s.addDepartureToPool(ac, runway, 0 /* no wait at the gate */)
				}
				// Also skip the slot if there was nowhere to send the
				// aircraft or no room under the clouds; otherwise we'd
				// try again every second for as long as arrivals are
				// backed up or the weather stays low.
				if launched || errors.Is(err, errNoVFRDestination) || errors.Is(err, ErrVFRInClouds) {
					depState.NextVFRSpawn = now.Add(randomWait(depState.VFRSpawnRate, false, s.Rand))
				}
			}
		}
	}
}

func (s *Sim) makeNewVFRDeparture(depart av.ICAOAirportCode, runway av.RunwayID) (*Aircraft, error) {
	depState := s.DepartureState[depart][runway]
	if len(depState.ReleasedVFR) >= maxHoldingShortVFR || len(depState.ReleasedIFR) >= maxHoldingShort {
		// There's a backup; hold off on more.
		return nil, nil
	}

	if depState.VFRSpawnRate == 0 || !s.airportIsVMC(depart) {
		return nil, nil
	}

	// Don't waste time trying to find a valid launch if it's been
	// near-impossible to find valid routes.
	if depState.VFRAttempts >= 400 &&
		(depState.VFRSuccesses == 0 || depState.VFRAttempts/depState.VFRSuccesses >= 200) {
		return nil, nil
	}

	randoms, route := s.sampleVFRFlight(s.State.Airports[depart])
	if randoms == nil && route == nil {
		// Nothing with a nonzero rate to sample from.
		return nil, nil
	}

	if route != nil && (s.orbitingArrivals(route.Destination) > 0 || !s.airportIsVMC(route.Destination)) {
		// Arrivals are backed up at the route's destination or it's IMC
		// there; hold off on this one and try again later.
		return nil, errNoVFRDestination
	}

	// The candidates a destination is sampled from don't change over the
	// attempts below: a failed one leaves no trace in the sim and a
	// successful one returns before another sample is drawn.
	var destinations []av.ICAOAirportCode
	var destinationWeights map[av.ICAOAirportCode]float32
	if randoms != nil {
		destinations = util.SortedMapKeys(s.State.DepartureAirports)
		destinationWeights = s.vfrDestinationWeights()
	}
	callsigns := s.currentCallsigns()

	var err error
	for range 5 {
		var arrive av.ICAOAirportCode
		var fleet string
		var routeWps []av.Waypoint
		if randoms != nil {
			// Sample destination airport: may be where we started from.
			dest, ok := rand.SampleWeightedSeq(s.Rand, slices.Values(destinations),
				func(ap av.ICAOAirportCode) float32 { return destinationWeights[ap] })
			if !ok {
				// Arrivals are backed up or it's IMC at every airport
				// that takes VFR traffic; wait for one of them to clear.
				return nil, errNoVFRDestination
			}
			arrive, fleet = dest, randoms.Fleet
		} else {
			arrive, fleet, routeWps = route.Destination, route.Fleet, route.Waypoints
		}

		var ac *Aircraft
		ac, err = s.createUncontrolledVFRDeparture(depart, arrive, fleet, routeWps, callsigns, "")
		// Only count attempts where we actually went looking for a route
		// and the weather didn't stop it; the circuit breaker above is
		// about routes that can't be found, not about destinations being
		// busy or the clouds being low.
		if !errors.Is(err, ErrVFRInClouds) {
			depState.VFRAttempts++
		}
		if err == nil {
			ac.Instructions.Release.Time = s.State.SimTime
			depState.VFRSuccesses++
			return ac, nil
		}
	}
	return nil, err
}

// sampleVFRFlight chooses between the airport's random VFR flights and its
// VFR routes in proportion to their rates. It returns nil for both if none of
// them has a nonzero rate.
func (s *Sim) sampleVFRFlight(ap *av.Airport) (*av.VFRRandomsSpec, *av.VFRRouteSpec) {
	var rateSum float32
	var randoms *av.VFRRandomsSpec
	var route *av.VFRRouteSpec
	if ap.VFR.Randoms.Rate > 0 {
		rateSum = ap.VFR.Randoms.Rate
		randoms = &ap.VFR.Randoms
	}
	for i, r := range ap.VFR.Routes {
		if r.Rate > 0 {
			rateSum += r.Rate
			if s.Rand.Float32() < r.Rate/rateSum {
				randoms, route = nil, &ap.VFR.Routes[i]
			}
		}
	}
	return randoms, route
}

// sampleVFRDeparture samples a VFR departure from the given airport for a
// manual launch slot. Note that it may fail without an error if it's having
// trouble finding a route.
func (s *Sim) sampleVFRDeparture(departureAirport av.ICAOAirportCode) (*Aircraft, error) {
	ap, ok := s.State.Airports[departureAirport]
	if !ok {
		// This shouldn't happen...
		return nil, nil
	}
	if !s.airportIsVMC(departureAirport) {
		return nil, nil
	}
	randoms, route := s.sampleVFRFlight(ap)
	if route != nil {
		if !s.airportIsVMC(route.Destination) {
			return nil, nil
		}
		return s.createUncontrolledVFRDeparture(departureAirport, route.Destination, route.Fleet,
			route.Waypoints, s.currentCallsigns(), "")
	}
	if randoms == nil {
		// This shouldn't happen either...
		return nil, nil
	}

	// Sample destination airport: may be where we started from.
	weights := s.vfrDestinationWeights()
	arrive, ok := rand.SampleWeightedSeq(s.Rand, slices.Values(util.SortedMapKeys(s.State.DepartureAirports)),
		func(ap av.ICAOAirportCode) float32 { return weights[ap] })
	if !ok {
		// Arrivals are backed up at every airport that is VMC, but a
		// controller asked for this aircraft, so send it to one anyway.
		arrive, ok = rand.SampleWeightedSeq(s.Rand, slices.Values(util.SortedMapKeys(s.State.DepartureAirports)),
			func(ap av.ICAOAirportCode) float32 {
				return util.Select(s.airportIsVMC(ap), s.State.Airports[ap].VFRRateSum(), 0)
			})
		if !ok {
			return nil, nil
		}
	}

	return s.createUncontrolledVFRDeparture(departureAirport, arrive, randoms.Fleet, nil, s.currentCallsigns(), "")
}

// vfrDestinationWeights gives the weight for sampling each airport as the
// destination of a random VFR departure. Airports that are IMC weigh nothing,
// and neither do those where arrivals are already backed up waiting to land,
// so that we don't keep adding to the pile. Which those are takes a pass over
// every aircraft in the sim, so they are counted once for all the airports
// rather than once per airport.
func (s *Sim) vfrDestinationWeights() map[av.ICAOAirportCode]float32 {
	orbiting := make(map[av.ICAOAirportCode]int)
	for _, ac := range s.Aircraft {
		if isHoldingArrival(ac) {
			orbiting[ac.ArrivalAirport]++
		}
	}

	weights := make(map[av.ICAOAirportCode]float32, len(s.State.DepartureAirports))
	for ap := range s.State.DepartureAirports {
		if orbiting[ap] == 0 && s.airportIsVMC(ap) {
			weights[ap] = s.State.Airports[ap].VFRRateSum()
		}
	}
	return weights
}

// vfrDownwindOffset is how far to the side of the runway a departure's
// downwind runs for a light aircraft; faster types fly it proportionally
// wider. vfrClimboutSpeed is the speed the turn onto it is flown at, which
// below 10,000' is the 250 knot limit for anything that can reach it.
const vfrDownwindOffset = 1.5

func vfrClimboutSpeed(perf av.AircraftPerformance) float32 {
	return min(250, perf.Speed.CruiseTAS)
}

func (s *Sim) createUncontrolledVFRDeparture(depart, arrive av.ICAOAirportCode, fleet string, routeWps []av.Waypoint,
	callsigns []av.ADSBCallsign, typeOverride string) (*Aircraft, error) {
	simTime := s.State.SimTime
	depap, arrap := db.DB.Airports[depart], db.DB.Airports[arrive]
	rwy, _, ok := s.vfrRunway(depart)
	if !ok {
		return nil, fmt.Errorf("%s: unable to find VFR runway", depart)
	}

	// Nothing else about the candidate matters if there is no room to get
	// into the pattern at the far end without entering the airspace over it.
	terminalCeiling, ok := s.vfrTerminalCeiling(arrap)
	if !ok {
		return nil, ErrVFRDestinationUnderAirspace
	}

	ac := s.sampleAircraft(av.AirlineSpecifier{ICAO: "N", Fleet: fleet}, depart, arrive, callsigns, s.lg)
	if ac == nil {
		return nil, fmt.Errorf("unable to sample a valid aircraft")
	}

	if typeOverride != "" {
		ac.AircraftType = typeOverride
	}

	ac.FlightRules = av.FlightRulesVFR
	ac.Squawk = 0o1200
	if r := s.Rand.Float32(); r < .02 {
		ac.Mode = av.TransponderModeOn // mode-A
	} else if r < .03 {
		ac.Mode = av.TransponderModeStandby // flat out off
	}

	perf, ok := db.DB.AircraftPerformance[ac.AircraftType]
	if !ok {
		return nil, fmt.Errorf("invalid aircraft type: no performance data %q", ac.AircraftType)
	}

	dist := math.NMDistance2LL(depap.Location, arrap.Location)

	mid := math.Mid2f(depap.Location, arrap.Location)
	if arrive == depart {
		dist = float32(s.Rand.IntRange(10, 30))
		// Bias heading to within ±90° of the departure runway heading so
		// the aircraft flies away from the airport before sightseeing,
		// rather than immediately looping back over the field.
		hdg := rwy.Heading + math.MagneticHeading(s.Rand.IntRange(-90, 90))
		v := [2]float32{dist * math.Sin(math.Radians(hdg)), dist * math.Cos(math.Radians(hdg))}
		dnm := math.LL2NM(depap.Location, s.State.NmPerLongitude)
		midnm := math.Add2f(dnm, v)
		mid = math.NM2LL(midnm, s.State.NmPerLongitude)
	}

	// This should be sufficient capacity to avoid reallocations / recopying in the following.
	wps := make([]av.Waypoint, 0, 20)

	wps = append(wps, av.Waypoint{Fix: "_dep_start", Location: rwy.Start})
	opp := math.Offset2LL(rwy.Start, math.MagneticToTrue(rwy.Heading, s.State.MagneticVariation), 1)
	wps = append(wps, av.Waypoint{Fix: "_opp", Location: opp})

	rg := av.MakeRouteGenerator(rwy.Start, opp, s.State.NmPerLongitude)
	wp0 := rg.Waypoint("_dep_climb", 3, 0)
	wps = append(wps, wp0)

	// Fly a downwind if needed
	var hdg math.TrueHeading
	if len(routeWps) > 0 {
		hdg = math.Heading2LL(opp, routeWps[0].Location)
	} else {
		hdg = math.Heading2LL(opp, mid)
	}
	turn := math.HeadingSignedTurn(math.MagneticToTrue(rwy.Heading, s.State.MagneticVariation), hdg)
	if turn < -120 || turn > 120 {
		// Reversing onto a downwind takes twice the turn radius of lateral
		// room, which the light-aircraft spacing below doesn't give a fast
		// one: it would circle the downwind fix without ever reaching it.
		// Widen the whole leg for those rather than narrow it for everyone.
		k := max(1, 2*nav.TurnRadius(perf, vfrClimboutSpeed(perf))/vfrDownwindOffset)
		side := util.Select(turn < 0, k, -k)
		wps = append(wps, rg.Waypoint("_dep_downwind1", k, side*vfrDownwindOffset))
		wps = append(wps, rg.Waypoint("_dep_downwind2", 0, side*vfrDownwindOffset))
		wps = append(wps, rg.Waypoint("_dep_downwind3", -2*k, side*vfrDownwindOffset))
	}

	// The terrain floor shapes the routes made up here; a scenario's route is
	// flown as its author wrote it.
	checkTerrain := len(routeWps) == 0

	// Cruise above the terrain on the way, as far as the route is known yet,
	// and under the clouds. A flight with no room between the two doesn't
	// go, and neither does one the clouds would hold below pattern altitude.
	var limits CruiseLimits
	if checkTerrain {
		planned := []av.Waypoint{{Location: depap.Location}, {Location: mid}, {Location: arrap.Location}}
		limits.Floor = slices.Max(s.vfrFloors(sampleRoute(planned), depap, arrap))
	}
	ac.CruiseAltitude = ac.FiledCruiseAltitude(perf, limits, s.State.MagneticVariation, s.Rand)
	cloudTop := s.vfrCloudTop(depart, arrive)
	if ac.CruiseAltitude > cloudTop {
		surface := max(depap.Elevation, arrap.Elevation)
		ac.CruiseAltitude = vfrCruiseUnder(cloudTop, surface,
			cruiseCourse(depart, arrive, s.State.MagneticVariation))
		if ac.CruiseAltitude < max(limits.Floor, surface+vfrPatternAltitude) {
			return nil, ErrVFRInClouds
		}
	}

	var randomizeAltitudeRange bool
	if len(routeWps) > 0 {
		wps = append(wps, routeWps...)
		// The route is held under the clouds where its altitudes allow;
		// where they don't, the check of the flown route below rejects it.
		for i := len(wps) - len(routeWps); i < len(wps); i++ {
			if ar := wps[i].AltitudeRestriction(); ar != nil {
				ar.Range[1] = max(ar.Range[0], min(ar.Range[1], float32(cloudTop)))
			}
		}
		randomizeAltitudeRange = true
	} else {
		randomizeAltitudeRange = false
		depEnd := wps[len(wps)-1].Location

		radius := .15 * dist

		airwork := func() bool {
			if depart == arrive {
				return s.Rand.Intn(3) == 0
			}
			return s.Rand.Intn(10) == 0
		}()

		const nsteps = 10
		for i := 1; i < nsteps-1; i++ { // skip first one and last one
			t := float32(i) / nsteps

			pt := func() math.Point2LL {
				if i <= nsteps/2 {
					return math.Lerp2f(2*t, depEnd, mid)
				} else {
					return math.Lerp2f(2*t-1, mid, arrap.Location)
				}
			}()

			var ar av.AltitudeRestriction
			alt := float32(ac.CruiseAltitude)
			if i < nsteps/2 {
				// At or above for the first half, even if unattainable so that they climb
				ar = av.MakeAtOrAboveAltitudeRestriction(alt)
			} else if i < nsteps-2 {
				// at or below to be able to start descending
				ar = av.MakeAtOrBelowAltitudeRestriction(alt)
			} else {
				// Last one: down to circuit height and under anything over
				// the field, so that the arrival maneuvering that follows --
				// the pattern entry, or an orbit if the pattern is full --
				// happens below the airspace rather than descending through
				// it. Those waypoints are built when the aircraft gets here,
				// long after this route was checked, so this is what keeps
				// them clear.
				high := float32(min(arrap.Elevation+2000, terminalCeiling, cloudTop))
				ar = av.MakeRangeAltitudeRestriction(min(float32(arrap.Elevation+1500), high), high)
			}

			wp := av.Waypoint{
				Fix:      "_route" + strconv.Itoa(i),
				Location: pt,
			}
			wp.SetAltitudeRestriction(ar)
			wp.InitExtra().Radius = util.Select(i <= 1, 0.2*radius, radius)
			wps = append(wps, wp)

			if airwork && i == nsteps/2 {
				// setUpAirwork gives it its altitudes once the route is final.
				extra := wps[len(wps)-1].InitExtra()
				extra.AirworkRadius = int8(float32(s.Rand.IntRange(4, 8)) * nav.AirworkAreaScale(perf))
				extra.AirworkMinutes = int8(s.Rand.IntRange(5, 20))
			}
		}
	}

	wps[len(wps)-1].SetSequenceVFRLanding(true)

	if err := ac.InitializeVFRDeparture(s.State.Airports[depart], rwy.Id, wps, s.PilotDelays, randomizeAltitudeRange,
		s.State.NmPerLongitude, s.State.MagneticVariation, s.wxModel, simTime, s.Rand, s.lg); err != nil {
		return nil, err
	}

	// Only now is the route the one the aircraft will fly: building the Nav
	// scatters the waypoints within their radii. Detours around airspace
	// start from that route, and the terrain and shelf legs have to be
	// sampled along it rather than the one they were planned on, both so the
	// airspace and terrain they clear are what is overflown and so they land
	// on the legs they divide rather than off to one side of them.
	ac.Nav.Waypoints, ok = s.detourAroundAirspace(ac.Nav.Waypoints, ac.CruiseAltitude, depap, arrap)
	if !ok {
		return nil, ErrViolatedAirspace
	}
	// Where the terrain and a shelf meet, the shelf wins, which
	// adjustRouteForShelves only allows if it leaves the flight above the
	// terrain's floor.
	if checkTerrain {
		ac.Nav.Waypoints = s.adjustRouteForTerrain(ac.Nav.Waypoints, depap, arrap)
	}
	ac.Nav.Waypoints, ok = s.adjustRouteForShelves(ac.Nav.Waypoints, ac.CruiseAltitude, depap, arrap, checkTerrain)
	if !ok {
		return nil, ErrViolatedAirspace
	}
	s.setUpAirwork(ac.Nav.Waypoints, checkTerrain, perf, cloudTop)
	if checkTerrain {
		limitDescents(ac.Nav.Waypoints, vfrDescentGradient(perf))
	}

	// Deep-copy only Nav (not the full Aircraft) to avoid copying
	// maps, pointers, and fields unused during route validation.
	simNav := deep.MustCopy(ac.Nav)
	simNav.Prespawn = true
	prespawnWxs := s.wxModel.Lookup(simNav.FlightState.Position,
		simNav.FlightState.Altitude, simTime.Time())
	for i := range 3 * 60 * 60 { // limit to 3 hours of sim time, just in case
		result := simNav.UpdateWithWeather("", prespawnWxs, nil, ac.FlightRules, simTime.NavTime(), false)
		if wp := result.PassedWaypoint; wp != nil {
			if wp.HasDeleteAction() {
				return ac, nil
			}
			if wp.SequenceVFRLanding() {
				// Generate descent waypoints so prespawn validates the
				// descent from cruise altitude through any airspace down to
				// pattern altitude.
				arrAP, ok := db.DB.Airports[ac.ArrivalAirport]
				if !ok {
					return ac, nil
				}
				patternAlt := float32(arrAP.Elevation + vfrPatternAltitude)
				pos := simNav.FlightState.Position
				alt := simNav.FlightState.Altitude
				dest := arrAP.Location
				mid := math.Point2LL(math.Lerp2f(0.5, pos, dest))
				midAlt := (alt + patternAlt) / 2

				var descentWps []av.Waypoint
				descentWps = append(descentWps, av.Waypoint{
					Fix:      "_descent_mid",
					Location: mid,
				})
				descentWps[0].SetAltitudeRestriction(av.MakeAtAltitudeRestriction(midAlt))
				descentWps[0].SetSpeedRestriction(av.MakeAtSpeedRestriction(90))

				endWp := av.Waypoint{
					Fix:      "_descent_end",
					Location: dest,
				}
				endWp.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(patternAlt))
				endWp.SetSpeedRestriction(av.MakeAtSpeedRestriction(70))
				endWp.MergeActions(av.WaypointActions{Delete: true})
				descentWps = append(descentWps, endWp)

				if checkTerrain {
					// It stays as high as the terrain asks, but it never
					// climbs: the flight is already under the airspace it has
					// to stay out of.
					start := av.Waypoint{Fix: "_descent_start", Location: pos}
					descentWps = s.adjustRouteForTerrain(append([]av.Waypoint{start}, descentWps...), depap, arrap)[1:]
					for i := range descentWps {
						if ar := descentWps[i].AltitudeRestriction(); ar != nil {
							ar.Range[0] = min(ar.Range[0], alt)
						}
					}
				}
				simNav.FlyRoute(descentWps)
				continue
			}
		}

		if (i % 4) != 0 {
			continue
		}
		pos := simNav.FlightState.Position
		alt := int(simNav.FlightState.Altitude)
		if s.vfrAirspace.Inside(pos, alt) || s.State.FacilityAdaptation.Filters.VFRInhibit.Inside(pos, alt) {
			return nil, ErrViolatedAirspace
		}
		if alt > cloudTop {
			return nil, ErrVFRInClouds
		}
		if !checkTerrain || simNav.Airwork != nil {
			// Airwork keeps its own heights above the terrain in its area.
			continue
		}
		if floor, ok := s.vfrFloor(pos, depap, arrap); ok && simNav.FlightState.Altitude < float32(floor) {
			var wpName string
			if len(simNav.Waypoints) > 0 {
				wpName = simNav.Waypoints[0].Fix
			}
			nav.NavLog(string(ac.ADSBCallsign), simTime.NavTime(), "state",
				"rejected at %.0f' (terrain %d', need %d') heading to %q, pos %v, %.1fnm from dep, %.1fnm from arr",
				simNav.FlightState.Altitude, s.terrain.HighestTerrain(pos), floor, wpName, pos,
				math.NMDistance2LL(pos, depap.Location), math.NMDistance2LL(pos, arrap.Location))
			return nil, ErrVFRBelowTerrain
		}
	}

	return nil, ErrVFRSimTookTooLong
}

// airworkLowest is the height above the terrain that the lowest airwork
// maneuver goes down to: a simulated engine failure, which goes around 500'
// over the field it would have landed in. airworkHighest is the height of
// the top of a practice area that setUpAirwork makes up.
const (
	airworkLowest  = 500
	airworkHighest = 6000
)

// setUpAirwork gives each airwork waypoint in a route the highest terrain
// in its area, which its maneuvers keep their heights above. If the route
// was made up here, it also sets the altitudes the airwork may use: from
// airworkLowest above the terrain up to airworkHighest above it, under the
// airspace over the area and cloudTop and within the aircraft's ceiling.
// Without 1,000' of room, the aircraft does no airwork. A scenario's route
// keeps the altitudes its author gave, held under the airspace over the area
// and cloudTop as the rest of the route is held under the shelves it passes,
// though never below 1,000' over the terrain: staying clear of the ground
// comes first.
func (s *Sim) setUpAirwork(wps []av.Waypoint, madeUp bool, perf av.AircraftPerformance, cloudTop int) {
	for i := range wps {
		wp := &wps[i]
		if wp.AirworkMinutes() == 0 {
			continue
		}
		// Maneuvers may stray a mile past the area's radius.
		area := math.BoundLatLongCircle(wp.Location, float32(wp.AirworkRadius())+1)
		terrain, ceiling := s.terrain.HighestTerrainIn(area), min(s.vfrCeiling(area), cloudTop)
		wp.Extra.AirworkTerrain = int16(terrain)
		if !madeUp {
			if ar := wp.AltitudeRestriction(); ar != nil {
				top := float32(max(ceiling, terrain+1000))
				ar.Range[1] = max(ar.Range[0], min(ar.Range[1], top))
			}
			continue
		}
		low := terrain + airworkLowest
		high := min(terrain+airworkHighest, ceiling, maxVFRAltitude, int(perf.Ceiling))
		if high < low+1000 {
			wp.Extra.AirworkRadius, wp.Extra.AirworkMinutes = 0, 0
			continue
		}
		wp.SetAltitudeRestriction(av.MakeRangeAltitudeRestriction(float32(low), float32(high)))
	}
}
