// eram/track_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
)

type trackTestHarness struct {
	ep    *Scope
	ctx   *scope.Context
	start time.Time
}

func makeTrackTestHarness() *trackTestHarness {
	ep := &Scope{
		prefSet:                &PreferenceSet{Current: *makeDefaultPreferences()},
		TrackState:             make(map[av.ADSBCallsign]*TrackState),
		AckedPointOuts:         make(map[sim.ACID][]sim.ControlPosition),
		CRRGroups:              make(map[string]*CRRGroup),
		aircraftFixCoordinates: make(map[sim.ACID]aircraftFixCoordinates),
	}
	ctx := &scope.Context{Client: &client.ControlClient{}, UserTCW: "TCW1"}
	ctx.Client.State.Tracks = make(map[av.ADSBCallsign]*sim.Track)
	ctx.Client.State.UserTCW = "TCW1"
	ctx.Client.State.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{
		"TCW1": {PrimaryTCP: "1A"},
	}
	return &trackTestHarness{ep: ep, ctx: ctx, start: time.Date(2026, 9, 25, 12, 0, 0, 0, time.UTC)}
}

// frame runs the per-frame track processing that Scope.Draw does, at the
// given sim time offset.
func (h *trackTestHarness) frame(t time.Duration, events ...sim.Event) {
	h.ctx.Client.State.SimTime = sim.NewSimTime(h.start.Add(t))
	h.ctx.InterpolatedSimTime = h.ctx.Client.State.SimTime
	h.ctx.Events = events
	h.ep.processEvents(h.ctx)
	h.ep.updateRadarTracks(h.ctx)
	h.ep.updateVisibleTracks(h.ctx)
}

func (h *trackTestHarness) addTrack(trk *sim.Track) {
	h.ctx.Client.State.Tracks[trk.ADSBCallsign] = trk
}

func TestRadarSampleUpdates(t *testing.T) {
	h := makeTrackTestHarness()
	trk := &sim.Track{
		RadarTrack: av.RadarTrack{
			ADSBCallsign:        "AAL1",
			Mode:                av.TransponderModeAltitude,
			TransponderAltitude: 20000,
			Location:            math.Point2LL{-73, 40},
			Groundspeed:         400,
		},
		FlightPlan: &sim.FlightPlan{ACID: "AAL1", AssignedAltitude: 30000},
	}
	h.addTrack(trk)
	vfr := &sim.Track{
		RadarTrack: av.RadarTrack{
			ADSBCallsign:        "N123AB",
			Mode:                av.TransponderModeAltitude,
			Squawk:              0o1200,
			TransponderAltitude: 5500,
			Location:            math.Point2LL{-73.5, 40},
		},
	}
	h.addTrack(vfr)

	// The first shared scan samples all existing tracks.
	h.frame(0)
	state := h.ep.TrackState["AAL1"]
	if state == nil || state.Track.TransponderAltitude != 20000 || state.TrackTime.IsZero() {
		t.Fatalf("track not sampled on the first shared scan: %+v", state)
	}
	if len(h.ep.visibleTracks) != 2 {
		t.Fatalf("expected 2 visible tracks, got %d", len(h.ep.visibleTracks))
	}
	firstFormat := h.ep.getAltitudeFormat(*trk)
	vfrSymbol := h.ep.getTarget(*vfr, h.ep.TrackState["N123AB"], 6000)

	// The aircraft moves, climbs, and idents, but nothing the scope shows
	// changes until the next radar sample.
	trk.Location = math.Point2LL{-72.9, 40.1}
	trk.TransponderAltitude = 21000
	vfr.Ident = true
	h.frame(eramUpdateInterval - time.Second)
	if state.Track.Location != (math.Point2LL{-73, 40}) || state.Track.TransponderAltitude != 20000 {
		t.Errorf("track sample changed before the update interval: %+v", state.Track)
	}
	if got := h.ep.getAltitudeFormat(*trk); got != firstFormat {
		t.Errorf("datablock altitude changed before the update interval: %q -> %q", firstFormat, got)
	}
	if got := h.ep.getTarget(*vfr, h.ep.TrackState["N123AB"], 6000); got != vfrSymbol {
		t.Errorf("target symbol changed before the update interval: %q -> %q", vfrSymbol, got)
	}

	h.frame(eramUpdateInterval)
	if state.Track.TransponderAltitude != 21000 || state.PreviousTrack.TransponderAltitude != 20000 {
		t.Errorf("track not resampled at the update interval: %+v", state)
	}
	if got, want := h.ep.getAltitudeFormat(*trk), "300"+upArrow+"210"; got != want {
		t.Errorf("datablock altitude after update: got %q, want %q", got, want)
	}
	if got := h.ep.getTarget(*vfr, h.ep.TrackState["N123AB"], 6000); got != "\u0006" {
		t.Errorf("ident target symbol after update: got %q", got)
	}

	// The entry before the newest history entry is the previous sample.
	n := len(state.HistoryTracks)
	if prev := state.HistoryTracks[(state.HistoryTrackIndex-2+n)%n]; prev.Location != (math.Point2LL{-73, 40}) {
		t.Errorf("history does not hold the previous sample: %+v", prev)
	}
}

