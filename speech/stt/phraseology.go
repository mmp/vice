// speech/stt/phraseology.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	av "github.com/mmp/vice/aviation"
)

// phraseology is the grammar of what a controller says to an aircraft,
// together with the rules that stand for whole instructions.
type phraseology struct {
	*grammar
	rules []*rule
}

// thePhraseology returns the phraseology, built on first use.
var thePhraseology = sync.OnceValue(func() *phraseology {
	p := &phraseology{grammar: newGrammar()}
	p.defineSlots()
	p.defineSpeedRules()
	p.defineAltitudeRules()
	p.defineHeadingRules()
	p.defineRouteRules()
	p.defineApproachRules()
	p.defineRadioRules()
	p.defineUncontrolledAirportRules()
	p.defineAdvisoryRules()
	p.defineDiscourseRules()
	return p
})

// command adds a rule for an instruction. build returns the command, or
// several separated by spaces, or "" if the reading is not acceptable.
func (p *phraseology) command(template string, build func(c captured) string) *rule {
	prod := p.define("instruction", template, func(c captured) any {
		if s := build(c); s != "" {
			return s
		}
		return nil
	})
	r := &rule{production: prod}
	p.rules = append(p.rules, r)
	return r
}

// remark adds a rule for words that are understood but that give the
// pilot nothing to do.
func (p *phraseology) remark(kind ruleKind, template string) *rule {
	prod := p.define("instruction", template, func(captured) any { return "" })
	r := &rule{production: prod, kind: kind}
	p.rules = append(p.rules, r)
	return r
}

// incompleteScale is the fraction of the evidence for the opening words
// of an instruction that counts when its value was not understood. It is
// small so that any complete reading of the same words wins.
const incompleteScale = 0.5

// in sets the rule's category.
func (r *rule) in(c category) *rule {
	r.category = c
	return r
}

// then marks the rule as one whose command has a "then" form.
func (r *rule) then() *rule {
	r.sequenced = true
	return r
}

// withoutVerb marks the rule as one for a value said without its verb.
func (r *rule) withoutVerb() *rule {
	r.verbless = true
	return r
}

// scaled multiplies the evidence of the rule's readings.
func (r *rule) scaled(s float32) *rule {
	r.scale = s
	return r
}

// orSayAgain adds a companion rule that matches the words of the
// template before its first value and asks the pilot to have that value
// said again. what names the value: "ALTITUDE", "HEADING".
func (p *phraseology) orSayAgain(r *rule, what string) *rule {
	p.sayAgainRule(r, what)
	return r
}

// sayAgainRule adds and returns the companion rule that orSayAgain adds.
func (p *phraseology) sayAgainRule(r *rule, what string) *rule {
	// The opening words run up to the first slot that is not optional.
	depth, end := 0, -1
	for i, c := range r.template {
		switch c {
		case '[':
			depth++
		case ']':
			depth--
		case '{':
			if depth == 0 && end < 0 {
				end = i
			}
		}
	}
	if end <= 0 {
		panic(fmt.Sprintf("stt: template %q has no opening words", r.template))
	}
	prod := p.define("instruction", strings.TrimSpace(r.template[:end]), func(captured) any { return "SAYAGAIN/" + what })
	prod.scale = incompleteScale
	companion := &rule{production: prod, incomplete: true, category: r.category}
	p.rules = append(p.rules, companion)
	return companion
}

