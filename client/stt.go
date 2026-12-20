// client/stt.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/parakeet"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
	"golang.org/x/sys/cpu"
)

// Thread-safe access to STT fields
func (c *ControlClient) SetLastTranscription(s string) {
	c.mu.Lock()
	c.LastTranscription = s
	c.mu.Unlock()
}

func (c *ControlClient) GetLastTranscription() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.LastTranscription
}

func (c *ControlClient) SetLastCommand(s string) {
	c.mu.Lock()
	c.LastCommand = s
	c.mu.Unlock()
}

func (c *ControlClient) GetLastCommand() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.LastCommand
}

func (c *ControlClient) GetLastSTTDurationMs() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.LastSTTDurationMs
}

///////////////////////////////////////////////////////////////////////////
// Speech recognition model

// sttModelFile is the speech recognition model in resources/models: a q8_0
// ggml conversion of twangodev/rasr-parakeet-v1, a fine-tune of NVIDIA's
// Parakeet TDT 0.6B v3 for air traffic control speech.
const sttModelFile = "ggml-rasr-parakeet-v1-q8_0.bin"

var (
	sttModel     *parakeet.Model // set before sttModelDone closes, if the load succeeds
	sttModelErr  error           // set before sttModelDone closes
	sttModelDone = make(chan struct{})
	sttModelOnce sync.Once
)

// ErrCPUNotSupported is returned when the CPU doesn't support the required
// instruction sets for speech-to-text. The shipped binary is built with
// AVX2/FMA/F16C/BMI2 enabled (Haswell-era and later).
var ErrCPUNotSupported = errors.New("CPU does not support required instructions for speech-to-text")

// ErrWindowsARM is returned when running on Windows ARM hardware via x86
// emulation. The speech recognition library uses AVX/AVX2 instructions that cannot
// be emulated on ARM.
var ErrWindowsARM = errors.New("Windows on ARM is not supported for speech-to-text")

// checkCPUSupport verifies that the CPU supports the instruction sets
// required by the speech recognition library.
func checkCPUSupport() error {
	// Detect x86 binaries running on Windows ARM via emulation. The
	// speech recognition library uses AVX/AVX2 SIMD instructions that Windows'
	// x86-on-ARM emulation cannot handle, causing crashes.
	if isWindowsARM() {
		return ErrWindowsARM
	}

	// Only x86/amd64 needs an instruction-set check; ARM uses NEON which is always available.
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "386" {
		return nil
	}

	// Use golang.org/x/sys/cpu for reliable cross-platform feature detection.
	// F16C isn't exposed by x/sys/cpu, but every x86 CPU with AVX2+FMA+BMI2
	// also has F16C (Haswell and later), so this set is sufficient to exclude
	// pre-Haswell CPUs that would trap on the ggml CPU backend.
	if cpu.X86.HasAVX && cpu.X86.HasAVX2 && cpu.X86.HasFMA && cpu.X86.HasBMI2 {
		return nil
	}

	return ErrCPUNotSupported
}

// installSTTLogForwarder routes whisper.cpp library log messages
// through lg so they end up in vice.slog. The library logs from worker
// threads; the callback is safe to call concurrently.
func installSTTLogForwarder(lg *log.Logger) {
	sttLogForwarderOnce.Do(func() {
		parakeet.SetLogCallback(func(level int, text string) {
			text = strings.TrimRight(text, "\n")
			if text == "" {
				return
			}
			switch level {
			case parakeet.LogLevelError:
				lg.Errorf("whisper.cpp: %s", text)
			case parakeet.LogLevelWarn:
				lg.Warnf("whisper.cpp: %s", text)
			case parakeet.LogLevelInfo, parakeet.LogLevelCont:
				lg.Infof("whisper.cpp: %s", text)
			default:
				lg.Debugf("whisper.cpp: %s", text)
			}
		})
	})
}

var sttLogForwarderOnce sync.Once

