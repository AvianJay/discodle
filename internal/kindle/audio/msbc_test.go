package audio

import (
	"math"
	"testing"
)

func speechLike(n int) []int16 {
	pcm := make([]int16, n)
	for i := range pcm {
		t := float64(i) / 16000
		v := 6000*math.Sin(2*math.Pi*220*t) + 3000*math.Sin(2*math.Pi*1330*t+1) + 1200*math.Sin(2*math.Pi*4100*t+2)
		pcm[i] = int16(v * (0.6 + 0.4*math.Sin(2*math.Pi*3*t)))
	}
	return pcm
}

// snr finds the delay of the codec and the quality at that delay.
func snr(in, out []int16) (best float64, delay int) {
	best = -100
	for d := range 200 {
		var signal, noise float64
		for i := 400; i+d < len(out) && i < len(in); i++ {
			e := float64(out[i+d]) - float64(in[i])
			signal += float64(in[i]) * float64(in[i])
			noise += e * e
		}
		if q := 10 * math.Log10(signal/(noise+1)); q > best {
			best, delay = q, d
		}
	}
	return best, delay
}

func TestMSBCRoundTrip(t *testing.T) {
	in := speechLike(16000)
	var enc msbcEncoder
	var dec msbcDecoder
	var out []int16
	var stream []byte
	for i := 0; i+msbcSamples <= len(in); i += msbcSamples {
		var p [msbcPacket]byte
		enc.packet(p[:], in[i:])
		stream = append(stream, p[:]...)
	}
	// Deliver in pieces that never line up with the frames.
	for i := 0; i < len(stream); i += 48 {
		dec.feed(stream[i:min(i+48, len(stream))], func(pcm []int16) { out = append(out, pcm...) })
	}
	if len(out) != len(in)/msbcSamples*msbcSamples {
		t.Fatalf("%d samples in, %d out", len(in), len(out))
	}
	q, delay := snr(in, out)
	t.Logf("%.1f dB after %d samples", q, delay)
	if q < 18 || delay != 73 {
		t.Fatalf("quality %.1f dB at a delay of %d", q, delay)
	}
}

func TestMSBCLoss(t *testing.T) {
	in := speechLike(msbcSamples * 40)
	var enc msbcEncoder
	var dec msbcDecoder
	frames, silent := 0, 0
	for i := range 40 {
		var p [msbcPacket]byte
		enc.packet(p[:], in[i*msbcSamples:])
		if i >= 10 && i < 20 {
			clear(p[:]) // what the chip delivers for a packet lost on the air
		}
		dec.feed(p[:], func(pcm []int16) {
			frames++
			loud := 0
			for _, v := range pcm {
				loud = max(loud, int(v), -int(v))
			}
			if loud == 0 {
				silent++
			}
		})
	}
	if frames != 40 || silent != 4 {
		t.Fatalf("%d frames, %d silent", frames, silent)
	}
	dec.feed([]byte{1, 8, 0xad}, func([]int16) { t.Fatal("half a frame decoded") })
}
