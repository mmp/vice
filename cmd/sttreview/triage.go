// cmd/sttreview/triage.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mmp/vice/speech/stt"
)

// How much each signal adds to a transmission's score. Each of the first
// four outweighs all of the signals after it together, so that the list
// orders the transmissions by their strongest signal first.
const (
	scoreRareRule     = 64 // a decode uses a phraseology rule that few labels use
	scoreRepeat       = 32 // repeated soon after with a different decode
	scoreModelsAgree  = 16 // the models agree on a different command
	scoreModelsDiffer = 8  // the models do not agree on a command
	scoreChanged      = 4  // the current decoder differs from vice's decode at the time
	scoreCheck        = 1  // per failed transcript check, up to maxCheckScore
	maxCheckScore     = 2
	scoreRareShape    = 1 // a decode has a command of a shape that few labels have
)

// A phraseology rule or a command's shape (see commandShape) is rare if
// fewer than rareLabels labels have it. A transmission with one is worth a
// label even if it was decoded right, so that the labels cover what
// controllers say rarely. A label counts for a rule only if the decoder
// gets it right, since only then does its test guard the rule.
const rareLabels = 3

// A repeat is the next transmission in the same session if it goes to the
// same callsign within repeatWindow and says again what the first was
// about (see restates).
const repeatWindow = 15 * time.Second

// item is a reported transmission and what the triage made of it.
type item struct {
	report   *report
	aircraft map[string]stt.Aircraft
	time     time.Time
	current  string // the current decoder's output for the transcript that vice used

	// shipped is the shipped model's transcript and the current decoder's
	// output for it, which every signal but the models' disagreement
	// judges and the reviewer's answer starts with. If the cache has no
	// such transcript, as with -no-transcribe, it is vice's.
	shipped stt.Attempt

	// fixContext says that the decoder has the position and route of the
	// aircraft that shipped addresses, so that the fix prior applies (see
	// speech/stt/fixprior.go). unlocated is then the decoder's output for
	// the same transcript without them.
	fixContext bool
	unlocated  string

	models       []modelDecode
	consensus    string // the output that most of the transcripts decode to, vice's among them
	hasConsensus bool
	repeat       *item // a later transmission that repeats this one

	signals []string
	score   int
	sample  bool // a random transmission that nothing flagged

}

// modelDecode is a model's transcript of a transmission and its decode.
type modelDecode struct {
	Model      string `json:"model"`
	Transcript string `json:"transcript"`
	Decoded    string `json:"decoded"`
}

// sampleEvery says how often the list to review has a random transmission
// that nothing flags: every sampleEvery-th one. Their labels are an
// unbiased sample of the transmissions, which -score needs to measure the
// pipeline as users meet it, and their review finds what the triage misses.
const sampleEvery = 5

// decodeAll decodes the transcript of each transmission with the current
// decoder, and the models' cached transcripts of each one that is not
// reviewed.
func decodeAll(reports []*report, reviewed map[string]bool, cache *transcriptCache, models []string,
	decodes *decodeCache) []*item {
	items := make([]*item, len(reports))
	inParallel(len(reports), decodes, func(d decoder, i int) {
		items[i] = decodeItem(d, reports[i], !reviewed[reports[i].ID], cache, models)
	})
	return items
}

// inParallel calls f for each index below n from as many goroutines as
// there are CPUs, each with its own decoder that uses the cache.
func inParallel(n int, decodes *decodeCache, f func(d decoder, i int)) {
	work := make(chan int)
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() {
			d := newDecoder(decodes)
			for i := range work {
				f(d, i)
			}
		})
	}
	for i := range n {
		work <- i
	}
	close(work)
	wg.Wait()
}

// rank returns the decoded transmissions that are not reviewed in the order
// to review them: those from the most recent build first (see
// report.built), and within each build, those that some signal flags,
// highest score first, with a random one of the others in every
// sampleEvery-th place. labelShapes and labelRules give the number of
// labels that have each command shape and phraseology rule.
func rank(items []*item, reviewed map[string]bool, labelShapes, labelRules map[string]int) []*item {
	findRepeats(items)

	builds := make(map[time.Time][]*item)
	for _, it := range items {
		if !reviewed[it.report.ID] {
			builds[it.report.built] = append(builds[it.report.built], it)
		}
	}
	var list []*item
	for _, built := range slices.Backward(slices.SortedFunc(maps.Keys(builds), time.Time.Compare)) {
		list = append(list, rankBuild(builds[built], labelShapes, labelRules)...)
	}
	return list
}

