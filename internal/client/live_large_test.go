package client

import (
	"compress/zlib"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// One real WebSocket message, fragmented by NextWriter. The producer holds
// only a small repeated row, not the decoded snapshot or its compressed form.
func writeLargeDispatch(t *testing.T, server *websocket.Conn, compressed bool, minBytes int, prefix, suffix string) {
	t.Helper()
	kind := websocket.TextMessage
	if compressed {
		kind = websocket.BinaryMessage
	}
	msg, err := server.NextWriter(kind)
	if err != nil {
		t.Fatal("could not open test dispatch")
	}
	var out io.Writer = msg
	var z *zlib.Writer
	if compressed {
		z, err = zlib.NewWriterLevel(msg, zlib.BestSpeed)
		if err != nil {
			t.Fatal("could not start test compression")
		}
		out = z
	}
	write := func(data []byte) {
		t.Helper()
		if n, err := out.Write(data); err != nil || n != len(data) {
			t.Fatal("test dispatch interrupted")
		}
	}
	write([]byte(prefix))
	// A nested field or a bracket inside a string must not end the skipped
	// array or override the real session or sequence in the envelope.
	row := []byte(`{"id":"17","channels":[{"session_id":"decoy","s":991,"name":"[}\"\\` +
		strings.Repeat("x", 3900) + `"}]},`)
	for n := 0; n < minBytes; n += len(row) {
		write(row)
	}
	write([]byte(`{}` + suffix))
	if z != nil && z.Close() != nil {
		t.Fatal("could not finish test compression")
	}
	if msg.Close() != nil {
		t.Fatal("could not finish test dispatch")
	}
}

func TestLiveStreamLargeStartup(t *testing.T) {
	c, server := loopbackGateway(t)
	// ARM emulation can be much slower than a host-side loopback test.
	deadline := time.Now().Add(90 * time.Second)
	server.SetReadDeadline(deadline)
	server.SetWriteDeadline(deadline)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := &Live{events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1), voices: newVoices()}
	l.Watch("dm", "75")
	var state liveSession
	done := make(chan liveResult, 1)
	go func() { done <- l.listen(ctx, c, t.Name(), &state) }()
	event := func(kind string) LiveEvent {
		t.Helper()
		select {
		case e := <-l.Events():
			if e.Kind != kind {
				t.Fatal("unexpected live event during large startup")
			}
			return e
		case <-done:
			t.Fatal("gateway stopped before " + kind)
		case <-time.After(time.Until(deadline)):
			t.Fatal("gateway stalled before " + kind)
		}
		return LiveEvent{}
	}
	heartbeat := func(want string) {
		t.Helper()
		sendFrame(t, server, `{"op":1,"d":null}`)
		// A jittered first heartbeat can precede the explicitly requested one.
		if string(expectOp(t, server, 1)) != want && string(expectOp(t, server, 1)) != want {
			t.Fatal("heartbeat sequence lost during large startup")
		}
	}
	sendFrame(t, server, testHello)
	expectOp(t, server, 2)
	// Put d before t: the event type isn't known until after 16 MiB of
	// fields have been consumed. The retained settings are at the very end.
	writeLargeDispatch(t, server, true, 17<<20, `{"d":{"guilds":[`,
		`],"session_id":"`+t.Name()+`","user_guild_settings":{"entries":[`+
			`{"guild_id":null,"channel_overrides":[{"channel_id":"75","flags":2048}]}]}},"t":"READY","op":0,"s":1}`)
	if f := event("CONNECTED").FavoriteDMs; len(f) != 1 || f[0] != "75" {
		t.Fatal("lost DM favorites after large ignored array")
	}
	heartbeat("1")
	writeLargeDispatch(t, server, false, 9<<20, `{"op":0,"s":2,"t":"READY_SUPPLEMENTAL","d":{"guilds":[`, `]}}`)
	sendFrame(t, server, `{"op":0,"s":3,"t":"MESSAGE_CREATE","d":{"id":"88","channel_id":"75","author":{"id":"8"},"timestamp":"2026-07-02T10:15:00Z","content":"紙"}}`)
	if dm := event("MESSAGE_CREATE"); dm.ChannelID != "75" || dm.MessageID != "88" ||
		dm.NewMessage == nil || dm.NewMessage.Content != "紙" {
		t.Fatal("lost DM after large supplemental frame")
	}
	heartbeat("3")
	sendFrame(t, server, `{"op":7,"d":null}`)
	select {
	case result := <-done:
		if result != reconnectLive || state.id != t.Name() || state.seq != 3 {
			t.Fatal("large startup did not preserve resume state")
		}
	case <-time.After(time.Until(deadline)):
		t.Fatal("gateway did not exit after test reconnect")
	}
}
