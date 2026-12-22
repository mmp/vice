// sim/command_parser_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/util"
)

// newCommandTestSim returns a sim with one arrival, AAL123, that is on the
// frequency of the test TCW. It is at 6,000 feet on a route of four fixes
// and expects the ILS runway 22L approach. Position 2B exists and tracks it.
func newCommandTestSim(t *testing.T) (*Sim, av.ADSBCallsign) {
	t.Helper()
	s := NewTestSim(testLogger())
	s.State.Controllers = map[ControlPosition]*av.Controller{"2B": {}}
	s.STARSComputer = makeSTARSComputer("TEST")
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = &ERAMComputer{SquawkCodePool: av.MakeEnrouteSquawkCodePool(s.LocalCodePool)}

	ils := &av.Approach{Type: av.ILSApproach, Runway: "22L", FullName: "ILS Runway 22L",
		Waypoints: []av.WaypointArray{{{Fix: "ROSLY"}}}}
	s.State.Airports["KJFK"] = &av.Airport{Approaches: map[string]*av.Approach{"I22L": ils}}

	ac := MakeTestAircraft("AAL123", "22L")
	ac.Nav.Perf = db.DB.AircraftPerformance["A320"]
	ac.Nav.FixAssignments = map[string]nav.FixAssignment{}
	ac.Nav.Approach.Assigned = ils
	for _, fix := range []string{"CAMRN", "ROSLY", "WAVEY", "ZALPO"} {
		p, ok := db.DB.LookupWaypoint(fix)
		if !ok {
			t.Fatalf("%s not found", fix)
		}
		ac.Nav.Waypoints = append(ac.Nav.Waypoints, av.Waypoint{Fix: fix, Location: p})
	}
	camrn := ac.Nav.Waypoints[0].Location
	ac.Nav.FlightState.Position = math.Point2LL{camrn[0], camrn[1] + 10.0/60}
	ac.Nav.FlightState.NmPerLongitude = math.NMPerLongitudeAt(camrn)
	ac.Nav.FlightState.Altitude = 6000
	ac.Nav.FlightState.IAS = 250
	ac.AssociateFlightPlan(&FlightPlan{ACID: ACID(ac.ADSBCallsign), TrackingController: "2B"})
	s.Aircraft[ac.ADSBCallsign] = ac
	return s, ac.ADSBCallsign
}

// commandKind is how RunControlCommands treats a command when it orders the
// commands of a transmission and decides which of them to run.
type commandKind string

const (
	plainCommand       commandKind = "plain command"
	altitudeAssignment commandKind = "altitude assignment"
	approachClearance  commandKind = "approach clearance"
	frequencyChange    commandKind = "frequency change"
	sayAgainRequest    commandKind = "say again request"
)

func (s *Sim) commandKind(command string) commandKind {
	if isAltitudeAssignment(command) {
		return altitudeAssignment
	}
	if _, _, ok := s.parseApproachClearance(command); ok {
		return approachClearance
	}
	if s.changesFrequency(command) {
		return frequencyChange
	}
	if strings.HasPrefix(command, "SAYAGAIN/") {
		return sayAgainRequest
	}
	return plainCommand
}

