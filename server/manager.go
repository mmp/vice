// server/manager.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package server

import (
	crand "crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

type SimManager struct {
	// scenarios is everything scenario.Load produced, swapped as a
	// unit by ReloadScenarios. It is held atomically rather than under
	// sm.mu so that readers, which run concurrently with RPC service,
	// never see a half-replaced set and don't have to lock to look at it.
	scenarios atomic.Pointer[scenario.Tables]

	// Active sessions
	sessionsByName  map[string]*simSession
	sessionsByToken map[string]*simSession

	// Helpers and such
	wxProvider      *wx.Provider
	sttReports      *sttReportStore       // nil unless the server saves STT reports
	navTraceUploads *navtrace.UploadStore // nil unless the server saves uploaded nav traces
	uploadNavTrace  func(trace []byte)    // see LaunchConfig.UploadNavTrace
	archive         func(path string)     // see LaunchConfig.Archive
	lg              *log.Logger

	// mu guards the session tables and every session's connections. It is
	// only held briefly: a session's mu (its sim's lock) is held for as long
	// as the sim takes over a request, so mu is never held while acquiring
	// one, lest one slow sim hold up every other. The lock order is a
	// session's mu, then mu, then an event stream's.
	mu        util.LoggingMutex
	startTime time.Time
	httpPort  int
	local     bool
}

///////////////////////////////////////////////////////////////////////////
// Constructor and Initialization

func NewSimManager(config LaunchConfig, tables *scenario.Tables, lg *log.Logger) *SimManager {
	sm := &SimManager{
		sessionsByName:  make(map[string]*simSession),
		sessionsByToken: make(map[string]*simSession),
		startTime:       time.Now(),
		local:           config.IsLocal,
		wxProvider:      wx.MakeProvider(config.ServerAddress, lg),
		navTraceUploads: config.NavTraceUploads,
		uploadNavTrace:  config.UploadNavTrace,
		archive:         config.Archive,
		lg:              lg,
	}
	sm.scenarios.Store(tables)

	if config.Archive != nil {
		s, err := newSTTReportStore(filepath.Join(lg.LogDir, STTReportDir), config.Archive, lg)
		if err != nil {
			lg.Errorf("Not saving STT reports: %v", err)
		} else {
			sm.sttReports = s
		}
	}

	sm.launchHTTPServer()

	return sm
}

///////////////////////////////////////////////////////////////////////////
// Session Management - Creating and Connecting to Sims

type NewSimRequest struct {
	sim.ScenarioSelection

	NewSimName string

	RequirePassword bool
	Password        string

	EnforceUniqueCallsignSuffix bool

	PilotErrorInterval float32
	PilotDelays        nav.PilotDelays

	Initials   string // Controller initials (e.g., "XX")
	Privileged bool
}

func MakeNewSimRequest() NewSimRequest {
	return NewSimRequest{
		NewSimName:         rand.Make().AdjectiveNoun(),
		PilotErrorInterval: 0,
		PilotDelays:        nav.BriefPilotDelays,
	}
}

// NewSimResult is what a controller who has just signed on to a sim is sent.
// It has none of the sim's sim.StaticState: the client builds that from its
// own copy of the scenario and facility files.
type NewSimResult struct {
	ControllerToken string

	// Selection is what the sim was created from, from which the client
	// builds the sim's static state.
	Selection sim.ScenarioSelection

	SimDescription string
	VFRRunways     map[av.ICAOAirportCode]av.Runway

	UserTCW          sim.TCW
	UserIsPrivileged bool // Whether this user has elevated privileges (can control any aircraft)

	// StateUpdate is the sim's state as the controller signs on.
	StateUpdate SimStateUpdate
}

const NewSimRPC = "SimManager.NewSim"

func (sm *SimManager) NewSim(req *NewSimRequest, result *NewSimResult) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	lg := sm.lg.With(slog.String("sim_name", req.NewSimName))

	nsc, err := sm.makeSimConfiguration(req, lg)
	if err != nil {
		return err
	}
	s := sim.NewSim(*nsc, lg)
	s.Activate(lg, sm.wxProvider)
	s.Prespawn()

	session := makeSimSession(req.NewSimName, req.Password, s, sm.lg)
	pos := s.ScenarioRootPosition()
	return sm.Add(session, result, pos, req.Initials, req.Privileged)
}

