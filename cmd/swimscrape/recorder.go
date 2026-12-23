// cmd/swimscrape/recorder.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"cloud.google.com/go/storage"
	"github.com/mmp/vice/swim"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

const (
	// maxUnsavedFiles limits the memory that finished files use when they
	// can't be saved. After that, messages stay in their queues at the broker.
	maxUnsavedFiles = 32

	// saveTimeout is how long to keep trying to save files after a stop. It
	// is less than the 90 seconds that systemd allows by default.
	saveTimeout = 60 * time.Second

	// overdueAfter is how long a feed can go without a message, or a file can
	// be late, before the health report calls it stale. Every feed has
	// thousands of messages a minute, even at night.
	overdueAfter = 5 * time.Minute

	// The health report calls the recorder strained when a feed's messages
	// take longer than maxLag to arrive, averaged over a minute, or the
	// machine uses more than maxCPU of its limit over cpuWindow.
	maxLag    = 10 * time.Second
	maxCPU    = 0.85
	cpuWindow = 10 * time.Minute

	// healthAddress is reachable from outside GCE, through the
	// "wxscrape-health" firewall rule. wxscrape uses ports 8002 and 8003.
	healthAddress = ":8004"
	pprofAddress  = "localhost:8005"
)

// recorder encodes feeds and saves a file for each one at regular intervals.
type recorder struct {
	start    time.Time
	interval time.Duration
	cpuLimit float64 // cores, or 0
	cpu      cpuMeter
	feeds    []*feedRecorder
	files    chan file
	unsaved  chan struct{} // holds one element for each unsaved file
	stopping chan struct{}

	encoding   sync.WaitGroup
	saving     sync.WaitGroup
	saveCtx    context.Context
	cancelSave context.CancelFunc
	lost       []error // set by the saving goroutine
}

type file struct {
	feed *feedRecorder
	path string
	data []byte
}

// saveFunc saves a file under a path such as "fdps/2026-12-22T17:00:00Z.swim".
type saveFunc func(ctx context.Context, path string, data []byte) error

func startRecorder(feeds []*swim.Feed, save saveFunc, interval time.Duration, cpuLimit float64) *recorder {
	now := time.Now()
	r := &recorder{
		start:    now,
		interval: interval,
		cpuLimit: cpuLimit,
		files:    make(chan file, maxUnsavedFiles),
		unsaved:  make(chan struct{}, maxUnsavedFiles),
		stopping: make(chan struct{}),
	}
	r.cpu.sample()
	r.saveCtx, r.cancelSave = context.WithCancel(context.Background())
	for i, feed := range feeds {
		f := &feedRecorder{feed: feed, encoder: swim.NewEncoder(feed), start: now}
		f.status.lastMessage, f.status.lastSave = now, now
		r.feeds = append(r.feeds, f)
		// Memory use is highest when a file is finished, so the feeds take turns.
		offset := interval * time.Duration(i) / time.Duration(len(feeds))
		r.encoding.Go(func() { r.finishFiles(f, interval, offset) })
	}
	r.saving.Go(func() { r.saveFiles(save) })
	go r.logStats()
	return r
}

// stop saves the messages so far. No more can be added after it is called.
func (r *recorder) stop() error {
	time.AfterFunc(saveTimeout, r.cancelSave)
	close(r.stopping)
	r.encoding.Wait()
	close(r.files)
	r.saving.Wait()
	r.cancelSave()
	return errors.Join(r.lost...)
}

// finishFiles finishes a feed's file at each interval and when stopping.
func (r *recorder) finishFiles(f *feedRecorder, interval, offset time.Duration) {
	next := time.Time{}
	for {
		// The timer may fire slightly before the time by the wall clock.
		if now := time.Now(); now.After(next) {
			next = now
		}
		next = next.Add(-offset).Truncate(interval).Add(interval + offset)

		timer := time.NewTimer(time.Until(next))
		select {
		case <-timer.C:
			r.finishFile(f, next)
		case <-r.stopping:
			timer.Stop()
			r.finishFile(f, next)
			return
		}
	}
}

