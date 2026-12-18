// nav/nav.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"errors"
	"fmt"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"github.com/brunoga/deep"
)

// Errors used by the nav package
var (
	ErrClearedForUnexpectedApproach = errors.New("Cleared for unexpected approach")
	ErrFixIsTooFarAway              = errors.New("Fix is too far away")
	ErrInvalidApproach              = errors.New("Invalid approach")
	ErrInvalidFix                   = errors.New("Invalid fix")
	ErrNotClearedForApproach        = errors.New("Aircraft has not been cleared for an approach")
	ErrNotFlyingRoute               = errors.New("Aircraft is not currently flying its assigned route")
	ErrUnableCommand                = errors.New("Unable")
	ErrUnknownApproach              = errors.New("Unknown approach")
)

// Nav flies one aircraft: its Instructions say what it has been told to do and FlightState where
// that has gotten it. Pointers are used for optional values; nil -> unset/unspecified.
type Nav struct {
	Instructions             // Controller instructions / filed route
	FlightState  FlightState // Physical aircraft state (position, heading, etc.)
	Perf         av.AircraftPerformance
	Airwork      *Airwork
	Prespawn     bool

	ExpectedDirectFix string

	FinalAltitude float32

	// DescentRate is the rate, in feet per minute, of the descent the
	// aircraft is in: the one it was told or planned to fly at its last
	// update, if its altitude target was still below it then, and otherwise
	// zero. It is what the aircraft is flying toward, not its vertical speed.
	// A descent toward a restriction ahead continues once started, rather
	// than leveling off whenever the descent planning would wait a little
	// longer.
	DescentRate float32

	// RouteAltitudeActions is set at creation time if the route includes
	// /c, /d, /cvs, or /dvs altitude actions at any of its waypoints. If it
	// does, those actions govern the aircraft's altitude and DepartOnCourse
	// doesn't climb it to its cruise altitude until a /cfiled action clears
	// this. (Waypoints are dropped from the route as they are passed, so this
	// must be recorded up front.)
	RouteAltitudeActions bool

	PendingWaypointActionEvents []av.WaypointActionEvent

	// Requests is what the pilot has decided to ask the controller for and
	// the sim hasn't yet taken; see TakePilotRequests.
	Requests PilotRequests

	Delays PilotDelays
	Rand   *rand.Rand

	// Session recording
	recorder      Recorder
	recordStarted bool
	recordDepth   int     // in progress count
	lookups       Lookups // av.db information source (or proxy during reply)
}

// Instructions is what the aircraft has been told to do, by its controllers and by its route, and
// how far it has gotten with it. This is what's changed by controller instructions and what is
// rolled back on a correction.
type Instructions struct {
	Altitude Altitude
	Speed    Speed
	Heading  Heading
	Approach Approach

	FixAssignments map[string]FixAssignment

	// DeferredNavHeading stores a heading/direct fix assignment from the
	// controller that the pilot has not yet started to follow.  Note that
	// only a single such assignment is stored; for example, if the
	// controller issues a first heading and then a second shortly
	// afterward, before the first has been followed, it's fine for the
	// second to override it.
	DeferredNavHeading *DeferredNavHeading

	// LateralAtAltitude is a heading, turn, or direct-to that the pilot
	// starts when the aircraft leaves or reaches an altitude.
	LateralAtAltitude *LateralAtAltitude

	Waypoints av.WaypointArray

	// PassedWaypoint is the route fix behind the aircraft on the leg it is
	// flying: the last one it passed, or the start of a leg it joined
	// partway along.
	PassedWaypoint av.Waypoint
}

// PilotRequests are what the pilot has decided to ask the controller for, or
// to do on their own, since the sim last took them.
type PilotRequests struct {
	ApproachClearance bool // close to the approach with no clearance
	GoAround          bool // reached the FAF with no clearance
	Vectors           bool // overshot the localizer
	Altitude          bool // vectored off a STAR or approach with no altitude
}

