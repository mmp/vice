// cmd/sttreview/checks.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/mmp/vice/speech/stt"
)

// keywordChecks lists transcript keywords that promise a command of some
// kind and the predicate over the output commands that satisfies them.
var keywordChecks = []struct {
	word string
	ok   func(cmds []string) bool
}{
	{"heading", catIn("heading", "depart_heading")},
	{"descend", catIn("altitude", "crossing")},
	{"climb", catIn("altitude", "crossing")},
	{"speed", catIn("speed", "crossing")},
	{"knots", catIn("speed", "crossing")},
	{"maintain", anyOf(catIn("altitude", "speed", "crossing", "heading"), literal("VISSEP", "VFR"))},
	{"squawk", squawkOK},
	{"ident", squawkOK},
	{"direct", anyOf(catIn("navigation", "cleared_approach", "expect_approach", "depart_heading"), whenAbleDirect)},
	{"contact", contactOK},
	{"tower", contactOK},
	{"cleared", catIn("cleared_approach", "navigation", "altitude")},
	{"expect", anyOf(catIn("expect_approach"), literal("ROGER"))},
	{"traffic", anyOf(catIn("traffic", "advisory", "wake"), literal("VISSEP", "RST"))},
}

func catIn(cats ...string) func([]string) bool {
	return func(cmds []string) bool {
		return slices.ContainsFunc(cmds, func(c string) bool {
			return slices.Contains(cats, commandCategory(c))
		})
	}
}

func literal(names ...string) func([]string) bool {
	return func(cmds []string) bool {
		return slices.ContainsFunc(cmds, func(c string) bool { return slices.Contains(names, c) })
	}
}

func anyOf(preds ...func([]string) bool) func([]string) bool {
	return func(cmds []string) bool {
		for _, p := range preds {
			if p(cmds) {
				return true
			}
		}
		return false
	}
}

func contactOK(cmds []string) bool {
	return slices.ContainsFunc(cmds, func(c string) bool {
		return c == "TO" || strings.HasPrefix(c, "TO/") || c == "FC" || c == "MF"
	})
}

// whenAbleDirect reports whether a command is a heading to fly until the
// pilot can go direct (L120/RDWAVEY), which is a direct-to as well.
func whenAbleDirect(cmds []string) bool {
	return slices.ContainsFunc(cmds, func(c string) bool {
		_, direct, ok := strings.Cut(c, "/")
		return ok && strings.ContainsRune("HLR", rune(c[0])) &&
			(strings.HasPrefix(direct, "D") || strings.HasPrefix(direct, "LD") || strings.HasPrefix(direct, "RD"))
	})
}

func squawkOK(cmds []string) bool {
	return slices.ContainsFunc(cmds, func(c string) bool {
		return strings.HasPrefix(c, "SQ") || c == "ID"
	})
}

// ackWords end a transmission that only acknowledges; the expected output
// is silence even though the callsign digits go unechoed.
var ackWords = map[string]bool{
	"roger": true, "wilco": true, "copy": true, "affirm": true,
	"affirmative": true, "hello": true, "hey": true,
}

// radarish words precede "contact" in "radar contact" and its garbles;
// such a "contact" is informational, not a frequency-change instruction.
var radarish = map[string]bool{
	"radar": true, "rate": true, "read": true, "reader": true,
	"rare": true, "wait": true, "of": true, "route": true,
}

