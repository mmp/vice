// stars/track.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

type TrackState struct {
	// Independently of the track history, we store the most recent track
	// from the sensor as well as the previous one. This gives us the
	// freshest possible information for things like calculating headings,
	// rates of altitude change, etc.
	track             av.RadarTrack
	trackTime         sim.Time
	previousTrack     av.RadarTrack
	previousTrackTime sim.Time

	// Radar track history is maintained with a ring buffer where
	// historyTracksIndex is the index of the next track to be written.
	// (Thus, historyTracksIndex==0 implies that there are no tracks.)
	// Changing to/from FUSED mode causes tracksIndex to be reset, thus
	// discarding previous tracks.
	historyTracks      [10]av.RadarTrack
	historyTracksIndex int

	FullLDBEndTime           sim.Time // If the LDB displays the groundspeed. When to stop
	DisplayRequestedAltitude *bool    // nil if unspecified

	IsSelected bool // middle click

	// We handed it off, the other controller accepted it, we haven't yet
	// slewed to make it a PDB.
	DisplayFDB bool

	// Hold for release aircraft released and deleted from the coordination
	// list by the controller.
	ReleaseDeleted bool

	// Only drawn if non-zero
	JRingRadius    float32
	ConeLength     float32
	DisplayTPASize *bool // unspecified->system default if nil

	DisplayATPAMonitor        *bool // unspecified->system default if nil
	DisplayATPAWarnAlert      *bool // unspecified->system default if nil
	IntrailDistance           float32
	InhibitDisplayInTrailDist bool
	ATPAStatus                ATPAStatus
	MinimumMIT                float32
	ATPALeadAircraftCallsign  av.ADSBCallsign
	DrawATPAGraphics          bool

	POFlashingEndTime sim.Time
	UNFlashingEndTime sim.Time
	IFFlashing        bool // Will continue to flash unless slewed or a successful handoff

	SuspendedShowAltitudeEndTime sim.Time

	AcceptedHandoffSector     string
	AcceptedHandoffDisplayEnd sim.Time

	// These are only set if a leader line direction was specified for this
	// aircraft individually:
	LeaderLineDirection *math.CardinalOrdinalDirection
	UseGlobalLeaderLine bool

	Ghost struct {
		PartialDatablock bool
		State            GhostState
	}

	DisplayLDBBeaconCode bool
	DisplayPTL           bool

	MSAW             bool // minimum safe altitude warning
	MSAWStart        sim.Time
	InhibitMSAW      bool // only applies if in an alert. clear when alert is over?
	MSAWAcknowledged bool
	MSAWSoundEnd     sim.Time

	SPCAlert        bool
	SPCAcknowledged bool
	SPCSoundEnd     sim.Time

	MissingFlightPlanAcknowledged bool

	// record the code when it was ack'ed so that if it happens again with
	// a different code, we get a flashing DB in the datablock.
	DBAcknowledged av.Squawk

	FirstRadarTrackTime sim.Time

	EnteredOurAirspace  bool
	OutsideAirspace     bool
	OutsideAirspaceAlts [][2]int

	OutboundHandoffAccepted bool
	OutboundHandoffFlashEnd sim.Time

	RDIndicatorEnd sim.Time

	// Set when the user enters a command to clear the primary scratchpad,
	// but it is already empty. (In turn, this causes the exit
	// fix/destination airport and the like to no longer be displayed, when
	// it is adapted to be shown in the FDB.)
	ClearedScratchpadAlternate bool

	// This is a little messy: we maintain maps from callsign->sector id
	// for pointouts that track the global state of them. Here we track
	// just inbound pointouts to the current controller so that the first
	// click acks a point out but leaves it yellow and a second clears it
	// entirely.
	PointOutAcknowledged bool
	ForceQL              bool
	InQLRegion           bool

	// Unreasonable Mode-C
	UnreasonableModeC       bool
	ConsecutiveNormalTracks int

	// This is for [FLT DATA][SLEW] of an unowned FDB in which case it only
	// applies locally; for owned tracks, the flight plan is modified so it
	// applies globally.
	InhibitACTypeDisplay      *bool
	ForceACTypeDisplayEndTime sim.Time

	// Draw the datablock in yellow (until cleared); currently only used for
	// [MF]Y[SLEW] quick flight plans
	DatablockAlert bool
}

const (
	FPMThreshold = 8400
)

func (ts *TrackState) TrackDeltaAltitude() int {
	if ts.previousTrack.Location.IsZero() {
		// No previous track
		return 0
	}
	return int(ts.track.TransponderAltitude - ts.previousTrack.TransponderAltitude)
}

func (ts *TrackState) HaveHeading() bool {
	return !ts.previousTrack.Location.IsZero()
}

// Note that the vector returned by HeadingVector() is along the aircraft's
// extrapolated path.  Thus, it includes the effect of wind.  The returned
// vector is scaled so that it represents where it is expected to be one
// minute in the future.
func (ts *TrackState) HeadingVector(nmPerLongitude, magneticVariation float32) math.Point2LL {
	if !ts.HaveHeading() {
		return math.Point2LL{}
	}

	p0 := math.LL2NM(ts.track.Location, nmPerLongitude)
	p1 := math.LL2NM(ts.previousTrack.Location, nmPerLongitude)
	v := math.Sub2LL(p0, p1)
	v = math.Normalize2f(v)
	// v's length should be groundspeed / 60 nm.
	v = math.Scale2f(v, float32(ts.track.Groundspeed)/60) // hours to minutes
	return math.NM2LL(v, nmPerLongitude)
}