// TestParseControlCommand checks that each form of the command grammar
// parses, is the kind of command that the transmission logic takes it for,
// and gets the kind of response that its instruction gets. A refusal is the
// right response where the test aircraft cannot follow the instruction.
func TestParseControlCommand(t *testing.T) {
	const (
		altitude  = "speech.AltitudeIntent"
		approach  = "speech.ApproachIntent"
		cleared   = "speech.ClearedApproachIntent"
		contact   = "speech.ContactIntent"
		heading   = "speech.HeadingIntent"
		navigate  = "speech.NavigationIntent"
		none      = "<nil>"
		speed     = "speech.SpeedIntent"
		traffic   = "speech.TrafficAdvisoryIntent"
		transpond = "speech.TransponderIntent"
		unable    = "speech.UnableIntent"
		whenAble  = "speech.WhenAbleDirectIntent"
		// The test aircraft is level at 6,000.
		notPassing = "speech.NotPassingAltitudeIntent"
	)
	tests := []struct {
		command string
		kind    commandKind
		intent  string
	}{
		// Headings and turns
		{"H050", plainCommand, heading},
		{"H", plainCommand, heading},
		{"HRWY", plainCommand, unable}, // not departing or cleared for its approach
		{"L130", plainCommand, heading},
		{"L130/X", plainCommand, heading},
		{"R210", plainCommand, heading},
		{"T10L", plainCommand, heading},
		{"T20R", plainCommand, heading},
		{"L10D", plainCommand, heading},
		{"R10D", plainCommand, heading},
		{"H120/J", plainCommand, unable},
		{"L120/J", plainCommand, unable},
		{"SH", plainCommand, "speech.ReportHeadingIntent"},

		// Navigation
		{"DWAVEY", plainCommand, navigate},
		{"LDROSLY", plainCommand, navigate},
		{"LDROSLY/X", plainCommand, navigate},
		{"RDROSLY", plainCommand, navigate},
		{"DROSLY/H180", plainCommand, navigate},
		{"DROSLY/DWAVEY", plainCommand, navigate},
		{"IWAVEY/050", plainCommand, unable},
		{"IWAVEY/050O", plainCommand, unable},
		{"JV1", plainCommand, unable},
		{"RSID", plainCommand, unable},
		{"RSTAR", plainCommand, unable},
		{"RON", plainCommand, unable},
		{"HROSLY", plainCommand, unable},
		{"HROSLY/L/5NM/R090", plainCommand, navigate},
		{"HROSLY/R270/2M", plainCommand, navigate},
		{"EXPDIRROSLY", plainCommand, navigate},
		{"ERSTAR", plainCommand, unable},
		{"ERSTAR/ROSLY", plainCommand, unable},
		{"ERSID/ROSLY", plainCommand, unable},
		{"POC", plainCommand, navigate},
		{"H120/DWAVEY", plainCommand, whenAble},
		{"L120/RDROSLY", plainCommand, whenAble},
		{"R120/LDROSLY", plainCommand, whenAble},
		{"LV60/H090", plainCommand, notPassing},
		{"LV80/DROSLY", plainCommand, notPassing},
		{"RC100/R010", plainCommand, notPassing},
		{"RC60/H090", plainCommand, heading},
		{"RC60/L130", plainCommand, heading},
		{"RC60/R20D", plainCommand, heading},
		{"RC60/T20L", plainCommand, heading},
		{"RC60/DROSLY", plainCommand, navigate},
		{"RC60/LDROSLY", plainCommand, navigate},
		{"RC60/RDROSLY", plainCommand, navigate},
		{"RC60/DZZZZZ", plainCommand, unable},
		{"RC60/H", plainCommand, heading},
		{"LV60/H", plainCommand, notPassing},
		{"RC60/S210", plainCommand, speed},
		{"RC60/S210+", plainCommand, speed},
		{"RC60/S", plainCommand, speed},
		{"RC60/SPUB", plainCommand, speed},
		{"RC60/SMIN", plainCommand, speed},
		{"RC60/SMAX", plainCommand, speed},
		{"LV60/S210", plainCommand, notPassing},
		{"LV60/M78", plainCommand, notPassing},
		{"RC60/FC", plainCommand, contact},
		{"LV60/FC", plainCommand, notPassing},
		{"RC60/TO", plainCommand, unable},
		{"LV60/TO/118100", plainCommand, notPassing},

		// Altitudes
		{"C170", altitudeAssignment, altitude},
		{"D20", altitudeAssignment, altitude},
		{"A120", altitudeAssignment, altitude},
		{"D20/PD", plainCommand, altitude},
		{"C170/PD", plainCommand, altitude},
		{"A20/PD", plainCommand, altitude},
		{"D20/PD40", plainCommand, altitude},
		{"D20/PD80", plainCommand, unable}, // 8,000 is not on the way down from 6,000
		{"TD20/PD", plainCommand, altitude},
		{"TD20/PD40", plainCommand, altitude},
		{"TC170", plainCommand, altitude},
		{"TD20", plainCommand, altitude},
		{"TA120", plainCommand, altitude},
		{"VFR", plainCommand, "speech.VFRIntent"},
		{"VFR/A45", plainCommand, "speech.VFRIntent"},
		{"VFR/A45-", plainCommand, "speech.VFRIntent"},
		{"VFR/A", plainCommand, unable},
		{"ED", plainCommand, unable},
		{"ED50", plainCommand, unable},
		{"EC", plainCommand, unable},
		{"EC100", plainCommand, unable},
		{"GRD", plainCommand, unable},
		{"GRC", plainCommand, unable},
		{"GR50", plainCommand, unable},
		{"SA", plainCommand, "speech.ReportAltitudeIntent"},

		// Crossing restrictions and procedures
		{"CCAMRN/A110+", plainCommand, navigate},
		{"CROSLY/A30/S210", plainCommand, navigate},
		{"CROSLY/M78", plainCommand, navigate},
		{"CROSLY/5W/A30", plainCommand, unable},
		{"CDME10/A30+", plainCommand, unable},
		{"CSIE/A110", plainCommand, unable},
		{"CVALRE/A50", plainCommand, unable},
		{"CDMESR/A30", plainCommand, unable},
		{"CVS", plainCommand, unable},
		{"CVS/A100", plainCommand, unable},
		{"DVS", plainCommand, unable},
		{"DVS/A120", plainCommand, unable},
		{"AROSLY/C50", plainCommand, altitude},
		{"AROSLY/D30", plainCommand, altitude},
		{"AROSLY/S230", plainCommand, speed},

		// Speeds
		{"S210", plainCommand, speed},
		{"S", plainCommand, speed},
		{"S180+", plainCommand, speed},
		{"S180-", plainCommand, speed},
		{"TS210", plainCommand, speed},
		{"SMIN", plainCommand, speed},
		{"SMAX", plainCommand, speed},
		{"SPRES", plainCommand, speed},
		{"SPUB", plainCommand, speed},
		{"S-20", plainCommand, speed},
		{"S+10", plainCommand, speed},
		{"TS-20", plainCommand, speed},
		{"M78", plainCommand, unable},
		{"M78+", plainCommand, unable},
		{"TM78", plainCommand, unable},
		{"S210/U5", plainCommand, speed},
		{"S210/U5DME", plainCommand, speed},
		{"S210/UROSLY", plainCommand, speed},
		{"S170/UFAF", plainCommand, speed},
		{"S250/UROSLY/210", plainCommand, "speech.CompoundSpeedIntent"},
		{"S250/UROSLY/210/UCAMRN/180", plainCommand, "speech.CompoundSpeedIntent"},
		{"SS", plainCommand, "speech.ReportSpeedIntent"},
		{"SI", plainCommand, "speech.ReportSpeedIntent"},
		{"SM", plainCommand, unable},

		// Transponder
		{"SQ1200", plainCommand, transpond},
		{"SQS", plainCommand, transpond},
		{"SQA", plainCommand, transpond},
		{"SQON", plainCommand, transpond},
		{"ID", plainCommand, transpond},

		// Approaches
		{"EI22L", plainCommand, approach},
		{"E", plainCommand, approach},
		{"EVA22L", plainCommand, approach},
		{"CI22L", approachClearance, cleared},
		{"C", approachClearance, cleared},
		{"CSI", approachClearance, cleared},
		{"CSII22L", approachClearance, cleared},
		{"CVA22L", approachClearance, unable},
		{"CVA", approachClearance, unable},
		{"CRWY22L", approachClearance, cleared},
		{"AROSLY/CRWY22L", plainCommand, approach},
		{"CI22L/LAHSO4R", approachClearance, cleared},
		{"CVA22L/LAHSO4R", approachClearance, unable},
		{"AROSLY/C", plainCommand, approach},
		{"AROSLY/CI22L", plainCommand, approach},
		{"AROSLY/CSII22L", plainCommand, approach},
		{"AROSLY/I", plainCommand, approach},
		{"I", plainCommand, approach},
		{"II22L", plainCommand, approach},
		{"CAC", plainCommand, unable},
		{"SAYAPP", plainCommand, unable},
		{"SAC", plainCommand, "speech.AircraftTypeIntent"},
		{"REPEST", plainCommand, unable},

		// Frequency changes
		{"FC", frequencyChange, contact},
		{"CT2B", frequencyChange, contact},
		{"RST", frequencyChange, contact},
		{"TO", frequencyChange, unable},
		{"TO/119100", frequencyChange, unable},

		// Advisories and the rest
		{"ATIS/B", plainCommand, "speech.ATISIntent"},
		{"AP", plainCommand, "speech.LookForFieldIntent"},
		{"AP/2/8", plainCommand, "speech.LookForFieldIntent"},
		{"RP", plainCommand, unable},
		{"RP/3/3", plainCommand, unable},
		{"RP/BRIDGE", plainCommand, unable},
		{"RP/3/3/BRIDGE", plainCommand, unable},
		{"TRAFFIC", plainCommand, traffic},
		{"TRAFFIC/INSIGHT", plainCommand, traffic},
		{"TRAFFIC/1/5/30", plainCommand, traffic},
		{"TRAFFIC/1/5/UNK", plainCommand, traffic},
		{"TRAFFIC/1/5/+10", plainCommand, traffic},
		{"TRAFFIC/1/5/-10", plainCommand, traffic},
		{"TRAFFIC/NOMORE", plainCommand, "speech.RogerIntent"},
		{"VISSEP", plainCommand, unable},
		{"APPROVED", plainCommand, none},
		{"CWT", plainCommand, "speech.CautionWakeTurbulenceIntent"},
		{"GA", plainCommand, none},
		{"GOA", plainCommand, unable}, // not cleared for an approach
		{"UP", plainCommand, none},
		{"ROGER", plainCommand, "speech.RogerIntent"},
		{"CALLSIGN", plainCommand, "speech.SayCallsignIntent"},
		// The test aircraft is not cleared for its approach. 2B tracks it.
		{"AROSLY/TO", plainCommand, unable},
		{"AROSLY/TO/118100", plainCommand, unable},
		{"AROSLY/FC", plainCommand, contact},
		{"AFAF/TO", plainCommand, unable},
		// The test aircraft is not on a STAR.
		{"DVS/R22L", plainCommand, unable},
		{"DVS/R09W", plainCommand, unable},
		{"DVS/RNE", plainCommand, unable},
		{"DVS/LS", plainCommand, unable},
		{"DVS/A100/R22L", plainCommand, unable},
		{"AGAIN", plainCommand, none},
		{"SAYAGAIN/HEADING", sayAgainRequest, "speech.SayAgainIntent"},
		{"SAYAGAIN/CALLSIGN", sayAgainRequest, "speech.MixUpIntent"},
		{"X", plainCommand, none},
	}
	for _, tc := range tests {
		s, callsign := newCommandTestSim(t)
		if kind := s.commandKind(tc.command); kind != tc.kind {
			t.Errorf("%s: %s, want %s", tc.command, kind, tc.kind)
		}
		intent, err := s.runOneControlCommand(E2ETCW(), callsign, tc.command, 0)
		if err != nil {
			t.Errorf("%s: %v", tc.command, err)
		} else if got := fmt.Sprintf("%T", intent); got != tc.intent {
			t.Errorf("%s: response %s (%+v), want %s", tc.command, got, intent, tc.intent)
		} else if intent != nil {
			speech.RenderIntents([]speech.CommandIntent{intent}, s.textRand)
		}
	}
}

