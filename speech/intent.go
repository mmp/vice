// speech/intent.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"

	"github.com/mmp/vice/math"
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
// Altitude Intent

type AltitudeDirection int

const (
	AltitudeClimb AltitudeDirection = iota
	AltitudeDescend
	AltitudeMaintain
)

// AltitudeIntent represents climb/descend/maintain altitude commands
type AltitudeIntent struct {
	Altitude          float32
	Direction         AltitudeDirection
	AfterFix          string       // altitude change conditional on passing this fix
	AfterSpeed        *av.Airspeed // changing altitude only after reaching a speed
	Expedite          bool
	GoodRate          bool
	RateThrough       *float32 // "through/to" altitude for expedite or good rate
	AlreadyExpediting bool
	ThenSpeed         *av.Airspeed // speed once we reach the altitude
	ThenSpeedType     SpeedType
	FollowsSpeed      bool // a "then" altitude after a speed readback before it
	CancelsApproach   bool // the altitude takes the aircraft off an approach approach
	Discretion        bool // the climb or descent is at the pilot's discretion
	// DiscretionAfter is the altitude to climb or descend to promptly,
	// and from which the rest is at the pilot's discretion, if any.
	DiscretionAfter *float32
}

func (a AltitudeIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	if a.AlreadyExpediting {
		if a.GoodRate {
			rt.Add("[we're already at a good rate|that's already our good rate]")
		} else {
			rt.Add("[we're already expediting|that's our best rate]")
		}
		return
	}

	if a.AfterFix != "" {
		switch a.Direction {
		case AltitudeClimb:
			rt.Add("[after {fix} climb-and-maintain|after {fix} up to] {alt}", a.AfterFix, a.Altitude)
		case AltitudeDescend:
			rt.Add("[after {fix} descend-and-maintain|after {fix} down to] {alt}", a.AfterFix, a.Altitude)
		case AltitudeMaintain:
			rt.Add("[after {fix} maintain|after {fix}] {alt}", a.AfterFix, a.Altitude)
		}
		return
	}

	if a.Discretion {
		then := ""
		if a.FollowsSpeed {
			then = "then "
		}
		switch {
		case a.DiscretionAfter != nil && a.Direction == AltitudeClimb:
			rt.Add(then+"[up to|climb to] {alt}, then pilot's discretion to {alt}", *a.DiscretionAfter, a.Altitude)
		case a.DiscretionAfter != nil:
			rt.Add(then+"[down to|descend to] {alt}, then pilot's discretion to {alt}", *a.DiscretionAfter, a.Altitude)
		case a.Direction == AltitudeClimb:
			rt.Add(then+"[climb at pilot's discretion, maintain|pilot's discretion up to] {alt}", a.Altitude)
		default:
			rt.Add(then+"[descend at pilot's discretion, maintain|pilot's discretion down to] {alt}", a.Altitude)
		}
		if a.AfterSpeed != nil {
			rt.Add("[once we're|] at {airspeed}", *a.AfterSpeed)
		}
		return
	}

	earlySpeed := r.Bool()
	if earlySpeed && a.AfterSpeed != nil {
		rt.Add("at {airspeed}", *a.AfterSpeed)
	}

	then := ""
	if a.FollowsSpeed {
		then = "then "
	}
	// A rate through the altitude the aircraft is going to is a rate to it.
	through := a.RateThrough != nil && *a.RateThrough != a.Altitude

	if a.Expedite {
		switch {
		case through:
			rt.Add(then+"[expedite through|expediting through] {alt}", *a.RateThrough)
			// After the through-altitude, just read back the target without repeating "expediting"
			if a.Direction == AltitudeClimb {
				rt.Add("[up to|] {alt}", a.Altitude)
			} else {
				rt.Add("[down to|] {alt}", a.Altitude)
			}
		case a.Direction == AltitudeClimb:
			rt.Add(then+"[expediting up to|expedite] {alt}", a.Altitude)
		default:
			rt.Add(then+"[expediting down to|expedite] {alt}", a.Altitude)
		}
	} else if a.GoodRate {
		if through {
			rt.Add(then+"[good rate through|good rate to] {alt}", *a.RateThrough)
		} else {
			rt.Add(then + "[good rate|we'll give you a good rate]")
		}
		a.renderTarget(rt, false)
	} else {
		a.renderTarget(rt, a.FollowsSpeed)
	}

	if a.ThenSpeed != nil {
		switch a.ThenSpeedType {
		case SpeedReduce:
			rt.Add("[then we'll reduce to|then slow to|then speed] {airspeed}", *a.ThenSpeed)
		case SpeedIncrease:
			rt.Add("[then we'll increase to|then increase to|then speed] {airspeed}", *a.ThenSpeed)
		case SpeedAtOrAbove:
			rt.Add("[then maintain|then] {airspeed} or greater", *a.ThenSpeed)
		case SpeedAtOrBelow:
			rt.Add("[then do not exceed {airspeed}|then {airspeed} or less]", *a.ThenSpeed)
		default:
			rt.Add("[then speed|then maintain] {airspeed}", *a.ThenSpeed)
		}
	}

	if !earlySpeed && a.AfterSpeed != nil {
		rt.Add("[once we're|] at {airspeed}", *a.AfterSpeed)
	}

	if a.CancelsApproach {
		rt.Add("understand that cancels our approach clearance")
	}
}

// renderTarget reads back the altitude to climb, descend, or hold at. The
// verb may go unsaid, except after "then".
func (a AltitudeIntent) renderTarget(rt *RadioTransmission, then bool) {
	var verbs string
	switch a.Direction {
	case AltitudeClimb:
		verbs = "climb-and-maintain|up to"
	case AltitudeDescend:
		verbs = "descend-and-maintain|down to"
	case AltitudeMaintain:
		verbs = "maintain|we'll keep it at"
	}
	if then {
		rt.Add("then ["+verbs+"] {alt}", a.Altitude)
	} else {
		rt.Add("["+verbs+"|] {alt}", a.Altitude)
	}
}

