// cmd/viceserver/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// Runs the vice scenario server

package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"net/rpc"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

var (
	cpuprofile       = flag.String("cpuprofile", "", "write CPU profile to `file`")
	memprofile       = flag.String("memprofile", "", "write memory profile to `file`")
	logLevel         = flag.String("loglevel", "info", "logging `level`: debug, info, warn, error")
	logDir           = flag.String("logdir", "", "log file `directory`")
	serverPort       = flag.Int("port", server.ViceServerPort, "`port` to listen on")
	serverAddress    = flag.String("server", net.JoinHostPort(server.ViceServerAddress, strconv.Itoa(server.ViceServerPort)), "IP `address` of vice multi-controller server")
	overlayDir       = flag.String("overlay", "", "`directory` of resource files that replace or add to the built-in ones")
	navLogEnabled    = flag.Bool("navlog", false, "enable navigation logging")
	navLogCategories = flag.String("navlog-categories", "all", "navigation log `categories`")
	navLogCallsign   = flag.String("navlog-callsign", "", "filter navigation logs to only show this `callsign`")
	smoketest        = flag.Duration("smoketest", 0, "load the scenarios, run a sim with an RPC client attached for this long, and exit; for CI under -race")
	wxFacilities     = flag.String("wxfacilities", "", "write the weather pipeline's airport and facility list as JSON to `file` and exit")
	sttReportDir     = flag.String("sttreports", "", "save the voice transmissions that clients report, with their audio, in `directory`")
	sttReportMaxGB   = flag.Float64("sttreports-max-gb", 50, "stop saving voice transmissions when their directory holds this many `gigabytes`")
	navTraceUploadGB = flag.Float64("navtrace-uploads-max-gb", 10, "stop saving the nav traces that clients upload when they hold this many `gigabytes`")
)

