// aviation/restrictions.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// NavigationRestriction

// NavigationRestriction is the shared base for altitude and speed restrictions.
// Range[0] is the floor, Range[1] is the ceiling.
// 0 means "no floor" (at or below); the type-specific max constant
// means "no ceiling" (at or above).
// Invariant: Range[0] <= Range[1].
type NavigationRestriction struct {
	Range [2]float32
}

// Target clamps val into the restriction's range.
func (r NavigationRestriction) Target(val float32) float32 {
	return math.Clamp(val, r.Range[0], r.Range[1])
}

// Satisfied returns true if val complies with the restriction.
func (r NavigationRestriction) Satisfied(val float32) bool {
	return val >= r.Range[0] && val <= r.Range[1]
}

// ExactValue returns the value if this is an "at" restriction (lo == hi),
// or false if it's a range.
func (r NavigationRestriction) ExactValue() (float32, bool) {
	if r.Range[0] == r.Range[1] {
		return r.Range[0], true
	}
	return 0, false
}

// ClampRange limits a range to satisfy the restriction;
// the returned Boolean indicates whether the ranges overlapped.
func (r NavigationRestriction) ClampRange(rng [2]float32) (c [2]float32, ok bool) {
	ok = rng[0] <= r.Range[1] && rng[1] >= r.Range[0]
	c[0] = math.Clamp(rng[0], r.Range[0], r.Range[1])
	c[1] = math.Clamp(rng[1], r.Range[0], r.Range[1])
	return
}

// encoded returns the restriction in compact text form, using maxVal as
// the sentinel for "no ceiling".
func (r NavigationRestriction) encoded(maxVal float32) string {
	if r.Range[0] != 0 {
		if r.Range[0] == r.Range[1] {
			return fmt.Sprintf("%.0f", r.Range[0])
		} else if r.Range[1] != maxVal {
			return fmt.Sprintf("%.0f-%.0f", r.Range[0], r.Range[1])
		} else {
			return fmt.Sprintf("%.0f+", r.Range[0])
		}
	} else if r.Range[1] != 0 && r.Range[1] != maxVal {
		return fmt.Sprintf("%.0f-", r.Range[1])
	} else {
		return ""
	}
}

///////////////////////////////////////////////////////////////////////////
// AltitudeRestriction

// MaxAltitude is used as the upper bound for "at or
// above" restrictions.  This lets the invariant Range[0] <= Range[1]
// always hold, eliminating sentinel checks in clamping/bounding code.
const MaxAltitude float32 = 100000

type AltitudeRestriction struct {
	NavigationRestriction
}

func MakeAtAltitudeRestriction(alt float32) AltitudeRestriction {
	return AltitudeRestriction{NavigationRestriction{Range: [2]float32{alt, alt}}}
}

func MakeAtOrAboveAltitudeRestriction(alt float32) AltitudeRestriction {
	return AltitudeRestriction{NavigationRestriction{Range: [2]float32{alt, MaxAltitude}}}
}

func MakeAtOrBelowAltitudeRestriction(alt float32) AltitudeRestriction {
	return AltitudeRestriction{NavigationRestriction{Range: [2]float32{0, alt}}}
}

func MakeRangeAltitudeRestriction(low, high float32) AltitudeRestriction {
	return AltitudeRestriction{NavigationRestriction{Range: [2]float32{low, high}}}
}

func (a *AltitudeRestriction) UnmarshalJSON(b []byte) error {
	// For backwards compatibility with saved scenarios, we allow
	// unmarshaling from the single-valued altitude restrictions we had
	// before.
	if alt, err := strconv.Atoi(string(b)); err == nil {
		a.Range = [2]float32{float32(alt), float32(alt)}
		return nil
	} else {
		// Otherwise declare a temporary variable with matching structure
		// but a different type to avoid an infinite loop when
		// json.Unmarshal is called.
		ar := struct{ Range [2]float32 }{}
		if err := json.Unmarshal(b, &ar); err == nil {
			a.Range = ar.Range
			// Migrate old serialized "at or above" {alt, 0} to {alt, MaxAlt}.
			if a.Range[0] != 0 && a.Range[1] == 0 {
				a.Range[1] = MaxAltitude
			}
			return nil
		} else {
			return err
		}
	}
}

// TargetAltitude clamps alt into the restriction's range.
func (a AltitudeRestriction) TargetAltitude(alt float32) float32 {
	return a.Target(alt)
}

// Encoded returns the restriction in the encoded form used in scenario
// configuration files, e.g. "5000+" for "at or above 5000".
func (a AltitudeRestriction) Encoded() string {
	return a.encoded(MaxAltitude)
}

///////////////////////////////////////////////////////////////////////////
// SpeedRestriction

// MaxRestrictionSpeed is the sentinel value used as the upper bound for
// "at or above" speed restrictions. It is not a real airspeed limit;
// compare against aircraft performance for actual maxima.
const MaxRestrictionSpeed float32 = 1000

