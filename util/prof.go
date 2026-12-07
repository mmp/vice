// util/prof.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"runtime/trace"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mmp/vice/log"
	"github.com/shirou/gopsutil/v3/process"
)

type Profiler struct {
	cpu, mem *os.File
	mu       sync.Mutex
}

// CreateProfiler launches CPU and/or memory profiles, saving them to the given
// filenames. If both are "", (nil, nil) is returned and no profiling is done.
func CreateProfiler(cpu, mem string) (*Profiler, error) {
	if cpu == "" && mem == "" {
		return nil, nil
	}

	p := &Profiler{}

	// If the path is non-absolute, convert it to an absolute path
	// w.r.t. the current directory.  (This is to work around that vice
	// changes the working directory to above where the resources are,
	// which in turn was causing profiling data to be written in an
	// unexpected place...)
	absPath := func(p string) string {
		if p != "" && !filepath.IsAbs(p) {
			if cwd, err := os.Getwd(); err == nil {
				return filepath.Join(cwd, p)
			}
		}
		return p
	}
	cpu = absPath(cpu)
	mem = absPath(mem)

	var err error
	if cpu != "" {
		if p.cpu, err = os.Create(cpu); err != nil {
			return nil, fmt.Errorf("%s: unable to create CPU profile file: %v", cpu, err)
		} else if err = pprof.StartCPUProfile(p.cpu); err != nil {
			p.cpu.Close()
			return nil, fmt.Errorf("unable to start CPU profile: %v", err)
		}
	}

	if mem != "" {
		if p.mem, err = os.Create(mem); err != nil {
			p.Cleanup()
			return nil, fmt.Errorf("%s: unable to create memory profile file: %v", mem, err)
		}
	}

	return p, nil
}

// RegisterSignalCleanup registers a SIGINT/SIGTERM handler that calls p.Cleanup().
// It should be called if such a signal handler isn't otherwise being installed by the app;
// otherwise the user should call p.Cleanup() in their own signal handler.
func (p *Profiler) RegisterSignalCleanup() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigCh
		fmt.Fprintln(os.Stderr, "Caught signal, cleaning up...")
		p.Cleanup()
		fmt.Fprintln(os.Stderr, "Cleanup complete, exiting")
		os.Exit(0)
	}()
}

func (p *Profiler) Cleanup() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cpu != nil {
		pprof.StopCPUProfile()
		p.cpu.Close()
		p.cpu = nil
	}
	if p.mem != nil {
		if err := pprof.WriteHeapProfile(p.mem); err != nil {
			fmt.Fprintf(os.Stderr, "unable to write memory profile file: %v", err)
		}
		p.mem.Close()
		p.mem = nil
	}
}

var flightRecorder *trace.FlightRecorder

// InitFlightRecorder initializes the flight recorder to continuously record
// the last 10 seconds of execution traces.
func InitFlightRecorder(lg *log.Logger) {
	if log.RaceEnabled {
		lg.Warnf("Ignoring request to initialize flight recorder since -race is being used")
		return
	}

	cfg := trace.FlightRecorderConfig{
		MinAge: 10 * time.Second,
	}
	flightRecorder = trace.NewFlightRecorder(cfg)
	if err := flightRecorder.Start(); err != nil {
		lg.Errorf("failed to start flight recorder: %v", err)
		flightRecorder = nil
		return
	}
	lg.Infof("Flight recorder started (recording last 10 seconds)")
}

// dumpFlightRecorder exports the last 10 seconds of trace data to a file.
func dumpFlightRecorder(lg *log.Logger) {
	if flightRecorder == nil {
		lg.Warnf("flight recorder not initialized, skipping trace dump")
		return
	}

	filename := fmt.Sprintf("trace_%d.trace", time.Now().Unix())
	f, err := os.Create(filename)
	if err != nil {
		lg.Errorf("failed to create trace file: %v", err)
		return
	}
	defer f.Close()

	n, err := flightRecorder.WriteTo(f)
	if err != nil {
		lg.Errorf("failed to write flight recorder trace: %v", err)
		return
	}

	lg.Warnf("trace written to %s (%d bytes)", filename, n)
}

