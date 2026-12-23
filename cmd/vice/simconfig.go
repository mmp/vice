// cmd/vice/simconfig.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/rand"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/traffic"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"github.com/AllenDang/cimgui-go/imgui"
)

type NewSimConfiguration struct {
	server.NewSimRequest

	// ScenarioSpec is the selected scenario's entry in the catalogs. The
	// dialog changes its launch configuration in place, so the user's
	// settings for a scenario are there when they select it again.
	ScenarioSpec *scenario.Spec

	selectedFacilityCatalogs map[string]*scenario.Catalog

	displayError error

	mgr             *client.ConnectionManager
	selectedServer  *client.Server
	defaultFacility *string
	lg              *log.Logger

	// UI state
	newSimType          newSimType
	joinRequest         server.JoinSimRequest
	showAllMETAR        bool
	showReliefPositions bool
	selectedTCW         sim.TCW
	selectedTCPs        map[sim.TCP]bool

	// New UI state for improved flow
	filterText string // search/filter for scenario selection

	// Weather filter UI state
	weatherFilter      wx.WeatherFilter
	weatherFilterError string

	// mu protects all fields written by the fetchMETAR and fetchTrafficPreview
	// goroutines and the inputs they read back when committing: the cached
	// METAR + atmospheric state below, the traffic preview counts at the end,
	// plus c.weatherFilter / c.weatherFilterError / c.StartTime, and the
	// c.GroupName / c.ScenarioSpec / c.ScenarioName fields written by
	// SetScenario. fetchSeq is incremented each time SetScenario launches a
	// new fetch; a goroutine bails if its captured seq no longer matches, and
	// the preview does the same with its pending key.
	mu              util.LoggingMutex
	fetchSeq        uint64
	airportMETAR    map[av.ICAOAirportCode][]wx.METAR
	metarAirports   []av.ICAOAirportCode
	metarFacility   string
	metarWidth      int // characters; see metarText
	fetchMETARError error

	// Winds aloft data for the current facility
	atmosByTime         *wx.AtmosByTime
	windsAloftAltitudes [2]float32 // altitudes for WindsAloft[0] and [1]; 0 means unused
	isTRACON            bool

	availableWXIntervals []util.TimeInterval

	// Traffic preview counts, drawn under the traffic source radio buttons.
	// trafficPreviewKey identifies the settings the counts in hand answer
	// for and trafficPreviewPending the settings the request in flight asks
	// about; at most one request is out at a time, so dragging the start time
	// around coalesces to one request after another rather than a pile of
	// them.
	trafficPreviewKey        string
	trafficPreviewPending    string
	trafficPreviewDepartures []uint16
	trafficPreviewArrivals   []uint16
	// trafficPreviewOperations is the preview's traffic totaled by airport.
	// nil means no counts have arrived since the scenario or traffic source
	// was selected--never that a window was quiet--and it keeps the last
	// answer while a refetch for a scrubbed start time is in flight.
	trafficPreviewOperations map[av.ICAOAirportCode]int
	trafficPreviewError      error
	trafficPreviewRetryAt    time.Time
}

func MakeNewSimConfiguration(mgr *client.ConnectionManager, defaultFacility *string, lg *log.Logger) *NewSimConfiguration {
	c := &NewSimConfiguration{
		lg:              lg,
		mgr:             mgr,
		selectedServer:  mgr.LocalServer,
		defaultFacility: defaultFacility,
		NewSimRequest:   server.MakeNewSimRequest(),
	}

	if cc := mgr.Client(); cc != nil {
		c.SetScenarioByName(cc.State.Facility, cc.State.ScenarioName)
	} else {
		c.SetFacility(*defaultFacility)
	}

	return c
}

func (c *NewSimConfiguration) SetFacility(name string) {
	var ok bool
	catalogs := c.mgr.ScenarioCatalogs(c.selectedServer, c.lg)
	if c.selectedFacilityCatalogs, ok = catalogs[name]; !ok {
		if name != "" {
			c.lg.Errorf("%s: TRACON not found!", name)
		}
		// Pick one at random
		name = util.SortedMapKeys(catalogs)[rand.Make().Intn(len(catalogs))]
		c.selectedFacilityCatalogs = catalogs[name]
	}
	c.Facility = name
	var scenarioCatalog *scenario.Catalog
	c.GroupName, scenarioCatalog = util.FirstSortedMapEntry(c.selectedFacilityCatalogs)

	c.SetScenario(c.GroupName, scenarioCatalog.DefaultScenario)
}

