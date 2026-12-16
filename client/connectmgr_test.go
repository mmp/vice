// client/connectmgr_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import (
	"io"
	"log/slog"
	"net"
	"net/rpc"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/util"
)

// traceReceiver stands in for the remote server's SimManager.
type traceReceiver struct {
	received chan string
}

func (r *traceReceiver) ReportNavTrace(u *server.NavTraceUpload, _ *struct{}) error {
	r.received <- string(u.Trace)
	return nil
}

// Traces go to the remote server in the order the sim finished them, a
// second apart, and none are queued when the user doesn't allow reports.
func TestNavTraceUploads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

		receiver := &traceReceiver{received: make(chan string, 4)}
		rs := rpc.NewServer()
		if err := rs.RegisterName("SimManager", receiver); err != nil {
			t.Fatal(err)
		}
		clientConn, serverConn := net.Pipe()
		cc, err := util.MakeCompressedConn(serverConn)
		if err != nil {
			t.Fatal(err)
		}
		go rs.ServeCodec(util.MakeMessagepackServerCodec(cc, lg))
		remote, err := makeRPCClient(clientConn, "test", lg)
		if err != nil {
			t.Fatal(err)
		}
		defer remote.Close()

		allow := true
		cm := &ConnectionManager{
			RemoteServer:    &Server{RPCClient: remote},
			reportsEnabled:  func() bool { return allow },
			navTraces:       make(chan []byte, maxQueuedNavTraces),
			navTraceUploads: make(chan navTraceUpload, maxQueuedNavTraces),
		}
		go uploadNavTraces(cm.navTraceUploads, lg)
		defer func() {
			close(cm.navTraceUploads)
			time.Sleep(time.Second) // the pause after the last upload
		}()

		cm.queueNavTrace([]byte("first"))
		cm.queueNavTrace([]byte("second"))
		cm.sendNavTraces()

		var times []time.Time
		for _, want := range []string{"first", "second"} {
			select {
			case got := <-receiver.received:
				if got != want {
					t.Errorf("received %q, want %q", got, want)
				}
				times = append(times, time.Now())
			case <-time.After(10 * time.Second):
				t.Fatalf("%q never arrived", want)
			}
		}
		if gap := times[1].Sub(times[0]); gap < time.Second {
			t.Errorf("uploads %v apart, want at least a second", gap)
		}

		allow = false
		cm.queueNavTrace([]byte("third"))
		cm.sendNavTraces()
		if len(cm.navTraces) != 0 || len(cm.navTraceUploads) != 0 {
			t.Errorf("a trace stayed queued while reports are off")
		}
	})
}
