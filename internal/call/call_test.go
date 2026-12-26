package call

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"

	"discodle/internal/audio"
	"discodle/internal/client"
	"discodle/internal/voice"
)

// lobby plays the main gateway. Unless told otherwise it lets everyone in.
type lobby struct {
	mu      sync.Mutex
	follow  func(client.VoiceSignal)
	log     []string
	inside  string // where the account is now
	session string
	tickets int
	closed  bool // never answers
}

func (l *lobby) Follow(fn func(client.VoiceSignal)) {
	l.mu.Lock()
	l.follow = fn
	session := l.session
	l.mu.Unlock()
	if fn != nil && session != "" {
		fn(client.VoiceSignal{Online: session})
	}
}

func (l *lobby) tell(s client.VoiceSignal) {
	l.mu.Lock()
	fn := l.follow
	l.mu.Unlock()
	if fn != nil {
		fn(s)
	}
}

func (l *lobby) Join(guild, channel string, mute, deaf bool) {
	l.mu.Lock()
	entry := guild + "/" + channel
	if mute {
		entry += " mute"
	}
	if deaf {
		entry += " deaf"
	}
	l.log = append(l.log, entry)
	if l.closed || l.session == "" {
		l.mu.Unlock()
		return
	}
	session, before, place := l.session, l.inside, l.session+"/"+guild+"/"+channel
	l.inside = place
	l.tickets++
	n := l.tickets
	l.mu.Unlock()
	l.tell(client.VoiceSignal{State: &client.VoiceState{Guild: guild, Channel: channel, User: client.User{ID: "9"}, Session: session, SelfMute: mute}})
	if channel != "" && before != place {
		l.tell(client.VoiceSignal{Server: &client.VoiceServer{Guild: guild, Token: fmt.Sprint("t", n), Endpoint: "x.discord.media:443"}})
	}
}

func (l *lobby) calls() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.log...)
}

// wireLink plays the voice server.
type wireLink struct {
	ticket voice.Ticket
	sink   voice.Sink
	opt    voice.Options
	done   chan struct{}
	once   sync.Once

	busy     sync.Mutex    // held while its keys are being computed
	hold     chan struct{} // keeps Close from returning
	mu       sync.Mutex
	info     voice.Info
	err      error
	sent     int
	hushed   int
	speaking []string
}

func (w *wireLink) Send([]byte) { w.mu.Lock(); w.sent++; w.mu.Unlock() }
func (w *wireLink) Pause()      {}
func (w *wireLink) Hush()       { w.mu.Lock(); w.hushed++; w.mu.Unlock() }
func (w *wireLink) Close() {
	w.once.Do(func() { close(w.done) })
	w.mu.Lock()
	hold := w.hold
	w.mu.Unlock()
	if hold != nil {
		<-hold
	}
}
func (w *wireLink) Done() <-chan struct{} { return w.done }
func (w *wireLink) Err() error            { w.mu.Lock(); defer w.mu.Unlock(); return w.err }
func (w *wireLink) Info() voice.Info {
	w.busy.Lock()
	defer w.busy.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.info
}
func (w *wireLink) Speaking() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.speaking...)
}
func (w *wireLink) set(change func()) {
	w.mu.Lock()
	change()
	w.mu.Unlock()
	w.opt.Changed()
}
func (w *wireLink) fail(err error) {
	w.mu.Lock()
	w.err, w.info.Detail = err, "WS test"
	w.mu.Unlock()
	w.Close()
}
func (w *wireLink) count() int { w.mu.Lock(); defer w.mu.Unlock(); return w.sent }

// room makes devices whose microphone hears a loud tone all the time.
type room struct {
	mu        sync.Mutex
	opened    []bool // with a microphone?
	searched  []bool // or only looked whether something is connected
	open      int
	err       error
	noMic     bool
	last      *headset
	breakNext bool
	slow      chan struct{} // giving a device back waits for this
	patient   bool          // waits for headphones until it is told to stop
	released  int
}

func (r *room) Release() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.open != 0 {
		panic("released with an open device")
	}
	r.released++
}

