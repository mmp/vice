// videomaps/crc/crc_json.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package crc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/videomaps"
)

// artcc is the trimmed schema needed for both STARS and ERAM video map
// import. Only the fields we actually consume are listed; everything
// else in the CRC ARTCC JSON is ignored.
type artcc struct {
	Facility struct {
		ID              string `json:"id"`
		Name            string `json:"name"`
		ChildFacilities []struct {
			ID                 string `json:"id"`
			Type               string `json:"type"`
			Name               string `json:"name"`
			StarsConfiguration struct {
				VideoMapIds []string   `json:"videoMapIds"`
				MapGroups   []mapGroup `json:"mapGroups"`
			} `json:"starsConfiguration"`
		} `json:"childFacilities"`
		ERAMConfiguration struct {
			GeoMaps []artccGeoMap `json:"geoMaps"`
		} `json:"eramConfiguration"`
	} `json:"facility"`
	VideoMaps []artccVideoMap `json:"videoMaps"`
}

// artccGeoMap is one entry under facility.eramConfiguration.geoMaps. The
// FilterMenu drives ERAMMap creation (one per non-empty entry); BCGMenu
// is aligned to filter-menu index and supplies BCG names; VideoMapIds
// lists the source .geojson files contributing features.
type artccGeoMap struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	LabelLine1 string `json:"labelLine1"`
	LabelLine2 string `json:"labelLine2"`
	FilterMenu []struct {
		ID         string `json:"id"`
		LabelLine1 string `json:"labelLine1"`
		LabelLine2 string `json:"labelLine2"`
	} `json:"filterMenu"`
	BCGMenu     []string `json:"bcgMenu"`
	VideoMapIds []string `json:"videoMapIds"`
}

// mapGroup is one DCB button layout in a TRACON's starsConfiguration.
// Tcps lists the position codes (e.g. "1A", "1D") that share this
// layout; MapIds is the per-slot button assignment, with nil entries
// for empty slots.
type mapGroup struct {
	MapIds []*int   `json:"mapIds"`
	Tcps   []string `json:"tcps"`
}

// artccVideoMap is one entry in the top-level videoMaps catalog —
// metadata only; the geometry lives in VideoMaps/<artcc>/<id>.geojson.
type artccVideoMap struct {
	ID                      string `json:"id"`
	Name                    string `json:"name"`
	ShortName               string `json:"shortName"`
	StarsBrightnessCategory string `json:"starsBrightnessCategory"`
	StarsID                 int    `json:"starsId"` // 0 == null in source == no DCB id
	// TDMOnly maps appear only in CRC's top-down mode, which real scopes do
	// not have. Most of them are airport diagrams.
	TDMOnly bool `json:"tdmOnly"`
}

// geoJSON is the top-level structure of a CRC video-map .geojson.
type geoJSON struct {
	Type     string           `json:"type"`
	Features []geoJSONFeature `json:"features"`
}

type geoJSONFeature struct {
	Type     string `json:"type"`
	Geometry struct {
		Type        string          `json:"type"`
		Coordinates json.RawMessage `json:"coordinates"`
	} `json:"geometry"`
	Properties *geoJSONProperties `json:"properties"`
}

// geoJSONProperties mirrors the per-feature properties used by CRC video
// maps. CRC's encoding is "defaults-sentinel + bare features": each
// .geojson carries up to three sentinel Points marked IsLineDefaults /
// IsSymbolDefaults / IsTextDefaults that supply the file's defaults;
// every other feature inherits fields it doesn't set.
type geoJSONProperties struct {
	IsLineDefaults   bool `json:"isLineDefaults"`
	IsTextDefaults   bool `json:"isTextDefaults"`
	IsSymbolDefaults bool `json:"isSymbolDefaults"`

	BCG     int    `json:"bcg"` // background control group
	Filters []int  `json:"filters"`
	Style   string `json:"style"`

	Thickness int `json:"thickness"`

	Size      int  `json:"size"`
	Underline bool `json:"underline"`
	Opaque    bool `json:"opaque"`
	XOffset   int  `json:"xOffset"`
	YOffset   int  `json:"yOffset"`

	Text []string `json:"text"`
}

