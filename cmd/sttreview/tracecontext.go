// cmd/sttreview/tracecontext.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// The decoder's fix prior uses where an aircraft is, where the fixes of its
// route and approach are, and whether it flies a heading leg of a procedure
// (see speech/stt/fixprior.go). vice records them in the aircraft context
// of a report, but the reports from before the fix prior lack them. This
// file takes them from the nav traces of the mirror instead. A trace
// records an aircraft's Nav and every update of it, so a replay gives the
// aircraft as it was at the moment of a transmission.
//
// The moment is the tick of the trace that records the altitude, heading
// and ground speed of the report's context: vice made the context from the
// aircraft state that the tick records. The replayed aircraft must also
// have the route, assigned heading and assigned approach of the context.
// Otherwise the trace is of another flight with the callsign, or the
// replay is on the other side of an instruction, and the context stays as
// it is.

// maxClockGap is how far a report's time may be from the time of the tick
// that gives its moment. A trace records the wall clock only when it
// begins, so the time of a tick counts the simulation's seconds from
// there, and a simulation that was paused or ran fast shifts it.
const maxClockGap = time.Hour

// maxReplayDrift is how far, in nautical miles, the replayed aircraft may
// be from where the trace recorded it for its state to count. A trace from
// an older build can fly differently with the current code.
const maxReplayDrift = 1

// flightState is what a report's context and a trace's tick both record of
// an aircraft, as vice rounds it for the context: the altitude in feet, the
// magnetic heading, and the ground speed in knots.
type flightState struct {
	altitude, heading, speed int
}

// contextAircraftRef names an aircraft in the context of a report.
type contextAircraftRef struct {
	report *report
	name   string // the aircraft's key in the report's context
	time   time.Time
}

// tracedAircraft is an aircraft of a report's context as a trace gives it
// at the moment of the transmission.
type tracedAircraft struct {
	ref      contextAircraftRef
	aircraft stt.Aircraft
	gap      time.Duration // between the report's time and the tick's
	path     string
}

// fillTraceContexts gives the aircraft in the reports' contexts what the
// nav traces below dir record of them at the moment of each transmission:
// the position, the route and approach waypoints, the heading leg, and the
// ID of the approach that the aircraft expects, which a report from vice
// 0.15.5 or earlier names in full. An aircraft with a position from vice
// keeps its context. It returns the number of reports that it changed.
func fillTraceContexts(reports []*report, dir string) (int, error) {
	wanted := make(map[string][]contextAircraftRef)
	for _, r := range reports {
		t, err := time.Parse(time.RFC3339Nano, r.Time)
		if err != nil {
			continue
		}
		for name, ac := range r.STTAircraft {
			if ac.Position.IsZero() {
				wanted[ac.Callsign] = append(wanted[ac.Callsign], contextAircraftRef{report: r, name: name, time: t})
			}
		}
	}

	var paths []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, navtrace.Ext) {
			paths = append(paths, path)
		}
		return err
	})
	if err != nil {
		return 0, err
	}

	var mu sync.Mutex
	var traced []tracedAircraft
	work := make(chan string)
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() {
			for path := range work {
				// A trace that the current code cannot replay to the end
				// still gives the moments before that.
				ts, _ := traceAircraft(path, wanted)
				mu.Lock()
				traced = append(traced, ts...)
				mu.Unlock()
			}
		})
	}
	for _, path := range paths {
		work <- path
	}
	close(work)
	wg.Wait()

	// If two traces give an aircraft, the one nearer in time is its flight.
	slices.SortFunc(traced, func(a, b tracedAircraft) int {
		return cmp.Or(cmp.Compare(a.gap, b.gap), strings.Compare(a.path, b.path))
	})
	filled := make(map[*report]map[string]stt.Aircraft)
	for _, t := range traced {
		r, name := t.ref.report, t.ref.name
		if _, ok := filled[r][name]; ok {
			continue
		}
		if filled[r] == nil {
			filled[r] = make(map[string]stt.Aircraft)
		}
		filled[r][name] = t.aircraft

		ac := r.STTAircraft[name]
		ac.Position, ac.HeadingLeg = t.aircraft.Position, t.aircraft.HeadingLeg
		ac.RouteWaypoints, ac.ApproachWaypoints = t.aircraft.RouteWaypoints, t.aircraft.ApproachWaypoints
		ac.AssignedApproach = t.aircraft.AssignedApproach
		r.STTAircraft[name] = ac
	}
	for r, aircraft := range filled {
		b, err := json.Marshal(aircraft)
		if err != nil {
			return 0, err
		}
		sum := sha256.Sum256(b)
		r.traceContext = hex.EncodeToString(sum[:8])
	}
	return len(filled), nil
}

