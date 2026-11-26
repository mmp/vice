// cmd/internal/coverselect/coverselect_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package coverselect

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cover.out")
	profile := "mode: count\n" +
		"x.go:1.1,2.2 1 0\n" + // did not run
		"x.go:3.1,4.2 1 1\n" + // once
		"x.go:5.1,6.2 2 3\n" + // three times: the same power of two as twice
		"x.go:7.1,8.2 1 40\n"
	if err := os.WriteFile(path, []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	f := NewFeatures()
	got, err := f.ReadProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{f.ID("x.go:3.1,4.2#1"), f.ID("x.go:5.1,6.2#2"), f.ID("x.go:7.1,8.2#6")}
	if !slices.Equal(got, want) || f.Len() != 3 {
		t.Errorf("features %v, want %v", got, want)
	}
}

func TestPick(t *testing.T) {
	features := [][]int{
		{0, 1, 2}, // kept
		{0, 1, 2, 3},
		{3},
		{4},       // not eligible
		{0, 1, 3}, // same gain as 2 after the first pick
	}
	eligible := []bool{true, true, true, false, true}
	prefer := func(a, b int) bool { return a < b }

	// With k = 1, input 1 adds feature 3 and nothing else is needed.
	if got := Pick(features, eligible, []int{0}, 5, 1, prefer); !slices.Equal(got, []int{1}) {
		t.Errorf("k=1 picked %v", got)
	}
	// With k = 2, input 1 brings 0-3 to two; then input 2 and input 4 each
	// add a second copy of 3, and the tie goes to the preferred one.
	if got := Pick(features, eligible, []int{0}, 5, 2, prefer); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("k=2 picked %v", got)
	}
	if got := AtLeast(features, []int{0, 1, 2}, 5, 2); got != 4 {
		t.Errorf("AtLeast gave %d features in two inputs, want 4", got)
	}
}
