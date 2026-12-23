// platform/glfw/glfw.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// This a slightly modified version of the GLFW infrastructure from
// imgui-go-examples, where the main addition is cursor handling
// (backported from imgui's backends/imgui_impl_glfw.cpp), and some
// additional handling of text input outside of the imgui path.

// Package glfw implements platform.Window using GLFW.
package glfw

import (
	"fmt"
	"runtime"
	"slices"
	"unsafe"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/util"

	"github.com/AllenDang/cimgui-go/imgui"
	implglfw "github.com/AllenDang/cimgui-go/impl/glfw"
	implogl3 "github.com/AllenDang/cimgui-go/impl/opengl3"
	"github.com/go-gl/gl/v2.1/gl"
	glfw3 "github.com/go-gl/glfw/v3.4/glfw"
)

// glfwPlatform implements platform.Window using GLFW.
type glfwPlatform struct {
	imguiIO *imgui.IO

	window *glfw3.Window
	config *platform.Config

	mouseJustPressed       [3]bool
	mouseCursors           [imgui.MouseCursorCOUNT]*glfw3.Cursor
	currentCursor          *glfw3.Cursor
	cursorOverride         *glfw3.Cursor
	inputCharacters        string
	anyEvents              bool
	lastMouseX, lastMouseY float64
	multisample            bool
	windowTitle            string
	mouseCapture           math.Extent2D
	// These are the keys that are actively held down; for now just the
	// function keys, since all we currently need is F1 for beaconator.
	heldFKeys map[imgui.Key]any

	mouseDeltaMode         bool
	mouseDeltaStartPos     [2]float32
	mouseDeltaWindowCenter [2]float32
	mouseDelta             [2]float32

	appFocused bool

	// glfwFullScreen is set while the window uses GLFW full-screen mode on
	// a monitor, which vice uses on Windows and Linux.
	glfwFullScreen bool
}

// New opens the application window at the size and position given by config
// and returns the platform.Window that manages it.
func New(config *platform.Config, lg *log.Logger) (platform.Window, error) {
	lg.Info("Starting GLFW initialization")
	err := initGLFW()
	if err != nil {
		return nil, fmt.Errorf("failed to initialize glfw: %w", err)
	}
	lg.Infof("GLFW: %s", glfw3.GetVersionString())

	io := imgui.CurrentIO()
	io.SetBackendFlags(io.BackendFlags() | imgui.BackendFlagsHasMouseCursors)

	glfw3.WindowHint(glfw3.ContextVersionMajor, 2)
	glfw3.WindowHint(glfw3.ContextVersionMinor, 1)

	vm := glfw3.GetPrimaryMonitor().GetVideoMode()
	if config.InitialWindowSize[0] == 0 || config.InitialWindowSize[1] == 0 {
		if runtime.GOOS == "windows" {
			config.InitialWindowSize[0] = vm.Width - 200
			config.InitialWindowSize[1] = vm.Height - 300
		} else {
			config.InitialWindowSize[0] = vm.Width - 150
			config.InitialWindowSize[1] = vm.Height - 150
		}
	}
	if config.MainWindowSquare {
		config.InitialWindowSize = squareWindowSize(config.InitialWindowSize)
	}

	fitSavedWindowToMonitors(config)

	// Start with an invisible window so that we can position it first
	glfw3.WindowHint(glfw3.Visible, 0)
	// Disable GLFW_AUTO_ICONIFY to stop the window from automatically minimizing in fullscreen
	glfw3.WindowHint(glfw3.AutoIconify, 0)
	// Maybe enable multisampling
	if config.EnableMSAA {
		glfw3.WindowHint(glfw3.Samples, 4)
	}
	window, err := glfw3.CreateWindow(config.InitialWindowSize[0], config.InitialWindowSize[1], "vice", nil, nil)
	if err != nil {
		glfw3.Terminate()
		return nil, fmt.Errorf("failed to create window: %w", err)
	}
	if config.MainWindowSquare {
		window.SetAspectRatio(1, 1)
	}
	window.SetPos(config.InitialWindowPosition[0], config.InitialWindowPosition[1])
	window.Show()
	window.MakeContextCurrent()

	g := &glfwPlatform{
		config:      config,
		imguiIO:     io,
		window:      window,
		multisample: config.EnableMSAA,
		heldFKeys:   make(map[imgui.Key]any),
		appFocused:  true,
	}
	g.installCallbacks()
	g.createMouseCursors()
	g.EnableVSync(true)

	// Enter full-screen mode after the window is shown, so that the window
	// returns to its saved size and position when it leaves full-screen mode.
	if config.StartInFullScreen {
		g.EnableFullScreen(true)
	}

	lg.Info("Finished GLFW initialization")

	return g, nil
}

