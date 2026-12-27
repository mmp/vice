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

func TestInitCommands(t *testing.T) {
	// Ensures every registered STARS command has valid matchers and handler signature.
	InitCommands()
}

func TestCommandLogicOverrideParsing(t *testing.T) {
	ctx := &scope.Context{
		Client:             &client.ControlClient{},
		FacilityAdaptation: &sim.FacilityAdaptation{},
	}
	ctx.Client.State.Controllers = map[sim.ControlPosition]*av.Controller{
		"1A": {Position: "1A"},
		"2B": {Position: "2B"},
		"3C": {Position: "3C"},
	}

	makeTrack := func(acid sim.ACID, sq av.Squawk) sim.Track {
		return sim.Track{
			RadarTrack: av.RadarTrack{
				ADSBCallsign: av.ADSBCallsign(acid),
				Squawk:       sq,
			},
			FlightPlan: &sim.FlightPlan{
				ACID:           acid,
				AssignedSquawk: sq,
				ListIndex:      12,
			},
		}
	}

	aal := makeTrack("AAL123", 0o1234)
	okFlight := makeTrack("OK1234", 0o2345)
	n123ok := makeTrack("N123OK", 0o3456)

	newScope := func(mode CommandMode, mfPrefix string) *Scope {
		sp := &Scope{
			commandMode:     mode,
			multiFuncPrefix: mfPrefix,
			visibleTracks:   []sim.Track{aal, okFlight, n123ok},
			TrackState: map[av.ADSBCallsign]*TrackState{
				aal.ADSBCallsign:      {track: aal.RadarTrack},
				okFlight.ADSBCallsign: {track: okFlight.RadarTrack},
				n123ok.ADSBCallsign:   {track: n123ok.RadarTrack},
			},
		}
		return sp
	}

	type callRecord struct {
		cmd      string
		override sim.CommandOverride
		detail   string
	}

	t.Run("terminate control leading, trailing, spaces, and non-override", func(t *testing.T) {
		var got callRecord
		cmds := makeCommandHandlers(
			"[TRK_ACID]|[TRK_BCN]|[TRK_INDEX]|[SLEW]",
			func(ov sim.CommandOverride, trk *sim.Track) {
				got = callRecord{cmd: "delete", override: ov, detail: string(trk.FlightPlan.ACID)}
			},
			"[FIELD]",
			func(sim.CommandOverride, string) error {
				return ErrNoFlight
			},
			"ALL",
			func() {
				got = callRecord{cmd: "all"}
			},
		)

		cases := []struct {
			entry   string
			click   *sim.Track
			want    callRecord
			wantErr error
		}{
			{"AAL123", nil, callRecord{"delete", sim.NoCommandOverride, "AAL123"}, nil},
			{"OK AAL123", nil, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			{" OK AAL123", nil, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			{"AAL123 OK", nil, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			{"AAL123 OK ", nil, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			// Space between OK and ACID is mandatory (2.9.4 rule 5)
			{"OKAAL123", nil, callRecord{}, ErrNoFlight},
			// Space after variable-length ACID is mandatory (2.9.4 rule 2)
			{"AAL123OK", nil, callRecord{}, ErrNoFlight},
			// Real ACIDs starting or ending with OK match normally without override
			{"OK1234", nil, callRecord{"delete", sim.NoCommandOverride, "OK1234"}, nil},
			{"N123OK", nil, callRecord{"delete", sim.NoCommandOverride, "N123OK"}, nil},
			{"OK N123OK", nil, callRecord{"delete", sim.WithCommandOverride, "N123OK"}, nil},
			{"N123OK OK", nil, callRecord{"delete", sim.WithCommandOverride, "N123OK"}, nil},
			// Fixed-length beacon codes allow trailing OK with or without space
			{"1234", nil, callRecord{"delete", sim.NoCommandOverride, "AAL123"}, nil},
			{"OK 1234", nil, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			{"1234 OK", nil, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			{"1234OK", nil, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			// Slew with OK
			{"", &aal, callRecord{"delete", sim.NoCommandOverride, "AAL123"}, nil},
			{"OK", &aal, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			{" OK", &aal, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			{"OK ", &aal, callRecord{"delete", sim.WithCommandOverride, "AAL123"}, nil},
			// Non-override command ALL rejects OK with OVERRIDE NOT ALLOWED
			{"ALL", nil, callRecord{"all", sim.NoCommandOverride, ""}, nil},
			{"OK ALL", nil, callRecord{}, ErrOverrideNotAllowed},
			{"ALL OK", nil, callRecord{}, ErrOverrideNotAllowed},
			// ALLOK without space is not ALL+OK; falls through to [FIELD] -> NO FLIGHT
			{"ALLOK", nil, callRecord{}, ErrNoFlight},
			// Non-existent flight with OK returns NO FLIGHT, not OVERRIDE NOT ALLOWED
			{"OK BOGUS", nil, callRecord{}, ErrNoFlight},
			{"BOGUS OK", nil, callRecord{}, ErrNoFlight},
			// Duplicate OK is rejected
			{"OK AAL123 OK", nil, callRecord{}, ErrCommandFormat},
		}

		for _, tc := range cases {
			got = callRecord{}
			sp := newScope(CommandModeTerminateControl, "")
			input := &CommandInput{text: tc.entry, clickedTrack: tc.click, hasClick: tc.click != nil}
			_, err, handled := sp.dispatchCommand(ctx, cmds, input)
			if !handled && err == nil {
				err = ErrCommandFormat
			}
			if err != tc.wantErr {
				t.Errorf("TERM CNTL %q (click=%v): err=%v, want %v (got=%+v)", tc.entry, tc.click != nil, err, tc.wantErr, got)
				continue
			}
			if err == nil && got != tc.want {
				t.Errorf("TERM CNTL %q (click=%v): got %+v, want %+v", tc.entry, tc.click != nil, got, tc.want)
			}
		}
	})

	t.Run("multifunc prefixes, regular commands ending in OK, and non-override", func(t *testing.T) {
		var got callRecord
		cmds := makeCommandHandlers(
			"H[TRK_ACID] [FP_RNAV|FP_NUM_ACTYPE_EQ|FP_RULES]",
			func(ov sim.CommandOverride, trk *sim.Track, spec sim.FlightPlanSpecifier) {
				got = callRecord{cmd: "H", override: ov, detail: spec.AircraftType.GetOr("")}
			},
			"Y[TRK_ACID] [FP_SP1|FP_PLUS_SP2|FP_ALT_P]",
			func(ov sim.CommandOverride, trk *sim.Track, spec sim.FlightPlanSpecifier) {
				got = callRecord{cmd: "Yset", override: ov, detail: spec.Scratchpad.GetOr("") + spec.SecondaryScratchpad.GetOr("")}
			},
			"Y[FP_SP1|FP_PLUS_SP2|FP_ALT_P][SLEW]",
			func(ov sim.CommandOverride, trk *sim.Track, spec sim.FlightPlanSpecifier) {
				got = callRecord{cmd: "Ysetslew", override: ov, detail: spec.Scratchpad.GetOr("") + spec.SecondaryScratchpad.GetOr("")}
			},
			"Y[TRK_ACID]|Y[SLEW]",
			func(ov sim.CommandOverride, trk *sim.Track) {
				got = callRecord{cmd: "Ydel1", override: ov, detail: string(trk.FlightPlan.ACID)}
			},
			"Y+[TRK_ACID]|Y+[SLEW]",
			func(ov sim.CommandOverride, trk *sim.Track) {
				got = callRecord{cmd: "Ydel2", override: ov, detail: string(trk.FlightPlan.ACID)}
			},
			"ZZ [TRK_ACID]|ZZ [TRK_BCN]|ZZ[SLEW]",
			func(ov sim.CommandOverride, trk *sim.Track) {
				got = callRecord{cmd: "ZZ", override: ov, detail: string(trk.FlightPlan.ACID)}
			},
			"O* [TRK_ACID]|O* [SLEW]|O*[SLEW]",
			func(ov sim.CommandOverride, trk *sim.Track) {
				got = callRecord{cmd: "O*", override: ov, detail: string(trk.FlightPlan.ACID)}
			},
			"L[NUM:2] [TRK_ACID]|L[NUM:2][SLEW]",
			func(ov sim.CommandOverride, trk *sim.Track, dir int) {
				got = callRecord{cmd: "L", override: ov, detail: string(trk.FlightPlan.ACID)}
			},
			"S[FIELD:1][ALL_TEXT]",
			func(alpha, text string) {
				got = callRecord{cmd: "S", detail: alpha + ":" + text}
			},
			"D[TRK_ACID]",
			func(trk *sim.Track) {
				got = callRecord{cmd: "D", detail: string(trk.FlightPlan.ACID)}
			},
			"M[SLEW]",
			func(trk *sim.Track) {
				got = callRecord{cmd: "MmodeC", detail: string(trk.FlightPlan.ACID)}
			},
			"M[TRK_ACID] [*FP_TRI_SP1|FP_ALT_A]",
			func(ov sim.CommandOverride, trk *sim.Track, spec sim.FlightPlanSpecifier) {
				detail := spec.Scratchpad.GetOr("")
				if spec.AssignedAltitude.IsSet {
					detail = "ALT"
				}
				got = callRecord{cmd: "Mmod", override: ov, detail: detail}
			},
		)

		cases := []struct {
			prefix  string
			entry   string
			click   *sim.Track
			want    callRecord
			wantErr error
		}{
			// Aircraft type ending in OK must NOT be treated as override
			{"H", "AAL123 BOOK", nil, callRecord{"H", sim.NoCommandOverride, "BOOK"}, nil},
			{"H", "AAL123 BOOK OK", nil, callRecord{"H", sim.WithCommandOverride, "BOOK"}, nil},
			{"H", "OK AAL123 BOOK", nil, callRecord{"H", sim.WithCommandOverride, "BOOK"}, nil},
			// Invalid AC type ending in OK without space must NOT strip OK
			{"H", "AAL123 B737OK", nil, callRecord{}, ErrCommandFormat},
			// Trailing space-separated OK on Y deletes SP1 with override (matches leading OK)
			{"Y", "AAL123 OK", nil, callRecord{"Ydel1", sim.WithCommandOverride, "AAL123"}, nil},
			// Scratchpad set to "OK" with leading override
			{"Y", "OK AAL123 OK", nil, callRecord{"Yset", sim.WithCommandOverride, "OK"}, nil},
			{"Y", "OK OK", &aal, callRecord{"Ysetslew", sim.WithCommandOverride, "OK"}, nil},
			// Scratchpad #2 set to "OK" via slew
			{"Y", "+OK", &aal, callRecord{"Ysetslew", sim.NoCommandOverride, "OK"}, nil},
			{"Y", "OK +OK", &aal, callRecord{"Ysetslew", sim.WithCommandOverride, "OK"}, nil},
			// Modify FP with greedy matcher and trailing OK
			{"M", "AAL123 050 OK", nil, callRecord{"Mmod", sim.WithCommandOverride, "ALT"}, nil},
			{"M", "AAL123 " + STARSTriangleCharacter + "OK", nil, callRecord{"Mmod", sim.NoCommandOverride, "OK"}, nil},
			{"M", "AAL123 " + STARSTriangleCharacter + "OK OK", nil, callRecord{"Mmod", sim.WithCommandOverride, "OK"}, nil},
			// Delete SP1 / SP2 with override
			{"Y", "OK AAL123", nil, callRecord{"Ydel1", sim.WithCommandOverride, "AAL123"}, nil},
			{"Y", "OK", &aal, callRecord{"Ydel1", sim.WithCommandOverride, "AAL123"}, nil},
			{"Y", " OK", &aal, callRecord{"Ydel1", sim.WithCommandOverride, "AAL123"}, nil},
			{"Y", "+ OK AAL123", nil, callRecord{"Ydel2", sim.WithCommandOverride, "AAL123"}, nil},
			{"Y", "OK +AAL123", nil, callRecord{"Ydel2", sim.WithCommandOverride, "AAL123"}, nil},
			{"Y", "+AAL123 OK", nil, callRecord{"Ydel2", sim.WithCommandOverride, "AAL123"}, nil},
			{"Y", "+ OK", &aal, callRecord{"Ydel2", sim.WithCommandOverride, "AAL123"}, nil},
			{"Y", "OK+", &aal, callRecord{"Ydel2", sim.WithCommandOverride, "AAL123"}, nil},
			// 2-char MultiFunc prefix ZZ
			{"Z", "Z OK AAL123", nil, callRecord{"ZZ", sim.WithCommandOverride, "AAL123"}, nil},
			{"Z", "ZOK AAL123", nil, callRecord{"ZZ", sim.WithCommandOverride, "AAL123"}, nil},
			{"Z", "Z AAL123 OK", nil, callRecord{"ZZ", sim.WithCommandOverride, "AAL123"}, nil},
			{"Z", "Z 1234OK", nil, callRecord{"ZZ", sim.WithCommandOverride, "AAL123"}, nil},
			{"Z", "Z OK", &aal, callRecord{"ZZ", sim.WithCommandOverride, "AAL123"}, nil},
			{"Z", "ZOK", &aal, callRecord{"ZZ", sim.WithCommandOverride, "AAL123"}, nil},
			{"Z", "ZOKAAL123", nil, callRecord{}, ErrCommandFormat},
			// 2-char MultiFunc prefix O*
			{"O", "* OK AAL123", nil, callRecord{"O*", sim.WithCommandOverride, "AAL123"}, nil},
			{"O", "*OK AAL123", nil, callRecord{"O*", sim.WithCommandOverride, "AAL123"}, nil},
			{"O", "* AAL123 OK", nil, callRecord{"O*", sim.WithCommandOverride, "AAL123"}, nil},
			{"O", "* OK", &aal, callRecord{"O*", sim.WithCommandOverride, "AAL123"}, nil},
			{"O", "*OK", &aal, callRecord{"O*", sim.WithCommandOverride, "AAL123"}, nil},
			// Leader line L77 with leading/trailing OK (space optional before/after digits)
			{"L", "OK 77 AAL123", nil, callRecord{"L", sim.WithCommandOverride, "AAL123"}, nil},
			{"L", "OK77 AAL123", nil, callRecord{"L", sim.WithCommandOverride, "AAL123"}, nil},
			{"L", "77 AAL123 OK", nil, callRecord{"L", sim.WithCommandOverride, "AAL123"}, nil},
			{"L", "77 OK", &aal, callRecord{"L", sim.WithCommandOverride, "AAL123"}, nil},
			{"L", "77OK", &aal, callRecord{"L", sim.WithCommandOverride, "AAL123"}, nil},
			// GI text ending in OK must NOT trigger override
			{"S", "A EVERYTHING IS OK", nil, callRecord{"S", sim.NoCommandOverride, "A: EVERYTHING IS OK"}, nil},
			{"S", "A OK", nil, callRecord{"S", sim.NoCommandOverride, "A: OK"}, nil},
			// Non-override MultiFunc commands return OVERRIDE NOT ALLOWED
			{"D", "OK AAL123", nil, callRecord{}, ErrOverrideNotAllowed},
			{"D", "AAL123 OK", nil, callRecord{}, ErrOverrideNotAllowed},
			{"M", "OK", &aal, callRecord{}, ErrOverrideNotAllowed},
			{"M", " OK", &aal, callRecord{}, ErrOverrideNotAllowed},
		}

		for _, tc := range cases {
			got = callRecord{}
			sp := newScope(CommandModeMultiFunc, tc.prefix)
			input := &CommandInput{text: tc.prefix + tc.entry, clickedTrack: tc.click, hasClick: tc.click != nil}
			_, err, handled := sp.dispatchCommand(ctx, cmds, input)
			if !handled && err == nil {
				err = ErrCommandFormat
			}
			if err != tc.wantErr {
				t.Errorf("MF %s+%q (click=%v): err=%v, want %v (got=%+v)", tc.prefix, tc.entry, tc.click != nil, err, tc.wantErr, got)
				continue
			}
			if err == nil && got != tc.want {
				t.Errorf("MF %s+%q (click=%v): got %+v, want %+v", tc.prefix, tc.entry, tc.click != nil, got, tc.want)
			}
		}
	})

	t.Run("handoff and initiate control disambiguation", func(t *testing.T) {
		var got callRecord
		hoCmds := makeCommandHandlers(
			"[TCP1][SLEW]|[TCP2][SLEW]|[TCP1] [TRK_ACID]|[TCP2] [TRK_ACID]",
			func(ov sim.CommandOverride, tcp string, trk *sim.Track) {
				got = callRecord{cmd: "ho", override: ov, detail: tcp + ":" + string(trk.FlightPlan.ACID)}
			},
			STARSTriangleCharacter+"[SLEW]|"+STARSTriangleCharacter+" [TRK_ACID]",
			func(ov sim.CommandOverride, trk *sim.Track) {
				got = callRecord{cmd: "ahop", override: ov, detail: string(trk.FlightPlan.ACID)}
			},
			"CE",
			func() {
				got = callRecord{cmd: "ce"}
			},
		)

		for _, tc := range []struct {
			entry   string
			click   *sim.Track
			want    callRecord
			wantErr error
		}{
			{"OK 2B AAL123", nil, callRecord{"ho", sim.WithCommandOverride, "2B:AAL123"}, nil},
			{"OK2B AAL123", nil, callRecord{"ho", sim.WithCommandOverride, "2B:AAL123"}, nil},
			{"2B AAL123 OK", nil, callRecord{"ho", sim.WithCommandOverride, "2B:AAL123"}, nil},
			{"OK 2B", &aal, callRecord{"ho", sim.WithCommandOverride, "2B:AAL123"}, nil},
			{"2B OK", &aal, callRecord{"ho", sim.WithCommandOverride, "2B:AAL123"}, nil},
			{"2BOK", &aal, callRecord{"ho", sim.WithCommandOverride, "2B:AAL123"}, nil},
			{"OK " + STARSTriangleCharacter + " AAL123", nil, callRecord{"ahop", sim.WithCommandOverride, "AAL123"}, nil},
			{STARSTriangleCharacter + " OK AAL123", nil, callRecord{"ahop", sim.WithCommandOverride, "AAL123"}, nil},
			{STARSTriangleCharacter + " AAL123 OK", nil, callRecord{"ahop", sim.WithCommandOverride, "AAL123"}, nil},
			{"OK" + STARSTriangleCharacter, &aal, callRecord{"ahop", sim.WithCommandOverride, "AAL123"}, nil},
			{STARSTriangleCharacter + "OK", &aal, callRecord{"ahop", sim.WithCommandOverride, "AAL123"}, nil},
			{"CE OK", nil, callRecord{}, ErrOverrideNotAllowed},
			{"OK CE", nil, callRecord{}, ErrOverrideNotAllowed},
			{"CEOK", nil, callRecord{}, ErrCommandFormat},
		} {
			got = callRecord{}
			sp := newScope(CommandModeHandOff, "")
			input := &CommandInput{text: tc.entry, clickedTrack: tc.click, hasClick: tc.click != nil}
			_, err, handled := sp.dispatchCommand(ctx, hoCmds, input)
			if !handled && err == nil {
				err = ErrCommandFormat
			}
			if err != tc.wantErr {
				t.Errorf("HND OFF %q: err=%v, want %v", tc.entry, err, tc.wantErr)
				continue
			}
			if err == nil && got != tc.want {
				t.Errorf("HND OFF %q: got %+v, want %+v", tc.entry, got, tc.want)
			}
		}

		// INIT CNTL: OK 1234 and 1234 OK must unsuspend beacon 1234 with override
		// rather than creating a new pending FP named "OK" or setting scratchpad "OK".
		// When the track is not suspended, the handler error is final (no fallthrough).
		var suspended bool
		icCmds := makeCommandHandlers(
			"[TRK_ACID]|[TRK_BCN]",
			func(ov sim.CommandOverride, trk *sim.Track) error {
				if !suspended {
					return ErrIllegalTrack
				}
				got = callRecord{cmd: "unsuspend", override: ov, detail: string(trk.FlightPlan.ACID)}
				return nil
			},
			"[TRK_ACID] [*FP_SP1]",
			func(ov sim.CommandOverride, trk *sim.Track, spec sim.FlightPlanSpecifier) error {
				if !suspended {
					return ErrIllegalTrack
				}
				got = callRecord{cmd: "unsuspendsp1", override: ov, detail: spec.Scratchpad.GetOr("")}
				return nil
			},
			"[*FP_SP1|FP_TRI_SP1|FP_PLUS_SP2][SLEW]",
			func(ov sim.CommandOverride, trk *sim.Track, spec sim.FlightPlanSpecifier) {
				got = callRecord{cmd: "unsuspendslew", override: ov, detail: spec.Scratchpad.GetOr("")}
			},
			"[FP_ACID] [FP_BEACON]",
			func(spec sim.FlightPlanSpecifier) {
				got = callRecord{cmd: "create", detail: string(spec.ACID.GetOr(""))}
			},
		)

		sp := newScope(CommandModeInitiateControl, "")
		suspended = true
		got = callRecord{}
		if _, err, handled := sp.dispatchCommand(ctx, icCmds, &CommandInput{text: "OK 1234"}); !handled || err != nil {
			t.Fatalf("INIT CNTL OK 1234: handled=%v err=%v", handled, err)
		}
		if got != (callRecord{"unsuspend", sim.WithCommandOverride, "AAL123"}) {
			t.Errorf("INIT CNTL OK 1234: got %+v, want unsuspend with override", got)
		}

		// Trailing OK on INIT CNTL unsuspends with override rather than setting SP1="OK".
		got = callRecord{}
		if _, err, handled := sp.dispatchCommand(ctx, icCmds, &CommandInput{text: "AAL123 OK"}); !handled || err != nil {
			t.Fatalf("INIT CNTL AAL123 OK: handled=%v err=%v", handled, err)
		}
		if got != (callRecord{"unsuspend", sim.WithCommandOverride, "AAL123"}) {
			t.Errorf("INIT CNTL AAL123 OK: got %+v, want unsuspend with override", got)
		}

		// Trailing OK after a scratchpad does not get consumed by greedyMatcher.
		got = callRecord{}
		if _, err, handled := sp.dispatchCommand(ctx, icCmds, &CommandInput{text: "AAL123 TST OK"}); !handled || err != nil {
			t.Fatalf("INIT CNTL AAL123 TST OK: handled=%v err=%v", handled, err)
		}
		if got != (callRecord{"unsuspendsp1", sim.WithCommandOverride, "TST"}) {
			t.Errorf("INIT CNTL AAL123 TST OK: got %+v, want unsuspendsp1 TST with override", got)
		}

		// Non-suspended track: failed override handler must not fall through to create FP "OK".
		suspended = false
		got = callRecord{}
		if _, err, handled := sp.dispatchCommand(ctx, icCmds, &CommandInput{text: "OK 1234"}); !handled || err != ErrIllegalTrack {
			t.Errorf("INIT CNTL OK 1234 (not suspended): handled=%v err=%v got=%+v, want ErrIllegalTrack", handled, err, got)
		}
		got = callRecord{}
		if _, err, handled := sp.dispatchCommand(ctx, icCmds, &CommandInput{text: "1234 OK"}); !handled || err != ErrIllegalTrack {
			t.Errorf("INIT CNTL 1234 OK (not suspended): handled=%v err=%v got=%+v, want ErrIllegalTrack", handled, err, got)
		}

		got = callRecord{}
		if _, err, handled := sp.dispatchCommand(ctx, icCmds, &CommandInput{text: "OK", clickedTrack: &aal, hasClick: true}); !handled || err != nil {
			t.Fatalf("INIT CNTL OK[SLEW]: handled=%v err=%v", handled, err)
		}
		if got != (callRecord{"unsuspendslew", sim.WithCommandOverride, ""}) {
			t.Errorf("INIT CNTL OK[SLEW]: got %+v, want unsuspendslew with override", got)
		}
	})

	t.Run("implied commands never allow command logic override", func(t *testing.T) {
		var got callRecord
		cmds := makeCommandHandlers(
			"[TCP2][SLEW]",
			func(ov sim.CommandOverride, tcp string, trk *sim.Track) {
				got = callRecord{cmd: "ho", override: ov, detail: tcp}
			},
			"[FP_IMPLIED_SP1][SLEW]",
			func(spec sim.FlightPlanSpecifier, trk *sim.Track) {
				got = callRecord{cmd: "sp1", detail: spec.Scratchpad.GetOr("")}
			},
		)

		sp := newScope(CommandModeNone, "")
		// "OK" + slew is implied SP1 = "OK", never override.
		if _, err, handled := sp.dispatchCommand(ctx, cmds, &CommandInput{text: "OK", clickedTrack: &aal, hasClick: true}); !handled || err != nil {
			t.Fatalf("implied OK[SLEW]: handled=%v err=%v", handled, err)
		}
		if got != (callRecord{"sp1", sim.NoCommandOverride, "OK"}) {
			t.Errorf("implied OK[SLEW]: got %+v, want sp1=OK", got)
		}

		// "OK 2B" + slew and "2B OK" + slew must fail in implied mode.
		for _, entry := range []string{"OK 2B", "2B OK", "2BOK"} {
			if _, err, handled := sp.dispatchCommand(ctx, cmds, &CommandInput{text: entry, clickedTrack: &aal, hasClick: true}); handled || err != nil {
				t.Errorf("implied %q[SLEW]: handled=%v err=%v, want unhandled", entry, handled, err)
			}
		}
	})
}
