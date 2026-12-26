package audio

import "errors"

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
)

// msbcChecksum covers the two reserved bytes of the header and the scale factors.
func msbcChecksum(frame []byte) uint8 { return checksum(frame[1:3], frame[4:8]) }

type msbcEncoder struct {
	x   filter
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
		e.x.split(pcm[block*bands:], 1, &sub[block])
		for i, s := range sub[block] {
			peak[i] = max(peak[i], s, -s)
		}
	}
	var scale [bands]uint8
	for i, p := range peak {
		scale[i] = scaleOf(p)
	}
	dst[0], dst[1], dst[2] = 0xad, 0, 0
	for i := 0; i < bands; i += 2 {
		dst[4+i/2] = scale[i]<<4 | scale[i+1]
	}
	dst[3] = msbcChecksum(dst)
	bits := allocate(scale[:], &loud16, msbcPool)
	var by [bands]steps
	for i := range by {
		by[i] = stepsOf(scale[i], bits[i])
	}
	w := bitWriter{b: dst[:8]}
	for block := range msbcBlocks {
		for i := range by {
			by[i].put(&w, sub[block][i])
		}
	}
	clear(dst[len(w.end()):msbcFrame])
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
	if b[0] != 0xad || b[3] != msbcChecksum(b) {
		return errFrame
	}
	var scale [bands]uint8
	for i := 0; i < bands; i += 2 {
		scale[i], scale[i+1] = b[4+i/2]>>4, b[4+i/2]&15
	}
	bits := allocate(scale[:], &loud16, msbcPool)
	at := 64
	for block := range msbcBlocks {
		var s [bands]float32
		for i, n := range bits[:bands] {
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
