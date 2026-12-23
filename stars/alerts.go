// stars/alerts.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"slices"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// Used both for CAs and MCIs.
type CAAircraft struct {
	ADSBCallsigns [2]av.ADSBCallsign // sorted alphabetically
	Acknowledged  bool
	SoundEnd      sim.Time
	Start         sim.Time
}

func (sp *Scope) updateMSAWs(ctx *scope.Context) {
	for _, trk := range sp.visibleTracks {
		state := sp.TrackState[trk.ADSBCallsign]
		if !trk.MVAsApply {
			state.MSAW = false
			continue
		}

		if trk.IsUnassociated() {
			// No MSAW for unassociated tracks.
			state.MSAW = false
			continue
		}

		// Background traffic that virtual controllers are working can't be
		// maneuvered, so alerting on it is only a distraction.
		if trk.VirtuallyControlled {
			state.MSAW = false
			continue
		}

		pilotAlt := trk.FlightPlan.PilotReportedAltitude
		if (trk.FlightPlan.InhibitModeCAltitudeDisplay || state.track.Mode != av.TransponderModeAltitude) && pilotAlt == 0 {
			// We can use pilot reported for low altitude alerts: 5-167.
			state.MSAW = false
			continue
		}

		alt := util.Select(pilotAlt != 0, pilotAlt, int(state.track.TransponderAltitude))

		// Check MSAW suppression filters
		msawFilter := ctx.Client.State.FacilityAdaptation.Filters.InhibitMSAW
		if msawFilter.Inside(state.track.Location, alt) {
			state.MSAW = false
			continue
		}

		mva := sp.mvaGrid.GetMVA(state.track.Location)
		warn := mva > 0 && alt < mva

		if !warn && state.InhibitMSAW {
			// The warning has cleared, so the inhibit is disabled (p.7-25)
			state.InhibitMSAW = false
		}
		if warn && !state.MSAW {
			// It's a new alert
			state.MSAWAcknowledged = false
			state.MSAWSoundEnd = ctx.InterpolatedSimTime.Add(AlertAudioDuration)
			state.MSAWStart = ctx.InterpolatedSimTime
		}
		state.MSAW = warn
	}
}

func (sp *Scope) updateOutsideAirspace(ctx *scope.Context) {
	vols := ctx.Client.AirspaceForTCW(ctx.UserTCW)

	for _, trk := range sp.visibleTracks {
		state := sp.TrackState[trk.ADSBCallsign]
		state.OutsideAirspace, state.OutsideAirspaceAlts = false, nil

		// Only report on ones that are tracked by us
		if trk.IsAssociated() && !ctx.UserOwnsFlightPlan(trk.FlightPlan) {
			continue
		}

		if trk.OnApproach {
			// No warnings once they're flying the approach
			continue
		}

		inside, alts := av.InAirspace(state.track.Location, state.track.TrueAltitude, vols)
		if inside {
			state.EnteredOurAirspace = true
		} else if state.EnteredOurAirspace {
			state.OutsideAirspace, state.OutsideAirspaceAlts = true, alts
		}
	}
}

// WarnOutsideAirspace reports whether the datablock should show an alert for
// the track having left the user's airspace, along with the altitude ranges
// of the airspace at its position.
func (sp *Scope) WarnOutsideAirspace(trk sim.Track) ([][2]int, bool) {
	if !sp.DisplayOutsideAirspaceWarning {
		return nil, false
	}

	state := sp.TrackState[trk.ADSBCallsign]
	return state.OutsideAirspaceAlts, state.OutsideAirspace
}

