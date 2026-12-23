// scenario/load.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package scenario

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/brief"
	"github.com/mmp/vice/enroute"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/traffic"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/videomaps"
	"github.com/mmp/vice/wx"
	"golang.org/x/sync/errgroup"

	"github.com/brunoga/deep"
)

///////////////////////////////////////////////////////////////////////////
// Load

func loadScenarioGroup(filesystem fs.FS, path string, e *util.ErrorLogger) *Group {
	e.Push("File " + path)
	defer e.Pop()

	contents, err := fs.ReadFile(filesystem, path)
	if err != nil {
		e.Error(err)
		return nil
	}

	// Check for duplicate keys in the JSON
	if dups := util.FindDuplicateJSONKeys(contents); len(dups) > 0 {
		for _, d := range dups {
			if d.Path != "" {
				e.ErrorString("duplicate JSON key %q in %s", d.Key, d.Path)
			} else {
				e.ErrorString("duplicate JSON key %q at root level", d.Key)
			}
		}
	}

	// Reject forbidden top-level keys that should now be in the facility config.
	var rawKeys map[string]json.RawMessage
	if err := json.Unmarshal(contents, &rawKeys); err == nil {
		for _, forbidden := range []string{"config", "facility_adaptations", "control_positions"} {
			if _, ok := rawKeys[forbidden]; ok {
				e.ErrorString("%q must not appear in scenario group files; it belongs in the facility configuration file", forbidden)
			}
		}
	}

	util.CheckJSON[Group](contents, e)
	if e.HaveErrors() {
		return nil
	}

	var s Group
	if err := util.UnmarshalJSONBytes(contents, &s); err != nil {
		e.Error(err)
		return nil
	}
	if s.Name == "" {
		e.ErrorString(`scenario group is missing "name"`)
		return nil
	}
	if s.TRACON == "" && s.ARTCC == "" {
		e.ErrorString(`scenario group is missing "tracon" or "artcc"`)
		return nil
	}
	s.SourceFile = path
	return &s
}

// facilityConfigPath derives the path to the facility configuration file
// from the scenario group's TRACON/ARTCC fields. The convention is:
// configurations/<ARTCC>/<facility>.json.
func facilityConfigPath(sg *Group) string {
	artcc := sg.ARTCC
	if artcc == "" {
		artcc = db.DB.ARTCCForFacility(sg.TRACON)
	}
	return configurationsPath(artcc, sg.facility())
}

// configurationsPath returns the path of facility's configuration file, which
// lives in its ARTCC's directory.
func configurationsPath(artcc, facility string) string {
	return "configurations/" + artcc + "/" + facility + ".json"
}

// scenarioBriefPath returns the expected path of the scenario brief for
// the given facility (TRACON or ARTCC name). The convention parallels
// facility configurations: briefs/<ARTCC>/<facility>.md.
func scenarioBriefPath(facility string) string {
	artcc := db.DB.ARTCCForFacility(facility)
	if artcc == "" {
		artcc = facility
	}
	return "briefs/" + artcc + "/" + facility + ".md"
}

// loadNeighborControllers loads controllers from a neighboring facility's
// config file and adds them to the scenario group's ControlPositions.
// The neighbor is identified by facility code (e.g., "ABE", "PHL", "ZDC").
// If the neighbor's config file doesn't exist, it's silently skipped since
// not all facilities in the real NAS have configs in this system.
//
// Each neighbor controller gets the canonical (longest) prefix applied to
// its position and FacilityIdentifier so that controllers from different
// facilities don't collide.
// Controllers are stored under only this canonical prefix; shorter
// references are resolved at lookup time via resolveController.
func neighborPrefix(facility string, handoffIDs []sim.HandoffID) string {
	for _, hid := range handoffIDs {
		if hid.ID == facility {
			switch {
			case hid.StarsID != "":
				return hid.StarsID
			case hid.Prefix != "":
				return hid.Prefix
			}
		}
	}
	return ""
}