// traceAircraft returns what the trace at path gives for the aircraft in
// wanted, which holds them by callsign.
func traceAircraft(path string, wanted map[string][]contextAircraftRef) ([]tracedAircraft, error) {
	tr, err := navtrace.Load(path)
	if err != nil {
		return nil, err
	}
	refs := wanted[tr.Header.Callsign]
	if len(refs) == 0 {
		return nil, nil
	}

	// The ticks by the flight state that they record. The aircraft of a
	// new simulation fly for some minutes before it starts, in no time by
	// the wall clock, so the clock runs from the last tick of that.
	ticks := make(map[flightState][]int)
	var start time.Time
	for i, rec := range tr.Records {
		if t := rec.Tick; t != nil {
			if start.IsZero() || t.Prespawn {
				start = t.Time
			}
			fs := flightState{altitude: int(t.Altitude), heading: int(t.Heading), speed: int(t.GS)}
			ticks[fs] = append(ticks[fs], i)
		}
	}

	// The tick of each aircraft's moment: of those that record its flight
	// state, the nearest in time to the report.
	moments := make(map[int][]tracedAircraft)
	for _, ref := range refs {
		ac := ref.report.STTAircraft[ref.name]
		tick, gap := -1, maxClockGap
		for _, i := range ticks[flightState{altitude: ac.Altitude, heading: ac.Heading, speed: ac.Speed}] {
			at := tr.Header.Recorded.Add(max(0, tr.Records[i].Tick.Time.Sub(start)))
			if g := ref.time.Sub(at).Abs(); g < gap {
				tick, gap = i, g
			}
		}
		if tick >= 0 {
			moments[tick] = append(moments[tick], tracedAircraft{ref: ref, gap: gap, path: path})
		}
	}
	if len(moments) == 0 {
		return nil, nil
	}

	var traced []tracedAircraft
	err = replayTrace(tr, nil, func(n *nav.Nav, i int) {
		if len(moments[i]) == 0 {
			return
		}
		replayed := navAircraft(n, tr.Header)
		replayed.Position = tr.Records[i].Tick.Position
		var approachName string
		if ap := n.Approach.Assigned; ap != nil {
			approachName = ap.FullName
		}
		for _, m := range moments[i] {
			if sameNavigation(m.ref.report.STTAircraft[m.ref.name], replayed, approachName) {
				m.aircraft = replayed
				traced = append(traced, m)
			}
		}
	})
	return traced, err
}

// sameNavigation reports whether a replayed aircraft navigates as the
// aircraft of a report's context does: with the same route ahead, assigned
// heading, and assigned approach. A report from vice 0.15.5 or earlier
// gives the approach by its full name, which approachName is for the
// replayed aircraft, and a later one gives its ID.
func sameNavigation(recorded, replayed stt.Aircraft, approachName string) bool {
	route := util.MapSlice(replayed.RouteWaypoints, func(wp stt.Waypoint) string { return wp.Fix })
	return slices.Equal(recorded.Route, route) && recorded.AssignedHeading == replayed.AssignedHeading &&
		(recorded.AssignedApproach == replayed.AssignedApproach || recorded.AssignedApproach == approachName)
}

// withoutFixContext returns the report with an aircraft context that lacks
// what the fix prior uses, as in a report from before the prior.
func (r *report) withoutFixContext() *report {
	plain := *r
	plain.traceContext = ""
	plain.STTAircraft = make(map[string]stt.Aircraft, len(r.STTAircraft))
	for name, ac := range r.STTAircraft {
		ac.Position, ac.HeadingLeg, ac.RouteWaypoints, ac.ApproachWaypoints = math.Point2LL{}, false, nil, nil
		plain.STTAircraft[name] = ac
	}
	return &plain
}

