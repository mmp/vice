// wx/atmos.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// This is fairly specialized to our needs we ingest from: at each
// lat-long, we store a vertical stack of 40 levels with samples from the
// source HRRR files (wind direction, speed, temperature, dewpoint,
// height). The vertical indexing of is low to high where LevelIndexFromId
// and IdFromLevelIndex perform the indexing and its inverse.
const NumSampleLevels = 40

type AtmosByPoint struct {
	// Lat-longs to stack of levels
	SampleStacks map[math.Point2LL]*AtmosSampleStack
}

type AtmosSampleStack struct {
	Levels [NumSampleLevels]AtmosSample
}

// AtmosSample stores wind as velocity vectors (direction the air mass is moving).
// UComponent is the eastward wind velocity in m/s (positive = moving east).
// VComponent is the northward wind velocity in m/s (positive = moving north).
// These match the standard GRIB2 UGRD/VGRD convention.
type AtmosSample struct {
	UComponent  float32        // eastward velocity m/s
	VComponent  float32        // northward velocity m/s
	Temperature av.Temperature // temperature
	Dewpoint    av.Temperature // dewpoint
	Height      float32        // geopotential height (meters)
}

// For storage, this information is encoded in structure-of-arrays format,
// which makes it more compressible.
type AtmosByPointSOA struct {
	Lat, Long []float32
	Levels    [NumSampleLevels]AtmosLevelsSOA
}

const windHeightOffset = 500

type AtmosLevelsSOA struct {
	// All of the following are delta encoded
	Heading     []uint8 // degrees/2
	Speed       []uint8 // knots
	Temperature []int8  // Temperature in Celsius
	Dewpoint    []int8  // Dewpoint in Celsius
	Height      []uint8 // geopotential height (MSL) + windHeightOffset in meters
}

type AtmosByTime struct {
	SampleStacks map[time.Time]*AtmosSampleStack
}

// AtmosByTimeSOA stores atmospheric data for multiple time points
// at a single location (used for offline weather packaging)
type AtmosByTimeSOA struct {
	Times  []int64 // Delta-encoded Unix timestamps
	Levels [NumSampleLevels]AtmosLevelsSOA
}

func MakeAtmosByPoint() AtmosByPoint {
	return AtmosByPoint{SampleStacks: make(map[math.Point2LL]*AtmosSampleStack)}
}

func LevelIndexFromId(b []byte) int {
	// Very simple/limited atoi for just what we need
	atoi := func(b []byte) int {
		i := 0
		for _, d := range b {
			if d == ' ' {
				break
			}
			i *= 10
			i += int(d - '0')
		}
		return i
	}

	if !bytes.HasSuffix(b, []byte(" mb")) {
		return -1 // don't care
	} else if bytes.HasPrefix(b, []byte("1013")) { // 1013.2
		return 0
	} else if mb := atoi(b); mb >= 50 && mb <= 1000 {
		// We should be seeing values ranging from 50-1000 in steps of 25
		if (mb-50)%25 != 0 {
			panic("unexpected mb: " + string(b))
		}
		// First map 50 -> 0, 75 -> 1, ...
		i := (mb - 50) / 25
		// Reverse: 0 -> 38, 1 -> 37, ...
		i = 38 - i
		// Offset to account for 1013.2 at the start
		return 1 + i
	} else {
		panic("unexpected mb " + string(b))
	}
}

// PressureFromLevelIndex returns pressure in millibars at the level.
func PressureFromLevelIndex(i int) float32 {
	switch {
	case i == 0:
		return 1013.2
	case i >= 1 && i < NumSampleLevels:
		i -= 1
		i = 38 - i
		return float32(50 + 25*i)
	default:
		panic("unexpected level index " + strconv.Itoa(i))
	}
}

func uvToDirSpeed(u, v float32) (float32, float32) {
	dir := 270 - math.Degrees(math.Atan2(v, u))
	dir = math.NormalizeHeading(dir)

	spd := math.Sqrt(u*u+v*v) * 1.94384 // m/s-> knots

	return float32(dir), float32(spd)
}

func dirSpeedToUV(dir, speed float32) (float32, float32) {
	s := speed * 0.51444 // knots -> m/s
	d := math.Radians(dir)
	return -s * float32(math.Sin(d)), -s * float32(math.Cos(d))
}

