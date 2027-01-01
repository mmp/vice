// sim/state.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"maps"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"github.com/brunoga/deep"
)

// DynamicState is the subset of CommonState that is sent to the user once a second as the Sim
// executes. The rest of CommonState is fixed once the Sim starts.
type DynamicState struct {
	GenerationIndex int

	CurrentConsolidation map[TCW]*TCPConsolidation

	SimTime Time // this is our fake time--accounting for pauses & simRate..

	ATISLetter map[av.ICAOAirportCode]string // airport ICAO -> single letter "A"-"Z"
	ATIS       [10]string
	GIText     [10]string

	LaunchConfig LaunchConfig

	RestrictionAreas map[int]av.RestrictionArea

	Paused  bool
	SimRate float32

	ATPAEnabled     bool                                                    // True if ATPA is enabled system-wide
	ATPAVolumeState map[av.ICAOAirportCode]map[string]*ATPAVolumeState      // airport -> volumeId -> state
	ATPARunwayState map[av.ICAOAirportCode]map[av.RunwayID]*ATPARunwayState // airport -> runway -> state

	// Automatic handoff processing (AHOP) inhibits: site-wide (STARS 8.8,
	// p. 8-13) and per-TCP (STARS 4.3, p. 4-30). TCPs with nothing inhibited
	// are absent from the map.
	AutoHandoffSiteInhibited bool
	AutoHandoffTCPInhibits   map[ControlPosition]AutoHandoffInhibit
}

// CommonState represents the sim state that is both used server side and client-side.
type CommonState struct {
	DynamicState
	StaticState

	// SimDescription is how the sim is named to its users.
	SimDescription string
	VFRRunways     map[av.ICAOAirportCode]av.Runway // fixed for the sim; see Sim.vfrRunway
}

// StaticState is the part of CommonState that a sim's configuration fixes.
// The configuration comes from the scenario and facility files, which a
// server and its clients both have, so each of them builds its own
// StaticState with MakeStaticState and it is never sent.
//
// Nothing may change a StaticState's contents. Its airports, inbound flows,
// and control positions are the ones in the scenario tables, which every sim
// of a server shares and which a client shares with its local server.
type StaticState struct {
	Airports          map[av.ICAOAirportCode]*av.Airport
	Controllers       map[ControlPosition]*av.Controller
	DepartureAirports map[av.ICAOAirportCode]any
	ArrivalAirports   map[av.ICAOAirportCode]any
	Fixes             map[string]math.Point2LL

	ConfigurationId string // Short identifier for the configuration (from scenario's "configuration" field)

	// ListedPositions maps the positions that the scenario info window lists
	// besides the human ones to descriptions of their roles; nil lists them all.
	ListedPositions map[ControlPosition]string
	// ATISAirports lists, in order, the airports the scenario info window's
	// ATIS / METAR section shows, of those it would show by default; nil
	// shows all of them.
	ATISAirports []av.ICAOAirportCode

	Airspace map[ControlPosition]map[string][]av.ControllerAirspaceVolume // position -> vol name -> definition

	DepartureRunways   []DepartureRunway
	ArrivalRunways     []ArrivalRunway
	HistoricalScenario bool
	InboundFlows       map[string]*av.InboundFlow
	// ArrivalHoldFixes gives, by inbound flow and then by arrival index, the
	// fix where a virtual controller can hold the arrival; see
	// Sim.arrivalHoldFix. Arrivals that can't be held are absent.
	ArrivalHoldFixes map[string]map[int]string
	Emergencies      []Emergency

	Center                    math.Point2LL
	Range                     float32
	ScenarioCenter            math.Point2LL
	ScenarioRange             float32
	ScenarioAltitudeLimits    AltitudeLimits
	ScenarioAltitudeRange     [2]int
	ScenarioDefaultVideoMaps  []string
	ScenarioDefaultVideoGroup string

	FacilityAdaptation FacilityAdaptation
	// ERAMCoordination is the pseudo-ERAM adaptation this sim uses to derive
	// entry/exit fixes, resolved at load from the ERAM host (ARTCC) config for
	// this facility's TRACON computer id. Nil if none is adapted.
	ERAMCoordination *enroute.Coordination

	Facility          string
	MagneticVariation float32
	NmPerLongitude    float32

	ScenarioName  string
	ScenarioBrief string

	TFRs []av.TFR

	HandoffIDs []HandoffID
}

