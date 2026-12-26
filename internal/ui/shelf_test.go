package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"discodle/internal/client"
)

func shelfApp(t *testing.T) *App {
	t.Helper()
	a := sample(t)
	fixtureDirectory(a)
	a.offline = true
	a.db.AccountID = "5"
	a.book().Messages[1].Reply.ID = "99"
	for i, r := range a.db.Rooms["dm"] {
		m := &a.db.touch(r.ID).Messages[0]
		m.ID, m.ChannelID = fmt.Sprint(96-i), r.ID
		m.Author = client.User{ID: r.OwnerID, Username: r.Name}
		a.db.Books[r.ID].Updated = m.Timestamp
	}
	h := a.db.touch(a.room.ID)
	h.Messages = append(h.Messages,
		client.Message{ID: "89", ChannelID: "40", Author: client.User{ID: "4", Username: "robin", Name: "Robin"},
			Content: "Here’s the [gallery map](https://example.org/maps). See you at ten!", Timestamp: h.Updated.Add(-26 * time.Minute)},
		client.Message{ID: "88", ChannelID: "40", Author: client.User{ID: "3", Username: "rain", Name: "小雨"},
			Content: "地圖我帶了，<@5> 要不要先去喝杯咖啡？", Timestamp: h.Updated.Add(-31 * time.Minute), Mentions: []client.User{h.Messages[0].Author}})
	return a
}

func TestShelfSearch(t *testing.T) {
	a := shelfApp(t)
	a.Render()
	a.Tap(781, 73)
	if a.screen != "shelf" || a.shelf.from != "messages" || a.shelf.tab != hereTab {
		t.Fatal("search button should open this chat")
	}
	check := func(query string, kind postKind, want string) {
		t.Helper()
		a.shelf.query, a.shelf.kind = query, kind
		var ids []string
		for _, p := range a.matches() {
			ids = append(ids, p.ID)
		}
		if got := strings.Join(ids, " "); got != want {
			t.Fatalf("search %q / %d gave %q, want %q", query, kind, got, want)
		}
	}
	check("station", 0, "99")
	check("   CAFÉ   rOBin  #reading", 0, "99")
	check("@rain 地圖", 0, "88")
	check("小雨", mentionsMe, "88")
	check("2026-06-06", myPost, "101")
	check("cafe.png", hasFile, "99")
	check("map", hasLink, "89")
	check("maps", 0, "99")
	check("車站", 0, "")
	a.shelfTab(allTab)
	check("車站", 0, "95")
	check("map", 0, "96 99 89")
	check("展覽", myPost, "")
	check("", 0, "101 100 96 99 98 95 89 88 94 93 92 91 90")
	if a.busy != "" || a.held != nil || a.shelf.from != "messages" {
		t.Fatal("search tried to fetch")
	}
	a.Render()
	a.Tap(939, 1374)
	if a.shelf.page != 1 {
		t.Fatal("next page")
	}
	a.Render()
	a.Tap(532, 441)
	if a.shelf.kind != hasFile || a.shelf.page != 0 || len(a.matches()) != 1 {
		t.Fatal("filter tap didn't reset pages")
	}
	a.Render()
	a.Tap(137, 441)
	a.Render()
	a.Tap(300, 345)
	typeKeys(a, "station")
	if a.field != "find" || a.shelf.query != "station" || a.filter != "" || a.draft != "" {
		t.Fatal("message search is not a separate field")
	}
	a.Render()
	a.Tap(976, 334)
	if a.field != "" || len(a.matches()) != 1 {
		t.Fatal("did not accept query")
	}
	a.Render()
	a.Tap(300, 345)
	a.key("x")
	a.Render()
	a.Tap(64, 75)
	if a.shelf.query != "station" || a.field != "" || a.screen != "shelf" {
		t.Fatal("cancel changed the query")
	}
	a.Render()
	a.Tap(976, 334)
	if a.shelf.query != "" || len(a.matches()) != 13 {
		t.Fatal("clear query")
	}
	a.closeShelf()
	if a.screen != "messages" || a.shelf.rows != nil {
		t.Fatal("search index wasn't released")
	}
}

