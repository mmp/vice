// sim/commands.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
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
			return ac.SaySpeed(s.wxModel, s.State.SimTime, s.arrivalMETAR(ac), s.bravoAirspace)
		})
}

func (s *Sim) SayIndicatedSpeed(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.SayIndicatedSpeed(s.wxModel, s.State.SimTime, s.arrivalMETAR(ac), s.bravoAirspace)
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
func (s *Sim) DescendViaSTAR(tcw TCW, callsign av.ADSBCallsign, exceptAlt *float32, runway av.RunwayID, landing string,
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
func (s *Sim) starRunwayTransition(ac *Aircraft, runway av.RunwayID, landing string) (*nav.RunwayTransition, speech.CommandIntent) {
	if runway == "" && landing == "" {
		return nil, nil
	}
	t := &nav.RunwayTransition{Runway: runway, Landing: landing}
	if len(ac.STARRunwayWaypoints) == 0 {
		return t, nil
	}
	if landing != "" {
		heading := map[string]math.MagneticHeading{"north": 360, "south": 180, "east": 90, "west": 270}[landing]
		faces := func(rwy av.RunwayID) bool {
			r, ok := av.LookupRunway(db.Lookups{}, ac.ArrivalAirport, rwy)
			return ok && math.HeadingDifference(r.Heading, heading) <= 45
		}
		active := s.State.ActiveArrivalRunways(ac.ArrivalAirport)
		inUse := func(rwy av.RunwayID) bool { return slices.Contains(active, rwy) }
		candidates := slices.Sorted(util.FilterSeq(maps.Keys(ac.STARRunwayWaypoints), faces))
		if len(candidates) == 0 {
			return nil, speech.MakeUnableIntent("unable. Our arrival has no transition landing " + landing)
		}
		runway = candidates[max(slices.IndexFunc(candidates, inUse), 0)]
	}
	wps, ok := ac.STARRunwayWaypoints[runway]
	if !ok {
		return nil, speech.MakeUnableIntent("unable. Our arrival has no runway {rwy} transition", string(runway))
	}
	t.Runway, t.Waypoints = runway, wps
	return t, nil
}

// towerFrequency is the position of the tower of the airport where an
// arrival lands.
const towerFrequency ControlPosition = "_TOWER"

// ContactTower sends the pilot to the tower. The pilot switches after the
// usual delay less delayReduction, as for any other frequency change.
func (s *Sim) ContactTower(tcw TCW, callsign av.ADSBCallsign, freq av.Frequency,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if s.landingWithoutTower(ac) {
				return noTowerRefusal(ac)
			}
			result, ok := ac.ContactTower(s.lg, freq)
			if ok {
				s.cancelFutureFrequencyChange(ac.ADSBCallsign)
				s.switchFrequency(ac, towerFrequency, delayReduction)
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
	// AirportFrequency is set when the contact is to the airport's
	// frequency, which the approach clearance allows.
	AirportFrequency bool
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
				ac.Instructions.ConditionalContact = &ConditionalContact{Fix: routeFix, Command: command, TCW: tcw,
					AirportFrequency: s.contactsAirport(ac, command)}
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
			ac.Instructions.ConditionalContact = &ConditionalContact{Altitude: &t, Command: command, TCW: tcw,
				AirportFrequency: s.contactsAirport(ac, command)}
			return speech.AtAltitudeIntent{Altitude: float32(altitude), Leaving: leaving, Instruction: intent}
		})
}

// laterContactReadback returns the pilot's readback of command, a frequency
// change (TO, TO/(frequency), or FC) to make later, at fix if it is given,
// or the pilot's answer if they are unable to make it.
func (s *Sim) laterContactReadback(tcw TCW, ac *Aircraft, command, fix string) speech.CommandIntent {
	if freq, tower := strings.CutPrefix(command, "TO"); tower {
		if s.landingWithoutTower(ac) {
			return noTowerRefusal(ac)
		}
		if unable := ac.towerContactRefusal(); unable != nil {
			return unable
		}
		f, _ := strconv.Atoi(strings.TrimPrefix(freq, "/"))
		return speech.ContactTowerIntent{Frequency: av.Frequency(f), AtFix: fix}
	}
	dest := s.frequencyChangeTo(ac)
	if dest != toTrackingController {
		if unable := ac.towerContactRefusal(); unable != nil {
			return unable
		}
	}
	switch dest {
	case toAdvisory:
		return speech.ContactIntent{Type: speech.ContactAdvisory, AtFix: fix}
	case toTower:
		return speech.ContactTowerIntent{AtFix: fix}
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
			IsDeparture: ac.Phase() == nav.PhaseDeparture, AtFix: fix}
	}
	return speech.ContactIntent{Type: speech.ContactGoodbye, AtFix: fix}
}

