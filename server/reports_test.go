// server/reports_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package server

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/speech/stt"
)

// testWAV returns a WAV file of n silent 16 kHz mono 16-bit samples.
func testWAV(n int) []byte {
	le := binary.LittleEndian
	w := le.AppendUint32([]byte("RIFF"), uint32(36+2*n))
	w = append(w, "WAVEfmt "...)
	w = le.AppendUint32(w, 16)
	w = le.AppendUint16(w, 1)
	w = le.AppendUint16(w, 1)
	w = le.AppendUint32(w, 16000)
	w = le.AppendUint32(w, 32000)
	w = le.AppendUint16(w, 2)
	w = le.AppendUint16(w, 16)
	w = append(w, "data"...)
	w = le.AppendUint32(w, uint32(2*n))
	return append(w, make([]byte, 2*n)...)
}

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
		PTTRelease:          750 * time.Millisecond,
		AircraftContext:     map[string]stt.Aircraft{"American 123": {Callsign: "AAL123"}},
		WAV:                 testWAV(16000),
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
		r.PTTReleaseMs != 750 {
		t.Errorf("saved report %+v does not match the report", r)
	}

	wav, err := os.ReadFile(strings.TrimSuffix(paths[0], ".json") + ".wav")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wav, args.WAV) {
		t.Errorf("saved %d bytes of audio, not the %d that were reported", len(wav), len(args.WAV))
	}

	// Audio that is not a WAV file, or that is over 60 seconds, is not saved.
	s.Save(&STTLogArgs{WAV: bytes.Repeat([]byte("x"), 100)})
	s.Save(&STTLogArgs{WAV: testWAV(61 * 16000)})
	if n := len(saved()); n != 1 {
		t.Errorf("saved %d reports after two with bad audio, expected 1", n)
	}

}

// A store passes the WAV and JSON files of each report it saves to finished.
func TestSTTReportStoreFinished(t *testing.T) {
	var finished []string
	s, err := newSTTReportStore(t.TempDir(), func(path string) { finished = append(finished, path) },
		log.New(false, "warn", t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	s.Save(&STTLogArgs{Callsign: "AAL123", Commands: "D50", WAV: testWAV(16000)})
	if len(finished) != 2 || !strings.HasSuffix(finished[0], ".wav") || !strings.HasSuffix(finished[1], ".json") ||
		strings.TrimSuffix(finished[0], ".wav") != strings.TrimSuffix(finished[1], ".json") {
		t.Fatalf("finished %v; want the report's WAV and JSON files", finished)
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
