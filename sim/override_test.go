// sim/override_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package sim

import (
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
)

func newOverrideTestSim() *Sim {
	s := NewTestSim(testLogger())
	s.STARSComputer = makeSTARSComputer("TEST")
	s.LocalCodePool = av.MakeLocalSquawkCodePool(av.LocalSquawkCodePoolSpecifier{})
	s.ERAMComputer = makeERAMComputer("ZNY", s.LocalCodePool)
	s.State.Controllers = map[ControlPosition]*av.Controller{
		"1A":  {Position: "1A", FacilityIdentifier: ""},
		"2B":  {Position: "2B", FacilityIdentifier: ""},
		"3C":  {Position: "3C", FacilityIdentifier: ""},
		"4D":  {Position: "4D", FacilityIdentifier: ""},
		"2V":  {Position: "2V", FacilityIdentifier: ""},
		"C12": {Position: "12", FacilityIdentifier: "C"},
	}
	s.State.CurrentConsolidation = map[TCW]*TCPConsolidation{
		"1A": {PrimaryTCP: "1A"},
		"2B": {PrimaryTCP: "2B"},
		"3C": {PrimaryTCP: "3C"},
		"4D": {PrimaryTCP: "4D"},
	}
	s.ScenarioDefaultConsolidation = PositionConsolidation{
		"1A": {"2B", "3C", "4D"},
	}
	s.ControlPositions = s.State.Controllers
	return s
}

func addOverrideTestTrack(s *Sim, acid ACID, owner TCP, sq av.Squawk) (*Aircraft, *FlightPlan) {
	ac := MakeTestAircraft(av.ADSBCallsign(acid), "22L")
	ac.Squawk = sq
	fp := &FlightPlan{
		ACID:               acid,
		PlanType:           LocalNonEnroute,
		Rules:              av.FlightRulesIFR,
		AssignedSquawk:     sq,
		TrackingController: owner,
		OwningTCW:          TCW(owner),
		AircraftType:       "B738",
	}
	ac.AssociateFlightPlan(fp)
	s.Aircraft[ac.ADSBCallsign] = ac
	return ac, fp
}

func TestCommandLogicOverrideModifyAndDelete(t *testing.T) {
	s := newOverrideTestSim()
	_, fp := addOverrideTestTrack(s, "AAL123", "1A", 0o1234)

	var spec FlightPlanSpecifier
	spec.Scratchpad.Set("TST")
	if err := s.ModifyFlightPlan("2B", "AAL123", spec, NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Fatalf("ModifyFlightPlan without override: got %v, want ErrOtherControllerHasTrack", err)
	}
	if err := s.ModifyFlightPlan("2B", "AAL123", spec, WithCommandOverride); err != nil {
		t.Fatalf("ModifyFlightPlan with override: %v", err)
	}
	if fp.Scratchpad != "TST" {
		t.Errorf("scratchpad = %q, want TST", fp.Scratchpad)
	}

	if err := s.DeleteFlightPlan("2B", "AAL123", NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Fatalf("DeleteFlightPlan without override: got %v, want ErrOtherControllerHasTrack", err)
	}
	if err := s.DeleteFlightPlan("2B", "AAL123", WithCommandOverride); err != nil {
		t.Fatalf("DeleteFlightPlan with override: %v", err)
	}
	if s.Aircraft["AAL123"].IsAssociated() {
		t.Errorf("aircraft still associated after overridden DeleteFlightPlan")
	}
}

