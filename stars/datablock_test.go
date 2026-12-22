// stars/datablock_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"fmt"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

func TestFormatAltitudeUsesRadarSample(t *testing.T) {
	// The live track is always at 21000; the datablock must show the
	// radar sample instead.
	live := sim.Track{RadarTrack: av.RadarTrack{Mode: av.TransponderModeAltitude, TransponderAltitude: 21000}}
	sample := func(mode av.TransponderMode, alt float32) av.RadarTrack {
		return av.RadarTrack{Mode: mode, TransponderAltitude: alt}
	}

	for _, c := range []struct {
		name         string
		rt           av.RadarTrack
		sfp          *sim.FlightPlan
		unreasonable bool
		want         string
		wantPilot    bool
	}{
		{"sampled altitude", sample(av.TransponderModeAltitude, 20000), nil, false, "200", false},
		{"below sea level", sample(av.TransponderModeAltitude, -500), nil, false, "N05", false},
		{"sample in standby", sample(av.TransponderModeStandby, 0), nil, false, "RDR", false},
		{"unreasonable mode C", sample(av.TransponderModeAltitude, 20000), nil, true, "XXX", false},
		{"pilot reported", sample(av.TransponderModeOn, 0), &sim.FlightPlan{PilotReportedAltitude: 5000}, false, "050", true},
	} {
		got, pilot := formatAltitude(live, c.rt, c.sfp, c.unreasonable)
		if got != c.want || pilot != c.wantPilot {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", c.name, got, pilot, c.want, c.wantPilot)
		}
	}
}

func TestTransferOfControlKeepsFormerOwnerFDB(t *testing.T) {
	for _, c := range []struct {
		name     string
		from, to sim.ControlPosition
		want     bool
	}{
		{"from user", "4T", "4J", true},
		{"to user", "4J", "4T", false},
		{"between others", "4J", "4K", false},
	} {
		trk := sim.Track{
			RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1"},
			FlightPlan: &sim.FlightPlan{ACID: "AAL1", TrackingController: c.to, OwningTCW: "TCW2"},
		}
		ctx := &scope.Context{Client: &client.ControlClient{}, UserTCW: "TCW1"}
		ctx.Client.State.UserTCW = "TCW1"
		ctx.Client.State.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{"TCW1": {PrimaryTCP: "4T"}}
		ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{trk.ADSBCallsign: &trk}
		ctx.FacilityAdaptation = &ctx.Client.State.FacilityAdaptation
		ctx.Events = []sim.Event{{Type: sim.TransferAcceptedEvent, ACID: "AAL1", FromController: c.from, ToController: c.to}}

		sp := &Scope{
			TrackState:    make(map[av.ADSBCallsign]*TrackState),
			prefSet:       &PreferenceSet{Current: *makeDefaultPreferences()},
			visibleTracks: []sim.Track{trk},
		}
		sp.processEvents(ctx)

		state := sp.TrackState[trk.ADSBCallsign]
		if state.OutboundHandoffAccepted != c.want {
			t.Errorf("%s: OutboundHandoffAccepted = %v, want %v", c.name, state.OutboundHandoffAccepted, c.want)
		}
		if got := sp.datablockType(ctx, trk) == FullDatablock; got != c.want {
			t.Errorf("%s: full datablock = %v, want %v", c.name, got, c.want)
		}
	}
}

type testFDBConfig struct {
	dir         math.CardinalOrdinalDirection
	sp2OnLine3  bool
	sp1, sp2    string
	alt         int
	mismatch    bool
	atpa        bool
	unsupported bool
	coasting    bool
	hold        bool
}

