// cmd/internal/coverselect/coverselect.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// Package coverselect chooses test inputs by what they cover, for the tools
// that curate test corpora (cmd/selecttraces and cmd/sttreview -select).
// An input's features are the things it covers: the statement blocks of
// the code under test that it ran, each with the power of two of how many
// times it ran, so that two inputs that run the same code different amounts
// differ, and whatever else the tool adds.
package coverselect

import (
	"bufio"
	"fmt"
	"math/bits"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Features numbers the features that inputs cover. It is safe for
// concurrent use.
type Features struct {
	mu  sync.Mutex
	ids map[string]int
}

func NewFeatures() *Features {
	return &Features{ids: make(map[string]int)}
}

// ID returns the number of the named feature.
func (f *Features) ID(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.ids[name]
	if !ok {
		id = len(f.ids)
		f.ids[name] = id
	}
	return id
}

// Len returns how many features there are.
func (f *Features) Len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.ids)
}

// ReadProfile returns the features in a Go coverage profile written in
// count mode: each block that ran and the power of two of its count.
func (f *Features) ReadProfile(path string) ([]int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var features []int
	sc := bufio.NewScanner(file)
	for sc.Scan() {
		// A line is "file:start,end statements count", after a "mode:" line.
		fields := strings.Fields(sc.Text())
		if len(fields) != 3 || fields[2] == "0" {
			continue
		}
		n, err := strconv.ParseUint(fields[2], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		features = append(features, f.ID(fields[0]+"#"+strconv.Itoa(bits.Len64(n))))
	}
	return features, sc.Err()
}

// Pick chooses inputs greedily and returns their indices in the order
// picked. features holds each input's features, and n is how many features
// there are. The kept inputs count as chosen from the start. Each pick is
// the eligible input with the most features that fewer than k chosen inputs
// have; among inputs with as many, better says which to prefer. Pick stops
// when no eligible input has such a feature.
func Pick(features [][]int, eligible []bool, kept []int, n, k int, better func(a, b int) bool) []int {
	have := make([]int, n) // how many chosen inputs have each feature
	taken := make([]bool, len(features))
	for _, i := range kept {
		taken[i] = true
		for _, f := range features[i] {
			have[f]++
		}
	}

	var picks []int
	for {
		best, bestGain := -1, 0
		for i, fs := range features {
			if taken[i] || !eligible[i] {
				continue
			}
			gain := 0
			for _, f := range fs {
				if have[f] < k {
					gain++
				}
			}
			if gain > 0 && (best < 0 || gain > bestGain || gain == bestGain && better(i, best)) {
				best, bestGain = i, gain
			}
		}
		if best < 0 {
			return picks
		}
		taken[best] = true
		picks = append(picks, best)
		for _, f := range features[best] {
			have[f]++
		}
	}
}

// AtLeast returns how many features at least m of the given inputs have.
func AtLeast(features [][]int, inputs []int, n, m int) int {
	have := make([]int, n)
	for _, i := range inputs {
		for _, f := range features[i] {
			have[f]++
		}
	}
	count := 0
	for _, h := range have {
		if h >= m {
			count++
		}
	}
	return count
}