// TestParseControlCommandContact checks that CT is a handoff only if a
// controller has the id that follows it.
func TestParseControlCommandContact(t *testing.T) {
	s, _ := newCommandTestSim(t)
	for command, want := range map[string]commandKind{
		"CT2B": frequencyChange,
		"CTTL": approachClearance,
		"CT":   approachClearance,
	} {
		if kind := s.commandKind(command); kind != want {
			t.Errorf("%s: %s, want %s", command, kind, want)
		}
	}
}

func TestParseControlCommandInvalid(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	for _, command := range []string{
		"", "Q", "5", "/", "F", "FCX", "G", "GRX", "V", "VISSEPX", "NOTCLEARED",
		"D", "DAB", "DABCDEF", "DROSLY/X180", "I/", "IWAVEY/361", "J", "HROSLY/INVALID/R090",
		"AROSLY/", "AROSLY/X", "AROSLY/C/I", "AROSLY/D", "AP/13/8", "AP/2",
		"CDME10", "CDME10/X", "CROSLY/X", "CROSLY/A", "CROSLY/A50-30", "CVS/100", "DVS/A601",
		"M7", "M788", "T", "TL", "T5X", "TX50", "TAX", "LABC", "DROSLY/HX", "S2X0", "AROSLY/SX",
		"C99999999999999999999",
		"TRAFFIC/1/5", "TRAFFIC/13/5/30", "TRAFFIC/1/0/30", "TRAFFIC/1/5/X",
		"RP/", "RP/3/3/", "RP/1/2/3/4", "SAYAGAIN/BOGUS",
		"H-5", "H+20", "L-5", "R-5D", "T-5L", "TC-50", "DROSLY/H-180", "CCAMRN/A-10+",
		"CDME10/A-30+", "S180--5", "M-7", "TRAFFIC/1/5/--30", "TRAFFIC/1/5/+-30", "TRAFFIC/1/5/+",
		"ERSTAR/",
		"VFR/", "VFR/AX", "VFR/A45+", "VFR/A0", "VFR/A-45", "VFRX", "POCX", "P",
		"UPX", "U", "ROGERX",
		"REPESTX", "SAYAPPX", "SACX",
		"H120/D", "H120/DA", "L120/D", "R120/RD",
		"LV", "LV50", "LV50/", "LV/H090", "LV0/H090", "LV601/H090", "LV-50/H090", "LVX/H090",
		"LV50/X", "LV50/HX", "LV50/DAB", "LV50/T0L", "LV50/TL", "LV50/L0D", "LV50/H090/J",
		"LV50/DROSLY/H180", "LV50/LD", "RC", "RCX", "RC50", "RC50/R", "RC50/T20X",
		"LV50/SX", "LV50/S250/UROSLY", "LV50/S-20", "LV50/M7", "LV50/M788", "LV50/SPUBX", "LV50/TOX", "LV50/FCX",
		"S-0", "S+101", "S+250", "S-", "S-X", "TS+", "SPUBX",
		"AROSLY/TO/X", "AROSLY/FCX", "A/TO",
		"D20/PDX", "D20/PD0", "D20/PD-40", "C170/PD+80",
		"DVS/LX", "DVS/R", "DVS/R22B", "DVS/R36Q", "DVS/R22L/LS", "DVS/A100/A120", "DVS/X",
	} {
		if _, err := s.runOneControlCommand(E2ETCW(), callsign, command, 0); err != ErrInvalidCommandSyntax {
			t.Errorf("%q: got error %v, want %v", command, err, ErrInvalidCommandSyntax)
		}
	}
}

// TestParseSTTTestCommands checks that the sim can parse every command that
// the speech recognition tests expect the decoder to give it.
func TestParseSTTTestCommands(t *testing.T) {
	for _, dir := range []string{"../speech/stt/tests"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.json"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: no test files: %v", dir, err)
		}
		for _, file := range files {
			contents, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var test struct {
				Command string `json:"command"`
			}
			if err := json.Unmarshal(contents, &test); err != nil {
				t.Fatalf("%s: %v", file, err)
			}

			commands := strings.Fields(test.Command)
			if len(commands) > 0 && (commands[0] == correctionCommand || commands[0] == rollbackCommand) {
				commands = commands[1:]
			}
			for _, command := range commands {
				s, callsign := newCommandTestSim(t)
				res := s.RunControlCommands(E2ETCW(), callsign, command, 0, 0, "", false)
				if res.Error != nil {
					t.Errorf("%s: %s: %v", filepath.Base(file), command, res.Error)
				}
			}
		}
	}
}

// TestInstructionReadbacks checks what the pilot says back to instructions
// whose readback differs from that of the commands they run.
func TestInstructionReadbacks(t *testing.T) {
	for command, want := range map[string][]string{
		"H120/DWAVEY":  {"heading", ", when able, direct wavey"},
		"L120/RDROSLY": {"left", ", when able, turn right direct"},
		"VFR":          {"v f r"},
		"VFR/A45":      {"v f r at", "five hundred"},
		"VFR/A45-":     {"v f r at or below", "five hundred"},
		"POC":          {"on course"},
		"ROGER":        {"roger"},
		"EXPDIRROSLY":  {"direct ros"},
	} {
		s, callsign := newCommandTestSim(t)
		res := s.RunControlCommands(E2ETCW(), callsign, command, 0, 0, "", false)
		got := strings.ReplaceAll(strings.ToLower(res.ReadbackSpokenText), "5 hundred", "five hundred")
		for _, w := range want {
			if res.Error != nil || !strings.Contains(got, w) {
				t.Errorf("%s: read back %q (%v), want it to include %q", command, got, res.Error, w)
			}
		}
	}
}

