package voice

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/thomas-vilte/dave-go/mediakeys"
)

// with changes the server between two of its messages.
func (s *server) with(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *server) is(what func() bool) func() bool {
	return func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return what()
	}
}

// fine checks that nobody had to be let in again.
func (s *server) fine(t *testing.T) {
	t.Helper()
	s.with(func() {
		if s.invalidated != 0 {
			t.Errorf("%d commits were refused", s.invalidated)
		}
	})
}

// When many come and go, the server puts several proposals into one message.
func TestSeveralAtOnce(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	s.gather = true
	a, b, c := s.enter(t, "1001"), s.enter(t, "1002"), s.enter(t, "1003")
	eventually(t, "three want in", s.is(func() bool { return len(s.proposed) == 3 }))
	s.with(s.spread)
	private(t, 1, a, b, c)
	a.say(t, s, "the first three", b, c)
	c.say(t, s, "of us", a, b)
	d, e := s.enter(t, "1004"), s.enter(t, "1005")
	eventually(t, "two more want in", s.is(func() bool { return len(s.proposed) == 2 }))
	b.Close()
	s.leave("1002")
	s.with(s.spread)
	private(t, 2, a, c, d, e)
	a.say(t, s, "two came, one went", c, d, e)
	d.say(t, s, "it is me", a, c, e)
	s.with(func() {
		if s.epoch != 2 {
			t.Errorf("%d changes of the group instead of 2", s.epoch)
		}
	})
	s.fine(t)
}

// The group can change once more before everybody was ready for the last time.
func TestChangesOverlap(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	s.with(func() { s.linger = true })
	c := s.enter(t, "1003")
	eventually(t, "the third is let in", s.is(func() bool { return s.epoch == 2 }))
	d := s.enter(t, "1004")
	eventually(t, "the fourth is let in", s.is(func() bool { return s.epoch == 3 && s.ready["1004"] == 3 && s.ready["1001"] == 3 }))
	a.say(t, s, "with the old keys", b)
	if a.epoch() != 1 || !c.Info().Locked || c.Info().Private {
		t.Errorf("speaks in epoch %d, the third: %+v", a.epoch(), c.Info())
	}
	s.with(func() { s.linger = false; s.execute() })
	private(t, 3, a, b, c, d)
	d.say(t, s, "with the new keys", a, b, c)
	s.fine(t)
}

func TestProposalTakenBack(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	s.with(func() { s.slow, s.commits = "all", make(map[string]int) })
	c := s.enter(t, "1003")
	eventually(t, "both have an answer", s.is(func() bool { return s.commits["1001"] > 0 && s.commits["1002"] > 0 }))
	c.Close()
	s.with(s.revoke)
	s.leave("1003")
	s.with(func() { s.slow = "" })
	d := s.join(t, "1004")
	private(t, 2, a, b, d)
	d.say(t, s, "instead of the third", a, b)
	s.fine(t)
}

// All members answer a proposal, but one is enough. A Kindle waits whether
// somebody faster does it.
func TestFasterOnesGoFirst(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	a.dave.do(func() { a.dave.yield = 300 * time.Millisecond })
	before := 0
	s.with(func() { before = s.commits["1001"] })
	c := s.join(t, "1003")
	private(t, 2, a, b, c)
	time.Sleep(400 * time.Millisecond)
	s.with(func() {
		if s.commits["1001"] != before {
			t.Error("answered although somebody else had")
		}
		s.slow = "1002" // The others have a bad connection now.
	})
	d := s.enter(t, "1004")
	c.dave.do(func() { c.dave.yield = time.Hour })
	private(t, 3, a, b, c, d)
	s.with(func() {
		if s.commits["1001"] != before+1 {
			t.Error("let the fourth wait")
		}
	})
	s.fine(t)
}

// Nobody is let into a call without the others being told.
func TestGhost(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	before := 0
	s.with(func() { s.ghost, before = "1003", s.commits["1001"]+s.commits["1002"] })
	s.enter(t, "1003")
	eventually(t, "a proposal", s.is(func() bool { return len(s.proposed) == 1 }))
	a.say(t, s, "is anybody here", b)
	time.Sleep(50 * time.Millisecond)
	s.with(func() {
		if n := s.commits["1001"] + s.commits["1002"]; n != before || s.epoch != 1 {
			t.Errorf("%d answers, epoch %d", n-before, s.epoch)
		}
	})
	s.fine(t)
}

