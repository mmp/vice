// cmd/viceserver/archive_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/util/gcs"
)

// fakeBucket is a bucket that refuses to create objects while err is set.
type fakeBucket struct {
	objects map[string][]byte
	err     error
}

func (b *fakeBucket) Create(name string, content []byte) error {
	if b.err != nil {
		return b.err
	}
	if _, ok := b.objects[name]; ok {
		return fmt.Errorf("%s: %w", name, gcs.ErrExists)
	}
	b.objects[name] = content
	return nil
}

func makeTestArchive(t *testing.T) (*archive, *fakeBucket) {
	logDir := t.TempDir()
	b := &fakeBucket{objects: make(map[string][]byte)}
	return &archive{
		bucket:       b,
		navTraceDir:  filepath.Join(logDir, "navtraces"),
		logDir:       logDir,
		logFile:      filepath.Join(logDir, "slog"),
		sttReportDir: filepath.Join(logDir, "stt"),
		lg:           &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		wake:         make(chan struct{}, 1),
	}, b
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// copyPending copies the queued files and returns the paths of those that
// failed.
func copyPending(a *archive) []string {
	var failed []string
	for p, ok := a.next(); ok; p, ok = a.next() {
		if a.copy(p) != nil {
			failed = append(failed, p)
		}
	}
	return failed
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestArchiveCopy(t *testing.T) {
	a, b := makeTestArchive(t)
	trace := filepath.Join(a.logDir, "navtraces", "2026-11-24T05-11-32Z_D21_South", "D21_AAL1.human.jsonl.gz")
	report := filepath.Join(a.sttReportDir, "2026-11-24", "150405.000-1.json")
	writeTestFile(t, trace, "trace")
	writeTestFile(t, report, "report")

	// A failed copy leaves the file in place.
	b.err = errors.New("unavailable")
	a.Keep(trace)
	a.Keep(trace)
	if failed := copyPending(a); !slices.Equal(failed, []string{trace}) || !exists(trace) {
		t.Fatalf("failed %v; want one failure for the trace, queued once, and the trace kept", failed)
	}

	b.err = nil
	a.Keep(trace)
	a.Keep(report)
	if failed := copyPending(a); len(failed) > 0 {
		t.Fatalf("failed %v", failed)
	}
	want := map[string][]byte{
		"navtraces/2026-11-24T05-11-32Z_D21_South/D21_AAL1.human.jsonl.gz": []byte("trace"),
		"stt/2026-11-24/150405.000-1.json":                                 []byte("report"),
	}
	if !maps.EqualFunc(b.objects, want, slices.Equal) {
		t.Errorf("bucket has %v, want %v", slices.Sorted(maps.Keys(b.objects)), slices.Sorted(maps.Keys(want)))
	}
	if exists(trace) || exists(report) {
		t.Error("copied files were not removed")
	}

	// A file that the bucket already has is removed; one that is gone, or
	// that is outside the archived directories, is passed over.
	writeTestFile(t, trace, "trace")
	outside := filepath.Join(t.TempDir(), "outside")
	writeTestFile(t, outside, "outside")
	a.Keep(trace)
	a.Keep(filepath.Join(a.logDir, "navtraces", "gone.jsonl.gz"))
	a.Keep(outside)
	if failed := copyPending(a); len(failed) > 0 || exists(trace) || !exists(outside) || len(b.objects) != 2 {
		t.Errorf("failed %v; bucket has %v", failed, slices.Sorted(maps.Keys(b.objects)))
	}
}

// sweep queues what an earlier run left, crash reports among it, and removes
// empty directories, and rotated logs are queued only once lumberjack
// finishes compressing them.
func TestArchiveSweep(t *testing.T) {
	a, b := makeTestArchive(t)
	trace := filepath.Join(a.logDir, "navtraces", "session", "D21_AAL1.jsonl.gz")
	upload := filepath.Join(a.logDir, "navtraces", "uploads-2026-11-24", "D21_AAL2.human.jsonl.gz")
	report := filepath.Join(a.sttReportDir, "2026-11-24", "150405.000-1.wav")
	emptyDir := filepath.Join(a.logDir, "navtraces", "empty")
	rotated := filepath.Join(a.logDir, "slog-2026-11-23T07-09-59.635.gz")
	compressing := filepath.Join(a.logDir, "slog-2026-11-24T02-00-26.674.gz")
	clientCrash := filepath.Join(a.logDir, "client-crash-2026-11-24T04-39-47-123.txt")
	serverCrash := filepath.Join(a.logDir, "crash-2026-11-24T04:39:47Z.txt")
	for _, p := range []string{trace, upload, report, rotated, compressing, clientCrash, serverCrash, a.logFile,
		filepath.Join(a.logDir, "slog-2026-11-24T02-00-26.674")} {
		writeTestFile(t, p, filepath.Base(p))
	}
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}

	a.sweep()
	if exists(emptyDir) {
		t.Error("sweep left an empty directory")
	}
	if failed := copyPending(a); len(failed) > 0 {
		t.Fatalf("failed %v", failed)
	}
	want := []string{
		"crashes/client-crash-2026-11-24T04-39-47-123.txt",
		"crashes/crash-2026-11-24T04:39:47Z.txt",
		"logs/slog-2026-11-23T07-09-59.635.gz",
		"navtraces/session/D21_AAL1.jsonl.gz",
		"navtraces/uploads-2026-11-24/D21_AAL2.human.jsonl.gz",
		"stt/2026-11-24/150405.000-1.wav",
	}
	if got := slices.Sorted(maps.Keys(b.objects)); !slices.Equal(got, want) {
		t.Errorf("bucket has %v, want %v", got, want)
	}
	if exists(clientCrash) || exists(serverCrash) {
		t.Error("copied crash reports were not removed")
	}
	if !exists(compressing) || !exists(a.logFile) {
		t.Error("removed the current log or one still being compressed")
	}

	if err := os.Remove(filepath.Join(a.logDir, "slog-2026-11-24T02-00-26.674")); err != nil {
		t.Fatal(err)
	}
	a.keepRotatedLogs()
	if failed := copyPending(a); len(failed) > 0 || exists(compressing) {
		t.Errorf("failed %v; log left after compression finished", failed)
	}
}
