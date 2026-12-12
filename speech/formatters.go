// speech/formatters.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// AltSnippetFormatter

// AltSnippetFormatter formats altitudes, which may be given as ints or float32s.
// An aircraft below sea level, as at a few airports, reports zero.
type AltSnippetFormatter struct{}

func altitudeArg(arg any) (int, error) {
	alt, err := intArg(arg)
	return max(alt, 0), err
}

func (a *AltSnippetFormatter) Written(arg any) (string, error) {
	alt, err := altitudeArg(arg)
	if err != nil {
		return "", err
	}
	return av.FormatAltitude(float32(alt)), nil
}

func (a *AltSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	alt, err := altitudeArg(arg)
	if err != nil {
		return "", err
	}
	return sayAltitude(alt, r), nil
}

///////////////////////////////////////////////////////////////////////////
// ApproachSnippetFormatter

type ApproachSnippetFormatter struct{}

func (ApproachSnippetFormatter) Written(arg any) (string, error) {
	return stringArg(arg)
}

func (ApproachSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	appr, err := stringArg(arg)
	if err != nil {
		return "", err
	}

	// Split on commas first, process each part, then rejoin with commas.
	// This handles approach names like "ILS Runway 15R, then visual approach..."
	var spokenParts []string
	for part := range strings.SplitSeq(appr, ",") {
		sp, err := spokenApproachPart(r, strings.TrimSpace(part))
		if err != nil {
			return "", err
		}
		spokenParts = append(spokenParts, sp)
	}
	return strings.Join(spokenParts, ", "), nil
}

var parenthesized = regexp.MustCompile(`\([^)]*\)`)

// splitSpokenApproachWords returns the words of an approach name that are said
// aloud. The items in parentheses are not said (7110.65 4-8-1, Note 9), and
// a hyphen or a slash separates words, so that the suffix letter of "VOR-A"
// is said as a letter.
func splitSpokenApproachWords(name string) []string {
	return strings.FieldsFunc(parenthesized.ReplaceAllString(name, " "), func(r rune) bool {
		return unicode.IsSpace(r) || r == '-' || r == '/'
	})
}

// ReadRunway reads an identifier from the words after "runway" in an
// approach name. The suffix can be attached, separate, or spelled out.
func ReadRunway(words []string) (av.RunwayID, int) {
	if len(words) == 0 {
		return "", 0
	}
	id, ok := av.ParseRunwayID(strings.ToUpper(words[0]))
	if !ok {
		return "", 0
	}
	digits, suffix := id.Split()
	if digits != "" && suffix == "" && len(words) > 1 {
		for letter, word := range av.RunwaySuffixes {
			if strings.EqualFold(words[1], letter) || strings.EqualFold(words[1], word) {
				return av.RunwayID(digits + letter), 2
			}
		}
	}
	return id, 1
}

func spokenApproachPart(r *rand.Rand, appr string) (string, error) {
	var result []string
	lastRunway := false
	words := splitSpokenApproachWords(appr)
	for i := 0; i < len(words); i++ {
		word := words[i]
		if lastRunway {
			id, n := ReadRunway(words[i:])
			if n == 0 {
				return "", fmt.Errorf("unknown runway %q", word)
			}
			result = append(result, SpokenRunway(string(id)))
			i += n - 1
			lastRunway = false
		} else {
			if strings.ToLower(word) == "runway" {
				lastRunway = true
				if r.Bool() {
					result = append(result, "runway")
				}
			} else if sp, ok := spokenAcronyms[strings.ToUpper(word)]; ok {
				result = append(result, sp)
			} else if sp, ok := spokenLetters[strings.ToUpper(word)]; ok {
				result = append(result, sp)
			} else {
				result = append(result, word)
			}
		}
	}

	return strings.Join(result, " "), nil
}

///////////////////////////////////////////////////////////////////////////
// AirportSnippetFormatter

type AirportSnippetFormatter struct{}

// airportArg converts an airport argument to the id the aviation database
// keys airports by; FAA local identifiers are looked up.
func airportArg(arg any) (av.ICAOAirportCode, error) {
	switch v := arg.(type) {
	case av.ICAOAirportCode:
		return v, nil
	case av.FAAAirportCode:
		if icao, ok := db.FAAAirportToICAO(v); ok {
			return icao, nil
		}
		return av.ICAOAirportCode(v), nil
	default:
		return "", fmt.Errorf("expected ICAOAirportCode/FAAAirportCode arg, got %T", arg)
	}
}