// SetScenarioByName selects the named scenario in the given facility, falling
// back to the facility's default scenario if it has none by that name.
func (c *NewSimConfiguration) SetScenarioByName(facility, scenarioName string) {
	c.SetFacility(facility)
	for groupName, catalog := range util.SortedMap(c.selectedFacilityCatalogs) {
		if _, ok := catalog.Scenarios[scenarioName]; ok {
			c.SetScenario(groupName, scenarioName)
			return
		}
	}
}

func (c *NewSimConfiguration) SetScenario(groupName, scenarioName string) {
	var ok bool
	var scenarioCatalog *scenario.Catalog
	if scenarioCatalog, ok = c.selectedFacilityCatalogs[groupName]; !ok {
		c.lg.Errorf("%s: group not found in TRACON %s", groupName, c.Facility)
		groupName, scenarioCatalog = util.FirstSortedMapEntry(c.selectedFacilityCatalogs)
	}

	spec, ok := scenarioCatalog.Scenarios[scenarioName]
	if !ok {
		if scenarioName != "" {
			c.lg.Errorf("%s: scenario not found in group %s", scenarioName, groupName)
		}
		scenarioName = scenarioCatalog.DefaultScenario
		spec = scenarioCatalog.Scenarios[scenarioName]
	}

	airports := spec.AllAirports()
	facility := c.Facility

	c.mu.Lock(c.lg)
	c.GroupName = groupName
	c.ScenarioSpec = spec
	c.ScenarioName = scenarioName
	normalizeTrafficSourceConfig(c.ScenarioSpec)
	c.initWeatherFilter()
	c.clearTrafficPreviewLocked()
	c.fetchSeq++
	seq := c.fetchSeq
	if c.metarFacility != facility || !slices.Equal(c.metarAirports, airports) {
		c.clearWeatherLocked()
	}
	c.mu.Unlock(c.lg)

	go c.fetchMETAR(seq, facility, airports, spec)
}

func normalizeTrafficSourceConfig(spec *scenario.Spec) {
	lc := &spec.LaunchConfig
	lc.TimetableStartMinute = min(max(lc.TimetableStartMinute, 0), 24*60-1)
	lc.PublishedArrivalRateScale = math.Clamp(lc.PublishedArrivalRateScale, 0, sim.MaxPublishedRateScale)
	lc.PublishedDepartureRateScale = math.Clamp(lc.PublishedDepartureRateScale, 0, sim.MaxPublishedRateScale)

	// The server decides which sources a scenario can be flown with; fall back
	// to the first it offers rather than one it would refuse.
	if !slices.Contains(spec.TrafficSources, lc.TrafficSource) && len(spec.TrafficSources) > 0 {
		lc.TrafficSource = spec.TrafficSources[0]
	}

	if len(spec.Timetables) == 0 {
		lc.TimetableID, lc.TimetableAirport = "", ""
		return
	}

	for _, timetable := range spec.Timetables {
		if timetable.ID == lc.TimetableID && timetable.Airport == lc.TimetableAirport {
			return
		}
	}
	lc.TimetableID, lc.TimetableAirport = spec.Timetables[0].ID, spec.Timetables[0].Airport
}

// A scenario may offer timetables for more than one of its airports, so it
// takes both the id and the airport to name one.
func selectedTimetableSummary(spec *scenario.Spec) (traffic.TimetableSummary, bool) {
	for _, timetable := range spec.Timetables {
		if timetable.ID == spec.LaunchConfig.TimetableID &&
			timetable.Airport == spec.LaunchConfig.TimetableAirport {
			return timetable, true
		}
	}
	return traffic.TimetableSummary{}, false
}

// timetableLabel names a timetable in the picker. Timetables at different
// airports may share a name, so the airport goes in the label when the
// scenario offers more than one airport's.
func timetableLabel(spec *scenario.Spec, timetable traffic.TimetableSummary) string {
	for _, other := range spec.Timetables {
		if other.Airport != timetable.Airport {
			return db.AirportDisplayId(timetable.Airport) + " " + timetable.Name
		}
	}
	return timetable.Name
}

