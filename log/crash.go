// log/crash.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package log

import (
	"fmt"
	"net/rpc"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
)

// SystemInfo contains system information for crash reports.
type SystemInfo struct {
	CPUCores    int
	CPUModel    string
	CPUVendor   string
	CPUFlags    []string
	GPUVendor   string
	GPURenderer string
	GPUVersion  string
	AudioDriver string
	GoVersion   string
	OS          string
	Arch        string
}

// CrashReport is sent via RPC when a crash occurs.
type CrashReport struct {
	Report    string
	System    SystemInfo
	Timestamp time.Time
}

// SetCrashReportClient sets the RPC client to use for sending crash reports
// to the server. This should be called after connecting to the server.
func (l *Logger) SetCrashReportClient(client *rpc.Client) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.crashRPCClient = client
	if client != nil {
		l.crashClientOnce.Do(func() { close(l.crashClientReady) })
	}
}

// SetCrashReportDialer has crash reports sent over a connection that dial
// makes when there is one to send. It is for programs that otherwise have
// no connection to the server, which drops connections that sit idle.
func (l *Logger) SetCrashReportDialer(dial func() (*rpc.Client, error)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.crashDial = dial
}

// crashReportClient returns the client to send crash reports with, or nil
// if there is none, along with a function to call once done with it. A
// connection set with SetCrashReportClient may arrive after a crash, so
// this waits up to wait for one unless there is a dialer to use instead.
func (l *Logger) crashReportClient(wait time.Duration) (*rpc.Client, func()) {
	l.mu.Lock()
	client, dial := l.crashRPCClient, l.crashDial
	l.mu.Unlock()

	if client != nil {
		return client, func() {}
	}
	if dial != nil {
		c, err := dial()
		if err != nil {
			l.Warnf("Unable to connect to send crash report: %v", err)
			return nil, func() {}
		}
		return c, func() { c.Close() }
	}

	select {
	case <-l.crashClientReady:
		l.mu.Lock()
		client = l.crashRPCClient
		l.mu.Unlock()
	case <-time.After(wait):
	}
	return client, func() {}
}

// SetGPUInfo sets the GPU information for crash reports. This should be
// called after OpenGL is initialized.
func (l *Logger) SetGPUInfo(vendor, renderer, version string) {
	l.mu.Lock()
	l.systemInfo.GPUVendor = vendor
	l.systemInfo.GPURenderer = renderer
	l.systemInfo.GPUVersion = version
	l.mu.Unlock()

	l.Infof("GPU: %s (%s), %s", renderer, vendor, version)
}

// SetAudioDriver records the SDL audio driver in use for crash reports, or
// why audio is unavailable if the audio device couldn't be opened.
func (l *Logger) SetAudioDriver(driver string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.systemInfo.AudioDriver = driver
}

func skipCrashRecovery() bool {
	// Skip recovery when race detector is active - let panics propagate
	// so race conditions are clearly visible with full stack traces.
	if RaceEnabled {
		return true
	}

	// Janky way to check if we're running under the debugger.
	if dlv, ok := os.LookupEnv("_"); ok && strings.HasSuffix(dlv, "/dlv") {
		return true
	}

	return false
}

// CatchAndReportCrash recovers from a panic and reports it.
func (l *Logger) CatchAndReportCrash() any {
	if skipCrashRecovery() {
		return nil
	}

	err := recover()
	if err != nil {
		l.ReportCrash(err)
	}

	return err
}

// CatchAndReportCrashWithError recovers from a panic, reports it, and stores
// an error in *err so that an RPC handler does not return a nil error with a
// zero-valued reply.
func (l *Logger) CatchAndReportCrashWithError(err *error) {
	if skipCrashRecovery() {
		return
	}

	if r := recover(); r != nil {
		l.ReportCrash(r)
		*err = fmt.Errorf("internal server error: %v", r)
	}
}

// ReportCrashRPC is the RPC method name for crash reports.
const ReportCrashRPC = "SimManager.ReportCrash"

