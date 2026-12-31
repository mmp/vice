// nav/visual_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package nav

import (
	"fmt"
	"slices"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// downwindFlight returns a jet at alt feet on the downwind heading, offset
// by hdgOffset degrees, at a point abeam nm out from the KSFO 28L threshold
// along the final and lateral nm to its right, looking in the landing
// direction, expecting the visual.
func downwindFlight(t *testing.T, abeam, lateral, hdgOffset, alt float32) *FlightTest {
	t.Helper()
	rwy, ok := av.LookupRunway(db.Lookups{}, "KSFO", "28L")
	if !ok {
		t.Fatal("KSFO 28L not found")
	}
	magVar, err := db.DB.MagneticGrid.Lookup(rwy.Threshold)
	if err != nil {
		t.Fatal(err)
	}
	landing := float32(math.MagneticToTrue(rwy.Heading, magVar))
	p := math.Offset2LL(rwy.Threshold, math.TrueHeading(math.NormalizeHeading(landing+180)), abeam)
	p = math.Offset2LL(p, math.TrueHeading(math.NormalizeHeading(landing+90)), lateral)
	hdg := math.TrueToMagnetic(math.TrueHeading(math.NormalizeHeading(landing+180+hdgOffset)), magVar)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        p.DMSString(),
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KSFO",
		AircraftType:     "A320",
		InitialAltitude:  alt,
		InitialSpeed:     210,
		AssignedAltitude: alt,
		InitialHeading:   float32(hdg),
	})
	f.ExpectVisualApproach("28L")
	return f
}

// TestVisualFromDownwindFliesPattern checks that an aircraft cleared for the
// visual on a downwind flies the pattern: abeam 6 nm at 3,000 ft it turns
// base right away onto a 6 nm final, on either side of the final; abeam
// the threshold or past it, it flies on to abeam NEPIC, 3.4 nm out, and
// turns base there; at 6,000 ft abeam the threshold the pattern is
// extended until it is long enough to descend on the glidepath, so the
// join is 7.4 nm out.
func TestVisualFromDownwindFliesPattern(t *testing.T) {
	for _, tc := range []struct {
		name                string
		abeam, lateral, alt float32
		route               []string // through the join
		joinOut             float32
	}{
		{"left downwind abeam 6", 6, -4, 3000, []string{"_28L_FINAL_TURN"}, 6},
		{"right downwind abeam 6", 6, 4, 3000, []string{"_28L_FINAL_TURN"}, 6},
		{"left downwind abeam the threshold", 0, -4, 3000, []string{"_28L_BASE_TURN", "NEPIC"}, 3.36},
		{"past the threshold", -3, -4, 3000, []string{"_28L_BASE_TURN", "NEPIC"}, 3.36},
		{"high abeam the threshold", 0, -4, 6000, []string{"_28L_BASE_TURN", "_28L_FINAL_TURN"}, 7.4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := downwindFlight(t, tc.abeam, tc.lateral, 0, tc.alt)
			if intent, unable := f.ClearedVisualApproach("28L").(speech.UnableIntent); unable {
				t.Fatalf("unexpected unable: %v", intent)
			}
			fixes := navRouteFixes(f.nav)
			if len(fixes) < len(tc.route) || !slices.Equal(fixes[:len(tc.route)], tc.route) || !slices.Contains(fixes, "_28L_3NM_FINAL") {
				t.Fatalf("route = %v, want it to start %v and go through the 3 nm final", fixes, tc.route)
			}
			joinIdx := len(tc.route) - 1
			rwy, _ := av.LookupRunway(db.Lookups{}, "KSFO", "28L")
			if d := math.NMDistance2LL(f.nav.Waypoints[joinIdx].Location, rwy.Threshold); math.Abs(d-tc.joinOut) > 0.15 {
				t.Errorf("join %s is %.2f nm from the threshold, want %.1f", fixes[joinIdx], d, tc.joinOut)
			}
			// A base turn is ahead on the heading, abeam the join.
			nmPerLong := f.nav.FlightState.NmPerLongitude
			pos := math.LL2NM(f.nav.FlightState.Position, nmPerLong)
			join := math.LL2NM(f.nav.Waypoints[joinIdx].Location, nmPerLong)
			hdg := math.HeadingVector(math.MagneticToTrue(f.nav.FlightState.Heading, f.nav.FlightState.MagneticVariation))
			if fixes[0] == "_28L_BASE_TURN" {
				base := math.LL2NM(f.nav.Waypoints[0].Location, nmPerLong)
				if ahead := math.Dot(math.Sub2f(base, pos), hdg); ahead < 0.5 ||
					math.Abs(math.SignedPointLineDistance(base, pos, math.Add2f(pos, hdg))) > 0.05 {
					t.Errorf("base turn %.2f nm ahead and %.2f nm off the heading; want on it",
						ahead, math.SignedPointLineDistance(base, pos, math.Add2f(pos, hdg)))
				}
				if d := math.Abs(math.Dot(math.Sub2f(join, base), hdg)); d > 0.05 {
					t.Errorf("base turn is %.2f nm from abeam the join", d)
				}
			} else if d := math.Abs(math.Dot(math.Sub2f(join, pos), hdg)); d > 0.15 {
				t.Errorf("join is %.2f nm from abeam the aircraft, which should turn base right away", d)
			}
			f.AtFix(fixes[joinIdx], func(f *FlightTest) {})
			f.AtFix("_28L_3NM_FINAL", func(f *FlightTest) {})
			f.Run()
		})
	}
}

// TestVisualOnBaseFliesToFinal checks that the pattern isn't flown by an
// aircraft already heading across toward the final with the runway ahead
// of it: from 4 nm left of the final 8 nm out, heading 90 degrees off the
// landing direction toward it, it flies to the 3 nm final, which lies 3 nm
// from the threshold.
func TestVisualOnBaseFliesToFinal(t *testing.T) {
	f := downwindFlight(t, 8, -4, -90, 3000)
	if intent, unable := f.ClearedVisualApproach("28L").(speech.UnableIntent); unable {
		t.Fatalf("unexpected unable: %v", intent)
	}
	fixes := navRouteFixes(f.nav)
	if fixes[0] != "_28L_3NM_FINAL" {
		t.Fatalf("route = %v, want the 3 nm final first", fixes)
	}
	rwy, _ := av.LookupRunway(db.Lookups{}, "KSFO", "28L")
	if d := math.NMDistance2LL(f.nav.Waypoints[0].Location, rwy.Threshold); math.Abs(d-3) > 0.1 {
		t.Errorf("3 nm final is %.2f nm from the threshold", d)
	}
}

// TestVisualInsideShortFinalIsUnable checks that an aircraft already inside
// the 3 nm final, pointed at the runway, is refused the visual rather than
// turned back for the 3 nm point behind it.
func TestVisualInsideShortFinalIsUnable(t *testing.T) {
	f := downwindFlight(t, 1, -1, 180+30, 1500)
	intent := f.ClearedVisualApproach("28L")
	if _, unable := intent.(speech.UnableIntent); !unable {
		t.Fatalf("intent = %v, want unable; route %v", intent, navRouteFixes(f.nav))
	}
}

