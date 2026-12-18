// speech/stt/testfile.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package stt

import (
	"encoding/json"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/util"
)

// TestFile is the on-disk record for one STT transmission: the shape of
// the transmissions that vice users report (server.STTReport) and of the
// corpus files in speech/stt/tests/.
// Callsign and Command hold the expected decoder output (both empty means
// the expected output is silence).
type TestFile struct {
	Time       string   `json:"time,omitempty"`
	Level      string   `json:"level,omitempty"`
	Msg        string   `json:"msg"`
	SessionID  string   `json:"session_id,omitempty"`
	Callstack  []string `json:"callstack,omitempty"`
	Transcript string   `json:"transcript"`
	// RetryTranscript is the recognizer's second transcript of the
	// transmission, which vice made because the decode of the first was
	// inconclusive (see DecodeWithRetry). It is nil if there was none.
	RetryTranscript *string             `json:"retry_transcript,omitempty"`
	STTDurationMs   float64             `json:"whisper_duration_ms,omitempty"`
	Duration        int64               `json:"duration,omitempty"`
	AudioDurationMs float64             `json:"audio_duration_ms,omitempty"`
	Processor       string              `json:"processor,omitempty"`
	Model           string              `json:"whisper_model,omitempty"`
	Callsign        string              `json:"callsign"`
	Command         string              `json:"command"`
	Reason          string              `json:"reason,omitempty"` // the reviewer's note on the expected output
	STTAircraft     map[string]Aircraft `json:"stt_aircraft"`
	Logs            []string            `json:"logs,omitempty"`

	// Report names the reported transmission that a test came from, by its
	// path below the archive's stt folder without the extension, so that
	// its audio and label can be found.
	Report string `json:"report,omitempty"`
}

// LoadTestFile reads and parses one test-file JSON.
func LoadTestFile(path string) (TestFile, error) {
	var tf TestFile
	data, err := os.ReadFile(path)
	if err != nil {
		return tf, err
	}
	err = json.Unmarshal(data, &tf)
	return tf, err
}

// Expected returns the expected decoder output: "CALLSIGN COMMANDS", or ""
// when both are empty (the transmission expects silence).
func (tf TestFile) Expected() string {
	if tf.Callsign == "" && tf.Command == "" {
		return ""
	}
	return strings.TrimSpace(tf.Callsign + " " + tf.Command)
}

// Matches reports whether result is the decoder output that the file
// expects. The /T suffix of the callsign is compared only if the transcript
// states the form of address: it opens with "November", or with the type of
// the expected aircraft as its type form gives it. After any other opening
// words, either form is accepted.
func (tf TestFile) Matches(result string, aircraft map[string]Aircraft) bool {
	expected := tf.Expected()
	if !tf.statesAddressingForm(aircraft) {
		expected, result = withoutTypeForm(expected), withoutTypeForm(result)
	}
	return CommandsEquivalent(expected, result, aircraft)
}

// statesAddressingForm reports whether the transcript opens with exactly
// the words that tell the full form of the expected callsign from its type
// form.
func (tf TestFile) statesAddressingForm(aircraft map[string]Aircraft) bool {
	tokens := tokenize(tf.Transcript)
	opensWith := func(words string) bool {
		opening := tokenize(words)
		return len(opening) > 0 && len(opening) <= len(tokens) &&
			slices.EqualFunc(opening, tokens[:len(opening)], func(a, b token) bool { return a.text == b.text })
	}
	if opensWith("november") {
		return true
	}
	callsign := strings.TrimSuffix(tf.Callsign, "/T")
	for key, ac := range aircraft {
		if ac.AddressingForm != sim.AddressingFormTypeTrailing3 || strings.TrimSuffix(ac.Callsign, "/T") != callsign {
			continue
		}
		if a := makeAddressee(key, ac); len(a.names) > 0 && opensWith(a.names[0].text) {
			return true
		}
	}
	return false
}

// withoutTypeForm returns the decoder output with no /T suffix on the
// callsign of any of its messages.
func withoutTypeForm(output string) string {
	return joinMessages(util.MapSlice(SplitMessages(output), func(m string) string {
		callsign, commands, _ := strings.Cut(m, " ")
		return strings.TrimSpace(strings.TrimSuffix(callsign, "/T") + " " + commands)
	}))
}

var testFilenameStrip = regexp.MustCompile(`[^a-z0-9_]`)

// SanitizeTestFilename derives a test-file basename (without extension)
// from a transcript: lowercased, spaces to underscores, other punctuation
// dropped, truncated to 50 characters.
func SanitizeTestFilename(transcript string) string {
	s := strings.ToLower(transcript)
	s = strings.ReplaceAll(s, " ", "_")
	s = testFilenameStrip.ReplaceAllString(s, "")
	if len(s) > 50 {
		s = s[:50]
	}
	if s == "" {
		s = "entry"
	}
	return s
}

// BuildAircraftMap converts the stored per-aircraft context into the map
// DecodeTranscript expects, mirroring the production context
// initialization in provider.go: type-addressed callsigns get a /T
// suffix, and the assigned approach's fixes are merged into Fixes.
func (tf TestFile) BuildAircraftMap() map[string]Aircraft {
	aircraft := make(map[string]Aircraft, len(tf.STTAircraft))
	for key, ac := range tf.STTAircraft {
		if ac.AddressingForm == sim.AddressingFormTypeTrailing3 && !strings.HasSuffix(ac.Callsign, "/T") {
			ac.Callsign += "/T"
		}
		if ac.AssignedApproach != "" && len(ac.ApproachFixes) > 0 {
			for fullName, apprID := range ac.CandidateApproaches {
				approachFixes, ok := ac.ApproachFixes[apprID]
				if !strings.EqualFold(fullName, ac.AssignedApproach) || !ok {
					continue
				}
				fixes := make(map[string]string, len(ac.Fixes)+len(approachFixes))
				maps.Copy(fixes, ac.Fixes)
				for spoken, fix := range approachFixes {
					if _, exists := fixes[spoken]; !exists {
						fixes[spoken] = fix
					}
				}
				ac.Fixes = fixes
				break
			}
		}
		aircraft[key] = ac
	}
	return aircraft
}
