package ui

import (
	"fmt"
	"testing"
	"time"

	"discodle/internal/client"
)

// What the Live worker hands over for a DM or a mention: a complete, bounded
// post it already judged against the account's mutes. Account 9 is the reader.
func notice(guild, channel, id, author, name, text string) client.LiveEvent {
	m := &client.Message{ID: id, ChannelID: channel, GuildID: guild, Content: text,
		Author:    client.User{ID: author, Username: name},
		Mentions:  []client.User{{ID: "9", Username: "reader"}},
		Timestamp: time.Date(2026, 6, 6, 15, 20, 0, 0, time.Local)}
	return client.LiveEvent{Kind: "MESSAGE_CREATE", GuildID: guild, ChannelID: channel, MessageID: id,
		NewMessage: m, Alert: true, Mention: guild != ""}
}

func alertApp(t *testing.T, rest *authScript) (*App, *localStream) {
	t.Helper()
	a := sample(t)
	fixtureDirectory(a)
	rest.attach(a)
	a.db.Session, a.db.AccountID = t.Name(), "9"
	a.api = a.newClient(a.db.Session)
	s := localLive(t, a)
	a.live.connected = true
	return a, s
}

// deliver runs one event through the same two steps as the event loop.
func deliver(t *testing.T, a *App, e client.LiveEvent) {
	t.Helper()
	if a.OnLive(e, true) {
		t.Fatal("a notification painted before the grouping delay")
	}
	if a.LiveWake() == nil || !a.FlushLive() {
		t.Fatal("a notification did not ask for a repaint")
	}
	a.Render()
	settle(a)
}

// settle steps past the moment in which a new banner ignores taps. A test
// taps right after the paint; a reader cannot.
func settle(a *App) { a.alerts.ready = time.Time{} }

func TestAlertBannerOpensConversation(t *testing.T) {
	var rest authScript
	a, _ := alertApp(t, &rest)
	a.server = dmHome
	a.move("channels")
	a.Render()
	header := len(a.buttons)
	deliver(t, a, notice("", "62", "900", "5", "Jules", "Are you free **tonight**, <@9>? ||surprise||"))
	al := a.alertFor("62")
	if al == nil || al.text != "Are you free tonight, @reader? "+tr("[Spoiler]") || al.place != tr("Direct message") || al.mention ||
		a.alertTotal() != 1 || a.alertsIn("dm") != 1 || a.alertsIn("20") != 0 {
		t.Fatal("notification not recorded as one plain line")
	}
	if a.BannerDue() == nil || len(a.buttons) != header+2 || !a.buttons[1].r.In(a.Rect) {
		t.Fatal("banner not shown ahead of the header controls")
	}
	renderFixture(t, a, "alerts-banner")
	// A finger already heading for the bell underneath arrives as the banner
	// is painted. It must reach neither the bell nor the conversation.
	a.alerts.ready = time.Now().Add(time.Minute)
	a.Tap(768, 81)
	a.Tap(1000, 70)
	if a.screen != "channels" || a.busy != "" || a.alertTotal() != 1 || a.BannerDue() == nil {
		t.Fatal("a tap landed on a banner that had only just appeared")
	}
	settle(a)
	rest.steps = []authExchange{{path: "/channels/62/messages", status: 200, reply: `[{"id":"900","channel_id":"62"}]`}}
	a.Tap(768, 81)
	rest.finish(t, a, "messages")
	if a.server.ID != "dm" || a.room.ID != "62" || a.room.Name != "Jules" || a.alertTotal() != 0 || a.BannerDue() != nil {
		t.Fatal("banner tap did not open the conversation and clear its entry")
	}
	// Now on screen: a further post there is ordinary live traffic.
	if a.OnLive(notice("", "62", "901", "5", "Jules", "Hello?"), true) || a.alertTotal() != 0 || len(a.live.incoming) != 1 {
		t.Fatal("the open conversation notified")
	}
	if a.noteAlert(notice("", "63", "902", "9", "reader", "from my phone")) {
		t.Fatal("the reader's own message notified")
	}
}