// finishFile finishes a feed's file. next is when the one after it is due to start.
func (r *recorder) finishFile(f *feedRecorder, next time.Time) {
	e, start := f.nextFile(r.unsaved, next)
	if e.Records() == 0 {
		<-r.unsaved
		return
	}
	data, err := e.Encode()
	if err != nil {
		log.Fatalf("%s: %v", f.feed.Name, err)
	}
	name := start.UTC().Format(time.RFC3339) + ".swim"
	log.Printf("%s: encoded %d records in %.2f MB", f.feed.Name, e.Records(), megabytes(len(data)))
	r.files <- file{feed: f, path: path.Join(strings.ToLower(f.feed.Name), name), data: data}
}

func (r *recorder) saveFiles(save saveFunc) {
	for f := range r.files {
		if err := r.saveFile(save, f); err != nil {
			r.lost = append(r.lost, fmt.Errorf("%s was not saved: %w", f.path, err))
		}
		<-r.unsaved
	}
}

// saveFile tries to save a file until it succeeds or the time for that is over.
func (r *recorder) saveFile(save saveFunc, f file) error {
	const maxBackoff = 30 * time.Second
	for backoff := 2 * time.Second; ; backoff = min(2*backoff, maxBackoff) {
		err := save(r.saveCtx, f.path, f.data)
		f.feed.recordSave(f.path, err)
		if err == nil {
			return nil
		}
		log.Printf("%s: %v", f.path, err)
		select {
		case <-time.After(backoff):
		case <-r.saveCtx.Done():
			return err
		}
	}
}

func (r *recorder) logStats() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			for _, f := range r.feeds {
				f.logStats()
			}
			r.cpu.sample()
			log.Printf("memory: %s, %d unsaved files; CPU: %s", memoryUse(), len(r.unsaved), r.cpu.describe(r.cpuLimit))
		case <-r.stopping:
			return
		}
	}
}

// memoryUse describes the memory used by Go, and the most that the whole
// process has used, which includes the Solace library.
func memoryUse() string {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		return err.Error()
	}
	peak := u.Maxrss
	if runtime.GOOS == "linux" {
		peak *= 1024 // Linux gives it in KB and macOS in bytes.
	}
	return fmt.Sprintf("Go heap %.0f MB, Go total %.0f MB, process peak %.0f MB",
		megabytes(m.HeapAlloc), megabytes(m.Sys-m.HeapReleased), megabytes(peak))
}

// cpuMeter measures the CPU use of the whole machine. On a GCE machine with
// shared cores, Linux charges a process for time when the machine wasn't
// running. The machine's total is much closer to what Google measures and
// enforces, though about 7% lower.
type cpuMeter struct {
	mu      sync.Mutex
	samples []cpuSample // over cpuWindow, oldest first
}

type cpuSample struct {
	when time.Time
	busy time.Duration // CPU time since boot
}

// sample adds a measurement. It does nothing on systems other than Linux.
func (c *cpuMeter) sample() {
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return
	}
	if busy, ok := parseBusyTime(string(stat)); ok {
		c.add(cpuSample{when: time.Now(), busy: busy})
	}
}

func (c *cpuMeter) add(s cpuSample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.samples = append(c.samples, s)
	// Keep one that is at least cpuWindow old, if there is one.
	for len(c.samples) > 2 && s.when.Sub(c.samples[1].when) >= cpuWindow {
		c.samples = c.samples[1:]
	}
}

// parseBusyTime returns the time that all CPUs together were busy, from the
// contents of /proc/stat.
func parseBusyTime(stat string) (time.Duration, bool) {
	const tick = 10 * time.Millisecond
	line, _, _ := strings.Cut(stat, "\n")
	var user, nice, system, idle, iowait, irq, softirq int64
	_, err := fmt.Sscanf(line, "cpu %d %d %d %d %d %d %d", &user, &nice, &system, &idle, &iowait, &irq, &softirq)
	return time.Duration(user+nice+system+irq+softirq) * tick, err == nil
}

// cores returns the average number of cores in use over cpuWindow.
func (c *cpuMeter) cores() (float64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.samples) < 2 {
		return 0, false
	}
	first, last := c.samples[0], c.samples[len(c.samples)-1]
	return (last.busy - first.busy).Seconds() / last.when.Sub(first.when).Seconds(), true
}

func (c *cpuMeter) describe(limit float64) string {
	cores, ok := c.cores()
	if !ok {
		return "not measured"
	} else if limit == 0 {
		return fmt.Sprintf("%.2f cores", cores)
	}
	return fmt.Sprintf("%.0f%% of limit (%.2f of %.2f cores)", 100*cores/limit, cores, limit)
}

