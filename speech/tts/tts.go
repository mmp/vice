// speech/tts/tts.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package tts

/*
#cgo CFLAGS: -I${SRCDIR}/../../sherpa-onnx/sherpa-onnx/c-api -I${SRCDIR}/../../sherpa-onnx/build_go/_deps/onnxruntime-src/include

#cgo !windows LDFLAGS: ${SRCDIR}/../../sherpa-onnx/build_go/lib/libsherpa-onnx-c-api.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libsherpa-onnx-core.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libsherpa-onnx-fstfar.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libsherpa-onnx-fst.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libsherpa-onnx-kaldifst-core.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libkaldi-decoder-core.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libkaldi-native-fbank-core.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libssentencepiece_core.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libpiper_phonemize.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libespeak-ng.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libucd.a ${SRCDIR}/../../sherpa-onnx/build_go/lib/libkissfft-float.a -lm

#cgo darwin LDFLAGS: ${SRCDIR}/../../sherpa-onnx/build_go/_deps/onnxruntime-src/lib/libonnxruntime.a -lstdc++ -framework Foundation -framework Accelerate
#cgo linux LDFLAGS: ${SRCDIR}/../../sherpa-onnx/build_go/_deps/onnxruntime-src/lib/libonnxruntime.a -lstdc++ -lpthread -ldl
// This names the DLLs because older versions of Go reject a path to a .lib file.
// A -L flag does not work either: starting with Go 1.26.11 and 1.27.4, cgo checks
// every library in the directory, and it rejects the static libraries that MSVC
// built with link-time optimization.
#cgo windows LDFLAGS: ${SRCDIR}/../../windows/sherpa-onnx-c-api.dll ${SRCDIR}/../../windows/onnxruntime.dll -static-libstdc++ -static-libgcc

#include <c-api.h>
#include <onnxruntime_c_api.h>
#include <stdlib.h>

static int ortAPISupported(void) {
	return OrtGetApiBase()->GetApi(ORT_API_VERSION) != NULL;
}

static const char *ortVersion(void) {
	return OrtGetApiBase()->GetVersionString();
}
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// checkOnnxRuntime returns an error if the ONNX Runtime library that was
// loaded does not provide the API version that sherpa-onnx was built
// against. sherpa-onnx does not check, and crashes on its first ONNX
// Runtime call. On Windows, this happens when the loader finds an older
// onnxruntime.dll, such as the one in System32, before vice's.
func checkOnnxRuntime() error {
	if C.ortAPISupported() == 0 {
		return fmt.Errorf("ONNX Runtime %s does not provide API version %d. vice loaded an older onnxruntime library than the one it was built with",
			C.GoString(C.ortVersion()), C.ORT_API_VERSION)
	}
	return nil
}

// SharedWeights holds model data loaded once for sharing between TTS instances.
type SharedWeights struct {
	p *C.SherpaOnnxTtsSharedWeights
}

// NewSharedWeights loads model.onnx and voices.bin into memory for sharing.
func NewSharedWeights(modelPath, voicesPath string) (*SharedWeights, error) {
	cModel := C.CString(modelPath)
	defer C.free(unsafe.Pointer(cModel))
	cVoices := C.CString(voicesPath)
	defer C.free(unsafe.Pointer(cVoices))

	p := C.SherpaOnnxCreateTtsSharedWeights(cModel, cVoices)
	if p == nil {
		return nil, errors.New("failed to load TTS model weights")
	}
	return &SharedWeights{p: p}, nil
}

// Delete frees the shared weights.
func (sw *SharedWeights) Delete() {
	if sw != nil && sw.p != nil {
		C.SherpaOnnxDestroyTtsSharedWeights(sw.p)
		sw.p = nil
	}
}

// OfflineTts wraps a sherpa-onnx offline TTS instance.
type OfflineTts struct {
	tts *C.SherpaOnnxOfflineTts
}

// GeneratedAudio holds synthesized audio data.
type GeneratedAudio struct {
	Samples    []float32
	SampleRate int
}

// Config holds TTS configuration parameters.
type Config struct {
	ModelPath    string
	VoicesPath   string
	TokensPath   string
	DataDir      string
	DictDir      string
	LexiconPath  string
	Lang         string
	NumThreads   int
	LowPriority  bool
	MaxSentences int
}

// NewOfflineTts creates a TTS instance. If shared is non-nil, model weights
// are shared with other instances using the same SharedWeights.
func NewOfflineTts(config Config, shared *SharedWeights) (*OfflineTts, error) {
	c := C.struct_SherpaOnnxOfflineTtsConfig{}

	cModel := C.CString(config.ModelPath)
	defer C.free(unsafe.Pointer(cModel))
	cVoices := C.CString(config.VoicesPath)
	defer C.free(unsafe.Pointer(cVoices))
	cTokens := C.CString(config.TokensPath)
	defer C.free(unsafe.Pointer(cTokens))
	cDataDir := C.CString(config.DataDir)
	defer C.free(unsafe.Pointer(cDataDir))
	cDictDir := C.CString(config.DictDir)
	defer C.free(unsafe.Pointer(cDictDir))
	cLexicon := C.CString(config.LexiconPath)
	defer C.free(unsafe.Pointer(cLexicon))
	cLang := C.CString(config.Lang)
	defer C.free(unsafe.Pointer(cLang))

	c.model.kokoro.model = cModel
	c.model.kokoro.voices = cVoices
	c.model.kokoro.tokens = cTokens
	c.model.kokoro.data_dir = cDataDir
	c.model.kokoro.dict_dir = cDictDir
	c.model.kokoro.lexicon = cLexicon
	c.model.kokoro.lang = cLang

	c.model.num_threads = C.int(config.NumThreads)
	if config.LowPriority {
		c.model.low_priority_threads = 1
	}
	c.max_num_sentences = C.int(config.MaxSentences)

	var impl *C.SherpaOnnxOfflineTts
	if shared != nil && shared.p != nil {
		impl = C.SherpaOnnxCreateOfflineTtsWithSharedWeights(&c, shared.p)
	} else {
		impl = C.SherpaOnnxCreateOfflineTts(&c)
	}

	if impl == nil {
		return nil, errors.New("failed to create TTS engine")
	}
	return &OfflineTts{tts: impl}, nil
}

// Generate synthesizes speech from text.
func (t *OfflineTts) Generate(text string, voiceID int, speed float32) (*GeneratedAudio, error) {
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))

	audio := C.SherpaOnnxOfflineTtsGenerate(t.tts, cText, C.int(voiceID), C.float(speed))
	if audio == nil {
		return nil, fmt.Errorf("TTS generation failed for text: %q", text)
	}
	defer C.SherpaOnnxDestroyOfflineTtsGeneratedAudio(audio)

	n := int(audio.n)
	if n == 0 {
		return nil, fmt.Errorf("TTS generated no audio for text: %q", text)
	}

	samples := make([]float32, n)
	src := unsafe.Slice(audio.samples, n)
	for i := range n {
		samples[i] = float32(src[i])
	}

	return &GeneratedAudio{
		Samples:    samples,
		SampleRate: int(audio.sample_rate),
	}, nil
}

// Delete frees the TTS instance.
func (t *OfflineTts) Delete() {
	if t != nil && t.tts != nil {
		C.SherpaOnnxDestroyOfflineTts(t.tts)
		t.tts = nil
	}
}
