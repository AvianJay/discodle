package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"discodle/internal/audio"
	"discodle/internal/call"
	"discodle/internal/client"
)

// crowd stands in for the people in voice channels.
type crowd struct {
	call.Gateway
	list    []client.VoiceState
	changed chan struct{}
	names   []string
}

func (c *crowd) In(guild string) []client.VoiceState {
	return slices.DeleteFunc(slices.Clone(c.list), func(s client.VoiceState) bool { return s.Guild != guild })
}
func (c *crowd) Changed() <-chan struct{} { return c.changed }
func (c *crowd) Name(guild string, users []string) {
	c.names = append(c.names, guild+":"+strings.Join(users, ","))
}

// phone plays the call package.
type phone struct {
	log     []string
	status  call.Status
	options call.Options
	changed chan struct{}
	done    chan struct{}
	gate    call.Gateway
}

func (l *phone) note(s string, args ...any) { l.log = append(l.log, fmt.Sprintf(s, args...)) }
func (l *phone) Attach(g call.Gateway)      { l.gate = g; l.note("attach %v", g != nil) }
func (l *phone) Changed() <-chan struct{}   { return l.changed }
func (l *phone) Done() <-chan struct{}      { return l.done }
func (l *phone) Status() call.Status        { return l.status }
func (l *phone) Leave()                     { l.note("leave"); close(l.done) }
func (l *phone) Move(g, c string) {
	l.note("move %s/%s", g, c)
	l.status.Guild, l.status.Channel = g, c
}
func (l *phone) Mute(on bool)        { l.note("mute %v", on); l.status.Muted = on }
func (l *phone) Deafen(on bool)      { l.note("deafen %v", on); l.status.Deaf = on }
func (l *phone) Microphone(on bool)  { l.note("microphone %v", on); l.status.Microphone = on }
func (l *phone) Hold(on bool)        { l.note("hold %v", on) }
func (l *phone) Set(s call.Settings) { l.note("set %d %d %d", s.Volume, s.Mode, s.Sensitivity) }
func (l *phone) Retry()              { l.note("retry") }
func (l *phone) Reopen()             { l.note("reopen") }

// last forgets the log and returns it.
func (l *phone) last() string { s := strings.Join(l.log, ", "); l.log = nil; return s }

type speakers struct {
	call.Outlet
	mic   bool
	pairs *pairs
}

// pairs are the headphones that the Kindle knows.
type pairs struct {
	list []audio.Headset
	log  []string
}

func (s speakers) Microphone() bool { return s.mic }
func (speakers) Awake(bool)         {}
func (s speakers) Headsets() []audio.Headset {
	if s.pairs == nil {
		return nil
	}
	return slices.Clone(s.pairs.list)
}
func (s speakers) Choose(id string, only bool) {
	if s.pairs != nil {
		s.pairs.log = append(s.pairs.log, fmt.Sprint(id, " ", only))
		for i := range s.pairs.list {
			s.pairs.list[i].Chosen = s.pairs.list[i].ID == id
		}
	}
}

const everything = "36703232" // join, speak and speak freely, see and write

type noNetwork struct{}

func (noNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no network in tests")
}

