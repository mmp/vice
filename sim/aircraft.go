// sim/aircraft.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"cmp"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// CallsignAddressingForm indicates how a controller addressed an aircraft's callsign.
type CallsignAddressingForm int

const (
	// AddressingFormFull is the full callsign form (e.g., "november 1 2 3 alpha bravo")
	AddressingFormFull CallsignAddressingForm = iota
	// AddressingFormTypeTrailing3 is the aircraft type + trailing 3 form (e.g., "skyhawk 3 alpha bravo")
	AddressingFormTypeTrailing3
)

const trafficSightingMaxAge = 60 * time.Second

type SeenAircraft struct {
	Callsign                    av.ADSBCallsign
	SightedTime                 Time
	OfferedToMaintainSeparation bool
	MaintainingVisualSeparation bool
	FollowingOnVisualApproach   bool
}

type Aircraft struct {
	// This is ADS-B callsign of the aircraft. Just because different the
	// callsign in the flight plan can be different across multiple STARS
	// facilities, so two different facilities can show different
	// callsigns; however, the ADS-B callsign is transmitted from the
	// aircraft and would be the same to all facilities.
	ADSBCallsign av.ADSBCallsign

	Squawk av.Squawk
	Mode   av.TransponderMode

	IdentStartTime, IdentEndTime Time

	// What the pilot is flying and where to. Every aircraft has these,
	// whether or not it has a FlightPlan; the FlightPlan is ATC's record
	// of them, which controllers amend without changing the aircraft.
	FlightRules      av.FlightRules
	AircraftType     string
	DepartureAirport av.ICAOAirportCode
	ArrivalAirport   av.ICAOAirportCode
	CruiseAltitude   int

	TypeOfFlight av.TypeOfFlight
	// For departures, after we first see them in the departure acquisition
	// volume, we set a time a bit in the future for the flight plan to
	// actually acquire to simulate the delay in that.
	DepartureFPAcquisitionTime Time

	// State related to navigation.
	Nav nav.Nav
	// trace records the flight if the sim records traces; see Sim.SetTraces.
	trace *navtrace.Writer

	// Departure-related state
	SID             string
	Exit            av.ExitID
	DepartureRunway av.RunwayID

	// Arrival-related state
	// ArrivalFlow and ArrivalIndex give the scenario arrival the aircraft
	// flies: State.InboundFlows[ArrivalFlow].Arrivals[ArrivalIndex].
	ArrivalFlow           string
	ArrivalIndex          int
	STAR                  string
	STARRunwayWaypoints   map[string]av.WaypointArray
	GotContactTower       bool
	AskedAboutTowerSwitch bool
	// ConditionalContact is a frequency change the controller told the
	// pilot to make at a fix or an altitude, if any.
	ConditionalContact *ConditionalContact

	FlightPlan *FlightPlan

	// ControllerFrequency is the controller position whose radio frequency
	// this aircraft is tuned to. Only this controller can issue ATC commands
	// to the aircraft. Empty means the aircraft is not on any controller's
	// frequency.
	ControllerFrequency ControlPosition

	HoldForRelease    bool
	Released          bool // only used for hold for release
	ReleaseTime       Time
	WaitingForLaunch  bool // for departures
	MissingFlightPlan bool

	GoAroundDistance *float32

	// Set when tower sends aircraft around for spacing; affects the contact message.
	SentAroundForSpacing bool
	// Set when a spacing check rolled "no go-around"; prevents re-rolling every tick.
	SpacingGoAroundDeclined bool
	// Set when going around on runway heading (vs a specific assigned heading).
	GoAroundOnRunwayHeading bool
	// Set when the aircraft has gone around; prevents the arrival drop
	// filter from dropping its flight plan.
	WentAround bool

	// Departure related state
	DepartureContactAltitude float32 // 0 = waiting for /tc point, -1 = already contacted departure
	ReportDepartureHeading   bool    // true if runway has multiple exit headings
	ReportDepartureSID       bool    // true if runway has multiple SIDs

	FirstSeen Time

	RequestedFlightFollowing bool
	// WaitingForGoAhead is set when a VFR aircraft has made an abbreviated
	// flight following request ("approach, N123AB, VFR request") and is
	// waiting for the controller to say "go ahead".
	WaitingForGoAhead bool

	EmergencyState *EmergencyState

	LastRadioTransmission Time

	// LastInstructionTime and LastInstructionFrequency record when the
	// pilot last got an instruction and on which frequency.
	LastInstructionTime      Time
	LastInstructionFrequency ControlPosition

	// ControlTransmissions records the transmissions the pilot has
	// responded to, oldest first.
	ControlTransmissions []ControlTransmission

	// LastAddressingForm tracks how the controller last addressed this aircraft.
	// Used for readbacks to match the controller's style.
	LastAddressingForm CallsignAddressingForm

	// ATIS letter the aircraft reported during initial contact (e.g., "B").
	// Empty if the pilot did not report having ATIS.
	ReportedATIS string

	// SeenTraffic tracks traffic the pilot has reported in sight, ordered
	// from oldest to newest.
	SeenTraffic []SeenAircraft

	// FieldInSight is set when the pilot has confirmed the airport is in sight
	// (either via AP command response or spontaneous report).
	FieldInSight bool

	// SightedReportingPoint is the reporting point of an expected charted
	// visual approach that the pilot has reported in sight, if any.
	SightedReportingPoint *av.ReportingPoint

	// RequestedVisualApproach is set when the pilot has spontaneously requested
	// the visual approach (field in sight). Prevents repeated requests.
	RequestedVisualApproach bool
	// VolunteersSightings is decided at aircraft creation: whether this pilot spontaneously reports
	// the field in sight when eligible, or, when expecting a charted visual approach, one of its
	// reporting points. VolunteersSightingsExpectingVisual decides it instead while the pilot
	// expects a visual approach of either kind.
	VolunteersSightings                bool
	VolunteersSightingsExpectingVisual bool
	// WillRequestVisualApproach is decided at aircraft creation: whether this pilot's spontaneous
	// report of the field in sight also requests the visual approach.
	WillRequestVisualApproach bool
	// FieldReportDistance is decided at aircraft creation: the pilot spontaneously reports the
	// field in sight only once the estimated track miles to landing are within it.
	FieldReportDistance float32

	// ReportEstablished is set when the controller asked the pilot to report
	// established on the approach they are cleared for; the pilot reports
	// once they are.
	ReportEstablished bool

	TouchAndGosRemaining int // >0 means pattern aircraft; decremented each lap

	// HoldingSince is when a VFR arrival started orbiting to wait for a slot
	// in the pattern; it orders the queue of aircraft waiting to get in.
	// Zero when the aircraft isn't holding.
	HoldingSince Time
}

func (ac *Aircraft) GetRadarTrack(now Time) av.RadarTrack {
	return av.RadarTrack{
		ADSBCallsign:        ac.ADSBCallsign,
		Squawk:              util.Select(ac.Mode != av.TransponderModeStandby, ac.Squawk, av.Squawk(0)),
		Mode:                ac.Mode,
		Ident:               ac.Mode != av.TransponderModeStandby && now.After(ac.IdentStartTime) && now.Before(ac.IdentEndTime),
		TrueAltitude:        ac.Altitude(),
		TransponderAltitude: util.Select(ac.Mode == av.TransponderModeAltitude, ac.Altitude(), 0),
		Location:            ac.Position(),
		Heading:             ac.Heading(),
		Groundspeed:         ac.GS(),
		TypeOfFlight:        ac.TypeOfFlight,
	}
}

func (ac *Aircraft) clearOfferedToMaintainSeparation() {
	for i := range ac.SeenTraffic {
		ac.SeenTraffic[i].OfferedToMaintainSeparation = false
	}
}

