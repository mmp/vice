// scenario/group_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"slices"
	"testing"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
)

// A misspelled fix is offered the similarly-spelled ones near the facility, not
// the ones across the country.
func TestSimilarStaysNearTheFacility(t *testing.T) {
	oldDB := db.DB
	db.DB = &db.StaticDatabase{
		Fixes: map[string]db.Fix{
			"MERIT": {Id: "MERIT", Location: math.Point2LL{-73.13, 41.38}},  // ~50nm from JFK
			"MERIK": {Id: "MERIK", Location: math.Point2LL{-118.41, 33.94}}, // Los Angeles
			"ABCDE": {Id: "ABCDE", Location: math.Point2LL{-118.41, 33.94}},
			"ABXDE": {Id: "ABXDE", Location: math.Point2LL{-73.13, 41.38}},
		},
	}
	t.Cleanup(func() { db.DB = oldDB })

	sg := &Group{TRACON: "N90", Fixes: map[string]math.Point2LL{"MERIX": {-73.9, 40.8}}}
	sg.FacilityConfig.FacilityAdaptation.Center.Point2LL = math.Point2LL{-73.78, 40.64}

	if got := sg.Similar("MERIZ"); !slices.Equal(got, []string{"MERIT", "MERIX"}) {
		t.Errorf("expected the nearby MERIT and scenario fix MERIX, got %v", got)
	}
	// The one-edit match is across the country, so the nearby two-edit one
	// is offered instead.
	if got := sg.Similar("ABCDF"); !slices.Equal(got, []string{"ABXDE"}) {
		t.Errorf("expected the nearby ABXDE, got %v", got)
	}
}

// TestLocateFRDFromRedefinedFix checks that an FRD off a fix that the scenario
// group redefines is measured from the group's definition and not from the
// published fix of the same name: the Academy's BRITT is near Tulsa, while the
// published one is in Indiana.
func TestLocateFRDFromRedefinedFix(t *testing.T) {
	db.InitDB()
	britt := math.Point2LL{-95.612015, 36.349606}
	sg := &Group{Fixes: map[string]math.Point2LL{"BRITT": britt}}

	if p, ok := sg.Locate("BRITT090020"); !ok {
		t.Error("BRITT090020 doesn't locate")
	} else if d := math.NMDistance2LL(britt, p); math.Abs(d-20) > 0.2 {
		t.Errorf("BRITT090020 is %.1fnm from the group's BRITT", d)
	}
}
