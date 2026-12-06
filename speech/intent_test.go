// speech/intent_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package speech

import (
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/rand"
)

func renderIntentForTest(t *testing.T, intent CommandIntent, seed uint64) string {
	t.Helper()
	return renderIntentsForTest(t, []CommandIntent{intent}, seed)
}

func renderIntentsForTest(t *testing.T, intents []CommandIntent, seed uint64) string {
	t.Helper()

	if db.DB == nil {
		db.DB = &db.StaticDatabase{
			Navaids:  map[string]db.Navaid{},
			Airports: map[av.ICAOAirportCode]db.Airport{},
		}
	}

	r := rand.Make()
	r.Seed(seed)
	rd, err := RenderIntents(intents, r).Render(r)
	if err != nil {
		t.Fatalf("seed %d: %v", seed, err)
	}
	return strings.ToLower(rd.Written)
}

func assertContainsAny(t *testing.T, readback string, values ...string) {
	t.Helper()

	for _, s := range values {
		if strings.Contains(readback, s) {
			return
		}
	}
	t.Fatalf("readback %q does not contain any of %v", readback, values)
}

func TestSpeedRestrictionReadbackIncludesQualifier(t *testing.T) {
	for _, test := range []struct {
		name       string
		intent     SpeedIntent
		qualifiers []string
	}{
		{
			name:       "bare or greater",
			intent:     SpeedIntent{Speed: av.MakeIAS(250), Type: SpeedAtOrAbove},
			qualifiers: []string{"or greater", "or more"},
		},
		{
			name:       "bare or less",
			intent:     SpeedIntent{Speed: av.MakeIAS(210), Type: SpeedAtOrBelow},
			qualifiers: []string{"or less", "do not exceed", "not exceeding"},
		},
		{
			name:       "after fix or greater",
			intent:     SpeedIntent{Speed: av.MakeIAS(250), Type: SpeedAtOrAbove, AfterFix: "ROSLY"},
			qualifiers: []string{"or greater"},
		},
		{
			name:       "after fix or less",
			intent:     SpeedIntent{Speed: av.MakeIAS(210), Type: SpeedAtOrBelow, AfterFix: "ROSLY"},
			qualifiers: []string{"or less", "do not exceed"},
		},
		{
			name:       "until fix or greater",
			intent:     SpeedIntent{Speed: av.MakeIAS(250), Type: SpeedAtOrAbove, Until: &SpeedUntil{Fix: "ROSLY"}},
			qualifiers: []string{"or greater"},
		},
		{
			name:       "until fix or less",
			intent:     SpeedIntent{Speed: av.MakeIAS(210), Type: SpeedAtOrBelow, Until: &SpeedUntil{Fix: "ROSLY"}},
			qualifiers: []string{"or less"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for seed := uint64(1); seed <= 20; seed++ {
				readback := renderIntentForTest(t, test.intent, seed)
				assertContainsAny(t, readback, test.qualifiers...)
				if !strings.Contains(readback, "knots") {
					t.Fatalf("speed readback missing speed: %q", readback)
				}
				if test.intent.Until != nil && !strings.Contains(readback, "until") {
					t.Fatalf("speed readback missing until: %q", readback)
				}
			}
		})
	}
}

// TestAltitudeAfterSpeedReadback verifies that the speed an altitude change
// waits for is read back in its own units.
func TestAltitudeAfterSpeedReadback(t *testing.T) {
	for _, test := range []struct {
		speed          av.Airspeed
		want, unwanted string
	}{
		{speed: av.MakeIAS(180), want: "180 knots", unwanted: "mach"},
		{speed: av.MakeMach(.78), want: "mach .78", unwanted: "knots"},
		{speed: av.MakeMach(.59), want: "mach .59", unwanted: "knots"},
	} {
		intent := AltitudeIntent{Altitude: 37000, Direction: AltitudeClimb, AfterSpeed: &test.speed}
		for seed := uint64(1); seed <= 10; seed++ {
			readback := renderIntentForTest(t, intent, seed)
			if !strings.Contains(readback, test.want) || strings.Contains(readback, test.unwanted) {
				t.Fatalf("%s: readback %q", test.speed, readback)
			}
		}
	}
}

