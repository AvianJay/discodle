package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// control is the management interface of the kernel's Bluetooth stack. The
// kernel takes commands there, and tells who comes and goes.
type control struct {
	conn  io.ReadWriteCloser // keeps messages apart
	index uint16             // of the adapter
	limit time.Duration      // for an answer

	turn sync.Mutex // one command at a time

	mu     sync.Mutex
	up     bool   // the adapter is ready
	op     uint16 // of the command that waits for its answer
	answer chan note
	here   map[address]bool // the connected headsets
	news   chan struct{}    // one came or went
	gone   chan struct{}    // closed when nothing can be asked any more
}

// note is the answer to a command.
type note struct {
	status uint8
	data   []byte
}

const (
	noAdapter = 0xffff

	mgIndexList   = 0x0003
	mgInfo        = 0x0004
	mgPowered     = 0x0005
	mgFastScan    = 0x0008
	mgBondable    = 0x0009
	mgSSP         = 0x000b
	mgClass       = 0x000e
	mgName        = 0x000f
	mgLinkKeys    = 0x0012
	mgDisconnect  = 0x0014
	mgCapability  = 0x0018
	mgAddDevice   = 0x0033
	mgForget      = 0x0034 // the opposite
	mgDone        = 0x0001 // from here on what the kernel says
	mgStatus      = 0x0002
	mgRemoved     = 0x0005
	mgSettings    = 0x0006
	mgConnected   = 0x000b
	mgLost        = 0x000c
	statusTimeout = 3 * time.Second
)

var errAway = errors.New("audio: headset not reachable")

func rest(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func newControl(conn io.ReadWriteCloser) *control {
	c := &control{conn: conn, index: noAdapter, limit: statusTimeout, here: map[address]bool{},
		news: make(chan struct{}, 1), gone: make(chan struct{})}
	go c.listen()
	return c
}

func (c *control) close() error { return c.conn.Close() }

func (c *control) listen() {
	defer close(c.gone)
	b := make([]byte, 2048)
	for {
		n, err := c.conn.Read(b)
		if err != nil {
			return
		}
		if n < 6 {
			continue
		}
		if !c.take(binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint16(b[2:]), b[6:n]) {
			return
		}
	}
}

// take returns false if the adapter is gone.
func (c *control) take(code, index uint16, data []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch code {
	case mgSettings:
		// Somebody else has switched it off. A serial port that was taken
		// away looks like that, too, and is only removed seconds later.
		return index != c.index || !c.up || len(data) == 0 || data[0]&1 != 0
	case mgRemoved:
		return index != c.index
	case mgDone, mgStatus:
		if len(data) < 3 || c.op == 0 || binary.LittleEndian.Uint16(data) != c.op {
			break
		}
		c.op = 0
		c.answer <- note{data[2], append([]byte(nil), data[3:]...)}
	case mgConnected, mgLost:
		if index != c.index || len(data) < 7 || data[6] != 0 {
			break
		}
		if who := address(data[:6]); code == mgConnected {
			c.here[who] = true
		} else {
			delete(c.here, who)
		}
		select {
		case c.news <- struct{}{}:
		default:
		}
	}
	return true
}

// over is true if the adapter does not exist any more.
func (c *control) over() bool {
	select {
	case <-c.gone:
		return true
	default:
		return false
	}
}

func (c *control) call(index, op uint16, params ...byte) ([]byte, error) {
	c.turn.Lock()
	defer c.turn.Unlock()
	answer := make(chan note, 1)
	c.mu.Lock()
	c.op, c.answer = op, answer
	c.mu.Unlock()
	b := binary.LittleEndian.AppendUint16(nil, op)
	b = binary.LittleEndian.AppendUint16(b, index)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(params)))
	if _, err := c.conn.Write(append(b, params...)); err != nil {
		return nil, fmt.Errorf("audio: management %04x: %w", op, err)
	}
	late := time.NewTimer(c.limit)
	defer late.Stop()
	select {
	case n := <-answer:
		if n.status != 0 {
			return nil, fmt.Errorf("audio: management %04x refused (%02x)", op, n.status)
		}
		return n.data, nil
	case <-c.gone:
		return nil, fmt.Errorf("audio: management %04x: %w", op, io.ErrClosedPipe)
	case <-late.C:
		return nil, fmt.Errorf("audio: management %04x: %w", op, os.ErrDeadlineExceeded)
	}
}

