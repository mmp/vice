// sim/commands.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

func (s *Sim) AssignAltitude(tcw TCW, callsign av.ADSBCallsign, altitude int, afterSpeed bool, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AssignAltitude(altitude, afterSpeed, s.State.SimTime, delayReduction)
		})
}

// AssignAltitudeAtDiscretion assigns an altitude to climb or descend to at
// the pilot's discretion, from after if it is non-zero and from the present
// altitude otherwise. Altitudes are in feet. afterSpeed is set when the
// altitude follows a speed instruction, as for AssignAltitude.
func (s *Sim) AssignAltitudeAtDiscretion(tcw TCW, callsign av.ADSBCallsign, altitude, after int, afterSpeed bool,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AssignAltitudeAtDiscretion(altitude, after, afterSpeed, s.State.SimTime, delayReduction)
		})
}

// AssignAltitudeBeforeClearance assigns an altitude given in the same
// transmission as an approach clearance (nav.AssignAltitudeBeforeClearance).
func (s *Sim) AssignAltitudeBeforeClearance(tcw TCW, callsign av.ADSBCallsign, altitude int,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.Nav.AssignAltitudeBeforeClearance(float32(altitude), s.State.SimTime.NavTime(), delayReduction)
		})
}

type HeadingArgs struct {
	TCW            TCW
	ADSBCallsign   av.ADSBCallsign
	Heading        int
	Present        bool
	Runway         bool
	LeftDegrees    int
	RightDegrees   int
	Turn           av.TurnDirection
	ToJoin         bool
	DelayReduction time.Duration
}

func (s *Sim) AssignHeading(hdg *HeadingArgs) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(hdg.TCW, hdg.ADSBCallsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if hdg.Present {
				return ac.FlyPresentHeading(s.State.SimTime, hdg.DelayReduction)
			} else if hdg.Runway {
				return ac.FlyRunwayHeading(s.State.SimTime, hdg.DelayReduction)
			} else if hdg.ToJoin {
				return ac.AssignHeadingToJoin(hdg.Heading, hdg.Turn, s.State.SimTime, hdg.DelayReduction)
			} else if hdg.LeftDegrees != 0 {
				return ac.TurnDegrees(hdg.LeftDegrees, av.TurnLeft, s.State.SimTime, hdg.DelayReduction)
			} else if hdg.RightDegrees != 0 {
				return ac.TurnDegrees(hdg.RightDegrees, av.TurnRight, s.State.SimTime, hdg.DelayReduction)
			} else {
				return ac.AssignHeading(hdg.Heading, hdg.Turn, s.State.SimTime, hdg.DelayReduction)
			}
		})
}

// temperatureAt returns the temperature at the aircraft's current position.
func (s *Sim) temperatureAt(ac *Aircraft) av.Temperature {
	return s.wxModel.Lookup(ac.Nav.FlightState.Position, ac.Nav.FlightState.Altitude, s.State.SimTime.Time()).Temperature()
}

func (s *Sim) AssignSpeed(tcw TCW, callsign av.ADSBCallsign, sr *av.SpeedRestriction, afterAltitude bool) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AssignSpeed(sr, afterAltitude, s.temperatureAt(ac))
		})
}

// AssignSpeedChange has the aircraft change its speed by delta knots,
// after its altitude change if afterAltitude.
func (s *Sim) AssignSpeedChange(tcw TCW, callsign av.ADSBCallsign, delta int, afterAltitude bool) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AssignSpeedChange(delta, afterAltitude, s.temperatureAt(ac))
		})
}

// ResumePublishedSpeed ends the controller's speed instructions to the
// aircraft so that the published speeds of its route apply.
func (s *Sim) ResumePublishedSpeed(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ResumePublishedSpeed()
		})
}

func (s *Sim) AssignSpeedUntil(tcw TCW, callsign av.ADSBCallsign, sr *av.SpeedRestriction, until *speech.SpeedUntil) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AssignSpeedUntil(sr, until, s.temperatureAt(ac))
		})
}

func (s *Sim) AssignCompoundSpeed(tcw TCW, callsign av.ADSBCallsign, segments []speech.CompoundSpeedSegment) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AssignCompoundSpeed(segments, s.temperatureAt(ac))
		})
}

func (s *Sim) MaintainSlowestPractical(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.MaintainSlowestPractical()
		})
}

func (s *Sim) MaintainMaximumForward(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.MaintainMaximumForward()
		})
}

func (s *Sim) MaintainPresentSpeed(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.MaintainPresentSpeed()
		})
}

func (s *Sim) SaySpeed(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			arrivalMETAR := s.State.METAR[ac.ArrivalAirport]
			return ac.SaySpeed(s.wxModel, s.State.SimTime, &arrivalMETAR, s.bravoAirspace)
		})
}

