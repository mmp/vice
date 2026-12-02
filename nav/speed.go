// nav/speed.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/wx"
)

type Speed struct {
	Assigned                 *av.SpeedRestriction // controller-assigned (exact or range)
	AfterAltitude            *SpeedAfterAltitude
	MaintainSlowestPractical bool
	MaintainMaximumForward   bool
	Restriction              *av.SpeedRestriction // Carried after passing a waypoint
	Until                    *speech.SpeedUntil   // where the assigned speed ends, if the controller said
	AtAltitude               *SpeedAtAltitude
}

// SpeedAfterAltitude is a speed assignment that waits on an altitude change,
// as in "descend and maintain 6,000, then reduce speed to 180": once the
// aircraft reaches Altitude it is assigned Speed.
type SpeedAfterAltitude struct {
	Speed    av.SpeedRestriction
	Altitude float32
}

// TAS returns the aircraft's true airspeed in knots.
func (nav *Nav) TAS(temp av.Temperature) float32 {
	return nav.FlightState.TAS(temp)
}

func (nav *Nav) Mach() float32 {
	return av.IASToMach(nav.FlightState.IAS, nav.FlightState.Altitude)
}

// vmoCrossoverAltitude is a typical altitude at which a jet's maximum
// operating speed (V_MO) and its maximum Mach number give the same
// indicated airspeed. The performance database doesn't provide V_MO, so it
// is approximated as the maximum Mach number's IAS there.
const vmoCrossoverAltitude = 28000

// maxIAS returns the fastest indicated airspeed the aircraft can fly at
// its current altitude.
func (nav *Nav) maxIAS(temp av.Temperature) float32 {
	alt := nav.FlightState.Altitude
	ias := av.TASToIAS(nav.Perf.Speed.MaxTAS, alt, temp)
	if mach := nav.Perf.Speed.MaxMach; mach != 0 {
		if nav.Perf.Engine.AircraftType == "J" {
			alt = max(alt, vmoCrossoverAltitude)
		}
		ias = min(ias, av.MachToIAS(mach, alt))
	}
	return ias
}

// machTransition returns whether the aircraft's speed may be assigned as
// a Mach number: 7110.65 5-7-2 allows it for turbojets at or above FL240.
func (nav *Nav) machTransition() bool {
	return nav.Perf.Engine.AircraftType == "J" && nav.FlightState.Altitude >= av.MachTransitionAltitude
}

// checkAssignedSpeed returns an unable intent and false if the aircraft
// can't fly any speed that sr allows. The speed in sr nearest the present
// one is the one checked, so a range the aircraft can fly part of passes.
func (nav *Nav) checkAssignedSpeed(sr *av.SpeedRestriction, temp av.Temperature) (speech.CommandIntent, bool) {
	if sr.IsMach {
		mach := sr.Target(nav.Mach())
		// Round the limits to hundredths, with slack for the round trip
		// through IAS when the maximum Mach number is what limits maxIAS.
		alt := nav.FlightState.Altitude
		minMach := math.Ceil(100*av.IASToMach(nav.Perf.Speed.Landing, alt)-0.01) / 100
		maxMach := math.Floor(100*av.IASToMach(nav.maxIAS(temp), alt)+0.01) / 100

		if mach < minMach {
			return speech.MakeUnableIntent("unable. Our minimum mach is {mach}", minMach), false
		} else if mach > maxMach {
			return speech.MakeUnableIntent("unable. Our maximum mach is {mach}", maxMach), false
		} else if !nav.machTransition() {
			return speech.MakeUnableIntent("unable. we haven't reached mach transition altitude"), false
		}
		return nil, true
	}

	ias := sr.Target(nav.FlightState.IAS)
	maxIAS := 10 * math.Floor(nav.maxIAS(temp)/10)
	if ias < nav.Perf.Speed.Landing {
		return speech.MakeUnableIntent("unable. Our minimum speed is {spd}", nav.Perf.Speed.Landing), false
	} else if ias > maxIAS {
		return speech.MakeUnableIntent("unable. Our maximum speed is {spd}", maxIAS), false
	}
	return nil, true
}