// prepare waits for the new adapter, checks its address and teaches it the
// pairings that the firmware's service made.
func (c *control) prepare(ctx context.Context, index uint16, local address, peers []bond) error {
	c.mu.Lock()
	c.index = index
	c.mu.Unlock()
	for until := time.Now().Add(8 * time.Second); ; {
		list, err := c.call(noAdapter, mgIndexList)
		if err != nil {
			return err
		}
		found := false
		for i := 2; i+1 < len(list); i += 2 {
			found = found || binary.LittleEndian.Uint16(list[i:]) == index
		}
		if found {
			break
		}
		if time.Now().After(until) {
			return errors.New("audio: the kernel did not start the Bluetooth adapter")
		}
		if err := rest(ctx, 50*time.Millisecond); err != nil {
			return err
		}
	}
	info, err := c.call(index, mgInfo)
	if err != nil {
		return err
	}
	if len(info) < 6 || address(info[:6]) != local {
		return errors.New("audio: the Bluetooth adapter has another address")
	}
	// Power first, or the kernel switches the adapter off again by itself.
	if _, err := c.call(index, mgPowered, 1); err != nil {
		return err
	}
	keys := []byte{0, byte(len(peers)), 0}
	for _, p := range peers {
		keys = append(keys, p.addr[:]...)
		keys = append(keys, 0, p.kind)
		keys = append(keys, p.key[:]...)
		keys = append(keys, 0)
	}
	name := make([]byte, 260)
	copy(name, "Kindle")
	for _, step := range []struct {
		op     uint16
		params []byte
		must   bool
	}{
		{mgSSP, []byte{1}, false},
		{mgCapability, []byte{3}, false}, // no input, no output
		{mgLinkKeys, keys, true},
		{mgBondable, []byte{0}, false},      // nothing new is paired here
		{mgClass, []byte{2, 3 << 2}, false}, // a phone, for hands-free headsets
		{mgName, name, false},
	} {
		if _, err := c.call(index, step.op, step.params...); err != nil && step.must {
			return err
		}
	}
	c.mu.Lock()
	c.up = true
	c.mu.Unlock()
	return nil
}

// eager has the chip listen for headsets more often. They get through sooner,
// but it takes time from the Wi-Fi.
func (c *control) eager(on bool) {
	how := byte(0)
	if on {
		how = 1
	}
	_, _ = c.call(c.index, mgFastScan, how)
}

// admit lets a headset connect to the Kindle by itself. Only those that were
// admitted can; the adapter is neither visible nor open to anybody else.
func (c *control) admit(who address, on bool) error {
	op, params := uint16(mgAddDevice), append(who[:], 0, 1)
	if !on {
		op, params = mgForget, append(who[:], 0)
	}
	_, err := c.call(c.index, op, params...)
	return err
}

// drop ends the connection in good order, so that the headset is free at once.
func (c *control) drop(who address) error {
	_, err := c.call(c.index, mgDisconnect, append(who[:], 0)...)
	// The kernel tells everybody that it is gone, except for whoever asked.
	c.mu.Lock()
	delete(c.here, who)
	c.mu.Unlock()
	return err
}

func (c *control) connected(who address) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.here[who] && !c.over()
}

// arrival waits until one of these headsets is connected.
func (c *control) arrival(ctx context.Context, limit time.Duration, peers []bond) (bond, error) {
	late := time.NewTimer(limit)
	defer late.Stop()
	for {
		for _, p := range peers {
			if c.connected(p.addr) {
				return p, nil
			}
		}
		select {
		case <-c.news:
		case <-ctx.Done():
			return bond{}, ctx.Err()
		case <-c.gone:
			return bond{}, io.ErrClosedPipe
		case <-late.C:
			return bond{}, errAway
		}
	}
}
