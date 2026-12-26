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

// One reader goroutine owns this scratch for the life of one socket. Never
// pool it across sessions. Frames sent to the worker must own their data:
// the reader can already be filling the buffer with the following packet.
type liveDecoder struct {
	wire, decoded liveWire
	buf           bufio.Reader
	z             io.ReadCloser
	prefix        []byte
}

// The socket limits wire bytes; readJSON enforces separate decoded limits.
func (d *liveDecoder) readFrame(conn *websocket.Conn, frame *liveFrame) error {
	kind, r, err := conn.NextReader()
	if err != nil {
		return err
	}
	return d.decode(kind, r, frame)
}

func (d *liveDecoder) decode(kind int, r io.Reader, frame *liveFrame) error {
	d.wire = liveWire{r: r}
	next := liveFrame{Op: -1}
	var err error
	if kind == websocket.BinaryMessage {
		d.buf.Reset(&d.wire) // io.ByteReader prevents zlib over-read.
		first, peekErr := d.buf.Peek(1)
		switch {
		case peekErr != nil:
			err = errLiveFrame
		case strings.IndexByte(" \r\n\t{[", first[0]) >= 0:
			err = d.readJSON(&d.buf, &next)
		default:
			err = d.readZlib(&next)
		}
	} else {
		err = d.readJSON(&d.wire, &next)
	}
	if d.wire.err != nil {
		return d.wire.err
	}
	if err != nil {
		return err
	}
	if !d.wire.eof || next.Op < 0 {
		return errLiveFrame
	}
	*frame = next
	return nil
}

// Reset starts an independent zlib stream, reusing storage, not history.
// A complete JSON value alone is not enough: EOF validates the checksum.
func (d *liveDecoder) readZlib(frame *liveFrame) error {
	var err error
	if d.z == nil {
		d.z, err = zlib.NewReader(&d.buf)
	} else {
		err = d.z.(zlib.Resetter).Reset(&d.buf, nil)
	}
	if err != nil {
		return errLiveCompression
	}
	d.decoded = liveWire{r: d.z}
	err = d.readJSON(&d.decoded, frame)
	closeErr := d.z.Close()
	if errors.Is(err, errLiveInflatedLimit) {
		return errLiveInflatedLimit // Never drain the rest of an oversized stream.
	}
	if d.decoded.err != nil || closeErr != nil {
		return errLiveCompression
	}
	if err != nil {
		return errLiveFrame
	}
	if _, err := d.buf.ReadByte(); !d.decoded.eof || err != io.EOF {
		return errLiveCompression // Trailing data or a second zlib member.
	}
	return nil
}