func parlor(t *testing.T) (*App, *localStream, *phone) {
	t.Helper()
	a := testApp(t)
	a.newClient = func(session string) *client.Client { return client.NewWithTransport(session, noNetwork{}) }
	a.api = a.newClient("")
	a.db.Session, a.db.AccountID = t.Name(), "1"
	a.Outlet = speakers{mic: true}
	a.server = client.Item{ID: "20", Name: "Sketch Club"}
	a.db.Servers = []client.Item{a.server, {ID: "21", Name: "Reading Room"}}
	a.db.Rooms["20"] = []client.Item{
		{ID: "40", Name: "general", Category: "Text", Permissions: everything},
		{ID: "50", Name: "Drawing table", Category: "Voice", Voice: true, Permissions: everything, Limit: 10},
		{ID: "51", Name: "Quiet corner", Category: "Voice", Voice: true, Permissions: everything},
		{ID: "52", Name: "Staff", Category: "Voice", Voice: true, Permissions: "1024"},
		{ID: "53", Name: "Open stage", Category: "Voice", Voice: true, Stage: true, Permissions: everything},
	}
	a.move("channels")
	s := localLive(t, a)
	s.crowd.changed = make(chan struct{}, 1)
	person := func(id, name, channel string, how ...bool) client.VoiceState {
		p := client.VoiceState{Guild: "20", Channel: channel, User: client.User{ID: id, Username: name}}
		if len(how) > 0 {
			p.SelfMute = true
		}
		if len(how) > 1 {
			p.SelfDeaf = true
		}
		return p
	}
	s.crowd.list = []client.VoiceState{person("2", "Aiko", "50"), person("3", "Robin", "50", true), person("4", "小林", "50", true, true),
		person("5", "", "50"), person("6", "Marguerite de la Fontaine-Saint-Exupéry", "53")}
	a.live.connected = true
	l := &phone{changed: make(chan struct{}, 1), done: make(chan struct{})}
	a.startCall = func(g call.Gateway, guild, channel string, o call.Options) talk {
		l.note("start %s/%s %v", guild, channel, g != nil)
		l.options, l.status = o, call.Status{Guild: guild, Channel: channel}
		return l
	}
	return a, s, l
}

// touch taps the control that has a point in common with this text.
func touch(t *testing.T, a *App, label string) {
	t.Helper()
	x, y := -1, -1
	a.watch = func(lx, base, size int, text string) {
		if strings.Contains(text, label) && x < 0 {
			x, y = lx+a.width(text, size)/2, base-10
		}
	}
	a.Render()
	a.watch = nil
	if x < 0 {
		t.Fatalf("%q is not on the page", label)
	}
	a.Tap(x, y)
}

func shows(a *App, label string) bool {
	return showsText(a, func(text string) bool { return strings.Contains(text, label) })
}

func showsText(a *App, match func(string) bool) bool {
	found := false
	a.watch = func(_, _, _ int, text string) { found = found || match(text) }
	a.Render()
	a.watch = nil
	return found
}

func TestVoiceSurfaces(t *testing.T) {
	a, s, l := parlor(t)
	if s.guild != "20" || s.room != "" {
		t.Errorf("watches %q %q", s.guild, s.room)
	}
	renderFixture(t, a, "voice-list")
	touch(t, a, "Drawing table")
	renderFixture(t, a, "voice-lobby")
	touch(t, a, tr("Join and listen"))
	l.status = call.Status{Guild: "20", Channel: "50", Phase: call.Connected, Sound: call.Playing, Private: true, Ping: 48 * time.Millisecond, Speaking: []string{"2", "4"}}
	s.crowd.list = append(s.crowd.list, client.VoiceState{Guild: "20", Channel: "50", User: client.User{ID: "1", Username: "You"}, SelfMute: true})
	a.OnCall()
	renderFixture(t, a, "voice-call")
	a.db.Voice.Hold = true
	l.status.Microphone, l.status.Sound, l.status.Talking = true, call.WithVoice, true
	a.OnCall()
	renderFixture(t, a, "voice-hold")
	for i := range 30 {
		s.crowd.list = append(s.crowd.list, client.VoiceState{Guild: "20", Channel: "50",
			User: client.User{ID: fmt.Sprint(100 + i), Username: fmt.Sprintf("Visitor number %d", i)}, SelfMute: i%2 == 0, SelfDeaf: i%4 == 0})
	}
	renderFixture(t, a, "voice-crowd")
	a.voice.page++
	renderFixture(t, a, "voice-crowd-2")
	for i, st := range []call.Status{
		{Phase: call.Joining}, {Phase: call.Connecting, Sound: call.Opening}, {Phase: call.Interrupted, Sound: call.Broken, Trouble: audio.ErrLost, Detail: "WS network"},
		{Phase: call.Connected, Sound: call.Broken, Trouble: audio.ErrNoDevice}, {Phase: call.Connected, Sound: call.Broken, Trouble: audio.ErrOff, Ping: time.Second},
		{Phase: call.Connected, Sound: call.Playing, Trouble: audio.ErrNoMicrophone}, {Phase: call.Connected, Sound: call.Opening, Microphone: true},
		{Phase: call.Connected, Sound: call.WithVoice, Microphone: true, Muted: true}, {Phase: call.Connected, Sound: call.WithVoice, Microphone: true, Deaf: true},
	} {
		st.Guild, st.Channel = "20", "50"
		l.status = st
		a.OnCall()
		renderFixture(t, a, fmt.Sprintf("voice-state-%d", i))
	}
	touch(t, a, "Drawing table") // Not a control.
	a.move("voiceSet")
	renderFixture(t, a, "voice-settings")
	a.move("channels")
	renderFixture(t, a, "voice-bar-list")
	a.db.touch("40")
	fixtureChat(a)
	renderFixture(t, a, "voice-bar-chat")
}