// makeSimConfiguration only accesses read-only SimManager members that are set at
// construction time; no mutex necessary.
func (sm *SimManager) makeSimConfiguration(req *NewSimRequest, lg *log.Logger) (*sim.NewSimConfiguration, error) {
	if err := sm.checkScenarioTrafficSource(req.Facility, req.GroupName, req.ScenarioName,
		req.LaunchConfig.TrafficSource); err != nil {
		lg.Errorf("%s/%s: %s traffic: %v", req.Facility, req.ScenarioName, req.LaunchConfig.TrafficSource, err)
		return nil, err
	}

	if err := req.LaunchConfig.Validate(); err != nil {
		lg.Warn("rejected launch config", slog.Any("launch_config", req.LaunchConfig))
		return nil, err
	}

	nsc, err := sm.scenarios.Load().NewSimConfiguration(req.ScenarioSelection, lg)
	if err != nil {
		lg.Errorf("%v", err)
		return nil, ErrInvalidSimConfiguration
	}

	nsc.Description = util.Select(sm.local, " "+req.ScenarioName, "@"+req.NewSimName+": "+req.ScenarioName)
	nsc.EnforceUniqueCallsignSuffix = req.EnforceUniqueCallsignSuffix
	nsc.PilotErrorInterval = req.PilotErrorInterval
	nsc.PilotDelays = req.PilotDelays
	nsc.WXProvider = sm.wxProvider

	return nsc, nil
}

type JoinSimRequest struct {
	SimName         string
	TCW             sim.TCW   // Which TCW to sign into
	SelectedTCPs    []sim.TCP // TCPs to consolidate (non-relief only)
	Initials        string    // Controller initials (e.g., "MP")
	Password        string
	Privileged      bool
	JoiningAsRelief bool
}

const ConnectToSimRPC = "SimManager.ConnectToSim"

func (sm *SimManager) ConnectToSim(req *JoinSimRequest, result *NewSimResult) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	sm.mu.Lock(sm.lg)
	session, ok := sm.sessionsByName[req.SimName]
	sm.mu.Unlock(sm.lg)
	if !ok {
		return ErrNoNamedSim
	}

	if session.password != "" && req.Password != session.password {
		return ErrInvalidPassword
	}

	var err error
	session.withSim(func() {
		var token string
		if token, err = sm.SignOn(session, req); err == nil {
			*result = *sm.BuildNewSimResult(session, req.TCW, token)
		}
	})
	return err
}

// makeControllerToken touches no sm.* fields beyond the logger and so
// does not require sm.mu.
func (sm *SimManager) makeControllerToken() string {
	var buf [16]byte
	if _, err := crand.Read(buf[:]); err != nil {
		sm.lg.Errorf("%v", err)
		return ""
	}
	return base64.StdEncoding.EncodeToString(buf[:])
}

// checkTCWAvailable checks if a TCW is available (not already occupied by a human).
// Returns ErrTCWAlreadyOccupied if the TCW is in use.
// Assumes SimManager lock is held.
func (sm *SimManager) checkTCWAvailable(ss *simSession, tcw sim.TCW) error {
	for _, conn := range ss.connectionsByToken {
		if conn.tcw == tcw {
			return ErrTCWAlreadyOccupied
		}
	}

	return nil
}

// BuildNewSimResult assembles what a controller that has just signed on is
// sent. The caller holds session.mu.
func (sm *SimManager) BuildNewSimResult(session *simSession, tcw sim.TCW, token string) *NewSimResult {
	sm.mu.Lock(sm.lg)
	activeTCWs := session.getActiveTCWs()
	sm.mu.Unlock(sm.lg)

	s := session.sim
	return &NewSimResult{
		ControllerToken:  token,
		Selection:        s.Selection,
		SimDescription:   s.State.SimDescription,
		VFRRunways:       maps.Clone(s.State.VFRRunways),
		UserTCW:          tcw,
		UserIsPrivileged: s.TCWIsPrivileged(tcw),
		StateUpdate:      SimStateUpdate{StateUpdate: s.GetStateUpdate(tcw), ActiveTCWs: activeTCWs},
	}
}

const AddLocalRPC = "SimManager.AddLocal"

