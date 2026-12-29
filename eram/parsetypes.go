// eram/parsetypes.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package eram

import (
	"reflect"
	"slices"
	"strconv"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// typeParser defines the interface for parsing and validating typed parameters.
type typeParser interface {
	// Identifier returns the token identifier for this handler (e.g., "ALL_TEXT", "TRACK").
	Identifier() string

	// Parse attempts to extract this type from the input text.
	// The text parameter contains the unparsed portion starting at the current position.
	// Parsers should consume from the start of text (no automatic space skipping).
	// Returns:
	//   value: the extracted value
	//   remaining: the unconsumed portion of text
	//   matched: true if this looks like this type
	//   err: non-nil if matched but invalid
	Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (value any, remaining string, matched bool, err error)

	// GoType returns the Go type this handler produces
	GoType() reflect.Type

	AcceptsClick() bool
}

// typeParsers is a slice of typeParsers ordered by priority (earlier = higher priority).
var typeParsers = []typeParser{
	&overrideParser{id: "OK", token: "/OK"},
	&overrideParser{id: "TT", token: "/TT"},

	&numberParser{id: "#", digits: 1},
	&numberParser{id: "##", digits: 2},

	// Track/Flight identification
	&trackParser{},
	&trackListParser{},

	// QS HSF (heading / speed-mach / free-text)
	&hsfTextParser{},
	&hsfSpeedParser{},
	&hsfHeadingParser{},

	// Altitude parsers
	&eramAltAParser{},
	&eramAltIParser{},
	&altBlockParser{id: "ALT_BLOCK", minDigits: 2},
	&altBlockParser{id: "ALT_LIMITS", minDigits: 3},
	&altVFRParser{},

	// Controller/Sector
	&sectorIDParser{},
	&sectorIDListParser{},

	// Conflict alert suppression groups
	&suppressionGroupParser{},

	// Navigation
	&fixParser{},
	&fixesAndTrackParser{},
	&crrLocParser{},
	&crrLabelParser{},
	&locSymParser{}, // Matches location symbol 'w' in text

	// LA options
	&laOptionParser{},

	// Beacon codes
	&beaconParser{},
	&beaconListParser{},

	// QB flight plans come after the beacon codes, so that QB with codes is
	// the CODE view entry (4.2.4.2).
	&flightPlanParser{},
	&flightPlanListParser{},
	&equipmentSuffixParser{},

	// Generic type parsers
	&numberParser{id: "NUM"},

	// Text handlers
	&fieldParser{},
	&allTextParser{},

	// QU minutes
	&minutesParser{},
}

// typeParserMap provides O(1) lookup of parsers by identifier.
// typeParserPriority maps identifier to priority (position in typeParsers).
// Both are built at package initialization time via buildTypeParserMaps().
var typeParserMap, typeParserPriority = buildTypeParserMaps()

func buildTypeParserMaps() (map[string]typeParser, map[string]int) {
	handlerMap := make(map[string]typeParser, len(typeParsers))
	priorityMap := make(map[string]int, len(typeParsers))
	for i, h := range typeParsers {
		id := h.Identifier()
		if _, exists := handlerMap[id]; exists {
			panic("duplicate type parser identifier: " + id)
		}
		handlerMap[id] = h
		priorityMap[id] = i
	}
	return handlerMap, priorityMap
}

// getTypeParser returns the typeParser for the given identifier, or nil if not found.
func getTypeParser(id string) typeParser {
	return typeParserMap[id]
}

// getTypePriority returns the priority (position in typeParsers) for the given identifier.
// Lower values indicate higher priority. Returns -1 if not found.
func getTypePriority(id string) int {
	if p, ok := typeParserPriority[id]; ok {
		return p
	}
	return -1
}

func isAlpha(ch byte) bool { return ch >= 'A' && ch <= 'Z' }
func isNum(ch byte) bool   { return ch >= '0' && ch <= '9' }
func isAlphaNum(ch byte) bool {
	return isAlpha(ch) || isNum(ch)
}

// fpSpecType is the Go type for FlightPlanSpecifier.
var fpSpecType = reflect.TypeFor[sim.FlightPlanSpecifier]()

///////////////////////////////////////////////////////////////////////////
// Parser implementations

// overrideParser matches an ERAM logic check / eligibility override token
// ("/OK" or "/TT").
type overrideParser struct {
	id    string
	token string
}

func (h *overrideParser) Identifier() string { return h.id }

func (h *overrideParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field != h.token {
		return nil, text, false, nil
	}
	return sim.WithCommandOverride, remaining, true, nil
}

func (h *overrideParser) GoType() reflect.Type { return commandOverrideType }
func (h *overrideParser) AcceptsClick() bool   { return false }

// trackParser matches a track reference, either typed (CID/ACID/beacon/index)
// or clicked. A clicked track is a 'w' (locationSymbol) whose stored callsign
// at the parallel position in input.trackCallsigns resolves to a live track.
// The 'w' may be anywhere in the input — non-trailing clicks on tracks are
// matched here, leaving non-trailing position-only clicks for [LOC_SYM].
type trackParser struct{}

func (h *trackParser) Identifier() string { return "TRACK" }

func parseTrack(ctx *scope.Context, input *CommandInput, text string) *sim.Track {
	if !strings.HasPrefix(text, locationSymbol) {
		return nil
	}
	idx := len(input.mousePositions) - strings.Count(text, locationSymbol)
	if idx < 0 || idx >= len(input.mousePositions) {
		return nil
	}

	return ctx.Client.State.Tracks[input.trackCallsigns[idx]]
}

func (h *trackParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	if field, remaining := util.CutAtSpace(text); field != "" {
		if trk := trackFromFLID(ctx, field); trk != nil {
			return trk, remaining, true, nil
		}
	}
	trimmed := strings.TrimLeft(text, " ")
	trk := parseTrack(ctx, input, trimmed)
	if trk == nil {
		return nil, text, false, nil
	}
	return trk, strings.TrimPrefix(trimmed, locationSymbol), true, nil
}

// General track lookup function that matches CID, ACID, ADSB callsign, and beacon code.
// The FLID may be preceded by a slash, as in QF /123 (Appendix B).
func trackFromFLID(ctx *scope.Context, id string) *sim.Track {
	id = strings.TrimPrefix(id, "/")
	if trk, ok := ctx.Client.State.GetTrackByCID(id); ok {
		return trk
	} else if trk, ok := ctx.Client.State.GetTrackByACID(sim.ACID(id)); ok {
		return trk
	} else if trk, ok := ctx.Client.State.GetTrackByCallsign(av.ADSBCallsign(id)); ok { // this is slightly sketch
		return trk
	} else if code, err := av.ParseSquawk(id); err == nil && len(id) == 4 {
		if trk, ok := ctx.Client.State.GetTrackBySquawk(code); ok {
			return trk
		}
	}
	return nil
}

func (h *trackParser) GoType() reflect.Type { return reflect.TypeFor[*sim.Track]() }
func (h *trackParser) AcceptsClick() bool   { return true }

// trackListParser matches 1..maxTrackList tracks separated by '/' and/or
// whitespace. Each is either a clicked track or a typed CID, ACID, ADS-B
// callsign, or beacon code.
type trackListParser struct{}

const maxTrackList = 4

func (h *trackListParser) Identifier() string { return "TRACK_LIST" }

func (h *trackListParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	return parseFLIDList(ctx, input, text,
		func(trk *sim.Track) (*sim.Track, bool) { return trk, true },
		func(id string) (*sim.Track, bool) {
			trk := trackFromFLID(ctx, id)
			return trk, trk != nil
		})
}

func (h *trackListParser) GoType() reflect.Type { return reflect.TypeFor[[]*sim.Track]() }
func (h *trackListParser) AcceptsClick() bool   { return true }

// flightPlanParser matches a single flight plan, associated or not, by CID,
// ACID, or clicked track. Used by QB /OK forms because ERAM 2.15.2 does not
// permit /OK with multiple FLIDs.
type flightPlanParser struct{}

func (h *flightPlanParser) Identifier() string { return "FP" }

func (h *flightPlanParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	if field, remaining := util.CutAtSpace(text); field != "" {
		if fp := flightPlanFromFLID(ctx, field); fp != nil {
			return fp, remaining, true, nil
		}
	}
	trimmed := strings.TrimLeft(text, " ")
	if trk := parseTrack(ctx, input, trimmed); trk != nil && trk.FlightPlan != nil {
		return trk.FlightPlan, strings.TrimPrefix(trimmed, locationSymbol), true, nil
	}
	return nil, text, false, nil
}

func (h *flightPlanParser) GoType() reflect.Type { return reflect.TypeFor[*sim.FlightPlan]() }
func (h *flightPlanParser) AcceptsClick() bool   { return true }

// flightPlanListParser matches 1..maxTrackList flight plans, associated or
// not, separated by '/' and/or whitespace. Each is either a clicked track
// or a typed CID or ACID; Table B-1 gives no QB examples with other FLIDs.
type flightPlanListParser struct{}

func (h *flightPlanListParser) Identifier() string { return "FP_LIST" }

func (h *flightPlanListParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	// Leave /OK and single-letter equipment suffixes for the other QB forms.
	if field, rest := util.CutAtSpace(text); field == "/OK" || (len(field) == 1 && isAlpha(field[0]) && rest != "") {
		return nil, text, false, nil
	}
	return parseFLIDList(ctx, input, text,
		func(trk *sim.Track) (*sim.FlightPlan, bool) { return trk.FlightPlan, trk.FlightPlan != nil },
		func(id string) (*sim.FlightPlan, bool) {
			fp := flightPlanFromFLID(ctx, id)
			return fp, fp != nil
		})
}

func (h *flightPlanListParser) GoType() reflect.Type { return reflect.TypeFor[[]*sim.FlightPlan]() }
func (h *flightPlanListParser) AcceptsClick() bool   { return true }

// flightPlanFromFLID returns the flight plan, associated or not, with the
// given CID or ACID. The FLID may be preceded by a slash, as in QB /367.
func flightPlanFromFLID(ctx *scope.Context, id string) *sim.FlightPlan {
	id = strings.TrimPrefix(id, "/")
	if fp := ctx.Client.State.GetFlightPlanForACID(sim.ACID(id)); fp != nil {
		return fp
	} else if trk, ok := ctx.Client.State.GetTrackByCID(id); ok {
		return trk.FlightPlan
	} else if i := slices.IndexFunc(ctx.Client.State.UnassociatedFlightPlans,
		func(fp *sim.FlightPlan) bool { return fp.CID == id }); i != -1 {
		return ctx.Client.State.UnassociatedFlightPlans[i]
	}
	return nil
}

// parseFLIDList parses 1..maxTrackList flights separated by '/' and/or
// whitespace. Each is either a clicked track (the 'w' locationSymbol),
// which fromTrack resolves, or a typed FLID, which fromFLID resolves.
func parseFLIDList[T any](ctx *scope.Context, input *CommandInput, text string,
	fromTrack func(*sim.Track) (T, bool), fromFLID func(string) (T, bool)) (any, string, bool, error) {
	isSep := func(ch byte) bool { return ch == ' ' || ch == '/' }
	// Index of the next click in input.mousePositions that has not yet been
	// consumed (by earlier matchers or earlier 'w's in our own loop).
	clickIdx := len(input.mousePositions) - strings.Count(text, locationSymbol)

	var flights []T
	pos := 0
	for pos < len(text) {
		for pos < len(text) && isSep(text[pos]) {
			pos++
		}
		if pos == len(text) {
			break
		}

		if text[pos] == locationSymbol[0] {
			if clickIdx < 0 || clickIdx >= len(input.mousePositions) {
				return nil, text, false, nil
			}
			cs := input.trackCallsigns[clickIdx]
			if cs == "" {
				return nil, text, false, nil // click missed any track
			}
			trk, ok := ctx.Client.State.Tracks[cs]
			if !ok {
				return nil, text, true, ErrIllegalACID
			}
			f, ok := fromTrack(trk)
			if !ok {
				return nil, text, true, ErrIllegalACID
			}
			flights = append(flights, f)
			clickIdx++
			pos++
		} else {
			start := pos
			for pos < len(text) && !isSep(text[pos]) && text[pos] != locationSymbol[0] {
				pos++
			}
			f, ok := fromFLID(text[start:pos])
			if !ok {
				return nil, text, true, ErrIllegalACID
			}
			flights = append(flights, f)
		}

		if len(flights) > maxTrackList {
			return nil, text, true, ErrCommandFormat
		}
	}

	if len(flights) == 0 {
		return nil, text, false, nil
	}
	return flights, "", true, nil
}

// equipmentSuffixParser matches the single-letter equipment suffix of field
// 03, as in QB A UAL545.
type equipmentSuffixParser struct{}

func (h *equipmentSuffixParser) Identifier() string { return "EQ_SUFFIX" }

func (h *equipmentSuffixParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if len(field) != 1 || !isAlpha(field[0]) {
		return nil, text, false, nil
	}
	return field, remaining, true, nil
}

func (h *equipmentSuffixParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *equipmentSuffixParser) AcceptsClick() bool   { return false }

// eramAltAParser parses assigned altitude (3 digits, e.g., "350" for FL350)
type eramAltAParser struct{}

func (h *eramAltAParser) Identifier() string { return "ERAM_ALT_A" }

func (h *eramAltAParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if len(field) != 3 || !util.IsAllNumbers(field) {
		return nil, text, false, nil
	}

	alt, err := strconv.Atoi(field)
	if err != nil {
		return nil, text, false, nil
	}

	// Return altitude in feet (multiply by 100)
	return alt * 100, remaining, true, nil
}

func (h *eramAltAParser) GoType() reflect.Type { return reflect.TypeFor[int]() }
func (h *eramAltAParser) AcceptsClick() bool   { return false }

// eramAltIParser parses interim altitude with optional P/L prefix (e.g., "230", "P230", "L180")
type eramAltIParser struct{}

func (h *eramAltIParser) Identifier() string { return "ERAM_ALT_I" }

func (h *eramAltIParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	altStr := field
	interimType := sim.InterimNormal

	// Check for P or L prefix
	if t, ok := sim.ParseInterimAltType(field[0]); ok {
		interimType = t
		altStr = field[1:]
	}

	if len(altStr) != 3 || !util.IsAllNumbers(altStr) {
		return nil, text, false, nil
	}

	alt, err := strconv.Atoi(altStr)
	if err != nil {
		return nil, text, false, nil
	}

	// Return InterimAltitude struct with altitude in feet and optional type
	return InterimAltitude{Altitude: alt * 100, Type: interimType}, remaining, true, nil
}

func (h *eramAltIParser) GoType() reflect.Type { return reflect.TypeFor[InterimAltitude]() }
func (h *eramAltIParser) AcceptsClick() bool   { return false }

// altBlockParser parses a <floor>B<ceiling> altitude range in hundreds of
// feet (e.g., "100B230") with minDigits to three digits on each side: two
// for a QZ block altitude and three for the QD altitude limits. Handlers
// decide whether the range is valid, so that a well-formed but inverted
// range gets their error rather than FORMAT.
type altBlockParser struct {
	id        string
	minDigits int
}

func (h *altBlockParser) Identifier() string { return h.id }

func (h *altBlockParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	block, ok := parseAltitudeBlock(field, h.minDigits)
	if !ok {
		return nil, text, false, nil
	}
	return block, remaining, true, nil
}

func (h *altBlockParser) GoType() reflect.Type { return reflect.TypeFor[[2]int]() }
func (h *altBlockParser) AcceptsClick() bool   { return false }

// altVFRParser parses the VFR and VFR-on-top forms of an assigned altitude:
// VFR, VFR/ddd, OTP, and OTP/ddd.
type altVFRParser struct{}

func (h *altVFRParser) Identifier() string { return "ALT_VFR" }

func (h *altVFRParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if !strings.HasPrefix(field, "VFR") && !strings.HasPrefix(field, "OTP") {
		return nil, text, false, nil
	}
	alt, err := parseAltitudeEntry(field, "ALT FORMAT")
	if err != nil {
		return nil, text, true, err
	}
	return alt, remaining, true, nil
}

func (h *altVFRParser) GoType() reflect.Type { return reflect.TypeFor[altitudeEntry]() }
func (h *altVFRParser) AcceptsClick() bool   { return false }

// InterimAltitude holds an interim altitude value with optional type (P for procedure, L for local)
type InterimAltitude struct {
	Altitude int                // Altitude in feet
	Type     sim.InterimAltType // InterimNormal when no prefix is given
}

// sectorIDParser parses ERAM sector identifiers (e.g., "1A", "2B", "15")
type sectorIDParser struct{}

func (h *sectorIDParser) Identifier() string { return "SECTOR_ID" }

func (h *sectorIDParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	} else if isSectorID(field) {
		return field, remaining, true, nil
	} else {
		return nil, text, false, nil
	}
}

