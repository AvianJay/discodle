package audio

import (
	"errors"
	"math"
)

// mSBC is the wideband speech codec of the Hands-Free Profile: the Bluetooth
// SBC codec with one fixed setting. A frame holds 120 samples at 16 kHz mono,
// which is 7.5 ms, in 57 bytes. On the air each frame travels in a 60-byte
// packet with a two-byte sequence header in front and one byte of padding.

const (
	msbcSamples = 120
	msbcFrame   = 57
	msbcPacket  = 60
	msbcBlocks  = 15
	msbcPool    = 26
	bands       = 8
)

// prototype is the eight-band filter of the A2DP specification.
var prototype = [80]float32{
	0, 1.56575398e-04, 3.43256425e-04, 5.54620202e-04, 8.23919506e-04, 1.13992507e-03, 1.47640169e-03, 1.78371725e-03,
	2.01182542e-03, 2.10371989e-03, 1.99454554e-03, 1.61656283e-03, 9.02154502e-04, -1.78805361e-04, -1.64973098e-03, -3.49717454e-03,
	5.65949473e-03, 8.02941163e-03, 1.04584443e-02, 1.27472335e-02, 1.46525263e-02, 1.59045603e-02, 1.62208471e-02, 1.53184106e-02,
	1.29371806e-02, 8.85757540e-03, 2.92408442e-03, -4.91578024e-03, -1.46404076e-02, -2.61098752e-02, -3.90751381e-02, -5.31873032e-02,
	6.79989431e-02, 8.29847578e-02, 9.75753918e-02, 1.11196689e-01, 1.23264548e-01, 1.33264415e-01, 1.40753505e-01, 1.45389847e-01,
	1.46955068e-01, 1.45389847e-01, 1.40753505e-01, 1.33264415e-01, 1.23264548e-01, 1.11196689e-01, 9.75753918e-02, 8.29847578e-02,
	-6.79989431e-02, -5.31873032e-02, -3.90751381e-02, -2.61098752e-02, -1.46404076e-02, -4.91578024e-03, 2.92408442e-03, 8.85757540e-03,
	1.29371806e-02, 1.53184106e-02, 1.62208471e-02, 1.59045603e-02, 1.46525263e-02, 1.27472335e-02, 1.04584443e-02, 8.02941163e-03,
	-5.65949473e-03, -3.49717454e-03, -1.64973098e-03, -1.78805361e-04, 9.02154502e-04, 1.61656283e-03, 1.99454554e-03, 2.10371989e-03,
	2.01182542e-03, 1.78371725e-03, 1.47640169e-03, 1.13992507e-03, 8.23919506e-04, 5.54620202e-04, 3.43256425e-04, 1.56575398e-04,
}

var analysis, synthesis = func() (a [bands][16]float32, s [16][bands]float32) {
	for i := range bands {
		for k := range 16 {
			a[i][k] = float32(math.Cos((float64(i) + 0.5) * float64(k-4) * math.Pi / bands))
			s[k][i] = float32(math.Cos((float64(i) + 0.5) * float64(k+4) * math.Pi / bands))
		}
	}
	return a, s
}()

