// speech/stt/provider_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/sim"
)

// TestMain initializes the aviation database for all tests.
func TestMain(m *testing.M) {
	db.InitDB()
	logToStdout = false
	os.Exit(m.Run())
}

// Test cases from sttSystemPrompt.md

func TestBasicAltitudeCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "descend and maintain",
			transcript: "American 5936 descend and maintain 8000",
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936", Altitude: 12000, State: "arrival"},
			},
			expected: "AAL5936 D80",
		},
		{
			name:       "climb and maintain flight level",
			transcript: "United 452 climb and maintain flight level three five zero",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", Altitude: 28000, State: "overflight"},
			},
			expected: "UAL452 C350",
		},
		{
			name:       "climb and maintain FL abbreviation",
			transcript: "United 452 climb and maintain FL three five zero",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", Altitude: 28000, State: "overflight"},
			},
			expected: "UAL452 C350",
		},
		{
			name:       "fly level as flight level",
			transcript: "United 452 climb and maintain fly level two three zero",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", Altitude: 18000, State: "overflight"},
			},
			expected: "UAL452 C230",
		},
		{
			name:       "garbled niner in a flight level",
			transcript: "United 452 climb and maintain flight level one minor zero",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", Altitude: 10000, State: "departure"},
			},
			expected: "UAL452 C190",
		},
		{
			// An unreadable flight level must not become a clearance:
			// validateDescend has no floor, so a truncated "FL2" would
			// descend the aircraft to 200 ft without complaint.
			name:       "unreadable flight level asks for a repeat",
			transcript: "United 452 descend and maintain flight level two landing zero",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", Altitude: 35000, State: "overflight"},
			},
			expected: "UAL452 SAYAGAIN/ALTITUDE",
		},
		{
			name:       "flight level spoken as hundreds",
			transcript: "United 452 climb and maintain flight level two hundred",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", Altitude: 10000, State: "departure"},
			},
			expected: "UAL452 C200",
		},
		{
			name:       "radar contact climb",
			transcript: "Delta 88 radar contact climb and maintain niner thousand",
			aircraft: map[string]Aircraft{
				"Delta 88": {Callsign: "DAL88", Altitude: 3000, State: "departure"},
			},
			expected: "DAL88 C90",
		},
		{
			// "radar contact" mistranscribed as "rate of contact" ("rate" → "right" via
			// phonetic match, then "right of contact" → "radar contact" via multi-token
			// replacement). Without the replacement, "contact come" matches the garbled-
			// tower fallback and emits a spurious TO.
			name:       "rate of contact mistranscription",
			transcript: "Southwest 6147 Detroit departure your rate of contact come and maintain one seven thousand",
			aircraft: map[string]Aircraft{
				"Southwest 6147": {Callsign: "SWA6147", Altitude: 3000, State: "departure"},
			},
			expected: "SWA6147 A170",
		},
		{
			name:       "maintain altitude at same level",
			transcript: "Southwest 221 maintain one zero ten thousand",
			aircraft: map[string]Aircraft{
				"Southwest 221": {Callsign: "SWA221", Altitude: 10000, State: "overflight"},
			},
			expected: "SWA221 A100",
		},
		{
			name:       "expedite climb",
			transcript: "JetBlue 615 expedite climb",
			aircraft: map[string]Aircraft{
				"JetBlue 615": {Callsign: "JBU615", Altitude: 5000, State: "departure"},
			},
			expected: "JBU615 EC",
		},
		{
			name:       "descend via star",
			transcript: "Frontier 900 descend via the star",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival"},
			},
			expected: "FFT900 DVS",
		},
		{
			name:       "CVS except numeric altitude",
			transcript: "Delta 123 climb via the SID except maintain 10000",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A100",
		},
		{
			name:       "CVS except numeric altitude and speed",
			transcript: "Delta 123 climb via the SID except maintain 10000 and 250 knots",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A100 S250",
		},
		{
			name:       "CVS except speed and numeric altitude",
			transcript: "Delta 123 climb via the SID except maintain 250 knots and 10000",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A100 S250",
		},
		{
			name:       "CVS except numeric altitude and mach",
			transcript: "Delta 123 climb via the SID except maintain 10000 and mach point seven eight",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A100 M78",
		},
		{
			name:       "CVS except mach and numeric altitude",
			transcript: "Delta 123 climb via the SID except maintain mach point seven eight and 10000",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A100 M78",
		},
		{
			name:       "DVS except numeric altitude",
			transcript: "Frontier 900 descend via the STAR except maintain 12000",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", SID: "SKORR5"},
			},
			expected: "FFT900 DVS/A120",
		},
		{
			name:       "DVS except numeric altitude and speed",
			transcript: "Frontier 900 descend via the STAR except maintain 12000 and 250 knots",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", SID: "SKORR5"},
			},
			expected: "FFT900 DVS/A120 S250",
		},
		{
			name:       "DVS except speed and numeric altitude",
			transcript: "Frontier 900 descend via the STAR except maintain 250 knots and 12000",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", SID: "SKORR5"},
			},
			expected: "FFT900 DVS/A120 S250",
		},
		{
			name:       "DVS except numeric altitude and mach",
			transcript: "Frontier 900 descend via the STAR except maintain 12000 and mach point seven eight",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", SID: "SKORR5"},
			},
			expected: "FFT900 DVS/A120 M78",
		},
		{
			name:       "DVS except mach and numeric altitude",
			transcript: "Frontier 900 descend via the STAR except maintain mach point seven eight and 12000",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", SID: "SKORR5"},
			},
			expected: "FFT900 DVS/A120 M78",
		},
		{
			name:       "climb via sid except maintain altitude",
			transcript: "Delta 123 climb via the SID except maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A100",
		},
		{
			name:       "climb via named sid departure except maintain flight level",
			transcript: "Delta 123 climb via the Skorr five departure except maintain flight level two three zero",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A230",
		},
		{
			name:       "climb via sid except maintain speed",
			transcript: "Delta 123 climb via SID except maintain two five zero knots",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS S250",
		},
		{
			name:       "climb via sid except maintain mach",
			transcript: "Delta 123 climb via the SID except maintain mach point seven eight",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 20000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS M78",
		},
		{
			name:       "descend via star except maintain altitude and speed",
			transcript: "Frontier 900 descend via the Eagul five arrival except maintain one two thousand and two five zero knots",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", STAR: "EAGUL5"},
			},
			expected: "FFT900 DVS/A120 S250",
		},
		{
			name:       "descend via star except maintain speed and altitude",
			transcript: "Frontier 900 descend via the star except maintain two five zero knots and one two thousand",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", STAR: "EAGUL5"},
			},
			expected: "FFT900 DVS/A120 S250",
		},
		{
			name:       "descend via star except maintain speed or greater",
			transcript: "Frontier 900 descend via the star except maintain two eight zero knots or greater",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", STAR: "EAGUL5"},
			},
			expected: "FFT900 DVS S280+",
		},
		{
			name:       "descend via star except maintain altitude and speed or greater",
			transcript: "Frontier 900 descend via the star except maintain one two thousand and two five zero knots or greater",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", STAR: "EAGUL5"},
			},
			expected: "FFT900 DVS/A120 S250+",
		},
		{
			name:       "climb via sid except maintain speed or less and altitude",
			transcript: "Delta 123 climb via the SID except maintain two five zero knots or less and one zero thousand",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A100 S250-",
		},
		{
			name:       "climb via sid except maintain altitude and do not exceed speed",
			transcript: "Delta 123 climb via SID except maintain one zero thousand and do not exceed two five zero knots",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 3000, State: "departure", SID: "SKORR5"},
			},
			expected: "DAL123 CVS/A100 S250-",
		},
		{
			name:       "descend via star except maintain flight level and mach",
			transcript: "Frontier 900 descend via the star except maintain flight level two four zero and mach point seven eight",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 33000, State: "arrival", STAR: "EAGUL5"},
			},
			expected: "FFT900 DVS/A240 M78",
		},
		{
			name:       "descend via arrival except do not exceed speed",
			transcript: "Frontier 900 descend via the arrival except do not exceed two five zero knots",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", STAR: "EAGUL5"},
			},
			expected: "FFT900 DVS S250-",
		},
		{
			name:       "alphanumeric callsign with heavy suffix and single digit altitude",
			transcript: "Lufthansa 4WJ heavy descend and maintain niner",
			aircraft: map[string]Aircraft{
				"Lufthansa 4WJ heavy": {Callsign: "DLH4WJ", Altitude: 12000, State: "arrival"},
			},
			expected: "DLH4WJ D90",
		},
		{
			name:       "hyphenated altitude from STT",
			transcript: "Republic 4583 climb and maintain 1-1-thousand",
			aircraft: map[string]Aircraft{
				"Republic 4583": {Callsign: "RPA4583", Altitude: 3000, State: "departure"},
			},
			expected: "RPA4583 C110",
		},
		{
			name:       "niner thousand as 9 or 1000",
			transcript: "American 17 descend and maintain, 9 or 1000",
			aircraft: map[string]Aircraft{
				"American 17": {Callsign: "AAL17", Altitude: 12000, State: "arrival"},
			},
			expected: "AAL17 D90",
		},
		{
			name:       "cross fix at flight level",
			transcript: "United 452 cross IZEKO at flight level one nine zero",
			aircraft: map[string]Aircraft{
				"United 452": {
					Callsign: "UAL452", Altitude: 28000, State: "overflight",
					Fixes: map[string]string{"Izeko": "IZEKO"},
				},
			},
			expected: "UAL452 CIZEKO/A190",
		},
		{
			name:       "cross fix at flight level one ninety",
			transcript: "United 452 cross IZEKO at flight level one ninety",
			aircraft: map[string]Aircraft{
				"United 452": {
					Callsign: "UAL452", Altitude: 28000, State: "overflight",
					Fixes: map[string]string{"Izeko": "IZEKO"},
				},
			},
			expected: "UAL452 CIZEKO/A190",
		},
		{
			name:       "cross fix at or above altitude",
			transcript: "United 452 cross IZEKO at or above 8000",
			aircraft: map[string]Aircraft{
				"United 452": {
					Callsign: "UAL452", Altitude: 28000, State: "overflight",
					Fixes: map[string]string{"Izeko": "IZEKO"},
				},
			},
			expected: "UAL452 CIZEKO/A80+",
		},
		{
			name:       "cross fix at or below altitude",
			transcript: "United 452 cross IZEKO at or below 8000",
			aircraft: map[string]Aircraft{
				"United 452": {
					Callsign: "UAL452", Altitude: 28000, State: "overflight",
					Fixes: map[string]string{"Izeko": "IZEKO"},
				},
			},
			expected: "UAL452 CIZEKO/A80-",
		},
		{
			name:       "cross fix below altitude (without 'at')",
			transcript: "United 452 cross IZEKO below 8000",
			aircraft: map[string]Aircraft{
				"United 452": {
					Callsign: "UAL452", Altitude: 28000, State: "overflight",
					Fixes: map[string]string{"Izeko": "IZEKO"},
				},
			},
			expected: "UAL452 CIZEKO/A80-",
		},
		{
			name:       "cross fix at or below flight level",
			transcript: "United 452 cross IZEKO at or below flight level one nine zero",
			aircraft: map[string]Aircraft{
				"United 452": {
					Callsign: "UAL452", Altitude: 28000, State: "overflight",
					Fixes: map[string]string{"Izeko": "IZEKO"},
				},
			},
			expected: "UAL452 CIZEKO/A190-",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestCrossFixAltitudeSpeedCombined(t *testing.T) {
	makeAC := func(fixes map[string]string) map[string]Aircraft {
		return map[string]Aircraft{
			"United 452": {
				Callsign: "UAL452", Altitude: 28000, State: "overflight",
				Fixes: fixes,
			},
		}
	}
	izeko := map[string]string{"Izeko": "IZEKO"}
	detgy := map[string]string{"Detgy": "DETGY"}

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		// Plain alt × plain spd, both orders.
		{"plain alt then spd",
			"United 452 cross IZEKO at 8000 at 250 knots",
			makeAC(izeko), "UAL452 CIZEKO/A80/S250"},
		{"plain spd then alt",
			"United 452 cross IZEKO at 250 knots at 8000",
			makeAC(izeko), "UAL452 CIZEKO/A80/S250"},
		{"plain alt and spd",
			"United 452 cross IZEKO at 8000 and 250 knots",
			makeAC(izeko), "UAL452 CIZEKO/A80/S250"},
		{"plain spd and alt",
			"United 452 cross IZEKO at 250 knots and 8000",
			makeAC(izeko), "UAL452 CIZEKO/A80/S250"},
		// Speed modifiers
		{"plain alt + or-greater spd",
			"United 452 cross IZEKO at 8000 at 250 or greater",
			makeAC(izeko), "UAL452 CIZEKO/A80/S250+"},
		{"plain alt + do-not-exceed spd",
			"United 452 cross IZEKO at 8000 do not exceed 250",
			makeAC(izeko), "UAL452 CIZEKO/A80/S250-"},
		// Altitude modifier
		{"or-above alt + plain spd",
			"United 452 cross IZEKO at or above 8000 at 250",
			makeAC(izeko), "UAL452 CIZEKO/A80+/S250"},
		{"or-below alt + plain spd",
			"United 452 cross IZEKO at or below 8000 at 250",
			makeAC(izeko), "UAL452 CIZEKO/A80-/S250"},
		// Dual modifiers
		{"or-above alt + or-greater spd",
			"United 452 cross IZEKO at or above 8000 at 250 or greater",
			makeAC(izeko), "UAL452 CIZEKO/A80+/S250+"},
		{"or-above alt + do-not-exceed spd",
			"United 452 cross IZEKO at or above 8000 do not exceed 250",
			makeAC(izeko), "UAL452 CIZEKO/A80+/S250-"},
		{"or-below alt + or-greater spd",
			"United 452 cross IZEKO at or below 8000 at 250 or greater",
			makeAC(izeko), "UAL452 CIZEKO/A80-/S250+"},
		{"or-below alt + do-not-exceed spd",
			"United 452 cross IZEKO at or below 8000 do not exceed 250",
			makeAC(izeko), "UAL452 CIZEKO/A80-/S250-"},
		// Mach
		{"plain alt + mach",
			"United 452 cross IZEKO at 8000 mach point 80",
			makeAC(izeko), "UAL452 CIZEKO/A80/M80"},
		{"or-above alt + mach",
			"United 452 cross IZEKO at or above 8000 mach point 80",
			makeAC(izeko), "UAL452 CIZEKO/A80+/M80"},
		{"or-below alt + mach",
			"United 452 cross IZEKO at or below 8000 mach point 80",
			makeAC(izeko), "UAL452 CIZEKO/A80-/M80"},
		// Distance-direction
		{"dist/dir plain alt + plain spd",
			"United 452 cross 5 miles west of DETGY at 8000 at 250 knots",
			makeAC(detgy), "UAL452 CDETGY/5W/A80/S250"},
		{"dist/dir plain spd + plain alt",
			"United 452 cross 5 miles west of DETGY at 250 knots and 8000",
			makeAC(detgy), "UAL452 CDETGY/5W/A80/S250"},
		{"dist/dir alt + or-greater spd",
			"United 452 cross 5 miles west of DETGY at 8000 at 250 or greater",
			makeAC(detgy), "UAL452 CDETGY/5W/A80/S250+"},
		{"dist/dir alt + do-not-exceed spd",
			"United 452 cross 5 miles west of DETGY at 8000 do not exceed 250",
			makeAC(detgy), "UAL452 CDETGY/5W/A80/S250-"},
		{"dist/dir alt + mach",
			"United 452 cross 5 miles west of DETGY at 8000 mach point 80",
			makeAC(detgy), "UAL452 CDETGY/5W/A80/M80"},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestBasicHeadingCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "turn left heading",
			transcript: "American 123 turn left heading two seven zero",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival"},
			},
			expected: "AAL123 L270",
		},
		{
			name:       "turn right heading with leading zero",
			transcript: "Delta 456 turn right heading zero niner zero",
			aircraft: map[string]Aircraft{
				"Delta 456": {Callsign: "DAL456", State: "arrival"},
			},
			expected: "DAL456 R090",
		},
		{
			name:       "fly present heading",
			transcript: "United 789 fly present heading",
			aircraft: map[string]Aircraft{
				"United 789": {Callsign: "UAL789", State: "arrival"},
			},
			expected: "UAL789 H",
		},
		{
			name:       "fly runway heading",
			transcript: "United 789 radar contact fly runway heading climb and maintain five thousand",
			aircraft: map[string]Aircraft{
				"United 789": {Callsign: "UAL789", State: "departure"},
			},
			expected: "UAL789 HRWY C50",
		},
		{
			name:       "maintain runway heading",
			transcript: "United 789 maintain runway heading",
			aircraft: map[string]Aircraft{
				"United 789": {Callsign: "UAL789", State: "departure"},
			},
			expected: "UAL789 HRWY",
		},
		{
			name:       "runway and a heading",
			transcript: "United 789 fly runway heading zero four zero",
			aircraft: map[string]Aircraft{
				"United 789": {Callsign: "UAL789", State: "departure"},
			},
			expected: "UAL789 H040",
		},
		{
			name:       "go around with instructions",
			transcript: "United 789 go around fly runway heading maintain three thousand",
			aircraft: map[string]Aircraft{
				"United 789": {Callsign: "UAL789", State: "cleared approach", Altitude: 1500},
			},
			expected: "UAL789 GOA HRWY A30",
		},
		{
			name:       "go around",
			transcript: "United 789 go around",
			aircraft: map[string]Aircraft{
				"United 789": {Callsign: "UAL789", State: "cleared approach", Altitude: 1500},
			},
			expected: "UAL789 GOA",
		},
		{
			name:       "go ahead to an aircraft cleared for an approach",
			transcript: "United 789 go ahead",
			aircraft: map[string]Aircraft{
				"United 789": {Callsign: "UAL789", State: "cleared approach", Altitude: 1500},
			},
			expected: "UAL789 GA",
		},
		{
			name:       "go around acknowledges a pilot who went around",
			transcript: "United 789 roger go around fly runway heading",
			aircraft: map[string]Aircraft{
				"United 789": {Callsign: "UAL789", State: "arrival", Altitude: 1500},
			},
			expected: "UAL789 HRWY",
		},
		{
			name:       "turn degrees left",
			transcript: "Southwest 333 turn twenty degrees left",
			aircraft: map[string]Aircraft{
				"Southwest 333": {Callsign: "SWA333", State: "arrival"},
			},
			expected: "SWA333 T20L",
		},
		{
			name:       "heading only",
			transcript: "JetBlue 100 heading one eight zero",
			aircraft: map[string]Aircraft{
				"JetBlue 100": {Callsign: "JBU100", State: "arrival"},
			},
			expected: "JBU100 H180",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestBasicSpeedCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "reduce speed",
			transcript: "Alaska 500 reduce speed to two five zero",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S250",
		},
		{
			name:       "slowest practical",
			transcript: "Spirit 101 maintain slowest practical speed",
			aircraft: map[string]Aircraft{
				"Spirit 101": {Callsign: "NKS101", State: "on approach"},
			},
			expected: "NKS101 SMIN",
		},
		{
			name:       "maintain maximum forward speed",
			transcript: "Mountain 3588 Boston approach maintain maximum forward speed",
			aircraft: map[string]Aircraft{
				"Mountain 3588": {Callsign: "MTN3588", State: "arrival"},
			},
			expected: "MTN3588 SMAX",
		},
		{
			name:       "maintain best forward speed",
			transcript: "Mountain 3588 Boston approach maintain best forward speed",
			aircraft: map[string]Aircraft{
				"Mountain 3588": {Callsign: "MTN3588", State: "arrival"},
			},
			expected: "MTN3588 SMAX",
		},
		{
			name:       "maximum forward speed no maintain",
			transcript: "Mountain 3588 Boston approach maximum forward speed",
			aircraft: map[string]Aircraft{
				"Mountain 3588": {Callsign: "MTN3588", State: "arrival"},
			},
			expected: "MTN3588 SMAX",
		},
		{
			name:       "increase speed",
			transcript: "Delta 200 increase speed to two eight zero",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "departure"},
			},
			expected: "DAL200 S280",
		},
		{
			name:       "say airspeed",
			transcript: "American 300 say airspeed",
			aircraft: map[string]Aircraft{
				"American 300": {Callsign: "AAL300", State: "arrival"},
			},
			expected: "AAL300 SS",
		},
		{
			name:       "resume normal speed",
			transcript: "Delta 200 resume normal speed",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival"},
			},
			expected: "DAL200 S",
		},
		{
			name:       "say indicated speed",
			transcript: "United 452 say indicated speed",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", State: "overflight"},
			},
			expected: "UAL452 SI",
		},
		{
			name:       "say indicated airspeed",
			transcript: "Delta 200 say indicated airspeed",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival"},
			},
			expected: "DAL200 SI",
		},
		{
			name:       "say mach",
			transcript: "American 300 say mach",
			aircraft: map[string]Aircraft{
				"American 300": {Callsign: "AAL300", State: "overflight"},
			},
			expected: "AAL300 SM",
		},
		{
			name:       "say mach number",
			transcript: "Alaska 500 say mach number",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "overflight"},
			},
			expected: "ASA500 SM",
		},
		{
			name:       "reduce speed by knots",
			transcript: "Alaska 500 reduce speed twenty knots",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S-20",
		},
		{
			name:       "reduce by knots",
			transcript: "Alaska 500 reduce speed by one zero knots",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S-10",
		},
		{
			name:       "slow by knots",
			transcript: "Alaska 500 slow twenty knots",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S-20",
		},
		{
			name:       "increase speed by knots",
			transcript: "Alaska 500 increase speed one zero knots",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S+10",
		},
		{
			name:       "speed change then descend",
			transcript: "Alaska 500 reduce speed twenty knots then descend and maintain six thousand",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival", Altitude: 10000},
			},
			expected: "ASA500 S-20 TD60",
		},
		{
			name:       "descend then speed change",
			transcript: "Alaska 500 descend and maintain six thousand then reduce speed twenty knots",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival", Altitude: 10000},
			},
			expected: "ASA500 D60 TS-20",
		},
		{
			name:       "reduce to speed is not a change",
			transcript: "Alaska 500 reduce speed to two two zero knots",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S220",
		},
		{
			name:       "resume published speed",
			transcript: "Alaska 500 resume published speed",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 SPUB",
		},
		{
			name:       "comply with speed restrictions",
			transcript: "Alaska 500 comply with speed restrictions",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 SPUB",
		},
		{
			name:       "resume normal speed",
			transcript: "Alaska 500 resume normal speed",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S",
		},
		{
			name:       "until then resume published speed",
			transcript: "Alaska 500 maintain two two zero knots until Baltr then resume published speed",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival", Fixes: map[string]string{"Baltr": "BALTR"}},
			},
			expected: "ASA500 S220/UBALTR",
		},
		{
			name:       "until the final approach fix",
			transcript: "Alaska 500 maintain one seven zero knots until the final approach fix",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S170/UFAF",
		},
		{
			name:       "to the marker",
			transcript: "Alaska 500 maintain one seven zero knots to the marker",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S170/UFAF",
		},
		{
			name:       "until the outer marker",
			transcript: "Alaska 500 one seven zero knots until the outer marker",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S170/UFAF",
		},
		{
			name:       "maintain that until mile final",
			transcript: "Alaska 500 reduce speed to one seven zero maintain that until five mile final",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S170/U5",
		},
		{
			name:       "maintain that until final approach fix",
			transcript: "Alaska 500 reduce speed to one seven zero maintain that until the final approach fix",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S170/UFAF",
		},
		{
			name:       "maintain that until fix",
			transcript: "Alaska 500 reduce speed to two one zero maintain that until Baltr",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival", Fixes: map[string]string{"Baltr": "BALTR"}},
			},
			expected: "ASA500 S210/UBALTR",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestCompoundSpeedCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "2-segment speed until fix then speed",
			transcript: "Delta 200 speed two five zero until ROSLY then two one zero",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival", Fixes: map[string]string{"ROSLY": "ROSLY", "CAMRN": "CAMRN"}},
			},
			expected: "DAL200 S250/UROSLY/210",
		},
		{
			name:       "2-segment reduce speed until fix then speed",
			transcript: "Alaska 500 reduce speed to two five zero until CAMRN then one eight zero",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival", Fixes: map[string]string{"CAMRN": "CAMRN", "ROSLY": "ROSLY"}},
			},
			expected: "ASA500 S250/UCAMRN/180",
		},
		{
			name:       "2-segment maintain speed until fix then speed",
			transcript: "United 452 maintain two five zero until ROSLY then two one zero",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", State: "arrival", Fixes: map[string]string{"ROSLY": "ROSLY"}},
			},
			expected: "UAL452 S250/UROSLY/210",
		},
		{
			name:       "2-segment speed until fix speed until fix",
			transcript: "Delta 200 speed two five zero until ROSLY then two one zero until CAMRN",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival", Fixes: map[string]string{"ROSLY": "ROSLY", "CAMRN": "CAMRN"}},
			},
			expected: "DAL200 S250/UROSLY/210/UCAMRN",
		},
		{
			name:       "3-segment speed",
			transcript: "Alaska 500 speed two five zero until ROSLY two one zero until CAMRN then one eight zero",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival", Fixes: map[string]string{"ROSLY": "ROSLY", "CAMRN": "CAMRN"}},
			},
			expected: "ASA500 S250/UROSLY/210/UCAMRN/180",
		},
		{
			// "reduce speed X to FIX" — pilot omits "until". The trailing "to FIX"
			// should be interpreted as an until-fix restriction.
			name:       "reduce speed knots to fix",
			transcript: "Delta 200 reduce speed one seven zero knots to MILTT",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival", Fixes: map[string]string{"MILTT": "MILTT"}},
			},
			expected: "DAL200 S170/UMILTT",
		},
		{
			name:       "reduce speed to fix no knots",
			transcript: "Delta 200 reduce speed one seven zero to MILTT",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival", Fixes: map[string]string{"MILTT": "MILTT"}},
			},
			expected: "DAL200 S170/UMILTT",
		},
		{
			name:       "maintain speed knots to fix",
			transcript: "Delta 200 maintain one seven zero knots to MILTT",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival", Fixes: map[string]string{"MILTT": "MILTT"}},
			},
			expected: "DAL200 S170/UMILTT",
		},
		{
			name:       "speed keyword to fix",
			transcript: "Delta 200 speed one seven zero to MILTT",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival", Fixes: map[string]string{"MILTT": "MILTT"}},
			},
			expected: "DAL200 S170/UMILTT",
		},
		{
			// Full user-reported case: contact tower + reduce speed with trailing fix.
			// Both commands should be emitted, not just the tower handoff.
			name:       "contact tower then reduce speed to fix",
			transcript: "Delta 200 contact tower one three two point two two reduce speed one seven zero knots to MILTT",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival", Fixes: map[string]string{"MILTT": "MILTT"}},
			},
			expected: "DAL200 TO/132220 S170/UMILTT",
		},
		{
			// Regression: "maintain SPEED until FIX, contact <facility> tower FREQ".
			// The compound-speed pattern ("maintain X until FIX then Y") must not
			// reach across the "contact" boundary to grab the tower frequency as a
			// phantom second speed segment. Previously this parsed as
			// S160/UGREKO/180 — the tower frequency 118(.7) was skipped into by the
			// second-speed matcher and teen/ty-confused into 180. Speed-until and
			// the tower handoff are distinct commands.
			name:       "maintain speed until fix then contact facility tower with frequency",
			transcript: "Air Canada Forty Eight Ninety Two reduced speed will maintain one six zero knots until Greko contact La Guardia tower one one eight point seven good night",
			aircraft: map[string]Aircraft{
				"Air Canada Forty Eight Ninety Two": {Callsign: "ACA4892", State: "arrival", Fixes: map[string]string{"Greko": "GREKO"}},
			},
			expected: "ACA4892 S160/UGREKO TO/118700",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestATISInformation(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "atis acknowledgment",
			transcript: "Delta 200 Boston Approach information Bravo is current",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "arrival"},
			},
			expected: "DAL200 ATIS/B",
		},
		{
			// Regression: the leading "at" of the "at {fix} cleared {approach}"
			// (and "at {fix} {speed}") handlers fuzzy-matched the word "ATIS",
			// letting those handlers hijack the "ATIS information Mike is current"
			// phrase whenever a following word collided with a route fix. Here the
			// fix "MYNEE" collides with the spoken "Mike", so the whole ATIS phrase
			// was consumed into a phantom "AMYNEE/..." command and the ATIS
			// acknowledgment was lost. "atis" must not match "at".
			name:       "atis phrase not hijacked by at-fix when a word collides with a fix",
			transcript: "Spirit Winds Fifty Nine Twenty Six Norcal Approach ATIS Information Mike is current the Oakland Altimator Three Zero Zero Six expect ILS runway three zero approach",
			aircraft: map[string]Aircraft{
				"Spirit Wings Fifty Nine Twenty Six": {
					Callsign: "NKS5926",
					State:    "arrival",
					Fixes:    map[string]string{"Mike": "MYNEE"},
					CandidateApproaches: map[string]string{
						"ILS Runway 30": "I30",
					},
					ApproachFixes: map[string]map[string]string{"I30": {"Mynee": "MYNEE"}},
				},
			},
			expected: "NKS5926 ATIS/M EI30",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestMachSpeedCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "maintain mach point seven five",
			transcript: "Delta 200 maintain mach point seven five",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "overflight"},
			},
			expected: "DAL200 M75",
		},
		{
			name:       "mach without point",
			transcript: "United 452 mach seven five",
			aircraft: map[string]Aircraft{
				"United 452": {Callsign: "UAL452", State: "overflight"},
			},
			expected: "UAL452 M75",
		},
		{
			name:       "reduce to mach",
			transcript: "American 300 reduce to mach point seven two",
			aircraft: map[string]Aircraft{
				"American 300": {Callsign: "AAL300", State: "arrival"},
			},
			expected: "AAL300 M72",
		},
		{
			name:       "increase to mach",
			transcript: "Alaska 500 increase to mach point eight zero",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "departure"},
			},
			expected: "ASA500 M80",
		},
		{
			name:       "single digit mach",
			transcript: "Spirit 101 maintain mach point seven",
			aircraft: map[string]Aircraft{
				"Spirit 101": {Callsign: "NKS101", State: "overflight"},
			},
			expected: "NKS101 M70",
		},
		{
			name:       "mach or greater",
			transcript: "Delta 200 maintain mach point eight four or greater",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "overflight"},
			},
			expected: "DAL200 M84+",
		},
		{
			name:       "mach or less",
			transcript: "Delta 200 maintain mach point eight three or less",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "overflight"},
			},
			expected: "DAL200 M83-",
		},
		{
			name:       "do not exceed mach",
			transcript: "Delta 200 do not exceed mach point eight four",
			aircraft: map[string]Aircraft{
				"Delta 200": {Callsign: "DAL200", State: "overflight"},
			},
			expected: "DAL200 M84-",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestCompoundCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "speed then descend",
			transcript: "JetBlue 789 reduce speed to two five zero then descend and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"JetBlue 789": {Callsign: "JBU789", Altitude: 15000, State: "arrival"},
			},
			expected: "JBU789 S250 TD100",
		},
		{
			name:       "descend then speed",
			transcript: "American 100 descend and maintain eight thousand then reduce speed to two one zero",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", Altitude: 12000, State: "arrival"},
			},
			expected: "AAL100 D80 TS210",
		},
		{
			name:       "turn and descend",
			transcript: "United 333 turn left heading one eight zero descend and maintain six thousand",
			aircraft: map[string]Aircraft{
				"United 333": {Callsign: "UAL333", Altitude: 10000, State: "arrival"},
			},
			expected: "UAL333 L180 D60",
		},
		{
			name:       "cleared approach with speed until 5 mile final",
			transcript: "Turkish 10Z heavy cleared I L S runway two two left approach maintain speed 180 until 5 mile final",
			aircraft: map[string]Aircraft{
				"Turkish 10Z heavy": {
					Callsign:         "THY10Z",
					Altitude:         3000,
					State:            "arrival",
					AssignedApproach: "I2L", // Required for cleared approach validation
					CandidateApproaches: map[string]string{
						"ILS Runway 22L": "I2L",
					},
				},
			},
			expected: "THY10Z CI2L S180/U5",
		},
		{
			name:       "cleared approach with joined ILS and missing runway",
			transcript: "American 717 cleared ILS 28 Center approach",
			aircraft: map[string]Aircraft{
				"American 717": {
					Callsign:         "AAL717",
					Altitude:         7000,
					State:            "arrival",
					AssignedApproach: "ILS Runway 28C",
					CandidateApproaches: map[string]string{
						"ILS Runway 28C": "I8C",
					},
				},
			},
			expected: "AAL717 CI8C",
		},
		{
			name:       "speed until DME",
			transcript: "Delta 456 speed one eight zero until five DME",
			aircraft: map[string]Aircraft{
				"Delta 456": {Callsign: "DAL456", Altitude: 3000, State: "arrival"},
			},
			expected: "DAL456 S180/U5DME",
		},
		{
			name:       "speed until 6 mile final",
			transcript: "Southwest 221 maintain speed one niner zero until six mile final",
			aircraft: map[string]Aircraft{
				"Southwest 221": {Callsign: "SWA221", Altitude: 4000, State: "arrival"},
			},
			expected: "SWA221 S190/U6",
		},
		{
			name:       "reduce speed until fix",
			transcript: "JetBlue 615 reduce speed to one seven zero until Rosley",
			aircraft: map[string]Aircraft{
				"JetBlue 615": {
					Callsign: "JBU615",
					Altitude: 5000,
					State:    "arrival",
					Fixes:    map[string]string{"Rosley": "ROSLY"},
				},
			},
			expected: "JBU615 S170/UROSLY",
		},
		{
			name:       "speed until with D M E spelled out",
			transcript: "American 100 speed one eight zero until five D M E",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", Altitude: 3500, State: "arrival"},
			},
			expected: "AAL100 S180/U5DME",
		},
		{
			name:       "speed until advised",
			transcript: "Delta 789 maintain one niner zero until advised",
			aircraft: map[string]Aircraft{
				"Delta 789": {Callsign: "DAL789", Altitude: 3000, State: "arrival"},
			},
			expected: "DAL789 S190",
		},
		{
			name:       "speed for now",
			transcript: "Southwest 123 maintain speed one eight zero for now",
			aircraft: map[string]Aircraft{
				"Southwest 123": {Callsign: "SWA123", Altitude: 4000, State: "arrival"},
			},
			expected: "SWA123 S180",
		},
		{
			name:       "cleared approach with speed until advised",
			transcript: "United 456 cleared ILS runway two eight left approach maintain one niner zero until advised",
			aircraft: map[string]Aircraft{
				"United 456": {
					Callsign:         "UAL456",
					Altitude:         3500,
					State:            "arrival",
					AssignedApproach: "ILS Runway 28L",
					CandidateApproaches: map[string]string{
						"ILS Runway 28L": "I28L",
					},
				},
			},
			expected: "UAL456 CI28L S190",
		},
		{
			name:       "cleared approach with speed for now",
			transcript: "American 789 cleared ILS runway three six approach speed one eight zero for now",
			aircraft: map[string]Aircraft{
				"American 789": {
					Callsign:         "AAL789",
					Altitude:         4000,
					State:            "arrival",
					AssignedApproach: "ILS Runway 36",
					CandidateApproaches: map[string]string{
						"ILS Runway 36": "I36",
					},
				},
			},
			expected: "AAL789 CI36 S180",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestSayAgainCommands(t *testing.T) {
	// Tests for SAYAGAIN commands - generated when STT recognizes command keywords
	// but fails to extract the associated value (e.g., garbled heading/altitude)
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "garbled heading after valid command",
			transcript: "American 123 descend and maintain five thousand fly heading blark bling",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", Altitude: 10000, State: "arrival"},
			},
			expected: "AAL123 D50 SAYAGAIN/HEADING",
		},
		{
			name:       "garbled altitude after callsign",
			transcript: "Delta 456 climb and maintain mumble jumble",
			aircraft: map[string]Aircraft{
				"Delta 456": {Callsign: "DAL456", Altitude: 5000, State: "departure"},
			},
			expected: "DAL456 SAYAGAIN/ALTITUDE",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTransponderCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "squawk code",
			transcript: "Southwest 900 squawk one two zero zero",
			aircraft: map[string]Aircraft{
				"Southwest 900": {Callsign: "SWA900", State: "departure"},
			},
			expected: "SWA900 SQ1200",
		},
		{
			name:       "ident",
			transcript: "Spirit 111 ident",
			aircraft: map[string]Aircraft{
				"Spirit 111": {Callsign: "NKS111", State: "vfr flight following"},
			},
			expected: "NKS111 ID",
		},
		{
			name:       "squawk altitude",
			transcript: "Delta 222 squawk altitude",
			aircraft: map[string]Aircraft{
				"Delta 222": {Callsign: "DAL222", State: "departure"},
			},
			expected: "DAL222 SQA",
		},
		{
			name:       "transponder on",
			transcript: "Delta 222 transponder on",
			aircraft: map[string]Aircraft{
				"Delta 222": {Callsign: "DAL222", State: "departure"},
			},
			expected: "DAL222 SQON",
		},
		{
			name:       "squawk normal",
			transcript: "Delta 222 squawk normal",
			aircraft: map[string]Aircraft{
				"Delta 222": {Callsign: "DAL222", State: "departure"},
			},
			expected: "DAL222 SQON",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestHandoffCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "contact tower",
			transcript: "American 222 contact tower",
			aircraft: map[string]Aircraft{
				"American 222": {Callsign: "AAL222", State: "on approach"},
			},
			expected: "AAL222 TO",
		},
		{
			name:       "frequency change with frequency",
			transcript: "Delta 500 contact Los Angeles Center one three two point four",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight"},
			},
			expected: "DAL500 FC",
		},
		{
			name:       "frequency change before the handoff",
			transcript: "Delta 500 contact Los Angeles Center one three two point four",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight", TrackedByUser: true},
			},
			expected: "",
		},
		{
			name:       "cleared for the approach and not handed off",
			transcript: "American 222 contact approach",
			aircraft: map[string]Aircraft{
				"American 222": {Callsign: "AAL222", State: "cleared approach", TrackedByUser: true},
			},
			expected: "AAL222 FC",
		},
		{
			name:       "facility and sign-off",
			transcript: "Delta 500 Boston Center good day",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight"},
			},
			expected: "DAL500 FC",
		},
		{
			name:       "facility and sign-off before the handoff",
			transcript: "Delta 500 Boston Center good day",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight", TrackedByUser: true},
			},
			expected: "",
		},
		{
			name:       "facility and greeting",
			transcript: "Delta 500 Boston Center good evening",
			aircraft: map[string]Aircraft{
				"Delta 500": {Callsign: "DAL500", State: "overflight"},
			},
			expected: "",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// Once "visual" is heard, the words name a visual approach and no other:
// here the expected ILS is ruled out, and both visual runways fit "one
// zero", so the pilot asks for the approach again.
func TestVisualHeardRulesOutOtherApproaches(t *testing.T) {
	aircraft := map[string]Aircraft{
		"Southwest 818": {
			Callsign:            "SWA818",
			State:               "arrival",
			AssignedApproach:    "ILS Y Runway 10R",
			CandidateApproaches: map[string]string{"ILS Y Runway 10R": "I0R", "RNAV Y Runway 10L": "RY0L"},
			CandidateVisualApproaches: map[string]string{
				"visual approach runway one zero left":  "10L",
				"visual approach runway one zero right": "10R",
			},
		},
	}
	result, err := NewTranscriber(nil).DecodeTranscript(aircraft, "Southwest 818 expect the visual approach runway one zero", "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "SWA818 SAYAGAIN/APPROACH"; result != want {
		t.Errorf("got %q, want %q", result, want)
	}
}

// Forms that the speech recognizer writes, and instructions around them.
func TestRecognizerForms(t *testing.T) {
	arrival := map[string]Aircraft{
		"Southwest 510": {
			Callsign:            "SWA510",
			State:               "arrival",
			CandidateApproaches: map[string]string{"ILS Runway 30": "I30", "RNAV Y Runway 30": "RY30"},
			CandidateVisualApproaches: map[string]string{
				"visual approach runway two five left":  "25L",
				"visual approach runway one zero left":  "10L",
				"visual approach runway one zero right": "10R",
			},
		},
	}
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "rwy for runway",
			transcript: "Southwest 510 expect ILS rwy three zero",
			aircraft:   arrival,
			expected:   "SWA510 EI30",
		},
		{
			name:       "hesitation before a visual runway",
			transcript: "Southwest 510 expect a visual approach ah two five left",
			aircraft:   arrival,
			expected:   "SWA510 EVA25L",
		},
		{
			name:       "cleared visual with a runway that does not single one out",
			transcript: "Southwest 510 cleared visual approach runway one zero",
			aircraft:   arrival,
			expected:   "SWA510 SAYAGAIN/APPROACH",
		},
		{
			name:       "correction of a restarted approach clearance",
			transcript: "Southwest 510 maintain three thousand until established cleared ILS correction cleared RNAV Yankee runway three zero approach",
			aircraft:   arrival,
			expected:   "SWA510 A30 CRY30",
		},
		{
			name:       "climb via the SID with except lost",
			transcript: "United 52 climb via SID maintain flight level one niner zero",
			aircraft:   map[string]Aircraft{"United 52": {Callsign: "UAL52", State: "departure", Altitude: 4000}},
			expected:   "UAL52 CVS/A190",
		},
		{
			name:       "SID written as six",
			transcript: "United 52 climb via six",
			aircraft:   map[string]Aircraft{"United 52": {Callsign: "UAL52", State: "departure", Altitude: 4000}},
			expected:   "UAL52 CVS",
		},
		{
			name:       "one-character identifier before a distance",
			transcript: "Powergrid four seventeen miles from the marker turn left heading one three zero",
			aircraft:   map[string]Aircraft{"Powergrid four": {Callsign: "PWR4", State: "arrival", Heading: 200}},
			expected:   "PWR4 L130",
		},
		{
			name:       "exact number and part of the name beat the name and part of the number",
			transcript: "American eight sixteen heavy turn right heading zero nine zero",
			aircraft: map[string]Aircraft{
				"AmeriJet eight 16 heavy": {Callsign: "AJT816", State: "arrival", AircraftType: "B763"},
				"American 16 71":          {Callsign: "AAL1671", State: "arrival", AircraftType: "B738"},
			},
			expected: "AJT816 R090",
		},
	}
	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Fatal(err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestVFRCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "go ahead",
			transcript: "Cessna 345 go ahead",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following"},
			},
			expected: "N345 GA",
		},
		{
			name:       "altitude is your discretion",
			transcript: "Cessna 345 altitude is your discretion",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following"},
			},
			expected: "N345 VFR/A",
		},
		{
			// A VFR arrival is not on flight following as the context
			// tells it, but its flight plan is VFR.
			name:       "altitude your discretion to a VFR arrival",
			transcript: "November 262AT altitude is your discretion",
			aircraft: map[string]Aircraft{
				"November 262AT": {Callsign: "N262AT", State: "arrival", VFR: true},
			},
			expected: "N262AT VFR/A",
		},
		{
			name:       "altitude your discretion to an IFR arrival",
			transcript: "American 100 altitude is your discretion",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "AAL100 AGAIN",
		},
		{
			name:       "say request",
			transcript: "Cessna 345 uh say request",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following"},
			},
			expected: "N345 GA",
		},
		{
			name:       "approved",
			transcript: "United 123 approved",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", State: "arrival"},
			},
			expected: "UAL123 APPROVED",
		},
		{
			name:       "callsign plus facility name implies go ahead",
			transcript: "November 345 boston approach",
			aircraft: map[string]Aircraft{
				"November 345": {Callsign: "N345", State: "vfr flight following"},
			},
			expected: "N345 GA",
		},
		{
			name:       "callsign plus departure facility implies go ahead for VFR",
			transcript: "Cessna 345 new york departure",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following"},
			},
			expected: "N345 GA",
		},
		{
			name:       "callsign plus facility name for IFR returns empty",
			transcript: "American 421 boston approach",
			aircraft: map[string]Aircraft{
				"American 421": {Callsign: "AAL421", State: "arrival"},
			},
			expected: "",
		},
		{
			name:       "radar services terminated",
			transcript: "November 123AB radar services terminated squawk VFR frequency change approved",
			aircraft: map[string]Aircraft{
				"November 123AB": {Callsign: "N123AB", State: "vfr flight following"},
			},
			expected: "N123AB RST",
		},
		{
			name:       "maintain VFR",
			transcript: "Cessna 345 maintain VFR",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 VFR",
		},
		{
			name:       "maintain VFR at altitude",
			transcript: "Cessna 345 maintain VFR at four thousand five hundred",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 VFR/A45",
		},
		{
			name:       "VFR at altitude",
			transcript: "Cessna 345 VFR at four thousand five hundred",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 VFR/A45",
		},
		{
			name:       "maintain VFR at or below",
			transcript: "Cessna 345 maintain VFR at or below four thousand five hundred",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 VFR/A45-",
		},
		{
			name:       "VFR altitude your discretion",
			transcript: "Cessna 345 VFR altitude your discretion",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 VFR/A",
		},
		{
			name:       "maintain VFR altitude your discretion",
			transcript: "Cessna 345 maintain VFR altitude your discretion",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 VFR/A",
		},
		{
			name:       "proceed on course",
			transcript: "Cessna 345 radar contact proceed on course",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 POC",
		},
		{
			name:       "proceed on course maintain VFR",
			transcript: "Cessna 345 proceed on course maintain VFR",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 POC VFR",
		},
		{
			name:       "traffic that is VFR is no instruction",
			transcript: "Cessna 345 traffic eleven o'clock seven miles a VFR three thousand eight hundred",
			aircraft: map[string]Aircraft{
				"Cessna 345": {Callsign: "N345", State: "vfr flight following", Altitude: 3500},
			},
			expected: "N345 TRAFFIC/11/7/38",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestNavigationCommands(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "depart fix heading",
			transcript: "American 870 depart Pucky heading 180",
			aircraft: map[string]Aircraft{
				"American 870": {
					Callsign: "AAL870",
					Altitude: 19000,
					State:    "arrival",
					Fixes:    map[string]string{"Pucky": "PUCKY", "Deer Park": "DPK"},
				},
			},
			expected: "AAL870 DPUCKY/H180",
		},
		{
			name:       "depart fix heading with approach",
			transcript: "American 870 depart Pucky heading 180 vectors I L S runway two two left",
			aircraft: map[string]Aircraft{
				"American 870": {
					Callsign:            "AAL870",
					Altitude:            19000,
					State:               "arrival",
					Fixes:               map[string]string{"Pucky": "PUCKY"},
					CandidateApproaches: map[string]string{"ILS Runway 22L": "I22L"},
				},
			},
			expected: "AAL870 DPUCKY/H180 EI22L",
		},
		{
			name:       "direct fix",
			transcript: "United 300 proceed direct JENNY",
			aircraft: map[string]Aircraft{
				"United 300": {
					Callsign: "UAL300",
					Altitude: 15000,
					State:    "arrival",
					Fixes:    map[string]string{"jenny": "JENNY"},
				},
			},
			expected: "UAL300 DJENNY",
		},
		{
			name:       "left direct fix",
			transcript: "United 300 left direct JENNY",
			aircraft: map[string]Aircraft{
				"United 300": {
					Callsign: "UAL300",
					Altitude: 15000,
					State:    "arrival",
					Fixes:    map[string]string{"jenny": "JENNY"},
				},
			},
			expected: "UAL300 LDJENNY",
		},
		{
			name:       "right direct fix",
			transcript: "Delta 450 proceed right direct MERIT",
			aircraft: map[string]Aircraft{
				"Delta 450": {
					Callsign: "DAL450",
					Altitude: 10000,
					State:    "arrival",
					Fixes:    map[string]string{"merit": "MERIT"},
				},
			},
			expected: "DAL450 RDMERIT",
		},
		{
			name:       "procedure at misrecognized as proceed direct",
			transcript: "Delta 450 procedure at MERIT",
			aircraft: map[string]Aircraft{
				"Delta 450": {
					Callsign: "DAL450",
					Altitude: 10000,
					State:    "arrival",
					Fixes:    map[string]string{"merit": "MERIT"},
				},
			},
			expected: "DAL450 DMERIT",
		},
		{
			name:       "depart fix heading with fuzzy keyword",
			transcript: "American 870 tepart pucky heading 180",
			aircraft: map[string]Aircraft{
				"American 870": {
					Callsign: "AAL870",
					Altitude: 19000,
					State:    "arrival",
					Fixes:    map[string]string{"Pucky": "PUCKY"},
				},
			},
			expected: "AAL870 DPUCKY/H180",
		},
		{
			name:       "local departure expect approach",
			transcript: "Cactus 491 expect I L S runway nine",
			aircraft: map[string]Aircraft{
				"Cactus 491": {
					Callsign:            "AWE491",
					Altitude:            5000,
					State:               "departure",
					CandidateApproaches: map[string]string{"ILS Runway 9": "I9"},
				},
			},
			expected: "AWE491 EI9",
		},
		{
			name:       "at fix cleared approach",
			transcript: "Delta 8499 at Fergi clear for the River Visual runway one niner approach",
			aircraft: map[string]Aircraft{
				"Delta 8499": {
					Callsign:            "DAL8499",
					Altitude:            4000,
					State:               "arrival",
					AssignedApproach:    "RIV",
					Fixes:               map[string]string{"Fergi": "FERGI"},
					CandidateApproaches: map[string]string{"River Visual Runway 19": "RIV"},
				},
			},
			expected: "DAL8499 AFERGI/CRIV",
		},
		{
			name:       "at fix cleared approach runway with no approach name",
			transcript: "American 2041 at Lyndi cleared approach runway two seven",
			aircraft: map[string]Aircraft{
				"American 2041": {
					Callsign:            "AAL2041",
					Altitude:            4000,
					State:               "arrival",
					AssignedApproach:    "ILS Runway 27",
					Fixes:               map[string]string{"Lyndi": "LYNDI"},
					CandidateApproaches: map[string]string{"ILS Runway 27": "I27", "RNAV Runway 27": "R27"},
				},
			},
			expected: "AAL2041 ALYNDI/CRWY27",
		},
		{
			name:       "at fix cleared approach with no approach name",
			transcript: "American 2041 at Lyndi cleared approach",
			aircraft: map[string]Aircraft{
				"American 2041": {
					Callsign:            "AAL2041",
					Altitude:            4000,
					State:               "arrival",
					AssignedApproach:    "ILS Runway 27",
					Fixes:               map[string]string{"Lyndi": "LYNDI"},
					CandidateApproaches: map[string]string{"ILS Runway 27": "I27", "RNAV Runway 27": "R27"},
				},
			},
			expected: "AAL2041 ALYNDI/C",
		},
		{
			name:       "cleared approach with no approach named or expected",
			transcript: "American 2041 cleared approach",
			aircraft: map[string]Aircraft{
				"American 2041": {
					Callsign:            "AAL2041",
					Altitude:            9000,
					State:               "arrival",
					AssignedApproach:    "",
					Fixes:               map[string]string{"Lyndi": "LYNDI"},
					CandidateApproaches: map[string]string{"ILS Runway 27L": "I7L", "RNAV Runway 27L": "R7L", "ILS Runway 9": "I9"},
				},
			},
			expected: "AAL2041 C",
		},
		{
			name:       "cleared approach runway with no approach named",
			transcript: "American 2041 cleared approach runway two seven left",
			aircraft: map[string]Aircraft{
				"American 2041": {
					Callsign:            "AAL2041",
					Altitude:            9000,
					State:               "arrival",
					AssignedApproach:    "ILS Runway 9",
					Fixes:               map[string]string{"Lyndi": "LYNDI"},
					CandidateApproaches: map[string]string{"ILS Runway 27L": "I7L", "RNAV Runway 27L": "R7L", "ILS Runway 9": "I9"},
				},
			},
			expected: "AAL2041 CRWY27L",
		},
		{
			name:       "at fix cleared approach runway with no approach expected",
			transcript: "American 2041 at Lyndi cleared approach runway niner",
			aircraft: map[string]Aircraft{
				"American 2041": {
					Callsign:            "AAL2041",
					Altitude:            9000,
					State:               "arrival",
					AssignedApproach:    "",
					Fixes:               map[string]string{"Lyndi": "LYNDI"},
					CandidateApproaches: map[string]string{"ILS Runway 27L": "I7L", "RNAV Runway 27L": "R7L", "ILS Runway 9": "I9"},
				},
			},
			expected: "AAL2041 ALYNDI/CRWY9",
		},
		{
			name:       "descend via the arrival cleared approach",
			transcript: "American 2041 descend via the Anjll four arrival cleared approach",
			aircraft: map[string]Aircraft{
				"American 2041": {
					Callsign:            "AAL2041",
					Altitude:            9000,
					State:               "arrival",
					AssignedApproach:    "",
					Fixes:               map[string]string{"Lyndi": "LYNDI"},
					CandidateApproaches: map[string]string{"ILS Runway 27L": "I7L", "RNAV Runway 27L": "R7L", "ILS Runway 9": "I9"},
				},
			},
			expected: "AAL2041 DVS C",
		},
		{
			name:       "at fix cleared straight in approach",
			transcript: "Delta 8499 at Fergi cleared straight in River Visual runway one niner approach",
			aircraft: map[string]Aircraft{
				"Delta 8499": {
					Callsign:            "DAL8499",
					Altitude:            4000,
					State:               "arrival",
					AssignedApproach:    "RIV",
					Fixes:               map[string]string{"Fergi": "FERGI"},
					CandidateApproaches: map[string]string{"River Visual Runway 19": "RIV"},
				},
			},
			expected: "DAL8499 AFERGI/CSIRIV",
		},
		{
			name:       "cleared straight in approach",
			transcript: "Blue Streak 68 80 cleared straight in ILS runway two four approach",
			aircraft: map[string]Aircraft{
				"Blue Streak 6880": {
					Callsign:            "JIA6880",
					Altitude:            3000,
					State:               "arrival",
					AssignedApproach:    "ILS Runway 24",
					CandidateApproaches: map[string]string{"ILS Runway 24": "I24", "RNAV Runway 24": "R24"},
				},
			},
			expected: "JIA6880 CSII24",
		},
		{
			name:       "intercept localizer cleared straight in approach",
			transcript: "Blue Streak 68 80 intercept the localizer cleared straight in ILS two four",
			aircraft: map[string]Aircraft{
				"Blue Streak 6880": {
					Callsign:            "JIA6880",
					Altitude:            3000,
					State:               "arrival",
					AssignedApproach:    "ILS Runway 24",
					CandidateApproaches: map[string]string{"ILS Runway 24": "I24", "RNAV Runway 24": "R24"},
				},
			},
			expected: "JIA6880 CSII24",
		},
		{
			name:       "cleared approach straight in",
			transcript: "Blue Streak 68 80 cleared ILS two four approach straight in",
			aircraft: map[string]Aircraft{
				"Blue Streak 6880": {
					Callsign:            "JIA6880",
					Altitude:            3000,
					State:               "arrival",
					AssignedApproach:    "ILS Runway 24",
					CandidateApproaches: map[string]string{"ILS Runway 24": "I24", "RNAV Runway 24": "R24"},
				},
			},
			expected: "JIA6880 CSII24",
		},
		{
			name:       "cleared straight in approach with none assigned",
			transcript: "Blue Streak 68 80 cleared straight in RNAV runway two four approach",
			aircraft: map[string]Aircraft{
				"Blue Streak 6880": {
					Callsign:            "JIA6880",
					Altitude:            3000,
					State:               "arrival",
					CandidateApproaches: map[string]string{"ILS Runway 24": "I24", "RNAV Runway 24": "R24"},
				},
			},
			expected: "JIA6880 CSIR24",
		},
		{
			name:       "at fix intercept localizer",
			transcript: "Delta 8499 at Fergi intercept the localizer",
			aircraft: map[string]Aircraft{
				"Delta 8499": {
					Callsign:         "DAL8499",
					Altitude:         4000,
					State:            "arrival",
					AssignedApproach: "I22L",
					Fixes:            map[string]string{"Fergi": "FERGI"},
				},
			},
			expected: "DAL8499 AFERGI/I",
		},
		{
			name:       "at fix intercept with runway identifier",
			transcript: "United 123 at Rosly intercept the 2 2 left localizer",
			aircraft: map[string]Aircraft{
				"United 123": {
					Callsign:         "UAL123",
					Altitude:         3000,
					State:            "arrival",
					AssignedApproach: "I22L",
					Fixes:            map[string]string{"Rosly": "ROSLY"},
				},
			},
			expected: "UAL123 AROSLY/I",
		},
		{
			name:       "at fix intercept with runway keyword",
			transcript: "American 456 at Merit intercept the runway 3 1 right localizer",
			aircraft: map[string]Aircraft{
				"American 456": {
					Callsign:         "AAL456",
					Altitude:         5000,
					State:            "arrival",
					AssignedApproach: "I31R",
					Fixes:            map[string]string{"Merit": "MERIT"},
				},
			},
			expected: "AAL456 AMERIT/I",
		},
		{
			name:       "direct fix intercept localizer",
			transcript: "Delta 8499 direct Fergi intercept the localizer",
			aircraft: map[string]Aircraft{
				"Delta 8499": {
					Callsign:         "DAL8499",
					Altitude:         4000,
					State:            "arrival",
					AssignedApproach: "I22L",
					Fixes:            map[string]string{"Fergi": "FERGI"},
				},
			},
			expected: "DAL8499 DFERGI AFERGI/I",
		},
		{
			name:       "proceed direct fix intercept with runway identifier",
			transcript: "United 123 proceed direct Rosly intercept the 2 2 left localizer",
			aircraft: map[string]Aircraft{
				"United 123": {
					Callsign:         "UAL123",
					Altitude:         3000,
					State:            "arrival",
					AssignedApproach: "I22L",
					Fixes:            map[string]string{"Rosly": "ROSLY"},
				},
			},
			expected: "UAL123 DROSLY AROSLY/I",
		},
		{
			name:       "direct fix intercept with runway keyword",
			transcript: "American 456 direct Merit intercept the runway 3 1 right localizer",
			aircraft: map[string]Aircraft{
				"American 456": {
					Callsign:         "AAL456",
					Altitude:         5000,
					State:            "arrival",
					AssignedApproach: "I31R",
					Fixes:            map[string]string{"Merit": "MERIT"},
				},
			},
			expected: "AAL456 DMERIT AMERIT/I",
		},
		{
			name:       "direct fix intercept final approach course",
			transcript: "Delta 8499 direct Fergi intercept the final approach course",
			aircraft: map[string]Aircraft{
				"Delta 8499": {
					Callsign:         "DAL8499",
					Altitude:         4000,
					State:            "arrival",
					AssignedApproach: "R22L",
					Fixes:            map[string]string{"Fergi": "FERGI"},
				},
			},
			expected: "DAL8499 DFERGI AFERGI/I",
		},
		// Hold commands
		{
			name:       "hold at fix as published",
			transcript: "American 500 hold at MERIT as published",
			aircraft: map[string]Aircraft{
				"American 500": {
					Callsign: "AAL500",
					Altitude: 8000,
					State:    "arrival",
					Fixes:    map[string]string{"MERIT": "MERIT"},
				},
			},
			expected: "AAL500 HMERIT",
		},
		{
			name:       "hold direction of fix as published",
			transcript: "Delta 200 hold north of JIMEE as published",
			aircraft: map[string]Aircraft{
				"Delta 200": {
					Callsign: "DAL200",
					Altitude: 10000,
					State:    "arrival",
					Fixes:    map[string]string{"JIMEE": "JIMEE"},
				},
			},
			expected: "DAL200 HJIMEE",
		},
		{
			name:       "hold direction of fix as published with maintain",
			transcript: "United 300 hold south of BETTE as published maintain 6000",
			aircraft: map[string]Aircraft{
				"United 300": {
					Callsign: "UAL300",
					Altitude: 10000,
					State:    "arrival",
					Fixes:    map[string]string{"BETTE": "BETTE"},
				},
			},
			expected: "UAL300 HBETTE A60",
		},
		{
			name:       "hold with expect further clearance ignored",
			transcript: "Southwest 400 hold at MERIT as published expect further clearance 1 2 3 0",
			aircraft: map[string]Aircraft{
				"Southwest 400": {
					Callsign: "SWA400",
					Altitude: 8000,
					State:    "arrival",
					Fixes:    map[string]string{"MERIT": "MERIT"},
				},
			},
			expected: "SWA400 HMERIT",
		},
		{
			name:       "hold controller specified with radial and turns",
			transcript: "JetBlue 600 hold west of MERIT on the 280 radial inbound 2 minute legs left turns",
			aircraft: map[string]Aircraft{
				"JetBlue 600": {
					Callsign: "JBU600",
					Altitude: 8000,
					State:    "arrival",
					Fixes:    map[string]string{"MERIT": "MERIT"},
				},
			},
			expected: "JBU600 HMERIT/R280/2M/L",
		},
		{
			name:       "hold controller specified with radial right turns default",
			transcript: "Alaska 700 hold east of JIMEE on the 90 radial 3 minute legs right turns",
			aircraft: map[string]Aircraft{
				"Alaska 700": {
					Callsign: "ASA700",
					Altitude: 10000,
					State:    "arrival",
					Fixes:    map[string]string{"JIMEE": "JIMEE"},
				},
			},
			expected: "ASA700 HJIMEE/R90/3M/R",
		},
		// Expect direct commands
		{
			name:       "expect direct fix",
			transcript: "United 300 expect direct JENNY",
			aircraft: map[string]Aircraft{
				"United 300": {
					Callsign: "UAL300",
					Altitude: 15000,
					State:    "arrival",
					Fixes:    map[string]string{"jenny": "JENNY"},
				},
			},
			expected: "UAL300 EXPDIRJENNY",
		},
		{
			name:       "expect to rejoin arrival",
			transcript: "Delta 450 expect to rejoin the arrival at MERIT",
			aircraft: map[string]Aircraft{
				"Delta 450": {
					Callsign: "DAL450",
					Altitude: 10000,
					State:    "arrival",
					Fixes:    map[string]string{"merit": "MERIT"},
				},
			},
			expected: "DAL450 ERSTAR/MERIT",
		},
		{
			name:       "expect to resume arrival",
			transcript: "American 870 expect to resume the arrival at WAVEY",
			aircraft: map[string]Aircraft{
				"American 870": {
					Callsign: "AAL870",
					Altitude: 12000,
					State:    "arrival",
					Fixes:    map[string]string{"wavey": "WAVEY"},
				},
			},
			expected: "AAL870 ERSTAR/WAVEY",
		},
		{
			name:       "after fix maintain speed",
			transcript: "American 870 after ROSLY maintain 230 knots",
			aircraft: map[string]Aircraft{
				"American 870": {
					Callsign: "AAL870",
					Altitude: 12000,
					State:    "arrival",
					Fixes:    map[string]string{"rosly": "ROSLY"},
				},
			},
			expected: "AAL870 AROSLY/S230",
		},
		{
			name:       "after fix speed or greater",
			transcript: "Delta 450 after CAMRN maintain 210 knots or greater",
			aircraft: map[string]Aircraft{
				"Delta 450": {
					Callsign: "DAL450",
					Altitude: 10000,
					State:    "arrival",
					Fixes:    map[string]string{"camrn": "CAMRN"},
				},
			},
			expected: "DAL450 ACAMRN/S210+",
		},
		{
			name:       "at fix reduce speed",
			transcript: "JetBlue 83 at CAMRN reduce speed to 180",
			aircraft: map[string]Aircraft{
				"JetBlue 83": {
					Callsign: "JBU83",
					Altitude: 11000,
					State:    "arrival",
					Fixes:    map[string]string{"Cameron": "CAMRN"},
				},
			},
			expected: "JBU83 ACAMRN/S180",
		},
		{
			name:       "after fix speed or less",
			transcript: "United 300 after JENNY 250 knots or less",
			aircraft: map[string]Aircraft{
				"United 300": {
					Callsign: "UAL300",
					Altitude: 15000,
					State:    "arrival",
					Fixes:    map[string]string{"jenny": "JENNY"},
				},
			},
			expected: "UAL300 AJENNY/S250-",
		},
		{
			name:       "after fix climb and maintain",
			transcript: "American 870 after ROSLY climb and maintain 5000",
			aircraft: map[string]Aircraft{
				"American 870": {
					Callsign: "AAL870",
					Altitude: 3000,
					State:    "departure",
					Fixes:    map[string]string{"rosly": "ROSLY"},
				},
			},
			expected: "AAL870 AROSLY/C50",
		},
		{
			name:       "after fix descend and maintain",
			transcript: "Delta 450 after CAMRN descend and maintain 3000",
			aircraft: map[string]Aircraft{
				"Delta 450": {
					Callsign: "DAL450",
					Altitude: 10000,
					State:    "arrival",
					Fixes:    map[string]string{"camrn": "CAMRN"},
				},
			},
			expected: "DAL450 ACAMRN/D30",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestInterceptRadialCommands(t *testing.T) {
	ac := func() map[string]Aircraft {
		return map[string]Aircraft{
			"American 870": {
				Callsign: "AAL870",
				Altitude: 11000,
				State:    "arrival",
				Fixes:    map[string]string{"wavey": "WAVEY", "camrn": "CAMRN"},
			},
		}
	}

	tests := []struct {
		name       string
		transcript string
		expected   string
	}{
		{
			name:       "fix first, inbound",
			transcript: "American 870 intercept the WAVEY zero five zero radial inbound",
			expected:   "AAL870 IWAVEY/050",
		},
		{
			name:       "fix first, outbound",
			transcript: "American 870 join the WAVEY zero five zero radial outbound",
			expected:   "AAL870 IWAVEY/050O",
		},
		{
			name:       "fix first, no direction given",
			transcript: "American 870 intercept the WAVEY two three zero radial",
			expected:   "AAL870 IWAVEY/230",
		},
		{
			name:       "track inbound",
			transcript: "American 870 intercept the WAVEY three five zero radial and track inbound",
			expected:   "AAL870 IWAVEY/350",
		},
		{
			name:       "with heading",
			transcript: "American 870 fly heading two zero zero to intercept the WAVEY zero five zero radial inbound",
			expected:   "AAL870 H200 IWAVEY/050",
		},
		{
			name:       "turn left heading, outbound",
			transcript: "American 870 turn left heading three one zero, intercept the CAMRN three three zero radial outbound",
			expected:   "AAL870 L310 ICAMRN/330O",
		},
		{
			name:       "vector to intercept only explains the heading",
			transcript: "American 870 turn left heading three one zero, vector to intercept the CAMRN three three zero radial outbound",
			expected:   "AAL870 L310",
		},
		{
			name:       "vectors to the radial from the fix only explains the heading",
			transcript: "American 870 fly heading two zero zero vectors to the zero five zero radial from WAVEY",
			expected:   "AAL870 H200",
		},
		{
			name:       "vectors to the course only explains the heading",
			transcript: "American 870 fly heading two zero zero vectors to join the two three zero course to WAVEY",
			expected:   "AAL870 H200",
		},
		{
			name:       "radial first",
			transcript: "American 870 intercept the zero five zero radial from WAVEY",
			expected:   "AAL870 IWAVEY/050",
		},
		{
			name:       "radial first, outbound",
			transcript: "American 870 join the zero five zero radial from WAVEY outbound",
			expected:   "AAL870 IWAVEY/050O",
		},
		{
			name:       "course to the fix takes the reciprocal",
			transcript: "American 870 join the two three zero course to WAVEY",
			expected:   "AAL870 IWAVEY/050",
		},
		{
			name:       "course to the fix, north reciprocal",
			transcript: "American 870 join the one eight zero course to WAVEY",
			expected:   "AAL870 IWAVEY/360",
		},
		{
			name:       "intercept the localizer is unaffected",
			transcript: "American 870 intercept the localizer",
			expected:   "AAL870 I",
		},
		{
			name:       "garbled fix asks again",
			transcript: "American 870 intercept the frobozz zero five zero radial inbound",
			expected:   "AAL870 SAYAGAIN/FIX",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(ac(), tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestCallsignMatchingPriority(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "exact flight number beats fuzzy airline with wrong number",
			transcript: "Detva 5778 turn 10 degrees left",
			aircraft: map[string]Aircraft{
				"Delta 2991":    {Callsign: "DAL2991", State: "arrival"},
				"Endeavor 5778": {Callsign: "EDV5778", State: "arrival"},
			},
			expected: "EDV5778 T10L",
		},
		{
			name:       "exact airline and number beats number-only match",
			transcript: "Delta 2991 turn left heading 270",
			aircraft: map[string]Aircraft{
				"Delta 2991":    {Callsign: "DAL2991", State: "arrival"},
				"Endeavor 2991": {Callsign: "EDV2991", State: "arrival"},
			},
			expected: "DAL2991 L270",
		},
		{
			name:       "garbage word between airline and flight number",
			transcript: "JetBlue leaf thirteen cleared ILS runway four right approach",
			aircraft: map[string]Aircraft{
				"JetBlue eight 13": {Callsign: "JBU813", State: "arrival",
					CandidateApproaches: map[string]string{"ILS Runway 4R": "I4R"},
					AssignedApproach:    "ILS Runway 4R"},
				"JetBlue 44 86": {Callsign: "JBU4486", State: "arrival",
					CandidateApproaches: map[string]string{"ILS Runway 4R": "I4R"},
					AssignedApproach:    "ILS Runway 4R"},
			},
			expected: "JBU813 CI4R",
		},
		{
			name:       "exact callsign ignores digits later in the transmission",
			transcript: "American three thirteen contact miami center one three two point two",
			aircraft: map[string]Aircraft{
				"American three 13": {Callsign: "AAL313", State: "overflight"},
				"American 31 92":    {Callsign: "AAL3192", State: "overflight"},
			},
			expected: "AAL313 FC",
		},
		{
			name:       "exact callsign with several aircraft matching the trailing digit",
			transcript: "American three thirteen contact miami center one three two point two",
			aircraft: map[string]Aircraft{
				"American three 13": {Callsign: "AAL313", State: "overflight"},
				"American 31 92":    {Callsign: "AAL3192", State: "overflight"},
				"American 31 72":    {Callsign: "AAL3172", State: "overflight"},
			},
			expected: "AAL313 FC",
		},
		{
			name:       "group form hundreds are part of the flight number",
			transcript: "united eleven hundred climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"United 11 hundred": {Callsign: "UAL1100", Altitude: 5000, State: "departure"},
				"United 11":         {Callsign: "UAL11", Altitude: 5000, State: "departure"},
			},
			expected: "UAL1100 C100",
		},
		{
			name:       "two-digit group before hundred",
			transcript: "united twenty five hundred climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"United 25 hundred": {Callsign: "UAL2500", Altitude: 5000, State: "departure"},
				"United 25":         {Callsign: "UAL25", Altitude: 5000, State: "departure"},
			},
			expected: "UAL2500 C100",
		},
		{
			name:       "flight number without hundred stays short",
			transcript: "united eleven climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"United 11 hundred": {Callsign: "UAL1100", Altitude: 5000, State: "departure"},
				"United 11":         {Callsign: "UAL11", Altitude: 5000, State: "departure"},
			},
			expected: "UAL11 C100",
		},
		{
			name:       "registration with no digits",
			transcript: "Charlie Golf Alpha Bravo Charlie climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"charlie golf alpha brahvo charlie": {Callsign: "CGABC", Altitude: 5000, State: "overflight"},
				"november one two alpha brahvo":     {Callsign: "N12AB", Altitude: 5000, State: "overflight"},
			},
			expected: "CGABC C100",
		},
		{
			name:       "registration with no digits shortened to its last letters",
			transcript: "alpha bravo charlie turn left heading two seven zero",
			aircraft: map[string]Aircraft{
				"charlie golf alpha brahvo charlie": {Callsign: "CGABC", Altitude: 5000, State: "overflight"},
				"november one two alpha brahvo":     {Callsign: "N12AB", Altitude: 5000, State: "overflight"},
			},
			expected: "CGABC L270",
		},
		{
			name:       "N-number beside a registration with no digits",
			transcript: "November one two alpha bravo climb and maintain one zero thousand",
			aircraft: map[string]Aircraft{
				"charlie golf alpha brahvo charlie": {Callsign: "CGABC", Altitude: 5000, State: "overflight"},
				"november one two alpha brahvo":     {Callsign: "N12AB", Altitude: 5000, State: "overflight"},
			},
			expected: "N12AB C100",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestHeadingVsDegreesDisambiguation(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "turn left 100 is heading not degrees",
			transcript: "Delta 123 turn left 100",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival"},
			},
			expected: "DAL123 L100",
		},
		{
			name:       "turn 30 left is degrees turn",
			transcript: "Delta 123 turn 30 left",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival"},
			},
			expected: "DAL123 T30L",
		},
		{
			name:       "turn left 30 degrees is degrees turn",
			transcript: "Delta 123 turn left 30 degrees",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival"},
			},
			expected: "DAL123 T30L",
		},
		{
			name:       "turn 20 degrees right is degrees turn",
			transcript: "Delta 123 turn 20 degrees right",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival"},
			},
			expected: "DAL123 T20R",
		},
		{
			name:       "turn right 45 degrees is degrees turn",
			transcript: "Delta 123 turn right 45 degrees",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival"},
			},
			expected: "DAL123 T45R",
		},
		{
			name:       "turn left heading 100 is heading",
			transcript: "Delta 123 turn left heading 100",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival"},
			},
			expected: "DAL123 L100",
		},
		{
			name:       "turn right 200 is heading not degrees",
			transcript: "Delta 123 turn right 200",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival"},
			},
			expected: "DAL123 R200",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestSTTErrorRecovery(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "phonetic numbers in callsign",
			transcript: "American fife niner tree six descended and maintained 8000",
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936", Altitude: 12000, State: "arrival"},
			},
			expected: "AAL5936 D80",
		},
		{
			name:       "garbage word at start of transcript",
			transcript: "Lass China Southern 940 heavy fly heading 180",
			aircraft: map[string]Aircraft{
				"China Southern 940 heavy": {Callsign: "CSN940", State: "arrival"},
			},
			expected: "CSN940 H180",
		},
		{
			name:       "fight instead of flight (STT error)",
			transcript: "American 49 maintain fight level two one zero",
			aircraft: map[string]Aircraft{
				"American 49": {Callsign: "AAL49", Altitude: 25000, State: "overflight"},
			},
			expected: "AAL49 A210",
		},
		{
			name:       "climin instead of climb and (STT error)",
			transcript: "November 355UC proceed direct Forpe climin maintain flight level two one zero",
			aircraft: map[string]Aircraft{
				"November 355UC": {Callsign: "N355UC", Altitude: 15000, State: "overflight", Fixes: map[string]string{"Forpe": "FORPE"}},
			},
			expected: "N355UC DFORPE C210",
		},
		{
			name:       "clementine instead of climb and maintain (STT error)",
			transcript: "November 355UC Clementine 10000",
			aircraft: map[string]Aircraft{
				"November 355UC": {Callsign: "N355UC", Altitude: 5000, State: "departure"},
			},
			expected: "N355UC C100",
		},
		{
			// "niner" garbles the same way outside a flight level, where
			// the confusion entry is the only thing that recovers it.
			name:       "minor instead of niner in a heading (STT error)",
			transcript: "Frontier 5165 turn right heading two minor zero",
			aircraft: map[string]Aircraft{
				"Frontier 5165": {Callsign: "FFT5165", Altitude: 15000, State: "overflight"},
			},
			expected: "FFT5165 R290",
		},
		{
			name:       "con instead of climb (STT error)",
			transcript: "Frontier 5165 con and maintain flight level two one zero",
			aircraft: map[string]Aircraft{
				"Frontier 5165": {Callsign: "FFT5165", Altitude: 15000, State: "overflight"},
			},
			expected: "FFT5165 C210",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestDisregardHandling(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "disregard cancels previous",
			transcript: "American 100 turn left no disregard turn right heading two seven zero",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "AAL100 R270",
		},
		// Correction with command type preservation tests
		{
			name:       "correction preserves heading context",
			transcript: "American 100 fly heading two seven zero correction two niner zero join localizer",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "AAL100 H290 I",
		},
		{
			name:       "correction preserves speed context",
			transcript: "American 100 reduce speed to two one zero correction one niner zero then descend and maintain four thousand",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival", Altitude: 5000},
			},
			expected: "AAL100 S190 TD40",
		},
		{
			name:       "correction preserves altitude context",
			transcript: "American 100 descend and maintain five thousand correction four thousand speed two one zero",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival", Altitude: 6000},
			},
			expected: "AAL100 D40 S210",
		},
		{
			name:       "correction with turn left keeps the turn direction",
			transcript: "American 100 turn left heading one eight zero correction two zero zero speed one eight zero",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "AAL100 L200 S180",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestEdgeCases(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "empty transcript",
			transcript: "",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "",
		},
		{
			name:       "no callsign match",
			transcript: "unintelligible static noise",
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100", State: "arrival"},
			},
			expected: "",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// Test position identification detection
func TestPositionIdentification(t *testing.T) {
	tests := []struct {
		name             string
		transcript       string
		aircraft         map[string]Aircraft
		radioName        string
		expected         string
		expectPositionID bool
	}{
		{
			name:       "new york departure exact match",
			transcript: "Encore 208 New York departure",
			aircraft: map[string]Aircraft{
				"Encore 208": {Callsign: "WEN208", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "new york approach when radio is departure (interchangeable)",
			transcript: "Encore 208 New York approach",
			aircraft: map[string]Aircraft{
				"Encore 208": {Callsign: "WEN208", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "position ID with radar contact suffix",
			transcript: "Delta 100 New York departure radar contact",
			aircraft: map[string]Aircraft{
				"Delta 100": {Callsign: "DAL100", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "fuzzy facility match",
			transcript: "American 5936 neww york departure",
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "no position ID - actual command",
			transcript: "Encore 208 climb and maintain 8000",
			aircraft: map[string]Aircraft{
				"Encore 208": {Callsign: "WEN208", State: "departure"},
			},
			radioName:        "New York Departure",
			expected:         "WEN208 C80",
			expectPositionID: false,
		},
		{
			name:       "position ID without radio name",
			transcript: "Encore 208 New York departure",
			aircraft: map[string]Aircraft{
				"Encore 208": {Callsign: "WEN208", State: "departure"},
			},
			radioName:        "", // No radio name - still detect position ID
			expected:         "",
			expectPositionID: true,
		},
		{
			name:       "radar contact in middle with commands after",
			transcript: "JetBlue 2655 New York departure radar contact direct BETTE",
			aircraft: map[string]Aircraft{
				"JetBlue 2655": {Callsign: "JBU2655", State: "departure", Fixes: map[string]string{"Betty": "BETTE"}},
			},
			radioName:        "New York Departure",
			expected:         "JBU2655 DBETTE",
			expectPositionID: false,
		},
		{
			name:       "position ID prefix followed by direct and climb commands",
			transcript: "JetBlue 25 New York departure proceed direct Wavy climb and maintain 12000",
			aircraft: map[string]Aircraft{
				"JetBlue 25": {Callsign: "JBU25", State: "departure", Fixes: map[string]string{"Wavey": "WAVEY"}},
			},
			radioName:        "New York Approach",
			expected:         "JBU25 DWAVEY C120",
			expectPositionID: false,
		},
		{
			name:       "roger only - no command",
			transcript: "Delta 88 roger",
			aircraft: map[string]Aircraft{
				"Delta 88": {Callsign: "DAL88", Altitude: 3000, State: "departure"},
			},
			radioName: "New York Departure",
			expected:  "",
		},
		{
			name:       "roger followed by command",
			transcript: "Delta 88 roger climb and maintain niner thousand",
			aircraft: map[string]Aircraft{
				"Delta 88": {Callsign: "DAL88", Altitude: 3000, State: "departure"},
			},
			radioName: "New York Departure",
			expected:  "DAL88 C90",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, tt.radioName)
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// Unit tests for individual components

// Benchmark for performance verification

func BenchmarkDecodeTranscript(b *testing.B) {
	provider := NewTranscriber(nil)
	aircraft := map[string]Aircraft{
		"American 5936": {
			Callsign: "AAL5936",
			Altitude: 12000,
			State:    "arrival",
			Fixes: map[string]string{
				"deer park": "DPK",
				"jenny":     "JENNY",
			},
		},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		provider.DecodeTranscript(aircraft, "American 5936 descend and maintain 8000", "")
	}
}

func BenchmarkDecodeTranscriptComplex(b *testing.B) {
	provider := NewTranscriber(nil)
	aircraft := map[string]Aircraft{
		"JetBlue 789": {
			Callsign: "JBU789",
			Altitude: 15000,
			State:    "arrival",
		},
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		provider.DecodeTranscript(aircraft, "JetBlue 789 reduce speed to two five zero then descend and maintain one zero thousand", "")
	}
}

// =============================================================================
// Unit Tests for commands.go
// =============================================================================

func TestVisualApproachSTTPatterns(t *testing.T) {
	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
	}{
		{
			name: "cleared visual approach produces CVA",
			tokens: []Token{
				{Text: "cleared", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "13", Type: TokenNumber, Value: 13},
				{Text: "left", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway one three left":          "13L",
					"visual approach runway one three left": "13L",
					"visual one three left":                 "13L",
				},
			},
			expected: []string{"CVA13L"},
		},
		{
			name: "cleared visual without runway keyword",
			tokens: []Token{
				{Text: "cleared", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "26", Type: TokenNumber, Value: 26},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway two six":          "26",
					"visual approach runway two six": "26",
					"visual two six":                 "26",
				},
			},
			expected: []string{"CVA26"},
		},
		{
			name: "expect visual approach produces EVA not charted visual",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "22", Type: TokenNumber, Value: 22},
				{Text: "left", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateApproaches: map[string]string{
					"Visual belmont Runway 22L": "VB2L", // charted visual — should NOT match
					"ILS Runway 22L":            "I22L",
				},
				CandidateVisualApproaches: map[string]string{
					"visual runway two two left":          "22L",
					"visual approach runway two two left": "22L",
					"visual two two left":                 "22L",
				},
			},
			expected: []string{"EVA22L"},
		},
		{
			name: "expect visual approach without left/right",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "31", Type: TokenNumber, Value: 31},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway three one":          "31",
					"visual approach runway three one": "31",
					"visual three one":                 "31",
				},
			},
			expected: []string{"EVA31"},
		},
		{
			name: "vectors visual approach produces EVA",
			tokens: []Token{
				{Text: "vectors", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "31", Type: TokenNumber, Value: 31},
				{Text: "right", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway three one right":          "31R",
					"visual approach runway three one right": "31R",
					"visual three one right":                 "31R",
				},
			},
			expected: []string{"EVA31R"},
		},
		{
			name: "vectors for the visual approach",
			tokens: []Token{
				{Text: "vectors", Type: TokenWord},
				{Text: "for", Type: TokenWord},
				{Text: "the", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "4", Type: TokenNumber, Value: 4},
				{Text: "right", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway four right":          "4R",
					"visual approach runway four right": "4R",
					"visual four right":                 "4R",
				},
			},
			expected: []string{"EVA4R"},
		},
		{
			name: "visual approach rejects inactive runway",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "31", Type: TokenNumber, Value: 31},
				{Text: "right", Type: TokenWord},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway two two left":          "22L",
					"visual approach runway two two left": "22L",
					"visual two two left":                 "22L",
				},
			},
			expected: []string{"SAYAGAIN/APPROACH"},
		},
		{
			name: "visual approach LAHSO",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "approach", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "22", Type: TokenNumber, Value: 22},
				{Text: "left", Type: TokenWord},
				{Text: "land", Type: TokenWord},
				{Text: "hold", Type: TokenWord},
				{Text: "short", Type: TokenWord},
				{Text: "26", Type: TokenNumber, Value: 26},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateVisualApproaches: map[string]string{
					"visual runway two two left":          "22L",
					"visual approach runway two two left": "22L",
					"visual two two left":                 "22L",
				},
				LAHSORunways: []string{"26"},
			},
			expected: []string{"EVA22L/LAHSO26"},
		},
		{
			// "expect Mount Vernon visual runway one" — the charted visual
			// approach name precedes "visual", so this must match the
			// charted-visual code (MTV) via the {approach} parser, not be
			// stolen by the priority-17 {visual_approach} pattern.
			name: "expect named charted visual emits charted code",
			tokens: []Token{
				{Text: "expect", Type: TokenWord},
				{Text: "Mount", Type: TokenWord},
				{Text: "Vernon", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "1", Type: TokenNumber, Value: 1},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateApproaches: map[string]string{
					"Mount Vernon Visual Runway 1": "MTV",
				},
				CandidateVisualApproaches: map[string]string{
					"visual runway one":          "1",
					"visual approach runway one": "1",
					"visual one":                 "1",
				},
			},
			expected: []string{"EMTV"},
		},
		{
			name: "cleared named charted visual emits charted code",
			tokens: []Token{
				{Text: "cleared", Type: TokenWord},
				{Text: "Mount", Type: TokenWord},
				{Text: "Vernon", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "1", Type: TokenNumber, Value: 1},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateApproaches: map[string]string{
					"Mount Vernon Visual Runway 1": "MTV",
				},
				CandidateVisualApproaches: map[string]string{
					"visual runway one":          "1",
					"visual approach runway one": "1",
					"visual one":                 "1",
				},
			},
			expected: []string{"CMTV"},
		},
		{
			name: "vectors named charted visual emits charted code",
			tokens: []Token{
				{Text: "vectors", Type: TokenWord},
				{Text: "Mount", Type: TokenWord},
				{Text: "Vernon", Type: TokenWord},
				{Text: "visual", Type: TokenWord},
				{Text: "runway", Type: TokenWord},
				{Text: "1", Type: TokenNumber, Value: 1},
			},
			ac: Aircraft{
				State: "arrival",
				CandidateApproaches: map[string]string{
					"Mount Vernon Visual Runway 1": "MTV",
				},
				CandidateVisualApproaches: map[string]string{
					"visual runway one":          "1",
					"visual approach runway one": "1",
					"visual one":                 "1",
				},
			},
			expected: []string{"EMTV"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands, _ := ParseCommands(tt.tokens, tt.ac)
			if len(commands) != len(tt.expected) {
				t.Errorf("ParseCommands() got %v, want %v", commands, tt.expected)
				return
			}
			for i := range commands {
				if commands[i] != tt.expected[i] {
					t.Errorf("ParseCommands()[%d] = %q, want %q", i, commands[i], tt.expected[i])
				}
			}
		})
	}
}

