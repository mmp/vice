// scenario/filters_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// TestAirportFiltersCoverTheField verifies that the default airport filter
// regions include an aircraft on the ground at the airport, including at
// fields at or below sea level.
func TestAirportFiltersCoverTheField(t *testing.T) {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KTRM": {Id: "KTRM", Elevation: -114, Location: math.Point2LL{-116.16, 33.63}},
			"KMSY": {Id: "KMSY", Elevation: 0, Location: math.Point2LL{-90.26, 29.99}},
			"KDEN": {Id: "KDEN", Elevation: 5434, Location: math.Point2LL{-104.67, 39.86}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	airports := []av.ICAOAirportCode{"KTRM", "KMSY", "KDEN"}
	var e util.ErrorLogger
	regions := makeCircleAirportFilters("NOCA", "CONFLICT SUPPRESS", 5, 3000, airports, &e)
	if e.HaveErrors() {
		t.Fatal(e.String())
	}

	for _, icao := range airports {
		ap := db.DB.Airports[icao]
		if !regions.Inside(ap.Location, ap.Elevation) {
			t.Errorf("%s: aircraft on the ground at %d' is not inside the airport's filter region",
				icao, ap.Elevation)
		}
	}
}

// A departure waiting to take off sits at the end of the runway, short of a
// displaced threshold; the airport's polygon regions still have to cover it.
func TestAirportPolygonFiltersCoverRunwayEnds(t *testing.T) {
	const nmPerLongitude = 46
	pt := func(x, y float32) math.Point2LL { return math.NM2LL([2]float32{x, y}, nmPerLongitude) }
	rwy := func(id av.RunwayID, threshold, start math.Point2LL) av.Runway {
		return av.Runway{Id: id, Threshold: threshold, Start: start}
	}

	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Airports: map[av.ICAOAirportCode]db.Airport{
			"KONE": {Id: "KONE", Elevation: 20, Location: pt(1, 0), Runways: []av.Runway{
				rwy("9", pt(0.5, 0), pt(0, 0)),
				rwy("27", pt(2, 0), pt(2, 0)),
			}},
			"KTWO": {Id: "KTWO", Elevation: 20, Location: pt(1, 0), Runways: []av.Runway{
				rwy("9", pt(0.4, 0), pt(0, 0)),
				rwy("27", pt(2, 0), pt(2, 0)),
				rwy("18", pt(1, 1), pt(1, 1)),
				rwy("36", pt(1, -1), pt(1, -1)),
			}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	airports := []av.ICAOAirportCode{"KONE", "KTWO"}
	var e util.ErrorLogger
	regions := makePolygonAirportFilters("SURF", "SURFACE TRACKING", 0.15, 200, airports, nmPerLongitude, &e)
	if e.HaveErrors() {
		t.Fatal(e.String())
	}

	for _, icao := range airports {
		ap := db.DB.Airports[icao]
		for _, r := range ap.Runways {
			if !regions.Inside(r.Start, ap.Elevation) {
				t.Errorf("%s: a departure waiting on runway %s is not inside the airport's filter region", icao, r.Id)
			}
		}
	}
}