///////////////////////////////////////////////////////////////////////////
// Speed Intents

type SpeedType int

const (
	SpeedAssign SpeedType = iota
	SpeedReduce
	SpeedIncrease
	SpeedCancel
	SpeedSlowestPractical
	SpeedMaximumForward
	SpeedPresentSpeed
	SpeedUntilFinal // speed restriction until 5 mile final
	SpeedAtOrAbove  // "maintain X or greater"
	SpeedAtOrBelow  // "do not exceed X"
	SpeedResumePublished
)

// SpeedUntil specifies when a speed restriction ends.
// Only one field should be set at a time.
type SpeedUntil struct {
	Fix       string // fix name (e.g., "ROSLY")
	DME       int    // DME distance (e.g., 5 for "5 DME")
	MileFinal int    // mile final (e.g., 6 for "6 mile final")
	FAF       bool   // the final approach fix of the assigned approach
}

// SpeedIntent represents speed assignment commands
type SpeedIntent struct {
	Speed         av.Airspeed
	Type          SpeedType
	AfterAltitude *float32    // speed change conditional on reaching this altitude
	AfterFix      string      // speed change conditional on passing this fix
	Until         *SpeedUntil // what the speed restriction is "until"
	// UntilFinalDirection is consulted only when Type == SpeedUntilFinal and
	// Until == nil, so the readback can pick reduce/increase/assign-flavored
	// phrasing. Expected values: SpeedReduce, SpeedIncrease, SpeedAssign.
	UntilFinalDirection SpeedType
}

func (s SpeedIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch s.Type {
	case SpeedCancel:
		rt.Add("cancel speed restrictions")
	case SpeedResumePublished:
		rt.Add("[resume published speed|resuming published speed]")
	case SpeedSlowestPractical:
		rt.Add("[slowest practical speed|slowing as much as we can]")
	case SpeedMaximumForward:
		rt.Add("[maximum forward speed|maintaining maximum forward speed]")
	case SpeedPresentSpeed:
		rt.Add("[maintain present speed|present speed we'll keep it at {airspeed}|maintaining {airspeed}]", s.Speed)
	case SpeedUntilFinal:
		if s.Until != nil {
			s.renderUntil(rt, "")
		} else {
			switch s.UntilFinalDirection {
			case SpeedReduce:
				rt.Add("[slow to {airspeed} for now|reduce to {airspeed} for now|back to {airspeed} on the speed]", s.Speed)
			case SpeedIncrease:
				rt.Add("[increase to {airspeed} for now|speed up to {airspeed} for now|{airspeed} on the speed]", s.Speed)
			default:
				rt.Add("[speed {airspeed} for now|maintaining {airspeed} for now]", s.Speed)
			}
		}
	case SpeedReduce:
		if s.AfterFix != "" {
			rt.Add("[after {fix} maintain {airspeed}|after {fix} {airspeed}]", s.AfterFix, s.Speed)
		} else if s.AfterAltitude != nil {
			rt.Add("[at {alt} maintain {airspeed}|at {alt} {airspeed}|{alt} then {airspeed}]", *s.AfterAltitude, s.Speed)
		} else {
			rt.Add("[reduce to {airspeed}|speed {airspeed}|slow to {airspeed}|{airspeed}]", s.Speed)
		}
	case SpeedIncrease:
		if s.AfterFix != "" {
			rt.Add("[after {fix} maintain {airspeed}|after {fix} {airspeed}]", s.AfterFix, s.Speed)
		} else if s.AfterAltitude != nil {
			rt.Add("[at {alt} maintain {airspeed}|at {alt} {airspeed}|{alt} then {airspeed}]", *s.AfterAltitude, s.Speed)
		} else {
			rt.Add("[increase to {airspeed}|speed {airspeed}|maintain {airspeed}|{airspeed}]", s.Speed)
		}
	case SpeedAssign:
		if s.AfterFix != "" {
			rt.Add("[after {fix} maintain {airspeed}|after {fix} {airspeed}]", s.AfterFix, s.Speed)
		} else if s.AfterAltitude != nil {
			rt.Add("[at {alt} maintain {airspeed}|at {alt} {airspeed}|{alt} then {airspeed}]", *s.AfterAltitude, s.Speed)
		} else {
			rt.Add("[speed {airspeed}|maintain {airspeed}|{airspeed}]", s.Speed)
		}
	case SpeedAtOrAbove:
		if s.Until != nil {
			s.renderUntil(rt, " or greater")
		} else if s.AfterFix != "" {
			rt.Add("[after {fix} maintain {airspeed} or greater|after {fix} {airspeed} or greater]", s.AfterFix, s.Speed)
		} else if s.AfterAltitude != nil {
			rt.Add("[at {alt} maintain {airspeed} or greater|{alt} then {airspeed} or greater]", *s.AfterAltitude, s.Speed)
		} else {
			rt.Add("[maintain {airspeed} or greater|{airspeed} or greater|{airspeed} or more]", s.Speed)
		}
	case SpeedAtOrBelow:
		if s.Until != nil {
			s.renderUntil(rt, " or less")
		} else if s.AfterFix != "" {
			rt.Add("[after {fix} do not exceed {airspeed}|after {fix} {airspeed} or less]", s.AfterFix, s.Speed)
		} else if s.AfterAltitude != nil {
			rt.Add("[at {alt} do not exceed {airspeed}|{alt} then {airspeed} or less]", *s.AfterAltitude, s.Speed)
		} else {
			rt.Add("[do not exceed {airspeed}|not exceeding {airspeed}|{airspeed} or less]", s.Speed)
		}
	}
}

func (s SpeedIntent) renderUntil(rt *RadioTransmission, suffix string) {
	if s.Until.Fix != "" {
		rt.Add("{airspeed}"+suffix+" until {fix}", s.Speed, s.Until.Fix)
	} else if s.Until.DME > 0 {
		rt.Add("{airspeed}"+suffix+" until {num} DME", s.Speed, s.Until.DME)
	} else if s.Until.MileFinal > 0 {
		rt.Add("{airspeed}"+suffix+" until {num} mile final", s.Speed, s.Until.MileFinal)
	} else if s.Until.FAF {
		rt.Add("{airspeed}"+suffix+" until the final approach fix", s.Speed)
	}
}

