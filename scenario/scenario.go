// scenario/scenario.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"fmt"

	"github.com/brunoga/deep"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"
)

// maxMagneticAdjustment is the largest magnetic_adjustment a scenario group
// may specify, in degrees.
const maxMagneticAdjustment float32 = 4

type Scenario struct {
	// ConfigurationString holds the plain configuration ID string from JSON
	// (e.g. "STD"). It references a key in facility_adaptations.configurations.
	ConfigurationString string `json:"configuration"`

	// ControllerConfiguration is the runtime-resolved configuration data,
	// populated during Finalize from ConfigurationString.
	ControllerConfiguration sim.ControllerConfiguration

	// DefaultConsolidation optionally overrides the referenced facility
	// configuration's consolidation tree. When empty, the facility
	// configuration's is used.
	DefaultConsolidation sim.PositionConsolidation `json:"default_consolidation,omitempty"`

	// ListedPositions optionally replaces the referenced facility
	// configuration's and the facility's "listed_positions".
	ListedPositions map[sim.TCP]string `json:"listed_positions,omitempty"`

	// ATISAirports optionally replaces the referenced facility
	// configuration's and the facility's "atis_airports".
	ATISAirports []av.ICAOAirportCode `json:"atis_airports,omitempty"`

	// VirtualControllers is auto-derived at runtime from the facility config
	// and scenario routes.
	VirtualControllers []sim.TCP

	WindSpecifier *wx.WindSpecifier `json:"wind,omitempty"`

	// Map from inbound flow names to a map from airport name to default rate,
	// with "overflights" a special case to denote overflights
	InboundFlowDefaultRates map[string]map[string]float32 `json:"inbound_rates"`

	Airspace map[sim.TCP][]string `json:"airspace"`

	Description      string                `json:"description,omitempty"`
	DepartureRunways []sim.DepartureRunway `json:"departure_runways,omitempty"`
	ArrivalRunways   []sim.ArrivalRunway   `json:"arrival_runways,omitempty"`

	Center        av.ScenarioPoint2LL `json:"center"`
	Range         float32             `json:"range"`
	AltitudeRange [2]int              `json:"altitude_range"`
	sim.AltitudeLimits
	DefaultMaps     []string `json:"default_maps"`
	DefaultMapGroup string   `json:"default_map_group"`
	VFRRateScale    *float32 `json:"vfr_rate_scale"`
	VFFRequestRate  *int32   `json:"flight_following_request_rate,omitempty"`
}

// center is where the scenario's radar display is centered: the scenario's own
// center if it gives one, otherwise the facility's.
func (s *Scenario) center(sg *Group) math.Point2LL {
	return util.Select(s.Center.IsZero(), sg.FacilityConfig.FacilityAdaptation.Center.Point2LL, s.Center.Point2LL)
}

// Lookup finds the catalog and group that hold the named scenario at the
// given facility.
func (t *Tables) Lookup(facility, scenarioName string) (*Catalog, *Group, error) {
	if groups, ok := t.Groups[facility]; ok {
		for _, group := range groups {
			if _, ok := group.Scenarios[scenarioName]; ok {
				if facilityCatalogs, ok := t.Catalogs[facility]; ok {
					for _, catalog := range facilityCatalogs {
						if catalog.Scenarios[scenarioName] != nil {
							return catalog, group, nil
						}
					}
				}
			}
		}
	}
	return nil, nil, fmt.Errorf("scenario not found: %s/%s", facility, scenarioName)
}

// NewSimConfiguration builds the configuration of a sim of the selected
// scenario: everything that the bundled resources give. The caller fills in
// afterwards what only it knows: the description users see, the pilots'
// settings, and the weather provider.
func (t *Tables) NewSimConfiguration(sel sim.ScenarioSelection, lg *log.Logger) (*sim.NewSimConfiguration, error) {
	sg, ok := t.Groups[sel.Facility][sel.GroupName]
	if !ok {
		return nil, fmt.Errorf("%s/%s: unknown scenario group", sel.Facility, sel.GroupName)
	}
	catalog, ok := t.Catalogs[sel.Facility][sel.GroupName]
	if !ok {
		return nil, fmt.Errorf("%s/%s: no scenarios in group", sel.Facility, sel.GroupName)
	}
	spec, ok := catalog.Scenarios[sel.ScenarioName]
	if !ok {
		return nil, fmt.Errorf("%s/%s: unknown scenario", sel.Facility, sel.ScenarioName)
	}
	if !sel.LaunchConfig.Fits(&spec.LaunchConfig) {
		return nil, fmt.Errorf("%s/%s: the launch config has traffic that the scenario doesn't", sel.Facility,
			sel.ScenarioName)
	}

	nsc, err := sg.NewSimConfiguration(sel.ScenarioName, sel.LaunchConfig)
	if err != nil {
		return nil, err
	}
	nsc.StartTime = sel.StartTime
	nsc.Emergencies = t.Emergencies
	nsc.ScenarioHash = t.Hash

	if nsc.Brief, err = t.Briefs.LoadBrief(sel.Facility); err != nil {
		lg.Warnf("unable to load brief for %q: %v", sel.Facility, err)
	}

	// Look up historical TFRs for this facility and time.
	artcc := sg.ARTCC
	if artcc == "" {
		artcc = db.DB.ARTCCForFacility(sel.Facility)
	}
	if artcc != "" {
		if db.DB.IsARTCC(sel.Facility) {
			nsc.TFRs, err = wx.GetCachedTFRsForARTCC(artcc, sel.StartTime)
		} else {
			nsc.TFRs, err = wx.GetCachedTFRsForTRACON(artcc, nsc.Center, nsc.Range, sel.StartTime)
		}
		if err != nil {
			lg.Warnf("unable to load TFRs for %s: %v", artcc, err)
		}
	}

	return nsc, nil
}