// rangeSpeedIntent returns the readback for an at or above or an at or
// below speed restriction; a band is read back as its ceiling.
func rangeSpeedIntent(sr *av.SpeedRestriction) speech.SpeedIntent {
	spd := sr.Speed()
	if sr.Range[1] == av.MaxRestrictionSpeed {
		return speech.SpeedIntent{Speed: spd, Type: speech.SpeedAtOrAbove}
	}
	spd.Value = sr.Range[1]
	return speech.SpeedIntent{Speed: spd, Type: speech.SpeedAtOrBelow}
}

// speedChangeType returns whether reaching spd is a reduction or an
// increase from the current speed.
func (nav *Nav) speedChangeType(spd av.Airspeed) speech.SpeedType {
	if ias := spd.IAS(nav.FlightState.Altitude); ias < nav.FlightState.IAS {
		return speech.SpeedReduce
	} else if ias > nav.FlightState.IAS {
		return speech.SpeedIncrease
	}
	return speech.SpeedAssign
}

// AssignSpeed assigns a speed in knots or a Mach number; nil cancels
// speed restrictions.
func (nav *Nav) AssignSpeed(sr *av.SpeedRestriction, afterAltitude bool, temp av.Temperature) speech.CommandIntent {
	defer nav.record("AssignSpeed", sr, afterAltitude, temp)()
	if sr == nil {
		nav.clearAfterFixSpeeds()
		nav.Speed = Speed{}
		return speech.SpeedIntent{Type: speech.SpeedCancel}
	}

	if intent, ok := nav.checkAssignedSpeed(sr, temp); !ok {
		return intent
	}
	nav.clearAfterFixSpeeds()

	spd := sr.Speed()
	_, exact := sr.ExactValue()
	if nav.Approach.Cleared && exact {
		nav.setIssuedSpeed(Speed{Assigned: sr})
		return speech.SpeedIntent{Speed: spd, Type: speech.SpeedUntilFinal, UntilFinalDirection: nav.speedChangeType(spd)}
	} else if afterAltitude && nav.Altitude.Assigned != nil &&
		*nav.Altitude.Assigned != nav.FlightState.Altitude {
		alt := *nav.Altitude.Assigned
		nav.setIssuedSpeed(Speed{AfterAltitude: &SpeedAfterAltitude{Speed: *sr, Altitude: alt}})
		intent := speech.SpeedIntent{Speed: spd, Type: speech.SpeedAssign}
		if !exact {
			intent = rangeSpeedIntent(sr)
		}
		intent.AfterAltitude = &alt
		return intent
	} else if !exact {
		nav.setIssuedSpeed(Speed{Assigned: sr})
		return rangeSpeedIntent(sr)
	}

	// If there's an active altitude change and the speed change is significant (>20kt), defer
	// the altitude until after the speed change completes.
	if nav.Altitude.Assigned != nil && *nav.Altitude.Assigned != nav.FlightState.Altitude &&
		math.Abs(spd.IAS(nav.FlightState.Altitude)-nav.FlightState.IAS) > 20 {
		alt := *nav.Altitude.Assigned
		nav.Altitude = Altitude{AfterSpeed: &AltitudeAfterSpeed{Altitude: alt, Speed: spd, Rate: nav.Altitude.Rate,
			Discretion: nav.Altitude.Discretion}}
	}
	nav.setIssuedSpeed(Speed{Assigned: sr})
	return speech.SpeedIntent{Speed: spd, Type: nav.speedChangeType(spd)}
}

