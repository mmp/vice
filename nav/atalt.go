// nav/atalt.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"fmt"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// Instructions to start on leaving or reaching an altitude: "leaving
// 5,000, turn right heading 010", "reaching 10,000, increase speed to 300".

// atAltitudeMargin is how close, in feet, the aircraft can be to an
// altitude when it is told to start an instruction there for the pilot to
// start it at once.
const atAltitudeMargin = 100

// AltitudeTrigger is when an instruction given ahead of time starts: once
// the aircraft leaves Altitude, if Leaving is set, or else once it reaches
// it. The aircraft passes Altitude on its way up if Climbing is set and on
// its way down otherwise.
type AltitudeTrigger struct {
	Altitude float32
	Leaving  bool
	Climbing bool
}

func (t AltitudeTrigger) String() string {
	return util.Select(t.Leaving, "Leaving ", "Reaching ") + av.FormatAltitude(t.Altitude)
}

// Due reports whether an aircraft at alt starts the instruction.
func (t AltitudeTrigger) Due(alt float32) bool {
	// How far the aircraft is past Altitude in the direction it is going.
	past := util.Select(t.Climbing, alt-t.Altitude, t.Altitude-alt)
	return util.Select(t.Leaving, past > 0, past >= 0)
}

// MakeAltitudeTrigger returns the trigger for an instruction to start on
// leaving alt, if leaving is set, or else on reaching it. now is set if the
// aircraft is all but at an altitude it is to reach, or has just left one
// it is to leave, so that the instruction starts as if it was given alone.
// refusal is the pilot's answer if the aircraft's altitude instructions do
// not take it there.
func (nav *Nav) MakeAltitudeTrigger(alt float32, leaving bool) (t AltitudeTrigger, now bool, refusal speech.CommandIntent) {
	cur := nav.FlightState.Altitude
	near := math.Abs(cur-alt) <= atAltitudeMargin
	if near && !leaving {
		return AltitudeTrigger{}, true, nil
	}

	target, ok := nav.clearedAltitude()
	moving := ok && math.Abs(target-cur) > atAltitudeMargin
	t = AltitudeTrigger{Altitude: alt, Leaving: leaving, Climbing: target > cur}
	if near && moving && t.Due(cur) && t.Due(target) {
		return AltitudeTrigger{}, true, nil
	}
	if !moving || t.Due(cur) || !t.Due(target) {
		np := speech.NotPassingAltitudeIntent{Altitude: alt, Current: math.Round(cur/100) * 100}
		if moving {
			np.Target = &target
		}
		return AltitudeTrigger{}, false, np
	}
	return t, false, nil
}

// Reaches reports whether the aircraft's altitude instructions still take
// it to t. An altitude that stops short of it, or that turns the aircraft
// around, means that it never gets there.
func (nav *Nav) Reaches(t AltitudeTrigger) bool {
	target, ok := nav.clearedAltitude()
	return ok && t.Due(target)
}

// clearedAltitude returns the altitude that the aircraft's instructions
// take it to in the end: one assigned, even if the pilot has yet to act on
// it, or else the one it is cleared to as it flies its route's
// restrictions. It returns false if it has neither.
func (nav *Nav) clearedAltitude() (float32, bool) {
	if a, ok := nav.AssignedAltitude(); ok {
		return a, true
	}
	if as := nav.Altitude.AfterSpeed; as != nil {
		return as.Altitude, true
	}
	if c := nav.Altitude.Cleared; c != nil {
		return c.Altitude, true
	}
	return 0, false
}

// levelAtClearedAltitude reports whether the aircraft has gotten to the
// altitude its instructions take it to, or has none.
func (nav *Nav) levelAtClearedAltitude() bool {
	target, ok := nav.clearedAltitude()
	return !ok || math.Abs(nav.FlightState.Altitude-target) <= atAltitudeMargin
}

// startAtAltitude starts the instructions whose altitude the aircraft has
// come to and drops the ones whose altitude it no longer goes to. The pilot
// has been waiting for the altitude, so a heading or direct-to takes effect
// without the usual delay.
func (nav *Nav) startAtAltitude(temp av.Temperature, simTime Time) {
	alt := nav.FlightState.Altitude
	if a := nav.LateralAtAltitude; a != nil {
		if a.Trigger.Due(alt) {
			nav.LateralAtAltitude = nil
			nav.startLateral(a.Lateral, simTime, 0)
			if dh := nav.DeferredNavHeading; dh != nil {
				dh.Time = simTime
			}
		} else if !nav.Reaches(a.Trigger) {
			nav.LateralAtAltitude = nil
		}
	}
	if a := nav.Speed.AtAltitude; a != nil {
		// A Mach number waits for the altitudes it is flown at.
		mach := a.Speed.Restriction != nil && a.Speed.Restriction.IsMach
		if a.Trigger.Due(alt) && (!mach || nav.machTransition()) {
			// A speed the aircraft can't fly yet may become one it can
			// as it climbs or descends further.
			if _, unable := nav.startSpeed(a.Speed, temp).(speech.Refusal); !unable || nav.levelAtClearedAltitude() {
				nav.Speed.AtAltitude = nil
			}
		} else if !nav.Reaches(a.Trigger) || mach && !nav.fliesMachAfter(a.Trigger) {
			nav.Speed.AtAltitude = nil
		}
	}
}

