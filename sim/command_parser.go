// sim/command_parser.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// Aircraft command dispatch

var ErrInvalidCommandSyntax = fmt.Errorf("invalid command syntax")

// parseNumber parses a number in a command. A number is always a string of
// digits: a sign is never part of one.
func parseNumber(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || !util.IsAllNumbers(s) {
		return 0, ErrInvalidCommandSyntax
	}
	return n, nil
}

// parseSpeedRestriction parses the speed restriction of a command. A sign
// before the speed is a change of speed (parseSpeedChange), not part of it.
func parseSpeedRestriction(s string) (*av.SpeedRestriction, error) {
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		return nil, ErrInvalidCommandSyntax
	}
	sr, err := av.ParseSpeedRestriction(s)
	if err != nil || sr.Range[0] < 0 || sr.Range[1] < 0 {
		return nil, ErrInvalidCommandSyntax
	}
	return sr, nil
}

// parseAltitudeRestriction parses the altitude restriction of a command,
// which gives altitudes in hundreds of feet, and returns it in feet.
func parseAltitudeRestriction(s string) (*av.AltitudeRestriction, error) {
	ar, err := av.ParseAltitudeRestriction(s)
	if err != nil || ar.Range[0] < 0 || ar.Range[1] < 0 {
		return nil, ErrInvalidCommandSyntax
	}
	ar.Range[0] *= 100
	if ar.Range[1] != av.MaxAltitude {
		ar.Range[1] *= 100
	}
	return ar, nil
}

// parseSpeedUntil parses the "until" specification from a speed command.
// Formats:
//   - "ROSLY" -> fix name
//   - "5DME"  -> 5 DME
//   - "6"     -> 6 mile final
//   - "FAF"   -> the final approach fix, which no fix is named
func parseSpeedUntil(untilStr string) *speech.SpeedUntil {
	untilStr = strings.ToUpper(untilStr)
	if untilStr == "FAF" {
		return &speech.SpeedUntil{FAF: true}
	}

	// Check for DME pattern: digits followed by DME
	if before, ok := strings.CutSuffix(untilStr, "DME"); ok {
		if n, err := parseNumber(before); err == nil && n > 0 {
			return &speech.SpeedUntil{DME: n}
		}
	}

	// Check for pure number (mile final)
	if n, err := parseNumber(untilStr); err == nil && n > 0 {
		return &speech.SpeedUntil{MileFinal: n}
	}

	// Otherwise it's a fix name
	return &speech.SpeedUntil{Fix: untilStr}
}

// parseSpeedChange parses a change of speed in knots, with its sign
// first: "-20" or "+20". (A sign after a speed makes it a floor or a
// ceiling.)
func parseSpeedChange(s string) (int, bool) {
	if len(s) < 2 || (s[0] != '+' && s[0] != '-') {
		return 0, false
	}
	n, err := parseNumber(s[1:])
	if err != nil || n == 0 || n > 100 {
		return 0, false
	}
	if s[0] == '-' {
		n = -n
	}
	return n, true
}

// parseCompoundSpeed parses a compound speed command string like
// "250+/UFIX1/210-/UFIX2/180+" into CompoundSpeedSegments.
// The input is the part after 'S' (e.g., "250+/UFIX1/210-/UFIX2/180+").
func parseCompoundSpeed(s string) ([]speech.CompoundSpeedSegment, error) {
	// Split on "/U" to get alternating speed/fix pairs.
	// First element is the first speed, then alternating fix+speed pairs.
	parts := strings.Split(s, "/U")
	if len(parts) < 2 {
		return nil, ErrInvalidCommandSyntax
	}

	var segments []speech.CompoundSpeedSegment

	// First part is just the first speed.
	sr, err := parseSpeedRestriction(parts[0])
	if err != nil {
		return nil, err
	}

	// For parts[1..n-1], each contains "FIX/SPEED" (the fix for the previous
	// segment's UntilFix, followed by the next speed after a "/").
	// The last part may be just "FIX/SPEED" or just "FIX" (if the last
	// segment has no further speed — but per the plan, the last segment is
	// always an open-ended speed).
	for i := 1; i < len(parts); i++ {
		fix, speedStr, hasSpeed := strings.Cut(parts[i], "/")
		if fix == "" {
			return nil, ErrInvalidCommandSyntax
		}

		// Close out the previous segment with this fix.
		segments = append(segments, speech.CompoundSpeedSegment{
			Speed:    sr,
			UntilFix: fix,
		})

		if hasSpeed {
			// Parse the next speed.
			sr, err = parseSpeedRestriction(speedStr)
			if err != nil {
				return nil, err
			}
		} else if i < len(parts)-1 {
			// Not the last part but no speed — invalid.
			return nil, ErrInvalidCommandSyntax
		} else {
			// Last part with no trailing speed — no final open-ended segment.
			return segments, nil
		}
	}

	// Add the final open-ended segment (no UntilFix).
	segments = append(segments, speech.CompoundSpeedSegment{
		Speed: sr,
	})

	return segments, nil
}

// parseHeading parses the heading of an H, L, or R command, which may be
// given "to join" with a /J suffix: "120" or "120/J".
// expediteTurnSuffix ends a heading, or a direct with a turn direction,
// whose turn the controller told the pilot to expedite: "expedite the
// right turn, heading three one zero" is R310/X.
const expediteTurnSuffix = "/X"

// cutExpeditedTurn returns the command without the suffix that expedites
// its turn, and whether it had the suffix.
func cutExpeditedTurn(command string) (string, bool) {
	base, ok := strings.CutSuffix(command, expediteTurnSuffix)
	if !ok || len(base) < 2 || !strings.ContainsRune("HLR", rune(base[0])) {
		return command, false
	}
	if _, _, err := parseHeading(base[1:]); err == nil {
		return base, true
	}
	if base[0] != 'H' && base[1] == 'D' && len(base) >= 5 && !strings.Contains(base, "/") {
		return base, true
	}
	return command, false
}

func parseHeading(spec string) (hdg int, toJoin bool, err error) {
	spec, toJoin = strings.CutSuffix(spec, "/J")
	hdg, err = parseNumber(spec)
	return
}