// Generic function to convert sample stacks to SOA levels
func convertStacksToSOALevels[K comparable](stacks map[K]*AtmosSampleStack, keys []K) ([NumSampleLevels]AtmosLevelsSOA, error) {
	var levels [NumSampleLevels]AtmosLevelsSOA

	for _, key := range keys {
		stack := stacks[key]
		for i, level := range stack.Levels {
			hdg, spd := uvToDirSpeed(level.UComponent, level.VComponent)
			if hdg < 0 || hdg > 360 {
				return levels, fmt.Errorf("bad heading: %f not in 0-360", hdg)
			}
			if spd < 0 || spd > 255 {
				return levels, fmt.Errorf("bad speed: %f not in 0-255", spd)
			}
			levels[i].Heading = append(levels[i].Heading, uint8(math.Round(hdg+1)/2))
			levels[i].Speed = append(levels[i].Speed, uint8(math.Round(spd)))

			tc := level.Temperature.Celsius()
			tq := int(math.Round(tc))
			if tq < -128 || tq > 127 {
				return levels, fmt.Errorf("bad temperature: %d not in -128-127", tq)
			}
			levels[i].Temperature = append(levels[i].Temperature, int8(tq))

			dc := level.Dewpoint.Celsius()
			dq := int(math.Round(dc))
			if dq < -128 || dq > 127 {
				return levels, fmt.Errorf("bad dewpoint: %d not in -128-127", dq)
			}
			levels[i].Dewpoint = append(levels[i].Dewpoint, int8(dq))

			h := level.Height + windHeightOffset // deal with below sea level
			h = (h + 50) / 100                   // 100s of meters
			// Clamp to uint8 range. Heights below -windHeightOffset can
			// occur at the 1013.2 mb level near hurricanes with very low
			// central pressure (the isobaric surface is well underground).
			// Aircraft don't fly at these altitudes so clamping is fine.
			h = math.Clamp(h, 0, 255)
			levels[i].Height = append(levels[i].Height, uint8(h))
		}
	}

	// Delta encode all levels
	for i := range levels {
		levels[i].Heading = util.DeltaEncode(levels[i].Heading)
		levels[i].Speed = util.DeltaEncode(levels[i].Speed)
		levels[i].Temperature = util.DeltaEncode(levels[i].Temperature)
		levels[i].Dewpoint = util.DeltaEncode(levels[i].Dewpoint)
		levels[i].Height = util.DeltaEncode(levels[i].Height)
	}

	return levels, nil
}

// deltaDecodeLevels returns a delta-decoded copy of the given SOA levels.
func deltaDecodeLevels(levels [NumSampleLevels]AtmosLevelsSOA) [NumSampleLevels]AtmosLevelsSOA {
	var decoded [NumSampleLevels]AtmosLevelsSOA
	for i := range levels {
		decoded[i].Heading = util.DeltaDecode(levels[i].Heading)
		decoded[i].Speed = util.DeltaDecode(levels[i].Speed)
		decoded[i].Temperature = util.DeltaDecode(levels[i].Temperature)
		decoded[i].Dewpoint = util.DeltaDecode(levels[i].Dewpoint)
		decoded[i].Height = util.DeltaDecode(levels[i].Height)
	}
	return decoded
}

// sampleAt reconstructs the i'th sample from delta-decoded level arrays.
func (l AtmosLevelsSOA) sampleAt(i int) AtmosSample {
	s := AtmosSample{
		Temperature: av.MakeTemperatureFromCelsius(float32(l.Temperature[i])),
		Dewpoint:    av.MakeTemperatureFromCelsius(float32(l.Dewpoint[i])),
		Height:      float32(l.Height[i])*100 - windHeightOffset,
	}
	s.UComponent, s.VComponent = dirSpeedToUV(float32(l.Heading[i])*2, float32(l.Speed[i]))
	return s
}