func loadNeighborControllers(configs *facilityConfigCache, filesystem fs.FS, sg *Group, neighbor string,
	handoffIDs []sim.HandoffID, e *util.ErrorLogger) {
	prefix := neighborPrefix(neighbor, handoffIDs)
	if prefix == "" {
		e.ErrorString("TRACON neighbor %s not found in handoff_ids", neighbor)
		return
	}

	// Determine the ARTCC for this neighbor.
	artcc := db.DB.ARTCCForFacility(neighbor)
	if artcc == "" {
		e.Push("Scenario group: " + sg.Name)
		e.ErrorString("unknown facility %s", neighbor)
		e.Pop()
		return
	}

	path := fmt.Sprintf("configurations/%s/%s.json", artcc, neighbor)

	// Check if file exists before trying to load.
	if _, err := fs.Stat(filesystem, path); err != nil {
		return // Neighbor config doesn't exist — not an error.
	}

	fc := configs.load(filesystem, path, e)
	if fc == nil {
		return
	}

	// Add neighbor controllers under the full prefix only.
	// Shorter references are resolved at lookup time via resolveController.
	// Don't overwrite existing positions (the primary facility takes precedence).
	neighborIsARTCC := db.DB.IsARTCC(neighbor)
	for position, ctrl := range fc.ControlPositions {
		ctrlCopy := deep.MustCopy(ctrl)
		ctrlCopy.FacilityIdentifier = prefix
		ctrlCopy.Position = string(position)
		if neighborIsARTCC {
			ctrlCopy.ERAMFacility = true
		}
		pid := sim.TCP(ctrlCopy.PositionId())

		if _, exists := sg.FacilityConfig.ControlPositions[pid]; !exists {
			sg.FacilityConfig.ControlPositions[pid] = ctrlCopy
		}
	}
}

