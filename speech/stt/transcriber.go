// speech/stt/transcriber.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// Package stt turns the speech recognizer's transcript of a controller's
// transmission into the commands for the aircraft it addresses.
//
// The decoder treats the transcript as a noisy rendering of what the
// controller said. What the controller can say is known: a callsign of an
// aircraft on the frequency, then instructions in standard phraseology
// about the fixes, procedures and approaches of that aircraft. The
// decoder searches for the callsign and instructions that best explain
// the sound of the transcript, where "explain" is measured by how closely
// the words that were written sound like the words of the hypothesis.
package stt

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mmp/vice/log"
)

// Transcriber converts speech transcripts to aircraft control commands.
type Transcriber struct {
	lg *log.Logger
}

// NewTranscriber creates a new STT transcriber.
func NewTranscriber(lg *log.Logger) *Transcriber {
	return &Transcriber{lg: lg}
}

// Commands that lead the output when the controller revised what they had
// just transmitted. The simulator decides what to undo: CORRECTION
// retracts the previous transmission only if it went to a different
// aircraft, ROLLBACK always does.
const (
	correctionCommand = "CORRECTION"
	rollbackCommand   = "ROLLBACK"
	// immediateCommand marks instructions to carry out immediately, which
	// the pilot does with less delay than usual.
	immediateCommand = "IMMEDIATE"
)

// DecodeTranscript converts a speech transcript to aircraft control commands.
// It returns one of:
//   - "{CALLSIGN} {CMD1} {CMD2} ..." for successful parsing
//   - "{CALLSIGN} AGAIN" if callsign identified but commands unclear
//   - "{CALLSIGN} CORRECTION {commands}" for a transmission that revises the previous one
//   - "{CALLSIGN} ROLLBACK" for one that retracts it outright
//   - "" if transcript is empty, asks nothing of the pilot, or no callsign could be matched
//
// Commands may include SAYAGAIN/TYPE where the words that open an
// instruction were recognized but its value was not (e.g., "fly heading
// blark" gives "SAYAGAIN/HEADING"). The aircraft carries out the other
// commands and asks for the missed part again.
//
// controllerRadioName is the user's controller radio name; it is not
// used.
func (t *Transcriber) DecodeTranscript(aircraft map[string]Aircraft, transcript string, controllerRadioName string) (string, error) {
	return t.Decode(aircraft, transcript).Decoded, nil
}

// Decode is DecodeTranscript, with the phraseology rules that the output
// came from.
func (t *Transcriber) Decode(aircraft map[string]Aircraft, transcript string) Attempt {
	a, _ := t.decode(aircraft, transcript)
	return a
}

// decode is DecodeTranscript; settled is as for decodeTransmission.
func (t *Transcriber) decode(aircraft map[string]Aircraft, transcript string) (a Attempt, settled bool) {
	start := time.Now()
	logLocalStt("=== DecodeTranscript START ===")
	logLocalStt("input transcript: %q", transcript)

	tokens := tokenize(transcript)
	a, settled = decodeTransmission(aircraft, tokens)
	a.Transcript, a.Decoded = transcript, markUrgent(a.Decoded, tokens)

	logLocalStt("=== DecodeTranscript END: %q (time=%s) ===", a.Decoded, time.Since(start))
	if t.lg != nil {
		t.lg.Infof("local STT: %q -> %q (time=%s)", transcript, a.Decoded, time.Since(start))
	}
	return a, settled
}

// Inconclusive reports whether the decoder's output for a transmission
// leaves it unanswered: the output is empty, or it asks for the
// transmission or a part of it to be said again.
func Inconclusive(decoded string) bool {
	_, commands, _ := strings.Cut(decoded, " ")
	return commands == "" || commands == "AGAIN" || strings.Contains(commands, "SAYAGAIN/")
}

// Attempt is one transcript of a transmission and the decoder's output for
// it.
type Attempt struct {
	Transcript string
	Decoded    string
	// Rules are the templates of the phraseology rules that the
	// instructions in Decoded matched, each once.
	Rules []string
}

