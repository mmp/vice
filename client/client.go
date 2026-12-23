// client/client.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package client

import (
	"fmt"
	"io/fs"
	"net/rpc"
	"slices"
	"sort"
	"sync"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/platform/audio"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

type ControlClient struct {
	controllerToken string
	client          *RPCClient
	remoteServer    *RPCClient // Remote server for STT reports

	// Speech/TTS management
	transmissions     *TransmissionManager
	ttsEnabled        func() bool
	reportsEnabled    func() bool
	reporterID        string // server.STTLogArgs.ReporterID
	sttActive         bool
	LastTranscription string
	LastCommand       string
	LastSTTDurationMs int64 // Time from PTT release until the last transmission was decoded, in milliseconds

	// Events accumulated since the last DrainEvents call. Includes events
	// from server state updates and events posted by client-side code (RPC
	// errors, STT, etc). The main loop drains these once per frame and
	// distributes them to consumers via scope.Context.Events and uiDraw.
	pendingEvents   []sim.Event
	pendingEventsMu sync.Mutex

	// Streaming STT state
	streamingSTT   *streamingSTT
	sttTranscriber *stt.Transcriber
	pttReleaseTime time.Time // Wall clock time when PTT was released (for latency tracking)

	// Last callsign that replied "AGAIN" - allows controller to repeat command without callsign
	lastAgainCallsign av.ADSBCallsign

	// resources is the file system that holds the resources of the sim's
	// server, which this vice has as well.
	resources fs.StatFS

	lg *log.Logger
	mu sync.Mutex

	lastUpdateApplied time.Time
	lastReturnedTime  sim.Time
	updateCall        *pendingCall

	pendingCalls []*pendingCall

	// metarReports holds the reports read for each station that State.METAR
	// shows. They cover the sim times before metarUntil.
	metarReports map[av.ICAOAirportCode][]wx.METAR
	metarUntil   time.Time

	SessionStats SessionStats

	// This is all read-only data that we expect other parts of the system
	// to access directly.
	State SimState
}

type SessionStats struct {
	Departures    int
	Arrivals      int
	IntraFacility int
	Overflights   int

	SignOnTime time.Time
	Initials   string

	initialized   bool
	seenCallsigns map[av.ADSBCallsign]any
}

func (s *SessionStats) Update(ss *SimState) {
	for _, trk := range ss.Tracks {
		if trk.FlightPlan == nil || !ss.UserControlsTrack(trk) {
			continue
		}
		if _, ok := s.seenCallsigns[trk.ADSBCallsign]; ok {
			continue
		}
		s.seenCallsigns[trk.ADSBCallsign] = nil

		// Don't count pre-existing aircraft from before sign-on.
		if !s.initialized {
			continue
		}

		if trk.IsDeparture() {
			s.Departures++
		} else if trk.IsArrival() {
			s.Arrivals++
		} else if trk.IsOverflight() {
			s.Overflights++
		}
	}
	s.initialized = true
}

func (c *ControlClient) RPCClient() *RPCClient {
	return c.client
}

// PostEvent appends an event to the per-client pending events slice. Safe to
// call from any goroutine (STT runs on its own goroutine, RPC callbacks may
// also fire concurrently).
func (c *ControlClient) PostEvent(e sim.Event) {
	c.pendingEventsMu.Lock()
	c.pendingEvents = append(c.pendingEvents, e)
	c.pendingEventsMu.Unlock()
}

// DrainEvents returns and clears the pending events. Called once per frame
// from the main loop.
func (c *ControlClient) DrainEvents() []sim.Event {
	c.pendingEventsMu.Lock()
	defer c.pendingEventsMu.Unlock()
	events := c.pendingEvents
	c.pendingEvents = nil
	return events
}

func (c *ControlClient) SetRemoteServer(remote *RPCClient) {
	c.mu.Lock()
	c.remoteServer = remote
	c.mu.Unlock()
}

type RPCClient struct {
	*rpc.Client
}

func (c *RPCClient) CallWithTimeout(serviceMethod string, args any, reply any) error {
	pc := &pendingCall{
		Call:      c.Go(serviceMethod, args, reply, nil),
		IssueTime: time.Now(),
	}

	for {
		select {
		case <-pc.Call.Done:
			return pc.Call.Error

		case <-time.After(10 * time.Second):
			if !util.DebuggerIsRunning() {
				return fmt.Errorf("%s: %w", serviceMethod, server.ErrRPCTimeout)
			}
		}
	}
}

type pendingCall struct {
	Call      *rpc.Call
	IssueTime time.Time
	Callback  func(*ControlClient, error)
}

func makeRPCCall(call *rpc.Call, callback func(error)) *pendingCall {
	return &pendingCall{
		Call:      call,
		IssueTime: time.Now(),
		Callback: func(_ *ControlClient, err error) {
			if callback != nil {
				callback(err)
			}
		},
	}
}

func makeStateUpdateRPCCall(call *rpc.Call, update *server.SimStateUpdate, callback func(error)) *pendingCall {
	return &pendingCall{
		Call:      call,
		IssueTime: time.Now(),
		Callback: func(c *ControlClient, err error) {
			if err != nil {
				// The call didn't complete, so there is no result to give
				// whoever issued it; a request the sim refused comes back
				// in the reply, not here.
				c.PostEvent(sim.Event{
					Type:        sim.ErrorMessageEvent,
					WrittenText: "Server state update failed: " + err.Error(),
				})
				return
			}

			if update.SimErrorMessage != "" {
				err = DecodeErrorMessage(update.SimErrorMessage)
			} else {
				c.State.apply(update)
				c.updateMETAR()
				for _, e := range update.Events {
					c.PostEvent(e)
				}
			}

			if callback != nil {
				callback(err)
			} else if err != nil {
				c.lg.Warnf("%s: %v", call.ServiceMethod, err)
			}
		},
	}
}

func (p *pendingCall) CheckFinished() bool {
	select {
	case <-p.Call.Done:
		return true
	default:
		return false
	}
}

func (p *pendingCall) InvokeCallback(c *ControlClient) {
	if p.Callback != nil {
		p.Callback(c, p.Call.Error)
	}
}

func NewControlClient(ss SimState, resources fs.StatFS, controllerToken string, ttsEnabled, reportsEnabled func() bool,
	reporterID, initials string, client *RPCClient, lg *log.Logger) *ControlClient {
	cc := &ControlClient{
		controllerToken:   controllerToken,
		client:            client,
		resources:         resources,
		lg:                lg,
		lastUpdateApplied: time.Now(),
		State:             ss,
		transmissions:     NewTransmissionManager(lg),
		ttsEnabled:        ttsEnabled,
		reportsEnabled:    reportsEnabled,
		reporterID:        reporterID,
		sttTranscriber:    stt.NewTranscriber(lg),
	}

	cc.SessionStats.SignOnTime = ss.SimTime.Time()
	cc.SessionStats.Initials = initials
	cc.SessionStats.seenCallsigns = make(map[av.ADSBCallsign]any)

	cc.showMETAR(util.SortedMapKeys(ss.Airports))

	return cc
}

func (c *ControlClient) Status() string {
	if c == nil {
		return "[disconnected]"
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if c.State.SimDescription == "" {
		return "[disconnected]"
	} else {
		stats := c.SessionStats
		deparr := fmt.Sprintf(" [ %d departures %d arrivals %d intrafacility %d overflights ]",
			stats.Departures, stats.Arrivals, stats.IntraFacility, stats.Overflights)
		return string(c.State.UserTCW) + c.State.SimDescription + deparr
	}
}

func (c *ControlClient) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.client.CallWithTimeout(server.SignOffRPC, c.controllerToken, nil); err != nil {
		c.lg.Errorf("Error signing off from sim: %v", err)
	}
	c.State.Tracks = nil
	c.State.OnFrequency = nil
	c.State.UnassociatedFlightPlans = nil
	c.State.Controllers = nil
}

func (c *ControlClient) addCall(pc *pendingCall) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingCalls = append(c.pendingCalls, pc)
}

