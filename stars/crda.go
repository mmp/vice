// stars/crda.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

type CRDAMode int

const (
	CRDAModeStagger = iota
	CRDAModeTie
)

// this is read-only, stored in Scope for convenience
type CRDAPair struct {
	av.CRDAPair
	Source  *av.CRDARegion
	Ghost   *av.CRDARegion
	Airport av.FAAAirportCode
	Index   int
}

type CRDARunwayState struct {
	Enabled                 bool
	Airport                 av.FAAAirportCode
	Region                  string
	LeaderLineDirection     *math.CardinalOrdinalDirection // nil -> unset
	DrawCourseLines         bool
	DrawQualificationRegion bool
}

// stores the per-preference set state for each CRDAPair
type CRDARunwayPairState struct {
	Enabled     bool
	Mode        CRDAMode
	SourceState CRDARunwayState
	GhostState  CRDARunwayState
}

func (c *CRDAPair) getRegionsString() string {
	return c.SourceRegion + "/" + c.GhostRegion
}

type GhostState int

const (
	GhostStateRegular = iota
	GhostStateSuppressed
	GhostStateForced
)

func (sp *Scope) drawCRDARegions(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	transforms.LoadLatLongViewingMatrices(cb)

	ps := sp.currentPrefs()
	drawRegion := func(region *av.CRDARegion, rwyState CRDARunwayState) {
		if rwyState.DrawCourseLines {
			courseLine := region.CourseLine(ctx.NmPerLongitude)
			ld := renderer.GetLinesDrawBuilder()
			cb.SetRGB(ps.Brightness.OtherTracks.ScaleRGB(sp.Colors.GhostDatablock))
			for k := 0; k+1 < len(courseLine); k++ {
				ld.AddLine(courseLine[k], courseLine[k+1])
			}

			ld.GenerateCommands(cb)
			renderer.ReturnLinesDrawBuilder(ld)
		}

		if rwyState.DrawQualificationRegion {
			poly := region.QualificationPolygon(ctx.NmPerLongitude)

			ld := renderer.GetLinesDrawBuilder()
			cb.SetRGB(ps.Brightness.OtherTracks.ScaleRGB(sp.Colors.GhostDatablock))
			polyF32 := make([][2]float32, len(poly))
			for k, p := range poly {
				polyF32[k] = p
			}
			ld.AddLineLoop(polyF32)

			ld.GenerateCommands(cb)
			renderer.ReturnLinesDrawBuilder(ld)
		}
	}
	for i, state := range ps.CRDA.RunwayPairState {
		drawRegion(sp.CRDAPairs[i].Source, state.SourceState)
		drawRegion(sp.CRDAPairs[i].Ghost, state.GhostState)
	}
}

func (sp *Scope) getGhostTracks(ctx *scope.Context) []*av.GhostTrack {
	var ghosts []*av.GhostTrack
	ps := sp.currentPrefs()
	nmPerLongitude := ctx.NmPerLongitude

	tryGhost := func(pair CRDAPair, src, ghost *av.CRDARegion,
		rwyState CRDARunwayState, defaultLeader math.CardinalOrdinalDirection,
		mode CRDAMode) {
		if !rwyState.Enabled {
			return
		}

		// Leader line direction comes from the scenario configuration, unless it
		// has been overridden for the runway via <multifunc>NL.
		leaderDirection := defaultLeader
		if rwyState.LeaderLineDirection != nil {
			leaderDirection = *rwyState.LeaderLineDirection
		}

		trackId := util.Select(mode == CRDAModeStagger, pair.StaggerSymbol, pair.TieSymbol)
		offset := util.Select(mode == CRDAModeTie, pair.TieOffset, float32(0))

		for _, trk := range sp.visibleTracks {
			if trk.IsUnassociated() {
				continue
			}
			state := sp.TrackState[trk.ADSBCallsign]

			force := state.Ghost.State == GhostStateForced || ps.CRDA.ForceAllGhosts
			heading := util.Select(state.HaveHeading(),
				float32(math.TrueToMagnetic(state.TrackHeading(), ctx.MagneticVariation)),
				float32(state.track.Heading))

			g := src.TryMakeGhost(state.track, heading, trk.FlightPlan.Scratchpad, force, offset,
				leaderDirection, nmPerLongitude, ghost)
			if g != nil {
				g.TrackId = trackId
				ghosts = append(ghosts, g)
			}
		}
	}

	for i, pairState := range ps.CRDA.RunwayPairState {
		if !pairState.Enabled {
			continue
		}
		pair := sp.CRDAPairs[i]
		tryGhost(pair, pair.Source, pair.Ghost, pairState.SourceState,
			pair.SourceLeaderDirection, pairState.Mode)
		// The ghost-side direction reverses the source/ghost roles for
		// controllers who want symmetric ghosting on the pair.
		tryGhost(pair, pair.Ghost, pair.Source, pairState.GhostState,
			pair.GhostLeaderDirection, pairState.Mode)
	}

	return ghosts
}