// fixtureChat opens a text channel with enough posts to fill the page.
func fixtureChat(a *App) {
	h := a.db.touch("40")
	for i := range 20 {
		h.Messages = append(h.Messages, client.Message{ID: fmt.Sprint(900 - i), ChannelID: "40", Content: fmt.Sprintf("Post number %d", 20-i),
			Author: client.User{ID: fmt.Sprint(2 + i%3), Username: "Robin"}, Timestamp: time.Date(2026, 6, 6, 14, 30-i, 0, 0, time.UTC)})
	}
	h.Updated = time.Date(2026, 6, 6, 14, 30, 0, 0, time.UTC)
	a.room = a.db.Rooms["20"][0]
	a.move("messages")
}

func TestVoiceCall(t *testing.T) {
	a, s, l := parlor(t)
	touch(t, a, "Drawing table")
	if a.screen != "call" || a.voice.call != nil {
		t.Fatal("looking at a channel joined it")
	}
	// In Chinese the lobby hint also starts with 離開 ("Leave").
	// Look for the button's whole caption, not a word in the hint.
	leave := func(text string) bool { return text == tr("Leave") }
	if !shows(a, tr("Your microphone stays off until you turn it on.")) || showsText(a, leave) {
		t.Error("lobby")
	}
	touch(t, a, tr("Join and listen"))
	if got := l.last(); got != "start 20/50 true" || l.options.Settings != (call.Settings{Volume: 100, Sensitivity: 1}) || l.options.Outlet == nil || l.options.Agent != client.Agent {
		t.Fatalf("%s %+v", got, l.options)
	}
	// A new phase is drawn at once, a new voice only when its time has come.
	l.status.Phase = call.Connected
	if !a.OnCall() || !shows(a, tr("Connected")) {
		t.Error("a new state was not drawn")
	}
	if shows(a, tr("Setting up encryption…")) || shows(a, tr("End-to-end encrypted")) {
		t.Error("says something about the encryption of a call with nobody to hear")
	}
	l.status.Locked = true
	a.OnCall()
	if !shows(a, tr("Setting up encryption…")) {
		t.Error("does not say why nobody can be heard")
	}
	l.status.Locked, l.status.Private = false, true
	a.OnCall()
	if shows(a, tr("Setting up encryption…")) || !shows(a, tr("End-to-end encrypted")) {
		t.Error("does not say that the call is encrypted")
	}
	l.status.Speaking = []string{"2"}
	if a.OnCall() {
		t.Error("a voice was drawn at once")
	}
	due := a.CallDue()
	if due == nil {
		t.Fatal("nothing planned for a voice")
	}
	begin := time.Now()
	<-due
	if !a.FlushCall() {
		t.Error("nothing new to draw")
	}
	if d := time.Since(begin); d < markPace/2 || d > 2*markPace {
		t.Errorf("marks were drawn after %v", d)
	}
	a.Render()
	if !a.speaks("2", time.Now()) || a.CallDue() != nil {
		t.Error("redraws although nothing changes")
	}
	// A short pause between two words changes nothing.
	l.status.Speaking = nil
	a.OnCall()
	if a.FlushCall() {
		t.Error("the mark went away at once")
	}
	<-a.CallDue()
	if !a.FlushCall() || a.speaks("2", time.Now()) {
		t.Error("the mark stayed")
	}

	if a.HeadsetButton() {
		t.Error("the button does something without a microphone")
	}
	touch(t, a, tr("Use microphone"))
	touch(t, a, tr("Mute"))
	if !shows(a, tr("Muted. The microphone is closed.")) {
		t.Error("does not say that it is muted")
	}
	if !a.HeadsetButton() || !shows(a, tr("Microphone on. Others hear you when you speak.")) {
		t.Error("the button does not open the microphone")
	}
	touch(t, a, tr("Deafen"))
	touch(t, a, tr("Undeafen"))
	touch(t, a, tr("Only listen"))
	if got := l.last(); got != "microphone true, mute true, mute false, deafen true, deafen false, microphone false" {
		t.Error(got)
	}
	l.status.Sound, l.status.Trouble = call.Broken, audio.ErrNoDevice
	a.OnCall()
	a.Render()
	a.Tap(1002, 245)
	if got := l.last(); got != "retry" {
		t.Error(got)
	}
	// Louder and softer, and no further than there are steps.
	a.Render()
	for range 7 {
		a.Tap(912, 1174)
		a.Render()
	}
	if got := l.last(); got != "set 120 0 1, set 140 0 1, set 160 0 1, set 180 0 1, set 200 0 1" || a.db.Voice.Volume != 200 {
		t.Error(got)
	}
	a.voice.back = "channels"
	a.Tap(62, 73)
	if a.screen != "channels" || !shows(a, "Drawing table  ·  "+tr("No headphones")) {
		t.Error("no controls while browsing")
	}
	// Somewhere else, with one tap.
	touch(t, a, "Quiet corner")
	touch(t, a, tr("Move the call here"))
	if got := l.last(); got != "set 200 0 1, move 20/51" || a.voice.room.ID != "51" {
		t.Error(got)
	}
	// Moved by somebody else.
	l.status.Channel = "50"
	if !a.OnCall() || a.voice.at.ID != "50" || a.voice.room.Name != "Drawing table" {
		t.Error("lost track of the call")
	}
	// Even to a channel that is left out of the list, like one for adults. Its
	// posts stay closed.
	l.status.Channel = "99"
	if !a.OnCall() || a.voice.at.ID != "99" || !showsText(a, leave) {
		t.Error("lost track of the call in a channel that is not listed")
	}
	a.Tap(895, 73)
	if a.screen != "call" {
		t.Error("opened the posts of a channel that is not listed")
	}
	l.status.Channel = "50"
	a.OnCall()
	a.Render()
	a.Tap(895, 73)
	if a.screen != "messages" || a.room.ID != "50" {
		t.Error("the posts of a listed channel stay closed")
	}
	a.move("call")
	l.last()
	touch(t, a, tr("Leave"))
	if got := l.last(); got != "leave" || a.voice.call != nil || !shows(a, tr("Join and listen")) {
		t.Error(got)
	}
	_ = s
}

