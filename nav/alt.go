// nav/alt.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

type RateQualifier int

const (
	RateNormal   RateQualifier = iota
	RateGood                   // faster than normal, not maximum
	RateExpedite               // maximum rate
)

type Altitude struct {
	Assigned       *float32 // controller-assigned altitude (not yet in autopilot)
	ActiveAssigned *float32 // assigned altitude currently used for vertical guidance
	ActivateAt     Time     // non-zero while Assigned is pending activation
	Cleared        *ClearedAltitude
	AfterSpeed     *AltitudeAfterSpeed
	Rate           RateQualifier
	RateThrough    *float32                // revert to RateNormal after passing this altitude; nil = all the way
	Restriction    *av.AltitudeRestriction // The restriction at the last waypoint passed.
	// Discretion is the altitude from which the climb or descent to
	// Assigned is at the pilot's discretion, if it is.
	Discretion *float32
}

// AltitudeAfterSpeed is an altitude assignment that waits on a speed change,
// as in "reduce speed to 180, then descend and maintain 6,000": once the
// aircraft reaches Speed it is assigned Altitude, to climb or descend at Rate
// or at the pilot's discretion from Discretion.
type AltitudeAfterSpeed struct {
	Altitude   float32
	Speed      av.Airspeed
	Rate       RateQualifier
	Discretion *float32
}

// ClearedAltitude is the altitude an aircraft flying its route's altitude
// restrictions is cleared to: the restrictions never take it above that
// altitude, and if IsFloor, never below it either. Descend via clearances and
// an arrival's initial clearance are floors; an approach clearance ends a
// floor.
type ClearedAltitude struct {
	Altitude float32
	IsFloor  bool
}

const MaximumRate = 100000

// vfrDescentRate is the rate, in feet per minute, at which a VFR pilot
// descends to enter the traffic pattern.
const vfrDescentRate = 500

// AssignAltitude assigns an altitude to climb or descend to and maintain.
// An aircraft cleared for an approach and not yet established on it
// maintains the altitude until it is. One already established is flying the
// approach's altitudes, so a new altitude cancels the approach clearance;
// the altitude it is already flying is only restated and changes nothing.
func (nav *Nav) AssignAltitude(alt float32, afterSpeed bool, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	defer nav.record("AssignAltitude", alt, afterSpeed, simTime, delayReduction)()
	return nav.assignAltitude(alt, afterSpeed, nav.EstablishedOnApproach(), nil, simTime, delayReduction)
}

// AssignAltitudeAtDiscretion assigns an altitude to climb or descend to at
// the pilot's discretion: "descend at pilot's discretion, maintain six
// thousand" (AIM 4-4-10c). If after is non-nil, the aircraft climbs or
// descends to it promptly, and from there at the pilot's discretion:
// "descend now and maintain flight level two four zero, pilot's discretion
// after reaching flight level two eight zero". afterSpeed is as for
// AssignAltitude.
func (nav *Nav) AssignAltitudeAtDiscretion(alt float32, after *float32, afterSpeed bool, simTime Time,
	delayReduction time.Duration) speech.CommandIntent {
	defer nav.record("AssignAltitudeAtDiscretion", alt, after, afterSpeed, simTime, delayReduction)()
	from := nav.FlightState.Altitude
	if after != nil {
		if (*after-from)*(*after-alt) >= 0 {
			return speech.MakeUnableIntent("unable. {alt} isn't on our way to {alt}", *after, alt)
		}
		from = *after
	}
	return nav.assignAltitude(alt, afterSpeed, nav.EstablishedOnApproach(), &from, simTime, delayReduction)
}

// AssignAltitudeBeforeClearance assigns an altitude given in the same
// transmission as an approach clearance, which the pilot takes as given
// before the clearance. It never cancels a clearance the aircraft already
// has, since the transmission clears it again.
func (nav *Nav) AssignAltitudeBeforeClearance(alt float32, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	defer nav.record("AssignAltitudeBeforeClearance", alt, simTime, delayReduction)()
	return nav.assignAltitude(alt, false, false, nil, simTime, delayReduction)
}

