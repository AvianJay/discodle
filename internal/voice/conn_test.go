package voice

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

type member struct {
	*Conn
	*ear
	user string
}

// join waits until the server is there. The keys come later.
func (s *server) join(t testing.TB, user string) *member {
	t.Helper()
	m := s.enter(t, user)
	eventually(t, user+" connects", func() bool { return m.Info().State == Connected })
	return m
}

func (s *server) enter(t testing.TB, user string) *member {
	t.Helper()
	e := newEar()
	c := Dial(s.ticket(user), e, Options{Agent: "test", dial: s.dial, yield: 5 * time.Millisecond, Trace: func(l string) {
		if strings.HasPrefix(l, "DAVE") {
			t.Log(user, l)
		}
	}})
	m := &member{c, e, user}
	t.Cleanup(c.Close)
	return m
}

// epoch is the one that a member speaks in.
func (m *member) epoch() uint64 {
	m.dave.mu.Lock()
	defer m.dave.mu.Unlock()
	return m.dave.speaks
}

func (s *server) ssrcOf(user string) uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clients[user].ssrc
}

// private waits until all of them can encrypt for each other.
func private(t testing.TB, epoch uint64, who ...*member) {
	t.Helper()
	for _, m := range who {
		eventually(t, m.user+" is private", func() bool { return m.Info().Private && m.epoch() >= epoch })
	}
}

// say sends a frame until every listener got one that is byte for byte the same.
func (m *member) say(t testing.TB, s *server, text string, to ...*member) {
	t.Helper()
	frame := append([]byte{0xf8}, text...)
	id := s.ssrcOf(m.user)
	eventually(t, m.user+" is heard: "+text, func() bool {
		m.Send(frame)
		time.Sleep(10 * time.Millisecond)
		for _, l := range to {
			if l.heard(id, string(frame)) == 0 {
				return false
			}
		}
		return true
	})
}

func TestCallIsPrivate(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a := s.join(t, "1001")
	b := s.join(t, "1002")
	private(t, 1, a, b)
	a.say(t, s, "hello from the first", b)
	b.say(t, s, "hello from the second", a)

	// A third and a fourth change the group while the call goes on.
	c := s.join(t, "1003")
	private(t, 2, a, b, c)
	c.say(t, s, "hello from the third", a, b)
	a.say(t, s, "welcome", b, c)
	d := s.join(t, "1004")
	private(t, 3, a, b, c, d)
	d.say(t, s, "four of us", a, b, c)

	eventually(t, "only the last one speaks", func() bool {
		d.Send([]byte("\xf8still"))
		got := a.Speaking()
		return len(got) == 1 && got[0] == "1004"
	})

	// One leaves, and the rest go on with new keys.
	gone := s.ssrcOf("1002")
	b.Close()
	s.leave("1002")
	private(t, 4, a, c, d)
	c.say(t, s, "after somebody left", a, d)
	a.ear.mu.Lock()
	if a.dropped[gone] == 0 {
		t.Error("the one who left was not dropped")
	}
	a.ear.mu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.invalidated != 0 {
		t.Errorf("%d invalid commits", s.invalidated)
	}
	for _, body := range s.relayed {
		for _, text := range []string{"hello", "welcome", "four of us", "after"} {
			if bytes.Contains(body, []byte(text)) {
				t.Fatalf("the server can read %q", text)
			}
		}
	}
}

func TestLastOneStaysPrivate(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	a.say(t, s, "both here", b)
	b.Close()
	s.leave("1002")
	eventually(t, "a new group", func() bool { return a.Info().Private && a.epoch() == 0 })
	c := s.join(t, "1003")
	private(t, 1, a, c)
	a.say(t, s, "with somebody else", c)
	c.say(t, s, "and back", a)
}

// Stage channels have no end-to-end encryption.
func TestCallWithoutDAVE(t *testing.T) {
	t.Parallel()
	s := newServer(t, 0)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	a.say(t, s, "on a stage", b)
	if a.Info().Private || b.Info().Private {
		t.Error("claims to be private")
	}
}