func TestAirportAdvisorySTTPatterns(t *testing.T) {
	provider := NewTranscriber(nil)

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "basic airport advisory",
			transcript: "American 123 airport twelve o'clock eight miles",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP/12/8",
		},
		{
			name:       "field advisory",
			transcript: "American 123 field eleven o'clock six miles",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP/11/6",
		},
		{
			name:       "natural airport advisory",
			transcript: "American 123 the airport is at your eleven o'clock eight miles",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP/11/8",
		},
		{
			name:       "airport name before o'clock position",
			transcript: "American 123 kennedy at your eleven o'clock eight miles",
			aircraft: map[string]Aircraft{
				"American 123": {
					Callsign: "AAL123",
					State:    "arrival",
					Altitude: 5000,
					Fixes:    map[string]string{"kennedy": "KJFK"},
				},
			},
			expected: "AAL123 AP/11/8",
		},
		{
			name:       "do you have the field in sight",
			transcript: "American 123 do you have the field in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "do you have the airport in sight",
			transcript: "American 123 do you have the airport in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "you have the field in sight (do garbled)",
			transcript: "American 123 you have the field in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "do you have the field (no in sight suffix)",
			transcript: "American 123 do you have the field",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "do you have the airport (no in sight suffix)",
			transcript: "American 123 do you have the airport",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "report the field in sight",
			transcript: "American 123 report the field in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "do you have the airport by name",
			transcript: "American 123 do you have kennedy in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000,
					Fixes: map[string]string{"kennedy": "KJFK"}},
			},
			expected: "AAL123 AP",
		},
		{
			name:       "report the airport by name in sight",
			transcript: "American 123 report kennedy in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000,
					Fixes: map[string]string{"kennedy": "KJFK"}},
			},
			expected: "AAL123 AP",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestReportingPointSTTPatterns(t *testing.T) {
	provider := NewTranscriber(nil)

	expecting := map[string]Aircraft{
		"American 123": {
			Callsign: "AAL123",
			State:    "arrival",
			Altitude: 5000,
			Fixes:    map[string]string{"kennedy": "KJFK", "san francisco": "KSFO"},
			ReportingPoints: map[string]string{
				"dumbarton":        "BRIDGE",
				"bridge":           "BRIDGE",
				"dumbarton bridge": "BRIDGE",
				"stadium":          "STADIUM",
				"san mateo bridge": "SMBRIDGE",
			},
		},
	}

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "reporting point advisory",
			transcript: "American 123 the dumbarton bridge is at your three o'clock three miles report in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/3/3/BRIDGE",
		},
		{
			name:       "short name",
			transcript: "American 123 the bridge is at your two o'clock five miles",
			aircraft:   expecting,
			expected:   "AAL123 RP/2/5/BRIDGE",
		},
		{
			name:       "garbled name",
			transcript: "American 123 the dumb barton bridge is at your three o'clock three miles report in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/3/3/BRIDGE",
		},
		{
			name:       "name restated in the report request",
			transcript: "American 123 dumbarton bridge three o'clock three miles report the bridge in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/3/3/BRIDGE",
		},
		{
			name:       "report in sight",
			transcript: "American 123 report the bridge in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/BRIDGE",
		},
		{
			name:       "in sight inquiry",
			transcript: "American 123 do you have the dumbarton bridge in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/BRIDGE",
		},
		{
			name:       "report another landmark in sight",
			transcript: "American 123 report the stadium in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/STADIUM",
		},
		{
			name:       "another landmark inquiry",
			transcript: "American 123 do you have the stadium in sight",
			aircraft:   expecting,
			expected:   "AAL123 RP/STADIUM",
		},
		{
			name:       "airport advisory while expecting a charted visual",
			transcript: "American 123 the airport is at your eleven o'clock eight miles",
			aircraft:   expecting,
			expected:   "AAL123 AP/11/8",
		},
		{
			name:       "named airport while expecting a charted visual",
			transcript: "American 123 kennedy at your eleven o'clock eight miles",
			aircraft:   expecting,
			expected:   "AAL123 AP/11/8",
		},
		{
			name:       "report the field in sight while expecting a charted visual",
			transcript: "American 123 report the field in sight",
			aircraft:   expecting,
			expected:   "AAL123 AP",
		},
		{
			// An exact airport name beats a landmark whose name resembles it.
			name:       "airport named like a landmark",
			transcript: "American 123 San Francisco at your eleven o'clock eight miles",
			aircraft:   expecting,
			expected:   "AAL123 AP/11/8",
		},
		{
			name:       "airport named like a landmark inquiry",
			transcript: "American 123 do you have San Francisco in sight",
			aircraft:   expecting,
			expected:   "AAL123 AP",
		},
		{
			name:       "report airport named like a landmark in sight",
			transcript: "American 123 report San Francisco in sight",
			aircraft:   expecting,
			expected:   "AAL123 AP",
		},
		{
			name:       "landmark named like an airport",
			transcript: "American 123 the San Mateo bridge is at your eleven o'clock eight miles",
			aircraft:   expecting,
			expected:   "AAL123 RP/11/8/SMBRIDGE",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}

	// Without an expected charted visual, there's nothing to call. Nor is a
	// landmark taken for the airport: "at" once matched the fix EDDYY
	// ("Eddie") in the named-airport pattern.
	notExpecting := map[string]Aircraft{
		"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000,
			Fixes: map[string]string{"eddie": "EDDYY"}},
	}
	for _, transcript := range []string{
		"American 123 the dumbarton bridge is at your three o'clock three miles report in sight",
		"American 123 cement plant is at your eleven o'clock seven miles report in sight",
		"American 123 report the bridge in sight",
	} {
		if result, err := provider.DecodeTranscript(notExpecting, transcript, ""); err != nil ||
			strings.Contains(result, "RP") || strings.Contains(result, "AP") {
			t.Errorf("%q: got %q (err %v), want no RP or AP command", transcript, result, err)
		}
	}
}

