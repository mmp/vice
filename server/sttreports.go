// server/sttreports.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/speech/stt"
)

// STTReportDir is the directory below the log directory in which a server
// saves the voice transmissions that clients report.
const STTReportDir = "stt"

// maxSTTReportWAVBytes is the size of a 60 second WAV file at 16 kHz with
// 16-bit samples. The store does not save longer transmissions.
const maxSTTReportWAVBytes = 44 + 60*16000*2

// STTReport is the JSON file that the server saves for each reported voice
// transmission. It has the fields of an STT command log entry, so the tools
// that read those entries also read reports.
type STTReport struct {
	stt.TestFile
	Revision            string `json:"revision"` // of the vice that transcribed and decoded the transmission
	ReporterID          string `json:"reporter_id,omitempty"`
	ControllerRadioName string `json:"controller_radio_name"`
	// PTTReleaseMs is STTLogArgs.PTTRelease. The audio after it was recorded
	// after the release. What the controller was saying at the release comes
	// a little later than this in the audio, since the microphone delivers
	// its audio late.
	PTTReleaseMs float64 `json:"ptt_release_ms,omitempty"`
}

// sttReportStore saves reported voice transmissions for testing and training
// speech recognition. Each one is an STTReport JSON file and a WAV file of
// its audio with the same name, in a directory for its UTC day.
type sttReportStore struct {
	dir      string
	finished func(path string) // may be nil
	lg       *log.Logger

	mu  sync.Mutex
	seq int // Makes file names unique
}

// newSTTReportStore returns a store that saves reports in dir. If finished is
// not nil, the store passes it the path of each file that it saves, and
// finished may remove the file.
func newSTTReportStore(dir string, finished func(path string), lg *log.Logger) (*sttReportStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	lg.Infof("Saving STT reports in %s", dir)
	return &sttReportStore{dir: dir, finished: finished, lg: lg}, nil
}

// Save saves a report and its audio. It logs any problem.
func (s *sttReportStore) Save(args *STTLogArgs) {
	if len(args.WAV) > maxSTTReportWAVBytes ||
		(len(args.WAV) > 0 && (len(args.WAV) < 44 || !bytes.Equal(args.WAV[:4], []byte("RIFF")) ||
			!bytes.Equal(args.WAV[8:12], []byte("WAVE")))) {
		s.lg.Warnf("STT report: ignoring %d bytes of audio that are not a WAV file of 60 seconds or less", len(args.WAV))
		return
	}

	now := time.Now().UTC()
	report := STTReport{
		TestFile: stt.TestFile{
			Time:            now.Format(time.RFC3339Nano),
			Level:           "INFO",
			Msg:             "STT command",
			Transcript:      args.Transcript,
			RetryTranscript: args.RetryTranscript,
			STTDurationMs:   float64(args.STTDuration.Microseconds()) / 1000,
			AudioDurationMs: float64(args.AudioDuration.Microseconds()) / 1000,
			Processor:       args.Processor,
			Model:           args.Model,
			Callsign:        args.Callsign,
			Command:         args.Commands,
			STTAircraft:     args.AircraftContext,
			Logs:            args.STTDebugLogs,
			SessionID:       args.SessionID,
		},
		Revision:            args.Revision,
		ReporterID:          args.ReporterID,
		ControllerRadioName: args.ControllerRadioName,
		PTTReleaseMs:        float64(args.PTTRelease.Microseconds()) / 1000,
	}
	j, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		s.lg.Warnf("STT report: %v", err)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	dir := filepath.Join(s.dir, now.Format("2006-01-02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.lg.Warnf("STT report: %v", err)
		return
	}
	s.seq++
	base := filepath.Join(dir, fmt.Sprintf("%s-%d", now.Format("150405.000"), s.seq))

	// The WAV file goes first, so that the audio of any JSON file is complete.
	var paths []string
	if len(args.WAV) > 0 {
		if err := os.WriteFile(base+".wav", args.WAV, 0o644); err != nil {
			s.lg.Warnf("STT report: %v", err)
			return
		}
		paths = append(paths, base+".wav")
	}
	if err := os.WriteFile(base+".json", j, 0o644); err != nil {
		s.lg.Warnf("STT report: %v", err)
		return
	}
	paths = append(paths, base+".json")

	if s.finished != nil {
		for _, p := range paths {
			s.finished(p)
		}
	}
}
