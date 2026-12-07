// sim/autohandoff.go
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

///////////////////////////////////////////////////////////////////////////
// Automatic handoff processing (AHOP) configuration

// AutoHandoffOp identifies which automatic handoff processing inhibit a
// ConfigureAutoHandoff call applies to.
type AutoHandoffOp int

const (
	// AutoHandoffSite is the site-wide inhibit (STARS 8.8, p. 8-13).
	AutoHandoffSite AutoHandoffOp = iota
	// AutoHandoffTCPBoth and friends are the entering TCP's inhibits (STARS
	// 4.3, p. 4-30).
	AutoHandoffTCPBoth
	AutoHandoffTCPIntrafacility
	AutoHandoffTCPInterfacility
)

// ConfigureAutoHandoff enables or inhibits automatic handoff processing,
// either site-wide or for the entering TCW's primary TCP.
func (s *Sim) ConfigureAutoHandoff(tcw TCW, op AutoHandoffOp, enable bool) (msg string, err error) {
	defer func() {
		if err == nil {
			s.publish()
		}
	}()

	if op == AutoHandoffSite {
		if s.State.AutoHandoffSiteInhibited == !enable {
			return "NO CHANGE", nil
		}
		s.State.AutoHandoffSiteInhibited = !enable
		return "", nil
	}

	// 4.3: the command is rejected if the entering position has no sector or
	// if automatic handoffs are off for the whole site.
	tcp := s.State.PrimaryPositionForTCW(tcw)
	if _, ok := s.State.Controllers[tcp]; !ok {
		return "", ErrIllegalPosition
	}
	if s.State.AutoHandoffSiteInhibited {
		return "", ErrIllegalFunction
	}

	if s.State.AutoHandoffTCPInhibits == nil {
		s.State.AutoHandoffTCPInhibits = make(map[ControlPosition]AutoHandoffInhibit)
	}
	inh := s.State.AutoHandoffTCPInhibits[tcp]
	if op == AutoHandoffTCPBoth || op == AutoHandoffTCPIntrafacility {
		inh.Intrafacility = !enable
	}
	if op == AutoHandoffTCPBoth || op == AutoHandoffTCPInterfacility {
		inh.Interfacility = !enable
	}
	if inh == (AutoHandoffInhibit{}) {
		delete(s.State.AutoHandoffTCPInhibits, tcp)
	} else {
		s.State.AutoHandoffTCPInhibits[tcp] = inh
	}
	return "", nil
}

// autoHandoffDisabledByCondition reports whether a track is ineligible for
// automatic handoff processing for a reason a controller can't reverse: a
// non-discrete beacon code, being suspended, or having been disabled by a
// handoff filter row with the "D" action (STARS 5.1.7, p. 5-15).
func autoHandoffDisabledByCondition(fp *FlightPlan, ac *Aircraft) bool {
	return fp.AutoHandoffInhibitLocked || fp.Suspended || (ac != nil && !ac.Squawk.IsDiscrete())
}

// checkAutoHandoffToggle validates a controller's request to enable or inhibit
// automatic handoffs for a single track (STARS 5.1.7, p. 5-15 and 5.1.20,
// p. 5-38).
func (s *Sim) checkAutoHandoffToggle(fp *FlightPlan, ac *Aircraft) error {
	if s.State.IsExternalController(fp.TrackingController) {
		// Not valid for tracks owned by another facility.
		return av.ErrOtherControllerHasTrack
	}
	if fp.HandoffController != "" || fp.RedirectedHandoff.RedirectedTo != "" {
		return ErrTrackIsBeingHandedOff
	}
	if s.State.AutoHandoffInhibitedForTCW(fp.OwningTCW) || autoHandoffDisabledByCondition(fp, ac) {
		return ErrIllegalFunction
	}
	return nil
}

// AutoHandoffInhibit records which categories of automatic handoff processing
// a TCP has inhibited (STARS 4.3, p. 4-30). The two are reported separately in
// the SSA as "HOPT" and "HOPX".
type AutoHandoffInhibit struct {
	Intrafacility bool
	Interfacility bool
}

