// cmd/sttreview/triage.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mmp/vice/speech/stt"
)

// How much each signal adds to a transmission's score.
const (
	scoreRepeat       = 4 // repeated soon after with a different decode
	scoreModelsAgree  = 4 // the models agree on a different command
	scoreModelsDiffer = 2 // the models do not agree on a command
	scoreChanged      = 2 // the current decoder differs from vice's decode at the time
	scoreCheck        = 1 // per failed transcript check, up to maxCheckScore
	maxCheckScore     = 2
)

// A repeat is a transmission from the same session to the same callsign
// within repeatWindow whose words overlap the first's by at least
// repeatOverlap.
const (
	repeatWindow  = 30 * time.Second
	repeatOverlap = 0.5
)

// item is a reported transmission and what the triage made of it.
type item struct {
	report   *report
	aircraft map[string]stt.Aircraft
	time     time.Time
	current  string // the current decoder's output for the transcript that vice used
	models   []modelDecode

	consensus    string // the output that most of the models' transcripts decode to
	hasConsensus bool
	repeat       *item // a later transmission that repeats this one

	signals  []string
	score    int
	proposal *proposal
	sample   bool // a random transmission that nothing flagged

}

// modelDecode is a model's transcript of a transmission and its decode.
type modelDecode struct {
	Model      string `json:"model"`
	Transcript string `json:"transcript"`
	Decoded    string `json:"decoded"`
}

// proposal is a proposed answer for a transmission, as the proposals file
// gives it by report ID.
type proposal struct {
	Answer   string `json:"answer"` // "CALLSIGN COMMANDS", or "" for silence
	Reason   string `json:"reason"`
	Category string `json:"category"` // "standard", "minor deviation", or "nonstandard"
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
// to review them: those that some signal flags or a proposal names, highest
// score first, with a random one of the others in every sampleEvery-th
// place.
func rank(items []*item, reviewed map[string]bool, proposals map[string]proposal) []*item {
	findRepeats(items)

	var flagged, others []*item
	for _, it := range items {
		if reviewed[it.report.ID] {
			continue
		}
		if p, ok := proposals[it.report.ID]; ok {
			it.proposal = &p
		}
		it.score, it.signals = it.signalsAndScore()
		if it.score > 0 || it.proposal != nil {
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

// takeTurns orders the transmissions so that the speakers take turns, for
// variety in the voices: each speaker's first transmission by cmp, then
// each one's second, and so on. A report does not identify the speaker, so
// the computer that vice ran on, which the processor string names, stands
// in for the speaker.
func takeTurns(items []*item, cmp func(a, b *item) int) []*item {
	bySpeaker := make(map[string][]*item)
	for _, it := range items {
		bySpeaker[it.report.Processor] = append(bySpeaker[it.report.Processor], it)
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

// decodeItem decodes a report's transcript and, if withModels, the models'
// transcripts of it.
func decodeItem(d decoder, r *report, withModels bool,
	cache *transcriptCache, models []string) *item {
	it := &item{report: r, aircraft: r.BuildAircraftMap()}
	it.time, _ = time.Parse(time.RFC3339Nano, r.Time)
	it.current = d.decode(r, it.aircraft, viceModel, r.Transcript, r.RetryTranscript).Decoded
	if withModels {
		it.decodeModels(d, cache, models)
	}
	return it
}

// decodeModels decodes the models' transcripts of the transmission: the
// cached ones, and vice's own for the model that made it.
func (it *item) decodeModels(d decoder, cache *transcriptCache, models []string) {
	r := it.report
	it.models = nil
	for _, m := range models {
		if m == modelName(r.WhisperModel) {
			// See transcribeMissing.
			it.models = append(it.models, modelDecode{Model: m, Transcript: r.Transcript, Decoded: it.current})
			continue
		}
		t, ok := cache.lookup(r.ID, m)
		if !ok {
			continue
		}
		a := d.decode(r, it.aircraft, m, t.Text, t.Retry)
		it.models = append(it.models, modelDecode{Model: m, Transcript: a.Transcript, Decoded: a.Decoded})
	}
	it.consensus, it.hasConsensus = consensus(it.models, it.aircraft)
}

// settled reports whether more than half of n models decode the
// transmission as the current decoder decodes vice's transcript, counting
// only the given models that have a transcript of it.
func (it *item) settled(models []string, n int) bool {
	agree := len(slices.DeleteFunc(slices.Clone(it.models), func(m modelDecode) bool {
		return !slices.Contains(models, m.Model) || !stt.CommandsEquivalent(m.Decoded, it.current, it.aircraft)
	}))
	return 2*agree > n
}

// consensus returns the output that more than half of the models' decodes
// give, if there are at least two.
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
// said again to the same callsign and that decoded differently the second
// time. The second attempt is usually what the first one meant.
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
		if callsign(a.current) == "" || callsign(a.current) != callsign(b.current) ||
			stt.CommandsEquivalent(a.current, b.current, a.aircraft) {
			continue
		}
		if wordOverlap(a.report.Transcript, b.report.Transcript) >= repeatOverlap {
			a.repeat = b
		}
	}
}

func callsign(decoded string) string {
	cs, _, _ := strings.Cut(decoded, " ")
	return strings.TrimSuffix(cs, "/T")
}

// wordOverlap returns the share of the words of the shorter transcript that
// the other one has.
func wordOverlap(a, b string) float64 {
	wa, wb := strings.Fields(strings.ToLower(a)), strings.Fields(strings.ToLower(b))
	if len(wa) == 0 || len(wb) == 0 {
		return 0
	}
	if len(wa) > len(wb) {
		wa, wb = wb, wa
	}
	n := 0
	for _, w := range wa {
		if slices.Contains(wb, w) {
			n++
		}
	}
	return float64(n) / float64(len(wa))
}

// signalsAndScore returns the transmission's score and the descriptions of
// the signals that make it up.
func (it *item) signalsAndScore() (int, []string) {
	score := 0
	var signals []string
	if r := it.repeat; r != nil {
		score += scoreRepeat
		signals = append(signals, fmt.Sprintf("repeated %.0f s later as %q, which decodes to %s",
			r.time.Sub(it.time).Seconds(), r.report.Transcript, show(r.current)))
	}
	switch {
	case it.hasConsensus && !stt.CommandsEquivalent(it.consensus, it.current, it.aircraft):
		score += scoreModelsAgree
		signals = append(signals, "the models' transcripts decode to "+show(it.consensus))
	case !it.hasConsensus && len(it.models) >= 2:
		score += scoreModelsDiffer
		signals = append(signals, "the models' transcripts do not agree")
	}
	if !it.report.Matches(it.current, it.aircraft) {
		score += scoreChanged
		signals = append(signals, "vice decoded it as "+show(it.report.Expected())+" at the time")
	}
	checks := 0
	for _, f := range consistencyFlags(it.report.Transcript, it.current) {
		checks += scoreCheck
		signals = append(signals, "check: "+f)
	}
	return score + min(checks, maxCheckScore), signals
}

// suggestion returns the answer to offer the reviewer: the proposal's, else
// the one that the models or a repeat point to, else the current decode.
func (it *item) suggestion() string {
	switch {
	case it.proposal != nil:
		return it.proposal.Answer
	case it.hasConsensus:
		return it.consensus
	case it.repeat != nil:
		return it.repeat.current
	default:
		return it.current
	}
}

// repeatView is a transmission's repeat as the page and the export show it.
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
		Transcript: it.repeat.report.Transcript,
		Decoded:    it.repeat.current,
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
