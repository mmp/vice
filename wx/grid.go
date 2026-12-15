// wx/grid.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// AtmosGrid

type AtmosGrid struct {
	Extent   math.Extent2D
	Res      [3]int
	AltRange [2]float32
	Points   []Sample
	lonShift float32 // longitude shift applied for date line crossing regions
}

type WindSample struct {
	// windVec stores the wind velocity vector (direction air mass is moving) in nm/s.
	// Quantized as int8 with scale factor 1800: int8 = round(component * 1800)
	// Range: ±0.0705 nm/s per component (≈ ±254 knots)
	windVec [2]int8
}

type Sample struct {
	WindSample
	// temperature in Celsius, stored directly as int8
	temperature int8
	// dewpoint in Celsius, stored directly as int8
	dewpoint int8
	// pressure in millibars, quantized as uint8
	// uint8 = round((pressure - pressureMin) * pressureScale / (pressureMax - pressureMin))
	pressure uint8
}

// Quantization constants
const (
	windVecScale = 1800.0 // scale factor for wind vector components
	pressureMin  = 50.0   // minimum pressure in mb (high altitude)
	pressureMax  = 1090.0 // maximum pressure in mb (below sea level, high pressure systems)
)

// WindVec returns the dequantized wind velocity vector in nm/s
func (s WindSample) WindVec() [2]float32 {
	return [2]float32{
		float32(s.windVec[0]) / windVecScale,
		float32(s.windVec[1]) / windVecScale,
	}
}

// Temperature returns the temperature
func (s Sample) Temperature() av.Temperature {
	return av.MakeTemperatureFromCelsius(float32(s.temperature))
}

// Dewpoint returns the dewpoint
func (s Sample) Dewpoint() av.Temperature {
	return av.MakeTemperatureFromCelsius(float32(s.dewpoint))
}

// Pressure returns the pressure in millibars
func (s Sample) Pressure() float32 {
	return math.Lerp(float32(s.pressure)/255, pressureMin, pressureMax)
}

// MakeSample creates a Sample from float32 values, quantizing them appropriately.
// Values are clamped to prevent overflow.
func MakeSample(windVec [2]float32, temperature, dewpoint, pressure float32) Sample {
	// Clamp wind vector components to int8 range after scaling
	const maxWindComponent = 127.0 / windVecScale  // ≈ 0.0705 nm/s
	const minWindComponent = -128.0 / windVecScale // ≈ -0.0711 nm/s

	return Sample{
		WindSample: WindSample{
			windVec: [2]int8{
				int8(math.Round(math.Clamp(windVec[0], minWindComponent, maxWindComponent) * windVecScale)),
				int8(math.Round(math.Clamp(windVec[1], minWindComponent, maxWindComponent) * windVecScale)),
			},
		},
		temperature: int8(math.Round(math.Clamp(temperature, -128, 127))),
		dewpoint:    int8(math.Round(math.Clamp(dewpoint, -128, 127))),
		pressure:    uint8(math.Round(math.Clamp((pressure-pressureMin)*255/(pressureMax-pressureMin), 0, 255))),
	}
}

func MakeStandardSampleForAltitude(alt float32) Sample {
	altMeters := alt * 0.3048

	// Temperature decreasing linearly with altitude
	const seaLevelTempC = 15.0       // ISA temperature in C
	const lapseRate = -0.0065        // lapse rate in troposphere: -6.5°C per 1000m
	const seaLevelPressure = 1013.25 // Sea level standard pressure in mb
	temperature := seaLevelTempC + lapseRate*altMeters

	// Barometric formula for pressure in troposphere
	// P = P0 * (T/T0)^(g*M/(R*L))
	// where exponent = 5.25588 for standard atmosphere
	const seaLevelTempK = 288.15 // ISA temperature in K
	tempRatio := (seaLevelTempK + lapseRate*altMeters) / seaLevelTempK
	pressure := seaLevelPressure * math.Pow(tempRatio, 5.25588)

	// Standard atmosphere assumes dry air, so dewpoint is well below temperature
	// Set dewpoint 20°C below temperature as a reasonable approximation
	dewpoint := temperature - 20

	// TODO: This uses the troposphere model regardless of altitude.
	// Should be updated to handle stratosphere (above 36,089 ft) if
	// higher altitudes become important in the future.

	return MakeSample([2]float32{0, 0}, temperature, dewpoint, pressure)
}

