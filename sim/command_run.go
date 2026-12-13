// sim/command_run.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

type ControlCommandsResult struct {
	RemainingInput     string
	Error              error
	ReadbackSpokenText string          // Spoken text for TTS synthesis (if readback was generated)
	ReadbackCallsign   av.ADSBCallsign // Aircraft callsign for the readback
}

// RunAircraftControlCommands executes a space-separated string of control commands for an aircraft
// on behalf of the controller at tcw, recording the correction history that lets a follow-up
// "correction" revise or undo the transmission.
// Returns the remaining unparsed input and any error that occurred.
func (s *Sim) RunAircraftControlCommands(tcw TCW, callsign av.ADSBCallsign, commandStr string,
	audioDuration, sttDuration time.Duration, transcript string) ControlCommandsResult {
	res := s.RunControlCommands(tcw, callsign, commandStr, audioDuration, sttDuration, transcript, true)
	s.publish()
	return res
}

// RunScriptedControlCommands executes scenario-scripted commands. They are not controller
// transmissions, so they leave the correction history of whoever is at tcw alone.
func (s *Sim) RunScriptedControlCommands(tcw TCW, callsign av.ADSBCallsign, commandStr string) ControlCommandsResult {
	res := s.RunControlCommands(tcw, callsign, commandStr, 0, 0, "", false)
	s.publish()
	return res
}

