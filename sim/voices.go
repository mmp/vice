// sim/voices.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/util"
)

// AirlineVoices maps airline ICAO codes (or comma-separated codes) to voice names.
// "default" is used for callsigns that don't match any specific airline.
// Edit this map to customize which voices are used for each airline.
var AirlineVoices = map[string][]string{
	"default": {
		"af_alloy", "af_aoede", "af_bella", "af_heart", "af_nova", "af_kore",
		"af_river", "af_sarah", "af_sky", "am_adam", "am_echo", "am_eric", "am_fenrir", "am_liam",
		"am_michael", "am_onyx", "am_puck",
	},
	"BAW,VIR,DLH,KQA": {
		"bf_alice", "bf_emma", "bf_isabella", "bf_lily",
		"bm_daniel", "bm_fable", "bm_george", "bm_lewis",
	},
	"AMX,IBE": {
		"ef_dora", "em_alex",
	},
	"AFR": {
		"ff_siwis",
	},
	"ITY,LOT": {
		"if_sara", "im_nicola",
	},
	"TAP,TAM,ELY": {
		"pf_dora", "pm_alex", "pm_santa",
	},
	"AIC": {
		"hf_alpha", "hf_beta", "hm_omega", "hm_psi",
	},
	"JAL,ANA,KAL": {
		"jf_alpha", "jf_gongitsune", "jf_nezumi", "jf_tebukuro", "jm_kumo",
	},
	"CAL,CCA,CES,CSN,CXA,SIA": {
		"zf_xiaobei", "zf_xiaoni", "zf_xiaoxiao", "zm_yunjian", "zm_yunxi", "zm_yunxia", "zm_yunyang",
	},
}

// VoiceAssigner manages the pool of available TTS voice names and assigns them
// to aircraft callsigns. Each aircraft gets a consistent voice throughout
// the session.
type VoiceAssigner struct {
	// Same keys as AirlineVoices, shuffled and consumed FIFO.
	VoicePools map[string][]string
	// Callsign -> voice name mapping
	AircraftVoices map[av.ADSBCallsign]string
}

// NewVoiceAssigner creates a new VoiceAssigner with airline-based voice pools.
// Each pool is a shuffled copy of AirlineVoices' list: every sim on a server
// makes one, so shuffling the shared lists in place would race.
func NewVoiceAssigner(r *rand.Rand) *VoiceAssigner {
	va := &VoiceAssigner{
		VoicePools:     make(map[string][]string, len(AirlineVoices)),
		AircraftVoices: make(map[av.ADSBCallsign]string),
	}

	for callsigns, voices := range util.SortedMap(AirlineVoices) {
		voices = slices.Clone(voices)
		rand.ShuffleSlice(voices, r)
		va.VoicePools[callsigns] = voices
	}

	return va
}

// GetVoice returns the voice name assigned to an aircraft, assigning one if needed.
func (va *VoiceAssigner) GetVoice(callsign av.ADSBCallsign, r *rand.Rand) string {
	// Check if already assigned
	if voiceName, ok := va.AircraftVoices[callsign]; ok {
		return voiceName
	}

	getVoice := func(callsigns string) string {
		voices := va.VoicePools[callsigns]
		if len(voices) == 0 {
			voices = slices.Clone(AirlineVoices[callsigns])
			rand.ShuffleSlice(voices, r)
		}

		voice := voices[0]
		va.VoicePools[callsigns] = voices[1:]
		va.AircraftVoices[callsign] = voice
		return voice
	}

	if len(callsign) > 3 {
		icao := string(callsign[:3])
		for callsigns := range va.VoicePools {
			if util.SeqContains(strings.SplitSeq(callsigns, ","), icao) {
				return getVoice(callsigns)
			}
		}
	}

	return getVoice("default")
}

// GetReadbackVoice returns the voice to use for the aircraft's radio
// transmissions, assigning one if it doesn't have a voice yet.
func (s *Sim) GetReadbackVoice(callsign av.ADSBCallsign) string {
	return s.VoiceAssigner.GetVoice(callsign, s.textRand)
}
