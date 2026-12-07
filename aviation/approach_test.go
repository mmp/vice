// aviation/approach_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

func TestCheckReportingPoints(t *testing.T) {
	airport := math.Point2LL{-122.375, 37.619} // KSFO
	bridge := func(modify func(*ReportingPoint)) *ReportingPoint {
		rp := &ReportingPoint{
			Names:    []string{"Dumbarton bridge", "bridge"},
			Location: ScenarioPoint2LL{Point2LL: math.Point2LL{-122.115, 37.507}},
		}
		modify(rp)
		return rp
	}
	unchanged := func(*ReportingPoint) {}

	for _, c := range []struct {
		name string
		typ  ApproachType
		id   string
		rp   *ReportingPoint
		want string // expected in the error; "" for none
	}{
		{"valid", ChartedVisualApproach, "BRIDGE", bridge(unchanged), ""},
		{"not a charted visual", ILSApproach, "BRIDGE", bridge(unchanged), `only be given for "ChartedVisual"`},
		{"identifier with a space", ChartedVisualApproach, "DUMBARTON BRIDGE", bridge(unchanged), "single word"},
		{"identifier with a slash", ChartedVisualApproach, "DUMBARTON/BRIDGE", bridge(unchanged), "single word"},
		{"empty identifier", ChartedVisualApproach, "", bridge(unchanged), "single word"},
		{"no names", ChartedVisualApproach, "BRIDGE", bridge(func(rp *ReportingPoint) { rp.Names = nil }), `Must specify "names"`},
		{"empty name", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Names = append(rp.Names, "") }), "empty name"},
		{"no location", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Location = ScenarioPoint2LL{} }), `"location"`},
		{"far from the airport", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Location = ScenarioPoint2LL{Point2LL: math.Point2LL{-73.271, 40.675}} }),
			"nm from the airport"},
		{"fix location", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Location = ScenarioPoint2LL{String: "DUMBO"} }), ""},
		{"unknown fix location", ChartedVisualApproach, "BRIDGE",
			bridge(func(rp *ReportingPoint) { rp.Location = ScenarioPoint2LL{String: "DUMBX"} }), `unknown point "DUMBX"`},
	} {
		var e util.ErrorLogger
		appr := Approach{Type: c.typ, ReportingPoints: map[string]*ReportingPoint{c.id: c.rp}}
		appr.finalizeReportingPoints(testLocator{"DUMBO": {-122.12, 37.51}}, airport, &e)
		if c.want == "" {
			if e.HaveErrors() {
				t.Errorf("%s: unexpected error: %s", c.name, e.String())
			} else if c.rp.Location.IsZero() {
				t.Errorf("%s: location wasn't resolved", c.name)
			} else if c.rp.Id != c.id {
				t.Errorf("%s: identifier %q, want %q", c.name, c.rp.Id, c.id)
			}
		} else if !strings.Contains(e.String(), c.want) {
			t.Errorf("%s: got error %q, want one mentioning %q", c.name, e.String(), c.want)
		}
	}

	// Neither identifiers nor names can be shared, whatever their case.
	for _, c := range []struct {
		name   string
		points map[string]*ReportingPoint
		want   string
	}{
		{"shared name", map[string]*ReportingPoint{
			"BRIDGE":   bridge(unchanged),
			"SANMATEO": bridge(func(rp *ReportingPoint) { rp.Names = []string{"San Mateo bridge", "Bridge"} }),
		}, `"Bridge" is also a name of reporting point BRIDGE`},
		{"identifiers differing in case", map[string]*ReportingPoint{
			"BRIDGE": bridge(unchanged),
			"bridge": bridge(func(rp *ReportingPoint) { rp.Names = []string{"San Mateo bridge"} }),
		}, `differs from "BRIDGE" only in case`},
	} {
		var e util.ErrorLogger
		appr := Approach{Type: ChartedVisualApproach, ReportingPoints: c.points}
		appr.finalizeReportingPoints(testLocator{}, airport, &e)
		if !strings.Contains(e.String(), c.want) {
			t.Errorf("%s: got error %q, want one mentioning %q", c.name, e.String(), c.want)
		}
	}
}

func TestReportingPointUnmarshal(t *testing.T) {
	var appr Approach
	if err := json.Unmarshal([]byte(`{"type": "ChartedVisual", "reporting_points": {"BRIDGE": {
		"names": ["Dumbarton bridge", "bridge", "Dumbarton"], "location": "N037.30.25.200,W122.06.54.000"}}}`),
		&appr); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	rp, ok := appr.ReportingPoints["BRIDGE"]
	if !ok || len(appr.ReportingPoints) != 1 {
		t.Fatalf("got reporting points %v, want just BRIDGE", appr.ReportingPoints)
	}
	if !slices.Equal(rp.Names, []string{"Dumbarton bridge", "bridge", "Dumbarton"}) || rp.Name() != "Dumbarton bridge" {
		t.Errorf("got names %v, full name %q", rp.Names, rp.Name())
	}
	if d := math.NMDistance2LL(rp.Location.Point2LL, math.Point2LL{-122.115, 37.507}); d > 0.1 {
		t.Errorf("location %v is %.2f nm from where it should be", rp.Location, d)
	}
}

