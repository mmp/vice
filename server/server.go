// server/server.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package server

import (
	"net"
	"net/rpc"
	"os"
	"strconv"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/util"
)

// Version history 0-7 not explicitly recorded
// 8: STARSPane DCB improvements, added DCB font size control
// 9: correct STARSColors, so update brightness settings to compensate
// 10: stop being clever about JSON encoding Waypoint arrays to strings
// 11: expedite, intercept localizer, fix airspace serialization
// 12: set 0 DCB brightness to 50 (WAR not setting a default for it)
// 13: update departure handling for multi-controllers (and rename some members)
// 14: Aircraft ArrivalHandoffController -> WaypointHandoffController
// 15: audio engine rewrite
// 16: cleared/assigned alt for departures, minor nav changes
// 17: weather intensity default bool
// 18: STARS ATPA
// 19: runway waypoints now per-airport
// 20: "stars_config" and various scenario fields moved there, plus STARSFacilityAdaptation
// 21: STARS DCB drawing changes, so system list positions changed
// 22: draw points using triangles, remove some CommandBuffer commands
// 23: video map format update
// 24: packages, audio to platform, flight plan processing
// 25: remove ArrivalGroup/Index from Aircraft
// 26: make allow_long_scratchpad a single bool
// 27: rework prefs, videomaps
// 28: new departure flow
// 29: TFR cache
// 30: video map improvements
// 31: audio squelch for pilot readback
// 32: VFRs, custom spcs, pilot reported altitude, ...
// 33: VFRs v2
// 34: sim/server refactor, signon flow
// 35: VFRRunways in sim.State, METAR Wind struct changes
// 36: STARS center representation changes
// 37: rework STARS flight plan (et al)
// 38: rework STARS flight plan (et al) ongoing
// 39: speech v0.1
// 40: clean up what's transmitted server->client at initial connect/spawn, gob->msgpack
// 41: sim.State.SimStartTime
// 42: server.NewSimRequest.StartTime
// 43: WX rework (scrape, etc.)
// 44: store pane instances and split positions separately, rather than the entire DisplayNode hierarchy
// 45: Change STARSFacilityAdaptation to FacilityAdaptation
// 46: Remove token from video map fetch RPC, misc wx updates
// 47: pass PrimaryAirport to GetAtmosGrid RPC
// 48: release bump
// 49: STARS consolidation
// 50: rework State/StateUpdate management
// 51: preemptive before v0.13.3 release
// 52: STT
// 53: local STT
// 54: Move ControllerFrequency from NASFlightPlan to Aircraft
// 55: STT logging
// 56: STT iteration
// 57: rework contact radio transmission management
// 58: STT fin rev?
// 59: server-side flightstrip management
// 60: restructure scenario JSON
// 61: restructure config JSON
// 62: new route/waypoint options
// 63: stars [A]TPA brightness controls
// 64: stars datablock intervals
// 65: TFR ingest pipeline
// 66: Waypoint SpeedRestriction
// 67: visual approach v2
// 68: sim.Future{Field,Traffic}Checks -> map
// 69: METAR JSON shape: WindDir round-trips via custom Marshal/UnmarshalJSON; ICAO populated by Decode
// 70: scenario briefs
// 71: video map rework
// 72: ERAM Range now means vertical NM (not half-width)
// 73: Rand JSON shape changed (PCG32 fields → base64 of math/rand/v2 PCG state)
// 74: ERAM MCA, RA, TimeView prefs added
// 75: ERAM MCA/RA/TimeView positions moved to exported per-view Position fields
// 76: backfill ERAM BeaconCodeView and CheckList prefs (both were added without bumping the version, so 74/75 saves may have them zero-valued)
// 77: historical flight data: ScenarioSpec gained HistoricalFlightInterval/HaveHistoricalFlights, Sim gained StartTime, LaunchConfig gained enable maps
// 78: ScenarioSpec.HaveHistoricalFlights replaced by TrafficSources, the traffic sources the server will run the scenario with
// 79: backfill ERAM BeaconCodeView prefs again (makeDefaultPreferences never initialized them, so 76-78 saves have them zero-valued)
// 80: GetTrafficCounts RPC
// 81: ScenarioSpec.HistoricalFlightInterval replaced by HistoricalFlightIntervals, the stretches of time a facility's flight data actually covers
// 82: primary airport replaced by per-purpose settings: facility weather_station and system_altimeter, LaunchConfig.TimetableAirport
// 83: LaunchConfig's published traffic percentages replaced by rate scales
// 84: TrafficCountsResult gained AirportOperations, the preview's traffic totaled by airport
// 85: pregenerated FlightSchedule replaced the traffic providers; launch control rework: server-side launch slots, LaunchFlight-keyed launch/recycle RPCs, Create*/DeleteAircraft RPCs and LaunchConfig.Controller removed
// 86: airports gained print_departure_strips/print_arrival_strips
// 87: /delete, /land and /intercept moved from Waypoint.Flags into WaypointActions, renumbering the remaining flags
// 88: WaypointExtra gained LegOffset, how far along its leg a synthesized waypoint sits
// 89: departures are chosen when the runway is free rather than sequenced ahead
// 90: DepartureAircraft gained AirborneTime, when its takeoff-roll simulation lifts off
// 91: phrase arguments are tagged with their Go type name
// 92: updated resolution of airspace centers, etc. to lat-longs
// 93: ERAM altitude limits filters in preference sets
// 94: ERAM altitude limits filters adapted per control position and per scenario
// 95: pending point outs moved from Sim.PointOuts to NASFlightPlan.PointOuts
// 96: published arrivals are spaced per inbound flow by miles in trail: added Sim.ArrivalLaunches
// 97: removed aviation.FlightPlan removed
// 98: reworked TTS and pilot transmission flow
// 100: published arrival spacing looks ahead along the flow: Sim.ArrivalLaunches holds each flow's last launch
// 101: FDAM TCP-specific leader directions moved from FDAMLeaderLineEvent to FlightPlan.FDAMLeaderLineDirections
// 102: reworked ATPA volume generation / matching; 2.5nm reduced separation is per runway
// 103: CIDAllocator tracks CIDs with per-set bit vectors
// 104: ERAM assorted additions
// 105: pilot delays are chosen per sim: NewSimRequest.PilotDelays, Sim.PilotDelays, and nav.Nav.Delays
// 106: CommonState.ATISAirports
// 107: arrivals and overflights wait at their spawn points for separation from their flow's last launch: added Sim.InboundLaunches and Sim.ReadyInbounds
// 108: radar images come from the GetPrecip RPC instead of signed GCS URLs
// 109: Added Group and Index to HeldArrival
// 110: speech recognition is rasr-parakeet-v1: renamed the Whisper fields of STTLogArgs and AircraftCommandsArgs, added STTLogArgs.RetryTranscript, removed ReportWhisperBenchmark
// 111: added ReportSTTBenchmark
// 112: added Arrival.HoldingFix and HeldArrival.HandoffTo; moved HeldArrival Group and Index to Aircraft
// 114: added Track.OnHeadingLeg
// 115: added Track.STARRunwayFixes; LaunchFlight.VFRRouteAirport and VFRRouteIndex; DerivedState.OnFrequency
// 116: STTLogArgs.WAV replaced by STTLogArgs.FLAC
// 117: Aircraft.TypeOfFlight replaced by nav.FlightState.Progress; Track.DepartedHere; OnFrequencyAircraft.Phase and DepartedHere
// 118: FlightPlan.CoastSuspendIndex replaced by FlightPlan.CoastSuspendTime
// 119: Instructions.AskedForAirportFrequency, GoAround, and Release.Hold/Uncontrolled moved to Aircraft; Instructions.WentAround; nav.Requests moved out of nav.Instructions
// 120: OnFrequencyAircraft.Approach, the approach's full name, replaced by ApproachId; Groundspeed replaced by IAS; added the pilot's requests and sightings; STTLogArgs.Facility and ScenarioName
// 121: static sim state is built from the resources: not sent to clients, not saved
// 122: added Override to flight plan and handoff RPC argument structs
// 123: flight strip RPCs return a state update
const ViceSerializeVersion = 123

