// navtrace/navtrace.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// Package navtrace records and reads traces of individual aircraft's
// flights: everything the aircraft's nav was told and everything it did,
// tick by tick, so that a flight from a real session can be flown again by
// later code and compared with how it went. A trace is a gzipped file of JSON
// records, one per line: the header, then the commands, lookups, and ticks in
// the order they happened, and the end. The sim writes one trace per aircraft
// through a Session; nav's tests read them with Load. A Session either writes
// each trace to a file or, in a local sim, hands each trace of an aircraft
// that a human controller commanded to a function that uploads it; the server
// saves uploaded traces in an UploadStore. A trace's file is named by facility,
// the UTC time its recording began, and callsign, so that traces from any
// number of sessions can be kept together. A trace is not compressed until it
// ends: see compressor.
package navtrace

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/util"
)

// FormatVersion is written in each trace's header; Load refuses others.
const FormatVersion = 1

// Ext is the extension of a trace file, and HumanExt that of one of an
// aircraft a human controller gave at least one command. unfinishedExt is
// that of the uncompressed file that holds a trace until it ends.
const (
	Ext           = ".jsonl.gz"
	HumanExt      = ".human" + Ext
	unfinishedExt = ".jsonl"
)

// Record is one line of a trace; exactly one of its fields is set.
type Record struct {
	Header  *Header  `json:"header,omitempty"`
	Command *Command `json:"cmd,omitempty"`
	Lookup  *Lookup  `json:"lookup,omitempty"`
	Tick    *Tick    `json:"tick,omitempty"`
	End     *End     `json:"end,omitempty"`
}

// Header describes the flight and holds its Nav, encoded as JSON, as it was
// before the first thing the trace records.
type Header struct {
	Version      int
	Callsign     string
	AircraftType string
	Rules        string // IFR or VFR
	Flight       string // departure, arrival, or overflight
	Departure    string
	Arrival      string
	Facility     string
	Scenario     string
	Recorded     time.Time // wall clock, when recording began
	Revision     string    // of the code that recorded the trace, if known
	Nav          json.RawMessage
}

// Command is a command the aircraft was given: a method of nav.Nav and its
// arguments as JSON, in the order the method declares them. Controller is
// who gave it, a human's TCW or a virtual controller's position, or "" when
// the sim gave it on its own, as it does a waypoint's actions.
type Command struct {
	Time       time.Time
	Name       string
	Args       []json.RawMessage
	Controller string `json:",omitempty"`
	Human      bool   `json:",omitempty"`
}

// Lookup is an answer the nav got about the world, like where a fix is; see
// nav.Lookups. Result is a nav.LookupResult encoded as JSON.
type Lookup struct {
	Time   time.Time
	Kind   string
	Key    string
	Result json.RawMessage
}

// Tick is one update of the aircraft: what the nav was given, and where the
// aircraft was once it had moved.
type Tick struct {
	Time        time.Time
	Wind        [2]float32 // nm/s, east and north
	Temperature float32    // Celsius
	Dewpoint    float32    // Celsius
	Pressure    float32    // millibars
	// METAR is the arrival airport's wind, recorded on the first tick and
	// whenever it changes.
	METAR      *METARWind `json:",omitempty"`
	VFR        bool       `json:",omitempty"`
	UnderBravo bool       `json:",omitempty"`
	Prespawn   bool       `json:",omitempty"`

	Position math.Point2LL
	Altitude float32
	IAS      float32
	GS       float32
	Heading  float32
	Passed   string        `json:",omitempty"` // the fix passed this tick
	Actions  []ActionEvent `json:",omitempty"`
}

// METARWind is the wind an airport's METAR reports; Direction is nil when
// it is variable.
type METARWind struct {
	Direction *int
	Speed     int
	Gust      *int
}

// ActionEvent is a waypoint's actions taking effect, encoded as JSON.
type ActionEvent struct {
	Fix     string
	Actions json.RawMessage
}

// End records the aircraft leaving the sim, or the session ending while it
// was still in it, and who had commanded it.
type End struct {
	Time        time.Time
	Reason      string
	Controllers []Controller
}

// Controller counts the commands one controller gave the aircraft.
type Controller struct {
	Name     string
	Human    bool
	Commands int
}

///////////////////////////////////////////////////////////////////////////
// Writing

// SessionDirName names the directory for the traces of a session that
// started at the given time: the UTC time, facility, and scenario, with
// characters unsafe in file names replaced.
func SessionDirName(start time.Time, facility, scenario string) string {
	return start.UTC().Format("2006-01-02T15-04-05Z") + "_" + fileNameComponent(facility) + "_" +
		fileNameComponent(scenario)
}

var reFileNameUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func fileNameComponent(s string) string {
	return strings.Trim(reFileNameUnsafe.ReplaceAllString(s, "-"), "-")
}

// Session records the traces of one sim's aircraft: either into a
// directory, one file per aircraft, or in memory for upload. Its methods may
// be called concurrently, though the Writers it returns may not.
type Session struct {
	dir                          string
	finished                     func(path string)  // may be nil
	upload                       func(trace []byte) // set instead of dir
	facility, scenario, revision string
	gz                           compressor

	mu   sync.Mutex
	open map[*Writer]struct{}
}

// NewSession creates dir and returns a Session that writes traces into it,
// recording the facility and scenario the sim runs and the code revision in
// each trace's header. If finished is not nil, the Session passes it the path
// of each trace that it finishes writing.
func NewSession(dir, facility, scenario, revision string, finished func(path string)) (*Session, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Session{
		dir:      dir,
		finished: finished,
		facility: facility,
		scenario: scenario,
		revision: revision,
		open:     make(map[*Writer]struct{}),
	}, nil
}

// NewUploadSession returns a Session that keeps each trace in memory and,
// when it ends, passes the gzipped trace to upload if a human controller
// commanded the aircraft. The function is called from the goroutine that
// ends the trace and may keep the slice.
func NewUploadSession(facility, scenario, revision string, upload func(trace []byte)) *Session {
	return &Session{
		upload:   upload,
		facility: facility,
		scenario: scenario,
		revision: revision,
		open:     make(map[*Writer]struct{}),
	}
}

// Dir returns the directory the session writes traces into, or "" if it
// uploads them.
func (s *Session) Dir() string { return s.dir }

// Aircraft describes a flight for its trace's header; Time is the sim time
// the aircraft entered the sim.
type Aircraft struct {
	Callsign     string
	AircraftType string
	Rules        av.FlightRules
	Flight       av.TypeOfFlight
	Departure    av.ICAOAirportCode
	Arrival      av.ICAOAirportCode
	Time         time.Time
}

// Begin returns the Writer that records an aircraft's flight, for its Nav
// to report to. Nothing is written until the Nav first reports.
func (s *Session) Begin(ac Aircraft) *Writer {
	w := &Writer{
		s: s,
		header: Header{
			Version:      FormatVersion,
			Callsign:     ac.Callsign,
			AircraftType: ac.AircraftType,
			Rules:        ac.Rules.String(),
			Flight:       ac.Flight.String(),
			Departure:    string(ac.Departure),
			Arrival:      string(ac.Arrival),
			Facility:     s.facility,
			Scenario:     s.scenario,
			Revision:     s.revision,
		},
		now:         ac.Time,
		controllers: make(map[string]*Controller),
	}
	s.mu.Lock()
	s.open[w] = struct{}{}
	s.mu.Unlock()
	return w
}

// Close ends every trace still being written, as when the session ends with
// aircraft still in the sim, and returns the first error ending them gave.
func (s *Session) Close(t time.Time) error {
	s.mu.Lock()
	open := slices.Collect(maps.Keys(s.open))
	s.mu.Unlock()

	var err error
	for _, w := range open {
		if e := w.End("session ended", t); err == nil {
			err = e
		}
	}
	return err
}

// createTraceFile creates the file in dir for a trace of the callsign at
// the facility whose recording began at the given time, and returns it with
// its path. Two traces of one callsign can't begin in the same second in one
// sim, but a numbered name keeps a recycled callsign's, or another sim's,
// from colliding if they do.
func createTraceFile(dir, facility, callsign string, begun time.Time, ext string) (*os.File, string, error) {
	base := fileNameComponent(facility) + "_" + begun.UTC().Format("2006-01-02T15-04-05Z") + "_" +
		fileNameComponent(callsign)
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		path := filepath.Join(dir, name+ext)
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return f, path, err
	}
}

func (s *Session) forget(w *Writer) {
	s.mu.Lock()
	delete(s.open, w)
	s.mu.Unlock()
}

// ticksPerFlush is how many ticks a Writer buffers before flushing, so that
// a trace whose process exits loses at most that many seconds.
const ticksPerFlush = 30

