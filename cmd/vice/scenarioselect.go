// cmd/vice/scenarioselect.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/AllenDang/cimgui-go/imgui"
	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/client"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// getARTCCForFacility returns the ARTCC code for a given facility.
func getARTCCForFacility(facility string, catalog *scenario.Catalog) string {
	if catalog != nil && catalog.ARTCC != "" {
		return catalog.ARTCC
	}
	if artcc := db.DB.ARTCCForFacility(facility); artcc != "" {
		return artcc
	}
	return facility
}

// trimFacilityName removes common suffixes from facility names for cleaner display.
func trimFacilityName(name, facilityType string) string {
	name = strings.TrimSpace(name)
	switch facilityType {
	case "TRACON":
		name = strings.TrimSuffix(name, " TRACON")
		name = strings.TrimSuffix(name, " ATCT/TRACON")
		name = strings.TrimSuffix(name, " Tower")
	case "ARTCC", "Area":
		name = strings.TrimSuffix(name, " ARTCC")
		name = strings.TrimSuffix(name, " Center")
	}
	return strings.TrimSpace(name)
}

// formatFacilityLabel returns a display label for a facility, including its full name if available.
func formatFacilityLabel(facility string) string {
	if traconInfo, ok := db.DB.TRACONs[facility]; ok {
		name := trimFacilityName(traconInfo.Name, "TRACON")
		return util.Select(name == "", facility, fmt.Sprintf("%s (%s)", facility, name))
	}
	if atctInfo, ok := db.DB.ATCTs[facility]; ok {
		name := trimFacilityName(atctInfo.Name, "ATCT")
		return util.Select(name == "", facility, fmt.Sprintf("%s (%s)", facility, name))
	}
	if artccInfo, ok := db.DB.ARTCCs[facility]; ok {
		name := trimFacilityName(artccInfo.Name, "ARTCC")
		return util.Select(name == "", facility, fmt.Sprintf("%s (%s)", facility, name))
	}
	return facility
}

// getAreaKey returns the area identifier for grouping scenarios.
// For TRACONs, returns the groupName; for ARTCCs, returns the trimmed Area field.
func getAreaKey(facility, groupName string, catalog *scenario.Catalog) string {
	if db.DB.IsTRACON(facility) {
		return groupName
	}
	return trimFacilityName(catalog.Area, "Area")
}

// scenarioMatchesFilter reports whether a scenario should be listed for the
// search text filter. Besides the ARTCC, facility, and scenario names, it
// matches the airports where a human controller works the scenario's IFR
// traffic; airports whose traffic runs purely in the background, as an
// enroute scenario may fly a busy airport's arrivals, don't count.
func scenarioMatchesFilter(filter, artcc, facility, name string, spec *scenario.Spec) bool {
	filter = strings.ToLower(strings.TrimSpace(filter))
	if filter == "" {
		return true
	}
	matches := func(s string) bool { return strings.Contains(strings.ToLower(s), filter) }
	return matches(artcc) || matches(db.DB.ARTCCs[artcc].Name) || matches(facility) || matches(name) ||
		util.SeqContainsFunc(maps.Keys(spec.LaunchConfig.WorkedAirportRates()),
			func(ap av.ICAOAirportCode) bool { return matches(string(ap)) })
}