func TestShelfLocalOnly(t *testing.T) {
	a := club(t)
	script := social(a)
	s := localLive(t, a)
	a.live.connected = true
	h := a.book()
	h.Messages[0].Author.Avatar = "not-requested"
	h.Messages[0].Content = "<@&999> ||never-visible|| @name"
	h.Messages[0].Embeds = []client.Embed{{Title: "sensitive", Flags: 1 << 4}}
	h.Messages[0].Attachments = []client.Attachment{{Filename: "SPOILER_hidden.png"}}
	private := client.Message{ID: "710", ChannelID: "40", Flags: client.FlagEphemeral, Content: "temporary response"}
	a.receive(private)
	a.markPost(private)
	if len(a.db.Bookmarks) != 0 {
		t.Fatal("bookmarked a private answer")
	}
	a.openShelf()
	a.Render()
	a.Tap(300, 345)
	typeKeys(a, "@name")
	a.Render()
	if len(a.matches()) != 1 || a.busy != "" || a.held != nil || len(s.searches) != 0 || a.pics.loading ||
		a.wantRoles != "" || script.fault || !a.sharedTyping.IsZero() {
		t.Fatal("a local query asked for roles, people, avatars or announced typing")
	}
	a.edit("")
	for _, query := range []string{"temporary", "never-visible", "sensitive", "hidden.png"} {
		a.shelf.query = query
		if len(a.matches()) != 0 {
			t.Fatal("search revealed protected text")
		}
	}
	a.markPost(h.Messages[0])
	a.shelf.query = "never serialized"
	stored, _ := json.Marshal(a.db.Bookmarks)
	for _, word := range []string{"temporary", "never-visible", "sensitive", "hidden.png", "not-requested", "never serialized"} {
		if strings.Contains(string(stored), word) {
			t.Fatal("excerpt retained non-visible data")
		}
	}
	if data, _ := json.Marshal(a.db); strings.Contains(string(data), "never serialized") {
		t.Fatal("query stored")
	}
	a.forget()
	if a.shelf.rows != nil || a.shelf.query != "" || len(a.db.Bookmarks) != 0 {
		t.Fatal("search crossed an account boundary")
	}
}

func TestShelfJumpAndLive(t *testing.T) {
	a := shelfApp(t)
	a.offline = false
	rest := social(a)
	localLive(t, a)
	a.live.connected = true
	a.openShelf()
	a.shelfTab(allTab)
	a.shelf.query = "車站"
	a.Render()
	a.Tap(333, 580)
	if a.screen != "messages" || a.jump.id != "95" || a.latest() || a.server.ID != "dm" || a.room.ID != "61" ||
		a.busy != "" || a.shelf.rows != nil || a.Interval() != 0 || !shows(a, tr("Back to results")) {
		t.Fatal("didn't show the cached DM and hold its place")
	}
	if !a.OnLive(push("61", "901"), true) || !a.live.refresh || a.FlushLive() || a.busy != "" || rest.fault {
		t.Fatal("live update displaced search hit")
	}
	a.Tap(536, 1253)
	if a.screen != "shelf" || a.shelf.query != "車站" || a.shelf.tab != allTab || a.jump.id != "" {
		t.Fatal("lost search state")
	}
	a.closeShelf()
	if a.screen != "messages" || !a.latest() || !a.livePullNeeded() {
		t.Fatal("didn't resume live updates after leaving search")
	}
}

func TestShelfArchiveAndQuote(t *testing.T) {
	a := shelfApp(t)
	h := a.book()
	a.paginate(h)
	arch := &history{Messages: []client.Message{{ID: "12", Content: "Past window"}}}
	a.archive, a.cursors = arch, []string{"88"}
	a.paginate(arch)
	a.openShelf()
	a.shelf.query = "Past"
	if len(a.matches()) != 1 {
		t.Fatal("open archive not indexed")
	}
	a.shelf.query = "地圖"
	a.openShelfRow(a.matches()[0].passage)
	if a.jump.id != "88" || a.page != a.pageContaining(h, len(h.Messages)-1) || a.archive != nil {
		t.Fatal("didn't jump to oldest cached page")
	}
	a.Hide(true)
	a.Trim()
	if arch.cards != nil || arch.view != nil || arch.pages != nil {
		t.Fatal("search return path retained a hidden archive layout")
	}
	a.Hide(false)
	a.Render()
	a.Tap(64, 75)
	if a.screen != "shelf" || a.archive != arch || !slices.Equal(a.cursors, []string{"88"}) {
		t.Fatal("back lost the archive")
	}
	a.closeShelf()
	a.newest()
	var quoteY int
	a.watch = func(_, base, size int, text string) {
		if size == 28 && strings.HasPrefix(text, "How about the little café by") {
			quoteY = base - 12
		}
	}
	a.Render()
	a.watch = nil
	a.Tap(995, quoteY)
	if a.jump.id != "99" || !shows(a, tr("Back to reply")) {
		t.Fatal("quote did not link to original post")
	}
	a.Tap(536, 1250)
	if a.jump.id != "" || !a.latest() {
		t.Fatal("return from a quote")
	}
	m := h.Messages[1]
	m.Reference = &client.Reference{MessageID: "99", ChannelID: "70"}
	a.jumpToQuote(&m)
	if a.jump.id != "" || a.busy != "" || a.notice == "" {
		t.Fatal("followed a cross-channel reference")
	}
}

