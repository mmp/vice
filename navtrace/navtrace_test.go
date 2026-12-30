// navtrace/navtrace_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package navtrace

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/wx"
)

func TestWriteAndLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "traces")
	s, err := NewSession(dir, "N90", "KJFK Depart 4L Land 4L/R", "abc123", nil)
	if err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	w := s.Begin(Aircraft{Callsign: "AAL123", AircraftType: "A320", Rules: av.FlightRulesIFR,
		Flight: av.FlightTypeArrival, Departure: "KBOS", Arrival: "KJFK", Time: start})

	n := &nav.Nav{}
	n.FlightState.Altitude = 11000
	w.Start(n)

	w.SetOrigin("1F", true)
	w.Command("AssignHeading", math.MagneticHeading(270), av.TurnLeft, nav.NewTime(start), time.Duration(0))
	w.ClearOrigin()
	w.Lookup("waypoint", "ROBUC", nav.LookupResult[math.Point2LL]{Value: math.Point2LL{-73.5, 40.5}, OK: true})

	dir10, gust := 270, 25
	metar := &wx.METAR{WindDir: &dir10, WindSpeed: 15, WindGust: &gust}
	wxs := wx.MakeSample([2]float32{0.01, -0.02}, 7, -2, 1012)
	for i := range 3 {
		if i == 2 {
			metar = &wx.METAR{WindSpeed: 3} // variable
		}
		n.FlightState.Altitude -= 100
		w.Update(nav.UpdateRecord{
			Time: nav.NewTime(start.Add(time.Duration(i+1) * time.Second)), Weather: wxs, METAR: metar,
			Rules: av.FlightRulesIFR, State: n.FlightState,
			Result: nav.UpdateResult{PassedWaypoint: &av.Waypoint{Fix: "ROBUC"}},
		})
	}
	w.SetOrigin("4N", false)
	w.Command("DescendViaSTAR", "LENDY8", (*float32)(nil), nav.NewTime(start.Add(3*time.Second)), time.Duration(0))
	if err := w.End("landed", start.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	if base := filepath.Base(w.Path()); !strings.HasPrefix(base, "N90_20") || !strings.HasSuffix(base, "_AAL123"+HumanExt) {
		t.Errorf("a human-controlled trace was written to %s", w.Path())
	}

	tr, err := Load(w.Path())
	if err != nil {
		t.Fatal(err)
	}
	h := tr.Header
	if h.Callsign != "AAL123" || h.Rules != "IFR" || h.Flight != "arrival" || h.Facility != "N90" ||
		h.Revision != "abc123" || h.Departure != "KBOS" {
		t.Errorf("header: %+v", h)
	}
	var back nav.Nav
	if err := json.Unmarshal(h.Nav, &back); err != nil || back.FlightState.Altitude != 11000 {
		t.Errorf("header nav: %v, altitude %v", err, back.FlightState.Altitude)
	}

	var kinds []string
	for _, r := range tr.Records {
		switch {
		case r.Command != nil:
			kinds = append(kinds, "cmd "+r.Command.Name)
		case r.Lookup != nil:
			kinds = append(kinds, "lookup "+r.Lookup.Kind+" "+r.Lookup.Key)
		case r.Tick != nil:
			kinds = append(kinds, "tick")
		case r.End != nil:
			kinds = append(kinds, "end "+r.End.Reason)
		}
	}
	want := "cmd AssignHeading|lookup waypoint ROBUC|tick|tick|tick|cmd DescendViaSTAR|end landed"
	if got := strings.Join(kinds, "|"); got != want {
		t.Errorf("records: %s\nwant:    %s", got, want)
	}

	cmd := tr.Records[0].Command
	if cmd.Controller != "1F" || !cmd.Human || len(cmd.Args) != 4 || string(cmd.Args[0]) != "270" ||
		!cmd.Time.Equal(start) {
		t.Errorf("command: %+v", cmd)
	}
	if cmd := tr.Records[5].Command; cmd.Controller != "4N" || cmd.Human {
		t.Errorf("virtual controller's command: %+v", cmd)
	}

	ticks := []*Tick{tr.Records[2].Tick, tr.Records[3].Tick, tr.Records[4].Tick}
	if ticks[0].METAR == nil || ticks[1].METAR != nil || ticks[2].METAR == nil {
		t.Errorf("METAR recorded on ticks %v %v %v; want on the first and when it changes",
			ticks[0].METAR != nil, ticks[1].METAR != nil, ticks[2].METAR != nil)
	}
	if m := ticks[0].METAR; m.Direction == nil || *m.Direction != 270 || m.Speed != 15 || m.Gust == nil {
		t.Errorf("first METAR: %+v", m)
	}
	if ticks[2].METAR.Direction != nil {
		t.Errorf("variable wind recorded with a direction: %+v", ticks[2].METAR)
	}
	if ticks[0].Passed != "ROBUC" || ticks[0].Altitude != 10900 || ticks[0].Temperature != 7 ||
		ticks[0].Wind != wxs.WindVec() {
		t.Errorf("first tick: %+v", ticks[0])
	}
	if sample := wx.MakeSample(ticks[0].Wind, ticks[0].Temperature, ticks[0].Dewpoint, ticks[0].Pressure); sample != wxs {
		t.Errorf("weather doesn't round trip: %v, want %v", sample, wxs)
	}

	end := tr.End()
	if end == nil || len(end.Controllers) != 2 || end.Controllers[0].Name != "1F" || !end.Controllers[0].Human ||
		end.Controllers[0].Commands != 1 || end.Controllers[1].Human {
		t.Errorf("end: %+v", end)
	}
	if !tr.HumanControlled() {
		t.Error("not human controlled")
	}
}