func TestAlertBannerWaitsAndExpires(t *testing.T) {
	var rest authScript
	a, _ := alertApp(t, &rest)
	a.writeNew("")
	a.draft = "保留這段文字"
	deliver(t, a, notice("", "62", "900", "5", "Jules", "one"))
	if a.BannerDue() != nil || a.alertTotal() != 1 {
		t.Fatal("banner appeared over the editor")
	}
	a.Tap(62, 73)
	if a.screen != "messages" || a.draft != "" {
		t.Fatal("header control under a pending banner changed meaning")
	}
	a.Render()
	if a.BannerDue() == nil || !time.Now().Before(a.alerts.ready) {
		t.Fatal("banner not shown after leaving the editor")
	}
	renderFixture(t, a, "alerts-chat")
	settle(a)
	a.Tap(1000, 70)
	a.Render()
	if a.BannerDue() != nil || a.alertTotal() != 1 || a.screen != "messages" || a.room.ID != "40" {
		t.Fatal("dismissing did not keep the entry or stay in place")
	}
	renderFixture(t, a, "alerts-chat-badge")
	deliver(t, a, notice("", "62", "901", "5", "Jules", "two"))
	due := a.BannerDue()
	a.Render()
	if due == nil || a.BannerDue() != due {
		t.Fatal("repainting restarted the banner timer")
	}
	if !a.ExpireBanner() || a.BannerDue() != nil || a.ExpireBanner() {
		t.Fatal("banner did not expire once")
	}
	if al := a.alertFor("62"); al == nil || al.count != 2 || al.text != "two" || len(a.alerts.list) != 1 {
		t.Fatal("posts in one conversation not collapsed")
	}
	if a.noteAlert(notice("", "62", "901", "5", "Jules", "two")) || a.alertFor("62").count != 2 {
		t.Fatal("a replayed post counted twice")
	}
	deliver(t, a, notice("", "63", "902", "6", "阿青", "three"))
	a.alerts.list[0].arrived = time.Now().Add(-bannerFresh - time.Second)
	a.Render()
	if a.BannerDue() != nil || a.alertTotal() != 3 {
		t.Fatal("a stale banner appeared, or its entry was lost")
	}
	a.Hide(true)
	if a.ExpireBanner() {
		t.Fatal("hidden reader asked for a repaint")
	}
}

func TestAlertMentionFetchesDirectory(t *testing.T) {
	var rest authScript
	a, _ := alertApp(t, &rest)
	a.move("guilds")
	deliver(t, a, notice("23", "501", "910", "4", "Robin", "<@9> the plates arrived"))
	al := a.alertFor("501")
	if al == nil || !al.mention || al.place != "Kindle Lab" || a.alertsIn("23") != 1 || a.alertsIn("dm") != 0 {
		t.Fatal("mention not attributed to its server")
	}
	renderFixture(t, a, "alerts-servers")
	rest.steps = []authExchange{
		{path: "/guilds/23/channels", status: 200, reply: `[{"id":"501","name":"darkroom","type":0,"position":1}]`},
		{path: "/channels/501/messages", status: 200, reply: `[{"id":"910","channel_id":"501"}]`},
	}
	a.Tap(400, 70)
	rest.finish(t, a, "messages")
	if a.server.ID != "23" || a.server.Name != "Kindle Lab" || a.room.Name != "darkroom" || a.alertTotal() != 0 {
		t.Fatal("mention did not open its channel by name")
	}
	// A thread or an age-restricted channel is not in the directory. Say so
	// once; do not open it by ID around the filter.
	a.move("guilds")
	deliver(t, a, notice("23", "777", "911", "4", "Robin", "<@9> in a thread"))
	rest.steps = []authExchange{{path: "/guilds/23/channels", status: 200, reply: `[{"id":"501","name":"darkroom","type":0},{"id":"777","name":"after-dark","type":0,"nsfw":true}]`}}
	a.Tap(400, 70)
	rest.finish(t, a, "guilds")
	if a.notice == "" || a.alertTotal() != 0 || a.room.ID != "501" {
		t.Fatal("unavailable channel opened or kept notifying")
	}
	deliver(t, a, notice("23", "778", "912", "4", "Robin", "<@9> again"))
	rest.steps = []authExchange{{path: "/guilds/23/channels", status: 500, reply: `{}`}}
	a.Tap(400, 70)
	rest.finish(t, a, "guilds")
	if a.alertTotal() != 1 || a.server.ID != "23" || a.room.ID != "501" {
		t.Fatal("a failed lookup lost the notification or moved the reader")
	}
}

