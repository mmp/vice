// sim/flightplan.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

///////////////////////////////////////////////////////////////////////////
// InterimAltType

// InterimAltType identifies the flavor of an interim altitude assignment.
type InterimAltType int

const (
	InterimNormal InterimAltType = iota
	InterimProcedure
	InterimLocal
)

// String returns the letter shown for the interim altitude type in the datablock.
func (t InterimAltType) String() string {
	switch t {
	case InterimNormal:
		return "T"
	case InterimProcedure:
		return "P"
	case InterimLocal:
		return "L"
	}
	return ""
}

// ParseInterimAltType maps a P/L interim altitude prefix character to its type;
// ok is false for any other character.
func ParseInterimAltType(ch byte) (t InterimAltType, ok bool) {
	switch ch {
	case 'P':
		return InterimProcedure, true
	case 'L':
		return InterimLocal, true
	}
	return InterimNormal, false
}

///////////////////////////////////////////////////////////////////////////
// AltitudeQualifier

// AltitudeQualifier marks a flight plan altitude as a VFR or VFR-on-top
// altitude rather than a plain one.
type AltitudeQualifier int

const (
	PlainAltitude AltitudeQualifier = iota
	VFRAltitude                     // VFR, at the altitude if one is given
	OTPAltitude                     // VFR-on-top, at the altitude if one is given
)

// String returns the qualifier as ERAM writes it before an altitude.
func (q AltitudeQualifier) String() string {
	switch q {
	case VFRAltitude:
		return "VFR"
	case OTPAltitude:
		return "OTP"
	}
	return ""
}

///////////////////////////////////////////////////////////////////////////
// FlightPlan

// FlightPlan is the NAS automation's record of a flight: what was filed and
// what controllers have entered and amended since. IFR aircraft and VFRs
// receiving flight following have one; other aircraft don't. Amending the
// record doesn't change the aircraft itself (see Aircraft), so the two can
// differ.
type FlightPlan struct {
	ACID     ACID
	CID      string
	EntryFix string
	ExitFix  string
	// DerivedEntryFix/DerivedExitFix are set when fix-pair reassignment
	// substitutes a derived fix for that end of the pair; empty means no
	// substitution. The flight plan keeps its actual fixes: the derived pair
	// is used for owning-TCP assignment, automatic scratchpad assignment, and
	// handoff-filter qualification, and the FDB prefers the derived fix's
	// abbreviation, but the displayed entry/exit fixes remain the actual ones.
	DerivedEntryFix       string
	DerivedExitFix        string
	DepartureAirport      av.ICAOAirportCode
	ArrivalAirport        av.ICAOAirportCode
	ExitFixIsIntermediate bool
	Rules                 av.FlightRules
	CoordinationTime      Time
	PlanType              FlightPlanType

	AssignedSquawk av.Squawk

	TrackingController  ControlPosition // Who has the radar track
	HandoffController   ControlPosition // Handoff offered but not yet accepted
	LastLocalController ControlPosition // (May be the current controller.)
	OwningTCW           TCW             // TCW that owns this track

	AircraftCount   int
	AircraftType    string
	EquipmentSuffix string
	CruiseSpeed     int // filed true airspeed, knots

	TypeOfFlight av.TypeOfFlight

	AssignedAltitude  int
	PerceivedAssigned int // what the previous controller would put into the hard alt, even though the aircraft is descending via a STAR.
	InterimAlt        int
	InterimType       InterimAltType // InterimNormal or InterimProcedure
	// LocalInterimAlt is an ERAM local interim altitude. It coexists with
	// an interim or procedure altitude and is displayed in place of it.
	LocalInterimAlt int
	AltitudeBlock   [2]int // floor and ceiling in feet; zero when none is assigned
	// AssignedAltitudeQualifier makes the assigned altitude a VFR or
	// VFR-on-top altitude. AssignedAltitude is zero for VFR and VFR-on-top
	// without an altitude.
	AssignedAltitudeQualifier AltitudeQualifier
	ControllerReportedAlt     int

	RequestedAltitude     int
	PilotReportedAltitude int

	Scratchpad          string
	SecondaryScratchpad string

	PriorScratchpad          string
	PriorSecondaryScratchpad string

	RNAV bool

	Location math.Point2LL
	Route    string

	PointOuts                   []PointOut
	PointOutHistory             []ControlPosition
	InhibitModeCAltitudeDisplay bool
	SPCOverride                 string
	DisableMSAW                 bool
	DisableCA                   bool
	MCISuppressedCode           av.Squawk
	GlobalLeaderLineDirection   *math.CardinalOrdinalDirection
	QuickFlightPlan             bool
	HoldState                   bool
	Suspended                   bool
	CoastSuspendTime            Time        // when the flight entered the Coast/Suspend list
	Coast                       *TrackCoast // set once the tracker loses the flight's target

	// FDAMLeaderLineDirections holds the leader directions that FDAM regions
	// set at specific TCPs ("New TCP Specific Leader Direction", DMS Table
	// 4-109), keyed by TCP.
	FDAMLeaderLineDirections map[ControlPosition]math.CardinalOrdinalDirection

	// FIXME: the following are all used internally by NAS code. It's
	// convenient to have them here but this stuff should just be managed
	// internally there.
	ListIndex int

	// First controller in the local facility to get the track: used both
	// for /ho and for departures
	InboundHandoffController ControlPosition

	CoordinationFix     string
	ContainedFacilities []string
	RedirectedHandoff   RedirectedHandoff

	// LocalArrival is set when a departure plan became an arrival plan as
	// the flight was acquired, because its exit fix is a local arrival
	// airport (STARS Appendix A.1).
	LocalArrival bool

	// AutoHandoffInhibited marks the track ineligible for automatic handoff
	// processing (AHOP); it drives the delta indicator in the data block.
	AutoHandoffInhibited bool
	// AutoHandoffInhibitLocked is set when AHOP was disabled by a handoff
	// filter row with the "D" action, which a controller can't reverse
	// (STARS 5.1.7, p. 5-15).
	AutoHandoffInhibitLocked bool
	// HandoffWasAutomatic is set while a handoff initiated by auto-handoff
	// filter processing is pending and cleared when it is accepted; recalling
	// such a handoff makes the track ineligible for further automatic
	// handoffs (STARS 5.1.17, p. 5-33).
	HandoffWasAutomatic bool

	InhibitACTypeDisplay      bool
	ForceACTypeDisplayEndTime Time
	CWTCategory               string

	// After fps are dropped, we hold on to them for a bit before they're
	// actually deleted.
	DeleteTime Time

	// Used so that such FPs can associate regardless of acquisition filters.
	ManuallyCreated bool

	// FDAM region membership state, keyed by region ID.
	FDAMState map[string]*FDAMTrackState

	// Auto-handoff filter membership state, keyed by region ID. The value is
	// whether the track currently satisfies the region (inside + conditions).
	HandoffFilterState map[string]bool

	// Flight strip fields
	StripCID         int             // numeric 000-999, allocated server-side
	StripAnnotations [9]string       // 3x3 annotation grid
	StripOwner       ControlPosition // which TCP position has this strip (empty = no strip)
}

