// sim/sim.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"github.com/goforj/godump"
)

// Sim is a running simulation. It is not safe for concurrent use: the server
// runs each sim under one lock that its simSession holds across every tick and
// every request, so that a request lands between two ticks and the session
// log records it at the sim time it took effect.
type Sim struct {
	State *CommonState

	Aircraft map[av.ADSBCallsign]*Aircraft

	ControlPositions     map[TCP]*av.Controller
	VirtualControllers   []TCP
	InboundAssignments   map[string]TCP // Inbound flow name -> TCP responsible
	DepartureAssignments map[string]TCP // Departure specifier -> TCP responsible
	GoAroundAssignments  map[string]TCP // Airport or airport/runway -> go-around controller

	STARSComputer *STARSComputer
	ERAMComputer  *ERAMComputer

	LocalCodePool *av.LocalSquawkCodePool
	CIDAllocator  *CIDAllocator

	TotalIFR, TotalVFR           int
	QuickFlightPlanIndex         int
	ScenarioDefaultConsolidation PositionConsolidation

	VFRReportingPoints []av.VFRReportingPoint

	wxModel    *wx.Model
	wxProvider *wx.Provider
	// traces, if set, records every aircraft's flight; see SetTraces.
	traces *navtrace.Session
	METAR  map[av.ICAOAirportCode][]wx.METAR

	ATISChangedTime map[av.ICAOAirportCode]Time

	eventStream *EventStream
	lg          *log.Logger

	// Airport -> runway -> state
	DepartureState map[av.ICAOAirportCode]map[av.RunwayID]*RunwayLaunchState
	// LastExitLaunch records when a departure last left each airport over
	// each of its exits. Going out a gate is a property of the airport, not
	// of one runway: two departures over the same fix must be spaced
	// whichever runways they use.
	LastExitLaunch map[av.ICAOAirportCode]map[av.ExitID]Time
	// ArrivalLaunches holds each inbound flow's last arrival launch, which
	// spaces the flow's next published arrivals.
	ArrivalLaunches map[string]ArrivalLaunch
	// InboundLaunches holds the aircraft each inbound flow launched last,
	// arrival or overflight.
	InboundLaunches map[string]av.ADSBCallsign
	// ReadyInbounds holds each inbound flow's arrival or overflight that has
	// been created but waits at its spawn point for separation from the
	// flow's last launch.
	ReadyInbounds map[string]ReadyInbound
	// HoldingStacks holds the arrivals virtual controllers are holding, by
	// holding fix.
	HoldingStacks map[string]*HoldingStack
	// Airport -> pattern state
	PatternState   map[av.ICAOAirportCode]*PatternState
	NextVFFRequest Time

	Handoffs map[ACID]Handoff

	PrivilegedTCWs map[TCW]bool // TCWs with elevated privileges (can control any aircraft)

	FDAMSystemInhibited         bool
	DisabledFDAMRegions         map[string]struct{} // keyed by region ID
	EnforceUniqueCallsignSuffix bool

	PendingContacts        map[TCP][]PendingContact
	LastContactID          uint64 // ID of the most recently queued pending contact
	FutureFrequencyChanges []FutureFrequencyChange
	GroundIFRCancellations []GroundIFRCancellation
	DeferredContacts       map[av.ADSBCallsign]map[ControlPosition]TCP
	FutureOnCourse         []FutureOnCourse
	// DeferredOnCourse holds departures that were handed off between two
	// virtual controllers before their tracks associated; they are sent on
	// course when association happens.
	DeferredOnCourse       map[ACID]bool
	FutureSquawkChanges    []FutureChangeSquawk
	FutureEmergencyUpdates []FutureEmergencyUpdate
	FutureFieldChecks      map[av.ADSBCallsign]*FutureFieldCheck
	FutureTrafficChecks    map[av.ADSBCallsign]*FutureTrafficCheck

	NextEmergencyTime Time

	PilotErrorInterval time.Duration
	LastPilotError     Time
	PilotDelays        nav.PilotDelays

	lastSimUpdate     Time
	updateTimeSlop    time.Duration
	lastSimUpdateTime time.Time // this is w.r.t. true wallclock time

	pausedByServer bool // set by server when no humans are connected

	lastControlCommandTime time.Time

	prespawn                bool
	prespawnVirtualOnly     bool
	prespawnPatternEligible bool

	Rand *rand.Rand
	// textRand chooses how pilots phrase what they say and which voice
	// they say it in. It is kept apart from Rand so that neither rendering
	// text for clients nor changes to the phrasing change what the aircraft
	// do.
	textRand *rand.Rand

	// User-selected scenario start time before Vice rewinds the clock for prespawn.
	StartTime Time

	// Schedule holds the pregenerated IFR traffic the sim flies, for every
	// traffic source.
	Schedule FlightSchedule

	// When each kind's launches were switched to manual, so that switching
	// back to automatic pushes its schedule later by the time spent there:
	// every flight resumes as far from launch as it was when manual mode
	// began, rather than a backlog spawning at once. Zero when automatic.
	DepartureManualSince  Time
	ArrivalManualSince    Time
	OverflightManualSince Time

	// routed caches the route-database index published departures consult.
	routed *routedPairs

	// discardedArrivals counts the published arrivals dropped at each airport
	// because the scenario lands no traffic there, and discardedClashes the
	// published flights dropped for each callsign something else was already
	// flying; each is reported the first time it turns up.
	discardedArrivals map[av.ICAOAirportCode]int
	discardedClashes  map[string]int

	// The manual launch slots' pending flights, serialized with the sim so a
	// restored one shows the same aircraft. They hold no allocated resources.
	// Keys are airport/runway/category for departures, group/airport for
	// arrivals, the flow group for overflights, and the airport for VFR.
	PendingDepartures  map[string]*ScheduledDeparture
	PendingArrivals    map[string]*ScheduledArrival
	PendingOverflights map[string]*ScheduledOverflight
	PendingVFR         map[av.ICAOAirportCode]*Aircraft

	// nextVFRSample throttles retries after failed VFR route sampling; it is
	// just a retry timer, so a restored sim starting it fresh is fine.
	nextVFRSample map[av.ICAOAirportCode]Time

	// The launch control slots most recently built, cached per publication
	// generation since every client's state update carries them.
	launchSlotsBuilt     bool
	launchSlotGen        uint64
	launchDepartureSlots []DepartureLaunchSlot
	launchInboundSlots   []InboundLaunchSlot

	VoiceAssigner *VoiceAssigner

	SquawkWarnedACIDs map[ACID]any // Warn once in CheckLeaks(); don't spam the logs

	// Built from the static database by Activate rather than serialized.
	bravoAirspace   *db.AirspaceGrid
	vfrAirspace     *db.AirspaceGrid // Class B and C and the special use airspace VFR flights avoid
	terrain         *db.TerrainGrid
	vfrTerminalAlts map[av.ICAOAirportCode]int
	vfrTakeoffs     map[av.ICAOAirportCode][2]math.Point2LL

	// Waypoint commands: commands to execute when aircraft pass specific fixes
	waypointCommands map[TCP]map[string]string // tcp -> fix -> commands

	// lastSTTCommands stores the state needed to undo the most recent controller
	// transmission, per TCW: multiple users may share a TCW, and so share its radio
	// and its correction history. Only the single most recent one is tracked for each.
	lastSTTCommands map[TCW]*lastSTTCommand

	AvailableStripCIDs []int

	// State publication for server-paced long-poll delivery. pubGen is incremented whenever the
	// visible sim state changes; pubCh is closed to wake parked GetStateUpdate waiters and is
	// replaced with a fresh channel after each publication. simDoneCh is closed in Destroy() so
	// waiters can unblock when the sim goes away. lastPublishTime drives the per-second heartbeat
	// publish in Update().
	pubGen          uint64
	pubCh           chan struct{}
	simDoneCh       chan struct{}
	lastPublishTime time.Time
}

