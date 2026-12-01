// log/log.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package log

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/rpc"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v3/cpu"
	"gopkg.in/natefinch/lumberjack.v2"
)

// SystemInfo contains system information for crash reports.
type SystemInfo struct {
	CPUCores    int
	CPUModel    string
	CPUVendor   string
	CPUFlags    []string
	GPUVendor   string
	GPURenderer string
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

type Logger struct {
	*slog.Logger
	LogFile string
	LogDir  string
	Start   time.Time

	mu               sync.Mutex
	crashRPCClient   *rpc.Client
	crashClientReady chan struct{}
	crashClientOnce  sync.Once
	crashDial        func() (*rpc.Client, error)
	systemInfo       SystemInfo
}

// DefaultLogDir returns the log directory the logger would pick given
// these inputs, without actually constructing a logger. Callers need
// this when they want to do something with the log directory (such as
// redirecting stderr into it) before log.New runs.
func DefaultLogDir(server bool, override string) string {
	if override != "" {
		return override
	}
	if server {
		return serverLogDir()
	}
	return configDir()
}

// ConfigDir returns vice's directory under the user's configuration
// directory; the configuration file, the logs, the downloaded resources, and
// the backups of modified ones all live in it. It is defined here because
// log is the lowest-level package that needs it.
func ConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("unable to find user config dir: %w", err)
	}
	return filepath.Join(dir, "Vice"), nil
}

// configDir is ConfigDir for the places that log to it: a logger that can't
// find the user's configuration directory still logs, in the working
// directory.
func configDir() string {
	dir, err := ConfigDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return "."
	}
	return dir
}

func New(server bool, level string, dir string) *Logger {
	dir = DefaultLogDir(server, dir)

	var w *lumberjack.Logger
	if server {
		w = &lumberjack.Logger{
			Filename: filepath.Join(dir, "slog"),
			MaxSize:  64, // MB
			MaxAge:   14,
			Compress: true,
		}
	} else {
		w = &lumberjack.Logger{
			Filename:   filepath.Join(dir, "vice.slog"),
			MaxSize:    32, // MB
			MaxBackups: 1,
		}
		if level == "debug" {
			w.MaxSize = 512
		}
	}

	lvl := slog.LevelInfo
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "info":
		lvl = slog.LevelInfo
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		fmt.Fprintf(os.Stderr, "%s: invalid log level", level)
	}

	h := newHandler(w, &slog.HandlerOptions{Level: lvl})
	if server {
		// One log file can hold the records of more than one build, since
		// the log continues across server restarts.
		h.json = h.json.WithAttrs([]slog.Attr{slog.String("revision", VCSRevision())})
	}
	l := &Logger{
		Logger:           slog.New(h),
		LogFile:          w.Filename,
		LogDir:           dir,
		Start:            time.Now(),
		crashClientReady: make(chan struct{}),
	}

	// Collect CPU info for crash reports
	l.systemInfo = SystemInfo{
		CPUCores:  runtime.NumCPU(),
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}
	if cpuInfo, err := cpu.Info(); err == nil && len(cpuInfo) > 0 {
		l.systemInfo.CPUModel = cpuInfo[0].ModelName
		l.systemInfo.CPUVendor = cpuInfo[0].VendorID
		l.systemInfo.CPUFlags = cpuInfo[0].Flags
	}

	// Start out the logs with some basic information about the system
	// we're running on and the build of vice that's being used.
	l.Info("Hello logging", slog.Time("start", time.Now()))
	l.Info("System information",
		slog.String("GOARCH", runtime.GOARCH),
		slog.String("GOOS", runtime.GOOS),
		slog.Int("NumCPUs", runtime.NumCPU()))

	var deps, settings []any
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range bi.Deps {
			deps = append(deps, slog.String(dep.Path, dep.Version))
			if dep.Replace != nil {
				deps = append(deps, slog.String("Replacement "+dep.Replace.Path, dep.Replace.Version))
			}
		}
		for _, setting := range bi.Settings {
			settings = append(settings, slog.String(setting.Key, setting.Value))
		}

		l.Info("Build",
			slog.String("Go version", bi.GoVersion),
			slog.String("Path", bi.Path),
			slog.Group("Dependencies", deps...),
			slog.Group("Settings", settings...))
	}

	return l
}

// VCSRevision returns the version control revision the running binary was
// built from, with "+modified" appended if the source had local changes, or
// "" if the binary doesn't record one, as when it was built with go run.
func VCSRevision() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	revision, modified := "", false
	for _, setting := range bi.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if revision != "" && modified {
		revision += "+modified"
	}
	return revision
}

// Debug wraps slog.Debug to add call stack information (and similarly for
// the following Logger methods...)  Note that we do not wrap the entire
// slog logging interface, so, for example, WarnContext and Log do not have
// callstacks included.
//
// We also wrap the logging methods to allow a nil *Logger, in which case
// debug and info messages are discarded (though warnings and errors still
// go through to slog.)
func (l *Logger) Debug(msg string, args ...any) {
	if l != nil && l.Logger.Enabled(nil, slog.LevelDebug) {
		args = append([]any{slog.Any("callstack", Callstack(nil).Strings())}, args...)
		l.Logger.Debug(msg, args...)
	}
}

// Debugf is a convenience wrapper that logs just a message and allows
// printf-style formatting of the provided args.
func (l *Logger) Debugf(msg string, args ...any) {
	if l != nil && l.Logger.Enabled(nil, slog.LevelDebug) {
		l.Logger.Debug(fmt.Sprintf(msg, args...), slog.Any("callstack", Callstack(nil).Strings()))
	}
}