func (c *NewSimConfiguration) trafficSourceTooltip(source sim.TrafficSource, spec *scenario.Spec) string {
	switch source {
	case sim.TrafficSourceScenario:
		return "Traffic generated from the scenario's own definitions, at the arrival\n" +
			"and departure rates you set."
	case sim.TrafficSourceTimetable:
		return "Fly a curated daily timetable, starting at the selected time.\n" +
			"Overflights remain randomly generated."
	case sim.TrafficSourceHistorical:
		return "Fly the traffic that really operated at " + c.NewSimRequest.Facility +
			" on the selected date,\nfrom recorded flight data."
	default:
		return ""
	}
}

func (c *NewSimConfiguration) drawTrafficSourceUI(spec *scenario.Spec, p platform.Platform) {
	lc := &spec.LaunchConfig

	// Only the sources the server says it will run this scenario with are
	// offered: a scenario that gives no airlines has no traffic of its own to
	// generate, and most facilities have no timetable.
	imgui.Text("IFR traffic source:")
	prevSource := lc.TrafficSource
	for _, source := range spec.TrafficSources {
		imgui.SameLine()
		if len(spec.TrafficSources) == 1 {
			imgui.Text(source.String())
		} else {
			imgui.RadioButtonIntPtr(source.String(), (*int32)(&lc.TrafficSource), int32(source))
		}
		if imgui.IsItemHovered() {
			imgui.SetTooltip(c.trafficSourceTooltip(source, spec))
		}
	}
	if lc.TrafficSource != prevSource {
		// Counts from one source must never rank another's airports.
		c.clearTrafficPreviewLocked()
		// Which days/hours are valid, and what they're valid for, depends on
		// the traffic source (e.g. historical flight coverage only matters
		// for TrafficSourceHistorical), so the start time needs a fresh look.
		c.updateStartTimeForRunways(spec)
	}

	normalizeTrafficSourceConfig(spec)

	if lc.TrafficSource == sim.TrafficSourceTimetable {
		selected, _ := selectedTimetableSummary(spec)

		imgui.Text("Timetable:")
		imgui.SameLine()
		imgui.SetNextItemWidth(260)
		if imgui.BeginCombo("##timetable", timetableLabel(spec, selected)) {
			for _, timetable := range spec.Timetables {
				isSelected := timetable.ID == lc.TimetableID && timetable.Airport == lc.TimetableAirport
				if imgui.SelectableBoolV(timetableLabel(spec, timetable), isSelected, 0, imgui.Vec2{}) {
					lc.TimetableID, lc.TimetableAirport = timetable.ID, timetable.Airport
				}
				if isSelected {
					imgui.SetItemDefaultFocus()
				}
			}
			imgui.EndCombo()
		}
	}

	// Scenario traffic comes at the rates set below, which the Departures and
	// Arrivals headers already total; only published traffic has a shape worth
	// plotting.
	if lc.TrafficSource != sim.TrafficSourceScenario {
		c.drawTrafficPlot(spec, p)
	}
}

type newSimType int32

func (n newSimType) String() string {
	return []string{
		"Create a local sim",
		"Create a sim on the public vice server",
		"Join a sim on the public vice server"}[n]
}

const (
	NewSimCreateLocal = iota
	NewSimCreateRemote
	NewSimJoinRemote
)

func (c *NewSimConfiguration) UIButtonText() string {
	return util.Select(c.newSimType == NewSimJoinRemote, "Join", "Next")
}

// ShowConfigurationWindow returns true if we should show the configuration screen
// (for create flows), false for join flow which goes directly to join.
func (c *NewSimConfiguration) ShowConfigurationWindow() bool {
	return c.newSimType != NewSimJoinRemote
}

// ScenarioSelectionDisabled returns true if the Next/Join button should be disabled
// on the scenario selection screen.
func (c *NewSimConfiguration) ScenarioSelectionDisabled(config *Config) bool {
	if c.newSimType == NewSimJoinRemote {
		// For join, need TCW selected and initials
		if c.selectedTCW == "" || len(config.ControllerInitials) != 2 {
			return true
		}
	}
	// For create flows, just need a valid scenario selected (no validation needed here)
	return false
}

// ConfigurationDisabled returns true if the Create button should be disabled
// on the configuration screen.
func (c *NewSimConfiguration) ConfigurationDisabled(config *Config) bool {
	if len(config.ControllerInitials) != 2 {
		return true
	}
	return c.newSimType == NewSimCreateRemote && (c.NewSimName == "" || (c.RequirePassword && c.Password == ""))
}