func TestCommandLogicOverrideHandoffRedirectAndForceAccept(t *testing.T) {
	s := newOverrideTestSim()
	_, fp := addOverrideTestTrack(s, "AAL123", "1A", 0o1234)

	// 5.1.9: Third-party handoff without override fails; with override succeeds,
	// including handing off an unowned track to ourselves.
	if err := s.HandoffTrack("2B", "AAL123", "3C", NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Fatalf("HandoffTrack without override: got %v, want ErrOtherControllerHasTrack", err)
	}
	// Cannot hand off a track to the position that already owns it.
	if err := s.HandoffTrack("2B", "AAL123", "1A", WithCommandOverride); err != av.ErrInvalidController {
		t.Fatalf("HandoffTrack to current owner with override: got %v, want ErrInvalidController", err)
	}
	if err := s.HandoffTrack("2B", "AAL123", "2B", WithCommandOverride); err != nil {
		t.Fatalf("HandoffTrack third-party to self with override: %v", err)
	}
	if fp.HandoffController != "2B" {
		t.Fatalf("HandoffController = %q, want 2B", fp.HandoffController)
	}

	// 5.1.18: Redirect handoff by a third party (3C) fails without override,
	// succeeds with override (including redirecting to self), but refuses
	// redirecting to the current receiver (2B) or owner (1A).
	if err := s.RedirectHandoff("3C", "AAL123", "3C", NoCommandOverride); err != av.ErrNotBeingHandedOffToMe {
		t.Fatalf("RedirectHandoff without override: got %v, want ErrNotBeingHandedOffToMe", err)
	}
	if err := s.RedirectHandoff("3C", "AAL123", "2B", WithCommandOverride); err != av.ErrInvalidController {
		t.Fatalf("RedirectHandoff to current receiver: got %v, want ErrInvalidController", err)
	}
	if err := s.RedirectHandoff("3C", "AAL123", "3C", WithCommandOverride); err != nil {
		t.Fatalf("RedirectHandoff with override: %v", err)
	}
	if fp.RedirectedHandoff.RedirectedTo != "3C" {
		t.Fatalf("RedirectedTo = %q, want 3C", fp.RedirectedHandoff.RedirectedTo)
	}
	if len(fp.RedirectedHandoff.Redirector) != 1 || fp.RedirectedHandoff.Redirector[0] != "2B" {
		t.Fatalf("Redirector = %v, want [2B]", fp.RedirectedHandoff.Redirector)
	}

	// 5.1.10: Force-accept redirected handoff by 4D (neither receiver 3C nor last redirector 2B).
	if err := s.AcceptRedirectedHandoff("4D", "AAL123", NoCommandOverride); err != av.ErrNotBeingHandedOffToMe {
		t.Fatalf("AcceptRedirectedHandoff without override: got %v, want ErrNotBeingHandedOffToMe", err)
	}
	if err := s.AcceptRedirectedHandoff("4D", "AAL123", WithCommandOverride); err != nil {
		t.Fatalf("AcceptRedirectedHandoff with override: %v", err)
	}
	if fp.TrackingController != "3C" || fp.OwningTCW != "3C" {
		t.Errorf("after force-accept redirected handoff: tracking=%q owner=%q, want 3C/3C",
			fp.TrackingController, fp.OwningTCW)
	}

	// STARS 5.1.10: Force-accept regular handoff (3C -> 1A) by 2B transfers ownership to 1A.
	if err := s.HandoffTrack("3C", "AAL123", "1A", NoCommandOverride); err != nil {
		t.Fatalf("HandoffTrack 3C->1A: %v", err)
	}
	if err := s.AcceptHandoff("2B", "AAL123", NoCommandOverride); err != av.ErrNotBeingHandedOffToMe {
		t.Fatalf("AcceptHandoff without override: got %v, want ErrNotBeingHandedOffToMe", err)
	}
	if err := s.AcceptHandoff("2B", "AAL123", WithCommandOverride); err != nil {
		t.Fatalf("AcceptHandoff with override: %v", err)
	}
	if fp.TrackingController != "1A" || fp.OwningTCW != "1A" {
		t.Errorf("after force-accept handoff: tracking=%q owner=%q, want 1A/1A",
			fp.TrackingController, fp.OwningTCW)
	}
}

