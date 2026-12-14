// sim/sighting.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"cmp"
	"log/slog"
	"maps"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// Sightings is what a pilot reported in sight, and how the pilot reports
// sightings.
type Sightings struct {
	// Traffic is the traffic the pilot reported in sight, ordered from
	// oldest to newest.
	Traffic []SeenAircraft

	// FieldInSight is set when the pilot confirmed the airport is in sight,
	// either in response to the AP command or in a spontaneous report.
	FieldInSight bool

	// ReportingPoint is the reporting point of an expected charted visual
	// approach that the pilot reported in sight, if any.
	ReportingPoint *av.ReportingPoint

	// RequestedVisualApproach is set when the pilot spontaneously requested
	// the visual approach with the field in sight. It prevents repeated
	// requests.
	RequestedVisualApproach bool

	// The remaining fields are decided at aircraft creation.

	// Volunteers is whether the pilot spontaneously reports the field in
	// sight when eligible, or, when expecting a charted visual approach, one
	// of its reporting points. VolunteersExpectingVisual decides it instead
	// while the pilot expects a visual approach of either kind.
	Volunteers                bool
	VolunteersExpectingVisual bool
	// WillRequestVisualApproach is whether the pilot's spontaneous report of
	// the field in sight also requests the visual approach.
	WillRequestVisualApproach bool
	// FieldReportDistance is the distance within which the pilot
	// spontaneously reports the field in sight. The distance is the
	// estimated track miles to landing.
	FieldReportDistance float32
}

func (sg *Sightings) clearOfferedToMaintainSeparation() {
	for i := range sg.Traffic {
		sg.Traffic[i].OfferedToMaintainSeparation = false
	}
}

// RecordTraffic refreshes an existing traffic sighting or appends a new
// one, keeping the slice ordered from oldest to newest.
func (sg *Sightings) RecordTraffic(traffic av.ADSBCallsign, now Time) *SeenAircraft {
	i := slices.IndexFunc(sg.Traffic, func(seen SeenAircraft) bool { return seen.Callsign == traffic })
	if i >= 0 {
		seen := sg.Traffic[i]
		seen.SightedTime = now
		sg.Traffic = append(slices.Delete(sg.Traffic, i, i+1), seen)
	} else {
		sg.Traffic = append(sg.Traffic, SeenAircraft{Callsign: traffic, SightedTime: now})
	}
	return &sg.Traffic[len(sg.Traffic)-1]
}

// RecentTraffic returns the pilot's most recent traffic sighting, or nil if
// they aren't holding any. refreshSeenTraffic has already dropped the ones
// that have gone stale, so anything still here is live.
func (sg *Sightings) RecentTraffic() *SeenAircraft {
	if n := len(sg.Traffic); n > 0 {
		return &sg.Traffic[n-1]
	}
	return nil
}

// notLandingHere is the response to an airport advisory for an aircraft that
// isn't landing in the sim's airspace; asking a departure or an overflight to
// look for its destination is meaningless.
var notLandingHere = speech.MakeUnableIntent("unable, we're not landing here")

// landsInSim reports whether an aircraft lands at one of the sim's airports:
// an arrival, or a departure bound for another of them, such as a flight
// from KSAN to KSEE. Only these can be asked to look for their airport.
func (s *Sim) landsInSim(ac *Aircraft) bool {
	return ac.IsArrival() || ac.IsDeparture() && ac.ArrivalAirport != ac.DepartureAirport &&
		s.State.Airports[ac.ArrivalAirport] != nil
}

// AirportInSightInquiry handles the bare "AP" command. The controller asks
// "do you have the field in sight?" without specifying a direction; the
// pilot's response depends on weather, ceiling, and distance to the airport —
// no o'clock/bearing validation is performed.
func (s *Sim) AirportInSightInquiry(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if !s.landsInSim(ac) {
				return notLandingHere
			}
			if ac.Sightings.FieldInSight || ac.Sightings.RequestedVisualApproach {
				s.cancelFutureFieldCheck(ac.ADSBCallsign)
				return speech.LookForFieldFound
			}
			return s.handleAirportAdvisory(ac, 0, 0)
		})
}

