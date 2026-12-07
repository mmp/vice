// speech/intent.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"reflect"
	"slices"

	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

// CommandIntent represents the semantic meaning of a pilot readback.
// Instead of generating RadioTransmission text directly, commands return
// intents that are later rendered together for coherent multi-command responses.
type CommandIntent interface {
	// Render adds the appropriate text for this intent to the transmission.
	Render(rt *RadioTransmission, r *rand.Rand)
}

// UnableIntent represents a pilot's "unable" response to a command.
// It is rendered as RadioTransmissionUnexpected and does not merge with other intents.
type UnableIntent struct {
	Message string
	Args    []any
}

func MakeUnableIntent(message string, args ...any) UnableIntent {
	return UnableIntent{Message: message, Args: args}
}

func (u UnableIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Type = RadioTransmissionUnexpected
	rt.Add(u.Message, u.Args...)
}

func (UnableIntent) refusal() {}

// Refusal is implemented by intents in which the pilot declines an
// instruction rather than carrying it out.
type Refusal interface {
	CommandIntent
	refusal()
}

///////////////////////////////////////////////////////////////////////////
// Intent Merging Registration System

// intentMerger holds a registered merge function with its type signature
type intentMerger struct {
	paramTypes []reflect.Type
	fn         reflect.Value
}

// Registry of merge functions, sorted by: length descending, then registration order
var intentMergers []intentMerger

// commandIntentType is the reflect.Type for the CommandIntent interface
var commandIntentType = reflect.TypeFor[CommandIntent]()

// RegisterIntentMerger registers a merge function.
// fn must have signature: func(IntentType1, IntentType2, ...) ([]CommandIntent, bool)
// where all parameter types implement CommandIntent.
// Panics if signature is invalid or duplicate type sequence exists.
func RegisterIntentMerger(fn any) {
	fnVal := reflect.ValueOf(fn)
	fnType := fnVal.Type()

	if fnType.Kind() != reflect.Func {
		panic("RegisterIntentMerger: argument must be a function")
	}

	// Validate return type is ([]CommandIntent, bool)
	if fnType.NumOut() != 2 {
		panic("RegisterIntentMerger: function must return ([]CommandIntent, bool)")
	}
	sliceType := reflect.TypeFor[[]CommandIntent]()
	if fnType.Out(0) != sliceType {
		panic("RegisterIntentMerger: first return value must be []CommandIntent")
	}
	if fnType.Out(1) != reflect.TypeFor[bool]() {
		panic("RegisterIntentMerger: second return value must be bool")
	}

	// Extract parameter types and validate they implement CommandIntent
	numParams := fnType.NumIn()
	if numParams < 2 {
		panic("RegisterIntentMerger: function must have at least 2 parameters")
	}

	paramTypes := make([]reflect.Type, numParams)
	for i := range numParams {
		paramType := fnType.In(i)
		if !paramType.Implements(commandIntentType) {
			panic("RegisterIntentMerger: parameter " + paramType.String() + " does not implement CommandIntent")
		}
		paramTypes[i] = paramType
	}

	// Check for duplicate type sequence
	for _, existing := range intentMergers {
		if slices.Equal(existing.paramTypes, paramTypes) {
			panic("RegisterIntentMerger: duplicate type sequence already registered")
		}
	}

	merger := intentMerger{
		paramTypes: paramTypes,
		fn:         fnVal,
	}

	// Insert maintaining length-descending order (longer matches first)
	idx := slices.IndexFunc(intentMergers, func(im intentMerger) bool { return len(paramTypes) > len(im.paramTypes) })
	if idx == -1 {
		intentMergers = append(intentMergers, merger)
	} else {
		intentMergers = slices.Insert(intentMergers, idx, merger)
	}
}

///////////////////////////////////////////////////////////////////////////

