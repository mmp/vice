// aviation/aircraft.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

type AircraftPerformance struct {
	Name string `json:"name"`
	ICAO string `json:"icao"`
	// engines, weight class, category
	WeightClass string  `json:"weightClass"`
	Ceiling     float32 `json:"ceiling"`
	Engine      struct {
		// AircraftType is "P" for piston, "T" for turboprop, "J" for jet, and
		// "H" for rotorcraft.
		AircraftType string `json:"type"`
		Number       int    `json:"number"`
	} `json:"engines"`
	Rate struct {
		Climb      float32 `json:"climb"` // ft / minute; reduce by 500 after alt 5000 if this is >=2500
		Descent    float32 `json:"descent"`
		Accelerate float32 `json:"accelerate"` // kts / 2 seconds
		Decelerate float32 `json:"decelerate"`
	} `json:"rate"`
	Category struct {
		SRS   int    `json:"srs"`
		LAHSO int    `json:"lahso"`
		CWT   string `json:"cwt"`
	}
	Runway struct {
		Takeoff float32 `json:"takeoff"` // nm
		Landing float32 `json:"landing"` // nm
	} `json:"runway"`
	Speed struct {
		Min        float32 `json:"min"`
		V2         float32 `json:"v2"`
		Landing    float32 `json:"landing"`
		CruiseTAS  float32 `json:"cruise"`
		CruiseMach float32 `json:"cruiseM"`
		MaxTAS     float32 `json:"max"`
		MaxMach    float32 `json:"maxM"`
	} `json:"speed"`
	Turn struct {
		MaxBankAngle float32 `json:"maxBankAngle"`
		MaxBankRate  float32 `json:"maxBankRate"`
	}
	Capacity struct {
		Passengers int `json:"passengers"`
		FuelPounds int `json:"fuel_pounds"`
	} `json:"capacity"`
}

// CanReach reports whether the aircraft can fly as fast as ias, an
// indicated airspeed, at some altitude. Its maximum indicated airspeed is
// highest at sea level, where indicated and true airspeed are the same.
func (ap AircraftPerformance) CanReach(ias float32) bool {
	return ias <= ap.Speed.MaxTAS
}

// WithinCeiling reports whether the aircraft can climb to alt, in feet.
func (ap AircraftPerformance) WithinCeiling(alt int) bool {
	return float32(alt) <= ap.Ceiling
}

// MinimumSpeed returns the slowest indicated airspeed the aircraft will fly.
// The performance database sometimes has a minimum speed above the landing
// speed; the landing speed wins so the aircraft can slow to it on final.
func (ap AircraftPerformance) MinimumSpeed() float32 {
	return min(ap.Speed.Min, ap.Speed.Landing)
}

// baseApproachSpeed returns a reasonable final approach speed for this
// aircraft type. If landing speed is available, a small buffer above that
// speed is used. Otherwise V2 or a default is returned.
func (ap AircraftPerformance) baseApproachSpeed() float32 {
	if ap.Speed.Landing > 0 {
		return ap.Speed.Landing + 5
	} else if ap.Speed.V2 > 0 {
		return 1.25 * ap.Speed.V2
	} else {
		return 120
	}
}

// ApproachSpeed returns the final approach speed including wind
// additives. The runway heading is used to compute the headwind component
// of the provided wind. Jets and turboprops add half the headwind plus the
// full gust factor (not to exceed 20 knots). Pistons add half the gust
// factor... I suppose we should also add a max additive but most pistons
// won't be landing in very windy conditions
func (ap AircraftPerformance) ApproachSpeed(windDirection, windSpeed, windGust float32, runwayHeading float32) float32 {
	gustFactor := max(0, windGust-windSpeed)

	additive := float32(0)
	switch ap.Engine.AircraftType {
	case "J", "T":
		diff := math.HeadingDifference(windDirection, runwayHeading)
		headwind := max(0, float32(windSpeed)*math.Cos(math.Radians(diff)))
		additive = min(headwind/2+gustFactor, 20)
	case "P":
		additive = gustFactor / 2
	}

	return ap.baseApproachSpeed() + additive
}