func (s WindSample) WindDirection() math.TrueHeading {
	// WindVec is a velocity vector (direction air is moving). To report
	// the meteorological "wind FROM" direction, we take the opposite of
	// the direction the velocity vector points.
	return math.OppositeHeading(math.VectorHeading(s.WindVec()))
}

func (s WindSample) WindSpeed() float32 { // returns knots
	l := math.Length2f(s.WindVec())
	return l * 3600 /* seconds -> hour */
}

// Deflection calculates the crab angle needed to compensate for wind.
// v is the desired ground track velocity vector (direction * groundspeed, in nm/hr).
// Returns the angle that should be subtracted from the track heading to get
// the aircraft heading that achieves that ground track.
func (s WindSample) Deflection(v [2]float32) float32 {
	wvec := s.WindVec()
	// air_velocity = ground_velocity - wind, since ground = air + wind.
	vAir := math.Sub2f(v, math.Scale2f(wvec, 3600))

	vn, vAirN := math.Normalize2f(v), math.Normalize2f(vAir)
	deflection := math.Degrees(math.AngleBetween(vn, vAirN))
	// If air velocity is to the left of the track (negative cross product),
	// the deflection should be positive so that hdg -= deflection turns left.
	if vn[0]*vAirN[1]-vn[1]*vAirN[0] < 0 {
		deflection = -deflection
	}

	return deflection
}

// Component calculates the wind component along a given course in knots.
// Positive values indicate tailwind, negative values indicate headwind.
func (s WindSample) Component(course math.TrueHeading) float32 {
	courseVec := math.HeadingVector(course)
	wvec := s.WindVec()
	windSpeed := math.Length2f(wvec) * 3600
	windDir := math.Normalize2f(wvec)
	return math.Dot(courseVec, windDir) * windSpeed
}

// GroundSpeed is True Air Speed (TAS) + winds aloft, and at least 1 knot to make math nice.
func (s WindSample) GroundSpeed(tas float32, course math.TrueHeading) float32 {
	windVec := math.Scale2f(s.WindVec(), 3600) // nm/s to knots
	courseVec := math.HeadingVector(course)
	tailwind := math.Dot(windVec, courseVec)
	crosswind := windVec[0]*courseVec[1] - windVec[1]*courseVec[0]
	// Crabbing into the crosswind leaves sqrt(tas^2 - crosswind^2) along the course
	// Inner max: crosswind is stronger than tas, the aircraft can't hold its course
	// Outer max: at least 1 knot when headwind is stronger than the aircraft
	return max(math.Sqrt(max(tas*tas-crosswind*crosswind, 0))+tailwind, 1)
}

func (s Sample) String() string {
	return fmt.Sprintf("Wind %03d at %d, temp %.1fC, dewpoint %.1fC (%.1f%% rel. humidity), pressure %.1f mb",
		int(s.WindDirection()), int(s.WindSpeed()+0.5), s.Temperature().Celsius(), s.Dewpoint().Celsius(), s.RelativeHumidity(), s.Pressure())
}