type AddLocalRequest struct {
	Sim      *sim.Sim
	Initials string
}

// AddLocal runs a sim that the client restored from its saved state. Only a
// local server accepts one: the public server does not run sims that its
// clients made. A saved sim has nothing of what its configuration fixes, so
// that is built from the scenario and facility files again. If they changed
// since the sim was saved, it isn't restored.
func (sm *SimManager) AddLocal(req *AddLocalRequest, result *NewSimResult) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	if !sm.local {
		return ErrNotLocalServer
	}

	config, err := sm.scenarios.Load().NewSimConfiguration(req.Sim.Selection, sm.lg)
	if err != nil {
		sm.lg.Errorf("%v", err)
		return ErrInvalidSimConfiguration
	}
	if err := req.Sim.RestoreConfiguration(*config, sm.lg); err != nil {
		return err
	}

	req.Sim.Activate(sm.lg, sm.wxProvider)
	session := makeLocalSimSession(req.Sim, sm.lg)
	return sm.Add(session, result, req.Sim.ScenarioRootPosition(), req.Initials, false)
}

// Add starts running the session's sim, which has been activated, with the
// controller at initialTCP signed on.
func (sm *SimManager) Add(session *simSession, result *NewSimResult, initialTCP sim.ControlPosition, initials string,
	instructor bool) error {
	// The session's mu is held from when it is listed until its creator has
	// signed on, so that nobody else can sign on at the creator's TCW first.
	var err error
	session.withSim(func() {
		sm.mu.Lock(sm.lg)
		if _, ok := sm.sessionsByName[session.name]; ok && session.name != "" {
			sm.mu.Unlock(sm.lg)
			session.sim.Destroy()
			err = ErrDuplicateSimName
			return
		}
		// Empty sim name is just a local sim, so no problem with replacing it...
		sm.lg.Infof("%s: adding sim", session.name)
		sm.sessionsByName[session.name] = session
		sm.mu.Unlock(sm.lg)

		sm.startTraces(session)

		tcw := sim.TCW(initialTCP)
		joinReq := &JoinSimRequest{
			TCW:        tcw,
			Initials:   initials,
			Privileged: instructor,
		}
		var token string
		if token, err = sm.SignOn(session, joinReq); err == nil {
			*result = *sm.BuildNewSimResult(session, tcw, token)
		}
	})
	if err != nil {
		return err
	}

	go sm.runSimUpdateLoop(session)

	return nil
}

// startTraces has the session's sim record its aircraft's flights (see
// package navtrace). A local server uploads the traces of the aircraft that
// the user commanded, if it has a way to; the public server writes every
// trace under its log directory, if it has one. The caller holds the
// session's mu.
func (sm *SimManager) startTraces(session *simSession) {
	s := session.sim
	facility, scenario := s.Facility(), s.State.ScenarioName
	if sm.local {
		if sm.uploadNavTrace != nil {
			s.SetTraces(navtrace.NewUploadSession(facility, scenario, log.VCSRevision(), sm.uploadNavTrace))
		}
		return
	}

	if sm.lg.LogDir == "" {
		return
	}
	dir := filepath.Join(sm.lg.LogDir, "navtraces", navtrace.SessionDirName(time.Now(), facility, scenario))
	traces, err := navtrace.NewSession(dir, facility, scenario, log.VCSRevision(), sm.archive)
	if err != nil {
		sm.lg.Errorf("unable to record traces: %v", err)
		return
	}
	sm.lg.Infof("%s: recording traces to %s", session.name, dir)
	s.SetTraces(traces)
}

// runSimUpdateLoop runs the update loop for a sim session, handling idle
// timeout and cleanup.
func (sm *SimManager) runSimUpdateLoop(session *simSession) {
	defer sm.lg.CatchAndReportCrash()

	// Terminate idle Sims after 4 hours, but not local Sims.
	const simIdleLimit = 4 * time.Hour
	var idle time.Duration
	for {
		if !sm.local && !util.DebuggerIsRunning() {
			sm.CullIdleControllers(session)
		}

		session.withSim(func() {
			session.sim.Update()
			idle = session.sim.IdleTime()
		})
		if !sm.local && idle >= simIdleLimit {
			break
		}

		time.Sleep(100 * time.Millisecond)
	}

	sm.lg.Infof("%s: terminating sim after %s idle", session.name, idle)

	session.withSim(session.sim.Destroy)

	sm.mu.Lock(sm.lg)
	// Clean up all controllers for this sim
	for token, ss := range sm.sessionsByToken {
		if ss == session {
			delete(sm.sessionsByToken, token)
		}
	}
	delete(sm.sessionsByName, session.name)
	sm.mu.Unlock(sm.lg)
}