// drawSectionHeader draws a styled section header
func drawSectionHeader(title string) {
	imgui.Spacing()
	imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{0.6, 0.8, 1.0, 1.0})
	imgui.Text(strings.ToUpper(title))
	imgui.PopStyleColor()
	imgui.Separator()
}

// DrawConfigurationUI draws Screen 2: configuration options and traffic rates (combined)
func (c *NewSimConfiguration) DrawConfigurationUI(p platform.Platform, config *Config) bool {
	if c.displayError != nil {
		imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{1, .5, .5, 1})
		imgui.Text(c.displayError.Error())
		imgui.PopStyleColor()
		imgui.Separator()
	}

	// CONTROLLER SETTINGS section
	drawSectionHeader("Controller Settings")

	// Controller initials
	imgui.Text("Initials:")
	imgui.SameLine()
	imgui.SetNextItemWidth(50)
	initialsFlags := imgui.InputTextFlagsCharsUppercase | imgui.InputTextFlagsCallbackCharFilter | imgui.InputTextFlagsCallbackEdit
	imgui.InputTextWithHint("##initials", "XX", &config.ControllerInitials, initialsFlags,
		func(input imgui.InputTextCallbackData) int {
			if input.EventFlag()&imgui.InputTextFlagsCallbackCharFilter != 0 {
				if ch := input.EventChar(); ch < 'A' || ch > 'Z' {
					return 1
				}
			}
			if input.EventFlag()&imgui.InputTextFlagsCallbackEdit != 0 {
				if input.BufTextLen() > 2 {
					input.DeleteChars(2, input.BufTextLen()-2)
				}
			}
			return 0
		})
	if imgui.IsItemHovered() {
		imgui.SetTooltip("Enter two letters for controller initials")
	}
	if len(config.ControllerInitials) < 2 {
		imgui.SameLine()
		imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{.7, .1, .1, 1})
		imgui.Text(gui.Icons.ExclamationTriangle + " Must enter initials")
		imgui.PopStyleColor()
	}

	if c.newSimType == NewSimCreateRemote {
		imgui.Checkbox("Sign in with instructor/RPO privileges", &c.Privileged)
	}
	imgui.Spacing()

	// SESSION OPTIONS section (remote only)
	if c.newSimType == NewSimCreateRemote {
		drawSectionHeader("Session Options")

		imgui.Text("Name: " + c.NewSimName)

		imgui.Checkbox("Require Password", &c.RequirePassword)
		if c.RequirePassword {
			imgui.SameLine()
			imgui.SetNextItemWidth(150)
			imgui.InputTextWithHint("##password", "Enter password", &c.Password, 0, nil)
			if c.Password == "" {
				imgui.SameLine()
				imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{.7, .1, .1, 1})
				imgui.Text(gui.Icons.ExclamationTriangle)
				imgui.PopStyleColor()
			}
		}
		imgui.Spacing()
	}

	// SIMULATION SETTINGS section
	drawSectionHeader("Simulation Settings")

	// A published flight's callsign is the one it really used, so a clash can't
	// be settled by drawing another: the flight would be thrown away instead.
	// Only the scenario's own generator can resample, so the setting is offered
	// only there.
	publishedTraffic := c.ScenarioSpec != nil &&
		c.ScenarioSpec.LaunchConfig.TrafficSource != sim.TrafficSourceScenario
	if publishedTraffic {
		c.NewSimRequest.EnforceUniqueCallsignSuffix = false
	} else {
		imgui.Checkbox("Ensure unique callsign suffixes", &c.NewSimRequest.EnforceUniqueCallsignSuffix)
	}

	imgui.Text("Pilot callsign mix-ups:")
	imgui.SameLine()
	imgui.SetNextItemWidth(200)
	imgui.SliderFloatV("##errorInterval", &c.PilotErrorInterval, 0, 30,
		util.Select(c.PilotErrorInterval == 0, "never", "at most every %.0f min"), imgui.SliderFlagsNone)
	c.PilotErrorInterval = sim.ClampPilotErrorInterval(c.PilotErrorInterval)

	imgui.Text("Pilot delays:")
	for _, ch := range []struct {
		label  string
		choice pilotDelayChoice
	}{
		{"Brief", pilotDelaysBrief},
		{"Realistic", pilotDelaysRealistic},
		{"Custom", pilotDelaysCustom},
	} {
		imgui.SameLine()
		if imgui.RadioButtonBool(ch.label+"##pilotDelays", config.PilotDelayChoice == ch.choice) {
			config.PilotDelayChoice = ch.choice
		}
	}
	if config.PilotDelayChoice == pilotDelaysCustom {
		imgui.Indent()
		drawPilotDelayEditor(&config.CustomPilotDelays)
		imgui.Unindent()
	}
	imgui.Spacing()

	// WEATHER & TIME section
	drawSectionHeader("Weather & Time")

	c.mu.Lock(c.lg)
	defer c.mu.Unlock(c.lg)

	if c.fetchMETARError != nil {
		imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{1, .5, .5, 1})
		imgui.Text("Error: " + c.fetchMETARError.Error())
		imgui.PopStyleColor()
	} else if len(c.airportMETAR) > 0 {
		c.drawWeatherFilterUI()
	} else if c.weatherFilterError != "" {
		imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{1, .5, .5, 1})
		imgui.Text(gui.Icons.ExclamationTriangle + " " + c.weatherFilterError)
		imgui.PopStyleColor()
		if !c.NewSimRequest.StartTime.IsZero() {
			clock := makeScenarioClock(c.ScenarioSpec)
			imgui.Text("Start time: " + clock.format(c.NewSimRequest.StartTime, "2006-01-02 15:04"))
			imgui.SameLine()
			TimeSlider(&c.NewSimRequest.StartTime, clock, timeSliderWidth)
		}
	}
	imgui.Spacing()

	// TRAFFIC SOURCE section
	drawSectionHeader("Traffic Source")
	c.drawTrafficSourceUI(c.ScenarioSpec, p)
	imgui.Spacing()

	// TRAFFIC RATES section
	drawSectionHeader("Traffic Rates")

	// Rate limit warning
	if !c.ScenarioSpec.LaunchConfig.CheckRateLimits() {
		c.ScenarioSpec.LaunchConfig.ClampRates()
		imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{1, .5, .5, 1})
		imgui.Text(gui.Icons.ExclamationTriangle + " Rates reduced to stay within limits")
		imgui.PopStyleColor()
	}

	// Published IFR traffic or the scenario's own rate controls; drawDepartureUI
	// and drawArrivalUI show the appropriate controls for the traffic source.
	// The rate-derived totals mean nothing when the data decides the traffic, so
	// leave them out of the headers then. Only the traffic the user works is
	// theirs to configure: a scenario that flies a neighboring airport's
	// operations for realism isn't offering them to anybody, so a section with
	// nothing but that in it doesn't appear at all.
	lc := &c.ScenarioSpec.LaunchConfig
	if lc.HaveWorkedDepartures() {
		headerText := "Departures###departures"
		if lc.TrafficSource == sim.TrafficSourceScenario {
			headerText = fmt.Sprintf("Departures (Total: %d/hr)###departures",
				int(lc.WorkedDepartureRate()+0.5))
		}
		if imgui.CollapsingHeaderBoolPtr(headerText, nil) {
			drawDepartureUI(lc, p)
			imgui.Spacing()
		}
	}

	if lc.HaveWorkedArrivals() {
		headerText := "Arrivals###arrivals"
		if lc.TrafficSource == sim.TrafficSourceScenario {
			headerText = fmt.Sprintf("Arrivals (Total: %d/hr)###arrivals",
				int(lc.WorkedArrivalRate()+0.5))
		}
		if imgui.CollapsingHeaderBoolPtr(headerText, nil) {
			drawArrivalUI(lc, p)
			imgui.Spacing()
		}
	}

	// VFR Departures remain independent of the IFR traffic source.
	if len(lc.VFRAirportRates) > 0 {
		vfrRate := util.ReduceSeq(util.SortedMapValues(lc.VFRAirportRates), 0, func(rate, sum float32) float32 {
			return sum + max(rate*lc.VFRDepartureRateScale, 0)
		})
		headerText := fmt.Sprintf(
			"VFR Departures (up to %d/hr)###vfrdepartures",
			int(vfrRate+0.5),
		)
		if imgui.CollapsingHeaderBoolPtr(headerText, nil) {
			drawVFRDepartureUI(lc, p)
			imgui.Spacing()
		}
	}

	// Overflights (collapsible)
	if lc.HaveWorkedOverflights() {
		ofRate := lc.WorkedOverflightRate()
		headerText := fmt.Sprintf("Overflights (%d/hr)###overflights", int(ofRate+0.5))
		if imgui.CollapsingHeaderBoolPtr(headerText, nil) {
			drawOverflightUI(lc, p)
			imgui.Spacing()
		}
	}

	// Emergency rate (always visible)
	imgui.Spacing()
	imgui.Text("Emergency aircraft rate:")
	imgui.SameLine()
	imgui.SetNextItemWidth(150)
	imgui.SliderFloatV("##emergencyRate", &lc.EmergencyAircraftRate, 0, 20,
		util.Select(lc.EmergencyAircraftRate == 0, "never", "%.1f /hr"), imgui.SliderFlagsNone)

	return false
}