func isSectorID(field string) bool {
	// Sector ID formats:
	// - Two digits: "15", "20" (for same facility center sectors)
	// - Facility + sector: "B20", "N2K", "NNN2K", "NN2G"
	// - Single letter (rare, for single-character shortcuts; used more when fix pairs are a thing)

	if len(field) == 2 && isNum(field[0]) && isAlpha(field[1]) {
		// Standard format: digit + letter
		return true
	} else if len(field) == 2 && isNum(field[0]) && isNum(field[1]) {
		// Two-digit sector
		return true
	} else if len(field) >= 3 && len(field) <= 5 {
		// Facility (1-3 alpha chars) + sector (2 alphanumeric chars with at least one digit)
		// e.g., "N2K" (1+2), "NN2G" (2+2), "NNN2K" (3+2)
		pfx := len(field) - 2
		sector := field[pfx:]
		facility := field[:pfx]
		allAlpha := true
		for i := range facility {
			if !isAlpha(facility[i]) {
				allAlpha = false
				break
			}
		}
		if allAlpha && isAlphaNum(sector[0]) && isAlphaNum(sector[1]) &&
			(isNum(sector[0]) || isNum(sector[1])) {
			return true
		}
	} else if len(field) == 1 && isAlpha(field[0]) {
		// Single letter shortcut
		return true
	}

	return false
}