// assignAltitude assigns alt. established is set when the aircraft is
// established on an approach, where the altitude cancels the clearance
// unless it restates the one the aircraft is flying. discretion, if
// non-nil, is the altitude from which the change is at the pilot's
// discretion.
func (nav *Nav) assignAltitude(alt float32, afterSpeed, established bool, discretion *float32, simTime Time,
	delayReduction time.Duration) speech.CommandIntent {
	if alt > nav.Perf.Ceiling {
		return speech.MakeUnableIntent("unable. That altitude is above our ceiling.")
	}
	if established && nav.fliesAltitude(alt) {
		return speech.AltitudeIntent{Altitude: alt, Direction: nav.altitudeDirection(alt)}
	}
	if established {
		nav.cancelApproachClearance()
	}
	nav.clearFixAltitudes()
	intent, deferred := nav.prepareAltitudeAssignment(alt, afterSpeed)
	if !deferred {
		nav.enqueueAssignedAltitude(alt, simTime, delayReduction)
	}
	if discretion != nil && intent.Direction != speech.AltitudeMaintain {
		if deferred {
			nav.Altitude.AfterSpeed.Discretion = discretion
		} else {
			nav.Altitude.Discretion = discretion
		}
		intent.Discretion = true
		if *discretion != nav.FlightState.Altitude {
			intent.DiscretionAfter = discretion
		}
	}
	intent.CancelsApproach = established
	return intent
}

// fliesAltitude reports whether alt is the altitude the aircraft is already
// flying: it is level there, or it is finishing a controller's descent to
// it.
func (nav *Nav) fliesAltitude(alt float32) bool {
	fs := &nav.FlightState
	if c := nav.Altitude.Cleared; c != nil && !c.IsFloor && c.Altitude == alt && alt < fs.Altitude {
		return true
	}
	return math.Abs(fs.AltitudeRate) < 50 && math.Abs(fs.Altitude-alt) < 50
}

// prepareAltitudeAssignment returns the readback of an altitude assignment
// and settles how it interacts with an assigned speed: the altitude may
// wait on the speed change, in which case it is stored as such and true is
// returned, leaving the caller nothing to assign; or the speed change may
// wait on the altitude.
func (nav *Nav) prepareAltitudeAssignment(alt float32, afterSpeed bool) (speech.AltitudeIntent, bool) {
	direction := nav.altitudeDirection(alt)
	intent := speech.AltitudeIntent{
		Altitude:  alt,
		Direction: direction,
	}

	if sr := nav.Speed.Assigned; afterSpeed && sr != nil {
		if spd, exact := sr.ExactAirspeed(); exact && spd.IAS(nav.FlightState.Altitude) != nav.FlightState.IAS {
			nav.Altitude = Altitude{AfterSpeed: &AltitudeAfterSpeed{Altitude: alt, Speed: spd}}
			intent.AfterSpeed = &spd
			return intent, true
		}
	}

	// If there is an exact speed change in progress (more than 20 knots remaining or any Mach change),
	// defer the speed assignment until after the altitude change completes.
	if sr := nav.Speed.Assigned; sr != nil && direction != speech.AltitudeMaintain {
		if spd, exact := sr.ExactValue(); exact &&
			(sr.IsMach || math.Abs(spd-nav.FlightState.IAS) > 20) {
			nav.setIssuedSpeed(Speed{AfterAltitude: &SpeedAfterAltitude{Speed: *sr, Altitude: alt}, Until: nav.Speed.Until,
				AtAltitude: nav.Speed.AtAltitude})
		}
	}

	return intent, false
}

// altitudeDirection returns whether reaching alt from the present altitude
// is a climb, a descent, or neither.
func (nav *Nav) altitudeDirection(alt float32) speech.AltitudeDirection {
	switch {
	case alt > nav.FlightState.Altitude:
		return speech.AltitudeClimb
	case alt < nav.FlightState.Altitude:
		return speech.AltitudeDescend
	default:
		return speech.AltitudeMaintain
	}
}

// AssignAltitudeNow assigns an altitude that takes effect immediately, with
// none of the pilot's delay in following a controller's instruction.
func (nav *Nav) AssignAltitudeNow(alt float32, afterSpeed bool) speech.CommandIntent {
	defer nav.record("AssignAltitudeNow", alt, afterSpeed)()
	if alt > nav.Perf.Ceiling {
		return speech.MakeUnableIntent("unable. That altitude is above our ceiling.")
	}
	intent, deferred := nav.prepareAltitudeAssignment(alt, afterSpeed)
	if !deferred {
		nav.setAssignedAltitude(alt)
	}
	return intent
}

func (nav *Nav) setAssignedAltitude(alt float32) {
	nav.Altitude = Altitude{
		Assigned:       &alt,
		ActiveAssigned: &alt,
	}
}

