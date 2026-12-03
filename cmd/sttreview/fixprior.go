// cmd/sttreview/fixprior.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"encoding/json"
	"fmt"
	"go/format"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// The fix prior of speech/stt says how likely each fix of an aircraft is to
// be the one that an instruction names (see speech/stt/fixprior.go). This
// file fits its weights. The data are the nav traces of the mirror: each
// records the commands that a human controller gave one aircraft, by
// keyboard or by voice, and the aircraft's Nav before them.

// fixUses gives the use of the fix in each Nav command that names one, and
// the index of the fix among the command's arguments.
var fixUses = map[string]struct {
	use stt.FixUse
	arg int
}{
	"DirectFix": {stt.FixDirect, 0}, "DirectFixWhenAble": {stt.FixDirect, 0},
	"CrossFixAt": {stt.FixCross, 0}, "CrossDistanceFromFixAt": {stt.FixCross, 0},
	"DepartFixHeading": {stt.FixDepart, 0}, "DepartFixDirect": {stt.FixDepart, 0},
	"AtFixCleared": {stt.FixAt, 0}, "AtFixIntercept": {stt.FixAt, 0},
	"AfterFixAltitude": {stt.FixAt, 0}, "AfterFixSpeed": {stt.FixAt, 0},
}

// fixChoice is one fix that a controller named: the aircraft as it was
// before the transmission, the use of the fix, and the fixes that the
// other instructions of the transmission named.
type fixChoice struct {
	facility string
	aircraft stt.Aircraft
	use      stt.FixUse
	fix      string
	others   []string
}

// fitFixPrior fits the fix prior to the human-controlled nav traces below
// the directories and writes its weights as the Go file at out. It prints
// how well a fit predicts the choices of the facilities that it did not
// see.
func fitFixPrior(dirs []string, out string) error {
	var choices []fixChoice
	traces := 0
	seen := make(map[string]bool)
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, navtrace.HumanExt) || seen[filepath.Base(path)] {
				return err
			}
			seen[filepath.Base(path)] = true
			cs, err := traceFixChoices(path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", path, err)
				return nil
			}
			traces++
			choices = append(choices, cs...)
			return nil
		})
		if err != nil {
			return err
		}
	}
	// With no fixes to tell apart, there is nothing to learn from.
	choices = util.FilterSlice(choices, func(c fixChoice) bool { return len(c.aircraft.PriorFixes()) > 0 })
	fmt.Printf("%d traces, %d fixes named\n", traces, len(choices))

	const folds = 5
	fold := func(c fixChoice) int {
		h := fnv.New32a()
		h.Write([]byte(c.facility))
		return int(h.Sum32() % folds)
	}
	type tally struct {
		n          int
		logp, even float32
		first      int
	}
	tallies := make(map[stt.FixUse]*tally)
	for k := range folds {
		w := fitWeights(util.FilterSlice(choices, func(c fixChoice) bool { return fold(c) != k }))
		for _, c := range choices {
			if fold(c) != k {
				continue
			}
			t := tallies[c.use]
			if t == nil {
				t = &tally{}
				tallies[c.use] = t
			}
			p, best := c.probability(w)
			t.n++
			t.logp += math.Log(p)
			t.even -= math.Log(float32(len(c.aircraft.PriorFixes()) + 1))
			if best {
				t.first++
			}
		}
	}
	fmt.Println("on facilities held out of the fit:")
	for _, use := range []stt.FixUse{stt.FixDirect, stt.FixCross, stt.FixDepart, stt.FixAt, stt.FixUntil} {
		if t := tallies[use]; t != nil {
			fmt.Printf("  %-7s %5d named, the likeliest fix is the one named in %4.1f%%, perplexity %.2f (%.2f if all fixes were equally likely)\n",
				use, t.n, 100*float32(t.first)/float32(t.n), math.FastExp(-t.logp/float32(t.n)), math.FastExp(-t.even/float32(t.n)))
		}
	}

	return writeFixPriorWeights(out, fitWeights(choices))
}

// features returns the features of each of the aircraft's fixes as the one
// that the instruction names, then those of a fix that is none of them,
// and the index of the one that the instruction did name.
func (c fixChoice) features() (features [][]string, named int) {
	fixes := append(c.aircraft.PriorFixes(), "")
	for _, fix := range fixes {
		features = append(features, stt.FixPriorFeatures(&c.aircraft, c.use, fix, slices.Contains(c.others, fix)))
	}
	if i := slices.Index(fixes, c.fix); i >= 0 {
		return features, i
	}
	return features, len(fixes) - 1
}

// probability returns the probability that the weights give the fix that
// was named, and whether no other fix has a higher one.
func (c fixChoice) probability(w map[string]float32) (p float32, best bool) {
	features, named := c.features()
	var sum float32
	scores := make([]float32, len(features))
	for i, fs := range features {
		for _, f := range fs {
			scores[i] += w[f]
		}
		sum += math.FastExp(scores[i])
	}
	return math.FastExp(scores[named]) / sum, scores[named] >= slices.Max(scores)
}