func (s *Sim) SayIndicatedSpeed(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			arrivalMETAR := s.State.METAR[ac.ArrivalAirport]
			return ac.SayIndicatedSpeed(s.wxModel, s.State.SimTime, &arrivalMETAR, s.bravoAirspace)
		})
}

func (s *Sim) SayMach(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.SayMach()
		})
}

func (s *Sim) SayAltitude(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.SayAltitude()
		})
}

func (s *Sim) SayHeading(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.SayHeading()
		})
}

func (s *Sim) ExpediteDescent(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ExpediteDescent()
		})
}

func (s *Sim) ExpediteClimb(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ExpediteClimb()
		})
}

func (s *Sim) ExpediteDescentThrough(tcw TCW, callsign av.ADSBCallsign, alt float32) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ExpediteDescentThrough(alt)
		})
}

func (s *Sim) ExpediteClimbThrough(tcw TCW, callsign av.ADSBCallsign, alt float32) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ExpediteClimbThrough(alt)
		})
}

func (s *Sim) GoodRateDescent(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.GoodRateDescent()
		})
}

func (s *Sim) GoodRateClimb(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.GoodRateClimb()
		})
}

func (s *Sim) GoodRateThrough(tcw TCW, callsign av.ADSBCallsign, alt float32) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.GoodRateThrough(alt)
		})
}

func (s *Sim) ExpectDirect(tcw TCW, callsign av.ADSBCallsign, fix string) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ExpectDirect(fix)
		})
}

func (s *Sim) DirectFix(tcw TCW, callsign av.ADSBCallsign, fix string, turn av.TurnDirection, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.DirectFix(fix, turn, s.State.SimTime, delayReduction)
		})
}

// DirectFixWhenAble handles "fly heading hdg, when able proceed direct fix",
// with the turn to the heading given by hdgTurn and the one to the fix by
// turn.
func (s *Sim) DirectFixWhenAble(tcw TCW, callsign av.ADSBCallsign, hdg int, hdgTurn av.TurnDirection, fix string,
	turn av.TurnDirection, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.DirectFixWhenAble(hdg, hdgTurn, fix, turn, s.State.SimTime, delayReduction)
		})
}

// AssignLateralAtAltitude gives the aircraft a heading, turn, or direct-to
// to start when it leaves altitude, if leaving is set, or else when it
// reaches it. The altitude is in feet.
func (s *Sim) AssignLateralAtAltitude(tcw TCW, callsign av.ADSBCallsign, altitude int, leaving bool,
	li nav.LateralInstruction, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AssignLateralAtAltitude(altitude, leaving, li, s.State.SimTime, delayReduction)
		})
}

// AssignSpeedAtAltitude gives the aircraft a speed instruction to start
// when it leaves altitude, if leaving is set, or else when it reaches it.
// The altitude is in feet.
func (s *Sim) AssignSpeedAtAltitude(tcw TCW, callsign av.ADSBCallsign, altitude int, leaving bool,
	si nav.SpeedInstruction) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.Nav.AssignSpeedAtAltitude(float32(altitude), leaving, si, s.temperatureAt(ac))
		})
}

func (s *Sim) InterceptRadial(tcw TCW, callsign av.ADSBCallsign, fix string, radial int, outbound bool,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.InterceptRadial(fix, radial, outbound, s.State.SimTime, delayReduction)
		})
}

func (s *Sim) JoinAirway(tcw TCW, callsign av.ADSBCallsign, airway string, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.JoinAirway(airway, s.State.SimTime, delayReduction)
		})
}

func (s *Sim) ResumeSID(tcw TCW, callsign av.ADSBCallsign, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ResumeSID(s.State.SimTime, delayReduction)
		})
}

func (s *Sim) ResumeSTAR(tcw TCW, callsign av.ADSBCallsign, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ResumeSTAR(s.State.SimTime, delayReduction)
		})
}

// ExpectToResume tells the pilot to expect to resume their SID, if sid is
// set, or else their STAR, at fix if it is given.
func (s *Sim) ExpectToResume(tcw TCW, callsign av.ADSBCallsign, sid bool, fix string) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ExpectToResume(sid, fix)
		})
}

func (s *Sim) HoldAtFix(tcw TCW, callsign av.ADSBCallsign, fix string, hold *av.Hold) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.HoldAtFix(fix, hold)
		})
}

func (s *Sim) DepartFixDirect(tcw TCW, callsign av.ADSBCallsign, fixa string, fixb string) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.DepartFixDirect(fixa, fixb)
		})
}

func (s *Sim) DepartFixHeading(tcw TCW, callsign av.ADSBCallsign, fix string, heading int) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.DepartFixHeading(fix, heading)
		})
}

