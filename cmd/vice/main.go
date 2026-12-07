// cmd/vice/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

// This file contains the implementation of the main() function, which
// initializes the system and then runs the event loop until the system
// exits.

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/goforj/godump"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/parakeet"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/platform/glfw"
	"github.com/mmp/vice/platform/sdl2"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/renderer/ogl21"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/speech/tts"
	"github.com/mmp/vice/stars"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/videomaps"
	"github.com/mmp/vice/wx"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/apenwarr/fixconsole"
	"github.com/shirou/gopsutil/v3/cpu"
)

var (
	// Command-line options are only used for developer features.
	cpuprofile        = flag.String("cpuprofile", "", "write CPU profile to `file`")
	memprofile        = flag.String("memprofile", "", "write memory profile to `file`")
	logLevel          = flag.String("loglevel", "info", "logging `level`: debug, info, warn, error")
	logDir            = flag.String("logdir", "", "log file `directory`")
	runServer         = flag.Bool("runserver", false, "removed; use the separate viceserver binary instead")
	serverAddress     = flag.String("server", net.JoinHostPort(server.ViceServerAddress, strconv.Itoa(server.ViceServerPort)), "IP `address` of vice multi-controller server")
	overlayDir        = flag.String("overlay", "", "`directory` of resource files that replace or add to the built-in ones")
	broadcastMessage  = flag.String("broadcast", "", "`message` to broadcast to all active clients on the server")
	broadcastPassword = flag.String("password", "", "`password` to authenticate with server for broadcast message")
	resetSim          = flag.Bool("resetsim", false, "discard the saved simulation and do not try to resume it")
	showRoutes        = flag.String("routes", "", "display the STARS, SIDs, and approaches known for the given `airport`")
	listMaps          = flag.String("listmaps", "", "`path` to a video map file to list maps of (e.g., videomaps/ZNY.mappack)")
	listScenarios     = flag.Bool("listscenarios", false, "list all available scenarios in ARTCC/TRACON/scenario format")
	listFacilities    = flag.Bool("listfacilities", false, "list the TRACONs that have scenarios with their airports, then the ARTCCs")
	runSim            = flag.String("runsim", "", "run specified `scenario` for 3600 update steps (format: ARTCC/TRACON/scenario)")
	simSeed           = flag.Uint64("simseed", 0, "random number generator `seed` for -runsim; a nonzero value gives a repeatable run")
	navLog            = flag.Bool("navlog", false, "enable navigation logging")
	navLogCategories  = flag.String("navlog-categories", "all", "navigation log `categories` (comma-separated: state,waypoint,altitude,speed,heading,approach,command,route)")
	navLogCallsign    = flag.String("navlog-callsign", "", "filter navigation logs to only show this `callsign` (empty = show all)")
	replayMode        = flag.Bool("replay", false, "replay scenario from saved config")
	replayDuration    = flag.String("replay-duration", "3600", "replay `duration` in seconds or 'until:CALLSIGN'")
	waypointCommands  = flag.String("waypoint-commands", "", "waypoint `commands` in format 'FIX:CMD CMD CMD, FIX:CMD ...,'")
	starsRandoms      = flag.Bool("starsrandoms", false, "run STARS command fuzz testing with full UI (randomly picks a scenario)")
)

func init() {
	// OpenGL and friends require that all calls be made from the primary
	// application thread, while by default, go allows the main thread to
	// run on different hardware threads over the course of
	// execution. Therefore, we must lock the main thread at startup time.
	runtime.LockOSThread()
}

// initCommon performs early initialization common to all modes: flag
// parsing, console fixup, logging, CPU info, profiler setup, and
// server address normalization.
func initCommon() (*log.Logger, *util.Profiler, error) {
	// Attach to the parent console (if any) before flag.Parse so that
	// flag's usage/error output on an unknown flag is visible when vice
	// is launched from cmd.exe or PowerShell.
	if err := fixconsole.FixConsoleIfNeeded(); err != nil {
		// Not sure this will actually appear, but what else are we going
		// to do...
		fmt.Printf("FixConsole: %v\n", err)
	}

	flag.Parse()

	lg := log.NewWithStderrCapture(*logLevel, *logDir)

	// Log CPU information for debugging hardware compatibility issues.
	if cpuInfo, err := cpu.Info(); err == nil && len(cpuInfo) > 0 {
		lg.Infof("CPU: %s", cpuInfo[0].ModelName)
	}

	profiler, err := util.CreateProfiler(*cpuprofile, *memprofile)
	if err != nil {
		return lg, nil, err
	}
	if profiler != nil {
		profiler.RegisterSignalCleanup()
	}

	if *serverAddress != "" && !strings.Contains(*serverAddress, ":") {
		*serverAddress = net.JoinHostPort(*serverAddress, strconv.Itoa(server.ViceServerPort))
	}

	return lg, profiler, nil
}

