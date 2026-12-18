// speech/stt/phraseology_radio.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"fmt"

	av "github.com/mmp/vice/aviation"
)

func (p *phraseology) defineRadioRules() {
	p.remark(kindInformational, "radar contact")
	// After the controller's own position, "contact" is the end of "radar
	// contact", whatever was made of "radar".
	p.remark(kindInformational, "{misheard_radar} contact").production.build = func(c captured) any {
		if prev := c.d.text(c.start - 1); c.start <= c.d.start || prev != "departure" && prev != "approach" && prev != "center" {
			return nil
		}
		return ""
	}
	// The altimeter setting of an airport: "Kennedy altimeter three zero
	// one four".
	p.remark(kindInformational, "[{facility_word}] altimeter {altimeter}")
	// "Contact one five miles south of Kennedy": a position report, so
	// "radar" was lost.
	p.remark(kindInformational, "contact {miles} miles [{compass}]")
	// The ATIS letter and the altimeter setting, with the words between
	// them lost.
	p.remark(kindInformational, "{letter} {altimeter_setting}")
	// The altimeter setting, with "altimeter" not understood.
	p.remark(kindInformational, "{misheard_words} {altimeter_setting}")

	tower := func(i int) func(c captured) string {
		return func(c captured) string {
			if c.has(i) && c.values[i].(av.Frequency) != 0 {
				return fmt.Sprintf("TO/%d", int(c.values[i].(av.Frequency)))
			}
			return "TO"
		}
	}
	p.command("contact tower [{frequency}]", tower(0)).in(categoryContact)
	p.command("contact {any_word} tower [{frequency}]", tower(1)).in(categoryContact)
	// The facility's name, with "contact" lost.
	p.command("{unknown_word} tower [{frequency}]", tower(1)).in(categoryContact)
	p.command("tower {frequency}", tower(0)).in(categoryContact)
	p.command("tower {unknown_word}", func(captured) string { return "TO" }).in(categoryContact)
	// A frequency change at a fix (7110.65 2-1-17): "contact tower at
	// CENTR", "at the final approach fix, contact tower".
	p.define("contact_fix", "{fix}", func(c captured) any { return c.str(0) })
	p.define("contact_fix", "the final approach fix", func(captured) any { return "FAF" })
	p.define("contact_fix", "the [outer] marker", func(captured) any { return "FAF" })
	atFix := func(fix int, cmd func(c captured) string) func(c captured) string {
		return func(c captured) string { return "A" + c.str(fix) + "/" + cmd(c) }
	}
	p.command("contact tower [{frequency}] at {contact_fix}", atFix(1, tower(0))).in(categoryContact)
	p.command("contact {any_word} tower [{frequency}] at {contact_fix}", atFix(2, tower(1))).in(categoryContact)
	p.command("at {contact_fix} contact [{any_word}] tower [{frequency}]", atFix(0, tower(2))).in(categoryContact)

	handoff := func(captured) string { return "FC" }
	p.command("contact approach|departure|center", handoff).in(categoryContact)
	p.command("contact {facility_frequency}", handoff).in(categoryContact)
	// A facility and its frequency, with "contact" lost.
	p.command("[{facility_word}] [{facility_word}] approach|departure|center [on] {frequency}", handoff).in(categoryContact)
	// "Contact" and one word names no facility that the decoder knows. It
	// is a handoff only at the end of a transmission, where the pilot
	// changes frequency: before another instruction, "contact" is the end
	// of "radar contact".
	p.command("contact {facility_word}", handoff).in(categoryContact).last = true
	p.command("contact approach|departure|center [{frequency}] at {contact_fix}", atFix(1, handoff)).in(categoryContact)
	p.command("contact {facility_frequency} at {contact_fix}", atFix(1, handoff)).in(categoryContact)
	p.command("at {contact_fix} contact approach|departure|center [{frequency}]", atFix(0, handoff)).in(categoryContact)
	p.command("at {contact_fix} contact {facility_frequency}", atFix(0, handoff)).in(categoryContact)

	p.command("squawk [code] {squawk}", func(c captured) string { return "SQ" + c.str(0) })
	p.command("ident|identified", func(captured) string { return "ID" })
	p.command("squawk standby", func(captured) string { return "SQS" })
	p.command("squawk altitude|mode", func(captured) string { return "SQA" })
	p.command("transponder on", func(captured) string { return "SQON" })
	p.command("squawk normal", func(captured) string { return "SQON" })
	// Radar service terminated sets the code too; see compose.
	p.command("squawk vfr|victor", func(captured) string { return "SQ1200" })

	// A controller asks this when a busy frequency has kept the pilot from
	// calling. Its last two words come together: "are you doing there" is
	// not the question.
	withMe := func(before string) func(c captured) string {
		return func(c captured) string {
			if c.d.text(c.end-2) != before {
				return ""
			}
			return "UP"
		}
	}
	p.command("[are] [you] with me", withMe("with"))
	p.command("[are] you up|there", withMe("you"))

	// To an aircraft not cleared for an approach, "go around" acknowledges
	// the pilot's own.
	p.command("go around|round", func(c captured) string {
		if c.d.aircraft.State != stateClearedApproach || !c.said("around", "round") {
			return ""
		}
		return "GOA"
	})
	p.command("go ahead", func(captured) string { return "GA" })
	p.command("say request", func(captured) string { return "GA" })
	sayType := func(c captured) string {
		if !c.said("type", "kind") {
			return ""
		}
		return "SAC"
	}
	p.command("say [your] [aircraft] type [of] [aircraft]", sayType)
	p.command("what type|kind [of] aircraft are you", sayType)
	p.command("what is your [aircraft] type", sayType)
	p.command("approved", func(captured) string { return approvedMarker })
	// The altitudes of 14 CFR 91.159 for the direction of flight, which a
	// VFR aircraft cruises at unless assigned another (7110.65 7-7-5).
	p.command("resume [appropriate] vfr altitude|altitudes", func(captured) string { return "VFR/A" }).in(categoryAltitude)
	p.command("radar services terminated", func(captured) string { return "RST" })
	// "Unable" refuses a VFR pilot's request for flight following
	// (7110.65 2-1-18). To any other pilot, it asks nothing.
	p.command("unable", func(c captured) string {
		if c.d.aircraft.State != stateVFR {
			return ""
		}
		return unableCommand
	})
	p.remark(kindAcknowledgment, "unable").production.build = func(c captured) any {
		if c.d.aircraft.State == stateVFR {
			return nil
		}
		return ""
	}
}