func (l *Logger) Info(msg string, args ...any) {
	if l != nil && l.Logger.Enabled(nil, slog.LevelInfo) {
		args = append([]any{slog.Any("callstack", Callstack(nil).Strings())}, args...)
		l.Logger.Info(msg, args...)
	}
}

func (l *Logger) Infof(msg string, args ...any) {
	if l != nil && l.Logger.Enabled(nil, slog.LevelInfo) {
		l.Logger.Info(fmt.Sprintf(msg, args...), slog.Any("callstack", Callstack(nil).Strings()))
	}
}

func (l *Logger) Warn(msg string, args ...any) {
	args = append([]any{slog.Any("callstack", Callstack(nil).Strings())}, args...)
	if l == nil {
		slog.Warn(msg, args...)
	} else {
		l.Logger.Warn(msg, args...)
	}
}

func (l *Logger) Warnf(msg string, args ...any) {
	if l == nil {
		slog.Warn(fmt.Sprintf(msg, args...), slog.Any("callstack", Callstack(nil).Strings()))
	} else {
		l.Logger.Warn(fmt.Sprintf(msg, args...), slog.Any("callstack", Callstack(nil).Strings()))
	}
}

func (l *Logger) Error(msg string, args ...any) {
	args = append([]any{slog.Any("callstack", Callstack(nil).Strings())}, args...)
	if l == nil {
		slog.Error(msg, args...)
	} else {
		l.Logger.Error(msg, args...)
	}
}

func (l *Logger) Errorf(msg string, args ...any) {
	if l == nil {
		slog.Error(fmt.Sprintf(msg, args...), slog.Any("callstack", Callstack(nil).Strings()))
	} else {
		l.Logger.Error(fmt.Sprintf(msg, args...), slog.Any("callstack", Callstack(nil).Strings()))
	}
}

func (l *Logger) With(args ...any) *Logger {
	return &Logger{
		Logger:         l.Logger.With(args...),
		LogFile:        l.LogFile,
		LogDir:         l.LogDir,
		Start:          l.Start,
		crashRPCClient: l.crashRPCClient,
		crashDial:      l.crashDial,
		systemInfo:     l.systemInfo,
	}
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
func (l *Logger) SetGPUInfo(vendor, renderer string) {
	l.mu.Lock()
	l.systemInfo.GPUVendor = vendor
	l.systemInfo.GPURenderer = renderer
	l.mu.Unlock()

	l.Infof("GPU: %s (%s)", renderer, vendor)
}

// SetAudioDriver records the SDL audio driver in use for crash reports, or
// why audio is unavailable if the audio device couldn't be opened.
func (l *Logger) SetAudioDriver(driver string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.systemInfo.AudioDriver = driver
}

func (l *Logger) CatchAndReportCrash() any {
	// Skip recovery when race detector is active - let panics propagate
	// so race conditions are clearly visible with full stack traces.
	if RaceEnabled {
		return nil
	}

	// Janky way to check if we're running under the debugger.
	if dlv, ok := os.LookupEnv("_"); ok && strings.HasSuffix(dlv, "/dlv") {
		return nil
	}

	err := recover()
	if err != nil {
		l.ReportCrash(err)
	}

	return err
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

///////////////////////////////////////////////////////////////////////////

// handler is an implementation of slog.Handler that sends log entries both
// to a JSON handler (that will log to disk) and a text handler that prints
// warnings and errors to stderr.
type handler struct {
	json slog.Handler
	txt  slog.Handler
}

func newHandler(w io.Writer, opts *slog.HandlerOptions) *handler {
	return &handler{
		json: slog.NewJSONHandler(w, opts),
		txt:  slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}),
	}
}

func (h *handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.json.Enabled(ctx, level) || h.txt.Enabled(ctx, level)
}

func (h *handler) Handle(ctx context.Context, rec slog.Record) error {
	if h.txt.Enabled(ctx, rec.Level) {
		_ = h.txt.Handle(ctx, rec)
	}
	if h.json.Enabled(ctx, rec.Level) {
		return h.json.Handle(ctx, rec)
	}
	return nil
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	// Handlers own the attrs passed to them, so we make sure each gets
	// its own copy.
	return &handler{
		json: h.json.WithAttrs(slices.Clone(attrs)),
		txt:  h.txt.WithAttrs(slices.Clone(attrs)),
	}
}

func (h *handler) WithGroup(name string) slog.Handler {
	return &handler{
		json: h.json.WithGroup(name),
		txt:  h.txt.WithGroup(name),
	}
}

///////////////////////////////////////////////////////////////////////////

// AnyPointerSlice is similar to slog.Any but takes a slice of pointers;
// unlike passing a slice of pointers to slog.Any, it logs the values
// pointed-to by the pointers rather than the pointer values themselves.
func AnyPointerSlice[T any](name string, ptrs []*T) slog.Attr {
	values := make([]any, len(ptrs))
	for i, ptr := range ptrs {
		if ptr == nil {
			values[i] = nil
			continue
		}

		// Check if this implements LogValuer
		if lv, ok := any(ptr).(slog.LogValuer); ok {
			v := lv.LogValue()
			// If it's a group, convert to a map for proper JSON serialization
			if v.Kind() == slog.KindGroup {
				m := make(map[string]any)
				for _, attr := range v.Group() {
					m[attr.Key] = attr.Value.Any()
				}
				values[i] = m
			} else {
				values[i] = v.Any()
			}
		} else {
			values[i] = *ptr
		}
	}
	return slog.Any(name, values)
}