// ksnaChartedVisual returns KSNA's charted Visual Runway 20R as its scenario
// defines it, from SAGER in along the ILS course.
func ksnaChartedVisual(t *testing.T) ExpectedApproach {
	t.Helper()
	ll := func(s string) math.Point2LL {
		p, err := math.ParseLatLong([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	wp := func(fix, loc string, floor float32) av.Waypoint {
		w := av.Waypoint{Fix: fix, Location: ll(loc)}
		w.SetAltitudeRestriction(av.MakeAtOrAboveAltitudeRestriction(floor))
		w.SetOnApproach(true)
		return w
	}
	dyers := wp("DYERS", "N033.43.31.972,W117.50.13.989", 0)
	dyers.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(1040))
	threshold := wp("_20R_THRESHOLD", "N033.40.53.947,W117.51.54.212", 0)
	threshold.SetAltitudeRestriction(av.MakeAtAltitudeRestriction(92))
	threshold.SetFlyOver(true)
	threshold.MergeActions(av.WaypointActions{Land: true})
	return ExpectedApproach{Approach: &av.Approach{
		Id:                "VR",
		FullName:          "Visual Runway 20R",
		Type:              av.ChartedVisualApproach,
		Runway:            "20R",
		Threshold:         threshold.Location,
		OppositeThreshold: ll("N033.40.04.110,W117.52.25.797"),
		Waypoints: []av.WaypointArray{{
			wp("SAGER", "N033.55.13.119,W117.42.47.724", 4000),
			wp("SNAKE", "N033.50.51.370,W117.45.34.744", 3400),
			wp("HUKEM", "N033.48.42.143,W117.46.57.004", 2800),
			wp("LEMON", "N033.46.45.455,W117.48.11.217", 2200),
			dyers,
			threshold,
		}},
	}}
}

// TestVisualClearanceFromAnywhereLands checks that a pilot cleared for a
// visual approach on a heading, from anywhere around the runway outside a
// short final, accepts the clearance, keeps it, and lands within 20 minutes
// without ever circling, which is turning more than 330 degrees in one
// unbroken turn: plain visuals to KSFO 28L, KSNA 20R and KJFK 22L, and
// KSNA's charted visual to 20R. The aircraft starts 300 feet above the
// visual's profile, and at least 1,800 feet above the field.
func TestVisualClearanceFromAnywhereLands(t *testing.T) {
	if testing.Short() {
		t.Skip("flies hundreds of approaches")
	}

	for _, tc := range []struct {
		airport av.ICAOAirportCode
		runway  av.RunwayID
		charted bool
	}{
		{"KSFO", "28L", false},
		{"KSNA", "20R", false},
		{"KSNA", "20R", true},
		{"KJFK", "22L", false},
	} {
		rwy, ok := av.LookupRunway(db.Lookups{}, tc.airport, tc.runway)
		if !ok {
			t.Fatalf("%s %s not found", tc.airport, tc.runway)
		}
		magVar, err := db.DB.MagneticGrid.Lookup(rwy.Threshold)
		if err != nil {
			t.Fatal(err)
		}
		landing := float32(math.MagneticToTrue(rwy.Heading, magVar))
		elev := float32(rwy.Elevation)

		for _, dist := range []float32{3.5, 7, 14} {
			t.Run(fmt.Sprintf("%s %s charted %v %.1f nm", tc.airport, tc.runway, tc.charted, dist), func(t *testing.T) {
				t.Parallel()

				for bearing := float32(0); bearing < 360; bearing += 45 {
					for hdg := float32(0); hdg < 360; hdg += 45 {
						name := fmt.Sprintf("%s %s (charted %v) %.1f nm out at %.0f degrees, heading %.0f off the runway",
							tc.airport, tc.runway, tc.charted, dist, bearing, hdg)
						p := math.Offset2LL(rwy.Threshold, math.TrueHeading(math.NormalizeHeading(landing+180+bearing)), dist)
						alt := elev + max(1500, 900+(dist-3)*ftPerNMOnGlideslope) + 300
						f := NewArrivalFlight(t, ArrivalConfig{
							Waypoints:        p.DMSString(),
							DepartureAirport: "KMCO",
							ArrivalAirport:   tc.airport,
							AircraftType:     "A320",
							InitialAltitude:  alt,
							InitialSpeed:     190,
							AssignedAltitude: alt,
							InitialHeading:   float32(math.TrueToMagnetic(math.TrueHeading(math.NormalizeHeading(landing+hdg)), magVar)),
						})
						var intent speech.CommandIntent
						if tc.charted {
							f.nav.ExpectApproach("VR", ksnaChartedVisual(t), nil)
							intent = f.nav.ClearedApproach("VR", nil, f.simTime, 0, false, "")
						} else {
							f.ExpectVisualApproach(tc.runway)
							intent = f.ClearedVisualApproach(tc.runway)
						}
						if u, unable := intent.(speech.UnableIntent); unable {
							t.Errorf("%s: refused: %v", name, u)
							continue
						}

						var turned, maxTurned float32 // the present unbroken turn, and the largest
						landed := false
						for range 1200 {
							hdg := f.nav.FlightState.Heading
							f.Step(1)
							fs := &f.nav.FlightState
							if dh := math.HeadingSignedTurn(hdg, fs.Heading); math.Abs(dh) >= 1 && math.Sign(dh) != -math.Sign(turned) {
								turned += dh
							} else {
								turned = 0
							}
							maxTurned = max(maxTurned, math.Abs(turned))
							if !f.nav.Approach.Cleared {
								t.Errorf("%s: clearance dropped after %d s", name, f.tick)
								break
							}
							if math.NMDistance2LL(fs.Position, rwy.Threshold) < 0.2 && fs.Altitude-elev < 600 {
								landed = true
								break
							}
						}
						if maxTurned > 330 {
							t.Errorf("%s: circled, turning %.0f degrees without a break", name, maxTurned)
						}
						if !landed && f.nav.Approach.Cleared {
							t.Errorf("%s: didn't land in 20 minutes", name)
						}
					}
				}
			})
		}
	}
}

// TestVisualCapturedOnFinalFliesTheCenterline covers a visual whose reference
// approaches leave the runway's extended centerline, as PHNL 26L's offset LDA
// and curved RNP do. An aircraft nearly established on the centerline 5 nm
// out captures it and flies it to the runway, rather than waiting to drift
// onto it until the stabilized final is behind it, or turning out for the
// references' fixes.
func TestVisualCapturedOnFinalFliesTheCenterline(t *testing.T) {
	apg := LookupApproachGeometry(t, "PHNL", "X26L")
	// Left of the outbound course and converging on it at 1.5 degrees.
	hdg := math.TrueToMagnetic(math.OffsetHeading(apg.RunwayHeading, float32(-1.5)), apg.MagneticVariation)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        apg.ThresholdOffset(5, -0.13).DMSString(),
		DepartureAirport: "KLAX",
		ArrivalAirport:   "PHNL",
		AircraftType:     "A320",
		InitialAltitude:  1850,
		InitialSpeed:     190,
		InitialHeading:   float32(hdg),
	})
	f.ExpectVisualApproach("26L")
	if u, unable := f.ClearedVisualApproach("26L").(speech.UnableIntent); unable {
		t.Fatalf("refused: %v", u)
	}

	nmPerLong := apg.NmPerLongitude
	thr := math.LL2NM(apg.Threshold, nmPerLong)
	centerline := math.Add2f(thr, math.HeadingVector(apg.RunwayHeading))
	f.StepUntil("reached the threshold", func() bool {
		fs := &f.nav.FlightState
		if !f.nav.Approach.Cleared {
			t.Fatalf("clearance dropped %.1f nm out", math.NMDistance2LL(fs.Position, apg.Threshold))
		}
		if d := math.SignedPointLineDistance(math.LL2NM(fs.Position, nmPerLong), thr, centerline); math.Abs(d) > 0.2 {
			t.Fatalf("%.2f nm off the centerline %.1f nm out", math.Abs(d), math.NMDistance2LL(fs.Position, apg.Threshold))
		}
		return math.NMDistance2LL(fs.Position, apg.Threshold) < 0.2
	})
}

// TestVisualCrossingFinalCloseInLinesUp covers pilots cleared for a visual
// while crossing the final close in. Their join on the final is right
// beside them, so there is no room to turn onto it there; they come around
// and cross the threshold lined up.
func TestVisualCrossingFinalCloseInLinesUp(t *testing.T) {
	for _, tc := range []struct {
		airport av.ICAOAirportCode
		runway  av.RunwayID
		dist    float32 // nm from the threshold, on the extended centerline
		hdg     float32 // degrees from the landing direction
	}{
		{"KSNA", "20R", 3.5, 270},
		{"KSAN", "27", 3.5, 270},
		{"KIAH", "8L", 3.5, 90},
	} {
		name := fmt.Sprintf("%s %s, %.1f nm out heading %.0f off the runway", tc.airport, tc.runway, tc.dist, tc.hdg)
		rwy, _ := av.LookupRunway(db.Lookups{}, tc.airport, tc.runway)
		opp, _ := av.LookupOppositeRunway(db.Lookups{}, tc.airport, tc.runway)
		magVar, err := db.DB.MagneticGrid.Lookup(rwy.Threshold)
		if err != nil {
			t.Fatal(err)
		}
		landing := math.Heading2LL(rwy.Threshold, opp.Threshold)
		elev := float32(rwy.Elevation)
		alt := elev + max(1500, 900+(tc.dist-3)*ftPerNMOnGlideslope) + 300
		f := NewArrivalFlight(t, ArrivalConfig{
			Waypoints:        math.Offset2LL(rwy.Threshold, math.OppositeHeading(landing), tc.dist).DMSString(),
			DepartureAirport: "KMCO",
			ArrivalAirport:   tc.airport,
			AircraftType:     "A320",
			InitialAltitude:  alt,
			InitialSpeed:     190,
			AssignedAltitude: alt,
			InitialHeading:   float32(math.TrueToMagnetic(math.OffsetHeading(landing, tc.hdg), magVar)),
		})
		f.ExpectVisualApproach(tc.runway)
		if u, unable := f.ClearedVisualApproach(tc.runway).(speech.UnableIntent); unable {
			t.Errorf("%s: refused: %v", name, u)
			continue
		}
		f.StepUntil("reached the threshold", func() bool {
			fs := &f.nav.FlightState
			return math.NMDistance2LL(fs.Position, rwy.Threshold) < 0.2 && fs.Altitude-elev < 600
		})
		if off := math.HeadingDifference(math.MagneticToTrue(f.nav.FlightState.Heading, magVar), landing); off > 20 {
			t.Errorf("%s: crossed the threshold %.0f degrees off the runway", name, off)
		}
	}
}

// TestVisualCapturedOnFinalWithoutFAF covers a visual whose only reference
// is a hand-written visual with no FAF, as N90's KFOK V15 is. An aircraft
// that captures the centerline from a heading flies it to the runway.
func TestVisualCapturedOnFinalWithoutFAF(t *testing.T) {
	rwy, _ := av.LookupRunway(db.Lookups{}, "KFOK", "15")
	opp, _ := av.LookupOppositeRunway(db.Lookups{}, "KFOK", "15")
	nmPerLong := math.NMPerLongitudeAt(rwy.Threshold)
	magVar, err := db.DB.MagneticGrid.Lookup(rwy.Threshold)
	if err != nil {
		t.Fatal(err)
	}
	landing := math.Heading2LL(rwy.Threshold, opp.Threshold)
	onFinal := math.Offset2LL(rwy.Threshold, math.OppositeHeading(landing), 6)
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        math.Offset2LL(onFinal, math.OffsetHeading(landing, -90), 1.5).DMSString(),
		DepartureAirport: "KJFK",
		ArrivalAirport:   "KFOK",
		AircraftType:     "A320",
		InitialAltitude:  2000,
		InitialSpeed:     180,
		InitialHeading:   float32(math.TrueToMagnetic(math.OffsetHeading(landing, 30), magVar)),
	})

	v15 := av.Approach{
		Id:        "V15",
		FullName:  "Visual Runway 15",
		Runway:    "15",
		Type:      av.VisualApproach,
		Waypoints: []av.WaypointArray{parseRoute(t, "N040.55.37.756,W072.45.26.229/a2000 N040.53.07.998,W072.41.45.734/a1500", magVar)},
	}
	e := &util.ErrorLogger{}
	v15.InitializeWaypoints("KFOK", db.Lookups{}, nmPerLong, magVar, e)
	if e.HaveErrors() {
		t.Fatal(e.String())
	}
	airport := &av.Airport{Location: f.nav.FlightState.ArrivalAirportLocation, Approaches: map[string]*av.Approach{"V15": &v15}}
	if u, unable := f.expectApproachAt(airport, "_VIS15", nil).(speech.UnableIntent); unable {
		t.Fatalf("expect refused: %v", u)
	}
	if u, unable := f.ClearedVisualApproach("15").(speech.UnableIntent); unable {
		t.Fatalf("refused: %v", u)
	}

	f.StepUntil("reached the threshold", func() bool {
		if !f.nav.Approach.Cleared {
			t.Fatalf("clearance dropped %.1f nm out", math.NMDistance2LL(f.nav.FlightState.Position, rwy.Threshold))
		}
		return math.NMDistance2LL(f.nav.FlightState.Position, rwy.Threshold) < 0.2
	})
	if off := math.HeadingDifference(math.MagneticToTrue(f.nav.FlightState.Heading, magVar), landing); off > 10 {
		t.Errorf("crossed the threshold %.0f degrees off the runway", off)
	}
}

