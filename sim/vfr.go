// sim/vfr.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// processInterfacilityVFR handles auto-association of interfacility VFR
// plans (5.5.13). When an unassociated LocalEnroute VFR plan shares an
// ACID with an associated track, it means the interfacility VFR command
// created a NAS VFR plan for that track. After a delay simulating ARTCC
// processing, the VFR plan auto-associates with the track, replacing the
// old local plan and transferring the NAS beacon code.
func (s *Sim) processInterfacilityVFR(now Time) {
	for i, vfrFP := range slices.Backward(s.STARSComputer.FlightPlans) {

		if vfrFP.PlanType != LocalEnroute || vfrFP.Rules != av.FlightRulesVFR {
			continue
		}
		if vfrFP.CoordinationTime.IsZero() || now.Sub(vfrFP.CoordinationTime) < 4*time.Second {
			continue
		}

		// Find the associated track with matching ACID.
		for _, ac := range s.Aircraft {
			if !ac.IsAssociated() || ac.FlightPlan.ACID != vfrFP.ACID {
				continue
			}

			// Clean up old local plan: return its local squawk to the pool.
			oldFP := ac.FlightPlan
			s.LocalCodePool.Return(oldFP.AssignedSquawk)
			s.STARSComputer.returnListIndex(oldFP.ListIndex)
			if s.CIDAllocator != nil && oldFP.CID != "" {
				if err := s.CIDAllocator.Release(oldFP.CID); err != nil {
					s.lg.Warnf("%s: %v", oldFP.CID, err)
				}
			}
			if oldFP.StripOwner != "" {
				s.freeStripCID(oldFP.StripCID)
			}

			// Remove VFR plan from unassociated list and associate with track.
			s.STARSComputer.FlightPlans = slices.Delete(s.STARSComputer.FlightPlans, i, i+1)
			ac.AssociateFlightPlan(vfrFP)

			s.eventStream.Post(Event{
				Type: FlightPlanAssociatedEvent,
				ACID: vfrFP.ACID,
			})
			break
		}
	}
}

// The VFR rates of a scenario are those of the best conditions: late in the
// morning on a clear, calm, and mild day, which for cross-country flights is
// a Saturday. A vfrShare gives how much of that traffic flies in other
// conditions.
//
// The shares below come from the historical flight data. They are a fit to
// the 160,000 departures that aircraft of types that mostly fly VFR made on
// flights of under 150 nm from July 2025 through September 2026. The fit
// compares each airport only with itself and takes every condition to scale
// the traffic independently of the others. The shares for the clouds leave
// out the traffic that also flew in IMC, since that was IFR. The flight data
// has no flights that landed where they took off, so local flights stand in
// for those and for pattern traffic.

// vfrShare is the share of the VFR traffic of the best conditions that flies
// in others, for local flights and for cross-country ones.
type vfrShare struct {
	local, crossCountry float32
}

// vfrCrossCountryDistance is how long a VFR flight is, in nm, for it to count
// as a cross-country flight rather than a local one.
const vfrCrossCountryDistance = 40

// vfrHourShare is the share of VFR traffic in each hour of the local day.
var vfrHourShare = [24]float32{
	.03, .01, .01, .01, .01, .04, .2, .5, .65, .8, 1, 1,
	1, .95, .95, .85, .8, .65, .5, .4, .3, .25, .15, .05,
}

// vfrDayShare is the share of cross-country VFR traffic on each day of the
// week. Local flights have no such table: those in the data are fewer on
// weekends, but it lacks the flights that return to their airport, so it
// can't say whether local traffic as a whole is.
var vfrDayShare = [7]float32{
	time.Sunday:    .85,
	time.Monday:    .75,
	time.Tuesday:   .75,
	time.Wednesday: .75,
	time.Thursday:  .75,
	time.Friday:    .85,
	time.Saturday:  1,
}