// replayTrace replays a trace with the current code on a Nav made from the
// trace's header. It calls beforeCommand with the Nav as it is before each
// command, and afterTick with the Nav after the tick of each record i that
// is one. Either may be nil. Neither is called while the replayed aircraft
// is farther than maxReplayDrift from where the trace recorded it. A trace
// from an older build can make the current Nav panic, which ends the
// replay with an error.
func replayTrace(tr *navtrace.Trace, beforeCommand func(n *nav.Nav, c *navtrace.Command),
	afterTick func(n *nav.Nav, i int)) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("replay panicked: %v", p)
		}
	}()
	var n nav.Nav
	if err := json.Unmarshal(tr.Header.Nav, &n); err != nil {
		return err
	}
	answers := make(recordedAnswers)
	for _, rec := range tr.Records {
		if l := rec.Lookup; l != nil {
			answers[l.Kind+" "+l.Key] = l.Result
		}
	}
	n.SetLookups(answers)

	var metar *wx.METAR
	var last *navtrace.Tick
	faithful := func() bool {
		return last != nil && math.NMDistance2LL(n.FlightState.Position, last.Position) <= maxReplayDrift
	}
	for i, rec := range tr.Records {
		switch {
		case rec.Command != nil:
			if beforeCommand != nil && faithful() {
				beforeCommand(&n, rec.Command)
			}
			giveCommand(&n, rec.Command)

		case rec.Tick != nil:
			tick := rec.Tick
			last = tick
			if tick.METAR != nil {
				metar = &wx.METAR{WindDir: tick.METAR.Direction, WindSpeed: tick.METAR.Speed, WindGust: tick.METAR.Gust}
			}
			rules := av.FlightRulesIFR
			if tick.VFR {
				rules = av.FlightRulesVFR
			}
			n.Prespawn = tick.Prespawn
			wxs := wx.MakeSample(tick.Wind, tick.Temperature, tick.Dewpoint, tick.Pressure)
			n.UpdateWithWeather(tr.Header.Callsign, wxs, metar, rules, nav.NewTime(tick.Time), tick.UnderBravo)
			if afterTick != nil && faithful() {
				afterTick(&n, i)
			}
		}
	}
	return nil
}

// navAircraft returns what the decoder's context holds about the aircraft
// that the fix prior uses, as sim.OnFrequencyAircraft and
// stt.BuildAircraftContext make it from the Nav.
func navAircraft(n *nav.Nav, h navtrace.Header) stt.Aircraft {
	ac := stt.Aircraft{Callsign: h.Callsign, State: stt.StateForPhase(n.Phase(), n.Approach.Cleared),
		Position: n.FlightState.Position, HeadingLeg: n.OnHeadingLeg()}
	if n.Heading.Assigned != nil {
		ac.AssignedHeading = int(*n.Heading.Assigned)
	}
	for _, wp := range n.AssignedWaypoints() {
		if av.IsNamedFix(wp.Fix) {
			ac.RouteWaypoints = append(ac.RouteWaypoints, stt.Waypoint{Fix: wp.Fix, Location: wp.Location})
		}
	}
	if ap := n.Approach.Assigned; ap != nil {
		ac.AssignedApproach = n.Approach.AssignedId
		ac.ApproachWaypoints = stt.ApproachWaypoints(ap)
	}
	return ac
}

// giveCommand gives the Nav a recorded command by calling the method that
// it names. It skips a command that the Nav no longer has in that form.
func giveCommand(n *nav.Nav, c *navtrace.Command) {
	m := reflect.ValueOf(n).MethodByName(c.Name)
	if !m.IsValid() || m.Type().NumIn() != len(c.Args) {
		return
	}
	args := make([]reflect.Value, len(c.Args))
	for i, raw := range c.Args {
		v := reflect.New(m.Type().In(i))
		if json.Unmarshal(raw, v.Interface()) != nil {
			return
		}
		args[i] = v.Elem()
	}
	m.Call(args)
}

// recordedAnswers answers the Nav's questions about the world from a
// trace's recorded lookups, by kind and key. A question that the trace did
// not record has no answer.
type recordedAnswers map[string]json.RawMessage

func recorded[T any](a recordedAnswers, kind, key string) (T, bool) {
	var r nav.LookupResult[T]
	if raw, ok := a[kind+" "+key]; ok {
		_ = json.Unmarshal(raw, &r)
	}
	return r.Value, r.OK
}

func (a recordedAnswers) Waypoint(fix string) (math.Point2LL, bool) {
	return recorded[math.Point2LL](a, "waypoint", fix)
}

func (a recordedAnswers) Airport(code string) (math.Point2LL, float32, bool) {
	ap, ok := recorded[nav.AirportLookup](a, "airport", code)
	return ap.Location, ap.Elevation, ok
}

func (a recordedAnswers) Declination(fix string) (float32, bool) {
	return recorded[float32](a, "declination", fix)
}

func (a recordedAnswers) Airways(name string) ([]av.Airway, bool) {
	return recorded[[]av.Airway](a, "airways", name)
}

func (a recordedAnswers) Holds(fix string) ([]av.Hold, bool) {
	return recorded[[]av.Hold](a, "holds", fix)
}

func (a recordedAnswers) Runway(airport av.ICAOAirportCode, runway av.RunwayID) (av.Runway, bool) {
	return recorded[av.Runway](a, "runway", string(airport)+"/"+string(runway))
}

func (a recordedAnswers) OppositeRunway(airport av.ICAOAirportCode, runway av.RunwayID) (av.Runway, bool) {
	return recorded[av.Runway](a, "opposite_runway", string(airport)+"/"+string(runway))
}
