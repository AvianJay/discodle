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
	asked   chan struct{}
	ended   chan struct{} // closed when the connection is
	mu      sync.Mutex
	target  watchTarget
	ask     memberSearch
	reason  string      // worker-only, local diagnostic labels, never remote text
	online  func() bool // as Client.Online
	// Worker-only, from READY and settings updates. See live_notify.go.
	self   string
	rules  map[string]*alertRule
	voices *Voices // See live_voice.go.
}

// Only a small, complete post can carry content: one in the selected
// conversation, or one that notifies the reader (Alert). Other events are
// invalidation hints for the UI's rate-limited refresh path. An ephemeral
// post always carries its content, as it can never be read back over REST.
type LiveEvent struct {
	Kind, GuildID, ChannelID, MessageID string
	Reason                              string
	FavoriteDMs                         []string // nil = unknown; empty = none
	NewMessage                          *Message
	// Alert marks a DM from someone else or a server post that mentions this
	// account, after the mutes set on Discord. Group is a group DM.
	Alert, Mention, Group bool
	// Session comes with CONNECTED. An interaction that names it gets its
	// answers here, each carrying the Nonce of the request.
	Session, Nonce string
	Form           *Modal   // INTERACTION_MODAL_CREATE
	Choices        []Choice // SUGGESTIONS
	People         []User   // MEMBERS, or who TYPING_START is about
}

type watchTarget struct{ guild, channel string }

type memberSearch struct{ guild, name, nonce string }

// StartLive takes the credential snapshot synchronously on the UI thread.
// Call Close when hiding the window, signing out or changing accounts.
func (c *Client) StartLive() *Live {
	return openLive(c.token, c.Online, dialGateway)
}

// Only the public product identity is sent during the upgrade. Login
// credentials are sent separately, inside the verified TLS connection.
func dialGateway(ctx context.Context, url string) (*websocket.Conn, bool, string) {
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	conn, response, err := dialer.DialContext(ctx, url, http.Header{"User-Agent": {Agent}})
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

func openLive(token string, online func() bool, dial liveDial) *Live {
	ctx, cancel := context.WithCancel(context.Background())
	l := &Live{cancel: cancel, events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1), asked: make(chan struct{}, 1),
		ended: make(chan struct{}), online: online, voices: newVoices()}
	go l.run(ctx, token, dial)
	return l
}

func (l *Live) Events() <-chan LiveEvent { return l.events }

// Close ends the connection. After a call it gives this account the moment it
// takes to leave the voice channel, since the program may end right away.
func (l *Live) Close() {
	l.cancel()
	if l.voices.leaving() {
		select {
		case <-l.ended:
		case <-time.After(time.Second):
		}
	}
}

// Voices is who talks where, and the way into a voice channel.
func (l *Live) Voices() *Voices { return l.voices }

// Watch subscribes to a server: to the posts in the open channel or, without
// one, to who comes and goes in its voice channels.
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

// Search asks who in a server has a name that starts like this. Only the
// latest question is kept, and it goes out at a limited pace. The answer is a
// MEMBERS event with the same nonce, or nothing at all.
func (l *Live) Search(guild, name, nonce string) {
	if !valid(guild) || name == "" || len(name) > 100 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ask = memberSearch{guild, name, nonce}
	select {
	case l.asked <- struct{}{}:
	default:
	}
}

