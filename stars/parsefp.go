// stars/parsefp.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stars

import (
	"reflect"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// FP Field Type Parsers
//
// These parsers return partial FlightPlanSpecifiers with just their fields set.
// Multiple FlightPlanSpecifiers are merged before being passed to command handlers.

// fpSpecType is the Go type for FlightPlanSpecifier.
var fpSpecType = reflect.TypeFor[sim.FlightPlanSpecifier]()

type fpACIDParser struct{}

func (h *fpACIDParser) Identifier() string { return "FP_ACID" }

func (h *fpACIDParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	// ACID must start with a letter
	if field[0] < 'A' || field[0] > 'Z' {
		return nil, text, false, nil
	}
	// No more than 7 characters
	if len(field) > 7 {
		return nil, text, true, ErrIllegalACID
	}

	var spec sim.FlightPlanSpecifier
	spec.ACID.Set(sim.ACID(field))
	return spec, remaining, true, nil
}

func (h *fpACIDParser) GoType() reflect.Type { return fpSpecType }
func (h *fpACIDParser) ConsumesClick() bool  { return false }

type fpBeaconParser struct{}

func (h *fpBeaconParser) Identifier() string { return "FP_BEACON" }

func (h *fpBeaconParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	// Valid beacon formats: +, /, /1-/4, or 4-digit code
	if field == "+" || field == "/" || field == "/1" || field == "/2" || field == "/3" || field == "/4" ||
		(len(field) == 4 && util.IsAllNumbers(field)) {
		var spec sim.FlightPlanSpecifier
		spec.SquawkAssignment.Set(field)
		return spec, remaining, true, nil
	}
	return nil, text, false, nil
}

func (h *fpBeaconParser) GoType() reflect.Type { return fpSpecType }
func (h *fpBeaconParser) ConsumesClick() bool  { return false }

// fpSP1Parser parses scratchpad #1 text. The implied entry (text then
// SLEW, 5.6.3) has stricter rules than the multifunction and initiate
// control entries; see checkScratchpad.
type fpSP1Parser struct {
	implied bool
}

func (h *fpSP1Parser) Identifier() string { return util.Select(h.implied, "FP_IMPLIED_SP1", "FP_SP1") }

func (h *fpSP1Parser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	if err := checkScratchpad(ctx, field, false, h.implied); err != nil {
		if err == ErrCommandFormat {
			return nil, text, false, nil
		}
		return nil, text, true, err
	}

	var spec sim.FlightPlanSpecifier
	spec.Scratchpad.Set(field)
	return spec, remaining, true, nil
}

func (h *fpSP1Parser) GoType() reflect.Type { return fpSpecType }
func (h *fpSP1Parser) ConsumesClick() bool  { return false }

func checkScratchpad(ctx *scope.Context, contents string, isSecondary, isImplied bool) error {
	lc := len([]rune(contents))
	fac := ctx.FacilityAdaptation

	if !fac.CheckScratchpad(contents) {
		return ErrCommandFormat
	}

	if !isSecondary && isImplied && lc == 1 {
		// One-character for primary is only allowed via [MF]Y
		return ErrCommandFormat
	}

	if !isSecondary && isImplied && lc == 2 && isLocalTCP(ctx, contents) {
		// For the implied version (i.e., not [multifunc]Y), it also can't
		// match one of the TCPs
		return ErrCommandFormat
	}

	return nil
}

type fpTriSP1Parser struct{}

func (h *fpTriSP1Parser) Identifier() string { return "FP_TRI_SP1" }

func (h *fpTriSP1Parser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	if !strings.HasPrefix(field, STARSTriangleCharacter) {
		return nil, text, false, nil
	}
	scratchpad := strings.TrimPrefix(field, STARSTriangleCharacter)

	if err := checkScratchpad(ctx, scratchpad, false, false); err != nil {
		if err == ErrCommandFormat {
			return nil, text, false, nil
		}
		return nil, text, true, err
	}

	var spec sim.FlightPlanSpecifier
	spec.Scratchpad.Set(scratchpad)
	return spec, remaining, true, nil
}

func (h *fpTriSP1Parser) GoType() reflect.Type { return fpSpecType }
func (h *fpTriSP1Parser) ConsumesClick() bool  { return false }

type fpPlusSP2Parser struct{}

func (h *fpPlusSP2Parser) Identifier() string { return "FP_PLUS_SP2" }

func (h *fpPlusSP2Parser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	if !strings.HasPrefix(field, "+") {
		return nil, text, false, nil
	}
	scratchpad := strings.TrimPrefix(field, "+")

	if err := checkScratchpad(ctx, scratchpad, true, false); err != nil {
		if err == ErrCommandFormat {
			return nil, text, false, nil
		}
		return nil, text, true, err
	}

	var spec sim.FlightPlanSpecifier
	spec.SecondaryScratchpad.Set(scratchpad)
	return spec, remaining, true, nil
}

func (h *fpPlusSP2Parser) GoType() reflect.Type { return fpSpecType }
func (h *fpPlusSP2Parser) ConsumesClick() bool  { return false }

func parseFpAltitudeField(field string) (int, bool) {
	if len(field) != 3 {
		return 0, false
	}
	alt, err := strconv.Atoi(field)
	if err != nil {
		return 0, false
	}
	return alt * 100, true
}

type fpAltAParser struct{}

func (h *fpAltAParser) Identifier() string { return "FP_ALT_A" }

func (h *fpAltAParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if alt, ok := parseFpAltitudeField(field); ok {
		var spec sim.FlightPlanSpecifier
		spec.AssignedAltitude.Set(alt)
		return spec, remaining, true, nil
	}
	return nil, text, false, nil
}

func (h *fpAltAParser) GoType() reflect.Type { return fpSpecType }
func (h *fpAltAParser) ConsumesClick() bool  { return false }

type fpAltPParser struct{}

func (h *fpAltPParser) Identifier() string { return "FP_ALT_P" }

func (h *fpAltPParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if alt, ok := parseFpAltitudeField(field); ok {
		var spec sim.FlightPlanSpecifier
		spec.PilotReportedAltitude.Set(alt)
		return spec, remaining, true, nil
	}
	return nil, text, false, nil
}

func (h *fpAltPParser) GoType() reflect.Type { return fpSpecType }
func (h *fpAltPParser) ConsumesClick() bool  { return false }

type fpAltRParser struct{}

func (h *fpAltRParser) Identifier() string { return "FP_ALT_R" }

func (h *fpAltRParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if alt, ok := parseFpAltitudeField(field); ok {
		var spec sim.FlightPlanSpecifier
		spec.RequestedAltitude.Set(alt)
		return spec, remaining, true, nil
	}
	return nil, text, false, nil
}

func (h *fpAltRParser) GoType() reflect.Type { return fpSpecType }
func (h *fpAltRParser) ConsumesClick() bool  { return false }

type fpTriAltAParser struct{}

func (h *fpTriAltAParser) Identifier() string { return "FP_TRI_ALT_A" }

func (h *fpTriAltAParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" || !strings.HasPrefix(field, STARSTriangleCharacter) {
		return nil, text, false, nil
	}
	altStr := strings.TrimPrefix(field, STARSTriangleCharacter)
	if alt, ok := parseFpAltitudeField(altStr); ok {
		var spec sim.FlightPlanSpecifier
		spec.AssignedAltitude.Set(alt)
		return spec, remaining, true, nil
	}
	return nil, text, false, nil
}

