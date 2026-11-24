// log/log_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package log

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"net/rpc"
	"os"
	"testing"
	"time"
)

func pipeRPCClient(t *testing.T) *rpc.Client {
	t.Helper()
	c, s := net.Pipe()
	t.Cleanup(func() { s.Close() })
	return rpc.NewClient(c)
}

func TestCrashReportClientDialsAndCloses(t *testing.T) {
	l := New(false, "error", t.TempDir())
	dialed := pipeRPCClient(t)
	l.SetCrashReportDialer(func() (*rpc.Client, error) { return dialed, nil })

	c, release := l.crashReportClient(time.Hour)
	if c != dialed {
		t.Fatalf("got client %p, want the dialed one %p", c, dialed)
	}
	release()
	if err := dialed.Close(); !errors.Is(err, rpc.ErrShutdown) {
		t.Errorf("dialed client still open after release: Close returned %v", err)
	}
}

func TestCrashReportClientKeepsSetClientOpen(t *testing.T) {
	l := New(false, "error", t.TempDir())
	set := pipeRPCClient(t)
	l.SetCrashReportClient(set)
	l.SetCrashReportDialer(func() (*rpc.Client, error) {
		t.Error("dialed despite a set client")
		return nil, errors.New("unexpected dial")
	})

	c, release := l.crashReportClient(time.Hour)
	if c != set {
		t.Fatalf("got client %p, want the set one %p", c, set)
	}
	release()
	if err := set.Close(); err != nil {
		t.Errorf("release closed the set client: Close returned %v", err)
	}
}

func TestCrashReportClientDialFailureDoesNotWait(t *testing.T) {
	l := New(false, "error", t.TempDir())
	l.SetCrashReportDialer(func() (*rpc.Client, error) { return nil, errors.New("unreachable") })

	start := time.Now()
	c, release := l.crashReportClient(time.Hour)
	release()
	if c != nil {
		t.Errorf("got client %p from a failed dial", c)
	}
	if d := time.Since(start); d > time.Minute {
		t.Errorf("waited %s after a failed dial", d)
	}
}

// Every record in a server's log names the build that wrote it; a client's
// records do not.
func TestLogRevision(t *testing.T) {
	for _, server := range []bool{true, false} {
		l := New(server, "info", t.TempDir())
		l.Info("test record")

		f, err := os.Open(l.LogFile)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()

		n := 0
		for sc := bufio.NewScanner(f); sc.Scan(); n++ {
			var rec map[string]any
			if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
				t.Fatal(err)
			}
			if rev, ok := rec["revision"]; ok != server || (ok && rev != VCSRevision()) {
				t.Errorf("server %v: record %v has revision %v, %v", server, rec["msg"], rev, ok)
			}
		}
		if n == 0 {
			t.Errorf("server %v: no records", server)
		}
	}
}
