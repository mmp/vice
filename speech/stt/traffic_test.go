// speech/stt/traffic_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"testing"
)

func TestTrafficInSightSTTPatterns(t *testing.T) {
	t.Parallel()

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
	t.Parallel()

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
