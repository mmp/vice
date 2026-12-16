// platform/audio/flac.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package audio

import (
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
)

// This file encodes and decodes FLAC, a lossless format that stores speech
// in about half of the space that the samples take. RFC 9639 specifies it,
// and the section numbers in the comments are the RFC's. vice's audio has
// one channel of 16-bit samples, and the code handles only that.
//
// A FLAC file is a header and a sequence of frames, each with a block of
// consecutive samples. A frame holds a prediction of each sample from the
// ones before it, and the residuals, which are the differences between the
// samples and the predictions. The better the prediction, the smaller the
// residuals. They are stored with a Rice code, in which a small number takes
// few bits. The code has a parameter that should match the size of the
// residuals, so a frame divides them into partitions, each with its own.

const (
	flacMagic          = "fLaC"
	flacStreamInfoSize = 34
	flacBitsPerSample  = 16
)

// The ways to store the samples of a frame, as a subframe header gives them
// (9.2.1). The order of a predictor is how many earlier samples it uses.
// The header of a fixed predictor is flacFixed plus its order, and that of a
// linear one is flacLinear plus its order less one.
const (
	flacConstant = 0  // all of the samples are the same
	flacVerbatim = 1  // no prediction: the samples themselves
	flacFixed    = 8  // one of the flacFixedCoefficients
	flacLinear   = 32 // coefficients that the frame gives
)

// flacFixedCoefficients are the fixed predictors by order (9.2.5). The
// prediction is the sum of the coefficients times the preceding samples,
// the most recent sample first.
var flacFixedCoefficients = [][]int64{{}, {1}, {2, -1}, {3, -3, 1}, {4, -6, 4, -1}}

// The Rice codes. A partition's parameter takes 4 bits, or 5 in the second
// coding method. The largest value of either says that the partition stores
// its residuals as plain numbers.
const (
	flacRiceParameterBits = 4
	flacMaxRiceParameter  = 14
)

var errFLACTruncated = errors.New("FLAC data ends too early")

///////////////////////////////////////////////////////////////////////////
// Header

// flacHeader is what the decoder uses of a file's STREAMINFO (8.2).
type flacHeader struct {
	sampleRate int
	samples    int // 0 if the file does not say
	md5        [md5.Size]byte
}

// readFLACHeader returns the header of a FLAC file and the frames after it.
func readFLACHeader(b []byte) (flacHeader, []byte, error) {
	b, ok := bytes.CutPrefix(b, []byte(flacMagic))
	if !ok {
		return flacHeader{}, nil, errors.New("not a FLAC file")
	}

	var h flacHeader
	for first := true; ; first = false {
		if len(b) < 4 {
			return h, nil, errFLACTruncated
		}
		last, kind := b[0]&0x80 != 0, b[0]&0x7f
		size := int(b[1])<<16 | int(b[2])<<8 | int(b[3])
		if len(b) < 4+size {
			return h, nil, errFLACTruncated
		}
		block := b[4 : 4+size]
		b = b[4+size:]

		if first {
			if kind != 0 || size != flacStreamInfoSize {
				return h, nil, errors.New("FLAC file does not start with a STREAMINFO block")
			}
			// 20 bits of sample rate, 3 of channels less one, 5 of bits per
			// sample less one, and 36 of samples
			v := binary.BigEndian.Uint64(block[10:])
			h.sampleRate = int(v >> 44)
			h.samples = int(v & (1<<36 - 1))
			copy(h.md5[:], block[18:])
			channels, depth := int(v>>41&7)+1, int(v>>36&31)+1
			if channels != 1 || depth != flacBitsPerSample {
				return h, nil, fmt.Errorf("FLAC file has %d channels of %d-bit samples, not 1 channel of %d-bit samples",
					channels, depth, flacBitsPerSample)
			}
			if h.sampleRate == 0 {
				return h, nil, errors.New("FLAC file has no sample rate")
			}
		}
		if last {
			return h, b, nil
		}
	}
}