// AssignSpeedChange assigns a speed delta knots faster than the present
// one, or slower if delta is negative: "reduce speed twenty knots". The
// change is from the assigned speed if there is one in knots, and
// otherwise from the present speed rounded to 10 knots.
func (nav *Nav) AssignSpeedChange(delta int, afterAltitude bool, temp av.Temperature) speech.CommandIntent {
	defer nav.record("AssignSpeedChange", delta, afterAltitude, temp)()
	base := roundedIAS(nav.FlightState.IAS)
	if sr := nav.Speed.Assigned; sr != nil && !sr.IsMach {
		if spd, exact := sr.ExactValue(); exact {
			base = spd
		}
	}
	sr := av.MakeAtAirspeedRestriction(av.MakeIAS(base + float32(delta)))
	return nav.AssignSpeed(&sr, afterAltitude, temp)
}

// roundedIAS returns ias rounded to the nearest 10 knots.
func roundedIAS(ias float32) float32 {
	return float32(int((ias+5)/10) * 10)
}

// ResumePublishedSpeed ends the controller's speed instructions so that
// the published speeds of the route govern again, starting with the one
// the aircraft carries from the last fix that had one.
func (nav *Nav) ResumePublishedSpeed() speech.CommandIntent {
	defer nav.record("ResumePublishedSpeed")()
	nav.clearAfterFixSpeeds()
	nav.endIssuedSpeed()
	return speech.SpeedIntent{Type: speech.SpeedResumePublished}
}

// setIssuedSpeed makes s the controller's speed instruction, replacing
// any earlier one. The published speed carried from the last fix stays,
// so that it applies again once the instruction ends.
func (nav *Nav) setIssuedSpeed(s Speed) {
	s.Restriction = nav.Speed.Restriction
	nav.Speed = s
}

// endIssuedSpeed ends the controller's speed instruction.
func (nav *Nav) endIssuedSpeed() {
	nav.setIssuedSpeed(Speed{})
}

func (nav *Nav) AssignSpeedUntil(sr *av.SpeedRestriction, until *speech.SpeedUntil, temp av.Temperature) speech.CommandIntent {
	defer nav.record("AssignSpeedUntil", sr, until, temp)()
	if until.Fix != "" && !nav.knowsFix(until.Fix) {
		return speech.MakeUnableIntent("unable. {fix} isn't a valid fix", until.Fix)
	}
	if until.FAF && nav.Approach.Assigned == nil {
		return speech.MakeUnableIntent("unable. We haven't been told to expect an approach")
	}
	if until.FAF && nav.Approach.PassedFAF {
		return speech.MakeUnableIntent("unable. We're past the final approach fix")
	}

	if intent, ok := nav.checkAssignedSpeed(sr, temp); !ok {
		return intent
	}
	nav.clearAfterFixSpeeds()

	nav.setIssuedSpeed(Speed{Assigned: sr, Until: until})
	if _, exact := sr.ExactValue(); !exact {
		intent := rangeSpeedIntent(sr)
		intent.Until = until
		return intent
	}
	return speech.SpeedIntent{Speed: sr.Speed(), Type: speech.SpeedUntilFinal, Until: until}
}

func (nav *Nav) MaintainSlowestPractical() speech.CommandIntent {
	defer nav.record("MaintainSlowestPractical")()
	nav.clearAfterFixSpeeds()
	nav.setIssuedSpeed(Speed{MaintainSlowestPractical: true})
	return speech.SpeedIntent{Type: speech.SpeedSlowestPractical}
}

func (nav *Nav) MaintainMaximumForward() speech.CommandIntent {
	defer nav.record("MaintainMaximumForward")()
	nav.clearAfterFixSpeeds()
	nav.setIssuedSpeed(Speed{MaintainMaximumForward: true})
	return speech.SpeedIntent{Type: speech.SpeedMaximumForward}
}

func (nav *Nav) MaintainPresentSpeed() speech.CommandIntent {
	defer nav.record("MaintainPresentSpeed")()
	nav.clearAfterFixSpeeds()
	// Capture current indicated airspeed and assign it, rounded to nearest 10
	spd := av.MakeIAS(roundedIAS(nav.FlightState.IAS))
	sr := av.MakeAtAirspeedRestriction(spd)
	nav.setIssuedSpeed(Speed{Assigned: &sr})
	return speech.SpeedIntent{Speed: spd, Type: speech.SpeedPresentSpeed}
}