func (l *Logger) ReportCrash(err any) {
	l.Errorf("Crashed: %v", err)

	now := time.Now()

	l.mu.Lock()
	sysInfo := l.systemInfo
	l.mu.Unlock()

	// Format the report information
	var report strings.Builder
	report.WriteString(fmt.Sprintf("Crashed: %v\n", err))
	report.WriteString(fmt.Sprintf("Time: %s\n\n", now.Format(time.RFC3339)))

	report.WriteString("== System Info ==\n")
	report.WriteString(fmt.Sprintf("CPU: %s (%d cores)\n", sysInfo.CPUModel, sysInfo.CPUCores))
	report.WriteString(fmt.Sprintf("CPU Vendor: %s\n", sysInfo.CPUVendor))
	// Include just a few key CPU flags that are relevant for debugging
	relevantFlags := filterRelevantCPUFlags(sysInfo.CPUFlags)
	if len(relevantFlags) > 0 {
		report.WriteString(fmt.Sprintf("CPU Flags: %s\n", strings.Join(relevantFlags, ", ")))
	}
	if sysInfo.GPURenderer != "" {
		report.WriteString(fmt.Sprintf("GPU: %s (%s)\n", sysInfo.GPURenderer, sysInfo.GPUVendor))
		report.WriteString(fmt.Sprintf("GPU Version: %s\n", sysInfo.GPUVersion))
	}
	if sysInfo.AudioDriver != "" {
		report.WriteString(fmt.Sprintf("Audio: %s\n", sysInfo.AudioDriver))
	}
	report.WriteString(fmt.Sprintf("Go: %s\n", sysInfo.GoVersion))
	report.WriteString(fmt.Sprintf("OS/Arch: %s/%s\n\n", sysInfo.OS, sysInfo.Arch))

	report.WriteString(buildInfoReport())
	report.WriteString("\n== Stack Trace ==\n")
	report.WriteString(string(debug.Stack()))

	// Print it to stdout
	fmt.Println(report.String())

	// Try to save it to disk locally as a backup
	fn := filepath.Join(l.LogDir, "crash-"+now.Format(time.RFC3339)+".txt")
	_ = os.WriteFile(fn, []byte(report.String()), 0o600)

	// Non-release (developer) builds don't upload crash reports to the
	// shared server.
	if !ReleaseBuild {
		return
	}

	rpcClient, release := l.crashReportClient(4 * time.Second)
	defer release()
	if rpcClient == nil {
		l.Warn("No crash report RPC client available")
		return
	}

	crashReport := &CrashReport{
		Report:    report.String(),
		System:    sysInfo,
		Timestamp: now,
	}
	// Attempt to send, but don't block for long since we're crashing
	done := make(chan *rpc.Call, 1)
	rpcClient.Go(ReportCrashRPC, crashReport, &struct{}{}, done)
	select {
	case call := <-done:
		if call.Error != nil {
			l.Errorf("Error sending crash report via RPC: %v", call.Error)
		} else {
			l.Info("Crash report sent via RPC")
		}
	case <-time.After(4 * time.Second):
		l.Warn("Timeout sending crash report via RPC")
	}
}

// filterRelevantCPUFlags returns a subset of CPU flags that are relevant for debugging.
func filterRelevantCPUFlags(flags []string) []string {
	relevant := []string{"avx", "avx2", "avx512f", "sse4_1", "sse4_2", "sse4a", "ssse3", "fma"}
	var result []string
	for _, flag := range flags {
		if slices.Contains(relevant, flag) {
			result = append(result, flag)
		}
	}
	return result
}

// Shared state for the platform-specific stderr redirect (currently
// only implemented on Windows; see crash_stderr_windows.go) and for
// the cross-platform upload-on-startup path (crash_stderr_upload.go).
// Declared here so non-Windows builds still compile the upload code.
var (
	currentCrashStderrMu sync.Mutex
	currentCrashStderrFn string
)

// NewWithStderrCapture returns a client logger for a GUI program. On
// Windows, where those are linked without a console, it first redirects
// stderr into a crash-stderr file in the log directory unless stderr
// already goes to a console. The Go runtime's dump for a fatal error, which
// skips deferred crash handlers, then lands in that file for the next run
// to upload. The redirect has to come first because the logger captures
// os.Stderr when it is created.
func NewWithStderrCapture(level, dir string) *Logger {
	dir = DefaultLogDir(false /* not server mode */, dir)
	fn := redirectStderrToCrashFile(dir)
	l := New(false /* not server mode */, level, dir)
	if fn != "" {
		l.Infof("Redirected stderr to %s", fn)
	}
	return l
}

// buildInfoReport returns the "== Build Info ==" block naming the program
// and build that is running. Crash reports for a fatal caught via stderr
// redirection are uploaded by a *later* run, possibly of a different program
// sharing the log directory, so the stderr file records this itself rather
// than leaving the reader to infer it from paths in the traceback.
func buildInfoReport() string {
	var b strings.Builder
	b.WriteString("== Build Info ==\n")
	if bi, ok := debug.ReadBuildInfo(); ok {
		b.WriteString("path: " + bi.Path + "\n")
		for _, setting := range bi.Settings {
			b.WriteString(setting.Key + ": " + setting.Value + "\n")
		}
	}
	return b.String()
}
