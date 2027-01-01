// sim/fixpair.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/util"
)

// This file implements the STARS side of the fix-pair feature. Given an
// aircraft's entry/exit fix pair (derived by the pseudo-ERAM side; see
// eram.go), STARS optionally substitutes a derived pair (DMS Fix Pair
// Reassignment Window, Sec. 4.7.4) and then first-match looks the pair up to
// assign the initial owning TCP for the active configuration plan (DMS Fix
// Pair Configurations Windows, Sec. 4.7.5). The active plan is the
// scenario-selected facility configuration id (Sim/State.ConfigurationId), so
// the `plans` map keys must be facility configuration ids.

// FixPairConfiguration is the STARS-facility fix-pair adaptation, nested
// under "facility_adaptations".
type FixPairConfiguration struct {
	// Plans maps a Configuration Plan id (== facility configuration id, e.g.
	// "CNE") to a human description.
	Plans map[string]string `json:"plans"`
	// Reassignments derive an alternate fix pair before assignment; rules are
	// evaluated in order and the first match wins. These correspond to the
	// real system's TCP-type reassignment conditions (the AHO type drives
	// BGS interfacility auto-handoff, which vice doesn't model).
	Reassignments []FixPairReassignment `json:"fix_pair_reassignment"`
	// Assignments is the sequential first-match table, split by the
	// arrival/departure/overflight bucket.
	Assignments FixPairAssignments `json:"fix_pair_assignments"`
}

// FixPairAssignments splits the assignment table by flight-type bucket (A/P/E).
type FixPairAssignments struct {
	Arrival    []FixPairAssignmentRow `json:"arrival"`
	Departure  []FixPairAssignmentRow `json:"departure"`
	Overflight []FixPairAssignmentRow `json:"overflight"`
}

// FixPairAssignmentRow maps a fix pair [entry, exit] ("*" = any) to the owning
// TCP per Configuration Plan. A "tcp" key may name several plans at once,
// comma-separated ("FOO,BAR": "1A"); such keys are expanded at load.
type FixPairAssignmentRow struct {
	FixPair [2]string      `json:"fix_pair"` // [entry, exit]
	TCP     map[string]TCP `json:"tcp"`      // config plan id(s) -> owning logical TCP
	// RNAV marks the fix pair as an RNAV route ("RNAV Route?" in the Fix Pair
	// Configurations Window): matching flights are identified as RNAV and
	// display the RNAV symbol in their data blocks.
	RNAV bool `json:"rnav,omitempty"`
}

// FixPairReassignment derives an alternate fix pair when its criteria fire
// (DMS Table 4-26). Every unset / "*" field matches any.
type FixPairReassignment struct {
	FpFixPair    [2]string `json:"fp_fix_pair"`    // flight-plan [fix1, fix2]; "*" = any
	AltBands     LevelBand `json:"alt_bands"`      // [lo,hi] hundreds ft | "VFR" | "OTP" | "*"
	ACType       string    `json:"ac_type"`        // an adapted "tcp_assignment" aircraft type class, or "*"
	ACID         string    `json:"acid"`           // callsign pattern (see matchACIDPattern)
	TypeOfFlight string    `json:"type_of_flight"` // "A" | "P" | "E" | "*"
	// ActiveRunway names a runway as "AIRPORT/RUNWAY" (e.g. "KJFK/22L") and
	// matches when it is active in the scenario ("*" or unset = any). DMS
	// scopes the criterion to the adapted Main ATIS/GSI airport; naming the
	// airport here is the general form, which a facility working more than
	// one airport needs.
	ActiveRunway string `json:"active_runway"`
	// DepartureRunway matches the flight's own departure runway exactly
	// ("*" or unset = any). This is a vice extension, not a DMS criterion:
	// it distinguishes simultaneous departures off different runways (e.g.
	// east- vs west-side splits), which active_runway cannot when both
	// runways are active.
	DepartureRunway string    `json:"departure_runway"`
	DerivedFixPair  [2]string `json:"derived_fix_pair"` // [derived1, derived2]; "" or "*" keeps original
}

