// speech/stt/phraseology_lateral.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/mmp/vice/math"
)

func (p *phraseology) defineHeadingRules() {
	turn := func(dir string) func(c captured) string {
		return func(c captured) string { return fmt.Sprintf("%s%03d", dir, c.int(0)) }
	}
	p.orSayAgain(p.command("[turn] [to] left [turn] heading {heading}", turn("L")).in(categoryHeading), "HEADING")
	p.orSayAgain(p.command("[turn] [to] right [turn] heading {heading}", turn("R")).in(categoryHeading), "HEADING")
	// Without "heading", a number before "knots" is a speed: "runway two
	// two left, one seven zero knots".
	turnUnlessSpeed := func(dir string) func(c captured) string {
		return func(c captured) string {
			if c.d.text(c.end) == "knots" {
				return ""
			}
			return turn(dir)(c)
		}
	}
	p.command("[turn] [to] left [turn] {heading}", turnUnlessSpeed("L")).in(categoryHeading)
	p.command("[turn] [to] right [turn] {heading}", turnUnlessSpeed("R")).in(categoryHeading)
	p.orSayAgain(p.command("fly heading {heading}", turn("H")).in(categoryHeading), "HEADING")
	p.orSayAgain(p.command("heading {heading}", turn("H")).in(categoryHeading), "HEADING")
	p.command("flying {heading}", turn("H")).in(categoryHeading)
	p.command("fly {full_heading}", turn("H")).in(categoryHeading)
	// "Turn two seven zero": the direction or "heading" was lost. Only a
	// heading said in full is taken, so that a stray number is not one.
	p.command("turn|turning [to] {full_heading}", turn("H")).in(categoryHeading)

	present := func(captured) string { return "H" }
	p.command("[fly] present heading", present).in(categoryHeading)
	p.command("maintain|continue present|current heading", present).in(categoryHeading)
	p.command("fly present", present).in(categoryHeading)
	p.command("[fly|flying|maintain|continue] [on] [the] runway heading", func(captured) string { return "HRWY" }).in(categoryHeading)
	p.command("say heading", func(captured) string { return "SH" })

	// A turn by a number of degrees, rounded to the fives controllers use.
	degrees := func(dir string) func(c captured) string {
		return func(c captured) string { return fmt.Sprintf("T%d%s", max(5, (c.int(0)+2)/5*5), dir) }
	}
	p.command("[turn] {degrees} degrees|degree [to] [the] left", degrees("L")).in(categoryHeading)
	p.command("[turn] {degrees} degrees|degree [to] [the] right", degrees("R")).in(categoryHeading)
	p.command("turn {degrees} left", degrees("L")).in(categoryHeading)
	p.command("turn {degrees} right", degrees("R")).in(categoryHeading)
	p.command("[turn] left {degrees} degrees|degree", degrees("L")).in(categoryHeading)
	p.command("[turn] right {degrees} degrees|degree", degrees("R")).in(categoryHeading)

	// The reason for a vector is not an instruction.
	p.remark(kindCommand, "vectors|vector [for] [the] sequence|spacing|final|traffic")
}

// interceptApproach returns the command to intercept the approach that
// the first value names: I alone for the approach that the aircraft
// expects, and I and the approach for another, which it then expects. An
// approach named without its runway ("intercept the localizer") is the
// expected one.
func interceptApproach(c captured) string {
	runway := slices.ContainsFunc(c.d.tokens[c.start:c.end], func(t token) bool { return t.numeral || isNumberWord(t.text) })
	if id := c.str(0); runway && id != "" && id != c.d.assignedApproachID() {
		return "I" + id
	}
	return "I"
}

// reciprocal returns the opposite of a magnetic course, with 360 for
// north as in the commands.
func reciprocal(course int) int {
	if r := int(math.OppositeHeading(float32(course))); r != 0 {
		return r
	}
	return 360
}