func (nav *Nav) enqueueAssignedAltitude(alt float32, simTime Time, delayReduction time.Duration) {
	d := max(nav.drawDelay(nav.Delays.Altitude)-delayReduction, 0)
	nav.enqueueAltitude(alt, RateNormal, simTime.Add(d))
}

func (nav *Nav) enqueueAltitudeAfterSpeed(simTime Time) {
	a := nav.Altitude.AfterSpeed
	nav.enqueueAltitude(a.Altitude, a.Rate, simTime.Add(nav.drawDelay(nav.Delays.AltitudeAfterSpeed)))
	nav.Altitude.Discretion = a.Discretion
}

// enqueueAltitude assigns alt, to be flown at rate once the pilot reacts at
// activateAt. Until then the aircraft keeps flying its previous altitude:
// an earlier assignment, or its cleared altitude and the restrictions it
// was following.
func (nav *Nav) enqueueAltitude(alt float32, rate RateQualifier, activateAt Time) {
	nav.Altitude = Altitude{
		Assigned:       &alt,
		ActiveAssigned: nav.activeAssignedAltitude(),
		ActivateAt:     activateAt,
		Rate:           rate,
		Cleared:        nav.Altitude.Cleared,
		Restriction:    nav.Altitude.Restriction,
	}
}

func (nav *Nav) ExpediteDescent() speech.CommandIntent {
	defer nav.record("ExpediteDescent")()
	return nav.setRate(RateExpedite, nil, speech.AltitudeDescend)
}

func (nav *Nav) ExpediteClimb() speech.CommandIntent {
	defer nav.record("ExpediteClimb")()
	return nav.setRate(RateExpedite, nil, speech.AltitudeClimb)
}

func (nav *Nav) ExpediteDescentThrough(throughAlt float32) speech.CommandIntent {
	defer nav.record("ExpediteDescentThrough", throughAlt)()
	return nav.setRate(RateExpedite, &throughAlt, speech.AltitudeDescend)
}

func (nav *Nav) ExpediteClimbThrough(throughAlt float32) speech.CommandIntent {
	defer nav.record("ExpediteClimbThrough", throughAlt)()
	return nav.setRate(RateExpedite, &throughAlt, speech.AltitudeClimb)
}

func (nav *Nav) GoodRateDescent() speech.CommandIntent {
	defer nav.record("GoodRateDescent")()
	return nav.setRate(RateGood, nil, speech.AltitudeDescend)
}

func (nav *Nav) GoodRateClimb() speech.CommandIntent {
	defer nav.record("GoodRateClimb")()
	return nav.setRate(RateGood, nil, speech.AltitudeClimb)
}

func (nav *Nav) GoodRateThrough(throughAlt float32) speech.CommandIntent {
	defer nav.record("GoodRateThrough", throughAlt)()
	// Infer direction from current state
	dir := speech.AltitudeDescend
	if throughAlt > nav.FlightState.Altitude {
		dir = speech.AltitudeClimb
	}
	return nav.setRate(RateGood, &throughAlt, dir)
}

func (nav *Nav) setRate(rate RateQualifier, throughAlt *float32, direction speech.AltitudeDirection) speech.CommandIntent {
	alt, _, _ := nav.TargetAltitude()
	if nav.Altitude.Assigned != nil {
		alt = *nav.Altitude.Assigned
	}

	wrongDir := (direction == speech.AltitudeDescend && alt >= nav.FlightState.Altitude) ||
		(direction == speech.AltitudeClimb && alt <= nav.FlightState.Altitude)

	if wrongDir {
		if a := nav.Altitude.AfterSpeed; a != nil {
			a.Rate = rate
			a.Discretion = nil
			return speech.AltitudeIntent{
				Direction:  direction,
				Altitude:   a.Altitude,
				AfterSpeed: &a.Speed,
				Expedite:   rate == RateExpedite,
				GoodRate:   rate == RateGood,
			}
		}
		dir := "descending"
		if direction == speech.AltitudeClimb {
			dir = "climbing"
		}
		return speech.MakeUnableIntent("unable. We're not " + dir)
	}

	// The controller wants the climb or descent now, not when the pilot
	// chooses.
	nav.Altitude.Discretion = nil
	if nav.Altitude.Rate >= rate {
		return speech.AltitudeIntent{
			Direction:         direction,
			Altitude:          alt,
			AlreadyExpediting: true,
			GoodRate:          nav.Altitude.Rate == RateGood,
		}
	}

	nav.Altitude.Rate = rate
	nav.Altitude.RateThrough = throughAlt
	return speech.AltitudeIntent{
		Direction:   direction,
		Altitude:    alt,
		Expedite:    rate == RateExpedite,
		GoodRate:    rate == RateGood,
		RateThrough: throughAlt,
	}
}

