// speech/stt/phraseology_lateral_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"testing"
)

func TestBasicHeadingCommands(t *testing.T) {
	t.Parallel()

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
			name:       "expedite the turn before the heading",
			transcript: "American 123 expedite the right turn heading three one zero",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Heading: 250},
			},
			expected: "AAL123 R310/X",
		},
		{
			name:       "expedite the turn after the heading",
			transcript: "American 123 turn left heading two seven zero expedite the turn",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Heading: 300},
			},
			expected: "AAL123 L270/X",
		},
		{
			name:       "expedite a turn direct",
			transcript: "American 123 expedite right hand turn direct rusty",
			aircraft: map[string]Aircraft{
				"American 123": {Callsign: "AAL123", State: "arrival", Fixes: map[string]string{"rusty": "RUSTY"}},
			},
			expected: "AAL123 RDRUSTY/X",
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

func TestHeadingVsDegreesDisambiguation(t *testing.T) {
	t.Parallel()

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

func TestNavigationCommands(t *testing.T) {
	t.Parallel()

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
	t.Parallel()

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

// TestProceedDirectDistantFixes checks "direct <fix>" commands for fixes
// anywhere along the route. (This is a regression test for NCT Area D, where
// distance culling used to drop far-away exit fixes from the candidate map so
// that e.g. "direct Susie" fuzzy-matched the nearby SSTIK instead of SUSEY.)
func TestProceedDirectDistantFixes(t *testing.T) {
	t.Parallel()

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
	t.Parallel()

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

// A fix that the aircraft knows only from an approach, or from its STAR's
// transition to the approach's runway, is a direct only along that
// approach: the transmission has to name it.
func TestDirectToApproachFix(t *testing.T) {
	t.Parallel()

	aircraft := map[string]Aircraft{
		"Delta 409": {
			Callsign: "DAL409",
			State:    "arrival",
			STAR:     "GLAVN2",
			Fixes:    map[string]string{"stern": "STHRN"},
			CandidateApproaches: map[string]string{
				"ILS Runway 9R": "I9R", "ILS Runway 8L": "I8L", "RNAV Runway 9R": "R9R",
			},
			CandidateVisualApproaches: map[string]string{"visual approach runway niner right": "9R"},
			ApproachFixes: map[string]map[string]string{
				"I9R": {"yabba": "YABBA", "navvy": "NAVVY"},
				"I8L": {"gangg": "GANGG"},
				"R9R": {"topsy": "TOPSY"},
			},
		},
	}
	provider := NewTranscriber(nil)
	for _, tt := range []struct {
		transcript string
		expected   string
	}{
		{"Delta 409 expect ILS runway niner right cleared direct yabba", "DAL409 EI9R DYABBA"},
		{"Delta 409 cleared direct yabba", "DAL409 SAYAGAIN/FIX"},
		{"Delta 409 expect ILS runway eight left cleared direct yabba", "DAL409 EI8L SAYAGAIN/FIX"},
		{"Delta 409 expect the visual approach runway niner right direct topsy", "DAL409 EVA9R DTOPSY"},
		{"Delta 409 cleared direct stern", "DAL409 DSTHRN"},
	} {
		result, err := provider.DecodeTranscript(aircraft, tt.transcript, "")
		if err != nil {
			t.Errorf("%q: unexpected error: %v", tt.transcript, err)
		} else if result != tt.expected {
			t.Errorf("%q: got %q, want %q", tt.transcript, result, tt.expected)
		}
	}
}

func TestJoinCommands(t *testing.T) {
	t.Parallel()

	ac := func() map[string]Aircraft {
		return map[string]Aircraft{
			"American 870": {
				Callsign:            "AAL870",
				Altitude:            11000,
				State:               "arrival",
				STAR:                "CAMRN4",
				Fixes:               map[string]string{"wavey": "WAVEY", "camrn": "CAMRN"},
				CandidateApproaches: map[string]string{"ILS Runway 22L": "I22L", "RNAV Runway 22R": "R22R"},
				AssignedApproach:    "ILS Runway 22L",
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
		{"intercept the expected approach", "American 870 intercept the ILS runway two two left approach", "AAL870 I"},
		{"heading to intercept another approach", "American 870 turn left heading one two zero intercept the RNAV runway two two right approach",
			"AAL870 L120 IR22R"},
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

// TestHoldInstructions covers holding instructions (7110.65 4-6-1, 4-6-4),
// including a hold at the clearance limit that names no fix.
func TestHoldInstructions(t *testing.T) {
	t.Parallel()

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

// TestAtFixInstructions covers instructions that take effect at a fix: an
// altitude after a fix in a via clearance or after "maintain ... until"
// (7110.65 4-5-7), and a frequency change (2-1-17).
func TestAtFixInstructions(t *testing.T) {
	t.Parallel()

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
