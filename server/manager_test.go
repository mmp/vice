// server/manager_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/navtrace"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"log/slog"

	"github.com/brunoga/deep"
)

// A request names its scenario, and nothing has vetted the name by the time it
// arrives. A group is catalogued only if it has a scenario that can be flown,
// so neither the catalog nor the scenario in it can be taken on faith.
func TestMakeSimConfigurationRejectsUnknownScenario(t *testing.T) {
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	var sm SimManager
	sm.scenarios.Store(&scenario.Tables{
		Groups: map[string]map[string]*scenario.Group{
			"ABC": {"Group": {}},
		},
		Catalogs: map[string]map[string]*scenario.Catalog{
			"ABC": {"Group": {Scenarios: map[string]*scenario.Spec{"Known": {}}}},
		},
	})

	for _, tc := range []struct{ facility, group, scenario string }{
		{"ABC", "Group", "Unknown"}, // catalogued group, scenario that isn't in it
		{"ABC", "Uncatalogued", "Known"},
		{"XYZ", "Group", "Known"},
	} {
		req := &NewSimRequest{ScenarioSelection: sim.ScenarioSelection{Facility: tc.facility, GroupName: tc.group,
			ScenarioName: tc.scenario}}
		_, err := sm.makeSimConfiguration(req, lg)
		if !errors.Is(err, ErrInvalidSimConfiguration) {
			t.Errorf("%s/%s/%s: error is %v, want %v", tc.facility, tc.group, tc.scenario,
				err, ErrInvalidSimConfiguration)
		}
	}
}

// A scenario the catalog has can still be asked for with traffic it doesn't
// offer, which is the server's call to make and not the client's.
func TestMakeSimConfigurationRejectsUnofferedTraffic(t *testing.T) {
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	var sm SimManager
	sm.scenarios.Store(&scenario.Tables{
		Groups: map[string]map[string]*scenario.Group{
			"ABC": {"Group": {}},
		},
		Catalogs: map[string]map[string]*scenario.Catalog{
			"ABC": {"Group": {Scenarios: map[string]*scenario.Spec{
				"Known": {TrafficSources: []sim.TrafficSource{sim.TrafficSourceScenario}},
			}}},
		},
	})

	req := &NewSimRequest{ScenarioSelection: sim.ScenarioSelection{Facility: "ABC", GroupName: "Group", ScenarioName: "Known"}}
	req.LaunchConfig.TrafficSource = sim.TrafficSourceHistorical
	if _, err := sm.makeSimConfiguration(req, lg); !errors.Is(err, ErrInvalidTrafficSource) {
		t.Errorf("error is %v, want %v", err, ErrInvalidTrafficSource)
	}
}

// The public server registers the same RPC methods as a local one, so anyone
// can send it a whole sim to run.
func TestPublicServerRefusesAddLocal(t *testing.T) {
	sm := &SimManager{
		sessionsByName:  make(map[string]*simSession),
		sessionsByToken: make(map[string]*simSession),
		lg:              &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
	}

	var result NewSimResult
	if err := sm.AddLocal(&AddLocalRequest{}, &result); !errors.Is(err, ErrNotLocalServer) {
		t.Errorf("error is %v, want %v", err, ErrNotLocalServer)
	}
	if len(sm.sessionsByName) != 0 {
		t.Errorf("%d sessions after a refused AddLocal, want none", len(sm.sessionsByName))
	}
}

func TestNewSimPanicReturnsError(t *testing.T) {
	if log.RaceEnabled {
		t.Skip("crash recovery is disabled under -race")
	}

	sm := &SimManager{
		lg: log.New(false, "error", t.TempDir()),
	}
	var result NewSimResult
	err := sm.NewSim(&NewSimRequest{}, &result)
	if err == nil {
		t.Fatal("expected non-nil error after panic in NewSim")
	}
}

