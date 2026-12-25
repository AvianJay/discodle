// Package voice keeps a call with a Discord voice server: its gateway, the
// encrypted packets in both directions, and the end-to-end encryption (DAVE)
// inside of them. The main gateway, which hands out the ticket, and everything
// that makes a sound are elsewhere.
package voice

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/godave"
	"github.com/gorilla/websocket"
	"github.com/thomas-vilte/dave-go/session"
)

// Ticket is what the main gateway answers when this account joins a channel.
type Ticket struct {
	Endpoint, Token string // from VOICE_SERVER_UPDATE
	Session         string // from this account's VOICE_STATE_UPDATE
	User, Channel   string
	Server          string // the guild, or the channel itself in a private call
}

// Sink takes what the others say. A number stands for one speaker. An empty
// packet has a place in the order, but no sound in it.
type Sink interface {
	Push(id uint32, seq uint16, packet []byte)
	Drop(id uint32)
}

// State of a connection.
type State int

const (
	Connecting  State = iota
	Connected         // sound can flow
	Interrupted       // the gateway is gone, and is being called again
	Ended             // see Err
)

// How a connection can end.
var (
	// ErrStale means that joining the channel again may work.
	ErrStale = errors.New("voice: the session is over")
	// ErrRemoved means that Discord took this account out of the channel.
	ErrRemoved = errors.New("voice: removed from the channel")
	// ErrRefused means that the voice server will not talk to this app.
	ErrRefused = errors.New("voice: refused by the server")

	errLost = errors.New("voice: connection lost")
)

// Options of a connection. Only Agent is needed.
type Options struct {
	Agent string // names this app to the server
	// Changed is called after every change of Info, from any goroutine.
	Changed func()
	// Trace reports progress to a diagnostic tool. It never sees a user, a
	// token, a key or an address.
	Trace func(string)

	dial func(ctx context.Context, url string) (*websocket.Conn, error)
}

// Info is a snapshot for display.
type Info struct {
	State State
	// Ping is the way to the voice server and back, 0 while unknown.
	Ping time.Duration
	// Private is true while the sound is encrypted from end to end. Stage
	// channels have only the encryption between app and server.
	Private bool
	// Detail names what went wrong last, in a few technical words.
	Detail string
}

// Conn is one session on a voice server. It resumes the session after a short
// break by itself. When it ends for good, the caller decides what is next.
type Conn struct {
	ticket Ticket
	opt    Options
	sink   Sink
	dave   *session.Session
	cancel context.CancelFunc
	done   chan struct{}
	out    chan []byte // coded frames; nil ends a sentence
	broken chan error  // from the packet side
	tasks  sync.WaitGroup

	wire sync.Mutex // writing, and ws
	ws   *websocket.Conn

	line atomic.Pointer[line]

	// Only for the worker.
	seq       int
	described bool // there is a session to resume
	ssrc      uint32

	mu       sync.Mutex
	info     Info
	err      error
	speakers map[uint32]*speaker
	talking  bool
}

type speaker struct {
	user string
	last time.Time // when something was heard from them
}

// line is the encrypted path for sound. It exists once the keys are known.
type line struct {
	sock *net.UDPConn
	out  outgoing
	in   incoming
}

const (
	stageLimit  = 12 * time.Second // for each step of the greeting
	mostBeat    = 5 * time.Second  // as Discord's web client
	resumeLimit = 90 * time.Second
	greetings   = 3 // attempts with one ticket before there is a session
	readLimit   = 1 << 20
	talkMemory  = 400 * time.Millisecond
	frameTime   = 20 * time.Millisecond
	frameClock  = 960 // samples at 48 kHz
)

// Dial starts a connection. It never fails right away; see Info and Done.
func Dial(t Ticket, sink Sink, opt Options) *Conn {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Conn{ticket: t, opt: opt, sink: sink, cancel: cancel, done: make(chan struct{}),
		out: make(chan []byte, 16), broken: make(chan error, 1), seq: -1, speakers: make(map[uint32]*speaker)}
	if c.opt.dial == nil {
		if c.opt.dial = dialer(opt.Agent); !trusted(t.Endpoint) {
			c.broken <- ErrRefused
		}
	}
	c.dave = session.New(godave.UserID(t.User), davePort{c}, session.WithStrictEncrypt(),
		session.WithLogger(slog.New(traceHandler{c.trace})))
	channel, _ := strconv.ParseUint(t.Channel, 10, 64)
	c.dave.SetChannelID(godave.ChannelID(channel))
	go c.run(ctx)
	return c
}

// Close leaves the voice server and returns when nothing is running anymore.
func (c *Conn) Close() {
	c.cancel()
	<-c.done
}

