package voice

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/thomas-vilte/mls-go/ciphersuite"
	"github.com/thomas-vilte/mls-go/credentials"
	"github.com/thomas-vilte/mls-go/framing"
	"github.com/thomas-vilte/mls-go/group"
	"github.com/thomas-vilte/mls-go/keypackages"
)

// server stands in for a Discord voice server. It speaks the gateway protocol,
// relays packets without being able to read them, and is the delivery service
// of the MLS group, with real keys, proposals and commits.
type server struct {
	t       testing.TB
	web     *httptest.Server
	sock    *net.UDPConn
	channel string
	version int // of DAVE
	modes   []string
	noUDP   bool   // swallow every packet, as some firewalls do
	slow    string // the user whose commits always come too late, or "all"
	spoil   string // the user who gets the next change of the group with a wrong byte
	forge   string // the user who is told that somebody else is the server
	ghost   string // the user whom nobody is told about
	gather  bool   // keep proposals, to send them all in one message
	linger  bool   // do not begin a new epoch before told to
	instant bool   // begin the first epoch of a group without waiting for anybody
	reset   bool   // the last member is asked for a new key package

	mu      sync.Mutex
	clients map[string]*client
	number  uint32
	relayed [][]byte // bodies as the server sees them
	failed  []string

	signer      *ecdsa.PrivateKey
	external    []byte
	epoch       uint64
	leaves      []string // users in the group, by leaf
	pending     map[string][]byte
	proposed    []proposal // waiting for a commit
	transitions []uint16   // not executed yet
	transition  uint16
	ready       map[string]uint16 // the last transition that a user is ready for
	invalidated int
	commits     map[string]int // that came from a user
}

type proposal struct {
	about string // "+user" or "-user"
	body  []byte
	sent  bool
}

type client struct {
	user, session, token string
	ws                   *websocket.Conn
	ssrc                 uint32
	aead                 cipher.AEAD
	key                  []byte
	mode                 string
	addr                 *net.UDPAddr
	count                uint32
	seq                  int
	log                  []numbered
	speaking             []int
	resumes, greetings   int
}

type numbered struct {
	seq  int
	kind int
	data []byte
}

func newServer(t testing.TB, version int) *server {
	t.Helper()
	s := &server{t: t, channel: "987654321", version: version, modes: []string{"xsalsa20_poly1305", modeChaCha, modeAES},
		clients: make(map[string]*client), pending: make(map[string][]byte), ready: make(map[string]uint16), commits: make(map[string]int), number: 1000}
	var err error
	if s.signer, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	public, err := s.signer.PublicKey.ECDH()
	if err != nil {
		t.Fatal(err)
	}
	s.external = append(vector(public.Bytes()), credentials.NewBasicCredentialFromUint64(1).Marshal()...)
	if s.sock, err = net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}); err != nil {
		t.Fatal(err)
	}
	s.web = httptest.NewServer(http.HandlerFunc(s.accept))
	go s.relay()
	t.Cleanup(func() {
		s.sock.Close()
		s.web.CloseClientConnections()
		s.web.Close()
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, f := range s.failed {
			t.Error(f)
		}
	})
	return s
}

// vector is the variable-size vector of MLS.
func vector(b []byte) []byte {
	n := len(b)
	switch {
	case n < 1<<6:
		return append([]byte{byte(n)}, b...)
	case n < 1<<14:
		return append([]byte{0x40 | byte(n>>8), byte(n)}, b...)
	}
	return append([]byte{0x80 | byte(n>>24), byte(n >> 16), byte(n >> 8), byte(n)}, b...)
}

func (s *server) fail(format string, args ...any) {
	s.failed = append(s.failed, fmt.Sprintf(format, args...))
}

func (s *server) dial(ctx context.Context, url string) (*websocket.Conn, error) {
	if !strings.HasPrefix(url, "wss://") || !strings.HasSuffix(url, "/?v=8") {
		return nil, fmt.Errorf("odd address %q", url)
	}
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, strings.Replace(s.web.URL, "http", "ws", 1)+"/?v=8", nil)
	return ws, err
}

func (s *server) ticket(user string) Ticket {
	return Ticket{Endpoint: "test-1.discord.media:443", Token: "token-" + user, Session: "session-" + user,
		User: user, Channel: s.channel, Server: "555"}
}