var crcTable = func() (t [256]uint8) {
	for i := range t {
		c := uint8(i)
		for range 8 {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x1d
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// checksum covers the two reserved header bytes and the scale factors.
func checksum(frame []byte) uint8 {
	c := uint8(0x0f)
	for _, b := range [...]byte{frame[1], frame[2], frame[4], frame[5], frame[6], frame[7]} {
		c = crcTable[c^b]
	}
	return c
}

// allocate shares the 26 bits of a block among the bands, by loudness.
func allocate(scale *[bands]uint8) (bits [bands]uint8) {
	offset := [bands]int{-2, 0, 0, 0, 0, 0, 0, 1}
	var need [bands]int
	top := 0
	for i, s := range scale {
		if s == 0 {
			need[i] = -5
		} else if n := int(s) - offset[i]; n > 0 {
			need[i] = n / 2
		} else {
			need[i] = n
		}
		top = max(top, need[i])
	}
	count, slice, level := 0, 0, top+1
	for {
		level--
		count += slice
		slice = 0
		for _, n := range need {
			if n > level+1 && n < level+16 {
				slice++
			} else if n == level+1 {
				slice += 2
			}
		}
		if count+slice >= msbcPool {
			break
		}
	}
	if count+slice == msbcPool {
		count += slice
		level--
	}
	for i, n := range need {
		if n >= level+2 {
			bits[i] = uint8(min(n-level, 16))
		}
	}
	for i := 0; i < bands && count < msbcPool; i++ {
		if bits[i] >= 2 && bits[i] < 16 {
			bits[i]++
			count++
		} else if need[i] == level+1 && msbcPool > count+1 {
			bits[i] = 2
			count += 2
		}
	}
	for i := 0; i < bands && count < msbcPool; i++ {
		if bits[i] < 16 {
			bits[i]++
			count++
		}
	}
	return bits
}

type msbcEncoder struct {
	x   [80]float32 // newest sample first
	seq uint8
}

// packet codes 120 samples into one 60-byte packet, ready for the air.
func (e *msbcEncoder) packet(dst []byte, pcm []int16) {
	_ = dst[msbcPacket-1]
	_ = pcm[msbcSamples-1]
	// The header carries a two-bit counter, each bit doubled, so that the
	// other side finds the frames in the stream and notices lost ones.
	dst[0], dst[1] = 0x01, [4]byte{0x08, 0x38, 0xc8, 0xf8}[e.seq&3]
	e.seq++
	e.frame(dst[2:2+msbcFrame], pcm)
	dst[59] = 0
}

func (e *msbcEncoder) frame(dst []byte, pcm []int16) {
	var sub [msbcBlocks][bands]float32
	var peak [bands]float32
	for block := range msbcBlocks {
		copy(e.x[bands:], e.x[:80-bands])
		for i := range bands {
			e.x[i] = float32(pcm[block*bands+7-i])
		}
		var y [16]float32
		for i := range y {
			y[i] = e.x[i]*prototype[i] + e.x[i+16]*prototype[i+16] + e.x[i+32]*prototype[i+32] +
				e.x[i+48]*prototype[i+48] + e.x[i+64]*prototype[i+64]
		}
		for i := range bands {
			var s float32
			for k, c := range analysis[i] {
				s += c * y[k]
			}
			sub[block][i] = s
			peak[i] = max(peak[i], s, -s)
		}
	}
	var scale [bands]uint8
	for i, p := range peak {
		for scale[i] < 15 && p >= float32(uint32(2)<<scale[i]) {
			scale[i]++
		}
	}
	clear(dst[:msbcFrame])
	dst[0] = 0xad
	for i := 0; i < bands; i += 2 {
		dst[4+i/2] = scale[i]<<4 | scale[i+1]
	}
	dst[3] = checksum(dst)
	bits := allocate(&scale)
	at := 64
	for block := range msbcBlocks {
		for i, n := range bits {
			if n == 0 {
				continue
			}
			levels := float32(uint32(1)<<n - 1)
			q := int32((sub[block][i]/float32(uint32(2)<<scale[i]) + 1) * levels / 2)
			q = min(max(q, 0), int32(levels))
			for b := int(n) - 1; b >= 0; b-- {
				if q>>b&1 != 0 {
					dst[at>>3] |= 0x80 >> (at & 7)
				}
				at++
			}
		}
	}
}

type msbcDecoder struct {
	v    [160]float32
	head int
	buf  []byte // bytes that do not yet make a frame
	last [msbcSamples]int16
	lost int
}

var errFrame = errors.New("audio: damaged mSBC frame")

// feed takes a packet from the air and calls out for every 7.5 ms of sound.
// Packets are not aligned with frames on every chip, so the frames are found
// by their sync byte and checksum. A frame that is damaged is replaced by a
// fading repetition of the last good one.
func (d *msbcDecoder) feed(packet []byte, out func([]int16)) {
	d.buf = append(d.buf, packet...)
	for len(d.buf) >= msbcPacket {
		b := d.buf
		var pcm [msbcSamples]int16
		switch {
		case b[0] == 0x01 && b[2] == 0xad && d.frame(b[2:2+msbcFrame], &pcm) == nil:
			d.last, d.lost = pcm, 0
			d.buf = b[msbcPacket:]
		default:
			// Out of step, or lost on the air. Look for the next frame first.
			skip := 0
			for i := 1; i+2 < len(b); i++ {
				if b[i] == 0x01 && b[i+1]&0x0f == 0x08 && b[i+2] == 0xad {
					skip = i
					break
				}
			}
			if skip == 0 {
				skip = msbcPacket
			}
			d.buf = b[skip:]
			if skip < msbcPacket {
				continue
			}
			pcm = d.conceal()
		}
		out(pcm[:])
	}
	if len(d.buf) == 0 {
		d.buf = d.buf[:0:0]
	}
}

func (d *msbcDecoder) conceal() (pcm [msbcSamples]int16) {
	d.lost++
	if d.lost > 6 {
		return pcm
	}
	for i, v := range d.last {
		pcm[i] = int16(int32(v) * int32(7-d.lost) / 8)
	}
	return pcm
}

func (d *msbcDecoder) frame(b []byte, pcm *[msbcSamples]int16) error {
	if b[0] != 0xad || b[3] != checksum(b) {
		return errFrame
	}
	var scale [bands]uint8
	for i := 0; i < bands; i += 2 {
		scale[i], scale[i+1] = b[4+i/2]>>4, b[4+i/2]&15
	}
	bits := allocate(&scale)
	at := 64
	for block := range msbcBlocks {
		var s [bands]float32
		for i, n := range bits {
			if n == 0 {
				continue
			}
			var q uint32
			for range n {
				q = q<<1 | uint32(b[at>>3]>>(7-at&7)&1)
				at++
			}
			levels := float32(uint32(1)<<n - 1)
			s[i] = float32(uint32(2)<<scale[i]) * (float32(2*q+1)/levels - 1)
		}
		// v is a ring of ten 16-value vectors, the newest at head.
		d.head = (d.head + 144) % 160
		for k := range 16 {
			var sum float32
			for i, c := range synthesis[k] {
				sum += c * s[i]
			}
			d.v[d.head+k] = sum
		}
		for j := range bands {
			var sum float32
			for i := range 5 {
				sum += d.v[(d.head+i*32+j)%160]*prototype[i*16+j] + d.v[(d.head+i*32+24+j)%160]*prototype[i*16+8+j]
			}
			sum *= -bands
			pcm[block*bands+j] = int16(min(max(sum, -32768), 32767))
		}
	}
	return nil
}