// NewSimConfiguration builds the sim configuration for one of the group's
// scenarios from the scenario and facility files alone. lc is a parameter
// because which traffic a sim is flown with is the caller's to decide.
func (sg *Group) NewSimConfiguration(scenarioName string, lc sim.LaunchConfig) (*sim.NewSimConfiguration, error) {
	sc, ok := sg.Scenarios[scenarioName]
	if !ok {
		return nil, fmt.Errorf("scenario %s not found in group", scenarioName)
	}
	fa := sg.FacilityConfig.FacilityAdaptation

	nsc := &sim.NewSimConfiguration{
		Facility:                   sg.facility(),
		GroupName:                  sg.Name,
		ScenarioName:               scenarioName,
		LaunchConfig:               lc,
		FacilityAdaptation:         deep.MustCopy(fa),
		DisableTFRRestrictionAreas: sg.FacilityConfig.DisableTFRRestrictionAreas,
		DepartureRunways:           sc.DepartureRunways,
		ArrivalRunways:             sc.ArrivalRunways,
		VFRReportingPoints:         sg.VFRReportingPoints,
		MagneticVariation:          sg.MagneticVariation,
		NmPerLongitude:             sg.NmPerLongitude,
		Airports:                   sg.Airports,
		Fixes:                      sg.Fixes,
		Center:                     sc.center(sg),
		Range:                      util.Select(sc.Range == 0, fa.Range, sc.Range),
		ScenarioCenter:             sc.Center.Point2LL,
		ScenarioRange:              sc.Range,
		ScenarioAltitudeLimits:     sc.AltitudeLimits,
		ScenarioAltitudeRange:      sc.AltitudeRange,
		DefaultMaps:                sc.DefaultMaps,
		DefaultMapGroup:            sc.DefaultMapGroup,
		HistoricalScenario:         sg.HistoricalScenario,
		InboundFlows:               sg.InboundFlows,
		Airspace:                   sg.Airspace,
		ControllerAirspace:         sc.Airspace,
		ControlPositions:           sg.FacilityConfig.ControlPositions,
		VirtualControllers:         sc.VirtualControllers,
		ControllerConfiguration:    &sc.ControllerConfiguration,
		ConfigurationId:            sc.ConfigurationString,
		HandoffIDs:                 sg.FacilityConfig.HandoffIDs,
		ERAMCoordination:           sg.ERAMCoordination,
	}

	pruneAirportFilters(&nsc.FacilityAdaptation, util.SortedMapKeys(sg.Airports),
		sc.DepartureRunways, sc.ArrivalRunways, lc.VFRAirportRates)

	return nsc, nil
}

// NewSimConfigurationForScenario builds the configuration for a scenario run
// without a server: it is flown with the scenario's own default traffic and
// the brief pilot delays.
func (t *Tables) NewSimConfigurationForScenario(facility, scenarioName string) (*sim.NewSimConfiguration, error) {
	catalog, group, err := t.Lookup(facility, scenarioName)
	if err != nil {
		return nil, err
	}
	spec := catalog.Scenarios[scenarioName]
	if spec == nil {
		return nil, fmt.Errorf("scenario configuration %s not found", scenarioName)
	}

	nsc, err := group.NewSimConfiguration(scenarioName, spec.LaunchConfig)
	if err != nil {
		return nil, err
	}
	nsc.Description = scenarioName
	nsc.Emergencies = t.Emergencies
	nsc.PilotDelays = nav.BriefPilotDelays

	return nsc, nil
}