// RunControlCommands is the core command execution logic shared by the dispatcher and automated
// test code. All intents from commands are collected and rendered together as a single
// transmission. For voice commands, audioDuration is the length of the transmission,
// sttDuration is the time from PTT release until it was decoded, and transcript is what the
// speech recognizer heard; they are zero and empty for typed or non-voice commands. Pilot
// reaction delays are measured from when the pilot heard each instruction: the callsign and
// each command are taken to use an equal share of the audio, so the time from hearing a
// command until it is executed is sttDuration plus a share for each command that follows it.
// It does not publish; callers should generally go through RunAircraftControlCommands or
// RunScriptedControlCommands, which do.
func (s *Sim) RunControlCommands(tcw TCW, callsign av.ADSBCallsign, commandStr string,
	audioDuration, sttDuration time.Duration, transcript string, recordHistory bool) ControlCommandsResult {
	commands := strings.Fields(commandStr)

	// A leading correction marker was spoken too, so it takes a share.
	audioShare := audioDuration / time.Duration(1+len(commands))

	// Parse addressing form suffix from callsign: /T indicates type+trailing3 addressing
	// (e.g., "skyhawk 3 alpha bravo" instead of "november 1 2 3 alpha bravo")
	addressingForm := AddressingFormFull
	if cs, ok := strings.CutSuffix(string(callsign), "/T"); ok {
		addressingForm = AddressingFormTypeTrailing3
		callsign = av.ADSBCallsign(cs)
	}

	marker := ""
	if len(commands) > 0 && (commands[0] == correctionCommand || commands[0] == rollbackCommand) {
		marker, commands = commands[0], commands[1:]
	}
	// Instructions to carry out immediately, as in an alert.
	var urgency time.Duration
	if len(commands) > 0 && commands[0] == immediateCommand {
		urgency, commands = immediateDelayReduction, commands[1:]
	}

	// Update aircraft's last addressing form for readback rendering
	if ac, ok := s.Aircraft[callsign]; ok {
		ac.LastAddressingForm = addressingForm
	}
	// "Correction" retracts the previous transmission only when it re-addresses a
	// different aircraft. Naming the same one amends what the controller said to it,
	// leaving the instructions the pilot got right in place.
	last := s.lastSTTCommands[tcw]
	if marker == rollbackCommand || (marker == correctionCommand && last != nil && last.Callsign != callsign) {
		// A failed undo must not swallow the instruction that follows it.
		if err := s.rollbackLastCommand(tcw); err != nil {
			s.lg.Warnf("%s: could not undo the previous transmission: %v", callsign, err)
		}
	}

	if marker != "" && len(commands) == 0 {
		return ControlCommandsResult{}
	}

	// Handle special STT commands that need direct TTS synthesis
	// These short-circuit normal command processing
	if len(commands) == 1 {
		switch commands[0] {
		case "AGAIN":
			cs, spokenText, err := s.SayAgain(tcw, callsign)
			return ControlCommandsResult{
				Error:              err,
				ReadbackSpokenText: spokenText,
				ReadbackCallsign:   cs,
			}
		case "NOTCLEARED":
			cs, spokenText, err := s.SayNotCleared(tcw, callsign)
			return ControlCommandsResult{
				Error:              err,
				ReadbackSpokenText: spokenText,
				ReadbackCallsign:   cs,
			}
		case "UP":
			cs, spokenText, err := s.AnswerRadioCheck(tcw, callsign)
			return ControlCommandsResult{
				Error:              err,
				ReadbackSpokenText: spokenText,
				ReadbackCallsign:   cs,
			}
		}
	}

	// Take a snapshot before executing commands, so that a following "correction"
	// can undo them.
	if recordHistory {
		if ac, ok := s.Aircraft[callsign]; ok && s.TCWCanCommandAircraft(tcw, ac) {
			s.lastSTTCommands[tcw] = &lastSTTCommand{
				Callsign:               callsign,
				NavSnapshot:            ac.Nav.TakeSnapshot(),
				ReportedATIS:           ac.ReportedATIS,
				ConditionalContact:     ac.ConditionalContact,
				WentAround:             ac.WentAround,
				Released:               ac.Released,
				ReleaseTime:            ac.ReleaseTime,
				EarliestDeparture:      ac.EarliestDeparture,
				ReleaseVoidTime:        ac.ReleaseVoidTime,
				SentToAirportFrequency: ac.SentToAirportFrequency,
				IFRCancellationTCP:     ac.IFRCancellationTCP,
				NextReleaseCall:        ac.NextReleaseCall,
				CancelIFRPending:       s.hasPendingContact(callsign, PendingTransmissionCancelIFR),
				LeavingFrequency:       s.pendingFrequencyExit(callsign),
				Transmissions:          len(ac.ControlTransmissions),
			}
		}
	}

	// The readback and the record of the transmission keep the spoken
	// order, whatever order the commands run in.
	intents := make([]speech.CommandIntent, len(commands))
	ran := make([]bool, len(commands))
	var cmdErr error
	var remaining string
	refused := false

	order, clearance := s.executionOrder(commands)
	for k, i := range order {
		command := commands[i]
		// A pilot who refused part of the transmission stays on frequency so
		// that the controller can amend it.
		if refused && s.changesFrequency(command) {
			continue
		}

		run := s.runOneControlCommand
		if clearance && isAltitudeAssignment(command) {
			run = s.runAltitudeBeforeClearance
		}
		delayReduction := urgency + sttDuration + time.Duration(len(commands)-1-i)*audioShare
		intent, err := run(tcw, callsign, command, delayReduction)
		if err != nil {
			cmdErr = err
			remaining = strings.Join(util.MapSlice(slices.Sorted(slices.Values(order[k:])),
				func(j int) string { return commands[j] }), " ")
			break
		}
		ran[i] = true
		intents[i] = intent

		// The controller repeats the transmission after a pilot asks for part
		// of it again, so the rest of it is moot.
		if strings.HasPrefix(command, "SAYAGAIN/") {
			break
		}
		if _, ok := intent.(speech.Refusal); ok {
			refused = true
		}
	}
	intents = slices.DeleteFunc(intents, func(intent speech.CommandIntent) bool { return intent == nil })
	var executed []string
	for i, command := range commands {
		if ran[i] {
			executed = append(executed, command)
		}
	}

	// The aircraft is gone if one of the commands deleted it.
	if ac, ok := s.Aircraft[callsign]; ok && len(executed) > 0 {
		ac.ControlTransmissions = append(ac.ControlTransmissions, ControlTransmission{
			Commands:   strings.Join(executed, " "),
			Transcript: transcript,
		})
	}

	// Render all intents together as a single transmission, including the ones collected
	// before a command failed.
	spokenText := s.renderAndPostReadback(callsign, tcw, intents)

	return ControlCommandsResult{
		RemainingInput:     remaining,
		Error:              cmdErr,
		ReadbackSpokenText: spokenText,
		ReadbackCallsign:   callsign,
	}
}

