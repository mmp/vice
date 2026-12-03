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

///////////////////////////////////////////////////////////////////////////
// TransmissionManager

// TransmissionManager manages playback of radio transmissions. It centralizes
// the logic for playing them in the correct order and for the pauses between
// them.
//
// Readbacks are queued as pilots answer the controller, and they play first.
// A pilot who calls the controller is heard only when the radio is quiet, one
// at a time: shortly before it is, the client synthesizes the pilot
// transmission the server last published, and once it is, the client takes
// the call from the server, which hands it over only if it is still the one
// to hear next, and plays it. Anything that uses the radio in the meantime
// makes the call stale, so it is dropped and the client starts over from
// what the server publishes next. Synthesis is expensive and can't be
// stopped once started, so only one runs at a time.
type TransmissionManager struct {
	mu           sync.Mutex
	queue        []queuedTransmission // readbacks waiting to play
	playing      bool
	holdCount    int       // explicit holds (e.g., during STT recording/processing)
	holdUntil    time.Time // time-based hold for post-transmission pauses
	lastCallsign av.ADSBCallsign
	lg           *log.Logger

	// composingUntil is how long the controller is taken to be entering an
	// instruction, during which no pilot call is prepared: each keystroke
	// would make it stale. Keystrokes extend it, so it ends on its own if
	// they stop.
	composingUntil time.Time

	// radioUses counts the times something has used the radio: the
	// controller keying up or sending a command, a readback arriving, a
	// transmission starting to play.
	radioUses uint64
	pilotCall *pilotCall
	// synthesizing is the pilot call whose speech is being synthesized, if
	// any; it may have been dropped since.
	synthesizing *pilotCall
}

// queuedTransmission holds a readback ready for playback with pre-decoded PCM audio.
type queuedTransmission struct {
	Callsign av.ADSBCallsign
	PCM      []int16
}

// pilotCall is a pilot transmission the client is getting ready to play.
type pilotCall struct {
	transmission sim.PilotTransmission
	radioUses    uint64 // TransmissionManager.radioUses when its synthesis started
	stage        pilotCallStage
	pcm          []int16 // nil if it is shown without being spoken
}

// pilotCallStage is how far along a pilot call is toward being played.
type pilotCallStage int

const (
	pilotCallSynthesizing pilotCallStage = iota
	pilotCallSynthesized
	pilotCallTaking // the server has been asked for it
)

// pilotCallStep is what the client has to do next for a pilot call.
type pilotCallStep int

const (
	pilotCallWait       pilotCallStep = iota
	pilotCallSynthesize               // synthesize its speech and pass it to PilotCallSynthesized
	pilotCallTake                     // take it from the server; pass the answer to PilotCallTaken
)

const (
	// pauseAfterPilotCall gives the controller time to respond.
	pauseAfterPilotCall = 8 * time.Second
	// pauseAfterReadback is a brief pause before the next pilot calls.
	pauseAfterReadback = 3 * time.Second
	// pilotCallLeadTime is how long before a pause ends the next pilot call
	// is synthesized, so that it is ready to play when the pause does.
	// Synthesis takes about a second, and the call reports the aircraft's
	// state as of when it starts.
	pilotCallLeadTime = 2 * time.Second
)

// NewTransmissionManager creates a new TransmissionManager.
func NewTransmissionManager(lg *log.Logger) *TransmissionManager {
	return &TransmissionManager{
		lg: lg,
	}
}

// EnqueueReadbackPCM adds a readback with pre-decoded PCM to the front of the queue (high priority).
func (tm *TransmissionManager) EnqueueReadbackPCM(callsign av.ADSBCallsign, pcm []int16) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	// Readback arrived - release the hold that was set when command was sent
	if tm.holdCount > 0 {
		tm.holdCount--
	}

	// Clear any post-transmission hold timer. After a pilot call plays, a
	// pause gives the controller time to respond; once the controller has
	// responded and we have a readback, that pause is moot.
	tm.holdUntil = time.Time{}
	tm.radioUses++

	if len(pcm) == 0 {
		tm.lg.Warnf("Skipping readback for %s due to empty PCM", callsign)
		return
	}

	// Insert at front - readbacks have priority
	tm.queue = append([]queuedTransmission{{Callsign: callsign, PCM: pcm}}, tm.queue...)
}