// Done is closed when the connection ended, by Close or for the reason in Err.
func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Conn) Info() Info {
	state := c.dave.State()
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.info
	i.Private = state.Ready && state.ProtocolVersion > 0
	return i
}

// Speaking lists the users who were heard just now.
func (c *Conn) Speaking() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var users []string
	for _, s := range c.speakers {
		if time.Since(s.last) < talkMemory && !slices.Contains(users, s.user) {
			users = append(users, s.user)
		}
	}
	return users
}

func (c *Conn) trace(s string) {
	if c.opt.Trace != nil {
		c.opt.Trace(s)
	}
}

func (c *Conn) set(change func(*Info)) {
	c.mu.Lock()
	before := c.info
	change(&c.info)
	changed := c.info != before
	c.mu.Unlock()
	if changed && c.opt.Changed != nil {
		c.opt.Changed()
	}
}

func (c *Conn) state(s State) { c.set(func(i *Info) { i.State = s }) }

func (c *Conn) detail(s string) {
	c.trace(s)
	c.set(func(i *Info) { i.Detail = s })
}

func (c *Conn) run(ctx context.Context) {
	defer close(c.done)
	var end error
	select {
	case end = <-c.broken:
	default:
	}
	var lost time.Time
	for tries := 0; end == nil && ctx.Err() == nil; {
		err := c.serve(ctx)
		if ctx.Err() != nil {
			break
		}
		if !errors.Is(err, errLost) {
			end = err
			break
		}
		if c.Info().State == Connected {
			lost, tries = time.Now(), 0
			c.state(Interrupted)
		}
		tries++
		if !c.described && tries >= greetings || c.described && time.Since(lost) > resumeLimit {
			end = ErrStale
			break
		}
		wait := min(500*time.Millisecond<<min(tries-1, 4), 5*time.Second) + rand.N(250*time.Millisecond)
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		case err := <-c.broken:
			end = err
		}
	}
	c.cancel()
	c.unplug()
	c.tasks.Wait()
	_ = c.dave.Close()
	c.mu.Lock()
	c.err = end
	for id := range c.speakers {
		c.sink.Drop(id)
	}
	clear(c.speakers)
	c.mu.Unlock()
	c.state(Ended)
}

// trusted keeps the token of a call on Discord's own hosts.
func trusted(endpoint string) bool {
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		host = endpoint
	} else if n, err := strconv.Atoi(port); err != nil || n <= 0 || n > 65535 {
		return false
	}
	name, ok := strings.CutSuffix(host, ".discord.media")
	if !ok {
		if name, ok = strings.CutSuffix(host, ".discord.gg"); !ok {
			return false
		}
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return name != ""
}

// verdict sorts the ways in which the gateway can hang up.
func verdict(err error) error {
	var closed *websocket.CloseError
	if errors.As(err, &closed) {
		switch closed.Code {
		case 4014, 4021, 4022:
			return ErrRemoved
		case 4004, 4006, 4009, 4011:
			return ErrStale
		case 4001, 4002, 4003, 4005, 4012, 4016, 4017, 4020:
			return ErrRefused
		}
	}
	return errLost
}

func reason(err error) string {
	var closed *websocket.CloseError
	if errors.As(err, &closed) {
		return "WS " + strconv.Itoa(closed.Code)
	}
	return "WS network"
}

type message struct {
	op   int
	seq  int    // -1 for none
	data []byte // JSON, or all that follows the opcode of a binary message
	err  error
}

func receive(ws *websocket.Conn) message {
	kind, b, err := ws.ReadMessage()
	if err != nil {
		return message{err: err}
	}
	if kind == websocket.BinaryMessage {
		if len(b) < 3 {
			return message{op: -1, seq: -1}
		}
		return message{op: int(b[2]), seq: int(binary.BigEndian.Uint16(b)), data: b[3:]}
	}
	m := struct {
		Op  *int            `json:"op"`
		Seq *int            `json:"seq"`
		D   json.RawMessage `json:"d"`
	}{}
	if json.Unmarshal(b, &m) != nil || m.Op == nil {
		return message{op: -1, seq: -1}
	}
	out := message{op: *m.Op, seq: -1, data: m.D}
	if m.Seq != nil {
		out.seq = *m.Seq
	}
	return out
}

func (c *Conn) write(kind int, b []byte) error {
	c.wire.Lock()
	defer c.wire.Unlock()
	if c.ws == nil {
		return errLost
	}
	_ = c.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return c.ws.WriteMessage(kind, b)
}

func (c *Conn) send(op int, data any) error {
	b, err := json.Marshal(struct {
		Op int `json:"op"`
		D  any `json:"d"`
	}{op, data})
	if err != nil {
		return err
	}
	return c.write(websocket.TextMessage, b)
}