///////////////////////////////////////////////////////////////////////////
// CWT functions

// cwtApproachSeparation returns the raw CWT approach separation table value.
// If 0 is returned, minimum radar separation should be used.
func cwtApproachSeparation(front, back string) float32 {
	if len(front) != 1 || front[0] < 'A' || front[0] > 'I' {
		return 10
	}
	if len(back) != 1 || back[0] < 'A' || back[0] > 'I' {
		return 10
	}

	f, b := front[0]-'A', back[0]-'A'

	// 7110.126B TBL 5-5-2
	cwtOnApproachLookUp := [9][9]float32{ // [front][back]
		{0, 5, 6, 6, 7, 7, 7, 8, 8},       // Behind A
		{0, 3, 4, 4, 5, 5, 5, 5, 6},       // Behind B
		{0, 0, 0, 0, 3.5, 3.5, 3.5, 5, 6}, // Behind C
		{0, 3, 4, 4, 5, 5, 5, 6, 6},       // Behind D
		{0, 0, 0, 0, 0, 0, 0, 0, 4},       // Behind E
		{0, 0, 0, 0, 0, 0, 0, 0, 4},       // Behind F
		{0, 0, 0, 0, 0, 0, 0, 0, 0},       // Behind G
		{0, 0, 0, 0, 0, 0, 0, 0, 0},       // Behind H
		{0, 0, 0, 0, 0, 0, 0, 0, 0},       // Behind I
	}
	return cwtOnApproachLookUp[f][b]
}

// CWTApproachSeparation returns the required approach separation between
// aircraft of the given CWT categories. When the CWT table specifies no
// extra wake turbulence separation (0), minimum radar separation applies:
// 2.5 NM on eligible runways, 3 NM otherwise.
func CWTApproachSeparation(frontCWT, backCWT string, eligible25nm bool) float32 {
	sep := cwtApproachSeparation(frontCWT, backCWT)
	if sep == 0 {
		sep = float32(util.Select(eligible25nm, 2.5, 3))
	}
	return sep
}

// CWTDirectlyBehindSeparation returns the required separation between
// aircraft of the two given CWT categories. If 0 is returned, minimum
// radar separation should be used.
func CWTDirectlyBehindSeparation(front, back string) float32 {
	if len(front) != 1 || front[0] < 'A' || front[0] > 'I' {
		return 10
	}
	if len(back) != 1 || back[0] < 'A' || back[0] > 'I' {
		return 10
	}

	f, b := front[0]-'A', back[0]-'A'

	// 7110.126B TBL 5-5-1
	cwtBehindLookup := [9][9]float32{ // [front][back]
		{0, 5, 6, 6, 7, 7, 7, 8, 8},       // Behind A
		{0, 3, 4, 4, 5, 5, 5, 5, 5},       // Behind B
		{0, 0, 0, 0, 3.5, 3.5, 3.5, 5, 5}, // Behind C
		{0, 3, 4, 4, 5, 5, 5, 5, 5},       // Behind D
		{0, 0, 0, 0, 0, 0, 0, 0, 4},       // Behind E
		{0, 0, 0, 0, 0, 0, 0, 0, 0},       // Behind F
		{0, 0, 0, 0, 0, 0, 0, 0, 0},       // Behind G
		{0, 0, 0, 0, 0, 0, 0, 0, 0},       // Behind H
		{0, 0, 0, 0, 0, 0, 0, 0, 0},       // Behind I
	}
	return cwtBehindLookup[f][b]
}

///////////////////////////////////////////////////////////////////////////