// loadConfig initializes the imgui context, loads user configuration,
// and sets up the resources overlay directory: the one given on the
// command line, or else the one in the config.
func loadConfig(lg *log.Logger) (*Config, error) {
	_ = imguiInit()
	config, err := LoadOrMakeDefaultConfig(lg)
	if *overlayDir == "" {
		*overlayDir = config.OverlayDir
	}
	util.SetResourcesOverlay(*overlayDir)
	return config, err
}

// cliInit performs initialization for CLI (non-GUI) modes: syncing
// resources, setting aside an overlay directory that doesn't exist, and
// initializing the aviation database.
func cliInit() error {
	if err := syncResources(&util.TextSyncUI{}); err != nil {
		return fmt.Errorf("SyncResources: %w", err)
	}
	if *overlayDir != "" && !util.IsDir(*overlayDir) {
		fmt.Fprintf(os.Stderr, "Warning: the overlay directory %s doesn't exist, so it isn't being used\n", *overlayDir)
		util.SetResourcesOverlay("")
	}
	db.InitDB()
	wx.Init()
	return nil
}

// syncResources brings the resource files up to date with the manifest this
// build was made with, presenting the sync with ui. Choosing to quit rather
// than overwrite locally-modified files is the user's decision and not an
// error, so vice exits then and there without further complaint.
func syncResources(ui util.SyncUI) error {
	if err := util.SyncResources(ui); err != nil {
		if errors.Is(err, util.ErrSyncCanceled) {
			os.Exit(0)
		}
		return err
	}
	return nil
}

// runListFacilities prints the TRACONs that have scenarios, each with the
// airports its scenarios use, and then the ARTCCs that have scenarios.
func runListFacilities(lg *log.Logger) error {
	if err := cliInit(); err != nil {
		return err
	}

	var e util.ErrorLogger
	tables := scenario.Load(&e, lg)
	if e.HaveErrors() {
		e.PrintErrors(nil)
		return fmt.Errorf("scenario loading failed")
	}

	var artccs []string
	fmt.Println("TRACONs:")
	for facility, groups := range util.SortedMap(tables.Groups) {
		if db.DB.IsARTCC(facility) {
			artccs = append(artccs, facility)
			continue
		}
		airports := make(map[av.ICAOAirportCode]bool)
		for _, sg := range groups {
			for icao := range sg.Airports {
				airports[icao] = true
			}
		}
		names := util.MapSlice(util.SortedMapKeys(airports), func(icao av.ICAOAirportCode) string { return string(icao) })
		fmt.Printf("%s (%s)\n", facility, strings.Join(names, ", "))
	}
	fmt.Printf("\nARTCCs:\n%s\n", strings.Join(artccs, ", "))
	return nil
}

func runListScenarios(lg *log.Logger) error {
	if err := cliInit(); err != nil {
		return err
	}

	scenarios, err := scenario.ListAllScenarios(lg)
	if err != nil {
		return fmt.Errorf("failed to list scenarios: %w", err)
	}

	for _, s := range scenarios {
		fmt.Println(s)
	}
	return nil
}

