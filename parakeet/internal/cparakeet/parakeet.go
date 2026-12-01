// parakeet/internal/cparakeet/parakeet.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package cparakeet

/*
#cgo CFLAGS: -I${SRCDIR}/../../../whisper.cpp/include -I${SRCDIR}/../../../whisper.cpp/ggml/include
#cgo CXXFLAGS: -I${SRCDIR}/../../../whisper.cpp/include -I${SRCDIR}/../../../whisper.cpp/ggml/include
#cgo LDFLAGS: ${SRCDIR}/../../../whisper.cpp/build_go/src/libparakeet.a ${SRCDIR}/../../../whisper.cpp/build_go/ggml/src/libggml.a ${SRCDIR}/../../../whisper.cpp/build_go/ggml/src/libggml-base.a ${SRCDIR}/../../../whisper.cpp/build_go/ggml/src/libggml-cpu.a -lm
#cgo linux LDFLAGS: -lstdc++ -fopenmp
#cgo darwin LDFLAGS: ${SRCDIR}/../../../whisper.cpp/build_go/ggml/src/ggml-blas/libggml-blas.a ${SRCDIR}/../../../whisper.cpp/build_go/ggml/src/ggml-metal/libggml-metal.a -framework Accelerate -framework Metal -framework Foundation -framework CoreGraphics -lstdc++
#cgo windows LDFLAGS: -static-libstdc++ -static-libgcc -lpthread
#include <parakeet.h>
#include <stdlib.h>

// Try/catch-wrapped init, inference, and free, defined in parakeet_safe.cpp.
struct parakeet_context* parakeet_safe_init(
    const char* path, bool use_gpu, int gpu_device,
    char* err_buf, size_t err_buf_size);
int parakeet_safe_full(
    struct parakeet_context* ctx, const float* samples, int n_samples, int n_threads,
    char* err_buf, size_t err_buf_size);
int parakeet_safe_free(
    struct parakeet_context* ctx, char* err_buf, size_t err_buf_size);

static void cb_log_disable(enum ggml_log_level level, const char * text, void * user_data) { (void)level; (void)text; (void)user_data; }
static void parakeet_log_set_silent_bridge() {
    parakeet_log_set(cb_log_disable, NULL);
}

// Forward the library's logs into Go so they land in vice.slog.
// callParakeetLog is declared by cgo from the //export below.
extern void callParakeetLog(int level, char* text);
static void cb_log_forward(enum ggml_log_level level, const char * text, void * user_data) {
    (void)user_data;
    if (text != NULL) {
        callParakeetLog((int)level, (char*)text);
    }
}
static void parakeet_log_set_forward_bridge() {
    parakeet_log_set(cb_log_forward, NULL);
}
*/
import "C"

import (
	"errors"
	"strings"
	"sync"
	"unsafe"
)

// GPU configuration (set by init() in platform-specific files)
var (
	gpuEnabled  = false
	gpuDiscrete = false
	gpuDevice   = 0
)

// GPUEnabled returns true if GPU acceleration is being used for inference.
// On Windows or Linux with Vulkan support compiled in, this is true if a Vulkan GPU is available.
// On macOS, Metal is always used (handled by the whisper.cpp library).
// On other platforms, this returns false (CPU-only).
func GPUEnabled() bool {
	return gpuEnabled
}

// DisableGPU forces subsequent model loads to use CPU only. This exists so
// callers can recover from a GPU-init failure: the Vulkan backend can
// leave its global state partially populated when a device init throws
// (e.g. "Unsupported device" on a card lacking 16-bit storage), and the
// next init then crashes with a null vtable. Flipping this off makes the
// next load pass use_gpu=false and bypass the broken backend entirely.
func DisableGPU() {
	gpuEnabled = false
}

// GPUDiscrete returns true if a discrete GPU is being used for inference.
func GPUDiscrete() bool {
	return gpuDiscrete
}

// GPUDeviceType represents the type of GPU device.
type GPUDeviceType int

// GPU device types (matching Vulkan VkPhysicalDeviceType)
const (
	GPUDeviceTypeOther      GPUDeviceType = 0
	GPUDeviceTypeIntegrated GPUDeviceType = 1
	GPUDeviceTypeDiscrete   GPUDeviceType = 2
	GPUDeviceTypeVirtual    GPUDeviceType = 3
	GPUDeviceTypeCPU        GPUDeviceType = 4
)