// lastSTTCommand stores the aircraft state from before the most recent controller
// transmission was executed, so that a following "correction" can undo it.
type lastSTTCommand struct {
	Callsign               av.ADSBCallsign
	NavSnapshot            nav.Instructions
	ReportedATIS           string
	ConditionalContact     *ConditionalContact
	WentAround             bool
	Released               bool
	SentToAirportFrequency bool
	IFRCancellationTCP     TCP
	// ReleaseTime, EarliestDeparture, and ReleaseVoidTime restore a
	// release that the transmission replaced. NextReleaseCall and
	// CancelIFRPending undo what "standby" and "report cancellation of IFR"
	// did to the pilot's calls.
	ReleaseTime       Time
	EarliestDeparture Time
	ReleaseVoidTime   Time
	NextReleaseCall   Time
	CancelIFRPending  bool
	// LeavingFrequency is the pilot's pending departure from the frequency
	// after "radar service terminated", if any.
	LeavingFrequency *FutureFrequencyChange
	// Transmissions is how many of the aircraft's ControlTransmissions there
	// were when the snapshot was taken; undoing it rolls back all that follow.
	Transmissions int
}

// NewSimConfiguration collects all of the information required to create a new Sim
type NewSimConfiguration struct {
	Facility     string
	ScenarioName string
	Description  string
	Brief        string

	Airports           map[av.ICAOAirportCode]*av.Airport
	DepartureRunways   []DepartureRunway
	ArrivalRunways     []ArrivalRunway
	HistoricalScenario bool
	InboundFlows       map[string]*av.InboundFlow
	LaunchConfig       LaunchConfig
	Fixes              map[string]math.Point2LL
	VFRReportingPoints []av.VFRReportingPoint

	ControlPositions        map[TCP]*av.Controller
	ControllerAirspace      map[TCP][]string
	VirtualControllers      []TCP
	ControllerConfiguration *ControllerConfiguration
	ConfigurationId         string

	TFRs                       []av.TFR
	FacilityAdaptation         FacilityAdaptation
	DisableTFRRestrictionAreas bool

	EnforceUniqueCallsignSuffix bool

	MagneticVariation      float32
	NmPerLongitude         float32
	StartTime              time.Time
	Center                 math.Point2LL
	Range                  float32
	ScenarioCenter         math.Point2LL
	ScenarioRange          float32
	ScenarioAltitudeLimits AltitudeLimits
	ScenarioAltitudeRange  [2]int
	DefaultMaps            []string
	DefaultMapGroup        string
	Airspace               av.Airspace

	PilotErrorInterval float32
	PilotDelays        nav.PilotDelays

	WXProvider *wx.Provider

	Emergencies []Emergency

	HandoffIDs []HandoffID
	// ERAMCoordination is the resolved pseudo-ERAM adaptation for this
	// facility's TRACON computer id, or nil if none is adapted.
	ERAMCoordination *enroute.Coordination
}