// fitWeights fits the weights of a conditional logit to the choices by
// gradient ascent on their likelihood, with a penalty on the squares of
// the weights that keeps a weight with little data near zero.
func fitWeights(choices []fixChoice) map[string]float32 {
	const (
		steps   = 300
		rate    = 0.5
		penalty = 1.0
	)
	type example struct {
		features [][]string
		named    int
	}
	examples := make([]example, len(choices))
	for i, c := range choices {
		examples[i].features, examples[i].named = c.features()
	}
	w := make(map[string]float32)
	n := float32(len(examples))
	for range steps {
		gradient := make(map[string]float32)
		for _, ex := range examples {
			var sum float32
			scores := make([]float32, len(ex.features))
			for i, fs := range ex.features {
				for _, f := range fs {
					scores[i] += w[f]
				}
				scores[i] = math.FastExp(scores[i])
				sum += scores[i]
			}
			for i, fs := range ex.features {
				for _, f := range fs {
					gradient[f] -= scores[i] / sum
				}
			}
			for _, f := range ex.features[ex.named] {
				gradient[f]++
			}
		}
		for f, g := range gradient {
			w[f] += rate * (g - penalty*w[f]) / n
		}
	}
	return w
}

// writeFixPriorWeights writes the weights as the Go source file at path.
func writeFixPriorWeights(path string, w map[string]float32) error {
	var b strings.Builder
	b.WriteString(`// speech/stt/fixprior_weights.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// Code generated by "go run ./cmd/sttreview -fixprior"; DO NOT EDIT.

package stt

// fixPriorWeights are the weights of the fix prior's features (see
// FixPriorFeatures), fitted to the fixes that controllers named in the nav
// traces.
var fixPriorWeights = map[string]float32{
`)
	features := make([]string, 0, len(w))
	for f := range w {
		features = append(features, f)
	}
	slices.Sort(features)
	for _, f := range features {
		if v := math.Round(100*w[f]) / 100; v != 0 {
			fmt.Fprintf(&b, "\t%q: %.2f,\n", f, v)
		}
	}
	b.WriteString("}\n")
	src, err := format.Source([]byte(b.String()))
	if err != nil {
		return err
	}
	return os.WriteFile(path, src, 0o644)
}

// maxReplayDrift is how far, in nautical miles, the replayed aircraft may
// be from where the trace recorded it for its state to count. A trace from
// an older build can fly differently with the current code.
const maxReplayDrift = 1

// traceFixChoices replays a trace and returns the fixes that its human
// controllers named. A trace from an older build can make the current Nav
// panic, which is an error for that trace.
func traceFixChoices(path string) (choices []fixChoice, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("replay panicked: %v", p)
		}
	}()
	tr, err := navtrace.Load(path)
	if err != nil {
		return nil, err
	}
	var n nav.Nav
	if err := json.Unmarshal(tr.Header.Nav, &n); err != nil {
		return nil, err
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
	// The instructions of one transmission reach the Nav with the same
	// time. The aircraft as it was before the first of them is what the
	// controller saw.
	var transmission time.Time
	var aircraft stt.Aircraft
	start := 0 // index in choices of the transmission's first fix
	for _, rec := range tr.Records {
		switch {
		case rec.Command != nil:
			c := rec.Command
			if c.Human && last != nil && math.NMDistance2LL(n.FlightState.Position, last.Position) <= maxReplayDrift {
				if !c.Time.Equal(transmission) {
					transmission, aircraft, start = c.Time, navAircraft(&n, tr.Header), len(choices)
				}
				if use, fix, ok := commandFix(c); ok {
					for i := start; i < len(choices); i++ {
						choices[i].others = append(choices[i].others, fix)
					}
					others := make([]string, 0, len(choices)-start)
					for _, o := range choices[start:] {
						others = append(others, o.fix)
					}
					choices = append(choices, fixChoice{facility: tr.Header.Facility, aircraft: aircraft, use: use, fix: fix, others: others})
				}
			}
			giveCommand(&n, c)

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
		}
	}
	return choices, nil
}

// commandFix returns the use and the fix of a recorded command that names
// a fix.
func commandFix(c *navtrace.Command) (stt.FixUse, string, bool) {
	if c.Name == "AssignSpeedUntil" && len(c.Args) > 1 {
		var until *speech.SpeedUntil
		if json.Unmarshal(c.Args[1], &until) == nil && until != nil && until.Fix != "" {
			return stt.FixUntil, until.Fix, true
		}
		return "", "", false
	}
	u, ok := fixUses[c.Name]
	if !ok || u.arg >= len(c.Args) {
		return "", "", false
	}
	var fix string
	if json.Unmarshal(c.Args[u.arg], &fix) != nil || fix == "" {
		return "", "", false
	}
	return u.use, fix, true
}

// navAircraft returns what the decoder's context holds about the aircraft
// that the fix prior uses, as sim.Track and stt.BuildAircraftContext make
// it from the Nav.
func navAircraft(n *nav.Nav, h navtrace.Header) stt.Aircraft {
	ac := stt.Aircraft{Callsign: h.Callsign, State: h.Flight, Position: n.FlightState.Position, HeadingLeg: n.OnHeadingLeg()}
	if h.Flight == "arrival" && n.Approach.Cleared {
		ac.State = "cleared approach"
	}
	if n.Heading.Assigned != nil {
		ac.AssignedHeading = int(*n.Heading.Assigned)
	}
	for _, wp := range n.AssignedWaypoints() {
		if av.IsNamedFix(wp.Fix) {
			ac.RouteWaypoints = append(ac.RouteWaypoints, stt.Waypoint{Fix: wp.Fix, Location: wp.Location})
		}
	}
	if ap := n.Approach.Assigned; ap != nil {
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

func (a recordedAnswers) Runway(airport av.ICAOAirportCode, runway string) (av.Runway, bool) {
	return recorded[av.Runway](a, "runway", string(airport)+"/"+runway)
}

func (a recordedAnswers) OppositeRunway(airport av.ICAOAirportCode, runway string) (av.Runway, bool) {
	return recorded[av.Runway](a, "opposite_runway", string(airport)+"/"+runway)
}