// parseWhenAbleDirect parses the argument of an H, L, or R command for a
// heading to fly until the pilot is able to proceed direct to a fix: the
// heading and a D, LD, or RD direct, as in "120/RDWAVEY".
func parseWhenAbleDirect(spec string) (hdg int, fix string, turn av.TurnDirection, ok bool) {
	h, direct, found := strings.Cut(spec, "/")
	if !found {
		return 0, "", av.TurnClosest, false
	}
	hdg, err := parseNumber(h)
	if err != nil {
		return 0, "", av.TurnClosest, false
	}
	turn = av.TurnClosest
	if rest, ok := strings.CutPrefix(direct, "LD"); ok {
		fix, turn = rest, av.TurnLeft
	} else if rest, ok := strings.CutPrefix(direct, "RD"); ok {
		fix, turn = rest, av.TurnRight
	} else if rest, ok := strings.CutPrefix(direct, "D"); ok {
		fix = rest
	}
	if len(fix) < 2 || strings.ContainsAny(fix, "/+-") {
		return 0, "", av.TurnClosest, false
	}
	return hdg, fix, turn, true
}

// parseAtAltitude parses the argument of an LV or RC command: an altitude
// in hundreds of feet, a slash, and the command to run there, as in
// "50/R010". It returns the altitude in feet.
func parseAtAltitude(spec string) (alt int, command string, err error) {
	a, command, ok := strings.Cut(spec, "/")
	if !ok || command == "" {
		return 0, "", ErrInvalidCommandSyntax
	}
	if alt, err = parseNumber(a); err != nil || alt < 1 || alt > 600 {
		return 0, "", ErrInvalidCommandSyntax
	}
	return 100 * alt, command, nil
}

// runAtAltitudeCommand runs an LV command, if leaving is set, or else an RC
// command, whose argument is spec: the command to run at the altitude is a
// heading, turn, or direct-to, a speed instruction, or a contact.
func (s *Sim) runAtAltitudeCommand(tcw TCW, callsign av.ADSBCallsign, spec string, leaving bool,
	delayReduction time.Duration) (speech.CommandIntent, error) {
	alt, command, err := parseAtAltitude(spec)
	if err != nil {
		return nil, err
	}
	switch {
	case isContactCommand(command):
		return s.ContactAtAltitude(tcw, callsign, alt, leaving, command, delayReduction)
	case command[0] == 'S' || command[0] == 'M':
		si, err := parseSpeedInstruction(command)
		if err != nil {
			return nil, err
		}
		return s.AssignSpeedAtAltitude(tcw, callsign, alt, leaving, si)
	default:
		li, err := parseLateralInstruction(command)
		if err != nil {
			return nil, err
		}
		return s.AssignLateralAtAltitude(tcw, callsign, alt, leaving, li, delayReduction)
	}
}

// parseSpeedInstruction parses a speed instruction written as the command
// that gives it alone: S and a speed, M and a Mach number, either with + or
// - for a limit, or S, SPUB, SMIN, or SMAX.
func parseSpeedInstruction(command string) (nav.SpeedInstruction, error) {
	if t, ok := map[string]speech.SpeedType{
		"S":    speech.SpeedCancel,
		"SPUB": speech.SpeedResumePublished,
		"SMIN": speech.SpeedSlowestPractical,
		"SMAX": speech.SpeedMaximumForward,
	}[command]; ok {
		return nav.SpeedInstruction{Type: t}, nil
	}
	var sr *av.SpeedRestriction
	var err error
	if spd, ok := strings.CutPrefix(command, "S"); ok {
		sr, err = parseSpeedRestriction(spd)
	} else if len(strings.TrimRight(command, "+-")) == 3 {
		sr, err = parseSpeedRestriction(command)
	} else {
		err = ErrInvalidCommandSyntax
	}
	if err != nil {
		return nav.SpeedInstruction{}, ErrInvalidCommandSyntax
	}
	return nav.SpeedInstruction{Restriction: sr}, nil
}

// parseLateralInstruction parses a heading, turn, or direct-to written as
// the command that gives it alone: H, L, or R and a heading; H alone for
// the present heading; L or R, a number of degrees, and D; T, a number of
// degrees, and L or R; or D, LD, or RD and a fix.
func parseLateralInstruction(cmd string) (nav.LateralInstruction, error) {
	if cmd == "H" {
		return nav.LateralInstruction{Present: true}, nil
	} else if len(cmd) < 2 {
		return nav.LateralInstruction{}, ErrInvalidCommandSyntax
	}
	degrees := func(spec string, turn av.TurnDirection) (nav.LateralInstruction, error) {
		deg, err := parseNumber(spec)
		if err != nil || deg < 1 {
			return nav.LateralInstruction{}, ErrInvalidCommandSyntax
		}
		return nav.LateralInstruction{Degrees: deg, Turn: turn}, nil
	}
	direct := func(fix string, turn av.TurnDirection) (nav.LateralInstruction, error) {
		if len(fix) < 3 || strings.ContainsAny(fix, "/+-") {
			return nav.LateralInstruction{}, ErrInvalidCommandSyntax
		}
		return nav.LateralInstruction{Fix: fix, Turn: turn}, nil
	}

	turns := map[byte]av.TurnDirection{'L': av.TurnLeft, 'R': av.TurnRight}
	switch letter, rest := cmd[0], cmd[1:]; letter {
	case 'D':
		return direct(rest, av.TurnClosest)
	case 'T':
		if turn, ok := turns[cmd[len(cmd)-1]]; ok {
			return degrees(rest[:len(rest)-1], turn)
		}
	case 'L', 'R':
		if fix, ok := strings.CutPrefix(rest, "D"); ok {
			return direct(fix, turns[letter])
		}
		if deg, ok := strings.CutSuffix(rest, "D"); ok {
			return degrees(deg, turns[letter])
		}
		if hdg, err := parseNumber(rest); err == nil {
			return nav.LateralInstruction{Heading: math.MagneticHeading(hdg), Turn: turns[letter]}, nil
		}
	case 'H':
		if hdg, err := parseNumber(rest); err == nil {
			return nav.LateralInstruction{Heading: math.MagneticHeading(hdg), Turn: av.TurnClosest}, nil
		}
	}
	return nav.LateralInstruction{}, ErrInvalidCommandSyntax
}

// parseWaitMinutes parses the optional minutes of a STBY or HFR command:
// how long the pilot waits. It returns 0 if none are given.
func parseWaitMinutes(arg string) (int, error) {
	if arg == "" {
		return 0, nil
	}
	minutes, err := parseNumber(arg)
	if err != nil || minutes < 1 || minutes > 120 {
		return 0, ErrInvalidCommandSyntax
	}
	return minutes, nil
}