// writeWXFacilities writes the list that wxingest and wxpackage use to decide
// what to ingest and package. wxingest runs from a container image that can't
// load the scenarios itself, since doing so validates their video maps against
// the .mappack files.
func writeWXFacilities(path string, lg *log.Logger) error {
	fac, err := scenario.WXFacilities(lg)
	if err != nil {
		return err
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := fac.Write(f); err != nil {
		f.Close()
		return fmt.Errorf("%s: %w", path, err)
	}
	return f.Close()
}

func main() {
	flag.Parse()

	resolvedLogDir := log.DefaultLogDir(true, *logDir)
	lg := log.New(true, *logLevel, resolvedLogDir)

	if err := run(lg); err != nil {
		lg.Errorf("%v", err)
		os.Exit(1)
	}
}

func run(lg *log.Logger) error {
	profiler, err := util.CreateProfiler(*cpuprofile, *memprofile)
	if err != nil {
		return err
	}
	if profiler != nil {
		profiler.RegisterSignalCleanup()
		defer profiler.Cleanup()
	}

	if *serverAddress != "" && !strings.Contains(*serverAddress, ":") {
		*serverAddress = net.JoinHostPort(*serverAddress, strconv.Itoa(server.ViceServerPort))
	}

	// Bring the resources directory up to date before anything reads from it.
	// A canceled sync means the server didn't start, so it exits non-zero like
	// any other startup failure.
	if err := util.SyncResources(&util.TextSyncUI{}); err != nil {
		return fmt.Errorf("Unable to sync resources: %v", err)
	}
	util.SetResourcesOverlay(*overlayDir)

	db.InitDB()
	wx.Init()

	if *wxFacilities != "" {
		return writeWXFacilities(*wxFacilities, lg)
	}

	// A server with GCS credentials is the public one, which serves the
	// weather that everyone else's sims use; rather than serve the bundled
	// fallback, it doesn't run without GCS.
	if err := wx.CheckGCS(lg); err != nil {
		return err
	}

	nav.InitNavLog(*navLogEnabled, *navLogCategories, *navLogCallsign)

	config := server.LaunchConfig{
		Port:              *serverPort,
		ServerAddress:     *serverAddress,
		IsLocal:           false,
		STTReportDir:      *sttReportDir,
		STTReportMaxBytes: int64(*sttReportMaxGB * (1 << 30)),
	}
	uploads, err := navtrace.NewUploadStore(filepath.Join(lg.LogDir, "navtraces"), int64(*navTraceUploadGB*(1<<30)), lg)
	if err != nil {
		lg.Errorf("Not saving uploaded nav traces: %v", err)
	} else {
		config.NavTraceUploads = uploads
	}

	if *smoketest > 0 {
		return runSmoketest(config, *smoketest, lg)
	}

	server.LaunchServer(config, lg)
	return nil
}

// runSmoketest loads the scenarios, starts a sim, and polls it for state
// updates for the given duration. Under the race detector that covers
// scenario loading, the sim update loop, and the RPC replies net/rpc encodes
// after the sim lock has been released -- the last of which a load-only run
// never reaches.
func runSmoketest(config server.LaunchConfig, d time.Duration, lg *log.Logger) error {
	rpcPort, e := server.LaunchServerAsync(config, lg)
	if e.HaveErrors() {
		e.PrintErrors(lg)
		return errors.New("errors loading scenarios")
	}

	conn, err := net.Dial("tcp", net.JoinHostPort("localhost", strconv.Itoa(rpcPort)))
	if err != nil {
		return err
	}
	cc, err := util.MakeCompressedConn(conn)
	if err != nil {
		return err
	}
	client := rpc.NewClientWithCodec(util.MakeMessagepackClientCodec(cc))
	defer client.Close()

	var connect server.ConnectResult
	if err := client.Call(server.ConnectRPC, server.ViceRPCVersion, &connect); err != nil {
		return fmt.Errorf("%s: %w", server.ConnectRPC, err)
	}
	if len(connect.ScenarioCatalogs) == 0 {
		return errors.New("server offered no scenarios")
	}

	// Prefer a facility with packaged weather so the sim runs with real
	// atmospherics rather than the fallback, and take it in sorted order so
	// that a failure is reproducible rather than depending on map iteration.
	req := server.MakeNewSimRequest()
	req.Initials = "XX"
	req.StartTime = time.Now().UTC()
	for _, facility := range util.SortedMapKeys(connect.ScenarioCatalogs) {
		if wxAvail := wx.FacilityTimeIntervals(facility); len(wxAvail) > 0 {
			req.Facility, req.StartTime = facility, wxAvail[0].Start()
			break
		}
	}
	if req.Facility == "" {
		req.Facility = util.SortedMapKeys(connect.ScenarioCatalogs)[0]
	}

	var catalog *scenario.Catalog
	req.GroupName, catalog = util.FirstSortedMapEntry(connect.ScenarioCatalogs[req.Facility])
	req.ScenarioName = catalog.DefaultScenario
	req.ScenarioSpec = catalog.Scenarios[req.ScenarioName]
	if req.ScenarioSpec == nil {
		return fmt.Errorf("%s: no spec for default scenario", req.ScenarioName)
	}

	// The server rejects a traffic source it doesn't offer for this scenario.
	if src := &req.ScenarioSpec.LaunchConfig.TrafficSource; !slices.Contains(req.ScenarioSpec.TrafficSources, *src) {
		if len(req.ScenarioSpec.TrafficSources) == 0 {
			return fmt.Errorf("%s: scenario offers no traffic sources", req.ScenarioName)
		}
		*src = req.ScenarioSpec.TrafficSources[0]
	}

	var result server.NewSimResult
	if err := client.Call(server.NewSimRPC, &req, &result); err != nil {
		return fmt.Errorf("%s: %w", server.NewSimRPC, err)
	}
	lg.Infof("smoketest: running %s/%s/%s for %v", req.Facility, req.GroupName, req.ScenarioName, d)

	// GetStateUpdate blocks until the sim publishes, so this keeps a reply
	// being encoded for most of the time the update loop is running.
	for stop := time.Now().Add(d); time.Now().Before(stop); {
		var update server.SimStateUpdate
		if err := client.Call(server.GetStateUpdateRPC, result.ControllerToken, &update); err != nil {
			return fmt.Errorf("%s: %w", server.GetStateUpdateRPC, err)
		}
	}
	return nil
}