func TestBookmarksPersistAndForget(t *testing.T) {
	a := shelfApp(t)
	m := a.book().Messages[2]
	a.openPost(m)
	a.Render()
	a.Tap(766, 75)
	if len(a.db.Bookmarks) != 1 || a.db.Bookmarks[0].ID != m.ID || a.selected.Pinned || a.busy != "" {
		t.Fatal("bookmark should not pin or contact Discord")
	}
	a.openOptions(m)
	touch(t, a, tr("Remove bookmark"))
	if len(a.db.Bookmarks) != 0 {
		t.Fatal("options didn't remove the bookmark")
	}
	a.markPost(m)
	a.db.Session, a.db.UnlockOffline = "fiction", true
	const phrase = "testing my local choice"
	a.pass, a.confirm = phrase, phrase
	a.storage(true)
	(<-a.Ready)()
	if a.vault == nil {
		t.Fatal("couldn't save bookmarks")
	}
	a.returnTo = "messages"
	a.move("settings")
	a.Render()
	a.Tap(400, 924)
	if len(a.db.Books) != 0 || len(a.db.Bookmarks) != 1 {
		t.Fatal("cache removal should preserve explicit bookmarks")
	}
	b, err := New("../../assets", a.path)
	if err != nil {
		t.Fatal(err)
	}
	b.pass = phrase
	b.storage(false)
	(<-b.Ready)()
	b.Render()
	b.Tap(988, 214)
	touch(t, b, tr("Bookmarks"))
	if b.screen != "shelf" || len(b.matches()) != 1 || !strings.Contains(b.matches()[0].Text, "café") {
		t.Fatal("lost bookmark on encrypted restart")
	}
	b.Render()
	b.Tap(412, 550)
	if b.screen != "excerpt" || shows(b, tr("Show in chat")) || b.busy != "" {
		t.Fatal("detached excerpt should be read-only")
	}
	touch(t, b, tr("Remove bookmark"))
	touch(t, b, tr("Cancel"))
	if len(b.db.Bookmarks) != 1 {
		t.Fatal("removed on cancel")
	}
	touch(t, b, tr("Remove bookmark"))
	touch(t, b, tr("Remove bookmark"))
	if len(b.db.Bookmarks) != 0 || b.screen != "shelf" || len(b.matches()) != 0 {
		t.Fatal("didn't remove")
	}
}

func TestBookmarkReconciliation(t *testing.T) {
	a := shelfApp(t)
	m := a.book().Messages[0]
	a.markPost(m)
	m.Content = "corrected"
	a.replacePost(m)
	if a.db.Bookmarks[0].Text != "corrected" {
		t.Fatal("edit didn't reach the excerpt")
	}
	a.removePost(m.ID)
	if len(a.db.Bookmarks) != 0 {
		t.Fatal("deleted post still marked")
	}
	for _, id := range []string{"105", "103", "97", "70"} {
		a.markPost(client.Message{ID: id, Content: "before"})
	}
	var rows []client.Message
	for i := range client.Batch + 1 {
		if i != 2 {
			rows = append(rows, client.Message{ID: fmt.Sprint(105 - i), Content: "updated"})
		}
	}
	a.reconcileBookmarks(rows, "")
	if len(a.db.Bookmarks) != 3 || a.db.bookmark("40", "103") >= 0 || a.db.Bookmarks[0].ID != "70" ||
		a.db.Bookmarks[0].Text != "before" || a.db.Bookmarks[1].Text != "updated" {
		t.Fatal("a refresh must cover exactly its own interval")
	}
	a.reconcileBookmarks(nil, "85")
	if len(a.db.Bookmarks) != 2 || a.db.bookmark("40", "70") != -1 {
		t.Fatal("end of history removed more than it should")
	}
	a.offline = false
	rest := social(a, authExchange{path: "/channels/40/messages", status: 403, reply: `{}`})
	a.load(false, false)
	rest.finish(t, a, "messages")
	if len(a.db.Bookmarks) != 0 || len(a.book().Messages) != 0 {
		t.Fatal("retained posts after access was withdrawn")
	}
}