func (s *server) accept(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	_ = ws.WriteJSON(map[string]any{"op": 8, "d": map[string]any{"v": 8, "heartbeat_interval": 13750.0}})
	var c *client
	for {
		kind, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		s.mu.Lock()
		if kind == websocket.BinaryMessage {
			s.binary(c, b[0], b[1:])
		} else if next := s.text(c, ws, b); next != nil {
			c = next
		}
		s.mu.Unlock()
	}
}

func (s *server) text(c *client, ws *websocket.Conn, b []byte) *client {
	var m struct {
		Op int
		D  map[string]any
	}
	if err := json.Unmarshal(b, &m); err != nil {
		s.fail("bad JSON: %v", err)
		return nil
	}
	hangUp := func(code int) *client {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
		return nil
	}
	if c == nil && m.Op != opIdentify && m.Op != opResume {
		s.fail("opcode %d before the greeting", m.Op)
		return hangUp(4003)
	}
	switch m.Op {
	case opIdentify:
		user, _ := m.D["user_id"].(string)
		if m.D["token"] != "token-"+user || m.D["session_id"] != "session-"+user || m.D["server_id"] != "555" {
			return hangUp(4004)
		}
		if int(m.D["max_dave_protocol_version"].(float64)) < s.version {
			return hangUp(4017)
		}
		s.number++
		c = &client{user: user, ws: ws, ssrc: s.number, seq: 0}
		if old := s.clients[user]; old != nil {
			c.greetings = old.greetings
		}
		c.greetings++
		s.clients[user] = c
		at := s.sock.LocalAddr().(*net.UDPAddr)
		s.json(c, opReady, map[string]any{"ssrc": c.ssrc, "ip": at.IP.String(), "port": at.Port, "modes": s.modes,
			"experiments": []string{}, "streams": []any{}}, false)
		return c
	case opResume:
		for _, old := range s.clients {
			if m.D["session_id"] != "session-"+old.user || old.key == nil {
				continue
			}
			c = old
			c.ws = ws
			c.resumes++
			seen := int(m.D["seq_ack"].(float64))
			s.json(c, opResumed, nil, false)
			for _, n := range c.log {
				if n.seq > seen {
					_ = ws.WriteMessage(n.kind, n.data)
				}
			}
			return c
		}
		return hangUp(4006)
	case opSelectProtocol:
		data := m.D["data"].(map[string]any)
		if c.key != nil {
			s.fail("selected a protocol twice")
			return hangUp(4006)
		}
		if c.addr == nil || data["address"] != c.addr.IP.String() || int(data["port"].(float64)) != c.addr.Port {
			s.fail("selected a protocol with %v, seen from %v", data, c.addr)
		}
		c.mode = data["mode"].(string)
		c.key = make([]byte, 32)
		_, _ = rand.Read(c.key)
		c.aead, _ = newCipher(c.mode, c.key)
		numbers := make([]int, 32)
		for i, v := range c.key {
			numbers[i] = int(v)
		}
		s.json(c, opDescription, map[string]any{"mode": c.mode, "secret_key": numbers, "audio_codec": "opus",
			"dave_protocol_version": s.version, "media_session_id": "x"}, false)
		others := []string{} // An empty list, not null.
		for _, o := range s.clients {
			if o != c && o.key != nil {
				others = append(others, o.user)
			}
		}
		s.json(c, opClientsConnect, map[string]any{"user_ids": others}, true)
		for _, o := range s.clients {
			if o != c && o.key != nil && c.user != s.ghost {
				s.json(o, opClientsConnect, map[string]any{"user_ids": []string{c.user}}, true)
				s.json(o, opSpeaking, map[string]any{"user_id": c.user, "ssrc": c.ssrc, "speaking": 0}, true)
				s.json(c, opSpeaking, map[string]any{"user_id": o.user, "ssrc": o.ssrc, "speaking": 0}, true)
			}
		}
		if s.version > 0 {
			external := bytes.Clone(s.external)
			if c.user == s.forge {
				external[len(external)-1]++
			}
			s.raw(c, opExternalSender, external)
		}
	case opHeartbeat:
		if m.D["t"] == nil || m.D["seq_ack"] == nil {
			s.fail("heartbeat without its fields: %v", m.D)
		}
		s.json(c, opHeartbeatACK, map[string]any{"t": m.D["t"]}, false)
	case opSpeaking:
		if uint32(m.D["ssrc"].(float64)) != c.ssrc {
			s.fail("speaking with another number")
		}
		c.speaking = append(c.speaking, int(m.D["speaking"].(float64)))
	case opTransitionReady:
		s.ready[c.user] = uint16(m.D["transition_id"].(float64))
		if !s.linger {
			s.execute()
		}
	case opInvalidCommit:
		// Out of the group, and in again with the key package that follows.
		s.invalidated++
		if i := s.leaf(c.user); i >= 0 {
			s.propose("-"+c.user, group.NewRemoveProposal(group.LeafNodeIndex(i)))
		}
	default:
		s.fail("unexpected opcode %d", m.Op)
	}
	return nil
}