func (s Sample) RelativeHumidity() float32 {
	// Magnus formula constants
	// Use dewpoint to determine if we're dealing with ice or water
	dewpoint := s.Dewpoint().Celsius()
	temperature := s.Temperature().Celsius()

	a := util.Select(dewpoint > 0, float32(17.625), float32(21.875))
	b := util.Select(dewpoint > 0, float32(243.04), float32(265.5))

	// Calculate saturation vapor pressure at dew point (neglecting 6.1094
	// factor, which will cancel out in the division below).
	vpDew := math.FastExp((a * dewpoint) / (b + dewpoint))

	// Saturation vapor pressure at temperature (also neglecting 6.1094 factor).
	aTemp := util.Select(temperature > 0, float32(17.625), float32(21.875))
	bTemp := util.Select(temperature > 0, float32(243.04), float32(265.5))
	vpTemp := math.FastExp((aTemp * temperature) / (bTemp + temperature))

	rh := 100 * (vpDew / vpTemp)

	return math.Clamp(rh, 0, 100)
}

func LerpSample(x float32, s0, s1 Sample) Sample {
	windVec := math.Lerp2f(x, s0.WindVec(), s1.WindVec())
	temperature := math.Lerp(x, s0.Temperature().Celsius(), s1.Temperature().Celsius())
	dewpoint := math.Lerp(x, s0.Dewpoint().Celsius(), s1.Dewpoint().Celsius())
	pressure := math.Lerp(x, s0.Pressure(), s1.Pressure())
	return MakeSample(windVec, temperature, dewpoint, pressure)
}