// FLACLength returns the number of samples in a FLAC file and their rate,
// as the file's header gives them, without decoding the file. The number is
// 0 if the header does not give it. DecodeFLAC never returns more samples
// than a header gives.
func FLACLength(b []byte) (samples, sampleRate int, err error) {
	h, _, err := readFLACHeader(b)
	return h.samples, h.sampleRate, err
}

///////////////////////////////////////////////////////////////////////////
// Decoder

// DecodeFLAC returns the samples of a FLAC file with one channel of 16-bit
// samples, and their rate. It returns an error if the file is damaged.
func DecodeFLAC(b []byte) (samples []int16, sampleRate int, err error) {
	h, frames, err := readFLACHeader(b)
	if err != nil {
		return nil, 0, err
	}

	// A damaged header can ask for far more samples than there are.
	samples = make([]int16, 0, min(h.samples, 16*len(b)))
	for len(frames) > 0 {
		var n int
		if samples, n, err = decodeFLACFrame(samples, frames); err != nil {
			return nil, 0, err
		}
		frames = frames[n:]
		if h.samples != 0 && len(samples) > h.samples {
			return nil, 0, fmt.Errorf("FLAC file has more than the %d samples that its header gives", h.samples)
		}
	}
	if h.samples != 0 && len(samples) != h.samples {
		return nil, 0, fmt.Errorf("FLAC file has %d samples, but its header gives %d", len(samples), h.samples)
	}
	// All zeros means that the encoder did not set the checksum.
	if h.md5 != [md5.Size]byte{} && h.md5 != flacMD5(samples) {
		return nil, 0, errors.New("FLAC samples do not match their checksum")
	}
	return samples, h.sampleRate, nil
}

// decodeFLACFrame decodes the frame at the start of b, appends its samples
// to samples, and returns them and the size of the frame.
func decodeFLACFrame(samples []int16, b []byte) ([]int16, int, error) {
	r := &flacReader{b: b}
	blockSize, err := r.frameHeader()
	if err != nil {
		return nil, 0, err
	}
	block := make([]int64, blockSize)
	if err := r.subframe(block); err != nil {
		return nil, 0, err
	}

	r.pos = (r.pos + 7) &^ 7
	end := r.pos / 8
	if crc := r.bits(16); r.truncated {
		return nil, 0, errFLACTruncated
	} else if uint16(crc) != flacCRC16(b[:end]) {
		return nil, 0, errors.New("FLAC frame does not match its checksum")
	}
	for _, s := range block {
		if s != int64(int16(s)) {
			return nil, 0, errors.New("FLAC sample does not fit in 16 bits")
		}
		samples = append(samples, int16(s))
	}
	return samples, end + 2, nil
}

// flacReader reads numbers of any number of bits. A read past the end of
// the data gives 0 and sets truncated.
type flacReader struct {
	b         []byte
	pos       int // in bits
	truncated bool
}

// window returns the next bits of the data, at least 57 of them, from the
// most significant bit down. Zeros follow the end of the data.
func (r *flacReader) window() uint64 {
	var next [8]byte
	if i := r.pos / 8; i < len(r.b) {
		copy(next[:], r.b[i:])
	}
	return binary.BigEndian.Uint64(next[:]) << (r.pos % 8)
}

// bits reads an unsigned number of n bits, at most 57.
func (r *flacReader) bits(n int) uint64 {
	if r.pos+n > 8*len(r.b) {
		r.truncated = true
		return 0
	}
	v := r.window() >> (64 - n)
	r.pos += n
	return v
}

// signed reads a two's complement number of n bits.
func (r *flacReader) signed(n int) int64 {
	return int64(r.bits(n)<<(64-n)) >> (64 - n)
}

// unary reads a number that is stored as that many zero bits and a one.
func (r *flacReader) unary() int {
	n := 0
	for {
		if r.pos >= 8*len(r.b) {
			r.truncated = true
			return 0
		}
		available := min(64-r.pos%8, 8*len(r.b)-r.pos)
		if zeros := bits.LeadingZeros64(r.window()); zeros < available {
			r.pos += zeros + 1
			return n + zeros
		}
		r.pos += available
		n += available
	}
}