func (r *room) Open(ctx context.Context, microphone, search bool) (audio.Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opened, r.searched = append(r.opened, microphone), append(r.searched, search)
	if r.patient {
		r.mu.Unlock()
		<-ctx.Done()
		r.mu.Lock()
		return nil, ctx.Err()
	}
	if r.err != nil {
		return nil, r.err
	}
	if microphone && r.noMic {
		return nil, fmt.Errorf("%w: test", audio.ErrNoMicrophone)
	}
	r.open++
	r.last = &headset{room: r, microphone: microphone, lost: make(chan struct{})}
	return r.last, nil
}

type headset struct {
	room       *room
	microphone bool
	lost       chan struct{}

	mu       sync.Mutex
	listen   bool
	recorded int // chunks passed on
	played   int
}

func (h *headset) Format() audio.Format {
	if h.microphone {
		return audio.Format{Rate: 16000, Channels: 1}
	}
	return audio.Format{Rate: 48000, Channels: 2}
}
func (h *headset) Microphone() int {
	if h.microphone {
		return 16000
	}
	return 0
}
func (h *headset) Listen(on bool) { h.mu.Lock(); h.listen = on && h.microphone; h.mu.Unlock() }
func (h *headset) Close() error {
	if h.room.slow != nil {
		<-h.room.slow
	}
	h.room.mu.Lock()
	h.room.open--
	h.room.mu.Unlock()
	return nil
}
func (h *headset) Run(ctx context.Context, fill, heard func([]int16)) error {
	tick := time.NewTicker(time.Millisecond) // twenty times as fast as real sound
	defer tick.Stop()
	pcm := make([]int16, 320)
	for i := range pcm {
		pcm[i] = int16(9000 * math.Sin(float64(i)/4))
	}
	out := make([]int16, 320)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.lost:
			return audio.ErrLost
		case <-tick.C:
		}
		fill(out)
		h.mu.Lock()
		h.played++
		if h.listen {
			h.recorded++
			heard(pcm)
		}
		h.mu.Unlock()
	}
}

type scene struct {
	*Call
	t     *testing.T
	lobby *lobby
	room  *room
	mu    sync.Mutex
	links []*wireLink
	awake []bool
}

func newScene(t *testing.T, prepare func(*scene)) *scene {
	t.Helper()
	s := &scene{t: t, lobby: &lobby{session: "main"}, room: &room{}}
	if prepare != nil {
		prepare(s)
	}
	s.Call = Start(s.lobby, "14", "33", Options{Agent: "test", Outlet: s.room, Settings: Settings{Volume: 100, Sensitivity: 1},
		Awake: func(on bool) { s.mu.Lock(); s.awake = append(s.awake, on); s.mu.Unlock() },
		Dial: func(ticket voice.Ticket, sink voice.Sink, opt voice.Options) Link {
			l := &wireLink{ticket: ticket, sink: sink, opt: opt, done: make(chan struct{})}
			l.info.State = voice.Connected
			s.mu.Lock()
			s.links = append(s.links, l)
			s.mu.Unlock()
			return l
		}})
	t.Cleanup(func() { s.Leave(); s.over() })
	return s
}

func (s *scene) until(what string, ok func(Status) bool) Status {
	s.t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if st := s.Status(); ok(st) {
			return st
		}
	}
	s.t.Fatalf("%s: %+v, asked %v", what, s.Status(), s.lobby.calls())
	return Status{}
}

func (s *scene) connected() *wireLink {
	s.t.Helper()
	s.until("connected", func(st Status) bool { return st.Phase == Connected })
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.links[len(s.links)-1]
}

func (s *scene) over() Status {
	s.t.Helper()
	select {
	case <-s.Done():
	case <-time.After(8 * time.Second):
		s.t.Fatal("the call does not end")
	}
	return s.Status()
}