func NewSim(config NewSimConfiguration, lg *log.Logger) *Sim {
	s := &Sim{
		Aircraft: make(map[av.ADSBCallsign]*Aircraft),

		DepartureState: make(map[av.ICAOAirportCode]map[av.RunwayID]*RunwayLaunchState),
		LastExitLaunch: make(map[av.ICAOAirportCode]map[av.ExitID]Time),
		PatternState:   make(map[av.ICAOAirportCode]*PatternState),

		ControlPositions:     config.ControlPositions,
		InboundAssignments:   config.ControllerConfiguration.InboundAssignments,
		DepartureAssignments: config.ControllerConfiguration.DepartureAssignments,
		GoAroundAssignments:  config.ControllerConfiguration.GoAroundAssignments,

		STARSComputer: makeSTARSComputer(config.Facility),

		CIDAllocator: NewCIDAllocator(),

		LocalCodePool: av.MakeLocalSquawkCodePool(config.FacilityAdaptation.SSRCodes),

		VFRReportingPoints: config.VFRReportingPoints,

		wxModel: wx.MakeModel(config.WXProvider, config.Facility, string(config.FacilityAdaptation.WeatherStation),
			config.StartTime.UTC(), lg),
		METAR: make(map[av.ICAOAirportCode][]wx.METAR),

		ATISChangedTime: make(map[av.ICAOAirportCode]Time),

		eventStream: NewEventStream(lg),
		lg:          lg,

		EnforceUniqueCallsignSuffix: config.EnforceUniqueCallsignSuffix,

		PilotErrorInterval: time.Duration(config.PilotErrorInterval * float32(time.Minute)),
		LastPilotError:     NewSimTime(config.StartTime),
		PilotDelays:        config.PilotDelays,

		FutureFieldChecks:   make(map[av.ADSBCallsign]*FutureFieldCheck),
		FutureTrafficChecks: make(map[av.ADSBCallsign]*FutureTrafficCheck),

		NextEmergencyTime: util.Select(config.LaunchConfig.EmergencyAircraftRate > 0, NewSimTime(config.StartTime), Time{}),

		lastSimUpdateTime: time.Now(),

		Handoffs: make(map[ACID]Handoff),

		PrivilegedTCWs: make(map[TCW]bool),

		VirtualControllers: config.VirtualControllers,

		Rand:     rand.Make(),
		textRand: rand.Make(),

		StartTime: NewSimTime(config.StartTime.UTC()),

		SquawkWarnedACIDs: make(map[ACID]any),

		wxProvider: config.WXProvider,

		AvailableStripCIDs: func() []int {
			cids := make([]int, 1000)
			for i := range cids {
				cids[i] = i
			}
			rand.ShuffleSlice(cids, rand.Make())
			return cids
		}(),

		pubCh:     make(chan struct{}),
		simDoneCh: make(chan struct{}),
	}

	s.VoiceAssigner = NewVoiceAssigner(s.textRand)

	// Load METAR data from local resources
	apmetar, err := wx.GetMETAR(slices.Collect(maps.Keys(config.Airports)))
	if err != nil {
		lg.Errorf("%v", err)
	} else {
		for ap, msoa := range apmetar {
			if metar := msoa.DecodeWindow(string(ap), config.StartTime, 24*time.Hour); len(metar) > 0 {
				s.addMETARWindow(ap, metar)
			}
		}
	}

	s.ERAMComputer = makeERAMComputer(db.DB.ARTCCForFacility(config.Facility), s.LocalCodePool)

	s.State = newCommonState(config, config.StartTime.UTC(), s.wxModel, s.METAR, s.Rand, lg)
	s.ScenarioDefaultConsolidation = config.ControllerConfiguration.DefaultConsolidation
	s.State.ArrivalHoldFixes = s.findArrivalHoldFixes()

	return s
}