// selectClosestScenario selects the matching scenario closest to the current
// selection: preferably one in the same area, then the same facility, then
// the same ARTCC. Within a group, its default scenario comes first and then
// the rest alphabetically.
func (c *NewSimConfiguration) selectClosestScenario(catalogsByFacility map[string]map[string]*scenario.Catalog,
	facilityARTCCs map[string]string, matching map[*scenario.Spec]bool) {
	selectedArea := getAreaKey(c.Facility, c.GroupName, c.selectedFacilityCatalogs[c.GroupName])
	closeness := func(facility, groupName string, catalog *scenario.Catalog) int {
		if facility == c.Facility {
			return util.Select(getAreaKey(facility, groupName, catalog) == selectedArea, 3, 2)
		}
		return util.Select(facilityARTCCs[facility] == facilityARTCCs[c.Facility], 1, 0)
	}

	bestCloseness := -1
	var bestFacility, bestGroup, bestScenario string
	for facility, catalogs := range util.SortedMap(catalogsByFacility) {
		for groupName, catalog := range util.SortedMap(catalogs) {
			cl := closeness(facility, groupName, catalog)
			if cl <= bestCloseness {
				continue
			}
			names := append([]string{catalog.DefaultScenario}, util.SortedMapKeys(catalog.Scenarios)...)
			if i := slices.IndexFunc(names, func(name string) bool { return matching[catalog.Scenarios[name]] }); i != -1 {
				bestCloseness, bestFacility, bestGroup, bestScenario = cl, facility, groupName, names[i]
			}
		}
	}
	if bestCloseness == -1 {
		return
	}

	if bestFacility != c.Facility {
		c.SetFacility(bestFacility)
	}
	c.SetScenario(bestGroup, bestScenario)
}