// Generic function to convert SOA levels back to sample stacks
func convertSOALevelsToStacks[K comparable](levels [NumSampleLevels]AtmosLevelsSOA, keys []K) (map[K]*AtmosSampleStack, error) {
	decodedLevels := deltaDecodeLevels(levels)

	stacks := make(map[K]*AtmosSampleStack)
	for i, key := range keys {
		var stack AtmosSampleStack
		for j, level := range decodedLevels {
			stack.Levels[j] = level.sampleAt(i)
		}

		stacks[key] = &stack
	}

	return stacks, nil
}

func (ap AtmosByPoint) ToSOA() (AtmosByPointSOA, error) {
	soa := AtmosByPointSOA{}

	pts := slices.Collect(maps.Keys(ap.SampleStacks))
	slices.SortFunc(pts, func(a, b math.Point2LL) int {
		if a[0] < b[0] {
			return -1
		} else if a[0] > b[0] {
			return 1
		} else if a[1] < b[1] {
			return -1
		} else if a[1] > b[1] {
			return 1
		}
		return 0
	})

	for _, pt := range pts {
		soa.Long = append(soa.Long, pt[0])
		soa.Lat = append(soa.Lat, pt[1])
	}

	var err error
	soa.Levels, err = convertStacksToSOALevels(ap.SampleStacks, pts)
	return soa, err
}

func (atsoa AtmosByPointSOA) ToAOS() AtmosByPoint {
	at := MakeAtmosByPoint()

	// Create keys for the conversion
	var keys []math.Point2LL
	for i := range atsoa.Lat {
		keys = append(keys, math.Point2LL{atsoa.Long[i], atsoa.Lat[i]})
	}

	stacks, err := convertSOALevelsToStacks(atsoa.Levels, keys)
	if err != nil {
		// This shouldn't happen with well-formed data, but if it does, return empty AtmosByPoint
		return at
	}

	at.SampleStacks = stacks
	return at
}

func (at AtmosByTime) ToSOA() (AtmosByTimeSOA, error) {
	soa := AtmosByTimeSOA{}

	times := slices.Collect(maps.Keys(at.SampleStacks))
	slices.SortFunc(times, func(a, b time.Time) int { return a.Compare(b) })

	soa.Times = util.DeltaEncodeTimes(times)

	var err error
	soa.Levels, err = convertStacksToSOALevels(at.SampleStacks, times)
	return soa, err
}

func (atsoa AtmosByTimeSOA) ToAOS() AtmosByTime {
	at := AtmosByTime{SampleStacks: make(map[time.Time]*AtmosSampleStack)}

	times := util.DeltaDecodeTimes(atsoa.Times)

	stacks, err := convertSOALevelsToStacks(atsoa.Levels, times)
	if err != nil {
		// This shouldn't happen with well-formed data, but if it does, return empty AtmosByTime
		return at
	}

	at.SampleStacks = stacks
	return at
}

// GetWindsAloftAtTime returns wind direction (true heading, degrees) and speed (knots)
// at the given altitude for the given time. If no data is available, ok is false.
// Uses linear interpolation between pressure levels.
func (at *AtmosByTime) GetWindsAloftAtTime(t time.Time, altitudeFeet float32) (direction, speed float32, ok bool) {
	if at == nil || len(at.SampleStacks) == 0 {
		return 0, 0, false
	}

	// Find the sample stack at or before the requested time
	var bestTime time.Time
	var bestStack *AtmosSampleStack
	for stackTime, stack := range at.SampleStacks {
		if stackTime.Before(t) || stackTime.Equal(t) {
			if bestTime.IsZero() || stackTime.After(bestTime) {
				bestTime = stackTime
				bestStack = stack
			}
		}
	}

	if bestStack == nil {
		return 0, 0, false
	}

	// Convert altitude to meters
	const feetToMeters = 0.3048
	altMeters := altitudeFeet * feetToMeters

	// Find the two levels that bracket our altitude
	idx, _ := slices.BinarySearchFunc(bestStack.Levels[:], altMeters, func(s AtmosSample, alt float32) int {
		if s.Height < alt {
			return -1
		} else if s.Height > alt {
			return 1
		}
		return 0
	})

	// Clamp index to valid range (need at least idx-1 and idx for interpolation)
	idx = math.Clamp(idx, 1, NumSampleLevels-1)

	// Get the two levels and interpolate
	s0 := bestStack.Levels[idx-1]
	s1 := bestStack.Levels[idx]

	// Interpolation factor
	var interpT float32
	if s1.Height != s0.Height {
		interpT = (altMeters - s0.Height) / (s1.Height - s0.Height)
	}
	interpT = math.Clamp(interpT, 0, 1)

	// Interpolate U and V components
	u := math.Lerp(interpT, s0.UComponent, s1.UComponent)
	v := math.Lerp(interpT, s0.VComponent, s1.VComponent)

	// Convert to direction and speed
	direction, speed = uvToDirSpeed(u, v)
	return direction, speed, true
}