// SpeedRestriction is a restriction in knots or, if IsMach, in Mach. A Mach
// restriction is exact, at or above, or at or below; never a band.
type SpeedRestriction struct {
	NavigationRestriction
	IsMach bool
}

func MakeAtSpeedRestriction(speed float32) SpeedRestriction {
	return SpeedRestriction{NavigationRestriction: NavigationRestriction{Range: [2]float32{speed, speed}}}
}

func MakeMachRestriction(mach float32) SpeedRestriction {
	return MakeAtAirspeedRestriction(MakeMach(mach))
}

// MakeAtAirspeedRestriction returns an "at" restriction for the given speed,
// in knots or Mach according to its units.
func MakeAtAirspeedRestriction(a Airspeed) SpeedRestriction {
	return SpeedRestriction{
		NavigationRestriction: NavigationRestriction{Range: [2]float32{a.Value, a.Value}},
		IsMach:                a.IsMach,
	}
}

func MakeAtOrAboveSpeedRestriction(speed float32) SpeedRestriction {
	return SpeedRestriction{NavigationRestriction: NavigationRestriction{Range: [2]float32{speed, MaxRestrictionSpeed}}}
}

func MakeAtOrBelowSpeedRestriction(speed float32) SpeedRestriction {
	return SpeedRestriction{NavigationRestriction: NavigationRestriction{Range: [2]float32{0, speed}}}
}

func MakeRangeSpeedRestriction(low, high float32) SpeedRestriction {
	return SpeedRestriction{NavigationRestriction: NavigationRestriction{Range: [2]float32{low, high}}}
}

func (s *SpeedRestriction) UnmarshalJSON(b []byte) error {
	// null: leave as zero value (no restriction).
	if string(b) == "null" {
		return nil
	}
	// Plain number: treat as "at" restriction (backwards compat with existing JSON).
	if spd, err := strconv.Atoi(string(b)); err == nil {
		s.Range = [2]float32{float32(spd), float32(spd)}
		return nil
	}
	// String form: "250-", "210+", "180-210", "210".
	var str string
	if err := json.Unmarshal(b, &str); err == nil {
		sr, err := ParseSpeedRestriction(str)
		if err != nil {
			return err
		}
		*s = *sr
		return nil
	}
	// Struct form: {"Range": [lo, hi], "IsMach": bool}.
	ar := struct {
		Range  [2]float32
		IsMach bool
	}{}
	if err := json.Unmarshal(b, &ar); err == nil {
		s.Range = ar.Range
		s.IsMach = ar.IsMach
		if s.IsMach && s.Range[0] != s.Range[1] && s.Range[0] != 0 && s.Range[1] != MaxRestrictionSpeed {
			return fmt.Errorf("mach restriction can't be a band")
		}
		return nil
	} else {
		return err
	}
}

// Encoded returns the restriction in compact text form, e.g. "210+", "250-",
// "210", "M78", "M78+".
func (s SpeedRestriction) Encoded() string {
	if !s.IsMach {
		return s.encoded(MaxRestrictionSpeed)
	}
	mach := func(m float32) string { return fmt.Sprintf("M%02d", int(m*100+.5)) }
	switch {
	case s.Range[0] == s.Range[1]:
		return mach(s.Range[0])
	case s.Range[1] == MaxRestrictionSpeed:
		return mach(s.Range[0]) + "+"
	default:
		return mach(s.Range[1]) + "-"
	}
}

// String returns the restriction's compact text form with the units for
// knots: "210+ kts" or "M78+".
func (s SpeedRestriction) String() string {
	if s.IsMach {
		return s.Encoded()
	}
	return s.Encoded() + " kts"
}

// ExactAirspeed returns the speed if this is an "at" restriction, or false
// if it's a range.
func (s SpeedRestriction) ExactAirspeed() (Airspeed, bool) {
	v, exact := s.ExactValue()
	return Airspeed{Value: v, IsMach: s.IsMach}, exact
}

// Speed returns the speed the restriction is given as: its exact speed, the
// floor of an at or above restriction or a band, or the ceiling of an at or
// below restriction.
func (s SpeedRestriction) Speed() Airspeed {
	return Airspeed{Value: util.Select(s.Range[0] != 0, s.Range[0], s.Range[1]), IsMach: s.IsMach}
}

// IAS returns the restriction in indicated airspeed at the given altitude.
// A Mach restriction's bounds are converted; its open ends stay open.
func (s SpeedRestriction) IAS(altitude float32) SpeedRestriction {
	if !s.IsMach {
		return s
	}
	ias := MakeRangeSpeedRestriction(0, MaxRestrictionSpeed)
	if s.Range[0] != 0 {
		ias.Range[0] = MachToIAS(s.Range[0], altitude)
	}
	if s.Range[1] != MaxRestrictionSpeed {
		ias.Range[1] = MachToIAS(s.Range[1], altitude)
	}
	return ias
}