func (ts *TrackState) TrackHeading() math.TrueHeading {
	if !ts.HaveHeading() {
		return 0
	}
	return math.Heading2LL(ts.previousTrack.Location, ts.track.Location)
}

// radarTrack returns the most recent radar sample of the aircraft with the
// given callsign.
func (sp *Scope) radarTrack(callsign av.ADSBCallsign) av.RadarTrack {
	return sp.TrackState[callsign].track
}

func (sp *Scope) trackStateForACID(ctx *scope.Context, acid sim.ACID) (*TrackState, bool) {
	// Figure out the ADSB callsign for this ACID.
	for _, trk := range sp.visibleTracks {
		if trk.IsAssociated() && trk.FlightPlan.ACID == acid {
			s, ok := sp.TrackState[trk.ADSBCallsign]
			return s, ok
		}
	}
	return nil, false
}

func (sp *Scope) processEvents(ctx *scope.Context) {
	for i := range ctx.Client.State.ATIS {
		if sp.LastATIS[i] != ctx.Client.State.ATIS[i] || sp.LastGIText[i] != ctx.Client.State.GIText[i] {
			// Don't flash the controller's own edit when its RPC response or the
			// next world update brings the shared state back to this pane.
			if pending := sp.pendingATISGITextUpdate[i]; pending.Valid &&
				pending.ExpectedATIS == ctx.Client.State.ATIS[i] &&
				pending.ExpectedGIText == ctx.Client.State.GIText[i] {
				sp.FlashATIS[i] = false
				sp.clearPendingATISGITextUpdate(i)
			} else {
				sp.FlashATIS[i] = ctx.FacilityAdaptation.Lists.SSA.FlashOnATISUpdate
			}
			sp.LastATIS[i] = ctx.Client.State.ATIS[i]
			sp.LastGIText[i] = ctx.Client.State.GIText[i]
		}
	}

	// First handle changes in sim.State.Tracks
	for _, trk := range ctx.Client.State.Tracks {
		if _, ok := sp.TrackState[trk.ADSBCallsign]; !ok {
			// First we've seen it; create the *AircraftState for it
			sa := &TrackState{}
			if trk.IsAssociated() {
				sa.UseGlobalLeaderLine = trk.FlightPlan.GlobalLeaderLineDirection != nil
			}

			sp.TrackState[trk.ADSBCallsign] = sa
		}

		state := sp.TrackState[trk.ADSBCallsign]
		if ok, _ := state.track.Squawk.IsSPC(); ok && !state.SPCAlert {
			// First we've seen it squawking the SPC
			state.SPCAlert = true
			state.SPCAcknowledged = false
			state.SPCSoundEnd = ctx.InterpolatedSimTime.Add(AlertAudioDuration)
		}
	}

	// Unsupported DBs also get state, but there's less to it
	for _, fp := range ctx.Client.State.UnassociatedFlightPlans {
		if fp.Location.IsZero() {
			continue
		}
		callsign := av.ADSBCallsign("__" + string(fp.ACID)) // fake callsign to identify for state
		if _, ok := sp.TrackState[callsign]; !ok {
			sp.TrackState[callsign] = &TrackState{}
		}
	}

	// See if any aircraft we have state for have been removed
	for callsign := range sp.TrackState {
		// For all tracks (including "__" prefixed fake tracks for unsupported DBs),
		// delete TrackState if the track no longer exists in State.Tracks
		if _, ok := ctx.GetTrackByCallsign(callsign); !ok {
			delete(sp.TrackState, callsign)
		}
	}

	// Look for duplicate beacon codes
	sp.DuplicateBeacons = make(map[av.Squawk]any)
	beaconCount := make(map[av.Squawk]int)
	for _, trk := range ctx.Client.State.Tracks {
		state := sp.TrackState[trk.ADSBCallsign]
		if state.trackTime.IsZero() {
			// The radar hasn't reported its code yet.
			continue
		}
		sq := state.track.Squawk
		// Don't count SPC or VFR as duplicates.
		if sq == 0o1200 {
			continue
		}
		if ok, _ := av.SquawkIsSPC(sq); ok {
			continue
		}

		beaconCount[sq] = beaconCount[sq] + 1
		if beaconCount[sq] > 1 {
			sp.DuplicateBeacons[sq] = nil
		}
	}

	// Filter out any removed aircraft from the CA and MCI lists
	sp.CAAircraft = util.FilterSliceInPlace(sp.CAAircraft, func(ca CAAircraft) bool {
		_, a := ctx.GetTrackByCallsign(ca.ADSBCallsigns[0])
		_, b := ctx.GetTrackByCallsign(ca.ADSBCallsigns[1])
		return a && b
	})
	sp.MCIAircraft = util.FilterSliceInPlace(sp.MCIAircraft, func(ca CAAircraft) bool {
		_, a := ctx.GetTrackByCallsign(ca.ADSBCallsigns[0])
		_, b := ctx.GetTrackByCallsign(ca.ADSBCallsigns[1])
		return a && b
	})

	// In the following, note that we may see events that refer to aircraft
	// that no longer exist (e.g., due to deletion). Thus, this is a case
	// where we have to check our accesses to the sp.Aircraft map and not
	// crash if we don't find an entry for an aircraft we have an event
	// for.
	for _, event := range ctx.Events {
		switch event.Type {
		// Pending point outs are in the flight plan; the events only drive
		// what the originator and receiver see once one is resolved. The
		// event's controllers are swapped relative to the original point
		// out: ToController is its originator.
		case sim.AcknowledgedPointOutEvent:
			if state, ok := sp.trackStateForACID(ctx, event.ACID); ok {
				if ctx.UserControlsPosition(event.ToController) {
					state.POFlashingEndTime = ctx.InterpolatedSimTime.Add(5 * time.Second)
				} else if ctx.UserControlsPosition(event.FromController) {
					state.PointOutAcknowledged = true
				}
			}

		case sim.RejectedPointOutEvent:
			if ctx.UserControlsPosition(event.ToController) {
				sp.RejectedPointOuts[event.ACID] = nil
				if state, ok := sp.trackStateForACID(ctx, event.ACID); ok {
					state.UNFlashingEndTime = ctx.InterpolatedSimTime.Add(5 * time.Second)
				}
			}

		case sim.FlightPlanAssociatedEvent:
			if fp := ctx.Client.State.GetFlightPlanForACID(event.ACID); fp != nil {
				if ctx.UserOwnsFlightPlan(fp) {
					if state, ok := sp.trackStateForACID(ctx, event.ACID); ok {
						state.DisplayFDB = true

						if fp.QuickFlightPlan {
							state.DatablockAlert = true // display in yellow until slewed
						}
					}
				}
			}

		case sim.OfferedHandoffEvent:
			if ctx.UserControlsPosition(event.ToController) {
				sp.playOnce(ctx.Platform, AudioInboundHandoff)
			}

		case sim.AcceptedHandoffEvent, sim.AcceptedRedirectedHandoffEvent:
			if state, ok := sp.trackStateForACID(ctx, event.ACID); ok {
				outbound := ctx.UserControlsPosition(event.FromController) && !ctx.UserControlsPosition(event.ToController)
				inbound := !ctx.UserControlsPosition(event.FromController) && ctx.UserControlsPosition(event.ToController)
				if outbound {
					sp.playOnce(ctx.Platform, AudioHandoffAccepted)
					retainFormerOwnerFDB(ctx, state)

					if event.Type == sim.AcceptedRedirectedHandoffEvent {
						state.RDIndicatorEnd = ctx.InterpolatedSimTime.Add(30 * time.Second)
					}
				}
				if event.Type == sim.AcceptedRedirectedHandoffEvent && ctx.UserWasRedirector(event.Redirectors) &&
					!ctx.UserControlsPosition(event.ToController) {
					// 5.1.3: at the redirecting position(s), the track
					// retains its FDB (in the unowned color) after acceptance.
					state.DisplayFDB = true
				}
				if outbound || inbound {
					otherPos := util.Select(outbound, event.ToController, event.FromController)
					if otherCtrl := ctx.GetResolvedController(otherPos); otherCtrl != nil && otherCtrl.IsExternal() {
						state.AcceptedHandoffSector = string(otherPos)
						dur := time.Duration(ctx.FacilityAdaptation.Datablocks.FDB.SectorDisplayDuration) * time.Second
						state.AcceptedHandoffDisplayEnd = ctx.InterpolatedSimTime.Add(dur)
					}
				}
			}

		case sim.SetGlobalLeaderLineEvent:
			if fp := ctx.Client.State.GetFlightPlanForACID(event.ACID); fp != nil {
				if state, ok := sp.trackStateForACID(ctx, event.ACID); ok {
					state.UseGlobalLeaderLine = fp.GlobalLeaderLineDirection != nil
				}
			}

		case sim.ForceQLEvent:
			if ctx.UserControlsPosition(event.ToController) {
				if sp.ForceQLACIDs == nil {
					sp.ForceQLACIDs = make(map[sim.ACID]any)
				}
				sp.ForceQLACIDs[event.ACID] = nil
			}

		case sim.TransferRejectedEvent:
			if state, ok := sp.trackStateForACID(ctx, event.ACID); ok {
				state.IFFlashing = true
				ctx.Client.CancelHandoff(event.ACID, func(err error) { sp.displayError(err, ctx, "") })
			}

		case sim.TransferAcceptedEvent:
			if state, ok := sp.trackStateForACID(ctx, event.ACID); ok {
				state.IFFlashing = false
				// The manual does not say what the former owner sees after
				// an automatic transfer of control. The nearest rule, for a
				// change of owner by a non-owner (5.6.17), keeps the FDB.
				// So it is shown as an accepted handoff, but without the
				// accept sound, because the controller did not start it.
				if ctx.UserControlsPosition(event.FromController) && !ctx.UserControlsPosition(event.ToController) {
					retainFormerOwnerFDB(ctx, state)
				}
			}
		}
	}
}