// TestRunwayHeading checks that a departure flies the heading of the runway
// it departed until it is too far from its departure end, and that other
// aircraft refuse.
func TestRunwayHeading(t *testing.T) {
	end, ok := av.LookupOppositeRunway(db.Lookups{}, "KJFK", "31L")
	if !ok {
		t.Fatal("no runway opposite KJFK 31L")
	}
	for _, tc := range []struct {
		name   string
		runway av.RunwayID
		nm     float32 // distance from the departure end
		flown  bool
	}{
		{"departure", "31L", 1, true},
		{"runway variant", "31L.All", 2.5, true},
		{"too far", "31L", 3.5, false},
		{"entered the sim in flight", "", 1, false},
	} {
		s, callsign := newCommandTestSim(t)
		ac := s.Aircraft[callsign]
		ac.DepartureAirport, ac.DepartureRunway = "KJFK", tc.runway
		ac.Nav.FlightState.MagneticVariation = 13
		ac.Nav.FlightState.Position = math.Offset2LL(end.Start, 301, tc.nm)

		intent, err := s.runOneControlCommand(E2ETCW(), callsign, "HRWY", 0)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		hdg, ok := ac.Nav.AssignedHeading()
		if ok != tc.flown {
			t.Errorf("%s: assigned heading %v, want %v (%+v)", tc.name, ok, tc.flown, intent)
		}
		if tc.flown && math.HeadingDifference(hdg, 314) > 2 {
			t.Errorf("%s: heading %v, want about 314", tc.name, hdg)
		}
		rt := speech.RenderIntents([]speech.CommandIntent{intent}, s.textRand)
		rd, err := rt.Render(s.textRand)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		want := "not departing a runway"
		if tc.flown {
			want = "runway heading"
		}
		if !strings.Contains(strings.ToLower(rd.Written), want) {
			t.Errorf("%s: readback %q, want %q", tc.name, rd.Written, want)
		}
	}
}

func TestParseHold(t *testing.T) {
	tests := []struct {
		name          string
		command       string
		wantFix       string
		wantHold      *av.Hold
		wantErr       bool
		errContains   string
		checkTurn     bool
		wantTurnDir   av.TurnDirection
		checkLeg      bool
		wantLegLength float32
		wantLegTime   float32
		checkRadial   bool
		wantRadial    math.MagneticHeading
	}{
		{
			name:     "Published hold - no options",
			command:  "JIMEE",
			wantFix:  "JIMEE",
			wantHold: nil,
			wantErr:  false,
		},
		{
			name:        "Controller hold - left turns with radial",
			command:     "JIMEE/L/R090",
			wantFix:     "JIMEE",
			wantErr:     false,
			checkTurn:   true,
			wantTurnDir: av.TurnLeft,
			checkRadial: true,
			wantRadial:  90,
			checkLeg:    true,
			wantLegTime: 1.0,
		},
		{
			name:        "Controller hold - right turns with radial",
			command:     "JIMEE/R/R270",
			wantFix:     "JIMEE",
			wantErr:     false,
			checkTurn:   true,
			wantTurnDir: av.TurnRight,
			checkRadial: true,
			wantRadial:  270,
			checkLeg:    true,
			wantLegTime: 1.0,
		},
		{
			name:          "Controller hold - distance legs",
			command:       "JIMEE/5NM/R180",
			wantFix:       "JIMEE",
			wantErr:       false,
			checkLeg:      true,
			wantLegLength: 5.0,
			wantLegTime:   0,
			checkRadial:   true,
			wantRadial:    180,
		},
		{
			name:          "Controller hold - time legs",
			command:       "JIMEE/2M/R045",
			wantFix:       "JIMEE",
			wantErr:       false,
			checkLeg:      true,
			wantLegTime:   2.0,
			wantLegLength: 0,
			checkRadial:   true,
			wantRadial:    45,
		},
		{
			name:          "Controller hold - all options",
			command:       "JIMEE/L/5NM/R090",
			wantFix:       "JIMEE",
			wantErr:       false,
			checkTurn:     true,
			wantTurnDir:   av.TurnLeft,
			checkLeg:      true,
			wantLegLength: 5.0,
			wantLegTime:   0,
			checkRadial:   true,
			wantRadial:    90,
		},
		{
			name:        "Controller hold - variable digit radial (2 digits)",
			command:     "JIMEE/R90",
			wantFix:     "JIMEE",
			wantErr:     false,
			checkRadial: true,
			wantRadial:  90,
		},
		{
			name:        "Controller hold - variable digit radial (1 digit)",
			command:     "JIMEE/R5",
			wantFix:     "JIMEE",
			wantErr:     false,
			checkRadial: true,
			wantRadial:  5,
		},
		{
			name:        "Controller hold - lowercase options normalized",
			command:     "jimee/l/5nm/r090",
			wantFix:     "JIMEE",
			wantErr:     false,
			checkTurn:   true,
			wantTurnDir: av.TurnLeft,
		},
		{
			name:        "Error - conflicting turn directions",
			command:     "JIMEE/L/R/R090",
			wantErr:     true,
			errContains: "conflicting hold options: both left and right turns",
		},
		{
			name:        "Error - conflicting leg types",
			command:     "JIMEE/2M/5NM/R090",
			wantErr:     true,
			errContains: "conflicting hold options: both distance and time legs",
		},
		{
			name:        "Error - duplicate left turns",
			command:     "JIMEE/L/L/R090",
			wantErr:     true,
			errContains: "duplicate hold option: left turns",
		},
		{
			name:        "Error - duplicate right turns",
			command:     "JIMEE/R/R/R090",
			wantErr:     true,
			errContains: "duplicate hold option: right turns",
		},
		{
			name:        "Error - duplicate distance legs",
			command:     "JIMEE/5NM/3NM/R090",
			wantErr:     true,
			errContains: "duplicate hold option: distance legs",
		},
		{
			name:        "Error - duplicate time legs",
			command:     "JIMEE/2M/3M/R090",
			wantErr:     true,
			errContains: "duplicate hold option: time legs",
		},
		{
			name:        "Error - duplicate radials",
			command:     "JIMEE/R090/R180",
			wantErr:     true,
			errContains: "duplicate hold option: radial",
		},
		{
			name:        "Error - missing radial for controller hold",
			command:     "JIMEE/L",
			wantErr:     true,
			errContains: "radial (Rxxx) is required",
		},
		{
			name:        "Error - invalid distance",
			command:     "JIMEE/XNM/R090",
			wantErr:     true,
			errContains: "invalid distance",
		},
		{
			name:        "Error - negative distance",
			command:     "JIMEE/-5NM/R090",
			wantErr:     true,
			errContains: "invalid distance",
		},
		{
			name:        "Error - zero distance",
			command:     "JIMEE/0NM/R090",
			wantErr:     true,
			errContains: "invalid distance",
		},
		{
			name:        "Error - invalid time",
			command:     "JIMEE/XM/R090",
			wantErr:     true,
			errContains: "invalid time",
		},
		{
			name:        "Error - negative time",
			command:     "JIMEE/-2M/R090",
			wantErr:     true,
			errContains: "invalid time",
		},
		{
			name:        "Error - zero time",
			command:     "JIMEE/0M/R090",
			wantErr:     true,
			errContains: "invalid time",
		},
		{
			name:        "Error - invalid radial format",
			command:     "JIMEE/RX",
			wantErr:     true,
			errContains: "invalid radial",
		},
		{
			name:        "Error - radial too large",
			command:     "JIMEE/R361",
			wantErr:     true,
			errContains: "invalid radial",
		},
		{
			name:        "Error - negative radial",
			command:     "JIMEE/R-90",
			wantErr:     true,
			errContains: "invalid radial",
		},
		{
			name:        "Error - invalid option",
			command:     "JIMEE/INVALID/R090",
			wantErr:     true,
			errContains: "invalid hold option",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotFix, gotHold, ok := parseHold(tt.command)

			if tt.wantErr {
				if ok {
					t.Errorf("parseHold() expected error, got success")
					return
				}
				return
			}

			if !ok {
				t.Errorf("parseHold() unexpected failure")
				return
			}

			if gotFix != tt.wantFix {
				t.Errorf("parseHold() fix = %v, want %v", gotFix, tt.wantFix)
			}

			// If no checks are specified, we expect a published hold (nil)
			expectPublishedHold := !tt.checkTurn && !tt.checkLeg && !tt.checkRadial

			if expectPublishedHold {
				if gotHold != nil {
					t.Errorf("parseHold() hold = %v, want nil", gotHold)
				}
				return
			}

			if gotHold == nil {
				t.Errorf("parseHold() hold = nil, want non-nil")
				return
			}

			if gotHold.Fix != tt.wantFix {
				t.Errorf("parseHold() hold.Fix = %v, want %v", gotHold.Fix, tt.wantFix)
			}

			if tt.checkTurn && gotHold.TurnDirection != tt.wantTurnDir {
				t.Errorf("parseHold() hold.TurnDirection = %v, want %v", gotHold.TurnDirection, tt.wantTurnDir)
			}

			if tt.checkLeg {
				if gotHold.LegLengthNM != tt.wantLegLength {
					t.Errorf("parseHold() hold.LegLengthNM = %v, want %v", gotHold.LegLengthNM, tt.wantLegLength)
				}
				if gotHold.LegMinutes != tt.wantLegTime {
					t.Errorf("parseHold() hold.LegMinutes = %v, want %v", gotHold.LegMinutes, tt.wantLegTime)
				}
			}

			if tt.checkRadial && gotHold.InboundCourse != tt.wantRadial {
				t.Errorf("parseHold() hold.InboundCourse = %v, want %v", gotHold.InboundCourse, tt.wantRadial)
			}
		})
	}
}