func (AirportSnippetFormatter) Written(arg any) (string, error) {
	icao, err := airportArg(arg)
	if err != nil {
		return "", err
	}
	return string(icao), nil
}

var trailingParenRe = regexp.MustCompile(`^(.*) \([^)]+\)$`)

func (AirportSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	icao, err := airportArg(arg)
	if err != nil {
		return "", err
	}
	if opts, ok := db.DB.Say.Airports[string(icao)]; ok && len(opts) > 0 {
		ap, _ := rand.SampleSeq(r, slices.Values(opts))
		return ap, nil
	} else if ap, ok := db.DB.Airports[icao]; ok && ap.Name != "" {
		name := ap.Name

		// If it's multiple things separated by a slash, pick one at random.
		f := strings.Split(name, "/")
		name = strings.TrimSpace(f[r.Intn(len(f))])

		// Strip any trailing parenthetical.
		if sm := trailingParenRe.FindStringSubmatch(name); sm != nil {
			name = sm[1]
		}

		return sayableAirportName(name), nil
	} else {
		return string(icao), nil
	}
}

///////////////////////////////////////////////////////////////////////////
// ReportingPointSnippetFormatter

// ReportingPointSnippetFormatter formats the name of a charted visual
// approach's reporting point, which is written and spoken as given.
type ReportingPointSnippetFormatter struct{}

func (ReportingPointSnippetFormatter) Written(arg any) (string, error) {
	return stringArg(arg)
}

func (ReportingPointSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	return stringArg(arg)
}

///////////////////////////////////////////////////////////////////////////
// AirwaySnippetFormatter

// AirwaySnippetFormatter formats an airway identifier such as V1 or J80.
// Following 7110.65 4-4-1, Victor and Tango airways are spoken with the
// NATO word for their letter while J and Q routes are spoken with the
// letter itself, all with the number in group form.
type AirwaySnippetFormatter struct{}

func (AirwaySnippetFormatter) Written(arg any) (string, error) {
	return stringArg(arg)
}

var spokenAirwayLetters = map[string]string{"J": "jay", "Q": "cue"}

func (AirwaySnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	id, err := stringArg(arg)
	if err != nil {
		return "", err
	}

	var words []string
	for id != "" {
		if id[0] >= '0' && id[0] <= '9' {
			n := 0
			for id != "" && id[0] >= '0' && id[0] <= '9' {
				n, id = 10*n+int(id[0]-'0'), id[1:]
			}
			words = append(words, groupForm(n))
		} else {
			ch := strings.ToUpper(id[:1])
			if say, ok := spokenAirwayLetters[ch]; ok {
				words = append(words, say)
			} else {
				words = append(words, spokenLetters[ch])
			}
			id = id[1:]
		}
	}
	return strings.Join(words, " "), nil
}

///////////////////////////////////////////////////////////////////////////
// RunwaySnippetFormatter

type RunwaySnippetFormatter struct{}

func (RunwaySnippetFormatter) Written(arg any) (string, error) {
	return stringArg(arg)
}

func (RunwaySnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	rwy, err := stringArg(arg)
	if err != nil {
		return "", err
	}
	return SpokenRunway(rwy), nil
}

// SpokenRunway returns the radio pronunciation of a physical runway identifier.
func SpokenRunway(rwy string) string {
	id, ok := av.ParseRunwayID(strings.ToUpper(rwy))
	if !ok {
		return ""
	}
	digits, suffix := id.Split()
	if digits == "" {
		if dir, err := math.ParseCardinalOrdinalDirection(suffix); err == nil {
			return strings.ToLower(math.Compass(dir.Heading()))
		}
		return strings.ToLower(suffix)
	}
	var words []string
	for _, ch := range digits {
		words = append(words, sayDigit(int(ch-'0')))
	}
	if word, ok := av.RunwaySuffixes[suffix]; ok {
		words = append(words, word)
	} else if suffix != "" {
		words = append(words, sayDigit(int(suffix[0]-'0')))
	}
	return strings.Join(words, " ")
}

///////////////////////////////////////////////////////////////////////////
// ControllerSnippetFormatter

// ControllerSnippetFormatter formats a controller's radio name, rewriting the
// position in it from From to To. A controller named "approach" is called
// "departure" when a departure is sent to it and vice versa.
type ControllerSnippetFormatter struct {
	From, To string
}

