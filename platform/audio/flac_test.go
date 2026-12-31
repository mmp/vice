// platform/audio/flac_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package audio

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/mmp/vice/math"
)

// flacSignals returns signals that between them use every way that the
// encoder stores a frame. Each has n samples.
func flacSignals(n int) map[string][]int16 {
	rng := rand.New(rand.NewPCG(1, 2))
	signals := make(map[string][]int16)
	add := func(name string, f func(i int) float32) {
		s := make([]int16, n)
		for i := range s {
			s[i] = int16(max(-32768, min(32767, f(i))))
		}
		signals[name] = s
	}
	noise := func() float32 { return 2*rng.Float32() - 1 }

	add("silence", func(int) float32 { return 0 })
	add("constant", func(int) float32 { return -1234 })
	add("ramp", func(i int) float32 { return float32(i%60000) - 30000 })
	add("tone", func(i int) float32 { return 12000*math.Sin(float32(i)/7) + 8000*math.Sin(float32(i)/31) })
	add("quiet tone", func(i int) float32 { return 6 * math.Sin(float32(i)/7) })
	add("loud tone", func(i int) float32 { return 50000 * math.Sin(float32(i)/5) })
	add("noise", func(int) float32 { return 32767 * noise() })
	add("quiet noise", func(int) float32 { return 3 * noise() })
	add("extremes", func(i int) float32 { return []float32{-32768, 32767}[i%2] })
	add("random extremes", func(int) float32 { return []float32{-32768, 32767}[rng.IntN(2)] })
	add("multiples of 16", func(int) float32 { return 16 * float32(int(1000*noise())) })
	add("clicks", func(int) float32 {
		if rng.IntN(1000) == 0 {
			return 32767 * noise()
		}
		return 0
	})
	// Bursts of sound between silences, as in speech.
	add("bursts", func(i int) float32 {
		return 9000 * max(0, math.Sin(float32(i)/1500)) * (math.Sin(float32(i)/9) + noise()/4)
	})
	return signals
}

var flacLengths = []int{0, 1, 2, 3, 4, 5, 6, 63, 64, 65, 1000, flacBlockSize - 1, flacBlockSize, flacBlockSize + 1,
	flacBlockSize + 4, 3*flacBlockSize + 64, 5*flacBlockSize + 777}

func TestFLACRoundTrip(t *testing.T) {
	for _, n := range flacLengths {
		for name, samples := range flacSignals(n) {
			for _, rate := range []int{1, InputSampleRate, SampleRate, 1<<20 - 1} {
				b := EncodeFLAC(samples, rate)
				got, gotRate, err := DecodeFLAC(b)
				if err != nil || gotRate != rate || !slices.Equal(got, samples) {
					t.Errorf("%d samples of %s at %d Hz: got %d samples at %d Hz: %v", n, name, rate, len(got), gotRate, err)
				}
				if length, lengthRate, err := FLACLength(b); err != nil || length != n || lengthRate != rate {
					t.Errorf("%d samples of %s at %d Hz: header gives %d at %d Hz: %v", n, name, rate, length, lengthRate, err)
				}
			}
		}
	}
}

// The encoder finds the compact forms: it must not fall back to a larger
// one, which would still decode.
func TestFLACSize(t *testing.T) {
	const n = 16384
	signals := flacSignals(n)
	for name, most := range map[string]float32{ // bits per sample
		"silence": 0.15, "constant": 0.15, "ramp": 1.5, "tone": 8, "quiet tone": 3, "quiet noise": 4, "clicks": 2,
		"bursts": 13, "noise": 16.2, "extremes": 16.2,
	} {
		if got := 8 * float32(len(EncodeFLAC(signals[name], InputSampleRate))) / n; got > most {
			t.Errorf("%s takes %.2f bits per sample, want at most %.2f", name, got, most)
		}
	}
}