func TestParseInterceptRadial(t *testing.T) {
	tests := []struct {
		command      string
		wantFix      string
		wantRadial   int
		wantOutbound bool
		wantOk       bool
	}{
		{command: "WAVEY/050", wantFix: "WAVEY", wantRadial: 50, wantOk: true},
		{command: "WAVEY/50", wantFix: "WAVEY", wantRadial: 50, wantOk: true},
		{command: "WAVEY/050I", wantFix: "WAVEY", wantRadial: 50, wantOk: true},
		{command: "WAVEY/050O", wantFix: "WAVEY", wantRadial: 50, wantOutbound: true, wantOk: true},
		{command: "wavey/360o", wantFix: "WAVEY", wantRadial: 360, wantOutbound: true, wantOk: true},
		{command: "WAVEY/000"},
		{command: "WAVEY/361"},
		{command: "WAVEY/"},
		{command: "WAVEY"},
		{command: "/050"},
		{command: "WAVEY/05X"},
		{command: "WAVEY/050IO"},
	}

	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			fix, radial, outbound, ok := parseInterceptRadial(tt.command)
			if ok != tt.wantOk {
				t.Fatalf("parseInterceptRadial() ok = %v, want %v", ok, tt.wantOk)
			}
			if !ok {
				return
			}
			if fix != tt.wantFix || radial != tt.wantRadial || outbound != tt.wantOutbound {
				t.Errorf("parseInterceptRadial() = (%q, %d, %v), want (%q, %d, %v)",
					fix, radial, outbound, tt.wantFix, tt.wantRadial, tt.wantOutbound)
			}
		})
	}
}

func TestParseHeading(t *testing.T) {
	for _, tc := range []struct {
		spec    string
		hdg     int
		toJoin  bool
		wantErr bool
	}{
		{spec: "120", hdg: 120},
		{spec: "120/J", hdg: 120, toJoin: true},
		{spec: "/J", wantErr: true},
		{spec: "WAVEY", wantErr: true},
	} {
		hdg, toJoin, err := parseHeading(tc.spec)
		if (err != nil) != tc.wantErr {
			t.Errorf("parseHeading(%q) error = %v, want error %v", tc.spec, err, tc.wantErr)
		} else if err == nil && (hdg != tc.hdg || toJoin != tc.toJoin) {
			t.Errorf("parseHeading(%q) = (%d, %v), want (%d, %v)", tc.spec, hdg, toJoin, tc.hdg, tc.toJoin)
		}
	}
}