// RetryDecode is what DecodeWithRetry made of a transmission.
type RetryDecode struct {
	Attempt           // The attempt that stands
	Retried   bool    // Whether the transmission was transcribed a second time
	UsedRetry bool    // Whether the attempt that stands is the second one
	Discarded Attempt // The attempt that does not stand, if there were two
}

// DecodeWithRetry decodes a transcript as DecodeTranscript does. If the
// output is inconclusive, it calls retranscribe for a second transcript
// of the same transmission, made in another way, and decodes that one too.
// The second attempt stands if its output is conclusive, or if it gave
// some output and the first gave none. Silence for words that were
// understood and ask nothing of the pilot is conclusive.
//
// A recognizer can fail on a transmission in a way that does not repeat
// when its input changes a little, and an inconclusive output is the sign
// that it may have. The second transcript costs time, so it is not made
// for a transmission that was understood.
func (t *Transcriber) DecodeWithRetry(aircraft map[string]Aircraft, transcript string, controllerRadioName string,
	retranscribe func() (string, error)) (RetryDecode, error) {
	conclusive := func(out string, settled bool) bool { return !Inconclusive(out) || out == "" && settled }
	first, settled := t.decode(aircraft, transcript)
	if conclusive(first.Decoded, settled) {
		return RetryDecode{Attempt: first}, nil
	}

	text, err := retranscribe()
	if err != nil {
		return RetryDecode{Attempt: first}, fmt.Errorf("second transcript: %w", err)
	}
	second, settled := t.decode(aircraft, text)

	d := RetryDecode{Attempt: first, Retried: true, Discarded: second}
	if conclusive(second.Decoded, settled) || first.Decoded == "" && second.Decoded != "" {
		d.Attempt, d.UsedRetry, d.Discarded = second, true, first
	}
	stands := map[bool]string{false: "first", true: "second"}[d.UsedRetry]
	logLocalStt("retry: first transcript %q -> %q is inconclusive; second transcript %q -> %q; the %s stands",
		first.Transcript, first.Decoded, second.Transcript, second.Decoded, stands)
	if t.lg != nil {
		t.lg.Infof("local STT retry: first %q -> %q, second %q -> %q, the %s stands",
			first.Transcript, first.Decoded, second.Transcript, second.Decoded, stands)
	}
	return d, nil
}

// DecodeCommandsForCallsign parses commands from a transcript for a known
// callsign. This is used when the controller repeats a command without
// saying the callsign after an aircraft replied "AGAIN".
// Returns one of:
//   - "{commands}" for successfully parsed commands
//   - "AGAIN" if no commands could be parsed
//   - "" if transcript is empty
func (t *Transcriber) DecodeCommandsForCallsign(aircraft map[string]Aircraft, transcript string, callsign string) (string, error) {
	tokens := tokenize(transcript)
	if len(tokens) == 0 {
		return "", nil
	}
	ac, ok := aircraft[callsign]
	if !ok {
		return "AGAIN", nil
	}
	r := readInstructions(tokens, 0, &ac)
	if !r.understood {
		return "AGAIN", nil
	}
	return strings.Join(r.commands, " "), nil
}

// GetUsageStats returns usage statistics for this provider.
func (t *Transcriber) GetUsageStats() string {
	return "local algorithmic parser (no API calls)"
}

// instructions is what was made of the words after a callsign.
type instructions struct {
	commands []string
	kinds    map[ruleKind]bool
	rules    []string // the templates of the rules that matched, each once
	evidence float32
	// understood is true if any of the words were read as part of the
	// phraseology, whether or not they gave the pilot something to do.
	understood bool
	// explained is true if every word after the first that was read as
	// part of the phraseology was read so too, or says nothing.
	explained bool
}

