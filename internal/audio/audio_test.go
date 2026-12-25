package audio

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/tphakala/go-opus/opus"
)

// hum is a voice-like tone: a few harmonics, a little unsteady.
func hum(rate, samples, start int, pitch, loud float64) []int16 {
	pcm := make([]int16, samples)
	for i := range pcm {
		at := float64(start+i) / float64(rate)
		v := 0.0
		for h := 1.0; h <= 5; h++ {
			v += math.Sin(2*math.Pi*pitch*h*at+h) / h
		}
		pcm[i] = int16(loud * v * (0.8 + 0.2*math.Sin(2*math.Pi*3*at)) / 2)
	}
	return pcm
}

// speech codes a hum into packets of 20 ms, as another client would.
func speech(t testing.TB, packets int, loud float64) [][]byte {
	t.Helper()
	e, err := opus.NewEncoder(opus.EncoderConfig{SampleRate: 48000, Channels: 1, Bitrate: 64000})
	if err != nil {
		t.Fatal(err)
	}
	out := make([][]byte, packets)
	for i := range out {
		b := make([]byte, 1276)
		n, err := e.Encode(hum(48000, 960, i*960, 180, loud), b)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = b[:n]
	}
	return out
}

var stopped = []byte{0xf8, 0xff, 0xfe}

// player reads a mixer like a device: 10 ms at a time.
type player struct {
	m     *Mixer
	f     Format
	loud  []float64 // one value for every 10 ms
	chunk []int16
}

func newPlayer(f Format) *player {
	p := &player{m: NewMixer(), f: f, chunk: make([]int16, f.Rate/100*f.Channels)}
	p.m.Use(f)
	return p
}

func (p *player) play(chunks int) {
	for range chunks {
		p.m.Read(p.chunk)
		p.loud = append(p.loud, decibels(p.chunk))
	}
}

