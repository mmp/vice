// nav/harness_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	gomath "math"
	"os"
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"encoding/json"
)

func TestMain(m *testing.M) {
	db.InitDB()
	os.Exit(m.Run())
}

// writtenForTest renders a transmission, failing the test if one of its
// arguments can't be formatted; that would otherwise render as "" and fail the
// assertions below without saying why.
func writtenForTest(t *testing.T, rt *speech.RadioTransmission, r *rand.Rand) string {
	t.Helper()

	rd, err := rt.Render(r)
	if err != nil {
		t.Fatalf("%v", err)
	}
	return rd.Written
}

// FlightTest orchestrates a simulated flight with events and assertions.
type FlightTest struct {
	t              testing.TB
	nav            *Nav
	rules          av.FlightRules
	arrivalAirport av.ICAOAirportCode
	callsign       string
	simTime        Time
	maxTicks       int
	weather        func(float32) wx.Sample
	events         []flightEvent
	passed         []string // fixes passed so far
	tick           int
}

// flightEvent is a scheduled action or assertion.
type flightEvent struct {
	name    string
	trigger eventTrigger
	action  func(f *FlightTest)
	fired   bool
	active  bool // for betweenFixes: start fix has been passed
}

type eventTrigger struct {
	atFix        string // fire when this fix is passed
	beforeFix    string // fire every tick; fail if fix passed without it holding
	atTick       int    // fire at this tick number
	betweenStart string // fire every tick between start and end fixes
	betweenEnd   string
}

// ArrivalConfig configures a test arrival flight.
type ArrivalConfig struct {
	Waypoints        string // waypoint string ("PARCH CAMRN/a13000 ...")
	DepartureAirport av.ICAOAirportCode
	ArrivalAirport   av.ICAOAirportCode
	AircraftType     string  // e.g. "A320", "B738"
	InitialAltitude  float32 // starting altitude in feet
	InitialSpeed     float32 // starting IAS in knots
	AssignedAltitude float32 // 0 = none
	ClearedAltitude  float32 // 0 = none
	ClearedFloor     bool    // ClearedAltitude is also a descend via floor
	InitialHeading   float32 // 0 = compute from route, non-zero = start in heading mode
	OnSTAR           bool    // set OnSTAR flag on all waypoints
	OnSID            bool    // set OnSID flag on all waypoints
}

// NewArrivalFlight creates a FlightTest from an ArrivalConfig.
func NewArrivalFlight(t testing.TB, cfg ArrivalConfig) *FlightTest {
	t.Helper()

	arrAirport, ok := db.DB.Airports[cfg.ArrivalAirport]
	if !ok {
		t.Fatalf("unknown arrival airport %q", cfg.ArrivalAirport)
	}
	depAirport, ok := db.DB.Airports[cfg.DepartureAirport]
	if !ok {
		t.Fatalf("unknown departure airport %q", cfg.DepartureAirport)
	}

	nmPerLongitude := math.NMPerLongitudeAt(arrAirport.Location)
	magneticVariation, err := db.DB.MagneticGrid.Lookup(arrAirport.Location)
	if err != nil {
		t.Fatalf("magnetic grid lookup failed: %v", err)
	}

	wps := parseRoute(t, cfg.Waypoints, magneticVariation)
	for i := range wps {
		if cfg.OnSTAR {
			wps[i].SetOnSTAR(true)
		}
		if cfg.OnSID {
			wps[i].SetOnSID(true)
		}
	}

	perf, ok := db.DB.AircraftPerformance[cfg.AircraftType]
	if !ok {
		if alias, aok := db.DB.AircraftTypeAliases[cfg.AircraftType]; aok {
			perf, ok = db.DB.AircraftPerformance[alias]
		}
		if !ok {
			t.Fatalf("unknown aircraft type %q", cfg.AircraftType)
		}
	}

	// Deterministic randomness
	rng := rand.Make()
	rng.Seed(42)

	// Build waypoints with arrival airport at the end
	navWps := make([]av.Waypoint, len(wps)+1)
	copy(navWps, wps)
	navWps[len(wps)] = av.Waypoint{
		Fix:      string(cfg.ArrivalAirport),
		Location: arrAirport.Location,
	}

	// Compute initial heading from first to second waypoint
	var initialHeading math.MagneticHeading
	if cfg.InitialHeading != 0 {
		initialHeading = math.MagneticHeading(cfg.InitialHeading)
	} else if len(navWps) > 1 {
		trueHdg := math.Heading2LL(navWps[0].Location, navWps[1].Location)
		initialHeading = math.TrueToMagnetic(trueHdg, magneticVariation)
	}

	n := &Nav{
		Instructions: Instructions{
			FixAssignments: make(map[string]FixAssignment),
			Waypoints:      navWps,
		},
		Perf:          perf,
		FinalAltitude: cfg.InitialAltitude,
		Delays:        BriefPilotDelays,
		Rand:          rng,
		FlightState: FlightState{
			MagneticVariation:         magneticVariation,
			NmPerLongitude:            nmPerLongitude,
			Position:                  navWps[0].Location,
			Heading:                   initialHeading,
			Altitude:                  cfg.InitialAltitude,
			IAS:                       cfg.InitialSpeed,
			GS:                        cfg.InitialSpeed,
			DepartureAirportLocation:  depAirport.Location,
			DepartureAirportElevation: float32(depAirport.Elevation),
			ArrivalAirportLocation:    arrAirport.Location,
			ArrivalAirportElevation:   float32(arrAirport.Elevation),
			ArrivalAirport: av.Waypoint{
				Fix:      string(cfg.ArrivalAirport),
				Location: arrAirport.Location,
			},
		},
	}

	if cfg.AssignedAltitude > 0 {
		n.setAssignedAltitude(cfg.AssignedAltitude)
	}
	if cfg.ClearedAltitude > 0 {
		n.Altitude.Cleared = &ClearedAltitude{Altitude: cfg.ClearedAltitude, IsFloor: cfg.ClearedFloor}
	}
	if cfg.InitialHeading != 0 {
		hdg := math.MagneticHeading(cfg.InitialHeading)
		n.Heading.Assigned = &hdg
	}

	return &FlightTest{
		t:              t,
		nav:            n,
		rules:          av.FlightRulesIFR,
		arrivalAirport: cfg.ArrivalAirport,
		callsign:       "TEST001",
		simTime:        NewTime(time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)),
		maxTicks:       7200,
		weather:        func(alt float32) wx.Sample { return wx.MakeStandardSampleForAltitude(alt) },
	}
}

