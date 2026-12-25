package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	sound "discodle/internal/audio"
)

// headset is a call with a Bluetooth headset: its control connection, and one
// audio link in both directions. The microphone of a headset sends as long as
// that link exists. While it is closed here, its packets are thrown away as
// they are, and nothing decodes them.
type headset struct {
	t      takeover
	serial *os.File
	sco    int // the socket of the audio link, or -1
	size   int // of a packet
	codec  int
	gone   chan struct{} // the control connection is lost
	once   sync.Once
	closed func()

	mu   sync.Mutex // gate, which also writes to serial
	gate *gateway

	ear  sync.Mutex // held while something recorded exists
	open bool
	in   msbcDecoder
	pcm  []int16

	out   msbcEncoder
	queue []byte
	next  []int16
	count struct{ got, made, dropped int }
}

// openHeadset takes Bluetooth over and connects the headset that the Kindle
// is paired with. Closing the device gives Bluetooth back.
func openHeadset(ctx context.Context, chip *loan, trace func(string), button, closed func()) (h *headset, err error) {
	h = &headset{t: takeover{loan: chip, trace: trace}, sco: -1, gone: make(chan struct{}), closed: closed}
	if err := h.t.begin(ctx); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			h.closed = func() {}
			err = errors.Join(err, h.Close())
			h = nil
		}
	}()
	var hf, hs service
	for try := 0; ; try++ {
		if hf, hs, err = h.t.services(ctx); err == nil {
			break
		}
		// The headset may still be saying goodbye to the old connection.
		if try == 3 || ctx.Err() != nil {
			return h, err
		}
		h.t.step("headset not ready yet: %v", err)
		if err := rest(ctx, 1500*time.Millisecond); err != nil {
			return h, err
		}
	}
	h.t.step("hands-free channel %d version %x features %x, headset channel %d version %x",
		hf.channel, hf.version, hf.features, hs.channel, hs.version)
	switch {
	case hf.channel != 0:
		err = h.handsFree(ctx, hf, button)
	case hs.channel != 0:
		err = h.plain(ctx, hs, button)
	default:
		err = errors.New("audio: the headset has no microphone profile")
	}
	if err != nil {
		return h, err
	}
	go h.listen()
	h.t.step("audio link is up: codec %d, packets of %d bytes", h.codec, h.size)
	return h, nil
}

func (h *headset) dial(ctx context.Context, channel uint8, wideband bool, button func()) error {
	conn, err := dialRFCOMM(ctx, h.t.peer.addr, channel)
	if err != nil {
		return fmt.Errorf("%w: control connection: %w", errAway, err)
	}
	h.serial = conn
	h.gate = newGateway(wideband, func(s string) error {
		_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, err := conn.Write([]byte("\r\n" + s + "\r\n"))
		return err
	})
	h.gate.button = button
	return nil
}

// until reads and answers commands until a condition holds.
func (h *headset) until(limit time.Duration, done func() bool) error {
	end := time.Now().Add(limit)
	b := make([]byte, 512)
	for !done() {
		_ = h.serial.SetReadDeadline(end)
		n, err := h.serial.Read(b)
		if err != nil {
			return err
		}
		if err := h.gate.feed(b[:n]); err != nil {
			return err
		}
	}
	return nil
}

func (h *headset) handsFree(ctx context.Context, s service, button func()) error {
	if err := h.dial(ctx, s.channel, true, button); err != nil {
		return err
	}
	if err := h.until(10*time.Second, func() bool { return h.gate.ready }); err != nil {
		return fmt.Errorf("audio: hands-free set-up: %w", err)
	}
	h.t.step("hands-free ready: features %x, codecs %v", h.gate.features, h.gate.codecs)
	// Some headsets send a few more settings first.
	_ = h.until(400*time.Millisecond, func() bool { return false })
	if err := h.gate.callActive(true); err != nil {
		return err
	}
	if !h.gate.negotiates() {
		return h.link(ctx, codecCVSD)
	}
	want := h.gate.prefer()
	for {
		err := h.gate.propose(want)
		if err == nil {
			err = h.until(4*time.Second, func() bool { return h.gate.chosen == want })
		}
		if err != nil {
			return fmt.Errorf("audio: no agreement on a codec: %w", err)
		}
		if err = h.link(ctx, want); err == nil || want == codecCVSD || ctx.Err() != nil {
			return err
		}
		// Every headset can do the older codec.
		h.t.step("trying narrow band: %v", err)
		want = codecCVSD
	}
}

// plain is the older Headset Profile, which has no set-up at all.
func (h *headset) plain(ctx context.Context, s service, button func()) error {
	if err := h.dial(ctx, s.channel, false, button); err != nil {
		return err
	}
	return h.link(ctx, codecCVSD)
}

func (h *headset) link(ctx context.Context, codec int) (err error) {
	voice := uint16(voiceCVSD)
	if codec == codecMSBC {
		voice = voiceTransparent
	}
	if h.sco, h.size, err = dialSCO(ctx, h.t.local, h.t.peer.addr, voice); err != nil {
		return fmt.Errorf("audio: no audio link: %w", err)
	}
	h.codec, h.size = codec, min(h.size&^1, msbcPacket)
	return nil
}