// A change that does not fit puts a member out of the group for a moment.
func TestUnfitMessages(t *testing.T) {
	t.Parallel()
	for _, who := range []string{"1002", "1003"} { // a commit, a welcome
		s := newServer(t, 1)
		a, b := s.join(t, "1001"), s.join(t, "1002")
		private(t, 1, a, b)
		s.with(func() { s.spoil = who })
		c := s.enter(t, "1003")
		eventually(t, who+" complains", s.is(func() bool { return s.invalidated == 1 }))
		private(t, 3, a, b, c)
		a.say(t, s, "all here again", b, c)
		b.say(t, s, "yes", a, c)
		c.say(t, s, "me too", a, b)
		s.with(func() {
			if s.invalidated != 1 {
				t.Errorf("%s complained %d times", who, s.invalidated)
			}
		})
	}
}

// Somebody pretends to be the server, or the other way round. There is no call
// then, and no endless attempts at one.
func TestStrangeServer(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a := s.join(t, "1001")
	s.with(func() { s.forge, s.slow = "1002", "1002" })
	b := s.enter(t, "1002")
	select {
	case <-b.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("still trying")
	}
	if !errors.Is(b.Err(), ErrStale) || b.Info().Private {
		t.Errorf("%v", b.Err())
	}
	s.with(func() {
		if s.invalidated != mostRescues {
			t.Errorf("complained %d times", s.invalidated)
		}
	})
	if a.Info().State != Connected {
		t.Error("the other one is gone, too")
	}
}

// Somebody with an old client comes, and goes again.
func TestEncryptionGoesAndComes(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	// say waits for delivery, not for the relay to stop. By the time the
	// test runs again either sender may have added trailing silence. Check
	// both test phrases over this exchange, never just the last packet.
	exchange := func(first, second string, readable bool) {
		t.Helper()
		var start int
		s.with(func() { start = len(s.relayed) })
		a.say(t, s, first, b)
		b.say(t, s, second, a)
		s.with(func() {
			packets := s.relayed[start:]
			if len(packets) < 2 {
				t.Error("incomplete relay capture")
			}
			for _, text := range []string{first, second} {
				seen := slices.ContainsFunc(packets, func(body []byte) bool { return bytes.Contains(body, []byte(text)) })
				if seen != readable {
					t.Errorf("relay visibility for %q: got %t, want %t", text, seen, readable)
				}
			}
		})
	}
	private(t, 1, a, b)
	s.change(0)
	// The public indicator goes out at preparation time, before the mock
	// server has finished the transition. Wait for both senders as well.
	for _, m := range []*member{a, b} {
		eventually(t, "the transition finished", func() bool {
			k := &m.dave.keyring
			k.mu.Lock()
			defer k.mu.Unlock()
			return k.plain
		})
		if m.Info().Private {
			t.Error("still marked private")
		}
	}
	exchange("for everybody", "to read", true)
	if a.Info().State != Connected {
		t.Error("the call was interrupted")
	}
	s.change(1)
	for _, m := range []*member{a, b} {
		keys := &m.dave.keyring
		eventually(t, "new keys", func() bool { keys.mu.Lock(); defer keys.mu.Unlock(); return keys.mouth != nil })
		// Sound without them is still accepted for a moment, so nobody
		// should be told yet that the call is private.
		if m.Info().Private {
			t.Error("private too early")
		}
		keys.mu.Lock()
		keys.lax = time.Now()
		keys.mu.Unlock()
	}
	private(t, 1, a, b)
	exchange("among us", "again", false)
	s.fine(t)
}

// The server cannot put words into anybody's mouth, new or old ones.
func TestOnlyGenuineFrames(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	id := s.ssrcOf("1001")
	a.Send([]byte("\xf8only once"))
	eventually(t, "it is heard", func() bool { return b.heard(id, "\xf8only once") == 1 })
	var copied []byte
	s.with(func() { copied = bytes.Clone(s.relayed[0]) })
	s.inject("1001", 0, copied)
	copied[0] ^= 1
	s.inject("1001", 0, copied)
	s.inject("1001", 0, []byte("\xf8in the clear"))
	s.inject("1001", 0, silence)
	eventually(t, "silence, which the server may add", func() bool { return b.heard(id, string(silence)) > 0 })
	b.ear.mu.Lock()
	defer b.ear.mu.Unlock()
	for _, f := range b.frames[id] {
		if f != "\xf8only once" && f != string(silence) {
			t.Errorf("heard %q", f)
		}
	}
	if n := strings.Count(strings.Join(b.frames[id], ""), "only once"); n != 1 {
		t.Errorf("heard it %d times", n)
	}
}