func (c *ControlClient) AirspaceForTCW(tcw sim.TCW) []av.ControllerAirspaceVolume {
	var vols []av.ControllerAirspaceVolume
	for _, pos := range c.State.GetPositionsForTCW(tcw) {
		for _, avol := range util.SortedMap(c.State.Airspace[pos]) {
			vols = append(vols, avol...)
		}
	}
	return vols
}

func (c *ControlClient) GetUpdates(p audio.Engine, onErr func(error)) {
	if c.client == nil {
		return
	}

	// Track if we need to call onErr after releasing the lock; calling it
	// with the lock held is verboten since it may call Disconnect(), which
	// also needs the lock.
	var callbackErr error
	var completedCalls []*pendingCall
	var updateCallFinished *pendingCall

	c.mu.Lock()

	if c.updateCall != nil {
		if c.updateCall.CheckFinished() {
			updateCallFinished = c.updateCall
			c.updateCall = nil
			c.SessionStats.Update(&c.State)
		} else {
			callbackErr = c.checkTimeout(c.updateCall)
		}
	}

	// State delivery is server-paced: keep exactly one GetStateUpdate outstanding.
	if c.updateCall == nil { // First call or just got an update
		var update server.SimStateUpdate
		c.updateCall = makeStateUpdateRPCCall(c.client.Go(server.GetStateUpdateRPC, c.controllerToken, &update, nil), &update, nil)
	}

	c.transmissions.Update(p, c.State.Paused, c.sttActive)
	// The next step for the pilot call may be an RPC, which is issued after
	// releasing the lock.
	pilotCallStep, pilotCall := c.transmissions.AdvancePilotCall(c.State.NextPilotTransmission,
		c.State.Paused, c.sttActive, c.ttsEnabled())

	if callbackErr == nil {
		completedCalls, callbackErr = c.checkPendingRPCs()
	}

	c.mu.Unlock()

	switch pilotCallStep {
	case pilotCallSynthesize:
		c.synthesizePilotCall(pilotCall)
	case pilotCallTake:
		c.takePilotCall(p, pilotCall)
	}

	// Invoke callbacks after releasing lock to avoid deadlock.
	// InterpolatedSimTime extrapolates from State.SimTime + (now -
	// lastUpdateApplied); we only re-anchor when DynamicState was
	// actually replaced (i.e. the publication generation advanced).
	// Otherwise repeated same-gen responses — RPC errors or the
	// simDone path that returns the current snapshot without a fresh
	// publish — would freeze the displayed clock until extrapolation
	// re-catches up to where it had been.
	if updateCallFinished != nil {
		prevGen := c.State.GenerationIndex
		updateCallFinished.InvokeCallback(c)
		if c.State.GenerationIndex > prevGen {
			now := time.Now()
			c.mu.Lock()
			c.lastUpdateApplied = now
			c.mu.Unlock()
		}
	}
	for _, call := range completedCalls {
		call.InvokeCallback(c)
	}
	if callbackErr != nil && onErr != nil {
		onErr(callbackErr)
	}
}

