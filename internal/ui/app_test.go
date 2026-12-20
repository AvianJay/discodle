package ui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"discodle/internal/client"
)

func testApp(t *testing.T) *App {
	t.Helper()
	a, e := New("../../assets", filepath.Join(t.TempDir(), "reading.v1"))
	if e != nil {
		t.Fatal(e)
	}
	return a
}
func sample(t *testing.T) *App {
	a := testApp(t)
	a.server = client.Item{ID: "20", Name: "Paper & Ink"}
	a.room = client.Item{ID: "40", Name: "reading-room"}
	a.db.Servers = []client.Item{a.server}
	a.db.Rooms["20"] = []client.Item{a.room}
	h := a.db.touch("40")
	h.Updated = time.Date(2026, 6, 6, 15, 12, 0, 0, time.Local)
	for i, s := range []string{"I’ll bring my notebook. See you there!", "好呀！我會帶上次說的那本書。明天見！", "How about the little café by the station? They have a shelf of old maps.", "大家好！週末一起去看展覽嗎？"} {
		m := client.Message{ID: fmt.Sprint(101 - i), Author: client.User{ID: []string{"5", "3", "4", "6"}[i], Username: []string{"Jules", "小雨", "Robin", "阿青"}[i]}, Timestamp: h.Updated.Add(time.Duration(-3*i-1) * time.Minute), Content: s}
		if i == 1 {
			m.Reply = &client.Quote{Author: client.User{ID: "4", Username: "Robin"}, Content: "How about the little café by the station?"}
		}
		if i == 2 {
			m.Attachments = []client.Attachment{{URL: "https://cdn.discordapp.com/attachments/1/2/cafe.png", Type: "image/png", Filename: "cafe.png"}}
		}
		if i == 3 {
			m.Reactions = []client.Reaction{{Emoji: client.Emoji{Name: "👍"}, Count: 3, Me: true}, {Emoji: client.Emoji{Name: "❤️"}, Count: 2}}
		}
		h.Messages = append(h.Messages, m)
	}
	a.screen = "messages"
	return a
}
func TestReader(t *testing.T) {
	a := sample(t)
	a.Render()
	a.Tap(400, 805)
	if a.screen != "detail" || a.selected.ID != "100" {
		t.Fatal("wrong message")
	}
	a.Render()
	a.Tap(1002, 75)
	if a.screen != "compose" || a.reply != "100" {
		t.Fatal("wrong reply")
	}
	for _, s := range []string{"注音", "ㄋ", "ㄧ"} {
		a.key(s)
	}
	a.Render()
	a.Tap(230, 815)
	if a.draft != "你" {
		t.Fatal("zhuyin candidate")
	}
	a.key("DEL")
	if a.draft != "" {
		t.Fatal("delete broke rune")
	}
	a.key("ABC")
	a.key("Shift")
	a.key("T")
	a.Render()
	a.Tap(100, 80)
	if a.draft != "" || a.screen != "messages" {
		t.Fatal("cancel failed")
	}
	a.db.Minutes = 5
	if a.Interval() != 5*time.Minute {
		t.Fatal("timer not armed")
	}
	a.Hide(true)
	if a.Interval() != 0 {
		t.Fatal("hidden sync")
	}
	a.Hide(false)
	a.page = 1
	if a.Interval() != 0 {
		t.Fatal("older page sync")
	}
}
func TestLocalRestart(t *testing.T) {
	a := sample(t)
	a.db.Session = "fiction"
	a.pass = "sample only passphrase"
	a.confirm = a.pass
	a.storage(true)
	(<-a.Ready)()
	if a.vault == nil {
		t.Fatal("create")
	}
	b, err := New("../../assets", a.path)
	if err != nil || b.screen != "unlock" {
		t.Fatal("no unlock")
	}
	b.pass = "sample only passphrase"
	b.storage(false)
	(<-b.Ready)()
	if b.screen != "guilds" {
		t.Fatal("unlock")
	}
	if !b.offline {
		t.Fatal("unlock must start from the local copy")
	}
	b.choose(b.db.Servers[0])
	b.choose(b.db.Rooms["20"][0])
	b.Render()
	if len(b.db.Books["40"].Messages) != 4 || b.busy != "" {
		t.Fatal("not offline")
	}
	b.forget()
	if b.screen != "login" || b.vault != nil {
		t.Fatal("forget")
	}
}
func TestGlyphsAndPaging(t *testing.T) {
	a := sample(t)
	for _, c := range "臺灣晚安！ㄋㄧé👍🎉" {
		if _, r, _ := a.glyph(c, 39); r != c {
			t.Errorf("missing glyph %U", c)
		}
	}
	h := a.book()
	h.Messages = make([]client.Message, maxMessages)
	a.archive = &history{Messages: []client.Message{{ID: "4", Content: "oldest"}}}
	a.cursors = []string{"5"}
	a.db.Minutes = 5
	if a.Interval() != 0 {
		t.Fatal("archive should not poll")
	}
	a.Render()
	a.Tap(936, 1255)
	last := len(a.paginate(h)) - 1
	if a.book() != h || a.page != last || last < 1 || a.busy != "" {
		t.Fatal("cannot return to cached window")
	}
	a.Render()
	a.Tap(936, 1255)
	if a.page != last-1 {
		t.Fatal("did not move one screen")
	}
}
func TestPageBoundaries(t *testing.T) {
	a := sample(t)
	h := a.book()
	for i := range 74 {
		m := h.Messages[i%4]
		m.ID = fmt.Sprint(i + 400)
		m.Timestamp = h.Updated.Add(-time.Duration(1+i) * time.Hour)
		if i%3 == 0 {
			m.Content = strings.Repeat("很長的文字…", 100)
		}
		h.Messages = append(h.Messages, m)
	}
	next := 0
	for i, pg := range a.paginate(h) {
		if pg.start != next || pg.end <= pg.start || h.layout(pg.start, pg.end, nil) > chatEnd-chatTop {
			t.Fatalf("bad page %d", i)
		}
		if a.pageContaining(h, pg.end-1) != i {
			t.Fatal("lost a message at a page boundary")
		}
		next = pg.end
	}
	if next != len(h.Messages) {
		t.Fatal("missing messages")
	}
}