// RenderIntents converts a slice of CommandIntents into a single coherent RadioTransmission.
// It handles merging related intents (e.g., altitude + expedite), PTACs, etc., for more
// realistic readbacks.
func RenderIntents(intents []CommandIntent, r *rand.Rand) *RadioTransmission {
	if len(intents) == 0 {
		return nil
	}

	rt := &RadioTransmission{Type: RadioTransmissionReadback}
	merged := mergeIntents(intents)
	for _, intent := range merged {
		intent.Render(rt, r)
	}
	// Only a transmission that is nothing but the acknowledgment goes without the
	// callsign; the rest of a readback still needs it.
	if rt.Type == RadioTransmissionNoId && len(merged) > 1 {
		rt.Type = RadioTransmissionReadback
	}

	return rt
}

// callMerger invokes the merge function with the given intents and returns the result
func callMerger(m intentMerger, intents []CommandIntent) ([]CommandIntent, bool) {
	args := make([]reflect.Value, len(m.paramTypes))
	for i := range m.paramTypes {
		args[i] = reflect.ValueOf(intents[i])
	}
	results := m.fn.Call(args)
	replacement := results[0].Interface().([]CommandIntent)
	ok := results[1].Bool()
	return replacement, ok
}

// findOrderedMatches finds indices of intents matching paramTypes in order (but not necessarily contiguously).
// Returns nil if no ordered match is found.
func findOrderedMatches(intentTypes []reflect.Type, paramTypes []reflect.Type) []int {
	indices := make([]int, 0, len(paramTypes))
	start := 0

	for _, paramType := range paramTypes {
		idx := slices.IndexFunc(intentTypes[start:], func(t reflect.Type) bool {
			return t == paramType
		})
		if idx == -1 {
			return nil
		}
		absIdx := start + idx
		indices = append(indices, absIdx)
		start = absIdx + 1
	}
	return indices
}

// mergeIntents combines related intents using registered merge functions.
// Merge functions are tried in priority order (longer matches first, then registration order).
// Matches are ordered but not necessarily contiguous (e.g., [A, X, B] matches a merger for [A, B]).
// A merger that returns one intent for each it matched replaces them in place; otherwise
// its result goes where the first match was.
// The algorithm restarts from the top after each successful merge and continues until
// no further progress is made.
func mergeIntents(intents []CommandIntent) []CommandIntent {
	intents = slices.Clone(intents) // merging edits the slice in place
restart:
	for range 20 { // protect against infinite loop
		intentTypes := util.MapSlice(intents, func(ci CommandIntent) reflect.Type {
			return reflect.TypeOf(ci)
		})

		for _, merger := range intentMergers {
			matchIndices := findOrderedMatches(intentTypes, merger.paramTypes)
			if matchIndices == nil {
				continue
			}

			// Gather matched intents
			matchedIntents := make([]CommandIntent, len(matchIndices))
			for i, idx := range matchIndices {
				matchedIntents[i] = intents[idx]
			}

			if replacement, ok := callMerger(merger, matchedIntents); ok {
				if len(replacement) == len(matchIndices) {
					for i, idx := range matchIndices {
						intents[idx] = replacement[i]
					}
					continue restart
				}
				// Remove matched intents in reverse order (to preserve indices)
				for _, matchIndice := range slices.Backward(matchIndices) {
					intents = slices.Delete(intents, matchIndice, matchIndice+1)
				}
				// The replacement goes where the last of the intents it replaces
				// was, after anything said between them.
				at := matchIndices[len(matchIndices)-1] - (len(matchIndices) - 1)
				intents = slices.Insert(intents, at, replacement...)
				continue restart
			}
		}
		// No matches this time, we done.
		break
	}
	return intents
}

// mergeAltitudeExpedite merges an AltitudeIntent representing an altitude assignment followed by
// AltitudeIntent with an expedite or good-rate command into a single AltitudeIntent.
func mergeAltitudeExpedite(alt AltitudeIntent, exp AltitudeIntent) ([]CommandIntent, bool) {
	// Leave the second one if we're going to say we're already expediting so that we still have a
	// read-back of the altitude for the first one.
	if (exp.Expedite || exp.GoodRate) && !exp.AlreadyExpediting {
		alt.Expedite = exp.Expedite
		alt.GoodRate = exp.GoodRate
		alt.RateThrough = exp.RateThrough
		return []CommandIntent{alt}, true
	}
	return nil, false
}