func (c *ControlClient) checkPendingRPCs() ([]*pendingCall, error) {
	var completed []*pendingCall
	c.pendingCalls = slices.DeleteFunc(c.pendingCalls,
		func(call *pendingCall) bool {
			if call.CheckFinished() {
				completed = append(completed, call)
				return true
			}
			return false
		})

	for _, call := range c.pendingCalls {
		if err := c.checkTimeout(call); err != nil {
			return completed, err
		}
	}
	return completed, nil
}

func (c *ControlClient) checkTimeout(call *pendingCall) error {
	// The long-poll GetStateUpdate is bounded by server.StateUpdateMaxWait
	// and returns an error (not a hung RPC) on the server's own timeout.
	// This check catches genuine network failures where the RPC never
	// returns at all; StateUpdateWarn is comfortably above MaxWait.
	if time.Since(call.IssueTime) > server.StateUpdateWarn && !util.DebuggerIsRunning() {
		c.PostEvent(sim.Event{
			Type: sim.StatusMessageEvent,
			WrittenText: fmt.Sprintf("No response from server for over %s. Network connection may be lost.",
				server.StateUpdateWarn),
		})
		return server.ErrRPCTimeout
	}
	return nil
}

func (c *ControlClient) Connected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.client != nil
}

func (c *ControlClient) GetSimRate() float32 {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.State.SimRate == 0 {
		return 1
	}
	return c.State.SimRate
}

// InterpolatedSimTime returns an extrapolated value that models the current
// Sim's time. (Because the Sim may be running remotely, we have to make some
// approximations, though they shouldn't cause much trouble since we get an
// update from the Sim at least once a second...)
func (c *ControlClient) InterpolatedSimTime() sim.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	t := c.State.SimTime

	if !c.State.Paused && !c.lastUpdateApplied.IsZero() {
		// Extrapolate forward from the moment the most recent server
		// snapshot was applied.
		d := time.Since(c.lastUpdateApplied)

		// Account for sim rate
		d = time.Duration(float64(d) * float64(c.State.SimRate))

		t = t.Add(d)
	}

	// Make sure we don't ever go backward; this can happen due to
	// approximations in the above when an updated current time comes in
	// with a Sim update.
	if t.After(c.lastReturnedTime) {
		c.lastReturnedTime = t
	}
	return c.lastReturnedTime
}

func (c *ControlClient) TowerListAirports() []av.ICAOAirportCode {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Figure out airport<-->tower list assignments. Sort the airports
	// according to their TowerListIndex, putting zero (i.e., unassigned)
	// indices at the end. Break ties alphabetically by airport name. The
	// first three then are assigned to the corresponding tower list.
	ap := util.SortedMapKeys(c.State.ArrivalAirports)
	sort.Slice(ap, func(a, b int) bool {
		ai := c.State.Airports[ap[a]].TowerListIndex
		if ai == 0 {
			ai = 1000
		}
		bi := c.State.Airports[ap[b]].TowerListIndex
		if bi == 0 {
			bi = 1000
		}
		if ai == bi {
			return a < b
		}
		return ai < bi
	})
	if len(ap) > 3 {
		ap = ap[:3]
	}
	return ap
}

func (c *ControlClient) StringIsSPC(s string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	return av.StringIsSPC(s) || slices.Contains(c.State.FacilityAdaptation.Datablocks.CustomSPCs, s)
}

func (c *ControlClient) RadioIsActive() bool {
	return c.transmissions.IsPlaying()
}

func (c *ControlClient) HoldRadioTransmissions() {
	c.transmissions.HoldAfterTransmission()
}

// BeginGarble holds pilot transmissions while the user has PTT pressed
// during ongoing audio playback (garble mode). This prevents queued
// transmissions from starting playback while the user is still holding PTT
// trying to interrupt. Pair with EndGarble on PTT release.
func (c *ControlClient) BeginGarble() {
	c.transmissions.Hold()
	c.lg.Info("SPEECH: garble hold acquired")
}

func (c *ControlClient) EndGarble() {
	c.transmissions.Unhold()
	c.lg.Info("SPEECH: garble hold released")
}

func (c *ControlClient) LastTTSCallsign() av.ADSBCallsign {
	return c.transmissions.LastTransmissionCallsign()
}