// TestExpectVisualApproachSynthesizesAssigned verifies that EVA{runway}
// synthesizes a VisualApproach with aggregated waypoints from the airport's
// VisualApproach and ILS/Localizer references, and assigns it.
func TestExpectVisualApproachSynthesizesAssigned(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
	})

	intent := f.ExpectVisualApproach("22L")
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("ExpectVisualApproach returned unable: %+v", intent)
	}

	if got := f.nav.Approach.AssignedId; got != "_VIS22L" {
		t.Errorf("AssignedId = %q, want _VIS22L", got)
	}
	ap := f.nav.Approach.Assigned
	if ap == nil {
		t.Fatal("Assigned is nil after EVA")
	}
	if ap.Type != av.VisualApproach {
		t.Errorf("Assigned.Type = %v, want VisualApproach", ap.Type)
	}
	if ap.Runway != "22L" {
		t.Errorf("Assigned.Runway = %q, want 22L", ap.Runway)
	}
	if (ap.Threshold == math.Point2LL{}) {
		t.Error("Assigned.Threshold is zero")
	}
	if len(ap.Waypoints) == 0 {
		t.Fatal("Assigned has no Waypoints")
	}

	// VisualReferences should include at least the I22L (ILS) approach.
	var sawILS bool
	for _, ref := range f.nav.Approach.VisualReferences {
		if ref.Type == av.ILSApproach {
			sawILS = true
		}
	}
	if !sawILS {
		t.Errorf("VisualReferences did not include any ILSApproach; got %d refs", len(f.nav.Approach.VisualReferences))
	}
}

// TestExpectVisualApproachStripsProcedureTurns verifies that ProcedureTurn
// metadata is cleared in the synthesized waypoints so that
// flyProcedureTurnIfNecessary / prepareForApproach do not try to fly an ILS
// procedure turn under a visual.
func TestExpectVisualApproachStripsProcedureTurns(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
	})

	f.ExpectVisualApproach("22L")

	for _, route := range f.nav.Approach.Assigned.Waypoints {
		for _, wp := range route {
			if wp.ProcedureTurn() != nil {
				t.Errorf("waypoint %s has ProcedureTurn set in synthesized visual", wp.Fix)
			}
		}
	}
}

// TestDirectFixOnILSAfterEVA verifies the user's "direct {ils-fix}" workflow
// after EVA: the aircraft routes via the ILS waypoints, InterceptState becomes
// OnApproachCourse, and InterceptedReference is set to the ILS approach.
func TestDirectFixOnILSAfterEVA(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectVisualApproach("22L")
	// ROSLY is on the I22L approach (not in the route).
	f.DirectFix("ROSLY")

	if f.nav.Approach.InterceptState != OnApproachCourse {
		t.Errorf("InterceptState = %d, want OnApproachCourse", f.nav.Approach.InterceptState)
	}
	if f.nav.Approach.Cleared {
		t.Error("approach should not be cleared")
	}
}

// TestAtFixInterceptILSAfterEVA verifies "at {fix} intercept the localizer"
// after EVA: AtFixInterceptFix is armed.
func TestAtFixInterceptILSAfterEVA(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectVisualApproach("22L")
	intent := f.AtFixIntercept("ROSLY")
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("AtFixIntercept returned unable: %+v", intent)
	}

	if f.nav.Approach.AtFixInterceptFix != "ROSLY" {
		t.Errorf("AtFixInterceptFix = %q, want ROSLY", f.nav.Approach.AtFixInterceptFix)
	}
}

// TestClearedVisualAtReferenceFixFliesReference verifies that when CVA is
// issued to an aircraft going direct to a fix of an ILS reference, the
// cleared visual joins the reference at the fix and flies its route from
// there with the visual's profile laid along it, and that the approach
// itself is left as it was.
func TestClearedVisualAtReferenceFixFliesReference(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectVisualApproach("22L")
	f.DirectFix("ROSLY") // commits to the I22L route
	intent := f.ClearedVisualApproach("22L")
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("ClearedVisualApproach returned unable: %+v", intent)
	}

	if !f.nav.Approach.Cleared {
		t.Error("approach should be cleared")
	}
	ap := f.nav.Approach.Assigned
	if ap == nil {
		t.Fatal("Assigned is nil after CVA")
	}
	if ap.Type != av.VisualApproach {
		t.Errorf("Assigned.Type = %v, want VisualApproach", ap.Type)
	}
	if ap.FullName != "Visual Approach Runway 22L" {
		t.Errorf("Assigned.FullName = %q, want %q", ap.FullName, "Visual Approach Runway 22L")
	}
	fixes := navRouteFixes(f.nav)
	if len(fixes) < 2 || fixes[0] != "ROSLY" || !slices.Contains(fixes, "ZALPO") || !slices.Contains(fixes, "_22L_3NM_FINAL") {
		t.Errorf("route = %v, want ROSLY, then the ILS route with the 3 nm final", fixes)
	}
	if wps := av.WaypointArray(f.nav.Waypoints); !wps[len(wps)-2].HasLandAction() {
		t.Errorf("route = %q, want a landing waypoint before the arrival airport", wps.Encode())
	}
	for _, route := range ap.Waypoints {
		for _, wp := range route {
			if len(wp.Fix) > 0 && wp.Fix[0] == '_' {
				// Allow _RW prefixes (threshold) but not synthetic _TOD/_3NM_FINAL
				if wp.Fix == "_22L_TOD" || wp.Fix == "_22L_3NM_FINAL" || wp.Fix == "_22L_APPROACH_JOIN" {
					t.Errorf("Assigned.Waypoints contains synthetic visual waypoint %q; expected ILS-only route", wp.Fix)
				}
			}
		}
	}
}

// TestClearedVisualWithOnlyThresholdAhead verifies that a visual clearance
// for an aircraft on its final with only the threshold left in its route,
// as after joining an ILS, has it fly the final with the visual's profile
// rather than join a reference at the threshold.
func TestClearedVisualWithOnlyThresholdAhead(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  2000,
		InitialSpeed:     170,
	})
	f.ExpectVisualApproach("22L")

	ap := f.nav.Approach.Assigned
	fs := &f.nav.FlightState
	route := ap.Waypoints[0]
	f.nav.Waypoints = []av.Waypoint{route[len(route)-1], fs.ArrivalAirport}
	crs := ap.FinalApproachCourse(fs.NmPerLongitude, fs.MagneticVariation)
	back := math.Scale2f(math.HeadingVector(crs), -5)
	fs.Position = math.NM2LL(math.Add2f(math.LL2NM(ap.Threshold, fs.NmPerLongitude), back), fs.NmPerLongitude)
	fs.Heading = math.TrueToMagnetic(crs, fs.MagneticVariation)

	if intent, unable := f.ClearedVisualApproach("22L").(speech.UnableIntent); unable {
		t.Fatalf("ClearedVisualApproach returned unable: %+v", intent)
	}
	fixes := navRouteFixes(f.nav)
	if !slices.Contains(fixes, "_22L_3NM_FINAL") {
		t.Errorf("route = %v, want the 3 nm final ahead of the threshold", fixes)
	}
	if wps := av.WaypointArray(f.nav.Waypoints); !wps[len(wps)-2].HasLandAction() {
		t.Errorf("route = %q, want a landing waypoint before the arrival airport", wps.Encode())
	}
}

// TestClearedVisualAboveProfileDescendsToFinal checks that an aircraft
// cleared for a visual well above its profile, 2 nm before the reference's
// intermediate fix, descends in one straight line to the 3 nm final rather
// than to the reference's fixes on the way.
func TestClearedVisualAboveProfileDescendsToFinal(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  4500,
		InitialSpeed:     170,
	})
	f.ExpectVisualApproach("22L")

	ap := f.nav.Approach.Assigned
	fs := &f.nav.FlightState
	route := ap.Waypoints[0]
	ifIdx := slices.IndexFunc(route, func(wp av.Waypoint) bool { return wp.IF() })
	if ifIdx == -1 {
		t.Fatalf("route %q has no intermediate fix", route.Encode())
	}
	f.nav.Waypoints = append(route[ifIdx:].Clone(), fs.ArrivalAirport)
	thr := math.LL2NM(ap.Threshold, fs.NmPerLongitude)
	d := math.Distance2f(math.LL2NM(route[ifIdx].Location, fs.NmPerLongitude), thr) + 2
	crs := ap.FinalApproachCourse(fs.NmPerLongitude, fs.MagneticVariation)
	fs.Position = math.NM2LL(math.Add2f(thr, math.Scale2f(math.HeadingVector(crs), -d)), fs.NmPerLongitude)
	fs.Heading = math.TrueToMagnetic(crs, fs.MagneticVariation)
	// 1,200 feet above a 3 degree path.
	rwy, _ := f.nav.lookup().Runway("KJFK", "22L")
	fs.Altitude = float32(rwy.Elevation+rwy.ThresholdCrossingHeight) + d*ftPerNMOnGlideslope + 1200

	if intent, unable := f.ClearedVisualApproach("22L").(speech.UnableIntent); unable {
		t.Fatalf("ClearedVisualApproach returned unable: %+v", intent)
	}
	wps := av.WaypointArray(f.nav.Waypoints)
	for _, wp := range wps[:len(wps)-2] {
		if wp.FAF() != (wp.Fix == "_22L_3NM_FINAL") {
			t.Errorf("%s: FAF %v, want only the 3 nm final as the FAF", wp.Fix, wp.FAF())
		}
		if ar := wp.AltitudeRestriction(); ar != nil && wp.Fix != "_22L_3NM_FINAL" {
			t.Errorf("%s has altitude restriction %v, want none before the 3 nm final", wp.Fix, ar.Range)
		}
	}
	finalAlt := float32(rwy.Elevation) + 900
	if alt, _, _ := f.nav.TargetAltitude(); alt != finalAlt {
		t.Errorf("target altitude %.0f, want the 3 nm final's %.0f", alt, finalAlt)
	}

	var maxRate float32
	f.StepUntil("passed the 3 nm final", func() bool {
		maxRate = max(maxRate, -fs.AltitudeRate)
		return !slices.Contains(navRouteFixes(f.nav), "_22L_3NM_FINAL")
	})
	if maxRate > 1800 {
		t.Errorf("descended at up to %.0f fpm, want no more than 1800", maxRate)
	}
	if math.Abs(fs.Altitude-finalAlt) > 100 {
		t.Errorf("crossed the 3 nm final at %.0f, want %.0f", fs.Altitude, finalAlt)
	}
}