// String returns a human-readable name for the device type.
func (t GPUDeviceType) String() string {
	switch t {
	case GPUDeviceTypeIntegrated:
		return "integrated"
	case GPUDeviceTypeDiscrete:
		return "discrete"
	case GPUDeviceTypeVirtual:
		return "virtual"
	case GPUDeviceTypeCPU:
		return "cpu"
	default:
		return "other"
	}
}

// GPUDeviceInfo contains information about a GPU device being used for inference.
type GPUDeviceInfo struct {
	Index       int           // Device index (0-based)
	Description string        // Device name/description
	Driver      string        // Driver name and version, or the OS version where the OS provides the driver
	FreeMemory  uint64        // Available memory in bytes
	TotalMemory uint64        // Total memory in bytes
	DeviceType  GPUDeviceType // Device type
}

// IsDiscrete returns true if this is a discrete GPU.
func (d GPUDeviceInfo) IsDiscrete() bool {
	return d.DeviceType == GPUDeviceTypeDiscrete
}

// GPUInfo contains information about GPU acceleration status and available devices.
type GPUInfo struct {
	Enabled       bool            // Whether GPU acceleration is enabled
	SelectedIndex int             // Index of the selected device (if GPU enabled)
	Devices       []GPUDeviceInfo // All available GPU devices
}

// GGML log levels (mirrors enum ggml_log_level in ggml.h).
const (
	GGMLLogLevelNone  = 0
	GGMLLogLevelDebug = 1
	GGMLLogLevelInfo  = 2
	GGMLLogLevelWarn  = 3
	GGMLLogLevelError = 4
	GGMLLogLevelCont  = 5
)

var (
	logCbMu sync.RWMutex
	logCb   func(level int, text string)
)

// SetLogCallback routes the library's log messages through the given
// callback. Pass nil to silence the library. Once set, the callback may be
// invoked from any thread.
func SetLogCallback(cb func(level int, text string)) {
	logCbMu.Lock()
	logCb = cb
	logCbMu.Unlock()
	if cb == nil {
		C.parakeet_log_set_silent_bridge()
	} else {
		C.parakeet_log_set_forward_bridge()
	}
}

//export callParakeetLog
func callParakeetLog(level C.int, text *C.char) {
	logCbMu.RLock()
	cb := logCb
	logCbMu.RUnlock()
	if cb != nil {
		cb(int(level), C.GoString(text))
	}
}

// errBufSize is the size of the error-message buffer supplied to the C++
// wrappers. Sized generously since the library's errors can include tensor
// names and file paths.
const errBufSize = 1024

// Context is a loaded Parakeet model. It is not safe for concurrent use.
type Context struct {
	ctx *C.struct_parakeet_context
}

// NewContext loads a ggml Parakeet model on the GPU if GPUEnabled
// and on the CPU otherwise.
func NewContext(path string) (*Context, error) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	var errBuf [errBufSize]C.char
	ctx := C.parakeet_safe_init(p, C.bool(gpuEnabled), C.int(gpuDevice), &errBuf[0], C.size_t(len(errBuf)))
	if ctx == nil {
		return nil, errors.New(path + ": " + C.GoString(&errBuf[0]))
	}
	return &Context{ctx: ctx}, nil
}

// Close frees the model. If the library throws a C++ exception while doing
// so, the model is leaked and the exception's message is returned as the
// error.
func (c *Context) Close() error {
	var errBuf [errBufSize]C.char
	ctx := c.ctx
	c.ctx = nil
	if C.parakeet_safe_free(ctx, &errBuf[0], C.size_t(len(errBuf))) != 0 {
		return errors.New("parakeet: " + C.GoString(&errBuf[0]))
	}
	return nil
}

// Transcribe returns the text of 16 kHz mono samples.
func (c *Context) Transcribe(samples []float32, threads int) (string, error) {
	if len(samples) == 0 {
		return "", nil
	}

	var errBuf [errBufSize]C.char
	if C.parakeet_safe_full(c.ctx, (*C.float)(unsafe.Pointer(&samples[0])), C.int(len(samples)), C.int(threads),
		&errBuf[0], C.size_t(len(errBuf))) != 0 {
		return "", errors.New("parakeet: " + C.GoString(&errBuf[0]))
	}
	var segs []string
	for i := range int(C.parakeet_full_n_segments(c.ctx)) {
		segs = append(segs, strings.TrimSpace(C.GoString(C.parakeet_full_get_segment_text(c.ctx, C.int(i)))))
	}
	return strings.Join(segs, " "), nil
}