func TestLiveBookmarkDeletion(t *testing.T) {
	a := shelfApp(t)
	a.offline = false
	social(a)
	localLive(t, a)
	a.live.connected = true
	a.markPost(client.Message{ID: "7", Content: "Outside the latest page"})
	a.openShelf()
	a.shelfTab(savedTab)
	a.openShelfRow(a.matches()[0].passage)
	e := client.LiveEvent{Kind: "MESSAGE_DELETE", MessageID: "7", ChannelID: "41", GuildID: "20"}
	a.OnLive(e, true)
	if len(a.db.Bookmarks) != 1 {
		t.Fatal("wrong room")
	}
	e.ChannelID = "40"
	a.OnLive(e, true)
	if !a.FlushLive() || len(a.db.Bookmarks) != 0 || a.screen != "shelf" || a.shelf.selected.Text != "" ||
		len(a.matches()) != 0 || a.busy != "" {
		t.Fatal("kept a deleted excerpt or requested another page")
	}
}

func TestShelfDirectoryAndDrafts(t *testing.T) {
	a := shelfApp(t)
	a.writeNew("")
	a.add("Coffee at ten")
	a.closeCompose()
	a.move("guilds")
	a.db.HidePreviews = true
	a.Render()
	a.Tap(988, 214)
	if a.screen != "shelf" || !a.shelf.recent() || len(a.matches()) != maxChannels || a.matches()[0].Channel != "40" {
		t.Fatal("missing recent conversations")
	}
	for _, r := range a.matches() {
		if r.Guild == "dm" && r.Text != "" {
			t.Fatal("DM preview not hidden")
		}
	}
	touch(t, a, tr("Drafts"))
	touch(t, a, "Coffee at ten")
	touch(t, a, tr("Keep writing"))
	if a.screen != "compose" || a.draft != "Coffee at ten" || a.room.ID != "40" || a.busy != "" {
		t.Fatal("didn't continue the draft")
	}
	a.closeCompose()
	a.markPost(a.book().Messages[0])
	a.learnRooms("20", []client.Item{{ID: "40", Name: "Hidden", Permissions: "0"}}, nil)
	if len(a.db.Bookmarks) != 0 {
		t.Fatal("bookmark survived loss of channel access")
	}
	a.move("guilds")
	a.openShelf()
	a.shelfTab(allTab)
	a.shelf.query = "#hidden"
	if len(a.matches()) != 0 || a.jumpTo("40", "101", "shelf") {
		t.Fatal("cache bypassed the directory")
	}
	a.shelfTab(draftsTab)
	touch(t, a, "Coffee at ten")
	if !shows(a, tr("Reopen this conversation to resume writing.")) {
		t.Fatal("wrote in an inaccessible conversation")
	}
	a.Tap(225, 1364)
	if a.screen != "excerpt" || !a.shelf.removing {
		t.Fatal("a detached draft should only offer discard")
	}
	touch(t, a, tr("Cancel"))
	touch(t, a, tr("Discard draft"))
	touch(t, a, tr("Discard draft"))
	if len(a.drafts()) != 0 || len(a.matches()) != 0 {
		t.Fatal("couldn't discard a detached draft")
	}
}

func TestBookmarkBoundsAndUnicode(t *testing.T) {
	a := shelfApp(t)
	for i := range maxBookmarks + 1 {
		a.markPost(client.Message{ID: fmt.Sprint(200 + i), Content: strings.Repeat("臺灣🇹🇼", 900)})
	}
	if len(a.db.Bookmarks) != maxBookmarks || a.db.bookmark("40", "200") < 0 || a.notice == "" {
		t.Fatal("overwriting instead of bounding the list")
	}
	s := a.db.Bookmarks[0].Text
	if len(s) > excerptLimit || !utf8.ValidString(s) || !strings.HasSuffix(s, "…") {
		t.Fatal("unsafe excerpt truncation")
	}
	text := "İ臺灣我愛KINDLE🔥"
	if i, j := matchSpan(text, []string{"kindle"}); i < 0 || text[i:j] != "KINDLE" {
		t.Fatal("used byte offset from case-folded string")
	}
}