// defineSlots registers the slots that read values from the transcript.
func (p *phraseology) defineSlots() {
	number := func(name string, interpret func(d *decoding, r numberReading) (quantity, bool)) {
		p.slot(name, func(d *decoding, pos int) []match {
			return d.readQuantity(pos, func(r numberReading) (quantity, bool) { return interpret(d, r) })
		})
	}
	ranged := func(name string, lo, hi int) {
		interpret := interpretRange(lo, hi)
		number(name, func(_ *decoding, r numberReading) (quantity, bool) { return interpret(r) })
	}

	number("heading", func(_ *decoding, r numberReading) (quantity, bool) { return interpretHeading(r) })
	number("full_heading", func(_ *decoding, r numberReading) (quantity, bool) {
		if len(r.digits) != 3 {
			return quantity{}, false
		}
		return interpretHeading(r)
	})
	number("speed", func(d *decoding, r numberReading) (quantity, bool) { return d.interpretSpeed(r) })
	number("mach", func(_ *decoding, r numberReading) (quantity, bool) { return interpretMach(r) })
	number("flight_level", func(_ *decoding, r numberReading) (quantity, bool) { return interpretFlightLevel(r) })
	// A flight level where "flight level" was not understood: the digits
	// have to be those of one. The first takes three digits as they were
	// heard, and the second also takes four that a repair makes three.
	number("full_flight_level", func(_ *decoding, r numberReading) (quantity, bool) {
		if in, ok := interpretFlightLevel(r); ok && len(r.digits) == 3 && in.value >= lowestFlightLevel {
			return in, true
		}
		return quantity{}, false
	})
	number("repaired_flight_level", func(_ *decoding, r numberReading) (quantity, bool) {
		if in, ok := interpretFlightLevel(r); ok && len(r.digits) >= 3 && in.value >= lowestFlightLevel {
			return in, true
		}
		return quantity{}, false
	})
	ranged("clock", 1, 12)
	ranged("miles", 1, 99)
	ranged("final_miles", lowestFinalMiles, highestFinalMiles)
	p.slot("vague_final_miles", (*decoding).readVagueFinalMiles)
	p.slot("runway_id", func(d *decoding, pos int) []match {
		var ms []match
		for _, r := range d.readRunways(pos) {
			// Three digits name an assault strip only at an airport that has
			// one. Elsewhere the third digit starts the next number.
			if len(r.base) == 3 && !d.visualRunways()[r.base+r.side] {
				continue
			}
			if id, ok := av.ParseRunwayID(r.base + r.side); ok {
				ms = append(ms, match{end: r.end, evidence: r.evidence + r.sideEv, values: []any{string(id)}})
			}
		}
		return ms
	})
	ranged("degrees", 1, 45)
	ranged("speed_change", 5, 50)
	ranged("minutes", 1, 10)
	ranged("void_minutes", 1, 60)
	// A UTC time of day, four digits said one by one: "one four three
	// five".
	number("zulu_time", func(_ *decoding, r numberReading) (quantity, bool) {
		v := r.value()
		if len(r.digits) != 4 || v/100 > 23 || v%100 > 59 {
			return quantity{}, false
		}
		return quantity{v, qualityExact}, true
	})
	ranged("digit", 1, 9)

	// An altitude where three bare digits are a flight level, and one
	// where they would be a speed.
	p.slot("any_altitude", func(d *decoding, pos int) []match { return d.readAltitude(pos, true) })
	p.slot("low_altitude", func(d *decoding, pos int) []match { return d.readAltitude(pos, false) })
	p.slot("thousands", func(d *decoding, pos int) []match { return d.readThousands(pos, false) })
	p.slot("squawk", (*decoding).readSquawk)
	p.slot("frequency", (*decoding).readFrequency)
	p.slot("altimeter", (*decoding).readAltimeter)
	p.slot("altimeter_setting", (*decoding).readAltimeterSetting)
	p.slot("unknown_name", (*decoding).readUnknownName)
	p.slot("fix", (*decoding).readFix)
	// A fix after the words that say what the instruction does with it.
	p.slot("fix_direct", fixReader(FixDirect, true))
	p.slot("fix_depart", fixReader(FixDepart, true))
	p.slot("fix_until", fixReader(FixUntil, true))
	p.slot("fix_cross", fixReader(FixCross, false))
	p.slot("fix_at", fixReader(FixAt, false))
	p.slot("sure_fix", (*decoding).readSureFix)
	p.slot("unknown_word", (*decoding).readUnknownWord)
	p.filler("misheard_words", (*decoding).readMisheardWords)
	p.filler("misheard_radar", (*decoding).readMisheardRadar)
	p.slot("approach", (*decoding).readApproach)
	p.slot("named_approach", (*decoding).readNamedApproach)
	p.slot("visual_runway", (*decoding).readVisualRunway)
	p.slot("arrival_runway", (*decoding).readArrivalRunway)
	p.slot("lahso_runway", (*decoding).readLAHSORunway)
	p.slot("letter", (*decoding).readLetter)
	p.slot("airport", (*decoding).readAirport)
	p.slot("reporting_point", (*decoding).readReportingPoint)
	p.slot("sid", readSID)
	p.slot("star", readSTAR)
	p.slot("compass", (*decoding).readCompass)
	p.slot("airway", (*decoding).readAirway)
	p.slot("aircraft_type", (*decoding).readAircraftType)
	p.slot("any_word", (*decoding).readAnyWord)
	p.slot("facility_word", (*decoding).readFacilityWord)
	p.slot("facility_frequency", (*decoding).readFacilityFrequency)
	p.slot("traffic", (*decoding).readTraffic)
	p.slot("traffic_in_sight", (*decoding).readTrafficInSight)

	// Altitudes are also spoken with "flight level" in front.
	level := func(c captured) any { return c.int(0) }
	for _, name := range []string{"altitude", "altitude_fl"} {
		p.define(name, "flight level {flight_level}", level)
		p.define(name, "fl {flight_level}", level)
	}
	// "Flight level", not understood, before three digits that would
	// otherwise be a speed. An aircraft in the flight levels is given
	// another one, and what comes before the digits of a speed is "speed",
	// which is understood.
	p.define("altitude", "{misheard_words} {full_flight_level}", func(c captured) any {
		if c.d.aircraft.Altitude < lowestFlightLevel*100 {
			return nil
		}
		return c.int(1)
	})
	p.define("altitude", "{low_altitude} [feet]", level)
	p.define("altitude_fl", "{any_altitude} [feet]", level)

	p.define("turns", "left [turns|turn]", func(captured) any { return "L" })
	p.define("turns", "right [turns|turn]", func(captured) any { return "R" })
	// The request to look for the traffic, which ends an advisory.
	p.define("traffic_report", "report|reported [it|him|them|that|traffic] [in] sight|set", func(captured) any { return "" })
	p.define("traffic_report", "[do] [you] have it|him|them|that|traffic [in] sight|set", func(captured) any { return "" })
	// The other aircraft sees this one and keeps clear of it.
	p.define("other_has_us", "[has|have] you in sight [and] [will] maintain visual separation", func(captured) any { return "" })
}

