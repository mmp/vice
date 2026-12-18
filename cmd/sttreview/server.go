// cmd/sttreview/server.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mmp/vice/math"
	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

//go:embed page.html
var page []byte

// server serves the review page and records the reviewer's answers.
type server struct {
	reportsDir    string // where the labeled and flagged transmissions go
	labelsDir     string
	flaggedDir    string
	dismissedPath string
	ignoredPath   string

	mu        sync.Mutex
	items     []*item // the transmissions left to review, in order
	dismissed map[string]string
	ignored   map[string]string // the time at which each reporter (see report.reporter) was ignored
	done      []review          // what the reviewer did, most recent last, for undo
}

// review is what the reviewer did to a transmission: saved a label, flagged
// it, dismissed it, or ignored its reporter.
type review struct {
	item     *item
	path     string // the label's or flag's file, or ""
	reporter string // the ignored reporter, or ""
	// removed holds the transmissions that left the list, in the order
	// they left it: the item alone, or all of the ignored reporter's.
	removed []removal
}

// removal is a transmission that left the list and where it was.
type removal struct {
	item  *item
	index int
}

func newServer(items []*item, reportsDir, labelsDir, flaggedDir, dismissedPath string, dismissed map[string]string,
	ignoredPath string, ignored map[string]string) *server {
	return &server{items: items, reportsDir: reportsDir, labelsDir: labelsDir, flaggedDir: flaggedDir,
		dismissedPath: dismissedPath, dismissed: dismissed, ignoredPath: ignoredPath, ignored: ignored}
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /api/items", s.serveItems)
	mux.HandleFunc("GET /api/item", s.serveItem)
	mux.HandleFunc("GET /audio", s.serveAudio)
	mux.HandleFunc("POST /api/save", s.save)
	mux.HandleFunc("POST /api/dismiss", s.dismiss)
	mux.HandleFunc("POST /api/flag", s.flag)
	mux.HandleFunc("POST /api/ignore", s.ignore)
	mux.HandleFunc("POST /api/undo", s.undo)
	return mux
}

// listedItem is a transmission as the page's list shows it.
type listedItem struct {
	ID         string `json:"id"`
	Transcript string `json:"transcript"`
	Decoded    string `json:"decoded"` // the current decoder's output for Transcript
	Score      int    `json:"score"`
	Sample     bool   `json:"sample"`
	Built      string `json:"built"` // see report.builtTime
}

func (s *server) serveItems(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]listedItem, len(s.items))
	for i, it := range s.items {
		list[i] = listedItem{ID: it.report.ID, Transcript: it.shipped.Transcript, Decoded: it.shipped.Decoded,
			Score: it.score, Sample: it.sample, Built: it.report.builtTime()}
	}
	writeJSON(w, list)
}

// itemView is everything the page shows about a transmission.
type itemView struct {
	ID             string         `json:"id"`
	Time           string         `json:"time"`
	ReporterID     string         `json:"reporterID"`
	SessionID      string         `json:"sessionID"`
	Revision       string         `json:"revision"`       // of the vice that made the report
	Built          string         `json:"built"`          // see report.builtTime
	Transcript     string         `json:"transcript"`     // the shipped model's
	ViceTranscript string         `json:"viceTranscript"` // the transcript that vice used
	Model          string         `json:"model"`          // the recognizer that vice used
	Vice           string         `json:"vice"`           // vice's decode at the time
	Current        string         `json:"current"`        // the current decoder's, for vice's transcript
	Answer         string         `json:"answer"`         // what the answer field starts with
	Signals        []string       `json:"signals"`
	Models         []modelDecode  `json:"models"` // the models' transcripts and decodes, the shipped model's first
	Repeat         *repeatView    `json:"repeat,omitempty"`
	Sample         bool           `json:"sample"`
	Aircraft       []aircraftView `json:"aircraft"`
}

