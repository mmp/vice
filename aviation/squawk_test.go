// aviation/squawk_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"testing"

	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

func TestParseSquawk(t *testing.T) {
	for _, squawk := range []string{"", "1", "11111", "7778", "0801", "9000"} {
		if _, err := ParseSquawk(squawk); err == nil {
			t.Errorf("Expected error return value for invalid squawk %q", squawk)
		}
		if _, err := ParseSquawkOrBlock(squawk); err == nil {
			t.Errorf("Expected error return value for invalid squawk %q", squawk)
		}
	}

	for _, squawk := range []string{"12", "76"} {
		if _, err := ParseSquawk(squawk); err == nil {
			t.Errorf("Expected error return value for invalid squawk %q", squawk)
		}
		if _, err := ParseSquawkOrBlock(squawk); err != nil {
			t.Errorf("Unexpected error return value for squawk block %q", squawk)
		}
	}

	for _, squawk := range []string{"0601", "3700", "7777", "0000", "1724"} {
		if ps, err := ParseSquawk(squawk); err != nil {
			t.Errorf("%v: Unexpected error return value for valid squawk %q", err, squawk)
		} else if ps.String() != squawk {
			t.Errorf("Parsing squawk %s doesn't give match from String(): %s", squawk, ps.String())
		}
	}
}

func TestSquawkCodePoolBasics(t *testing.T) {
	p := MakeEnrouteSquawkCodePool(nil)

	r := rand.Make()
	sq, err := p.Get(r)
	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if !p.IsAssigned(sq) {
		t.Errorf("squawk not reported as assigned")
	}

	if err := p.Return(sq); err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	if p.IsAssigned(sq) {
		t.Errorf("unused squawk reported as assigned")
	}

	if err := p.Take(sq); err != nil {
		t.Errorf("unable to take unassigned code")
	}

	if !p.IsAssigned(sq) {
		t.Errorf("squawk not reported as assigned")
	}
}

// TestSquawkCodePoolsWithhold2000 verifies that neither pool hands out
// NoAssignedCodeSquawk, even from a range that covers it, or takes it back.
func TestSquawkCodePoolsWithhold2000(t *testing.T) {
	r := rand.Make()

	enroute := MakeEnrouteSquawkCodePool(nil)
	n := enroute.NumAvailable()
	_ = enroute.Return(NoAssignedCodeSquawk)
	if enroute.NumAvailable() != n {
		t.Error("enroute pool took back 2000")
	}

	local := MakeLocalSquawkCodePool(LocalSquawkCodePoolSpecifier{
		Pools: map[string]PoolSpecifier{
			"ifr": {Ranges: []string{"1777-2001"}},
			"vfr": {Ranges: []string{"0201-0277"}},
		},
	})
	_ = local.Return(NoAssignedCodeSquawk)
	for range 2 { // 1777 and 2001
		sq, _, err := local.Get("ifr", FlightRulesIFR, r)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if sq == NoAssignedCodeSquawk {
			t.Fatal("local pool handed out 2000")
		}
	}
	if _, _, err := local.Get("ifr", FlightRulesIFR, r); err != ErrNoMoreAvailableSquawkCodes {
		t.Errorf("expected the ifr pool to be empty, got %v", err)
	}
}

func TestSquawkCodePoolRandoms(t *testing.T) {
	p := MakeEnrouteSquawkCodePool(nil)
	assigned := make(map[Squawk]any)

	r := rand.Make()
	for i := range 100000 {
		sq, err := p.Get(r)
		if err != nil && p.NumAvailable() > 0 {
			t.Errorf("unexpected error: %v", err)
		} else if _, ok := assigned[sq]; ok {
			t.Errorf("%s: squawk code assigned more than once", sq)
		} else {
			assigned[sq] = nil
		}

		if i%100 == 0 {
			// Exhaustive check, only do it occasionally.
			for sq := range assigned {
				if !p.IsAssigned(sq) {
					t.Errorf("%s: assigned squawk reported as unassigned", sq)
				}
			}
		}

		avail := p.NumAvailable()
		if r.Float32() < .4 || avail == 0 {
			// return one of ours
			for sq = range assigned {
				delete(assigned, sq)
				break
			}
			p.Return(sq)

			if p.NumAvailable() != avail+1 {
				t.Errorf("didn't report another one available?")
			}
		}
	}
}

