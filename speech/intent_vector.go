// speech/intent_vector.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"fmt"

	av "github.com/mmp/vice/aviation"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
)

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