// PreloadSTTModel loads the speech recognition model in the background so
// that it is ready when the user first presses PTT. If the model fails to
// load or run on the GPU, it disables the GPU, calls gpuFailed so that the
// caller can keep later runs off the GPU, and loads it on the CPU.
//
// uploadDone, when non-nil, must be closed before the model is loaded: a
// recurring crash in the library would otherwise kill the next run before
// the prior run's crash report is uploaded.
func PreloadSTTModel(lg *log.Logger, uploadDone <-chan struct{}, gpuFailed func()) {
	sttModelOnce.Do(func() {
		// Route the library's logs into vice.slog so that, if the C++ load
		// throws or fails, the breadcrumbs leading up to it are preserved.
		installSTTLogForwarder(lg)

		go func() {
			defer close(sttModelDone)
			defer lg.CatchAndReportCrash()

			if uploadDone != nil {
				<-uploadDone
			}
			if err := checkCPUSupport(); err != nil {
				sttModelErr = err
				lg.Warnf("Speech-to-text unavailable: %v", err)
				return
			}

			sttModel, sttModelErr = loadSTTModel(lg)
			if sttModelErr != nil && parakeet.GPUEnabled() {
				// A failed GPU init can leave the Vulkan backend
				// half-initialized, so the GPU is not tried again.
				lg.Warnf("Speech recognition failed on the GPU (%v); using the CPU", sttModelErr)
				parakeet.DisableGPU()
				gpuFailed()
				sttModel, sttModelErr = loadSTTModel(lg)
			}
			if sttModelErr != nil {
				lg.Errorf("Speech-to-text unavailable: %v", sttModelErr)
			}
		}()
	})
}

// loadSTTModel loads the speech recognition model and runs it once: some
// GPUs fail only when the model first runs on them.
func loadSTTModel(lg *log.Logger) (*parakeet.Model, error) {
	path := "models/" + sttModelFile
	if !util.ResourceExists(path) {
		return nil, fmt.Errorf("speech recognition model %q not found", sttModelFile)
	}
	m, err := parakeet.LoadModel(util.GetResourcePath(path))
	if err != nil {
		return nil, err
	}
	start := time.Now()
	if _, err := m.Transcribe(make([]float32, audio.InputSampleRate)); err != nil {
		if cerr := m.Close(); cerr != nil {
			lg.Warnf("Speech recognition: failed to free %s: %v", sttModelFile, cerr)
		}
		return nil, fmt.Errorf("warm up %s: %w", sttModelFile, err)
	}
	lg.Infof("Speech recognition model %s loaded on %s; a second of silence took %s", sttModelFile,
		parakeet.ProcessorDescription(), time.Since(start))
	return m, nil
}

// STTModelError waits for the speech recognition model to finish loading
// and returns the error that kept it from loading, if any.
func STTModelError() error {
	<-sttModelDone
	return sttModelErr
}

// IsSTTModelLoading reports whether the speech recognition model is still
// loading. It does not block.
func IsSTTModelLoading() bool {
	select {
	case <-sttModelDone:
		return false
	default:
		return true
	}
}

// IsSTTAvailable returns true if speech-to-text is available or still
// loading. It returns false only once the load has failed (e.g., on an
// unsupported CPU). It does not block, so it is safe to call from the UI.
func IsSTTAvailable() bool {
	return IsSTTModelLoading() || sttModelErr == nil
}

// postSTTEvent posts an STTCommandEvent to the event stream.
func (c *ControlClient) postSTTEvent(transcript, command, timings string) {
	c.PostEvent(sim.Event{
		Type:          sim.STTCommandEvent,
		STTTranscript: transcript,
		STTCommand:    command,
		STTTimings:    timings,
	})
}

// GetAndClearPTTReleaseTime returns the PTT release time and clears it.
// Returns zero time if no PTT release is pending.
func (c *ControlClient) GetAndClearPTTReleaseTime() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.pttReleaseTime
	c.pttReleaseTime = time.Time{}
	return t
}