func (h *sectorIDParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *sectorIDParser) AcceptsClick() bool   { return false }

// suppressionGroupParser matches the two-digit ID of a conflict alert
// suppression group. An ID with no group is an error, so that SG reports
// it rather than reading the ID as an illegal flight of a flight list.
type suppressionGroupParser struct{}

func (h *suppressionGroupParser) Identifier() string { return "SUPP_GROUP" }

func (h *suppressionGroupParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if len(field) != 2 || !util.IsAllNumbers(field) {
		return nil, text, false, nil
	}
	id, _ := strconv.Atoi(field)
	if ep.suppressionGroup(id) == nil {
		return nil, text, true, ErrSuppressionGroupNotFound
	}
	return id, remaining, true, nil
}

func (h *suppressionGroupParser) GoType() reflect.Type { return reflect.TypeFor[int]() }
func (h *suppressionGroupParser) AcceptsClick() bool   { return false }

// sectorIDListParser parses one or more sector ids. A token that names a
// track ends the list, since ACIDs such as AAL1 have the form of a sector
// ID.
type sectorIDListParser struct{}

func (l *sectorIDListParser) Identifier() string { return "SECTOR_ID_LIST" }

func (l *sectorIDListParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	var sectors []string
	for {
		field, rest := util.CutAtSpace(strings.TrimLeft(text, " "))
		if !isSectorID(field) || trackFromFLID(ctx, field) != nil {
			return sectors, text, len(sectors) > 0, nil
		}
		sectors = append(sectors, field)
		text = rest
	}
}