// drawPilotDelayEditor draws min and max sliders for each range of pilot
// delays.
func drawPilotDelayEditor(d *nav.PilotDelays) {
	imgui.Text("Ctrl-click a slider to type a value")

	ranges := []struct {
		label string
		r     *nav.DelayRange
	}{
		{"Climb/descend", &d.Altitude},
		{"Climb/descend once at speed", &d.AltitudeAfterSpeed},
		{"Heading, when cleared for approach", &d.HeadingApproachCleared},
		{"Heading, when on a heading", &d.HeadingFromHeading},
		{"Heading, when on LNAV", &d.HeadingFromLNAV},
		{"Direct, to an expected fix", &d.DirectExpected},
		{"Direct, when on LNAV", &d.DirectFromLNAV},
		{"Direct, when on a heading", &d.DirectFromHeading},
		{"On course (depart on course, climb/descend via)", &d.OnCourse},
		{"Pending heading/direct, once cleared for approach", &d.PendingApproachCleared},
	}
	width := 8 * imgui.FontSize()
	for _, r := range ranges {
		imgui.PushIDStr(r.label)
		lo, hi := float32(r.r.Min.Seconds()), float32(r.r.Max.Seconds())
		changed := false

		imgui.SetNextItemWidth(width)
		if imgui.SliderFloatV("##min", &lo, 0, 15, "min %.1f s", imgui.SliderFlagsAlwaysClamp) {
			hi = max(hi, lo)
			changed = true
		}

		imgui.SameLine()
		imgui.SetNextItemWidth(width)
		if imgui.SliderFloatV("##max", &hi, 0, 15, "max %.1f s", imgui.SliderFlagsAlwaysClamp) {
			lo = min(lo, hi)
			changed = true
		}

		imgui.SameLine()
		imgui.Text(r.label)
		imgui.PopID()

		if changed {
			r.r.Min = time.Duration(lo * float32(time.Second))
			r.r.Max = time.Duration(hi * float32(time.Second))
		}
	}
}

