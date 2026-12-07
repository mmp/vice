// stars/radar.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"sort"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scope"
)

const (
	RadarModeSingle = iota
	RadarModeMulti
	RadarModeFused
)

func (sp *Scope) radarMode(radarSites map[string]*av.RadarSite) int {
	if len(radarSites) == 0 {
		// Straight-up fused mode if none are specified.
		return RadarModeFused
	}

	ps := sp.currentPrefs()
	if _, ok := radarSites[ps.RadarSiteSelected]; ps.RadarSiteSelected != "" && ok {
		return RadarModeSingle
	} else if ps.FusedRadarMode {
		return RadarModeFused
	} else {
		return RadarModeMulti
	}
}

func (sp *Scope) updateVisibleTracks(ctx *scope.Context) {
	sp.visibleTracks = sp.visibleTracks[:0]

	ps := sp.currentPrefs()
	single := sp.radarMode(ctx.FacilityAdaptation.RadarSites) == RadarModeSingle

	for _, trk := range ctx.Client.State.Tracks {
		visible := false
		state := sp.TrackState[trk.ADSBCallsign]

		if trk.IsUnsupportedDB() {
			visible = true
		} else if sp.radarMode(ctx.FacilityAdaptation.RadarSites) == RadarModeFused {
			// If it hasn't been culled server-side due to e.g. the surface tracking filters,
			// we can see it.
			visible = true
		} else {
			// Otherwise see if any of the radars can see it
			for id, site := range ctx.FacilityAdaptation.RadarSites {
				if single && ps.RadarSiteSelected != id {
					continue
				}

				if p, s, _ := site.CheckVisibility(trk.Location, int(trk.TrueAltitude)); p || s {
					visible = true
				}
			}
		}

		if visible {
			sp.visibleTracks = append(sp.visibleTracks, *trk)

			// Is this the first we've seen it?
			if state.FirstRadarTrackTime.IsZero() {
				state.FirstRadarTrackTime = ctx.InterpolatedSimTime
			}
		}
	}

	// Per-aircraft stuff: tracks, datablocks, vector lines, range rings, ...
	// Sort the aircraft so that they are always drawn in the same order
	// (go's map iterator randomization otherwise randomizes the order,
	// which can cause shimmering when datablocks overlap (especially if
	// one is selected). We'll go with alphabetical by callsign, with the
	// selected aircraft, if any, always drawn last.
	sort.Slice(sp.visibleTracks, func(i, j int) bool {
		return sp.visibleTracks[i].ADSBCallsign < sp.visibleTracks[j].ADSBCallsign
	})
}

func (sp *Scope) radarSiteId(radarSites map[string]*av.RadarSite) string {
	switch sp.radarMode(radarSites) {
	case RadarModeSingle:
		return sp.currentPrefs().RadarSiteSelected
	case RadarModeMulti:
		return "MULTI"
	case RadarModeFused:
		return "FUSED"
	default:
		return "UNKNOWN"
	}
}

func (sp *Scope) setRadarModeMulti() {
	ps := sp.currentPrefs()

	ps.RadarSiteSelected = ""
	if ps.FusedRadarMode {
		sp.discardTracks = true
		ps.FusedRadarMode = false
	}
}

func (sp *Scope) setRadarModeFused() {
	ps := sp.currentPrefs()

	ps.RadarSiteSelected = ""
	if !ps.FusedRadarMode {
		ps.FusedRadarMode = true
		sp.discardTracks = true
	}
}

func (sp *Scope) radarVisibility(radarSites map[string]*av.RadarSite, pos math.Point2LL, alt int) (primary, secondary bool, distance float32) {
	prefs := sp.currentPrefs()
	distance = 1e30
	single := sp.radarMode(radarSites) == RadarModeSingle
	for id, site := range radarSites {
		if single && prefs.RadarSiteSelected != id {
			continue
		}

		if p, s, dist := site.CheckVisibility(pos, alt); p || s {
			primary = primary || p
			secondary = secondary || s
			distance = min(distance, dist)
		}
	}

	return
}