// AircraftClass is a bitmask selecting aircraft for route matching: by engine
// type, or for jets by weight, since heavies are routed differently at some
// facilities. In JSON it is a string or array of strings among "prop",
// "turboprop", "jet", "heavy", and "nonheavy", where "jet" covers both jet
// classes; the zero value admits every aircraft.
type AircraftClass uint8

const (
	AircraftClassProp AircraftClass = 1 << iota
	AircraftClassTurboprop
	AircraftClassHeavyJet
	AircraftClassNonheavyJet
)

var aircraftClassNames = map[string]AircraftClass{
	"prop":      AircraftClassProp,
	"turboprop": AircraftClassTurboprop,
	"jet":       AircraftClassHeavyJet | AircraftClassNonheavyJet,
	"heavy":     AircraftClassHeavyJet,
	"nonheavy":  AircraftClassNonheavyJet,
}

// AircraftClassOf returns the class an aircraft type falls in, or zero if the
// type is unknown.
func AircraftClassOf(db Database, acType string) AircraftClass {
	perf, ok := db.AircraftPerformance(acType)
	if !ok {
		return 0
	}
	switch perf.Engine.AircraftType {
	case "P":
		return AircraftClassProp
	case "T":
		return AircraftClassTurboprop
	case "J":
		if perf.WeightClass == "H" || perf.WeightClass == "J" {
			return AircraftClassHeavyJet
		}
		return AircraftClassNonheavyJet
	}
	return 0
}

// Matches reports whether the aircraft type falls in the class; an
// unrestricted class matches every type and an unknown type matches no
// restricted class.
func (c AircraftClass) Matches(db Database, acType string) bool {
	return c == 0 || c&AircraftClassOf(db, acType) != 0
}

// expand returns the classes the value admits, spelling out the every-aircraft
// meaning of the zero value.
func (c AircraftClass) expand() AircraftClass {
	if c == 0 {
		return AircraftClassProp | AircraftClassTurboprop | AircraftClassHeavyJet | AircraftClassNonheavyJet
	}
	return c
}

// coveredBy reports whether every class the value admits is set in the given
// bitmask of classes, which unlike an AircraftClass means just the ones it has
// set: a zero mask covers nothing.
func (c AircraftClass) coveredBy(classes AircraftClass) bool {
	return c.expand()&^classes == 0
}

func (c *AircraftClass) UnmarshalJSON(b []byte) error {
	var names []string
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		names = []string{s}
	} else if err := json.Unmarshal(b, &names); err != nil {
		return err
	}

	*c = 0
	for _, name := range names {
		class, ok := aircraftClassNames[name]
		if !ok {
			return fmt.Errorf("%q: unknown aircraft class; options: %s", name,
				strings.Join(util.SortedMapKeys(aircraftClassNames), ", "))
		}
		*c |= class
	}
	return nil
}

// names returns the class names the value admits; empty for the
// unrestricted zero value.
func (c AircraftClass) names() []string {
	var names []string
	if c&AircraftClassProp != 0 {
		names = append(names, "prop")
	}
	if c&AircraftClassTurboprop != 0 {
		names = append(names, "turboprop")
	}
	switch c & (AircraftClassHeavyJet | AircraftClassNonheavyJet) {
	case AircraftClassHeavyJet | AircraftClassNonheavyJet:
		names = append(names, "jet")
	case AircraftClassHeavyJet:
		names = append(names, "heavy")
	case AircraftClassNonheavyJet:
		names = append(names, "nonheavy")
	}
	return names
}

func (c AircraftClass) String() string {
	return strings.Join(c.names(), ", ")
}

func (c AircraftClass) MarshalJSON() ([]byte, error) {
	names := c.names()
	if len(names) == 1 {
		return json.Marshal(names[0])
	}
	return json.Marshal(names)
}

// CheckJSON implements util.JSONChecker; class values are validated during
// unmarshaling.
func (c *AircraftClass) CheckJSON(json any) bool {
	return util.TypeCheckJSON[string](json) || util.TypeCheckJSON[[]string](json)
}