// frameHeader reads a frame's header (9.1) and returns the number of
// samples in the frame.
func (r *flacReader) frameHeader() (int, error) {
	const syncCode = 0x3ffe
	if r.bits(14) != syncCode || r.bits(1) != 0 {
		if r.truncated {
			return 0, errFLACTruncated
		}
		return 0, errors.New("FLAC frame does not start where the one before it ends")
	}
	r.bits(1) // whether the frames may differ in size
	blockSizeCode, sampleRateCode := r.bits(4), r.bits(4)
	channels, depthCode, reserved := r.bits(4), r.bits(3), r.bits(1)

	// The number of the frame or of its first sample. The number of leading
	// ones gives the number of bytes, as in UTF-8.
	first := byte(r.bits(8))
	r.bits(8 * max(0, bits.LeadingZeros8(^first)-1))

	var blockSize int
	switch {
	case blockSizeCode == 1:
		blockSize = 192
	case blockSizeCode >= 2 && blockSizeCode <= 5:
		blockSize = 144 << blockSizeCode
	case blockSizeCode == 6:
		blockSize = int(r.bits(8)) + 1
	case blockSizeCode == 7:
		blockSize = int(r.bits(16)) + 1
	case blockSizeCode >= 8:
		blockSize = 1 << blockSizeCode
	}
	// The file's header has the sample rate already.
	switch sampleRateCode {
	case 12:
		r.bits(8)
	case 13, 14:
		r.bits(16)
	}

	end := r.pos / 8
	crc := r.bits(8)
	const depth16 = 4
	switch {
	case r.truncated:
		return 0, errFLACTruncated
	case byte(crc) != flacCRC8(r.b[:end]):
		return 0, errors.New("FLAC frame header does not match its checksum")
	case blockSize == 0 || reserved != 0:
		return 0, errors.New("FLAC frame header uses a reserved value")
	case channels != 0 || depthCode != 0 && depthCode != depth16:
		return 0, errors.New("FLAC frame is not one channel of 16-bit samples")
	}
	return blockSize, nil
}

// subframe reads the samples of a frame into block (9.2).
func (r *flacReader) subframe(block []int64) error {
	if r.bits(1) != 0 {
		return errors.New("FLAC subframe uses a reserved value")
	}
	kind := int(r.bits(6))

	// If the low bits of all of the samples are zeros, the frame leaves
	// them out.
	wasted := 0
	if r.bits(1) == 1 {
		wasted = r.unary() + 1
	}
	depth := flacBitsPerSample - wasted
	if depth <= 0 {
		return errors.New("FLAC subframe has no bits in its samples")
	}

	switch {
	case kind == flacConstant:
		s := r.signed(depth)
		for i := range block {
			block[i] = s
		}

	case kind == flacVerbatim:
		for i := range block {
			block[i] = r.signed(depth)
		}

	case kind >= flacFixed && kind < flacFixed+len(flacFixedCoefficients):
		order := kind - flacFixed
		if err := r.firstSamples(block, order, depth); err != nil {
			return err
		}
		if err := r.residuals(block, order); err != nil {
			return err
		}
		restoreFLACSamples(block, flacFixedCoefficients[order], 0)

	case kind >= flacLinear:
		order := kind - flacLinear + 1
		if err := r.firstSamples(block, order, depth); err != nil {
			return err
		}
		precision, shift := int(r.bits(4))+1, int(r.signed(5))
		if precision == 16 || shift < 0 {
			return errors.New("FLAC predictor uses a reserved value")
		}
		coefficients := make([]int64, order)
		for i := range coefficients {
			coefficients[i] = r.signed(precision)
		}
		if err := r.residuals(block, order); err != nil {
			return err
		}
		restoreFLACSamples(block, coefficients, shift)

	default:
		return errors.New("FLAC subframe uses a reserved value")
	}

	if r.truncated {
		return errFLACTruncated
	}
	for i := range block {
		block[i] <<= wasted
	}
	return nil
}