func (p *phraseology) defineRouteRules() {
	direct := func(prefix string) func(c captured) string {
		return func(c captured) string { return prefix + c.str(0) }
	}
	p.command("[proceed] left [turn] direct [to] [at] {fix_direct}", direct("LD")).in(categoryRoute)
	p.command("[proceed] right [turn] direct [to] [at] {fix_direct}", direct("RD")).in(categoryRoute)
	p.command("direct [to] [at] {fix_direct}", direct("D")).in(categoryRoute)
	p.orSayAgain(p.command("proceed [direct] [to] [at] {fix_direct}", direct("D")).in(categoryRoute), "FIX")
	p.command("cleared [to] [at] {fix_direct}", direct("D")).in(categoryRoute)
	p.orSayAgain(p.command("cleared direct [to] [at] {fix_direct}", direct("D")).in(categoryRoute), "FIX")
	// A word where the fix belongs that is no fix the aircraft knows.
	sayAgainFix := func(captured) string { return "SAYAGAIN/FIX" }
	p.command("direct|proceed [direct] [to] {unknown_word}", sayAgainFix).scaled(incompleteScale).incomplete = true
	p.command("cleared direct [to] {unknown_word}", sayAgainFix).scaled(incompleteScale).incomplete = true

	p.command("expect [to] [go] direct [to] {fix}", direct("EXPDIR"))
	// "Expect to resume" the procedure after a vector (7110.65 5-6-2d).
	// fix is the index of the value that holds the fix, if one was said.
	expectResume := func(cmd string, fix int) func(c captured) string {
		return func(c captured) string {
			if c.has(fix) {
				return cmd + "/" + c.str(fix)
			}
			return cmd
		}
	}
	p.command("expect [to] rejoin|resume [the] arrival|star [at {fix}]", expectResume("ERSTAR", 0))
	p.command("expect [to] rejoin|resume [the] sid [at {fix}]", expectResume("ERSID", 0))
	p.command("expect [to] rejoin|resume [the] {star} [arrival] [at {fix}]", expectResume("ERSTAR", 1))
	p.command("expect [to] rejoin|resume [the] {sid} [departure] [at {fix}]", expectResume("ERSID", 1))

	// A heading to fly until the pilot can go direct to a fix (7110.65
	// 5-6-2e); see compose.
	p.command("when able", func(captured) string { return whenAbleMarker })
	// A heading, turn, direct-to, speed, or frequency change to start on
	// leaving or reaching an altitude: "leaving five thousand, turn right
	// heading zero one zero".
	// The word must be said as such: "descend five, level three zero zero"
	// is no "leaving". Neither is "report leaving".
	atAltitude := func(cmd string, words ...string) func(c captured) string {
		return func(c captured) string {
			if !c.said(words...) || c.d.text(c.start-1) == "report" {
				return ""
			}
			return fmt.Sprintf("%s%s%d", atAltitudeMarker, cmd, c.int(0))
		}
	}
	p.command("leaving|passing {altitude_fl}", atAltitude("LV", "leaving", "passing")).conditions = true
	p.command("[on|upon|after] reaching {altitude_fl}", atAltitude("RC", "reaching")).conditions = true
	// A request for a report (7110.65 6-6-1), which the pilots do not make.
	p.remark(kindCommand, "report leaving|passing|reaching {altitude_fl}")
	p.command("proceed|proceeding on course", func(captured) string { return "POC" }).in(categoryRoute)

	// Crossing restrictions. An altitude can be exact, a floor or a
	// ceiling, and a speed can come with it in either order.
	p.define("crossing_altitude", "[at] [and] [maintain] {altitude}", func(c captured) any { return fmt.Sprintf("A%d", c.int(0)) })
	p.define("crossing_altitude", "[at] [or] above {altitude}", func(c captured) any { return fmt.Sprintf("A%d+", c.int(0)) })
	p.define("crossing_altitude", "[at] [or] below {altitude}", func(c captured) any { return fmt.Sprintf("A%d-", c.int(0)) })
	p.define("crossing", "{crossing_altitude}", func(c captured) any { return "/" + c.str(0) })
	p.define("crossing", "{speed_limit}", func(c captured) any { return "/" + c.str(0) })
	p.define("crossing", "{crossing_altitude} [and] {speed_limit}", func(c captured) any {
		return "/" + c.str(0) + "/" + c.str(1)
	})
	p.define("crossing", "{speed_limit} [and] {crossing_altitude}", func(c captured) any {
		return "/" + c.str(1) + "/" + c.str(0)
	})
	p.command("cross {fix_cross} {crossing}", func(c captured) string { return "C" + c.str(0) + c.str(1) })
	// A crossing whose fix was lost is at the fix of the direct before it:
	// "cleared direct CINUS, cross at two thousand six hundred". A fix
	// named again after its direct, without "cross", is a minor
	// deviation: "direct MRTZY, MRTZY at eight thousand".
	p.command("cross {crossing}", func(c captured) string {
		if !c.said("cross") || len(c.d.phraseology.slots["fix_cross"].matches(c.d, c.start+1)) > 0 {
			return ""
		}
		return crossMarker + c.str(0)
	})
	p.command("{fix} at [and] [maintain] {altitude}", func(c captured) string {
		if _, ok := c.d.fixUseBefore(c.start); ok || !slices.Contains(c.d.fixesNamedElsewhere(c.start), c.str(0)) {
			return ""
		}
		return fmt.Sprintf("%s%s/A%d", crossMarker, c.str(0), c.int(1))
	})
	p.command("cross {miles} miles|mile {compass} [of] {fix} {crossing}", func(c captured) string {
		return fmt.Sprintf("C%s/%d%s%s", c.str(2), c.int(0), c.str(1), c.str(3))
	})
	// A distance from the runway of a visual approach.
	p.command("cross {miles} dme {crossing_altitude}", func(c captured) string {
		return fmt.Sprintf("CDME%d/%s", c.int(0), c.str(1))
	})

	p.command("depart {fix_depart} [heading] {heading}", func(c captured) string {
		return fmt.Sprintf("D%s/H%03d", c.str(0), c.int(1))
	})
	// "Depart" with a fix that was not understood, or not written at all.
	// The heading is for after the fix, so the pilot does not fly it now.
	// The word has to begin as "depart" does: "report" is another word.
	departAgain := func(c captured) string {
		if !strings.HasPrefix(c.d.text(c.start), "depart") {
			return ""
		}
		return "SAYAGAIN/FIX"
	}
	p.command("depart {unknown_word} [heading] {heading}", departAgain)
	p.command("depart heading {heading}", departAgain)

	// Holding instructions (7110.65 4-6-4): the radial, the leg length in
	// minutes or miles, and the turns, which are right unless said.
	p.define("hold_leg", "{minutes} minute|minutes [legs|leg]", func(c captured) any { return fmt.Sprintf("/%dM", c.int(0)) })
	p.define("hold_leg", "{miles} mile|miles [legs|leg]", func(c captured) any { return fmt.Sprintf("/%dNM", c.int(0)) })
	p.define("hold_spec", "[on] [the] {heading} radial|bearing [inbound] [{hold_leg}] [{turns}]", func(c captured) any {
		spec := fmt.Sprintf("/R%d", c.int(0))
		if c.has(1) {
			spec += c.str(1)
		}
		if c.has(2) {
			return spec + "/" + c.str(2)
		}
		return spec + "/R"
	})
	const holdDirection = "hold [north|south|east|west|northeast|northwest|southeast|southwest]"
	p.command(holdDirection+" [of] [at] {fix} [as] [published]", func(c captured) string { return "H" + c.str(0) })
	p.command(holdDirection+" [of] [at] {fix} {hold_spec}", func(c captured) string { return "H" + c.str(0) + c.str(1) })
	// "Cleared to (fix), hold west, as published" (7110.65 4-6-1): the
	// hold is at the clearance limit; see compose.
	p.command(holdDirection+" [as] published", func(captured) string { return holdMarker })
	p.command(holdDirection+" {hold_spec}", func(c captured) string { return holdMarker + c.str(0) })

	// Intercepting a radial (7110.65 2-5-2): a radial or bearing is
	// measured from the fix and a course to it, and inbound is the default.
	p.define("radial_direction", "[and] [then] [track] [proceed] inbound", func(captured) any { return "" })
	p.define("radial_direction", "[and] [then] [track] [proceed] outbound", func(captured) any { return "O" })
	radial := func(fix, radial, dir int) func(c captured) string {
		return func(c captured) string {
			cmd := fmt.Sprintf("I%s/%03d", c.str(fix), c.int(radial))
			if c.has(dir) {
				cmd += c.str(dir)
			}
			return cmd
		}
	}
	p.orSayAgain(p.command("intercept|join the {fix} {heading} radial|bearing [{radial_direction}]", radial(0, 1, 2)).in(categoryRoute),
		"FIX")
	p.command("intercept|join {fix} {heading} radial|bearing [{radial_direction}]", radial(0, 1, 2)).in(categoryRoute)
	p.command("intercept|join [the] {heading} radial|bearing [from|off|of] {fix} [{radial_direction}]", radial(1, 0, 2)).in(categoryRoute)
	p.command("intercept|join [the] {heading} course [to|inbound] [to] {fix}", func(c captured) string {
		return fmt.Sprintf("I%s/%03d", c.str(1), reciprocal(c.int(0)))
	}).in(categoryRoute)

	// Joining an airway (7110.65 4-4-1) and resuming a procedure after a
	// vector (5-6-2).
	p.orSayAgain(p.command("join|intercept [the] {airway} [airway]", func(c captured) string { return "J" + c.str(0) }).in(categoryRoute),
		"AIRWAY")
	// Resuming the procedure goes with the heading or the direct-to that
	// gets the aircraft back to it, so it is in no category.
	p.command("resume|rejoin|join|intercept [the] {sid} [departure]", func(captured) string { return "RSID" })
	p.command("resume|rejoin|join|intercept [the] {star} [arrival]", func(captured) string { return "RSTAR" })
	p.command("resume|rejoin|join [the] sid", func(captured) string { return "RSID" })
	p.command("resume|rejoin|join [the] star|arrival", func(captured) string { return "RSTAR" })
	p.command("resume own navigation", func(captured) string { return "RON" }).in(categoryRoute)

	// "Vectors to" something says why the vector is given (7110.65 5-6-2).
	p.remark(kindCommand, "vector|vectors [to] [join|intercept] [the] {fix} {heading} radial|bearing [{radial_direction}]")
	p.remark(kindCommand, "vector|vectors [to] [join|intercept] [the] {heading} radial|bearing [from|off|of] {fix} [{radial_direction}]")
	p.remark(kindCommand, "vector|vectors [to] [join|intercept] [the] {heading} course [to|inbound] [to] {fix}")
	p.remark(kindCommand, "vector|vectors [to] [join|intercept] [the] {airway} [airway]")
	p.remark(kindCommand, "vector|vectors [to] [resume|rejoin|join|intercept] [the] {sid} [departure]")
	p.remark(kindCommand, "vector|vectors [to] [resume|rejoin|join|intercept] [the] {star} [arrival]")

	// A heading given for a join that the aircraft was already told to
	// make.
	p.define("to_join", "to join|intercept", func(captured) any { return "/J" })
	p.define("to_join", "to join|intercept [the] localizer", func(captured) any { return " I" })
	p.define("to_join", "[to] join|intercept [the] {named_approach} [approach]", func(c captured) any {
		return " " + interceptApproach(c)
	})
	join := func(dir string) func(c captured) string {
		return func(c captured) string { return fmt.Sprintf("%s%03d%s", dir, c.int(0), c.str(1)) }
	}
	p.command("[fly] heading {heading} {to_join}", join("H")).in(categoryHeading)
	p.command("make it [a] {heading} [heading] {to_join}", join("H")).in(categoryHeading)
	p.command("[turn] [to] left [heading] {heading} {to_join}", join("L")).in(categoryHeading)
	p.command("[turn] [to] right [heading] {heading} {to_join}", join("R")).in(categoryHeading)

	// Instructions that take effect at a fix.
	p.command("after|at {fix_at} {speed_limit}", func(c captured) string { return "A" + c.str(0) + "/" + c.str(1) })
	p.command("after|at {fix_at} reduce|slow|increase [speed] [to] {speed_value}", func(c captured) string {
		return "A" + c.str(0) + "/S" + c.str(1)
	})
	p.command("after|at {fix_at} climb [and] maintain {altitude_fl}", func(c captured) string {
		return fmt.Sprintf("A%s/C%d", c.str(0), c.int(1))
	})
	p.command("after|at {fix_at} descend [and] maintain {altitude_fl}", func(c captured) string {
		return fmt.Sprintf("A%s/D%d", c.str(0), c.int(1))
	})
	// An altitude said in thousands needs no verb here either, nor one to
	// maintain after a fix, as in "descend via the arrival, except after
	// GEENO maintain one zero thousand" (7110.65 4-5-7): the aircraft's
	// altitude says which way it goes.
	afterFixAltitude := func(c captured) string {
		if c.int(1)*100 > c.d.aircraft.Altitude {
			return fmt.Sprintf("A%s/C%d", c.str(0), c.int(1))
		}
		return fmt.Sprintf("A%s/D%d", c.str(0), c.int(1))
	}
	p.command("after|at {fix_at} {thousands}", afterFixAltitude)
	// "After LAKEVIEW, proceed direct DENIS" (7110.65 4-4-1).
	p.command("after {fix} [proceed|cleared] direct [to] {fix}", func(c captured) string {
		return fmt.Sprintf("D%s/D%s", c.str(0), c.str(1))
	}).in(categoryRoute)
	p.command("[except] after {fix} maintain {altitude_fl}", afterFixAltitude)
	// "Maintain six thousand until LAKEVIEW, then descend and maintain four
	// thousand" (7110.65 4-5-7).
	p.command("maintain [at] {altitude} until|till {fix} [then] climb|descend [and] [maintain] {altitude_fl}",
		func(c captured) string {
			letter := "D"
			if c.said("climb") {
				letter = "C"
			}
			return fmt.Sprintf("A%d A%s/%s%d", c.int(0), c.str(1), letter, c.int(2))
		}).in(categoryAltitude)
}