func TestERAMAcceptHandoffOverride(t *testing.T) {
	s := newOverrideTestSim()
	for _, ctrl := range s.State.Controllers {
		ctrl.ERAMFacility = true
	}
	_, fp := addOverrideTestTrack(s, "AAL123", "1A", 0o1234)
	fp.PlanType = RemoteEnroute

	// 1A hands off to 2B; 3C accepts with /OK and takes control itself,
	// posting HandoffOverride so 1A shows K-3C (ERAM Table 5-4).
	if err := s.HandoffTrack("1A", "AAL123", "2B", NoCommandOverride); err != nil {
		t.Fatalf("HandoffTrack 1A->2B: %v", err)
	}
	// Current owner 1A cannot accept its own track with /OK.
	if err := s.AcceptHandoff("1A", "AAL123", WithCommandOverride); err != av.ErrNotBeingHandedOffToMe {
		t.Fatalf("owner AcceptHandoff with override: got %v, want ErrNotBeingHandedOffToMe", err)
	}

	sub := s.eventStream.Subscribe()
	if err := s.AcceptHandoff("3C", "AAL123", WithCommandOverride); err != nil {
		t.Fatalf("ERAM AcceptHandoff with override: %v", err)
	}
	events := sub.Get()
	sub.Unsubscribe()

	if fp.TrackingController != "3C" || fp.OwningTCW != "3C" {
		t.Errorf("after ERAM /OK accept: tracking=%q owner=%q, want 3C/3C",
			fp.TrackingController, fp.OwningTCW)
	}
	var found bool
	for _, e := range events {
		if e.Type == AcceptedHandoffEvent && e.ACID == "AAL123" {
			found = true
			if e.FromController != "1A" || e.ToController != "3C" || !e.HandoffOverride {
				t.Errorf("AcceptedHandoffEvent = %+v, want 1A->3C with HandoffOverride=true", e)
			}
		}
	}
	if !found {
		t.Errorf("no AcceptedHandoffEvent posted")
	}

	// Designated receiver accepting with /OK also posts HandoffOverride.
	if err := s.HandoffTrack("3C", "AAL123", "2B", NoCommandOverride); err != nil {
		t.Fatalf("HandoffTrack 3C->2B: %v", err)
	}
	sub = s.eventStream.Subscribe()
	if err := s.AcceptHandoff("2B", "AAL123", WithCommandOverride); err != nil {
		t.Fatalf("ERAM receiver AcceptHandoff with override: %v", err)
	}
	events = sub.Get()
	sub.Unsubscribe()

	if fp.TrackingController != "2B" || fp.OwningTCW != "2B" {
		t.Errorf("after receiver /OK accept: tracking=%q owner=%q, want 2B/2B",
			fp.TrackingController, fp.OwningTCW)
	}
	found = false
	for _, e := range events {
		if e.Type == AcceptedHandoffEvent && e.ACID == "AAL123" {
			found = true
			if !e.HandoffOverride {
				t.Errorf("receiver /OK accept: HandoffOverride=false, want true")
			}
		}
	}
	if !found {
		t.Errorf("no AcceptedHandoffEvent posted for receiver /OK accept")
	}

	// Pending inbound owner (consolidated secondary TCP) accepting with /OK
	// keeps the designated inbound position rather than falling back to the
	// TCW's primary position.
	s.State.Controllers["2C"] = &av.Controller{Position: "2C", ERAMFacility: true}
	s.State.CurrentConsolidation["2B"].SecondaryTCPs = []SecondaryTCP{{TCP: "2C"}}
	fp.TrackingController = "C12"
	fp.OwningTCW = "C12"
	fp.HandoffController = ""
	fp.LastLocalController = ""
	fp.InboundHandoffController = "2C"
	if err := s.AcceptHandoff("2B", "AAL123", WithCommandOverride); err != nil {
		t.Fatalf("pending inbound /OK accept: %v", err)
	}
	if fp.TrackingController != "2C" || fp.OwningTCW != "2B" {
		t.Errorf("after pending inbound /OK accept: tracking=%q owner=%q, want 2C/2B",
			fp.TrackingController, fp.OwningTCW)
	}
}