// AtFix fires action when the named fix is passed.
func (f *FlightTest) AtFix(fix string, action func(*FlightTest)) *FlightTest {
	f.events = append(f.events, flightEvent{
		name:    "atFix:" + fix,
		trigger: eventTrigger{atFix: fix},
		action:  action,
	})
	return f
}

// BeforeFix fires action every tick until the fix is passed.
// The check must hold continuously; the fix must eventually be passed.
func (f *FlightTest) BeforeFix(fix string, check func(*FlightTest)) *FlightTest {
	f.events = append(f.events, flightEvent{
		name:    "beforeFix:" + fix,
		trigger: eventTrigger{beforeFix: fix},
		action:  check,
	})
	return f
}

// AfterTicks fires action at the given tick count.
func (f *FlightTest) AfterTicks(n int, action func(*FlightTest)) *FlightTest {
	f.events = append(f.events, flightEvent{
		name:    "afterTicks",
		trigger: eventTrigger{atTick: n},
		action:  action,
	})
	return f
}

// BetweenFixes fires check every tick after fixA is passed and before fixB
// is passed. Useful for asserting behavior over a leg of the route.
func (f *FlightTest) BetweenFixes(fixA, fixB string, check func(*FlightTest)) *FlightTest {
	f.events = append(f.events, flightEvent{
		name:    "betweenFixes:" + fixA + "-" + fixB,
		trigger: eventTrigger{betweenStart: fixA, betweenEnd: fixB},
		action:  check,
	})
	return f
}

// Run executes the simulation loop.
func (f *FlightTest) Run() {
	f.t.Helper()

	for f.tick = 0; f.tick < f.maxTicks; f.tick++ {
		wxs := f.weather(f.nav.FlightState.Altitude)
		passedWp := f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false).PassedWaypoint

		if passedWp != nil {
			f.passed = append(f.passed, passedWp.Fix)
			f.fireAtFixEvents(passedWp.Fix)
			f.resolveBeforeFixEvents(passedWp.Fix)
			f.activateBetweenFixesEvents(passedWp.Fix)
			f.resolveBetweenFixesEvents(passedWp.Fix)
		}

		f.fireBeforeFixEvents()
		f.fireBetweenFixesEvents()
		f.fireAtTickEvents()

		// Advance simulation time by 1 second per tick
		f.simTime = f.simTime.Add(time.Second)

		// Stop when all events have fired
		if f.allEventsFired() {
			return
		}

		// Stop if aircraft has descended to near airport elevation
		if f.nav.FlightState.Altitude <= f.nav.FlightState.ArrivalAirportElevation+100 {
			break
		}
	}

	// Verify all fix-triggered events actually fired
	for _, e := range f.events {
		if !e.fired {
			if e.trigger.atFix != "" {
				f.t.Errorf("fix %q was never reached (passed: %v)", e.trigger.atFix, f.passed)
			}
			if e.trigger.beforeFix != "" {
				f.t.Errorf("fix %q was never reached, beforeFix check never ran (passed: %v)", e.trigger.beforeFix, f.passed)
			}
			if e.trigger.betweenEnd != "" {
				f.t.Errorf("fix %q was never reached for betweenFixes check (passed: %v)", e.trigger.betweenEnd, f.passed)
			}
		}
	}
}

// Nav returns the flight's Nav, for tests outside the package.
func (f *FlightTest) Nav() *Nav { return f.nav }

// SimTime returns the flight's current time.
func (f *FlightTest) SimTime() Time { return f.simTime }

// Step advances the simulation n ticks without running the test's events,
// for tests that issue commands in response to the aircraft's state.
func (f *FlightTest) Step(n int) {
	for range n {
		wxs := f.weather(f.nav.FlightState.Altitude)
		f.nav.UpdateWithWeather(f.callsign, wxs, nil, f.rules, f.simTime, false)
		f.simTime = f.simTime.Add(time.Second)
		f.tick++
	}
}

// StepUntil steps the simulation until done returns true, failing the test
// if that takes more than 15 minutes of simulated time.
func (f *FlightTest) StepUntil(what string, done func() bool) {
	f.t.Helper()
	for range 900 {
		if done() {
			return
		}
		f.Step(1)
	}
	f.t.Fatalf("aircraft never %s", what)
}

