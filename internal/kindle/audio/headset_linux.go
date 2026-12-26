package audio

import (
	"context"
	"encoding/binary"
	"fmt"
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	sound "discodle/internal/audio"
)

// headset is the sound of a call with a Bluetooth headset, one link for both
// directions. The microphone of a headset sends as long as that link exists.
// While it is closed here, its packets are thrown away as they are, and
// nothing decodes them.
type headset struct {
	line   *line
	mute   bool // it is only for listening
	sco    int  // the socket of the link, or -1
	size   int  // of a packet
	codec  int
	trace  func(string)
	once   sync.Once
	closed func()

	ear  sync.Mutex // held while something recorded exists
	open bool
	in   msbcDecoder
	pcm  []int16

	out   msbcEncoder
	queue []byte
	next  []int16
	count struct{ got, made, dropped int }
}

func (h *headset) step(format string, args ...any) { h.trace(fmt.Sprintf(format, args...)) }

// begin tells the headset that there is a call, and opens the link. The older
// profile knows no more than that link.
func (h *headset) begin(ctx context.Context, local, peer address, handsFree bool) error {
	if !handsFree {
		return h.link(ctx, local, peer, codecCVSD)
	}
	want, choose := codecCVSD, false
	if err := h.line.with(func(g *gateway) error {
		want, choose = g.prefer(), g.negotiates()
		return g.callActive(true)
	}); err != nil {
		return err
	}
	for {
		if choose {
			err := h.line.with(func(g *gateway) error { return g.propose(want) })
			if err == nil {
				err = h.line.until(ctx, codecLimit, func(g *gateway) bool { return g.chosen == want })
			}
			if err != nil {
				return fmt.Errorf("audio: no agreement on a codec: %w", err)
			}
		}
		err := h.link(ctx, local, peer, want)
		if err == nil || want == codecCVSD || ctx.Err() != nil {
			return err
		}
		// Every headset can do the older codec.
		h.step("trying narrow band: %v", err)
		want = codecCVSD
	}
}

func (h *headset) link(ctx context.Context, local, peer address, codec int) (err error) {
	voice := uint16(voiceCVSD)
	if codec == codecMSBC {
		voice = voiceTransparent
	}
	if h.sco, h.size, err = dialSCO(ctx, local, peer, voice); err != nil {
		return fmt.Errorf("audio: no audio link: %w", err)
	}
	h.codec, h.size = codec, min(h.size&^1, msbcPacket)
	h.step("audio link is up: codec %d, packets of %d bytes", h.codec, h.size)
	return nil
}

func (h *headset) rate() int {
	if h.codec == codecMSBC {
		return 16000
	}
	return 8000
}

func (h *headset) Format() sound.Format { return sound.Format{Rate: h.rate(), Channels: 1} }

func (h *headset) Microphone() int {
	if h.mute {
		return 0
	}
	return h.rate()
}

func (h *headset) Listen(open bool) {
	h.ear.Lock()
	defer h.ear.Unlock()
	if h.open = open && !h.mute; !h.open {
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
		h.step("%d packets came in, %d were made up, %d did not get out", h.count.got, h.count.made, h.count.dropped)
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
			if h.line.lost() {
				return sound.ErrLost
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

// Close ends the call, but leaves the headset connected.
func (h *headset) Close() error {
	h.once.Do(func() {
		if h.sco >= 0 {
			_ = unix.Close(h.sco)
		}
		_ = h.line.with(func(g *gateway) error {
			if !g.ready {
				return nil
			}
			return g.callActive(false)
		})
		h.closed()
	})
	return nil
}
