// speech/stt/decode.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// This file finds the best interpretation of the words after the
// callsign. An interpretation divides them into instructions, each a
// reading of some of the words as one rule of the phraseology, and words
// that are left unexplained. Its score is the evidence of its
// instructions less a fixed cost for each: a controller says few
// instructions, so a reading has to explain enough sound to be worth
// believing. The best interpretation is found exactly, by dynamic
// programming over the positions in the transcript.

const (
	// instructionCost is the evidence a reading needs before it is
	// believed to be an instruction and not noise.
	instructionCost = 2.0
	// remarkCost is the same for a reading that gives the pilot nothing
	// to do, or that asks for a value to be said again: less is at stake
	// when one is believed wrongly.
	remarkCost = 1.0
)

// tieTolerance is the difference in evidence below which two readings
// are taken to be equally good.
const tieTolerance = 1e-3

// ruleKind says what a rule contributes to the transmission.
type ruleKind uint8

const (
	kindCommand        ruleKind = iota // an instruction to the pilot
	kindInformational                  // said for the pilot's information: "radar contact"
	kindPositionID                     // the controller naming the facility: "New York approach"
	kindSignOff                        // "good day"
	kindAcknowledgment                 // "roger", "hello"
	kindThen                           // "then": the next instruction follows the previous one
	kindDisregard                      // "disregard": retracts what was just said
	kindCorrection                     // "correction": what follows replaces what was said
)

// category groups the commands that assign the same thing, so that a
// restated or corrected instruction can replace the earlier one.
type category uint8

const (
	categoryNone category = iota
	categoryAltitude
	categoryHeading
	categorySpeed
	categoryRoute
	categoryApproachExpect
	categoryApproachClearance
	categoryContact
	categoryTraffic
	categoryLandmark
	categoryRelease
	categoryVoidTime
)

// rule is one production of the phraseology at the level of whole
// instructions. Its production builds the commands, as a string of one
// or more command words separated by spaces, or "" for none.
type rule struct {
	*production
	kind     ruleKind
	category category
	// sequenced rules take the "then" form of their command when they
	// follow "then".
	sequenced bool
	// incomplete marks a rule that stands for the start of an instruction
	// whose value was not understood.
	incomplete bool
	// withholds marks an incomplete rule whose missing value withholds the
	// instruction it belongs to, so that the pilot asks for it even when
	// another instruction follows: a release without its void time.
	withholds bool
	// verbless marks a rule for a value said without the verb that
	// assigns it: "four thousand".
	verbless bool
	// last marks a rule for an instruction that no other instruction
	// follows.
	last bool
	// conditions marks a rule for a condition on the instruction after
	// it, which starts later: "leaving five thousand". That instruction may
	// assign what another instruction of the transmission assigns now.
	conditions bool
}

// segment is a reading of tokens [start, end) as a rule.
type segment struct {
	rule       *rule
	start, end int
	evidence   float32
	commands   []string
}

// interpretation is the result of decoding the words after a callsign.
type interpretation struct {
	segments []segment
	evidence float32
}