func TestCallListens(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	l := s.connected()
	if l.ticket != (voice.Ticket{Endpoint: "x.discord.media:443", Token: "t1", Session: "main", User: "9", Channel: "33", Server: "14"}) {
		t.Errorf("%+v", l.ticket)
	}
	st := s.until("sound", func(st Status) bool { return st.Sound == Playing })
	if st.Microphone || st.Since.IsZero() || st.Problem != NoProblem {
		t.Errorf("%+v", st)
	}
	l.set(func() { l.speaking, l.info.Private, l.info.Ping = []string{"5", "3"}, true, 40*time.Millisecond })
	st = s.until("speakers", func(st Status) bool { return len(st.Speaking) == 2 })
	if !st.Private || st.Ping != 40*time.Millisecond || !reflect.DeepEqual(st.Speaking, []string{"3", "5"}) {
		t.Errorf("%+v", st)
	}
	// Nothing changes, so nothing is reported.
	select {
	case <-s.Changed():
	default:
	}
	time.Sleep(3 * beat)
	select {
	case <-s.Changed():
		t.Error("reported a change without one")
	default:
	}
	if l.count() != 0 {
		t.Error("something was sent without a microphone")
	}
	s.Leave()
	st = s.over()
	if st.Phase != Ended || st.Problem != NoProblem || st.Sound != NoSound {
		t.Errorf("%+v", st)
	}
	if got := s.lobby.calls(); !reflect.DeepEqual(got, []string{"14/33 mute", "14/"}) {
		t.Errorf("asked for %v", got)
	}
	if s.room.open != 0 || s.room.released != 1 || !reflect.DeepEqual(s.awake, []bool{true, false}) {
		t.Errorf("%d devices left open, released %d times, awake %v", s.room.open, s.room.released, s.awake)
	}
}

// What the machine keeps ready between two devices stays until the call ends,
// also if that is in the middle of looking for headphones.
func TestCallReleases(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	s.connected()
	released := func() int {
		s.room.mu.Lock()
		defer s.room.mu.Unlock()
		return s.room.released
	}
	opened := func(n int) func() bool {
		return func() bool {
			s.room.mu.Lock()
			defer s.room.mu.Unlock()
			return len(s.room.opened) >= n
		}
	}
	s.until("sound", func(st Status) bool { return st.Sound == Playing })
	s.Microphone(true)
	s.until("microphone", func(st Status) bool { return st.Sound == WithVoice })
	s.Microphone(false)
	s.until("sound again", func(st Status) bool { return st.Sound == Playing })
	s.Reopen() // with other headphones
	eventually(t, "opened anew", opened(4))
	s.until("sound from the others", func(st Status) bool { return st.Sound == Playing })
	if n := released(); n != 0 {
		t.Fatalf("released %d times in the middle of the call", n)
	}
	s.room.mu.Lock()
	s.room.patient = true
	s.room.mu.Unlock()
	s.Reopen()
	eventually(t, "waits for headphones", opened(5))
	s.Leave()
	s.over()
	if n := released(); n != 1 {
		t.Errorf("released %d times", n)
	}
}

func TestCallMicrophone(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	l := s.connected()
	s.Microphone(true)
	s.until("microphone", func(st Status) bool { return st.Sound == WithVoice && st.Talking })
	eventually(t, "voice goes out", func() bool { return l.count() > 5 })
	eventually(t, "shown as open", func() bool { c := s.lobby.calls(); return c[len(c)-1] == "14/33" })

	quiet := func(what string, act func()) {
		t.Helper()
		h := s.room.last
		act()
		// From the moment the call returns, not a moment later.
		sent := l.count()
		h.mu.Lock()
		recorded := h.recorded
		h.mu.Unlock()
		time.Sleep(60 * time.Millisecond)
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.recorded != recorded || l.count() != sent {
			t.Errorf("%s: %d more chunks recorded, %d more packets sent", what, h.recorded-recorded, l.count()-sent)
		}
	}
	quiet("mute", func() { s.Mute(true) })
	eventually(t, "shown as muted", func() bool { c := s.lobby.calls(); return c[len(c)-1] == "14/33 mute" })
	s.Mute(false)
	eventually(t, "voice again", func() bool { n := l.count(); time.Sleep(10 * time.Millisecond); return l.count() > n })
	quiet("deafen", func() { s.Deafen(true) })
	eventually(t, "shown as deaf", func() bool { c := s.lobby.calls(); return c[len(c)-1] == "14/33 mute deaf" })
	s.Mute(true)
	quiet("hearing again while muted", func() { s.Deafen(false) })
	s.Mute(false)
	eventually(t, "voice once more", func() bool { n := l.count(); time.Sleep(10 * time.Millisecond); return l.count() > n })
	quiet("without a microphone", func() { s.Microphone(false) })
	s.until("only listening", func(st Status) bool { return st.Sound == Playing })
	s.Microphone(true)
	s.until("microphone", func(st Status) bool { return st.Sound == WithVoice && st.Talking })
	quiet("leaving", s.Leave)
	s.over()
}