// matches reports whether all reassignment criteria fire for in.
func (r FixPairReassignment) matches(in FixPairInput, classes map[string][]string) bool {
	return wildcardMatch(r.FpFixPair[0], in.Entry) &&
		wildcardMatch(r.FpFixPair[1], in.Exit) &&
		matchFlightType(r.TypeOfFlight, in.FlightType) &&
		r.AltBands.matches(in) &&
		matchACTypeClass(classes, r.ACType, in.ACType) &&
		matchACIDPattern(r.ACID, in.ACID) &&
		matchActiveRunway(r.ActiveRunway, in.ActiveRunways) &&
		wildcardMatch(r.DepartureRunway, in.DepartureRunway)
}

// LevelBand is a reassignment level criterion: an inclusive [lower,upper] band
// in hundreds of feet, or the special "VFR"/"OTP" states, or "*"/absent = any.
type LevelBand struct {
	Any      bool
	VFR      bool
	OTP      bool
	HasRange bool
	Range    [2]int // hundreds of feet, valid when HasRange
}

// CheckJSON lets the strict config checker accept a LevelBand's raw JSON forms
// ([lo,hi] number array, or a "*"/"VFR"/"OTP" string), mirroring UnmarshalJSON —
// otherwise the checker would expect the struct's object shape and reject them.
func (LevelBand) CheckJSON(j any) bool {
	switch v := j.(type) {
	case string, nil:
		return true
	case []any:
		return len(v) == 2
	default:
		return false
	}
}

// MarshalJSON emits a LevelBand in the same forms UnmarshalJSON accepts
// ([lo,hi] | "VFR" | "OTP" | "*"), so a saved config round-trips. Without it the
// struct would serialize to {"Any":…,"Range":[…]} and fail to reload.
func (lb LevelBand) MarshalJSON() ([]byte, error) {
	switch {
	case lb.VFR:
		return []byte(`"VFR"`), nil
	case lb.OTP:
		return []byte(`"OTP"`), nil
	case lb.HasRange:
		return json.Marshal(lb.Range)
	default:
		return []byte(`"*"`), nil
	}
}

func (lb *LevelBand) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		lb.Any = true
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		switch strings.ToUpper(strings.TrimSpace(s)) {
		case "", "*":
			lb.Any = true
		case "VFR":
			lb.VFR = true
		case "OTP":
			lb.OTP = true
		default:
			return fmt.Errorf(`invalid level_band %q: want [lo,hi], "VFR", "OTP", or "*"`, s)
		}
		return nil
	}
	var r [2]int
	if err := json.Unmarshal(b, &r); err != nil {
		return fmt.Errorf(`invalid level_band %s: want [lo,hi], "VFR", "OTP", or "*"`, string(b))
	}
	lb.Range = r
	lb.HasRange = true
	return nil
}

// FixPairAirport is a facility "airports" entry: fix-pair endpoints
// may be significant points or airports. The name, location, and single-char
// abbreviation feed the STARS client's significant-point display.
type FixPairAirport struct {
	Name         string              `json:"name"`
	Abbreviation string              `json:"abbreviation"`
	Location     av.ScenarioPoint2LL `json:"location"`
}

// FixPair is an (entry, exit) pair.
type FixPair struct {
	Entry string
	Exit  string
}

// FixPairInput carries the aircraft attributes the fix-pair engine matches on.
type FixPairInput struct {
	Entry, Exit     string
	FlightType      av.TypeOfFlight
	Level           int // hundreds of feet (see fixPairLevel)
	VFR, OTP        bool
	ACType          string // aircraft type, e.g. "A320"
	ACID            string
	ActiveRunways   []string // the scenario's active runways, as "AIRPORT/RUNWAY"
	DepartureRunway string   // the flight's own departure runway; empty for arrivals/overflights
}

// flightTypeCode maps a TypeOfFlight to its adapted A/P/E code.
func flightTypeCode(ft av.TypeOfFlight) string {
	switch ft {
	case av.FlightTypeArrival:
		return "A"
	case av.FlightTypeDeparture:
		return "P"
	case av.FlightTypeOverflight:
		return "E"
	default:
		return ""
	}
}