// AltitudeOurDiscretion lifts the controller's limits on the altitude of a
// VFR aircraft: an assigned altitude or a ceiling below its cruise.
func (nav *Nav) AltitudeOurDiscretion() speech.CommandIntent {
	defer nav.record("AltitudeOurDiscretion")()
	if c := nav.Altitude.Cleared; nav.Altitude.Assigned == nil && (c == nil || c.Altitude >= nav.FinalAltitude) {
		return speech.MakeUnableIntent("unable. You never assigned us an altitude...")
	}

	nav.Altitude = Altitude{}
	if alt := nav.FinalAltitude; alt > nav.FlightState.Altitude {
		nav.Altitude.Cleared = &ClearedAltitude{Altitude: alt}
	}

	return speech.NavigationIntent{Type: speech.NavAltitudeDiscretion}
}

// MaintainVFR has a VFR aircraft maintain VFR, at alt if it is non-zero:
// exactly, or if atOrBelow, anywhere up to it. A ceiling is kept as the
// cleared altitude, so the pilot climbs no higher than it or their cruise
// altitude and descends to it if they are above it.
func (nav *Nav) MaintainVFR(alt float32, atOrBelow bool, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	defer nav.record("MaintainVFR", alt, atOrBelow, simTime, delayReduction)()
	if alt > nav.Perf.Ceiling {
		return speech.MakeUnableIntent("unable. That altitude is above our ceiling.")
	}
	switch {
	case alt == 0:
	case atOrBelow:
		nav.clearFixAltitudes()
		nav.Altitude = Altitude{Cleared: &ClearedAltitude{Altitude: alt}}
	default:
		nav.assignAltitude(alt, false, nav.EstablishedOnApproach(), nil, simTime, delayReduction)
	}
	return speech.VFRIntent{Altitude: alt, AtOrBelow: atOrBelow}
}

// climbToCruise sends the aircraft up to the given cruise altitude. A
// controller-issued altitude cancels the published altitude restrictions along
// the route, so if the aircraft has one (even one that is still waiting on a
// speed change), cruise is assigned the same way. Otherwise the aircraft is
// still climbing to a clearance limit and any remaining restrictions continue
// to apply.
func (nav *Nav) climbToCruise(alt float32) {
	if nav.Altitude.Assigned != nil || nav.Altitude.AfterSpeed != nil {
		nav.setAssignedAltitude(alt)
	} else {
		nav.Altitude = Altitude{Cleared: &ClearedAltitude{Altitude: alt}}
	}
}

// hasIssuedAltitude reports whether the aircraft has an altitude to fly
// besides its route's constraints: one assigned or cleared by a controller,
// a waypoint action, or its scenario, which it keeps flying when vectored off
// its route, or one it is already holding after an earlier vector.
// AfterSpeed counts: the altitude is assigned, just deferred until the speed
// change completes.
func (nav *Nav) hasIssuedAltitude() bool {
	if nav.Altitude.Assigned != nil || nav.Altitude.AfterSpeed != nil {
		return true
	}
	c := nav.Altitude.Cleared
	if c == nil {
		return false
	}
	// An approach may descend below a preserved clearance before the next
	// waypoint clears it. Only an unfinished descent still governs a vector.
	return !nav.Approach.Cleared || c.IsFloor || c.Altitude < nav.FlightState.Altitude
}

// clearAltitudeForApproach resets altitude state when an approach-cleared
// aircraft transitions to following approach restrictions. If the controller
// assigned a descent altitude that the aircraft hasn't yet reached, it is
// preserved as a Cleared altitude so the descent continues; the approach's
// restrictions may take the aircraft below it. An assignment the pilot has
// yet to act on is left for activatePendingAltitude to release once it
// takes effect.
func (nav *Nav) clearAltitudeForApproach() {
	if !nav.Altitude.ActivateAt.IsZero() {
		return
	}
	var cleared *ClearedAltitude
	if nav.Altitude.Assigned != nil && *nav.Altitude.Assigned < nav.FlightState.Altitude {
		cleared = &ClearedAltitude{Altitude: *nav.Altitude.Assigned}
	} else if c := nav.Altitude.Cleared; c != nil && c.Altitude < nav.FlightState.Altitude {
		cleared = &ClearedAltitude{Altitude: c.Altitude}
	}
	nav.Altitude = Altitude{Cleared: cleared}
}

