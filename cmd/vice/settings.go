// cmd/vice/settings.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"cmp"
	_ "embed"
	"fmt"
	gomath "math"
	"strconv"
	"strings"
	"time"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/speech/tts"
	"github.com/mmp/vice/util"
)

// uiAudioInputDevices returns the available microphones, re-enumerating them
// no more than once a second: SDL may redetect the audio hardware for each
// query, but a device that is turned on while the menu is open should still
// show up.
func uiAudioInputDevices(p platform.Platform) []string {
	if time.Since(ui.micDevicesTime) > time.Second {
		ui.micDevices = p.GetAudioInputDevices()
		ui.micDevicesTime = time.Now()
	}
	return ui.micDevices
}

func uiDrawSettingsWindow(c *client.ControlClient, config *Config, activeRadarScope scope.Scope, p platform.Platform, lg *log.Logger) {
	if !ui.showSettings {
		return
	}

	if ui.openSTTSettings {
		imgui.SetNextWindowFocus()
	}
	applyPinWindowClass("Settings", config, p)
	imgui.BeginV("Settings", &ui.showSettings, imgui.WindowFlagsAlwaysAutoResize)
	drawPinButton("Settings", config.UnpinnedWindows, p)

	if imgui.SliderFloatV("Simulation speed", &c.State.SimRate, 1, 20, "%.1f", 0) {
		c.SetSimRate(c.State.SimRate)
	}

	update := !config.InhibitDiscordActivity
	imgui.Checkbox("Update Discord activity status", &update)
	config.InhibitDiscordActivity = !update

	send := !config.InhibitDataSharing
	imgui.Checkbox("Send voice recordings and flight records to the vice server", &send)
	config.InhibitDataSharing = !send

	imgui.Checkbox("Do not show scenario briefs at the start of scenarios", &config.NoBriefAtScenarioStart)

	if imgui.Checkbox("Enable tower initiated go-arounds due to separation", &config.EnableTowerGoArounds) {
		c.State.LaunchConfig.EnableTowerGoArounds = config.EnableTowerGoArounds
		c.SetLaunchConfig(c.State.LaunchConfig)
	}

	imgui.Separator()

	if imgui.BeginComboV("UI Font Size", strconv.Itoa(config.UIFontSize), imgui.ComboFlagsHeightLarge) {
		sizes := gui.AvailableFontSizes(gui.Fonts.RobotoRegular)
		for _, size := range sizes {
			if imgui.SelectableBoolV(strconv.Itoa(size), size == config.UIFontSize, 0, imgui.Vec2{}) {
				config.UIFontSize = size
				ui.font = gui.GetFont(gui.Fonts.RobotoRegular, config.UIFontSize)
				ui.fixedFont = gui.GetFont(gui.Fonts.RobotoMono, gui.FixedFontSize(config.UIFontSize))
			}
		}
		imgui.EndCombo()
	}

	imgui.Separator()

	if imgui.CollapsingHeaderBoolPtr("Display", nil) {
		if imgui.Checkbox("Enable anti-aliasing", &config.EnableMSAA) {
			uiShowModalDialog(gui.NewModalDialog(
				&MessageModalClient{
					title: "Alert",
					message: "You must restart vice for changes to the anti-aliasing " +
						"mode to take effect.",
				}, p), true)
		}

		if imgui.Checkbox("Maintain square main window", &config.MainWindowSquare) {
			p.SetMainWindowSquare(config.MainWindowSquare)
		}
	}

	// Show settings only for the windows that are actually displayed.
	for _, sc := range []any{config.MessagesWindow, config.FlightStripWindow, activeRadarScope} {
		if draw, ok := sc.(scope.UIDrawer); ok {
			if imgui.CollapsingHeaderBoolPtr(draw.DisplayName(), nil) {
				draw.DrawUI(p, &config.Config)
			}
		}
	}

	if imgui.CollapsingHeaderBoolPtr("Text to Speech", nil) {
		noAudio := p.AudioPlaybackError() != nil
		if noAudio {
			imgui.TextColored(imgui.Vec4{1, 1, 0, 1}, "Audio playback is unavailable on this computer.")
			imgui.BeginDisabled()
		}
		imgui.Checkbox("Disable", &config.DisableTextToSpeech)
		if imgui.SliderFloatV("Playback speed", &config.TTSPlaybackSpeed, 1.0, 2.5, "%.2fx", 0) {
			tts.SetPlaybackSpeed(config.TTSPlaybackSpeed)
		}
		if noAudio {
			imgui.EndDisabled()
		}
	}

	if ui.openSTTSettings && client.IsSTTAvailable() {
		imgui.SetNextItemOpen(true)
	}
	ui.openSTTSettings = false
	if client.IsSTTAvailable() && imgui.CollapsingHeaderBoolPtr("Speech to Text", nil) {
		// Push-to-talk key
		if config.UserPTTKey == imgui.KeyNone && config.UserPTTJoystick.JoystickGUID == "" {
			config.UserPTTKey = imgui.KeySemicolon
		}
		var keyName string
		if config.UserPTTKey != imgui.KeyNone {
			keyName = platform.GetImGuiKeyName(config.UserPTTKey)
		} else {
			keyName = platform.GetJoystickButtonName(config.UserPTTJoystick)
		}

		imgui.Text("Push-to-Talk Key: ")
		imgui.SameLine()
		imgui.TextColored(imgui.Vec4{0, 1, 1, 1}, keyName)

		if ui.pttCapture {
			imgui.TextColored(imgui.Vec4{1, 1, 0, 1}, "Press any key or side mouse button for Push-to-Talk...")
			if kb := p.GetKeyboard(); kb != nil {
				for key := range kb.Pressed {
					config.UserPTTKey = key
					config.UserPTTJoystick = platform.JoystickButton{}
					ui.pttCapture = false
					break
				}
			}
			// The left, right, and middle buttons are reserved for the scopes.
			for _, b := range []imgui.Key{imgui.KeyMouseX1, imgui.KeyMouseX2} {
				if imgui.IsKeyPressedBool(b) {
					config.UserPTTKey = b
					config.UserPTTJoystick = platform.JoystickButton{}
					ui.pttCapture = false
					break
				}
			}
			joystickButtons := p.GetJoystickPressedButtons()
			if len(joystickButtons) == 1 {
				config.UserPTTJoystick = joystickButtons[0]
				config.UserPTTKey = imgui.KeyNone
				ui.pttCapture = false
			}
		} else {
			imgui.SameLine()
			if imgui.Button("Change Key") {
				ui.pttCapture = true
			}
			imgui.SameLine()
			if imgui.Button("Clear") {
				config.UserPTTKey = imgui.KeyNone
				config.UserPTTJoystick = platform.JoystickButton{}
			}
		}

		// Microphone selection
		imgui.Text("Microphone:")
		imgui.SameLine()
		micName := cmp.Or(displayMicName(config.SelectedMicrophone), "Default")
		if imgui.BeginComboV("##microphone", micName, 0) {
			if imgui.SelectableBoolV("Default", config.SelectedMicrophone == "", 0, imgui.Vec2{}) {
				config.SelectedMicrophone = ""
				ui.testPTTResult = ""
			}
			for i, mic := range uiAudioInputDevices(p) {
				micFormatted := fmt.Sprintf("%s##mic%d", displayMicName(mic), i)
				if imgui.SelectableBoolV(micFormatted, mic == config.SelectedMicrophone, 0, imgui.Vec2{}) {
					config.SelectedMicrophone = mic
					ui.testPTTResult = ""
				}
			}
			imgui.EndCombo()
		}

		// Test PTT button
		if ui.testPTTActive {
			imgui.PushStyleColorVec4(imgui.ColButton, imgui.Vec4{0.8, 0.2, 0.2, 1})
		}
		imgui.Button("Test PTT (Hold)")
		if ui.testPTTActive {
			imgui.PopStyleColor()
		}

		// Handle Test PTT press (click starts, mouse-up ends)
		if imgui.IsItemClicked() && !ui.testPTTActive && !ui.pttRecording {
			ui.testPTTActive = true
			ui.testPTTResult = ""
			ui.testPTTLevelMu.Lock()
			ui.testPTTLevels = [6]float32{}
			ui.testPTTLevelIdx = 0
			ui.testPTTLevelMu.Unlock()

			if err := p.StartAudioRecordingWithDevice(config.SelectedMicrophone); err != nil {
				lg.Errorf("Test PTT: failed to start recording: %v", err)
				ui.testPTTActive = false
			} else {
				p.SetAudioStreamCallback(func(samples []int16) {
					// Update level meter
					ui.testPTTLevelMu.Lock()
					const windowSize = 800 // ~50ms at 16kHz
					for offset := 0; offset < len(samples); offset += windowSize {
						end := min(offset+windowSize, len(samples))
						window := samples[offset:end]
						sumSq := util.ReduceSlice(window, 0, func(s int16, sum float64) float64 {
							f := float64(s) / 32768.0
							return sum + f*f
						})
						rms := float32(gomath.Sqrt(sumSq / float64(len(window))))
						ui.testPTTLevels[ui.testPTTLevelIdx%len(ui.testPTTLevels)] = rms
						ui.testPTTLevelIdx++
					}
					ui.testPTTLevelMu.Unlock()

					// Resample and play back in real time
					resampled := resample16kTo44k(samples)
					p.AppendSpeechPCM(resampled)
				})
			}
		}

		// Handle Test PTT release (any mouse-up ends it)
		if ui.testPTTActive && !imgui.IsMouseDown(0) {
			ui.testPTTActive = false
			p.SetAudioStreamCallback(nil)

			if p.IsAudioRecording() {
				if samples, err := p.StopAudioRecording(); err != nil {
					lg.Warnf("Test PTT: %v", err)
				} else {
					ui.testPTTResult = describeMicTest(samples)
				}
			}
		}

		// Sound meter and recording indicator (shown while Test PTT is held)
		if ui.testPTTActive {
			imgui.SameLine()
			uiDrawAudioMeter()
			imgui.SameLine()
			imgui.TextColored(imgui.Vec4{1, 0, 0, 1}, "Recording...")
			imgui.Text("Speech usually peaks in the lighter part of the meter.")
		} else if ui.testPTTResult != "" {
			imgui.TextUnformatted(ui.testPTTResult)
		}

		if client.IsSTTModelLoading() {
			imgui.Text("Loading the speech recognition model...")
		}

		if p.IsAudioRecording() && !ui.testPTTActive {
			imgui.TextColored(imgui.Vec4{1, 0, 0, 1}, "Recording...")
		} else if !p.IsAudioRecording() {
			if transcription := c.GetLastTranscription(); transcription != "" {
				durationMs := c.GetLastSTTDurationMs()
				imgui.Text(fmt.Sprintf("Last transcription (%dms):", durationMs))
				imgui.TextWrapped(transcription)
			}
			if lastCmd := c.GetLastCommand(); lastCmd != "" {
				imgui.Text("Last command:")
				imgui.TextWrapped(lastCmd)
			}
		}
	}

	if imgui.CollapsingHeaderBoolPtr("Facility Engineering", nil) {
		imgui.Text("For testing new scenarios, files in the overlay directory replace or add to vice's")
		imgui.Text("resource files at the same paths; for example, its scenarios/n90.json replaces vice's.")
		imgui.Text("Note that vice must be restarted to reload these after they are changed.")
		imgui.Separator()

		if changed, err := gui.DrawDirectoryPicker("Overlay directory", "overlay", &config.OverlayDir); err != nil {
			lg.Errorf("Error selecting overlay directory: %v", err)
		} else if changed {
			mirrorOverlayDir(config.OverlayDir, p, lg)
		}

		imgui.Separator()
		imgui.Checkbox("Display simulation logging", &config.DisplaySimLogs)
		if imgui.IsItemHovered() {
			imgui.SetTooltip("Show details about the current sim run in the Messages window")
		}
	}

	imgui.End()
}