func TestRunOneControlCommandInterceptRadial(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())

	wavey, ok := db.DB.LookupWaypoint("WAVEY")
	if !ok {
		t.Fatal("WAVEY not found")
	}

	newSim := func() (*Sim, av.ADSBCallsign) {
		callsign := av.ADSBCallsign("TEST123")
		s := NewTestSim(lg)
		s.State.CurrentConsolidation["TCW1"] = &TCPConsolidation{PrimaryTCP: "1A"}
		s.Aircraft[callsign] = &Aircraft{
			ADSBCallsign:        callsign,
			ControllerFrequency: "1A",
			Nav: nav.Nav{
				Instructions: nav.Instructions{
					Waypoints: []av.Waypoint{{Fix: "WAVEY", Location: wavey}},
				},
				// Ten miles north of WAVEY heading east, so the 050 radial
				// lies ahead of the aircraft and northeast of the fix.
				FlightState: nav.FlightState{
					Position:          math.Point2LL{wavey[0], wavey[1] + 10.0/60},
					Heading:           90,
					NmPerLongitude:    math.NMPerLongitudeAt(wavey),
					MagneticVariation: 13,
				},
				Rand: rand.Make(),
			},
		}
		return s, callsign
	}

	for _, tc := range []struct {
		command      string
		wantRadial   math.MagneticHeading
		wantOutbound bool
	}{
		{command: "IWAVEY/050", wantRadial: 50},
		{command: "IWAVEY/050O", wantRadial: 50, wantOutbound: true},
	} {
		t.Run(tc.command, func(t *testing.T) {
			s, callsign := newSim()
			intent, err := s.runOneControlCommand("TCW1", callsign, tc.command, 0)
			if err != nil {
				t.Fatalf("runOneControlCommand() returned error: %v", err)
			}
			navIntent, ok := intent.(speech.NavigationIntent)
			if !ok {
				t.Fatalf("runOneControlCommand() returned %T, want speech.NavigationIntent", intent)
			}
			if navIntent.Type != speech.NavInterceptRadial || navIntent.Fix != "WAVEY" ||
				navIntent.Radial != tc.wantRadial || navIntent.Outbound != tc.wantOutbound {
				t.Errorf("got %+v, want intercept of the WAVEY %v radial, outbound %v",
					navIntent, tc.wantRadial, tc.wantOutbound)
			}
			if dh := s.Aircraft[callsign].Nav.DeferredNavHeading; dh == nil || len(dh.Heading.Maneuvers) == 0 {
				t.Error("no maneuvers were queued for the intercept")
			}
		})
	}
}

func TestRunOneControlCommandAtFixClearedStraightInApproach(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())

	appr := &av.Approach{
		FullName: "RNAV Runway 24",
		Waypoints: []av.WaypointArray{
			{
				{Fix: "MATTY"},
			},
		},
	}

	callsign := av.ADSBCallsign("TEST123")
	s := NewTestSim(lg)
	s.State.CurrentConsolidation["TCW1"] = &TCPConsolidation{PrimaryTCP: "1A"}
	s.Aircraft[callsign] = &Aircraft{
		ADSBCallsign:        callsign,
		ControllerFrequency: "1A",
		Nav: nav.Nav{
			Instructions: nav.Instructions{
				Waypoints: []av.Waypoint{
					{Fix: "MATTY"},
				},
				Approach: nav.Approach{
					Assigned:   appr,
					AssignedId: "RG24",
				},
			},
		},
	}

	intent, err := s.runOneControlCommand("TCW1", callsign, "AMATTY/CSIRG24", 0)
	if err != nil {
		t.Fatalf("runOneControlCommand() returned error: %v", err)
	}

	approachIntent, ok := intent.(speech.ApproachIntent)
	if !ok {
		t.Fatalf("runOneControlCommand() returned %T, want speech.ApproachIntent", intent)
	}
	if approachIntent.Type != speech.ApproachAtFixCleared {
		t.Fatalf("runOneControlCommand() intent type = %v, want %v", approachIntent.Type, speech.ApproachAtFixCleared)
	}
	if !approachIntent.StraightIn {
		t.Fatal("runOneControlCommand() did not preserve straight-in clearance")
	}
	if approachIntent.Fix != "MATTY" {
		t.Fatalf("runOneControlCommand() fix = %q, want %q", approachIntent.Fix, "MATTY")
	}
	if s.Aircraft[callsign].Nav.Approach.AtFixClearedRoute == nil {
		t.Fatal("AtFixClearedRoute was not populated")
	}
}

// An approach whose scenario name reads as an expedite command ("D26" at
// KLNS) is still expected as an approach; without such an approach the
// command is the expedite.
func TestRunOneControlCommandExpectApproachNamedLikeExpedite(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	callsign := av.ADSBCallsign("TEST123")
	for _, tc := range []struct {
		name       string
		approaches map[string]*av.Approach
		expect     bool
	}{
		{"approach D26", map[string]*av.Approach{"D26": {FullName: "VOR DME Runway 26", Type: av.VORApproach, Runway: "26",
			Waypoints: []av.WaypointArray{{{Fix: "AVOCI"}}}}}, true},
		{"no such approach", nil, false},
	} {
		s := NewTestSim(lg)
		s.State.CurrentConsolidation["TCW1"] = &TCPConsolidation{PrimaryTCP: "1A"}
		s.State.Airports["KLNS"] = &av.Airport{Approaches: tc.approaches}
		s.Aircraft[callsign] = &Aircraft{
			ADSBCallsign:        callsign,
			ControllerFrequency: "1A",
			ArrivalAirport:      "KLNS",
			Nav: nav.Nav{
				Instructions: nav.Instructions{
					Waypoints: []av.Waypoint{{Fix: "AVOCI"}},
				},
				FlightState: nav.FlightState{Altitude: 8000},
			},
		}

		intent, err := s.runOneControlCommand("TCW1", callsign, "ED26", 0)
		if err != nil {
			t.Fatalf("%s: runOneControlCommand() returned error: %v", tc.name, err)
		}
		approachIntent, ok := intent.(speech.ApproachIntent)
		if ok != tc.expect {
			t.Fatalf("%s: runOneControlCommand() returned %T (%v), expected an approach intent: %v", tc.name, intent, intent, tc.expect)
		}
		if ok && (approachIntent.Type != speech.ApproachExpect || s.Aircraft[callsign].Nav.Approach.AssignedId != "D26") {
			t.Errorf("%s: intent %v, assigned approach %q", tc.name, approachIntent, s.Aircraft[callsign].Nav.Approach.AssignedId)
		}
	}
}