// CompoundSpeedSegment represents one segment of a compound speed assignment.
type CompoundSpeedSegment struct {
	Speed    *av.SpeedRestriction
	UntilFix string // empty for last (open-ended) segment
}

// CompoundSpeedIntent represents a compound speed assignment readback,
// e.g., "speed 250 until FIX1, then 210 until FIX2, then 180".
type CompoundSpeedIntent struct {
	Segments []CompoundSpeedSegment
}

func (c CompoundSpeedIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	for i, seg := range c.Segments {
		speed := seg.Speed.Speed()
		_, exact := seg.Speed.ExactValue()
		isAbove := !exact && seg.Speed.Range[0] > 0 && seg.Speed.Range[1] == av.MaxRestrictionSpeed
		isBelow := !exact && seg.Speed.Range[0] == 0

		suffix := ""
		if isAbove {
			suffix = " or greater"
		} else if isBelow {
			suffix = " or less"
		}

		if i == 0 {
			if seg.UntilFix != "" {
				rt.Add("[speed|] {airspeed}"+suffix+" until {fix}", speed, seg.UntilFix)
			} else {
				rt.Add("[speed|] {airspeed}"+suffix, speed)
			}
		} else {
			if seg.UntilFix != "" {
				rt.Add("[then|] {airspeed}"+suffix+" until {fix}", speed, seg.UntilFix)
			} else {
				rt.Add("[then|] {airspeed}"+suffix, speed)
			}
		}
	}
}

// ReportSpeedIntent represents "say speed" responses (IAS)
type ReportSpeedIntent struct {
	Current  float32
	Assigned *float32
}

func (r ReportSpeedIntent) Render(rt *RadioTransmission, rnd *rand.Rand) {
	if r.Assigned != nil {
		if *r.Assigned < r.Current {
			rt.Add("[at {spd} slowing to {spd}|at {spd} down to {spd}]", r.Current, *r.Assigned)
		} else if *r.Assigned > r.Current {
			rt.Add("at {spd} speeding up to {spd}", r.Current, *r.Assigned)
		} else {
			rt.Add("[maintaining {spd}|at {spd}]", r.Current)
		}
	} else {
		rt.Add("[maintaining {spd}|at {spd}]", r.Current)
	}
}

// ReportMachIntent represents "say mach" or mach-regime "say speed" responses
type ReportMachIntent struct {
	Current  float32  // current mach (e.g., 0.78)
	Assigned *float32 // assigned mach, if any
}

func (r ReportMachIntent) Render(rt *RadioTransmission, rnd *rand.Rand) {
	if r.Assigned != nil {
		cur := int(r.Current*100 + 0.5)
		asgn := int(*r.Assigned*100 + 0.5)
		if asgn < cur {
			rt.Add("[at {mach} slowing to {mach}|{mach} down to {mach}]", r.Current, *r.Assigned)
		} else if asgn > cur {
			rt.Add("[at {mach} speeding up to {mach}|{mach} increasing to {mach}]", r.Current, *r.Assigned)
		} else {
			rt.Add("[maintaining {mach}|at {mach}]", r.Current)
		}
	} else {
		rt.Add("[maintaining {mach}|at {mach}]", r.Current)
	}
}

///////////////////////////////////////////////////////////////////////////
// Heading Intents

type HeadingType int

const (
	HeadingAssign HeadingType = iota
	HeadingTurnLeft
	HeadingTurnRight
	HeadingPresent
	HeadingRunway
)

type HeadingTurn int

const (
	HeadingTurnClosest HeadingTurn = iota
	HeadingTurnToLeft
	HeadingTurnToRight
)

// HeadingTurnFor returns the readback's form of a heading's turn direction.
func HeadingTurnFor(turn av.TurnDirection) HeadingTurn {
	switch turn {
	case av.TurnClosest:
		return HeadingTurnClosest
	case av.TurnRight:
		return HeadingTurnToRight
	case av.TurnLeft:
		return HeadingTurnToLeft
	default:
		panic(fmt.Sprintf("%d: unhandled turn type", turn))
	}
}

// HeadingIntent represents heading assignment commands
type HeadingIntent struct {
	Heading         math.MagneticHeading
	Type            HeadingType
	Turn            HeadingTurn       // for HeadingAssign: which way to turn
	Degrees         int               // for HeadingTurnLeft/Right: how many degrees
	CancelHold      bool              // heading cancels an active hold
	CancelsApproach bool              // heading cancels the aircraft's approach clearance
	Join            *NavigationIntent // joining an airway/procedure
}

func (h HeadingIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	if h.CancelHold {
		rt.Add("cancel [the|] hold")
	}

	switch h.Type {
	case HeadingAssign:
		switch h.Turn {
		case HeadingTurnClosest:
			rt.Add("[heading|fly heading] {hdg}", h.Heading)
		case HeadingTurnToRight:
			rt.Add("[right heading|right|turn right] {hdg}", h.Heading)
		case HeadingTurnToLeft:
			rt.Add("[left heading|left|turn left] {hdg}", h.Heading)
		}
		if h.Join != nil {
			h.Join.Render(rt, r)
		}
	case HeadingTurnLeft:
		rt.Add("[turn {num} degrees left|{num} to the left|{num} left]", h.Degrees)
	case HeadingTurnRight:
		rt.Add("[turn {num} degrees right|{num} to the right|{num} right]", h.Degrees)
	case HeadingPresent:
		rt.Add("[fly present heading|present heading]")
	case HeadingRunway:
		rt.Add("[fly runway heading|runway heading]")
	}

	if h.CancelsApproach {
		rt.Add("understand that cancels our approach clearance")
	}
}

