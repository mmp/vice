// client/connectmgr_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/rpc"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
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

// staticStateJSON returns the static state as the sim's JSON has it, after
// one round trip, so that states that took different paths compare equal.
func staticStateJSON(t *testing.T, ss sim.StaticState) []byte {
	t.Helper()

	b, err := json.Marshal(ss)
	if err != nil {
		t.Fatal(err)
	}
	var decoded sim.StaticState
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if b, err = json.Marshal(decoded); err != nil {
		t.Fatal(err)
	}
	return b
}

// The server sends none of a sim's static state: the client builds it from
// its own scenarios. However the client comes to a sim, it must have the
// static state that the server's sim has, and the METAR that the sim uses.
func TestClientBuildsServerStaticState(t *testing.T) {
	if testing.Short() {
		t.Skip("loads the scenarios and runs sims")
	}

	db.InitDB()
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), LogDir: t.TempDir()}
	cm, e := MakeLocalServerManager(func() bool { return false }, lg, nil, nil)
	if e.HaveErrors() {
		t.Fatalf("launching the local server: %s", e.String())
	}

	const facility = "PHL"
	groupName, catalog := util.FirstSortedMapEntry(cm.ScenarioCatalogs(cm.LocalServer, lg)[facility])
	if catalog == nil {
		t.Fatalf("%s: no scenarios", facility)
	}
	intervals := wx.FacilityTimeIntervals(facility)
	if len(intervals) == 0 {
		t.Fatalf("%s: no weather in the resources", facility)
	}

	req := server.MakeNewSimRequest()
	req.Facility, req.GroupName, req.ScenarioName = facility, groupName, catalog.DefaultScenario
	spec := catalog.Scenarios[req.ScenarioName]
	req.LaunchConfig = spec.LaunchConfig
	req.LaunchConfig.TrafficSource = spec.TrafficSources[0]
	req.StartTime = intervals[0].Start().Add(2 * time.Hour)

	// The static state that the server built: both sides build it from the
	// scenario selection, which makes two trips over RPC before the client
	// uses it.
	config, err := cm.localManager.Scenarios().NewSimConfiguration(req.ScenarioSelection, lg)
	if err != nil {
		t.Fatal(err)
	}
	want := staticStateJSON(t, sim.MakeStaticState(*config))

	check := func(what string) {
		t.Helper()
		state := &cm.Client().State
		if len(state.Airports) == 0 || len(state.Controllers) == 0 {
			t.Fatalf("%s: client has no airports or controllers", what)
		}
		if !bytes.Equal(staticStateJSON(t, state.StaticState), want) {
			t.Errorf("%s: client's static state differs from the server's", what)
		}
		if state.SimDescription == "" {
			t.Errorf("%s: no sim description", what)
		}
		if len(state.Tracks) == 0 {
			t.Errorf("%s: no tracks", what)
		}

		now := state.SimTime.Time()
		reports, err := wx.GetMETARWindows(util.SortedMapKeys(state.Airports), now, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if len(reports) == 0 || len(state.METAR) != len(reports) {
			t.Errorf("%s: METAR for %d stations, the resources have %d", what, len(state.METAR), len(reports))
		}
		for ap, rs := range reports {
			if got, want := state.METAR[ap], wx.METARForTime(rs, now); got.Raw != want.Raw {
				t.Errorf("%s: %s METAR %q, want %q", what, ap, got.Raw, want.Raw)
			}
		}
	}

	if err := cm.CreateNewSim(req, "XX", cm.LocalServer, lg); err != nil {
		t.Fatal(err)
	}
	check("created")

	relief := server.JoinSimRequest{
		SimName:         req.NewSimName,
		TCW:             cm.Client().State.UserTCW,
		Initials:        "YY",
		JoiningAsRelief: true,
	}
	if err := cm.ConnectToSim(relief, "YY", cm.LocalServer, lg); err != nil {
		t.Fatal(err)
	}
	check("joined")

	// A saved sim has no static state. The server and the client each build
	// it again when the sim is restored.
	saved, err := cm.Client().GetSerializeSimJSON()
	if err != nil {
		t.Fatal(err)
	}
	var s *sim.Sim
	if err := json.Unmarshal(saved, &s); err != nil {
		t.Fatal(err)
	}
	if len(s.State.Airports) != 0 {
		t.Error("the saved sim has airports in it")
	}
	cm.Disconnect()
	if _, err := cm.LoadLocalSim(s, "XX", lg); err != nil {
		t.Fatal(err)
	}
	check("restored")
}