// Load loads all of the available scenarios from the given resources, which
// are vice's own with or without the overlay directory, and runs the full startup
// validation pass: the pronunciation files, video map references, arrival
// spawn altitudes, and emergencies.json. It doesn't try to do any sort of
// meaningful error handling but it does try to continue on in the presence
// of errors; all errors will be printed and the program will exit if there
// are any.  We'd rather force any errors due to invalid scenario definitions
// to be fixed...
func Load(resources fs.StatFS, e *util.ErrorLogger, lg *log.Logger) *Tables {
	start := time.Now()

	hash, err := hashScenarioFiles(resources)
	if err != nil {
		e.Error(err)
	}

	db.DB.Say.CheckASCII(e)

	configs := makeFacilityConfigCache()

	// First load the scenarios.
	scenarioGroups := make(map[string]map[string]*Group)
	briefs := newBriefRegistry(resources)
	catalogs := make(map[string]map[string]*Catalog)

	type scenarioWalkItem struct {
		filesystem fs.FS
		path       string
	}
	var scenarioItems []scenarioWalkItem
	err = fs.WalkDir(resources, "scenarios", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			lg.Errorf("error walking scenarios/: %v", err)
			return nil
		}
		if d.IsDir() || filepath.Ext(path) != ".json" {
			return nil
		}
		scenarioItems = append(scenarioItems, scenarioWalkItem{resources, path})
		return nil
	})

	type scenarioWalkResult struct {
		s    *Group
		errs util.ErrorLogger
	}
	scenarioResults := make([]scenarioWalkResult, len(scenarioItems))
	eg := &errgroup.Group{}
	eg.SetLimit(runtime.NumCPU())
	for i, it := range scenarioItems {
		eg.Go(func() error {
			scenarioResults[i].s = loadScenarioGroup(it.filesystem, it.path, &scenarioResults[i].errs)
			return nil
		})
	}
	_ = eg.Wait()

	for _, r := range scenarioResults {
		e.MergeFrom(&r.errs)
		if r.s == nil {
			continue
		}
		s := r.s
		facility := s.facility()
		if _, ok := scenarioGroups[facility][s.Name]; ok {
			e.ErrorString("%s / %s: scenario redefined", facility, s.Name)
		} else {
			if scenarioGroups[facility] == nil {
				scenarioGroups[facility] = make(map[string]*Group)
			}
			scenarioGroups[facility][s.Name] = s
		}
	}
	if err != nil {
		e.Error(err)
	}
	if e.HaveErrors() {
		// Don't keep going since we'll likely crash in the following
		return nil
	}

	// Load video map specs (header-only) for validation.
	mapSpecs := make(map[string]*videomaps.LibrarySpec)
	err = fs.WalkDir(resources, "videomaps", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			lg.Errorf("error walking videomaps: %v", err)
			return nil
		}

		if d.IsDir() {
			return nil
		}

		if strings.HasSuffix(path, ".mappack") {
			if mapSpecs[path], err = videomaps.LoadLibrarySpec(resources, path); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
		}

		return nil
	})
	// Everything after this validates against the video maps.
	if err != nil {
		e.Error(err)
		return nil
	}

	// validateBriefForFacility runs the facility-has-scenarios check and the brief validation
	// pipeline, returning whether the facility is known.
	validateBriefForFacility := func(facility string, content []byte, e *util.ErrorLogger) bool {
		if _, ok := scenarioGroups[facility]; !ok {
			e.ErrorString("brief exists for facility %q which has no scenarios", facility)
			return false
		}

		e.Push(facility + ".md")
		defer e.Pop()

		parsed := brief.ParseMarkdown(content, brief.ParseOptions{})
		for _, msg := range parsed.ParseErrors() {
			e.ErrorString("%s", msg)
		}

		for _, filename := range parsed.VideoMapFiles() {
			if _, ok := mapSpecs[filename]; !ok {
				e.ErrorString("Unknown video map file %q referenced in brief", filename)
			}
		}
		return true
	}

	// Load facility briefs from resources/briefs/<ARTCC>/<facility>.md.
	err = fs.WalkDir(resources, "briefs", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			lg.Errorf("error walking briefs/: %v", err)
			return nil
		}

		if d.IsDir() {
			return nil
		}

		base := filepath.Base(path)
		if filepath.Ext(base) != ".md" || strings.HasPrefix(base, "#") || strings.HasPrefix(base, ".#") {
			return nil
		}

		e.Push("Brief file " + path)
		defer e.Pop()

		facility := strings.ToUpper(strings.TrimSuffix(base, ".md"))
		if expected := scenarioBriefPath(facility); path != expected {
			e.ErrorString("brief for %q expected at %q, found at %q", facility, expected, path)
			return nil
		}

		if content, err := fs.ReadFile(resources, path); err != nil {
			e.Error(err)
		} else if validateBriefForFacility(facility, content, e) {
			briefs.register(facility)
		}

		return nil
	})
	if err != nil {
		e.Error(err)
	}

	// Phase 1: Load and validate all facility configs by walking the
	// configurations/ directory. Every .json file is loaded and validated
	// via Finalize, regardless of whether a scenario references it.
	type configWalkItem struct {
		filesystem fs.FS
		path       string
	}
	var configItems []configWalkItem
	err = fs.WalkDir(resources, "configurations", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			lg.Errorf("error walking configurations/: %v", err)
			return nil
		}
		if d.IsDir() || filepath.Ext(path) != ".json" {
			return nil
		}
		configItems = append(configItems, configWalkItem{resources, path})
		return nil
	})

	configErrs := make([]util.ErrorLogger, len(configItems))
	loadedConfigs := make([]*sim.FacilityConfig, len(configItems))
	eg = &errgroup.Group{}
	eg.SetLimit(runtime.NumCPU())
	for i, it := range configItems {
		eg.Go(func() error {
			fc := configs.load(it.filesystem, it.path, &configErrs[i])
			if fc != nil {
				fc.Finalize(it.path, &configErrs[i])
			}
			loadedConfigs[i] = fc
			return nil
		})
	}
	eg.Wait()

	// All of the loaded facility configs, by path; the phases below resolve
	// cross-facility references (a TRACON's host ARTCC adaptation, neighbor
	// controllers) against this rather than reloading anything.
	facilityConfigs := make(map[string]*sim.FacilityConfig)
	for i, it := range configItems {
		if loadedConfigs[i] != nil {
			facilityConfigs[it.path] = loadedConfigs[i]
		}
	}

	for i := range configErrs {
		e.MergeFrom(&configErrs[i])
	}
	if err != nil {
		e.Error(err)
	}

	// Every facility config lives in its ARTCC's directory, and the ARTCC
	// must have a config of its own there: TRACONs resolve their pseudo-ERAM
	// coordination through it.
	missingARTCC := make(map[string]bool)
	for _, it := range configItems {
		artcc := path.Base(path.Dir(it.path))
		if artccPath := configurationsPath(artcc, artcc); !missingARTCC[artcc] {
			if _, ok := facilityConfigs[artccPath]; !ok {
				missingARTCC[artcc] = true
				e.ErrorString("%s: no config for the ARTCC itself", artccPath)
			}
		}
	}

	// Parse pseudo-ERAM coordination geometry once, so that TRACON scenario
	// groups can share it read-only (see resolveERAMCoordination). This is
	// the host ARTCC's data, so it resolves against the nav database alone
	// rather than any scenario group's fixes.
	for _, it := range configItems {
		if fc := facilityConfigs[it.path]; fc != nil && len(fc.FacilityAdaptation.ArtsCoordination) > 0 {
			e.Push("Facility config " + it.path)
			enroute.ParseGeometry(fc.FacilityAdaptation.ArtsCoordination, fc.FacilityAdaptation.Restrictions, enroute.DBLocator{}, e)
			e.Pop()
		}
	}

	// Phase 2: Attach validated configs to scenario groups and load
	// neighbor controllers. No further config validation is done here.
	// Every scenario group for a facility resolves the same coordination
	// against the same adaptation, so its fixes are checked once.
	coordinationChecked := make(map[string]bool)
	for _, tracon := range scenarioGroups {
		for name, sg := range tracon {
			fc := configs.load(resources, facilityConfigPath(sg), e)
			if fc == nil {
				delete(tracon, name)
				continue
			}

			sg.FacilityConfig = *deep.MustCopy(fc)
			sg.ERAMCoordination = resolveERAMCoordination(sg, facilityConfigs)
			if path := facilityConfigPath(sg); !coordinationChecked[path] {
				coordinationChecked[path] = true
				validateCoordinationFixes(sg.ERAMCoordination, &sg.FacilityConfig.FacilityAdaptation,
					sg.facility(), e)
			}

			// Add missing airports referenced by altimeters and coordination
			// lists from sibling scenario groups. The facility config is
			// shared across all scenario groups for a TRACON, but sub-area
			// scenarios only define a subset of airports.
			addFromSibling := func(airport av.ICAOAirportCode) {
				if _, ok := sg.Airports[airport]; airport == "" || ok {
					return
				}
				for _, sibling := range tracon {
					if sibling == sg {
						continue
					}
					if _, ok := sibling.Airports[airport]; ok {
						if sg.Airports == nil {
							sg.Airports = make(map[av.ICAOAirportCode]*av.Airport)
						}
						sg.Airports[airport] = &av.Airport{} // This is an uninitialized, empty airport that is soley used for altimiter and coordination lists so that they're consistent across areas of a TRACON.
						// For example, for the N90 ISP files, the EWR and LGA airports aren't defined, so when their altimeter and coorindation lists were called from the N90 configuration file, there was no defined airport.
						return
					}
				}
			}
			for _, ap := range sg.FacilityConfig.FacilityAdaptation.Lists.SSA.Altimeters {
				addFromSibling(ap)
			}
			for _, cl := range sg.FacilityConfig.FacilityAdaptation.Lists.Coordination {
				for _, ap := range cl.Airports {
					addFromSibling(ap)
					// Airports in coordination lists must be hold for release.
					if a, ok := sg.Airports[ap]; ok && !a.HoldForRelease && !db.DB.Airports[ap].NonTowered {
						a.HoldForRelease = true
					}
				}
			}

			// Load controllers from neighboring facilities.
			for _, neighborFac := range fc.HandoffIDs {
				neighbor := string(neighborFac.ID)
				loadNeighborControllers(configs, resources, sg, neighbor, fc.HandoffIDs, e)
			}
		}
	}

	// Final tidying before we return the loaded scenarios. Per-scenario
	// Finalize is the dominant cost here; do them in parallel.
	type phase3Task struct {
		tname, groupName string
		sgroup           *Group
		mapSpec          *videomaps.LibrarySpec
		vfErr            string // pre-validation error, if any
		localCatalogs    map[string]map[string]*Catalog
		localE           util.ErrorLogger
	}
	var phase3Tasks []*phase3Task

	for tname, tracon := range scenarioGroups {
		scenarioNames := make(map[string]string)
		// Sequentially handle cheap per-TRACON checks that read shared state.
		e.Push("TRACON " + tname)
		for groupName, sgroup := range tracon {
			e.Push(sgroup.SourceFile)
			e.Push("Scenario group " + groupName)
			for scenarioName := range sgroup.Scenarios {
				if other, ok := scenarioNames[scenarioName]; ok {
					e.ErrorString("scenario %q is also defined in the %q scenario group",
						scenarioName, other)
				}
				scenarioNames[scenarioName] = groupName
			}
			e.Pop() // Scenario group
			e.Pop() // SourceFile

			t := &phase3Task{tname: tname, groupName: groupName, sgroup: sgroup}
			fa := &sgroup.FacilityConfig.FacilityAdaptation
			if vf := fa.VideoMapFile; vf == "" {
				t.vfErr = `no "video_map_file" specified`
			} else if mapSpec, ok := mapSpecs[vf]; !ok {
				t.vfErr = fmt.Sprintf("no mapSpec for video map %q found. Options: %s",
					vf, strings.Join(util.SortedMapKeys(mapSpecs), ", "))
			} else {
				t.mapSpec = mapSpec
			}
			phase3Tasks = append(phase3Tasks, t)
		}
		e.Pop() // TRACON
	}

	eg = &errgroup.Group{}
	eg.SetLimit(runtime.NumCPU())
	for _, t := range phase3Tasks {
		t.localE.Push("TRACON " + t.tname)
		t.localE.Push(t.sgroup.SourceFile)
		t.localE.Push("Scenario group " + t.groupName)
		if t.vfErr != "" {
			t.localE.ErrorString("%s", t.vfErr)
			continue
		}
		t.localCatalogs = make(map[string]map[string]*Catalog)

		eg.Go(func() error {
			t.sgroup.Finalize(&t.localE, t.localCatalogs, t.mapSpec, mapSpecs)
			return nil
		})
	}
	_ = eg.Wait()

	// Locations are checked after every group is finalized, since the walk
	// reads everything a group points to. Groups that reported errors while
	// finalizing are skipped: a location that failed to resolve has been
	// reported already.
	eg = &errgroup.Group{}
	eg.SetLimit(runtime.NumCPU())
	for _, t := range phase3Tasks {
		if !t.localE.HaveErrors() {
			eg.Go(func() error {
				checkLocations(t.sgroup, &t.localE)
				return nil
			})
		}
	}
	_ = eg.Wait()

	// Merge per-task results.
	for _, t := range phase3Tasks {
		e.MergeFrom(&t.localE)
		for facility, m := range t.localCatalogs {
			if catalogs[facility] == nil {
				catalogs[facility] = make(map[string]*Catalog)
			}
			maps.Copy(catalogs[facility], m)
		}
	}

	// Walk all of the scenario groups to get all of the possible departing aircraft
	// types to see where V2 is needed in the performance database..
	acTypes := make(map[string]struct{})

	for _, tracon := range scenarioGroups {
		for _, sg := range tracon {
			for _, ap := range sg.Airports {
				for _, dep := range ap.Departures {
					for _, al := range dep.Airlines {
						for _, ac := range al.Aircraft(db.Lookups{}) {
							acTypes[ac.ICAO] = struct{}{}
						}
					}
				}
			}
		}
	}
	var missing []string
	for t := range util.SortedMap(acTypes) {
		if db.DB.AircraftPerformance[t].Speed.V2 == 0 {
			missing = append(missing, t)
		}
	}
	lg.Infof("Missing V2 in performance database: %s", strings.Join(missing, ", "))

	emergencies := loadEmergencies(resources, e)

	timetableCatalog, err := traffic.LoadBuiltinTimetables(resources)
	if err != nil {
		e.Error(err)
	} else {
		attachTimetables(catalogs, scenarioGroups, timetableCatalog, e)
	}
	attachHistoricalFlightIntervals(resources, catalogs, lg)
	finalizeTrafficSources(catalogs, e)
	checkInboundAssignments(scenarioGroups, e)
	checkDepartureAssignments(scenarioGroups, e)
	checkATISAirports(scenarioGroups, catalogs, e)

	lg.Infof("scenario.Load total: %s", time.Since(start))
	return &Tables{
		Resources:   resources,
		Hash:        hash,
		Groups:      scenarioGroups,
		Catalogs:    catalogs,
		MapSpecs:    mapSpecs,
		Briefs:      briefs,
		Emergencies: emergencies,
	}
}

