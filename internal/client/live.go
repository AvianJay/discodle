package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Live is scoped to one foreground, online session. It never changes the REST
// client, persists a Gateway session, logs payloads, or replays user actions.
type Live struct {
	cancel  context.CancelFunc
	events  chan LiveEvent
	changed chan struct{}
	mu      sync.Mutex
	target  watchTarget
	reason  string // worker-only, local diagnostic labels, never remote text
}

// Only a small, complete post in the selected conversation can carry content.
// Other events are invalidation hints for the UI's rate-limited refresh path.
type LiveEvent struct {
	Kind, GuildID, ChannelID, MessageID string
	Reason                              string
	FavoriteDMs                         []string // nil = unknown; empty = none
	NewMessage                          *Message
}

type watchTarget struct{ guild, channel string }

// StartLive takes the credential snapshot synchronously on the UI thread.
// Call Close when hiding the window, signing out or changing accounts.
func (c *Client) StartLive() *Live {
	return startLive(c.token, dialGateway)
}

// Only the public product identity is sent during the upgrade. Login
// credentials are sent separately, inside the verified TLS connection.
func dialGateway(ctx context.Context, url string) (*websocket.Conn, bool, string) {
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	conn, response, err := dialer.DialContext(ctx, url, http.Header{"User-Agent": {userAgent}})
	if err == nil {
		return conn, false, ""
	}
	if response != nil {
		if response.Body != nil {
			response.Body.Close()
		}
		return nil, response.StatusCode < 500, "HTTP " + strconv.Itoa(response.StatusCode)
	}
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	var network net.Error
	switch {
	case errors.As(err, &cert):
		return nil, true, "TLS certificate"
	case errors.As(err, &dns):
		return nil, false, "DNS"
	case errors.As(err, &network) && network.Timeout():
		return nil, false, "Dial timeout"
	default:
		return nil, false, "Network"
	}
}

type liveDial func(context.Context, string) (connection *websocket.Conn, terminal bool, reason string)

func startLive(token string, dial liveDial) *Live {
	ctx, cancel := context.WithCancel(context.Background())
	l := &Live{cancel: cancel, events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1)}
	go l.run(ctx, token, dial)
	return l
}

func (l *Live) Events() <-chan LiveEvent { return l.events }
func (l *Live) Close()                   { l.cancel() }