func TestLocalSquawkCodePool(t *testing.T) {
	spec := LocalSquawkCodePoolSpecifier{
		Pools: map[string]PoolSpecifier{
			"ifr": {
				Ranges:  []string{"0101-0177"},
				Backups: "1",
			},
			"vfr": {
				Ranges:  []string{"0201-0277"},
				Backups: "2",
			},
			"1": {
				Ranges:  []string{"0301-0377"},
				Backups: "234",
			},
			"2": {
				Ranges:  []string{"0401-0477"},
				Backups: "341",
			},
			"3": {
				Ranges: []string{"1602"},
			},
			"4": {
				Ranges:  []string{"0501-0577"},
				Backups: "12",
			},
		},
		BeaconCodeTable: BeaconCodeTableSpecifier{
			VFRCodes: []string{"1200-1202", "1204"},
		},
	}

	var e util.ErrorLogger
	spec.Finalize(&e)
	if e.HaveErrors() {
		t.Fatalf("Validation errors: %s", e.String())
	}

	pool := MakeLocalSquawkCodePool(spec)

	r := rand.Make()
	seen := make(map[Squawk]any)
	get := func(spec string, rules FlightRules) Squawk {
		sq, _, err := pool.Get(spec, rules, r)
		if err != nil {
			t.Errorf("+: %s", err)
		}
		if _, ok := seen[sq]; ok {
			t.Errorf("%s has been returned twice", sq)
		}
		seen[sq] = nil
		return sq
	}

	if c := get("+", FlightRulesIFR); c < 0o0101 || c > 0o0177 {
		t.Errorf("unexpected code %s", c)
	}
	if c := get("/", FlightRulesVFR); c < 0o0201 || c > 0o0277 {
		t.Errorf("unexpected code %s", c)
	}
	if c := get("/3", FlightRulesUnknown); c != 0o1602 {
		t.Errorf("unexpected code %s", c)
	}
	if _, _, err := pool.Get("/3", FlightRulesUnknown, r); err == nil {
		t.Errorf("didn't get expected error from empty pool")
	}

	// Exhaust the IFR pool and make sure we go to pool 1 next. There are
	// 63 codes and one has been taken, so take 62 more now.
	for range 62 {
		if c := get("+", FlightRulesIFR); c < 0o0101 || c > 0o0177 {
			t.Errorf("unexpected code %s", c)
		}
	}
	if c := get("+", FlightRulesIFR); c < 0o0301 || c > 0o0377 { // should go to the backup
		t.Errorf("unexpected code %s", c)
	}

	// Keep taking from IFR / pool 1 until pool 1 is exhausted. Once 1 is exhausted, IFR should report an error since it only has a single backup pool, pool 1.
	// We've only taken 1 from pool 1, so here we go...
	for range 31 {
		if c := get("+", FlightRulesIFR); c < 0o0301 || c > 0o0377 {
			t.Errorf("unexpected code %s", c)
		}
		if c := get("/1", FlightRulesIFR); c < 0o0301 || c > 0o0377 {
			t.Errorf("unexpected code %s", c)
		}
	}

	// Now IFR should fail and going to pool 1 directly should go to pool 2.
	if _, _, err := pool.Get("ifr", FlightRulesIFR, r); err == nil {
		t.Errorf("didn't get expected error from empty pool")
	}
	if c := get("/1", FlightRulesIFR); c < 0o0401 || c > 0o0477 {
		t.Errorf("unexpected code %s", c)
	}
}

func TestLocalSquawkCodePoolSpecifierFinalize(t *testing.T) {
	basePools := func() map[string]PoolSpecifier {
		return map[string]PoolSpecifier{
			"ifr": {Ranges: []string{"0101-0177"}},
			"vfr": {Ranges: []string{"0201-0277"}},
		}
	}

	cases := []struct {
		name string
		spec LocalSquawkCodePoolSpecifier
	}{
		{
			name: "reversed range",
			spec: LocalSquawkCodePoolSpecifier{
				Pools: map[string]PoolSpecifier{
					"ifr": {Ranges: []string{"0177-0101"}},
					"vfr": {Ranges: []string{"0201-0277"}},
				},
			},
		},
		{
			name: "invalid octal high code",
			spec: LocalSquawkCodePoolSpecifier{
				Pools: map[string]PoolSpecifier{
					"ifr": {Ranges: []string{"0101-0199"}},
					"vfr": {Ranges: []string{"0201-0277"}},
				},
			},
		},
		{
			name: "empty ranges",
			spec: LocalSquawkCodePoolSpecifier{
				Pools: map[string]PoolSpecifier{
					"ifr": {Ranges: nil},
					"vfr": {Ranges: []string{"0201-0277"}},
				},
			},
		},
		{
			name: "contained overlap",
			spec: LocalSquawkCodePoolSpecifier{
				Pools: map[string]PoolSpecifier{
					"ifr": {Ranges: []string{"0100-0300"}},
					"vfr": {Ranges: []string{"0200-0210"}},
				},
			},
		},
		{
			name: "invalid backup pool character",
			spec: func() LocalSquawkCodePoolSpecifier {
				p := basePools()
				p["1"] = PoolSpecifier{Ranges: []string{"0301-0377"}, Backups: "5"}
				return LocalSquawkCodePoolSpecifier{Pools: p}
			}(),
		},
		{
			name: "self backup pool",
			spec: func() LocalSquawkCodePoolSpecifier {
				p := basePools()
				p["1"] = PoolSpecifier{Ranges: []string{"0301-0377"}, Backups: "1"}
				return LocalSquawkCodePoolSpecifier{Pools: p}
			}(),
		},
		{
			name: "undefined backup pool",
			spec: func() LocalSquawkCodePoolSpecifier {
				p := basePools()
				p["1"] = PoolSpecifier{Ranges: []string{"0301-0377"}, Backups: "2"}
				return LocalSquawkCodePoolSpecifier{Pools: p}
			}(),
		},
		{
			name: "invalid vfr beacon code with empty pools",
			spec: LocalSquawkCodePoolSpecifier{
				BeaconCodeTable: BeaconCodeTableSpecifier{
					VFRCodes: []string{"1299-1200"},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var e util.ErrorLogger
			tc.spec.Finalize(&e)
			if !e.HaveErrors() {
				t.Errorf("%s: expected validation error", tc.name)
			}
		})
	}
}
