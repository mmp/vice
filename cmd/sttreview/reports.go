// cmd/sttreview/reports.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	viceserver "github.com/mmp/vice/server"
)

// report is a reported transmission that has audio.
type report struct {
	viceserver.STTReport
	ID      string // Path of the JSON file below the reports directory, without the extension
	WAVPath string
	// traceContext identifies what the nav traces added to the aircraft
	// context (see fillTraceContexts), or is "" if they added nothing.
	traceContext string
	// built is the commit time of the vice that made the report, or zero if
	// the report has no revision or git does not know it.
	built time.Time
}

// loadReports returns the transmissions with audio in dir and below it, in the
// order of their paths.
func loadReports(dir string) ([]*report, error) {
	var reports []*report
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		wavPath := strings.TrimSuffix(path, ".json") + ".wav"
		if _, err := os.Stat(wavPath); errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}

		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		r := &report{WAVPath: wavPath}
		if err := json.Unmarshal(b, &r.STTReport); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		r.ID = filepath.ToSlash(strings.TrimSuffix(rel, ".json"))
		reports = append(reports, r)
		return nil
	})
	if err == nil && len(reports) == 0 {
		err = fmt.Errorf("%s: no transmissions with audio", dir)
	}
	return reports, err
}

// fillBuildTimes sets the build time of each report from the commit time
// of its revision in the git repository in the current directory. It
// returns the revisions that git does not know. Builds from before vice
// 0.15.4 report no revision.
func fillBuildTimes(reports []*report) []string {
	built := make(map[string]time.Time)
	var unknown []string
	for _, r := range reports {
		rev := strings.TrimSuffix(r.Revision, "+modified")
		if rev == "" {
			continue
		}
		t, ok := built[rev]
		if !ok {
			out, err := exec.Command("git", "show", "-s", "--format=%ct", rev+"^{commit}").Output()
			if sec, perr := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil && perr == nil {
				t = time.Unix(sec, 0)
			} else {
				unknown = append(unknown, rev)
			}
			built[rev] = t
		}
		r.built = t
	}
	return unknown
}

// builtTime returns the build time of the report for the page: RFC 3339,
// or "" if it is unknown.
func (r *report) builtTime() string {
	if r.built.IsZero() {
		return ""
	}
	return r.built.Format(time.RFC3339)
}

// reporter returns the ID that groups the report with the others from the
// same reporter: its reporter ID or, in a report from before vice sent one,
// its session ID. It returns "" if the report has neither.
func (r *report) reporter() string {
	return cmp.Or(r.ReporterID, r.SessionID)
}

// speaker returns the ID that groups the report with the others from the
// same speaker: its reporter ID or, in a report from before vice sent one,
// the processor string, which names the computer that vice ran on.
func (r *report) speaker() string {
	return cmp.Or(r.ReporterID, r.Processor)
}

// readSamples returns the samples of a 16 kHz mono 16-bit WAV file that
// vice wrote.
func readSamples(path string) ([]int16, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	const headerSize = 44
	if len(b) < headerSize {
		return nil, fmt.Errorf("%s: too short for a WAV file", path)
	}
	b = b[headerSize:]
	samples := make([]int16, len(b)/2)
	for i := range samples {
		samples[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return samples, nil
}

// modelName returns the name of the model in a model file, as reports and
// the transcript cache give it.
func modelName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".bin")
}