// An overlay directory changes the resources of this vice and its local
// server. The remote server doesn't have it, so the client builds the state
// of a remote sim from the resources without it.
func TestOverlayAppliesToLocalSimsOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("loads the scenarios twice")
	}

	db.InitDB()
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), LogDir: t.TempDir()}

	// The overlay gives every PHL scenario a range that none of them has.
	const overlaidRange = 77
	installed, err := fs.ReadFile(util.BaseResourcesFS(), "scenarios/phl.json")
	if err != nil {
		t.Fatal(err)
	}
	var group map[string]json.RawMessage
	if err := json.Unmarshal(installed, &group); err != nil {
		t.Fatal(err)
	}
	var scenarios map[string]map[string]json.RawMessage
	if err := json.Unmarshal(group["scenarios"], &scenarios); err != nil {
		t.Fatal(err)
	}
	for _, sc := range scenarios {
		sc["range"] = json.RawMessage("77")
	}
	if group["scenarios"], err = json.Marshal(scenarios); err != nil {
		t.Fatal(err)
	}
	contents, err := json.Marshal(group)
	if err != nil {
		t.Fatal(err)
	}
	overlay := t.TempDir()
	if err := os.MkdirAll(filepath.Join(overlay, "scenarios"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(overlay, "scenarios", "phl.json"), contents, 0o644); err != nil {
		t.Fatal(err)
	}
	util.SetResourcesOverlay(overlay)
	t.Cleanup(func() { util.SetResourcesOverlay("") })

	cm, e := MakeLocalServerManager(func() bool { return false }, lg, nil, nil)
	if e.HaveErrors() {
		t.Fatalf("launching the local server: %s", e.String())
	}
	// A stand-in for the remote server: all that matters is which server it is.
	cm.RemoteServer = &Server{}

	groupName, catalog := util.FirstSortedMapEntry(cm.ScenarioCatalogs(cm.LocalServer, lg)["PHL"])
	result := &server.NewSimResult{Selection: sim.ScenarioSelection{
		Facility:     "PHL",
		GroupName:    groupName,
		ScenarioName: catalog.DefaultScenario,
		LaunchConfig: catalog.Scenarios[catalog.DefaultScenario].LaunchConfig,
	}}

	local, err := cm.makeControlClient(result, cm.LocalServer, "XX", lg)
	if err != nil {
		t.Fatal(err)
	}
	if local.State.ScenarioRange != overlaidRange {
		t.Errorf("local sim: range %v, want the overlay's %d", local.State.ScenarioRange, overlaidRange)
	}

	remote, err := cm.makeControlClient(result, cm.RemoteServer, "XX", lg)
	if err != nil {
		t.Fatal(err)
	}
	if remote.State.ScenarioRange == overlaidRange {
		t.Error("remote sim: its state has the overlay's range")
	}
	if b, err := fs.ReadFile(remote.resources, "scenarios/phl.json"); err != nil || !bytes.Equal(b, installed) {
		t.Errorf("remote sim: its resources don't have the installed scenario file (%v)", err)
	}
	if b, err := fs.ReadFile(local.resources, "scenarios/phl.json"); err != nil || !bytes.Equal(b, contents) {
		t.Errorf("local sim: its resources don't have the overlay's scenario file (%v)", err)
	}

	// Without an overlay, the two servers have the same scenarios.
	util.SetResourcesOverlay("")
	if cm.scenarios(cm.RemoteServer, lg) != cm.localManager.Scenarios() {
		t.Error("the remote server's scenarios aren't the local server's without an overlay")
	}
}