// ReportHeadingIntent represents "say heading" responses
type ReportHeadingIntent struct {
	Current  math.MagneticHeading
	Assigned *math.MagneticHeading
}

func (r ReportHeadingIntent) Render(rt *RadioTransmission, rnd *rand.Rand) {
	if r.Assigned != nil && *r.Assigned != r.Current {
		// Round current heading to multiple of 5 toward assigned heading
		current := float32(r.Current)
		assigned := float32(*r.Assigned)

		lower := math.Floor(current/5) * 5
		upper := math.Ceil(current/5) * 5

		var rounded float32
		if lower == upper {
			// Current is already a multiple of 5
			rounded = current
		} else if math.HeadingSignedTurn(current, assigned) >= 0 {
			// Turning right/clockwise, round up
			rounded = upper
		} else {
			// Turning left/counter-clockwise, round down
			rounded = lower
		}

		// Normalize 0 to 360 for aviation convention
		if rounded == 0 {
			rounded = 360
		}

		if rounded == assigned {
			// Rounded heading equals assigned, just report current
			rt.Add("[heading|] {hdg}", r.Current)
		} else {
			rt.Add("[heading|at|] {hdg} [turning to|turning|] {hdg}", rounded, *r.Assigned)
		}
	} else {
		rt.Add("[heading|] {hdg}", r.Current)
	}
}

// ReportAltitudeIntent represents "say altitude" responses
type ReportAltitudeIntent struct {
	Current   float32
	Assigned  *float32
	Direction AltitudeDirection // if climbing/descending
}

func (r ReportAltitudeIntent) Render(rt *RadioTransmission, rnd *rand.Rand) {
	if r.Assigned != nil {
		if *r.Assigned < r.Current {
			rt.Add("[at|] {alt} descending [to|] {alt}", r.Current, *r.Assigned)
		} else if *r.Assigned > r.Current {
			rt.Add("[at|] {alt} climbing [to|] {alt}", r.Current, *r.Assigned)
		} else {
			rt.Add("[maintaining {alt}|at {alt}]", r.Current)
		}
	} else {
		rt.Add("maintaining {alt}", r.Current)
	}
}

// WhenAbleDirectIntent is the readback of a heading to fly until the
// pilot is able to proceed direct to a fix.
type WhenAbleDirectIntent struct {
	Heading HeadingIntent
	Direct  CommandIntent
}

func (w WhenAbleDirectIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	w.Heading.Render(rt, r)
	rt.Add("when able")
	w.Direct.Render(rt, r)
}

// AtAltitudeIntent is the readback of a heading or a direct-to that the
// pilot starts on leaving an altitude, if Leaving is set, or else on
// reaching it.
type AtAltitudeIntent struct {
	Altitude    float32
	Leaving     bool
	Instruction CommandIntent
}

func (a AtAltitudeIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	if a.Leaving {
		rt.Add("[leaving|passing] {alt}", a.Altitude)
	} else {
		rt.Add("[reaching|on reaching|upon reaching] {alt}", a.Altitude)
	}
	a.Instruction.Render(rt, r)
}

// NotPassingAltitudeIntent is the pilot's answer to an instruction to start
// at Altitude when the aircraft is not going to leave or reach it. Current
// is its altitude and Target the one it is climbing or descending to, if it
// is.
type NotPassingAltitudeIntent struct {
	Altitude float32
	Current  float32
	Target   *float32
}

func (n NotPassingAltitudeIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Type = RadioTransmissionUnexpected
	// An aircraft on its way to Altitude is not going to leave it.
	goingTo := n.Target != nil && math.Abs(*n.Target-n.Altitude) <= 100
	switch {
	case !goingTo && r.Bool():
		rt.Add("unable. we're not on our way to {alt}", n.Altitude)
	case n.Target != nil:
		rt.Add("unable. we're at {alt} for {alt}", n.Current, *n.Target)
	default:
		rt.Add("unable. we're level at {alt}", n.Current)
	}
}

func (NotPassingAltitudeIntent) refusal() {}

///////////////////////////////////////////////////////////////////////////
// Navigation Intents

type NavigationType int

const (
	NavDirectFix         NavigationType = iota
	NavDirectFixFromHold                // direct fix that cancels a hold
	NavHold
	NavDepartFixDirect
	NavDepartFixHeading
	NavCrossFixAt
	NavCrossDistanceFromFixAt
	NavCrossDME
	NavInterceptRadial
	NavJoinAirway
	NavResumeSID
	NavResumeSTAR
	NavResumeOwnNav
	NavAltitudeDiscretion
	NavProceedOnCourse
	NavExpectDirect
	NavExpectResumeSID
	NavExpectResumeSTAR
)

// NavigationIntent represents navigation commands (direct, hold, depart fix, etc.)
type NavigationIntent struct {
	Type             NavigationType
	Fix              string
	SecondFix        string                        // for DepartFixDirect
	Heading          math.MagneticHeading          // for DepartFixHeading
	Radial           math.MagneticHeading          // for NavInterceptRadial
	Outbound         bool                          // for NavInterceptRadial
	Airway           string                        // for NavJoinAirway
	Procedure        string                        // SID or STAR name, for NavResumeSID, NavResumeSTAR, and NavExpectResume*
	Turn             av.TurnDirection              // for NavDirectFix / NavDirectFixFromHold
	HoldDirection    string                        // "left" or "right" for holds
	HoldLegLength    string                        // e.g., "2 mile" or "1 minute"
	AltRestriction   *av.AltitudeRestriction       // for Cross{FixAt,DistanceFromFixAt,DME}
	SpeedRestriction *av.SpeedRestriction          // for Cross{FixAt,DistanceFromFixAt,DME}
	Distance         float32                       // for Cross{DistanceFromFixAt,DME}
	Direction        math.CardinalOrdinalDirection // for CrossDistanceFromFixAt
}