const ViceServerAddress = "vice.pharr.org"
const ViceServerPort = 8000 - 90 + ViceRPCVersion
const ViceRPCVersion = ViceSerializeVersion
const ViceHTTPServerPort = 6502

// rpcConnIdleTimeout bounds how long the public server waits for the next
// request on an accepted connection before dropping it. Clients poll for
// updates continuously, so a connection quiet this long has been abandoned.
const rpcConnIdleTimeout = 10 * time.Minute

// rpcConnWriteTimeout bounds how long a reply may block on a peer that has
// stopped reading its socket. Without it the write waits forever, pinning the
// handler's goroutine and the connection's compression buffers, and net/rpc
// never closes a codec whose handlers haven't returned.
const rpcConnWriteTimeout = time.Minute

type LaunchConfig struct {
	Port          int    // if 0, finds an open one
	ServerAddress string // address to use for remote TTS provider
	IsLocal       bool

	// NavTraceUploads saves the nav traces that clients upload; the server
	// only drops them if it is nil.
	NavTraceUploads *navtrace.UploadStore

	// UploadNavTrace, for a local server, uploads the trace of an aircraft
	// that the user commanded (see navtrace.NewUploadSession). A local
	// server without it records no traces.
	UploadNavTrace func(trace []byte)

	// Archive, if set, takes the path of each nav trace and STT report file
	// that the server finishes writing, to keep the file elsewhere. It may
	// remove the file. A server saves STT reports only if it has an Archive;
	// otherwise it only logs them.
	Archive func(path string)
}