func TestModes(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{modeAES, modeChaCha} {
		s := newServer(t, 0)
		s.modes = []string{"xsalsa20_poly1305_lite", mode}
		a, b := s.join(t, "1001"), s.join(t, "1002")
		a.say(t, s, "through "+mode, b)
		s.mu.Lock()
		if s.clients["1001"].mode != mode {
			t.Errorf("chose %s", s.clients["1001"].mode)
		}
		s.mu.Unlock()
	}
	s := newServer(t, 0)
	s.modes = []string{"xsalsa20_poly1305"}
	c := Dial(s.ticket("1001"), newEar(), Options{dial: s.dial})
	<-c.Done()
	if !errors.Is(c.Err(), ErrRefused) {
		t.Errorf("only an old mode: %v", c.Err())
	}
}

func TestSentenceEndsWithSilence(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	a.say(t, s, "one sentence", b)
	id := s.ssrcOf("1001")
	a.Pause()
	eventually(t, "silence", func() bool { return b.heard(id, string(silence)) >= 5 })
	eventually(t, "nobody speaks", func() bool { return len(b.Speaking()) == 0 })
	flags := func() []int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return append([]int(nil), s.clients["1001"].speaking...)
	}
	eventually(t, "the speaking flag goes", func() bool { f := flags(); return len(f) == 3 && f[0] == 0 && f[1] == 1 && f[2] == 0 })
	// Without a pause it ends by itself, and Hush drops what is queued.
	before := b.heard(id, string(silence))
	a.Send([]byte("\xf8again"))
	eventually(t, "silence without a pause", func() bool { return b.heard(id, string(silence)) >= before+5 })
	for range 10 {
		a.Send([]byte("\xf8never"))
	}
	a.Hush()
	time.Sleep(100 * time.Millisecond)
	if n := b.heard(id, "\xf8never"); n > 2 {
		t.Errorf("%d frames went out after Hush", n)
	}
}

// Some packets only fill the line, and some sentences end with a frame that is
// cut off. Neither is somebody speaking.
// Whoever mutes can rely on it at once, also while a frame waits for a gateway
// that does not take anything.
func TestHushCatchesTheLastFrame(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	id := s.ssrcOf("1001")
	for i, secret := range []string{"\xf8first secret", "\xf8second secret"} {
		a.wire.Lock()
		a.Send([]byte(secret))
		eventually(t, "the frame is on its way", func() bool { return len(a.out) == 0 })
		time.Sleep(5 * time.Millisecond)
		a.Hush()
		a.wire.Unlock()
		// The end of the sentence follows, and nothing of what was said.
		eventually(t, "silence", func() bool { return b.heard(id, string(silence)) == 5*(i+1) })
		if b.heard(id, secret) != 0 {
			t.Error("a frame went out after Hush")
		}
		time.Sleep(quietAfter)
	}
	a.say(t, s, "not muted any more", b)
}

func TestPacketsWithoutSound(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	id := s.ssrcOf("1001")
	speaks := func() bool {
		b.Conn.mu.Lock()
		defer b.Conn.mu.Unlock()
		return !b.speakers[id].last.IsZero()
	}
	a.say(t, s, "one sentence", b)
	if !speaks() {
		t.Error("not marked as speaking")
	}
	a.Send([]byte{0xf8})
	eventually(t, "the last frame", func() bool { return b.heard(id, "\xf8") > 0 })
	if speaks() {
		t.Error("still marked after the last frame")
	}
	// Clients do this to find out how much gets through.
	padding := make([]byte, 200)
	padding[len(padding)-1] = byte(len(padding))
	s.inject("1001", 0x20, padding)
	eventually(t, "a packet of padding", func() bool { return b.heard(id, "") > 0 })
	if speaks() {
		t.Error("padding counts as speech")
	}
}

