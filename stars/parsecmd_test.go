// stars/parsecmd_test.go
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

// Two characters that match a TCP and then a slew initiate a handoff
// (5.1.1); the implied scratchpad entry (5.6.3) does not accept them.
func TestImpliedTCPSlewIsHandoff(t *testing.T) {
	ctx := &scope.Context{
		Client:             &client.ControlClient{},
		FacilityAdaptation: &sim.FacilityAdaptation{},
	}
	ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{
		"1H": {Position: "1H"},
		"HL": {Position: "HL"},
	}

	var handoff, scratchpad string
	cmds := makeCommandHandlers(
		"[TCP1][SLEW]|[TCP2][SLEW]", func(tcp string, trk *sim.Track) { handoff = tcp },
		"[FP_IMPLIED_SP1|FP_ALT_P][SLEW]", func(spec sim.FlightPlanSpecifier, trk *sim.Track) {
			scratchpad = spec.Scratchpad.Get()
		})

	for _, c := range []struct{ entry, handoff, scratchpad string }{
		{"HL", "HL", ""},
		{"1H", "1H", ""},
		{"HM", "", "HM"},
		{"HLX", "", "HLX"},
	} {
		handoff, scratchpad = "", ""
		input := &CommandInput{text: c.entry, clickedTrack: &sim.Track{}, hasClick: true}
		if _, err, _ := (&Scope{}).dispatchCommand(ctx, cmds, input); err != nil {
			t.Errorf("%q: %v", c.entry, err)
		}
		if handoff != c.handoff || scratchpad != c.scratchpad {
			t.Errorf("%q: handoff %q scratchpad %q, want handoff %q scratchpad %q",
				c.entry, handoff, scratchpad, c.handoff, c.scratchpad)
		}
	}

	if _, _, ok, _ := (&fpSP1Parser{}).Parse(nil, ctx, nil, "HL"); !ok {
		t.Errorf("multifunction scratchpad #1 entry rejected a TCP")
	}
}