// The names of the reporting points on an aircraft's track are what the
// {reporting_point} slot matches, lowercased as transcripts are; each gives
// the point's identifier for the RP command.
func TestBuildAircraftContextReportingPoints(t *testing.T) {
	state := &sim.UserState{}
	state.CurrentConsolidation = map[sim.TCW]*sim.TCPConsolidation{"TEST": {PrimaryTCP: "TEST"}}
	state.Tracks = map[av.ADSBCallsign]*sim.Track{
		"AAL123": {
			RadarTrack:          av.RadarTrack{ADSBCallsign: "AAL123"},
			ControllerFrequency: "TEST",
			ReportingPoints: []av.ReportingPoint{
				{Id: "BRIDGE", Names: []string{"Dumbarton bridge", "bridge"}},
				{Id: "STADIUM", Names: []string{"stadium"}},
			},
		},
	}

	ctx := NewTranscriber(nil).BuildAircraftContext(state, "TEST")
	want := map[string]string{
		"dumbarton bridge": "BRIDGE",
		"bridge":           "BRIDGE",
		"stadium":          "STADIUM",
	}
	if len(ctx) == 0 {
		t.Fatal("empty aircraft context")
	}
	for spoken, ac := range ctx {
		if !maps.Equal(ac.ReportingPoints, want) {
			t.Errorf("%s: reporting points %v, want %v", spoken, ac.ReportingPoints, want)
		}
	}
}

