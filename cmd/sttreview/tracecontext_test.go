// cmd/sttreview/tracecontext_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mmp/vice/math"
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
	err = replayTrace(tr, nil, func(n *nav.Nav, i int) {
		if i == before {
			replayed = navAircraft(n, tr.Header)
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

	dir := t.TempDir()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.Base(path)), b, 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := fillTraceContexts([]*report{same, other}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d reports changed, want 1", n)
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

	// Without the context, the report is as it was.
	if ac := same.withoutFixContext().STTAircraft["the aircraft"]; !ac.Position.IsZero() || len(ac.RouteWaypoints) > 0 ||
		!slices.Equal(ac.Route, recorded.Route) {
		t.Errorf("without the fix context: %+v", ac)
	}
}

// The signals say what the fix prior did, and they do not change the order
// of the list.
func TestFixPriorSignals(t *testing.T) {
	at := math.Point2LL{-80, 35}
	north := func(nm float32) math.Point2LL { return math.Point2LL{at[0], at[1] + nm/60} }
	// A departure on the heading leg of its SID, with FITON first on its
	// route, and the same aircraft with FITON last and far away.
	near := stt.Aircraft{Callsign: "AAL123", State: "departure", Altitude: 3000, HeadingLeg: true, Position: at,
		Fixes: map[string]string{"Fiton": "FITON", "Mrpit": "MRPIT", "Hookz": "HOOKZ", "Carwn": "CARWN"},
		RouteWaypoints: []stt.Waypoint{{Fix: "FITON", Location: north(12)}, {Fix: "MRPIT", Location: north(40)},
			{Fix: "HOOKZ", Location: north(90)}, {Fix: "CARWN", Location: north(200)}}}
	far := near
	far.HeadingLeg = false
	far.RouteWaypoints = []stt.Waypoint{{Fix: "CARWN", Location: north(12)}, {Fix: "MRPIT", Location: north(40)},
		{Fix: "HOOKZ", Location: north(90)}, {Fix: "FITON", Location: north(200)}}

	makeReport := func(id string, seconds int, transcript string, ac stt.Aircraft) *report {
		r := testReport(id, id, seconds, transcript, "")
		r.STTAircraft = map[string]stt.Aircraft{"American 123": ac}
		out, err := stt.NewTranscriber(nil).DecodeTranscript(r.BuildAircraftMap(), transcript, "")
		if err != nil {
			t.Fatal(err)
		}
		r.Callsign, r.Command, _ = strings.Cut(out, " ")
		return r
	}
	unlocated := near
	unlocated.Position, unlocated.HeadingLeg, unlocated.RouteWaypoints = math.Point2LL{}, false, nil
	reports := []*report{
		makeReport("d/absent", 0, "american one twenty three climb and maintain five thousand", unlocated),
		makeReport("d/applies", 100, "american one twenty three climb and maintain five thousand", near),
		makeReport("d/declines", 200, "american one twenty three cleared direct flight", far),
		makeReport("d/decides", 300, "american one twenty three cleared direct flight", near),
	}
	decoded := decodeAll(reports, nil, nil, nil, nil)
	labelRules := make(map[string]int)
	for _, it := range decoded {
		for _, rule := range it.shipped.Rules {
			labelRules[rule] = rareLabels
		}
	}
	items := rank(decoded, nil, map[string]int{"C#": rareLabels, "D<fix>": rareLabels, "SAYAGAIN/FIX": rareLabels}, labelRules)

	byID := make(map[string]*item)
	for _, it := range items {
		t.Logf("%s: %q, without the fix context %q, score %d, %q", it.report.ID, it.shipped.Decoded, it.unlocated, it.score, it.signals)
		byID[it.report.ID] = it
		if it.sample != (it.score == 0) {
			t.Errorf("%s: sample %v with score %d", it.report.ID, it.sample, it.score)
		}
	}
	priorSignal := func(id string) string {
		i := slices.IndexFunc(byID[id].signals, func(s string) bool { return strings.HasPrefix(s, "fix prior: ") })
		if i < 0 {
			return ""
		}
		return byID[id].signals[i]
	}
	if it := byID["d/decides"]; it.shipped.Decoded != "AAL123 DFITON" || it.unlocated != "AAL123 SAYAGAIN/FIX" ||
		!strings.Contains(priorSignal("d/decides"), "AAL123 SAYAGAIN/FIX") {
		t.Errorf("the fix prior's decode is %q, and %q without the fix context; signals %q", it.shipped.Decoded, it.unlocated, it.signals)
	}
	if !strings.Contains(priorSignal("d/declines"), "no fix is likely enough") {
		t.Errorf("signals of a decode that still asks for the fix: %q", byID["d/declines"].signals)
	}
	for _, id := range []string{"d/applies", "d/absent"} {
		if s := priorSignal(id); s != "" {
			t.Errorf("%s has the signal %q", id, s)
		}
	}
}