const (
	opIdentify          = 0
	opSelectProtocol    = 1
	opReady             = 2
	opHeartbeat         = 3
	opDescription       = 4
	opSpeaking          = 5
	opHeartbeatACK      = 6
	opResume            = 7
	opHello             = 8
	opResumed           = 9
	opClientsConnect    = 11
	opVideo             = 12
	opClientDisconnect  = 13
	opPrepareTransition = 21
	opExecuteTransition = 22
	opTransitionReady   = 23
	opPrepareEpoch      = 24
	opExternalSender    = 25
	opKeyPackage        = 26
	opProposals         = 27
	opCommitWelcome     = 28
	opAnnounceCommit    = 29
	opWelcome           = 30
	opInvalidCommit     = 31
)

// serve handles one WebSocket, from the greeting until it breaks.
func (c *Conn) serve(ctx context.Context) error {
	ws, err := c.opt.dial(ctx, "wss://"+c.ticket.Endpoint+"/?v=8")
	if err != nil {
		c.detail("WS dial")
		return errLost
	}
	ws.SetReadLimit(readLimit)
	c.wire.Lock()
	c.ws = ws
	c.wire.Unlock()
	defer func() {
		c.wire.Lock()
		c.ws = nil
		c.wire.Unlock()
		ws.Close()
	}()
	messages, done := make(chan message), make(chan struct{})
	defer close(done)
	go func() {
		for {
			m := receive(ws)
			select {
			case messages <- m:
			case <-done:
				return
			}
			if m.err != nil {
				return
			}
		}
	}()
	var beat <-chan time.Time
	var interval time.Duration
	unanswered := 0
	stage := time.NewTimer(stageLimit)
	defer stage.Stop()
	heartbeat := func() error {
		unanswered++
		beat = time.After(interval)
		return c.send(opHeartbeat, map[string]any{"t": time.Now().UnixMilli(), "seq_ack": c.seq})
	}
	for {
		select {
		case <-ctx.Done():
			c.wire.Lock()
			_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
			c.wire.Unlock()
			return ctx.Err()
		case err := <-c.broken:
			return err
		case <-stage.C:
			c.detail("WS timeout")
			return errLost
		case <-beat:
			if unanswered > 1 {
				c.detail("WS heartbeat")
				return errLost
			}
			if heartbeat() != nil {
				return errLost
			}
		case m := <-messages:
			if m.err != nil {
				c.detail(reason(m.err))
				return verdict(m.err)
			}
			if m.seq >= 0 {
				c.seq = m.seq
			}
			switch m.op {
			case opHello:
				var d struct {
					Interval float64 `json:"heartbeat_interval"`
				}
				if json.Unmarshal(m.data, &d) != nil || d.Interval < 100 || d.Interval > 600000 {
					c.detail("WS hello")
					return ErrRefused
				}
				if interval != 0 {
					continue
				}
				interval = min(time.Duration(d.Interval)*time.Millisecond, mostBeat)
				beat = time.After(rand.N(interval))
				stage.Reset(stageLimit)
				if err := c.greet(); err != nil {
					return errLost
				}
			case opHeartbeat:
				if interval != 0 && heartbeat() != nil {
					return errLost
				}
			case opHeartbeatACK:
				unanswered = 0
				var d struct {
					T int64 `json:"t"`
				}
				if json.Unmarshal(m.data, &d) == nil && d.T > 0 {
					c.measured(time.Duration(time.Now().UnixMilli()-d.T)*time.Millisecond, false)
				}
			case opResumed:
				stage.Stop()
				c.trace("resumed")
				c.mu.Lock()
				talking := c.talking
				c.mu.Unlock()
				_ = c.announce(talking)
				c.set(func(i *Info) { i.State, i.Detail = Connected, "" })
			case opDescription:
				if err := c.describe(ctx, m.data); err != nil {
					return err
				}
				stage.Stop()
			default:
				if err := c.handle(ctx, m); err != nil {
					return err
				}
			}
		}
	}
}

// greet starts a session, or asks for the old one back.
func (c *Conn) greet() error {
	if c.described {
		return c.send(opResume, map[string]any{"server_id": c.ticket.Server, "session_id": c.ticket.Session,
			"token": c.ticket.Token, "seq_ack": c.seq})
	}
	c.unplug()
	return c.send(opIdentify, map[string]any{"server_id": c.ticket.Server, "user_id": c.ticket.User,
		"session_id": c.ticket.Session, "token": c.ticket.Token, "video": false,
		"max_dave_protocol_version": c.dave.MaxSupportedProtocolVersion()})
}