func TestTrafficInSightSTTPatterns(t *testing.T) {
	provider := NewTranscriber(nil)

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "do you have the traffic",
			transcript: "American 123 do you have the traffic",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC",
		},
		{
			name:       "do you have the traffic in sight",
			transcript: "American 123 do you have the traffic in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC",
		},
		{
			name:       "you have the traffic in sight (do garbled)",
			transcript: "American 123 you have the traffic in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC",
		},
		{
			name:       "report traffic in sight",
			transcript: "American 123 report traffic in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC",
		},
		{
			name:       "report the traffic in sight",
			transcript: "American 123 report the traffic in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC",
		},
		{
			name:       "report traffic and field in sight",
			transcript: "American 123 report traffic and field in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC AP",
		},
		{
			name:       "report the traffic and the airport in sight",
			transcript: "American 123 report the traffic and the airport in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC AP",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTrafficAdvisorySTTPatterns(t *testing.T) {
	provider := NewTranscriber(nil)

	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "relative altitude below",
			transcript: "American 123 traffic ten o'clock four miles southbound one thousand feet below you",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/10/4/-10",
		},
		{
			name:       "relative altitude above",
			transcript: "American 123 traffic two o'clock six miles a Boeing seven thirty seven two thousand feet above you",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/2/6/+20",
		},
		{
			name:       "type number then altitude in group form",
			transcript: "Frontier Flight 12 30 traffic one o'clock seven miles northeast bound citation five fifty one zero thousand",
			aircraft: map[string]Aircraft{
				"Frontier 1230": {Callsign: "FFT1230", State: "arrival", Altitude: 11000},
			},
			expected: "FFT1230 TRAFFIC/1/7/100",
		},
		{
			name:       "regional jet type in hundreds is not an altitude",
			transcript: "Frontier 1230 traffic one o'clock seven miles northeast bound a CRJ nine hundred one zero thousand",
			aircraft: map[string]Aircraft{
				"Frontier 1230": {Callsign: "FFT1230", State: "arrival", Altitude: 11000},
			},
			expected: "FFT1230 TRAFFIC/1/7/100",
		},
		{
			name:       "regional jet type alone leaves altitude unknown",
			transcript: "Frontier 1230 traffic one o'clock seven miles northeast bound a CRJ nine hundred",
			aircraft: map[string]Aircraft{
				"Frontier 1230": {Callsign: "FFT1230", State: "arrival", Altitude: 11000},
			},
			expected: "FFT1230 TRAFFIC/1/7/UNK",
		},
		{
			name:       "type in hundreds before an altitude in hundreds",
			transcript: "Frontier 1230 traffic one o'clock seven miles a citation five hundred one zero thousand",
			aircraft: map[string]Aircraft{
				"Frontier 1230": {Callsign: "FFT1230", State: "arrival", Altitude: 11000},
			},
			expected: "FFT1230 TRAFFIC/1/7/100",
		},
		{
			name:       "piston type number does not run into the altitude",
			transcript: "Frontier 1230 traffic one o'clock seven miles a Cessna one seventy two four thousand five hundred",
			aircraft: map[string]Aircraft{
				"Frontier 1230": {Callsign: "FFT1230", State: "arrival", Altitude: 11000},
			},
			expected: "FFT1230 TRAFFIC/1/7/45",
		},
		{
			name:       "hundreds that run into thousands are an altitude",
			transcript: "Frontier 1230 traffic one o'clock seven miles a CRJ two hundred six thousand",
			aircraft: map[string]Aircraft{
				"Frontier 1230": {Callsign: "FFT1230", State: "arrival", Altitude: 11000},
			},
			expected: "FFT1230 TRAFFIC/1/7/60",
		},
		{
			name:       "hundreds after at are an altitude",
			transcript: "Frontier 1230 traffic one o'clock seven miles a helicopter at five hundred",
			aircraft: map[string]Aircraft{
				"Frontier 1230": {Callsign: "FFT1230", State: "arrival", Altitude: 11000},
			},
			expected: "FFT1230 TRAFFIC/1/7/5",
		},
		{
			name:       "relative altitude in hundreds",
			transcript: "American 123 traffic twelve o'clock three miles five hundred feet below you",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/12/3/-5",
		},
		{
			name:       "relative altitude without you",
			transcript: "American 123 traffic one o'clock five miles one thousand five hundred feet above",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/1/5/+15",
		},
		{
			name:       "relative altitude then report in sight",
			transcript: "American 123 traffic nine o'clock two miles one thousand feet above you report it in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/9/2/+10",
		},
		{
			name:       "follow traffic with position",
			transcript: "American 123 follow the Boeing seven thirty seven twelve o'clock five miles",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/12/5/UNK",
		},
		{
			name:       "follow traffic with position and altitude",
			transcript: "American 123 follow the Airbus twelve o'clock four miles three thousand",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/12/4/30",
		},
		{
			name:       "and before the distance",
			transcript: "American 123 traffic eleven o'clock and seven miles a vfr three thousand eight hundred",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/11/7/38",
		},
		{
			name:       "where the traffic is descending to",
			transcript: "American 123 traffic twelve o'clock six miles a seven three seven at four thousand two hundred descending to three thousand",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/12/6/42",
		},
		{
			name:       "altitude in hundreds",
			transcript: "American 123 traffic twelve o'clock seven miles southbound thirteen hundred feet",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/12/7/13",
		},
		{
			name:       "the number of a type before hundreds",
			transcript: "American 123 traffic twelve o'clock four miles northbound heavy eight three hundred one thousand eight hundred",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/12/4/18",
		},
		{
			name:       "traffic no factor",
			transcript: "American 123 you'll be climbing above that traffic there'll be no factor",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/NOMORE",
		},
		{
			name:       "landing the parallel before position",
			transcript: "American 123 traffic landing the parallel your ten o'clock two miles a seven thirty seven three thousand",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/10/2/30",
		},
		{
			name:       "landing the parallel after distance",
			transcript: "American 123 traffic your ten o'clock two miles landing the parallel a seven thirty seven three thousand",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/10/2/30",
		},
		{
			name:       "other traffic maintains visual separation",
			transcript: "American 123 traffic your ten o'clock two miles a seven thirty seven three thousand they have you in sight and will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
		{
			name:       "landing the parallel with other traffic maintaining visual",
			transcript: "American 123 traffic landing the parallel your ten o'clock two miles a seven thirty seven three thousand they have you in sight and will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
		{
			name:       "other traffic maintains visual with dropped word",
			transcript: "American 123 traffic your ten o'clock two miles a seven thirty seven three thousand they have you in sight will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
		{
			name:       "other traffic maintains visual with misheard sight",
			transcript: "American 123 traffic your ten o'clock two miles a seven thirty seven three thousand they have you in site and will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
		{
			name:       "altitude unknown",
			transcript: "American 123 traffic at your three o'clock three miles altitude unknown",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/3/3/UNK",
		},
		{
			name:       "unknown altitude word order swap",
			transcript: "American 123 traffic twelve o'clock five miles unknown altitude",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/12/5/UNK",
		},
		{
			name:       "altitude unknown with report in sight",
			transcript: "American 123 traffic nine o'clock four miles altitude unknown report in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/9/4/UNK",
		},
		{
			name:       "altitude unknown with vissep",
			transcript: "American 123 traffic at your two o'clock six miles altitude unknown they have you in sight and will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
		{
			name:       "landing the parallel altitude unknown",
			transcript: "American 123 traffic landing the parallel ten o'clock three miles altitude unknown",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/10/3/UNK",
		},
		{
			// "unknown altitude" here spans "type unknown" and "altitude
			// indicates"; the altitude is known.
			name:       "type unknown altitude indicates",
			transcript: "United 13 zero niner traffic one o'clock three miles  southbound type unknown altitude indicates one thousand four hundred",
			aircraft: map[string]Aircraft{
				"United 1309": {Callsign: "UAL1309", State: "arrival", Altitude: 5000},
			},
			expected: "UAL1309 TRAFFIC/1/3/14",
		},
		{
			name:       "typo known altitude indicates",
			transcript: "United Twenty Six Zero Seven maintain two one zero knots traffic one o'clock three miles northeastbound typo known altitude indicates  eight thousand one hundred",
			aircraft: map[string]Aircraft{
				"United 2607": {Callsign: "UAL2607", State: "arrival", Altitude: 5000},
			},
			expected: "UAL2607 S210 TRAFFIC/1/3/81",
		},
		{
			name:       "type unknown altitude unknown",
			transcript: "United 13 zero niner traffic one o'clock three miles southbound type unknown altitude unknown report in sight",
			aircraft: map[string]Aircraft{
				"United 1309": {Callsign: "UAL1309", State: "arrival", Altitude: 5000},
			},
			expected: "UAL1309 TRAFFIC/1/3/UNK",
		},
		{
			name:       "type unknown altitude without indicates",
			transcript: "United 13 zero niner traffic one o'clock three miles southbound type unknown altitude one thousand four hundred",
			aircraft: map[string]Aircraft{
				"United 1309": {Callsign: "UAL1309", State: "arrival", Altitude: 5000},
			},
			expected: "UAL1309 TRAFFIC/1/3/14",
		},
		{
			name:       "garbled type unknown altitude indicates",
			transcript: "United 13 zero niner traffic one o'clock three miles southbound tight unknown altitude indicates one thousand four hundred",
			aircraft: map[string]Aircraft{
				"United 1309": {Callsign: "UAL1309", State: "arrival", Altitude: 5000},
			},
			expected: "UAL1309 TRAFFIC/1/3/14",
		},
		{
			// "landing the parallel runway" with no altitude given
			name:       "parallel runway no altitude",
			transcript: "American 123 traffic one o'clock five miles north eastbound a seven thirty seven landing the parallel runway report traffic in sight",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/1/5/UNK",
		},
		{
			// "has you in sight" instead of "they have you in sight",
			// plus "landing parallel runway" and no altitude.
			name:       "parallel runway has you in sight",
			transcript: "American 123 traffic nine o'clock three miles a Cessna four oh two landing parallel runway has you in sight and will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
		{
			// "has you in sight" after a full o'clock/miles/type/altitude call.
			name:       "has you in sight after altitude",
			transcript: "American 123 traffic ten o'clock two miles a seven thirty seven three thousand has you in sight and will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
		{
			// Descriptor-position advisory ("off your left"), no o'clock,
			// no miles, no altitude. The pilot doesn't need a position
			// since they don't look for the traffic.
			name:       "descriptor position off your left visual sep",
			transcript: "American 123 traffic off your left landing the parallel a twin Cessna has you in sight and will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
		{
			// Same shape, "from the north" descriptor.
			name:       "descriptor position from the north visual sep",
			transcript: "American 123 traffic from the north landing the parallel a twin Cessna has you in sight and will maintain visual separation",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
			},
			expected: "AAL123 TRAFFIC/INSIGHT",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestCautionWakeTurbulenceSTTPatterns(t *testing.T) {
	provider := NewTranscriber(nil)

	tests := []struct {
		name       string
		transcript string
		expected   string
	}{
		{
			name:       "wake advisory only",
			transcript: "American 123 caution wake turbulence following a heavy triple seven",
			expected:   "AAL123 CWT",
		},
		{
			name:       "wake advisory followed by altitude",
			transcript: "American 123 caution wake turbulence following a heavy triple seven descend and maintain two thousand",
			expected:   "AAL123 CWT D20",
		},
		{
			name:       "wake advisory followed by heading",
			transcript: "American 123 caution wake turbulence following an Airbus A320 turn left heading two seven zero",
			expected:   "AAL123 CWT L270",
		},
		{
			name:       "garbled following aircraft type still produces wake advisory",
			transcript: "American 123 caution wake turbulence following a seven seventy seven descend and maintain two thousand",
			expected:   "AAL123 CWT D20",
		},
	}

	aircraft := map[string]Aircraft{
		"American 123": {Callsign: "AAL123", State: "arrival", Altitude: 5000},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// =============================================================================
// Unit Tests for validate.go
// =============================================================================

// =============================================================================
// Unit Tests for callsign.go
// =============================================================================

// TestDecodeCommandsForCallsign tests decoding commands when callsign is already known.
// This is used when controller repeats a command without callsign after an AGAIN response.
func TestDecodeCommandsForCallsign(t *testing.T) {
	// Helper to create aircraft map with both telephony and ICAO callsign keys
	// (matching what BuildAircraftContext does)
	makeAircraftMap := func(telephony string, ac Aircraft) map[string]Aircraft {
		return map[string]Aircraft{
			telephony:   ac,
			ac.Callsign: ac,
		}
	}

	tests := []struct {
		name       string
		transcript string
		callsign   string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "simple altitude command",
			transcript: "descend and maintain 8000",
			callsign:   "AAL5936",
			aircraft:   makeAircraftMap("American 5936", Aircraft{Callsign: "AAL5936", Altitude: 12000, State: "arrival"}),
			expected:   "D80",
		},
		{
			name:       "heading command",
			transcript: "turn left heading two seven zero",
			callsign:   "UAL452",
			aircraft:   makeAircraftMap("United 452", Aircraft{Callsign: "UAL452", Altitude: 10000, State: "arrival"}),
			expected:   "L270",
		},
		{
			name:       "speed command",
			transcript: "reduce speed to two five zero",
			callsign:   "DAL88",
			aircraft:   makeAircraftMap("Delta 88", Aircraft{Callsign: "DAL88", Altitude: 10000, State: "arrival"}),
			expected:   "S250",
		},
		{
			name:       "multiple commands",
			transcript: "turn right heading one eight zero descend and maintain six thousand",
			callsign:   "SWA221",
			aircraft:   makeAircraftMap("Southwest 221", Aircraft{Callsign: "SWA221", Altitude: 10000, State: "arrival"}),
			expected:   "R180 D60",
		},
		{
			name:       "no valid commands returns AGAIN",
			transcript: "mumble garble nonsense",
			callsign:   "AAL5936",
			aircraft:   makeAircraftMap("American 5936", Aircraft{Callsign: "AAL5936", Altitude: 12000, State: "arrival"}),
			expected:   "AGAIN",
		},
		{
			name:       "empty transcript",
			transcript: "",
			callsign:   "AAL5936",
			aircraft:   makeAircraftMap("American 5936", Aircraft{Callsign: "AAL5936", Altitude: 12000, State: "arrival"}),
			expected:   "",
		},
		{
			name:       "callsign not in aircraft context",
			transcript: "descend and maintain 8000",
			callsign:   "UNKNOWN",
			aircraft:   makeAircraftMap("American 5936", Aircraft{Callsign: "AAL5936", Altitude: 12000, State: "arrival"}),
			expected:   "AGAIN",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeCommandsForCallsign(tt.aircraft, tt.transcript, tt.callsign)
			if err != nil {
				t.Errorf("DecodeCommandsForCallsign(%q, %q) error = %v",
					tt.transcript, tt.callsign, err)
				return
			}
			if result != tt.expected {
				t.Errorf("DecodeCommandsForCallsign(%q, %q) = %q, want %q",
					tt.transcript, tt.callsign, result, tt.expected)
			}
		})
	}
}

// =============================================================================
// JSON File Tests from tests/ directory
// =============================================================================

func TestSpelledFixNames(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "direct fix with thats spelling",
			transcript: "American 123 proceed direct Deer Park thats delta papa kilo",
			aircraft: map[string]Aircraft{
				"American 123": {
					Callsign: "AAL123",
					State:    "arrival",
					Fixes: map[string]string{
						"deer park": "DPK",
						"merit":     "MERIT",
					},
				},
			},
			expected: "AAL123 DDPK",
		},
		{
			name:       "direct fix with spelling no trigger word",
			transcript: "Delta 456 direct Cameron charlie alpha mike romeo november",
			aircraft: map[string]Aircraft{
				"Delta 456": {
					Callsign: "DAL456",
					State:    "arrival",
					Fixes: map[string]string{
						"cameron": "CAMRN",
						"merit":   "MERIT",
					},
				},
			},
			expected: "DAL456 DCAMRN",
		},
		{
			name:       "spelling corrects garbled fix name",
			transcript: "United 789 direct Cameroon thats charlie alpha mike romeo november",
			aircraft: map[string]Aircraft{
				"United 789": {
					Callsign: "UAL789",
					State:    "arrival",
					Fixes: map[string]string{
						"cameron": "CAMRN",
					},
				},
			},
			expected: "UAL789 DCAMRN",
		},
		{
			name:       "spelling with spelled trigger word",
			transcript: "Southwest 100 proceed direct carmel spelled charlie alpha romeo mike lima",
			aircraft: map[string]Aircraft{
				"Southwest 100": {
					Callsign: "SWA100",
					State:    "arrival",
					Fixes: map[string]string{
						"carmel": "CARML",
					},
				},
			},
			expected: "SWA100 DCARML",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestApproachFixInjection tests that when an aircraft is told to expect an approach,
// the fixes from that approach become available for subsequent commands.
func TestApproachFixInjection(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "expect approach then direct to approach fix",
			transcript: "Delta 123 expect I L S runway two two left direct rosly",
			aircraft: map[string]Aircraft{
				"Delta 123": {
					Callsign: "DAL123",
					State:    "arrival",
					Fixes:    map[string]string{}, // ROSLY not in aircraft's route
					CandidateApproaches: map[string]string{
						"ILS Runway 22L": "I22L",
					},
					ApproachFixes: map[string]map[string]string{
						"I22L": {
							"rosly": "ROSLY",
							"torby": "TORBY",
						},
					},
				},
			},
			expected: "DAL123 EI22L DROSLY",
		},
		{
			name:       "expect approach with LAHSO then direct to approach fix",
			transcript: "United 456 vectors ILS runway two eight center land hold short two two direct MERIT",
			aircraft: map[string]Aircraft{
				"United 456": {
					Callsign: "UAL456",
					State:    "arrival",
					Fixes:    map[string]string{}, // MERIT not in route
					CandidateApproaches: map[string]string{
						"ILS Runway 28C": "I28C",
					},
					ApproachFixes: map[string]map[string]string{
						"I28C": {
							"merit": "MERIT",
							"camrn": "CAMRN",
						},
					},
					LAHSORunways: []string{"22"},
				},
			},
			expected: "UAL456 EI28C/LAHSO22 DMERIT",
		},
		{
			name:       "approach fix does not override existing aircraft fix",
			transcript: "Southwest 789 expect RNAV runway three six direct merit",
			aircraft: map[string]Aircraft{
				"Southwest 789": {
					Callsign: "SWA789",
					State:    "arrival",
					Fixes: map[string]string{
						"merit": "MRIT1", // Aircraft already has MERIT in route (different code)
					},
					CandidateApproaches: map[string]string{
						"RNAV Runway 36": "R36",
					},
					ApproachFixes: map[string]map[string]string{
						"R36": {
							"merit": "MERIT", // Approach also has a fix spelled "merit"
						},
					},
				},
			},
			expected: "SWA789 ER36 DMRIT1", // Should use the original aircraft's fix, not the approach's
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestAssignedApproachPreference tests that when an aircraft has an assigned approach,
// approach clearances prefer matching that approach when the direction is ambiguous.
func TestAssignedApproachPreference(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "garbled direction prefers assigned approach",
			transcript: "JetBlue 1695 at Bunker cleared I L S runway one zero at approach",
			aircraft: map[string]Aircraft{
				"JetBlue 6095": {
					Callsign: "JBU6095",
					State:    "arrival",
					Fixes: map[string]string{
						"bunker": "BUNKR",
					},
					CandidateApproaches: map[string]string{
						"ILS Runway 10L": "I0L",
						"ILS Runway 10R": "I0R",
					},
					AssignedApproach: "ILS Runway 10R", // Expecting 10 Right
				},
			},
			expected: "JBU6095 ABUNKR/CI0R", // Should match 10R, not 10L
		},
		{
			name:       "explicit direction overrides assigned approach",
			transcript: "Delta 456 cleared ILS runway two eight left approach",
			aircraft: map[string]Aircraft{
				"Delta 456": {
					Callsign: "DAL456",
					State:    "arrival",
					CandidateApproaches: map[string]string{
						"ILS Runway 28L": "I28L",
						"ILS Runway 28C": "I28C",
						"ILS Runway 28R": "I28R",
					},
					AssignedApproach: "ILS Runway 28C", // Expected center, but pilot said left
				},
			},
			expected: "DAL456 CI28L", // Should match what was actually said (left)
		},
		{
			name:       "no assigned approach uses alphabetical tiebreaker",
			transcript: "United 789 cleared ILS runway three six approach",
			aircraft: map[string]Aircraft{
				"United 789": {
					Callsign: "UAL789",
					State:    "arrival",
					CandidateApproaches: map[string]string{
						"ILS Runway 36L": "I36L",
						"ILS Runway 36R": "I36R",
					},
					AssignedApproach: "", // No assigned approach
				},
			},
			expected: "UAL789 CI36L", // Alphabetically earlier (L < R)
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestApproachTypeNames checks that each kind of approach a scenario names
// is the one picked when the controller says its name, among the other
// approaches to its runway at the airport.
func TestApproachTypeNames(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		approaches map[string]string
		expected   string
	}{
		{
			name:       "LDA as one word",
			transcript: "Delta 123 HCF approach expect LDA runway two six left approach",
			approaches: map[string]string{"LDA Runway 26L": "L6L", "RNAV Runway 26L": "R6L"},
			expected:   "DAL123 EL6L",
		},
		{
			name:       "LDA clearance",
			transcript: "Delta 123 cleared LDA runway two six left approach",
			approaches: map[string]string{"LDA Runway 26L": "L6L", "RNAV Runway 26L": "R6L"},
			expected:   "DAL123 CL6L",
		},
		{
			name:       "LDA spelled out",
			transcript: "Delta 123 expect L D A runway two six left approach",
			approaches: map[string]string{"LDA Runway 26L": "L6L", "RNAV Runway 26L": "R6L"},
			expected:   "DAL123 EL6L",
		},
		{
			name:       "VOR is not the word for",
			transcript: "Delta 123 expect VOR runway one zero left approach",
			approaches: map[string]string{"VOR Runway 10L": "V0L", "ILS Runway 10L": "I0L", "RNAV Y Runway 10L": "RY0L"},
			expected:   "DAL123 EV0L",
		},
		{
			name:       "localizer rather than the ILS",
			transcript: "Delta 123 cleared localizer runway one approach",
			approaches: map[string]string{"Localizer Runway 1": "L1", "ILS Runway 1": "I1"},
			expected:   "DAL123 CL1",
		},
		{
			name:       "localizer variant",
			transcript: "Delta 123 expect localizer zulu runway two two approach",
			approaches: map[string]string{"Localizer Z Runway 22": "LZ22", "ILS Z Runway 22": "IZ22", "RNAV Y Runway 22": "RY22"},
			expected:   "DAL123 ELZ22",
		},
		{
			name:       "GLS spelled out",
			transcript: "Delta 123 expect G L S runway two eight right approach",
			approaches: map[string]string{"GLS Runway 28R": "G8R", "ILS Runway 28R": "I8R"},
			expected:   "DAL123 EG8R",
		},
		{
			name:       "GLS as one word",
			transcript: "Delta 123 expect GLS runway two eight right approach",
			approaches: map[string]string{"GLS Runway 28R": "G8R", "ILS Runway 28R": "I8R"},
			expected:   "DAL123 EG8R",
		},
		{
			name:       "RNP qualifier",
			transcript: "Delta 123 expect RNAV RNP runway four approach",
			approaches: map[string]string{"RNAV RNP Runway 4": "RNP4", "RNAV Runway 4": "R4"},
			expected:   "DAL123 ERNP4",
		},
		{
			name:       "runway is not a qualifier",
			transcript: "Delta 123 expect RNAV runway four approach",
			approaches: map[string]string{"RNAV RNP Runway 4": "RNP4", "RNAV Runway 4": "R4"},
			expected:   "DAL123 ER4",
		},
		{
			name:       "qualifier after the type",
			transcript: "Delta 123 expect localizer DME echo runway one five approach",
			approaches: map[string]string{"Localizer DME Echo Runway 15": "LDE", "Localizer DME Runway 15": "L15"},
			expected:   "DAL123 ELDE",
		},
		{
			name:       "RNAV visual",
			transcript: "Delta 123 expect RNAV visual runway eight right approach",
			approaches: map[string]string{"RNAV Visual Runway 8 Right": "RV8R", "RNAV Runway 8R": "R8R"},
			expected:   "DAL123 ERV8R",
		},
		{
			name:       "unqualified name over a qualified one",
			transcript: "Delta 123 expect ILS runway three two approach",
			approaches: map[string]string{"High ILS Runway 32": "HI2", "ILS Runway 32": "I32"},
			expected:   "DAL123 EI32",
		},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			aircraft := map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", State: "arrival", Altitude: 6000, CandidateApproaches: tt.approaches},
			}
			result, err := provider.DecodeTranscript(aircraft, tt.transcript, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestNegativeThatWasForFullParse(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "negative that was for with new command",
			transcript: "Negative that was for United 123. United 123, turn left heading 270",
			aircraft: map[string]Aircraft{
				"Delta 456":  {Callsign: "DAL456", State: "arrival"},
				"United 123": {Callsign: "UAL123", State: "arrival"},
			},
			expected: "UAL123 CORRECTION L270",
		},
		{
			name:       "no that was for with altitude",
			transcript: "No that was for Southwest 221. Southwest 221, descend and maintain 8000",
			aircraft: map[string]Aircraft{
				"American 789":  {Callsign: "AAL789", Altitude: 12000, State: "arrival"},
				"Southwest 221": {Callsign: "SWA221", Altitude: 12000, State: "arrival"},
			},
			expected: "SWA221 CORRECTION D80",
		},
		{
			name:       "negative was for (shorter form)",
			transcript: "Negative was for Delta 88. Delta 88, climb and maintain niner thousand",
			aircraft: map[string]Aircraft{
				"JetBlue 100": {Callsign: "JBU100", Altitude: 5000, State: "departure"},
				"Delta 88":    {Callsign: "DAL88", Altitude: 3000, State: "departure"},
			},
			expected: "DAL88 CORRECTION C90",
		},
		{
			name:       "negative that was for with multiple commands",
			transcript: "Negative that was for Frontier 900. Frontier 900, turn right heading 180, descend and maintain 6000",
			aircraft: map[string]Aircraft{
				"United 452":   {Callsign: "UAL452", Altitude: 10000, State: "arrival"},
				"Frontier 900": {Callsign: "FFT900", Altitude: 10000, State: "arrival"},
			},
			expected: "FFT900 CORRECTION R180 D60",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestNegativeWithoutCallsign(t *testing.T) {
	tests := []struct {
		name       string
		transcript string
		aircraft   map[string]Aircraft
		expected   string
	}{
		{
			name:       "negative heading",
			transcript: "negative heading 320",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", State: "arrival", LastAddressed: true},
			},
			expected: "UAL123 CORRECTION H320",
		},
		{
			name:       "negative descend and maintain",
			transcript: "negative descend and maintain 4000",
			aircraft: map[string]Aircraft{
				"Delta 456": {Callsign: "DAL456", Altitude: 10000, State: "arrival", LastAddressed: true},
			},
			expected: "DAL456 CORRECTION D40",
		},
		{
			name:       "negative multiple commands",
			transcript: "negative fly heading 320 descend and maintain 4000",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", Altitude: 10000, State: "arrival", LastAddressed: true},
			},
			expected: "UAL123 CORRECTION H320 D40",
		},
		{
			name:       "bare negative not actionable",
			transcript: "negative",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", State: "arrival"},
			},
			expected: "",
		},
		{
			name:       "negative roger not actionable",
			transcript: "negative roger",
			aircraft: map[string]Aircraft{
				"United 123": {Callsign: "UAL123", State: "arrival"},
			},
			expected: "",
		},
	}

	provider := NewTranscriber(nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(tt.aircraft, tt.transcript, "")
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestProceedDirectDistantFixes checks "direct <fix>" commands for fixes
// anywhere along the route. (This is a regression test for NCT Area D, where
// distance culling used to drop far-away exit fixes from the candidate map so
// that e.g. "direct Susie" fuzzy-matched the nearby SSTIK instead of SUSEY.)
func TestProceedDirectDistantFixes(t *testing.T) {
	aircraft := map[string]Aircraft{
		"Frontier flight forty four fifty five": {
			Callsign: "FFT4455", Altitude: 4000, State: "departure", SID: "SSTIK1",
			Fixes: map[string]string{
				"San Francisco Intl": "KSFO",
				"Stick":              "SSTIK",
				"Lejay":              "LEJAY",
				"candel":             "CNDEL",
				"Port":               "PORTE",
				"Foil":               "FFOIL",
				"Susie":              "SUSEY",
				"K-X":                "KAYEX",
				"Intel":              "NTELL",
			},
		},
	}

	provider := NewTranscriber(nil)
	for _, tt := range []struct {
		transcript string
		expected   string
	}{
		{"Frontier flight forty four fifty five cleared direct foil", "FFT4455 DFFOIL"},
		{"Frontier flight forty four fifty five cleared direct intel", "FFT4455 DNTELL"},
		// This one in particular must not match the similar-sounding SSTIK.
		{"Frontier flight forty four fifty five proceed direct susie", "FFT4455 DSUSEY"},
		{"Frontier flight forty four fifty five proceed direct k x", "FFT4455 DKAYEX"},
	} {
		result, err := provider.DecodeTranscript(aircraft, tt.transcript, "")
		if err != nil {
			t.Errorf("%q: unexpected error: %v", tt.transcript, err)
		} else if result != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, result, tt.expected)
		}
	}
}

// TestDirectNeverDepartureAirport checks that an aircraft is not sent
// direct to the airport it departed. (2026-11-24/002204.939-3524: "proceed
// direct thank you" decoded as direct Tampa and replaced AAL478's route.)
func TestDirectNeverDepartureAirport(t *testing.T) {
	aircraft := map[string]Aircraft{
		"American four seventy eight": {
			Callsign: "AAL478", Altitude: 3595, State: "departure", SID: "DORMR3",
			DepartureAirport: "KTPA",
			Fixes: map[string]string{
				"Tampa":  "KTPA",
				"sykes":  "SYKES",
				"Dormer": "DORMR",
				"Pistol": "PSTOL",
				"Fruit":  "FROOT",
			},
		},
	}

	provider := NewTranscriber(nil)
	for _, tt := range []struct {
		transcript string
		expected   string
	}{
		{"American four seventy eight climb maintain one two thousand proceed direct thank you", "AAL478 C120 SAYAGAIN/FIX"},
		{"American four seventy eight cleared direct tampa", "AAL478 SAYAGAIN/FIX"},
		{"American four seventy eight proceed direct fruit", "AAL478 DFROOT"},
		{"American four seventy eight tampa twelve o'clock five miles", "AAL478 AP/12/5"},
	} {
		result, err := provider.DecodeTranscript(aircraft, tt.transcript, "")
		if err != nil {
			t.Errorf("%q: unexpected error: %v", tt.transcript, err)
		} else if result != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, result, tt.expected)
		}
	}
}

// TestInquiriesAndInformation covers questions that the pilot answers and
// information that asks nothing of them, and headings flown until the pilot
// can go direct.
func TestInquiriesAndInformation(t *testing.T) {
	ac := map[string]Aircraft{
		"American 870": {
			Callsign:            "AAL870",
			Altitude:            11000,
			State:               "arrival",
			STAR:                "CAMRN4",
			Fixes:               map[string]string{"camrn": "CAMRN", "Sky Harbor": "KPHX", "Phoenix": "KPHX"},
			CandidateApproaches: map[string]string{"ILS Runway 22 Left": "I2L"},
			AssignedApproach:    "ILS Runway 22 Left",
		},
		"Delta 123": {
			Callsign: "DAL123",
			Altitude: 4000,
			State:    "departure",
			SID:      "SKORR5",
			Fixes:    map[string]string{"skorr": "SKORR", "wavey": "WAVEY", "beads": "BEADS"},
		},
	}
	tests := []struct {
		name, transcript, expected string
	}{
		{"are you with me", "American 870 are you with me", "AAL870 UP"},
		{"you with me", "American 870 you with me", "AAL870 UP"},
		{"you up", "American 870 you up", "AAL870 UP"},
		{"are you there", "American 870 are you there", "AAL870 UP"},
		{"words between are not the question", "American 870 are you doing there", "AAL870 AGAIN"},
		{"heading when able direct", "Delta 123 turn left heading one five zero when able proceed direct beads", "DAL123 L150/DBEADS"},
		{"when able turn direct", "Delta 123 turn right heading three zero zero when able turn left direct wavey", "DAL123 R300/LDWAVEY"},
		{"fly heading when able direct", "Delta 123 fly heading two seven zero when able direct skorr", "DAL123 H270/DSKORR"},
		{"when able without a heading", "Delta 123 when able proceed direct beads", "DAL123 DBEADS"},
		{"landing direction", "American 870 descend via the camrn four arrival kennedy landing south kennedy altimeter three zero zero six",
			"AAL870 DVS/LS"},
		{"runway transition", "American 870 descend via the camrn four arrival runway two two left transition", "AAL870 DVS/R22L"},
		{"runway transition with an exception", "American 870 descend via the camrn four arrival runway two two left transition except maintain one zero thousand",
			"AAL870 DVS/A100/R22L"},
		{"landing direction without a descend via", "American 870 descend and maintain one zero thousand kennedy landing south", "AAL870 D100"},
		{"landing direction alone", "American 870 landing north", ""},
		{"traffic no factor", "American 870 traffic no factor", "AAL870 TRAFFIC/NOMORE"},
		{"traffic no factor before an instruction", "American 870 traffic no factor descend and maintain four thousand", "AAL870 TRAFFIC/NOMORE D40"},
		{"traffic no longer observed", "American 870 traffic no longer observed", "AAL870 TRAFFIC/NOMORE"},
		// A value to say again does not get the "then" of the instruction
		// it stands for: a descent from 11,000 to 12,000 fails its check.
		{"say again after then", "American 870 reduce speed to two one zero then descend and maintain one two thousand",
			"AAL870 S210 SAYAGAIN/ALTITUDE"},
		{"garbled no factor", "American 870 you'll be climbing above that traffic there'll be no vector", ""},
		{"clock traffic no longer observed", "American 870 two o'clock traffic no longer observed", "AAL870 TRAFFIC/NOMORE"},
		{"in sight follow-up", "American 870 do you have it in sight", "AAL870 TRAFFIC"},
		{"in sight follow-up without do you", "American 870 have him in sight", "AAL870 TRAFFIC"},
		{"follow that traffic", "American 870 follow that traffic", "AAL870 TRAFFIC"},
		{"advise field in sight", "American 870 advise when you have the field in sight", "AAL870 AP"},
		{"advise airport in sight", "American 870 advise when you have the airport in sight", "AAL870 AP"},
		{"advise field in sight with position", "American 870 advise when you have the field in sight at your ten o'clock and one seven miles", "AAL870 AP/10/17"},
		{"expect higher", "American 870 expect higher in five miles", "AAL870 ROGER"},
		{"will give you higher", "American 870 will give you higher in about five miles", "AAL870 ROGER"},
		{"have lower for you", "American 870 i'll have lower for you in two minutes", "AAL870 ROGER"},
		{"say flight level", "American 870 say flight level", "AAL870 SA"},
		{"after a fix direct", "American 870 after camrn proceed direct sky harbor", "AAL870 DCAMRN/DKPHX"},
		{"squawk VFR", "American 870 squawk VFR", "AAL870 SQ1200"},
		{"radar service terminated squawk VFR", "American 870 radar service terminated squawk VFR frequency change approved", "AAL870 RST"},
		{"radar service terminated squawk 1200", "American 870 radar service terminated squawk one two zero zero", "AAL870 RST"},
		{"resume appropriate VFR altitudes", "American 870 resume appropriate VFR altitudes", "AAL870 VFR/A"},
		{"expect lower", "American 870 expect lower in two minutes", "AAL870 ROGER"},
		{"expect lower after an instruction", "American 870 descend and maintain one zero thousand expect lower in one zero miles", "AAL870 D100"},
		{"say approach request", "American 870 say approach request", "AAL870 SAYAPP"},
		{"say aircraft type", "American 870 say aircraft type", "AAL870 SAC"},
		{"say type aircraft", "American 870 say type aircraft", "AAL870 SAC"},
		{"say type of aircraft", "American 870 say type of aircraft", "AAL870 SAC"},
		{"say your type", "American 870 say your type", "AAL870 SAC"},
		{"what type aircraft", "American 870 what type aircraft are you", "AAL870 SAC"},
		{"what is your aircraft type", "American 870 what is your aircraft type", "AAL870 SAC"},
		{"what's your aircraft type", "American 870 what's your aircraft type", "AAL870 SAC"},
		{"say type after an instruction", "American 870 descend and maintain one zero thousand say type aircraft", "AAL870 D100 SAC"},
		{"say altitude is not say type", "American 870 say altitude", "AAL870 SA"},
		{"report established", "American 870 report established", "AAL870 REPEST"},
		{"report established on the localizer", "American 870 report established on the localizer", "AAL870 REPEST"},
		{"report airport name in sight with position", "American 870 report Sky Harbor in sight ten o'clock one two miles", "AAL870 AP/10/12"},
		{"airport name position report in sight", "American 870 Phoenix Sky Harbor ten o'clock twelve miles report in sight", "AAL870 AP/10/12"},
		{"advise airport name in sight", "American 870 advise when you have Sky Harbor in sight", "AAL870 AP"},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result, _ := provider.DecodeTranscript(ac, tt.transcript, ""); result != tt.expected {
				t.Errorf("%q: got %q, want %q", tt.transcript, result, tt.expected)
			}
		})
	}
}

// TestAtAltitude checks instructions to start on leaving or reaching an
// altitude.
func TestAtAltitude(t *testing.T) {
	ac := map[string]Aircraft{
		"American 870": {
			Callsign: "AAL870",
			Altitude: 11000,
			State:    "arrival",
			STAR:     "CAMRN4",
			Fixes:    map[string]string{"camrn": "CAMRN"},
		},
		"Delta 123": {
			Callsign: "DAL123",
			Altitude: 4000,
			State:    "departure",
			SID:      "SKORR5",
			Fixes:    map[string]string{"skorr": "SKORR", "wavey": "WAVEY", "beads": "BEADS"},
		},
	}
	tests := []struct {
		name, transcript, expected string
	}{
		{"leaving fly heading", "Delta 123 leaving three thousand fly heading zero one zero", "DAL123 LV30/H010"},
		{"passing right", "Delta 123 passing one three thousand right one zero zero", "DAL123 LV130/R100"},
		{"leaving turn left", "Delta 123 leaving five thousand turn left two seven zero", "DAL123 LV50/L270"},
		{"leaving degrees", "Delta 123 leaving three thousand turn left twenty degrees", "DAL123 LV30/T20L"},
		{"leaving direct", "Delta 123 leaving three thousand direct wavey", "DAL123 LV30/DWAVEY"},
		{"leaving right direct", "Delta 123 leaving three thousand right direct wavey", "DAL123 LV30/RDWAVEY"},
		{"leaving flight level", "Delta 123 leaving flight level one niner zero proceed direct skorr", "DAL123 LV190/DSKORR"},
		{"reaching fly heading", "Delta 123 reaching one zero thousand fly heading zero one zero", "DAL123 RC100/H010"},
		{"on reaching", "Delta 123 on reaching three thousand turn left two seven zero", "DAL123 RC30/L270"},
		{"upon reaching direct", "Delta 123 upon reaching five thousand proceed direct beads", "DAL123 RC50/DBEADS"},
		{"with the climb", "Delta 123 climb and maintain one zero thousand leaving five thousand turn right heading zero one zero",
			"DAL123 C100 LV50/R010"},
		{"after a heading", "Delta 123 turn left heading two seven zero leaving five thousand proceed direct skorr",
			"DAL123 L270 LV50/DSKORR"},
		{"two headings", "Delta 123 fly heading zero niner zero leaving five thousand turn right heading one two zero",
			"DAL123 H090 LV50/R120"},
		{"with the descent", "American 870 descend and maintain five thousand leaving one zero thousand proceed direct camrn",
			"AAL870 D50 LV100/DCAMRN"},
		{"report leaving", "Delta 123 climb and maintain one zero thousand report leaving five thousand", "DAL123 C100"},
		{"report leaving after a heading", "Delta 123 turn left heading two seven zero report leaving five thousand", "DAL123 L270"},
		{"leaving cleared direct", "Delta 123 climb maintain one two thousand leaving three thousand cleared direct skorr",
			"DAL123 C120 LV30/DSKORR"},
		{"direct then leaving", "Delta 123 cleared direct skorr leaving three thousand", "DAL123 LV30/DSKORR"},
		{"heading then leaving", "Delta 123 turn right heading zero niner zero leaving five thousand", "DAL123 LV50/R090"},
		{"direct then leaving, good day", "Delta 123 proceed direct wavey leaving five thousand good day", "DAL123 LV50/DWAVEY"},
		{"present heading", "Delta 123 leaving three thousand fly present heading", "DAL123 LV30/H"},
		{"leaving speed", "Delta 123 climb and maintain one five thousand leaving one zero thousand increase speed to three zero zero",
			"DAL123 C150 LV100/S300"},
		{"two speeds", "Delta 123 maintain two five zero knots leaving one zero thousand increase speed to three zero zero",
			"DAL123 S250 LV100/S300"},
		{"resume normal speed", "Delta 123 leaving one zero thousand resume normal speed", "DAL123 LV100/S"},
		{"resume published speed", "Delta 123 leaving one zero thousand resume published speed", "DAL123 LV100/SPUB"},
		{"mach", "Delta 123 reaching flight level two four zero maintain mach point seven eight", "DAL123 RC240/M78"},
		{"reduce on reaching", "American 870 descend and maintain five thousand reaching eight thousand reduce speed to two one zero",
			"AAL870 D50 RC80/S210"},
		{"contact", "Delta 123 climb and maintain one five thousand leaving one zero thousand contact center", "DAL123 C150 LV100/FC"},
		{"heading and contact", "Delta 123 leaving five thousand turn right heading zero one zero reaching one zero thousand contact departure",
			"DAL123 LV50/R010 RC100/FC"},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result, _ := provider.DecodeTranscript(ac, tt.transcript, ""); result != tt.expected {
				t.Errorf("%q: got %q, want %q", tt.transcript, result, tt.expected)
			}
		})
	}
}

func TestJoinCommands(t *testing.T) {
	ac := func() map[string]Aircraft {
		return map[string]Aircraft{
			"American 870": {
				Callsign: "AAL870",
				Altitude: 11000,
				State:    "arrival",
				STAR:     "CAMRN4",
				Fixes:    map[string]string{"wavey": "WAVEY", "camrn": "CAMRN"},
			},
			"Delta 123": {
				Callsign: "DAL123",
				Altitude: 4000,
				State:    "departure",
				SID:      "SKORR5",
				Fixes:    map[string]string{"skorr": "SKORR", "wavey": "WAVEY"},
			},
		}
	}

	tests := []struct {
		name       string
		transcript string
		expected   string
	}{
		{"join victor", "American 870 join victor one", "AAL870 JV1"},
		{"intercept victor airway", "American 870 intercept victor one airway", "AAL870 JV1"},
		{"jay route", "American 870 join jay eighty", "AAL870 JJ80"},
		{"tango route", "American 870 join tango one twenty three", "AAL870 JT123"},
		{"run together", "American 870 join v1", "AAL870 JV1"},
		{"heading then join", "American 870 fly heading zero niner zero join victor one", "AAL870 H090 JV1"},
		{"heading to join named", "American 870 fly heading two zero zero to join victor one", "AAL870 H200 JV1"},
		{"heading to join", "American 870 heading one two zero to join", "AAL870 H120/J"},
		{"make it a heading to join", "American 870 make it a one two zero heading to join", "AAL870 H120/J"},
		{"turn right to join", "American 870 turn right heading one two zero to join", "AAL870 R120/J"},
		{"turn left to intercept", "American 870 turn left heading one two zero to intercept", "AAL870 L120/J"},
		{"resume named star", "American 870 resume the camrn four arrival", "AAL870 RSTAR"},
		{"rejoin the arrival", "American 870 rejoin the arrival", "AAL870 RSTAR"},
		{"resume the star", "American 870 resume the star", "AAL870 RSTAR"},
		{"resume named sid", "Delta 123 resume the skorr five departure", "DAL123 RSID"},
		{"join the sid", "Delta 123 join the sid", "DAL123 RSID"},
		{"heading then resume star", "American 870 fly heading two seven zero resume the camrn four arrival", "AAL870 H270 RSTAR"},
		{"garbled airway number", "American 870 join victor blorp", "AAL870 SAYAGAIN/AIRWAY"},

		// "Vector to (airway)" explains the vector; the join is a separate
		// instruction.
		{"vector to join is the heading only", "American 870 fly heading one two zero vector to join victor one", "AAL870 H120"},
		{"vectors to airway is the heading only", "American 870 fly heading one two zero vectors to victor one", "AAL870 H120"},
		{"vectors to rejoin the arrival is the heading only", "American 870 turn left heading one two zero vectors to rejoin the camrn four arrival",
			"AAL870 L120"},
		{"vectors to the sid is the heading only", "Delta 123 fly heading one two zero vectors to the sid", "DAL123 H120"},

		// Nearby instructions that must not become joins.
		{"resume own navigation", "American 870 resume own navigation", "AAL870 RON"},
		{"resume normal speed", "American 870 resume normal speed", "AAL870 S"},
		{"join the localizer", "American 870 join the localizer", "AAL870 I"},
		{"heading to join the localizer", "American 870 fly heading one two zero to join the localizer", "AAL870 H120 I"},
		{"heading to intercept the localizer", "American 870 fly heading one two zero to intercept the localizer", "AAL870 H120 I"},
		{"turn right to join the localizer", "American 870 turn right heading one two zero to join the localizer", "AAL870 R120 I"},
		{"turn left to intercept the localizer", "American 870 turn left heading one two zero to intercept the localizer", "AAL870 L120 I"},
		{"make it a heading to join the localizer", "American 870 make it a one two zero heading to join the localizer", "AAL870 H120 I"},
		{"heading to join the final approach course", "American 870 fly heading one two zero to join the final approach course", "AAL870 H120 I"},
		{"expect to rejoin the arrival", "American 870 expect to rejoin the arrival at camrn", "AAL870 ERSTAR/CAMRN"},
		{"expect to resume the star", "American 870 expect to resume the star", "AAL870 ERSTAR"},
		{"expect to resume named star at fix", "American 870 expect to resume the camrn four arrival at camrn", "AAL870 ERSTAR/CAMRN"},
		{"expect to resume the sid at fix", "Delta 123 expect to resume the sid at skorr", "DAL123 ERSID/SKORR"},
		{"direct then resume the arrival", "American 870 proceed direct camrn resume the arrival", "AAL870 DCAMRN RSTAR"},
		{"intercept radial", "American 870 intercept the wavey zero five zero radial inbound", "AAL870 IWAVEY/050"},
		{"heading to intercept radial", "American 870 fly heading two zero zero to intercept the wavey zero five zero radial inbound",
			"AAL870 H200 IWAVEY/050"},
		{"plain heading", "American 870 fly heading one two zero", "AAL870 H120"},
	}

	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := provider.DecodeTranscript(ac(), tt.transcript, "")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestParseCommandsBasic(t *testing.T) {
	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
	}{
		{
			name: "descend command",
			tokens: []Token{
				{Text: "descend", Type: TokenWord},
				{Text: "maintain", Type: TokenWord},
				{Text: "80", Type: TokenAltitude, Value: 80},
			},
			ac:       Aircraft{Altitude: 12000, State: "arrival"},
			expected: []string{"D80"},
		},
		{
			name: "climb command",
			tokens: []Token{
				{Text: "climb", Type: TokenWord},
				{Text: "90", Type: TokenAltitude, Value: 90},
			},
			ac:       Aircraft{Altitude: 5000, State: "departure"},
			expected: []string{"C90"},
		},
		{
			name: "turn left heading",
			tokens: []Token{
				{Text: "turn", Type: TokenWord},
				{Text: "left", Type: TokenWord},
				{Text: "heading", Type: TokenWord},
				{Text: "270", Type: TokenNumber, Value: 270},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"L270"},
		},
		{
			name: "turn right heading",
			tokens: []Token{
				{Text: "turn", Type: TokenWord},
				{Text: "right", Type: TokenWord},
				{Text: "heading", Type: TokenWord},
				{Text: "090", Type: TokenNumber, Value: 90},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"R090"},
		},
		{
			name: "reduce speed",
			tokens: []Token{
				{Text: "reduce", Type: TokenWord},
				{Text: "speed", Type: TokenWord},
				{Text: "250", Type: TokenNumber, Value: 250},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"S250"},
		},
		{
			name: "expedite climb",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "climb", Type: TokenWord},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"EC"},
		},
		{
			name: "expedite descent",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED"},
		},
		{
			name: "expedite descent through altitude",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED50"},
		},
		{
			name: "expedite climb through altitude",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "climb", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "100", Type: TokenAltitude, Value: 100},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"EC100"},
		},
		{
			name: "expedite descend through altitude",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "descend", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED50"},
		},
		{
			name: "expedite descent to altitude",
			tokens: []Token{
				{Text: "expedite", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
				{Text: "to", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival", Altitude: 10000},
			expected: []string{"D50", "ED"},
		},
		{
			name: "best rate descent",
			tokens: []Token{
				{Text: "best", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED"},
		},
		{
			name: "best rate climb",
			tokens: []Token{
				{Text: "best", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "climb", Type: TokenWord},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"EC"},
		},
		{
			name: "best rate descent through altitude",
			tokens: []Token{
				{Text: "best", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"ED50"},
		},
		{
			name: "good rate descent",
			tokens: []Token{
				{Text: "good", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "descent", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"GRD"},
		},
		{
			name: "good rate of climb",
			tokens: []Token{
				{Text: "good", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "of", Type: TokenWord},
				{Text: "climb", Type: TokenWord},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"GRC"},
		},
		{
			name: "good rate through altitude",
			tokens: []Token{
				{Text: "good", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "through", Type: TokenWord},
				{Text: "50", Type: TokenAltitude, Value: 50},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"GR50"},
		},
		{
			name: "good rate to altitude",
			tokens: []Token{
				{Text: "good", Type: TokenWord},
				{Text: "rate", Type: TokenWord},
				{Text: "to", Type: TokenWord},
				{Text: "100", Type: TokenAltitude, Value: 100},
			},
			ac:       Aircraft{State: "arrival", Altitude: 15000},
			expected: []string{"D100", "GRD"},
		},
		{
			name: "cross distance direction altitude",
			tokens: []Token{
				{Text: "cross", Type: TokenWord},
				{Text: "5", Type: TokenNumber, Value: 5},
				{Text: "miles", Type: TokenWord},
				{Text: "west", Type: TokenWord},
				{Text: "of", Type: TokenWord},
				{Text: "detgy", Type: TokenWord},
				{Text: "maintain", Type: TokenWord},
				{Text: "30", Type: TokenAltitude, Value: 30},
			},
			ac: Aircraft{
				State: "arrival",
				Fixes: map[string]string{"detgy": "DETGY"},
			},
			expected: []string{"CDETGY/5W/A30"},
		},
		{
			name:     "empty tokens",
			tokens:   []Token{},
			ac:       Aircraft{State: "arrival"},
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands, _ := ParseCommands(tt.tokens, tt.ac)
			if len(commands) != len(tt.expected) {
				t.Errorf("ParseCommands() got %v, want %v", commands, tt.expected)
				return
			}
			for i := range commands {
				if commands[i] != tt.expected[i] {
					t.Errorf("ParseCommands()[%d] = %q, want %q", i, commands[i], tt.expected[i])
				}
			}
		})
	}
}

func TestParseCommandsThenSequencing(t *testing.T) {
	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
	}{
		{
			name: "speed then descend",
			tokens: []Token{
				{Text: "reduce", Type: TokenWord},
				{Text: "speed", Type: TokenWord},
				{Text: "250", Type: TokenNumber, Value: 250},
				{Text: "then", Type: TokenWord},
				{Text: "descend", Type: TokenWord},
				{Text: "80", Type: TokenAltitude, Value: 80},
			},
			ac:       Aircraft{Altitude: 12000, State: "arrival"},
			expected: []string{"S250", "TD80"},
		},
		{
			name: "descend then speed",
			tokens: []Token{
				{Text: "descend", Type: TokenWord},
				{Text: "80", Type: TokenAltitude, Value: 80},
				{Text: "then", Type: TokenWord},
				{Text: "reduce", Type: TokenWord},
				{Text: "210", Type: TokenNumber, Value: 210},
			},
			ac:       Aircraft{Altitude: 12000, State: "arrival"},
			expected: []string{"D80", "TS210"},
		},
		{
			name: "at altitude triggers then",
			tokens: []Token{
				{Text: "at", Type: TokenWord},
				{Text: "30", Type: TokenAltitude, Value: 30},
				{Text: "reduce", Type: TokenWord},
				{Text: "speed", Type: TokenWord},
				{Text: "180", Type: TokenNumber, Value: 180},
			},
			ac:       Aircraft{Altitude: 5000, State: "arrival"},
			expected: []string{"TS180"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands, _ := ParseCommands(tt.tokens, tt.ac)
			if len(commands) != len(tt.expected) {
				t.Errorf("ParseCommands() got %v, want %v", commands, tt.expected)
				return
			}
			for i := range commands {
				if commands[i] != tt.expected[i] {
					t.Errorf("ParseCommands()[%d] = %q, want %q", i, commands[i], tt.expected[i])
				}
			}
		})
	}
}

func TestParseCommandsPriorityResolution(t *testing.T) {
	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
		desc     string
	}{
		{
			name: "descend_maintain beats descend (higher priority)",
			tokens: []Token{
				{Text: "descend", Type: TokenWord},
				{Text: "maintain", Type: TokenWord},
				{Text: "80", Type: TokenAltitude, Value: 80},
			},
			ac:       Aircraft{Altitude: 12000, State: "arrival"},
			expected: []string{"D80"},
			desc:     "Both match but descend_maintain (priority 10) wins over descend (priority 5)",
		},
		{
			name: "climb_maintain beats climb (higher priority)",
			tokens: []Token{
				{Text: "climb", Type: TokenWord},
				{Text: "maintain", Type: TokenWord},
				{Text: "100", Type: TokenAltitude, Value: 100},
			},
			ac:       Aircraft{Altitude: 5000, State: "departure"},
			expected: []string{"C100"},
			desc:     "climb_maintain (priority 10) beats climb (priority 5)",
		},
		{
			name: "turn_left_heading beats heading_only",
			tokens: []Token{
				{Text: "turn", Type: TokenWord},
				{Text: "left", Type: TokenWord},
				{Text: "heading", Type: TokenWord},
				{Text: "270", Type: TokenNumber, Value: 270},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"L270"},
			desc:     "turn_left_heading (priority 10) beats heading_only (priority 5)",
		},
		{
			name: "climb_via_sid beats climb",
			tokens: []Token{
				{Text: "climb", Type: TokenWord},
				{Text: "via", Type: TokenWord},
				{Text: "the", Type: TokenWord},
				{Text: "sid", Type: TokenWord},
			},
			ac:       Aircraft{State: "departure"},
			expected: []string{"CVS"},
			desc:     "climb_via_sid (priority 15) beats climb (priority 5)",
		},
		{
			name: "present_heading beats heading_only",
			tokens: []Token{
				{Text: "present", Type: TokenWord},
				{Text: "heading", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"H"},
			desc:     "present_heading (priority 12) beats heading_only (priority 5)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands, _ := ParseCommands(tt.tokens, tt.ac)
			if len(commands) != len(tt.expected) {
				t.Errorf("%s: got %v, want %v", tt.desc, commands, tt.expected)
				return
			}
			for i := range commands {
				if commands[i] != tt.expected[i] {
					t.Errorf("%s: [%d] = %q, want %q", tt.desc, i, commands[i], tt.expected[i])
				}
			}
		})
	}
}

func TestExtractFix(t *testing.T) {
	fixes := map[string]string{
		"jenny":     "JENNY",
		"deer park": "DPK",
		"pucky":     "PUCKY",
		"gayel":     "GAYEL",
		"snine":     "SNINE",
		"S Four":    "SFOUR",
	}

	tests := []struct {
		name         string
		tokens       []Token
		expectedFix  string
		expectedCons int
	}{
		{
			name: "exact match",
			tokens: []Token{
				{Text: "jenny", Type: TokenWord},
			},
			expectedFix:  "JENNY",
			expectedCons: 1,
		},
		{
			name: "multi-word fix",
			tokens: []Token{
				{Text: "deer", Type: TokenWord},
				{Text: "park", Type: TokenWord},
			},
			expectedFix:  "DPK",
			expectedCons: 2,
		},
		{
			name: "fuzzy match",
			tokens: []Token{
				{Text: "jenney", Type: TokenWord},
			},
			expectedFix:  "JENNY",
			expectedCons: 1,
		},
		{
			name: "vowel normalization (gail -> gayel)",
			tokens: []Token{
				{Text: "gail", Type: TokenWord},
			},
			expectedFix:  "GAYEL",
			expectedCons: 1,
		},
		{
			// Normalization digitizes the spoken number, so the fix's
			// number word is only recoverable by spelling it back out.
			name: "digitized number word (s 9 -> snine)",
			tokens: []Token{
				{Text: "s", Type: TokenWord},
				{Text: "9", Type: TokenNumber, Value: 9},
			},
			expectedFix:  "SNINE",
			expectedCons: 2,
		},
		{
			name: "digitized number word matching a spelled-out name (s 4 -> S Four)",
			tokens: []Token{
				{Text: "s", Type: TokenWord},
				{Text: "4", Type: TokenNumber, Value: 4},
			},
			expectedFix:  "SFOUR",
			expectedCons: 2,
		},
		{
			name:         "number that isn't a fix",
			tokens:       []Token{{Text: "180", Type: TokenNumber, Value: 180}},
			expectedFix:  "",
			expectedCons: 0,
		},
		{
			name:         "no match",
			tokens:       []Token{{Text: "xyz", Type: TokenWord}},
			expectedFix:  "",
			expectedCons: 0,
		},
		{
			name:         "empty tokens",
			tokens:       []Token{},
			expectedFix:  "",
			expectedCons: 0,
		},
		// Spelling correction tests
		{
			name: "spelling with thats trigger - deer park thats delta papa kilo",
			tokens: []Token{
				{Text: "deer", Type: TokenWord},
				{Text: "park", Type: TokenWord},
				{Text: "thats", Type: TokenWord},
				{Text: "delta", Type: TokenWord},
				{Text: "papa", Type: TokenWord},
				{Text: "kilo", Type: TokenWord},
			},
			expectedFix:  "DPK",
			expectedCons: 6, // all tokens consumed
		},
		{
			name: "spelling confirms match - jenny thats juliet echo november november yankee",
			tokens: []Token{
				{Text: "jenny", Type: TokenWord},
				{Text: "thats", Type: TokenWord},
				{Text: "juliet", Type: TokenWord},
				{Text: "echo", Type: TokenWord},
				{Text: "november", Type: TokenWord},
				{Text: "november", Type: TokenWord},
				{Text: "yankee", Type: TokenWord},
			},
			expectedFix:  "JENNY",
			expectedCons: 7, // all tokens consumed
		},
		{
			name: "spelling without trigger - pucky papa uniform charlie kilo yankee",
			tokens: []Token{
				{Text: "pucky", Type: TokenWord},
				{Text: "papa", Type: TokenWord},
				{Text: "uniform", Type: TokenWord},
				{Text: "charlie", Type: TokenWord},
				{Text: "kilo", Type: TokenWord},
				{Text: "yankee", Type: TokenWord},
			},
			expectedFix:  "PUCKY",
			expectedCons: 6, // all tokens consumed
		},
		{
			name: "spelling overrides garbled spoken name",
			tokens: []Token{
				{Text: "deerpak", Type: TokenWord}, // garbled "deer park"
				{Text: "thats", Type: TokenWord},
				{Text: "delta", Type: TokenWord},
				{Text: "papa", Type: TokenWord},
				{Text: "kilo", Type: TokenWord},
			},
			expectedFix:  "DPK",
			expectedCons: 5, // all tokens consumed
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fix, _, consumed := extractFix(tt.tokens, fixes)
			if fix != tt.expectedFix {
				t.Errorf("extractFix() fix = %q, want %q", fix, tt.expectedFix)
			}
			if consumed != tt.expectedCons {
				t.Errorf("extractFix() consumed = %d, want %d", consumed, tt.expectedCons)
			}
		})
	}
}

func TestUntilEstablishedPattern(t *testing.T) {
	tests := []struct {
		name     string
		tokens   []Token
		ac       Aircraft
		expected []string
	}{
		{
			name: "altitude until established",
			tokens: []Token{
				{Text: "40", Type: TokenAltitude, Value: 40},
				{Text: "until", Type: TokenWord},
				{Text: "established", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"A40"},
		},
		{
			name: "altitude until established on localizer",
			tokens: []Token{
				{Text: "30", Type: TokenAltitude, Value: 30},
				{Text: "until", Type: TokenWord},
				{Text: "established", Type: TokenWord},
				{Text: "on", Type: TokenWord},
				{Text: "the", Type: TokenWord},
				{Text: "localizer", Type: TokenWord},
			},
			ac:       Aircraft{State: "arrival"},
			expected: []string{"A30"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commands, _ := ParseCommands(tt.tokens, tt.ac)
			if len(commands) != len(tt.expected) {
				t.Errorf("ParseCommands() got %v, want %v", commands, tt.expected)
				return
			}
			for i := range commands {
				if commands[i] != tt.expected[i] {
					t.Errorf("ParseCommands()[%d] = %q, want %q", i, commands[i], tt.expected[i])
				}
			}
		})
	}
}

func TestMatchCallsignDirect(t *testing.T) {
	tests := []struct {
		name          string
		tokens        []Token
		aircraft      map[string]Aircraft
		expectedCS    string
		expectedConf  float64
		expectedCons  int
		expectNoMatch bool
	}{
		{
			name: "exact airline and number match",
			tokens: []Token{
				{Text: "american", Type: TokenWord},
				{Text: "5936", Type: TokenNumber, Value: 5936},
			},
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936"},
			},
			expectedCS:   "AAL5936",
			expectedConf: 0.9,
			expectedCons: 2,
		},
		{
			name: "digit tokens for flight number",
			tokens: []Token{
				{Text: "delta", Type: TokenWord},
				{Text: "4", Type: TokenWord},
				{Text: "4", Type: TokenWord},
				{Text: "2", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"Delta 442": {Callsign: "DAL442"},
			},
			expectedCS:   "DAL442",
			expectedConf: 0.9,
			expectedCons: 4,
		},
		{
			name: "multi-word airline",
			tokens: []Token{
				{Text: "china", Type: TokenWord},
				{Text: "southern", Type: TokenWord},
				{Text: "940", Type: TokenNumber, Value: 940},
			},
			aircraft: map[string]Aircraft{
				"China Southern 940": {Callsign: "CSN940"},
			},
			expectedCS:   "CSN940",
			expectedConf: 0.9,
			expectedCons: 3,
		},
		{
			name: "fuzzy airline match",
			tokens: []Token{
				{Text: "amurican", Type: TokenWord}, // fuzzy
				{Text: "100", Type: TokenNumber, Value: 100},
			},
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100"},
			},
			expectedCS:   "AAL100",
			expectedConf: 0.5,
			expectedCons: 2,
		},
		{
			name: "skip garbage at start",
			tokens: []Token{
				{Text: "lass", Type: TokenWord}, // garbage
				{Text: "delta", Type: TokenWord},
				{Text: "100", Type: TokenNumber, Value: 100},
			},
			aircraft: map[string]Aircraft{
				"Delta 100": {Callsign: "DAL100"},
			},
			expectedCS:   "DAL100",
			expectedConf: 0.5,
			expectedCons: 3,
		},
		{
			name: "no match returns empty",
			tokens: []Token{
				{Text: "xyz", Type: TokenWord},
				{Text: "999", Type: TokenNumber, Value: 999},
			},
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100"},
			},
			expectNoMatch: true,
		},
		{
			name:          "empty tokens",
			tokens:        []Token{},
			aircraft:      map[string]Aircraft{"American 100": {Callsign: "AAL100"}},
			expectNoMatch: true,
		},
		{
			name: "empty aircraft",
			tokens: []Token{
				{Text: "american", Type: TokenWord},
				{Text: "100", Type: TokenNumber, Value: 100},
			},
			aircraft:      map[string]Aircraft{},
			expectNoMatch: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match, remaining := MatchCallsign(tt.tokens, tt.aircraft)

			if tt.expectNoMatch {
				if match.Callsign != "" {
					t.Errorf("MatchCallsign() expected no match, got %q", match.Callsign)
				}
				return
			}

			if match.Callsign != tt.expectedCS {
				t.Errorf("MatchCallsign() callsign = %q, want %q", match.Callsign, tt.expectedCS)
			}
			if match.Confidence < tt.expectedConf {
				t.Errorf("MatchCallsign() confidence = %.2f, want >= %.2f",
					match.Confidence, tt.expectedConf)
			}
			if match.Consumed != tt.expectedCons {
				t.Errorf("MatchCallsign() consumed = %d, want %d", match.Consumed, tt.expectedCons)
			}
			expectedRemaining := len(tt.tokens) - tt.expectedCons
			if len(remaining) != expectedRemaining {
				t.Errorf("MatchCallsign() remaining = %d tokens, want %d",
					len(remaining), expectedRemaining)
			}
		})
	}
}

func TestMatchCallsignGACallsigns(t *testing.T) {
	tests := []struct {
		name         string
		tokens       []Token
		aircraft     map[string]Aircraft
		expectedCS   string
		expectedCons int
	}{
		{
			name: "november N-number",
			tokens: []Token{
				{Text: "november", Type: TokenWord},
				{Text: "1", Type: TokenWord},
				{Text: "2", Type: TokenWord},
				{Text: "3", Type: TokenWord},
				{Text: "a", Type: TokenWord},
				{Text: "b", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"November 123AB": {Callsign: "N123AB"},
			},
			expectedCS:   "N123AB",
			expectedCons: 6,
		},
		{
			name: "N prefix",
			tokens: []Token{
				{Text: "n", Type: TokenWord},
				{Text: "3", Type: TokenWord},
				{Text: "4", Type: TokenWord},
				{Text: "5", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"November 345": {Callsign: "N345"},
			},
			expectedCS:   "N345",
			expectedCons: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match, _ := MatchCallsign(tt.tokens, tt.aircraft)
			if match.Callsign != tt.expectedCS {
				t.Errorf("MatchCallsign() = %q, want %q", match.Callsign, tt.expectedCS)
			}
			if match.Consumed != tt.expectedCons {
				t.Errorf("MatchCallsign() consumed = %d, want %d", match.Consumed, tt.expectedCons)
			}
		})
	}
}

func TestMatchCallsignWithSuffix(t *testing.T) {
	tests := []struct {
		name         string
		tokens       []Token
		aircraft     map[string]Aircraft
		expectedCS   string
		expectedCons int
	}{
		{
			name: "heavy suffix consumed",
			tokens: []Token{
				{Text: "lufthansa", Type: TokenWord},
				{Text: "4wj", Type: TokenWord},
				{Text: "heavy", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"Lufthansa 4WJ heavy": {Callsign: "DLH4WJ"},
			},
			expectedCS:   "DLH4WJ",
			expectedCons: 3,
		},
		{
			name: "super suffix consumed",
			tokens: []Token{
				{Text: "emirates", Type: TokenWord},
				{Text: "100", Type: TokenNumber, Value: 100},
				{Text: "super", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"Emirates 100 super": {Callsign: "UAE100"},
			},
			expectedCS:   "UAE100",
			expectedCons: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match, _ := MatchCallsign(tt.tokens, tt.aircraft)
			if match.Callsign != tt.expectedCS {
				t.Errorf("MatchCallsign() = %q, want %q", match.Callsign, tt.expectedCS)
			}
			if match.Consumed != tt.expectedCons {
				t.Errorf("MatchCallsign() consumed = %d, want %d", match.Consumed, tt.expectedCons)
			}
		})
	}
}

func TestFlightNumberOnlyFallback(t *testing.T) {
	tests := []struct {
		name        string
		tokens      []Token
		aircraft    map[string]Aircraft
		expectedCS  string
		expectMatch bool
	}{
		{
			name: "unique flight number matches",
			tokens: []Token{
				{Text: "garbled", Type: TokenWord},
				{Text: "5936", Type: TokenNumber, Value: 5936},
			},
			aircraft: map[string]Aircraft{
				"American 5936": {Callsign: "AAL5936"},
			},
			expectedCS:  "AAL5936",
			expectMatch: true,
		},
		{
			name: "completely garbled input with no flight number",
			tokens: []Token{
				{Text: "xyz", Type: TokenWord},
				{Text: "abc", Type: TokenWord},
			},
			aircraft: map[string]Aircraft{
				"American 100": {Callsign: "AAL100"},
			},
			expectMatch: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			match, _ := MatchCallsign(tt.tokens, tt.aircraft)
			if tt.expectMatch {
				if match.Callsign != tt.expectedCS {
					t.Errorf("MatchCallsign() = %q, want %q", match.Callsign, tt.expectedCS)
				}
			} else {
				if match.Callsign != "" {
					t.Errorf("MatchCallsign() expected no match, got %q", match.Callsign)
				}
			}
		})
	}
}

var (
	jsonTestsDir = flag.String("tests", "tests", "`directory` of the JSON tests that TestSTTFromJSONFiles runs")
	printRules   = flag.Bool("rules", false,
		"print the phraseology rules that each JSON test's decode matched, for cmd/sttreview -select; run one test at a time")
)

// TestSTTFromJSONFiles runs all JSON test files from the -tests directory.
// Each file contains a transcript, the full aircraft context, and the expected
// command output. This allows regression testing with real-world scenarios.
func TestSTTFromJSONFiles(t *testing.T) {
	testsDir := *jsonTestsDir

	// Check if tests directory exists
	if _, err := os.Stat(testsDir); os.IsNotExist(err) {
		t.Skip("tests/ directory not found")
		return
	}

	// Find all JSON files
	files, err := filepath.Glob(filepath.Join(testsDir, "*.json"))
	if err != nil {
		t.Fatalf("failed to glob test files: %v", err)
	}

	if len(files) == 0 {
		t.Skip("no JSON test files found in tests/")
		return
	}

	provider := NewTranscriber(nil)

	for _, file := range files {
		testName := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(testName, func(t *testing.T) {
			t.Parallel()

			testFile, err := LoadTestFile(file)
			if err != nil {
				t.Fatalf("failed to load %s: %v", file, err)
			}

			aircraft := testFile.BuildAircraftMap()

			// A test with a second transcript decodes as vice does, with
			// the retry that an inconclusive first transcript calls for.
			a := provider.Decode(aircraft, testFile.Transcript)
			if retry := testFile.RetryTranscript; retry != nil {
				rd, err := provider.DecodeWithRetry(aircraft, testFile.Transcript, "",
					func() (string, error) { return *retry, nil })
				if err != nil {
					t.Fatal(err)
				}
				a = rd.Attempt
			}
			if *printRules {
				for _, rule := range a.Rules {
					fmt.Println("rule:", rule)
				}
			}
			if !testFile.Matches(a.Decoded, aircraft) {
				t.Errorf("got %q, want %q", a.Decoded, testFile.Expected())
			}
		})
	}
}

// TestHoldInstructions covers holding instructions (7110.65 4-6-1, 4-6-4),
// including a hold at the clearance limit that names no fix.
func TestHoldInstructions(t *testing.T) {
	aircraft := map[string]Aircraft{
		"American 870": {Callsign: "AAL870", State: "arrival", Altitude: 9000,
			Fixes: map[string]string{"Sweet": "SWEET", "Aston": "ASTON"},
			Route: []string{"ASTON", "KJFK"}},
	}
	tests := []struct{ name, transcript, expected string }{
		{"published hold", "American 870 hold west of Aston as published", "AAL870 HASTON"},
		{"minute legs", "American 870 hold west of Aston on the two seven zero radial one minute legs left turns", "AAL870 HASTON/R270/1M/L"},
		{"mile legs", "American 870 hold west of Aston on the two seven zero radial seven mile legs left turns", "AAL870 HASTON/R270/7NM/L"},
		{"mile leg singular", "American 870 hold west of Aston on the two seven zero radial five mile leg", "AAL870 HASTON/R270/5NM/R"},
		{"right turns by default", "American 870 hold west of Aston on the two seven zero radial", "AAL870 HASTON/R270/R"},
		{"cleared to a fix on the route", "American 870 cleared to Aston hold west as published", "AAL870 DASTON HASTON"},
		{"cleared to a fix off the route", "American 870 cleared to Sweet hold west as published", "AAL870 DSWEET HSWEET"},
		{"cleared direct to a fix on the route", "American 870 cleared direct Aston hold west as published", "AAL870 DASTON HASTON"},
		{"cleared to a fix with a hold given", "American 870 cleared to Aston hold west on the two seven zero radial seven mile legs left turns",
			"AAL870 DASTON HASTON/R270/7NM/L"},
	}
	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := provider.DecodeTranscript(aircraft, tt.transcript, ""); got != tt.expected {
				t.Errorf("%q: got %q, want %q", tt.transcript, got, tt.expected)
			}
		})
	}
}