func (n NavigationIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch n.Type {
	case NavDirectFix:
		switch n.Turn {
		case av.TurnLeft:
			rt.Add("[turn] left direct {fix}", n.Fix)
		case av.TurnRight:
			rt.Add("[turn] right direct {fix}", n.Fix)
		default:
			rt.Add("direct {fix}", n.Fix)
		}
	case NavDirectFixFromHold:
		rt.Add("cancel [the|] hold[ and|,] depart {fix} direct {fix}", n.Fix, n.SecondFix)
	case NavHold:
		if n.HoldLegLength != "" {
			rt.Add("hold "+n.HoldDirection+" of {fix}, "+n.HoldLegLength+" legs", n.Fix)
		} else {
			rt.Add("hold "+n.HoldDirection+" of {fix}", n.Fix)
		}
	case NavDepartFixDirect:
		rt.Add("depart {fix} direct {fix}", n.Fix, n.SecondFix)
	case NavDepartFixHeading:
		rt.Add("depart {fix} heading {hdg}", n.Fix, n.Heading)
	case NavCrossFixAt:
		n.renderCrossing(rt, "cross {fix}", n.Fix)
	case NavCrossDistanceFromFixAt:
		n.renderCrossing(rt, "cross {num} miles "+math.Compass(n.Direction.Heading())+" of {fix}",
			int(n.Distance), n.Fix)
	case NavCrossDME:
		n.renderCrossing(rt, "cross {num} DME", int(n.Distance))
	case NavInterceptRadial:
		rt.Add("[intercept|join] the {fix} {hdg} radial "+util.Select(n.Outbound, "outbound", "inbound"),
			n.Fix, n.Radial)
	case NavJoinAirway:
		rt.Add("[join|intercept] {airway}", n.Airway)
	case NavResumeSID:
		rt.Add("[resume|rejoin] the {sid} [departure|]", n.Procedure)
	case NavResumeSTAR:
		rt.Add("[resume|rejoin] the {star} [arrival|]", n.Procedure)
	case NavResumeOwnNav:
		rt.Add("[own navigation|resuming own navigation]")
	case NavAltitudeDiscretion:
		rt.Add("[altitude our discretion|VFR altitude our discretion|altitude our discretion, maintain VFR]")
	case NavProceedOnCourse:
		rt.Add("[on course|proceed on course|proceeding on course]")
	case NavExpectDirect:
		rt.Add("[expect direct|we'll expect direct|expecting direct] {fix}", n.Fix)
	case NavExpectResumeSID:
		n.renderExpectResume(rt, "{sid}")
	case NavExpectResumeSTAR:
		n.renderExpectResume(rt, "{star}")
	}
}

// renderExpectResume reads back an instruction to expect to resume the
// procedure, which proc formats, at n.Fix if it is given.
func (n NavigationIntent) renderExpectResume(rt *RadioTransmission, proc string) {
	if n.Fix != "" {
		rt.Add("[expect to resume|we'll expect to resume] the "+proc+" at {fix}", n.Procedure, n.Fix)
	} else {
		rt.Add("[expect to resume|we'll expect to resume] the "+proc, n.Procedure)
	}
}

// renderCrossing reads back where to cross and the altitude and speed to
// cross at as one phrase, without a pause between them.
func (n NavigationIntent) renderCrossing(rt *RadioTransmission, where string, args ...any) {
	if n.AltRestriction != nil {
		where += " {altrest}"
		args = append(args, n.AltRestriction)
	}
	if n.SpeedRestriction != nil {
		phrase, spdArgs := SpeedRestrictionPhrase(*n.SpeedRestriction)
		if n.AltRestriction != nil {
			where += " and"
		}
		where += " " + phrase
		args = append(args, spdArgs...)
	}
	rt.Add(where, args...)
}

///////////////////////////////////////////////////////////////////////////
// Approach Intents

type ApproachIntentType int

const (
	ApproachExpect ApproachIntentType = iota
	ApproachIntercept
	ApproachJoin // for non-ILS approaches
	ApproachAtFixCleared
	ApproachAtFixIntercept
	ApproachCancel
)

// ApproachIntent represents approach-related commands
type ApproachIntent struct {
	Type         ApproachIntentType
	ApproachName string // full name of the approach (e.g., "ILS Runway 22L")
	Fix          string // for AtFixCleared
	LAHSORunway  string // runway to hold short of (for LAHSO operations)
	HasLocalizer bool
	StraightIn   bool
}

func (a ApproachIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch a.Type {
	case ApproachExpect:
		suffix := " approach"
		if strings.Contains(strings.ToLower(a.ApproachName), "approach") {
			suffix = ""
		}
		rt.Add("[we'll expect the|expecting the|we'll plan for the] {appr}"+suffix, a.ApproachName)
		if a.LAHSORunway != "" {
			rt.Add("[and we'll hold short of|hold short of] runway {rwy}", a.LAHSORunway)
		}
	case ApproachIntercept:
		if a.HasLocalizer {
			rt.Add("[intercepting the localizer|joining the localizer]")
		} else {
			rt.Add("[intercepting the {appr} approach|intercepting {appr}]", a.ApproachName)
		}
	case ApproachJoin:
		rt.Add("[joining the {appr} approach course|joining {appr}]", a.ApproachName)
	case ApproachAtFixCleared:
		if a.StraightIn {
			rt.Add("at {fix} cleared straight in {appr}", a.Fix, a.ApproachName)
		} else {
			rt.Add("at {fix} cleared {appr}", a.Fix, a.ApproachName)
		}
		if a.LAHSORunway != "" {
			rt.Add("[and we'll hold short of|hold short of] runway {rwy}", a.LAHSORunway)
		}
	case ApproachAtFixIntercept:
		if a.HasLocalizer {
			rt.Add("[intercept at {fix}|at {fix} intercept the localizer|at {fix} join the localizer]", a.Fix)
		} else {
			rt.Add("[intercept at {fix}|at {fix} intercept the approach course|at {fix} join the approach course]", a.Fix)
		}
	case ApproachCancel:
		rt.Add("cancel approach clearance")
	}
}

