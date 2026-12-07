// stars/dcbspinners.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/util"
)

// dcbSpinner is an interface used to manage the various spinner types in
// the DCB menu. Since the various spinners generally have unique
// requirements and expectations about keyboard input, having this
// interface allows collecting all of that in the various implementations
// of the interface.
type dcbSpinner interface {
	// Label returns the text that should be shown in the DCB button.
	Label() string

	// Equal returns true if the provided spinner controls the same value
	// as this spinner.
	Equals(other dcbSpinner) bool

	// MouseWheel is called when the spinner is active and there is mouse
	// wheel input; implementations should update the underlying value
	// accordingly.
	Delta(delta int)

	// MouseDelta returns how far the mouse has to move in y for the
	// spinner's Delta() method to be called.
	MouseDelta() float32

	// KeyboardInput is called if the spinner is active and the user enters
	// text and presses enter; implementations should update the underlying
	// value accordingly. If no error is returned, then he returned command
	// mode becomes the current mode.
	KeyboardInput(text string) (CommandMode, error)

	// ModeAfter is called after the mouse button is clicked to set the
	// spinner's value or if the escape key is pressed when the spinner is
	// active; it returns the command mode that should become active next.
	ModeAfter() CommandMode
}

// drawDCBSpinner draws the provided spinner at the current location in the
// DCB. It handles mouse capture (and release) and passing mouse wheel
// events to the spinner.
func (sp *Scope) drawDCBSpinner(ctx *scope.Context, spinner dcbSpinner, commandMode CommandMode, flags dcbFlags, buttonScale float32) {
	active := sp.activeSpinner != nil && sp.activeSpinner.Equals(spinner)
	// Slightly tricky: if the user has selected a command mode via the
	// keyboard and that command mode has a single associated spinner, then
	// we want to automatically activate that one spinner.  However, two
	// command modes have multiple associated spinners and so we don't want
	// to do that trick then.
	commandModeSelected := !active && sp.commandMode == commandMode &&
		commandMode != CommandModeBriteSpinner && commandMode != CommandModeCharSizeSpinner
	clicked := sp.drawDCBButton(ctx, spinner.Label(), flags, buttonScale, active)
	if clicked && active {
		// Clicking an active spinner deselects it
		modeAfter := spinner.ModeAfter()
		if modeAfter == CommandModeNone {
			sp.resetInputState(ctx.Platform)
		} else {
			sp.commandMode = modeAfter
			sp.activeSpinner = nil
			sp.previewAreaInput = ""
			sp.transientCommandHandlers = nil
		}
		return
	}
	if (clicked && !active) || commandModeSelected {
		sp.setCommandMode(ctx, commandMode)

		if ctx.Mouse != nil {
			sp.savedMousePosition = ctx.Mouse.Pos
		}
		sp.accumMouseDeltaY = 0
		ctx.Platform.StartMouseDeltaMode()
		sp.activeSpinner = spinner

		modeAfter := spinner.ModeAfter()
		sp.installCommandHandlers(makeCommandHandlers(
			"[POS]", func(sp *Scope, ctx *scope.Context, _ math.Point2LL) CommandStatus {
				if modeAfter == CommandModeNone {
					sp.resetInputState(ctx.Platform)
					return CommandStatus{}
				}
				sp.commandMode = modeAfter
				sp.activeSpinner = nil
				sp.previewAreaInput = ""
				sp.transientCommandHandlers = nil
				return CommandStatus{Clear: ClearNone}
			},
		))
	}
	if active && ctx.Mouse != nil {
		if ctx.Mouse.Wheel[1] != 0 {
			delta := util.Select(ctx.Mouse.Wheel[1] > 0, 1, -1)
			spinner.Delta(delta)
		} else {
			sp.accumMouseDeltaY += ctx.Mouse.DeltaPos[1]
			if math.Abs(sp.accumMouseDeltaY) > spinner.MouseDelta() {
				delta := util.Select(sp.accumMouseDeltaY > 0, -1, 1)
				spinner.Delta(delta)
				sp.accumMouseDeltaY = 0
			}
		}
	}
}

type dcbRadarRangeSpinner struct {
	r *float32
}