func (s *server) json(c *client, op int, d any, keep bool) {
	m := map[string]any{"op": op, "d": d}
	if keep {
		c.seq++
		m["seq"] = c.seq
	}
	b, err := json.Marshal(m)
	if err != nil {
		s.fail("%v", err)
		return
	}
	if keep {
		c.log = append(c.log, numbered{c.seq, websocket.TextMessage, b})
	}
	_ = c.ws.WriteMessage(websocket.TextMessage, b)
}

func (s *server) raw(c *client, op byte, body []byte) {
	c.seq++
	b := binary.BigEndian.AppendUint16(nil, uint16(c.seq))
	b = append(append(b, op), body...)
	c.log = append(c.log, numbered{c.seq, websocket.BinaryMessage, b})
	_ = c.ws.WriteMessage(websocket.BinaryMessage, b)
}

// sign makes an MLS proposal as the external sender of the group.
func (s *server) sign(p *group.Proposal) []byte {
	id, _ := strconv.ParseUint(s.channel, 10, 64)
	m, err := framing.NewPublicMessage(framing.FramedContent{
		GroupID: binary.BigEndian.AppendUint64(nil, id), Epoch: s.epoch,
		Sender:            framing.Sender{Type: framing.SenderTypeExternal},
		AuthenticatedData: []byte{}, Body: framing.ProposalBody{Data: group.ProposalMarshal(p)},
	}, ciphersuite.NewSignaturePrivateKey(s.signer), nil, nil, ciphersuite.MLS128DHKEMP256)
	if err != nil {
		s.fail("proposal: %v", err)
		return nil
	}
	return framing.NewMLSMessagePublic(m).Marshal()
}

func (s *server) propose(about string, p *group.Proposal) {
	s.proposed = append(s.proposed, proposal{about: about, body: s.sign(p)})
	if !s.gather {
		s.spread()
	}
}

// spread sends the proposals that were not sent yet, in one message.
func (s *server) spread() {
	for _, c := range s.clients {
		if c.key == nil || s.epoch > 0 && s.leaf(c.user) < 0 {
			continue
		}
		var list []byte
		for _, p := range s.proposed {
			if !p.sent && p.about[1:] != c.user {
				list = append(list, p.body...)
			}
		}
		if list != nil {
			s.raw(c, opProposals, append([]byte{0}, vector(list)...))
		}
	}
	for i := range s.proposed {
		s.proposed[i].sent = true
	}
}

// revoke takes the last proposal back.
func (s *server) revoke() {
	p := s.proposed[len(s.proposed)-1]
	s.proposed = s.proposed[:len(s.proposed)-1]
	m, err := framing.UnmarshalMLSMessage(p.body)
	if err != nil {
		s.fail("%v", err)
		return
	}
	public, _ := m.AsPublic()
	signed := framing.AuthenticatedContent{WireFormat: framing.WireFormatPublicMessage, Content: public.Content, Auth: public.Auth}
	ref := group.ComputeProposalRef(signed.Marshal(), ciphersuite.MLS128DHKEMP256)
	for _, c := range s.clients {
		if c.key != nil && p.about[1:] != c.user {
			s.raw(c, opProposals, append([]byte{1}, vector(vector(ref))...))
		}
	}
}

func (s *server) leaf(user string) int {
	for i, u := range s.leaves {
		if u == user {
			return i
		}
	}
	return -1
}

