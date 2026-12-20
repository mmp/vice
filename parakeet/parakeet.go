// parakeet/parakeet.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

//go:build !js

package parakeet

import (
	"fmt"
	"runtime"
	"slices"
	"sync"

	"github.com/mmp/vice/parakeet/internal/cparakeet"
)

// Model is a loaded NVIDIA Parakeet speech recognition model. It
// takes no prompt.
type Model struct {
	mu  sync.Mutex
	ctx *cparakeet.Context
}

// LoadModel loads a ggml Parakeet model from a file, on the GPU
// unless DisableGPU was called or there is none.
func LoadModel(path string) (*Model, error) {
	ctx, err := cparakeet.NewContext(path)
	if err != nil {
		return nil, err
	}
	return &Model{ctx: ctx}, nil
}

// Transcribe returns the text of 16 kHz mono samples, using a thread per
// CPU.
func (m *Model) Transcribe(audio []float32) (string, error) {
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
func (m *Model) TranscribePadded(audio []float32) (string, error) {
	padded := make([]float32, paddedSilence+len(audio)+paddedSilence)
	copy(padded[paddedSilence:], audio)
	return m.Transcribe(padded)
}

// Close frees the model.
func (m *Model) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ctx.Close()
}

// SetLogCallback routes the library's log messages through the supplied
// callback. Passing nil silences the library. The callback may be invoked
// from any thread.
func SetLogCallback(cb func(level int, text string)) {
	cparakeet.SetLogCallback(cb)
}

// Log level constants matching ggml_log_level. Use these to dispatch
// inside the callback passed to SetLogCallback.
const (
	LogLevelNone  = cparakeet.GGMLLogLevelNone
	LogLevelDebug = cparakeet.GGMLLogLevelDebug
	LogLevelInfo  = cparakeet.GGMLLogLevelInfo
	LogLevelWarn  = cparakeet.GGMLLogLevelWarn
	LogLevelError = cparakeet.GGMLLogLevelError
	LogLevelCont  = cparakeet.GGMLLogLevelCont
)

// GPUEnabled returns true if GPU acceleration is being used for inference.
// On Windows or Linux with Vulkan support, this is true if a Vulkan GPU is available.
// On macOS, Metal is always used (handled by the library internally).
// On Linux or Windows without Vulkan, this returns false (CPU-only).
func GPUEnabled() bool {
	return cparakeet.GPUEnabled()
}

// DisableGPU forces subsequent model loads to use CPU only. Callers should
// invoke this after observing a GPU-init failure to avoid follow-on crashes
// from the Vulkan backend leaving global state in a bad way.
func DisableGPU() {
	cparakeet.DisableGPU()
}

// GPUDiscrete returns true if a discrete GPU is being used for inference.
// On Windows or Linux with Vulkan, this distinguishes between discrete GPUs (NVIDIA,
// AMD Radeon, Intel Arc) and integrated GPUs (Intel UHD/Iris, AMD APU graphics).
// On other platforms (macOS), this returns false.
func GPUDiscrete() bool {
	return cparakeet.GPUDiscrete()
}

// GPUDeviceInfo re-exports the GPU device information type.
type GPUDeviceInfo = cparakeet.GPUDeviceInfo

// GPUInfo re-exports the GPU information type.
type GPUInfo = cparakeet.GPUInfo

// GetGPUInfo returns detailed information about GPU acceleration status and devices.
// This includes all available GPU devices, their memory, and which device is selected.
func GetGPUInfo() GPUInfo {
	return cparakeet.GetGPUInfo()
}

// Cached processor description to avoid expensive system_profiler calls on every voice command
var (
	cachedProcessorDesc     string
	cachedProcessorDescOnce sync.Once
)

// ProcessorDescription returns a string describing the processor that runs
// speech recognition: the GPU device if GPU acceleration is enabled, and
// otherwise the OS, architecture, and core count. The result is cached since
// it involves expensive system calls (e.g., system_profiler on macOS).
func ProcessorDescription() string {
	cachedProcessorDescOnce.Do(func() {
		cachedProcessorDesc = describeProcessor()
	})
	return cachedProcessorDesc
}

func describeProcessor() string {
	if dev, ok := SelectedGPU(); ok {
		if dev.TotalMemory > 0 {
			return fmt.Sprintf("GPU: %s (%dMB)", dev.Description, dev.TotalMemory/(1024*1024))
		}
		return fmt.Sprintf("GPU: %s", dev.Description)
	}
	return fmt.Sprintf("CPU: %s/%s (%d cores)", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())
}

// SelectedGPU returns the GPU that runs speech recognition. It returns
// false if speech recognition runs on the CPU.
func SelectedGPU() (GPUDeviceInfo, bool) {
	info := GetGPUInfo()
	if !info.Enabled || len(info.Devices) == 0 {
		return GPUDeviceInfo{}, false
	}
	if i := slices.IndexFunc(info.Devices, func(d GPUDeviceInfo) bool { return d.Index == info.SelectedIndex }); i >= 0 {
		return info.Devices[i], true
	}
	return info.Devices[0], true
}