// Writer records one aircraft's flight; it is the nav.Recorder its Nav
// reports to. Its file or buffer is created when the Nav first reports. It
// holds the trace's uncompressed lines until End compresses them. Write
// errors don't disturb the sim: the first one stops the Writer writing
// anything more and is returned by End.
type Writer struct {
	s      *Session
	header Header
	path   string        // of the finished trace
	f      *os.File      // the uncompressed lines, when the session writes files
	buf    *bytes.Buffer // the uncompressed lines, when the session uploads
	enc    *encoder      // nil before Start and after End
	ended  bool
	err    error

	now         time.Time // the sim time of the latest tick, or when the aircraft entered the sim
	controller  string    // who is giving the commands being recorded
	human       bool
	controllers map[string]*Controller
	metar       *METARWind
	ticks       int // since the last flush
}

// Start begins the trace with the Nav as it is now. The Nav calls it before
// the first command, lookup, or update it reports.
func (w *Writer) Start(n *nav.Nav) {
	if w.ended {
		return
	}
	var err error
	if w.header.Nav, err = json.Marshal(n); err != nil {
		w.err = fmt.Errorf("encoding nav: %w", err)
		return
	}
	w.header.Recorded = time.Now().UTC()
	if w.s.upload != nil {
		w.buf = &bytes.Buffer{}
		w.enc = newEncoder(w.buf)
	} else {
		if w.f, _, err = createTraceFile(w.s.dir, w.s.facility, w.header.Callsign, w.header.Recorded, unfinishedExt); err != nil {
			w.err = err
			return
		}
		w.enc = newEncoder(w.f)
	}
	w.write(Record{Header: &w.header})
	w.flush()
	// The header is written; only its other fields are read again, to name
	// the finished trace.
	w.header.Nav = nil
}

// SetOrigin names who is giving the commands recorded from now until
// ClearOrigin: a human controller's TCW, or a virtual controller's position.
func (w *Writer) SetOrigin(controller string, human bool) {
	w.controller, w.human = controller, human
}

// ClearOrigin marks the commands that follow as the sim's own.
func (w *Writer) ClearOrigin() {
	w.controller, w.human = "", false
}

// Command records a command the Nav was given; see nav.Recorder.
func (w *Writer) Command(name string, args ...any) {
	c := &Command{Time: w.now, Name: name, Controller: w.controller, Human: w.human}
	for _, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			w.fail(fmt.Errorf("%s: encoding argument: %w", name, err))
			return
		}
		c.Args = append(c.Args, b)
	}
	if w.controller != "" {
		ctrl, ok := w.controllers[w.controller]
		if !ok {
			ctrl = &Controller{Name: w.controller, Human: w.human}
			w.controllers[w.controller] = ctrl
		}
		ctrl.Commands++
	}
	w.write(Record{Command: c})
	w.flush()
}

// Lookup records an answer the Nav got from its Lookups; see nav.Recorder.
func (w *Writer) Lookup(kind, key string, result any) {
	b, err := json.Marshal(result)
	if err != nil {
		w.fail(fmt.Errorf("%s %s: encoding result: %w", kind, key, err))
		return
	}
	w.write(Record{Lookup: &Lookup{Time: w.now, Kind: kind, Key: key, Result: b}})
}

// Update records one update of the Nav; see nav.Recorder.
func (w *Writer) Update(u nav.UpdateRecord) {
	w.now = u.Time.Time()
	fs := &u.State
	t := &Tick{
		Time:        w.now,
		Wind:        u.Weather.WindVec(),
		Temperature: u.Weather.Temperature().Celsius(),
		Dewpoint:    u.Weather.Dewpoint().Celsius(),
		Pressure:    u.Weather.Pressure(),
		VFR:         u.Rules == av.FlightRulesVFR,
		UnderBravo:  u.UnderBravo,
		Prespawn:    u.Prespawn,
		Position:    fs.Position,
		Altitude:    fs.Altitude,
		IAS:         fs.IAS,
		GS:          fs.GS,
		Heading:     float32(fs.Heading),
	}
	if m := u.METAR; m != nil {
		wind := METARWind{Direction: m.WindDir, Speed: m.WindSpeed, Gust: m.WindGust}
		if w.metar == nil || !w.metar.equals(wind) {
			t.METAR = &wind
			w.metar = &wind
		}
	}
	if wp := u.Result.PassedWaypoint; wp != nil {
		t.Passed = wp.Fix
	}
	for _, ev := range u.Result.ActionEvents {
		b, err := json.Marshal(ev.Actions)
		if err != nil {
			w.fail(fmt.Errorf("encoding waypoint actions: %w", err))
			return
		}
		t.Actions = append(t.Actions, ActionEvent{Fix: ev.Waypoint.Fix, Actions: b})
	}
	w.write(Record{Tick: t})
	if w.ticks++; w.ticks >= ticksPerFlush {
		w.flush()
	}
}

