// sim/atpa.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"maps"
	"slices"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/util"
)

type ATPAVolumeState struct {
	Disabled bool
}

type ATPARunwayState struct {
	ReducedSeparationDisabled bool
}

func initATPAVolumeState(airports map[av.ICAOAirportCode]*av.Airport) map[av.ICAOAirportCode]map[string]*ATPAVolumeState {
	result := make(map[av.ICAOAirportCode]map[string]*ATPAVolumeState)
	for icao, ap := range airports {
		if len(ap.ATPAVolumes) > 0 {
			result[icao] = make(map[string]*ATPAVolumeState)
			for volId := range ap.ATPAVolumes {
				result[icao][volId] = &ATPAVolumeState{}
			}
		}
	}
	return result
}

func initATPARunwayState(airports map[av.ICAOAirportCode]*av.Airport) map[av.ICAOAirportCode]map[av.RunwayID]*ATPARunwayState {
	result := make(map[av.ICAOAirportCode]map[av.RunwayID]*ATPARunwayState)
	for icao, ap := range airports {
		if len(ap.ATPARunways) > 0 {
			result[icao] = make(map[av.RunwayID]*ATPARunwayState)
			for rwy := range ap.ATPARunways {
				result[icao][rwy] = &ATPARunwayState{}
			}
		}
	}
	return result
}

///////////////////////////////////////////////////////////////////////////
// CommonState methods for ATPA configuration

// FindAirportForATPAVolume returns the airport ICAO code that contains the given volume ID
func (ss *CommonState) FindAirportForATPAVolume(volumeId string) av.ICAOAirportCode {
	for icao, ap := range ss.Airports {
		if _, ok := ap.ATPAVolumes[volumeId]; ok {
			return icao
		}
	}
	return ""
}

// IsATPAVolumeDisabled checks if the given ATPA volume is disabled
func (ss *CommonState) IsATPAVolumeDisabled(volumeId string) bool {
	airport := ss.FindAirportForATPAVolume(volumeId)
	if airport == "" {
		return true // Volume not found, treat as disabled
	}
	if airportState, ok := ss.ATPAVolumeState[airport]; ok {
		if volState, ok := airportState[volumeId]; ok {
			return volState.Disabled
		}
	}
	return true
}

// IsReducedSeparationEnabled reports whether 2.5nm in-trail separation is
// authorized for the runway and has not been inhibited.
func (ss *CommonState) IsReducedSeparationEnabled(icao av.ICAOAirportCode, rwy av.RunwayID) bool {
	state, ok := ss.ATPARunwayState[icao][rwy]
	return ok && ss.Airports[icao].ATPARunways[rwy].ReducedSeparation && !state.ReducedSeparationDisabled
}

type ATPAConfigOp int

const (
	ATPAEnable ATPAConfigOp = iota
	ATPADisable
	ATPAEnableVolume
	ATPADisableVolume
	ATPAEnableReduced25
	ATPADisableReduced25
)

// ConfigureATPA applies a STARS ATPA supervisor command. id is an ATPA
// volume for the volume ops and a runway for the 2.5nm reduced separation
// ops.
func (s *Sim) ConfigureATPA(op ATPAConfigOp, id string) (msg string, err error) {
	defer func() {
		if err == nil {
			s.publish()
		}
	}()

	if len(s.State.ATPAVolumeState) == 0 { // no volumes adapted
		return "", ErrATPADisabled
	}

	// 8.38 Enable/disable ATPA system-wide
	if op == ATPAEnable {
		if s.State.ATPAEnabled {
			return "NO CHANGE", nil
		}

		s.State.ATPAEnabled = true
		// Reset all volume and runway states to defaults
		for _, airportState := range s.State.ATPAVolumeState {
			for _, volState := range airportState {
				volState.Disabled = false
			}
		}
		for _, airportState := range s.State.ATPARunwayState {
			for _, rwyState := range airportState {
				rwyState.ReducedSeparationDisabled = false
			}
		}
		return "ATPA ENABLED", nil
	} else if op == ATPADisable {
		if !s.State.ATPAEnabled {
			return "NO CHANGE", nil
		}
		s.State.ATPAEnabled = false
		return "ATPA INHIBITED", nil
	}

	// All other ops need ATPA enabled.
	if !s.State.ATPAEnabled {
		return "", ErrATPADisabled
	}

	// 8.40: Enable/disable 2.5nm reduced separation for a runway
	if op == ATPAEnableReduced25 || op == ATPADisableReduced25 {
		rwy := av.RunwayID(id)
		icao, ok := util.SeqLookupFunc(slices.Values(util.SortedMapKeys(s.State.Airports)), func(icao av.ICAOAirportCode) bool {
			r, ok := s.State.Airports[icao].ATPARunways[rwy]
			return ok && r.ReducedSeparation
		})
		if !ok {
			return "", ErrRunwayNot25nm
		}
		if !util.SeqContainsFunc(maps.Values(s.State.Airports[icao].ATPAVolumes), func(vol *av.ATPAVolume) bool {
			return vol.Runway == rwy && !s.State.ATPAVolumeState[icao][vol.Id].Disabled
		}) {
			return "", ErrVolumeDisabled
		}

		rwyState := s.State.ATPARunwayState[icao][rwy]
		if op == ATPAEnableReduced25 {
			if !rwyState.ReducedSeparationDisabled {
				return "NO CHANGE", nil
			}
			rwyState.ReducedSeparationDisabled = false
			return id + " 2.5 ENABLED", nil
		}
		if rwyState.ReducedSeparationDisabled {
			return "NO CHANGE", nil
		}
		rwyState.ReducedSeparationDisabled = true
		return id + " 2.5 INHIBITED", nil
	}

	// 8.39: Enable/disable ATPA approach volume
	airport := s.State.FindAirportForATPAVolume(id)
	if airport == "" {
		return "", ErrInvalidVolumeId
	}
	vol := s.State.Airports[airport].ATPAVolumes[id]
	volState := s.State.ATPAVolumeState[airport][id]

	if op == ATPAEnableVolume {
		if !volState.Disabled {
			return "NO CHANGE", nil
		}
		volState.Disabled = false
		// Its runway's 2.5nm reduced separation returns to the adapted status.
		s.State.ATPARunwayState[airport][vol.Runway].ReducedSeparationDisabled = false
		return id + " ENABLED", nil
	}
	if volState.Disabled {
		return "NO CHANGE", nil
	}
	volState.Disabled = true
	return id + " INHIBITED", nil
}
