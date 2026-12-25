package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// These tests exchange synthetic frames over a single loopback socket. No
// proxy, external host or real session. Diagnostics never print wire data.
func loopbackGateway(t *testing.T) (client, server *websocket.Conn) {
	t.Helper()
	opened := make(chan *websocket.Conn, 1)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err == nil {
			opened <- conn
		}
	}))
	defer h.Close()
	d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	client, _, err := d.Dial("ws"+strings.TrimPrefix(h.URL, "http"), nil)
	if err != nil {
		t.Fatal("loopback upgrade failed")
	}
	server = <-opened
	t.Cleanup(func() {
		server.Close()
		client.Close()
	})
	server.SetReadDeadline(time.Now().Add(15 * time.Second))
	server.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return
}

func sendFrame(t *testing.T, server *websocket.Conn, text string) {
	t.Helper()
	if server.WriteMessage(websocket.TextMessage, []byte(text)) != nil {
		t.Fatal("could not send test frame")
	}
}

func expectOp(t *testing.T, server *websocket.Conn, op int) []byte {
	t.Helper()
	for {
		var frame gatewayFrame
		if server.ReadJSON(&frame) != nil {
			t.Fatal("expected an outbound packet")
		}
		if frame.Op == 1 {
			// First heartbeat has random jitter, so it may precede another op.
			sendFrame(t, server, `{"op":11,"d":null}`)
			if op != 1 {
				continue
			}
		}
		if frame.Op != op {
			t.Fatal("wrong outbound operation")
		}
		return frame.D
	}
}

func expectLive(t *testing.T, l *Live, kind string) LiveEvent {
	t.Helper()
	select {
	case e, ok := <-l.Events():
		if !ok || e.Kind != kind {
			t.Fatal("expected " + kind)
		}
		return e
	case <-time.After(8 * time.Second):
		t.Fatal("timed out awaiting " + kind)
		return LiveEvent{}
	}
}

func expectStopped(t *testing.T, l *Live) {
	t.Helper()
	select {
	case _, ok := <-l.Events():
		if ok {
			t.Fatal("unexpected event after shutdown")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("live worker did not stop")
	}
}

const testHello = `{"op":10,"d":{"heartbeat_interval":41000}}`
const testReady = `{"op":0,"s":1,"t":"READY","d":{"session_id":"loopback","resume_gateway_url":"wss://gateway-us-east1-a.discord.gg"}}`

func TestLiveForegroundSocket(t *testing.T) {
	client, server := loopbackGateway(t)
	l := openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return client, false, "" })
	defer l.Close()
	l.Watch("14", "55")
	sendFrame(t, server, testHello)
	var identify struct {
		Properties map[string]string
		Threshold  int `json:"large_threshold"`
		Flags      int `json:"capabilities"`
		Compress   bool
	}
	if json.Unmarshal(expectOp(t, server, 2), &identify) != nil || identify.Properties["browser"] != "Discodle" ||
		identify.Flags&(1<<9) == 0 || identify.Flags&(1<<8) != 0 || identify.Threshold != 25 ||
		!identify.Compress || identify.Flags&(1<<4|1<<5) != (1<<4|1<<5) {
		t.Fatal("unexpected identify metadata")
	}
	ready := strings.TrimSuffix(testReady, "}}") + `,"user_guild_settings":[{"guild_id":null,"channel_overrides":[{"channel_id":"75","flags":2048}]}]}}`
	sendFrame(t, server, ready)
	if f := expectLive(t, l, "CONNECTED").FavoriteDMs; len(f) != 1 || f[0] != "75" {
		t.Fatal("missing DM favorites on READY")
	}
	var update struct{ Subscriptions map[string]map[string]bool }
	if json.Unmarshal(expectOp(t, server, 37), &update) != nil || len(update.Subscriptions) != 1 ||
		!update.Subscriptions["14"]["typing"] {
		t.Fatal("did not subscribe to the active guild")
	}
	if expectLive(t, l, "SUBSCRIBED").GuildID != "14" {
		t.Fatal("missing first-subscription reconciliation")
	}
	sendFrame(t, server, `{"op":0,"s":2,"t":"TYPING_START","d":{"channel_id":"55"}}`)
	sendFrame(t, server, `{"op":0,"s":3,"t":"MESSAGE_CREATE","d":{"id":"20","guild_id":"14","channel_id":"999"}}`)
	sendFrame(t, server, `{"op":0,"s":4,"t":"MESSAGE_CREATE","d":{"id":"21","guild_id":"14","channel_id":"55","author":{"id":"8"},"timestamp":"2026-07-02T10:15:00Z","content":"紙"}}`)
	msg := expectLive(t, l, "MESSAGE_CREATE")
	if msg.GuildID != "14" || msg.ChannelID != "55" || msg.MessageID != "21" ||
		msg.NewMessage == nil || msg.NewMessage.Content != "紙" {
		t.Fatal("active post missing or incorrectly routed")
	}
	sendFrame(t, server, `{"op":0,"s":5,"t":"MESSAGE_REACTION_ADD","d":{"message_id":"21","channel_id":"55","guild_id":"14"}}`)
	e := expectLive(t, l, "MESSAGE_REACTION_ADD")
	if e.MessageID != "21" || e.NewMessage != nil {
		t.Fatal("reaction should only invalidate history")
	}
	// The heartbeat reflects even events that were discarded by the UI filter.
	sendFrame(t, server, `{"op":0,"s":6,"t":"PRESENCE_UPDATE","d":{}}`)
	sendFrame(t, server, `{"op":1,"d":null}`)
	if string(expectOp(t, server, 1)) != "6" {
		// An earlier scheduled heartbeat can race the explicitly requested one.
		if string(expectOp(t, server, 1)) != "6" {
			t.Fatal("incorrect heartbeat sequence")
		}
	}
	l.Watch("dm", "75")
	sendFrame(t, server, `{"op":0,"s":7,"t":"MESSAGE_CREATE","d":{"id":"22","channel_id":"74","author":{"id":"8"},"timestamp":"2026-07-02T10:15:00Z","content":"紙"}}`)
	dm := expectLive(t, l, "MESSAGE_CREATE")
	if dm.GuildID != "" || dm.ChannelID != "74" || dm.MessageID != "22" || dm.NewMessage != nil {
		t.Fatal("unselected DM should provide ordering metadata only")
	}
	sendFrame(t, server, `{"op":0,"s":8,"t":"CHANNEL_DELETE","d":{"id":"74"}}`)
	if expectLive(t, l, "CHANNEL_DELETE").ChannelID != "74" {
		t.Fatal("missing channel identifier")
	}
	sendFrame(t, server, `{"op":0,"s":9,"t":"USER_SETTINGS_PROTO_UPDATE","d":{"partial":true}}`)
	expectLive(t, l, "USER_SETTINGS_PROTO_UPDATE")
	sendFrame(t, server, `{"op":0,"s":10,"t":"USER_GUILD_SETTINGS_UPDATE","d":{"guild_id":null,"channel_overrides":[]}}`)
	if f := expectLive(t, l, "USER_GUILD_SETTINGS_UPDATE").FavoriteDMs; f == nil || len(f) != 0 {
		t.Fatal("explicit clearing of favorite DMs ignored")
	}
	l.Close()
	expectStopped(t, l)
}