// altitudeTolerance is how far, in feet, an aircraft can be on the wrong
// side of an altitude it is told to climb or descend to before the
// instruction is taken to be misheard.
const altitudeTolerance = 500

// contradictedMarker starts the result of a climb or descent that the
// aircraft's altitude contradicts and whose verb was not heard exactly.
// The altitude in hundreds of feet follows it.
const contradictedMarker = "CONTRADICTED/"

// descendTo returns the command for a descent to an altitude. If the
// aircraft is already below it, something was misheard. When "descend"
// was heard as such, it is the altitude. Otherwise the words around the
// instruction decide; see contradictedMarker.
func descendTo(c captured, alt int) string {
	if alt*100 > c.d.aircraft.Altitude+altitudeTolerance {
		if !c.said("descend", "descending", "descended") {
			return fmt.Sprintf("%s%d", contradictedMarker, alt)
		}
		return "SAYAGAIN/ALTITUDE"
	}
	return fmt.Sprintf("D%d", alt)
}

// climbTo returns the command for a climb to an altitude; see descendTo.
func climbTo(c captured, alt int) string {
	if alt*100 < c.d.aircraft.Altitude-altitudeTolerance {
		// The recognizer writes "one two thousand" as 1200. For a climb
		// from above 1,200 feet it can only be that.
		if said := alt * 10; alt >= 10 && alt <= highestThousands && c.said(strconv.Itoa(alt*100)) &&
			said*100 >= c.d.aircraft.Altitude-altitudeTolerance {
			return fmt.Sprintf("C%d", said)
		}
		if !c.said("climb", "climbing", "climbed") {
			return fmt.Sprintf("%s%d", contradictedMarker, alt)
		}
		return "SAYAGAIN/ALTITUDE"
	}
	return fmt.Sprintf("C%d", alt)
}