func (f *FlightTest) fireAtFixEvents(fix string) {
	for i := range f.events {
		if f.events[i].trigger.atFix == fix && !f.events[i].fired {
			f.events[i].action(f)
			f.events[i].fired = true
		}
	}
}

func (f *FlightTest) resolveBeforeFixEvents(fix string) {
	for i := range f.events {
		if f.events[i].trigger.beforeFix == fix {
			f.events[i].fired = true
		}
	}
}

func (f *FlightTest) fireBeforeFixEvents() {
	for i := range f.events {
		e := &f.events[i]
		if e.trigger.beforeFix != "" && !e.fired {
			e.action(f)
		}
	}
}

func (f *FlightTest) fireAtTickEvents() {
	for i := range f.events {
		e := &f.events[i]
		if e.trigger.atTick > 0 && f.tick == e.trigger.atTick && !e.fired {
			e.action(f)
			e.fired = true
		}
	}
}

func (f *FlightTest) activateBetweenFixesEvents(fix string) {
	for i := range f.events {
		if f.events[i].trigger.betweenStart == fix {
			f.events[i].active = true
		}
	}
}

func (f *FlightTest) resolveBetweenFixesEvents(fix string) {
	for i := range f.events {
		if f.events[i].trigger.betweenEnd == fix && f.events[i].active {
			f.events[i].fired = true
		}
	}
}

func (f *FlightTest) fireBetweenFixesEvents() {
	for i := range f.events {
		e := &f.events[i]
		if e.trigger.betweenStart != "" && e.active && !e.fired {
			e.action(f)
		}
	}
}

func (f *FlightTest) allEventsFired() bool {
	return !slices.ContainsFunc(f.events, func(e flightEvent) bool { return !e.fired })
}

// Assertion helpers

func (f *FlightTest) AssertAltitudeBelow(alt float32) {
	f.t.Helper()
	if f.nav.FlightState.Altitude > alt {
		f.t.Errorf("tick %d: altitude %.0f exceeds %.0f", f.tick, f.nav.FlightState.Altitude, alt)
	}
}

func (f *FlightTest) AssertAltitudeNear(alt, tolerance float32) {
	f.t.Helper()
	if f.nav.FlightState.Altitude < alt-tolerance || f.nav.FlightState.Altitude > alt+tolerance {
		f.t.Errorf("tick %d: altitude %.0f not within %.0f of %.0f",
			f.tick, f.nav.FlightState.Altitude, tolerance, alt)
	}
}

func (f *FlightTest) AssertAltitudeAbove(alt float32) {
	f.t.Helper()
	if f.nav.FlightState.Altitude < alt {
		f.t.Errorf("tick %d: altitude %.0f below %.0f", f.tick, f.nav.FlightState.Altitude, alt)
	}
}

func (f *FlightTest) AssertDescending() {
	f.t.Helper()
	if f.nav.FlightState.AltitudeRate >= 0 {
		f.t.Errorf("tick %d: expected descending but altitude rate is %.0f", f.tick, f.nav.FlightState.AltitudeRate)
	}
}

func (f *FlightTest) AssertSpeedBelow(spd float32) {
	f.t.Helper()
	if f.nav.FlightState.IAS > spd {
		f.t.Errorf("tick %d: IAS %.0f exceeds %.0f", f.tick, f.nav.FlightState.IAS, spd)
	}
}

func (f *FlightTest) AssertSpeedAbove(spd float32) {
	f.t.Helper()
	if f.nav.FlightState.IAS < spd {
		f.t.Errorf("tick %d: IAS %.0f below %.0f", f.tick, f.nav.FlightState.IAS, spd)
	}
}

func (f *FlightTest) AssertSpeedNear(spd, tolerance float32) {
	f.t.Helper()
	if f.nav.FlightState.IAS < spd-tolerance || f.nav.FlightState.IAS > spd+tolerance {
		f.t.Errorf("tick %d: IAS %.0f not within %.0f of %.0f",
			f.tick, f.nav.FlightState.IAS, tolerance, spd)
	}
}

func (f *FlightTest) AssertHeadingNear(hdg float32, tolerance float32) {
	f.t.Helper()
	diff := math.HeadingDifference(f.nav.FlightState.Heading, math.MagneticHeading(hdg))
	if diff > tolerance {
		f.t.Errorf("tick %d: heading %.0f not within %.0f of %.0f",
			f.tick, float32(f.nav.FlightState.Heading), tolerance, hdg)
	}
}

func (f *FlightTest) AssertClimbing() {
	f.t.Helper()
	if f.nav.FlightState.AltitudeRate <= 0 {
		f.t.Errorf("tick %d: expected climbing but altitude rate is %.0f", f.tick, f.nav.FlightState.AltitudeRate)
	}
}

func (f *FlightTest) AssertLevelFlight() {
	f.t.Helper()
	if math.Abs(f.nav.FlightState.AltitudeRate) > 50 {
		f.t.Errorf("tick %d: expected level flight but altitude rate is %.0f", f.tick, f.nav.FlightState.AltitudeRate)
	}
}

func (f *FlightTest) AssertNotDescending() {
	f.t.Helper()
	if f.nav.FlightState.AltitudeRate < -50 {
		f.t.Errorf("tick %d: expected not descending but altitude rate is %.0f", f.tick, f.nav.FlightState.AltitudeRate)
	}
}

