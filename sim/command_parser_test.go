// sim/command_parser_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/speech"
	"github.com/mmp/vice/wx"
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
		"D", "DAB", "DABCDEF", "DROSLY/X180", "I/", "IWAVEY", "IWAVEY/361", "J", "HROSLY/INVALID/R090",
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
		"DVS/LX", "DVS/R", "DVS/R22L/LS", "DVS/A100/A120", "DVS/X",
	} {
		if _, err := s.runOneControlCommand(E2ETCW(), callsign, command, 0); err != ErrInvalidCommandSyntax {
			t.Errorf("%q: got error %v, want %v", command, err, ErrInvalidCommandSyntax)
		}
	}
}

// TestParseSTTTestCommands checks that the sim can parse every command that
// the speech recognition tests expect the decoder to give it.
func TestParseSTTTestCommands(t *testing.T) {
	for _, dir := range []string{"../speech/stt/tests", "../speech/stt/failing_tests"} {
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

// TestClearanceLeftToExpectedApproach checks the clearances that leave the
// approach or its runway to the one the aircraft expects.
func TestClearanceLeftToExpectedApproach(t *testing.T) {
	run := func(s *Sim, callsign av.ADSBCallsign, command string) *Aircraft {
		s.RunControlCommands(E2ETCW(), callsign, command, 0, 0, "", false)
		return s.Aircraft[callsign]
	}

	for command, cleared := range map[string]bool{"CRWY22L": true, "CSIRWY22L": true, "CRWY4R": false, "AROSLY/CRWY4R": false} {
		s, callsign := newCommandTestSim(t)
		if ac := run(s, callsign, command); ac.Nav.Approach.EffectivelyCleared() != cleared {
			t.Errorf("%s: cleared %v for the expected ILS 22L, want %v", command, !cleared, cleared)
		}
	}

	t.Run("CVA with no expected approach", func(t *testing.T) {
		s, callsign := newCommandTestSim(t)
		ac := s.Aircraft[callsign]
		ac.Nav.Approach = nav.Approach{}
		ac.FieldInSight = true
		if run(s, callsign, "CVA"); ac.Nav.Approach.Cleared {
			t.Errorf("CVA with no runway to take was not refused")
		}
	})

	// CVA is the visual to the expected approach's runway, and C for an
	// expected visual is the clearance for that visual.
	for _, fieldInSight := range []bool{false, true} {
		readback := func(expect, command string) string {
			s, callsign := newCommandTestSim(t)
			s.Aircraft[callsign].FieldInSight = fieldInSight
			if expect != "" {
				run(s, callsign, expect)
			}
			return s.RunControlCommands(E2ETCW(), callsign, command, 0, 0, "", false).ReadbackSpokenText
		}
		if cva, want := readback("", "CVA"), readback("", "CVA22L"); cva != want {
			t.Errorf("field in sight %v: CVA reads back %q, CVA22L %q", fieldInSight, cva, want)
		}
		if c, want := readback("EVA22L", "C"), readback("EVA22L", "CVA22L"); c != want {
			t.Errorf("field in sight %v: C reads back %q, CVA22L %q", fieldInSight, c, want)
		}
	}
}

// TestClearanceHoldShort checks that a clearance with a hold-short runway
// passes the runway on to the pilot.
func TestClearanceHoldShort(t *testing.T) {
	for _, command := range []string{"CI22L/LAHSO4R", "C/LAHSO4R", "CRWY22L/LAHSO4R"} {
		s, callsign := newCommandTestSim(t)
		approach, straightIn, ok := s.parseApproachClearance(command)
		if !ok {
			t.Fatalf("%s is not a clearance", command)
		}
		intent, err := s.ClearedApproach(E2ETCW(), callsign, approach, straightIn, 0)
		if err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		if ci, ok := intent.(speech.ClearedApproachIntent); !ok || ci.LAHSORunway != "4R" {
			t.Errorf("%s: got %#v, want a clearance holding short of 4R", command, intent)
		}
	}
}

// TestClearanceWithoutExpect checks that an aircraft told to expect no
// approach takes a clearance for one that its route leads onto, and only
// that.
func TestClearanceWithoutExpect(t *testing.T) {
	tests := []struct {
		name     string
		command  string
		heading  bool
		accepted bool
	}{
		{"route leads onto the approach", "CI22L", false, true},
		{"straight in", "CSII22L", false, true},
		{"at a fix of the approach", "AROSLY/CI22L", false, true},
		{"at a fix off the approach", "AWAVEY/CI22L", false, false},
		{"on a heading", "CI22L", true, false},
		{"no approach named", "C", false, true},
		{"no approach named, on a heading", "C", true, false},
		{"runway named", "CRWY22L", false, true},
		{"runway with no approach the route leads onto", "CRWY4R", false, false},
		{"at a fix with no approach named", "AROSLY/C", false, true},
		{"at a fix with the runway named", "AROSLY/CRWY22L", false, true},
		{"at a fix off the approach with no approach named", "AWAVEY/C", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, callsign := newCommandTestSim(t)
			ac := s.Aircraft[callsign]
			ac.Nav.Approach = nav.Approach{}
			if tt.heading {
				hdg := math.MagneticHeading(270)
				ac.Nav.Heading = nav.Heading{Assigned: &hdg}
			}
			s.RunControlCommands(E2ETCW(), callsign, tt.command, 0, 0, "", false)
			if accepted := ac.Nav.Approach.EffectivelyCleared(); accepted != tt.accepted {
				t.Errorf("%s: cleared %v, want %v", tt.command, accepted, tt.accepted)
			}
			if !tt.accepted && ac.Nav.Approach.Assigned != nil {
				t.Errorf("%s: refused clearance left the aircraft expecting %s", tt.command, ac.Nav.Approach.AssignedId)
			}
		})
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

// TestAnswerRadioCheck checks that a pilot asked "are you with me?" says the
// call they have been waiting to make, even before they were ready to make
// it, and otherwise gives their callsign.
func TestAnswerRadioCheck(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	tcp := TCP(s.Aircraft[callsign].ControllerFrequency)
	s.addPendingContact(PendingContact{ADSBCallsign: callsign, TCP: tcp, Type: PendingTransmissionTrafficInSight,
		ReadyTime: s.State.SimTime.Add(time.Minute)})

	res := s.RunControlCommands(E2ETCW(), callsign, "UP", 0, 0, "", false)
	if got := strings.ToLower(res.ReadbackSpokenText); res.Error != nil || !strings.Contains(got, "traffic") {
		t.Errorf("answered %q (%v), want the traffic in sight call", got, res.Error)
	}
	if n := len(s.PendingContacts[tcp]); n != 0 {
		t.Errorf("%d contacts still queued, want the call taken out of the queue", n)
	}

	res = s.RunControlCommands(E2ETCW(), callsign, "UP", 0, 0, "", false)
	if got := strings.ToLower(res.ReadbackSpokenText); res.Error != nil || got != "american one 23." {
		t.Errorf("answered %q (%v), want just the callsign", got, res.Error)
	}
}

// TestSayAircraftType checks that a pilot says the type of aircraft they are
// flying.
func TestSayAircraftType(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	s.Aircraft[callsign].AircraftType = "C172"
	said := make(map[string]bool)
	for range 100 {
		res := s.RunControlCommands(E2ETCW(), callsign, "SAC", 0, 0, "", false)
		if res.Error != nil {
			t.Fatal(res.Error)
		}
		answer, _, _ := strings.Cut(res.ReadbackSpokenText, ",")
		said[strings.ToLower(answer)] = true
	}
	want := map[string]bool{"we're a skyhawk": true, "skyhawk": true,
		"we're a cessna one seventy-two": true, "cessna one seventy-two": true}
	if !maps.Equal(said, want) {
		t.Errorf("said %v, want %v", said, want)
	}
}

// TestReportEstablished checks that a pilot told to report established says
// so once they are, and that one not cleared for an approach says so.
func TestReportEstablished(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	res := s.RunControlCommands(E2ETCW(), callsign, "REPEST", 0, 0, "", false)
	if got := strings.ToLower(res.ReadbackSpokenText); !strings.Contains(got, "not cleared") {
		t.Errorf("read back %q, want that the aircraft is not cleared for an approach", got)
	}

	ac.Nav.Approach.Cleared = true
	s.RunControlCommands(E2ETCW(), callsign, "REPEST", 0, 0, "", false)
	if !ac.ReportEstablished {
		t.Fatal("not waiting to report established")
	}
	s.checkReportEstablished(ac)
	if len(s.PendingContacts) != 0 && len(s.PendingContacts[TCP(ac.ControllerFrequency)]) != 0 {
		t.Error("reported established before the aircraft was")
	}

	ac.Nav.Approach.InterceptState = nav.OnApproachCourse
	s.checkReportEstablished(ac)
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	pt := s.NextPilotTransmission(E2ETCW())
	if pt == nil || !strings.Contains(strings.ToLower(pt.Written), "established") {
		t.Fatalf("next call %+v, want the report of being established", pt)
	}
	if ac.ReportEstablished {
		t.Error("still waiting to report established after the report")
	}
}

// queueEstablishedReport has the pilot of the command test sim's aircraft,
// cleared for the approach and told to report established, become
// established and wait to say so.
func queueEstablishedReport(t *testing.T) (*Sim, *Aircraft) {
	t.Helper()
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach.Cleared = true
	s.RunControlCommands(E2ETCW(), callsign, "REPEST", 0, 0, "", false)
	ac.Nav.Approach.InterceptState = nav.OnApproachCourse
	s.checkReportEstablished(ac)
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	if s.NextPilotTransmission(E2ETCW()) == nil {
		t.Fatal("no report of being established waiting")
	}
	return s, ac
}

// TestEstablishedReportDroppedOffApproach checks that a pilot waiting to
// report established says nothing once an instruction takes the aircraft
// off the approach.
func TestEstablishedReportDroppedOffApproach(t *testing.T) {
	for _, cmd := range []string{"CAC", "H270", "A40", "DWAVEY", "RST"} {
		s, ac := queueEstablishedReport(t)
		if res := s.RunControlCommands(E2ETCW(), ac.ADSBCallsign, cmd, 0, 0, "", false); res.Error != nil {
			t.Fatalf("%s: %v", cmd, res.Error)
		}
		if pt := s.NextPilotTransmission(E2ETCW()); pt != nil {
			t.Errorf("%s: pilot still says %q", cmd, pt.Written)
		}
	}
}

// TestReportEstablishedEndsWithFrequencyChange checks that a pilot asked to
// report established does not report to the next controller.
func TestReportEstablishedEndsWithFrequencyChange(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach.Cleared = true
	s.RunControlCommands(E2ETCW(), callsign, "REPEST", 0, 0, "", false)
	s.setControllerFrequency(ac, "3C")
	ac.Nav.Approach.InterceptState = nav.OnApproachCourse
	s.checkReportEstablished(ac)
	if len(s.PendingContacts["3C"]) != 0 {
		t.Errorf("reported established to the next controller: %+v", s.PendingContacts["3C"])
	}
}

// TestTrafficNoFactorDropsInSightCall checks that a pilot waiting to call
// traffic in sight says nothing after "traffic no longer observed".
func TestTrafficNoFactorDropsInSightCall(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionTrafficInSight)
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	s.RunControlCommands(E2ETCW(), callsign, "TRAFFIC/NOMORE", 0, 0, "", false)
	if pt := s.NextPilotTransmission(E2ETCW()); pt != nil {
		t.Errorf("pilot still says %q", pt.Written)
	}
}

// TestDescendViaDropsAltitudeRequest checks that a pilot waiting to ask for
// an altitude says nothing after a descend via clearance.
func TestDescendViaDropsAltitudeRequest(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.STAR = "PARCH3"
	for i := range ac.Nav.Waypoints {
		ac.Nav.Waypoints[i].SetOnSTAR(true)
	}
	s.enqueuePilotTransmission(callsign, TCP(ac.ControllerFrequency), PendingTransmissionRequestAltitude)
	s.State.SimTime = s.State.SimTime.Add(time.Second)
	if s.NextPilotTransmission(E2ETCW()) == nil {
		t.Fatal("no altitude request waiting")
	}
	if res := s.RunControlCommands(E2ETCW(), callsign, "DVS", 0, 0, "", false); res.Error != nil {
		t.Fatal(res.Error)
	}
	if pt := s.NextPilotTransmission(E2ETCW()); pt != nil {
		t.Errorf("pilot still says %q", pt.Written)
	}
}

// TestTowerContactAtFixEndsWithClearance checks that a tower contact at a fix
// stands while the approach clearance it came with does, and ends with it.
func TestTowerContactAtFixEndsWithClearance(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ac.Nav.Approach.Cleared = true
	if res := s.RunControlCommands(E2ETCW(), callsign, "AROSLY/TO", 0, 0, "", false); res.Error != nil {
		t.Fatal(res.Error)
	}
	ac.dropVoidTowerContact()
	if ac.ConditionalContact == nil {
		t.Fatal("tower contact at ROSLY dropped while cleared")
	}
	s.RunControlCommands(E2ETCW(), callsign, "CAC", 0, 0, "", false)
	ac.dropVoidTowerContact()
	if ac.ConditionalContact != nil {
		t.Errorf("tower contact at %s outlived the approach clearance", ac.ConditionalContact.Fix)
	}
}

// TestSayApproachRequest checks that a pilot asks for an approach to a runway
// in use, the same one each time, mostly an ILS or a visual, and a visual only
// when the weather allows one.
func TestSayApproachRequest(t *testing.T) {
	s, _ := newCommandTestSim(t)
	ap := s.State.Airports["KJFK"]
	maps.Copy(ap.Approaches, map[string]*av.Approach{
		"R22L": {Type: av.RNAVApproach, Runway: "22L", FullName: "RNAV Runway 22L"},
		"V22L": {Type: av.VORApproach, Runway: "22L", FullName: "VOR Runway 22L"},
		"I4R":  {Type: av.ILSApproach, Runway: "4R", FullName: "ILS Runway 4R"},
	})
	s.State.ArrivalRunways = []ArrivalRunway{{Airport: "KJFK", Runway: "22L"}}

	requests := func() map[string]int {
		counts := make(map[string]int)
		for i := range 300 {
			ac := MakeTestAircraft(av.ADSBCallsign(fmt.Sprintf("AAL%d", i)), "22L")
			if r := s.requestedApproach(ac); r != s.requestedApproach(ac) {
				t.Fatalf("%s asked for %q, then for something else", ac.ADSBCallsign, r)
			} else {
				counts[r]++
			}
		}
		return counts
	}

	counts := requests()
	if counts["ILS Runway 4R"] > 0 || counts[""] > 0 {
		t.Errorf("requests %v include an approach to a runway not in use", counts)
	}
	preferred := counts["ILS Runway 22L"] + counts["Visual Approach Runway 22L"]
	if preferred < 2*counts["RNAV Runway 22L"] || counts["RNAV Runway 22L"] < counts["VOR Runway 22L"] {
		t.Errorf("requests %v, want mostly the ILS or the visual, then the RNAV", counts)
	}

	s.State.METAR["KJFK"] = wx.METAR{ICAO: "KJFK", Raw: "KJFK 1SM OVC004"}
	if counts := requests(); counts["Visual Approach Runway 22L"] > 0 {
		t.Errorf("requests %v include a visual in IMC", counts)
	}
}

// TestImmediateInstructions checks that a pilot told to act immediately, as
// in a traffic alert, starts the turn sooner than one given the same
// instruction plainly.
func TestImmediateInstructions(t *testing.T) {
	delay := func(commands string) time.Duration {
		s, callsign := newCommandTestSim(t)
		ac := s.Aircraft[callsign]
		ac.Nav.Delays = nav.RealisticPilotDelays
		if r := s.RunControlCommands(E2ETCW(), callsign, commands, 0, 0, "", false); r.Error != nil {
			t.Fatalf("%s: %v", commands, r.Error)
		}
		if ac.Nav.DeferredNavHeading == nil {
			t.Fatalf("%s: no pending heading", commands)
		}
		return ac.Nav.DeferredNavHeading.Time.Sub(s.State.SimTime.NavTime())
	}
	r := nav.RealisticPilotDelays.HeadingFromLNAV
	if plain := delay("L180"); plain < r.Min || plain > r.Max {
		t.Errorf("turn started after %s, want %s to %s", plain, r.Min, r.Max)
	}
	if immediate := delay("IMMEDIATE L180"); immediate < r.Min-immediateDelayReduction || immediate > r.Max-immediateDelayReduction {
		t.Errorf("immediate turn started after %s, want %s to %s", immediate,
			r.Min-immediateDelayReduction, r.Max-immediateDelayReduction)
	}
}

// TestSTARRunwayTransition checks which runway transition of a STAR a
// descend via clearance names by the direction of landing: one for an
// arrival runway in use, and otherwise the first in runway order.
func TestSTARRunwayTransition(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	wps := av.WaypointArray{{Fix: "ROSLY"}}
	ac.STARRunwayWaypoints = map[string]av.WaypointArray{"22L": wps, "22R": wps, "4R": wps}

	pick := func(runway, landing string) string {
		tr, unable := s.starRunwayTransition(ac, runway, landing)
		if unable != nil {
			return "unable"
		}
		return tr.Runway
	}
	if got := pick("", "south"); got != "22L" {
		t.Errorf("landing south: got %s, want 22L", got)
	}
	s.State.ArrivalRunways = []ArrivalRunway{{Airport: "KJFK", Runway: "22R"}}
	if got := pick("", "south"); got != "22R" {
		t.Errorf("landing south with 22R in use: got %s, want 22R", got)
	}
	if got := pick("", "north"); got != "4R" {
		t.Errorf("landing north: got %s, want 4R", got)
	}
	if got := pick("", "west"); got != "unable" {
		t.Errorf("landing west: got %s, want unable", got)
	}
	if got := pick("31L", ""); got != "unable" {
		t.Errorf("runway 31L: got %s, want unable", got)
	}

	ac.STARRunwayWaypoints = nil
	if got := pick("", "west"); got != "" {
		t.Errorf("a STAR without runway transitions: got %q, want no runway", got)
	}
}

// TestContactAtFix checks that a frequency change given for a fix happens
// when the aircraft passes the fix, and that "FAF" names the final approach
// fix of the approach.
func TestContactAtFix(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ils := *ac.Nav.Approach.Assigned
	ils.Waypoints = []av.WaypointArray{slices.Clone(ils.Waypoints[0])}
	ils.Waypoints[0][0].SetFAF(true)
	ac.Nav.Approach.Assigned, ac.Nav.Approach.Cleared = &ils, true

	intent, err := s.runOneControlCommand(E2ETCW(), callsign, "AFAF/TO/118100", 0)
	if err != nil {
		t.Fatal(err)
	}
	if ti, ok := intent.(speech.ContactTowerIntent); !ok || ti.AtFix != "ROSLY" {
		t.Fatalf("got %T %+v, want contact tower at ROSLY", intent, intent)
	}
	frequency := ac.ControllerFrequency

	s.contactAtPassedFix(ac, "CAMRN")
	if ac.GotContactTower || ac.ControllerFrequency != frequency {
		t.Fatal("changed frequency at CAMRN")
	}
	s.contactAtPassedFix(ac, "ROSLY")
	if !ac.GotContactTower || ac.ControllerFrequency != "_TOWER" || ac.ConditionalContact != nil {
		t.Errorf("at ROSLY: contacted tower %v, frequency %s, pending %+v", ac.GotContactTower, ac.ControllerFrequency, ac.ConditionalContact)
	}
}

// TestContactAtPassedFix checks that a frequency change can't be given for
// a fix the aircraft has already passed, including the final approach fix.
func TestContactAtPassedFix(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	ils := *ac.Nav.Approach.Assigned
	ils.Waypoints = []av.WaypointArray{slices.Clone(ils.Waypoints[0])}
	ils.Waypoints[0][0].SetFAF(true)
	ac.Nav.Approach.Assigned, ac.Nav.Approach.Cleared = &ils, true
	ac.Nav.Waypoints = ac.Nav.Waypoints[slices.IndexFunc(ac.Nav.Waypoints, func(wp av.Waypoint) bool { return wp.Fix == "ROSLY" })+1:]
	ac.Nav.Approach.PassedApproachFix, ac.Nav.Approach.PassedFAF = true, true

	for _, command := range []string{"AFAF/TO", "AROSLY/TO", "ACAMRN/FC"} {
		intent, err := s.runOneControlCommand(E2ETCW(), callsign, command, 0)
		if _, ok := intent.(speech.UnableIntent); err != nil || !ok {
			t.Errorf("%s: got %T %+v, %v, want unable", command, intent, intent, err)
		}
	}
	if ac.ConditionalContact != nil {
		t.Errorf("pending frequency change %+v at a passed fix", ac.ConditionalContact)
	}
	if _, err := s.runOneControlCommand(E2ETCW(), callsign, "AWAVEY/TO", 0); err != nil || ac.ConditionalContact == nil {
		t.Errorf("WAVEY, still ahead: err %v, pending %+v", err, ac.ConditionalContact)
	}
}

// TestAtAltitudeReadback checks the readback of a heading to start on
// leaving an altitude that the descent given with it passes.
func TestAtAltitudeReadback(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	res := s.RunControlCommands(E2ETCW(), callsign, "D40 LV50/R010", 0, 0, "", false)
	text := res.ReadbackSpokenText
	if !strings.Contains(text, "zero one zero") ||
		!(strings.Contains(text, "leaving") || strings.Contains(text, "passing")) {
		t.Errorf("readback %q does not give the heading on leaving 5,000", text)
	}
	if a := s.Aircraft[callsign].Nav.LateralAtAltitude; a == nil || a.Trigger.Altitude != 5000 || !a.Trigger.Leaving || a.Trigger.Climbing {
		t.Errorf("aircraft's instruction for 5,000 is %+v", a)
	}
}

// TestAtAltitudeSpeedAndContact checks speed instructions and frequency
// changes given for an altitude that the descent given with them passes.
func TestAtAltitudeSpeedAndContact(t *testing.T) {
	s, callsign := newCommandTestSim(t)
	ac := s.Aircraft[callsign]
	res := s.RunControlCommands(E2ETCW(), callsign, "D30 LV50/S210 RC40/FC", 0, 0, "", false)
	if a := ac.Nav.Speed.AtAltitude; a == nil || a.Trigger.Altitude != 5000 || a.Speed.Restriction == nil {
		t.Errorf("speed for 5,000 is %+v; readback %q", a, res.ReadbackSpokenText)
	}
	c := ac.ConditionalContact
	if c == nil || c.Altitude == nil || c.Altitude.Altitude != 4000 || c.Altitude.Leaving || c.Command != "FC" {
		t.Fatalf("contact on reaching 4,000 is %+v; readback %q", c, res.ReadbackSpokenText)
	}

	// The contact is made on reaching 4,000.
	ac.Nav.FlightState.Altitude = 4500
	s.contactAtAltitude(ac)
	if ac.ConditionalContact == nil {
		t.Fatalf("contact on reaching 4,000 made at 4,500")
	}
	ac.Nav.FlightState.Altitude = 4000
	s.contactAtAltitude(ac)
	changes := slices.ContainsFunc(s.FutureFrequencyChanges, func(fc FutureFrequencyChange) bool {
		return fc.ADSBCallsign == callsign
	})
	if ac.ConditionalContact != nil || !changes {
		t.Errorf("contact on reaching 4,000 not made at 4,000")
	}

	// It is dropped once the aircraft is told to stop above 4,000.
	s, callsign = newCommandTestSim(t)
	ac = s.Aircraft[callsign]
	s.RunControlCommands(E2ETCW(), callsign, "D30 RC40/FC", 0, 0, "", false)
	s.RunControlCommands(E2ETCW(), callsign, "A45", 0, 0, "", false)
	s.contactAtAltitude(ac)
	if ac.ConditionalContact != nil {
		t.Errorf("contact on reaching 4,000 outlived the altitude 4,500")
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
		flight av.TypeOfFlight
		runway av.RunwayID
		nm     float32 // distance from the departure end
		flown  bool
	}{
		{"departure", av.FlightTypeDeparture, "31L", 1, true},
		{"runway variant", av.FlightTypeDeparture, "31L.All", 2.5, true},
		{"too far", av.FlightTypeDeparture, "31L", 3.5, false},
		{"arrival", av.FlightTypeArrival, "31L", 1, false},
		{"unknown runway", av.FlightTypeDeparture, "", 1, false},
	} {
		s, callsign := newCommandTestSim(t)
		ac := s.Aircraft[callsign]
		ac.TypeOfFlight = tc.flight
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

// TestGoAround checks that an aircraft cleared for an approach goes around on
// the controller's instruction, stays on the controller's frequency, and takes
// the instructions that follow, and that others refuse.
func TestGoAround(t *testing.T) {
	newSim := func(t *testing.T) (*Sim, *Aircraft) {
		s, callsign := newCommandTestSim(t)
		rwy, ok := av.LookupRunway(db.Lookups{}, "KJFK", "22L")
		opp, oppOk := av.LookupOppositeRunway(db.Lookups{}, "KJFK", "22L")
		if !ok || !oppOk {
			t.Fatal("KJFK 22L not found")
		}
		ac := s.Aircraft[callsign]
		ac.ArrivalAirport = "KJFK"
		ac.Nav.FlightState.ArrivalAirport.Fix = "KJFK"
		ac.Nav.FlightState.Altitude = 1500
		ac.Nav.Approach.Assigned.Threshold = rwy.Threshold
		ac.Nav.Approach.Assigned.OppositeThreshold = opp.Threshold
		return s, ac
	}
	run := func(t *testing.T, s *Sim, ac *Aircraft, commands string) string {
		res := s.RunControlCommands(E2ETCW(), ac.ADSBCallsign, commands, 0, 0, "", true)
		if res.Error != nil {
			t.Fatal(res.Error)
		}
		return res.ReadbackSpokenText
	}

	t.Run("not cleared", func(t *testing.T) {
		s, ac := newSim(t)
		if rb := run(t, s, ac, "GOA"); ac.WentAround || !strings.Contains(rb, "unable") {
			t.Errorf("went around without a clearance: %q", rb)
		}
	})

	t.Run("cleared", func(t *testing.T) {
		s, ac := newSim(t)
		hdg := math.MagneticHeading(250)
		ac.Nav.Heading = nav.Heading{Assigned: &hdg}
		ac.Nav.Approach.Cleared = true
		freq := ac.ControllerFrequency
		if rb := run(t, s, ac, "GOA"); !strings.Contains(rb, "going around") {
			t.Errorf("readback %q", rb)
		}
		if !ac.WentAround || ac.Nav.Approach.EffectivelyCleared() || ac.Nav.Heading.Assigned != nil {
			t.Errorf("the aircraft is still on the approach or its heading: %+v", ac.Nav.Instructions)
		}
		if alt, _, _ := ac.Nav.TargetAltitude(); alt != 2000 {
			t.Errorf("altitude %.0f, want 2000", alt)
		}
		h, ok := ac.Nav.Waypoints[0].HeadingAction()
		if !ok || h.Heading == 0 {
			t.Error("no heading at the end of the runway")
		}
		for _, g := range ac.Nav.Waypoints[0].ActionGroups() {
			if g.Actions.GoAroundContactController != "" {
				t.Error("the pilot will leave the controller's frequency")
			}
		}
		if ac.ControllerFrequency != freq {
			t.Errorf("on frequency %q, want %q", ac.ControllerFrequency, freq)
		}
	})

	t.Run("above the go-around altitude", func(t *testing.T) {
		s, ac := newSim(t)
		ac.Nav.FlightState.Altitude = 4020
		ac.Nav.Approach.Cleared = true
		run(t, s, ac, "GOA")
		if alt, _, _ := ac.Nav.TargetAltitude(); alt != 4000 {
			t.Errorf("altitude %.0f, want 4000", alt)
		}
	})

	t.Run("with instructions", func(t *testing.T) {
		for _, commands := range []string{"GOA HRWY A30", "GOA A30 HRWY"} {
			s, ac := newSim(t)
			ac.Nav.Approach.Cleared = true
			rb := run(t, s, ac, commands)
			if strings.Contains(rb, "unable") || !strings.Contains(rb, "runway heading") {
				t.Errorf("%s: readback %q", commands, rb)
			}
			if hdg, ok := ac.Nav.AssignedHeading(); !ok || math.HeadingDifference(hdg, 224) > 15 {
				t.Errorf("%s: assigned heading %v %v", commands, hdg, ok)
			}
		}
	})

	t.Run("pending tower switch", func(t *testing.T) {
		s, ac := newSim(t)
		ac.Nav.Approach.Cleared = true
		s.FutureFrequencyChanges = []FutureFrequencyChange{{ADSBCallsign: ac.ADSBCallsign}}
		run(t, s, ac, "GOA")
		if len(s.FutureFrequencyChanges) > 0 {
			t.Error("the pilot will still switch to tower")
		}
	})

	t.Run("undone", func(t *testing.T) {
		s, ac := newSim(t)
		ac.Nav.Approach.Cleared = true
		run(t, s, ac, "GOA")
		run(t, s, ac, "ROLLBACK")
		if ac.WentAround || !ac.Nav.Approach.Cleared {
			t.Error("the go-around was not undone")
		}
	})
}