// wildcardMatch reports whether an exact-match adapted field (with "" / "*"
// meaning any) matches val.
func wildcardMatch(field, val string) bool {
	return field == "" || field == "*" || field == val
}

// matchFlightType reports whether an adapted A/P/E/"*" field matches ft.
func matchFlightType(field string, ft av.TypeOfFlight) bool {
	return field == "" || field == "*" || field == flightTypeCode(ft)
}

// matchActiveRunway reports whether an adapted active-runway criterion is
// satisfied: "" or "*" matches any, otherwise the adapted "AIRPORT/RUNWAY"
// must be one of the scenario's active runways.
func matchActiveRunway(field string, active []string) bool {
	return field == "" || field == "*" || slices.Contains(active, field)
}

// matchACIDPattern reports whether acid matches an adapted callsign pattern.
// Lowercase 'd' matches any digit, lowercase 'a' matches any letter, '*'
// matches any single character, and any other character matches literally
// (callsigns are uppercase, so literal 'A'/'D' are distinct from the 'a'/'d'
// metacharacters). A trailing run of '*'s also matches zero characters, so
// "Nd*****" matches N1A as well as N123AB. The whole-field pattern "" or "*"
// matches any ACID.
func matchACIDPattern(pattern, acid string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	// pattern[fixed:] is all '*'s; those match the (possibly empty) remainder
	// of the callsign.
	fixed := len(pattern)
	for fixed > 0 && pattern[fixed-1] == '*' {
		fixed--
	}
	if len(acid) < fixed || len(acid) > len(pattern) {
		return false
	}
	for i := 0; i < fixed; i++ {
		p, c := pattern[i], acid[i]
		switch p {
		case '*':
		// any single character
		case 'd':
			if c < '0' || c > '9' {
				return false
			}
		case 'a':
			if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
				return false
			}
		default:
			if p != c {
				return false
			}
		}
	}
	return true
}

// matches reports whether the level criterion is satisfied by in.
func (lb LevelBand) matches(in FixPairInput) bool {
	switch {
	case lb.Any:
		return true
	case lb.VFR:
		return in.VFR
	case lb.OTP:
		return in.OTP
	case lb.HasRange:
		return in.Level >= lb.Range[0] && in.Level <= lb.Range[1]
	default:
		return true // unspecified = any
	}
}

// Reassign evaluates the reassignment rows in order and returns the (possibly
// derived) fix pair. The first matching row wins; a derived field set to "" or
// "*" keeps the original value. With no match (or a nil config) the original
// pair is returned unchanged.
func (c *FixPairConfiguration) Reassign(in FixPairInput, classes map[string][]string) FixPair {
	pair := FixPair{Entry: in.Entry, Exit: in.Exit}
	if c == nil {
		return pair
	}
	for _, r := range c.Reassignments {
		if r.matches(in, classes) {
			if d := r.DerivedFixPair[0]; d != "" && d != "*" {
				pair.Entry = d
			}
			if d := r.DerivedFixPair[1]; d != "" && d != "*" {
				pair.Exit = d
			}
			return pair
		}
	}
	return pair
}

// assignmentRow walks the flight-type bucket top-to-bottom and returns the
// first row whose fix pair matches ("*" matches any), or nil. Row properties
// like RNAV apply on this match alone, independent of whether the row has a
// TCP for the active plan.
func (c *FixPairConfiguration) assignmentRow(pair FixPair, ft av.TypeOfFlight) *FixPairAssignmentRow {
	if c == nil {
		return nil
	}
	var rows []FixPairAssignmentRow
	switch ft {
	case av.FlightTypeArrival:
		rows = c.Assignments.Arrival
	case av.FlightTypeDeparture:
		rows = c.Assignments.Departure
	case av.FlightTypeOverflight:
		rows = c.Assignments.Overflight
	default:
		return nil
	}
	for i := range rows {
		if wildcardMatch(rows[i].FixPair[0], pair.Entry) && wildcardMatch(rows[i].FixPair[1], pair.Exit) {
			return &rows[i]
		}
	}
	return nil
}

