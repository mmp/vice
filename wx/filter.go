// wx/filter.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// WindSpecifier is a scenario's constraint on the weather at the start of a
// sim. It gives the initial weather filter in the new sim dialog.
type WindSpecifier struct {
	Direction   string `json:"direction,omitempty"`    // magnetic, e.g., "30-90"; empty for any
	Speed       string `json:"speed,omitempty"`        // knots, e.g., "5+", "5-", "5-15"; empty for any
	FlightRules string `json:"flight_rules,omitempty"` // "VMC" or "IMC"; empty for any
}

// WeatherFilter returns the weather filter that the specifier describes.
func (ws *WindSpecifier) WeatherFilter() (WeatherFilter, error) {
	var wf WeatherFilter
	if ws.Direction != "" {
		min, max, err := parseDirectionRange(ws.Direction)
		if err != nil {
			return WeatherFilter{}, fmt.Errorf("invalid direction %q: %w", ws.Direction, err)
		}
		wf.WindDirMin, wf.WindDirMax = &min, &max
	}

	if ws.Speed != "" {
		var err error
		wf.WindSpeedMin, wf.WindSpeedMax, err = parseSpeedRange(ws.Speed)
		if err != nil {
			return WeatherFilter{}, fmt.Errorf("invalid speed %q: %w", ws.Speed, err)
		}
	}

	switch ws.FlightRules {
	case "":
	case "VMC":
		wf.FlightRules = FlightRulesVMC
	case "IMC":
		wf.FlightRules = FlightRulesIMC
	default:
		return WeatherFilter{}, fmt.Errorf(`invalid flight_rules %q: must be "VMC" or "IMC"`, ws.FlightRules)
	}

	return wf, nil
}

// parseDirectionRange parses direction range strings like "30-90".
func parseDirectionRange(dir string) (min, max int, err error) {
	lo, hi, ok := strings.Cut(dir, "-")
	if !ok || strings.Contains(hi, "-") {
		return 0, 0, fmt.Errorf(`direction range must be in format "min-max"`)
	}

	if min, err = strconv.Atoi(strings.TrimSpace(lo)); err != nil {
		return 0, 0, fmt.Errorf("invalid minimum direction: %w", err)
	}
	if max, err = strconv.Atoi(strings.TrimSpace(hi)); err != nil {
		return 0, 0, fmt.Errorf("invalid maximum direction: %w", err)
	}

	if min < 0 || min > 360 {
		return 0, 0, fmt.Errorf("minimum direction %d out of range [0, 360]", min)
	}
	if max < 0 || max > 360 {
		return 0, 0, fmt.Errorf("maximum direction %d out of range [0, 360]", max)
	}

	if rangeSize := (max - min + 360) % 360; rangeSize >= 180 {
		return 0, 0, fmt.Errorf("direction range must be < 180 degrees (got %d degrees from %d to %d)", rangeSize, min, max)
	}

	return min, max, nil
}

// parseSpeedRange parses speed strings like "5+", "5-", and "5-15". The
// bound that the string leaves open is returned as nil.
func parseSpeedRange(speed string) (min, max *int, err error) {
	speed = strings.TrimSpace(speed)
	parse := func(s string) (*int, error) {
		v, err := strconv.Atoi(strings.TrimSpace(s))
		return &v, err
	}

	if s, ok := strings.CutSuffix(speed, "+"); ok {
		if min, err = parse(s); err != nil {
			return nil, nil, fmt.Errorf("invalid minimum speed: %w", err)
		}
		return min, nil, nil
	}
	if s, ok := strings.CutSuffix(speed, "-"); ok {
		if max, err = parse(s); err != nil {
			return nil, nil, fmt.Errorf("invalid maximum speed: %w", err)
		}
		return nil, max, nil
	}

	lo, hi, ok := strings.Cut(speed, "-")
	if !ok {
		return nil, nil, fmt.Errorf(`speed must be in format "N+", "N-", or "N-M"`)
	}
	if min, err = parse(lo); err != nil {
		return nil, nil, fmt.Errorf("invalid minimum speed: %w", err)
	}
	if max, err = parse(hi); err != nil {
		return nil, nil, fmt.Errorf("invalid maximum speed: %w", err)
	}
	if *min >= *max {
		return nil, nil, fmt.Errorf("minimum speed %d must be less than maximum speed %d", *min, *max)
	}
	return min, max, nil
}

// FlightRulesFilter represents user preference for VMC/IMC
type FlightRulesFilter int

const (
	FlightRulesAny FlightRulesFilter = iota
	FlightRulesVMC
	FlightRulesIMC
)

// GustFilter represents user preference for gusting winds
type GustFilter int

const (
	GustAny GustFilter = iota
	GustYes
	GustNo
)

// WindsAloftFilter defines constraints for winds at a specific altitude.
// All fields are optional; nil means "don't care".
type WindsAloftFilter struct {
	SpeedMin *int // knots
	SpeedMax *int // knots
	DirMin   *int // magnetic degrees
	DirMax   *int // magnetic degrees
}

// IsEmpty returns true if no constraints are set
func (f *WindsAloftFilter) IsEmpty() bool {
	return f.SpeedMin == nil && f.SpeedMax == nil && f.DirMin == nil && f.DirMax == nil
}

// WeatherFilter defines UI-specified constraints for sampling weather data.
// All fields are optional; nil/zero means "don't care".
type WeatherFilter struct {
	FlightRules FlightRulesFilter

	// Ground wind speed range in knots (nil means no constraint)
	WindSpeedMin *int
	WindSpeedMax *int

	Gusting GustFilter

	// Ground wind direction range in magnetic degrees (nil means no constraint)
	// Ranges with min > max wrap through north.
	WindDirMin *int
	WindDirMax *int

	// Temperature range in Celsius (nil means no constraint)
	TemperatureMin *int
	TemperatureMax *int

	// Winds aloft constraints at up to two altitudes. TRACONs use
	// WindsAloft[0] only (e.g. 5,000'). ARTCCs use both (e.g. FL240
	// and FL380).
	WindsAloft [2]WindsAloftFilter
}