// Muting at the moment the device is being opened must not lose the race.
func TestCallMuteRaces(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	s.connected()
	for i := range 40 {
		s.Microphone(true)
		if i%2 == 0 {
			time.Sleep(time.Duration(i%7) * 300 * time.Microsecond)
		}
		s.Mute(true)
		s.until("open", func(st Status) bool { return st.Sound == WithVoice })
		h := s.room.last
		h.mu.Lock()
		recorded := h.recorded
		h.mu.Unlock()
		time.Sleep(3 * time.Millisecond)
		h.mu.Lock()
		if h.listen || h.recorded != recorded {
			t.Errorf("round %d: open although muted", i)
		}
		h.mu.Unlock()
		s.Microphone(false)
		s.until("closed", func(st Status) bool { return st.Sound == Playing })
	}
}

// Something recorded can still be on its way through a link that is being
// closed, so a mute has to reach that one, too.
func TestCallMutesWhileReconnecting(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	l := s.connected()
	hold := make(chan struct{})
	l.set(func() { l.hold = hold })
	s.lobby.tell(client.VoiceSignal{Server: &client.VoiceServer{Guild: "14"}}) // which went away
	select {
	case <-l.Done():
	case <-time.After(8 * time.Second):
		t.Fatal("the link stays open")
	}
	hushed := func() int { l.mu.Lock(); defer l.mu.Unlock(); return l.hushed }
	before := hushed()
	s.Mute(true)
	if hushed() == before {
		t.Error("the old link did not hear of it")
	}
	close(hold)
}

func TestCallPushToTalk(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	l := s.connected()
	s.Set(Settings{Volume: 80, Mode: audio.Push})
	s.Microphone(true)
	s.until("microphone", func(st Status) bool { return st.Sound == WithVoice })
	time.Sleep(50 * time.Millisecond)
	if l.count() != 0 {
		t.Fatal("sent without the button")
	}
	s.Hold(true)
	s.until("talking", func(st Status) bool { return st.Talking })
	s.Hold(false)
	s.until("not talking", func(st Status) bool { return !st.Talking })
}

func TestCallWithoutMicrophone(t *testing.T) {
	t.Parallel()
	s := newScene(t, func(s *scene) { s.room.noMic = true })
	s.connected()
	s.Microphone(true)
	st := s.until("falls back to listening", func(st Status) bool { return st.Sound == Playing && !st.Microphone })
	if !errors.Is(st.Trouble, audio.ErrNoMicrophone) {
		t.Errorf("%v", st.Trouble)
	}
}

func TestCallHeadphones(t *testing.T) {
	t.Parallel()
	s := newScene(t, func(s *scene) { s.room.err = audio.ErrNoDevice })
	s.connected() // The call goes on without them.
	s.until("no headphones", func(st Status) bool { return st.Sound == Broken && errors.Is(st.Trouble, audio.ErrNoDevice) })
	s.room.mu.Lock()
	s.room.err = nil
	s.room.mu.Unlock()
	s.Retry()
	st := s.until("found", func(st Status) bool { return st.Sound == Playing })
	if st.Trouble != nil {
		t.Errorf("%v", st.Trouble)
	}
	close(s.room.last.lost)
	s.until("lost", func(st Status) bool { return st.Sound == Broken && errors.Is(st.Trouble, audio.ErrLost) })
	s.until("found again", func(st Status) bool { return st.Sound == Playing })
	if st := s.Status(); st.Phase != Connected {
		t.Errorf("the call suffered: %+v", st)
	}
}

