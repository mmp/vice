// stars/cmdcustom.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// Custom/special commands that aren't real-world STARS commands

package stars

import (
	"fmt"
	"log/slog"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"github.com/goforj/godump"
)

func registerCustomCommands() {
	registerCommand(CommandModeNone, ".BOUNDS", func(sp *Scope) { sp.showTRACONBoundary = !sp.showTRACONBoundary })

	// Mode-switching commands
	registerCommand(CommandModeNone, ".DRAWROUTE", func(sp *Scope, ctx *scope.Context) CommandStatus {
		sp.setCommandMode(ctx, CommandModeDrawRoute)
		return CommandStatus{Clear: ClearInput}
	})

	// Display toggles
	registerCommand(CommandModeNone, ".ROUTE", func(sp *Scope) { sp.drawRouteAircraft = "" })

	// .ROUTE[SLEW]: Draw route for clicked aircraft
	registerCommand(CommandModeNone, ".ROUTE[SLEW]", func(sp *Scope, trk *sim.Track) {
		sp.drawRouteAircraft = trk.ADSBCallsign
	})

	registerCommand(CommandModeNone, ".VFR", func(sp *Scope) { sp.showVFRAirports = !sp.showVFRAirports })

	// .WIND: Enter wind drawing mode
	registerCommand(CommandModeNone, ".WIND", func(sp *Scope, ctx *scope.Context) CommandStatus {
		sp.setCommandMode(ctx, CommandModeDrawWind)
		if sp.atmosGrid == nil {
			ctx.Client.GetAtmosGrid(ctx.InterpolatedSimTime.Time(),
				func(ag *wx.AtmosGrid, err error) {
					if err != nil {
						ctx.Lg.Errorf("%v", err)
					} else {
						sp.atmosGrid = ag
						sp.windDrawAltitudeIndex = sp.minWindDrawAltitudeIndex(ctx)
					}
				})
		}
		sp.windDrawAltitudeIndex = sp.minWindDrawAltitudeIndex(ctx)
		return CommandStatus{Clear: ClearInput}
	})

	// ?: print aircraft state and copy it to the clipboard
	registerCommand(CommandModeNone, "?[SLEW]", func(sp *Scope, ctx *scope.Context, trk *sim.Track) {
		ads, err := ctx.Client.GetAircraftDisplayState(trk.ADSBCallsign)
		if err != nil {
			ctx.Lg.Error("print aircraft", slog.String("callsign", string(trk.ADSBCallsign)),
				slog.Any("err", err))
		} else {
			s := ads.Spew + "\n\n\n" + godump.DumpStr(sp.TrackState[trk.ADSBCallsign])
			fmt.Println(s)
			ctx.Platform.GetClipboard().SetClipboard(util.StripANSI(s))
		}
	})

	// Capture commands (require capture.enabled)
	registerCommand(CommandModeNone, "CR", func(sp *Scope) error {
		if !sp.capture.enabled {
			return ErrCommandFormat
		}
		sp.capture.specifyingRegion = false
		sp.capture.haveRegion = false
		return nil
	})

	// CR[POS_RAW]: Set first capture region point
	registerCommand(CommandModeNone, "CR[POS_RAW]", func(sp *Scope, pos [2]float32) (CommandStatus, error) {
		if !sp.capture.enabled {
			return CommandStatus{}, ErrCommandFormat
		}
		sp.capture.specifyingRegion = true
		sp.capture.region[0] = pos
		return CommandStatus{
			Clear: ClearNone,
			CommandHandlers: makeCommandHandlers(
				"CR[POS_RAW]", func(sp *Scope, pos [2]float32) {
					sp.capture.region[1] = pos
					sp.capture.specifyingRegion = false
					sp.capture.haveRegion = true
				}),
		}, nil
	})

	registerCommand(CommandModeNone, "CS", func(sp *Scope) error {
		if !sp.capture.enabled {
			return ErrCommandFormat
		}
		sp.capture.doStill = true
		return nil
	})

	registerCommand(CommandModeNone, "CV", func(sp *Scope) error {
		if !sp.capture.enabled {
			return ErrCommandFormat
		}
		sp.capture.doVideo = !sp.capture.doVideo
		return nil
	})

	// TGT GEN / TGT GEN LOCK
	// Empty command: do nothing
	registerCommand(CommandModeTargetGen, "", func() {})

	// P: Toggle sim pause
	registerCommand(CommandModeTargetGen, "P", func(ctx *scope.Context) {
		ctx.Client.ToggleSimPause()
	})

	registerCommand(CommandModeTargetGen, "[SLEW]", func(trk *sim.Track) {})
	registerCommand(CommandModeTargetGen, "[ALL_TEXT]", targetGenAircraftCommand)
	registerCommand(CommandModeTargetGen, "[ALL_TEXT][SLEW]", targetGenClickCommand)

	registerCommand(CommandModeTargetGenLock, "", func() {})
	registerCommand(CommandModeTargetGenLock, "P", func(ctx *scope.Context) {
		ctx.Client.ToggleSimPause()
	})
	registerCommand(CommandModeTargetGenLock, "[ALL_TEXT]", targetGenAircraftCommand)
	registerCommand(CommandModeTargetGenLock, "[ALL_TEXT][SLEW]", targetGenClickCommand)

	targetGenSendMessage := func(ctx *scope.Context, text string) {
		ctx.Client.SendGlobalMessage(text)
	}
	registerCommand(CommandModeTargetGen, "/[ALL_TEXT]", targetGenSendMessage)
	registerCommand(CommandModeTargetGenLock, "/[ALL_TEXT]", targetGenSendMessage)

	// .DRAWROUTE
	registerCommand(CommandModeDrawRoute, "[POS]", func(sp *Scope, ctx *scope.Context, pos math.Point2LL) CommandStatus {
		sp.drawRoutePoints = append(sp.drawRoutePoints, pos)
		var cb []string
		for _, p := range sp.drawRoutePoints {
			cb = append(cb, strings.ReplaceAll(p.DMSString(), " ", ""))
		}
		ctx.Platform.GetClipboard().SetClipboard(strings.Join(cb, " "))
		return CommandStatus{Clear: ClearNone, Output: fmt.Sprintf("%d POINTS", len(sp.drawRoutePoints))}
	})
}