// DerivedState collects state used on the client-side that is derived from Sim state that is not
// shared with the client.
type DerivedState struct {
	Tracks map[av.ADSBCallsign]*Track
	// OnFrequency holds the aircraft whose pilots are on a controller's
	// frequency, whether or not radar sees them.
	OnFrequency             map[av.ADSBCallsign]*OnFrequencyAircraft
	LastSTTCallsigns        map[TCW]av.ADSBCallsign
	UnassociatedFlightPlans []*FlightPlan // Unassociated ones, including unsupported DBs
	ReleaseDepartures       []ReleaseDeparture

	// The launch control window's manual launch slots; empty for kinds whose
	// launches are automatic.
	DepartureLaunchSlots []DepartureLaunchSlot
	InboundLaunchSlots   []InboundLaunchSlot
}

type ReleaseDeparture struct {
	ADSBCallsign        av.ADSBCallsign
	DepartureAirport    av.ICAOAirportCode
	DepartureController ControlPosition
	Released            bool
	Squawk              av.Squawk
	ListIndex           int
	AircraftType        string
	Exit                string
}

// UserState is the simulation-related state provided to a user on the client-side.
type UserState struct {
	CommonState
	DerivedState
}

// StateUpdate encapsulates the simulation state data sent from server to client each tick.
type StateUpdate struct {
	DynamicState
	DerivedState
	FlightStripACIDs      []ACID
	NextPilotTransmission *PilotTransmission
}

///////////////////////////////////////////////////////////////////////////

// makeDerivedState creates a DerivedState from the current simulation state.  It builds Tracks from
// Aircraft and gathers flight plan information from STARSComputer. This is called when preparing
// state updates for clients.
func makeDerivedState(s *Sim) DerivedState {
	ds := DerivedState{
		UnassociatedFlightPlans: s.STARSComputer.FlightPlans,
		LastSTTCallsigns:        make(map[TCW]av.ADSBCallsign),
	}
	for tcw := range s.lastSTTCommands {
		if cs := s.lastAddressedCallsign(tcw); cs != "" {
			ds.LastSTTCallsigns[tcw] = cs
		}
	}
	ds.DepartureLaunchSlots, ds.InboundLaunchSlots = s.currentLaunchSlots()

	// Build ReleaseDepartures from STARSComputer.HoldForRelease
	for _, ac := range s.STARSComputer.HoldForRelease {
		fp, _, _ := s.getFlightPlanForACID(ACID(ac.ADSBCallsign))
		if fp == nil {
			s.lg.Warnf("%s: no flight plan for hold for release aircraft", string(ac.ADSBCallsign))
			continue
		}
		ds.ReleaseDepartures = append(ds.ReleaseDepartures,
			ReleaseDeparture{
				ADSBCallsign:        ac.ADSBCallsign,
				DepartureAirport:    ac.DepartureAirport,
				DepartureController: fp.InboundHandoffController,
				Released:            ac.Instructions.Release.Released,
				Squawk:              ac.Squawk,
				ListIndex:           fp.ListIndex,
				AircraftType:        fp.AircraftType,
				Exit:                fp.ExitFix,
			})
	}

	// Build Tracks from Aircraft
	ds.Tracks = make(map[av.ADSBCallsign]*Track)
	for callsign, ac := range util.SortedMap(s.Aircraft) {
		if !s.isRadarVisible(ac) {
			continue
		}

		rt := Track{
			RadarTrack:        ac.GetRadarTrack(s.State.SimTime),
			FlightPlan:        ac.FlightPlan,
			DepartureAirport:  ac.DepartureAirport,
			ArrivalAirport:    ac.ArrivalAirport,
			OnApproach:        ac.OnApproach(false), /* don't check altitude */
			RouteFixes:        ac.GetRouteFixes(),
			AssignedHeading:   ac.assignedHeading(),
			MVAsApply:         ac.MVAsApply(),
			HoldForRelease:    ac.HoldForRelease,
			MissingFlightPlan: ac.MissingFlightPlan,
			IsTentative:       s.State.SimTime.Sub(ac.FirstSeen) < 5*time.Second,
			DepartedHere:      ac.DepartedHere(),
			VirtuallyControlled: ac.FlightPlan != nil &&
				s.isVirtualController(ac.FlightPlan.TrackingController),
		}
		if vol := ac.ATPAVolume(); vol != nil {
			rt.ATPAVolumeId = vol.Id
		}

		for _, wp := range ac.Nav.Waypoints {
			rt.Route = append(rt.Route, wp.Location)
		}

		ds.Tracks[callsign] = &rt
	}

	ds.OnFrequency = make(map[av.ADSBCallsign]*OnFrequencyAircraft)
	for callsign, ac := range util.SortedMap(s.Aircraft) {
		if ac.ControllerFrequency != "" {
			ds.OnFrequency[callsign] = s.makeOnFrequencyAircraft(ac)
		}
	}

	// Coasting tracks move on from their targets' last reports.
	for _, fp := range s.STARSComputer.FlightPlans {
		if fp.IsCoasting() {
			rt := fp.Coast.LastReport
			rt.Location = fp.Coast.Position(s.State.SimTime, s.State.MagneticVariation)
			ds.Tracks[rt.ADSBCallsign] = &Track{RadarTrack: rt, FlightPlan: fp}
		}
	}

	// Make up fake tracks for unsupported datablocks
	for i, fp := range s.STARSComputer.FlightPlans {
		if fp.Location.IsZero() {
			continue
		}
		callsign := av.ADSBCallsign("__" + string(fp.ACID))
		ds.Tracks[callsign] = &Track{
			RadarTrack: av.RadarTrack{
				ADSBCallsign: callsign,
				Location:     fp.Location,
			},
			FlightPlan: s.STARSComputer.FlightPlans[i],
		}
	}

	return ds
}