// Heights outside this range get clamped by the encoder. This happens at the
// 1013.2 mb level over very low-pressure systems (the isobaric surface is
// underground) and, in principle, at very high altitudes. Aircraft don't fly
// at either extreme, so clamping is harmless — but the round-trip check needs
// to know to skip these values.
const (
	minRepresentableHeight = -windHeightOffset - 50 // -550m: below this, encoder clamps to 0
	maxRepresentableHeight = 255*100 - windHeightOffset
)

// CheckAtmosConversion verifies that round-tripping through the SOA encoding
// preserves the data within quantization tolerances. The returned clampedHeights
// counts samples whose Height was outside the encoder's representable range
// (and thus lost precision); callers may want to log a warning if non-zero.
func CheckAtmosConversion(at AtmosByPoint, soa AtmosByPointSOA) (clampedHeights int, err error) {
	// Decode the SOA levels directly rather than materializing a second
	// complete AtmosByPoint via ToAOS.
	if len(soa.Lat) != len(at.SampleStacks) {
		return 0, fmt.Errorf("mismatch in number of entries %d - %d", len(at.SampleStacks), len(soa.Lat))
	}
	decoded := deltaDecodeLevels(soa.Levels)
	for pi := range soa.Lat {
		p := math.Point2LL{soa.Long[pi], soa.Lat[pi]}
		stack, ok := at.SampleStacks[p]
		if !ok {
			return clampedHeights, fmt.Errorf("missing point in SampleStacks map %v", p)
		}
		for i := range stack.Levels {
			sl, ckl := stack.Levels[i], decoded[i].sampleAt(pi)

			d, s := uvToDirSpeed(sl.UComponent, sl.VComponent)
			cd, cs := uvToDirSpeed(ckl.UComponent, ckl.VComponent)
			if s >= 1 { // don't worry about direction for idle winds
				if math.HeadingDifference(d, cd) > 2 {
					fmt.Printf("SL: %+v\n", sl)
					fmt.Printf("Dir %f spd %f\n", d, s)

					fmt.Printf("CK: %+v\n", ckl)
					fmt.Printf("Dir %f spd %f\n", cd, cs)

					return clampedHeights, fmt.Errorf("Direction mismatch round trip %f - %f", d, cd)
				}
			}

			if math.Abs(s-cs) > 1 {
				fmt.Printf("SL: %+v\n", sl)
				fmt.Printf("Dir %f spd %f\n", d, s)

				fmt.Printf("CK: %+v\n", ckl)
				fmt.Printf("Dir %f spd %f\n", cd, cs)

				return clampedHeights, fmt.Errorf("Speed mismatch round trip %f - %f", s, cs)
			}

			if math.Abs(sl.Temperature.Kelvin()-ckl.Temperature.Kelvin()) > 0.51 {
				return clampedHeights, fmt.Errorf("Temperature mismatch round trip %f - %f", sl.Temperature.Kelvin(), ckl.Temperature.Kelvin())
			}
			if math.Abs(sl.Dewpoint.Kelvin()-ckl.Dewpoint.Kelvin()) > 0.51 {
				return clampedHeights, fmt.Errorf("Dewpoint mismatch round trip %f - %f", sl.Dewpoint.Kelvin(), ckl.Dewpoint.Kelvin())
			}
			if sl.Height < minRepresentableHeight || sl.Height > maxRepresentableHeight {
				clampedHeights++
			} else if math.Abs(sl.Height-ckl.Height) > 51 {
				return clampedHeights, fmt.Errorf("Height mismatch round trip %f - %f", sl.Height, ckl.Height)
			}
		}
	}
	return clampedHeights, nil
}

func (ap AtmosByPoint) GetGrid() *AtmosGrid {
	return MakeAtmosGrid(ap.SampleStacks)
}