func (s *Sim) CrossFixAt(tcw TCW, callsign av.ADSBCallsign, fix string, ar *av.AltitudeRestriction, sr *av.SpeedRestriction) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.CrossFixAt(fix, ar, sr, s.temperatureAt(ac))
		})
}

func (s *Sim) CrossDistanceFromFixAt(tcw TCW, callsign av.ADSBCallsign, fix string, dist float32,
	dir math.CardinalOrdinalDirection, ar *av.AltitudeRestriction,
	sr *av.SpeedRestriction) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.CrossDistanceFromFixAt(fix, dist, dir, ar, sr, s.temperatureAt(ac))
		})
}

func (s *Sim) CrossDMEAt(tcw TCW, callsign av.ADSBCallsign, dist float32, ar *av.AltitudeRestriction,
	sr *av.SpeedRestriction) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.CrossDMEAt(dist, ar, sr, s.temperatureAt(ac))
		})
}

func (s *Sim) AfterFixSpeed(tcw TCW, callsign av.ADSBCallsign, fix string, sr *av.SpeedRestriction) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AfterFixSpeed(fix, sr)
		})
}

func (s *Sim) AfterFixAltitude(tcw TCW, callsign av.ADSBCallsign, fix string, alt int) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AfterFixAltitude(fix, float32(alt))
		})
}

func (s *Sim) AtFixCleared(tcw TCW, callsign av.ADSBCallsign, fix, approach string, straightIn bool) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			approach, unable := s.resolveClearedApproach(ac, approach, fix)
			if unable != nil {
				return unable
			}
			if unable := s.refuseChartedVisualClearance(ac, approach); unable != nil {
				return unable
			}
			ac.expectApproachFedByRoute(approach, fix, s.State.Airports[ac.ArrivalAirport])
			return ac.AtFixCleared(fix, approach, straightIn)
		})
}

func (s *Sim) AtFixIntercept(tcw TCW, callsign av.ADSBCallsign, fix string) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AtFixIntercept(fix)
		})
}

// ClimbViaSID is "climb via SID", with "except maintain exceptAlt" if it is
// non-nil.
func (s *Sim) ClimbViaSID(tcw TCW, callsign av.ADSBCallsign, exceptAlt *float32,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ClimbViaSID(exceptAlt, s.State.SimTime, delayReduction)
		})
}

// DescendViaSTAR is "descend via STAR", with "except maintain exceptAlt" if
// it is non-nil.
// DescendViaSTAR has the aircraft descend via its STAR, except to
// maintain exceptAlt if it is non-nil. A runway, or the direction of
// landing, names the STAR's runway transition to fly.
func (s *Sim) DescendViaSTAR(tcw TCW, callsign av.ADSBCallsign, exceptAlt *float32, runway, landing string,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			transition, unable := s.starRunwayTransition(ac, runway, landing)
			if unable != nil {
				return unable
			}
			intent := ac.DescendViaSTAR(exceptAlt, transition, s.State.SimTime, delayReduction)
			if _, unable := intent.(speech.Refusal); !unable {
				// The STAR's restrictions answer a request for an altitude.
				s.dropPendingContacts(ac.ADSBCallsign, PendingTransmissionRequestAltitude)
			}
			return intent
		})
}

// starRunwayTransition returns the runway transition of ac's STAR that a
// descend via clearance names by runway or by the direction of landing, or
// nil if it names neither. A STAR without runway transitions has none to
// fly, and the pilot only reads back what was said. For a direction, an
// arrival runway in use comes first, and then the transitions in runway
// order.
func (s *Sim) starRunwayTransition(ac *Aircraft, runway, landing string) (*nav.RunwayTransition, speech.CommandIntent) {
	if runway == "" && landing == "" {
		return nil, nil
	}
	t := &nav.RunwayTransition{Runway: runway, Landing: landing}
	if len(ac.STARRunwayWaypoints) == 0 {
		return t, nil
	}
	if landing != "" {
		heading := map[string]math.MagneticHeading{"north": 360, "south": 180, "east": 90, "west": 270}[landing]
		faces := func(rwy string) bool {
			r, ok := av.LookupRunway(db.Lookups{}, ac.ArrivalAirport, rwy)
			return ok && math.HeadingDifference(r.Heading, heading) <= 45
		}
		inUse := func(rwy string) bool {
			return slices.ContainsFunc(s.State.ArrivalRunways, func(ar ArrivalRunway) bool {
				return ar.Airport == ac.ArrivalAirport && av.RunwayID(rwy).SameRunway(ar.Runway)
			})
		}
		candidates := slices.Sorted(util.FilterSeq(maps.Keys(ac.STARRunwayWaypoints), faces))
		if len(candidates) == 0 {
			return nil, speech.MakeUnableIntent("unable. Our arrival has no transition landing " + landing)
		}
		runway = candidates[max(slices.IndexFunc(candidates, inUse), 0)]
	}
	wps, ok := ac.STARRunwayWaypoints[runway]
	if !ok {
		return nil, speech.MakeUnableIntent("unable. Our arrival has no runway {rwy} transition", runway)
	}
	t.Runway, t.Waypoints = runway, wps
	return t, nil
}

