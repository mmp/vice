// sim/visibility.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

type visualEligibilityReason int

const (
	visualEligibilityOK visualEligibilityReason = iota
	visualEligibilityIMC
	visualEligibilityOutOfRange
	visualEligibilityObscured
	visualEligibilityBadBearing
)

// VisualEligibility describes whether an aircraft can see a point on the
// ground near its arrival airport: the field itself or one of the reporting
// points of a charted visual approach.
type VisualEligibility struct {
	Visible  bool // true if VMC, within range, and the point is in view
	Reason   visualEligibilityReason
	Distance float32
	MaxRange float32
	Bearing  math.MagneticHeading
}

// checkAirportVisibility determines whether the aircraft can see the field.
func (s *Sim) checkAirportVisibility(ac *Aircraft) VisualEligibility {
	return s.checkVisibility(ac, ac.ArrivalAirportLocation())
}

// checkVisibility determines whether the aircraft can see the point p on
// the ground near its arrival airport; the weather there governs.
func (s *Sim) checkVisibility(ac *Aircraft, p math.Point2LL) VisualEligibility {
	// Must be VMC at the arrival airport. The arrival airport may not be one of
	// the sim's airports (e.g. a satellite field a VFR is headed for), in which
	// case there's no METAR for it; the nearest one stands in.
	metar, metarElev := s.airportMETAR(ac.ArrivalAirport)
	if !metar.IsVMC() {
		return VisualEligibility{Reason: visualEligibilityIMC}
	}

	// Aircraft above the ceiling is in the clouds → can't see the ground.
	if ceiling, ok := metar.Ceiling(); ok && ac.Altitude() > metarElev+float32(ceiling) {
		return VisualEligibility{Reason: visualEligibilityIMC}
	}

	// Must be within effective visual range (METAR visibility + altitude bonus).
	altAGL := max(0, ac.Altitude()-ac.ArrivalAirportElevation())

	maxRange := metar.EffectiveVisualRange(altAGL, 0)
	dist := math.NMDistance2LL(ac.Position(), p)
	if dist > maxRange {
		reason := util.Select(metar.HasObscuration(), visualEligibilityObscured, visualEligibilityOutOfRange)
		return VisualEligibility{
			Distance: dist,
			MaxRange: maxRange,
			Reason:   reason,
		}
	}

	// The point must be within the pilot's forward visibility arc.
	bearing := ac.bearingTo(p)
	if math.HeadingDifference(ac.Heading(), bearing) > visualMaxBearingOff {
		return VisualEligibility{
			Distance: dist,
			MaxRange: maxRange,
			Bearing:  bearing,
			Reason:   visualEligibilityBadBearing,
		}
	}

	return VisualEligibility{
		Visible:  true,
		Reason:   visualEligibilityOK,
		Distance: dist,
		MaxRange: maxRange,
		Bearing:  bearing,
	}
}

// Tunables for the pilot-vision model.
const (
	visualMaxBearingOff     = 120  // degrees off nose; forward visibility arc
	visualFieldProb         = 0.15 // fraction of pilots who spontaneously report field in sight
	expectedVisualFieldProb = 0.5  // the fraction while they expect a visual approach
	visualRequestProb       = 0.3  // fraction of field-in-sight pilots who also request the visual
	pilotLookDurationMin    = 10 * time.Second
	pilotLookDurationMax    = 20 * time.Second
	pilotNoReportProb       = 0.12 // probability a "looking" pilot never speaks up this window

	// Above this height AGL, arrivals won't *spontaneously* report the field or a
	// reporting point in sight; they wait until descended into the terminal
	// environment. Does not affect controller-prompted (AP/RP command) reports.
	maxSpontaneousFieldInSightAGL = 8000 // ft AGL

	// Arrivals spontaneously report the field in sight only once the
	// estimated track miles to landing (Aircraft.trackMilesToLanding) are
	// within a limit drawn for each pilot from this range, so that the
	// controller will soon clear them for an approach. The estimate goes
	// by way of a point this far out along the approach.
	minFieldReportDistance  = 14 // nm
	maxFieldReportDistance  = 22 // nm
	fieldReportGateDistance = 10 // nm

	// The chance that a pilot who is inclined to report the field looks
	// for it in a given second; pilotSeeProb gives the chance that a look
	// finds it.
	spontaneousFieldLookProb = 0.1

	// Pilots expecting a charted visual approach only spontaneously report one
	// of its reporting points in sight when it is ahead of them: within this
	// range and this many degrees of the nose.
	spontaneousReportingPointMinNM         = 3
	spontaneousReportingPointMaxNM         = 10
	spontaneousReportingPointMaxBearingOff = 45

	skyBackgroundMinFt      = 500 // ft above the observer to count as silhouetted against sky
	skyBackgroundBoost      = 1.3
	groundClutterMinTangent = 0.18 // tan(10 degrees); shallower looks are still on the horizon
	groundClutterMaxTangent = 0.58 // tan(30 degrees); steeper looks are fully into terrain
	groundClutterFactor     = 0.7

	// A pilot can't see through the roof or the floor. The certification minimum clear
	// view through the windshield is only about 15 degrees up and 17 down (AC 25.773-1),
	// and see-and-avoid models such as DEGAS use those directly, but that is the
	// guaranteed forward area rather than everything a pilot can reach: traffic well
	// outside it is routinely acquired through the side windows and by leaning. This is
	// deliberately generous, rejecting only geometry where the other aircraft is very
	// nearly overhead or underneath.
	maxVerticalViewTangent = 1.73 // tan(60 degrees)

	// Tolerances for the bare TRAFFIC inquiry, where the controller gives no direction.
	// The cone is deliberately much tighter than visualMaxBearingOff: that one asks
	// whether the pilot can physically see out that way, this one asks what "the
	// traffic" plausibly means when nothing was named.
	trafficInquiryRangeNM         = 3
	trafficInquiryVerticalFeet    = 1000
	trafficInquiryMaxBearingOff   = 60 // degrees off nose; 10 through 2 o'clock
	trafficInquiryDistinctBearing = 30 // candidates within this of the nearest are the same target
)

