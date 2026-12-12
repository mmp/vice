// speech/radio.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	av "github.com/mmp/vice/aviation"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"

	"github.com/vmihailenco/msgpack/v5"
)

type RadioTransmissionType int

const (
	RadioTransmissionUnknown    = iota
	RadioTransmissionContact    // Messages initiated by the pilot
	RadioTransmissionReadback   // Reading back an instruction
	RadioTransmissionUnexpected // Something urgent or unusual
	RadioTransmissionMixUp      // Pilot confused about who was being addressed
	RadioTransmissionNoId       // No callsign included (e.g. to say "blocked")
)

func (r RadioTransmissionType) String() string {
	switch r {
	case RadioTransmissionContact:
		return "contact"
	case RadioTransmissionReadback:
		return "readback"
	case RadioTransmissionUnexpected:
		return "urgent"
	case RadioTransmissionMixUp:
		return "mixup"
	case RadioTransmissionNoId:
		return "noid"
	default:
		return "(unhandled type)"
	}
}

///////////////////////////////////////////////////////////////////////////
// RadioTransmission

// RadioTransmission holds components that together represent a single
// radio transmission by a pilot; they may be built up from multiple
// instructions provided in a single controller command.
type RadioTransmission struct {
	Strings []PhraseFormatString
	Args    [][]any // each slice contains values passed to the corresponding PhraseFormatString
	Type    RadioTransmissionType
}

// A RadioTransmission is built when the pilot decides what to say but rendered
// when they say it, so a queued one has to survive being saved to the user's
// config and read back. Args is []any, and a plain JSON round trip loses the
// types the SnippetFormatters require: every number returns as a float64 and
// every named string type as a string. taggedArg carries the type along.
type taggedArg struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// serializedTransmission is the on-disk form of a RadioTransmission.
type serializedTransmission struct {
	Strings []PhraseFormatString
	Args    [][]taggedArg
	Type    RadioTransmissionType
}

func decodeArg[T any](b json.RawMessage) (any, error) {
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// phraseArgTypes gives a decoder for each type a phrase argument may have,
// keyed as %T prints it. A type the SnippetFormatters accept but that isn't
// here can't be saved, so MarshalJSON reports it rather than writing something
// that won't read back.
var phraseArgTypes = map[string]func(json.RawMessage) (any, error){
	"int":                           decodeArg[int],
	"float32":                       decodeArg[float32],
	"string":                        decodeArg[string],
	"aviation.ICAOAirportCode":      decodeArg[av.ICAOAirportCode],
	"aviation.FAAAirportCode":       decodeArg[av.FAAAirportCode],
	"aviation.Squawk":               decodeArg[av.Squawk],
	"aviation.Frequency":            decodeArg[av.Frequency],
	"speech.CallsignArg":            decodeArg[CallsignArg],
	"speech.GACallsignArg":          decodeArg[GACallsignArg],
	"aviation.AltitudeRestriction":  decodeArg[av.AltitudeRestriction],
	"*aviation.AltitudeRestriction": decodeArg[*av.AltitudeRestriction],
	"*aviation.Controller":          decodeArg[*av.Controller],
	"math.MagneticHeading":          decodeArg[math.MagneticHeading],
}

func (rt RadioTransmission) MarshalJSON() ([]byte, error) {
	args := make([][]taggedArg, len(rt.Args))
	for i, snippet := range rt.Args {
		args[i] = make([]taggedArg, len(snippet))
		for j, arg := range snippet {
			ty := fmt.Sprintf("%T", arg)
			if _, ok := phraseArgTypes[ty]; !ok {
				return nil, fmt.Errorf("%s: phrase argument type can't be saved", ty)
			}
			v, err := json.Marshal(arg)
			if err != nil {
				return nil, err
			}
			args[i][j] = taggedArg{Type: ty, Value: v}
		}
	}

	return json.Marshal(serializedTransmission{Strings: rt.Strings, Args: args, Type: rt.Type})
}

func (rt *RadioTransmission) UnmarshalJSON(b []byte) error {
	var st serializedTransmission
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}

	rt.Strings, rt.Type = st.Strings, st.Type
	rt.Args = make([][]any, len(st.Args))
	for i, snippet := range st.Args {
		rt.Args[i] = make([]any, len(snippet))
		for j, ta := range snippet {
			decode, ok := phraseArgTypes[ta.Type]
			if !ok {
				return fmt.Errorf("%s: unknown phrase argument type", ta.Type)
			}
			arg, err := decode(ta.Value)
			if err != nil {
				return fmt.Errorf("%s: %w", ta.Type, err)
			}
			rt.Args[i][j] = arg
		}
	}
	return nil
}