func TestVoiceHold(t *testing.T) {
	a, _, l := parlor(t)
	// The channel does not allow speaking without the button.
	a.db.Rooms["20"][1].Permissions = "3146752"
	touch(t, a, "Drawing table")
	touch(t, a, tr("Join and listen"))
	if l.options.Mode != audio.Push {
		t.Error("the channel's rule was ignored")
	}
	l.status.Phase, l.status.Sound, l.status.Microphone = call.Connected, call.WithVoice, true
	a.OnCall()
	l.last()
	var at [2]int
	a.watch = func(x, base, size int, text string) {
		if text == tr("Hold to talk") {
			at = [2]int{x + 20, base}
		}
	}
	a.Render()
	a.watch = nil
	if a.Press(at[0], 80) || !a.Press(at[0], at[1]) || !shows(a, tr("Talking")) {
		t.Fatal("the button does not work")
	}
	if !a.Release() || a.Release() || shows(a, tr("Talking")) {
		t.Fatal("the button does not come up")
	}
	a.Press(at[0], at[1])
	a.Tap(at[0], at[1]) // The end of a touch that did not move.
	if got := l.last(); got != "hold true, hold false, hold true, hold false" {
		t.Error(got)
	}
}

func TestVoiceEnds(t *testing.T) {
	a, s, l := parlor(t)
	touch(t, a, "Drawing table")
	touch(t, a, tr("Join and listen"))
	l.last()
	// Covering the window closes the microphone before anything else.
	a.Hide(true)
	if got := l.last(); got != "leave" || a.voice.call != nil || !s.closed {
		t.Errorf("%s", got)
	}
	a.Hide(false)
	a.move("channels")
	if !shows(a, tr("The call ended when Discodle was covered.")) {
		t.Error("does not say why")
	}

	for problem := call.NoAnswer; problem <= call.Unreachable; problem++ {
		a, _, l := parlor(t)
		touch(t, a, "Drawing table")
		touch(t, a, tr("Join and listen"))
		l.status.Phase, l.status.Problem = call.Ended, problem
		if !a.OnCall() || a.voice.call != nil || !shows(a, tr(problemText(problem))) || !shows(a, tr("Join and listen")) {
			t.Errorf("problem %d", problem)
		}
		a.move("channels")
		if !shows(a, tr(problemText(problem))) {
			t.Errorf("problem %d is not in the bar", problem)
		}
		a.Tap(960, 1258)
		if shows(a, tr(problemText(problem))) {
			t.Error("the message cannot be put away")
		}
	}

	// Discord ends the connection for good.
	a, _, l = parlor(t)
	touch(t, a, "Drawing table")
	touch(t, a, tr("Join and listen"))
	l.last()
	// A page that may not be read does not matter to the call.
	a.liveReadFailed(client.ErrDenied)
	if got := l.last(); got != "" || !a.live.readPaused {
		t.Error(got)
	}
	a.OnLive(client.LiveEvent{Kind: "STOPPED", Reason: "WS 4004"}, true)
	if got := l.last(); got != "leave" || !shows(a, tr("Discord closed the connection. The call ended.")) {
		t.Error(got)
	}

	// A new connection takes the call over.
	a, s, l = parlor(t)
	touch(t, a, "Drawing table")
	touch(t, a, tr("Join and listen"))
	l.last()
	a.pauseLive()
	if got := l.last(); got != "attach false" {
		t.Error(got)
	}
	a.live.nextDial = time.Time{}
	a.move("detail")
	next := &localStream{events: make(chan client.LiveEvent)}
	a.startLive = func(*client.Client) liveStream { return next }
	a.offline = true // Even then, because the call needs it.
	if a.LiveEvents() == nil {
		t.Fatal("no new connection")
	}
	if got := l.last(); got != "attach true" || l.gate != call.Gateway(&next.crowd) {
		t.Error(got)
	}
	// Without live updates there is no call.
	a.setLiveEnabled(false)
	if got := l.last(); !strings.HasPrefix(got, "leave") {
		t.Error(got)
	}
	a.voice.atServer, a.voice.at = a.server, a.db.Rooms["20"][1]
	a.move("call")
	touch(t, a, tr("Turn on live updates"))
	if a.db.NoLive || !shows(a, tr("Join and listen")) {
		t.Error("cannot turn them on")
	}
}

