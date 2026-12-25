package voice

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"
)

func dialer(agent string) func(context.Context, string) (*websocket.Conn, error) {
	d := websocket.Dialer{HandshakeTimeout: 12 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	return func(ctx context.Context, url string) (*websocket.Conn, error) {
		ws, response, err := d.DialContext(ctx, url, http.Header{"User-Agent": {agent}})
		if err != nil && response != nil && response.Body != nil {
			response.Body.Close()
		}
		return ws, err
	}
}

const (
	pingEvery  = 5 * time.Second
	deafAfter  = 4 // unanswered pings on a path that worked before
	quietAfter = 200 * time.Millisecond
)

// unplug closes what is left of a greeting that came to nothing.
func (c *Conn) unplug() {
	if l := c.line.Swap(nil); l != nil {
		l.sock.Close()
	}
}

// open connects the packet side to where the greeting points.
func (c *Conn) open(ctx context.Context, data []byte) error {
	if c.described {
		return nil // Not in the middle of a session.
	}
	var d struct {
		SSRC  uint32   `json:"ssrc"`
		IP    string   `json:"ip"`
		Port  int      `json:"port"`
		Modes []string `json:"modes"`
	}
	ip := net.IP(nil)
	if json.Unmarshal(data, &d) == nil {
		ip = net.ParseIP(d.IP)
	}
	if ip == nil || d.Port <= 0 || d.Port > 65535 || d.SSRC == 0 {
		c.detail("WS ready")
		return ErrRefused
	}
	mode, err := pickMode(d.Modes)
	if err != nil {
		c.detail("No common encryption")
		return ErrRefused
	}
	c.unplug()
	c.mu.Lock()
	c.ssrc = d.SSRC
	c.mu.Unlock()
	sock, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: ip, Port: d.Port})
	if err != nil {
		c.detail("UDP dial")
		return errLost
	}
	c.trace("greeting accepted, mode " + mode)
	l := &line{sock: sock}
	c.line.Store(l) // Not used before the keys arrive.
	c.tasks.Add(1)
	go func() {
		defer c.tasks.Done()
		at, err := discover(ctx, sock, d.SSRC)
		switch {
		case ctx.Err() != nil || c.line.Load() != l:
			// The greeting has started over since then.
		case err != nil:
			c.detail("UDP blocked")
			c.fail(ErrStale)
		default:
			_ = c.send(opSelectProtocol, map[string]any{"protocol": "udp",
				"data":   map[string]any{"address": at.address, "port": at.port, "mode": mode},
				"codecs": []any{map[string]any{"name": "opus", "type": "audio", "priority": 1000, "payload_type": opusType}}})
		}
	}()
	return nil
}

func (c *Conn) fail(err error) {
	select {
	case c.broken <- err:
	default:
	}
}

func discover(ctx context.Context, sock *net.UDPConn, ssrc uint32) (place, error) {
	b := make([]byte, mostPacket)
	for range 8 {
		if _, err := sock.Write(discovery(ssrc)); err != nil && ctx.Err() != nil {
			return place{}, ctx.Err()
		}
		until := time.Now().Add(700 * time.Millisecond)
		_ = sock.SetReadDeadline(until)
		for time.Now().Before(until) {
			n, err := sock.Read(b)
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return place{}, net.ErrClosed
			}
			if err != nil {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			if p, ok := discovered(b[:n]); ok {
				return p, nil
			}
		}
	}
	return place{}, errLost
}

// describe takes the keys. From here on sound can flow.
func (c *Conn) describe(ctx context.Context, data []byte) error {
	var d struct {
		Mode    string `json:"mode"`
		Key     []int  `json:"secret_key"`
		Version uint16 `json:"dave_protocol_version"`
	}
	l := c.line.Load()
	if json.Unmarshal(data, &d) != nil || len(d.Key) != 32 || l == nil {
		c.detail("WS description")
		return ErrRefused
	}
	if l.out.aead != nil {
		return nil // A second description would restart the counters.
	}
	key := make([]byte, len(d.Key))
	for i, v := range d.Key {
		key[i] = byte(v)
	}
	aead, err := newCipher(d.Mode, key)
	if err != nil {
		c.detail("No common encryption")
		return ErrRefused
	}
	clear(key)
	l.in = incoming{aead: aead}
	l.out = outgoing{aead: aead, ssrc: c.ssrc}
	c.described = true
	c.trace("described, DAVE version " + strconv.Itoa(int(d.Version)))
	c.dave.do(func() { c.dave.choose(d.Version) })
	// Without one of these the server neither sends nor accepts sound.
	if err := c.announce(false); err != nil {
		return errLost
	}
	c.tasks.Add(2)
	go c.listen(ctx, l)
	go c.speak(ctx, l)
	c.set(func(i *Info) { i.State, i.Detail = Connected, "" })
	return nil
}

