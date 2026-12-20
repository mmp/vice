// cmd/vice/platform_native.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build !js

package main

// This file has the parts of startup that depend on the desktop platform:
// the window, OpenGL, and the native speech models.

import (
	"errors"
	"fmt"

	"github.com/mmp/vice/client"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/parakeet"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/platform/glfw"
	"github.com/mmp/vice/platform/sdl2"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/renderer/ogl21"
	"github.com/mmp/vice/speech/tts"

	"github.com/AllenDang/cimgui-go/imgui"
)

// initPlatformAndRenderer creates the application window, initializes
// OpenGL, loads fonts, and logs GPU information.
func initPlatformAndRenderer(config *Config, lg *log.Logger) (platform.Platform, renderer.Renderer) {
	// Audio initialization is independent of GLFW and OpenGL, so it can run
	// on a background goroutine while the main thread sets up the window.
	var snd audio.Engine
	audioDone := make(chan struct{})
	go func() {
		defer close(audioDone)
		snd = sdl2.New(lg, true /* request microphone */)
	}()

	win, err := glfw.New(&config.Config, lg)
	if err != nil {
		panic(fmt.Sprintf("Unable to create application window: %v", err))
	}

	imgui.CurrentPlatformIO().SetClipboardHandler(win.GetClipboard())

	render, err := ogl21.NewRenderer(lg)
	if err != nil {
		panic(fmt.Sprintf("Unable to initialize OpenGL: %v", err))
	}
	gui.InitFonts(win.DPIScale(), lg)

	// Initialize viewport backends now that OpenGL is ready.
	win.InitViewportBackends()

	// Capture GPU info for crash reports now that OpenGL is initialized
	lg.SetGPUInfo(render.GetGPUInfo())

	<-audioDone

	return platform.Join(win, snd), render
}

// startBackgroundModelLoading kicks off background loading of the
// speech-to-text and TTS models, and starts a goroutine to check for
// speech-to-text CPU compatibility errors.
//
// uploadDone, when non-nil, gates the cgo model loads on a prior
// run's crash-stderr upload completing. A recurring init-time crash
// inside whisper.cpp would otherwise kill the next run before the report
// is shipped, leaving it stranded forever.
func startBackgroundModelLoading(config *Config, plat platform.Platform, lg *log.Logger,
	uploadDone <-chan struct{}) {
	// If a prior run hit a GPU-init failure, stay on CPU to avoid the
	// follow-on crash from whisper.cpp's Vulkan backend.
	if config.WhisperGPUDisabled {
		parakeet.DisableGPU()
	}

	client.PreloadSTTModel(lg, uploadDone, func() { config.WhisperGPUDisabled = true })

	// Start loading the TTS model in the background so it's ready
	// when pilot readbacks or contacts are needed. With no audio device
	// there's nothing to play it on, so don't bother.
	if err := plat.AudioPlaybackError(); err != nil {
		lg.Warnf("Not loading the TTS model: %v", err)
		ShowErrorDialog(plat, lg, "Audio playback is unavailable on this computer: %v\n\n"+
			"You will not hear pilot transmissions or alerts; they are still "+
			"shown as text.", err)
	} else {
		tts.PreloadTTSModel(lg, uploadDone, audio.SampleRate)
	}

	// Check for speech recognition model errors asynchronously and show dialog if CPU not supported.
	go func() {
		if err := client.STTModelError(); err != nil {
			if errors.Is(err, client.ErrWindowsARM) {
				ShowErrorDialog(plat, lg, "Speech-to-text is unavailable on this computer.\n\n"+
					"You appear to be running vice on a Windows ARM device (e.g., Snapdragon) "+
					"using x86 emulation. The speech recognition engine requires native x86 "+
					"instructions (AVX/AVX2) that cannot be emulated on ARM processors.\n\n"+
					"You can still use vice, but the push-to-talk voice command feature will not work.")
			} else if errors.Is(err, client.ErrCPUNotSupported) {
				ShowErrorDialog(plat, lg, "Speech-to-text is unavailable on this computer.\n\n"+
					"Your CPU does not support the instruction sets required by the "+
					"speech recognition engine (AVX2, FMA, BMI2, F16C). You can still "+
					"use vice, but the push-to-talk voice command feature will not work.\n\n"+
					"CPUs from Intel Haswell (2013) / AMD Excavator (2015) and later "+
					"typically support these instructions.")
			}
		}
	}()
}