// HasAltitudeBlock reports whether the flight is assigned a block altitude,
// AltitudeBlock, in place of a hard altitude.
func (fp *FlightPlan) HasAltitudeBlock() bool {
	return fp.AltitudeBlock != [2]int{}
}

func (fp *FlightPlan) AddPointOutHistory(tcp TCP) {
	if len(fp.PointOutHistory) >= 20 {
		fp.PointOutHistory = fp.PointOutHistory[:19]
	}
	fp.PointOutHistory = append([]TCP{tcp}, fp.PointOutHistory...)
}

// DisplayedInterimAltitude returns the interim altitude that the ERAM data
// block shows and its type: the local interim altitude if there is one and
// otherwise the interim or procedure altitude, following the precedence of
// the ERAM glossary's cleared altitude. The altitude is 0 if there is none.
func (fp *FlightPlan) DisplayedInterimAltitude() (int, InterimAltType) {
	if fp.LocalInterimAlt > 0 {
		return fp.LocalInterimAlt, InterimLocal
	}
	return fp.InterimAlt, fp.InterimType
}

// DataBlockAltitude returns the altitude shown in the ERAM data block — the
// "hard altitude or interim altitude" referenced in ERAM conflict alert and
// other altitude-cap logic. Priority: DisplayedInterimAltitude >
// AssignedAltitude > PerceivedAssigned. Returns 0 if none are set or if the
// flight is assigned a block, VFR, or VFR-on-top altitude, which the data
// block shows no single altitude for.
func (fp *FlightPlan) DataBlockAltitude() int {
	if alt, _ := fp.DisplayedInterimAltitude(); alt > 0 {
		return alt
	}
	if fp.HasAltitudeBlock() || fp.AssignedAltitudeQualifier == VFRAltitude ||
		fp.AssignedAltitudeQualifier == OTPAltitude {
		return 0
	}
	if fp.AssignedAltitude != 0 {
		return fp.AssignedAltitude
	}
	return fp.PerceivedAssigned
}

// clearInterimAltitudes removes the interim, procedure, and local interim
// altitudes.
func (fp *FlightPlan) clearInterimAltitudes() {
	fp.InterimAlt, fp.InterimType, fp.LocalInterimAlt = 0, InterimNormal, 0
}

// assignAltitude assigns the hard altitude alt in place of whatever kind of
// altitude the flight was assigned.
func (fp *FlightPlan) assignAltitude(alt int) {
	fp.AssignedAltitude = alt
	fp.AltitudeBlock = [2]int{}
	fp.AssignedAltitudeQualifier = PlainAltitude
}

// applyAutoScratchpad fills a spawning flight's scratchpad(s) from the first
// matching adapted row, skipping any scratchpad already set (an explicitly
// entered scratchpad is never overridden). A no-op without adapted rows. Fix
// criteria consider the derived fix pair first and then the actual one, so it
// must run after fix-pair reassignment.
func (fp *FlightPlan) applyAutoScratchpad(rows []AutoScratchpadRow, plan string) {
	if len(rows) == 0 || (fp.Scratchpad != "" && fp.SecondaryScratchpad != "") {
		return
	}
	for i := range rows {
		r := &rows[i]
		if !r.matches(plan, fp) {
			continue
		}
		if fp.Scratchpad == "" && r.Scratchpad1 != "" {
			fp.Scratchpad = asaScratchpadText(r.Scratchpad1)
		}
		if fp.SecondaryScratchpad == "" && r.Scratchpad2 != "" {
			fp.SecondaryScratchpad = asaScratchpadText(r.Scratchpad2)
		}
		return
	}
}

// QSFreeTextIndicator introduces the free text of an ERAM QS entry in the
// scratchpad that holds it; it is what tells the free text apart from an
// assigned heading.
const QSFreeTextIndicator = "`"