func runSimulation(lg *log.Logger) error {
	if err := cliInit(); err != nil {
		return err
	}

	if *simSeed != 0 {
		rand.SetMakeSeed(*simSeed)
	}

	parts := strings.SplitN(*runSim, "/", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid scenario format %q; expected: TRACON/scenario", *runSim)
	}
	tracon, scenarioName := parts[0], parts[1]

	var e util.ErrorLogger
	tables := scenario.Load(&e, lg)
	if e.HaveErrors() {
		e.PrintErrors(lg)
		return fmt.Errorf("scenario loading failed")
	}

	newSimConfig, err := tables.NewSimConfigurationForScenario(tracon, scenarioName)
	if err != nil {
		return err
	}

	fmt.Printf("Running scenario: %s\n", *runSim)

	// Initialize navigation logging if requested
	nav.InitNavLog(*navLog, *navLogCategories, *navLogCallsign)

	// Pick a random time in November 2025
	r := rand.Make()
	day, hour, min, sec := 1+r.Intn(30), r.Intn(24), r.Intn(60), r.Intn(60)
	newSimConfig.StartTime = time.Date(2025, time.November, day, hour, min, sec, 0, time.UTC)
	fmt.Printf("Simulation start time: %s\n", newSimConfig.StartTime.Format(time.RFC3339))

	s := sim.NewSim(*newSimConfig, lg)
	// Same as SimManager.Add does for a sim launched from the UI; without it a
	// scenario flying published traffic has no flights to fly.
	s.Activate(lg, newSimConfig.WXProvider)

	// Sign on as instructor if waypoint commands are specified
	instructor := *waypointCommands != ""
	rootController, _ := newSimConfig.ControllerConfiguration.RootPosition()
	if err := s.SignOn(sim.TCW(rootController), s.AllScenarioPositions()); err != nil {
		return fmt.Errorf("failed to sign in root controller %s: %w", rootController, err)
	}
	state := s.GetUserState()
	if instructor {
		s.SetPrivilegedTCW(sim.TCW(rootController), true)
	}

	// Apply waypoint commands after signing on
	s.SetWaypointCommands(sim.TCW(rootController), *waypointCommands)

	// Check launch configuration
	fmt.Println("Departure rates:")
	godump.Dump(state.LaunchConfig.DepartureRates)
	fmt.Println("Inbound flow rates:")
	godump.Dump(state.LaunchConfig.InboundFlowRates)

	startTime := time.Now()
	s.Prespawn()

	// Check initial aircraft count
	fmt.Printf("Starting simulation with %d aircraft\n", len(s.Aircraft))

	// Run the sim for an hour of virtual time.
	const totalUpdates = 3600
	for range totalUpdates {
		s.Step(time.Second)
	}

	// Check final aircraft count
	fmt.Printf("Simulation ended with %d aircraft\n", len(s.Aircraft))

	elapsed := time.Since(startTime)
	fmt.Printf("Simulation complete: %d updates in %.2f seconds (%.1fx real-time)\n",
		totalUpdates, elapsed.Seconds(), totalUpdates/elapsed.Seconds())
	return nil
}

func runReplay(config *Config, configErr error, lg *log.Logger) error {
	if err := cliInit(); err != nil {
		return err
	}

	nav.InitNavLog(*navLog, *navLogCategories, *navLogCallsign)

	if configErr != nil {
		return fmt.Errorf("error loading config: %w", configErr)
	}
	s, err := readSavedSim(savedSimFilePath(lg))
	if err != nil {
		return fmt.Errorf("error loading saved simulation: %w", err)
	}
	if s == nil {
		return fmt.Errorf("no saved simulation found; please configure a scenario in the UI first")
	}

	return s.ReplayScenario(*waypointCommands, *replayDuration, lg)
}

func runBroadcast(lg *log.Logger) error {
	client.BroadcastMessage(*serverAddress, *broadcastMessage, *broadcastPassword, lg)
	return nil
}

func runShowRoutes() error {
	if err := cliInit(); err != nil {
		return err
	}
	return db.PrintCIFPRoutes(av.ICAOAirportCode(*showRoutes))
}

func runListMaps(lg *log.Logger) error {
	if err := cliInit(); err != nil {
		return err
	}

	var e util.ErrorLogger
	videomaps.PrintLibrary(*listMaps, &e)
	if e.HaveErrors() {
		e.PrintErrors(lg)
		return fmt.Errorf("video map listing found errors")
	}
	return nil
}