// Every client that connects lists the running sims, and a session stays
// locked for as long as its sim takes over a request; one that never finished
// once wedged every connection to the server. The listing has to answer while
// a session is locked, with the consolidation its requests left.
func TestGetRunningSimsDoesNotWaitOnSessions(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a sim")
	}
	t.Parallel()

	_, sm := makeTestSimManager(t)
	req := makeTestSimRequest(t, sm, "PHL", "KPHL Depart 27L Land 27R/35")
	var result NewSimResult
	if err := sm.NewSim(&req, &result); err != nil {
		t.Fatal(err)
	}
	sd := &dispatcher{sm: sm}
	var update SimStateUpdate
	args := &DeconsolidateTCPArgs{ControllerToken: result.ControllerToken, TCP: "1S"}
	if err := sd.DeconsolidateTCP(args, &update); err != nil || update.SimErrorMessage != "" {
		t.Fatalf("deconsolidating 1S: %v %s", err, update.SimErrorMessage)
	}

	ss := sm.sessionsByName[req.NewSimName]
	ss.mu.Lock(ss.lg)
	defer ss.mu.Unlock(ss.lg)

	listed := make(chan map[string]*RunningSim, 1)
	go func() {
		var running map[string]*RunningSim
		if err := sm.GetRunningSims(0, &running); err != nil {
			t.Error(err)
		}
		listed <- running
	}()

	var running map[string]*RunningSim
	select {
	case running = <-listed:
	case <-time.After(5 * time.Second):
		t.Fatal("GetRunningSims waited on a locked session")
	}

	rs, ok := running[req.NewSimName]
	if !ok {
		t.Fatalf("%s not listed in %v", req.NewSimName, running)
	}
	cons := rs.CurrentConsolidation["1N"]
	if !slices.Equal(cons.Initials, []string{"XX"}) ||
		slices.ContainsFunc(cons.SecondaryTCPs, func(s sim.SecondaryTCP) bool { return s.TCP == "1S" }) {
		t.Errorf("1N consolidation %+v, want XX signed in and 1S deconsolidated", cons)
	}
	if p := rs.CurrentConsolidation["1S"].PrimaryTCP; p != "1S" {
		t.Errorf("1S primary TCP %q, want 1S", p)
	}
}

// A sim that never finishes a request can hold up only what is waiting on it.
// Signing off from it, joining it, and reading the status page all wait on its
// lock, and none of them may hold the manager's while they do, lest everyone
// else wait too.
func TestStuckSessionDoesNotWedgeServer(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a sim")
	}
	t.Parallel()

	_, sm := makeTestSimManager(t)
	req := makeTestSimRequest(t, sm, "PHL", "KPHL Depart 27L Land 27R/35")
	var result NewSimResult
	if err := sm.NewSim(&req, &result); err != nil {
		t.Fatal(err)
	}

	ss := sm.sessionsByName[req.NewSimName]
	ss.mu.Lock(ss.lg)
	defer ss.mu.Unlock(ss.lg)

	go sm.SignOff(result.ControllerToken)
	go sm.ConnectToSim(&JoinSimRequest{SimName: req.NewSimName, TCW: "1S", Initials: "YY"}, &NewSimResult{})
	go sm.GetSimStatus()
	// Give them time to reach the session's lock. Were one to hold the
	// manager's while it waited there, the calls below would never return.
	time.Sleep(250 * time.Millisecond)

	answered := make(chan struct{})
	go func() {
		var running map[string]*RunningSim
		if err := sm.GetRunningSims(0, &running); err != nil {
			t.Error(err)
		}
		sm.LookupController(result.ControllerToken)
		close(answered)
	}()
	select {
	case <-answered:
	case <-time.After(5 * time.Second):
		t.Fatal("the server waited on a stuck session")
	}
}

// Two controllers asking for the same TCW at once can't both get it: the TCW
// found free has to stay free until the controller who found it signs on.
func TestConcurrentSignOnsAtOneTCW(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a sim")
	}
	t.Parallel()

	_, sm := makeTestSimManager(t)
	req := makeTestSimRequest(t, sm, "PHL", "KPHL Depart 27L Land 27R/35")
	var result NewSimResult
	if err := sm.NewSim(&req, &result); err != nil {
		t.Fatal(err)
	}

	errs := make(chan error)
	for _, initials := range []string{"YY", "ZZ"} {
		go func() {
			join := &JoinSimRequest{SimName: req.NewSimName, TCW: "1S", Initials: initials}
			errs <- sm.ConnectToSim(join, &NewSimResult{})
		}()
	}
	var signedOn, occupied int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			signedOn++
		case errors.Is(err, ErrTCWAlreadyOccupied):
			occupied++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if signedOn != 1 || occupied != 1 {
		t.Errorf("%d signed on and %d found 1S occupied, want one of each", signedOn, occupied)
	}
}