// aircraftView is an aircraft in a transmission's context, with what a
// reviewer checks an answer against.
type aircraftView struct {
	Name             string     `json:"name"` // as the controller would say it
	Callsign         string     `json:"callsign"`
	Type             string     `json:"type"`
	State            string     `json:"state"`
	Altitude         int        `json:"altitude"`
	Heading          int        `json:"heading"`
	AssignedAltitude int        `json:"assignedAltitude"`
	AssignedHeading  int        `json:"assignedHeading"`
	AssignedApproach string     `json:"assignedApproach"`
	SID              string     `json:"sid"`
	STAR             string     `json:"star"`
	Addressed        bool       `json:"addressed"` // the last aircraft the controller spoke to
	Fixes            []spokenID `json:"fixes"`
	ApproachFixes    []spokenID `json:"approachFixes"` // fixes of the candidate approaches that are not in Fixes
	ReportingPoints  []spokenID `json:"reportingPoints"`
	Approaches       []spokenID `json:"approaches"`
	VisualApproaches []spokenID `json:"visualApproaches"` // plain visual approaches, as spoken name and runway
	LAHSORunways     []string   `json:"lahsoRunways"`
	DepartureAirport string     `json:"departureAirport"` // never a direct target
	// What the fix prior uses, if the context has the aircraft's position:
	// the fixes of its route and of each transition of its assigned
	// approach, in order, and whether it flies a heading leg of a
	// procedure.
	Route             []fixDistance   `json:"route"`
	ApproachWaypoints [][]fixDistance `json:"approachWaypoints"`
	HeadingLeg        bool            `json:"headingLeg"`
}

// fixDistance is a fix of an aircraft's route or approach, how far the
// aircraft is from it in nautical miles, and its role on the approach:
// IAF, IF, FAF, or none.
type fixDistance struct {
	Fix  string `json:"fix"`
	NM   int    `json:"nm"`
	Role string `json:"role"`
}

// fixDistances returns the waypoints with their distances from the
// aircraft, or none if the context does not have its position. It never
// returns nil, which JSON would give the page as null.
func fixDistances(ac stt.Aircraft, wps []stt.Waypoint) []fixDistance {
	fixes := []fixDistance{}
	if ac.Position.IsZero() {
		return fixes
	}
	for _, wp := range wps {
		f := fixDistance{Fix: wp.Fix, NM: int(math.Round(math.NMDistance2LL(ac.Position, wp.Location)))}
		switch {
		case wp.FAF:
			f.Role = "FAF"
		case wp.IAF:
			f.Role = "IAF"
		case wp.IF:
			f.Role = "IF"
		}
		fixes = append(fixes, f)
	}
	return fixes
}

// approachFixes returns the fixes of the aircraft's candidate approaches
// that are not among its other fixes, as the controller says them.
func approachFixes(ac stt.Aircraft) map[string]string {
	known := slices.Collect(maps.Values(ac.Fixes))
	m := make(map[string]string)
	for _, fixes := range ac.ApproachFixes {
		for spoken, id := range fixes {
			if !slices.Contains(known, id) {
				m[spoken] = id
			}
		}
	}
	return m
}

// spokenID is a fix or approach as the controller says it and its
// identifier.
type spokenID struct {
	Spoken string `json:"spoken"`
	ID     string `json:"id"`
}

// spokenIDs returns the entries of a map from spoken names to identifiers,
// in the order of the spoken names. It never returns nil, which JSON would
// give the page as null.
func spokenIDs(m map[string]string) []spokenID {
	ids := []spokenID{}
	for _, spoken := range util.SortedMapKeys(m) {
		ids = append(ids, spokenID{Spoken: spoken, ID: m[spoken]})
	}
	return ids
}