// TakePilotRequests returns what the pilot wants to ask for or do and clears
// it, so that each request is acted on once.
func (nav *Nav) TakePilotRequests() PilotRequests {
	defer nav.record("TakePilotRequests")()
	r := nav.Requests
	nav.Requests = PilotRequests{}
	return r
}

type UpdateResult struct {
	PassedWaypoint *av.Waypoint
	ActionEvents   []av.WaypointActionEvent
}

// TakeSnapshot returns a copy of the aircraft's instructions for
// RestoreSnapshot to roll back to.
func (nav *Nav) TakeSnapshot() Instructions {
	return deep.MustCopy(nav.Instructions)
}

// RestoreSnapshot puts back the instructions TakeSnapshot returned, undoing what the aircraft has
// been told since.
func (nav *Nav) RestoreSnapshot(snap Instructions) {
	defer nav.record("RestoreSnapshot", snap)()
	nav.Instructions = snap
}

// DelayRange is the range of times from which a pilot's delay in starting
// to follow an instruction is drawn.
type DelayRange struct {
	Min, Max time.Duration
}

// PilotDelays holds the ranges of pilot delays for each kind of
// instruction and for each situation the pilot may be in when it is issued.
type PilotDelays struct {
	Altitude               DelayRange
	AltitudeAfterSpeed     DelayRange
	HeadingApproachCleared DelayRange
	HeadingFromHeading     DelayRange
	HeadingFromLNAV        DelayRange
	DirectExpected         DelayRange
	DirectFromLNAV         DelayRange
	DirectFromHeading      DelayRange
	OnCourse               DelayRange
	// PendingApproachCleared caps the delay of a heading or direct that
	// is still pending when the aircraft is cleared for an approach.
	PendingApproachCleared DelayRange
}

// BriefPilotDelays and RealisticPilotDelays are the two sets of pilot delays
// offered when a sim is created: short ones that keep traffic moving, and
// longer ones meant to match how long real pilots take to respond.
var (
	BriefPilotDelays = PilotDelays{
		Altitude:               DelayRange{3 * time.Second, 4 * time.Second},
		AltitudeAfterSpeed:     DelayRange{3 * time.Second, 4 * time.Second},
		HeadingApproachCleared: DelayRange{2 * time.Second, 3 * time.Second},
		HeadingFromHeading:     DelayRange{2 * time.Second, 3 * time.Second},
		HeadingFromLNAV:        DelayRange{3 * time.Second, 4 * time.Second},
		DirectExpected:         DelayRange{3 * time.Second, 4 * time.Second},
		DirectFromLNAV:         DelayRange{4 * time.Second, 7 * time.Second},
		DirectFromHeading:      DelayRange{8 * time.Second, 13 * time.Second},
		OnCourse:               DelayRange{8 * time.Second, 13 * time.Second},
		PendingApproachCleared: DelayRange{1 * time.Second, 3 * time.Second},
	}

	RealisticPilotDelays = PilotDelays{
		Altitude:               DelayRange{9500 * time.Millisecond, 11500 * time.Millisecond},
		AltitudeAfterSpeed:     DelayRange{3 * time.Second, 6 * time.Second},
		HeadingApproachCleared: DelayRange{10 * time.Second, 12 * time.Second},
		HeadingFromHeading:     DelayRange{9 * time.Second, 11 * time.Second},
		HeadingFromLNAV:        DelayRange{10 * time.Second, 12 * time.Second},
		DirectExpected:         DelayRange{9 * time.Second, 12 * time.Second},
		DirectFromLNAV:         DelayRange{9 * time.Second, 12 * time.Second},
		DirectFromHeading:      DelayRange{10 * time.Second, 12 * time.Second},
		OnCourse:               DelayRange{9 * time.Second, 11 * time.Second},
		PendingApproachCleared: DelayRange{8500 * time.Millisecond, 10500 * time.Millisecond},
	}
)