func TestRunOneControlCommandJoin(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())

	fixes := make(map[string]math.Point2LL)
	for _, id := range []string{"CYN", "WHITE", "DIXIE", "MOVFA"} {
		p, ok := db.DB.LookupWaypoint(id)
		if !ok {
			t.Fatalf("%s not found", id)
		}
		fixes[id] = p
	}

	// Ten miles to the left of the V1 leg from WHITE to DIXIE, heading to
	// cross it partway along.
	const magneticVariation = 13
	nmPerLong := math.NMPerLongitudeAt(fixes["WHITE"])
	white, dixie := math.LL2NM(fixes["WHITE"], nmPerLong), math.LL2NM(fixes["DIXIE"], nmPerLong)
	leg := math.Normalize2f(math.Sub2f(dixie, white))
	pos := math.NM2LL(math.Add2f(math.Lerp2f(0.5, white, dixie), math.Scale2f([2]float32{-leg[1], leg[0]}, 10)), nmPerLong)
	headingTo := func(t float32) int {
		target := math.NM2LL(math.Lerp2f(t, white, dixie), nmPerLong)
		return int(math.TrueToMagnetic(math.Heading2LL(pos, target), magneticVariation))
	}

	newSim := func(sid, star string, onSTAR bool) (*Sim, av.ADSBCallsign) {
		callsign := av.ADSBCallsign("TEST123")
		s := NewTestSim(lg)
		s.State.CurrentConsolidation["TCW1"] = &TCPConsolidation{PrimaryTCP: "1A"}

		var wps []av.Waypoint
		for _, id := range []string{"CYN", "WHITE", "DIXIE", "MOVFA"} {
			wp := av.Waypoint{Fix: id, Location: fixes[id]}
			wp.SetOnSTAR(onSTAR)
			wps = append(wps, wp)
		}
		hdg := math.MagneticHeading(headingTo(0.75))
		s.Aircraft[callsign] = &Aircraft{
			ADSBCallsign:        callsign,
			ControllerFrequency: "1A",
			SID:                 sid,
			STAR:                star,
			Nav: nav.Nav{
				Instructions: nav.Instructions{
					Heading:   nav.Heading{Assigned: &hdg},
					Waypoints: wps,
				},
				FlightState: nav.FlightState{
					Position:          pos,
					Heading:           hdg,
					NmPerLongitude:    nmPerLong,
					MagneticVariation: magneticVariation,
				},
				Rand: rand.Make(),
			},
		}
		return s, callsign
	}

	run := func(t *testing.T, s *Sim, callsign av.ADSBCallsign, command string) speech.CommandIntent {
		t.Helper()
		intent, err := s.runOneControlCommand("TCW1", callsign, command, 0)
		if err != nil {
			t.Fatalf("%s: runOneControlCommand() returned error: %v", command, err)
		}
		return intent
	}
	wantNavigation := func(t *testing.T, intent speech.CommandIntent, want speech.NavigationIntent) {
		t.Helper()
		if got, ok := intent.(speech.NavigationIntent); !ok || got != want {
			t.Errorf("got %+v, want %+v", intent, want)
		}
	}
	wantUnable := func(t *testing.T, intent speech.CommandIntent) {
		t.Helper()
		if _, ok := intent.(speech.UnableIntent); !ok {
			t.Errorf("got %+v, want an unable response", intent)
		}
	}

	t.Run("JV1", func(t *testing.T) {
		s, callsign := newSim("", "", false)
		wantNavigation(t, run(t, s, callsign, "JV1"), speech.NavigationIntent{Type: speech.NavJoinAirway, Airway: "V1"})
		if dh := s.Aircraft[callsign].Nav.DeferredNavHeading; dh == nil || len(dh.Heading.Maneuvers) == 0 || dh.Heading.Join == nil {
			t.Error("no maneuvers were queued for the join")
		}

		// A new heading to make the same join.
		command := fmt.Sprintf("H%03d/J", headingTo(0.9))
		intent := run(t, s, callsign, command)
		hi, ok := intent.(speech.HeadingIntent)
		if !ok || hi.Join == nil || hi.Join.Type != speech.NavJoinAirway || hi.Join.Airway != "V1" {
			t.Errorf("%s: got %+v, want a heading to join V1", command, intent)
		}
	})
	t.Run("J", func(t *testing.T) {
		s, callsign := newSim("", "", false)
		if _, err := s.runOneControlCommand("TCW1", callsign, "J", 0); err != ErrInvalidCommandSyntax {
			t.Errorf("J: got error %v, want %v", err, ErrInvalidCommandSyntax)
		}
	})
	t.Run("RSTAR", func(t *testing.T) {
		s, callsign := newSim("", "CAMRN4", true)
		wantNavigation(t, run(t, s, callsign, "RSTAR"), speech.NavigationIntent{Type: speech.NavResumeSTAR, Procedure: "CAMRN4"})
	})
	t.Run("RSID without a SID", func(t *testing.T) {
		s, callsign := newSim("", "CAMRN4", true)
		wantUnable(t, run(t, s, callsign, "RSID"))
	})
	t.Run("heading to join without a join", func(t *testing.T) {
		s, callsign := newSim("", "", false)
		wantUnable(t, run(t, s, callsign, "R120/J"))
	})
}

// "Intercept the ILS runway 22L" has an aircraft that expects no approach
// expect that one and intercept it.
func TestInterceptNamedApproach(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach.Assigned = nil
	ac.ArrivalAirport = "KJFK"

	if _, err := s.runOneControlCommand(E2ETCW(), callsign, "L180", 0); err != nil {
		t.Fatalf("L180: %v", err)
	}
	intent, err := s.runOneControlCommand(E2ETCW(), callsign, "II22L", 0)
	if err != nil {
		t.Fatalf("II22L: %v", err)
	}
	if ac.Nav.Approach.Assigned == nil || ac.Nav.Approach.AssignedId != "I22L" {
		t.Errorf("expected approach %q, want I22L", ac.Nav.Approach.AssignedId)
	}
	if _, ok := intent.(speech.ApproachIntent); !ok {
		t.Errorf("got %T (%v), want an approach intent", intent, intent)
	}
	// An approach that the airport does not have is one the pilot cannot fly.
	intent, err = s.runOneControlCommand(E2ETCW(), callsign, "IWAVEY", 0)
	if _, ok := intent.(speech.UnableIntent); err != nil || !ok {
		t.Errorf("IWAVEY: got %T (%v), %v, want an unable intent", intent, intent, err)
	}
}

// "Expect runway 22L ... intercept the localizer" (#1066): an aircraft told
// to expect a runway and no approach intercepts the localizer to it, which
// it then expects, rather than saying it was never told to expect an
// approach. A runway with no approach to intercept gets an unable.
func TestInterceptApproachAfterExpectRunway(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach = nav.Approach{} // expects no approach yet
	ac.ArrivalAirport = "KJFK"
	// Another approach to the runway; the one with a localizer is flown.
	s.State.Airports["KJFK"].Approaches["R22L"] = &av.Approach{Type: av.RNAVApproach, Runway: "22L",
		FullName: "RNAV Runway 22L", Waypoints: []av.WaypointArray{{{Fix: "ROSLY"}}}}

	run := func(command string) speech.CommandIntent {
		t.Helper()
		intent, err := s.runOneControlCommand(E2ETCW(), callsign, command, 0)
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		return intent
	}

	if _, ok := run("I").(speech.UnableIntent); !ok {
		t.Error("I with neither a runway nor an approach: want an unable intent")
	}

	run("RWY22L")
	if ac.Nav.Approach.ExpectedRunway != "22L" {
		t.Fatalf("RWY22L: expected runway %q, want 22L", ac.Nav.Approach.ExpectedRunway)
	}
	run("L180")
	intent := run("I")
	if ai, ok := intent.(speech.ApproachIntent); !ok || ai.ApproachName != "ILS Runway 22L" {
		t.Errorf("I after RWY22L: got %#v, want an approach intent for the ILS Runway 22L", intent)
	}
	if ac.Nav.Approach.AssignedId != "I22L" || ac.Nav.Approach.Assigned == nil {
		t.Errorf("I after RWY22L: expected approach %q, want I22L", ac.Nav.Approach.AssignedId)
	}

	// KJFK's 31L has no approach in this sim.
	run("RWY31L")
	if ac.Nav.Approach.Assigned != nil {
		t.Fatalf("RWY31L kept the approach to 22L")
	}
	if _, ok := run("I").(speech.UnableIntent); !ok {
		t.Error("I after RWY31L: want an unable intent")
	}
	if ac.Nav.Approach.Assigned != nil {
		t.Errorf("I after RWY31L: expects %q, want no approach", ac.Nav.Approach.AssignedId)
	}
}