// hashScenarioFiles returns a hash of the names and contents of the scenario
// and facility configuration files in the resources: the files that a sim's
// configuration is built from.
func hashScenarioFiles(resources fs.FS) (string, error) {
	h := sha256.New()
	for _, dir := range []string{"scenarios", "configurations"} {
		err := fs.WalkDir(resources, dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".json" {
				return err
			}
			contents, err := fs.ReadFile(resources, path)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "%s %d\n", path, len(contents))
			h.Write(contents)
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ListAllScenarios returns a sorted list of all available scenarios in TRACON/scenario format
func ListAllScenarios(lg *log.Logger) ([]string, error) {
	var e util.ErrorLogger
	tables := Load(util.GetResourcesFS(), &e, lg)
	if e.HaveErrors() {
		return nil, fmt.Errorf("failed to load scenarios")
	}

	var scenarios []string
	for tracon, groups := range tables.Groups {
		for _, group := range groups {
			for scenarioName := range group.Scenarios {
				scenarios = append(scenarios, tracon+"/"+scenarioName)
			}
		}
	}

	slices.Sort(scenarios)
	return scenarios, nil
}

// WXFacilities loads the scenarios and returns the airports and facilities
// that vice's weather pipeline should cover: the airports where a scenario
// has IFR departures or arrivals, and the scenarios' TRACONs. (Center
// scenario groups specify an ARTCC rather than a TRACON; the ARTCCs to cover
// don't depend on which have scenarios.)
func WXFacilities(lg *log.Logger) (wx.Facilities, error) {
	var e util.ErrorLogger
	tables := Load(util.GetResourcesFS(), &e, lg)
	if e.HaveErrors() {
		e.PrintErrors(lg)
		return wx.Facilities{}, fmt.Errorf("failed to load scenarios")
	}

	var tracons []string
	for _, groups := range tables.Groups {
		for _, sg := range groups {
			if sg.TRACON != "" {
				tracons = append(tracons, sg.TRACON)
			}
		}
	}

	var airports []string
	for _, catalogs := range tables.Catalogs {
		for _, catalog := range catalogs {
			for _, spec := range catalog.Scenarios {
				departures, arrivals := spec.LaunchConfig.IFRAirports()
				for ap := range departures {
					airports = append(airports, string(ap))
				}
				for ap := range arrivals {
					airports = append(airports, string(ap))
				}
			}
		}
	}

	return wx.MakeFacilities(airports, tracons), nil
}

// loadEmergencies loads and validates the emergencies.json resource file.
// Errors are reported via the ErrorLogger.
func loadEmergencies(resources fs.FS, e *util.ErrorLogger) []sim.Emergency {
	e.Push("File emergencies.json")
	defer e.Pop()

	r, err := resources.Open("emergencies.json")
	if err != nil {
		e.Error(err)
		return nil
	}
	defer r.Close()

	var emap map[string][]sim.Emergency // "emergencies": [ ... ]
	if err := util.UnmarshalJSON(r, &emap); err != nil {
		e.Error(err)
		return nil
	}
	emergencies := emap["emergencies"]

	if len(emergencies) == 0 {
		e.ErrorString(`No "emergencies" found`)
		return nil
	}

	namesSeen := make(map[string]struct{})
	for i := range emergencies {
		em := &emergencies[i] // so we can modify it...

		if _, ok := namesSeen[em.Name]; ok {
			e.ErrorString("Duplicate emergency name %q", em.Name)
			continue
		}
		namesSeen[em.Name] = struct{}{}

		e.Push(em.Name)

		// Default weight to 1.0 if not specified
		if em.Weight == 0 {
			em.Weight = 1
		}

		if em.ApplicableToString == "" {
			e.ErrorString("missing required field 'applicable_to'")
		} else {
			for typeStr := range strings.SplitSeq(em.ApplicableToString, ",") {
				typeStr = strings.TrimSpace(typeStr)
				switch typeStr {
				case "departure":
					em.ApplicableTo |= sim.EmergencyApplicabilityDeparture
				case "arrival":
					em.ApplicableTo |= sim.EmergencyApplicabilityArrival
				case "external":
					em.ApplicableTo |= sim.EmergencyApplicabilityExternal
				case "approach":
					em.ApplicableTo |= sim.EmergencyApplicabilityApproach
				default:
					e.ErrorString(`invalid "applicable_to" value %q: must be one or more of "departure", "arrival", "external", "approach" (comma-separated)`,
						typeStr)
				}
			}
		}

		if len(em.Stages) == 0 {
			e.ErrorString(`no emergency "stages" defined`)
		}
		for i, stage := range em.Stages {
			// transmission is required unless request_return is true
			if stage.Transmission == "" && !stage.RequestReturn {
				e.ErrorString(`stage %d missing required field "transmission"`, i)
			}
			// duration_minutes is required for all stages except the last one
			isLastStage := i == len(em.Stages)-1
			if !isLastStage {
				if stage.DurationMinutes[1] == 0 {
					e.ErrorString(`stage %d missing required field "duration_minutes"`, i)
				}
				if stage.DurationMinutes[0] > stage.DurationMinutes[1] {
					e.ErrorString(`First value in "duration_minutes" cannot be greater than second`)
				}
			}
		}
		e.Pop()
	}

	return emergencies
}