// A Writer whose Nav never reported leaves no file; one still open when the
// session closes is ended by it; and a second trace for the same callsign in
// the same second gets its own file.
func TestSessionClose(t *testing.T) {
	dir := t.TempDir()
	s, err := NewSession(dir, "PHL", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	ac := Aircraft{Callsign: "N123AB", Rules: av.FlightRulesVFR, Flight: av.FlightTypeDeparture, Time: now}

	silent := s.Begin(ac)
	flying := s.Begin(ac)
	flying.Start(&nav.Nav{})
	again := s.Begin(ac)
	again.Start(&nav.Nav{})
	if err := again.End("exited", now); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := silent.End("exited", now); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 2 || !strings.HasPrefix(names[0], "PHL_20") || !strings.Contains(names[0], "_N123AB") ||
		!strings.Contains(names[1], "_N123AB") || names[0] == names[1] {
		t.Errorf("files: %v, want two named by facility, time, and callsign", names)
	}

	tr, err := Load(flying.Path())
	if err != nil {
		t.Fatal(err)
	}
	if end := tr.End(); end == nil || end.Reason != "session ended" || !end.Time.Equal(now.Add(time.Minute)) {
		t.Errorf("end: %+v", end)
	}
	if tr.HumanControlled() {
		t.Error("human controlled with no commands")
	}
}

func TestSessionDirName(t *testing.T) {
	start := time.Date(2026, 10, 6, 2, 30, 5, 0, time.UTC)
	if got, want := SessionDirName(start, "N90", "KJFK Depart 4L / Land 4L/R"), "2026-10-06T02-30-05Z_N90_KJFK-Depart-4L-Land-4L-R"; got != want {
		t.Errorf("SessionDirName = %q, want %q", got, want)
	}
}

// An upload session uploads the traces of aircraft that a human commanded,
// when they leave the sim or are handed off, and nothing else; an
// UploadStore saves what it uploads.
func TestUploadSession(t *testing.T) {
	var uploads [][]byte
	s := NewUploadSession("PHL", "test", "", func(trace []byte) { uploads = append(uploads, trace) })
	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	begin := func(callsign string, human bool) *Writer {
		w := s.Begin(Aircraft{Callsign: callsign, Rules: av.FlightRulesIFR, Flight: av.FlightTypeDeparture, Time: now})
		w.Start(&nav.Nav{})
		w.SetOrigin("1N", human)
		w.Command("ExpediteClimb")
		w.ClearOrigin()
		w.Update(nav.UpdateRecord{Time: nav.NewTime(now.Add(time.Second))})
		return w
	}

	virtual := begin("AAL1", false)
	if err := virtual.End("deleted at waypoint", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(uploads) != 0 {
		t.Fatalf("uploaded a trace without human commands")
	}

	handedOff := begin("AAL2", true)
	if err := handedOff.HandOff("N56", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	handedOff.Update(nav.UpdateRecord{Time: nav.NewTime(now.Add(3 * time.Second))})
	if err := handedOff.End("deleted at waypoint", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(uploads) != 1 {
		t.Fatalf("%d uploads after a handoff and the end, want 1", len(uploads))
	}

	// The store saves each trace it is given in its own file.
	root := t.TempDir()
	store := NewUploadStore(root, nil, discardLogger())
	for range 3 {
		store.Save(uploads[0])
	}
	paths, _ := filepath.Glob(filepath.Join(root, uploadDirPrefix+"*", "*"))
	if len(paths) != 3 {
		t.Fatalf("saved %v; want three files", paths)
	}
	for _, p := range paths {
		if base := filepath.Base(p); !strings.HasPrefix(base, "PHL_20") || !strings.Contains(base, "_AAL2") ||
			!strings.HasSuffix(base, HumanExt) {
			t.Errorf("uploaded trace saved as %s", p)
		}
	}
	tr, err := Load(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if end := tr.End(); end == nil || end.Reason != "handed off to N56" || len(tr.Records) != 3 {
		t.Errorf("records: %+v", tr.Records)
	}
}

func discardLogger() *log.Logger {
	return &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// A Session that writes files keeps recording after a handoff.
func TestFileSessionHandOff(t *testing.T) {
	s, err := NewSession(t.TempDir(), "PHL", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	w := s.Begin(Aircraft{Callsign: "AAL2", Rules: av.FlightRulesIFR, Flight: av.FlightTypeDeparture, Time: now})
	w.Start(&nav.Nav{})
	if err := w.HandOff("N56", now); err != nil {
		t.Fatal(err)
	}
	w.Update(nav.UpdateRecord{Time: nav.NewTime(now.Add(time.Second))})
	if err := w.End("landed", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	tr, err := Load(w.Path())
	if err != nil {
		t.Fatal(err)
	}
	if end := tr.End(); end == nil || end.Reason != "landed" || len(tr.Records) != 2 {
		t.Errorf("records: %+v", tr.Records)
	}
}

// A Session passes each trace's final path to finished, after the trace of a
// human-controlled aircraft gets its HumanExt name.
func TestSessionFinished(t *testing.T) {
	var finished []string
	s, err := NewSession(t.TempDir(), "PHL", "test", "", func(path string) { finished = append(finished, path) })
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	virtual := s.Begin(Aircraft{Callsign: "AAL1", Rules: av.FlightRulesIFR, Flight: av.FlightTypeDeparture, Time: now})
	virtual.Start(&nav.Nav{})
	human := s.Begin(Aircraft{Callsign: "AAL2", Rules: av.FlightRulesIFR, Flight: av.FlightTypeDeparture, Time: now})
	human.Start(&nav.Nav{})
	human.SetOrigin("1N", true)
	human.Command("ExpediteClimb")
	human.ClearOrigin()
	if len(finished) != 0 {
		t.Fatalf("finished %v before any trace ended", finished)
	}

	for _, w := range []*Writer{virtual, human} {
		if err := w.End("landed", now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(finished, []string{virtual.Path(), human.Path()}) || !strings.HasSuffix(human.Path(), HumanExt) {
		t.Fatalf("finished %v, want %s and %s", finished, virtual.Path(), human.Path())
	}
	for _, p := range finished {
		if _, err := Load(p); err != nil {
			t.Error(err)
		}
	}
}

// A trace that a process was still writing when it exited is uncompressed
// and can end partway through a record. CompressUnfinished makes it a trace
// that Load reads up to the cut, and leaves finished traces alone.
func TestCompressUnfinished(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "session")
	s, err := NewSession(dir, "PHL", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	begin := func(callsign string) *Writer {
		w := s.Begin(Aircraft{Callsign: callsign, Rules: av.FlightRulesIFR, Flight: av.FlightTypeArrival, Time: now})
		w.Start(&nav.Nav{})
		w.Update(nav.UpdateRecord{Time: nav.NewTime(now.Add(time.Second))})
		w.SetOrigin("1N", true)
		w.Command("ExpediteDescent")
		w.ClearOrigin()
		return w
	}

	finished := begin("AAL1")
	if err := finished.End("landed", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	begin("AAL2")

	unfinished, _ := filepath.Glob(filepath.Join(dir, "*_AAL2"+unfinishedExt))
	if len(unfinished) != 1 {
		t.Fatalf("the trace of an aircraft in flight is in %v, want one uncompressed file", unfinished)
	}
	f, err := os.OpenFile(unfinished[0], os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"tick":{"Time":"2026-10-06T02:3`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	headerless := filepath.Join(dir, "PHL_2026-10-06T02-30-00Z_AAL3"+unfinishedExt)
	if err := os.WriteFile(headerless, []byte(`{"header":{"Vers`), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CompressUnfinished(root); err != nil {
		t.Fatal(err)
	}

	paths, _ := filepath.Glob(filepath.Join(dir, "*"))
	slices.Sort(paths)
	if len(paths) != 2 || paths[0] != finished.Path() || !strings.HasSuffix(paths[1], "_AAL2"+Ext) {
		t.Fatalf("files: %v, want %s and a compressed trace of AAL2", paths, finished.Path())
	}
	tr, err := Load(paths[1])
	if err != nil {
		t.Fatal(err)
	}
	if tr.Header.Callsign != "AAL2" || len(tr.Records) != 2 || tr.Records[0].Tick == nil ||
		tr.Records[1].Command == nil || tr.End() != nil || !tr.HumanControlled() {
		t.Errorf("unfinished trace reads back as %+v", tr)
	}

	if err := CompressUnfinished(filepath.Join(root, "missing")); err != nil {
		t.Errorf("a root that doesn't exist: %v", err)
	}
}

// Every aircraft in a sim has an open Writer, so one must not hold a
// compressor, which takes about 1 MB.
func TestOpenWriterMemory(t *testing.T) {
	s, err := NewSession(t.TempDir(), "PHL", "test", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}

	now := time.Date(2026, 10, 6, 2, 30, 0, 0, time.UTC)
	writers := make([]*Writer, 64)
	before := heap()
	for i := range writers {
		writers[i] = s.Begin(Aircraft{Callsign: "AAL1", Rules: av.FlightRulesIFR, Flight: av.FlightTypeArrival, Time: now})
		writers[i].Start(&nav.Nav{})
		writers[i].Update(nav.UpdateRecord{Time: nav.NewTime(now.Add(time.Second))})
	}
	if per := (heap() - before) / int64(len(writers)); per > 64<<10 {
		t.Errorf("an open Writer holds %d KB", per>>10)
	}
	runtime.KeepAlive(writers)

	if err := s.Close(now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}