// pilotSeeProb returns a probability (0..1) that a pilot can visually
// identify a target at distNM, given the effective visual range (NM).
func pilotSeeProb(effectiveRangeNM, distNM float32) float32 {
	if effectiveRangeNM <= 0 || distNM > effectiveRangeNM {
		return 0
	}

	t := distNM / effectiveRangeNM
	if t < 0.5 {
		// It's fairly close w.r.t. the visual range, so it's highly likely it will be seen.
		return 0.98
	} else {
		// Otherwise ramp probability down to 0.3 at effectiveRangeNM. t is squared so that
		// distances up until then have higher probabilities, with a faster falloff at the end.
		// This does give a sharp cutoff at effectiveRangeNM, FWIW.
		t = 2 * (t - 0.5)
		t *= t
		return max(0, math.Lerp(t, 0.98, 0.3))
	}
}

// withinVerticalFieldOfView reports whether traffic sits at a shallow enough angle
// above or below the observer to be visible from a cockpit at all.
func withinVerticalFieldOfView(altDiffFt, distNM float32) bool {
	return math.Abs(altDiffFt) <= distNM*math.NauticalMilesToFeet*maxVerticalViewTangent
}

// relativeAltitudeVisibility scales the see-probability by where the target sits
// relative to the observer's horizon. Depression angle is what matters, not the
// altitude difference: traffic a thousand feet low three miles ahead is still
// against the sky, which is why a leader on the same glideslope stays equally
// easy to see however far ahead it is.
func relativeAltitudeVisibility(altDiffFt, distNM float32) float32 {
	if altDiffFt > skyBackgroundMinFt {
		return skyBackgroundBoost
	}
	if altDiffFt >= 0 {
		return 1
	}

	// Zero range needs no special case: the tangent goes infinite, which clamps to the
	// full ground-clutter penalty, and that is what looking straight down deserves.
	tangent := -altDiffFt / (distNM * math.NauticalMilesToFeet)
	t := math.Clamp((tangent-groundClutterMinTangent)/(groundClutterMaxTangent-groundClutterMinTangent), 0, 1)
	return math.Lerp(t, 1, groundClutterFactor)
}

// nearestMETAR returns the METAR and airport elevation for the reporting
// station closest to pos. Returns a zero METAR if no stations are available.
func (s *Sim) nearestMETAR(pos math.Point2LL) (wx.METAR, float32) {
	var nearest wx.METAR
	var elev float32
	closestDist := float32(999999)
	for _, metar := range s.State.METAR {
		ap, ok := s.State.Airports[av.ICAOAirportCode(metar.ICAO)]
		if !ok {
			continue
		}
		dist := math.NMDistance2LL(pos, ap.Location)
		if dist >= closestDist {
			continue
		}
		closestDist = dist
		nearest = metar
		elev = float32(db.DB.Airports[av.ICAOAirportCode(metar.ICAO)].Elevation)
	}
	return nearest, elev
}

// airportMETAR returns the airport's METAR and its elevation or, if it
// doesn't report one, those of the reporting station nearest to it. It
// returns a zero METAR if no stations are available.
func (s *Sim) airportMETAR(icao av.ICAOAirportCode) (wx.METAR, float32) {
	ap, ok := db.DB.Airports[icao]
	if !ok {
		return wx.METAR{}, 0
	}
	if metar, ok := s.State.METAR[icao]; ok {
		return metar, float32(ap.Elevation)
	}
	return s.nearestMETAR(ap.Location)
}

// airportIsVMC reports whether the weather at the airport, as airportMETAR
// gives it, allows VFR flight.
func (s *Sim) airportIsVMC(icao av.ICAOAirportCode) bool {
	metar, _ := s.airportMETAR(icao)
	return metar.IsVMC()
}
