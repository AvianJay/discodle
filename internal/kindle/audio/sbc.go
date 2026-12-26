package audio

import "math"

// SBC is the codec that all Bluetooth headphones can play. It is defined in
// section 12 of the A2DP specification. Here it always splits the sound into
// eight bands and shares the bits among them by loudness. For music it codes
// 48 kHz in joint stereo; telephone mode has a variant of its own, see mSBC.

const (
	bands       = 8
	musicBlocks = 16
	musicFrame  = musicBlocks * bands // samples of each channel in one frame
	// highPool is the number of bits in a block for what the specification
	// calls high quality, 345 kbit/s. Headphones have to be able to do that.
	highPool = 51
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

// Loudness of the bands to the ear, for the rates in use.
var (
	loud16 = [bands]int{-2, 0, 0, 0, 0, 0, 0, 1}
	loud48 = [bands]int{-4, 0, 0, 0, 0, 0, 1, 2}
)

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

// checksum covers the settings in the header and the scale factors behind it.
func checksum(settings, scales []byte) uint8 {
	c := uint8(0x0f)
	for _, b := range settings {
		c = crcTable[c^b]
	}
	for _, b := range scales {
		c = crcTable[c^b]
	}
	return c
}

// filter holds the sound of one channel that its bands still depend on, the
// newest sample first.
type filter [80]float32

// split takes the next eight samples, which lie step apart.
func (x *filter) split(pcm []int16, step int, out *[bands]float32) {
	copy(x[bands:], x[:80-bands])
	for i := range bands {
		x[i] = float32(pcm[(bands-1-i)*step])
	}
	var y [16]float32
	for i := range y {
		y[i] = x[i]*prototype[i] + x[i+16]*prototype[i+16] + x[i+32]*prototype[i+32] +
			x[i+48]*prototype[i+48] + x[i+64]*prototype[i+64]
	}
	for i := range out {
		var s float32
		for k, c := range analysis[i] {
			s += c * y[k]
		}
		out[i] = s
	}
}

// scaleOf is the smallest scale factor that a band with this peak fits into.
func scaleOf(peak float32) (scale uint8) {
	for scale < 15 && peak >= float32(uint32(2)<<scale) {
		scale++
	}
	return scale
}

// allocate shares the bits of a block among the bands of one channel, or of
// two that lie behind each other. Both sides compute it, so it has to follow
// the specification to the letter.
func allocate(scale []uint8, loud *[bands]int, pool int) (bits [2 * bands]uint8) {
	var need [2 * bands]int
	n, top := len(scale), 0
	for i, s := range scale {
		if s == 0 {
			need[i] = -5
		} else if v := int(s) - loud[i%bands]; v > 0 {
			need[i] = v / 2
		} else {
			need[i] = v
		}
		top = max(top, need[i])
	}
	count, slice, level := 0, 0, top+1
	for {
		level--
		count += slice
		slice = 0
		for _, v := range need[:n] {
			if v > level+1 && v < level+16 {
				slice++
			} else if v == level+1 {
				slice += 2
			}
		}
		if count+slice >= pool {
			break
		}
	}
	if count+slice == pool {
		count += slice
		level--
	}
	for i, v := range need[:n] {
		if v >= level+2 {
			bits[i] = uint8(min(v-level, 16))
		}
	}
	// What is left goes to the lowest bands first, there to one channel after
	// the other.
	channels := n / bands
	for k := 0; k < n && count < pool; k++ {
		i := k%channels*bands + k/channels
		if bits[i] >= 2 && bits[i] < 16 {
			bits[i]++
			count++
		} else if need[i] == level+1 && pool > count+1 {
			bits[i] = 2
			count += 2
		}
	}
	for k := 0; k < n && count < pool; k++ {
		if i := k%channels*bands + k/channels; bits[i] < 16 {
			bits[i]++
			count++
		}
	}
	return bits
}

// bitWriter appends numbers of up to 16 bits.
type bitWriter struct {
	b    []byte
	hold uint32
	n    uint8
}

func (w *bitWriter) put(v uint32, bits uint8) {
	w.hold = w.hold<<bits | v
	for w.n += bits; w.n >= 8; {
		w.n -= 8
		w.b = append(w.b, byte(w.hold>>w.n))
	}
}

// end fills the last byte with zeros.
func (w *bitWriter) end() []byte {
	if w.n > 0 {
		w.put(0, 8-w.n)
	}
	return w.b
}

// steps turns the values of one band into numbers of a fixed length.
type steps struct {
	gain, middle float32
	most         int32
	bits         uint8
}

func stepsOf(scale, bits uint8) steps {
	levels := uint32(1)<<bits - 1
	return steps{gain: float32(levels) / 2 / float32(uint32(2)<<scale), middle: float32(levels) / 2, most: int32(levels), bits: bits}
}

func (s *steps) put(w *bitWriter, v float32) {
	if s.bits > 0 {
		w.put(uint32(min(max(int32(v*s.gain+s.middle), 0), s.most)), s.bits)
	}
}

// musicEncoder codes 48 kHz in joint stereo, for headphones.
type musicEncoder struct {
	x    [2]filter
	pool int // bits in a block
}

// size of a frame in bytes.
func (e *musicEncoder) size() int { return 13 + 2*e.pool }

// frame appends 128 samples of both channels, which is 2.7 ms.
func (e *musicEncoder) frame(dst []byte, pcm []int16) []byte {
	_ = pcm[2*musicFrame-1]
	var sub [2][musicBlocks][bands]float32
	var peak, shared [2][bands]float32
	for block := range musicBlocks {
		l, r := &sub[0][block], &sub[1][block]
		e.x[0].split(pcm[2*block*bands:], 2, l)
		e.x[1].split(pcm[2*block*bands+1:], 2, r)
		for i := range bands {
			mid, side := (l[i]+r[i])/2, (l[i]-r[i])/2
			peak[0][i], peak[1][i] = max(peak[0][i], l[i], -l[i]), max(peak[1][i], r[i], -r[i])
			shared[0][i], shared[1][i] = max(shared[0][i], mid, -mid), max(shared[1][i], side, -side)
		}
	}
	var scale [2 * bands]uint8
	var join uint8
	for i := range bands {
		scale[i], scale[bands+i] = scaleOf(peak[0][i]), scaleOf(peak[1][i])
		// Voices are the same in both ears. One channel then holds them, and
		// the other the difference, which is nothing. Never in the last band.
		mid, side := scaleOf(shared[0][i]), scaleOf(shared[1][i])
		if i == bands-1 || mid+side >= scale[i]+scale[bands+i] {
			continue
		}
		scale[i], scale[bands+i] = mid, side
		join |= 0x80 >> i
		for block := range musicBlocks {
			l, r := &sub[0][block][i], &sub[1][block][i]
			*l, *r = (*l+*r)/2, (*l-*r)/2
		}
	}
	// 48 kHz, 16 blocks, joint stereo, by loudness, eight bands.
	at := len(dst)
	dst = append(dst, 0x9c, 0xfd, uint8(e.pool), 0, join)
	for i := 0; i < len(scale); i += 2 {
		dst = append(dst, scale[i]<<4|scale[i+1])
	}
	dst[at+3] = checksum(dst[at+1:at+3], dst[at+4:])
	var by [2 * bands]steps
	for i, n := range allocate(scale[:], &loud48, e.pool) {
		by[i] = stepsOf(scale[i], n)
	}
	w := bitWriter{b: dst}
	for block := range musicBlocks {
		for i := range by {
			by[i].put(&w, sub[i/bands][block][i%bands])
		}
	}
	return w.end()
}
