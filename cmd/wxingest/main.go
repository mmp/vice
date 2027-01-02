// cmd/wxingest/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
	"golang.org/x/sync/errgroup"
)

var dryRun = flag.Bool("dryrun", false, "Don't upload to GCS or archive local files")
var nWorkers = flag.Int("nworkers", 32, "Number of worker goroutines for concurrent uploads")
var profile = flag.Bool("profile", false, "Profile CPU/heap usage")
var hrrrQuick = flag.Bool("hrrrquick", false, "Fast-path HRRR run, no upload")
var localOutput = flag.String("local-output", "", "Write output to local directory instead of GCS (for testing)")
var singleTime = flag.String("single-time", "", "Process only a single timestamp (format: 2006-01-02T15:04:05Z)")
var since = flag.String("since", "", "Earliest UTC date of weather data to ingest (format: 2006-01-02); defaults to one year before the run started")
var manifestsOnly = flag.Bool("manifests-only", false, "Regenerate manifests without processing scraped data")
var verify = flag.Bool("verify", false, "repackradar: verify repacked zips against archive/WX/ instead of writing them")
var facilitiesFile = flag.String("facilities", "facilities.json", "`file` with the facility list written by \"viceserver -wxfacilities\"; used by atmos ingest")

// taskIndex and taskCount identify this process's shard when running as a
// multi-task Cloud Run job; they are 0 and 1 otherwise.
var taskIndex, taskCount = cloudRunTask()

func cloudRunTask() (int, int) {
	idx, err1 := strconv.Atoi(os.Getenv("CLOUD_RUN_TASK_INDEX"))
	count, err2 := strconv.Atoi(os.Getenv("CLOUD_RUN_TASK_COUNT"))
	if err1 != nil || err2 != nil || count < 1 {
		return 0, 1
	}
	return idx, count
}

// inCloudRunJob reports whether we are running as a Cloud Run job; if so,
// manifest generation is deferred to a separate -manifests-only execution
// after all of the job's tasks have completed.
func inCloudRunJob() bool { return os.Getenv("CLOUD_RUN_JOB") != "" }

// shardOwns reports whether this process is responsible for the given work
// item; work is partitioned by hash across Cloud Run job tasks.
func shardOwns(key string) bool {
	if taskCount == 1 {
		return true
	}
	h := fnv.New32a()
	io.WriteString(h, key)
	return int(h.Sum32())%taskCount == taskIndex
}

// Cleanup coordination for signal handlers
var (
	cleanupFuncs []func()
	cleanupMu    sync.Mutex
	exitOnce     sync.Once
)

func registerCleanup(f func()) {
	cleanupMu.Lock()
	defer cleanupMu.Unlock()
	cleanupFuncs = append(cleanupFuncs, f)
}

func runAllCleanups() {
	cleanupMu.Lock()
	defer cleanupMu.Unlock()
	for _, f := range cleanupFuncs {
		f()
	}
}

func setupSignalHandler() {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-sigCh
		LogInfo("Caught signal, cleaning up...")
		runAllCleanups()
		LogInfo("Cleanup complete, exiting")
		exitOnce.Do(func() { os.Exit(0) })
	}()
}

func main() {
	if inCloudRunJob() {
		log.SetFlags(0) // Cloud Logging timestamps its entries.
	}

	// run's error is reported by exit status as well as in the log: the
	// Cloud Run pipeline in cloudrun/run.sh runs the stages in dependency
	// order and must stop rather than build on incomplete data.
	if err := run(); err != nil {
		LogError("%v", err)
		os.Exit(1)
	}
}