// buildTestFDB returns the full datablock for an owned track with the given
// configuration.
func buildTestFDB(c testFDBConfig) *fullDatablock {
	fp := &sim.FlightPlan{ACID: "AAL1", TrackingController: "4T", OwningTCW: "TCW1", AircraftType: "B738",
		CWTCategory: "D", Scratchpad: c.sp1, SecondaryScratchpad: c.sp2, AssignedAltitude: c.alt,
		AssignedSquawk: 0o1234}
	if c.mismatch {
		fp.AssignedSquawk = 0o4321
	}
	trk := sim.Track{
		RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1", Mode: av.TransponderModeAltitude,
			TransponderAltitude: 8000, Groundspeed: 180, Squawk: 0o1234},
		FlightPlan: fp,
	}
	if c.unsupported {
		fp.Location = math.Point2LL{-73, 40}
	}
	if c.coasting {
		fp.Coast = &sim.TrackCoast{}
	}
	fp.HoldState = c.hold
	ctx := &scope.Context{Client: &client.ControlClient{}, UserTCW: "TCW1"}
	ctx.Client.State.UserTCW = "TCW1"
	ctx.Client.State.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{"TCW1": {PrimaryTCP: "4T"}}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{trk.ADSBCallsign: &trk}
	ctx.FacilityAdaptation = &ctx.Client.State.FacilityAdaptation
	ctx.FacilityAdaptation.Datablocks.FDB.Scratchpad2OnLine3 = c.sp2OnLine3

	sp := &Scope{
		TrackState:    make(map[av.ADSBCallsign]*TrackState),
		prefSet:       &PreferenceSet{Current: *makeDefaultPreferences()},
		visibleTracks: []sim.Track{trk},
	}
	sp.currentPrefs().DisplayATPAInTrailDist = true
	sp.processEvents(ctx)
	state := sp.TrackState[trk.ADSBCallsign]
	state.track = trk.RadarTrack
	if c.atpa {
		state.IntrailDistance = 4.52
	}
	state.LeaderLineDirection = &c.dir

	return sp.getDatablock(ctx, trk, fp, renderer.RGB{R: 1, G: 1, B: 1}, 100).(*fullDatablock)
}

// renderTestFDBLines returns lines 2 and 3 of the datablock for the given
// clock phase as they are positioned on the scope; "|" marks the end of the
// leader line.
func renderTestFDBLines(db *fullDatablock, phase int, dir math.CardinalOrdinalDirection) [2]string {
	idx := phase - 1
	lines := [2]dbLine{
		dbMakeLine(dbChopTrailing(db.field34[idx][:]), db.field5[idx][:]),
		dbMakeLine(db.field6[idx][:], db.field7[idx][:]),
	}
	var r [2]string
	for i, l := range lines {
		s := make([]rune, l.Len())
		for j := range s {
			s[j] = util.Select(l.ch[j].ch == 0, ' ', l.ch[j].ch)
		}
		if dir >= math.South {
			r[i] = fmt.Sprintf("%14s|", string(s))
		} else {
			r[i] = strings.TrimRight("|"+string(s), " ")
		}
	}
	return r
}