func (nav *Nav) activatePendingAltitude(simTime Time) {
	if nav.Altitude.ActivateAt.IsZero() || simTime.Before(nav.Altitude.ActivateAt) {
		return
	}
	nav.Altitude.ActiveAssigned = nav.Altitude.Assigned
	nav.Altitude.ActivateAt = Time{}
	// The assignment replaces the clearance the aircraft flew while the
	// pilot reacted, as it does when it takes effect at once.
	nav.Altitude.Cleared = nil
	nav.Altitude.Restriction = nil
	// An altitude given with the clearance of an approach the aircraft is
	// established on gives way to the approach's altitudes, as one given
	// before it did when the aircraft became established.
	if nav.EstablishedOnApproach() {
		nav.clearAltitudeForApproach()
	}
}

// AssignedAltitude returns the aircraft's current altitude assignment, if
// any, regardless of whether the pilot has yet started following it.
func (nav *Nav) AssignedAltitude() (float32, bool) {
	if a := nav.Altitude.Assigned; a != nil {
		return *a, true
	}
	return 0, false
}

// activeAssignedAltitude returns the assigned altitude the aircraft is
// flying: while an assignment waits for the pilot to act on it, the earlier
// one it replaces, if any.
func (nav *Nav) activeAssignedAltitude() *float32 {
	if a := nav.Altitude.ActiveAssigned; a != nil || !nav.Altitude.ActivateAt.IsZero() {
		return a
	}
	return nav.Altitude.Assigned
}

// updateAltitude flies the aircraft toward targetAltitude for one second,
// no faster than targetRate, and applies what the altitudes it passes
// through mean for its instructions. deltaKts and slowingTo250 are what the
// speed update did this same second.
func (nav *Nav) updateAltitude(callsign string, targetAltitude, targetRate float32, geometricDescent bool,
	deltaKts float32, slowingTo250 bool, wxs wx.Sample, simTime Time) {
	fs := &nav.FlightState
	fs.PrevAltitude = fs.Altitude

	NavLog(callsign, simTime, NavLogAltitude, "target=%.0f current=%.0f rate=%.0f targetRate=%.0f rate_qual=%d slowingTo250=%v",
		targetAltitude, fs.Altitude, fs.AltitudeRate, targetRate, nav.Altitude.Rate, slowingTo250)

	if targetAltitude == fs.Altitude {
		nav.DescentRate = 0
		nav.holdAltitude()
		return
	}

	NavLog(callsign, simTime, NavLogAltitude, "atmosFactor=%.3f pressure=%.1f temp=%.1f",
		atmosClimbFactor(nav.Perf, wxs), wxs.Pressure(), wxs.Temperature().Celsius())

	next := fs.stepAltitude(nav.Perf, targetAltitude, targetRate, geometricDescent, deltaKts, nav.Altitude.Rate,
		nav.descendsOnGlidepath(), wxs)
	fs.Altitude = nav.crossAltitude(next, slowingTo250)
	nav.DescentRate = util.Select(targetAltitude < fs.Altitude, targetRate, 0)
}

// descending reports whether the aircraft is in a descent; see DescentRate.
func (nav *Nav) descending() bool {
	return nav.DescentRate > 0
}

// holdAltitude is what being level at the target altitude means: the climb
// off the runway is over, and a rate the pilot was told to climb or descend
// at has been flown, unless a new altitude is about to take effect and is to
// be flown at it.
func (nav *Nav) holdAltitude() {
	fs := &nav.FlightState
	if nav.IsAirborne() {
		fs.InitialDepartureClimb = false
	}
	fs.AltitudeRate = 0
	if nav.Altitude.ActivateAt.IsZero() {
		nav.Altitude.Rate = RateNormal
		nav.Altitude.RateThrough = nil
	}
}