func (nav *Nav) drawDelay(r DelayRange) time.Duration {
	return nav.Rand.DurationRange(r.Min, r.Max)
}

func MakeArrivalNav(callsign av.ADSBCallsign, arr *av.Arrival, depAirport, arrAirport av.ICAOAirportCode,
	cruiseAlt int, perf av.AircraftPerformance, delays PilotDelays, randomizeAltitudeRange bool,
	nmPerLongitude float32, magneticVariation float32, model *wx.Model, simTime Time, r *rand.Rand,
	lg *log.Logger) *Nav {
	if nav := makeNav(callsign, depAirport, arrAirport, cruiseAlt, perf, delays, arr.Route(arrAirport),
		randomizeAltitudeRange, nmPerLongitude, magneticVariation, r, lg); nav != nil {
		if !arr.SpeedRestriction.IsZero() {
			sr := arr.SpeedRestriction
			nav.Speed.Restriction = &sr
		}
		nav.FlightState.Progress = PhaseArrival
		i := nav.startAirborne(arr.InitialAltitudes, arr.InitialSpeed, model, simTime)
		nav.FinalAltitude = max(nav.FinalAltitude, nav.FlightState.Altitude)

		if alt := arr.AssignedAltitudeAt(i); alt > 0 {
			// Descend to the assigned altitude but then hold that until
			// either DVS or further descents are given.
			nav.setAssignedAltitude(alt)
		}
		if arr.ClearedAltitude > 0 {
			nav.Altitude.Cleared = &ClearedAltitude{Altitude: arr.ClearedAltitude, IsFloor: true}
		}
		return nav
	}
	return nil
}

func MakeDepartureNav(callsign av.ADSBCallsign, depAirport, arrAirport av.ICAOAirportCode, cruiseAlt int,
	perf av.AircraftPerformance, delays PilotDelays, assignedAlt, clearedAlt int, wp av.WaypointArray,
	randomizeAltitudeRange bool, nmPerLongitude float32, magneticVariation float32, r *rand.Rand,
	lg *log.Logger) *Nav {
	if nav := makeNav(callsign, depAirport, arrAirport, cruiseAlt, perf, delays, wp, randomizeAltitudeRange,
		nmPerLongitude, magneticVariation, r, lg); nav != nil {
		if assignedAlt != 0 {
			nav.setAssignedAltitude(float32(min(assignedAlt, cruiseAlt)))
		} else {
			nav.Altitude.Cleared = &ClearedAltitude{Altitude: float32(min(clearedAlt, cruiseAlt))}
		}
		nav.FlightState.InitialDepartureClimb = true
		nav.FlightState.Progress = PhaseDeparture
		nav.FlightState.Altitude = nav.FlightState.DepartureAirportElevation
		return nav
	}
	return nil
}

func MakeOverflightNav(callsign av.ADSBCallsign, of *av.Overflight, depAirport, arrAirport av.ICAOAirportCode,
	cruiseAlt int, perf av.AircraftPerformance, delays PilotDelays, randomizeAltitudeRange bool,
	nmPerLongitude float32, magneticVariation float32, model *wx.Model, simTime Time, r *rand.Rand,
	lg *log.Logger) *Nav {
	if nav := makeNav(callsign, depAirport, arrAirport, cruiseAlt, perf, delays, of.Waypoints,
		randomizeAltitudeRange, nmPerLongitude, magneticVariation, r, lg); nav != nil {
		if !of.SpeedRestriction.IsZero() {
			sr := of.SpeedRestriction
			nav.Speed.Restriction = &sr
		}
		// An overflight's "flight_type" is how STARS classifies it; its
		// pilot is en route.
		nav.FlightState.Progress = PhaseEnroute
		i := nav.startAirborne(of.InitialAltitudes, of.InitialSpeed, model, simTime)
		if alt := of.AssignedAltitudeAt(i); alt > 0 {
			nav.setAssignedAltitude(alt)
		}
		if !of.AssignedSpeed.IsZero() {
			sr := av.MakeAtAirspeedRestriction(of.AssignedSpeed)
			nav.Speed.Assigned = &sr
		}
		return nav
	}
	return nil
}