// A queued RadioTransmission also travels as msgpack, when a sim is sent to
// a server or saved as the snapshot a session log starts with. msgpack loses
// the argument types just as plain JSON does, so its form is the JSON one.
func (rt RadioTransmission) MarshalMsgpack() ([]byte, error) {
	b, err := rt.MarshalJSON()
	if err != nil {
		return nil, err
	}
	return msgpack.Marshal(b)
}

func (rt *RadioTransmission) UnmarshalMsgpack(b []byte) error {
	var j []byte
	if err := msgpack.Unmarshal(b, &j); err != nil {
		return err
	}
	return rt.UnmarshalJSON(j)
}

// MakeContactTransmission is a helper function to make a pilot
// transmission for initial contact from a single formatting string and set
// of arguments.
func MakeContactTransmission(s string, args ...any) *RadioTransmission {
	rt := &RadioTransmission{Type: RadioTransmissionContact}
	rt.Add(s, args...)
	return rt
}

// MakeReadbackTransmission is a helper function to make a pilot
// transmission of a readback from a single formatting string and set of
// arguments.
func MakeReadbackTransmission(s string, args ...any) *RadioTransmission {
	rt := &RadioTransmission{Type: RadioTransmissionReadback}
	rt.Add(s, args...)
	return rt
}

// Merge takes a separately-constructed RadioTransmission and merges its
// contents with the current one.
func (rt *RadioTransmission) Merge(r *RadioTransmission) {
	rt.Strings = append(rt.Strings, r.Strings...)
	rt.Args = append(rt.Args, r.Args...)
	if r.Type == RadioTransmissionUnexpected {
		rt.Type = RadioTransmissionUnexpected
	}
}

// Rendering is a radio transmission as it is displayed and as it is spoken,
// with the same choice among its alternative phrasings.
type Rendering struct {
	Written string
	Spoken  string // with phonetic substitutions made (e.g. "9" -> "niner")
}

// Render picks one of the alternative phrasings for each of the
// transmission's snippets and renders it both for display and for speech.
// An argument that isn't one of the types its directive handles is an error;
// since that leaves the transmission saying something other than what was
// intended, the pilot says nothing at all rather than transmitting a mangled
// instruction. The error names the phrase that couldn't be formatted so that
// the caller can report which transmission was lost.
func (rt RadioTransmission) Render(r *rand.Rand) (Rendering, error) {
	if len(rt.Strings) != len(rt.Args) {
		return Rendering{}, fmt.Errorf("mismatching len(Strings) %d and len(Args) %d", len(rt.Strings), len(rt.Args))
	}

	var written, spoken []string
	for i, s := range rt.Strings {
		w, sp, err := s.render(r, rt.Args[i])
		if err != nil {
			return Rendering{}, fmt.Errorf("%q: %w", s, err)
		}
		if w = tidySnippet(w); w != "" {
			written = append(written, w)
		}
		if sp = tidySnippet(sp); sp != "" {
			spoken = append(spoken, sp)
		}
	}

	rd := Rendering{Written: strings.Join(written, ", ")}
	if len(spoken) > 0 {
		rd.Spoken = strings.Join(spoken, ", ") + "."
	}
	return rd, nil
}

// tidySnippet collapses the extra spaces an empty alternative leaves behind
// in a rendered snippet and drops any punctuation it ends with, which the
// join supplies.
func tidySnippet(s string) string {
	return strings.TrimRight(strings.Join(strings.Fields(s), " "), ",.")
}

// Add is a convenience function to add a transmission snippet to the RadioTransmission.
// It's more or less equivalent to calling Merge(MakeRadioTransmission(...)).
func (rt *RadioTransmission) Add(s string, args ...any) {
	rt.Strings = append(rt.Strings, PhraseFormatString(s))
	rt.Args = append(rt.Args, args)
}

/////////////////////////////////////////////////////////////////////////////////////
// SnippetFormatter

// SnippetFormatter defines an interface for formatting short
// text snippets corresponding to various aviation-related concepts into
// both speech and text. Each is takes a single value specifying the value
// of the corresponding thing (altitude, speed, etc.)
type SnippetFormatter interface {
	// Written and Spoken return an error if the argument isn't one of the
	// types the formatter handles; RadioTransmission's Written and Spoken
	// log it and render nothing.
	Written(arg any) (string, error)
	Spoken(r *rand.Rand, arg any) (string, error)
}