// TrafficInSightInquiry handles the bare "TRAFFIC" command — the controller
// asking "do you have the traffic?" without restating the call. If a queued
// FutureTrafficCheck still references a live aircraft, the pilot re-checks
// that target immediately. Otherwise the pilot looks for a single nearby
// aircraft in front and within tight tolerances; if exactly one matches, the
// pilot reports it in sight, otherwise the pilot asks where the traffic was.
func (s *Sim) TrafficInSightInquiry(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return s.handleTrafficInSightInquiry(ac)
		})
}

// handleTrafficInSightInquiry implements the bare TRAFFIC inquiry resolution.
func (s *Sim) handleTrafficInSightInquiry(ac *Aircraft) speech.CommandIntent {
	// If there is a queued FutureTrafficCheck for this aircraft, re-evaluate
	// visibility.
	if f, ok := s.FutureTrafficChecks[ac.ADSBCallsign]; ok {
		traffic, ok := s.Aircraft[f.TrafficCallsign]
		if !ok {
			// Traffic is gone; drop the entry and fall through to the "in front of us" search
			// below.
			delete(s.FutureTrafficChecks, ac.ADSBCallsign)
		} else if s.trafficIsVisible(ac, traffic) {
			ac.Sightings.RecordTraffic(f.TrafficCallsign, s.State.SimTime)
			delete(s.FutureTrafficChecks, ac.ADSBCallsign)
			return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseTrafficSeen}
		} else {
			return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseLooking}
		}
	}

	// Neither the reaffirmation nor the geometric fallback below rolls for visibility,
	// so gate both: in IMC the pilot can't possibly see anything out there. A VFR
	// pilot is supposed to be clear of the clouds, so doesn't say they're in them.
	if metar, _ := s.nearestMETAR(ac.Position()); !metar.IsVMC() {
		if ac.FlightRules == av.FlightRulesVFR {
			return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseLooking}
		}
		return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseIMC}
	}

	// "Do you still have him?" — the pilot already called something in sight and can
	// still see it. Reporting in sight empties FutureTrafficChecks, so without this the
	// most common bare inquiry falls through to guessing.
	if seen := ac.Sightings.RecentTraffic(); seen != nil {
		if traffic, ok := s.Aircraft[seen.Callsign]; ok && ac.canSeeTraffic(traffic) {
			seen.SightedTime = s.State.SimTime
			return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseTrafficSeen}
		}
	}

	matches := slices.Collect(util.FilterSeq(maps.Values(s.Aircraft), func(candidate *Aircraft) bool {
		return candidate.ADSBCallsign != ac.ADSBCallsign &&
			math.Abs(candidate.Altitude()-ac.Altitude()) < trafficInquiryVerticalFeet &&
			math.NMDistance2LL(ac.Position(), candidate.Position()) < trafficInquiryRangeNM &&
			math.HeadingDifference(ac.Heading(), ac.bearingTo(candidate.Position())) < trafficInquiryMaxBearingOff
	}))
	if len(matches) == 0 {
		return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseWhereWasIt}
	}

	nearest := slices.MinFunc(matches, func(a, b *Aircraft) int {
		return cmp.Compare(math.NMDistance2LL(ac.Position(), a.Position()),
			math.NMDistance2LL(ac.Position(), b.Position()))
	})

	// Several aircraft ahead are only ambiguous if they are in different places: two in
	// trail on the same bearing are "the traffic" either way, which is the normal picture
	// on a parallel visual.
	nearestBearing := ac.bearingTo(nearest.Position())
	if slices.ContainsFunc(matches, func(candidate *Aircraft) bool {
		return math.HeadingDifference(nearestBearing, ac.bearingTo(candidate.Position())) > trafficInquiryDistinctBearing
	}) {
		return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseWhereWasIt}
	}

	ac.Sightings.RecordTraffic(nearest.ADSBCallsign, s.State.SimTime)
	return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseTrafficSeen}
}

// AirportAdvisory handles the AP/{oclock}/{miles} command. The controller tells the
// pilot where to look for the airport: "airport, {oclock} o'clock, {miles} miles".
// The pilot responds with "field in sight", "looking", or an IMC indication.
func (s *Sim) AirportAdvisory(tcw TCW, callsign av.ADSBCallsign, oclock, miles int) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if !s.landsInSim(ac) {
				return notLandingHere
			}

			// If the pilot already has the field in sight, just confirm.
			// Being cleared for an approach isn't enough: an aircraft on the
			// ILS in the soup can't see the field, and answering otherwise
			// would leave FieldInSight unset and a later CVA refused.
			if ac.Sightings.FieldInSight || ac.Sightings.RequestedVisualApproach {
				return speech.LookForFieldFound
			}

			return s.handleAirportAdvisory(ac, oclock, miles)
		})
}