// AutoHandoffInhibitedForTCW reports whether intrafacility automatic handoff
// processing is inhibited for the tracks owned by the given TCW, either
// site-wide (STARS 8.8) or for its primary TCP (STARS 4.3).
func (ss *CommonState) AutoHandoffInhibitedForTCW(tcw TCW) bool {
	return ss.AutoHandoffSiteInhibited ||
		ss.AutoHandoffTCPInhibits[ss.PrimaryPositionForTCW(tcw)].Intrafacility
}

// HandoffFilterRegion models one row of the STARS Auto-Handoff Window (DMS
// Sec. 4.7.7, p. 4-185; parameters in Table 4-30, p. 4-187). Each row is a
// handoff filter volume plus a set of "Handoff Conditions"; when a track
// enters the volume and its flight plan matches the conditions, the row's
// Handoff Action fires. Rows are processed in order, first-match-wins.
//
// The shared match criteria (flight type, owning TCP, entry/exit fix,
// scratchpads, requested-level range) are handled by the embedded
// FilterQualifiers, the same vehicle used by Quicklook and FDAM regions. The
// auto-handoff-specific columns (config plan, slave TCPs, A/C type class,
// action, receiver) are added here.
//
// Not modeled from Table 4-30: the Hdg Start / Hdg End true-heading range, and
// the Ext Sector column that accompanies an external HO Rcvr.
type HandoffFilterRegion struct {
	av.AirspaceVolume
	FilterQualifiers

	// ConfigPlan (Config Plan): the configuration plan that must be active for
	// this row to apply; blank means any plan.
	ConfigPlan string `json:"config_plan"`
	// TerminalSector (Terminal Sector): conditions the ConfigPlan match on a
	// specific terminal sector. Parsed and validated but not enforced at
	// runtime, since vice does not model per-terminal-sector plan activation.
	TerminalSector string `json:"terminal_sector"`
	// SlaveTCPs (+ Slave TCPs): when true, a TCP named in "owning_tcp" also
	// matches if it is consolidated to the flight's owning TCP.
	SlaveTCPs bool `json:"slave_tcps"`
	// OwnerTCPs takes over the "owning_tcp" list parsed by the embedded
	// FilterQualifiers, which is left empty: the match needs the SlaveTCPs
	// flag and the current consolidation, so it is made in the Sim rather than
	// by FilterQualifiers.Match.
	OwnerTCPs []ControlPosition
	// ACTypeClass (A/C Type Class): an adapted class from
	// "automatic_handoff_classes"; blank means any.
	ACTypeClass string `json:"actype_class"`
	// HandoffAction (Handoff Action): "I" initiate, "T" transfer, or "D"
	// disable auto-handoff for the track. Mandatory in the real system; we
	// default it to "I". ("A", accept, is not supported.)
	HandoffAction string `json:"handoff_action"`
	// HORcvr (HO Rcvr): the local TCP that receives the handoff or transfer
	// for "I"/"T". Must be blank for "D". External facility receivers are not
	// supported.
	HORcvr ControlPosition `json:"ho_receiver"`
}

type HandoffFilterRegions []HandoffFilterRegion