var (
	// phraseFormats stores associates all of the formatting strings with
	// SnippetFormatter implementations. The map keys specify
	// the associated formatting strings.
	phraseFormats map[string]SnippetFormatter = map[string]SnippetFormatter{
		"actrl":    &ControllerSnippetFormatter{From: "Departure", To: "Approach"},
		"actype":   &AircraftTypeSnippetFormatter{},
		"anactype": &AircraftTypeSnippetFormatter{Article: true},
		"airport":  &AirportSnippetFormatter{},
		"airway":   &AirwaySnippetFormatter{},
		"airspeed": &AirspeedSnippetFormatter{},
		"alt":      &AltSnippetFormatter{},
		"altrest":  &AltRestrictionSnippetFormatter{},
		"appr":     &ApproachSnippetFormatter{},
		"beacon":   &BeaconCodeSnippetFormatter{},
		"callsign": &CallsignSnippetFormatter{},
		"ch":       &LetterSnippetFormatter{},
		"dctrl":    &ControllerSnippetFormatter{From: "Approach", To: "Departure"},
		"fix":      &FixSnippetFormatter{},
		"freq":     &FrequencySnippetFormatter{},
		"gf":       &GroupFormSnippetFormatter{},
		"hdg":      &HeadingSnippetFormatter{},
		"num":      &BasicNumberSnippetFormatter{},
		"rp":       &ReportingPointSnippetFormatter{},
		"rwy":      &RunwaySnippetFormatter{},
		"sid":      &SIDSnippetFormatter{},
		"mach":     &MachSnippetFormatter{},
		"spd":      &SpeedSnippetFormatter{},
		"star":     &STARSnippetFormatter{},
		"zulu":     &ZuluTimeSnippetFormatter{},
	}
)

///////////////////////////////////////////////////////////////////////////
// PhraseFormatString

// PhraseFormatString is a string that potentially includes
type PhraseFormatString string

// NOTE: allow extra args for variants. But need 1:1 for ordering...

// render picks one of the phrase's alternations and fills in its directives
// for display and for speech.
func (s PhraseFormatString) render(r *rand.Rand, args []any) (written, spoken string, err error) {
	var resolveErr error
	phrase := s.resolveOptions(r, func(e error) {
		if resolveErr == nil {
			resolveErr = e
		}
	})
	if resolveErr != nil {
		return "", "", resolveErr
	}

	if written, err = phrase.format(args, func(f SnippetFormatter, arg any) (string, error) {
		return f.Written(arg)
	}); err != nil {
		return "", "", err
	}
	spoken, err = phrase.respell().format(args, func(f SnippetFormatter, arg any) (string, error) {
		return f.Spoken(r, arg)
	})
	return written, spoken, err
}

// spokenAcronyms gives how to say the acronyms in transmissions. The speech
// synthesizer says a word in capitals as letters in some places and as a
// word in others, so each acronym is respelled for the way pilots say it.
// The synthesizer always says spaced capitals as letters, except that it
// reads a final "A" as the article, so "LDA" ends with "eigh".
var spokenAcronyms = map[string]string{
	"DME": "D M E",
	"FMS": "F M S",
	"GLS": "G L S",
	"GPS": "G P S",
	"IFR": "I F R",
	"ILS": "I L S",
	"IMC": "I M C",
	"LDA": "L D eigh",
	"NDB": "N D B",
	"RNP": "R N P",
	"VFR": "V F R",
	"VMC": "V M C",
	"VOR": "V O R",

	"HI":    "high",
	"LOC":   "localizer",
	"RNAV":  "r-nav",
	"SID":   "sid",
	"STAR":  "star",
	"TACAN": "tacan",
}

var capitalWord = regexp.MustCompile(`\b[A-Z]+\b`)

// respell returns the phrase with the acronyms in its literal text replaced
// by their spoken forms.
func (s PhraseFormatString) respell() PhraseFormatString {
	return PhraseFormatString(capitalWord.ReplaceAllStringFunc(string(s), func(w string) string {
		if sp, ok := spokenAcronyms[w]; ok {
			return sp
		}
		return w
	}))
}

// format fills in the directives of a phrase whose alternations have been
// resolved using snippet, which is either a SnippetFormatter's Written or its
// Spoken. It returns the first error any of them reported.
func (s PhraseFormatString) format(args []any, snippet func(SnippetFormatter, any) (string, error)) (string, error) {
	var err error
	record := func(e error) {
		if err == nil {
			err = e
		}
	}

	var result strings.Builder
	s.applyFormatting(args, func(f SnippetFormatter, arg any) {
		if err != nil {
			return
		}
		var str string
		if str, err = snippet(f, arg); err == nil {
			result.WriteString(str)
		}
	}, func(ch rune) {
		result.WriteRune(ch)
	}, record)

	return result.String(), err
}

