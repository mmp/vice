// cmd/importfixpairs/splice.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"strings"
)

///////////////////////////////////////////////////////////////////////////
// Config splicing

// spliceConfig returns the config contents with the generated
// "fix_pair_configuration" as the first member of "facility_adaptations",
// replacing any existing one. It also returns the rendered block.
func spliceConfig(contents []byte, a *adaptation) ([]byte, string, error) {
	text := string(contents)

	if start, end, ok := findMember(text, `"fix_pair_configuration"`); ok {
		text = text[:start] + text[end:]
	}

	// Insert after the "facility_adaptations": { line, one level deeper.
	i := strings.Index(text, `"facility_adaptations"`)
	if i == -1 {
		return nil, "", fmt.Errorf(`no "facility_adaptations" member found`)
	}
	lineStart := strings.LastIndexByte(text[:i], '\n') + 1
	indent := text[lineStart:i]
	if strings.TrimSpace(indent) != "" {
		return nil, "", fmt.Errorf(`"facility_adaptations" is not at the start of a line`)
	}
	open := strings.IndexByte(text[i:], '{')
	if open == -1 {
		return nil, "", fmt.Errorf(`malformed "facility_adaptations"`)
	}
	insertAt := i + open + 1

	block := formatAdaptation(a, indent+"  ")
	return []byte(text[:insertAt] + "\n" + block + "," + text[insertAt:]), block, nil
}

// findMember locates a "key": value object member in JSON text, returning the
// range from the start of the key through the value's closing brace and any
// trailing comma and newline.
func findMember(text, key string) (start, end int, ok bool) {
	start = strings.Index(text, key)
	if start == -1 {
		return 0, 0, false
	}
	// Back up over the key's leading indentation so the whole line goes.
	lineStart := strings.LastIndexByte(text[:start], '\n') + 1
	if strings.TrimSpace(text[lineStart:start]) == "" {
		start = lineStart
	}
	i := strings.IndexByte(text[start:], '{')
	if i == -1 {
		return 0, 0, false
	}
	end, ok = matchBrace(text, i+start)
	if !ok {
		return 0, 0, false
	}
	for end < len(text) && (text[end] == ',' || text[end] == ' ') {
		end++
	}
	if end < len(text) && text[end] == '\n' {
		end++
	}
	return start, end, true
}

// matchBrace returns the index just past the '}' matching the '{' at open.
// Braces inside strings are skipped.
func matchBrace(text string, open int) (int, bool) {
	depth, inString, escaped := 0, false, false
	for i := open; i < len(text); i++ {
		c := text[i]
		switch {
		case escaped:
			escaped = false
		case inString:
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return i + 1, true
			}
		}
	}
	return 0, false
}

// findTopLevelKey locates `"key"` used as a member name at the top level of
// the object spanning text[open:close], returning the index of its opening
// quote.
func findTopLevelKey(text string, open, close int, key string) (int, bool) {
	depth, inString, escaped, strStart := 0, false, false, 0
	for i := open; i < close; i++ {
		c := text[i]
		switch {
		case escaped:
			escaped = false
		case inString:
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
				if depth == 1 && text[strStart+1:i] == key {
					j := i + 1
					for j < close && (text[j] == ' ' || text[j] == '\t') {
						j++
					}
					if j < close && text[j] == ':' {
						return strStart, true
					}
				}
			}
		case c == '"':
			inString, strStart = true, i
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
		}
	}
	return 0, false
}

// insertIntoAdaptationMember adds rendered `"key": value` entries at the head
// of the named object member of "facility_adaptations", creating the member
// when the config doesn't have one.
func insertIntoAdaptationMember(contents []byte, member string, entries []string) ([]byte, error) {
	text := string(contents)
	i := strings.Index(text, `"facility_adaptations"`)
	if i == -1 {
		return nil, fmt.Errorf(`no "facility_adaptations" member found`)
	}
	faIndent := text[strings.LastIndexByte(text[:i], '\n')+1 : i]
	open := strings.IndexByte(text[i:], '{')
	if open == -1 {
		return nil, fmt.Errorf(`malformed "facility_adaptations"`)
	}
	open += i
	faEnd, ok := matchBrace(text, open)
	if !ok {
		return nil, fmt.Errorf(`unbalanced braces in "facility_adaptations"`)
	}

	if keyIdx, ok := findTopLevelKey(text, open, faEnd, member); ok {
		mOpen := strings.IndexByte(text[keyIdx:], '{')
		if mOpen == -1 {
			return nil, fmt.Errorf("%q is not an object member", member)
		}
		mOpen += keyIdx
		memberIndent := text[strings.LastIndexByte(text[:keyIdx], '\n')+1 : keyIdx]
		entryIndent := memberIndent + "  "
		j := mOpen + 1
		for j < len(text) && (text[j] == ' ' || text[j] == '\t' || text[j] == '\r' || text[j] == '\n') {
			j++
		}
		block := "\n" + entryIndent + strings.Join(entries, ",\n"+entryIndent)
		if j < len(text) && text[j] == '}' { // empty member object
			block += "\n" + memberIndent
		} else {
			block += ","
		}
		return []byte(text[:mOpen+1] + block + text[mOpen+1:]), nil
	}

	// No such member: create it as the first entry of facility_adaptations.
	memberIndent := faIndent + "  "
	entryIndent := memberIndent + "  "
	block := "\n" + memberIndent + jsonStr(member) + ": {\n" + entryIndent +
		strings.Join(entries, ",\n"+entryIndent) + "\n" + memberIndent + "},"
	return []byte(text[:open+1] + block + text[open+1:]), nil
}