// RecordSighting refreshes an existing sighting or appends a new one,
// keeping the slice ordered from oldest to newest.
func (ac *Aircraft) RecordSighting(traffic av.ADSBCallsign, now Time) *SeenAircraft {
	for i := range ac.SeenTraffic {
		if ac.SeenTraffic[i].Callsign != traffic {
			continue
		}

		seen := ac.SeenTraffic[i]
		seen.SightedTime = now
		ac.SeenTraffic = slices.Delete(ac.SeenTraffic, i, i+1)
		ac.SeenTraffic = append(ac.SeenTraffic, seen)
		return &ac.SeenTraffic[len(ac.SeenTraffic)-1]
	}

	ac.SeenTraffic = append(ac.SeenTraffic, SeenAircraft{
		Callsign:    traffic,
		SightedTime: now,
	})
	return &ac.SeenTraffic[len(ac.SeenTraffic)-1]
}

// RecentSighting returns the pilot's most recent sighting, or nil if they aren't
// holding any. refreshSeenTraffic has already dropped the ones that have gone
// stale, so anything still here is live.
func (ac *Aircraft) RecentSighting() *SeenAircraft {
	if n := len(ac.SeenTraffic); n > 0 {
		return &ac.SeenTraffic[n-1]
	}
	return nil
}

// maybeSetGoAround determines if an arrival should attempt a go-around and
// sets the GoAroundDistance if so. Go-arounds only occur for IFR aircraft
// that will be handed off to a human controller (checked via HumanHandoff
// waypoint), subject to the configured GoAroundRate probability.
func (ac *Aircraft) maybeSetGoAround(goAroundRate float32, r *rand.Rand) {
	if ac.FlightRules != av.FlightRulesIFR {
		return // VFRs don't go around since they aren't talking to us
	}
	if r.Float32() >= goAroundRate {
		return // Random chance didn't trigger
	}
	// Only allow go-around if there's human controller involvement
	if !slices.ContainsFunc(ac.Nav.Waypoints, av.Waypoint.HasHumanHandoff) {
		return
	}
	d := r.Float32Range(0.1, 0.7)
	ac.GoAroundDistance = &d
}

// volunteersSightings reports whether the pilot spontaneously reports the
// field, or a reporting point of an expected charted visual approach, in
// sight. A pilot told to expect a visual approach knows that the controller
// needs the report to clear them and is more likely to volunteer it.
func (ac *Aircraft) volunteersSightings() bool {
	if appr := ac.Nav.Approach.Assigned; appr != nil &&
		(appr.Type == av.VisualApproach || appr.Type == av.ChartedVisualApproach) {
		return ac.VolunteersSightingsExpectingVisual
	}
	return ac.VolunteersSightings
}

// canReportFieldInSight reports whether an aircraft is eligible to
// spontaneously report the field in sight. The aircraft must be an arrival
// on frequency, expecting an approach that hasn't been cleared yet, and
// must not have already reported the field. A pilot expecting a charted
// visual approach reports its reporting points instead.
func (ac *Aircraft) canReportFieldInSight() bool {
	if ac.IsDeparture() || ac.FieldInSight || ac.RequestedVisualApproach || ac.ControllerFrequency == "" {
		return false
	}
	if ac.Nav.Approach.AssignedId == "" || ac.Nav.Approach.EffectivelyCleared() {
		return false
	}
	appr := ac.Nav.Approach.Assigned
	return appr != nil && appr.Type != av.ChartedVisualApproach
}

// trackMilesToLanding estimates how far the aircraft has to fly to land on
// its expected approach: to the point fieldReportGateDistance nm of track
// out along the approach, then along it to the threshold. Going by way of
// that point, rather than straight to the runway, counts the turnaround of
// an aircraft that has to fly past the airport to land. With several routes
// to the runway, the aircraft goes by way of the nearest.
func (ac *Aircraft) trackMilesToLanding() float32 {
	gates := ac.Nav.Approach.Assigned.PointsBeforeThreshold(fieldReportGateDistance, ac.NmPerLongitude())
	return slices.Min(util.MapSlice(gates, func(p math.Point2LL) float32 {
		return math.NMDistance2LL(ac.Position(), p)
	})) + fieldReportGateDistance
}

// bearingTo returns the magnetic bearing from the aircraft to p.
func (ac *Aircraft) bearingTo(p math.Point2LL) math.MagneticHeading {
	return math.TrueToMagnetic(math.Heading2LL(ac.Position(), p), ac.MagneticVariation())
}

// oclockBearing returns the magnetic bearing of the controller's "(oclock)
// o'clock" in a position call.
func (ac *Aircraft) oclockBearing(oclock int) math.MagneticHeading {
	return math.NormalizeHeading(ac.Heading() + math.MagneticHeading((oclock%12)*30))
}

// canSeeTraffic reports whether traffic is within the pilot's visibility arc,
// horizontally and vertically.
func (ac *Aircraft) canSeeTraffic(traffic *Aircraft) bool {
	return math.HeadingDifference(ac.Heading(), ac.bearingTo(traffic.Position())) <= visualMaxBearingOff &&
		withinVerticalFieldOfView(traffic.Altitude()-ac.Altitude(),
			math.NMDistance2LL(ac.Position(), traffic.Position()))
}

// refreshSeenTraffic drops sightings the pilot can no longer act on. A sighting is
// live for as long as the traffic is still out the window; once it isn't, a routine
// sighting is good for a little longer, while one the pilot was told to follow or
// keep visual separation from ends the moment sight is lost.
func (ac *Aircraft) refreshSeenTraffic(now Time, aircraft map[av.ADSBCallsign]*Aircraft) {
	ac.SeenTraffic = util.FilterSliceInPlace(ac.SeenTraffic,
		func(seen SeenAircraft) bool {
			traffic, ok := aircraft[seen.Callsign]
			if !ok {
				return false
			}
			if seen.MaintainingVisualSeparation || seen.FollowingOnVisualApproach {
				return ac.canSeeTraffic(traffic)
			}
			return ac.canSeeTraffic(traffic) || now.Sub(seen.SightedTime) <= trafficSightingMaxAge
		})
}

// GetSTTFixes returns the raw fix names relevant for STT context.
// For ERAM (enroute) sessions, up to 5 assigned waypoints within 300nm are included. For
// STARS (terminal) sessions, the fixes depend on the type of flight: for departures, the
// SID's waypoints and the exit fix plus the route fixes within 150nm; for arrivals, all
// remaining route waypoints; for overflights, remaining route waypoints within 120nm.
// For aircraft that have been told to expect an approach but haven't joined it yet, all
// of the approach's waypoints are included as well.
func (ac *Aircraft) GetSTTFixes(isERAM bool) []string {
	var fixes []string
	p := ac.Nav.FlightState.Position

	// Include the arrival and departure airports so STT can match airport
	// names (e.g. "Kennedy 12 o'clock 12 miles" for the AP command), but
	// only the ones the aircraft is near: an airport 100nm behind or ahead
	// is never named, and carrying it only costs a slot in the fix
	// vocabulary.
	for _, id := range []av.ICAOAirportCode{ac.ArrivalAirport, ac.DepartureAirport} {
		if id == "" {
			continue
		}
		if ap, ok := db.DB.LookupICAOAirport(id); !ok || math.NMDistance2LL(p, ap.Location) <= 100 {
			fixes = append(fixes, string(id))
		}
	}

	if isERAM {
		routeFixes := 0
		for _, wp := range ac.Nav.AssignedWaypoints() {
			if math.NMDistance2LL(p, wp.Location) > 300 && len(fixes) > 0 {
				break
			}
			if av.IsNamedFix(wp.Fix) {
				fixes = append(fixes, wp.Fix)
				routeFixes++
				if routeFixes >= 5 {
					break
				}
			}
		}
	} else if ac.IsDeparture() {
		// Include the SID's waypoints and the exit fix, regardless of how
		// far away they are. The exit fix isn't necessarily among the SID's
		// waypoints (e.g., when the SID ends with a vector to it), though it
		// may also appear both there and in the enroute part of the route,
		// so skip fixes we've already taken. Enroute fixes past the exit
		// come along when they're near enough that a controller might send
		// the aircraft direct to one; Nav.directFixWaypoints applies the
		// same cutoff to fixes that aren't in the route at all.
		const maxDepartureFixDistance = 150
		exit := ac.Exit.Base()
		for _, wp := range ac.Nav.AssignedWaypoints() {
			if !av.IsNamedFix(wp.Fix) || slices.Contains(fixes, wp.Fix) {
				continue
			}
			if wp.OnSID() || wp.Fix == exit || math.NMDistance2LL(p, wp.Location) <= maxDepartureFixDistance {
				fixes = append(fixes, wp.Fix)
			}
		}
	} else if ac.IsArrival() {
		// Include all remaining route waypoints, regardless of distance.
		for _, wp := range ac.Nav.AssignedWaypoints() {
			if av.IsNamedFix(wp.Fix) && !slices.Contains(fixes, wp.Fix) {
				fixes = append(fixes, wp.Fix)
			}
		}
	} else {
		// Overflights and the rest: remaining route waypoints within 120nm,
		// though always take the first valid one so at least one fix is
		// included.
		haveRouteFix := false
		for _, wp := range ac.Nav.AssignedWaypoints() {
			if !av.IsNamedFix(wp.Fix) || slices.Contains(fixes, wp.Fix) {
				continue
			}
			if !haveRouteFix || math.NMDistance2LL(p, wp.Location) <= 120 {
				fixes = append(fixes, wp.Fix)
				haveRouteFix = true
			}
		}
	}

	if ac.Nav.Approach.Assigned != nil {
		// If the aircraft has been told to expect an approach but hasn't
		// joined it yet, add all of the approach's waypoints; once it has
		// joined, its remaining route carries the remaining approach
		// waypoints, so those suffice.
		joinedApproach := slices.ContainsFunc(ac.Nav.AssignedWaypoints(),
			func(wp av.Waypoint) bool { return wp.OnApproach() })

		if !joinedApproach {
			for _, wps := range ac.Nav.Approach.Assigned.Waypoints {
				for _, wp := range wps {
					if av.IsNamedFix(wp.Fix) && !slices.Contains(fixes, wp.Fix) {
						fixes = append(fixes, wp.Fix)
					}
				}
			}
		}
	}

	return fixes
}