// startAirborne puts an aircraft that spawns in flight at the highest of its
// initial altitudes that is at or below both its cruise altitude and its
// ceiling, flying its initial speed, and returns that altitude's index. If
// all of them are higher, it starts at the lowest.
func (nav *Nav) startAirborne(initialAltitudes []int, initialSpeed av.Airspeed, model *wx.Model, simTime Time) int {
	limit := int(min(nav.FinalAltitude, nav.Perf.Ceiling))
	i := slices.Index(initialAltitudes, slices.Min(initialAltitudes))
	for j, alt := range initialAltitudes {
		if alt <= limit && alt > initialAltitudes[i] {
			i = j
		}
	}
	alt := float32(initialAltitudes[i])
	nav.FlightState.Altitude = alt
	wxs := model.Lookup(nav.FlightState.Position, alt, simTime.Time())
	nav.FlightState.IAS = min(initialSpeed.IAS(alt), nav.maxIAS(wxs.Temperature()))
	// This won't be quite right but it's better than leaving GS to be 0 for
	// the first nav update tick, which leads to various Inf and NaN cases.
	nav.FlightState.GS = nav.FlightState.IAS
	return i
}

// makeNav seeds the aircraft's random number generator from r, so that a
// sim's aircraft draw repeatable numbers when its own generator is seeded.
func makeNav(callsign av.ADSBCallsign, depAirport, arrAirport av.ICAOAirportCode, cruiseAlt int,
	perf av.AircraftPerformance, delays PilotDelays, wp av.WaypointArray, randomizeAltitudeRange bool,
	nmPerLongitude float32, magneticVariation float32, r *rand.Rand, lg *log.Logger) *Nav {
	nav := &Nav{
		Instructions: Instructions{
			FixAssignments: make(map[string]FixAssignment),
		},
		Perf:          perf,
		FinalAltitude: float32(cruiseAlt),
		Delays:        delays,
		Rand:          rand.New(r.Uint64()),
	}

	// Clone the provided waypoints so that any local modifications we make don't pollute the
	// waypoints stored for the scenario. Add a small buffer for the destination airport waypoint.
	nav.Waypoints = append(wp.Clone(), av.Waypoint{})

	av.RandomizeRoute(nav.Waypoints, nav.Rand, randomizeAltitudeRange, nav.Perf, nmPerLongitude,
		magneticVariation, arrAirport, lg)

	nav.RouteAltitudeActions = slices.ContainsFunc(nav.Waypoints,
		func(wp av.Waypoint) bool { return wp.HasAltitudeActions() })

	// VFR routes end at their SequenceVFRLanding waypoint; truncate any
	// trailing slots (including the +1 buffer allocated above).
	seqIdx := slices.IndexFunc(nav.Waypoints, func(wp av.Waypoint) bool { return wp.SequenceVFRLanding() })
	if seqIdx != -1 {
		nav.Waypoints = nav.Waypoints[:seqIdx+1]
	}

	nav.FlightState = FlightState{
		MagneticVariation: magneticVariation,
		NmPerLongitude:    nmPerLongitude,
		Position:          nav.Waypoints[0].Location,
	}
	if h, ok := nav.Waypoints[0].HeadingAction(); ok {
		nav.FlightState.Heading = math.MagneticHeading(h.Heading)
	}

	if nav.FlightState.Position.IsZero() {
		lg.Errorf("uninitialized initial waypoint position! %+v", nav.Waypoints[0])
		return nil
	}

	if nav.FlightState.Heading == 0 { // unassigned, so get the heading using the next fix
		nav.FlightState.Heading = math.TrueToMagnetic(
			math.Heading2LL(nav.FlightState.Position, nav.Waypoints[1].Location),
			nav.FlightState.MagneticVariation)
	}

	// Filter out airways...
	nav.Waypoints = util.FilterSliceInPlace(nav.Waypoints,
		func(wp av.Waypoint) bool { return !wp.Location.IsZero() })

	if ap, ok := db.DB.Airports[depAirport]; !ok {
		lg.Errorf("%s: departure airport unknown", depAirport)
		return nil
	} else {
		nav.FlightState.DepartureAirportLocation = ap.Location
		nav.FlightState.DepartureAirportElevation = float32(ap.Elevation)
	}
	if ap, ok := db.DB.Airports[arrAirport]; !ok {
		lg.Errorf("%s: arrival airport unknown", arrAirport)
		return nil
	} else {
		nav.FlightState.ArrivalAirportLocation = ap.Location
		nav.FlightState.ArrivalAirportElevation = float32(ap.Elevation)

		nav.FlightState.ArrivalAirport = av.Waypoint{
			Fix:      string(arrAirport),
			Location: ap.Location,
		}
		// VFR routes with SequenceVFRLanding get dynamic landing
		// waypoints when they reach the sequencing point; don't
		// append the arrival airport after it.
		if seqIdx == -1 {
			nav.Waypoints = append(nav.Waypoints, nav.FlightState.ArrivalAirport)
		}
	}

	return nav
}

