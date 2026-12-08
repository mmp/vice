// cmd/sttreview/score.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"

	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

// viceModel names the transcript that vice made, with the user's own
// model, in the scores.
const viceModel = "vice"

// modelScore counts how one model did on the labeled transmissions.
type modelScore struct {
	n, correct                   int
	withCallsign, rightCallsign  int
	canRetry, retried, usedRetry int
	ms                           []int64
}

// printScores prints, for vice's transcripts and each model's, how often
// the transcript decodes to the transmission's label: for all of the labeled
// transmissions, and for those that came as random samples, which estimate
// the accuracy that users meet.
func printScores(labeled []*report, labels map[string]label, models []string, cache *transcriptCache) {
	sampled := util.FilterSlice(labeled, func(r *report) bool { return labels[r.ID].Sample })
	fmt.Printf("All %d labeled transmissions\n\n", len(labeled))
	printScoreTable(labeled, labels, models, cache)
	fmt.Printf("\nThe %d labeled transmissions that came as random samples\n\n", len(sampled))
	printScoreTable(sampled, labels, models, cache)
	fmt.Print(`
vice:      the transcript that vice made with the user's own model
correct:   transmissions in which the model's transcript decodes to the label
callsign:  transmissions whose label has a callsign, in which the decode has that callsign
retried:   transmissions that a Parakeet model transcribed again because the first result was inconclusive
used:      transmissions in which the second transcript stands
p50, p90:  transcription times on this computer; a model is not run on a transmission that vice
           transcribed with it, so its times cover the others
`)
}

func printScoreTable(labeled []*report, labels map[string]label, models []string, cache *transcriptCache) {
	d := newDecoder(nil)
	scores := make(map[string]*modelScore)
	names := append([]string{viceModel}, models...)
	for _, m := range names {
		scores[m] = &modelScore{}
	}

	count := func(m, decoded, transcript string, l label, aircraft map[string]stt.Aircraft) {
		s := scores[m]
		s.n++
		if l.matches(decoded, transcript, aircraft) {
			s.correct++
		}
		if l.Callsign != "" {
			s.withCallsign++
			if callsign(decoded) == callsign(l.Callsign) {
				s.rightCallsign++
			}
		}
	}

	for _, r := range labeled {
		l := labels[r.ID]
		aircraft := r.BuildAircraftMap()
		viceDecode := d.decode(r, aircraft, viceModel, r.Transcript, r.RetryTranscript).Decoded
		count(viceModel, viceDecode, r.Transcript, l, aircraft)
		for _, m := range models {
			if m == modelName(r.Model) {
				count(m, viceDecode, r.Transcript, l, aircraft)
				continue
			}
			t, ok := cache.lookup(r.ID, m)
			if !ok {
				continue
			}
			s := scores[m]
			// The retry counts come from the transcriber, which says
			// whether the second transcript was used.
			var rd stt.RetryDecode
			if t.Retry != nil {
				rd, _ = d.transcriber.DecodeWithRetry(aircraft, t.Text, "", func() (string, error) { return *t.Retry, nil })
			} else {
				rd.Attempt = d.decode(r, aircraft, m, t.Text, nil)
			}
			ms := t.Ms
			if t.Retry != nil {
				s.canRetry++
			}
			if rd.Retried {
				s.retried++
				ms += t.RetryMs
			}
			if rd.UsedRetry {
				s.usedRetry++
			}
			s.ms = append(s.ms, ms)
			count(m, rd.Decoded, rd.Transcript, l, aircraft)
		}
	}

	fmt.Printf("%-40s %6s %8s %9s %8s %8s %7s %7s\n", "model", "n", "correct", "callsign", "retried", "used",
		"p50 ms", "p90 ms")
	for _, m := range names {
		s := scores[m]
		slices.Sort(s.ms)
		fmt.Printf("%-40s %6d %8s %9s %8s %8s %7s %7s\n", m, s.n, percent(s.correct, s.n),
			percent(s.rightCallsign, s.withCallsign), percent(s.retried, s.canRetry), percent(s.usedRetry, s.canRetry),
			percentile(s.ms, 0.5), percentile(s.ms, 0.9))
	}
}

// writeMisses writes a transcript test to dir for each labeled transmission
// whose shipped model's transcript the current decoder does not decode to
// the label, and prints them. dir must be empty or missing, so that it
// holds only the misses of this run.
func writeMisses(labeled []*report, labels map[string]label, cache *transcriptCache, dir string) error {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s: the directory for the misses is not empty", dir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	type miss struct {
		test    stt.TestFile
		decoded string
	}
	misses := make([]*miss, len(labeled))
	untranscribed := make([]bool, len(labeled))
	inParallel(len(labeled), nil, func(d decoder, i int) {
		r := labeled[i]
		l := labels[r.ID]
		tf, ok := labelTest(r, l, cache)
		if !ok {
			untranscribed[i] = true
			return
		}
		aircraft := r.BuildAircraftMap()
		a := d.decode(r, aircraft, modelName(shippedModel), tf.Transcript, tf.RetryTranscript)
		if !l.matches(a.Decoded, a.Transcript, aircraft) {
			misses[i] = &miss{test: tf, decoded: a.Decoded}
		}
	})

	n, noted := 0, 0
	for _, m := range misses {
		if m == nil {
			continue
		}
		path, err := writeTest(dir, m.test)
		if err != nil {
			return err
		}
		n++
		fmt.Printf("%s\n  report:     %s\n", path, m.test.Report)
		if m.test.Reason != "" {
			noted++
			fmt.Printf("  note:       %s\n", m.test.Reason)
		}
		fmt.Printf("  transcript: %s\n", m.test.Transcript)
		if m.test.RetryTranscript != nil {
			fmt.Printf("  retry:      %s\n", *m.test.RetryTranscript)
		}
		fmt.Printf("  label:      %q\n  decoded:    %q\n\n", m.test.Expected(), m.decoded)
	}
	fmt.Printf("%d of %d labeled transmissions do not decode to their label, %d of them with a note\n",
		n, len(labeled), noted)
	if u := len(util.FilterSlice(untranscribed, func(b bool) bool { return b })); u > 0 {
		fmt.Printf("%d labeled transmissions have no transcript from %s; run without -no-transcribe\n",
			u, modelName(shippedModel))
	}
	return nil
}

func percent(n, total int) string {
	if total == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(total))
}

// percentile returns the value at fraction p of the sorted values.
func percentile(sorted []int64, p float64) string {
	if len(sorted) == 0 {
		return "-"
	}
	return strconv.FormatInt(sorted[int(p*float64(len(sorted)-1))], 10)
}