func controllerArg(arg any) (*av.Controller, error) {
	ctrl, ok := arg.(*av.Controller)
	if !ok {
		return nil, fmt.Errorf("expected *Controller arg, got %T", arg)
	}
	if ctrl == nil {
		return nil, errors.New("nil *Controller arg")
	}
	return ctrl, nil
}

func shortenController(n string) string {
	n = strings.ToLower(n)
	for _, pos := range []string{"tower", "departure", "approach", "center"} {
		if strings.Contains(n, pos) {
			return pos
		}
	}
	return n
}

func (c ControllerSnippetFormatter) Written(arg any) (string, error) {
	ctrl, err := controllerArg(arg)
	if err != nil {
		return "", err
	}
	n := strings.ReplaceAll(ctrl.RadioName, c.From, c.To)
	return strings.ReplaceAll(n, strings.ToLower(c.From), strings.ToLower(c.To)), nil
}

func (c ControllerSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	n, err := c.Written(arg)
	if err != nil {
		return "", err
	}
	if r.Bool() {
		return shortenController(n), nil
	}
	return n, nil
}

///////////////////////////////////////////////////////////////////////////
// MachSnippetFormatter formats mach numbers (e.g., 0.75 → "mach .75" written, "mach point seven five" spoken)

type MachSnippetFormatter struct{}

func (MachSnippetFormatter) Written(arg any) (string, error) {
	mach, err := machIntArg(arg)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("mach .%d", mach), nil
}

func (MachSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	mach, err := machIntArg(arg)
	if err != nil {
		return "", err
	}
	return "mach point " + sayDigits(mach, 2), nil
}

// machIntArg converts a mach argument to an integer (e.g., 0.75 → 75).
// int values are used directly; float values are multiplied by 100.
func machIntArg(arg any) (int, error) {
	switch v := arg.(type) {
	case int:
		return v, nil
	case float32:
		return int(v*100 + 0.5), nil
	default:
		return 0, fmt.Errorf("expected int/float32 arg, got %T", arg)
	}
}

///////////////////////////////////////////////////////////////////////////
// SpeedSnippetFormatter

type SpeedSnippetFormatter struct{}

func (SpeedSnippetFormatter) Written(arg any) (string, error) {
	spd, err := intArg(arg)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d knots", spd), nil
}

func (SpeedSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	spd, err := intArg(arg)
	if err != nil {
		return "", err
	}

	knots := util.Select(r.Bool(), " knots", "")
	if r.Bool() {
		return sayDigits(spd, 0) + knots, nil
	}
	return groupForm(spd) + knots, nil
}

///////////////////////////////////////////////////////////////////////////
// AirspeedSnippetFormatter

// AirspeedSnippetFormatter formats an av.Airspeed as knots or as a Mach
// number, according to its units.
type AirspeedSnippetFormatter struct{}

func airspeedFormatter(arg any) (SnippetFormatter, float32, error) {
	a, ok := arg.(av.Airspeed)
	if !ok {
		return nil, 0, fmt.Errorf("expected av.Airspeed arg, got %T", arg)
	}
	if a.IsMach {
		return MachSnippetFormatter{}, a.Value, nil
	}
	return SpeedSnippetFormatter{}, a.Value, nil
}

func (AirspeedSnippetFormatter) Written(arg any) (string, error) {
	f, v, err := airspeedFormatter(arg)
	if err != nil {
		return "", err
	}
	return f.Written(v)
}

func (AirspeedSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	f, v, err := airspeedFormatter(arg)
	if err != nil {
		return "", err
	}
	return f.Spoken(r, v)
}

///////////////////////////////////////////////////////////////////////////
// FixSnippetFormatter

type FixSnippetFormatter struct{}

func (FixSnippetFormatter) Written(arg any) (string, error) {
	fix, err := stringArg(arg)
	if err != nil {
		return "", err
	}

	if strings.HasPrefix(fix, "_") {
		if namedFix, dist, dir, ok := av.ParseSyntheticCrossingFix(fix); ok {
			return fmt.Sprintf("%d miles %s of %s", dist, math.Compass(dir.Heading()), namedFix), nil
		}
		if _, dist, ok := av.ParseSyntheticDMEFix(fix); ok {
			return fmt.Sprintf("%d DME", dist), nil
		}
	}

	// Cut off any trailing bits like COLIN.JT
	fix, _, _ = strings.Cut(fix, ".")

	if aid, ok := db.DB.Navaids[fix]; ok {
		return util.StopShouting(aid.Name), nil
	} else if ap, ok := db.DB.Airports[av.ICAOAirportCode(fix)]; ok {
		return ap.Name, nil
	}
	return fix, nil
}

