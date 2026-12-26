package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

// radio is Bluetooth in the hands of this program, from the first sound of a
// call to its end. The chip is taken over once, and one headset stays
// connected. There are two ways to use it: like a music player, which sounds
// good but leaves the microphone out, and like a telephone, with both
// directions. Changing between them takes about a second, because neither the
// chip nor the headset has to begin anew.
type radio struct {
	t      takeover
	button func()
	life   context.Context // of this radio

	before address   // the headset that the firmware was connected to
	deaf   time.Time // until then that one still believes in the old link
	quiet  time.Time // until then nobody is called, so that somebody may call
	next   int       // whose turn it is to be called

	admitted []bond // may connect by themselves
	peer     bond   // the connected headset
	linked   bool   // there is one
	handle   uint16 // of the connection to it

	sings        bool    // it can play music
	phone, plain service // how it takes calls: hands-free, or the older way
	tune         *tune
	pipe         int // the channel for the sound of music, or -1
	size         int // of a packet there

	// The telephone part is connected in the background, while music plays
	// already. line belongs to that goroutine until greeted is closed.
	greeted chan struct{}
	enough  context.CancelFunc // ends that attempt
	line    *line
}

const (
	psmServices    = 1
	psmMusic       = 25
	hciSupervision = 0x0c37

	// A headset that lost the Kindle without a goodbye notices it after about
	// five seconds. Until then it neither calls nor hears a call.
	unaware = 6 * time.Second
	// Between two calls the headset gets a chance to call by itself, since
	// neither side hears the other while it calls.
	earshot   = 1500 * time.Millisecond
	mostPages = 2 // for one search

	setupLimit = 10 * time.Second // for the telephone part
	codecLimit = 4 * time.Second
)

var errNoPhone = errors.New("audio: the headset has no microphone profile")

// openRadio takes Bluetooth over. It is given back by close, or already if
// that fails.
func openRadio(life context.Context, chip *loan, trace func(string), button func()) (*radio, error) {
	r := &radio{t: takeover{loan: chip, trace: trace}, button: button, life: life, pipe: -1}
	err := r.t.begin(life)
	if err == nil && r.t.early {
		r.before, r.deaf = r.t.bonds[0].addr, r.t.began.Add(unaware)
	}
	return r, err
}

func (r *radio) step(format string, args ...any) { r.t.step(format, args...) }

// close ends every connection in good order and gives the chip back.
func (r *radio) close() error {
	r.forget()
	return r.t.end()
}

// forget lets go of the headset.
func (r *radio) forget() {
	r.hangUp()
	r.silence()
	if r.linked {
		_ = r.t.ctl.drop(r.peer.addr)
	}
	r.linked, r.peer, r.sings, r.phone, r.plain = false, bond{}, false, service{}, service{}
}

// silence closes the channels for music.
func (r *radio) silence() {
	if r.tune != nil {
		r.tune.finish()
	}
	if r.pipe >= 0 {
		_ = unix.Close(r.pipe)
		r.pipe = -1
	}
	if r.tune != nil {
		r.tune.close()
		r.tune = nil
	}
}

// hangUp closes the connection to the telephone part.
func (r *radio) hangUp() {
	if r.greeted != nil {
		r.enough()
		<-r.greeted
		r.greeted = nil
	}
	if r.line != nil {
		r.line.close()
		r.line = nil
	}
}

// connect makes sure that one of these headsets is connected; the first is the
// favourite. With search they are called. Without, this waits until one of
// them calls by itself, as most do when they are switched on.
func (r *radio) connect(ctx context.Context, wanted []bond, search bool) error {
	if r.linked {
		if r.t.ctl.connected(r.peer.addr) && slices.ContainsFunc(wanted, func(b bond) bool { return b.addr == r.peer.addr }) {
			return nil
		}
		r.forget()
	}
	if err := r.admit(wanted); err != nil {
		return err
	}
	peer, err := r.find(ctx, wanted, search)
	if err != nil {
		return err
	}
	r.peer, r.linked = peer, true
	// While it is connected, only this one needs to find the way back.
	_ = r.admit([]bond{peer})
	return nil
}

// admit decides who may connect to the Kindle. The chip listens as long as one
// of them is missing.
func (r *radio) admit(who []bond) (err error) {
	for _, b := range r.admitted {
		if !slices.Contains(who, b) {
			err = errors.Join(err, r.t.ctl.admit(b.addr, false))
		}
	}
	for _, b := range who {
		if !slices.Contains(r.admitted, b) {
			err = errors.Join(err, r.t.ctl.admit(b.addr, true))
		}
	}
	r.admitted = slices.Clone(who)
	return err
}

