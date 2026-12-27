// client/connectmgr.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/rpc"
	"strconv"
	"time"

	"github.com/mmp/vice/log"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"

	"github.com/brunoga/deep"
)

type ConnectionManager struct {
	lastRemoteServerAttempt time.Time
	remoteSimServerChan     chan *serverConnection

	serverRPCVersionMismatch bool
	// localOnly suppresses connecting to the public vice server; the
	// facility engineering tool works only against local scenarios.
	localOnly bool

	lastRunningSimsUpdate  time.Time
	updateRunningSimsCall  *pendingCall
	updateRunningSimsError error

	LocalServer   *Server
	RemoteServer  *Server
	serverAddress string

	// localManager is the local server's SimManager. The client reads its
	// scenarios from it: they are the remote server's as well, since a
	// server with the same RPC version has the same resources.
	localManager *server.SimManager
	// catalogs is the client's own copy of the scenarios' catalogs: the new
	// sim dialog changes the launch configurations in it.
	catalogs map[string]map[string]*scenario.Catalog

	// An overlay directory changes the resources of this vice and its local
	// server, not those of the remote server. With one set, remoteScenarios
	// holds the remote server's scenarios, loaded from the resources without
	// the overlay the first time they are needed, and remoteCatalogs the
	// client's copy of their catalogs.
	remoteScenarios *scenario.Tables
	remoteCatalogs  map[string]map[string]*scenario.Catalog

	// navTraces holds the traces that the local sim finished and that
	// Update has yet to look at; navTraceUploads holds the ones that Update
	// passed on for uploadNavTraces to send.
	navTraces       chan []byte
	navTraceUploads chan navTraceUpload

	client              *ControlClient
	connectionStartTime time.Time
	ttsEnabled          func() bool // Evaluated per command so the user's setting can change at runtime
	reportsEnabled      func() bool // Evaluated per report, like ttsEnabled
	reporterID          string      // server.STTLogArgs.ReporterID

	// benchmarkedModel is the speech recognition model that this
	// configuration last sent a benchmark of. Update writes it when
	// startSTTBenchmark's goroutine sends a model on sttBenchmarked.
	benchmarkedModel    *string
	sttBenchmarkStarted bool
	sttBenchmarked      chan string

	onNewClient func(*ControlClient)
	onError     func(error)
}

func MakeServerManager(serverAddress string, ttsEnabled, reportsEnabled func() bool, reporterID string,
	benchmarkedModel *string, lg *log.Logger, onNewClient func(*ControlClient),
	onError func(error)) (*ConnectionManager, util.ErrorLogger) {
	cm := &ConnectionManager{
		serverAddress:           serverAddress,
		lastRemoteServerAttempt: time.Now(),
		remoteSimServerChan:     TryConnectRemoteServer(serverAddress, lg),
		ttsEnabled:              ttsEnabled,
		reportsEnabled:          reportsEnabled,
		reporterID:              reporterID,
		benchmarkedModel:        benchmarkedModel,
		sttBenchmarked:          make(chan string, 1),
		navTraces:               make(chan []byte, maxQueuedNavTraces),
		navTraceUploads:         make(chan navTraceUpload, maxQueuedNavTraces),
		onNewClient:             onNewClient,
		onError:                 onError,
	}
	go uploadNavTraces(cm.navTraceUploads, lg)
	errorLogger := cm.launchLocalServer(serverAddress, lg)
	return cm, errorLogger
}

// MakeLocalServerManager is MakeServerManager without the connection to the
// public vice server: the facility engineering tool works entirely against
// the scenarios on the local disk, so attempting (and periodically retrying)
// a network connection would be pure noise.
func MakeLocalServerManager(ttsEnabled func() bool, lg *log.Logger,
	onNewClient func(*ControlClient), onError func(error)) (*ConnectionManager, util.ErrorLogger) {
	cm := &ConnectionManager{
		localOnly:      true,
		ttsEnabled:     ttsEnabled,
		reportsEnabled: func() bool { return false },
		onNewClient:    onNewClient,
		onError:        onError,
	}
	errorLogger := cm.launchLocalServer("", lg)
	return cm, errorLogger
}