// interpret returns the best interpretation of the tokens from start. A
// transmission assigns each thing once, so an interpretation holds at
// most one instruction of each category: the search keeps the set of
// categories used so far. A heading is the exception, because a
// controller who restates one is correcting it, and "correction" starts
// the set over. An altitude said in full, in thousands or as a flight
// level, may be said again: controllers restate one ("maintain five
// thousand until established"), and the recognizer repeats whole
// transmissions. A different altitude said in full and with its verb
// replaces it, as a heading does. A misheard speed or a stray number
// does not.
func (d *decoding) interpret(rules []*rule, start int) interpretation {
	// closed is the bit of used that says no instruction can follow, and
	// conditioned the one that says the next one starts later.
	const closed = 1 << 15
	const conditioned = 1 << 14
	type state struct {
		pos  int
		used uint16 // bit set of categories, closed, and conditioned
		// altitude is the altitude assigned so far, in hundreds of feet,
		// if it was said in full, or 0.
		altitude int
	}
	type choice struct {
		evidence float32
		segment  *segment // nil: the token is left unexplained
		next     state
	}
	best := make(map[state]choice)
	var solve func(st state) float32
	solve = func(st state) float32 {
		if st.pos >= len(d.tokens) {
			return 0
		}
		if c, ok := best[st]; ok {
			return c.evidence
		}
		skip := state{st.pos + 1, st.used, st.altitude}
		c := choice{evidence: solve(skip), next: skip}
		for _, r := range rules {
			// A request to say a value again assigns nothing, and an
			// instruction that starts later assigns nothing now.
			assigns := r.category != categoryNone && !r.incomplete && st.used&conditioned == 0
			bit := uint16(1) << r.category
			if assigns && r.category != categoryHeading && r.category != categoryAltitude && st.used&bit != 0 {
				continue
			}
			if r.kind == kindCommand && st.used&closed != 0 {
				continue
			}
			for _, m := range r.matches(d, st.pos) {
				alt := 0
				// Climbing or descending via the procedure assigns no
				// altitude, so an altitude may come with it: "climb via the
				// SID, climb and maintain one five thousand".
				via := assigns && r.category == categoryAltitude && (m.values[0] == "CVS" || m.values[0] == "DVS")
				if assigns && r.category == categoryAltitude && !via {
					if d.saysThousands(st.pos, m.end) {
						alt = assignedAltitude(m.values[0].(string))
					}
					if st.used&bit != 0 && (alt == 0 || st.altitude == 0 || alt != st.altitude && r.verbless) {
						continue
					}
				}
				next := state{m.end, st.used &^ conditioned, st.altitude}
				// Words that put the next instruction after the one in
				// progress say nothing when no instruction follows them.
				if r.kind == kindThen && solve(next) <= 0 {
					continue
				}
				switch {
				case r.kind == kindCorrection:
					next.used, next.altitude = 0, 0
				case via:
				case assigns:
					next.used |= bit
					if r.category == categoryAltitude {
						next.altitude = alt
					}
				}
				if r.last {
					next.used |= closed
				}
				if r.conditions {
					next.used |= conditioned
				}
				cost := float32(instructionCost)
				if r.kind != kindCommand || r.incomplete {
					cost = remarkCost
				}
				// Of two readings with the same evidence, the one whose
				// first instruction takes in more words is preferred: a
				// word belongs to the instruction it follows.
				evidence := m.evidence - cost + solve(next)
				if evidence > c.evidence+tieTolerance ||
					evidence > c.evidence-tieTolerance && c.segment != nil && m.end > c.segment.end {
					c = choice{evidence: evidence, next: next, segment: &segment{
						rule: r, start: st.pos, end: m.end, evidence: m.evidence,
						commands: strings.Fields(m.values[0].(string)),
					}}
				}
			}
		}
		best[st] = c
		return c.evidence
	}

	st := state{pos: start}
	in := interpretation{evidence: solve(st)}
	for st.pos < len(d.tokens) {
		c := best[st]
		if c.segment != nil {
			in.segments = append(in.segments, *c.segment)
		}
		st = c.next
	}
	return in
}

// saysThousands reports whether the words [start, end) give an altitude
// in thousands of feet or as a flight level, not as bare digits.
func (d *decoding) saysThousands(start, end int) bool {
	for pos := start; pos < end; pos++ {
		if _, _, ok := d.unitAt(pos, atomThousand); ok || d.text(pos) == "level" || d.text(pos) == "fl" {
			return true
		}
	}
	return false
}

// assignedAltitude returns the altitude, in hundreds of feet, that a
// reading's commands assign, or 0 if they assign none.
func assignedAltitude(cmds string) int {
	for cmd := range strings.FieldsSeq(cmds) {
		if _, alt, ok := altitudeCommand(cmd); ok {
			return alt
		}
	}
	return 0
}

// asksAgain reports whether all a segment does is ask for a value to be
// said again.
func asksAgain(s segment) bool {
	return len(s.commands) > 0 && !slices.ContainsFunc(s.commands, func(cmd string) bool {
		return !strings.HasPrefix(cmd, "SAYAGAIN/")
	})
}

// unexplained reports whether any word that matters lies between two
// positions that the interpretation's segments do not cover.
func (d *decoding) unexplained(from, to int) bool {
	return slices.ContainsFunc(d.tokens[from:to], func(t token) bool { return !isStopword(t.text) })
}

// restartedBefore reports whether the words from from to to, which were
// not understood, start with the word at next: an instruction that the
// controller began, corrected, and said again from its start.
func (d *decoding) restartedBefore(from, to, next int) bool {
	i := slices.IndexFunc(d.tokens[from:to], func(t token) bool { return !isStopword(t.text) })
	return i >= 0 && d.text(from+i) == d.text(next)
}