// retainFormerOwnerFDB has the former owner's FDB blink and then remain in
// the owned color until the controller slews it (5.1.3).
func retainFormerOwnerFDB(ctx *scope.Context, state *TrackState) {
	state.OutboundHandoffAccepted = true
	dur := time.Duration(ctx.FacilityAdaptation.Datablocks.FDB.AcceptFlashDuration) * time.Second
	state.OutboundHandoffFlashEnd = ctx.InterpolatedSimTime.Add(dur)
	state.DisplayFDB = true
}

func (sp *Scope) isQuicklooked(ctx *scope.Context, trk sim.Track) bool {
	if trk.IsUnassociated() {
		return false
	}

	if sp.currentPrefs().QuickLookAll {
		return true
	}
	if _, ok := sp.ForceQLACIDs[trk.FlightPlan.ACID]; ok {
		return true
	}

	// Quick Look Positions - use OwningTCW to determine which tracks to show.
	_, ok := sp.currentPrefs().QuickLookTCPs[string(ctx.PrimaryTCPForTCW(trk.FlightPlan.OwningTCW))]
	return ok
}

func (sp *Scope) updateRadarTracks(ctx *scope.Context) {
	const RadarSweepTime = 4800
	// FIXME: all aircraft radar tracks are updated at the same time.
	fa := ctx.Client.State.FacilityAdaptation
	appliedSimTime := ctx.Client.State.SimTime
	interval := util.Select(sp.radarMode(fa.RadarSites) == RadarModeFused, 1*time.Second, 5*time.Second)
	single := sp.radarMode(fa.RadarSites) == RadarModeSingle
	if !single && appliedSimTime.Sub(sp.lastTrackUpdate) < interval {
		// A track that has just become visible gets its first sample
		// immediately rather than waiting for the next radar update.
		for _, trk := range sp.visibleTracks {
			if state := sp.TrackState[trk.ADSBCallsign]; state.trackTime.IsZero() {
				state.track = trk.RadarTrack
				state.trackTime = appliedSimTime
			}
		}
		return
	}
	sp.lastTrackUpdate = appliedSimTime
	var visibleTracks []sim.Track
	if single {
		radarLocation := sp.radarLocation(fa.RadarSites)
		sweepStart := sp.lastSweepAzimuth
		elapsed := appliedSimTime.Time().Sub(sp.lastSweepTime)
		sp.lastSweepTime = appliedSimTime.Time()
		sweepDegrees := 360.0 * (float32(elapsed.Milliseconds()) / RadarSweepTime)
		if sweepDegrees == 0 {
			return
		}
		sweepEnd := math.Mod(sweepStart+sweepDegrees, 360.0)
		sp.lastSweepAzimuth = sweepEnd
		passedNorth := sweepEnd < sweepStart
		for _, trk := range sp.visibleTracks {
			state := sp.TrackState[trk.ADSBCallsign]
			pos := state.track.Location
			azimuth := float32(math.Heading2LL(radarLocation, pos))
			// If we pass through north on the sweep, the slice will be inverted, so uninvert it
			if (passedNorth && ((azimuth >= 0 && azimuth < sweepEnd) ||
				(azimuth >= sweepStart && azimuth < 360))) ||
				(!passedNorth && azimuth >= sweepStart && azimuth < sweepEnd) {
				visibleTracks = append(visibleTracks, trk)
			}
		}
	} else {
		visibleTracks = sp.visibleTracks
	}

	for _, trk := range visibleTracks {
		state := sp.TrackState[trk.ADSBCallsign]

		if trk.DepartedHere && trk.IsTentative && !state.trackTime.IsZero() {
			// Get the first track for tentative tracks but then don't
			// update any further until it's no longer tentative.
			continue
		}

		// If the aircraft has not moved at all since the last radar track update,
		// use the previous one for calculating their trajectory
		if state.track.Location == trk.RadarTrack.Location {
			state.track.Location = state.previousTrack.Location
		}
		state.previousTrack = state.track
		state.previousTrackTime = state.trackTime
		state.track = trk.RadarTrack
		state.trackTime = appliedSimTime

		sp.checkUnreasonableModeC(state)
	}

	// Check quicklook regions
	sp.updateQuicklookRegionTracks(ctx)

	// Update low altitude alerts now that we have updated tracks
	sp.updateMSAWs(ctx)

	sp.updateOutsideAirspace(ctx)

	// History tracks are updated after a radar track update, only if
	// H_RATE seconds have elapsed (4-94).
	ps := sp.currentPrefs()
	if appliedSimTime.Sub(sp.lastHistoryTrackUpdate).Seconds() >= float64(ps.RadarTrackHistoryRate) {
		sp.lastHistoryTrackUpdate = appliedSimTime
		for _, trk := range sp.visibleTracks { // We only get radar tracks for visible aircraft
			state := sp.TrackState[trk.ADSBCallsign]
			if trk.IsTentative || trk.IsCoasting() {
				// No history tracks for tentative or coasting tracks (4.14)
				continue
			}
			if trk.DepartedHere && !trk.IsTentative && state.previousTrackTime.IsZero() {
				// First tick after it's no longer tentative. Don't update history with the tentative track.
				continue
			}

			idx := state.historyTracksIndex % len(state.historyTracks)
			state.historyTracks[idx] = state.track
			state.historyTracksIndex++
		}
	}

	sp.updateCAAircraft(ctx)
	sp.updateInTrailDistance(ctx)
}

