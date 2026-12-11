// stars/atpa.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"slices"
	"sort"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

type ATPAStatus int

const (
	ATPAStatusUnset = iota
	ATPAStatusMonitor
	ATPAStatusWarning
	ATPAStatusAlert
)

func (sp *Scope) updateInTrailDistance(ctx *scope.Context) {
	nmPerLongitude := ctx.NmPerLongitude

	// Zero out the previous distance
	for _, trk := range sp.visibleTracks {
		state := sp.TrackState[trk.ADSBCallsign]
		state.IntrailDistance = 0
		state.MinimumMIT = 0
		state.ATPAStatus = ATPAStatusUnset
		state.ATPALeadAircraftCallsign = ""
		state.DrawATPAGraphics = false
	}

	// Skip ATPA processing if disabled system-wide
	if !ctx.Client.State.ATPAEnabled {
		return
	}

	// For simplicity, we always compute all of the necessary distances
	// here, regardless of things like both ps.DisplayATPAWarningAlertCones
	// and ps.DisplayATPAMonitorCones being disabled. Later, when it's time
	// to display things (or not), we account for both that as well as all
	// of the potential per-aircraft overrides. This does mean that
	// sometimes the work here is fully wasted.

	// Loop over each ATPA volume at arrival airports and process all aircraft inside it. An
	// aircraft counts for every volume of its runway that it is in.  Its in-trail state comes from
	// the last volume processed, so the runway's own volume, which holds everyone on the shared
	// final, goes last.
	ss := ctx.Client.State
	for icao, apVolState := range ss.ATPAVolumeState {
		ids := util.SortedMapKeys(apVolState)
		slices.SortStableFunc(ids, func(a, b string) int {
			isRunway := func(id string) int { return util.Select(string(ss.Airports[icao].ATPAVolumes[id].Runway) == id, 1, 0) }
			return isRunway(a) - isRunway(b)
		})
		for _, id := range ids {
			if apVolState[id].Disabled {
				continue
			}
			vol := ss.Airports[icao].ATPAVolumes[id]
			rwy := ss.Airports[icao].ATPARunways[vol.Runway]

			// Get all aircraft on approach to this runway
			runwayAircraft := util.FilterSlice(sp.visibleTracks, func(trk sim.Track) bool {
				if !trk.IsAssociated() {
					return false
				}

				if trk.ATPAVolume == nil || trk.ATPAVolume.Runway != vol.Runway || trk.ArrivalAirport != icao {
					return false
				}

				// Excluded scratchpad -> aircraft doesn't participate in the party whatsoever.
				if trk.FlightPlan.Scratchpad != "" && slices.Contains(rwy.ExcludedScratchpads, trk.FlightPlan.Scratchpad) {
					return false
				}

				state := sp.TrackState[trk.ADSBCallsign]
				return vol.Inside(state.track.Location, state.track.TransponderAltitude,
					state.TrackHeading(), nmPerLongitude)
			})

			// Sort by distance to threshold (there will be some redundant lookups of TrackState
			// and distance computations here, but it's straightforward to implement it like this
			// and we shouldn't have many aircraft in runwayAircraft anyway...
			sort.Slice(runwayAircraft, func(i, j int) bool {
				pi := sp.TrackState[runwayAircraft[i].ADSBCallsign].track.Location
				pj := sp.TrackState[runwayAircraft[j].ADSBCallsign].track.Location
				return math.NMDistance2LL(pi, vol.Threshold) < math.NMDistance2LL(pj, vol.Threshold)
			})

			for i := range runwayAircraft {
				if i == 0 {
					// The first one doesn't have anyone in front...
					continue
				}
				leading, trailing := runwayAircraft[i-1], runwayAircraft[i]

				// Don't clutter the scope with alert cones for virtually-controlled tracks.
				if trailing.VirtuallyControlled {
					continue
				}

				leadingState, trailingState := sp.TrackState[leading.ADSBCallsign], sp.TrackState[trailing.ADSBCallsign]
				trailingState.IntrailDistance =
					math.NMDistance2LL(leadingState.track.Location, trailingState.track.Location)
				trailingState.DrawATPAGraphics = true
				sp.checkInTrailCwtSeparation(ctx, icao, vol, trailing, leading)
			}
		}
	}
}

