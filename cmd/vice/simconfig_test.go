// cmd/vice/simconfig_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/traffic"
)

func TestNormalizeTrafficSourceConfig(t *testing.T) {
	spec := &scenario.Spec{
		Timetables: []traffic.TimetableSummary{
			{ID: "development-test", Name: "Development Test", Airport: "KMSP"},
		},
		TrafficSources: []sim.TrafficSource{sim.TrafficSourceScenario, sim.TrafficSourceTimetable},
		LaunchConfig: sim.LaunchConfig{
			TrafficSource:               sim.TrafficSourceTimetable,
			TimetableStartMinute:        2000,
			PublishedArrivalRateScale:   -0.5,
			PublishedDepartureRateScale: 10,
		},
	}

	normalizeTrafficSourceConfig(spec)

	if got, want := spec.LaunchConfig.TimetableID, "development-test"; got != want {
		t.Fatalf("TimetableID = %q, want %q", got, want)
	}
	if got, want := spec.LaunchConfig.TimetableAirport, av.ICAOAirportCode("KMSP"); got != want {
		t.Fatalf("TimetableAirport = %q, want %q", got, want)
	}
	if got, want := spec.LaunchConfig.TimetableStartMinute, 1439; got != want {
		t.Fatalf("TimetableStartMinute = %d, want %d", got, want)
	}
	if got, want := spec.LaunchConfig.PublishedArrivalRateScale, float32(0); got != want {
		t.Fatalf("PublishedArrivalRateScale = %f, want %f", got, want)
	}

	if got, want := spec.LaunchConfig.PublishedDepartureRateScale,
		float32(sim.MaxPublishedRateScale); got != want {
		t.Fatalf("PublishedDepartureRateScale = %f, want %f", got, want)
	}
}

func TestNormalizeTrafficSourceConfigWithoutTimetables(t *testing.T) {
	spec := &scenario.Spec{
		TrafficSources: []sim.TrafficSource{sim.TrafficSourceScenario},
		LaunchConfig: sim.LaunchConfig{
			TrafficSource: sim.TrafficSourceTimetable,
			TimetableID:   "missing",
		},
	}

	normalizeTrafficSourceConfig(spec)

	if spec.LaunchConfig.TrafficSource != sim.TrafficSourceScenario {
		t.Fatalf("TrafficSource = %v, want scenario", spec.LaunchConfig.TrafficSource)
	}
	if spec.LaunchConfig.TimetableID != "" {
		t.Fatalf("TimetableID = %q, want empty", spec.LaunchConfig.TimetableID)
	}
	if spec.LaunchConfig.TimetableAirport != "" {
		t.Fatalf("TimetableAirport = %q, want empty", spec.LaunchConfig.TimetableAirport)
	}
}

func TestNormalizeTrafficSourceConfigWithoutHistoricalFlights(t *testing.T) {
	spec := &scenario.Spec{
		TrafficSources: []sim.TrafficSource{sim.TrafficSourceScenario},
		LaunchConfig: sim.LaunchConfig{
			TrafficSource: sim.TrafficSourceHistorical,
		},
	}

	normalizeTrafficSourceConfig(spec)

	if spec.LaunchConfig.TrafficSource != sim.TrafficSourceScenario {
		t.Fatalf("TrafficSource = %v, want scenario", spec.LaunchConfig.TrafficSource)
	}
}

// A scenario with no airlines of its own can't be flown from the scenario
// source, so the client must start on one the server actually offers.
func TestNormalizeTrafficSourceConfigWithoutScenarioTraffic(t *testing.T) {
	spec := &scenario.Spec{
		TrafficSources: []sim.TrafficSource{sim.TrafficSourceHistorical},
		LaunchConfig: sim.LaunchConfig{
			TrafficSource: sim.TrafficSourceScenario,
		},
	}

	normalizeTrafficSourceConfig(spec)

	if spec.LaunchConfig.TrafficSource != sim.TrafficSourceHistorical {
		t.Fatalf("TrafficSource = %v, want historical", spec.LaunchConfig.TrafficSource)
	}
}