// rankBuild returns the transmissions from one build in the order to
// review them (see rank).
func rankBuild(items []*item, labelShapes, labelRules map[string]int) []*item {
	var flagged, others []*item
	for _, it := range items {
		it.score, it.signals = it.signalsAndScore(labelShapes, labelRules)
		if it.score > 0 {
			flagged = append(flagged, it)
		} else {
			it.sample = true
			others = append(others, it)
		}
	}
	flagged = takeTurns(flagged, func(a, b *item) int {
		return cmp.Or(cmp.Compare(b.score, a.score), a.time.Compare(b.time), strings.Compare(a.report.ID, b.report.ID))
	})
	// A hash of the report ID gives an order that is random but the same
	// from run to run.
	others = takeTurns(others, func(a, b *item) int {
		return cmp.Compare(hashID(a.report.ID), hashID(b.report.ID))
	})

	return interleave(flagged, others)
}

// fixPriorDecides reports whether the decode differs without the
// position and route of the aircraft that it addresses.
func (it *item) fixPriorDecides() bool {
	return it.fixContext && !stt.CommandsEquivalent(it.unlocated, it.shipped.Decoded, it.aircraft)
}

// asksForFix reports whether a decode asks the controller to say a fix
// again.
func asksForFix(decoded string) bool {
	return slices.Contains(strings.Fields(decoded), "SAYAGAIN/FIX")
}

// takeTurns orders the transmissions so that the speakers take turns, for
// variety in the voices: each speaker's first transmission by cmp, then
// each one's second, and so on (see report.speaker).
func takeTurns(items []*item, cmp func(a, b *item) int) []*item {
	bySpeaker := make(map[string][]*item)
	for _, it := range items {
		bySpeaker[it.report.speaker()] = append(bySpeaker[it.report.speaker()], it)
	}
	var speakers [][]*item
	for _, its := range bySpeaker {
		slices.SortFunc(its, cmp)
		speakers = append(speakers, its)
	}
	// Every round goes through the speakers in the order of their first
	// transmissions.
	slices.SortFunc(speakers, func(a, b []*item) int { return cmp(a[0], b[0]) })

	var list []*item
	for round := 0; len(list) < len(items); round++ {
		for _, its := range speakers {
			if round < len(its) {
				list = append(list, its[round])
			}
		}
	}
	return list
}

// interleave returns the flagged transmissions with one of the others in
// every sampleEvery-th place, and the rest of the others at the end.
func interleave(flagged, others []*item) []*item {
	var list []*item
	for len(flagged) > 0 || len(others) > 0 {
		if len(others) > 0 && (len(flagged) == 0 || (len(list)+1)%sampleEvery == 0) {
			list, others = append(list, others[0]), others[1:]
		} else {
			list, flagged = append(list, flagged[0]), flagged[1:]
		}
	}
	return list
}

func hashID(id string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(id))
	return h.Sum64()
}

// decodeItem decodes vice's and the shipped model's transcripts of a
// report and, if withModels, the other models' transcripts of it.
func decodeItem(d decoder, r *report, withModels bool,
	cache *transcriptCache, models []string) *item {
	it := &item{report: r, aircraft: r.BuildAircraftMap()}
	it.time, _ = time.Parse(time.RFC3339Nano, r.Time)
	it.shipped = d.decode(r, it.aircraft, viceModel, r.Transcript, r.RetryTranscript)
	it.current = it.shipped.Decoded
	if withModels {
		it.decodeModels(d, cache, models)
		it.decodeWithoutFixContext(d, cache)
	} else {
		it.decodeShipped(d, cache)
	}
	return it
}

// decodeWithoutFixContext decodes the transcript of it.shipped again
// without what the fix prior uses in the aircraft context, if the context
// has it for the aircraft that it.shipped addresses. A difference between
// the two outputs is the fix prior's doing.
func (it *item) decodeWithoutFixContext(d decoder, cache *transcriptCache) {
	ac, ok := contextAircraft(callsign(it.shipped.Decoded), it.aircraft)
	if it.fixContext = ok && !ac.Position.IsZero(); !it.fixContext {
		return
	}
	r := it.report
	source, text, retry := viceModel, r.Transcript, r.RetryTranscript
	if name := modelName(shippedModel); modelName(r.Model) != name {
		if t, ok := cache.lookup(r.ID, name); ok {
			source, text, retry = name, t.Text, t.Retry
		}
	}
	plain := r.withoutFixContext()
	it.unlocated = d.decode(plain, plain.BuildAircraftMap(), source+" without fix context", text, retry).Decoded
}