// firstSamples reads the first samples of a block, which have too few
// samples before them for a predictor of the given order.
func (r *flacReader) firstSamples(block []int64, order, depth int) error {
	if order > len(block) {
		return errors.New("FLAC predictor uses more samples than its frame has")
	}
	for i := range order {
		block[i] = r.signed(depth)
	}
	return nil
}

// residuals reads the residuals of the samples after the first ones into
// their places in block (9.2.7).
func (r *flacReader) residuals(block []int64, order int) error {
	parameterBits := flacRiceParameterBits
	switch r.bits(2) {
	case 0:
	case 1:
		parameterBits = 5
	default:
		return errors.New("FLAC residuals use a reserved value")
	}

	partitions := 1 << r.bits(4)
	size := len(block) / partitions
	if size*partitions != len(block) || size < order {
		return errors.New("FLAC frame does not divide into its partitions")
	}
	for p := range partitions {
		partition := block[p*size : (p+1)*size]
		if p == 0 {
			partition = partition[order:]
		}

		parameter := int(r.bits(parameterBits))
		if parameter == 1<<parameterBits-1 {
			depth := int(r.bits(5))
			for i := range partition {
				partition[i] = r.signed(depth)
			}
		} else {
			for i := range partition {
				u := uint64(r.unary())<<parameter | r.bits(parameter)
				partition[i] = int64(u>>1) ^ -int64(u&1)
			}
		}
		if r.truncated {
			return errFLACTruncated
		}
	}
	return nil
}

// restoreFLACSamples turns the residuals in block into samples: it adds to
// each the prediction from the samples before it. The prediction is the sum
// of the coefficients times those samples, shifted right by shift.
func restoreFLACSamples(block []int64, coefficients []int64, shift int) {
	for i := len(coefficients); i < len(block); i++ {
		var sum int64
		for j, c := range coefficients {
			sum += c * block[i-1-j]
		}
		// The samples of a valid file have 16 bits. Wrapping to 32 keeps
		// the sums for a damaged one from overflowing.
		block[i] = int64(int32(block[i] + sum>>shift))
	}
}

///////////////////////////////////////////////////////////////////////////
// Encoder

const (
	// flacBlockSize is how many samples the encoder puts in a frame. On
	// 59,670 recordings of transmissions, the files took 49.9% of the space of
	// the samples, against 50.2% with 512 and 50.1% with 2048.
	flacBlockSize = 1024

	// flacMaxPartitionOrder is the base-2 logarithm of the most partitions
	// that the encoder divides a frame into.
	flacMaxPartitionOrder = 6
)

// EncodeFLAC returns a FLAC file of one channel of samples at the given
// rate, which must be between 1 and 1,048,575 Hz.
func EncodeFLAC(samples []int16, sampleRate int) []byte {
	b := []byte(flacMagic)
	const last = 0x80 // the only metadata block
	b = append(b, last, 0, 0, flacStreamInfoSize)
	b = binary.BigEndian.AppendUint16(b, flacBlockSize) // the smallest block, not counting the last
	b = binary.BigEndian.AppendUint16(b, flacBlockSize) // the largest
	b = append(b, 0, 0, 0, 0, 0, 0)                     // the smallest and the largest frame: unknown
	b = binary.BigEndian.AppendUint64(b,
		uint64(sampleRate)<<44|(flacBitsPerSample-1)<<36|uint64(len(samples)))
	sum := flacMD5(samples)
	b = append(b, sum[:]...)

	for i := 0; i*flacBlockSize < len(samples); i++ {
		b = appendFLACFrame(b, i, samples[i*flacBlockSize:min((i+1)*flacBlockSize, len(samples))])
	}
	return b
}