type ModeledAircraft struct {
	callsign     av.ADSBCallsign
	p            [2]float32 // nm coords
	v            [2]float32 // nm, normalized
	gs           float32
	alt          float32
	dalt         float32    // per second
	threshold    [2]float32 // nm
	landingSpeed float32
}

func MakeModeledAircraft(ctx *scope.Context, trk sim.Track, state *TrackState, threshold math.Point2LL) ModeledAircraft {
	nmPerLongitude := ctx.NmPerLongitude
	magneticVariation := ctx.MagneticVariation

	ma := ModeledAircraft{
		callsign:  trk.ADSBCallsign,
		p:         math.LL2NM(state.track.Location, nmPerLongitude),
		gs:        state.track.Groundspeed,
		alt:       state.track.TransponderAltitude,
		dalt:      float32(state.TrackDeltaAltitude()),
		threshold: math.LL2NM(threshold, nmPerLongitude),
	}
	// Note: assuming it's associated...
	if perf, ok := db.DB.AircraftPerformance[trk.FlightPlan.AircraftType]; ok {
		ma.landingSpeed = perf.Speed.Landing
	} else {
		ma.landingSpeed = 120 // ....
	}
	ma.v = state.HeadingVector(nmPerLongitude, magneticVariation)
	ma.v = math.LL2NM(ma.v, nmPerLongitude)
	ma.v = math.Normalize2f(ma.v)
	return ma
}

// estimated altitude s seconds in the future
func (ma *ModeledAircraft) EstimatedAltitude(s float32) float32 {
	// simple linear model
	return ma.alt + s*ma.dalt
}

// Return estimated position 1s in the future
func (ma *ModeledAircraft) NextPosition(p [2]float32) [2]float32 {
	gs := ma.gs // current speed
	td := math.Distance2f(p, ma.threshold)
	if td < 2 {
		gs = min(gs, ma.landingSpeed)
	} else if td < 5 {
		t := (td - 2) / 3 // [0,1]
		// lerp from current speed down to landing speed
		gs = math.Lerp(t, ma.landingSpeed, gs)
	}

	gs /= 3600 // nm / second
	return math.Add2f(p, math.Scale2f(ma.v, gs))
}

func (sp *Scope) checkInTrailCwtSeparation(ctx *scope.Context, icao av.ICAOAirportCode, vol *av.ATPAVolume,
	back, front sim.Track) {
	if front.IsUnassociated() || back.IsUnassociated() {
		return
	}

	ss := ctx.Client.State
	state := sp.TrackState[back.ADSBCallsign]

	eligible25nm := ss.IsReducedSeparationEnabled(icao, vol.Runway) &&
		math.NMDistance2LL(vol.Threshold, state.track.Location) < av.ReducedSeparationDistance &&
		back.OnApproach && front.OnApproach
	cwtSeparation := av.CWTApproachSeparation(
		front.FlightPlan.CWTCategory, back.FlightPlan.CWTCategory, eligible25nm)

	state.MinimumMIT = cwtSeparation
	state.ATPALeadAircraftCallsign = front.ADSBCallsign
	state.ATPAStatus = ATPAStatusMonitor // baseline

	// If the aircraft's scratchpad is filtered, then it doesn't get
	// warnings or alerts but is still here for the aircraft behind it.
	if back.IsAssociated() && back.FlightPlan.Scratchpad != "" &&
		slices.Contains(ss.Airports[icao].ATPARunways[vol.Runway].FilteredScratchpads, back.FlightPlan.Scratchpad) {
		return
	}

	// front, back aircraft
	frontModel := MakeModeledAircraft(ctx, front, sp.TrackState[front.ADSBCallsign], vol.Threshold)
	backModel := MakeModeledAircraft(ctx, back, state, vol.Threshold)

	// Will there be a MIT violation s seconds in the future?  (Note that
	// we don't include altitude separation here since what we need is
	// distance separation by the threshold...)
	frontPosition, backPosition := frontModel.p, backModel.p
	for s := range 45 {
		frontPosition, backPosition = frontModel.NextPosition(frontPosition), backModel.NextPosition(backPosition)
		distance := math.Distance2f(frontPosition, backPosition)
		if distance < cwtSeparation { // no bueno
			if s <= 24 {
				// Error if conflict expected within 24 seconds (6-159).
				state.ATPAStatus = ATPAStatusAlert
				return
			} else {
				// Warning if conflict expected within 45 seconds (6-159).
				state.ATPAStatus = ATPAStatusWarning
				return
			}
		}
	}
}