func TestCommandLogicOverrideRepositionActivateAndInterfacilityVFR(t *testing.T) {
	s := newOverrideTestSim()
	_, fp := addOverrideTestTrack(s, "AAL123", "1A", 0o1234)

	// 5.7.3: Reposition unowned track to unsupported DB preserves original owner.
	pos := math.Point2LL{-73, 40}
	if err := s.RepositionTrack("2B", "AAL123", "", pos, NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Fatalf("RepositionTrack without override: got %v, want ErrOtherControllerHasTrack", err)
	}
	if err := s.RepositionTrack("2B", "AAL123", "", pos, WithCommandOverride); err != nil {
		t.Fatalf("RepositionTrack with override: %v", err)
	}
	if fp.OwningTCW != "1A" || fp.Location != pos {
		t.Errorf("after overridden reposition: owner=%q loc=%v, want 1A / %v", fp.OwningTCW, fp.Location, pos)
	}

	// 5.4.2: Activate unowned pending FP on an unassociated track.
	unassocAC := MakeTestAircraft("N999", "22L")
	s.Aircraft[unassocAC.ADSBCallsign] = unassocAC
	pendingFP := &FlightPlan{
		ACID:               "DAL500",
		PlanType:           LocalNonEnroute,
		TrackingController: "1A",
		OwningTCW:          "1A",
		Suspended:          true,
	}
	s.STARSComputer.FlightPlans = append(s.STARSComputer.FlightPlans, pendingFP)
	if err := s.ActivateFlightPlan("2B", "N999", "DAL500", nil, NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Fatalf("ActivateFlightPlan without override: got %v, want ErrOtherControllerHasTrack", err)
	}
	if err := s.ActivateFlightPlan("2B", "N999", "DAL500", nil, WithCommandOverride); err != nil {
		t.Fatalf("ActivateFlightPlan with override: %v", err)
	}
	if !unassocAC.IsAssociated() || unassocAC.FlightPlan.ACID != "DAL500" {
		t.Errorf("expected N999 associated with DAL500")
	}

	// 5.5.13: Create interfacility VFR FP for unowned local VFR track.
	_, vfrFP := addOverrideTestTrack(s, "N123V", "1A", 0o0401)
	vfrFP.Rules = av.FlightRulesVFR
	vfrFP.Scratchpad = "JFK"
	if err := s.CreateInterfacilityVFR("2B", "N123V", false, 5500, NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Fatalf("CreateInterfacilityVFR without override: got %v, want ErrOtherControllerHasTrack", err)
	}
	if err := s.CreateInterfacilityVFR("2B", "N123V", false, 5500, WithCommandOverride); err != nil {
		t.Fatalf("CreateInterfacilityVFR with override: %v", err)
	}
	created := s.STARSComputer.lookupFlightPlanByACID("N123V")
	if created == nil || created.OwningTCW != "1A" || created.PlanType != LocalEnroute {
		t.Errorf("created interfacility VFR FP = %+v, want LocalEnroute owned by 1A", created)
	}
}