// Computing keys takes a Kindle long, and nobody should have to wait for it.
func TestSoundDoesNotWaitForKeys(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	done := make(chan struct{})
	b.dave.do(func() { <-done })
	defer close(done)
	a.say(t, s, "while it computes", b)
	b.say(t, s, "I can hear you", a)
}

// mouthpiece is a circle without a connection. It notes what it wants to say.
type mouthpiece struct {
	*circle
	said   []int
	cut    bool
	failed error
	traces []string
}

func newMouthpiece(t testing.TB) *mouthpiece {
	m := &mouthpiece{}
	m.circle = newCircle("1001", "987654321", func(op int, _ any) error {
		if m.cut {
			return errLost
		}
		m.said = append(m.said, op)
		return nil
	}, func(err error) { m.failed = err }, func(text string) {
		if m.traces = append(m.traces, text); strings.Contains(text, "panic") {
			t.Error(text)
		}
	})
	return m
}

func (m *mouthpiece) count(op int) (n int) {
	for _, o := range m.said {
		if o == op {
			n++
		}
	}
	return n
}

// Whoever comes first has nobody to agree on keys with, and nothing is wrong
// with that.
func TestFirstInTheChannel(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a := s.join(t, "1001")
	eventually(t, "a key package", s.is(func() bool { return len(s.pending) == 1 }))
	a.Send([]byte("\xf8is anybody here"))
	time.Sleep(50 * time.Millisecond)
	waits := make(chan bool, 1)
	a.dave.do(func() { waits <- a.dave.waiting() })
	if i := a.Info(); i.Private || i.Locked || i.State != Connected || <-waits {
		t.Errorf("%+v", i)
	}
	s.with(func() {
		if len(s.relayed) > 0 {
			t.Error("spoke without a key")
		}
		s.instant = true
	})
	b := s.join(t, "1002")
	private(t, 1, a, b)
	a.say(t, s, "there you are", b)
	b.Close()
	s.leave("1002")
	eventually(t, "a new group", func() bool { return a.Info().Private && a.epoch() == 0 })
	s.fine(t)
}

func TestNobodyAnswers(t *testing.T) {
	m := newMouthpiece(t)
	m.choose(1)
	if m.waiting() {
		t.Error("waits for others who are not there")
	}
	m.take(opClientsConnect, notice{Users: []string{"1002"}}, nil)
	for i := range mostRescues {
		if m.failed != nil || m.count(opInvalidCommit) != i || m.count(opKeyPackage) != i+1 || !m.waiting() || m.rescueAt.IsZero() {
			t.Fatalf("%d: %v, %v", i, m.said, m.failed)
		}
		m.rescueAt = time.Now().Add(-time.Second)
		m.overdue()
	}
	m.rescueAt = time.Now().Add(-time.Second)
	m.overdue()
	if !errors.Is(m.failed, ErrStale) || m.count(opInvalidCommit) != mostRescues || m.waiting() {
		t.Errorf("%v, %v", m.said, m.failed)
	}
}

// What the connection swallowed is said by the next one.
func TestRepeatAfterABreak(t *testing.T) {
	s := newServer(t, 1)
	m := newMouthpiece(t)
	m.cut = true
	m.choose(1)
	m.cut = false
	m.repeat()
	m.repeat()
	if m.count(opKeyPackage) != 1 {
		t.Errorf("%v", m.said)
	}
	m.take(opExternalSender, notice{}, s.external)
	m.take(opPrepareTransition, notice{Transition: 0, Version: 1}, nil)
	m.cut = true
	m.take(opPrepareTransition, notice{Transition: 7, Version: 0}, nil)
	m.cut = false
	m.repeat()
	if m.count(opTransitionReady) != 1 {
		t.Errorf("%v", m.said)
	}
}

// Two frames encrypted alike would give both of them away.
func TestNeverTheSameNonce(t *testing.T) {
	s := newServer(t, 1)
	m := newMouthpiece(t)
	m.choose(1)
	m.take(opExternalSender, notice{}, s.external)
	// The first change of a group that this account is about to enter.
	m.take(opAnnounceCommit, notice{}, []byte{0, 5, 1, 2, 3})
	if m.count(opInvalidCommit) != 0 {
		t.Error("complained about a message for others")
	}
	seen := make(map[string]bool)
	b := make([]byte, 100)
	for i := range 6 {
		// The server says once more that nobody else is here.
		m.take(opPrepareTransition, notice{Transition: 0, Version: 1}, nil)
		for range 3 {
			n := m.seal(b, []byte("the same words"))
			if n == 0 || seen[string(b[:n])] {
				t.Fatalf("round %d: %d bytes, or the same ones as before", i, n)
			}
			seen[string(b[:n])] = true
		}
	}
	if m.epochs == nil || len(m.epochs) != 1 {
		t.Errorf("%d epochs", len(m.epochs))
	}
}