// AssertOnFinalApproachCourse checks that the aircraft is within the given
// tolerance (in nm) of its approach's final approach course.
func (f *FlightTest) AssertOnFinalApproachCourse(toleranceNM float32) {
	f.t.Helper()
	fs := &f.nav.FlightState
	line := f.nav.Approach.Assigned.FinalApproachCourseLine(fs.NmPerLongitude, fs.MagneticVariation)
	if !f.nav.onCourseLine(line, toleranceNM) {
		f.t.Errorf("tick %d: aircraft is more than %.1fnm from the final approach course", f.tick, toleranceNM)
	}
}

// SignedCenterlineDistance returns the signed perpendicular distance (in nm)
// from the aircraft to the approach extended centerline. Positive values
// are to one side, negative to the other (consistent with
// math.SignedPointLineDistance). Requires an approach to be assigned.
func (f *FlightTest) SignedCenterlineDistance() float32 {
	f.t.Helper()
	ap := f.nav.Approach.Assigned
	if ap == nil {
		f.t.Fatalf("tick %d: SignedCenterlineDistance called with no approach assigned", f.tick)
	}
	nmPerLong := f.nav.FlightState.NmPerLongitude
	magVar := f.nav.FlightState.MagneticVariation
	cl := ap.FinalApproachCourseLine(nmPerLong, magVar)
	acftNM := math.LL2NM(f.nav.FlightState.Position, nmPerLong)
	cl0NM := math.LL2NM(cl[0], nmPerLong)
	cl1NM := math.LL2NM(cl[1], nmPerLong)
	return math.SignedPointLineDistance(acftNM, cl0NM, cl1NM)
}

// AssertUnable checks that the given CommandIntent is an UnableIntent.
func AssertUnable(t *testing.T, intent speech.CommandIntent) {
	t.Helper()
	if _, ok := intent.(speech.UnableIntent); !ok {
		t.Errorf("expected UnableIntent, got %T: %v", intent, intent)
	}
}

// Command helpers

func (f *FlightTest) AssignAltitude(alt float32) {
	f.t.Helper()
	f.nav.AssignAltitude(alt, false, f.simTime, 0)
}

// temp returns the temperature at the aircraft's current altitude.
func (f *FlightTest) temp() av.Temperature {
	return f.weather(f.nav.FlightState.Altitude).Temperature()
}

func (f *FlightTest) AssignSpeed(spd float32) {
	f.t.Helper()
	sr := av.MakeAtSpeedRestriction(spd)
	f.nav.AssignSpeed(&sr, false, f.temp())
}

// AssignMach assigns a Mach number given in compact form: "M78", "M78+",
// or "M78-".
func (f *FlightTest) AssignMach(mach string) speech.CommandIntent {
	f.t.Helper()
	sr, err := av.ParseSpeedRestriction(mach)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.nav.AssignSpeed(sr, false, f.temp())
}

// AssignSpeedAfterAltitude issues "then reduce speed to spd", to be complied
// with after reaching the assigned altitude.
func (f *FlightTest) AssignSpeedAfterAltitude(spd float32) {
	f.t.Helper()
	sr := av.MakeAtSpeedRestriction(spd)
	f.nav.AssignSpeed(&sr, true, f.temp())
}

func (f *FlightTest) ExpectApproach(id string) {
	f.t.Helper()
	f.expectApproachAt(f.makeAirport(), id, nil)
}

func (f *FlightTest) ExpectVisualApproach(runway av.RunwayID) speech.CommandIntent {
	f.t.Helper()
	return f.expectApproachAt(f.makeAirport(), "_VIS"+string(runway), nil)
}

// expectApproachAt resolves the approach at the airport as the sim does
// before telling the pilot to expect it.
func (f *FlightTest) expectApproachAt(airport *av.Airport, id string,
	runwayWaypoints map[av.RunwayID]av.WaypointArray) speech.CommandIntent {
	f.t.Helper()
	ea, unable := f.nav.ResolveApproach(airport, id)
	if unable != nil {
		return unable
	}
	return f.nav.ExpectApproach(id, ea, runwayWaypoints)
}

func (f *FlightTest) ClearedVisualApproach(runway av.RunwayID) speech.CommandIntent {
	f.t.Helper()
	return f.nav.ClearedApproach("_VIS"+string(runway), nil, f.simTime, 0, false, "")
}

// makeAirport constructs an *av.Airport from the db.Airport in db.DB,
// initializing its approaches' waypoints as Airport.Finalize does.
func (f *FlightTest) makeAirport() *av.Airport {
	icao := f.arrivalAirport
	faa, ok := db.DB.Airports[icao]
	if !ok {
		f.t.Fatalf("unknown airport %q", icao)
	}

	nmPerLong := f.nav.FlightState.NmPerLongitude
	magVar := f.nav.FlightState.MagneticVariation
	e := &util.ErrorLogger{}

	approaches := make(map[string]*av.Approach)
	for name, appr := range faa.Approaches {
		a := appr
		// Deep-copy waypoint slices so we don't mutate the database.
		a.Waypoints = make([]av.WaypointArray, len(appr.Waypoints))
		for i, route := range appr.Waypoints {
			a.Waypoints[i] = route.Clone()
		}

		if _, ok := av.LookupRunway(db.Lookups{}, icao, a.Runway); ok {
			a.InitializeWaypoints(icao, db.Lookups{}, nmPerLong, magVar, e)
		} else {
			// A circling approach serves no particular runway, so its
			// routes don't end at a threshold.
			for i := range a.Waypoints {
				a.Waypoints[i] = a.Waypoints[i].InitializeLocations(dbLocator{}, nmPerLong, magVar, true, e)
				for j := range a.Waypoints[i] {
					a.Waypoints[i][j].SetOnApproach(true)
				}
			}
		}

		approaches[name] = &a
	}
	return &av.Airport{
		Location:   faa.Location,
		Approaches: approaches,
	}
}