func (r *HandoffFilterRegion) ValidateTCPs(controlPositions map[TCP]*av.Controller, e *util.ErrorLogger) {
	r.FilterQualifiers.Finalize(controlPositions, e)
	if r.TCPsString != "" {
		e.ErrorString(`"tcps" is not supported for handoff filter regions; use "owning_tcp"`)
	}
	r.TCPs = nil

	// FilterQualifiers validated and parsed "owning_tcp"; take the result over
	// so that the Sim can widen it with "+ Slave TCPs".
	r.OwnerTCPs, r.FilterQualifiers.OwningTCPs = r.FilterQualifiers.OwningTCPs, nil

	// "+ Slave TCPs" qualifies adapted Owning TCPs, so it requires one.
	if r.SlaveTCPs && len(r.OwnerTCPs) == 0 {
		e.ErrorString(`"owning_tcp" must be set when "slave_tcps" is true`)
	}

	// ho_receiver must reference a local position.
	r.HORcvr = ControlPosition(strings.ToUpper(strings.TrimSpace(string(r.HORcvr))))
	validateLocalHORcvr := func() {
		ctrl, ok := controlPositions[TCP(r.HORcvr)]
		if !ok {
			e.ErrorString(`unknown TCP %q in "ho_receiver"`, r.HORcvr)
		} else if ctrl.FacilityIdentifier != "" {
			e.ErrorString(`TCP %q in "ho_receiver" is not a local position`, r.HORcvr)
		}
	}

	r.HandoffAction = strings.ToUpper(strings.TrimSpace(r.HandoffAction))
	if r.HandoffAction == "" {
		r.HandoffAction = "I"
	}
	switch r.HandoffAction {
	case "I", "T":
		if r.HORcvr == "" {
			e.ErrorString(`"ho_receiver" must be specified for handoff_action %q`, r.HandoffAction)
		} else {
			validateLocalHORcvr()
		}
	case "D":
		if r.HORcvr != "" {
			e.ErrorString(`"ho_receiver" must be blank for handoff_action "D"`)
		}
	case "A":
		e.ErrorString(`handoff_action "A" (accept) is not supported`)
	default:
		e.ErrorString(`invalid "handoff_action" %q: must be "I", "T", or "D"`, r.HandoffAction)
	}

	// Terminal Sector must be blank if Config Plan is blank (Table 4-30).
	r.ConfigPlan = strings.ToUpper(strings.TrimSpace(r.ConfigPlan))
	r.TerminalSector = strings.ToUpper(strings.TrimSpace(r.TerminalSector))
	if r.TerminalSector != "" {
		if len(r.TerminalSector) != 1 || r.TerminalSector[0] < 'A' || r.TerminalSector[0] > 'Z' || r.TerminalSector == "T" {
			e.ErrorString(`invalid "terminal_sector" %q: must be a single letter A-Z (not T)`, r.TerminalSector)
		}
		if r.ConfigPlan == "" {
			e.ErrorString(`"terminal_sector" must be blank when "config_plan" is blank`)
		}
	}

	r.ACTypeClass = strings.ToUpper(strings.TrimSpace(r.ACTypeClass))
}

func (r *HandoffFilterRegion) Finalize(loc av.Locator, e *util.ErrorLogger) {
	r.AirspaceVolume.Finalize(loc, e)
}

// qualifies reports whether a track at the given position and altitude
// satisfies this row's owner-independent conditions (volume, config plan, A/C
// type class, and the shared FilterQualifiers). acTypeClasses is the adapted
// "automatic_handoff_classes" map. Owner and slave matching is handled
// separately in the Sim since it needs the current consolidation.
func (r *HandoffFilterRegion) qualifies(p math.Point2LL, alt int, fp *FlightPlan,
	acType, activeConfigPlan string, acTypeClasses map[string][]string,
	significantPoints map[string]SignificantPoint) bool {
	if !r.AirspaceVolume.Inside(p, alt) {
		return false
	}
	if r.ConfigPlan != "" && !strings.EqualFold(r.ConfigPlan, activeConfigPlan) {
		return false
	}
	if !matchACTypeClass(acTypeClasses, r.ACTypeClass, acType) {
		return false
	}
	// FilterQualifiers covers flight type, entry/exit fix, scratchpads,
	// requested-level range, flight rules, and SSR codes. Its "tcps" is
	// rejected for handoff rows and its "owning_tcp" moved to OwnerTCPs, so
	// neither is checked here.
	return r.FilterQualifiers.Match(fp, nil, acType, significantPoints)
}