// decodeShipped decodes the shipped model's transcript of the transmission
// if the cache has it, and reports whether it does. vice's own transcript
// is the shipped model's when vice made it with that model.
func (it *item) decodeShipped(d decoder, cache *transcriptCache) bool {
	name := modelName(shippedModel)
	if modelName(it.report.Model) == name {
		return true
	}
	t, ok := cache.lookup(it.report.ID, name)
	if ok {
		it.shipped = d.decode(it.report, it.aircraft, name, t.Text, t.Retry)
	}
	return ok
}

// decodeModels decodes the models' transcripts of the transmission: the
// cached ones, and vice's own for the model that made it.
func (it *item) decodeModels(d decoder, cache *transcriptCache, models []string) {
	r := it.report
	it.models = nil
	for _, m := range models {
		switch {
		case m == modelName(r.Model):
			// See transcribeMissing.
			it.models = append(it.models, modelDecode{Model: m, Transcript: r.Transcript, Decoded: it.current})
		case m == modelName(shippedModel):
			if it.decodeShipped(d, cache) {
				it.models = append(it.models, modelDecode{Model: m, Transcript: it.shipped.Transcript,
					Decoded: it.shipped.Decoded})
			}
		default:
			if t, ok := cache.lookup(r.ID, m); ok {
				a := d.decode(r, it.aircraft, m, t.Text, t.Retry)
				it.models = append(it.models, modelDecode{Model: m, Transcript: a.Transcript, Decoded: a.Decoded})
			}
		}
	}
	it.consensus, it.hasConsensus = consensus(it.voices(), it.aircraft)
}

// voices returns the models' decodes and, if no model is the one that
// vice used, the decode of vice's transcript too. An older model's
// transcript can show where the shipped model went wrong.
func (it *item) voices() []modelDecode {
	vice := modelName(it.report.Model)
	if vice == "" || slices.ContainsFunc(it.models, func(m modelDecode) bool { return m.Model == vice }) {
		return it.models
	}
	return append(slices.Clone(it.models), modelDecode{Model: vice, Transcript: it.report.Transcript, Decoded: it.current})
}

// settled reports whether more than half of n models decode the
// transmission as the current decoder decodes the shipped model's
// transcript, counting only the given models that have a transcript of it.
func (it *item) settled(models []string, n int) bool {
	agree := len(slices.DeleteFunc(slices.Clone(it.models), func(m modelDecode) bool {
		return !slices.Contains(models, m.Model) || !stt.CommandsEquivalent(m.Decoded, it.shipped.Decoded, it.aircraft)
	}))
	return 2*agree > n
}

// consensus returns the output that more than half of the decodes give, if
// there are at least two.
func consensus(models []modelDecode, aircraft map[string]stt.Aircraft) (string, bool) {
	if len(models) < 2 {
		return "", false
	}
	for _, m := range models {
		n := len(slices.DeleteFunc(slices.Clone(models), func(o modelDecode) bool {
			return !stt.CommandsEquivalent(m.Decoded, o.Decoded, aircraft)
		}))
		if 2*n > len(models) {
			return m.Decoded, true
		}
	}
	return "", false
}

// findRepeats sets the repeat of each transmission that the controller
// said again to the same callsign right after and that decoded differently
// the second time. The second attempt is usually what the first one meant.
func findRepeats(items []*item) {
	sorted := slices.Clone(items)
	slices.SortFunc(sorted, func(a, b *item) int {
		return cmp.Or(strings.Compare(a.report.SessionID, b.report.SessionID), a.time.Compare(b.time))
	})
	for i := 0; i+1 < len(sorted); i++ {
		a, b := sorted[i], sorted[i+1]
		if a.report.SessionID == "" || a.report.SessionID != b.report.SessionID || b.time.Sub(a.time) > repeatWindow {
			continue
		}
		first, second := a.shipped.Decoded, b.shipped.Decoded
		if callsign(first) != "" && callsign(first) == callsign(second) &&
			!stt.CommandsEquivalent(first, second, a.aircraft) && restates(first, second) {
			a.repeat = b
		}
	}
}

// restates reports whether the second of two decodes for the same aircraft
// says again what the first was about: the first is inconclusive, or both
// have commands of a category (see commandCategory) and those commands
// differ. Otherwise the second is most often the next instruction.
func restates(first, second string) bool {
	if stt.Inconclusive(first) {
		return true
	}
	a, b := commandsByCategory(first), commandsByCategory(second)
	for category, cmds := range a {
		if other, ok := b[category]; ok && !slices.Equal(cmds, other) {
			return true
		}
	}
	return false
}