// applyFormatting walks the phrase, calling format for each directive that has
// an argument, c for each literal rune, and err if the phrase runs out of
// arguments before it runs out of directives.
func (s PhraseFormatString) applyFormatting(args []any, format func(SnippetFormatter, any), c func(rune),
	err func(error)) {
	braceIndex := 0
	argIndex := 0
	foundBrace := false

	for i, ch := range s {
		if ch == '{' {
			foundBrace = true
			braceIndex = i
		} else if ch == '}' {
			foundBrace = false
			match := string(s[braceIndex+1 : i])
			if f, ok := phraseFormats[match]; ok {
				if argIndex < len(args) {
					format(f, args[argIndex])
					argIndex++
				} else {
					err(fmt.Errorf("{%s}: no argument left for it; have %d", match, len(args)))
				}
			}
		} else if !foundBrace {
			c(ch)
		}
	}
}

// given a string of the form "hello [you|there] I'm [me|myself]", returns
// a randomly sampled variant of the string, e.g. "hello there, I'm me".
func (s PhraseFormatString) resolveOptions(r *rand.Rand, err func(error)) PhraseFormatString {
	inBrackets := false
	var result, options strings.Builder

	for _, ch := range s {
		if ch == '[' {
			if inBrackets {
				err(errors.New("unclosed ["))
			}
			inBrackets = true
		} else if ch == ']' {
			inBrackets = false
			opts := strings.Split(options.String(), "|")
			result.WriteString(opts[r.Intn(len(opts))])
			options.Reset()
		} else if inBrackets {
			options.WriteRune(ch)
		} else {
			result.WriteRune(ch)
		}
	}
	if inBrackets {
		err(errors.New("unclosed ["))
	}

	return PhraseFormatString(result.String())
}

///////////////////////////////////////////////////////////////////////////
// General "saying things" utilities...

func sayDigit(n int) string {
	return []string{"zero", "one", "two", "three", "four", "five", "six",
		"seven", "eight", "niner"}[n]
}

// Returns a string that says the digits of v individually, with leading
// "zero"s as needed to ensure that n digits are spoken.
func sayDigits(v, n int) string {
	var d []string
	for v != 0 {
		d = append([]string{sayDigit(v % 10)}, d...)
		v /= 10
	}
	for len(d) < n {
		d = append([]string{"zero"}, d...)
	}
	return strings.Join(d, " ")
}

// Returns a string that corresponds to saying the given number in group form.
func groupForm(v int) string {
	if v < 10 {
		return sayDigit(v)
	} else if v < 100 {
		return strconv.Itoa(v)
	} else if v%1000 == 0 {
		return groupForm(v/1000) + " thousand"
	} else if v%100 == 0 {
		return groupForm(v/100) + " hundred"
	} else {
		gf := groupForm(v / 100)
		v = v % 100
		if v < 10 {
			return gf + " zero " + sayDigit(v)
		} else {
			return gf + " " + strconv.Itoa(v)
		}
	}
}

func sayAltitude(alt int, r *rand.Rand) string {
	alt = 100 * (alt / 100) // round to 100s
	if alt >= 18000 {
		// flight levels
		fl := alt / 100
		return "flight level " + sayDigits(fl, 0)
	} else if alt < 1000 {
		return sayDigit(alt/100) + " hundred"
	} else {
		th := alt / 1000
		hu := (alt % 1000) / 100
		if hu != 0 {
			// have hundreds
			if r.Bool() {
				return sayDigits(th, 0) + " thousand " + sayDigit(hu) + " hundred"
			} else {
				return fmt.Sprintf("%d thousand %d hundred", th, hu)
			}
		} else {
			// at a multiple of 1000
			if r.Bool() {
				return sayDigits(th, 0) + " thousand"
			} else {
				return fmt.Sprintf("%d thousand", th)
			}
		}
	}
}

// intArg converts a numeric any value to int.
func intArg(arg any) (int, error) {
	switch v := arg.(type) {
	case int:
		return v, nil
	case float32:
		return int(v), nil
	default:
		return 0, fmt.Errorf("expected int/float32 arg, got %T", arg)
	}
}

// stringArg returns a string argument.
func stringArg(arg any) (string, error) {
	if s, ok := arg.(string); ok {
		return s, nil
	}
	return "", fmt.Errorf("expected string arg, got %T", arg)
}