func (s *Sim) ContactTower(tcw TCW, callsign av.ADSBCallsign, freq av.Frequency) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			result, ok := ac.ContactTower(s.lg, freq)
			if ok {
				s.setControllerFrequency(ac, "_TOWER")
			}
			return result
		})
}

// ConditionalContact is a frequency change the controller told the pilot
// to make later: at a fix, "contact tower one one eight point one at
// CENTR" (7110.65 2-1-17), or on leaving or reaching an altitude.
type ConditionalContact struct {
	Fix string // the fix, for one at a fix
	// Altitude is when the pilot changes frequency, for one at an altitude.
	Altitude *nav.AltitudeTrigger
	// Command is the contact to run: TO, TO/(frequency), or FC.
	Command string
	TCW     TCW
}

// ContactAtFix has the pilot change frequency at fix, as command (TO,
// TO/(frequency), or FC) does, when the aircraft passes the fix. "FAF"
// names the final approach fix of the assigned approach.
func (s *Sim) ContactAtFix(tcw TCW, callsign av.ADSBCallsign, fix, command string) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			routeFix := ac.Nav.RouteFix(fix)
			if routeFix == "" {
				return speech.MakeUnableIntent("unable. {fix} isn't in our route", fix)
			}
			intent := s.laterContactReadback(tcw, ac, command, routeFix)
			if _, unable := intent.(speech.Refusal); !unable {
				ac.ConditionalContact = &ConditionalContact{Fix: routeFix, Command: command, TCW: tcw}
			}
			return intent
		})
}

// ContactAtAltitude has the pilot change frequency, as command (TO,
// TO/(frequency), or FC) does, when the aircraft leaves altitude, if leaving
// is set, or else when it reaches it. The altitude is in feet.
func (s *Sim) ContactAtAltitude(tcw TCW, callsign av.ADSBCallsign, altitude int, leaving bool, command string,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	if ac, ok := s.Aircraft[callsign]; ok {
		if _, now, _ := ac.Nav.MakeAltitudeTrigger(float32(altitude), leaving); now {
			return s.runOneControlCommand(tcw, callsign, command, delayReduction)
		}
	}
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			t, _, refusal := ac.Nav.MakeAltitudeTrigger(float32(altitude), leaving)
			if refusal != nil {
				return refusal
			}
			intent := s.laterContactReadback(tcw, ac, command, "")
			if _, unable := intent.(speech.Refusal); unable {
				return intent
			}
			ac.ConditionalContact = &ConditionalContact{Altitude: &t, Command: command, TCW: tcw}
			return speech.AtAltitudeIntent{Altitude: float32(altitude), Leaving: leaving, Instruction: intent}
		})
}

// laterContactReadback returns the pilot's readback of command, a frequency
// change (TO, TO/(frequency), or FC) to make later, at fix if it is given,
// or the pilot's answer if they are unable to make it.
func (s *Sim) laterContactReadback(tcw TCW, ac *Aircraft, command, fix string) speech.CommandIntent {
	if freq, tower := strings.CutPrefix(command, "TO"); tower {
		if unable := ac.towerContactRefusal(); unable != nil {
			return unable
		}
		f, _ := strconv.Atoi(strings.TrimPrefix(freq, "/"))
		return speech.ContactTowerIntent{Frequency: av.Frequency(f), AtFix: fix}
	}
	fp := ac.FlightPlan
	if fp == nil {
		return speech.ContactIntent{Type: speech.ContactGoodbye, AtFix: fix}
	}
	if s.State.TCWControlsPosition(tcw, fp.TrackingController) {
		return speech.MakeUnableIntent("Unable, we are already on your frequency")
	}
	if ctrl, ok := s.State.Controllers[fp.TrackingController]; ok {
		return speech.ContactIntent{Type: speech.ContactController, ToController: ctrl, Frequency: ctrl.Frequency,
			IsDeparture: ac.TypeOfFlight == av.FlightTypeDeparture, AtFix: fix}
	}
	return speech.ContactIntent{Type: speech.ContactGoodbye, AtFix: fix}
}