// initGLFW initializes GLFW. glfw3.Init only logs a platform error from
// glfwInit and returns nil, though GLFW is then uninitialized and its first
// use panics. GLFW keeps that error for GetError, so report it instead.
func initGLFW() (err error) {
	if err := glfw3.Init(); err != nil {
		return err
	}

	code, desc := glfw3.GetError()
	defer func() {
		if recover() != nil {
			err = fmt.Errorf("%s: %s", code, desc)
		}
	}()
	glfw3.GetPlatform() // panics if GLFW is not initialized
	return nil
}

func squareWindowSize(size [2]int) [2]int {
	if size[0] <= 0 || size[1] <= 0 {
		return size
	}
	s := min(size[0], size[1])
	return [2]int{s, s}
}

func (g *glfwPlatform) SetMainWindowSquare(square bool) {
	g.config.MainWindowSquare = square
	if square {
		g.window.SetAspectRatio(1, 1)
		if !g.IsFullScreen() {
			size := squareWindowSize(g.WindowSize())
			g.window.SetSize(size[0], size[1])
		}
	} else {
		g.window.SetAspectRatio(glfw3.DontCare, glfw3.DontCare)
	}
}

func (g *glfwPlatform) DPIScale() float32 {
	if runtime.GOOS == "windows" {
		sx, sy := g.window.GetContentScale()
		return float32(int((sx + sy) / 2))
	} else {
		return g.FramebufferSize()[0] / g.DisplaySize()[0]
	}
}

func (g *glfwPlatform) EnableVSync(sync bool) {
	if sync {
		glfw3.SwapInterval(1)
	} else {
		glfw3.SwapInterval(0)
	}
}

// fitSavedWindowToMonitors moves the saved window position to the primary
// monitor if it is not on a connected monitor. It then shrinks the saved
// size to fit the primary monitor.
func fitSavedWindowToMonitors(c *platform.Config) {
	p := c.InitialWindowPosition
	if slices.ContainsFunc(glfw3.GetMonitors(), func(m *glfw3.Monitor) bool {
		x, y, w, h := m.GetWorkarea()
		return p[0] >= x && p[0] < x+w && p[1] >= y && p[1] < y+h
	}) {
		return
	}

	const margin = 100
	x, y, w, h := glfw3.GetPrimaryMonitor().GetWorkarea()
	c.InitialWindowPosition = [2]int{x + margin, y + margin}
	c.InitialWindowSize = [2]int{min(c.InitialWindowSize[0], w-2*margin), min(c.InitialWindowSize[1], h-2*margin)}
	if c.MainWindowSquare {
		c.InitialWindowSize = squareWindowSize(c.InitialWindowSize)
	}
}

// restoreSavedWindow puts the window in windowed mode at its saved size
// and position.
func (g *glfwPlatform) restoreSavedWindow() {
	pos, size := g.config.InitialWindowPosition, g.config.InitialWindowSize
	if g.config.MainWindowSquare {
		size = squareWindowSize(size)
	}
	g.window.SetMonitor(nil, pos[0], pos[1], size[0], size[1], glfw3.DontCare)
}

func (g *glfwPlatform) MonitorCallback(monitor *glfw3.Monitor, event glfw3.PeripheralEvent) {
	// With no monitor connected, wait until one is connected.
	if len(glfw3.GetMonitors()) == 0 {
		return
	}

	fitSavedWindowToMonitors(g.config)

	// When a full-screen window's monitor is disconnected, GLFW returns the
	// window to windowed mode at the full-screen size.
	if g.glfwFullScreen && g.window.GetMonitor() == nil {
		g.glfwFullScreen = false
		g.restoreSavedWindow()
	}
}

