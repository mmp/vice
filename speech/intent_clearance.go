// speech/intent_clearance.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"strings"

	av "github.com/mmp/vice/aviation"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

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

// VisualApproachToAirport is how a pilot names a visual approach to an
// airport without an operating tower. ATC clears it to the airport, not to
// a runway (7110.65 7-4-3c4), so the pilot says no runway.
const VisualApproachToAirport = "[visual approach|visual]"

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
	ToAirport    bool   // a visual approach to the airport; see VisualApproachToAirport
	Fix          string // for AtFixCleared
	LAHSORunway  string // runway to hold short of (for LAHSO operations)
	HasLocalizer bool
	StraightIn   bool
}

func (a ApproachIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch a.Type {
	case ApproachExpect:
		if a.ToAirport {
			rt.Add("[we'll expect the|expecting the|we'll plan for the] " + VisualApproachToAirport)
		} else {
			suffix := " approach"
			if strings.Contains(strings.ToLower(a.ApproachName), "approach") {
				suffix = ""
			}
			rt.Add("[we'll expect the|expecting the|we'll plan for the] {appr}"+suffix, a.ApproachName)
		}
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

// ExpectRunwayIntent is the readback of the runway the pilot was told to
// expect.
type ExpectRunwayIntent struct {
	Runway string
}

func (e ExpectRunwayIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[runway {rwy}|{rwy}|we'll expect runway {rwy}|expecting runway {rwy}]", e.Runway)
}

// GoAroundIntent represents "go around" from the controller
type GoAroundIntent struct{}

func (GoAroundIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[going around|roger, going around]")
}

// ClearedApproachIntent represents approach clearance
type ClearedApproachIntent struct {
	Approach    string
	ToAirport   bool // a visual approach to the airport; see VisualApproachToAirport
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
	appr, args := "{appr} [approach|]", []any{c.Approach}
	if c.ToAirport {
		appr, args = VisualApproachToAirport, nil
	} else if strings.Contains(strings.ToLower(c.Approach), "approach") {
		appr = "{appr}"
	}

	if c.StraightIn {
		rt.Add(prefix+"cleared straight in "+appr, args...)
	} else {
		rt.Add(prefix+"cleared "+appr, args...)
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

///////////////////////////////////////////////////////////////////////////
// Contact Intents

type ContactType int

const (
	ContactController ContactType = iota
	ContactGoodbye
	ContactRadarTerminated
	ContactAdvisory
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
	case ContactAdvisory:
		rt.Add("[change to advisory|over to advisory|going to advisory frequency][, good day|, seeya|]")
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