func (s *server) binary(c *client, op byte, b []byte) {
	switch op {
	case opKeyPackage:
		kp, err := keypackages.UnmarshalKeyPackage(b)
		if err != nil {
			s.fail("key package: %v", err)
			return
		}
		var old []byte
		for _, p := range s.proposed {
			if p.sent {
				old = append(old, p.body...)
			}
		}
		s.pending[c.user] = b
		s.propose("+"+c.user, group.NewAddProposal(kp))
		if s.epoch == 0 && old != nil {
			// It has a group of its own now and may commit as well.
			s.raw(c, opProposals, append([]byte{0}, vector(old)...))
		}
		if s.reset {
			// Whoever comes first is told nothing of the kind.
			s.reset = false
			s.json(c, opPrepareTransition, map[string]any{"transition_id": 0, "protocol_version": s.version}, true)
		}
	case opCommitWelcome:
		m, size := apart(b)
		if m == nil {
			s.fail("a commit that cannot be read")
			return
		}
		pub, ok := m.AsPublic()
		if !ok {
			s.fail("a commit nobody can check")
			return
		}
		s.commits[c.user]++
		if pub.Content.Epoch != s.epoch || len(s.proposed) == 0 || c.user == s.slow || s.slow == "all" {
			return // Another member was faster.
		}
		data, _ := pub.Content.CommitData()
		parsed, err := group.UnmarshalCommit(data)
		if err != nil {
			s.fail("commit: %v", err)
			return
		}
		if s.epoch > 0 && len(parsed.Proposals) != len(s.proposed) {
			return // It has to be for all of them.
		}
		s.commit(c, b[:size], b[size:])
	default:
		s.fail("unexpected binary opcode %d", op)
	}
}

// apart finds the end of the commit. A bare Welcome may follow, which starts
// with the number of the cipher suite.
func apart(b []byte) (*framing.MLSMessage, int) {
	if m, err := framing.UnmarshalMLSMessage(b); err == nil {
		return m, len(b)
	}
	for i := 64; i+2 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 2 {
			continue
		}
		if _, err := group.UnmarshalWelcome(b[i:]); err != nil {
			continue
		}
		if m, err := framing.UnmarshalMLSMessage(b[:i]); err == nil {
			return m, i
		}
	}
	return nil, 0
}

// commit makes the first valid commit of an epoch the one that counts.
func (s *server) commit(by *client, commit, welcome []byte) {
	members := append([]string(nil), s.leaves...)
	if s.epoch == 0 {
		members = []string{by.user}
		s.leaves = []string{by.user}
	}
	var added []string
	for _, p := range s.proposed {
		user := p.about[1:]
		switch {
		case p.about[0] == '-':
			if i := s.leaf(user); i >= 0 {
				s.leaves[i] = ""
			}
		case user != by.user || s.epoch != 0:
			added = append(added, user)
		}
	}
	for _, u := range added {
		if i := s.leaf(""); i >= 0 {
			s.leaves[i] = u
		} else {
			s.leaves = append(s.leaves, u)
		}
		delete(s.pending, u)
	}
	s.epoch++
	s.proposed = nil
	id := uint16(0)
	if s.epoch > 1 || !s.instant {
		s.transition++
		id = s.transition
		s.transitions = append(s.transitions, id)
	}
	for _, u := range members {
		if s.leaf(u) >= 0 && !slices.Contains(added, u) {
			s.announce(u, opAnnounceCommit, id, commit)
		}
	}
	for _, u := range added {
		s.announce(u, opWelcome, id, welcome)
	}
}

func (s *server) announce(user string, op byte, id uint16, body []byte) {
	c := s.clients[user]
	if c == nil {
		return
	}
	b := append(binary.BigEndian.AppendUint16(nil, id), body...)
	if user == s.spoil {
		b[len(b)-1]++
		s.spoil = ""
	}
	s.raw(c, op, b)
}

// execute begins the transitions that everybody is ready for.
func (s *server) execute() {
	for len(s.transitions) > 0 {
		id := s.transitions[0]
		for _, c := range s.clients {
			if c.key != nil && s.ready[c.user] < id && (s.leaf(c.user) >= 0 || s.version == 0) {
				return
			}
		}
		s.transitions = s.transitions[1:]
		for _, c := range s.clients {
			if c.key != nil {
				s.json(c, opExecuteTransition, map[string]any{"transition_id": id}, true)
			}
		}
	}
}

// change goes to another version of DAVE, like when somebody with an old client
// comes or goes.
func (s *server) change(version int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = version
	s.epoch, s.leaves, s.proposed = 0, nil, nil
	if version == 0 {
		s.transition++
		s.transitions = append(s.transitions, s.transition)
	}
	for _, c := range s.clients {
		if version == 0 {
			s.json(c, opPrepareTransition, map[string]any{"transition_id": s.transition, "protocol_version": 0}, true)
		} else {
			s.json(c, opPrepareEpoch, map[string]any{"epoch": 1, "protocol_version": version}, true)
		}
	}
}