func TestVoicePermissions(t *testing.T) {
	a, _, _ := parlor(t)
	touch(t, a, "Staff")
	if !shows(a, tr("You may not join this channel.")) || shows(a, tr("Join and listen")) {
		t.Error("offers a channel that is closed")
	}
	a.move("channels")
	a.Outlet = speakers{}
	touch(t, a, "Quiet corner")
	touch(t, a, tr("Join and listen"))
	if !shows(a, tr("Listening only. This Kindle cannot use a microphone.")) {
		t.Error("promises a microphone")
	}
	touch(t, a, tr("Use microphone"))
	if a.voice.status.Microphone {
		t.Error("turned a microphone on that does not exist")
	}
	a.hangUp()
	a.Outlet = nil
	if shows(a, tr("Join and listen")) || !shows(a, tr("This device cannot play the sound.")) {
		t.Error("offers a call without sound")
	}
}

// Where this account may not be heard, its microphone does not stay open.
func TestVoiceMicrophoneFollowsPermissions(t *testing.T) {
	a, _, l := parlor(t)
	mute := client.Item{ID: "54", Name: "Listening room", Category: "Voice", Voice: true, Permissions: "1049600"} // see and join
	button := client.Item{ID: "55", Name: "Order, please", Category: "Voice", Voice: true, Permissions: "3146752"}
	a.db.Rooms["20"] = append(a.db.Rooms["20"][:2:2], mute, button)
	talking := func() {
		t.Helper()
		l.status.Microphone = false
		a.OnCall()
		a.move("channels")
		touch(t, a, "Drawing table")
		touch(t, a, map[bool]string{true: tr("Join and listen"), false: tr("Move the call here")}[a.voice.call == nil])
		l.status.Phase, l.status.Sound = call.Connected, call.WithVoice
		a.OnCall()
		touch(t, a, tr("Use microphone"))
		l.last()
	}
	talking()
	a.move("channels")
	touch(t, a, "Listening room")
	touch(t, a, tr("Move the call here"))
	// It closes before the call is there.
	if got := l.last(); got != "set 100 1 1, microphone false, move 20/54" {
		t.Error(got)
	}
	if !shows(a, tr("Listening only. You may not speak in this channel.")) {
		t.Error("does not say why")
	}
	talking()
	a.move("channels")
	touch(t, a, "Order, please")
	touch(t, a, tr("Move the call here"))
	if got := l.last(); got != "set 100 1 1, move 20/55" {
		t.Errorf("the rule of the channel comes too late: %s", got)
	}
	// Moved there by somebody else.
	talking()
	l.status.Channel = "54"
	a.OnCall()
	if got := l.last(); got != "set 100 1 1, microphone false" {
		t.Error(got)
	}
	// Discord changes what this account may do.
	talking()
	rows := slices.Clone(a.db.Rooms["20"])
	rows[1].Permissions = "3146752"
	a.learnRooms("20", rows, nil)
	if got := l.last(); got != "set 100 1 1" {
		t.Errorf("may only speak with the button: %q", got)
	}
	rows = slices.Clone(rows)
	rows[1].Permissions = "1049600"
	a.learnRooms("20", rows, nil)
	if got := l.last(); got != "set 100 1 1, microphone false" {
		t.Errorf("may not speak at all: %q", got)
	}
}