func (sp *Scope) updateQuicklookRegionTracks(ctx *scope.Context) {
	ps := sp.currentPrefs()
	fa := ctx.Client.State.FacilityAdaptation

	qlfilt := util.FilterSlice(fa.Filters.Quicklook,
		func(f sim.QuicklookRegion) bool {
			_, disabled := ps.DisabledQLRegions[f.Id]
			return !disabled
		})
	userPositions := ctx.Client.State.GetPositionsForTCW(ctx.UserTCW)
	for _, trk := range sp.visibleTracks {
		state := sp.TrackState[trk.ADSBCallsign]

		if trk.IsUnassociated() {
			continue
		}

		fp := trk.FlightPlan
		acType := ""
		if fp != nil {
			acType = fp.AircraftType
		}
		inRegion := slices.ContainsFunc(qlfilt,
			func(f sim.QuicklookRegion) bool {
				return f.Match(state.track.Location, int(state.track.TransponderAltitude),
					fp, userPositions, acType, fa.SignificantPoints)
			})

		if inRegion && !state.InQLRegion {
			// Entry: track just entered a quicklook region.
			state.DisplayFDB = true
			state.InQLRegion = true
		} else if !inRegion && state.InQLRegion {
			// Exit: track just left a quicklook region.
			// Don't clear DisplayFDB if it's being maintained by the
			// outbound handoff acceptance logic.
			if !state.OutboundHandoffAccepted {
				state.DisplayFDB = false
			}
			state.InQLRegion = false
		}
	}
}