// vfrTimeShare returns the share of VFR traffic that flies at t, which is in
// the local time of the airport it departs from.
func vfrTimeShare(t time.Time) vfrShare {
	hour := vfrHourShare[t.Hour()]
	return vfrShare{local: hour, crossCountry: hour * vfrDayShare[t.Weekday()]}
}

// vfrWeatherShare returns the share of VFR traffic that flies in the weather
// of the report, which is none of it in IMC.
func vfrWeatherShare(m wx.METAR) vfrShare {
	if m.Raw == "" {
		return vfrShare{local: 1, crossCountry: 1}
	}
	if !m.IsVMC() {
		return vfrShare{}
	}

	share := float32(1)
	if vis, err := m.Visibility(); err == nil {
		switch {
		case vis < 5:
			share *= .65
		case vis < 6:
			share *= .75
		case vis < 10:
			share *= .85
		}
	}

	wind := m.WindSpeed
	if m.WindGust != nil {
		wind = max(wind, *m.WindGust)
	}
	switch {
	case wind >= 30:
		share *= .2
	case wind >= 25:
		share *= .45
	case wind >= 20:
		share *= .65
	case wind >= 15:
		share *= .8
	case wind >= 10:
		share *= .9
	}

	switch temp := m.Temperature.Celsius(); {
	case temp < -5:
		share *= .45
	case temp < 0:
		share *= .65
	case temp < 5:
		share *= .75
	case temp < 10:
		share *= .8
	case temp >= 35:
		share *= .65
	case temp >= 30:
		share *= .85
	}

	if m.HasPrecipitation() {
		share *= .45
	}

	sky := vfrSkyShare(m)
	return vfrShare{local: share * sky.local, crossCountry: share * sky.crossCountry}
}

// vfrSkyShare returns the share of VFR traffic that flies under the clouds of
// the report. Low clouds keep more cross-country flights than local ones on
// the ground.
func vfrSkyShare(m wx.METAR) vfrShare {
	ceiling, ok := m.Ceiling()
	switch {
	case !ok && m.IsClear():
		return vfrShare{local: 1, crossCountry: 1}
	case !ok:
		return vfrShare{local: .9, crossCountry: .8}
	case ceiling < 1500:
		return vfrShare{local: .2, crossCountry: .15}
	case ceiling < 2000:
		return vfrShare{local: .25, crossCountry: .15}
	case ceiling < 3000:
		return vfrShare{local: .4, crossCountry: .25}
	case ceiling < 5000:
		return vfrShare{local: .6, crossCountry: .45}
	case ceiling < 10000:
		return vfrShare{local: .65, crossCountry: .5}
	default:
		return vfrShare{local: .8, crossCountry: .6}
	}
}

// vfrTraffic is the VFR traffic of the sim in the current conditions: how much
// of the traffic of the best conditions flies. What it holds follows from the
// scenario and the sim's weather and time, so it isn't saved with the sim.
type vfrTraffic struct {
	airports []vfrAirport
	share    float32 // of the VFR departures of all of the airports
}

// vfrAirport is an airport that VFR flights depart from or arrive at.
type vfrAirport struct {
	icao    av.ICAOAirportCode
	station av.ICAOAirportCode // whose reports give its weather
	zone    *time.Location
	rate    float32 // how many VFR flights depart an hour in the best conditions
	flights []vfrFlight

	report  string // the text of the report that weather is for
	weather vfrShare
	time    vfrShare

	departures float32 // share of its VFR departures that fly
	pattern    float32 // share of its pattern traffic that flies
}

// vfrFlight is one of the kinds of VFR flights that depart an airport: those
// to a destination, along a route that the scenario gives or, if route is
// nil, along one made up for each of them.
type vfrFlight struct {
	arrive       av.ICAOAirportCode
	arriveIndex  int // in vfrTraffic.airports
	crossCountry bool
	fleet        string
	route        []av.Waypoint
	bestRate     float32 // how many depart an hour in the best conditions
	rate         float32 // and in the current ones
}

func (f vfrFlight) currentRate() float32 { return f.rate }