// A request that hangs must not stand between a finger and the microphone.
func TestVoiceControlsWhileBusy(t *testing.T) {
	a, _, l := parlor(t)
	touch(t, a, "Drawing table")
	touch(t, a, tr("Join and listen"))
	l.status.Phase, l.status.Sound = call.Connected, call.WithVoice
	a.OnCall()
	touch(t, a, tr("Use microphone"))
	a.move("channels")
	l.last()
	hang := make(chan struct{})
	defer close(hang)
	a.write("Sending…", "", func(context.Context, *client.Client) func() { <-hang; return func() {} })
	a.Render()
	bar := 1258
	a.Tap(856, bar)
	if got := l.last(); got != "mute true" {
		t.Errorf("mute: %q", got)
	}
	a.Render()
	a.Tap(400, bar) // The rest of the bar leads away from this page.
	if a.screen != "channels" {
		t.Error("left the page in the middle of a request")
	}
	a.Tap(960, bar)
	if got := l.last(); got != "leave" || a.voice.call != nil {
		t.Errorf("leave: %q", got)
	}
}

func TestVoiceEndsBeforeSigningOut(t *testing.T) {
	a, s, l := parlor(t)
	touch(t, a, "Drawing table")
	touch(t, a, tr("Join and listen"))
	l.last()
	a.logout()
	if got := l.last(); got != "leave" || a.voice.call != nil || !s.closed {
		t.Errorf("%q", got)
	}
}