func (sp *Scope) updateCAAircraft(ctx *scope.Context) {
	tracked, untracked := make(map[av.ADSBCallsign]sim.Track), make(map[av.ADSBCallsign]sim.Track)
	for _, trk := range sp.visibleTracks {
		if trk.IsAssociated() {
			tracked[trk.ADSBCallsign] = trk
		} else {
			untracked[trk.ADSBCallsign] = trk
		}
	}

	inCAInhibitFilter := func(trk *sim.Track) bool {
		nocaFilter := ctx.Client.State.FacilityAdaptation.Filters.InhibitCA
		state := sp.TrackState[trk.ADSBCallsign]
		return nocaFilter.Inside(state.track.Location, int(state.track.TransponderAltitude))
	}

	nmPerLongitude := ctx.NmPerLongitude
	caConflict := func(callsigna, callsignb av.ADSBCallsign) bool {
		// No CA if we don't have proper mode-C altitude for both.
		trka, oka := ctx.GetTrackByCallsign(callsigna)
		trkb, okb := ctx.GetTrackByCallsign(callsignb)
		if !oka || !okb {
			return false
		}
		ra, rb := sp.radarTrack(callsigna), sp.radarTrack(callsignb)

		// Both must be associated
		if trka.IsUnassociated() || trkb.IsUnassociated() {
			return false
		}
		if trka.FlightPlan.InhibitModeCAltitudeDisplay || trkb.FlightPlan.InhibitModeCAltitudeDisplay {
			return false
		}
		if ra.Mode != av.TransponderModeAltitude || rb.Mode != av.TransponderModeAltitude {
			return false
		}
		if trka.FlightPlan.DisableCA || trkb.FlightPlan.DisableCA {
			return false
		}

		// Background traffic that virtual controllers are working can't be
		// maneuvered, so alerting on it is only a distraction.
		if trka.VirtuallyControlled && trkb.VirtuallyControlled {
			return false
		}

		// Quick outs before more expensive checks: using approximate
		// distance; don't bother if they're >10nm apart or have >5000'
		// vertical separation.
		if math.Abs(ra.TransponderAltitude-rb.TransponderAltitude) > 5000 ||
			math.NMLength2LL(math.Sub2f(ra.Location, rb.Location), nmPerLongitude) > 10 {
			return false
		}

		// No CA if they're landing on the same runway; let the ATPA monitor take it
		va, vb := ctx.Client.State.ATPAVolume(trka), ctx.Client.State.ATPAVolume(trkb)
		if va != nil && vb != nil && va.Runway == vb.Runway && trka.ArrivalAirport == trkb.ArrivalAirport {
			return false
		}

		if inCAInhibitFilter(trka) || inCAInhibitFilter(trkb) {
			return false
		}

		return math.NMDistance2LL(ra.Location, rb.Location) <= LateralMinimum &&
			math.Abs(ra.TransponderAltitude-rb.TransponderAltitude) <= VerticalMinimum-5 && /*small slop for fp error*/
			!sp.diverging(ctx, trka, trkb)
	}

	// Assume that the second one is the untracked one.
	mciConflict := func(callsigna, callsignb av.ADSBCallsign) bool {
		trka, oka := ctx.GetTrackByCallsign(callsigna)
		trkb, okb := ctx.GetTrackByCallsign(callsignb)
		if !oka || !okb {
			return false
		}
		ra, rb := sp.radarTrack(callsigna), sp.radarTrack(callsignb)
		if trka.IsAssociated() && trka.FlightPlan.DisableCA {
			return false
		}
		// No CA if we don't have proper mode-C altitude for both.
		if trka.IsAssociated() && trka.FlightPlan.InhibitModeCAltitudeDisplay {
			return false
		}
		if ra.Mode != av.TransponderModeAltitude || rb.Mode != av.TransponderModeAltitude {
			return false
		}

		// Is this beacon code suppressed for this aircraft?
		if trka.IsAssociated() && trka.FlightPlan.MCISuppressedCode == rb.Squawk {
			return false
		}

		// Quick outs before more expensive checks: using approximate
		// distance; don't bother if they're >10nm apart or have >5000'
		// vertical separation.
		if math.Abs(ra.TransponderAltitude-rb.TransponderAltitude) > 5000 ||
			math.NMLength2LL(math.Sub2f(ra.Location, rb.Location), nmPerLongitude) > 10 {
			return false
		}

		if inCAInhibitFilter(trka) || inCAInhibitFilter(trkb) {
			return false
		}

		return math.NMDistance2LL(ra.Location, rb.Location) <= 1.5 &&
			math.Abs(ra.TransponderAltitude-rb.TransponderAltitude) <= 500-5 && /*small slop for fp error*/
			!sp.diverging(ctx, trka, trkb)
	}

	// Remove ones that no longer exist
	sp.CAAircraft = util.FilterSliceInPlace(sp.CAAircraft, func(ca CAAircraft) bool {
		_, ok0 := tracked[ca.ADSBCallsigns[0]]
		_, ok1 := tracked[ca.ADSBCallsigns[1]]
		return ok0 && ok1
	})
	sp.MCIAircraft = util.FilterSliceInPlace(sp.MCIAircraft, func(ca CAAircraft) bool {
		_, ok0 := tracked[ca.ADSBCallsigns[0]]
		_, ok1 := untracked[ca.ADSBCallsigns[1]]
		return ok0 && ok1
	})

	// Remove ones that are no longer conflicting
	sp.CAAircraft = util.FilterSliceInPlace(sp.CAAircraft, func(ca CAAircraft) bool {
		return caConflict(ca.ADSBCallsigns[0], ca.ADSBCallsigns[1])
	})
	sp.MCIAircraft = util.FilterSliceInPlace(sp.MCIAircraft, func(ca CAAircraft) bool {
		return mciConflict(ca.ADSBCallsigns[0], ca.ADSBCallsigns[1])
	})

	// Add new conflicts; by appending we keep them sorted by when they
	// were first detected...
	for cs0 := range tracked {
		for cs1 := range tracked {
			if cs0 >= cs1 { // alphabetically-ordered callsign pair
				continue
			}
			if slices.ContainsFunc(sp.CAAircraft, func(ca CAAircraft) bool {
				return cs0 == ca.ADSBCallsigns[0] && cs1 == ca.ADSBCallsigns[1]
			}) {
				continue
			}
			if caConflict(cs0, cs1) {
				sp.CAAircraft = append(sp.CAAircraft, CAAircraft{
					ADSBCallsigns: [2]av.ADSBCallsign{cs0, cs1},
					SoundEnd:      ctx.InterpolatedSimTime.Add(AlertAudioDuration),
					Start:         ctx.InterpolatedSimTime,
				})
			}
		}

		for cs1 := range untracked {
			if slices.ContainsFunc(sp.MCIAircraft, func(ca CAAircraft) bool {
				return cs0 == ca.ADSBCallsigns[0] && cs1 == ca.ADSBCallsigns[1]
			}) {
				continue
			}
			if mciConflict(cs0, cs1) {
				sp.MCIAircraft = append(sp.MCIAircraft, CAAircraft{
					ADSBCallsigns: [2]av.ADSBCallsign{cs0, cs1},
					SoundEnd:      ctx.InterpolatedSimTime.Add(AlertAudioDuration),
					Start:         ctx.InterpolatedSimTime,
				})
			}
		}
	}
}