// commands assembles the interpretation's commands in the order they were
// spoken, after applying the words that act on other instructions:
// "then", "disregard" and "correction".
func (d *decoding) commands(in interpretation) (cmds []string, kinds map[ruleKind]bool) {
	kinds = make(map[ruleKind]bool)

	// kept holds the instruction segments that still stand.
	var kept []segment
	then := false
	prevEnd := 0
	for i, s := range in.segments {
		if s.rule.kind != kindCommand {
			kinds[s.rule.kind] = true
		}
		switch s.rule.kind {
		case kindThen:
			then = true

		case kindDisregard:
			// "disregard" retracts the instruction in progress: everything
			// back through the last one that was not finished, or, when the
			// instruction just before it was complete, that instruction.
			if d.unexplained(prevEnd, s.start) && i > 0 {
				for len(kept) > 0 && kept[len(kept)-1].rule.incomplete {
					kept = kept[:len(kept)-1]
				}
			} else if len(kept) > 0 {
				kept = kept[:len(kept)-1]
			}

		case kindCorrection:
			// "Correction" takes back the instruction just before it, and
			// what follows replaces the earlier instruction of its kind;
			// see below. With nothing after it, there is nothing to put in
			// place of what was said, and it stands. Words just before it
			// that were not understood and that start as the instruction
			// after it does are what it takes back: "maintain three
			// thousand until established, cleared I L S, correction,
			// cleared localizer".
			if len(kept) > 0 && kept[len(kept)-1].rule.kind == kindCommand && i+1 < len(in.segments) &&
				!d.restartedBefore(prevEnd, s.start, in.segments[i+1].start) {
				kept = kept[:len(kept)-1]
			}
			kept = append(kept, s)

		case kindCommand:
			// The start of an instruction with another instruction right
			// after it is not an instruction whose value was missed: the
			// controller went on to something else.
			if s.rule.incomplete && !s.rule.withholds && i+1 < len(in.segments) &&
				in.segments[i+1].rule.kind == kindCommand && !d.unexplained(s.end, in.segments[i+1].start) {
				continue
			}
			// Nor is one whose first word starts the next instruction too:
			// the controller started the instruction over.
			if s.rule.incomplete && i+1 < len(in.segments) && d.text(s.start) == d.text(in.segments[i+1].start) {
				continue
			}
			// One word at the end of the transmission is too little to
			// ask about.
			if s.rule.incomplete && s.end-s.start == 1 && !d.unexplained(s.end, len(d.tokens)) {
				continue
			}
			kinds[kindCommand] = true
			// A climb or descent that the aircraft's altitude contradicts,
			// with a verb that was not heard exactly: if the verb accounts
			// for everything said before the altitude, the altitude is the
			// part in doubt. If words before it are unexplained, the verb
			// was among words that were garbled, and the altitude stands
			// if it was said in full. Bare digits after a verb that is in
			// doubt are no altitude at all.
			for j, c := range s.commands {
				if alt, ok := strings.CutPrefix(c, contradictedMarker); ok {
					switch {
					case !d.unexplained(max(prevEnd, d.start), s.start):
						s.commands[j] = "SAYAGAIN/ALTITUDE"
					case d.saysThousands(s.start, s.end):
						s.commands[j] = "A" + alt
					default:
						s.commands[j] = ""
					}
				}
			}
			if then && s.rule.sequenced {
				for j, c := range s.commands {
					// A value to say again is not done after anything.
					if !strings.HasPrefix(c, "T") && !strings.HasPrefix(c, "SAYAGAIN/") {
						s.commands[j] = "T" + c
					}
				}
			}
			then = false
			kept = append(kept, s)
		}
		prevEnd = s.end
	}

	// After "correction", an instruction replaces the earlier one of the
	// same category.
	for i := 0; i < len(kept); i++ {
		if kept[i].rule.kind != kindCorrection {
			continue
		}
		for _, after := range kept[i+1:] {
			if after.rule.category == categoryNone {
				continue
			}
			for j := 0; j < i; j++ {
				if kept[j].rule.category == after.rule.category {
					kept[j].commands = nil
				}
			}
		}
	}

	for _, s := range kept {
		// A value that was understood elsewhere in the transmission need
		// not be said again.
		if asksAgain(s) && s.rule.category != categoryNone && slices.ContainsFunc(kept, func(o segment) bool {
			return !asksAgain(o) && o.rule.category == s.rule.category && len(o.commands) > 0
		}) {
			continue
		}
		cmds = append(cmds, s.commands...)
	}
	return cmds, kinds
}

// decoding is the state of interpreting the tokens of one transmission as
// instructions to one aircraft. The grammar's patterns are shared and hold
// no state, so everything that depends on the transcript or the aircraft
// lives here.
type decoding struct {
	phraseology *phraseology
	tokens      []token
	aircraft    *Aircraft // the aircraft addressed
	start       int       // position of the first token after the callsign

	memo     map[memoKey][]match
	cells    []phraseReading // reused by each call of phrase.matches
	heard    []*heardText    // what heardSpan returned for each position and span
	readings map[int][]numberReading
	atoms    map[int][]numberAtom
	idents   map[int][]identReading

	fixes        []name     // the fixes the aircraft can be sent to
	approachList []approach // the approaches it can be given
}

type memoKey struct {
	pattern pattern
	pos     int
}

func newDecoding(p *phraseology, tokens []token, ac *Aircraft) *decoding {
	if ac == nil {
		ac = &Aircraft{}
	}
	d := &decoding{
		phraseology: p,
		aircraft:    ac,
		memo:        make(map[memoKey][]match),
		readings:    make(map[int][]numberReading),
		atoms:       make(map[int][]numberAtom),
		idents:      make(map[int][]identReading),
	}
	d.setTokens(tokens)
	return d
}

// setTokens sets the tokens to interpret. It must come before any of them
// are matched, because what they match is kept by their positions.
func (d *decoding) setTokens(tokens []token) {
	d.tokens = tokens
	d.heard = make([]*heardText, len(tokens)*maxSpan)
}