func (h *fpTriAltAParser) GoType() reflect.Type { return fpSpecType }
func (h *fpTriAltAParser) ConsumesClick() bool  { return false }

type fpPlusAltAParser struct{}

func (h *fpPlusAltAParser) Identifier() string { return "FP_PLUS_ALT_A" }

func (h *fpPlusAltAParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" || !strings.HasPrefix(field, "+") {
		return nil, text, false, nil
	}
	altStr := strings.TrimPrefix(field, "+")
	if alt, ok := parseFpAltitudeField(altStr); ok {
		var spec sim.FlightPlanSpecifier
		spec.AssignedAltitude.Set(alt)
		return spec, remaining, true, nil
	}
	return nil, text, false, nil
}

func (h *fpPlusAltAParser) GoType() reflect.Type { return fpSpecType }
func (h *fpPlusAltAParser) ConsumesClick() bool  { return false }

type fpPlus2AltRParser struct{}

func (h *fpPlus2AltRParser) Identifier() string { return "FP_PLUS2_ALT_R" }

func (h *fpPlus2AltRParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" || !strings.HasPrefix(field, "++") {
		return nil, text, false, nil
	}
	altStr := strings.TrimPrefix(field, "++")
	if alt, ok := parseFpAltitudeField(altStr); ok {
		var spec sim.FlightPlanSpecifier
		spec.RequestedAltitude.Set(alt)
		return spec, remaining, true, nil
	}
	return nil, text, false, nil
}

func (h *fpPlus2AltRParser) GoType() reflect.Type { return fpSpecType }
func (h *fpPlus2AltRParser) ConsumesClick() bool  { return false }

type fpTCPParser struct{}

func (h *fpTCPParser) Identifier() string { return "FP_TCP" }

func (h *fpTCPParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	// TCP must be 2 characters: digit + letter
	if len(field) != 2 || !isNum(field[0]) || !isAlpha(field[1]) {
		return nil, text, false, nil
	}

	var spec sim.FlightPlanSpecifier
	spec.TrackingController.Set(sim.TCP(field))
	return spec, remaining, true, nil
}

