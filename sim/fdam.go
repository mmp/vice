// sim/fdam.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

// FDAMRegion defines a Flight Data Auto-Modify filter region. When a
// qualifying track enters the region, entry actions are applied; when it
// exits, exit actions may revert changes.
type FDAMRegion struct {
	av.AirspaceVolume
	FilterQualifiers

	// Entry actions
	NewScratchpad1           string `json:"new_scratchpad_1"`
	AllowScratchpad1Override bool   `json:"allow_scratchpad_1_override"`
	NewScratchpad2           string `json:"new_scratchpad_2"`
	AllowScratchpad2Override bool   `json:"allow_scratchpad_2_override"`

	NewOwnerLeaderDirectionString string `json:"new_owner_leader_direction"`
	NewOwnerLeaderDirection       *math.CardinalOrdinalDirection

	HandoffInitiateTransfer string `json:"handoff_initiate_transfer"` // "I", "T", or "N"
	NewOwnerTCPString       string `json:"new_owner_tcp"`
	NewOwnerTCP             ControlPosition

	NewTCPSpecificLeaderDirectionString string `json:"new_tcp_specific_leader_direction"`
	NewTCPSpecificLeaderDirection       *math.CardinalOrdinalDirection

	ImmediatePointout  bool   `json:"immediate_pointout"`
	PointoutTCPsString string `json:"pointout_tcps"`
	PointoutTCPs       []ControlPosition

	// Exit actions
	RetainOwnerLeaderDirection       bool `json:"retain_owner_leader_direction"`
	RetainTCPSpecificLeaderDirection bool `json:"retain_tcp_specific_leader_direction"`
}

type FDAMRegions []FDAMRegion

// FDAMTrackState tracks per-aircraft state for a single FDAM region so
// that entry/exit transitions and revert-on-exit can be handled.
type FDAMTrackState struct {
	Inside                       bool
	PreEntryOwnerLeaderDirection *math.CardinalOrdinalDirection
}

func (r *FDAMRegion) ValidateTCPs(controlPositions map[TCP]*av.Controller, e *util.ErrorLogger) {
	r.FilterQualifiers.Finalize(controlPositions, e)

	if r.TCPsString != "" {
		e.ErrorString(`"tcps" is not supported for FDAM regions`)
	}
	r.TCPs = nil // FDAM regions don't filter by user position

	r.NewOwnerTCPString = strings.ToUpper(strings.TrimSpace(r.NewOwnerTCPString))
	if r.NewOwnerTCPString != "" {
		tcp := ControlPosition(r.NewOwnerTCPString)
		if _, ok := controlPositions[tcp]; !ok {
			e.ErrorString(`unknown TCP %q in "new_owner_tcp"`, r.NewOwnerTCPString)
		} else {
			r.NewOwnerTCP = tcp
		}
	}

	// Parse pointout TCPs
	if r.PointoutTCPsString != "" {
		for v := range strings.SplitSeq(r.PointoutTCPsString, ",") {
			v = strings.ToUpper(strings.TrimSpace(v))
			if v == "" {
				continue
			}
			tcp := ControlPosition(v)
			if _, ok := controlPositions[tcp]; !ok {
				e.ErrorString(`unknown TCP %q in "pointout_tcps"`, v)
			} else {
				r.PointoutTCPs = append(r.PointoutTCPs, tcp)
			}
		}
	}
	if r.ImmediatePointout && len(r.PointoutTCPs) == 0 {
		e.ErrorString(`"pointout_tcps" must be specified when "immediate_pointout" is true`)
	}
}

func (r *FDAMRegion) Finalize(loc av.Locator, e *util.ErrorLogger) {
	r.AirspaceVolume.Finalize(loc, e)

	parseDirection := func(s, field string) *math.CardinalOrdinalDirection {
		s = strings.ToUpper(strings.TrimSpace(s))
		if s == "" {
			return nil
		}
		dir, err := math.ParseCardinalOrdinalDirection(s)
		if err != nil {
			e.ErrorString("invalid %q: %v", field, err)
			return nil
		}
		return &dir
	}

	r.NewOwnerLeaderDirection = parseDirection(r.NewOwnerLeaderDirectionString, "new_owner_leader_direction")
	r.NewTCPSpecificLeaderDirection = parseDirection(r.NewTCPSpecificLeaderDirectionString, "new_tcp_specific_leader_direction")

	r.HandoffInitiateTransfer = strings.ToUpper(strings.TrimSpace(r.HandoffInitiateTransfer))
	if r.HandoffInitiateTransfer == "" {
		r.HandoffInitiateTransfer = "N"
	}
	if r.HandoffInitiateTransfer != "I" && r.HandoffInitiateTransfer != "T" && r.HandoffInitiateTransfer != "N" {
		e.ErrorString(`invalid "handoff_initiate_transfer" %q: must be "I", "T", or "N"`, r.HandoffInitiateTransfer)
	}
	if r.HandoffInitiateTransfer != "N" && r.NewOwnerTCP == "" {
		e.ErrorString(`"new_owner_tcp" must be specified when "handoff_initiate_transfer" is %q`, r.HandoffInitiateTransfer)
	}

	if r.RetainOwnerLeaderDirection && r.NewOwnerLeaderDirection == nil {
		e.ErrorString(`"retain_owner_leader_direction" requires "new_owner_leader_direction"`)
	}
	if r.RetainTCPSpecificLeaderDirection && r.NewTCPSpecificLeaderDirection == nil {
		e.ErrorString(`"retain_tcp_specific_leader_direction" requires "new_tcp_specific_leader_direction"`)
	}
}