// GoAroundIntent represents "go around" from the controller
type GoAroundIntent struct{}

func (GoAroundIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[going around|roger, going around]")
}

// ClearedApproachIntent represents approach clearance
type ClearedApproachIntent struct {
	Approach    string
	StraightIn  bool
	CancelHold  bool
	LAHSORunway string
}

func (c ClearedApproachIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	prefix := ""
	if c.CancelHold {
		prefix = "cancel [the|] hold, "
	}

	// Visual approaches include "approach" in the name (e.g. "visual approach runway 22L"),
	// so skip the trailing [approach|] to avoid "approach approach".
	suffix := " [approach|]"
	if strings.Contains(strings.ToLower(c.Approach), "approach") {
		suffix = ""
	}

	if c.StraightIn {
		rt.Add(prefix+"cleared straight in {appr}"+suffix, c.Approach)
	} else {
		rt.Add(prefix+"cleared {appr}"+suffix, c.Approach)
	}
	if c.LAHSORunway != "" {
		rt.Add("[and we'll hold short of|hold short of] runway {rwy}", c.LAHSORunway)
	}
}

///////////////////////////////////////////////////////////////////////////
// Procedure Intents

type ProcedureType int

const (
	ProcedureClimbViaSID ProcedureType = iota
	ProcedureDescendViaSTAR
)

// ProcedureIntent represents climb via SID / descend via STAR, with the
// altitude and speed the instruction excepted from the procedure, if any.
type ProcedureIntent struct {
	Type            ProcedureType
	Name            string // The SID or STAR, if the aircraft's route names one.
	ExceptAltitude  *float32
	ExceptSpeed     *SpeedIntent
	CurrentAltitude *float32 // Flags an accepted exception that reverses the procedure's altitude direction.
	Runway          string   // The STAR's runway transition, if one was named.
	Landing         string   // The direction of landing, if it named the runway transition.
}

func (p ProcedureIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch p.Type {
	case ProcedureClimbViaSID:
		if p.Name != "" {
			rt.Add("climb via the {sid} [departure|]", p.Name)
		} else {
			rt.Add("climbing via the departure")
		}
	case ProcedureDescendViaSTAR:
		if p.Name != "" {
			rt.Add("descend via the {star} [arrival|]", p.Name)
		} else {
			rt.Add("descending via the arrival")
		}
		if p.Landing != "" {
			rt.Add("landing " + p.Landing)
		} else if p.Runway != "" {
			rt.Add("runway {rwy} transition", p.Runway)
		}
	}

	switch {
	case p.ExceptAltitude != nil && p.ExceptSpeed != nil:
		rt.Add("except maintain {alt} and "+p.ExceptSpeed.exceptPhrase(), *p.ExceptAltitude, p.ExceptSpeed.Speed)
	case p.ExceptAltitude != nil:
		rt.Add("except maintain {alt}", *p.ExceptAltitude)
	case p.ExceptSpeed != nil:
		rt.Add("except maintain "+p.ExceptSpeed.exceptPhrase(), p.ExceptSpeed.Speed)
	}
	if p.CurrentAltitude != nil {
		if p.Type == ProcedureClimbViaSID {
			rt.Add("okay, but we're [up at|at] {alt} currently", *p.CurrentAltitude)
		} else {
			rt.Add("okay, but we're [down at|at] {alt} currently", *p.CurrentAltitude)
		}
	}
}

// exceptPhrase returns the speed as it is read back after "except maintain"
// in a climb via SID or descend via STAR instruction.
func (s SpeedIntent) exceptPhrase() string {
	switch s.Type {
	case SpeedAtOrAbove:
		return "{airspeed} or greater"
	case SpeedAtOrBelow:
		return "{airspeed} or less"
	default:
		return "{airspeed}"
	}
}

// SpeedRestrictionPhrase returns the phrase and its arguments for a speed
// to cross a fix at: "at {spd}", "at {mach} or greater", and so forth.
func SpeedRestrictionPhrase(sr av.SpeedRestriction) (string, []any) {
	lo := av.Airspeed{Value: sr.Range[0], IsMach: sr.IsMach}
	hi := av.Airspeed{Value: sr.Range[1], IsMach: sr.IsMach}
	switch {
	case lo == hi:
		return "at {airspeed}", []any{lo}
	case sr.Range[1] == av.MaxRestrictionSpeed:
		return "at {airspeed} or greater", []any{lo}
	case sr.Range[0] == 0:
		return "at {airspeed} or less", []any{hi}
	default:
		return "between {airspeed} and {airspeed}", []any{lo, hi}
	}
}

///////////////////////////////////////////////////////////////////////////
// Contact Intents

type ContactType int

const (
	ContactController ContactType = iota
	ContactGoodbye
	ContactRadarTerminated
)

// ContactIntent represents contact/handoff commands
type ContactIntent struct {
	Type         ContactType
	ToController *av.Controller // the controller being contacted
	Frequency    av.Frequency
	IsDeparture  bool   // affects rendering (departure vs approach controller)
	AtFix        string // the fix at which to change frequency, if not now
}

func (c ContactIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	if c.AtFix != "" {
		switch {
		case c.Type != ContactController:
			rt.Add("[we'll switch at|switching at] {fix}", c.AtFix)
		case c.IsDeparture:
			rt.Add("[contact|over to|] {dctrl} on {freq} at {fix}", c.ToController, c.Frequency, c.AtFix)
		default:
			rt.Add("[contact|over to|] {actrl} on {freq} at {fix}", c.ToController, c.Frequency, c.AtFix)
		}
		return
	}
	switch c.Type {
	case ContactController:
		if c.IsDeparture {
			rt.Add("[contact|over to|] {dctrl} on {freq}, [good day|seeya|]", c.ToController, c.Frequency)
		} else {
			rt.Add("[contact|over to|] {actrl} on {freq}, [good day|seeya|]", c.ToController, c.Frequency)
		}
	case ContactGoodbye:
		rt.Add("[goodbye|seeya]")
	case ContactRadarTerminated:
		rt.Add("[radar services terminated, seeya|radar services terminated, squawk VFR]")
	}
}