// Update plays queued readbacks, called each frame.
func (tm *TransmissionManager) Update(p audio.Engine, paused, sttActive bool) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	// Don't play speech while paused or during STT recording, while held, or
	// during a post-transmission pause.
	if paused || sttActive || tm.holdCount > 0 || time.Now().Before(tm.holdUntil) {
		return
	}
	if tm.playing || len(tm.queue) == 0 {
		return
	}

	qt := tm.queue[0]
	tm.queue = tm.queue[1:]

	if err := tm.startPlayback(p, qt.Callsign, qt.PCM, pauseAfterReadback); errors.Is(err, audio.ErrCurrentlyPlayingSpeech) {
		// Audio engine is busy. Put it back at the front so we'll retry on
		// the next Update.
		tm.queue = append([]queuedTransmission{qt}, tm.queue...)
		tm.lg.Warnf("SPEECH playback refused for %s: %v (requeued)", qt.Callsign, err)
	} else if err != nil {
		tm.lg.Warnf("SPEECH playback failed for %s: %v (dropped)", qt.Callsign, err)
	}
}

// startPlayback starts playing pcm, followed by the given pause. The caller
// holds tm.mu.
func (tm *TransmissionManager) startPlayback(p audio.Engine, callsign av.ADSBCallsign, pcm []int16,
	pause time.Duration) error {
	// Compute audio duration: PCM is 44.1kHz mono int16.
	durationMs := int64(len(pcm)) * 1000 / audio.SampleRate
	startTime := time.Now()

	finishedCallback := func() {
		tm.mu.Lock()
		defer tm.mu.Unlock()

		tm.lg.Infof("SPEECH playback finished: %s (played %dms)", callsign, time.Since(startTime).Milliseconds())

		tm.playing = false
		tm.lastCallsign = callsign
		tm.holdUntil = time.Now().Add(pause)
	}

	if err := p.TryEnqueueSpeechPCM(pcm, finishedCallback); err != nil {
		return err
	}
	tm.playing = true
	tm.radioUses++
	tm.lg.Infof("SPEECH playback started: %s (%dms audio, %d queued behind)", callsign, durationMs, len(tm.queue))
	return nil
}

// AdvancePilotCall moves along the pilot call the client is getting ready to
// play, given next, the pilot transmission the server last published, and
// returns what the caller has to do for it next. Without speak, pilot calls
// are shown without being spoken.
func (tm *TransmissionManager) AdvancePilotCall(next *sim.PilotTransmission, paused, sttActive,
	speak bool) (pilotCallStep, *pilotCall) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	// Once the server has been asked for a call, its answer settles it.
	pc := tm.pilotCall
	if pc != nil && pc.stage != pilotCallTaking &&
		(pc.radioUses != tm.radioUses || next == nil || next.ContactID != pc.transmission.ContactID) {
		tm.lg.Infof("SPEECH dropped stale pilot call: %s", pc.transmission.ADSBCallsign)
		tm.pilotCall, pc = nil, nil
	}

	if paused || sttActive || tm.playing || tm.holdCount > 0 || len(tm.queue) > 0 ||
		time.Now().Before(tm.composingUntil) {
		return pilotCallWait, nil
	}

	if pc == nil {
		if next == nil || time.Until(tm.holdUntil) > pilotCallLeadTime {
			return pilotCallWait, nil
		}
		// A synthesis still running for a call that was dropped has to
		// finish first; starting another would only queue behind it, and
		// the words are fresher for the wait.
		if speak && tm.synthesizing != nil {
			return pilotCallWait, nil
		}
		pc = &pilotCall{transmission: *next, radioUses: tm.radioUses}
		tm.pilotCall = pc
		if speak {
			tm.synthesizing = pc
			return pilotCallSynthesize, pc
		}
		pc.stage = pilotCallSynthesized
	}

	if pc.stage == pilotCallSynthesized && !time.Now().Before(tm.holdUntil) {
		pc.stage = pilotCallTaking
		return pilotCallTake, pc
	}
	return pilotCallWait, nil
}