// impliedScale is the fraction of the evidence for an approach name that
// counts when no verb says what to do with it.
const impliedScale = 0.3

// unnamedVisualRunway returns the command for a visual approach whose
// runway was not said. The words must end the transmission or be followed
// by another instruction: other words after them are a runway that was
// said and not understood.
func unnamedVisualRunway(command string) func(c captured) string {
	return func(c captured) string {
		d, next := c.d, c.end
		for hesitations[d.text(next)] {
			next++
		}
		if next == len(d.tokens) {
			return command
		}
		// A number after the next word is part of the instruction that
		// the word starts: "maintain three thousand".
		if len(d.atomsAt(next)) > 0 {
			return ""
		}
		for p := next; p < min(next+2, len(d.tokens)); p++ {
			if t := d.text(p); t == "runway" || t == "rwy" {
				return ""
			}
		}
		if t := d.text(next); isFunctionWord(t) || !d.phraseology.vocabulary[t] {
			return ""
		}
		return command
	}
}

func (p *phraseology) defineApproachRules() {
	// "Land and hold short of runway three one left" after an approach.
	p.define("lahso", "[land] [and] hold short [of] [runway] {lahso_runway}", func(c captured) any {
		return "/LAHSO" + c.str(0)
	})
	withLAHSO := func(c captured, cmd string, i int) string {
		if c.has(i) {
			return cmd + c.str(i)
		}
		return cmd
	}

	// An expect of the expected approach restates it; see readApproach.
	expect := func(c captured) string {
		if c.contradictsVisual(c.str(0)) {
			return ""
		}
		return withLAHSO(c, "E"+cmp.Or(c.str(0), c.d.assignedApproachID()), 1)
	}
	p.orSayAgain(p.command("expect [vectors] [for] [to] [the] {approach} [approach] [{lahso}]", expect).in(categoryApproachExpect),
		"APPROACH")
	p.command("vector|vectors [for] [to] [the] {approach} [approach] [{lahso}]", expect).in(categoryApproachExpect)

	expectVisual := func(c captured) string { return withLAHSO(c, "EVA"+c.str(0), 1) }
	p.command("expect [the|a] [vectors] [for] [to] [the] {visual_runway} [approach] [{lahso}]", expectVisual).in(categoryApproachExpect)
	p.command("vector|vectors [for] [to] [the] {visual_runway} [approach] [{lahso}]", expectVisual).in(categoryApproachExpect)

	// The runway to expect, with no approach: "runway three zero left".
	// Words around it about an approach or traffic make it part of that.
	p.command("runway {arrival_runway}", func(c captured) string {
		if c.d.namesOtherRunwayUse(c.start, c.end) {
			return ""
		}
		return "RWY" + c.str(0)
	}).in(categoryApproachExpect)

	// A clearance whose verb was not "cleared" as such, for an aircraft
	// that was told to expect no approach, is the "expect" that comes
	// first.
	clearance := func(c captured, id string) string {
		if c.d.aircraft.AssignedApproach == "" && !c.said("cleared", "clear") {
			return "E" + id
		}
		return "C" + id
	}
	cleared := func(c captured) string {
		if c.contradictsVisual(c.str(0)) {
			return ""
		}
		return clearance(c, c.str(0))
	}
	p.orSayAgain(p.command("cleared approach [for] [the] {approach} [approach]", cleared).in(categoryApproachClearance), "APPROACH")
	p.command("cleared [for] [the] {approach} [approach]", cleared).in(categoryApproachClearance)
	p.command("clear to|for [the] {approach} [approach]", cleared).in(categoryApproachClearance)
	p.command("expect cleared [approach] [for] [the] {approach} [approach]", cleared).in(categoryApproachClearance)
	straightIn := func(c captured) string {
		if c.contradictsVisual(c.str(0)) {
			return ""
		}
		return "CSI" + c.str(0)
	}
	p.command("cleared|clear [for] [the] straight [in] [approach] [for] [the] {approach} [approach]", straightIn).in(categoryApproachClearance)
	p.command("cleared|clear [for] [the] {approach} [approach] straight in", straightIn).in(categoryApproachClearance)
	p.command("cleared [for] [the] {visual_runway} [approach] [{lahso}]", func(c captured) string {
		return withLAHSO(c, clearance(c, "VA"+c.str(0)), 1)
	}).in(categoryApproachClearance)
	// A visual approach with no runway said is to the airport, as at an
	// airport without an operating tower (7110.65 7-4-3c4), or to the
	// runway of the approach that the aircraft expects; the sim resolves
	// it. The airport may be named.
	p.command("cleared|clear [for] [the] visual approach", unnamedVisualRunway("CVA")).in(categoryApproachClearance)
	p.command("cleared|clear [for] [the] visual approach to|into [the] {airport} [airport]", func(captured) string {
		return "CVA"
	}).in(categoryApproachClearance)
	p.command("expect [the|a] [vectors] [for] [to] [the] visual approach", unnamedVisualRunway("EVA")).in(categoryApproachExpect)
	p.command("vector|vectors [for] [to] [the] visual approach", unnamedVisualRunway("EVA")).in(categoryApproachExpect)
	p.command("expect [the|a] [vectors] [for] [to] [the] visual approach to|into [the] {airport} [airport]", func(captured) string {
		return "EVA"
	}).in(categoryApproachExpect)
	p.command("vector|vectors [for] [to] [the] visual approach to|into [the] {airport} [airport]", func(captured) string {
		return "EVA"
	}).in(categoryApproachExpect)
	// A visual approach whose runway was not understood, or did not single
	// one out.
	p.command("cleared|clear [for] [the] visual [approach]", func(captured) string {
		return "SAYAGAIN/APPROACH"
	}).in(categoryApproachClearance).scaled(incompleteScale).incomplete = true
	// The name of the approach, not understood, between "cleared" and
	// "approach": the approach that the aircraft expects, unless the words
	// sound like another kind of approach.
	p.command("cleared|clear [for] [the] {misheard_words} approach", func(c captured) string {
		if a, ok := c.d.assignedApproach(); ok && !c.d.namesOtherKind(a, c.start+1, c.end-1) {
			return "C"
		}
		return ""
	}).in(categoryApproachClearance)
	// The same for an aircraft that expects no approach: which approach
	// is not known.
	p.command("cleared|clear [for] [the] {misheard_words} approach", func(c captured) string {
		if c.d.assignedApproachID() != "" {
			return ""
		}
		return "SAYAGAIN/APPROACH"
	}).in(categoryApproachClearance).scaled(incompleteScale).incomplete = true
	p.command("cancel [approach] clearance", func(captured) string { return "CAC" })
	p.command("say [your] approach request|preference", func(captured) string { return "SAYAPP" })
	p.command("report established [on] [the] [localizer|final] [approach] [course]", func(captured) string { return "REPEST" })
	p.remark(kindCommand, "standby [for] [the] approach")

	// An approach named with no verb: the clearance for the approach the
	// aircraft expects, and otherwise the approach to expect.
	p.command("{named_approach} [approach]", func(c captured) string {
		if c.contradictsVisual(c.str(0)) {
			return ""
		}
		if id := c.str(0); id == "" || id == c.d.assignedApproachID() {
			return "C" + id
		}
		return "E" + c.str(0)
	}).in(categoryApproachExpect).scaled(impliedScale)

	atFix := func(c captured) string {
		if c.contradictsVisual(c.str(1)) {
			return ""
		}
		return "A" + c.str(0) + "/C" + c.str(1)
	}
	p.orSayAgain(p.command("at {fix_at} cleared|clear [for] [the] {approach} [approach]", atFix).in(categoryApproachClearance), "APPROACH")
	// "At" is heard as "and", which is said for many other reasons: the
	// fix has to be heard well.
	p.command("and {sure_fix} cleared|clear [for] [the] {approach} [approach]", atFix).in(categoryApproachClearance)
	// "Cleared approach" with no approach named, perhaps with its runway:
	// the approach is the pilot's choice.
	choice := func(c captured, i int) string {
		if !c.has(i) {
			return ""
		}
		return "RWY" + c.str(i)
	}
	atFixChoice := func(c captured) string { return "A" + c.str(0) + "/C" + choice(c, 1) }
	p.command("at {fix_at} cleared|clear approach [runway {runway_id}]", atFixChoice).
		in(categoryApproachClearance)
	p.command("and {sure_fix} cleared|clear approach [runway {runway_id}]", atFixChoice).
		in(categoryApproachClearance)
	// Without the fix, a word between "cleared" and "approach" is an
	// approach name that was not understood.
	p.command("cleared|clear approach [runway {runway_id}]", func(c captured) string {
		if c.d.text(c.start+1) != "approach" {
			return ""
		}
		return "C" + choice(c, 0)
	}).in(categoryApproachClearance)
	p.command("at {fix_at} [cleared] [clear] straight [in] [for] [the] {approach} [approach]", func(c captured) string {
		if c.contradictsVisual(c.str(1)) {
			return ""
		}
		return "A" + c.str(0) + "/CSI" + c.str(1)
	}).in(categoryApproachClearance)
	p.command("at {fix_at} {approach} [approach]", atFix).in(categoryApproachClearance)

	// Intercepting the final approach course.
	p.define("final_course", "[the] [runway] [{runway_id}] localizer", func(captured) any { return "" })
	p.define("final_course", "[the] left|right|center localizer", func(captured) any { return "" })
	p.define("final_course", "[the] localizer [runway] {runway_id}", func(captured) any { return "" })
	p.define("final_course", "[the] [runway] [{runway_id}] final approach [course]",
		func(captured) any { return "" })
	p.define("final_course", "[the] [runway] [{runway_id}] approach course", func(captured) any { return "" })
	p.command("intercept|join|set {final_course}", func(captured) string { return "I" })
	p.command("intercept|join [the] {named_approach} [approach]", interceptApproach)
	p.command("localizer", func(captured) string { return "I" })
	p.remark(kindCommand, "vectors|vector [to] [the] [for] [through] localizer")
	p.command("at {fix_at} intercept|join {final_course}", func(c captured) string { return fmt.Sprintf("A%s/I", c.str(0)) })
	p.command("direct|proceed [direct] [to] {fix} intercept|join {final_course}", func(c captured) string {
		return fmt.Sprintf("D%s A%s/I", c.str(0), c.str(0))
	}).in(categoryRoute)

	// A visual approach with a crossing restriction at a distance from the
	// runway: the clearance goes first so that the restriction applies to
	// it.
	p.command("cross {miles} dme {crossing_altitude} cleared [for] [the] {visual_runway} [approach]", func(c captured) string {
		return fmt.Sprintf("CVA%s CDME%d/%s", c.str(2), c.int(0), c.str(1))
	}).in(categoryApproachClearance)
	p.command("cleared [for] [the] {visual_runway} [approach] cross {miles} dme {crossing_altitude}", func(c captured) string {
		return fmt.Sprintf("CVA%s CDME%d/%s", c.str(0), c.int(1), c.str(2))
	}).in(categoryApproachClearance)
}