// TestAltitudeCancelsApproachReadback checks that a pilot established on an
// approach reads back that a new altitude cancels the approach clearance.
func TestAltitudeCancelsApproachReadback(t *testing.T) {
	intent := AltitudeIntent{Altitude: 4000, Direction: AltitudeClimb, CancelsApproach: true}
	for seed := uint64(1); seed <= 10; seed++ {
		if readback := renderIntentForTest(t, intent, seed); !strings.Contains(readback, "understand that cancels our approach clearance") {
			t.Fatalf("readback %q", readback)
		}
	}
}

// TestHeadingCancelsApproachReadback checks that a pilot reads back that a
// heading cancels the approach clearance, in every form of heading, except
// when the same transmission clears the aircraft for an approach again. It
// also checks that each form reads back that it cancels a hold.
func TestHeadingCancelsApproachReadback(t *testing.T) {
	const note = "understand that cancels our approach clearance"
	headings := []HeadingIntent{
		{Heading: 180, Type: HeadingAssign, Turn: HeadingTurnToLeft},
		{Heading: 180, Type: HeadingTurnLeft, Degrees: 20},
		{Heading: 180, Type: HeadingTurnRight, Degrees: 20},
		{Heading: 180, Type: HeadingPresent},
	}
	altitude := AltitudeIntent{Altitude: 3000, Direction: AltitudeDescend}
	clearance := ClearedApproachIntent{Approach: "ILS Runway 22L"}
	intercept := ApproachIntent{Type: ApproachIntercept, ApproachName: "ILS Runway 22L", HasLocalizer: true}
	render := func(intents []CommandIntent, seed uint64) string {
		r := rand.Make()
		r.Seed(seed)
		rd, err := RenderIntents(intents, r).Render(r)
		if err != nil {
			t.Fatal(err)
		}
		return rd.Written
	}

	for _, h := range headings {
		h.CancelsApproach = true
		h.CancelHold = true
		for seed := uint64(1); seed <= 10; seed++ {
			readback := render([]CommandIntent{h}, seed)
			if !strings.Contains(readback, note) || !strings.Contains(readback, "hold") {
				t.Fatalf("%+v: readback %q", h, readback)
			}
			if readback = render([]CommandIntent{h, intercept}, seed); !strings.Contains(readback, note) {
				t.Fatalf("%+v with an intercept: readback %q", h, readback)
			}
			readback = render([]CommandIntent{h, altitude, clearance}, seed)
			if strings.Contains(readback, note) {
				t.Fatalf("%+v with a clearance: readback %q", h, readback)
			}
			if ia, ic := strings.Index(readback, "3,000"), strings.Index(readback, "cleared"); ia < 0 || ic < ia {
				t.Fatalf("%+v with a clearance: readback %q, want the altitude before the clearance", h, readback)
			}
		}
	}
}

// TestThenMachReadback verifies that a Mach number to fly after reaching an
// assigned altitude is read back as a Mach number.
func TestThenMachReadback(t *testing.T) {
	alt := float32(37000)
	intents := []CommandIntent{AltitudeIntent{Altitude: alt, Direction: AltitudeClimb},
		SpeedIntent{Speed: av.MakeMach(.78), AfterAltitude: &alt, Type: SpeedAssign}}
	for seed := uint64(1); seed <= 10; seed++ {
		r := rand.Make()
		r.Seed(seed)
		rd, err := RenderIntents(intents, r).Render(r)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(rd.Written, "then") || !strings.Contains(rd.Written, "mach .78") ||
			strings.Contains(rd.Written, "knots") {
			t.Fatalf("readback %q", rd.Written)
		}
	}
}