// DrawScenarioSelectionUI draws Screen 1: scenario selection, sim type choice, and join flow UI
func (c *NewSimConfiguration) DrawScenarioSelectionUI(p platform.Platform, config *Config) bool {
	if err := c.mgr.UpdateRunningSims(); err != nil {
		c.lg.Warnf("UpdateRunningSims: %v", err)
	}

	if c.displayError != nil {
		imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{1, .5, .5, 1})
		if errors.Is(c.displayError, server.ErrRPCTimeout) || util.IsRPCServerError(c.displayError) {
			imgui.Text("Unable to reach vice server")
		} else if errors.Is(c.displayError, server.ErrInvalidPassword) {
			imgui.Text("Invalid password entered")
		} else {
			imgui.Text(c.displayError.Error())
		}
		imgui.PopStyleColor()
		imgui.Separator()
	}

	tableScale := util.Select(runtime.GOOS == "windows", p.DPIScale(), float32(1))
	var runningSims map[string]*server.RunningSim
	if c.mgr.RemoteServer != nil {
		runningSims = c.mgr.RemoteServer.GetRunningSims()

		if imgui.BeginTableV("server", 2, 0, imgui.Vec2{tableScale * 500, 0}, 0.) {
			imgui.TableNextRow()
			imgui.TableNextColumn()
			imgui.Text("Sim options:")

			origType := c.newSimType

			doButton := func(ty newSimType, srv *client.Server) {
				if imgui.RadioButtonIntPtr(ty.String(), (*int32)(&c.newSimType), int32(ty)) && origType != ty {
					c.selectedServer = srv
					c.SetScenarioByName(c.Facility, c.ScenarioName)
					c.displayError = nil
				}
			}

			imgui.TableNextColumn()
			doButton(NewSimCreateLocal, c.mgr.LocalServer)

			imgui.TableNextRow()
			imgui.TableNextColumn()
			imgui.TableNextColumn()
			doButton(NewSimCreateRemote, c.mgr.RemoteServer)

			imgui.TableNextRow()
			imgui.TableNextColumn()
			imgui.TableNextColumn()

			if len(runningSims) == 0 {
				imgui.BeginDisabled()
				if c.newSimType == NewSimJoinRemote {
					c.newSimType = NewSimCreateRemote
				}
			}
			doButton(NewSimJoinRemote, c.mgr.RemoteServer)
			if len(runningSims) == 0 {
				imgui.EndDisabled()
			}

			imgui.EndTable()
		}
	} else {
		imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{1, .5, .5, 1})
		imgui.Text("Unable to connect to the vice server; only local scenarios are available.")
		imgui.PopStyleColor()
		c.newSimType = NewSimCreateLocal
	}
	imgui.Separator()

	// Helper types and functions for facility data access and formatting
	const indentSpaces = "  "

	type areaInfo struct {
		area       string
		groupNames []string
	}

	type scenarioInfo struct {
		groupName    string
		scenarioName string
	}

	if c.newSimType == NewSimCreateLocal || c.newSimType == NewSimCreateRemote {
		tableScale := util.Select(runtime.GOOS == "windows", p.DPIScale(), float32(1))

		// Search/filter input
		filterW := tableScale*700 - 60

		imgui.SetNextItemWidth(filterW)
		imgui.InputTextWithHint("##filter", "Search scenarios, TRACONs, ARTCCs...", &c.filterText, 0, nil)
		imgui.SameLine()
		if imgui.Button("Clear") {
			c.filterText = ""
		}
		imgui.Spacing()

		flags := imgui.TableFlagsBordersV | imgui.TableFlagsBordersOuterH | imgui.TableFlagsRowBg |
			imgui.TableFlagsSizingStretchProp
		if imgui.BeginTableV("SelectScenario", 3, flags, imgui.Vec2{tableScale * 700, tableScale * 500}, 0.) {
			imgui.TableSetupColumn("ARTCC")
			imgui.TableSetupColumn("TRACON/AREA")
			imgui.TableSetupColumn("Scenario")
			imgui.TableHeadersRow()
			imgui.TableNextRow()

			// Build facility data structures
			catalogsByFacility := c.mgr.ScenarioCatalogs(c.selectedServer, c.lg)
			allFacilities := util.SortedMapKeys(catalogsByFacility)
			facilityARTCCs := make(map[string]string, len(catalogsByFacility))
			for facility, catalogs := range catalogsByFacility {
				_, catalog := util.FirstSortedMapEntry(catalogs)
				facilityARTCCs[facility] = getARTCCForFacility(facility, catalog)
			}

			// Only the scenarios that match the filter are listed, along
			// with the groups, facilities, and ARTCCs that hold them.
			matchingScenarios := make(map[*scenario.Spec]bool)
			matchingGroups := make(map[*scenario.Catalog]bool)
			matchingFacilities := make(map[string]bool)
			matchingARTCCs := make(map[string]bool)
			for facility, catalogs := range catalogsByFacility {
				artcc := facilityARTCCs[facility]
				for _, catalog := range catalogs {
					for name, spec := range catalog.Scenarios {
						if scenarioMatchesFilter(c.filterText, artcc, facility, name, spec) {
							matchingScenarios[spec] = true
							matchingGroups[catalog] = true
							matchingFacilities[facility] = true
							matchingARTCCs[artcc] = true
						}
					}
				}
			}

			if len(matchingScenarios) > 0 && !matchingScenarios[c.ScenarioSpec] {
				c.selectClosestScenario(catalogsByFacility, facilityARTCCs, matchingScenarios)
			}
			selectedARTCC := facilityARTCCs[c.Facility]

			// Calculate proportional column widths: 25%, 25%, 50%
			totalWidth := tableScale * 700
			artccWidth := max(totalWidth*0.25, tableScale*170)
			traconWidth := max(totalWidth*0.25, tableScale*160)
			scenarioWidth := max(totalWidth*0.50, tableScale*280)
			columnHeight := tableScale * 480

			// Column 1: ARTCC list
			imgui.TableNextColumn()
			if imgui.BeginChildStrV("artccs", imgui.Vec2{artccWidth, columnHeight}, 0, 0) {
				for _, artcc := range util.SortedMapKeys(matchingARTCCs) {
					name := trimFacilityName(db.DB.ARTCCs[artcc].Name, "ARTCC")
					if name == "" {
						name = artcc
					}
					label := fmt.Sprintf("%s (%s)", artcc, name)
					if imgui.SelectableBoolV(label, artcc == selectedARTCC, 0, imgui.Vec2{}) && artcc != selectedARTCC {
						if i := slices.IndexFunc(allFacilities, func(facility string) bool {
							return facilityARTCCs[facility] == artcc && matchingFacilities[facility]
						}); i != -1 {
							c.SetFacility(allFacilities[i])
							selectedARTCC = artcc // Update for this frame
						}
					}
				}
			}
			imgui.EndChild()

			// Column 2: TRACONs or ARTCC areas for selected ARTCC
			imgui.TableNextColumn()
			if imgui.BeginChildStrV("tracons/areas", imgui.Vec2{traconWidth, columnHeight}, 0, 0) {
				for _, facility := range allFacilities {
					if facilityARTCCs[facility] != selectedARTCC || !matchingFacilities[facility] {
						continue
					}

					// Display facility label
					label := formatFacilityLabel(facility)
					if imgui.SelectableBoolV(label, facility == c.Facility, 0, imgui.Vec2{}) && facility != c.Facility {
						c.SetFacility(facility)
					}

					// Display sub-items (groups for TRACONs, areas for ARTCCs)
					if facility == c.Facility {
						catalogs := catalogsByFacility[facility]
						isTRACON := db.DB.IsTRACON(facility)
						areaToGroups := make(map[string]*areaInfo)
						for groupName, catalog := range util.SortedMap(catalogs) {
							if !matchingGroups[catalog] {
								continue
							}
							area := getAreaKey(facility, groupName, catalog)
							if areaToGroups[area] == nil {
								areaToGroups[area] = &areaInfo{area: area}
							}
							areaToGroups[area].groupNames = append(areaToGroups[area].groupNames, groupName)
						}

						for aInfo := range util.SortedMapValues(areaToGroups) {
							// For TRACONs, just show group names; for ARTCCs, show area names
							itemLabel := indentSpaces + aInfo.area
							if !isTRACON && aInfo.area == "" {
								itemLabel = indentSpaces + aInfo.groupNames[0]
							}
							// Check if any group in this area/item is selected
							selected := slices.Contains(aInfo.groupNames, c.GroupName)
							if imgui.SelectableBoolV(itemLabel, selected, 0, imgui.Vec2{}) {
								firstGroup := aInfo.groupNames[0]
								if firstGroup != c.GroupName {
									c.SetScenario(firstGroup, catalogs[firstGroup].DefaultScenario)
								}
							}
						}
					}
				}
			}
			imgui.EndChild()

			// Column 3: Scenarios for the selected TRACON or area
			imgui.TableNextColumn()
			if imgui.BeginChildStrV("scenarios", imgui.Vec2{scenarioWidth, columnHeight}, 0, 0) {
				selectedCatalog := c.selectedFacilityCatalogs[c.GroupName]
				if selectedCatalog != nil {
					selectedArea := getAreaKey(c.Facility, c.GroupName, selectedCatalog)

					// Collect the matching scenarios from all groups in the same area
					var allScenarios []scenarioInfo
					for groupName, group := range c.selectedFacilityCatalogs {
						if getAreaKey(c.Facility, groupName, group) == selectedArea {
							for name, spec := range group.Scenarios {
								if matchingScenarios[spec] {
									allScenarios = append(allScenarios, scenarioInfo{groupName: groupName, scenarioName: name})
								}
							}
						}
					}

					// Sort and display scenarios
					sort.Slice(allScenarios, func(i, j int) bool {
						return allScenarios[i].scenarioName < allScenarios[j].scenarioName
					})
					for _, s := range allScenarios {
						selected := s.groupName == c.GroupName && s.scenarioName == c.ScenarioName
						if imgui.SelectableBoolV(s.scenarioName, selected, 0, imgui.Vec2{}) {
							c.SetScenario(s.groupName, s.scenarioName)
						}
					}
				}
			}
			imgui.EndChild()

			imgui.EndTable()
		}

		if len(c.ScenarioSpec.ArrivalRunways) > 0 {
			var a []string
			for _, rwy := range c.ScenarioSpec.ArrivalRunways {
				a = append(a, string(rwy.Airport)+"/"+string(rwy.Runway))
			}
			sort.Strings(a)
			base := "Landing: "
			for len(a) > 0 {
				const max = 7 // per line
				if len(a) > max {
					imgui.Text(base + strings.Join(a[:max], ", "))
					base = "    "
					a = a[max:]
				} else {
					imgui.Text(base + strings.Join(a, ", "))
					break
				}
			}
		}
		if desc := c.ScenarioSpec.Description; desc != "" {
			imgui.Spacing()
			imgui.Separator()
			imgui.Spacing()
			if imgui.BeginChildStrV("scenario_desc", imgui.Vec2{0, 0}, imgui.ChildFlagsBorders|imgui.ChildFlagsAutoResizeY, 0) {
				imgui.TextWrapped(desc)
			}
			imgui.EndChild()
		}
		// Configuration options (initials, checkboxes, METAR) are now on Screen 2
	} else {
		// Join remote
		rs, ok := runningSims[c.joinRequest.SimName]
		if !ok || c.joinRequest.SimName == "" {
			c.joinRequest.SimName, rs = util.FirstSortedMapEntry(runningSims)
		}
		controllersForGroup := controlPositionsForGroup(c.mgr.ScenarioCatalogs(c.selectedServer, c.lg), rs.GroupName)

		imgui.Text("Available simulations:")
		flags := imgui.TableFlagsBordersH | imgui.TableFlagsBordersOuterV | imgui.TableFlagsRowBg |
			imgui.TableFlagsSizingFixedFit
		if imgui.BeginTableV("simulation", 4, flags, imgui.Vec2{tableScale * 700, 0}, 0.) {
			imgui.TableSetupColumn("") // lock
			imgui.TableSetupColumn("Name")
			imgui.TableSetupColumn("Configuration")
			imgui.TableSetupColumn("Controllers")
			imgui.TableHeadersRow()

			for simName, rs := range util.SortedMap(runningSims) {
				imgui.PushIDStr(simName)
				imgui.TableNextRow()
				imgui.TableNextColumn()

				// Indicate if a password is required
				if rs.RequirePassword {
					imgui.Text(gui.Icons.Lock)
				}
				imgui.TableNextColumn()

				selected := simName == c.joinRequest.SimName
				selFlags := imgui.SelectableFlagsSpanAllColumns | imgui.SelectableFlagsNoAutoClosePopups
				if imgui.SelectableBoolV(simName, selected, selFlags, imgui.Vec2{}) {
					c.joinRequest.SimName = simName
					// Reset TCW selection when switching sims
					c.selectedTCW = ""
					c.selectedTCPs = nil
				}

				imgui.TableNextColumn()
				imgui.Text(runningSims[simName].ScenarioName)

				imgui.TableNextColumn()
				// Count occupied vs total TCWs
				var occupied, total int
				var occupiedTCWs []string
				for tcw, state := range rs.CurrentConsolidation {
					total++
					if state.IsOccupied() {
						occupied++
						occupiedTCWs = append(occupiedTCWs,
							controllerDisplayLabel(controllersForGroup, av.ControlPosition(tcw)),
						)
					}
				}
				controllers := fmt.Sprintf("%d / %d", occupied, total)
				imgui.Text(controllers)
				if imgui.IsItemHovered() && occupied > 0 {
					slices.Sort(occupiedTCWs)
					imgui.SetTooltip(strings.Join(occupiedTCWs, ", "))
				}

				imgui.PopID()
			}
			imgui.EndTable()
		}

		// Handle the case where selected TCW is no longer valid
		if c.selectedTCW != "" {
			if state, ok := rs.CurrentConsolidation[c.selectedTCW]; ok {
				// Check if TCW is still valid for current mode
				if c.showReliefPositions && !state.IsOccupied() {
					c.selectedTCW = ""
				} else if !c.showReliefPositions && state.IsOccupied() {
					c.selectedTCW = ""
				}
			} else {
				c.selectedTCW = ""
			}
		}

		// Format TCPs for display (SSA style: "primary *sec1 sec2")
		fmtTCPs := func(cons server.TCPConsolidation) string {
			var result strings.Builder
			result.WriteString(controllerDisplayLabel(controllersForGroup, av.ControlPosition(cons.PrimaryTCP)))
			for _, sec := range cons.SecondaryTCPs {
				prefix := ""
				if sec.Type == sim.ConsolidationBasic {
					prefix = "*"
				}
				result.WriteString(" " + prefix +
					controllerDisplayLabel(controllersForGroup, av.ControlPosition(sec.TCP)))
			}
			return result.String()
		}

		// Compute covered TCPs (primary at an occupied TCW)
		coveredPrimaryTCPs := make(map[sim.TCP]bool)
		for _, cons := range rs.CurrentConsolidation {
			if cons.PrimaryTCP != "" && cons.IsOccupied() {
				coveredPrimaryTCPs[cons.PrimaryTCP] = true
			}
		}

		// getAvailableTCPs returns all TCPs that can be selected:
		// - All positions (primary + secondary) from unoccupied TCWs
		// - Only secondary positions from occupied TCWs
		getAvailableTCPs := func() map[sim.TCP]bool {
			result := make(map[sim.TCP]bool)
			for _, cons := range rs.CurrentConsolidation {
				if cons.PrimaryTCP != "" && !cons.IsOccupied() {
					result[cons.PrimaryTCP] = true
				}
				for _, sec := range cons.SecondaryTCPs {
					result[sec.TCP] = true
				}
			}
			return result
		}

		// getDefaultSelectedTCPs returns the TCPs that should be selected by default for a TCW:
		// - Currently owned positions by the TCW (if any)
		// - Otherwise, just the position with the same name as the TCW
		getDefaultSelectedTCPs := func(tcw sim.TCW) map[sim.TCP]bool {
			result := make(map[sim.TCP]bool)
			cons := rs.CurrentConsolidation[tcw]
			if cons.PrimaryTCP != "" {
				result[cons.PrimaryTCP] = true
			}
			for _, sec := range cons.SecondaryTCPs {
				result[sec.TCP] = true
			}

			// If no positions found, default to just the TCW name
			if len(result) == 0 {
				result[sim.TCP(tcw)] = true
			}
			return result
		}

		// Checkbox for showing relief positions (only if some TCWs are occupied)
		if len(coveredPrimaryTCPs) > 0 {
			if imgui.Checkbox("Join as relief (show occupied positions)", &c.showReliefPositions) {
				// Clear selection when mode changes
				c.selectedTCW = ""
				c.selectedTCPs = nil
			}
			if imgui.IsItemHovered() {
				imgui.SetTooltip("Relief sign-in shares control with existing controller")
			}
		}

		// Sign-on options table
		imgui.Spacing()
		tableFlags := imgui.TableFlagsSizingFixedFit
		if imgui.BeginTableV("signon_options", 2, tableFlags, imgui.Vec2{}, 0) {
			imgui.TableSetupColumn("Label")
			imgui.TableSetupColumn("Value")

			// Row 1: Select TCW
			imgui.TableNextRow()
			imgui.TableNextColumn()
			imgui.Text("Select TCW:")
			imgui.TableNextColumn()
			const tcwsPerRow = 8
			tcwCol := 0
			startX := imgui.CursorPosX()
			style := imgui.CurrentStyle()
			// Measure column width from the radio button circle plus the widest
			// 2-character label, then add spacing.
			colWidth := imgui.FrameHeight() + style.ItemInnerSpacing().X +
				imgui.CalcTextSizeV("WW", false, 0).X + style.ItemSpacing().X
			for tcw, cons := range util.SortedMap(rs.CurrentConsolidation) {
				// Filter: relief shows only occupied, normal shows only unoccupied
				if c.showReliefPositions != cons.IsOccupied() {
					continue
				}
				// Skip internal positions
				if len(tcw) > 0 && tcw[0] == '_' {
					continue
				}

				if tcwCol%tcwsPerRow != 0 {
					imgui.SameLine()
					imgui.SetCursorPosX(startX + float32(tcwCol%tcwsPerRow)*colWidth)
				}
				tcwCol++

				label := controllerDisplayLabel(controllersForGroup, av.ControlPosition(tcw))
				selected := tcw == c.selectedTCW
				if imgui.RadioButtonBool(fmt.Sprintf("%s##tcw-%s", label, tcw), selected) {
					c.selectedTCW = tcw
					c.joinRequest.JoiningAsRelief = c.showReliefPositions
					// Initialize selected TCPs from TCW's current positions
					if !c.showReliefPositions {
						c.selectedTCPs = getDefaultSelectedTCPs(tcw)
					} else {
						c.selectedTCPs = nil
					}
				}
				// Tooltip shows positions (and controller for relief mode)
				if c.showReliefPositions && imgui.IsItemHovered() {
					tooltip := fmtTCPs(cons)
					if len(cons.Initials) > 0 {
						tooltip += " (" + strings.Join(cons.Initials, ", ") + ")"
					}
					imgui.SetTooltip(tooltip)
				}
			}

			// Row 2: Select positions (only for unoccupied TCW selection, not relief)
			if c.selectedTCW != "" && !c.showReliefPositions {
				imgui.TableNextRow()
				imgui.TableNextColumn()
				imgui.Text("Select positions:")
				imgui.TableNextColumn()

				// Show all available TCPs (excludes primaries at occupied TCWs)
				availableTCPs := getAvailableTCPs()
				tcpCol := 0
				tcpStartX := imgui.CursorPosX()
				tcpStyle := imgui.CurrentStyle()
				tcpColWidth := imgui.FrameHeight() + tcpStyle.ItemInnerSpacing().X +
					imgui.CalcTextSizeV("WW", false, 0).X + tcpStyle.ItemSpacing().X
				for tcp := range util.SortedMap(availableTCPs) {
					if len(tcp) > 0 && tcp[0] == '_' {
						continue
					}

					if tcpCol%tcwsPerRow != 0 {
						imgui.SameLine()
						imgui.SetCursorPosX(tcpStartX + float32(tcpCol%tcwsPerRow)*tcpColWidth)
					}
					tcpCol++

					isSelected := c.selectedTCPs[tcp]
					label := controllerDisplayLabel(controllersForGroup, av.ControlPosition(tcp))
					if imgui.Checkbox(fmt.Sprintf("%s##tcp-%s", label, tcp), &isSelected) {
						if c.selectedTCPs == nil {
							c.selectedTCPs = make(map[sim.TCP]bool)
						}
						c.selectedTCPs[tcp] = isSelected
					}
				}

				if tcpCol%tcwsPerRow != 0 {
					imgui.SameLine()
					imgui.SetCursorPosX(tcpStartX + float32(tcpCol%tcwsPerRow)*tcpColWidth)
				}
				imgui.Checkbox("Instructor", &c.Privileged)
				if imgui.IsItemHovered() {
					imgui.SetTooltip("Allows control of any aircraft regardless of position ownership")
				}
			}

			// Row 3: Controller initials
			imgui.TableNextRow()
			imgui.TableNextColumn()
			imgui.Text("Controller initials:")
			imgui.TableNextColumn()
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
			if len(config.ControllerInitials) < 2 {
				imgui.SameLine()
				imgui.PushStyleColorVec4(imgui.ColText, imgui.Vec4{.7, .1, .1, 1})
				imgui.Text(gui.Icons.ExclamationTriangle + " Must enter initials")
				imgui.PopStyleColor()
			}

			// Row 4: Password (if required)
			if rs.RequirePassword {
				imgui.TableNextRow()
				imgui.TableNextColumn()
				imgui.Text("Password:")
				imgui.TableNextColumn()
				imgui.InputTextWithHint("##pw", "", &c.joinRequest.Password, 0, nil)
			}

			imgui.EndTable()
		}

	}

	return false
}

func controllerDisplayLabel(controllers map[av.ControlPosition]*av.Controller, pos av.ControlPosition) string {
	if ctrl, ok := controllers[pos]; ok && ctrl != nil {
		if label := ctrl.ERAMID(); label != "" {
			return label
		}
	}
	return string(pos)
}

func controlPositionsForGroup(catalogs map[string]map[string]*scenario.Catalog, groupName string) map[sim.TCP]*av.Controller {
	if groupName == "" {
		return nil
	}
	for _, groups := range catalogs {
		if catalog, ok := groups[groupName]; ok {
			return catalog.ControlPositions
		}
	}
	return nil
}