func run() error {
	initZstdEncoders()

	const bucketName = "vice-wx"

	flag.Parse()

	usage := func() {
		fmt.Fprintf(os.Stderr, "usage: wxingest [flags] [metar|precip|atmos|atmosseries|tfr|repackradar]...\nwhere [flags] may be:\n")
		flag.PrintDefaults()
		os.Exit(1)
	}

	db.InitDB()

	cutoff, err := ingestCutoff(time.Now(), *since)
	if err != nil {
		return err
	}
	LogInfo("Ingesting weather data since %s", cutoff.Format(time.DateOnly))

	setupSignalHandler()

	if *profile {
		prof, err := util.CreateProfiler("wxingest.cpu.prof", "wxingest.heap.prof")
		if err != nil {
			panic(err)
		}
		defer prof.Cleanup()
		registerCleanup(prof.Cleanup)
	}

	gcsBackend, err := MakeGCSBackend(bucketName)
	if err != nil {
		LogFatal("%v", err)
	}

	var sb StorageBackend
	var localBackend *LocalBackend

	if *localOutput != "" {
		// Use local backend for writes, GCS for reads (to get METAR/precip times)
		localBackend, err = MakeLocalBackend(*localOutput, gcsBackend)
		if err != nil {
			LogFatal("%v", err)
		}
		sb = localBackend
		LogInfo("Using local output directory: %s", *localOutput)
	} else {
		sb = gcsBackend
		if *dryRun {
			sb = &DryRunBackend{g: sb}
		}
		// Wrap with tracking backend to track bytes uploaded/downloaded
		sb = NewTrackingBackend(sb)
	}
	defer sb.Close()

	if !inCloudRunJob() {
		launchHTTPServer()
	}

	var eg errgroup.Group
	if len(flag.Args()) == 0 {
		eg.Go(func() error { return ingestMETAR(sb, cutoff) })
		eg.Go(func() error { return ingestPrecip(sb, cutoff) })
		eg.Go(func() error { return ingestHRRR(sb, cutoff) })
		eg.Go(func() error { return ingestTFRs(sb, cutoff) })
	} else {
		for _, a := range flag.Args() {
			switch strings.ToLower(a) {
			case "metar":
				eg.Go(func() error { return ingestMETAR(sb, cutoff) })
			case "precip":
				eg.Go(func() error { return ingestPrecip(sb, cutoff) })
			case "atmos":
				eg.Go(func() error { return ingestHRRR(sb, cutoff) })
			case "atmosseries":
				eg.Go(func() error { return rollupAtmosSeries(sb, cutoff) })
			case "tfr", "tfrs":
				eg.Go(func() error { return ingestTFRs(sb, cutoff) })
			case "repackradar":
				eg.Go(func() error { return repackRadar(sb, *verify) })
			default:
				usage()
			}
		}
	}

	ingestErr := eg.Wait()

	// Report the total bytes transferred
	if localBackend != nil {
		localBackend.ReportStats()
	} else if tb, ok := sb.(*TrackingBackend); ok {
		tb.ReportStats()
	}

	// Report GCS Class A operations
	if gcb, ok := gcsBackend.(*GCSBackend); ok {
		gcb.ReportClassAOperations()
	}

	return ingestErr
}

// ingestCutoff returns the earliest UTC timestamp to ingest: the parsed
// -since date if given, or midnight UTC one year before now.
func ingestCutoff(now time.Time, sinceFlag string) (time.Time, error) {
	if sinceFlag == "" {
		return now.UTC().AddDate(-1, 0, 0).Truncate(24 * time.Hour), nil
	}
	t, err := time.Parse(time.DateOnly, sinceFlag)
	if err != nil {
		return time.Time{}, fmt.Errorf("-since %q: %w", sinceFlag, err)
	}
	return t.UTC(), nil
}

// listFrom lists objects under prefix whose names are at or after since
// formatted as RFC3339 UTC. When since is zero, all objects under prefix are
// listed.
func listFrom(sb StorageBackend, prefix string, since time.Time) (map[string]int64, error) {
	return listRange(sb, prefix, since, time.Time{})
}