func (nav *Nav) Check(lg *log.Logger) {
	check := func(waypoints []av.Waypoint, what string) {
		for _, wp := range waypoints {
			if wp.Location.IsZero() {
				lg.Errorf("zero waypoint location for %s in %s", wp.Fix, what)
			}
		}
	}

	check(nav.Waypoints, "waypoints")
	if nav.Approach.Assigned != nil {
		for i, waypoints := range nav.Approach.Assigned.Waypoints {
			check(waypoints, fmt.Sprintf("approach %d waypoints", i))
		}
	}
}

// Update flies the aircraft for one second in the weather the model gives
// for where it is. bravo is the Class B airspace, if any, whose shelves a
// VFR aircraft slows under, and arrivalMETAR, if non-nil, sets the approach
// speed's wind additive.
func (nav *Nav) Update(callsign string, model *wx.Model, rules av.FlightRules, arrivalMETAR *wx.METAR, simTime Time,
	bravo *db.AirspaceGrid) UpdateResult {
	wxs, underBravo := nav.surroundings(model, rules, simTime, bravo)
	return nav.UpdateWithWeather(callsign, wxs, arrivalMETAR, rules, simTime, underBravo)
}

// surroundings returns the weather at the aircraft and whether it is a VFR
// aircraft under a shelf of the Class B airspace bravo.
func (nav *Nav) surroundings(model *wx.Model, rules av.FlightRules, simTime Time,
	bravo *db.AirspaceGrid) (wx.Sample, bool) {
	wxs := model.Lookup(nav.FlightState.Position, nav.FlightState.Altitude, simTime.Time())
	underBravo := rules == av.FlightRulesVFR &&
		db.UnderBravoShelf(bravo, nav.FlightState.Position, int(nav.FlightState.Altitude))
	return wxs, underBravo
}