// CullIdleControllers warns the other controllers about a connection to the
// session that has gone quiet and signs it off once it has been quiet for
// long enough.
func (sm *SimManager) CullIdleControllers(ss *simSession) {
	var idle []string
	sm.mu.Lock(sm.lg)
	for token, conn := range ss.connectionsByToken {
		quiet := time.Since(conn.lastUpdateCall)
		if quiet <= StateUpdateWarn {
			continue
		}
		if !conn.warnedNoUpdateCalls {
			conn.warnedNoUpdateCalls = true
			ss.lg.Warnf("%s: no messages for %s", conn.tcw, StateUpdateWarn)
			ss.sim.PostEvent(sim.Event{
				Type: sim.StatusMessageEvent,
				WrittenText: fmt.Sprintf("%s (%s) has not been heard from for %s. Connection lost?",
					string(conn.tcw), conn.initials, StateUpdateWarn),
			})
		}
		if quiet > StateUpdateKick {
			ss.lg.Warnf("%s (%s): signing off idle controller", conn.tcw, conn.initials)
			idle = append(idle, token)
		}
	}
	sm.mu.Unlock(sm.lg)

	// Signing off takes the session's mu, which sm.mu is never held while
	// acquiring.
	for _, token := range idle {
		if err := sm.SignOff(token); err != nil {
			ss.lg.Errorf("error signing off idle controller: %v", err)
		}
	}
}

///////////////////////////////////////////////////////////////////////////
// Session Management - Sign On/Off

// SignOff disconnects the controller with the given token. The controller
// leaves with the session's mu held, so that nobody can sign on at their TCW
// until the sim is done with them leaving it.
func (sm *SimManager) SignOff(token string) error {
	sm.mu.Lock(sm.lg)
	session, ok := sm.sessionsByToken[token]
	sm.mu.Unlock(sm.lg)
	if !ok {
		return ErrNoSimForControllerToken
	}

	session.withSim(func() {
		sm.mu.Lock(sm.lg)
		// Someone else may have signed the controller off since the lookup.
		var result signOffResult
		var hasHumans bool
		if _, ok = sm.sessionsByToken[token]; ok {
			delete(sm.sessionsByToken, token)
			result, ok = session.signOff(token)
			hasHumans = session.hasHumans()
		}
		sm.mu.Unlock(sm.lg)
		if !ok {
			return
		}

		// Update pause state - may pause sim if no humans remain
		session.sim.SetPausedByServer(!hasHumans)

		// If this was the last user at the TCW, post messages and clear privileges
		if result.UsersAtTCW == 0 {
			var uncoveredPositions []sim.ControlPosition
			_ = session.applyLocked(func() error {
				session.sim.ClearSTTCommands(result.TCW)
				session.sim.SetPrivilegedTCW(result.TCW, false)
				uncoveredPositions = session.sim.GetPositionsForTCW(result.TCW)
				return nil
			})

			msg := string(result.TCW)
			if result.Initials != "" {
				msg += " (" + result.Initials + ")"
			}
			msg += " has signed off."
			session.sim.PostEvent(sim.Event{
				Type:        sim.StatusMessageEvent,
				WrittenText: msg,
			})

			// If there are uncovered positions, post an error message
			if len(uncoveredPositions) > 0 {
				tcpStrs := make([]string, len(uncoveredPositions))
				for i, tcp := range uncoveredPositions {
					tcpStrs[i] = string(tcp)
				}
				slices.Sort(tcpStrs)
				session.sim.PostEvent(sim.Event{
					Type:        sim.ErrorMessageEvent,
					WrittenText: "Uncovered positions: " + strings.Join(tcpStrs, ", "),
				})
			}
		}
	})
	if !ok {
		return ErrNoSimForControllerToken
	}
	return nil
}