func (l *Live) Watch(guildID, channelID string) {
	if !valid(guildID) {
		guildID = "" // Includes the local "dm" directory.
	}
	if !valid(channelID) {
		channelID = ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	next := watchTarget{guildID, channelID}
	if l.target != next {
		l.target = next
		select {
		case l.changed <- struct{}{}:
		default:
		}
	}
}

func (l *Live) current() watchTarget {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.target
}

// Only the connection worker produces events. Never let a busy display stall
// heartbeat ACKs. Reserve a slot for a coalesced refresh, and one for status.
func (l *Live) hint(e LiveEvent) {
	switch n := len(l.events); {
	case n >= cap(l.events)-1:
		return
	case n == cap(l.events)-2:
		e = LiveEvent{Kind: "RESYNC"}
	}
	l.events <- e
}

func (l *Live) status(e LiveEvent) {
	select {
	case l.events <- e:
		return
	default:
		// A previous connection transition may still be queued.
		select {
		case <-l.events:
		default:
		}
		l.events <- e
	}
}

type liveSession struct {
	id, resumeURL string
	seq           int64
	subscribed    map[string]bool
}

// Never send a credential to an arbitrary URL supplied by a dispatch.
func gatewayAddress(resume string) string {
	const base = "wss://gateway.discord.gg"
	const query = "/?v=10&encoding=json"
	host := strings.TrimSuffix(resume, "/")
	region, ok := strings.CutPrefix(host, "wss://gateway-")
	region, suffix := strings.CutSuffix(region, ".discord.gg")
	if !ok || !suffix || len(region) < 1 || len(region) > 55 {
		return base + query
	}
	for _, ch := range region {
		if !(ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || ch == '-') {
			return base + query
		}
	}
	return host + query
}

type liveResult int

const (
	reconnectLive liveResult = iota
	resetLive
	stopLive
)

func (l *Live) run(ctx context.Context, token string, dial liveDial) {
	defer close(l.events)
	var session liveSession
	l.reason = "No session"
	for attempt := 0; safeSession(token) && ctx.Err() == nil; attempt++ {
		start := time.Now()
		conn, terminal, reason := dial(ctx, gatewayAddress(session.resumeURL))
		l.reason = reason
		if terminal {
			break
		}
		result := reconnectLive
		if conn != nil {
			result = l.listen(ctx, conn, token, &session)
		}
		if result == stopLive || ctx.Err() != nil {
			break
		}
		if result == resetLive {
			session = liveSession{}
		}
		if time.Since(start) >= 2*time.Minute {
			attempt = 0
		}
		if attempt >= 4 {
			break
		}
		l.status(LiveEvent{Kind: "DISCONNECTED", Reason: l.reason})
		wait := (5 * time.Second << attempt) + rand.N(2*time.Second)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
	if ctx.Err() == nil {
		l.status(LiveEvent{Kind: "STOPPED", Reason: l.reason})
	}
}

type liveFrame struct {
	Op  int
	S   *int64 // zero is valid; missing/null is not a dispatch sequence
	T   string
	D   liveData
	err error
}

type liveData struct {
	ID        string
	Guild     string        `json:"guild_id"`
	Channel   string        `json:"channel_id"`
	Message   string        `json:"message_id"`
	Interval  int           `json:"heartbeat_interval"`
	Session   string        `json:"session_id"`
	ResumeURL string        `json:"resume_gateway_url"`
	Settings  liveFavorites `json:"user_guild_settings"`
	resumable bool
	body      []byte
}

// READY can represent user_guild_settings as an array or a versioned wrapper.
// Inspect one row at a time; no guild notification settings go into the UI.
type liveFavorites []string

func (favorites *liveFavorites) UnmarshalJSON(b []byte) error {
	if len(b) > 2<<20 {
		return nil
	}
	if len(b) > 0 && b[0] == '{' {
		var v struct{ Entries json.RawMessage }
		if json.Unmarshal(b, &v) != nil {
			return nil
		}
		b = v.Entries
	}
	if len(b) == 0 || b[0] != '[' {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if _, err := dec.Token(); err != nil {
		return nil
	}
	var row json.RawMessage
	for n := 0; n < 256 && dec.More(); n++ {
		if dec.Decode(&row) != nil {
			break
		}
		if ids := favoriteDMs(row); ids != nil {
			*favorites = ids
			break
		}
	}
	return nil
}

func favoriteDMs(b []byte) []string {
	var row struct {
		Guild     json.RawMessage `json:"guild_id"`
		Overrides json.RawMessage `json:"channel_overrides"`
	}
	if len(b) > 512<<10 || json.Unmarshal(b, &row) != nil || string(row.Guild) != "null" ||
		len(row.Overrides) == 0 || row.Overrides[0] != '[' {
		return nil
	}
	return favoriteOverrides(row.Overrides)
}

func favoriteOverrides(raw []byte) []string {
	if len(raw) == 0 || raw[0] != '[' {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil
	}
	out := make([]string, 0)
	for n := 0; dec.More(); n++ {
		var override struct {
			Channel string `json:"channel_id"`
			Flags   uint32
		}
		if n >= 4096 || dec.Decode(&override) != nil {
			return nil
		}
		if override.Flags&(1<<11) != 0 && valid(override.Channel) {
			out = append(out, override.Channel)
		}
	}
	return out
}

func (d *liveData) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '{' {
		// OP 9's boolean says whether this session is resumable.
		d.resumable = len(b) == 4 && b[0] == 't'
		return nil
	}
	// Project only the top-level fields. In particular, never retain READY's
	// guild/member lists, private channels, user settings or account data.
	type fields liveData
	if json.Unmarshal(b, (*fields)(d)) != nil {
		*d = liveData{} // Unrelated events can use different ID types.
		return nil
	}
	if len(b) <= 32<<10 && d.Channel != "" && d.ID != "" {
		d.body = append([]byte(nil), b...)
	}
	if d.Session == "" && d.Guild == "" && bytes.Contains(b, []byte(`"channel_overrides"`)) {
		d.Settings = favoriteDMs(b)
	}
	return nil
}

func (l *Live) dispatch(kind string, d liveData) {
	w := l.current()
	if d.Guild != "" && !valid(d.Guild) {
		return
	}
	e := LiveEvent{Kind: kind, GuildID: d.Guild, ChannelID: d.Channel}
	switch kind {
	case "MESSAGE_CREATE", "MESSAGE_UPDATE", "MESSAGE_DELETE", "MESSAGE_DELETE_BULK",
		"MESSAGE_REACTION_ADD", "MESSAGE_REACTION_ADD_MANY", "MESSAGE_REACTION_REMOVE",
		"MESSAGE_REACTION_REMOVE_ALL", "MESSAGE_REACTION_REMOVE_EMOJI",
		"MESSAGE_POLL_VOTE_ADD", "MESSAGE_POLL_VOTE_REMOVE":
		if !valid(d.Channel) || d.Guild != "" && (d.Channel != w.channel || d.Guild != w.guild) {
			return
		}
		e.MessageID = d.ID
		if d.Message != "" {
			e.MessageID = d.Message
		}
		if kind != "MESSAGE_DELETE_BULK" && !valid(e.MessageID) {
			return
		}
		if kind == "MESSAGE_CREATE" && d.Channel == w.channel && d.Guild == w.guild && len(d.body) > 0 {
			// Use the same bounded, rich Message decoder as messageList.
			var m Message
			if json.Unmarshal(d.body, &m) == nil && !m.Truncated && valid(m.Author.ID) &&
				!m.Timestamp.IsZero() && m.ID == e.MessageID && m.ChannelID == d.Channel && m.GuildID == d.Guild {
				e.NewMessage = &m
			}
		}
	case "CHANNEL_CREATE", "CHANNEL_UPDATE", "CHANNEL_DELETE", "CHANNEL_RECIPIENT_ADD", "CHANNEL_RECIPIENT_REMOVE":
		if d.Guild != "" && d.Guild != w.guild {
			return
		}
		if e.ChannelID == "" {
			e.ChannelID = d.ID
		}
		if !valid(e.ChannelID) {
			return
		}
	case "GUILD_CREATE", "GUILD_DELETE", "GUILD_UPDATE":
		if !valid(d.ID) {
			return
		}
		e.GuildID = d.ID
	case "USER_GUILD_SETTINGS_UPDATE":
		if d.Settings == nil {
			return
		}
		e.FavoriteDMs = d.Settings
	case "USER_SETTINGS_PROTO_UPDATE", "USER_SETTINGS_UPDATE":
	default:
		return
	}
	l.hint(e)
}

func liveReadFailure(err error) liveResult {
	if errors.Is(err, errLiveCompression) || errors.Is(err, errLiveFrame) || errors.Is(err, errLiveInflatedLimit) {
		return stopLive
	}
	switch {
	case websocket.IsCloseError(err, 4007, 4009):
		return resetLive // Invalid sequence or expired Gateway session.
	case websocket.IsCloseError(err, 4001, 4002, 4003, 4004, 4005, 4008, 4010, 4011, 4012, 4013, 4014),
		errors.Is(err, websocket.ErrReadLimit):
		return stopLive
	}
	return reconnectLive
}

func wireReason(err error, stage string) string {
	var closeErr *websocket.CloseError
	switch {
	case errors.As(err, &closeErr):
		// A close reason string may contain identifying or sensitive material.
		return stage + " " + strconv.Itoa(closeErr.Code)
	case errors.Is(err, websocket.ErrReadLimit):
		return stage + " wire limit"
	case errors.Is(err, errLiveInflatedLimit):
		return stage + " decoded limit"
	case errors.Is(err, errLiveCompression):
		return stage + " zlib"
	case errors.Is(err, errLiveFrame):
		return stage + " JSON"
	default:
		return stage + " network"
	}
}

// One reader, one writer. On return, closing the socket interrupts an idle
// reader, and closing done releases a reader waiting to deliver a frame.
func (l *Live) listen(ctx context.Context, conn *websocket.Conn, token string, s *liveSession) liveResult {
	defer conn.Close()
	conn.SetReadLimit(liveWireLimit)
	frames, done := make(chan liveFrame), make(chan struct{})
	defer close(done)
	go func() {
		for {
			f := liveFrame{Op: -1}
			f.err = readLiveFrame(conn, &f)
			select {
			case <-done:
				return
			case frames <- f:
			}
			if f.err != nil {
				return
			}
		}
	}()
	send := func(op int, data any) bool {
		conn.SetWriteDeadline(time.Now().Add(6 * time.Second))
		if ctx.Err() != nil || conn.WriteJSON(map[string]any{"op": op, "d": data}) != nil {
			l.reason = "Write " + strconv.Itoa(op)
			return false
		}
		return true
	}
	var interval time.Duration
	var beat, subscribe <-chan time.Time
	timeout := time.After(12 * time.Second)
	stage := "HELLO"
	ready, pending := false, false
	heartbeat := func() bool {
		var seq any
		if s.id != "" {
			seq = s.seq
		}
		pending = true
		beat = time.After(interval)
		return send(1, seq)
	}
	for {
		select {
		case <-ctx.Done():
			return stopLive
		case <-timeout:
			l.reason = stage + " timeout"
			return reconnectLive
		case <-beat:
			l.reason = "Heartbeat ACK"
			if pending || !heartbeat() {
				return reconnectLive
			}
		case <-l.changed:
			if ready && subscribe == nil {
				subscribe = time.After(250 * time.Millisecond)
			}
		case <-subscribe:
			subscribe = nil
			w := l.current()
			if w.guild != "" && w.channel != "" && !s.subscribed[w.guild] {
				// User Gateway subscriptions are per guild. typing=true is the
				// base subscription, not a typing action. No member ranges.
				sub := map[string]any{"subscriptions": map[string]any{w.guild: map[string]bool{"typing": true}}}
				if !send(37, sub) {
					return reconnectLive
				}
				s.subscribed[w.guild] = true
				// A post could have arrived between the initial REST read and
				// this first subscription. Ask the UI to reconcile once.
				l.hint(LiveEvent{Kind: "SUBSCRIBED", GuildID: w.guild})
				subscribe = time.After(time.Second) // Coalesce rapid navigation.
			}
		case f := <-frames:
			if f.err != nil {
				l.reason = wireReason(f.err, stage)
				return liveReadFailure(f.err)
			}
			switch f.Op {
			case 10: // HELLO
				if interval != 0 || f.D.Interval < 5000 || f.D.Interval > 300000 {
					l.reason = "HELLO interval"
					return stopLive
				}
				interval = time.Duration(f.D.Interval) * time.Millisecond
				beat = time.After(rand.N(interval))
				timeout = time.After(55 * time.Second)
				stage = "READY"
				if s.id != "" {
					stage = "Resume"
					if !send(6, map[string]any{"token": token, "session_id": s.id, "seq": s.seq}) {
						return reconnectLive
					}
				} else {
					// Deduplicate users (bit 4) and split READY (bit 5) to
					// avoid downloading the entire member graph up front.
					// compress is per payload, not transport zlib-stream.
					const capabilities = 1<<0 | 1<<1 | 1<<4 | 1<<5 | 1<<9 | 1<<11
					if !send(2, map[string]any{"token": token, "properties": json.RawMessage(clientIdentity),
						"compress": true, "large_threshold": 25, "capabilities": capabilities}) {
						return reconnectLive
					}
				}
			case 1:
				l.reason = "Heartbeat"
				if interval == 0 || !heartbeat() {
					return reconnectLive
				}
			case 11:
				pending = false
			case 7:
				l.reason = "Reconnect"
				return reconnectLive
			case 9:
				l.reason = "Invalid session"
				if f.D.resumable && s.id != "" {
					return reconnectLive
				}
				return resetLive
			case 0:
				if interval == 0 {
					l.reason = "Missing HELLO"
					return stopLive
				}
				if f.T == "READY" {
					if !safeSession(f.D.Session) {
						l.reason = "READY session"
						return stopLive
					}
					if f.S == nil || *f.S < 0 {
						l.reason = "READY sequence"
						return stopLive
					}
					*s = liveSession{id: f.D.Session, seq: *f.S, resumeURL: f.D.ResumeURL, subscribed: make(map[string]bool)}
				}
				if f.S != nil && *f.S > s.seq {
					s.seq = *f.S
				}
				if f.T == "READY" || f.T == "RESUMED" && s.id != "" {
					stage = "WS"
					ready, timeout = true, nil
					subscribe = time.After(0)
					l.status(LiveEvent{Kind: "CONNECTED", FavoriteDMs: f.D.Settings})
				} else if ready {
					l.dispatch(f.T, f.D)
				}
			}
		}
	}
}