func (r FDAMRegion) Match(p math.Point2LL, alt int, fp *FlightPlan, aircraftType string,
	significantPoints map[string]SignificantPoint) bool {
	// FDAM uses TCPs="ALL" per the DMS manual, so no userPositions filtering
	return r.AirspaceVolume.Inside(p, alt) &&
		r.FilterQualifiers.Match(fp, nil, aircraftType, significantPoints)
}

func (r FDAMRegions) HaveId(s string) bool {
	return slices.ContainsFunc(r, func(r FDAMRegion) bool { return s == r.Id })
}

func (s *Sim) processFDAMRegions(ac *Aircraft) {
	fp := ac.FlightPlan
	if fp == nil {
		return
	}
	if fp.FDAMState == nil {
		fp.FDAMState = make(map[string]*FDAMTrackState)
	}

	acType := fp.AircraftType

	for i := range s.State.FacilityAdaptation.Filters.FDAM {
		region := &s.State.FacilityAdaptation.Filters.FDAM[i]
		if _, disabled := s.DisabledFDAMRegions[region.Id]; disabled {
			continue
		}
		state, exists := fp.FDAMState[region.Id]
		if !exists {
			state = &FDAMTrackState{}
			fp.FDAMState[region.Id] = state
		}

		wasInside := state.Inside
		// For initial entry, both the airspace volume and filter qualifiers
		// must match. Once inside, only the airspace volume determines
		// continued presence; entry actions (e.g. handoff) may change
		// flight plan fields that the qualifiers check against.
		var nowInside bool
		if wasInside {
			nowInside = region.AirspaceVolume.Inside(ac.Position(), int(ac.Altitude()))
		} else {
			nowInside = region.Match(ac.Position(), int(ac.Altitude()), fp, acType,
				s.State.FacilityAdaptation.SignificantPoints)
		}
		state.Inside = nowInside

		if nowInside && !wasInside {
			s.applyFDAMEntryActions(region, fp, state)
		} else if !nowInside && wasInside {
			s.applyFDAMExitActions(region, fp, state)
		}
	}
}

func (s *Sim) applyFDAMEntryActions(region *FDAMRegion, fp *FlightPlan, state *FDAMTrackState) {
	// Save pre-entry state for potential revert on exit.
	state.PreEntryOwnerLeaderDirection = fp.GlobalLeaderLineDirection

	// Scratchpad 1
	if region.NewScratchpad1 != "" {
		if region.AllowScratchpad1Override || fp.Scratchpad == "" {
			if region.NewScratchpad1 == "-" {
				fp.Scratchpad = ""
			} else {
				fp.Scratchpad = region.NewScratchpad1
			}
		}
	}

	// Scratchpad 2
	if region.NewScratchpad2 != "" {
		if region.AllowScratchpad2Override || fp.SecondaryScratchpad == "" {
			if region.NewScratchpad2 == "-" {
				fp.SecondaryScratchpad = ""
			} else {
				fp.SecondaryScratchpad = region.NewScratchpad2
			}
		}
	}

	// Owner leader direction
	if region.NewOwnerLeaderDirection != nil {
		fp.GlobalLeaderLineDirection = region.NewOwnerLeaderDirection
		s.eventStream.Post(Event{
			Type: SetGlobalLeaderLineEvent,
			ACID: fp.ACID,
		})
	}

	// TCP-specific leader direction at each pointout TCP
	if dir := region.NewTCPSpecificLeaderDirection; dir != nil && len(region.PointoutTCPs) > 0 {
		if fp.FDAMLeaderLineDirections == nil {
			fp.FDAMLeaderLineDirections = make(map[ControlPosition]math.CardinalOrdinalDirection)
		}
		for _, tcp := range region.PointoutTCPs {
			fp.FDAMLeaderLineDirections[tcp] = *dir
		}
	}

	// Handoff or transfer
	switch region.HandoffInitiateTransfer {
	case "I":
		if region.NewOwnerTCP != "" {
			s.handoffTrack(fp, region.NewOwnerTCP)
		}
	case "T":
		if region.NewOwnerTCP != "" {
			s.eventStream.Post(Event{
				Type:           TransferAcceptedEvent,
				FromController: fp.TrackingController,
				ToController:   region.NewOwnerTCP,
				ACID:           fp.ACID,
			})
			s.handOffFlightStrip(fp, region.NewOwnerTCP)
			fp.TrackingController = region.NewOwnerTCP
			fp.OwningTCW = s.tcwForPosition(region.NewOwnerTCP)
		}
	}

	// Immediate pointout (force quicklook)
	if region.ImmediatePointout {
		for _, tcp := range region.PointoutTCPs {
			s.eventStream.Post(Event{
				Type:           ForceQLEvent,
				FromController: fp.TrackingController,
				ToController:   tcp,
				ACID:           fp.ACID,
			})
		}
	}
}

