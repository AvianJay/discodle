package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// Music goes to headphones over two channels, as the Audio/Video Distribution
// Transport Protocol says: one for commands, one for the sound. This is the
// half of it that a source needs, for one stream of SBC.

const (
	avDiscover        = 0x01
	avCapabilities    = 0x02
	avConfigure       = 0x03
	avConfiguration   = 0x04
	avOpen            = 0x06
	avStart           = 0x07
	avClose           = 0x08
	avSuspend         = 0x09
	avAbort           = 0x0a
	avSecurity        = 0x0b
	avAllCapabilities = 0x0c
	avDelay           = 0x0d

	avCommand  = 0 // kinds of messages
	avUnknown  = 1
	avAccepted = 2
	avRejected = 3

	avNoSuchEnd = 0x12 // reasons to say no
	avInUse     = 0x13
	avNotNow    = 0x31

	avTransport = 1 // service categories
	avCodec     = 7

	avOwnEnd = 1 // the number of this side's end of the stream
	avLimit  = 4 * time.Second
	avPieces = 16 // of one message, at most
)

var (
	errNoMusic = errors.New("audio: the headphones cannot play music")
	errSilence = errors.New("audio: the headphones do not answer")
	errRefusal = errors.New("audio: the headphones refuse")
)

// refusal is an answer that says no.
type refusal struct{ signal, reason byte }

func (r refusal) Error() string {
	return fmt.Sprintf("audio: the headphones refuse %02x (%02x)", r.signal, r.reason)
}
func (r refusal) Is(target error) bool { return target == errRefusal }

// tune is the channel for commands to a pair of headphones.
type tune struct {
	conn  io.ReadWriteCloser // keeps messages apart
	limit time.Duration
	gone  chan struct{} // the channel is closed, by either side
	pool  int           // of the codec, as agreed on

	turn   sync.Mutex // for whoever changes what the headphones do
	wanted bool       // there is music to play

	mu      sync.Mutex
	label   byte
	signal  byte // of the command that waits for its answer, or 0
	answer  chan reply
	parts   []byte // of a message that comes in pieces
	left    int
	end     byte   // the headphones' end of the stream
	setting []byte // of the codec
	flows   bool   // sound may be sent
	over    bool   // the headphones have closed the stream
}

type reply struct {
	data []byte
	err  error
}

func newTune(conn io.ReadWriteCloser) *tune {
	t := &tune{conn: conn, limit: avLimit, gone: make(chan struct{})}
	go t.listen()
	return t
}

func (t *tune) close() { _ = t.conn.Close() }

func (t *tune) listen() {
	defer close(t.gone)
	b := make([]byte, 1024)
	for {
		n, err := t.conn.Read(b)
		if err != nil {
			t.conn.Close()
			return
		}
		if out := t.take(b[:n]); out != nil {
			if _, err := t.conn.Write(out); err != nil {
				t.conn.Close()
				return
			}
		}
	}
}