// executionOrder returns the indices of a transmission's commands in the
// order to run them: as spoken, except that an altitude assignment after an
// approach clearance runs just before the clearance. A pilot takes an
// altitude given in the same transmission as the clearance as one given
// before it. It also reports whether the transmission has an approach
// clearance.
func (s *Sim) executionOrder(commands []string) (order []int, clearance bool) {
	at := -1 // where the approach clearance is in order
	for i, command := range commands {
		if at >= 0 && isAltitudeAssignment(command) {
			order = slices.Insert(order, at, i)
			at++
			continue
		}
		if _, _, ok := s.parseApproachClearance(command); ok && at < 0 {
			at = len(order)
		}
		order = append(order, i)
	}
	return order, at >= 0
}

// runAltitudeBeforeClearance runs an altitude assignment given in the same
// transmission as an approach clearance.
func (s *Sim) runAltitudeBeforeClearance(tcw TCW, callsign av.ADSBCallsign, command string,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	alt, err := assignedAltitude(command)
	if err != nil {
		return nil, err
	}
	return s.AssignAltitudeBeforeClearance(tcw, callsign, alt, delayReduction)
}

const (
	// immediateCommand is the marker that the STT decoder puts ahead of the
	// instructions of an alert that the pilot is told to carry out
	// immediately.
	immediateCommand = "IMMEDIATE"
	// immediateDelayReduction is how much sooner than usual a pilot acts on
	// such instructions: realistic delays of 9 to 12 seconds become 3 to 6,
	// and brief ones go to nothing.
	immediateDelayReduction = 6 * time.Second
)

// Markers that the STT decoder puts ahead of the commands when the controller
// revised what they had just transmitted.
const (
	// correctionCommand marks a transmission that opened with "correction".
	correctionCommand = "CORRECTION"
	// rollbackCommand marks one that retracts the previous transmission outright,
	// e.g. "that was not for you".
	rollbackCommand = "ROLLBACK"
)