func makeRadarRangeSpinner(r *float32) dcbSpinner {
	return &dcbRadarRangeSpinner{r}
}

func (s dcbRadarRangeSpinner) Label() string {
	return "RANGE\n" + strconv.Itoa(int(*s.r+0.5)) // print it as an int
}

func (s dcbRadarRangeSpinner) Equals(other dcbSpinner) bool {
	r, ok := other.(*dcbRadarRangeSpinner)
	return ok && r.r == s.r
}

func (s *dcbRadarRangeSpinner) Delta(delta int) {
	*s.r = math.Clamp(*s.r+float32(delta), 6, 256)
}

func (s *dcbRadarRangeSpinner) MouseDelta() float32 {
	return 1
}

func (s *dcbRadarRangeSpinner) KeyboardInput(text string) (CommandMode, error) {
	// 4-33
	if r, err := strconv.Atoi(text); err != nil {
		return CommandModeNone, ErrCommandFormat
	} else if r < 6 || r > 256 {
		return CommandModeNone, ErrRangeLimit
	} else {
		// Input numbers are ints but we store a float (for smoother
		// stepping when the mouse wheel is used to zoom the scope).
		*s.r = float32(r)
		return CommandModeNone, nil
	}
}

func (s *dcbRadarRangeSpinner) ModeAfter() CommandMode {
	return CommandModeNone
}

// dcbIntegerRangeSpinner is a generic implementation of dcbSpinner for
// managing integers in steps of 1 within a given range.
type dcbIntegerRangeSpinner struct {
	text     string
	value    *int
	min, max int
	negate   bool
}

func makeNegatedIntegerRangeSpinner(t string, v *int, min, max int) *dcbIntegerRangeSpinner {
	return &dcbIntegerRangeSpinner{text: t, value: v, min: min, max: max, negate: true}
}

func (s *dcbIntegerRangeSpinner) Label() string {
	return s.text + strconv.Itoa(*s.value)
}

func (s *dcbIntegerRangeSpinner) Equals(other dcbSpinner) bool {
	ir, ok := other.(*dcbIntegerRangeSpinner)
	return ok && ir.value == s.value
}

func (s *dcbIntegerRangeSpinner) Delta(delta int) {
	if s.negate {
		delta = -delta
	}
	*s.value = math.Clamp(*s.value+delta, s.min, s.max)
}

func (s *dcbIntegerRangeSpinner) MouseDelta() float32 {
	return 10
}

func (s *dcbIntegerRangeSpinner) KeyboardInput(text string) (CommandMode, error) {
	if v, err := strconv.Atoi(text); err != nil {
		return CommandModeNone, ErrCommandFormat
	} else if v < s.min || v > s.max {
		return CommandModeNone, ErrRangeLimit
	} else {
		*s.value = v
		return CommandModeNone, nil
	}
}

func (s *dcbIntegerRangeSpinner) ModeAfter() CommandMode {
	return CommandModeNone
}

type dcbAudioVolumeSpinner struct {
	*dcbIntegerRangeSpinner
	p  platform.Platform
	sp *Scope
}

func (s *dcbAudioVolumeSpinner) Equals(other dcbSpinner) bool {
	vs, ok := other.(*dcbAudioVolumeSpinner)
	return ok && vs.value == s.value
}

func (s *dcbAudioVolumeSpinner) Delta(delta int) {
	old := *s.value
	s.dcbIntegerRangeSpinner.Delta(delta)
	if *s.value != old {
		s.p.SetAudioVolume(*s.value)
		s.p.StopPlayAudio(s.sp.audioEffects[AudioTest])
		s.p.PlayAudioOnce(s.sp.audioEffects[AudioTest])
	}
}

func (s *dcbAudioVolumeSpinner) MouseDelta() float32 {
	return 10
}

func (s *dcbAudioVolumeSpinner) KeyboardInput(text string) (CommandMode, error) {
	old := *s.value
	mode, err := s.dcbIntegerRangeSpinner.KeyboardInput(text)
	if err == nil && *s.value != old {
		s.p.SetAudioVolume(*s.value)
		s.p.StopPlayAudio(s.sp.audioEffects[AudioTest])
		s.p.PlayAudioOnce(s.sp.audioEffects[AudioTest])
	}
	return mode, err
}