// SignOn connects the controller req describes to the session and returns
// their token. The caller holds ss.mu, so that the TCW it finds free stays
// free until the controller has signed on at it.
func (sm *SimManager) SignOn(ss *simSession, req *JoinSimRequest) (string, error) {
	var eventSub *sim.EventsSubscription
	if req.JoiningAsRelief {
		// Relief mode: don't call sim.SignOn (position already signed in).
		// Relief controllers get their own event subscription
		eventSub = ss.sim.Subscribe()
	} else {
		sm.mu.Lock(sm.lg)
		err := sm.checkTCWAvailable(ss, req.TCW)
		sm.mu.Unlock(sm.lg)
		if err != nil {
			return "", err
		}

		var positions []sim.ControlPosition
		err = ss.applyLocked(func() error {
			if err := ss.sim.SignOn(req.TCW, req.SelectedTCPs); err != nil {
				return err
			}
			if req.Privileged {
				ss.sim.SetPrivilegedTCW(req.TCW, true)
			}
			positions = ss.sim.GetPositionsForTCW(req.TCW)
			return nil
		})
		if err != nil {
			return "", err
		}
		eventSub = ss.sim.Subscribe()

		// Post sign-on message
		msg := string(req.TCW) + " (" + req.Initials + ") has signed on for "
		msg += strings.Join(util.MapSlice(positions, func(p sim.ControlPosition) string { return string(p) }), ", ")
		msg += "."
		ss.sim.PostEvent(sim.Event{
			Type:        sim.StatusMessageEvent,
			WrittenText: msg,
		})
	}

	token := sm.makeControllerToken()
	sm.mu.Lock(sm.lg)
	ss.addHumanController(token, req.TCW, req.Initials, eventSub)
	sm.sessionsByToken[token] = ss
	hasHumans := ss.hasHumans()
	sm.mu.Unlock(sm.lg)

	// Update pause state - may unpause sim now that a human is connected
	ss.sim.SetPausedByServer(!hasHumans)

	return token, nil
}

///////////////////////////////////////////////////////////////////////////
// Controller Lookup and State Updates

const ConnectRPC = "SimManager.Connect"

// Connect checks that the client speaks this server's version of the RPC
// protocol and returns the sims that the server is running. A client with
// the same version has the same resources as the server, so the scenarios
// that the server offers are the ones the client loaded itself.
func (sm *SimManager) Connect(version int, running *map[string]*RunningSim) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	if version != ViceRPCVersion {
		return ErrRPCVersionMismatch
	}

	return sm.GetRunningSims(0, running)
}

type TCPConsolidation struct {
	sim.TCPConsolidation
	Initials []string // Server-layer addition: initials of signed-in controllers
}

func (s TCPConsolidation) IsOccupied() bool { return len(s.Initials) > 0 }

type RunningSim struct {
	GroupName            string
	ScenarioName         string
	RequirePassword      bool
	CurrentConsolidation map[sim.TCW]TCPConsolidation
}

const GetRunningSimsRPC = "SimManager.GetRunningSims"

func (sm *SimManager) GetRunningSims(_ int, result *map[string]*RunningSim) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	sm.mu.Lock(sm.lg)
	defer sm.mu.Unlock(sm.lg)

	running := make(map[string]*RunningSim)
	for name, ss := range sm.sessionsByName {
		running[name] = &RunningSim{
			GroupName:            ss.scenarioGroup,
			ScenarioName:         ss.scenario,
			RequirePassword:      ss.password != "",
			CurrentConsolidation: ss.getCurrentConsolidation(),
		}
	}

	*result = running
	return nil
}

// controllerContext holds the context for a connected controller, returned by LookupController.
// A nil value indicates the controller was not found.
type controllerContext struct {
	token    string
	tcw      sim.TCW
	initials string
	sim      *sim.Sim
	eventSub *sim.EventsSubscription
	session  *simSession
}

func (sm *SimManager) LookupController(token string) *controllerContext {
	sm.mu.Lock(sm.lg)
	defer sm.mu.Unlock(sm.lg)

	return sm.lookupController(token)
}

func (sm *SimManager) lookupController(token string) *controllerContext {
	if session, ok := sm.sessionsByToken[token]; ok {
		return session.makeControllerContext(token)
	}
	return nil
}

