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
	ac.TypeOfFlight = av.FlightTypeDeparture
	ac.Exit = "EXITF"

	got := ac.GetSTTFixes(false, nil)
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
	ac.TypeOfFlight = av.FlightTypeDeparture
	ac.Exit = "EXITF"

	got := ac.GetSTTFixes(false, nil)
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
	ac.TypeOfFlight = av.FlightTypeArrival

	got := ac.GetSTTFixes(false, nil)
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
	ac.TypeOfFlight = av.FlightTypeArrival
	ac.Nav.Approach.Assigned = appr

	got := ac.GetSTTFixes(false, nil)
	want := []string{"KBOS", "NEAR", "TRANS", "FINAL"}
	if !equalStrings(got, want) {
		t.Errorf("expecting approach: got %v, want %v", got, want)
	}

	// Once the aircraft has joined the approach, the remaining route
	// carries the remaining approach fixes, so nothing more is added.
	onAppr := wp("FINAL", 0.9)
	onAppr.SetOnApproach(true)
	ac = makeAircraftForSTTFixes([]av.Waypoint{onAppr})
	ac.TypeOfFlight = av.FlightTypeArrival
	ac.Nav.Approach.Assigned = appr

	got = ac.GetSTTFixes(false, nil)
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
	ac.TypeOfFlight = av.FlightTypeOverflight

	got := ac.GetSTTFixes(false, nil)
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
	ac.TypeOfFlight = av.FlightTypeOverflight

	got := ac.GetSTTFixes(false, nil)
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

	got := ac.GetSTTFixes(true, nil)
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

	got := ac.GetSTTFixes(true, nil)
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

	got := ac.GetSTTFixes(false, nil)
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
		flight             av.TypeOfFlight
		want               []string
	}{
		{"both near", "KJFK", "KLGA", av.FlightTypeDeparture, []string{"KLGA", "KJFK", "GOOD"}},
		{"distant destination", "KJFK", "KMCO", av.FlightTypeDeparture, []string{"KJFK", "GOOD"}},
		{"distant origin", "KMCO", "KLGA", av.FlightTypeArrival, []string{"KLGA", "GOOD"}},
		{"both distant", "KMCO", "KSFO", av.FlightTypeOverflight, []string{"GOOD"}},
		{"distant destination of an arrival", "KMCO", "KSFO", av.FlightTypeArrival, []string{"KSFO", "GOOD"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ac := makeAircraftForSTTFixes([]av.Waypoint{{Fix: "GOOD", Location: jfk.Location}})
			ac.Nav.FlightState.Position = jfk.Location
			ac.DepartureAirport = tc.departure
			ac.ArrivalAirport = tc.arrival
			ac.TypeOfFlight = tc.flight

			if got := ac.GetSTTFixes(false, nil); !equalStrings(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// An arrival that expects no approach carries the fixes of its STAR's
// transitions to the active runways: "expect the ILS runway 9R, cleared
// direct YABBA" names one before the approach is assigned.
func TestGetSTTFixes_STARRunwayTransitions(t *testing.T) {
	ac := makeAircraftForSTTFixes([]av.Waypoint{wp("NEAR", 0.5)})
	ac.TypeOfFlight = av.FlightTypeArrival
	ac.STARRunwayWaypoints = map[string]av.WaypointArray{
		"9R":  {wp("YABBA", 0.4), wp("NAVVY", 0.3)},
		"27L": {wp("OTHER", 0.4)},
	}

	got := ac.GetSTTFixes(false, []string{"9R", "9L"})
	want := []string{"KBOS", "NEAR", "YABBA", "NAVVY"}
	if !equalStrings(got, want) {
		t.Errorf("no approach: got %v, want %v", got, want)
	}

	// With an approach assigned, its fixes stand in for the transition's.
	ac.Nav.Approach.Assigned = &av.Approach{Waypoints: []av.WaypointArray{{wp("FINAL", 0.2)}}}
	got = ac.GetSTTFixes(false, []string{"9R"})
	want = []string{"KBOS", "NEAR", "FINAL"}
	if !equalStrings(got, want) {
		t.Errorf("approach assigned: got %v, want %v", got, want)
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
			name: "Departure aircraft",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.TypeOfFlight = av.FlightTypeDeparture
				return ac
			}(),
			want: false,
		},
		{
			name: "Already has field in sight",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.FieldInSight = true
				return ac
			}(),
			want: false,
		},
		{
			name: "Already requested visual",
			ac: func() *Aircraft {
				ac := makeVisualTestAircraft(math.Point2LL{}, 180)
				ac.RequestedVisualApproach = true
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
	ac.VolunteersSightingsExpectingVisual = true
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
