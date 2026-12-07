// client/transmissions.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import (
	"errors"
	"sync"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/speech/tts"
	"github.com/mmp/vice/util"
)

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

// takePilotCall takes a pilot call the client is ready to play from the
// server, which hands it over only if it is still the one the controller is
// to hear next, and plays it if so. The call's text comes back to the
// messages pane with the reply.
func (c *ControlClient) takePilotCall(p audio.Engine, pc *pilotCall) {
	var result server.TakePilotTransmissionResult
	call := makeStateUpdateRPCCall(c.client.Go(server.TakePilotTransmissionRPC, &server.TakePilotTransmissionArgs{
		ControllerToken: c.controllerToken,
		Transmission:    pc.transmission,
	}, &result, nil), &result.SimStateUpdate,
		func(err error) {
			c.transmissions.PilotCallTaken(p, pc, err == nil && result.Taken)
		})
	// makeStateUpdateRPCCall doesn't call back if the call itself fails,
	// but the pilot call still has to be let go of.
	stateUpdated := call.Callback
	call.Callback = func(c *ControlClient, err error) {
		if err != nil {
			c.transmissions.PilotCallTaken(p, pc, false)
		}
		stateUpdated(c, err)
	}
	c.addCall(call)
}

///////////////////////////////////////////////////////////////////////////
// Local TTS synthesis helpers

// synthesizeAndEnqueueReadback synthesizes text and enqueues it as a readback.
// Called from a goroutine. On failure, Unhold() is called because RunAircraftCommands
// calls Hold() before issuing the command to prevent contacts while waiting for the readback.
func (c *ControlClient) synthesizeAndEnqueueReadback(callsign av.ADSBCallsign, text, voice string) {
	radioSeed := uint32(util.HashString64(string(callsign)))
	if pcm, err := tts.SynthesizeReadbackTTS(text, voice, radioSeed); err != nil {
		c.lg.Errorf("TTS synthesis error for %s: %v", callsign, err)
		c.transmissions.Unhold()
	} else if pcm == nil {
		// TTS not available, silently unhold
		c.transmissions.Unhold()
	} else {
		durationMs := int64(len(pcm)) * 1000 / audio.SampleRate
		c.lg.Infof("SPEECH queued readback: %s (%dms audio) %q", callsign, durationMs, text)
		c.transmissions.EnqueueReadbackPCM(callsign, pcm)
	}
}

// enqueueReadback speaks the pilot's readback of a command that was sent with
// TTS enabled, and so with transmissions held; if the server returned none,
// it releases the hold.
func (c *ControlClient) enqueueReadback(callsign av.ADSBCallsign, text, voice string) {
	if text != "" {
		go c.synthesizeAndEnqueueReadback(callsign, text, voice)
	} else {
		c.transmissions.Unhold()
	}
}

// synthesizePilotCall synthesizes the speech for a pilot call off the main
// thread. If synthesis fails, the call is only shown.
func (c *ControlClient) synthesizePilotCall(pc *pilotCall) {
	go func() {
		defer c.lg.CatchAndReportCrash()

		pt := pc.transmission
		radioSeed := uint32(util.HashString64(string(pt.ADSBCallsign)))
		pcm, err := tts.SynthesizeContactTTS(pt.Spoken, pt.Voice, radioSeed)
		if err != nil {
			c.lg.Errorf("TTS synthesis error for %s: %v", pt.ADSBCallsign, err)
		} else if pcm != nil {
			durationMs := int64(len(pcm)) * 1000 / audio.SampleRate
			c.lg.Infof("SPEECH synthesized pilot call: %s (%dms audio) %q", pt.ADSBCallsign, durationMs, pt.Spoken)
		}
		c.transmissions.PilotCallSynthesized(pc, pcm)
	}()
}
