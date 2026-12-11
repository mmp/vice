// aviation/runway.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mmp/vice/math"
)

type Runway struct {
	Id      RunwayID
	Heading math.MagneticHeading
	// Threshold is the landing threshold point: the displaced threshold
	// where the runway has one, as the CIFP gives it.
	Threshold math.Point2LL
	// Start is where a full-length takeoff roll begins: the runway's
	// extremity at its approach end, which is short of Threshold where
	// the threshold is displaced.
	Start                   math.Point2LL
	ThresholdCrossingHeight int // delta from elevation
	Elevation               int
}

// RunwayID names a runway end. A scenario can qualify the identifier,
// for example "13R.All" or "13R_AUTO".
type RunwayID string

// Base returns the physical identifier without the scenario configuration.
func (r RunwayID) Base() RunwayID {
	s := string(r)
	if i := strings.IndexAny(s, ".,_-"); i >= 0 {
		s = s[:i]
	}
	return RunwayID(strings.TrimSpace(s))
}

// SameRunway reports whether two configurations refer to the same runway end.
func (r RunwayID) SameRunway(other RunwayID) bool {
	return r.Base() == other.Base()
}

// RunwaySuffixes gives the spoken name of each letter suffix: those of
// ARINC 424 section 5.46, and the FAA's water, glider, ultralight, and
// STOL runway designators that the CIFP also uses.
var RunwaySuffixes = map[string]string{
	"L": "left", "R": "right", "C": "center", "T": "true",
	"W": "water", "G": "glider", "U": "ultralight", "S": "stol",
}

// Split returns the heading digits and the designator. A compass name has
// no digits. A three-digit assault strip has a two-digit heading and a
// one-digit suffix, so 011 and 11 identify different runways.
func (r RunwayID) Split() (digits, designator string) {
	s := string(r)
	n := 0
	for n < min(len(s), 2) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return s[:n], s[n:]
}

// ParseRunwayID reads one physical runway identifier in FAA or ARINC notation,
// without the ARINC field prefix RW.
func ParseRunwayID(s string) (RunwayID, bool) {
	r := RunwayID(s)
	digits, suffix := r.Split()
	if digits == "" {
		if _, err := math.ParseCardinalOrdinalDirection(s); err == nil {
			return r, true
		}
		return "", false
	}
	n, _ := strconv.Atoi(digits)
	if n < 1 || n > 36 {
		return "", false
	}
	if len(digits) == 2 && len(suffix) == 1 && suffix[0] >= '0' && suffix[0] <= '9' {
		return r, true
	}
	if _, ok := RunwaySuffixes[suffix]; suffix != "" && !ok {
		return "", false
	}
	return RunwayID(strings.TrimPrefix(s, "0")), true
}

// ParallelTransition returns the ARINC 424 transition shared by numbered
// parallel runways (section 5.11, note 3), or "" for other runways.
func (r RunwayID) ParallelTransition() RunwayID {
	digits, suffix := r.Split()
	if digits != "" && (suffix == "L" || suffix == "R" || suffix == "C") {
		return RunwayID(digits + "B")
	}
	return ""
}

// ExitID is an exit fix identifier that may include a dot-separated suffix
// (e.g., "COLIN.P"). Use Base() for navaid lookups and display.
type ExitID string

func (e ExitID) Base() string {
	s, _, _ := strings.Cut(string(e), ".")
	return s
}

// AirportHasRunway returns true if the given runway exists at the airport (from DB).
func AirportHasRunway(db Database, airport ICAOAirportCode, runway RunwayID) bool {
	_, ok := LookupRunway(db, airport, runway)
	return ok
}

// LookupRunway finds the runway end named by a scenario or command.
func LookupRunway(db Database, icao ICAOAirportCode, rwy RunwayID) (Runway, bool) {
	if !db.IsPublishedAirport(icao) {
		return Runway{}, false
	}
	id, ok := ParseRunwayID(string(rwy.Base()))
	if !ok {
		return Runway{}, false
	}
	runways := db.AirportRunways(icao)
	i := slices.IndexFunc(runways, func(r Runway) bool { return r.Id == id })
	if i < 0 {
		return Runway{}, false
	}
	return runways[i], true
}

