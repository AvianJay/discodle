package audio

import (
	"context"
	"io"
	"os"
	"sync"
	"time"
)

// line is the control connection to the telephone part of a headset. It stays
// up for the whole call, also while music is played, so that changing to the
// microphone only has to open the sound.
type line struct {
	conn lineConn
	gone chan struct{} // the connection is closed, by either side
	news chan struct{} // the headset said something

	mu   sync.Mutex // for gate, which also writes to conn
	gate *gateway
}

type lineConn interface {
	io.ReadWriteCloser
	SetWriteDeadline(time.Time) error
}

func newLine(conn lineConn, wideband bool, button func()) *line {
	l := &line{conn: conn, gone: make(chan struct{}), news: make(chan struct{}, 1)}
	l.gate = newGateway(wideband, func(s string) error {
		_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, err := conn.Write([]byte("\r\n" + s + "\r\n"))
		return err
	})
	l.gate.button = button
	go l.listen()
	return l
}

func (l *line) close() { _ = l.conn.Close() }

// listen answers the headset as long as the connection lasts.
func (l *line) listen() {
	defer close(l.gone)
	defer l.conn.Close()
	b := make([]byte, 512)
	for {
		n, err := l.conn.Read(b)
		if err != nil {
			return
		}
		l.mu.Lock()
		err = l.gate.feed(b[:n])
		l.mu.Unlock()
		if err != nil {
			return
		}
		select {
		case l.news <- struct{}{}:
		default:
		}
	}
}

func (l *line) lost() bool {
	select {
	case <-l.gone:
		return true
	default:
		return false
	}
}

// with has the gateway to itself.
func (l *line) with(do func(*gateway) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return do(l.gate)
}

// until waits for something that the headset says.
func (l *line) until(ctx context.Context, limit time.Duration, done func(*gateway) bool) error {
	late := time.NewTimer(limit)
	defer late.Stop()
	for {
		l.mu.Lock()
		ok := done(l.gate)
		l.mu.Unlock()
		if ok {
			return nil
		}
		select {
		case <-l.news:
		case <-l.gone:
			return io.ErrClosedPipe
		case <-ctx.Done():
			return ctx.Err()
		case <-late.C:
			return os.ErrDeadlineExceeded
		}
	}
}

// settle waits until the headset has nothing more to say. Some send a few
// settings after everything is set up.
func (l *line) settle(pause, limit time.Duration) {
	late := time.NewTimer(limit)
	defer late.Stop()
	for {
		select {
		case <-l.news:
		case <-l.gone:
			return
		case <-time.After(pause):
			return
		case <-late.C:
			return
		}
	}
}
