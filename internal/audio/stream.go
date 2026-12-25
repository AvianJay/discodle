package audio

import (
	"slices"

	"github.com/tphakala/go-opus/opus"
)

// Packets of a speaker arrive in bursts, in the wrong order or not at all.
// A stream puts them in order again and turns them into an even flow of
// samples, played a little later. How much later is learned while playing: a
// packet that comes too late makes the delay longer, and some seconds in which
// there was always something in reserve make it shorter.

const (
	slots     = 128 // packets a stream can hold; a power of two
	maxPacket = 1275*3 + 7

	leastDelay = 40 * ms
	firstDelay = 60 * ms
	mostDelay  = 260 * ms
	reserve    = 40 * ms  // kept when the delay is made shorter
	mostHidden = 100 * ms // of missing sound that is papered over
	behind     = 100 * ms // more than the delay, which is no jitter any more
	mostBehind = 500 * ms // more than that is not worth hearing
	settling   = 100 * ms // in which everything that was held up has arrived
	memory     = 8        // seconds of speech that the delay is learned from
	longest    = 120 * ms // an Opus packet can be
)

type slot struct {
	data   []byte
	length int  // at 48 kHz; 0 for an empty slot
	blank  bool // filled by a packet without sound
}

type stream struct {
	format  Format
	decoder *opus.Decoder
	slots   [slots]slot
	next    uint16 // the packet to decode next
	last    uint16 // the newest packet
	count   int    // filled slots
	stored  int    // their length

	active  bool // speaking, as far as playback has got
	playing bool // false while the first packets are being collected
	waited  int
	played  int  // since the sentence began
	delay   int  // to collect before playing
	step    int  // length of the last packet
	hidden  int  // made up since the last packet
	dry     int  // the part of it that was not lost, but late
	over    bool // the speaker announced a pause

	least   [memory]int // reserve in each of the last seconds of speech
	second  int
	clock   int  // within the current second
	spare   int  // least reserve so far
	surplus int  // to be cut out
	skipped bool // the last chance to do so

	pcm     []int16
	at, end int // what is decoded and not played yet

	trouble Trouble
}

func newStream(f Format, first uint16) (*stream, error) {
	d, err := opus.NewDecoder(f.Rate, f.Channels)
	if err != nil {
		return nil, err
	}
	return &stream{format: f, decoder: d, next: first, delay: firstDelay, step: 20 * ms, spare: mostDelay,
		pcm: make([]int16, longest/(Clock/f.Rate)*f.Channels)}, nil
}

// silent is true for what Discord's clients send when a speaker pauses: a coded
// silence, five times over, or a single packet of Opus that is cut off after its
// first byte or two. Without it the listener's decoder would invent an ending.
func silent(packet []byte) bool {
	return len(packet) < 3 || len(packet) == 3 && packet[0] == 0xf8 && packet[1] == 0xff && packet[2] == 0xfe
}

// push takes a packet, or nothing but its number if there is no sound in it.
func (s *stream) push(seq uint16, packet []byte) {
	length := 0
	if len(packet) > 0 {
		var err error
		if length, err = opus.PacketDuration(packet); err != nil || length <= 0 || len(packet) > maxPacket {
			return
		}
	} else if !s.active {
		return
	}
	ahead := int16(seq - s.next)
	switch {
	case s.active && (ahead >= slots || ahead <= -slots):
		s.empty() // The sender started again.
		s.begin(seq)
	case !s.active:
		if ahead < 0 && ahead > -slots/8 {
			s.trouble.Late++ // A straggler from before the pause.
			return
		}
		s.begin(seq)
	case ahead < 0 && !s.playing && s.last-seq < slots:
		s.next = seq // Overtaken by the packet that came first.
	case ahead < 0:
		if length > 0 {
			s.trouble.Late++
		}
		return
	}
	p := &s.slots[seq%slots]
	if p.length != 0 || p.blank {
		return // Sent twice.
	}
	newest := int16(seq-s.last) > 0
	if newest {
		s.last = seq
	}
	if length == 0 {
		p.blank = true
		return
	}
	if s.playing && newest {
		s.spare = min(s.spare, s.held())
	}
	p.data, p.length = append(p.data[:0], packet...), length
	s.count++
	s.stored += length
	if s.playing && s.played < settling {
		s.catchUp()
	}
}

func (s *stream) begin(seq uint16) {
	s.active, s.playing, s.over = true, false, false
	s.next, s.last = seq, seq
	s.waited, s.played, s.hidden, s.dry, s.surplus = 0, 0, 0, 0, 0
}

// held is how much sound there is to play before the next packet is needed.
func (s *stream) held() int {
	return s.stored + (s.end-s.at)/s.format.Channels*(Clock/s.format.Rate)
}

// catchUp is for the time after a break in the network, when all that was held
// up comes at once. It is worth hearing, if a little faster than it was said,
// unless that was too long ago.
func (s *stream) catchUp() {
	for s.stored > s.delay+mostBehind {
		s.skip()
		s.trouble.Skipped++
	}
	if held := s.held(); held > s.delay+behind {
		s.surplus = max(s.surplus, held-s.delay-reserve)
	}
}