func (l *sectorIDListParser) GoType() reflect.Type { return reflect.TypeFor[[]string]() }
func (l *sectorIDListParser) AcceptsClick() bool   { return false }

// fixParser parses navigation fix names and returns the fix name (validation happens in handler)
type fixParser struct{}

func (h *fixParser) Identifier() string { return "FIX" }

func (h *fixParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	if text == "" || !isAlpha(text[0]) {
		return nil, text, false, nil
	}

	// Consume alphanumeric chars; stop at the first non-alphanumeric
	// (space, '/', etc.) so patterns like "[FIX]/[NUM]" can match.
	end := 1
	for end < len(text) && (isAlpha(text[end]) || isNum(text[end])) {
		end++
	}

	field := text[:end]
	// Fix names are typically 2-5 characters
	if len(field) < 2 || len(field) > 5 {
		return nil, text, false, nil
	}

	return field, text[end:], true, nil
}

func (h *fixParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *fixParser) AcceptsClick() bool   { return false }

// fixesAndTrackParser parses one or more fixes or locations followed by a
// track, which may be clicked or given by its FLID.
type fixesAndTrackParser struct{}

func (h *fixesAndTrackParser) Identifier() string { return "FIXES_AND_TRACK" }

type fixesAndTrack struct {
	fixes    []string
	trk      *sim.Track
	override sim.CommandOverride
}

