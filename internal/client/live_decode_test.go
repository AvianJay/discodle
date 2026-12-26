package client

import (
	"bytes"
	"compress/zlib"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

// Independent, synthetic Gateway payloads. Nothing here dials Discord or
// prints decoded frames or the underlying socket errors.
func compressedPacket(t testing.TB, payload string, padding int) []byte {
	t.Helper()
	var out bytes.Buffer
	z, err := zlib.NewWriterLevel(&out, zlib.BestSpeed)
	if err != nil {
		t.Fatal("could not create test writer")
	}
	if _, err := z.Write([]byte(payload)); err != nil {
		t.Fatal("could not write test packet")
	}
	chunk := bytes.Repeat([]byte{' '}, 32<<10)
	for padding > 0 {
		n := min(len(chunk), padding)
		if _, err := z.Write(chunk[:n]); err != nil {
			t.Fatal("could not pad test packet")
		}
		padding -= n
	}
	if z.Close() != nil {
		t.Fatal("could not finalize compressed packet")
	}
	return out.Bytes()
}

func TestLivePacketEncoding(t *testing.T) {
	client, server := loopbackGateway(t)
	client.SetReadLimit(liveWireLimit)
	var decoder liveDecoder
	hello := compressedPacket(t, testHello, 0)
	corrupt := bytes.Clone(hello)
	corrupt[len(corrupt)-1] ^= 1
	for _, tc := range []struct {
		kind int
		body []byte
		want error
	}{
		{websocket.TextMessage, []byte(testHello), nil},
		{websocket.BinaryMessage, hello, nil},
		{websocket.BinaryMessage, compressedPacket(t, testHello, 97<<10), nil},
		{websocket.BinaryMessage, []byte(" \r\n\t" + testHello), nil},
		{websocket.BinaryMessage, corrupt, errLiveCompression},
		{websocket.BinaryMessage, hello[:len(hello)-1], errLiveCompression},
		{websocket.BinaryMessage, hello[:len(hello)/2], errLiveCompression},
		{websocket.BinaryMessage, append(bytes.Clone(hello), hello...), errLiveCompression},
		{websocket.BinaryMessage, []byte{0x78, 0, 0}, errLiveCompression},
		{websocket.BinaryMessage, compressedPacket(t, `{"op":`, 0), errLiveFrame},
		{websocket.TextMessage, []byte(testHello + `{}`), errLiveFrame},
		{websocket.TextMessage, []byte(`{}`), errLiveFrame},
		{websocket.TextMessage, []byte(`null`), errLiveFrame},
		{websocket.BinaryMessage, nil, errLiveFrame},
		{websocket.BinaryMessage, hello, nil},
	} {
		if server.WriteMessage(tc.kind, tc.body) != nil {
			t.Fatal("loopback write failed")
		}
		var frame liveFrame
		if err := decoder.readFrame(client, &frame); err != tc.want {
			t.Fatal("incorrect Gateway error classification")
		}
		if tc.want == nil && (frame.Op != 10 || frame.D.Interval != 41000) {
			t.Fatal("HELLO not decoded")
		}
	}
}

func TestLiveDecoderFrameOwnership(t *testing.T) {
	// The reader may be a packet ahead of dispatch. Overwrite both the
	// initial prefix and the grown scanner window while keeping each result.
	var decoder liveDecoder
	for _, size := range []int{128, 4096} {
		body := testPost("21", "14", "55", "8", `,"extra":"`+strings.Repeat("a", size)+`"`)
		packet := compressedPacket(t, `{"op":0,"t":"MESSAGE_CREATE","s":42,"d":`+body+`}`, 0)
		var post liveFrame
		if decoder.decode(websocket.BinaryMessage, bytes.NewReader(packet), &post) != nil {
			t.Fatal("post rejected")
		}
		var next liveFrame
		if decoder.decode(websocket.TextMessage, strings.NewReader(testHello+strings.Repeat(" ", size+512)), &next) != nil ||
			next.Op != 10 || next.D.ID != "" || next.S != nil || next.D.body != nil {
			t.Fatal("frame data leaked into the next packet")
		}
		if post.T != "MESSAGE_CREATE" || post.S == nil || *post.S != 42 || post.D.ID != "21" || string(post.D.body) != body {
			t.Fatal("reusing decoder scratch changed an outstanding frame")
		}
	}
}

func TestLivePacketLimits(t *testing.T) {
	client, server := loopbackGateway(t)
	var decoder liveDecoder
	client.SetReadLimit(liveWireLimit)
	body := compressedPacket(t, testHello, liveInflatedLimit-len(testHello)+1)
	// The compressed packet may exceed the OS send buffer, so read in parallel.
	done := make(chan error, 1)
	go func() { done <- server.WriteMessage(websocket.BinaryMessage, body) }()
	if decoder.readFrame(client, &liveFrame{}) != errLiveInflatedLimit || <-done != nil {
		t.Fatal("one byte beyond the decompressed limit should be rejected")
	}
	client.SetReadLimit(16)
	if server.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("x", 17))) != nil ||
		decoder.readFrame(client, &liveFrame{}) != websocket.ErrReadLimit {
		t.Fatal("wire limit not propagated")
	}
}

func TestLivePacketCloseCode(t *testing.T) {
	client, server := loopbackGateway(t)
	var decoder liveDecoder
	if server.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(4009, "")) != nil {
		t.Fatal("sending close frame failed")
	}
	if !websocket.IsCloseError(decoder.readFrame(client, &liveFrame{}), 4009) {
		t.Fatal("socket close classification missing")
	}
}