// readInstructions decodes the tokens from start as instructions to an
// aircraft.
func readInstructions(tokens []token, start int, ac *Aircraft) instructions {
	p := thePhraseology()
	d := newDecoding(p, tokens, ac)
	d.start = start
	d.splitCrossings()
	in := d.interpret(p.rules, start)
	cmds, kinds := d.commands(in)
	var rules []string
	for _, s := range in.segments {
		logLocalStt("  [%d,%d) %q -> %v (evidence %.2f)", s.start, s.end, s.rule.template, s.commands, s.evidence)
		rules = append(rules, s.rule.template)
	}
	slices.Sort(rules)
	// Words that only act on other instructions say nothing themselves.
	understood := false
	for kind := range kinds {
		understood = understood || kind != kindThen && kind != kindDisregard && kind != kindCorrection
	}
	// Words before the first that was understood may be a facility's
	// name, garbled: "four center, welcome" for "Fort Worth Center".
	explained := len(in.segments) > 0
	for i, s := range in.segments {
		next := len(d.tokens)
		if i+1 < len(in.segments) {
			next = in.segments[i+1].start
		}
		explained = explained && !d.unexplained(s.end, next)
	}
	return instructions{commands: compose(cmds, ac), kinds: kinds, rules: slices.Compact(rules), evidence: in.evidence,
		understood: understood, explained: explained}
}

// splitCrossings rewrites each word after the callsign that the
// recognizer made of "cross" and the name of one of the aircraft's fixes
// ("crossroads" for "cross Rhodes") as the two words.
func (d *decoding) splitCrossings() {
	const cross = "cross"
	isFix := func(tok token) bool {
		return slices.ContainsFunc(d.fixNames(), func(n name) bool {
			return soundSimilarity(tok.sounds, n.spoken.sounds)*n.prior >= sureNameFloor
		})
	}
	tokens := make([]token, 0, len(d.tokens))
	for i, tok := range d.tokens {
		rest, ok := strings.CutPrefix(tok.text, cross)
		fix := token{text: rest, sounds: pronounce(rest)}
		if i < d.start || !ok || len(rest) < 3 || d.phraseology.vocabulary[tok.text] || !isFix(fix) {
			tokens = append(tokens, tok)
			continue
		}
		tokens = append(tokens, token{text: cross, sounds: pronounce(cross)}, fix)
	}
	d.tokens = tokens
}

// markUrgent marks the instructions of an alert that says to act
// "immediately" (7110.65 2-1-6, 5-9-7): "traffic alert, turn right
// immediately heading two seven zero".
func markUrgent(out string, tokens []token) string {
	said := func(word string) bool {
		return slices.ContainsFunc(tokens, func(t token) bool { return t.text == word })
	}
	if !said("alert") || !said("immediately") {
		return out
	}
	callsign, commands, ok := strings.Cut(out, " ")
	if !ok || commands == "AGAIN" || strings.HasPrefix(commands, rollbackCommand) {
		return out
	}
	if rest, ok := strings.CutPrefix(commands, correctionCommand+" "); ok {
		return callsign + " " + correctionCommand + " " + immediateCommand + " " + rest
	}
	return callsign + " " + immediateCommand + " " + commands
}

// asksForCallsign reports whether the transmission asks an aircraft that
// is not named to say its callsign: "last aircraft, say callsign again",
// "aircraft calling, state your call sign".
func asksForCallsign(tokens []token) bool {
	for i, t := range tokens {
		if t.text != "say" && t.text != "state" {
			continue
		}
		for j := i + 1; j < min(i+4, len(tokens)); j++ {
			if tokens[j].text == "callsign" || (tokens[j].text == "call" && j+1 < len(tokens) && tokens[j+1].text == "sign") {
				return true
			}
		}
	}
	return false
}

// lastAddressed returns the aircraft the controller most recently
// transmitted to. A correction that names no aircraft is for them.
func lastAddressed(addressees []addressee) *addressee {
	if i := slices.IndexFunc(addressees, func(a addressee) bool { return a.aircraft.LastAddressed }); i >= 0 {
		return &addressees[i]
	}
	return nil
}

