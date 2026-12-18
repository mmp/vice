// speech/stt/compare.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"slices"
	"strconv"
	"strings"

	av "github.com/mmp/vice/aviation"
)

// CommandsEquivalent checks if two decoder outputs are equivalent: they
// have the same number of messages (see SplitMessages), and each message
// is equivalent to the one in the same place in the other, considering
// altitude-aware flexibility for A/D/C commands. For example, "A40" and
// "D40" are equivalent if the aircraft is above 4000 ft.
func CommandsEquivalent(expected, actual string, aircraft map[string]Aircraft) bool {
	return slices.EqualFunc(SplitMessages(expected), SplitMessages(actual), func(e, a string) bool {
		return messageEquivalent(e, a, aircraft)
	})
}

// messageEquivalent checks if two messages of decoder outputs are
// equivalent.
func messageEquivalent(expected, actual string, aircraft map[string]Aircraft) bool {
	if expected == actual {
		return true
	}

	// Split into callsign and commands
	expectedParts := strings.Fields(expected)
	actualParts := strings.Fields(actual)

	if len(expectedParts) != len(actualParts) {
		return false
	}

	if len(expectedParts) == 0 {
		return true
	}

	// First part is callsign - must match exactly
	if expectedParts[0] != actualParts[0] {
		return false
	}

	callsign := expectedParts[0]

	// Find the aircraft for altitude context.
	// Strip /T suffix for lookup since aircraft map may have either form.
	rawCallsign := strings.TrimSuffix(callsign, "/T")
	var ac Aircraft
	var found bool
	for _, a := range aircraft {
		if strings.TrimSuffix(a.Callsign, "/T") == rawCallsign {
			ac = a
			found = true
			break
		}
	}

	// Compare each command
	for i := 1; i < len(expectedParts); i++ {
		if !commandEquivalent(expectedParts[i], actualParts[i], ac, found) {
			return false
		}
	}

	return true
}

// commandEquivalent checks if two individual commands are equivalent.
func commandEquivalent(expected, actual string, ac Aircraft, hasAircraftContext bool) bool {
	if expected == actual {
		return true
	}

	// Contact tower with and without an explicit frequency are the same
	// instruction (the sim looks up the tower frequency when it is absent).
	if (expected == "TO" || strings.HasPrefix(expected, "TO/")) &&
		(actual == "TO" || strings.HasPrefix(actual, "TO/")) {
		return true
	}

	// The simulator sends an aircraft that was cleared for an approach to
	// the tower when it is told to contact the next controller, so the two
	// commands are the same instruction for it. "on approach" is how older
	// test files name that state.
	if hasAircraftContext && (ac.State == stateClearedApproach || ac.State == "on approach") {
		isTower := func(cmd string) bool { return cmd == "TO" || strings.HasPrefix(cmd, "TO/") }
		if expected == "FC" && isTower(actual) || isTower(expected) && actual == "FC" {
			return true
		}
	}

	// A visual-approach clearance with and without the runway direction
	// letter is the same instruction: when the controller says just
	// "runway two two", the sim resolves the bare number to the unique
	// matching runway.
	if strings.HasPrefix(expected, "CVA") && strings.HasPrefix(actual, "CVA") {
		exp, act := av.RunwayID(expected[3:]), av.RunwayID(actual[3:])
		if p := exp.ParallelTransition(); p != "" && p == act+"B" {
			return true
		}
		if p := act.ParallelTransition(); p != "" && p == exp+"B" {
			return true
		}
	}

	// A clearance for the approach that the aircraft expects is the same
	// instruction with and without the approach named: "C" and "CI4R", or
	// "ALYNDI/C" and "ALYNDI/CI27".
	if hasAircraftContext {
		if id, ok := ac.CandidateApproaches[ac.AssignedApproach]; ok && id != "" {
			name := func(cmd string) string {
				if cmd == "C" {
					return "C" + id
				}
				if rest, ok := strings.CutSuffix(cmd, "/C"); ok {
					return rest + "/C" + id
				}
				return cmd
			}
			if name(expected) == name(actual) {
				return true
			}
		}
	}

	// A turn in the direction that the aircraft would turn anyway is the
	// same instruction as the heading alone: "R270" and "H270" for an
	// aircraft heading 250.
	if hasAircraftContext && ac.Heading != 0 {
		if h, ok := headingTurnEquivalent(expected, actual, ac.Heading); ok {
			return h
		}
	}

	// Check for A/D/C altitude command equivalence; then-sequenced forms
	// (TA/TD/TC) are compared the same way when both are sequenced.
	if hasAircraftContext && len(expected) > 2 && len(actual) > 2 &&
		expected[0] == 'T' && actual[0] == 'T' {
		expected, actual = expected[1:], actual[1:]
	}
	if hasAircraftContext && len(expected) > 1 && len(actual) > 1 {
		expType := expected[0]
		actType := actual[0]
		expAlt := expected[1:]
		actAlt := actual[1:]

		// Both must have the same altitude value
		if expAlt != actAlt {
			return false
		}

		// Check if they're altitude commands (A, D, or C followed by digits)
		if !isDigits(expAlt) {
			return false
		}

		alt, err := strconv.Atoi(expAlt)
		if err != nil {
			return false
		}
		altFeet := alt * 100

		// A and D are equivalent if aircraft is above target altitude
		if (expType == 'A' && actType == 'D') || (expType == 'D' && actType == 'A') {
			if ac.Altitude > altFeet {
				return true
			}
		}

		// A and C are equivalent if aircraft is below target altitude
		if (expType == 'A' && actType == 'C') || (expType == 'C' && actType == 'A') {
			if ac.Altitude < altFeet {
				return true
			}
		}
	}

	return false
}

// headingTurnEquivalent compares a heading command with a turn to the same
// heading, for an aircraft on the given heading. ok is false unless one is
// "H" and the other "L" or "R" with the same three digits; then equivalent
// reports whether the turn is the shorter way to the heading, which is the
// way the aircraft turns for "H".
func headingTurnEquivalent(expected, actual string, heading int) (equivalent, ok bool) {
	parse := func(cmd string) (byte, int, bool) {
		if len(cmd) != 4 || !strings.ContainsRune("HLR", rune(cmd[0])) || !isDigits(cmd[1:]) {
			return 0, 0, false
		}
		hdg, _ := strconv.Atoi(cmd[1:])
		return cmd[0], hdg, true
	}
	et, eh, eok := parse(expected)
	at, ah, aok := parse(actual)
	if !eok || !aok || eh != ah || et == at || et != 'H' && at != 'H' {
		return false, false
	}
	turn := at
	if turn == 'H' {
		turn = et
	}
	right := (eh - heading + 360) % 360 // degrees turning right
	if turn == 'R' {
		return right <= 180, true
	}
	return right >= 180, true
}