func (c *NewSimConfiguration) Start(config *Config) error {
	c.ScenarioSpec.LaunchConfig.EnableTowerGoArounds = config.EnableTowerGoArounds

	if c.ScenarioSpec.LaunchConfig.TrafficSource == sim.TrafficSourceTimetable {
		minutes, err := sim.TimetableStartMinute(c.NewSimRequest.StartTime, c.ScenarioSpec.LaunchConfig.TimetableAirport)
		if err != nil {
			return err
		}
		c.ScenarioSpec.LaunchConfig.TimetableStartMinute = minutes
	}

	if c.newSimType == NewSimJoinRemote {
		// Set the privileged flag from the main config
		c.joinRequest.Privileged = c.Privileged
		// Set TCW from selection
		c.joinRequest.TCW = c.selectedTCW
		// Convert selected TCPs map to slice (only for non-relief)
		if !c.joinRequest.JoiningAsRelief {
			var tcps []sim.TCP
			for tcp, selected := range c.selectedTCPs {
				if selected {
					tcps = append(tcps, tcp)
				}
			}
			c.joinRequest.SelectedTCPs = tcps
		}
		c.joinRequest.Initials = config.ControllerInitials
		if err := c.mgr.ConnectToSim(c.joinRequest, config.ControllerInitials, c.selectedServer, c.lg); err != nil {
			c.lg.Errorf("ConnectToSim failed: %v", err)
			return err
		}
	} else {
		// Create sim configuration for new sim
		c.NewSimRequest.LaunchConfig = c.ScenarioSpec.LaunchConfig
		c.NewSimRequest.Initials = config.ControllerInitials
		c.NewSimRequest.PilotDelays = config.pilotDelays()
		if err := c.mgr.CreateNewSim(c.NewSimRequest, config.ControllerInitials, c.selectedServer, c.lg); err != nil {
			c.lg.Errorf("CreateNewSim failed: %v", err)
			return err
		}
	}

	*c.defaultFacility = c.Facility
	return nil
}
