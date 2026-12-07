// videomaps/videomaps.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package videomaps

import (
	"fmt"
	"iter"

	"github.com/mmp/vice/math"
)

// STARSMap is the runtime representation of a single STARS-side video map.
// Lines/Symbols/Labels are populated by the full library loader and left
// nil by the metadata-only spec loader.
type STARSMap struct {
	Name     string
	Label    string // DCB button label
	Id       int    // user-visible STARS map number; 0 = no DCB id
	Group    int    // 0 = A, 1 = B
	Category int    // -1..9
	Color    int    // 0..8

	Lines   []Line
	Symbols []Symbol
	Labels  []Label
}

// ERAMMap is the runtime representation of a single map within an ERAM
// filter-menu group. Per-map identity within a group is the pair
// (LabelLine1, LabelLine2); duplicates are allowed and share state by
// design.
type ERAMMap struct {
	LabelLine1 string
	LabelLine2 string

	Lines   []Line
	Symbols []Symbol
	Labels  []Label
}

type ERAMMapGroup struct {
	Name       string
	LabelLine1 string
	LabelLine2 string
	BCGNames   []string // BCGs in source order; per feature BCGIndex references this.
	Maps       []ERAMMap

	// BaseMap is drawn whenever this group is loaded: the geometry can't be toggled off and
	// consumes no filter-menu slot. BCGIndex resolves against BCGNames as for any other map.
	BaseMap ERAMMap
}

// Label is what the map is called: its two label lines joined with a space,
// each trimmed and an empty one left out. It is the name the filter menu
// shows, the one a scenario's default map list gives, and the key the
// display's per-map state is kept under.
func (m ERAMMap) Label() string {
	return combineLabels(m.LabelLine1, m.LabelLine2)
}

// IsEmpty reports whether m holds no geometry at all.
func (m ERAMMap) IsEmpty() bool {
	return len(m.Lines) == 0 && len(m.Symbols) == 0 && len(m.Labels) == 0
}

// Bounds returns the lat/lon bounding box covering every feature in the
// map (line vertices, symbol positions, and label positions). Returns
// an empty Extent2D if the map has no features.
func (m STARSMap) Bounds() math.Extent2D {
	return featureBounds(m.Lines, m.Symbols, m.Labels)
}

// Bounds returns the lat/lon bounding box covering every feature in the
// ERAM map (line vertices, symbol positions, and label positions).
// Returns an empty Extent2D if the map has no features.
func (m ERAMMap) Bounds() math.Extent2D {
	return featureBounds(m.Lines, m.Symbols, m.Labels)
}

// Locations returns the locations of every feature in the ERAM map: line
// vertices, symbol positions, and label positions.
func (m ERAMMap) Locations() iter.Seq[math.Point2LL] {
	return featureLocations(m.Lines, m.Symbols, m.Labels)
}

func featureBounds(lines []Line, symbols []Symbol, labels []Label) math.Extent2D {
	e := math.EmptyExtent2D()
	for p := range featureLocations(lines, symbols, labels) {
		e = math.Union(e, p)
	}
	return e
}

func featureLocations(lines []Line, symbols []Symbol, labels []Label) iter.Seq[math.Point2LL] {
	return func(yield func(math.Point2LL) bool) {
		for _, l := range lines {
			for _, p := range l.Points {
				if !yield(p) {
					return
				}
			}
		}
		for _, s := range symbols {
			if !yield(s.P) {
				return
			}
		}
		for _, l := range labels {
			if !yield(l.P) {
				return
			}
		}
	}
}

// Library is the full in-memory representation of a video map
// file. STARS maps are keyed by Name (which is unique within a file);
// ERAM groups are keyed by group name.
type Library struct {
	Maps          map[string]STARSMap
	ERAMMapGroups map[string]ERAMMapGroup
}

// ---------- per-feature types -------------------------------------------

type Line struct {
	Points    []math.Point2LL
	Style     LineStyle
	Thickness uint8
	BCGIndex  uint8 // 0 = use the map's group BCG
}

type Symbol struct {
	P        math.Point2LL
	Style    SymbolStyle
	Size     uint8
	BCGIndex uint8 // 0 = use the map's group BCG
}

type Label struct {
	P         math.Point2LL
	Text      string
	Size      uint8
	XOffset   int8
	YOffset   int8
	Underline bool
	Opaque    bool
	BCGIndex  uint8 // 0 = use the map's group BCG
}

type LineStyle uint8

const (
	LineStyleSolid LineStyle = iota
	LineStyleShortDashed
	LineStyleLongDashed
	LineStyleLongDashShortDash
)

func (s LineStyle) String() string {
	switch s {
	case LineStyleShortDashed:
		return "ShortDashed"
	case LineStyleLongDashed:
		return "LongDashed"
	case LineStyleLongDashShortDash:
		return "LongDashShortDash"
	default:
		return "Solid"
	}
}

type SymbolStyle uint8

// Symbol style values must be stable across releases — they're written
// to disk as raw bytes. Add new values at the end; do not renumber.
const (
	SymbolStyleVOR SymbolStyle = iota
	SymbolStyleNDB
	SymbolStyleTACAN
	SymbolStyleVOR_TACAN
	SymbolStyleDME
	SymbolStyleRNAV
	SymbolStyleRNAVOnlyWaypoint
	SymbolStyleAirport
	SymbolStyleSatelliteAirport
	SymbolStyleEmergencyAirport
	SymbolStyleHeliport
	SymbolStyleOtherWaypoints
	SymbolStyleAirwayIntersections
	SymbolStyleIAF
	SymbolStyleObstruction1
	SymbolStyleObstruction2
	SymbolStyleNuclear
	SymbolStyleRadar
)

func (s SymbolStyle) String() string {
	switch s {
	case SymbolStyleVOR:
		return "VOR"
	case SymbolStyleNDB:
		return "NDB"
	case SymbolStyleTACAN:
		return "TACAN"
	case SymbolStyleVOR_TACAN:
		return "VOR_TACAN"
	case SymbolStyleDME:
		return "DME"
	case SymbolStyleRNAV:
		return "RNAV"
	case SymbolStyleRNAVOnlyWaypoint:
		return "RNAVOnlyWaypoint"
	case SymbolStyleAirport:
		return "Airport"
	case SymbolStyleSatelliteAirport:
		return "SatelliteAirport"
	case SymbolStyleEmergencyAirport:
		return "EmergencyAirport"
	case SymbolStyleHeliport:
		return "Heliport"
	case SymbolStyleOtherWaypoints:
		return "OtherWaypoints"
	case SymbolStyleAirwayIntersections:
		return "AirwayIntersections"
	case SymbolStyleIAF:
		return "IAF"
	case SymbolStyleObstruction1:
		return "Obstruction1"
	case SymbolStyleObstruction2:
		return "Obstruction2"
	case SymbolStyleNuclear:
		return "Nuclear"
	case SymbolStyleRadar:
		return "Radar"
	default:
		return fmt.Sprintf("Symbol(%d)", uint8(s))
	}
}