func (p *phraseology) defineAltitudeRules() {
	descend := func(c captured) string { return descendTo(c, c.int(0)) }
	climb := func(c captured) string { return climbTo(c, c.int(0)) }

	p.orSayAgain(p.command("descend|descending|descended [and] maintain {altitude_fl}", descend).in(categoryAltitude).then(),
		"ALTITUDE")
	p.orSayAgain(p.command("descend|descending|descended [and] [to] {altitude_fl}", descend).in(categoryAltitude).then(),
		"ALTITUDE")
	p.orSayAgain(p.command("climb|climbing|climbed [and] maintain {altitude_fl}", climb).in(categoryAltitude).then(),
		"ALTITUDE")
	p.command("climb|climbing|climbed [and] [to] {altitude_fl}", climb).in(categoryAltitude).then()
	// "Flight level", not understood, before digits that are a flight
	// level only after a repair. The verb says which way the aircraft
	// goes, and the level must lie that way.
	p.command("descend|descending|descended [and] [maintain] {misheard_words} {repaired_flight_level}", func(c captured) string {
		if level := c.int(1); level*100 <= c.d.aircraft.Altitude+altitudeTolerance {
			return fmt.Sprintf("D%d", level)
		}
		return ""
	}).in(categoryAltitude).then()
	p.command("climb|climbing|climbed [and] [maintain] {misheard_words} {repaired_flight_level}", func(c captured) string {
		if level := c.int(1); level*100 >= c.d.aircraft.Altitude-altitudeTolerance {
			return fmt.Sprintf("C%d", level)
		}
		return ""
	}).in(categoryAltitude).then()

	// A number before "knots" is a speed.
	maintain := func(c captured) string {
		if c.d.text(c.end) == "knots" {
			return ""
		}
		return fmt.Sprintf("A%d", c.int(0))
	}
	p.command("maintain [at] {altitude}", maintain).in(categoryAltitude).then()
	// "Level" alone marks a flight level.
	p.command("maintain level {flight_level}", maintain).in(categoryAltitude)

	// An altitude said in thousands or as a flight level needs no verb to
	// be understood, and
	// one before "until established" belongs to an approach clearance.
	established := " until|till established|establishing [on|from|onto|of] [the] [localizer|glideslope|glide|slope|final] [approach] [course]"
	p.command("{thousands} [feet]", maintain).in(categoryAltitude).withoutVerb()
	p.command("flight level {flight_level}", maintain).in(categoryAltitude).withoutVerb()
	p.command("{thousands} [feet]"+established, maintain).in(categoryAltitude).withoutVerb()
	p.command("maintain [at] {altitude}"+established, maintain).in(categoryAltitude)
	p.remark(kindInformational, established[1:])
	p.remark(kindInformational, "expect further clearance")

	// Expedite, and its synonym "best rate", and "good rate". Through an
	// altitude, the rate holds until the aircraft passes it. To an altitude,
	// the altitude is assigned and then the rate, in that order, because an
	// altitude restated after a rate cancels it (7110.65 2-1-5). rate is the
	// command, ED or GRD, without its last letter.
	rateTo := func(rate string, assign func(captured, int) string) func(c captured) string {
		return func(c captured) string {
			cmd := assign(c, c.int(0))
			if letter, _, ok := altitudeCommand(cmd); ok {
				return cmd + " " + rate + string(letter)
			}
			return cmd
		}
	}
	// Without a verb, the altitude gives the direction.
	toAltitude := func(c captured, alt int) string {
		if alt*100 > c.d.aircraft.Altitude {
			return climbTo(c, alt)
		}
		return descendTo(c, alt)
	}
	for _, verb := range []string{"expedite", "best rate"} {
		p.command(verb+" descent|descend through {altitude_fl}", func(c captured) string {
			return fmt.Sprintf("ED%d", c.int(0))
		})
		p.command(verb+" climb through {altitude_fl}", func(c captured) string { return fmt.Sprintf("EC%d", c.int(0)) })
		p.command(verb+" descent|descend [down] [to] {altitude_fl}", rateTo("E", descendTo))
		p.command(verb+" climb [up] [to] {altitude_fl}", rateTo("E", climbTo))
		p.command(verb+" descent|descend", func(c captured) string {
			if ac := c.d.aircraft; ac.State == stateDeparture && len(ac.CandidateApproaches) == 0 {
				return ""
			}
			return "ED"
		})
		p.command(verb+" climb", func(c captured) string {
			// An arrival doesn't climb, unless it took off here and may still
			// be climbing out.
			if ac := c.d.aircraft; (ac.State == stateArrival || ac.State == stateClearedApproach) && !ac.DepartedHere {
				return ""
			}
			return "EC"
		})
	}
	p.command("expedite [down|up] [to] {altitude}", rateTo("E", toAltitude))
	// "Expedite" alone takes its direction from the altitude instruction
	// next to it, and "expedite the right turn" is for the heading or
	// direct after it; see compose. The words after "expedite" are left
	// for the heading.
	p.command("expedite", func(c captured) string {
		if t := c.d.text(c.end); t == "climb" || t == "descent" || t == "descend" {
			return ""
		}
		dir, p := "", c.end
		for ; slices.Contains([]string{"the", "your", "left", "right", "hand"}, c.d.text(p)); p++ {
			if t := c.d.text(p); t == "left" || t == "right" {
				dir = strings.ToUpper(t[:1])
			}
		}
		if c.d.text(p) == "turn" {
			return expediteTurnMarker + dir
		}
		return expediteMarker
	})

	p.command("good rate [of] descent|descend", func(captured) string { return "GRD" })
	p.command("good rate [of] climb", func(captured) string { return "GRC" })
	p.command("good rate through {altitude_fl}", func(c captured) string { return fmt.Sprintf("GR%d", c.int(0)) })
	p.command("good rate [of] descent|descend [down] [to] {altitude_fl}", rateTo("GR", descendTo))
	p.command("good rate [of] climb [up] [to] {altitude_fl}", rateTo("GR", climbTo))
	p.command("good rate [down|up] [to] {altitude}", rateTo("GR", toAltitude))

	p.command("say altitude", func(captured) string { return "SA" })
	// Above the lowest usable flight level (7110.65 5-2-15, 6-6-1).
	p.command("say flight level", func(captured) string { return "SA" })

	// At the pilot's discretion (AIM 4-4-10c): "descend at pilot's
	// discretion, maintain six thousand".
	const discretion = "pilot's|pilots|pilot|your discretion"
	atDiscretion := func(c captured, alt int) string {
		cmd := descendTo(c, alt)
		if c.said("climb", "climbing") {
			cmd = climbTo(c, alt)
		}
		if cmd[0] != 'C' && cmd[0] != 'D' {
			return cmd
		}
		return cmd + "/PD"
	}
	pd := func(c captured) string { return atDiscretion(c, c.int(0)) }
	p.command("descend|descending|climb|climbing [at] [the] "+discretion+" [and] maintain {altitude_fl}", pd).in(categoryAltitude).then()
	p.command("[at] [the] "+discretion+" descend|climb [and] maintain {altitude_fl}", pd).in(categoryAltitude).then()
	p.command("descend|climb [and] maintain {altitude_fl} [at] [the] "+discretion, pd).in(categoryAltitude).then()
	// Promptly to the first altitude and from there at the pilot's
	// discretion: "descend now to flight level two eight zero, then
	// descend at pilot's discretion, maintain flight level two four zero".
	afterReaching := func(now, final int) func(c captured) string {
		return func(c captured) string {
			cmd := atDiscretion(c, c.int(final))
			first := c.int(now)
			if !strings.HasSuffix(cmd, "/PD") || (first-c.int(final))*(first*100-c.d.aircraft.Altitude) >= 0 {
				return cmd
			}
			return fmt.Sprintf("%s%d", cmd, first)
		}
	}
	p.command("descend|climb now [and] [maintain] [to] {altitude_fl} then descend|climb [at] [the] "+discretion+" [and] maintain {altitude_fl}",
		afterReaching(0, 1)).in(categoryAltitude).then()
	p.command("descend|climb now [and] maintain {altitude_fl} "+discretion+" after reaching {altitude_fl}",
		afterReaching(1, 0)).in(categoryAltitude).then()

	// VFR aircraft.
	p.command("[maintain] [vfr] altitude [is] [at] [your] discretion", func(c captured) string {
		if !c.d.aircraft.VFR && c.d.aircraft.State != stateVFR && !c.said("vfr") {
			return ""
		}
		return "VFR/A"
	})
	p.command("maintain vfr", func(captured) string { return "VFR" })
	// An altitude after "VFR" with neither "maintain" nor "at" is that of
	// VFR traffic: "traffic ... a VFR, three thousand eight hundred".
	vfrAt := func(c captured) string { return fmt.Sprintf("VFR/A%d", c.int(0)) }
	p.command("maintain vfr [at] {altitude}", vfrAt).in(categoryAltitude)
	p.command("vfr at {altitude}", vfrAt).in(categoryAltitude)
	p.command("[maintain] vfr at or below {altitude}", func(c captured) string {
		return fmt.Sprintf("VFR/A%d-", c.int(0))
	}).in(categoryAltitude)

	p.defineProcedureRules()
}