// Altitude, then speed
func mergeAltitudeSpeed(alt AltitudeIntent, spd SpeedIntent) ([]CommandIntent, bool) {
	if spd.AfterAltitude != nil && (spd.Type == SpeedReduce || spd.Type == SpeedIncrease || spd.Type == SpeedAssign ||
		spd.Type == SpeedAtOrAbove || spd.Type == SpeedAtOrBelow) {
		alt.ThenSpeed = &spd.Speed
		alt.ThenSpeedType = spd.Type
		return []CommandIntent{alt}, true
	}
	return nil, false

}

// mergeSpeedAltitude reads back an altitude that waits on a speed change
// after the speed, with "then", instead of repeating the speed.
func mergeSpeedAltitude(spd SpeedIntent, alt AltitudeIntent) ([]CommandIntent, bool) {
	if alt.AfterSpeed == nil || *alt.AfterSpeed != spd.Speed || spd.AfterFix != "" || spd.AfterAltitude != nil ||
		spd.Until != nil {
		return nil, false
	}
	switch spd.Type {
	case SpeedAssign, SpeedReduce, SpeedIncrease:
		alt.AfterSpeed = nil
		alt.FollowsSpeed = true
		return []CommandIntent{spd, alt}, true
	}
	return nil, false
}

// mergeExpectCleared drops the readback of the approach to expect when the
// transmission also clears the aircraft for it.
func mergeExpectCleared(exp ApproachIntent, clr ClearedApproachIntent) ([]CommandIntent, bool) {
	if exp.Type != ApproachExpect || exp.ApproachName != clr.Approach {
		return nil, false
	}
	if clr.LAHSORunway == "" {
		clr.LAHSORunway = exp.LAHSORunway
	}
	return []CommandIntent{clr}, true
}

// mergeExpectAtFixCleared is mergeExpectCleared for a clearance at a fix.
func mergeExpectAtFixCleared(exp ApproachIntent, clr ApproachIntent) ([]CommandIntent, bool) {
	if exp.Type != ApproachExpect || clr.Type != ApproachAtFixCleared || exp.ApproachName != clr.ApproachName {
		return nil, false
	}
	if clr.LAHSORunway == "" {
		clr.LAHSORunway = exp.LAHSORunway
	}
	return []CommandIntent{clr}, true
}

// mergeProcedureSpeed folds a speed given with a climb via SID or descend
// via STAR into the procedure's readback, since together they are the
// "except maintain (speed)" form of the instruction.
func mergeProcedureSpeed(p ProcedureIntent, spd SpeedIntent) ([]CommandIntent, bool) {
	if p.ExceptSpeed != nil || spd.AfterFix != "" || spd.AfterAltitude != nil || spd.Until != nil {
		return nil, false
	}
	switch spd.Type {
	case SpeedAssign, SpeedReduce, SpeedIncrease, SpeedAtOrAbove, SpeedAtOrBelow:
		p.ExceptSpeed = &spd
		return []CommandIntent{p}, true
	}
	return nil, false
}

// mergeHeadingClearance drops a heading's note that it cancels the
// approach clearance when the same transmission clears the aircraft for an
// approach again.
func mergeHeadingClearance(h HeadingIntent, c ClearedApproachIntent) ([]CommandIntent, bool) {
	if !h.CancelsApproach {
		return nil, false
	}
	h.CancelsApproach = false
	return []CommandIntent{h, c}, true
}

func mergeTransponder(ta, tb TransponderIntent) ([]CommandIntent, bool) {
	if tb.Code != nil {
		ta.Code = tb.Code
	}
	if tb.Ident {
		ta.Ident = true
	}
	if tb.Mode != nil {
		ta.Mode = tb.Mode
	}
	return []CommandIntent{ta}, true
}

func init() {
	RegisterIntentMerger(mergeAltitudeExpedite)
	RegisterIntentMerger(mergeAltitudeSpeed)
	RegisterIntentMerger(mergeSpeedAltitude)
	RegisterIntentMerger(mergeExpectCleared)
	RegisterIntentMerger(mergeExpectAtFixCleared)
	RegisterIntentMerger(mergeProcedureSpeed)
	RegisterIntentMerger(mergeTransponder)
	RegisterIntentMerger(mergeHeadingClearance)
}