// crossAltitude applies what passing through altitudes on the way from the
// present altitude to next means for the aircraft's instructions, and
// returns the altitude it reaches this second: next, or an altitude it has
// to stop at first.
func (nav *Nav) crossAltitude(next float32, slowingTo250 bool) float32 {
	cur := nav.FlightState.Altitude
	crosses := func(at float32) bool {
		return (cur > at && next <= at) || (cur < at && next >= at)
	}

	// "At alt, reduce speed": the speed is taken up once the altitude is
	// reached or passed.
	if a := nav.Speed.AfterAltitude; a != nil && (nav.Speed.Assigned == nil ||
		nav.Speed.Assigned.IAS(cur).Satisfied(nav.FlightState.IAS)) && crosses(a.Altitude) {
		sr := a.Speed
		nav.Speed.Assigned = &sr
		nav.Speed.AfterAltitude = nil
	}

	// A Mach number is only flown at the altitudes it may be assigned
	// at; below them, the aircraft returns to its usual speeds.
	if next < av.MachTransitionAltitude {
		if sr := nav.Speed.Assigned; sr != nil && sr.IsMach {
			nav.Speed.Assigned = nil
		}
		if sr := nav.Speed.Restriction; sr != nil && sr.IsMach {
			nav.Speed.Restriction = nil
		}
	}

	if cur >= 10000 && next < 10000 {
		// Descending through 10,000'
		if sr := nav.Speed.Assigned; sr != nil {
			// An assigned speed that 250 knots doesn't satisfy, like "at
			// or above 260", is canceled. One that it does, like "at or
			// below 280", stays and is flown at 250 or less below 10,000'
			// (governingSpeed). Either way, the aircraft levels off here
			// to slow down.
			if sr.Range[0] > 250 {
				nav.Speed.Assigned = nil
				next = 10000
			} else if nav.FlightState.IAS > 250 {
				next = 10000
			}
		}
		// A published speed over 250 knots is dropped, and the aircraft
		// levels off to slow down if it is flying it, which it is not when
		// a controller's speed instruction governs.
		if sr := nav.Speed.Restriction; sr != nil && sr.Speed().Value > 250 {
			nav.Speed.Restriction = nil
			if !nav.hasIssuedSpeed() {
				next = 10000
			}
		}

		if slowingTo250 {
			// Keep it at 10k until we're done slowing
			next = 10000
		}
	}

	if nav.Altitude.RateThrough != nil && crosses(*nav.Altitude.RateThrough) {
		nav.Altitude.Rate = RateNormal
		nav.Altitude.RateThrough = nil
	}

	return next
}

// TargetAltitude returns the target altitude, the rate to use (ft/min),
// and whether the descent is geometric (following a computed glidepath to a fix).
func (nav *Nav) TargetAltitude() (float32, float32, bool) {
	if nav.Airwork != nil {
		return nav.Airwork.TargetAltitude(nav.FlightState.Altitude), math.Abs(nav.FlightState.AltitudeRate), false
	}

	// Stay on the ground if we're still on the takeoff roll.
	rate := float32(MaximumRate)
	if nav.FlightState.InitialDepartureClimb && !nav.IsAirborne() {
		rate = 0 // still return the desired altitude, just no oomph to get there.
	}

	// Controller-assigned altitude overrides everything else
	if alt := nav.activeAssignedAltitude(); alt != nil {
		if d := nav.Altitude.Discretion; d != nil && nav.Altitude.ActivateAt.IsZero() {
			return nav.discretionTargetAltitude(*alt, *d, rate)
		}
		return *alt, rate, false
	}

	if nav.Approach.Cleared {
		return nav.approachTargetAltitude(rate)
	}
	if target, ok := nav.routeAltitudeTarget(); ok {
		return nav.routeTargetAltitude(target, rate)
	}
	return nav.untargetedAltitude(rate)
}

const (
	// discretionRate is the rate, in feet per minute, of a climb or
	// descent at the pilot's discretion with no descent path to plan to.
	discretionRate = 1000
	// discretionPathRange is how far, in nm, the arrival airport can be
	// for a descent at the pilot's discretion to be planned to it.
	discretionPathRange = 200
)

// discretionTargetAltitude returns what TargetAltitude does for an
// aircraft assigned alt, with the climb or descent from the altitude
// from on at the pilot's discretion. Until from, it climbs or descends
// as usual. A descent from there waits for the 3 degree path down to
// where the pilot plans it to end, and follows it; without one, and in a
// climb, the pilot goes at a reduced rate. At alt, it stays there.
func (nav *Nav) discretionTargetAltitude(alt, from, rate float32) (float32, float32, bool) {
	fs := &nav.FlightState
	climb := alt > from
	if (climb && fs.Altitude < from) || (!climb && fs.Altitude > from) {
		return from, rate, false
	}
	if climb {
		return alt, discretionRate, false
	}
	if fs.Altitude <= alt {
		return alt, rate, false
	}
	pathAlt, dist, ok := nav.discretionPath()
	if !ok {
		return alt, discretionRate, false
	}
	eta := dist / fs.GS * 3600
	if eta <= 0 {
		return alt, rate, false
	}
	needed := (fs.Altitude - pathAlt) / eta * 60
	pathRate := fs.GS * ftPerNMOnGlideslope / 60
	// Once started from the altitude it began at, the descent continues on
	// the path: the rate check would otherwise stop and restart it.
	if needed >= pathRate || (nav.descending() && fs.Altitude < from-50) {
		return max(alt, pathAlt), needed, true
	}
	return fs.Altitude, 0, false
}

