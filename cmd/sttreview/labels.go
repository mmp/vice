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

// matches reports whether the decoder output for a transcript of the
// transmission is the label's, by the rules of the speech/stt tests (see
// stt.TestFile.Matches).
func (l label) matches(decoded, transcript string, aircraft map[string]stt.Aircraft) bool {
	tf := stt.TestFile{Transcript: transcript, Callsign: l.Callsign, Command: l.Command}
	return tf.Matches(decoded, aircraft)
}
