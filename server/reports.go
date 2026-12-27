// server/reports.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

// STTReportDir is the directory below the log directory in which a server
// saves the voice transmissions that clients report.
const STTReportDir = "stt"

// The store does not save transmissions that are longer than 60 seconds. A
// FLAC file takes at most a little more than the 2 bytes of each sample.
const (
	maxSTTReportSamples = 60 * audio.InputSampleRate
	maxSTTReportBytes   = 2*maxSTTReportSamples + 1<<16
)

// STTReport is the JSON file that the server saves for each reported voice
// transmission. It has the fields of an STT command log entry, so the tools
// that read those entries also read reports.
type STTReport struct {
	stt.TestFile
	Revision            string `json:"revision"` // of the vice that transcribed and decoded the transmission
	ReporterID          string `json:"reporter_id,omitempty"`
	ControllerRadioName string `json:"controller_radio_name"`
	// Facility and ScenarioName name the scenario of the sim, as
	// sim.CommonState gives them. The approach IDs in the aircraft context
	// are those of the scenario's airports.
	Facility     string `json:"facility,omitempty"`
	ScenarioName string `json:"scenario_name,omitempty"`
	// PTTReleaseMs is STTLogArgs.PTTRelease. The audio after it was recorded
	// after the release. What the controller was saying at the release comes
	// a little later than this in the audio, since the microphone delivers
	// its audio late.
	PTTReleaseMs float64 `json:"ptt_release_ms,omitempty"`
}

