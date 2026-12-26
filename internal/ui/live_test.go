package ui

import (
	"encoding/base64"
	"strconv"
	"testing"
	"time"

	"discodle/internal/client"
)

// Test the actual foreground-loop entry points, without a network connection.
type localStream struct {
	events      chan client.LiveEvent
	guild, room string
	closed      bool
	searches    []string // name and nonce, in turn
	crowd       crowd
}

func (l *localStream) Events() <-chan client.LiveEvent { return l.events }
func (l *localStream) Watch(guild, room string)        { l.guild, l.room = guild, room }
func (l *localStream) Close()                          { l.closed = true }
func (l *localStream) Voices() roster                  { return &l.crowd }
func (l *localStream) Search(_, name, nonce string)    { l.searches = append(l.searches, name, nonce) }

func localLive(t *testing.T, a *App) *localStream {
	t.Helper()
	stream := &localStream{events: make(chan client.LiveEvent)}
	a.startLive = func(*client.Client) liveStream { return stream }
	a.db.HideIcons = true
	if a.LiveEvents() != stream.events || stream.closed {
		t.Fatal("live stream was not opened")
	}
	return stream
}

func push(channel, id string) client.LiveEvent {
	m := &client.Message{ID: id, ChannelID: channel, Timestamp: time.Now(), Content: "local post"}
	return client.LiveEvent{Kind: "MESSAGE_CREATE", ChannelID: channel, MessageID: id, NewMessage: m}
}

func TestLiveOpenCoalesceAndSuspend(t *testing.T) {
	a := sample(t)
	a.db.Session = t.Name()
	a.db.Minutes = 1
	s := localLive(t, a)
	if s.guild != a.server.ID || s.room != a.room.ID {
		t.Fatal("active channel wasn't watched")
	}
	a.live.connected = true
	if a.Interval() != 0 || a.LiveWake() != nil {
		t.Fatal("idle live page should not poll or redraw")
	}
	old := a.book()
	initial := len(old.Messages)
	a.paginate(old)
	var timer <-chan time.Time
	for _, id := range []string{"104", "103", "104"} {
		e := push(a.room.ID, id)
		e.GuildID, e.NewMessage.GuildID = a.server.ID, a.server.ID
		if a.OnLive(e, true) {
			t.Fatal("a push caused an immediate paint")
		}
		due := a.LiveWake()
		if due == nil || timer != nil && timer != due {
			t.Fatal("coalescing timer restarted during burst")
		}
		timer = due
	}
	if len(old.Messages) != initial || !a.FlushLive() || a.busy != "" || old.pages != nil ||
		len(old.Messages) != initial+2 || old.Messages[0].ID != "104" || old.Messages[1].ID != "103" {
		t.Fatal("bad live merge, ordering, or layout invalidation")
	}
	if old.insert(client.Message{ID: "104"}) {
		t.Fatal("send acknowledgement duplicated a gateway echo")
	}
	a.OnLive(client.LiveEvent{Kind: "DISCONNECTED"}, true)
	if a.Interval() != time.Minute {
		t.Fatal("polling fallback not enabled during disconnect")
	}
	a.Hide(true)
	if !s.closed || a.LiveEvents() != nil || a.LiveWake() != nil || a.Interval() != 0 {
		t.Fatal("hidden reader kept updating")
	}
	a.Hide(false)
	if a.OnLive(push(a.room.ID, "106"), true) || len(a.live.incoming) != 0 {
		t.Fatal("stale event after close")
	}
	a.setLiveEnabled(false)
	if a.LiveEvents() != nil {
		t.Fatal("manual mode opened a socket")
	}
}