// find takes turns in listening and calling. The favourite is called first.
func (r *radio) find(ctx context.Context, wanted []bond, search bool) (b bond, err error) {
	hear := func(d time.Duration) error {
		if b, err = r.t.ctl.arrival(ctx, d, wanted); err == nil {
			r.step("the headset called")
			err = r.ask(ctx, b)
		}
		return err
	}
	r.t.ctl.eager(search)
	for !search {
		if hear(24*time.Hour) == nil || errors.Is(err, io.ErrClosedPipe) || rest(ctx, earshot) != nil {
			return b, err
		}
	}
	for range mostPages {
		who, until := wanted[r.next%len(wanted)], r.quiet
		if who.addr == r.before && r.deaf.After(until) {
			until = r.deaf // Before that a call would be in vain.
		}
		if hear(max(time.Until(until), 0)) == nil || ctx.Err() != nil {
			break
		}
		r.step("calling headset %d of %d", r.next%len(wanted)+1, len(wanted))
		// If both sides call at the same moment, the kernel loses track.
		_ = r.admit(nil)
		b, err = who, r.ask(ctx, who)
		_ = r.admit(wanted)
		if err == nil || ctx.Err() != nil {
			break
		}
		r.step("no answer: %v", err)
		r.next++
		r.quiet = time.Now().Add(earshot)
	}
	if err == nil {
		r.next = 0
	}
	return b, err
}

// ask finds out what the headset can do. If it is not connected, this calls it.
func (r *radio) ask(ctx context.Context, peer bond) error {
	conn, err := pollable(dialL2CAP(ctx, peer.addr, psmServices, nil))
	if err != nil {
		return fmt.Errorf("%w: %w", errAway, err)
	}
	defer conn.Close()
	if err := r.watch(conn); err != nil {
		r.step("a loss is noticed late: %v", err)
	}
	if r.sings, r.phone, r.plain, err = services(conn); err != nil {
		return err
	}
	r.step("the headset is there: music %v, hands-free channel %d version %x features %x, headset channel %d version %x",
		r.sings, r.phone.channel, r.phone.version, r.phone.features, r.plain.channel, r.plain.version)
	return nil
}

// watch has the chip give up a headset that is out of reach after five
// seconds. By default that takes 20, in which it cannot come back either.
func (r *radio) watch(conn *os.File) (err error) {
	if r.handle, err = handleOf(conn); err != nil {
		return err
	}
	const slots = 8000 // of 625 µs
	p := binary.LittleEndian.AppendUint16(nil, r.handle)
	return hciCommand(r.t.index, hciSupervision, binary.LittleEndian.AppendUint16(p, slots))
}

// hasten has the chip send music in time although it also has to serve the
// Wi-Fi with the same antenna. Phones with a chip of this make do the same.
func (r *radio) hasten() {
	const high = 0xff
	if err := hciCommand(r.t.index, vscPriority, append(binary.LittleEndian.AppendUint16(nil, r.handle), high)); err != nil {
		r.step("music has no priority: %v", err)
	}
}

