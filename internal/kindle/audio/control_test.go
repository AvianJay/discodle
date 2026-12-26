package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// kernel plays the other end of the management interface.
type kernel struct {
	conn net.Conn
	mu   sync.Mutex
	log  []string
	says func(index, op uint16, data []byte) (status byte, answer []byte, silent bool)
}

func newKernel(t *testing.T, says func(index, op uint16, data []byte) (byte, []byte, bool)) (*control, *kernel) {
	near, far := net.Pipe()
	k := &kernel{conn: far, says: says}
	go k.run()
	c := newControl(near)
	c.limit = time.Second
	t.Cleanup(func() { c.close(); far.Close() })
	return c, k
}

func (k *kernel) run() {
	b := make([]byte, 4096)
	for {
		n, err := k.conn.Read(b)
		if err != nil {
			return
		}
		op, index, data := binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint16(b[2:]), append([]byte(nil), b[6:n]...)
		k.mu.Lock()
		k.log = append(k.log, fmt.Sprintf("%04x@%d %s", op, int16(index), hex.EncodeToString(data)))
		k.mu.Unlock()
		status, answer, silent := k.says(index, op, data)
		if silent {
			continue
		}
		// The end of another command is none of our business.
		k.tell(mgDone, index, []byte{0xee, 0xee, 0})
		k.tell(mgDone, index, append([]byte{byte(op), byte(op >> 8), status}, answer...))
	}
}

func (k *kernel) tell(code, index uint16, data []byte) {
	b := binary.LittleEndian.AppendUint16(nil, code)
	b = binary.LittleEndian.AppendUint16(b, index)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(data)))
	_, _ = k.conn.Write(append(b, data...))
}

func (k *kernel) asked() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	log := k.log
	k.log = nil
	return log
}

func headsets(n int) (out []bond) {
	for i := range n {
		b := bond{addr: address{byte(i + 1), 2, 3, 4, 5, 6}, kind: 4}
		copy(b.key[:], bytes.Repeat([]byte{byte(0xa0 + i)}, 16))
		out = append(out, b)
	}
	return out
}

func TestControl(t *testing.T) {
	t.Parallel()
	local, looks := address{9, 8, 7, 6, 5, 4}, 0
	c, k := newKernel(t, func(index, op uint16, _ []byte) (byte, []byte, bool) {
		switch op {
		case mgIndexList: // It takes a moment until the adapter is there.
			if looks++; looks < 3 {
				return 0, []byte{0, 0}, false
			}
			return 0, []byte{2, 0, 5, 0, 3, 0}, false
		case mgInfo:
			return 0, append(local[:], make([]byte, 274)...), false
		case mgClass: // not everything has to work
			return 0x0c, nil, false
		}
		return 0, nil, false
	})
	if err := c.prepare(t.Context(), 3, local, headsets(2)); err != nil {
		t.Fatal(err)
	}
	got := k.asked()
	keys := "00020001020304050600" + "04" + strings.Repeat("a0", 16) + "00" + "02020304050600" + "04" + strings.Repeat("a1", 16) + "00"
	want := []string{"0003@-1 ", "0003@-1 ", "0003@-1 ", "0004@3 ", "0005@3 01", "000b@3 01", "0018@3 03", "0012@3 " + keys, "0009@3 00", "000e@3 020c",
		"000f@3 4b696e646c65" + strings.Repeat("00", 254)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q\nwant  %q", got, want)
	}

	c.eager(true)
	c.eager(false)
	if got := k.asked(); !reflect.DeepEqual(got, []string{"0008@3 01", "0008@3 00"}) {
		t.Errorf("asked %q", got)
	}

	peers := headsets(3)
	if err := errors.Join(c.admit(peers[1].addr, true), c.admit(peers[1].addr, false), c.drop(peers[1].addr)); err != nil {
		t.Fatal(err)
	}
	if got := k.asked(); !reflect.DeepEqual(got, []string{"0033@3 0202030405060001", "0034@3 02020304050600", "0014@3 02020304050600"}) {
		t.Errorf("asked %q", got)
	}
	// Nobody comes.
	if _, err := c.arrival(t.Context(), 20*time.Millisecond, peers); !errors.Is(err, errAway) {
		t.Errorf("%v", err)
	}
	came := make(chan bond)
	go func() {
		b, err := c.arrival(t.Context(), 5*time.Second, peers[1:])
		if err != nil {
			t.Error(err)
		}
		came <- b
	}()
	event := func(b bond, kind byte) []byte { return append(b.addr[:], kind, 0, 0, 0, 0, 0, 0) }
	k.tell(mgConnected, 5, event(peers[1], 0)) // at another adapter
	k.tell(mgConnected, 3, event(peers[1], 1)) // a device of another sort
	k.tell(mgConnected, 3, event(peers[0], 0)) // one that is not wanted
	k.tell(mgConnected, 3, []byte{1, 2, 3})
	select {
	case b := <-came:
		t.Errorf("took %v", b.addr)
	case <-time.After(30 * time.Millisecond):
	}
	k.tell(mgConnected, 3, event(peers[2], 0))
	if b := <-came; b != peers[2] {
		t.Errorf("%+v", b)
	}
	if b, err := c.arrival(t.Context(), 0, peers); err != nil || b != peers[0] {
		t.Errorf("%+v %v", b, err)
	}
	k.tell(mgLost, 3, event(peers[0], 0))
	for c.connected(peers[0].addr) {
		time.Sleep(time.Millisecond)
	}
	if !c.connected(peers[2].addr) {
		t.Error("lost the wrong one")
	}
	// The kernel does not tell the one who ends a connection that it ended.
	if err := c.drop(peers[2].addr); err != nil || c.connected(peers[2].addr) {
		t.Errorf("still thinks that it is connected: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.arrival(ctx, time.Second, peers[:1]); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	k.tell(mgRemoved, 5, nil) // another adapter
	k.tell(mgSettings, 5, []byte{0, 0, 0, 0})
	k.tell(mgSettings, 3, []byte{0xd1, 0, 0, 0}) // has power
	if c.admit(peers[0].addr, true) != nil || c.over() {
		t.Error("gave up for nothing")
	}
	k.tell(mgConnected, 3, event(peers[0], 0))
	k.tell(mgSettings, 3, []byte{0xd0, 0, 0, 0}) // has none
	<-c.gone
	if !c.over() || c.connected(peers[0].addr) {
		t.Error("still there")
	}
	if _, err := c.arrival(t.Context(), time.Second, peers[:1]); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("%v", err)
	}
	if err := c.admit(peers[0].addr, true); err == nil {
		t.Error("the kernel is gone")
	}
}

func TestControlTrouble(t *testing.T) {
	t.Parallel()
	local := address{1}
	// The adapter has no power at first, and can go away without a warning.
	c, k := newKernel(t, nil)
	k.tell(mgSettings, noAdapter, []byte{0, 0, 0, 0})
	if c.over() {
		t.Error("gave up before the beginning")
	}
	k.tell(mgRemoved, noAdapter, nil)
	<-c.gone
	for name, tc := range map[string]struct {
		at     uint16 // the command that goes wrong
		status byte
		silent bool
		want   string
	}{
		"the keys are refused": {mgLinkKeys, 0x0d, false, "0012 refused (0d)"},
		"no power":             {mgPowered, 0x03, false, "0005 refused (03)"},
		"another adapter":      {0, 0, false, "another address"},
		"no answer":            {mgPowered, 0, true, os.ErrDeadlineExceeded.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _ := newKernel(t, func(_, op uint16, _ []byte) (byte, []byte, bool) {
				if op == tc.at {
					return tc.status, nil, tc.silent
				}
				switch op {
				case mgIndexList:
					return 0, []byte{1, 0, 0, 0}, false
				case mgInfo:
					who := local
					if tc.at == 0 {
						who[5] = 1
					}
					return 0, append(who[:], make([]byte, 274)...), false
				}
				return 0, nil, false
			})
			c.limit = 60 * time.Millisecond
			if err := c.prepare(t.Context(), 0, local, headsets(1)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v", err)
			}
		})
	}
}