func TestTrackStateRemoval(t *testing.T) {
	h := makeTrackTestHarness()
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1", Mode: av.TransponderModeAltitude,
			TransponderAltitude: 20000, Location: math.Point2LL{-73, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "AAL1"},
	})
	h.frame(0)
	h.ep.AckedPointOuts["AAL1"] = []sim.ControlPosition{"2B"}
	h.ep.CRRGroups["A"] = &CRRGroup{Label: "A", Aircraft: map[av.ADSBCallsign]struct{}{"AAL1": {}}}

	delete(h.ctx.Client.State.Tracks, "AAL1")
	// A handoff accepted for an aircraft that is already gone must not
	// fail.
	h.frame(time.Second, sim.Event{Type: sim.AcceptedHandoffEvent, ACID: "AAL1",
		FromController: "2B", ToController: "1A"})

	if _, ok := h.ep.TrackState["AAL1"]; ok {
		t.Errorf("track state not deleted for a departed aircraft")
	}
	if len(h.ep.AckedPointOuts) != 0 {
		t.Errorf("point outs not pruned: %v", h.ep.AckedPointOuts)
	}
	if len(h.ep.CRRGroups["A"].Aircraft) != 0 {
		t.Errorf("CRR membership not pruned: %v", h.ep.CRRGroups["A"].Aircraft)
	}
	if len(h.ep.visibleTracks) != 0 {
		t.Errorf("departed aircraft still visible")
	}
}

// A reduced halo reverts to the standard one when its track climbs out of
// reduced separation airspace, and is not restored when it descends again
// (2.9.3).
func TestReducedHaloReverts(t *testing.T) {
	h := makeTrackTestHarness()
	trk := &sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1", Mode: av.TransponderModeAltitude,
			TransponderAltitude: 22000, Location: math.Point2LL{-73, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "AAL1"},
	}
	h.addTrack(trk)
	h.frame(0)
	state := h.ep.TrackState["AAL1"]
	state.DisplayReducedJRing = true

	trk.TransponderAltitude = 24000
	h.frame(eramUpdateInterval)
	if state.DisplayReducedJRing || !state.DisplayJRing {
		t.Errorf("above FL230: reduced %v, standard %v; want the standard halo",
			state.DisplayReducedJRing, state.DisplayJRing)
	}

	trk.TransponderAltitude = 22000
	h.frame(2 * eramUpdateInterval)
	if state.DisplayReducedJRing || !state.DisplayJRing {
		t.Errorf("back below FL230: reduced %v, standard %v; want the standard halo",
			state.DisplayReducedJRing, state.DisplayJRing)
	}
}

func TestRadarSamplesSynchronized(t *testing.T) {
	h := makeTrackTestHarness()
	a := &sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1", Location: math.Point2LL{-73, 40}, TransponderAltitude: 30000}}
	b := &sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: "DAL2", Location: math.Point2LL{-74, 40}, TransponderAltitude: 30000}}
	h.addTrack(a)
	h.frame(0)
	h.addTrack(b)
	h.frame(10 * time.Second)
	if state := h.ep.TrackState[b.ADSBCallsign]; !state.TrackTime.IsZero() || state.HistoryTrackIndex != 0 {
		t.Fatalf("new target sampled before the shared scan: %+v", state)
	}
	if len(h.ep.visibleTracks) != 1 || h.ep.visibleTracks[0].ADSBCallsign != a.ADSBCallsign {
		t.Fatalf("new target visible before the shared scan: %+v", h.ep.visibleTracks)
	}

	for _, offset := range []time.Duration{12, 22, 24} {
		a.Location[1] += 0.01
		b.Location[1] += 0.01
		h.frame(offset * time.Second)
		if len(h.ep.visibleTracks) != 2 {
			t.Errorf("at %ds: expected both tracks to be visible, got %d", offset, len(h.ep.visibleTracks))
		}
		want := sim.NewSimTime(h.start.Add(12 * time.Second))
		if offset == 24 {
			want = h.ctx.Client.State.SimTime
		}
		for _, trk := range []*sim.Track{a, b} {
			if state := h.ep.TrackState[trk.ADSBCallsign]; state.TrackTime != want {
				t.Errorf("at %ds, %s sample time = %v, want %v", offset, trk.ADSBCallsign, state.TrackTime, want)
			}
		}
	}
}