func LaunchServer(config LaunchConfig, lg *log.Logger) {
	util.InitFlightRecorder(lg)
	util.MonitorCPUUsage(95, false /* don't panic if wedged */, lg)
	util.MonitorMemoryUsage(512 /* trigger MB */, 64 /* delta MB */, lg)

	_, _, server, e := makeServer(config, lg)
	if e.HaveErrors() {
		e.PrintErrors(lg)
		os.Exit(1)
	}
	server()
}

// LaunchServerAsync starts a server on its own goroutine and returns its
// SimManager and the port it listens on. The SimManager is for a client in
// the same process to read the server's scenarios from.
func LaunchServerAsync(config LaunchConfig, lg *log.Logger) (*SimManager, int, util.ErrorLogger) {
	sm, rpcPort, server, e := makeServer(config, lg)
	if e.HaveErrors() {
		return nil, 0, e
	}

	go server()

	return sm, rpcPort, e
}

func makeServer(config LaunchConfig, lg *log.Logger) (*SimManager, int, func(), util.ErrorLogger) {
	var listener net.Listener
	var err error
	var errorLogger util.ErrorLogger
	var rpcPort int
	if config.Port == 0 {
		if listener, err = net.Listen("tcp", ":0"); err != nil {
			errorLogger.Error(err)
			return nil, 0, nil, errorLogger
		}
		rpcPort = listener.Addr().(*net.TCPAddr).Port
	} else if listener, err = net.Listen("tcp", ":"+strconv.Itoa(config.Port)); err == nil {
		rpcPort = config.Port
	} else {
		errorLogger.Error(err)
		return nil, 0, nil, errorLogger
	}

	tables := scenario.Load(util.GetResourcesFS(), &errorLogger, lg)
	if errorLogger.HaveErrors() {
		return nil, 0, nil, errorLogger
	}

	sm := NewSimManager(config, tables, lg)

	serverFunc := func() {
		server := rpc.NewServer()

		if err := server.Register(sm); err != nil {
			lg.Errorf("unable to register SimManager: %v", err)
			os.Exit(1)
		}
		if err := server.RegisterName("Sim", &dispatcher{sm: sm}); err != nil {
			lg.Errorf("unable to register dispatcher: %v", err)
			os.Exit(1)
		}

		lg.Infof("Listening on %+v", listener)

		for {
			conn, err := listener.Accept()
			if err != nil {
				lg.Errorf("Accept error: %v", err)
				continue
			}
			lg.Infof("%s: new connection", conn.RemoteAddr())

			// The public server drops connections whose peer has stopped
			// sending or stopped reading: a client that crashed or dropped off
			// the network leaves its socket open, and ServeCodec would
			// otherwise hold the connection (and its compression buffers) until
			// an EOF that never comes. Local servers accept only their own
			// client, which may sit idle on the scenario-selection screen, so
			// they are left untimed.
			c := net.Conn(conn)
			if !config.IsLocal {
				c = util.MakeTimeoutConn(conn, rpcConnIdleTimeout, rpcConnWriteTimeout)
			}

			if cc, err := util.MakeCompressedConn(util.MakeLoggingConn(c, lg)); err != nil {
				lg.Errorf("MakeCompressedConn: %v", err)
			} else {
				codec := util.MakeMessagepackServerCodec(cc, lg)
				codec = util.MakeLoggingServerCodec(conn.RemoteAddr().String(), codec, lg)
				go server.ServeCodec(codec)
			}
		}
	}

	return sm, rpcPort, serverFunc, errorLogger
}