func (m METARWind) equals(o METARWind) bool {
	return equalInts(m.Direction, o.Direction) && m.Speed == o.Speed && equalInts(m.Gust, o.Gust)
}

func equalInts(a, b *int) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// HandOff records that a human controller handed the aircraft to a virtual
// one at time t. A Session that uploads traces ends the trace there, since
// the part of the flight that a human controlled is over; one that writes
// files keeps recording until the aircraft leaves the sim.
func (w *Writer) HandOff(to string, t time.Time) error {
	if w.s.upload == nil {
		return nil
	}
	return w.End("handed off to "+to, t)
}

// End finishes the trace, recording why the aircraft left the sim at time
// t, compresses it, and returns the first error the Writer met. A Writer
// whose Nav never reported writes nothing, and nothing is recorded after End.
func (w *Writer) End(reason string, t time.Time) error {
	w.s.forget(w)
	w.ended = true
	if w.enc == nil {
		return w.err
	}

	end := &End{Time: t, Reason: reason}
	for c := range util.SortedMapValues(w.controllers) {
		end.Controllers = append(end.Controllers, *c)
	}
	w.write(Record{End: end})
	w.flush()
	w.enc = nil

	if w.buf != nil {
		lines := w.buf
		w.buf = nil
		if w.err != nil || !end.human() {
			return w.err
		}
		var trace bytes.Buffer
		if w.err = w.s.gz.compress(&trace, lines); w.err == nil {
			w.s.upload(trace.Bytes())
		}
		return w.err
	}

	unfinished := w.f.Name()
	if w.err == nil {
		ext := util.Select(end.human(), HumanExt, Ext)
		w.path, w.err = w.s.gz.compressFile(w.f, w.s.dir, &w.header, ext)
	}
	w.f.Close()
	w.f = nil
	os.Remove(unfinished)
	if w.err != nil {
		return w.err
	}
	if w.s.finished != nil {
		w.s.finished(w.path)
	}
	return nil
}

// Path returns where the finished trace is, once End has returned without
// an error, or "" if the session uploads traces.
func (w *Writer) Path() string { return w.path }

func (e *End) human() bool {
	for _, c := range e.Controllers {
		if c.Human {
			return true
		}
	}
	return false
}

func (w *Writer) write(r Record) {
	if w.err != nil || w.enc == nil {
		return
	}
	if err := w.enc.encode(r); err != nil {
		w.fail(err)
	}
}

func (w *Writer) flush() {
	if w.err != nil || w.enc == nil {
		return
	}
	w.ticks = 0
	if err := w.enc.flush(); err != nil {
		w.fail(err)
	}
}

// encoder writes records as JSON lines.
type encoder struct {
	bw  *bufio.Writer
	enc *json.Encoder
}

func newEncoder(w io.Writer) *encoder {
	bw := bufio.NewWriter(w)
	return &encoder{bw: bw, enc: json.NewEncoder(bw)}
}

func (e *encoder) encode(r Record) error { return e.enc.Encode(r) }

// flush writes everything encoded so far through to the underlying writer.
func (e *encoder) flush() error { return e.bw.Flush() }

// compressor gzips whole traces, one at a time. A gzip.Writer holds about
// 1 MB once it is used. That is too much to hold for each aircraft in
// flight, so a trace is compressed when it ends, and one compressor serves
// every trace of a Session.
type compressor struct {
	mu sync.Mutex
	gz *gzip.Writer
}

// compress writes the gzipped form of src to dst.
func (c *compressor) compress(dst io.Writer, src io.Reader) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.gz == nil {
		c.gz = gzip.NewWriter(dst)
	} else {
		c.gz.Reset(dst)
	}
	if _, err := io.Copy(c.gz, src); err != nil {
		return err
	}
	return c.gz.Close()
}

// compressFile writes the gzipped form of f, which holds an uncompressed
// trace with the header h, to a new file in dir with the extension ext. It
// returns the new file's path.
func (c *compressor) compressFile(f *os.File, dir string, h *Header, ext string) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	out, path, err := createTraceFile(dir, h.Facility, h.Callsign, h.Recorded, ext)
	if err != nil {
		return "", err
	}
	err = c.compress(out, f)
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

func (w *Writer) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}