// contactAtPassedFix makes the frequency change that ac's pilot was told to
// make at fix, which the aircraft just passed. The pilot read it back when
// told, so says nothing now.
func (s *Sim) contactAtPassedFix(ac *Aircraft, fix string) {
	fc := ac.ConditionalContact
	if fc == nil || fc.Fix != fix {
		return
	}
	ac.ConditionalContact = nil
	if _, err := s.runOneControlCommand(fc.TCW, ac.ADSBCallsign, fc.Command, 0); err != nil {
		s.lg.Warnf("%s: contact at %s: %v", ac.ADSBCallsign, fix, err)
	}
}

// contactAtAltitude makes the frequency change that ac's pilot was told to
// make on leaving or reaching an altitude once the aircraft gets there, and
// drops it if the aircraft's altitude instructions no longer take it there.
// The pilot read it back when told, so says nothing now.
func (s *Sim) contactAtAltitude(ac *Aircraft) {
	fc := ac.ConditionalContact
	if fc == nil || fc.Altitude == nil {
		return
	}
	if !fc.Altitude.Due(ac.Altitude()) {
		if !ac.Nav.Reaches(*fc.Altitude) {
			ac.ConditionalContact = nil
		}
		return
	}
	ac.ConditionalContact = nil
	if _, err := s.runOneControlCommand(fc.TCW, ac.ADSBCallsign, fc.Command, 0); err != nil {
		s.lg.Warnf("%s: contact at %s: %v", ac.ADSBCallsign, av.FormatAltitude(fc.Altitude.Altitude), err)
	}
}

// dropVoidTowerContact cancels a tower contact at a fix once the pilot could
// no longer make it: the approach clearance it came with has ended, and a
// later clearance does not bring it back.
func (ac *Aircraft) dropVoidTowerContact() {
	if fc := ac.ConditionalContact; fc != nil && strings.HasPrefix(fc.Command, "TO") && ac.towerContactRefusal() != nil {
		ac.ConditionalContact = nil
	}
}

// ATISCommand handles the controller telling a pilot the current ATIS letter.
// If the aircraft already reported the correct ATIS, no readback is needed.
// Otherwise the pilot responds with "we'll pick up (letter)".
func (s *Sim) ATISCommand(tcw TCW, callsign av.ADSBCallsign, letter string) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if ac.ReportedATIS == letter {
				return nil
			}
			ac.ReportedATIS = letter
			return speech.ATISIntent{Letter: letter}
		})
}

// TrafficAltitude is the altitude of the traffic in a traffic call.
type TrafficAltitude struct {
	// Feet is the altitude MSL or, if Relative, the feet above the
	// aircraft called (below it if negative): "one thousand feet below
	// you".
	Feet     int
	Relative bool
	Unknown  bool
}

// TrafficAdvisory handles controller-issued traffic advisories.
func (s *Sim) TrafficAdvisory(tcw TCW, callsign av.ADSBCallsign, oclock, miles int, alt TrafficAltitude) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			// A fresh traffic call supersedes any earlier unresolved advisory or volunteered
			// separation offer.
			s.stopLookingForTraffic(ac.ADSBCallsign)
			ac.clearOfferedToMaintainSeparation()

			feet := alt.Feet
			if alt.Relative {
				feet += int(ac.Altitude())
			}
			return s.handleTrafficAdvisory(ac, oclock, miles, feet, alt.Unknown)
		})
}

// TrafficNoFactor handles "traffic no factor" and "traffic no longer
// observed" (7110.65 2-1-21): the pilot stops looking for the traffic
// called, so they don't report it in sight later.
func (s *Sim) TrafficNoFactor(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			s.stopLookingForTraffic(ac.ADSBCallsign)
			return speech.RogerIntent{}
		})
}

// TrafficHasYouInSight handles a traffic call that ends with "(traffic) has you in sight
// and will maintain visual separation". The pilot has nothing to look for and just
// acknowledges it.
func (s *Sim) TrafficHasYouInSight(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			s.stopLookingForTraffic(ac.ADSBCallsign)
			ac.clearOfferedToMaintainSeparation()

			return speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseAcknowledged}
		})
}