func (cm *ConnectionManager) launchLocalServer(serverAddress string, lg *log.Logger) util.ErrorLogger {
	config := server.LaunchConfig{
		ServerAddress: serverAddress,
		IsLocal:       true,
	}
	if !cm.localOnly {
		config.UploadNavTrace = cm.queueNavTrace
	}
	localManager, rpcPort, errorLogger := server.LaunchServerAsync(config, lg)

	if !errorLogger.HaveErrors() {
		cm.localManager = localManager
		cm.catalogs = deep.MustCopy(localManager.Scenarios().Catalogs)

		// The local server is in this process, so the connection is always
		// TCP, even in the browser, where Go's network exists only inside
		// the program.
		hostname := net.JoinHostPort("localhost", strconv.Itoa(rpcPort))
		var client *RPCClient
		conn, err := net.Dial("tcp", hostname)
		if err == nil {
			client, err = makeRPCClient(conn, hostname, lg)
		}
		if err != nil {
			errorLogger.Error(err)
		} else {
			var running map[string]*server.RunningSim
			if err := client.CallWithTimeout(server.ConnectRPC, server.ViceRPCVersion, &running); err != nil {
				errorLogger.Error(err)
			} else {
				cm.LocalServer = &Server{
					RPCClient:   client,
					name:        "Local (Single controller)",
					runningSims: running,
				}
			}
		}
	}

	return errorLogger
}

// dropRemoteServer closes the remote server connection and forgets it, so the
// main loop reconnects. Closing matters: without it the abandoned client keeps
// its socket open, and the server holds the connection until an EOF that never
// arrives.
func (cm *ConnectionManager) dropRemoteServer() {
	if cm.RemoteServer != nil {
		cm.RemoteServer.Close()
		cm.RemoteServer = nil
	}
}

// maxQueuedNavTraces bounds how many finished traces wait in each of
// ConnectionManager's queues.
const maxQueuedNavTraces = 32

// navTraceUpload is a trace and the connection to send it on.
type navTraceUpload struct {
	remote *RPCClient
	trace  []byte
}

// queueNavTrace queues the trace of an aircraft that the user commanded in
// the local sim for Update to send. The local server's sim calls it from its
// own goroutine. If the queue is full, the trace is dropped.
func (cm *ConnectionManager) queueNavTrace(trace []byte) {
	select {
	case cm.navTraces <- trace:
	default:
	}
}

// sendNavTraces passes the queued traces to uploadNavTraces if the user
// allows reports and vice is connected to the remote server, and drops them
// otherwise.
func (cm *ConnectionManager) sendNavTraces() {
	for {
		select {
		case trace := <-cm.navTraces:
			if cm.RemoteServer == nil || !cm.reportsEnabled() {
				continue
			}
			select {
			case cm.navTraceUploads <- navTraceUpload{remote: cm.RemoteServer.RPCClient, trace: trace}:
			default:
			}
		default:
			return
		}
	}
}

// uploadNavTraces sends traces to the remote server one at a time, waiting a
// second after each reply, so that uploads take little of the network. It
// runs on its own goroutine because net/rpc writes a request to the socket
// before Go returns, which on a slow connection would stall the GUI.
func uploadNavTraces(uploads <-chan navTraceUpload, lg *log.Logger) {
	defer lg.CatchAndReportCrash()

	for u := range uploads {
		if err := u.remote.CallWithTimeout(server.ReportNavTraceRPC, &server.NavTraceUpload{Trace: u.trace}, nil); err != nil {
			lg.Infof("Uploading nav trace: %v", err)
		}
		time.Sleep(time.Second)
	}
}