func MakeAtmosGrid(sampleStacks map[math.Point2LL]*AtmosSampleStack) *AtmosGrid {
	g := &AtmosGrid{
		AltRange: [2]float32{1e18, -1e18}, // will fix up from actual data below
	}

	// Check if region crosses date line (longitude span > 180°).
	// If so, shift longitudes by 180° so the grid doesn't span the globe.
	minLon, maxLon := float32(180), float32(-180)
	for loc := range sampleStacks {
		if loc[0] < minLon {
			minLon = loc[0]
		}
		if loc[0] > maxLon {
			maxLon = loc[0]
		}
	}
	if maxLon-minLon > 180 {
		g.lonShift = 180
	}

	// Compute extent with shifted coordinates if needed
	shiftedKeys := func(yield func(math.Point2LL) bool) {
		for loc := range sampleStacks {
			shifted := loc
			if g.lonShift != 0 {
				shifted[0] += g.lonShift
				if shifted[0] > 180 {
					shifted[0] -= 360
				} else if shifted[0] < -180 {
					shifted[0] += 360
				}
			}
			if !yield(shifted) {
				return
			}
		}
	}
	g.Extent = math.Extent2DFromSeq(shiftedKeys)

	// Handle degenerate extent (single point or collinear points)
	const minExtent float32 = 0.1 // ~6nm minimum extent
	center := g.Extent.Center()
	if g.Extent.Width() < minExtent {
		g.Extent.P0[0] = center[0] - minExtent/2
		g.Extent.P1[0] = center[0] + minExtent/2
	}
	if g.Extent.Height() < minExtent {
		g.Extent.P0[1] = center[1] - minExtent/2
		g.Extent.P1[1] = center[1] + minExtent/2
	}

	// Compute cell size based on facility type.
	nmPerLongitude := math.NMPerLongitudeAt(math.Point2LL(g.Extent.Center()))
	widthNM := nmPerLongitude * g.Extent.Width()
	heightNM := 60 * g.Extent.Height()
	areaNM2 := widthNM * heightNM

	var xyDelta float32
	if areaNM2 > 50000 { // ARTCC (large area): use density-based cell size
		avgSpacing := math.Sqrt(areaNM2 / float32(len(sampleStacks)))
		xyDelta = avgSpacing * 2
	} else { // TRACON (small area): fixed 2nm cells
		xyDelta = 2
	}

	g.Res[0] = int(max(1, widthNM/xyDelta))
	g.Res[1] = int(max(1, heightNM/xyDelta))

	const metersToFeet = 3.28084
	for _, stack := range sampleStacks {
		for _, level := range stack.Levels {
			g.AltRange[0] = min(g.AltRange[0], level.Height*metersToFeet)
			g.AltRange[1] = max(g.AltRange[1], level.Height*metersToFeet)
		}
	}
	// roughly one level per 1000' feet (though nonlinearly distributed)
	g.Res[2] = 1 + int((g.AltRange[1]-g.AltRange[0]+500)/1000)

	g.Points = make([]Sample, g.Res[0]*g.Res[1]*g.Res[2])
	sumWt := make([]float32, g.Res[0]*g.Res[1]*g.Res[2])

	// Accumulate in float32 arrays before quantization
	numPoints := g.Res[0] * g.Res[1] * g.Res[2]
	sumWindVec := make([][2]float32, numPoints)
	sumTemperature := make([]float32, numPoints)
	sumDewpoint := make([]float32, numPoints)
	sumPressure := make([]float32, numPoints)

	// In xy, we accumulate to the nearest sample in the grid; for
	// z/altitude, we lerp along the non-uniform altitude spacing from the
	// original data. The points are taken in order since float addition
	// isn't associative: in map order, a cell that several points land in
	// would get sums whose last bits vary from one build of the grid to the
	// next.
	points := slices.SortedFunc(maps.Keys(sampleStacks), func(a, b math.Point2LL) int {
		return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]))
	})
	for _, p := range points {
		stack := sampleStacks[p]
		pg := g.PtToGrid(p)
		ipg := [2]int{int(math.Round(pg[0])), int(math.Round(pg[1]))}

		for z := range g.Res[2] {
			const feetToMeters = 0.3048
			altm := g.gridToAlt(z) * feetToMeters

			idx, ok := slices.BinarySearchFunc(stack.Levels[:], altm, func(s AtmosSample, alt float32) int {
				if s.Height < alt {
					return -1
				} else if s.Height > alt {
					return 1
				} else {
					return 0
				}
			})
			if !ok && idx > 0 {
				idx--
			}
			idx = math.Clamp(idx, 0, NumSampleLevels-2)

			s0, s1 := stack.Levels[idx], stack.Levels[idx+1]
			var t float32
			if s1.Height != s0.Height {
				t = (altm - s0.Height) / (s1.Height - s0.Height)
			}

			// Convert wind velocity from m/s to nm/s since the nav code all
			// works w.r.t nautical miles. AtmosSample.UComponent/VComponent
			// already store velocity vectors (direction air mass is moving),
			// which is what we need for simulation - the wind velocity is
			// added directly to the aircraft's velocity vector.
			const meterToNm = 0.0005399568
			v0 := [2]float32{s0.UComponent * meterToNm, s0.VComponent * meterToNm}
			v1 := [2]float32{s1.UComponent * meterToNm, s1.VComponent * meterToNm}
			gidx := ipg[0] + ipg[1]*g.Res[0] + z*g.Res[0]*g.Res[1]
			sumWindVec[gidx] = math.Add2f(sumWindVec[gidx], math.Lerp2f(t, v0, v1))

			sumTemperature[gidx] += math.Lerp(t, s0.Temperature.Celsius(), s1.Temperature.Celsius())
			sumDewpoint[gidx] += math.Lerp(t, s0.Dewpoint.Celsius(), s1.Dewpoint.Celsius())

			p0, p1 := PressureFromLevelIndex(idx), PressureFromLevelIndex(idx+1)
			sumPressure[gidx] += math.Lerp(t, p0, p1)

			sumWt[gidx]++
		}
	}

	// Normalize by weights and quantize to Sample
	for i, wt := range sumWt {
		if wt != 0 {
			windVec := math.Scale2f(sumWindVec[i], 1/wt)
			temperature := sumTemperature[i] / wt
			dewpoint := sumDewpoint[i] / wt
			pressure := sumPressure[i] / wt
			g.Points[i] = MakeSample(windVec, temperature, dewpoint, pressure)
		}
	}

	// METAR/local fallback grids may only have one sample point. Treat those as
	// uniform fields so consumers like STARS .WIND don't render empty grid cells
	// as zero wind.
	if len(sampleStacks) == 1 {
		for z := range g.Res[2] {
			var sample Sample
		findSample:
			for y := range g.Res[1] {
				for x := range g.Res[0] {
					idx := x + y*g.Res[0] + z*g.Res[0]*g.Res[1]
					if g.Points[idx].temperature != 0 || g.Points[idx].pressure != 0 {
						sample = g.Points[idx]
						break findSample
					}
				}
			}
			if sample.temperature == 0 && sample.pressure == 0 {
				continue
			}
			for y := range g.Res[1] {
				for x := range g.Res[0] {
					idx := x + y*g.Res[0] + z*g.Res[0]*g.Res[1]
					g.Points[idx] = sample
				}
			}
		}
	}

	return g
}