func megabytes[T int | int64 | uint64](n T) float64 { return float64(n) / (1 << 20) }

// feedRecorder encodes one feed's messages.
type feedRecorder struct {
	feed *swim.Feed

	mu      sync.Mutex
	encoder *swim.Encoder
	start   time.Time // of the encoder's file

	statsMu sync.Mutex // apart from mu so that stats are available while add blocks
	stats   feedStats
	status  feedStatus
}

type receivedMessage struct {
	swim.Message
	received time.Time
	// discarded is set when the broker or the client dropped messages before this one.
	discarded bool
}

func (f *feedRecorder) add(m receivedMessage) {
	f.mu.Lock()
	err := f.encoder.Add(m.Message)
	f.mu.Unlock()

	f.statsMu.Lock()
	defer f.statsMu.Unlock()
	f.stats.add(m)
	f.status.lastMessage = m.received
	if m.discarded {
		f.status.discarded++
	}
	if err != nil {
		if f.stats.invalid++; f.stats.invalid == 1 {
			log.Printf("%s: storing invalid message from %s as text: %v", f.feed.Name, m.Destination, err)
		}
	}
}

// nextFile starts a new file, due to start at next, and returns the encoder
// and start time of the last one. It blocks, and so does add, until there is
// room in unsaved.
func (f *feedRecorder) nextFile(unsaved chan<- struct{}, next time.Time) (*swim.Encoder, time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()

	unsaved <- struct{}{}
	e, start := f.encoder, f.start
	f.encoder, f.start = swim.NewEncoder(f.feed), next
	if now := time.Now(); now.After(next) {
		f.start = now
	}
	return e, start
}

func (f *feedRecorder) logStats() {
	f.statsMu.Lock()
	st := f.stats
	f.stats = feedStats{}
	f.status.lag = st.lag()
	f.statsMu.Unlock()

	log.Printf("%s: %s", f.feed.Name, st)
}

// feedStats describes the messages received in a minute.
type feedStats struct {
	messages  int
	bytes     int
	discarded int
	invalid   int
	lagSum    time.Duration
	lagMax    time.Duration
}

func (s *feedStats) add(m receivedMessage) {
	s.messages++
	s.bytes += len(m.Payload)
	if m.discarded {
		s.discarded++
	}
	lag := m.received.Sub(m.Sent)
	s.lagSum += lag
	s.lagMax = max(s.lagMax, lag)
}

// lag returns the average time that messages took to arrive.
func (s feedStats) lag() time.Duration {
	return s.lagSum / time.Duration(max(s.messages, 1))
}

func (s feedStats) String() string {
	return fmt.Sprintf("%d messages/min, %.1f MB/min, %d discard flags, %d invalid, sender lag avg %s max %s",
		s.messages, megabytes(s.bytes), s.discarded, s.invalid, s.lag().Round(time.Millisecond), s.lagMax.Round(time.Millisecond))
}

// feedStatus is the part of the health report about one feed.
type feedStatus struct {
	// These are the recorder's start time before the first message and save.
	lastMessage time.Time
	lastSave    time.Time

	flows       int           // receiving now
	lag         time.Duration // average over the last full minute
	saves       int
	recent      []string // the last few files saved, most recent first
	discarded   int
	failures    int
	lastFailure string
}

func (f *feedRecorder) addFlows(n int) {
	f.statsMu.Lock()
	defer f.statsMu.Unlock()
	f.status.flows += n
}

// recordSave notes the result of trying to save a file.
func (f *feedRecorder) recordSave(path string, err error) {
	const maxRecent = 4
	f.statsMu.Lock()
	defer f.statsMu.Unlock()

	now := time.Now()
	at := now.UTC().Format(time.RFC3339)
	if err != nil {
		f.status.failures++
		f.status.lastFailure = fmt.Sprintf("%s %s: %v", at, path, err)
		return
	}
	f.status.saves++
	f.status.lastSave = now
	f.status.recent = slices.Insert(f.status.recent, 0, at+" "+path)
	f.status.recent = f.status.recent[:min(maxRecent, len(f.status.recent))]
}

// healthState says how well a feed or the recorder is doing, from best to worst.
type healthState int

const (
	healthOK       healthState = iota
	healthStrained             // working, but close to not keeping up
	healthStale                // messages aren't arriving or files aren't being saved
)

func (h healthState) String() string { return [...]string{"ok", "strained", "stale"}[h] }