// oneFacilityFS is the resources with only one facility's scenario file in
// them, since loading all of them takes seconds. It has no briefs, because a
// brief for a facility without scenarios is an error.
type oneFacilityFS struct {
	fs.StatFS
	scenarioFile string
}

func (o oneFacilityFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(o.StatFS, name)
	return slices.DeleteFunc(entries, func(e fs.DirEntry) bool {
		return name == "briefs" || (name == "scenarios" && e.Name() != o.scenarioFile)
	}), err
}

// loadTestScenarios loads the PHL scenarios in the resources, which the tests
// share.
var loadTestScenarios = sync.OnceValues(func() (*scenario.Tables, error) {
	db.InitDB()
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	var e util.ErrorLogger
	tables := scenario.Load(oneFacilityFS{util.GetResourcesFS(), "phl.json"}, &e, lg)
	if e.HaveErrors() {
		return nil, fmt.Errorf("loading scenarios: %s", e.String())
	}
	return tables, nil
})

// makeTestSimManager returns a SimManager over the PHL scenarios in the
// resources, with no server to talk to.
func makeTestSimManager(t *testing.T) (*log.Logger, *SimManager) {
	t.Helper()

	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), LogDir: t.TempDir()}

	tables, err := loadTestScenarios()
	if err != nil {
		t.Fatal(err)
	}

	sm := &SimManager{
		sessionsByName:  make(map[string]*simSession),
		sessionsByToken: make(map[string]*simSession),
		// With no server to ask, weather comes from the bundled resources.
		wxProvider: wx.MakeProvider("", lg),
		lg:         lg,
	}
	sm.scenarios.Store(tables)

	return lg, sm
}

// makeTestSimRequest returns a request for a new sim running the given
// scenario with its default traffic, starting when the resources have
// weather for the facility.
func makeTestSimRequest(t *testing.T, sm *SimManager, facility, scenarioName string) NewSimRequest {
	t.Helper()

	tables := sm.scenarios.Load()
	for groupName, catalog := range util.SortedMap(tables.Catalogs[facility]) {
		spec, ok := catalog.Scenarios[scenarioName]
		if !ok {
			continue
		}

		req := MakeNewSimRequest()
		req.Facility, req.GroupName, req.ScenarioName = facility, groupName, scenarioName
		req.LaunchConfig = spec.LaunchConfig
		req.Initials = "XX"
		req.Privileged = true // so every aircraft takes commands
		intervals := wx.FacilityTimeIntervals(facility)
		if len(intervals) == 0 {
			t.Fatalf("%s: no weather in the resources", facility)
		}
		req.StartTime = intervals[0].Start().Add(2 * time.Hour)
		if src := &req.LaunchConfig.TrafficSource; !slices.Contains(spec.TrafficSources, *src) {
			*src = spec.TrafficSources[0]
		}
		return req
	}
	t.Fatalf("%s/%s: no such scenario", facility, scenarioName)
	return NewSimRequest{}
}

// A session records each aircraft's flight to a trace under the log
// directory: the ticks it flies, the commands it is given with who gave
// them, and how it ended.
func TestSessionRecordsTraces(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a sim")
	}
	t.Parallel()

	lg, sm := makeTestSimManager(t)
	callsign := runSimWithHeadingCommand(t, sm)

	paths, err := filepath.Glob(filepath.Join(lg.LogDir, "navtraces", "*", "*_"+string(callsign)+navtrace.HumanExt))
	if err != nil || len(paths) != 1 {
		all, _ := filepath.Glob(filepath.Join(lg.LogDir, "navtraces", "*", "*"))
		t.Fatalf("trace of %s: %v %v; traces written: %v", callsign, paths, err, all)
	}
	tr, err := navtrace.Load(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if tr.Header.Facility != "PHL" || tr.Header.Callsign != string(callsign) {
		t.Errorf("header: %+v", tr.Header)
	}
	ticks, commands := 0, 0
	for _, r := range tr.Records {
		if r.Tick != nil {
			ticks++
		}
		if c := r.Command; c != nil && c.Name == "AssignHeading" {
			commands++
			if c.Controller != "1N" || !c.Human {
				t.Errorf("heading recorded from %q human %v", c.Controller, c.Human)
			}
		}
	}
	if ticks == 0 || commands != 1 {
		t.Errorf("%d ticks and %d heading commands recorded", ticks, commands)
	}
	if end := tr.End(); end == nil || end.Reason != "session ended" {
		t.Errorf("end: %+v", end)
	}
}