// applyERAMEntries fills in the data block fields for the entries a scenario
// gives an aircraft, as if the controller who had it before the simulation
// started had made them. The entries only change what is displayed, so the
// aircraft flies no differently for them.
func (fp *FlightPlan) applyERAMEntries(ee *av.ERAMEntries) {
	if ee == nil {
		return
	}

	if ee.AssignedAltitude != 0 {
		fp.AssignedAltitude = ee.AssignedAltitude
	}
	if ee.InterimAltitude != 0 {
		// ParseInterimAltType reports the default type, InterimNormal, for "T".
		if t, _ := ParseInterimAltType(ee.InterimTypeIndicator()); t == InterimLocal {
			fp.LocalInterimAlt = ee.InterimAltitude
		} else {
			fp.InterimAlt, fp.InterimType = ee.InterimAltitude, t
		}
	}

	if ee.Heading != 0 {
		fp.Scratchpad = fmt.Sprintf("%03d", ee.Heading)
	} else if ee.FreeText != "" {
		fp.Scratchpad = QSFreeTextIndicator + ee.FreeText
	}
	if ee.Speed.IsMach {
		fp.SecondaryScratchpad = ee.Speed.String()
	} else if !ee.Speed.IsZero() {
		fp.SecondaryScratchpad = fmt.Sprintf("S%03d", int(ee.Speed.Value))
	}
}

type FlightPlanType int

// Flight plan types (STARS)
const (
	UnknownFlightPlanType FlightPlanType = iota

	// Flight plan received from a NAS ARTCC.  This is a flight plan that
	// has been sent over by an overlying ERAM facility.
	RemoteEnroute

	// Flight plan received from an adjacent terminal facility This is a
	// flight plan that has been sent over by another STARS facility.
	RemoteNonEnroute

	// VFR interfacility flight plan entered locally for which the NAS
	// ARTCC has not returned a flight plan This is a flight plan that is
	// made by a STARS facility that gets a NAS code.
	LocalEnroute

	// Flight plan entered by TCW or flight plan from an adjacent terminal
	// that has been handed off to this STARS facility This is a flight
	// plan that is made at a STARS facility and gets a local code.
	LocalNonEnroute
)

type ACID string

