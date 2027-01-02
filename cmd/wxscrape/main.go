// cmd/wxscrape/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mmp/vice/util"

	"cloud.google.com/go/storage"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

const bucketName = "vice-wx"

func main() {
	since := flag.String("since", "", "metarbackfill: the earliest day to backfill, as YYYY-MM-DD; "+
		"the default is the first day of the METAR archive")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: wxscrape [metar|precip|tfrs]...\n"+
			"       wxscrape [-since YYYY-MM-DD] metarbackfill\n")
	}
	flag.Parse()
	args := flag.Args()

	ctx := context.Background()

	if len(args) == 1 && args[0] == "metarbackfill" {
		if err := backfillMETAR(ctx, openBucket(ctx), *since); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		return
	}

	var metar, precip, tfrs bool
	if len(args) == 0 {
		metar, precip, tfrs = true, true, true
	} else {
		for _, a := range args {
			switch strings.ToLower(a) {
			case "metar":
				metar = true
			case "precip":
				precip = true
			case "tfrs":
				tfrs = true
			default:
				flag.Usage()
				os.Exit(1)
			}
		}
	}

	bucket := openBucket(ctx)

	runCtx, stopSignals := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	h := &health{start: time.Now()}

	if metar {
		// Registers its sources once it has looked them up.
		go fetchMETAR(runCtx, bucket, h.add("METAR", metarOverdue, nil))
	}
	var precipBatcher *precipBatcher
	if precip {
		// Registers a source per facility and starts a goroutine for each,
		// then returns.
		precipBatcher = fetchPRECIP(runCtx, bucket, h)
	}
	if tfrs {
		// Only newly-issued TFRs are uploaded, so there is no cadence to
		// hold the scraper to here.
		go fetchTFRs(runCtx, bucket, h.add("TFR", 0, nil))
	}

	// Only once every category has been registered, so that the handler
	// never races with h.add.
	launchHTTPServer(h)

	<-runCtx.Done()
	LogInfo("Caught shutdown signal; flushing pending uploads")
	if precipBatcher != nil {
		precipBatcher.stop()
	}
}

// openBucket opens the weather bucket with the credentials in
// VICE_GCS_CREDENTIALS (unless STORAGE_EMULATOR_HOST is set), exiting if it can't.
func openBucket(ctx context.Context) *storage.BucketHandle {
	var opts []option.ClientOption
	if os.Getenv("STORAGE_EMULATOR_HOST") == "" {
		credsJSON := os.Getenv("VICE_GCS_CREDENTIALS")
		if credsJSON == "" {
			fmt.Fprintf(os.Stderr, "VICE_GCS_CREDENTIALS environment variable not set\n")
			os.Exit(1)
		}
		opts = append(opts, option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(credsJSON)))
	}

	client, err := storage.NewClient(ctx, opts...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	return client.Bucket(bucketName)
}

func LogInfo(msg string, args ...any) {
	log.Printf("INFO "+msg, args...)
}

func LogError(msg string, args ...any) {
	log.Printf("ERROR "+msg, args...)
}

func listExisting(ctx context.Context, bucket *storage.BucketHandle, base string) map[string]any {
	m := make(map[string]any)

	// See what has been archived already
	query := storage.Query{
		Projection: storage.ProjectionNoACL,
		Prefix:     base,
	}
	LogInfo("Archiver: listing existing objects in %q", query.Prefix)

	it := bucket.Objects(ctx, &query)
	var sz int64
	for {
		if obj, err := it.Next(); err == iterator.Done {
			break
		} else if err != nil {
			LogError("%v", err)
			break
		} else {
			sz += obj.Size
			m[obj.Name] = obj.Size
		}
	}

	LogInfo("Found %d objects in %q, %s", len(m), query.Prefix, util.ByteCount(sz))

	return m
}

type Status int

const (
	StatusSuccess Status = iota
	StatusNoData
	StatusTransientFailure
)

// doWithBackoff retries f until it stops reporting a transient failure,
// returning whether it got that far. A source with nothing to give is not
// retried: a station that has stopped publishing--because its airport was
// re-identified, say--would otherwise burn the entire backoff every cycle.
func doWithBackoff(f func() Status) bool {
	backoff := 5 * time.Second
	for range 7 {
		switch f() {
		case StatusSuccess, StatusNoData:
			return true

		case StatusTransientFailure:
			time.Sleep(backoff)
			backoff *= 2
		}
	}
	return false // unsuccessful after multiple retries
}

// The largest ARTCC radar images take the longest to come back; METAR
// responses are small.
var httpClient = &http.Client{Timeout: 60 * time.Second}

