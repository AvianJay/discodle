package ui

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"discodle/internal/client"
)

// stuck answers nothing until the request is cancelled, like a connection
// that died while the device slept. While open it answers with reply.
type stuck struct {
	began chan string // method and path of each request
	open  bool
	reply string
}

func newStuck(a *App) *stuck {
	s := &stuck{began: make(chan string, 16)}
	a.newClient = func(session string) *client.Client { return client.NewWithTransport(session, s) }
	a.db.Session, a.db.HideIcons = "synthetic", true
	a.db.NoLive = true
	a.api = a.newClient(a.db.Session)
	return s
}

func (s *stuck) RoundTrip(r *http.Request) (*http.Response, error) {
	if s.open {
		s.began <- r.Method + " " + r.URL.Path
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(s.reply))}, nil
	}
	s.began <- r.Method + " " + r.URL.Path
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func (s *stuck) expect(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-s.began:
		if got != "" && got != want {
			t.Fatalf("requested %q, want %q", got, want)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no request: " + want)
	}
}

func (s *stuck) quiet(t *testing.T) {
	t.Helper()
	select {
	case got := <-s.began:
		t.Fatal("unexpected request " + got)
	default:
	}
}

// late lets a dropped job deliver its result, which must change nothing.
func late(t *testing.T, a *App) {
	t.Helper()
	select {
	case done := <-a.Ready:
		done()
	case <-time.After(20 * time.Second):
		t.Fatal("a dropped job never ended")
	}
}

func TestLeaveWhileLoading(t *testing.T) {
	a := sample(t)
	s := newStuck(a)
	a.move("guilds")

	// The server list hangs. Every control still works, at the first tap.
	a.servers()
	s.expect(t, "GET /api/v10/users/@me/guilds")
	a.Render()
	if a.busy != "Loading servers…" || !strings.HasSuffix(a.feedback(), tr("Cancel")) {
		t.Fatalf("status %q", a.feedback())
	}
	a.Tap(75, 238) // the first server on the rail
	if a.screen != "channels" || a.server.ID != "20" {
		t.Fatal("could not leave the loading page")
	}
	late(t, a)
	s.expect(t, "GET /api/v10/guilds/20/channels")
	if a.busy != "Loading channels…" || a.offline || a.notice != "" {
		t.Fatalf("the dropped job was applied: %q %q", a.busy, a.notice)
	}
	a.Render()
	a.Tap(71, 1243) // all servers
	if a.screen != "guilds" || a.busy != "" {
		t.Fatal("could not go back while channels were loading")
	}
	late(t, a)

	// So does the status line, and the power button.
	a.servers()
	s.expect(t, "GET /api/v10/users/@me/guilds")
	a.Render()
	a.Tap(606, 1390)
	if a.busy != "" || a.screen != "guilds" || a.notice == "" || !a.live.guilds {
		t.Fatal("the status line did not stop the wait")
	}
	late(t, a)
	a.servers()
	s.expect(t, "GET /api/v10/users/@me/guilds")
	a.Render()
	a.Tap(1006, 81)
	if !a.Done() {
		t.Fatal("the power button did not work while loading")
	}
}

func TestLeaveWhileSending(t *testing.T) {
	a := sample(t)
	s := newStuck(a)
	a.writeNew("")
	a.draft = "別弄丟這句話"
	a.post()
	s.expect(t, "POST /api/v10/channels/40/messages")
	a.Render()
	a.Tap(536, 1100) // a key
	a.Tap(991, 603)  // send again
	if a.draft != "別弄丟這句話" || a.busy != "Sending…" {
		t.Fatal("another action ran during a write")
	}
	a.Tap(62, 73)
	if a.busy != "" || a.screen != "compose" || a.draft != "別弄丟這句話" || a.notice != sendUncertain {
		t.Fatalf("stopped badly: %q %q %q", a.busy, a.screen, a.notice)
	}
	late(t, a)
	if a.offline || a.notice != sendUncertain {
		t.Fatal("the dropped answer was applied")
	}
	a.Render()
	a.Tap(62, 73)
	if a.screen != "messages" {
		t.Fatal("a second tap did not leave")
	}
	s.quiet(t) // Sent exactly once.
}

// Local work is not interrupted, but the program can always be closed.
func TestPowerDuringLocalWork(t *testing.T) {
	a := testApp(t)
	a.screen = "unlock"
	hold := make(chan struct{})
	a.local("Opening secure storage…", func() func() { <-hold; return func() {} })
	a.Render()
	a.Tap(536, 1290) // remove saved session
	if a.screen != "unlock" || a.busy == "" || a.cancellable() {
		t.Fatal("local work was interrupted")
	}
	a.Tap(989, 84)
	if !a.Done() {
		t.Fatal("the power button did not work")
	}
	close(hold)
	late(t, a)
}