// targetGenAircraftCommand handles aircraft commands in target gen mode.
// Parses the input to extract callsign suffix and commands, then runs them.
func targetGenAircraftCommand(sp *Scope, ctx *scope.Context, input string) (CommandStatus, error) {
	if input == "" {
		return CommandStatus{}, ErrCommandFormat
	}

	// Parse callsign suffix and commands
	suffix, cmds, ok := strings.Cut(input, " ")
	if !ok {
		suffix = string(sp.tgtGenDefaultCallsign(ctx))
		cmds = input
	}

	if ctx.Client.RadioIsActive() && !ctx.TCWIsPrivileged(ctx.UserTCW) && cmds != "X" {
		// Don't allow issuing commands during pilot transmissions unless
		// it's an instructor/RPO or the command is "X" to delete an aircraft.
		return CommandStatus{Clear: ClearNone}, nil
	}

	matching := ctx.CallsignsFromACIDSuffix(suffix)

	var callsign av.ADSBCallsign
	multiple := len(matching) > 1
	if len(matching) > 0 {
		callsign = matching[0]
	} else if last := sp.tgtGenDefaultCallsign(ctx); last != "" {
		// If a valid callsign wasn't given, try the last callsign used.
		if ctx.HasAircraft(last) {
			callsign = last
		}
		// But now we're going to run all of the given input as commands.
		cmds = input
	}

	if callsign != "" {
		sp.runAircraftCommands(ctx, callsign, cmds, multiple, false)
	} else {
		return CommandStatus{}, ErrIllegalACID
	}
	return CommandStatus{}, nil
}

// targetGenClickCommand runs commands on clicked aircraft in target gen mode.
func targetGenClickCommand(sp *Scope, ctx *scope.Context, cmd string, trk *sim.Track) (CommandStatus, error) {
	if ctx.Client.RadioIsActive() && !ctx.TCWIsPrivileged(ctx.UserTCW) && cmd != "X" {
		// Don't allow issuing commands during pilot transmissions unless
		// it's an instructor/RPO or the command is "X" to delete an aircraft.
		return CommandStatus{Clear: ClearNone}, nil
	}

	if len(cmd) > 0 {
		sp.runAircraftCommands(ctx, trk.ADSBCallsign, cmd, false, true)
	}
	return CommandStatus{}, nil
}
