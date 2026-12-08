// platform/glfw/fullscreen_other.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build !darwin

package glfw

import (
	glfw3 "github.com/go-gl/glfw/v3.4/glfw"
)

func (g *glfwPlatform) IsFullScreen() bool {
	return g.window.GetMonitor() != nil
}

// EnableFullScreen uses the monitor that holds the largest part of the
// window. Leaving full-screen mode restores the window to the size and
// position that it had before.
func (g *glfwPlatform) EnableFullScreen(fullscreen bool) {
	if fullscreen == g.IsFullScreen() {
		return
	}

	if fullscreen {
		g.config.InitialWindowSize = g.WindowSize()
		g.config.InitialWindowPosition = g.WindowPosition()
		monitor := g.monitorUnderWindow()
		vm := monitor.GetVideoMode()
		g.window.SetMonitor(monitor, 0, 0, vm.Width, vm.Height, vm.RefreshRate)
		g.glfwFullScreen = true
	} else {
		g.glfwFullScreen = false
		g.restoreSavedWindow()
	}
}

// monitorUnderWindow returns the monitor whose work area holds the largest
// part of the window, or the primary monitor if the window is on none.
func (g *glfwPlatform) monitorUnderWindow() *glfw3.Monitor {
	wx, wy := g.window.GetPos()
	ww, wh := g.window.GetSize()
	best, bestArea := glfw3.GetPrimaryMonitor(), 0
	for _, m := range glfw3.GetMonitors() {
		x, y, w, h := m.GetWorkarea()
		ox := min(wx+ww, x+w) - max(wx, x)
		oy := min(wy+wh, y+h) - max(wy, y)
		if ox > 0 && oy > 0 && ox*oy > bestArea {
			best, bestArea = m, ox*oy
		}
	}
	return best
}