// newCommonState builds the state of a new sim. reporting gives, in sorted
// order, the airports that have weather reports. Each starts with an ATIS.
func newCommonState(config NewSimConfiguration, startTime time.Time, model *wx.Model,
	reporting []av.ICAOAirportCode, r *rand.Rand, lg *log.Logger) *CommonState {
	// Roll back the start time to account for prespawn
	startTime = startTime.Add(-initialSimSeconds * time.Second)

	ss := &CommonState{
		DynamicState: DynamicState{
			CurrentConsolidation: make(map[TCW]*TCPConsolidation),

			ATISLetter: make(map[av.ICAOAirportCode]string),

			LaunchConfig: config.LaunchConfig,

			SimRate: 1,
			SimTime: NewSimTime(startTime),

			ATPAEnabled:     true,
			ATPAVolumeState: initATPAVolumeState(config.Airports),
			ATPARunwayState: initATPARunwayState(config.Airports),

			AutoHandoffTCPInhibits: make(map[ControlPosition]AutoHandoffInhibit),
		},
		StaticState: MakeStaticState(config),

		SimDescription: config.Description,
		VFRRunways:     make(map[av.ICAOAirportCode]av.Runway),
	}

	for _, ap := range reporting {
		ss.ATISLetter[ap] = string(rune('A' + r.Intn(26)))
	}

	// Build unified restriction areas map from facility adaptation
	ss.RestrictionAreas = make(map[int]av.RestrictionArea, len(config.FacilityAdaptation.RestrictionAreas))
	maps.Copy(ss.RestrictionAreas, config.FacilityAdaptation.RestrictionAreas)

	// Add TFR restriction areas in the 101-200 range unless disabled
	if !config.DisableTFRRestrictionAreas {
		for _, tfr := range config.TFRs {
			ra := av.RestrictionAreaFromTFR(tfr)
			// Find the smallest unused key in 101-200
			placed := false
			for key := av.MaxRestrictionAreas + 1; key <= 2*av.MaxRestrictionAreas; key++ {
				if _, exists := ss.RestrictionAreas[key]; !exists {
					ss.RestrictionAreas[key] = ra
					placed = true
					break
				}
			}
			if !placed {
				lg.Warnf("no available system restriction area slot for TFR %q", tfr.LocalName)
			}
		}
	}

	// Consolidate all positions to the root TCW
	defaultConsolidation := config.ControllerConfiguration.DefaultConsolidation
	rootTCP, _ := defaultConsolidation.RootPosition()
	rootCons := &TCPConsolidation{PrimaryTCP: rootTCP}
	ss.CurrentConsolidation[TCW(rootTCP)] = rootCons
	for _, tcp := range defaultConsolidation.AllPositions() {
		if tcp != rootTCP {
			rootCons.SecondaryTCPs = append(rootCons.SecondaryTCPs,
				SecondaryTCP{TCP: tcp, Type: ConsolidationFull})
			ss.CurrentConsolidation[TCW(tcp)] = &TCPConsolidation{}
		}
	}

	for name, ap := range ss.Airports {
		if ap.VFRRateSum() > 0 {
			ap := db.DB.Airports[name]
			wind := model.Lookup(ap.Location, float32(ap.Elevation), startTime).WindDirection()
			if rwy, ok := ss.selectVFRRunway(ap, wind); ok {
				ss.VFRRunways[name] = rwy
			} else {
				lg.Errorf("%s: unable to find runway for VFRs", name)
			}
		}
	}

	return ss
}