func TestDatablockDirection(t *testing.T) {
	ep := &Scope{prefSet: &PreferenceSet{Current: *makeDefaultPreferences()}}
	pos := func(d math.CardinalOrdinalDirection) *math.CardinalOrdinalDirection { return &d }
	noLeader := 0

	for _, c := range []struct {
		name   string
		state  TrackState
		dbType DatablockType
		want   math.CardinalOrdinalDirection
	}{
		{"default FDB", TrackState{}, FullDatablock, math.NorthEast},
		{"default LDB", TrackState{}, LimitedDatablock, math.East},
		{"LDB positioned west", TrackState{LeaderLineDirection: pos(math.West)}, LimitedDatablock, math.West},
		{"E-LDB positioned west", TrackState{LeaderLineDirection: pos(math.West)}, EnhancedLimitedDatablock, math.West},
		{"LDB of a northwest FDB", TrackState{LeaderLineDirection: pos(math.NorthWest)}, LimitedDatablock, math.West},
		{"LDB of a southwest FDB", TrackState{LeaderLineDirection: pos(math.SouthWest)}, LimitedDatablock, math.West},
		{"LDB of a north FDB", TrackState{LeaderLineDirection: pos(math.North)}, LimitedDatablock, math.East},
		{"FDB positioned northwest", TrackState{LeaderLineDirection: pos(math.NorthWest)}, FullDatablock, math.NorthWest},
		{"northwest FDB without a leader", TrackState{LeaderLineDirection: pos(math.NorthWest), LeaderLineLength: &noLeader},
			FullDatablock, math.West},
		{"northeast FDB without a leader", TrackState{LeaderLineDirection: pos(math.NorthEast), LeaderLineLength: &noLeader},
			FullDatablock, math.East},
	} {
		if got := ep.datablockDirection(&c.state, c.dbType); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFDBLeaderLengthAppliesToAllTracks(t *testing.T) {
	individual := 3
	ep := &Scope{
		prefSet: &PreferenceSet{Current: *makeDefaultPreferences()},
		TrackState: map[av.ADSBCallsign]*TrackState{
			"AAL1": {},
			"UAL2": {LeaderLineLength: &individual},
		},
	}

	want := ep.currentPrefs().FDBLdrLength + 1
	if err := clickFDBLeader(ep, tertiaryClick()); err != nil {
		t.Fatal(err)
	}
	for callsign, state := range ep.TrackState {
		if got := ep.leaderLineLength(state); got != want {
			t.Errorf("%s: got leader line length %d, want %d", callsign, got, want)
		}
	}
}

func TestPositionUnpairedLDB(t *testing.T) {
	InitCommands()
	ep := &Scope{
		prefSet:    &PreferenceSet{Current: *makeDefaultPreferences()},
		TrackState: map[av.ADSBCallsign]*TrackState{"N810FR": {}},
	}
	ctx := &scope.Context{Client: &client.ControlClient{}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{
		"N810FR": {RadarTrack: av.RadarTrack{ADSBCallsign: "N810FR", Squawk: 0o1200}},
	}
	click := func(cmd string) error {
		_, err, _ := ep.tryExecuteUserCommand(ctx, cmd+" "+locationSymbol, []math.Point2LL{{}}, []av.ADSBCallsign{"N810FR"})
		return err
	}

	if err := click("4"); err != nil {
		t.Fatalf("4: %v", err)
	}
	if dir := ep.datablockDirection(ep.TrackState["N810FR"], LimitedDatablock); dir != math.West {
		t.Errorf("after 4: LDB positioned %v, want West", dir)
	}
	if err := click("7"); err != ErrIllegalValue {
		t.Errorf("7: got %v, want %v", err, ErrIllegalValue)
	}
}

// Paired targets take the PR TGT brightness and unpaired ones UNP TGT.
func TestTargetColor(t *testing.T) {
	ep := &Scope{prefSet: &PreferenceSet{Current: *makeDefaultPreferences()}}
	ps := ep.currentPrefs()
	ps.Brightness.PRTGT, ps.Brightness.UNPTGT = 80, 30

	paired := sim.Track{FlightPlan: &sim.FlightPlan{ACID: "AAL1"}}
	if got, want := ep.targetColor(paired), ps.Brightness.PRTGT.ScaleRGB(colors.yellow); got != want {
		t.Errorf("paired: got %v, want %v", got, want)
	}
	if got, want := ep.targetColor(sim.Track{}), ps.Brightness.UNPTGT.ScaleRGB(colors.yellow); got != want {
		t.Errorf("unpaired: got %v, want %v", got, want)
	}
}

// Suppressed HSF data is redisplayed when a heading, speed, or free text is
// added or changed, but not deleted, and when the user is offered a handoff.
func TestHSFRedisplay(t *testing.T) {
	h := makeTrackTestHarness()
	fp := &sim.FlightPlan{ACID: "AAL1", Scratchpad: "250", OwningTCW: "TCW1"}
	h.addTrack(&sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1", Mode: av.TransponderModeAltitude,
			TransponderAltitude: 20000, Location: math.Point2LL{-73, 40}},
		FlightPlan: fp,
	})
	h.frame(0)
	state := h.ep.TrackState["AAL1"]

	step := time.Duration(0)
	check := func(what string, wantHidden bool, events ...sim.Event) {
		t.Helper()
		step += time.Second
		h.frame(step, events...)
		if state.HSFHide != wantHidden {
			t.Errorf("%s: got HSFHide %v, want %v", what, state.HSFHide, wantHidden)
		}
		state.HSFHide = true
	}

	state.HSFHide = true
	check("no change", true)
	fp.SecondaryScratchpad = "S280"
	check("speed added", false)
	fp.Scratchpad = ""
	check("heading deleted", true)
	fp.SecondaryScratchpad = "S300"
	check("speed changed", false)
	fp.Scratchpad = sim.QSFreeTextIndicator + "EXPEDITE"
	fp.SecondaryScratchpad = ""
	check("free text added", false)
	check("handoff offered to another sector", true,
		sim.Event{Type: sim.OfferedHandoffEvent, ACID: "AAL1", FromController: "3C", ToController: "2B"})
	check("handoff offered", false,
		sim.Event{Type: sim.OfferedHandoffEvent, ACID: "AAL1", FromController: "2B", ToController: "1A"})
}

func TestRoutePreviewStaysOnRequestingScope(t *testing.T) {
	requester := makeTrackTestHarness()
	requester.ctx.Client.State.CurrentConsolidation["TCW1"].SecondaryTCPs = []sim.SecondaryTCP{{TCP: "1B"}}
	other := makeTrackTestHarness()
	other.ctx.UserTCW = "2B"
	other.ctx.Client.State.UserTCW = "2B"

	track := &sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "TST1", Mode: av.TransponderModeAltitude},
		FlightPlan: &sim.FlightPlan{ACID: "TST1"},
	}
	requester.addTrack(track)
	other.addTrack(track)

	fullRoute := []math.Point2LL{{1, 2}, {3, 4}}
	preview := sim.Event{
		Type:         sim.FixCoordinatesEvent,
		ACID:         "TST1",
		ToController: "1A",
		WaypointInfo: fullRoute,
	}
	requester.frame(0, preview)
	other.frame(0, preview)
	if got := requester.ep.aircraftFixCoordinates[preview.ACID]; !slices.Equal(got.coords, fullRoute) || got.truncated {
		t.Errorf("requesting scope got %+v, want the full route %v", got, fullRoute)
	}
	if _, ok := other.ep.aircraftFixCoordinates[preview.ACID]; ok {
		t.Error("unrelated scope drew the route")
	}

	shortRoute := []math.Point2LL{{1, 2}}
	preview.ToController = "2B"
	preview.WaypointInfo = shortRoute
	preview.RouteTruncated = true
	requester.frame(time.Second, preview)
	other.frame(time.Second, preview)
	if got := requester.ep.aircraftFixCoordinates[preview.ACID]; !slices.Equal(got.coords, fullRoute) || got.truncated {
		t.Errorf("other scope's request replaced the full route with %+v", got)
	}
	if got := other.ep.aircraftFixCoordinates[preview.ACID]; !slices.Equal(got.coords, shortRoute) || !got.truncated {
		t.Errorf("second requester got %+v, want the truncated route %v", got, shortRoute)
	}

	amendment := sim.Event{
		Type:  sim.FlightPlanDirectEvent,
		ACID:  preview.ACID,
		Route: av.WaypointArray{{Location: math.Point2LL{5, 6}}},
	}
	for _, scope := range []*trackTestHarness{requester, other} {
		scope.frame(2*time.Second, amendment)
		if got := scope.ep.aircraftFixCoordinates[preview.ACID]; !slices.Equal(got.coords, []math.Point2LL{{5, 6}}) || got.truncated {
			t.Errorf("scope %s got %+v for the broadcast amended route", scope.ctx.UserTCW, got)
		}
	}
}

