package client

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/gorilla/websocket"
)

const liveInflatedLimit = 16 << 20

var (
	errLiveCompression = errors.New("invalid Gateway compression")
	errLiveFrame       = errors.New("invalid Gateway JSON")
)

// Preserve the underlying socket error even if zlib reports a truncated
// stream. Never propagate decompression or JSON errors containing input.
type liveWire struct {
	r   io.Reader
	err error
}

func (w *liveWire) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if err != nil && err != io.EOF {
		w.err = err
	}
	return n, err
}

// The socket enforces its own (smaller) wire limit. Discord payload
// compression is per message: some frames are still uncompressed JSON.
// This is not the connection-wide zlib-stream transport.
func readLiveFrame(conn *websocket.Conn, frame *liveFrame) error {
	kind, r, err := conn.NextReader()
	if err != nil {
		return err
	}
	var body []byte
	if kind == websocket.BinaryMessage {
		wire := &liveWire{r: r}
		buf := bufio.NewReader(wire) // io.ByteReader prevents zlib over-read.
		first, peekErr := buf.Peek(1)
		switch {
		case peekErr != nil:
			err = errLiveFrame
		case strings.IndexByte(" \r\n\t{[", first[0]) >= 0:
			body, err = livePacket(buf)
		default:
			body, err = inflateLivePacket(buf)
		}
		if wire.err != nil {
			return wire.err
		}
	} else {
		body, err = livePacket(r)
	}
	if err != nil {
		return err
	}
	frame.Op = -1
	if json.Unmarshal(body, frame) != nil || frame.Op < 0 {
		return errLiveFrame
	}
	return nil
}

func inflateLivePacket(buf *bufio.Reader) ([]byte, error) {
	z, err := zlib.NewReader(buf)
	if err != nil {
		return nil, errLiveCompression
	}
	// Reach EOF before accepting the JSON so zlib checks its trailer.
	body, readErr := livePacket(z)
	closeErr := z.Close()
	if readErr == websocket.ErrReadLimit {
		return nil, readErr
	}
	if readErr != nil || closeErr != nil {
		return nil, errLiveCompression
	}
	if _, err := buf.ReadByte(); err != io.EOF {
		return nil, errLiveCompression // Trailing data or a second stream.
	}
	return body, nil
}

// Keep small frames cheap. For a large READY, fixed-size blocks and one exact
// join avoid repeated buffer doubling or allocating 16 MiB for every packet.
// Read at most one byte past the cap, even on highly compressible input.
func livePacket(r io.Reader) ([]byte, error) {
	var blocks [][]byte
	block := make([]byte, 2048)
	total, used := 0, 0
	for {
		n, err := r.Read(block[used:])
		total, used = total+n, used+n
		if total > liveInflatedLimit {
			return nil, websocket.ErrReadLimit
		}
		if err == io.EOF {
			if len(blocks) == 0 {
				return block[:used], nil
			}
			return bytes.Join(append(blocks, block[:used]), nil), nil
		}
		if err != nil {
			return nil, err
		}
		if used == len(block) {
			blocks = append(blocks, block)
			block = make([]byte, min(32<<10, liveInflatedLimit+1-total))
			used = 0
		}
	}
}