// simConfiguration is everything in a sim that its configuration fixes.
type simConfiguration struct {
	Static               sim.StaticState
	ControlPositions     map[sim.TCP]*av.Controller
	VirtualControllers   []sim.TCP
	InboundAssignments   map[string]sim.TCP
	DepartureAssignments map[string]sim.TCP
	GoAroundAssignments  map[string]sim.TCP
	DefaultConsolidation sim.PositionConsolidation
	VFRReportingPoints   []av.VFRReportingPoint
	WeatherStations      []av.ICAOAirportCode
	METAR                map[av.ICAOAirportCode][]wx.METAR
}

// simConfigurationJSON returns the sim's configuration as JSON after one
// round trip, so that a sim that was saved and one that wasn't compare equal.
func simConfigurationJSON(t *testing.T, s *sim.Sim) []byte {
	t.Helper()

	b, err := json.Marshal(simConfiguration{
		Static:               s.State.StaticState,
		ControlPositions:     s.ControlPositions,
		VirtualControllers:   s.VirtualControllers,
		InboundAssignments:   s.InboundAssignments,
		DepartureAssignments: s.DepartureAssignments,
		GoAroundAssignments:  s.GoAroundAssignments,
		DefaultConsolidation: s.ScenarioDefaultConsolidation,
		VFRReportingPoints:   s.VFRReportingPoints,
		WeatherStations:      s.WeatherStations,
		METAR:                s.METAR,
	})
	if err != nil {
		t.Fatal(err)
	}
	var sc simConfiguration
	if err := json.Unmarshal(b, &sc); err != nil {
		t.Fatal(err)
	}
	if b, err = json.Marshal(sc); err != nil {
		t.Fatal(err)
	}
	return b
}

// A saved sim has nothing of what its scenario's configuration fixes, which
// is most of a sim. A local server that restores one builds all of that from
// the scenario and facility files again, so the restored sim has what the
// saved one had.
func TestAddLocalRestoresConfiguration(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a sim")
	}
	t.Parallel()

	_, sm := makeTestSimManager(t)
	sm.local = true

	req := makeTestSimRequest(t, sm, "PHL", "KPHL Depart 27L Land 27R/35")
	var result NewSimResult
	if err := sm.NewSim(&req, &result); err != nil {
		t.Fatal(err)
	}

	var saved, want []byte
	ss := sm.sessionsByName[req.NewSimName]
	ss.withSim(func() {
		var err error
		if saved, err = ss.sim.GetSerializeSimJSON(); err != nil {
			t.Fatal(err)
		}
		want = simConfigurationJSON(t, ss.sim)
		if len(ss.sim.State.Airports) == 0 || len(ss.sim.ControlPositions) == 0 || len(ss.sim.METAR) == 0 {
			t.Error("saving the sim took its configuration from it")
		}
		ss.sim.Destroy()
	})

	var restored *sim.Sim
	if err := json.Unmarshal(saved, &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored.State.Airports) != 0 || len(restored.State.InboundFlows) != 0 ||
		len(restored.ControlPositions) != 0 || len(restored.METAR) != 0 {
		t.Error("the saved sim has scenario configuration in it")
	}
	if len(saved) > len(want) {
		t.Errorf("the saved sim is %d bytes, more than the %d of the configuration it leaves out", len(saved), len(want))
	}

	var restoredResult NewSimResult
	if err := sm.AddLocal(&AddLocalRequest{Sim: restored, Initials: "XX"}, &restoredResult); err != nil {
		t.Fatal(err)
	}
	if restoredResult.Selection.ScenarioName != req.ScenarioName {
		t.Errorf("restored sim is of %q, want %q", restoredResult.Selection.ScenarioName, req.ScenarioName)
	}
	ss = sm.sessionsByName[""]
	ss.withSim(func() {
		if got := simConfigurationJSON(t, ss.sim); !bytes.Equal(got, want) {
			t.Error("the restored sim's configuration differs from the saved sim's")
		}
		ss.sim.Step(5 * time.Second)
		ss.sim.Destroy()
	})

	// A saved sim isn't restored if the scenario files changed since it was
	// saved, or if its scenario is gone.
	for _, tc := range []struct {
		what string
		edit func(s *sim.Sim)
		want error
	}{
		{"changed scenario files", func(s *sim.Sim) { s.ScenarioHash = "another" }, sim.ErrScenarioFilesChanged},
		{"a missing scenario", func(s *sim.Sim) { s.Selection.ScenarioName = "No such scenario" }, ErrInvalidSimConfiguration},
	} {
		// Not into restored, which is a sim that is running.
		var s *sim.Sim
		if err := json.Unmarshal(saved, &s); err != nil {
			t.Fatal(err)
		}
		tc.edit(s)
		err := sm.AddLocal(&AddLocalRequest{Sim: s, Initials: "XX"}, &restoredResult)
		if !errors.Is(err, tc.want) {
			t.Errorf("restoring a sim of %s: error is %v, want %v", tc.what, err, tc.want)
		}
	}
}