// memoized returns the readings of a pattern at a position, computing
// them once. Phrases and sequences are not worth memoizing: the
// productions that hold them are, so they are seldom tried twice at the
// same position.
func (d *decoding) memoized(p pattern, pos int, compute func() []match) []match {
	key := memoKey{pattern: p, pos: pos}
	if ms, ok := d.memo[key]; ok {
		return ms
	}
	// Mark the entry first so that a pattern that refers to itself cannot
	// recurse without consuming a token.
	d.memo[key] = nil
	ms := compute()
	d.memo[key] = ms
	return ms
}

// text returns the text of the token at pos, or "" past the end.
func (d *decoding) text(pos int) string {
	if pos < 0 || pos >= len(d.tokens) {
		return ""
	}
	return d.tokens[pos].text
}

// spanWeight returns the weight of the sound of the tokens from pos to end.
func (d *decoding) spanWeight(pos, end int) float32 {
	var w float32
	for _, t := range d.tokens[pos:end] {
		w += t.sounds.weight()
	}
	return w
}

// spanText returns the tokens from pos to end joined by spaces.
func (d *decoding) spanText(pos, end int) string {
	if end-pos == 1 {
		return d.tokens[pos].text
	}
	return strings.Join(tokenTexts(d.tokens[pos:end]), " ")
}

// spanSimilarity returns how closely the span of tokens starting at pos
// sounds like the target word. A numeral only matches itself: "13" does
// not sound like anything but thirteen.
func (d *decoding) spanSimilarity(pos, span int, target vocabWord) float32 {
	if pos+span > len(d.tokens) {
		return 0
	}
	for _, t := range d.tokens[pos : pos+span] {
		if t.numeral {
			if span == 1 && t.text == target.text {
				return 1
			}
			return 0
		}
	}
	return d.soundsLike(pos, span, target)
}

// soundsLike returns how closely the span of tokens starting at pos
// sounds like the target. A word that may be an initialism is tried both
// as a word and as the names of its letters.
func (d *decoding) soundsLike(pos, span int, target vocabWord) float32 {
	var q float32
	if target.index != 0 {
		q = d.heardSpan(pos, span).similarity(target)
	} else {
		q = similarity(d.spanText(pos, pos+span), target)
	}
	if !slices.ContainsFunc(d.tokens[pos:pos+span], func(t token) bool { return t.initialism }) {
		return q
	}
	var spelled []string
	for _, t := range d.tokens[pos : pos+span] {
		if t.initialism {
			spelled = append(spelled, strings.Split(t.text, "")...)
		} else {
			spelled = append(spelled, t.text)
		}
	}
	return max(q, similarity(strings.Join(spelled, " "), target))
}

// heardSpan returns the heardText for the span of at most maxSpan tokens
// starting at pos.
func (d *decoding) heardSpan(pos, span int) *heardText {
	h := &d.heard[pos*maxSpan+span-1]
	if *h == nil {
		*h = d.phraseology.heardText(d.spanText(pos, pos+span))
	}
	return *h
}

// heardText is one or more words of a transcript with how closely they
// sound like each target of the grammar. Every phrase is tried at every
// position of a transcript, so a target's similarity is looked up by its
// index and not by its text.
type heardText struct {
	text string
	// similarities holds one more than the bits of the similarity to each
	// target, or 0 if it has not been needed yet.
	similarities []atomic.Uint32
}

// similarity returns how closely the heard words sound like a target of
// the grammar, as the function similarity does.
func (h *heardText) similarity(target vocabWord) float32 {
	s := &h.similarities[target.index]
	if bits := s.Load(); bits != 0 {
		return math.BitsToFloat(bits - 1)
	}
	q := measureSimilarity(h.text, target)
	s.Store(math.FloatToBits(q) + 1)
	return q
}

// similarityCache memoizes similarity for targets that are not in the
// grammar, such as callsigns and fixes.
var similarityCache sync.Map // similarityKey -> float32

type similarityKey struct {
	heard, target string
}

// similarity returns how closely the heard words sound like the target;
// see measureSimilarity.
func similarity(heard string, target vocabWord) float32 {
	key := similarityKey{heard: heard, target: target.text}
	if s, ok := similarityCache.Load(key); ok {
		return s.(float32)
	}
	s := measureSimilarity(heard, target)
	similarityCache.Store(key, s)
	return s
}

// measureSimilarity returns how closely the heard words sound like the
// target, from 0 to 1. Identical text scores 1. A known confusion of the
// recognizer scores as listed; anything else scores by sound, a little
// below 1 even when the sounds are identical, so that the word that was
// written always outranks its homophones.
func measureSimilarity(heard string, target vocabWord) float32 {
	if heard == target.text {
		return 1
	}
	if q := confusionQuality(heard, target.text); q != 0 {
		return q
	}
	sounds := pronouncePhrase(heard)
	// The small words of the language resemble each other and carry no
	// sound of their own to tell them apart: one is heard exactly or not at
	// all.
	if isFunctionWord(target.text) && !slices.Equal(sounds, target.sounds) {
		return 0
	}
	// The alignment cost is at least the difference in weight, which bounds
	// the similarity from above.
	if hw := sounds.weight(); min(hw, target.weight) > similarityFloor*max(hw, target.weight) {
		return min(soundSimilarity(sounds, target.sounds), homophoneQuality)
	}
	return 0
}