// MakeStaticState builds the part of a sim's state that its configuration
// fixes. The same configuration gives the same StaticState on a server and on
// its clients.
func MakeStaticState(config NewSimConfiguration) StaticState {
	ss := StaticState{
		ScenarioBrief: config.Brief,

		Airports:    config.Airports,
		Controllers: maps.Clone(config.ControlPositions),
		Fixes:       config.Fixes,

		ConfigurationId: config.ConfigurationId,
		ListedPositions: maps.Clone(config.ControllerConfiguration.ListedPositions),
		ATISAirports:    slices.Clone(config.ControllerConfiguration.ATISAirports),

		DepartureRunways:   config.DepartureRunways,
		ArrivalRunways:     config.ArrivalRunways,
		InboundFlows:       config.InboundFlows,
		HistoricalScenario: config.HistoricalScenario,
		Emergencies:        config.Emergencies,

		Center:                    config.Center,
		Range:                     config.Range,
		ScenarioCenter:            config.ScenarioCenter,
		ScenarioRange:             config.ScenarioRange,
		ScenarioAltitudeLimits:    config.ScenarioAltitudeLimits,
		ScenarioAltitudeRange:     config.ScenarioAltitudeRange,
		ScenarioDefaultVideoMaps:  config.DefaultMaps,
		ScenarioDefaultVideoGroup: config.DefaultMapGroup,

		FacilityAdaptation: deep.MustCopy(config.FacilityAdaptation),
		ERAMCoordination:   config.ERAMCoordination,

		Facility:          config.Facility,
		MagneticVariation: config.MagneticVariation,
		NmPerLongitude:    config.NmPerLongitude,
		ScenarioName:      config.ScenarioName,

		TFRs: config.TFRs,

		HandoffIDs: config.HandoffIDs,
	}

	if len(config.ControllerAirspace) > 0 {
		ss.Airspace = make(map[ControlPosition]map[string][]av.ControllerAirspaceVolume)
		for ctrl, vnames := range config.ControllerAirspace {
			if _, ok := ss.Airspace[ctrl]; !ok {
				ss.Airspace[ctrl] = make(map[string][]av.ControllerAirspaceVolume)
			}
			for _, vname := range vnames {
				// Remap from strings provided in the scenario to the
				// actual volumes defined in the scenario group.
				ss.Airspace[ctrl][vname] = config.Airspace.Volumes[vname]
			}
		}
	}

	ss.ArrivalHoldFixes = findArrivalHoldFixes(config.InboundFlows, config.ControlPositions,
		config.ControllerConfiguration.DefaultConsolidation, &config.FacilityAdaptation,
		config.ERAMCoordination, config.ConfigurationId,
		ActiveRunwayIDs(config.DepartureRunways, config.ArrivalRunways))

	ss.DepartureAirports = make(map[av.ICAOAirportCode]any)
	for name := range config.LaunchConfig.DepartureRates {
		ss.DepartureAirports[name] = nil
	}
	for name, ap := range ss.Airports {
		if ap.VFRRateSum() > 0 {
			ss.DepartureAirports[name] = nil
		}
	}

	ss.ArrivalAirports = make(map[av.ICAOAirportCode]any)
	for _, airportRates := range config.LaunchConfig.InboundFlowRates {
		for name := range airportRates {
			if name != "overflights" {
				ss.ArrivalAirports[av.ICAOAirportCode(name)] = nil
			}
		}
	}

	return ss
}