func (f *FlightTest) ClearedApproach(id string) {
	f.t.Helper()
	f.nav.ClearedApproach(id, nil, f.simTime, 0, false, "")
}

func (f *FlightTest) ClearedStraightInApproach(id string) {
	f.t.Helper()
	f.nav.ClearedApproach(id, nil, f.simTime, 0, true, "")
}

// ClearedApproachAtPassedFix issues the clearance a /clearapp route action at
// fix calls for, as the sim does after nav has dropped the fix from the route.
func (f *FlightTest) ClearedApproachAtPassedFix(id, fix string) speech.CommandIntent {
	f.t.Helper()
	return f.nav.ClearedApproach(id, nil, f.simTime, 0, false, fix)
}

func (f *FlightTest) AssignHeading(hdg int, turn av.TurnDirection) {
	f.t.Helper()
	f.nav.AssignHeading(math.MagneticHeading(hdg), turn, f.simTime, 0)
}

func (f *FlightTest) DirectFix(fix string) {
	f.t.Helper()
	f.nav.DirectFix(fix, av.TurnClosest, f.simTime, 0)
}

func (f *FlightTest) DirectFixWithTurn(fix string, turn av.TurnDirection) {
	f.t.Helper()
	f.nav.DirectFix(fix, turn, f.simTime, 0)
}

func (f *FlightTest) ExpediteDescent() {
	f.t.Helper()
	f.nav.ExpediteDescent()
}

func (f *FlightTest) ExpediteDescentThrough(alt float32) {
	f.t.Helper()
	f.nav.ExpediteDescentThrough(alt)
}

func (f *FlightTest) GoodRateDescent() {
	f.t.Helper()
	f.nav.GoodRateDescent()
}

func (f *FlightTest) DescendViaSTAR() {
	f.t.Helper()
	f.nav.DescendViaSTAR("", nil, nil, f.simTime, 0)
}

func (f *FlightTest) DescendViaSTARExcept(alt float32) {
	f.t.Helper()
	f.nav.DescendViaSTAR("", &alt, nil, f.simTime, 0)
}

func (f *FlightTest) ClimbViaSID() {
	f.t.Helper()
	f.nav.ClimbViaSID("", nil, f.simTime, 0)
}

func (f *FlightTest) ClimbViaSIDExcept(alt float32) {
	f.t.Helper()
	f.nav.ClimbViaSID("", &alt, f.simTime, 0)
}

func (f *FlightTest) AfterFixSpeed(fix string, spd float32) {
	f.t.Helper()
	sr := av.MakeAtSpeedRestriction(spd)
	f.nav.AfterFixSpeed(fix, &sr)
}

func (f *FlightTest) AfterFixAltitude(fix string, alt float32) {
	f.t.Helper()
	f.nav.AfterFixAltitude(fix, alt)
}

func (f *FlightTest) CompoundSpeed(segments []speech.CompoundSpeedSegment) {
	f.t.Helper()
	f.nav.AssignCompoundSpeed(segments, f.temp())
}

func (f *FlightTest) AtFixCleared(fix, approach string, straightIn bool) speech.CommandIntent {
	f.t.Helper()
	return f.nav.AtFixCleared(fix, approach, straightIn)
}

func (f *FlightTest) AtFixIntercept(fix string) speech.CommandIntent {
	f.t.Helper()
	return f.nav.AtFixIntercept(fix)
}

func (f *FlightTest) InterceptRadial(fix string, radial int, outbound bool) speech.CommandIntent {
	f.t.Helper()
	return f.nav.InterceptRadial(fix, math.MagneticHeading(radial), outbound, f.simTime, 0)
}

func (f *FlightTest) InterceptApproach() speech.CommandIntent {
	f.t.Helper()
	return f.nav.InterceptApproach("")
}

// SetWind configures a constant wind from the given direction (degrees true)
// at the given speed (knots). The wind is overlaid on standard atmosphere.
func (f *FlightTest) SetWind(fromDir, speedKts float32) *FlightTest {
	f.weather = func(alt float32) wx.Sample {
		std := wx.MakeStandardSampleForAltitude(alt)
		// Convert meteorological "from" direction and speed in knots to a
		// velocity vector in nm/s. Wind blows FROM fromDir, so the velocity
		// vector points in the opposite direction.
		toDir := fromDir + 180
		rad := float32(gomath.Pi) * toDir / 180
		speedNmPerSec := speedKts / 3600
		windVec := [2]float32{
			speedNmPerSec * float32(gomath.Sin(float64(rad))),
			speedNmPerSec * float32(gomath.Cos(float64(rad))),
		}
		return wx.MakeSample(windVec, std.Temperature().Celsius(), std.Dewpoint().Celsius(), std.Pressure())
	}
	return f
}