func (g *glfwPlatform) Dispose() {
	// Shut down viewport backends before destroying the window.
	imgui.DestroyPlatformWindows()
	implogl3.Shutdown()
	implglfw.Shutdown()

	g.window.Destroy()
	glfw3.Terminate()
}

func (g *glfwPlatform) GetMouse() *platform.MouseState {
	return platform.NewMouseState(util.Select(g.mouseDeltaMode, g.mouseDelta, [2]float32{}))
}

func (g *glfwPlatform) GetKeyboard() *platform.KeyboardState {
	return platform.NewKeyboardState(g.InputCharacters(), g.heldFKeys)
}

func (g *glfwPlatform) InputCharacters() string {
	return g.inputCharacters
}

func (g *glfwPlatform) ShouldStop() bool {
	return g.window.ShouldClose()
}

func (g *glfwPlatform) CancelShouldStop() {
	g.window.SetShouldClose(false)
}

func (g *glfwPlatform) ProcessEvents() bool {
	g.inputCharacters = ""
	g.anyEvents = false

	glfw3.PollEvents()

	if g.anyEvents {
		return true
	}

	for i := range len(g.mouseJustPressed) {
		if g.window.GetMouseButton(glfwButtonIDByIndex[imgui.MouseButton(i)]) == glfw3.Press {
			return true
		}
	}

	x, y := g.window.GetCursorPos()
	if x != g.lastMouseX || y != g.lastMouseY {
		g.lastMouseX, g.lastMouseY = x, y
		return true
	}

	return false
}

func (g *glfwPlatform) DisplaySize() [2]float32 {
	w, h := g.window.GetSize()
	return [2]float32{float32(w), float32(h)}
}

func (g *glfwPlatform) WindowSize() [2]int {
	w, h := g.window.GetSize()
	return [2]int{w, h}
}

func (g *glfwPlatform) FramebufferSize() [2]float32 {
	w, h := g.window.GetFramebufferSize()
	return [2]float32{float32(w), float32(h)}
}

func (g *glfwPlatform) NewFrame() {
	// Let the imgui backends update their internal state for viewport management.
	implogl3.NewFrame()
	implglfw.NewFrame()
	g.ensureViewportMonitors()
	clampMonitorWorkBounds()

	// Re-apply the macOS Ctrl↔Super swap. The imgui GLFW backend's
	// callbacks call ImGui_ImplGlfw_UpdateKeyModifiers which maps
	// physical keys directly (Control→ModCtrl, Super→ModSuper),
	// overwriting the swap we set in our own callbacks. We re-apply
	// it here so the correct mapping is in effect for the rest of
	// the frame.
	g.updateKeyModifiers()

	if g.multisample {
		gl.Enable(gl.MULTISAMPLE)
	}

	// implglfw.NewFrame() sets io.DisplaySize (window size in screen coords)
	// and io.DisplayFramebufferScale (framebuffer/window ratio) correctly.
	// We don't override them; our renderer reads display size and scale
	// from the draw data.

	// Clear stale mouseJustPressed flags. The imgui GLFW backend now
	// handles mouse button and position tracking for all windows (main
	// and secondary viewports) via its installed callbacks.
	for i := range len(g.mouseJustPressed) {
		g.mouseJustPressed[i] = false
	}

	// Mouse cursor
	imgui_cursor := imgui.CurrentMouseCursor()

	if g.cursorOverride != nil {
		// A pane set a specific OS cursor (e.g., ERAM); show it
		// regardless of the imgui cursor state.
		g.currentCursor = g.cursorOverride
		g.window.SetCursor(g.cursorOverride)
		g.window.SetInputMode(glfw3.CursorMode, glfw3.CursorNormal)
	} else if g.mouseDeltaMode || imgui_cursor == imgui.MouseCursorNone {
		// Hide OS mouse cursor (the pane draws its own)
		g.window.SetInputMode(glfw3.CursorMode, glfw3.CursorHidden)
	} else {
		// Show standard OS mouse cursor
		cursor := g.mouseCursors[imgui_cursor]
		if cursor == nil {
			cursor = g.mouseCursors[imgui.MouseCursorArrow]
		}
		if cursor != g.currentCursor {
			g.currentCursor = cursor
			g.window.SetCursor(cursor)
		}
		g.window.SetInputMode(glfw3.CursorMode, glfw3.CursorNormal)
	}

	// If mouse capture is enabled, check the mouse position and clamp it
	// to the bounds if necessary.
	if g.mouseCapture.Width() > 0 && g.mouseCapture.Height() > 0 {
		pc := g.getCursorPos()
		if !g.mouseCapture.Inside(pc) {
			pc = g.mouseCapture.ClosestPointInBox(pc)
			g.window.SetCursorPos(float64(pc[0]), float64(pc[1]))
		}
	}
	if g.mouseDeltaMode {
		g.mouseDelta = math.Sub2f(g.getCursorPos(), g.mouseDeltaWindowCenter)
		g.window.SetCursorPos(float64(g.mouseDeltaWindowCenter[0]), float64(g.mouseDeltaWindowCenter[1]))
	}
}