// TestClearedVisualAlongILSAfterVectorArmsIntercept verifies that issuing
// CVA to an aircraft that was committed to an ILS reference, then vectored
// off, re-arms the intercept state machine (InterceptState = InitialHeading,
// NoPT). Without this, ApproachHeading's gate fails and the
// aircraft just flies the assigned heading through the localizer.
func TestClearedVisualAlongILSAfterVectorArmsIntercept(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectVisualApproach("22L")
	f.DirectFix("ROSLY") // sets InterceptState=OnApproachCourse
	if f.nav.Approach.InterceptState != OnApproachCourse {
		t.Fatalf("setup: InterceptState = %d, want OnApproachCourse", f.nav.Approach.InterceptState)
	}

	// Vector off for sequencing, onto a heading that meets one of the
	// reference's legs. assignHeading resets Cleared/PassedApproachFix but
	// leaves the prior OnApproachCourse intact.
	f.AssignHeading(260, av.TurnClosest)
	if _, onHeading := f.nav.AssignedHeading(); !onHeading {
		t.Fatal("setup: AssignHeading did not register an assigned heading")
	}

	intent := f.ClearedVisualApproach("22L")
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("ClearedVisualApproach returned unable: %+v", intent)
	}

	if !f.nav.Approach.Cleared {
		t.Error("Cleared = false, want true")
	}
	if f.nav.Approach.InterceptState != InitialHeading {
		t.Errorf("InterceptState = %d, want InitialHeading (state machine must be re-armed after vector)",
			f.nav.Approach.InterceptState)
	}
	if !f.nav.Approach.NoPT {
		t.Error("NoPT = false, want true after vectored-to-final clearance")
	}
}

// TestClearedVisualAlongILSAfterAtFixInterceptArmsIntercept covers the
// AEDDYY/I path, where InterceptState is left alone. A subsequent vector +
// CVA must still arm the intercept state machine.
func TestClearedVisualAlongILSAfterAtFixInterceptArmsIntercept(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectVisualApproach("22L")
	intent := f.AtFixIntercept("ROSLY")
	if _, ok := intent.(speech.UnableIntent); ok {
		t.Fatalf("AtFixIntercept returned unable: %+v", intent)
	}

	// Vector off before reaching ROSLY, onto a heading that meets one of
	// the reference's legs (so AtFixInterceptFix is still armed for ROSLY,
	// but a clearance arrives first).
	f.AssignHeading(260, av.TurnClosest)

	if cvaIntent := f.ClearedVisualApproach("22L"); cvaIntent == nil {
		t.Fatal("ClearedVisualApproach returned nil intent")
	} else if _, ok := cvaIntent.(speech.UnableIntent); ok {
		t.Fatalf("ClearedVisualApproach returned unable: %+v", cvaIntent)
	}

	if !f.nav.Approach.Cleared {
		t.Error("Cleared = false, want true")
	}
	if f.nav.Approach.InterceptState != InitialHeading {
		t.Errorf("InterceptState = %d, want InitialHeading",
			f.nav.Approach.InterceptState)
	}
	if !f.nav.Approach.NoPT {
		t.Error("NoPT = false, want true")
	}
}

// TestDirectFixToVisualReferenceAfterClearance covers re-sequencing an
// aircraft that is already cleared for a visual. The clearance installs the
// synthesized route in nav.Waypoints, but a fix on another of the reference
// approach's transitions is still part of the approach; resolving it through
// the global fix database instead would drop the threshold and its landing
// waypoint from the route.
func TestDirectFixToVisualReferenceAfterClearance(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectVisualApproach("22L")
	if intent, unable := f.ClearedVisualApproach("22L").(speech.UnableIntent); unable {
		t.Fatalf("ClearedVisualApproach returned unable: %v", intent)
	}

	// ZOSDO is on the RNAV 22L transition the visual was synthesized from but
	// not on the cleared route.
	f.DirectFix("ZOSDO")

	wps := av.WaypointArray(f.nav.AssignedWaypoints())
	if len(wps) == 0 || wps[0].Fix != "ZOSDO" {
		t.Fatalf("route = %q, want it to start at ZOSDO", wps.Encode())
	}
	if len(wps) < 3 {
		t.Fatalf("route = %q, want the approach route from ZOSDO, not just the fix and the airport",
			wps.Encode())
	}
	if last := wps[len(wps)-2]; !last.HasLandAction() {
		t.Errorf("route = %q, want a landing waypoint before the arrival airport", wps.Encode())
	}
}

// TestClearedVisualWithPendingDirect is the reported-bug regression: "direct
// {fix}, cleared visual approach" issued back to back, so the clearance
// arrives while the pilot is still reading back the direct. The flown route
// must join the approach at the fix, not wherever the aircraft's old heading
// happened to point.
func TestClearedVisualWithPendingDirect(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	// CAPIT is on the RNAV X 22L (a reference of the synthesized visual) but
	// not on the ILS, so the clearance synthesizes a route rather than
	// installing the localizer's.
	f.ExpectVisualApproach("22L")
	f.DirectFix("CAPIT")
	if !f.nav.hasDeferredRoute() {
		t.Fatal("expected the direct to still be pending pilot response")
	}
	if intent, unable := f.ClearedVisualApproach("22L").(speech.UnableIntent); unable {
		t.Fatalf("ClearedVisualApproach returned unable: %v", intent)
	}

	if len(f.nav.Waypoints) < 3 {
		t.Fatalf("waypoints = %v", f.nav.Waypoints)
	}
	capit, ok := db.DB.LookupWaypoint("CAPIT")
	if !ok {
		t.Fatal("CAPIT not in the waypoint database")
	}
	if d := math.NMDistance2LL(f.nav.Waypoints[0].Location, capit); d > 0.05 {
		t.Errorf("route joins %.2f nm from CAPIT; want the join at the fix the aircraft was sent direct to", d)
	}
	if f.nav.DeferredNavHeading != nil {
		t.Error("the clearance consumed the direct, so nothing should be left pending")
	}
	wps := av.WaypointArray(f.nav.Waypoints)
	if last := wps[len(wps)-2]; !last.HasLandAction() {
		t.Errorf("route = %q, want a landing waypoint before the arrival airport", wps.Encode())
	}
}

// TestCrossFixAtVisualReferenceAfterClearance: a crossing restriction at a
// fix on the reference approach must be accepted after a visual clearance
// just as "direct" to it is — the clearance doesn't remove the rest of the
// approach from the route's vocabulary.
func TestCrossFixAtVisualReferenceAfterClearance(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectVisualApproach("22L")
	if intent, unable := f.ClearedVisualApproach("22L").(speech.UnableIntent); unable {
		t.Fatalf("ClearedVisualApproach returned unable: %v", intent)
	}

	ar := av.MakeAtAltitudeRestriction(3000)
	if intent, unable := f.nav.CrossFixAt("ZOSDO", &ar, nil, f.temp()).(speech.UnableIntent); unable {
		t.Fatalf("CrossFixAt(ZOSDO) returned unable: %v", intent)
	}
}

// TestClearedVisualApproachDoesNotMutateApproach checks that clearing a
// visual leaves the assigned av.Approach untouched. For a named visual the
// assigned approach is the airport's own object (and also serves as the
// clearance's reference), so writing the flown route into it would corrupt
// the approach for every later aircraft.
func TestClearedVisualApproachDoesNotMutateApproach(t *testing.T) {
	nmPerLong := float32(60)
	ap := &av.Approach{
		Id:        "RIV",
		FullName:  "River Visual Runway 36",
		Type:      av.VisualApproach,
		Runway:    "36",
		Threshold: math.NM2LL([2]float32{0, 0}, nmPerLong),
		Waypoints: []av.WaypointArray{{
			{Fix: "FERGI", Location: math.NM2LL([2]float32{0, -20}, nmPerLong)},
			{Fix: "DARIC", Location: math.NM2LL([2]float32{0, -10}, nmPerLong)},
			{Fix: "_36_THRESHOLD", Location: math.NM2LL([2]float32{0, 0}, nmPerLong)},
		}},
	}

	n := Nav{
		Instructions: Instructions{
			Approach: Approach{
				Assigned:         ap,
				AssignedId:       "RIV",
				VisualReferences: []*av.Approach{ap},
			},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: FlightState{
			Position:       math.NM2LL([2]float32{3, -8}, nmPerLong),
			Heading:        270, // pointed at the final
			IAS:            180,
			NmPerLongitude: nmPerLong,
			ArrivalAirport: av.Waypoint{Fix: "KTEST"},
		},
	}

	if intent, unable := n.ClearedVisualApproach(nil, "").(speech.UnableIntent); unable {
		t.Fatalf("ClearedVisualApproach returned unable: %v", intent)
	}

	if len(ap.Waypoints) != 1 {
		t.Fatalf("approach has %d routes after clearance, want 1", len(ap.Waypoints))
	}
	fixes := util.MapSlice(ap.Waypoints[0], func(wp av.Waypoint) string { return wp.Fix })
	if !slices.Equal(fixes, []string{"FERGI", "DARIC", "_36_THRESHOLD"}) {
		t.Errorf("approach route = %v after clearance; the clearance must not write into the approach", fixes)
	}

	// The full approach is still addressable: a later "direct DARIC" must
	// resolve on the approach, not the global fix database.
	wps, source, err := n.directFixWaypoints("DARIC")
	if err != nil || len(wps) < 2 || wps[0].Fix != "DARIC" || source != waypointSourceApproach {
		t.Errorf("directFixWaypoints(DARIC) = %v, %v, %v; want the approach route from DARIC", wps, source, err)
	}
}

// TestExpectApproachKeepsPendingDirect: expect-approach with runway waypoints
// that share no fix with the aircraft's route used to freeze the present
// heading and throw away a pending direct; the direct is the controller's
// newest instruction and must survive so the clearance can join the approach
// from it.
func TestExpectApproachKeepsPendingDirect(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.DirectFix("LEFER")
	if !f.nav.hasDeferredRoute() {
		t.Fatal("expected the direct to still be pending pilot response")
	}

	rwWps := map[av.RunwayID]av.WaypointArray{"22L": {{Fix: "ZZTOP"}, {Fix: "ZZBOT"}}}
	f.expectApproachAt(f.makeAirport(), "_VIS22L", rwWps)

	if !f.nav.hasDeferredRoute() || f.nav.DeferredNavHeading.Waypoints[0].Fix != "LEFER" {
		t.Error("the pending direct should survive expect-approach")
	}
	if f.nav.Heading.Assigned != nil {
		t.Errorf("heading frozen at %v; the aircraft should keep its pending direct instead",
			*f.nav.Heading.Assigned)
	}
}

// TestExpectVisualApproachResetsExpectApproachState verifies that EVA after
// a prior ExpectApproach clears any stale ILS state (InterceptState,
// AtFixInterceptFix, etc.).
func TestExpectVisualApproachResetsExpectApproachState(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000 ROSLY/a3000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
	})

	f.ExpectApproach("I22L")
	f.AtFixIntercept("ROSLY")
	if f.nav.Approach.AtFixInterceptFix == "" {
		t.Fatal("setup error: AtFixInterceptFix not set")
	}

	f.ExpectVisualApproach("22L")

	if f.nav.Approach.AtFixInterceptFix != "" {
		t.Errorf("AtFixInterceptFix = %q after EVA, want \"\"", f.nav.Approach.AtFixInterceptFix)
	}
	if f.nav.Approach.AssignedId != "_VIS22L" {
		t.Errorf("AssignedId = %q, want _VIS22L", f.nav.Approach.AssignedId)
	}
}