// contactAtPassedFix makes the frequency change that ac's pilot was told to
// make at fix, which the aircraft just passed. The pilot read it back when
// told, so says nothing now.
func (s *Sim) contactAtPassedFix(ac *Aircraft, fix string) {
	fc := ac.Instructions.ConditionalContact
	if fc == nil || fc.Fix != fix {
		return
	}
	ac.Instructions.ConditionalContact = nil
	if _, err := s.runOneControlCommand(fc.TCW, ac.ADSBCallsign, fc.Command, 0); err != nil {
		s.lg.Warnf("%s: contact at %s: %v", ac.ADSBCallsign, fix, err)
	}
}

// contactAtAltitude makes the frequency change that ac's pilot was told to
// make on leaving or reaching an altitude once the aircraft gets there, and
// drops it if the aircraft's altitude instructions no longer take it there.
// The pilot read it back when told, so says nothing now.
func (s *Sim) contactAtAltitude(ac *Aircraft) {
	fc := ac.Instructions.ConditionalContact
	if fc == nil || fc.Altitude == nil {
		return
	}
	if !fc.Altitude.Due(ac.Altitude()) {
		if !ac.Nav.Reaches(*fc.Altitude) {
			ac.Instructions.ConditionalContact = nil
		}
		return
	}
	ac.Instructions.ConditionalContact = nil
	if _, err := s.runOneControlCommand(fc.TCW, ac.ADSBCallsign, fc.Command, 0); err != nil {
		s.lg.Warnf("%s: contact at %s: %v", ac.ADSBCallsign, av.FormatAltitude(fc.Altitude.Altitude), err)
	}
}

// dropVoidAirportContact cancels a contact to the airport's frequency to
// make later, at a fix or an altitude, once the pilot could no longer make
// it: the approach clearance it came with has ended, and a later clearance
// does not bring it back.
func (ac *Aircraft) dropVoidAirportContact() {
	if fc := ac.Instructions.ConditionalContact; fc != nil && fc.AirportFrequency && ac.towerContactRefusal() != nil {
		ac.Instructions.ConditionalContact = nil
	}
}

// contactsAirport reports whether command, a frequency change to make
// later, sends the pilot to the airport's frequency: TO does, and FC does
// when frequencyChangeTo says so.
func (s *Sim) contactsAirport(ac *Aircraft, command string) bool {
	return strings.HasPrefix(command, "TO") || s.frequencyChangeTo(ac) != toTrackingController
}

// ATISCommand handles the controller telling a pilot the current ATIS letter.
// If the aircraft already reported the correct ATIS, no readback is needed.
// Otherwise the pilot responds with "we'll pick up (letter)".
func (s *Sim) ATISCommand(tcw TCW, callsign av.ADSBCallsign, letter string) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if ac.Instructions.ReportedATIS == letter {
				return nil
			}
			ac.Instructions.ReportedATIS = letter
			return speech.ATISIntent{Letter: letter}
		})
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