// PilotCallSynthesized records the speech synthesized for pc, or nil if it
// is to be shown without being spoken.
func (tm *TransmissionManager) PilotCallSynthesized(pc *pilotCall, pcm []int16) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if tm.synthesizing == pc {
		tm.synthesizing = nil
	}
	if tm.pilotCall == pc && pc.stage == pilotCallSynthesizing {
		pc.pcm, pc.stage = pcm, pilotCallSynthesized
	}
}

// PilotCallTaken records whether the server handed over pc for the client
// to play, and plays it if so. The server has posted its text by then, so
// it plays even if the controller has keyed up in the meantime, just as a
// pilot who has started talking would.
func (tm *TransmissionManager) PilotCallTaken(p audio.Engine, pc *pilotCall, taken bool) {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if tm.pilotCall != pc {
		return
	}
	tm.pilotCall = nil
	callsign := pc.transmission.ADSBCallsign
	if !taken {
		tm.lg.Infof("SPEECH pilot call no longer next: %s", callsign)
		return
	}

	if pc.pcm != nil {
		err := tm.startPlayback(p, callsign, pc.pcm, pauseAfterPilotCall)
		if err == nil {
			return
		}
		tm.lg.Warnf("SPEECH playback failed for %s: %v (shown only)", callsign, err)
	}
	tm.lastCallsign = callsign
	tm.holdUntil = time.Now().Add(pauseAfterPilotCall)
	tm.radioUses++
}

// HoldAfterTransmission sets a hold period, used when the user initiates
// their own transmission and we should pause pilot transmissions briefly.
func (tm *TransmissionManager) HoldAfterTransmission() {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	tm.holdUntil = time.Now().Add(2 * time.Second)
	tm.composingUntil = tm.holdUntil
	tm.radioUses++
}

// HoldForRetransmit defers check-ins for 3 seconds after a silent STT
// failure (empty transcript or no command decoded), giving the controller
// a chance to retransmit before another aircraft checks in.
func (tm *TransmissionManager) HoldForRetransmit() {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	tm.holdUntil = time.Now().Add(3 * time.Second)
	tm.radioUses++
}

// Hold increments the hold counter, preventing playback until Unhold is called.
// Used during STT recording/processing to prevent speech playback.
func (tm *TransmissionManager) Hold() {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	tm.holdCount++
	tm.radioUses++
}

// Unhold decrements the hold counter. Playback resumes when count reaches zero.
func (tm *TransmissionManager) Unhold() {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if tm.holdCount > 0 {
		tm.holdCount--
	}
}

// LastTransmissionCallsign returns the callsign of the last played transmission.
func (tm *TransmissionManager) LastTransmissionCallsign() av.ADSBCallsign {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	return tm.lastCallsign
}

// IsPlaying returns true if a transmission is currently playing.
func (tm *TransmissionManager) IsPlaying() bool {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	return tm.playing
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
			// Parse callsign and command from decoded result
			callsign, command, _ = strings.Cut(decoded, " ")
			report.Callsign, report.Commands = callsign, command
			lg.Infof("STT command: %s %s", callsign, command)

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

			// Execute the command via RPC (TTS readback will arrive via WebSocket)
			c.RunAircraftCommands(AircraftCommandRequest{
				Callsign:      av.ADSBCallsign(callsign),
				Commands:      command,
				STTDuration:   totalDuration,
				AudioDuration: audioDuration,
				STTTranscript: finalText,
			}, func(err error, remainingInput string) {
				c.transmissions.Unhold()
				if err != nil {
					lg.Infof("STT command result: %v", err)
				}
			})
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