// handleAirportAdvisory determines the pilot's response to an AP command.
func (s *Sim) handleAirportAdvisory(ac *Aircraft, oclock int, miles int) speech.CommandIntent {
	switch s.lookFor(ac, nil, oclock) {
	case sightingFound:
		ac.Sightings.FieldInSight = true
		return speech.LookForFieldFound
	case sightingLookingIMC:
		return speech.LookForFieldLookingIMC
	case sightingLookingObscured:
		return speech.LookForFieldLookingObscured
	default:
		return speech.LookForFieldLooking
	}
}

// ReportingPointAdvisory asks the pilot to find a reporting point of the expected
// charted visual approach. An empty id selects by position; oclock and miles
// are zero when the controller gives no position.
func (s *Sim) ReportingPointAdvisory(tcw TCW, callsign av.ADSBCallsign, id string, oclock, miles int) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if len(ac.expectedReportingPoints()) == 0 {
				return speech.MakeUnableIntent("unable, we're not expecting a charted visual")
			}
			rp := ac.calledReportingPoint(id, oclock, miles)
			if rp == nil {
				return speech.MakeUnableIntent("unable, that reporting point isn't on our expected approach")
			}

			if seen := ac.Sightings.ReportingPoint; seen != nil && seen.Id == rp.Id {
				s.cancelFutureFieldCheck(ac.ADSBCallsign)
				return speech.ReportingPointIntent{Response: speech.ReportingPointInSight, Names: seen.Names}
			}

			switch s.lookFor(ac, rp, oclock) {
			case sightingFound:
				ac.Sightings.ReportingPoint = rp
				return speech.ReportingPointIntent{Response: speech.ReportingPointInSight, Names: rp.Names}
			case sightingLookingIMC:
				return speech.ReportingPointIntent{Response: speech.ReportingPointLookingIMC}
			case sightingLookingObscured:
				return speech.ReportingPointIntent{Response: speech.ReportingPointLookingObscured}
			default:
				return speech.ReportingPointIntent{Response: speech.ReportingPointLooking}
			}
		})
}

// TrafficAltitude is the altitude of the traffic in a traffic call.
type TrafficAltitude struct {
	// Feet is the altitude MSL or, if Relative, the feet above the
	// aircraft called (below it if negative): "one thousand feet below
	// you".
	Feet     int
	Relative bool
	Unknown  bool
}

// TrafficAdvisory handles controller-issued traffic advisories.
func (s *Sim) TrafficAdvisory(tcw TCW, callsign av.ADSBCallsign, oclock, miles int, alt TrafficAltitude) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			// A fresh traffic call supersedes any earlier unresolved advisory or volunteered
			// separation offer.
			s.stopLookingForTraffic(ac.ADSBCallsign)
			ac.Sightings.clearOfferedToMaintainSeparation()

			feet := alt.Feet
			if alt.Relative {
				feet += int(ac.Altitude())
			}
			return s.handleTrafficAdvisory(ac, oclock, miles, feet, alt.Unknown)
		})
}

// TrafficNoFactor handles "traffic no factor" and "traffic no longer
// observed" (7110.65 2-1-21): the pilot stops looking for the traffic
// called, so they don't report it in sight later.
func (s *Sim) TrafficNoFactor(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			s.stopLookingForTraffic(ac.ADSBCallsign)
			return speech.RogerIntent{}
		})
}

// TrafficHasYouInSight handles a traffic call that ends with "(traffic) has you in sight
// and will maintain visual separation". The pilot has nothing to look for and just
// acknowledges it.
func (s *Sim) TrafficHasYouInSight(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			s.stopLookingForTraffic(ac.ADSBCallsign)
			ac.Sightings.clearOfferedToMaintainSeparation()

			return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseAcknowledged}
		})
}