// rollbackLastCommand restores the state of the aircraft that the controller at tcw last
// transmitted to, undoing that transmission.
func (s *Sim) rollbackLastCommand(tcw TCW) error {
	last := s.lastSTTCommands[tcw]
	if last == nil {
		return ErrNoRecentCommand
	}
	// Consecutive rollbacks should fail: there is only ever one transmission to undo.
	delete(s.lastSTTCommands, tcw)

	ac, ok := s.Aircraft[last.Callsign]
	if !ok {
		return ErrNoRecentCommand
	}
	if !s.TCWCanCommandAircraft(tcw, ac) {
		return av.ErrOtherControllerHasTrack
	}

	ac.Nav.RestoreSnapshot(last.NavSnapshot)
	ac.ReportedATIS = last.ReportedATIS
	// A pilot told "radar service terminated" in the undone transmission
	// stays on the frequency. One told earlier still leaves it.
	s.FutureFrequencyChanges = slices.DeleteFunc(s.FutureFrequencyChanges, func(fc FutureFrequencyChange) bool {
		return isFrequencyExit(fc, ac.ADSBCallsign)
	})
	if fc := last.LeavingFrequency; fc != nil {
		s.FutureFrequencyChanges = append(s.FutureFrequencyChanges, *fc)
	}
	ac.ConditionalContact = last.ConditionalContact
	ac.WentAround = last.WentAround
	ac.SentToAirportFrequency = last.SentToAirportFrequency
	ac.IFRCancellationTCP = last.IFRCancellationTCP
	// A pilot wrongly told to stand by calls for the release when they
	// would have; one wrongly told to report the cancellation of IFR
	// doesn't cancel.
	ac.NextReleaseCall = last.NextReleaseCall
	if !last.CancelIFRPending {
		s.dropPendingContacts(ac.ADSBCallsign, PendingTransmissionCancelIFR)
	}
	// A departure whose release the undone transmission gave, changed, or
	// withdrew has its release as it was before, unless it has started its
	// takeoff roll. It waits in the held queue until its release time.
	if ac.UncontrolledDeparture && ac.WaitingForLaunch && (ac.Released != last.Released ||
		!ac.EarliestDeparture.Equal(last.EarliestDeparture) || !ac.ReleaseVoidTime.Equal(last.ReleaseVoidTime)) {
		if ac.Released {
			s.withdrawRelease(ac)
		}
		if last.Released {
			ac.Released = true
			ac.ReleaseTime, ac.EarliestDeparture, ac.ReleaseVoidTime = last.ReleaseTime, last.EarliestDeparture,
				last.ReleaseVoidTime
		}
	}
	for i := last.Transmissions; i < len(ac.ControlTransmissions); i++ {
		ac.ControlTransmissions[i].RolledBack = true
	}
	return nil
}

// lastAddressedCallsign returns the aircraft that the controller at tcw last transmitted
// to, or "" if there is none they can still command. Clients need it to attribute a
// correction that names no aircraft. It carries the /T suffix when the controller
// addressed the aircraft by type and trailing three, so that the correction goes back
// to them in the form they have been using.
func (s *Sim) lastAddressedCallsign(tcw TCW) av.ADSBCallsign {
	last, ok := s.lastSTTCommands[tcw]
	if !ok {
		return ""
	}
	ac, ok := s.Aircraft[last.Callsign]
	if !ok || !s.TCWCanCommandAircraft(tcw, ac) {
		return ""
	}
	if ac.LastAddressingForm == AddressingFormTypeTrailing3 {
		return last.Callsign + "/T"
	}
	return last.Callsign
}

// ClearSTTCommands discards the correction history for a TCW that has become unoccupied.
func (s *Sim) ClearSTTCommands(tcw TCW) {
	delete(s.lastSTTCommands, tcw)
}

// clearAircraftSTTCommands discards any correction history naming the given aircraft; it is
// no longer a valid target once the aircraft leaves the controller's frequency or the sim.
func (s *Sim) clearAircraftSTTCommands(callsign av.ADSBCallsign) {
	for tcw, last := range s.lastSTTCommands {
		if last.Callsign == callsign {
			delete(s.lastSTTCommands, tcw)
		}
	}
}

// changesFrequency reports whether command sends the aircraft off the
// controller's frequency.
func (s *Sim) changesFrequency(command string) bool {
	if command == "TO" || strings.HasPrefix(command, "TO/") || command == "FC" || command == "RST" {
		return true
	}
	if tcp, ok := strings.CutPrefix(command, "CT"); ok {
		_, ok := s.State.Controllers[TCP(tcp)]
		return ok
	}
	return false
}

// renderAndPostReadback renders a batch of command intents as a pilot readback transmission.
// The tcw ensures the readback goes to the controller who issued the command,
// regardless of any consolidation changes.
// Returns the spoken text for TTS synthesis, including the callsign suffix.
func (s *Sim) renderAndPostReadback(callsign av.ADSBCallsign, tcw TCW, intents []speech.CommandIntent) string {
	if rt := speech.RenderIntents(intents, s.textRand); rt != nil {
		return s.postReadbackTransmission(callsign, rt, tcw)
	}
	return ""
}
