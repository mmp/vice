// aviation/airline_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mmp/vice/rand"
)

// Callsign format characters other than #, @ and x are written as is.
func TestCallsignFormatLiterals(t *testing.T) {
	airline := func(icao string, formats ...string) Airline {
		al := Airline{ICAO: icao, Fleets: map[string][]FleetAircraft{"default": {{ICAO: "C172", Count: 1}}}}
		al.Callsign.CallsignFormats = formats
		return al
	}
	oldDB := testDB
	testDB = testDatabase{
		Airlines:            map[string]Airline{"C": airline("C", "F@@@", "G@@@"), "ERU": airline("ERU", "10#")},
		AircraftPerformance: map[string]AircraftPerformance{"C172": {}},
	}
	t.Cleanup(func() { testDB = oldDB })

	r := rand.Make()
	sample := func(icao string) string {
		_, cs := (AirlineSpecifier{ICAO: icao}).SampleAcTypeAndCallsign(testLocator{}, r, nil, false, "", "", nil)
		return cs
	}
	for icao, want := range map[string]*regexp.Regexp{
		"C":   regexp.MustCompile(`^C[FG][A-Z]{3}$`),
		"ERU": regexp.MustCompile(`^ERU10[0-9]$`),
	} {
		for range 50 {
			if cs := sample(icao); !want.MatchString(cs) {
				t.Errorf("%s: callsign %q, want %s", icao, cs, want)
				break
			}
		}
	}

	// Both of C's formats are used.
	var cf, cg bool
	for range 50 {
		switch cs := sample("C"); {
		case strings.HasPrefix(cs, "CF"):
			cf = true
		case strings.HasPrefix(cs, "CG"):
			cg = true
		}
	}
	if !cf || !cg {
		t.Errorf("C: CF used %v and CG used %v, want both", cf, cg)
	}
}