// AssignTCP returns the owning TCP for the active plan from the first
// assignment row whose fix pair matches. Returns ("", false) if no row matches
// or the matched row has no TCP for activePlan.
func (c *FixPairConfiguration) AssignTCP(pair FixPair, ft av.TypeOfFlight, activePlan string) (TCP, bool) {
	row := c.assignmentRow(pair, ft)
	if row == nil {
		return "", false
	}
	tcp, ok := row.TCP[activePlan]
	if !ok {
		// Fall back to a "*" default plan so fix pairs apply on any
		// configuration without keying every one (lets a facility use one
		// owner regardless of the active config).
		tcp, ok = row.TCP["*"]
	}
	return tcp, ok
}

// fixPairLevel returns the flight-plan level compared against reassignment
// level bands, in hundreds of feet: the requested altitude for departures and
// the assigned altitude for arrivals and overflights (DMS Table 4-26). TRACON
// flight plans may carry only one of the two, so the missing one falls back
// to the other.
func fixPairLevel(fp *FlightPlan) int {
	if fp.TypeOfFlight == av.FlightTypeDeparture {
		if fp.RequestedAltitude != 0 {
			return fp.RequestedAltitude / 100
		}
		return fp.AssignedAltitude / 100
	}
	if fp.AssignedAltitude != 0 {
		return fp.AssignedAltitude / 100
	}
	return fp.RequestedAltitude / 100
}

// GoAroundTCP returns the owning TCP from a departure assignment row matching
// [airportDisplayId, "*"] for activePlan.
func (c *FixPairConfiguration) GoAroundTCP(airport av.ICAOAirportCode, activePlan string) (TCP, bool) {
	if c == nil {
		return "", false
	}
	disp := db.AirportDisplayId(airport)
	for i := range c.Assignments.Departure {
		row := &c.Assignments.Departure[i]
		if row.FixPair[0] == disp && row.FixPair[1] == "*" {
			tcp, ok := row.TCP[activePlan]
			if !ok {
				tcp, ok = row.TCP["*"]
			}
			return tcp, ok
		}
	}
	return "", false
}

// DepartureTCPsForAirport returns the distinct TCPs assigned to departures
// from airport in activePlan across matching departure rows, including
// wildcard entry rows and entry fixes derived by departure reassignments.
func (c *FixPairConfiguration) DepartureTCPsForAirport(airport av.ICAOAirportCode, activePlan string) []TCP {
	if c == nil {
		return nil
	}
	disp := db.AirportDisplayId(airport)
	entries := []string{disp}
	for _, r := range c.Reassignments {
		if matchFlightType(r.TypeOfFlight, av.FlightTypeDeparture) && wildcardMatch(r.FpFixPair[0], disp) {
			if d := r.DerivedFixPair[0]; d != "" && d != "*" && !slices.Contains(entries, d) {
				entries = append(entries, d)
			}
		}
	}
	var tcps []TCP
	for i := range c.Assignments.Departure {
		row := &c.Assignments.Departure[i]
		if !slices.ContainsFunc(entries, func(e string) bool { return wildcardMatch(row.FixPair[0], e) }) {
			continue
		}
		tcp, ok := row.TCP[activePlan]
		if !ok {
			tcp, ok = row.TCP["*"]
		}
		if ok && !slices.Contains(tcps, tcp) {
			tcps = append(tcps, tcp)
		}
	}
	return tcps
}

// ActiveRunwayIDs returns the scenario's active runways as deduplicated
// "AIRPORT/RUNWAY" strings (base runway IDs) for matching adapted
// "active_runway" reassignment criteria.
func ActiveRunwayIDs(depRunways []DepartureRunway, arrRunways []ArrivalRunway) []string {
	var rwys []string
	add := func(airport av.ICAOAirportCode, rwy av.RunwayID) {
		if id := string(airport) + "/" + string(rwy.Base()); !slices.Contains(rwys, id) {
			rwys = append(rwys, id)
		}
	}
	for _, r := range depRunways {
		add(r.Airport, r.Runway)
	}
	for _, r := range arrRunways {
		add(r.Airport, r.Runway)
	}
	return rwys
}