// writeStatus reports the feed's activity and returns its state.
func (f *feedRecorder) writeStatus(w io.Writer, interval time.Duration) healthState {
	f.statsMu.Lock()
	defer f.statsMu.Unlock()

	st := f.status
	ago := func(t time.Time) time.Duration { return time.Since(t).Round(time.Second) }
	state := healthOK
	if ago(st.lastMessage) > overdueAfter || ago(st.lastSave) > interval+overdueAfter {
		state = healthStale
	} else if st.lag > maxLag {
		state = healthStrained
	}
	text := state.String()
	if state != healthOK {
		text = strings.ToUpper(text)
	}
	lastSave := "no saves yet"
	if st.saves > 0 {
		lastSave = fmt.Sprintf("last save %s ago", ago(st.lastSave))
	}
	fmt.Fprintf(w, "%s: %s, last message %s ago, lag %s, %s (%d flows, %d saves, %d failures, %d discard flags)\n",
		f.feed.Name, text, ago(st.lastMessage), st.lag.Round(100*time.Millisecond), lastSave, st.flows, st.saves, st.failures, st.discarded)
	for _, s := range st.recent {
		fmt.Fprintf(w, "  %s\n", s)
	}
	if st.failures > 0 {
		fmt.Fprintf(w, "  last failure %s\n", st.lastFailure)
	}
	return state
}

// ServeHTTP reports the recorder's health as plain text, in the same form as
// wxscrape does.
func (r *recorder) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	var body strings.Builder
	state := healthOK
	for _, f := range r.feeds {
		state = max(state, f.writeStatus(&body, r.interval))
	}
	if cores, ok := r.cpu.cores(); ok && r.cpuLimit > 0 && cores > maxCPU*r.cpuLimit {
		state = max(state, healthStrained)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "status: %s\nuptime: %s\nCPU: %s\n%smemory: %s, %d unsaved files\n", state,
		time.Since(r.start).Round(time.Second), r.cpu.describe(r.cpuLimit), body.String(), memoryUse(), len(r.unsaved))
}

// serveHTTP starts the servers for the health report and for profiling. It
// fails if another swimscrape is running, which would take some of the messages.
func serveHTTP(r *recorder) error {
	health := http.NewServeMux()
	health.Handle("/health", r)
	profile := http.NewServeMux()
	profile.HandleFunc("/debug/pprof/", pprof.Index)
	profile.HandleFunc("/debug/pprof/profile", pprof.Profile)

	for addr, mux := range map[string]*http.ServeMux{healthAddress: health, pprofAddress: profile} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return err
		}
		go http.Serve(l, mux)
	}
	return nil
}

// saveToDirectory returns a function that saves files in a local directory,
// unless less than minFree bytes are free on its disk.
func saveToDirectory(dir string, minFree uint64) saveFunc {
	return func(_ context.Context, path string, data []byte) error {
		path = filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(dir, &st); err != nil {
			return err
		}
		if free := uint64(st.Bavail) * uint64(st.Bsize); free < minFree {
			return fmt.Errorf("only %.1f GB free", float64(free)/(1<<30))
		}

		// A file with the final name is always complete.
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return err
		}
		return os.Rename(tmp, path)
	}
}

// saveToBucket returns a function that saves files in a GCS bucket, with the
// credentials in VICE_GCS_CREDENTIALS.
func saveToBucket(name, prefix string) (saveFunc, error) {
	creds := os.Getenv("VICE_GCS_CREDENTIALS")
	if creds == "" {
		return nil, errors.New("VICE_GCS_CREDENTIALS is not set; use -out to write to a local directory")
	}
	client, err := storage.NewClient(context.Background(), option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(creds)))
	if err != nil {
		return nil, err
	}
	bucket := client.Bucket(name)

	return func(ctx context.Context, file string, data []byte) error {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		w := bucket.Object(path.Join(prefix, file)).If(storage.Conditions{DoesNotExist: true}).NewWriter(ctx)
		w.ChunkSize = 0 // Send the data directly, rather than copying it to a 16 MB buffer first.
		_, err := w.Write(data)
		if err = errors.Join(err, w.Close()); err == nil {
			return nil
		}
		// An earlier try can have saved the file even though it returned an error.
		var apiErr *googleapi.Error
		if errors.As(err, &apiErr) && apiErr.Code == http.StatusPreconditionFailed {
			return nil
		}
		return err
	}, nil
}