// initPlatformAndRenderer creates the application window, initializes
// OpenGL, loads fonts, and logs GPU information.
func initPlatformAndRenderer(config *Config, lg *log.Logger) (platform.Platform, renderer.Renderer) {
	// Audio initialization is independent of GLFW and OpenGL, so it can run
	// on a background goroutine while the main thread sets up the window.
	var snd audio.Engine
	audioDone := make(chan struct{})
	go func() {
		defer close(audioDone)
		snd = sdl2.New(lg, true /* request microphone */)
	}()

	win, err := glfw.New(&config.Config, lg)
	if err != nil {
		panic(fmt.Sprintf("Unable to create application window: %v", err))
	}

	imgui.CurrentPlatformIO().SetClipboardHandler(win.GetClipboard())

	render, err := ogl21.NewRenderer(lg)
	if err != nil {
		panic(fmt.Sprintf("Unable to initialize OpenGL: %v", err))
	}
	gui.InitFonts(win.DPIScale(), lg)

	// Initialize viewport backends now that OpenGL is ready.
	win.InitViewportBackends()

	// Capture GPU info for crash reports now that OpenGL is initialized
	lg.SetGPUInfo(render.GetGPUInfo())

	<-audioDone

	return platform.Join(win, snd), render
}

// startBackgroundModelLoading kicks off background loading of the
// speech-to-text and TTS models, and starts a goroutine to check for
// speech-to-text CPU compatibility errors.
//
// uploadDone, when non-nil, gates the cgo model loads on a prior
// run's crash-stderr upload completing. A recurring init-time crash
// inside whisper.cpp would otherwise kill the next run before the report
// is shipped, leaving it stranded forever.
func startBackgroundModelLoading(config *Config, plat platform.Platform, lg *log.Logger,
	uploadDone <-chan struct{}) {
	// If a prior run hit a GPU-init failure, stay on CPU to avoid the
	// follow-on crash from whisper.cpp's Vulkan backend.
	if config.WhisperGPUDisabled {
		parakeet.DisableGPU()
	}

	client.PreloadSTTModel(lg, uploadDone, func() { config.WhisperGPUDisabled = true })

	// Start loading the TTS model in the background so it's ready
	// when pilot readbacks or contacts are needed. With no audio device
	// there's nothing to play it on, so don't bother.
	if err := plat.AudioPlaybackError(); err != nil {
		lg.Warnf("Not loading the TTS model: %v", err)
		ShowErrorDialog(plat, lg, "Audio playback is unavailable on this computer: %v\n\n"+
			"You will not hear pilot transmissions or alerts; they are still "+
			"shown as text.", err)
	} else {
		tts.PreloadTTSModel(lg, uploadDone, audio.SampleRate)
	}

	// Check for speech recognition model errors asynchronously and show dialog if CPU not supported.
	go func() {
		if err := client.STTModelError(); err != nil {
			if errors.Is(err, client.ErrWindowsARM) {
				ShowErrorDialog(plat, lg, "Speech-to-text is unavailable on this computer.\n\n"+
					"You appear to be running vice on a Windows ARM device (e.g., Snapdragon) "+
					"using x86 emulation. The speech recognition engine requires native x86 "+
					"instructions (AVX/AVX2) that cannot be emulated on ARM processors.\n\n"+
					"You can still use vice, but the push-to-talk voice command feature will not work.")
			} else if errors.Is(err, client.ErrCPUNotSupported) {
				ShowErrorDialog(plat, lg, "Speech-to-text is unavailable on this computer.\n\n"+
					"Your CPU does not support the instruction sets required by the "+
					"speech recognition engine (AVX2, FMA, BMI2, F16C). You can still "+
					"use vice, but the push-to-talk voice command feature will not work.\n\n"+
					"CPUs from Intel Haswell (2013) / AMD Excavator (2015) and later "+
					"typically support these instructions.")
			}
		}
	}()
}

// loadSavedSim attempts to restore the previously-saved simulation from
// config. Returns the control client and active radar scope if
// successful, or nil for both if loading fails or there is no saved sim.
func loadSavedSim(mgr *client.ConnectionManager, config *Config,
	plat platform.Platform, lg *log.Logger) (*client.ControlClient, scope.Scope) {

	if *resetSim || *starsRandoms {
		return nil, nil
	}

	s, err := readSavedSim(savedSimFilePath(lg))
	if err != nil {
		lg.Errorf("Error decoding saved sim: %v", err)
		return nil, nil
	}
	if s == nil {
		return nil, nil
	}

	c, err := mgr.LoadLocalSim(s, config.ControllerInitials, lg)
	if err != nil {
		lg.Errorf("Error loading local sim: %v", err)
		return nil, nil
	}

	// Notify the active radar scope about the loaded sim
	isSTARSSim := db.DB.IsTRACON(c.State.Facility) || db.DB.IsATCT(c.State.Facility)
	activeRadarScope := config.ActiveRadarScope(isSTARSSim)
	activeRadarScope.LoadedSim(c, plat, lg)
	uiResetControlClient(c, config, plat, lg)

	// Apply waypoint commands if specified via command line
	if *waypointCommands != "" {
		c.SetWaypointCommands(*waypointCommands)
	}

	return c, activeRadarScope
}