func (g *glfwPlatform) ensureViewportMonitors() {
	io := imgui.CurrentIO()
	if io.ConfigFlags()&imgui.ConfigFlagsViewportsEnable == 0 {
		return
	}
	if imgui.CurrentPlatformIO().Monitors().Size > 0 {
		return
	}

	backendFlags := io.BackendFlags()
	backendFlags &^= imgui.BackendFlagsPlatformHasViewports
	backendFlags &^= imgui.BackendFlagsHasMouseHoveredViewport
	io.SetBackendFlags(backendFlags)
	io.SetConfigFlags(io.ConfigFlags() &^ imgui.ConfigFlagsViewportsEnable)
}

// clampMonitorWorkBounds fixes a bug where glfwGetMonitorWorkarea returns
// work bounds that extend outside the monitor's main bounds on Windows
// with certain DPI scaling configurations. imgui asserts that WorkRect is
// contained in MainRect during NewFrame; without this clamp the assertion
// crashes the application. See https://github.com/ocornut/imgui/issues/7219
//
// The implementation accesses the C ImGuiPlatformMonitor struct fields
// directly via unsafe.Pointer rather than using the cimgui-go Go wrapper
// methods, which crash under Go 1.25's stricter cgo pointer checker due
// to the way ReinterpretCast passes pointers across the cgo boundary.
func clampMonitorWorkBounds() {
	pio := imgui.CurrentPlatformIO()
	monitors := pio.Monitors()
	if monitors.Size == 0 {
		return
	}

	// monitors.Data is *PlatformMonitor, a Go struct whose sole field
	// is CData (*C.ImGuiPlatformMonitor), a C pointer to the first
	// element of the C array of monitors.
	arrayBase := *(*unsafe.Pointer)(unsafe.Pointer(monitors.Data))

	// C struct layout (64-bit):
	//   ImVec2 MainPos  [offset  0] (2 x float32)
	//   ImVec2 MainSize [offset  8]
	//   ImVec2 WorkPos  [offset 16]
	//   ImVec2 WorkSize [offset 24]
	//   float  DpiScale [offset 32]
	//   void*  PlatformHandle [offset 40, with 4 bytes padding]
	// Total size: 48 bytes on 64-bit, 40 on 32-bit.
	ptrSize := unsafe.Sizeof(uintptr(0))
	monitorSize := uintptr(36) + (ptrSize-(36%ptrSize))%ptrSize + ptrSize

	for i := range monitors.Size {
		mon := unsafe.Add(arrayBase, int(uintptr(i)*monitorSize))

		mainPosX := *(*float32)(unsafe.Add(mon, 0))
		mainPosY := *(*float32)(unsafe.Add(mon, 4))
		mainSizeX := *(*float32)(unsafe.Add(mon, 8))
		mainSizeY := *(*float32)(unsafe.Add(mon, 12))

		// Guard against monitors with uninitialized main bounds (e.g. during
		// hot-plug or driver quirks). imgui asserts MainSize > 0 in NewFrame.
		if mainSizeX <= 0 || mainSizeY <= 0 {
			*(*float32)(unsafe.Add(mon, 8)) = 1
			*(*float32)(unsafe.Add(mon, 12)) = 1
			*(*float32)(unsafe.Add(mon, 16)) = mainPosX // WorkPos = MainPos
			*(*float32)(unsafe.Add(mon, 20)) = mainPosY
			*(*float32)(unsafe.Add(mon, 24)) = 1
			*(*float32)(unsafe.Add(mon, 28)) = 1
			continue
		}

		workPosX := (*float32)(unsafe.Add(mon, 16))
		workPosY := (*float32)(unsafe.Add(mon, 20))
		workSizeX := (*float32)(unsafe.Add(mon, 24))
		workSizeY := (*float32)(unsafe.Add(mon, 28))

		mainRight := mainPosX + mainSizeX
		mainBottom := mainPosY + mainSizeY

		if *workPosX < mainPosX {
			*workSizeX -= mainPosX - *workPosX
			*workPosX = mainPosX
		}
		if *workPosY < mainPosY {
			*workSizeY -= mainPosY - *workPosY
			*workPosY = mainPosY
		}
		if *workPosX+*workSizeX > mainRight {
			*workSizeX = mainRight - *workPosX
		}
		if *workPosY+*workSizeY > mainBottom {
			*workSizeY = mainBottom - *workPosY
		}

		// Safety net: if work bounds are still invalid after clamping
		// (e.g. negative size from work area entirely outside main
		// bounds, or GLFW reporting bogus coordinates during display
		// changes), fall back to main bounds as imgui recommends.
		if *workSizeX <= 0 || *workSizeY <= 0 ||
			*workPosX < mainPosX || *workPosY < mainPosY ||
			*workPosX+*workSizeX > mainRight || *workPosY+*workSizeY > mainBottom {
			*workPosX = mainPosX
			*workPosY = mainPosY
			*workSizeX = mainSizeX
			*workSizeY = mainSizeY
		}
	}
}