// UnmarshalJSON tolerates the few places CRC's JSON gives numeric fields
// as quoted strings (e.g. "bcg": "13").
func (p *geoJSONProperties) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	decodeBool := func(key string, dst *bool) {
		if b, ok := raw[key]; ok {
			_ = json.Unmarshal(b, dst)
		}
	}
	decodeString := func(key string, dst *string) {
		if b, ok := raw[key]; ok {
			_ = json.Unmarshal(b, dst)
		}
	}
	decodeInt := func(key string, dst *int) {
		b, ok := raw[key]
		if !ok {
			return
		}
		var n int
		if err := json.Unmarshal(b, &n); err == nil {
			*dst = n
			return
		}
		var s string
		if err := json.Unmarshal(b, &s); err == nil {
			if i, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				*dst = i
			}
		}
	}
	decodeIntSlice := func(key string, dst *[]int) {
		b, ok := raw[key]
		if !ok {
			return
		}
		// Accept several encodings: [1,2,3], ["1","2","3"], 1, or "1".
		var ints []int
		if err := json.Unmarshal(b, &ints); err == nil {
			*dst = ints
			return
		}
		var strs []string
		if err := json.Unmarshal(b, &strs); err == nil {
			out := make([]int, 0, len(strs))
			for _, s := range strs {
				if i, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
					out = append(out, i)
				}
			}
			*dst = out
			return
		}
		var single int
		if err := json.Unmarshal(b, &single); err == nil {
			*dst = []int{single}
			return
		}
		var singleStr string
		if err := json.Unmarshal(b, &singleStr); err == nil {
			if i, err := strconv.Atoi(strings.TrimSpace(singleStr)); err == nil {
				*dst = []int{i}
			}
		}
	}
	decodeStringSlice := func(key string, dst *[]string) {
		if b, ok := raw[key]; ok {
			_ = json.Unmarshal(b, dst)
		}
	}

	decodeBool("isLineDefaults", &p.IsLineDefaults)
	decodeBool("isTextDefaults", &p.IsTextDefaults)
	decodeBool("isSymbolDefaults", &p.IsSymbolDefaults)
	decodeInt("bcg", &p.BCG)
	decodeIntSlice("filters", &p.Filters)
	decodeString("style", &p.Style)
	decodeInt("thickness", &p.Thickness)
	decodeInt("size", &p.Size)
	decodeBool("underline", &p.Underline)
	decodeBool("opaque", &p.Opaque)
	decodeInt("xOffset", &p.XOffset)
	decodeInt("yOffset", &p.YOffset)
	decodeStringSlice("text", &p.Text)
	return nil
}

// loadedSource is one parsed .geojson with its three sentinel defaults
// extracted and the non-sentinel features retained for downstream
// processing.
type loadedSource struct {
	path           string
	lineDefaults   geoJSONProperties
	symbolDefaults geoJSONProperties
	textDefaults   geoJSONProperties
	features       []geoJSONFeature
}

// loadGeoJSON reads one .geojson and partitions the three sentinel
// defaults features out of the regular feature list.
func loadGeoJSON(path string) (loadedSource, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return loadedSource{}, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM borkage
	var gj geoJSON
	if err := json.Unmarshal(data, &gj); err != nil {
		return loadedSource{}, fmt.Errorf("decode %s: %w", path, err)
	}
	src := loadedSource{path: path}
	for i := range gj.Features {
		if p := gj.Features[i].Properties; p == nil {
			src.features = append(src.features, gj.Features[i])
		} else {
			switch {
			case p.IsLineDefaults:
				src.lineDefaults = *p
			case p.IsSymbolDefaults:
				src.symbolDefaults = *p
			case p.IsTextDefaults:
				src.textDefaults = *p
			default:
				src.features = append(src.features, gj.Features[i])
			}
		}
	}
	return src, nil
}

func mergeDefaults(feat *geoJSONProperties, def *geoJSONProperties) geoJSONProperties {
	var eff geoJSONProperties
	if feat != nil {
		eff = *feat
	}
	if eff.BCG == 0 && def.BCG != 0 {
		eff.BCG = def.BCG
	}
	if len(eff.Filters) == 0 && len(def.Filters) > 0 {
		eff.Filters = append([]int(nil), def.Filters...)
	}
	if eff.Style == "" && def.Style != "" {
		eff.Style = def.Style
	}
	if eff.Thickness == 0 && def.Thickness != 0 {
		eff.Thickness = def.Thickness
	}
	if eff.Size == 0 && def.Size != 0 {
		eff.Size = def.Size
	}
	if eff.XOffset == 0 && def.XOffset != 0 {
		eff.XOffset = def.XOffset
	}
	if eff.YOffset == 0 && def.YOffset != 0 {
		eff.YOffset = def.YOffset
	}
	if !eff.Underline && def.Underline {
		eff.Underline = def.Underline
	}
	if !eff.Opaque && def.Opaque {
		eff.Opaque = def.Opaque
	}
	return eff
}

