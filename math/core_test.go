// math/core_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package math

import (
	"math"
	"testing"
)

func TestSignBit(t *testing.T) {
	for _, v := range []float32{-1, 0, -0, 1, 55, -125.2} {
		if SignBit(v) != math.Signbit(float64(v)) {
			t.Errorf("%f: got %v for sign bit; expected %v", v, SignBit(v), math.Signbit(float64(v)))
		}
	}
}