// activeRunways returns the scenario's active runways as "AIRPORT/RUNWAY".
func (s *Sim) activeRunways() []string {
	return ActiveRunwayIDs(s.State.DepartureRunways, s.State.ArrivalRunways)
}

// ArrivalRouteString returns the route string an arrival files in scenario mode.
func ArrivalRouteString(arr *av.Arrival) string {
	switch {
	case arr.FlightStripDisplayRoute != "":
		return arr.FlightStripDisplayRoute
	case arr.STAR != "":
		return "/. " + arr.STAR
	default:
		return ""
	}
}

// InboundLevel pairs a spawn altitude (feet) with the operational assigned
// level (hundreds of feet) used by ARTS coordination.
type InboundLevel struct {
	InitAlt       float32
	AssignedLevel int
}

// InboundAssignedLevels returns the distinct (initAlt, assignedLevel) pairs an
// arrival or overflight can spawn with, mirroring assignedLevelForCoord.
func InboundAssignedLevels(wps av.WaypointArray, assignedAlts util.SingleOrArray[float32], initialAlts util.SingleOrArray[int]) []InboundLevel {
	var out []InboundLevel
	add := func(initAlt float32, assigned int) {
		lvl := InboundLevel{InitAlt: initAlt, AssignedLevel: assigned}
		if !slices.Contains(out, lvl) {
			out = append(out, lvl)
		}
	}
	if len(initialAlts) == 0 {
		var initAlt float32 = 11000
		if len(assignedAlts) > 0 && assignedAlts[0] > 0 {
			add(initAlt, int(assignedAlts[0])/100)
		} else if alt, ok := findLowestWaypointAltitude(wps, initAlt); ok {
			add(initAlt, alt/100)
		} else {
			add(initAlt, int(initAlt)/100)
		}
		return out
	}
	for i, alt := range initialAlts {
		initAlt := float32(alt)
		if len(assignedAlts) > 0 {
			var assigned float32
			if len(assignedAlts) == 1 {
				assigned = assignedAlts[0]
			} else if i < len(assignedAlts) {
				assigned = assignedAlts[i]
			}
			if assigned > 0 {
				add(initAlt, int(assigned)/100)
				continue
			}
		}
		if low, ok := findLowestWaypointAltitude(wps, initAlt); ok {
			add(initAlt, low/100)
			continue
		}
		add(initAlt, int(initAlt)/100)
	}
	return out
}

// FixPairQuery holds the route and flight attributes for checking whether a
// flow resolves to a fix-pair assignment in the active plan.
type FixPairQuery struct {
	FlightType       av.TypeOfFlight
	Waypoints        []av.Waypoint
	Route            string
	EntryFix         string
	ExitFix          string
	DestAirport      av.ICAOAirportCode
	IsRNAV           bool
	ACType           string
	AssignedLevel    int     // operational level in hundreds of feet (ARTS coordination)
	FixPairLevel     int     // filed/assigned level in hundreds of feet (fix-pair reassignment)
	CruiseAlt        float32 // filed cruise altitude for trajectory profile (feet)
	FieldElev        float32 // airport elevation for trajectory profile (feet)
	ActiveRunways    []string
	DepartureRunway  string
	SkipCoordination bool // true for intra-TRACON local departures
}

