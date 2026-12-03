// rand/rand_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package rand

import (
	"encoding/json"
	"testing"

	"github.com/vmihailenco/msgpack/v5"
)

func TestPermutationElement(t *testing.T) {
	for _, n := range []int{8, 31, 10523} {
		for _, h := range []uint32{0, 0xff, 0xfeedface} {
			m := make(map[int]int)

			for i := range n {
				perm := PermutationElement(i, n, h)
				if _, ok := m[perm]; ok {
					t.Errorf("%d: appeared multiple times", perm)
				}
				m[perm] = i
			}
		}
	}
}

func TestRandomPermute(t *testing.T) {
	r := Make()
	r.Seed(6502)

	for _, n := range []int{0, 1, 5, 11, 42} {
		s := make([]int, n)
		for i := range n {
			s[i] = i
		}
		got := make([]bool, n)

		seed := r.Uint32()
		for i, v := range PermuteSlice(s, seed) {
			if i != v {
				t.Errorf("mismatch index/value: %d/%d slice %+v", i, v, s)
			}
			if got[i] {
				t.Errorf("got %d repeatedly, slice %+v", i, s)
			}
			got[i] = true
		}
		for i, g := range got {
			if !g {
				t.Errorf("never got index %d", i)
			}
		}
	}
}

func TestSampleFiltered(t *testing.T) {
	r := Make()
	r.Seed(6502)

	if SampleFiltered(r, []int{}, func(int) bool { return true }) != -1 {
		t.Errorf("Returned non-zero for empty slice")
	}
	if SampleFiltered(r, []int{0, 1, 2, 3, 4}, func(int) bool { return false }) != -1 {
		t.Errorf("Returned non-zero for fully filtered")
	}
	if idx := SampleFiltered(r, []int{0, 1, 2, 3, 4}, func(v int) bool { return v == 3 }); idx != 3 {
		t.Errorf("Returned %d rather than 3 for filtered slice", idx)
	}

	var counts [5]int
	for range 9000 {
		idx := SampleFiltered(r, []int{0, 1, 2, 3, 4}, func(v int) bool { return v&1 == 0 })
		counts[idx]++
	}
	if counts[1] != 0 || counts[3] != 0 {
		t.Errorf("Incorrectly sampled odd items. Counts: %+v", counts)
	}

	slop := 100
	if counts[0] < 3000-slop || counts[0] > 3000+slop ||
		counts[2] < 3000-slop || counts[2] > 3000+slop ||
		counts[4] < 3000-slop || counts[4] > 3000+slop {
		t.Errorf("Didn't find roughly 3000 samples for the even items. Counts: %+v", counts)
	}
}

func TestSampleWeighted(t *testing.T) {
	a := []int{1, 2, 3, 4, 5, 0, 10, 13}
	counts := make(map[int]int)

	n := 100000
	r := Make()
	r.Seed(6502)
	for range n {
		v, ok := SampleWeighted(r, a, func(v int) int { return v })
		if !ok {
			t.Errorf("Unexpected failure of SampleWeighted")
		} else {
			counts[v]++
		}
	}

	sum := 0
	for _, v := range a {
		sum += v
	}

	for _, v := range a {
		expected := v * n / sum
		c := counts[v]
		if v == 0 && c != 0 {
			t.Errorf("Expected 0 samples for 0. Got %d", c)
		} else if c < expected-300 || c > expected+300 {
			t.Errorf("Expected roughly %d samples for %d. Got %d [%v]", expected, v, c, counts)
		}
	}
}

// advance pulls n values from r so two generators that diverge produce
// observably different output.
func advance(r *Rand, n int) []uint32 {
	out := make([]uint32, n)
	for i := range out {
		out[i] = r.Uint32()
	}
	return out
}

func TestRandJSONRoundtrip(t *testing.T) {
	r := Make()
	r.Seed(6502)
	_ = advance(r, 5) // burn some state so we're not marshaling the seed point

	data, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}

	var restored Rand
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}

	want := advance(r, 16)
	got := advance(&restored, 16)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("post-roundtrip output diverged at %d: got %#x want %#x", i, got[i], want[i])
		}
	}
}

func TestRandMsgpackRoundtrip(t *testing.T) {
	r := Make()
	r.Seed(6502)
	_ = advance(r, 5)

	data, err := msgpack.Marshal(r)
	if err != nil {
		t.Fatalf("MarshalMsgpack: %v", err)
	}

	var restored Rand
	if err := msgpack.Unmarshal(data, &restored); err != nil {
		t.Fatalf("UnmarshalMsgpack: %v", err)
	}

	want := advance(r, 16)
	got := advance(&restored, 16)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("post-roundtrip output diverged at %d: got %#x want %#x", i, got[i], want[i])
		}
	}
}

func TestSampleWeightedFloat(t *testing.T) {
	type item struct {
		value  string
		weight float64
	}
	items := []item{
		{"low", 0.5},
		{"medium", 1.0},
		{"high", 2.5},
		{"zero", 0.0},
	}

	counts := make(map[string]int)
	n := 100000
	r := Make()
	r.Seed(6502)
	for range n {
		v, ok := SampleWeighted(r, items, func(i item) float64 { return i.weight })
		if !ok {
			t.Errorf("Unexpected failure of SampleWeighted with float weights")
		} else {
			counts[v.value]++
		}
	}

	sum := 0.0
	for _, item := range items {
		sum += item.weight
	}

	for _, item := range items {
		expected := int(item.weight * float64(n) / sum)
		c := counts[item.value]
		if item.weight == 0 && c != 0 {
			t.Errorf("Expected 0 samples for zero weight. Got %d", c)
		} else if item.weight > 0 && (c < expected-300 || c > expected+300) {
			t.Errorf("Expected roughly %d samples for %s (weight %.1f). Got %d [%v]",
				expected, item.value, item.weight, c, counts)
		}
	}
}

func TestClone(t *testing.T) {
	r := New(6502)
	r.Float32()

	c := r.Clone()
	var fromClone []float32
	for range 10 {
		fromClone = append(fromClone, c.Float32())
	}
	for i, want := range fromClone {
		if got := r.Float32(); got != want {
			t.Errorf("draw %d: original gave %v after its clone gave %v", i, got, want)
		}
	}
}