// consistencyFlags applies transcript-vs-output plausibility checks to the
// current decoder output.
func consistencyFlags(transcript, current string) []string {
	tokens := stt.ReadWords(transcript)
	var flags []string

	fields := strings.Fields(current)
	var cmds []string
	if len(fields) > 1 {
		cmds = fields[1:]
	}

	nonFiller := 0
	for _, t := range tokens {
		if !stt.IsStopword(strings.ToLower(t.Text)) {
			nonFiller++
		}
	}
	if current == "" && nonFiller >= 5 {
		flags = append(flags, "silence-on-content")
	}
	if strings.Contains(current, "SAYAGAIN") {
		flags = append(flags, "sayagain")
	}

	// Keyword checks: an exact command keyword in the transcript should be
	// reflected by a command of the corresponding kind.
	for _, kc := range keywordChecks {
		for i, t := range tokens {
			if strings.ToLower(t.Text) != kc.word {
				continue
			}
			if kc.word == "contact" && i > 0 && radarish[strings.ToLower(tokens[i-1].Text)] {
				continue
			}
			if !kc.ok(cmds) {
				flags = append(flags, "keyword-"+kc.word)
			}
			break
		}
	}

	// Number check: every multi-digit number in the transcript should
	// appear (allowing for the standard encodings) somewhere in the output.
	// An acknowledgment-only transmission is correctly answered with
	// silence, its unechoed callsign digits notwithstanding.
	if current == "" && slices.ContainsFunc(tokens, func(t stt.Word) bool {
		return ackWords[strings.ToLower(t.Text)]
	}) {
		return flags
	}
	outRuns := digitRuns(current)
	correctionAt := slices.IndexFunc(tokens, func(t stt.Word) bool {
		return strings.EqualFold(t.Text, "correction")
	})
	hasContact := contactOK(cmds)
	for i, t := range tokens {
		// Frequency digits ("one two six point eight") are not echoed in
		// FC/TO outputs; skip numbers adjacent to "point".
		if (i > 0 && strings.EqualFold(tokens[i-1].Text, "point")) ||
			(i+1 < len(tokens) && strings.EqualFold(tokens[i+1].Text, "point")) {
			continue
		}
		// Altimeter readings are informational and stripped by design.
		if (i > 0 && strings.EqualFold(tokens[i-1].Text, "altimeter")) ||
			(i > 1 && strings.EqualFold(tokens[i-2].Text, "altimeter")) {
			continue
		}
		// Content before a "correction" is retracted.
		if correctionAt >= 0 && i < correctionAt {
			continue
		}
		// Runway numbers are absorbed into approach IDs; localizer/approach
		// references likewise ("intercept runway two two localizer" -> I).
		if i > 0 && strings.EqualFold(tokens[i-1].Text, "runway") {
			continue
		}
		if i+1 < len(tokens) {
			next := strings.ToLower(tokens[i+1].Text)
			if next == "localizer" || next == "approach" {
				continue
			}
		}
		// A frequency spoken without "point" ("tower one three three
		// niner") is not echoed by TO/FC outputs.
		if hasContact && len(t.Text) >= 3 && t.Text[0] == '1' {
			continue
		}
		var cands []string
		switch t.Kind {
		case stt.WordNumber:
			if len(t.Text) < 2 {
				continue
			}
			cands = append(cands, t.Text, t.Text+"0")
			if before, ok := strings.CutSuffix(t.Text, "0"); ok {
				cands = append(cands, before)
			}
			if t.Value >= 1000 && t.Value%100 == 0 {
				cands = append(cands, strconv.Itoa(t.Value/100))
			}
		case stt.WordAltitude:
			// Altitudes are encoded in hundreds of feet in commands.
			cands = append(cands, strconv.Itoa(t.Value))
		default:
			continue
		}
		matched := false
		for _, c := range cands {
			for _, r := range outRuns {
				// Subsequence covers dropped-middle-digit callsign matches
				// ("three nine" resolving to ASA389).
				if strings.Contains(r, c) || strings.Contains(c, r) || isSubsequence(c, r) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			flags = append(flags, "unconsumed-number")
			break
		}
	}

	return flags
}

// isSubsequence reports whether sub's characters appear in s in order.
func isSubsequence(sub, s string) bool {
	i := 0
	for j := 0; j < len(s) && i < len(sub); j++ {
		if s[j] == sub[i] {
			i++
		}
	}
	return i == len(sub)
}

// digitRuns returns the maximal runs of digits in s.
func digitRuns(s string) []string {
	var runs []string
	start := -1
	for i := 0; i <= len(s); i++ {
		digit := i < len(s) && s[i] >= '0' && s[i] <= '9'
		if digit && start < 0 {
			start = i
		} else if !digit && start >= 0 {
			runs = append(runs, s[start:i])
			start = -1
		}
	}
	return runs
}