// expectedReportingPoints returns the reporting points of the charted visual
// approach the aircraft has been told to expect, if any, ordered by
// identifier.
func (ac *Aircraft) expectedReportingPoints() []*av.ReportingPoint {
	if appr := ac.Nav.Approach.Assigned; appr != nil {
		return slices.Collect(util.SortedMapValues(appr.ReportingPoints))
	}
	return nil
}

// reportingPointAhead reports whether rp isn't behind the aircraft.
func (ac *Aircraft) reportingPointAhead(rp *av.ReportingPoint) bool {
	return math.HeadingDifference(ac.Heading(), ac.bearingTo(rp.Location.Point2LL)) <= 90
}

// ReportingPointsAhead returns the reporting points of the charted visual
// approach the aircraft has been told to expect that aren't behind it; the
// controller has no reason to call the others.
func (ac *Aircraft) ReportingPointsAhead() []av.ReportingPoint {
	var ahead []av.ReportingPoint
	for _, rp := range ac.expectedReportingPoints() {
		if ac.reportingPointAhead(rp) {
			ahead = append(ahead, *rp)
		}
	}
	return ahead
}

// calledReportingPoint returns the reporting point of the expected charted
// visual approach that the controller identifies, or otherwise the one
// nearest the called position. With neither an identifier nor a position, it
// chooses the nearest point, preferring those ahead of the aircraft. It
// returns nil if no point matches.
func (ac *Aircraft) calledReportingPoint(id string, oclock, miles int) *av.ReportingPoint {
	points := ac.expectedReportingPoints()
	if id != "" {
		// Typed commands are upper case.
		if i := slices.IndexFunc(points, func(rp *av.ReportingPoint) bool { return strings.EqualFold(rp.Id, id) }); i != -1 {
			return points[i]
		}
		return nil
	}
	if len(points) == 0 {
		return nil
	}

	target := ac.Position()
	if oclock > 0 {
		target = math.Offset2LL(target, math.MagneticToTrue(ac.oclockBearing(oclock), ac.MagneticVariation()),
			float32(miles))

	} else if ahead := util.FilterSlice(points, ac.reportingPointAhead); len(ahead) > 0 {
		points = ahead
	}

	return slices.MinFunc(points, func(a, b *av.ReportingPoint) int {
		return cmp.Compare(math.NMDistance2LL(target, a.Location.Point2LL), math.NMDistance2LL(target, b.Location.Point2LL))
	})
}

// GetRouteFixes returns the ordered list of fix names from the aircraft's
// assigned route; only the ones that are published fix names (IsNamedFix)
// are included, so lat/long waypoints and internal nav markers are
// excluded. Unlike GetSTTFixes, the list is not distance- or
// count-truncated and the dep/arr airports are not auto-prepended.
func (ac *Aircraft) GetRouteFixes() []string {
	var fixes []string
	for _, wp := range ac.Nav.AssignedWaypoints() {
		if av.IsNamedFix(wp.Fix) {
			fixes = append(fixes, wp.Fix)
		}
	}
	return fixes
}

func (ac *Aircraft) TAS(temp av.Temperature) float32 {
	return ac.Nav.TAS(temp)
}

///////////////////////////////////////////////////////////////////////////
// Navigation and simulation

func (ac *Aircraft) Update(model *wx.Model, simTime Time, arrivalMETAR *wx.METAR, bravo *db.AirspaceGrid, lg *log.Logger) nav.UpdateResult {
	if lg != nil {
		lg = lg.With(slog.String("adsb_callsign", string(ac.ADSBCallsign)))
	}

	navUpdate := ac.Nav.Update(string(ac.ADSBCallsign), model, ac.FlightRules, arrivalMETAR, simTime.NavTime(), bravo)
	if navUpdate.PassedWaypoint != nil && lg != nil {
		lg.Debug("passed", slog.Any("waypoint", navUpdate.PassedWaypoint))
	}

	return navUpdate
}

func (ac *Aircraft) PilotMixUp() speech.CommandIntent {
	return speech.MixUpIntent{
		Callsign:    ac.ADSBCallsign,
		IsEmergency: ac.EmergencyState != nil,
	}
}

func (ac *Aircraft) Ident(now Time, delayReduction time.Duration, r *rand.Rand) speech.CommandIntent {
	// delay the start a bit
	ac.IdentStartTime = now.Add(max(r.DurationRange(2*time.Second, 5*time.Second)-delayReduction, 0))
	ac.IdentEndTime = ac.IdentStartTime.Add(10 * time.Second)
	return speech.TransponderIntent{Ident: true}
}

