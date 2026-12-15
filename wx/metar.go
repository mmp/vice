// wx/metar.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

const (
	maxVisualRangeNM  = 25   // absolute cap on field-in-sight range
	hazeScaleHeightFt = 2500 // aerosol extinction e-folding height
)

// METARSubstitutes maps each fictional airport to the real one whose METAR
// wxpackage bundles for it.
var METARSubstitutes = map[string]string{
	"KAAC": "KOKC", // FAA Academy: Oklahoma City
}

// METAR is a report from a weather station: its text, and the values that
// vice reads from the text. A group the report doesn't give, or gives
// garbled, leaves its values zero; a missing wind reads as variable at 0
// knots.
type METAR struct {
	ICAO        string
	Time        time.Time // the hour a routine report is for, else when it was taken
	Temperature av.Temperature
	Dewpoint    av.Temperature
	Altimeter   float32 // hectopascals
	WindDir     *int    // nil for variable winds
	WindSpeed   int
	WindGust    *int // nil without gusts
	Raw         string
}

// MakeMETAR returns the report with the given text, reading its values from
// the text.
func MakeMETAR(icao string, t time.Time, raw string) METAR {
	return makeMETAR(icao, t, raw, ParseMETARGroups(raw))
}

// makeMETAR returns the report with the given text and values.
func makeMETAR(icao string, t time.Time, raw string, g METARGroups) METAR {
	m := METAR{ICAO: icao, Time: t, Raw: raw, WindDir: g.WindDir, WindGust: g.WindGust}
	if g.WindSpeed != nil {
		m.WindSpeed = *g.WindSpeed
	}
	if g.Temperature != nil {
		m.Temperature = av.MakeTemperatureFromCelsius(*g.Temperature)
	}
	if g.Dewpoint != nil {
		m.Dewpoint = av.MakeTemperatureFromCelsius(*g.Dewpoint)
	}
	if g.Altimeter != nil {
		m.Altimeter = *g.Altimeter
	}
	return m
}

func (m METAR) Altimeter_inHg() float32 {
	// Conversion formula (hectoPascal to Inch of Mercury): 29.92 * (hpa / 1013.2)
	return 0.02953 * m.Altimeter
}

// Observation returns Raw with any " RMK ..." remarks removed.
func (m METAR) Observation() string {
	obs, _, _ := strings.Cut(m.Raw, " RMK")
	return obs
}

// METARGroups are the values of the groups of a METAR that vice reads, each
// nil if the report doesn't give it or gives it garbled.
type METARGroups struct {
	WindDir     *int // nil for a variable wind as well as a missing one
	WindSpeed   *int // knots
	WindGust    *int // knots
	Temperature *float32
	Dewpoint    *float32 // Celsius
	Altimeter   *float32 // hectopascals
}

// ParseMETARGroups reads the wind, temperature, dewpoint, and altimeter
// from a METAR's text as the AWC's data API does, as far as 6.1 million of
// its reports show. The remarks' T group gives the temperatures to a tenth,
// except in a corrected report whose main group disagrees with it by more
// than a degree: the correction may have missed the T group. A wind from past
// 360, or from 000 at some speed, is variable, and an altimeter setting
// outside 25.00-32.50 inHg is a typing error.
func ParseMETARGroups(raw string) METARGroups {
	var g METARGroups
	body, remarks, _ := strings.Cut(raw, " RMK ")
	for f := range strings.FieldsSeq(body) {
		switch {
		case g.WindSpeed == nil && parseMETARWind(f, &g):
		case g.Temperature == nil && parseMETARTemperatures(f, &g):
		case g.Altimeter == nil && len(f) == 5 && f[0] == 'A' && allDigits(f[1:]):
			if h := atoi(f[1:]); h >= 2500 && h <= 3250 {
				// The AWC converts with 33.867 rather than the standard
				// 33.864 hPa per inHg.
				g.Altimeter = new(math.Floor(float32(h)*3.3867+0.4) / 10)
			}
		}
	}

	for f := range strings.FieldsSeq(remarks) {
		if len(f) != 5 && len(f) != 9 || f[0] != 'T' || !allDigits(f[1:]) || (f[1] != '0' && f[1] != '1') ||
			(len(f) == 9 && f[5] != '0' && f[5] != '1') {
			continue
		}
		temp := tenthsCelsius(f[1:5])
		if IsMETARCorrection(raw) && g.Temperature != nil && math.Abs(temp-*g.Temperature) > 1 {
			break
		}
		g.Temperature = &temp
		if len(f) == 9 {
			g.Dewpoint = new(tenthsCelsius(f[5:9]))
		}
		break
	}
	return g
}

