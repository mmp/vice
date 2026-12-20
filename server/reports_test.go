// server/reports_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package server

import (
	"bytes"
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/speech/stt"
)

// testFLAC returns a FLAC file of n silent samples.
func testFLAC(n int) []byte { return audio.EncodeFLAC(make([]int16, n), audio.InputSampleRate) }

func TestSTTReportStore(t *testing.T) {
	dir := t.TempDir()
	lg := log.New(false, "warn", t.TempDir())

	s, err := newSTTReportStore(dir, nil, lg)
	if err != nil {
		t.Fatal(err)
	}

	retry := "american one twenty three descend and maintain five thousand"
	args := &STTLogArgs{
		SessionID:           "session",
		ReporterID:          "reporter",
		Revision:            "0ee10edbd",
		Callsign:            "AAL123",
		Commands:            "D50",
		Transcript:          "american one twenty three descend and maintain",
		RetryTranscript:     &retry,
		Model:               "ggml-rasr-parakeet-v1-q8_0.bin",
		ControllerRadioName: "New York Approach",
		Facility:            "N90",
		ScenarioName:        "JFK 4s",
		PTTRelease:          750 * time.Millisecond,
		AircraftContext:     map[string]stt.Aircraft{"American 123": {Callsign: "AAL123"}},
		FLAC:                testFLAC(16000),
	}
	s.Save(args)

	saved := func() []string {
		paths, err := filepath.Glob(filepath.Join(dir, "*", "*.json"))
		if err != nil {
			t.Fatal(err)
		}
		return paths
	}
	paths := saved()
	if len(paths) != 1 {
		t.Fatalf("saved %d reports, expected 1", len(paths))
	}

	// The tools that read STT command log entries read reports, too.
	tf, err := stt.LoadTestFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if tf.Msg != "STT command" || tf.Transcript != args.Transcript || tf.RetryTranscript == nil ||
		*tf.RetryTranscript != retry || tf.Callsign != "AAL123" ||
		tf.Command != "D50" || tf.STTAircraft["American 123"].Callsign != "AAL123" {
		t.Errorf("saved STT command fields %+v do not match the report", tf)
	}

	b, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var r STTReport
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	if r.SessionID != "session" || r.ReporterID != "reporter" || r.Revision != "0ee10edbd" || r.ControllerRadioName != "New York Approach" ||
		r.Facility != "N90" || r.ScenarioName != "JFK 4s" || r.PTTReleaseMs != 750 {
		t.Errorf("saved report %+v does not match the report", r)
	}

	flac, err := os.ReadFile(strings.TrimSuffix(paths[0], ".json") + ".flac")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(flac, args.FLAC) {
		t.Errorf("saved %d bytes of audio, not the %d that were reported", len(flac), len(args.FLAC))
	}

	// A report is not saved if its audio is not a FLAC file, is empty or over
	// 60 seconds, however few bytes it takes, or has another sample rate.
	for _, flac := range [][]byte{bytes.Repeat([]byte("x"), 100), testFLAC(0), testFLAC(60*16000 + 1),
		audio.EncodeFLAC(make([]int16, 16000), audio.SampleRate),
		append(testFLAC(16000), make([]byte, maxSTTReportBytes)...)} {
		s.Save(&STTLogArgs{FLAC: flac})
		if n := len(saved()); n != 1 {
			t.Errorf("saved a report with %d bytes of bad audio", len(flac))
		}
	}

	// The longest audio that the store takes fits, even if it is noise.
	noise := make([]int16, 60*16000)
	for i := range noise {
		noise[i] = int16(rand.Uint32())
	}
	s.Save(&STTLogArgs{FLAC: audio.EncodeFLAC(noise, audio.InputSampleRate)})
	if n := len(saved()); n != 2 {
		t.Errorf("did not save 60 seconds of noise")
	}
}

// A store passes the FLAC and JSON files of each report it saves to finished.
func TestSTTReportStoreFinished(t *testing.T) {
	var finished []string
	s, err := newSTTReportStore(t.TempDir(), func(path string) { finished = append(finished, path) },
		log.New(false, "warn", t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	s.Save(&STTLogArgs{Callsign: "AAL123", Commands: "D50", FLAC: testFLAC(16000)})
	if len(finished) != 2 || !strings.HasSuffix(finished[0], ".flac") || !strings.HasSuffix(finished[1], ".json") ||
		strings.TrimSuffix(finished[0], ".flac") != strings.TrimSuffix(finished[1], ".json") {
		t.Fatalf("finished %v; want the report's FLAC and JSON files", finished)
	}
}

// Reports that arrive together each get a file.
func TestSaveCrashReport(t *testing.T) {
	dir := t.TempDir()
	want := []string{"Crashed: one", "Crashed: two"}
	for _, r := range want {
		if err := saveCrashReport(dir, r); err != nil {
			t.Fatal(err)
		}
	}

	paths, err := filepath.Glob(filepath.Join(dir, "client-crash-*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(b))
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("saved %q, want %q", got, want)
	}
}