// dbLocator implements av.Locator using the static aviation database.
type dbLocator struct{}

func (dbLocator) Locate(fix string) (math.Point2LL, bool) {
	if p, ok := db.DB.LookupWaypoint(fix); ok {
		return p, true
	}
	if p, err := math.ParseLatLong([]byte(fix)); err == nil {
		return p, true
	}
	return math.Point2LL{}, false
}

func (dbLocator) Airways(name string) ([]av.Airway, bool) {
	aw, ok := db.DB.Airways[name]
	return aw, ok
}

func (dbLocator) Declination(fix string) (float32, bool) { return db.DB.Declination(fix) }

// parseRoute parses a waypoint string using the scenario JSON format and
// resolves fix locations from db.DB; radials of fixes without a station are
// referenced to magneticVariation. Requires db.DB to be initialized.
func parseRoute(t testing.TB, s string, magneticVariation float32) av.WaypointArray {
	t.Helper()
	var wps av.WaypointArray
	// WaypointArray.UnmarshalJSON expects a JSON-encoded string
	jsonStr, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("failed to marshal waypoint string: %v", err)
	}
	if err := json.Unmarshal(jsonStr, &wps); err != nil {
		t.Fatalf("failed to parse waypoints %q: %v", s, err)
	}
	if len(wps) == 0 {
		t.Fatalf("no waypoints parsed from %q", s)
	}
	// Resolve fix names to coordinates
	e := &util.ErrorLogger{}
	wps = wps.InitializeLocations(dbLocator{}, 0, magneticVariation, false, e)
	if e.HaveErrors() {
		t.Fatalf("failed to resolve waypoint locations: %s", e.String())
	}
	return wps
}

// ApproachGeometry holds the essential geometric properties of an approach,
// allowing tests to compute positions relative to the threshold or FAF.
type ApproachGeometry struct {
	Threshold         math.Point2LL
	NmPerLongitude    float32
	MagneticVariation float32
	RunwayHeading     math.TrueHeading
	FAFLocation       math.Point2LL
}

// LookupApproachGeometry resolves the named approach from the aviation
// database, initializes its waypoint locations, and returns the geometry.
func LookupApproachGeometry(t testing.TB, airport av.ICAOAirportCode, approachID string) ApproachGeometry {
	t.Helper()

	faa, ok := db.DB.Airports[airport]
	if !ok {
		t.Fatalf("unknown airport %q", airport)
	}

	appr, ok := faa.Approaches[approachID]
	if !ok {
		t.Fatalf("unknown approach %q at %s", approachID, airport)
	}

	nmPerLong := math.NMPerLongitudeAt(faa.Location)
	magVar, err := db.DB.MagneticGrid.Lookup(faa.Location)
	if err != nil {
		t.Fatalf("magnetic grid lookup failed: %v", err)
	}

	// Deep-copy and initialize waypoint locations.
	a := appr
	a.Waypoints = make([]av.WaypointArray, len(appr.Waypoints))
	e := &util.ErrorLogger{}
	for i, route := range appr.Waypoints {
		a.Waypoints[i] = route.Clone()
		a.Waypoints[i] = a.Waypoints[i].InitializeLocations(dbLocator{}, nmPerLong, magVar, true, e)
	}
	if e.HaveErrors() {
		t.Fatalf("failed to resolve approach waypoint locations: %s", e.String())
	}

	// Set threshold from runway data.
	rwy, ok := av.LookupRunway(db.Lookups{}, airport, a.Runway)
	if !ok {
		t.Fatalf("unknown runway %q at %s", a.Runway, airport)
	}
	a.Threshold = rwy.Threshold
	if opp, ok := av.LookupOppositeRunway(db.Lookups{}, airport, a.Runway); ok {
		a.OppositeThreshold = opp.Threshold
	}

	rwyHdg := a.RunwayHeading()

	// Find FAF location.
	var fafLoc math.Point2LL
	if wps, idx := a.FAFSegment(magVar); wps != nil {
		fafLoc = wps[idx].Location
	}

	return ApproachGeometry{
		Threshold:         a.Threshold,
		NmPerLongitude:    nmPerLong,
		MagneticVariation: magVar,
		RunwayHeading:     rwyHdg,
		FAFLocation:       fafLoc,
	}
}

// ThresholdOffset returns a position at distNM along the outbound course
// from the threshold, offset laterally by lateralNM. Positive lateral =
// right of outbound, negative = left of outbound.
func (g ApproachGeometry) ThresholdOffset(distNM, lateralNM float32) math.Point2LL {
	outbound := math.OppositeHeading(g.RunwayHeading)
	onCourse := math.Offset2LL(g.Threshold, outbound, distNM)
	if lateralNM == 0 {
		return onCourse
	}
	perpRight := math.OffsetHeading(outbound, 90)
	return math.Offset2LL(onCourse, perpRight, lateralNM)
}

// FAFOffset returns a position at distNM along the outbound course from
// the FAF, offset laterally by lateralNM. Positive lateral = right of
// outbound, negative = left of outbound.
func (g ApproachGeometry) FAFOffset(distNM, lateralNM float32) math.Point2LL {
	outbound := math.OppositeHeading(g.RunwayHeading)
	onCourse := math.Offset2LL(g.FAFLocation, outbound, distNM)
	if lateralNM == 0 {
		return onCourse
	}
	perpRight := math.OffsetHeading(outbound, 90)
	return math.Offset2LL(onCourse, perpRight, lateralNM)
}