func TestLiveDMOrderingAndFavourites(t *testing.T) {
	a := testApp(t)
	a.db.Session = t.Name()
	a.server = dmHome
	a.move("channels")
	a.db.Rooms["dm"] = []client.Item{
		{ID: "6", Name: "Z", LastMessageID: "104"},
		{ID: "7", Name: "B", LastMessageID: "103"},
		{ID: "8", Name: "A", LastMessageID: "102"},
		{ID: "9", Name: "Request", MessageRequest: true},
	}
	localLive(t, a)
	a.OnLive(client.LiveEvent{Kind: "CONNECTED", FavoriteDMs: []string{"7", "9"}}, true)
	a.OnLive(push("8", "107"), true)
	a.OnLive(push("8", "105"), true)
	if !a.FlushLive() || a.busy != "" {
		t.Fatal("known DM caused a directory download or no refresh")
	}
	list := a.db.Rooms["dm"]
	if list[0].ID != "8" || list[0].LastMessageID != "107" {
		t.Fatal("activity bump ignored or reversed")
	}
	view := a.inboxOrder(list)
	if view[0].ID != "7" || view[1].ID != "8" || view[3].ID != "9" {
		t.Fatal("favorite, recent and request sections mixed")
	}
	a.OnLive(client.LiveEvent{Kind: "USER_GUILD_SETTINGS_UPDATE", FavoriteDMs: []string{}}, true)
	if a.inboxOrder(list)[0].ID != "8" {
		t.Fatal("stale favorite remained")
	}
	a.db.AlphaDMs = true
	if a.inboxOrder(list)[1].ID != "7" || list[1].ID != "6" {
		t.Fatal("local sorting mutated recent order")
	}
	a.OnLive(push("12", "200"), true)
	a.searching = true
	a.FlushLive()
	if a.busy != "" || !a.live.dms || a.LiveWake() != nil {
		t.Fatal("updating search results interrupted typing")
	}
}

func TestLiveDeferredHistory(t *testing.T) {
	a := sample(t)
	var rest authScript
	rest.attach(a)
	a.db.Session = t.Name()
	a.api = a.newClient(a.db.Session)
	localLive(t, a)
	a.live.connected = true
	a.page = 1
	old := a.book().Messages[0].ID
	ev := push(a.room.ID, "105")
	ev.GuildID = a.server.ID
	a.OnLive(ev, true)
	if a.LiveWake() != nil || !a.live.refresh || a.page != 1 || a.book().Messages[0].ID != old {
		t.Fatal("older page moved")
	}
	a.move("compose")
	a.draft = "保留這段文字"
	a.page = 0
	a.OnLive(client.LiveEvent{Kind: "MESSAGE_UPDATE", GuildID: a.server.ID, ChannelID: a.room.ID}, true)
	if a.LiveWake() != nil || a.FlushLive() || a.draft != "保留這段文字" {
		t.Fatal("update interrupted composition")
	}
	a.move("messages")
	rest.steps = []authExchange{{path: "/channels/40/messages", status: 200, reply: `[{"id":"105","channel_id":"40","content":"edited"}]`}}
	if a.LiveWake() == nil || !a.FlushLive() {
		t.Fatal("no reconciliation after returning")
	}
	rest.finish(t, a, "messages")
	if a.live.refresh || a.book().Messages[0].Content != "edited" {
		t.Fatal("partial update was not reconciled")
	}
	a.OnLive(client.LiveEvent{Kind: "RESYNC"}, true)
	if !a.live.refresh || a.FlushLive() || a.busy != "" {
		t.Fatal("burst ignored the REST cooldown")
	}
}