// makeVFRTraffic returns the sim's VFR traffic without regard to the
// conditions. It leaves out the flights to fields that have no room for VFR
// arrivals under their airspace; the other flights from the same airport
// make up their share of its departures.
func (s *Sim) makeVFRTraffic() *vfrTraffic {
	t := &vfrTraffic{}
	addAirport := func(icao av.ICAOAirportCode, rate float32) {
		ap := vfrAirport{icao: icao, rate: rate, zone: time.UTC}
		ap.station, _ = metarStationFor(s.WeatherStations, icao)
		if zone, ok := db.DB.AirportTimeZone(icao); ok {
			ap.zone = zone
		}
		t.airports = append(t.airports, ap)
	}

	var total float32
	for _, icao := range util.SortedMapKeys(s.State.DepartureAirports) {
		if rate := s.State.Airports[icao].VFRRateSum(); rate > 0 {
			addAirport(icao, rate)
			total += rate
		}
	}
	departures := len(t.airports)

	for i := range departures {
		depart := t.airports[i].icao
		addFlight := func(arrive int, fleet string, route []av.Waypoint, rate float32) {
			icao := t.airports[arrive].icao
			if _, ok := s.vfrTerminalCeiling(db.DB.Airports[icao]); !ok {
				return
			}
			distance := math.NMDistance2LL(db.DB.Airports[depart].Location, db.DB.Airports[icao].Location)
			t.airports[i].flights = append(t.airports[i].flights, vfrFlight{
				arrive:       icao,
				arriveIndex:  arrive,
				crossCountry: distance >= vfrCrossCountryDistance,
				fleet:        fleet,
				route:        route,
				bestRate:     rate,
			})
		}

		vfr := s.State.Airports[depart].VFR
		// Random flights go to the airports that have VFR departures, this
		// one included, in proportion to how many depart from each.
		if vfr.Randoms.Rate > 0 {
			for arrive := range departures {
				addFlight(arrive, vfr.Randoms.Fleet, nil, vfr.Randoms.Rate*t.airports[arrive].rate/total)
			}
		}
		for _, r := range vfr.Routes {
			arrive := slices.IndexFunc(t.airports, func(ap vfrAirport) bool { return ap.icao == r.Destination })
			if arrive == -1 {
				arrive = len(t.airports)
				addAirport(r.Destination, 0)
			}
			addFlight(arrive, r.Fleet, r.Waypoints, r.Rate)
		}
	}
	return t
}

// updateShares works out how much of the traffic flies from the weather and
// the time at each airport. A flight goes by the time of day where it departs
// and by the worse of the weather at its two airports.
func (t *vfrTraffic) updateShares() {
	var best, current float32
	for i := range t.airports {
		ap := &t.airports[i]
		ap.pattern = ap.time.local * ap.weather.local

		var rate, bestRate float32
		for j := range ap.flights {
			f := &ap.flights[j]
			arrive := t.airports[f.arriveIndex].weather
			if f.crossCountry {
				f.rate = f.bestRate * ap.time.crossCountry * min(ap.weather.crossCountry, arrive.crossCountry)
			} else {
				f.rate = f.bestRate * ap.time.local * min(ap.weather.local, arrive.local)
			}
			rate += f.rate
			bestRate += f.bestRate
		}
		if bestRate > 0 {
			ap.departures = rate / bestRate
		}
		best += bestRate
		current += rate
	}
	if best > 0 {
		t.share = current / best
	}
}

// departing returns the airport if it has VFR departures.
func (t *vfrTraffic) departing(icao av.ICAOAirportCode) (vfrAirport, bool) {
	i := slices.IndexFunc(t.airports, func(ap vfrAirport) bool { return ap.icao == icao && ap.rate > 0 })
	if i == -1 {
		return vfrAirport{}, false
	}
	return t.airports[i], true
}