func (f FixSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	fix, err := stringArg(arg)
	if err != nil {
		return "", err
	}
	return GetFixTelephony(fix), nil
}

///////////////////////////////////////////////////////////////////////////
// HeadingSnippetFormatter

type HeadingSnippetFormatter struct{}

func headingArg(arg any) (int, error) {
	switch v := arg.(type) {
	case int:
		return v, nil
	case float32:
		return int(v), nil
	case math.MagneticHeading:
		return int(v), nil
	default:
		return 0, fmt.Errorf("expected int/float32/MagneticHeading arg, got %T", arg)
	}
}

func (HeadingSnippetFormatter) Written(arg any) (string, error) {
	hdg, err := headingArg(arg)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%03d", hdg), nil
}

func (HeadingSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	hdg, err := headingArg(arg)
	if err != nil {
		return "", err
	}

	if r.Bool() || hdg < 100 {
		return sayDigits(hdg, 3), nil
	}
	return groupForm(hdg), nil
}

///////////////////////////////////////////////////////////////////////////
// BasicNumberSnippetFormatter

type BasicNumberSnippetFormatter struct{}

func (BasicNumberSnippetFormatter) Written(arg any) (string, error) {
	n, err := intArg(arg)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(n), nil
}

func (BasicNumberSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	n, err := intArg(arg)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(n), nil
}

///////////////////////////////////////////////////////////////////////////
// LetterSnippetFormatter

type LetterSnippetFormatter struct{}

// letterArg returns a single-character A-Z argument.
func letterArg(arg any) (string, error) {
	s, err := stringArg(arg)
	if err != nil {
		return "", err
	}
	if len(s) != 1 || s[0] < 'A' || s[0] > 'Z' {
		return "", fmt.Errorf("expected a single A-Z character, got %q", s)
	}
	return s, nil
}

func (LetterSnippetFormatter) Written(arg any) (string, error) {
	return letterArg(arg)
}

// SpellingAlphabet is the radiotelephony spelling alphabet, from alpha to
// zulu.
var SpellingAlphabet = [26]string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel", "india",
	"juliett", "kilo", "lima", "mike", "november", "oscar", "papa", "quebec", "romeo", "sierra", "tango",
	"uniform", "victor", "whiskey", "xray", "yankee", "zulu"}

var spokenLetters = map[string]string{
	"A": "alpha", "B": "brahvo", "C": "charlie", "D": "delta",
	"E": "echo", "F": "foxtrot", "G": "golf", "H": "hotel", "I": "India",
	"J": "Juliet", "K": "Kilo", "L": "Lima", "M": "mike", "N": "November",
	"O": "Oscar", "P": "Pahpah", "Q": "Kebeck", "R": "Romeo", "S": "Sierra",
	"T": "tango", "U": "uniform", "V": "victor", "W": "whiskey", "X": "x-ray",
	"Y": "yankee", "Z": "zulu",
}

func (LetterSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	ch, err := letterArg(arg)
	if err != nil {
		return "", err
	}
	return spokenLetters[ch], nil
}

///////////////////////////////////////////////////////////////////////////
// SIDSnippetFormatter

type SIDSnippetFormatter struct{}

func (s SIDSnippetFormatter) Written(arg any) (string, error) {
	return stringArg(arg)
}

func (SIDSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	name, err := stringArg(arg)
	if err != nil {
		return "", err
	}
	sid, num := trimNumber(name)
	if say, ok := db.DB.Say.SIDs[sid]; ok {
		return say + " " + sayDigit(num), nil
	}
	return sid + " " + sayDigit(num), nil
}

func trimNumber(s string) (string, int) {
	if n := len(s); n > 1 && (s[n-1] >= '0' && s[n-1] <= '9') {
		return s[:n-1], int(s[n-1] - '0')
	}
	return s, 0
}

///////////////////////////////////////////////////////////////////////////
// STARSnippetFormatter

type STARSnippetFormatter struct{}

func (s STARSnippetFormatter) Written(arg any) (string, error) {
	return stringArg(arg)
}

func (STARSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	name, err := stringArg(arg)
	if err != nil {
		return "", err
	}
	star, num := trimNumber(name)
	if say, ok := db.DB.Say.STARs[star]; ok {
		return say + " " + sayDigit(num), nil
	}
	return star + " " + sayDigit(num), nil
}

///////////////////////////////////////////////////////////////////////////
// FrequencySnippetFormatter