// Markers that a rule leaves in the command list for a later instruction
// or an earlier one to resolve; see compose.go.
const (
	expediteMarker = "EXPEDITE"
	// expediteTurnMarker leads the direction of a turn to expedite, if
	// one was said, for the heading or direct that the turn is for.
	expediteTurnMarker = "EXPEDITETURN"
	untilMarker        = "UNTIL"
	approvedMarker     = "APPROVED"
	whenAbleMarker     = "WHENABLE"
	followMarker       = "FOLLOW"
	holdMarker         = "HOLDHERE"
	// crossMarker leads a crossing restriction, and the fix that was said
	// with it if any, for the fix of the direct before it.
	crossMarker = "CROSSHERE"
	// atAltitudeMarker leads an LV or RC command and its altitude, for the
	// instruction after it.
	atAltitudeMarker = "ATALTITUDE/"
	// starTransitionMarker leads the runway transition of a STAR, by
	// runway (R22L) or by the direction of landing (LS).
	starTransitionMarker = "STARTRANSITION/"
	// rogerCommand has the pilot acknowledge information that asks nothing
	// of them; next to an instruction, the readback acknowledges it.
	rogerCommand = "ROGER"
)

// positionIDWithin is how many words after the callsign the controller's
// own position can begin.
const positionIDWithin = 4
