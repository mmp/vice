// cmd/wxingest/grid.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"iter"
	"slices"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"

	"github.com/mmp/squall"
)

///////////////////////////////////////////////////////////////////////////
// Grid

// GridCell represents a cell in the  grid using integer coordinates.
type GridCell struct {
	LatCell, LonCell int
}

// PointRef references a specific data point in the GRIB2 grid.
// All GRIB2 records share the same lat/lon grid, so we only need
// the point index (not a record index).
type PointRef struct {
	PointIdx uint32
	Location math.Point2LL
}

// Grid divides the lat-lon space into uniform (w.r.t. degrees) cells.
type Grid struct {
	CellSize float32                 // cell size in degrees
	Cells    map[GridCell][]PointRef // points in each cell
	Ni       int                     // width of the underlying GRIB2 grid, for recovering (i, j) from PointIdx
}

// NewGrid creates a new  grid with the specified cell size in degrees.
// A cell size of 0.5° is approximately 30-35 nautical miles at mid-latitudes.
func NewGrid(cellSize float32) *Grid {
	return &Grid{
		CellSize: cellSize,
		Cells:    make(map[GridCell][]PointRef),
	}
}

// cellForPoint returns the grid cell containing the given point.
func (sg *Grid) cellForPoint(pt math.Point2LL) GridCell {
	return GridCell{
		LatCell: int(math.Floor(pt.Latitude() / sg.CellSize)),
		LonCell: int(math.Floor(pt.Longitude() / sg.CellSize)),
	}
}

// AddPoint adds a point reference to the grid.
func (sg *Grid) AddPoint(p math.Point2LL, pointIdx int) {
	cell := sg.cellForPoint(p)
	sg.Cells[cell] = append(sg.Cells[cell], PointRef{PointIdx: uint32(pointIdx), Location: p})
}

// QueryCircle returns an iterator over all points within radiusNM of center.
// This performs a coarse grid-based filter followed by precise distance checking.
// Handles the longitude wrap-around at ±180° by querying both sides of the boundary.
func (sg *Grid) QueryCircle(center math.Point2LL, radiusNM float32) iter.Seq[PointRef] {
	// Convert radius from nautical miles to degrees for grid cell calculation
	nmPerLongitude := math.NMPerLongitudeAt(center)
	radiusDegLat := radiusNM / math.NMPerLatitude
	radiusDegLon := radiusNM / nmPerLongitude

	// Check for longitude wrap-around (±180°)
	minLon := center.Longitude() - radiusDegLon
	maxLon := center.Longitude() + radiusDegLon
	wrapAround := minLon < -180 || maxLon > 180

	// Compute bounding box in grid cells
	centerCell := sg.cellForPoint(center)
	cellRadiusLat := int(math.Ceil(radiusDegLat/sg.CellSize)) + 1 // +1 for safety margin
	cellRadiusLon := int(math.Ceil(radiusDegLon/sg.CellSize)) + 1

	// Determine longitude cell ranges to query. Normally just one range,
	// but if we wrap around ±180°, we need to query two separate ranges.
	type lonRange struct{ min, max int }
	var lonRanges []lonRange

	if minLon < -180 {
		// Wraps past -180°: query from wrapped portion (near +180°) and from -180° to maxLon
		wrappedMinLon := minLon + 360 // e.g., -181 -> +179
		lonRanges = []lonRange{
			{int(math.Floor(wrappedMinLon / sg.CellSize)), int(math.Floor(180 / sg.CellSize))},
			{int(math.Floor(-180 / sg.CellSize)), centerCell.LonCell + cellRadiusLon},
		}
	} else if maxLon > 180 {
		// Wraps past +180°: query from minLon to +180° and from -180° to wrapped portion
		wrappedMaxLon := maxLon - 360 // e.g., +181 -> -179
		lonRanges = []lonRange{
			{centerCell.LonCell - cellRadiusLon, int(math.Floor(180 / sg.CellSize))},
			{int(math.Floor(-180 / sg.CellSize)), int(math.Floor(wrappedMaxLon / sg.CellSize))},
		}
	} else {
		// No wrap-around, single range
		lonRanges = []lonRange{
			{centerCell.LonCell - cellRadiusLon, centerCell.LonCell + cellRadiusLon},
		}
	}

	// Choose distance function: use accurate Haversine for wrap-around cases
	// (it handles the date line correctly), fast approximation otherwise.
	distanceFunc := func(ref PointRef) float32 {
		if wrapAround {
			return math.NMDistance2LL(center, ref.Location)
		}
		return math.NMDistance2LLFast(center, ref.Location, nmPerLongitude)
	}

	return func(yield func(PointRef) bool) {
		// Iterate over all grid cells that could contain points within radius
		for latCell := centerCell.LatCell - cellRadiusLat; latCell <= centerCell.LatCell+cellRadiusLat; latCell++ {
			for _, lr := range lonRanges {
				for lonCell := lr.min; lonCell <= lr.max; lonCell++ {
					cell := GridCell{LatCell: latCell, LonCell: lonCell}
					if points, ok := sg.Cells[cell]; ok {
						// Check each point in this cell
						for _, ref := range points {
							if distanceFunc(ref) <= radiusNM {
								if !yield(ref) {
									return
								}
							}
						}
					}
				}
			}
		}
	}
}

// PointCount returns the total number of points indexed in the grid.
func (sg *Grid) PointCount() int {
	return util.ReduceMap(sg.Cells, 0, func(_ GridCell, points []PointRef, total int) int {
		return total + len(points)
	})
}

// buildGridFromGRIB2 constructs a grid index from a single GRIB2 record.
// All HRRR records share the same lat/lon grid, so we only need to index
// one. After building the grid, Latitudes and Longitudes are nilled out on
// all records to free the coordinate arrays.
func buildGridFromGRIB2(records []*squall.GRIB2) (*Grid, error) {
	// Verify all records share the same grid. HRRR files always do, but
	// check so we don't silently produce wrong results if that changes.
	// squall shares one backing array across same-grid records, so check
	// slice identity before falling back to an element-wise comparison.
	sameGrid := func(a, b []float32) bool {
		return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0] || slices.Equal(a, b))
	}
	ref := records[0]
	for i, r := range records[1:] {
		if !sameGrid(r.Latitudes, ref.Latitudes) || !sameGrid(r.Longitudes, ref.Longitudes) {
			return nil, fmt.Errorf("GRIB2 grid mismatch: record %d has different lat/lon grid than record 0", i+1)
		}
	}

	grid := NewGrid(0.5) // 0.5 degrees ~ 30-35nm at mid-latitudes
	grid.Ni = ref.GridNi

	for ptIdx := range ref.NumPoints {
		lon := ref.Longitudes[ptIdx]
		if lon > 180 {
			lon -= 360
		}
		pt := math.Point2LL{lon, ref.Latitudes[ptIdx]}
		grid.AddPoint(pt, ptIdx)
	}

	LogInfo("Built grid: %d cells, %d points", len(grid.Cells), grid.PointCount())

	// Free lat/lon arrays on all records now that the grid holds locations.
	for _, r := range records {
		r.Latitudes = nil
		r.Longitudes = nil
	}

	return grid, nil
}