// discretionPath returns where a descent at the pilot's discretion is
// planned to end, as an altitude and a distance ahead: the next altitude
// restriction on the route below the aircraft, or else the arrival
// airport if it is within discretionPathRange. ok is false if there is
// neither.
func (nav *Nav) discretionPath() (alt, dist float32, ok bool) {
	fs := &nav.FlightState
	if target, ok := nav.routeAltitudeTarget(); ok && target.altitude < fs.Altitude {
		if d, ok := nav.routeDistanceToFix(target.fix); ok {
			return target.altitude, d, true
		}
	}
	d, ok := nav.routeDistanceToFix(fs.ArrivalAirport.Fix)
	if !ok {
		d = math.NMDistance2LL(fs.Position, fs.ArrivalAirport.Location)
	}
	if d > discretionPathRange || fs.ArrivalAirportElevation >= fs.Altitude {
		return 0, 0, false
	}
	return fs.ArrivalAirportElevation, d, true
}

// routeTargetAltitude returns what TargetAltitude does for an aircraft
// flying its route's restrictions toward target.
func (nav *Nav) routeTargetAltitude(target altitudeTarget, rate float32) (float32, float32, bool) {
	alt := nav.limitAltitude(target.altitude)
	if target.level && alt == nav.FlightState.Altitude {
		return alt, 0, false
	}
	if nav.FlightState.Altitude < target.altitude ||
		(alt > target.altitude && alt >= nav.FlightState.Altitude) {
		// Climbing, which starts immediately, or held at or climbing
		// back to a floor above the restriction.
		return alt, rate, false
	}

	// Descending: compute geometric descent rate. The profile is
	// flown to the restriction; a cleared altitude above it only
	// stops the descent early.
	dist, ok := nav.routeDistanceToFix(target.fix)
	eta := dist / nav.FlightState.GS * 3600
	if ok && eta > 0 {
		geometricRate := (nav.FlightState.Altitude - target.altitude) / eta * 60

		altDiff := nav.FlightState.Altitude - target.altitude
		descent := nav.Perf.Rate.Descent
		// Staying on a path once started avoids an oscillation between
		// "start the descent" and "not yet" that ends with a descent too
		// late to meet the restriction. A descent the controller gave is
		// finished first.
		startDescent := geometricRate > descent/2 || (nav.descending() && !nav.descendingToClearedAltitude())

		switch {
		case nav.descendsOnGlidepath():
			return alt, geometricRate, true // exact glideslope
		case nav.Waypoints[0].VFRPhase == av.VFRPhaseDownwind:
			if nav.PassedWaypoint.VFRPhase == av.VFRPhaseDownwind {
				// A VFR aircraft on downwind descends steadily to
				// the pattern's altitudes, starting abeam the
				// threshold.
				return alt, geometricRate, true
			}
			// On its way into the pattern, it descends at a normal
			// VFR rate, starting in time to level off half a minute
			// before the entry, and keeps on once it has started. A
			// descent already under way at half that rate or more
			// carries on into it; a slower one toward some other
			// altitude doesn't start it early.
			if altDiff/vfrDescentRate*60 >= eta-30 || nav.DescentRate >= vfrDescentRate/2 {
				return alt, max(geometricRate, vfrDescentRate), true
			}
		case startDescent:
			// Dynamic safety factor: accounts for ramp-up deficit where
			// updateAltitude takes ~13 ticks to reach full rate, causing
			// ~descent/9 ft of lost altitude change. Scale the factor
			// inversely with descent size so small descents get more margin.
			rampUpSec := float32(1) / rateMaxDeltaPercent
			rampUpDeficit := descent * rampUpSec / (2 * 60)
			safetyFactor := min(float32(1)+rampUpDeficit/max(altDiff, 100), 1.5)
			return alt, min(geometricRate*safetyFactor, descent), true
		}
	}

	// Not time yet. A descent the controller gave, kept as a cleared
	// altitude that is not a floor, is finished before a restriction
	// carried from the fix behind, which would hold the aircraft where it
	// is. A floor, as on a descend via, keeps the restriction first.
	c := nav.Altitude.Cleared
	controllerDescent := c != nil && !c.IsFloor && c.Altitude < nav.FlightState.Altitude
	if ar := nav.Altitude.Restriction; ar != nil && !controllerDescent {
		// The restriction carried forward from the fix behind us may
		// be lower than what the route ahead requires (SID
		// restrictions step up); it doesn't supersede the target.
		// Nor does it ever take the aircraft back up: at the tail of
		// a descent it would otherwise climb back toward the fix it
		// has already passed.
		held := min(max(ar.TargetAltitude(nav.FlightState.Altitude), target.altitude), nav.FlightState.Altitude)
		return nav.limitAltitude(held), MaximumRate, false
	}
	if c != nil && c.Altitude < nav.FlightState.Altitude {
		return c.Altitude, MaximumRate, false
	}
	return nav.FlightState.Altitude, 0, false
}