// streamingSTT collects the audio of a transmission while PTT is held.
type streamingSTT struct {
	mu      sync.Mutex
	samples []float32 // 16 kHz mono
	// released is how many samples had arrived when PTT was released, or 0
	// if it was not.
	released int
}

// StartStreamingSTT begins a transcription session.
// Audio samples can be fed via FeedAudioToStreaming.
// Call StopStreamingSTT to end the session and process the result.
func (c *ControlClient) StartStreamingSTT(lg *log.Logger) error {
	if err := STTModelError(); err != nil {
		return fmt.Errorf("speech recognition model load: %w", err)
	}

	c.mu.Lock()
	c.streamingSTT = &streamingSTT{}
	// Hold speech playback during recording/processing
	c.sttActive = true
	c.transmissions.Hold()
	c.mu.Unlock()

	lg.Info("SPEECH: STT started, sttActive=true")

	return nil
}

// MarkPTTRelease records that PTT was released at this point in the
// transmission being recorded, which continues until StopStreamingSTT. If
// PTT is pressed and released again before then, the last release counts.
func (c *ControlClient) MarkPTTRelease() {
	c.mu.Lock()
	sttSession := c.streamingSTT
	c.mu.Unlock()

	if sttSession != nil {
		sttSession.mu.Lock()
		sttSession.released = len(sttSession.samples)
		sttSession.mu.Unlock()
	}
}