// TestCallsignRequest covers asking the aircraft heard last, whose callsign
// was not understood, to say it.
func TestCallsignRequest(t *testing.T) {
	aircraft := map[string]Aircraft{
		"American 870": {Callsign: "AAL870", State: "arrival", Altitude: 9000},
		"Delta 123":    {Callsign: "DAL123", State: "arrival", Altitude: 7000, LastHeard: true},
	}
	provider := NewTranscriber(nil)
	for _, transcript := range []string{
		"last aircraft say callsign again",
		"last aircraft state callsign",
		"aircraft calling say again your call sign",
	} {
		if got, _ := provider.DecodeTranscript(aircraft, transcript, ""); got != "DAL123 CALLSIGN" {
			t.Errorf("%q: got %q, want %q", transcript, got, "DAL123 CALLSIGN")
		}
	}

	// With a callsign, the request is a misrecognition, and the
	// instructions are for the aircraft named.
	transcript := "American 870 turn left heading one eight zero say callsign again"
	if got, _ := provider.DecodeTranscript(aircraft, transcript, ""); got != "AAL870 L180" {
		t.Errorf("%q: got %q, want %q", transcript, got, "AAL870 L180")
	}

	delta := aircraft["Delta 123"]
	delta.LastHeard = false
	aircraft["Delta 123"] = delta
	if got, _ := provider.DecodeTranscript(aircraft, "last aircraft say callsign again", ""); got != "" {
		t.Errorf("with no aircraft heard: got %q, want silence", got)
	}
}