// metarGroupKinds are the kinds of group that a report may lack: whether it
// has one, and how to copy one from another report.
var metarGroupKinds = []struct {
	has  func(METARGroups) bool
	copy func(dst *METARGroups, src METARGroups)
}{
	{func(g METARGroups) bool { return g.WindSpeed != nil },
		func(d *METARGroups, s METARGroups) {
			d.WindDir, d.WindSpeed, d.WindGust = s.WindDir, s.WindSpeed, s.WindGust
		}},
	{func(g METARGroups) bool { return g.Temperature != nil },
		func(d *METARGroups, s METARGroups) { d.Temperature = s.Temperature }},
	{func(g METARGroups) bool { return g.Dewpoint != nil },
		func(d *METARGroups, s METARGroups) { d.Dewpoint = s.Dewpoint }},
	{func(g METARGroups) bool { return g.Altimeter != nil },
		func(d *METARGroups, s METARGroups) { d.Altimeter = s.Altimeter }},
}

// makeMETARs returns the reports rs[lo:hi], which are in time order, with the
// values read from their text. Of reports for the same time, which are in the
// order they were taken, it returns only the last: that is the one in force.
// A group that a report lacks, as when an automated station's sensor is out,
// is taken from the nearest earlier report in rs that has it or, failing
// that, the nearest later one: the weather is taken not to have changed. A
// group that no report in rs has stays missing.
func makeMETARs(icao string, rs []METARRecord, lo, hi int) []METAR {
	var kept []int
	for i := lo; i < hi; i++ {
		if i+1 == hi || !rs[i+1].Time.Equal(rs[i].Time) {
			kept = append(kept, i)
		}
	}
	gs := make([]METARGroups, len(kept))
	for j, i := range kept {
		gs[j] = ParseMETARGroups(rs[i].Raw)
	}

	for _, kind := range metarGroupKinds {
		// Find the report to fill the first ones from, if they lack it:
		// the nearest earlier one, else the first that has it, in gs or
		// after it.
		var fill *METARGroups
		if len(gs) > 0 && !kind.has(gs[0]) {
			for i := lo - 1; i >= 0 && fill == nil; i-- {
				if g := ParseMETARGroups(rs[i].Raw); kind.has(g) {
					fill = &g
				}
			}
			for i := 0; i < len(gs) && fill == nil; i++ {
				if kind.has(gs[i]) {
					fill = &gs[i]
				}
			}
			for i := hi; i < len(rs) && fill == nil; i++ {
				if g := ParseMETARGroups(rs[i].Raw); kind.has(g) {
					fill = &g
				}
			}
		}

		for i := range gs {
			if kind.has(gs[i]) {
				fill = &gs[i]
			} else if fill != nil {
				kind.copy(&gs[i], *fill)
			}
		}
	}

	metars := make([]METAR, len(gs))
	for j, g := range gs {
		metars[j] = makeMETAR(icao, rs[kept[j]].Time, rs[kept[j]].Raw, g)
	}
	return metars
}

// IsMETARCorrection reports whether the report corrects one sent before it
// for the same observation.
func IsMETARCorrection(raw string) bool {
	body, _, _ := strings.Cut(raw, " RMK ")
	return slices.Contains(strings.Fields(body), "COR")
}

// parseMETARWind reads a wind group such as 27015G25KT or VRB03KT.
func parseMETARWind(f string, g *METARGroups) bool {
	s, ok := strings.CutSuffix(f, "KT")
	if !ok || len(s) < 5 {
		return false
	}
	dir, rest := s[:3], s[3:]
	speed, gust, gusting := strings.Cut(rest, "G")
	if !(dir == "VRB" || allDigits(dir)) || len(speed) < 2 || len(speed) > 3 || !allDigits(speed) ||
		(gusting && (len(gust) < 2 || len(gust) > 3 || !allDigits(gust))) {
		return false
	}

	g.WindSpeed = new(atoi(speed))
	if d := atoi(dir); dir != "VRB" && d <= 360 && (d != 0 || *g.WindSpeed == 0) {
		g.WindDir = &d
	}
	if gusting {
		g.WindGust = new(atoi(gust))
	}
	return true
}