// currentVFRTraffic returns the sim's VFR traffic in the current conditions.
// It works out the shares of it that fly only when the weather report or the
// share for the time of day has changed at one of the airports.
func (s *Sim) currentVFRTraffic() *vfrTraffic {
	changed := s.vfrTraffic == nil
	if changed {
		s.vfrTraffic = s.makeVFRTraffic()
	}

	now := s.State.SimTime.Time()
	for i := range s.vfrTraffic.airports {
		ap := &s.vfrTraffic.airports[i]
		if metar, _ := s.metarAt(ap.station); changed || metar.Raw != ap.report {
			ap.report, ap.weather = metar.Raw, vfrWeatherShare(metar)
			changed = true
		}
		if share := vfrTimeShare(now.In(ap.zone)); share != ap.time {
			ap.time = share
			changed = true
		}
	}
	if changed {
		s.vfrTraffic.updateShares()
	}
	return s.vfrTraffic
}

// slowVFRClocks makes the time until each airport's next VFR departure and
// pattern aircraft, and until the next flight following request, pass at the
// pace that the current conditions allow. It is called once a second. Those
// times are set from the rates of the best conditions, so in any others only
// a share of the second counts, and they are put off by the rest of it.
func (s *Sim) slowVFRClocks() {
	slow := func(next Time, share float32) Time {
		return next.Add(time.Duration((1 - share) * float32(time.Second)))
	}

	traffic := s.currentVFRTraffic()
	for i := range traffic.airports {
		ap := &traffic.airports[i]
		for _, depState := range s.DepartureState[ap.icao] {
			depState.NextVFRSpawn = slow(depState.NextVFRSpawn, ap.departures)
		}
		if ps, ok := s.PatternState[ap.icao]; ok {
			ps.NextSpawn = slow(ps.NextSpawn, ap.pattern)
		}
	}
	s.NextVFFRequest = slow(s.NextVFFRequest, traffic.share)
}

func (s *Sim) RequestFlightFollowing() error {
	if err := s.requestRandomFlightFollowing(); err != nil {
		return err
	}
	s.publish()
	return nil
}

func (s *Sim) requestRandomFlightFollowing() error {
	// The positions that take requests and the airspace each takes them in.
	type position struct {
		tcp      TCP
		airspace []av.AirspaceVolume
	}
	var positions []position
	for tcpStr, cc := range util.SortedMap(s.State.FacilityAdaptation.Positions) {
		if len(cc.FlightFollowingAirspace) == 0 {
			continue
		}
		if tcp := s.State.ResolveController(TCP(tcpStr)); !s.isVirtualController(tcp) {
			positions = append(positions, position{tcp: tcp, airspace: cc.FlightFollowingAirspace})
		}
	}
	if len(positions) == 0 {
		return ErrNoVFRAircraftForFlightFollowing
	}

	candidates := make(map[av.ADSBCallsign]TCP)
	for ac := range util.SortedMapValues(s.Aircraft) {
		if ac.IsAssociated() || ac.FlightRules != av.FlightRulesVFR || ac.RequestedFlightFollowing || !ac.IsAirborne() {
			continue
		}
		if ac.Altitude() < ac.DepartureAirportElevation()+500 &&
			math.NMDistance2LL(ac.Position(), ac.DepartureAirportLocation()) < 1 {
			// Barely off the ground at the departure airport.
			continue
		}
		if math.NMDistance2LL(ac.Position(), ac.ArrivalAirportLocation()) < 15 {
			// It's landing soon, so never mind.
			continue
		}
		if ac.WillDoAirwork() {
			// Aircraft doing airwork won't call in for flight following.
			continue
		}
		if ac.TouchAndGosRemaining > 0 {
			continue
		}

		for _, pos := range positions {
			if slices.ContainsFunc(pos.airspace, func(vol av.AirspaceVolume) bool {
				return vol.Inside(ac.Position(), int(ac.Altitude()))
			}) {
				candidates[ac.ADSBCallsign] = pos.tcp
			}
		}
	}

	if len(candidates) == 0 {
		return ErrNoVFRAircraftForFlightFollowing
	}

	cs, ok := rand.SampleSeq(s.Rand, slices.Values(util.SortedMapKeys(candidates)))
	if !ok {
		return ErrNoVFRAircraftForFlightFollowing
	}

	s.requestFlightFollowing(s.Aircraft[cs], candidates[cs])

	return nil
}