// handleTrafficAdvisory determines the pilot response to a traffic advisory based on:
//  1. Weather conditions at the nearest reporting station (IMC -> "we're in IMC"
//     from an IFR pilot; a VFR pilot is supposed to be clear of the clouds and
//     just looks)
//  2. Presence of traffic (if no traffic in area -> "looking")
//  3. Pilot see-probability derived from METAR effective visual range, with a
//     relative-altitude boost/penalty (above against sky, below against ground)
func (s *Sim) handleTrafficAdvisory(ac *Aircraft, oclock int, miles, callAlt int, altUnknown bool) speech.CommandIntent {
	nearestMETAR, _ := s.nearestMETAR(ac.Position())

	tlg := s.lg.With(slog.Any("looking_aircraft", ac),
		slog.Int("oclock", oclock), slog.Int("miles", miles),
		slog.Int("call_altitude_ft", callAlt), slog.Bool("alt_unknown", altUnknown),
		slog.Any("metar", nearestMETAR))
	logResult := func(intent speech.TrafficAdvisoryIntent) speech.CommandIntent {
		tlg.Info("traffic_advisory", slog.String("result", intent.String()))
		return intent
	}

	if ac.FlightRules != av.FlightRulesVFR && !nearestMETAR.IsVMC() {
		return logResult(speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseIMC})
	}

	traffic := s.matchTrafficCall(ac, oclock, miles, callAlt, altUnknown)
	if traffic == nil {
		// Nothing there; the pilot will report that they're looking but we won't re-check in the
		// future since there's no identified aircraft to check...
		return logResult(speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseLooking})
	}

	tlg = tlg.With(
		slog.String("traffic_callsign", string(traffic.ADSBCallsign)),
		slog.Float64("traffic_altitude_ft", float64(traffic.Altitude())),
		slog.Float64("traffic_distance_nm",
			float64(math.NMDistance2LL(ac.Position(), traffic.Position()))))
	if s.trafficIsVisible(ac, traffic) {
		sighting := ac.Sightings.RecordTraffic(traffic.ADSBCallsign, s.State.SimTime)
		sighting.OfferedToMaintainSeparation = s.Rand.Float32() < 0.3
		return logResult(speech.TrafficAdvisoryIntent{
			Response:               speech.TrafficResponseTrafficSeen,
			WillMaintainSeparation: sighting.OfferedToMaintainSeparation,
		})
	} else {
		// "Looking" - schedule a recheck
		s.enqueueFutureTrafficCheck(ac.ADSBCallsign, traffic.ADSBCallsign)
		return logResult(speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseLooking})
	}
}

// matchTrafficCall returns the aircraft the controller's traffic call most likely refers
// to, or nil if nothing plausibly matches.
func (s *Sim) matchTrafficCall(ac *Aircraft, oclock, miles, callAlt int, altUnknown bool) *Aircraft {
	callBearing := math.MagneticToTrue(ac.oclockBearing(oclock), ac.MagneticVariation())
	callPos := math.Offset2LL(ac.Position(), callBearing, float32(miles))
	maxCrossTrack := max(trafficCallMinCrossTrackNM, trafficCallCrossTrackFraction*float32(miles))

	var best *Aircraft
	for cs, candidate := range s.Aircraft {
		if cs == ac.ADSBCallsign {
			continue // Skip self
		}

		// Use altitude as a strict cutoff selector. Skipped when the
		// controller said "altitude unknown" — pick by position alone.
		if !altUnknown && math.Abs(candidate.Altitude()-float32(callAlt)) > trafficCallVerticalToleranceFt {
			continue
		}

		// The candidate must lie ahead of abeam along the called bearing. Without this,
		// a close-in call whose range is under the along-track tolerance would reach
		// back past the aircraft and match traffic at its six o'clock.
		rng := math.NMDistance2LL(ac.Position(), candidate.Position())
		off := math.Radians(math.HeadingDifference(callBearing,
			math.Heading2LL(ac.Position(), candidate.Position())))
		alongTrack := rng * math.Cos(off)
		if alongTrack <= 0 || rng*math.Sin(off) > maxCrossTrack ||
			math.Abs(alongTrack-float32(miles)) > trafficCallAlongTrackNM {
			continue
		}

		// Take the closest to the called position if there are multiple.
		if best == nil || math.NMDistance2LL(callPos, candidate.Position()) <
			math.NMDistance2LL(callPos, best.Position()) {
			best = candidate
		}
	}
	return best
}

