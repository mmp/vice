// eram/eram.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/videomaps"

	"github.com/AllenDang/cimgui-go/imgui"
)

type Scope struct {
	ERAMPreferenceSets map[string]*PreferenceSet `json:"PreferenceSets,omitempty"`
	prefSet            *PreferenceSet
	TrackState         map[av.ADSBCallsign]*TrackState `json:"TrackState,omitempty"`

	DisableERAMtoRadio bool
	FlipNumericKeypad  bool
	LockDisplay        bool // The mouse does not pan or zoom the display

	systemFont [11]*renderer.Font

	// geomapNames are the names of the facility's geomap groups, kept so
	// that listing them does not decode the whole video map library.
	geomapNames   []string
	allVideoMaps  []videomaps.ERAMMap
	bcgNames      []string // current group's bcgMenu; index-stable, may include empty slots
	videoMapLabel string
	// baseVideoMap is the current group's own always-displayed geometry.
	baseVideoMap videomaps.ERAMMap

	// initials are the operating initials of the controller signed in, and
	// position the position they are signed in to.
	initials string
	position string

	// eramCursors are made from cursorImages; both are keyed by base name
	// ("Eram1", "EramDeletion", ...). cursorBrightness is the BRIGHT menu's
	// CURSOR setting they were made at, so that they are made again when
	// it changes.
	eramCursors      map[string]platform.Cursor
	cursorImages     map[string]cursorImage
	cursorBrightness scope.Brightness

	cursorOverrideSelection string
	cursorOverrideUntil     time.Time
	cursorRollbackSelection string // Cursor to use after temporary cursor expires

	// AckedPointOuts holds the receivers who have acknowledged the user's
	// point outs; they are shown as a white "A" until the user dismisses them.
	AckedPointOuts map[sim.ACID][]sim.ControlPosition

	QuickLookSectors map[string]struct{}

	// via QB ...
	AddedBeaconCodes []av.Squawk

	// Output and input text for the command line interface.
	responseArea string
	feedbackArea feedbackMessage
	input        inputText

	// raScroll is how far the RA has been scrolled through raScrolledText,
	// the response it was scrolled in; a new response starts at the top.
	raScroll       ViewScrollState
	raScrolledText string

	toolbar     toolbarState
	holdRepeat  pressRepeat // paces held toolbar buttons and popup menu rows
	alarm       alarm
	altLimits   altitudeLimitsEntry
	rangeView   rangeViewState
	prefSetMenu prefSetMenuState
	// viewExtents collects the views drawn in the frame, for the toolbar
	// engine to yield to the next frame, and drawnViews their IDs, so that
	// the menu of a view that is no longer drawn goes with it.
	viewExtents []math.Extent2D
	drawnViews  []string

	// Short-term conflict alert state; recomputed every caUpdateInterval.
	caPairs            []CAPair
	lastConflictUpdate time.Time
	lastRadarUpdate    sim.Time
	// SuppressionGroups are the conflict alert suppression groups, in ID
	// order.
	SuppressionGroups []SuppressionGroup `json:"SuppressionGroups,omitempty"`

	// Annotations are the graphic annotations drawn with the DRAW menu,
	// oldest first.
	Annotations []Annotation `json:"Annotations,omitempty"`
	drawMenu    drawMenuState

	fdbArena util.ObjectArena[fullDatablock]
	ldbArena util.ObjectArena[limitedDatablock]

	// dwellTrack is the track whose data block the cursor dwells on, if
	// any. dwellPressPos is where the cursor was when a trackball button
	// was last pressed, if dwellPressed: dwell emphasis returns once the
	// cursor moves from there (5.1.5.8).
	dwellTrack    av.ADSBCallsign
	dwellPressed  bool
	dwellPressPos [2]float32

	// Scope-wide drag-to-reposition state. Only one view can be repositioned
	// at a time; the active view is identified by its View.ID.
	viewRepo ViewRepoState

	VelocityTime int // 0, 1, 4, or 8 minutes

	dbLastAlternateTime time.Time // Alternates every 6 seconds
	dbAlternate         bool

	targetGenLastCallsign av.ADSBCallsign

	aircraftFixCoordinates map[sim.ACID]aircraftFixCoordinates

	// ScenarioRoutes draws the scenario's routes chosen in the info window.
	ScenarioRoutes scope.RouteDrawer

	// At most one floating pop-up menu is open at a time; nil = none open.
	popup popup

	// popupExtent is the on-screen rectangle of the active popup, refreshed
	// each frame by popup.draw. Used by DrawView to suppress view click
	// handling when the cursor is inside the popup, so the popup always wins
	// the click. Valid only while popup != nil.
	popupExtent math.Extent2D

	// CFR state (session): the flights whose readouts are in the view,
	// oldest first, whether SHOW FIELDS is on, and when each was added.
	CFREntries    []sim.ACID `json:"CFREntries,omitempty"`
	CFRShowFields bool       `json:"CFRShowFields,omitempty"`
	cfrAdded      map[sim.ACID]time.Time

	// SAA state: the special activity airspace of the sim's ARTCC and the
	// SAA FILTER view's page.
	saas      []saa
	saaScroll ViewScrollState

	// FLIGHT EVENT state: the entries the user deleted, with the ACIDs
	// they had, whether it had entries last frame, and the view's scroll.
	FELDeleted    map[av.ADSBCallsign]sim.ACID `json:"FELDeleted,omitempty"`
	felHadEntries bool
	felScroll     ViewScrollState

	// DEPT LIST state: the flights the user deleted from the view and the
	// view's scroll.
	DeptListDeleted map[sim.ACID]struct{} `json:"DeptListDeleted,omitempty"`
	deptScroll      ViewScrollState

	// CRR state (session): the groups, the extents of the fixes and of the
	// Location Group Panel's labels as drawn, and the view's scroll.
	CRRGroups     map[string]*CRRGroup `json:"CRRGroups,omitempty"`
	crrFixRects   map[string]math.Extent2D
	crrLabelRects map[string]math.Extent2D
	crrScroll     ViewScrollState

	// ALTIM SET state (session)
	AltimSetAirports []av.ICAOAirportCode `json:"AltimSetAirports,omitempty"`
	altimSetScroll   ViewScrollState

	// WX window state (session)
	WXReportStations []av.ICAOAirportCode `json:"WXReportStations,omitempty"`
	wxScroll         ViewScrollState

	// The view entries torn off onto the scope, as drawn this frame, and
	// the one being torn off or moved.
	placedTearOffs []placedTearOff
	entryDrag      *entryDrag

	// Check list view toggle state (session): the check lists' items that
	// are highlighted ("checked off"), by their text.
	PosCheckToggled   map[string]bool `json:"PosCheckToggled,omitempty"`
	EmergCheckToggled map[string]bool `json:"EmergCheckToggled,omitempty"`

	weatherRadar scope.WeatherRadar
	nexrad       nexradCBs

	// drawingRoute is set while .DRAWROUTE takes clicks as the points of
	// drawRoutePoints.
	drawingRoute    bool
	drawRoutePoints []math.Point2LL

	// Per-frame scratch buffers, reused across Draw calls to avoid
	// allocations.
	visibleTracks           []sim.Track
	fdbIdx, ldbIdx, eldbIdx []int
}