// UpdateWithWeather is Update given its surroundings rather than finding
// them: the weather at the aircraft and whether it is under a Class B shelf.
func (nav *Nav) UpdateWithWeather(callsign string, wxs wx.Sample, arrivalMETAR *wx.METAR, rules av.FlightRules, simTime Time,
	underBravo bool) UpdateResult {
	// The recorder gets the Nav as it is before the update; commands the
	// update gives the aircraft, like an altitude to depart a fix at, are
	// its own doing and aren't recorded.
	rec := nav.recording()
	nav.recordDepth++
	defer func() { nav.recordDepth-- }()

	nav.PendingWaypointActionEvents = nil
	nav.activatePendingAltitude(simTime)

	// Log current state every tick
	NavLog(callsign, simTime, NavLogState, "pos=%.4f,%.4f alt=%.0f hdg=%.0f ias=%.0f gs=%.0f bank=%.1f rate=%.0f",
		nav.FlightState.Position[0], nav.FlightState.Position[1],
		nav.FlightState.Altitude, nav.FlightState.Heading,
		nav.FlightState.IAS, nav.FlightState.GS,
		nav.FlightState.BankAngle, nav.FlightState.AltitudeRate)

	if nav.Airwork != nil && !nav.Airwork.fly(nav, wxs) {
		// Done; on to the next waypoint.
		nav.Airwork = nil
		nav.Heading = Heading{}
	}
	if nav.Airwork == nil {
		nav.cancelSpeedOnFinal()
		targetAltitude, altitudeRate, geometricDescent := nav.TargetAltitude()
		deltaKts, slowingTo250 := nav.updateAirspeed(callsign, targetAltitude, geometricDescent, rules, wxs, arrivalMETAR, simTime, underBravo)
		nav.updateAltitude(callsign, targetAltitude, altitudeRate, geometricDescent, deltaKts, slowingTo250, wxs, simTime)
		nav.startAtAltitude(wxs.Temperature(), simTime)
		nav.updateHeading(callsign, wxs, simTime)
	}
	nav.FlightState.advance(nav.TAS(wxs.Temperature()), nav.groundWind(wxs))

	result := UpdateResult{ActionEvents: nav.PendingWaypointActionEvents}
	if nav.Airwork == nil && nav.Heading.Assigned == nil &&
		nav.Heading.Hold == nil && len(nav.Heading.Maneuvers) == 0 {
		result = nav.updateWaypoints(callsign, wxs, simTime)
		result.ActionEvents = append(nav.PendingWaypointActionEvents, result.ActionEvents...)
	}
	nav.updateProgress(result.PassedWaypoint)

	if rec != nil {
		rec.Update(UpdateRecord{Time: simTime, Weather: wxs, METAR: arrivalMETAR, Rules: rules,
			UnderBravo: underBravo, Prespawn: nav.Prespawn, Result: result, State: nav.FlightState})
	}
	return result
}

// Phase returns the aircraft's phase of flight: its Progress, or arrival
// while it has been told to expect an approach. The approach is one of the
// Instructions, so rolling back "expect the ILS" also rolls back the phase.
func (nav *Nav) Phase() FlightPhase {
	if nav.Approach.Assigned != nil {
		return PhaseArrival
	}
	return nav.FlightState.Progress
}

// updateProgress advances the flight's Progress after it has flown for a
// tick: a departure that reaches its cruise altitude is en route, and one
// that passes a fix of a STAR or an approach, or the fix where a VFR
// aircraft is sequenced to land, is arriving.
func (nav *Nav) updateProgress(passed *av.Waypoint) {
	fs := &nav.FlightState
	if passed != nil && (passed.OnSTAR() || passed.OnApproach() || passed.SequenceVFRLanding()) {
		fs.advanceProgress(PhaseArrival)
	} else if nav.FinalAltitude > 0 && fs.Altitude >= nav.FinalAltitude-100 {
		fs.advanceProgress(PhaseEnroute)
	}
}

func (nav *Nav) IsAirborne() bool {
	// Slow flight and stalls during airwork go well below V2.
	if nav.Airwork != nil {
		return true
	}
	return nav.FlightState.airborne(nav.Perf)
}

// groundWind returns the wind the aircraft drifts with: none until it is
// airborne, since it neither crabs nor drifts on the ground.
func (nav *Nav) groundWind(wxs wx.Sample) [2]float32 {
	if nav.IsAirborne() {
		return wxs.WindVec()
	}
	return [2]float32{}
}