// parseMETARTemperatures reads a temperature and dewpoint group such as
// 25/18 or M02/, where M marks a negative value.
func parseMETARTemperatures(f string, g *METARGroups) bool {
	temp, dew, ok := strings.Cut(f, "/")
	tv, tok := metarWholeCelsius(temp)
	if !ok || !tok {
		return false
	}
	dv, dok := metarWholeCelsius(dew)
	if dew != "" && !dok {
		return false
	}
	g.Temperature = &tv
	if dok {
		g.Dewpoint = &dv
	}
	return true
}

// metarWholeCelsius reads a temperature such as 05 or M05.
func metarWholeCelsius(s string) (float32, bool) {
	v, negative := strings.CutPrefix(s, "M")
	if len(v) != 2 || !allDigits(v) {
		return 0, false
	}
	t := float32(atoi(v))
	return util.Select(negative, -t, t), true
}

// tenthsCelsius reads a T group temperature such as "1056", -5.6 degrees.
func tenthsCelsius(s string) float32 {
	v := float32(atoi(s[1:])) / 10
	return util.Select(s[0] == '1', -v, v)
}

func allDigits(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

func atoi(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}

// IsVMC returns true if Visual Meteorological Conditions apply: at least 3
// miles visibility and a ceiling of at least 1000' AGL. Whatever the report
// doesn't give, as when an automated station's visibility sensor is out, is
// taken to be good enough.
func (m METAR) IsVMC() bool {
	if vis, err := m.Visibility(); err == nil && vis < 3 {
		return false
	}
	ceil, ok := m.Ceiling()
	return !ok || ceil >= 1000
}

// Visibility returns the prevailing visibility in statute miles. It returns
// an error if the report doesn't give one.
func (m METAR) Visibility() (float32, error) {
	fields := strings.Fields(m.Observation())
	for i, f := range fields {
		s, ok := strings.CutSuffix(f, "SM")
		if !ok {
			continue
		}
		s = strings.TrimPrefix(s, "M") // less than
		s = strings.TrimPrefix(s, "P") // more than

		if num, denom, ok := strings.Cut(s, "/"); ok {
			n, nerr := strconv.Atoi(num)
			d, derr := strconv.Atoi(denom)
			if nerr != nil || derr != nil || d == 0 {
				continue
			}
			vis := float32(n) / float32(d)
			// The whole miles of "1 1/2SM" are a field of their own.
			if i > 0 {
				if whole, err := strconv.Atoi(fields[i-1]); err == nil {
					vis += float32(whole)
				}
			}
			return vis, nil
		} else if vis, err := strconv.Atoi(s); err == nil {
			return float32(vis), nil
		}
		// Otherwise it is something else that ends in SM, like the KISM
		// station identifier.
	}
	return -1, fmt.Errorf("%s: no visibility found", m.Raw)
}

// Ceiling returns the height in feet AGL of the lowest broken or overcast
// layer or of the vertical visibility into an obscured sky. It returns false
// if there is none. Layers whose height is missing or garbled are skipped.
func (m METAR) Ceiling() (int, bool) {
	for f := range strings.FieldsSeq(m.Observation()) {
		height, ok := strings.CutPrefix(f, "BKN")
		if !ok {
			height, ok = strings.CutPrefix(f, "OVC")
		}
		if !ok {
			height, ok = strings.CutPrefix(f, "VV")
		}
		if !ok || len(height) < 3 {
			continue
		}
		// Hundreds of feet, possibly followed by a cloud type: BKN030CB.
		if h, err := strconv.Atoi(height[:3]); err == nil {
			return 100 * h, true
		}
	}
	return 0, false
}

// EffectiveVisualRange returns the maximum distance (in nautical miles) at which an observer at
// observerAltitudeAGL can identify a target at targetAltitudeAGL, based on the METAR's surface
// visibility.
//
// METAR visibility is a ground-level measurement. Aerosol concentration (and thus the extinction
// coefficient σ) decays exponentially with altitude: σ(z) = σ₀ × exp(-z/H), where H is the haze
// scale height (~2500 ft in the boundary layer). Integrating σ along the slant path between the
// observer and target (Beer-Lambert law), and using Koschmieder to convert METAR visibility to σ₀
// (σ₀ = 3.912/V_surface), gives:
//
//	effectiveRange = surfaceVisibility / average(exp(-z/H))
//
// where the average is taken along the line of sight.  The result is capped at maxVisualRangeNM. A
// 15% penalty is applied when the METAR reports obscuration phenomena.
func (m METAR) EffectiveVisualRange(observerAltitudeAGL, targetAltitudeAGL float32) float32 {
	vis, err := m.Visibility()
	if err != nil {
		return maxVisualRangeNM
	}
	// In automated U.S. METARs, 10SM means "10 or more"; model it as 20SM.
	if vis >= 10 {
		vis = 20
	}
	visNM := vis * math.StatuteMilesToNauticalMiles
	if m.HasObscuration() {
		visNM *= 0.85
	}

	observerAltitudeAGL = max(observerAltitudeAGL, 0)
	targetAltitudeAGL = max(targetAltitudeAGL, 0)

	// Apply the line-of-sight extinction integral; note that this only increases the visual
	// range since the metar reports surface visibility and it only gets better from there.
	altitudeDelta := targetAltitudeAGL - observerAltitudeAGL
	var averageExtinction float32
	if math.Abs(altitudeDelta) <= 1 {
		averageExtinction = math.FastExp(-observerAltitudeAGL / hazeScaleHeightFt)
	} else {
		observerSigma := math.FastExp(-observerAltitudeAGL / hazeScaleHeightFt)
		targetSigma := math.FastExp(-targetAltitudeAGL / hazeScaleHeightFt)
		averageExtinction = hazeScaleHeightFt / altitudeDelta * (observerSigma - targetSigma)
	}
	if averageExtinction > 0 {
		visNM /= averageExtinction
	}

	return min(visNM, maxVisualRangeNM)
}

// HasObscuration returns true if the METAR reports visibility-reducing weather
// phenomena such as haze, mist, fog, smoke, dust, sand, ash, or spray.
func (m METAR) HasObscuration() bool {
	for f := range strings.FieldsSeq(m.Raw) {
		switch f {
		case "HZ", "BR", "FG", "MIFG", "BCFG", "PRFG", "FZFG", "FU", "VA", "DU", "SA", "PY":
			return true
		}
	}
	return false
}

// precipitationGroup matches a present weather group that gives
// precipitation or a thunderstorm at the station, and not one that gives
// weather in its vicinity or snow that the wind has raised.
var precipitationGroup = regexp.MustCompile(`^[+-]?(TS|(TS|SH|FZ)?(DZ|RA|SN|SG|IC|PL|GR|GS|UP)+)$`)

// HasPrecipitation returns true if the METAR reports precipitation or a
// thunderstorm at the station.
func (m METAR) HasPrecipitation() bool {
	return util.SeqContainsFunc(strings.FieldsSeq(m.Observation()), precipitationGroup.MatchString)
}

// IsClear returns true if the METAR reports no clouds.
func (m METAR) IsClear() bool {
	return !util.SeqContainsFunc(strings.FieldsSeq(m.Observation()), func(f string) bool {
		return slices.ContainsFunc([]string{"FEW", "SCT", "BKN", "OVC", "VV"},
			func(cover string) bool { return strings.HasPrefix(f, cover) })
	})
}

func METARForTime(metar []METAR, t time.Time) METAR {
	if len(metar) == 0 {
		return METAR{}
	}

	idx, ok := slices.BinarySearchFunc(metar, t, func(m METAR, t time.Time) int {
		return m.Time.Compare(t)
	})
	if ok {
		return metar[idx]
	}
	if idx > 0 {
		return metar[idx-1]
	}
	return metar[0]
}

// SampleMatchingMETAR randomly samples from METARs that match a predicate using reservoir sampling
func SampleMatchingMETAR(metar []METAR, intervals []util.TimeInterval, match func(METAR) bool) *METAR {
	var m *METAR
	r := rand.Make()
	n := float32(0)

	for _, iv := range intervals {
		idx, _ := slices.BinarySearchFunc(metar, iv[0], func(m METAR, t time.Time) int {
			return m.Time.Compare(t)
		})

		for idx < len(metar) && metar[idx].Time.Before(iv[1]) {
			if match(metar[idx]) {
				n++
				if r.Float32() < 1/n {
					m = &metar[idx]
				}
			}
			idx++
		}
	}
	return m
}