// A welcome is good for one time. If the server could use it again, this
// account would count its frames from the start with the same key.
func TestWelcomeTwice(t *testing.T) {
	t.Parallel()
	s := newServer(t, 1)
	a, b := s.join(t, "1001"), s.join(t, "1002")
	private(t, 1, a, b)
	a.say(t, s, "before", b)
	b.say(t, s, "before", a)
	var who *member
	var welcome []byte
	s.with(func() {
		for _, m := range []*member{a, b} {
			for _, l := range s.clients[m.user].log {
				if l.kind == websocket.BinaryMessage && l.data[2] == opWelcome {
					who, welcome = m, bytes.Clone(l.data[3:])
				}
			}
		}
	})
	if who == nil {
		t.Fatal("nobody was welcomed")
	}
	silent := make(chan bool, 1)
	who.dave.do(func() {
		who.dave.take(opWelcome, notice{}, welcome)
		who.dave.take(opExecuteTransition, notice{Transition: binary.BigEndian.Uint16(welcome)}, nil)
		silent <- who.dave.seal(make([]byte, 100), []byte("once more")) == 0
	})
	if !<-silent {
		t.Error("speaks with keys that were used before")
	}
	private(t, 2, a, b) // It is let in again, with new ones.
}

func TestJunkFromTheServer(t *testing.T) {
	s := newServer(t, 1)
	m := newMouthpiece(t)
	r := rand.New(rand.NewPCG(5, 6))
	m.choose(1)
	m.take(opExternalSender, notice{}, s.external)
	proposals := func(list ...[]byte) []byte { return append([]byte{0}, vector(bytes.Join(list, nil))...) }
	seed := [][]byte{{}, {0}, {1}, {0, 0x40}, {1, 3, 2, 1, 1}, {0, 0xc0, 0, 0, 0}, {0, 0x80, 0xff, 0xff, 0xff}, proposals([]byte{0, 1, 0, 1}, []byte{0, 1, 0, 1})}
	ops := []int{opPrepareTransition, opExecuteTransition, opPrepareEpoch, opProposals, opAnnounceCommit, opWelcome}
	for range 3000 {
		b := bytes.Clone(seed[r.IntN(len(seed))])
		for range r.IntN(4) {
			b = append(b, byte(r.Uint32()))
		}
		if len(b) > 0 && r.IntN(2) == 0 {
			b[r.IntN(len(b))] = byte(r.Uint32())
		}
		op := ops[r.IntN(len(ops))]
		m.guard(func() {
			m.take(op, notice{Transition: uint16(r.IntN(3)), Version: uint16(r.IntN(2)), Epoch: r.IntN(3)}, b)
		})
		m.open("1002", make([]byte, 100), b)
		m.rescues = 0
	}
	m.choose(1)
	m.take(opPrepareTransition, notice{Transition: 0, Version: 1}, nil)
	m.lax = time.Time{} // The junk had announced the end of the encryption.
	if private, _ := m.state(); !private {
		t.Error("it did not recover")
	}
}

// ages makes an epoch out of nothing but its number.
func ages(t testing.TB, number uint64, users ...string) *epoch {
	t.Helper()
	e := &epoch{number: number, voices: make(map[string]*secret)}
	for i, u := range users {
		base := bytes.Repeat([]byte{byte(number), byte(i)}, 8)
		ratchet, err := mediakeys.NewKeyRatchet(base)
		if err != nil {
			t.Fatal(err)
		}
		e.voices[u] = &secret{ratchet: ratchet, count: mediakeys.NewNonceExpander()}
	}
	return e
}