func (s *server) leave(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.clients[user]
	if c == nil {
		return
	}
	delete(s.clients, user)
	for _, o := range s.clients {
		s.json(o, opClientDisconnect, map[string]any{"user_id": user}, true)
	}
	if i := s.leaf(user); i >= 0 {
		if len(s.clients) == 1 {
			// The last one starts a new group.
			s.epoch, s.leaves, s.proposed, s.reset = 0, nil, nil, true
			for _, o := range s.clients {
				s.json(o, opPrepareEpoch, map[string]any{"epoch": 1, "protocol_version": s.version}, true)
			}
			return
		}
		s.propose("-"+user, group.NewRemoveProposal(group.LeafNodeIndex(i)))
	}
}

// drop breaks a connection the way a bad network or a restarting server does.
func (s *server) drop(user string, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.clients[user]
	if code != 0 {
		_ = c.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(time.Second))
		return
	}
	_ = c.ws.NetConn().Close()
}

func (s *server) relay() {
	b := make([]byte, 2048)
	for {
		n, from, err := s.sock.ReadFromUDP(b)
		if err != nil {
			return
		}
		s.mu.Lock()
		if !s.noUDP {
			s.packet(b[:n], from)
		}
		s.mu.Unlock()
	}
}

func (s *server) packet(b []byte, from *net.UDPAddr) {
	switch {
	case len(b) == discoverySize && binary.BigEndian.Uint16(b) == 1:
		for _, c := range s.clients {
			if c.ssrc == binary.BigEndian.Uint32(b[4:]) {
				c.addr = from
			}
		}
		out := make([]byte, discoverySize)
		copy(out, b)
		out[1] = 2
		copy(out[8:], from.IP.String())
		binary.BigEndian.PutUint16(out[discoverySize-2:], uint16(from.Port))
		_, _ = s.sock.WriteToUDP(out, from)
		return
	case len(b) == pingSize && binary.BigEndian.Uint32(b) == pingAsk:
		out := binary.BigEndian.AppendUint32(nil, pingAnswer)
		_, _ = s.sock.WriteToUDP(append(out, b[4:]...), from)
		return
	case len(b) < headerSize:
		return
	}
	ssrc := binary.BigEndian.Uint32(b[8:])
	var by *client
	for _, c := range s.clients {
		if c.ssrc == ssrc {
			by = c
		}
	}
	if by == nil || by.aead == nil {
		return
	}
	var nonce [24]byte
	copy(nonce[:4], b[len(b)-4:])
	body, err := by.aead.Open(nil, nonce[:by.aead.NonceSize()], b[headerSize:len(b)-4], b[:headerSize])
	if err != nil {
		s.fail("packet that cannot be decrypted: %v", err)
		return
	}
	s.relayed = append(s.relayed, body)
	s.deliver(by, b[:headerSize], body)
}

// deliver sends a packet to everybody else. Like Discord's, it has an extension
// whose elements are encrypted too.
func (s *server) deliver(by *client, header, body []byte) {
	head := append(bytes.Clone(header), 0xbe, 0xde, 0, 1)
	head[0] |= 0x10
	for _, c := range s.clients {
		if c == by || c.aead == nil || c.addr == nil {
			continue
		}
		c.count++
		var nonce [24]byte
		binary.BigEndian.PutUint32(nonce[:], c.count)
		out := c.aead.Seal(bytes.Clone(head), nonce[:c.aead.NonceSize()], append([]byte{0x10, 0x85, 0, 0}, body...), head)
		_, _ = s.sock.WriteToUDP(append(out, nonce[:4]...), c.addr)
	}
}

// inject sends the others something in the name of a user.
func (s *server) inject(user string, flags byte, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	by := s.clients[user]
	s.deliver(by, binary.BigEndian.AppendUint32([]byte{0x80 | flags, opusType, 0, 1, 0, 0, 0, 0}, by.ssrc), body)
}

// ear remembers what a connection delivers.
type ear struct {
	mu      sync.Mutex
	frames  map[uint32][]string
	dropped map[uint32]int
}

func newEar() *ear { return &ear{frames: make(map[uint32][]string), dropped: make(map[uint32]int)} }

func (e *ear) Push(id uint32, _ uint16, b []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.frames[id] = append(e.frames[id], string(b))
}

func (e *ear) Drop(id uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dropped[id]++
}

func (e *ear) heard(id uint32, want string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, f := range e.frames[id] {
		if f == want {
			n++
		}
	}
	return n
}

func eventually(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}