// take handles one packet and returns what to send back, if anything.
func (t *tune) take(b []byte) []byte {
	if len(b) < 1 {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	head := b[0]
	switch head >> 2 & 3 {
	case 0: // the whole message
		t.left = 0
	case 1: // the first piece, which says how many there are
		if len(b) < 3 || b[1] < 2 || b[1] > avPieces {
			t.left = 0
			return nil
		}
		t.parts, t.left = append([]byte{head}, b[2:]...), int(b[1])-1
		return nil
	default:
		if t.left == 0 || head&0xf3 != t.parts[0]&0xf3 {
			t.left = 0
			return nil
		}
		t.parts = append(t.parts, b[1:]...)
		if t.left--; t.left > 0 {
			return nil
		}
		head, b = t.parts[0], t.parts
	}
	if len(b) < 2 {
		return nil
	}
	label, kind, signal, data := head>>4, head&3, b[1]&0x3f, b[2:]
	if kind == avCommand {
		answer, data := t.command(signal, data)
		return append([]byte{label<<4 | answer, signal}, data...)
	}
	if t.signal != signal || t.label != label {
		return nil
	}
	r := reply{data: append([]byte(nil), data...)}
	switch {
	case kind == avUnknown:
		r = reply{err: refusal{signal, 0}}
	case kind == avRejected:
		r = reply{err: refusal{signal, 0}}
		if len(data) > 0 {
			r.err = refusal{signal, data[len(data)-1]}
		}
	}
	t.signal = 0
	t.answer <- r
	return nil
}

// command answers the headphones. They ask little: most only say how long
// they take, or that they want a break.
func (t *tune) command(signal byte, data []byte) (answer byte, out []byte) {
	named := len(data) > 0 && data[0]>>2 == avOwnEnd
	busy := byte(0)
	if t.end != 0 {
		busy = 2
	}
	switch signal {
	case avDiscover:
		return avAccepted, []byte{avOwnEnd<<2 | busy, 0} // sound, and its source
	case avCapabilities, avAllCapabilities:
		if !named {
			return avRejected, []byte{avNoSuchEnd}
		}
		return avAccepted, sbcOffer(ownRange)
	case avConfigure: // This side is about to do that itself.
		return avRejected, []byte{0, avInUse}
	case avConfiguration:
		if !named || t.setting == nil {
			return avRejected, []byte{avNotNow}
		}
		return avAccepted, t.setting
	case avStart, avSuspend:
		if !named || t.end == 0 || t.over {
			return avRejected, []byte{avOwnEnd << 2, avNotNow}
		}
		t.flows = signal == avStart
		return avAccepted, nil
	case avClose, avAbort:
		if named {
			t.flows, t.over = false, true
		}
		return avAccepted, nil
	case avSecurity, avDelay:
		return avAccepted, nil
	}
	return avUnknown, nil
}

// ask sends a command and waits for the answer. One runs at a time; see turn.
func (t *tune) ask(signal byte, data ...byte) ([]byte, error) {
	t.mu.Lock()
	t.label = (t.label + 1) & 15
	t.signal, t.answer = signal, make(chan reply, 1)
	packet, answer := append([]byte{t.label<<4 | avCommand, signal}, data...), t.answer
	t.mu.Unlock()
	if _, err := t.conn.Write(packet); err != nil {
		return nil, err
	}
	late := time.NewTimer(t.limit)
	defer late.Stop()
	select {
	case r := <-answer:
		return r.data, r.err
	case <-t.gone:
		return nil, io.ErrClosedPipe
	case <-late.C:
		return nil, fmt.Errorf("%w (%02x)", errSilence, signal)
	}
}

// sbcRange is what one side can do: a bit for every rate and layout, and the
// bits in a block from least to most.
type sbcRange struct{ layout, blocks, least, most byte }

const (
	sbc48   = 1 << 4 // the rates and channels
	sbcBoth = 1 << 0 // joint stereo

	sbc16Blocks = 1 << 4
	sbc8Bands   = 1 << 2
	sbcLoudness = 1 << 0

	leastPool = 2
	fairPool  = 19 // below this voices sound damaged
)

var ownRange = sbcRange{sbc48 | sbcBoth, sbc16Blocks | sbc8Bands | sbcLoudness, leastPool, highPool}

// sbcOffer writes capabilities or a choice among them.
func sbcOffer(r sbcRange) []byte {
	return []byte{avTransport, 0, avCodec, 6, 0, 0, r.layout, r.blocks, r.least, r.most}
}

// sbcOf finds SBC in the capabilities of the headphones.
func sbcOf(b []byte) (r sbcRange, ok bool) {
	for len(b) >= 2 && len(b) >= 2+int(b[1]) {
		if v := b[2 : 2+int(b[1])]; b[0] == avCodec && len(v) >= 6 && v[0] == 0 && v[1] == 0 {
			return sbcRange{v[2], v[3], v[4], v[5]}, true
		}
		b = b[2+int(b[1]):]
	}
	return r, false
}

// agree picks the best that both sides can do.
func (r sbcRange) agree() (sbcRange, bool) {
	c := sbcRange{r.layout & ownRange.layout, r.blocks & ownRange.blocks, max(r.least, leastPool), min(r.most, highPool)}
	return c, c.layout == ownRange.layout && c.blocks == ownRange.blocks && c.most >= c.least && c.most >= fairPool
}

// configure finds the end of the headphones that plays SBC and prepares it.
// After that the channel for the sound can be opened.
func (t *tune) configure() error {
	t.turn.Lock()
	defer t.turn.Unlock()
	ends, err := t.ask(avDiscover)
	if err != nil {
		return err
	}
	reason := errNoMusic
	for ; len(ends) >= 2; ends = ends[2:] {
		end, busy, media, sink := ends[0]>>2, ends[0]&2 != 0, ends[1]>>4, ends[1]&8 != 0
		if end == 0 || busy || media != 0 || !sink {
			continue
		}
		data, err := t.ask(avCapabilities, end<<2)
		if errors.Is(err, errRefusal) {
			continue
		}
		if err != nil {
			return err
		}
		offer, ok := sbcOf(data)
		if !ok {
			continue
		}
		choice, ok := offer.agree()
		if !ok {
			continue
		}
		setting := sbcOffer(choice)
		if _, err := t.ask(avConfigure, append([]byte{end << 2, avOwnEnd << 2}, setting...)...); errors.Is(err, errRefusal) {
			reason = err
			continue
		} else if err != nil {
			return err
		}
		t.mu.Lock()
		t.end, t.setting, t.over = end, setting, false
		t.mu.Unlock()
		t.pool = int(choice.most)
		_, err = t.ask(avOpen, end<<2)
		return err
	}
	return reason
}

// start lets the sound flow.
func (t *tune) start() error {
	t.turn.Lock()
	defer t.turn.Unlock()
	t.wanted = true
	return t.flow()
}

// insist is for headphones that have paused the music by themselves. It can
// come too late, when nobody wants to play any more.
func (t *tune) insist() {
	t.turn.Lock()
	defer t.turn.Unlock()
	if t.wanted {
		_ = t.flow()
	}
}

// flow is for whoever has the turn. Headphones that have started by themselves
// say that they cannot start.
func (t *tune) flow() error {
	if t.ready() {
		return nil
	}
	_, err := t.ask(avStart, t.end<<2)
	if err != nil && !t.ready() {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return errRefusal
	}
	t.flows = true
	return nil
}

// suspend stops the sound and keeps everything ready for the next start.
func (t *tune) suspend() error {
	t.turn.Lock()
	defer t.turn.Unlock()
	t.wanted = false
	t.mu.Lock()
	flows := t.flows
	t.flows = false
	t.mu.Unlock()
	if !flows {
		return nil
	}
	_, err := t.ask(avSuspend, t.end<<2)
	return err
}

// finish tells the headphones that there is no more music. Without it some
// wait for the rest of it, and take no call meanwhile.
func (t *tune) finish() {
	if t.lost() {
		return
	}
	t.turn.Lock()
	defer t.turn.Unlock()
	t.wanted = false
	t.mu.Lock()
	end := t.end
	t.flows, t.over = false, true
	t.mu.Unlock()
	if end == 0 {
		return
	}
	t.limit = min(t.limit, time.Second) // They may be out of reach.
	_, _ = t.ask(avClose, end<<2)
}

// ready is true while sound may be sent.
func (t *tune) ready() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.flows
}

// lost is true if the stream has to be set up again.
func (t *tune) lost() bool {
	select {
	case <-t.gone:
		return true
	default:
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.over
}

// musicHead is the size of what stands before the frames in a packet: a
// header of RTP, and one byte with the number of frames.
const musicHead = 13

// musicPacket begins a packet. The time counts samples.
func musicPacket(dst []byte, seq uint16, at uint32, frames int) []byte {
	dst = append(dst[:0], 0x80, 96)
	dst = binary.BigEndian.AppendUint16(dst, seq)
	dst = binary.BigEndian.AppendUint32(dst, at)
	return append(dst, 0, 0, 0, 1, byte(frames))
}

// framesIn is how many frames of this size go into one packet. Four bits can
// count up to 15, which is 40 ms of sound.
func framesIn(packet, frame int) int {
	return min((packet-musicHead)/frame, 15)
}
