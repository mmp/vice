// cmd/sttreview/reports_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"testing"

	"github.com/mmp/vice/speech/stt"
)

// A report that names the approaches its aircraft expect gets their IDs,
// and a report that has the IDs stays as it is.
func TestConvertApproachNames(t *testing.T) {
	candidates := map[string]string{"ILS Runway 22L": "I2L", "Visual Approach Runway 18": "V18"}
	r := testReport("d/1", "s", 0, "", "")
	r.STTAircraft = map[string]stt.Aircraft{
		"candidate":       {AssignedApproach: "ILS Runway 22L", CandidateApproaches: candidates},
		"plain visual":    {AssignedApproach: "Visual Approach Runway 26", CandidateApproaches: candidates},
		"scenario visual": {AssignedApproach: "Visual Approach Runway 18", CandidateApproaches: candidates},
		"not a candidate": {AssignedApproach: "RNAV Runway 4", CandidateApproaches: candidates},
		"none":            {CandidateApproaches: candidates},
	}
	want := map[string]string{"candidate": "I2L", "plain visual": "_VIS26", "scenario visual": "V18",
		"not a candidate": "RNAV Runway 4", "none": ""}
	for _, pass := range []string{"names", "IDs"} {
		convertApproachNames([]*report{r})
		for name, id := range want {
			if got := r.STTAircraft[name].AssignedApproach; got != id {
				t.Errorf("%s, from %s: %q, want %q", name, pass, got, id)
			}
		}
	}
}
