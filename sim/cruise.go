// sim/cruise.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

// altitudeRange is the band of altitudes, in feet, a filed cruise altitude is
// drawn from. It is narrowed in turn by everything that has a say in it and
// never goes empty, so that there is always something to sample.
type altitudeRange struct{ low, high int }

// above raises the range's low end to a floor the flight has to clear. A floor
// over the top of the range takes it there and no further: an aircraft that
// can't reach a restriction flies as high as it can, not higher.
func (a altitudeRange) above(floor int) altitudeRange {
	return altitudeRange{max(a.low, min(floor, a.high)), a.high}
}

// narrowedTo intersects the range with b, or leaves it alone if the two don't
// meet. b is evidence of where the flight goes rather than a bound on it, so a
// band it cannot be reconciled with--the scraper caught a filing at 2,400 feet
// on a 570nm jet route--is discarded rather than obeyed.
func (a altitudeRange) narrowedTo(b altitudeRange) altitudeRange {
	if n := (altitudeRange{max(a.low, b.low), min(a.high, b.high)}); n.low <= n.high {
		return n
	}
	return a
}

// biasedTo slides b, keeping its width, until it lies within a, and clips what
// is left to a. A band the flight would otherwise never reach thereby moves to
// the nearest part of the range it can have instead of collapsing onto a's
// endpoint: a route that has to be flown at or above 24,000 by an aircraft
// usually flown at 16,000-24,000 files somewhere in 24,000-32,000.
func (a altitudeRange) biasedTo(b altitudeRange) altitudeRange {
	if d := a.low - b.low; d > 0 {
		b.low, b.high = b.low+d, b.high+d
	}
	if d := b.high - a.high; d > 0 {
		b.low, b.high = b.low-d, b.high-d
	}
	return altitudeRange{math.Clamp(b.low, a.low, a.high), math.Clamp(b.high, a.low, a.high)}
}

// sample picks a thousand from the range on the correct side of the
// hemispheric rule: odd thousands on a magnetic course under 180 degrees, even
// thousands on one at or over it. A range holding none of them--it has
// narrowed onto a single even thousand on an eastbound flight--gives the
// nearest thousand of the right parity above it, or the one below when that is
// over the aircraft's ceiling.
func (a altitudeRange) sample(r *rand.Rand, course math.MagneticHeading, ceiling int) int {
	odd := util.Select(course < 180, 1, 0)
	low, high := (a.low+999)/1000, a.high/1000
	if low%2 != odd {
		low++
	}
	if high%2 != odd {
		high--
	}
	if low > high {
		return 1000 * util.Select(low*1000 <= ceiling, low, high)
	}
	return 1000 * (low + 2*r.Intn((high-low)/2+1))
}

// maxCruiseDistance is longer than any flight, so that the last cruise band
// always matches.
const maxCruiseDistance = 1e6 // nm

// cruiseBand is the altitudes each class of aircraft is really flown at over
// trips no longer than maxDistance.
type cruiseBand struct {
	maxDistance            float32 // nm, inclusive
	jet, turboprop, piston altitudeRange
}

// cruiseBands are the median filed low and median filed high altitude in each
// distance bin of the scraped route database, taken over the routes only one
// class of aircraft was seen flying. The bins past 200nm for the classes that
// rarely fly that far are extrapolated; the aircraft's ceiling covers the ones
// that can't get there at all.
var cruiseBands = []cruiseBand{
	{50, altitudeRange{5000, 7000}, altitudeRange{4000, 5000}, altitudeRange{4000, 5000}},
	{100, altitudeRange{9000, 13000}, altitudeRange{6000, 8000}, altitudeRange{5000, 7000}},
	{200, altitudeRange{16000, 24000}, altitudeRange{12000, 14000}, altitudeRange{6000, 9000}},
	{300, altitudeRange{25000, 31000}, altitudeRange{19000, 22000}, altitudeRange{8000, 11000}},
	{500, altitudeRange{31000, 37000}, altitudeRange{20000, 25000}, altitudeRange{8000, 11000}},
	{maxCruiseDistance, altitudeRange{34000, 38000}, altitudeRange{20000, 25000}, altitudeRange{8000, 11000}},
}

