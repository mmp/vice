// cmd/importfixpairs/sigpoints_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"encoding/json"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/sim"
)

const testConfig = `{
  "name": "Test",
  "control_positions": {
    "2J": {"radio_name": "x", "frequency": 120000000},
    "4P": {"radio_name": "x", "frequency": 120100000},
    "4H": {"radio_name": "x", "frequency": 120200000},
    "1D": {"radio_name": "x", "frequency": 120300000}
  },
  "facility_adaptations": {
    "video_map_file": "foo.zst",
    "significant_points": {
      "ARD": {"location": "N040.00.00.000,W074.00.00.000"}
    }
  }
}`

func TestFilterTCPs(t *testing.T) {
	a, _ := testAdaptation(t)
	var cfg struct {
		ControlPositions map[string]any `json:"control_positions"`
	}
	if err := json.Unmarshal([]byte(testConfig), &cfg); err != nil {
		t.Fatal(err)
	}
	positions := make(map[sim.TCP]*av.Controller)
	for tcp := range cfg.ControlPositions {
		positions[sim.TCP(tcp)] = &av.Controller{}
	}
	// 7S (the ZZZ overflight row and the ANY catch-all's only TCP for the
	// overflight bucket is 1D, so only the 7S row goes) is not a position.
	warnings := filterTCPs(a, positions)
	if !hasWarning(warnings, "7S") {
		t.Errorf("expected a warning about 7S, got %v", warnings)
	}
	for _, e := range a.overflight {
		if e.fixPair == [2]string{"ZZZ", "*"} {
			t.Errorf("ZZZ overflight row with unknown TCP 7S should have been dropped")
		}
	}
	if len(a.arrival) != 3 || len(a.departure) != 2 {
		t.Errorf("rows with known TCPs were disturbed: %d arrival, %d departure", len(a.arrival), len(a.departure))
	}
}

// testSigDump adapts ARONE (short name AR1) near the facility and a same-named
// point far away that the range check must reject for AR2.
const testSigDump = `
******* FIX *******
----------------------------------------------------------------------------------------------------------------------------
|#.    |Name    |Short Name |Description                    |Type |SIM Only |Display on SIM |Latitude |N/S |Longitude |E/W |
----------------------------------------------------------------------------------------------------------------------------
|1     |ARONE   |AR1        |ARD ONE LOW                    |OT   |N        |N              |400000   |N   |0740000   |W   |
|2     |ARTWO   |AR2        |ARD TWO HIGH                   |OT   |N        |N              |500000   |N   |1200000   |W   |
----------------------------------------------------------------------------------------------------------------------------
`

func TestResolveFixes(t *testing.T) {
	dump, err := parseSigPoints(parseReport(testSigDump))
	if err != nil {
		t.Fatal(err)
	}
	if len(dump) != 2 {
		t.Fatalf("parsed %d dump points, want 2", len(dump))
	}
	if got := dump[0].location.DMSString(); got != "N040.00.00.000,W074.00.00.000" {
		t.Errorf("ARONE location = %q", got)
	}

	fa := &sim.FacilityAdaptation{
		SignificantPoints: map[string]sim.SignificantPoint{"ARD": {}},
	}
	center, _ := math.ParseLatLong([]byte("N040.00.00.000,W074.00.00.000"))
	// ARD is already adapted; AR1 comes from the dump; AR2's dump point is out
	// of range; ZZZ resolves nowhere (db.DB is uninitialized in tests).
	sigs, airports, warnings := resolveFixes([]string{"AR1", "AR2", "ARD", "ZZZ"}, fa, dump, center, true, 200)
	if len(sigs) != 1 || !strings.Contains(sigs[0], `"ARONE"`) || !strings.Contains(sigs[0], `"short_name": "AR1"`) {
		t.Errorf("significant point entries = %v", sigs)
	}
	if len(airports) != 0 {
		t.Errorf("unexpected airport entries: %v", airports)
	}
	if !hasWarning(warnings, "AR2") || !hasWarning(warnings, "ZZZ") {
		t.Errorf("expected AR2 out-of-range and ZZZ underivable warnings, got %v", warnings)
	}
}