func (h *fixesAndTrackParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	f := strings.Fields(text)
	if len(f) < 2 {
		return nil, text, false, nil
	}

	var fixesAndTrack fixesAndTrack
	for i := range len(f) - 1 {
		fix := f[i]
		if fix == "/OK" {
			if fixesAndTrack.override == sim.WithCommandOverride {
				return nil, text, false, nil
			}
			fixesAndTrack.override = sim.WithCommandOverride
			continue
		}
		if strings.HasPrefix(fix, "/") {
			return nil, text, false, nil
		}

		// Rudimentary validation only here; the server checks the fixes. A
		// number is QU's count of minutes, not a fix, and anything that
		// isn't fix-sized has to parse as a location.
		if _, err := strconv.Atoi(fix); err == nil {
			return nil, text, false, nil
		}
		if len(fix) < 2 || len(fix) > 5 {
			if _, ok := ctx.Client.State.Locate(fix); !ok {
				return nil, text, false, nil
			}
		}
		fixesAndTrack.fixes = append(fixesAndTrack.fixes, fix)
	}
	if len(fixesAndTrack.fixes) == 0 {
		return nil, text, false, nil
	}

	last := f[len(f)-1]
	if fixesAndTrack.trk = trackFromFLID(ctx, last); fixesAndTrack.trk == nil {
		if fixesAndTrack.trk = parseTrack(ctx, input, last); fixesAndTrack.trk == nil {
			return nil, text, false, nil
		}
	}
	return fixesAndTrack, "", true, nil
}

