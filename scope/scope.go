// scope/scope.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scope

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mmp/vice/client"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"

	"github.com/AllenDang/cimgui-go/imgui"
	av "github.com/mmp/vice/aviation"
)

// Scope is a radar scope display--STARS or ERAM. It operates in window
// coordinates: (0,0) is lower left, just in its own drawing area, oblivious
// to the full window size.
type Scope interface {
	// Activate is called once at startup time; it should do general,
	// Sim-independent initialization.
	Activate(r renderer.Renderer, p platform.Platform, lg *log.Logger)

	// LoadedSim is called when vice is restarted and a Sim is loaded from disk.
	LoadedSim(client *client.ControlClient, pl platform.Platform, lg *log.Logger)

	// ResetSim is called when a brand new Sim is launched
	ResetSim(client *client.ControlClient, pl platform.Platform, lg *log.Logger)

	Draw(ctx *Context, cb *renderer.CommandBuffer)
}

// UIDrawer is implemented by displays that contribute a section to the
// settings window.
type UIDrawer interface {
	DisplayName() string
	DrawUI(p platform.Platform, config *platform.Config)
}

// InfoWindowDrawer is implemented by displays that add to the scenario
// info window.
type InfoWindowDrawer interface {
	DrawInfo(c *client.ControlClient, p platform.Platform, lg *log.Logger)
}

// Upgrader is implemented by displays that must migrate saved
// preferences when the config version changes.
type Upgrader interface {
	Upgrade(prev, current int)
}

var (
	wm struct {
		// Normally the window that the mouse is over gets mouse events,
		// though if the user has started a click-drag, then the one that
		// received the click keeps getting events until the mouse button
		// is released.  mouseConsumerOverride records such a scope.
		mouseConsumerOverride Scope
	}
)

// DrawScope renders the radar scope, which fills the entire display area
// below the menu bar. Messages and flight strips are drawn separately, in
// their own floating imgui windows.
func DrawScope(sc Scope, p platform.Platform, r renderer.Renderer,
	controlClient *client.ControlClient, menuBarHeight float32, events []sim.Event, lg *log.Logger) renderer.Stats {
	if controlClient == nil {
		commandBuffer := renderer.GetCommandBuffer(lg)
		defer renderer.ReturnCommandBuffer(commandBuffer)
		commandBuffer.ClearRGB(renderer.RGB{})
		return r.RenderCommandBuffer(commandBuffer)
	}

	fbSize := p.FramebufferSize()
	displaySize := p.DisplaySize()

	// Area left for actually drawing the scope
	scopeDisplayExtent := math.Extent2D{
		P0: [2]float32{0, 0},
		P1: [2]float32{displaySize[0], displaySize[1] - menuBarHeight},
	}

	// Get the mouse position from imgui; convert from screen coordinates
	// to main-window-relative coordinates (with multi-viewport, MousePos
	// returns OS screen coords), then flip y to match our window coords.
	mainViewportPos := imgui.MainViewport().Pos()
	mousePos := [2]float32{
		imgui.MousePos().X - mainViewportPos.X,
		displaySize[1] - 1 - (imgui.MousePos().Y - mainViewportPos.Y),
	}

	io := imgui.CurrentIO()

	// If the user has clicked or is dragging in the scope, record it in
	// mouseConsumerOverride so that we continue to dispatch mouse
	// events until the mouse button is released.
	isDragging := imgui.IsMouseDraggingV(platform.MouseButtonPrimary, 0.) ||
		imgui.IsMouseDraggingV(platform.MouseButtonSecondary, 0.) ||
		imgui.IsMouseDraggingV(platform.MouseButtonTertiary, 0.)
	isClicked := imgui.IsMouseClickedBool(platform.MouseButtonPrimary) ||
		imgui.IsMouseClickedBool(platform.MouseButtonSecondary) ||
		imgui.IsMouseClickedBool(platform.MouseButtonTertiary)
	if !io.WantCaptureMouse() && (isDragging || isClicked) && wm.mouseConsumerOverride == nil {
		wm.mouseConsumerOverride = sc
	} else if io.WantCaptureMouse() {
		wm.mouseConsumerOverride = nil
	}

	p.ClearCursorOverride()

	commandBuffer := renderer.GetCommandBuffer(lg)
	defer renderer.ReturnCommandBuffer(commandBuffer)
	commandBuffer.ClearRGB(renderer.RGB{})

	var keyboard *platform.KeyboardState
	if !imgui.CurrentIO().WantCaptureKeyboard() {
		keyboard = p.GetKeyboard()
	}

	ctx := Context{
		DrawExtent:          scopeDisplayExtent,
		ParentDrawExtent:    scopeDisplayExtent,
		Platform:            p,
		DrawPixelScale:      util.Select(runtime.GOOS == "windows", p.DPIScale(), float32(1)),
		PixelsPerInch:       util.Select(runtime.GOOS == "windows", 96*p.DPIScale(), float32(72)),
		DPIScale:            p.DPIScale(),
		Renderer:            r,
		Keyboard:            keyboard,
		InterpolatedSimTime: controlClient.InterpolatedSimTime(),
		Events:              events,
		Lg:                  lg,
		MenuBarHeight:       menuBarHeight,
		Client:              controlClient,
		UserTCW:             controlClient.State.UserTCW,
		NmPerLongitude:      controlClient.State.NmPerLongitude,
		MagneticVariation:   controlClient.State.MagneticVariation,
		FacilityAdaptation:  &controlClient.State.FacilityAdaptation,
		displaySize:         p.DisplaySize(),
	}

	ownsMouse := wm.mouseConsumerOverride == sc ||
		(wm.mouseConsumerOverride == nil &&
			!io.WantCaptureMouse() &&
			scopeDisplayExtent.Inside(mousePos))
	if ownsMouse {
		ctx.InitializeMouse(p)
	}

	commandBuffer.SetDrawBounds(scopeDisplayExtent, p.FramebufferSize()[1]/p.DisplaySize()[1])
	sc.Draw(&ctx, commandBuffer)
	commandBuffer.ResetState()

	if !isDragging && !isClicked {
		wm.mouseConsumerOverride = nil
	}

	if fbSize[0] > 0 && fbSize[1] > 0 {
		return r.RenderCommandBuffer(commandBuffer)
	}
	return renderer.Stats{}
}