func (g *glfwPlatform) getCursorPos() [2]float32 {
	x, y := g.window.GetCursorPos()
	return [2]float32{float32(int(x)), float32(int(y))}
}

func (g *glfwPlatform) PostRender() {
	g.window.SwapBuffers()
}

// RenderImgui draws imgui's contents with the OpenGL 3 backend. Both the
// main window and the secondary viewports go through it, which avoids the
// DPI discrepancies that came from drawing imgui with our own renderer.
func (g *glfwPlatform) RenderImgui() {
	imgui.Render()
	implogl3.RenderDrawData(imgui.CurrentDrawData())

	if imgui.CurrentIO().ConfigFlags()&imgui.ConfigFlagsViewportsEnable != 0 {
		imgui.UpdatePlatformWindows()
		imgui.RenderPlatformWindowsDefault()
		g.MakeContextCurrent()
	}
}

func (g *glfwPlatform) MakeContextCurrent() {
	defer func() {
		if r := recover(); r != nil {
			// The GLFW Go bindings queue errors in a channel and
			// panic on the next GLFW call if the error wasn't
			// consumed. Clipboard FormatUnavailable errors on
			// Windows can leak through imgui's internal GLFW calls
			// and surface here.
		}
	}()
	g.window.MakeContextCurrent()
}

// InitViewportBackends initializes the imgui GLFW and OpenGL3 backends
// for multi-viewport support. Must be called after OpenGL is initialized
// (i.e., after gl.Init() in ogl21.NewRenderer).
func (g *glfwPlatform) InitViewportBackends() {
	// Extract the raw *C.GLFWwindow pointer from go-gl/glfw's Window.
	// Window.data (*C.GLFWwindow) is the first field of the struct.
	rawPtr := *(*unsafe.Pointer)(unsafe.Pointer(g.window))
	implWindow := implglfw.NewGLFWwindowFromC(rawPtr)

	// Initialize the GLFW backend WITHOUT installing callbacks yet.
	implglfw.InitForOpenGL(implWindow, false)
	// Install callbacks on the main window. The default chaining behavior
	// chains only for the main window (window == bd->Window), which ensures
	// go-gl/glfw's callbacks fire for the main window but not for secondary
	// viewport windows (which go-gl/glfw doesn't know about).
	implglfw.InstallCallbacks(implWindow)
	// imgui replaces the monitor callback with an empty function of its
	// own, so install ours after it.
	glfw3.SetMonitorCallback(g.MonitorCallback)

	// Initialize the OpenGL3 backend with GLSL 1.20 for OpenGL 2.1 compatibility.
	implogl3.InitV("#version 120")
	g.ensureViewportMonitors()

}