func (sp *Scope) checkUnreasonableModeC(state *TrackState) {
	if state.track.Mode != av.TransponderModeAltitude || state.track.TransponderAltitude == 0 ||
		state.previousTrack.TransponderAltitude == 0 {
		state.UnreasonableModeC = false
		state.ConsecutiveNormalTracks = 0
		return
	}

	deltaAlt := state.previousTrack.TransponderAltitude - state.track.TransponderAltitude
	deltaMinutes := state.previousTrackTime.Sub(state.trackTime).Minutes()

	if deltaMinutes == 0 {
		return
	}

	rate := math.Abs(deltaAlt / float32(deltaMinutes))
	if rate > FPMThreshold {
		state.UnreasonableModeC = true
		state.ConsecutiveNormalTracks = 0
	} else if state.UnreasonableModeC {
		state.ConsecutiveNormalTracks++
		if state.ConsecutiveNormalTracks >= 5 {
			state.UnreasonableModeC = false
			state.ConsecutiveNormalTracks = 0
		}
	}
}

func (sp *Scope) drawTracks(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	td := renderer.GetTextDrawBuilder()
	defer renderer.ReturnTextDrawBuilder(td)
	trackBuilder := renderer.GetColoredTrianglesDrawBuilder()
	defer renderer.ReturnColoredTrianglesDrawBuilder(trackBuilder)
	ld := renderer.GetColoredLinesDrawBuilder()
	defer renderer.ReturnColoredLinesDrawBuilder(ld)
	trid := renderer.GetColoredTrianglesDrawBuilder()
	defer renderer.ReturnColoredTrianglesDrawBuilder(trid)

	// Update cached command buffers for tracks
	sp.fusedTrackVertices = getTrackVertices(ctx, sp.getTrackSize(ctx, transforms))

	processTrack := func(trk sim.Track) {
		state := sp.TrackState[trk.ADSBCallsign]

		positionSymbol := sp.trackPositionSymbol(ctx, trk, state)
		sp.drawTrack(trk, state, ctx, transforms, positionSymbol, trackBuilder, ld, trid, td)
	}

	// Draw in three passes so that the user's own tracks end up on top:
	// unassociated first, then other controllers' tracks, then tracks owned
	// by the user's TCW last.
	for _, trk := range sp.visibleTracks {
		if trk.IsUnassociated() {
			processTrack(trk)
		}
	}
	for _, trk := range sp.visibleTracks {
		if trk.IsAssociated() && !ctx.UserOwnsFlightPlan(trk.FlightPlan) {
			processTrack(trk)
		}
	}
	for _, trk := range sp.visibleTracks {
		if trk.IsAssociated() && ctx.UserOwnsFlightPlan(trk.FlightPlan) {
			processTrack(trk)
		}
	}

	transforms.LoadWindowViewingMatrices(cb)
	trackBuilder.GenerateCommands(cb)

	transforms.LoadLatLongViewingMatrices(cb)
	trid.GenerateCommands(cb)
	cb.LineWidth(1, ctx.DPIScale)
	ld.GenerateCommands(cb)

	transforms.LoadWindowViewingMatrices(cb)
	td.GenerateCommands(cb)
}

func (sp *Scope) beaconCodeSelected(code av.Squawk) bool {
	ps := sp.currentPrefs()
	for _, c := range ps.SelectedBeacons {
		if c <= 0o77 && c == code/0o100 {
			// check the entire code bank
			return true
		} else if c == code {
			return true
		}
	}
	return false
}