// TestRangeSpeedAfterAltitudeReadback verifies that an "or greater" or "or
// less" speed to fly after reaching an altitude is read back with it, both
// on its own and following the altitude assignment.
func TestRangeSpeedAfterAltitudeReadback(t *testing.T) {
	alt := float32(35000)
	spd := SpeedIntent{Speed: av.MakeMach(.76), Type: SpeedAtOrBelow, AfterAltitude: &alt}
	for _, intents := range [][]CommandIntent{
		{spd},
		{AltitudeIntent{Altitude: alt, Direction: AltitudeClimb}, spd},
	} {
		for seed := uint64(1); seed <= 10; seed++ {
			r := rand.Make()
			r.Seed(seed)
			rd, err := RenderIntents(intents, r).Render(r)
			if err != nil {
				t.Fatal(err)
			}
			readback := strings.ToLower(rd.Written)
			if !strings.Contains(readback, "fl350") || !strings.Contains(readback, "mach .76") {
				t.Fatalf("readback %q", readback)
			}
			assertContainsAny(t, readback, "or less", "do not exceed")
		}
	}
}

// TestCrossFixAtMachReadback verifies that a Mach crossing restriction is
// read back with its qualifier.
func TestCrossFixAtMachReadback(t *testing.T) {
	sr, err := av.ParseSpeedRestriction("M78+")
	if err != nil {
		t.Fatal(err)
	}
	intent := NavigationIntent{Type: NavCrossFixAt, Fix: "ROSLY", SpeedRestriction: sr}
	for seed := uint64(1); seed <= 10; seed++ {
		if readback := renderIntentForTest(t, intent, seed); !strings.Contains(readback, "at mach .78 or greater") {
			t.Fatalf("readback %q", readback)
		}
	}
}

// TestProcedureExceptReadback verifies that the altitude and speed excepted
// from a climb via SID or descend via STAR are read back with it, including
// a speed given as a separate command.
func TestProcedureExceptReadback(t *testing.T) {
	alt := float32(10000)
	current := float32(8000)
	for _, test := range []struct {
		name     string
		intents  []CommandIntent
		want     []string
		unwanted string
	}{
		{
			name: "climbing back with speed",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureDescendViaSTAR, ExceptAltitude: &alt, CurrentAltitude: &current},
				SpeedIntent{Speed: av.MakeIAS(250), Type: SpeedAssign}},
			want:     []string{"descending via the arrival, except maintain 10,000 and 250 knots", "okay, but we're", "at 8,000 currently"},
			unwanted: "up at",
		},
		{
			name: "descending back with speed",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureClimbViaSID, ExceptAltitude: &current, CurrentAltitude: &alt},
				SpeedIntent{Speed: av.MakeIAS(250), Type: SpeedAssign}},
			want:     []string{"climbing via the departure, except maintain 8,000 and 250 knots", "okay, but we're", "at 10,000 currently"},
			unwanted: "down at",
		},
		{
			name:    "altitude",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureClimbViaSID, ExceptAltitude: &alt}},
			want:    []string{"climbing via the departure, except maintain 10,000"},
		},
		{
			name: "speed",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureDescendViaSTAR},
				SpeedIntent{Speed: av.MakeIAS(250), Type: SpeedReduce}},
			want: []string{"descending via the arrival, except maintain 250 knots"},
		},
		{
			name: "altitude and speed or greater",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureClimbViaSID, ExceptAltitude: &alt},
				SpeedIntent{Speed: av.MakeIAS(250), Type: SpeedAtOrAbove}},
			want: []string{"climbing via the departure, except maintain 10,000 and 250 knots or greater"},
		},
		{
			name: "mach",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureDescendViaSTAR},
				SpeedIntent{Speed: av.MakeMach(0.78), Type: SpeedAssign}},
			want: []string{"descending via the arrival, except maintain mach .78"},
		},
		{
			name: "mach or greater",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureDescendViaSTAR},
				SpeedIntent{Speed: av.MakeMach(0.78), Type: SpeedAtOrAbove}},
			want: []string{"descending via the arrival, except maintain mach .78 or greater"},
		},
		{
			name:    "named STAR",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureDescendViaSTAR, Name: "SERFR4", ExceptAltitude: &alt}},
			want:    []string{"descend via the serfr4", "except maintain 10,000"},
		},
		{
			name:    "named SID",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureClimbViaSID, Name: "PORTE4", ExceptAltitude: &alt}},
			want:    []string{"climb via the porte4", "except maintain 10,000"},
		},
		{
			name: "speed after a fix stays separate",
			intents: []CommandIntent{ProcedureIntent{Type: ProcedureDescendViaSTAR},
				SpeedIntent{Speed: av.MakeIAS(250), Type: SpeedAssign, AfterFix: "ROSLY"}},
			want:     []string{"descending via the arrival"},
			unwanted: "except",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for seed := uint64(1); seed <= 5; seed++ {
				readback := renderIntentsForTest(t, test.intents, seed)
				for _, w := range test.want {
					if !strings.Contains(readback, w) {
						t.Fatalf("readback %q does not contain %q", readback, w)
					}
				}
				if test.unwanted != "" && strings.Contains(readback, test.unwanted) {
					t.Fatalf("readback %q contains %q", readback, test.unwanted)
				}
			}
		})
	}
}