// selectRandomScenario picks a random scenario from the server's catalog
// and returns a NewSimRequest ready for use with ConnectionManager.CreateNewSim.
func selectRandomScenario(srv *client.Server) (server.NewSimRequest, error) {
	catalogs := srv.GetScenarioCatalogs()

	type scenarioChoice struct {
		tracon       string
		groupName    string
		scenarioName string
		spec         *scenario.Spec
	}

	var choices []scenarioChoice
	for tracon, facilityCatalogs := range catalogs {
		if !db.DB.IsTRACON(tracon) && !db.DB.IsATCT(tracon) {
			continue
		}
		for groupName, catalog := range facilityCatalogs {
			for scenarioName, spec := range catalog.Scenarios {
				choices = append(choices, scenarioChoice{
					tracon:       tracon,
					groupName:    groupName,
					scenarioName: scenarioName,
					spec:         spec,
				})
			}
		}
	}

	if len(choices) == 0 {
		return server.NewSimRequest{}, errors.New("no scenarios available")
	}

	choice := rand.SampleSlice(rand.Make(), choices)

	// The server rejects rates over its limits. Clamp them as the new sim
	// dialog does, in a copy so that the catalog's defaults are left alone.
	spec := *choice.spec
	spec.LaunchConfig.ClampRates()

	req := server.MakeNewSimRequest()
	req.Facility, req.GroupName, req.ScenarioName = choice.tracon, choice.groupName, choice.scenarioName
	req.ScenarioSpec = &spec
	return req, nil
}

// setupFuzzTesting connects to a server, picks a random scenario, and
// creates a fuzz controller for STARS command testing.
func setupFuzzTesting(mgr *client.ConnectionManager, config *Config,
	plat platform.Platform, lg *log.Logger) (*stars.FuzzController, error) {

	var srv *client.Server
	defaultAddr := net.JoinHostPort(server.ViceServerAddress, strconv.Itoa(server.ViceServerPort))
	useRemote := *serverAddress != defaultAddr && *serverAddress != ""

	if useRemote {
		fmt.Printf("Waiting for remote server at %s...\n", *serverAddress)
		timeout := time.After(30 * time.Second)
		for mgr.RemoteServer == nil {
			mgr.Update(plat, lg)
			select {
			case <-timeout:
				return nil, fmt.Errorf("timeout waiting for remote server connection")
			case <-time.After(100 * time.Millisecond):
			}
		}
		srv = mgr.RemoteServer
		fmt.Printf("Connected to remote server\n")
	} else {
		srv = mgr.LocalServer
	}

	req, err := selectRandomScenario(srv)
	if err != nil {
		return nil, err
	}
	req.Privileged = true // Fuzz testing needs privileged access to control all aircraft
	if err := mgr.CreateNewSim(req, "FUZZ", srv, lg); err != nil {
		return nil, fmt.Errorf("failed to create sim: %w", err)
	}
	// controlClient is now set via the onNewClient callback

	return stars.NewFuzzController(config.STARSScope, stars.FuzzConfig{}, lg), nil
}