// GetStateUpdate is the main entry point for periodic state updates from a controller. It is a
// long-poll: when the caller's lastSentGen is already behind the sim's publication generation, it
// returns the current snapshot immediately; otherwise it parks until the sim publishes new state,
// the heartbeat timer fires, or the sim is destroyed.
func (sm *SimManager) GetStateUpdate(token string) (*SimStateUpdate, error) {
	sm.mu.Lock(sm.lg)
	ss, ok := sm.sessionsByToken[token]
	if !ok {
		sm.mu.Unlock(sm.lg)
		return nil, ErrNoSimForControllerToken
	}
	conn, ok := ss.connectionsByToken[token]
	if !ok {
		sm.mu.Unlock(sm.lg)
		return nil, ErrNoSimForControllerToken
	}

	conn.lastUpdateCall = time.Now()
	if conn.warnedNoUpdateCalls {
		conn.warnedNoUpdateCalls = false
		ss.lg.Warnf("%s(%s): connection re-established", conn.tcw, conn.initials)
		ss.sim.PostEvent(sim.Event{
			Type:        sim.StatusMessageEvent,
			WrittenText: fmt.Sprintf("%s (%s) is back online.", string(conn.tcw), conn.initials),
		})
	}
	tcw, eventSub, sinceGen := conn.tcw, conn.stateUpdateEventSub, conn.lastSentGen
	sm.mu.Unlock(sm.lg)

	update, err := ss.waitForStateUpdate(tcw, sinceGen)
	if err != nil {
		return nil, err
	}

	// The client may have signed off while we were waiting. Re-validate under
	// sm.mu before calling eventSub.Get(): signOff serializes Unsubscribe via
	// sm.mu, so this closes the lifecycle race that would otherwise produce
	// "Attempted to get with unregistered subscription" errors.
	sm.mu.Lock(sm.lg)
	var events []sim.Event
	if conn, ok := ss.connectionsByToken[token]; ok {
		conn.lastSentGen = uint64(update.GenerationIndex)
		events = eventSub.Get()
	}
	activeTCWs := ss.getActiveTCWs()
	sm.mu.Unlock(sm.lg)

	return &SimStateUpdate{StateUpdate: update, ActiveTCWs: activeTCWs, Events: events}, nil
}

// SimStateUpdate wraps sim.StateUpdate and adds server-specific fields.
type SimStateUpdate struct {
	sim.StateUpdate

	ActiveTCWs []sim.TCW
	Events     []sim.Event

	// Error from the sim, generally in response to a user command;
	// reserve the RPC error return value for legit RPC/network errors.
	SimErrorMessage string
}

// StateUpdateFor returns the state update that replies to a request the
// controller made: the sim's state as it is now, the events posted since the
// controller's last update, and the human controllers.
func (sm *SimManager) StateUpdateFor(c *controllerContext) SimStateUpdate {
	// Re-validate the connection before pulling events: the client may have
	// signed off (via SignOff or CullIdleControllers) between LookupController
	// and now, in which case c.eventSub.Unsubscribe() has already run.
	var events []sim.Event
	sm.mu.Lock(sm.lg)
	if _, ok := c.session.connectionsByToken[c.token]; ok {
		events = c.eventSub.Get()
	}
	activeTCWs := c.session.getActiveTCWs()
	sm.mu.Unlock(sm.lg)

	var update sim.StateUpdate
	c.session.withSim(func() { update = c.sim.GetStateUpdate(c.tcw) })

	return SimStateUpdate{StateUpdate: update, ActiveTCWs: activeTCWs, Events: events}
}

const GetSerializeSimJSONRPC = "SimManager.GetSerializeSimJSON"

func (sm *SimManager) GetSerializeSimJSON(token string, s *[]byte) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	c := sm.LookupController(token)
	if c == nil {
		return ErrNoSimForControllerToken
	}

	var err error
	c.session.withSim(func() { *s, err = c.sim.GetSerializeSimJSON() })
	return err
}

///////////////////////////////////////////////////////////////////////////
// Weather

func (sm *SimManager) GetPrecip(args wx.GetPrecipArgs, result *wx.GetPrecipResult) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	var err error
	result.Encoded, result.NextTime, err = sm.wxProvider.GetPrecip(args.Facility, args.Time)
	return err
}