// MaintainVisualSeparation handles "maintain visual separation from the traffic" command.
// The aircraft should have recently reported traffic in sight.
func (s *Sim) MaintainVisualSeparation(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchAircraftCommand(tcw, callsign,
		s.checkCanCommand,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if sighting := ac.Sightings.RecentTraffic(); sighting != nil {
				ac.Sightings.clearOfferedToMaintainSeparation()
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
			for i := len(ac.Sightings.Traffic) - 1; i >= 0; i-- {
				sighting := &ac.Sightings.Traffic[i]
				if !sighting.OfferedToMaintainSeparation {
					continue
				}
				ac.Sightings.clearOfferedToMaintainSeparation()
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
			s.leaveFrequency(ac, delayReduction)

			return speech.ContactIntent{
				Type: speech.ContactRadarTerminated,
			}
		})
}

func (s *Sim) GoAhead(tcw TCW, callsign av.ADSBCallsign) error {
	_, err := s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if ac.Instructions.Release.Uncontrolled && ac.waitingForRelease() {
				// The pilot told to stand by makes their request again.
				s.dropPendingContacts(callsign, PendingTransmissionReleaseRequest)
				ac.Instructions.Release.NextCall = s.State.SimTime
				s.callForRelease(ac)
				return nil
			}
			if !ac.Instructions.WaitingForGoAhead {
				return nil
			}

			ac.Instructions.WaitingForGoAhead = false

			s.enqueuePilotTransmission(ac.ADSBCallsign, TCP(ac.ControllerFrequency), PendingTransmissionFlightFollowingAfterGoAhead)

			return nil
		})
	return err
}

// UnableAircraft is the controller's "unable" to a pilot's request
// (7110.65 2-1-18). The only request that it refuses is a VFR pilot's
// request for flight following. The pilot does not read it back, leaves
// the frequency, and does not ask again.
func (s *Sim) UnableAircraft(tcw TCW, callsign av.ADSBCallsign, delayReduction time.Duration) error {
	check := func(tcw TCW, ac *Aircraft) error {
		if err := s.checkCanCommand(tcw, ac); err != nil {
			return err
		}
		if !ac.requestsFlightFollowing() {
			return ErrIllegalFunction
		}
		return nil
	}
	_, err := s.dispatchAircraftCommand(tcw, callsign, check,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			ac.LastInstructionTime = s.State.SimTime
			ac.LastInstructionFrequency = ac.ControllerFrequency
			ac.Instructions.WaitingForGoAhead = false
			for _, ty := range []PendingTransmissionType{PendingTransmissionFlightFollowingReq,
				PendingTransmissionFlightFollowingFull, PendingTransmissionFlightFollowingAfterGoAhead} {
				s.dropPendingContacts(callsign, ty)
			}
			s.cancelFutureFrequencyChange(callsign)
			s.leaveFrequency(ac, delayReduction)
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
	case "TIME":
		cmdType = speech.SayAgainTime
	default:
		return nil, ErrInvalidCommandSyntax
	}
	return speech.SayAgainIntent{CommandType: cmdType}, nil
}

func (s *Sim) ChangeSquawk(tcw TCW, callsign av.ADSBCallsign, sq av.Squawk,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			s.enqueueTransponderChange(ac.ADSBCallsign, sq, ac.Mode, delayReduction)

			return speech.TransponderIntent{Code: &sq}
		})
}

func (s *Sim) ChangeTransponderMode(tcw TCW, callsign av.ADSBCallsign, mode av.TransponderMode,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			s.enqueueTransponderChange(ac.ADSBCallsign, ac.Squawk, mode, delayReduction)

			return speech.TransponderIntent{Mode: &mode}
		})
}

func (s *Sim) Ident(tcw TCW, callsign av.ADSBCallsign, delayReduction time.Duration) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.Ident(s.State.SimTime, delayReduction, s.Rand)
		})
}

func (s *Sim) ResumeOwnNavigation(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			return ac.ResumeOwnNavigation()
		})
}

// Standby tells a pilot to wait. One calling for a release waits the given
// minutes, or five if none are given, before calling again unless the
// controller comes back to them first.
func (s *Sim) Standby(tcw TCW, callsign av.ADSBCallsign, minutes int) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if ac.waitingForRelease() {
				s.deferReleaseCall(ac, minutes)
			}
			return nil
		})
}