// holes counts silent chunks between the first and the last that are not.
func (p *player) holes() (holes, heard int) {
	first, last := -1, -1
	for i, l := range p.loud {
		if l > -50 {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return 0, 0
	}
	for _, l := range p.loud[first : last+1] {
		if l <= -50 {
			holes++
		} else {
			heard++
		}
	}
	return holes, heard
}

func (p *player) held() int {
	s := p.m.streams[0]
	return (s.stored + (s.end-s.at)/p.f.Channels*(Clock/p.f.Rate)) / ms
}

var formats = []Format{{48000, 2}, {48000, 1}, {16000, 1}, {8000, 1}}

func TestStreamPlaysEvenly(t *testing.T) {
	packets := speech(t, 150, 9000)
	for _, f := range formats {
		p := newPlayer(f)
		for i, b := range packets {
			p.m.Push(7, uint16(65500+i), b) // the counter wraps around
			p.play(2)
			if i == 100 && p.held() > 80 {
				t.Errorf("%v: %d ms behind on a perfect network", f, p.held())
			}
		}
		for i := range 5 {
			p.m.Push(7, uint16(65650+i), stopped)
			p.play(2)
		}
		p.play(20)
		holes, heard := p.holes()
		if holes != 0 || heard < 290 || heard > 306 {
			t.Errorf("%v: %d holes, %d chunks heard", f, holes, heard)
		}
		if got := p.m.Trouble(); got.Lost != 0 || got.Late != 0 {
			t.Errorf("%v: %+v", f, got)
		}
		if p.m.streams[0].active {
			t.Errorf("%v: still active after the speaker paused", f)
		}
	}
}

func TestStreamOutOfOrder(t *testing.T) {
	packets := speech(t, 100, 9000)
	p := newPlayer(Format{16000, 1})
	for i := 0; i < len(packets); i += 2 {
		p.m.Push(1, uint16(i+1), packets[i+1])
		p.m.Push(1, uint16(i), packets[i])
		p.m.Push(1, uint16(i), packets[i]) // and twice
		p.play(4)
	}
	if holes, heard := p.holes(); holes != 0 || heard < 190 {
		t.Errorf("%d holes, %d heard", holes, heard)
	}
	if got := p.m.Trouble(); got.Lost != 0 || got.Late != 0 {
		t.Errorf("%+v", got)
	}
}

func TestStreamHidesLosses(t *testing.T) {
	packets := speech(t, 200, 9000)
	p := newPlayer(Format{16000, 1})
	for i, b := range packets {
		if i%10 != 5 && i%50 != 26 {
			p.m.Push(1, uint16(i), b)
		}
		p.play(2)
	}
	holes, heard := p.holes()
	if holes != 0 || heard < 390 {
		t.Errorf("%d holes, %d heard", holes, heard)
	}
	if got := p.m.Trouble(); got.Lost != 24 {
		t.Errorf("%+v", got)
	}
}

func TestStreamLearnsTheDelay(t *testing.T) {
	packets := speech(t, 1000, 9000)
	p := newPlayer(Format{16000, 1})
	sent := 0
	arrive := func(n int) {
		for range n {
			p.m.Push(1, uint16(sent), packets[sent])
			sent++
		}
	}
	// A radio that sleeps: nothing for 120 ms, then six packets at once.
	for range 50 {
		arrive(6)
		p.play(12)
	}
	rough := p.m.streams[0].delay
	p.loud = nil
	for range 50 {
		arrive(6)
		p.play(12)
	}
	if holes, _ := p.holes(); holes != 0 {
		t.Errorf("%d holes after six seconds to learn", holes)
	}
	// Then it stays awake, and the delay comes down again.
	for range 300 {
		arrive(1)
		p.play(2)
	}
	if smooth := p.held(); smooth > 90 {
		t.Errorf("still %d ms behind (delay was %d ms)", smooth, rough/ms)
	}
	if holes, _ := p.holes(); holes != 0 {
		t.Errorf("%d holes while catching up", holes)
	}
}

func TestStreamCatchesUp(t *testing.T) {
	packets := speech(t, 400, 9000)
	p := newPlayer(Format{16000, 1})
	for i := range 100 {
		p.m.Push(1, uint16(i), packets[i])
		p.play(2)
	}
	p.play(100) // One second without a network, then everything at once.
	for i := 100; i < 150; i++ {
		p.m.Push(1, uint16(i), packets[i])
	}
	p.play(1)
	if held := p.held(); held > 380 {
		t.Errorf("%d ms behind after a break", held)
	}
	for i := 150; i < 400; i++ {
		p.m.Push(1, uint16(i), packets[i])
		p.play(2)
	}
	if held := p.held(); held > 100 {
		t.Errorf("%d ms behind five seconds later", held)
	}
}

func TestStreamSentences(t *testing.T) {
	packets := speech(t, 60, 9000)
	p := newPlayer(Format{8000, 1})
	seq := uint16(40000)
	for round := range 3 {
		p.loud = nil
		for _, b := range packets {
			p.m.Push(1, seq, b)
			seq++
			p.play(2)
		}
		for range 5 {
			p.m.Push(1, seq, stopped)
			seq++
			p.play(2)
		}
		p.play(50)
		if holes, heard := p.holes(); holes != 0 || heard < 115 {
			t.Errorf("sentence %d: %d holes, %d heard", round, holes, heard)
		}
	}
	// The sender may start again with any number.
	p.loud = nil
	for i, b := range packets {
		p.m.Push(1, uint16(5+i), b)
		p.play(2)
	}
	if holes, heard := p.holes(); holes != 0 || heard < 110 {
		t.Errorf("new counter: %d holes, %d heard", holes, heard)
	}
}

func TestStreamSurvivesJunk(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	good := speech(t, 40, 9000)
	p := newPlayer(Format{48000, 2})
	for i := range 4000 {
		b := make([]byte, r.IntN(200))
		for j := range b {
			b[j] = byte(r.Uint32())
		}
		if i%3 == 0 {
			b = good[i%len(good)]
		}
		p.m.Push(uint32(r.IntN(3)), uint16(r.IntN(300)), b)
		if i%4 == 0 {
			p.play(1)
		}
	}
	for _, s := range p.m.streams {
		n, total := 0, 0
		for _, x := range s.slots {
			if x.length != 0 {
				n++
				total += x.length
			}
		}
		if n != s.count || total != s.stored {
			t.Errorf("counted %d packets of %d, found %d of %d", s.count, s.stored, n, total)
		}
	}
}

// Every length that Opus knows, and two channels where one is played.
func TestStreamPacketLengths(t *testing.T) {
	for _, length := range []int{120, 240, 480, 960, 1920, 2880, 5760} {
		e, err := opus.NewEncoder(opus.EncoderConfig{SampleRate: 48000, Channels: 2, Bitrate: 96000})
		if err != nil {
			t.Fatal(err)
		}
		p := newPlayer(Format{16000, 1})
		var b [6000]byte
		at, played := 0, 0
		for i := 0; at < 48000*3; i++ {
			mono := hum(48000, length, at, 200, 9000)
			both := make([]int16, 2*length)
			for j, v := range mono {
				both[2*j], both[2*j+1] = v, v
			}
			n, err := e.Encode(both, b[:])
			if err != nil {
				t.Fatal(err)
			}
			if i%20 != 13 {
				p.m.Push(1, uint16(i), b[:n])
			}
			at += length
			for ; played < at; played += 480 {
				p.play(1)
			}
		}
		if holes, heard := p.holes(); holes > 0 || heard < 270 {
			t.Errorf("%d samples: %d holes, %d heard", length, holes, heard)
		}
	}
}

func TestShortenIsSmooth(t *testing.T) {
	for _, f := range formats {
		s, err := newStream(f, 0)
		if err != nil {
			t.Fatal(err)
		}
		n := f.Rate / 50
		mono := hum(f.Rate, n, 0, 150, 12000)
		steepest := 0
		for i, v := range mono {
			for c := range f.Channels {
				s.pcm[i*f.Channels+c] = v
			}
			if i > 0 {
				steepest = max(steepest, int(math.Abs(float64(v)-float64(mono[i-1]))))
			}
		}
		s.at, s.end = 0, n*f.Channels
		cut := s.shorten(20 * ms)
		left := s.pcm[s.at:s.end]
		if cut < 5*ms || len(left)/f.Channels != n-cut/(Clock/f.Rate) {
			t.Fatalf("%v: cut %d, left %d", f, cut, len(left))
		}
		for i := f.Channels; i < len(left); i++ {
			if d := math.Abs(float64(left[i]) - float64(left[i-f.Channels])); d > float64(steepest)*1.4 {
				t.Errorf("%v: a jump of %.0f at %d, %d is normal", f, d, i, steepest)
				break
			}
		}
	}
}

func TestMixer(t *testing.T) {
	f := Format{16000, 1}
	packets := speech(t, 50, 6000)
	level := func(volume, voices int) float64 {
		p := newPlayer(f)
		p.m.Volume(volume)
		for i, b := range packets {
			for v := range voices {
				p.m.Push(uint32(v), uint16(i), b)
			}
			p.play(2)
		}
		return p.loud[60]
	}
	one := level(100, 1)
	if two := level(100, 2); math.Abs(two-one-6) > 0.5 {
		t.Errorf("two equal voices are %.1f dB louder than one", two-one)
	}
	if half := level(50, 1); math.Abs(one-half-12) > 0.7 {
		t.Errorf("volume 50 is %.1f dB less", one-half)
	}
	if none := level(0, 1); none > -90 {
		t.Errorf("volume 0 is still %.1f dB", none)
	}
}

func TestMixerNeverClips(t *testing.T) {
	loud := speech(t, 60, 30000)
	p := newPlayer(Format{48000, 1})
	p.m.Volume(200)
	most, before, jump := 0, 0, 0
	for i, b := range loud {
		for v := range 5 {
			p.m.Push(uint32(v), uint16(i), b)
		}
		for range 2 {
			p.play(1)
			for _, v := range p.chunk {
				most = max(most, int(v), -int(v))
				jump = max(jump, int(v)-before, before-int(v))
				before = int(v)
			}
		}
	}
	if most > 32767 || most < 25000 {
		t.Errorf("peak %d", most)
	}
	// Wrapping around would show as a jump over the whole range.
	if jump > 25000 {
		t.Errorf("a jump of %d", jump)
	}
}

// A crowd that shouts must not take the whole processor.
func TestMixerInACrowd(t *testing.T) {
	packets := speech(t, 60, 2000)
	p := newPlayer(Format{16000, 1})
	active := func() (ids []uint32) {
		for _, s := range p.m.streams {
			if s.active {
				ids = append(ids, s.id)
			}
		}
		return ids
	}
	say := func(from, to, first, last int) {
		for i := from; i < to; i++ {
			for v := first; v < last; v++ {
				p.m.Push(uint32(v), uint16(i), packets[i])
			}
			p.play(2)
		}
	}
	say(0, 20, 0, mostVoices+4)
	if ids := active(); len(ids) != mostVoices || ids[0] != 0 || ids[mostVoices-1] != mostVoices-1 {
		t.Errorf("%v are heard", ids)
	}
	// Whoever goes on after somebody fell silent takes that place.
	say(20, 40, 1, mostVoices+4)
	if ids := active(); len(ids) != mostVoices || ids[0] != 1 {
		t.Errorf("%v are heard after the first one fell silent", ids)
	}
	// The end of a sentence is not the beginning of another.
	p.play(100)
	p.m.Push(3, 41, stopped)
	p.m.Push(99, 1, stopped)
	if ids := active(); len(ids) != 0 {
		t.Errorf("%v are heard, but nobody speaks", ids)
	}
}

func TestMixerDeafenAndDrop(t *testing.T) {
	packets := speech(t, 60, 9000)
	p := newPlayer(Format{16000, 1})
	push := func(from, to int) {
		for i := from; i < to; i++ {
			p.m.Push(1, uint16(i), packets[i])
			p.play(2)
		}
	}
	push(0, 20)
	p.m.Deafen(true)
	p.loud = nil
	push(20, 30)
	if _, heard := p.holes(); heard != 0 || len(p.m.streams) != 0 {
		t.Error("deafened, but something was heard or kept")
	}
	p.m.Deafen(false)
	push(30, 45)
	if _, heard := p.holes(); heard < 20 {
		t.Error("silent after hearing was switched on again")
	}
	p.m.Drop(1)
	p.loud = nil
	p.play(20)
	if _, heard := p.holes(); heard != 0 {
		t.Error("somebody who left is still heard")
	}
	p.m.Use(Format{8000, 1})
	p.m.Push(1, 9, packets[9])
	if p.m.streams[0].format.Rate != 8000 {
		t.Error("a stream kept the format of the last device")
	}
}

type tape struct {
	packets [][]byte
	pauses  int
}

func newTape(t *testing.T, rate int) (*Talker, *tape) {
	t.Helper()
	k, err := NewTalker(rate)
	if err != nil {
		t.Fatal(err)
	}
	rec := &tape{}
	k.Send = func(b []byte) { rec.packets = append(rec.packets, append([]byte(nil), b...)) }
	k.Pause = func() { rec.pauses++ }
	return k, rec
}

func hiss(samples int, loud float64) []int16 {
	r := rand.New(rand.NewPCG(3, 4))
	pcm := make([]int16, samples)
	for i := range pcm {
		pcm[i] = int16(loud * (2*r.Float64() - 1))
	}
	return pcm
}

func TestTalkerActivity(t *testing.T) {
	for _, rate := range []int{8000, 16000} {
		k, rec := newTape(t, rate)
		// The chunks of a headset do not match the frames of Opus.
		hear := func(pcm []int16) {
			for len(pcm) > 0 {
				n := min(len(pcm), 120)
				k.Hear(pcm[:n])
				pcm = pcm[n:]
			}
		}
		hear(hiss(rate*2, 60))
		if len(rec.packets) != 0 || k.Talking() {
			t.Fatalf("%d: noise was sent", rate)
		}
		hear(hum(rate, rate, 0, 180, 3000))
		if !k.Talking() || len(rec.packets) < 50 || len(rec.packets) > 50+lead {
			t.Fatalf("%d: %d packets of one second", rate, len(rec.packets))
		}
		hear(hiss(rate, 60))
		if k.Talking() || rec.pauses != 1 {
			t.Fatalf("%d: did not pause", rate)
		}
		if n := len(rec.packets); n > 50+lead+hangover {
			t.Errorf("%d: %d packets", rate, n)
		}
		d, err := opus.NewDecoder(48000, 1)
		if err != nil {
			t.Fatal(err)
		}
		pcm := make([]int16, 960)
		for i, b := range rec.packets {
			if n, err := d.Decode(b, pcm); err != nil || n != 960 {
				t.Fatalf("%d: packet %d: %d samples, %v", rate, i, n, err)
			}
			if i == 30 && decibels(pcm) < -30 {
				t.Errorf("%d: the voice came out at %.1f dB", rate, decibels(pcm))
			}
		}
	}
}

func TestTalkerPush(t *testing.T) {
	k, rec := newTape(t, 16000)
	k.Set(Push, 1)
	k.Hear(hum(16000, 16000, 0, 180, 3000))
	if len(rec.packets) != 0 {
		t.Fatal("sent without the button")
	}
	k.Hold(true)
	k.Hear(hum(16000, 3200, 0, 180, 3000))
	if len(rec.packets) != 10 {
		t.Fatalf("%d packets while holding it for 200 ms", len(rec.packets))
	}
	k.Hold(false)
	k.Hear(hum(16000, 16000, 0, 180, 3000))
	if len(rec.packets) > 15 || rec.pauses != 1 || k.Talking() {
		t.Fatalf("%d packets, %d pauses after letting go", len(rec.packets), rec.pauses)
	}
}

func TestTalkerCloseWipes(t *testing.T) {
	k, rec := newTape(t, 16000)
	k.Hear(hum(16000, 8000+77, 0, 180, 3000))
	sent := len(rec.packets)
	k.Close()
	if rec.pauses != 1 || len(rec.packets) != sent || k.Talking() {
		t.Fatal("closing did not end the sentence, or sent more")
	}
	for _, p := range append(k.past, k.frame) {
		for _, v := range p {
			if v != 0 {
				t.Fatal("something recorded was kept")
			}
		}
	}
	k.Close()
	if rec.pauses != 1 {
		t.Error("paused twice")
	}
}

func TestTalkerLevels(t *testing.T) {
	k, rec := newTape(t, 16000)
	k.Hear(make([]int16, 16000)) // A headset with a noise gate sends zeros.
	k.Hear(hum(16000, 16000*3, 0, 180, 600))
	if k.gain < 3 {
		t.Errorf("a quiet voice got a gain of %.1f", k.gain)
	}
	loud := hum(16000, 16000, 0, 180, 30000)
	k.Hear(loud)
	if k.gain > 1 {
		t.Errorf("a loud voice kept a gain of %.1f", k.gain)
	}
	if len(rec.packets) < 190 {
		t.Errorf("only %d packets", len(rec.packets))
	}
}

func BenchmarkMixThree(b *testing.B) {
	packets := speech(b, 200, 9000)
	for name, f := range map[string]Format{"headset": {16000, 1}, "player": {48000, 2}} {
		b.Run(name, func(b *testing.B) {
			m := NewMixer()
			m.Use(f)
			pcm := make([]int16, f.Rate/second*f.Channels)
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				for v := range 3 {
					m.Push(uint32(v), uint16(i), packets[i%len(packets)])
				}
				m.Read(pcm)
				i++
			}
		})
	}
}

func BenchmarkTalk(b *testing.B) {
	k, err := NewTalker(16000)
	if err != nil {
		b.Fatal(err)
	}
	sent := 0
	k.Send = func([]byte) { sent++ }
	k.Set(Push, 1)
	k.Hold(true)
	pcm := hum(16000, 320, 0, 180, 5000)
	frame := make([]int16, len(pcm))
	b.ReportAllocs()
	n := 0
	for b.Loop() {
		copy(frame, pcm)
		k.Hear(frame)
		n++
	}
	if sent != n {
		b.Errorf("%d of %d frames were sent", sent, n)
	}
}