// parseVFRAltitude parses the altitude of a VFR/A command: hundreds of feet,
// followed by "-" for "at or below". It returns the altitude in feet.
func parseVFRAltitude(spec string) (alt int, atOrBelow bool, err error) {
	spec, atOrBelow = strings.CutSuffix(spec, "-")
	alt, err = parseNumber(spec)
	if err != nil || alt < 1 || alt > 600 {
		return 0, false, ErrInvalidCommandSyntax
	}
	return 100 * alt, atOrBelow, nil
}

// parseInterceptRadial parses the argument of an intercept-radial command,
// "FIX/radial" or "FIX/radialO", and returns the fix, the radial, and whether
// it is to be flown outbound. Inbound is the default.
func parseInterceptRadial(command string) (string, int, bool, bool) {
	fix, spec, ok := strings.Cut(strings.ToUpper(command), "/")
	if !ok || fix == "" {
		return "", 0, false, false
	}

	outbound := false
	if rest, ok := strings.CutSuffix(spec, "O"); ok {
		spec, outbound = rest, true
	} else if rest, ok := strings.CutSuffix(spec, "I"); ok {
		spec = rest
	}

	radial, err := parseNumber(spec)
	if err != nil || radial < 1 || radial > 360 {
		return "", 0, false, false
	}

	return fix, radial, outbound, true
}

// parseHold parses a hold command string in the format "FIX/[option]/[option]"
// and returns the fix name and a controller-specified hold if options are present.
// Returns (fixName, nil, true) if no options are specified (use published hold).
// Returns (fixName, *Hold, true) if options are successfully parsed.
// Returns ("", nil, false) if parsing fails.
//
// Options may be:
// - L: left turns
// - R: right turns
// - xxNM: xx nautical mile legs
// - xxM: xx minute legs
// - Rxxx: inbound course on the xxx radial to the fix
//
// If options are specified, the Rxxx radial option is required.
// Multiple options of the same type result in an error.
func parseHold(command string) (string, *av.Hold, bool) {
	fix, opts, ok := strings.Cut(command, "/")
	fix = strings.ToUpper(fix)
	if strings.ContainsAny(fix, "+-") {
		// No fix name has a sign, so this is a malformed heading.
		return "", nil, false
	}
	if !ok {
		// No options, use published hold
		return fix, nil, true
	}

	// Controller-specified hold with defaults
	hold := av.Hold{Fix: fix}
	directionSet := false

	for opt := range strings.SplitSeq(opts, "/") {
		opt = strings.ToUpper(opt)

		switch {
		case opt == "L":
			if directionSet {
				// Redundantly specified
				return "", nil, false
			}
			hold.TurnDirection = av.TurnLeft
			directionSet = true

		case opt == "R":
			if directionSet {
				// Redundantly specified
				return "", nil, false
			}
			hold.TurnDirection = av.TurnRight
			directionSet = true

		case strings.HasSuffix(opt, "NM"):
			if hold.LegLengthNM != 0 || hold.LegMinutes != 0 {
				return "", nil, false
			}
			dist, err := strconv.ParseFloat(strings.TrimSuffix(opt, "NM"), 32)
			if err != nil || dist <= 0 {
				return "", nil, false
			}
			hold.LegLengthNM = float32(dist)

		case strings.HasSuffix(opt, "M") && !strings.HasSuffix(opt, "NM"):
			if hold.LegLengthNM != 0 || hold.LegMinutes != 0 {
				return "", nil, false
			}
			time, err := strconv.ParseFloat(strings.TrimSuffix(opt, "M"), 32)
			if err != nil || time <= 0 {
				return "", nil, false
			}
			hold.LegMinutes = float32(time)

		case strings.HasPrefix(opt, "R") && len(opt) > 1:
			if hold.InboundCourse != 0 {
				return "", nil, false
			}
			radial, err := parseNumber(opt[1:])
			if err != nil || radial <= 0 || radial > 360 {
				return "", nil, false
			}
			hold.InboundCourse = math.MagneticHeading(radial)

		default:
			return "", nil, false
		}
	}

	// Radial is required for controller-specified holds
	if hold.InboundCourse == 0 {
		return "", nil, false
	}
	if !directionSet {
		hold.TurnDirection = av.TurnRight
	}
	if hold.LegMinutes == 0 && hold.LegLengthNM == 0 {
		hold.LegMinutes = 1
	}

	return fix, &hold, true
}

// parseViaExceptAltitude parses the "A<alt>" argument of CVS and DVS: the
// "except maintain" altitude, in hundreds of feet.
func parseViaExceptAltitude(arg string) (*float32, error) {
	digits, ok := strings.CutPrefix(arg, "A")
	if !ok {
		return nil, ErrInvalidCommandSyntax
	}
	alt, err := parseNumber(digits)
	if err != nil || alt < 1 || alt > 600 {
		return nil, ErrInvalidCommandSyntax
	}
	feet := float32(100 * alt)
	return &feet, nil
}

// isContactCommand reports whether command is one that A(fix)/ can defer
// to the fix, and LV and RC to an altitude: TO, TO/(frequency), or FC.
func isContactCommand(command string) bool {
	if freq, ok := strings.CutPrefix(command, "TO/"); ok {
		_, err := parseNumber(freq)
		return err == nil
	}
	return command == "TO" || command == "FC"
}

// parseUncontrolledRelease parses what follows REL: the void time, if
// there is one, or @, the release time, and, after a slash, the void time.
func parseUncontrolledRelease(spec string) (UncontrolledRelease, error) {
	rel := UncontrolledRelease{At: noMinutesOrZulu, Void: noMinutesOrZulu}
	var err error
	if at, ok := strings.CutPrefix(spec, "@"); ok {
		at, void, slash := strings.Cut(at, "/")
		if at == "" || slash && void == "" {
			return rel, ErrInvalidCommandSyntax
		}
		if rel.At, err = parseMinutesOrZulu(at); err != nil {
			return rel, err
		}
		rel.Void, err = parseMinutesOrZulu(void)
		return rel, err
	}
	rel.Void, err = parseMinutesOrZulu(spec)
	return rel, err
}

