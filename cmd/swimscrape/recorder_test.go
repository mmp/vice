// cmd/swimscrape/recorder_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mmp/vice/swim"
)

var testTime = time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC)

func testFeeds(t *testing.T, names ...string) []*swim.Feed {
	var feeds []*swim.Feed
	for _, n := range names {
		f, ok := swim.FeedByName(n)
		if !ok {
			t.Fatalf("no feed %q", n)
		}
		feeds = append(feeds, f)
	}
	return feeds
}

func testMessage() receivedMessage {
	now := time.Now()
	return receivedMessage{Message: swim.Message{Sent: now, Destination: "FD", Payload: "<a>1</a>"}, received: now}
}

func countRecords(t *testing.T, data []byte) int {
	n := 0
	if err := swim.Decode(data, func(swim.Record) error { n++; return nil }); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFileTimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(4 * time.Minute) // the fake clock starts at midnight
		got := make(map[string]int)
		save := func(_ context.Context, path string, data []byte) error {
			got[path] = countRecords(t, data)
			return nil
		}
		r := startRecorder(testFeeds(t, "FDPS", "TFDM"), save, 10*time.Minute, 0)
		// TFDM's files end at 5, 15, and 25 minutes past the hour. FDPS has no
		// messages, so it has no files.
		for range 14 {
			r.feeds[1].add(testMessage())
			time.Sleep(time.Minute)
		}
		if err := r.stop(); err != nil {
			t.Error(err)
		}
		want := map[string]int{
			"tfdm/2000-01-01T00:04:00Z.swim": 1,
			"tfdm/2000-01-01T00:05:00Z.swim": 10,
			"tfdm/2000-01-01T00:15:00Z.swim": 3,
		}
		total := 0
		for path, n := range got {
			total += n
			if _, ok := want[path]; !ok {
				t.Errorf("unexpected file %s", path)
			}
		}
		if len(got) != len(want) || total != 14 {
			t.Errorf("got %v, want %v", got, want)
		}
	})
}

func TestFileStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		for _, c := range []struct{ due, want time.Time }{
			{now.Add(time.Millisecond), now.Add(time.Millisecond)}, // the timer fired early
			{now, now},
			{now.Add(-time.Hour), now}, // saving was blocked
		} {
			f := &feedRecorder{feed: testFeeds(t, "TFDM")[0]}
			if f.nextFile(make(chan struct{}, 1), c.due); !f.start.Equal(c.want) {
				t.Errorf("due %s: start %s, want %s", c.due, f.start, c.want)
			}
		}
	})
}

func TestSaveIsRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tries, saved := 0, 0
		save := func(_ context.Context, _ string, data []byte) error {
			if tries++; tries <= 5 {
				return errors.New("not working")
			}
			saved += countRecords(t, data)
			return nil
		}
		r := startRecorder(testFeeds(t, "TFDM"), save, time.Minute, 0)
		for range 10 {
			r.feeds[0].add(testMessage())
			time.Sleep(time.Minute)
		}
		if err := r.stop(); err != nil {
			t.Error(err)
		}
		if saved != 10 {
			t.Errorf("saved %d messages, want 10", saved)
		}
	})
}

func TestUnsavedFilesAreLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &feedRecorder{feed: testFeeds(t, "TFDM")[0]}
		unsaved := make(chan struct{}, 1)
		f.nextFile(unsaved, time.Now())

		done := false
		go func() {
			f.nextFile(unsaved, time.Now())
			done = true
		}()
		synctest.Wait()
		if done || f.mu.TryLock() {
			t.Fatal("messages can be added when there are too many unsaved files")
		}
		<-unsaved
		synctest.Wait()
		if !done {
			t.Error("still waiting after a file was saved")
		}
	})
}

func TestHealth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var broken atomic.Bool
		save := func(context.Context, string, []byte) error {
			if broken.Load() {
				return errors.New("not working")
			}
			return nil
		}
		r := startRecorder(testFeeds(t, "TFDM"), save, 15*time.Minute, 0)
		receive := func(minutes int) {
			for range minutes {
				r.feeds[0].add(testMessage())
				time.Sleep(time.Minute)
			}
		}
		expect := func(status, text string) {
			t.Helper()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, nil)
			if s := w.Body.String(); !strings.HasPrefix(s, "status: "+status+"\n") || !strings.Contains(s, text) {
				t.Errorf("want status %s and %q, got\n%s", status, text, s)
			}
		}

		expect("ok", "no saves yet")
		receive(40)
		expect("ok", "2 saves, 0 failures")
		time.Sleep(6 * time.Minute)
		expect("stale", "TFDM: STALE")

		receive(1)
		expect("ok", "TFDM: ok")
		broken.Store(true)
		receive(30)
		expect("stale", "not working")
		broken.Store(false)
		receive(2)
		expect("ok", "TFDM: ok")
		if err := r.stop(); err != nil {
			t.Error(err)
		}
	})
}