func (h *fpTCPParser) GoType() reflect.Type { return fpSpecType }
func (h *fpTCPParser) ConsumesClick() bool  { return false }

func parseAcNumTypeAndSuffix(s string) (count int, acType, eqSuffix string, ok bool) {
	cur, remainder, _ := strings.Cut(s, "/")
	var err error

	if len(cur) == 0 {
		ok = false
		return
	}

	// Parse aircraft count, if present
	if cur[0] >= '0' && cur[0] <= '9' {
		count, err = strconv.Atoi(cur)
		if err != nil {
			ok = false
			return
		}
		cur, remainder, _ = strings.Cut(remainder, "/")
	}

	// Parse ac type: must be 2-4 characters and start with a letter
	if len(cur) >= 2 && len(cur) <= 4 && cur[0] >= 'A' && cur[0] <= 'Z' {
		acType = cur
		cur, remainder, _ = strings.Cut(remainder, "/")
	} else {
		ok = false
		return
	}

	if len(cur) == 1 && cur[0] >= 'A' && cur[0] <= 'Z' {
		eqSuffix = cur
		ok = len(remainder) == 0
	} else {
		ok = len(cur) == 0
	}

	return
}

type fpNumActypeEqParser struct{}

func (h *fpNumActypeEqParser) Identifier() string { return "FP_NUM_ACTYPE_EQ" }

func (h *fpNumActypeEqParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	count, acType, eqSuffix, ok := parseAcNumTypeAndSuffix(field)
	if !ok {
		return nil, text, false, nil
	}

	var spec sim.FlightPlanSpecifier
	if count > 0 {
		spec.AircraftCount.Set(count)
	}
	spec.AircraftType.Set(acType)
	if eqSuffix != "" {
		spec.EquipmentSuffix.Set(eqSuffix)
	}
	return spec, remaining, true, nil
}

func (h *fpNumActypeEqParser) GoType() reflect.Type { return fpSpecType }
func (h *fpNumActypeEqParser) ConsumesClick() bool  { return false }

type fpNumAcType4Parser struct{}

func (h *fpNumAcType4Parser) Identifier() string { return "FP_NUM_ACTYPE4_EQ" }

func (h *fpNumAcType4Parser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	count, acType, eqSuffix, ok := parseAcNumTypeAndSuffix(field)
	if !ok {
		return nil, text, false, nil
	}

	// Require exactly 4 chars for aircraft type
	if len(acType) != 4 {
		return nil, text, false, nil
	}
	acType = strings.TrimRight(acType, "*")

	var spec sim.FlightPlanSpecifier
	if count > 0 {
		spec.AircraftCount.Set(count)
	}
	spec.AircraftType.Set(acType)
	if eqSuffix != "" {
		spec.EquipmentSuffix.Set(eqSuffix)
	}
	return spec, remaining, true, nil
}

func (h *fpNumAcType4Parser) GoType() reflect.Type { return fpSpecType }
func (h *fpNumAcType4Parser) ConsumesClick() bool  { return false }

type fpActypeEqParser struct{}

func (h *fpActypeEqParser) Identifier() string { return "FP_ACTYPE_EQ" }

func (h *fpActypeEqParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)

	count, acType, eqSuffix, ok := parseAcNumTypeAndSuffix(field)
	if !ok || count != 0 { // count not allowed here
		return nil, text, false, nil
	}

	var spec sim.FlightPlanSpecifier
	spec.AircraftType.Set(acType)
	if eqSuffix != "" {
		spec.EquipmentSuffix.Set(eqSuffix)
	}
	return spec, remaining, true, nil
}

func (h *fpActypeEqParser) GoType() reflect.Type { return fpSpecType }
func (h *fpActypeEqParser) ConsumesClick() bool  { return false }

type fpCoordTimeParser struct{}

func (h *fpCoordTimeParser) Identifier() string { return "FP_COORD_TIME" }

func (h *fpCoordTimeParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	if len(field) != 5 || field[4] != 'E' {
		return nil, text, false, nil
	}

	t, err := time.Parse("1504", field[:4])
	if err != nil {
		return nil, text, false, nil
	}

	var spec sim.FlightPlanSpecifier
	spec.CoordinationTime.Set(sim.NewSimTime(t))
	return spec, remaining, true, nil
}

func (h *fpCoordTimeParser) GoType() reflect.Type { return fpSpecType }
func (h *fpCoordTimeParser) ConsumesClick() bool  { return false }

type fpFixPairParser struct{}

func (h *fpFixPairParser) Identifier() string { return "FP_FIX_PAIR" }