func (sm *SimManager) GetAtmosGrid(args wx.GetAtmosArgs, result *wx.GetAtmosResult) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	var err error
	result.AtmosByPointSOA, result.Time, result.NextTime, err =
		sm.wxProvider.GetAtmosGrid(args.Facility, args.Time, args.WeatherStation)
	return err
}

// checkScenarioTrafficSource reports whether the named scenario exists and can be flown with the
// given traffic source. Which sources a scenario offers is the server's to decide: it is the one
// that knows which airline lists, timetables, and flight data are there. Don't take the client's
// word for any of it. The catalogs are init-immutable, so no mutex.
func (sm *SimManager) checkScenarioTrafficSource(facility, groupName, scenarioName string,
	src sim.TrafficSource) error {
	catalog, ok := sm.scenarios.Load().Catalogs[facility][groupName]
	if !ok {
		return ErrInvalidSimConfiguration
	}
	spec, ok := catalog.Scenarios[scenarioName]
	if !ok {
		return ErrInvalidSimConfiguration
	}
	if !slices.Contains(spec.TrafficSources, src) {
		return ErrInvalidTrafficSource
	}
	return nil
}

///////////////////////////////////////////////////////////////////////////
// Admin

type BroadcastMessage struct {
	Password string
	Message  string
}

const BroadcastRPC = "SimManager.Broadcast"

func (sm *SimManager) Broadcast(m *BroadcastMessage, _ *struct{}) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	pw, err := os.ReadFile("password")
	if err != nil {
		return err
	}

	password := strings.TrimRight(string(pw), "\n\r")
	if password != m.Password {
		return ErrInvalidPassword
	}

	sm.mu.Lock(sm.lg)
	defer sm.mu.Unlock(sm.lg)

	sm.lg.Warnf("Broadcasting message: %s", m.Message)

	for _, ss := range sm.sessionsByName {
		ss.sim.PostEvent(sim.Event{
			Type:        sim.ServerBroadcastMessageEvent,
			WrittenText: m.Message,
		})
	}
	return nil
}

///////////////////////////////////////////////////////////////////////////
// Reloading scenarios

type ReloadScenariosResult struct {
	// Errors holds the validation errors from the attempted load. When it
	// is non-empty nothing was replaced and the scenarios in use are
	// unchanged.
	Errors []string
}

const RecordPeakVFRTrafficRPC = "SimManager.RecordPeakVFRTraffic"

// RecordPeakVFRTraffic flies an hour of the VFR traffic of a scenario at its
// peak, apart from any sim that is running. It takes several seconds of work,
// so only a local server does it.
func (sm *SimManager) RecordPeakVFRTraffic(req *NewSimRequest, result *sim.VFRTrafficRecording) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	if !sm.local {
		sm.lg.Warnf("%s/%s: refused to record VFR traffic for a remote client", req.Facility, req.ScenarioName)
		return ErrInvalidSimConfiguration
	}
	nsc, err := sm.makeSimConfiguration(req, sm.lg)
	if err != nil {
		return err
	}
	*result = sim.RecordPeakVFRTraffic(*nsc, sm.lg)
	return nil
}

const ReloadScenariosRPC = "SimManager.ReloadScenarios"

// ReloadScenarios re-reads the scenario and facility configuration files
// from disk and, if they all validate, swaps them in for subsequent sims.
// Sims that are already running keep the scenario they were created with.
// Only a local server does it: its client reads the reloaded scenarios with
// Scenarios, which the clients of the public server cannot do.
func (sm *SimManager) ReloadScenarios(_ int, result *ReloadScenariosResult) (retErr error) {
	defer sm.lg.CatchAndReportCrashWithError(&retErr)

	if !sm.local {
		return ErrNotLocalServer
	}

	db.ReloadDB()

	var e util.ErrorLogger
	tables := scenario.Load(util.GetResourcesFS(), &e, sm.lg)

	if e.HaveErrors() {
		result.Errors = slices.Collect(e.Errors())
		return nil
	}

	sm.scenarios.Store(tables)

	sm.lg.Infof("Reloaded scenarios")
	return nil
}

// Scenarios returns the scenarios that the server creates sims from. The
// client of a local server reads them through this and not over RPC, since
// the two are in the same process. They are shared and must not be changed.
func (sm *SimManager) Scenarios() *scenario.Tables {
	return sm.scenarios.Load()
}
