// stars/macros.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"strconv"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
)

// macroCommandModes maps the mode strings used in macro [MODE] prefixes
// to their corresponding CommandMode values.
var macroCommandModes = map[string]CommandMode{
	"INIT CNTL":  CommandModeInitiateControl,
	"F1":         CommandModeInitiateControl,
	"TRK RPOS":   CommandModeTrackReposition,
	"F2":         CommandModeTrackReposition,
	"TRK SUSP":   CommandModeTrackSuspend,
	"F3":         CommandModeTrackSuspend,
	"TERM CNTL":  CommandModeTerminateControl,
	"F4":         CommandModeTerminateControl,
	"HND OFF":    CommandModeHandOff,
	"F5":         CommandModeHandOff,
	"FLT DATA":   CommandModeFlightData,
	"F6":         CommandModeFlightData,
	"MULTI FUNC": CommandModeMultiFunc,
	"F7":         CommandModeMultiFunc,
	"F8":         CommandModeFMA_TSAS,
	"VFR FP":     CommandModeVFRPlan,
	"F9":         CommandModeVFRPlan,
	"F10":        CommandModeIFDT,
	"CA":         CommandModeCollisionAlert,
	"F11":        CommandModeCollisionAlert,
	"RESTR AREA": CommandModeRestrictionArea,
	"F12":        CommandModeRestrictionArea,
	"REL DEP":    CommandModeReleaseDeparture,
	"F13":        CommandModeReleaseDeparture,
	"F14":        CommandModeSite,
	"TGT GEN":    CommandModeTargetGen,
	"F15":        CommandModeTargetGen,
	"F16":        CommandModeMacro,
	"MAP":        CommandModeMaps,
}

func init() {
	sim.ValidateMacroCommandMode = func(mode string) bool {
		_, ok := macroCommandModes[mode]
		return ok
	}
}

func (sp *Scope) executeMacro(ctx *scope.Context, macro *sim.STARSMacro, inputIsSlew bool, args []string,
	mousePosition [2]float32, ghosts []*av.GhostTrack, transforms scope.Transformations) (CommandStatus, error) {

	for _, cmd := range macro.Commands {
		// Parse optional [MODE] prefix; if absent, use CommandModeNone.
		mode := CommandModeNone
		if strings.HasPrefix(cmd, "[") {
			endBracket := strings.Index(cmd, "]")
			if endBracket == -1 {
				sp.setCommandMode(ctx, CommandModeNone)
				return CommandStatus{}, ErrCommandFormat
			}
			var ok bool
			mode, ok = macroCommandModes[cmd[1:endBracket]]
			if !ok {
				sp.setCommandMode(ctx, CommandModeNone)
				return CommandStatus{}, ErrCommandFormat
			}
			cmd = cmd[endBracket+1:]
		}

		// Substitute $1..$9 with args
		for i := 1; i <= 9; i++ {
			placeholder := "$" + strconv.Itoa(i)
			var replacement string
			if i-1 < len(args) {
				replacement = args[i-1]
			}
			cmd = strings.ReplaceAll(cmd, placeholder, replacement)
		}

		// Use setCommandMode to properly reset state between sub-commands.
		sp.setCommandMode(ctx, mode)

		// For MultiFunc mode, extract the first character as the
		// multi-func prefix, matching the normal keyboard input behavior.
		if mode == CommandModeMultiFunc && len(cmd) > 0 {
			sp.multiFuncPrefix = string(cmd[0])
			cmd = cmd[1:]
		}

		var err error
		if inputIsSlew {
			_, err = sp.executeSTARSClickedCommand(ctx, cmd, mousePosition, ghosts, transforms)
		} else {
			_, err = sp.executeSTARSCommand(ctx, cmd)
		}
		if err != nil {
			sp.setCommandMode(ctx, CommandModeNone)
			return CommandStatus{}, err
		}
	}

	sp.setCommandMode(ctx, CommandModeNone)
	return CommandStatus{Output: strings.ToUpper(macro.Output)}, nil
}

// tryExecuteMacro checks all facility macros against the current command
// mode and user input. Returns matched=true if a macro was found and
// executed; the caller should fall through to built-in commands otherwise.
//
// Two-pass matching: exact-name macros take priority (pass 1), then
// parameterized catch-all macros (empty name + uses $1) act as a
// fallback (pass 2).
func (sp *Scope) tryExecuteMacro(ctx *scope.Context, input string, isSlew bool, mousePosition [2]float32,
	ghosts []*av.GhostTrack, transforms scope.Transformations) (CommandStatus, error, bool) {
	fields := strings.Fields(input)
	var inputName string
	var args []string
	if len(fields) > 0 {
		inputName, args = fields[0], fields[1:]
	}

	macros := ctx.FacilityAdaptation.STARSMacrosForConfiguration(ctx.Client.State.ConfigurationId)

	// Helper: check mode and slew match.
	modeMatches := func(macro *sim.STARSMacro) bool {
		if macro.IsSlew() != isSlew {
			return false
		}
		if mode := macro.Mode(); mode == "" {
			return sp.commandMode == CommandModeNone
		} else {
			return macroCommandModes[mode] == sp.commandMode
		}
	}

	// Pass 1: exact name match. Skip parameterized catch-alls (empty
	// name + uses $1) — those belong in pass 2.
	for i := range macros {
		macro := &macros[i]
		if macro.Name() == "" && macro.HasParameters() {
			continue
		}
		if macro.Name() != inputName || !modeMatches(macro) {
			continue
		}
		status, err := sp.executeMacro(ctx, macro, isSlew, args, mousePosition, ghosts, transforms)
		return status, err, true
	}

	// Pass 2: catch-all macros with empty name that use $1.
	// All entered words become parameters ($1, $2, ...).
	if len(fields) > 0 {
		for i := range macros {
			macro := &macros[i]
			if macro.Name() != "" || !macro.HasParameters() || !modeMatches(macro) {
				continue
			}
			status, err := sp.executeMacro(ctx, macro, isSlew, fields, mousePosition, ghosts, transforms)
			return status, err, true
		}
	}

	return CommandStatus{}, nil, false
}