// Cache the aircraft state we show when paused but periodically fetch it
var pausedDisplayStates = util.NewTransientMap[av.ADSBCallsign, sim.AircraftDisplayState]()

// DrawPausedAircraftState draws the sim's summary of the aircraft's flight
// and the instructions it has been given beside its track, which is drawn
// at pw in window coordinates. Scopes call it for the track under the
// mouse while the sim is paused.
func DrawPausedAircraftState(ctx *Context, trk *sim.Track, pw [2]float32, style renderer.TextStyle,
	transforms Transformations, cb *renderer.CommandBuffer) {
	if trk.IsUnsupportedDB() {
		return
	}

	ads, ok := pausedDisplayStates.Get(trk.ADSBCallsign)
	if !ok {
		var err error
		if ads, err = ctx.Client.GetAircraftDisplayState(trk.ADSBCallsign); err != nil {
			ctx.Lg.Errorf("%s: error fetching display state: %s", trk.ADSBCallsign, err)
		} else {
			pausedDisplayStates.Add(trk.ADSBCallsign, ads, 2*time.Second)
		}
	}

	td := renderer.GetTextDrawBuilder()
	defer renderer.ReturnTextDrawBuilder(td)

	// Long routes and transcripts are wrapped, with continuation lines
	// indented, so that the text doesn't sprawl across the scope.
	wrap := func(s string) (string, int) { return util.WrapText(s, 70, 4, true, false) }

	// Upper-left corner of where we start drawing the text
	pad := float32(5)
	ptext := math.Add2f([2]float32{2 * pad, 0}, pw)
	font := style.Font
	flightState, _ := wrap(ads.FlightState)
	td.AddText(flightState, ptext, style)
	ext := font.LayoutBounds(flightState, style.LineSpacing)
	bx, by := ext.Width(), ext.Height()

	if len(ads.ControlTransmissions) > 0 {
		// The commands go under a header, one transmission per line, with
		// the transcripts of spoken ones in a column to their right. Blank
		// lines after a transmission's commands leave room for its
		// transcript's continuation lines.
		var cmds, transcripts []string
		for _, t := range ads.ControlTransmissions {
			transcript, n := wrap(t.Transcript)
			c := util.Select(t.RolledBack, t.Commands+" (rolled back)", t.Commands)
			cmds = append(cmds, "  "+c+strings.Repeat("\n", n-1))
			transcripts = append(transcripts, transcript)
		}

		const header = "Instructions:"
		pheader := math.Add2f(ptext, [2]float32{0, -by})
		td.AddText(header, pheader, style)
		bx = max(bx, font.LayoutBounds(header, style.LineSpacing).Width())

		pcmds := math.Add2f(pheader, [2]float32{0, -float32(font.Size + style.LineSpacing)})
		cmdText := strings.Join(cmds, "\n")
		td.AddText(cmdText, pcmds, style)
		cext := font.LayoutBounds(cmdText, style.LineSpacing)

		gap := font.LayoutBounds("  ", 0).Width()
		transcriptText := strings.Join(transcripts, "\n")
		td.AddText(transcriptText, math.Add2f(pcmds, [2]float32{cext.Width() + gap, 0}), style)
		tw := font.LayoutBounds(transcriptText, style.LineSpacing).Width()

		bx = max(bx, util.Select(tw > 0, cext.Width()+gap+tw, cext.Width()))
		by = ptext[1] - pcmds[1] + cext.Height()
	}

	// Draw an alpha-blended quad behind the text to make it more legible.
	trid := renderer.GetTrianglesDrawBuilder()
	defer renderer.ReturnTrianglesDrawBuilder(trid)
	trid.AddQuad(math.Add2f(ptext, [2]float32{-pad, 0}),
		math.Add2f(ptext, [2]float32{bx + pad, 0}),
		math.Add2f(ptext, [2]float32{bx + pad, -by - pad}),
		math.Add2f(ptext, [2]float32{-pad, -by - pad}))

	// Get it all into the command buffer
	transforms.LoadWindowViewingMatrices(cb)
	cb.SetRGBA(renderer.RGBA{R: 0.25, G: 0.25, B: 0.25, A: 0.75})
	cb.Blend()
	trid.GenerateCommands(cb)
	cb.DisableBlend()
	td.GenerateCommands(cb)
}