// CheckJSON implements util.JSONChecker so the JSON type checker accepts
// plain numbers and strings in addition to the struct form.
func (s SpeedRestriction) CheckJSON(json any) bool {
	switch json.(type) {
	case float64, string, map[string]any, nil:
		return true
	}
	return false
}

// IsZero returns true if the speed restriction is unset.
func (s SpeedRestriction) IsZero() bool {
	return s.Range[0] == 0 && s.Range[1] == 0
}

// speedFloor returns the slowest indicated airspeed, in knots, that a flow's
// speed restriction sr and the speed restrictions at its waypoints all allow,
// or 0 if none of them sets a floor. A Mach number sets none.
func speedFloor(sr SpeedRestriction, wps WaypointArray) float32 {
	var floor float32
	if !sr.IsMach {
		floor = sr.Range[0]
	}
	for _, wp := range wps {
		if wsr := wp.SpeedRestriction(); wsr != nil && !wsr.IsMach {
			floor = max(floor, wsr.Range[0])
		}
	}
	return floor
}

// ParseAltitudeRestriction parses an altitude restriction in the compact
// text format used in scenario definition files.
func ParseAltitudeRestriction(s string) (*AltitudeRestriction, error) {
	n := len(s)
	if n == 0 {
		return nil, fmt.Errorf("%s: no altitude provided for crossing restriction", s)
	}

	if s[n-1] == '-' {
		// At or below
		alt, err := strconv.Atoi(s[:n-1])
		if err != nil {
			return nil, fmt.Errorf("%s: error parsing altitude restriction: %v", s, err)
		}
		ar := MakeAtOrBelowAltitudeRestriction(float32(alt))
		return &ar, nil
	} else if s[n-1] == '+' {
		// At or above
		alt, err := strconv.Atoi(s[:n-1])
		if err != nil {
			return nil, fmt.Errorf("%s: error parsing altitude restriction: %v", s, err)
		}
		ar := MakeAtOrAboveAltitudeRestriction(float32(alt))
		return &ar, nil
	} else if alts := strings.Split(s, "-"); len(alts) == 2 {
		// Between
		if low, err := strconv.Atoi(alts[0]); err != nil {
			return nil, fmt.Errorf("%s: error parsing altitude restriction: %v", s, err)
		} else if high, err := strconv.Atoi(alts[1]); err != nil {
			return nil, fmt.Errorf("%s: error parsing altitude restriction: %v", s, err)
		} else if low > high {
			return nil, fmt.Errorf("%s: low altitude %d is above high altitude %d", s, low, high)
		} else {
			ar := MakeRangeAltitudeRestriction(float32(low), float32(high))
			return &ar, nil
		}
	} else {
		// At
		if alt, err := strconv.Atoi(s); err != nil {
			return nil, fmt.Errorf("%s: error parsing altitude restriction: %v", s, err)
		} else {
			ar := MakeAtAltitudeRestriction(float32(alt))
			return &ar, nil
		}
	}
}

// ParseSpeedRestriction parses a speed restriction from compact text form:
// "210", "210+", "210-", "180-210", "M78", "M78+", "M78-".
func ParseSpeedRestriction(s string) (*SpeedRestriction, error) {
	if s == "" {
		return nil, fmt.Errorf("empty speed restriction")
	}
	if s[0] == 'M' || s[0] == 'm' {
		digits, orGreater := strings.CutSuffix(s[1:], "+")
		orLess := false
		if !orGreater {
			digits, orLess = strings.CutSuffix(digits, "-")
		}
		hundredths, err := strconv.Atoi(digits)
		if err != nil {
			return nil, fmt.Errorf("%s: error parsing speed restriction: %v", s, err)
		}
		sr := MakeMachRestriction(float32(hundredths) / 100)
		if orGreater {
			sr.Range[1] = MaxRestrictionSpeed
		} else if orLess {
			sr.Range[0] = 0
		}
		return &sr, nil
	}

	if low, high, ok := strings.Cut(s, "-"); ok {
		// Either a range or at-or-below
		min, err := strconv.Atoi(low)
		if err != nil {
			return nil, fmt.Errorf("%s: error parsing speed restriction: %v", s, err)
		}
		if high != "" {
			max, err := strconv.Atoi(high)
			if err != nil {
				return nil, fmt.Errorf("%s: error parsing speed restriction: %v", s, err)
			}
			sr := MakeRangeSpeedRestriction(float32(min), float32(max))
			return &sr, nil

		} else {
			sr := MakeAtOrBelowSpeedRestriction(float32(min))
			return &sr, nil
		}
	} else {
		// Single speed or at-or-above
		low, aoa := strings.CutSuffix(s, "+")
		min, err := strconv.Atoi(low)
		if err != nil {
			return nil, fmt.Errorf("%s: error parsing speed restriction: %v", s, err)
		}
		if aoa {
			sr := MakeAtOrAboveSpeedRestriction(float32(min))
			return &sr, nil
		} else {
			sr := MakeAtSpeedRestriction(float32(min))
			return &sr, nil
		}
	}
}