// displayMicName returns the name of a microphone without the characters
// that the UI font may lack.
func displayMicName(name string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == ' ' {
			return r
		}
		return -1
	}, name)
}

// describeMicTest returns the result of a microphone test for the user.
func describeMicTest(samples []int16) string {
	if len(samples) < audio.InputSampleRate {
		return "Hold the button and speak for at least a second to test the microphone."
	}
	switch audio.MeasureReception(samples) {
	case audio.ReceivedNothing:
		return "No signal: make sure that the microphone is connected and not muted."
	case audio.ReceivedBackground:
		return "Only background noise: raise the microphone's input level in the system's sound settings."
	default:
		return "Good: the microphone picks up your voice."
	}
}

// uiDrawAudioMeter draws a horizontal audio level meter using the current
// test PTT level data. During recording, levels come from the live stream
// callback. During playback, levels are read from pre-computed data
// advancing in real time.
func uiDrawAudioMeter() {
	ui.testPTTLevelMu.Lock()
	var currentRMS, peakRMS float32
	if ui.testPTTLevelIdx > 0 {
		currentRMS = ui.testPTTLevels[(ui.testPTTLevelIdx-1)%len(ui.testPTTLevels)]
		// Peak: max of last 5 entries (~250ms at 50ms per entry)
		count := min(ui.testPTTLevelIdx, 5)
		for i := range count {
			rms := ui.testPTTLevels[(ui.testPTTLevelIdx-1-i)%len(ui.testPTTLevels)]
			if rms > peakRMS {
				peakRMS = rms
			}
		}
	}
	ui.testPTTLevelMu.Unlock()

	currentNorm := rmsToNormalized(currentRMS)
	peakNorm := rmsToNormalized(peakRMS)

	meterWidth := float32(200)
	meterHeight := float32(14)
	cursor := imgui.CursorScreenPos()
	// Vertically center the meter within the line
	yOffset := (imgui.FrameHeight() - meterHeight) / 2
	cursor.Y += yOffset
	drawList := imgui.WindowDrawList()

	pMax := imgui.Vec2{X: cursor.X + meterWidth, Y: cursor.Y + meterHeight}

	// Background
	drawList.AddRectFilled(cursor, pMax,
		imgui.ColorU32Vec4(imgui.Vec4{0.15, 0.15, 0.15, 1}))

	// The range that speech usually peaks in
	drawList.AddRectFilled(
		imgui.Vec2{X: cursor.X + meterWidth*dbToNormalized(-45), Y: cursor.Y},
		imgui.Vec2{X: cursor.X + meterWidth*dbToNormalized(-15), Y: pMax.Y},
		imgui.ColorU32Vec4(imgui.Vec4{0.35, 0.35, 0.35, 1}))

	// Current level bar (green)
	if currentNorm > 0 {
		drawList.AddRectFilled(cursor,
			imgui.Vec2{X: cursor.X + meterWidth*currentNorm, Y: cursor.Y + meterHeight},
			imgui.ColorU32Vec4(imgui.Vec4{0.2, 0.8, 0.2, 1}))
	}

	// Peak marker (yellow vertical line)
	if peakNorm > 0 {
		peakX := cursor.X + meterWidth*peakNorm
		drawList.AddLineV(
			imgui.Vec2{X: peakX, Y: cursor.Y},
			imgui.Vec2{X: peakX, Y: cursor.Y + meterHeight},
			imgui.ColorU32Vec4(imgui.Vec4{1, 1, 0, 1}), 2)
	}

	// Border
	drawList.AddRect(cursor, pMax,
		imgui.ColorU32Vec4(imgui.Vec4{0.4, 0.4, 0.4, 1}))

	imgui.Dummy(imgui.Vec2{X: meterWidth, Y: meterHeight})
}

// rmsToNormalized converts an RMS amplitude (0-1 range) to its position on
// the audio meter.
func rmsToNormalized(rms float32) float32 {
	if rms < 1e-6 {
		return 0
	}
	return dbToNormalized(20 * float32(gomath.Log10(float64(rms))))
}

// dbToNormalized maps the range of levels that the audio meter shows,
// -80dB..0dB, to 0..1.
func dbToNormalized(db float32) float32 {
	return math.Clamp((db+80)/80, 0, 1)
}

// resample16kTo44k resamples int16 PCM audio from 16kHz to 44.1kHz using
// linear interpolation.
func resample16kTo44k(input []int16) []int16 {
	ratio := float64(audio.SampleRate) / float64(audio.InputSampleRate)
	outputLen := int(float64(len(input)) * ratio)
	output := make([]int16, outputLen)
	for i := range output {
		srcPos := float64(i) / ratio
		idx := int(srcPos)
		frac := srcPos - float64(idx)
		if idx+1 < len(input) {
			output[i] = int16(float64(input[idx])*(1-frac) + float64(input[idx+1])*frac)
		} else if idx < len(input) {
			output[i] = input[idx]
		}
	}
	return output
}