// listRange lists objects under prefix whose names fall in [since, until)
// formatted as RFC3339 UTC. Zero bounds are left open.
func listRange(sb StorageBackend, prefix string, since, until time.Time) (map[string]int64, error) {
	var startOffset, endOffset string
	if !since.IsZero() {
		startOffset = prefix + since.UTC().Format(time.RFC3339)
	}
	if !until.IsZero() {
		endOffset = prefix + until.UTC().Format(time.RFC3339)
	}
	return sb.ListRange(prefix, startOffset, endOffset)
}

func LogInfo(msg string, args ...any) {
	logMessage("INFO", msg, args...)
}

func LogError(msg string, args ...any) {
	logMessage("ERROR", msg, args...)
}

func LogFatal(msg string, args ...any) {
	logMessage("CRITICAL", msg, args...)
	os.Exit(1)
}

// logMessage logs a message at the given severity, which must be one that
// Cloud Logging recognizes. Cloud Logging doesn't look for a severity in
// plain text, so a job's errors would otherwise be indistinguishable from the
// rest of its output in the console.
func logMessage(severity, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if inCloudRunJob() {
		log.Print(cloudLogEntry(severity, msg))
	} else {
		log.Printf("%s %s", severity, msg)
	}
}

// cloudLogEntry returns the single line of JSON that Cloud Logging turns into
// an entry with the given severity and message.
func cloudLogEntry(severity, msg string) string {
	b, err := json.Marshal(struct {
		Severity string `json:"severity"`
		Message  string `json:"message"`
	}{severity, msg})
	if err != nil { // Not expected: encoding strings doesn't fail.
		return msg
	}
	return string(b)
}

func retry(attempts int, sleep time.Duration, fn func() error) error {
	var err error
	for range attempts {
		if err = fn(); err == nil {
			return nil
		}
		LogError("retryable error (will retry in %s): %v", sleep, err)
		time.Sleep(sleep)
		sleep *= 2
	}
	return err
}

// readWithRetry reads an object from storage, retrying transient I/O errors.
func readWithRetry(sb StorageBackend, path string) ([]byte, error) {
	var b []byte
	err := retry(3, 5*time.Second, func() error {
		r, err := sb.OpenRead(path)
		if err != nil {
			return err
		}
		defer r.Close()
		b, err = io.ReadAll(r)
		return err
	})
	return b, err
}

// storeObjectLocal writes a msgpack+zstd encoded object to a local file.
// Used as a fallback when GCS uploads fail.
func storeObjectLocal(localPath string, object any) error {
	b, err := encodeObject(object)
	if err != nil {
		return err
	}
	return os.WriteFile(localPath, b, 0644)
}

// storeManifest uploads a manifest, retrying on failure and finally falling
// back to saving it in a local file that can be uploaded manually.
func storeManifest(sb StorageBackend, manifest *wx.Manifest, objPath, localFile string) error {
	raw := manifest.RawManifest()
	var n int64
	err := retry(3, 10*time.Second, func() error {
		var err error
		n, err = sb.StoreObject(objPath, raw)
		return err
	})
	if err != nil {
		if localErr := storeObjectLocal(localFile, raw); localErr != nil {
			LogError("MANIFEST WRITE FAILED for %s and local save also failed: upload: %v, local: %v", objPath, err, localErr)
		} else {
			LogError("MANIFEST WRITE FAILED for %s: %v -- saved to %s; upload to gs://vice-wx/%s", objPath, err, localFile, objPath)
		}
		return err
	}

	LogInfo("Stored %d items in %s (%s)", manifest.TotalEntries(), objPath, util.ByteCount(n))
	return nil
}

func launchHTTPServer() {
	mux := http.NewServeMux()

	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	if listener, err := net.Listen("tcp", ":8002"); err == nil {
		LogInfo("Launching HTTP server on port 8002")
		go http.Serve(listener, mux)
	} else {
		fmt.Fprintf(os.Stderr, "Unable to start HTTP server: %v", err)
	}
}