func (cm *ConnectionManager) LoadLocalSim(s *sim.Sim, initials string, lg *log.Logger) (*ControlClient, error) {
	if cm.LocalServer == nil {
		return nil, errors.New("no local server to run the sim")
	}

	var result server.NewSimResult
	req := server.AddLocalRequest{Sim: s, Initials: initials}
	if err := cm.LocalServer.Call(server.AddLocalRPC, &req, &result); err != nil {
		return nil, TryDecodeError(err)
	}

	c, err := cm.makeControlClient(&result, cm.LocalServer, initials, lg)
	if err != nil {
		return nil, err
	}
	cm.client = c
	cm.connectionStartTime = time.Now()

	// STT reports go to the remote server.
	if cm.RemoteServer != nil {
		cm.client.SetRemoteServer(cm.RemoteServer.RPCClient)
	}

	return cm.client, nil
}

func (cm *ConnectionManager) CreateNewSim(config server.NewSimRequest, initials string, srv *Server, lg *log.Logger) error {
	var result server.NewSimResult

	if err := srv.CallWithTimeout(server.NewSimRPC, config, &result); err != nil {
		err = TryDecodeError(err)
		if err == server.ErrRPCTimeout || err == server.ErrRPCVersionMismatch || errors.Is(err, rpc.ErrShutdown) {
			// Problem with the connection to the remote server? Let the main
			// loop try to reconnect.
			cm.dropRemoteServer()
		}
		return err
	}
	return cm.handleSuccessfulConnection(result, srv, initials, lg)
}

// handleSuccessfulConnection handles the common logic for setting up a client
// connection after a successful RPC call to create or join a sim
func (cm *ConnectionManager) handleSuccessfulConnection(result server.NewSimResult, srv *Server,
	initials string, lg *log.Logger) error {
	c, err := cm.makeControlClient(&result, srv, initials, lg)
	if err != nil {
		// The server signed the user on, but the client cannot show the sim.
		if result.ControllerToken != "" {
			if err := srv.CallWithTimeout(server.SignOffRPC, result.ControllerToken, nil); err != nil {
				lg.Errorf("Error signing off from sim: %v", err)
			}
		}
		return err
	}

	if cm.client != nil {
		cm.client.Disconnect()
	}

	cm.client = c
	cm.connectionStartTime = time.Now()

	// STT reports go to the remote server, whether the sim is local or runs there.
	if cm.RemoteServer != nil {
		cm.client.SetRemoteServer(cm.RemoteServer.RPCClient)
	}

	if cm.onNewClient != nil {
		cm.onNewClient(cm.client)
	}
	return nil
}

// makeControlClient returns the client for a sim on srv that the user just
// signed on to. Most of the sim's state that is fixed once it starts is its
// static state, which the client builds from srv's scenarios the way that
// the server did, given what the sim was created from.
func (cm *ConnectionManager) makeControlClient(result *server.NewSimResult, srv *Server, initials string,
	lg *log.Logger) (*ControlClient, error) {
	scenarios := cm.scenarios(srv, lg)
	if scenarios == nil {
		return nil, ErrNoScenarioForSim
	}
	config, err := scenarios.NewSimConfiguration(result.Selection, lg)
	if err != nil {
		lg.Errorf("%v", err)
		return nil, ErrNoScenarioForSim
	}
	common := sim.CommonState{
		StaticState:    sim.MakeStaticState(*config),
		SimDescription: result.SimDescription,
		VFRRunways:     result.VFRRunways,
	}
	return NewControlClient(makeSimState(common, result), scenarios.Resources, result.ControllerToken,
		cm.ttsEnabled, cm.reportsEnabled, cm.reporterID, initials, srv.RPCClient, lg), nil
}

// scenarios returns the scenarios that srv creates sims from, as the client
// loaded them from its own resources. They are the local server's, unless
// there is an overlay directory and srv is the remote server.
func (cm *ConnectionManager) scenarios(srv *Server, lg *log.Logger) *scenario.Tables {
	if cm.localManager == nil {
		return nil
	}
	if srv == cm.LocalServer || !util.HaveResourcesOverlay() {
		return cm.localManager.Scenarios()
	}

	if cm.remoteScenarios == nil {
		var e util.ErrorLogger
		scenarios := scenario.Load(util.BaseResourcesFS(), &e, lg)
		if e.HaveErrors() {
			// The overlay also changes the aviation database, which the
			// scenarios are checked against, so this can fail.
			lg.Errorf("scenarios without the overlay directory: %s", e.String())
			return cm.localManager.Scenarios()
		}
		cm.remoteScenarios = scenarios
		cm.remoteCatalogs = deep.MustCopy(scenarios.Catalogs)
	}
	return cm.remoteScenarios
}

