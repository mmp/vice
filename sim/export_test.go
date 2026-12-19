// sim/export_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/nav"
	vrand "github.com/mmp/vice/rand"
	"github.com/mmp/vice/wx"
)

func TestMain(m *testing.M) {
	db.InitDB()
	os.Exit(m.Run())
}

// testLogger returns a logger that discards everything, for tests that have no use
// for the output.
func testLogger() *log.Logger {
	return &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// testSimTime is when a test sim's clock starts. It is fixed rather than the
// current time because the sim's weather, tower hours, and VFR traffic depend
// on the time of day and the date.
var testSimTime = NewSimTime(time.Date(2026, time.July, 14, 14, 0, 0, 0, time.UTC))

// NewTestSim creates a minimal Sim suitable for command dispatch tests. Tests should
// build their sims with it rather than with a Sim literal, so that the maps and
// channels a Sim needs are always allocated.
// Exported only to _test packages via Go's export_test.go convention.
func NewTestSim(lg *log.Logger) *Sim {
	tcw := TCW("TEST")
	freq := ControlPosition("125.0")
	textRand := vrand.Make()

	return &Sim{
		lg:            lg,
		Rand:          vrand.Make(),
		textRand:      textRand,
		VoiceAssigner: NewVoiceAssigner(textRand),
		wxModel:       wx.MakeCalmModel(),
		eventStream:   NewEventStream(lg),
		State: &CommonState{
			DynamicState: DynamicState{
				METAR:                map[av.ICAOAirportCode]wx.METAR{},
				SimTime:              testSimTime,
				CurrentConsolidation: map[TCW]*TCPConsolidation{tcw: {PrimaryTCP: TCP(freq)}},
			},
			Airports:   map[av.ICAOAirportCode]*av.Airport{},
			VFRRunways: map[av.ICAOAirportCode]av.Runway{},
		},
		Aircraft:            map[av.ADSBCallsign]*Aircraft{},
		DepartureState:      make(map[av.ICAOAirportCode]map[av.RunwayID]*RunwayLaunchState),
		LastExitLaunch:      make(map[av.ICAOAirportCode]map[av.ExitID]Time),
		PatternState:        make(map[av.ICAOAirportCode]*PatternState),
		lastSTTCommands:     make(map[TCW]*lastSTTCommand),
		Handoffs:            make(map[ACID]Handoff),
		PendingContacts:     make(map[TCP][]PendingContact),
		PrivilegedTCWs:      map[TCW]bool{tcw: true},
		FutureFieldChecks:   make(map[av.ADSBCallsign]*FutureFieldCheck),
		FutureTrafficChecks: make(map[av.ADSBCallsign]*FutureTrafficCheck),
		ATISChangedTime:     make(map[av.ICAOAirportCode]Time),
		vfrAirspace:         db.MakeAirspaceGrid(nil),
		vfrArrivalAreas:     make(map[av.ICAOAirportCode]vfrArrivalArea),
	}
}

// makeTestDeparture turns ac into a departure that took off from runway and
// isn't expecting an approach.
func makeTestDeparture(ac *Aircraft, runway av.RunwayID) {
	ac.Nav.FlightState.Progress = nav.PhaseDeparture
	ac.DepartureRunway = runway
	ac.Nav.Approach = nav.Approach{}
}

// MakeTestAircraft creates a minimal arrival aircraft suitable for e2e tests.
func MakeTestAircraft(callsign av.ADSBCallsign, runway string) *Aircraft {
	return &Aircraft{
		ADSBCallsign:        callsign,
		ControllerFrequency: ControlPosition("125.0"),
		ArrivalAirport:      "KJFK",
		Nav: nav.Nav{
			Instructions: nav.Instructions{
				Approach: nav.Approach{
					AssignedId: "I" + runway,
					Assigned: &av.Approach{
						Type:   av.ILSApproach,
						Runway: av.RunwayID(runway),
					},
				},
			},
			Rand: vrand.Make(),
			FlightState: nav.FlightState{
				Progress:                nav.PhaseArrival,
				Position:                [2]float32{0, 5.0 / 60}, // 5nm north
				Heading:                 180,
				Altitude:                3000,
				NmPerLongitude:          52,
				MagneticVariation:       0,
				ArrivalAirport:          av.Waypoint{Fix: "KJFK"},
				ArrivalAirportLocation:  [2]float32{0, 0},
				ArrivalAirportElevation: 13,
			},
		},
	}
}

// E2ETCW returns the TCW used by NewTestSim.
func E2ETCW() TCW { return TCW("TEST") }

// LastAddressedCallsign returns what clients are told about the aircraft the controller
// at tcw last transmitted to, so that e2e tests can build the STT aircraft context the
// way stt.BuildAircraftContext does. (stt imports sim, so those tests cannot be in
// package sim and reach it directly.)
func LastAddressedCallsign(s *Sim, tcw TCW) av.ADSBCallsign {
	return s.lastAddressedCallsign(tcw)
}

// SetStationMETAR makes m the report in force at the station, for the e2e
// tests, which are in package sim_test.
func SetStationMETAR(s *Sim, icao av.ICAOAirportCode, m wx.METAR) {
	setStationMETAR(s, icao, m)
}