func NewScope() *Scope {
	InitCommands()
	return &Scope{}
}

func (ep *Scope) Activate(r renderer.Renderer, pl platform.Platform, log *log.Logger) {
	// Activate maps
	if ep.AckedPointOuts == nil {
		ep.AckedPointOuts = make(map[sim.ACID][]sim.ControlPosition)
	}
	if ep.QuickLookSectors == nil {
		ep.QuickLookSectors = make(map[string]struct{})
	}

	if ep.TrackState == nil {
		ep.TrackState = make(map[av.ADSBCallsign]*TrackState)
	}

	if ep.aircraftFixCoordinates == nil {
		ep.aircraftFixCoordinates = make(map[sim.ACID]aircraftFixCoordinates)
	}
	if ep.CRRGroups == nil {
		ep.CRRGroups = make(map[string]*CRRGroup)
	}
	if ep.crrFixRects == nil {
		ep.crrFixRects = make(map[string]math.Extent2D)
	}
	if ep.crrLabelRects == nil {
		ep.crrLabelRects = make(map[string]math.Extent2D)
	}
	if ep.PosCheckToggled == nil {
		ep.PosCheckToggled = make(map[string]bool)
	}
	if ep.EmergCheckToggled == nil {
		ep.EmergCheckToggled = make(map[string]bool)
	}
	ep.toolbar.control.id = toolbarControlID

	ep.initializeFonts(r, pl)
	ep.loadCursors(pl, log)
	ep.loadAlarm(pl, log)

	if ep.prefSet == nil {
		ep.prefSet = &PreferenceSet{}
	}
	if ep.ERAMPreferenceSets == nil {
		ep.ERAMPreferenceSets = make(map[string]*PreferenceSet)
	}
	ep.ScenarioRoutes.Activate()
}