// hasIssuedSpeed reports whether a controller speed instruction, rather than
// the route's restrictions, governs the aircraft's speed.
func (nav *Nav) hasIssuedSpeed() bool {
	s := nav.Speed
	return s.Assigned != nil || s.AfterAltitude != nil || s.MaintainSlowestPractical || s.MaintainMaximumForward
}

// updateAirspeed flies the aircraft toward the speed its instructions call
// for, for one second, and applies what reaching a speed means for them. It
// returns the change in knots and whether the aircraft is slowing to 250
// knots to descend through 10,000 feet. targetAltitude and geometricDescent
// are what the altitude is doing this same second.
func (nav *Nav) updateAirspeed(callsign string, targetAltitude float32, geometricDescent bool, rules av.FlightRules,
	wxs wx.Sample, arrivalMETAR *wx.METAR, simTime Time, underBravo bool) (deltaKts float32, slowingTo250 bool) {
	fs := &nav.FlightState
	target := nav.selectTargetSpeed(targetAltitude, rules, wxs, arrivalMETAR, underBravo)
	if target.initialClimbOver {
		fs.InitialDepartureClimb = false
	}

	// An aircraft descending to below 10,000 feet at more than 250 knots
	// has to be at 250 or less to descend through it and is held there
	// until it has slowed, even if it is expediting its descent, which
	// otherwise holds its speed.
	slowingTo250 = target.ias <= 250 && fs.Altitude >= 10000 && targetAltitude < 10000 && fs.IAS > 250
	expediting := nav.Altitude.Rate == RateExpedite && !slowingTo250

	NavLog(callsign, simTime, NavLogSpeed, "target=%.0f current=%.0f rate=%.1f", target.ias, fs.IAS, target.rate)

	next := fs.stepIAS(nav.Perf, target.ias, target.rate, targetAltitude, geometricDescent, expediting)
	if next == fs.IAS {
		return 0, slowingTo250
	}
	nav.crossSpeed(next, simTime)
	deltaKts = next - fs.IAS
	fs.IAS = next
	return deltaKts, slowingTo250
}

// crossSpeed applies what reaching a speed on the way from the present
// speed to next means for the aircraft's instructions: an altitude
// assignment waiting on the speed change is taken up.
func (nav *Nav) crossSpeed(next float32, simTime Time) {
	if nav.Altitude.AfterSpeed == nil ||
		(nav.Altitude.Assigned != nil && *nav.Altitude.Assigned != nav.FlightState.Altitude) {
		return
	}
	cur := nav.FlightState.IAS
	at := nav.Altitude.AfterSpeed.Speed.IAS(nav.FlightState.Altitude)
	if (cur > at && next <= at) || (cur < at && next >= at) {
		nav.enqueueAltitudeAfterSpeed(simTime)
	}
}

// cancelSpeedOnFinal drops the aircraft's speed assignments and
// restrictions on the final of a cleared approach, where it flies its
// approach speed: at the mile final or DME distance that the controller
// gave the speed until, and otherwise 5 miles from the end of the
// approach.
func (nav *Nav) cancelSpeedOnFinal() {
	fd, ok := nav.approachDistanceRemaining()
	if !ok {
		return
	}
	end := float32(5)
	if u := nav.Speed.Until; u != nil && (u.MileFinal > 0 || u.DME > 0) {
		end = float32(max(u.MileFinal, u.DME))
	}
	if fd < end {
		nav.Speed = Speed{}
	}
}

// endSpeedAtFix ends an assigned speed that the controller gave until wp,
// by name or as the final approach fix.
func (nav *Nav) endSpeedAtFix(wp av.Waypoint) {
	if u := nav.Speed.Until; u != nil && ((u.Fix != "" && u.Fix == wp.Fix) || (u.FAF && wp.FAF())) {
		nav.endIssuedSpeed()
	}
}

