// aviation/db/arinc424_airspace.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	gomath "math"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// SpecialUseAirspace is a restricted area, MOA, or other special use
// airspace from the CIFP's restrictive airspace records (4.1.18).
type SpecialUseAirspace struct {
	Type SpecialUseAirspaceType
	// Designation identifies the area among those of its type: "2508" for
	// R-2508, "ABEL BRAVO" for the Abel Bravo MOA.
	Designation string
	Volumes     []SpecialUseAirspaceVolume
}

// SpecialUseAirspaceVolume is one sector of a special use airspace; its
// Description is the sector's name. Its floor and ceiling are above ground
// level where FloorAGL and CeilingAGL say so, and an unlimited ceiling is
// UnlimitedCeiling. ActiveContinuously is set for a sector whose time code
// (5.131) says that it is always active; the CIFP gives no times for the
// others.
type SpecialUseAirspaceVolume struct {
	av.AirspaceVolume
	FloorAGL, CeilingAGL bool
	ActiveContinuously   bool
}

// UnlimitedCeiling is the ceiling of airspace with no upper limit.
const UnlimitedCeiling = gomath.MaxInt

// SpecialUseAirspaceType is the kind of a special use airspace (5.128).
type SpecialUseAirspaceType byte

const (
	AlertArea              SpecialUseAirspaceType = 'A'
	CautionArea            SpecialUseAirspaceType = 'C'
	DangerArea             SpecialUseAirspaceType = 'D'
	MilitaryOperationsArea SpecialUseAirspaceType = 'M'
	ProhibitedArea         SpecialUseAirspaceType = 'P'
	RestrictedArea         SpecialUseAirspaceType = 'R'
	TrainingArea           SpecialUseAirspaceType = 'T'
	WarningArea            SpecialUseAirspaceType = 'W'
	// The FAA uses this for areas such as SFRAs and national security areas.
	UnspecifiedArea SpecialUseAirspaceType = 'U'
)

// addClassAirspaceSector adds a sector of Class B, C, or D airspace (4.1.17)
// to the airspace it is part of. A sector's name may follow the airspace's
// with its area, as in "NEW YORK AREA B".
func (r *ARINC424Result) addClassAirspaceSector(recs [][]byte) {
	first := recs[0]
	class := first[8] // 5.213
	if class != 'T' && class != 'A' && class != 'Z' {
		return
	}
	center := av.ICAOAirportCode(strings.TrimSpace(string(first[9:14])))
	name := strings.TrimSpace(string(first[93:123]))
	if i := strings.LastIndex(name, " AREA "); i != -1 && !strings.Contains(name[i+len(" AREA "):], " ") {
		name = name[:i]
	}

	// Limits above ground level are relative to the airport the airspace is
	// centered on; surface areas start at zero so that they include
	// everything under them.
	elevation := r.Airports[center].Elevation
	limit := func(s []byte, unit byte) int {
		alt, agl := parseAirspaceLimit(s, unit)
		if agl && alt != 0 {
			alt += elevation
		}
		return alt
	}

	vertices := parseAirspaceBoundary(recs)
	bounds := math.Extent2DFromP2LLs(vertices)
	vol := av.AirspaceVolume{
		Id:            name[:min(len(name), 7)],
		Description:   name,
		Type:          av.AirspaceVolumePolygon,
		Floor:         limit(first[81:86], first[86]),
		Ceiling:       limit(first[87:92], first[92]),
		Vertices:      vertices,
		PolygonBounds: &bounds,
	}
	switch class {
	case 'T':
		r.BravoAirspace[name] = append(r.BravoAirspace[name], vol)
	case 'A':
		r.CharlieAirspace[name] = append(r.CharlieAirspace[name], vol)
	case 'Z':
		r.DeltaAirspace[center] = append(r.DeltaAirspace[center], vol)
	}
}

