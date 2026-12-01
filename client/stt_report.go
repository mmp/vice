// client/stt_report.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log/slog"
	"math"
	"runtime"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/parakeet"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/server"
	"github.com/shirou/gopsutil/v3/cpu"
)

// sttSessionID groups the reports from one run of vice.
var sttSessionID = rand.Text()

// reportSTT sends a report of a transmission and its audio to the remote
// server, if the user allows reports and vice is connected to the remote
// server.
func (c *ControlClient) reportSTT(r *server.STTLogArgs, audio []float32) {
	c.mu.Lock()
	remote := c.remoteServer
	c.mu.Unlock()
	if remote == nil || !c.reportsEnabled() {
		return
	}

	r.SessionID = sttSessionID
	r.ReporterID = c.reporterID
	r.Revision = log.VCSRevision()
	r.WAV = encodeWAV(audio)
	remote.Go(server.ReportSTTLogRPC, r, nil, nil)
}

// encodeWAV returns 16 kHz mono samples as a 16-bit PCM WAV file.
func encodeWAV(audio []float32) []byte {
	le := binary.LittleEndian
	w := []byte("RIFF")
	w = le.AppendUint32(w, uint32(36+2*len(audio)))
	w = append(w, "WAVEfmt "...)
	w = le.AppendUint32(w, 16)    // fmt chunk size
	w = le.AppendUint16(w, 1)     // PCM
	w = le.AppendUint16(w, 1)     // mono
	w = le.AppendUint32(w, 16000) // sample rate
	w = le.AppendUint32(w, 32000) // bytes per second
	w = le.AppendUint16(w, 2)     // bytes per frame
	w = le.AppendUint16(w, 16)    // bits per sample
	w = append(w, "data"...)
	w = le.AppendUint32(w, uint32(2*len(audio)))
	for _, s := range audio {
		v := math.Round(float64(s) * 32768)
		w = le.AppendUint16(w, uint16(int16(max(-32768, min(32767, v)))))
	}
	return w
}

// sttBenchmarkClip is the length of the silent clip that the benchmark
// transcribes. Silence takes about 10% less time than continuous speech of
// the same length: the encoder does the same work for both, and the decoder
// emits no words.
const sttBenchmarkClip = 2 * time.Second

// sttBenchmarkRuns is the number of times that the benchmark transcribes
// the clip. The first run also pays the one-time costs of a new clip
// length, so the report gives each run.
const sttBenchmarkRuns = 2

// startSTTBenchmark benchmarks the speech recognition model and sends the
// result to the remote server, once for each model that the configuration
// uses. It does nothing until the model loads, and nothing if the user does
// not allow reports or vice is not connected to the remote server.
func (cm *ConnectionManager) startSTTBenchmark(lg *log.Logger) {
	select {
	case m := <-cm.sttBenchmarked:
		*cm.benchmarkedModel = m
	default:
	}

	if cm.sttBenchmarkStarted || cm.RemoteServer == nil || !cm.reportsEnabled() ||
		IsSTTModelLoading() || sttModelErr != nil || *cm.benchmarkedModel == sttModelFile {
		return
	}
	cm.sttBenchmarkStarted = true

	remote := cm.RemoteServer.RPCClient
	go func() {
		defer lg.CatchAndReportCrash()

		r, err := benchmarkSTT()
		if err != nil {
			lg.Warnf("STT benchmark: %v", err)
			return
		}
		r.SessionID = sttSessionID
		r.ReporterID = cm.reporterID
		lg.Info("STT benchmark", slog.Any("report", *r))

		if err := remote.CallWithTimeout(server.ReportSTTBenchmarkRPC, r, nil); err != nil {
			lg.Infof("Sending STT benchmark: %v", err)
			return
		}
		cm.sttBenchmarked <- r.Model
	}()
}

// benchmarkSTT times the speech recognition model on a clip of silence.
func benchmarkSTT() (*server.STTBenchmarkReport, error) {
	clip := make([]float32, int(sttBenchmarkClip.Seconds())*audio.InputSampleRate)
	run := func() (time.Duration, error) {
		start := time.Now()
		_, err := sttModel.Transcribe(clip)
		return time.Since(start), err
	}

	r := &server.STTBenchmarkReport{
		Revision:      log.VCSRevision(),
		Model:         sttModelFile,
		Processor:     parakeet.ProcessorDescription(),
		CPUCores:      runtime.NumCPU(),
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		AudioDuration: sttBenchmarkClip,
	}
	if gpu, ok := parakeet.SelectedGPU(); ok {
		r.GPUDriver = gpu.Driver
	}
	if info, err := cpu.Info(); err == nil && len(info) > 0 {
		r.CPU = info[0].ModelName
	}

	for i := range sttBenchmarkRuns {
		d, err := run()
		if err != nil {
			return nil, fmt.Errorf("run %d: %w", i+1, err)
		}
		r.Runs = append(r.Runs, d)
	}
	return r, nil
}
