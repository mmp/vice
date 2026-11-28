// cmd/sttreview/server.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mmp/vice/speech/stt"
	"github.com/mmp/vice/util"
)

//go:embed page.html
var page []byte

// server serves the review page and records the reviewer's answers.
type server struct {
	labelsDir     string
	flaggedDir    string
	dismissedPath string

	mu        sync.Mutex
	items     []*item // the transmissions left to review, in order
	dismissed map[string]string
	done      []review // what the reviewer did, most recent last, for undo
}

// review is a transmission that the reviewer saved as a test or dismissed.
type review struct {
	item  *item
	index int    // where the item was in the list
	path  string // the label's or flag's file, or "" if the transmission was dismissed
}

func newServer(items []*item, labelsDir, flaggedDir, dismissedPath string, dismissed map[string]string) *server {
	return &server{items: items, labelsDir: labelsDir, flaggedDir: flaggedDir, dismissedPath: dismissedPath,
		dismissed: dismissed}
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
	mux.HandleFunc("POST /api/undo", s.undo)
	return mux
}

// listedItem is a transmission as the page's list shows it.
type listedItem struct {
	ID         string `json:"id"`
	Transcript string `json:"transcript"`
	Current    string `json:"current"`
	Score      int    `json:"score"`
	Proposed   bool   `json:"proposed"`
	Sample     bool   `json:"sample"`
}

func (s *server) serveItems(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]listedItem, len(s.items))
	for i, it := range s.items {
		list[i] = listedItem{ID: it.report.ID, Transcript: it.report.Transcript, Current: it.current,
			Score: it.score, Proposed: it.proposal != nil, Sample: it.sample}
	}
	writeJSON(w, list)
}

// itemView is everything the page shows about a transmission.
type itemView struct {
	ID         string         `json:"id"`
	Time       string         `json:"time"`
	Transcript string         `json:"transcript"`
	Model      string         `json:"model"`   // the recognizer that vice used
	Vice       string         `json:"vice"`    // vice's decode at the time
	Current    string         `json:"current"` // the current decoder's
	Suggestion string         `json:"suggestion"`
	Signals    []string       `json:"signals"`
	Models     []modelDecode  `json:"models"` // the other models' transcripts and decodes
	Repeat     *repeatView    `json:"repeat,omitempty"`
	Proposal   *proposal      `json:"proposal,omitempty"`
	Sample     bool           `json:"sample"`
	Aircraft   []aircraftView `json:"aircraft"`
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
	Approaches       []spokenID `json:"approaches"`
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
	others := slices.DeleteFunc(slices.Clone(it.models), func(m modelDecode) bool {
		return m.Model == modelName(it.report.Model)
	})
	v := itemView{
		ID:         it.report.ID,
		Time:       it.report.Time,
		Transcript: it.report.Transcript,
		Model:      it.report.Model,
		Vice:       it.report.Expected(),
		Current:    it.current,
		Suggestion: it.suggestion(),
		Signals:    it.signals,
		Models:     others,
		Repeat:     it.repeatView(),
		Proposal:   it.proposal,
		Sample:     it.sample,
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
			Approaches:       spokenIDs(ac.CandidateApproaches),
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
	w.Header().Set("Content-Type", "audio/wav")
	http.ServeFile(w, r, it.report.WAVPath)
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
	Passes bool   `json:"passes"` // whether the current decoder gives it for vice's transcript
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
	l.Callsign, l.Command, _ = strings.Cut(strings.Join(strings.Fields(a.Answer), " "), " ")
	if l.Callsign != "" && !inContext(l.Callsign, it.report.STTAircraft) {
		http.Error(w, fmt.Sprintf("%s is not an aircraft in the transmission's context", l.Callsign),
			http.StatusBadRequest)
		return
	}

	result := saved{Passes: l.matches(it.current, it.report.Transcript, it.aircraft)}
	var err error
	if result.Path, err = writeReportFile(s.labelsDir, l.Report, l); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.remove(it, result.Path)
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
	path, err := writeReportFile(s.flaggedDir, it.report.ID, investigation{Report: it.report.ID, Note: strings.TrimSpace(a.Note)})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.remove(it, path)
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
	err := s.writeDismissed()
	s.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.remove(it, "")
	writeJSON(w, struct{}{})
}

// undo takes back the most recent save, flag, or dismissal: it removes the
// label, the flag, or the dismissal and puts the transmission back in the
// list.
func (s *server) undo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.done) == 0 {
		http.Error(w, "nothing to undo", http.StatusBadRequest)
		return
	}
	d := s.done[len(s.done)-1]
	var err error
	if d.path != "" {
		err = os.Remove(d.path)
	} else {
		delete(s.dismissed, d.item.report.ID)
		err = s.writeDismissed()
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	s.done = s.done[:len(s.done)-1]
	s.items = slices.Insert(s.items, min(d.index, len(s.items)), d.item)
	writeJSON(w, struct {
		ID string `json:"id"`
	}{d.item.report.ID})
}

// writeDismissed writes the dismissed transmissions to their file. The
// caller holds s.mu.
func (s *server) writeDismissed() error {
	b, err := json.MarshalIndent(s.dismissed, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.dismissedPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(s.dismissedPath, b, 0o644)
}

func (s *server) find(id string) *item {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.items, func(it *item) bool { return it.report.ID == id }); i >= 0 {
		return s.items[i]
	}
	return nil
}

// remove takes a reviewed transmission out of the list and remembers it for
// undo. path is its label's or flag's file, or "" if it was dismissed.
func (s *server) remove(it *item, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.Index(s.items, it); i >= 0 {
		s.items = slices.Delete(s.items, i, i+1)
		s.done = append(s.done, review{item: it, index: i, path: path})
	}
}

// inContext reports whether a callsign, with or without its /T suffix, is
// one of the aircraft in a transmission's context.
func inContext(callsign string, aircraft map[string]stt.Aircraft) bool {
	callsign = strings.TrimSuffix(callsign, "/T")
	for _, ac := range aircraft {
		if strings.TrimSuffix(ac.Callsign, "/T") == callsign {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