func (ss *CommonState) Locate(s string) (math.Point2LL, bool) {
	s = strings.ToUpper(s)
	// ScenarioGroup's definitions take precedence...
	if ap, ok := ss.Airports[av.ICAOAirportCode(s)]; ok {
		return ap.Location, true
	} else if p, ok := ss.Fixes[s]; ok {
		return p, true
	} else if n, ok := db.DB.Navaids[s]; ok {
		return n.Location, ok
	} else if ap, ok := db.DB.Airports[av.ICAOAirportCode(s)]; ok {
		return ap.Location, ok
	} else if ap, ok := db.DB.LookupFAAAirport(av.FAAAirportCode(s)); ok {
		return ap.Location, ok
	} else if f, ok := db.DB.Fixes[s]; ok {
		return f.Location, ok
	} else if p, err := math.ParseLatLong([]byte(s)); err == nil {
		return p, true
	} else if ap, rwy, ok := strings.Cut(s, "/"); ok {
		if ap, ok := db.DB.Airports[av.ICAOAirportCode(ap)]; ok {
			if idx := slices.IndexFunc(ap.Runways, func(r av.Runway) bool { return string(r.Id) == rwy }); idx != -1 {
				return ap.Runways[idx].Threshold, true
			}
		}
	}
	return db.LocateFRD(s, ss.Locate)
}

// Airways returns the airways published under the given name.
func (ss *CommonState) Airways(name string) ([]av.Airway, bool) {
	aw, ok := db.DB.Airways[name]
	return aw, ok
}

func (ss *CommonState) LocateDME(s string) (math.Point2LL, int, bool) {
	return db.DB.LookupDME(s)
}

func (ss *CommonState) Declination(s string) (float32, bool) {
	return db.DB.Declination(s)
}

// ActiveArrivalRunways returns the runways in use for arrivals at the
// airport.
func (ss *CommonState) ActiveArrivalRunways(airport av.ICAOAirportCode) []av.RunwayID {
	var runways []av.RunwayID
	for _, ar := range ss.ArrivalRunways {
		if rwy := ar.Runway.Base(); ar.Airport == airport && !slices.Contains(runways, rwy) {
			runways = append(runways, rwy)
		}
	}
	return runways
}

// LandsAt reports whether a flight under the given rules can land at the
// airport in this sim: it is one of the scenario's airports and, for an IFR
// flight, it has approaches or the scenario lands arrivals there.
func (ss *CommonState) LandsAt(airport av.ICAOAirportCode, rules av.FlightRules) bool {
	ap, ok := ss.Airports[airport]
	if !ok {
		return false
	}
	_, landsArrivals := ss.ArrivalAirports[airport]
	return rules != av.FlightRulesIFR || len(ap.Approaches) > 0 || landsArrivals
}

///////////////////////////////////////////////////////////////////////////
// CommonState methods for controller/consolidation management

func (ss *CommonState) IsExternalController(pos ControlPosition) bool {
	// Resolve consolidated positions to whoever currently controls them
	resolved := ss.ResolveController(pos)
	ctrl, ok := ss.Controllers[resolved]
	return ok && ctrl.FacilityIdentifier != ""
}