func makeAudioVolumeSpinner(p platform.Platform, sp *Scope, vol *int) *dcbAudioVolumeSpinner {
	return &dcbAudioVolumeSpinner{
		dcbIntegerRangeSpinner: makeNegatedIntegerRangeSpinner("VOL\n", vol, 1, 10),
		p:                      p,
		sp:                     sp,
	}
}

// Leader lines are integers between 0 and 7 so the IntegerRangeSpinner
// fits.
func makeLeaderLineLengthSpinner(l *int) dcbSpinner {
	return makeNegatedIntegerRangeSpinner("LDR\n", l, 0, 7)
}

type dcbLeaderLineDirectionSpinner struct {
	sp *Scope
	d  *math.CardinalOrdinalDirection
}

func makeLeaderLineDirectionSpinner(sp *Scope, dir *math.CardinalOrdinalDirection) dcbSpinner {
	return &dcbLeaderLineDirectionSpinner{sp: sp, d: dir}
}

func (s *dcbLeaderLineDirectionSpinner) Label() string {
	return "LDR DIR\n" + s.d.ShortString()
}

func (s *dcbLeaderLineDirectionSpinner) Equals(other dcbSpinner) bool {
	l, ok := other.(*dcbLeaderLineDirectionSpinner)
	return ok && l.d == s.d
}

func (s *dcbLeaderLineDirectionSpinner) Delta(delta int) {
	// The CardinalOrdinalDirection enum goes clockwise, so adding one (mod
	// 8) goes forward, and subtracting 1 (mod 8) goes backwards.
	if delta > 0 {
		*s.d = math.CardinalOrdinalDirection((*s.d + 7) % 8)
	} else if delta < 0 {
		*s.d = math.CardinalOrdinalDirection((*s.d + 1) % 8)
	}
}

func (s *dcbLeaderLineDirectionSpinner) MouseDelta() float32 {
	return 10
}

func (s *dcbLeaderLineDirectionSpinner) KeyboardInput(text string) (CommandMode, error) {
	if len(text) != 1 {
		return CommandModeNone, ErrCommandFormat
	} else if dir, ok := s.sp.numpadToDirection(int(text[0] - '0')); !ok || dir == nil /* entered 5 */ {
		return CommandModeNone, ErrCommandFormat
	} else {
		*s.d = *dir
		return CommandModeNone, nil
	}
}

func (s *dcbLeaderLineDirectionSpinner) ModeAfter() CommandMode {
	return CommandModeNone
}

type dcbHistoryRateSpinner struct {
	r *float32
}

func makeHistoryRateSpinner(r *float32) dcbSpinner {
	return &dcbHistoryRateSpinner{r}
}

func (s *dcbHistoryRateSpinner) Label() string {
	return "H_RATE\n" + fmt.Sprintf("%.1f", *s.r)
}

func (s *dcbHistoryRateSpinner) Equals(other dcbSpinner) bool {
	r, ok := other.(*dcbHistoryRateSpinner)
	return ok && r.r == s.r
}

func (s *dcbHistoryRateSpinner) Delta(delta int) {
	// 4-94 the spinner goes in steps of 0.5.
	if delta < 0 {
		*s.r = math.Clamp(*s.r+0.5, 0, 4.5)
	} else if delta > 0 {
		*s.r = math.Clamp(*s.r-0.5, 0, 4.5)
	}
}

func (s *dcbHistoryRateSpinner) MouseDelta() float32 {
	return 10
}

func (s *dcbHistoryRateSpinner) KeyboardInput(text string) (CommandMode, error) {
	// 4-94: however, for keyboard input, values in the range 0-4.5 in
	// increments of 0.1 are allowed.

	// Simple specialized parser to make it easier to validate (versus
	// using strconv.ParseFloat and then having to verify it's a valid
	// value.)
	whole, frac, ok := strings.Cut(text, ".")
	if !ok {
		frac = "0"
	}

	// Make sure we have a single digit for the whole part and the
	// fractional part.
	if len(whole) != 1 || whole[0] < '0' || whole[0] > '9' {
		return CommandModeNone, ErrIllegalValue
	}
	if len(frac) != 1 || frac[0] < '0' || frac[0] > '9' {
		return CommandModeNone, ErrIllegalValue
	}

	// Convert it to a float
	if value := float32(whole[0]-'0') + float32(frac[0]-'0')/10; value > 4.5 {
		return CommandModeNone, ErrIllegalValue
	} else {
		*s.r = value
		return CommandModeNone, nil
	}
}

