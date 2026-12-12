// aviation/db/mva.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// MVA

type MVA struct {
	MinimumLimit          int                      `xml:"minimumLimit"`
	MinimumLimitReference string                   `xml:"minimumLimitReference"`
	Proj                  *MVAHorizontalProjection `xml:"horizontalProjection"`
	Bounds                math.Extent2D
	ExteriorRing          [][2]float32
	InteriorRings         [][][2]float32
}

func (m *MVA) Inside(p [2]float32) bool {
	if !m.Bounds.Inside(p) {
		return false
	}
	if !math.PointInPolygon(p, m.ExteriorRing) {
		return false
	}
	for _, in := range m.InteriorRings {
		if math.PointInPolygon(p, in) {
			return false
		}
	}
	return true
}

type MVALinearRing struct {
	PosList string `xml:"posList"`
}

func (r MVALinearRing) Vertices() [][2]float32 {
	var v [][2]float32
	f := strings.Fields(r.PosList)
	if len(f)%2 != 0 {
		panic("odd number of floats?")
	}

	for i := 0; i < len(f); i += 2 {
		v0, err := strconv.ParseFloat(f[i], 32)
		if err != nil {
			panic(err)
		}
		v1, err := strconv.ParseFloat(f[i+1], 32)
		if err != nil {
			panic(err)
		}
		v = append(v, [2]float32{float32(v0), float32(v1)})
	}

	return v
}

type MVAExterior struct {
	LinearRing MVALinearRing `xml:"LinearRing"`
}

type MVAInterior struct {
	LinearRing MVALinearRing `xml:"LinearRing"`
}

type MVAPolygonPatch struct {
	Exterior  MVAExterior   `xml:"exterior"`
	Interiors []MVAInterior `xml:"interior"`
}

type MVAPatches struct {
	PolygonPatch MVAPolygonPatch `xml:"PolygonPatch"`
}

type MVASurface struct {
	Patches MVAPatches `xml:"patches"`
}

type MVAHorizontalProjection struct {
	Surface MVASurface `xml:"Surface"`
}

// To update the MVA data, download the AIXM files of the FUS3 charts that
// https://www.faa.gov/air_traffic/flight_info/aeronav/digital_products/mva_mia/mva/
// links to (https://aeronav.faa.gov/MVA_Charts/aixm/*_MVA_FUS3.xml), then:
// % parallel zstd -19 {} ::: *xml
// % zip -X mva-fus3.zip *_MVA_FUS3.xml.zst
// % mv mva-fus3.zip ~/vice/resources/
// Keep the previous file of a TRACON whose chart the FAA no longer
// publishes or whose link is broken: in December 2026, AVP, PIA, and SPI were
// gone and FSI, FSM, FWA, and GRK returned 404.

func parseMVAs() map[string][]MVA {
	// The MVA files are stored in a zip file to avoid the overhead of
	// opening lots of files to read them in.
	z := util.LoadResourceBytes("mva-fus3.zip")
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		panic(err)
	}

	type mvaTracon struct {
		TRACON string
		MVAs   []MVA
	}
	parsed := make([]mvaTracon, len(zr.File))

	var wg sync.WaitGroup
	for i, f := range zr.File {
		// Launch a goroutine for each one so that we load them in
		// parallel.
		wg.Go(func() {
			r, err := f.Open()
			if err != nil {
				// Errors are panics since this all happens at startup time
				// with data that's fixed at release time.
				panic(err)
			}

			zr, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(0))
			if err != nil {
				panic(err)
			}
			defer zr.Close()

			decoder := xml.NewDecoder(zr)

			var mvas []MVA
			tracon := ""
			for {
				// The full XML schema is fairly complex so rather than
				// declaring a ton of helper types to represent the full
				// nested complexity, we'll instead walk through until we
				// find the sections where the MVA altitudes and polygons
				// are defined.
				token, _ := decoder.Token()
				if token == nil {
					break
				}

				if se, ok := token.(xml.StartElement); ok {
					switch se.Name.Local {
					case "description":
						// The first <ns1:description> in the file will be
						// of the form ABE_MVA_FUS3_2022, which gives us
						// the name of the TRACON we've got (ABE, in that
						// case). Subsequent descriptions should all be
						// "MINIMUM VECTORING ALTITUDE (MVA)"
						var desc string
						if err := decoder.DecodeElement(&desc, &se); err != nil {
							panic(fmt.Sprintf("Error decoding element: %v", err))
						}

						if tracon == "" {
							var ok bool
							tracon, _, ok = strings.Cut(desc, "_")
							if !ok {
								panic(desc + ": unexpected description string")
							}
						} else if desc != "MINIMUM VECTORING ALTITUDE (MVA)" {
							panic(desc)
						}

					case "AirspaceVolume":
						var m MVA
						if err := decoder.DecodeElement(&m, &se); err != nil {
							panic(fmt.Sprintf("Error decoding element: %v", err))
						}

						// Parse the floats and initialize the rings
						patch := m.Proj.Surface.Patches.PolygonPatch
						m.ExteriorRing = patch.Exterior.LinearRing.Vertices()
						for _, in := range patch.Interiors {
							m.InteriorRings = append(m.InteriorRings, in.LinearRing.Vertices())
						}

						m.Proj = nil // Don't hold on to the strings

						// Initialize the bounding box
						m.Bounds = math.Extent2DFromPoints(m.ExteriorRing)

						mvas = append(mvas, m)
					}
				}
			}

			r.Close()

			parsed[i] = mvaTracon{TRACON: tracon, MVAs: mvas}
		})
	}
	wg.Wait()

	// Gathered in the zip's order rather than as the goroutines finish: a
	// TRACON with more than one MVA chart (D01 has Denver's and Grand
	// Junction's) takes the volumes of both, always in the same order.
	mvas := make(map[string][]MVA)
	for _, m := range parsed {
		mvas[m.TRACON] = append(mvas[m.TRACON], m.MVAs...)
	}

	return mvas
}

// MVAGrid organizes MVA definitions and provides efficient lookups via a
// grid in lat-long space that records which MVAs overlap grid cells. Grid
// cells are initialized on demand rather than upfront.
type MVAGrid struct {
	mvas    []MVA
	entries map[[2]int][]MVA
}

func MakeMVAGrid(mvas []MVA) *MVAGrid {
	return &MVAGrid{
		mvas:    slices.Clone(mvas),
		entries: make(map[[2]int][]MVA),
	}
}

func (g *MVAGrid) getEntries(p [2]float32) []MVA {
	// Quantize coordinates to grid; roughly 6nm resolution
	pq := [2]int{int(10 * p[0]), int(10 * p[1])}

	if mvas, ok := g.entries[pq]; ok {
		return mvas
	} else {
		// Center of the grid cell
		pc := [2]float32{(float32(pq[0]) + 0.5) / 10, (float32(pq[1]) + 0.5) / 10}

		mvas := util.FilterSlice(g.mvas, func(m MVA) bool {
			// Check if grid cell center is within 10nm of the MVA bounds
			return math.NMDistance2LL(m.Bounds.ClosestPointInBox(pc), pc) < 10
		})
		g.entries[pq] = mvas
		return mvas
	}
}

// GetMVA returns the maximum MVA altitude at the given location.
// Returns 0 if no MVA covers the point.
func (g *MVAGrid) GetMVA(p [2]float32) int {
	for _, mva := range g.getEntries(p) {
		if mva.Inside(p) {
			return mva.MinimumLimit
		}
	}
	return 0
}