// Target symbols follow Table 2-3: a beacon target without a flight plan is
// an MCI correlated track at or above the conflict alert floor and otherwise
// a slash, or a V for 1200; paired or not, an identing one shows the ident
// symbol. A paired beacon target at or below FL230 shows the
// reduced separation symbol.
func TestTargetSymbols(t *testing.T) {
	ep := &Scope{}
	paired := &sim.FlightPlan{ACID: "AAL1"}
	for _, c := range []struct {
		name string
		fp   *sim.FlightPlan
		rt   av.RadarTrack
		want string
	}{
		{"unpaired primary", nil, av.RadarTrack{Mode: av.TransponderModeStandby}, uncorrelatedPrimaryTarget},
		{"unpaired beacon below the floor", nil, av.RadarTrack{Mode: av.TransponderModeAltitude, Squawk: 0o4721,
			TransponderAltitude: 5900}, uncorrelatedBeaconTarget},
		{"unpaired beacon at the floor", nil, av.RadarTrack{Mode: av.TransponderModeAltitude, Squawk: 0o4721,
			TransponderAltitude: 6000}, mciCorrelatedTrackTarget},
		{"unpaired 1200 below the floor", nil, av.RadarTrack{Mode: av.TransponderModeAltitude, Squawk: 0o1200,
			TransponderAltitude: 4500}, code1200Target},
		{"unpaired 1200 above the floor", nil, av.RadarTrack{Mode: av.TransponderModeAltitude, Squawk: 0o1200,
			TransponderAltitude: 8500}, mciCorrelatedTrackTarget},
		{"unpaired Mode A", nil, av.RadarTrack{Mode: av.TransponderModeOn, Squawk: 0o4721}, uncorrelatedBeaconTarget},
		{"unpaired Mode A 1200", nil, av.RadarTrack{Mode: av.TransponderModeOn, Squawk: 0o1200}, code1200Target},
		{"unpaired ident", nil, av.RadarTrack{Mode: av.TransponderModeAltitude, Squawk: 0o1200, Ident: true,
			TransponderAltitude: 8500}, identingBeaconTarget},
		{"paired primary", paired, av.RadarTrack{Mode: av.TransponderModeStandby}, correlatedPrimaryTarget},
		{"paired beacon", paired, av.RadarTrack{Mode: av.TransponderModeAltitude, TransponderAltitude: 35000},
			correlatedBeaconTarget},
		{"paired beacon above FL230", paired, av.RadarTrack{Mode: av.TransponderModeAltitude,
			TransponderAltitude: 23100}, correlatedBeaconTarget},
		{"paired beacon at FL230", paired, av.RadarTrack{Mode: av.TransponderModeAltitude,
			TransponderAltitude: 23000}, reducedSeparationTarget},
		{"paired ident", paired, av.RadarTrack{Mode: av.TransponderModeAltitude, Ident: true,
			TransponderAltitude: 35000}, identingBeaconTarget},
	} {
		if got := ep.getTarget(sim.Track{FlightPlan: c.fp}, &TrackState{Track: c.rt}, 6000); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// The RADAR FILTER menu's target filters display the targets without Mode
// C: ALL PRIM those of primary returns and beacons, NON MODE-C those of
// beacons, and SELECT BEACON those whose codes are on the beacon code list.
// Its LDB filters display every LDB, or the paired or unpaired ones whose
// codes are on the list (3.15).
func TestRadarFilter(t *testing.T) {
	h := makeTrackTestHarness()
	tracks := map[av.ADSBCallsign]*sim.Track{
		"MODEC":   {RadarTrack: av.RadarTrack{Mode: av.TransponderModeAltitude, Squawk: 0o1200, TransponderAltitude: 5000}},
		"MODEA":   {RadarTrack: av.RadarTrack{Mode: av.TransponderModeOn, Squawk: 0o4321}},
		"PRIMARY": {RadarTrack: av.RadarTrack{Mode: av.TransponderModeStandby}},
		"PAIRED": {RadarTrack: av.RadarTrack{Mode: av.TransponderModeOn, Squawk: 0o2345},
			FlightPlan: &sim.FlightPlan{ACID: "PAIRED", OwningTCW: "TCW2"}},
	}
	for cs, trk := range tracks {
		trk.ADSBCallsign, trk.Location = cs, math.Point2LL{-73, 40}
		h.addTrack(trk)
	}
	h.addTrack(&sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: "__UNSUPPORTED", Location: math.Point2LL{-73, 40}},
		FlightPlan: &sim.FlightPlan{ACID: "UNSUPPORTED", Location: math.Point2LL{-73, 40}}})
	h.frame(0)
	if len(h.ep.visibleTracks) != len(tracks) {
		t.Errorf("visible tracks %d, want the %d radar tracks", len(h.ep.visibleTracks), len(tracks))
	}

	rf := &h.ep.currentPrefs().RadarFilter
	shown := func(visible func(*scope.Context, sim.Track) bool) []string {
		var cs []string
		for _, trk := range h.ep.visibleTracks {
			if visible(h.ctx, trk) {
				cs = append(cs, string(trk.ADSBCallsign))
			}
		}
		slices.Sort(cs)
		return cs
	}
	check := func(what string, visible func(*scope.Context, sim.Track) bool, want ...string) {
		t.Helper()
		if got := shown(visible); !slices.Equal(got, want) {
			t.Errorf("%s: %v displayed, want %v", what, got, want)
		}
	}

	check("targets, all filters on", h.ep.targetVisible, "MODEA", "MODEC", "PAIRED", "PRIMARY")
	rf.AllPrimary = false
	check("targets without ALL PRIM", h.ep.targetVisible, "MODEA", "MODEC", "PAIRED")
	rf.NonModeC = false
	check("targets without NON MODE-C", h.ep.targetVisible, "MODEC", "PAIRED")
	h.ep.AddedBeaconCodes = []av.Squawk{0o4321}
	check("targets with 4321 on the list", h.ep.targetVisible, "MODEA", "MODEC", "PAIRED")
	rf.SelectBeacon = false
	check("targets without SELECT BEACON", h.ep.targetVisible, "MODEC", "PAIRED")

	check("LDBs, all filters on", h.ep.datablockVisible, "MODEA", "MODEC", "PAIRED", "PRIMARY")
	rf.AllLDBs = false
	check("LDBs without ALL LDBS", h.ep.datablockVisible, "MODEA")
	h.ep.AddedBeaconCodes = append(h.ep.AddedBeaconCodes, 0o2345)
	check("LDBs with 2345 on the list", h.ep.datablockVisible, "MODEA", "PAIRED")
	rf.UnpairedLDBs = false
	check("LDBs without UNP LDB", h.ep.datablockVisible, "PAIRED")
	rf.PairedLDBs = false
	check("LDBs without PR LDB", h.ep.datablockVisible)

	if db := h.ep.getDatablock(h.ctx, *tracks["PRIMARY"], LimitedDatablock); db != nil {
		t.Errorf("primary target has an LDB: %+v", db)
	}
	ldb := h.ep.getDatablock(h.ctx, *tracks["MODEA"], LimitedDatablock).(*limitedDatablock)
	if line0, line1 := dbText(ldb.line0[:]), dbText(ldb.line1[:]); line0 != "4321" || line1 != "" {
		t.Errorf("LDB of a target without Mode C: %q / %q, want its code and no altitude", line0, line1)
	}
}

func TestAltitudeInLimits(t *testing.T) {
	limits := [2]int{234, 400}
	for _, alt := range []float32{23350, 23400, 30000, 40049} {
		if !altitudeInLimits(alt, limits) {
			t.Errorf("%.0f: filtered out of %v", alt, limits)
		}
	}
	for _, alt := range []float32{0, 23349, 40050, 45000} {
		if altitudeInLimits(alt, limits) {
			t.Errorf("%.0f: let through %v", alt, limits)
		}
	}
}
