// stars/fuzz.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// for race checking:
// % go run -race ./cmd/viceserver
// % go run ./cmd/vice -starsrandoms -server localhost
//
// alternatively, just:
// % go run ./cmd/vice -starsrandoms
// or:
// % while go run ./cmd/vice -starsrandoms; do :; done

package stars

import (
	"fmt"
	"strings"
	"time"

	"github.com/mmp/vice/client"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// Fuzz testing default values.
const (
	DefaultFuzzMutationRate     = 0.1
	DefaultFuzzTotalFrames      = 3600 // 1 hour of simulated time at 1 sim step / second
	DefaultFuzzCommandsPerFrame = 10
	DefaultFuzzSimRate          = 20   // Max sim speed
	DefaultFuzzLogInterval      = 6000 // Commands between periodic logs
)

func fuzzLog(format string, args ...any) {
	// fmt.Printf(format, args...)
}

// FuzzConfig controls fuzz test behavior.
type FuzzConfig struct {
	MutationRate     float32 // Probability of mutating valid input (default 0.1)
	Seed             uint64  // Random seed (0 = time-based)
	TotalFrames      int     // Total frames to run (0 = DefaultFuzzTotalFrames)
	CommandsPerFrame int     // Commands to execute per frame (0 = DefaultFuzzCommandsPerFrame)
}

// FuzzController orchestrates fuzz testing of STARS commands.
type FuzzController struct {
	sp            *Scope
	specs         []CommandSpec
	targetGenSpec *CommandSpec // The [ALL_TEXT] target-gen spec for pilot commands
	r             *rand.Rand
	lg            *log.Logger
	seed          uint64

	// Config
	mutationRate     float32
	totalFrames      int
	commandsPerFrame int

	// State
	frameCount  int
	initialized bool

	// Statistics
	commandsTried   int
	commandsHandled int
	commandsError   int
	byMode          map[CommandMode]*ModeStats
}

// ModeStats tracks statistics per command mode.
type ModeStats struct {
	Tried   int
	Handled int
	Errors  int
}

// NewFuzzController creates a new FuzzController for testing STARS commands.
func NewFuzzController(sp *Scope, cfg FuzzConfig, lg *log.Logger) *FuzzController {
	seed := cfg.Seed
	if seed == 0 {
		seed = uint64(time.Now().UnixNano())
	}

	mutationRate := cfg.MutationRate
	if mutationRate <= 0 {
		mutationRate = DefaultFuzzMutationRate
	}

	totalFrames := cfg.TotalFrames
	if totalFrames <= 0 {
		totalFrames = DefaultFuzzTotalFrames
	}

	commandsPerFrame := cfg.CommandsPerFrame
	if commandsPerFrame <= 0 {
		commandsPerFrame = DefaultFuzzCommandsPerFrame
	}

	allSpecs := BuildCommandSpecs()

	// Filter out dangerous/unwanted commands:
	// - "P" = pause sim
	// - "/..." = chat messages (we want aircraft commands, not chat)
	var specs []CommandSpec
	for _, spec := range allSpecs {
		if spec.OrigSpec == "P" {
			continue
		}
		if len(spec.OrigSpec) > 0 && spec.OrigSpec[0] == '/' {
			continue
		}
		specs = append(specs, spec)
	}

	// Find the target-gen [ALL_TEXT] spec for pilot commands
	var targetGenSpec *CommandSpec
	for i := range specs {
		if specs[i].Mode == CommandModeTargetGen && specs[i].OrigSpec == "[ALL_TEXT]" {
			targetGenSpec = &specs[i]
			break
		}
	}

	r := rand.Make()
	r.Seed(seed)
	fc := &FuzzController{
		sp:               sp,
		specs:            specs,
		targetGenSpec:    targetGenSpec,
		r:                r,
		lg:               lg,
		seed:             seed,
		mutationRate:     mutationRate,
		totalFrames:      totalFrames,
		commandsPerFrame: commandsPerFrame,
		byMode:           make(map[CommandMode]*ModeStats),
	}

	fuzzLog("[FUZZ] Initialized with seed: %d, %d command specs\n", seed, len(fc.specs))
	if targetGenSpec != nil {
		fuzzLog("[FUZZ] Found target-gen spec for pilot commands\n")
	}
	return fc
}

// ExecuteRandomCommand generates and executes a random command.
func (fc *FuzzController) ExecuteRandomCommand(ctx *scope.Context) {
	fc.commandsTried++

	// Build generator context with current state
	genCtx := &GeneratorContext{
		SP: fc.sp,
	}

	// Select a target track for aircraft commands
	var targetTrack *sim.Track
	if len(fc.sp.visibleTracks) > 0 {
		trk := fc.sp.visibleTracks[fc.r.Intn(len(fc.sp.visibleTracks))]
		genCtx.TargetTrack = &trk
		targetTrack = &trk
	}

	// Filter to tracks the user actually controls for target-gen commands.
	// CallsignsFromACIDSuffix requires the user to control the position whose
	// frequency the pilot is on, so we must filter the same way to ensure
	// commands will actually execute.
	var controlledTracks []sim.Track
	var seenControllers = make(map[string]bool)
	for _, trk := range fc.sp.visibleTracks {
		if ac, ok := ctx.Client.State.OnFrequency[trk.ADSBCallsign]; ok {
			seenControllers[string(ac.ControllerFrequency)] = true
			// Only include tracks where user controls the position
			if ctx.UserControlsPosition(ac.ControllerFrequency) || ctx.TCWIsPrivileged(ctx.UserTCW) {
				controlledTracks = append(controlledTracks, trk)
			}
		}
	}
	if fc.commandsTried%DefaultFuzzLogInterval == 0 {
		fuzzLog("[FUZZ] UserTCW=%q, privileged=%v, seen controllers: %v, controlled tracks: %d, visible: %d\n",
			ctx.UserTCW, ctx.TCWIsPrivileged(ctx.UserTCW), seenControllers, len(controlledTracks), len(fc.sp.visibleTracks))
	}

	// 10% of the time, force a target-gen pilot command if we have controlled tracks and a spec
	forceTargetGen := fc.r.Float32() < 0.1 && fc.targetGenSpec != nil && len(controlledTracks) > 0

	var spec CommandSpec
	if forceTargetGen {
		spec = *fc.targetGenSpec
		// For target-gen, select from controlled tracks
		trk := controlledTracks[fc.r.Intn(len(controlledTracks))]
		genCtx.TargetTrack = &trk
		targetTrack = &trk
	} else {
		// Select a random command spec
		spec = fc.specs[fc.r.Intn(len(fc.specs))]
	}
	genCtx.CommandMode = spec.Mode

	// Generate input
	result := spec.Generate(fc.r, genCtx)
	if forceTargetGen && targetTrack != nil && targetTrack.IsAssociated() {
		result.Text = string(targetTrack.FlightPlan.ACID) + " " + result.Text
	}

	// Optionally mutate (but not forced target-gen commands - we want those to succeed)
	if !forceTargetGen && fc.r.Float32() < fc.mutationRate {
		result.Text = fc.mutate(result.Text)
	}

	// Set command mode
	fc.sp.commandMode = spec.Mode

	// Log the command being run
	fuzzLog("[FUZZ] mode=%v cmd=%q click=%v\n", spec.Mode, result.Text, result.NeedsClick)

	// Build transforms (needed for position parsing)
	ps := fc.sp.currentPrefs()
	ctr := ps.DefaultCenter
	if ps.UseUserCenter {
		ctr = ps.UserCenter
	}
	transforms := scope.GetTransformations(ctx.DrawExtent, ctx.NmPerLongitude,
		ctr, float32(ps.Range), ctx.MagneticVariation)

	// Execute command
	_, err, handled := fc.sp.tryExecuteUserCommand(
		ctx, result.Text, result.Track, result.NeedsClick,
		[2]float32{float32(fc.r.Intn(int(ctx.DrawExtent.Width()))), float32(fc.r.Intn(int(ctx.DrawExtent.Height())))}, // random mouse pos
		transforms, nil, nil,
	)

	// Update stats
	modeStats := fc.byMode[spec.Mode]
	if modeStats == nil {
		modeStats = &ModeStats{}
		fc.byMode[spec.Mode] = modeStats
	}
	modeStats.Tried++

	if handled {
		fc.commandsHandled++
		modeStats.Handled++
	}
	if err != nil {
		fc.commandsError++
		modeStats.Errors++
	}

	// Clear transient handlers to avoid accumulation
	fc.sp.transientCommandHandlers = nil
}

// mutate randomly modifies the input string.
func (fc *FuzzController) mutate(text string) string {
	if len(text) == 0 {
		return text
	}

	switch fc.r.Intn(5) {
	case 0: // Delete random character
		i := fc.r.Intn(len(text))
		return text[:i] + text[i+1:]
	case 1: // Insert random character
		i := fc.r.Intn(len(text) + 1)
		ch := fc.randomChar()
		return text[:i] + string(ch) + text[i:]
	case 2: // Replace random character
		i := fc.r.Intn(len(text))
		return text[:i] + string(fc.randomChar()) + text[i+1:]
	case 3: // Truncate
		return text[:fc.r.Intn(len(text))]
	case 4: // Append garbage
		var sb strings.Builder
		for range fc.r.IntRange(1, 5) {
			sb.WriteString(string(fc.randomChar()))
		}
		return text + sb.String()
	}
	return text
}

// randomChar returns a random alphanumeric character.
func (fc *FuzzController) randomChar() byte {
	if fc.r.Float32() < 0.7 {
		return 'A' + byte(fc.r.Intn(26))
	}
	return '0' + byte(fc.r.Intn(10))
}

// PrintStatistics outputs the fuzz testing statistics.
func (fc *FuzzController) PrintStatistics() {
	fmt.Printf("\n=== STARS Fuzz Test Results ===\n")
	fmt.Printf("Seed:              %d\n", fc.seed)
	fmt.Printf("Commands tried:    %d\n", fc.commandsTried)
	if fc.commandsTried > 0 {
		fmt.Printf("Commands handled:  %d (%.1f%%)\n",
			fc.commandsHandled, 100*float64(fc.commandsHandled)/float64(fc.commandsTried))
		fmt.Printf("Commands error:    %d (%.1f%%)\n",
			fc.commandsError, 100*float64(fc.commandsError)/float64(fc.commandsTried))
	}

	fmt.Printf("\nPer-mode breakdown:\n")
	for mode, stats := range util.SortedMap(fc.byMode) {
		if stats.Tried > 0 {
			fmt.Printf("  %v: tried=%d handled=%d (%.1f%%) errors=%d\n",
				CommandMode(mode).PreviewString(fc.sp), stats.Tried, stats.Handled,
				100*float64(stats.Handled)/float64(stats.Tried), stats.Errors)
		}
	}
}

// ExecuteFrame runs one frame of fuzz testing. It handles initialization
// on the first frame and executes the configured number of commands.
// Returns true if testing should continue.
func (fc *FuzzController) ExecuteFrame(ctx *scope.Context, c *client.ControlClient) bool {
	if !fc.initialized {
		c.SetSimRate(DefaultFuzzSimRate)
		fuzzLog("[FUZZ] Set sim rate to %dx\n", DefaultFuzzSimRate)
		fc.initialized = true
	}

	for range fc.commandsPerFrame {
		fc.ExecuteRandomCommand(ctx)
	}
	fc.frameCount++

	return fc.frameCount < fc.totalFrames
}

// ShouldContinue returns true if fuzz testing should continue.
func (fc *FuzzController) ShouldContinue() bool {
	return fc.frameCount < fc.totalFrames
}

// FrameCount returns the number of frames executed so far.
func (fc *FuzzController) FrameCount() int {
	return fc.frameCount
}
