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
