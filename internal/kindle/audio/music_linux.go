package audio

import (
	"context"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	sound "discodle/internal/audio"
)

// music plays a call to headphones like a music player does. Nobody tells how
// fast the headphones really play, so the clock of the Kindle decides when a
// packet is due, and the headphones follow it, as they do with every phone.
type music struct {
	tune   *tune
	pipe   int // the channel for the sound
	frames int // in a packet
	code   musicEncoder
	trace  func(string)
	once   sync.Once
	closed func()
	count  struct{ sent, dropped, skipped int }
}

const (
	// overdue is how late the sound may become before some of it is left out.
	// Headphones keep about this much in reserve.
	overdue = 150 * time.Millisecond
	// Headphones may pause the music by themselves, for example for a call of
	// another phone. They are asked again in this rhythm.
	askEvery = 2 * time.Second
)

func (m *music) Format() sound.Format { return sound.Format{Rate: playerRate, Channels: 2} }
func (m *music) Microphone() int      { return 0 }
func (m *music) Listen(bool)          {}

func (m *music) Run(ctx context.Context, fill, _ func([]int16)) error {
	defer hurry()()
	pcm := make([]int16, 2*musicFrame*m.frames)
	packet := make([]byte, 0, musicHead+m.frames*m.code.size())
	length := time.Duration(m.frames*musicFrame) * time.Second / playerRate
	defer func() {
		m.trace(fmt.Sprintf("%d packets sent, %d did not get out, %d left out", m.count.sent, m.count.dropped, m.count.skipped))
	}()
	var seq uint16
	var at uint32
	var asked time.Time
	p := []unix.PollFd{{Fd: int32(m.pipe)}} // only whether it is still there
	for due := time.Now(); ctx.Err() == nil; {
		// Never longer than a tenth of a second, to see when the call ends.
		if wait := min(time.Until(due), 100*time.Millisecond); wait > 0 {
			if _, err := unix.Poll(p, int((wait+time.Millisecond-1)/time.Millisecond)); err != nil && err != unix.EINTR {
				return sound.ErrLost
			}
			if p[0].Revents != 0 || m.tune.lost() {
				return sound.ErrLost
			}
			continue
		}
		now := time.Now()
		if !m.tune.ready() {
			if m.tune.lost() {
				return sound.ErrLost
			}
			if now.Sub(asked) > askEvery {
				asked = now
				go m.tune.insist()
			}
			due = now.Add(length)
			continue
		}
		for ; now.Sub(due) > overdue; due = due.Add(length) {
			m.count.skipped++
		}
		fill(pcm)
		packet = musicPacket(packet, seq, at, m.frames)
		for i := range m.frames {
			packet = m.code.frame(packet, pcm[2*musicFrame*i:])
		}
		seq, at, due = seq+1, at+uint32(m.frames*musicFrame), due.Add(length)
		switch _, err := unix.Write(m.pipe, packet); err {
		case nil:
			m.count.sent++
		case unix.EAGAIN, unix.EINTR, unix.ENOBUFS:
			m.count.dropped++ // The radio is behind. This would only be late.
		default:
			return sound.ErrLost
		}
	}
	return ctx.Err()
}

// Close pauses the music, but leaves the headphones connected.
func (m *music) Close() error {
	m.once.Do(func() {
		if err := m.tune.suspend(); err != nil {
			m.tune.close() // It is set up anew the next time.
		}
		m.closed()
	})
	return nil
}