func TestResume(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	a.say(t, s, "before", b)
	for i, code := range []int{0, 4015, 1001} {
		s.drop("1002", code)
		eventually(t, "it notices", func() bool { return b.Info().State == Interrupted })
		// Somebody joins while the gateway of this one is away.
		var c *member
		if i == 0 {
			c = s.join(t, "1003")
		}
		eventually(t, "it is back", func() bool { return b.Info().State == Connected })
		if c != nil {
			private(t, 2, a, b, c)
			c.say(t, s, "joined in between", a, b)
		}
		a.say(t, s, "after "+string(rune('a'+i)), b)
		b.say(t, s, "answer "+string(rune('a'+i)), a)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.clients["1002"]; c.resumes != 3 || c.greetings != 1 {
		t.Errorf("%d resumes, %d greetings", c.resumes, c.greetings)
	}
}

func TestHowItEnds(t *testing.T) {
	t.Parallel()
	for code, want := range map[int]error{4014: ErrRemoved, 4022: ErrRemoved, 4006: ErrStale, 4009: ErrStale, 4016: ErrRefused} {
		s := newServer(t, 0)
		a := s.join(t, "1001")
		s.drop("1001", code)
		select {
		case <-a.Done():
		case <-time.After(5 * time.Second):
			t.Fatalf("%d: still running", code)
		}
		if !errors.Is(a.Err(), want) || a.Info().State != Ended {
			t.Errorf("%d: %v in state %v", code, a.Err(), a.Info().State)
		}
	}
	// A token that is not good any more.
	s := newServer(t, 0)
	bad := s.ticket("1001")
	bad.Token = "old"
	c := Dial(bad, newEar(), Options{dial: s.dial})
	<-c.Done()
	if !errors.Is(c.Err(), ErrStale) {
		t.Errorf("old token: %v", c.Err())
	}
	// A host that is not Discord's never gets the token.
	bad.Endpoint = "discord.media.example.com:443"
	c = Dial(bad, newEar(), Options{})
	<-c.Done()
	if !errors.Is(c.Err(), ErrRefused) {
		t.Errorf("strange host: %v", c.Err())
	}
	c.Close()
}

func TestTrusted(t *testing.T) {
	for host, want := range map[string]bool{
		"c-tyo05-1b2c.discord.media:8443": true, "rotterdam1234.discord.media": true, "smart.loyal.discord.gg:443": true,
		"discord.media:443": false, ".discord.media:443": false, "evil.com:443": false, "x.discord.media.evil.com": false,
		"evil.com/x.discord.media": false, "user@x.discord.media": false, "x.discord.media:0": false,
		"x.discord.media:443/path": false, "": false,
	} {
		if trusted(host) != want {
			t.Errorf("trusted(%q) = %v", host, !want)
		}
	}
}

func TestCloseLeavesNothingBehind(t *testing.T) {
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	a.say(t, s, "hi", b)
	before := runtime.NumGoroutine()
	began := time.Now()
	a.Close()
	b.Close()
	if d := time.Since(began); d > time.Second {
		t.Errorf("closing took %v", d)
	}
	if a.Err() != nil {
		t.Errorf("closed with %v", a.Err())
	}
	a.Send([]byte("late"))
	a.Hush()
	a.Close()
	eventually(t, "the goroutines end", func() bool { return runtime.NumGoroutine() <= before-6 })
	// Also in the middle of the greeting.
	c := Dial(s.ticket("1009"), newEar(), Options{dial: s.dial})
	c.Close()
}

func TestNoWayForPackets(t *testing.T) {
	t.Parallel()
	s := newServer(t, 0)
	s.noUDP = true
	c := Dial(s.ticket("1001"), newEar(), Options{dial: s.dial})
	defer c.Close()
	select {
	case <-c.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("still waiting")
	}
	if !errors.Is(c.Err(), ErrStale) || c.Info().Detail != "UDP blocked" {
		t.Errorf("%v, %q", c.Err(), c.Info().Detail)
	}
}

// The gateway is lost while the way for packets is still being looked for.
// What is left of that attempt must not end the next one.
func TestGreetingStartsOver(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	s.noUDP = true
	c := Dial(s.ticket("1001"), newEar(), Options{dial: s.dial})
	defer c.Close()
	greeted := func(n int) func() bool {
		return func() bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.clients["1001"] != nil && s.clients["1001"].greetings == n
		}
	}
	eventually(t, "a greeting", greeted(1))
	s.drop("1001", 0)
	eventually(t, "another greeting", greeted(2))
	s.mu.Lock()
	s.noUDP = false
	s.mu.Unlock()
	eventually(t, "it connects", func() bool { return c.Info().State == Connected })
}

