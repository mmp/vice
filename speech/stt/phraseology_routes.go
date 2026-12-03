// speech/stt/phraseology_routes.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"cmp"
	"fmt"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
)

func (p *phraseology) defineHeadingRules() {
	turn := func(dir string) func(c captured) string {
		return func(c captured) string { return fmt.Sprintf("%s%03d", dir, c.int(0)) }
	}
	p.orSayAgain(p.command("[turn] [to] left [turn] heading {heading}", turn("L")).in(categoryHeading), "HEADING")
	p.orSayAgain(p.command("[turn] [to] right [turn] heading {heading}", turn("R")).in(categoryHeading), "HEADING")
	p.command("[turn] [to] left [turn] {heading}", turn("L")).in(categoryHeading)
	p.command("[turn] [to] right [turn] {heading}", turn("R")).in(categoryHeading)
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
	p.command("direct|proceed [direct] [to] [at] {fix_direct}", direct("D")).in(categoryRoute)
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
		for _, side := range []string{"left", "right", "center"} {
			if c.said(side) {
				return fmt.Sprintf("RWY%d%s", c.int(i), strings.ToUpper(side[:1]))
			}
		}
		return fmt.Sprintf("RWY%d", c.int(i))
	}
	atFixChoice := func(c captured) string { return "A" + c.str(0) + "/C" + choice(c, 1) }
	p.command("at {fix_at} cleared|clear approach [runway {runway_number} [left|right|center]]", atFixChoice).
		in(categoryApproachClearance)
	p.command("and {sure_fix} cleared|clear approach [runway {runway_number} [left|right|center]]", atFixChoice).
		in(categoryApproachClearance)
	// Without the fix, a word between "cleared" and "approach" is an
	// approach name that was not understood.
	p.command("cleared|clear approach [runway {runway_number} [left|right|center]]", func(c captured) string {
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
	p.define("final_course", "[the] [runway] [{runway_number} [left|right|center]] localizer", func(captured) any { return "" })
	p.define("final_course", "[the] left|right|center localizer", func(captured) any { return "" })
	p.define("final_course", "[the] localizer [runway] {runway_number} [left|right|center]", func(captured) any { return "" })
	p.define("final_course", "[the] [runway] [{runway_number} [left|right|center]] final approach [course]",
		func(captured) any { return "" })
	p.define("final_course", "[the] [runway] [{runway_number} [left|right|center]] approach course", func(captured) any { return "" })
	p.command("intercept|join|set {final_course}", func(captured) string { return "I" })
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
	untilMarker    = "UNTIL"
	approvedMarker = "APPROVED"
	whenAbleMarker = "WHENABLE"
	followMarker   = "FOLLOW"
	holdMarker     = "HOLDHERE"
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
	p.remark(kindCommand, "frequency change approved")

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
	p.remark(kindAcknowledgment, "unable")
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

// positionIDWithin is how many words after the callsign the controller's
// own position can begin.
const positionIDWithin = 4

func (p *phraseology) defineDiscourseRules() {
	p.remark(kindThen, "then|than")
	// "At four thousand, reduce speed": the next instruction follows the
	// one in progress.
	p.remark(kindThen, "at {thousands}")
	p.remark(kindDisregard, "disregard")
	p.remark(kindCorrection, "correction")

	p.remark(kindAcknowledgment, "roger|wilco|copy|affirm|affirmative")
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