// speedTarget is the speed guidance asks for: the IAS to fly and the rate
// in knots per minute to reach it at. initialClimbOver reports that a
// departure has climbed out of the altitudes its initial climb's speed
// schedule covers.
type speedTarget struct {
	ias, rate        float32
	initialClimbOver bool
}

// TargetSpeed returns the IAS the aircraft is currently trying to fly,
// within its capabilities, and the rate at which it should get there.
// underBravo reports whether it is under a Class B shelf, where a VFR
// aircraft holds 200 knots or less.
func (nav *Nav) TargetSpeed(targetAltitude float32, rules av.FlightRules, wxs wx.Sample, arrivalMETAR *wx.METAR,
	underBravo bool) (float32, float32) {
	t := nav.selectTargetSpeed(targetAltitude, rules, wxs, arrivalMETAR, underBravo)
	return t.ias, t.rate
}

func (nav *Nav) selectTargetSpeed(targetAltitude float32, rules av.FlightRules, wxs wx.Sample, arrivalMETAR *wx.METAR,
	underBravo bool) speedTarget {
	t := nav.governingSpeed(targetAltitude, rules, wxs, arrivalMETAR, underBravo)

	// A speed assignment deferred until an altitude is reached ("descend
	// and maintain 6,000, then reduce speed to 180") is flown by holding
	// the current speed until level off. Anything that slows the aircraft
	// still applies, but it must not accelerate in the meantime.
	if nav.Speed.AfterAltitude != nil {
		t.ias = min(t.ias, nav.FlightState.IAS)
	}

	// A propeller aircraft climbs at a speed between V2 and its cruise
	// speed. The initial departure climb has its own speed schedule.
	fs := &nav.FlightState
	if !fs.InitialDepartureClimb && targetAltitude > fs.Altitude && nav.Perf.Engine.AircraftType == "P" {
		t.ias = min(t.ias, (v2(nav.Perf)+fs.cruiseIAS(nav.Perf, wxs.Temperature()))/2)
	}

	// Stay within the aircraft's capabilities
	t.ias = math.Clamp(t.ias, nav.Perf.MinimumSpeed(), nav.maxIAS(wxs.Temperature()))

	return t
}

// speedLimitedTo250 reports whether the 250 knot limit below 10,000 feet
// (14 CFR 91.117(a)) applies: the aircraft is below 10,000 feet, or at
// 10,000 feet and about to descend below.
func (nav *Nav) speedLimitedTo250(targetAltitude float32) bool {
	alt := nav.FlightState.Altitude
	return alt < 10000 || (alt <= 10000 && targetAltitude < 10000)
}