func TestLiveFavorites(t *testing.T) {
	var settings liveSettings
	const wire = `{"version":3,"entries":[{"guild_id":"14","channel_overrides":[{"channel_id":"91","flags":2048}]},
		{"guild_id":null,"channel_overrides":[{"channel_id":"42","flags":2049},{"channel_id":"73","flags":1024},{"channel_id":"bad","flags":2048}]}]}`
	if json.Unmarshal([]byte(wire), &settings) != nil || len(settings.favorites) != 1 || settings.favorites[0] != "42" ||
		len(settings.rules) != 2 || settings.partial {
		t.Fatal("only valid favorite DMs may be projected")
	}
	for _, raw := range []string{`null`, `[]`, `[{"guild_id":null}]`, `[{"channel_overrides":[]}]`,
		`[{"guild_id":"1","channel_overrides":[]}]`, `[{"guild_id":null,"channel_overrides":{}}]`} {
		var s liveSettings
		if json.Unmarshal([]byte(raw), &s) != nil || s.favorites != nil {
			t.Fatal("missing or malformed preferences must preserve cached favorites")
		}
	}
	// A notification member with an unexpected shape costs only itself.
	const odd = `[{"guild_id":null,"channel_overrides":[{"channel_id":"42","flags":2048,"muted":"yes","mute_config":7,"message_notifications":[]}]}]`
	if json.Unmarshal([]byte(odd), &settings) != nil || len(settings.favorites) != 1 || len(settings.rules[""].channels) != 0 {
		t.Fatal("an odd mute field discarded the favorite beside it")
	}
}

func TestLiveResumeAndInvalidation(t *testing.T) {
	l := &Live{events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1), voices: newVoices()}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var s liveSession
	run := func() (*websocket.Conn, <-chan liveResult) {
		client, server := loopbackGateway(t)
		result := make(chan liveResult, 1)
		go func() { result <- l.listen(ctx, client, t.Name(), &s) }()
		sendFrame(t, server, testHello)
		return server, result
	}
	first, status := run()
	expectOp(t, first, 2)
	sendFrame(t, first, testReady)
	expectLive(t, l, "CONNECTED")
	sendFrame(t, first, `{"op":0,"s":5,"t":"SESSIONS_REPLACE","d":[]}`)
	sendFrame(t, first, `{"op":7,"d":null}`)
	if <-status != reconnectLive || s.seq != 5 || gatewayAddress(s.resumeURL) != "wss://gateway-us-east1-a.discord.gg/?v=10&encoding=json" {
		t.Fatal("reconnect lost session state")
	}
	second, status := run()
	var resume struct {
		Session string `json:"session_id"`
		Seq     int
	}
	if json.Unmarshal(expectOp(t, second, 6), &resume) != nil || resume.Seq != 5 || resume.Session != s.id {
		t.Fatal("missing resume context")
	}
	sendFrame(t, second, `{"op":0,"s":6,"t":"RESUMED","d":{}}`)
	expectLive(t, l, "CONNECTED")
	sendFrame(t, second, `{"op":9,"d":false}`)
	if <-status != resetLive {
		t.Fatal("invalid session must not resume")
	}
}