///////////////////////////////////////////////////////////////////////////
// Headings, turns, and direct-tos

// LateralAtAltitude is a heading, turn, or direct-to that starts at an
// altitude.
type LateralAtAltitude struct {
	Trigger AltitudeTrigger
	Lateral LateralInstruction
}

// LateralInstruction is a heading, the present heading, a turn by degrees,
// or a direct-to.
type LateralInstruction struct {
	Heading math.MagneticHeading // for a heading
	Present bool                 // for the present heading
	Degrees int                  // for a turn by degrees in the direction Turn
	Fix     string               // for a direct-to
	Turn    av.TurnDirection
}

func (li LateralInstruction) String() string {
	turn := util.Select(li.Turn == av.TurnClosest, "", li.Turn.String()+" ")
	switch {
	case li.Fix != "":
		return turn + "direct " + li.Fix
	case li.Present:
		return "fly present heading"
	case li.Degrees != 0:
		return fmt.Sprintf("turn %d degrees %s", li.Degrees, li.Turn)
	default:
		return turn + fmt.Sprintf("heading %03d", int(li.Heading))
	}
}

// AssignLateralAtAltitude gives the aircraft a heading, turn, or direct-to
// to start when it leaves alt, if leaving is set, or else when it reaches
// alt.
func (nav *Nav) AssignLateralAtAltitude(alt float32, leaving bool, li LateralInstruction, simTime Time,
	delayReduction time.Duration) speech.CommandIntent {
	defer nav.record("AssignLateralAtAltitude", alt, leaving, li, simTime, delayReduction)()

	instruction := nav.lateralReadback(li)
	if _, unable := instruction.(speech.Refusal); unable {
		return instruction
	}
	t, now, refusal := nav.MakeAltitudeTrigger(alt, leaving)
	if now {
		return nav.startLateral(li, simTime, delayReduction)
	} else if refusal != nil {
		return refusal
	}
	nav.LateralAtAltitude = &LateralAtAltitude{Trigger: t, Lateral: li}
	return speech.AtAltitudeIntent{Altitude: alt, Leaving: leaving, Instruction: instruction}
}

// departureTurnHeight is how far above the field, in feet, a departure
// climbs before it starts a turn it was given before takeoff.
const departureTurnHeight = 400

// onGroundToDepart reports whether the aircraft is a departure that has yet
// to lift off. A heading, turn, or direct-to it is given is for after
// takeoff.
func (nav *Nav) onGroundToDepart() bool {
	return nav.FlightState.InitialDepartureClimb && !nav.IsAirborne()
}

// assignLateralOnDeparture gives an aircraft that has yet to take off a
// heading, turn, or direct-to to start once it has climbed
// departureTurnHeight above the field: "on departure, fly heading 120".
func (nav *Nav) assignLateralOnDeparture(li LateralInstruction) speech.CommandIntent {
	instruction := nav.lateralReadback(li)
	if _, unable := instruction.(speech.Refusal); unable {
		return instruction
	}
	nav.LateralAtAltitude = &LateralAtAltitude{
		Trigger: AltitudeTrigger{
			Altitude: nav.FlightState.DepartureAirportElevation + departureTurnHeight,
			Climbing: true,
		},
		Lateral: li,
	}
	return instruction
}

// lateralReadback returns the pilot's readback of li, or their answer if
// they are unable to follow it.
func (nav *Nav) lateralReadback(li LateralInstruction) speech.CommandIntent {
	switch {
	case li.Fix != "":
		if _, _, err := nav.directFixWaypoints(li.Fix); err != nil {
			return unableDirectFix(li.Fix, err)
		}
		return speech.NavigationIntent{Type: speech.NavDirectFix, Fix: li.Fix, Turn: li.Turn}
	case li.Present:
		return speech.HeadingIntent{Type: speech.HeadingPresent}
	case li.Degrees != 0:
		return speech.HeadingIntent{
			Type:    util.Select(li.Turn == av.TurnLeft, speech.HeadingTurnLeft, speech.HeadingTurnRight),
			Degrees: li.Degrees,
		}
	default:
		if unable := unableHeading(li.Heading); unable != nil {
			return unable
		}
		return speech.HeadingIntent{Heading: li.Heading, Type: speech.HeadingAssign, Turn: speech.HeadingTurnFor(li.Turn)}
	}
}