// Headphones that stay away are called a few times, and then only waited for.
func TestCallStopsSearching(t *testing.T) {
	t.Parallel()
	s := newScene(t, func(s *scene) { s.room.err = audio.ErrNoDevice })
	searched := func() []bool {
		s.room.mu.Lock()
		defer s.room.mu.Unlock()
		return append([]bool(nil), s.room.searched...)
	}
	for end := time.Now().Add(20 * time.Second); len(searched()) <= mostCalls; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("looked %v", searched())
		}
	}
	if got := searched(); !reflect.DeepEqual(got, []bool{true, true, true, false}) {
		t.Errorf("searched %v", got)
	}
	// Unless the listener asks for it.
	s.Retry()
	eventually(t, "another search", func() bool { got := searched(); return len(got) > 4 && got[4] })
}

func TestPause(t *testing.T) {
	for _, tc := range []struct {
		failures int
		err      error
		want     time.Duration
	}{
		{0, audio.ErrLost, time.Second}, {2, audio.ErrNoDevice, 4 * time.Second}, {3, audio.ErrNoDevice, 5 * time.Second},
		{1000, audio.ErrOff, 5 * time.Second}, {4, audio.ErrLost, 16 * time.Second}, {1000, audio.ErrUnsupported, 30 * time.Second},
	} {
		if got := pause(tc.failures, tc.err); got != tc.want {
			t.Errorf("%d failures with %v: %v", tc.failures, tc.err, got)
		}
	}
}

func TestCallNoAnswer(t *testing.T) {
	t.Parallel()
	s := newScene(t, func(s *scene) { s.lobby.closed = true })
	eventually(t, "asked", func() bool { return len(s.lobby.calls()) == 1 })
	// Do not sit through the whole patience of a real call.
	s.signals <- client.VoiceSignal{Offline: true}
	time.Sleep(2 * beat)
	if st := s.Status(); st.Phase != Joining {
		t.Errorf("%+v", st)
	}
	s.lobby.mu.Lock()
	s.lobby.closed = false
	s.lobby.session = "second"
	s.lobby.mu.Unlock()
	s.lobby.tell(client.VoiceSignal{Online: "second"})
	if l := s.connected(); l.ticket.Session != "second" {
		t.Errorf("%+v", l.ticket)
	}
}

func TestCallEndsForAReason(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		act  func(*scene, *wireLink)
		want Problem
		last string
	}{
		"kicked": {func(s *scene, _ *wireLink) {
			s.lobby.tell(client.VoiceSignal{State: &client.VoiceState{Guild: "14", Session: "main"}})
		}, Removed, "14/"},
		"elsewhere": {func(s *scene, _ *wireLink) {
			s.lobby.tell(client.VoiceSignal{State: &client.VoiceState{Guild: "14", Channel: "33", Session: "phone"}})
		}, Elsewhere, "14/33 mute"},
		"refused": {func(_ *scene, l *wireLink) { l.fail(voice.ErrRefused) }, Refused, "14/"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newScene(t, nil)
			tc.act(s, s.connected())
			st := s.over()
			if st.Problem != tc.want || st.Phase != Ended {
				t.Errorf("%+v", st)
			}
			if c := s.lobby.calls(); c[len(c)-1] != tc.last {
				t.Errorf("last asked for %q", c[len(c)-1])
			}
		})
	}
}

// The account can still be in a call on another device when this one joins.
func TestCallTakesOver(t *testing.T) {
	c := &Call{mixer: audio.NewMixer(), changed: make(chan struct{}, 1), gateway: &lobby{}}
	w := &worker{Call: c, guild: "14", channel: "33", session: "main", online: true, asked: true}
	from := func(session string) {
		w.signal(client.VoiceSignal{State: &client.VoiceState{Guild: "14", Channel: "33", Session: session}})
	}
	if from("phone"); w.over {
		t.Error("gave up before it began")
	}
	if from("main"); w.over || !w.entered {
		t.Error("does not notice that it is in")
	}
	if from("phone"); !w.over || c.Status().Problem != Elsewhere {
		t.Errorf("does not notice that it is out: %+v", c.Status())
	}
}