func (s *dcbHistoryRateSpinner) ModeAfter() CommandMode {
	return CommandModeNone
}

type dcbPTLLengthSpinner struct {
	l *float32
}

func makePTLLengthSpinner(l *float32) dcbSpinner {
	return &dcbPTLLengthSpinner{l}
}

func (s *dcbPTLLengthSpinner) Label() string {
	return "PTL\nLNTH\n" + fmt.Sprintf("%.1f", *s.l)
}

func (s *dcbPTLLengthSpinner) Equals(other dcbSpinner) bool {
	p, ok := other.(*dcbPTLLengthSpinner)
	return ok && p.l == s.l
}

func (s *dcbPTLLengthSpinner) Delta(delta int) {
	// 6-16: PTLs are between 0 and 5 minutes, specified in 0.5 minute
	// increments.
	if delta < 0 {
		*s.l = min(*s.l+0.5, 5)
	} else if delta > 0 {
		*s.l = max(*s.l-0.5, 0)
	}
}

func (s *dcbPTLLengthSpinner) MouseDelta() float32 {
	return 10
}

func (s *dcbPTLLengthSpinner) KeyboardInput(text string) (CommandMode, error) {
	// Here we'll just parse it as a float and then validate it.
	if v, err := strconv.ParseFloat(text, 32); err != nil {
		return CommandModeNone, ErrCommandFormat
	} else if v < 0 || v > 5 {
		// out of range
		return CommandModeNone, ErrCommandFormat
	} else if float64(int(v)) != v && float64(int(v))+0.5 != v {
		// Not a whole number or a decimal x.5
		return CommandModeNone, ErrCommandFormat
	} else {
		*s.l = float32(v)
		return CommandModeNone, nil
	}
}

func (s *dcbPTLLengthSpinner) ModeAfter() CommandMode {
	return CommandModeNone
}

type dcbDwellModeSpinner struct {
	m *DwellMode
}

func makeDwellModeSpinner(m *DwellMode) dcbSpinner {
	return &dcbDwellModeSpinner{m}
}

func (s *dcbDwellModeSpinner) Label() string {
	return "DWELL\n" + s.m.String()
}

func (s *dcbDwellModeSpinner) Equals(other dcbSpinner) bool {
	d, ok := other.(*dcbDwellModeSpinner)
	return ok && s.m == d.m
}

func (s *dcbDwellModeSpinner) Delta(delta int) {
	if delta < 0 {
		// Cycle through the modes Off -> On -> Lock
		*s.m = [3]DwellMode{DwellModeOff: DwellModeOn,
			DwellModeOn:   DwellModeLock,
			DwellModeLock: DwellModeLock}[*s.m]
	} else if delta > 0 {
		// Cycle: Lock -> On -> Off
		*s.m = [3]DwellMode{DwellModeOff: DwellModeOff,
			DwellModeOn:   DwellModeOff,
			DwellModeLock: DwellModeOn}[*s.m]
	}
}

func (s *dcbDwellModeSpinner) MouseDelta() float32 {
	return 10
}

func (s *dcbDwellModeSpinner) KeyboardInput(text string) (CommandMode, error) {
	// 4-109
	switch text {
	case "0":
		*s.m = DwellModeOff
		return CommandModeNone, nil
	case "1":
		*s.m = DwellModeOn
		return CommandModeNone, nil
	case "2":
		*s.m = DwellModeLock
		return CommandModeNone, nil
	default:
		return CommandModeNone, ErrIllegalValue
	}
}

func (s *dcbDwellModeSpinner) ModeAfter() CommandMode {
	return CommandModeNone
}

type dcbRangeRingRadiusSpinner struct {
	r *int
}

func makeRangeRingRadiusSpinner(radius *int) dcbSpinner {
	return &dcbRangeRingRadiusSpinner{radius}
}