func TestSearchLongMessage(t *testing.T) {
	a := shelfApp(t)
	a.db.TextSize = 51
	m := &a.book().Messages[0]
	m.Content = strings.Repeat("很長的一封信，沒那麼快讀完。\n", 42) + "下一站就是臺北車站。"
	a.markPost(*m)
	a.openShelf()
	a.shelf.query = "臺北"
	terms := []string{a.shelf.query}
	if got := a.searchPreview(m.Content, terms); !strings.Contains(got, "臺北") || a.width(got, 32) > 753 {
		t.Fatal("the hit wasn't in view")
	}
	short := "Here’s the gallery map. See you at ten!"
	if a.searchPreview(short, []string{"map"}) != short {
		t.Fatal("short preview needlessly clipped")
	}
	a.openShelfRow(a.matches()[0].passage)
	a.openPost(*m)
	if !shows(a, "臺北") || a.detailPage < 1 {
		t.Fatal("detail didn't open on the match")
	}
	a.move("messages")
	a.returnJump()
	a.shelfTab(savedTab)
	a.openShelfRow(a.matches()[0].passage)
	if !shows(a, "臺北") || a.shelf.leaf < 1 {
		t.Fatal("bookmark didn't open on the match")
	}
	a.Tap(98, 1178)
	if shows(a, "臺北") {
		t.Fatal("paging back stuck on match")
	}
}

func BenchmarkShelf(b *testing.B) {
	a := &App{db: empty(), shelf: shelfState{tab: allTab, query: "地圖 robin"}}
	for i := range maxChannels {
		id := fmt.Sprint(i + 1)
		a.db.Rooms["dm"] = append(a.db.Rooms["dm"], client.Item{ID: id, Name: "Robin"})
		h := a.db.touch(id)
		for j := range maxMessages {
			m := client.Message{ID: fmt.Sprint(900 - i*maxMessages - j), ChannelID: id,
				Author: client.User{ID: "5", Username: "Robin"}, Content: "明天下午一起出去，好嗎？ Shall we meet by the station?"}
			if j%4 == 0 {
				m.Content = "車站附近的**地圖**在這裡：https://example.org/maps"
			}
			h.Messages = append(h.Messages, m)
		}
	}
	for _, rebuild := range []bool{true, false} {
		b.Run(fmt.Sprintf("build=%t", rebuild), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if rebuild {
					a.shelf.rows = nil
				}
				if len(a.matches()) != maxChannels*maxMessages/4 {
					b.Fatal("lost results")
				}
			}
		})
	}
}

func TestShelfSurfaces(t *testing.T) {
	a := shelfApp(t)
	a.book().Messages[2].Content = "車站旁的咖啡廳有一整面牆的老地圖，明天一起去看看嗎？"
	a.db.Books["61"].Messages[0].Content = "我把地圖上的出口圈起來了。"
	a.db.Books["62"].Messages[0].Content = "手繪地圖完成！大家集合時再拿給你們。"
	a.markPost(a.book().Messages[1])
	a.markPost(a.book().Messages[2])
	a.writeNew("")
	a.add("我們在車站出口見！")
	a.closeCompose()
	a.move("guilds")
	renderFixture(t, a, "shelf-door")
	a.openShelf()
	renderFixture(t, a, "shelf-recent")
	a.shelfTab(draftsTab)
	renderFixture(t, a, "shelf-drafts")
	a.openShelfRow(a.matches()[0].passage)
	renderFixture(t, a, "shelf-draft")
	a.move("shelf")
	a.shelfTab(savedTab)
	renderFixture(t, a, "shelf-bookmarks")
	a.openShelfRow(a.matches()[0].passage)
	renderFixture(t, a, "shelf-bookmark")
	a.shelf.removing = true
	renderFixture(t, a, "shelf-remove")
	a.move("messages")
	renderFixture(t, a, "shelf-chat")
	a.openShelf()
	renderFixture(t, a, "shelf-here")
	a.shelfTab(allTab)
	a.shelf.query = "地圖"
	renderFixture(t, a, "shelf-search")
	a.edit("find")
	renderFixture(t, a, "shelf-typing")
	a.edit("")
	a.openShelfRow(a.matches()[0].passage)
	renderFixture(t, a, "shelf-match")
	a.returnJump()
	a.shelf.query = "zzzz"
	renderFixture(t, a, "shelf-empty")
	a.shelf.query = ""
	a.db.Bookmarks = nil
	a.shelfTab(savedTab)
	renderFixture(t, a, "shelf-no-bookmarks")
}