// defineProcedureRules adds climbing via a SID and descending via a STAR,
// with their "except maintain" qualifiers (7110.65 4-5-7 and 5-7-2).
func (p *phraseology) defineProcedureRules() {
	// The exceptions: an altitude is an argument of the via command, and a
	// speed is the same instruction as a separate speed assignment.
	type exception struct{ altitude, speed string }
	altitude := func(c captured) any { return exception{altitude: fmt.Sprintf("/A%d", c.int(0))} }
	speed := func(c captured) any { return exception{speed: " " + c.str(0)} }
	both := func(alt, spd int) func(c captured) any {
		return func(c captured) any {
			return exception{altitude: fmt.Sprintf("/A%d", c.int(alt)), speed: " " + c.str(spd)}
		}
	}
	p.define("except", "except maintain {altitude_fl}", altitude)
	// "Except" lost: "climb via the SID, maintain flight level one niner
	// zero". "Climb and maintain" after the procedure is an instruction of
	// its own.
	p.define("except", "maintain {altitude_fl}", func(c captured) any {
		if prev := c.d.text(c.start - 1); prev == "and" || prev == "climb" || prev == "descend" {
			return nil
		}
		return altitude(c)
	})
	p.define("except", "except {speed_limit}", speed)
	p.define("except", "except [maintain] speed {speed_value}", func(c captured) any { return exception{speed: " S" + c.str(0)} })
	p.define("except", "except maintain {altitude_fl} [and] {speed_limit}", both(0, 1))
	p.define("except", "except {speed_limit} [and] [maintain] {altitude_fl}", both(1, 0))

	via := func(cmd string, allowed func(ac *Aircraft, alt int) bool) func(c captured) string {
		return func(c captured) string {
			if !c.has(1) {
				if !allowed(c.d.aircraft, -1) {
					return ""
				}
				return cmd
			}
			ex := c.values[1].(exception)
			if ex.altitude != "" {
				var alt int
				fmt.Sscanf(ex.altitude, "/A%d", &alt)
				if !allowed(c.d.aircraft, alt) {
					return "SAYAGAIN/ALTITUDE" + ex.speed
				}
			}
			return cmd + ex.altitude + ex.speed
		}
	}
	// via0 adapts a via command to a template that names no procedure.
	via0 := func(build func(c captured) string) func(c captured) string {
		return func(c captured) string {
			c.values = append([]any{""}, c.values...)
			return build(c)
		}
	}
	climbVia := via("CVS", func(ac *Aircraft, alt int) bool {
		return (ac.State == stateDeparture || ac.SID != "") && (alt < 0 || alt*100 >= ac.Altitude-altitudeTolerance)
	})
	descendVia := via("DVS", func(ac *Aircraft, alt int) bool {
		return alt < 0 || alt*100 <= ac.Altitude+altitudeTolerance
	})

	p.command("climb|climbing via [the] {sid} [departure] [{except}]", climbVia).in(categoryAltitude)
	// The recognizer writes "SID" as "six".
	p.command("climb|climbing via [the] sid|six [{except}]", via0(climbVia)).in(categoryAltitude)
	p.command("fly the {sid} [departure] [{except}]", climbVia).in(categoryAltitude)
	p.command("fly the sid|six [{except}]", via0(climbVia)).in(categoryAltitude)
	// The STAR's runway transition, by runway or by the direction of
	// landing: "R22L", "LS".
	p.define("star_transition", "[{airport}] landing|lands north|south|east|west [flow]", func(c captured) any {
		for _, dir := range []string{"north", "south", "east", "west"} {
			if c.said(dir) {
				return "L" + strings.ToUpper(dir[:1])
			}
		}
		return nil
	})
	p.define("star_transition", "runway {runway_id} transition", func(c captured) any { return "R" + c.str(0) })
	// withTransition adapts a descend via command to a template whose
	// second value is the runway transition, if one was said. The
	// transition goes with DVS, ahead of an excepted speed.
	withTransition := func(build func(c captured) string) func(c captured) string {
		return func(c captured) string {
			transition := c.values[1]
			c.values = append([]any{c.values[0]}, c.values[2:]...)
			cmd := build(c)
			if transition == nil || !strings.HasPrefix(cmd, "DVS") {
				return cmd
			}
			dvs, rest, _ := strings.Cut(cmd, " ")
			return strings.TrimSpace(dvs + "/" + transition.(string) + " " + rest)
		}
	}

	p.command("descend|descending via [the] {star} [arrival] [{star_transition}] [{except}]", withTransition(descendVia)).in(categoryAltitude)
	p.command("descend|descending via [the] star|stars|arrival [{star_transition}] [{except}]", via0(withTransition(descendVia))).in(categoryAltitude)
	// The STAR can go unnamed when the exception is said (7110.65 4-5-7h).
	p.command("descend|descending via {except}", via0(descendVia)).in(categoryAltitude)
	// "Via the (STAR) arrival" says enough even when "descend" is lost.
	p.command("via [the] {star} arrival [{star_transition}] [{except}]", withTransition(descendVia)).in(categoryAltitude)
	// The name of the procedure, not understood. An altitude after it can
	// only be the one to maintain.
	p.command("descend|descending via [the] {unknown_name} arrival [{star_transition}] [{except}]", withTransition(descendVia)).in(categoryAltitude)
	p.command("climb|climbing via [the] {unknown_name} [departure] {thousands}", func(c captured) string {
		c.values[1] = exception{altitude: fmt.Sprintf("/A%d", c.int(1))}
		return climbVia(c)
	}).in(categoryAltitude)
}