func TestLiveUnlockLayoutAndReopen(t *testing.T) {
	a := sample(t)
	a.db.Session = t.Name()
	a.db.AccountID = "42"
	a.db.BatchMS = 3000
	a.pass, a.confirm = t.Name(), t.Name()
	a.storage(true)
	var rest authScript
	rest.finish(t, a, "settings")
	b, err := New("../../assets", a.path)
	if err != nil {
		t.Fatal("cannot open synthetic library")
	}
	rest.attach(b)
	if b.LiveEvents() != nil {
		t.Fatal("connected before unlock")
	}
	b.pass = t.Name()
	b.storage(false)
	rest.finish(t, b, "guilds")
	if !b.offline || !b.live.autoConnect || b.db.BatchMS != 3000 {
		t.Fatal("unlock did not show cache before connecting")
	}
	s := localLive(t, b)
	b.OnLive(client.LiveEvent{Kind: "CONNECTED"}, true)
	if b.offline || !b.live.guilds || b.LiveWake() == nil {
		t.Fatal("connection didn't request fresh membership")
	}
	// Synthetic preloaded settings: a folder with two servers, reversed.
	wire := []byte{0x72, 20, 0x0a, 18, 0x0a, 16, 20, 0, 0, 0, 0, 0, 0, 0, 10, 0, 0, 0, 0, 0, 0, 0}
	rest.steps = []authExchange{
		{path: "/users/@me/guilds", status: 200, reply: `[{"id":"10","name":"A"},{"id":"20","name":"Z"}]`},
		{path: "/users/@me/settings-proto/1", status: 200, reply: `{"settings":"` + base64.StdEncoding.EncodeToString(wire) + `"}`},
	}
	b.FlushLive()
	rest.finish(t, b, "guilds")
	if len(b.db.Servers) != 2 || displayOrder(b.db.Servers, true)[0].ID != "10" || b.db.Servers[0].ID != "20" {
		t.Fatal("did not apply Discord order or overwrote it with local preference")
	}
	b.db.UnlockOffline = true
	b.save()
	b.expiredSession()
	if !s.closed || b.LiveEvents() != nil || b.live.autoConnect {
		t.Fatal("expired account kept streaming")
	}
	c, err := New("../../assets", a.path)
	if err != nil {
		t.Fatal("reopen failed")
	}
	rest.attach(c)
	c.pass = t.Name()
	c.storage(false)
	rest.finish(t, c, "guilds")
	c.startLive = func(*client.Client) liveStream { t.Fatal("offline unlock started live connection"); return nil }
	if c.LiveEvents() != nil || !c.offline || c.db.Servers[0].ID != "20" {
		t.Fatal("offline preference or layout not retained")
	}
}

func TestLiveFallbackAndRevocation(t *testing.T) {
	a := sample(t)
	var rest authScript
	rest.attach(a)
	a.db.Session = t.Name()
	a.api = a.newClient(a.db.Session)
	a.offline = true
	a.live.autoConnect = true
	a.move("guilds")
	localLive(t, a)
	rest.steps = []authExchange{{path: "/users/@me/guilds", status: 200, reply: `[{"id":"20","name":"A"}]`}}
	a.OnLive(client.LiveEvent{Kind: "STOPPED"}, true)
	rest.finish(t, a, "guilds")
	if a.offline || !a.live.stopped || a.LiveEvents() != nil {
		t.Fatal("startup didn't fall back to HTTPS or attempted a reconnect loop")
	}
	a.live.stopped = false
	a.live.nextDial = time.Time{}
	a.move("channels")
	s := localLive(t, a)
	a.live.connected = true
	rest.steps = []authExchange{{path: "/channels/40/messages", status: 200, reply: `[{"id":"105","channel_id":"40"}]`}}
	a.choose(a.room)
	if a.LiveEvents() != nil || s.room != "40" {
		t.Fatal("room not watched during initial read")
	}
	rest.finish(t, a, "messages")
	a.OnLive(client.LiveEvent{Kind: "SUBSCRIBED", GuildID: "20"}, true)
	if !a.live.refresh {
		t.Fatal("new subscription gap not reconciled")
	}
	rest.steps = []authExchange{{path: "/channels/40/messages", status: 429, reply: `{"retry_after":15}`}}
	a.FlushLive()
	rest.finish(t, a, "messages")
	if !a.live.refresh || a.live.nextPull.Before(a.api.RetryAt()) || a.live.misses != 1 ||
		a.FlushLive() || a.busy != "" {
		t.Fatal("throttled read lost the gap or retried early")
	}
	a.api = a.newClient(a.db.Session)
	a.live.nextPull = time.Time{}
	rest.steps = []authExchange{{path: "/channels/40/messages", status: 403, reply: `{}`}}
	a.FlushLive()
	rest.finish(t, a, "messages")
	if !s.closed || !a.live.stopped || !a.offline || len(a.book().Messages) != 0 || a.LiveWake() != nil {
		t.Fatal("revocation did not stop updates and remove history")
	}
}

