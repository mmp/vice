// speech/stt/tokens.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	av "github.com/mmp/vice/aviation"
)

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
		if side, ok := av.RunwaySuffixes[strings.ToUpper(words[n-1])]; ok {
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
