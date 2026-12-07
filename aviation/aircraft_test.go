// aviation/aircraft_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"testing"
)

func TestCwtApproachSeparationTable(t *testing.T) {
	type testcase struct {
		front, back string
		expect      float32
	}
	for _, tc := range []testcase{
		{front: "B", back: "G", expect: 5},
		{front: "NOWGT", back: "G", expect: 10},
		{front: "A", back: "D", expect: 6},
		{front: "C", back: "D", expect: 0},
		{front: "C", back: "E", expect: 3.5},
		{front: "D", back: "B", expect: 3},
		{front: "E", back: "H", expect: 0},
		{front: "E", back: "I", expect: 4},
	} {
		if s := cwtApproachSeparation(tc.front, tc.back); s != tc.expect {
			t.Errorf("cwtApproachSeparation(%q, %q) = %f. Expected %f", tc.front, tc.back, s, tc.expect)
		}
	}
}

func TestDirectlyBehindCWTSeparation(t *testing.T) {
	type testcase struct {
		front, back string
		expect      float32
	}
	for _, tc := range []testcase{
		{front: "B", back: "G", expect: 5},
		{front: "B", back: "I", expect: 5},
		{front: "NOWGT", back: "G", expect: 10},
		{front: "A", back: "D", expect: 6},
		{front: "C", back: "D", expect: 0},
		{front: "C", back: "E", expect: 3.5},
		{front: "D", back: "B", expect: 3},
		{front: "E", back: "H", expect: 0},
		{front: "E", back: "I", expect: 4},
		{front: "F", back: "I", expect: 0},
	} {
		if s := CWTDirectlyBehindSeparation(tc.front, tc.back); s != tc.expect {
			t.Errorf("CWTDirectlyBehindSeparation(%q, %q) = %f. Expected %f", tc.front, tc.back, s, tc.expect)
		}
	}
}

func TestCWTApproachSeparation(t *testing.T) {
	type testcase struct {
		front, back  string
		eligible25nm bool
		expect       float32
	}
	for _, tc := range []testcase{
		// Table lookup value, no 2.5nm
		{front: "B", back: "G", eligible25nm: false, expect: 5},
		// Zero from table → defaults to 3
		{front: "G", back: "G", eligible25nm: false, expect: 3},
		// Zero from table, eligible → 2.5
		{front: "G", back: "G", eligible25nm: true, expect: 2.5},
		{front: "E", back: "A", eligible25nm: true, expect: 2.5},
		// Bug fix cases: these have 0 in the CWT matrix, so eligible → 2.5
		{front: "F", back: "G", eligible25nm: true, expect: 2.5},
		{front: "F", back: "H", eligible25nm: true, expect: 2.5},
		{front: "C", back: "B", eligible25nm: true, expect: 2.5},
		// Same pairs without eligibility → 3
		{front: "F", back: "G", eligible25nm: false, expect: 3},
		{front: "F", back: "H", eligible25nm: false, expect: 3},
		{front: "C", back: "B", eligible25nm: false, expect: 3},
		// Non-zero table values are unaffected by eligibility
		{front: "A", back: "I", eligible25nm: true, expect: 8},
		{front: "D", back: "I", eligible25nm: true, expect: 6},
		// Not eligible
		{front: "E", back: "A", eligible25nm: false, expect: 3},
	} {
		if got := CWTApproachSeparation(tc.front, tc.back, tc.eligible25nm); got != tc.expect {
			t.Errorf("CWTApproachSeparation(%q, %q, %v) = %v, expected %v",
				tc.front, tc.back, tc.eligible25nm, got, tc.expect)
		}
	}
}

func TestAircraftClassMatches(t *testing.T) {
	seedTestPerformance(t)

	jet := AircraftClassHeavyJet | AircraftClassNonheavyJet
	for _, tc := range []struct {
		class  AircraftClass
		acType string
		want   bool
	}{
		{0, "B738", true},
		{0, "ZZZZ", true},
		{jet, "B738", true},
		{jet, "B77W", true},
		{jet, "C172", false},
		{AircraftClassHeavyJet, "B77W", true},
		{AircraftClassHeavyJet, "A388", true},
		{AircraftClassHeavyJet, "B738", false},
		{AircraftClassNonheavyJet, "B738", true},
		{AircraftClassNonheavyJet, "B77W", false},
		{AircraftClassProp, "C172", true},
		{AircraftClassProp, "DH8D", false},
		{AircraftClassTurboprop, "DH8D", true},
		{AircraftClassProp | AircraftClassTurboprop, "DH8D", true},
		{AircraftClassProp, "ZZZZ", false},
	} {
		if got := tc.class.Matches(testLocator{}, tc.acType); got != tc.want {
			t.Errorf("class %b Matches(%s) = %v, want %v", tc.class, tc.acType, got, tc.want)
		}
	}
}

func TestAircraftClassCoveredBy(t *testing.T) {
	jet := AircraftClassHeavyJet | AircraftClassNonheavyJet
	all := jet | AircraftClassProp | AircraftClassTurboprop
	for _, tc := range []struct {
		class, classes AircraftClass
		want           bool
	}{
		{jet, jet, true},
		{AircraftClassHeavyJet, jet, true},
		{jet, AircraftClassHeavyJet, false},
		{jet, 0, false},                 // nothing has been taken yet
		{0, all, true},                  // the zero value admits everything...
		{0, jet, false},                 // ...so only everything covers it
		{AircraftClassProp, jet, false}, // disjoint classes
		{jet | AircraftClassProp, jet, false},
	} {
		if got := tc.class.coveredBy(tc.classes); got != tc.want {
			t.Errorf("%b coveredBy %b = %v, want %v", tc.class, tc.classes, got, tc.want)
		}
	}
}

func TestAircraftClassJSON(t *testing.T) {
	for _, tc := range []struct {
		json string
		want AircraftClass
	}{
		{`"prop"`, AircraftClassProp},
		{`"jet"`, AircraftClassHeavyJet | AircraftClassNonheavyJet},
		{`"heavy"`, AircraftClassHeavyJet},
		{`"nonheavy"`, AircraftClassNonheavyJet},
		{`["prop", "turboprop"]`, AircraftClassProp | AircraftClassTurboprop},
		{`["heavy", "nonheavy"]`, AircraftClassHeavyJet | AircraftClassNonheavyJet},
	} {
		var c AircraftClass
		if err := json.Unmarshal([]byte(tc.json), &c); err != nil {
			t.Errorf("%s: %v", tc.json, err)
		} else if c != tc.want {
			t.Errorf("%s: got %b, want %b", tc.json, c, tc.want)
		}

		// The minimal marshaled form must unmarshal back to the same bits.
		b, err := json.Marshal(c)
		if err != nil {
			t.Errorf("%s: marshal: %v", tc.json, err)
			continue
		}
		var rt AircraftClass
		if err := json.Unmarshal(b, &rt); err != nil {
			t.Errorf("%s: round trip: %v", string(b), err)
		} else if rt != c {
			t.Errorf("%s: round trip via %s gave %b, want %b", tc.json, string(b), rt, c)
		}
	}

	var c AircraftClass
	if err := json.Unmarshal([]byte(`"floatplane"`), &c); err == nil {
		t.Errorf("unknown class did not error")
	}
	if err := json.Unmarshal([]byte(`["jet", "wrong"]`), &c); err == nil {
		t.Errorf("unknown class in list did not error")
	}
}