// trackPositionSymbol returns the symbol that is drawn at the track's
// position.
func (sp *Scope) trackPositionSymbol(ctx *scope.Context, trk sim.Track, state *TrackState) string {
	if trk.IsUnassociated() {
		rt := state.track
		if rt.Mode == av.TransponderModeStandby {
			return util.Select(sp.currentPrefs().InhibitPositionSymOnUnassociatedPrimary,
				" ", string(rune(140))) // diamond
		}

		modeC := rt.Mode == av.TransponderModeAltitude
		if sp.beaconCodeSelected(rt.Squawk) {
			return util.Select(modeC, string(rune(129)), string(rune(128))) // square, triangle
		}

		overrides := ctx.Client.State.FacilityAdaptation.UntrackedPositionSymbolOverrides
		inRange := func(r [2]av.Squawk) bool { return rt.Squawk >= r[0] && rt.Squawk <= r[1] }
		if overrides.Symbol != "" && slices.ContainsFunc(overrides.CodeRanges, inRange) {
			return overrides.Symbol
		}
		return util.Select(modeC, "*", "+")
	}

	if ctx.UserIsPendingInboundOwner(trk.FlightPlan) {
		// 5.1.4: an interfacility track is shown with a "C" at its pending
		// owner until the external facility starts the handoff.
		return "C"
	}

	// Use the owning TCW's primary TCP to determine the position symbol.
	tcp := ctx.PrimaryTCPForTCW(trk.FlightPlan.OwningTCW)
	if tcp == "" && trk.FlightPlan.OwningTCW != "" {
		// Owning TCW has no positions. Use its character id
		return string(trk.FlightPlan.OwningTCW[1:])
	}

	ctrl := ctx.Client.State.Controllers[tcp]
	switch {
	case ctrl == nil:
		return "?"
	case ctrl.Scope != "":
		// Explicitly specified scope_char overrides everything.
		return ctrl.Scope
	case ctrl.FacilityIdentifier != "":
		// For external facilities we use the shortest facility id
		return ctrl.FacilityIdentifier
	case len(ctrl.Position) > 0:
		return ctrl.Position[len(ctrl.Position)-1:]
	default:
		return "?"
	}
}

func (sp *Scope) getTrackSize(ctx *scope.Context, transforms scope.Transformations) float32 {
	var size float32 = 13 // base track size
	e := transforms.PixelDistanceNM(ctx.NmPerLongitude)
	var distance float32 = 0.3623 // Around 2200 feet in nm
	if distance/e > 13 {
		size = distance / e
	}
	return size
}

func (sp *Scope) drawTrack(trk sim.Track, state *TrackState, ctx *scope.Context,
	transforms scope.Transformations, positionSymbol string, trackBuilder *renderer.ColoredTrianglesDrawBuilder,
	ld *renderer.ColoredLinesDrawBuilder, trid *renderer.ColoredTrianglesDrawBuilder, td *renderer.TextDrawBuilder) {
	ps := sp.currentPrefs()

	pos := state.track.Location
	isUnsupported := state.track.TrueAltitude == 0 && trk.FlightPlan != nil // FIXME: there's surely a better way to do this
	pw := transforms.WindowFromLatLongP(pos)
	primaryTargetBrightness := ps.Brightness.PrimarySymbols

	// Window-space offset from the track location to the position symbol.
	var symbolOffset [2]float32

	mode := sp.radarMode(ctx.FacilityAdaptation.RadarSites)
	if mode == RadarModeSingle && !isUnsupported && !trk.IsCoasting() && !trk.IsTentative {
		site := ctx.FacilityAdaptation.RadarSites[ps.RadarSiteSelected]
		symbolOffset = sp.drawTargetExtents(ctx, transforms, site, state.track, trid)
	}

	drawPrimarySymbol := !isUnsupported && !trk.IsCoasting() && primaryTargetBrightness > 0 && !trk.IsTentative
	if drawPrimarySymbol {
		switch mode {
		case RadarModeMulti:
			primary, secondary, _ := sp.radarVisibility(ctx.FacilityAdaptation.RadarSites,
				pos, int(state.track.TrueAltitude))
			// "cheat" by using the reported heading if we don't yet have two radar tracks to compute the
			// heading with; this makes things look better when we first see a track or when
			// restarting a simulation...
			heading := util.Select(state.HaveHeading(),
				float32(math.TrueToMagnetic(state.TrackHeading(), ctx.MagneticVariation)), float32(state.track.Heading))

			rot := math.Rotator2f(heading)

			// blue box: x +/-9 pixels, y +/-3 pixels
			box := [4][2]float32{{-9, -3}, {9, -3}, {9, 3}, {-9, 3}}
			for i := range box {
				box[i] = math.Scale2f(box[i], ctx.DrawPixelScale)
				box[i] = math.Add2f(rot(box[i]), pw)
				box[i] = transforms.LatLongFromWindowP(box[i])
			}

			color := primaryTargetBrightness.ScaleRGB(sp.Colors.TrackGeometry)
			if primary {
				// Draw a filled box
				trid.AddQuad(box[0], box[1], box[2], box[3], color)
			} else if secondary {
				// If it's just a secondary return, only draw the box outline.
				// TODO: is this 40nm, or secondary?
				ld.AddLineLoop(color, box[:])
			}

		case RadarModeFused:
			if ps.Brightness.PrimarySymbols > 0 {
				color := primaryTargetBrightness.ScaleRGB(sp.Colors.TrackGeometry)
				drawTrack(trackBuilder, pw, sp.fusedTrackVertices, color)
			}
		}
	}

	// Draw main track position symbol
	color, _, posBrightness := sp.trackDatablockColorBrightness(ctx, trk)
	if posBrightness > 0 {
		if positionSymbol != "" {
			font := sp.systemFont(ctx, ps.CharSize.PositionSymbols)
			outlineFont := sp.systemOutlineFont(ctx, ps.CharSize.PositionSymbols)
			// Center the fill glyph and draw the outline from the same origin:
			// that is how the outline glyphs surround the fill glyphs, but the
			// outline's ink isn't always centered the same way.
			if ink := font.InkBounds(positionSymbol, 0); !ink.IsEmpty() {
				p := math.Sub2f(math.Add2f(pw, symbolOffset), ink.Center())
				td.AddText(positionSymbol, p, renderer.TextStyle{Font: outlineFont, Color: renderer.RGB{}})

				posColor := posBrightness.ScaleRGB(color)
				td.AddText(positionSymbol, p, renderer.TextStyle{Font: font, Color: posColor})
			}
		} else {
			// diagonals
			dx := transforms.LatLongFromWindowV([2]float32{1, 0})
			dy := transforms.LatLongFromWindowV([2]float32{0, 1})
			// Returns lat-long point w.r.t. p with a window coordinates vector (x,y) added.
			delta := func(p math.Point2LL, x, y float32) math.Point2LL {
				x, y = x+symbolOffset[0], y+symbolOffset[1]
				return math.Add2LL(p, math.Add2LL(math.Scale2f(dx, x), math.Scale2f(dy, y)))
			}

			px := 3 * ctx.DrawPixelScale
			// diagonals
			diagPx := px * 0.707107 /* 1/sqrt(2) */
			trackColor := posBrightness.ScaleRGB(sp.Colors.UnownedDatablock)
			ld.AddLine(delta(pos, -diagPx, -diagPx), delta(pos, diagPx, diagPx), trackColor)
			ld.AddLine(delta(pos, diagPx, -diagPx), delta(pos, -diagPx, diagPx), trackColor)
			// horizontal line
			ld.AddLine(delta(pos, -px, 0), delta(pos, px, 0), trackColor)
			// vertical line
			ld.AddLine(delta(pos, 0, -px), delta(pos, 0, px), trackColor)
		}
	}
}