func TestStrained(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		save := func(context.Context, string, []byte) error { return nil }
		r := startRecorder(testFeeds(t, "TFDM"), save, 15*time.Minute, 0.5)
		expect := func(status, text string) {
			t.Helper()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, nil)
			if s := w.Body.String(); !strings.HasPrefix(s, "status: "+status+"\n") || !strings.Contains(s, text) {
				t.Errorf("want status %s and %q, got\n%s", status, text, s)
			}
		}
		receive := func(lag time.Duration) {
			m := testMessage()
			m.Sent = m.Sent.Add(-lag)
			r.feeds[0].add(m)
			time.Sleep(time.Minute)
		}

		time.Sleep(time.Second)
		receive(100 * time.Millisecond)
		expect("ok", "lag 100ms")
		receive(20 * time.Second)
		expect("strained", "TFDM: STRAINED")
		receive(0)
		expect("ok", "TFDM: ok")

		// Replace the measurements, which are of the machine running the test.
		setCores := func(cores float64) {
			r.cpu.mu.Lock()
			r.cpu.samples = nil
			r.cpu.mu.Unlock()
			for i := range 30 {
				d := time.Duration(i) * time.Minute
				r.cpu.add(cpuSample{when: testTime.Add(d), busy: time.Duration(cores * float64(d))})
			}
		}
		setCores(0.4)
		expect("ok", "CPU: 80% of limit (0.40 of 0.50 cores)")
		setCores(0.48)
		expect("strained", "CPU: 96% of limit")
		if n := len(r.cpu.samples); n != 11 {
			t.Errorf("%d samples, want 11", n)
		}
		if err := r.stop(); err != nil {
			t.Error(err)
		}
	})
}

func TestParseBusyTime(t *testing.T) {
	busy, ok := parseBusyTime("cpu  68200 100 13100 246200 3700 5 7900 34 0 0\ncpu0 1 2 3\n")
	if want := 893050 * time.Millisecond; !ok || busy != want {
		t.Errorf("got %s, %v; want %s", busy, ok, want)
	}
	if _, ok := parseBusyTime("intr 5"); ok {
		t.Error("no error for bad input")
	}
}

func TestKeepReceiving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feed := &feedRecorder{}
		flows := func() int {
			feed.statsMu.Lock()
			defer feed.statsMu.Unlock()
			return feed.status.flows
		}
		var starts, stops atomic.Int32
		ended := make(chan struct{})
		start := func() (*flow, error) {
			if n := starts.Add(1); n == 1 || n == 3 {
				return nil, errors.New("not working")
			}
			return &flow{ended: ended, stop: func() { stops.Add(1) }}, nil
		}
		check := func(wantStarts, wantStops int32, wantFlows int) {
			t.Helper()
			synctest.Wait()
			if starts.Load() != wantStarts || stops.Load() != wantStops || flows() != wantFlows {
				t.Fatalf("%d starts, %d stops, %d flows; want %d, %d, %d",
					starts.Load(), stops.Load(), flows(), wantStarts, wantStops, wantFlows)
			}
		}

		ctx, cancel := context.WithCancel(t.Context())
		go keepReceiving(ctx, "test", feed, start)
		check(1, 0, 0)
		time.Sleep(flowRestartDelay)
		check(2, 0, 1)
		time.Sleep(time.Hour)
		check(2, 0, 1)
		ended <- struct{}{}
		check(2, 1, 0)
		time.Sleep(2 * flowRestartDelay)
		check(4, 1, 1)
		cancel()
		check(4, 2, 0)
	})
}

func TestStopGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		save := func(context.Context, string, []byte) error { return errors.New("not working") }
		r := startRecorder(testFeeds(t, "TFDM"), save, time.Hour, 0)
		r.feeds[0].add(testMessage())
		start := time.Now()
		if err := r.stop(); err == nil {
			t.Error("no error for the lost file")
		}
		if d := time.Since(start); d > saveTimeout {
			t.Errorf("stopping took %s", d)
		}
	})
}

func TestSaveToDirectory(t *testing.T) {
	dir := t.TempDir()
	const path = "fdps/2026-12-22T17:00:00Z.swim"
	if err := saveToDirectory(dir, 1<<62)(t.Context(), path, []byte("x")); err == nil {
		t.Error("no error when the disk is too full")
	}
	if err := saveToDirectory(dir, 0)(t.Context(), path, []byte("data")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(b) != "data" {
		t.Errorf("read %q, %v", b, err)
	}
}
