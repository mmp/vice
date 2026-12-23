// sim/sim.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"iter"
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

	"github.com/brunoga/deep"
	"github.com/goforj/godump"
)

// Sim is a running simulation. It is not safe for concurrent use: the server
// runs each sim under one lock that its simSession holds across every tick and
// every request, so that a request lands between two ticks and the session
// log records it at the sim time it took effect.
type Sim struct {
	State *CommonState

	// Selection is what the sim was created from. It is all that a saved
	// sim keeps of its configuration; see RestoreConfiguration.
	Selection ScenarioSelection
	// ScenarioHash is the NewSimConfiguration.ScenarioHash of the
	// configuration that the sim was created with.
	ScenarioHash string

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

	// METAR holds the reports of the sim's weather stations over the span of
	// its historical traffic.
	METAR map[av.ICAOAirportCode][]wx.METAR
	// WeatherStations are the stations whose weather the sim uses, sorted.
	WeatherStations []av.ICAOAirportCode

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

	// vfrSampleRetries throttles retries after failed VFR route sampling for
	// the manual launch slots; it holds only retry timers, so a restored sim
	// starting it fresh is fine.
	vfrSampleRetries map[av.ICAOAirportCode]vfrRetry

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
	vfrArrivalAreas map[av.ICAOAirportCode]vfrArrivalArea
	vfrTakeoffs     map[av.ICAOAirportCode][2]math.Point2LL

	vfrTraffic *vfrTraffic // use currentVFRTraffic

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

// lastSTTCommand records what the most recent controller transmission changed,
// so that a following "correction" can undo it.
type lastSTTCommand struct {
	Callsign av.ADSBCallsign
	// PreTransmissionNav is the aircraft's nav instructions before the
	// transmission. A rollback restores all of them.
	PreTransmissionNav nav.Instructions
	// PreTransmission and PostTransmission are the aircraft's Instructions
	// before and after the transmission. A rollback restores the fields that
	// differ between them.
	PreTransmission, PostTransmission Instructions
	// PreTransmissionSquawk and PreTransmissionMode are the transponder code
	// and mode that the pilot had been told to set before the transmission.
	PreTransmissionSquawk av.Squawk
	PreTransmissionMode   av.TransponderMode
	// Added and Removed are the entries that the transmission added to and
	// removed from the sim's queues of future pilot actions.
	Added, Removed aircraftQueues
	// Transmissions is how many of the aircraft's ControlTransmissions there
	// were when the snapshot was taken; undoing it rolls back all that follow.
	Transmissions int
}

// ScenarioSelection names a scenario and gives what a sim of it is created
// with. With the scenario and facility files, it determines the sim's
// configuration: whoever has the same files builds the same configuration
// from it. StartTime is the time the user chose, before the clock is rewound
// for prespawn.
type ScenarioSelection struct {
	Facility     string
	GroupName    string
	ScenarioName string
	LaunchConfig LaunchConfig
	StartTime    time.Time
}

// NewSimConfiguration collects all of the information required to create a new Sim
type NewSimConfiguration struct {
	Facility     string
	GroupName    string
	ScenarioName string
	// ScenarioHash is a hash of the scenario and facility configuration
	// files that the configuration was built from.
	ScenarioHash string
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

	PilotErrorInterval float32 // minutes; 0 for never
	PilotDelays        nav.PilotDelays

	WXProvider *wx.Provider

	Emergencies []Emergency

	HandoffIDs []HandoffID
	// ERAMCoordination is the resolved pseudo-ERAM adaptation for this
	// facility's TRACON computer id, or nil if none is adapted.
	ERAMCoordination *enroute.Coordination
}

// MinPilotErrorInterval is the shortest time in minutes between pilot
// callsign mix-ups. Shorter intervals make pilots question nearly every
// first call to them.
const MinPilotErrorInterval = 2

// ClampPilotErrorInterval returns the interval in minutes between pilot
// callsign mix-ups, raised to MinPilotErrorInterval unless it is 0 (never).
func ClampPilotErrorInterval(minutes float32) float32 {
	if minutes <= 0 {
		return 0
	}
	return max(minutes, MinPilotErrorInterval)
}

func NewSim(config NewSimConfiguration, lg *log.Logger) *Sim {
	s := &Sim{
		// The sim changes its launch config as it runs, so the one it was
		// created with is kept apart.
		Selection: ScenarioSelection{
			Facility:     config.Facility,
			GroupName:    config.GroupName,
			ScenarioName: config.ScenarioName,
			LaunchConfig: deep.MustCopy(config.LaunchConfig),
			StartTime:    config.StartTime.UTC(),
		},
		ScenarioHash: config.ScenarioHash,

		Aircraft: make(map[av.ADSBCallsign]*Aircraft),

		DepartureState: make(map[av.ICAOAirportCode]map[av.RunwayID]*RunwayLaunchState),
		LastExitLaunch: make(map[av.ICAOAirportCode]map[av.ExitID]Time),
		PatternState:   make(map[av.ICAOAirportCode]*PatternState),

		STARSComputer: makeSTARSComputer(config.Facility),

		CIDAllocator: NewCIDAllocator(),

		LocalCodePool: av.MakeLocalSquawkCodePool(config.FacilityAdaptation.SSRCodes),

		wxModel: wx.MakeModel(config.WXProvider, config.Facility, string(config.FacilityAdaptation.WeatherStation),
			config.StartTime.UTC(), lg),

		ATISChangedTime: make(map[av.ICAOAirportCode]Time),

		eventStream: NewEventStream(lg),
		lg:          lg,

		EnforceUniqueCallsignSuffix: config.EnforceUniqueCallsignSuffix,

		PilotErrorInterval: time.Duration(ClampPilotErrorInterval(config.PilotErrorInterval) * float32(time.Minute)),
		LastPilotError:     NewSimTime(config.StartTime),
		PilotDelays:        config.PilotDelays,

		FutureFieldChecks:   make(map[av.ADSBCallsign]*FutureFieldCheck),
		FutureTrafficChecks: make(map[av.ADSBCallsign]*FutureTrafficCheck),

		NextEmergencyTime: util.Select(config.LaunchConfig.EmergencyAircraftRate > 0, NewSimTime(config.StartTime), Time{}),

		lastSimUpdateTime: time.Now(),

		Handoffs: make(map[ACID]Handoff),

		PrivilegedTCWs: make(map[TCW]bool),

		Rand:     rand.Make(),
		textRand: rand.Make(),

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

	s.setConfiguration(config, lg)

	// The airports that have weather reports have an ATIS.
	var reporting []av.ICAOAirportCode
	for _, ap := range util.SortedMapKeys(config.Airports) {
		if rs := s.METAR[ap]; len(rs) > 0 {
			reporting = append(reporting, ap)
			s.ATISChangedTime[ap] = NewSimTime(wx.METARForTime(rs, config.StartTime).Time)
		}
	}

	s.ERAMComputer = makeERAMComputer(db.DB.ARTCCForFacility(config.Facility), s.LocalCodePool)

	s.State = newCommonState(config, config.StartTime.UTC(), s.wxModel, reporting, s.Rand, lg)

	return s
}

// setConfiguration sets the parts of the sim outside of its State that its
// configuration fixes: its control positions and their assignments, and the
// reports of its weather stations.
func (s *Sim) setConfiguration(config NewSimConfiguration, lg *log.Logger) {
	s.ControlPositions = config.ControlPositions
	s.VirtualControllers = config.VirtualControllers
	s.InboundAssignments = config.ControllerConfiguration.InboundAssignments
	s.DepartureAssignments = config.ControllerConfiguration.DepartureAssignments
	s.GoAroundAssignments = config.ControllerConfiguration.GoAroundAssignments
	s.ScenarioDefaultConsolidation = config.ControllerConfiguration.DefaultConsolidation
	s.VFRReportingPoints = config.VFRReportingPoints

	var err error
	s.WeatherStations, s.METAR, err = loadWeatherStations(config.Airports, config.Center,
		config.FacilityAdaptation.CullDistance(config.Facility), config.StartTime)
	if err != nil {
		lg.Errorf("%v", err)
	}
}

// RestoreConfiguration gives a saved sim what its configuration fixes, which
// the saved sim does not have. config is the configuration of the sim's
// Selection, built from the scenario and facility files as they are now. If
// the files changed since the sim was created, the rest of the sim may not
// fit them, and it returns ErrScenarioFilesChanged.
func (s *Sim) RestoreConfiguration(config NewSimConfiguration, lg *log.Logger) error {
	if config.ScenarioHash != s.ScenarioHash {
		return ErrScenarioFilesChanged
	}
	s.setConfiguration(config, lg)
	s.State.StaticState = MakeStaticState(config)
	return nil
}

// withoutConfiguration returns a copy of the sim that has nothing of what
// RestoreConfiguration gives it.
func (s *Sim) withoutConfiguration() *Sim {
	state := *s.State
	state.StaticState = StaticState{}

	saved := *s
	saved.State = &state
	saved.ControlPositions = nil
	saved.VirtualControllers = nil
	saved.InboundAssignments = nil
	saved.DepartureAssignments = nil
	saved.GoAroundAssignments = nil
	saved.ScenarioDefaultConsolidation = nil
	saved.VFRReportingPoints = nil
	saved.WeatherStations = nil
	saved.METAR = nil
	return &saved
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
			return s.STARSComputer.FlightPlans[i], nil, !fp.Location.IsZero() || fp.IsCoasting()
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