// TestSIDSpoken verifies that a transmission shows "SID" in capitals but
// says it as a word, since the speech synthesizer spells out short words in
// capitals.
func TestSIDSpoken(t *testing.T) {
	r := rand.Make()
	rd, err := RenderIntents([]CommandIntent{MakeUnableIntent("unable. we're not on a SID")}, r).Render(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rd.Written, "not on a SID") || !strings.HasSuffix(rd.Spoken, "not on a sid.") {
		t.Errorf("written %q spoken %q, want \"not on a SID\" and \"not on a sid.\"", rd.Written, rd.Spoken)
	}
}

// TestIMCSpoken verifies that every IMC response shows "IMC" but says it as
// spaced letters, since the speech synthesizer says "IMC" as a word in some
// places.
func TestIMCSpoken(t *testing.T) {
	intents := []CommandIntent{
		TrafficAdvisoryIntent{Response: TrafficResponseIMC},
		LookForFieldLookingIMC,
		ReportingPointIntent{Response: ReportingPointLookingIMC},
	}
	for _, intent := range intents {
		for seed := range 100 {
			r := rand.Make()
			r.Seed(uint64(seed))
			rd, err := RenderIntents([]CommandIntent{intent}, r).Render(r)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(rd.Spoken, "IMC") {
				t.Errorf("%v: spoken %q says \"IMC\" as a word", intent, rd.Spoken)
			}
			if strings.Contains(rd.Written, "I M C") {
				t.Errorf("%v: written %q spaces the letters of \"IMC\"", intent, rd.Written)
			}
		}
	}
}

func TestSpeedUntilFinalDirection(t *testing.T) {
	for _, test := range []struct {
		name        string
		intent      SpeedIntent
		contains    []string // at least one of these must appear
		notContains []string // none of these may appear
	}{
		{
			name:        "reduce",
			intent:      SpeedIntent{Speed: av.MakeIAS(190), Type: SpeedUntilFinal, UntilFinalDirection: SpeedReduce},
			contains:    []string{"slow", "reduce", "back to"},
			notContains: []string{"keep it at", "maintain"},
		},
		{
			name:        "increase",
			intent:      SpeedIntent{Speed: av.MakeIAS(230), Type: SpeedUntilFinal, UntilFinalDirection: SpeedIncrease},
			contains:    []string{"increase", "speed up", "on the speed"},
			notContains: []string{"keep it at"},
		},
		{
			name:        "assign",
			intent:      SpeedIntent{Speed: av.MakeIAS(210), Type: SpeedUntilFinal, UntilFinalDirection: SpeedAssign},
			contains:    []string{"for now"},
			notContains: []string{"keep it at"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for seed := uint64(1); seed <= 20; seed++ {
				readback := renderIntentForTest(t, test.intent, seed)
				assertContainsAny(t, readback, test.contains...)
				for _, bad := range test.notContains {
					if strings.Contains(readback, bad) {
						t.Fatalf("readback %q contains forbidden substring %q (seed %d)", readback, bad, seed)
					}
				}
			}
		})
	}
}