func (fp *FlightPlan) Update(spec FlightPlanSpecifier, sim *Sim) (err error) {
	if spec.ACID.IsSet {
		fp.ACID = spec.ACID.Get()
	}
	if spec.PlanType.IsSet { // do before exit fix
		fp.PlanType = spec.PlanType.Get()
	}
	if spec.EntryFix.IsSet {
		if fp.EntryFix != spec.EntryFix.Get() {
			// The derived fix was substituted for the old entry fix; it no
			// longer applies once the actual fix changes.
			fp.DerivedEntryFix = ""
		}
		fp.EntryFix = spec.EntryFix.Get()
	}
	if spec.ExitFix.IsSet {
		if fp.ExitFix != spec.ExitFix.Get() {
			fp.DerivedExitFix = ""
		}
		fp.ExitFix = spec.ExitFix.Get()
		fp.ExitFixIsIntermediate = spec.ExitFixIsIntermediate.GetOr(false)

		// Exit fix is shown in scratchpad for NAS flight plans.
		if fp.PlanType == LocalEnroute && spec.ExitFix.IsSet {
			fp.Scratchpad = spec.ExitFix.Get()
		}
	}
	if spec.Rules.IsSet {
		if spec.Rules.Get() == fp.Rules {
			// same as current, so clears flight rules, which in turn implies IFR
			fp.Rules = av.FlightRulesIFR
		} else {
			fp.Rules = spec.Rules.Get()
		}
		if !spec.DisableMSAW.IsSet {
			// If MSAW disable isn't set explicitly, it's set based on the updated flight rules.
			fp.DisableMSAW = fp.Rules != av.FlightRulesIFR
		}
	}
	if spec.CoordinationTime.IsSet {
		fp.CoordinationTime = spec.CoordinationTime.Get()
	}
	if spec.ImplicitSquawkAssignment.IsSet {
		fp.AssignedSquawk = spec.ImplicitSquawkAssignment.Get()
	} else if spec.SquawkAssignment.IsSet {
		var rules av.FlightRules
		fp.AssignedSquawk, rules, err = assignCode(spec.SquawkAssignment, fp.PlanType, fp.Rules, sim.LocalCodePool,
			sim.ERAMComputer.SquawkCodePool, sim.Rand)
		if !spec.Rules.IsSet {
			// Only take the rules from the pool if no rules were given in spec.
			fp.Rules = rules
			// Disable MSAW for VFRs
			if rules != av.FlightRulesIFR && !spec.DisableMSAW.IsSet {
				fp.DisableMSAW = true
			}
		}
	}
	if spec.InterimAlt.IsSet {
		fp.InterimAlt = spec.InterimAlt.Get()
	}
	if spec.InterimType.IsSet {
		fp.InterimType = spec.InterimType.Get()
	}
	if spec.LocalInterimAlt.IsSet {
		fp.LocalInterimAlt = spec.LocalInterimAlt.Get()
	}

	if spec.AircraftType.IsSet {
		fp.AircraftType = spec.AircraftType.Get()
		fp.AircraftCount = spec.AircraftCount.GetOr(1)
		fp.EquipmentSuffix = spec.EquipmentSuffix.GetOr("")

		if perf, ok := db.DB.AircraftPerformance[fp.AircraftType]; ok {
			fp.CWTCategory = perf.Category.CWT
		} else {
			fp.CWTCategory = ""
		}
	}
	if spec.TypeOfFlight.IsSet {
		fp.TypeOfFlight = spec.TypeOfFlight.Get()
	}
	if spec.TrackingController.IsSet {
		fp.TrackingController = spec.TrackingController.Get()
		fp.OwningTCW = sim.tcwForPosition(fp.TrackingController)
	}
	// A flight is assigned one of a hard altitude, a block altitude, or a
	// VFR or VFR-on-top altitude, so setting any part of the assigned
	// altitude replaces all of it.
	if spec.AssignedAltitude.IsSet || spec.AltitudeBlock.IsSet || spec.AssignedAltitudeQualifier.IsSet {
		fp.AssignedAltitude = spec.AssignedAltitude.GetOr(0)
		fp.AltitudeBlock = spec.AltitudeBlock.GetOr([2]int{})
		fp.AssignedAltitudeQualifier = spec.AssignedAltitudeQualifier.GetOr(PlainAltitude)
	}
	if spec.RequestedAltitude.IsSet {
		fp.RequestedAltitude = spec.RequestedAltitude.Get()
	}
	if spec.PilotReportedAltitude.IsSet {
		fp.PilotReportedAltitude = spec.PilotReportedAltitude.Get()
	}
	if spec.Scratchpad.IsSet {
		if sp := spec.Scratchpad.Get(); sp == "" {
			fp.Scratchpad = ""
			fp.PriorScratchpad = ""
		} else if sp != fp.Scratchpad {
			fp.PriorScratchpad = fp.Scratchpad
			fp.Scratchpad = sp
		}
	}
	if spec.SecondaryScratchpad.IsSet {
		if sp := spec.SecondaryScratchpad.Get(); sp == "" {
			fp.SecondaryScratchpad = ""
			fp.PriorSecondaryScratchpad = ""
		} else if sp != fp.SecondaryScratchpad {
			fp.PriorSecondaryScratchpad = fp.SecondaryScratchpad
			fp.SecondaryScratchpad = sp
		}
	}
	if spec.RNAV.IsSet {
		fp.RNAV = spec.RNAV.Get()
	}
	if spec.RNAVToggle.IsSet && spec.RNAVToggle.Get() {
		fp.RNAV = !fp.RNAV
	}
	if spec.Location.IsSet {
		fp.Location = spec.Location.Get()
		if !fp.Location.IsZero() {
			// An unsupported data block is an active flight plan, and the
			// controller placed it, so it neither awaits deletion nor coasts.
			fp.DeleteTime = Time{}
			fp.Coast = nil
		} else if fp.Coast != nil {
			// 5.7.5: a frozen flight removed from the display
			fp.listCoastedOut(sim.State.SimTime)
		}
	}
	if spec.PointOutHistory.IsSet {
		fp.PointOutHistory = util.MapSlice(spec.PointOutHistory.Get(), func(s string) ControlPosition { return ControlPosition(s) })
	}
	if spec.InhibitModeCAltitudeDisplay.IsSet {
		fp.InhibitModeCAltitudeDisplay = spec.InhibitModeCAltitudeDisplay.Get()
	}
	if spec.SPCOverride.IsSet {
		fp.SPCOverride = spec.SPCOverride.Get()
	}
	if spec.DisableMSAW.IsSet {
		fp.DisableMSAW = spec.DisableMSAW.Get()
	}
	if spec.DisableCA.IsSet {
		fp.DisableCA = spec.DisableCA.Get()
	}
	if spec.MCISuppressedCode.IsSet {
		fp.MCISuppressedCode = spec.MCISuppressedCode.Get()
	}
	if spec.GlobalLeaderLineDirection.IsSet {
		fp.GlobalLeaderLineDirection = spec.GlobalLeaderLineDirection.Get()
	}
	if spec.QuickFlightPlan.IsSet {
		fp.QuickFlightPlan = spec.QuickFlightPlan.Get()
	}
	if spec.HoldState.IsSet {
		fp.HoldState = spec.HoldState.Get()
		if c := fp.Coast; c != nil && c.CoastedOut {
			// 5.4.5: a coasted-out flight in hold is an unsupported data
			// block at its coasted-out position. Out of hold, it returns to
			// the Coast/Suspend list unless it is frozen.
			if fp.HoldState {
				fp.Location = c.CoastedOutPosition(sim.State.MagneticVariation)
				fp.DeleteTime = Time{}
			} else if !c.Frozen {
				fp.listCoastedOut(sim.State.SimTime)
			}
		}
	}
	if spec.Suspended.IsSet {
		fp.Suspended = spec.Suspended.Get()
		if !fp.Suspended && fp.Coast != nil && fp.Coast.CoastedOut && fp.Location.IsZero() {
			// 5.4.4: it stays in the Coast/Suspend list as coasted out, and
			// now it can be terminated.
			fp.DeleteTime = sim.State.SimTime.Add(coastTerminationInterval)
		}
		if fp.Suspended {
			fp.CoastSuspendTime = sim.State.SimTime
			if fp.ListIndex == UnsetSTARSListIndex {
				// The Coast/Suspend list numbers its flights first (STARS 2.15).
				fp.ListIndex = sim.STARSComputer.getListIndex()
			}
		}
	}
	if spec.InhibitACTypeDisplay.IsSet {
		fp.InhibitACTypeDisplay = spec.InhibitACTypeDisplay.Get()
	}
	if spec.AutoHandoffInhibited.IsSet {
		fp.AutoHandoffInhibited = spec.AutoHandoffInhibited.Get()
	}
	if spec.ForceACTypeDisplayEndTime.IsSet {
		fp.ForceACTypeDisplayEndTime = spec.ForceACTypeDisplayEndTime.Get()
	}
	return
}

///////////////////////////////////////////////////////////////////////////
// FlightPlanSpecifier