// decodeTransmission decodes the tokens of one transmission. The Attempt
// has the output and its rules but not the transcript. The second result,
// settled, is true when the output is silence because the words were
// understood and ask nothing of the pilot ("Boston Center, good evening"),
// rather than because they were not understood.
func decodeTransmission(aircraft map[string]Aircraft, tokens []token) (a Attempt, settled bool) {
	// "Break, break" separates messages to different aircraft. Only one
	// response is possible; decode the message the controller ended with.
	for i := len(tokens) - 2; i >= 0; i-- {
		if tokens[i].text == "break" && tokens[i+1].text == "break" {
			tokens = tokens[i+2:]
			break
		}
	}
	logLocalStt("tokens: %v", tokenTexts(tokens))
	if len(tokens) == 0 || len(aircraft) == 0 {
		return Attempt{}, false
	}

	addressees := makeAddressees(aircraft)
	last := lastAddressed(addressees)
	rollback := func(fallback *addressee) string {
		if last != nil {
			return last.aircraft.Callsign + " " + rollbackCommand
		}
		if fallback != nil {
			return fallback.aircraft.Callsign + " " + rollbackCommand
		}
		return ""
	}
	lead := func(tokens []token) int {
		return slices.IndexFunc(tokens, func(t token) bool { return !isStopword(t.text) })
	}

	// How the transmission opens says whether it revises the previous
	// one.
	// unaddressed is set when the opening allows the callsign to be left
	// out: the transmission is then for the aircraft addressed last.
	correction, unaddressed := false, false
	if i := lead(tokens); i >= 0 && tokens[i].text == "correction" {
		correction = true
		tokens = tokens[i+1:]
	}
	if i := indexPhrase(tokens, 4, "not", "for", "you"); i >= 0 {
		// "That was not for you" retracts the previous transmission.
		tokens = tokens[i+3:]
		if lead(tokens) < 0 {
			return Attempt{Decoded: rollback(nil)}, true
		}
		correction = true
	}
	if i := lead(tokens); i >= 0 && (tokens[i].text == "negative" || tokens[i].text == "no") && i+1 < len(tokens) {
		rest := tokens[i+1:]
		j := -1
		if indexPhrase(rest, 1, "that", "was", "for") == 0 {
			j = 3
		} else if indexPhrase(rest, 1, "was", "for") == 0 {
			j = 2
		}
		if j > 0 {
			// "Negative, that was for Delta four five six": the previous
			// transmission went to the wrong aircraft, and the rest of this
			// one is for the right one.
			d := newDecoding(thePhraseology(), rest[j:], nil)
			ms := d.matchCallsigns(addressees)
			if len(ms) == 0 {
				return Attempt{Decoded: rollback(nil)}, true
			}
			m := ms[0]
			r := readInstructions(rest[j:], m.end, &m.addressee.aircraft)
			if len(r.commands) == 0 {
				return Attempt{Decoded: rollback(m.addressee), Rules: r.rules}, true
			}
			out := m.addressee.aircraft.Callsign + " " + correctionCommand + " " + strings.Join(r.commands, " ")
			return Attempt{Decoded: out, Rules: r.rules}, true
		}
		unaddressed = true
		tokens = rest
	}
	if lead(tokens) < 0 {
		return Attempt{}, false
	}
	// answer is the response for a callsign and what was made of the
	// words after it.
	answer := func(c callsignMatch, r instructions, correction bool) (Attempt, bool) {
		return Attempt{Decoded: assemble(c, r, correction), Rules: r.rules},
			r.understood && r.explained && len(r.commands) == 0
	}

	// The callsign comes first, and it alone decides which aircraft is
	// addressed: nothing said after it changes that. A correction that
	// opens with an instruction names no aircraft and is for the one that
	// was addressed last.
	d := newDecoding(thePhraseology(), tokens, nil)
	if i := lead(tokens); (correction || unaddressed) && last != nil && thePhraseology().vocabulary[tokens[i].text] {
		c := callsignMatch{addressee: last, name: 1, ident: 1}
		return answer(c, readInstructions(tokens, 0, &last.aircraft), true)
	}
	// restart decodes the transmission from the callsign after a
	// "correction" in rest, if there is one: the controller started over.
	// immediate says that rest follows a callsign, so that a "correction"
	// at its start corrects that callsign.
	restart := func(rest []token, immediate bool) (a Attempt, settled, ok bool) {
		for i, tok := range rest {
			if tok.text != "correction" || i+1 >= len(rest) {
				continue
			}
			sub := newDecoding(thePhraseology(), rest[i+1:], nil)
			if ms := sub.matchCallsigns(addressees); len(ms) > 0 && ms[0].start == 0 &&
				(ms[0].certain() || immediate && i == 0 && ms[0].ident == 1) {
				a, settled := decodeTransmission(aircraft, rest[i+1:])
				return a, settled, true
			}
		}
		return Attempt{}, false, false
	}

	candidates := d.matchCallsigns(addressees)
	if len(candidates) == 0 {
		// "Last aircraft, say callsign again" names no aircraft and is for
		// the pilot heard last. With a callsign, "say callsign" is a
		// misrecognition.
		if asksForCallsign(tokens) {
			if i := slices.IndexFunc(addressees, func(a addressee) bool { return a.aircraft.LastHeard }); i >= 0 {
				return Attempt{Decoded: addressees[i].aircraft.Callsign + " CALLSIGN"}, true
			}
			return Attempt{}, true
		}
		if (correction || unaddressed) && last != nil {
			c := callsignMatch{addressee: last, name: 1, ident: 1}
			return answer(c, readInstructions(tokens, 0, &last.aircraft), true)
		}
		a, settled, _ := restart(tokens, false)
		return a, settled
	}

	// Two aircraft with the same identifier, heard exactly: the one whose
	// name the words before it resemble is addressed. If neither stands
	// out, one of them asks which was meant.
	if i, ambiguous := d.settleSharedIdent(candidates); ambiguous {
		return Attempt{Decoded: candidates[0].addressee.aircraft.Callsign + " SAYAGAIN/CALLSIGN"}, false
	} else if i > 0 {
		candidates[0], candidates[i] = candidates[i], candidates[0]
	}

	// The same callsign can be read as ending at different words, when
	// what follows it could be more of its number. The reading that
	// leaves the instructions making the most sense is the right one.
	// An identifier that was heard exactly is the whole callsign: no
	// reading that takes in more words competes with it.
	exact := slices.ContainsFunc(candidates, func(c callsignMatch) bool {
		return c.addressee.aircraft.Callsign == candidates[0].addressee.aircraft.Callsign && c.ident == 1
	})
	var best callsignMatch
	var bestInstructions instructions
	for _, c := range candidates {
		if c.addressee.aircraft.Callsign != candidates[0].addressee.aircraft.Callsign || exact && c.ident < 1 {
			continue
		}
		r := readInstructions(tokens, c.end, &c.addressee.aircraft)
		logLocalStt("callsign %s [%d,%d): evidence %.2f (name %.2f, ident %.2f), instructions %.2f %v",
			c.addressee.aircraft.Callsign, c.start, c.end, c.evidence, c.name, c.ident, r.evidence, r.commands)
		if best.addressee == nil || c.evidence+r.evidence > best.evidence+bestInstructions.evidence {
			best, bestInstructions = c, r
		}
	}

	// After the callsign, "correction" and another callsign starts the
	// transmission over, and "not for you" withdraws it from this aircraft.
	rest := tokens[best.end:]
	if a, settled, ok := restart(rest, true); ok {
		return a, settled
	}
	if i := indexPhrase(rest, 4, "not", "for", "you"); i >= 0 {
		rest = rest[i+3:]
		sub := newDecoding(thePhraseology(), rest, nil)
		ms := sub.matchCallsigns(addressees)
		if len(ms) == 0 {
			return Attempt{Decoded: best.addressee.aircraft.Callsign + " " + rollbackCommand}, true
		}
		return answer(ms[0], readInstructions(rest, ms[0].end, &ms[0].addressee.aircraft), true)
	}

	return answer(best, bestInstructions, correction)
}