// testFinal returns an approach to runway 35 whose final approach course
// flies the given true course through the threshold.
func testFinal(typ ApproachType, thr35, thr17 math.Point2LL, course math.TrueHeading) *Approach {
	back := math.OppositeHeading(course)
	faf := Waypoint{Fix: "FAF", Location: math.Offset2LL(thr35, back, 5)}
	faf.SetFAF(true)
	return &Approach{Type: typ, Runway: "35", Threshold: thr35, OppositeThreshold: thr17,
		Waypoints: []WaypointArray{{
			{Fix: "IF", Location: math.Offset2LL(thr35, back, 10)},
			faf,
			{Fix: "MAP", Location: math.Offset2LL(thr35, back, 0.5)},
		}}}
}

// An approach flown on a localizer follows the line from its FAF to the
// threshold, which may be offset from the runway; a visual approach follows
// the runway's centerline; any other follows its own route through the FAF.
func TestFinalApproachCourseLine(t *testing.T) {
	thr35 := math.Point2LL{-111.96, 40.77}
	nmPerLongitude := math.NMPerLongitudeAt(thr35)
	thr17 := math.Offset2LL(thr35, 0, 1.5)

	for _, tc := range []struct {
		name   string
		appr   *Approach
		course math.TrueHeading
	}{
		{"ILS", testFinal(ILSApproach, thr35, thr17, 1), 1},
		{"offset LDA", testFinal(LDAApproach, thr35, thr17, 355), 355},
		{"offset RNAV", testFinal(RNAVApproach, thr35, thr17, 355), 355},
		{"offset VOR", testFinal(VORApproach, thr35, thr17, 10), 10},
		{"visual follows the runway", testFinal(VisualApproach, thr35, thr17, 10), 0},
		{"charted visual follows the runway", testFinal(ChartedVisualApproach, thr35, thr17, 10), 0},
	} {
		course := tc.appr.FinalApproachCourse(nmPerLongitude, -11)
		if math.HeadingDifference(course, tc.course) > 0.1 {
			t.Errorf("%s: course %.1f, expected %.1f", tc.name, course, tc.course)
		}
		if line := tc.appr.FinalApproachCourseLine(nmPerLongitude, -11); tc.appr.Type.HasLocalizer() && line[1] != thr35 {
			t.Errorf("%s: course line ends at %v, expected the threshold", tc.name, line[1])
		}
	}

	// An RNAV final that turns at the FAF follows the leg into the FAF as far
	// as the FAF.
	turning := testFinal(RNAVApproach, thr35, thr17, 0)
	turning.Waypoints[0][0].Location = math.Offset2LL(turning.Waypoints[0][1].Location, 150, 5)
	if line := turning.FinalApproachCourseLine(nmPerLongitude, -11); line[1] != turning.Waypoints[0][1].Location {
		t.Errorf("turning at the FAF: course line ends at %v, expected the FAF", line[1])
	}
	if course := turning.FinalApproachCourse(nmPerLongitude, -11); math.HeadingDifference(course, 330) > 0.1 {
		t.Errorf("turning at the FAF: course %.1f, expected 330", course)
	}

	// One that reaches the FAF on an RF leg has no straight final.
	curved := testFinal(RNAVApproach, thr35, thr17, 0)
	curved.Waypoints[0][0].Extra = &WaypointExtra{Arc: &DMEArc{}}
	if line := curved.FinalApproachCourseLine(nmPerLongitude, -11); line != [2]math.Point2LL{} {
		t.Errorf("RF leg into the FAF: course line %v, expected none", line)
	}

	// Without a FAF there is no final approach course to follow.
	noFAF := testFinal(ILSApproach, thr35, thr17, 355)
	noFAF.Waypoints[0][1].SetFAF(false)
	if line := noFAF.FinalApproachCourseLine(nmPerLongitude, -11); line != [2]math.Point2LL{} {
		t.Errorf("without a FAF: course line %v, expected none", line)
	}
}

// FAFSegment takes the route that reaches the FAF directly on a straight
// leg over one that comes to it from a procedure turn's feeder or on an RF
// leg, whatever their order and however the legs line up with the runway.
func TestFAFSegment(t *testing.T) {
	thr35 := math.Point2LL{-111.96, 40.77}
	at := func(fix string, hdg math.TrueHeading, dist float32) Waypoint {
		return Waypoint{Fix: fix, Location: math.Offset2LL(thr35, hdg, dist)}
	}
	faf := at("FAF", 180, 5)
	faf.SetFAF(true)
	mapt := at("MAP", 180, 0.5)

	ptFAF := faf
	ptFAF.SetIAF(true)
	feeder := []WaypointArray{{at("FEEDER", 90, 8), ptFAF, mapt}, {at("IF", 182, 10), faf, mapt}}

	rf := at("ARC", 180, 10)
	rf.Extra = &WaypointExtra{Arc: &DMEArc{}}
	curved := []WaypointArray{{rf, faf, mapt}, {at("IF", 182, 10), faf, mapt}}

	for name, routes := range map[string][]WaypointArray{"procedure turn feeder": feeder, "RF leg": curved} {
		ap := &Approach{Type: RNAVApproach, Runway: "35", Threshold: thr35,
			OppositeThreshold: math.Offset2LL(thr35, 0, 1.5), Waypoints: routes}
		wps, i := ap.FAFSegment(-11)
		if wps[0].Fix != "IF" || wps[i].Fix != "FAF" {
			t.Errorf("%s: got the route from %s with %s as its FAF, expected the one from IF", name, wps[0].Fix, wps[i].Fix)
		}
	}
}

