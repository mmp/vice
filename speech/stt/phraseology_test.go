// speech/stt/phraseology_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"os"
	"testing"

	"github.com/mmp/vice/aviation/db"
)

// TestMain initializes the aviation database for all tests.
func TestMain(m *testing.M) {
	db.InitDB()
	logToStdout = false
	os.Exit(m.Run())
}

func TestBasicAltitudeCommands(t *testing.T) {
	t.Parallel()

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
			name:       "descend via arrival except maintain speed",
			transcript: "Frontier 900 descend via the Eagul five arrival except maintain speed two five zero",
			aircraft: map[string]Aircraft{
				"Frontier 900": {Callsign: "FFT900", Altitude: 25000, State: "arrival", STAR: "EAGUL5"},
			},
			expected: "FFT900 DVS S250",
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
	t.Parallel()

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

func TestBasicSpeedCommands(t *testing.T) {
	t.Parallel()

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
			name:       "until four mile final",
			transcript: "Alaska 500 maintain one eight zero knots until four mile final",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S180/U4",
		},
		{
			name:       "until a bare distance next to five",
			transcript: "Alaska 500 maintain one eight zero knots until six",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "arrival"},
			},
			expected: "ASA500 S180/U6",
		},
		{
			name:       "until the final approach fix heard as a number",
			transcript: "Alaska 500 maintain one seven zero knots until nine",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "cleared approach", AssignedApproach: "ILS Runway 9",
					Fixes:             map[string]string{"neemoy": "NIMOY", "murmur": "MURMR"},
					ApproachWaypoints: [][]Waypoint{{{Fix: "NIMOY", FAF: true}}}},
			},
			expected: "ASA500 S170/UNIMOY",
		},
		{
			name:       "until a final approach fix that sounds like a distance",
			transcript: "Alaska 500 maintain one seven zero knots until six",
			aircraft: map[string]Aircraft{
				"Alaska 500": {Callsign: "ASA500", State: "cleared approach", AssignedApproach: "ILS Runway 9",
					Fixes:             map[string]string{"sicks": "SIICX"},
					ApproachWaypoints: [][]Waypoint{{{Fix: "SIICX", FAF: true}}}},
			},
			expected: "ASA500 S170/USIICX",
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
	t.Parallel()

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

func TestMachSpeedCommands(t *testing.T) {
	t.Parallel()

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
	t.Parallel()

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
			name:       "approach clearance to a runway with a speed",
			transcript: "Delta 123 cleared approach runway two two left one seven zero knots",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 6000, State: "arrival",
					CandidateApproaches: map[string]string{"ILS Runway 22L": "I22L"}, AssignedApproach: "I22L"},
			},
			expected: "DAL123 CRWY22L S170",
		},
		{
			name:       "approach clearance to a runway without a side, with a speed",
			transcript: "Delta 123 cleared approach runway two two one seven zero knots",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 6000, State: "arrival",
					CandidateApproaches: map[string]string{"ILS Runway 22": "I22"}, AssignedApproach: "I22"},
			},
			expected: "DAL123 CRWY22 S170",
		},
		{
			name:       "named approach clearance with a speed",
			transcript: "Delta 123 cleared ILS runway two two left approach one seven zero knots",
			aircraft: map[string]Aircraft{
				"Delta 123": {Callsign: "DAL123", Altitude: 6000, State: "arrival",
					CandidateApproaches: map[string]string{"ILS Runway 22L": "I22L"}, AssignedApproach: "I22L"},
			},
			expected: "DAL123 CI22L S170",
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

func TestVFRCommands(t *testing.T) {
	t.Parallel()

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

// TestAtAltitude checks instructions to start on leaving or reaching an
// altitude.
func TestAtAltitude(t *testing.T) {
	t.Parallel()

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

// TestPilotsDiscretion covers climbs and descents at the pilot's
// discretion (AIM 4-4-10c), including one that follows a speed.
func TestPilotsDiscretion(t *testing.T) {
	t.Parallel()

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