///////////////////////////////////////////////////////////////////////////
// Transponder Intents

type TransponderType int

// TransponderIntent represents squawk/ident/mode commands
type TransponderIntent struct {
	Code  *av.Squawk
	Mode  *av.TransponderMode
	Ident bool
}

func (t TransponderIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	if t.Ident && t.Code == nil && t.Mode == nil {
		rt.Add("ident")
		return
	}

	if t.Code != nil {
		if t.Ident {
			rt.Add("squawk {beacon}[ and|,] ident", *t.Code)
		} else {
			rt.Add("squawk {beacon}", *t.Code)
		}
	}
	if t.Mode != nil {
		if t.Ident && t.Code == nil {
			rt.Add("squawk " + t.Mode.String() + "[ and|,] ident")
		} else {
			rt.Add("squawk " + t.Mode.String())
		}
	}
}

///////////////////////////////////////////////////////////////////////////
// Special Intents

// ContactTowerIntent represents contact tower command.
// Frequency is optional (zero means "not given"); when set, the pilot
// readback sometimes includes the tower frequency.
type ContactTowerIntent struct {
	Frequency av.Frequency
	AtFix     string // the fix at which to change frequency, if not now
}

func (c ContactTowerIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	if c.AtFix != "" {
		if c.Frequency != 0 {
			rt.Add("[tower {freq} at {fix}|contact tower {freq} at {fix}]", c.Frequency, c.AtFix)
		} else {
			rt.Add("[contact|over to|] tower at {fix}", c.AtFix)
		}
		return
	}
	if c.Frequency != 0 {
		rt.Add("[tower {freq}|over to tower {freq}|contact tower {freq}|tower|over to tower]", c.Frequency)
	} else {
		rt.Add("[contact|over to|] tower")
	}
}

// ATISIntent represents the pilot's acknowledgment of the ATIS letter.
type ATISIntent struct {
	Letter string
}

func (a ATISIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[we'll pick up {ch}|we'll get {ch}]", a.Letter)
}

///////////////////////////////////////////////////////////////////////////
// Traffic Advisory Intent

// TrafficAdvisoryResponse represents the pilot's response to a traffic advisory
type TrafficAdvisoryResponse int

const (
	TrafficResponseIMC          TrafficAdvisoryResponse = iota // In IMC, can't see traffic
	TrafficResponseLooking                                     // No traffic visible, will look
	TrafficResponseTrafficSeen                                 // Traffic is in sight
	TrafficResponseAcknowledged                                // Other traffic is maintaining visual separation
	TrafficResponseWhereWasIt                                  // Pilot asks the controller to repeat the traffic call
)

// TrafficAdvisoryIntent represents a pilot's response to a traffic advisory
type TrafficAdvisoryIntent struct {
	Response               TrafficAdvisoryResponse
	WillMaintainSeparation bool // If true, add "will maintain visual separation"
}

func (t TrafficAdvisoryIntent) String() string {
	wm := util.Select(t.WillMaintainSeparation, " + will maintain separation", "")
	switch t.Response {
	case TrafficResponseIMC:
		return "IMC" + wm
	case TrafficResponseLooking:
		return "Looking" + wm
	case TrafficResponseTrafficSeen:
		return "TrafficSeen" + wm
	case TrafficResponseAcknowledged:
		return "Acknowledged" + wm
	case TrafficResponseWhereWasIt:
		return "WhereWasIt" + wm
	default:
		return "(invalid)"
	}
}

func (t TrafficAdvisoryIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch t.Response {
	case TrafficResponseIMC:
		rt.Add("[we're in IMC|we're IMC|in the clouds|IMC]")
	case TrafficResponseLooking:
		rt.Add("[looking|we're looking|looking for traffic|we'll keep an eye out]")
	case TrafficResponseTrafficSeen:
		if t.WillMaintainSeparation {
			rt.Add("[we have the traffic, will maintain visual separation|traffic in sight, we'll maintain visual|we see the traffic, will maintain visual separation]")
		} else {
			rt.Add("[we have the traffic|traffic in sight|we see the traffic|got the traffic]")
		}
	case TrafficResponseAcknowledged:
		// The other aircraft has us in sight, so there is nothing to look for.
		if rt.Type == RadioTransmissionReadback {
			rt.Type = RadioTransmissionNoId
		}
		rt.Add("[roger|copy the traffic|copy traffic]")
	case TrafficResponseWhereWasIt:
		rt.Add("[where was that traffic|where was the traffic|where was that traffic again|say again on the traffic]")
	}
}

// VisualSeparationIntent represents a pilot's acknowledgment of visual separation responsibility
type VisualSeparationIntent struct{}

