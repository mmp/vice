// stars/datablock_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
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
