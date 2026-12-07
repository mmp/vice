// cmd/sttreview/decoder_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"path/filepath"
	"testing"

	"github.com/mmp/vice/speech/stt"
)

// The decode cache gives the same outputs on a second run without decoding,
// and a different fingerprint, from a change to the decoder, empties it.
func TestDecodeCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "decodes.json")
	r := decodedReport(t, "d/1", 0, "american one twenty three descend and maintain five thousand")

	cache, err := loadDecodeCache(path, "one")
	if err != nil {
		t.Fatal(err)
	}
	first := decodeItem(newDecoder(cache), r, false, nil, nil)
	if err := cache.save(); err != nil {
		t.Fatal(err)
	}

	cache, err = loadDecodeCache(path, "one")
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := cache.lookup("d/1\x00"+viceModel, r.Transcript); !ok || a.Decoded != first.current {
		t.Errorf("cached %+v, %v; decoded %q", a, ok, first.current)
	}
	// A cached output stands in for the decoder's.
	cache.store("d/1\x00"+viceModel, r.Transcript, stt.Attempt{Transcript: r.Transcript, Decoded: "AAL123 H090"})
	if it := decodeItem(newDecoder(cache), r, false, nil, nil); it.current != "AAL123 H090" {
		t.Errorf("decoded %q, not the cached output", it.current)
	}

	// What the nav traces add to the context changes the decoder's input,
	// so an output from before does not stand in.
	traced := *r
	traced.traceContext = "0123456789abcdef"
	if it := decodeItem(newDecoder(cache), &traced, false, nil, nil); it.current != first.current {
		t.Errorf("decoded %q with a trace context, want %q", it.current, first.current)
	}

	if cache, err = loadDecodeCache(path, "two"); err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.lookup("d/1\x00"+viceModel, r.Transcript); ok {
		t.Error("a cache for another fingerprint was used")
	}
}
