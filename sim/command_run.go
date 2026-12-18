// sim/command_run.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/brunoga/deep"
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
	var record *lastSTTCommand
	var queued aircraftQueues
	if recordHistory {
		if ac, ok := s.Aircraft[callsign]; ok && s.TCWCanCommandAircraft(tcw, ac) {
			record = &lastSTTCommand{
				Callsign:           callsign,
				PreTransmissionNav: ac.Nav.TakeSnapshot(),
				PreTransmission:    deep.MustCopy(ac.Instructions),
				Transmissions:      len(ac.ControlTransmissions),
			}
			record.PreTransmissionSquawk, record.PreTransmissionMode = s.pendingTransponder(ac)
			queued = s.queuedFor(callsign)
			s.lastSTTCommands[tcw] = record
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
	if ac, ok := s.Aircraft[callsign]; ok && record != nil {
		record.PostTransmission = deep.MustCopy(ac.Instructions)
		after := s.queuedFor(callsign)
		record.Added, record.Removed = after.without(queued), queued.without(after)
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

	ac.Nav.RestoreSnapshot(last.PreTransmissionNav)

	// Fields that the transmission did not change keep their current values,
	// including any change that the sim made to them since.
	undone := ac.Instructions
	restoreChanged(&ac.Instructions, last.PreTransmission, last.PostTransmission)
	// A departure whose release the transmission gave, changed, or withdrew
	// waits in the held queue for the release it had before. One that started
	// its takeoff roll keeps the release it took off with.
	if !reflect.DeepEqual(last.PreTransmission.Release, last.PostTransmission.Release) {
		if ac.WaitingForLaunch {
			s.holdDeparture(ac)
		} else {
			ac.Instructions.Release = undone.Release
		}
	}

	// Entries that the sim acted on since the transmission are gone already,
	// so a pilot who left the frequency stays off it.
	pending := s.queuedFor(ac.ADSBCallsign)
	madeSquawkChange := len(subtractEntries(last.Added.SquawkChanges, pending.SquawkChanges)) > 0
	s.removeQueued(ac.ADSBCallsign, last.Added)
	// A pilot whose switch to the airport's frequency the transmission
	// approved stays on the frequency. Reporting the cancellation of IFR
	// since then queued the switch outside the transmission.
	if !last.PreTransmission.SentToAirportFrequency && last.PostTransmission.SentToAirportFrequency {
		s.cancelFutureFrequencyChange(ac.ADSBCallsign)
	}
	s.enqueue(ac.ADSBCallsign, last.Removed)
	// A pilot who already made a transponder change that the transmission
	// gave sets the transponder to what they had been told before it.
	if code, mode := s.pendingTransponder(ac); madeSquawkChange &&
		(code != last.PreTransmissionSquawk || mode != last.PreTransmissionMode) {
		s.enqueueTransponderChange(ac.ADSBCallsign, last.PreTransmissionSquawk, last.PreTransmissionMode, 0)
	}
	for i := last.Transmissions; i < len(ac.ControlTransmissions); i++ {
		ac.ControlTransmissions[i].RolledBack = true
	}
	return nil
}

// restoreChanged sets each field of cur that differs between before and after
// back to its value in before.
func restoreChanged(cur *Instructions, before, after Instructions) {
	c, b, a := reflect.ValueOf(cur).Elem(), reflect.ValueOf(before), reflect.ValueOf(after)
	for i := range c.NumField() {
		if !reflect.DeepEqual(b.Field(i).Interface(), a.Field(i).Interface()) {
			c.Field(i).Set(b.Field(i))
		}
	}
}

// aircraftQueues holds one aircraft's entries in the sim's queues of future
// pilot actions. A new queue of such entries belongs here, so that deleting
// the aircraft removes its entries and rolling back a transmission undoes
// the ones the transmission added or removed.
type aircraftQueues struct {
	Contacts         []PendingContact
	DeferredContacts map[ControlPosition]TCP
	FrequencyChanges []FutureFrequencyChange
	SquawkChanges    []FutureChangeSquawk
	OnCourse         []FutureOnCourse
	EmergencyUpdates []FutureEmergencyUpdate
}

// queuedFor returns copies of the aircraft's entries in the sim's queues.
func (s *Sim) queuedFor(callsign av.ADSBCallsign) aircraftQueues {
	var q aircraftQueues
	for _, pcs := range util.SortedMap(s.PendingContacts) {
		q.Contacts = append(q.Contacts,
			util.FilterSlice(pcs, func(pc PendingContact) bool { return pc.ADSBCallsign == callsign })...)
	}
	q.DeferredContacts = s.DeferredContacts[callsign]
	q.FrequencyChanges = util.FilterSlice(s.FutureFrequencyChanges,
		func(fc FutureFrequencyChange) bool { return fc.ADSBCallsign == callsign })
	q.SquawkChanges = util.FilterSlice(s.FutureSquawkChanges,
		func(sc FutureChangeSquawk) bool { return sc.ADSBCallsign == callsign })
	q.OnCourse = util.FilterSlice(s.FutureOnCourse,
		func(oc FutureOnCourse) bool { return oc.ADSBCallsign == callsign })
	q.EmergencyUpdates = util.FilterSlice(s.FutureEmergencyUpdates,
		func(eu FutureEmergencyUpdate) bool { return eu.ADSBCallsign == callsign })
	return deep.MustCopy(q)
}

// without returns the entries of q that are not in r.
func (q aircraftQueues) without(r aircraftQueues) aircraftQueues {
	deferred := maps.Clone(q.DeferredContacts)
	maps.DeleteFunc(deferred, func(pos ControlPosition, tcp TCP) bool {
		t, ok := r.DeferredContacts[pos]
		return ok && t == tcp
	})
	return aircraftQueues{
		Contacts:         subtractEntries(q.Contacts, r.Contacts),
		DeferredContacts: deferred,
		FrequencyChanges: subtractEntries(q.FrequencyChanges, r.FrequencyChanges),
		SquawkChanges:    subtractEntries(q.SquawkChanges, r.SquawkChanges),
		OnCourse:         subtractEntries(q.OnCourse, r.OnCourse),
		EmergencyUpdates: subtractEntries(q.EmergencyUpdates, r.EmergencyUpdates),
	}
}

// removeQueued removes the entries of q, which are the aircraft's, from the
// sim's queues.
func (s *Sim) removeQueued(callsign av.ADSBCallsign, q aircraftQueues) {
	for tcp, pcs := range s.PendingContacts {
		s.PendingContacts[tcp] = subtractEntries(pcs, q.Contacts)
	}
	if m, ok := s.DeferredContacts[callsign]; ok {
		maps.DeleteFunc(m, func(pos ControlPosition, tcp TCP) bool {
			t, ok := q.DeferredContacts[pos]
			return ok && t == tcp
		})
		if len(m) == 0 {
			delete(s.DeferredContacts, callsign)
		}
	}
	s.FutureFrequencyChanges = subtractEntries(s.FutureFrequencyChanges, q.FrequencyChanges)
	s.FutureSquawkChanges = subtractEntries(s.FutureSquawkChanges, q.SquawkChanges)
	s.FutureOnCourse = subtractEntries(s.FutureOnCourse, q.OnCourse)
	s.FutureEmergencyUpdates = subtractEntries(s.FutureEmergencyUpdates, q.EmergencyUpdates)
}

// enqueue adds the entries of q, which are the aircraft's, to the sim's
// queues.
func (s *Sim) enqueue(callsign av.ADSBCallsign, q aircraftQueues) {
	for _, pc := range q.Contacts {
		if s.PendingContacts == nil {
			s.PendingContacts = make(map[TCP][]PendingContact)
		}
		s.PendingContacts[pc.TCP] = append(s.PendingContacts[pc.TCP], pc)
	}
	if len(q.DeferredContacts) > 0 {
		if s.DeferredContacts == nil {
			s.DeferredContacts = make(map[av.ADSBCallsign]map[ControlPosition]TCP)
		}
		if s.DeferredContacts[callsign] == nil {
			s.DeferredContacts[callsign] = make(map[ControlPosition]TCP)
		}
		maps.Copy(s.DeferredContacts[callsign], q.DeferredContacts)
	}
	s.FutureFrequencyChanges = append(s.FutureFrequencyChanges, q.FrequencyChanges...)
	s.FutureSquawkChanges = append(s.FutureSquawkChanges, q.SquawkChanges...)
	s.FutureOnCourse = append(s.FutureOnCourse, q.OnCourse...)
	s.FutureEmergencyUpdates = append(s.FutureEmergencyUpdates, q.EmergencyUpdates...)
}

// subtractEntries returns the entries of a that are not in b. An entry that is
// in b n times removes n equal entries of a.
func subtractEntries[T any](a, b []T) []T {
	b = slices.Clone(b)
	return util.FilterSlice(a, func(e T) bool {
		i := slices.IndexFunc(b, func(x T) bool { return reflect.DeepEqual(x, e) })
		if i < 0 {
			return true
		}
		b = slices.Delete(b, i, i+1)
		return false
	})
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
	if command == "TO" || strings.HasPrefix(command, "TO/") || command == "FC" || command == "RST" ||
		command == "UN" {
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
