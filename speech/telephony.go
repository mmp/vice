// speech/telephony.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// Callsign utilities

// GetACTypePronunciations returns all pronunciation variants for an aircraft type.
// For example, "C172" might return ["skyhawk", "cessna one seventy-two"].
// Returns nil if the type is not found in sayactype.json.
func GetACTypePronunciations(acType string) []string {
	if variants, ok := db.DB.Say.ACTypes[acType]; ok {
		return variants
	}
	return nil
}

// GetTrailing3Spoken returns the trailing 3 characters of a callsign as spoken phonetics.
// For "N123AB", returns "3 alpha bravo".
// For callsigns shorter than 3 chars (excluding N prefix), returns the whole number.
func GetTrailing3Spoken(callsign string) string {
	if len(callsign) < 2 {
		return ""
	}

	// Get the part after N (or the whole callsign if no N prefix)
	suffix := callsign
	if strings.HasPrefix(callsign, "N") {
		suffix = callsign[1:]
	}

	// Get trailing 3 characters
	if len(suffix) > 3 {
		suffix = suffix[len(suffix)-3:]
	}

	// Convert to spoken form
	var parts []string
	for _, ch := range strings.ToUpper(suffix) {
		if ch >= '0' && ch <= '9' {
			parts = append(parts, sayDigit(int(ch-'0')))
		} else if sp, ok := spokenLetters[string(ch)]; ok {
			parts = append(parts, strings.ToLower(sp))
		}
	}
	return strings.Join(parts, " ")
}

// isSpelledCallsign reports whether a callsign is spelled out character by
// character. That is an N-number, another country's registration such as
// Aruba's P4ABC or the Congo's TN123AB, or a callsign with no digits and no
// telephony such as the Canadian CGABC.
func isSpelledCallsign(callsign string) bool {
	prefix, fnum := av.SplitCallsign(callsign)
	if prefix == "N" || isRegistration(callsign) {
		return true
	}
	_, ok := db.DB.Callsigns[prefix]
	return fnum == "" && !ok
}

// isRegistration reports whether a callsign is a country's prefix followed
// by a callsign that fits one of the country's formats. A prefix with a
// digit, such as P4, 3A or 9XR, belongs to a country. A prefix of one or
// two letters belongs to a country when its telephony spells it in the
// spelling alphabet, as "Tango November" does TN but "Navy" does not VV,
// and the letters before the first digit are not another airline's code,
// as Republic's RPA1234 is not the Philippines' RP. The formats tell a
// registration from a military callsign that starts the same way, as the
// USAF's A61234 starts with the UAE's A6.
func isRegistration(callsign string) bool {
	letters, _ := av.SplitCallsign(callsign)
	_, lettersAreAirline := db.DB.Callsigns[letters]
	for n := 1; n <= 3 && n < len(callsign); n++ {
		code := callsign[:n]
		al, ok := db.DB.Airlines[code]
		if !ok || !slices.ContainsFunc(al.Callsign.CallsignFormats, func(f string) bool { return fitsCallsignFormat(callsign[n:], f) }) {
			continue
		}
		if strings.ContainsAny(code, "0123456789") ||
			(n <= 2 && spellsCode(al.Callsign.Name, code) && (code == letters || !lettersAreAirline)) {
			return true
		}
	}
	return false
}

// spellsCode reports whether telephony is code said in the spelling
// alphabet, one word per letter.
func spellsCode(telephony, code string) bool {
	words := strings.Fields(strings.ToLower(telephony))
	if len(words) != len(code) {
		return false
	}
	for i, w := range words {
		if c := code[i]; c < 'A' || c > 'Z' || w != SpellingAlphabet[c-'A'] {
			return false
		}
	}
	return true
}

// fitsCallsignFormat reports whether s could have come from a callsign
// format. A # is a digit, an @ is a letter, an x starts the format's
// weight and any other character stands for itself.
func fitsCallsignFormat(s, format string) bool {
	format, _, _ = strings.Cut(format, "x")
	if len(s) != len(format) {
		return false
	}
	for i := range len(format) {
		switch c := s[i]; format[i] {
		case '#':
			if c < '0' || c > '9' {
				return false
			}
		case '@':
			if c < 'A' || c > 'Z' {
				return false
			}
		default:
			if c != format[i] {
				return false
			}
		}
	}
	return true
}