// governingSpeed returns the speed of whatever governs the aircraft's
// speed, in order of priority: a controller's speed instruction, a hold it
// is about to enter, a departure's initial climb, an upcoming or carried
// restriction, the 250 knot limit below 10,000 feet, the approach speed on
// final, or else the speed it flies at its altitude.
func (nav *Nav) governingSpeed(targetAltitude float32, rules av.FlightRules, wxs wx.Sample, arrivalMETAR *wx.METAR,
	underBravo bool) speedTarget {
	temp := wxs.Temperature()

	maxAccel := nav.Perf.Rate.Accelerate * 30 // per minute

	// Controller assignments: these override anything else.
	if nav.Speed.MaintainSlowestPractical {
		return speedTarget{ias: nav.Perf.Speed.Landing + 5, rate: MaximumRate}
	}
	if nav.Speed.MaintainMaximumForward {
		if nav.Approach.Cleared {
			// (We expect this to usually be the case.) Ad-hoc speed based
			// on V2, also assuming some flaps are out, so we don't just
			// want to return 250 knots here...
			return speedTarget{ias: min(v2(nav.Perf)*1.6, min(250, nav.FlightState.cruiseIAS(nav.Perf, temp))), rate: MaximumRate}
		}
		ias, rate := nav.targetAltitudeIAS(temp)
		return speedTarget{ias: ias, rate: rate}
	}
	if sr := nav.Speed.Assigned; sr != nil {
		ias := sr.IAS(nav.FlightState.Altitude)
		// Hold the current speed if it's within an assigned range.
		target := ias.Target(nav.FlightState.IAS)
		// An "or greater" speed lets a pilot adjusting their own speed for
		// the approach keep it moving, but they slow in time to be
		// stabilized at their approach speed. They don't go below the
		// floor while the assignment lasts.
		if ias.Range[1] == av.MaxRestrictionSpeed && nav.Approach.pilotAdjustsSpeed() {
			if fd, ok := nav.approachDistanceRemaining(); ok {
				target = max(min(target, nav.stabilizingSpeed(fd, nav.approachSpeed(wxs, arrivalMETAR))), ias.Range[0])
			}
		}
		// The 250 knot limit below 10,000 feet applies to an assignment
		// that allows 250 knots (AIM 4-4-12). An aircraft at 10,000 feet
		// slows before it descends below.
		if ias.Range[0] <= 250 && nav.speedLimitedTo250(targetAltitude) {
			target = min(target, 250)
		}
		return speedTarget{ias: target, rate: MaximumRate}
	}

	if hold := nav.Heading.Hold; hold != nil && nav.ETA(hold.FixLocation) < 180 /* slow 3 minutes out */ {
		// The holding speed is a maximum; slower aircraft hold at their usual speed.
		naturalIAS, _ := nav.targetAltitudeIAS(temp)
		return speedTarget{ias: min(hold.Hold.Speed(nav.FlightState.Altitude), naturalIAS), rate: MaximumRate}
	}

	// Manage the speed profile in the initial climb
	if nav.FlightState.InitialDepartureClimb {
		agl := nav.FlightState.Altitude - nav.FlightState.DepartureAirportElevation
		isJet := nav.Perf.Engine.AircraftType == "J"

		over := (isJet && agl >= 5000) || (!isJet && agl >= 1500)

		var targetSpeed float32
		if isJet {
			if agl < 1500 {
				targetSpeed = 180
			} else {
				targetSpeed = 210
			}
		} else { // prop/turboprop
			if agl < 500 {
				targetSpeed = 1.1 * v2(nav.Perf)
			} else if agl < 1000 {
				targetSpeed = 1.2 * v2(nav.Perf)
			} else {
				targetSpeed = 1.3 * v2(nav.Perf)
			}
		}

		// Make sure we're not trying to go faster than we're able to
		targetSpeed = min(targetSpeed, nav.FlightState.cruiseIAS(nav.Perf, temp))

		// And don't accelerate past any upcoming speed restrictions
		if nav.Speed.Restriction != nil {
			targetSpeed = nav.restrictedSpeed(nav.Speed.Restriction, targetSpeed)
		}
		if _, sr, ok := nav.getUpcomingSpeedRestrictionWaypoint(); nav.Heading.Assigned == nil && ok {
			targetSpeed = nav.restrictedSpeed(sr, targetSpeed)
		}

		// However, don't let anything prevent us from taking off!
		targetSpeed = max(targetSpeed, v2(nav.Perf))

		return speedTarget{ias: targetSpeed, rate: 0.8 * maxAccel, initialClimbOver: over}
	}

	pendingDecel := false
	if wp, sr, ok := nav.getUpcomingSpeedRestrictionWaypoint(); nav.Heading.Assigned == nil && ok {
		naturalIAS, _ := nav.targetAltitudeIAS(temp)
		speed := nav.restrictedSpeed(sr, naturalIAS)
		// Below 10,000 feet, a speed above 250 knots is flown only where a
		// controller's crossing restriction requires it, as for an
		// assigned speed. A charted one is not.
		if nav.speedLimitedTo250(targetAltitude) && !(nav.controllerSpeedAt(wp) && sr.Range[0] > 250) {
			speed = min(speed, 250)
		}
		// A restriction ahead may slow a pilot who is adjusting their own
		// speed for the approach but doesn't speed them up.
		if speed > nav.FlightState.IAS && !nav.Approach.pilotAdjustsSpeed() {
			// Accelerate immediately
			return speedTarget{ias: speed, rate: MaximumRate}
		} else if wp.OnSID() {
			// SID: comply immediately
			return speedTarget{ias: speed, rate: MaximumRate}
		} else {
			// Geometric deceleration check: compute how fast we'd
			// need to decelerate to hit the target speed at the fix,
			// and start when that exceeds half our capability.
			dist, ok := nav.routeDistanceToFix(wp.Fix)
			eta := dist / nav.FlightState.GS * 3600 // seconds to fix
			if ok && eta > 0 {
				neededRate := (nav.FlightState.IAS - speed) / eta * 60 // kts per minute
				decelRate := nav.Perf.Rate.Decelerate * 30             // kts per minute (Decelerate is per 2s)
				if neededRate > decelRate/2 {
					return speedTarget{ias: speed, rate: MaximumRate}
				}
			}
			// Not time to decelerate yet; fall through to let the
			// 250kt/10k rule and approach speed still apply, but
			// prevent a previous fix's restriction and the default
			// altitude-based speed from accelerating past the
			// upcoming restriction.
			pendingDecel = true
		}
	}

	// Something from a previous waypoint; ignore it if we're cleared for the
	// approach, or were until it fell through.
	if nav.Speed.Restriction != nil && !nav.Approach.pilotAdjustsSpeed() {
		naturalIAS, _ := nav.targetAltitudeIAS(temp)
		spd := nav.restrictedSpeed(nav.Speed.Restriction, naturalIAS)
		// The 250 knot limit applies to a speed carried past its fix,
		// whoever gave it, as it does when crossAltitude drops one at
		// 10,000 feet.
		if nav.speedLimitedTo250(targetAltitude) {
			spd = min(spd, 250)
		}
		if pendingDecel {
			spd = min(spd, nav.FlightState.IAS)
		}
		return speedTarget{ias: spd, rate: MaximumRate}
	}

	// Regulatory requirement: slow to 250 kts when descending through 10,000 feet
	// This must be checked BEFORE approach-cleared logic, as it's a hard speed limit
	if nav.FlightState.Altitude >= 10000 && targetAltitude < 10000 && nav.FlightState.IAS > 250 {
		// Consider slowing to 250; estimate how long until we'll reach 10k
		dalt := nav.FlightState.Altitude - 10000
		salt := dalt / (nav.Perf.Rate.Descent / 60) // seconds until we reach 10k

		dspeed := nav.FlightState.IAS - 250
		sspeed := dspeed / (nav.Perf.Rate.Decelerate / 2) // seconds to decelerate to 250

		if salt <= sspeed {
			// Time to slow down
			return speedTarget{ias: 250, rate: MaximumRate}
		} else {
			// Otherwise reduce in general but in any case don't speed up
			// again.
			ias, rate := nav.targetAltitudeIAS(temp)
			return speedTarget{ias: min(ias, nav.FlightState.IAS), rate: rate}
		}
	}

	// On a cleared approach inside 10 miles of its end, fly the approach
	// speed, and in the last half mile slow toward the landing speed.
	if fd, ok := nav.approachDistanceRemaining(); ok && fd < 10 {
		approachSpeed := nav.approachSpeed(wxs, arrivalMETAR)
		if fd < 0.5 {
			// Short final: slow down to landing speed.
			approachSpeed = math.Lerp(fd/0.5, nav.Perf.Speed.Landing, approachSpeed)
		}

		// Don't speed up after being been cleared to land.
		ias := min(approachSpeed, nav.FlightState.IAS)

		return speedTarget{ias: ias, rate: MaximumRate}
	}

	if nav.Approach.pilotAdjustsSpeed() {
		// Don't speed up if we're cleared, or were until the approach fell
		// through. The 250 knot limit still applies to the speed kept.
		ias := nav.FlightState.IAS
		if nav.speedLimitedTo250(targetAltitude) {
			ias = min(ias, 250)
		}
		return speedTarget{ias: ias, rate: MaximumRate}
	}

	// Nothing assigned by the controller or the route, so set a target
	// based on the aircraft's altitude.
	ias, rate := nav.targetAltitudeIAS(temp)
	if rules == av.FlightRulesVFR && underBravo {
		ias = min(ias, 200)
	}
	if pendingDecel {
		ias = min(ias, nav.FlightState.IAS)
	}

	return speedTarget{ias: ias, rate: rate}
}