func (s *Sim) SetWaypointCommands(tcw TCW, commands string) error {
	tcp := s.State.PrimaryPositionForTCW(tcw)
	if s.waypointCommands == nil {
		s.waypointCommands = make(map[TCP]map[string]string)
	}
	delete(s.waypointCommands, tcp)
	s.waypointCommands[tcp] = make(map[string]string)
	if len(commands) != 0 {
		s.PrivilegedTCWs[tcw] = true
	}

	for cmd := range strings.SplitSeq(commands, ",") {
		cmd = strings.TrimSpace(cmd)
		fix, cmds, ok := strings.Cut(cmd, ":")
		if !ok {
			return fmt.Errorf("missing ':' in waypoint command specifier %q", cmd)
		}
		if _, ok := db.DB.LookupWaypoint(fix); !ok {
			return fmt.Errorf("%s: unknown fix", fix)
		}
		s.waypointCommands[tcp][fix] = cmds // TODO: validate the commands here (somehow)
	}
	s.publish()
	return nil
}

func (s *Sim) ReplayScenario(waypointCommands string, durationSpec string, lg *log.Logger) error {
	// Parse replay duration
	var maxUpdates int
	var untilCallsign av.ADSBCallsign
	if after, ok := strings.CutPrefix(durationSpec, "until:"); ok {
		untilCallsign = av.ADSBCallsign(after)
		maxUpdates = 7200 // 2 hours max
		fmt.Printf("Running until aircraft %s completes (max %d seconds)\n", untilCallsign, maxUpdates)
	} else {
		var err error
		maxUpdates, err = strconv.Atoi(durationSpec)
		if err != nil {
			return fmt.Errorf("invalid replay duration: %s", durationSpec)
		}
		fmt.Printf("Running for %d seconds\n", maxUpdates)
	}

	// Activate the sim to initialize eventStream and other runtime state
	s.Activate(lg, nil)

	// Sign on as root controller + instructor with all positions
	tcw := TCW(s.ScenarioRootPosition())
	if err := s.SignOn(tcw, s.AllScenarioPositions()); err != nil {
		return fmt.Errorf("failed to sign on as controller %s: %w", tcw, err)
	}
	s.SetPrivilegedTCW(tcw, true) // Replay runs as instructor

	s.SetWaypointCommands(tcw, waypointCommands)

	fmt.Printf("Signed on as instructor: %s\n", tcw)
	fmt.Printf("Starting simulation with %d aircraft\n", len(s.Aircraft))

	// Run simulation
	startTime := time.Now()

	for i := range maxUpdates {
		s.Step(time.Second)

		// Check if target aircraft completed
		if untilCallsign != "" {
			if _, exists := s.Aircraft[untilCallsign]; !exists {
				fmt.Printf("Aircraft %s completed at %d seconds\n", untilCallsign, i+1)
				break
			}
		}
	}

	elapsed := time.Since(startTime)
	fmt.Printf("\nSimulation complete:\n")
	fmt.Printf("  Duration: %d seconds simulated in %.2f seconds (%.1fx real-time)\n",
		min(maxUpdates, len(s.Aircraft)), elapsed.Seconds(), float64(min(maxUpdates, len(s.Aircraft)))/elapsed.Seconds())
	fmt.Printf("  Final aircraft count: %d\n", len(s.Aircraft))

	return nil
}