// plausibleCruiseBand returns the altitudes trips like this one are really
// flown at: how far it is going and what the aircraft is.
func plausibleCruiseBand(depAirport, arrAirport av.ICAOAirportCode, perf av.AircraftPerformance) altitudeRange {
	// Without both airports there is no distance to go on, so take the flight
	// to be a long one.
	d := float32(maxCruiseDistance)
	if dep, ok := db.DB.Airports[depAirport]; ok {
		if arr, ok := db.DB.Airports[arrAirport]; ok {
			d = math.NMDistance2LL(dep.Location, arr.Location)
		}
	}

	band := cruiseBands[slices.IndexFunc(cruiseBands,
		func(b cruiseBand) bool { return d <= b.maxDistance })]

	switch perf.Engine.AircraftType {
	case "J":
		return band.jet
	case "T":
		return band.turboprop
	default:
		return band.piston
	}
}

// terrainFloor is the lowest altitude a flight between the two airports can
// cruise at: 2,000 feet above the higher of the two fields. Only 20 of the
// 4,957 jet routes in the scraped database were ever filed below it.
func terrainFloor(depAirport, arrAirport av.ICAOAirportCode) int {
	elevation := 0
	if ap, ok := db.DB.Airports[depAirport]; ok {
		elevation = max(elevation, ap.Elevation)
	}
	if ap, ok := db.DB.Airports[arrAirport]; ok {
		elevation = max(elevation, ap.Elevation)
	}
	return elevation + 2000
}

// cruiseCourse is the magnetic course the flight makes good, which decides
// which side of the hemispheric rule its altitude falls on.
func cruiseCourse(depAirport, arrAirport av.ICAOAirportCode, magneticVariation float32) math.MagneticHeading {
	dep, dok := db.DB.Airports[depAirport]
	arr, aok := db.DB.Airports[arrAirport]
	if !dok || !aok {
		return 0
	}
	return math.TrueToMagnetic(math.Heading2LL(dep.Location, arr.Location),
		magneticVariation)
}

// CruiseLimits is what a flight's particular route says about the altitude it
// files, over and above what the trip and the aircraft allow. The zero value
// says nothing.
type CruiseLimits struct {
	// Floor is the highest crossing restriction the route's procedures publish.
	Floor int
	// Low and High are the altitudes the route has really been filed at.
	Low, High int
}

// FiledCruiseAltitude returns the altitude the aircraft files. It narrows the
// range the flight may cruise in by each thing that has a say: what it can
// physically do, then what its route requires and is really flown at, and
// last--as a bias rather than a bound, since a route observed at 30,000
// shouldn't be dragged down because trips that long usually are--what trips
// like it are flown at.
func (ac *Aircraft) FiledCruiseAltitude(perf av.AircraftPerformance, limits CruiseLimits,
	magneticVariation float32, r *rand.Rand) int {
	ceiling := int(perf.Ceiling)
	if ac.FlightRules == av.FlightRulesVFR {
		// VFRs stay out of class A airspace, and they cruise 500' above
		// the thousand picked below.
		ceiling = min(ceiling, maxVFRAltitude) - 500
	}
	// What the aircraft can do bounds everything that follows: nothing below
	// narrows the range without also staying inside it.
	a := altitudeRange{min(terrainFloor(ac.DepartureAirport, ac.ArrivalAirport), ceiling), ceiling}
	if limits.Floor > 0 {
		a = a.above(limits.Floor) // the route's own crossing restrictions
	}
	if limits.Low > 0 {
		a = a.narrowedTo(altitudeRange{limits.Low, limits.High}) // where it is really flown
	}
	a = a.biasedTo(plausibleCruiseBand(ac.DepartureAirport, ac.ArrivalAirport, perf)) // what trips like it are flown at

	alt := a.sample(r, cruiseCourse(ac.DepartureAirport, ac.ArrivalAirport, magneticVariation),
		ceiling)
	if ac.FlightRules == av.FlightRulesVFR {
		alt += 500
	}
	return alt
}