func (s *Sim) trafficIsVisible(ac, traffic *Aircraft) bool {
	nearestMETAR, nearestElev := s.nearestMETAR(ac.Position())

	if !nearestMETAR.IsVMC() {
		s.lg.Infof("trafficIsVisible: %s -> %s: IMC", ac.ADSBCallsign, traffic.ADSBCallsign)
		return false
	}

	dist := math.NMDistance2LL(ac.Position(), traffic.Position())
	altDiff := traffic.Altitude() - ac.Altitude()
	if !withinVerticalFieldOfView(altDiff, dist) {
		s.lg.Infof("trafficIsVisible: %s -> %s: outside vertical field of view (%.0f ft over %.2f nm)",
			ac.ADSBCallsign, traffic.ADSBCallsign, altDiff, dist)
		return false
	}

	// Base probability from METAR-derived effective visual range at the pilot's AGL.
	trafficAltAGL := max(traffic.Altitude()-nearestElev, 0)
	acAltAGL := max(ac.Altitude()-nearestElev, 0)
	effRange := nearestMETAR.EffectiveVisualRange(acAltAGL, trafficAltAGL)
	baseProb := pilotSeeProb(effRange, dist)
	p := baseProb

	// Only apply altitude modulation + floor clamp if the target is within
	// effective visual range; otherwise the pilot simply can't see it.
	altFactor := float32(1)
	if p > 0 {
		altFactor = relativeAltitudeVisibility(altDiff, dist)
		p = math.Clamp(p*altFactor, 0.2, 1)
	}

	roll := s.Rand.Float32()
	seen := roll < p
	s.lg.Info("trafficIsVisible",
		slog.Any("ac", ac), slog.Any("traffic", traffic),
		slog.Any("metar", nearestMETAR),
		slog.Float64("distance_nm", float64(dist)),
		slog.Float64("aircraft_agl_ft", float64(acAltAGL)),
		slog.Float64("traffic_agl_ft", float64(trafficAltAGL)),
		slog.Float64("effective_range_nm", float64(effRange)),
		slog.Float64("base_prob", float64(baseProb)),
		slog.Float64("relative_altitude_factor", float64(altFactor)),
		slog.Float64("adjusted_prob", float64(p)),
		slog.Float64("roll", float64(roll)),
		slog.String("result", util.Select(seen, "seen", "not_seen")))
	return seen
}

// sightingResult is the outcome of a pilot looking for something that the
// controller called.
type sightingResult int

const (
	sightingFound sightingResult = iota
	sightingLooking
	sightingLookingIMC
	sightingLookingObscured
)

// lookFor determines whether the pilot sees the field or, if rp is
// non-nil, the charted visual reporting point rp, after the controller
// calls it at the given o'clock. If the pilot doesn't see it, they keep
// looking for it, weather permitting.
func (s *Sim) lookFor(ac *Aircraft, rp *av.ReportingPoint, oclock int) sightingResult {
	// A fresh call supersedes any earlier "looking" event still queued
	// for this aircraft; the enqueue helper will re-add one if appropriate.
	s.cancelFutureFieldCheck(ac.ADSBCallsign)

	elig := s.checkVisibility(ac, sightingLocation(ac, rp))
	if !elig.Visible {
		// A VFR pilot is supposed to be clear of the clouds, so keeps looking
		// rather than saying they're in them.
		if elig.Reason == visualEligibilityIMC && ac.FlightRules != av.FlightRulesVFR {
			return sightingLookingIMC
		}
		s.enqueueFutureFieldCheck(ac, rp)
		if elig.Reason == visualEligibilityObscured {
			return sightingLookingObscured
		}
		return sightingLooking
	}

	// Validate the controller's o'clock direction against the actual bearing.
	// oclock == 0 means the controller didn't give a direction (e.g., the
	// bare "AP" inquiry), so skip this check.
	if oclock > 0 && math.HeadingDifference(ac.oclockBearing(oclock), elig.Bearing) > 30 {
		s.enqueueFutureFieldCheck(ac, rp)
		return sightingLooking
	}

	r, p := s.Rand.Float32(), pilotSeeProb(elig.MaxRange, elig.Distance)
	s.lg.Infof("%s: visibility check r=%f, p=%f", ac.ADSBCallsign, r, p)
	if r < p {
		return sightingFound
	}

	// "Looking" — schedule possible delayed in-sight call.
	s.enqueueFutureFieldCheck(ac, rp)
	return sightingLooking
}

// sightingLocation returns the location of rp, or of the arrival airport
// if rp is nil.
func sightingLocation(ac *Aircraft, rp *av.ReportingPoint) math.Point2LL {
	if rp != nil {
		return rp.Location.Point2LL
	}
	return ac.ArrivalAirportLocation()
}