// Resources returns the file system that holds the resources that srv has,
// which this vice has as well.
func (cm *ConnectionManager) Resources(srv *Server, lg *log.Logger) fs.StatFS {
	if scenarios := cm.scenarios(srv, lg); scenarios != nil {
		return scenarios.Resources
	}
	return util.GetResourcesFS()
}

// ScenarioCatalogs returns the scenarios that sims can be created from on
// srv, by facility and then by scenario group.
func (cm *ConnectionManager) ScenarioCatalogs(srv *Server, lg *log.Logger) map[string]map[string]*scenario.Catalog {
	if scenarios := cm.scenarios(srv, lg); scenarios != nil && scenarios == cm.remoteScenarios {
		return cm.remoteCatalogs
	}
	return cm.catalogs
}

func (cm *ConnectionManager) Connected() bool {
	return cm.client != nil
}

// Client returns the client for the sim the user is connected to, or nil if
// there is none.
func (cm *ConnectionManager) Client() *ControlClient {
	return cm.client
}

func (cm *ConnectionManager) ConnectionStartTime() time.Time {
	if cm.client == nil {
		return time.Time{}
	} else {
		return cm.connectionStartTime
	}
}

func (cm *ConnectionManager) ClientIsLocal() bool {
	return cm.LocalServer != nil && cm.client != nil && cm.client.RPCClient() == cm.LocalServer.RPCClient
}

func (cm *ConnectionManager) Disconnect() {
	if cm.client != nil {
		cm.client.Disconnect()
		cm.client = nil
		if cm.onNewClient != nil {
			cm.onNewClient(nil)
		}
	}
}

func (cm *ConnectionManager) UpdateRunningSims() error {
	if cm.updateRunningSimsCall != nil && cm.updateRunningSimsCall.CheckFinished() {
		cm.updateRunningSimsCall.InvokeCallback(nil)
		cm.updateRunningSimsCall = nil
		err := cm.updateRunningSimsError
		cm.updateRunningSimsError = nil
		return err
	} else if time.Since(cm.lastRunningSimsUpdate) > 2*time.Second &&
		cm.RemoteServer != nil && cm.updateRunningSimsCall == nil {
		cm.lastRunningSimsUpdate = time.Now()

		var rs map[string]*server.RunningSim
		cm.updateRunningSimsError = nil
		cm.updateRunningSimsCall = makeRPCCall(cm.RemoteServer.Go(server.GetRunningSimsRPC, 0, &rs, nil),
			func(err error) {
				if err == nil {
					if cm.RemoteServer != nil {
						cm.RemoteServer.setRunningSims(rs)
					}
				} else {
					cm.updateRunningSimsError = err

					// Drop the server if we've lost the connection; the
					// main loop will attempt to reconnect.
					if util.IsRPCServerError(err) {
						cm.dropRemoteServer()
					}
				}
			})
	}
	return nil
}

func (cm *ConnectionManager) ConnectToSim(config server.JoinSimRequest, initials string, srv *Server, lg *log.Logger) error {
	var result server.NewSimResult
	if err := srv.CallWithTimeout(server.ConnectToSimRPC, config, &result); err != nil {
		err = TryDecodeError(err)
		if err == server.ErrRPCTimeout || err == server.ErrRPCVersionMismatch || errors.Is(err, rpc.ErrShutdown) {
			// Problem with the connection to the remote server? Let the main
			// loop try to reconnect.
			cm.dropRemoteServer()
		}
		return err
	}
	return cm.handleSuccessfulConnection(result, srv, initials, lg)
}