func TestAlertListAndPreferences(t *testing.T) {
	var rest authScript
	a, _ := alertApp(t, &rest)
	a.server = dmHome
	a.move("channels")
	people := []string{"Robin", "小雨", "Jules", "阿青", "Theo", "Maya", "Jun"}
	text := []string{"Sending you the map now.", "約在車站出口，好嗎？", "Those prints turned out so well!", "有空記得傳照片給我～"}
	for i := range maxAlerts + 4 {
		e := notice("", fmt.Sprint(60+i), fmt.Sprint(900+i), fmt.Sprint(1+i%7), people[i%7], text[i%4])
		if i%5 == 3 {
			e = notice("20", fmt.Sprint(37+i%9), fmt.Sprint(900+i), fmt.Sprint(1+i%7), people[i%7], "<@9> "+text[i%4])
		}
		if !a.noteAlert(e) {
			t.Fatal("notification rejected")
		}
	}
	a.noteAlert(notice("", "77", "990", "8", "Jun", "And one more thing"))
	if len(a.alerts.list) != maxAlerts || a.alerts.list[0].channel != "77" || a.alerts.list[0].count != 2 ||
		a.alertFor("60") != nil {
		t.Fatal("list not bounded to the newest conversations")
	}
	// The banner covers the bell for its twelve seconds. Dismiss it first.
	a.Render()
	settle(a)
	a.Tap(1000, 70)
	if a.BannerDue() != nil || a.busy != "" || len(a.alerts.list) != maxAlerts {
		t.Fatal("close control did not only dismiss the banner")
	}
	renderFixture(t, a, "alerts-inbox")
	a.Tap(768, 81)
	if a.screen != "alerts" || a.BannerDue() != nil {
		t.Fatal("bell did not open the list")
	}
	renderFixture(t, a, "alerts-list")
	for i, b := range a.buttons {
		for _, prev := range a.buttons[:i] {
			if b.r.Overlaps(prev.r) {
				t.Fatal("overlapping controls on the notification list")
			}
		}
	}
	if a.OnLive(notice("", "78", "991", "8", "Jun", "While you look"), true) || a.alerts.banner != "" || a.alerts.list[0].channel != "78" {
		t.Fatal("the list announced an entry it already shows")
	}
	a.Tap(950, 1374)
	a.Render()
	if a.alerts.page != 1 || a.screen != "alerts" {
		t.Fatal("second page unreachable")
	}
	renderFixture(t, a, "alerts-list-2")
	a.Tap(536, 1250)
	if a.alertTotal() != 0 || a.alerts.page != 0 {
		t.Fatal("clear all left entries")
	}
	renderFixture(t, a, "alerts-empty")
	a.Tap(1002, 75)
	if a.screen != "notify" {
		t.Fatal("gear did not open notification settings")
	}
	renderFixture(t, a, "preferences-notify")
	for i, b := range a.buttons {
		for _, prev := range a.buttons[:i] {
			if b.r.Overlaps(prev.r) {
				t.Fatal("overlapping notification settings")
			}
		}
	}
	a.noteAlert(notice("", "62", "992", "5", "Jules", "kept"))
	a.noteAlert(notice("20", "40", "993", "4", "Robin", "<@9> dropped"))
	a.Tap(962, 490)
	a.Render()
	if !a.db.NoMentionAlerts || a.alertFor("40") != nil || a.alertFor("62") == nil ||
		a.noteAlert(notice("20", "40", "994", "4", "Robin", "<@9>")) {
		t.Fatal("mentions switch did not silence mentions only")
	}
	a.Tap(962, 325)
	a.Render()
	if !a.db.NoDMAlerts || a.alertTotal() != 0 || a.noteAlert(notice("", "62", "995", "5", "Jules", "x")) ||
		a.alertSummary() != tr("Off") {
		t.Fatal("direct message switch did not silence DMs")
	}
	a.Tap(962, 325)
	a.Render()
	a.Tap(962, 708)
	a.Render()
	a.Tap(962, 873)
	if a.db.NoDMAlerts || !a.db.NoBanner || !a.db.NoAlertText || a.alertSummary() != tr("Direct messages") {
		t.Fatal("banner or text switch not stored")
	}
	a.noteAlert(notice("", "62", "996", "5", "Jules", "private words"))
	al := a.alertFor("62")
	if a.alerts.banner != "" || a.alertText(*al, false) != tr("New message") {
		t.Fatal("banner or message text shown after being switched off")
	}
	a.Render()
	a.Tap(64, 75)
	if a.screen != "alerts" {
		t.Fatal("settings did not return to the list")
	}
	a.Render()
	a.Tap(64, 75)
	if a.screen != "channels" || a.server.ID != "dm" {
		t.Fatal("list did not return to where it was opened")
	}
	a.resetViews()
	if a.alertTotal() != 0 {
		t.Fatal("notifications survived an account change")
	}
}