// learn ends a second of speech. The delay gets shorter by what was left over
// in all of the last few, or by what is far too much.
func (s *stream) learn() {
	s.least[s.second%memory] = s.spare
	s.second++
	extra := max(slices.Min(s.least[:])-reserve, s.spare-mostDelay)
	s.spare = s.held()
	if extra <= 0 || s.surplus > 0 {
		return
	}
	for i := range s.least {
		s.least[i] = max(s.least[i]-extra, 0)
	}
	s.surplus = extra
	s.delay = max(s.delay-extra, leastDelay)
}

func (s *stream) empty() {
	for i := range s.slots {
		s.slots[i].length, s.slots[i].blank = 0, false
	}
	s.count, s.stored = 0, 0
}

// skip forgets the oldest packet and everything missing before it.
func (s *stream) skip() {
	for s.count > 0 {
		p := s.pass()
		if p.length != 0 {
			s.take(p)
			return
		}
	}
}

// pass goes on to the next number and returns the slot of the last one.
func (s *stream) pass() *slot {
	p := &s.slots[s.next%slots]
	p.blank = false
	s.next++
	return p
}

func (s *stream) take(p *slot) {
	s.stored -= p.length
	s.count--
	p.length = 0
}

// mix adds the next samples to sum. A gain of 4096 leaves them as they are.
func (s *stream) mix(sum []int32, gain int32) {
	if !s.active {
		return
	}
	if !s.playing {
		if s.stored < s.delay && s.waited < s.delay {
			s.waited += len(sum) / s.format.Channels * (Clock / s.format.Rate)
			return
		}
		s.catchUp()
		s.playing = true
	}
	for len(sum) > 0 {
		if s.at == s.end && !s.more() {
			return
		}
		n := min(len(sum), s.end-s.at)
		for i, v := range s.pcm[s.at : s.at+n] {
			sum[i] += int32(v) * gain >> 12
		}
		s.at += n
		sum = sum[n:]
	}
}

// more decodes the next packet or a substitute for it. It returns false at the
// end of speech.
func (s *stream) more() bool {
	scale := Clock / s.format.Rate
	gap := s.pcm[:s.step/scale*s.format.Channels]
	for s.slots[s.next%slots].blank {
		s.pass()
	}
	p := &s.slots[s.next%slots]
	var n int
	var err error
	switch {
	case p.length != 0:
		// The delay has grown by what was filled in for a late packet, and
		// so should that of the next sentence.
		s.delay = min(s.delay+s.dry, mostDelay)
		n, err = s.decoder.Decode(p.data, s.pcm)
		s.step, s.over, s.hidden, s.dry = p.length, silent(p.data), 0, 0
		s.take(p)
		s.next++
	case s.count == 0 && (s.over || s.hidden >= mostHidden):
		if !s.over {
			s.delay = min(s.delay+20*ms, mostDelay)
		}
		s.empty()
		s.active, s.playing = false, false
		return false
	case s.count == 0:
		// Perhaps it is only late, so its place is kept.
		if s.dry == 0 {
			s.trouble.Dry++
		}
		s.dry += s.step
		s.hidden += s.step
		n, err = s.decoder.Decode(nil, gap)
	default:
		s.trouble.Lost++
		if s.hidden += s.step; s.hidden > mostHidden {
			for s.slots[s.next%slots].length == 0 {
				s.pass()
			}
			s.hidden = 0
			return s.more()
		}
		// The packet after a lost one often has a rough copy of it.
		if after := &s.slots[(s.next+1)%slots]; after.length != 0 {
			n, err = s.decoder.DecodeFEC(after.data, gap)
		} else {
			n, err = s.decoder.Decode(nil, gap)
		}
		s.next++
	}
	if err != nil || n == 0 {
		s.decoder.Reset()
		clear(gap)
		n = len(gap) / s.format.Channels
	}
	s.at, s.end = 0, n*s.format.Channels
	s.played += n * scale
	if s.clock += n * scale; s.clock >= Clock {
		s.clock = 0
		s.learn()
	}
	// Not every packet, or people seem to gabble.
	if s.skipped = !s.skipped; !s.skipped && s.surplus > 0 && s.hidden == 0 {
		s.surplus -= s.shorten(s.surplus)
	}
	return true
}

// shorten cuts one period of the voice out of the decoded samples and returns
// its length. The ends are blended, so catching up can hardly be heard.
func (s *stream) shorten(most int) int {
	scale, ch := Clock/s.format.Rate, s.format.Channels
	x := s.pcm[s.at:s.end]
	half := len(x) / ch / 2
	low, high := 5*ms/2/scale, min(half, most/scale)
	if high < low {
		return 0 // Too little to bother with.
	}
	// Find the shift at which the sound is most like itself, on every n-th
	// sample. About 8 kHz is plenty for the pitch of a voice.
	thin := max(1, s.format.Rate/8000)
	period, least := low, int64(1)<<62
	for t := low; t <= high; t += thin {
		var differ int64
		for i := 0; i < half; i += thin {
			d := int64(x[i*ch]) - int64(x[(i+t)*ch])
			differ += max(d, -d)
		}
		if differ <= least {
			period, least = t, differ
		}
	}
	// Written over the second period, where each step reads its own place.
	for i := range period {
		for c := range ch {
			a, b := int(x[i*ch+c]), int(x[(i+period)*ch+c])
			x[(i+period)*ch+c] = int16((a*(period-i) + b*i) / period)
		}
	}
	s.at += period * ch
	s.trouble.Cut++
	return period * scale
}