func (h *fixesAndTrackParser) GoType() reflect.Type { return reflect.TypeFor[fixesAndTrack]() }
func (h *fixesAndTrackParser) AcceptsClick() bool   { return true }

// numberParser parses integer numbers.
type numberParser struct {
	id     string
	digits int // 0 for variable length
}

func (h *numberParser) Identifier() string { return h.id }

func (h *numberParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	var num, remainder string
	if h.digits != 0 {
		if len(text) < h.digits {
			return nil, text, false, nil
		}
		num, remainder = text[:h.digits], text[h.digits:]
		if !util.IsAllNumbers(num) {
			return nil, text, false, nil
		}
	} else {
		num, remainder, _ = util.CutFunc(text, func(ch rune) bool { return !isNum(byte(ch)) })
	}

	if len(num) == 0 {
		return nil, text, false, nil
	}
	n, err := strconv.Atoi(num)
	if err != nil {
		return nil, text, false, nil
	}

	return n, remainder, true, nil
}

func (h *numberParser) GoType() reflect.Type { return reflect.TypeFor[int]() }
func (h *numberParser) AcceptsClick() bool   { return false }

// fieldParser extracts a single space-delimited field (token).
type fieldParser struct{}

func (h *fieldParser) Identifier() string { return "FIELD" }

func (h *fieldParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}
	return field, remaining, true, nil
}

func (h *fieldParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *fieldParser) AcceptsClick() bool   { return false }

// allTextParser captures all remaining text from the current position, though it special cases and
// stops at the locationSymbol 'w' if present; that could only have come from a click through
// AddLocation() and not as user text input.
//
// TODO: stop at any lower case character here, in case others are embedded in input in the future?
type allTextParser struct{}

func (h *allTextParser) Identifier() string { return "ALL_TEXT" }

func (h *allTextParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	prefix, _, _ := strings.Cut(text, locationSymbol)
	prefix = strings.TrimRight(prefix, " ")
	if prefix == "" {
		return nil, text, false, nil
	}
	return prefix, text[len(prefix):], true, nil
}

func (h *allTextParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *allTextParser) AcceptsClick() bool   { return false }

///////////////////////////////////////////////////////////////////////////
// Additional ERAM-specific parsers

// laOptionParser parses trailing options for LA commands: /speed, T, and T/speed
type laOptionParser struct{}

type laOptions struct {
	True  bool
	Speed int
}

func (h *laOptionParser) Identifier() string { return "LA_OPTS" }

func (h *laOptionParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	var o laOptions

	optText, remainder, _ := strings.Cut(text, " ")
	optText, o.True = strings.CutPrefix(optText, "T")
	if len(optText) > 0 {
		var err error
		if optText, ok := strings.CutPrefix(optText, "/"); !ok {
			return nil, text, false, nil
		} else if o.Speed, err = strconv.Atoi(optText); err != nil || o.Speed <= 0 {
			return nil, text, false, nil
		}
		// TODO? check speed more diligently?
	}
	return o, remainder, true, nil
}

func (h *laOptionParser) GoType() reflect.Type { return reflect.TypeFor[laOptions]() }
func (h *laOptionParser) AcceptsClick() bool   { return false }

// beaconParser parses beacon/squawk codes (4 octal digits)
type beaconParser struct{}

func (h *beaconParser) Identifier() string { return "BCN" }

func (h *beaconParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	if len(text) < 4 {
		return nil, text, false, nil
	}

	if sq, err := av.ParseSquawk(text[:4]); err != nil {
		return nil, text, false, nil
	} else {
		return sq, text[4:], true, nil
	}
}

func (h *beaconParser) GoType() reflect.Type { return reflect.TypeFor[av.Squawk]() }
func (h *beaconParser) AcceptsClick() bool   { return false }

// beaconListParser parses 1+ beacon/squawk codes separated by spaces
type beaconListParser struct{}

func (h *beaconListParser) Identifier() string { return "BCN_LIST" }

func (h *beaconListParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	tokens := strings.Fields(text)
	var codes []av.Squawk
	for i, tok := range tokens {
		if len(tok) == 4 {
			if sq, err := av.ParseSquawk(tok); err == nil {
				codes = append(codes, sq)
				continue
			}
		}
		// tok is not a valid beacon code
		return codes, strings.Join(tokens[i+1:], " "), len(codes) > 0, nil
	}
	return codes, "", len(codes) > 0, nil
}