// TestInterceptApproachUnderEVAOnHeadingMentionsLocalizer verifies that
// "intercept the localizer" issued while on a heading under a synthesized
// visual approach with an ILS reference yields an intent whose readback
// will mention the localizer.
func TestInterceptApproachUnderEVAOnHeadingMentionsLocalizer(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
		AssignedAltitude: 5000,
	})

	f.ExpectVisualApproach("22L")
	f.AssignHeading(250, av.TurnLeft)

	intent := f.InterceptApproach()
	ai, ok := intent.(speech.ApproachIntent)
	if !ok {
		t.Fatalf("InterceptApproach returned %T, want ApproachIntent", intent)
	}
	if ai.Type != speech.ApproachIntercept {
		t.Errorf("Type = %v, want ApproachIntercept", ai.Type)
	}
	if !ai.HasLocalizer {
		t.Error("HasLocalizer = false, want true")
	}
}

// TestGetApproachPopulatesVisualReferencesForNamedVisual verifies that
// looking up a named VisualApproach (e.g., a charted "Mount Vernon Visual
// Runway 1") populates VisualReferences with itself, so that a subsequent
// ClearedApproach can synthesize a route from those waypoints rather than
// failing with "we don't know runway X".
func TestGetApproachPopulatesVisualReferencesForNamedVisual(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
	})

	named := &av.Approach{
		Id:       "MTV",
		FullName: "Mount Vernon Visual Runway 22L",
		Type:     av.VisualApproach,
		Runway:   "22L",
		Waypoints: []av.WaypointArray{{
			{Fix: "MTV1", Location: math.NM2LL([2]float32{-10, -10}, f.nav.FlightState.NmPerLongitude)},
			{Fix: "MTV2", Location: math.NM2LL([2]float32{-5, -5}, f.nav.FlightState.NmPerLongitude)},
		}},
	}
	airport := &av.Airport{Approaches: map[string]*av.Approach{"MTV": named}}

	ap, refs, err := f.nav.getApproach(airport, "MTV")
	if err != nil {
		t.Fatalf("getApproach(MTV) error: %v", err)
	}
	if ap != named {
		t.Errorf("getApproach returned wrong approach")
	}
	if len(refs) != 1 || refs[0] != named {
		t.Errorf("VisualReferences = %v, want %v", refs, []*av.Approach{named})
	}
}

// TestVisualStraightInWithoutApproaches checks the visual approach to KHWV
// 24, which no approach lands on, so that it is flown straight in along the
// extended centerline. Aircraft intercept the centerline from a heading,
// inside and beyond the straight-in course's 10 nm, and join it from a
// downwind. Each crosses the threshold lined up with the runway.
func TestVisualStraightInWithoutApproaches(t *testing.T) {
	for _, ap := range db.DB.Airports["KHWV"].Approaches {
		if ap.Runway == "24" {
			t.Fatalf("the CIFP now has an approach to KHWV 24; test a runway that has none")
		}
	}
	rwy, ok := av.LookupRunway(db.Lookups{}, "KHWV", "24")
	if !ok {
		t.Fatal("KHWV 24 not found")
	}
	opp, ok := av.LookupOppositeRunway(db.Lookups{}, "KHWV", "24")
	if !ok {
		t.Fatal("KHWV 6 not found")
	}
	magVar, err := db.DB.MagneticGrid.Lookup(rwy.Threshold)
	if err != nil {
		t.Fatal(err)
	}
	landing := float32(math.Heading2LL(rwy.Threshold, opp.Threshold))

	for _, tc := range []struct {
		name         string
		out, lateral float32 // nm out along the final and to its right, looking in the landing direction
		hdgOffset    float32 // degrees from the landing direction
		alt          float32
	}{
		{"intercepting 6 nm out", 11, 3, -30, 3000},
		{"intercepting 15 nm out", 20, 3, -30, 5000},
		{"on a left downwind abeam the threshold", 0, -3, 180, 2500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := math.Offset2LL(rwy.Threshold, math.TrueHeading(math.NormalizeHeading(landing+180)), tc.out)
			p = math.Offset2LL(p, math.TrueHeading(math.NormalizeHeading(landing+90)), tc.lateral)
			hdg := math.TrueToMagnetic(math.TrueHeading(math.NormalizeHeading(landing+tc.hdgOffset)), magVar)
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        p.DMSString(),
				DepartureAirport: "KBOS",
				ArrivalAirport:   "KHWV",
				AircraftType:     "C172",
				InitialAltitude:  tc.alt,
				InitialSpeed:     110,
				AssignedAltitude: tc.alt,
				InitialHeading:   float32(hdg),
			})
			if u, unable := f.ExpectVisualApproach("24").(speech.UnableIntent); unable {
				t.Fatalf("expect refused: %v", u)
			}
			if u, unable := f.ClearedVisualApproach("24").(speech.UnableIntent); unable {
				t.Fatalf("clearance refused: %v", u)
			}

			nmPerLong := f.nav.FlightState.NmPerLongitude
			thr := math.LL2NM(rwy.Threshold, nmPerLong)
			centerline := math.Add2f(thr, math.HeadingVector(math.TrueHeading(landing)))
			f.StepUntil("reached the threshold", func() bool {
				fs := &f.nav.FlightState
				d := math.NMDistance2LL(fs.Position, rwy.Threshold)
				if off := math.SignedPointLineDistance(math.LL2NM(fs.Position, nmPerLong), thr, centerline); d < 2 && math.Abs(off) > 0.15 {
					t.Fatalf("%.2f nm off the centerline %.1f nm out", math.Abs(off), d)
				}
				return d < 0.2
			})
			if agl := f.nav.FlightState.Altitude - float32(rwy.Elevation); agl > 300 {
				t.Errorf("%.0f feet above the runway at the threshold", agl)
			}
		})
	}
}

func TestGetApproachSynthesizesVisualFromNDB(t *testing.T) {
	ndb, ok := db.DB.Airports["KAWO"].Approaches["N34"]
	if !ok {
		t.Fatal("missing KAWO N34 approach")
	}
	airport := &av.Airport{Approaches: map[string]*av.Approach{"N34": &ndb}}
	n := Nav{FlightState: FlightState{ArrivalAirport: av.Waypoint{Fix: "KAWO"}}}
	ap, refs, err := n.getApproach(airport, "_VIS34")
	if err != nil {
		t.Fatalf("getApproach(_VIS34): %v", err)
	}
	if ap.Type != av.VisualApproach || ap.Runway != "34" || len(ap.Waypoints) == 0 {
		t.Fatalf("expected visual approach to runway 34 with reference routes, got %+v", ap)
	}
	if len(refs) != 1 || refs[0] != &ndb {
		t.Errorf("expected N34 as the sole visual reference, got %v", refs)
	}
}

// TestSelectVisualReferencesPrioritization verifies that ILS/Localizer are
// always included, and the visual-style component is picked by priority:
// VisualApproach > VOR > NDB > RNAV > ChartedVisual.
func TestSelectVisualReferencesPrioritization(t *testing.T) {
	mk := func(ty av.ApproachType, rwy av.RunwayID) *av.Approach {
		return &av.Approach{Type: ty, Runway: rwy}
	}
	hasType := func(refs []*av.Approach, ty av.ApproachType) bool {
		for _, r := range refs {
			if r.Type == ty {
				return true
			}
		}
		return false
	}

	tests := []struct {
		name     string
		approach map[string]*av.Approach
		want     []av.ApproachType // expected types present (order-insensitive)
		notWant  []av.ApproachType // types that must not be present
	}{
		{
			name: "ILS and Visual together",
			approach: map[string]*av.Approach{
				"I22L": mk(av.ILSApproach, "22L"),
				"V22L": mk(av.VisualApproach, "22L"),
				"R22L": mk(av.RNAVApproach, "22L"),
			},
			want:    []av.ApproachType{av.ILSApproach, av.VisualApproach},
			notWant: []av.ApproachType{av.RNAVApproach},
		},
		{
			name: "ILS only — used alone",
			approach: map[string]*av.Approach{
				"I22L": mk(av.ILSApproach, "22L"),
			},
			want:    []av.ApproachType{av.ILSApproach},
			notWant: nil,
		},
		{
			name: "no ILS, VOR + RNAV — VOR wins by priority",
			approach: map[string]*av.Approach{
				"V22L": mk(av.VORApproach, "22L"),
				"R22L": mk(av.RNAVApproach, "22L"),
			},
			want:    []av.ApproachType{av.VORApproach},
			notWant: []av.ApproachType{av.RNAVApproach, av.ILSApproach},
		},
		{
			name: "no ILS, no VOR, RNAV + Charted — RNAV wins",
			approach: map[string]*av.Approach{
				"R22L":   mk(av.RNAVApproach, "22L"),
				"BVL22L": mk(av.ChartedVisualApproach, "22L"),
			},
			want:    []av.ApproachType{av.RNAVApproach},
			notWant: []av.ApproachType{av.ChartedVisualApproach},
		},
		{
			name: "different runway base ignored",
			approach: map[string]*av.Approach{
				"I31R": mk(av.ILSApproach, "31R"),
			},
			want:    nil,
			notWant: []av.ApproachType{av.ILSApproach},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			refs := selectVisualReferences(&av.Airport{Approaches: tt.approach}, "22L")
			for _, ty := range tt.want {
				if !hasType(refs, ty) {
					t.Errorf("missing %v in references; got %d refs", ty, len(refs))
				}
			}
			for _, ty := range tt.notWant {
				if hasType(refs, ty) {
					t.Errorf("unexpected %v in references", ty)
				}
			}
			if len(tt.want) == 0 && len(refs) != 0 {
				t.Errorf("expected empty references, got %d", len(refs))
			}
		})
	}
}