func (s *server) serveItem(w http.ResponseWriter, r *http.Request) {
	it := s.find(r.URL.Query().Get("id"))
	if it == nil {
		http.Error(w, "no such transmission", http.StatusNotFound)
		return
	}
	v := itemView{
		ID:             it.report.ID,
		Time:           it.report.Time,
		ReporterID:     it.report.ReporterID,
		SessionID:      it.report.SessionID,
		Revision:       it.report.Revision,
		Built:          it.report.builtTime(),
		Transcript:     it.shipped.Transcript,
		ViceTranscript: it.report.Transcript,
		Model:          it.report.Model,
		Vice:           it.report.Expected(),
		Current:        it.current,
		Answer:         it.shipped.Decoded,
		Signals:        it.signals,
		Models:         it.models,
		Repeat:         it.repeatView(),
		Sample:         it.sample,
	}
	for _, name := range util.SortedMapKeys(it.report.STTAircraft) {
		ac := it.report.STTAircraft[name]
		v.Aircraft = append(v.Aircraft, aircraftView{
			Name:             name,
			Callsign:         ac.Callsign,
			Type:             ac.AircraftType,
			State:            ac.State,
			Altitude:         ac.Altitude,
			Heading:          ac.Heading,
			AssignedAltitude: ac.AssignedAltitude,
			AssignedHeading:  ac.AssignedHeading,
			AssignedApproach: ac.AssignedApproach,
			SID:              ac.SID,
			STAR:             ac.STAR,
			Addressed:        ac.LastAddressed,
			Fixes:            spokenIDs(ac.Fixes),
			ApproachFixes:    spokenIDs(approachFixes(ac)),
			ReportingPoints:  spokenIDs(ac.ReportingPoints),
			Approaches:       spokenIDs(ac.CandidateApproaches),
			VisualApproaches: spokenIDs(ac.CandidateVisualApproaches),
			LAHSORunways:     append([]string{}, ac.LAHSORunways...),
			DepartureAirport: ac.DepartureAirport,
			Route:            fixDistances(ac, ac.RouteWaypoints),
			ApproachWaypoints: util.MapSlice(ac.ApproachWaypoints, func(wps []stt.Waypoint) []fixDistance {
				return fixDistances(ac, wps)
			}),
			HeadingLeg: ac.HeadingLeg,
		})
	}
	writeJSON(w, v)
}

