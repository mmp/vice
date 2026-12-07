// aviation/holds.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"fmt"

	"github.com/mmp/vice/math"
)

///////////////////////////////////////////////////////////////////////////
// Hold

// TurnDirection specifies the direction of a turn.
type TurnDirection math.TurnDirection

const (
	TurnClosest TurnDirection = TurnDirection(math.TurnClosest) // default: turn the shortest direction
	TurnLeft    TurnDirection = TurnDirection(math.TurnLeft)
	TurnRight   TurnDirection = TurnDirection(math.TurnRight)
)

func (t TurnDirection) String() string {
	return []string{"closest", "left", "right"}[int(t)]
}

// Hold represents a charted holding pattern from CIFP or HPF
type Hold struct {
	Fix             string               // Fix identifier where hold is located
	InboundCourse   math.MagneticHeading // Inbound magnetic course to the fix
	TurnDirection   TurnDirection
	LegLengthNM     float32 // Distance-based leg length (nautical miles), 0 if time-based
	LegMinutes      float32 // Time-based leg duration (minutes), 0 if distance-based
	MinimumAltitude int     // Minimum altitude for hold (feet)
	MaximumAltitude int     // Maximum altitude for hold (feet), 0 if no maximum
	HoldingSpeed    int     // Speed limit in hold (knots), 0 if not specified
	Procedure       string  // Associated procedure (e.g., "ILS06 (IAP)", "CAMRN5", "ENROUTE HIGH")
}

func (h Hold) DisplayName() string {
	n := fmt.Sprintf("%s (%s", h.Fix, h.TurnDirection)
	if h.LegLengthNM != 0 {
		n += fmt.Sprintf(", %.1f nm", h.LegLengthNM)
	} else if h.LegMinutes != 0 {
		n += fmt.Sprintf(", %.1f min", h.LegMinutes)
	}
	return n + ")"
}

// Speed returns the holding speed in knots for the given altitude.
// If the hold has a published holding speed, that is returned.
// Otherwise, standard holding speeds are applied based on altitude:
// ≤6000 ft: 200 knots, ≤14000 ft: 230 knots, >14000 ft: 265 knots.
func (h Hold) Speed(alt float32) float32 {
	if h.HoldingSpeed > 0 {
		return float32(h.HoldingSpeed)
	} else if alt <= 6000 {
		return 200
	} else if alt <= 14000 {
		return 230
	} else {
		return 265
	}
}

type HoldEntry int

const (
	HoldEntryDirect HoldEntry = iota
	HoldEntryParallel
	HoldEntryTeardrop
)

func (e HoldEntry) String() string {
	return []string{"Direct", "Parallel", "Teardrop"}[int(e)]
}

func (h Hold) Entry(headingToFix math.MagneticHeading) HoldEntry {
	outboundCourse := math.OppositeHeading(h.InboundCourse)

	// Dividing line is 70° from outbound on holding side This creates
	// three sectors measured from the outbound course:
	// - Parallel: 110° on holding side from outbound
	// - Teardrop: 70° on non-holding side from outbound
	// - Direct: remaining 180°
	if h.TurnDirection == TurnRight {
		// Right turns: holding side is clockwise from outbound
		// Parallel sector: outbound to outbound+110°
		// Teardrop sector: outbound-70° to outbound
		if math.IsHeadingBetween(headingToFix, outboundCourse, outboundCourse+110) {
			return HoldEntryParallel
		} else if math.IsHeadingBetween(headingToFix, outboundCourse-70, outboundCourse) {
			return HoldEntryTeardrop
		} else {
			return HoldEntryDirect
		}
	} else {
		// Left turns: holding side is counter-clockwise from outbound
		// Parallel sector: outbound-110° to outbound
		// Teardrop sector: outbound to outbound+70°
		if math.IsHeadingBetween(headingToFix, outboundCourse-110, outboundCourse) {
			return HoldEntryParallel
		} else if math.IsHeadingBetween(headingToFix, outboundCourse, outboundCourse+70) {
			return HoldEntryTeardrop
		} else {
			return HoldEntryDirect
		}
	}
}

///////////////////////////////////////////////////////////////////////////
// HILPT

type PTType int

const (
	PTUndefined = iota
	PTRacetrack
	PTStandard45
)

func (pt PTType) String() string {
	return []string{"undefined", "racetrack", "standard 45"}[pt]
}

type ProcedureTurn struct {
	Type         PTType
	RightTurns   bool
	ExitAltitude int     `json:",omitempty"`
	MinuteLimit  float32 `json:",omitempty"`
	NmLimit      float32 `json:",omitempty"`
	Entry180NoPT bool    `json:",omitempty"`
}

// LegLimit returns the extent of the procedure turn's outbound legs as a
// distance or a time, whichever the turn gives. Without one, the legs of
// an ILS, localizer, VOR, LDA, or NDB approach's turn are a minute long and an RNAV
// approach's are 4nm; both are zero for other approach types.
func (pt *ProcedureTurn) LegLimit(appr ApproachType) (nm, minutes float32) {
	switch {
	case pt.NmLimit > 0:
		return pt.NmLimit, 0
	case pt.MinuteLimit > 0:
		return 0, pt.MinuteLimit
	}
	switch appr {
	case ILSApproach, LocalizerApproach, VORApproach, LDAApproach, NDBApproach:
		return 0, 1
	case RNAVApproach:
		return 4, 0
	default:
		return 0, 0
	}
}
