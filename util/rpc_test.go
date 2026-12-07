// util/rpc_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package util

import (
	"io"
	"net"
	"testing"
	"time"
)

// Closing a CompressedConn while other goroutines read and write it, as
// net/rpc does when a client closes its connection, ends the reads and
// writes without racing with them; run with -race.
func TestCompressedConnCloseWhileInUse(t *testing.T) {
	a, b := net.Pipe()
	ca, err := MakeCompressedConn(a)
	if err != nil {
		t.Fatal(err)
	}
	cb, err := MakeCompressedConn(b)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// The peer keeps both directions busy.
	go func() { _, _ = io.Copy(io.Discard, cb) }()
	go func() {
		for {
			if _, err := cb.Write([]byte("from the peer")); err != nil {
				return
			}
		}
	}()

	started := make(chan struct{}, 2)
	done := make(chan struct{}, 2)
	go func() {
		buf := make([]byte, 64)
		for i := 0; ; i++ {
			if _, err := ca.Read(buf); err != nil {
				break
			}
			if i == 0 {
				started <- struct{}{}
			}
		}
		done <- struct{}{}
	}()
	go func() {
		for i := 0; ; i++ {
			if _, err := ca.Write([]byte("to the peer")); err != nil {
				break
			}
			if i == 0 {
				started <- struct{}{}
			}
		}
		done <- struct{}{}
	}()
	<-started
	<-started

	if err := ca.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("a read or write didn't end when the connection closed")
		}
	}
}