// approachSpeed returns the speed the aircraft flies its final approach at,
// with the additives for the arrival airport's wind or, without a METAR
// that gives its direction, the wind where the aircraft is.
func (nav *Nav) approachSpeed(wxs wx.Sample, arrivalMETAR *wx.METAR) float32 {
	hdg := nav.Approach.Assigned.RunwayHeading()
	if arrivalMETAR != nil && arrivalMETAR.WindDir != nil { // METAR and non-VRB winds
		windSpeed := float32(arrivalMETAR.WindSpeed)
		windGust := windSpeed // default: no gust above steady wind
		if arrivalMETAR.WindGust != nil && *arrivalMETAR.WindGust > arrivalMETAR.WindSpeed {
			windGust = float32(*arrivalMETAR.WindGust)
		}
		return nav.Perf.ApproachSpeed(float32(*arrivalMETAR.WindDir), windSpeed, windGust, float32(hdg))
	}
	return nav.Perf.ApproachSpeed(float32(wxs.WindDirection()), wxs.WindSpeed(), 0, float32(hdg))
}

// stabilizedDistance is how far from the end of its approach, in nm, an
// aircraft is to be at its approach speed: about where a 3 degree glidepath
// is 1,000' above the runway.
const stabilizedDistance = 3

// stabilizingSpeed returns the fastest the aircraft can fly fd nm from the
// end of its approach and still slow to approachSpeed by
// stabilizedDistance, decelerating at half its capability.
func (nav *Nav) stabilizingSpeed(fd, approachSpeed float32) float32 {
	decel := nav.Perf.Rate.Decelerate / 4 // knots per second; Decelerate is per 2 seconds
	// Slowing from v to va at decel covers (v²-va²)/(2 decel) knot-seconds
	// of distance, and a nautical mile is 3600 knot-seconds.
	room := max(fd-stabilizedDistance, 0) * 3600
	return math.Sqrt(approachSpeed*approachSpeed + 2*decel*room)
}