// handleTrafficAdvisory determines the pilot response to a traffic advisory based on:
//  1. Weather conditions at the nearest reporting station (IMC -> "we're in IMC"
//     from an IFR pilot; a VFR pilot is supposed to be clear of the clouds and
//     just looks)
//  2. Presence of traffic (if no traffic in area -> "looking")
//  3. Pilot see-probability derived from METAR effective visual range, with a
//     relative-altitude boost/penalty (above against sky, below against ground)
func (s *Sim) handleTrafficAdvisory(ac *Aircraft, oclock int, miles, callAlt int, altUnknown bool) speech.CommandIntent {
	nearestMETAR, _ := s.nearestMETAR(ac.Position())

	tlg := s.lg.With(slog.Any("looking_aircraft", ac),
		slog.Int("oclock", oclock), slog.Int("miles", miles),
		slog.Int("call_altitude_ft", callAlt), slog.Bool("alt_unknown", altUnknown),
		slog.Any("metar", nearestMETAR))
	logResult := func(intent speech.TrafficAdvisoryIntent) speech.CommandIntent {
		tlg.Info("traffic_advisory", slog.String("result", intent.String()))
		return intent
	}

	if ac.FlightRules != av.FlightRulesVFR && !nearestMETAR.IsVMC() {
		return logResult(speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseIMC})
	}

	traffic := s.matchTrafficCall(ac, oclock, miles, callAlt, altUnknown)
	if traffic == nil {
		// Nothing there; the pilot will report that they're looking but we won't re-check in the
		// future since there's no identified aircraft to check...
		return logResult(speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseLooking})
	}

	tlg = tlg.With(
		slog.String("traffic_callsign", string(traffic.ADSBCallsign)),
		slog.Float64("traffic_altitude_ft", float64(traffic.Altitude())),
		slog.Float64("traffic_distance_nm",
			float64(math.NMDistance2LL(ac.Position(), traffic.Position()))))
	if s.trafficIsVisible(ac, traffic) {
		sighting := ac.RecordSighting(traffic.ADSBCallsign, s.State.SimTime)
		sighting.OfferedToMaintainSeparation = s.Rand.Float32() < 0.3
		return logResult(speech.TrafficAdvisoryIntent{
			Response:               speech.TrafficResponseTrafficSeen,
			WillMaintainSeparation: sighting.OfferedToMaintainSeparation,
		})
	} else {
		// "Looking" - schedule a recheck
		s.enqueueFutureTrafficCheck(ac.ADSBCallsign, traffic.ADSBCallsign)
		return logResult(speech.TrafficAdvisoryIntent{Response: speech.TrafficResponseLooking})
	}
}

// The o'clock quantizes the bearing to 30-degree steps and the range to whole miles,
// so the region a call can plausibly refer to is a box around the called position that
// is elongated across track and grows with range, not a circle. A range-scaled circle
// would also accept traffic several miles short on the same radial, which picks the
// wrong airplane out of an in-trail sequence on final.
const (
	trafficCallCrossTrackFraction  = 0.4 // sin(24 degrees): quantization plus heading-vs-track drift
	trafficCallMinCrossTrackNM     = 2.0
	trafficCallAlongTrackNM        = 3.0
	trafficCallVerticalToleranceFt = 1000.0
)

// matchTrafficCall returns the aircraft the controller's traffic call most likely refers
// to, or nil if nothing plausibly matches.
func (s *Sim) matchTrafficCall(ac *Aircraft, oclock, miles, callAlt int, altUnknown bool) *Aircraft {
	callBearing := math.MagneticToTrue(ac.oclockBearing(oclock), ac.MagneticVariation())
	callPos := math.Offset2LL(ac.Position(), callBearing, float32(miles))
	maxCrossTrack := max(trafficCallMinCrossTrackNM, trafficCallCrossTrackFraction*float32(miles))

	var best *Aircraft
	for cs, candidate := range s.Aircraft {
		if cs == ac.ADSBCallsign {
			continue // Skip self
		}

		// Use altitude as a strict cutoff selector. Skipped when the
		// controller said "altitude unknown" — pick by position alone.
		if !altUnknown && math.Abs(candidate.Altitude()-float32(callAlt)) > trafficCallVerticalToleranceFt {
			continue
		}

		// The candidate must lie ahead of abeam along the called bearing. Without this,
		// a close-in call whose range is under the along-track tolerance would reach
		// back past the aircraft and match traffic at its six o'clock.
		rng := math.NMDistance2LL(ac.Position(), candidate.Position())
		off := math.Radians(math.HeadingDifference(callBearing,
			math.Heading2LL(ac.Position(), candidate.Position())))
		alongTrack := rng * math.Cos(off)
		if alongTrack <= 0 || rng*math.Sin(off) > maxCrossTrack ||
			math.Abs(alongTrack-float32(miles)) > trafficCallAlongTrackNM {
			continue
		}

		// Take the closest to the called position if there are multiple.
		if best == nil || math.NMDistance2LL(callPos, candidate.Position()) <
			math.NMDistance2LL(callPos, best.Position()) {
			best = candidate
		}
	}
	return best
}

