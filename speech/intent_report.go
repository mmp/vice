// speech/intent_report.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"

	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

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
	Approach  string
	ToAirport bool // a visual approach to the airport; see VisualApproachToAirport
}

func (a ApproachRequestIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	if a.ToAirport {
		rt.Add("[we'd like the|requesting the|we'll take the] " + VisualApproachToAirport)
		return
	}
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
	SayAgainTime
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
	case SayAgainTime:
		rt.Add("[say again on that time|what was that time again|sorry, you got blocked on the time|missed the time, say again]")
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

// ReleaseIntent is a pilot's readback of a departure release (7110.65
// 4-3-4): its release time and its void time, each as a time of day or a
// number of minutes, if given.
type ReleaseIntent struct {
	AtTime      time.Time // zero if the release time was given in minutes or not at all
	AtMinutes   int
	VoidTime    time.Time // zero if the void time was given in minutes or not at all
	VoidMinutes int
}

func (rl ReleaseIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	switch {
	case !rl.AtTime.IsZero():
		rt.Add("[released for departure|released] at {zulu}", rl.AtTime)
	case rl.AtMinutes > 0:
		rt.Add("[released for departure|released] in {num} minutes", rl.AtMinutes)
	default:
		rt.Add("[released for departure|released]")
	}
	if !rl.VoidTime.IsZero() {
		rt.Add("[void if not off by|void time|void at] {zulu}", rl.VoidTime)
	} else if rl.VoidMinutes > 0 {
		rt.Add("[void if not off in|void in] {num} minutes", rl.VoidMinutes)
	}
}

// HoldForReleaseIntent is a pilot's readback of a hold for release (7110.65
// 4-3-4b), with the expected departure delay in minutes, if given.
type HoldForReleaseIntent struct {
	Minutes int
}

func (h HoldForReleaseIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[hold for release|holding for release]")
	if h.Minutes > 0 {
		rt.Add("[expect {num} minutes|{num} minute delay]", h.Minutes)
	}
}

// ReportIFRCancellationIntent is a pilot's acknowledgment of the
// instruction to report the cancellation of their IFR flight plan (7110.65
// 4-2-10).
type ReportIFRCancellationIntent struct{}

func (ReportIFRCancellationIntent) Render(rt *RadioTransmission, r *rand.Rand) {
	rt.Add("[we'll report our cancellation|will report cancellation|wilco on the cancellation]")
}