func TestCallComesBack(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	l := s.connected()
	// The voice server forgot the session: leave, come back, new ticket.
	l.fail(voice.ErrStale)
	s.until("interrupted", func(st Status) bool { return st.Phase == Interrupted })
	next := s.connected()
	if next == l || next.ticket.Token == l.ticket.Token {
		t.Errorf("came back with the old ticket %+v", next.ticket)
	}
	if got := s.lobby.calls(); !reflect.DeepEqual(got, []string{"14/33 mute", "14/ mute", "14/33 mute"}) {
		t.Errorf("asked for %v", got)
	}
	// The main gateway starts a new session.
	s.lobby.tell(client.VoiceSignal{Offline: true})
	time.Sleep(2 * beat)
	if st := s.Status(); st.Phase != Connected {
		t.Errorf("gave up without the main gateway: %+v", st)
	}
	s.lobby.mu.Lock()
	s.lobby.session = "other"
	s.lobby.log = nil
	s.lobby.mu.Unlock()
	s.lobby.tell(client.VoiceSignal{Online: "other"})
	eventually(t, "a link of the new session", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.links[len(s.links)-1].ticket.Session == "other"
	})
	s.connected()
	// Resuming the same one changes nothing.
	n := len(s.links)
	s.lobby.tell(client.VoiceSignal{Offline: true})
	s.lobby.tell(client.VoiceSignal{Online: "other"})
	time.Sleep(2 * beat)
	if len(s.links) != n {
		t.Error("connected again without need")
	}
}

// A connection counts as repaired once it has worked for a while, which it
// does not as long as the others cannot be heard.
func TestCallCountsWhatWorks(t *testing.T) {
	link := &wireLink{info: voice.Info{State: voice.Connected, Locked: true}}
	w := &worker{Call: &Call{changed: make(chan struct{}, 1)}, tries: 3}
	w.link.Store(&linkBox{Link: link})
	w.tick()
	if st := w.Status(); !w.up.IsZero() || !st.Locked || st.Phase != Connected {
		t.Errorf("without keys: up since %v, %+v", w.up, st)
	}
	link.info.Locked, link.info.Private = false, true
	w.tick()
	if st := w.Status(); w.up.IsZero() || w.tries != 3 || st.Locked || !st.Private {
		t.Errorf("with keys: up since %v, %d tries, %+v", w.up, w.tries, st)
	}
	w.up = w.up.Add(-2 * steady)
	link.info.Locked = true
	w.tick()
	if w.tries != 3 {
		t.Error("forgets the failures of a call that does not work")
	}
	link.info.Locked = false
	w.tick()
	if w.tries != 0 {
		t.Error("remembers the failures of a call that works")
	}
}

// Without a network a call waits, but not until the battery is empty.
func TestCallGivesUpWithoutNetwork(t *testing.T) {
	link := &wireLink{info: voice.Info{State: voice.Connected}}
	w := &worker{Call: &Call{changed: make(chan struct{}, 1)}}
	w.link.Store(&linkBox{Link: link})
	w.tick()
	if !w.away.IsZero() {
		t.Error("counts a call that works")
	}
	link.info.State = voice.Interrupted
	w.tick()
	if w.away.IsZero() || w.over {
		t.Fatalf("away since %v, over %v", w.away, w.over)
	}
	w.away = w.away.Add(-mostAway + time.Second)
	if w.tick(); w.over {
		t.Error("gives up too early")
	}
	link.info.State = voice.Connected
	if w.tick(); !w.away.IsZero() {
		t.Error("counts all breaks together")
	}
	// Waiting for the main gateway is no different.
	w.link.Store(nil)
	w.tick()
	w.away = w.away.Add(-mostAway - time.Second)
	if w.tick(); !w.over || w.Status().Problem != Unreachable {
		t.Errorf("still waits: %+v", w.Status())
	}
}