// GetCallsignSpoken returns the spoken telephony string for a callsign, formatted as it would be
// pronounced. It is the speech-to-text spelling: it keys the command parser's aircraft context,
// so it uses the plain telephony name rather than the pronunciation files' voice-synthesis
// respellings.
// Example: "JBU520" → "jetblue five 20", "BAW22J" → "speedbird 22 juliet"
func GetCallsignSpoken(callsign string, cwtCategory string) string {
	var result string
	if isSpelledCallsign(callsign) {
		var s []string
		for _, ch := range callsign {
			if ch >= '0' && ch <= '9' {
				s = append(s, sayDigit(int(ch-'0')))
			} else {
				s = append(s, strings.ToLower(spokenLetters[string(ch)]))
			}
		}
		result = strings.Join(s, " ")
	} else {
		prefix, fnum := av.SplitCallsign(callsign)

		// Extract trailing letters from flight number (e.g., "22J" → suffix=" juliet")
		var suffix strings.Builder
		if suffixIdx := strings.IndexAny(fnum, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"); suffixIdx != -1 {
			for _, ch := range fnum[suffixIdx:] {
				suffix.WriteString(" " + strings.ToLower(spokenLetters[string(ch)]))
			}
			fnum = fnum[:suffixIdx]
		}

		tel := db.DB.Callsigns[prefix]
		result = strings.TrimSpace(tel + " " + sayFlightNumber(fnum) + suffix.String())
	}

	// Add heavy/super suffix
	if cwtCategory == "A" {
		result += " super"
	} else if len(cwtCategory) > 0 && cwtCategory[0] <= 'D' {
		result += " heavy"
	}

	return result
}

// GetFixTelephony returns the spoken name for a fix (navaid, airport, or waypoint).
// It uses pronunciations from sayfix.json when available, falls back to database
// lookups for navaids/airports, and uses StopShouting for other fixes.
func GetFixTelephony(fix string) string {
	if strings.HasPrefix(fix, "_") {
		if namedFix, dist, dir, ok := av.ParseSyntheticCrossingFix(fix); ok {
			return fmt.Sprintf("%d miles %s of %s", dist, math.Compass(dir.Heading()), GetFixTelephony(namedFix))
		}
		if _, dist, ok := av.ParseSyntheticDMEFix(fix); ok {
			return fmt.Sprintf("%d D M E", dist)
		}
	}

	// Cut off any trailing bits like COLIN.JT
	fix, _, _ = strings.Cut(fix, ".")

	if say, ok := db.DB.Say.Fixes[fix]; ok {
		return say
	}

	// For 3-char fixes or 4-char ICAO codes (VORs, airports), use the full name
	if len(fix) == 3 || len(fix) == 4 {
		if aid, ok := db.DB.Navaids[fix]; ok {
			return util.StopShouting(aid.Name)
		} else if ap, ok := db.DB.Airports[av.ICAOAirportCode(fix)]; ok {
			return ap.Name
		}
	}

	// Fall back to StopShouting for readability
	return util.StopShouting(fix)
}

// sayableAirportName returns the part of an airport's name that is said
// on the radio. What follows "Airport" is a dedication or an alternate
// name ("Reid-Hillview Airport of Santa Clara County"), and some suffixes
// aren't said.
func sayableAirportName(name string) string {
	name, _, _ = strings.Cut(name, " Airport")
	for _, extra := range []string{"Air Field", "Field", "Strip", "Airstrip", "International", "Regional"} {
		name = strings.TrimSuffix(name, " "+extra)
	}
	return name
}

// GetAirportTelephonyVariants returns all spoken name variants for an airport.
// This is used by STT for matching spoken airport names to ICAO codes.
// Returns all variants from sayairport.json if available, otherwise returns
// a slice with just the database name (if available), or nil if not found.
func GetAirportTelephonyVariants(icao string) []string {
	// First check sayairport.json for custom variants
	if variants, ok := db.DB.Say.Airports[icao]; ok && len(variants) > 0 {
		return variants
	}

	// Fall back to database name
	if ap, ok := db.DB.Airports[av.ICAOAirportCode(icao)]; ok && ap.Name != "" {
		if name := sayableAirportName(ap.Name); name != "" {
			return []string{name}
		}
	}

	return nil
}

