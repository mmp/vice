// sim/aircraft_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
)

// 1 degree of latitude is ~60 NM, so waypoints are placed along the meridian
// at known distances from (0, 0).
func wp(fix string, latDeg float32) av.Waypoint {
	return av.Waypoint{Fix: fix, Location: math.Point2LL{0, latDeg}}
}

// The aircraft sits at (0, 0), thousands of miles from both KJFK and KBOS,
// so neither airport appears in these fixes; see
// TestGetSTTFixes_AirportsOnlyWhenNear.
func makeAircraftForSTTFixes(wps []av.Waypoint) *Aircraft {
	return &Aircraft{
		DepartureAirport: "KJFK",
		ArrivalAirport:   "KBOS",
		Nav: nav.Nav{
			Instructions: nav.Instructions{
				Waypoints: wps,
			},
			FlightState: nav.FlightState{Position: math.Point2LL{0, 0}},
		},
	}
}

// sidWp returns a waypoint flagged as being on a SID, as
// Airport.Finalize does for departure exit route waypoints.
func sidWp(fix string, latDeg float32) av.Waypoint {
	w := wp(fix, latDeg)
	w.SetOnSID(true)
	return w
}

func TestGetSTTFixes_STARS_Departure(t *testing.T) {
	wps := []av.Waypoint{
		sidWp("SIDAA", 0.5), // ~30 NM
		sidWp("SIDBB", 1.6), // ~96 NM
		wp("EXITF", 2.0),    // ~120 NM — the exit fix, not part of the SID
		wp("NEARE", 2.4),    // ~144 NM — enroute, near enough to go direct
		wp("FAREN", 3.0),    // ~180 NM — enroute, too far away
	}
	ac := makeAircraftForSTTFixes(wps)
	ac.Nav.FlightState.Progress = nav.PhaseDeparture
	ac.Exit = "EXITF"

	got := ac.GetSTTFixes(false)
	want := []string{"SIDAA", "SIDBB", "EXITF", "NEARE"}
	if !equalStrings(got, want) {
		t.Errorf("STARS departure: got %v, want %v", got, want)
	}
}

func TestGetSTTFixes_STARS_DepartureFarSIDAndExit(t *testing.T) {
	// The SID's waypoints and the exit fix are included however far away
	// they are; only the enroute fixes past the exit are distance-limited.
	wps := []av.Waypoint{
		sidWp("SIDAA", 3.0), // ~180 NM
		wp("EXITF", 4.0),    // ~240 NM
		wp("ENRTE", 5.0),    // ~300 NM — not included
	}
	ac := makeAircraftForSTTFixes(wps)
	ac.Nav.FlightState.Progress = nav.PhaseDeparture
	ac.Exit = "EXITF"

	got := ac.GetSTTFixes(false)
	want := []string{"SIDAA", "EXITF"}
	if !equalStrings(got, want) {
		t.Errorf("STARS departure, distant SID: got %v, want %v", got, want)
	}
}

func TestGetSTTFixes_STARS_ArrivalFullRoute(t *testing.T) {
	wps := []av.Waypoint{
		wp("NEAR", 0.5),  // ~30 NM
		wp("MIDDL", 2.0), // ~120 NM
		wp("FAR", 5.0),   // ~300 NM — still included
	}
	ac := makeAircraftForSTTFixes(wps)
	ac.Nav.FlightState.Progress = nav.PhaseArrival

	got := ac.GetSTTFixes(false)
	want := []string{"KBOS", "NEAR", "MIDDL", "FAR"}
	if !equalStrings(got, want) {
		t.Errorf("STARS arrival: got %v, want %v", got, want)
	}
}

func TestGetSTTFixes_STARS_ArrivalExpectedApproach(t *testing.T) {
	appr := &av.Approach{
		Waypoints: []av.WaypointArray{{wp("TRANS", 1.5), wp("FINAL", 0.9)}},
	}

	// Told to expect the approach but not yet on it: all of the approach's
	// fixes are included, without duplicating ones shared with the route.
	ac := makeAircraftForSTTFixes([]av.Waypoint{wp("NEAR", 0.5), wp("TRANS", 1.5)})
	ac.Nav.FlightState.Progress = nav.PhaseArrival
	ac.Nav.Approach.Assigned = appr

	got := ac.GetSTTFixes(false)
	want := []string{"KBOS", "NEAR", "TRANS", "FINAL"}
	if !equalStrings(got, want) {
		t.Errorf("expecting approach: got %v, want %v", got, want)
	}

	// Once the aircraft has joined the approach, the remaining route
	// carries the remaining approach fixes, so nothing more is added.
	onAppr := wp("FINAL", 0.9)
	onAppr.SetOnApproach(true)
	ac = makeAircraftForSTTFixes([]av.Waypoint{onAppr})
	ac.Nav.FlightState.Progress = nav.PhaseArrival
	ac.Nav.Approach.Assigned = appr

	got = ac.GetSTTFixes(false)
	want = []string{"KBOS", "FINAL"}
	if !equalStrings(got, want) {
		t.Errorf("joined approach: got %v, want %v", got, want)
	}
}