func TestCallFollowsTheServer(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	first := s.connected()
	s.lobby.tell(client.VoiceSignal{Server: &client.VoiceServer{Guild: "14", Token: "x"}})
	s.until("waits for another server", func(st Status) bool { return st.Phase == Interrupted })
	select {
	case <-first.Done():
	default:
		t.Error("kept the link to a server that is gone")
	}
	s.lobby.tell(client.VoiceSignal{Server: &client.VoiceServer{Guild: "77", Token: "other guild", Endpoint: "y.discord.media"}})
	s.lobby.tell(client.VoiceSignal{Server: &client.VoiceServer{Guild: "14", Token: "new", Endpoint: "z.discord.media"}})
	if l := s.connected(); l.ticket.Token != "new" || l.ticket.Endpoint != "z.discord.media" {
		t.Errorf("%+v", l.ticket)
	}
	// A moderator moves this account to another channel.
	s.lobby.tell(client.VoiceSignal{State: &client.VoiceState{Guild: "14", Channel: "34", User: client.User{ID: "9"}, Session: "main", Suppressed: true}})
	s.lobby.tell(client.VoiceSignal{Server: &client.VoiceServer{Guild: "14", Token: "there", Endpoint: "z.discord.media"}})
	st := s.until("moved", func(st Status) bool { return st.Channel == "34" && st.Phase == Connected })
	if l := s.connected(); l.ticket.Token != "there" || l.ticket.Channel != "34" || !st.Silenced {
		t.Errorf("%+v %+v", l.ticket, st)
	}
	// The ticket for the next channel can come before the news of the move.
	asked := len(s.lobby.calls())
	s.lobby.tell(client.VoiceSignal{Server: &client.VoiceServer{Guild: "14", Token: "early", Endpoint: "z.discord.media"}})
	s.lobby.tell(client.VoiceSignal{State: &client.VoiceState{Guild: "14", Channel: "35", User: client.User{ID: "9"}, Session: "main"}})
	s.until("moved again", func(st Status) bool { return st.Channel == "35" && st.Phase == Connected })
	if l := s.connected(); l.ticket.Token != "early" || l.ticket.Channel != "35" || len(s.lobby.calls()) != asked {
		t.Errorf("%+v, asked for %v", l.ticket, s.lobby.calls())
	}
	// The listener goes somewhere else, without closing the headphones.
	opened := len(s.room.opened)
	s.Move("15", "44")
	st = s.until("there", func(st Status) bool { return st.Channel == "44" && st.Phase == Connected })
	if l := s.connected(); l.ticket.Server != "15" || l.ticket.Channel != "44" || st.Silenced || st.Guild != "15" {
		t.Errorf("%+v %+v", l.ticket, st)
	}
	if len(s.room.opened) != opened {
		t.Error("the sound device was opened again")
	}
	// What Discord says about the old server does not matter any more.
	s.lobby.tell(client.VoiceSignal{State: &client.VoiceState{Guild: "14", Session: "main"}})
	time.Sleep(2 * beat)
	if st := s.Status(); st.Phase != Connected {
		t.Errorf("%+v", st)
	}
}

// Discord can still tell something about the old channel when the listener has
// already asked for another one.
func TestCallMoveSurvivesOldNews(t *testing.T) {
	l := &lobby{session: "main"}
	c := &Call{mixer: audio.NewMixer(), changed: make(chan struct{}, 1), poke: make(chan struct{}, 1), gateway: l,
		status: Status{Guild: "14", Channel: "33", Phase: Connected}}
	news := client.VoiceSignal{State: &client.VoiceState{Guild: "14", Channel: "33", Session: "main", SelfMute: true}}
	w := &worker{Call: c, guild: "14", channel: "33", session: "main", online: true, asked: true, state: news.State}
	link := &wireLink{info: voice.Info{State: voice.Connected}, done: make(chan struct{})}
	w.link.Store(&linkBox{Link: link})
	c.Move("14", "34")
	w.signal(news)
	w.tick()
	if st := c.Status(); st.Channel != "34" || st.Phase != Joining {
		t.Errorf("shows %+v", st)
	}
	if !w.adopt() || w.adopt() {
		t.Error("goes there never, or twice")
	}
	w.signal(news)
	if got := l.calls(); len(got) == 0 || got[len(got)-1] != "14/34 mute" || c.Status().Channel != "34" {
		t.Errorf("asked for %v, shows %+v", got, c.Status())
	}
	// Nothing happens where the call is already.
	n := len(l.calls())
	c.Move("14", "34")
	if w.adopt() || len(l.calls()) != n {
		t.Error("asked for the place it has")
	}
}