func (h *fpFixPairParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	entry, rest, ok := strings.Cut(field, "*")
	if !ok {
		return nil, text, false, nil
	}

	exit, flttp, _ := strings.Cut(rest, "*")

	var spec sim.FlightPlanSpecifier
	if entry != "" {
		spec.EntryFix.Set(entry)
	}
	if exit != "" {
		spec.ExitFix.Set(exit)
	}

	if len(flttp) > 0 {
		switch flttp {
		case "A":
			spec.TypeOfFlight.Set(av.FlightTypeArrival)
		case "P":
			spec.TypeOfFlight.Set(av.FlightTypeDeparture)
		case "E":
			spec.TypeOfFlight.Set(av.FlightTypeOverflight)
		default:
			return nil, text, true, ErrCommandFormat
		}
	}

	return spec, remaining, true, nil
}

func (h *fpFixPairParser) GoType() reflect.Type { return fpSpecType }
func (h *fpFixPairParser) ConsumesClick() bool  { return false }

type fpExitFixParser struct{}

func (h *fpExitFixParser) Identifier() string { return "FP_EXIT_FIX" }

func (h *fpExitFixParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" || len(field) != 4 || field[0] != '*' {
		return nil, text, false, nil
	}

	var spec sim.FlightPlanSpecifier
	spec.ExitFix.Set(field[1:])
	return spec, remaining, true, nil
}

func (h *fpExitFixParser) GoType() reflect.Type { return fpSpecType }
func (h *fpExitFixParser) ConsumesClick() bool  { return false }

type fpFlttypeParser struct{}

func (h *fpFlttypeParser) Identifier() string { return "FP_FLT_TYPE" }

func (h *fpFlttypeParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	var spec sim.FlightPlanSpecifier
	switch field {
	case "A":
		spec.TypeOfFlight.Set(av.FlightTypeArrival)
	case "P":
		spec.TypeOfFlight.Set(av.FlightTypeDeparture)
	case "E":
		spec.TypeOfFlight.Set(av.FlightTypeOverflight)
	default:
		return nil, text, false, nil
	}
	return spec, remaining, true, nil
}

func (h *fpFlttypeParser) GoType() reflect.Type { return fpSpecType }
func (h *fpFlttypeParser) ConsumesClick() bool  { return false }

type fpRulesParser struct{}

func (h *fpRulesParser) Identifier() string { return "FP_RULES" }

func (h *fpRulesParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	if !strings.HasPrefix(field, ".") {
		return nil, text, false, nil
	}

	var spec sim.FlightPlanSpecifier
	switch strings.TrimPrefix(field, ".") {
	case "V", "P":
		spec.Rules.Set(av.FlightRulesVFR)
	case "E", "":
		spec.Rules.Set(av.FlightRulesIFR)
	default:
		return nil, text, true, ErrIllegalValue
	}
	return spec, remaining, true, nil
}

func (h *fpRulesParser) GoType() reflect.Type { return fpSpecType }
func (h *fpRulesParser) ConsumesClick() bool  { return false }

type fpRNAVParser struct{}

func (h *fpRNAVParser) Identifier() string { return "FP_RNAV" }

func (h *fpRNAVParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "R" {
		var spec sim.FlightPlanSpecifier
		spec.RNAVToggle.Set(true)
		return spec, remaining, true, nil
	}
	return nil, text, false, nil
}

func (h *fpRNAVParser) GoType() reflect.Type { return fpSpecType }
func (h *fpRNAVParser) ConsumesClick() bool  { return false }

type fpVFRFixesParser struct{}

func (h *fpVFRFixesParser) Identifier() string { return "FP_VFR_FIXES" }

func (h *fpVFRFixesParser) Parse(sp *Scope, ctx *scope.Context, input *CommandInput, text string) (any, string, bool, error) {
	field, remaining := util.CutAtSpace(text)
	if field == "" {
		return nil, text, false, nil
	}

	var spec sim.FlightPlanSpecifier
	var entry, exit string
	var isIntermediate bool

	if dep, arr, ok := strings.Cut(field, "*"); ok {
		if len(dep) != 3 || len(arr) < 3 || len(arr) > 4 {
			return nil, text, false, nil
		}
		entry = dep
		isIntermediate = strings.HasSuffix(arr, "*")
		exit = strings.TrimSuffix(arr, "*")
	} else {
		if len(field) != 3 {
			return nil, text, false, nil
		}
		exit = field
	}

	// Validate exit fix is an airport (unless intermediate)
	if !isIntermediate {
		if _, ok := db.DB.LookupFAAAirport(av.FAAAirportCode(exit)); !ok {
			return nil, text, false, nil
		}
	}

	if entry != "" {
		spec.EntryFix.Set(entry)
	}
	spec.ExitFix.Set(exit)
	if isIntermediate {
		spec.ExitFixIsIntermediate.Set(true)
	}
	return spec, remaining, true, nil
}

func (h *fpVFRFixesParser) GoType() reflect.Type { return fpSpecType }
func (h *fpVFRFixesParser) ConsumesClick() bool  { return false }