func TestContactTowerReadback(t *testing.T) {
	// No frequency — readback is bare "tower" with no digits.
	for seed := uint64(1); seed <= 20; seed++ {
		readback := renderIntentForTest(t, ContactTowerIntent{}, seed)
		if !strings.Contains(readback, "tower") {
			t.Fatalf("bare contact-tower readback missing 'tower': %q", readback)
		}
		if strings.ContainsAny(readback, "0123456789") {
			t.Fatalf("bare contact-tower readback unexpectedly contains digits: %q", readback)
		}
	}

	// With frequency — across seeds, the readback sometimes includes the
	// frequency and sometimes does not. When present it must match the
	// canonical Frequency formatting.
	freq := av.NewFrequency(118.9)
	// Readback uses the FrequencySnippetFormatter's Written form (2 decimal
	// places), not Frequency.String()'s 3-decimal form.
	expected, err := FrequencySnippetFormatter{}.Written(freq)
	if err != nil {
		t.Fatal(err)
	}
	withFreq, withoutFreq := 0, 0
	for seed := uint64(1); seed <= 60; seed++ {
		readback := renderIntentForTest(t, ContactTowerIntent{Frequency: freq}, seed)
		if !strings.Contains(readback, "tower") {
			t.Fatalf("contact-tower readback missing 'tower': %q", readback)
		}
		if strings.Contains(readback, expected) {
			withFreq++
		} else if strings.ContainsAny(readback, "0123456789") {
			t.Fatalf("contact-tower readback has digits but not the expected freq %q: %q", expected, readback)
		} else {
			withoutFreq++
		}
	}
	if withFreq == 0 {
		t.Fatalf("expected some readbacks to include the frequency; got none in 60 seeds")
	}
	if withoutFreq == 0 {
		t.Fatalf("expected some readbacks to omit the frequency; got none in 60 seeds")
	}
}

func TestCompoundSpeedReadbackIncludesQualifiers(t *testing.T) {
	above := av.MakeAtOrAboveSpeedRestriction(250)
	below := av.MakeAtOrBelowSpeedRestriction(210)
	intent := CompoundSpeedIntent{
		Segments: []CompoundSpeedSegment{
			{Speed: &above, UntilFix: "ROSLY"},
			{Speed: &below},
		},
	}

	for seed := uint64(1); seed <= 20; seed++ {
		readback := renderIntentForTest(t, intent, seed)
		assertContainsAny(t, readback, "or greater")
		assertContainsAny(t, readback, "or less")
		if !strings.Contains(readback, "rosly") {
			t.Fatalf("compound speed readback missing until fix: %q", readback)
		}
	}
}