func TestCommandLogicOverrideRedirectRecordsDisplacedReceiver(t *testing.T) {
	s := newOverrideTestSim()
	_, fp := addOverrideTestTrack(s, "AAL123", "1A", 0o1234)

	if err := s.HandoffTrack("1A", "AAL123", "2B", NoCommandOverride); err != nil {
		t.Fatalf("HandoffTrack 1A->2B: %v", err)
	}
	// 3C override-redirects 1A->2B to 4D: displaced receiver 2B is recorded as redirector.
	if err := s.RedirectHandoff("3C", "AAL123", "4D", WithCommandOverride); err != nil {
		t.Fatalf("RedirectHandoff 3C override to 4D: %v", err)
	}
	if len(fp.RedirectedHandoff.Redirector) != 1 || fp.RedirectedHandoff.Redirector[0] != "2B" {
		t.Fatalf("Redirector = %v, want [2B]", fp.RedirectedHandoff.Redirector)
	}
	if fp.RedirectedHandoff.RedirectedTo != "4D" || fp.HandoffController != "2B" {
		t.Fatalf("RedirectedTo=%q HandoffController=%q, want 4D/2B", fp.RedirectedHandoff.RedirectedTo, fp.HandoffController)
	}
	// 3C is not the redirector and cannot recall without override.
	if err := s.AcceptRedirectedHandoff("3C", "AAL123", NoCommandOverride); err != av.ErrNotBeingHandedOffToMe {
		t.Fatalf("3C recall without override: got %v, want ErrNotBeingHandedOffToMe", err)
	}
	// 2B recalls and reverts to a normal handoff 1A->2B.
	if err := s.AcceptRedirectedHandoff("2B", "AAL123", NoCommandOverride); err != nil {
		t.Fatalf("2B recall: %v", err)
	}
	if fp.HandoffController != "2B" || fp.RedirectedHandoff.RedirectedTo != "" || len(fp.RedirectedHandoff.Redirector) != 0 {
		t.Fatalf("after 2B recall: HandoffController=%q RedirectedHandoff=%+v, want 2B / empty",
			fp.HandoffController, fp.RedirectedHandoff)
	}
	// Redirect again with override and verify redirecting back to 2B falls back to 1A->2B.
	if err := s.RedirectHandoff("3C", "AAL123", "4D", WithCommandOverride); err != nil {
		t.Fatalf("second RedirectHandoff: %v", err)
	}
	if err := s.RedirectHandoff("4D", "AAL123", "2B", NoCommandOverride); err != nil {
		t.Fatalf("4D fallback redirect to 2B: %v", err)
	}
	if fp.HandoffController != "2B" || fp.RedirectedHandoff.RedirectedTo != "" {
		t.Fatalf("after fallback: HandoffController=%q RedirectedTo=%q, want 2B / empty",
			fp.HandoffController, fp.RedirectedHandoff.RedirectedTo)
	}
}

func TestCommandLogicOverrideRedirectAutoAcceptUpdate(t *testing.T) {
	s := newOverrideTestSim()
	addOverrideTestTrack(s, "AAL123", "1A", 0o1234)

	// Handoff to virtual local controller 2V schedules auto-accept.
	if err := s.HandoffTrack("1A", "AAL123", "2V", NoCommandOverride); err != nil {
		t.Fatalf("HandoffTrack 1A->2V: %v", err)
	}
	if _, ok := s.Handoffs["AAL123"]; !ok {
		t.Fatalf("expected auto-accept entry for virtual receiver 2V")
	}
	// Override redirect to same virtual receiver 2V is rejected.
	if err := s.RedirectHandoff("3C", "AAL123", "2V", WithCommandOverride); err != av.ErrInvalidController {
		t.Fatalf("RedirectHandoff to same virtual receiver: got %v, want ErrInvalidController", err)
	}
	// Override redirect from virtual 2V to human 2B deletes the stale auto-accept entry.
	if err := s.RedirectHandoff("3C", "AAL123", "2B", WithCommandOverride); err != nil {
		t.Fatalf("RedirectHandoff 3C override to 2B: %v", err)
	}
	if _, ok := s.Handoffs["AAL123"]; ok {
		t.Fatalf("stale auto-accept entry remained after redirect to human 2B")
	}
	// Fallback redirect from 2B back to virtual 2V restores the auto-accept entry.
	if err := s.RedirectHandoff("2B", "AAL123", "2V", NoCommandOverride); err != nil {
		t.Fatalf("RedirectHandoff 2B fallback to 2V: %v", err)
	}
	if _, ok := s.Handoffs["AAL123"]; !ok {
		t.Fatalf("expected auto-accept entry to be rescheduled after fallback to virtual 2V")
	}

	// Recall from virtual 2V back to human 2B removes the auto-accept entry.
	if err := s.HandoffTrack("1A", "AAL123", "2B", NoCommandOverride); err != nil {
		t.Fatalf("HandoffTrack 1A->2B: %v", err)
	}
	if err := s.RedirectHandoff("2B", "AAL123", "2V", NoCommandOverride); err != nil {
		t.Fatalf("RedirectHandoff 2B->2V: %v", err)
	}
	if _, ok := s.Handoffs["AAL123"]; !ok {
		t.Fatalf("expected auto-accept entry for redirected virtual receiver 2V")
	}
	if err := s.AcceptRedirectedHandoff("2B", "AAL123", NoCommandOverride); err != nil {
		t.Fatalf("2B recall from virtual 2V: %v", err)
	}
	if _, ok := s.Handoffs["AAL123"]; ok {
		t.Fatalf("expected auto-accept entry deleted after recall to human 2B")
	}
}