func (s *server) serveAudio(w http.ResponseWriter, r *http.Request) {
	it := s.find(r.URL.Query().Get("id"))
	if it == nil {
		http.Error(w, "no such transmission", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "audio/"+strings.TrimPrefix(filepath.Ext(it.report.AudioPath), "."))
	http.ServeFile(w, r, it.report.AudioPath)
}

// answer is the reviewer's verdict on a transmission.
type answer struct {
	ID     string `json:"id"`
	Answer string `json:"answer"` // "CALLSIGN COMMANDS", or "" for silence
	Note   string `json:"note"`
}

// saved says where a label went.
type saved struct {
	Path   string `json:"path"`
	Passes bool   `json:"passes"` // whether the current decoder gives it for the shipped model's transcript
}

func (s *server) save(w http.ResponseWriter, r *http.Request) {
	var a answer
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	it := s.find(a.ID)
	if it == nil {
		http.Error(w, "no such transmission", http.StatusNotFound)
		return
	}

	l := label{Report: it.report.ID, Note: strings.TrimSpace(a.Note), Sample: it.sample}
	answer := strings.Join(strings.Fields(a.Answer), " ")
	l.Callsign, l.Command, _ = strings.Cut(answer, " ")
	for _, m := range stt.SplitMessages(answer) {
		cs, _, _ := strings.Cut(m, " ")
		if _, ok := contextAircraft(cs, it.report.STTAircraft); !ok {
			http.Error(w, fmt.Sprintf("%s is not an aircraft in the transmission's context", cs),
				http.StatusBadRequest)
			return
		}
	}

	result := saved{Passes: l.matches(it.shipped.Decoded, it.shipped.Transcript, it.aircraft)}
	err := keepReport(s.reportsDir, it.report)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if result.Path, err = writeReportFile(s.labelsDir, l.Report, l); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.remove(review{item: it, path: result.Path}, func(x *item) bool { return x == it })
	writeJSON(w, result)
}

// flag records a transmission for investigation, with the reviewer's note.
func (s *server) flag(w http.ResponseWriter, r *http.Request) {
	var a answer
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	it := s.find(a.ID)
	if it == nil {
		http.Error(w, "no such transmission", http.StatusNotFound)
		return
	}
	if strings.TrimSpace(a.Note) == "" {
		http.Error(w, "say in the note what to investigate", http.StatusBadRequest)
		return
	}
	if err := keepReport(s.reportsDir, it.report); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	path, err := writeReportFile(s.flaggedDir, it.report.ID, investigation{Report: it.report.ID, Note: strings.TrimSpace(a.Note)})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.remove(review{item: it, path: path}, func(x *item) bool { return x == it })
	writeJSON(w, saved{Path: path})
}

func (s *server) dismiss(w http.ResponseWriter, r *http.Request) {
	var a answer
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	it := s.find(a.ID)
	if it == nil {
		http.Error(w, "no such transmission", http.StatusNotFound)
		return
	}

	s.mu.Lock()
	s.dismissed[a.ID] = time.Now().UTC().Format(time.RFC3339)
	err := writeIDTimes(s.dismissedPath, s.dismissed)
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.remove(review{item: it}, func(x *item) bool { return x == it })
	writeJSON(w, struct{}{})
}

// ignore ignores the reporter of a transmission: it records the reporter
// and takes all of the reporter's transmissions out of the list.
func (s *server) ignore(w http.ResponseWriter, r *http.Request) {
	var a answer
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	it := s.find(a.ID)
	if it == nil {
		http.Error(w, "no such transmission", http.StatusNotFound)
		return
	}
	reporter := it.report.reporter()
	if reporter == "" {
		http.Error(w, "the report has neither a reporter ID nor a session ID", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.ignored[reporter] = time.Now().UTC().Format(time.RFC3339)
	err := writeIDTimes(s.ignoredPath, s.ignored)
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	n := s.remove(review{item: it, reporter: reporter}, func(x *item) bool { return x.report.reporter() == reporter })
	writeJSON(w, struct {
		Removed int `json:"removed"`
	}{n})
}

// undo takes back the most recent save, flag, dismissal, or ignore: it
// removes the label or the flag with the copy of the report, the dismissal,
// or the ignored reporter, and puts the transmissions back in the list.
func (s *server) undo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.done) == 0 {
		http.Error(w, "nothing to undo", http.StatusBadRequest)
		return
	}
	d := s.done[len(s.done)-1]
	var err error
	switch {
	case d.path != "":
		err = errors.Join(os.Remove(d.path), removeKeptReport(s.reportsDir, d.item.report.ID))
	case d.reporter != "":
		delete(s.ignored, d.reporter)
		err = writeIDTimes(s.ignoredPath, s.ignored)
	default:
		delete(s.dismissed, d.item.report.ID)
		err = writeIDTimes(s.dismissedPath, s.dismissed)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.done = s.done[:len(s.done)-1]
	for _, rm := range slices.Backward(d.removed) {
		s.items = slices.Insert(s.items, min(rm.index, len(s.items)), rm.item)
	}
	writeJSON(w, struct {
		ID string `json:"id"`
	}{d.item.report.ID})
}

// writeIDTimes writes a file of report or reporter IDs and the times at
// which the reviewer dismissed or ignored them.
func writeIDTimes(path string, ids map[string]string) error {
	b, err := json.MarshalIndent(ids, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func (s *server) find(id string) *item {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.items, func(it *item) bool { return it.report.ID == id }); i >= 0 {
		return s.items[i]
	}
	return nil
}

// remove takes the transmissions that match out of the list and records
// the review with them for undo. It returns how many it took out.
func (s *server) remove(r review, match func(*item) bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < len(s.items); {
		if match(s.items[i]) {
			r.removed = append(r.removed, removal{item: s.items[i], index: i})
			s.items = slices.Delete(s.items, i, i+1)
		} else {
			i++
		}
	}
	if len(r.removed) > 0 {
		s.done = append(s.done, r)
	}
	return len(r.removed)
}

// contextAircraft returns the aircraft in a transmission's context that has
// the callsign, with or without its /T suffix.
func contextAircraft(callsign string, aircraft map[string]stt.Aircraft) (stt.Aircraft, bool) {
	callsign = strings.TrimSuffix(callsign, "/T")
	for _, ac := range aircraft {
		if strings.TrimSuffix(ac.Callsign, "/T") == callsign {
			return ac, true
		}
	}
	return stt.Aircraft{}, false
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