func TestTrafficHasYouInSightOmitsCallsignOnlyWhenAlone(t *testing.T) {
	ack := TrafficAdvisoryIntent{Response: TrafficResponseAcknowledged}
	alt := AltitudeIntent{Altitude: 3000, Direction: AltitudeDescend}
	unable := MakeUnableIntent("unable, that is above our ceiling")
	for _, test := range []struct {
		name    string
		intents []CommandIntent
		want    RadioTransmissionType
	}{
		{"acknowledgment alone", []CommandIntent{ack}, RadioTransmissionNoId},
		{"after altitude", []CommandIntent{alt, ack}, RadioTransmissionReadback},
		{"before altitude", []CommandIntent{ack, alt}, RadioTransmissionReadback},
		{"after unable", []CommandIntent{unable, ack}, RadioTransmissionUnexpected},
		{"before unable", []CommandIntent{ack, unable}, RadioTransmissionUnexpected},
	} {
		t.Run(test.name, func(t *testing.T) {
			rt := RenderIntents(test.intents, rand.Make())
			if rt.Type != test.want {
				t.Errorf("got type %v, want %v", rt.Type, test.want)
			}
		})
	}
}

func TestReportingPointInSightUsesNames(t *testing.T) {
	names := []string{"Dumbarton bridge", "bridge", "Dumbarton"}
	intent := ReportingPointIntent{Response: ReportingPointInSight, Names: names}
	r := rand.Make()

	for range 50 {
		rd, err := RenderIntents([]CommandIntent{intent}, r).Render(r)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		w := rd.Written
		if name, ok := strings.CutSuffix(w, " in sight"); w != "in sight" && (!ok || !slices.Contains(names, name)) {
			t.Errorf("got %q, want \"in sight\", optionally preceded by one of %v", w, names)
		}
	}
}

// A heading given "to join" reads back the heading and then what it is
// joining.
func TestHeadingToJoinReadback(t *testing.T) {
	join := NavigationIntent{Type: NavJoinAirway, Airway: "V1"}
	intent := HeadingIntent{Heading: 120, Type: HeadingAssign, Join: &join}
	for seed := uint64(1); seed <= 20; seed++ {
		readback := renderIntentForTest(t, intent, seed)
		if !strings.Contains(readback, "120") || !strings.HasSuffix(readback, "v1") {
			t.Errorf("seed %d: got %q, want the heading followed by the airway", seed, readback)
		}
		assertContainsAny(t, readback, "join", "intercept")
	}
}

func TestResumeProcedureReadback(t *testing.T) {
	intent := NavigationIntent{Type: NavResumeSTAR, Procedure: "CAMRN4"}
	for seed := uint64(1); seed <= 20; seed++ {
		readback := renderIntentForTest(t, intent, seed)
		if !strings.Contains(readback, "the camrn4") {
			t.Errorf("seed %d: got %q, want the STAR named", seed, readback)
		}
		assertContainsAny(t, readback, "resume", "rejoin")
	}
}

// TestExpediteThroughReadback verifies that the altitude after an expedite
// through another is read back in the direction of the descent, and that an
// expedite through the altitude the aircraft is going to is read back as one
// to it.
func TestExpediteThroughReadback(t *testing.T) {
	through, target := float32(6000), float32(4000)
	descent := AltitudeIntent{Altitude: target, Direction: AltitudeDescend, Expedite: true, RateThrough: &through}
	toTarget := AltitudeIntent{Altitude: target, Direction: AltitudeDescend, Expedite: true, RateThrough: &target}
	for seed := uint64(1); seed <= 20; seed++ {
		readback := renderIntentForTest(t, descent, seed)
		if !strings.Contains(readback, "through 6,000") || !strings.Contains(readback, "4,000") ||
			strings.Contains(readback, "up to") {
			t.Errorf("seed %d: got %q, want an expedite through 6,000 down to 4,000", seed, readback)
		}
		readback = renderIntentForTest(t, toTarget, seed)
		if strings.Contains(readback, "through") || strings.Count(readback, "4,000") != 1 {
			t.Errorf("seed %d: got %q, want an expedite to 4,000", seed, readback)
		}
	}
}