// TestClearedVisualReissuedDoesNotRecomputeRoute verifies that a re-issued
// CVA on an already-cleared visual approach is a no-op for the route — it
// re-acknowledges the clearance without rebuilding the descent geometry.
func TestClearedVisualReissuedDoesNotRecomputeRoute(t *testing.T) {
	f := NewArrivalFlight(t, ArrivalConfig{
		Waypoints:        "HAUPT/a6000 LEFER/a4000",
		DepartureAirport: "KMCO",
		ArrivalAirport:   "KJFK",
		AircraftType:     "A320",
		InitialAltitude:  5000,
		InitialSpeed:     210,
	})

	f.ExpectVisualApproach("22L")
	if intent := f.ClearedVisualApproach("22L"); intent == nil {
		t.Fatal("first CVA returned nil intent")
	}
	if !f.nav.Approach.Cleared {
		t.Fatal("setup: approach not cleared after first CVA")
	}

	before := slices.Clone(f.nav.Waypoints)
	beforeAp := f.nav.Approach.Assigned

	if intent := f.ClearedVisualApproach("22L"); intent == nil {
		t.Fatal("second CVA returned nil intent")
	}

	if f.nav.Approach.Assigned != beforeAp {
		t.Error("Assigned was rebuilt by second CVA")
	}
	if len(f.nav.Waypoints) != len(before) {
		t.Errorf("Waypoints length changed: before=%d after=%d", len(before), len(f.nav.Waypoints))
	} else {
		for i := range before {
			if before[i].Fix != f.nav.Waypoints[i].Fix ||
				before[i].Location != f.nav.Waypoints[i].Location {
				t.Errorf("Waypoint[%d] mutated: before=%+v after=%+v", i, before[i], f.nav.Waypoints[i])
			}
		}
	}
}

// visualApproachTo returns the visual approach to rwy that the sim
// synthesizes from references: the runway's geometry and every reference
// route.
func visualApproachTo(rwy av.Runway, references ...*av.Approach) *av.Approach {
	var routes []av.WaypointArray
	for _, ref := range references {
		routes = append(routes, ref.Waypoints...)
	}
	return &av.Approach{
		Id:                "_VIS" + string(rwy.Id),
		Type:              av.VisualApproach,
		Runway:            rwy.Id,
		FullName:          "Visual Approach Runway " + string(rwy.Id),
		Threshold:         rwy.Threshold,
		OppositeThreshold: math.Offset2LL(rwy.Threshold, math.TrueHeading(rwy.Heading), 1),
		Waypoints:         routes,
	}
}

func fafWaypoint(fix string, loc math.Point2LL) av.Waypoint {
	wp := av.Waypoint{Fix: fix, Location: loc}
	wp.SetFAF(true)
	return wp
}

// onHeading puts n on the assigned heading hdg, flying at 180 knots as an
// A320, as a vectored aircraft that the intercept logic can predict a turn
// for.
func onHeading(n *Nav, hdg math.MagneticHeading) {
	db.InitDB()
	n.Perf = db.DB.AircraftPerformance["A320"]
	n.FlightState.IAS = 180
	n.FlightState.Heading = hdg
	n.Heading.Assigned = &hdg
}

// directTo puts n on its way direct to wp, a fix of one of its visual
// approach's references.
func directTo(n *Nav, wp av.Waypoint) {
	n.Waypoints = []av.Waypoint{wp, n.FlightState.ArrivalAirport}
}

//go:fix inline
func ptr[T any](v T) *T {
	return new(v)
}

func TestVisualApproachWaypoints(t *testing.T) {
	// Runway 36 at (0,0), heading 360 (north). Centerline extends south.
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	// Test positions sit near lat=0, so nmPerLong must match
	// math.NMPerLongitudeAt(pos) ≈ 60 for the ray/route helpers to project
	// coordinates consistently with the rest of the nav pipeline.
	nmPerLong := float32(60)

	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	tests := []struct {
		name         string
		pos          math.Point2LL
		heading      math.MagneticHeading
		assigned     *math.MagneticHeading
		deferredFix  *math.Point2LL // "direct {fix}" the pilot hasn't turned for yet
		wantNil      bool           // expect go-around (nil)
		wantFirstFix string
	}{
		{
			name:         "Aligned on centerline, 8nm south",
			pos:          math.Point2LL{0, -8.0 / 60}, // 8nm south
			heading:      360,                         // heading north
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			name:         "Slightly offset (1nm east), 8nm south",
			pos:          math.Point2LL{1.0 / nmPerLong, -8.0 / 60}, // 1nm east, 8nm south
			heading:      360,
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			name:         "Offset 3nm east, pointed at field — FAF first",
			pos:          math.Point2LL{3.0 / nmPerLong, -8.0 / 60},
			heading:      360,
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			// A downwind: the aircraft turns base right away onto the
			// final abeam it.
			name:         "Offset 3nm west, pointed away from field — turn base",
			pos:          math.Point2LL{-3.0 / nmPerLong, -8.0 / 60},
			heading:      180,
			wantFirstFix: "_36_FINAL_TURN",
		},
		{
			name:         "Assigned heading intercepts inside FAF — FAF first",
			pos:          math.Point2LL{3.0 / nmPerLong, -5.0 / 60},
			heading:      360,
			assigned:     ptr(math.MagneticHeading(315)),
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			// The fix isn't one of the reference's, so the aircraft isn't
			// joining the reference there; it flies to the final.
			name:         "Pending direct to a point on final — fly to the 3 nm final",
			pos:          math.Point2LL{3.0 / nmPerLong, -8.0 / 60},
			heading:      90, // pointed away from the final
			deferredFix:  &math.Point2LL{0, -6.0 / 60},
			wantFirstFix: "_36_3NM_FINAL",
		},
		{
			// Past the runway and flying away from it, the aircraft gets
			// onto a downwind and flies the pattern back to the final.
			name:         "Behind threshold, flying away — downwind",
			pos:          math.Point2LL{0, 1.0 / 60}, // 1nm north of threshold
			heading:      360,
			wantFirstFix: "_36_DOWNWIND",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := Nav{
				Instructions: Instructions{
					Approach: Approach{
						AssignedId: "_VIS36",
						Assigned: &av.Approach{
							Type:     av.VisualApproach,
							Runway:   "36",
							FullName: "Visual Approach Runway 36",
						},
					},
				},
				Perf: db.DB.AircraftPerformance["A320"],
				FlightState: FlightState{
					Position:          tt.pos,
					Heading:           tt.heading,
					Altitude:          2500,
					IAS:               180,
					NmPerLongitude:    nmPerLong,
					MagneticVariation: 0,
					ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
				},
			}
			if tt.assigned != nil {
				onHeading(&n, *tt.assigned)
				n.FlightState.Heading = tt.heading
			}
			if tt.deferredFix != nil {
				n.DeferredNavHeading = &DeferredNavHeading{
					Waypoints: []av.Waypoint{{Fix: "DCTFIX", Location: *tt.deferredFix}},
				}
			}

			n.Approach.AssignedId = "_VIS36"
			n.Approach.Assigned = visualApproachTo(rwy, reference)
			n.Approach.VisualReferences = []*av.Approach{reference}
			intent := n.ClearedVisualApproach(nil, "")
			if tt.wantNil {
				if _, unable := intent.(speech.UnableIntent); !unable {
					t.Fatalf("expected UnableIntent, got %T: %v", intent, intent)
				}
				return
			}
			if _, unable := intent.(speech.UnableIntent); unable {
				t.Fatalf("unexpected UnableIntent: %v", intent)
			}

			wps := n.Waypoints
			if len(wps) < 2 {
				t.Fatalf("expected at least 2 waypoints, got %d: %v", len(wps), waypointFixes(wps))
			}
			if wps[0].Fix != tt.wantFirstFix {
				t.Errorf("first waypoint = %q, want %q; all waypoints: %v", wps[0].Fix, tt.wantFirstFix, waypointFixes(wps))
			}
			if tt.wantFirstFix == "_36_FINAL_TURN" && wps[1].Fix != "_36_3NM_FINAL" {
				t.Errorf("second waypoint = %q, want _36_3NM_FINAL; all waypoints: %v", wps[1].Fix, waypointFixes(wps))
			}

			if tt.wantFirstFix == "_36_FINAL_TURN" {
				if finalNM := math.LL2NM(wps[0].Location, nmPerLong); math.Abs(finalNM[0]) > 0.05 || math.Abs(finalNM[1]+8) > 0.05 {
					t.Errorf("final turn = %.2f, %.2f; want abeam the aircraft at 0.00, -8.00", finalNM[0], finalNM[1])
				}
			}

			// The threshold (with Land set) should be second-to-last,
			// followed by the arrival airport.
			if got := wps[len(wps)-1].Fix; got != "KTEST" {
				t.Errorf("last waypoint = %q, want arrival airport KTEST", got)
			}
			threshold := wps[len(wps)-2]
			if threshold.Fix != "_36_THRESHOLD" {
				t.Errorf("penultimate waypoint = %q, want _36_THRESHOLD", threshold.Fix)
			}
			if !threshold.HasLandAction() {
				t.Error("threshold waypoint should have Land=true")
			}
			if !threshold.FlyOver() {
				t.Error("threshold waypoint should have FlyOver=true")
			}

			// 3nm final should be 3 nm from the threshold on the centerline
			// and have an "at" altitude restriction.
			var final3nm av.Waypoint
			for _, wp := range wps {
				if wp.Fix == "_36_3NM_FINAL" {
					final3nm = wp
				}
			}
			if p := math.LL2NM(final3nm.Location, nmPerLong); math.Abs(p[0]) > 0.05 || math.Abs(p[1]+3) > 0.05 {
				t.Errorf("3nm final = %.2f, %.2f; want 0.00, -3.00", p[0], p[1])
			}
			if alt := final3nm.AltitudeRestriction(); alt == nil {
				t.Error("3nm final should have an altitude restriction")
			} else if alt.Range[0] == 0 || alt.Range[0] != alt.Range[1] {
				t.Errorf("3nm final altitude should be 'at' (range[0]==range[1]), got %v", alt.Range)
			}
		})
	}
}

