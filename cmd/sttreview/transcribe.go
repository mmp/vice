// cmd/sttreview/transcribe.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mmp/vice/parakeet"
	"github.com/mmp/vice/util"
)

// transcript is one model's transcript of a transmission. The cache file
// holds one per line.
type transcript struct {
	Report string `json:"report"`
	Model  string `json:"model"`
	Text   string `json:"text"`
	Ms     int64  `json:"ms"` // How long the model took on this computer
	// Retry is the text from the model's second way to transcribe, or nil
	// if it has none. vice would make it only for an inconclusive first
	// transcript. The cache holds it for every transmission, so that a
	// change to the decoder needs no new transcripts.
	Retry   *string `json:"retry,omitempty"`
	RetryMs int64   `json:"retry_ms,omitempty"`
}

type transcriptKey struct {
	report, model string
}

// transcriptCache holds the models' transcripts of the transmissions, by
// report ID and model name.
type transcriptCache struct {
	path        string
	transcripts map[transcriptKey]transcript
}

// loadTranscriptCache reads the cache in the file at path. A missing file
// is an empty cache.
func loadTranscriptCache(path string) (*transcriptCache, error) {
	c := &transcriptCache{path: path, transcripts: make(map[transcriptKey]transcript)}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var t transcript
		if err := json.Unmarshal(sc.Bytes(), &t); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		c.transcripts[transcriptKey{t.Report, t.Model}] = t
	}
	return c, sc.Err()
}

// lookup returns the model's transcript of the report, if the cache has it.
// A nil cache has none.
func (c *transcriptCache) lookup(report, model string) (transcript, bool) {
	if c == nil {
		return transcript{}, false
	}
	t, ok := c.transcripts[transcriptKey{report, model}]
	return t, ok
}

// add adds a transcript to the cache and its file.
func (c *transcriptCache) add(t transcript) error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(c.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(t); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	c.transcripts[transcriptKey{t.Report, t.Model}] = t
	return nil
}

// transcribeMissing runs each model, in the order given, on the decoded
// transmissions that need its transcript, adds the transcripts to the
// cache, and decodes them. A transmission needs one unless the cache has
// it, or vice made the transmission's own transcript with the model, which
// gives the same words nearly every time. If skipSettled, it also skips a
// transmission once the models before it in the order have settled it:
// more than half of all the models decode it as the current decoder decodes
// vice's transcript, so that the rest cannot change how the triage ranks
// it. Only the earlier models count, so that a cached transcript from a
// later model never skips an earlier one. Cheap models first then save
// running the costly ones. It loads one model at a time.
func transcribeMissing(cache *transcriptCache, items []*item, modelPaths []string, skipSettled bool,
	decodes *decodeCache) error {
	models := util.MapSlice(modelPaths, modelName)
	for i, path := range modelPaths {
		name := modelName(path)
		short := strings.TrimPrefix(name, "ggml-")
		var own, cached, settled int
		var missing []*item
		for _, it := range items {
			switch {
			case modelName(it.report.Model) == name:
				own++
			case !needsTranscript(cache, it.report, path):
				cached++
			case skipSettled && it.settled(models[:i], len(models)):
				settled++
			default:
				missing = append(missing, it)
			}
		}

		fmt.Printf("%s: %d cached, %d by vice, %d settled, %d to transcribe\n",
			short, cached, own, settled, len(missing))
		if len(missing) == 0 {
			continue
		}
		start := time.Now()
		if err := transcribeAll(cache, util.MapSlice(missing, func(it *item) *report { return it.report }), path); err != nil {
			return err
		}
		fmt.Printf("%s: %d transcribed in %s\n", short, len(missing), time.Since(start).Round(time.Second))
		inParallel(len(missing), decodes, func(d decoder, i int) {
			missing[i].decodeModels(d, cache, models)
		})
	}
	return nil
}

// modelCopies is how many copies of a model transcribe at once. On an M4
// Pro, four copies transcribed 300 transmissions in 9.1 s against 15.4 s for
// one.
const modelCopies = 4

// transcribeAll runs the model in the file at path on the transmissions and
// adds the transcripts to the cache. A transmission that the model fails on
// is not cached, so that the next run tries it again.
func transcribeAll(cache *transcriptCache, reports []*report, path string) error {
	var recs []recognizer
	defer func() {
		for _, rec := range recs {
			rec.close()
		}
	}()
	for range modelCopies {
		rec, err := loadRecognizer(path)
		if err != nil {
			return err
		}
		recs = append(recs, rec)
	}

	name := modelName(path)
	short := strings.TrimPrefix(name, "ggml-")
	start := time.Now()
	var mu sync.Mutex // guards cache, done, and firstErr
	done := 0
	var firstErr error
	fail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if firstErr == nil {
			firstErr = err
		}
	}

	work := make(chan *report)
	var wg sync.WaitGroup
	for _, rec := range recs {
		wg.Go(func() {
			for r := range work {
				samples, err := readSamples(r.WAVPath)
				if err != nil {
					fail(err)
					continue
				}
				mu.Lock()
				t, ok := cache.lookup(r.ID, name)
				mu.Unlock()
				if !ok {
					tStart := time.Now()
					text, err := rec.transcribe(samples)
					if err != nil {
						fmt.Fprintf(os.Stderr, "%s: %s: %v\n", r.ID, name, err)
						continue
					}
					t = transcript{Report: r.ID, Model: name, Text: text, Ms: time.Since(tStart).Milliseconds()}
				}
				tStart := time.Now()
				text, err := rec.retranscribe(samples)
				if err != nil {
					fmt.Fprintf(os.Stderr, "%s: %s: %v\n", r.ID, name, err)
					continue
				}
				t.Retry, t.RetryMs = &text, time.Since(tStart).Milliseconds()

				mu.Lock()
				if err := cache.add(t); err != nil && firstErr == nil {
					firstErr = err
				}
				if done++; done%100 == 0 {
					elapsed := time.Since(start)
					left := elapsed / time.Duration(done) * time.Duration(len(reports)-done)
					fmt.Printf("%s: %d of %d transcribed, %s, about %s left\n",
						short, done, len(reports), elapsed.Round(time.Second), left.Round(time.Second))
				}
				mu.Unlock()
			}
		})
	}
	for _, r := range reports {
		work <- r
	}
	close(work)
	wg.Wait()
	return firstErr
}

// needsTranscript reports whether the model in the file at path has yet to
// transcribe the transmission. A transcript that was cached without its
// second text lacks only that.
func needsTranscript(cache *transcriptCache, r *report, path string) bool {
	name := modelName(path)
	if modelName(r.Model) == name {
		return false
	}
	t, ok := cache.lookup(r.ID, name)
	return !ok || t.Retry == nil
}

// recognizer is a loaded Parakeet model.
type recognizer struct {
	model *parakeet.Model
}

func loadRecognizer(path string) (recognizer, error) {
	m, err := parakeet.LoadModel(path)
	return recognizer{model: m}, err
}

func (r recognizer) transcribe(samples []int16) (string, error) {
	return r.model.Transcribe(toFloat(samples))
}

// retranscribe makes the second transcript that vice makes of a
// transmission whose first one was inconclusive.
func (r recognizer) retranscribe(samples []int16) (string, error) {
	return r.model.TranscribePadded(toFloat(samples))
}

func toFloat(samples []int16) []float32 {
	audio := make([]float32, len(samples))
	for i, s := range samples {
		audio[i] = float32(s) / 32768
	}
	return audio
}

func (r recognizer) close() {
	r.model.Close()
}