// appendFLACFrame appends the frame with the given number and samples to b.
func appendFLACFrame(b []byte, number int, samples []int16) []byte {
	start := len(b)
	w := &flacWriter{b: b}
	w.bits(0xfff8, 16) // the sync code, and frames of the same size
	w.bits(7, 4)       // the number of samples is after the frame number
	w.bits(0, 4)       // the sample rate is in the file's header
	w.bits(0, 4)       // one channel
	w.bits(4, 3)       // 16-bit samples
	w.bits(0, 1)
	w.frameNumber(number)
	w.bits(uint64(len(samples)-1), 16)
	w.bits(uint64(flacCRC8(w.b[start:])), 8)

	w.subframe(samples)
	w.align()
	return binary.BigEndian.AppendUint16(w.b, flacCRC16(w.b[start:]))
}

// flacWriter appends numbers of any number of bits to b.
type flacWriter struct {
	b       []byte
	partial uint64 // the bits that do not fill a byte yet, in its low bits
	n       int    // how many there are
}

// bits writes the low n bits of v, at most 56. The others must be 0.
func (w *flacWriter) bits(v uint64, n int) {
	w.partial = w.partial<<n | v
	for w.n += n; w.n >= 8; w.n -= 8 {
		w.b = append(w.b, byte(w.partial>>(w.n-8)))
	}
	w.partial &= 1<<w.n - 1
}

// signed writes v as a two's complement number of n bits.
func (w *flacWriter) signed(v int64, n int) {
	w.bits(uint64(v)&(1<<n-1), n)
}

// rice writes a number with a Rice code: what is left of it without its low
// bits, as that many zero bits and a one, and then the low bits.
func (w *flacWriter) rice(u uint64, parameter int) {
	for q := u >> parameter; q > 0; {
		n := min(q, 32)
		w.bits(0, int(n))
		q -= n
	}
	w.bits(1<<parameter|u&(1<<parameter-1), parameter+1)
}

// align fills the last byte with zeros.
func (w *flacWriter) align() {
	w.bits(0, (8-w.n)%8)
}

// frameNumber writes a frame's number in the form of UTF-8, which the format
// extends to 36 bits.
func (w *flacWriter) frameNumber(v int) {
	if v < 0x80 {
		w.bits(uint64(v), 8)
		return
	}
	// With n bytes, the first has room for 7-n bits and each other for 6.
	n := 2
	for v>>(6*(n-1)+7-n) > 0 {
		n++
	}
	w.bits(uint64(0xff00>>n&0xff|v>>(6*(n-1))), 8)
	for i := n - 2; i >= 0; i-- {
		w.bits(uint64(0x80|v>>(6*i)&0x3f), 8)
	}
}

// subframe writes the samples of a frame in the form that takes the fewest
// bits: one value for all of them, the fixed predictor with the smallest
// residuals, or the samples themselves.
func (w *flacWriter) subframe(samples []int16) {
	header := func(kind int) { w.bits(uint64(kind)<<1, 8) }

	block := make([]int64, len(samples))
	constant := true
	for i, s := range samples {
		block[i] = int64(s)
		constant = constant && s == samples[0]
	}
	if constant {
		header(flacConstant)
		w.signed(block[0], flacBitsPerSample)
		return
	}

	order, residuals := bestFLACPredictor(block)
	rc := bestFLACRiceCode(residuals, len(block), order)
	if order*flacBitsPerSample+rc.bits >= len(block)*flacBitsPerSample {
		header(flacVerbatim)
		for _, s := range block {
			w.signed(s, flacBitsPerSample)
		}
		return
	}

	header(flacFixed + order)
	for _, s := range block[:order] {
		w.signed(s, flacBitsPerSample)
	}
	w.bits(0, 2) // the first coding method
	w.bits(uint64(bits.TrailingZeros(uint(len(rc.parameters)))), 4)
	size := len(block) / len(rc.parameters)
	for p, parameter := range rc.parameters {
		w.bits(uint64(parameter), flacRiceParameterBits)
		for _, u := range residuals[max(0, p*size-order) : (p+1)*size-order] {
			w.rice(u, parameter)
		}
	}
}

