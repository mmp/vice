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
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/traffic"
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
	Facility     string
	NewSimName   string
	GroupName    string
	ScenarioName string

	ScenarioSpec *scenario.Spec
	StartTime    time.Time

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

type NewSimResult struct {
	SimState        *SimState
	ControllerToken string
}

// SimState wraps sim.UserState and adds server-specific fields.
type SimState struct {
	sim.UserState

	// User-related items not managed by the Sim.
	UserTCW                             sim.TCW
	ActiveTCWs                          []sim.TCW
	ControllerVideoMaps                 []string
	ControllerDefaultVideoMaps          []string
	ControllerMonitoredBeaconCodeBlocks []av.Squawk
	ControllerVideoMapFile              string
	VideoMapLibraryHashes               map[string][]byte

	UserIsPrivileged bool // Whether this user has elevated privileges (can control any aircraft)

	FlightStripACIDs []sim.ACID

	// NextPilotTransmission is what the controller is to hear next from a
	// pilot calling them, if any.
	NextPilotTransmission *sim.PilotTransmission
}

// TCWIsPrivileged returns whether the given TCW has elevated privileges.
// Note: only the current user's TCW should be passed; this is for API compatibility.
func (ss *SimState) TCWIsPrivileged(tcw sim.TCW) bool {
	return ss.UserIsPrivileged
}

const NewSimRPC = "SimManager.NewSim"

func (sm *SimManager) NewSim(req *NewSimRequest, result *NewSimResult) error {
	defer sm.lg.CatchAndReportCrash()

	lg := sm.lg.With(slog.String("sim_name", req.NewSimName))

	nsc, err := sm.makeSimConfiguration(req, lg)
	if err != nil {
		return err
	}
	s := sim.NewSim(*nsc, lg)
	s.Activate(lg, sm.wxProvider)
	s.Prespawn()

	session := makeSimSession(req.NewSimName, req.GroupName, req.ScenarioName, req.Password, s, sm.lg)
	pos := s.ScenarioRootPosition()
	return sm.Add(session, result, pos, req.Initials, req.Privileged)
}