func (g *AtmosGrid) PtToGrid(p [2]float32) [2]float32 {
	// Apply longitude shift for date line crossing regions
	if g.lonShift != 0 {
		p[0] += g.lonShift
		if p[0] > 180 {
			p[0] -= 360
		} else if p[0] < -180 {
			p[0] += 360
		}
	}

	pg := math.Sub2f(p, g.Extent.P0)
	pg[0] *= float32(g.Res[0]) / g.Extent.Width()
	pg[1] *= float32(g.Res[1]) / g.Extent.Height()

	pg[0] = math.Clamp(pg[0]+0.5, 0, float32(g.Res[0]-1))
	pg[1] = math.Clamp(pg[1]+0.5, 0, float32(g.Res[1]-1))

	return pg
}

func (g *AtmosGrid) gridToAlt(z int) float32 {
	t := float32(z) / float32(g.Res[2]-1)
	t = math.Clamp(t, 0, 1)
	t *= t
	return math.Lerp(t, g.AltRange[0], g.AltRange[1])
}

// given an altitude, returns a continuous coordinate in z up to g.Res[2]-1
// where the fractional component represents the offset between the two
// altitudes that bracket [alt].
func (g *AtmosGrid) altToGrid(alt float32) float32 {
	if alt < g.AltRange[0] {
		return 0
	} else if alt > g.AltRange[1] {
		return float32(g.Res[2] - 1)
	} else {
		z := (alt - g.AltRange[0]) / (g.AltRange[1] - g.AltRange[0])
		z = math.Sqrt(z) // more precision near ground
		return z * float32(g.Res[2]-1)
	}
}

func (g *AtmosGrid) Lookup(p math.Point2LL, alt float32) (Sample, bool) {
	pg := g.PtToGrid(p)
	zg := g.altToGrid(alt)

	// Closest lookup for now
	ipg := [2]int{int(math.Round(pg[0])), int(math.Round(pg[1]))}
	izg := int(math.Round(zg))
	idx := ipg[0] + ipg[1]*g.Res[0] + izg*g.Res[0]*g.Res[1]

	if g.Points[idx].temperature == 0 && g.Points[idx].pressure == 0 {
		// No samples hit this one during the splat phase
		return Sample{}, false
	}
	return g.Points[idx], true
}

func (g *AtmosGrid) AltitudeForIndex(idx int) float32 {
	return g.gridToAlt(idx)
}

func (g *AtmosGrid) SamplesAtLevel(level, step int) iter.Seq2[math.Point2LL, Sample] {
	return func(yield func(math.Point2LL, Sample) bool) {
		for y := 0; y < g.Res[1]; y += step {
			ty := float32(y) / float32(g.Res[1])
			for x := 0; x < g.Res[0]; x += step {
				tx := float32(x) / float32(g.Res[0])
				idx := x + y*g.Res[0] + level*g.Res[0]*g.Res[1]

				p := math.Point2LL(g.Extent.Lerp([2]float32{tx, ty}))
				// Un-shift longitude for date line crossing regions
				if g.lonShift != 0 {
					p[0] -= g.lonShift
					if p[0] > 180 {
						p[0] -= 360
					} else if p[0] < -180 {
						p[0] += 360
					}
				}
				if !yield(p, g.Points[idx]) {
					return
				}
			}
		}
	}
}