// parseMinutesOrZulu parses a time in a command: a number of minutes, or a
// UTC time, HHMM and Z. An empty string gives no time.
func parseMinutesOrZulu(s string) (MinutesOrZulu, error) {
	if hhmm, ok := strings.CutSuffix(s, "Z"); ok {
		z, err := parseNumber(hhmm)
		if err != nil || len(hhmm) != 4 || z/100 > 23 || z%100 > 59 {
			return noMinutesOrZulu, ErrInvalidCommandSyntax
		}
		return MinutesOrZulu{Zulu: z}, nil
	} else if s != "" {
		m, err := parseNumber(s)
		if err != nil || m < 1 || m > 60 {
			return noMinutesOrZulu, ErrInvalidCommandSyntax
		}
		return MinutesOrZulu{Minutes: m, Zulu: -1}, nil
	}
	return noMinutesOrZulu, nil
}

// parseDescendVia parses the arguments of DVS, each at most once: A and the
// "except maintain" altitude in hundreds of feet, R and the runway of the
// STAR's runway transition, or L and the direction of landing that names
// it: N, S, E, or W.
func parseDescendVia(args string) (alt *float32, runway av.RunwayID, landing string, err error) {
	for arg := range strings.SplitSeq(args, "/") {
		switch {
		case strings.HasPrefix(arg, "A") && alt == nil:
			if alt, err = parseViaExceptAltitude(arg); err != nil {
				return nil, "", "", err
			}
		case strings.HasPrefix(arg, "R") && len(arg) > 1 && runway == "" && landing == "":
			var ok bool
			if runway, ok = av.ParseRunwayID(arg[1:]); !ok {
				return nil, "", "", ErrInvalidCommandSyntax
			}
		case len(arg) == 2 && arg[0] == 'L' && runway == "" && landing == "":
			var ok bool
			if landing, ok = landingDirections[arg[1]]; !ok {
				return nil, "", "", ErrInvalidCommandSyntax
			}
		default:
			return nil, "", "", ErrInvalidCommandSyntax
		}
	}
	return alt, runway, landing, nil
}

// landingDirections names the directions of landing of DVS/L.
var landingDirections = map[byte]string{'N': "north", 'S': "south", 'E': "east", 'W': "west"}

// parseTrafficAltitude parses the altitude of a traffic call: hundreds of
// feet MSL, hundreds of feet above or below the aircraft called with a
// sign first ("+10", "-5"), or "UNK".
func parseTrafficAltitude(s string) (TrafficAltitude, error) {
	if s == "UNK" {
		return TrafficAltitude{Unknown: true}, nil
	}
	sign := 1
	digits := s
	if rest, ok := strings.CutPrefix(s, "+"); ok {
		digits = rest
	} else if rest, ok := strings.CutPrefix(s, "-"); ok {
		digits, sign = rest, -1
	}
	alt, err := parseNumber(digits)
	if err != nil {
		return TrafficAltitude{}, err
	}
	return TrafficAltitude{Feet: sign * 100 * alt, Relative: digits != s}, nil
}

// parseOclockMiles parses the "oclock/miles" arguments of a position call
// like AP/3/5.
func parseOclockMiles(s string) (oclock, miles int, err error) {
	clockstr, milesstr, ok := strings.Cut(s, "/")
	if !ok {
		return 0, 0, ErrInvalidCommandSyntax
	}
	oclock, err = parseNumber(clockstr)
	if err != nil || oclock < 1 || oclock > 12 {
		return 0, 0, ErrInvalidCommandSyntax
	}
	miles, err = parseNumber(milesstr)
	if err != nil || miles < 1 || miles > 50 {
		return 0, 0, ErrInvalidCommandSyntax
	}
	return oclock, miles, nil
}

// isAltitudeAssignment reports whether command is A###, C###, or D###, which
// all assign an altitude.
func isAltitudeAssignment(command string) bool {
	return len(command) > 1 && strings.ContainsRune("ACD", rune(command[0])) && util.IsAllNumbers(command[1:])
}

// assignedAltitude returns the altitude in feet that an altitude assignment
// (isAltitudeAssignment) gives.
func assignedAltitude(command string) (int, error) {
	alt, err := parseNumber(command[1:])
	if err != nil {
		return 0, err
	}
	if alt > 600 && (alt%100 == 0) {
		// Sometimes STT transcript interpretation forgets altitudes are in 100s...
		alt /= 100
	}
	return 100 * alt, nil
}

// parseApproachClearance parses a command that clears the aircraft for an
// approach: CVA and a runway for a visual, the runway that visualRunway
// gives if it is left out; CSI and the approach, or the expected one,
// for a straight-in; or C and the approach, the expected one if it is left
// out. In place of the approach, RWY and a runway leaves the approach to the
// pilot. Each may end with /LAHSO and a runway. It returns the approach as
// ClearedApproach takes it.
func (s *Sim) parseApproachClearance(command string) (approach string, straightIn bool, ok bool) {
	rest, isC := strings.CutPrefix(command, "C")
	if !isC || isAltitudeAssignment(command) {
		return "", false, false
	}
	var lahso string
	if i := strings.Index(rest, "/LAHSO"); i >= 0 {
		rest, lahso = rest[:i], rest[i:]
	}
	// The other commands that start with C. An approach id never has a "/",
	// so a crossing restriction at a fix whose name starts with SI, VA, or
	// DME is not a clearance.
	if rest == "AC" || rest == "WT" || rest == "VS" || rest == "ALLSIGN" || strings.Contains(rest, "/") {
		return "", false, false
	}
	if id, ok := strings.CutPrefix(rest, "VA"); ok {
		return "_VIS" + id + lahso, true, true
	}
	if spec, ok := strings.CutPrefix(rest, "DME"); ok && spec != "" {
		return "", false, false
	}
	if appr, ok := strings.CutPrefix(rest, "SI"); ok && (appr == "" || !util.IsAllNumbers(appr)) {
		return appr + lahso, true, true
	}
	// CT is a contact command for an existing controller, otherwise the
	// clearance for an approach whose id starts with T.
	if tcp, ok := strings.CutPrefix(rest, "T"); ok && tcp != "" {
		if _, ok := s.State.Controllers[TCP(tcp)]; ok {
			return "", false, false
		}
	}
	return rest + lahso, false, true
}