// settleSharedIdent looks for readings of the callsign as other aircraft
// that are as good as the best one, each with its identifier heard exactly:
// "sata six thirty three" with Southwest 633 and FedEx 633 on the
// frequency. It returns the index of the reading of the aircraft whose name
// the words before the identifier resemble most, however faintly. If no
// aircraft stands out from the others by its name, ambiguous is true.
func (d *decoding) settleSharedIdent(ms []callsignMatch) (pick int, ambiguous bool) {
	best := ms[0]
	if best.ident < 1 {
		return 0, false
	}
	resemblance := d.nameResemblance(best)
	var next float32
	shared := false
	for i, o := range ms[1:] {
		if sameAircraft(*o.addressee, *best.addressee) || o.ident < 1 || o.end != best.end ||
			best.evidence-o.evidence >= tieTolerance {
			continue
		}
		shared = true
		if r := d.nameResemblance(o); r > resemblance {
			pick, resemblance, next = i+1, r, resemblance
		} else {
			next = max(next, r)
		}
	}
	return pick, shared && resemblance-next < expectedNameMargin
}

// nameResemblance returns how closely the words before the identifier of
// a callsign reading sound like the aircraft's name.
func (d *decoding) nameResemblance(m callsignMatch) float32 {
	if m.start == 0 {
		return 0
	}
	heard := pronouncePhrase(d.spanText(0, m.start))
	var best float32
	for _, name := range m.addressee.names {
		best = max(best, soundSimilarity(heard, name.sounds))
	}
	return best
}