func TestVisualApproachWaypointsUseReferenceApproachDogleg(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.VORApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			{Fix: "ASALT", Location: math.NM2LL([2]float32{-6, -8}, nmPerLong)},
			{Fix: "ZADUD", Location: math.NM2LL([2]float32{-6, -3}, nmPerLong)},
			{Fix: "WIRKO", Location: math.NM2LL([2]float32{-2, -3}, nmPerLong)},
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	n := Nav{
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: FlightState{
			Position:          math.NM2LL([2]float32{-9, -5}, nmPerLong),
			Heading:           180,
			IAS:               180,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	_ = n.ClearedVisualApproach(nil, "")

	// Flying away from the runway with no reference fix in reach of a
	// pattern and no straight final to turn onto, the aircraft turns to
	// its projection onto the nearest reference and flies the dogleg from
	// there.
	if len(n.Waypoints) < 5 {
		t.Fatalf("expected projection, intermediate dogleg fixes, 3nm final, and threshold; got %v", waypointFixes(n.Waypoints))
	}
	if n.Waypoints[0].Fix != "_36_PROJECTION" {
		t.Fatalf("first waypoint = %q, want projection; route %v", n.Waypoints[0].Fix, waypointFixes(n.Waypoints))
	}
	projectionNM := math.LL2NM(n.Waypoints[0].Location, nmPerLong)
	if math.Abs(projectionNM[0]-(-6)) > 0.05 || math.Abs(projectionNM[1]-(-5)) > 0.05 {
		t.Fatalf("projection = %.2f, %.2f; want near -6, -5", projectionNM[0], projectionNM[1])
	}
	if n.Waypoints[1].Fix != "ZADUD" || n.Waypoints[2].Fix != "WIRKO" {
		t.Fatalf("expected dogleg fixes after projection, got %v", waypointFixes(n.Waypoints))
	}
	finalIdx := slices.IndexFunc(n.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "_36_3NM_FINAL" })
	if finalIdx == -1 {
		t.Fatalf("missing route-equivalent 3nm final in %v", waypointFixes(n.Waypoints))
	}
	finalNM := math.LL2NM(n.Waypoints[finalIdx].Location, nmPerLong)
	if math.Abs(finalNM[0]-(-1.66)) > 0.1 || math.Abs(finalNM[1]-(-2.50)) > 0.1 {
		t.Fatalf("3nm final = %.2f, %.2f; want a point along the WIRKO-threshold segment, not runway centerline",
			finalNM[0], finalNM[1])
	}
}

// TestVisualApproachFAFIsThe3NMFinal checks that the 3 nm final is a visual's
// final approach fix wherever the aircraft is against the 3 degree path at
// its join, and that the join carries no altitude of its own: the aircraft
// descends in one straight line to the 3 nm final.
func TestVisualApproachFAFIsThe3NMFinal(t *testing.T) {
	for _, tc := range []struct {
		name      string
		elevation int
		joinNM    float32 // the join's distance from the threshold
		altitude  float32
	}{
		{name: "above the path", elevation: 0, joinNM: 8, altitude: 5000},
		{name: "below the path", elevation: 100, joinNM: 14, altitude: 3000},
		{name: "low", elevation: 0, joinNM: 6, altitude: 800},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rwy := av.Runway{
				Id:                      "36",
				Heading:                 360,
				Threshold:               math.Point2LL{0, 0},
				Elevation:               tc.elevation,
				ThresholdCrossingHeight: 50,
			}
			setupTestRunway(t, "KTEST", rwy)

			nmPerLong := float32(60)
			joinFix := av.Waypoint{Fix: "JOIN36", Location: math.Point2LL{0, -tc.joinNM / 60}}
			reference := &av.Approach{
				Type:      av.ILSApproach,
				Runway:    "36",
				Threshold: rwy.Threshold,
				Waypoints: []av.WaypointArray{{
					fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
					joinFix,
					{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
				}},
			}

			// Flying direct to JOIN36, 1 nm short of it on the centerline.
			n := Nav{
				FlightState: FlightState{
					Position:          math.Point2LL{1.0 / nmPerLong, -(tc.joinNM + 1) / 60},
					Altitude:          tc.altitude,
					NmPerLongitude:    nmPerLong,
					MagneticVariation: 0,
					ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
				},
			}
			directTo(&n, joinFix)

			n.Approach.AssignedId = "_VIS36"
			n.Approach.Assigned = visualApproachTo(rwy, reference)
			n.Approach.VisualReferences = []*av.Approach{reference}
			intent := n.ClearedVisualApproach(nil, "")
			if _, unable := intent.(speech.UnableIntent); unable {
				t.Fatalf("unexpected UnableIntent: %v", intent)
			}

			join := n.Waypoints[0]
			if join.FAF() {
				t.Errorf("join waypoint %q should not be the FAF; got %v", join.Fix, waypointFixes(n.Waypoints))
			}
			if ar := join.AltitudeRestriction(); ar != nil {
				t.Errorf("join altitude = %v, want none", ar.Range)
			}

			finalIdx := slices.IndexFunc(n.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "_36_3NM_FINAL" })
			if finalIdx == -1 {
				t.Fatalf("expected _36_3NM_FINAL waypoint; got %v", waypointFixes(n.Waypoints))
			}
			if !n.Waypoints[finalIdx].FAF() {
				t.Error("_36_3NM_FINAL should be the FAF")
			}
			if ar := n.Waypoints[finalIdx].AltitudeRestriction(); ar == nil {
				t.Error("_36_3NM_FINAL should have an altitude restriction")
			} else if want := float32(tc.elevation + 900); ar.Range[0] != want || ar.Range[1] != want {
				t.Errorf("_36_3NM_FINAL altitude = %v, want at %.0f (elev+900)", ar.Range, want)
			}
		})
	}
}

func TestVisualApproachPreservesAssignedDescent(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               0,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	// Aircraft at 5000 ft with controller-assigned descent to 3000. The
	// clearance keeps the unfinished descent as the cleared altitude, as an
	// instrument approach does once the aircraft is established.
	assigned := float32(3000)
	n := Nav{
		Instructions: Instructions{
			Altitude: Altitude{Assigned: &assigned},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: FlightState{
			Position:          math.Point2LL{1.0 / nmPerLong, -14.0 / 60},
			Heading:           270,
			IAS:               180,
			Altitude:          5000,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	intent := n.ClearedVisualApproach(nil, "")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected UnableIntent: %v", intent)
	}

	if n.Altitude.Assigned != nil {
		t.Errorf("nav.Altitude.Assigned = %v, want nil after the visual approach clearance", *n.Altitude.Assigned)
	}
	if c := n.Altitude.Cleared; c == nil || *c != (ClearedAltitude{Altitude: 3000}) {
		t.Errorf("nav.Altitude.Cleared = %+v, want the 3000 descent", c)
	}
}

func TestVisualApproachDropsNonDescentAssignment(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               0,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	// Aircraft level at 3000, with a stale "maintain 3000" assignment from earlier.
	// The visual clearance should drop that assignment so it doesn't shadow the
	// visual's profile via TargetAltitude.activeAssignedAltitude.
	maintain := float32(3000)
	n := Nav{
		Instructions: Instructions{
			Altitude: Altitude{Assigned: &maintain, ActiveAssigned: &maintain},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: FlightState{
			Position:          math.Point2LL{1.0 / nmPerLong, -14.0 / 60},
			Heading:           270,
			IAS:               180,
			Altitude:          3000,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	intent := n.ClearedVisualApproach(nil, "")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected UnableIntent: %v", intent)
	}

	if n.Altitude.Assigned != nil {
		t.Errorf("nav.Altitude.Assigned = %v, want nil for non-descent maintain assignment", *n.Altitude.Assigned)
	}
	if n.Altitude.ActiveAssigned != nil {
		t.Errorf("nav.Altitude.ActiveAssigned = %v, want nil for non-descent maintain assignment", *n.Altitude.ActiveAssigned)
	}
}

func TestVisualApproachPreservesPendingDescent(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               0,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	// Aircraft at 5000 ft; a "descend and maintain 3000" was just issued and is
	// still pending activation (Assigned=3000 but ActivateAt is in the future).
	// The visual clearance must preserve the pending descent so it activates as
	// scheduled rather than getting dropped.
	pendingDescent := float32(3000)
	currentLevel := float32(5000)
	n := Nav{
		Instructions: Instructions{
			Altitude: Altitude{
				Assigned:       &pendingDescent,
				ActiveAssigned: &currentLevel,
				ActivateAt:     NewTime(time.Now().Add(5 * time.Second)),
			},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: FlightState{
			Position:          math.Point2LL{1.0 / nmPerLong, -14.0 / 60},
			Heading:           270,
			IAS:               180,
			Altitude:          5000,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	intent := n.ClearedVisualApproach(nil, "")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected UnableIntent: %v", intent)
	}

	if n.Altitude.Assigned == nil || *n.Altitude.Assigned != 3000 {
		t.Errorf("nav.Altitude.Assigned = %v, want preserved pending 3000", n.Altitude.Assigned)
	}
	if n.Altitude.ActivateAt.IsZero() {
		t.Error("nav.Altitude.ActivateAt should remain non-zero so the pending descent still activates")
	}
}

func TestVisualApproachDescentStopsAtProfileFloor(t *testing.T) {
	// High-elevation runway exaggerates the case: profile floor is 5000 + 900 =
	// 5900 ft, so a "descend and maintain 4500" assignment is below it.
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               5000,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}

	// Aircraft at 7000 ft assigned 4500 ft. The _3NM_FINAL anchor sits at the
	// profile floor of 5900 ft. The clearance keeps the descent, which ends at
	// that floor, as a controller's descent ends at an approach's minimums.
	belowProfile := float32(4500)
	n := Nav{
		Instructions: Instructions{
			Altitude: Altitude{Assigned: &belowProfile, ActiveAssigned: &belowProfile},
		},
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: FlightState{
			Position:          math.Point2LL{1.0 / nmPerLong, -8.0 / 60},
			Heading:           270,
			IAS:               180,
			Altitude:          7000,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}
	intent := n.ClearedVisualApproach(nil, "")
	if _, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected UnableIntent: %v", intent)
	}

	if c := n.Altitude.Cleared; c == nil || *c != (ClearedAltitude{Altitude: 4500}) {
		t.Errorf("nav.Altitude.Cleared = %+v, want the 4500 descent", c)
	}
	if alt, _, _ := n.TargetAltitude(); alt < 5900 {
		t.Errorf("target altitude %.0f, want no lower than the profile floor of 5900", alt)
	}

	// Sanity: _3NM_FINAL is the FAF. If something changes that and an
	// in-route restriction takes over, the floor above no longer comes from
	// it and the test loses its meaning — fail loudly so it's noticed.
	finalIdx := slices.IndexFunc(n.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "_36_3NM_FINAL" })
	if finalIdx == -1 || !n.Waypoints[finalIdx].FAF() {
		t.Fatalf("expected _36_3NM_FINAL with FAF; got %v", waypointFixes(n.Waypoints))
	}
}

func TestVisualApproachFollowingTrafficTurnsBase(t *testing.T) {
	// Runway 36 at (0,0), heading 360 (north). Centerline extends south.
	setupTestRunway(t, "KTEST", av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	})

	nmPerLong := float32(60)                           // at latitude 0
	acPos := math.Point2LL{3.0 / nmPerLong, -8.0 / 60} // east of final, south of the threshold
	trafficPos := math.Point2LL{0, -5.0 / 60}          // traffic already established on final

	n := Nav{
		Instructions: Instructions{
			Approach: Approach{
				AssignedId: "V36",
				Assigned:   &av.Approach{Type: av.ChartedVisualApproach, Runway: "36"},
			},
		},
		FlightState: FlightState{
			Position:          acPos,
			Heading:           360,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: math.Point2LL{0, 0},
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "RW36", Location: math.Point2LL{0, 0}},
		}},
	}
	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = &av.Approach{Type: av.VisualApproach, Runway: "36", FullName: "Visual Approach Runway 36"}
	n.Approach.VisualReferences = []*av.Approach{reference}
	_ = n.ClearedVisualApproach(&FollowTraffic{Position: trafficPos}, "")

	wps := n.Waypoints
	if len(wps) != 4 {
		t.Fatalf("expected follow traffic, 3nm final, threshold, airport; got %d: %v", len(wps), waypointFixes(wps))
	}
	if wps[0].Fix != "_36_FOLLOW_TRAFFIC" {
		t.Fatalf("first waypoint = %q, want _36_FOLLOW_TRAFFIC", wps[0].Fix)
	}

	joinNM := math.LL2NM(wps[0].Location, nmPerLong)
	if math.Abs(joinNM[0]) > 0.05 {
		t.Errorf("follow-traffic waypoint should be on centerline, x=%.2f", joinNM[0])
	}

	bearingToJoin := math.Heading2LL(acPos, wps[0].Location)
	if math.HeadingDifference(bearingToJoin, math.TrueHeading(315)) > 1 {
		t.Errorf("follow-traffic route should turn base toward traffic; bearing %.1f", bearingToJoin)
	}
}

func TestVisualApproachFollowingTrafficCopiesRemainingTrafficRoute(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KTEST", av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               airportLoc,
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	})

	nmPerLong := float32(60) // at latitude 0
	trafficPos := math.NM2LL([2]float32{0, -4}, nmPerLong)
	final3NM := av.Waypoint{Fix: "_36_3NM_FINAL", Location: math.NM2LL([2]float32{0, -3}, nmPerLong)}
	threshold := av.Waypoint{Fix: "RW36", Location: airportLoc}

	n := Nav{
		FlightState: FlightState{
			Position:          math.NM2LL([2]float32{3, -8}, nmPerLong),
			Heading:           360,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}
	threshold.MergeActions(av.WaypointActions{Land: true})
	trafficRoute := av.WaypointArray{final3NM, threshold, n.FlightState.ArrivalAirport}
	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = &av.Approach{Type: av.VisualApproach, Runway: "36", FullName: "Visual Approach Runway 36"}
	_ = n.ClearedVisualApproach(&FollowTraffic{Position: trafficPos, Route: trafficRoute}, "")
	if got := waypointFixes(n.Waypoints); !slices.Equal(got, []string{"_36_FOLLOW_TRAFFIC", "_36_3NM_FINAL", "RW36", "KTEST"}) {
		t.Fatalf("route = %v, want traffic, 3nm final, threshold, airport", got)
	}
}