// addSpecialUseAirspaceSector adds a sector of a restrictive airspace record
// (4.1.18) to its special use airspace. Each area's sectors are consecutive.
func (r *ARINC424Result) addSpecialUseAirspaceSector(recs [][]byte) {
	first := recs[0]
	typ := SpecialUseAirspaceType(first[8])
	designation := strings.TrimSpace(string(first[9:19]))
	if n := len(r.SpecialUseAirspace); n == 0 || r.SpecialUseAirspace[n-1].Type != typ ||
		r.SpecialUseAirspace[n-1].Designation != designation {
		r.SpecialUseAirspace = append(r.SpecialUseAirspace, SpecialUseAirspace{Type: typ, Designation: designation})
	}

	name := strings.TrimSpace(string(first[93:123]))
	floor, floorAGL := parseAirspaceLimit(first[81:86], first[86])
	ceiling, ceilingAGL := parseAirspaceLimit(first[87:92], first[92])
	vertices := parseAirspaceBoundary(recs)
	bounds := math.Extent2DFromP2LLs(vertices)

	sua := &r.SpecialUseAirspace[len(r.SpecialUseAirspace)-1]
	sua.Volumes = append(sua.Volumes, SpecialUseAirspaceVolume{
		AirspaceVolume: av.AirspaceVolume{
			Id:            designation[:min(len(designation), 7)],
			Description:   name,
			Type:          av.AirspaceVolumePolygon,
			Floor:         floor,
			Ceiling:       ceiling,
			Vertices:      vertices,
			PolygonBounds: &bounds,
		},
		FloorAGL:           floorAGL,
		CeilingAGL:         ceilingAGL,
		ActiveContinuously: first[26] == 'C',
	})
}

// parseAirspaceLimit returns an airspace's floor or ceiling in feet (5.121)
// and whether it is above ground level rather than mean sea level (5.133).
// The ground is zero feet above it; an unlimited ceiling is UnlimitedCeiling.
func parseAirspaceLimit(s []byte, unit byte) (int, bool) {
	switch string(s) {
	case "GND  ":
		return 0, true
	case "UNLTD":
		return UnlimitedCeiling, false
	default:
		return parseAltitude(s), unit == 'A'
	}
}

// parseAirspaceBoundary returns the polygon traced by an airspace sector's
// records. Each record's boundary via (5.118) gives the path from its
// position to the next record's, or back to the first record's from the last
// one: a great circle or rhumb line, which are straight lines at the scale of
// these airspaces, or an arc around the record's arc origin. A circle around
// the arc origin is a sector's only record.
func parseAirspaceBoundary(recs [][]byte) []math.Point2LL {
	position := func(rec []byte) math.Point2LL { return parseLatLong(rec[32:41], rec[41:51]) }

	var vertices []math.Point2LL
	for i, rec := range recs {
		via := rec[30]
		if via != 'C' {
			vertices = append(vertices, position(rec))
		}
		if via != 'C' && via != 'L' && via != 'R' {
			continue
		}

		origin := parseLatLong(rec[51:60], rec[60:70])
		radius := float32(parseInt(rec[70:74])) / 10
		from, sweep := float32(0), float32(360)
		if via != 'C' {
			from = float32(math.Heading2LL(origin, position(rec)))
			to := float32(math.Heading2LL(origin, position(recs[(i+1)%len(recs)])))
			if via == 'R' {
				sweep = math.NormalizeHeading(to - from)
			} else {
				sweep = -math.NormalizeHeading(from - to)
			}
		}

		// An arc's endpoints are its record's position and the next one's,
		// so only the points between them are added. Points are about two
		// degrees apart.
		n := int(math.Ceil(math.Abs(sweep) / 2))
		start := util.Select(via == 'C', 0, 1)
		for j := start; j < n; j++ {
			hdg := math.TrueHeading(math.NormalizeHeading(from + sweep*float32(j)/float32(n)))
			vertices = append(vertices, math.Offset2LL(origin, hdg, radius))
		}
	}
	return vertices
}