func TestGetSTTFixes_STARS_Overflight120NM(t *testing.T) {
	wps := []av.Waypoint{
		wp("NEAR", 1.0),  // ~60 NM
		wp("MIDDL", 1.9), // ~114 NM
		wp("FAR", 2.5),   // ~150 NM — culled
		wp("FARTH", 3.0),
	}
	ac := makeAircraftForSTTFixes(wps)
	ac.Nav.FlightState.Progress = nav.PhaseEnroute

	got := ac.GetSTTFixes(false)
	want := []string{"NEAR", "MIDDL"}
	if !equalStrings(got, want) {
		t.Errorf("STARS overflight: got %v, want %v", got, want)
	}
}

func TestGetSTTFixes_STARS_OverflightFirstFixAlwaysIncluded(t *testing.T) {
	wps := []av.Waypoint{
		wp("FIRST", 2.5), // ~150 NM — included anyway since it's the first
		wp("SECND", 3.0), // ~180 NM — culled
	}
	ac := makeAircraftForSTTFixes(wps)
	ac.Nav.FlightState.Progress = nav.PhaseEnroute

	got := ac.GetSTTFixes(false)
	want := []string{"FIRST"}
	if !equalStrings(got, want) {
		t.Errorf("STARS overflight: got %v, want %v", got, want)
	}
}

func TestGetSTTFixes_ERAM_Allows300NMAndCapsAt5(t *testing.T) {
	wps := []av.Waypoint{
		wp("ALPHA", 0.5), // 30 NM
		wp("BRAVO", 1.0), // 60 NM
		wp("CHARL", 1.5), // 90 NM
		wp("DELTA", 2.5), // 150 NM
		wp("ECHO", 3.5),  // 210 NM
		wp("FOXTR", 4.0), // 240 NM — in range but exceeds count
		wp("GOLF", 6.0),  // 360 NM — beyond range
	}
	ac := makeAircraftForSTTFixes(wps)

	got := ac.GetSTTFixes(true)
	want := []string{"ALPHA", "BRAVO", "CHARL", "DELTA", "ECHO"}
	if !equalStrings(got, want) {
		t.Errorf("ERAM: got %v, want %v", got, want)
	}
}

func TestGetSTTFixes_ERAM_CullsBeyond300NM(t *testing.T) {
	wps := []av.Waypoint{
		wp("NEAR", 2.0), // 120 NM
		wp("MID", 4.0),  // 240 NM
		wp("FAR", 6.0),  // 360 NM — beyond 300
		wp("FARTHER", 7.0),
	}
	ac := makeAircraftForSTTFixes(wps)

	got := ac.GetSTTFixes(true)
	want := []string{"NEAR", "MID"}
	if !equalStrings(got, want) {
		t.Errorf("ERAM: got %v, want %v", got, want)
	}
}

