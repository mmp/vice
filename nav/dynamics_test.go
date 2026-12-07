// nav/dynamics_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"testing"

	"github.com/mmp/vice/wx"
)

// TestAtmosClimbFactorNoNaN verifies that atmosClimbFactor does not
// return NaN or Inf at high altitudes (regression test for b51ae87d).
func TestAtmosClimbFactorNoNaN(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL/star DETGY/star",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "B738",
		InitialAltitude:  35000,
		InitialSpeed:     250,
		OnSTAR:           true,
	})

	for _, alt := range []float32{35000, 40000, 45000} {
		f.nav.FlightState.Altitude = alt
		wxs := wx.MakeStandardSampleForAltitude(alt)
		factor := atmosClimbFactor(f.nav.Perf, wxs)

		if factor != factor { // NaN check
			t.Errorf("atmosClimbFactor(alt=%.0f) returned NaN", alt)
		}
		if factor < 0.5 || factor > 1.0 {
			t.Errorf("atmosClimbFactor(alt=%.0f) = %.3f, expected [0.5, 1.0]", alt, factor)
		}
	}
}