// TestAlertImmediately covers alerts that tell the pilot to act immediately
// (7110.65 2-1-6, 5-9-7), whose instructions are marked so.
func TestAlertImmediately(t *testing.T) {
	aircraft := map[string]Aircraft{"American 100": {Callsign: "AAL100", State: "arrival", Altitude: 6000}}
	tests := []struct{ transcript, expected string }{
		{"traffic alert American 100 turn right immediately heading two seven zero climb and maintain eight thousand",
			"AAL100 IMMEDIATE R270 C80"},
		{"American 100 traffic alert advise you turn left heading one eight zero immediately", "AAL100 IMMEDIATE L180"},
		// "Immediately" without an alert is an ordinary instruction.
		{"American 100 turn left heading one eight zero immediately", "AAL100 L180"},
		{"correction American 100 traffic alert turn left heading one eight zero immediately", "AAL100 CORRECTION IMMEDIATE L180"},
	}
	provider := NewTranscriber(nil)
	for _, tt := range tests {
		if got, _ := provider.DecodeTranscript(aircraft, tt.transcript, ""); got != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, got, tt.expected)
		}
	}
}

// TestAtFixInstructions covers instructions that take effect at a fix: an
// altitude after a fix in a via clearance or after "maintain ... until"
// (7110.65 4-5-7), and a frequency change (2-1-17).
func TestAtFixInstructions(t *testing.T) {
	fixes := map[string]string{"Geeno": "GEENO", "Baret": "BARET", "Lakeview": "LKV", "Centr": "CENTR"}
	arrival := map[string]Aircraft{"American 100": {Callsign: "AAL100", State: "arrival", Altitude: 17000, Fixes: fixes, STAR: "EAGUL5"}}
	departure := map[string]Aircraft{"American 100": {Callsign: "AAL100", State: "departure", Altitude: 4000, Fixes: fixes, SID: "SKORR5"}}
	tests := []struct {
		aircraft             map[string]Aircraft
		transcript, expected string
	}{
		{arrival, "descend via the EAGUL five arrival except after Geeno maintain one zero thousand", "AAL100 DVS AGEENO/D100"},
		{departure, "climb via SID except after Baret maintain flight level one niner zero", "AAL100 CVS ABARET/C190"},
		{arrival, "maintain one seven thousand until Lakeview then descend and maintain one one thousand", "AAL100 A170 ALKV/D110"},
		{arrival, "contact tower one one eight point one at Centr", "AAL100 ACENTR/TO/118100"},
		{arrival, "at Centr contact tower", "AAL100 ACENTR/TO"},
		{arrival, "contact tower at the final approach fix", "AAL100 AFAF/TO"},
		{arrival, "contact New York approach one two five point seven at Lakeview", "AAL100 ALKV/FC"},
		{arrival, "at Lakeview contact approach", "AAL100 ALKV/FC"},
	}
	provider := NewTranscriber(nil)
	for _, tt := range tests {
		if got, _ := provider.DecodeTranscript(tt.aircraft, "American 100 "+tt.transcript, ""); got != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, got, tt.expected)
		}
	}
}