// Every frame number up to the 36 bits that the format allows takes the
// form that the decoder skips.
func TestFLACFrameNumber(t *testing.T) {
	for _, tc := range []struct {
		number int
		want   []byte
	}{
		{0, []byte{0}},
		{0x7f, []byte{0x7f}},
		{0x80, []byte{0xc2, 0x80}},
		{0x7ff, []byte{0xdf, 0xbf}},
		{0x800, []byte{0xe0, 0xa0, 0x80}},
		{0xd800, []byte{0xed, 0xa0, 0x80}}, // not a valid rune, but a valid number
		{0xffff, []byte{0xef, 0xbf, 0xbf}},
		{0x10000, []byte{0xf0, 0x90, 0x80, 0x80}},
		{0x200000, []byte{0xf8, 0x88, 0x80, 0x80, 0x80}},
		{0x4000000, []byte{0xfc, 0x84, 0x80, 0x80, 0x80, 0x80}},
		{0x80000000, []byte{0xfe, 0x82, 0x80, 0x80, 0x80, 0x80, 0x80}},
		{1<<36 - 1, []byte{0xfe, 0xbf, 0xbf, 0xbf, 0xbf, 0xbf, 0xbf}},
	} {
		w := &flacWriter{}
		w.frameNumber(tc.number)
		if !bytes.Equal(w.b, tc.want) {
			t.Errorf("frame number %#x is % x, want % x", tc.number, w.b, tc.want)
		}

		samples := []int16{5, -3, 8, 100}
		frame := appendFLACFrame(nil, tc.number, samples)
		if got, size, err := decodeFLACFrame(nil, frame); err != nil || size != len(frame) || !slices.Equal(got, samples) {
			t.Errorf("frame %#x: got %v, %d of %d bytes: %v", tc.number, got, size, len(frame), err)
		}
	}
}

// makeFLACFrame returns a frame of n samples at 16 kHz whose subframe is
// what write writes.
func makeFLACFrame(n int, write func(w *flacWriter)) []byte {
	w := &flacWriter{}
	w.bits(0xfff8, 16)
	w.bits(7, 4)
	w.bits(5, 4) // 16 kHz
	w.bits(0, 4)
	w.bits(4, 3)
	w.bits(0, 1)
	w.frameNumber(0)
	w.bits(uint64(n-1), 16)
	w.bits(uint64(flacCRC8(w.b)), 8)
	write(w)
	w.align()
	return binary.BigEndian.AppendUint16(w.b, flacCRC16(w.b))
}

// Forms that neither vice's encoder nor, for 16-bit samples, the flac tool
// uses, with the bits from the specification.
func TestFLACRareForms(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(w *flacWriter)
		want  []int16
	}{
		{"5-bit Rice parameters", func(w *flacWriter) {
			w.bits(flacFixed<<1, 8)
			w.bits(1, 2) // the second coding method
			w.bits(1, 4) // two partitions
			w.bits(16, 5)
			w.rice(2*30000, 16)
			w.rice(2*30000-1, 16)
			w.bits(0, 5)
			w.rice(2, 0)
			w.rice(1, 0)
		}, []int16{30000, -30000, 1, -1}},
		{"residuals as plain numbers", func(w *flacWriter) {
			w.bits((flacFixed+1)<<1, 8)
			w.signed(100, 16)
			w.bits(0, 2)
			w.bits(1, 4)
			w.bits(15, 4) // no parameter
			w.bits(4, 5)
			w.signed(-8, 4)
			w.bits(15, 4)
			w.bits(0, 5) // 0 bits: no residuals
		}, []int16{100, 92, 92, 92}},
		{"5-bit escape", func(w *flacWriter) {
			w.bits(flacFixed<<1, 8)
			w.bits(1, 2)
			w.bits(0, 4)
			w.bits(31, 5)
			w.bits(17, 5)
			for _, v := range []int64{-32768, 32767, 0, -1} {
				w.signed(v, 17)
			}
		}, []int16{-32768, 32767, 0, -1}},
		{"predictor with a negative coefficient and a shift", func(w *flacWriter) {
			w.bits((flacLinear+1)<<1, 8) // order 2
			w.signed(10, 16)
			w.signed(-20, 16)
			w.bits(5-1, 4) // 5-bit coefficients
			w.signed(1, 5) // shift
			w.signed(3, 5)
			w.signed(-16, 5)
			w.bits(0, 2)
			w.bits(0, 4)
			w.bits(0, 4)
			w.rice(0, 0) // (3*-20 - 16*10)>>1 = -110
			w.rice(2, 0) // (3*-110 + 16*20)>>1 + 1 = -4
		}, []int16{10, -20, -110, -4}},
		{"all but one bit wasted", func(w *flacWriter) {
			w.bits(flacVerbatim<<1|1, 8)
			w.bits(1, 15) // 14 zeros and a one: 15 wasted bits
			w.bits(0b0110, 4)
		}, []int16{0, -32768, -32768, 0}},
		{"constant with wasted bits", func(w *flacWriter) {
			w.bits(flacConstant<<1|1, 8)
			w.bits(0b001, 3)
			w.signed(-5, 13)
		}, []int16{-40, -40, -40, -40}},
	} {
		got, size, err := decodeFLACFrame(nil, makeFLACFrame(4, tc.write))
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v from %d bytes, want %v: %v", tc.name, got, size, tc.want, err)
		}
	}
}