func (cm *ConnectionManager) Update(p audio.Engine, lg *log.Logger) {
	select {
	case remoteServerConn := <-cm.remoteSimServerChan:
		if err := remoteServerConn.Err; err != nil {
			lg.Info("Unable to connect to remote server", slog.Any("error", err))

			if err.Error() == server.ErrRPCVersionMismatch.Error() {
				cm.serverRPCVersionMismatch = true
				if cm.onError != nil {
					cm.onError(server.ErrRPCVersionMismatch)
				}
			}
			cm.RemoteServer = nil
		} else {
			cm.RemoteServer = remoteServerConn.Server
			// Update existing client with remote server for STT log reporting
			if cm.client != nil && cm.ClientIsLocal() {
				cm.client.SetRemoteServer(cm.RemoteServer.RPCClient)
			}
			// Set crash report client so crashes are reported to the remote server
			lg.SetCrashReportClient(cm.RemoteServer.RPCClient.Client)
		}

	default:
	}

	if cm.RemoteServer == nil && !cm.localOnly && time.Since(cm.lastRemoteServerAttempt) > 10*time.Second && !cm.serverRPCVersionMismatch {
		cm.lastRemoteServerAttempt = time.Now()
		cm.remoteSimServerChan = TryConnectRemoteServer(cm.serverAddress, lg)
	}

	cm.sendNavTraces()
	cm.startSTTBenchmark(lg)

	if cm.client != nil {
		client := cm.client
		client.GetUpdates(p,
			func(err error) {
				client.PostEvent(sim.Event{
					Type:        sim.StatusMessageEvent,
					WrittenText: "Error getting update from server: " + err.Error(),
				})
				if err == server.ErrRPCTimeout || util.IsRPCServerError(err) {
					// Disconnect (and its sign-off attempt) first: for a
					// multi-controller sim cm.client shares this connection with
					// the remote server, which dropRemoteServer then closes.
					if cm.client != nil {
						cm.client.Disconnect()
						cm.client = nil
					}
					cm.dropRemoteServer()
					if cm.onNewClient != nil {
						cm.onNewClient(nil)
					}
					if cm.onError != nil {
						cm.onError(server.ErrServerDisconnected)
					}
				} else if cm.onError != nil {
					cm.onError(err)
				}
			})
	}
}

///////////////////////////////////////////////////////////////////////////
// Server

// This is the client-side representation of a server (perhaps could be better-named...)
type Server struct {
	*RPCClient

	name        string
	runningSims map[string]*server.RunningSim
}

type serverConnection struct {
	Server *Server
	Err    error
}

func (s *Server) Close() error {
	return s.RPCClient.Close()
}

func (s *Server) setRunningSims(rs map[string]*server.RunningSim) {
	s.runningSims = rs
}

func (s *Server) GetRunningSims() map[string]*server.RunningSim {
	return s.runningSims
}

func getClient(hostname string, lg *log.Logger) (*RPCClient, error) {
	conn, err := util.DialServer(context.Background(), hostname)
	if err != nil {
		return nil, err
	}
	return makeRPCClient(conn, hostname, lg)
}

func makeRPCClient(conn net.Conn, hostname string, lg *log.Logger) (*RPCClient, error) {
	cc, err := util.MakeCompressedConn(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}

	codec := util.MakeMessagepackClientCodec(cc)
	codec = util.MakeLoggingClientCodec(hostname, codec, lg)
	return &RPCClient{rpc.NewClientWithCodec(codec)}, nil
}

func TryConnectRemoteServer(hostname string, lg *log.Logger) chan *serverConnection {
	ch := make(chan *serverConnection, 1)
	go func() {
		if client, err := getClient(hostname, lg); err != nil {
			ch <- &serverConnection{Err: err}
			return
		} else {
			var running map[string]*server.RunningSim
			if err := client.CallWithTimeout(server.ConnectRPC, server.ViceRPCVersion, &running); err != nil {
				// Close the dialed client; otherwise its socket stays open and
				// the server holds the connection until an EOF that never comes.
				client.Close()
				ch <- &serverConnection{Err: err}
			} else {
				ch <- &serverConnection{
					Server: &Server{
						RPCClient:   client,
						name:        "Network (Multi-controller)",
						runningSims: running,
					},
				}
			}
		}
	}()

	return ch
}

