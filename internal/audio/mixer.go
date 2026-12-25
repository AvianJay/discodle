package audio

import "sync"

const (
	unity   = 1 << 12 // a gain of one
	ceiling = 32000   // where the limiter steps in
	// Each voice takes 3 to 5 % of a Kindle's only processor. Nobody can
	// follow more than this at once, and the rest of the app has to live.
	mostVoices = 8
)

// Mixer turns the packets of everyone who speaks into one flow of samples.
type Mixer struct {
	mu      sync.Mutex
	format  Format
	streams []speaker
	sum     []int32
	volume  int32
	squeeze int32 // the limiter's gain, at most unity
	deaf    bool
	trouble Trouble // of speakers who left
}

type speaker struct {
	id uint32
	*stream
}

// Trouble counts what is wrong with the voices compared to how they were sent.
type Trouble struct {
	Lost    int // packets that never came
	Late    int // packets that came after their turn
	Dry     int // times a voice broke off, since nothing had come in time
	Skipped int // packets left out after a break in the network
	Cut     int // tiny pieces cut out to catch up
}

func (t *Trouble) add(o Trouble) {
	t.Lost += o.Lost
	t.Late += o.Late
	t.Dry += o.Dry
	t.Skipped += o.Skipped
	t.Cut += o.Cut
}

func NewMixer() *Mixer { return &Mixer{volume: unity, squeeze: unity} }

// Use sets the format of the device that plays. Everything received for
// another format is dropped.
func (m *Mixer) Use(f Format) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.format != f {
		m.format = f
		m.clear()
	}
}

func (m *Mixer) clear() {
	for _, s := range m.streams {
		m.trouble.add(s.trouble)
	}
	m.streams = nil
}

// gain follows the ear: half way down the scale sounds about half as loud.
func gain(percent int) int32 {
	p := int32(min(max(percent, 0), 200))
	return unity * p * p / 10000
}

// Volume of the whole mix in percent, up to 200.
func (m *Mixer) Volume(percent int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.volume = gain(percent)
}

// Deafen stops all playback. What is said in the meantime is not kept.
func (m *Mixer) Deafen(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deaf = on; on {
		m.clear()
	}
}

// Push takes a packet of the speaker with this number. The data is copied. An
// empty packet says that this one is not lost, but has no sound in it.
func (m *Mixer) Push(id uint32, seq uint16, packet []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deaf || m.format.Rate == 0 {
		return
	}
	var from *stream
	voices := 0
	for _, s := range m.streams {
		if s.id == id {
			from = s.stream
		}
		if s.active {
			voices++
		}
	}
	if (from == nil || !from.active) && (voices >= mostVoices || silent(packet)) {
		return
	}
	if from == nil {
		var err error
		if from, err = newStream(m.format, seq); err != nil {
			return
		}
		m.streams = append(m.streams, speaker{id, from})
	}
	from.push(seq, packet)
}

// Drop forgets a speaker who left.
func (m *Mixer) Drop(id uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, s := range m.streams {
		if s.id == id {
			m.trouble.add(s.trouble)
			m.streams = append(m.streams[:i:i], m.streams[i+1:]...)
			return
		}
	}
}

// Trouble since the start of the call.
func (m *Mixer) Trouble() Trouble {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.trouble
	for _, s := range m.streams {
		t.add(s.trouble)
	}
	return t
}

// Read fills pcm with the next samples, silence where nobody speaks.
func (m *Mixer) Read(pcm []int16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cap(m.sum) < len(pcm) {
		m.sum = make([]int32, len(pcm))
	}
	sum := m.sum[:len(pcm)]
	clear(sum)
	busy := false
	for _, s := range m.streams {
		if s.active {
			s.mix(sum, m.volume)
			busy = true
		}
	}
	if !busy {
		clear(pcm)
		m.squeeze = unity
		return
	}
	var peak int32
	for _, v := range sum {
		peak = max(peak, v, -v)
	}
	// Turn down at once when several people shout, and up again within a
	// third of a second.
	from, to := m.squeeze, min(unity, m.squeeze+int32(unity*3*len(pcm)/(m.format.Rate*m.format.Channels)))
	if int64(peak)*int64(to)>>12 > ceiling {
		to = int32(int64(ceiling) << 12 / int64(peak))
		from = min(from, to)
	}
	m.squeeze = to
	if from == unity && to == unity {
		for i, v := range sum {
			pcm[i] = int16(v)
		}
		return
	}
	for i, v := range sum {
		g := int64(from) + int64(to-from)*int64(i)/int64(len(sum))
		pcm[i] = int16(min(max(int64(v)*g>>12, -32768), 32767))
	}
}