// TestPilotsDiscretion covers climbs and descents at the pilot's
// discretion (AIM 4-4-10c), including one that follows a speed.
func TestPilotsDiscretion(t *testing.T) {
	aircraft := map[string]Aircraft{
		"American 870": {Callsign: "AAL870", State: "arrival", Altitude: 30000},
	}
	tests := []struct{ name, transcript, expected string }{
		{"descend at discretion", "American 870 descend at pilot's discretion maintain one one thousand", "AAL870 D110/PD"},
		{"discretion first", "American 870 at pilot's discretion descend and maintain one one thousand", "AAL870 D110/PD"},
		{"discretion last", "American 870 descend and maintain one one thousand at pilot's discretion", "AAL870 D110/PD"},
		{"after reaching", "American 870 descend now and maintain flight level two four zero pilot's discretion after reaching flight level two eight zero",
			"AAL870 D240/PD280"},
		{"then after a speed", "American 870 reduce speed to two one zero then descend at pilot's discretion maintain one one thousand",
			"AAL870 S210 TD110/PD"},
	}
	provider := NewTranscriber(nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := provider.DecodeTranscript(aircraft, tt.transcript, ""); got != tt.expected {
				t.Errorf("%q: got %q, want %q", tt.transcript, got, tt.expected)
			}
		})
	}
}
