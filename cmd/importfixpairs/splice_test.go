// cmd/importfixpairs/splice_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"encoding/json"
	"testing"
)

func TestInsertIntoAdaptationMember(t *testing.T) {
	// Merging into an existing member keeps its entries; a missing member is
	// created; repeating the merge with no new entries never happens (the
	// caller skips), so idempotency here is about validity.
	updated, err := insertIntoAdaptationMember([]byte(testConfig), "significant_points",
		[]string{`"ARONE": {"short_name": "AR1", "location": "N040.00.00.000,W074.00.00.000"}`})
	if err != nil {
		t.Fatal(err)
	}
	updated, err = insertIntoAdaptationMember(updated, "airports",
		[]string{`"EWR": {"location": "N040.41.33.000,W074.10.07.000"}`})
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(updated) {
		t.Fatalf("result is not valid JSON:\n%s", updated)
	}
	var cfg struct {
		FA struct {
			SignificantPoints map[string]json.RawMessage `json:"significant_points"`
			Airports          map[string]json.RawMessage `json:"airports"`
		} `json:"facility_adaptations"`
	}
	if err := json.Unmarshal(updated, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.FA.SignificantPoints) != 2 {
		t.Errorf("significant points = %v, want ARD + ARONE", cfg.FA.SignificantPoints)
	}
	if len(cfg.FA.Airports) != 1 {
		t.Errorf("airports = %v, want EWR", cfg.FA.Airports)
	}
}

func TestSpliceConfig(t *testing.T) {
	a, _ := testAdaptation(t)

	updated, _, err := spliceConfig([]byte(testConfig), a)
	if err != nil {
		t.Fatalf("spliceConfig: %v", err)
	}
	if !json.Valid(updated) {
		t.Fatalf("spliced config is not valid JSON:\n%s", updated)
	}
	var cfg struct {
		Name string `json:"name"`
		FA   struct {
			VideoMapFile string          `json:"video_map_file"`
			FixPairs     json.RawMessage `json:"fix_pair_configuration"`
		} `json:"facility_adaptations"`
	}
	if err := json.Unmarshal(updated, &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cfg.Name != "Test" || cfg.FA.VideoMapFile != "foo.zst" {
		t.Errorf("existing config members were disturbed: %+v", cfg)
	}
	var fpc struct {
		Assignments map[string]json.RawMessage `json:"fix_pair_assignments"`
	}
	if err := json.Unmarshal(cfg.FA.FixPairs, &fpc); err != nil {
		t.Fatalf("fix_pair_configuration: %v", err)
	}
	if len(fpc.Assignments) != 3 {
		t.Errorf("expected 3 assignment buckets, got %v", fpc.Assignments)
	}

	// Re-splicing replaces the existing block and is idempotent.
	updated2, _, err := spliceConfig(updated, a)
	if err != nil {
		t.Fatalf("re-splice: %v", err)
	}
	if string(updated) != string(updated2) {
		t.Errorf("re-splicing is not idempotent:\n%s\nvs\n%s", updated, updated2)
	}
}