func (p *phraseology) defineAdvisoryRules() {
	p.command("traffic [at|to] [your] {traffic}", func(c captured) string { return c.str(0) }).in(categoryTraffic)
	p.command("traffic landing [the] parallel [runway] [at] [your] {traffic}", func(c captured) string { return c.str(0) }).in(categoryTraffic)
	p.command("traffic {traffic_in_sight}", func(captured) string { return "TRAFFIC/INSIGHT" }).in(categoryTraffic)
	// The pilot stops looking for the traffic (7110.65 2-1-21).
	noMore := func(captured) string { return "TRAFFIC/NOMORE" }
	p.command("traffic [at|to] [your] [{clock} [o'clock]] no factor", noMore).in(categoryTraffic)
	// "You'll be climbing above that traffic, it'll be no factor." With
	// none of the other words required, "factor" has to be what was said:
	// "there'll be no vector" is understood but does nothing.
	p.command("[that] [traffic] [will] [be] no factor", func(c captured) string {
		if !c.said("factor") {
			return ""
		}
		return noMore(c)
	}).in(categoryTraffic)
	p.remark(kindCommand, "[that] [traffic] [will] [be] no factor").scaled(incompleteScale)
	p.command("traffic no longer observed", noMore).in(categoryTraffic)
	p.command("{clock} o'clock traffic no longer observed", noMore).in(categoryTraffic)
	p.command("[that] traffic is no longer observed", noMore).in(categoryTraffic)
	// The direction the airport is landing, with its name, and a STAR's
	// runway transition. After "descend via", they name the transition to
	// fly (7110.65 4-5-7); see compose for one said apart from it.
	p.command("{star_transition}", func(c captured) string { return starTransitionMarker + c.str(0) })
	// "Higher" and "lower" are plain words that the recognizer writes as
	// such; anything else is more likely the name of an approach.
	expectHigher := func(c captured) string {
		if !c.said("higher", "lower") {
			return ""
		}
		return rogerCommand
	}
	p.command("expect higher|lower [altitude] [in] [{miles} mile|miles] [{minutes} minute|minutes]", expectHigher)
	// "I'll have higher for you in about five miles."
	p.command("[i] [will] give|have you higher|lower [in] [about] [{miles} mile|miles] [{minutes} minute|minutes]", expectHigher)
	p.command("[i] [will] have higher|lower for you [in] [about] [{miles} mile|miles] [{minutes} minute|minutes]", expectHigher)
	p.command("[do] have [the] traffic [in sight]", func(captured) string { return "TRAFFIC" }).in(categoryTraffic)
	// A follow-up to a traffic call: "do you have it in sight?"
	p.command("[do] [you] have it|him|them|that in sight", func(captured) string { return "TRAFFIC" }).in(categoryTraffic)
	// The traffic to follow, given as a traffic call, and "follow that
	// traffic" (7110.65 7-6-7); see compose.
	p.command("follow [a|the] {aircraft_type} [at] [your] {traffic}", func(c captured) string { return c.str(1) }).in(categoryTraffic)
	p.command("follow [that|the] traffic", func(captured) string { return followMarker }).in(categoryTraffic)
	p.command("report [the] traffic in sight", func(captured) string { return "TRAFFIC" }).in(categoryTraffic)
	p.command("report [the] traffic [and] [the] field|airport in sight", func(captured) string { return "TRAFFIC AP" }).in(categoryTraffic)
	p.command("maintain visual separation [from] [with] [the|that] [traffic]", func(captured) string { return "VISSEP" })
	p.command("caution wake turbulence", func(captured) string { return "CWT" })
	// The traffic to follow, after a wake turbulence advisory.
	p.remark(kindInformational, "follow|following [a|the] {aircraft_type}")

	atis := func(c captured) string { return "ATIS/" + c.str(0) }
	p.command("information {letter} [is] [current]", atis)
	p.command("advise [you] have information {letter}", atis)
	p.command("{letter} [is] [now] current", atis)

	// Where the airport is, and whether the pilot sees it.
	position := func(c captured) string { return fmt.Sprintf("AP/%d/%d", c.int(0), c.int(1)) }
	p.command("[the] airport|field [is|its] [gonna] [will] [be] [at] [your] {clock} o'clock [and] {miles} [miles|mile] [report] [the] [field|airport] [in] [sight]", position).in(categoryLandmark)
	p.command("report [the] [field|airport] in sight [at] [your] {clock} o'clock [and] {miles} [miles|mile]", position).in(categoryLandmark)
	p.command("advise [when] [you] have [the] [field|airport] in sight [at] [your] {clock} o'clock [and] {miles} [miles|mile]", position).in(categoryLandmark)
	p.command("advise [when] [you] have [the] {airport} [international|regional|municipal] [airport|field] in sight [at] [your] {clock} o'clock [and] {miles} [miles|mile]",
		func(c captured) string { return fmt.Sprintf("AP/%d/%d", c.int(1), c.int(2)) }).in(categoryLandmark)
	p.command("{airport} [is] [at] [your] {clock} o'clock [and] {miles} [miles|mile] [report] [the] [field|airport] [in] [sight]",
		func(c captured) string { return fmt.Sprintf("AP/%d/%d", c.int(1), c.int(2)) }).in(categoryLandmark)
	inSight := func(captured) string { return "AP" }
	p.command("[do] have [the] field|airport [in sight]", inSight).in(categoryLandmark)
	p.command("report [the] field|airport in sight", inSight).in(categoryLandmark)
	p.command("[do] have {airport} [in sight]", inSight).in(categoryLandmark)
	p.command("report {airport} in sight", inSight).in(categoryLandmark)
	p.command("advise [when] [you] have [the] field|airport [in sight]", inSight).in(categoryLandmark)
	p.command("advise [when] [you] have [the] {airport} [international|regional|municipal] [airport|field] [in sight]", inSight).in(categoryLandmark)

	// The landmarks of a charted visual approach.
	p.command("[the] {reporting_point} [is|its] [at] [your] {clock} o'clock [and] {miles} [miles|mile] [report] [it] [in] [sight]",
		func(c captured) string { return fmt.Sprintf("RP/%d/%d/%s", c.int(1), c.int(2), c.str(0)) }).in(categoryLandmark)
	p.command("report [the] {reporting_point} in sight", func(c captured) string { return "RP/" + c.str(0) }).in(categoryLandmark)
	p.command("[do] have [the] {reporting_point} [in sight]", func(c captured) string { return "RP/" + c.str(0) }).in(categoryLandmark)
}