// A runway other than the expected approach's replaces the approach, so the
// approach can be expected again, and its runway's transition flown.
func TestRunOneControlCommandExpectRunwayReplacesApproach(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	callsign := av.ADSBCallsign("TEST123")
	s := NewTestSim(lg)
	s.State.CurrentConsolidation["TCW1"] = &TCPConsolidation{PrimaryTCP: "1A"}
	s.State.Airports["KSJC"] = &av.Airport{Approaches: map[string]*av.Approach{
		"I0L": {FullName: "ILS Runway 30L", Type: av.ILSApproach, Runway: "30L",
			Waypoints: []av.WaypointArray{{{Fix: "LUYOS"}, {Fix: "KSJC"}}}},
	}}
	s.Aircraft[callsign] = &Aircraft{
		ADSBCallsign:        callsign,
		ControllerFrequency: "1A",
		ArrivalAirport:      "KSJC",
		STARRunwayWaypoints: map[av.RunwayID]av.WaypointArray{
			"30L": {{Fix: "BRINY"}, {Fix: "LUYOS"}},
			"12R": {{Fix: "BRINY"}, {Fix: "ZORSA"}},
		},
		Nav: nav.Nav{
			Instructions: nav.Instructions{
				Waypoints: []av.Waypoint{{Fix: "SILCN"}, {Fix: "BRINY"}, {Fix: "KSJC"}},
			},
			FlightState: nav.FlightState{Altitude: 8000, ArrivalAirport: av.Waypoint{Fix: "KSJC"}},
		},
	}

	for _, tc := range []struct {
		command  string
		route    []string
		approach string
	}{
		{"EI0L", []string{"SILCN", "BRINY", "LUYOS", "KSJC"}, "I0L"},
		{"RWY12R", []string{"SILCN", "BRINY", "ZORSA", "KSJC"}, ""},
		{"EI0L", []string{"SILCN", "BRINY", "LUYOS", "KSJC"}, "I0L"},
		// The expected approach's runway keeps the approach.
		{"RWY30L", []string{"SILCN", "BRINY", "LUYOS", "KSJC"}, "I0L"},
	} {
		if _, err := s.runOneControlCommand("TCW1", callsign, tc.command, 0); err != nil {
			t.Fatalf("%s: runOneControlCommand() returned error: %v", tc.command, err)
		}
		ac := s.Aircraft[callsign]
		route := util.MapSlice(ac.Nav.Waypoints, func(wp av.Waypoint) string { return wp.Fix })
		if !slices.Equal(route, tc.route) || ac.Nav.Approach.AssignedId != tc.approach {
			t.Errorf("%s: route %v, approach %q; want %v, %q", tc.command, route, ac.Nav.Approach.AssignedId,
				tc.route, tc.approach)
		}
	}
}

// RWY assigns the runway: the aircraft flies its STAR's transition to it.
func TestRunOneControlCommandExpectRunway(t *testing.T) {
	lg := log.New(true, "error", t.TempDir())
	callsign := av.ADSBCallsign("TEST123")
	s := NewTestSim(lg)
	s.State.CurrentConsolidation["TCW1"] = &TCPConsolidation{PrimaryTCP: "1A"}
	s.State.Airports["KSJC"] = &av.Airport{}
	s.Aircraft[callsign] = &Aircraft{
		ADSBCallsign:        callsign,
		ControllerFrequency: "1A",
		ArrivalAirport:      "KSJC",
		STARRunwayWaypoints: map[av.RunwayID]av.WaypointArray{
			"30L": {{Fix: "BRINY"}, {Fix: "LUYOS"}},
			"12R": {{Fix: "BRINY"}, {Fix: "ZORSA"}},
		},
		Nav: nav.Nav{
			Instructions: nav.Instructions{
				Waypoints: []av.Waypoint{{Fix: "SILCN"}, {Fix: "BRINY"}, {Fix: "KSJC"}},
			},
			FlightState: nav.FlightState{Altitude: 8000, ArrivalAirport: av.Waypoint{Fix: "KSJC"}},
		},
	}

	for _, tc := range []struct {
		command string
		intent  speech.CommandIntent
		route   []string
	}{
		{"RWY30L", speech.ExpectRunwayIntent{Runway: "30L"}, []string{"SILCN", "BRINY", "LUYOS", "KSJC"}},
		// No transition: the aircraft keeps its route.
		{"RWY30R", speech.ExpectRunwayIntent{Runway: "30R"}, []string{"SILCN", "BRINY", "LUYOS", "KSJC"}},
		{"RWY35", speech.MakeUnableIntent("unable. We don't know that runway"), []string{"SILCN", "BRINY", "LUYOS", "KSJC"}},
	} {
		intent, err := s.runOneControlCommand("TCW1", callsign, tc.command, 0)
		if err != nil {
			t.Fatalf("%s: runOneControlCommand() returned error: %v", tc.command, err)
		}
		if !reflect.DeepEqual(intent, tc.intent) {
			t.Errorf("%s: intent %#v, want %#v", tc.command, intent, tc.intent)
		}
		route := util.MapSlice(s.Aircraft[callsign].Nav.Waypoints, func(wp av.Waypoint) string { return wp.Fix })
		if !slices.Equal(route, tc.route) {
			t.Errorf("%s: route %v, want %v", tc.command, route, tc.route)
		}
	}
}

func TestParseUncontrolledRelease(t *testing.T) {
	none := noMinutesOrZulu
	minutes := func(m int) MinutesOrZulu { return MinutesOrZulu{Minutes: m, Zulu: -1} }
	zulu := func(hhmm int) MinutesOrZulu { return MinutesOrZulu{Zulu: hhmm} }
	for spec, want := range map[string]UncontrolledRelease{
		"":             {At: none, Void: none},
		"10":           {At: none, Void: minutes(10)},
		"1435Z":        {At: none, Void: zulu(1435)},
		"@5":           {At: minutes(5), Void: none},
		"@1435Z":       {At: zulu(1435), Void: none},
		"@5/10":        {At: minutes(5), Void: minutes(10)},
		"@1435Z/1445Z": {At: zulu(1435), Void: zulu(1445)},
		"@0000Z/10":    {At: zulu(0), Void: minutes(10)},
	} {
		if got, err := parseUncontrolledRelease(spec); err != nil || got != want {
			t.Errorf("REL%s = %+v, %v; want %+v", spec, got, err, want)
		}
	}
	for _, spec := range []string{"2460Z", "135Z", "0", "90", "/H120", "10/H120", "X", "@", "@/10", "@5/", "10@5"} {
		if _, err := parseUncontrolledRelease(spec); err == nil {
			t.Errorf("REL%s: no error", spec)
		}
	}
}