// Opposite returns the identifier of the opposite runway end.
func (r RunwayID) Opposite() RunwayID {
	r, ok := ParseRunwayID(string(r.Base()))
	if !ok {
		return ""
	}
	digits, suffix := r.Split()
	if digits == "" {
		dir, _ := math.ParseCardinalOrdinalDirection(suffix)
		return RunwayID(math.ShortCompass(dir.Heading() + 180))
	}
	n, _ := strconv.Atoi(digits)
	n = (n+17)%36 + 1
	switch suffix {
	case "L":
		suffix = "R"
	case "R":
		suffix = "L"
	}
	if len(suffix) == 1 && suffix[0] >= '0' && suffix[0] <= '9' {
		return RunwayID(fmt.Sprintf("%02d%s", n, suffix))
	}
	return RunwayID(strconv.Itoa(n) + suffix)
}

// LookupOppositeRunway finds the other end of a runway at the same airport.
func LookupOppositeRunway(db Database, icao ICAOAirportCode, rwy RunwayID) (Runway, bool) {
	return LookupRunway(db, icao, rwy.Opposite())
}

// runwayEndpoints returns the runway's two thresholds in nm coordinates.
func runwayEndpoints(db Database, airport ICAOAirportCode, rwy RunwayID, nmPerLongitude float32) (p1, p2 [2]float32, ok bool) {
	var runway, opp Runway
	if runway, ok = LookupRunway(db, airport, rwy); !ok {
		return
	}
	if opp, ok = LookupOppositeRunway(db, airport, rwy); !ok {
		return
	}
	p1 = math.LL2NM(runway.Threshold, nmPerLongitude)
	p2 = math.LL2NM(opp.Threshold, nmPerLongitude)
	return p1, p2, true
}

// RunwayIntersectionPoint returns the point at which the centerlines of the
// two given runways cross, if that point is within maxDistNM of both runway
// segments (threshold to threshold). It returns false for same or
// opposite-direction runway pairs and for parallel runways.
func RunwayIntersectionPoint(db Database, airport ICAOAirportCode, a, b RunwayID, nmPerLongitude, maxDistNM float32) (math.Point2LL, bool) {
	aBase, bBase := a.Base(), b.Base()
	if aBase == bBase || aBase == b.Opposite() {
		return math.Point2LL{}, false
	}

	a1, a2, ok := runwayEndpoints(db, airport, aBase, nmPerLongitude)
	if !ok {
		return math.Point2LL{}, false
	}
	b1, b2, ok := runwayEndpoints(db, airport, bBase, nmPerLongitude)
	if !ok {
		return math.Point2LL{}, false
	}

	// Check if the infinite centerlines intersect
	p, ok := math.LineLineIntersect(a1, a2, b1, b2)
	if !ok {
		return math.Point2LL{}, false // Lines are parallel
	}

	// Check if the intersection point is within maxDistNM of both runway segments
	if math.PointSegmentDistance(p, a1, a2) > maxDistNM || math.PointSegmentDistance(p, b1, b2) > maxDistNM {
		return math.Point2LL{}, false
	}

	return math.NM2LL(p, nmPerLongitude), true
}

// IntersectingRunways returns all runways at airport that physically intersect
// the given runway. It checks if runway centerlines cross and the intersection
// point is within maxDistNM of both runway segments (threshold to threshold).
// Use maxDistNM=0 for strict threshold-to-threshold intersection, or a small
// value (e.g., 0.5) to account for pavement extending past thresholds.
// Returns both directions for each intersecting runway (e.g., both "13L" and "31R").
func IntersectingRunways(db Database, airport ICAOAirportCode, rwy RunwayID, nmPerLongitude, maxDistNM float32) []RunwayID {
	if !db.IsPublishedAirport(airport) {
		return nil
	}

	var intersecting []RunwayID
	seen := make(map[RunwayID]bool)
	for _, otherRwy := range db.AirportRunways(airport) {
		id := otherRwy.Id.Base()
		if seen[id] {
			continue
		}

		if _, ok := RunwayIntersectionPoint(db, airport, rwy, otherRwy.Id, nmPerLongitude, maxDistNM); ok {
			// Add both this runway and its opposite direction
			seen[id] = true
			intersecting = append(intersecting, id)

			if oppId := id.Opposite(); oppId != "" && !seen[oppId] {
				seen[oppId] = true
				intersecting = append(intersecting, oppId)
			}
		}
	}

	return intersecting
}