func (p *phraseology) defineDiscourseRules() {
	p.remark(kindThen, "then|than")
	// "At four thousand, reduce speed": the next instruction follows the
	// one in progress.
	p.remark(kindThen, "at {thousands}")
	p.remark(kindDisregard, "disregard")
	p.remark(kindCorrection, "correction")

	p.remark(kindAcknowledgment, "roger|wilco|copy|affirm|affirmative")
	p.remark(kindAcknowledgment, "thank you|thanks")
	p.remark(kindAcknowledgment, "hello|hey|hi|howdy")
	// A greeting, which a controller gives when first answering an
	// aircraft, not when sending it away.
	p.remark(kindAcknowledgment, "good morning|afternoon|evening")
	p.remark(kindAcknowledgment, "welcome [back|aboard]")
	p.remark(kindSignOff, "have [a] good|nice|great day|night|evening|one|1")
	p.remark(kindSignOff, "good day|night")
	// The controller's own position: "New York departure".
	p.remark(kindPositionID, "[{facility_word}] [{facility_word}] departure|approach|center").production.build = func(c captured) any {
		// Controllers name themselves when they first answer an aircraft.
		// Later in a transmission the same words are part of something
		// else.
		if c.start-c.d.start > positionIDWithin {
			return nil
		}
		return ""
	}
}