func TestKeysComeAndGo(t *testing.T) {
	speaks, hears := &keyring{}, &keyring{}
	b, plain := make([]byte, 200), make([]byte, 200)
	say := func(text string) []byte { return bytes.Clone(b[:speaks.seal(b, []byte(text))]) }
	hear := func(b []byte) string { return string(plain[:hears.open("1", plain, b)]) }
	if len(say("too early")) != 0 {
		t.Error("spoke without a key")
	}
	both := []string{"1", "2"}
	first := ages(t, 1, both...)
	hears.learn(first)
	hears.begin(first, "2")
	own := ages(t, 1, both...)
	speaks.learn(own)
	speaks.begin(own, "1")
	early, late, behind, lost := say("early"), say("late"), say("behind"), say("lost")
	if hear(late) != "late" || hear(early) != "early" || hear(early) != "" {
		t.Error("frames in the wrong order, or twice")
	}
	// The other one is already in the next epoch, this one not yet.
	next := ages(t, 2, both...)
	speaks.learn(next)
	speaks.begin(next, "1")
	ahead := say("ahead")
	if hear(ahead) != "" {
		t.Error("decrypted without a key")
	}
	second := ages(t, 2, both...)
	hears.learn(second)
	if hear(ahead) != "ahead" || hears.speaks != 1 {
		t.Error("the next keys do not work in advance")
	}
	hears.begin(second, "2")
	if hear(behind) != "behind" {
		t.Error("the last keys are gone at once")
	}
	first.until = time.Now().Add(-time.Second)
	if hear(lost) != "" || len(hears.epochs) != 1 {
		t.Error("the last keys work forever")
	}
	// Without encryption between the members, and with it again.
	clear := []byte("\xf8readable")
	if hear(clear) != "" {
		t.Error("a frame that anybody can make was heard")
	}
	hears.expose()
	if hear(clear) != string(clear) {
		t.Error("nothing is heard without encryption")
	}
	third := ages(t, 3, both...)
	hears.learn(third)
	hears.begin(third, "2")
	if private, locked := hears.state(); hear(clear) != string(clear) || private || locked {
		t.Error("what was on its way is lost, or passes for private")
	}
	hears.lax = time.Now().Add(-time.Second)
	if hear(clear) != "" || hear(silence) != string(silence) {
		t.Error("readable frames are heard forever, or silence never")
	}
	if private, _ := hears.state(); !private {
		t.Error("not private although nobody else can say anything")
	}
	hears.relax()
	if private, _ := hears.state(); hear(clear) != string(clear) || private {
		t.Error("private although the end of the encryption was announced")
	}
}

// The key changes after 2^24 frames, and the counter that is sent along starts
// over after 2^32.
func TestLongSpeech(t *testing.T) {
	for _, start := range []uint64{1<<24 - 5, 1<<32 - 5} {
		speaks, hears := &keyring{}, &keyring{}
		for _, k := range []*keyring{speaks, hears} {
			e := ages(t, 1, "1", "2")
			k.learn(e)
			k.begin(e, "1")
			// Nobody can listen for months in a test.
			s := e.voices["1"]
			for g := uint32(0); uint64(g) < start>>24; g += 100 {
				s.ratchet.Commit(min(g+100, uint32(start>>24)))
			}
			s.count.Commit(start)
		}
		speaks.mouth.count = start
		b, plain := make([]byte, 200), make([]byte, 200)
		for i := range 10 {
			n := speaks.seal(b, []byte{0xf8, byte(i), 1, 2})
			if n = hears.open("1", plain, b[:n]); n != 4 || plain[1] != byte(i) {
				t.Fatalf("frame %d after %d was not heard", i, start)
			}
		}
	}
}

func TestWindow(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	for range 50 {
		var w window
		seen, top := make(map[uint64]bool), uint64(0)
		at := uint64(r.IntN(3000))
		for range 5000 {
			switch r.IntN(40) {
			case 0:
				at += uint64(r.IntN(3000))
			case 1:
				at -= min(at, uint64(r.IntN(1500)))
			default:
				at += uint64(r.IntN(3))
			}
			n := at - min(at, uint64(r.IntN(20)))
			want := !seen[n] && (len(seen) == 0 || n+1024 > top)
			if got := w.add(n); got != want {
				t.Fatalf("%d of %d: %v", n, top, got)
			}
			if want {
				seen[n], top = true, max(top, n)
			}
		}
	}
}

func TestListsOfTheServer(t *testing.T) {
	for _, n := range []int{0, 1, 63, 64, 16383, 16384, 70000} {
		want := bytes.Repeat([]byte{7}, n)
		if got, rest, ok := cut(append(vector(want), 1, 2)); !ok || !bytes.Equal(got, want) || len(rest) != 2 {
			t.Errorf("%d bytes: %d, %d, %v", n, len(got), len(rest), ok)
		}
		if _, _, ok := cut(vector(want)[:max(n, 0)]); ok {
			t.Errorf("%d bytes cut off were accepted", n)
		}
	}
	if _, _, ok := cut([]byte{0xc0, 0, 0, 0, 0, 0, 0, 0}); ok {
		t.Error("accepted a length of 8 bytes")
	}
}