func drawTrack(ctd *renderer.ColoredTrianglesDrawBuilder, p [2]float32, vertices [][2]float32, color renderer.RGB) {
	for i := range vertices {
		v0, v1 := vertices[i], vertices[(i+1)%len(vertices)]
		ctd.AddTriangle(p, math.Add2f(p, v0), math.Add2f(p, v1), color)
	}
}

func getTrackVertices(ctx *scope.Context, diameter float32) [][2]float32 {
	// Figure out how many points to use to approximate the circle; use
	// more the bigger it is on the screen, but, sadly, not enough to get a
	// nice clean circle (matching real-world..)
	np := 8
	if diameter > 20 {
		np = util.Select(diameter <= 40, 16, 32)
	}

	// Prepare the points around the unit circle; rotate them by 1/2 their
	// angular spacing so that we have vertical and horizontal edges at the
	// sides (e.g., a octagon like a stop-sign with 8 points, rather than
	// having a vertex at the top of the circle.)
	rot := math.Rotator2f(360 / (2 * float32(np)))
	pts := util.MapSlice(math.CirclePoints(np), func(p [2]float32) [2]float32 { return rot(p) })

	// Scale the points based on the circle radius (and deal with the usual
	// Windows high-DPI borkage...)
	radius := ctx.DrawPixelScale * float32(int(diameter/2+0.5)) // round to integer
	pts = util.MapSlice(pts, func(p [2]float32) [2]float32 { return math.Scale2f(p, radius) })

	return pts
}

func (sp *Scope) drawHistoryTrails(ctx *scope.Context, transforms scope.Transformations, cb *renderer.CommandBuffer) {
	ps := sp.currentPrefs()
	if ps.Brightness.History == 0 {
		// Don't draw if brightness == 0.
		return
	}

	historyBuilder := renderer.GetColoredTrianglesDrawBuilder()
	defer renderer.ReturnColoredTrianglesDrawBuilder(historyBuilder)

	const historyTrackDiameter = 8
	historyTrackVertices := getTrackVertices(ctx, historyTrackDiameter)

	for _, trk := range sp.visibleTracks {
		state := sp.TrackState[trk.ADSBCallsign]

		// In general, if the datablock isn't being drawn (e.g. due to
		// altitude filters), don't draw history. The one exception is
		// unassociated tracks squawking standby (I think!).
		if !sp.datablockVisible(ctx, trk) && !(trk.IsUnassociated() && state.track.Mode == av.TransponderModeStandby) {
			continue
		}

		// Skip history updates for unsupported datablocks (fake tracks with "__" prefix)
		// and coasting tracks (4.14).
		if strings.HasPrefix(string(trk.ADSBCallsign), "__") || trk.IsCoasting() {
			continue
		}

		// Draw history from new to old
		for i := range ps.RadarTrackHistory {
			trackColorNum := min(i, len(sp.Colors.TrackHistory)-1)
			trackColor := ps.Brightness.History.ScaleRGB(sp.Colors.TrackHistory[trackColorNum])

			if idx := (state.historyTracksIndex - 1 - i) % len(state.historyTracks); idx >= 0 {
				if p := state.historyTracks[idx].Location; !p.IsZero() {
					drawTrack(historyBuilder, transforms.WindowFromLatLongP(p), historyTrackVertices,
						trackColor)
				}
			}
		}
	}

	transforms.LoadWindowViewingMatrices(cb)
	historyBuilder.GenerateCommands(cb)
}