// releaseAtMarker and voidMarker start the release time and the void time
// of a release: a number of minutes, or a UTC time of day and Z. compose
// makes them part of the release.
const (
	releaseAtMarker = "RELAT/"
	voidMarker      = "VOID/"
)

// defineUncontrolledAirportRules defines the instructions to IFR aircraft
// at airports without an operating control tower: departure releases
// (7110.65 4-3-4), cancellation of IFR (4-2-10), and the change to the
// advisory frequency (4-8-8).
func (p *phraseology) defineUncontrolledAirportRules() {
	// "Released" has to be what was said, or "release for departure", as
	// the recognizer sometimes hears it: "stand by for release" says to
	// wait. A release followed by "at" or "in" has a release time, which
	// the rules below read or ask for again.
	saidReleased := func(c captured) bool {
		return c.said("released") || c.said("release") && c.said("departure")
	}
	p.command("[you're|you are] released [for] [departure]", func(c captured) string {
		next := c.end
		for c.d.text(next) == "for" || c.d.text(next) == "departure" {
			next++
		}
		if !saidReleased(c) || c.said("at", "in") || c.d.text(next) == "at" || c.d.text(next) == "in" {
			return ""
		}
		return "REL"
	}).in(categoryRelease)
	// A release time, the earliest the aircraft may go (7110.65 4-3-4c).
	releaseAt := func(c captured) string {
		if !saidReleased(c) {
			return ""
		}
		return fmt.Sprintf("%s%04dZ", releaseAtMarker, c.int(0))
	}
	releaseIn := func(c captured) string {
		if !saidReleased(c) {
			return ""
		}
		return fmt.Sprintf("%s%d", releaseAtMarker, c.int(0))
	}
	// Without its time, a release is withheld until the pilot hears it.
	timeOrSayAgain := func(r *rule, c category) {
		p.sayAgainRule(r.in(c), "TIME").withholds = true
	}
	timeOrSayAgain(p.command("[you're|you are] released [for] [departure] at {zulu_time} [zulu]", releaseAt), categoryRelease)
	timeOrSayAgain(p.command("[you're|you are] released [for] [departure] in {void_minutes} minute|minutes", releaseIn), categoryRelease)

	voidAt := func(c captured) string { return fmt.Sprintf("%s%04dZ", voidMarker, c.int(0)) }
	voidIn := func(c captured) string { return fmt.Sprintf("%s%d", voidMarker, c.int(0)) }
	timeOrSayAgain(p.command("[clearance] void if not off by {zulu_time} [zulu]", voidAt), categoryVoidTime)
	timeOrSayAgain(p.command("[clearance] void if not off in {void_minutes} minute|minutes", voidIn), categoryVoidTime)
	timeOrSayAgain(p.command("void time {zulu_time} [zulu]", voidAt), categoryVoidTime)
	timeOrSayAgain(p.command("if not off by {zulu_time} [zulu]", voidAt), categoryVoidTime)
	timeOrSayAgain(p.command("if not off in {void_minutes} minute|minutes", voidIn), categoryVoidTime)
	// What the pilot does if not off, and the time check that goes with a
	// void time given as a time of day.
	p.remark(kindInformational, "advise [{facility_word}] [approach|departure|center] [not|no] later than {zulu_time} [zulu] [of] [intentions]")
	p.remark(kindInformational, "advise [{facility_word}] [approach|departure|center] [of] [intentions] within {void_minutes} minute|minutes")
	p.remark(kindInformational, "time [now] {zulu_time} [zulu]")
	// A heading or direct-to that follows is for after takeoff, as any is
	// for an aircraft on the ground.
	p.remark(kindInformational, "on departure")

	// A standby or a hold for release may say how long the wait is: the
	// departure delay of 7110.65 4-3-4b, or "standby two minutes". Either
	// may say why.
	minutes := func(cmd string) func(c captured) string {
		return func(c captured) string { return fmt.Sprintf("%s%d", cmd, c.int(0)) }
	}
	p.command("standby|stand by", func(captured) string { return "STBY" })
	p.command("standby|stand by for [your] release", func(captured) string { return "STBY" })
	p.command("standby|stand by [for] [your] [release] [expect] {void_minutes} minute|minutes [departure] [delay]",
		minutes("STBY"))
	p.command("hold for release", func(captured) string { return "HFR" }).in(categoryRelease)
	p.command("hold for release [expect] {void_minutes} minute|minutes [departure] [delay]",
		minutes("HFR")).in(categoryRelease)
	p.remark(kindInformational, "for [inbound|arriving|landing|departing] traffic")

	cancellation := func(captured) string { return "REPCIFR" }
	p.command("report [your] [ifr] cancellation [of] [your] [ifr] [flight plan] [in the air] [or] [on the ground] "+
		"[on] [this frequency] [or] [with|through|via] [flight service|radio]", cancellation)
	p.command("report [your] [ifr] cancellation [of] [your] [ifr] [flight plan] on {frequency} "+
		"[or] [with|through|via] [flight service|radio]", cancellation)
	p.command("report [your] [ifr] cancellation [of] [your] [ifr] [flight plan] in the air or on the ground", cancellation)
	p.remark(kindAcknowledgment, "ifr cancellation received")
	p.remark(kindAcknowledgment, "cancellation received")

	// Approval to leave the frequency. "Radar service terminated" says the
	// same; see compose.
	advisory := func(captured) string { return "FC" }
	p.command("change to advisory [frequency] approved", advisory).in(categoryContact)
	p.command("frequency change approved", advisory).in(categoryContact)
}