// A request's launch config can name any airport. One that the scenario
// doesn't have traffic at would leave the sim with an airport it knows
// nothing about.
func TestMakeSimConfigurationRejectsForeignTraffic(t *testing.T) {
	if testing.Short() {
		t.Skip("loads the scenarios")
	}

	lg, sm := makeTestSimManager(t)
	req := makeTestSimRequest(t, sm, "PHL", "KPHL Depart 27L Land 27R/35")
	req.LaunchConfig = deep.MustCopy(req.LaunchConfig)
	if _, err := sm.makeSimConfiguration(&req, lg); err != nil {
		t.Fatalf("the scenario's own launch config: %v", err)
	}

	req.LaunchConfig.DepartureRates["KZZZ"] = map[av.RunwayID]map[string]float32{"9": {"": 1}}
	if _, err := sm.makeSimConfiguration(&req, lg); !errors.Is(err, ErrInvalidSimConfiguration) {
		t.Errorf("departures at an airport the scenario lacks: error is %v, want %v", err, ErrInvalidSimConfiguration)
	}
}

// runSimWithHeadingCommand steps a PHL sim a few seconds, gives one of its
// airborne aircraft a heading from a human controller, destroys the sim, and
// returns the aircraft's callsign.
func runSimWithHeadingCommand(t *testing.T, sm *SimManager) av.ADSBCallsign {
	t.Helper()

	req := makeTestSimRequest(t, sm, "PHL", "KPHL Depart 27L Land 27R/35")
	var result NewSimResult
	if err := sm.NewSim(&req, &result); err != nil {
		t.Fatal(err)
	}
	ss := sm.sessionsByName[req.NewSimName]

	// Let the aircraft fly a few ticks, give one a heading, and let it fly on.
	var callsign av.ADSBCallsign
	ss.withSim(func() {
		ss.sim.Step(3 * time.Second)
		for cs, ac := range util.SortedMap(ss.sim.Aircraft) {
			if ac.IsAirborne() {
				callsign = cs
				break
			}
		}
		if callsign == "" {
			t.Fatal("no airborne aircraft")
		}
		if res := ss.sim.RunScriptedControlCommands("1N", callsign, "H270"); res.Error != nil {
			t.Fatalf("%s: %v", callsign, res.Error)
		}
		ss.sim.Step(2 * time.Second)
		ss.sim.Destroy()
	})
	return callsign
}

// A local server writes no trace files; it uploads the traces of the
// aircraft that a human commanded, and the public server saves them.
func TestLocalSessionUploadsTraces(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a sim")
	}
	t.Parallel()

	lg, sm := makeTestSimManager(t)
	var mu sync.Mutex
	var uploads [][]byte
	sm.local = true
	sm.uploadNavTrace = func(trace []byte) {
		mu.Lock()
		uploads = append(uploads, trace)
		mu.Unlock()
	}
	callsign := runSimWithHeadingCommand(t, sm)

	if files, _ := filepath.Glob(filepath.Join(lg.LogDir, "navtraces", "*", "*")); len(files) > 0 {
		t.Errorf("a local server wrote trace files: %v", files)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(uploads) != 1 {
		t.Fatalf("%d traces uploaded, want 1", len(uploads))
	}

	root := filepath.Join(t.TempDir(), "navtraces")
	store := navtrace.NewUploadStore(root, nil, lg)
	store.Save(uploads[0])
	paths, _ := filepath.Glob(filepath.Join(root, "*", "*_"+string(callsign)+navtrace.HumanExt))
	if len(paths) != 1 {
		t.Fatalf("saved %v", paths)
	}
	if tr, err := navtrace.Load(paths[0]); err != nil || tr.Header.Callsign != string(callsign) {
		t.Errorf("saved trace: %v", err)
	}
}
