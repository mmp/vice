// cmd/sttreview/labels.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

// label is a reviewer's answer for a reported transmission: the decoder
// output that the transmission's audio calls for, whatever the transcript.
// Each label is a file named after its report ID, below the labels
// directory, so that the labels apply to any speech recognition model.
type label struct {
	Report   string `json:"report"`
	Callsign string `json:"callsign"` // empty, with Command, for silence
	Command  string `json:"command"`
	Note     string `json:"note,omitempty"`
	// Sample is set if the transmission came to the reviewer as a random
	// one that nothing flagged (see sampleEvery).
	Sample bool `json:"sample,omitempty"`
}

// investigation marks a reported transmission for investigation: something is
// wrong that speech recognition and the decoder do not explain, such as an
// approach that is missing from the aircraft context. Each flag is a file
// named after its report ID, below the flagged directory.
type investigation struct {
	Report string `json:"report"`
	Note   string `json:"note"`
}

// readReportFiles returns the JSON files below dir, each decoded as a T, by
// the report ID that report gives for it. A missing directory has none.
func readReportFiles[T any](dir string, report func(T) string) (map[string]T, error) {
	files := make(map[string]T)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if os.IsNotExist(err) && path == dir {
			return fs.SkipDir
		}
		if err != nil || d.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var v T
		if err := json.Unmarshal(b, &v); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		files[report(v)] = v
		return nil
	})
	return files, err
}

// reportFilePath returns the path of the file for the report below dir.
func reportFilePath(dir, report string) string {
	return filepath.Join(dir, filepath.FromSlash(report)+".json")
}

// writeReportFile writes v as the JSON file for the report below dir and
// returns its path.
func writeReportFile(dir, report string, v any) (string, error) {
	path := reportFilePath(dir, report)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, append(b, '\n'), 0o644)
}

// countLabelShapes returns, for each command shape (see commandShape), the
// number of labels that have a command of that shape.
func countLabelShapes(labels map[string]label, reports []*report) map[string]int {
	counts := make(map[string]int)
	for _, r := range reports {
		l, ok := labels[r.ID]
		if !ok {
			continue
		}
		shapes := decodeShapes(l.Callsign+" "+l.Command, r.BuildAircraftMap())
		slices.Sort(shapes)
		for _, s := range slices.Compact(shapes) {
			counts[s]++
		}
	}
	return counts
}

// countLabelRules returns, for each phraseology rule, the number of labels
// that the decoder gets right with a decode of the shipped model's
// transcript that uses the rule.
func countLabelRules(labels map[string]label, reports []*report, cache *transcriptCache,
	decodes *decodeCache) map[string]int {
	labeled := util.FilterSlice(reports, func(r *report) bool {
		_, ok := labels[r.ID]
		return ok
	})
	rules := make([][]string, len(labeled))
	inParallel(len(labeled), decodes, func(d decoder, i int) {
		r := labeled[i]
		if _, ok := cache.lookup(r.ID, modelName(shippedModel)); !ok && modelName(r.Model) != modelName(shippedModel) {
			return
		}
		it := decodeItem(d, r, false, cache, nil)
		if labels[r.ID].matches(it.shipped.Decoded, it.shipped.Transcript, it.aircraft) {
			rules[i] = it.shipped.Rules
		}
	})
	counts := make(map[string]int)
	for _, rs := range rules {
		for _, rule := range rs {
			counts[rule]++
		}
	}
	return counts
}

// labelTest returns a transcript test made of the shipped model's
// transcripts of a labeled transmission and its label, with the label's
// note as its reason. It leaves out vice's decoder log, which is of
// another transcript. It reports false if the shipped model has not
// transcribed the transmission.
func labelTest(r *report, l label, cache *transcriptCache) (stt.TestFile, bool) {
	tf := r.TestFile
	tf.Logs = nil
	if name := modelName(shippedModel); modelName(r.Model) != name {
		t, ok := cache.lookup(r.ID, name)
		if !ok {
			return stt.TestFile{}, false
		}
		tf.Transcript, tf.RetryTranscript, tf.Model = t.Text, t.Retry, name
	}
	tf.Callsign, tf.Command, tf.Reason, tf.Report = l.Callsign, l.Command, l.Note, r.ID
	return tf, true
}

// matches reports whether the decoder output for a transcript of the
// transmission is the label's, by the rules of the speech/stt tests (see
// stt.TestFile.Matches).
func (l label) matches(decoded, transcript string, aircraft map[string]stt.Aircraft) bool {
	tf := stt.TestFile{Transcript: transcript, Callsign: l.Callsign, Command: l.Command}
	return tf.Matches(decoded, aircraft)
}