func runGUI(config *Config, configErr error, lg *log.Logger) error {
	var stats Stats
	var fuzzController *stars.FuzzController // For -starsrandoms mode

	defer lg.CatchAndReportCrash()

	// Ship any crash-stderr files left behind by a prior run that died
	// via a runtime fatal (which skips the deferred crash handler).
	// The returned channel closes once the upload work is done; we
	// pass it to the risky model preloads below so a recurring
	// init-time crash can't kill us before the prior report reaches
	// the server.
	uploadDone := lg.UploadAndDeleteCrashStderrFiles()

	// Local sims used to write nav traces here; they upload them now.
	if err := os.RemoveAll(filepath.Join(lg.LogDir, "navtraces")); err != nil {
		lg.Errorf("removing old nav traces: %v", err)
	}

	go func() {
		t := time.Tick(15 * time.Second)
		for {
			<-t
			// Try to more aggressively return freed memory to the OS.
			debug.FreeOSMemory()
		}
	}()

	///////////////////////////////////////////////////////////////////////////
	// Global initialization and set up. Note that there are some subtle
	// inter-dependencies in the following; the order is carefully crafted.

	var controlClient *client.ControlClient
	var activeRadarScope scope.Scope

	// Kick off the heavy non-OpenGL initialization (aviation database,
	// weather, scenario loading, local server) in a goroutine so it runs
	// in parallel with the main-thread OpenGL/font/imgui setup. wx.Init
	// is fire-and-forget; db.InitDB and MakeServerManager run inline.
	// MakeServerManager's callbacks reference plat/render/config, but
	// those are only invoked later when a sim actually connects, so it
	// is safe to construct mgr before plat is ready. The goroutine
	// blocks on syncDone before touching disk: SyncResources may be
	// replacing resource files mid-upgrade, and reading scenarios or
	// wx data before it completes loads stale content from the prior
	// install.
	var mgr *client.ConnectionManager
	var errorLogger util.ErrorLogger
	var plat platform.Platform
	var render renderer.Renderer
	syncDone := make(chan struct{})
	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		<-syncDone
		wx.Init()
		db.InitDB()
		nav.InitNavLog(*navLog, *navLogCategories, *navLogCallsign)
		mgr, errorLogger = client.MakeServerManager(*serverAddress,
			func() bool { return !config.DisableTextToSpeech && plat.AudioPlaybackError() == nil },
			func() bool { return !config.InhibitDataSharing }, config.STTReporterID, &config.BenchmarkedModel, lg,
			func(c *client.ControlClient) { // updated client
				if c != nil {
					// Determine if this is a STARS or ERAM scenario
					isSTARSSim := db.DB.IsTRACON(c.State.Facility) || db.DB.IsATCT(c.State.Facility)
					activeRadarScope = config.ActiveRadarScope(isSTARSSim)

					// Reset each window for the new sim
					activeRadarScope.ResetSim(c, plat, lg)
					config.MessagesWindow.ResetSim(c, plat, lg)
					config.FlightStripWindow.ResetSim(c, plat, lg)

					// Apply waypoint commands if specified via command line (only for new clients)
					if *waypointCommands != "" {
						c.SetWaypointCommands(*waypointCommands)
					}

					// Set crash report RPC client - prefer remote server so crashes
					// are reported to the public server even for local sims
					if mgr.RemoteServer != nil && mgr.RemoteServer.RPCClient != nil {
						lg.SetCrashReportClient(mgr.RemoteServer.RPCClient.Client)
					} else if mgr.LocalServer != nil && mgr.LocalServer.RPCClient != nil {
						lg.SetCrashReportClient(mgr.LocalServer.RPCClient.Client)
					}
				}
				uiResetControlClient(c, config, plat, lg)
				controlClient = c
			},
			func(err error) {
				switch err {
				case server.ErrRPCVersionMismatch:
					ShowErrorDialog(plat, lg,
						"This version of vice is incompatible with the vice multi-controller server.\n"+
							"If you're using an older version of vice, please upgrade to the latest\n"+
							"version for multi-controller support.")

				case server.ErrServerDisconnected:
					ShowErrorDialog(plat, lg, "Lost connection to the vice server.")
					uiShowConnectDialog(mgr, false, config, plat, lg)

				default:
					lg.Errorf("Server connection error: %v", err)
				}
			},
		)
	}()

	plat, render = initPlatformAndRenderer(config, lg)

	uiInit(render, plat, config, lg)

	if err := syncResources(gui.NewSyncUI(plat, ui.font)); err != nil {
		ShowFatalErrorDialog(render, plat, lg, "Error syncing resources: %v", err)
	}
	setUpOverlayDir(*overlayDir, config, plat, lg)
	close(syncDone)

	// After we have plat and render
	if configErr != nil {
		ShowErrorDialog(plat, lg, "Unable to load the saved configuration: %v", configErr)
	}

	config.Activate(render, plat, lg)

	<-bgDone

	if errorLogger.HaveErrors() {
		errorLogger.PrintErrors(lg)
		if config.OverlayDir != "" {
			// The overlay may be the cause (e.g. a facility config that
			// the built-in scenarios are inconsistent with), so offer a way
			// out; the settings window's "Disable" button can't be reached
			// when startup fails.
			ShowFatalErrorOverlayDialog(render, plat, config, lg, "%s", errorLogger.String())
		} else {
			ShowFatalErrorDialog(render, plat, nil, "%s", errorLogger.String())
		}
	}
	warnUnreadOverlayFiles(plat, lg)

	// Kick off STT + TTS preload now that the connection manager
	// exists. Its goroutines wait on uploadDone before doing any cgo
	// work, so a recurring init-time crash in whisper.cpp can't kill us
	// before the prior run's crash report reaches the server.
	startBackgroundModelLoading(config, plat, lg, uploadDone)

	// Restore previously-saved simulation if available.
	if c, arp := loadSavedSim(mgr, config, plat, lg); c != nil {
		controlClient = c
		activeRadarScope = arp
	}

	if *starsRandoms {
		var err error
		fuzzController, err = setupFuzzTesting(mgr, config, plat, lg)
		if err != nil {
			return err
		}
	}

	if !mgr.Connected() && !*starsRandoms {
		uiShowConnectDialog(mgr, false, config, plat, lg)
	}

	///////////////////////////////////////////////////////////////////////////
	// Main event / rendering loop
	lg.Info("Starting main loop")

	stats.startTime = time.Now()
	ttsErrorShown := false

	for {
		plat.SetWindowTitle("vice: " + controlClient.Status())

		if controlClient == nil {
			SetDiscordStatus(DiscordStatus{Start: mgr.ConnectionStartTime()}, config, lg)
		} else {
			pos := controlClient.State.GetPositionsForTCW(controlClient.State.UserTCW)
			posStr := strings.Join(util.MapSlice(pos, func(p sim.ControlPosition) string { return string(p) }), ", ")
			stats := controlClient.SessionStats
			SetDiscordStatus(DiscordStatus{
				TotalDepartures: stats.Departures + stats.IntraFacility,
				TotalArrivals:   stats.Arrivals + stats.IntraFacility,
				Position:        posStr,
				Start:           mgr.ConnectionStartTime(),
			}, config, lg)
		}

		mgr.Update(plat, lg)

		// Drain after Update so state changes applied by this frame's
		// GetStateUpdate callback and the events that describe them are
		// processed together — otherwise event handlers in stars/eram
		// processEvents would see state from a later snapshot than the
		// event they're handling.
		var frameEvents []sim.Event
		if controlClient != nil {
			frameEvents = controlClient.DrainEvents()
		}

		// Check for TTS load error (only shows dialog once)
		if !ttsErrorShown {
			if err, done := tts.CheckTTSLoadError(); done && err != nil {
				ttsErrorShown = true
				ShowErrorDialog(plat, lg, "Text-to-speech is unavailable: %v\n\n"+
					"Pilot transmissions will still appear as text in the messages window.", err)
			} else if done {
				ttsErrorShown = true // Loading succeeded, don't check again
			}
		}

		// Snapshot which child windows are open before ProcessEvents
		// and imgui frame processing, which may reset them during
		// shutdown (e.g., when secondary viewports are destroyed).
		config.ShowSettings = ui.showSettings
		config.ShowLaunchCtrl = ui.showLaunchControl
		config.ShowScenarioInfo = ui.showScenarioInfo
		config.ShowMessages = ui.showMessages
		config.ShowFlightStrips = ui.showFlightStrips
		config.ShowKeyboardRef = keyboardWindowVisible

		// Inform imgui about input events from the user.
		plat.ProcessEvents()

		stats.redraws++

		plat.NewFrame()
		imgui.NewFrame()

		// Generate and render vice draw lists
		stats.drawWindows = scope.DrawScope(activeRadarScope, plat, render, controlClient,
			ui.menuBarHeight, frameEvents, lg)

		// Execute fuzz commands if in fuzz testing mode
		if fuzzController != nil && controlClient != nil {
			ctx := scope.NewFuzzContext(plat, render, controlClient, lg)
			fuzzController.ExecuteFrame(ctx, controlClient)
		}

		// Draw the user interface
		stats.drawUI = uiDraw(mgr, config, plat, render, controlClient, activeRadarScope, frameEvents, lg)

		// Wait for vsync
		plat.PostRender()

		// Periodically log current memory use, etc.
		if stats.redraws%18000 == 9000 { // Every 5min at 60fps, starting 2.5min after launch
			lg.Info("performance", "stats", stats)
		}

		// Check for fuzz test completion
		if fuzzController != nil && !fuzzController.ShouldContinue() {
			elapsed := time.Since(stats.startTime)
			fuzzController.PrintStatistics()
			frameCount := fuzzController.FrameCount()
			fmt.Printf("Fuzz testing completed: %d frames in %.2fs (%.0f fps)\n",
				frameCount, elapsed.Seconds(), float64(frameCount)/elapsed.Seconds())
			mgr.Disconnect()
			break
		}

		if plat.ShouldStop() && !hasActiveModalDialogs() {
			// Do this while we're still running the event loop.
			if fuzzController != nil {
				fuzzController.PrintStatistics()
			}

			// Stop any active streaming STT session to prevent hanging on quit
			if controlClient != nil {
				controlClient.StopStreamingSTT(lg)
			}

			saveSim := mgr.ClientIsLocal() && fuzzController == nil // Don't save fuzz sims
			config.SaveAtExit(plat, controlClient, saveSim, lg)
			mgr.Disconnect()
			break
		}
	}

	return nil
}