type FlightPlanSpecifier struct {
	ACID                  util.Optional[ACID]
	EntryFix              util.Optional[string]
	ExitFix               util.Optional[string]
	ExitFixIsIntermediate util.Optional[bool]
	Rules                 util.Optional[av.FlightRules]
	CoordinationTime      util.Optional[Time]
	PlanType              util.Optional[FlightPlanType]

	// SquawkAssignment is a code or the name of a pool to draw one from when
	// a flight plan is created. Modifying a flight plan takes only a code, or
	// "" to remove the plan's code.
	SquawkAssignment         util.Optional[string]
	ImplicitSquawkAssignment util.Optional[av.Squawk] // only used when taking the track's current code
	// ReassignSquawk gives a flight plan being modified a new code from the
	// pool that its current code came from.
	ReassignSquawk util.Optional[bool]

	TrackingController util.Optional[ControlPosition]

	AircraftCount   util.Optional[int]
	AircraftType    util.Optional[string]
	EquipmentSuffix util.Optional[string]

	TypeOfFlight util.Optional[av.TypeOfFlight]

	AssignedAltitude          util.Optional[int]
	InterimAlt                util.Optional[int]
	InterimType               util.Optional[InterimAltType]
	LocalInterimAlt           util.Optional[int]
	AltitudeBlock             util.Optional[[2]int]
	AssignedAltitudeQualifier util.Optional[AltitudeQualifier]
	ControllerReportedAlt     util.Optional[int]
	RequestedAltitude         util.Optional[int]
	PilotReportedAltitude     util.Optional[int]

	Scratchpad          util.Optional[string]
	SecondaryScratchpad util.Optional[string]

	RNAV       util.Optional[bool]
	RNAVToggle util.Optional[bool]

	Location util.Optional[math.Point2LL]

	PointOutHistory             util.Optional[[]string]
	InhibitModeCAltitudeDisplay util.Optional[bool]
	SPCOverride                 util.Optional[string]
	DisableMSAW                 util.Optional[bool]
	DisableCA                   util.Optional[bool]
	MCISuppressedCode           util.Optional[av.Squawk]
	GlobalLeaderLineDirection   util.Optional[*math.CardinalOrdinalDirection]
	QuickFlightPlan             util.Optional[bool]
	HoldState                   util.Optional[bool]
	Suspended                   util.Optional[bool]

	InhibitACTypeDisplay      util.Optional[bool]
	AutoHandoffInhibited      util.Optional[bool]
	ForceACTypeDisplayEndTime util.Optional[Time]
}

func (s FlightPlanSpecifier) GetFlightPlan(localPool *av.LocalSquawkCodePool,
	nasPool *av.EnrouteSquawkCodePool, r *rand.Rand) (FlightPlan, error) {
	sfp := FlightPlan{
		ACID:                  s.ACID.GetOr(""),
		EntryFix:              s.EntryFix.GetOr(""),
		ExitFix:               s.ExitFix.GetOr(""),
		ExitFixIsIntermediate: s.ExitFixIsIntermediate.GetOr(false),
		Rules:                 s.Rules.GetOr(av.FlightRulesVFR),
		CoordinationTime:      s.CoordinationTime.GetOr(Time{}),
		PlanType:              s.PlanType.GetOr(UnknownFlightPlanType),

		AircraftCount:   s.AircraftCount.GetOr(1),
		AircraftType:    s.AircraftType.GetOr(""),
		EquipmentSuffix: s.EquipmentSuffix.GetOr(""),

		TypeOfFlight:       s.TypeOfFlight.GetOr(av.FlightTypeUnknown),
		TrackingController: s.TrackingController.GetOr(""),

		AssignedAltitude:          s.AssignedAltitude.GetOr(0),
		AltitudeBlock:             s.AltitudeBlock.GetOr([2]int{}),
		AssignedAltitudeQualifier: s.AssignedAltitudeQualifier.GetOr(PlainAltitude),
		RequestedAltitude:         s.RequestedAltitude.GetOr(0),
		PilotReportedAltitude:     s.PilotReportedAltitude.GetOr(0),

		Scratchpad:          s.Scratchpad.GetOr(""),
		SecondaryScratchpad: s.SecondaryScratchpad.GetOr(""),

		RNAV: s.RNAV.GetOr(false),

		Location: s.Location.GetOr(math.Point2LL{}),

		PointOutHistory:             util.MapSlice(s.PointOutHistory.GetOr(nil), func(s string) ControlPosition { return ControlPosition(s) }),
		InhibitModeCAltitudeDisplay: s.InhibitModeCAltitudeDisplay.GetOr(false),
		SPCOverride:                 s.SPCOverride.GetOr(""),
		DisableMSAW:                 s.DisableMSAW.GetOr(false),
		DisableCA:                   s.DisableCA.GetOr(false),
		MCISuppressedCode:           s.MCISuppressedCode.GetOr(av.Squawk(0)),
		GlobalLeaderLineDirection:   s.GlobalLeaderLineDirection.GetOr(nil),
		QuickFlightPlan:             s.QuickFlightPlan.GetOr(false),
		HoldState:                   s.HoldState.GetOr(false),
		Suspended:                   s.Suspended.GetOr(false),

		InhibitACTypeDisplay:      s.InhibitACTypeDisplay.GetOr(false),
		ForceACTypeDisplayEndTime: s.ForceACTypeDisplayEndTime.GetOr(Time{}),

		ManuallyCreated: true, // Always for ones created via a fp specifier
	}

	if perf, ok := db.DB.AircraftPerformance[sfp.AircraftType]; ok {
		sfp.CWTCategory = perf.Category.CWT
	}

	// Handle beacon code assignment
	var err error
	if s.ImplicitSquawkAssignment.IsSet {
		sfp.AssignedSquawk = s.ImplicitSquawkAssignment.Get()
	} else {
		var rules av.FlightRules
		sfp.AssignedSquawk, rules, err = assignCode(s.SquawkAssignment, sfp.PlanType, sfp.Rules, localPool, nasPool, r)
		sfp.Rules = s.Rules.GetOr(rules) // explicit rules from caller override squawk code pool rules
	}

	if sfp.Rules != av.FlightRulesIFR && !s.DisableMSAW.IsSet {
		sfp.DisableMSAW = true
	}

	// Exit fix is shown in scratchpad for NAS flight plans.
	if sfp.PlanType == LocalEnroute && s.ExitFix.IsSet {
		sfp.Scratchpad = s.ExitFix.Get()
	}

	return sfp, err
}