func (s *Sim) applyFDAMExitActions(region *FDAMRegion, fp *FlightPlan, state *FDAMTrackState) {
	// Revert owner leader direction if not retained
	if !region.RetainOwnerLeaderDirection && region.NewOwnerLeaderDirection != nil {
		fp.GlobalLeaderLineDirection = state.PreEntryOwnerLeaderDirection
		s.eventStream.Post(Event{
			Type: SetGlobalLeaderLineEvent,
			ACID: fp.ACID,
		})
	}

	// Revert TCP-specific leader directions if not retained
	if !region.RetainTCPSpecificLeaderDirection && region.NewTCPSpecificLeaderDirection != nil {
		for _, tcp := range region.PointoutTCPs {
			delete(fp.FDAMLeaderLineDirections, tcp)
		}
	}

	// Clear saved state
	state.PreEntryOwnerLeaderDirection = nil
}

type FDAMConfigOp int

const (
	FDAMToggleSystem FDAMConfigOp = iota
	FDAMEnableSystem
	FDAMInhibitSystem
	FDAMToggleRegion
	FDAMEnableRegion
	FDAMInhibitRegion
	FDAMQueryStatus
)

func (s *Sim) ConfigureFDAM(op FDAMConfigOp, regionId string) (msg string, err error) {
	defer func() {
		if err == nil {
			s.publish()
		}
	}()

	if len(s.State.FacilityAdaptation.Filters.FDAM) == 0 {
		return "", ErrFDAMNoRegions
	}

	switch op {
	case FDAMToggleSystem:
		s.FDAMSystemInhibited = !s.FDAMSystemInhibited
		return util.Select(s.FDAMSystemInhibited, "FLIGHT-DATA AUTO-MOD PROC OFF", "FLIGHT-DATA AUTO-MOD PROC ON"), nil
	case FDAMEnableSystem:
		s.FDAMSystemInhibited = false
		return "FLIGHT-DATA AUTO-MOD PROC ON", nil
	case FDAMInhibitSystem:
		s.FDAMSystemInhibited = true
		return "FLIGHT-DATA AUTO-MOD PROC OFF", nil
	}

	if s.FDAMSystemInhibited {
		return "", ErrFDAMProcessingOff
	}

	if op == FDAMQueryStatus {
		return s.fdamStatusString(), nil
	}

	if !s.State.FacilityAdaptation.Filters.FDAM.HaveId(regionId) {
		return "", ErrFDAMIllegalArea
	}

	if s.DisabledFDAMRegions == nil {
		s.DisabledFDAMRegions = make(map[string]struct{})
	}

	switch op {
	case FDAMToggleRegion:
		if _, ok := s.DisabledFDAMRegions[regionId]; ok {
			delete(s.DisabledFDAMRegions, regionId)
			return "REGION " + regionId + " ON", nil
		}
		s.DisabledFDAMRegions[regionId] = struct{}{}
		return "REGION " + regionId + " OFF", nil
	case FDAMEnableRegion:
		delete(s.DisabledFDAMRegions, regionId)
		return "REGION " + regionId + " ON", nil
	case FDAMInhibitRegion:
		s.DisabledFDAMRegions[regionId] = struct{}{}
		return "REGION " + regionId + " OFF", nil
	}
	return "", nil
}

func (s *Sim) fdamStatusString() string {
	var enabled, disabled []string
	for _, f := range s.State.FacilityAdaptation.Filters.FDAM {
		if _, ok := s.DisabledFDAMRegions[f.Id]; ok {
			disabled = append(disabled, f.Id)
		} else {
			enabled = append(enabled, f.Id)
		}
	}

	var output string
	appendRegions := func(regions []string, header string) {
		if len(regions) == 0 {
			return
		}
		if output != "" {
			output += "\n"
		}
		output += header + "\n"
		slices.Sort(regions)
		for i, id := range regions {
			if i > 0 && i%5 == 0 {
				output += "\n"
			} else if i > 0 {
				output += " "
			}
			output += id
		}
	}
	appendRegions(enabled, "ENAB FLIGHT-DATA AUTO-MOD FLTRS")
	appendRegions(disabled, "DISAB FLIGHT-DATA AUTO-MOD FLTRS")
	return output
}
