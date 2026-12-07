// cmd/importfixpairs/parse_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"testing"
)

// testDump is a miniature version of the three DMS window dumps: two fix
// pairs per flight type bucket plus wildcards, a single configuration plan,
// and a reassignment section whose columns continue in a second table.
const testDump = `
####################  Fix Pair Configurations (1 of 2)  ####################

******* FIXPAIRS *******
----------------------------------------------------------------------------------------------------------------------------
|#.    |fixpair_id |Facility Id |Terminal Sector |Entry Fix |Exit Fix |Flight Type |From Facility |Fix Pair Id |RNAV Route |
----------------------------------------------------------------------------------------------------------------------------
|1     |1000       |NNN         |N               |ARD       |EWR      |A           |ZCN           |            |Y          |
|2     |1001       |NNN         |N               |ARD       |~~~      |A           |ZCN           |            |           |
|3     |1002       |NNN         |N               |JFK       |~~~      |P           |              |            |           |
|4     |1003       |NNN         |N               |ZZZ       |~~~      |E           |ZCN           |            |           |
|5     |1004       |NNN         |N               |NTC       |~~~      |A           |ZCN           |            |           |
|6     |1005       |NNN         |N               |ANY       |~~~      |*           |ZCN           |            |           |
----------------------------------------------------------------------------------------------------------------------------

******* CONFIGURATION *******
----------------------------------------------------------------------
|#.    |Facility ID |Config ID |Config Name          |Strt Config ID |
--------============-==========---------------------------------------
|1     |NNN         |CP1       |CONFIGURATION 1      |Y              |
----------------------------------------------------------------------

******* FIXPAIRS_RNAV *******
------------------------------------------------------------------------
|#.    |fixpair_id |fix1 |fix2 |type_of_flight |Config ID |RNAV Region |
------------------------------------------------------------------------
|    |           |     |     |               |          |            |
------------------------------------------------------------------------

******* FIXPAIRS_TCP *******
------------------------------------------------------------------------
|#.    |fixpair_id |fix1 |fix2 |type_of_flight |Config ID |Logical TCP |
------------------------------------------------------------------------
|1     |1002       |JFK  |~~~  |P              |CP1       |2J          |
|2     |1000       |ARD  |EWR  |A              |CP1       |4P          |
|3     |1001       |ARD  |~~~  |A              |CP1       |4H          |
|4     |1003       |ZZZ  |~~~  |E              |CP1       |7S          |
|5     |1005       |ANY  |~~~  |*              |CP1       |1D          |
------------------------------------------------------------------------

******* FIXPAIR_REASSIGNMENT *******
-----------------------------------------------------------------------------------------------------------------------
|#.    |seq_id |Terminal Area I |Reassignment Ty |FP-Fix 1 |FP-Fix 2 |Lower Band |Upper Band |A/C Type Class |ACID    |
--------=======-================-================-=========-=========-===========-===========-===============-========-
|1     |1      |NNN             |TCP             |ARD      |EWR      |041        |999        |*              |*       |
|2     |0      |NNN             |TCP             |ARD      |EWR      |000        |040        |J              |Nd***** |
|3     |2      |NNN             |AHO             |ARD      |EWR      |000        |999        |*              |*       |
-----------------------------------------------------------------------------------------------------------------------

---------------------------------------------------------------------
|#.    |Type of Flight |Active Runway |Derived-Fix 1 |Derived-Fix 2 |
--------===============-==============-------------------------------
|1     |A              |*             |AR2           |EWR           |
|2     |A              |22L           |AR1           |*             |
|3     |A              |*             |ARX           |EWR           |
---------------------------------------------------------------------

;END
`

func testAdaptation(t *testing.T) (*adaptation, []string) {
	t.Helper()
	a, warnings, err := buildAdaptation(parseReport(testDump))
	if err != nil {
		t.Fatalf("buildAdaptation: %v", err)
	}
	return a, warnings
}

func TestParseReport(t *testing.T) {
	sections := parseReport(testDump)
	names := make(map[string]int)
	for _, s := range sections {
		names[s.name] = len(s.tables)
	}
	for name, tables := range map[string]int{
		"FIXPAIRS": 1, "CONFIGURATION": 1, "FIXPAIRS_RNAV": 1,
		"FIXPAIRS_TCP": 1, "FIXPAIR_REASSIGNMENT": 2, // continuation table
	} {
		if names[name] != tables {
			t.Errorf("section %s: %d tables, want %d", name, names[name], tables)
		}
	}
	for _, s := range sections {
		if s.name == "FIXPAIRS_RNAV" && len(s.tables[0].rows) != 0 {
			t.Errorf("all-blank placeholder row should be skipped, got %v", s.tables[0].rows)
		}
	}
}
