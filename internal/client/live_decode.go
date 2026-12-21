package client

import (
	"bufio"
	"compress/zlib"
	"errors"
	"io"
	"strings"

	"github.com/gorilla/websocket"
)

const (
	liveWireLimit     = 64 << 20
	liveInflatedLimit = 16 << 20 // ordinary dispatches, not startup snapshots
)

var (
	errLiveCompression = errors.New("invalid Gateway compression")
	errLiveFrame       = errors.New("invalid Gateway JSON")
)

// Record socket and decompressor failures independently. A truncated zlib
// stream can look like malformed JSON; a socket close can look like either.
type liveWire struct {
	r   io.Reader
	err error
	eof bool
}

func (w *liveWire) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if err == io.EOF {
		w.eof = true
	} else if err != nil {
		w.err = err
	}
	return n, err
}

// The socket limits wire bytes; streamLiveJSON enforces separate decoded
// limits. Do not materialize the entire READY payload at either layer.
func readLiveFrame(conn *websocket.Conn, frame *liveFrame) error {
	kind, r, err := conn.NextReader()
	if err != nil {
		return err
	}
	wire := &liveWire{r: r}
	next := liveFrame{Op: -1}
	if kind == websocket.BinaryMessage {
		buf := bufio.NewReader(wire) // io.ByteReader prevents zlib over-read.
		first, peekErr := buf.Peek(1)
		switch {
		case peekErr != nil:
			err = errLiveFrame
		case strings.IndexByte(" \r\n\t{[", first[0]) >= 0:
			err = streamLiveJSON(buf, &next)
		default:
			err = streamLiveZlib(buf, &next)
		}
	} else {
		err = streamLiveJSON(wire, &next)
	}
	if wire.err != nil {
		return wire.err
	}
	if err != nil {
		return err
	}
	if !wire.eof || next.Op < 0 {
		return errLiveFrame
	}
	*frame = next
	return nil
}

// Per-message compression uses a fresh zlib stream for each binary packet.
// A complete JSON value alone is not enough: EOF validates the zlib checksum.
func streamLiveZlib(buf *bufio.Reader, frame *liveFrame) error {
	z, err := zlib.NewReader(buf)
	if err != nil {
		return errLiveCompression
	}
	decoded := &liveWire{r: z}
	err = streamLiveJSON(decoded, frame)
	closeErr := z.Close()
	if errors.Is(err, errLiveInflatedLimit) {
		return errLiveInflatedLimit // Never drain the rest of an oversized stream.
	}
	if decoded.err != nil || closeErr != nil {
		return errLiveCompression
	}
	if err != nil {
		return errLiveFrame
	}
	if _, err := buf.ReadByte(); !decoded.eof || err != io.EOF {
		return errLiveCompression // Trailing data or a second zlib member.
	}
	return nil
}