// indexPhrase returns the index at which the words appear in order in
// tokens, looking no further than the first within positions, or -1.
func indexPhrase(tokens []token, within int, words ...string) int {
	for i := 0; i < within && i+len(words) <= len(tokens); i++ {
		if slices.Equal(tokenTexts(tokens[i:i+len(words)]), words) {
			return i
		}
	}
	return -1
}

// assemble builds the response for a callsign and its instructions.
func assemble(c callsignMatch, r instructions, correction bool) string {
	callsign := c.addressee.aircraft.Callsign
	cmds := r.commands

	// A pilot is sent to another controller only once that controller has
	// the track. An aircraft cleared for the approach whose track the user
	// keeps goes to the tower, which the simulator handles.
	handoffAllowed := !c.addressee.aircraft.TrackedByUser || c.addressee.aircraft.State == stateClearedApproach
	if !handoffAllowed {
		cmds = slices.DeleteFunc(slices.Clone(cmds), func(cmd string) bool { return cmd == "FC" })
	}

	// Asking only for a fix again commits to an aircraft as much as
	// answering for it does; see below.
	if !c.certain() && !slices.ContainsFunc(cmds, func(cmd string) bool { return cmd != "SAYAGAIN/FIX" }) {
		cmds = nil
	}

	switch {
	case len(cmds) > 0:
		// The correction applies to instructions; a request to hear
		// something again revises nothing.
		if correction && slices.ContainsFunc(cmds, func(cmd string) bool { return !strings.HasPrefix(cmd, "SAYAGAIN") }) {
			return callsign + " " + correctionCommand + " " + strings.Join(cmds, " ")
		}
		return callsign + " " + strings.Join(cmds, " ")

	case r.kinds[kindDisregard]:
		// The controller took back what they said.
		return ""

	case r.understood && !r.kinds[kindCommand]:
		// Nothing was asked of the pilot.
		switch {
		case r.kinds[kindPositionID] && r.kinds[kindSignOff] && handoffAllowed:
			// The controller named a facility and signed off: a handoff.
			if correction {
				return callsign + " " + correctionCommand + " FC"
			}
			return callsign + " FC"
		case r.kinds[kindAcknowledgment]:
			return ""
		case r.kinds[kindPositionID] && c.addressee.aircraft.State == stateVFR:
			// A VFR pilot addressed with only the facility name is being
			// invited to make their request.
			if correction {
				return callsign + " " + correctionCommand + " GA"
			}
			return callsign + " GA"
		}
		return ""

	case r.understood || !c.certain():
		// Words that need no action get no answer: "standby for the
		// approach". Nor do words that were not understood when the
		// aircraft is in doubt: answering for the wrong aircraft is worse
		// than silence.
		return ""
	}
	return callsign + " AGAIN"
}

// token is one word of the transcript, prepared for matching.
type token struct {
	text    string        // lower case, with punctuation removed
	sounds  pronunciation // how the word sounds
	numeral bool          // text is a string of digits ("270")
	// initialism is set for a short word that the recognizer wrote in
	// capitals ("LSA"): it may have heard letters and not a word.
	initialism bool
}

// tokenize splits a transcript into tokens. Punctuation is dropped, a word
// that mixes letters and digits is split at each change ("alaska8383",
// "22L"), and "point" is restored between the halves of a decimal.
func tokenize(transcript string) []token {
	var tokens []token
	for field := range strings.FieldsSeq(transcript) {
		field = strings.Map(unaccent, field)
		words := splitField(strings.ToLower(field))
		for _, w := range words {
			if w == "rwy" {
				w = "runway"
			}
			tokens = append(tokens, token{text: w, sounds: pronounce(w), numeral: isDigits(w),
				initialism: len(words) == 1 && isInitialism(field)})
		}
	}
	return collapseLoops(tokens)
}