// samplePilotLookFireTime samples a future time at which a "looking" pilot
// will speak up. Uniform within [pilotLookDurationMin, pilotLookDurationMax];
// with probability pilotNoReportProb the pilot never speaks up this window
// (ok=false) — preserving the "sometimes the pilot just doesn't report"
// behaviour of the old per-tick dice roll.
func (s *Sim) samplePilotLookFireTime() (Time, bool) {
	if s.Rand.Float32() < pilotNoReportProb {
		return Time{}, false
	}
	return s.State.SimTime.Add(s.Rand.DurationRange(pilotLookDurationMin, pilotLookDurationMax)), true
}

func (s *Sim) enqueueFutureFieldCheck(ac *Aircraft, rp *av.ReportingPoint) {
	s.cancelFutureFieldCheck(ac.ADSBCallsign)
	if t, ok := s.samplePilotLookFireTime(); ok {
		s.FutureFieldChecks[ac.ADSBCallsign] = &FutureFieldCheck{
			Time:             t,
			ClearedWhenAsked: ac.Nav.Approach.EffectivelyCleared(),
			ReportingPoint:   rp,
			ApproachId:       ac.Nav.Approach.AssignedId,
		}
	}
}

func (s *Sim) enqueueFutureTrafficCheck(callsign, traffic av.ADSBCallsign) {
	s.stopLookingForTraffic(callsign)
	if t, ok := s.samplePilotLookFireTime(); ok {
		s.FutureTrafficChecks[callsign] = &FutureTrafficCheck{TrafficCallsign: traffic, Time: t}
	}
}

func (s *Sim) cancelFutureFieldCheck(callsign av.ADSBCallsign) {
	delete(s.FutureFieldChecks, callsign)
}

// stopLookingForTraffic ends the pilot's search for traffic the controller
// called, and takes back a "traffic in sight" they have yet to say.
func (s *Sim) stopLookingForTraffic(callsign av.ADSBCallsign) {
	delete(s.FutureTrafficChecks, callsign)
	s.dropPendingContacts(callsign, PendingTransmissionTrafficInSight)
}

// FutureFieldCheck is enqueued when a pilot says "looking" in response to
// an AP or RP command. At fire time the processor re-validates visibility.
type FutureFieldCheck struct {
	Time Time
	// ClearedWhenAsked records whether the aircraft was already cleared for an
	// approach when the controller asked for the report. If it wasn't, a
	// clearance issued while the pilot is still looking makes the report moot.
	ClearedWhenAsked bool
	// ReportingPoint is the charted visual reporting point the pilot is
	// looking for; they are looking for the field if it is nil.
	ReportingPoint *av.ReportingPoint
	// ApproachId is the approach the aircraft was expecting when asked. A
	// look for one of its reporting points ends when the aircraft is told to
	// expect another, even one with a reporting point of the same identifier.
	ApproachId string
}

// FutureTrafficCheck is enqueued when a pilot says "looking" in response to
// a traffic call. At fire time visibility is re-checked; if the pilot still
// can't see the traffic, the check is rescheduled a few seconds out.
type FutureTrafficCheck struct {
	TrafficCallsign av.ADSBCallsign
	Time            Time
}

func (s *Sim) processFutureFieldChecks() {
	for callsign, f := range util.SortedMap(s.FutureFieldChecks) {
		if !s.State.SimTime.After(f.Time) {
			continue
		}
		ac, ok := s.Aircraft[callsign]
		rp := f.ReportingPoint
		if !ok || ac.ControllerFrequency == "" ||
			(rp == nil && ac.Sightings.FieldInSight) ||
			(rp != nil && ac.Sightings.ReportingPoint != nil && ac.Sightings.ReportingPoint.Id == rp.Id) ||
			(rp != nil && f.ApproachId != ac.Nav.Approach.AssignedId) ||
			(!f.ClearedWhenAsked && ac.Nav.Approach.EffectivelyCleared()) {
			delete(s.FutureFieldChecks, callsign)
			continue
		}

		if s.checkVisibility(ac, sightingLocation(ac, rp)).Visible {
			if rp != nil {
				ac.Sightings.ReportingPoint = rp
				s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionReportingPointInSight)
			} else {
				ac.Sightings.FieldInSight = true
				s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionFieldInSight)
			}
			delete(s.FutureFieldChecks, callsign)
		} else {
			f.Time = f.Time.Add(s.Rand.DurationRange(7*time.Second, 15*time.Second)) // try again in a bit
		}
	}
}