func TestGroupingAndQuickActions(t *testing.T) {
	a := sample(t)
	m := a.book().Messages[0]
	n := m
	n.ID = "102"
	n.Timestamp = m.Timestamp.Add(time.Minute)
	if !joins(m, n) {
		t.Fatal("consecutive messages not grouped")
	}
	n.Reply = &client.Quote{Author: m.Author}
	if joins(m, n) {
		t.Fatal("reply hidden by group")
	}
	n.Reply = nil
	n.Timestamp = m.Timestamp.Add(time.Hour)
	if joins(m, n) {
		t.Fatal("unrelated messages grouped")
	}
	a.Render()
	a.Tap(990, 255)
	if a.screen != "compose" || a.reply != "98" {
		t.Fatal("inline reply did not target original author")
	}
	a.Render()
	a.Tap(987, 467)
	if a.reply != "" {
		t.Fatal("couldn't cancel reply")
	}
	a.Tap(91, 605)
	a.Render()
	a.Tap(70, 913)
	if a.draft != "😀" {
		t.Fatal("emoji keyboard")
	}
}

func TestRailAndFilter(t *testing.T) {
	a := sample(t)
	a.db.Rooms["dm"] = []client.Item{{ID: "7", Name: "Mai"}}
	a.offline = true
	a.move("guilds")
	a.Render()
	a.Tap(75, 77)
	if a.server.ID != "dm" || a.screen != "channels" {
		t.Fatal("DM shortcut")
	}
	a.Render()
	a.Tap(73, 244)
	a.Render()
	if a.server.ID != "20" || a.busy != "" {
		t.Fatal("server switch did not use offline copy")
	}
	a.Tap(344, 213)
	a.Render()
	a.key("R")
	a.key("O")
	a.Render()
	a.Tap(358, 355)
	if a.screen != "messages" || a.room.ID != "40" {
		t.Fatal("live search and open")
	}
	a.Render()
	a.Tap(991, 1364)
	if a.keyboard != "emoji" {
		t.Fatal("emoji shortcut")
	}
}

func TestCategoryToggleAndSearchKeyboard(t *testing.T) {
	a := sample(t)
	fixtureDirectory(a)
	a.move("channels")
	a.Render()
	a.Tap(505, 322)
	if !a.folded["Start here"] {
		t.Fatal("category was not folded")
	}
	a.Render()
	a.Tap(505, 322)
	if a.folded["Start here"] {
		t.Fatal("category was not reopened")
	}
	a.Tap(366, 210)
	a.Render()
	a.Tap(57, 1033)
	if a.filter != "q" || a.screen != "channels" || a.busy != "" {
		t.Fatal("keyboard tap reached the rail")
	}
}
func TestIdentityCache(t *testing.T) {
	a := testApp(t)
	item := client.Item{ID: "88", Icon: "fixture"}
	a.db.Session = "fiction"
	a.offline = true
	a.iconFor(item)
	a.fetchIcons()
	if a.pics.loading {
		t.Fatal("offline mode started icon fetch")
	}
	a.pics.put("guild:88:fixture", portrait("8"))
	if a.iconFor(item) == nil {
		t.Fatal("no cached server art")
	}
	a.db.HideIcons = true
	if a.iconFor(item) != nil {
		t.Fatal("disabled art still shown")
	}
	for i := range 100 {
		a.pics.put(fmt.Sprint(i), nil)
	}
	if len(a.pics.cache) > 72 {
		t.Fatal("identity cache not bounded")
	}
	a.forget()
	if len(a.pics.cache) > 0 {
		t.Fatal("identity cache survived logout")
	}
}

