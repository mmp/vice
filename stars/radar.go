// stars/radar.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"sort"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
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

func (sp *Scope) radarLocation(radarSites map[string]*av.RadarSite) math.Point2LL {
	if len(radarSites) == 0 {
		return math.Point2LL{0, 0}
	}

	ps := sp.currentPrefs()
	if site, ok := radarSites[ps.RadarSiteSelected]; ps.RadarSiteSelected != "" && ok {
		return site.Position.LatLong()
	}

	return math.Point2LL{0, 0}
}

func (sp *Scope) updateVisibleTracks(ctx *scope.Context) {
	sp.visibleTracks = sp.visibleTracks[:0]

	ps := sp.currentPrefs()
	single := sp.radarMode(ctx.FacilityAdaptation.RadarSites) == RadarModeSingle

	for _, trk := range ctx.Client.State.Tracks {
		visible := false
		state := sp.TrackState[trk.ADSBCallsign]

		if trk.IsUnsupportedDB() || trk.IsCoasting() {
			// The tracker, not a radar, places them.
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
		if single {
			if prefs.RadarSiteSelected != id {
				continue
			}
		}

		if p, s, dist := site.CheckVisibility(pos, alt); p || s {
			primary = primary || p
			secondary = secondary || s
			distance = min(distance, dist)
		}
	}

	return
}

// Target extent symbol dimensions for the single sensor slant range view.
// These are the default adaptation values in the DMS Target Extent Symbols
// window (DMS 4.12.2, Figure 4-70, Figure 4-71, Table 4-61).
const (
	searchRangeExtentNM       = 5. / 32
	beaconRangeExtentNM       = 1. / 32
	beaconRangeOffsetNM       = 3. / 32
	beaconAzimuthExtentFactor = 2
	positionSymbolOffsetNM    = 6. / 32
	// The minimum azimuth extent is in feet per nm of the display range.
	minAzimuthExtentFeetPerNM = 75
	acpsPerScan               = 4096
)

// searchAzimuthExtentACPs gives the search target azimuth extent at 10 nm
// steps of range from the radar; the extent at ranges in between is
// interpolated.
var searchAzimuthExtentACPs = [...]float32{28, 28, 19, 16, 12, 11, 9}

// searchAzimuthExtentNM returns the tangential width of the search target
// extent symbol for a target rangeNM from the radar on a scope with the
// given display range.
func searchAzimuthExtentNM(rangeNM, displayRangeNM float32) float32 {
	a := searchAzimuthExtentACPs[:]
	i := math.Clamp(int(rangeNM/10), 0, len(a)-2)
	acps := math.Lerp(math.Clamp(rangeNM/10-float32(i), 0, 1), a[i], a[i+1])
	width := rangeNM * acps * 2 * math.Pi / acpsPerScan
	return max(width, minAzimuthExtentFeetPerNM*displayRangeNM*math.FeetToNauticalMiles)
}

// drawTargetExtents draws the search and beacon target extent symbols for
// a track seen by the given radar site; the beacon extent is beyond the
// search extent, away from the radar. It returns the window-space offset
// from the track's location to its position symbol, which is also away
// from the radar when an extent symbol is shown (2.11, Table 2-10 note 5).
func (sp *Scope) drawTargetExtents(ctx *scope.Context, transforms scope.Transformations, site *av.RadarSite,
	rt av.RadarTrack, trid *renderer.ColoredTrianglesDrawBuilder) [2]float32 {
	ps := sp.currentPrefs()
	primary, secondary, dist := site.CheckVisibility(rt.Location, int(rt.TrueAltitude))
	search := primary
	beacon := (primary || secondary) && rt.Mode != av.TransponderModeStandby
	if !search && !beacon {
		return [2]float32{}
	}

	h := float32(math.TrueToMagnetic(math.Heading2LL(site.Position.Point2LL, rt.Location), ctx.MagneticVariation))
	rot := math.Rotator2f(h)
	radial, tangent := rot([2]float32{0, 1}), rot([2]float32{1, 0})
	pxPerNM := 1 / transforms.PixelDistanceNM(ctx.NmPerLongitude)
	pw := transforms.WindowFromLatLongP(rt.Location)

	// Rectangles are at least a pixel on a side so that they don't vanish
	// at large display ranges.
	addRect := func(offsetNM, rangeNM, azimuthNM float32, color renderer.RGB) {
		c := math.Add2f(pw, math.Scale2f(radial, offsetNM*pxPerNM))
		r := math.Scale2f(radial, max(rangeNM*pxPerNM, ctx.DrawPixelScale)/2)
		t := math.Scale2f(tangent, max(azimuthNM*pxPerNM, ctx.DrawPixelScale)/2)
		trid.AddQuad(transforms.LatLongFromWindowP(math.Sub2f(math.Sub2f(c, r), t)),
			transforms.LatLongFromWindowP(math.Add2f(math.Sub2f(c, r), t)),
			transforms.LatLongFromWindowP(math.Add2f(math.Add2f(c, r), t)),
			transforms.LatLongFromWindowP(math.Sub2f(math.Add2f(c, r), t)), color)
	}

	azimuthNM := searchAzimuthExtentNM(dist, ps.Range)
	if beacon && ps.Brightness.BeaconSymbols > 0 {
		addRect(beaconRangeOffsetNM, beaconRangeExtentNM, azimuthNM*beaconAzimuthExtentFactor,
			ps.Brightness.BeaconSymbols.ScaleRGB(sp.Colors.BeaconTargetExtent))
	}
	if search && ps.Brightness.PrimarySymbols > 0 {
		addRect(0, searchRangeExtentNM, azimuthNM, ps.Brightness.PrimarySymbols.ScaleRGB(sp.Colors.TrackGeometry))
	}

	return math.Scale2f(radial, positionSymbolOffsetNM*pxPerNM)
}