func (s *Sim) processFutureTrafficChecks() {
	for callsign, f := range util.SortedMap(s.FutureTrafficChecks) {
		if !s.State.SimTime.After(f.Time) {
			continue
		}

		// Drop this one if either the looking or the traffic aircraft are gone.
		ac, ok := s.Aircraft[callsign]
		if !ok || ac.ControllerFrequency == "" {
			delete(s.FutureTrafficChecks, callsign)
			continue
		}
		traffic, ok := s.Aircraft[f.TrafficCallsign]
		if !ok {
			delete(s.FutureTrafficChecks, callsign)
			continue
		}

		if s.trafficIsVisible(ac, traffic) {
			sighting := ac.Sightings.RecordTraffic(f.TrafficCallsign, s.State.SimTime)
			sighting.OfferedToMaintainSeparation = false
			s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionTrafficInSight)
			delete(s.FutureTrafficChecks, callsign)
		} else {
			f.Time = f.Time.Add(s.Rand.DurationRange(7*time.Second, 15*time.Second)) // try again in a bit
		}
	}
}

// checkSpontaneousFieldInSight has a pilot who is inclined to report things
// in sight (volunteersSightings) report the field in sight once they see it
// and are close enough to landing that the controller will soon clear them
// for an approach. Some of them also request the visual approach, unless
// it is the approach they already expect. The check runs once a second,
// and the pilot picks out the field on a given second with a probability
// that falls off toward the limit of the visual range.
func (s *Sim) checkSpontaneousFieldInSight(ac *Aircraft) {
	if !ac.volunteersSightings() || !ac.canReportFieldInSight() || s.hasPendingCheckIn(ac.ADSBCallsign) {
		return
	}

	// Don't spontaneously report the field in sight from high altitude or far
	// from landing; wait until the aircraft has descended into the terminal
	// environment and is nearly ready for an approach clearance.
	if ac.Altitude()-ac.ArrivalAirportElevation() > maxSpontaneousFieldInSightAGL ||
		ac.trackMilesToLanding() > ac.Sightings.FieldReportDistance {
		return
	}

	elig := s.checkAirportVisibility(ac)
	if !elig.Visible || s.Rand.Float32() >= spontaneousFieldLookProb*pilotSeeProb(elig.MaxRange, elig.Distance) {
		return
	}

	ac.Sightings.FieldInSight = true
	if ac.Sightings.WillRequestVisualApproach && ac.Nav.Approach.Assigned.Type != av.VisualApproach {
		ac.Sightings.RequestedVisualApproach = true
		s.enqueuePilotTransmission(ac.ADSBCallsign, ac.ControllerFrequency, PendingTransmissionRequestVisual)
	} else {
		s.enqueuePilotTransmission(ac.ADSBCallsign, ac.ControllerFrequency, PendingTransmissionSpontaneousFieldInSight)
	}
}

// checkSpontaneousReportingPoint has a pilot who is inclined to report things
// in sight (volunteersSightings) report a reporting point of the charted
// visual approach they are expecting once one is in view ahead of them.
func (s *Sim) checkSpontaneousReportingPoint(ac *Aircraft) {
	if !ac.volunteersSightings() || ac.Sightings.ReportingPoint != nil || ac.ControllerFrequency == "" {
		return
	}
	points := ac.expectedReportingPoints()
	if len(points) == 0 || ac.Nav.Approach.EffectivelyCleared() ||
		ac.Altitude()-ac.ArrivalAirportElevation() > maxSpontaneousFieldInSightAGL ||
		s.hasPendingCheckIn(ac.ADSBCallsign) {
		return
	}

	for _, rp := range points {
		d := math.NMDistance2LL(ac.Position(), rp.Location.Point2LL)
		if d < spontaneousReportingPointMinNM || d > spontaneousReportingPointMaxNM ||
			math.HeadingDifference(ac.Heading(), ac.bearingTo(rp.Location.Point2LL)) > spontaneousReportingPointMaxBearingOff {
			continue
		}
		if s.checkVisibility(ac, rp.Location.Point2LL).Visible {
			ac.Sightings.ReportingPoint = rp
			s.enqueuePilotTransmission(ac.ADSBCallsign, ac.ControllerFrequency, PendingTransmissionSpontaneousReportingPointInSight)
			return
		}
	}
}
