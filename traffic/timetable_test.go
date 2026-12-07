// traffic/timetable_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package traffic

import (
	"os"
	"strings"
	"testing"

	"github.com/mmp/vice/aviation/db"
)

func TestLoadTimetableCSV(t *testing.T) {
	input := `destination,time,callsign,cargo,aircraft_type,origin,ignored
KATL,14:05,dal1045,false,A321,KMSP,value
KMSP,14:17,FDX1412,yes,B763,KMEM,value
`

	flights, err := LoadTimetableCSV(strings.NewReader(input))
	if err != nil {
		t.Fatalf("LoadTimetableCSV: %v", err)
	}
	if len(flights) != 2 {
		t.Fatalf("got %d flights, want 2", len(flights))
	}

	departure := flights[0]
	if departure.Callsign != "DAL1045" || departure.Origin != "KMSP" || departure.Destination != "KATL" ||
		departure.AircraftType != "A321" || departure.PublishedMinute != 14*60+5 || departure.Cargo {
		t.Errorf("unexpected departure: %#v", departure)
	}
	if got := departure.OperationAt("kmsp"); got != TimetableOperationDeparture {
		t.Errorf("departure OperationAt = %v, want %v", got, TimetableOperationDeparture)
	}

	arrival := flights[1]
	if !arrival.Cargo {
		t.Errorf("cargo = false, want true")
	}
	if got := arrival.OperationAt("KMSP"); got != TimetableOperationArrival {
		t.Errorf("arrival OperationAt = %v, want %v", got, TimetableOperationArrival)
	}
}

func TestLoadTimetableCSVValidation(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "empty",
			input: "",
			want:  "empty",
		},
		{
			name:  "missing column",
			input: "callsign,origin,destination,time\nDAL1,KMSP,KATL,14:05\n",
			want:  `missing required "aircraft_type"`,
		},
		{
			name:  "bad time",
			input: "callsign,origin,destination,aircraft_type,time\nDAL1,KMSP,KATL,A321,25:05\n",
			want:  "invalid hour",
		},
		{
			name:  "bad cargo",
			input: "callsign,origin,destination,aircraft_type,time,cargo\nDAL1,KMSP,KATL,A321,14:05,maybe\n",
			want:  "must be true or false",
		},
		{
			name:  "no flights",
			input: "callsign,origin,destination,aircraft_type,time\n",
			want:  "contains no flights",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := LoadTimetableCSV(strings.NewReader(test.input))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want containing %q", err, test.want)
			}
		})
	}
}

func TestTimetableFlightOperationAt(t *testing.T) {
	tests := []struct {
		name   string
		flight TimetableFlight
		want   TimetableOperation
	}{
		{"departure", TimetableFlight{Origin: "KMSP", Destination: "KATL"}, TimetableOperationDeparture},
		{"arrival", TimetableFlight{Origin: "KATL", Destination: "KMSP"}, TimetableOperationArrival},
		{"unrelated", TimetableFlight{Origin: "KATL", Destination: "KDTW"}, TimetableOperationUnknown},
		{"same airport", TimetableFlight{Origin: "KMSP", Destination: "KMSP"}, TimetableOperationUnknown},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.flight.OperationAt("KMSP"); got != test.want {
				t.Errorf("OperationAt = %v, want %v", got, test.want)
			}
		})
	}
}

func TestValidateTimetable(t *testing.T) {
	timetable := Timetable{
		Airport: "KMSP",
		Flights: []TimetableFlight{
			{
				Callsign:        "DAL100",
				Origin:          "KMSP",
				Destination:     "KORD",
				AircraftType:    "A320",
				PublishedMinute: 600,
			},
		},
	}

	if err := validateTimetable(timetable); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
}

func TestValidateTimetableRejectsDuplicateRows(t *testing.T) {
	flight := TimetableFlight{
		Callsign:        "DAL100",
		Origin:          "KMSP",
		Destination:     "KORD",
		AircraftType:    "A320",
		PublishedMinute: 600,
	}

	timetable := Timetable{
		Airport: "KMSP",
		Flights: []TimetableFlight{
			flight,
			flight,
		},
	}

	if err := validateTimetable(timetable); err == nil {
		t.Fatal("expected duplicate row validation error")
	}
}
func TestValidateTimetableAllowsCallsignReuse(t *testing.T) {
	timetable := Timetable{
		Airport: "KMSP",
		Flights: []TimetableFlight{
			{
				Callsign:        "DAL100",
				Origin:          "KMSP",
				Destination:     "KORD",
				AircraftType:    "A320",
				PublishedMinute: 600,
			},
			{
				Callsign:        "DAL100",
				Origin:          "KORD",
				Destination:     "KMSP",
				AircraftType:    "A320",
				PublishedMinute: 780,
			},
		},
	}

	if err := validateTimetable(timetable); err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
}
func TestValidateTimetableRejectsOverlappingCallsignReuse(t *testing.T) {
	timetable := Timetable{
		Airport: "KMSP",
		Flights: []TimetableFlight{
			{
				Callsign:        "DAL100",
				Origin:          "KMSP",
				Destination:     "KORD",
				AircraftType:    "A320",
				PublishedMinute: 9 * 60,
			},
			{
				Callsign:        "DAL100",
				Origin:          "KORD",
				Destination:     "KMSP",
				AircraftType:    "A320",
				PublishedMinute: 9*60 + 20,
			},
		},
	}

	if err := validateTimetable(timetable); err == nil {
		t.Fatal("expected overlapping callsign validation error")
	}
}
func TestValidateTimetableRejectsCrossMidnightCallsignOverlap(t *testing.T) {
	timetable := Timetable{
		Airport: "KMSP",
		Flights: []TimetableFlight{
			{
				Callsign:        "DAL200",
				Origin:          "KMSP",
				Destination:     "KORD",
				AircraftType:    "A320",
				PublishedMinute: 23*60 + 55,
			},
			{
				Callsign:        "DAL200",
				Origin:          "KORD",
				Destination:     "KMSP",
				AircraftType:    "A320",
				PublishedMinute: 10,
			},
		},
	}

	if err := validateTimetable(timetable); err == nil {
		t.Fatal("expected cross-midnight callsign validation error")
	}
}
func TestValidateTimetableRejectsUnknownOriginAirport(t *testing.T) {
	timetable := Timetable{
		Airport: "KMSP",
		Flights: []TimetableFlight{
			{
				Callsign:        "DAL300",
				Origin:          "KZZZ",
				Destination:     "KMSP",
				AircraftType:    "A320",
				PublishedMinute: 12 * 60,
			},
		},
	}

	if err := validateTimetable(timetable); err == nil {
		t.Fatal("expected unknown origin airport validation error")
	}
}

func TestValidateTimetableRejectsUnknownDestinationAirport(t *testing.T) {
	timetable := Timetable{
		Airport: "KMSP",
		Flights: []TimetableFlight{
			{
				Callsign:        "DAL301",
				Origin:          "KMSP",
				Destination:     "KZZZ",
				AircraftType:    "A320",
				PublishedMinute: 13 * 60,
			},
		},
	}

	if err := validateTimetable(timetable); err == nil {
		t.Fatal("expected unknown destination airport validation error")
	}
}

func TestMain(m *testing.M) {
	db.InitDB()
	os.Exit(m.Run())
}