func TestLiveHistoryBound(t *testing.T) {
	h := history{}
	for i := 1; i <= maxMessages+10; i++ {
		if !h.insert(client.Message{ID: strconv.Itoa(i)}) {
			t.Fatal("new message not inserted")
		}
	}
	if len(h.Messages) != maxMessages || !h.More || h.Messages[maxMessages-1].ID != "11" || h.insert(client.Message{ID: "1"}) {
		t.Fatal("history retention or old duplicate handling failed")
	}
}

func TestLiveStartupWatchdogAndRecovery(t *testing.T) {
	a := sample(t)
	a.db.Session = t.Name()
	var rest authScript
	rest.attach(a)
	a.api = a.newClient(a.db.Session)
	a.offline, a.live.autoConnect = true, true
	stream := localLive(t, a)
	if a.LiveWake() == nil || a.Interval() != 0 {
		t.Fatal("unlock has no fallback deadline")
	}
	rest.steps = []authExchange{{path: "/channels/40/messages", status: 200, reply: `[{"id":"109","channel_id":"40"}]`}}
	if !a.FlushLive() {
		t.Fatal("timed-out startup did not start a foreground read")
	}
	rest.finish(t, a, "messages")
	if stream.closed || a.offline || a.Interval() != 15*time.Second || a.live.autoConnect {
		t.Fatal("slow gateway blocked HTTPS or closed the socket")
	}
	a.OnLive(client.LiveEvent{Kind: "DISCONNECTED", Reason: "READY timeout"}, true)
	if a.live.reason != "READY timeout" || a.busy != "" || a.Interval() != 15*time.Second {
		t.Fatal("incorrect retry status or duplicate read")
	}
	a.OnLive(client.LiveEvent{Kind: "CONNECTED"}, true)
	if a.liveStatus() != tr("Live") || a.live.reason != "" || a.Interval() != 0 || !a.live.refresh {
		t.Fatal("connection did not replace fallback polling")
	}
	a.OnLive(client.LiveEvent{Kind: "STOPPED", Reason: "READY size"}, true)
	if !stream.closed || a.live.reason != "READY size" || a.liveStatus() != tr("Polling")+" · "+trf("%d s", 15) {
		t.Fatal("lost terminal diagnostic")
	}
	a.move("connection")
	a.Render()
	a.Tap(1002, 75)
	if a.live.stopped || !a.live.autoConnect || a.live.reason != "" {
		t.Fatal("retry control did not reset the socket")
	}
	a.Render()
	a.Tap(278, 1175)
	a.move("messages")
	if a.Interval() != 0 || a.db.Minutes != -1 {
		t.Fatal("manual fallback still polls")
	}
}

func TestLiveSocketSurvivesHistoryError(t *testing.T) {
	a := sample(t)
	a.db.Session = t.Name()
	s := localLive(t, a)
	a.live.connected = true
	a.liveReadFailed(client.ErrService)
	if s.closed || !a.live.refresh || a.live.misses != 1 {
		t.Fatal("server failure closed the live connection")
	}
	a.liveReadFailed(client.ErrInvalid)
	if s.closed || !a.live.readPaused || a.live.reason != "REST history" || a.liveStatus() != tr("Sync needed") {
		t.Fatal("history error mislabeled as a gateway error")
	}
	a.OnLive(push(a.room.ID, "108"), true)
	if a.FlushLive() || len(a.live.incoming) > 0 {
		t.Fatal("push applied across an unresolved gap")
	}
}