// sttReportStore saves reported voice transmissions for testing and training
// speech recognition. Each one is an STTReport JSON file and a FLAC file of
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
	if len(args.FLAC) > 0 {
		// Only the header: the server does not spend the time to decode it.
		n, rate, err := audio.FLACLength(args.FLAC)
		if err != nil || rate != audio.InputSampleRate || n == 0 || n > maxSTTReportSamples ||
			len(args.FLAC) > maxSTTReportBytes {
			s.lg.Warnf("STT report: ignoring %d bytes of audio that are not a FLAC file of 60 seconds or less", len(args.FLAC))
			return
		}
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
		Facility:            args.Facility,
		ScenarioName:        args.ScenarioName,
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

	// The FLAC file goes first, so that the audio of any JSON file is complete.
	var paths []string
	if len(args.FLAC) > 0 {
		if err := os.WriteFile(base+".flac", args.FLAC, 0o644); err != nil {
			s.lg.Warnf("STT report: %v", err)
			return
		}
		paths = append(paths, base+".flac")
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

///////////////////////////////////////////////////////////////////////////
// Crash Reporting

// ReportCrash receives crash reports from clients, logs them, and saves
// them in the log directory. This RPC does not require a controller token.
func (sm *SimManager) ReportCrash(report *log.CrashReport, _ *struct{}) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	sm.lg.Warn("Received crash report from client",
		slog.String("cpu_model", report.System.CPUModel),
		slog.String("gpu_renderer", report.System.GPURenderer),
		slog.String("gpu_version", report.System.GPUVersion),
		slog.Time("crash_time", report.Timestamp))

	if err := saveCrashReport(sm.lg.LogDir, report.Report); err != nil {
		sm.lg.Errorf("Failed to write crash report: %v", err)
	}

	return nil
}

// saveCrashReport saves a client's crash report in a file in dir. The name
// has the time that the report arrived, since a client may send a report
// long after the crash. It also has a random part, since all of the servers
// archive their files in one bucket, which never replaces an object.
func saveCrashReport(dir, report string) error {
	f, err := os.CreateTemp(dir, "client-crash-"+time.Now().UTC().Format("2006-01-02T15-04-05")+"-*.txt")
	if err != nil {
		return err
	}
	if _, err := f.WriteString(report); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

///////////////////////////////////////////////////////////////////////////
// STT Log Reporting

// STTLogArgs is what a client reports about a voice transmission when the
// user allows it: the speech recognizer's result that vice acted on, what
// vice needs to transcribe and decode it again, and its audio.
type STTLogArgs struct {
	SessionID           string // Random ID that each run of vice picks, to group its reports
	ReporterID          string // Random ID that each vice configuration keeps, to group its reports across runs
	Revision            string // log.VCSRevision of the vice that transcribed and decoded the transmission
	Callsign            string
	Commands            string
	STTDuration         time.Duration
	AudioDuration       time.Duration
	PTTRelease          time.Duration // How much audio the microphone had delivered at the key release; 0 if unknown
	Transcript          string
	RetryTranscript     *string // stt.TestFile.RetryTranscript
	Processor           string
	Model               string
	ControllerRadioName string
	Facility            string // sim.CommonState.Facility
	ScenarioName        string // sim.CommonState.ScenarioName
	AircraftContext     map[string]stt.Aircraft
	STTDebugLogs        []string
	FLAC                []byte // The audio, as audio.EncodeFLAC makes it at audio.InputSampleRate
}

const ReportSTTLogRPC = "SimManager.ReportSTTLog"

// ReportSTTLog logs a client's report of a voice transmission and, if the
// server saves reports, saves it with its audio.
func (sm *SimManager) ReportSTTLog(args *STTLogArgs, _ *struct{}) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	// The report has the rest: the aircraft context, the decoder's log, and
	// the audio.
	sm.lg.Info("STT command",
		slog.String("session_id", args.SessionID),
		slog.String("callsign", args.Callsign),
		slog.String("command", args.Commands),
		slog.String("transcript", args.Transcript))

	if sm.sttReports != nil {
		sm.sttReports.Save(args)
	}

	return nil
}

// STTBenchmarkReport is what a client reports, when the user allows it,
// about how long its speech recognition model takes to transcribe a fixed
// clip of silence.
type STTBenchmarkReport struct {
	SessionID     string // STTLogArgs.SessionID
	ReporterID    string // STTLogArgs.ReporterID
	Revision      string // log.VCSRevision of the vice that ran the benchmark
	Model         string
	Processor     string // STTLogArgs.Processor
	GPUDriver     string // Empty if the model ran on the CPU
	CPU           string
	CPUCores      int
	OS            string
	Arch          string
	AudioDuration time.Duration
	Runs          []time.Duration // The first includes the one-time costs that a new clip length incurs
}

const ReportSTTBenchmarkRPC = "SimManager.ReportSTTBenchmark"

// ReportSTTBenchmark logs a client's speech recognition benchmark.
func (sm *SimManager) ReportSTTBenchmark(r *STTBenchmarkReport, _ *struct{}) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	sm.lg.Info("STT benchmark",
		slog.String("session_id", r.SessionID),
		slog.String("reporter_id", r.ReporterID),
		slog.String("revision", r.Revision),
		slog.String("model", r.Model),
		slog.String("processor", r.Processor),
		slog.String("gpu_driver", r.GPUDriver),
		slog.String("cpu", r.CPU),
		slog.Int("cpu_cores", r.CPUCores),
		slog.String("os", r.OS),
		slog.String("arch", r.Arch),
		slog.Float64("audio_ms", ms(r.AudioDuration)),
		slog.Any("runs_ms", util.MapSlice(r.Runs, ms)))

	return nil
}

///////////////////////////////////////////////////////////////////////////
// Nav trace uploads

// NavTraceUpload is the trace that a client's local sim recorded of an
// aircraft that the user commanded.
type NavTraceUpload struct {
	Trace []byte // Gzipped, as a navtrace.Writer writes it
}

const ReportNavTraceRPC = "SimManager.ReportNavTrace"

// ReportNavTrace saves a nav trace that a client uploaded, if the server
// saves uploaded traces.
func (sm *SimManager) ReportNavTrace(u *NavTraceUpload, _ *struct{}) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	if sm.navTraceUploads != nil {
		sm.navTraceUploads.Save(u.Trace)
	}
	return nil
}