// approachTargetAltitude returns what TargetAltitude does for an aircraft
// cleared for an approach that has no assigned altitude to hold. It
// descends in a straight line once approachAltitudeTarget calls for it.
// Until then it finishes a descent the controller gave it, but not below
// the approach's minimums, or else a restriction it missed at the fix
// behind it.
func (nav *Nav) approachTargetAltitude(rate float32) (float32, float32, bool) {
	fs := &nav.FlightState
	if nav.clearedForVisualOnHeading() {
		alt, r, geometric := nav.visualDescentFromHeading()
		if c := nav.Altitude.Cleared; !geometric && c != nil && c.Altitude < fs.Altitude {
			// Until the visual's path is below it, a controller's
			// descent is finished, but not below the 3 nm final.
			return min(max(c.Altitude, fs.ArrivalAirportElevation+900), fs.Altitude), MaximumRate, false
		}
		return alt, r, geometric
	}
	target, ok := nav.approachAltitudeTarget()
	if !ok {
		return nav.untargetedAltitude(rate)
	}

	if target.level {
		return fs.Altitude, 0, false
	}
	if target.descend {
		dist, ok := nav.routeDistanceToFix(target.fix)
		if eta := dist / fs.GS * 3600; ok && eta > 0 {
			return target.altitude, (fs.Altitude - target.altitude) / eta * 60, true
		}
	}
	if c := nav.Altitude.Cleared; c != nil && c.Altitude < fs.Altitude {
		return min(max(c.Altitude, target.minimum), fs.Altitude), MaximumRate, false
	}
	if ar := nav.Altitude.Restriction; ar != nil {
		return min(max(ar.TargetAltitude(fs.Altitude), target.altitude, target.minimum), fs.Altitude), MaximumRate, false
	}
	return fs.Altitude, 0, false
}

// untargetedAltitude returns what TargetAltitude does for an aircraft with
// no restriction ahead to fly toward: it goes to its cleared altitude or
// the restriction carried from the fix behind it, or else stays where it is.
func (nav *Nav) untargetedAltitude(rate float32) (float32, float32, bool) {
	if c := nav.Altitude.Cleared; c != nil {
		return min(c.Altitude, nav.FinalAltitude), rate, false
	}
	if ar := nav.Altitude.Restriction; ar != nil {
		return ar.TargetAltitude(nav.FlightState.Altitude), rate, false
	}
	return nav.FlightState.Altitude, 0, false
}

// limitAltitude bounds a restriction's target altitude by the cleared
// altitude: the aircraft never climbs above it, and if it is a floor, never
// descends below it. This is how "except maintain" stops a climb via or
// descend via short of the procedure's restrictions.
func (nav *Nav) limitAltitude(alt float32) float32 {
	c := nav.Altitude.Cleared
	switch {
	case c == nil:
		return alt
	case alt > nav.FlightState.Altitude:
		return min(alt, c.Altitude)
	case c.IsFloor:
		return max(alt, c.Altitude)
	default:
		return alt
	}
}

// descendsOnGlidepath reports whether the aircraft descends on the exact
// geometric path to its next altitude restriction, changing its rate at
// once rather than easing in and out: following a cleared approach's
// descent, past the FAF, cleared for a visual approach, or on a VFR
// landing's base, final, or straight-in legs.
func (nav *Nav) descendsOnGlidepath() bool {
	if nav.Approach.PassedFAF || nav.clearedForVisualApproach() ||
		(nav.Approach.Cleared && nav.activeAssignedAltitude() == nil) {
		return true
	}
	if len(nav.Waypoints) == 0 {
		return false
	}
	switch nav.Waypoints[0].VFRPhase {
	case av.VFRPhaseBase, av.VFRPhaseFinal, av.VFRPhaseStraightIn:
		return true
	default:
		return false
	}
}