// Average returns the vertical profile averaged over all of the grid's
// sample points, or nil if the grid is empty. Averaging the stored samples
// rather than the ones the grid was built from means the result depends only
// on the stored object, so recreating it later gives the same answer.
func (atsoa AtmosByPointSOA) Average() *AtmosSampleStack {
	n := len(atsoa.Lat)
	if n == 0 {
		return nil
	}

	decoded := deltaDecodeLevels(atsoa.Levels)

	avgStack := &AtmosSampleStack{}
	for level := range NumSampleLevels {
		var avgUComponent, avgVComponent, avgTemperature, avgDewpoint, avgHeight float32

		for i := range n {
			sample := decoded[level].sampleAt(i)
			avgUComponent += sample.UComponent
			avgVComponent += sample.VComponent
			avgTemperature += sample.Temperature.Kelvin()
			avgDewpoint += sample.Dewpoint.Kelvin()
			avgHeight += sample.Height
		}

		nf := float32(n)
		avgStack.Levels[level] = AtmosSample{
			UComponent:  avgUComponent / nf,
			VComponent:  avgVComponent / nf,
			Temperature: av.MakeTemperatureFromKelvin(avgTemperature / nf),
			Dewpoint:    av.MakeTemperatureFromKelvin(avgDewpoint / nf),
			Height:      avgHeight / nf,
		}
	}

	return avgStack
}

// MakeFallbackAtmosFromMETAR creates a simple AtmosByPointSOA from METAR wind data.
// This is used as a fallback when actual atmospheric data is not available for a facility.
// The resulting grid has a single point at the specified location with uniform wind
// at all altitude levels based on the METAR surface wind.
func MakeFallbackAtmosFromMETAR(metar METAR, location math.Point2LL) (*AtmosByPointSOA, error) {
	// Get wind direction and speed from METAR
	var windDir float32
	if metar.WindDir != nil {
		windDir = float32(*metar.WindDir)
	} else {
		// Variable winds - use zero wind
		windDir = 0
	}
	windSpeed := float32(metar.WindSpeed)

	// Convert wind direction and speed to U/V components
	u, v := dirSpeedToUV(windDir, windSpeed)

	// Use METAR temperature and dewpoint
	tempK := metar.Temperature.Kelvin()
	dewpointK := metar.Dewpoint.Kelvin()

	// Create a sample stack with uniform wind at all levels
	stack := &AtmosSampleStack{}
	for i := range NumSampleLevels {
		// Calculate height for this pressure level using ISA
		pressure := PressureFromLevelIndex(i)
		height := pressureToHeight(pressure)

		// Adjust temperature for altitude using ISA lapse rate
		// Only apply adjustment above surface level
		altMeters := height
		const lapseRate = -0.0065 // -6.5°C per 1000m
		tempAdjust := lapseRate * altMeters
		adjustedTempK := tempK + tempAdjust
		adjustedDewpointK := dewpointK + tempAdjust

		stack.Levels[i] = AtmosSample{
			UComponent:  u,
			VComponent:  v,
			Temperature: av.MakeTemperatureFromKelvin(adjustedTempK),
			Dewpoint:    av.MakeTemperatureFromKelvin(adjustedDewpointK),
			Height:      height,
		}
	}

	// Create AtmosByPoint with single point
	ap := MakeAtmosByPoint()
	ap.SampleStacks[location] = stack

	// Convert to SOA format
	soa, err := ap.ToSOA()
	if err != nil {
		return nil, err
	}

	return &soa, nil
}

// pressureToHeight converts pressure in millibars to geopotential height in meters
// using the barometric formula for standard atmosphere.
func pressureToHeight(pressure float32) float32 {
	const seaLevelPressure = 1013.25
	const seaLevelTempK = 288.15
	const lapseRate = 0.0065 // K/m (positive for formula)

	// Inverse of barometric formula: h = (T0/L) * (1 - (P/P0)^(R*L/(g*M)))
	// where exponent = 1/5.25588 ≈ 0.190284
	ratio := math.Pow(pressure/seaLevelPressure, 0.190284)
	height := (seaLevelTempK / lapseRate) * (1 - ratio)

	return height
}