// DrawRoutePoints draws the points of a route being drawn with the scope's
// route drawing debugging command, joined in order.
func DrawRoutePoints(ctx *Context, transforms Transformations, cb *renderer.CommandBuffer, points []math.Point2LL) {
	if len(points) == 0 {
		return
	}

	ld := renderer.GetLinesDrawBuilder()
	defer renderer.ReturnLinesDrawBuilder(ld)

	for i, pt := range points {
		pwin := transforms.WindowFromLatLongP(pt)
		ld.AddCircle(pwin, 10, 30)
		if i+1 < len(points) {
			ld.AddLine(pwin, transforms.WindowFromLatLongP(points[i+1]))
		}
	}
	cb.LineWidth(1, ctx.DPIScale)
	cb.SetRGB(renderer.RGB{R: 1, G: .3, B: .3})
	transforms.LoadWindowViewingMatrices(cb)
	ld.GenerateCommands(cb)
}

// DrawPauseOverlay draws the SIMULATION PAUSED banner near the top of the
// scope while the sim is paused.
func DrawPauseOverlay(ctx *Context, cb *renderer.CommandBuffer, font *renderer.Font, background, text renderer.RGB) {
	if !ctx.Client.State.Paused {
		return
	}

	// Fixed position from top
	width := ctx.DrawExtent.Width()
	height := ctx.DrawExtent.Height()
	topOffset := height - 140
	textY := topOffset + 30      // Text will be 30px below top (in middle of background quad)
	quadTop := topOffset + 45    // Background extends 15px above text
	quadBottom := topOffset + 15 // Background extends 15px below text

	// Draw background quad (fixed width of 360px centered horizontally)
	quad := renderer.GetColoredTrianglesDrawBuilder()
	defer renderer.ReturnColoredTrianglesDrawBuilder(quad)
	quad.AddQuad(
		[2]float32{width/2 - 180, quadTop},    // Left-top
		[2]float32{width/2 + 180, quadTop},    // Right-top
		[2]float32{width/2 + 180, quadBottom}, // Right-bottom
		[2]float32{width/2 - 180, quadBottom}, // Left-bottom
		background)

	td := renderer.GetTextDrawBuilder()
	defer renderer.ReturnTextDrawBuilder(td)
	td.AddTextCentered("SIMULATION PAUSED", [2]float32{width / 2, textY}, renderer.TextStyle{
		Font:  font,
		Color: text,
	})

	transforms := GetTransformations(ctx.DrawExtent, 0, [2]float32{}, 0, 0)
	transforms.LoadWindowViewingMatrices(cb)
	quad.GenerateCommands(cb)
	td.GenerateCommands(cb)
}

