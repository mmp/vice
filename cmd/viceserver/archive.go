// cmd/viceserver/archive.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/util/gcs"
)

// objectCreator is the part of a gcs.Client that the archive uses.
type objectCreator interface {
	Create(name string, content []byte) error
}

// archiveBucket is the GCS bucket that the archive copies files to.
const archiveBucket = "vice-archive"

// archive copies the files that the server finishes writing to a GCS bucket
// and removes each file once the bucket has it. The files are the nav
// traces, STT reports, crash reports, and rotated logs in the log directory.
// Each kind of file has a folder in the bucket, and an object's name is that
// folder and the file's path below the directory it came from.
type archive struct {
	bucket       objectCreator
	navTraceDir  string // absolute
	logDir       string // absolute
	logFile      string // absolute; lumberjack names the rotated logs after it
	sttReportDir string // absolute
	lg           *log.Logger

	mu      sync.Mutex
	pending []string
	wake    chan struct{}
}

// crashReportPatterns match the names of the crash reports in the log
// directory: those that clients sent (see server.SimManager.ReportCrash) and
// the server's own (see log.Logger.ReportCrash).
var crashReportPatterns = []string{"client-crash-*.txt", "crash-*.txt"}

const (
	archiveMinRetry = time.Minute
	archiveMaxRetry = 30 * time.Minute
)

// newArchive returns an archive that copies files to archiveBucket.
// credentials is the JSON key of a service account that can create objects
// in the bucket.
func newArchive(credentials string, lg *log.Logger) (*archive, error) {
	client, err := gcs.MakeClient(archiveBucket, gcs.Config{Credentials: []byte(credentials), Write: true})
	if err != nil {
		return nil, fmt.Errorf("archive: %w", err)
	}

	a := &archive{bucket: client, lg: lg, wake: make(chan struct{}, 1)}
	if a.logDir, err = filepath.Abs(lg.LogDir); err != nil {
		return nil, err
	}
	if a.logFile, err = filepath.Abs(lg.LogFile); err != nil {
		return nil, err
	}
	a.navTraceDir = filepath.Join(a.logDir, "navtraces")
	a.sttReportDir = filepath.Join(a.logDir, server.STTReportDir)
	return a, nil
}

// start queues the files that an earlier run left behind and starts copying
// files. It must be called before any sim starts, since it takes every nav
// trace that it finds to be finished.
func (a *archive) start() {
	a.sweep()
	go a.run()
	go func() {
		for range time.Tick(time.Hour) {
			a.keepRotatedLogs()
			a.keepCrashReports()
		}
	}()
}

// Keep queues the file at path to be copied to the bucket and then removed.
// It does not wait for either.
func (a *archive) Keep(path string) {
	p, err := filepath.Abs(path)
	if err != nil {
		a.lg.Errorf("Archive: %v", err)
		return
	}

	a.mu.Lock()
	if !slices.Contains(a.pending, p) {
		a.pending = append(a.pending, p)
	}
	a.mu.Unlock()

	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *archive) next() (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.pending) == 0 {
		return "", false
	}
	p := a.pending[0]
	a.pending = a.pending[1:]
	return p, true
}

// run copies the queued files one at a time. After a failure it queues the
// file again and waits before it tries the next one, longer after each
// failure in a row.
func (a *archive) run() {
	retry := archiveMinRetry
	for {
		path, ok := a.next()
		if !ok {
			<-a.wake
			continue
		}
		if err := a.copy(path); err != nil {
			a.lg.Warnf("Archive: %v; trying again in %s", err, retry)
			a.Keep(path)
			time.Sleep(retry)
			retry = min(2*retry, archiveMaxRetry)
			continue
		}
		retry = archiveMinRetry
	}
}

// copy copies the file at path to the bucket and removes it. A file that is
// already gone has nothing to copy.
func (a *archive) copy(path string) error {
	name, ok := a.objectName(path)
	if !ok {
		a.lg.Errorf("Archive: %s is not in a directory that the archive copies", path)
		return nil
	}

	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	if err := a.bucket.Create(name, content); errors.Is(err, gcs.ErrExists) {
		a.lg.Infof("Archive: already has %s", name)
	} else if err != nil {
		return err
	}
	return os.Remove(path)
}

// objectName returns the name of the object for the file at the absolute
// path, or false if the path is in no directory that the archive copies.
func (a *archive) objectName(p string) (string, bool) {
	if filepath.Dir(p) == a.logDir && isCrashReport(filepath.Base(p)) {
		return "crashes/" + filepath.Base(p), true
	}
	for _, d := range []struct{ dir, folder string }{
		{a.sttReportDir, "stt"},
		{a.navTraceDir, "navtraces"},
		{a.logDir, "logs"},
	} {
		if rel, err := filepath.Rel(d.dir, p); err == nil && filepath.IsLocal(rel) {
			return d.folder + "/" + filepath.ToSlash(rel), true
		}
	}
	return "", false
}

// sweep queues the nav traces, STT reports, crash reports, and rotated logs
// that an earlier run left behind, finished or not, and removes the empty
// directories that it finds below the trace and STT report directories.
func (a *archive) sweep() {
	for _, root := range []string{a.navTraceDir, a.sttReportDir} {
		var subdirs []string
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				a.Keep(p)
			} else if p != root {
				subdirs = append(subdirs, p)
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			a.lg.Errorf("Archive: %v", err)
		}

		// A directory comes before the ones inside it, so removing them in
		// reverse order removes nested empty directories. os.Remove does
		// not remove a directory that has files.
		for _, d := range slices.Backward(subdirs) {
			_ = os.Remove(d)
		}
	}

	a.keepRotatedLogs()
	a.keepCrashReports()
}

// keepRotatedLogs queues the logs that lumberjack has rotated and finished
// compressing. It removes the uncompressed file only once the compressed
// one is complete.
func (a *archive) keepRotatedLogs() {
	paths, err := filepath.Glob(a.logFile + "-*.gz")
	if err != nil {
		a.lg.Errorf("Archive: %v", err)
		return
	}
	for _, p := range paths {
		if _, err := os.Stat(strings.TrimSuffix(p, ".gz")); errors.Is(err, fs.ErrNotExist) {
			a.Keep(p)
		}
	}
}

// keepCrashReports queues the crash reports in the log directory.
func (a *archive) keepCrashReports() {
	for _, pattern := range crashReportPatterns {
		paths, err := filepath.Glob(filepath.Join(a.logDir, pattern))
		if err != nil {
			a.lg.Errorf("Archive: %v", err)
			continue
		}
		for _, p := range paths {
			a.Keep(p)
		}
	}
}

func isCrashReport(name string) bool {
	return slices.ContainsFunc(crashReportPatterns, func(pattern string) bool {
		ok, _ := filepath.Match(pattern, name)
		return ok
	})
}