func TestLiveCloseAndBackoff(t *testing.T) {
	l := New("").StartLive()
	expectLive(t, l, "STOPPED")
	expectStopped(t, l)
	l = openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return nil, false, "DNS" })
	if expectLive(t, l, "DISCONNECTED").Reason != "DNS" {
		t.Fatal("lost safe connection diagnostic")
	}
	l.Close()
	expectStopped(t, l)
	for _, code := range []int{4004, 4008, 4013, 4014} {
		if liveReadFailure(&websocket.CloseError{Code: code}) != stopLive {
			t.Fatal("should not retry a rejected session")
		}
	}
	if liveReadFailure(websocket.ErrReadLimit) != stopLive || liveReadFailure(&websocket.CloseError{Code: 4007}) != resetLive {
		t.Fatal("incorrect large payload or invalid sequence recovery")
	}
	for _, bad := range []string{"ws://gateway-a.discord.gg", "wss://gateway-a.example.com",
		"wss://gateway-a.discord.gg@evil.discord.gg", "wss://gateway-a.discord.gg/path", "wss://gateway-a.discord.gg:1234"} {
		if gatewayAddress(bad) != gatewayAddress("") {
			t.Fatal("unexpected resume address accepted")
		}
	}
}

func TestLiveZeroSequenceAndLargeReady(t *testing.T) {
	c, server := loopbackGateway(t)
	l := openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return c, false, "" })
	defer l.Close()
	sendFrame(t, server, testHello)
	expectOp(t, server, 2)
	// Sequence 0 is a valid dispatch, including when users, guilds and
	// settings arrive split across several large, mixed-format frames.
	body := compressedPacket(t, strings.Replace(testReady, `"s":1`, `"s":0`, 1), (8<<20)+512)
	if server.WriteMessage(websocket.BinaryMessage, body) != nil {
		t.Fatal("could not write large READY")
	}
	expectLive(t, l, "CONNECTED")
	sendFrame(t, server, `{"op":1,"d":null}`)
	if string(expectOp(t, server, 1)) != "0" && string(expectOp(t, server, 1)) != "0" {
		t.Fatal("heartbeat lost initial zero sequence")
	}
	sendFrame(t, server, `{"op":0,"s":1,"t":"READY_SUPPLEMENTAL","d":{}}`)
	sendFrame(t, server, `{"op":0,"s":2,"t":"MESSAGE_CREATE","d":{"id":"80","channel_id":"40"}}`)
	if expectLive(t, l, "MESSAGE_CREATE").MessageID != "80" {
		t.Fatal("did not accept dispatch after split READY")
	}
}

func TestLiveDiagnostics(t *testing.T) {
	for _, seq := range []string{"null", "-1"} {
		c, server := loopbackGateway(t)
		l := openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return c, false, "" })
		sendFrame(t, server, testHello)
		expectOp(t, server, 2)
		sendFrame(t, server, strings.Replace(testReady, `"s":1`, `"s":`+seq, 1))
		if expectLive(t, l, "STOPPED").Reason != "READY sequence" {
			t.Fatal("invalid or missing sequence accepted")
		}
		expectStopped(t, l)
	}
	if wireReason(&websocket.CloseError{Code: 4004, Text: "untrusted"}, "READY") != "READY 4004" ||
		wireReason(websocket.ErrReadLimit, "READY") != "READY wire limit" ||
		wireReason(errLiveInflatedLimit, "READY") != "READY decoded limit" || wireReason(errLiveCompression, "WS") != "WS zlib" {
		t.Fatal("unexpected socket diagnostic")
	}
}

func TestLiveBudgetAndSlowConsumer(t *testing.T) {
	var data liveData
	if json.Unmarshal([]byte(`{"id":"21","channel_id":"55","content":"`+strings.Repeat("z", 33<<10)+`"}`), &data) != nil ||
		data.body != nil {
		t.Fatal("oversized posts must only produce hints")
	}
	l := &Live{events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1), voices: newVoices()}
	l.Watch("dm", "55")
	for range 120 {
		l.dispatch("MESSAGE_CREATE", data)
	}
	l.status(LiveEvent{Kind: "DISCONNECTED"})
	l.status(LiveEvent{Kind: "STOPPED"})
	close(l.events)
	sawRefresh, sawStop := false, false
	for e := range l.Events() {
		if e.NewMessage != nil {
			t.Fatal("large post retained")
		}
		sawRefresh = sawRefresh || e.Kind == "RESYNC"
		sawStop = sawStop || e.Kind == "STOPPED"
	}
	if !sawRefresh || !sawStop {
		t.Fatal("lost invalidation or shutdown notification")
	}
}
