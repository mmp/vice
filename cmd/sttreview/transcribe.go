// cmd/sttreview/transcribe.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	whisper "github.com/mmp/vice/autowhisper"
	"github.com/mmp/vice/util"
)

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
			case modelName(it.report.WhisperModel) == name:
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

// parakeetCopies is how many copies of a Parakeet model transcribe at once.
// On an M4 Pro, four copies transcribed 300 transmissions in 9.1 s against
// 15.4 s for one. A second copy of a whisper model gained less than 10%,
// since one copy already keeps the GPU busy.
const parakeetCopies = 4

// transcribeAll runs the model in the file at path on the transmissions and
// adds the transcripts to the cache. A transmission that the model fails on
// is not cached, so that the next run tries it again.
func transcribeAll(cache *transcriptCache, reports []*report, path string) error {
	copies := 1
	if isParakeet(path) {
		copies = parakeetCopies
	}
	var recs []recognizer
	defer func() {
		for _, rec := range recs {
			rec.close()
		}
	}()
	for range copies {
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
					text, err := rec.transcribe(r, samples)
					if err != nil {
						fmt.Fprintf(os.Stderr, "%s: %s: %v\n", r.ID, name, err)
						continue
					}
					t = transcript{Report: r.ID, Model: name, Text: text, Ms: time.Since(tStart).Milliseconds()}
				}
				tStart := time.Now()
				if text, ok, err := rec.retranscribe(samples); err != nil {
					fmt.Fprintf(os.Stderr, "%s: %s: %v\n", r.ID, name, err)
					continue
				} else if ok {
					t.Retry, t.RetryMs = &text, time.Since(tStart).Milliseconds()
				}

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
// transcribe the transmission. A Parakeet transcript that was cached without
// its second text lacks only that.
func needsTranscript(cache *transcriptCache, r *report, path string) bool {
	name := modelName(path)
	if modelName(r.WhisperModel) == name {
		return false
	}
	t, ok := cache.lookup(r.ID, name)
	return !ok || isParakeet(path) && t.Retry == nil
}

// recognizer is a loaded speech recognition model.
type recognizer interface {
	transcribe(r *report, samples []int16) (string, error)
	// retranscribe transcribes a transmission in the model's second way,
	// for a transmission whose first transcript was inconclusive. ok is
	// false if the model has no second way.
	retranscribe(samples []int16) (text string, ok bool, err error)
	close()
}

// isParakeet reports whether a model file holds a Parakeet model.
func isParakeet(path string) bool {
	return strings.Contains(filepath.Base(path), "parakeet")
}

func loadRecognizer(path string) (recognizer, error) {
	if isParakeet(path) {
		m, err := whisper.LoadParakeetModel(path)
		if err != nil {
			return nil, err
		}
		return parakeetRecognizer{model: m}, nil
	}
	m, err := whisper.LoadModelFromFile(path)
	if err != nil {
		return nil, err
	}
	return &whisperRecognizer{model: m}, nil
}

type whisperRecognizer struct {
	model *whisper.Model
	mu    sync.Mutex
}

// transcribe runs whisper as vice ran it for the transmission: with the
// same prompt and the same decoding.
func (w *whisperRecognizer) transcribe(r *report, samples []int16) (string, error) {
	t := whisper.NewTranscriber(w.model, &w.mu, whisper.Options{
		Language:       "en",
		InitialPrompt:  r.WhisperPrompt,
		RealtimeFactor: r.WhisperRealtimeFactor,
	})
	t.AddSamples(samples)
	text, _, err := t.Stop()
	return text, err
}

func (w *whisperRecognizer) retranscribe([]int16) (string, bool, error) {
	return "", false, nil
}

func (w *whisperRecognizer) close() {
	w.model.Close()
}

type parakeetRecognizer struct {
	model *whisper.ParakeetModel
}

func (p parakeetRecognizer) transcribe(_ *report, samples []int16) (string, error) {
	return p.model.Transcribe(toFloat(samples))
}

func (p parakeetRecognizer) retranscribe(samples []int16) (string, bool, error) {
	text, err := p.model.TranscribePadded(toFloat(samples))
	return text, true, err
}

func toFloat(samples []int16) []float32 {
	audio := make([]float32, len(samples))
	for i, s := range samples {
		audio[i] = float32(s) / 32768
	}
	return audio
}

func (p parakeetRecognizer) close() {
	p.model.Close()
}