func main() {
	lg, profiler, err := initCommon()
	if err != nil {
		lg.Errorf("%v", err)
		log.RemoveCurrentCrashStderrFile()
		os.Exit(1)
	}
	if profiler != nil {
		defer profiler.Cleanup()
	}

	// Only remove this run's crash-stderr file on a known clean exit.
	// In particular, do *not* remove it during panic unwinding: a panic
	// in CLI/server modes (or in runGUI before its CatchAndReportCrash
	// defer is installed) propagates past us, and the runtime prints
	// its stack to stderr *after* defers run. Removing the file here
	// would close and delete it before that print, throwing away the
	// only artifact we'd be uploading next run.
	cleanExit := false
	defer func() {
		if cleanExit {
			log.RemoveCurrentCrashStderrFile()
		}
	}()

	config, configErr := loadConfig(lg)

	switch {
	case *listScenarios:
		err = runListScenarios(lg)
	case *listFacilities:
		err = runListFacilities(lg)
	case *runSim != "":
		err = runSimulation(lg)
	case *replayMode:
		err = runReplay(config, configErr, lg)
	case *broadcastMessage != "":
		err = runBroadcast(lg)
	case *runServer:
		err = fmt.Errorf("-runserver has been removed; run the viceserver binary instead (it ships alongside vice)")
	case *showRoutes != "":
		err = runShowRoutes()
	case *listMaps != "":
		err = runListMaps(lg)
	default:
		err = runGUI(config, configErr, lg)
	}
	if err != nil {
		lg.Errorf("%v", err)
		if profiler != nil {
			profiler.Cleanup() // defers don't run with exit
		}
		// Controlled failure: remove this run's crash-stderr file so
		// the next run doesn't upload the lg.Errorf output above as a
		// fake "Crashed (stderr capture from prior run)" report.
		log.RemoveCurrentCrashStderrFile()
		os.Exit(1)
	}
	cleanExit = true
}

// Stats collects a few statistics related to rendering and time spent in
// various phases of the system.
type Stats struct {
	drawWindows renderer.Stats
	drawUI      renderer.Stats
	startTime   time.Time
	redraws     int
}

var startupMallocs uint64

func (stats Stats) LogValue() slog.Value {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	if startupMallocs == 0 { // first call
		startupMallocs = mem.Mallocs
	}

	elapsed := time.Since(stats.startTime).Seconds()
	mallocsPerSecond := float64(mem.Mallocs-startupMallocs) / elapsed

	return slog.GroupValue(
		slog.Float64("redraws_per_second", float64(stats.redraws)/time.Since(stats.startTime).Seconds()),
		slog.Float64("mallocs_per_second", mallocsPerSecond),
		slog.Int64("active_mallocs", int64(mem.Mallocs-mem.Frees)),
		slog.Int64("memory_in_use", int64(mem.HeapAlloc)),
		slog.Any("draw_windows", stats.drawWindows),
		slog.Any("draw_ui", stats.drawUI))
}