// listen answers the headset during the call.
func (h *headset) listen() {
	defer close(h.gone)
	b := make([]byte, 512)
	_ = h.serial.SetReadDeadline(time.Time{})
	for {
		n, err := h.serial.Read(b)
		if err != nil {
			return
		}
		h.mu.Lock()
		err = h.gate.feed(b[:n])
		h.mu.Unlock()
		if err != nil {
			return
		}
	}
}

func (h *headset) rate() int {
	if h.codec == codecMSBC {
		return 16000
	}
	return 8000
}

func (h *headset) Format() sound.Format { return sound.Format{Rate: h.rate(), Channels: 1} }
func (h *headset) Microphone() int      { return h.rate() }

func (h *headset) Listen(open bool) {
	h.ear.Lock()
	defer h.ear.Unlock()
	if h.open = open; !open {
		clear(h.in.buf[:cap(h.in.buf)])
		h.in = msbcDecoder{}
		clear(h.pcm[:cap(h.pcm)])
	}
}

// Run is woken by every packet, more than a hundred times a second. The chip
// has no room for a late one, so nothing else may keep it waiting.
func (h *headset) Run(ctx context.Context, fill, heard func([]int16)) error {
	defer hurry()()
	b := make([]byte, 512)
	pace := pacer{packet: time.Duration(h.size/2) * time.Second / 8000}
	if h.codec == codecMSBC {
		pace.packet = time.Duration(h.size) * (msbcSamples * time.Second / 16000) / msbcPacket
	}
	last := time.Now()
	defer func() {
		h.t.step("%d packets came in, %d were made up, %d did not get out", h.count.got, h.count.made, h.count.dropped)
	}()
	p := []unix.PollFd{{Fd: int32(h.sco), Events: unix.POLLIN}}
	for ctx.Err() == nil {
		if _, err := unix.Poll(p, 100); err != nil && err != unix.EINTR {
			return sound.ErrLost
		}
		got := 0
		for {
			n, err := unix.Read(h.sco, b)
			if err == unix.EAGAIN || err == unix.EINTR {
				break
			}
			if err != nil || n <= 0 {
				return sound.ErrLost
			}
			got++
			h.hear(b[:n], heard)
		}
		now := time.Now()
		if got == 0 {
			select {
			case <-h.gone:
				return sound.ErrLost
			default:
			}
			if now.Sub(last) > 4*time.Second {
				if h.count.got == 0 {
					// The headset accepted the link and does not use it.
					return fmt.Errorf("%w: nothing came in", sound.ErrNoMicrophone)
				}
				return sound.ErrLost
			}
			continue
		}
		last = now
		send, made := pace.due(now, got)
		h.count.got += got
		h.count.made += made
		for range send {
			if err := h.say(fill); err != nil {
				return sound.ErrLost
			}
		}
	}
	return ctx.Err()
}

// hear passes on what one packet from the microphone holds.
func (h *headset) hear(packet []byte, heard func([]int16)) {
	h.ear.Lock()
	defer h.ear.Unlock()
	if !h.open {
		return
	}
	if h.codec == codecMSBC {
		h.in.feed(packet, heard)
		return
	}
	h.pcm = h.pcm[:0]
	for ; len(packet) >= 2; packet = packet[2:] {
		h.pcm = append(h.pcm, int16(binary.LittleEndian.Uint16(packet)))
	}
	heard(h.pcm)
}

// say sends the next packet to the earphones.
func (h *headset) say(fill func([]int16)) error {
	for len(h.queue) < h.size {
		if h.codec == codecMSBC {
			h.next = append(h.next[:0], make([]int16, msbcSamples)...)
			fill(h.next)
			var packet [msbcPacket]byte
			h.out.packet(packet[:], h.next)
			h.queue = append(h.queue, packet[:]...)
			continue
		}
		h.next = append(h.next[:0], make([]int16, h.size/2)...)
		fill(h.next)
		for _, v := range h.next {
			h.queue = binary.LittleEndian.AppendUint16(h.queue, uint16(v))
		}
	}
	_, err := unix.Write(h.sco, h.queue[:h.size])
	h.queue = h.queue[:copy(h.queue, h.queue[h.size:])]
	if err == unix.EAGAIN || err == unix.EINTR {
		h.count.dropped++
		return nil
	}
	return err
}

// hurry puts this goroutine ahead of all others, also in the eyes of the
// system. The Kindle has one processor: drawing a page or opening a picture
// must not stop the sound. The result undoes it.
func hurry() func() {
	runtime.LockOSThread()
	thread, before := unix.Gettid(), runtime.GOMAXPROCS(0)
	runtime.GOMAXPROCS(max(before, 3))
	_ = unix.Setpriority(unix.PRIO_PROCESS, thread, -12)
	return func() {
		_ = unix.Setpriority(unix.PRIO_PROCESS, thread, 0)
		runtime.GOMAXPROCS(before)
		runtime.UnlockOSThread()
	}
}

func (h *headset) Close() error {
	var err error
	h.once.Do(func() {
		if h.sco >= 0 {
			_ = unix.Close(h.sco)
		}
		if h.serial != nil {
			h.mu.Lock()
			if h.gate.ready {
				_ = h.gate.callActive(false)
			}
			h.mu.Unlock()
			_ = h.serial.Close()
		}
		err = h.t.end()
		h.closed()
	})
	return err
}