// setupClearedVisual returns a FlightTest positioned on a simple straight-in
// visual approach to the given runway at KJFK, with the approach already
// cleared. The route is intercept (10nm) → 3nm final → threshold.
func setupClearedVisual(t *testing.T, runway av.RunwayID) *FlightTest {
	t.Helper()
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "SAJUL DETGY",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  4000,
		InitialSpeed:     200,
	})

	rwy, ok := av.LookupRunway(db.Lookups{}, "KJFK", runway)
	if !ok {
		t.Fatalf("unknown runway KJFK/%s", runway)
	}

	magVar := f.nav.FlightState.MagneticVariation
	rwyTrue := math.MagneticToTrue(rwy.Heading, magVar)
	reciprocal := math.TrueHeading(math.NormalizeHeading(float32(rwyTrue) + 180))

	offset := func(dist float32) math.Point2LL {
		return math.Offset2LL(rwy.Threshold, reciprocal, dist)
	}

	f.nav.FlightState.Position = offset(12)
	f.nav.FlightState.Heading = math.TrueToMagnetic(rwyTrue, magVar)

	intercept := av.Waypoint{Fix: "_" + string(runway) + "_INTERCEPT", Location: offset(10)}
	intercept.SetOnApproach(true)

	final3 := av.Waypoint{Fix: "_" + string(runway) + "_3NM_FINAL", Location: offset(3)}
	final3.SetOnApproach(true)
	final3.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(rwy.Elevation) + 900))

	threshold := av.Waypoint{Fix: "_" + string(runway) + "_THRESHOLD", Location: rwy.Threshold}
	threshold.SetOnApproach(true)
	threshold.MergeActions(av.WaypointActions{Land: true})
	threshold.SetFlyOver(true)
	threshold.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(float32(rwy.Elevation + rwy.ThresholdCrossingHeight)))

	f.nav.Waypoints = []av.Waypoint{intercept, final3, threshold, f.nav.FlightState.ArrivalAirport}

	f.nav.Approach.Assigned = &av.Approach{
		Id:        "VIS" + string(runway),
		FullName:  "Visual Approach Runway " + string(runway),
		Type:      av.VisualApproach,
		Runway:    runway,
		Threshold: rwy.Threshold,
	}
	f.nav.Approach.AssignedId = "VIS" + string(runway)
	f.nav.Approach.Cleared = true

	return f
}

func assertNotUnable(t *testing.T, intent speech.CommandIntent) {
	t.Helper()
	if intent == nil {
		t.Fatal("no intent returned")
	} else if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unable: %v", intent)
	}
}

func waypointFixes(wps []av.Waypoint) []string {
	fixes := make([]string, len(wps))
	for i, wp := range wps {
		fixes[i] = wp.Fix
	}
	return fixes
}

// interceptTestNav returns a Nav at pos, in nm with no magnetic variation,
// flying its assigned heading hdg and expecting ap, for tests of the course
// the heading joins.
func interceptTestNav(pos [2]float32, hdg math.MagneticHeading, ap *av.Approach) *Nav {
	nmPerLong := float32(60)
	return &Nav{
		Instructions: Instructions{
			Heading:  Heading{Assigned: &hdg},
			Approach: Approach{AssignedId: ap.Id, Assigned: ap},
		},
		FlightState: FlightState{
			Position:       math.NM2LL(pos, nmPerLong),
			Heading:        hdg,
			Altitude:       3000,
			IAS:            180,
			NmPerLongitude: nmPerLong,
			ArrivalAirport: av.Waypoint{Fix: "KTEST"},
		},
		Perf: db.DB.AircraftPerformance["A320"],
	}
}

func stdWx(n *Nav) wx.Sample {
	return wx.MakeStandardSampleForAltitude(n.FlightState.Altitude)
}

func navRouteFixes(n *Nav) []string {
	return util.MapSlice(n.Waypoints, func(wp av.Waypoint) string { return wp.Fix })
}

// routeFixes returns the fix names remaining in the aircraft's route.
func routeFixes(f *FlightTest) []string {
	fixes := make([]string, len(f.nav.Waypoints))
	for i, wp := range f.nav.Waypoints {
		fixes[i] = wp.Fix
	}
	return fixes
}