// processHandoffFilterRegions implements the STARS Auto-Handoff Window (DMS
// Sec. 4.7.7, p. 4-185): when a locally-owned track enters a handoff filter
// volume and matches a row's conditions, the first matching row's Handoff
// Action fires.
func (s *Sim) processHandoffFilterRegions(ac *Aircraft) {
	fp := ac.FlightPlan
	if fp == nil {
		return
	}
	regions := s.State.FacilityAdaptation.Filters.Handoff
	if len(regions) == 0 {
		return
	}

	// Auto-handoff initiate is for locally-owned tracks: a local sector hands
	// the track to another sector. Tracks owned by an external facility are
	// not eligible, nor are ones already in handoff status.
	if !s.State.IsLocalController(fp.TrackingController) ||
		fp.HandoffController != "" || fp.RedirectedHandoff.RedirectedTo != "" {
		return
	}

	// AHOP may be inhibited for the owning position (STARS 4.3, p. 4-30), and
	// some tracks are permanently excluded from it (STARS 5.1.7, p. 5-15).
	if s.State.AutoHandoffInhibitedForTCW(fp.OwningTCW) || autoHandoffDisabledByCondition(fp, ac) {
		return
	}

	if fp.HandoffFilterState == nil {
		fp.HandoffFilterState = make(map[string]bool)
	}

	acType := fp.AircraftType
	activePlan := s.State.ConfigurationId
	acClasses := s.State.FacilityAdaptation.AutomaticHandoffClasses
	sigPts := s.State.FacilityAdaptation.SignificantPoints
	pos := ac.Position()
	alt := int(ac.Altitude())

	firstFired := -1
	for i := range regions {
		region := &regions[i]
		wasInside := fp.HandoffFilterState[region.Id]

		// On entry, both the volume and all conditions must match. Once
		// inside, only the volume determines continued presence, so that an
		// action which changes a qualifying field doesn't immediately toggle
		// the track back out (mirrors FDAM processing).
		var nowInside bool
		if wasInside {
			nowInside = region.AirspaceVolume.Inside(pos, alt)
		} else {
			nowInside = region.qualifies(pos, alt, fp, acType, activePlan, acClasses, sigPts) &&
				s.handoffFilterOwnerMatch(region, fp)
		}
		fp.HandoffFilterState[region.Id] = nowInside

		if nowInside && !wasInside && firstFired == -1 {
			firstFired = i
		}
	}

	if firstFired >= 0 {
		s.applyHandoffFilterAction(&regions[firstFired], fp)
	}
}

// handoffFilterOwnerMatch checks the Owning TCP / "+ Slave TCPs" condition
// (DMS Table 4-30) against the track's current owner.
func (s *Sim) handoffFilterOwnerMatch(region *HandoffFilterRegion, fp *FlightPlan) bool {
	if len(region.OwnerTCPs) == 0 {
		return true
	}
	return slices.ContainsFunc(region.OwnerTCPs, func(tcp ControlPosition) bool {
		// "+" also matches when an adapted Owning TCP is consolidated to the
		// flight's owning TCP (i.e. it is a secondary TCP of the owner's TCW).
		return tcp == fp.TrackingController ||
			(region.SlaveTCPs && s.State.TCWControlsPosition(fp.OwningTCW, tcp))
	})
}

// applyHandoffFilterAction executes a matched row's Handoff Action.
func (s *Sim) applyHandoffFilterAction(region *HandoffFilterRegion, fp *FlightPlan) {
	if region.HandoffAction == "D" {
		// Disable automatic handoff for this track; shows the delta indicator
		// and can't be undone by the controller.
		fp.AutoHandoffInhibited = true
		fp.AutoHandoffInhibitLocked = true
		return
	}

	// A track that a controller disabled for auto-handoff is left alone, as is
	// one whose owner already controls the row's receiver (both are resolved
	// through consolidation before comparing).
	if fp.AutoHandoffInhibited ||
		s.State.ResolveController(region.HORcvr) == s.State.ResolveController(fp.TrackingController) {
		return
	}

	switch region.HandoffAction {
	case "I":
		s.handoffTrack(fp, region.HORcvr)
		// Mark it automatic so that a recall makes the track ineligible for
		// further auto-handoff (STARS 5.1.17, p. 5-33).
		fp.HandoffWasAutomatic = true

	case "T":
		s.eventStream.Post(Event{
			Type:           TransferAcceptedEvent,
			FromController: fp.TrackingController,
			ToController:   region.HORcvr,
			ACID:           fp.ACID,
		})
		s.handOffFlightStrip(fp, region.HORcvr)
		fp.TrackingController = region.HORcvr
		fp.OwningTCW = s.tcwForPosition(region.HORcvr)
	}
}