func (ss *CommonState) IsLocalController(pos ControlPosition) bool {
	// Resolve consolidated positions to whoever currently controls them
	resolved := ss.ResolveController(pos)
	ctrl, ok := ss.Controllers[resolved]
	return ok && ctrl.FacilityIdentifier == ""
}

// PendingInboundOwner returns the local position that will receive a flight
// that an external facility tracks and that no local position has owned, as
// long as the external facility has not started a handoff. STARS shows the
// track to that position as its own and lets it take control early (STARS
// 5.1.4). It returns "" for any other flight.
func (ss *CommonState) PendingInboundOwner(fp *FlightPlan) ControlPosition {
	if fp.HandoffController != "" || fp.LastLocalController != "" ||
		!ss.IsExternalController(fp.TrackingController) {
		return ""
	}
	return fp.InboundHandoffController
}

func (ss *CommonState) ResolveController(pos ControlPosition) ControlPosition {
	// Check who actually controls this position via consolidation.
	for _, cons := range ss.CurrentConsolidation {
		if cons.ControlsPosition(pos) {
			return cons.PrimaryTCP
		}
	}

	return pos
}

func (ss *CommonState) GetPositionsForTCW(tcw TCW) []ControlPosition {
	if cons, ok := ss.CurrentConsolidation[tcw]; ok {
		return cons.OwnedPositions()
	}
	return nil
}

// TCWControlsPosition returns true if the given TCW controls the specified position
// (either as primary or as a secondary position).
func (ss *CommonState) TCWControlsPosition(tcw TCW, pos ControlPosition) bool {
	cons, ok := ss.CurrentConsolidation[tcw]
	return ok && cons.ControlsPosition(pos)
}

func (ss *CommonState) TCWForPosition(pos ControlPosition) TCW {
	for tcw, cons := range ss.CurrentConsolidation {
		if cons.ControlsPosition(pos) {
			return tcw
		}
	}
	return TCW(pos) // it may be a center or external controller, etc.
}

// PrimaryPositionForTCW returns the primary position for the given TCW.
// Returns the TCW as position if no consolidation state exists or if Primary is empty.
func (ss *CommonState) PrimaryPositionForTCW(tcw TCW) ControlPosition {
	if cons, ok := ss.CurrentConsolidation[tcw]; ok && cons.PrimaryTCP != "" {
		return cons.PrimaryTCP
	}
	return ControlPosition(tcw)
}

// Track is what the radar sees of an aircraft and the flight plan
// associated with it, with what the scopes need of where it is going.
type Track struct {
	av.RadarTrack

	FlightPlan *FlightPlan

	DepartureAirport    av.ICAOAirportCode
	ArrivalAirport      av.ICAOAirportCode
	OnApproach          bool
	RouteFixes          []string // Ordered route waypoint fix names (no truncation)
	AssignedHeading     int      // Controller-assigned heading from nav (0 if none)
	ATPAVolumeId        string   // Id of the ATPA volume of the aircraft's approach, if it has one; see CommonState.ATPAVolume
	MVAsApply           bool
	HoldForRelease      bool
	MissingFlightPlan   bool
	Route               []math.Point2LL
	IsTentative         bool // first 5 seconds after first contact
	DepartedHere        bool // took off in the sim rather than entering it in flight
	VirtuallyControlled bool // tracked by a virtual controller rather than a human one
}

// ATPAVolume returns the ATPA volume of the approach that the track's
// aircraft flies, or nil if it has none.
func (ss *CommonState) ATPAVolume(trk *Track) *av.ATPAVolume {
	if ap, ok := ss.Airports[trk.ArrivalAirport]; ok && trk.ATPAVolumeId != "" {
		return ap.ATPAVolumes[trk.ATPAVolumeId]
	}
	return nil
}