// METARWindow reads the day of the airport's METAR reports that starts at the
// sim's current time from the bundled resources: what AddMETAR adds for it.
// It returns no reports for an airport the resources have none for.
func (s *Sim) METARWindow(icao av.ICAOAirportCode) ([]wx.METAR, error) {
	apmetar, err := wx.GetMETAR([]av.ICAOAirportCode{icao})
	if err != nil {
		return nil, err
	}
	msoa, ok := apmetar[icao]
	if !ok {
		return nil, nil
	}
	return msoa.DecodeWindow(string(icao), s.SimTime().Time(), 24*time.Hour), nil
}

// AddMETAR adds METAR reports for icao so that future state updates carry
// it in DynamicState.METAR. Returns av.ErrUnknownAirport if the ICAO is not
// in the aviation database; silently no-ops when there are no reports or
// when METAR has already been loaded for the airport.
func (s *Sim) AddMETAR(icao av.ICAOAirportCode, metar []wx.METAR) error {
	if _, ok := db.DB.LookupICAOAirport(icao); !ok {
		return av.ErrUnknownAirport
	}

	if _, ok := s.METAR[icao]; ok || len(metar) == 0 {
		return nil
	}

	s.addMETARWindow(icao, metar)
	s.State.METAR[icao] = metar[0]

	s.publish()
	return nil
}

// addMETARWindow appends a window of METAR entries for icao to s.METAR and
// sets s.ATISChangedTime[icao] to the first entry's observation time. Caller
// is responsible for synchronization.
func (s *Sim) addMETARWindow(icao av.ICAOAirportCode, metar []wx.METAR) {
	s.ATISChangedTime[icao] = NewSimTime(metar[0].Time)
	s.METAR[icao] = append(s.METAR[icao], metar...)
}

func (s *Sim) callsignForACID(acid ACID) (av.ADSBCallsign, bool) {
	for cs, ac := range s.Aircraft {
		if ac.IsAssociated() && ac.FlightPlan.ACID == acid {
			return cs, true
		}
	}
	return av.ADSBCallsign(""), false
}

func (s *Sim) GetAircraftDisplayState(callsign av.ADSBCallsign) (AircraftDisplayState, error) {
	ac, ok := s.Aircraft[callsign]
	if !ok {
		return AircraftDisplayState{}, ErrNoMatchingFlight
	}

	// The trace writer's open file and compression buffers would add
	// megabytes to the dump.
	dump := *ac
	dump.trace = nil
	dump.Nav.SetRecorder(nil)

	return AircraftDisplayState{
		Spew:                 godump.DumpStr(&dump),
		FlightState:          ac.NavSummary(s.wxModel, s.State.SimTime, s.textRand, s.lg),
		ControlTransmissions: ac.ControlTransmissions,
	}, nil
}

// *Aircraft may be nil. bool indicates whether the flight plan is active.
func (s *Sim) getFlightPlanForACID(acid ACID) (*FlightPlan, *Aircraft, bool) {
	for _, ac := range s.Aircraft {
		if ac.IsAssociated() && ac.FlightPlan.ACID == acid {
			return ac.FlightPlan, ac, true
		}
	}
	for i, fp := range s.STARSComputer.FlightPlans {
		if fp.ACID == acid {
			return s.STARSComputer.FlightPlans[i], nil, !fp.Location.IsZero()
		}
	}
	return nil, nil, false
}

// aircraftFlightPlan returns the aircraft's flight plan, whether or not it has
// associated with the aircraft's track yet, or nil if it has none.
func (s *Sim) aircraftFlightPlan(ac *Aircraft) *FlightPlan {
	if ac.FlightPlan != nil {
		return ac.FlightPlan
	}
	return s.STARSComputer.lookupFlightPlanByACID(ACID(ac.ADSBCallsign))
}

// flightPlans returns all of the sim's flight plans, associated and not.
func (s *Sim) flightPlans() iter.Seq[*FlightPlan] {
	return func(yield func(*FlightPlan) bool) {
		for _, ac := range util.SortedMap(s.Aircraft) {
			if ac.FlightPlan != nil && !yield(ac.FlightPlan) {
				return
			}
		}
		for _, fp := range s.STARSComputer.FlightPlans {
			if !yield(fp) {
				return
			}
		}
	}
}