func TestFDBLayout(t *testing.T) {
	for _, c := range []struct {
		name string
		cfg  testFDBConfig
		want [3][2]string // lines 2 and 3 for clock phases 1-3
	}{
		{
			name: "sp2 on line 3, west, altitude and sp2",
			cfg:  testFDBConfig{dir: math.West, sp2OnLine3: true, sp1: "ABC", sp2: "XYZ", alt: 4000, atpa: true},
			want: [3][2]string{
				{"     080 18 D |", "   4.52   A040|"},
				{"     ABC B738 |", "   4.52  XYZ +|"},
				{"     ABC B738 |", "   4.52  XYZ +|"},
			},
		},
		{
			name: "sp2 on line 3, west, sp2",
			cfg:  testFDBConfig{dir: math.West, sp2OnLine3: true, sp1: "ABC", sp2: "XYZ", atpa: true},
			want: [3][2]string{
				{"     080 18 D |", "   4.52  XYZ +|"},
				{"     ABC B738 |", "   4.52  XYZ +|"},
				{"     ABC B738 |", "   4.52  XYZ +|"},
			},
		},
		{
			name: "sp2 on line 3, west, beacon mismatch",
			cfg: testFDBConfig{dir: math.West, sp2OnLine3: true, sp1: "ABC", sp2: "XYZ", alt: 4000,
				mismatch: true, atpa: true},
			want: [3][2]string{
				{"     080 18 D |", "    4.52  4321|"},
				{"     ABC B738 |", "    4.52  4321|"},
				{"     ABC B738 |", "    1234  4321|"},
			},
		},
		{
			name: "default, east, altitude and beacon mismatch",
			cfg:  testFDBConfig{dir: math.East, alt: 4000, mismatch: true, atpa: true},
			want: [3][2]string{
				{"|080 18 D", "|4.52  A040"},
				{"|080 B738", "|4.52  4321"},
				{"|080 B738", "|1234  A040"},
			},
		},
		{
			name: "default, west, altitude and beacon mismatch",
			cfg:  testFDBConfig{dir: math.West, alt: 4000, mismatch: true, atpa: true},
			want: [3][2]string{
				{"     080 18 D |", "    4.52  A040|"},
				{"     080 B738 |", "    4.52  4321|"},
				{"     080 B738 |", "    1234  A040|"},
			},
		},
		{
			name: "coasting, east, CST in every phase",
			cfg:  testFDBConfig{dir: math.East, sp1: "ABC", alt: 4000, coasting: true},
			want: [3][2]string{
				{"|CST 18 D", "|      A040"},
				{"|CST B738", "|      A040"},
				{"|CST B738", "|      A040"},
			},
		},
		{
			name: "unsupported in hold, east",
			cfg:  testFDBConfig{dir: math.East, alt: 4000, unsupported: true, hold: true},
			want: [3][2]string{
				{"|    HL D", "|      A040"},
				{"|    B738", "|      A040"},
				{"|    B738", "|      A040"},
			},
		},
		{
			name: "unsupported, east, no altitude",
			cfg:  testFDBConfig{dir: math.East, alt: 4000, unsupported: true},
			want: [3][2]string{
				{"|    00 D", "|      A040"},
				{"|    B738", "|      A040"},
				{"|    B738", "|      A040"},
			},
		},
	} {
		db := buildTestFDB(c.cfg)
		for i, want := range c.want {
			if got := renderTestFDBLines(db, i+1, c.cfg.dir); got != want {
				t.Errorf("%s, phase %d:\n got %q\nwant %q", c.name, i+1, got, want)
			}
		}
	}
}