type FrequencySnippetFormatter struct{}

func frequencyArg(arg any) (av.Frequency, error) {
	if f, ok := arg.(av.Frequency); ok {
		return f, nil
	}
	return 0, fmt.Errorf("expected Frequency arg, got %T", arg)
}

func (FrequencySnippetFormatter) Written(arg any) (string, error) {
	f, err := frequencyArg(arg)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%03d.%02d", f/1000, (f%1000)/10), nil
}

func (FrequencySnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	freq, err := frequencyArg(arg)
	if err != nil {
		return "", err
	}
	f := int(freq)
	whole := (f / 1000) % 100
	frac := (f % 1000) / 10 // Two digits after decimal

	switch r.Intn(4) {
	case 0:
		// Two digit pairs: "twenty-three forty-five" or "twenty-eight twenty"
		return fmt.Sprintf("%d %s", whole, sayFrequencyPair(frac)), nil
	case 1:
		// With "one" prefix: "one twenty-three point forty-five" or "one twenty-eight point two"
		return fmt.Sprintf("one %d point %s", whole, sayFrequencyPoint(frac)), nil
	case 2:
		// Without "one": "twenty-three point forty-five" or "twenty-eight point two"
		return fmt.Sprintf("%d point %s", whole, sayFrequencyPoint(frac)), nil
	default:
		// Digit by digit: "one two three point four five"
		return sayDigits(f/1000, 3) + " point " + sayFrequencyDigits(frac), nil
	}
}

// The following return the spoken form of the two digits after a frequency's
// decimal point, given frac in [0,99]; each of the forms used above says them
// differently. Note that all of them must handle frac < 10, where the leading
// zero is significant: 127.05 is "point zero five", not "point five".

// sayFrequencyPair returns the digits as the second half of a digit pair:
// "twenty-three forty-five", "twenty-three zero five".
func sayFrequencyPair(frac int) string {
	if frac == 0 {
		return "zero"
	} else if frac < 10 {
		return "zero " + sayDigit(frac)
	}
	return strconv.Itoa(frac)
}

// sayFrequencyPoint returns the digits as a number following "point", where a
// lone trailing zero is dropped: "point forty-five", "point niner".
func sayFrequencyPoint(frac int) string {
	if frac >= 10 && frac%10 == 0 {
		return strconv.Itoa(frac / 10)
	}
	return sayFrequencyPair(frac)
}

// sayFrequencyDigits returns the digits individually, as in the digit by digit
// form: "point four five", "point zero five", "point niner".
func sayFrequencyDigits(frac int) string {
	if frac%10 == 0 {
		return sayDigit(frac / 10)
	}
	return sayDigits(frac, 2)
}

///////////////////////////////////////////////////////////////////////////
// GroupFormSnippetFormatter

type GroupFormSnippetFormatter struct{}

func (GroupFormSnippetFormatter) Written(arg any) (string, error) {
	n, err := intArg(arg)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(n), nil
}

func (GroupFormSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	n, err := intArg(arg)
	if err != nil {
		return "", err
	}
	return groupForm(n), nil
}

///////////////////////////////////////////////////////////////////////////
// BeaconCodeSnippetFormatter

type BeaconCodeSnippetFormatter struct{}

func squawkArg(arg any) (av.Squawk, error) {
	if sq, ok := arg.(av.Squawk); ok {
		return sq, nil
	}
	return 0, fmt.Errorf("expected Squawk arg, got %T", arg)
}

func (BeaconCodeSnippetFormatter) Written(arg any) (string, error) {
	sq, err := squawkArg(arg)
	if err != nil {
		return "", err
	}
	return sq.String(), nil
}

func (BeaconCodeSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	sq, err := squawkArg(arg)
	if err != nil {
		return "", err
	}
	s := sq.String()
	if r.Bool() {
		return s[:2] + " " + s[2:], nil
	}
	return sayDigit(int(s[0]-'0')) + " " + sayDigit(int(s[1]-'0')) + " " +
		sayDigit(int(s[2]-'0')) + " " + sayDigit(int(s[3]-'0')), nil
}

///////////////////////////////////////////////////////////////////////////
// AircraftTypeSnippetFormatter

// AircraftTypeSnippetFormatter gives the name of an aircraft type, after "a"
// or "an" if Article is set.
type AircraftTypeSnippetFormatter struct {
	Article bool
}

