// speech/stt/fixprior.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"slices"

	"github.com/mmp/vice/math"
)

// This file says how likely each fix is to be the one that an instruction
// names, before any of its name is heard. Controllers do not pick fixes
// evenly: a departure on the heading leg of its SID is sent direct to the
// first fix of its route, an arrival that expects an approach to one of
// the approach's initial fixes, and a speed is held until the final
// approach fix. Where the recognizer leaves too little of a name to tell
// by sound, that is enough to tell which fix was said (see readLikelyFix).
//
// The model is a conditional logit over the aircraft's fixes: a fix scores
// the sum of the weights of its features, and its probability is its share
// of the exponentials of the scores. FixPriorFeatures gives the features.
// The weights, in fixprior_weights.go, are fitted to the fix commands that
// controllers gave in recorded sessions (see cmd/sttreview/fixprior.go).

// FixUse is what an instruction does with the fix that it names.
type FixUse string

const (
	FixDirect FixUse = "direct" // "proceed direct (fix)"
	FixCross  FixUse = "cross"  // "cross (fix) at (altitude)"
	FixDepart FixUse = "depart" // "depart (fix) heading (degrees)"
	FixAt     FixUse = "at"     // "at (fix), cleared (approach)", "after (fix), descend"
	FixUntil  FixUse = "until"  // "maintain (speed) until (fix)"
)

// PriorFixes returns the fixes that the model tells apart for the
// aircraft: those of its route, then those of its assigned approach.
func (ac *Aircraft) PriorFixes() []string {
	var fixes []string
	add := func(wp Waypoint) {
		if !slices.Contains(fixes, wp.Fix) {
			fixes = append(fixes, wp.Fix)
		}
	}
	for _, wp := range ac.RouteWaypoints {
		add(wp)
	}
	for _, transition := range ac.ApproachWaypoints {
		for _, wp := range transition {
			add(wp)
		}
	}
	return fixes
}

// FixPriorFeatures returns the features of fix as the one that an
// instruction to the aircraft names. named says that another instruction
// of the same transmission names the fix: "direct (fix), cross (fix) at
// (altitude)" is about one fix. An empty fix stands for a fix that is none
// of the aircraft's: controllers name those too.
func FixPriorFeatures(ac *Aircraft, use FixUse, fix string, named bool) []string {
	u := string(use)
	if fix == "" {
		return []string{u + "|none"}
	}

	flight := "other"
	switch ac.State {
	case stateDeparture:
		flight = "departure"
	case stateArrival, stateClearedApproach:
		flight = "arrival"
	}
	// How the aircraft navigates: on a heading that a controller assigned,
	// on a heading leg of its procedure, or to the first fix of its route.
	steering := "route"
	if ac.AssignedHeading != 0 {
		steering = "heading"
	} else if ac.HeadingLeg {
		steering = "leg"
	}
	position := "off"
	if i := slices.IndexFunc(ac.RouteWaypoints, func(wp Waypoint) bool { return wp.Fix == fix }); i >= 0 {
		position = []string{"1", "2", "3", "4+"}[min(i, 3)]
	}
	features := []string{u + "|" + flight + "|" + steering + "|" + position}

	if len(ac.ApproachWaypoints) > 0 {
		clearance := "expected"
		if ac.State == stateClearedApproach {
			clearance = "cleared"
		}
		features = append(features, u+"|"+clearance+"|"+ac.approachRole(fix))
	}
	if loc, ok := ac.fixLocation(fix); ok && !ac.Position.IsZero() {
		features = append(features, u+"|distance|"+distanceBand(math.NMDistance2LL(ac.Position, loc)))
	}
	if named {
		features = append(features, u+"|named")
	}
	return features
}

// approachRole returns what the fix is on the assigned approach: the final
// approach fix ("faf"), a fix past it ("past"), an initial fix ("iaf"), an
// intermediate fix ("if"), another fix before the final approach fix
// ("before"), or no fix of the approach ("none").
func (ac *Aircraft) approachRole(fix string) string {
	on, faf, past, iaf, intermediate := false, false, false, false, false
	for _, transition := range ac.ApproachWaypoints {
		f := slices.IndexFunc(transition, func(wp Waypoint) bool { return wp.FAF })
		for i, wp := range transition {
			if wp.Fix != fix {
				continue
			}
			on = true
			faf = faf || wp.FAF
			past = past || f >= 0 && i > f
			iaf = iaf || wp.IAF
			intermediate = intermediate || wp.IF
		}
	}
	switch {
	case !on:
		return "none"
	case faf:
		return "faf"
	case past:
		return "past"
	case iaf:
		return "iaf"
	case intermediate:
		return "if"
	}
	return "before"
}

// fixLocation returns where a fix of the aircraft's route or approach is.
func (ac *Aircraft) fixLocation(fix string) (math.Point2LL, bool) {
	for _, wp := range ac.RouteWaypoints {
		if wp.Fix == fix {
			return wp.Location, true
		}
	}
	for _, transition := range ac.ApproachWaypoints {
		for _, wp := range transition {
			if wp.Fix == fix {
				return wp.Location, true
			}
		}
	}
	return math.Point2LL{}, false
}

// distanceBand returns the band of a distance in nautical miles from the
// aircraft to a fix.
func distanceBand(nm float32) string {
	bands := []struct {
		below float32
		name  string
	}{{5, "0-5"}, {10, "5-10"}, {20, "10-20"}, {40, "20-40"}, {80, "40-80"}, {150, "80-150"}}
	for _, b := range bands {
		if nm < b.below {
			return b.name
		}
	}
	return "150+"
}

// fixPriorScore returns the model's score of fix as the one that an
// instruction of the given use names: the logarithm of its probability, up
// to a constant that is the same for all of the aircraft's fixes.
func fixPriorScore(ac *Aircraft, use FixUse, fix string, named bool) float32 {
	var score float32
	for _, f := range FixPriorFeatures(ac, use, fix, named) {
		score += fixPriorWeights[f]
	}
	return score
}