// IsEmpty returns true if no filter constraints are set
func (wf *WeatherFilter) IsEmpty() bool {
	return wf.FlightRules == FlightRulesAny &&
		wf.WindSpeedMin == nil && wf.WindSpeedMax == nil &&
		wf.Gusting == GustAny &&
		wf.WindDirMin == nil && wf.WindDirMax == nil &&
		wf.TemperatureMin == nil && wf.TemperatureMax == nil &&
		wf.WindsAloft[0].IsEmpty() && wf.WindsAloft[1].IsEmpty()
}

// Matches checks if a METAR matches this weather filter
func (wf *WeatherFilter) Matches(metar METAR, magVar float32) bool {
	// Check flight rules
	switch wf.FlightRules {
	case FlightRulesVMC:
		if !metar.IsVMC() {
			return false
		}
	case FlightRulesIMC:
		if metar.IsVMC() {
			return false
		}
	}

	// Check wind speed
	if wf.WindSpeedMin != nil && metar.WindSpeed < *wf.WindSpeedMin {
		return false
	}
	if wf.WindSpeedMax != nil && metar.WindSpeed > *wf.WindSpeedMax {
		return false
	}

	// Check gusting
	switch wf.Gusting {
	case GustYes:
		if metar.WindGust == nil || *metar.WindGust == 0 {
			return false
		}
	case GustNo:
		if metar.WindGust != nil && *metar.WindGust > 0 {
			return false
		}
	}

	// Check wind direction
	if wf.WindDirMin != nil || wf.WindDirMax != nil {
		if metar.WindDir == nil {
			// Variable winds don't match a specific direction requirement
			return false
		}
		windMagnetic := float32(math.TrueToMagnetic(math.TrueHeading(*metar.WindDir), magVar))

		minDir := 0
		if wf.WindDirMin != nil {
			minDir = *wf.WindDirMin
		}
		maxDir := 360
		if wf.WindDirMax != nil {
			maxDir = *wf.WindDirMax
		}

		if minDir <= maxDir {
			// Simple range, no wrap
			if windMagnetic < float32(minDir) || windMagnetic > float32(maxDir) {
				return false
			}
		} else {
			// Wraps through North
			if windMagnetic < float32(minDir) && windMagnetic > float32(maxDir) {
				return false
			}
		}
	}

	// Check temperature
	if wf.TemperatureMin != nil && metar.Temperature.Celsius() < float32(*wf.TemperatureMin) {
		return false
	}
	if wf.TemperatureMax != nil && metar.Temperature.Celsius() > float32(*wf.TemperatureMax) {
		return false
	}

	return true
}

// matchesWindsAloftAt checks if winds aloft at the specified altitude match
// the given filter constraints.
func matchesWindsAloftAt(f *WindsAloftFilter, atmosByTime *AtmosByTime, t time.Time, altitudeFeet float32, magVar float32) bool {
	if f.IsEmpty() {
		return true
	}

	// Get winds aloft data
	direction, speed, ok := atmosByTime.GetWindsAloftAtTime(t, altitudeFeet)
	if !ok {
		return false
	}

	// Convert true heading to magnetic
	windMagnetic := float32(math.TrueToMagnetic(math.TrueHeading(direction), magVar))
	speedKnots := int(speed + 0.5)

	// Check speed constraints
	if f.SpeedMin != nil && speedKnots < *f.SpeedMin {
		return false
	}
	if f.SpeedMax != nil && speedKnots > *f.SpeedMax {
		return false
	}

	// Check direction constraints
	if f.DirMin != nil || f.DirMax != nil {
		minDir := 0
		if f.DirMin != nil {
			minDir = *f.DirMin
		}
		maxDir := 360
		if f.DirMax != nil {
			maxDir = *f.DirMax
		}

		if minDir <= maxDir {
			if windMagnetic < float32(minDir) || windMagnetic > float32(maxDir) {
				return false
			}
		} else {
			if windMagnetic < float32(minDir) && windMagnetic > float32(maxDir) {
				return false
			}
		}
	}

	return true
}

// SampleWeatherWithFilter randomly samples a METAR that matches both ground
// wind filter (METAR) and winds aloft filters (atmospheric data at specified
// altitudes). If atmosByTime is nil, only the ground wind filter is checked.
// windsAloftAltitudes provides the altitude for each WindsAloft filter entry;
// entries with altitude 0 are skipped.
func SampleWeatherWithFilter(
	metar []METAR,
	atmosByTime *AtmosByTime,
	intervals []util.TimeInterval,
	filter *WeatherFilter,
	windsAloftAltitudes [2]float32,
	magVar float32,
) *METAR {
	if filter == nil || filter.IsEmpty() {
		return SampleMatchingMETAR(metar, intervals, func(m METAR) bool { return true })
	}

	return SampleMatchingMETAR(metar, intervals, func(m METAR) bool {
		// Check ground wind filter
		if !filter.Matches(m, magVar) {
			return false
		}

		// Check winds aloft filters at each configured altitude
		if atmosByTime != nil {
			for i, alt := range windsAloftAltitudes {
				if alt > 0 && !matchesWindsAloftAt(&filter.WindsAloft[i], atmosByTime, m.Time, alt, magVar) {
					return false
				}
			}
		}

		return true
	})
}