func (sp *Scope) drawLeaderLines(ctx *scope.Context, dbs map[av.ADSBCallsign]datablock, transforms scope.Transformations,
	cb *renderer.CommandBuffer) {

	ld := renderer.GetColoredLinesDrawBuilder()
	defer renderer.ReturnColoredLinesDrawBuilder(ld)

	tsz := sp.getTrackSize(ctx, transforms)
	draw := func(tracks []sim.Track) {
		for _, trk := range tracks {
			if trk.IsAssociated() && trk.FlightPlan.Suspended {
				// no leader line for suspended
				continue
			}

			if db := dbs[trk.ADSBCallsign]; db != nil {
				baseColor, brightness, _ := sp.trackDatablockColorBrightness(ctx, trk)
				state := sp.TrackState[trk.ADSBCallsign]
				pac := transforms.WindowFromLatLongP(state.track.Location)

				v := sp.getLeaderLineVector(ctx, sp.getLeaderLineDirection(ctx, trk))
				// Offset the starting point to the edge of the track circle;
				// this doesn't matter when we're drawing the circle but is
				// helpful for unsupported DBs.
				p0 := math.Add2f(pac, math.Scale2f(math.Normalize2f(v), tsz/2))
				v = math.Scale2f(v, ctx.DrawPixelScale)
				ld.AddLine(p0, math.Add2f(pac, v), brightness.ScaleRGB(baseColor))
			}
		}
	}

	draw(sp.visibleTracks)

	transforms.LoadWindowViewingMatrices(cb)
	cb.LineWidth(1, ctx.DPIScale)
	ld.GenerateCommands(cb)
}

func (sp *Scope) getLeaderLineDirection(ctx *scope.Context, trk sim.Track) math.CardinalOrdinalDirection {
	ps := sp.currentPrefs()
	state := sp.TrackState[trk.ADSBCallsign]

	if trk.IsAssociated() {
		sfp := trk.FlightPlan
		if sfp.Suspended {
			// Suspended are always north, evidently.
			return math.North
		} else if state.UseGlobalLeaderLine && sfp.GlobalLeaderLineDirection != nil {
			return *sfp.GlobalLeaderLineDirection
		} else if state.LeaderLineDirection != nil {
			// The direction was specified for the aircraft specifically
			return *state.LeaderLineDirection
		}
		// A direction an FDAM region set at a position the user controls;
		// sorted so that the choice is stable if there are several.
		for tcp, dir := range util.SortedMap(sfp.FDAMLeaderLineDirections) {
			if ctx.UserControlsPosition(tcp) {
				return dir
			}
		}

		// Check if the active configuration specifies a leader line
		// direction for this scratchpad. This comes after per-aircraft and
		// FDAM overrides but before controller defaults, since it is an
		// adaptation-defined default keyed on flight plan data.
		if sfp.Scratchpad != "" {
			if config, ok := ctx.FacilityAdaptation.Configurations[ctx.Client.State.ConfigurationId]; ok &&
				config.ScratchpadLeaderLineDirections != nil {
				if dir, ok := config.ScratchpadLeaderLineDirections[sfp.Scratchpad]; ok {
					return dir
				}
			}
		}

		if ctx.UserOwnsFlightPlan(sfp) {
			// Tracked by us
			return ps.LeaderLineDirection
		} else if ctx.UserControlsPosition(sfp.HandoffController) {
			// Being handed off to us
			return ps.LeaderLineDirection
		} else if ctx.Client.State.IsExternalController(sfp.TrackingController) {
			// STARS keeps a local owner for a track that an external facility
			// tracks: the last local owner after a handoff out, or else the
			// position that will receive the inbound handoff.
			if sfp.LastLocalController != "" {
				if ctx.UserControlsPosition(sfp.LastLocalController) {
					return ps.LeaderLineDirection
				}
				// A track that another local position handed out uses the
				// direction for tracks owned by others, not the direction
				// set for that position.
			} else if ctx.UserControlsPosition(sfp.InboundHandoffController) {
				return ps.LeaderLineDirection
			} else if dir, ok := ps.ControllerLeaderLineDirections[ctx.ResolveController(sfp.InboundHandoffController)]; ok {
				return dir
			}
			if ps.OtherControllerLeaderLineDirection != nil {
				return *ps.OtherControllerLeaderLineDirection
			}
		} else if dir, ok := ps.ControllerLeaderLineDirections[ctx.PrimaryTCPForTCW(sfp.OwningTCW)]; ok {
			// Owned by another controller for whom a direction was specified
			return dir
		} else if ps.OtherControllerLeaderLineDirection != nil {
			// Tracked by another controller without a per-controller direction specified
			return *ps.OtherControllerLeaderLineDirection
		}
	} else { // unassociated
		if state.LeaderLineDirection != nil {
			// The direction was specified for the aircraft specifically
			return *state.LeaderLineDirection
		} else if ps.UnassociatedLeaderLineDirection != nil {
			return *ps.UnassociatedLeaderLineDirection
		}
	}

	// TODO: should this case have a user-specifiable default?
	return math.North
}

func (sp *Scope) getLeaderLineVector(ctx *scope.Context, dir math.CardinalOrdinalDirection) [2]float32 {
	ps := sp.currentPrefs()
	pxLengths := []float32{0, 17, 32, 47, 62, 77, 114, 152}
	idx := min(ps.LeaderLineLength, len(pxLengths)-1)
	return math.Scale2f(dir.UnitVector(), pxLengths[idx])
}