// ResolveFixPair runs the pseudo-ERAM coordination and STARS fix-pair
// assignment pipeline for q and returns the derived pair, owning TCP, and
// whether a row matched for activePlan.
func ResolveFixPair(fa *FacilityAdaptation, ec *enroute.Coordination, activePlan string, q FixPairQuery) (FixPair, TCP, bool) {
	if fa == nil || fa.FixPairConfiguration == nil {
		return FixPair{}, "", false
	}
	entryFix, exitFix := q.EntryFix, q.ExitFix
	rnav := fa.Datablocks.DisplayRNAVSymbol && q.IsRNAV
	nav := util.Select(rnav, "rnav", "conventional")

	if !q.SkipCoordination && ec != nil && ec.Coord != nil {
		attrs := enroute.Attrs{
			Engine:        engineClass(q.ACType),
			Nav:           nav,
			ACType:        q.ACType,
			DestAirport:   string(q.DestAirport),
			AssignedLevel: q.AssignedLevel,
		}
		traj := enroute.MakeTrajectory(q.Waypoints, q.FlightType, q.ACType, q.CruiseAlt, q.FieldElev)
		if len(ec.Restrictions) > 0 {
			traj.ApplyRestrictions(ec.Restrictions, q.Route, q.DestAirport, attrs)
		}
		if res := enroute.DeriveCoordinationFix(ec.Coord, traj, attrs, q.FlightType, q.Route); res.OK {
			fix := fa.FixPairFixID(res.Fix)
			if q.FlightType == av.FlightTypeDeparture {
				exitFix = fix
			} else {
				entryFix = fix
			}
		}
	}

	pair := fa.FixPairConfiguration.Reassign(FixPairInput{
		Entry:           entryFix,
		Exit:            exitFix,
		FlightType:      q.FlightType,
		Level:           q.FixPairLevel,
		ACType:          q.ACType,
		ActiveRunways:   q.ActiveRunways,
		DepartureRunway: q.DepartureRunway,
	}, fa.TCPAssignmentClasses)
	tcp, ok := fa.FixPairConfiguration.AssignTCP(pair, q.FlightType, activePlan)
	return pair, tcp, ok
}

// applyFixPairAssignment runs the STARS fix-pair reassignment + assignment
// pipeline for the given flight plan. When the facility adapts a
// fix_pair_configuration, it records any derived pair on the flight plan
// (leaving the actual entry/exit fixes in place) and, on an assignment-table
// match, sets the inbound handoff controller to the owning TCP for the active
// plan; it returns true in that case. Facilities without a
// fix_pair_configuration are left untouched so the caller keeps its existing
// inbound-flow assignment. departureRunway is the runway a departure takes off
// from; it is empty for arrivals and overflights.
func (s *Sim) applyFixPairAssignment(nasFp *FlightPlan, departureRunway string) bool {
	cfg := s.State.FacilityAdaptation.FixPairConfiguration
	if cfg == nil {
		return false
	}
	in := FixPairInput{
		Entry:           nasFp.EntryFix,
		Exit:            nasFp.ExitFix,
		FlightType:      nasFp.TypeOfFlight,
		Level:           fixPairLevel(nasFp),
		VFR:             nasFp.Rules == av.FlightRulesVFR,
		OTP:             nasFp.AssignedAltitudeQualifier == OTPAltitude,
		ACType:          nasFp.AircraftType,
		ACID:            string(nasFp.ACID),
		ActiveRunways:   s.activeRunways(),
		DepartureRunway: departureRunway,
	}
	// Reassignment may substitute a derived pair; the flight plan keeps its
	// actual fixes and carries the substitutions separately.
	pair := cfg.Reassign(in, s.State.FacilityAdaptation.TCPAssignmentClasses)
	if pair.Entry != nasFp.EntryFix {
		nasFp.DerivedEntryFix = pair.Entry
	}
	if pair.Exit != nasFp.ExitFix {
		nasFp.DerivedExitFix = pair.Exit
	}
	row := cfg.assignmentRow(pair, nasFp.TypeOfFlight)
	if row == nil {
		return false
	}
	if row.RNAV && s.State.FacilityAdaptation.Datablocks.DisplayRNAVSymbol {
		nasFp.RNAV = true
	}
	tcp, ok := row.TCP[s.State.ConfigurationId]
	if !ok {
		tcp, ok = row.TCP["*"]
	}
	if !ok {
		return false
	}
	// The adaptation may name positions beyond what this scenario loads
	// (excess adaptation is tolerated); leave the caller's assignment in
	// place rather than handing off to a position that doesn't exist.
	if _, ok := s.ControlPositions[tcp]; !ok {
		if s.lg != nil {
			s.lg.Infof("fixpair: %s tcp %s not among loaded control positions; skipping", nasFp.ACID, tcp)
		}
		return false
	}
	s.setOwningPosition(nasFp, tcp)
	if s.lg != nil {
		s.lg.Infof("fixpair: %s type=%v pair=%s/%s plan=%q -> tcp=%s (tracking=%s handoff=%s)",
			nasFp.ACID, nasFp.TypeOfFlight, pair.Entry, pair.Exit, s.State.ConfigurationId,
			tcp, nasFp.TrackingController, nasFp.InboundHandoffController)
	}
	return true
}