func TestCommandLogicOverrideForceAcceptExternalPreservesLastLocal(t *testing.T) {
	s := newOverrideTestSim()
	_, fp := addOverrideTestTrack(s, "AAL123", "1A", 0o1234)
	fp.PlanType = RemoteEnroute
	fp.LastLocalController = "1A"

	if err := s.HandoffTrack("1A", "AAL123", "C12", NoCommandOverride); err != nil {
		t.Fatalf("HandoffTrack 1A->C12: %v", err)
	}
	if err := s.AcceptHandoff("2B", "AAL123", WithCommandOverride); err != nil {
		t.Fatalf("AcceptHandoff override by 2B: %v", err)
	}
	if fp.TrackingController != "C12" {
		t.Fatalf("TrackingController = %q, want C12", fp.TrackingController)
	}
	if fp.LastLocalController != "1A" {
		t.Fatalf("LastLocalController = %q, want 1A", fp.LastLocalController)
	}
	// Previous local owner 1A can still modify the handed-out track.
	var spec FlightPlanSpecifier
	spec.Scratchpad.Set("EXT")
	if err := s.ModifyFlightPlan("1A", "AAL123", spec, NoCommandOverride); err != nil {
		t.Fatalf("ModifyFlightPlan by former local owner 1A: %v", err)
	}
}

func TestDeleteFlightPlanDeletesPendingWhenActiveOwnedByOther(t *testing.T) {
	s := newOverrideTestSim()
	ac, fp := addOverrideTestTrack(s, "N123", "1A", 0o0401)
	fp.Rules = av.FlightRulesVFR
	fp.Scratchpad = "JFK"

	// Create pending interfacility VFR plan sharing ACID N123.
	if err := s.CreateInterfacilityVFR("1A", "N123", false, 5500, NoCommandOverride); err != nil {
		t.Fatalf("CreateInterfacilityVFR: %v", err)
	}

	// 2B deleting N123 without override deletes the pending plan while leaving 1A's active track.
	if err := s.DeleteFlightPlan("2B", "N123", NoCommandOverride); err != nil {
		t.Fatalf("DeleteFlightPlan pending plan by 2B: %v", err)
	}
	if s.STARSComputer.lookupFlightPlanByACID("N123") != nil {
		t.Fatalf("expected pending flight plan N123 to be deleted")
	}
	if !ac.IsAssociated() {
		t.Fatalf("expected 1A's active track N123 to remain associated")
	}

	// With no pending plan left, 2B deleting N123 without override returns ErrOtherControllerHasTrack.
	if err := s.DeleteFlightPlan("2B", "N123", NoCommandOverride); err != av.ErrOtherControllerHasTrack {
		t.Fatalf("second DeleteFlightPlan by 2B: got %v, want ErrOtherControllerHasTrack", err)
	}
}

func TestCommandLogicOverrideHandoffRejectsVirtualOwner(t *testing.T) {
	s := newOverrideTestSim()
	_, fp := addOverrideTestTrack(s, "AAL123", "2V", 0o1234)

	if err := s.HandoffTrack("1A", "AAL123", "2V", WithCommandOverride); err != av.ErrInvalidController {
		t.Fatalf("HandoffTrack to virtual owner 2V: got %v, want ErrInvalidController", err)
	}
	if err := s.HandoffTrack("1A", "AAL123", "2B", WithCommandOverride); err != nil {
		t.Fatalf("HandoffTrack from virtual owner 2V to 2B: %v", err)
	}
	if fp.HandoffController != "2B" {
		t.Fatalf("HandoffController = %q, want 2B", fp.HandoffController)
	}
}