func (h *beaconListParser) GoType() reflect.Type { return reflect.TypeFor[[]av.Squawk]() }
func (h *beaconListParser) AcceptsClick() bool   { return false }

// crrLabelParser parses CRR group labels (1-5 alphanumeric characters)
type crrLabelParser struct{}

func (h *crrLabelParser) Identifier() string { return "CRR_LABEL" }

func (h *crrLabelParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	// CRR labels must be 1-5 alphanumeric characters
	if len(field) < 1 || len(field) > 5 {
		return nil, text, false, nil
	}

	// Validate all characters are alphanumeric
	for i := range len(field) {
		if !isAlphaNum(field[i]) {
			return nil, text, false, nil
		}
	}

	return strings.ToUpper(field), remaining, true, nil
}

func (h *crrLabelParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *crrLabelParser) AcceptsClick() bool   { return false }

// crrLocParser parses CRR location tokens (//FIX, //FRD, //lat/long)
// Returns a CRRLocation struct with the location and original token
type crrLocParser struct{}

// CRRLocation represents a parsed CRR location from //FIX, //FRD, etc.
type CRRLocation struct {
	Location math.Point2LL
	Token    string // Original token without // prefix (for deriving labels)
}

func (h *crrLocParser) Identifier() string { return "CRR_LOC" }

func (h *crrLocParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" || !strings.HasPrefix(field, "//") {
		return nil, text, false, nil
	}

	token := strings.TrimPrefix(strings.ToUpper(field), "//")
	loc, ok := ctx.Client.State.Locate(token)
	if !ok {
		return nil, text, false, nil
	}
	return CRRLocation{Location: loc, Token: token}, remaining, true, nil
}

func (h *crrLocParser) GoType() reflect.Type { return reflect.TypeFor[CRRLocation]() }
func (h *crrLocParser) AcceptsClick() bool   { return false }

// locSymParser matches the location symbol 'w' embedded in text from clicking.
// Returns the click's math.Point2LL from CommandInput.mousePositions.
type locSymParser struct{}

func (h *locSymParser) Identifier() string { return "LOC_SYM" }

func (h *locSymParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	// Must have a click with positions available and the text must start with the location symbol
	if len(input.mousePositions) == 0 {
		return nil, text, false, nil
	}

	// Check if text starts with the location symbol (possibly with leading space)
	trimmed := strings.TrimLeft(text, " ")
	if !strings.HasPrefix(trimmed, locationSymbol) {
		return nil, text, false, nil
	}

	// Consume the location symbol (and any leading space)
	remaining := strings.TrimPrefix(trimmed, locationSymbol)

	// Determine which position to use: total positions minus remaining w's in the text
	// (including the one we're consuming now).
	idx := len(input.mousePositions) - strings.Count(text, locationSymbol)
	if idx < 0 || idx >= len(input.mousePositions) {
		return nil, text, false, nil
	}

	return input.mousePositions[idx], remaining, true, nil
}

func (h *locSymParser) GoType() reflect.Type { return reflect.TypeFor[math.Point2LL]() }
func (h *locSymParser) AcceptsClick() bool   { return true } // Uses click position from input

// minutesParse parses minutes for QU
type minutesParser struct{}

func (h *minutesParser) Identifier() string { return "MINUTES" }

func (h *minutesParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	minutes, err := strconv.Atoi(field)
	if err != nil {
		return nil, text, false, nil
	}
	return minutes, remaining, true, nil
}

func (h *minutesParser) GoType() reflect.Type { return reflect.TypeFor[int]() }
func (h *minutesParser) AcceptsClick() bool   { return false }

///////////////////////////////////////////////////////////////////////////
// QS HSF parsers

// hsfTextParser parses a QS free text entry, which starts with the
// clear-weather symbol, and returns the text after it.
type hsfTextParser struct{}

func (h *hsfTextParser) Identifier() string { return "HSF_TEXT" }

func (h *hsfTextParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}
	if !strings.HasPrefix(field, sim.QSFreeTextIndicator) && !strings.HasPrefix(field, circleClear) {
		return nil, text, false, nil
	}
	// Require at least one character after the indicator.
	if len(field) < 2 {
		return nil, text, true, ErrCommandFormat
	}
	// Free text is limited to 8 characters (excluding the indicator).
	if len(field)-1 > 8 {
		return nil, text, true, NewError("INVALID TEXT FORMAT")
	}
	return field[1:], remaining, true, nil
}