func (s *Sim) trafficIsVisible(ac, traffic *Aircraft) bool {
	nearestMETAR, nearestElev := s.nearestMETAR(ac.Position())

	if !nearestMETAR.IsVMC() {
		s.lg.Infof("trafficIsVisible: %s -> %s: IMC", ac.ADSBCallsign, traffic.ADSBCallsign)
		return false
	}

	dist := math.NMDistance2LL(ac.Position(), traffic.Position())
	altDiff := traffic.Altitude() - ac.Altitude()
	if !withinVerticalFieldOfView(altDiff, dist) {
		s.lg.Infof("trafficIsVisible: %s -> %s: outside vertical field of view (%.0f ft over %.2f nm)",
			ac.ADSBCallsign, traffic.ADSBCallsign, altDiff, dist)
		return false
	}

	// Base probability from METAR-derived effective visual range at the pilot's AGL.
	trafficAltAGL := max(traffic.Altitude()-nearestElev, 0)
	acAltAGL := max(ac.Altitude()-nearestElev, 0)
	effRange := nearestMETAR.EffectiveVisualRange(acAltAGL, trafficAltAGL)
	baseProb := pilotSeeProb(effRange, dist)
	p := baseProb

	// Only apply altitude modulation + floor clamp if the target is within
	// effective visual range; otherwise the pilot simply can't see it.
	altFactor := float32(1)
	if p > 0 {
		altFactor = relativeAltitudeVisibility(altDiff, dist)
		p = math.Clamp(p*altFactor, 0.2, 1)
	}

	roll := s.Rand.Float32()
	seen := roll < p
	s.lg.Info("trafficIsVisible",
		slog.Any("ac", ac), slog.Any("traffic", traffic),
		slog.Any("metar", nearestMETAR),
		slog.Float64("distance_nm", float64(dist)),
		slog.Float64("aircraft_agl_ft", float64(acAltAGL)),
		slog.Float64("traffic_agl_ft", float64(trafficAltAGL)),
		slog.Float64("effective_range_nm", float64(effRange)),
		slog.Float64("base_prob", float64(baseProb)),
		slog.Float64("relative_altitude_factor", float64(altFactor)),
		slog.Float64("adjusted_prob", float64(p)),
		slog.Float64("roll", float64(roll)),
		slog.String("result", util.Select(seen, "seen", "not_seen")))
	return seen
}

// nearestMETAR returns the METAR and airport elevation for the reporting
// station closest to pos. Returns a zero METAR if no stations are available.
func (s *Sim) nearestMETAR(pos math.Point2LL) (wx.METAR, float32) {
	var nearest wx.METAR
	var elev float32
	closestDist := float32(999999)
	for _, metar := range s.State.METAR {
		ap, ok := s.State.Airports[av.ICAOAirportCode(metar.ICAO)]
		if !ok {
			continue
		}
		dist := math.NMDistance2LL(pos, ap.Location)
		if dist >= closestDist {
			continue
		}
		closestDist = dist
		nearest = metar
		elev = float32(db.DB.Airports[av.ICAOAirportCode(metar.ICAO)].Elevation)
	}
	return nearest, elev
}

// airportMETAR returns the airport's METAR and its elevation or, if it
// doesn't report one, those of the reporting station nearest to it. It
// returns a zero METAR if no stations are available.
func (s *Sim) airportMETAR(icao av.ICAOAirportCode) (wx.METAR, float32) {
	ap, ok := db.DB.Airports[icao]
	if !ok {
		return wx.METAR{}, 0
	}
	if metar, ok := s.State.METAR[icao]; ok {
		return metar, float32(ap.Elevation)
	}
	return s.nearestMETAR(ap.Location)
}

// airportIsVMC reports whether the weather at the airport, as airportMETAR
// gives it, allows VFR flight.
func (s *Sim) airportIsVMC(icao av.ICAOAirportCode) bool {
	metar, _ := s.airportMETAR(icao)
	return metar.IsVMC()
}

// MaintainVisualSeparation handles "maintain visual separation from the traffic" command.
// The aircraft should have recently reported traffic in sight.
func (s *Sim) MaintainVisualSeparation(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if sighting := ac.RecentSighting(); sighting != nil {
				ac.clearOfferedToMaintainSeparation()
				sighting.MaintainingVisualSeparation = true
				return speech.VisualSeparationIntent{}
			}
			// If they don't have traffic in sight, they can't maintain visual separation
			return speech.MakeUnableIntent("unable, we don't have the traffic")
		})
}

// CautionWakeTurbulence handles "caution wake turbulence" advisories.
func (s *Sim) CautionWakeTurbulence(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return speech.CautionWakeTurbulenceIntent{}
		})
}

// ApproveVisualSeparation handles "approved" after a pilot has volunteered
// to maintain visual separation from traffic called by the controller.
func (s *Sim) ApproveVisualSeparation(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			for i := len(ac.SeenTraffic) - 1; i >= 0; i-- {
				sighting := &ac.SeenTraffic[i]
				if !sighting.OfferedToMaintainSeparation {
					continue
				}
				ac.clearOfferedToMaintainSeparation()
				sighting.MaintainingVisualSeparation = true
				break
			}
			return nil
		})
}