func (v VisualSeparationIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[will maintain visual separation|we'll maintain visual separation|maintaining visual separation|visual separation]")
}

// VFRIntent is the readback of an instruction to maintain VFR, at an
// altitude if Altitude is non-zero.
type VFRIntent struct {
	Altitude  float32
	AtOrBelow bool
}

func (v VFRIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch {
	case v.Altitude == 0:
		rt.Add("[maintain VFR|maintaining VFR]")
	case v.AtOrBelow:
		rt.Add("[VFR at or below|maintain VFR at or below] {alt}", v.Altitude)
	default:
		rt.Add("[VFR at|maintain VFR at] {alt}", v.Altitude)
	}
}

// RogerIntent is a pilot's acknowledgment of information that asks
// nothing of them.
type RogerIntent struct{}

func (RogerIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("roger")
}

// SayCallsignIntent is a pilot's answer to "say callsign": the readback's
// callsign says it.
type SayCallsignIntent struct{}

func (SayCallsignIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[that was|this is|it's]")
}

// AircraftTypeIntent is a pilot's answer to "say aircraft type".
type AircraftTypeIntent struct {
	AircraftType string
}

func (a AircraftTypeIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[we're {anactype}|{actype}]", a.AircraftType)
}

// ApproachRequestIntent is a pilot's answer to "say approach request":
// the full name of the approach they would like, or "" if they have no
// preference.
type ApproachRequestIntent struct {
	Approach string
}

func (a ApproachRequestIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	if a.Approach == "" {
		rt.Add("[no preference|whatever you've got]")
		return
	}
	suffix := " approach"
	if strings.Contains(strings.ToLower(a.Approach), "approach") {
		suffix = ""
	}
	rt.Add("[we'd like the|requesting the|we'll take the] {appr}"+suffix, a.Approach)
}

// EstablishedIntent is a pilot's response to "report established", or
// their report once they are: Localizer says whether the approach has
// one, and Final whether it has a final approach course to name.
type EstablishedIntent struct {
	Established bool
	Localizer   bool
	Final       bool
}

func (e EstablishedIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch {
	case !e.Established:
		rt.Add("[wilco|will report established|we'll report established]")
	case e.Localizer:
		rt.Add("[established|established on the localizer]")
	case e.Final:
		rt.Add("[established|established on the final approach course]")
	default:
		rt.Add("established")
	}
}

// CautionWakeTurbulenceIntent represents a pilot's acknowledgment of a wake turbulence advisory.
type CautionWakeTurbulenceIntent struct{}

func (c CautionWakeTurbulenceIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[roger|copy the wake]")
}

///////////////////////////////////////////////////////////////////////////
// SayAgain Intent

// SayAgainCommandType identifies which type of command the pilot is asking to be repeated.
type SayAgainCommandType int

const (
	SayAgainHeading SayAgainCommandType = iota
	SayAgainAltitude
	SayAgainSpeed
	SayAgainApproach
	SayAgainTurn
	SayAgainSquawk
	SayAgainFix
	SayAgainAirway
)

// SayAgainIntent represents a pilot requesting the controller repeat part of a clearance.
// This is used when STT successfully identifies a command keyword but fails to parse
// the associated value (e.g., "fly heading blark bling five").
type SayAgainIntent struct {
	CommandType SayAgainCommandType
}

func (s SayAgainIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch s.CommandType {
	case SayAgainHeading:
		rt.Add("[say again on that heading|what was that heading again|sorry, you got blocked on the heading|missed the heading, say again]")
	case SayAgainAltitude:
		rt.Add("[say again on that altitude|what was that altitude again|sorry, you got blocked on the altitude|missed the altitude, say again]")
	case SayAgainSpeed:
		rt.Add("[say again on that speed|what was that speed again|sorry, you got blocked on the speed|missed the speed, say again]")
	case SayAgainApproach:
		rt.Add("[say again on that approach|what approach was that again|sorry, you got blocked on the approach|missed the approach, say again]")
	case SayAgainTurn:
		rt.Add("[say again on that turn|what was that turn again|sorry, you got blocked on the turn|missed the turn, say again]")
	case SayAgainSquawk:
		rt.Add("[say again on that squawk|what was that squawk again|sorry, you got blocked on the squawk|missed the squawk code, say again]")
	case SayAgainFix:
		// The decoder asks for a fix again when what was said is none of
		// the fixes on the aircraft's route, so the pilot may say so.
		rt.Add("[say again on that fix|what fix was that again|sorry, you got blocked on the fix|missed the fix, say again|" +
			"say again the fix, we don't have that one on our route|that fix isn't on our route, say again]")
	case SayAgainAirway:
		rt.Add("[say again on that airway|what airway was that again|sorry, you got blocked on the airway|missed the airway, say again]")
	}
}

///////////////////////////////////////////////////////////////////////////
// MixUp Intent

// MixUpIntent represents pilot confusion about who was addressed
type MixUpIntent struct {
	Callsign    av.ADSBCallsign
	IsEmergency bool
}

func (m MixUpIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Type = RadioTransmissionMixUp
	csArg := CallsignArg{
		Callsign:           m.Callsign,
		IsEmergency:        m.IsEmergency,
		AlwaysFullCallsign: true,
	}
	rt.Add("sorry, was that for {callsign}?", csArg)
}

///////////////////////////////////////////////////////////////////////////
// LookForFieldIntent

// LookForFieldIntent represents a pilot's response to an AP (airport advisory) command.
type LookForFieldIntent int

const (
	LookForFieldLooking LookForFieldIntent = iota
	LookForFieldLookingIMC
	LookForFieldLookingObscured
	LookForFieldFound
)

func (f LookForFieldIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch f {
	case LookForFieldLooking:
		rt.Add("[looking|looking for it]")
	case LookForFieldLookingIMC:
		rt.Add("[we're in the clouds|we're IMC|we don't have the field]")
	case LookForFieldLookingObscured:
		rt.Add("[looking, it's pretty hazy|looking, visibility is pretty bad]")
	case LookForFieldFound:
		rt.Add("[field in sight|we have the field|airport in sight|in sight]")
	}
}

///////////////////////////////////////////////////////////////////////////
// ReportingPointIntent

// ReportingPointResponse represents a pilot's response to an RP (reporting
// point advisory) command.
type ReportingPointResponse int

const (
	ReportingPointLooking ReportingPointResponse = iota
	ReportingPointLookingIMC
	ReportingPointLookingObscured
	ReportingPointInSight
)

// ReportingPointIntent represents a pilot's response to an RP command.
type ReportingPointIntent struct {
	Response ReportingPointResponse
	// Names are the names the pilot may use for the reporting point when
	// reporting it in sight.
	Names []string
}

func (i ReportingPointIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch i.Response {
	case ReportingPointLooking:
		rt.Add("[looking|looking for it]")
	case ReportingPointLookingIMC:
		rt.Add("[we're in the clouds|we're IMC]")
	case ReportingPointLookingObscured:
		rt.Add("[looking, it's pretty hazy|looking, visibility is pretty bad]")
	case ReportingPointInSight:
		rt.Add("[in sight|{rp} in sight]", rand.SampleSlice(r, i.Names))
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