func MonitorCPUUsage(limit int, panicIfWedged bool, lg *log.Logger) {
	if log.RaceEnabled {
		lg.Warnf("Ignoring request to monitor CPU usage since -race is being used")
		return
	}

	const nhist = 10
	var history []float64

	proc, err := process.NewProcess(int32(os.Getpid()))
	if err != nil {
		lg.Errorf("Failed to create process monitor: %v", err)
		return
	}

	go func() {
		t := time.Tick(1 * time.Second)
		for {
			<-t

			if usage, err := proc.CPUPercent(); err != nil {
				lg.Errorf("process.CPUPercent: %v", err)
			} else {
				history = append(history, usage)
				if n := len(history); n > nhist {
					history = history[1:]

					if slices.Min(history) > float64(limit) {
						lg.Warnf("Last %d ticks over %d utilization: %#v. Dumping", nhist, limit, history)

						writeProfile("mutex", 0, lg)
						dumpFlightRecorder(lg)

						filename := fmt.Sprintf("dump%d.txt", time.Now().Unix())
						if f, err := os.Create(filename); err != nil {
							lg.Errorf("failed to create dump file: %v", err)
						} else {
							fmt.Fprint(f, DumpHeldMutexes(lg))
							f.Close()
						}

						if panicIfWedged {
							panic("bye")
						}
					} else if slices.Min(history[:n-3]) > float64(limit) {
						lg.Warnf("Last 3 ticks over %d utilization: %#v\n", limit, history)
					}
				}
			}
		}
	}()
}

// MonitorMemoryUsage launches a goroutine that periodically checks how much memory is in use; if it's above
// the threshold, it writes out a memory profile file and then bumps the threshold by the given increment.
func MonitorMemoryUsage(triggerMB int, incMB int, lg *log.Logger) {
	if log.RaceEnabled {
		lg.Warnf("Ignoring request to monitor memory usage since -race is being used")
		return
	}

	go func() {
		threshold := uint64(triggerMB) * 1024 * 1024
		delta := uint64(incMB) * 1024 * 1024

		t := time.Tick(5 * time.Second)
		for {
			<-t

			var memStats runtime.MemStats
			runtime.ReadMemStats(&memStats)

			heapAlloc := memStats.HeapAlloc
			if heapAlloc > threshold {
				threshold += delta
				lg.Warnf("Writing heap profile: heapAlloc=%d MB", heapAlloc/(1024*1024))
				writeProfile("heap", 0, lg)
				// The heap profile says what the memory is; the goroutine dump
				// says who is holding it, which is what a leak investigation
				// actually needs.
				writeProfile("goroutine", 2, lg)
			}
		}
	}()
}

// writeProfile dumps the named profile to a file. A non-zero debug level
// writes pprof's human-readable form, which is what makes a goroutine dump
// worth having: the stacks are right there without needing the binary.
func writeProfile(ptype string, debug int, lg *log.Logger) {
	ext := "pprof"
	if debug > 0 {
		ext = "txt"
	}
	filename := fmt.Sprintf("%s_%d.%s", ptype, time.Now().Unix(), ext)
	if f, err := os.Create(filename); err != nil {
		lg.Errorf("failed to create %q profile file: %v", ptype, err)
	} else {
		if err := pprof.Lookup(ptype).WriteTo(f, debug); err != nil {
			lg.Errorf("failed to write %q profile: %v", ptype, err)
		} else {
			lg.Warnf("%q profile written to %s", ptype, filename)
		}
		f.Close()
	}
}

// DebuggerIsRunning returns true if we are running under a debugger; this
// allows inhibiting various timeouts that may otherwise get in the way of
// debugging. Currently only detects dlv (TODO others as applicable).
func DebuggerIsRunning() bool {
	dlv, ok := os.LookupEnv("_")
	return ok && strings.HasSuffix(dlv, "/dlv")
}