func TestVisualApproachFollowingTrafficRejectsNearThresholdLeader(t *testing.T) {
	airportLoc := math.Point2LL{0, 0}
	setupTestRunway(t, "KTEST", av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               airportLoc,
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	})

	nmPerLong := float32(60) // at latitude 0
	trafficPos := math.NM2LL([2]float32{0, -0.4}, nmPerLong)
	threshold := av.Waypoint{Fix: "RW36", Location: airportLoc}

	n := Nav{
		FlightState: FlightState{
			Position:          math.NM2LL([2]float32{3, -8}, nmPerLong),
			Heading:           360,
			NmPerLongitude:    nmPerLong,
			MagneticVariation: 0,
			ArrivalAirport:    av.Waypoint{Fix: "KTEST"},
		},
	}

	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = &av.Approach{Type: av.VisualApproach, Runway: "36", FullName: "Visual Approach Runway 36"}
	intent := n.ClearedVisualApproach(
		&FollowTraffic{Position: trafficPos, Route: av.WaypointArray{threshold, n.FlightState.ArrivalAirport}},
		"")
	if _, ok := intent.(speech.UnableIntent); !ok {
		t.Fatalf("expected UnableIntent when leader is inside 0.5nm of threshold, got %T", intent)
	}
}

// TestVisualApproachFollowingLandingTrafficFliesOwnJoin checks that a pilot
// cleared to follow traffic that is about to land, too close to the runway
// to fall in behind, flies their own way to the final instead of refusing.
func TestVisualApproachFollowingLandingTrafficFliesOwnJoin(t *testing.T) {
	rwy := av.Runway{
		Id:                      "36",
		Heading:                 360,
		Threshold:               math.Point2LL{0, 0},
		Elevation:               100,
		ThresholdCrossingHeight: 50,
	}
	setupTestRunway(t, "KTEST", rwy)

	nmPerLong := float32(60)
	reference := &av.Approach{
		Type:      av.ILSApproach,
		Runway:    "36",
		Threshold: rwy.Threshold,
		Waypoints: []av.WaypointArray{{
			fafWaypoint("FAF36", math.Point2LL{0, -25.0 / 60}),
			{Fix: "_36_THRESHOLD", Location: rwy.Threshold},
		}},
	}
	n := Nav{
		Perf: db.DB.AircraftPerformance["A320"],
		FlightState: FlightState{
			Position:       math.NM2LL([2]float32{0, -8}, nmPerLong),
			Heading:        360,
			IAS:            180,
			NmPerLongitude: nmPerLong,
			ArrivalAirport: av.Waypoint{Fix: "KTEST"},
		},
	}
	n.Approach.AssignedId = "_VIS36"
	n.Approach.Assigned = visualApproachTo(rwy, reference)
	n.Approach.VisualReferences = []*av.Approach{reference}

	trafficPos := math.NM2LL([2]float32{0, -0.4}, nmPerLong)
	intent := n.ClearedVisualApproach(&FollowTraffic{
		Position: trafficPos,
		Route:    av.WaypointArray{{Fix: "_36_THRESHOLD", Location: rwy.Threshold}, n.FlightState.ArrivalAirport},
	}, "")
	if u, unable := intent.(speech.UnableIntent); unable {
		t.Fatalf("unexpected unable: %v", u)
	}
	if fixes := waypointFixes(n.Waypoints); len(fixes) == 0 || fixes[0] != "_36_3NM_FINAL" {
		t.Fatalf("route = %v, want the aircraft's own join at the 3 nm final", fixes)
	}
}

// setupTestRunway installs a minimal runway into the global aviation DB
// for the duration of the test, then removes it on cleanup.
func setupTestRunway(t *testing.T, icao av.ICAOAirportCode, rwy av.Runway) {
	t.Helper()
	setupTestRunways(t, icao, []av.Runway{rwy})
}

func setupTestRunways(t *testing.T, icao av.ICAOAirportCode, runways []av.Runway) {
	t.Helper()
	old, hadAirport := db.DB.Airports[icao]
	ap := db.Airport{Id: icao, Runways: runways}
	db.DB.Airports[icao] = ap
	t.Cleanup(func() {
		if hadAirport {
			db.DB.Airports[icao] = old
		} else {
			delete(db.DB.Airports, icao)
		}
	})
}

// TestExpectVisualDirectToOtherRunwayApproachFix checks that an aircraft
// told to expect a visual approach and sent direct to a fix that only an
// approach it is not flown by reference to has follows that approach from
// the fix, not straight to the airport, still flies the visual, and lands
// on it once cleared.
func TestExpectVisualDirectToOtherRunwayApproachFix(t *testing.T) {
	for _, tc := range []struct {
		airport  av.ICAOAirportCode
		approach string // the approach with the fix
		runway   av.RunwayID
		fix      string
	}{
		{"KLAS", "R26R", "26R", "JALID"},
	} {
		t.Run(string(tc.airport)+" "+string(tc.runway)+" "+tc.fix, func(t *testing.T) {
			apg := LookupApproachGeometry(t, tc.airport, tc.approach)
			f := NewArrivalFlight(t, ArrivalConfig{
				Waypoints:        apg.ThresholdOffset(25, 3).DMSString() + " " + apg.ThresholdOffset(15, 3).DMSString(),
				DepartureAirport: "KSLC",
				ArrivalAirport:   tc.airport,
				AircraftType:     "A320",
				InitialAltitude:  7000,
				InitialSpeed:     210,
			})
			assertNotUnable(t, f.ExpectVisualApproach(tc.runway))

			if slices.ContainsFunc(f.nav.Approach.VisualReferences, func(ap *av.Approach) bool {
				route, _ := approachRouteThrough(ap, tc.fix)
				return route != nil
			}) {
				t.Fatalf("%s is on an approach that the visual is flown by reference to", tc.fix)
			}
			var want av.WaypointArray
			for _, ap := range f.nav.Approach.RunwayApproaches {
				if route, idx := approachRouteThrough(ap, tc.fix); route != nil && want == nil {
					want = route[idx:]
				}
			}
			if want == nil {
				t.Fatalf("no approach to %s has %s", tc.runway, tc.fix)
			}

			f.DirectFix(tc.fix)
			f.StepUntil("the direct took effect", func() bool {
				wps := f.nav.AssignedWaypoints()
				return len(wps) > 0 && wps[0].Fix == tc.fix
			})
			wps := f.nav.AssignedWaypoints()
			if len(wps) != len(want)+1 || wps[len(wps)-1].Fix != f.nav.FlightState.ArrivalAirport.Fix {
				t.Errorf("route %v, want the approach from %s and the airport", wps, tc.fix)
			}
			for i, wp := range want {
				if i < len(wps) && wps[i].Fix != wp.Fix {
					t.Errorf("route fix %d is %s, want %s", i, wps[i].Fix, wp.Fix)
				}
			}
			if f.nav.Approach.AssignedId != "_VIS"+string(tc.runway) {
				t.Errorf("expected approach %q, want the visual", f.nav.Approach.AssignedId)
			}

			if u, unable := f.ClearedVisualApproach(tc.runway).(speech.UnableIntent); unable {
				t.Fatalf("visual clearance refused: %v", u)
			}
			threshold := want[len(want)-1].Location
			f.StepUntil("reached the threshold", func() bool {
				if !f.nav.Approach.Cleared {
					t.Fatal("visual clearance dropped")
				}
				return math.NMDistance2LL(f.nav.FlightState.Position, threshold) < 0.3
			})
			if agl := f.nav.FlightState.Altitude - f.nav.FlightState.ArrivalAirportElevation; agl > 400 {
				t.Errorf("crossed the threshold %.0f feet above the field", agl)
			}
		})
	}
}