// commandsByCategory returns the commands of a decoder output that have a
// category, by category.
func commandsByCategory(decoded string) map[string][]string {
	m := make(map[string][]string)
	for _, c := range outputCommands(decoded) {
		if category := commandCategory(c); category != "" {
			m[category] = append(m[category], c)
		}
	}
	return m
}

// outputCommands returns the commands of all the messages of a decoder
// output.
func outputCommands(decoded string) []string {
	var cmds []string
	for _, m := range stt.SplitMessages(decoded) {
		_, commands, _ := strings.Cut(m, " ")
		cmds = append(cmds, strings.Fields(commands)...)
	}
	return cmds
}

func callsign(decoded string) string {
	cs, _, _ := strings.Cut(decoded, " ")
	return strings.TrimSuffix(cs, "/T")
}

// signalsAndScore returns the transmission's score and the descriptions of
// the signals that make it up.
func (it *item) signalsAndScore(labelShapes, labelRules map[string]int) (int, []string) {
	score := 0
	var signals []string
	if rule, n, ok := rarest(it.shipped.Rules, labelRules); ok && n < rareLabels {
		score += scoreRareRule
		signals = append(signals, fmt.Sprintf("rare phrase: %d labels use %q", n, rule))
	}
	if r := it.repeat; r != nil {
		score += scoreRepeat
		signals = append(signals, fmt.Sprintf("repeated %.0f s later as %q, which decodes to %s",
			r.time.Sub(it.time).Seconds(), r.shipped.Transcript, show(r.shipped.Decoded)))
	}
	switch {
	case it.hasConsensus && !stt.CommandsEquivalent(it.consensus, it.shipped.Decoded, it.aircraft):
		score += scoreModelsAgree
		signals = append(signals, "the other transcripts decode to "+show(it.consensus))
	case !it.hasConsensus && len(it.voices()) >= 2:
		score += scoreModelsDiffer
		signals = append(signals, "the transcripts do not agree")
	}
	// Only a change in the decode of the shipped model's transcript is the
	// decoder's.
	if modelName(it.report.Model) == modelName(shippedModel) && !it.report.Matches(it.current, it.aircraft) {
		score += scoreChanged
		signals = append(signals, "vice decoded it as "+show(it.report.Expected())+" at the time")
	}
	if shape, n, ok := rarest(decodeShapes(it.shipped.Decoded, it.aircraft), labelShapes); ok && n < rareLabels {
		score += scoreRareShape
		signals = append(signals, fmt.Sprintf("rare command: %d labels have %s", n, shape))
	}
	// What the fix prior did is worth knowing, but it is no sign of a
	// wrong decode.
	switch {
	case it.fixPriorDecides():
		signals = append(signals, "fix prior: without the aircraft's position and route, the decode is "+show(it.unlocated))
	case it.fixContext && asksForFix(it.shipped.Decoded):
		signals = append(signals, "fix prior: the decoder has the aircraft's position and route, and no fix is likely enough")
	}
	checks := 0
	for _, f := range consistencyFlags(it.shipped.Transcript, it.shipped.Decoded) {
		checks += scoreCheck
		signals = append(signals, "check: "+f)
	}
	return score + min(checks, maxCheckScore), signals
}

// rarest returns the name that the fewest labels have, by counts, and
// their number. It returns false if there are no names.
func rarest(names []string, counts map[string]int) (string, int, bool) {
	if len(names) == 0 {
		return "", 0, false
	}
	r := slices.MinFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[a], counts[b]), strings.Compare(a, b))
	})
	return r, counts[r], true
}

// repeatView is a transmission's repeat as the page shows it.
type repeatView struct {
	Transcript string  `json:"transcript"`
	Decoded    string  `json:"decoded"`
	Seconds    float64 `json:"seconds"` // after the first
	ID         string  `json:"id"`
}

func (it *item) repeatView() *repeatView {
	if it.repeat == nil {
		return nil
	}
	return &repeatView{
		Transcript: it.repeat.shipped.Transcript,
		Decoded:    it.repeat.shipped.Decoded,
		Seconds:    it.repeat.time.Sub(it.time).Seconds(),
		ID:         it.repeat.report.ID,
	}
}

// show returns a decoder output for a message, with silence named.
func show(decoded string) string {
	if decoded == "" {
		return "silence"
	}
	return decoded
}
