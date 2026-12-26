package audio

import (
	"math"
	"testing"
)

// earphones decode music by the book, in both channels.
type earphones struct {
	v [2][160]float64
}

func (e *earphones) decode(t *testing.T, b []byte) (out []int16) {
	t.Helper()
	if b[0] != 0x9c || b[1] != 0xfd || b[3] != checksum(b[1:3], b[4:13]) {
		t.Fatalf("header % x", b[:13])
	}
	pool, join := int(b[2]), b[4]
	at := 5 * 8
	next := func(n int) (v uint32) {
		for range n {
			v = v<<1 | uint32(b[at>>3]>>(7-at&7)&1)
			at++
		}
		return v
	}
	var scale [2 * bands]uint8
	for i := range scale {
		scale[i] = uint8(next(4))
	}
	bits := allocate(scale[:], &loud48, pool)
	sum := 0
	for _, n := range bits {
		sum += int(n)
	}
	if sum != pool || 13+2*pool != len(b) || join&1 != 0 {
		t.Fatalf("%d of %d bits shared, %d bytes, join %08b", sum, pool, len(b), join)
	}
	out = make([]int16, 2*musicFrame)
	for block := range musicBlocks {
		var s [2][bands]float64
		for i, n := range bits {
			if n > 0 {
				levels := math.Exp2(float64(n)) - 1
				s[i/bands][i%bands] = math.Exp2(float64(scale[i])+1) * ((2*float64(next(int(n)))+1)/levels - 1)
			}
		}
		for i := range bands {
			if join&(0x80>>i) != 0 {
				s[0][i], s[1][i] = s[0][i]+s[1][i], s[0][i]-s[1][i]
			}
		}
		for c := range 2 {
			v := &e.v[c]
			copy(v[16:], v[:144])
			for k := range 16 {
				v[k] = 0
				for i := range bands {
					v[k] += math.Cos((float64(i)+0.5)*float64(k+4)*math.Pi/bands) * s[c][i]
				}
			}
			for j := range bands {
				var x float64
				for i := range 5 {
					x += v[i*32+j]*float64(prototype[i*16+j]) + v[i*32+24+j]*float64(prototype[i*16+8+j])
				}
				out[2*(block*bands+j)+c] = int16(min(max(-bands*x, -32768), 32767))
			}
		}
	}
	return out
}

func channel(pcm []int16, c int) (out []int16) {
	for i := c; i < len(pcm); i += 2 {
		out = append(out, pcm[i])
	}
	return out
}

func TestMusicRoundTrip(t *testing.T) {
	const n = 48000 / musicFrame * musicFrame
	voice, other := make([]float64, n), make([]float64, n)
	for i := range n {
		at := float64(i) / 48000
		voice[i] = (6000*math.Sin(2*math.Pi*220*at) + 3000*math.Sin(2*math.Pi*1330*at+1) + 900*math.Sin(2*math.Pi*6100*at+2)) * (0.6 + 0.4*math.Sin(2*math.Pi*3*at))
		other[i] = 5000*math.Sin(2*math.Pi*440*at) + 2000*math.Sin(2*math.Pi*2500*at)
	}
	for name, tc := range map[string]struct {
		left, right func(i int) float64
		least       float64 // decibels
	}{
		"a voice in both ears": {func(i int) float64 { return voice[i] }, func(i int) float64 { return voice[i] }, 45},
		"two that differ":      {func(i int) float64 { return voice[i] }, func(i int) float64 { return other[i] }, 25},
		"one ear":              {func(i int) float64 { return 0 }, func(i int) float64 { return other[i] }, 45},
	} {
		in := make([]int16, 2*n)
		for i := range n {
			in[2*i], in[2*i+1] = int16(tc.left(i)), int16(tc.right(i))
		}
		enc, dec := musicEncoder{pool: highPool}, earphones{}
		var out []int16
		for i := 0; i < len(in); i += 2 * musicFrame {
			frame := enc.frame(nil, in[i:])
			if len(frame) != enc.size() || len(frame) != 115 {
				t.Fatalf("%s: a frame of %d bytes", name, len(frame))
			}
			out = append(out, dec.decode(t, frame)...)
		}
		for c := range 2 {
			ear := channel(in, c)
			loud := 0
			for _, v := range ear {
				loud = max(loud, int(v))
			}
			if loud == 0 {
				for i, v := range channel(out, c) {
					if v < -2 || v > 2 {
						t.Fatalf("%s: %d in the silent ear at %d", name, v, i)
					}
				}
				continue
			}
			if q, delay := snr(ear, channel(out, c)); q < tc.least || delay != 73 {
				t.Errorf("%s, ear %d: %.1f dB after %d samples", name, c, q, delay)
			}
		}
	}
}

// Headphones may accept less than what sounds best, and voices may be as loud
// as a number can be.
func TestMusicExtremes(t *testing.T) {
	in := make([]int16, 2*musicFrame)
	for pool := fairPool; pool <= highPool; pool++ {
		enc, dec := musicEncoder{pool: pool}, earphones{}
		for round := range 6 {
			for i := range in {
				switch round {
				case 0, 1:
					in[i] = 0
				case 2, 3:
					in[i] = []int16{-32768, 32767}[i/16%2]
				default:
					in[i] = int16((i*7919 + round*104729) % 65536)
				}
			}
			out := dec.decode(t, enc.frame(nil, in))
			if round < 2 {
				for _, v := range out {
					if v != 0 {
						t.Fatalf("pool %d: silence sounds like %v", pool, out[:8])
					}
				}
			}
		}
	}
}

func BenchmarkMusic(b *testing.B) {
	in := make([]int16, 2*musicFrame)
	for i := range in {
		in[i] = int16(8000 * math.Sin(float64(i)/20))
	}
	enc := musicEncoder{pool: highPool}
	buf := make([]byte, 0, 200)
	for b.Loop() {
		enc.frame(buf, in)
	}
}