func (ep *Scope) Draw(ctx *scope.Context, cb *renderer.CommandBuffer) {
	ep.processEvents(ctx)
	ep.updateCursorOverride(ctx)

	ps := ep.currentPrefs()

	ep.updateRadarTracks(ctx)
	ep.updateVisibleTracks(ctx)
	tracks := ep.visibleTracks
	ep.pruneSuppressionGroups(ctx)
	ep.updateConflictAlerts(ctx, tracks)

	cb.ClearRGB(ps.Brightness.Background.ScaleRGB(colors.scopeBackground))
	ep.processKeyboardInput(ctx)
	// ps.Range is the vertical extent of the scope in NM (matching the
	// real-ERAM RANGE label); GetTransformations wants the half-height.
	// ERAM scopes are always true north up, hence no rotation.
	transforms := scope.GetTransformations(ctx.DrawExtent, ctx.NmPerLongitude,
		ps.CurrentCenter, float32(ps.Range)/2, 0)

	ep.drawMaps(ctx, transforms, cb)
	// An entry being torn off takes the click that places it. The Circle
	// Location Text Box is over the toolbar, so it takes its clicks next;
	// the annotations are under it.
	ep.placeEntryDrag(ctx, transforms)
	ep.handleCircleLocationMouse(ctx)
	ep.handleToolbarInput(ctx)
	ep.handleAnnotationMouse(ctx, transforms)
	cb.SetScissorBounds(ctx.DrawExtent, ctx.Platform.FramebufferSize()[1]/ctx.Platform.DisplaySize()[1])
	ep.drawAnnotations(ctx, transforms, cb)
	ep.drawTracksAndDatablocks(ctx, tracks, transforms, cb)
	ep.drawCRRFixes(ctx, transforms, cb)
	ep.drawCRRDistances(ctx, tracks, transforms, cb)
	ep.drawJRings(ctx, tracks, transforms, cb)
	ep.drawQULines(ctx, transforms, cb)

	// Draw toolbar and menus on top of the scope
	cb.SetScissorBounds(ctx.DrawExtent, ctx.Platform.FramebufferSize()[1]/ctx.Platform.DisplaySize()[1])
	ep.drawToolbar(ctx, transforms, cb)
	ep.drawEntryTearOffs(ctx, transforms, cb)

	// Draw floating windows after toolbar so they render on top and appear in the same
	// frame the toolbar button is clicked (toolbar sets Visible=true before this runs).
	ep.drawViews(ctx, tracks, transforms, cb)

	ep.drawTearoffs(ctx, transforms, cb)
	ep.drawCircleLocationBox(ctx, transforms, cb)
	if ctx.Mouse != nil {
		ep.handleEntryTearOffMouse(ctx)
		ep.consumeMouseEvents(ctx, transforms)
		ep.drawPausedAircraftState(ctx, transforms, cb)
	}

	ep.drawBacklight(ctx, cb)
	scope.DrawPauseOverlay(ctx, cb, ep.systemFont[3], colors.pauseOverlay.background, colors.pauseOverlay.text)
}

func (ep *Scope) Upgrade(from, to int) {
	for _, ps := range ep.ERAMPreferenceSets {
		if ps != nil {
			ps.Upgrade(from, to)
		}
	}
}

func (ep *Scope) LoadedSim(client *client.ControlClient, pl platform.Platform, lg *log.Logger) {
	ep.ensurePrefSetForSim(client.State)
	ep.makeMaps(client, lg)
	ep.initials = client.SessionStats.Initials
	ep.position = string(client.State.PrimaryPositionForTCW(client.State.UserTCW))
	ep.caPairs = nil
	ep.lastConflictUpdate = time.Time{}
	ep.lastRadarUpdate = sim.Time{}
}