func TestWaitForNetwork(t *testing.T) {
	a := sample(t)
	s := newStuck(a)
	up := false
	a.SetNetwork(func() bool { return up })
	a.move("channels")
	a.channels()
	s.quiet(t)
	if a.busy != "" || a.held == nil || a.liveStatus() != tr("No Wi-Fi") || !strings.HasPrefix(a.feedback(), tr("Waiting for Wi-Fi…")) {
		t.Fatalf("status %q", a.feedback())
	}
	if a.NetDue() == nil || a.NetCheck() || a.held == nil {
		t.Fatal("does not wait, or repainted for nothing")
	}
	a.Hide(true)
	if a.NetDue() != nil {
		t.Fatal("waiting continued while hidden")
	}
	a.Hide(false)
	s.open, s.reply = true, `[{"id":"41","type":0,"name":"later"}]`
	up = true
	if !a.NetCheck() || a.busy == "" {
		t.Fatal("did not continue with Wi-Fi back")
	}
	s.expect(t, "GET /api/v10/guilds/20/channels")
	late(t, a)
	if a.held != nil || a.NetDue() != nil || a.db.Rooms["20"][0].ID != "41" || a.offline {
		t.Fatal("the delayed list was not applied")
	}

	// Leaving forgets it, and a write is not queued: it says nothing was sent.
	up, s.open = false, false
	a.channels()
	a.move("messages")
	if a.held != nil {
		t.Fatal("left the page but kept waiting")
	}
	a.writeNew("")
	a.draft = "hello"
	a.post()
	late(t, a)
	if a.screen != "compose" || a.draft != "hello" || a.notice != client.ErrNoNetwork.Error() || a.held != nil {
		t.Fatalf("offline write: %q", a.notice)
	}
	s.quiet(t)
	up = true
	if a.NetCheck() {
		t.Fatal("a write was repeated by itself")
	}
	// An automatic refresh neither waits nor complains.
	up = false
	a.move("messages")
	a.load(false, true)
	if a.held != nil || a.busy != "" || a.feedback() != "" || !a.live.stale {
		t.Fatal("a quiet refresh made noise")
	}
}

func TestWakeDropsDeadConnections(t *testing.T) {
	a := sample(t)
	s := newStuck(a)
	a.db.NoLive = false
	first := localLive(t, a)
	a.OnLive(client.LiveEvent{Kind: "CONNECTED"}, true)
	if a.liveStatus() != tr("Live") {
		t.Fatal("not live")
	}
	a.load(false, false)
	s.expect(t, "GET /api/v10/channels/40/messages")
	if !a.Woke() || !first.closed || a.live.connected || a.busy != "" || a.held == nil {
		t.Fatal("old connections survived the nap")
	}
	late(t, a)
	second := localLive(t, a) // At once, not after the usual pause.
	if second == first || a.liveStatus() != tr("Reconnecting") {
		t.Fatal("did not reconnect: " + a.liveStatus())
	}
	if !a.NetCheck() {
		t.Fatal("the interrupted page load did not continue")
	}
	s.expect(t, "GET /api/v10/channels/40/messages")
	a.Hide(true) // Covered by the lock screen.
	if a.busy != "" || a.held == nil {
		t.Fatal("a request was left running behind the lock screen")
	}
	late(t, a)
	a.Hide(false)

	// A write cannot be taken back: its answer is lost, and it says so.
	a.writeNew("")
	a.draft = "晚安"
	a.post()
	s.expect(t, "POST /api/v10/channels/40/messages")
	a.Woke()
	late(t, a)
	if a.notice != sendUncertain || a.draft != "晚安" || a.busy != "" || a.held != nil {
		t.Fatalf("write across a nap: %q", a.notice)
	}
	s.quiet(t)
}

// Cancelling a sign-in must not touch the client its request still uses.
func TestCancelSignInMidway(t *testing.T) {
	a := testApp(t)
	s := newStuck(a)
	a.db.Session = ""
	a.api = a.newClient("")
	a.login, a.secret = "example@invalid.test", "fixture-password"
	a.signIn()
	s.expect(t, "GET /api/v10/experiments")
	a.Render()
	a.Tap(536, 220) // nothing there
	if a.busy == "" {
		t.Fatal("a stray tap stopped the sign-in")
	}
	before := a.api
	a.stopWaiting()
	a.restartLogin()
	if a.busy != "" || a.screen != "login" {
		t.Fatal("sign-in could not be cancelled")
	}
	if !a.settled() && a.api == before {
		t.Fatal("reused a client that is still working")
	}
	late(t, a)
	// Without Wi-Fi the password stays in the field.
	a.SetNetwork(func() bool { return false })
	a.login, a.secret = "example@invalid.test", "fixture-password"
	a.signIn()
	if a.secret == "" || a.busy != "" || a.notice == "" {
		t.Fatal("an offline sign-in lost what was typed")
	}
	s.quiet(t)
}