// homophoneQuality is the similarity of two different words that sound
// the same.
const homophoneQuality = 0.95

// This file holds the rules about how the commands of one transmission
// relate to each other. Each is applied to the list of commands after
// the instructions are read.

// altitudeCommand splits a climb, descend or maintain command, possibly
// in its "then" form, into its letter and altitude.
func altitudeCommand(cmd string) (letter byte, alt int, ok bool) {
	cmd = strings.TrimPrefix(cmd, "T")
	if len(cmd) < 2 || !strings.ContainsRune("CDA", rune(cmd[0])) || !isDigits(cmd[1:]) {
		return 0, 0, false
	}
	alt, _ = strconv.Atoi(cmd[1:])
	return cmd[0], alt, true
}

// isAbsoluteHeading reports whether cmd assigns a heading (H270, L090),
// as opposed to a turn by degrees or a direct-to.
func isAbsoluteHeading(cmd string) bool {
	return len(cmd) >= 2 && strings.ContainsRune("HLR", rune(cmd[0])) && isDigits(cmd[1:])
}

// isDirect reports whether cmd sends the aircraft to a fix.
func isDirect(cmd string) bool {
	for _, prefix := range []string{"LD", "RD", "D"} {
		if rest, ok := strings.CutPrefix(cmd, prefix); ok && rest != "" && !isDigits(rest) && cmd != "DVS" &&
			!strings.HasPrefix(cmd, "DVS/") {
			return true
		}
	}
	return cmd == "SAYAGAIN/FIX"
}

// directFix returns the fix of a direct-to, with or without a turn
// direction and a heading or fix after it.
func directFix(cmd string) (string, bool) {
	if !isDirect(cmd) || cmd == "SAYAGAIN/FIX" {
		return "", false
	}
	_, rest, _ := strings.Cut(cmd, "D")
	fix, _, _ := strings.Cut(rest, "/")
	return fix, true
}

// onlyApproachFix reports whether the aircraft knows the fix only as one
// of an approach, or of its STAR's transition to the approach's runway.
func onlyApproachFix(fix string, ac *Aircraft) bool {
	return !slices.Contains(slices.Collect(maps.Values(ac.Fixes)), fix) &&
		util.MapContains(ac.ApproachFixes, func(_ string, fixes map[string]string) bool {
			return slices.Contains(slices.Collect(maps.Values(fixes)), fix)
		})
}

// approachFixesNamed returns the fixes of the approaches that the commands
// expect, clear, or intercept, and, for a visual approach, those of every
// approach to its runway. A command with no approach is for the expected
// one.
func approachFixesNamed(cmds []string, ac *Aircraft) map[string]bool {
	approaches := util.MapSlice(slices.Collect(maps.Keys(ac.CandidateApproaches)), func(name string) approach {
		return parseApproach(name, ac.CandidateApproaches[name])
	})
	named := make(map[string]bool)
	add := func(id string) {
		for _, fix := range ac.ApproachFixes[id] {
			named[fix] = true
		}
	}
	for _, cmd := range cmds {
		cmd, _, _ = strings.Cut(cmd, "/LAHSO")
		if _, clearance, ok := strings.Cut(cmd, "/C"); ok && strings.HasPrefix(cmd, "A") {
			cmd = "C" + clearance
		}
		for _, verb := range []string{"CSI", "C", "E", "I"} {
			id, ok := strings.CutPrefix(cmd, verb)
			if !ok {
				continue
			}
			rwy, visual := strings.CutPrefix(id, "VA")
			switch {
			case visual && rwy != "":
				for _, a := range approaches {
					if a.runwayID() == rwy {
						add(a.id)
					}
				}
			case id == "" || visual:
				add(ac.CandidateApproaches[ac.AssignedApproach])
			default:
				add(id)
			}
			break
		}
	}
	return named
}

// startsAtAltitude reports whether cmd is an instruction that LV and RC
// can start at an altitude: a heading, the present heading, a turn by
// degrees, a direct-to, a speed or Mach number with no end, a speed
// instruction with no value, or a frequency change.
func startsAtAltitude(cmd string) bool {
	switch cmd {
	case "H", "S", "SPUB", "SMIN", "SMAX", "FC", "TO":
		return true
	}
	if isAbsoluteHeading(cmd) || isDirect(cmd) && cmd != "SAYAGAIN/FIX" && !strings.Contains(cmd, "/") {
		return true
	}
	if freq, ok := strings.CutPrefix(cmd, "TO/"); ok {
		return isDigits(freq)
	}
	if len(cmd) > 1 && (cmd[0] == 'S' || cmd[0] == 'M') {
		return isDigits(strings.TrimRight(cmd[1:], "+-"))
	}
	deg, ok := strings.CutPrefix(cmd, "T")
	return ok && len(deg) > 1 && strings.ContainsRune("LR", rune(deg[len(deg)-1])) && isDigits(deg[:len(deg)-1])
}