// Feed representative cached pictures and conversations to the real renderer.
// There is deliberately no network and no fixture data in the executable.
func fixtureDirectory(a *App) {
	for i, g := range []string{"Paper & Ink", "Film Club", "夜貓俱樂部", "Kindle Lab", "Sound Transit", "Sketchbook", "Trail Notes", "Midnight Radio"} {
		id := fmt.Sprint(20 + i)
		s := client.Item{ID: id, Name: g}
		if i != 1 && i != 5 {
			p := paper{Gray: image.NewGray(image.Rect(0, 0, 64, 64))}
			p.fill(0, 0, 64, 64, []uint8{17, 17, 68, 0, 85, 0, 51, 102}[i])
			p.icon([]string{"edit", "", "smile", "server", "bolt", "", "image", "inbox"}[i], 32, 32, 39, 255)
			s.Icon = "sample"
			a.pics.put("guild:"+id+":sample", p.Gray)
		}
		if i == 0 {
			a.server = s
			a.db.Servers[0] = s
		} else {
			a.db.Servers = append(a.db.Servers, s)
		}
	}
	a.db.Rooms["20"] = nil
	for i, name := range []string{"announcements", "introductions", "general", "reading-room", "週末計畫", "book-club", "photography", "field-notes", "recommendations", "writing"} {
		row := client.Item{ID: fmt.Sprint(37 + i), Name: name, Category: []string{"Start here", "Start here", "Lounge", "Lounge", "Lounge", "Lounge", "Creative", "Creative", "Creative", "Creative"}[i]}
		a.db.Rooms["20"] = append(a.db.Rooms["20"], row)
	}
	for i, name := range []string{"Robin", "小雨", "Jules", "阿青", "Theo", "Maya", "Jun"} {
		peer := client.Item{ID: fmt.Sprint(60 + i), OwnerID: []string{"4", "3", "5", "6", "1", "7", "8"}[i], Name: name}
		a.db.Rooms["dm"] = append(a.db.Rooms["dm"], peer)
		text := []string{"Sending you the map now.", "約在車站出口，好嗎？", "Those prints turned out so well!", "有空記得傳照片給我～", "Have you read chapter six yet?", "I found a quiet table upstairs.", "What time does the gallery close?"}[i]
		a.db.Books[peer.ID] = &history{Messages: []client.Message{{Content: text, Timestamp: a.book().Updated.Add(-time.Duration(17*i+4) * time.Minute)}}}
	}
}
func TestCache(t *testing.T) {
	db := empty()
	for i := 0; i < 12; i++ {
		db.touch(fmt.Sprint(i))
	}
	if len(db.Books) != maxChannels || db.Books["0"] != nil {
		t.Fatal("cache eviction")
	}
	h := db.touch("11")
	batch := func(start int) []client.Message {
		var ms []client.Message
		for i := 0; i < client.Batch; i++ {
			ms = append(ms, client.Message{ID: fmt.Sprint(start - i)})
		}
		return ms
	}
	h.update(batch(100), false)
	h.update(batch(80), true)
	h.update(batch(105), false)
	if len(h.Messages) != 45 || h.Messages[44].ID != "61" {
		t.Fatal("overlap")
	}
	h.update(batch(400), false)
	if len(h.Messages) != 20 {
		t.Fatal("gap")
	}
	h.update(nil, false)
	if len(h.Messages) != 0 || h.More {
		t.Fatal("empty refresh")
	}
}
func TestPages(t *testing.T) {
	a := sample(t)
	fixtureDirectory(a)
	h := a.book()
	extra := h.Messages[0]
	extra.ID = "102"
	extra.Timestamp = h.Updated
	extra.Content = "Anyone else bringing a sketchbook?"
	extra.Reactions = []client.Reaction{{Emoji: client.Emoji{Name: "👀"}, Count: 2}}
	h.Messages = append([]client.Message{extra}, h.Messages...)
	a.selected = h.Messages[2]
	for _, screen := range []string{"login", "code", "challenge", "remember", "sessionCheck", "unlock", "save", "guilds", "channels", "messages", "detail", "settings", "remove", "compose", "dms"} {
		a.move(screen)
		if screen == "code" {
			a.pending = client.Login{TOTP: true, Backup: true, SMS: true}
			a.selectMethod(client.TOTP)
		}
		if screen == "dms" {
			a.server = dmHome
			a.move("channels")
		}
		if screen == "compose" {
			a.reply = a.selected.ID
			a.edit("draft")
			a.draft = "See you tomorrow! 明天見。"
			a.key("注音")
			a.key("ㄏ")
			a.key("ㄠ")
		}
		a.Render()
		for _, b := range a.buttons {
			if !b.r.In(a.Rect) {
				t.Errorf("%s: target outside screen %v", screen, b.r)
			}
		}
		// Only this test, with fictional data, exports previews on request.
		if os.Getenv("DISCODLE_RENDER_TEST") == "1" {
			if err := os.MkdirAll("../../dist", 0755); err != nil {
				t.Fatal(err)
			}
			f, e := os.Create("../../dist/" + screen + ".png")
			if e != nil {
				t.Fatal(e)
			}
			if err := png.Encode(f, a.Gray); err != nil {
				t.Fatal(err)
			}
			f.Close()
		}
	}
}