func decodePoint(raw json.RawMessage) (math.Point2LL, bool) {
	var coords [2]float32
	if err := json.Unmarshal(raw, &coords); err != nil {
		return math.Point2LL{}, false
	}
	return math.Point2LL{coords[0], coords[1]}, true
}

func decodePolylines(geomType string, raw json.RawMessage) [][]math.Point2LL {
	switch geomType {
	case "LineString":
		var pts [][2]float32
		if err := json.Unmarshal(raw, &pts); err != nil {
			return nil
		}
		line := util.MapSlice(pts, func(p [2]float32) math.Point2LL { return p })
		return [][]math.Point2LL{line}
	case "MultiLineString":
		var lines [][][2]float32
		if err := json.Unmarshal(raw, &lines); err != nil {
			return nil
		}
		out := make([][]math.Point2LL, 0, len(lines))
		for _, pts := range lines {
			line := util.MapSlice(pts, func(p [2]float32) math.Point2LL { return p })
			out = append(out, line)
		}
		return out
	}
	return nil
}

// parseLineStyle accepts CRC's case-inconsistent line-style strings
// ("Solid", "solid", "ShortDashed", "LongDashShortDash", …). Unknown
// strings fall back to LineStyleSolid.
func parseLineStyle(s string) videomaps.LineStyle {
	switch strings.ToLower(strings.ReplaceAll(s, "_", "")) {
	case "shortdashed", "shortdash", "dashed":
		return videomaps.LineStyleShortDashed
	case "longdashed", "longdash":
		return videomaps.LineStyleLongDashed
	case "longdashshortdash", "longshortdash":
		return videomaps.LineStyleLongDashShortDash
	default:
		return videomaps.LineStyleSolid
	}
}

// parseSymbolStyle accepts CRC's case-inconsistent symbol-style strings
// ("Vor", "vor", "OtherWaypoints", "Ndb", …). Returns ok=false for
// unrecognized styles; callers may log and fall back to a default.
func parseSymbolStyle(s string) (videomaps.SymbolStyle, bool) {
	switch strings.ToLower(strings.ReplaceAll(s, "_", "")) {
	case "vor":
		return videomaps.SymbolStyleVOR, true
	case "ndb":
		return videomaps.SymbolStyleNDB, true
	case "tacan":
		return videomaps.SymbolStyleTACAN, true
	case "vortacan":
		return videomaps.SymbolStyleVOR_TACAN, true
	case "dme":
		return videomaps.SymbolStyleDME, true
	case "rnav":
		return videomaps.SymbolStyleRNAV, true
	case "rnavonlywaypoint", "rnavonlywp":
		return videomaps.SymbolStyleRNAVOnlyWaypoint, true
	case "airport":
		return videomaps.SymbolStyleAirport, true
	case "satelliteairport", "satelliteaiport": // CRC has a misspelled variant in the wild
		return videomaps.SymbolStyleSatelliteAirport, true
	case "emergencyairport":
		return videomaps.SymbolStyleEmergencyAirport, true
	case "heliport":
		return videomaps.SymbolStyleHeliport, true
	case "otherwaypoints", "otherwaypoint", "waypoint":
		return videomaps.SymbolStyleOtherWaypoints, true
	case "airwayintersections", "airwayintersection":
		return videomaps.SymbolStyleAirwayIntersections, true
	case "iaf":
		return videomaps.SymbolStyleIAF, true
	case "obstruction1", "obstruction":
		return videomaps.SymbolStyleObstruction1, true
	case "obstruction2":
		return videomaps.SymbolStyleObstruction2, true
	case "nuclear":
		return videomaps.SymbolStyleNuclear, true
	case "radar":
		return videomaps.SymbolStyleRadar, true
	}
	return 0, false
}
