// videomaps/crc/crc.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package crc

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/mmp/vice/util"
	"github.com/mmp/vice/videomaps"
	"golang.org/x/sync/errgroup"
)

// The layout of a CRC working directory: ARTCC definitions in one
// subdirectory and the video map geometry they refer to in another.
const (
	artccSubdir    = "ARTCCs"
	videoMapSubdir = "VideoMaps"
)

// Report receives a conversion's progress and warning lines. Convert runs
// the STARS and ERAM halves of a conversion concurrently, so a Report may be
// called from several goroutines at once and must be safe for concurrent use.
type Report func(line string)

// DefaultDirectory returns where CRC keeps its working files, or "" if that
// can't be determined. CRC has no Linux build, so there the result is just a
// plausible starting point for the user to correct.
func DefaultDirectory() string {
	// On Windows CRC stores its files under %LOCALAPPDATA%, which is what
	// UserCacheDir returns there; UserConfigDir would give the roaming
	// %APPDATA% instead. Elsewhere UserConfigDir gives macOS's
	// ~/Library/Application Support.
	dir, err := os.UserConfigDir()
	if runtime.GOOS == "windows" {
		dir, err = os.UserCacheDir()
	}
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "CRC")
}

// ListARTCCs returns the sorted ids of the ARTCCs available in a CRC
// directory: the names of the JSON files it has ARTCC definitions in.
func ListARTCCs(crcDir string) ([]string, error) {
	dir := filepath.Join(crcDir, artccSubdir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	defs := util.FilterSlice(entries, func(e os.DirEntry) bool {
		return !e.IsDir() && filepath.Ext(e.Name()) == ".json"
	})
	ids := util.MapSlice(defs, func(e os.DirEntry) string {
		return strings.TrimSuffix(e.Name(), ".json")
	})
	slices.Sort(ids)
	return ids, nil
}

// Convert reads the given ARTCC from a CRC directory and writes the video
// map libraries for it into outDir. report may be nil.
func Convert(crcDir, artccID, outDir string, report Report) error {
	c := &converter{
		crcDir:       crcDir,
		artccID:      artccID,
		outDir:       outDir,
		report:       report,
		warnedStyles: make(map[string]struct{}),
	}

	path := filepath.Join(crcDir, artccSubdir, artccID+".json")
	c.reportf("reading %s", path)
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var a artcc
	if err := json.Unmarshal(b, &a); err != nil {
		return fmt.Errorf("decode ARTCC: %w", err)
	}
	c.reportf("loaded ARTCC %s (%s)", a.Facility.Name, a.Facility.ID)

	var eg errgroup.Group
	eg.Go(func() error {
		return c.convertSTARS(&a, &eg)
	})
	eg.Go(func() error {
		return c.convertERAM(&a)
	})
	return eg.Wait()
}

// converter holds the settings and the reporting for the conversion of a
// single ARTCC.
type converter struct {
	crcDir  string
	artccID string
	outDir  string
	report  Report

	// warnedStyles dedupes "unknown symbol style" warnings across the
	// goroutines the conversion runs in.
	warnedStyles   map[string]struct{}
	warnedStylesMu sync.Mutex
}

func (c *converter) reportf(format string, args ...any) {
	if c.report != nil {
		c.report(fmt.Sprintf(format, args...))
	}
}

// videoMapPath is where the geometry of one of the ARTCC's video maps lives.
func (c *converter) videoMapPath(id string) string {
	return filepath.Join(c.crcDir, videoMapSubdir, c.artccID, id+".geojson")
}

// featureSink is the trio of slices that both STARS VideoMap and
// ERAMMap expose; appendFeatures pushes into them via the pointers.
type featureSink struct {
	Lines   *[]videomaps.Line
	Symbols *[]videomaps.Symbol
	Labels  *[]videomaps.Label
}

// appendFeatures emits src.features into sink.
func (c *converter) appendFeatures(src *loadedSource, sink featureSink) {
	clampPositive := func(v, dflt int) int {
		if v <= 0 {
			return dflt
		} else if v > 255 {
			return 255
		} else {
			return v
		}
	}

	for i := range src.features {
		f := &src.features[i]
		switch f.Geometry.Type {
		case "LineString", "MultiLineString":
			polylines := decodePolylines(f.Geometry.Type, f.Geometry.Coordinates)
			if len(polylines) == 0 {
				continue
			}
			eff := mergeDefaults(f.Properties, &src.lineDefaults)
			style := parseLineStyle(eff.Style)
			thickness := uint8(clampPositive(eff.Thickness, 1))
			bcg := uint8(clampPositive(eff.BCG, 0))
			for _, pts := range polylines {
				if len(pts) < 2 {
					continue
				}
				*sink.Lines = append(*sink.Lines, videomaps.Line{
					Points:    pts,
					Style:     style,
					Thickness: thickness,
					BCGIndex:  bcg,
				})
			}

		case "Point":
			p, ok := decodePoint(f.Geometry.Coordinates)
			if !ok {
				continue
			}
			if f.Properties != nil && len(f.Properties.Text) > 0 {
				eff := mergeDefaults(f.Properties, &src.textDefaults)
				// Join multi-line labels into a single videomaps.Label.
				*sink.Labels = append(*sink.Labels, videomaps.Label{
					P:         p,
					Text:      strings.Join(f.Properties.Text, "\n"),
					Size:      uint8(clampPositive(eff.Size, 1)),
					XOffset:   int8(eff.XOffset),
					YOffset:   int8(eff.YOffset),
					Underline: eff.Underline,
					Opaque:    eff.Opaque,
					BCGIndex:  uint8(clampPositive(eff.BCG, 0)),
				})
			} else {
				eff := mergeDefaults(f.Properties, &src.symbolDefaults)
				style, known := parseSymbolStyle(eff.Style)
				if !known {
					if eff.Style != "" {
						c.warnUnknownStyle(src.path, eff.Style)
					}
					style = videomaps.SymbolStyleVOR
				}
				*sink.Symbols = append(*sink.Symbols, videomaps.Symbol{
					P:        p,
					Style:    style,
					Size:     uint8(clampPositive(eff.Size, 1)),
					BCGIndex: uint8(clampPositive(eff.BCG, 0)),
				})
			}
		}
	}
}

func (c *converter) warnUnknownStyle(path, style string) {
	key := path + "\x00" + style
	c.warnedStylesMu.Lock()
	defer c.warnedStylesMu.Unlock()
	if _, ok := c.warnedStyles[key]; ok {
		return
	}
	c.warnedStyles[key] = struct{}{}
	c.reportf("  WARN: %s: unknown symbol style %q (using VOR)", path, style)
}