// makeSimConfiguration only accesses read-only SimManager members that are set at
// construction time; no mutex necessary.
func (sm *SimManager) makeSimConfiguration(req *NewSimRequest, lg *log.Logger) (*sim.NewSimConfiguration, error) {
	tables := sm.scenarios.Load()
	facility, ok := tables.Groups[req.Facility]
	if !ok {
		lg.Errorf("%s: unknown facility", req.Facility)
		return nil, ErrInvalidSimConfiguration
	}
	sg, ok := facility[req.GroupName]
	if !ok {
		lg.Errorf("%s: unknown scenario group", req.GroupName)
		return nil, ErrInvalidSimConfiguration
	}

	if err := sm.checkScenarioTrafficSource(req.Facility, req.GroupName, req.ScenarioName,
		req.ScenarioSpec.LaunchConfig.TrafficSource); err != nil {
		lg.Errorf("%s/%s: %s traffic: %v", req.Facility, req.ScenarioName,
			req.ScenarioSpec.LaunchConfig.TrafficSource, err)
		return nil, err
	}

	if err := req.ScenarioSpec.LaunchConfig.Validate(); err != nil {
		lg.Warn("rejected launch config", slog.Any("launch_config", req.ScenarioSpec.LaunchConfig))
		return nil, err
	}

	nsc, err := sg.NewSimConfiguration(req.ScenarioName, req.ScenarioSpec.LaunchConfig)
	if err != nil {
		lg.Errorf("%s: %v", req.ScenarioName, err)
		return nil, ErrInvalidSimConfiguration
	}

	briefMarkdown, err := tables.Briefs.LoadBrief(req.Facility)
	if err != nil {
		lg.Warnf("unable to load brief for %q: %v", req.Facility, err)
	}

	nsc.Description = util.Select(sm.local, " "+req.ScenarioName, "@"+req.NewSimName+": "+req.ScenarioName)
	nsc.Brief = briefMarkdown
	nsc.EnforceUniqueCallsignSuffix = req.EnforceUniqueCallsignSuffix
	nsc.PilotErrorInterval = req.PilotErrorInterval
	nsc.PilotDelays = req.PilotDelays
	nsc.WXProvider = sm.wxProvider
	nsc.Emergencies = tables.Emergencies
	nsc.StartTime = req.StartTime

	// Look up historical TFRs for this facility and time.
	artcc := sg.ARTCC
	if artcc == "" {
		artcc = db.DB.ARTCCForFacility(req.Facility)
	}
	if artcc != "" {
		var err error
		if db.DB.IsARTCC(req.Facility) {
			nsc.TFRs, err = wx.GetCachedTFRsForARTCC(artcc, req.StartTime)
		} else {
			nsc.TFRs, err = wx.GetCachedTFRsForTRACON(artcc, nsc.Center, nsc.Range, req.StartTime)
		}
		if err != nil {
			lg.Warnf("unable to load TFRs for %s: %v", artcc, err)
		}
	}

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

func (sm *SimManager) ConnectToSim(req *JoinSimRequest, result *NewSimResult) error {
	defer sm.lg.CatchAndReportCrash()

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
	state := &SimState{
		UserState:  *s.GetUserState(),
		UserTCW:    tcw,
		ActiveTCWs: activeTCWs,
	}
	state.ControllerVideoMaps, state.ControllerDefaultVideoMaps, state.ControllerMonitoredBeaconCodeBlocks =
		s.GetControllerVideoMaps(tcw)
	state.ControllerVideoMapFile = s.GetControllerVideoMapFile(tcw)
	state.UserIsPrivileged = s.TCWIsPrivileged(tcw)
	facility := s.Facility()

	// Collect hashes for every video map file the client may need: the
	// controller's primary file plus any referenced by the scenario brief.
	hashes := make(map[string][]byte)
	tables := sm.scenarios.Load()
	maps.Copy(hashes, tables.Briefs.VideoMapHashes(facility))
	if vmFile := state.ControllerVideoMapFile; vmFile != "" {
		if _, present := hashes[vmFile]; !present {
			if spec, ok := tables.MapSpecs[vmFile]; ok {
				if h, err := spec.Hash(); err == nil {
					hashes[vmFile] = h
				}
			}
		}
	}
	state.VideoMapLibraryHashes = hashes

	return &NewSimResult{SimState: state, ControllerToken: token}
}

const AddLocalRPC = "SimManager.AddLocal"

type AddLocalRequest struct {
	Sim      *sim.Sim
	Initials string
}

func (sm *SimManager) AddLocal(req *AddLocalRequest, result *NewSimResult) error {
	defer sm.lg.CatchAndReportCrash()

	req.Sim.Activate(sm.lg, sm.wxProvider)
	session := makeLocalSimSession(req.Sim, sm.lg)
	if !sm.local {
		sm.lg.Errorf("Called AddLocal with sm.local == false")
	}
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

type ConnectResult struct {
	ScenarioCatalogs map[string]map[string]*scenario.Catalog
	RunningSims      map[string]*RunningSim
}

const ConnectRPC = "SimManager.Connect"

func (sm *SimManager) Connect(version int, result *ConnectResult) error {
	defer sm.lg.CatchAndReportCrash()

	if version != ViceRPCVersion {
		return ErrRPCVersionMismatch
	}

	if err := sm.GetRunningSims(0, &result.RunningSims); err != nil {
		return err
	}

	result.ScenarioCatalogs = sm.scenarios.Load().Catalogs

	return nil
}

type TCPConsolidation struct {
	sim.TCPConsolidation
	Initials []string // Server-layer addition: initials of signed-in controllers
}

func (s TCPConsolidation) IsOccupied() bool { return len(s.Initials) > 0 }

type RunningSim struct {
	GroupName                    string
	ScenarioName                 string
	RequirePassword              bool
	ScenarioDefaultConsolidation map[sim.TCP][]sim.TCP
	CurrentConsolidation         map[sim.TCW]TCPConsolidation
}

const GetRunningSimsRPC = "SimManager.GetRunningSims"

func (sm *SimManager) GetRunningSims(_ int, result *map[string]*RunningSim) error {
	defer sm.lg.CatchAndReportCrash()

	sm.mu.Lock(sm.lg)
	defer sm.mu.Unlock(sm.lg)

	running := make(map[string]*RunningSim)
	for name, ss := range sm.sessionsByName {
		running[name] = &RunningSim{
			GroupName:                    ss.scenarioGroup,
			ScenarioName:                 ss.scenario,
			RequirePassword:              ss.password != "",
			ScenarioDefaultConsolidation: ss.defaultConsolidation,
			CurrentConsolidation:         ss.getCurrentConsolidation(),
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

// Apply applies the update to the state, including server-specific fields.
// The caller is responsible for delivering su.Events to consumers.
func (su *SimStateUpdate) Apply(state *SimState) {
	// Make sure the generation index is above the current index so that if
	// updates are returned out of order we ignore stale ones.
	if state.GenerationIndex < su.GenerationIndex {
		state.DynamicState = su.DynamicState
		state.DerivedState = su.DerivedState
		state.NextPilotTransmission = su.NextPilotTransmission
	}

	state.ActiveTCWs = su.ActiveTCWs
	state.FlightStripACIDs = su.FlightStripACIDs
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

func (sm *SimManager) GetSerializeSimJSON(token string, s *[]byte) error {
	defer sm.lg.CatchAndReportCrash()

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

func (sm *SimManager) GetPrecip(args wx.GetPrecipArgs, result *wx.GetPrecipResult) error {
	defer sm.lg.CatchAndReportCrash()

	var err error
	result.Encoded, result.NextTime, err = sm.wxProvider.GetPrecip(args.Facility, args.Time)
	return err
}

func (sm *SimManager) GetAtmosGrid(args wx.GetAtmosArgs, result *wx.GetAtmosResult) error {
	defer sm.lg.CatchAndReportCrash()

	var err error
	result.AtmosByPointSOA, result.Time, result.NextTime, err =
		sm.wxProvider.GetAtmosGrid(args.Facility, args.Time, args.WeatherStation)
	return err
}

///////////////////////////////////////////////////////////////////////////
// Traffic preview

const GetTrafficCountsRPC = "SimManager.GetTrafficCounts"

type TrafficCountsArgs struct {
	Facility     string
	GroupName    string
	ScenarioName string
	StartTime    time.Time
	LaunchConfig sim.LaunchConfig
}

// TrafficCountsResult holds one count per minute over the window
// sim.TrafficCounts covers, which begins sim.TrafficCountsPad before the
// requested start time, plus the same traffic totaled by airport.
type TrafficCountsResult struct {
	Departures        []uint16
	Arrivals          []uint16
	AirportOperations map[av.ICAOAirportCode]int
}

// GetTrafficCounts reports how much published traffic a scenario would fly starting at a given
// time.
//
// Like makeSimConfiguration, this touches no session state: the scenario catalogs are set at
// construction and read-only after it, the flight data cache carries its own lock, and the launch
// config it works from arrived with the request. So it doesn't acquire sm.mu, and several clients
// previewing at once don't wait on each other or on the sims the server is running.
func (sm *SimManager) GetTrafficCounts(args *TrafficCountsArgs, result *TrafficCountsResult) error {
	defer sm.lg.CatchAndReportCrash()

	if err := sm.checkScenarioTrafficSource(args.Facility, args.GroupName, args.ScenarioName,
		args.LaunchConfig.TrafficSource); err != nil {
		return err
	}

	var historical []traffic.Flight
	var err error
	if args.LaunchConfig.TrafficSource == sim.TrafficSourceHistorical {
		historical, err = traffic.ReadFlightDataCellsAround(util.GetResourcesFS(),
			traffic.FlightDataCells(args.LaunchConfig.IFRAirports()), args.StartTime)
		if err != nil {
			return err
		}
	}

	result.Departures, result.Arrivals, result.AirportOperations, err =
		sim.TrafficCounts(&args.LaunchConfig, args.StartTime, historical)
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

const ReloadScenarioBriefRPC = "SimManager.ReloadScenarioBrief"

type ReloadScenarioBriefArgs struct {
	Facility string
}

type ReloadScenarioBriefResult struct {
	Markdown string
}

// ReloadScenarioBrief returns the current on-disk contents of the brief
// file for the given facility. It does not parse, validate, cache, or
// propagate the result; the client is responsible for parsing the
// markdown, validating videomap references against its local cache, and
// rendering. Briefs are validated server-side only at startup
// (scenario.Load).
func (sm *SimManager) ReloadScenarioBrief(args ReloadScenarioBriefArgs, result *ReloadScenarioBriefResult) error {
	defer sm.lg.CatchAndReportCrash()

	facility := strings.ToUpper(args.Facility)

	content, err := sm.scenarios.Load().Briefs.LoadBrief(facility)
	if err != nil {
		return fmt.Errorf("failed to load brief for %q: %w", facility, err)
	}
	if content == "" {
		return fmt.Errorf("no brief loaded for facility %q", facility)
	}
	result.Markdown = content
	return nil
}

///////////////////////////////////////////////////////////////////////////
// Admin

type BroadcastMessage struct {
	Password string
	Message  string
}

const BroadcastRPC = "SimManager.Broadcast"

func (sm *SimManager) Broadcast(m *BroadcastMessage, _ *struct{}) error {
	defer sm.lg.CatchAndReportCrash()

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
// Crash Reporting

// ReportCrash receives crash reports from clients and logs them.
// This RPC does not require a controller token.
func (sm *SimManager) ReportCrash(report *log.CrashReport, _ *struct{}) error {
	defer sm.lg.CatchAndReportCrash()

	sm.lg.Warn("Received crash report from client",
		slog.String("cpu_model", report.System.CPUModel),
		slog.String("gpu_renderer", report.System.GPURenderer),
		slog.Time("crash_time", report.Timestamp))

	// Save the crash report to disk
	fn := filepath.Join(sm.lg.LogDir, "client-crash-"+report.Timestamp.Format(time.RFC3339)+".txt")
	if err := os.WriteFile(fn, []byte(report.Report), 0o600); err != nil {
		sm.lg.Errorf("Failed to write crash report: %v", err)
	}

	return nil
}

///////////////////////////////////////////////////////////////////////////
// STT Log Reporting

// STTLogArgs is what a client reports about a voice transmission when the
// user allows it: the speech recognizer's result that vice acted on, what
// vice needs to transcribe and decode it again, and its audio.
type STTLogArgs struct {
	SessionID           string // Random ID that each run of vice picks, to group its reports
	ReporterID          string // Random ID that each vice configuration keeps, to group its reports across runs
	Revision            string // log.VCSRevision of the vice that transcribed and decoded the transmission
	Callsign            string
	Commands            string
	STTDuration         time.Duration
	AudioDuration       time.Duration
	PTTRelease          time.Duration // How much audio the microphone had delivered at the key release; 0 if unknown
	Transcript          string
	RetryTranscript     *string // stt.TestFile.RetryTranscript
	Processor           string
	Model               string
	ControllerRadioName string
	AircraftContext     map[string]stt.Aircraft
	STTDebugLogs        []string
	WAV                 []byte // The audio, as a 16 kHz mono 16-bit WAV file
}

const ReportSTTLogRPC = "SimManager.ReportSTTLog"

// ReportSTTLog logs a client's report of a voice transmission and, if the
// server saves reports, saves it with its audio.
func (sm *SimManager) ReportSTTLog(args *STTLogArgs, _ *struct{}) error {
	defer sm.lg.CatchAndReportCrash()

	// The report has the rest: the aircraft context, the decoder's log, and
	// the audio.
	sm.lg.Info("STT command",
		slog.String("session_id", args.SessionID),
		slog.String("callsign", args.Callsign),
		slog.String("command", args.Commands),
		slog.String("transcript", args.Transcript))

	if sm.sttReports != nil {
		sm.sttReports.Save(args)
	}

	return nil
}

// STTBenchmarkReport is what a client reports, when the user allows it,
// about how long its speech recognition model takes to transcribe a fixed
// clip of silence.
type STTBenchmarkReport struct {
	SessionID     string // STTLogArgs.SessionID
	ReporterID    string // STTLogArgs.ReporterID
	Revision      string // log.VCSRevision of the vice that ran the benchmark
	Model         string
	Processor     string // STTLogArgs.Processor
	GPUDriver     string // Empty if the model ran on the CPU
	CPU           string
	CPUCores      int
	OS            string
	Arch          string
	AudioDuration time.Duration
	Runs          []time.Duration // The first includes the one-time costs that a new clip length incurs
}

const ReportSTTBenchmarkRPC = "SimManager.ReportSTTBenchmark"

// ReportSTTBenchmark logs a client's speech recognition benchmark.
func (sm *SimManager) ReportSTTBenchmark(r *STTBenchmarkReport, _ *struct{}) error {
	defer sm.lg.CatchAndReportCrash()

	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	sm.lg.Info("STT benchmark",
		slog.String("session_id", r.SessionID),
		slog.String("reporter_id", r.ReporterID),
		slog.String("revision", r.Revision),
		slog.String("model", r.Model),
		slog.String("processor", r.Processor),
		slog.String("gpu_driver", r.GPUDriver),
		slog.String("cpu", r.CPU),
		slog.Int("cpu_cores", r.CPUCores),
		slog.String("os", r.OS),
		slog.String("arch", r.Arch),
		slog.Float64("audio_ms", ms(r.AudioDuration)),
		slog.Any("runs_ms", util.MapSlice(r.Runs, ms)))

	return nil
}

///////////////////////////////////////////////////////////////////////////
// Nav trace uploads

// NavTraceUpload is the trace that a client's local sim recorded of an
// aircraft that the user commanded.
type NavTraceUpload struct {
	Trace []byte // Gzipped, as a navtrace.Writer writes it
}

const ReportNavTraceRPC = "SimManager.ReportNavTrace"

// ReportNavTrace saves a nav trace that a client uploaded, if the server
// saves uploaded traces.
func (sm *SimManager) ReportNavTrace(u *NavTraceUpload, _ *struct{}) error {
	defer sm.lg.CatchAndReportCrash()

	if sm.navTraceUploads != nil {
		sm.navTraceUploads.Save(u.Trace)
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
	// Catalogs is the reloaded set, so a caller can refresh its scenario
	// list without a second round trip.
	Catalogs map[string]map[string]*scenario.Catalog
}

const ReloadScenariosRPC = "SimManager.ReloadScenarios"

// ReloadScenarios re-reads the scenario and facility configuration files
// from disk and, if they all validate, swaps them in for subsequent sims.
// Sims that are already running keep the scenario they were created with.
func (sm *SimManager) ReloadScenarios(_ int, result *ReloadScenariosResult) error {
	db.ReloadDB()

	var e util.ErrorLogger
	tables := scenario.Load(&e, sm.lg)

	if e.HaveErrors() {
		result.Errors = slices.Collect(e.Errors())
		return nil
	}

	sm.scenarios.Store(tables)

	result.Catalogs = tables.Catalogs
	sm.lg.Infof("Reloaded scenarios")
	return nil
}
