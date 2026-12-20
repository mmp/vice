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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mmp/vice/platform/audio"
	viceserver "github.com/mmp/vice/server"
	"github.com/mmp/vice/speech/stt"
)

// report is a reported transmission that has audio.
type report struct {
	viceserver.STTReport
	ID        string // Path of the JSON file below the reports directory, without the extension
	AudioPath string // A FLAC or WAV file
	// recorded is the aircraft context with the spoken names from the time
	// of the transmission. STTAircraft has the current ones (see
	// updateSpokenNames).
	recorded map[string]stt.Aircraft
	// traceContext identifies what the nav traces added to the aircraft
	// context (see fillTraceContexts), or is "" if they added nothing.
	traceContext string
	// built is the commit time of the vice that made the report, or zero if
	// the report has no revision or git does not know it.
	built time.Time
}

// audioExts are the extensions of the audio files that reports have.
var audioExts = []string{".flac", ".wav"}

// loadReports returns the transmissions with audio in dir and below it, in the
// order of their paths, except those whose IDs skip has.
func loadReports(dir string, skip map[string]bool) ([]*report, error) {
	var reports []*report
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		base := strings.TrimSuffix(path, ".json")
		rel, err := filepath.Rel(dir, base)
		if err != nil {
			return err
		}
		r := &report{ID: filepath.ToSlash(rel)}
		if skip[r.ID] {
			return nil
		}
		i := slices.IndexFunc(audioExts, func(ext string) bool {
			_, err := os.Stat(base + ext)
			return err == nil
		})
		if i == -1 {
			return nil
		}
		r.AudioPath = base + audioExts[i]

		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &r.STTReport); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		reports = append(reports, r)
		return nil
	})
	return reports, err
}

// convertApproachNames gives each aircraft of the reports' contexts the ID
// of the approach that it expects. vice 0.15.5 and earlier report the full
// name of the approach instead. A context that has the ID keeps it, so the
// reports of every build can pass through here, as can an aircraft that
// fillTraceContexts gave the ID from its trace. sttreview keeps a report
// only after this, so the reports that it saves have IDs.
func convertApproachNames(reports []*report) {
	for _, r := range reports {
		for name, ac := range r.STTAircraft {
			ac.AssignedApproach = approachID(ac.AssignedApproach, ac.CandidateApproaches)
			r.STTAircraft[name] = ac
		}
	}
}

// approachID returns the ID of the approach with the given full name, for
// an aircraft whose context lists the candidates by full name. The plain
// visual approach to a runway is not a candidate. Its full name is "Visual
// Approach Runway" and the runway, and its ID is "_VIS" and the runway. A
// scenario can give one of its own approaches that name, and the decoder
// that looked the name up took the name for that approach, so a candidate
// comes first. Any other name stays as it is: the context does not say
// which approach it is. An ID is no approach's full name, so it stays too.
// Only a trace says which approach an aircraft really expects, so
// fillTraceContexts runs before this.
func approachID(name string, candidates map[string]string) string {
	if id, ok := candidates[name]; ok {
		return id
	}
	if rwy, ok := strings.CutPrefix(name, "Visual Approach Runway "); ok {
		return "_VIS" + rwy
	}
	return name
}

// updateSpokenNames gives the aircraft contexts of the reports the spoken
// names that the pronunciation files give now. A report holds the names of
// its time, but the decoder is judged with the current ones.
func updateSpokenNames(reports []*report) {
	for _, r := range reports {
		r.recorded = r.STTAircraft
		r.STTAircraft = stt.UpdateSpokenNames(r.STTAircraft)
	}
}

// keepReport writes the report, with what the nav traces added to its
// context, and its audio as FLAC below dir.
func keepReport(dir string, r *report) error {
	flac, err := os.ReadFile(r.AudioPath)
	if err != nil {
		return err
	}
	if filepath.Ext(r.AudioPath) == ".wav" {
		flac = audio.EncodeFLAC(wavSamples(flac), audio.InputSampleRate)
	}
	kept := r.STTReport
	kept.STTAircraft = r.recorded
	if _, err := writeReportFile(dir, r.ID, kept); err != nil {
		return err
	}
	return os.WriteFile(keptAudioPath(dir, r.ID), flac, 0o644)
}

// removeKeptReport removes what keepReport wrote for the report.
func removeKeptReport(dir, id string) error {
	return errors.Join(os.Remove(reportFilePath(dir, id)), os.Remove(keptAudioPath(dir, id)))
}

func keptAudioPath(dir, id string) string {
	return filepath.Join(dir, filepath.FromSlash(id)+".flac")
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

// readSamples returns the samples of a report's FLAC or WAV file, which are
// at audio.InputSampleRate.
func readSamples(path string) ([]int16, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if filepath.Ext(path) == ".wav" {
		return wavSamples(b), nil
	}
	samples, rate, err := audio.DecodeFLAC(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if rate != audio.InputSampleRate {
		return nil, fmt.Errorf("%s: the sample rate is %d Hz, not %d", path, rate, audio.InputSampleRate)
	}
	return samples, nil
}

// wavSamples returns the samples of a WAV file from a server from before
// version 116. Later ones save FLAC files.
func wavSamples(b []byte) []int16 {
	const headerSize = 44
	b = b[min(headerSize, len(b)):]
	samples := make([]int16, len(b)/2)
	for i := range samples {
		samples[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return samples
}

// modelName returns the name of the model in a model file, as reports and
// the transcript cache give it.
func modelName(path string) string {
	return strings.TrimSuffix(filepath.Base(path), ".bin")
}