// SetViewportFloating sets the GLFW_FLOATING attribute on a secondary
// viewport window identified by its raw GLFWwindow* handle. The GLFW
// backend only sets this at window creation; this allows dynamic toggling
// for pin/unpin behavior.
func (g *glfwPlatform) SetViewportFloating(handle uintptr, floating bool) {
	if handle == 0 {
		return
	}
	// Wrap the raw GLFWwindow* as a go-gl/glfw Window.
	// glfw3.Window's first field is data *C.GLFWwindow.
	var win glfw3.Window
	*(*unsafe.Pointer)(unsafe.Pointer(&win)) = unsafe.Add(nil, handle)

	val := 0
	if floating {
		val = 1
	}
	win.SetAttrib(glfw3.Floating, val)
}

func (g *glfwPlatform) IsAppFocused() bool {
	return g.appFocused
}

func (g *glfwPlatform) installCallbacks() {
	g.window.SetMouseButtonCallback(g.mouseButtonChange)
	g.window.SetScrollCallback(g.mouseScrollChange)
	g.window.SetKeyCallback(g.keyChange)
	g.window.SetCharCallback(g.charChange)
	g.window.SetFocusCallback(g.focusChange)
	g.window.SetPosCallback(g.windowMoved)
	g.window.SetSizeCallback(g.windowResized)
}

// windowMoved and windowResized keep the saved window geometry current
// while the window is in windowed mode, so that it holds the windowed
// geometry when the window is in full-screen mode.
func (g *glfwPlatform) windowMoved(window *glfw3.Window, x, y int) {
	if g.isWindowed() {
		g.config.InitialWindowPosition = [2]int{x, y}
	}
}

func (g *glfwPlatform) windowResized(window *glfw3.Window, width, height int) {
	if g.isWindowed() {
		g.config.InitialWindowSize = [2]int{width, height}
	}
}

// isWindowed reports whether the window is neither in full-screen mode nor
// minimized. glfwFullScreen is still set while GLFW returns a full-screen
// window to windowed mode after its monitor is disconnected.
func (g *glfwPlatform) isWindowed() bool {
	return !g.glfwFullScreen && !g.IsFullScreen() && g.window.GetAttrib(glfw3.Iconified) == 0
}

func (g *glfwPlatform) focusChange(window *glfw3.Window, focused bool) {
	g.appFocused = focused
	g.anyEvents = true
}

var glfwButtonIndexByID = map[glfw3.MouseButton]imgui.MouseButton{
	glfw3.MouseButton1: platform.MouseButtonPrimary,
	glfw3.MouseButton2: platform.MouseButtonSecondary,
	glfw3.MouseButton3: platform.MouseButtonTertiary,
}

var glfwButtonIDByIndex = map[imgui.MouseButton]glfw3.MouseButton{
	platform.MouseButtonPrimary:   glfw3.MouseButton1,
	platform.MouseButtonSecondary: glfw3.MouseButton2,
	platform.MouseButtonTertiary:  glfw3.MouseButton3,
}

func (g *glfwPlatform) mouseButtonChange(window *glfw3.Window, rawButton glfw3.MouseButton, action glfw3.Action, mods glfw3.ModifierKey) {
	buttonIndex, known := glfwButtonIndexByID[rawButton]

	if !known {
		return
	}

	g.anyEvents = true
	if action == glfw3.Press {
		g.mouseJustPressed[buttonIndex] = true
	}
	g.updateKeyModifiers()
}

func (g *glfwPlatform) mouseScrollChange(window *glfw3.Window, x, y float64) {
	g.anyEvents = true
	g.imguiIO.AddMouseWheelDelta(float32(x), float32(y))
}