// speedCommand returns the command for a speed assignment. steps is the
// assignment as it appears after the "S": "250", "210+/U5DME". A first
// speed far below what the aircraft can fly was misheard.
func speedCommand(c captured, steps string) string {
	first := steps[:strings.IndexFunc(steps+"/", func(r rune) bool { return r < '0' || r > '9' })]
	if spd, err := strconv.Atoi(first); err == nil {
		if lowest := c.d.aircraft.minimumSpeed(); lowest > 0 && 4*spd < 3*lowest {
			return "SAYAGAIN/SPEED"
		}
	}
	return "S" + steps
}

func (p *phraseology) defineSpeedRules() {
	// A speed, possibly as a limit.
	p.define("speed_value", "{speed} [knots]", func(c captured) any { return strconv.Itoa(c.int(0)) })
	p.define("speed_value", "{speed} [knots] or greater|better", func(c captured) any { return strconv.Itoa(c.int(0)) + "+" })
	p.define("speed_value", "{speed} [knots] or less", func(c captured) any { return strconv.Itoa(c.int(0)) + "-" })

	// Where a speed assignment ends: at a fix, at a distance from the
	// runway.
	p.define("until_fix", "until|till|til|unto [the] {fix_until}", func(c captured) any { return "/U" + c.str(0) })
	p.define("until", "until|till|til|unto [the] {fix_until}", func(c captured) any { return "/U" + c.str(0) })
	p.define("until", "until|till|til|unto|to [the|a] {miles} dme", func(c captured) any {
		return fmt.Sprintf("/U%dDME", c.int(0))
	})
	finalMiles := func(c captured) any { return fmt.Sprintf("/U%d", c.int(0)) }
	p.define("until", "until|till|til|unto|to [the|a] {final_miles} mile|miles final", finalMiles)
	p.define("until", "until|till|til|unto [the|a] {vague_final_miles} mile|miles final", finalMiles)
	// A distance with no "mile final" after it is one only if it was heard
	// as a number: a word that sounds like one may be a fix. Five is the
	// usual distance; after it the likeliest end of a speed is the final
	// approach fix, so a distance next to five is taken only if the word
	// does not sound like that fix ("until nine" for NIMOY), and one
	// farther from five is not taken at all.
	p.define("until", "until|till|til|unto [the|a] {final_miles}", func(c captured) any {
		v := c.int(0)
		if !isNumberWord(c.d.text(c.end-1)) || v > highestBareMiles ||
			v != usualFinalMiles && c.d.soundsLikeFAF(c.end-1) {
			return nil
		}
		return fmt.Sprintf("/U%d", v)
	})
	p.define("until", "to {fix}", func(c captured) any { return "/U" + c.str(0) })
	faf := func(captured) any { return "/UFAF" }
	// "The" is required: a garbled fix name sounds enough like "marker".
	p.define("until", "until|till|til|unto|to the final approach fix", faf)
	p.define("until", "until|till|til|unto|to the [outer] marker", faf)
	p.define("until", "until|till|til|unto [the|a] {final_miles} mile|miles correction {final_miles} [mile|miles] [final]",
		func(c captured) any { return fmt.Sprintf("/U%d", c.int(1)) })

	// A speed assignment: one speed, or several that each hold until a
	// fix.
	p.define("speed_steps", "{speed_value}", func(c captured) any { return c.str(0) })
	p.define("speed_steps", "{speed_value} {until}", func(c captured) any { return c.str(0) + c.str(1) })
	p.define("speed_steps", "{speed_value} {until_fix} [then] [speed] [to] {speed_steps}", func(c captured) any {
		return c.str(0) + c.str(1) + "/" + c.str(2)
	})
	// "Until advised" and "for now" name no end.
	p.define("speed_steps", "{speed_value} until|till advised|further [notice]", func(c captured) any { return c.str(0) })
	p.define("speed_steps", "{speed_value} for now", func(c captured) any { return c.str(0) })

	assign := func(c captured) string { return speedCommand(c, c.str(0)) }
	p.command("reduce|slow|increase [speed] [to] {speed_steps}", assign).in(categorySpeed).then()
	p.command("speed [to] {speed_steps}", assign).in(categorySpeed).then()
	p.orSayAgain(p.command("maintain [speed] {speed_steps}", assign).in(categorySpeed).then(), "SPEED")
	p.command("do not exceed {speed} [knots]", func(c captured) string {
		return speedCommand(c, strconv.Itoa(c.int(0))+"-")
	}).in(categorySpeed).then()
	// A speed that is marked as one needs no verb.
	p.command("{speed} knots [or greater|better|less] {until}", func(c captured) string {
		mod := ""
		if c.said("greater", "better") {
			mod = "+"
		} else if c.said("less") {
			mod = "-"
		}
		return speedCommand(c, strconv.Itoa(c.int(0))+mod+c.str(1))
	}).in(categorySpeed)
	// "Cleared ILS runway two two left approach, one seven zero knots."
	// Without "until", the reading counts for less, so that "maintain"
	// keeps the speed when the words can be read with it.
	p.command("{speed} knots", func(c captured) string {
		return speedCommand(c, strconv.Itoa(c.int(0)))
	}).in(categorySpeed).scaled(incompleteScale)
	p.command("{speed} [knots] or greater|better [{until}]", func(c captured) string {
		steps := strconv.Itoa(c.int(0)) + "+"
		if c.has(1) {
			steps += c.str(1)
		}
		return speedCommand(c, steps)
	}).in(categorySpeed).then()
	p.command("{speed} [knots] or less [{until}]", func(c captured) string {
		steps := strconv.Itoa(c.int(0)) + "-"
		if c.has(1) {
			steps += c.str(1)
		}
		return speedCommand(c, steps)
	}).in(categorySpeed).then()
	// "Speed eight": a value was said but is not a speed.
	p.command("speed [to] {digit}", func(captured) string { return "SAYAGAIN/SPEED" }).in(categorySpeed)
	// "Have you maintained two two zero knots" assigns the speed.
	p.command("maintained {speed} knots", func(c captured) string { return speedCommand(c, strconv.Itoa(c.int(0))) }).in(categorySpeed)
	// "Maintain that until Dennis" extends the speed just assigned; see
	// compose.
	p.command("maintain that|it {until}", func(c captured) string { return untilMarker + c.str(0) })
	// A change by a number of knots, which "knots" marks: "reduce speed
	// twenty knots" (7110.65 5-7-2).
	p.command("reduce|slow|increase [your] [speed] [by] {speed_change} knots", func(c captured) string {
		sign := "-"
		if c.said("increase") {
			sign = "+"
		}
		return "S" + sign + strconv.Itoa(c.int(0))
	}).in(categorySpeed).then()

	p.command("[maintain] slowest|minimum practical|possible|approach [speed]", func(captured) string { return "SMIN" }).in(categorySpeed)
	p.command("[maintain] minimum speed", func(captured) string { return "SMIN" }).in(categorySpeed)
	p.command("reduce|slow [to] [your] final|minimum [approach] [speed]", func(captured) string { return "SMIN" }).in(categorySpeed)
	p.command("[maintain] maximum|best forward [speed]", func(captured) string { return "SMAX" }).in(categorySpeed)
	p.command("[maintain] maximum speed", func(captured) string { return "SMAX" }).in(categorySpeed)
	p.command("[maintain] present speed", func(captured) string { return "SPRES" }).in(categorySpeed)

	cancel := func(captured) string { return "S" }
	p.command("cancel speed [restrictions|restriction]", cancel).in(categorySpeed)
	p.command("resume normal speed", cancel).in(categorySpeed)
	p.command("speed [at] [your] discretion", cancel).in(categorySpeed)
	// Published speeds apply again (7110.65 5-7-4).
	p.command("resume published speed|speeds", func(captured) string { return "SPUB" }).in(categorySpeed)
	p.command("comply [with] speed restrictions|restriction", func(captured) string { return "SPUB" }).in(categorySpeed)
	p.command("delete|no speed restrictions|restriction", cancel).in(categorySpeed)

	p.command("say speed|airspeed", func(captured) string { return "SS" })
	p.command("say indicated [speed|airspeed]", func(captured) string { return "SI" })
	p.command("say mach [number]", func(captured) string { return "SM" })

	// Mach numbers.
	p.define("mach_value", "mach [point] {mach}", func(c captured) any { return strconv.Itoa(c.int(0)) })
	p.define("mach_value", "mach [point] {mach} or greater|better", func(c captured) any { return strconv.Itoa(c.int(0)) + "+" })
	p.define("mach_value", "mach [point] {mach} or less", func(c captured) any { return strconv.Itoa(c.int(0)) + "-" })
	mach := func(c captured) string { return "M" + c.str(0) }
	p.command("[maintain] {mach_value}", mach).in(categorySpeed)
	p.command("reduce|slow|increase [speed] [to] {mach_value}", mach).in(categorySpeed)
	p.command("do not exceed mach [point] {mach}", func(c captured) string { return fmt.Sprintf("M%d-", c.int(0)) }).in(categorySpeed)

	// A speed or Mach limit as part of a longer instruction: a crossing
	// restriction, or an exception to a procedure.
	p.define("speed_limit", "[maintain] [at] {speed_value}", func(c captured) any { return "S" + c.str(0) })
	p.define("speed_limit", "[at] [or] [and] [do] not [to] exceed {speed} [knots]", func(c captured) any {
		return fmt.Sprintf("S%d-", c.int(0))
	})
	p.define("speed_limit", "[maintain] [at] {mach_value}", func(c captured) any { return "M" + c.str(0) })
}
