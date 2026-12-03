// cmd/sttreview/decoder.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mmp/vice/speech/stt"
)

// decoder decodes the transcripts of transmissions with the current
// decoder, reusing the outputs that its cache holds from earlier runs. A
// nil cache holds nothing.
type decoder struct {
	transcriber *stt.Transcriber
	cache       *decodeCache
}

func newDecoder(cache *decodeCache) decoder {
	return decoder{transcriber: stt.NewTranscriber(nil), cache: cache}
}

// decode returns the decoder's output for a transcript of a transmission,
// which source made: vice or a model. retry is the second transcript of the
// transmission, which stands, as vice would use it, if the first one is
// inconclusive; it is nil if there is none. With no second transcript, vice
// does not decode a transcript in which the recognizer heard nothing, which
// whisper wrote as [BLANK_AUDIO].
func (d decoder) decode(r *report, aircraft map[string]stt.Aircraft, source, text string, retry *string) stt.Attempt {
	key, input := r.ID+"\x00"+source, text
	if retry != nil {
		input += "\x00" + *retry
	}
	// The output also depends on what the nav traces added to the context.
	if r.traceContext != "" {
		input += "\x00" + r.traceContext
	}
	if a, ok := d.cache.lookup(key, input); ok {
		return a
	}

	a := stt.Attempt{Transcript: text}
	switch {
	case retry != nil:
		rd, err := d.transcriber.DecodeWithRetry(aircraft, text, "", func() (string, error) { return *retry, nil })
		if err == nil {
			a = rd.Attempt
		}
	case text != "" && text != "[BLANK_AUDIO]":
		a = d.transcriber.Decode(aircraft, text)
	}
	d.cache.store(key, input, a)
	return a
}

// decodeCache holds the decoder's outputs from earlier runs, by
// transmission and the source of the transcript. They hold as long as the
// decoder's source is the same, which the fingerprint identifies.
type decodeCache struct {
	path        string
	fingerprint string

	mu      sync.Mutex
	decodes map[string]cachedDecode
	used    map[string]bool // the keys looked up or stored in this run
}

// cachedDecode is a decoder output and the transcript, or transcripts, that
// it came from.
type cachedDecode struct {
	Input      string   `json:"input"`
	Transcript string   `json:"transcript"` // the transcript that stands
	Decoded    string   `json:"decoded"`
	Rules      []string `json:"rules,omitempty"`
}

// decodeCacheFile is the form of the cache's file.
type decodeCacheFile struct {
	Fingerprint string                  `json:"fingerprint"`
	Decodes     map[string]cachedDecode `json:"decodes"`
}

// loadDecodeCache returns the cache in the file at path, or an empty one if
// the file is missing or was written for another fingerprint.
func loadDecodeCache(path, fingerprint string) (*decodeCache, error) {
	c := &decodeCache{path: path, fingerprint: fingerprint, decodes: make(map[string]cachedDecode),
		used: make(map[string]bool)}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	} else if err != nil {
		return nil, err
	}
	var f decodeCacheFile
	if err := json.Unmarshal(b, &f); err != nil || f.Fingerprint != fingerprint {
		return c, nil
	}
	c.decodes = f.Decodes
	return c, nil
}

func (c *decodeCache) lookup(key, input string) (stt.Attempt, bool) {
	if c == nil {
		return stt.Attempt{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.decodes[key]
	if !ok || d.Input != input {
		return stt.Attempt{}, false
	}
	c.used[key] = true
	return stt.Attempt{Transcript: d.Transcript, Decoded: d.Decoded, Rules: d.Rules}, true
}

func (c *decodeCache) store(key, input string, a stt.Attempt) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.decodes[key] = cachedDecode{Input: input, Transcript: a.Transcript, Decoded: a.Decoded, Rules: a.Rules}
	c.used[key] = true
}

// save writes the outputs that this run used to the cache's file.
func (c *decodeCache) save() error {
	c.mu.Lock()
	f := decodeCacheFile{Fingerprint: c.fingerprint, Decodes: make(map[string]cachedDecode)}
	for key := range c.used {
		f.Decodes[key] = c.decodes[key]
	}
	c.mu.Unlock()

	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

// decoderSources are the files, relative to the root of the repository,
// that the decoder's outputs depend on: its package, the speech package
// that gives the spoken names of fixes, procedures and aircraft types, and
// the pronunciation files that hold those names. Other code and data can
// change an output too, such as the aircraft performance database for
// speed limits, but they rarely do.
var decoderSources = []string{"speech/stt/*.go", "speech/*.go", "resources/say*.json"}

// decoderFingerprint returns a hash of the decoder's sources, other than
// tests.
func decoderFingerprint() (string, error) {
	h := sha256.New()
	for _, pattern := range decoderSources {
		paths, err := filepath.Glob(pattern)
		if err != nil {
			return "", err
		}
		if len(paths) == 0 {
			return "", errors.New(pattern + ": no files")
		}
		for _, p := range paths {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return "", err
			}
			h.Write([]byte(p + "\x00"))
			h.Write(b)
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