// OnFrequencyAircraft is an aircraft whose pilot is on a controller's
// frequency: what the controller can say to the pilot depends on it. It
// is the aircraft itself, not what radar sees of it.
type OnFrequencyAircraft struct {
	ADSBCallsign        av.ADSBCallsign
	ControllerFrequency ControlPosition
	Phase               nav.FlightPhase
	DepartedHere        bool // took off in the sim
	AircraftType        string

	Position math.Point2LL
	Altitude float32
	Heading  math.MagneticHeading
	IAS      float32

	DepartureAirport         av.ICAOAirportCode
	ArrivalAirport           av.ICAOAirportCode
	ClearedForApproach       bool
	ApproachId               string                   // Id of the approach the pilot expects, if any: a key of the arrival airport's Approaches, or "_VIS" and the runway for the visual approach to a runway
	Fixes                    []string                 // The fixes the controller may name to the pilot
	ReportingPoints          []av.ReportingPoint      // Expected charted visual's reporting points that aren't behind the aircraft
	RouteFixes               []string                 // Ordered route waypoint fix names (no truncation)
	STARRunwayFixes          map[av.RunwayID][]string // Runway -> the named fixes of the STAR's transition to it
	ExpectedDirectFix        string                   // Fix the controller said to "expect direct", if any
	AssignedHeading          int                      // Controller-assigned heading from nav (0 if none)
	OnHeadingLeg             bool                     // Flying a heading leg of a procedure, like a SID's after the climb off the runway
	AssignedSpeed            av.Airspeed              // Controller-assigned speed from nav (zero if none)
	SID                      string
	STAR                     string
	RequestedFlightFollowing bool // VFR aircraft that has requested flight following
	WaitingForGoAhead        bool // VFR aircraft that made an abbreviated request and waits for "go ahead"

	// What the pilot asked for or reported.
	ApproachRequest         string            // Id of the approach the pilot asks for, once they have decided on one; in the form of ApproachId
	FieldInSight            bool              // The pilot reported the airport in sight
	ReportingPointInSight   string            // Id of the expected charted visual's reporting point that the pilot reported in sight, if any
	RequestedVisualApproach bool              // The pilot asked for the visual approach with the airport in sight
	TrafficInSight          []av.ADSBCallsign // The traffic the pilot reported in sight, oldest first
}

func (t *Track) IsAssociated() bool {
	return t.FlightPlan != nil
}

func (t *Track) IsUnassociated() bool {
	return t.FlightPlan == nil
}

func (t *Track) IsUnsupportedDB() bool {
	return t.FlightPlan != nil && !t.FlightPlan.Location.IsZero()
}

// IsCoasting reports whether the tracker lost the track's target and the
// track has yet to coast out.
func (t *Track) IsCoasting() bool {
	return t.FlightPlan != nil && t.FlightPlan.IsCoasting()
}

func (t *Track) IsDeparture() bool {
	return t.IsAssociated() && t.FlightPlan.TypeOfFlight == av.FlightTypeDeparture
}

func (t *Track) IsArrival() bool {
	return t.IsAssociated() && t.FlightPlan.TypeOfFlight == av.FlightTypeArrival
}

func (t *Track) IsOverflight() bool {
	return t.IsAssociated() && t.FlightPlan.TypeOfFlight == av.FlightTypeOverflight
}

// ControlledBy returns true if the given TCW owns the track. Track ownership is
// determined by the OwningTCW field, which is set when the track is
// accepted/spawned and updated during full consolidation.
func (t *Track) ControlledBy(tcw TCW) bool {
	return t != nil && t.IsAssociated() && t.FlightPlan.OwningTCW == tcw
}

func (s *Sim) CreateRestrictionArea(ra av.RestrictionArea) (int, error) {
	ra.UpdateTriangles()

	// Find the smallest unused key in 1-MaxRestrictionAreas (user range)
	for key := 1; key <= av.MaxRestrictionAreas; key++ {
		if _, exists := s.State.RestrictionAreas[key]; !exists {
			s.State.RestrictionAreas[key] = ra
			s.publish()
			return key, nil
		}
	}

	return 0, ErrTooManyRestrictionAreas
}