func downloadToGCS(ctx context.Context, bucket *storage.BucketHandle, url, objpath string) Status {
	resp, err := httpClient.Get(url)
	if err != nil {
		LogError("%s: %v", url, err)
		return StatusTransientFailure
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		return StatusNoData
	}
	if resp.StatusCode != http.StatusOK {
		LogError("%s: HTTP status code %d", url, resp.StatusCode)
		return StatusTransientFailure
	}

	objw := bucket.Object(objpath).NewWriter(ctx)

	_, err = io.Copy(objw, resp.Body)
	if err != nil {
		LogError("%s: %v", objpath, err)
		return StatusTransientFailure
	}

	if err := objw.Close(); err != nil {
		LogError("%s: %v", objpath, err)
		return StatusTransientFailure
	}

	return StatusSuccess
}

func fetchTFRs(ctx context.Context, bucket *storage.BucketHandle, c *category) {
	existing := listExisting(ctx, bucket, "scrape/tfrs")

	tick := time.Tick(time.Hour)

	for {
		doWithBackoff(func() Status {
			// Fetch the list of TFRs
			resp, err := http.Get("https://tfr.faa.gov/tfrapi/exportTfrList")
			if err != nil {
				LogError("Error fetching TFR list: %v", err)
				return StatusTransientFailure
			}
			defer resp.Body.Close()

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				LogError("Error reading TFR list response: %v", err)
				return StatusTransientFailure
			}

			// Parse JSON response
			var tfrList []struct {
				NotamID string `json:"notam_id"`
			}
			if err := json.Unmarshal(body, &tfrList); err != nil {
				LogError("Error parsing TFR list JSON: %v", err)
				return StatusTransientFailure
			}

			LogInfo("Found %d TFRs", len(tfrList))

			// Process each TFR
			for _, tfr := range tfrList {
				// Sanitize notam_id for use as filename
				safeID := strings.ReplaceAll(tfr.NotamID, "/", "_")
				safeID = strings.ReplaceAll(safeID, "\\", "_")
				safeID = strings.ReplaceAll(safeID, ":", "_")
				path := filepath.Join("scrape", "tfrs", safeID+".xml")

				// Check if already downloaded
				if _, ok := existing[path]; ok {
					LogInfo("TFR %s already downloaded", tfr.NotamID)
					continue
				}

				// Download the TFR
				url := fmt.Sprintf("https://tfr.faa.gov/download/detail_%s.xml", safeID)
				if downloadToGCS(ctx, bucket, url, path) != StatusSuccess {
					c.recordFailure("Failed to download TFR %s", tfr.NotamID)
				} else {
					LogInfo("Downloaded TFR %s", tfr.NotamID)
					c.recordUpload(path)
					existing[path] = 0
				}

				// Small delay between downloads
				time.Sleep(time.Second)
			}

			return StatusSuccess
		})

		<-tick
	}
}

// Ports for the two HTTP servers. Only healthPort is reachable from outside
// GCE, via the "wxscrape-health" firewall rule; profiling stays on the
// private port and is reached through an ssh tunnel.
const (
	pprofPort  = 8002
	healthPort = 8003
)

const nRecentUploads = 8

type uploadRecord struct {
	when time.Time
	path string
}

// category records the scraper's progress for one class of scraped object.
// Freshness is measured per source--an airport, a facility--rather than from
// the last upload of any kind: METAR in particular refetches each airport
// only every 20 hours and works through the ones that come due back-to-back,
// so it is silent for most of the day by design.
type category struct {
	name string
	// overdueAfter is the longest a source may go between successful
	// fetches; zero for a category whose fetches are event-driven and have
	// no schedule to hold them to.
	overdueAfter time.Duration
	// sources in the order they were registered, so that the status text
	// names the same laggard from one request to the next.
	sources []string

	mu              sync.Mutex
	added           map[string]time.Time // when each source added after registration was added
	uploads         int
	recent          []uploadRecord       // most recent first
	fetched         map[string]time.Time // last successful fetch; zero if not yet fetched
	failures        int
	lastFailure     time.Time
	lastFailureText string
}

func (c *category) recordUpload(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.uploads++
	c.recent = slices.Insert(c.recent, 0, uploadRecord{when: time.Now(), path: path})
	if len(c.recent) > nRecentUploads {
		c.recent = c.recent[:nRecentUploads]
	}
}

// setSources replaces the category's sources. One that it didn't have
// before is measured from now, so that it isn't reported stale before it has
// had a chance to be fetched.
func (c *category) setSources(sources []string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.added == nil {
		c.added = make(map[string]time.Time)
	}
	old := make(map[string]bool)
	for _, src := range c.sources {
		old[src] = true
	}
	for _, src := range sources {
		if !old[src] {
			c.added[src] = time.Now()
		}
	}
	c.sources = sources
}