// StopStreamingSTT ends the streaming session and processes the final result.
// The session is captured synchronously to avoid races, then processing
// continues asynchronously to avoid blocking the UI.
func (c *ControlClient) StopStreamingSTT(lg *log.Logger) {
	// Synchronously capture and clear the session to avoid race if user
	// quickly presses PTT again
	c.mu.Lock()
	sttSession := c.streamingSTT
	c.streamingSTT = nil
	c.sttActive = false
	// Keep hold active during async processing; Unhold() is called when done
	c.mu.Unlock()

	lg.Info("SPEECH: streaming STT stopped, sttActive=false")

	if sttSession == nil {
		return
	}

	// Capture start time before spawning goroutine so we measure from PTT release
	pttReleaseTime := time.Now()
	c.mu.Lock()
	c.pttReleaseTime = pttReleaseTime
	c.mu.Unlock()

	// Process the rest asynchronously to avoid blocking the UI
	go func() {
		defer lg.CatchAndReportCrash()

		sttSession.mu.Lock()
		samples, released := sttSession.samples, sttSession.released
		sttSession.mu.Unlock()
		audioDuration := time.Duration(len(samples)) * time.Second / audio.InputSampleRate

		// Build aircraft context before decoding
		aircraftCtx := c.sttTranscriber.BuildAircraftContext(&c.State.UserState, c.State.UserTCW)
		if heard := string(c.transmissions.LastTransmissionCallsign()); heard != "" {
			for name, ac := range aircraftCtx {
				if ac.Callsign == heard {
					ac.LastHeard = true
					aircraftCtx[name] = ac
				}
			}
		}

		// Get controller radio name for position identification detection
		controllerRadioName := ""
		primaryPos := c.State.UserState.PrimaryPositionForTCW(c.State.UserTCW)
		if ctrl, ok := c.State.UserState.Controllers[primaryPos]; ok && ctrl != nil {
			controllerRadioName = ctrl.RadioName
		}

		// If the user allows reports, every transmission is reported,
		// including those in which the recognizer heard nothing. The
		// deferred call sends the report with the command that vice decoded.
		report := &server.STTLogArgs{
			AudioDuration:       audioDuration,
			PTTRelease:          time.Duration(released) * time.Second / audio.InputSampleRate,
			Processor:           parakeet.ProcessorDescription(),
			Model:               sttModelFile,
			ControllerRadioName: controllerRadioName,
			Facility:            c.State.Facility,
			ScenarioName:        c.State.ScenarioName,
			AircraftContext:     aircraftCtx,
		}
		defer c.reportSTT(report, samples)

		firstText, err := sttModel.Transcribe(samples)
		report.Transcript = firstText
		if err != nil {
			lg.Warnf("Transcription failed in %v: %v", time.Since(pttReleaseTime), err)
			c.transmissions.Unhold()
			c.postSTTEvent("", "", "")
			return
		}
		lg.Infof("Transcription completed in %v: %q", time.Since(pttReleaseTime), firstText)

		stt.StartCapture()
		rd, err := c.sttTranscriber.DecodeWithRetry(aircraftCtx, firstText, controllerRadioName, func() (string, error) {
			text, err := sttModel.TranscribePadded(samples)
			report.RetryTranscript = &text
			return text, err
		})
		report.STTDebugLogs = stt.StopCapture()
		finalText, decoded := rd.Transcript, rd.Decoded

		c.mu.Lock()
		c.LastSTTDurationMs = time.Since(pttReleaseTime).Milliseconds()
		c.LastTranscription = finalText
		c.mu.Unlock()

		totalDuration := time.Since(pttReleaseTime)
		report.STTDuration = totalDuration
		timingStr := fmt.Sprintf("%.0fms", float64(totalDuration.Microseconds())/1000)

		if err != nil {
			lg.Infof("STT error: %v", err)
			report.Commands = "Error: " + err.Error()
			c.transmissions.Unhold()
			c.postSTTEvent(finalText, "Error: "+err.Error(), timingStr)
			return
		}

		var callsign, command string
		if decoded == "" {
			lg.Infof("STT: no command decoded from %q", finalText)
			c.transmissions.Unhold()
			if audioDuration >= 2*time.Second {
				c.transmissions.HoldForRetransmit()
			}
			c.postSTTEvent(finalText, decoded, timingStr)
		} else {
			report.Callsign, report.Commands, _ = strings.Cut(decoded, " ")
			lg.Infof("STT command: %s", decoded)

			// The pilot of the last message is the one who may ask for it
			// again.
			messages := stt.SplitMessages(decoded)
			callsign, command, _ = strings.Cut(messages[len(messages)-1], " ")

			c.SetLastCommand(decoded)
			c.postSTTEvent(finalText, decoded, timingStr)

			// Track AGAIN responses for fallback callsign
			if command == "AGAIN" {
				c.mu.Lock()
				c.lastAgainCallsign = av.ADSBCallsign(callsign)
				c.mu.Unlock()
				lg.Infof("STT: set lastAgainCallsign=%s", callsign)
			} else {
				// Clear the last AGAIN callsign on successful command
				c.mu.Lock()
				if c.lastAgainCallsign != "" {
					lg.Infof("STT: clearing lastAgainCallsign (was %s)", c.lastAgainCallsign)
					c.lastAgainCallsign = ""
				}
				c.mu.Unlock()
			}

			// Execute the commands via RPC. RunAircraftCommands synthesizes
			// the readback that the server returns. The messages of a
			// transmission to more than one aircraft run one after another,
			// in the order that the controller said them, so that the last is
			// the one that a later correction revises.
			var runFrom func(i int)
			runFrom = func(i int) {
				if i == len(messages) {
					c.transmissions.Unhold()
					return
				}
				cs, commands, _ := strings.Cut(messages[i], " ")
				c.RunAircraftCommands(AircraftCommandRequest{
					Callsign:      av.ADSBCallsign(cs),
					Commands:      commands,
					STTDuration:   totalDuration,
					AudioDuration: audioDuration,
					STTTranscript: finalText,
				}, func(err error, remainingInput string) {
					if err != nil {
						lg.Infof("STT command result: %v", err)
					}
					runFrom(i + 1)
				})
			}
			runFrom(0)
		}
	}()
}

// FeedAudioToStreaming adds audio samples to the transmission being recorded.
func (c *ControlClient) FeedAudioToStreaming(samples []int16) {
	c.mu.Lock()
	sttSession := c.streamingSTT
	c.mu.Unlock()

	if sttSession != nil {
		sttSession.mu.Lock()
		for _, v := range samples {
			sttSession.samples = append(sttSession.samples, float32(v)/32768)
		}
		sttSession.mu.Unlock()
	}
}