func TestFLACInvalidFrames(t *testing.T) {
	for name, write := range map[string]func(w *flacWriter){
		"reserved subframe type":       func(w *flacWriter) { w.bits(2<<1, 8) },
		"reserved first bit":           func(w *flacWriter) { w.bits(0x80|flacConstant<<1, 8); w.bits(0, 16) },
		"16 wasted bits":               func(w *flacWriter) { w.bits(flacConstant<<1|1, 8); w.bits(1, 16) },
		"predictor longer than frame":  func(w *flacWriter) { w.bits((flacLinear+4)<<1, 8); w.bits(0, 56); w.bits(0, 56) },
		"reserved residual coding":     func(w *flacWriter) { w.bits(flacFixed<<1, 8); w.bits(2, 2); w.bits(0, 30) },
		"more partitions than samples": func(w *flacWriter) { w.bits(flacFixed<<1, 8); w.bits(0, 2); w.bits(3, 4); w.bits(0, 40) },
		"partition shorter than predictor": func(w *flacWriter) {
			w.bits((flacFixed+3)<<1, 8)
			w.bits(0, 48)
			w.bits(0, 2)
			w.bits(1, 4)
			w.bits(0, 40)
		},
		"sample over 16 bits": func(w *flacWriter) {
			w.bits((flacFixed+1)<<1, 8)
			w.signed(32767, 16)
			w.bits(0, 2)
			w.bits(0, 4)
			w.bits(0, 4)
			w.rice(2, 0)
			w.rice(0, 0)
			w.rice(0, 0)
		},
	} {
		if got, _, err := decodeFLACFrame(nil, makeFLACFrame(4, write)); err == nil {
			t.Errorf("%s: decoded to %v", name, got)
		}
	}
}

// The decoder reports any damage: the checksums cover every bit of a file
// that matters, and a file that ends early is short of samples.
func TestFLACDamage(t *testing.T) {
	samples := flacSignals(flacBlockSize + 100)["bursts"]
	b := EncodeFLAC(samples, InputSampleRate)

	for n := range b {
		if got, _, err := DecodeFLAC(b[:n]); err == nil {
			t.Fatalf("the first %d of %d bytes decoded to %d samples", n, len(b), len(got))
		}
	}
	if _, _, err := DecodeFLAC(append(slices.Clone(b), 0)); err == nil {
		t.Error("decoded a file with a byte after the last frame")
	}
	for i := range b {
		damaged := slices.Clone(b)
		damaged[i] ^= 1 << (i % 8)
		got, _, err := DecodeFLAC(damaged)
		if err == nil && !slices.Equal(got, samples) {
			t.Fatalf("a flipped bit in byte %d went unnoticed", i)
		}
	}
}

// A small file cannot make the decoder return more than its header gives.
func TestFLACMoreSamplesThanHeader(t *testing.T) {
	b := EncodeFLAC(make([]int16, 10), InputSampleRate)
	frame := appendFLACFrame(nil, 1, make([]int16, 65536))
	if got, _, err := DecodeFLAC(append(b, frame...)); err == nil {
		t.Errorf("decoded %d samples from a file whose header gives 10", len(got))
	}
}

// testdata has files that the flac tool made, with linear predictors, wasted
// bits, and other forms that EncodeFLAC does not use. The tool put the
// checksum of the samples in each, which DecodeFLAC compares with its own.
func TestFLACFiles(t *testing.T) {
	paths, err := filepath.Glob("testdata/*.flac")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no test files: %v", err)
	}
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		h, _, err := readFLACHeader(b)
		if err != nil || h.md5 == [len(h.md5)]byte{} {
			t.Errorf("%s: no checksum: %v", path, err)
		}
		if got, rate, err := DecodeFLAC(b); err != nil || rate != InputSampleRate || len(got) < 1000 {
			t.Errorf("%s: %d samples at %d Hz: %v", path, len(got), rate, err)
		}
	}
}

func rawSamples(samples []int16) []byte {
	var b []byte
	for _, s := range samples {
		b = binary.LittleEndian.AppendUint16(b, uint16(s))
	}
	return b
}