// ears play the telephone part of a headset.
type ears struct{ net.Conn }

func (e ears) says(t *testing.T, s string) {
	t.Helper()
	_ = e.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if _, err := e.Write([]byte(s + "\r")); err != nil {
		t.Fatal(err)
	}
}

func (e ears) hears(t *testing.T, want string) {
	t.Helper()
	_ = e.SetReadDeadline(time.Now().Add(2 * time.Second))
	b := make([]byte, 400)
	n, err := e.Read(b)
	if got := strings.TrimSpace(string(b[:n])); err != nil || got != want {
		t.Fatalf("heard %q %v, want %q", got, err, want)
	}
}

func TestLine(t *testing.T) {
	t.Parallel()
	near, far := net.Pipe()
	pressed := make(chan struct{}, 1)
	l, e := newLine(near, true, func() { pressed <- struct{}{} }), ears{far}
	defer l.close()
	ready := make(chan error, 1)
	go func() {
		ready <- l.until(t.Context(), 5*time.Second, func(g *gateway) bool { return g.ready })
	}()
	e.says(t, "AT+BRSF=671")
	e.hears(t, "+BRSF: 512")
	e.hears(t, "OK")
	select {
	case err := <-ready:
		t.Fatal("too early", err)
	case <-time.After(20 * time.Millisecond):
	}
	e.says(t, "AT+CMER=3,0,0,1")
	e.hears(t, "OK")
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	// It is still busy with something.
	began, settled := time.Now(), make(chan time.Duration, 1)
	go func() { l.settle(80*time.Millisecond, 3*time.Second); settled <- time.Since(began) }()
	for range 3 {
		time.Sleep(40 * time.Millisecond)
		e.says(t, "AT+VGS=9")
		e.hears(t, "OK")
	}
	if d := <-settled; d < 150*time.Millisecond || d > 2*time.Second {
		t.Errorf("settled after %v", d)
	}
	if err := l.until(t.Context(), 20*time.Millisecond, func(g *gateway) bool { return g.chosen == codecMSBC }); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("%v", err)
	}
	e.says(t, "AT+CHUP")
	e.hears(t, "OK")
	<-pressed
	done := make(chan error, 1)
	go func() { done <- l.with(func(g *gateway) error { return g.callActive(true) }) }()
	e.hears(t, "+CIEV: 2,1")
	if err := <-done; err != nil || l.lost() {
		t.Errorf("%v, lost %v", err, l.lost())
	}
	far.Close()
	<-l.gone
	if err := l.until(t.Context(), time.Second, func(*gateway) bool { return false }); !errors.Is(err, io.ErrClosedPipe) || !l.lost() {
		t.Errorf("%v", err)
	}
	l.settle(time.Second, time.Second)
}