// setOwningPosition stamps the initial owning position on a flight plan; shared
// by the fix-pair assignment and the scenario ownership override.
//
// Arrivals/overflights enter from center: the position is who the inbound track
// is handed to (InboundHandoffController), and the track stays owned by the
// entering controller until accepted. A departure originates locally and is
// owned by a local position from the start, so when it is owned by a human
// position that owner is set too — not just a downstream handoff target. Virtual
// (auto-release) departures keep their virtual owner and any explicit exit-route
// handoff controller; only a missing handoff target is filled in.
func (s *Sim) setOwningPosition(nasFp *FlightPlan, tcp TCP) {
	if nasFp.TypeOfFlight == av.FlightTypeDeparture {
		if s.isVirtualController(nasFp.TrackingController) {
			if nasFp.InboundHandoffController == "" {
				nasFp.InboundHandoffController = tcp
			}
			return
		}
		nasFp.TrackingController = tcp
		nasFp.OwningTCW = s.tcwForPosition(tcp)
	}
	nasFp.InboundHandoffController = tcp
}

// FixPairFixID returns the id a flight plan carries for a fix: flight plans
// hold 3-character fix ids, so a longer adapted significant point is replaced
// by its short name, which defaults to the first three characters of its
// name. Unadapted fixes are returned unchanged. (Exported for
// cmd/convertassignments, which derives the same ids statically.)
func (fa *FacilityAdaptation) FixPairFixID(fix string) string {
	if len(fix) <= 3 {
		return fix
	}
	if sp, ok := fa.SignificantPoints[fix]; ok {
		if sp.ShortName != "" {
			return sp.ShortName
		}
		return fix[:3]
	}
	return fix
}

// ResolveEndpoint reports whether a fix-pair endpoint id can match a flight
// plan's entry/exit fix at this facility. Flight plans carry 3-character fix
// ids, so an endpoint must be a significant point's name of at most 3
// characters, a significant point's short name (which defaults to the first
// three characters of a longer name), or an airport. "*" and "" are wildcards
// and always resolve.
func (fa *FacilityAdaptation) ResolveEndpoint(id string) bool {
	if id == "" || id == "*" {
		return true
	}
	// Significant point by name (the short-named case)...
	if _, ok := fa.SignificantPoints[id]; ok && len(id) <= 3 {
		return true
	}
	//... or by short name, explicit or defaulted (the longer-named case).
	for name, sp := range fa.SignificantPoints {
		if sp.ShortName == id || (sp.ShortName == "" && len(name) > 3 && name[:3] == id) {
			return true
		}
	}
	//... or an airport.
	_, ok := fa.Airports[id]
	return ok
}

