// platform/glfw/cursor.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package glfw

import (
	"fmt"
	"image"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"

	"github.com/AllenDang/cimgui-go/imgui"
	glfw3 "github.com/go-gl/glfw/v3.4/glfw"
)

// cursor implements platform.Cursor. It keeps a reference to the platform
// that created it so that destroying it can clear the platform's references
// to the underlying GLFW cursor.
type cursor struct {
	g      *glfwPlatform
	handle *glfw3.Cursor
}

func (c *cursor) SetOverride() {
	c.g.cursorOverride = c.handle
}

func (c *cursor) Destroy() {
	if c.handle == nil {
		return
	}
	if c.g.cursorOverride == c.handle {
		c.g.cursorOverride = nil
	}
	if c.g.currentCursor == c.handle {
		c.g.currentCursor = nil
	}
	c.handle.Destroy()
	c.handle = nil
}

func (g *glfwPlatform) ClearCursorOverride() {
	g.cursorOverride = nil
}

func (g *glfwPlatform) CreateCursorFromImage(img *image.RGBA, hotspotX, hotspotY int) (platform.Cursor, error) {
	if img == nil {
		return nil, fmt.Errorf("cursor image is nil")
	}
	w := img.Rect.Dx()
	h := img.Rect.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("cursor image has invalid size")
	}
	hotspotX = math.Clamp(hotspotX, 0, w-1)
	hotspotY = math.Clamp(hotspotY, 0, h-1)
	handle := glfw3.CreateCursor(img, hotspotX, hotspotY)
	if handle == nil {
		return nil, fmt.Errorf("failed to create cursor")
	}
	return &cursor{g: g, handle: handle}, nil
}

func (g *glfwPlatform) createMouseCursors() {
	g.mouseCursors[imgui.MouseCursorArrow] = glfw3.CreateStandardCursor(glfw3.ArrowCursor)
	g.mouseCursors[imgui.MouseCursorTextInput] = glfw3.CreateStandardCursor(glfw3.IBeamCursor)
	g.mouseCursors[imgui.MouseCursorResizeAll] = glfw3.CreateStandardCursor(glfw3.ArrowCursor) // FIXME: GLFW doesn't have this.
	g.mouseCursors[imgui.MouseCursorResizeNS] = glfw3.CreateStandardCursor(glfw3.VResizeCursor)
	g.mouseCursors[imgui.MouseCursorResizeEW] = glfw3.CreateStandardCursor(glfw3.HResizeCursor)
	g.mouseCursors[imgui.MouseCursorResizeNESW] = glfw3.CreateStandardCursor(glfw3.ArrowCursor) // FIXME: GLFW doesn't have this.
	g.mouseCursors[imgui.MouseCursorResizeNWSE] = glfw3.CreateStandardCursor(glfw3.ArrowCursor) // FIXME: GLFW doesn't have this.
	g.mouseCursors[imgui.MouseCursorHand] = glfw3.CreateStandardCursor(glfw3.HandCursor)

}

func (g *glfwPlatform) StartCaptureMouse(e math.Extent2D) {
	g.StopMouseDeltaMode()
	g.mouseCapture = math.Extent2D{
		P0: [2]float32{math.Ceil(e.P0[0]), math.Ceil(e.P0[1])},
		P1: [2]float32{math.Floor(e.P1[0]), math.Floor(e.P1[1])}}
}

func (g *glfwPlatform) EndCaptureMouse() {
	g.mouseCapture = math.Extent2D{}
}

func (g *glfwPlatform) StartMouseDeltaMode() {
	g.EndCaptureMouse()

	g.mouseDeltaMode = true
	g.mouseDelta = [2]float32{}
	g.mouseDeltaStartPos = g.getCursorPos()

	// Put the mouse at the center of the window (where we'll reset it
	// after each frame) so that there's plenty of room for movement to get
	// deltas in all directions.
	wsz := g.WindowSize()
	wsz[0] /= 2
	wsz[1] /= 2
	g.window.SetCursorPos(float64(wsz[0]), float64(wsz[1]))
	g.mouseDeltaWindowCenter = g.getCursorPos()
}

func (g *glfwPlatform) StopMouseDeltaMode() {
	if g.mouseDeltaMode {
		g.mouseDeltaMode = false
		g.SetMousePosition(g.mouseDeltaStartPos)
	}
}

func (g *glfwPlatform) SetMousePosition(p [2]float32) {
	g.window.SetCursorPos(float64(p[0]), float64(p[1]))
}