func (s *Sim) AltitudeOurDiscretion(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.AltitudeOurDiscretion()
		})
}

// MaintainVFR has a VFR aircraft maintain VFR, at alt feet if it is non-zero,
// or at or below it if atOrBelow.
func (s *Sim) MaintainVFR(tcw TCW, callsign av.ADSBCallsign, alt int, atOrBelow bool,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.MaintainVFR(alt, atOrBelow, s.State.SimTime, delayReduction)
		})
}

func (s *Sim) ProceedOnCourse(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ProceedOnCourse()
		})
}

// Acknowledge has the pilot acknowledge information that asks nothing of
// them, such as "expect higher in five miles".
// SayCallsign has the pilot say their callsign, when the controller asks
// the aircraft they last heard to do so.
func (s *Sim) SayCallsign(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return speech.SayCallsignIntent{}
		})
}

// SayAircraftType has the pilot say what type of aircraft they are flying.
func (s *Sim) SayAircraftType(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return speech.AircraftTypeIntent{AircraftType: ac.AircraftType}
		})
}

func (s *Sim) Acknowledge(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return speech.RogerIntent{}
		})
}

func (s *Sim) RadarServicesTerminated(tcw TCW, callsign av.ADSBCallsign, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			s.enqueueTransponderChange(ac.ADSBCallsign, 0o1200, ac.Mode, delayReduction)

			// The pilot leaves the frequency once they have read back, as
			// they do in a handoff.
			s.cancelFutureFrequencyChange(ac.ADSBCallsign)
			s.FutureFrequencyChanges = append(s.FutureFrequencyChanges, FutureFrequencyChange{
				ADSBCallsign: ac.ADSBCallsign,
				Time:         s.State.SimTime.Add(max(s.frequencySwitchDelay()-delayReduction, 0)),
			})

			return speech.ContactIntent{
				Type: speech.ContactRadarTerminated,
			}
		})
}

func (s *Sim) GoAhead(tcw TCW, callsign av.ADSBCallsign) error {
	_, err := s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if !ac.WaitingForGoAhead {
				return nil
			}

			ac.WaitingForGoAhead = false

			s.enqueuePilotTransmission(ac.ADSBCallsign, TCP(ac.ControllerFrequency), PendingTransmissionFlightFollowingAfterGoAhead)

			return nil
		})
	return err
}

// SayAgain triggers a pilot saying "say again" in response to an unclear command.
// Returns the spoken text for TTS synthesis and the callsign to use for voice selection.
func (s *Sim) SayAgain(tcw TCW, callsign av.ADSBCallsign) (av.ADSBCallsign, string, error) {
	tr := speech.MakeReadbackTransmission("say again for")
	return callsign, s.postReadbackTransmission(callsign, tr, tcw), nil
}

// SayNotCleared is called when the controller issues "contact tower" to an arrival
// aircraft that hasn't been cleared for an approach. The pilot responds that they
// haven't received approach clearance.
func (s *Sim) SayNotCleared(tcw TCW, callsign av.ADSBCallsign) (av.ADSBCallsign, string, error) {
	tr := speech.MakeReadbackTransmission("we haven't been cleared for an approach")
	return callsign, s.postReadbackTransmission(callsign, tr, tcw), nil
}

// AskWhetherAddressed is called when STT heard a callsign that fits this
// aircraft and another one equally well. The pilot asks whether the
// transmission was for them.
func (s *Sim) AskWhetherAddressed(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.PilotMixUp()
		})
}

// sayAgainIntent returns an intent for when STT partially parsed a command but
// couldn't extract the argument. The pilot will ask the controller to repeat the
// specific part of the clearance.
func sayAgainIntent(commandType string) (speech.CommandIntent, error) {
	var cmdType speech.SayAgainCommandType
	switch commandType {
	case "HEADING":
		cmdType = speech.SayAgainHeading
	case "ALTITUDE":
		cmdType = speech.SayAgainAltitude
	case "SPEED":
		cmdType = speech.SayAgainSpeed
	case "APPROACH":
		cmdType = speech.SayAgainApproach
	case "TURN":
		cmdType = speech.SayAgainTurn
	case "SQUAWK":
		cmdType = speech.SayAgainSquawk
	case "FIX":
		cmdType = speech.SayAgainFix
	case "AIRWAY":
		cmdType = speech.SayAgainAirway
	default:
		return nil, ErrInvalidCommandSyntax
	}
	return speech.SayAgainIntent{CommandType: cmdType}, nil
}