func (a AircraftTypeSnippetFormatter) Written(arg any) (string, error) {
	ac, err := stringArg(arg)
	if err != nil {
		return "", err
	}
	return a.withArticle(db.DB.AircraftTypeAliases[ac] + " (" + ac + ")"), nil
}

func (a AircraftTypeSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	ac, err := stringArg(arg)
	if err != nil {
		return "", err
	}
	if say, ok := db.DB.Say.ACTypes[ac]; ok && len(say) > 0 {
		s, _ := rand.SampleSeq(r, slices.Values(say))
		return a.withArticle(s), nil
	}
	return a.withArticle(db.DB.AircraftTypeAliases[ac]), nil
}

func (a AircraftTypeSnippetFormatter) withArticle(name string) string {
	if !a.Article {
		return name
	}
	return indefiniteArticle(name) + " " + name
}

// indefiniteArticle returns the article that goes before the name, "a" or
// "an". A name that starts with letters that are said one by one, like "R-V
// ten", takes the article of its first letter's name.
func indefiniteArticle(name string) string {
	word := name
	if i := strings.IndexFunc(name, func(ch rune) bool { return !unicode.IsLetter(ch) }); i >= 0 {
		word = name[:i]
	}
	vowels := "AEIOaeio"
	if strings.ToUpper(word) == word {
		vowels = "AEFHILMNORSX"
	}
	if word != "" && strings.Contains(vowels, word[:1]) {
		return "an"
	}
	return "a"
}

///////////////////////////////////////////////////////////////////////////
// AltRestrictionSnippetFormatter

type AltRestrictionSnippetFormatter struct{}

func altRestrictionArg(arg any) (av.AltitudeRestriction, error) {
	switch v := arg.(type) {
	case av.AltitudeRestriction:
		return v, nil
	case *av.AltitudeRestriction:
		return *v, nil
	default:
		return av.AltitudeRestriction{}, fmt.Errorf("expected [*]AltitudeRestriction arg, got %T", arg)
	}
}

func (AltRestrictionSnippetFormatter) Written(arg any) (string, error) {
	ar, err := altRestrictionArg(arg)
	if err != nil {
		return "", err
	}

	if ar.Range[0] != 0 {
		if ar.Range[1] == ar.Range[0] {
			return "at " + av.FormatAltitude(ar.Range[0]), nil
		} else if ar.Range[1] != av.MaxAltitude {
			return "between " + av.FormatAltitude(ar.Range[0]) + " and " + av.FormatAltitude(ar.Range[1]), nil
		}
		return "at or above " + av.FormatAltitude(ar.Range[0]), nil
	} else if ar.Range[1] != 0 && ar.Range[1] != av.MaxAltitude {
		return "at or below " + av.FormatAltitude(ar.Range[1]), nil
	}
	return "", nil
}

func (AltRestrictionSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	ar, err := altRestrictionArg(arg)
	if err != nil {
		return "", err
	}

	if ar.Range[0] != 0 {
		if ar.Range[1] == ar.Range[0] {
			return "at " + sayAltitude(int(ar.Range[0]), r), nil
		} else if ar.Range[1] != av.MaxAltitude {
			return "between " + sayAltitude(int(ar.Range[0]), r) + " and " + sayAltitude(int(ar.Range[1]), r), nil
		}
		return "at or above " + sayAltitude(int(ar.Range[0]), r), nil
	} else if ar.Range[1] != 0 && ar.Range[1] != av.MaxAltitude {
		return "at or below " + sayAltitude(int(ar.Range[1]), r), nil
	}
	return "", nil
}

///////////////////////////////////////////////////////////////////////////
// ZuluTimeSnippetFormatter

// ZuluTimeSnippetFormatter formats a time.Time as the hours and minutes of
// its UTC time, which controllers and pilots say digit by digit: "one four
// three five".
type ZuluTimeSnippetFormatter struct{}

func zuluArg(arg any) (int, error) {
	t, ok := arg.(time.Time)
	if !ok {
		return 0, fmt.Errorf("expected time.Time arg, got %T", arg)
	}
	t = t.UTC()
	return 100*t.Hour() + t.Minute(), nil
}

func (ZuluTimeSnippetFormatter) Written(arg any) (string, error) {
	hhmm, err := zuluArg(arg)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%04dZ", hhmm), nil
}

func (ZuluTimeSnippetFormatter) Spoken(r *rand.Rand, arg any) (string, error) {
	hhmm, err := zuluArg(arg)
	if err != nil {
		return "", err
	}
	return sayDigits(hhmm, 4), nil
}