func TestCallMovesBackAndForth(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	s.connected()
	for i := range 12 {
		from, to := []string{"33", "34"}[i%2], []string{"34", "33"}[i%2]
		s.lobby.tell(client.VoiceSignal{State: &client.VoiceState{Guild: "14", Channel: from, Session: "main"}})
		s.Move("14", to)
		s.until("moved to "+to, func(st Status) bool { return st.Phase == Connected && st.Channel == to })
		s.mu.Lock()
		if at := s.links[len(s.links)-1].ticket.Channel; at != to {
			t.Errorf("connected to %s instead of %s", at, to)
		}
		s.mu.Unlock()
	}
}

func TestCallNewGateway(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	s.connected()
	s.Attach(nil)
	other := &lobby{session: "again"}
	s.Attach(other)
	eventually(t, "a link through the new gateway", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.links[len(s.links)-1].ticket.Session == "again"
	})
	s.Leave()
	// At once, because the gateway may be closed right after this.
	if c := other.calls(); c[len(c)-1] != "14/" {
		t.Errorf("%v", c)
	}
	s.over()
	if c := other.calls(); c[len(c)-1] != "14/" || other.follow != nil || s.lobby.follow != nil {
		t.Errorf("%v", c)
	}
}

// Giving a headset back takes seconds, in which the end of a call is no secret
// and the next one can begin.
func TestCallEndsBeforeTheHeadset(t *testing.T) {
	t.Parallel()
	slow := make(chan struct{})
	s := newScene(t, func(s *scene) { s.room.slow = slow })
	s.connected()
	s.until("sound", func(st Status) bool { return st.Sound == Playing })
	s.lobby.tell(client.VoiceSignal{State: &client.VoiceState{Guild: "14", Session: "main"}})
	st := s.until("the end", func(st Status) bool { return st.Phase == Ended })
	if st.Problem != Removed {
		t.Errorf("%+v", st)
	}
	select {
	case <-s.Done():
		t.Error("done, although the headset is still in use")
	default:
	}
	close(slow)
	s.over()
}

// Discord sends a new server while the call is about to ask for one.
func TestCallFindsAnotherServerFirst(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	s.connected().fail(voice.ErrStale)
	s.until("interrupted", func(st Status) bool { return st.Phase == Interrupted })
	s.lobby.tell(client.VoiceSignal{Server: &client.VoiceServer{Guild: "14", Token: "new", Endpoint: "z.discord.media"}})
	if l := s.connected(); l.ticket.Token != "new" {
		t.Fatalf("%+v", l.ticket)
	}
	time.Sleep(1200 * time.Millisecond) // The first pause of a retry is 500 ms.
	if got := s.lobby.calls(); !reflect.DeepEqual(got, []string{"14/33 mute"}) {
		t.Errorf("left a call that was fine: %v", got)
	}
}

// Computing keys can take longer than anybody wants to wait. The account still
// leaves in time, and the old call does nothing to the next one.
func TestCallLeavesWhileBusy(t *testing.T) {
	t.Parallel()
	s := newScene(t, nil)
	l := s.connected()
	l.busy.Lock()
	time.Sleep(2 * beat) // The worker is stuck now.
	began := time.Now()
	s.Leave()
	if d := time.Since(began); d > leaveLimit+time.Second {
		t.Errorf("leaving took %v", d)
	}
	if got := s.lobby.calls(); !reflect.DeepEqual(got, []string{"14/33 mute", "14/"}) {
		t.Errorf("asked for %v", got)
	}
	next := func(client.VoiceSignal) {}
	s.lobby.Follow(next)
	s.lobby.Join("14", "34", true, false)
	l.busy.Unlock()
	s.over()
	if got := s.lobby.calls(); got[len(got)-1] != "14/34 mute" {
		t.Errorf("the old call ended the next one: %v", got)
	}
	s.lobby.mu.Lock()
	defer s.lobby.mu.Unlock()
	if s.lobby.follow == nil {
		t.Error("the old call took the signals away from the next one")
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out: " + what)
}
