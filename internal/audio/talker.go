package audio

import (
	"math"
	"sync"

	"github.com/tphakala/go-opus/opus"
)

// Mode decides when the microphone is sent.
type Mode int

const (
	Activity Mode = iota // whenever somebody speaks into it
	Push                 // while a button is held
)

const (
	lead     = 3          // frames before the voice was noticed that are sent too
	hangover = second / 3 // frames sent after it was last noticed
	margin   = 9.0        // dB above the background noise that make a voice
	mostGain = 8.0        // of the automatic level control
	aim      = 10000.0    // the peaks that it aims for
	fall     = 2.5 / 50   // dB per frame by which the noise estimate creeps up
	quietest = -100.0
)

// Sensitivity is the loudness that a voice must have at least, in dB.
var Sensitivity = [3]float64{-38, -48, -58}

// Talker is the way out: samples of the microphone go in and Opus packets come
// out, but only while there is something to say. All it keeps is the last
// tenth of a second, in memory, and Close wipes that.
type Talker struct {
	// Send takes one packet of 20 ms. Pause comes after the last one of a
	// sentence. Both are called from the goroutine that calls Hear or, for
	// Pause, Close.
	Send  func(packet []byte)
	Pause func()

	mu      sync.Mutex
	encoder *opus.Encoder
	mode    Mode
	held    bool
	least   float64

	frame []int16 // being filled
	n     int
	past  [][]int16 // the lead, oldest first
	kept  int

	noise, level float64 // dB
	peak, gain   float64
	hang         int
	talking      bool
	packet       [1276]byte
}

// NewTalker takes the rate of the microphone.
func NewTalker(rate int) (*Talker, error) {
	bitrate := 40000
	if rate <= 8000 {
		bitrate = 28000
	}
	e, err := opus.NewEncoder(opus.EncoderConfig{SampleRate: rate, Channels: 1, Bitrate: bitrate, ConstrainedVBR: true, Complexity: 5})
	if err != nil {
		return nil, err
	}
	t := &Talker{encoder: e, frame: make([]int16, rate/second), past: make([][]int16, lead), least: Sensitivity[1]}
	for i := range t.past {
		t.past[i] = make([]int16, rate/second)
	}
	t.reset()
	return t, nil
}

func (t *Talker) reset() {
	clear(t.frame)
	for _, p := range t.past {
		clear(p)
	}
	clear(t.packet[:])
	t.encoder.Reset()
	t.n, t.kept, t.hang, t.talking = 0, 0, 0, false
	t.noise, t.level, t.peak, t.gain = -60, quietest, 0, 1
}

// Set chooses when to send, and how loud a voice has to be for Activity:
// 0 for only a loud one, 2 for a quiet one too.
func (t *Talker) Set(mode Mode, sensitivity int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.mode, t.least = mode, Sensitivity[min(max(sensitivity, 0), 2)]
	t.held = false
}

// Hold presses or releases the button of Push.
func (t *Talker) Hold(down bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.held = down
}

// Talking is true while packets go out.
func (t *Talker) Talking() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.talking
}

// Close ends the sentence at once and wipes everything recorded. The talker
// can be used again.
func (t *Talker) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	talking := t.talking
	t.held = false
	t.reset()
	if talking && t.Pause != nil {
		t.Pause()
	}
}

// Hear takes samples as the microphone delivers them.
func (t *Talker) Hear(pcm []int16) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(pcm) > 0 {
		n := copy(t.frame[t.n:], pcm)
		t.n += n
		pcm = pcm[n:]
		if t.n == len(t.frame) {
			t.n = 0
			t.step()
		}
	}
}

func (t *Talker) step() {
	t.level = decibels(t.frame)
	voice := t.voice()
	switch {
	case t.mode == Push:
		// The end of a word often comes after the finger.
		if t.held {
			t.hang = second / 10
		}
	case voice:
		t.hang = hangover
	}
	if t.hang == 0 {
		if t.talking {
			t.talking = false
			if t.Pause != nil {
				t.Pause()
			}
		}
		// Keep it in case a word has just begun.
		oldest := t.past[0]
		copy(t.past, t.past[1:])
		t.past[lead-1] = oldest
		copy(oldest, t.frame)
		t.kept = min(t.kept+1, lead)
		return
	}
	t.hang--
	if !t.talking {
		t.talking = true
		t.encoder.Reset()
		if t.mode == Activity {
			for _, p := range t.past[lead-t.kept:] {
				t.send(p, voice)
			}
		}
		t.kept = 0
	}
	t.send(t.frame, voice)
}

// voice tells speech from the noise of a room by its loudness alone. Headsets
// filter the noise themselves, and then this has an easy task.
func (t *Talker) voice() bool {
	t.noise = max(min(t.noise+fall, t.level), -90)
	return t.level > max(t.noise+margin, t.least)
}

// send evens out the level, codes the frame in place and passes it on.
func (t *Talker) send(frame []int16, voice bool) {
	var peak float64
	for _, v := range frame {
		peak = max(peak, math.Abs(float64(v)))
	}
	if voice {
		t.peak = max(peak, t.peak*0.985)
	}
	from := t.gain
	if t.peak > 0 {
		want := min(max(aim/t.peak, 0.5), mostGain)
		if want < t.gain {
			t.gain += (want - t.gain) / 3
		} else {
			t.gain += (want - t.gain) / 40
		}
	}
	if peak*t.gain > 32000 {
		t.gain = 32000 / peak
		from = min(from, t.gain)
	}
	step := (t.gain - from) / float64(len(frame))
	for i, v := range frame {
		frame[i] = int16(float64(v) * (from + step*float64(i)))
	}
	n, err := t.encoder.Encode(frame, t.packet[:])
	if err == nil && t.Send != nil {
		t.Send(t.packet[:n])
	}
}
