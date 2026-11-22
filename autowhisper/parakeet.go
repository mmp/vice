// autowhisper/parakeet.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package autowhisper

import (
	"runtime"
	"sync"

	"github.com/mmp/vice/autowhisper/internal/whisperlow"
)

// ParakeetModel is a loaded NVIDIA Parakeet speech recognition model. It
// takes no prompt.
type ParakeetModel struct {
	mu  sync.Mutex
	ctx *whisperlow.ParakeetContext
}

// LoadParakeetModel loads a ggml Parakeet model from a file, on the device
// that whisper models use.
func LoadParakeetModel(path string) (*ParakeetModel, error) {
	ctx, err := whisperlow.NewParakeetContext(path)
	if err != nil {
		return nil, err
	}
	return &ParakeetModel{ctx: ctx}, nil
}

// Transcribe returns the text of 16 kHz mono samples. It uses as many
// threads as whisper does.
func (m *ParakeetModel) Transcribe(audio []float32) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ctx.Transcribe(audio, runtime.NumCPU())
}

// paddedSilence is the number of silent samples that TranscribePadded adds
// at each end of the audio: 300 ms at 16 kHz.
const paddedSilence = 300 * 16000 / 1000

// TranscribePadded returns the text of 16 kHz mono audio with silence
// added before and after it. Parakeet returns no text for some short
// transmissions that end as the speech ends, and it hears them when
// silence follows. The silence also changes the text of most other
// transmissions, for the worse as often as for the better, so this is for
// a second attempt at a transmission whose first transcript was not
// understood.
func (m *ParakeetModel) TranscribePadded(audio []float32) (string, error) {
	padded := make([]float32, paddedSilence+len(audio)+paddedSilence)
	copy(padded[paddedSilence:], audio)
	return m.Transcribe(padded)
}

// Close frees the model.
func (m *ParakeetModel) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctx.Close()
}