// listen receives packets until the socket is closed.
func (c *Conn) listen(ctx context.Context, l *line) {
	defer c.tasks.Done()
	b, plain := make([]byte, mostPacket), make([]byte, mostPacket)
	var asked time.Time
	var number uint32
	answered, missed := false, 0
	for ctx.Err() == nil {
		if now := time.Now(); now.Sub(asked) >= pingEvery {
			if missed++; answered && missed > deafAfter {
				c.detail("UDP lost")
				c.fail(ErrStale)
				return
			}
			number++
			asked = now
			_, _ = l.sock.Write(ping(number))
		}
		_ = l.sock.SetReadDeadline(time.Now().Add(pingEvery / 5))
		n, err := l.sock.Read(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			// The path can be gone for a moment, for example without Wi-Fi.
			var timeout net.Error
			if !errors.As(err, &timeout) || !timeout.Timeout() {
				select {
				case <-time.After(200 * time.Millisecond):
				case <-ctx.Done():
				}
			}
			continue
		}
		if got, ok := pong(b[:n]); ok {
			if got == number {
				c.measured(time.Since(asked), true)
			}
			answered, missed = true, 0
			continue
		}
		s, ok := l.in.open(b[:n])
		if !ok {
			continue
		}
		missed = min(missed, 1)
		c.hear(s, plain)
	}
}

// hear undoes the end-to-end encryption and passes the sound on.
func (c *Conn) hear(s sound, plain []byte) {
	c.mu.Lock()
	who := c.speakers[s.ssrc]
	user := ""
	if who != nil {
		user = who.user
	}
	c.mu.Unlock()
	if user == "" {
		return // The server will introduce them in a moment.
	}
	n := 0
	if len(s.frame) > 0 {
		if n = c.dave.open(user, plain, s.frame); n == 0 {
			return
		}
	}
	c.mu.Lock()
	if who = c.speakers[s.ssrc]; who != nil {
		switch {
		case n > 0 && n < len(silence), bytes.Equal(plain[:n], silence):
			who.last = time.Time{} // This is how clients end a sentence.
		case n > 0:
			who.last = time.Now()
		}
		// Under the lock, so that nobody who left is brought back.
		c.sink.Push(s.ssrc, s.seq, plain[:n])
	}
	c.mu.Unlock()
}

// Send says one coded frame of 20 ms. It never waits: what does not fit into
// the queue any more is too late anyway.
func (c *Conn) Send(frame []byte) {
	select {
	case c.out <- said{append([]byte(nil), frame...), c.hushes.Load()}:
	default:
	}
}

// Pause ends the sentence after everything that is queued.
func (c *Conn) Pause() {
	select {
	case c.out <- said{}:
	default: // It also ends by itself when nothing follows.
	}
}

// Hush throws away what was not sent yet and ends the sentence. When it
// returns, nothing that was recorded before goes out any more.
func (c *Conn) Hush() {
	c.hushes.Add(1)
	c.lips.Lock()
	defer c.lips.Unlock()
	for {
		select {
		case <-c.out:
		default:
			c.Pause()
			return
		}
	}
}

var silence = []byte{0xf8, 0xff, 0xfe}

func (c *Conn) speak(ctx context.Context, l *line) {
	defer c.tasks.Done()
	sealed, packet := make([]byte, mostPacket), make([]byte, 0, mostPacket)
	transmit := func(frame []byte) {
		l.out.stamp += frameClock
		if len(frame) > mostPacket-200 {
			return
		}
		n := c.dave.seal(sealed, frame)
		if n == 0 {
			return // Nobody could decrypt it yet.
		}
		l.out.seq++
		packet = l.out.packet(packet[:0], sealed[:n])
		// Without Wi-Fi the packets pile up in the system. One more is too
		// late anyway, and somebody may be waiting for Hush.
		_ = l.sock.SetWriteDeadline(time.Now().Add(frameTime))
		_, _ = l.sock.Write(packet)
		_ = l.sock.SetWriteDeadline(time.Time{})
	}
	// say is for what was recorded, unless there was a Hush since then. The
	// goroutine may have waited for the gateway with the frame in its hands.
	say := func(s said) {
		c.lips.Lock()
		defer c.lips.Unlock()
		if s.hushes == c.hushes.Load() && ctx.Err() == nil {
			transmit(s.frame)
		}
	}
	quiet := time.NewTimer(quietAfter)
	defer quiet.Stop()
	talking := false
	last := time.Now()
	for {
		var next said
		select {
		case <-ctx.Done():
			return
		case next = <-c.out:
		case <-quiet.C:
		}
		if next.frame != nil {
			if !talking {
				talking = true
				_ = c.announce(true)
				// The clock of the packets goes on during a pause.
				l.out.stamp += uint32(time.Since(last)/frameTime) * frameClock
			}
			say(next)
			last = time.Now()
			quiet.Reset(quietAfter)
			continue
		}
		if !talking {
			continue
		}
		// Tells the others' decoders that the end is intended.
		for range 5 {
			transmit(silence)
			select {
			case <-ctx.Done():
				return
			case <-time.After(frameTime):
			}
		}
		talking, last = false, time.Now()
		_ = c.announce(false)
	}
}
