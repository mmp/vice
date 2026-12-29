// scope/context.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scope

import (
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// Context carries the per-frame state a radar scope needs in order to draw
// itself and to handle input: where it is on screen, the renderer and
// input devices, and the client connection it is displaying.
type Context struct {
	DrawExtent       math.Extent2D
	ParentDrawExtent math.Extent2D

	Platform platform.Platform
	// If we want something to be n pixels big, scale factor to apply to n.
	// (This is necessary for Windows high-DPI displays, which just expose
	// their native resolution to us, vs. Mac which pretends retina
	// displays are 72dpi as far as graphics commands.)
	DrawPixelScale float32
	PixelsPerInch  float32
	// DPIScale is similar to DrawPixelScale but always includes the
	// "retina" factor; this is mostly useful for drawing "chunky" 1
	// pixel-wide lines and the like.
	DPIScale float32

	Renderer            renderer.Renderer
	Mouse               *platform.MouseState
	Keyboard            *platform.KeyboardState
	InterpolatedSimTime sim.Time
	Events              []sim.Event
	Lg                  *log.Logger

	MenuBarHeight float32

	Client *client.ControlClient

	// from Client.State, here for convenience
	UserTCW            sim.TCW // User's workstation identifier
	NmPerLongitude     float32
	MagneticVariation  float32
	FacilityAdaptation *sim.FacilityAdaptation

	// Full display size, including the menu and status bar.
	displaySize [2]float32
}

func (ctx *Context) InitializeMouse(p platform.Platform) {
	ctx.Mouse = p.GetMouse()

	ctx.Mouse.Pos = ctx.WindowToDraw(ctx.Mouse.Pos)
	// Negate y to go to draw coordinates
	ctx.Mouse.DeltaPos[1] *= -1
	ctx.Mouse.Wheel[1] *= -1
	ctx.Mouse.DragDelta[1] *= -1
}

// NewFuzzContext creates a Context suitable for fuzz testing.
// This is used by the -starsrandoms mode to inject random commands.
func NewFuzzContext(p platform.Platform, r renderer.Renderer, c *client.ControlClient, lg *log.Logger) *Context {
	displaySize := p.DisplaySize()
	return &Context{
		DrawExtent:          math.Extent2D{P0: [2]float32{0, 0}, P1: [2]float32{displaySize[0], displaySize[1]}},
		ParentDrawExtent:    math.Extent2D{P0: [2]float32{0, 0}, P1: [2]float32{displaySize[0], displaySize[1]}},
		Platform:            p,
		DrawPixelScale:      1,
		PixelsPerInch:       72,
		DPIScale:            p.DPIScale(),
		Renderer:            r,
		InterpolatedSimTime: c.InterpolatedSimTime(),
		Lg:                  lg,
		Client:              c,
		UserTCW:             c.State.UserTCW,
		NmPerLongitude:      c.State.NmPerLongitude,
		MagneticVariation:   c.State.MagneticVariation,
		FacilityAdaptation:  &c.State.FacilityAdaptation,
		displaySize:         displaySize,
	}
}

func (ctx *Context) SetMousePosition(p [2]float32) {
	if ctx.Mouse != nil {
		ctx.Mouse.Pos = p
	}
	ctx.Platform.SetMousePosition(ctx.DrawToWindow(p))
}

// WindowToDraw converts to draw coordinates: platform gives us the mouse
// position w.r.t. the full window, so we need to subtract out DrawExtent.P0
// to get coordinates w.r.t. the current drawing area.  Further, it has
// (0,0) in the upper left corner of the window, so we need to flip y
// w.r.t. the full window resolution.
func (ctx *Context) WindowToDraw(p [2]float32) [2]float32 {
	return [2]float32{
		p[0] - ctx.DrawExtent.P0[0],
		ctx.displaySize[1] - 1 - ctx.DrawExtent.P0[1] - p[1],
	}
}

func (ctx *Context) DrawToWindow(p [2]float32) [2]float32 {
	return [2]float32{
		p[0] + ctx.DrawExtent.P0[0],
		-(p[1] - ctx.displaySize[1] + 1 + ctx.DrawExtent.P0[1]),
	}
}

func (ctx *Context) SetWindowCoordinateMatrices(cb *renderer.CommandBuffer) {
	w := float32(int(ctx.DrawExtent.Width() + 0.5))
	h := float32(int(ctx.DrawExtent.Height() + 0.5))
	cb.LoadProjectionMatrix(math.Identity3x3().Ortho(0, w, 0, h))
	cb.LoadModelViewMatrix(math.Identity3x3())
}

// Convenience methods since these are frequently used.
func (ctx *Context) GetTrackByCallsign(callsign av.ADSBCallsign) (*sim.Track, bool) {
	return ctx.Client.State.GetTrackByCallsign(callsign)
}

func (ctx *Context) GetOurTrackByCallsign(callsign av.ADSBCallsign) (*sim.Track, bool) {
	return ctx.Client.State.GetOurTrackByCallsign(callsign)
}

func (ctx *Context) GetTrackByACID(acid sim.ACID) (*sim.Track, bool) {
	return ctx.Client.State.GetTrackByACID(acid)
}

func (ctx *Context) GetOurTrackByACID(acid sim.ACID) (*sim.Track, bool) {
	return ctx.Client.State.GetOurTrackByACID(acid)
}

// UserControlsPosition returns true if the current user controls the given position
// (either as their primary position or as a consolidated secondary).
func (ctx *Context) UserControlsPosition(pos sim.ControlPosition) bool {
	return ctx.Client.State.UserControlsPosition(pos)
}

// UserOwnsFlightPlan returns true if the current user owns the given flight plan.
// Track ownership is determined by the OwningTCW field.
func (ctx *Context) UserOwnsFlightPlan(fp *sim.FlightPlan) bool {
	return fp != nil && fp.OwningTCW == ctx.UserTCW
}

// UserCanModifyFlightPlan reports whether the current user may amend fp
// without an eligibility override, matching sim.Sim.TCWCanModifyFlightPlan.
func (ctx *Context) UserCanModifyFlightPlan(fp *sim.FlightPlan) bool {
	if fp == nil {
		return false
	}
	return ctx.TCWIsPrivileged(ctx.UserTCW) ||
		ctx.UserOwnsFlightPlan(fp) ||
		ctx.UserControlsPosition(fp.TrackingController) ||
		(ctx.Client.State.IsExternalController(fp.TrackingController) && ctx.UserControlsPosition(fp.LastLocalController)) ||
		ctx.UserControlsPosition(fp.HandoffReceiver()) ||
		ctx.UserIsPendingInboundOwner(fp)
}

// UserIsPendingInboundOwner returns true if the user controls the position
// that will receive a track that an external facility tracks, before the
// external facility starts the handoff (STARS 5.1.4).
func (ctx *Context) UserIsPendingInboundOwner(fp *sim.FlightPlan) bool {
	return fp != nil && ctx.UserControlsPosition(ctx.Client.State.PendingInboundOwner(fp))
}

// ResolveController returns the signed-in controller who controls the given position.
// If the position is a primary controller, it returns it as-is. If it is
// a consolidated secondary, it returns the primary position of the controlling TCW.
func (ctx *Context) ResolveController(pos sim.ControlPosition) sim.ControlPosition {
	return ctx.Client.State.ResolveController(pos)
}

// GetResolvedController returns the controller for the given position, resolving consolidated
// secondary positions to their controlling primary. Returns nil if not found.
func (ctx *Context) GetResolvedController(pos sim.ControlPosition) *av.Controller {
	return ctx.Client.State.Controllers[ctx.Client.State.ResolveController(pos)]
}

// UserPrimaryPosition returns the user's primary position (the position they signed into).
func (ctx *Context) UserPrimaryPosition() sim.ControlPosition {
	return ctx.Client.State.PrimaryPositionForTCW(ctx.UserTCW)
}

func (ctx *Context) PrimaryTCPForTCW(tcw sim.TCW) sim.TCP {
	return sim.TCP(ctx.Client.State.PrimaryPositionForTCW(tcw))
}

// UserController returns the Controller for the user's primary position.
func (ctx *Context) UserController() *av.Controller {
	return ctx.Client.State.Controllers[ctx.UserPrimaryPosition()]
}

func (ctx *Context) TCWIsPrivileged(tcw sim.TCW) bool {
	return ctx.Client.State.TCWIsPrivileged(tcw)
}

// UserWasRedirector returns true if any of the user's controlled positions
// are in the given redirector list.
func (ctx *Context) UserWasRedirector(redirectors []sim.ControlPosition) bool {
	for _, pos := range redirectors {
		if ctx.Client.State.TCWControlsPosition(ctx.UserTCW, pos) {
			return true
		}
	}
	return false
}

// IsHandoffToUser returns true if the given track is being handed off to any
// of the user's controlled TCPs (primary or secondary).
func (ctx *Context) IsHandoffToUser(trk *sim.Track) bool {
	if trk.IsUnassociated() {
		return false
	}
	sfp := trk.FlightPlan
	// Check if handoff target is one of user's TCPs
	if !ctx.UserControlsPosition(sfp.HandoffController) {
		return false
	}
	// Not if we're a redirector (unless redirected back to us)
	if ctx.UserWasRedirector(sfp.RedirectedHandoff.Redirector) &&
		!ctx.UserControlsPosition(sfp.RedirectedHandoff.RedirectedTo) {
		return false
	}
	return true
}

// InboundPointOuts returns the flight plan's pending point outs to any of
// the user's positions.
func (ctx *Context) InboundPointOuts(fp *sim.FlightPlan) []sim.PointOut {
	return util.FilterSlice(fp.PointOuts, func(po sim.PointOut) bool {
		return ctx.UserControlsPosition(po.ToController)
	})
}

// OutboundPointOuts returns the flight plan's pending point outs from any of
// the user's positions.
func (ctx *Context) OutboundPointOuts(fp *sim.FlightPlan) []sim.PointOut {
	return util.FilterSlice(fp.PointOuts, func(po sim.PointOut) bool {
		return ctx.UserControlsPosition(po.FromController)
	})
}

// CallsignsFromACIDSuffix returns the callsigns of the aircraft that the
// given suffix may name, sorted. An instructor may name any of them.
// Otherwise these are the ones whose pilots are on the user's frequency, the
// unassociated tracks, and the departures held for release whose flight
// plans the user owns and whose pilots are on no frequency yet. An empty
// suffix names no aircraft.
func (ctx *Context) CallsignsFromACIDSuffix(suffix string) []av.ADSBCallsign {
	if suffix == "" {
		return nil
	}
	state := &ctx.Client.State
	onUserFrequency := func(callsign av.ADSBCallsign) bool {
		ac, ok := state.OnFrequency[callsign]
		return ctx.TCWIsPrivileged(ctx.UserTCW) || ok && ctx.UserControlsPosition(ac.ControllerFrequency)
	}

	var callsigns []av.ADSBCallsign
	for callsign, trk := range state.Tracks {
		if trk.IsUnassociated() {
			if strings.HasSuffix(string(callsign), suffix) {
				callsigns = append(callsigns, callsign)
			}
		} else if strings.HasSuffix(string(trk.FlightPlan.ACID), suffix) {
			_, onFrequency := state.OnFrequency[callsign]
			if onUserFrequency(callsign) || ctx.UserOwnsFlightPlan(trk.FlightPlan) && !onFrequency {
				callsigns = append(callsigns, callsign)
			}
		}
	}
	// Pilots whom radar doesn't see may be on the frequency, too.
	for callsign := range state.OnFrequency {
		if _, ok := state.Tracks[callsign]; !ok && strings.HasSuffix(string(callsign), suffix) &&
			onUserFrequency(callsign) {
			callsigns = append(callsigns, callsign)
		}
	}
	slices.Sort(callsigns)
	return callsigns
}

// HasAircraft reports whether there is an aircraft with the given callsign:
// one that radar sees, or one whose pilot is on a controller's frequency.
func (ctx *Context) HasAircraft(callsign av.ADSBCallsign) bool {
	_, tracked := ctx.Client.State.Tracks[callsign]
	_, onFrequency := ctx.Client.State.OnFrequency[callsign]
	return tracked || onFrequency
}