func (ep *Scope) ResetSim(client *client.ControlClient, pl platform.Platform, lg *log.Logger) {
	ep.resetPrefsForNewSim(client.State)
	ep.makeMaps(client, lg)
	ep.initials = client.SessionStats.Initials
	ep.position = string(client.State.PrimaryPositionForTCW(client.State.UserTCW))
	ep.caPairs = nil
	ep.lastConflictUpdate = time.Time{}
	ep.lastRadarUpdate = sim.Time{}
	ep.SuppressionGroups = nil
	ep.Annotations = nil
	ep.cancelAnnotationFunction()

	ep.ScenarioRoutes.Clear()

	ep.drawingRoute, ep.drawRoutePoints = false, nil

	ep.input.Clear()
	ep.responseArea = ""
	ep.feedbackArea.Clear()
	ep.popup = nil
	ep.rangeView = rangeViewState{}
	ep.prefSetMenu = prefSetMenuState{}

	// Everything about the previous sim's aircraft, sectors, and airports
	// goes with it. Track state in particular must not carry over: a
	// callsign that recurs in the new sim would otherwise inherit the old
	// aircraft's leader line, history trail, and datablock state.
	clear(ep.TrackState)
	clear(ep.AckedPointOuts)
	clear(ep.QuickLookSectors)
	ep.AddedBeaconCodes = nil
	clear(ep.aircraftFixCoordinates)
	ep.targetGenLastCallsign = ""
	clear(ep.PosCheckToggled)
	clear(ep.EmergCheckToggled)
	clear(ep.CRRGroups)
	ep.crrScroll = ViewScrollState{}
	ep.CFREntries = nil
	clear(ep.cfrAdded)
	ep.CFRShowFields = false
	ep.saaScroll = ViewScrollState{}
	clear(ep.FELDeleted)
	ep.felHadEntries = false
	ep.felScroll = ViewScrollState{}
	clear(ep.DeptListDeleted)
	ep.deptScroll = ViewScrollState{}
	// The stations' tear-offs go with them.
	ps := ep.currentPrefs()
	ep.AltimSetAirports, ps.AltimSet.TearOffs = nil, nil
	ep.altimSetScroll = ViewScrollState{}
	ep.WXReportStations, ps.WX.TearOffs = nil, nil
	ep.wxScroll = ViewScrollState{}

	ep.weatherRadar.Reset(lg)
}

var _ scope.UIDrawer = (*Scope)(nil)

func (ep *Scope) DisplayName() string { return "ERAM" }

func (ep *Scope) DrawUI(p platform.Platform, config *platform.Config) {
	imgui.Checkbox("Disable ERAM to Radio Commands", &ep.DisableERAMtoRadio)
	imgui.Checkbox("Invert numeric keypad", &ep.FlipNumericKeypad)
	imgui.Checkbox("Lock display", &ep.LockDisplay)
	if ep.prefSet == nil {
		return
	}
	ps := ep.currentPrefs()
	imgui.Checkbox("Right button acts as left button, left as middle", &ps.UseRightClick)
}

func (ep *Scope) DrawInfo(c *client.ControlClient, p platform.Platform, lg *log.Logger) {
	ep.ScenarioRoutes.DrawUI(c, lg)
	scope.DrawTowerListsUI(c)
	scope.DrawAirspaceAwarenessUI(c)
	ps := ep.currentPrefs()
	ep.ScenarioRoutes.DrawHoldsUI(ps.CurrentCenter, ps.Range)
}

// drawPausedAircraftState shows the sim's state for the aircraft under the
// mouse while the sim is paused.
func (ep *Scope) drawPausedAircraftState(ctx *scope.Context, transforms scope.Transformations,
	cb *renderer.CommandBuffer) {
	if !ctx.Client.State.Paused {
		return
	}
	trk, _ := ep.tryGetClosestTrack(ctx, ctx.Mouse.Pos, transforms)
	if trk == nil {
		return
	}

	ps := ep.currentPrefs()
	style := renderer.TextStyle{
		Font:  ep.ERAMFont(ps.FDBSize),
		Color: ps.Brightness.FDB.ScaleRGB(colors.yellow),
	}
	pw := transforms.WindowFromLatLongP(ep.TrackState[trk.ADSBCallsign].Track.Location)
	scope.DrawPausedAircraftState(ctx, trk, pw, style, transforms, cb)
}

// drawBacklight dims everything drawn according to BRIGHT's BCKLGHT, the
// display's master brightness (table 3-3).
func (ep *Scope) drawBacklight(ctx *scope.Context, cb *renderer.CommandBuffer) {
	b := ep.currentPrefs().Brightness.Backlight
	if b >= 100 {
		return
	}
	tb := renderer.GetTrianglesDrawBuilder()
	defer renderer.ReturnTrianglesDrawBuilder(tb)
	w, h := ctx.DrawExtent.Width(), ctx.DrawExtent.Height()
	tb.AddQuad([2]float32{0, 0}, [2]float32{w, 0}, [2]float32{w, h}, [2]float32{0, h})

	transforms := scope.GetTransformations(ctx.DrawExtent, 0, [2]float32{}, 0, 0)
	transforms.LoadWindowViewingMatrices(cb)
	cb.Blend()
	cb.SetRGBA(renderer.RGBA{A: 1 - float32(b)/100})
	tb.GenerateCommands(cb)
	cb.DisableBlend()
}