// TestThresholdOffset verifies that ThresholdOffset places points at the
// correct distance and lateral offset from the runway threshold.
func TestThresholdOffset(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I22L")

	// On centerline: distance from threshold should match distNM.
	for _, dist := range []float32{1, 5, 10, 20} {
		pos := apg.ThresholdOffset(dist, 0)
		got := math.NMDistance2LLFast(apg.Threshold, pos, apg.NmPerLongitude)
		if gomath.Abs(float64(got-dist)) > 0.05 {
			t.Errorf("ThresholdOffset(%.0f, 0): distance from threshold = %.3f nm, want ~%.0f",
				dist, got, dist)
		}
	}

	// On centerline: point should lie on the extended centerline.
	for _, dist := range []float32{5, 10} {
		pos := apg.ThresholdOffset(dist, 0)
		posNM := math.LL2NM(pos, apg.NmPerLongitude)
		threshNM := math.LL2NM(apg.Threshold, apg.NmPerLongitude)
		// Use a second point on the centerline for the line.
		pos2 := apg.ThresholdOffset(dist+1, 0)
		pos2NM := math.LL2NM(pos2, apg.NmPerLongitude)
		deviation := math.PointLineDistance(posNM, threshNM, pos2NM)
		if deviation > 0.001 {
			t.Errorf("ThresholdOffset(%.0f, 0): %.4f nm off centerline", dist, deviation)
		}
	}

	// Lateral offset: distance from the on-course point should match |lateralNM|.
	for _, tc := range []struct {
		dist, lateral float32
	}{
		{10, 2},
		{10, -2},
		{5, 0.5},
		{5, -0.5},
	} {
		onCourse := apg.ThresholdOffset(tc.dist, 0)
		offset := apg.ThresholdOffset(tc.dist, tc.lateral)
		lateralDist := math.NMDistance2LLFast(onCourse, offset, apg.NmPerLongitude)
		want := float32(gomath.Abs(float64(tc.lateral)))
		if gomath.Abs(float64(lateralDist-want)) > 0.05 {
			t.Errorf("ThresholdOffset(%.0f, %.1f): lateral distance = %.3f nm, want ~%.1f",
				tc.dist, tc.lateral, lateralDist, want)
		}
	}

	// Sign convention: negative lateral = left of outbound.
	// For KJFK 22L (runway heading ~224° true, outbound ~044°),
	// left of outbound points roughly NW, right points SE.
	left := apg.ThresholdOffset(10, -1)
	right := apg.ThresholdOffset(10, 1)
	onCourse := apg.ThresholdOffset(10, 0)

	// Left and right should be on opposite sides of the centerline.
	leftNM := math.LL2NM(left, apg.NmPerLongitude)
	rightNM := math.LL2NM(right, apg.NmPerLongitude)
	courseNM := math.LL2NM(onCourse, apg.NmPerLongitude)
	threshNM := math.LL2NM(apg.Threshold, apg.NmPerLongitude)
	sdLeft := math.SignedPointLineDistance(leftNM, threshNM, courseNM)
	sdRight := math.SignedPointLineDistance(rightNM, threshNM, courseNM)
	if math.Sign(sdLeft) == math.Sign(sdRight) {
		t.Errorf("left (sd=%.3f) and right (sd=%.3f) should be on opposite sides of centerline",
			sdLeft, sdRight)
	}

	// Perpendicularity: the on-course → offset vector should be ~90° from the course.
	outbound := math.OppositeHeading(apg.RunwayHeading)
	offsetHdg := math.Heading2LL(onCourse, right)
	angleDiff := math.HeadingDifference(outbound, offsetHdg)
	if gomath.Abs(float64(angleDiff)-90) > 1 {
		t.Errorf("offset direction %.1f° differs from course %.1f° by %.1f° (want ~90°)",
			float32(offsetHdg), float32(outbound), angleDiff)
	}
}

// TestFAFOffset verifies that FAFOffset places points at the correct
// distance and lateral offset from the FAF.
func TestFAFOffset(t *testing.T) {
	apg := LookupApproachGeometry(t, "KJFK", "I22L")

	// On centerline: distance from FAF should match distNM.
	for _, dist := range []float32{1, 3, 5} {
		pos := apg.FAFOffset(dist, 0)
		got := math.NMDistance2LLFast(apg.FAFLocation, pos, apg.NmPerLongitude)
		if gomath.Abs(float64(got-dist)) > 0.05 {
			t.Errorf("FAFOffset(%.0f, 0): distance from FAF = %.3f nm, want ~%.0f",
				dist, got, dist)
		}
	}

	// Lateral offset magnitude.
	for _, tc := range []struct {
		dist, lateral float32
	}{
		{1, 0.3},
		{1, -0.3},
		{3, 1},
	} {
		onCourse := apg.FAFOffset(tc.dist, 0)
		offset := apg.FAFOffset(tc.dist, tc.lateral)
		lateralDist := math.NMDistance2LLFast(onCourse, offset, apg.NmPerLongitude)
		want := float32(gomath.Abs(float64(tc.lateral)))
		if gomath.Abs(float64(lateralDist-want)) > 0.05 {
			t.Errorf("FAFOffset(%.0f, %.1f): lateral distance = %.3f nm, want ~%.1f",
				tc.dist, tc.lateral, lateralDist, want)
		}
	}

	// FAFOffset should use the same course as ThresholdOffset (outbound heading).
	// A point at FAFOffset(0, 0) should be at the FAF location.
	atFAF := apg.FAFOffset(0, 0)
	fafDist := math.NMDistance2LLFast(apg.FAFLocation, atFAF, apg.NmPerLongitude)
	if fafDist > 0.01 {
		t.Errorf("FAFOffset(0, 0) is %.4f nm from FAF, want ~0", fafDist)
	}

	// FAF should lie on the extended centerline (same outbound course as threshold).
	fafNM := math.LL2NM(apg.FAFLocation, apg.NmPerLongitude)
	threshNM := math.LL2NM(apg.Threshold, apg.NmPerLongitude)
	farNM := math.LL2NM(apg.ThresholdOffset(20, 0), apg.NmPerLongitude)
	fafDeviation := math.PointLineDistance(fafNM, threshNM, farNM)
	if fafDeviation > 0.1 {
		t.Errorf("FAF is %.3f nm off extended centerline (want <0.1)", fafDeviation)
	}
}