///////////////////////////////////////////////////////////////////////////
// Informational tables

func DrawTowerListsUI(c *client.ControlClient) {
	if !imgui.CollapsingHeaderBoolPtr("Tower/Coordination Lists", nil) {
		return
	}
	if !imgui.BeginTableV("tclists", 3, TableFlags, imgui.Vec2{}, 0) {
		return
	}
	defer imgui.EndTable()

	imgui.TableSetupColumn("Id")
	imgui.TableSetupColumn("Type")
	imgui.TableSetupColumn("Airports")
	imgui.TableHeadersRow()

	for i, ap := range c.TowerListAirports() {
		imgui.TableNextRow()
		imgui.TableNextColumn()
		imgui.Text(strconv.Itoa(i + 1))
		imgui.TableNextColumn()
		imgui.Text("Tower")
		imgui.TableNextColumn()
		imgui.Text(string(ap))
	}

	cl := util.DuplicateSlice(c.State.FacilityAdaptation.Lists.Coordination)
	slices.SortFunc(cl, func(a, b sim.CoordinationList) int { return strings.Compare(a.Id, b.Id) })

	for _, list := range cl {
		imgui.TableNextRow()
		imgui.TableNextColumn()
		imgui.Text(list.Id)
		imgui.TableNextColumn()
		imgui.Text("Coord. (" + list.Name + ")")
		imgui.TableNextColumn()
		imgui.Text(joinWrapped(list.Airports, 1000))
	}
}

func DrawAirspaceAwarenessUI(c *client.ControlClient) {
	userPos := c.State.PrimaryPositionForTCW(c.State.UserTCW)
	userArea := ""
	if ctrl, ok := c.State.Controllers[userPos]; ok {
		userArea = ctrl.Area
	}
	aa := c.State.FacilityAdaptation.AirspaceAwarenessForArea(userArea)
	if len(aa) == 0 || !imgui.CollapsingHeaderBoolPtr("Airspace Awareness", nil) {
		return
	}
	if !imgui.BeginTableV("awareness", 4, TableFlags, imgui.Vec2{}, 0) {
		return
	}
	defer imgui.EndTable()

	imgui.TableSetupColumn("Fix")
	imgui.TableSetupColumn("Altitude")
	imgui.TableSetupColumn("A/C Type")
	imgui.TableSetupColumn("Controller")
	imgui.TableHeadersRow()

	for _, aware := range aa {
		for _, fix := range aware.Fix {
			imgui.TableNextRow()
			imgui.TableNextColumn()
			imgui.Text(fix)
			imgui.TableNextColumn()
			alt := ""
			if aware.AltitudeRange[0] > 0 {
				if aware.AltitudeRange[1] < 60000 {
					alt = av.FormatAltitude(float32(aware.AltitudeRange[0])) + " - " +
						av.FormatAltitude(float32(aware.AltitudeRange[1]))
				} else {
					alt = av.FormatAltitude(float32(aware.AltitudeRange[0])) + "+"
				}
			} else if aware.AltitudeRange[1] < 60000 {
				alt = av.FormatAltitude(float32(aware.AltitudeRange[1])) + "-"
			}
			imgui.Text(alt)
			imgui.TableNextColumn()
			imgui.Text(strings.Join(aware.AircraftType, ", "))
			imgui.TableNextColumn()
			imgui.Text(aware.ReceivingController)
		}
	}
}