// Merge incorporates set fields from other into s. Fields set in other take precedence.
func (s *FlightPlanSpecifier) Merge(other FlightPlanSpecifier) {
	// Rather than have to handle each FlightPlanSpecifier individually, we get (sort of) fancy and
	// use the reflect package to iterate over the members, check which are set through
	// util.Optional, and copy those that are. This isn't necessarily super performant, but we don't
	// need to do this too much.
	sVal := reflect.ValueOf(s).Elem()
	otherVal := reflect.ValueOf(other)
	typ := otherVal.Type()

	for i := range otherVal.NumField() {
		otherField := otherVal.Field(i)
		isSet := otherField.FieldByName("IsSet")
		if !isSet.IsValid() || isSet.Kind() != reflect.Bool {
			panic(fmt.Sprintf("FlightPlanSpecifier field %q is not a util.Optional", typ.Field(i).Name))
		}
		if isSet.Bool() {
			sVal.Field(i).Set(otherField)
		}
	}
}

func assignCode(assignment util.Optional[string], planType FlightPlanType, rules av.FlightRules,
	localPool *av.LocalSquawkCodePool, nasPool *av.EnrouteSquawkCodePool, r *rand.Rand) (av.Squawk, av.FlightRules, error) {
	if planType == LocalEnroute {
		// Squawk assignment is either empty or a straight up code (for a quick flight plan, 5-141)
		if !assignment.IsSet || assignment.Get() == "" {
			sq, err := nasPool.Get(r)
			return sq, rules, err
		} else {
			sq, err := av.ParseSquawk(assignment.Get())
			if err == nil {
				nasPool.Take(sq)
			}
			return sq, rules, err
		}
	} else {
		return localPool.Get(assignment.GetOr(""), rules, r)
	}
}

///////////////////////////////////////////////////////////////////////////

func (s *Sim) CreateFlightPlan(tcw TCW, spec FlightPlanSpecifier) error {
	s.lastControlCommandTime = time.Now()

	if err := s.preCheckFlightPlanSpecifier(&spec); err != nil {
		return err
	}

	fp, err := spec.GetFlightPlan(s.LocalCodePool, s.ERAMComputer.SquawkCodePool, s.Rand)
	if err != nil {
		return err
	}

	fp.OwningTCW = tcw

	// Interfacility VFR plans (5.5.13) intentionally duplicate the ACID of an
	// existing associated track, so skip the associated-aircraft check for them.
	isInterfacilityVFR := fp.PlanType == LocalEnroute && fp.Rules == av.FlightRulesVFR
	if !isInterfacilityVFR {
		if util.SeqContainsFunc(maps.Values(s.Aircraft),
			func(ac *Aircraft) bool { return ac.IsAssociated() && ac.FlightPlan.ACID == fp.ACID }) {
			return ErrDuplicateACID
		}
	}
	if slices.ContainsFunc(s.STARSComputer.FlightPlans,
		func(fp2 *FlightPlan) bool { return fp.ACID == fp2.ACID }) {
		return ErrDuplicateACID
	}

	fp, err = s.STARSComputer.CreateFlightPlan(fp)

	s.publish()

	if err == nil {
		err = spec.postCheck()
	}

	return err
}

// CreateInterfacilityVFR creates a NAS VFR flight plan from an existing
// associated local VFR track (5.5.13). The new plan gets a NAS beacon code
// and will auto-associate with the track after a delay, creating a beacon
// mismatch until the pilot squawks the new code.
func (s *Sim) CreateInterfacilityVFR(tcw TCW, acid ACID, isIntermediate bool, requestedAlt int, override CommandOverride) error {
	s.lastControlCommandTime = time.Now()

	fp, ac, _ := s.getFlightPlanForACID(acid)
	if ac == nil || !ac.IsAssociated() {
		return av.ErrNoAircraftForCallsign
	}
	if fp.PlanType != LocalNonEnroute || fp.Rules != av.FlightRulesVFR {
		return ErrIllegalFunction
	}
	if override == NoCommandOverride && !s.TCWCanModifyTrack(tcw, fp) {
		return av.ErrOtherControllerHasTrack
	}
	if fp.AircraftType == "" {
		return ErrNoACType
	}
	if fp.Scratchpad == "" {
		return ErrNoScratchpad
	}

	var spec FlightPlanSpecifier
	spec.ACID.Set(fp.ACID)
	spec.Rules.Set(av.FlightRulesVFR)
	spec.PlanType.Set(LocalEnroute)
	spec.TypeOfFlight.Set(av.FlightTypeArrival)
	spec.AircraftType.Set(fp.AircraftType)
	spec.ExitFix.Set(fp.Scratchpad)
	spec.ExitFixIsIntermediate.Set(isIntermediate)
	spec.DisableMSAW.Set(true)
	spec.TrackingController.Set(fp.TrackingController)
	spec.CoordinationTime.Set(s.State.SimTime)
	if requestedAlt > 0 {
		spec.RequestedAltitude.Set(requestedAlt)
	}

	newFP, err := spec.GetFlightPlan(s.LocalCodePool, s.ERAMComputer.SquawkCodePool, s.Rand)
	if err != nil {
		return err
	}
	newFP.OwningTCW = fp.OwningTCW

	_, err = s.STARSComputer.CreateFlightPlan(newFP)

	s.publish()

	return err
}