func (h *hsfTextParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *hsfTextParser) AcceptsClick() bool   { return false }

// Headings don't have to be actual headings, just cannot be > 4 characters.
// A heading ends at a slash, which starts the speed of a combined heading and
// speed entry such as 330/81.
type hsfHeadingParser struct{}

func (h *hsfHeadingParser) Identifier() string { return "HSF_HDG" }

func (h *hsfHeadingParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining, _ := util.CutFunc(text, func(ch rune) bool { return ch == ' ' || ch == '/' })
	if field == "" {
		return nil, text, false, nil
	}
	// Disallow other QS syntaxes from being interpreted as headings.
	if strings.HasPrefix(field, "`") || strings.HasPrefix(field, "*") {
		return nil, text, false, nil
	}
	if len(field) > 4 {
		return nil, text, true, NewError("INVALID HEADING FORMAT")
	}
	return field, remaining, true, nil
}

func (h *hsfHeadingParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *hsfHeadingParser) AcceptsClick() bool   { return false }

// hsfSpeedParser parses QS speed/mach scratchpad entries. It returns the canonical
// form used for storage and display (e.g. "S250", "M75", "S250+", "M75-").
//
// Supported formats:
//   - /250     => S250 (inferred, 3 digits => knots)
//   - /75      => M75  (inferred, 2 digits => mach)
//   - /S250    => S250 (explicit speed)
//   - /M75     => M75  (explicit mach)
//   - /M.75    => M75  (explicit mach; the decimal point is optional, 11.1.1.1)
//
// Modifiers:
//   - Inferred: /250+, /75-, /M75- allowed
//
// Restrictions:
//   - /S250+ invalid
//   - Mach has two digits (11.1.1.1), so /M750 is invalid
type hsfSpeedParser struct{}

func (h *hsfSpeedParser) Identifier() string { return "HSF_SPEED" }

func (h *hsfSpeedParser) Parse(ep *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" || field[0] != '/' || field == "/OK" {
		return nil, text, false, nil
	}

	rest := field[1:]
	if rest == "" {
		return nil, text, true, NewError("INVALID SPEED FORMAT")
	}

	// Optional trailing + or -
	var mod byte
	if n := len(rest); n > 0 && (rest[n-1] == '+' || rest[n-1] == '-') {
		mod = rest[n-1]
		rest = rest[:n-1]
	}
	if rest == "" {
		return nil, text, true, NewError("INVALID SPEED FORMAT")
	}

	upper := strings.ToUpper(rest)

	// Explicit speed: /S250. + and - don't work here.
	if strings.HasPrefix(upper, "S") {
		if mod != 0 {
			return nil, text, true, NewError("INVALID SPEED FORMAT")
		}
		d := rest[1:]
		if len(d) != 3 || !util.IsAllNumbers(d) {
			return nil, text, true, NewError("INVALID SPEED FORMAT")
		}
		return "S" + d, remaining, true, nil
	}

	// Explicit mach: /M75 or /M.75.
	if strings.HasPrefix(upper, "M") {
		d := strings.TrimPrefix(rest[1:], ".")
		if len(d) != 2 || !util.IsAllNumbers(d) {
			return nil, text, true, NewError("INVALID SPEED FORMAT")
		}
		if v, _ := strconv.Atoi(d); v < 10 {
			return nil, text, true, NewError("INVALID SPEED FORMAT")
		}
		out := "M" + d
		if mod != 0 {
			out += string(mod)
		}
		return out, remaining, true, nil
	}

	// Inferred: digits only. 2 -> mach; 3 -> speed
	if !util.IsAllNumbers(rest) {
		return nil, text, true, NewError("INVALID SPEED FORMAT")
	}
	switch len(rest) {
	case 2:
		// mach
		if v, _ := strconv.Atoi(rest); v < 10 || v > 99 {
			return nil, text, true, NewError("INVALID SPEED FORMAT")
		}
		out := "M" + rest
		if mod != 0 {
			out += string(mod)
		}
		return out, remaining, true, nil
	case 3:
		// speed
		out := "S" + rest
		if mod != 0 {
			out += string(mod)
		}
		return out, remaining, true, nil
	default:
		return nil, text, true, NewError("INVALID SPEED FORMAT")
	}
}

func (h *hsfSpeedParser) GoType() reflect.Type { return reflect.TypeFor[string]() }
func (h *hsfSpeedParser) AcceptsClick() bool   { return false }