func TestVoiceRoster(t *testing.T) {
	a, s, _ := parlor(t)
	// One name is missing, and is asked for once.
	a.OnVoices()
	a.OnVoices()
	if !slices.Equal(s.crowd.names, []string{"20:5"}) {
		t.Errorf("%q", s.crowd.names)
	}
	// The answer can get lost, and a new session does not know the name.
	a.voice.asked["5"] = time.Now().Add(-2 * askAgain)
	a.OnVoices()
	a.OnLive(client.LiveEvent{Kind: "CONNECTED", Session: "next"}, true)
	a.OnVoices()
	if !slices.Equal(s.crowd.names, []string{"20:5", "20:5", "20:5"}) {
		t.Errorf("%q", s.crowd.names)
	}
	if !shows(a, "Aiko, Robin, 小林"+trf(" +%d", 1)) && !shows(a, "Aiko、Robin、小林") {
		t.Error("people are not listed")
	}
	if a.CallDue() != nil {
		t.Error("redraws although nobody moved")
	}
	s.crowd.list = s.crowd.list[1:]
	a.voice.painted = time.Now().Add(-time.Minute)
	select {
	case <-a.CallDue():
	case <-time.After(time.Second):
		t.Fatal("does not notice that somebody left")
	}
	if !a.FlushCall() || !shows(a, "Robin") || shows(a, "Aiko") {
		t.Error("shows somebody who left")
	}
	// The posts of a voice channel lead back to it, and from there out.
	touch(t, a, "Quiet corner")
	a.Render()
	a.Tap(895, 73)
	if a.screen != "messages" || a.room.ID != "51" {
		t.Fatalf("%s %s", a.screen, a.room.ID)
	}
	a.drop()
	for _, want := range []string{"call", "channels"} {
		a.Render()
		if a.Tap(62, 73); a.screen != want {
			t.Fatalf("Back leads to %q, not %q", a.screen, want)
		}
	}
	// Reading a channel is not disturbed by any of this.
	fixtureChat(a)
	a.Render()
	s.crowd.list = nil
	if a.CallDue() != nil {
		t.Error("redraws a page of text")
	}
}