// TestSpeedThenAltitudeReadback verifies that an altitude that waits on a
// speed change follows the speed's readback with "then" instead of repeating
// the speed, with or without an expedite.
func TestSpeedThenAltitudeReadback(t *testing.T) {
	spd := av.MakeIAS(210)
	speed := SpeedIntent{Speed: spd, Type: SpeedReduce}
	alt := AltitudeIntent{Altitude: 6000, Direction: AltitudeDescend, AfterSpeed: &spd}
	expedite := alt
	expedite.Expedite = true
	for _, intents := range [][]CommandIntent{{speed, alt}, {speed, alt, expedite}} {
		for seed := uint64(1); seed <= 20; seed++ {
			readback := renderIntentsForTest(t, intents, seed)
			if strings.Count(readback, "210") != 1 || strings.Count(readback, "6,000") != 1 ||
				!strings.Contains(readback, "then") {
				t.Errorf("seed %d: got %q, want the speed, then the altitude", seed, readback)
			}
			if len(intents) == 3 && !strings.Contains(readback, "expedit") {
				t.Errorf("seed %d: got %q, want an expedite", seed, readback)
			}
		}
	}
}

// TestExpectClearedReadback verifies that an approach to expect is not read
// back when the same transmission clears the aircraft for it.
func TestExpectClearedReadback(t *testing.T) {
	const appr = "RNAV Z Runway 27"
	expect := ApproachIntent{Type: ApproachExpect, ApproachName: appr, LAHSORunway: "33"}
	for _, test := range []struct {
		name    string
		intents []CommandIntent
		want    int
	}{
		{"cleared", []CommandIntent{expect, ClearedApproachIntent{Approach: appr}}, 1},
		{"cleared at a fix", []CommandIntent{expect,
			ApproachIntent{Type: ApproachAtFixCleared, ApproachName: appr, Fix: "LYNDI"}}, 1},
		{"cleared for another", []CommandIntent{expect, ClearedApproachIntent{Approach: "ILS Runway 27"}}, 2},
	} {
		for seed := uint64(1); seed <= 20; seed++ {
			readback := renderIntentsForTest(t, test.intents, seed)
			if n := strings.Count(readback, "runway 27"); n != test.want {
				t.Errorf("%s, seed %d: got %q, want the approach named %d times", test.name, seed, readback, test.want)
			}
			if !strings.Contains(readback, "hold short of runway 33") {
				t.Errorf("%s, seed %d: got %q, want the hold short", test.name, seed, readback)
			}
		}
	}
}

// TestCrossFixAtAltitudeReadback verifies that the fix and the altitude to
// cross it at are read back as one phrase.
func TestCrossFixAtAltitudeReadback(t *testing.T) {
	ar := av.MakeAtAltitudeRestriction(5000)
	intent := NavigationIntent{Type: NavCrossFixAt, Fix: "VYDDA", AltRestriction: &ar}
	for seed := uint64(1); seed <= 10; seed++ {
		if readback := renderIntentForTest(t, intent, seed); readback != "cross vydda at 5,000" {
			t.Errorf("seed %d: got %q, want %q", seed, readback, "cross vydda at 5,000")
		}
	}
}

// TestMergedIntentKeepsItsPlace verifies that intents merged across others
// are read back where the later of them was said: a clearance after a
// crossing restriction stays after it.
func TestMergedIntentKeepsItsPlace(t *testing.T) {
	const appr = "RNAV Runway 35"
	ar := av.MakeAtAltitudeRestriction(12000)
	intents := []CommandIntent{
		ApproachIntent{Type: ApproachExpect, ApproachName: appr},
		NavigationIntent{Type: NavCrossFixAt, Fix: "JAZZZ", AltRestriction: &ar},
		ApproachIntent{Type: ApproachAtFixCleared, ApproachName: appr, Fix: "JAZZZ"},
	}
	for seed := uint64(1); seed <= 10; seed++ {
		readback := renderIntentsForTest(t, intents, seed)
		if want := "cross jazzz at 12,000, at jazzz cleared rnav runway 35"; readback != want {
			t.Errorf("seed %d: got %q, want %q", seed, readback, want)
		}
	}
}