func (ac *Aircraft) AssignAltitude(altitude int, afterSpeed bool, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.AssignAltitude(float32(altitude), afterSpeed, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) AssignAltitudeAtDiscretion(altitude, after int, afterSpeed bool, simTime Time,
	delayReduction time.Duration) speech.CommandIntent {
	var from *float32
	if after != 0 {
		f := float32(after)
		from = &f
	}
	return ac.Nav.AssignAltitudeAtDiscretion(float32(altitude), from, afterSpeed, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) AssignSpeed(sr *av.SpeedRestriction, afterAltitude bool, temp av.Temperature) speech.CommandIntent {
	return ac.Nav.AssignSpeed(sr, afterAltitude, temp)
}

func (ac *Aircraft) AssignSpeedChange(delta int, afterAltitude bool, temp av.Temperature) speech.CommandIntent {
	return ac.Nav.AssignSpeedChange(delta, afterAltitude, temp)
}

func (ac *Aircraft) ResumePublishedSpeed() speech.CommandIntent {
	return ac.Nav.ResumePublishedSpeed()
}

func (ac *Aircraft) AssignSpeedUntil(sr *av.SpeedRestriction, until *speech.SpeedUntil, temp av.Temperature) speech.CommandIntent {
	return ac.Nav.AssignSpeedUntil(sr, until, temp)
}

func (ac *Aircraft) MaintainSlowestPractical() speech.CommandIntent {
	return ac.Nav.MaintainSlowestPractical()
}

func (ac *Aircraft) MaintainMaximumForward() speech.CommandIntent {
	return ac.Nav.MaintainMaximumForward()
}

func (ac *Aircraft) MaintainPresentSpeed() speech.CommandIntent {
	return ac.Nav.MaintainPresentSpeed()
}

func (ac *Aircraft) SaySpeed(model *wx.Model, simTime Time, arrivalMETAR *wx.METAR, bravo *db.AirspaceGrid) speech.CommandIntent {
	return ac.Nav.SaySpeed(model, ac.FlightRules, arrivalMETAR, simTime.NavTime(), bravo)
}

func (ac *Aircraft) SayIndicatedSpeed(model *wx.Model, simTime Time, arrivalMETAR *wx.METAR,
	bravo *db.AirspaceGrid) speech.CommandIntent {
	return ac.Nav.SayIndicatedSpeed(model, ac.FlightRules, arrivalMETAR, simTime.NavTime(), bravo)
}

func (ac *Aircraft) SayMach() speech.CommandIntent {
	return ac.Nav.SayMach()
}

func (ac *Aircraft) SayHeading() speech.CommandIntent {
	return ac.Nav.SayHeading()
}

func (ac *Aircraft) SayAltitude() speech.CommandIntent {
	return ac.Nav.SayAltitude()
}

func (ac *Aircraft) ExpediteDescent() speech.CommandIntent {
	return ac.Nav.ExpediteDescent()
}

func (ac *Aircraft) ExpediteClimb() speech.CommandIntent {
	return ac.Nav.ExpediteClimb()
}

func (ac *Aircraft) ExpediteDescentThrough(alt float32) speech.CommandIntent {
	return ac.Nav.ExpediteDescentThrough(alt)
}

func (ac *Aircraft) ExpediteClimbThrough(alt float32) speech.CommandIntent {
	return ac.Nav.ExpediteClimbThrough(alt)
}

func (ac *Aircraft) GoodRateDescent() speech.CommandIntent {
	return ac.Nav.GoodRateDescent()
}

func (ac *Aircraft) GoodRateClimb() speech.CommandIntent {
	return ac.Nav.GoodRateClimb()
}

func (ac *Aircraft) GoodRateThrough(alt float32) speech.CommandIntent {
	return ac.Nav.GoodRateThrough(alt)
}

func (ac *Aircraft) AssignHeading(heading int, turn av.TurnDirection, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.AssignHeading(math.MagneticHeading(heading), turn, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) TurnDegrees(deg int, turn av.TurnDirection, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.TurnDegrees(deg, turn, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) FlyPresentHeading(simTime Time, delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.FlyPresentHeading(simTime.NavTime(), delayReduction)
}

// FlyRunwayHeading has the aircraft fly the heading of the runway of the
// approach it was cleared for or of the one it departed or went around from.
func (ac *Aircraft) FlyRunwayHeading(simTime Time, delayReduction time.Duration) speech.CommandIntent {
	var departed string
	if ac.IsDeparture() {
		departed = ac.DepartureRunway.Base()
	}
	return ac.Nav.FlyRunwayHeading(ac.DepartureAirport, departed, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) ExpectDirect(fix string) speech.CommandIntent {
	return ac.Nav.ExpectDirect(strings.ToUpper(fix))
}

func (ac *Aircraft) DirectFix(fix string, turn av.TurnDirection, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	fix = strings.ToUpper(fix)
	if ac.isDepartureAirport(fix) {
		return speech.SayAgainIntent{CommandType: speech.SayAgainFix}
	}
	return ac.Nav.DirectFix(fix, turn, simTime.NavTime(), delayReduction)
}

// AssignLateralAtAltitude gives the aircraft a heading, turn, or direct-to
// to start when it leaves alt, if leaving is set, or else when it reaches
// alt.
func (ac *Aircraft) AssignLateralAtAltitude(alt int, leaving bool, li nav.LateralInstruction, simTime Time,
	delayReduction time.Duration) speech.CommandIntent {
	li.Fix = strings.ToUpper(li.Fix)
	if ac.isDepartureAirport(li.Fix) {
		return speech.SayAgainIntent{CommandType: speech.SayAgainFix}
	}
	return ac.Nav.AssignLateralAtAltitude(float32(alt), leaving, li, simTime.NavTime(), delayReduction)
}

// isDepartureAirport reports whether fix is the airport a departure just
// left. A departure is not sent back to it, so the fix was misheard. (One
// that returns there is an arrival by then.)
func (ac *Aircraft) isDepartureAirport(fix string) bool {
	return ac.IsDeparture() && fix == string(ac.DepartureAirport) && ac.DepartureAirport != ac.ArrivalAirport
}

// DirectFixWhenAble handles "fly heading hdg, when able proceed direct
// fix". The pilot turns direct after the delay for a heading, so only the
// readback has the heading.
func (ac *Aircraft) DirectFixWhenAble(hdg int, hdgTurn av.TurnDirection, fix string, turn av.TurnDirection,
	simTime Time, delayReduction time.Duration) speech.CommandIntent {
	fix = strings.ToUpper(fix)
	if ac.isDepartureAirport(fix) {
		return speech.SayAgainIntent{CommandType: speech.SayAgainFix}
	}
	if hdg <= 0 || hdg > 360 {
		return speech.MakeUnableIntent("unable. {hdg} isn't a valid heading", hdg)
	}
	direct := ac.Nav.DirectFixWhenAble(fix, turn, simTime.NavTime(), delayReduction)
	if _, unable := direct.(speech.Refusal); unable {
		return direct
	}
	return speech.WhenAbleDirectIntent{
		Heading: speech.HeadingIntent{
			Heading: math.MagneticHeading(hdg),
			Type:    speech.HeadingAssign,
			Turn:    speech.HeadingTurnFor(hdgTurn),
		},
		Direct: direct,
	}
}

func (ac *Aircraft) InterceptRadial(fix string, radial int, outbound bool, simTime Time,
	delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.InterceptRadial(strings.ToUpper(fix), math.MagneticHeading(radial), outbound,
		simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) JoinAirway(airway string, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.JoinAirway(strings.ToUpper(airway), simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) ResumeSID(simTime Time, delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.ResumeSID(ac.SID, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) ResumeSTAR(simTime Time, delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.ResumeSTAR(ac.STAR, simTime.NavTime(), delayReduction)
}

// ExpectToResume tells the pilot to expect to resume their SID, if sid is
// set, or else their STAR, at fix if it is given.
func (ac *Aircraft) ExpectToResume(sid bool, fix string) speech.CommandIntent {
	return ac.Nav.ExpectToResume(util.Select(sid, ac.SID, ac.STAR), sid, strings.ToUpper(fix))
}

func (ac *Aircraft) AssignHeadingToJoin(heading int, turn av.TurnDirection, simTime Time,
	delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.AssignHeadingToJoin(math.MagneticHeading(heading), turn, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) HoldAtFix(fix string, hold *av.Hold) speech.CommandIntent {
	return ac.Nav.HoldAtFix(string(ac.ADSBCallsign), strings.ToUpper(fix), hold)
}

func (ac *Aircraft) DepartFixHeading(fix string, hdg int) speech.CommandIntent {
	return ac.Nav.DepartFixHeading(strings.ToUpper(fix), math.MagneticHeading(hdg))
}

func (ac *Aircraft) DepartFixDirect(fixa, fixb string) speech.CommandIntent {
	return ac.Nav.DepartFixDirect(strings.ToUpper(fixa), strings.ToUpper(fixb))
}

func (ac *Aircraft) CrossFixAt(fix string, ar *av.AltitudeRestriction, sr *av.SpeedRestriction, temp av.Temperature) speech.CommandIntent {
	return ac.Nav.CrossFixAt(strings.ToUpper(fix), ar, sr, temp)
}

func (ac *Aircraft) CrossDistanceFromFixAt(fix string, dist float32, dir math.CardinalOrdinalDirection,
	ar *av.AltitudeRestriction, sr *av.SpeedRestriction, temp av.Temperature) speech.CommandIntent {
	return ac.Nav.CrossDistanceFromFixAt(strings.ToUpper(fix), dist, dir, ar, sr, temp)
}

func (ac *Aircraft) CrossDMEAt(dist float32, ar *av.AltitudeRestriction, sr *av.SpeedRestriction, temp av.Temperature) speech.CommandIntent {
	return ac.Nav.CrossDMEAt(dist, ar, sr, temp)
}

func (ac *Aircraft) AfterFixSpeed(fix string, sr *av.SpeedRestriction) speech.CommandIntent {
	return ac.Nav.AfterFixSpeed(strings.ToUpper(fix), sr)
}

func (ac *Aircraft) AssignCompoundSpeed(segments []speech.CompoundSpeedSegment, temp av.Temperature) speech.CommandIntent {
	for i := range segments {
		segments[i].UntilFix = strings.ToUpper(segments[i].UntilFix)
	}
	return ac.Nav.AssignCompoundSpeed(segments, temp)
}

func (ac *Aircraft) AfterFixAltitude(fix string, alt float32) speech.CommandIntent {
	return ac.Nav.AfterFixAltitude(strings.ToUpper(fix), alt)
}

// commandsFrom marks the commands the aircraft is given until the returned
// function is called as the controller's, in the aircraft's trace; human says
// whether the controller is a person rather than a virtual one.
func (ac *Aircraft) commandsFrom(controller string, human bool) func() {
	if ac.trace == nil {
		return func() {}
	}
	ac.trace.SetOrigin(controller, human)
	return ac.trace.ClearOrigin
}

func (ac *Aircraft) ExpectApproach(id string, ap *av.Airport) speech.CommandIntent {
	ea, unable := ac.Nav.ResolveApproach(ap, id)
	if unable != nil {
		return unable
	}
	previous := ac.Nav.Approach.Assigned
	intent := ac.Nav.ExpectApproach(id, ea, ac.STARRunwayWaypoints)
	if ac.Nav.Approach.Assigned != previous {
		ac.SightedReportingPoint = nil
	}
	return intent
}

// expectApproachFedByRoute has an aircraft that was told to expect no
// approach expect the instrument approach that a clearance names if its
// route leads onto it, at fix if fix is given. Where an arrival connects
// to an approach, the clearance alone tells the pilot what to fly (7110.65
// 4-8-1a4). A visual approach needs more of the pilot than a route.
func (ac *Aircraft) expectApproachFedByRoute(approach, fix string, ap *av.Airport) {
	if ac.Nav.Approach.Assigned != nil || ap == nil {
		return
	}
	ea, unable := ac.Nav.ResolveApproach(ap, approach)
	if unable != nil || ea.Approach.Type == av.VisualApproach || ea.Approach.Type == av.ChartedVisualApproach {
		return
	}
	if ac.Nav.RouteFeedsApproach(ea.Approach, ac.STARRunwayWaypoints[ea.Approach.Runway], fix) {
		ac.ExpectApproach(approach, ap)
	}
}

func (ac *Aircraft) AtFixCleared(fix, approach string, straightIn bool) speech.CommandIntent {
	return ac.Nav.AtFixCleared(fix, approach, straightIn)
}

func (ac *Aircraft) AtFixIntercept(fix string) speech.CommandIntent {
	return ac.Nav.AtFixIntercept(fix)
}

func (ac *Aircraft) ClearedApproach(id string, simTime Time, delayReduction time.Duration,
	follow *nav.FollowTraffic) speech.CommandIntent {
	return ac.Nav.ClearedApproach(id, follow, simTime.NavTime(), delayReduction, false, "")
}

func (ac *Aircraft) ClearedStraightInApproach(id string, simTime Time, delayReduction time.Duration,
	follow *nav.FollowTraffic) speech.CommandIntent {
	return ac.Nav.ClearedApproach(id, follow, simTime.NavTime(), delayReduction, true, "")
}

// ClearedApproachAtPassedFix issues the approach clearance a /clearapp route
// action calls for at fix. The aircraft has already crossed fix and dropped it
// from its route, so the approach is joined there rather than at a fix ahead.
func (ac *Aircraft) ClearedApproachAtPassedFix(fix string, simTime Time) speech.CommandIntent {
	return ac.Nav.ClearedApproach(ac.Nav.Approach.AssignedId, nil, simTime.NavTime(), 0, false, fix)
}

func (ac *Aircraft) CancelApproachClearance() speech.CommandIntent {
	return ac.Nav.CancelApproachClearance()
}

func (ac *Aircraft) ClimbViaSID(exceptAlt *float32, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.ClimbViaSID(ac.SID, exceptAlt, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) DescendViaSTAR(exceptAlt *float32, transition *nav.RunwayTransition, simTime Time,
	delayReduction time.Duration) speech.CommandIntent {
	return ac.Nav.DescendViaSTAR(ac.STAR, exceptAlt, transition, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) ResumeOwnNavigation() speech.CommandIntent {
	if ac.FlightRules == av.FlightRulesIFR {
		return speech.MakeUnableIntent("unable. We're IFR")
	} else {
		return ac.Nav.ResumeOwnNavigation()
	}
}

func (ac *Aircraft) AltitudeOurDiscretion() speech.CommandIntent {
	if ac.FlightRules == av.FlightRulesIFR {
		return speech.MakeUnableIntent("unable. We're IFR")
	} else {
		return ac.Nav.AltitudeOurDiscretion()
	}
}

// MaintainVFR has a VFR aircraft maintain VFR, at alt feet if it is
// non-zero, or at or below it if atOrBelow.
func (ac *Aircraft) MaintainVFR(alt int, atOrBelow bool, simTime Time, delayReduction time.Duration) speech.CommandIntent {
	if ac.FlightRules == av.FlightRulesIFR {
		return speech.MakeUnableIntent("unable. We're IFR")
	}
	return ac.Nav.MaintainVFR(float32(alt), atOrBelow, simTime.NavTime(), delayReduction)
}

func (ac *Aircraft) ProceedOnCourse() speech.CommandIntent {
	return ac.Nav.ProceedOnCourse()
}

func (ac *Aircraft) ContactTower(lg *log.Logger, freq av.Frequency) (speech.CommandIntent, bool) {
	if ac.GotContactTower {
		// No response; they're not on our frequency any more.
		return nil, false
	} else if unable := ac.towerContactRefusal(); unable != nil {
		return unable, false
	}
	ac.GotContactTower = true
	return speech.ContactTowerIntent{Frequency: freq}, true
}

// towerContactRefusal returns the pilot's refusal to contact tower, or nil
// if they can. A VFR aircraft on flight following can go without an
// approach; an IFR one must be cleared for one.
func (ac *Aircraft) towerContactRefusal() speech.CommandIntent {
	if ac.FlightRules == av.FlightRulesVFR {
		return nil
	} else if ac.Nav.Approach.Assigned == nil {
		return speech.MakeUnableIntent("unable. We haven't been given an approach.")
	} else if !ac.Nav.Approach.Cleared {
		return speech.MakeUnableIntent("unable. We haven't been cleared for the approach.")
	}
	return nil
}

func (ac *Aircraft) InterceptApproach() speech.CommandIntent {
	return ac.Nav.InterceptApproach("")
}

// InterceptApproachAtPassedFix carries out an /intercept route action at fix,
// which the aircraft has already crossed.
func (ac *Aircraft) InterceptApproachAtPassedFix(fix string) speech.CommandIntent {
	return ac.Nav.InterceptApproach(fix)
}

func (ac *Aircraft) InitializeArrival(ap *av.Airport, arr *av.Arrival, cruise CruiseLimits,
	delays nav.PilotDelays, nmPerLongitude float32, magneticVariation float32,
	model *wx.Model, simTime Time, r *rand.Rand, lg *log.Logger) error {
	ac.STAR = arr.STAR
	ac.STARRunwayWaypoints = arr.RunwayWaypoints[ac.ArrivalAirport]

	perf, ok := db.DB.AircraftPerformance[ac.AircraftType]
	if !ok {
		lg.Errorf("%s: unable to get performance model", ac.AircraftType)
		return ErrUnknownAircraftType
	}

	if idx := rand.SampleFiltered(r, arr.CruiseAltitudes, perf.WithinCeiling); idx != -1 {
		ac.CruiseAltitude = arr.CruiseAltitudes[idx]
	} else {
		ac.CruiseAltitude = ac.FiledCruiseAltitude(perf, cruise, magneticVariation, r)
	}
	ac.TypeOfFlight = av.FlightTypeArrival

	randomizeAltitudeRange := ac.FlightRules == av.FlightRulesVFR
	nav := nav.MakeArrivalNav(ac.ADSBCallsign, arr, ac.DepartureAirport, ac.ArrivalAirport, ac.CruiseAltitude,
		perf, delays, randomizeAltitudeRange, nmPerLongitude, magneticVariation, model, simTime.NavTime(), r, lg)
	if nav == nil {
		return fmt.Errorf("error initializing Nav")
	}
	ac.Nav = *nav

	if id := arr.ExpectedApproach(ac.ArrivalAirport); id != "" {
		ac.ExpectApproach(id, ap)
	}

	return nil
}

func (ac *Aircraft) InitializeDeparture(ap *av.Airport, departureAirport av.ICAOAirportCode,
	runway av.RunwayID, dep *av.Departure, exitRoute av.ExitRoute, cruise CruiseLimits, delays nav.PilotDelays, nmPerLongitude float32,
	magneticVariation float32, model *wx.Model, simTime Time, r *rand.Rand, lg *log.Logger) error {
	wp := av.SpliceRoutes(exitRoute.Waypoints, dep.Waypoints)
	wp = util.FilterSliceInPlace(wp, func(wp av.Waypoint) bool { return !wp.Location.IsZero() })

	ac.SID = exitRoute.SID
	ac.DepartureRunway = runway

	perf, ok := db.DB.AircraftPerformance[ac.AircraftType]
	if !ok {
		lg.Errorf("%s: unable to get performance model", ac.AircraftType)
		return ErrUnknownAircraftType
	}

	ac.Exit = dep.Exit

	if idx := rand.SampleFiltered(r, dep.Altitudes, perf.WithinCeiling); idx != -1 {
		ac.CruiseAltitude = dep.Altitudes[idx]
	} else {
		ac.CruiseAltitude = ac.FiledCruiseAltitude(perf, cruise, magneticVariation, r)
	}

	ac.TypeOfFlight = av.FlightTypeDeparture

	randomizeAltitudeRange := ac.FlightRules == av.FlightRulesVFR
	nav := nav.MakeDepartureNav(ac.ADSBCallsign, ac.DepartureAirport, ac.ArrivalAirport, ac.CruiseAltitude,
		perf, delays, exitRoute.AssignedAltitude, exitRoute.ClearedAltitude, wp, randomizeAltitudeRange,
		nmPerLongitude, magneticVariation, r, lg)
	if nav == nil {
		return fmt.Errorf("error initializing Nav")
	}
	ac.Nav = *nav

	ac.Nav.Check(lg)

	return nil
}

func (ac *Aircraft) InitializeVFRDeparture(ap *av.Airport, runway av.RunwayID, wps av.WaypointArray, delays nav.PilotDelays,
	randomizeAltitudeRange bool, nmPerLongitude float32, magneticVariation float32, model *wx.Model,
	simTime Time, r *rand.Rand, lg *log.Logger) error {
	perf, ok := db.DB.AircraftPerformance[ac.AircraftType]
	if !ok {
		lg.Errorf("%s: unable to get performance model", ac.AircraftType)
		return ErrUnknownAircraftType
	}

	ac.TypeOfFlight = av.FlightTypeDeparture
	ac.DepartureRunway = runway

	nav := nav.MakeDepartureNav(ac.ADSBCallsign, ac.DepartureAirport, ac.ArrivalAirport, ac.CruiseAltitude,
		perf, delays, 0 /* assigned alt */, ac.CruiseAltitude /* cleared alt */, wps,
		randomizeAltitudeRange, nmPerLongitude, magneticVariation, r, lg)
	if nav == nil {
		return fmt.Errorf("error initializing Nav")
	}
	ac.Nav = *nav
	ac.Nav.Check(lg)

	return nil
}

func (ac *Aircraft) InitializeOverflight(of *av.Overflight, delays nav.PilotDelays, nmPerLongitude float32,
	magneticVariation float32, model *wx.Model, simTime Time, r *rand.Rand, lg *log.Logger) error {
	perf, ok := db.DB.AircraftPerformance[ac.AircraftType]
	if !ok {
		lg.Errorf("%s: unable to get performance model", ac.AircraftType)
		return ErrUnknownAircraftType
	}

	if idx := rand.SampleFiltered(r, of.CruiseAltitudes, perf.WithinCeiling); idx != -1 {
		ac.CruiseAltitude = of.CruiseAltitudes[idx]
	} else {
		cruise := CruiseLimits{Floor: of.Waypoints.AltitudeFloor()}
		ac.CruiseAltitude = ac.FiledCruiseAltitude(perf, cruise, magneticVariation, r)
	}
	ac.TypeOfFlight = av.FlightTypeOverflight

	randomizeAltitudeRange := ac.FlightRules == av.FlightRulesVFR
	nav := nav.MakeOverflightNav(ac.ADSBCallsign, of, ac.DepartureAirport, ac.ArrivalAirport, ac.CruiseAltitude,
		perf, delays, randomizeAltitudeRange, nmPerLongitude, magneticVariation, model, simTime.NavTime(), r, lg)
	if nav == nil {
		return fmt.Errorf("error initializing Nav")
	}
	ac.Nav = *nav

	return nil
}

func (ac *Aircraft) NavSummary(model *wx.Model, simTime Time, r *rand.Rand, lg *log.Logger) string {
	return "Departure from " + string(ac.DepartureAirport) + " to " + string(ac.ArrivalAirport) + "\n" +
		ac.Nav.Summary(ac.FlightRules, model, simTime.NavTime(), r, lg)
}

func (ac *Aircraft) ContactMessage() *speech.RadioTransmission {
	// For departures, only report heading if the runway has varied exit headings.
	// For arrivals (and others), always report heading if assigned.
	reportHeading := !ac.IsDeparture() || ac.ReportDepartureHeading
	var runway string
	if ac.Nav.Approach.Assigned != nil {
		runway = ac.Nav.Approach.Assigned.Runway
	}
	return ac.Nav.ContactMessage(ac.STAR, runway, reportHeading, ac.IsDeparture())
}

func (ac *Aircraft) DepartOnCourse(simTime Time, lg *log.Logger) {
	ac.Nav.DepartOnCourse(float32(ac.CruiseAltitude), string(ac.Exit), simTime.NavTime())
}

func (ac *Aircraft) Check(lg *log.Logger) {
	ac.Nav.Check(lg)
}

func (ac *Aircraft) Position() math.Point2LL {
	return ac.Nav.FlightState.Position
}

func (ac *Aircraft) Altitude() float32 {
	return ac.Nav.FlightState.Altitude
}

func (ac *Aircraft) Heading() math.MagneticHeading {
	return ac.Nav.FlightState.Heading
}

func (ac *Aircraft) NmPerLongitude() float32 {
	return ac.Nav.FlightState.NmPerLongitude
}

func (ac *Aircraft) MagneticVariation() float32 {
	return ac.Nav.FlightState.MagneticVariation
}

func (ac *Aircraft) IsAirborne() bool {
	return ac.Nav.IsAirborne()
}

func (ac *Aircraft) IAS() float32 {
	return ac.Nav.FlightState.IAS
}

func (ac *Aircraft) GS() float32 {
	return ac.Nav.FlightState.GS
}

func (ac *Aircraft) OnApproach(checkAltitude bool) bool {
	return ac.Nav.OnApproach(checkAltitude)
}

// onShortFinal reports whether the aircraft is within 2nm of the end of its
// assigned approach to the given runway.
func (ac *Aircraft) onShortFinal(runway string) bool {
	if ac.Nav.Approach.Assigned == nil || ac.Nav.Approach.Assigned.Runway != runway {
		return false
	}
	dist, err := ac.Nav.DistanceToEndOfApproach()
	return err == nil && dist < 2
}

func (ac *Aircraft) DepartureAirportElevation() float32 {
	return ac.Nav.FlightState.DepartureAirportElevation
}

func (ac *Aircraft) ArrivalAirportElevation() float32 {
	return ac.Nav.FlightState.ArrivalAirportElevation
}

func (ac *Aircraft) DepartureAirportLocation() math.Point2LL {
	return ac.Nav.FlightState.DepartureAirportLocation
}

func (ac *Aircraft) ArrivalAirportLocation() math.Point2LL {
	return ac.Nav.FlightState.ArrivalAirportLocation
}

func (ac *Aircraft) ATPAVolume() *av.ATPAVolume {
	return ac.Nav.Approach.ATPAVolume
}

func (ac *Aircraft) MVAsApply() bool {
	return !ac.OnApproach(true)
}

func (ac *Aircraft) AircraftPerformance() av.AircraftPerformance {
	return ac.Nav.Perf
}

func (ac *Aircraft) RouteIncludesFix(fix string) bool {
	return slices.ContainsFunc(ac.Nav.Waypoints, func(w av.Waypoint) bool { return w.Fix == fix })
}

func (ac *Aircraft) DistanceToEndOfApproach() (float32, error) {
	return ac.Nav.DistanceToEndOfApproach()
}

func (ac *Aircraft) Waypoints() []av.Waypoint {
	return ac.Nav.Waypoints
}

func (ac *Aircraft) CWT() string {
	perf, ok := db.DB.AircraftPerformance[ac.AircraftType]
	if !ok {
		return "NOWGT"
	}
	cwt := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "NOWGT"}
	if !slices.Contains(cwt, perf.Category.CWT) {
		return "NOWGT"
	}
	return perf.Category.CWT
}

// altitudeRange is the band of altitudes, in feet, a filed cruise altitude is
// drawn from. It is narrowed in turn by everything that has a say in it and
// never goes empty, so that there is always something to sample.
type altitudeRange struct{ low, high int }

// above raises the range's low end to a floor the flight has to clear. A floor
// over the top of the range takes it there and no further: an aircraft that
// can't reach a restriction flies as high as it can, not higher.
func (a altitudeRange) above(floor int) altitudeRange {
	return altitudeRange{max(a.low, min(floor, a.high)), a.high}
}

// narrowedTo intersects the range with b, or leaves it alone if the two don't
// meet. b is evidence of where the flight goes rather than a bound on it, so a
// band it cannot be reconciled with--the scraper caught a filing at 2,400 feet
// on a 570nm jet route--is discarded rather than obeyed.
func (a altitudeRange) narrowedTo(b altitudeRange) altitudeRange {
	if n := (altitudeRange{max(a.low, b.low), min(a.high, b.high)}); n.low <= n.high {
		return n
	}
	return a
}

// biasedTo slides b, keeping its width, until it lies within a, and clips what
// is left to a. A band the flight would otherwise never reach thereby moves to
// the nearest part of the range it can have instead of collapsing onto a's
// endpoint: a route that has to be flown at or above 24,000 by an aircraft
// usually flown at 16,000-24,000 files somewhere in 24,000-32,000.
func (a altitudeRange) biasedTo(b altitudeRange) altitudeRange {
	if d := a.low - b.low; d > 0 {
		b.low, b.high = b.low+d, b.high+d
	}
	if d := b.high - a.high; d > 0 {
		b.low, b.high = b.low-d, b.high-d
	}
	return altitudeRange{math.Clamp(b.low, a.low, a.high), math.Clamp(b.high, a.low, a.high)}
}

// sample picks a thousand from the range on the correct side of the
// hemispheric rule: odd thousands on a magnetic course under 180 degrees, even
// thousands on one at or over it. A range holding none of them--it has
// narrowed onto a single even thousand on an eastbound flight--gives the
// nearest thousand of the right parity above it, or the one below when that is
// over the aircraft's ceiling.
func (a altitudeRange) sample(r *rand.Rand, course math.MagneticHeading, ceiling int) int {
	odd := util.Select(course < 180, 1, 0)
	low, high := (a.low+999)/1000, a.high/1000
	if low%2 != odd {
		low++
	}
	if high%2 != odd {
		high--
	}
	if low > high {
		return 1000 * util.Select(low*1000 <= ceiling, low, high)
	}
	return 1000 * (low + 2*r.Intn((high-low)/2+1))
}

// maxCruiseDistance is longer than any flight, so that the last cruise band
// always matches.
const maxCruiseDistance = 1e6 // nm

// cruiseBand is the altitudes each class of aircraft is really flown at over
// trips no longer than maxDistance.
type cruiseBand struct {
	maxDistance            float32 // nm, inclusive
	jet, turboprop, piston altitudeRange
}

// cruiseBands are the median filed low and median filed high altitude in each
// distance bin of the scraped route database, taken over the routes only one
// class of aircraft was seen flying. The bins past 200nm for the classes that
// rarely fly that far are extrapolated; the aircraft's ceiling covers the ones
// that can't get there at all.
var cruiseBands = []cruiseBand{
	{50, altitudeRange{5000, 7000}, altitudeRange{4000, 5000}, altitudeRange{4000, 5000}},
	{100, altitudeRange{9000, 13000}, altitudeRange{6000, 8000}, altitudeRange{5000, 7000}},
	{200, altitudeRange{16000, 24000}, altitudeRange{12000, 14000}, altitudeRange{6000, 9000}},
	{300, altitudeRange{25000, 31000}, altitudeRange{19000, 22000}, altitudeRange{8000, 11000}},
	{500, altitudeRange{31000, 37000}, altitudeRange{20000, 25000}, altitudeRange{8000, 11000}},
	{maxCruiseDistance, altitudeRange{34000, 38000}, altitudeRange{20000, 25000}, altitudeRange{8000, 11000}},
}

// plausibleCruiseBand returns the altitudes trips like this one are really
// flown at: how far it is going and what the aircraft is.
func plausibleCruiseBand(depAirport, arrAirport av.ICAOAirportCode, perf av.AircraftPerformance) altitudeRange {
	// Without both airports there is no distance to go on, so take the flight
	// to be a long one.
	d := float32(maxCruiseDistance)
	if dep, ok := db.DB.Airports[depAirport]; ok {
		if arr, ok := db.DB.Airports[arrAirport]; ok {
			d = math.NMDistance2LL(dep.Location, arr.Location)
		}
	}

	band := cruiseBands[slices.IndexFunc(cruiseBands,
		func(b cruiseBand) bool { return d <= b.maxDistance })]

	switch perf.Engine.AircraftType {
	case "J":
		return band.jet
	case "T":
		return band.turboprop
	default:
		return band.piston
	}
}

// terrainFloor is the lowest altitude a flight between the two airports can
// cruise at: 2,000 feet above the higher of the two fields. Only 20 of the
// 4,957 jet routes in the scraped database were ever filed below it.
func terrainFloor(depAirport, arrAirport av.ICAOAirportCode) int {
	elevation := 0
	if ap, ok := db.DB.Airports[depAirport]; ok {
		elevation = max(elevation, ap.Elevation)
	}
	if ap, ok := db.DB.Airports[arrAirport]; ok {
		elevation = max(elevation, ap.Elevation)
	}
	return elevation + 2000
}

// cruiseCourse is the magnetic course the flight makes good, which decides
// which side of the hemispheric rule its altitude falls on.
func cruiseCourse(depAirport, arrAirport av.ICAOAirportCode, magneticVariation float32) math.MagneticHeading {
	dep, dok := db.DB.Airports[depAirport]
	arr, aok := db.DB.Airports[arrAirport]
	if !dok || !aok {
		return 0
	}
	return math.TrueToMagnetic(math.Heading2LL(dep.Location, arr.Location),
		magneticVariation)
}

// CruiseLimits is what a flight's particular route says about the altitude it
// files, over and above what the trip and the aircraft allow. The zero value
// says nothing.
type CruiseLimits struct {
	// Floor is the highest crossing restriction the route's procedures publish.
	Floor int
	// Low and High are the altitudes the route has really been filed at.
	Low, High int
}

// FiledCruiseAltitude returns the altitude the aircraft files. It narrows the
// range the flight may cruise in by each thing that has a say: what it can
// physically do, then what its route requires and is really flown at, and
// last--as a bias rather than a bound, since a route observed at 30,000
// shouldn't be dragged down because trips that long usually are--what trips
// like it are flown at.
func (ac *Aircraft) FiledCruiseAltitude(perf av.AircraftPerformance, limits CruiseLimits,
	magneticVariation float32, r *rand.Rand) int {
	ceiling := int(perf.Ceiling)
	if ac.FlightRules == av.FlightRulesVFR {
		// VFRs stay out of class A airspace, and they cruise 500' above
		// the thousand picked below.
		ceiling = min(ceiling, maxVFRAltitude) - 500
	}
	// What the aircraft can do bounds everything that follows: nothing below
	// narrows the range without also staying inside it.
	a := altitudeRange{min(terrainFloor(ac.DepartureAirport, ac.ArrivalAirport), ceiling), ceiling}
	if limits.Floor > 0 {
		a = a.above(limits.Floor) // the route's own crossing restrictions
	}
	if limits.Low > 0 {
		a = a.narrowedTo(altitudeRange{limits.Low, limits.High}) // where it is really flown
	}
	a = a.biasedTo(plausibleCruiseBand(ac.DepartureAirport, ac.ArrivalAirport, perf)) // what trips like it are flown at

	alt := a.sample(r, cruiseCourse(ac.DepartureAirport, ac.ArrivalAirport, magneticVariation),
		ceiling)
	if ac.FlightRules == av.FlightRulesVFR {
		alt += 500
	}
	return alt
}

func (ac *Aircraft) IsDeparture() bool {
	return ac.TypeOfFlight == av.FlightTypeDeparture
}

func (ac *Aircraft) IsArrival() bool {
	return ac.TypeOfFlight == av.FlightTypeArrival
}

func (ac *Aircraft) IsOverflight() bool {
	return ac.TypeOfFlight == av.FlightTypeOverflight
}

func (ac *Aircraft) WillDoAirwork() bool {
	return ac.Nav.Airwork != nil ||
		slices.ContainsFunc(ac.Nav.Waypoints, func(wp av.Waypoint) bool { return wp.AirworkRadius() > 0 })
}

func (ac *Aircraft) IsUnassociated() bool {
	return ac.FlightPlan == nil
}

func (ac *Aircraft) IsAssociated() bool {
	return ac.FlightPlan != nil
}

func (ac *Aircraft) AssociateFlightPlan(fp *FlightPlan) {
	fp.Location = math.Point2LL{} // clear location in case it was an unsupported DB
	ac.FlightPlan = fp
}

func (ac *Aircraft) DisassociateFlightPlan() *FlightPlan {
	fp := ac.FlightPlan
	ac.FlightPlan = nil
	return fp
}

func (ac *Aircraft) DivertToAirport(ap av.ICAOAirportCode) {
	ac.ArrivalAirport = ap
	ac.TypeOfFlight = av.FlightTypeArrival

	ac.Nav.DivertToAirport(ap)
}

///////////////////////////////////////////////////////////////////////////
// VoiceAssigner

// AirlineVoices maps airline ICAO codes (or comma-separated codes) to voice names.
// "default" is used for callsigns that don't match any specific airline.
// Edit this map to customize which voices are used for each airline.
var AirlineVoices = map[string][]string{
	"default": {
		"af_alloy", "af_aoede", "af_bella", "af_heart", "af_nova", "af_kore",
		"af_river", "af_sarah", "af_sky", "am_adam", "am_echo", "am_eric", "am_fenrir", "am_liam",
		"am_michael", "am_onyx", "am_puck",
	},
	"BAW,VIR,DLH,KQA": {
		"bf_alice", "bf_emma", "bf_isabella", "bf_lily",
		"bm_daniel", "bm_fable", "bm_george", "bm_lewis",
	},
	"AMX,IBE": {
		"ef_dora", "em_alex",
	},
	"AFR": {
		"ff_siwis",
	},
	"ITY,LOT": {
		"if_sara", "im_nicola",
	},
	"TAP,TAM,ELY": {
		"pf_dora", "pm_alex", "pm_santa",
	},
	"AIC": {
		"hf_alpha", "hf_beta", "hm_omega", "hm_psi",
	},
	"JAL,ANA,KAL": {
		"jf_alpha", "jf_gongitsune", "jf_nezumi", "jf_tebukuro", "jm_kumo",
	},
	"CAL,CCA,CES,CSN,CXA,SIA": {
		"zf_xiaobei", "zf_xiaoni", "zf_xiaoxiao", "zm_yunjian", "zm_yunxi", "zm_yunxia", "zm_yunyang",
	},
}

// VoiceAssigner manages the pool of available TTS voice names and assigns them
// to aircraft callsigns. Each aircraft gets a consistent voice throughout
// the session.
type VoiceAssigner struct {
	// Same keys as AirlineVoices, shuffled and consumed FIFO.
	VoicePools map[string][]string
	// Callsign -> voice name mapping
	AircraftVoices map[av.ADSBCallsign]string
}

// NewVoiceAssigner creates a new VoiceAssigner with airline-based voice pools.
// Each pool is a shuffled copy of AirlineVoices' list: every sim on a server
// makes one, so shuffling the shared lists in place would race.
func NewVoiceAssigner(r *rand.Rand) *VoiceAssigner {
	va := &VoiceAssigner{
		VoicePools:     make(map[string][]string, len(AirlineVoices)),
		AircraftVoices: make(map[av.ADSBCallsign]string),
	}

	for callsigns, voices := range util.SortedMap(AirlineVoices) {
		voices = slices.Clone(voices)
		rand.ShuffleSlice(voices, r)
		va.VoicePools[callsigns] = voices
	}

	return va
}

// GetVoice returns the voice name assigned to an aircraft, assigning one if needed.
func (va *VoiceAssigner) GetVoice(callsign av.ADSBCallsign, r *rand.Rand) string {
	// Check if already assigned
	if voiceName, ok := va.AircraftVoices[callsign]; ok {
		return voiceName
	}

	getVoice := func(callsigns string) string {
		voices := va.VoicePools[callsigns]
		if len(voices) == 0 {
			voices = slices.Clone(AirlineVoices[callsigns])
			rand.ShuffleSlice(voices, r)
		}

		voice := voices[0]
		va.VoicePools[callsigns] = voices[1:]
		va.AircraftVoices[callsign] = voice
		return voice
	}

	if len(callsign) > 3 {
		icao := string(callsign[:3])
		for callsigns := range va.VoicePools {
			if util.SeqContains(strings.SplitSeq(callsigns, ","), icao) {
				return getVoice(callsigns)
			}
		}
	}

	return getVoice("default")
}

// GetReadbackVoice returns the voice to use for the aircraft's radio
// transmissions, assigning one if it doesn't have a voice yet.
func (s *Sim) GetReadbackVoice(callsign av.ADSBCallsign) string {
	return s.VoiceAssigner.GetVoice(callsign, s.textRand)
}

type AircraftDisplayState struct {
	Spew                 string // for debugging
	FlightState          string // for display when paused
	ControlTransmissions []ControlTransmission
}

// ControlTransmission holds the commands from a transmission to an aircraft
// that the pilot responded to. Transcript is what the speech recognizer
// heard when the transmission was spoken. RolledBack is set when a later
// correction undid the transmission's instructions.
type ControlTransmission struct {
	Commands   string
	Transcript string
	RolledBack bool
}