// ReportCrashesTo has lg send crash reports to the vice server at hostname,
// connecting only when there is a report to send. It is for programs that
// don't otherwise talk to the server; vice's own connection to it carries
// its crash reports.
func ReportCrashesTo(hostname string, lg *log.Logger) {
	lg.SetCrashReportDialer(func() (*rpc.Client, error) {
		// A crashing program is waiting on this, so don't leave it to the
		// operating system's much longer connection timeout.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, err := util.DialServer(ctx, hostname)
		if err != nil {
			return nil, err
		}
		c, err := makeRPCClient(conn, hostname, lg)
		if err != nil {
			return nil, err
		}
		return c.Client, nil
	})
}

func BroadcastMessage(hostname, msg, password string, lg *log.Logger) {
	client, err := getClient(hostname, lg)
	if err != nil {
		lg.Errorf("unable to get client for broadcast: %v", err)
		return
	}

	err = client.CallWithTimeout(server.BroadcastRPC, &server.BroadcastMessage{
		Password: password,
		Message:  msg,
	}, nil)

	if err != nil {
		lg.Errorf("broadcast error: %v", err)
	}
}

// ScenarioReload is an in-flight request for the local server to re-read the
// scenario and facility configuration files from disk. Loading them takes
// long enough to be worth not blocking a frame on, so the caller starts one
// with ConnectionManager.ReloadScenarios and polls Done until it can take
// the Result.
type ScenarioReload struct {
	cm     *ConnectionManager
	call   *rpc.Call
	result server.ReloadScenariosResult
}

// ReloadScenarios starts a scenario reload. Sims that are already running
// keep the scenario they were created with; the reloaded scenarios apply to
// sims created afterward.
func (cm *ConnectionManager) ReloadScenarios() *ScenarioReload {
	r := &ScenarioReload{cm: cm}
	r.call = cm.LocalServer.Go(server.ReloadScenariosRPC, 0, &r.result, nil)
	return r
}

func (r *ScenarioReload) Done() bool {
	select {
	case <-r.call.Done:
		return true
	default:
		return false
	}
}

// Result returns the outcome of a finished reload, adopting the reloaded
// scenario list if it validated. A non-empty Errors in the result means
// nothing changed on the server.
func (r *ScenarioReload) Result() (server.ReloadScenariosResult, error) {
	if err := r.call.Error; err != nil {
		return r.result, TryDecodeError(err)
	}
	if len(r.result.Errors) == 0 {
		r.cm.catalogs = deep.MustCopy(r.cm.localManager.Scenarios().Catalogs)
	}
	return r.result, nil
}

// VFRTrafficRun is an in-flight request for the server to record a scenario's
// peak VFR traffic. The caller starts one with Server.RecordPeakVFRTraffic and
// polls Done until it can take the Result.
type VFRTrafficRun struct {
	call   *rpc.Call
	result sim.VFRTrafficRecording
}

// RecordPeakVFRTraffic starts recording the peak VFR traffic of the scenario
// that req gives. It doesn't affect the sims that are running.
func (s *Server) RecordPeakVFRTraffic(req server.NewSimRequest) *VFRTrafficRun {
	r := &VFRTrafficRun{}
	r.call = s.Go(server.RecordPeakVFRTrafficRPC, &req, &r.result, nil)
	return r
}

// Done reports whether the recording is finished.
func (r *VFRTrafficRun) Done() bool {
	select {
	case <-r.call.Done:
		return true
	default:
		return false
	}
}

// Result returns the outcome of a finished run.
func (r *VFRTrafficRun) Result() (sim.VFRTrafficRecording, error) {
	return r.result, TryDecodeError(r.call.Error)
}
