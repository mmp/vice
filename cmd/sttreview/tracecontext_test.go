// cmd/sttreview/tracecontext_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

// A report gets the aircraft as its trace has it at the tick that records
// the context's flight state, and only if the aircraft navigates there as
// the context says.
func TestFillTraceContexts(t *testing.T) {
	// The traces are private files.
	paths, _ := filepath.Glob("../../nav/testtraces/*" + navtrace.HumanExt)
	if len(paths) == 0 {
		t.Skip("no nav traces")
	}
	path := paths[0]
	tr, err := navtrace.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	// The aircraft before the first command of a human controller, as a
	// report of that transmission has it.
	var before int
	var start time.Time
	for i, rec := range tr.Records {
		if rec.Tick != nil {
			before = i
			if start.IsZero() || rec.Tick.Prespawn {
				start = rec.Tick.Time
			}
		}
		if rec.Command != nil && rec.Command.Human {
			break
		}
	}
	tick := tr.Records[before].Tick
	var replayed stt.Aircraft
	var approachName string
	err = replayTrace(tr, nil, func(n *nav.Nav, i int) {
		if i == before {
			replayed = navAircraft(n, tr.Header)
			if ap := n.Approach.Assigned; ap != nil {
				approachName = ap.FullName
			}
		}
	})
	if err != nil || replayed.Callsign == "" {
		t.Skipf("%s does not replay to its first command: %v", path, err)
	}

	recorded := stt.Aircraft{
		Callsign:         tr.Header.Callsign,
		Altitude:         int(tick.Altitude),
		Heading:          int(tick.Heading),
		Speed:            int(tick.GS),
		Route:            util.MapSlice(replayed.RouteWaypoints, func(wp stt.Waypoint) string { return wp.Fix }),
		AssignedHeading:  replayed.AssignedHeading,
		AssignedApproach: replayed.AssignedApproach,
	}
	said := tr.Header.Recorded.Add(tick.Time.Sub(start) + 3*time.Second)
	makeReport := func(id string, ac stt.Aircraft) *report {
		r := testReport(id, "s", 0, "", "")
		r.Time = said.Format(time.RFC3339Nano)
		r.STTAircraft = map[string]stt.Aircraft{"the aircraft": ac}
		return r
	}
	same := makeReport("d/1", recorded)
	rerouted := recorded
	rerouted.Route = append([]string{"NOFIX"}, recorded.Route...)
	other := makeReport("d/2", rerouted)
	// A report from vice 0.15.5 or earlier names the approach in full.
	byName := recorded
	byName.AssignedApproach = approachName
	named := makeReport("d/3", byName)

	dir := t.TempDir()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(path)), b, 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := fillTraceContexts([]*report{same, other, named}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("%d reports changed, want 2", n)
	}

	got := same.STTAircraft["the aircraft"]
	if got.Position != tick.Position {
		t.Errorf("position %v, want the tick's %v", got.Position, tick.Position)
	}
	if got.HeadingLeg != replayed.HeadingLeg || !slices.Equal(got.RouteWaypoints, replayed.RouteWaypoints) {
		t.Errorf("heading leg %v and route %v, want %v and %v", got.HeadingLeg, got.RouteWaypoints,
			replayed.HeadingLeg, replayed.RouteWaypoints)
	}
	if same.traceContext == "" {
		t.Error("the report does not say that a trace added to its context")
	}
	if ac := other.STTAircraft["the aircraft"]; !ac.Position.IsZero() || other.traceContext != "" {
		t.Errorf("an aircraft with another route got the position %v", ac.Position)
	}
	if ac := named.STTAircraft["the aircraft"]; ac.Position != tick.Position || ac.AssignedApproach != replayed.AssignedApproach {
		t.Errorf("an aircraft whose approach is named %q got the position %v and the approach %q, want %v and %q",
			approachName, ac.Position, ac.AssignedApproach, tick.Position, replayed.AssignedApproach)
	}

	// Without the context, the report is as it was.
	if ac := same.withoutFixContext().STTAircraft["the aircraft"]; !ac.Position.IsZero() || len(ac.RouteWaypoints) > 0 ||
		!slices.Equal(ac.Route, recorded.Route) {
		t.Errorf("without the fix context: %+v", ac)
	}
}