// PointsBeforeThreshold measures back along each route, through any turn
// before the runway, extends a short route straight back, and falls back to
// the extended centerline for an approach without routes.
func TestPointsBeforeThreshold(t *testing.T) {
	thr35 := math.Point2LL{-111.96, 40.77}
	nmPerLongitude := math.NMPerLongitudeAt(thr35)
	at := func(fix string, from math.Point2LL, hdg math.TrueHeading, dist float32) Waypoint {
		return Waypoint{Fix: fix, Location: math.Offset2LL(from, hdg, dist)}
	}
	near := func(p, q math.Point2LL) bool { return math.NMDistance2LL(p, q) < 0.05 }

	// The final turns onto the runway 2nm out and comes from the southeast
	// before that, like PHNL's LDA 26L, with a feeder 12nm further out.
	turn := at("TURN", thr35, 180, 2)
	iaf := at("IAF", turn.Location, 135, 20)
	dogleg := &Approach{Type: LDAApproach, Runway: "35", Threshold: thr35,
		Waypoints: []WaypointArray{{iaf, at("IF", turn.Location, 135, 8), turn, at("RW35", thr35, 0, 0)}}}
	if pts := dogleg.PointsBeforeThreshold(10, nmPerLongitude); len(pts) != 1 ||
		!near(pts[0], math.Offset2LL(turn.Location, 135, 8)) {
		t.Errorf("dogleg: got %v, expected 8nm southeast of the turn", pts)
	}

	// One route is too short and extends straight back.
	short := &Approach{Type: RNAVApproach, Runway: "35", Threshold: thr35,
		Waypoints: []WaypointArray{
			{at("IF", thr35, 180, 6), at("RW35", thr35, 0, 0)},
			{at("IAF", thr35, 200, 15), at("IF", thr35, 180, 6), at("RW35", thr35, 0, 0)},
		}}
	if pts := short.PointsBeforeThreshold(10, nmPerLongitude); len(pts) != 2 || !near(pts[0], math.Offset2LL(thr35, 180, 10)) {
		t.Errorf("short route: got %v, expected the first point 10nm south", pts)
	}

	visual := &Approach{Type: VisualApproach, Runway: "35", Threshold: thr35, OppositeThreshold: math.Offset2LL(thr35, 0, 1.5)}
	if pts := visual.PointsBeforeThreshold(10, nmPerLongitude); len(pts) != 1 || !near(pts[0], math.Offset2LL(thr35, 180, 10)) {
		t.Errorf("no routes: got %v, expected 10nm out on the extended centerline", pts)
	}
}

// ILS and localizer approaches must be aligned with their runway; hand-written
// approaches of other kinds have been given those types to get localizer-style
// intercepts, and an offset localizer is an LDA.
func TestCheckCourseAlignment(t *testing.T) {
	thr35 := math.Point2LL{-111.96, 40.77}
	nmPerLongitude := math.NMPerLongitudeAt(thr35)
	thr17 := math.Offset2LL(thr35, 0, 1.5)
	final := func(typ ApproachType, course math.TrueHeading) *Approach {
		back := math.OppositeHeading(course)
		faf := Waypoint{Fix: "FAF", Location: math.Offset2LL(thr35, back, 5)}
		faf.SetFAF(true)
		return &Approach{Type: typ, Runway: "35", Threshold: thr35, OppositeThreshold: thr17,
			Waypoints: []WaypointArray{{{Fix: "IF", Location: math.Offset2LL(thr35, back, 10)}, faf}}}
	}

	for _, tc := range []struct {
		name string
		appr *Approach
		err  bool
	}{
		{"aligned ILS", final(ILSApproach, 0), false},
		{"ILS offset 3 degrees", final(ILSApproach, 3), false},
		{"ILS offset 10 degrees", final(ILSApproach, 350), true},
		{"localizer offset 10 degrees", final(LocalizerApproach, 10), true},
		{"LDA offset 10 degrees", final(LDAApproach, 10), false},
		{"VOR offset 10 degrees", final(VORApproach, 10), false},
		{"reversed", final(ILSApproach, 180), true},
	} {
		var e util.ErrorLogger
		tc.appr.checkCourseAlignment(nmPerLongitude, -11, &e)
		if e.HaveErrors() != tc.err {
			t.Errorf("%s: errors %q, expected an error: %v", tc.name, e.String(), tc.err)
		}
	}
}