func TestGetSTTFixes_SkipsInternalAndShortFixes(t *testing.T) {
	wps := []av.Waypoint{
		wp("_INT", 0.2),   // internal, underscore-prefixed
		wp("AB", 0.3),     // too short
		wp("OK", 0.4),     // too short (len 2)
		wp("GOOD", 0.5),   // valid
		wp("LONGER", 1.0), // length 6, too long
	}
	ac := makeAircraftForSTTFixes(wps)

	got := ac.GetSTTFixes(false)
	want := []string{"GOOD"}
	if !equalStrings(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// An airport is worth naming only when the aircraft is near it: a Teterboro
// departure is never sent direct to Orlando, and carrying it costs a slot in
// the fix vocabulary. An arrival's own airport is the exception, because a
// descend via clearance names it from far away ("Miami landing east").
func TestGetSTTFixes_AirportsOnlyWhenNear(t *testing.T) {
	jfk, ok := db.DB.LookupICAOAirport("KJFK")
	if !ok {
		t.Fatal("KJFK not in the database")
	}

	for _, tc := range []struct {
		name               string
		departure, arrival av.ICAOAirportCode
		progress           nav.FlightPhase
		want               []string
	}{
		{"both near", "KJFK", "KLGA", nav.PhaseDeparture, []string{"KLGA", "KJFK", "GOOD"}},
		{"distant destination", "KJFK", "KMCO", nav.PhaseDeparture, []string{"KJFK", "GOOD"}},
		{"distant origin", "KMCO", "KLGA", nav.PhaseArrival, []string{"KLGA", "GOOD"}},
		{"both distant", "KMCO", "KSFO", nav.PhaseEnroute, []string{"GOOD"}},
		{"distant destination of an arrival", "KMCO", "KSFO", nav.PhaseArrival, []string{"KSFO", "GOOD"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ac := makeAircraftForSTTFixes([]av.Waypoint{{Fix: "GOOD", Location: jfk.Location}})
			ac.Nav.FlightState.Position = jfk.Location
			ac.DepartureAirport = tc.departure
			ac.ArrivalAirport = tc.arrival
			ac.Nav.FlightState.Progress = tc.progress

			if got := ac.GetSTTFixes(false); !equalStrings(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// The fixes of an arrival's STAR's transitions to each runway are named
// fixes only, once each.
func TestSTARRunwayFixes(t *testing.T) {
	ac := makeAircraftForSTTFixes(nil)
	ac.STARRunwayWaypoints = map[av.RunwayID]av.WaypointArray{
		"9R":  {wp("YABBA", 0.4), wp("NAVVY", 0.3), {Fix: "_9R_THRESHOLD"}, wp("NAVVY", 0.3)},
		"27L": {wp("OTHER", 0.4)},
	}
	got := ac.STARRunwayFixes()
	if !equalStrings(got["9R"], []string{"YABBA", "NAVVY"}) || !equalStrings(got["27L"], []string{"OTHER"}) || len(got) != 2 {
		t.Errorf("got %v", got)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCanReportFieldInSight(t *testing.T) {
	tests := []struct {
		name string
		ac   *Aircraft
		want bool
	}{
		{
			name: "Eligible arrival with ILS assigned",
			ac: func() *Aircraft {
				return makeVisualTestAircraft(math.Point2LL{}, 180)
			}(),
			want: true,
		},
		{
			name: "Local departure expecting an approach",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.FlightState.Progress, ac.DepartureRunway = nav.PhaseDeparture, "31L"
				return ac
			}(),
			want: true,
		},
		{
			name: "Already has field in sight",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Sightings.FieldInSight = true
				return ac
			}(),
			want: false,
		},
		{
			name: "Already requested visual",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Sightings.RequestedVisualApproach = true
				return ac
			}(),
			want: false,
		},
		{
			name: "Not on frequency",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.ControllerFrequency = ""
				return ac
			}(),
			want: false,
		},
		{
			name: "No approach assigned",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.Approach.AssignedId = ""
				ac.Nav.Approach.Assigned = nil
				return ac
			}(),
			want: false,
		},
		{
			name: "Approach already cleared",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.Approach.Cleared = true
				return ac
			}(),
			want: false,
		},
		{
			name: "Expecting a charted visual approach",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.Approach.Assigned = &av.Approach{
					Type:   av.ChartedVisualApproach,
					Runway: "13L",
				}
				return ac
			}(),
			want: false,
		},
		{
			name: "Expecting a visual approach",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.Nav.Approach.Assigned = &av.Approach{
					Type:   av.VisualApproach,
					Runway: "13L",
				}
				return ac
			}(),
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ac.canReportFieldInSight(); got != tt.want {
				t.Errorf("canReportFieldInSight() = %v, want %v", got, tt.want)
			}
		})
	}
}

// A pilot's inclination to volunteer sightings follows the approach they
// expect: visual approaches of either kind use the expecting-visual draw.
func TestVolunteersSightings(t *testing.T) {
	ac := makeVisualTestAircraft(math.Point2LL{}, 180)
	ac.Sightings.VolunteersExpectingVisual = true
	if ac.volunteersSightings() {
		t.Error("volunteers sightings while expecting an ILS")
	}
	for _, typ := range []av.ApproachType{av.VisualApproach, av.ChartedVisualApproach} {
		ac.Nav.Approach.Assigned = &av.Approach{Type: typ, Runway: "13L"}
		if !ac.volunteersSightings() {
			t.Errorf("doesn't volunteer sightings while expecting a %s approach", typ)
		}
	}
}

// A virtual controller sends a flight on course to climb to its cruise
// altitude if it is climbing out, or took off here and has not started its
// arrival.
func TestGoesOnCourseForVirtual(t *testing.T) {
	for _, tc := range []struct {
		name      string
		progress  nav.FlightPhase
		departed  bool
		expecting bool
		want      bool
	}{
		{"climbing out", nav.PhaseDeparture, true, false, true},
		{"level at cruise", nav.PhaseEnroute, true, false, true},
		{"expecting an approach", nav.PhaseEnroute, true, true, true},
		{"past a STAR fix", nav.PhaseArrival, true, false, false},
		{"overflight", nav.PhaseEnroute, false, false, false},
	} {
		ac := &Aircraft{}
		ac.Nav.FlightState.Progress = tc.progress
		if tc.departed {
			ac.DepartureRunway = "4R"
		}
		if tc.expecting {
			ac.Nav.Approach.Assigned = &av.Approach{Runway: "24"}
		}
		if got := ac.goesOnCourseForVirtual(); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A trace's header records the type of flight an aircraft entered the sim
// as, whatever phase it has reached by the time the trace starts.
func TestEnteredAs(t *testing.T) {
	departure := &Aircraft{DepartureRunway: "4R"}
	departure.Nav.FlightState.Progress = nav.PhaseEnroute
	arrival := &Aircraft{ArrivalFlow: "TEST"}
	overflight := &Aircraft{}
	overflight.Nav.FlightState.Progress = nav.PhaseArrival

	for ac, want := range map[*Aircraft]av.TypeOfFlight{departure: av.FlightTypeDeparture,
		arrival: av.FlightTypeArrival, overflight: av.FlightTypeOverflight} {
		if got := ac.enteredAs(); got != want {
			t.Errorf("entered as %v, want %v", got, want)
		}
	}
}