func (s *Sim) possiblyRequestFlightFollowing() {
	if s.prespawn || s.State.SimTime.Before(s.NextVFFRequest) {
		return
	}
	// If no aircraft can make the request yet, the first that can will.
	if err := s.requestRandomFlightFollowing(); err == nil {
		s.NextVFFRequest = s.State.SimTime.Add(randomWait(float32(s.State.LaunchConfig.VFFRequestRate), false, s.Rand))
	}
}

func (s *Sim) requestFlightFollowing(ac *Aircraft, tcp TCP) {
	ac.RequestedFlightFollowing = true
	s.setControllerFrequency(ac, ControlPosition(tcp))

	// About 90% of the time, make an abbreviated request and wait for "go ahead"
	if s.Rand.Float32() < 0.9 {
		ac.Instructions.WaitingForGoAhead = true
		s.enqueuePilotTransmission(ac.ADSBCallsign, tcp, PendingTransmissionFlightFollowingReq)
	} else {
		// Full flight following request
		s.enqueuePilotTransmission(ac.ADSBCallsign, tcp, PendingTransmissionFlightFollowingFull)
	}
}

// requestsFlightFollowing reports whether the pilot asked for flight
// following and no controller has taken the flight yet.
func (ac *Aircraft) requestsFlightFollowing() bool {
	return ac.RequestedFlightFollowing && !ac.IsAssociated()
}

// vfrPositionReference is what a VFR pilot describes their position relative
// to in a flight following request: an airport, a VOR given by its
// identifier, or a scenario reporting point.
type vfrPositionReference struct {
	Airport     av.ICAOAirportCode
	VOR         string
	Description string
	Location    math.Point2LL
}

// isReferenceAirport reports whether a database airport is one a pilot might
// name in a position report: it must come from the CIFP, which is what gives
// it runways, and not be a heliport or a minor strip.
func isReferenceAirport(ap db.Airport) bool {
	if ap.Name == "" || len(ap.Runways) == 0 {
		return false
	}
	return !slices.ContainsFunc([]string{"Airstrip", "Airpark", "Balloonport", "Base", "Field", "Heliport", "Helistop", "Helipad", "Strip"},
		func(s string) bool { return strings.HasSuffix(ap.Name, s) })
}

// vfrPositionReference chooses the point a VFR pilot reports their position
// relative to. A point the controller knows well beats a nearer obscure
// one: the departure airport, the scenario's reporting points, and then the
// scenario's airports together with VORs are each accepted within a radius
// that grows with how familiar they are. Failing all of those, the closest
// airport in the database is used. A VOR on a scenario airport's field is
// that airport, so the airport is named rather than the VOR.
func (s *Sim) vfrPositionReference(ac *Aircraft) vfrPositionReference {
	pos := ac.Position()
	closest := func(cands ...iter.Seq[vfrPositionReference]) (ref vfrPositionReference, dist float32, ok bool) {
		for _, seq := range cands {
			for c := range seq {
				if d := math.NMDistance2LLFast(pos, c.Location, s.State.NmPerLongitude); !ok || d < dist {
					ref, dist, ok = c, d, true
				}
			}
		}
		return
	}

	dep := vfrPositionReference{Airport: ac.DepartureAirport, Location: ac.DepartureAirportLocation()}
	if math.NMDistance2LLFast(pos, dep.Location, s.State.NmPerLongitude) <= 3 {
		return dep
	}

	rps := util.MapSlice(s.VFRReportingPoints, func(rp av.VFRReportingPoint) vfrPositionReference {
		return vfrPositionReference{Description: rp.Description, Location: rp.Location.Point2LL}
	})
	if ref, d, ok := closest(slices.Values(append(rps, dep))); ok && d <= 7 {
		return ref
	}

	scenario := util.MapSeq(maps.Keys(s.State.Airports), func(icao av.ICAOAirportCode) vfrPositionReference {
		return vfrPositionReference{Airport: icao, Location: s.State.Airports[icao].Location}
	})
	// The reference points of the largest airports are 3 miles from the
	// VORs on their fields.
	onScenarioAirport := func(p math.Point2LL) bool {
		for _, ap := range s.State.Airports {
			if math.NMDistance2LLFast(p, ap.Location, s.State.NmPerLongitude) < 4 {
				return true
			}
		}
		return false
	}
	vors := util.FilterSeq(maps.Values(db.DB.Navaids), func(na db.Navaid) bool {
		return na.Type == "VOR" && !onScenarioAirport(na.Location)
	})
	vorRefs := util.MapSeq(vors, func(na db.Navaid) vfrPositionReference {
		return vfrPositionReference{VOR: na.Id, Location: na.Location}
	})
	if ref, d, ok := closest(scenario, vorRefs); ok && d <= 10 {
		return ref
	}

	database := func(yield func(vfrPositionReference) bool) {
		for icao, ap := range db.DB.Airports {
			if isReferenceAirport(ap) && !yield(vfrPositionReference{Airport: icao, Location: ap.Location}) {
				return
			}
		}
	}
	if ref, _, ok := closest(database); ok {
		return ref
	}
	return dep
}