func (s *dcbRangeRingRadiusSpinner) Label() string {
	return "RR\n" + strconv.Itoa(*s.r)
}

func (s *dcbRangeRingRadiusSpinner) Equals(other dcbSpinner) bool {
	r, ok := other.(*dcbRangeRingRadiusSpinner)
	return ok && r.r == s.r
}

func (s *dcbRangeRingRadiusSpinner) Delta(delta int) {
	// Range rings have 2, 5, 10, or 20 miles radii..
	if delta < 0 {
		switch *s.r {
		case 2:
			*s.r = 5
		case 5:
			*s.r = 10
		case 10:
			*s.r = 20
		}
	} else if delta > 0 {
		switch *s.r {
		case 5:
			*s.r = 2
		case 10:
			*s.r = 5
		case 20:
			*s.r = 10
		}
	}
}

func (s *dcbRangeRingRadiusSpinner) MouseDelta() float32 {
	return 10
}

func (s *dcbRangeRingRadiusSpinner) KeyboardInput(text string) (CommandMode, error) {
	if v, err := strconv.Atoi(text); err != nil {
		return CommandModeNone, ErrCommandFormat
	} else if v != 2 && v != 5 && v != 10 && v != 20 {
		return CommandModeNone, ErrIllegalValue
	} else {
		*s.r = v
		return CommandModeNone, nil
	}
}

func (s *dcbRangeRingRadiusSpinner) ModeAfter() CommandMode {
	return CommandModeNone
}

// dcbBrightnessSpinner handles spinners in the BRITE menu
type dcbBrightnessSpinner struct {
	text     string
	b        *scope.Brightness
	min      scope.Brightness
	allowOff bool
}

func makeBrightnessSpinner(t string, b *scope.Brightness, min scope.Brightness, allowOff bool) dcbSpinner {
	return &dcbBrightnessSpinner{text: t, b: b, min: min, allowOff: allowOff}
}

func (s *dcbBrightnessSpinner) Label() string {
	return s.text + " " + util.Select(*s.b == 0, "OFF", fmt.Sprintf("%2d", int(*s.b)))
}

func (s *dcbBrightnessSpinner) Equals(other dcbSpinner) bool {
	b, ok := other.(*dcbBrightnessSpinner)
	return ok && b.b == s.b
}

func (s *dcbBrightnessSpinner) Delta(delta int) {
	*s.b -= scope.Brightness(5 * delta)
	if *s.b < s.min && s.allowOff {
		*s.b = scope.Brightness(0)
	} else {
		*s.b = scope.Brightness(math.Clamp(*s.b, s.min, 100))
	}
}

func (s *dcbBrightnessSpinner) MouseDelta() float32 {
	return 5
}

func (s *dcbBrightnessSpinner) KeyboardInput(text string) (CommandMode, error) {
	if v, err := strconv.Atoi(text); err != nil {
		return CommandModeNone, ErrCommandFormat
	} else if v > 100 || (v < int(s.min) && !(v == 0 && s.allowOff)) {
		return CommandModeNone, ErrIllegalValue
	} else {
		*s.b = scope.Brightness(v)
		return CommandModeBrite, nil
	}
}

func (s *dcbBrightnessSpinner) ModeAfter() CommandMode {
	return CommandModeBrite
}

type dcbCharSizeSpinner struct {
	dcbIntegerRangeSpinner
}

func makeCharSizeSpinner(t string, size *int, min, max int) *dcbCharSizeSpinner {
	return &dcbCharSizeSpinner{
		dcbIntegerRangeSpinner: *makeNegatedIntegerRangeSpinner(t, size, min, max),
	}
}

func (s *dcbCharSizeSpinner) KeyboardInput(text string) (CommandMode, error) {
	_, err := s.dcbIntegerRangeSpinner.KeyboardInput(text)
	return CommandModeCharSize, err
}

func (s *dcbCharSizeSpinner) Equals(other dcbSpinner) bool {
	cs, ok := other.(*dcbCharSizeSpinner)
	return ok && cs.value == s.value
}

func (s *dcbCharSizeSpinner) ModeAfter() CommandMode {
	return CommandModeCharSize
}