// services asks the headset whether it plays music and how it can carry a call.
func services(conn *os.File) (music bool, handsFree, headset service, err error) {
	id := uint16(0)
	ask := func(uuid uint16) []byte {
		var records, cont []byte
		id++
		for range 16 {
			if err != nil {
				break
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err = conn.Write(sdpQuery(id, uuid, cont)); err != nil {
				break
			}
			b, n := make([]byte, 2048), 0
			if n, err = conn.Read(b); err != nil {
				break
			}
			var part, next []byte
			if part, next, err = sdpAnswer(id, b[:n]); err != nil {
				break
			}
			records = append(records, part...)
			if cont = append([]byte(nil), next...); len(cont) == 0 {
				break
			}
		}
		return records
	}
	music = anyRecord(ask(uuidSink))
	handsFree, _ = findService(ask(uuidHandsFree))
	headset, _ = findService(ask(uuidHeadset))
	return music, handsFree, headset, err
}

// play opens the way for music.
func (r *radio) play(ctx context.Context, closed func()) (*music, error) {
	if !r.sings {
		return nil, errNoMusic
	}
	if r.tune != nil && r.tune.lost() {
		r.silence()
	}
	if r.tune == nil {
		if err := r.tuneIn(ctx); err != nil {
			r.silence()
			return nil, err
		}
	}
	// Right after a call some headphones need a moment before they play.
	err := r.tune.start()
	for try := 0; errors.Is(err, errRefusal) && !r.tune.lost() && try < 6 && rest(ctx, 300*time.Millisecond) == nil; try++ {
		err = r.tune.start()
	}
	if err != nil {
		r.silence()
		return nil, fmt.Errorf("audio: music does not start: %w", err)
	}
	m := &music{tune: r.tune, pipe: r.pipe, code: musicEncoder{pool: r.tune.pool}, trace: r.t.trace, closed: closed}
	m.frames = framesIn(r.size, m.code.size())
	if m.frames < 1 {
		r.silence()
		return nil, fmt.Errorf("%w: packets of %d bytes", errNoMusic, r.size)
	}
	r.step("music can flow: %d bits in a block, %d frames in a packet", m.code.pool, m.frames)
	r.greet()
	return m, nil
}

func (r *radio) tuneIn(ctx context.Context) error {
	conn, err := dialTune(ctx, r.peer.addr)
	if err != nil {
		return fmt.Errorf("audio: no connection for music: %w", err)
	}
	r.tune = newTune(conn)
	if err := r.tune.configure(); err != nil {
		return err
	}
	if r.pipe, r.size, err = dialMusic(ctx, r.peer.addr); err != nil {
		return fmt.Errorf("audio: no channel for music: %w", err)
	}
	r.hasten()
	return nil
}

// greet connects the telephone part while music plays. Without it, turning on
// the microphone would take up to a second longer.
func (r *radio) greet() {
	if r.greeted != nil || r.line != nil || r.phone.channel == 0 && r.plain.channel == 0 {
		return
	}
	ctx, cancel := context.WithCancel(r.life)
	done := make(chan struct{})
	r.greeted, r.enough = done, cancel
	go func() {
		defer close(done)
		defer cancel()
		var err error
		if r.line, err = r.dial(ctx); err != nil {
			r.step("the telephone part is not ready: %v", err)
		}
	}()
}

// dial connects the telephone part of the headset.
func (r *radio) dial(ctx context.Context) (*line, error) {
	channel, wideband := r.phone.channel, true
	if channel == 0 {
		channel, wideband = r.plain.channel, false
	}
	if channel == 0 {
		return nil, errNoPhone
	}
	conn, err := dialRFCOMM(ctx, r.peer.addr, channel)
	if err != nil {
		return nil, fmt.Errorf("audio: control connection: %w", err)
	}
	l := newLine(conn, wideband, r.button)
	if !wideband {
		return l, nil
	}
	if err := l.until(ctx, setupLimit, func(g *gateway) bool { return g.ready }); err != nil {
		l.close()
		return nil, fmt.Errorf("audio: hands-free set-up: %w", err)
	}
	l.settle(120*time.Millisecond, 400*time.Millisecond)
	_ = l.with(func(g *gateway) error {
		r.step("hands-free ready: features %x, codecs %v", g.features, g.codecs)
		return nil
	})
	return l, nil
}

// talk opens the way for both directions, although not everybody wants to use
// the microphone. Closing the device leaves the headset connected.
func (r *radio) talk(ctx context.Context, microphone bool, closed func()) (h *headset, err error) {
	if r.greeted != nil {
		select {
		case <-r.greeted:
			r.greeted = nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if r.line != nil && r.line.lost() {
		r.hangUp()
	}
	if r.line == nil {
		if r.line, err = r.dial(ctx); err != nil {
			return nil, err
		}
	}
	// A headset does one or the other. If it does not want to pause the music,
	// that has to end.
	if r.tune != nil {
		if err := r.tune.suspend(); err != nil {
			r.step("music does not pause: %v", err)
			r.silence()
		}
	}
	h = &headset{line: r.line, mute: !microphone, sco: -1, trace: r.t.trace, closed: func() {}}
	if err := h.begin(ctx, r.t.local, r.peer.addr, r.phone.channel != 0); err != nil {
		h.Close()
		r.hangUp() // Nobody knows what state it is in.
		return nil, err
	}
	h.closed = closed
	return h, nil
}

// present is the address of the connected headset, or none.
func (r *radio) present() address {
	if r.linked && r.t.ctl.connected(r.peer.addr) {
		return r.peer.addr
	}
	return address{}
}

// blame tells a headset that cannot do something from one that is gone.
func (r *radio) blame(ctx context.Context, err error) error {
	// The kernel reports a new connection a moment late.
	if _, gone := r.t.ctl.arrival(ctx, 500*time.Millisecond, []bond{r.peer}); gone != nil {
		return fmt.Errorf("%w: %w", errAway, err)
	}
	return err
}