func (l *Live) question() memberSearch {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ask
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

// offer is for events that are worthless a moment later. They never crowd out
// a post, and losing one does not call for a refresh.
func (l *Live) offer(e LiveEvent) {
	if len(l.events) < cap(l.events)-3 {
		l.events <- e
	}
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

// NoNetwork is the reason reported while the device itself is offline.
const NoNetwork = "No network"

const (
	networkPoll = 3 * time.Second  // while waiting for Wi-Fi
	networkRest = 10 * time.Second // after a minute of that
	missedLimit = time.Minute      // between dials that never reach Discord
	brokenLimit = 5 * time.Minute  // between connections that end early
)

func (l *Live) reachable() bool { return l.online == nil || l.online() }

// awaitNetwork holds back until the device has a network. A dial without one
// cannot work, and must not count against the pace of real attempts.
func (l *Live) awaitNetwork(ctx context.Context) bool {
	for n := 0; !l.reachable(); n++ {
		if n == 0 {
			l.reason = NoNetwork
			l.status(LiveEvent{Kind: "DISCONNECTED", Reason: l.reason})
		}
		rest := networkPoll
		if n >= 20 {
			rest = networkRest
		}
		select {
		case <-time.After(rest):
		case <-ctx.Done():
			return false
		}
	}
	return ctx.Err() == nil
}

// pause waits before the next dial, but not past the moment Wi-Fi returns.
func (l *Live) pause(ctx context.Context, wait time.Duration) bool {
	down := false
	for until := time.Now().Add(wait); ; {
		left := time.Until(until)
		if left <= 0 {
			return ctx.Err() == nil
		}
		if l.online != nil {
			left = min(left, networkPoll)
		}
		select {
		case <-time.After(left):
		case <-ctx.Done():
			return false
		}
		if !l.reachable() {
			down = true
		} else if down {
			return true
		}
	}
}

func (l *Live) run(ctx context.Context, token string, dial liveDial) {
	defer close(l.ended)
	defer close(l.events)
	var session liveSession
	l.reason = "No session"
	// A dial that fails on the way costs Discord nothing and goes on once a
	// minute. A connection that opens and ends early is an IDENTIFY each time,
	// so after four quick tries those wait five minutes.
	missed, broken := 0, 0
	for safeSession(token) && l.awaitNetwork(ctx) {
		start := time.Now()
		conn, terminal, reason := dial(ctx, gatewayAddress(session.resumeURL))
		l.reason = reason
		if terminal {
			break
		}
		result := reconnectLive
		if conn != nil {
			result = l.listen(ctx, conn, token, &session)
			l.voices.signal(VoiceSignal{Offline: true})
		}
		if result == stopLive || ctx.Err() != nil {
			break
		}
		if result == resetLive {
			session = liveSession{}
		}
		if time.Since(start) >= 2*time.Minute {
			missed, broken = 0, 0
		}
		var wait time.Duration
		if conn == nil {
			wait = min(5*time.Second<<min(missed, 5), missedLimit)
			missed++
		} else {
			wait = 5 * time.Second << broken
			if broken++; broken > 4 {
				broken, wait = 4, brokenLimit
			}
		}
		l.status(LiveEvent{Kind: "DISCONNECTED", Reason: l.reason})
		if !l.pause(ctx, wait+rand.N(2*time.Second)) {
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
	Guild     string       `json:"guild_id"`
	Channel   string       `json:"channel_id"`
	Message   string       `json:"message_id"`
	Person    string       `json:"user_id"`
	Nonce     liveNonce    `json:"nonce"`
	Interval  int          `json:"heartbeat_interval"`
	Session   string       `json:"session_id"`
	ResumeURL string       `json:"resume_gateway_url"`
	User      liveUser     `json:"user"`
	Settings  liveSettings `json:"user_guild_settings"`
	resumable bool
	body      []byte
	people    []GuildMember // in the answer to a question for them
	voices    []guildVoice  // instead of the body of a large message
}

// A post can carry any kind of nonce. Only this app's own are strings that
// matter, and an odd one must not spoil the event it hangs on.
type liveNonce string

func (n *liveNonce) UnmarshalJSON(b []byte) error {
	var s string
	if len(b) <= 128 && json.Unmarshal(b, &s) == nil {
		*n = liveNonce(s)
	}
	return nil
}

func (d *liveData) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '{' {
		// OP 9's boolean says whether this session is resumable.
		d.resumable = len(b) == 4 && b[0] == 't'
		return nil
	}
	// Project only the top-level fields. In particular, never retain READY's
	// guild/member lists, private channels, user settings or account data
	// beyond the account's own ID.
	type fields liveData
	if json.Unmarshal(b, (*fields)(d)) != nil {
		*d = liveData{} // Unrelated events can use different ID types.
		return nil
	}
	if len(b) <= 36<<10 && (len(b) <= 32<<10 && (d.Channel != "" && (d.ID != "" || d.Person != "" && d.Message == "") || d.Nonce != "") ||
		voiceMatters(b)) {
		d.body = append([]byte(nil), b...)
	}
	if d.Nonce != "" && bytes.Contains(b, []byte(`"members"`)) {
		var found struct{ Members []GuildMember }
		_ = json.Unmarshal(b, &found)
		d.people = found.Members
	}
	if d.Session == "" && bytes.Contains(b, []byte(`"channel_overrides"`)) {
		d.Settings = settingsUpdate(b)
	}
	return nil
}

func (l *Live) dispatch(kind string, d liveData) {
	w := l.current()
	if d.Guild != "" && !valid(d.Guild) || l.voice(kind, &d) {
		return
	}
	e := LiveEvent{Kind: kind, GuildID: d.Guild, ChannelID: d.Channel}
	switch kind {
	case "MESSAGE_CREATE", "MESSAGE_UPDATE", "MESSAGE_DELETE", "MESSAGE_DELETE_BULK",
		"MESSAGE_REACTION_ADD", "MESSAGE_REACTION_ADD_MANY", "MESSAGE_REACTION_REMOVE",
		"MESSAGE_REACTION_REMOVE_ALL", "MESSAGE_REACTION_REMOVE_EMOJI",
		"MESSAGE_POLL_VOTE_ADD", "MESSAGE_POLL_VOTE_REMOVE":
		if !valid(d.Channel) {
			return
		}
		watched := d.Channel == w.channel && d.Guild == w.guild
		// Elsewhere in a guild an ephemeral reply cannot be delivered,
		// and the notification filter already excludes it. Do not scan
		// the entire body a second time just to look up its flags.
		if (kind == "MESSAGE_CREATE" || kind == "MESSAGE_UPDATE") && len(d.body) > 0 && (d.Guild == "" || watched) {
			if m := d.ephemeral(); m != nil {
				// It names no server, although it belongs to the open channel.
				if d.Channel == w.channel {
					l.hint(LiveEvent{Kind: kind, GuildID: w.guild, ChannelID: w.channel, MessageID: m.ID, NewMessage: m})
				}
				return
			}
		}
		notify := false
		if kind == "MESSAGE_CREATE" {
			notify, e.Mention, e.Group = l.alert(&d, time.Now())
		}
		// Elsewhere in a server only a mention is worth waking the reader.
		if d.Guild != "" && !watched && !notify {
			return
		}
		e.MessageID = d.ID
		if d.Message != "" {
			e.MessageID = d.Message
		}
		if kind != "MESSAGE_DELETE_BULK" && !valid(e.MessageID) {
			return
		}
		if kind == "MESSAGE_CREATE" && (watched || notify) && len(d.body) > 0 {
			// Use the same bounded, rich Message decoder as messageList.
			var m Message
			if json.Unmarshal(d.body, &m) == nil && !m.Truncated && valid(m.Author.ID) &&
				!m.Timestamp.IsZero() && m.ID == e.MessageID && m.ChannelID == d.Channel && m.GuildID == d.Guild {
				e.NewMessage = &m
			}
		}
		// A notification without its sender and text has nothing to show.
		e.Alert = notify && e.NewMessage != nil
		if !e.Alert {
			e.Mention, e.Group = false, false
			if d.Guild != "" && !watched {
				return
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
		if kind != "GUILD_UPDATE" {
			var states []VoiceState
			for _, g := range d.snapshot(kind) {
				states = append(states, g.states...)
			}
			l.voices.replace(d.ID, states)
		}
		e.GuildID = d.ID
	case "USER_GUILD_SETTINGS_UPDATE":
		if !d.Settings.known() {
			return
		}
		l.learn(d.Settings)
		// A server's row only changes the rules above. The private row also
		// carries the favorite DMs the inbox shows.
		if d.Settings.favorites == nil {
			return
		}
		e.FavoriteDMs = d.Settings.favorites
	case "USER_SETTINGS_PROTO_UPDATE", "USER_SETTINGS_UPDATE":
	case "TYPING_START":
		if d.Channel != w.channel || d.Guild != w.guild || !valid(d.Person) || d.Person == l.self {
			return
		}
		var who struct{ Member GuildMember }
		if json.Unmarshal(d.body, &who) != nil || who.Member.User.ID != d.Person {
			who.Member.User = User{ID: d.Person}
		}
		e.People = []User{who.Member.User}
		l.offer(e)
		return
	case "GUILD_MEMBERS_CHUNK":
		if d.Nonce == "" {
			return
		}
		e.Kind, e.Nonce = "MEMBERS", string(d.Nonce)
		for _, m := range d.people {
			if m.User.ID != "" && len(e.People) < searchLimit {
				e.People = append(e.People, m.User)
			}
		}
		l.offer(e)
		return
	case "INTERACTION_SUCCESS", "INTERACTION_FAILURE":
		if d.Nonce == "" {
			return
		}
		e.Nonce = string(d.Nonce)
	case "INTERACTION_MODAL_CREATE":
		if d.Nonce == "" {
			return
		}
		e.Nonce = string(d.Nonce)
		var form Modal
		if json.Unmarshal(d.body, &form) == nil && valid(form.ID) && form.CustomID != "" {
			e.Form = &form // Without one, the UI says the form needs Discord.
		}
	case "APPLICATION_COMMAND_AUTOCOMPLETE_RESPONSE":
		var found struct{ Choices []wireChoice }
		if d.Nonce == "" || json.Unmarshal(d.body, &found) != nil {
			return
		}
		e.Kind, e.Nonce, e.Choices = "SUGGESTIONS", string(d.Nonce), choicesOf(found.Choices)
	default:
		return
	}
	l.hint(e)
}

const searchLimit = 8

// ephemeral returns a post only this account can see, or nil for any other.
func (d *liveData) ephemeral() *Message {
	var head struct {
		Flags uint64 `json:"flags"`
	}
	if json.Unmarshal(d.body, &head) != nil || head.Flags&FlagEphemeral == 0 {
		return nil
	}
	var m Message
	if json.Unmarshal(d.body, &m) != nil || !valid(m.ID) || !valid(m.Author.ID) || m.Timestamp.IsZero() || m.ChannelID != d.Channel {
		return nil
	}
	return &m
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
	ready, pending := false, false
	defer func() {
		if ready && ctx.Err() != nil {
			l.goodbye(conn)
		}
		conn.Close()
	}()
	conn.SetReadLimit(liveWireLimit)
	frames, done := make(chan liveFrame), make(chan struct{})
	defer close(done)
	go func() {
		var decoder liveDecoder
		for {
			f := liveFrame{Op: -1}
			f.err = decoder.readFrame(conn, &f)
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
	var beat, subscribe, search <-chan time.Time
	timeout := time.After(12 * time.Second)
	stage := "HELLO"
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
			if w.guild != "" && !s.subscribed[w.guild] {
				if !send(37, subscription(w.guild)) {
					return reconnectLive
				}
				s.subscribed[w.guild] = true
				// A post could have arrived between the initial REST read and
				// this first subscription. Ask the UI to reconcile once.
				l.hint(LiveEvent{Kind: "SUBSCRIBED", GuildID: w.guild})
				subscribe = time.After(time.Second) // Coalesce rapid navigation.
			}
		case <-l.voices.wished:
			if ready && !l.grant(s, send) {
				return reconnectLive
			}
		case <-l.asked:
			if ready && search == nil {
				search = time.After(700 * time.Millisecond)
			}
		case <-search:
			search = nil
			if q := l.question(); q.guild == l.current().guild && !send(8, map[string]any{"guild_id": []string{q.guild},
				"query": q.name, "limit": searchLimit, "presences": false, "nonce": q.nonce}) {
				return reconnectLive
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
					if l.self != "" {
						l.voices.renew()
					}
					l.self, l.rules = string(f.D.User), nil
					l.learn(f.D.Settings)
					l.voices.reset(l.self)
				}
				if f.S != nil && *f.S > s.seq {
					s.seq = *f.S
				}
				if f.T == "READY" || f.T == "RESUMED" && s.id != "" {
					stage = "WS"
					ready, timeout = true, nil
					subscribe = time.After(0)
					l.status(LiveEvent{Kind: "CONNECTED", FavoriteDMs: f.D.Settings.favorites, Session: s.id})
					l.voices.signal(VoiceSignal{Online: s.id})
					if !l.grant(s, send) {
						return reconnectLive
					}
				} else if ready {
					l.dispatch(f.T, f.D)
				}
			}
		}
	}
}