// GetSIDTelephony returns the spoken form of a SID name.
// For example, "MERIT5" becomes "merit five".
func GetSIDTelephony(sid string) string {
	name, num := trimNumber(sid)
	if say, ok := db.DB.Say.SIDs[name]; ok {
		name = say
	}
	if num > 0 {
		return name + " " + sayDigit(num)
	}
	return name
}

// GetSTARTelephony returns the spoken form of a STAR name.
// For example, "CAMRN4" becomes "cameron four".
func GetSTARTelephony(star string) string {
	name, num := trimNumber(star)
	if say, ok := db.DB.Say.STARs[name]; ok {
		name = say
	}
	if num > 0 {
		return name + " " + sayDigit(num)
	}
	return name
}

// GetApproachTelephony returns the spoken form of an approach name.
// For example, "RNAV X Runway 22L" becomes "r-nav x-ray runway two two left".
func GetApproachTelephony(approach string) string {
	types, runway := approachTelephonyComponents(approach)
	if runway != "" {
		types = append(types, "runway", runway)
	}
	return strings.Join(types, " ")
}

// approachTelephonyComponents returns the spoken units of an approach name separately: the
// type-related words (e.g., "I L S", "r-nav", "x-ray") and the spoken runway (e.g., "two two
// left"; empty if the name doesn't include one).
func approachTelephonyComponents(approach string) (types []string, runway string) {
	var rwy []string
	lastRunway := false

	for _, word := range splitSpokenApproachWords(approach) {
		lower := strings.ToLower(word)
		// The runway's side may be spelled out as its own word ("Runway 4
		// Right"); it belongs with the runway, not ahead of it.
		if len(rwy) > 0 && (lower == "left" || lower == "right" || lower == "center") {
			rwy = append(rwy, lower)
			continue
		}
		if lastRunway {
			// Handle runway number and suffix (e.g., "22L")
			for _, ch := range lower {
				switch ch {
				case 'l':
					rwy = append(rwy, "left")
				case 'r':
					rwy = append(rwy, "right")
				case 'c':
					rwy = append(rwy, "center")
				case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
					rwy = append(rwy, sayDigit(int(ch-'0')))
				}
			}
			lastRunway = false
		} else {
			upper := strings.ToUpper(word)
			if lower == "runway" {
				lastRunway = true
			} else if sp, ok := spokenAcronyms[upper]; ok {
				types = append(types, sp)
			} else if sp, ok := spokenLetters[upper]; ok {
				types = append(types, sp)
			} else {
				types = append(types, word)
			}
		}
	}

	return types, strings.Join(rwy, " ")
}

///////////////////////////////////////////////////////////////////////////
// CallsignSnippetFormatter

type CallsignSnippetFormatter struct{}

// CallsignArg provides additional context for formatting callsigns.
type CallsignArg struct {
	Callsign           av.ADSBCallsign
	IsEmergency        bool
	AlwaysFullCallsign bool
}

// GACallsignArg provides context for formatting GA callsigns with type-based addressing.
// When UseTypeForm is true, the callsign is spoken as "aircraft type + trailing 3"
// (e.g., "skyhawk 3 alpha bravo" instead of "november 1 2 3 alpha bravo").
type GACallsignArg struct {
	Callsign     av.ADSBCallsign
	AircraftType string // e.g., "C172"
	UseTypeForm  bool   // If true, use type+trailing3 form
	IsEmergency  bool
}