// validate checks the fix-pair configuration against the facility's control
// positions, configurations, aircraft type classes, and adapted endpoints.
// Errors accumulate in e.
func (c *FixPairConfiguration) validate(fa *FacilityAdaptation, controlPositions map[TCP]*av.Controller, e *util.ErrorLogger) {
	if c == nil {
		return
	}
	e.Push("fix_pair_configuration")
	defer e.Pop()
	for plan := range c.Plans {
		if len(plan) > 3 {
			e.ErrorString("plan id %q must be at most 3 characters", plan)
		}
		// The active plan is the scenario-selected configuration id, so a plan
		// that isn't a configuration id could never be selected.
		if _, ok := fa.Configurations[plan]; !ok {
			e.ErrorString(`plan %q is not a configuration id in "configurations"`, plan)
		}
	}
	for i, r := range c.Reassignments {
		e.Push(fmt.Sprintf("fix_pair_reassignment[%d]", i))
		if ft := r.TypeOfFlight; ft != "" && ft != "*" && ft != "A" && ft != "P" && ft != "E" {
			e.ErrorString(`"type_of_flight" %q must be "A", "P", "E", or "*"`, ft)
		}
		if ac := r.ACType; ac != "" && ac != "*" {
			if _, ok := fa.TCPAssignmentClasses[ac]; !ok {
				e.ErrorString(`"ac_type" %q is not a class in "tcp_assignment_classes"`, ac)
			}
		}
		if spec := r.ActiveRunway; spec != "" && spec != "*" {
			airport, runway, ok := strings.Cut(spec, "/")
			if !ok {
				e.ErrorString(`"active_runway" %q must be given as "AIRPORT/RUNWAY"`, spec)
			} else if err := db.CheckAirport(`"active_runway"`, av.ICAOAirportCode(airport)); err != nil {
				e.Error(err)
			} else if !av.AirportHasRunway(db.Lookups{}, av.ICAOAirportCode(airport), av.RunwayID(runway)) {
				e.ErrorString(`"active_runway": runway %q is not a valid runway at %q`, runway, airport)
			}
		}
		// departure_runway matches the scenario's departure runway id
		// exactly, and those may carry suffixes ("15R.Props", "12R_17"), so
		// its format isn't checked.
		for _, ep := range []string{r.FpFixPair[0], r.FpFixPair[1], r.DerivedFixPair[0], r.DerivedFixPair[1]} {
			if !fa.ResolveEndpoint(ep) {
				e.ErrorString("fix %q is not an adapted significant point or airport", ep)
			}
		}
		e.Pop()
	}
	// Assignment rows, by bucket.
	buckets := []struct {
		name string
		rows []FixPairAssignmentRow
	}{
		{"arrival", c.Assignments.Arrival},
		{"departure", c.Assignments.Departure},
		{"overflight", c.Assignments.Overflight},
	}
	for _, b := range buckets {
		for i, row := range b.rows {
			e.Push(fmt.Sprintf("fix_pair_assignments.%s[%d]", b.name, i))
			if !fa.ResolveEndpoint(row.FixPair[0]) {
				e.ErrorString("entry %q is not an adapted significant point or airport", row.FixPair[0])
			}
			if !fa.ResolveEndpoint(row.FixPair[1]) {
				e.ErrorString("exit %q is not an adapted significant point or airport", row.FixPair[1])
			}
			if len(row.TCP) == 0 {
				e.ErrorString(`no "tcp" assignments given`)
			}
			expandPlanGroups(row.TCP, e)
			for plan, tcp := range row.TCP {
				if plan != "*" && len(c.Plans) > 0 {
					if _, ok := c.Plans[plan]; !ok {
						e.ErrorString(`tcp plan %q is not defined in "plans"`, plan)
					}
				}
				if _, ok := controlPositions[tcp]; !ok {
					e.ErrorString(`tcp %q (plan %q) is not in "control_positions"`, tcp, plan)
				}
			}
			e.Pop()
		}
	}
}

// expandPlanGroups rewrites "tcp" keys that name several plans at once
// ("FOO,BAR": "1A") into one entry per plan, so lookups by the active plan
// stay simple.
func expandPlanGroups(tcp map[string]TCP, e *util.ErrorLogger) {
	for key, pos := range tcp {
		if !strings.Contains(key, ",") {
			continue
		}
		delete(tcp, key)
		for plan := range strings.SplitSeq(key, ",") {
			plan = strings.TrimSpace(plan)
			if plan == "" {
				e.ErrorString(`empty plan in "tcp" key %q`, key)
				continue
			}
			if _, ok := tcp[plan]; ok {
				e.ErrorString(`plan %q appears in more than one "tcp" key`, plan)
				continue
			}
			tcp[plan] = pos
		}
	}
}