func (s *Sim) UpdateRestrictionArea(idx int, ra av.RestrictionArea) error {
	if idx < 1 || idx > av.MaxRestrictionAreas {
		return ErrInvalidRestrictionAreaIndex
	}
	if _, exists := s.State.RestrictionAreas[idx]; !exists {
		return ErrInvalidRestrictionAreaIndex
	}

	// Update the triangulation just in case it's been moved.
	ra.UpdateTriangles()

	s.State.RestrictionAreas[idx] = ra
	s.publish()
	return nil
}

func (s *Sim) DeleteRestrictionArea(idx int) error {
	if idx < 1 || idx > av.MaxRestrictionAreas {
		return ErrInvalidRestrictionAreaIndex
	}
	if _, exists := s.State.RestrictionAreas[idx]; !exists {
		return ErrInvalidRestrictionAreaIndex
	}

	delete(s.State.RestrictionAreas, idx)
	s.publish()
	return nil
}

func (s *Sim) UpdateATISGIText(_ TCW, line int, auxiliary bool, atis *string, text *string) error {
	// Main and auxiliary commands use different line domains even though they
	// update the same shared arrays.
	if auxiliary {
		if line <= 0 || line >= len(s.State.ATIS) {
			return ErrIllegalLine
		}
	} else if line != 0 {
		return ErrIllegalLine
	}
	if atis != nil {
		// nil means "leave ATIS unchanged"; empty string means "clear ATIS".
		switch len(*atis) {
		case 0:
			s.State.ATIS[line] = ""
		case 1:
			if ch := (*atis)[0]; ch < 'A' || ch > 'Z' {
				return ErrIllegalATIS
			}
			s.State.ATIS[line] = *atis
		default:
			return ErrIllegalATIS
		}
	}
	if text != nil {
		s.State.GIText[line] = *text
	}

	s.publish()
	return nil
}

func (s *Sim) makeOnFrequencyAircraft(ac *Aircraft) *OnFrequencyAircraft {
	oa := &OnFrequencyAircraft{
		ADSBCallsign:             ac.ADSBCallsign,
		ControllerFrequency:      ac.ControllerFrequency,
		Phase:                    ac.Phase(),
		DepartedHere:             ac.DepartedHere(),
		AircraftType:             ac.AircraftType,
		Position:                 ac.Position(),
		Altitude:                 ac.Altitude(),
		Heading:                  ac.Heading(),
		IAS:                      ac.IAS(),
		DepartureAirport:         ac.DepartureAirport,
		ArrivalAirport:           ac.ArrivalAirport,
		ClearedForApproach:       ac.Nav.Approach.Cleared,
		ApproachId:               ac.Nav.Approach.AssignedId,
		Fixes:                    ac.GetSTTFixes(db.DB.IsARTCC(s.State.Facility)),
		ReportingPoints:          ac.ReportingPointsAhead(),
		RouteFixes:               ac.GetRouteFixes(),
		STARRunwayFixes:          ac.STARRunwayFixes(),
		ExpectedDirectFix:        ac.Nav.ExpectedDirectFix,
		AssignedHeading:          ac.assignedHeading(),
		OnHeadingLeg:             ac.Nav.OnHeadingLeg(),
		SID:                      ac.SID,
		STAR:                     ac.STAR,
		RequestedFlightFollowing: ac.RequestedFlightFollowing,
		WaitingForGoAhead:        ac.Instructions.WaitingForGoAhead,
		ApproachRequest:          ac.ApproachRequest,
		FieldInSight:             ac.Sightings.FieldInSight,
		RequestedVisualApproach:  ac.Sightings.RequestedVisualApproach,
		TrafficInSight: util.MapSlice(ac.Sightings.Traffic,
			func(seen SeenAircraft) av.ADSBCallsign { return seen.Callsign }),
	}
	if rp := ac.Sightings.ReportingPoint; rp != nil {
		oa.ReportingPointInSight = rp.Id
	}
	if sr := ac.Nav.Speed.Assigned; sr != nil {
		oa.AssignedSpeed = sr.Speed()
	}
	return oa
}