// generateFlightFollowingMessage creates the full flight following request message
// from the aircraft's current state, making its choices of what to say with r.
// relativePosition says where p is from ref the way a pilot reports it,
// ready to precede the name of ref: "overhead", "one mile North of", or
// "5 miles West of".
func relativePosition(p, ref math.Point2LL) string {
	dist := math.NMDistance2LL(p, ref)
	dir := math.Compass(math.Heading2LL(ref, p))
	if dist < 1 {
		return "overhead"
	} else if nm := int(dist + 0.5); nm == 1 {
		return "one mile " + dir + " of"
	} else {
		return strconv.Itoa(nm) + " miles " + dir + " of"
	}
}

func (s *Sim) generateFlightFollowingMessage(ac *Aircraft, r *rand.Rand) *speech.RadioTransmission {
	rt := speech.MakeContactTransmission("[we're {anactype}|{actype}]", ac.AircraftType)

	ref := s.vfrPositionReference(ac)
	dist := math.NMDistance2LL(ac.Position(), ref.Location)
	if dist < 2 && ref.Airport == ac.DepartureAirport {
		rt.Add("departing {airport}", ac.DepartureAirport)
	} else {
		loc := relativePosition(ac.Position(), ref.Location)
		switch {
		case ref.Airport != "":
			rt.Add(loc+" {airport}", ref.Airport)
		case ref.VOR != "":
			rt.Add(loc+" {fix} VOR", ref.VOR)
		default:
			rt.Add(loc + " " + ref.Description)
		}
	}

	var alt *speech.RadioTransmission
	// Get the aircraft's target altitude from the navigation system
	targetAlt, _, _ := ac.Nav.TargetAltitude()
	currentAlt := ac.Altitude()

	// Check if we're in a climb or descent (more than 100 feet difference)
	if currentAlt < targetAlt {
		// Report current altitude and target altitude when climbing or descending
		alt = speech.MakeContactTransmission("[at|] {alt} for {alt}", currentAlt, targetAlt)
	} else {
		// Just report current altitude if we're level
		alt = speech.MakeContactTransmission("at {alt}", currentAlt)
	}
	earlyAlt := r.Bool()
	if earlyAlt {
		rt.Merge(alt)
	}

	if r.Bool() {
		// Heading only sometimes
		rt.Add(math.Compass(ac.Heading()) + "bound")
	}

	rt.Add("[looking for flight-following|request flight-following|request radar advisories|request advisories] to {airport}",
		ac.ArrivalAirport)

	if !earlyAlt {
		rt.Merge(alt)
	}

	rt.Type = speech.RadioTransmissionContact
	return rt
}