// General checks both for create and modify; this returns errors that prevent fp creation.
func (s *Sim) preCheckFlightPlanSpecifier(spec *FlightPlanSpecifier) error {
	if spec.ACID.IsSet {
		acid := spec.ACID.Get()
		if !IsValidACID(string(acid)) {
			return ErrIllegalACID
		}
	}

	if spec.TrackingController.IsSet {
		tcp := spec.TrackingController.Get()
		// TODO: this will need to be more sophisticated with consolidation.
		if _, ok := s.State.Controllers[tcp]; !ok {
			return ErrUnknownController
		}
	}

	if spec.SquawkAssignment.IsSet {
		if str := spec.SquawkAssignment.Get(); len(str) == 4 {
			if sq, err := av.ParseSquawk(str); err == nil && s.LocalCodePool.IsReservedVFRCode(sq) {
				return ErrIllegalBeaconCode
			}
		}
	}

	// TODO: validate entry/exit fixes

	return nil
}

// General checks both for create and modify; this returns informational
// messages that don't prevent the fp from being created.
func (s FlightPlanSpecifier) postCheck() error {
	if s.AircraftType.IsSet {
		if _, ok := db.DB.AircraftPerformance[s.AircraftType.Get()]; !ok {
			return ErrIllegalACType
		}
	}

	return nil
}

func (s *Sim) ModifyFlightPlan(tcw TCW, acid ACID, spec FlightPlanSpecifier, override CommandOverride) error {
	s.lastControlCommandTime = time.Now()

	fp, ac, active := s.getFlightPlanForACID(acid)
	if fp == nil {
		return ErrNoMatchingFlightPlan
	}

	if err := s.preCheckFlightPlanSpecifier(&spec); err != nil {
		return err
	}

	// Can't set assigned altitude for non-associated tracks.
	if !active && spec.AssignedAltitude.IsSet {
		return ErrTrackIsNotActive
	}

	if override == NoCommandOverride && !s.TCWCanModifyFlightPlan(tcw, fp) {
		return av.ErrOtherControllerHasTrack
	}

	if spec.AutoHandoffInhibited.IsSet {
		if err := s.checkAutoHandoffToggle(fp, ac); err != nil {
			return err
		}
	}

	if active {
		// Modify assigned
		if spec.EntryFix.IsSet || spec.ExitFix.IsSet || spec.CoordinationTime.IsSet {
			// These can only be set for non-active flight plans: 5-171
			return ErrTrackIsActive
		}

		if spec.GlobalLeaderLineDirection.IsSet {
			s.eventStream.Post(Event{
				Type:           SetGlobalLeaderLineEvent,
				ACID:           acid,
				FromController: s.State.PrimaryPositionForTCW(tcw),
			})
		}
	}

	if spec.SquawkAssignment.IsSet {
		if err := s.amendSquawk(fp, spec.SquawkAssignment.Get()); err != nil {
			return err
		}
		// The code is assigned; Update would draw another one from a pool.
		spec.SquawkAssignment = util.Optional[string]{}
	}
	if spec.ReassignSquawk.GetOr(false) {
		if err := s.reassignSquawk(fp); err != nil {
			return err
		}
	}

	fp.Update(spec, s)

	s.publish()

	return spec.postCheck()
}

// amendSquawk replaces fp's beacon code with the four-digit code a
// controller entered, or removes it if code is empty. The previous code goes
// back to its pool and the new one is taken from the pool that manages it,
// if any. No two flight plans may share a code.
func (s *Sim) amendSquawk(fp *FlightPlan, code string) error {
	if code == "" {
		s.returnSquawk(fp)
		fp.AssignedSquawk = 0
		return nil
	}

	sq, err := av.ParseSquawk(code)
	if err != nil {
		return ErrIllegalBeaconCode
	}
	if sq == fp.AssignedSquawk {
		return nil
	}
	if s.STARSComputer.lookupFlightPlanBySquawk(sq) != nil ||
		util.SeqContainsFunc(maps.Values(s.Aircraft),
			func(ac *Aircraft) bool { return ac.IsAssociated() && ac.FlightPlan.AssignedSquawk == sq }) {
		return ErrDuplicateBeacon
	}

	s.returnSquawk(fp)
	if fp.PlanType == LocalNonEnroute {
		// Get takes an explicit code out of the local pool that covers it.
		s.LocalCodePool.Get(code, fp.Rules, s.Rand)
	} else if s.ERAMComputer.SquawkCodePool.InInitialPool(sq) {
		s.ERAMComputer.SquawkCodePool.Take(sq)
	}
	fp.AssignedSquawk = sq
	return nil
}

// reassignSquawk gives fp a new code from the pool that returnSquawk gives
// its current code back to. The new code is drawn first so that it differs
// from the current one.
func (s *Sim) reassignSquawk(fp *FlightPlan) error {
	var sq av.Squawk
	var err error
	if fp.PlanType == LocalNonEnroute {
		sq, _, err = s.LocalCodePool.Get("", fp.Rules, s.Rand)
	} else {
		sq, err = s.ERAMComputer.SquawkCodePool.Get(s.Rand)
	}
	if err != nil {
		return err
	}
	s.returnSquawk(fp)
	fp.AssignedSquawk = sq
	return nil
}

// returnSquawk gives fp's beacon code back to the pool it was drawn from.
func (s *Sim) returnSquawk(fp *FlightPlan) {
	if fp.PlanType == LocalNonEnroute {
		s.LocalCodePool.Return(fp.AssignedSquawk)
	} else {
		s.ERAMComputer.SquawkCodePool.Return(fp.AssignedSquawk)
	}
}