func (sp *Scope) diverging(ctx *scope.Context, a, b *sim.Track) bool {
	nmPerLongitude := ctx.NmPerLongitude
	magneticVariation := ctx.MagneticVariation

	sa, sb := sp.TrackState[a.ADSBCallsign], sp.TrackState[b.ADSBCallsign]

	pa := math.LL2NM(sa.track.Location, nmPerLongitude)
	da := math.LL2NM(sa.HeadingVector(nmPerLongitude, magneticVariation), nmPerLongitude)
	pb := math.LL2NM(sb.track.Location, nmPerLongitude)
	db := math.LL2NM(sb.HeadingVector(nmPerLongitude, magneticVariation), nmPerLongitude)

	pint, ok := math.LineLineIntersect(pa, math.Add2f(pa, da), pb, math.Add2f(pb, db))
	if !ok {
		// This generally happens at the start when we don't have a valid
		// track heading vector yet.
		return false
	}

	if math.Dot(da, math.Sub2f(pint, pa)) > 0 && math.Dot(db, math.Sub2f(pint, pb)) > 0 {
		// intersection is in front of one of them
		return false
	}

	// Intersection behind both; make sure headings are at least 15 degrees apart.
	return math.HeadingDifference(sa.TrackHeading(), sb.TrackHeading()) >= 15
}