// The headphones can be chosen before a call and in the middle of one.
func TestVoiceHeadsets(t *testing.T) {
	a, _, l := parlor(t)
	touch(t, a, "Drawing table")
	if !shows(a, tr("Bluetooth headphones")) {
		t.Error("no way to the list")
	}
	touch(t, a, tr("Bluetooth headphones"))
	if a.screen != "headsets" || !shows(a, strings.Fields(tr("Nothing is paired with this Kindle, or its Bluetooth is off."))[0]) {
		t.Fatal("an empty list says nothing")
	}
	renderFixture(t, a, "voice-headsets-none")
	p := &pairs{list: []audio.Headset{{ID: "a", Name: "Over-ear", Connected: true, Chosen: true}, {ID: "b", Name: "Clip"}}}
	a.Outlet = speakers{mic: true, pairs: p}
	a.Tap(1002, 75) // look again
	if !shows(a, "Over-ear") || !shows(a, tr("Tap to use")) {
		t.Error("does not look again")
	}
	renderFixture(t, a, "voice-headsets")
	touch(t, a, "Clip")
	if a.db.Voice.Headset != "b" || !slices.Equal(p.log, []string{"b true"}) {
		t.Errorf("%q %q", a.db.Voice.Headset, p.log)
	}
	p.list[0].Connected = false
	a.Tap(64, 75)
	a.openVoice(a.voice.atServer, a.voice.at)
	if a.screen != "call" || !shows(a, "Clip") {
		t.Error("does not say what will be used")
	}
	touch(t, a, "Clip")
	if !shows(a, tr("For the next call")) {
		t.Error("does not say when")
	}
	a.Tap(64, 75)
	touch(t, a, tr("Join and listen"))
	l.last()
	l.status.Phase = call.Connected
	l.status.Sound = call.Opening
	a.OnCall()
	if !shows(a, tr("Connecting the headphones. This takes some seconds…")) {
		t.Error("does not say why there is no sound")
	}
	touch(t, a, tr("Connecting the headphones. This takes some seconds…"))
	if !shows(a, tr("Looking for it…")) {
		t.Error("the list does not say what goes on")
	}
	// The page follows the call.
	p.list[1].Connected = true
	l.status.Sound = call.Playing
	if !a.OnCall() || !shows(a, tr("Connected")) {
		t.Error("the list does not follow the call")
	}
	touch(t, a, "Clip") // in use already
	if got := l.last(); got != "" {
		t.Errorf("interrupts the sound for nothing: %s", got)
	}
	touch(t, a, "Over-ear")
	if got := l.last(); got != "reopen" || a.db.Voice.Headset != "a" {
		t.Errorf("%q", got)
	}
	a.Tap(64, 75)
	l.status.Sound = call.Opening
	a.OnCall()
	if !shows(a, tr("Switching…")) {
		t.Error("does not say that it changes")
	}
	p.list[0].Connected, p.list[1].Connected = true, false
	l.status.Sound, l.status.Microphone = call.WithVoice, true
	a.OnCall()
	if !shows(a, "Over-ear  ·  "+tr("Telephone quality")) {
		t.Error("does not say what is connected")
	}
	renderFixture(t, a, "voice-named")
	p.list[0].Connected = false
	l.status.Sound, l.status.Trouble = call.Broken, audio.ErrNoDevice
	a.OnCall()
	touch(t, a, tr("No headphones found. Turn them on."))
	if a.screen != "headsets" || !shows(a, tr("No headphones found. Turn them on.")) {
		t.Error("no way to other headphones")
	}
	touch(t, a, "Over-ear") // once more
	if got := l.last(); got != "reopen" {
		t.Errorf("%q", got)
	}
	// Many of them, and one that did not tell its name.
	p.list = append(p.list, audio.Headset{ID: "c"})
	for i := range 9 {
		p.list = append(p.list, audio.Headset{ID: fmt.Sprint(i), Name: fmt.Sprintf("Headphones with a rather long name, and a number at the end: %d", i)})
	}
	a.Tap(1002, 75)
	if !shows(a, tr("Without a name")) || shows(a, ": 5") {
		t.Error("the first page")
	}
	renderFixture(t, a, "voice-headsets-many")
	touch(t, a, tr("Next"))
	if !shows(a, tr("Prev")) || !shows(a, "Headphones with") {
		t.Error("the second page")
	}
	a.move("voiceSet")
	renderFixture(t, a, "voice-settings-headsets")
	touch(t, a, tr("Bluetooth headphones"))
	if a.screen != "headsets" {
		t.Error("the settings do not lead to the list")
	}
	a.Render()
	a.Tap(64, 75)
	if a.screen != "voiceSet" {
		t.Errorf("leads back to %q", a.screen)
	}
	// Where the Kindle decides, there is no list.
	a.Outlet = speakers{pairs: p}
	a.move("call")
	if shows(a, "Over-ear") {
		t.Error("offers a choice that nobody can follow")
	}
	a.move("voiceSet")
	if shows(a, tr("Bluetooth headphones")) {
		t.Error("offers a choice that nobody can follow")
	}
}