func (s *Sim) tcwForPosition(pos ControlPosition) TCW {
	return s.State.TCWForPosition(pos)
}

// Make sure we're not leaking beacon codes or list indices.
func (s *Sim) CheckLeaks() {
	var usedIndices [100]bool // 1-99 are handed out
	nUsedIndices := 0
	seenSquawks := make(map[av.Squawk]any)

	check := func(fp *FlightPlan) {
		if fp.ListIndex != UnsetSTARSListIndex {
			if usedIndices[fp.ListIndex] {
				s.lg.Errorf("List index %d used more than once", fp.ListIndex)
			} else {
				usedIndices[fp.ListIndex] = true
				nUsedIndices++
			}
		}

		if fp.AssignedSquawk == 0 {
			// It has no code, as when its code has been deleted.
			return
		}
		_, warned := s.SquawkWarnedACIDs[fp.ACID]

		if _, ok := seenSquawks[fp.AssignedSquawk]; ok && !warned {
			s.lg.Warnf("%s: squawk code %q assigned to multiple aircraft", fp.ACID, fp.AssignedSquawk)
			s.SquawkWarnedACIDs[fp.ACID] = nil
		}
		seenSquawks[fp.AssignedSquawk] = nil

		if s.ERAMComputer.SquawkCodePool.InInitialPool(fp.AssignedSquawk) {
			if !s.ERAMComputer.SquawkCodePool.IsAssigned(fp.AssignedSquawk) && !warned {
				s.lg.Warnf("%s: squawking unassigned ERAM code %q", fp.ACID, fp.AssignedSquawk)
				s.SquawkWarnedACIDs[fp.ACID] = nil
			}
		} else if s.LocalCodePool.InInitialPool(fp.AssignedSquawk) {
			if !s.LocalCodePool.IsAssigned(fp.AssignedSquawk) && !warned {
				s.lg.Warnf("%s: squawking unassigned local code %q", fp.ACID, fp.AssignedSquawk)
				s.SquawkWarnedACIDs[fp.ACID] = nil
			}
		} else if !warned {
			// It may be controller-assigned to something arbitrary.
			s.lg.Warnf("%s: squawk code %q not in any pool", fp.ACID, fp.AssignedSquawk)
			s.SquawkWarnedACIDs[fp.ACID] = nil
		}
	}

	nAircraftFPs := 0
	for _, ac := range s.Aircraft {
		if ac.IsAssociated() {
			check(ac.FlightPlan)
			nAircraftFPs++
		}
	}
	for _, r := range s.ReadyInbounds {
		if r.Aircraft.IsAssociated() {
			check(r.Aircraft.FlightPlan)
			nAircraftFPs++
		}
	}
	nUnassociatedFPs := 0
	for _, fp := range s.STARSComputer.FlightPlans {
		check(fp)
		nUnassociatedFPs++
	}

	if len(s.STARSComputer.AvailableIndices) != 99-nUsedIndices {
		// Build the set of available indices for comparison
		availableSet := make(map[int]bool)
		for _, idx := range s.STARSComputer.AvailableIndices {
			availableSet[idx] = true
		}

		// Find leaked indices (not used and not available)
		var leaked []int
		for i := 1; i <= 99; i++ {
			if !usedIndices[i] && !availableSet[i] {
				leaked = append(leaked, i)
			}
		}

		s.lg.Errorf("%d available list indices but %d used so should be %d (aircraft FPs: %d, unassociated FPs: %d, leaked indices: %v)",
			len(s.STARSComputer.AvailableIndices), nUsedIndices, 99-nUsedIndices,
			nAircraftFPs, nUnassociatedFPs, leaked)
	}
}

func IsValidACID(acid string) bool {
	if len(acid) < 2 {
		return false
	}
	if acid[0] < 'A' || acid[0] > 'Z' {
		// Must start with a letter
		return false
	}
	for _, ch := range acid {
		if !((ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')) {
			// ACID must be alphanumeric
			return false
		}
	}
	return true
}

func (s *Sim) Facility() string {
	return s.State.Facility
}

// GetTrafficCounts returns the current IFR and VFR traffic counts.
func (s *Sim) GetTrafficCounts() (ifr, vfr int) {
	return s.TotalIFR, s.TotalVFR
}