// A track that an external facility tracks keeps the leader direction of
// its local owner: the user's direction if the user handed it out or will
// receive it, the per-position direction of the position that will receive
// it inbound, and otherwise the direction for tracks owned by others.
func TestExternalTrackLeaderLineDirection(t *testing.T) {
	ctx := &scope.Context{Client: &client.ControlClient{}, UserTCW: "TCW1"}
	ctx.Client.State.UserTCW = "TCW1"
	ctx.Client.State.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{
		"TCW1": {PrimaryTCP: "4T"},
		"TCW2": {PrimaryTCP: "2K"},
	}
	ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{
		"4T":  {Position: "4T"},
		"2K":  {Position: "2K"},
		"N56": {Position: "56", FacilityIdentifier: "N"},
	}
	ctx.FacilityAdaptation = &ctx.Client.State.FacilityAdaptation

	sp := &Scope{
		TrackState: map[av.ADSBCallsign]*TrackState{"AAL1": {}},
		prefSet:    &PreferenceSet{Current: *makeDefaultPreferences()},
	}
	ps := sp.currentPrefs()
	ps.LeaderLineDirection = math.East
	other := math.South
	ps.OtherControllerLeaderLineDirection = &other
	ps.ControllerLeaderLineDirections = map[av.ControlPosition]math.CardinalOrdinalDirection{"2K": math.West}

	for _, c := range []struct {
		name string
		fp   sim.FlightPlan
		want math.CardinalOrdinalDirection
	}{
		{"handoff from us to external pending",
			sim.FlightPlan{TrackingController: "4T", OwningTCW: "TCW1", HandoffController: "N56", LastLocalController: "4T"},
			math.East},
		{"handed off by us to external",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", LastLocalController: "4T"},
			math.East},
		{"handed off to external by another position",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", LastLocalController: "2K"},
			math.South},
		{"inbound to us before handoff",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", InboundHandoffController: "4T"},
			math.East},
		{"inbound handoff to us",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", HandoffController: "4T", InboundHandoffController: "4T"},
			math.East},
		{"inbound to another position before handoff",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", InboundHandoffController: "2K"},
			math.West},
		{"owned by another local position",
			sim.FlightPlan{TrackingController: "2K", OwningTCW: "TCW2", LastLocalController: "2K"},
			math.West},
	} {
		t.Run(c.name, func(t *testing.T) {
			fp := c.fp
			trk := sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1"}, FlightPlan: &fp}
			if got := sp.getLeaderLineDirection(ctx, trk); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// An inbound interfacility track is a white FDB with a "C" position symbol at
// its pending owner before the external facility starts the handoff (STARS
// 5.1.4, 6.12.6), and an unowned PDB with the facility's symbol elsewhere.
func TestPendingInboundOwnerDatablock(t *testing.T) {
	ctx := &scope.Context{Client: &client.ControlClient{}, UserTCW: "TCW1"}
	ctx.Client.State.UserTCW = "TCW1"
	ctx.Client.State.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{
		"TCW1": {PrimaryTCP: "4T"},
		"TCW2": {PrimaryTCP: "2K"},
	}
	ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{
		"4T":  {Position: "4T"},
		"2K":  {Position: "2K"},
		"N56": {Position: "56", FacilityIdentifier: "N"},
	}
	ctx.FacilityAdaptation = &ctx.Client.State.FacilityAdaptation

	sp := &Scope{
		TrackState: map[av.ADSBCallsign]*TrackState{"AAL1": {}},
		prefSet:    &PreferenceSet{Current: *makeDefaultPreferences()},
	}
	sp.Colors = monitorColorSets["legacy"]

	for _, c := range []struct {
		name       string
		fp         sim.FlightPlan
		wantType   DatablockType
		wantColor  renderer.RGB
		wantSymbol string
	}{
		{"pending to us",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", InboundHandoffController: "4T"},
			FullDatablock, sp.Colors.OwnedDatablock, "C"},
		{"pending to another position",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", InboundHandoffController: "2K"},
			PartialDatablock, sp.Colors.UnownedDatablock, "N"},
		{"external handoff to us",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", HandoffController: "4T", InboundHandoffController: "4T"},
			FullDatablock, sp.Colors.OwnedDatablock, "N"},
		{"external handoff to another position",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", HandoffController: "2K", InboundHandoffController: "4T"},
			PartialDatablock, sp.Colors.UnownedDatablock, "N"},
		{"handed out by us",
			sim.FlightPlan{TrackingController: "N56", OwningTCW: "N56", LastLocalController: "4T", InboundHandoffController: "4T"},
			PartialDatablock, sp.Colors.UnownedDatablock, "N"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fp := c.fp
			trk := sim.Track{RadarTrack: av.RadarTrack{ADSBCallsign: "AAL1"}, FlightPlan: &fp}
			if got := sp.datablockType(ctx, trk); got != c.wantType {
				t.Errorf("datablock type: got %v, want %v", got, c.wantType)
			}
			if got, _, _ := sp.trackDatablockColorBrightness(ctx, trk); got != c.wantColor {
				t.Errorf("color: got %v, want %v", got, c.wantColor)
			}
			if got := sp.trackPositionSymbol(ctx, trk, sp.TrackState[trk.ADSBCallsign]); got != c.wantSymbol {
				t.Errorf("position symbol: got %q, want %q", got, c.wantSymbol)
			}
		})
	}
}

// "CST" replaces the altitude of a coasting track (Figure 2-29) and "ZZ" that
// of a frozen one (2.12).
func TestFormatAltitudeCoast(t *testing.T) {
	rt := av.RadarTrack{Mode: av.TransponderModeAltitude, TransponderAltitude: 3000}
	coasting := &sim.FlightPlan{Coast: &sim.TrackCoast{}}
	frozen := &sim.FlightPlan{Coast: &sim.TrackCoast{CoastedOut: true, Frozen: true}, Location: math.Point2LL{1, 1}}

	for _, c := range []struct {
		name string
		fp   *sim.FlightPlan
		want string
	}{
		{"coasting", coasting, "CST"},
		{"frozen", frozen, "ZZ"},
	} {
		trk := sim.Track{RadarTrack: rt, FlightPlan: c.fp}
		if got, _ := formatAltitude(trk, rt, c.fp, false); got != c.want {
			t.Errorf("%s: altitude %q; want %q", c.name, got, c.want)
		}
	}
}

// A flight plan that is both unassociated and on a track, as an unsupported
// data block or a coasting track is, is not a duplicate of itself.
func TestDuplicateBeaconCodesCountEachFlightPlanOnce(t *testing.T) {
	ctx := &scope.Context{Client: &client.ControlClient{}}
	fp := &sim.FlightPlan{ACID: "N123AB", AssignedSquawk: 0o1234, Location: math.Point2LL{1, 1}}
	ctx.Client.State.UnassociatedFlightPlans = []*sim.FlightPlan{fp}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{"__N123AB": {FlightPlan: fp}}
	if dupes := getDuplicateBeaconCodes(ctx); len(dupes) != 0 {
		t.Errorf("duplicate codes %v; want none", dupes)
	}

	other := &sim.FlightPlan{ACID: "AAL1", AssignedSquawk: 0o1234}
	ctx.Client.State.UnassociatedFlightPlans = append(ctx.Client.State.UnassociatedFlightPlans, other)
	if _, ok := getDuplicateBeaconCodes(ctx)[0o1234]; !ok {
		t.Error("two flight plans with one code are not duplicates")
	}

	// Two flight plans may share an ACID; a code of the second one is
	// still counted.
	tracked := &sim.FlightPlan{ACID: "N1", AssignedSquawk: 0o2222}
	sameACID := &sim.FlightPlan{ACID: "N1", AssignedSquawk: 0o3333}
	sameCode := &sim.FlightPlan{ACID: "N2", AssignedSquawk: 0o3333}
	ctx.Client.State.Tracks = map[av.ADSBCallsign]*sim.Track{"N1": {FlightPlan: tracked}}
	ctx.Client.State.UnassociatedFlightPlans = []*sim.FlightPlan{sameACID, sameCode}
	if _, ok := getDuplicateBeaconCodes(ctx)[0o3333]; !ok {
		t.Error("a duplicate code of a flight plan that shares a tracked flight's ACID was missed")
	}
}

// A flight that was frozen before it entered the Coast/Suspend list shows
// "ZZ" there (Figure 2-30); a suspended one that coasted shows "CST".
func TestCoastListAltitude(t *testing.T) {
	ctx := &scope.Context{Client: &client.ControlClient{}}
	sp := &Scope{}
	for _, c := range []struct {
		name string
		fp   *sim.FlightPlan
		want string
	}{
		{"frozen", &sim.FlightPlan{Coast: &sim.TrackCoast{CoastedOut: true, Frozen: true}}, "ZZ"},
		{"suspended", &sim.FlightPlan{Suspended: true, Coast: &sim.TrackCoast{CoastedOut: true}}, "CST"},
		{"coasted out", &sim.FlightPlan{Coast: &sim.TrackCoast{CoastedOut: true,
			LastReport: av.RadarTrack{Mode: av.TransponderModeAltitude, TransponderAltitude: 5000}}}, "050"},
		{"pilot-reported", &sim.FlightPlan{PilotReportedAltitude: 7000, Coast: &sim.TrackCoast{CoastedOut: true}}, "070*"},
	} {
		if got := sp.coastListAltitude(ctx, c.fp); got != c.want {
			t.Errorf("%s: %q; want %q", c.name, got, c.want)
		}
	}
}