func (g *glfwPlatform) keyChange(window *glfw3.Window, keycode glfw3.Key, scancode int, action glfw3.Action, mods glfw3.ModifierKey) {
	g.anyEvents = true
	g.updateKeyModifiers()

	// TODO: this can probably be done more cleanly/consistently through imgui
	for i, k := range []glfw3.Key{glfw3.KeyF1, glfw3.KeyF2, glfw3.KeyF3, glfw3.KeyF4, glfw3.KeyF5, glfw3.KeyF6, glfw3.KeyF7, glfw3.KeyF8,
		glfw3.KeyF9, glfw3.KeyF10, glfw3.KeyF11, glfw3.KeyF12, glfw3.KeyF13, glfw3.KeyF14, glfw3.KeyF15, glfw3.KeyF16} {
		if g.window.GetKey(k) == glfw3.Press {
			g.heldFKeys[imgui.KeyF1+imgui.Key(i)] = nil
		}
		if g.window.GetKey(k) == glfw3.Release {
			delete(g.heldFKeys, imgui.KeyF1+imgui.Key(i))
		}
	}

	if action != glfw3.Press && action != glfw3.Release {
		return
	}

	kc := translateUntranslatedKey(keycode, scancode)
	imguikey := glfwKeyToImguiKey(kc)
	g.imguiIO.AddKeyEvent(imguikey, action == glfw3.Press)
}

func (g *glfwPlatform) updateKeyModifiers() {
	g.imguiIO.AddKeyEvent(imgui.ModShift, g.window.GetKey(glfw3.KeyLeftShift) == glfw3.Press || g.window.GetKey(glfw3.KeyRightShift) == glfw3.Press)
	g.imguiIO.AddKeyEvent(imgui.ModAlt, g.window.GetKey(glfw3.KeyLeftAlt) == glfw3.Press || g.window.GetKey(glfw3.KeyRightAlt) == glfw3.Press)
	g.imguiIO.AddKeyEvent(imgui.ModCtrl, g.window.GetKey(glfw3.KeyLeftControl) == glfw3.Press || g.window.GetKey(glfw3.KeyRightControl) == glfw3.Press)
	g.imguiIO.AddKeyEvent(imgui.ModSuper, g.window.GetKey(glfw3.KeyLeftSuper) == glfw3.Press || g.window.GetKey(glfw3.KeyRightSuper) == glfw3.Press)
}

func (g *glfwPlatform) charChange(window *glfw3.Window, char rune) {
	g.anyEvents = true
	// imgui character input is handled by implglfw.InstallCallbacks.
	g.inputCharacters = g.inputCharacters + string(char)
}

func (g *glfwPlatform) SetWindowTitle(text string) {
	if text != g.windowTitle {
		g.window.SetTitle(text)
		g.windowTitle = text
	}
}

func (g *glfwPlatform) GetClipboard() imgui.ClipboardHandler {
	return glfwClipboard{window: g.window}
}

type glfwClipboard struct {
	window *glfw3.Window
}

func (cb glfwClipboard) GetClipboard() (result string) {
	defer func() {
		if r := recover(); r != nil {
			// On Windows, the GLFW clipboard can panic with
			// FormatUnavailable if the clipboard contents can't be
			// converted to a string (e.g., an image is copied).
			result = ""
		}
	}()
	return cb.window.GetClipboardString()
}

func (cb glfwClipboard) SetClipboard(text string) {
	cb.window.SetClipboardString(text)
}

func (g *glfwPlatform) GetJoystickButtonState(button platform.JoystickButton) bool {
	for jid := glfw3.Joystick1; jid <= glfw3.JoystickLast; jid++ {
		joy := glfw3.Joystick(jid)
		if !joy.Present() {
			continue
		}
		if joy.GetGUID() != button.JoystickGUID {
			continue
		}
		return joy.GetButtons()[button.Button] == glfw3.Press
	}
	return false
}

func (g *glfwPlatform) GetJoystickPressedButtons() []platform.JoystickButton {
	result := make([]platform.JoystickButton, 0)
	for jid := glfw3.Joystick1; jid <= glfw3.JoystickLast; jid++ {
		joy := glfw3.Joystick(jid)
		if !joy.Present() {
			continue
		}
		for button, state := range joy.GetButtons() {
			if state == glfw3.Press {
				result = append(result, platform.JoystickButton{JoystickGUID: joy.GetGUID(), Button: button})
			}
		}
	}
	return result
}