// startLateral has the pilot follow li, after the usual delay less
// delayReduction.
func (nav *Nav) startLateral(li LateralInstruction, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	switch {
	case li.Fix != "":
		return nav.DirectFix(li.Fix, li.Turn, simTime, delayReduction)
	case li.Present:
		return nav.FlyPresentHeading(simTime, delayReduction)
	case li.Degrees != 0:
		return nav.TurnDegrees(li.Degrees, li.Turn, simTime, delayReduction)
	default:
		return nav.AssignHeading(li.Heading, li.Turn, simTime, delayReduction)
	}
}

///////////////////////////////////////////////////////////////////////////
// Speeds

// SpeedAtAltitude is a speed instruction that starts at an altitude.
type SpeedAtAltitude struct {
	Trigger AltitudeTrigger
	Speed   SpeedInstruction
}

// SpeedInstruction is a speed or Mach number to fly, Restriction, or if
// that is nil, an instruction with no value: Type is SpeedCancel,
// SpeedResumePublished, SpeedSlowestPractical, or SpeedMaximumForward.
type SpeedInstruction struct {
	Restriction *av.SpeedRestriction
	Type        speech.SpeedType
}

func (si SpeedInstruction) String() string {
	switch {
	case si.Restriction != nil:
		return "maintain " + si.Restriction.String()
	case si.Type == speech.SpeedResumePublished:
		return "resume published speed"
	case si.Type == speech.SpeedSlowestPractical:
		return "maintain slowest practical speed"
	case si.Type == speech.SpeedMaximumForward:
		return "maintain maximum forward speed"
	default:
		return "cancel speed restrictions"
	}
}

// readback returns the pilot's readback of si.
func (si SpeedInstruction) readback() speech.SpeedIntent {
	sr := si.Restriction
	if sr == nil {
		return speech.SpeedIntent{Type: si.Type}
	}
	if _, exact := sr.ExactValue(); !exact {
		return rangeSpeedIntent(sr)
	}
	return speech.SpeedIntent{Speed: sr.Speed(), Type: speech.SpeedAssign}
}

// AssignSpeedAtAltitude gives the aircraft a speed instruction to start
// when it leaves alt, if leaving is set, or else when it reaches alt. temp
// is the temperature at the aircraft.
func (nav *Nav) AssignSpeedAtAltitude(alt float32, leaving bool, si SpeedInstruction, temp av.Temperature) speech.CommandIntent {
	defer nav.record("AssignSpeedAtAltitude", alt, leaving, si, temp)()

	t, now, refusal := nav.MakeAltitudeTrigger(alt, leaving)
	if now {
		return nav.startSpeed(si, temp)
	} else if refusal != nil {
		return refusal
	}
	if sr := si.Restriction; sr != nil && sr.IsMach {
		// The aircraft's limits at the altitudes where it will fly the
		// Mach number are not known yet, but its type's maximum is.
		if !nav.fliesMachAfter(t) {
			return speech.MakeUnableIntent("unable. we won't be at mach transition altitude")
		} else if maxMach := nav.Perf.Speed.MaxMach; maxMach != 0 && sr.Range[0] > maxMach {
			return speech.MakeUnableIntent("unable. Our maximum mach is {mach}", maxMach)
		}
	} else if sr != nil {
		if intent, ok := nav.checkAssignedSpeed(sr, temp); !ok {
			return intent
		}
	}
	nav.Speed.AtAltitude = &SpeedAtAltitude{Trigger: t, Speed: si}
	return speech.AtAltitudeIntent{Altitude: alt, Leaving: leaving, Instruction: si.readback()}
}

// fliesMachAfter reports whether a jet will be at an altitude where it
// flies a Mach number when t is due or after.
func (nav *Nav) fliesMachAfter(t AltitudeTrigger) bool {
	target, _ := nav.clearedAltitude()
	return nav.Perf.Engine.AircraftType == "J" && max(t.Altitude, target) >= av.MachTransitionAltitude
}

// startSpeed has the pilot follow si.
func (nav *Nav) startSpeed(si SpeedInstruction, temp av.Temperature) speech.CommandIntent {
	switch {
	case si.Restriction != nil:
		sr := *si.Restriction
		return nav.AssignSpeed(&sr, false, temp)
	case si.Type == speech.SpeedResumePublished:
		return nav.ResumePublishedSpeed()
	case si.Type == speech.SpeedSlowestPractical:
		return nav.MaintainSlowestPractical()
	case si.Type == speech.SpeedMaximumForward:
		return nav.MaintainMaximumForward()
	default:
		return nav.AssignSpeed(nil, false, temp)
	}
}