// ReportIFRCancellation tells the pilot of an uncontrolled arrival to
// report the cancellation of their IFR flight plan (7110.65 4-2-10). In
// visual conditions, some pilots cleared for an approach cancel at once;
// they fly the rest of it visually.
func (s *Sim) ReportIFRCancellation(tcw TCW, callsign av.ADSBCallsign) (speech.CommandIntent, error) {
	return s.dispatchControlledAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			if !s.landingWithoutTower(ac) {
				return speech.MakeUnableIntent("[we're landing at a towered airport|there's a tower at {airport}]",
					ac.ArrivalAirport)
			}
			if ac.FlightRules == av.FlightRulesVFR {
				return speech.MakeUnableIntent("[we're VFR|we already canceled IFR]")
			}
			ac.Instructions.IFRCancellationTCP = s.State.PrimaryPositionForTCW(tcw)
			if ac.Nav.Approach.Cleared && s.airportIsVMC(ac.ArrivalAirport) && s.Rand.Float32() < cancelIFRInAirProb {
				// A pilot approved to change to advisory cancels first.
				if s.pendingFrequencyExit(callsign) != nil {
					s.cancelFutureFrequencyChange(callsign)
				}
				s.addPendingContact(PendingContact{
					ADSBCallsign: callsign,
					TCP:          TCP(ac.ControllerFrequency),
					ReadyTime:    s.State.SimTime.Add(s.Rand.DurationRange(5*time.Second, 20*time.Second)),
					Type:         PendingTransmissionCancelIFR,
				})
			}
			return speech.ReportIFRCancellationIntent{}
		})
}

// cancelIFRInAirProb is the probability that the pilot of an uncontrolled
// arrival told to report the cancellation of IFR cancels at once, when the
// weather at the airport allows it.
const cancelIFRInAirProb = 0.4

// GroundIFRCancellation is the cancellation of IFR that the pilot of an
// arrival gives after landing at an airport without an operating tower, by
// phone or through flight service.
type GroundIFRCancellation struct {
	ADSBCallsign av.ADSBCallsign
	Airport      av.ICAOAirportCode
	TCP          TCP
	Time         Time
}

// queueGroundIFRCancellation has the pilot of an IFR arrival that lands at
// an airport without an operating tower cancel IFR afterward. The
// cancellation goes to the controller who asked for the report or, if no one
// did, to the one who tracked the aircraft. 90% of pilots cancel 30 seconds to
// 2 minutes after landing, 5% 2 to 4 minutes after, and the rest 4 to 12
// minutes after.
func (s *Sim) queueGroundIFRCancellation(ac *Aircraft) {
	if ac.FlightRules != av.FlightRulesIFR || s.towerOperating(ac.ArrivalAirport) {
		return
	}
	tcp := ac.Instructions.IFRCancellationTCP
	if tcp == "" {
		// An adapted arrival drop filter may have dropped the track short
		// of the runway, but its flight plan is kept for a few minutes.
		if fp := ac.FlightPlan; fp != nil {
			tcp = fp.TrackingController
		} else if fp := s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign)); fp != nil {
			tcp = fp.TrackingController
		}
	}
	if tcp == "" || s.isVirtualController(tcp) {
		return
	}

	var delay time.Duration
	switch p := s.Rand.Float32(); {
	case p < 0.9:
		delay = s.Rand.DurationRange(30*time.Second, 2*time.Minute)
	case p < 0.95:
		delay = s.Rand.DurationRange(2*time.Minute, 4*time.Minute)
	default:
		delay = s.Rand.DurationRange(4*time.Minute, 12*time.Minute)
	}
	s.GroundIFRCancellations = append(s.GroundIFRCancellations, GroundIFRCancellation{
		ADSBCallsign: ac.ADSBCallsign,
		Airport:      ac.ArrivalAirport,
		TCP:          tcp,
		Time:         s.State.SimTime.Add(delay),
	})
}

// processGroundIFRCancellations tells controllers of the cancellations of
// IFR that are due.
func (s *Sim) processGroundIFRCancellations() {
	now := s.State.SimTime
	s.GroundIFRCancellations = util.FilterSliceInPlace(s.GroundIFRCancellations, func(c GroundIFRCancellation) bool {
		if now.Before(c.Time) {
			return true
		}
		s.eventStream.Post(Event{
			Type:         StatusMessageEvent,
			ToController: c.TCP,
			WrittenText:  fmt.Sprintf("%s canceled IFR at %s", c.ADSBCallsign, db.AirportDisplayId(c.Airport)),
		})
		return false
	})
}

// noTowerRefusal is the pilot's answer to an instruction to contact the
// tower at an airport that has none operating.
func noTowerRefusal(ac *Aircraft) speech.CommandIntent {
	return speech.MakeUnableIntent("[there's no tower at {airport}|{airport} has no tower open], request change to advisory",
		ac.ArrivalAirport)
}