func TestPacketsAreChecked(t *testing.T) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	for _, mode := range []string{modeAES, modeChaCha} {
		aead, err := newCipher(mode, key)
		if err != nil {
			t.Fatal(err)
		}
		out := outgoing{aead: aead, ssrc: 77, seq: 65535, stamp: 1 << 31}
		good := out.packet(nil, []byte("frame"))
		in := incoming{aead: aead}
		if s, ok := in.open(bytes.Clone(good)); !ok || s.ssrc != 77 || s.seq != 65535 || string(s.frame) != "frame" {
			t.Fatalf("%s: %+v %v", mode, s, ok)
		}
		for i := range good {
			bad := bytes.Clone(good)
			bad[i] ^= 4
			if s, ok := in.open(bad); ok {
				t.Errorf("%s: changed byte %d was accepted: %+v", mode, i, s)
			}
			if _, ok := in.open(bytes.Clone(good[:i])); ok {
				t.Errorf("%s: %d bytes were accepted", mode, i)
			}
		}
		if n := out.count; n != 1 {
			t.Errorf("counter %d", n)
		}
		second := out.packet(nil, []byte("frame"))
		if bytes.Equal(second[len(second)-4:], good[len(good)-4:]) {
			t.Error("the same nonce twice")
		}
		// Padding, contributing sources and an extension, all legal.
		head := []byte{0x80 | 0x20 | 0x10 | 1, opusType, 0, 1, 0, 0, 0, 2, 0, 0, 0, 3, 9, 9, 9, 9, 0xbe, 0xde, 0, 1}
		nonce := make([]byte, aead.NonceSize())
		body := aead.Seal(bytes.Clone(head), nonce, []byte("\x10\x7f\x00\x00sound\x00\x00\x03"), head)
		if s, ok := in.open(append(body, 0, 0, 0, 0)); !ok || string(s.frame) != "sound" || s.ssrc != 3 {
			t.Errorf("%s: %+v %v", mode, s, ok)
		}
		// Nothing but padding, and more of that than there is.
		for text, fine := range map[string]bool{"\x10\x7f\x00\x00\x00\x00\x03": true, "\x10\x7f\x00\x00\x00\x00\x04": false} {
			body = aead.Seal(bytes.Clone(head), nonce, []byte(text), head)
			if s, ok := in.open(append(body, 0, 0, 0, 0)); ok != fine || len(s.frame) != 0 {
				t.Errorf("%s: padding of %d: %+v %v", mode, text[len(text)-1], s, ok)
			}
		}
		// An extension longer than the packet.
		head[len(head)-1] = 200
		body = aead.Seal(bytes.Clone(head), nonce, []byte("\x10\x7f\x00\x00sound"), head)
		if _, ok := in.open(append(body, 0, 0, 0, 0)); ok {
			t.Errorf("%s: an endless extension", mode)
		}
	}
}

func TestDiscovery(t *testing.T) {
	ask := discovery(0x01020304)
	if len(ask) != 74 || binary.BigEndian.Uint32(ask) != 1<<16|70 || binary.BigEndian.Uint32(ask[4:]) != 0x01020304 {
		t.Fatalf("% x", ask[:8])
	}
	answer := bytes.Clone(ask)
	answer[1] = 2
	copy(answer[8:], "203.0.113.7")
	binary.BigEndian.PutUint16(answer[72:], 50123)
	if p, ok := discovered(answer); !ok || p != (place{"203.0.113.7", 50123}) {
		t.Errorf("%+v %v", p, ok)
	}
	if _, ok := discovered(ask); ok {
		t.Error("took its own question for an answer")
	}
	copy(answer[8:], "\"injected\"")
	if _, ok := discovered(answer); ok {
		t.Error("accepted text that is not an address")
	}
}