// approachDistanceRemaining returns how far an aircraft on a cleared
// approach has left to fly to its end. A visual cleared on a heading,
// including one the pilot hasn't turned to yet, has no route to measure
// along until it joins the course, so its distance is taken straight to the
// threshold, which ends its speed assignment and starts its slowdown no
// later than the path it flies would.
func (nav *Nav) approachDistanceRemaining() (float32, bool) {
	if nav.clearedForVisualOnHeading() {
		return math.NMDistance2LL(nav.FlightState.Position, nav.Approach.Assigned.Threshold), true
	}
	fd, err := nav.DistanceToEndOfApproach()
	return fd, err == nil
}

// Compute target airspeed for higher altitudes speed by lerping from 250
// to cruise speed based on altitude.
func (nav *Nav) targetAltitudeIAS(temp av.Temperature) (float32, float32) {
	maxAccel := nav.Perf.Rate.Accelerate * 30 // per minute
	cruiseIAS := nav.FlightState.cruiseIAS(nav.Perf, temp)

	if nav.FlightState.Altitude <= 10000 {
		// 250kts under 10k.  We can assume a high acceleration rate for
		// departures when this kicks in at 1500' AGL given that VNav will
		// slow the rate of climb at that point until we reach the target
		// speed.
		return min(cruiseIAS, 250), 0.9 * maxAccel
	}

	x := math.Clamp((nav.FlightState.Altitude-10000)/(nav.Perf.Ceiling-10000), 0, 1)
	return math.Lerp(x, min(cruiseIAS, 280), cruiseIAS), 0.8 * maxAccel
}