// handle takes every message that is not about the connection itself.
func (c *Conn) handle(ctx context.Context, m message) error {
	var d struct {
		User       string   `json:"user_id"`
		Users      []string `json:"user_ids"`
		SSRC       uint32   `json:"ssrc"`
		AudioSSRC  uint32   `json:"audio_ssrc"`
		Transition uint16   `json:"transition_id"`
		Version    uint16   `json:"protocol_version"`
		Epoch      int      `json:"epoch"`
	}
	binaryOnly := m.op == opExternalSender || m.op == opProposals || m.op == opAnnounceCommit || m.op == opWelcome
	if !binaryOnly && len(m.data) > 0 && m.op != opReady && json.Unmarshal(m.data, &d) != nil {
		return nil // Something new. It cannot be what this app waits for.
	}
	began := time.Now()
	switch m.op {
	case opReady:
		return c.open(ctx, m.data)
	case opSpeaking:
		c.introduce(d.User, d.SSRC)
	case opVideo:
		c.introduce(d.User, d.AudioSSRC)
	case opClientsConnect:
		for _, u := range d.Users {
			c.dave.AddUser(godave.UserID(u))
		}
	case opClientDisconnect:
		c.dave.RemoveUser(godave.UserID(d.User))
		c.forget(d.User, 0)
	case opPrepareTransition:
		c.dave.OnDavePrepareTransition(d.Transition, d.Version)
	case opExecuteTransition:
		c.dave.OnDaveExecuteTransition(d.Transition)
	case opPrepareEpoch:
		c.dave.OnDavePrepareEpoch(d.Epoch, d.Version)
	case opExternalSender:
		c.dave.OnDaveMLSExternalSenderPackage(m.data)
	case opProposals:
		c.dave.OnDaveMLSProposals(m.data)
	case opAnnounceCommit, opWelcome:
		if len(m.data) < 2 {
			return nil
		}
		id, body := binary.BigEndian.Uint16(m.data), m.data[2:]
		if m.op == opWelcome {
			c.dave.OnDaveMLSWelcome(id, body)
		} else {
			c.dave.OnDaveMLSPrepareCommitTransition(id, body)
		}
	default:
		return nil
	}
	if m.op >= opPrepareTransition {
		c.trace("DAVE message " + strconv.Itoa(m.op) + ", " + strconv.Itoa(int(time.Since(began).Milliseconds())) + " ms")
		if c.opt.Changed != nil {
			c.opt.Changed() // Info says whether the call is private.
		}
	}
	return nil
}

// introduce learns which number stands for whom.
func (c *Conn) introduce(user string, ssrc uint32) {
	if ssrc == 0 || user == "" || user == c.ticket.User {
		return
	}
	c.forget(user, ssrc)
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.speakers[ssrc]; s != nil {
		s.user = user
	} else {
		c.speakers[ssrc] = &speaker{user: user}
	}
}

// forget drops the numbers of a user who left, except for one.
func (c *Conn) forget(user string, except uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, s := range c.speakers {
		if s.user == user && id != except {
			delete(c.speakers, id)
			c.sink.Drop(id)
		}
	}
}

// measured keeps the last round trip. Packets take the way that matters, so
// the gateway's own answer only counts until the first one came back.
func (c *Conn) measured(d time.Duration, packet bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if packet || c.info.Ping == 0 {
		c.info.Ping = max(d, time.Millisecond)
	}
}

// announce says that this account begins or stops to speak.
func (c *Conn) announce(talking bool) error {
	c.mu.Lock()
	c.talking = talking
	ssrc := c.ssrc
	c.mu.Unlock()
	flag := 0
	if talking {
		flag = 1
	}
	return c.send(opSpeaking, map[string]any{"speaking": flag, "delay": 0, "ssrc": ssrc})
}

// davePort carries the messages of the end-to-end encryption to the gateway.
type davePort struct{ c *Conn }

func (p davePort) binary(op byte, b []byte) error {
	return p.c.write(websocket.BinaryMessage, append([]byte{op}, b...))
}
func (p davePort) SendMLSKeyPackage(b []byte) error    { return p.binary(opKeyPackage, b) }
func (p davePort) SendMLSCommitWelcome(b []byte) error { return p.binary(opCommitWelcome, b) }
func (p davePort) SendReadyForTransition(id uint16) error {
	return p.c.send(opTransitionReady, map[string]any{"transition_id": id})
}
func (p davePort) SendInvalidCommitWelcome(id uint16) error {
	return p.c.send(opInvalidCommit, map[string]any{"transition_id": id})
}

// traceHandler passes on only the fixed text of a warning. What the library
// attaches to it names users and channels.
type traceHandler struct{ trace func(string) }

func (h traceHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelWarn }
func (h traceHandler) Handle(_ context.Context, r slog.Record) error {
	h.trace("DAVE: " + r.Message)
	return nil
}
func (h traceHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h traceHandler) WithGroup(string) slog.Handler      { return h }