// bestFLACPredictor returns the order of the fixed predictor with the
// smallest residuals for the samples in block, and those residuals as the
// Rice code takes them, with the sign in the low bit.
func bestFLACPredictor(block []int64) (int, []uint64) {
	var best []uint64
	var bestSum uint64
	bestOrder := -1
	for order, coefficients := range flacFixedCoefficients {
		if order >= len(block) {
			break
		}
		residuals := make([]uint64, 0, len(block))
		var sum uint64
		for i := order; i < len(block); i++ {
			v := block[i]
			for j, c := range coefficients {
				v -= c * block[i-1-j]
			}
			u := uint64(v<<1 ^ v>>63)
			residuals = append(residuals, u)
			sum += u
		}
		if bestOrder == -1 || sum < bestSum {
			bestOrder, best, bestSum = order, residuals, sum
		}
	}
	return bestOrder, best
}

// flacRiceCode is a division of a frame's residuals into partitions of the
// same size, by the Rice parameter of each, and the number of bits that the
// residuals take with it.
type flacRiceCode struct {
	parameters []int
	bits       int
}

// bestFLACRiceCode returns the Rice code that takes the fewest bits for the
// residuals of a block with blockSize samples and a predictor of the given
// order.
func bestFLACRiceCode(residuals []uint64, blockSize, order int) flacRiceCode {
	partitionOrder := min(flacMaxPartitionOrder, bits.TrailingZeros(uint(blockSize)))
	for blockSize>>partitionOrder <= order && partitionOrder > 0 {
		partitionOrder--
	}

	// The bits that each partition takes with each parameter, for the most
	// partitions. Two neighbors together make a partition of the next larger
	// size, which takes the sum of their bits.
	costs := make([][flacMaxRiceParameter + 1]int, 1<<partitionOrder)
	size := blockSize >> partitionOrder
	for i, u := range residuals {
		cost := &costs[(i+order)/size]
		for parameter := range cost {
			cost[parameter] += int(u>>parameter) + 1 + parameter
		}
	}

	var best flacRiceCode
	for {
		rc := flacRiceCode{parameters: make([]int, len(costs))}
		for p, cost := range costs {
			for parameter, n := range cost {
				if n < cost[rc.parameters[p]] {
					rc.parameters[p] = parameter
				}
			}
			rc.bits += flacRiceParameterBits + cost[rc.parameters[p]]
		}
		if best.parameters == nil || rc.bits < best.bits {
			best = rc
		}

		if len(costs) == 1 {
			return best
		}
		for p := range len(costs) / 2 {
			for parameter := range costs[p] {
				costs[p][parameter] = costs[2*p][parameter] + costs[2*p+1][parameter]
			}
		}
		costs = costs[:len(costs)/2]
	}
}

///////////////////////////////////////////////////////////////////////////
// Checksums

// flacMD5 returns the checksum of the samples that a file's header has.
func flacMD5(samples []int16) [md5.Size]byte {
	b := make([]byte, 0, 2*len(samples))
	for _, s := range samples {
		b = binary.LittleEndian.AppendUint16(b, uint16(s))
	}
	return md5.Sum(b)
}

// flacCRC8 returns the checksum of a frame's header (9.1.8).
func flacCRC8(b []byte) uint8 {
	var crc uint8
	for _, v := range b {
		crc ^= v
		for range 8 {
			if crc&0x80 != 0 {
				crc = crc<<1 ^ 0x07
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// flacCRC16Table has the checksum of each byte.
var flacCRC16Table = func() (table [256]uint16) {
	for i := range table {
		crc := uint16(i) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x8005
			} else {
				crc <<= 1
			}
		}
		table[i] = crc
	}
	return table
}()

// flacCRC16 returns the checksum of a frame (9.3).
func flacCRC16(b []byte) uint16 {
	var crc uint16
	for _, v := range b {
		crc = crc<<8 ^ flacCRC16Table[byte(crc>>8)^v]
	}
	return crc
}