// Associate the specified flight plan with the track. Flight plan for ACID
// must not already exist.
func (s *Sim) AssociateFlightPlan(tcw TCW, callsign av.ADSBCallsign, spec FlightPlanSpecifier) error {
	if spec.QuickFlightPlan.IsSet && spec.QuickFlightPlan.Get() {
		base := s.State.FacilityAdaptation.FlightPlan.QuickACID
		acid := base + fmt.Sprintf("%02d", s.QuickFlightPlanIndex%100)
		spec.ACID.Set(ACID(acid))
		s.QuickFlightPlanIndex++
	}
	if !spec.ACID.IsSet {
		spec.ACID.Set(ACID(callsign))
	}

	if err := s.preCheckFlightPlanSpecifier(&spec); err != nil {
		return err
	}

	_, err := s.dispatchAircraftCommand(tcw, callsign,
		func(tcw TCW, ac *Aircraft) error {
			// Make sure no one has the track already
			if ac.IsAssociated() {
				return av.ErrOtherControllerHasTrack
			}
			if s.STARSComputer.lookupFlightPlanByACID(spec.ACID.Get()) != nil {
				return ErrDuplicateACID
			}

			fp, err := spec.GetFlightPlan(s.LocalCodePool, s.ERAMComputer.SquawkCodePool, s.Rand)
			if err != nil {
				return err
			}
			if _, err := s.STARSComputer.CreateFlightPlan(fp); err != nil {
				return err
			}

			return nil
		},
		func(tcw TCW, ac *Aircraft) speech.CommandIntent {
			// The validation function made the flight plan from spec, so
			// only its owner is left to set; applying spec to it again would
			// draw a second beacon code from a pool.
			fp := s.STARSComputer.takeFlightPlanByACID(spec.ACID.Get())
			fp.OwningTCW = s.tcwForPosition(fp.TrackingController)

			s.associateFlightPlan(ac, fp)

			// Create a flight strip if one doesn't already exist.
			// Assign to TrackingController so the strip follows
			// the position if consolidation changes.
			if fp.StripOwner == "" {
				owner := fp.TrackingController
				if owner == "" {
					owner = s.State.PrimaryPositionForTCW(tcw)
				}
				s.giveFlightStrip(fp, owner)
			}

			s.eventStream.Post(Event{
				Type: FlightPlanAssociatedEvent,
				ACID: fp.ACID,
			})

			return nil
		})

	if err == nil {
		s.publish()

		err = spec.postCheck()
	}
	return err
}

// Flight plan for acid must already exist; spec gives optional amendments.
func (s *Sim) ActivateFlightPlan(tcw TCW, callsign av.ADSBCallsign, acid ACID, spec *FlightPlanSpecifier, override CommandOverride) error {
	// Validate the target aircraft BEFORE taking the flight plan
	// to avoid orphaning it if the target is invalid.
	ac, ok := s.Aircraft[callsign]
	if !ok {
		return av.ErrNoAircraftForCallsign
	}
	if ac.IsAssociated() {
		return ErrTrackIsActive
	}

	if fp := s.STARSComputer.lookupFlightPlanByACID(acid); fp == nil {
		return ErrNoMatchingFlightPlan
	} else if fp.IsCoasting() {
		return ErrTrackIsActive
	} else if override == NoCommandOverride && fp.ownedWithoutTrack() && !s.TCWCanModifyTrack(tcw, fp) {
		return av.ErrOtherControllerHasTrack
	}
	fp := s.STARSComputer.takeFlightPlanByACID(acid)
	if spec != nil {
		fp.Update(*spec, s)
	}

	s.lastControlCommandTime = time.Now()

	s.associateFlightPlan(ac, fp)

	s.eventStream.Post(Event{
		Type: FlightPlanAssociatedEvent,
		ACID: fp.ACID,
	})

	s.publish()

	return nil
}

func (s *Sim) DeleteFlightPlan(tcw TCW, acid ACID, override CommandOverride) (err error) {
	defer func() {
		if err == nil {
			s.publish()
		}
	}()

	s.lastControlCommandTime = time.Now()

	ownedByOther := false
	for _, ac := range s.Aircraft {
		if ac.IsAssociated() && ac.FlightPlan.ACID == acid {
			if override == NoCommandOverride && !s.TCWCanModifyTrack(tcw, ac.FlightPlan) {
				ownedByOther = true
				continue
			}
			fp := ac.DisassociateFlightPlan()
			fp.DeleteTime = s.State.SimTime.Add(4 * time.Minute)
			s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, fp)
			return nil
		}
	}

	if fp := s.STARSComputer.lookupFlightPlanByACID(acid); fp != nil {
		if override == NoCommandOverride && fp.ownedWithoutTrack() && !s.TCWCanModifyTrack(tcw, fp) {
			return av.ErrOtherControllerHasTrack
		}
		s.deleteFlightPlan(s.STARSComputer.takeFlightPlanByACID(acid))
		return nil
	}

	if ownedByOther {
		return av.ErrOtherControllerHasTrack
	}
	return ErrNoMatchingFlightPlan
}

func (s *Sim) deleteFlightPlan(fp *FlightPlan) {
	if s.CIDAllocator != nil && fp.CID != "" {
		if err := s.CIDAllocator.Release(fp.CID); err != nil {
			s.lg.Warnf("%s: %v", fp.CID, err)
		}
	}
	if fp.StripOwner != "" {
		s.freeStripCID(fp.StripCID)
	}
	s.STARSComputer.returnListIndex(fp.ListIndex)
	s.returnSquawk(fp)
}