func (CallsignSnippetFormatter) Written(arg any) (string, error) {
	var callsign string
	var isEmergency bool
	var useTypeForm bool
	var acType string

	switch ca := arg.(type) {
	case CallsignArg:
		callsign = string(ca.Callsign)
		isEmergency = ca.IsEmergency
	case GACallsignArg:
		callsign = string(ca.Callsign)
		isEmergency = ca.IsEmergency
		useTypeForm = ca.UseTypeForm
		acType = ca.AircraftType
	default:
		return "", fmt.Errorf("expected CallsignArg/GACallsignArg arg, got %T", arg)
	}

	var cs string
	icao, fnum := av.SplitCallsign(callsign)
	if isSpelledCallsign(callsign) {
		// For GA callsigns with type form, show abbreviated version
		if useTypeForm && acType != "" {
			acAlias := db.DB.AircraftTypeAliases[acType]
			if acAlias == "" {
				acAlias = acType
			}
			// Get trailing 3
			suffix := fnum
			if len(suffix) > 3 {
				suffix = suffix[len(suffix)-3:]
			}
			cs = acAlias + " " + suffix
		} else {
			cs = callsign
		}
	} else {
		cs = db.DB.Callsigns[icao] + " " + fnum
	}

	if isEmergency {
		cs += " (emergency)"
	}

	return cs, nil
}

func (CallsignSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	var callsign string
	var isEmergency bool
	var alwaysFullCallsign bool
	var useTypeForm bool
	var acType string

	switch ca := arg.(type) {
	case CallsignArg:
		callsign = string(ca.Callsign)
		isEmergency = ca.IsEmergency
		alwaysFullCallsign = ca.AlwaysFullCallsign
	case GACallsignArg:
		callsign = string(ca.Callsign)
		isEmergency = ca.IsEmergency
		useTypeForm = ca.UseTypeForm
		acType = ca.AircraftType
		alwaysFullCallsign = true // GA always says full identifier in type form
	default:
		return "", fmt.Errorf("expected CallsignArg/GACallsignArg arg, got %T", arg)
	}

	icao, fnum := av.SplitCallsign(callsign)

	if isSpelledCallsign(callsign) {
		// For GA callsigns with type form, use aircraft type + trailing 3
		if useTypeForm && acType != "" {
			typeVariants := db.DB.Say.ACTypes[acType]
			if len(typeVariants) > 0 {
				// Filter out variants with numbers to avoid callsign confusion
				var filtered []string
				for _, v := range typeVariants {
					if !strings.ContainsAny(v, "0123456789") {
						filtered = append(filtered, v)
					}
				}
				if len(filtered) > 0 {
					// Pick a random pronunciation variant
					typeSpoken, _ := rand.SampleSeq(r, slices.Values(filtered))
					trailing3 := GetTrailing3Spoken(callsign)
					return typeSpoken + " " + trailing3, nil
				}
			}
		}

		// Otherwise spell out the full registration
		var s []string
		for _, ch := range callsign {
			if ch >= '0' && ch <= '9' {
				s = append(s, sayDigit(int(ch-'0')))
			} else {
				s = append(s, spokenLetters[string(ch)])
			}
		}
		return strings.Join(s, " "), nil
	}

	// peel off any trailing letters
	var suffix strings.Builder
	if suffixIdx := strings.IndexAny(fnum, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"); suffixIdx != -1 {
		for _, ch := range fnum[suffixIdx:] {
			suffix.WriteString(" " + spokenLetters[string(ch)])
		}
		fnum = fnum[:suffixIdx]
	}

	// figure out the telephony
	tel := db.DB.Callsigns[icao]
	if tel2, ok := db.DB.Say.Airlines[tel]; ok { // overrides
		tel = tel2
	}

	// For non-emergency aircraft reading back instructions, sometimes
	// skip the ICAO identifier and just say the flight number.
	// (Disabled: set to 0% to always include the full callsign.)
	if !isEmergency && !alwaysFullCallsign && r.Float32() < 0 {
		tel = ""
	}

	return strings.TrimSpace(tel + " " + sayFlightNumber(fnum) + suffix.String()), nil
}

func sayFlightNumber(id string) string {
	if len(id) == 0 {
		return ""
	}
	if id[0] != '0' && len(id) < 5 {
		// No leading zeros, just do regular group form. Five digits are
		// the last of a military serial number and are said as separate
		// digits per 7110.65 2-4-20 Aircraft Identification and 2-4-17a
		// Numbers Usage.
		n, _ := strconv.Atoi(id)
		return groupForm(n)
	} else {
		// Digits individually
		var s []string
		for _, d := range id {
			s = append(s, sayDigit(int(d-'0')))
		}
		return strings.Join(s, " ")
	}
}