// isApproachClearance reports whether cmd clears the aircraft for an
// approach.
func isApproachClearance(cmd string) bool {
	cmd, _, _ = strings.Cut(cmd, "/LAHSO")
	return cmd == "C" || len(cmd) > 1 && cmd[0] == 'C' && cmd != "CAC" && cmd != "CWT" && cmd != "CVS" &&
		!isDigits(cmd[1:]) && !strings.Contains(cmd, "/")
}

// compose applies the rules that relate the commands of a transmission
// to each other. ac is the aircraft they are for.
func compose(cmds []string, ac *Aircraft) []string {
	// An expedite or good rate said just before an altitude is for that
	// altitude. The pilot takes the altitude first, because an altitude
	// restated after a rate cancels it.
	for i := 0; i+1 < len(cmds); i++ {
		if !slices.Contains([]string{expediteMarker, "ED", "EC", "GRD", "GRC"}, cmds[i]) {
			continue
		}
		if _, _, ok := altitudeCommand(cmds[i+1]); ok && !strings.HasPrefix(cmds[i+1], "T") {
			cmds[i], cmds[i+1] = cmds[i+1], cmds[i]
			i++
		}
	}

	// "Expedite" alone takes its direction from the altitude instruction
	// before it, and means a descent when there is none.
	for i, cmd := range cmds {
		if cmd != expediteMarker {
			continue
		}
		cmds[i] = "ED"
		for _, prev := range slices.Backward(cmds[:i]) {
			if letter, alt, ok := altitudeCommand(prev); ok {
				if letter == 'C' || letter == 'A' && alt*100 > ac.Altitude {
					cmds[i] = "EC"
				}
				break
			}
		}
	}

	// "Expedite the right turn, heading three one zero": the turn is that
	// of the heading or direct after the words, or else the one before
	// them, in the direction said. A direct with no direction has no turn
	// to expedite.
	turns := func(cmd string) bool {
		return !strings.Contains(cmd, "/") && cmd != "SAYAGAIN/FIX" && (isAbsoluteHeading(cmd) || isDirect(cmd))
	}
	for i, cmd := range cmds {
		dir, ok := strings.CutPrefix(cmd, expediteTurnMarker)
		if !ok {
			continue
		}
		cmds[i] = ""
		j := slices.IndexFunc(cmds[i+1:], turns)
		if j >= 0 {
			j += i + 1
		} else {
			for k := i - 1; k >= 0 && j < 0; k-- {
				if turns(cmds[k]) {
					j = k
				}
			}
		}
		if j < 0 {
			continue
		}
		turn := cmds[j]
		if dir != "" {
			if isAbsoluteHeading(turn) {
				turn = dir + turn[1:]
			} else {
				_, fix, _ := strings.Cut(turn, "D")
				turn = dir + "D" + fix
			}
		}
		if isAbsoluteHeading(turn) || strings.HasPrefix(turn, "LD") || strings.HasPrefix(turn, "RD") {
			cmds[j] = turn + "/X"
		}
	}

	// A heading, "when able", and a direct-to: the pilot flies the heading
	// until they can go direct. An altitude or a speed may come between
	// the heading and "when able".
	vertical := func(cmd string) bool {
		_, _, ok := altitudeCommand(cmd)
		return ok || len(cmd) > 1 && cmd[0] == 'S' && isDigits(cmd[1:])
	}
	for i := 1; i+1 < len(cmds); i++ {
		if cmds[i] != whenAbleMarker || !isDirect(cmds[i+1]) || cmds[i+1] == "SAYAGAIN/FIX" {
			continue
		}
		h := i - 1
		for h > 0 && vertical(cmds[h]) {
			h--
		}
		if isAbsoluteHeading(cmds[h]) {
			cmds[i+1] = cmds[h] + "/" + cmds[i+1]
			cmds[h], cmds[i] = "", ""
		}
	}
	cmds = slices.DeleteFunc(cmds, func(cmd string) bool { return cmd == whenAbleMarker })

	// "Leaving five thousand, turn right heading zero one zero": the
	// instruction after the altitude starts there. At the end of the
	// transmission, it is the instruction before it: "cleared direct EPOCH,
	// leaving three thousand". An altitude with neither gives no
	// instruction.
	for i, cmd := range cmds {
		at, ok := strings.CutPrefix(cmd, atAltitudeMarker)
		if !ok {
			continue
		}
		cmds[i] = ""
		if i+1 < len(cmds) && startsAtAltitude(cmds[i+1]) {
			cmds[i], cmds[i+1] = at+"/"+cmds[i+1], ""
		} else if i+1 == len(cmds) && i > 0 && startsAtAltitude(cmds[i-1]) {
			cmds[i-1] = at + "/" + cmds[i-1]
		}
	}

	// A second heading restates the first: the controller corrected it.
	if last := lastIndexFunc(cmds, isAbsoluteHeading); last >= 0 {
		for i := range cmds[:last] {
			if isAbsoluteHeading(cmds[i]) {
				cmds[i] = ""
			}
		}
	}

	// "Maintain that until Dennis" ends the speed assigned before it.
	for i, cmd := range cmds {
		until, ok := strings.CutPrefix(cmd, untilMarker)
		if !ok {
			continue
		}
		cmds[i] = ""
		for j, prev := range slices.Backward(cmds[:i]) {
			if len(prev) > 1 && prev[0] == 'S' && isDigits(prev[1:]) {
				cmds[j] += until
				break
			}
		}
	}
	// "Cleared to SWEET, hold west, as published": the hold is at the fix
	// of the direct before it.
	for i, cmd := range cmds {
		spec, ok := strings.CutPrefix(cmd, holdMarker)
		if !ok {
			continue
		}
		cmds[i] = "SAYAGAIN/FIX"
		for _, prev := range slices.Backward(cmds[:i]) {
			if fix, ok := strings.CutPrefix(prev, "D"); ok && isDirect(prev) && !strings.Contains(fix, "/") {
				cmds[i] = "H" + fix + spec
				break
			}
		}
	}

	// A crossing with no fix is at the fix of the direct before it, or
	// asks for the fix. One that names a fix is a crossing only if that
	// is the fix of the direct.
	for i, cmd := range cmds {
		rest, ok := strings.CutPrefix(cmd, crossMarker)
		if !ok {
			continue
		}
		named, crossing, _ := strings.Cut(rest, "/")
		cmds[i] = ""
		if named == "" {
			cmds[i] = "SAYAGAIN/FIX"
		}
		for _, prev := range slices.Backward(cmds[:i]) {
			if fix, ok := strings.CutPrefix(prev, "D"); ok && isDirect(prev) && !strings.Contains(fix, "/") {
				if named == "" || named == fix {
					cmds[i] = "C" + fix + "/" + crossing
				}
				break
			}
		}
	}

	// "Descend via the EAGUL five arrival, landing south": the runway
	// transition is that of the STAR descended via, and is moot without it.
	for i, cmd := range cmds {
		transition, ok := strings.CutPrefix(cmd, starTransitionMarker)
		if !ok {
			continue
		}
		cmds[i] = ""
		if j := slices.IndexFunc(cmds, func(cmd string) bool { return cmd == "DVS" || strings.HasPrefix(cmd, "DVS/") }); j >= 0 {
			cmds[j] += "/" + transition
		}
	}
	// "Descend via the LENDY one arrival, runway two two left" names the
	// runway transition, too (7110.65 4-5-7).
	if i := slices.IndexFunc(cmds, func(cmd string) bool { return strings.HasPrefix(cmd, "RWY") }); i >= 0 {
		j := slices.IndexFunc(cmds, func(cmd string) bool {
			return (cmd == "DVS" || strings.HasPrefix(cmd, "DVS/")) && !strings.Contains(cmd, "/R") && !strings.Contains(cmd, "/L")
		})
		if j >= 0 {
			cmds[j] += "/R" + strings.TrimPrefix(cmds[i], "RWY")
			cmds[i] = ""
		}
	}

	// "Radar service terminated, squawk VFR, frequency change approved":
	// the pilot squawks 1200 and leaves the frequency for the radar
	// service terminated, and says so.
	if slices.Contains(cmds, "RST") {
		cmds = slices.DeleteFunc(cmds, func(cmd string) bool { return cmd == "SQ1200" || cmd == "FC" })
	}

	// "Released for departure at one four three five, void if not off by
	// one four four five": the release time and the void time are the
	// release's, and a void time implies it.
	// A time that wasn't understood leaves the release for the pilot to ask
	// about.
	isRelease := func(cmd string) bool {
		return cmd == "REL" || strings.HasPrefix(cmd, releaseAtMarker) || strings.HasPrefix(cmd, voidMarker)
	}
	if slices.Contains(cmds, "SAYAGAIN/TIME") {
		cmds = slices.DeleteFunc(cmds, isRelease)
	} else if i := slices.IndexFunc(cmds, isRelease); i >= 0 {
		marked := func(marker string) string {
			if j := slices.IndexFunc(cmds, func(cmd string) bool { return strings.HasPrefix(cmd, marker) }); j >= 0 {
				return strings.TrimPrefix(cmds[j], marker)
			}
			return ""
		}
		rel := "REL" + marked(voidMarker)
		if at := marked(releaseAtMarker); at != "" {
			rel = "REL@" + at
			if void := marked(voidMarker); void != "" {
				rel += "/" + void
			}
		}
		cmds = slices.Insert(slices.DeleteFunc(cmds, isRelease), i, rel)
	}

	// "Follow that traffic" asks whether the pilot has it, unless a visual
	// approach clearance follows: that clearance follows the traffic in
	// sight.
	if i := slices.Index(cmds, followMarker); i >= 0 {
		cmds[i] = "TRAFFIC"
		if slices.ContainsFunc(cmds, func(cmd string) bool { return strings.HasPrefix(cmd, "CVA") }) {
			cmds[i] = ""
		}
	}

	// "Maintain two two zero until BALTR, then resume published speed"
	// says what happens at BALTR, which the speed's end already does.
	prev := ""
	for i, cmd := range cmds {
		if cmd == "SPUB" && strings.HasPrefix(prev, "S") && strings.Contains(prev, "/U") {
			cmds[i] = ""
		} else if cmd != "" {
			prev = cmd
		}
	}

	// After "cross FIX at ALT", a climb or descent starts at the fix.
	for i := 0; i+1 < len(cmds); i++ {
		fix, crossAlt, ok := plainCrossing(cmds[i])
		if !ok {
			continue
		}
		if letter, alt, ok := altitudeCommand(cmds[i+1]); ok {
			if letter == 'A' {
				letter = 'D'
				if crossAlt > 0 && alt > crossAlt {
					letter = 'C'
				}
			}
			cmds[i+1] = fmt.Sprintf("A%s/%c%d", fix, letter, alt)
			i++
		}
	}

	// The last altitude said is the one assigned. One said before it with
	// another value was replaced, and one with the same value is given
	// once. This comes after the crossings, because a climb or descent
	// that starts at a fix is a separate instruction.
	isAltitude := func(cmd string) bool { _, _, ok := altitudeCommand(cmd); return ok }
	if last := lastIndexFunc(cmds, isAltitude); last >= 0 {
		_, final, _ := altitudeCommand(cmds[last])
		given := false
		for i, cmd := range cmds {
			if _, alt, ok := altitudeCommand(cmd); ok {
				if given || alt != final {
					cmds[i] = ""
				}
				given = given || alt == final
			}
		}
	}

	cmds = slices.DeleteFunc(cmds, func(cmd string) bool { return cmd == "" })

	// A fix that the aircraft knows only from approaches that it does not
	// expect is on its way only along one of them: the transmission has to
	// name one, or the pilot asks which fix was meant.
	named := approachFixesNamed(cmds, ac)
	for i, cmd := range cmds {
		if fix, ok := directFix(cmd); ok && !named[fix] && onlyApproachFix(fix, ac) {
			cmds[i] = "SAYAGAIN/FIX"
		}
	}

	// A heading and a direct-to cannot both be flown: the route is the
	// instruction, and the heading was misheard. An approach clearance
	// includes intercepting its final approach course, and it settles
	// where the aircraft goes when a fix before it was not understood.
	direct := slices.ContainsFunc(cmds, isDirect)
	clearance := slices.ContainsFunc(cmds, isApproachClearance)
	cmds = slices.DeleteFunc(cmds, func(cmd string) bool {
		return direct && isAbsoluteHeading(cmd) || clearance && (cmd == "I" || cmd == "SAYAGAIN/FIX")
	})

	// "Approved" answers a request, and an acknowledgment answers
	// information: neither says anything next to an instruction.
	if len(cmds) > 1 {
		cmds = slices.DeleteFunc(cmds, func(cmd string) bool { return cmd == approvedMarker || cmd == rogerCommand })
	}
	// "Maintain VFR" says nothing next to an instruction that tells the
	// pilot how to.
	if slices.ContainsFunc(cmds, func(cmd string) bool { return strings.HasPrefix(cmd, "VFR/") }) {
		cmds = slices.DeleteFunc(cmds, func(cmd string) bool { return cmd == "VFR" })
	}

	// A command said twice, whether restated by the controller or repeated
	// by the recognizer, is carried out once.
	seen := make(map[string]bool)
	return slices.DeleteFunc(cmds, func(cmd string) bool {
		dup := seen[cmd]
		seen[cmd] = true
		return dup
	})
}

func lastIndexFunc(cmds []string, f func(string) bool) int {
	for i, cmd := range slices.Backward(cmds) {
		if f(cmd) {
			return i
		}
	}
	return -1
}

// plainCrossing splits a command to cross a fix ("CROSLY/A60") into the
// fix and the altitude, if it has one. A crossing at a distance from the
// fix or from the runway is not plain.
func plainCrossing(cmd string) (fix string, alt int, ok bool) {
	parts := strings.Split(cmd, "/")
	if len(parts) < 2 || len(parts[0]) < 2 || parts[0][0] != 'C' || isDigits(parts[0][1:]) ||
		strings.HasPrefix(parts[0], "CDME") || cmd == "CVS" || strings.HasPrefix(cmd, "CVS/") {
		return "", 0, false
	}
	if _, _, err := av.ParseDistanceDirection(parts[1]); err == nil {
		return "", 0, false
	}
	for _, part := range parts[1:] {
		if digits := strings.TrimRight(strings.TrimPrefix(part, "A"), "+-"); part[0] == 'A' && isDigits(digits) {
			alt, _ = strconv.Atoi(digits)
		}
	}
	return parts[0][1:], alt, true
}