// markFetched notes that source was fetched successfully, whether or not
// that fetch had anything to upload.
func (c *category) markFetched(source string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.fetched[source] = time.Now()
}

// sinceFetch returns how long it has been since source was last fetched
// successfully, and whether it has ever been fetched at all.
func (c *category) sinceFetch(source string) (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.fetched[source]
	if !ok {
		return 0, false
	}
	return time.Since(t), true
}

// recordFailure notes that the scraper gave up on a fetch after exhausting
// its retries, logging it as well.
func (c *category) recordFailure(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	LogError("%s", msg)

	c.mu.Lock()
	defer c.mu.Unlock()

	c.failures++
	c.lastFailure = time.Now()
	c.lastFailureText = msg
}

// oldestFetch returns the source that has gone longest without a successful
// fetch and how long that has been, measuring a source not yet fetched from
// start, or from when it was added, so that a freshly-started scraper is not
// immediately reported as stale. The source is "" for a category that tracks
// no sources. The caller must hold c.mu.
func (c *category) oldestFetch(start time.Time) (string, time.Duration) {
	var oldest string
	var since time.Time
	for _, src := range c.sources {
		t := c.fetched[src]
		if t.IsZero() {
			t = start
			if a := c.added[src]; a.After(t) {
				t = a
			}
		}
		if oldest == "" || t.Before(since) {
			oldest, since = src, t
		}
	}
	if oldest == "" {
		return "", 0
	}
	return oldest, time.Since(since)
}

// writeStatus reports the category's activity and returns whether its
// sources are still being fetched on schedule.
func (c *category) writeStatus(w io.Writer, start time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	src, age := c.oldestFetch(start)
	if src == "" && c.overdueAfter != 0 {
		// A category with a schedule but nothing to fetch, as METAR is
		// before it has stations, is as late as a source never fetched.
		age = time.Since(start)
	}
	ok := c.overdueAfter == 0 || age <= c.overdueAfter

	state := "ok"
	if !ok {
		state = "STALE"
	}
	fmt.Fprintf(w, "%s: %s", c.name, state)
	if len(c.recent) > 0 {
		fmt.Fprintf(w, ", last upload %s ago", time.Since(c.recent[0].when).Round(time.Second))
	} else {
		fmt.Fprintf(w, ", no uploads yet")
	}
	if src != "" {
		fmt.Fprintf(w, ", oldest fetch %s %s ago", src, age.Round(time.Second))
	} else if c.overdueAfter != 0 {
		fmt.Fprintf(w, ", nothing to fetch for %s", age.Round(time.Second))
	}
	if !ok {
		fmt.Fprintf(w, ", expected within %s", c.overdueAfter)
	}
	fmt.Fprintf(w, " (%d uploads, %d failures)\n", c.uploads, c.failures)

	for _, u := range c.recent {
		fmt.Fprintf(w, "  %s %s\n", u.when.UTC().Format(time.RFC3339), u.path)
	}
	if c.failures > 0 {
		fmt.Fprintf(w, "  last failure %s ago: %s\n", time.Since(c.lastFailure).Round(time.Second),
			c.lastFailureText)
	}

	return ok
}

// health serves a plain-text summary of what the scraper has uploaded
// recently, for monitoring from outside.
type health struct {
	start time.Time
	cats  []*category
}

// add registers a category of scraped object. sources names the individual
// things the scraper refetches--airports, facilities--each of which is
// expected to be fetched again within overdueAfter; pass none for a category
// whose fetches are event-driven.
func (h *health) add(name string, overdueAfter time.Duration, sources []string) *category {
	c := &category{
		name:         name,
		overdueAfter: overdueAfter,
		sources:      sources,
		fetched:      make(map[string]time.Time),
	}
	h.cats = append(h.cats, c)
	return c
}

func (h *health) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body strings.Builder
	ok := true
	for _, c := range h.cats {
		ok = c.writeStatus(&body, h.start) && ok
	}

	status := "ok"
	if !ok {
		status = "stale"
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "status: %s\nuptime: %s\n", status, time.Since(h.start).Round(time.Second))
	io.WriteString(w, body.String())
}

func launchHTTPServer(h *health) {
	mux := http.NewServeMux()

	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	serve(pprofPort, mux)

	healthMux := http.NewServeMux()
	healthMux.Handle("/health", h)
	serve(healthPort, healthMux)
}

func serve(port int, mux *http.ServeMux) {
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Unable to start HTTP server on port %d: %v", port, err)
		os.Exit(1)
	}

	LogInfo("Launching HTTP server on port %d", port)
	go http.Serve(listener, mux)
}