// unaccent returns a letter without its accent: the recognizer writes
// some names in the spelling of their language.
func unaccent(r rune) rune {
	const accented, plain = "àáâãäåçèéêëìíîïñòóôõöùúûüýÀÁÂÃÄÅÇÈÉÊËÌÍÎÏÑÒÓÔÕÖÙÚÛÜÝ", "aaaaaaceeeeiiiinooooouuuuyAAAAAACEEEEIIIINOOOOOUUUUY"
	if i := strings.IndexRune(accented, r); i >= 0 {
		return rune(plain[utf8.RuneCountInString(accented[:i])])
	}
	return r
}

// isInitialism reports whether a field of the transcript is two to four
// capital letters that are not a word the decoder knows how to say.
func isInitialism(field string) bool {
	field = strings.TrimFunc(field, func(r rune) bool { return !unicode.IsLetter(r) })
	if len(field) < 2 || len(field) > 4 || strings.ContainsFunc(field, func(r rune) bool { return r < 'A' || r > 'Z' }) {
		return false
	}
	_, known := lexicon()[strings.ToLower(field)]
	return !known
}

// splitField splits one whitespace-delimited field of the transcript into
// words.
func splitField(field string) []string {
	field = strings.ReplaceAll(field, "@", " at ")

	var words []string
	var cur strings.Builder
	var curDigits bool
	// afterDigits is set while reading letters that directly follow digits.
	afterDigits := false
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		// Letters written after digits are the letters of an identifier
		// ("4WJ"), each said on its own.
		if n := len(words); !curDigits && n > 0 && isDigits(words[n-1]) && afterDigits {
			for _, r := range cur.String() {
				words = append(words, string(r))
			}
		} else {
			words = append(words, cur.String())
		}
		cur.Reset()
	}
	runes := []rune(field)
	for i, r := range runes {
		switch {
		case unicode.IsDigit(r):
			if cur.Len() > 0 && !curDigits {
				flush()
			}
			curDigits = true
			cur.WriteRune(r)
		case unicode.IsLetter(r):
			if cur.Len() > 0 && curDigits {
				flush()
				afterDigits = true
			}
			curDigits = false
			cur.WriteRune(r)
		case r == '.' && curDigits && i+1 < len(runes) && unicode.IsDigit(runes[i+1]):
			flush()
			words = append(words, "point")
		case r == '\'':
			// "o'clock" and "that's" are single words.
		default:
			flush()
			afterDigits = false
		}
	}
	flush()

	// A runway written as a numeral and a letter ("22L") is spoken as the
	// number and the side.
	if n := len(words); n >= 2 && isDigits(words[n-2]) && len(words[n-2]) <= 2 {
		if side, ok := map[string]string{"l": "left", "r": "right", "c": "center"}[words[n-1]]; ok {
			words[n-1] = side
		}
	}
	return words
}

// collapseLoops reduces three or more consecutive repetitions of a one- or
// two-word group to a single occurrence: the recognizer loops on unclear
// audio. Repeated numbers are left alone because they are real content
// ("seven seven seven").
func collapseLoops(tokens []token) []token {
	sameText := func(a, b token) bool { return a.text == b.text }
	for group := 2; group >= 1; group-- {
		var out []token
		for i := 0; i < len(tokens); {
			reps := 1
			for i+(reps+1)*group <= len(tokens) &&
				slices.EqualFunc(tokens[i:i+group], tokens[i+reps*group:i+(reps+1)*group], sameText) {
				reps++
			}
			if reps >= 3 && !isNumberWord(tokens[i].text) {
				out = append(out, tokens[i:i+group]...)
				i += reps * group
			} else {
				out = append(out, tokens[i])
				i++
			}
		}
		tokens = out
	}
	return tokens
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// tokenTexts returns the text of each token, for logging.
func tokenTexts(tokens []token) []string {
	texts := make([]string, len(tokens))
	for i, t := range tokens {
		texts[i] = t.text
	}
	return texts
}