// The flac tool, if this computer has it, reads what EncodeFLAC writes, and
// DecodeFLAC reads what the tool writes with any of its settings.
func TestFLACTool(t *testing.T) {
	if _, err := exec.LookPath("flac"); err != nil {
		t.Skip("no flac tool")
	}
	flac := func(t *testing.T, in []byte, args ...string) []byte {
		t.Helper()
		cmd := exec.Command("flac", slices.Concat([]string{"--silent", "--stdout", "--force-raw-format",
			"--endian=little", "--sign=signed"}, args, []string{"-"})...)
		cmd.Stdin = bytes.NewReader(in)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("flac %v: %v: %s", args, err, stderr.String())
		}
		return out
	}

	settings := [][]string{{"-0"}, {"-5"}, {"-8"}, {"-8", "-e", "-p"}, {"-8", "--lax", "-l", "32", "-b", "4096"},
		{"-5", "-b", "16"}, {"-5", "-b", "192"}, {"-5", "-b", "576"}, {"-5", "-b", "1000"}, {"-5", "-b", "256"},
		{"-5", "--lax", "-b", "32768"}, {"-8", "-r", "8", "-q", "5"}}
	for _, n := range []int{1, 20, 1000, 2*flacBlockSize + 77} {
		for name, samples := range flacSignals(n) {
			t.Run(fmt.Sprintf("%d samples of %s", n, name), func(t *testing.T) {
				t.Parallel()

				raw := rawSamples(samples)
				if got := flac(t, EncodeFLAC(samples, InputSampleRate), "--decode"); !bytes.Equal(got, raw) {
					t.Errorf("%d samples of %s: the flac tool reads %d bytes that are not the samples", n, name, len(got))
				}
				for _, s := range settings {
					b := flac(t, raw, append([]string{"--channels=1", "--bps=16", "--sample-rate=" + strconv.Itoa(InputSampleRate)}, s...)...)
					if got, rate, err := DecodeFLAC(b); err != nil || rate != InputSampleRate || !slices.Equal(got, samples) {
						t.Errorf("%d samples of %s from flac %v: got %d at %d Hz: %v", n, name, s, len(got), rate, err)
					}
				}
			})
		}
	}
}

// DecodeFLAC returns an error for bad data and never panics.
func FuzzDecodeFLAC(f *testing.F) {
	for _, samples := range flacSignals(300) {
		f.Add(EncodeFLAC(samples, InputSampleRate))
	}
	paths, _ := filepath.Glob("testdata/*.flac")
	for _, path := range paths {
		if b, err := os.ReadFile(path); err == nil {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if n, _, err := FLACLength(b); err != nil || n > 1<<20 {
			return
		}
		_, _, _ = DecodeFLAC(b)
	})
}

// FuzzFLACFrame passes a frame's checksums, so that damaged frames reach
// the code behind them.
func FuzzFLACFrame(f *testing.F) {
	f.Add(uint16(3), []byte{flacFixed << 1, 0, 0, 0, 0, 0})
	f.Add(uint16(99), []byte{flacLinear << 1, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10})
	f.Add(uint16(64), []byte{flacVerbatim<<1 | 1, 0xff, 0x10})
	f.Fuzz(func(t *testing.T, n uint16, subframe []byte) {
		b := makeFLACFrame(int(n)+1, func(w *flacWriter) {
			for _, v := range subframe {
				w.bits(uint64(v), 8)
			}
		})
		_, _, _ = decodeFLACFrame(nil, b)
	})
}

func FuzzFLACRoundTrip(f *testing.F) {
	for _, samples := range flacSignals(100) {
		f.Add(rawSamples(samples))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		samples := make([]int16, len(raw)/2)
		for i := range samples {
			samples[i] = int16(binary.LittleEndian.Uint16(raw[2*i:]))
		}
		got, _, err := DecodeFLAC(EncodeFLAC(samples, InputSampleRate))
		if err != nil || !slices.Equal(got, samples) {
			t.Errorf("%d samples came back as %d, or changed: %v", len(samples), len(got), err)
		}
	})
}

// benchmarkSpeech is five seconds at the microphone's rate, about the
// length of a transmission.
func benchmarkSpeech() []int16 { return flacSignals(5 * InputSampleRate)["bursts"] }

func BenchmarkEncodeFLAC(b *testing.B) {
	samples := benchmarkSpeech()
	b.ReportAllocs()
	for b.Loop() {
		EncodeFLAC(samples, InputSampleRate)
	}
}

func BenchmarkDecodeFLAC(b *testing.B) {
	data := EncodeFLAC(benchmarkSpeech(), InputSampleRate)
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := DecodeFLAC(data); err != nil {
			b.Fatal(err)
		}
	}
}