// runOneControlCommand executes a single control command for an aircraft.
// Returns the intent generated by the command (if any) for batching.
// delayReduction, the time since the pilot heard the command, is subtracted
// from the pilot's delay in acting on it, floored at zero.
func (s *Sim) runOneControlCommand(tcw TCW, callsign av.ADSBCallsign, command string, delayReduction time.Duration) (speech.CommandIntent, error) {
	if len(command) == 0 {
		return nil, ErrInvalidCommandSyntax
	}
	// An expedited turn starts as soon as one that is to be made
	// immediately.
	if base, ok := cutExpeditedTurn(command); ok {
		command, delayReduction = base, delayReduction+immediateDelayReduction
	}

	if isAltitudeAssignment(command) {
		alt, err := assignedAltitude(command)
		if err != nil {
			return nil, err
		}
		return s.AssignAltitude(tcw, callsign, alt, false, delayReduction)
	}
	// A T ahead of it says that the altitude follows the speed before it
	// in the transmission: TD60/PD.
	pd, afterSpeed := strings.CutPrefix(command, "T")
	if assignment, after, ok := strings.Cut(pd, "/PD"); ok && isAltitudeAssignment(assignment) {
		alt, err := assignedAltitude(assignment)
		if err != nil {
			return nil, err
		}
		var from int
		if after != "" {
			hundreds, err := parseNumber(after)
			if err != nil || hundreds < 1 || hundreds > 600 {
				return nil, ErrInvalidCommandSyntax
			}
			from = 100 * hundreds
		}
		return s.AssignAltitudeAtDiscretion(tcw, callsign, alt, from, afterSpeed, delayReduction)
	}

	switch command[0] {
	case 'A':
		if command == "APPROVED" {
			return s.ApproveVisualSeparation(tcw, callsign)
		} else if command == "AGAIN" {
			// AGAIN is handled specially in RunControlCommands for TTS synthesis
			return nil, nil
		} else if command == "AP" {
			return s.AirportInSightInquiry(tcw, callsign)
		} else if remainder, ok := strings.CutPrefix(command, "AP/"); ok {
			oclock, miles, err := parseOclockMiles(remainder)
			if err != nil {
				return nil, err
			}
			return s.AirportAdvisory(tcw, callsign, oclock, miles)
		} else if letter, ok := strings.CutPrefix(command, "ATIS/"); ok {
			return s.ATISCommand(tcw, callsign, letter)
		} else if fix, contact, ok := strings.Cut(command[1:], "/"); ok && fix != "" && isContactCommand(contact) {
			return s.ContactAtFix(tcw, callsign, strings.ToUpper(fix), contact)
		} else {
			components := strings.Split(command, "/")
			if len(components) != 2 || len(components[1]) == 0 {
				return nil, ErrInvalidCommandSyntax
			}

			fix := strings.ToUpper(components[0][1:])
			switch components[1][0] {
			case 'C':
				rest, straightIn := strings.CutPrefix(components[1][1:], "SI")
				if alt, err := parseNumber(rest); err == nil {
					return s.AfterFixAltitude(tcw, callsign, fix, alt*100)
				}
				return s.AtFixCleared(tcw, callsign, fix, rest, straightIn)
			case 'D':
				alt, err := parseNumber(components[1][1:])
				if err != nil {
					return nil, err
				}
				return s.AfterFixAltitude(tcw, callsign, fix, alt*100)
			case 'I':
				return s.AtFixIntercept(tcw, callsign, fix)
			case 'S':
				sr, err := parseSpeedRestriction(components[1][1:])
				if err != nil {
					return nil, err
				}
				return s.AfterFixSpeed(tcw, callsign, fix, sr)
			default:
				return nil, ErrInvalidCommandSyntax
			}
		}

	case 'C':
		if command == "CALLSIGN" {
			return s.SayCallsign(tcw, callsign)
		}
		if approach, straightIn, ok := s.parseApproachClearance(command); ok {
			return s.ClearedApproach(tcw, callsign, approach, straightIn, delayReduction)
		}
		if command == "CAC" {
			return s.CancelApproachClearance(tcw, callsign)
		} else if command == "CWT" {
			return s.CautionWakeTurbulence(tcw, callsign)
		} else if command == "CVS" {
			return s.ClimbViaSID(tcw, callsign, nil, delayReduction)
		} else if arg, ok := strings.CutPrefix(command, "CVS/"); ok {
			alt, err := parseViaExceptAltitude(arg)
			if err != nil {
				return nil, err
			}
			return s.ClimbViaSID(tcw, callsign, alt, delayReduction)
		} else if components := strings.Split(command, "/"); len(components) > 1 {
			var ar *av.AltitudeRestriction
			var sr *av.SpeedRestriction
			dist := float32(-1)
			var dir math.CardinalOrdinalDirection
			for _, cmd := range components[1:] {
				var err error
				switch {
				case cmd == "":
					err = ErrInvalidCommandSyntax
				case cmd[0] == 'A' && len(cmd) > 1:
					ar, err = parseAltitudeRestriction(cmd[1:])
				case cmd[0] == 'S':
					sr, err = parseSpeedRestriction(cmd[1:])
				case cmd[0] == 'M':
					sr, err = parseSpeedRestriction(cmd)
				default:
					var d int
					d, dir, err = av.ParseDistanceDirection(cmd)
					dist = float32(d)
				}
				if err != nil {
					return nil, ErrInvalidCommandSyntax
				}
			}

			// DME and a number is a distance on the DME. Anything else is a
			// fix, even one whose name starts with DME.
			fix := components[0][1:]
			if dme, ok := strings.CutPrefix(fix, "DME"); ok {
				if d, err := parseNumber(dme); err == nil {
					if dist >= 0 || (ar == nil && sr == nil) {
						return nil, ErrInvalidCommandSyntax
					}
					return s.CrossDMEAt(tcw, callsign, float32(d), ar, sr)
				}
			}
			if dist >= 0 {
				return s.CrossDistanceFromFixAt(tcw, callsign, fix, dist, dir, ar, sr)
			}
			return s.CrossFixAt(tcw, callsign, fix, ar, sr)
		} else if tcp, ok := strings.CutPrefix(command, "CT"); ok {
			// parseApproachClearance takes CT followed by anything but a
			// controller as an approach clearance.
			return s.ContactController(tcw, callsign, TCP(tcp), delayReduction)
		}
		return nil, ErrInvalidCommandSyntax

	case 'D':
		if command == "DVS" {
			return s.DescendViaSTAR(tcw, callsign, nil, "", "", delayReduction)
		} else if args, ok := strings.CutPrefix(command, "DVS/"); ok {
			alt, runway, landing, err := parseDescendVia(args)
			if err != nil {
				return nil, err
			}
			return s.DescendViaSTAR(tcw, callsign, alt, runway, landing, delayReduction)
		} else if components := strings.Split(command, "/"); len(components) > 1 && len(components[1]) > 1 {
			fix := components[0][1:]

			switch components[1][0] {
			case 'D':
				return s.DepartFixDirect(tcw, callsign, fix, components[1][1:])
			case 'H':
				hdg, err := parseNumber(components[1][1:])
				if err != nil {
					return nil, err
				}
				return s.DepartFixHeading(tcw, callsign, fix, hdg)
			default:
				return nil, ErrInvalidCommandSyntax
			}
		} else if len(command) >= 4 && len(command) <= 6 {
			return s.DirectFix(tcw, callsign, command[1:], av.TurnClosest, delayReduction)
		} else {
			return nil, ErrInvalidCommandSyntax
		}

	case 'E':
		if len(command) > 1 && s.hasApproach(callsign, command[1:]) {
			// An approach named like an expedite command, such as KLNS's
			// D26, is still an approach to expect.
			return s.ExpectApproach(tcw, callsign, command[1:])
		}
		if command == "ED" {
			return s.ExpediteDescent(tcw, callsign)
		} else if a, ok := strings.CutPrefix(command, "ED"); ok && len(a) > 0 {
			alt, err := parseNumber(a)
			if err == nil {
				return s.ExpediteDescentThrough(tcw, callsign, float32(alt*100))
			}
			// Fall through to expect-approach parsing below
		}
		if command == "EC" {
			return s.ExpediteClimb(tcw, callsign)
		} else if a, ok := strings.CutPrefix(command, "EC"); ok && len(a) > 0 {
			alt, err := parseNumber(a)
			if err == nil {
				return s.ExpediteClimbThrough(tcw, callsign, float32(alt*100))
			}
			// Fall through
		}
		if id, ok := strings.CutPrefix(command, "EVA"); ok { // Expect visual
			return s.ExpectApproach(tcw, callsign, "_VIS"+id)
		} else if fix, ok := strings.CutPrefix(command, "EXPDIR"); ok && len(fix) > 0 {
			return s.ExpectDirect(tcw, callsign, fix)
		} else if proc, fix, slash := strings.Cut(command, "/"); proc == "ERSID" || proc == "ERSTAR" {
			if slash && fix == "" {
				return nil, ErrInvalidCommandSyntax
			}
			return s.ExpectToResume(tcw, callsign, proc == "ERSID", fix)
		} else if len(command) > 1 {
			return s.ExpectApproach(tcw, callsign, command[1:])
		} else if command == "E" {
			// Bare "E" re-issues expect for the already-assigned approach
			if ac, ok := s.Aircraft[callsign]; ok && ac.Nav.Approach.AssignedId != "" {
				return s.ExpectApproach(tcw, callsign, ac.Nav.Approach.AssignedId)
			}
			return speech.MakeUnableIntent("unable. We haven't been told to expect an approach"), nil
		} else {
			return nil, ErrInvalidCommandSyntax
		}

	case 'F':
		if command == "FC" {
			return s.ChangeFrequency(tcw, callsign, delayReduction)
		} else {
			return nil, ErrInvalidCommandSyntax
		}

	case 'G':
		if command == "GA" {
			if err := s.GoAhead(tcw, callsign); err != nil {
				return nil, err
			}
			return nil, nil // GoAhead returns no intent
		} else if command == "GOA" {
			return s.GoAround(tcw, callsign)
		} else if command == "GRD" {
			return s.GoodRateDescent(tcw, callsign)
		} else if command == "GRC" {
			return s.GoodRateClimb(tcw, callsign)
		} else if a, ok := strings.CutPrefix(command, "GR"); ok && len(a) > 0 {
			alt, err := parseNumber(a)
			if err != nil {
				return nil, err
			}
			return s.GoodRateThrough(tcw, callsign, float32(alt*100))
		} else {
			return nil, ErrInvalidCommandSyntax
		}

	case 'H':
		if arg, ok := strings.CutPrefix(command, "HFR"); ok {
			minutes, err := parseWaitMinutes(arg)
			if err != nil {
				return nil, err
			}
			return s.HoldDepartureForRelease(tcw, callsign, minutes)
		} else if len(command) == 1 {
			// Present heading
			return s.AssignHeading(&HeadingArgs{
				TCW:            tcw,
				ADSBCallsign:   callsign,
				Present:        true,
				DelayReduction: delayReduction,
			})
		} else if command == "HRWY" {
			return s.AssignHeading(&HeadingArgs{
				TCW:            tcw,
				ADSBCallsign:   callsign,
				Runway:         true,
				DelayReduction: delayReduction,
			})
		} else if hdg, fix, turn, ok := parseWhenAbleDirect(command[1:]); ok {
			return s.DirectFixWhenAble(tcw, callsign, hdg, av.TurnClosest, fix, turn, delayReduction)
		} else if hdg, toJoin, err := parseHeading(command[1:]); err == nil {
			// Fly heading xxx
			return s.AssignHeading(&HeadingArgs{
				TCW:            tcw,
				ADSBCallsign:   callsign,
				Heading:        hdg,
				Turn:           av.TurnClosest,
				ToJoin:         toJoin,
				DelayReduction: delayReduction,
			})
		} else {
			// Hold at fix (published or controller-specified)
			if fix, hold, ok := parseHold(command[1:]); !ok {
				return nil, ErrInvalidCommandSyntax
			} else {
				return s.HoldAtFix(tcw, callsign, fix, hold)
			}
		}

	case 'I':
		if len(command) == 1 {
			return s.InterceptApproach(tcw, callsign)
		} else if command == "ID" {
			return s.Ident(tcw, callsign, delayReduction)
		} else if fix, radial, outbound, ok := parseInterceptRadial(command[1:]); ok {
			return s.InterceptRadial(tcw, callsign, fix, radial, outbound, delayReduction)
		} else if !strings.Contains(command, "/") {
			return s.InterceptNamedApproach(tcw, callsign, command[1:])
		} else {
			return nil, ErrInvalidCommandSyntax
		}

	case 'J':
		if len(command) == 1 {
			return nil, ErrInvalidCommandSyntax
		}
		return s.JoinAirway(tcw, callsign, command[1:], delayReduction)

	case 'L':
		if spec, ok := strings.CutPrefix(command, "LV"); ok {
			return s.runAtAltitudeCommand(tcw, callsign, spec, true, delayReduction)
		} else if hdg, fix, turn, ok := parseWhenAbleDirect(command[1:]); ok {
			return s.DirectFixWhenAble(tcw, callsign, hdg, av.TurnLeft, fix, turn, delayReduction)
		} else if len(command) >= 5 && command[1] == 'D' {
			return s.DirectFix(tcw, callsign, command[2:], av.TurnLeft, delayReduction)
		} else if l := len(command); l > 2 && command[l-1] == 'D' {
			deg, err := parseNumber(command[1 : l-1])
			if err != nil {
				return nil, err
			}
			return s.AssignHeading(&HeadingArgs{
				TCW:            tcw,
				ADSBCallsign:   callsign,
				LeftDegrees:    deg,
				DelayReduction: delayReduction,
			})
		} else {
			hdg, toJoin, err := parseHeading(command[1:])
			if err != nil {
				return nil, err
			}
			return s.AssignHeading(&HeadingArgs{
				TCW:            tcw,
				ADSBCallsign:   callsign,
				Heading:        hdg,
				Turn:           av.TurnLeft,
				ToJoin:         toJoin,
				DelayReduction: delayReduction,
			})
		}
	case 'M': // Mach number: M78, M78+ (or greater), M78- (or less)
		sr, err := parseSpeedRestriction(command)
		if err != nil || len(strings.TrimRight(command, "+-")) != 3 {
			return nil, ErrInvalidCommandSyntax
		}
		return s.AssignSpeed(tcw, callsign, sr, false)

	case 'P':
		if command == "POC" {
			return s.ProceedOnCourse(tcw, callsign)
		}
		return nil, ErrInvalidCommandSyntax

	case 'R':
		if rwy, ok := strings.CutPrefix(command, "RWY"); ok && rwy != "" {
			return s.ExpectRunway(tcw, callsign, av.RunwayID(rwy))
		} else if spec, ok := strings.CutPrefix(command, "REL"); ok {
			rel, err := parseUncontrolledRelease(spec)
			if err != nil {
				return nil, err
			}
			return s.ReleaseForDeparture(tcw, callsign, rel)
		} else if command == "REPCIFR" {
			return s.ReportIFRCancellation(tcw, callsign)
		} else if command == "RON" {
			return s.ResumeOwnNavigation(tcw, callsign)
		} else if command == "RSID" {
			return s.ResumeSID(tcw, callsign, delayReduction)
		} else if command == "RSTAR" {
			return s.ResumeSTAR(tcw, callsign, delayReduction)
		} else if command == "RST" {
			return s.RadarServicesTerminated(tcw, callsign, delayReduction)
		} else if command == "REPEST" {
			return s.ReportEstablished(tcw, callsign)
		} else if command == "ROGER" {
			return s.Acknowledge(tcw, callsign)
		} else if spec, ok := strings.CutPrefix(command, "RC"); ok {
			return s.runAtAltitudeCommand(tcw, callsign, spec, false, delayReduction)
		} else if hdg, fix, turn, ok := parseWhenAbleDirect(command[1:]); ok {
			return s.DirectFixWhenAble(tcw, callsign, hdg, av.TurnRight, fix, turn, delayReduction)
		} else if command == "RP" {
			return s.ReportingPointAdvisory(tcw, callsign, "", 0, 0)
		} else if remainder, ok := strings.CutPrefix(command, "RP/"); ok {
			// RP/id, RP/oclock/miles, or RP/oclock/miles/id.
			parts := strings.Split(remainder, "/")
			if len(parts) > 3 {
				return nil, ErrInvalidCommandSyntax
			}
			var id string
			var oclock, miles int
			if len(parts) != 2 {
				if id = parts[len(parts)-1]; id == "" {
					return nil, ErrInvalidCommandSyntax
				}
			}
			if len(parts) > 1 {
				var err error
				oclock, miles, err = parseOclockMiles(parts[0] + "/" + parts[1])
				if err != nil {
					return nil, err
				}
			}
			return s.ReportingPointAdvisory(tcw, callsign, id, oclock, miles)
		} else if len(command) >= 5 && command[1] == 'D' {
			return s.DirectFix(tcw, callsign, command[2:], av.TurnRight, delayReduction)
		} else if l := len(command); l > 2 && command[l-1] == 'D' {
			deg, err := parseNumber(command[1 : l-1])
			if err != nil {
				return nil, err
			}
			return s.AssignHeading(&HeadingArgs{
				TCW:            tcw,
				ADSBCallsign:   callsign,
				RightDegrees:   deg,
				DelayReduction: delayReduction,
			})
		} else {
			hdg, toJoin, err := parseHeading(command[1:])
			if err != nil {
				return nil, err
			}
			return s.AssignHeading(&HeadingArgs{
				TCW:            tcw,
				ADSBCallsign:   callsign,
				Heading:        hdg,
				Turn:           av.TurnRight,
				ToJoin:         toJoin,
				DelayReduction: delayReduction,
			})
		}

	case 'S':
		if len(command) == 1 {
			return s.AssignSpeed(tcw, callsign, nil, false)
		} else if command == "SPRES" {
			return s.MaintainPresentSpeed(tcw, callsign)
		} else if command == "SPUB" {
			return s.ResumePublishedSpeed(tcw, callsign)
		} else if delta, ok := parseSpeedChange(command[1:]); ok {
			return s.AssignSpeedChange(tcw, callsign, delta, false)
		} else if command == "SMIN" {
			return s.MaintainSlowestPractical(tcw, callsign)
		} else if command == "SMAX" {
			return s.MaintainMaximumForward(tcw, callsign)
		} else if command == "SS" {
			return s.SaySpeed(tcw, callsign)
		} else if command == "SI" {
			return s.SayIndicatedSpeed(tcw, callsign)
		} else if command == "SM" {
			return s.SayMach(tcw, callsign)
		} else if arg, ok := strings.CutPrefix(command, "STBY"); ok {
			minutes, err := parseWaitMinutes(arg)
			if err != nil {
				return nil, err
			}
			return s.Standby(tcw, callsign, minutes)
		} else if command == "SQS" {
			return s.ChangeTransponderMode(tcw, callsign, av.TransponderModeStandby, delayReduction)
		} else if command == "SQA" {
			return s.ChangeTransponderMode(tcw, callsign, av.TransponderModeAltitude, delayReduction)
		} else if command == "SQON" {
			return s.ChangeTransponderMode(tcw, callsign, av.TransponderModeOn, delayReduction)
		} else if len(command) == 6 && command[:2] == "SQ" {
			sq, err := av.ParseSquawk(command[2:])
			if err != nil {
				return nil, err
			}
			return s.ChangeSquawk(tcw, callsign, sq, delayReduction)
		} else if command == "SH" {
			return s.SayHeading(tcw, callsign)
		} else if command == "SA" {
			return s.SayAltitude(tcw, callsign)
		} else if command == "SAC" {
			return s.SayAircraftType(tcw, callsign)
		} else if command == "SAYAPP" {
			return s.SayApproachRequest(tcw, callsign)
		} else if command == "SAYAGAIN/CALLSIGN" {
			return s.AskWhetherAddressed(tcw, callsign)
		} else if what, ok := strings.CutPrefix(command, "SAYAGAIN/"); ok {
			return sayAgainIntent(what)
		} else if speedStr, untilStr, ok := strings.Cut(command[1:], "/U"); ok {
			// Check for compound format: S250/UFIX1/210/UFIX2/180
			// After the first Cut on "/U", if untilStr contains another "/",
			// it's compound. This works because current single speed-until
			// specs (fix names, numbers, NdME) never contain "/".
			if strings.Contains(untilStr, "/") {
				segments, err := parseCompoundSpeed(command[1:])
				if err != nil {
					return nil, err
				}
				return s.AssignCompoundSpeed(tcw, callsign, segments)
			}
			sr, err := parseSpeedRestriction(speedStr)
			if err != nil {
				return nil, err
			}
			until := parseSpeedUntil(untilStr)
			return s.AssignSpeedUntil(tcw, callsign, sr, until)
		} else {
			sr, err := parseSpeedRestriction(command[1:])
			if err != nil {
				return nil, err
			}
			return s.AssignSpeed(tcw, callsign, sr, false)
		}

	case 'T':
		if command == "TRAFFIC" {
			return s.TrafficInSightInquiry(tcw, callsign)
		} else if command == "TRAFFIC/INSIGHT" {
			return s.TrafficHasYouInSight(tcw, callsign)
		} else if command == "TRAFFIC/NOMORE" {
			return s.TrafficNoFactor(tcw, callsign)
		} else if trafficSpec, ok := strings.CutPrefix(command, "TRAFFIC/"); ok {
			// Parse the command: TRAFFIC/oclock/miles/altitude
			// Altitude may be the literal "UNK" if the controller said
			// "altitude unknown".
			args := strings.Split(trafficSpec, "/")
			if len(args) != 3 {
				return nil, ErrInvalidCommandSyntax
			}

			oclock, err := parseNumber(args[0])
			if err != nil || oclock < 1 || oclock > 12 {
				return nil, ErrInvalidCommandSyntax
			}

			miles, err := parseNumber(args[1])
			if err != nil || miles < 1 {
				return nil, ErrInvalidCommandSyntax
			}

			alt, err := parseTrafficAltitude(args[2])
			if err != nil {
				return nil, err
			}
			return s.TrafficAdvisory(tcw, callsign, oclock, miles, alt)
		} else if command == "TO" {
			return s.ContactTower(tcw, callsign, av.Frequency(0), delayReduction)
		} else if f, ok := strings.CutPrefix(command, "TO/"); ok {
			var freq av.Frequency
			if n, err := parseNumber(f); err == nil {
				freq = av.Frequency(n)
			}
			return s.ContactTower(tcw, callsign, freq, delayReduction)
		} else if n := len(command); n > 2 {
			if deg, err := parseNumber(command[1 : n-1]); err == nil {
				if command[n-1] == 'L' {
					return s.AssignHeading(&HeadingArgs{
						TCW:            tcw,
						ADSBCallsign:   callsign,
						LeftDegrees:    deg,
						DelayReduction: delayReduction,
					})
				} else if command[n-1] == 'R' {
					return s.AssignHeading(&HeadingArgs{
						TCW:            tcw,
						ADSBCallsign:   callsign,
						RightDegrees:   deg,
						DelayReduction: delayReduction,
					})
				}
			}

			switch command[:2] {
			case "TS":
				if delta, ok := parseSpeedChange(command[2:]); ok {
					return s.AssignSpeedChange(tcw, callsign, delta, true)
				}
				sr, err := parseSpeedRestriction(command[2:])
				if err != nil {
					return nil, err
				}
				return s.AssignSpeed(tcw, callsign, sr, true)
			case "TM":
				sr, err := parseSpeedRestriction(command[1:])
				if err != nil {
					return nil, err
				}
				return s.AssignSpeed(tcw, callsign, sr, true)
			case "TA", "TC", "TD":
				alt, err := parseNumber(command[2:])
				if err != nil {
					return nil, err
				}
				return s.AssignAltitude(tcw, callsign, 100*alt, true, delayReduction)

			default:
				return nil, ErrInvalidCommandSyntax
			}
		} else {
			return nil, ErrInvalidCommandSyntax
		}

	case 'U':
		if command == "UP" {
			// Alone, UP is answered in RunControlCommands. With other
			// instructions, the readback of those answers it.
			return nil, nil
		} else if command == "UN" {
			return nil, s.UnableAircraft(tcw, callsign, delayReduction)
		}
		return nil, ErrInvalidCommandSyntax

	case 'V':
		if command == "VISSEP" {
			return s.MaintainVisualSeparation(tcw, callsign)
		} else if command == "VFR" {
			return s.MaintainVFR(tcw, callsign, 0, false, delayReduction)
		} else if command == "VFR/A" {
			return s.AltitudeOurDiscretion(tcw, callsign)
		} else if spec, ok := strings.CutPrefix(command, "VFR/A"); ok {
			alt, atOrBelow, err := parseVFRAltitude(spec)
			if err != nil {
				return nil, err
			}
			return s.MaintainVFR(tcw, callsign, alt, atOrBelow, delayReduction)
		}
		return nil, ErrInvalidCommandSyntax

	case 'X':
		s.DeleteAircraft(tcw, callsign)
		return nil, nil // DeleteAircraft returns no intent

	default:
		return nil, ErrInvalidCommandSyntax
	}
}