func (sp *Scope) drawGhosts(ctx *scope.Context, ghosts []*av.GhostTrack, transforms scope.Transformations,
	cb *renderer.CommandBuffer) {
	td := renderer.GetTextDrawBuilder()
	defer renderer.ReturnTextDrawBuilder(td)
	ld := renderer.GetColoredLinesDrawBuilder()
	defer renderer.ReturnColoredLinesDrawBuilder(ld)

	ps := sp.currentPrefs()
	brightness := ps.Brightness.OtherTracks
	color := brightness.ScaleRGB(sp.Colors.GhostDatablock)
	trackFont := sp.systemFont(ctx, ps.CharSize.PositionSymbols)
	trackStyle := renderer.TextStyle{Font: trackFont, Color: color, LineSpacing: 0}
	datablockFont := sp.systemFont(ctx, ps.CharSize.Datablocks)

	var strBuilder strings.Builder
	for _, ghost := range ghosts {
		state := sp.TrackState[ghost.ADSBCallsign]

		if state.Ghost.State == GhostStateSuppressed {
			continue
		}

		// The track is just the single character..
		pw := transforms.WindowFromLatLongP(ghost.Position)
		td.AddTextCentered(ghost.TrackId, pw, trackStyle)

		// Draw datablock
		db := sp.getGhostDatablock(ctx, ghost, color)
		pac := transforms.WindowFromLatLongP(ghost.Position)
		vll := sp.getLeaderLineVector(ctx, ghost.LeaderLineDirection)
		pll := math.Add2f(pac, vll)

		halfSeconds := time.Now().UnixMilli() / 500
		clockPhase := ctx.FacilityAdaptation.CurrentDatablockClockPhase(time.Now())
		db.draw(td, pll, datablockFont, &strBuilder, brightness, ghost.LeaderLineDirection, clockPhase, halfSeconds)

		// Leader line
		ld.AddLine(pac, math.Add2f(pac, vll), color)
	}

	transforms.LoadWindowViewingMatrices(cb)
	td.GenerateCommands(cb)
	ld.GenerateCommands(cb)
}

// trackInCRDARegion checks if a track is inside any enabled CRDA region.
func trackInCRDARegion(sp *Scope, ctx *scope.Context, trk *sim.Track) bool {
	ps := sp.currentPrefs()
	state := sp.TrackState[trk.ADSBCallsign]

	for i, pairState := range ps.CRDA.RunwayPairState {
		if !pairState.Enabled {
			continue
		}
		pair := sp.CRDAPairs[i]
		for _, rs := range []struct {
			region *av.CRDARegion
			state  CRDARunwayState
		}{
			{pair.Source, pairState.SourceState},
			{pair.Ghost, pairState.GhostState},
		} {
			if !rs.state.Enabled {
				continue
			}
			if lat, _ := rs.region.Inside(state.track.Location, state.track.TrueAltitude,
				ctx.NmPerLongitude); lat {
				return true
			}
		}
	}
	return false
}
