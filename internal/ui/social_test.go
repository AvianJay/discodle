package ui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"discodle/internal/client"
)

const testBits = "2251801961212928" // read, post, files, manage, pins and commands

// club is a server channel with everything new in it: an app, a server tag,
// mentions, headings, emoji alone, an invitation and a private answer.
func club(t *testing.T) *App {
	t.Helper()
	a := sample(t)
	a.db.AccountID = "5"
	a.db.Rooms["20"] = []client.Item{
		{ID: "40", Name: "reading-room", Category: "Clubs", Permissions: testBits, Slow: 10},
		{ID: "41", Name: "read-only", Category: "Clubs", Permissions: "1024"},
		{ID: "42", Name: "announcements", News: true, Permissions: testBits},
	}
	a.db.Rooms["dm"] = []client.Item{{ID: "70", Name: "Robin", OwnerID: "4"}, {ID: "71", Name: "Sketch group", Group: true}}
	a.room = a.db.Rooms["20"][0]
	a.guilds = map[string]*client.Guild{"20": {Item: client.Item{ID: "20", Name: "Paper & Ink"}, About: "A quiet place for books, maps and notebooks.", OwnerID: "6",
		Roles:  []client.Role{{ID: "20", Name: "@everyone"}, {ID: "81", Name: "Librarian", Position: 4, Mention: true}, {ID: "82", Name: "Reader", Position: 1}},
		Boosts: 7, Level: 2, Members: 1284, Online: 96}}
	h := a.book()
	at := h.Updated
	post := func(id, raw string, before time.Duration) client.Message {
		m := readPost(t, strings.Replace(raw, "{", `{"id":"`+id+`","channel_id":"40",`, 1))
		m.Timestamp = at.Add(-before)
		return m
	}
	bot := `"author":{"id":"31","username":"Sketch Club","bot":true,"public_flags":65536}`
	rin := `"author":{"id":"42","username":"rin","global_name":"凜","primary_guild":{"identity_guild_id":"20","identity_enabled":true,"tag":"INKY","badge":"0123456789abcdef0123456789abcdef"}}`
	h.Messages = []client.Message{
		post("209", `{`+rin+`,"content":"😂🎉👍🏻"}`, time.Minute),
		post("208", `{`+bot+`,"type":20,"application_id":"31","application":{"id":"31","name":"Sketch Party"},"interaction_metadata":{"id":"1","type":2,"name":"launch","command_type":4,"user":{"id":"4","username":"Robin"}}}`, 4*time.Minute),
		post("207", `{`+bot+`,"type":20,"application_id":"31","content":"**下次聚會** <t:1781000000:F>","interaction_metadata":{"id":"1","type":2,"name":"event next","command_type":1,"user":{"id":"42","username":"rin","global_name":"凜"}}}`, 8*time.Minute),
		post("206", `{`+rin+`,"content":"## 這週的書單 *斜體也可以*\n- **地圖集** <@5> 帶來\n- ~~舊雜誌~~ `+"`v2`"+` 見 <#42> <@&81>"}`, 12*time.Minute),
	}
	h.pages, h.cards = nil, nil
	a.Clean()
	return a
}

func social(a *App, steps ...authExchange) *authScript {
	s := &authScript{steps: steps}
	s.attach(a)
	a.db.HideIcons, a.db.QuietTyping = true, true
	a.db.Session = "synthetic"
	a.api = a.newClient("synthetic")
	return s
}

func jsonBody(want string) func(*http.Request) bool {
	return func(r *http.Request) bool {
		var got, expected any
		return json.NewDecoder(r.Body).Decode(&got) == nil && json.Unmarshal([]byte(want), &expected) == nil && equalJSON(got, expected)
	}
}

func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestSocialSurfaces(t *testing.T) {
	a := club(t)
	a.db.Session = ""
	renderFixture(t, a, "club")
	if a.latest() != true || len(a.paginate(a.book())) != 1 {
		t.Fatal("the fixture should fit on one page")
	}
	a.typing = []typist{{who: client.User{ID: "4", Username: "Robin"}}}
	private := readPost(t, `{"id":"210","channel_id":"40","flags":64,"author":{"id":"31","username":"Sketch Club","bot":true},"content":"Saved your place for Sunday."}`)
	private.Timestamp = a.book().Updated
	a.receive(private)
	renderFixture(t, a, "club-private")
	a.dismiss("210")
	a.room.Permissions = "1024"
	renderFixture(t, a, "club-read-only")
	a.room = a.db.Rooms["20"][0]

	other := a.book().Messages[0]
	a.openPost(other)
	renderFixture(t, a, "club-detail")
	a.openOptions(other)
	renderFixture(t, a, "club-options")
	a.move("deletePost")
	renderFixture(t, a, "club-delete")

	var p client.Profile
	if json.Unmarshal([]byte(`{"user":{"id":"42","username":"rin","global_name":"凜","primary_guild":{"identity_guild_id":"20","identity_enabled":true,"tag":"INKY"}},
		"user_profile":{"pronouns":"she/her","bio":"紙本書、地圖和**很長的散步**。\nAlways up for a sketch walk. <#42>"},"guild_member":{"nick":"","joined_at":"2024-03-09T10:00:00Z","roles":["82","81"]},
		"badges":[{"description":"HypeSquad Balance"},{"description":"Early Supporter"}],"mutual_guilds":[{"id":"20"}],"mutual_friends_count":3,
		"connected_accounts":[{"type":"github","name":"rin-draws"}]}`), &p) != nil {
		t.Fatal("profile fixture")
	}
	a.move("messages")
	a.sheet.who, a.sheet.profile, a.sheet.profileFrom = p.User.User, &p, "messages"
	a.move("profile")
	renderFixture(t, a, "profile")

	a.move("messages")
	a.sheet.infoFrom = "messages"
	a.sheet.room = &client.Channel{Item: a.room, Topic: "What we read, one page at a time. **每週日**換一本。"}
	a.move("info")
	renderFixture(t, a, "info-channel")
	a.server, a.room = dmHome, a.db.Rooms["dm"][1]
	a.sheet.room = &client.Channel{Item: a.room, OwnerID: "4", Recipients: []client.User{{ID: "4", Username: "Robin"}, {ID: "31", Username: "Sketch Club", Bot: true}, {ID: "42", Username: "rin", Name: "凜"}}}
	renderFixture(t, a, "info-group")

	a = club(t)
	a.db.Session = ""
	for _, m := range a.book().Messages {
		a.sheet.pins.rows = append(a.sheet.pins.rows, client.Pinned{At: m.Timestamp, Message: m})
	}
	a.sheet.pins.from, a.sheet.pins.more = "info", true
	a.move("pins")
	renderFixture(t, a, "pins")

	a.move("messages")
	a.writeNew("")
	for _, k := range "Hi @r" {
		a.key(string(k))
	}
	renderFixture(t, a, "compose-mention")
	a.cmds = map[string][]client.Command{"20": testCommands(t)}
	a.writeNew("")
	a.key("/")
	renderFixture(t, a, "compose-command")
	a.startCommand(a.cmds["20"][0], "", "")
	a.command.values["city"], a.command.shown["city"] = json.RawMessage(`"台北"`), "台北"
	renderFixture(t, a, "command")
	a.fillIn(0)
	renderFixture(t, a, "command-argument")
	a.move("command")
	a.fillIn(2)
	renderFixture(t, a, "command-choice")
	a.openApps(client.MessageCommand, "209", "")
	renderFixture(t, a, "apps")

	own := a.book().Messages[0]
	own.Author, own.Content = client.User{ID: "5", Username: "Jules"}, strings.Repeat("一段比較長的文字，用來看輸入框怎麼變大。", 9)
	a.optionsFrom = "detail"
	a.move("messages")
	a.editPost(own)
	a.Render()
	a.Tap(420, 420)
	renderFixture(t, a, "compose-edit")
}

func testCommands(t *testing.T) []client.Command {
	t.Helper()
	return []client.Command{
		{ID: "1", App: "31", AppName: "Weather", Version: "1", Kind: 1, Name: "weather", Title: "/weather", About: "The forecast for a city.", Options: []client.Param{
			{Type: client.OptString, Name: "city", Title: "city", About: "Where", Required: true, Complete: true},
			{Type: client.OptInteger, Name: "days", Title: "days", About: "How many days to show"},
			{Type: client.OptString, Name: "unit", Title: "unit", About: "How to write it", Choices: []client.Choice{{Title: "攝氏 °C", Value: json.RawMessage(`"c"`)}, {Title: "華氏 °F", Value: json.RawMessage(`"f"`)}}},
			{Type: client.OptBool, Name: "wind", Title: "wind"},
			{Type: client.OptUser, Name: "for", Title: "for", About: "Whom to tell"},
		}},
		{ID: "2", App: "31", AppName: "Weather", Version: "1", Kind: 1, Name: "alert", Title: "/alert on", About: "Tell me when it rains."},
		{ID: "3", App: "32", AppName: "Sketch Club", Version: "1", Kind: 1, Name: "walk", Title: "/walk next", About: "When and where the next sketch walk starts."},
		{ID: "4", App: "32", AppName: "Sketch Club", Version: "1", Kind: 3, Name: "Translate", Title: "Translate"},
		{ID: "5", App: "32", AppName: "Sketch Club", Version: "1", Kind: 2, Name: "Greet", Title: "Greet"},
		{ID: "6", App: "33", AppName: "Reading List", Version: "1", Kind: 1, Name: "book", Title: "/book add", About: "Put a book on the list."},
		{ID: "7", App: "33", AppName: "Reading List", Version: "1", Kind: 1, Name: "book", Title: "/book find", About: "Look for a book on the list."},
	}
}

func typeKeys(a *App, s string) {
	for _, c := range s {
		k := string(c)
		if k == " " {
			k = "Space"
		}
		a.key(k)
	}
}

func TestCaret(t *testing.T) {
	a := club(t)
	a.writeNew("")
	typeKeys(a, "hello")
	a.moveCaret(2)
	typeKeys(a, "X")
	if a.draft != "heX" || a.tail != "llo" {
		t.Fatalf("typed at the wrong place: %q %q", a.draft, a.tail)
	}
	a.key("DEL")
	if text, _ := a.wire(); text != "hello" {
		t.Fatal("deleted on the wrong side")
	}
	a.moveCaret(99)
	a.add("👨‍👩‍👧")
	a.add("🇹🇼")
	a.key("DEL")
	a.key("DEL")
	if a.draft != "hello" {
		t.Fatalf("an emoji went in parts, leaving %q", a.draft)
	}
	// The word being composed goes in before the caret moves away from it.
	a.moveCaret(5)
	a.key("注音")
	for _, k := range "ㄋㄧˇ" {
		a.key(string(k))
	}
	a.moveCaret(0)
	if text := a.draft + a.tail; a.draft != "" || !strings.HasPrefix(text, "hello") || len(text) <= 5 {
		t.Fatalf("composition lost: %q", text)
	}
	// A tap goes to the nearest gap between two characters, in any line.
	a.writeNew("")
	a.draft = "first line\nsecond 行\nthird"
	a.Render()
	rows := a.editRows(a.draft, 35, 711)
	if len(rows) != 3 || a.draft[rows[1].start:rows[1].end] != "second 行" {
		t.Fatalf("wrong lines %v", rows)
	}
	a.Tap(159+a.width("sec", 35)+2, 580)
	if a.draft != "first line\nsec" {
		t.Fatalf("caret went to %q", a.draft)
	}
	a.Render()
	a.Tap(860, 520)
	if a.draft != "first line" {
		t.Fatalf("end of a line became %q", a.draft)
	}
	// Every wrapped line starts where the previous one ended.
	text := strings.Repeat("一段很長的文字 with words and 👨‍👩‍👧 emoji ", 12)
	next := 0
	for _, r := range a.editRows(text, 35, 711) {
		if r.start != next || r.end <= r.start || a.width(text[r.start:r.end], 35) > 711 {
			t.Fatalf("bad line %v", r)
		}
		next = r.end
	}
	if next != len(text) {
		t.Fatal("text lost at the end")
	}
	// A text longer than the box can be walked through from its end.
	a.writeNew("")
	a.draft = text
	for range 30 {
		a.Render()
		if a.draft == "" {
			break
		}
		a.Tap(160, boxFoot-46-unsentRow*boxLines+30)
	}
	if a.draft != "" || a.tail != text {
		t.Fatal("could not reach the start of a long text")
	}
}

func TestMentionPicks(t *testing.T) {
	a := club(t)
	titles := func() (out []string) {
		for _, p := range a.picks() {
			out = append(out, p.title)
		}
		return
	}
	for text, want := range map[string]string{
		"Hi @r":     "凜 Robin",
		"@":         "凜 Sketch Club Robin",
		"@jul":      "", // this account itself
		"@lib":      "@Librarian",
		"@reader":   "", // not mentionable
		"mail a@r":  "",
		"see #an":   "announcements",
		"#":         "reading-room read-only announcements",
		"@r ":       "",
		"大家@rob":    "Robin",
		"<@4":       "",
		"/weather":  "",
		"no @x yet": "",
	} {
		a.writeNew("")
		a.draft = text
		if got := strings.Join(titles(), " "); got != want {
			t.Errorf("%q offered %q, want %q", text, got, want)
		}
	}
	pick := func(typed, title string) {
		t.Helper()
		typeKeys(a, typed)
		for _, p := range a.picks() {
			if p.title == title {
				a.take(p)
				return
			}
		}
		t.Fatalf("%q did not offer %s", typed, title)
	}
	a.writeNew("")
	pick("Hi @r", "凜")
	pick("and @lib", "@Librarian")
	pick("in #ann", "announcements")
	typeKeys(a, "@Robin")
	text, pings := a.wire()
	if a.draft != "Hi @凜 and @Librarian in #announcements @Robin" || text != "Hi <@42> and <@&81> in <#42> @Robin" ||
		strings.Join(pings.Users, " ") != "42" || strings.Join(pings.Roles, " ") != "81" {
		t.Fatalf("sent as %q, notifying %+v", text, pings)
	}
	// A name that was changed afterwards means nobody any more.
	a.draft = strings.ReplaceAll(a.draft, "@Librarian", "@Librarians")
	if text, pings = a.wire(); strings.Contains(text, "<@&") || pings.Roles != nil {
		t.Fatal("a longer word still notified the role")
	}
	rest := social(a, authExchange{path: "/channels/40/messages", status: 200, reply: `{"id":"300","author":{"id":"5"},"content":"x"}`, check: jsonBody(
		`{"content":"<@42>, hi","allowed_mentions":{"parse":[],"users":["42"],"replied_user":true},"message_reference":{"channel_id":"40","message_id":"209","fail_if_not_exists":true}}`)})
	a.selected = a.book().Messages[0]
	a.writeNew("209")
	a.Render()
	a.Tap(850, 465) // Notify: on
	if !a.db.PingReplies {
		t.Fatal("the reply switch did not turn on")
	}
	pick("@r", "凜")
	a.key("DEL")
	typeKeys(a, ", hi")
	a.post()
	rest.finish(t, a, "messages")
	if a.draft != "" || a.labels != nil || a.book().Messages[0].ID != "300" {
		t.Fatal("the text stayed behind after sending")
	}
}

func TestMemberSearch(t *testing.T) {
	a := club(t)
	a.db.Session = "synthetic"
	a.db.QuietTyping = true
	stream := localLive(t, a)
	a.OnLive(client.LiveEvent{Kind: "CONNECTED", Session: "s"}, true)
	a.live.refresh = false
	a.writeNew("")
	typeKeys(a, "@me")
	if len(stream.searches) != 4 || stream.searches[0] != "m" || stream.searches[2] != "me" {
		t.Fatalf("searched for %q", stream.searches)
	}
	found := client.LiveEvent{Kind: "MEMBERS", Nonce: stream.searches[3], People: []client.User{{ID: "77", Username: "mei", Name: "美美"}}}
	stale := found
	stale.Nonce = "other"
	if a.OnLive(stale, true) || len(a.picks()) != 0 {
		t.Fatal("took in an answer nobody asked for")
	}
	if !a.OnLive(found, true) || len(a.picks()) != 1 || a.picks()[0].title != "美美" {
		t.Fatal("the person found was not offered")
	}
	a.take(a.picks()[0])
	if text, pings := a.wire(); text != "<@77> " || len(pings.Users) != 1 {
		t.Fatalf("mentioned as %q", text)
	}
}

// What is offered follows from whose post it is and what the server allows.
func TestPostPermissions(t *testing.T) {
	a := club(t)
	mine := client.Message{ID: "1", Author: client.User{ID: "5"}}
	theirs := client.Message{ID: "2", Author: client.User{ID: "4"}}
	with := func(m client.Message, change func(*client.Message)) client.Message { change(&m); return m }
	const read, post, manage, pin = "1024", "3072", "11264", "2251799813688320"
	for name, tc := range map[string]struct {
		m                        client.Message
		guild, perms             string
		reply, edit, pin, delete bool
	}{
		"own post":                {mine, "20", post, true, true, false, true},
		"own post, may only read": {mine, "20", read, false, true, false, true},
		"other post":              {theirs, "20", post, true, false, false, false},
		"other post, moderator":   {theirs, "20", manage, true, false, true, true},
		"other post, may pin":     {theirs, "20", pin, true, false, true, false},
		"list from an old copy":   {theirs, "20", "", true, false, false, false},
		"own post, old copy":      {mine, "20", "", true, true, false, true},
		"own post in a DM":        {mine, "dm", "", true, true, true, true},
		"other post in a DM":      {theirs, "dm", "", true, false, true, false},
		"own voice message":       {with(mine, func(m *client.Message) { m.Flags = client.FlagVoice }), "20", post, true, false, false, true},
		"own poll":                {with(mine, func(m *client.Message) { m.Poll = &client.Poll{} }), "20", post, true, false, false, true},
		"own forward":             {with(mine, func(m *client.Message) { m.Flags = client.FlagHasSnapshot }), "20", post, true, false, false, true},
		"webhook with that ID":    {with(mine, func(m *client.Message) { m.WebhookID = "5" }), "20", post, true, false, false, false},
		"private answer":          {with(theirs, func(m *client.Message) { m.Flags = client.FlagEphemeral }), "20", manage, false, false, false, false},
		"someone joined":          {with(theirs, func(m *client.Message) { m.Type = 7 }), "20", manage, false, false, false, true},
		"started a call":          {with(mine, func(m *client.Message) { m.Type = 3 }), "dm", "", false, false, false, false},
		"auto-moderation, own":    {with(mine, func(m *client.Message) { m.Type = 24 }), "20", post, false, false, false, false},
		"auto-moderation, mod":    {with(theirs, func(m *client.Message) { m.Type = 24 }), "20", manage, false, false, false, true},
	} {
		a.server.ID, a.room.Permissions = tc.guild, tc.perms
		if a.canReply(tc.m) != tc.reply || a.canEdit(tc.m) != tc.edit || a.canPin(tc.m) != tc.pin || a.canDelete(tc.m) != tc.delete {
			t.Errorf("%s: reply %t, edit %t, pin %t, delete %t", name, a.canReply(tc.m), a.canEdit(tc.m), a.canPin(tc.m), a.canDelete(tc.m))
		}
	}
	a.db.AccountID = "" // An old copy does not say whose it is until it syncs.
	if a.mine(client.Message{}) {
		t.Fatal("claimed a post without an author")
	}
	a = club(t)
	a.room.Permissions = read
	a.writeNew("")
	if a.screen != "messages" || a.notice == "" {
		t.Fatal("opened the keyboard where posting is not allowed")
	}
	for _, b := range func() []target { a.notice = ""; a.Render(); return a.buttons }() {
		if b.r.Min.Y > 1290 {
			t.Fatal("the message field still works")
		}
	}
}

func TestEditPost(t *testing.T) {
	a := club(t)
	own := readPost(t, `{"id":"205","channel_id":"40","author":{"id":"5","username":"Jules"},"content":"Ask <@42> in <#42> <:cat:90>","mentions":[{"id":"42","username":"rin","global_name":"凜"}],"reactions":[{"emoji":{"name":"🎉"},"count":2}]}`)
	own.Timestamp = a.book().Updated.Add(-time.Hour)
	a.book().Messages = append(a.book().Messages, own)
	rest := social(a)
	a.openPost(own)
	a.openOptions(own)
	a.editPost(own)
	if a.draft != "Ask @凜 in #announcements :cat:" || a.editing != "205" {
		t.Fatalf("editing %q", a.draft)
	}
	a.post()
	if a.busy != "" || a.notice == "" {
		t.Fatal("sent an edit that changes nothing")
	}
	typeKeys(a, "!")
	rest.steps = []authExchange{{path: "/channels/40/messages/205", status: 403, reply: `{"code":50005}`}}
	a.post()
	rest.finish(t, a, "compose")
	if a.offline || a.draft == "" || !strings.Contains(a.notice, "edit") {
		t.Fatal("a refused edit lost the text or the connection")
	}
	rest.steps = []authExchange{{path: "/channels/40/messages/205", status: 200, check: func(r *http.Request) bool {
		return r.Method == "PATCH" && jsonBody(`{"content":"Ask <@42> in <#42> <:cat:90>!","allowed_mentions":{"parse":[],"users":["42"],"replied_user":false}}`)(r)
	}, reply: `{"id":"205","channel_id":"40","author":{"id":"5","username":"Jules"},"content":"Ask <@42> in <#42> <:cat:90>!","edited_timestamp":"2026-06-06T09:00:00Z","timestamp":"2026-06-06T08:00:00Z"}`}}
	a.post()
	rest.finish(t, a, "messages")
	got := a.book().Messages[4]
	if got.ID != "205" || !strings.HasSuffix(got.Content, "!") || got.Edited == nil || len(got.Reactions) != 1 || a.editing != "" {
		t.Fatalf("the edited post was not taken over: %+v", got)
	}
	// Two people of the same name cannot both be shown by it.
	twin := own
	twin.Content = "<@42> <@43>"
	twin.Mentions = []client.User{{ID: "42", Username: "sam"}, {ID: "43", Username: "sam"}}
	a.editPost(twin)
	if text, _ := a.wire(); text != twin.Content {
		t.Fatalf("editing would change %q to %q", twin.Content, text)
	}
	a.move("messages")
	a.editPost(a.book().Messages[0])
	if a.screen != "messages" {
		t.Fatal("someone else's post can be edited")
	}
}

func TestDeleteAndPin(t *testing.T) {
	a := club(t)
	rest := social(a)
	m := a.book().Messages[0]
	a.openPost(m)
	a.Render()
	a.Tap(884, 75)
	if a.screen != "post" {
		t.Fatal("no way to the options")
	}
	rest.steps = []authExchange{{path: "/channels/40/messages/pins/209", status: 204, check: func(r *http.Request) bool { return r.Method == "PUT" }}}
	a.Render()
	a.Tap(400, 362+3*122+50)
	rest.finish(t, a, "post")
	if !a.selected.Pinned || !a.book().Messages[0].Pinned || a.notice != "Message pinned." {
		t.Fatal("pin not taken over")
	}
	a.sheet.pins.rows = []client.Pinned{{Message: a.selected}}
	rest.steps = []authExchange{{path: "/channels/40/messages/pins/209", status: 204, check: func(r *http.Request) bool { return r.Method == "DELETE" }}}
	a.Tap(400, 362+3*122+50)
	rest.finish(t, a, "post")
	if a.selected.Pinned || len(a.sheet.pins.rows) != 0 {
		t.Fatal("unpin not taken over")
	}
	a.Tap(400, 362+5*122+50)
	if a.screen != "deletePost" {
		t.Fatal("deleting must ask first")
	}
	a.Render()
	a.Tap(536, 1080) // Cancel
	if a.screen != "post" || len(a.book().Messages) != 4 {
		t.Fatal("cancel did something else")
	}
	a.move("deletePost")
	a.Render()
	rest.steps = []authExchange{{path: "/channels/40/messages/209", status: 403, reply: `{}`}}
	a.Tap(536, 950)
	rest.finish(t, a, "deletePost")
	if a.offline || a.notice == "" || len(a.book().Messages) != 4 {
		t.Fatal("a refusal removed the post or the connection")
	}
	rest.steps = []authExchange{{path: "/channels/40/messages/209", status: 204, check: func(r *http.Request) bool { return r.Method == "DELETE" }}}
	a.Tap(536, 950)
	rest.finish(t, a, "messages")
	if len(a.book().Messages) != 3 || a.book().Messages[0].ID != "208" {
		t.Fatal("the deleted post is still there")
	}
}

func TestProfileAndInfo(t *testing.T) {
	a := club(t)
	rest := social(a)
	const profile = `{"user":{"id":"42","username":"rin","global_name":"凜"},"user_profile":{"bio":"hi"},"guild_member":{"nick":"凜凜","roles":["81"]},"mutual_guilds":[]}`
	const guild = `{"id":"20","name":"Paper & Ink","roles":[{"id":"81","name":"Librarian"}],"approximate_member_count":9}`
	// A role that nothing here can name is looked up once, quietly.
	a.guilds = nil
	rest.steps = []authExchange{{path: "/guilds/20", status: 200, reply: guild}}
	a.Render()
	if a.busy != "auto" {
		t.Fatal("the role was not looked up")
	}
	rest.finish(t, a, "messages")
	if a.busy != "" || a.db.Roles["81"] != "Librarian" || a.nameOf('&', "", "81") != "Librarian" {
		t.Fatal("the role still has no name")
	}
	a.guilds = nil // The next visit: its name is in the encrypted copy.
	rest.steps = []authExchange{{path: "/users/42/profile", status: 200, reply: profile, check: func(r *http.Request) bool { return r.URL.Query().Get("guild_id") == "20" }},
		{path: "/guilds/20", status: 200, reply: guild}}
	a.Render()
	a.Tap(170, chatTop+dayGap+20) // the name above the oldest post
	rest.finish(t, a, "profile")
	if a.sheet.who.Display() != "凜凜" || a.roleNames("20", []string{"81"}) != "Librarian" {
		t.Fatal("profile not filled in")
	}
	a.Tap(64, 75)
	if a.screen != "messages" {
		t.Fatal("back did not return to the conversation")
	}
	// No shared server and not a friend: nothing is wrong with the session.
	rest.steps = []authExchange{{path: "/users/4/profile", status: 403, reply: `{"code":50001}`}}
	a.openMember("4")
	rest.finish(t, a, "profile")
	if a.offline || a.notice == "" || a.sheet.who.Display() != "Robin" {
		t.Fatal("a private profile looked like a lost connection")
	}
	a.move("messages")
	rest.steps = []authExchange{{path: "/channels/40", status: 200, reply: `{"id":"40","type":0,"topic":"maps"}`}, {path: "/guilds/20", status: 200, reply: guild}}
	a.Render()
	a.Tap(300, 70)
	rest.finish(t, a, "info")
	if a.sheet.room == nil || a.sheet.room.Topic != "maps" || a.guilds["20"].Members != 9 {
		t.Fatal("channel info not filled in")
	}
	rest.steps = []authExchange{{path: "/channels/40/messages/pins", status: 200, reply: `{"items":[{"pinned_at":"2026-01-02T00:00:00Z","message":{"id":"9","channel_id":"40","author":{"id":"4","username":"Robin"},"content":"old map","timestamp":"2026-01-01T00:00:00Z"}}],"has_more":true}`}}
	a.Tap(536, 1365)
	rest.finish(t, a, "pins")
	rest.steps = []authExchange{{path: "/channels/40/messages/pins", status: 200, reply: `{"items":[],"has_more":false}`, check: func(r *http.Request) bool { return strings.HasPrefix(r.URL.Query().Get("before"), "2026-01-02") }}}
	a.Tap(950, 1374)
	rest.finish(t, a, "pins")
	if len(a.sheet.pins.rows) != 1 || a.sheet.pins.more {
		t.Fatal("pins lost")
	}
	a.Tap(400, 230)
	if a.screen != "detail" || a.selected.Content != "old map" || !a.selected.Pinned {
		t.Fatal("pinned post did not open")
	}
	a.Render()
	a.Tap(64, 75)
	if a.screen != "pins" {
		t.Fatal("back left the list of pins")
	}
	// A one-to-one conversation leads to the person.
	a.server, a.room = dmHome, a.db.Rooms["dm"][0]
	a.db.touch(a.room.ID)
	rest.steps = []authExchange{{path: "/channels/70", status: 200, reply: `{"id":"70","type":1}`}}
	a.move("messages")
	a.openInfo()
	rest.finish(t, a, "info")
	rest.steps = []authExchange{{path: "/users/4/profile", status: 200, reply: `{"user":{"id":"4","username":"Robin"}}`, check: func(r *http.Request) bool { return !r.URL.Query().Has("guild_id") }}}
	a.Tap(800, 1365)
	rest.finish(t, a, "profile")
}

func typingEvent(id, name string) client.LiveEvent {
	return client.LiveEvent{Kind: "TYPING_START", GuildID: "20", ChannelID: "40", People: []client.User{{ID: id, Username: name}}}
}

func TestTypingLine(t *testing.T) {
	a := club(t)
	a.db.Session = "synthetic"
	localLive(t, a)
	a.OnLive(client.LiveEvent{Kind: "CONNECTED", Session: "s"}, true)
	a.live.refresh = false
	status := func() string { return a.chatStatus(a.book(), 1) }
	quiet := status()
	if !a.OnLive(typingEvent("4", ""), true) || status() != trf("%s is typing…", "Robin") {
		t.Fatalf("got %q", status())
	}
	if a.OnLive(typingEvent("4", "Robin"), true) {
		t.Fatal("repainted for someone who goes on writing")
	}
	if a.OnLive(typingEvent("5", "Jules"), true) {
		t.Fatal("showed this account to itself")
	}
	away := typingEvent("6", "阿青")
	away.ChannelID = "41"
	if a.OnLive(away, true) {
		t.Fatal("showed another channel")
	}
	if !a.OnLive(typingEvent("6", "阿青"), true) || status() != trf("%s and %s are typing…", "Robin", "阿青") {
		t.Fatalf("got %q", status())
	}
	a.OnLive(typingEvent("9", ""), true)
	if status() != trf("%d people are typing…", 3) {
		t.Fatalf("got %q", status())
	}
	// Their post ends it, without a repaint of its own.
	e := push("40", "300")
	e.GuildID, e.NewMessage.GuildID, e.NewMessage.Author = "20", "20", client.User{ID: "4", Username: "Robin"}
	if a.OnLive(e, true) || len(a.typing) != 2 {
		t.Fatal("still typing after the post")
	}
	due := a.ChoreDue()
	if due == nil || due != a.ChoreDue() {
		t.Fatal("no single timer for the end of it")
	}
	a.typing[0].until = time.Now().Add(-time.Second)
	if !a.expireTyping() || len(a.typing) != 1 {
		t.Fatal("did not expire")
	}
	a.typing[0].until = time.Now().Add(-time.Second)
	if !a.expireTyping() || quiet == "" || status() != quiet {
		t.Fatal("the line did not go away")
	}
	a.never("typing")
	if a.ChoreDue() != nil {
		t.Fatal("an idle page keeps a timer")
	}
	a.db.NoTyping = true
	if a.OnLive(typingEvent("4", "Robin"), true) || len(a.typing) != 0 {
		t.Fatal("shown although switched off")
	}
	a.db.NoTyping = false
	a.OnLive(typingEvent("4", "Robin"), true)
	a.enter(a.db.Rooms["20"][1])
	if len(a.typing) != 0 {
		t.Fatal("followed into another channel")
	}
}

func TestShareTyping(t *testing.T) {
	a := club(t)
	rest := social(a)
	a.db.QuietTyping = false
	typing := authExchange{path: "/channels/40/typing", status: 204, check: func(r *http.Request) bool { return r.Method == "POST" }}
	a.writeNew("")
	if a.busy != "" {
		t.Fatal("announced before anything was typed")
	}
	rest.steps = []authExchange{typing}
	a.key("h")
	if a.busy != "auto" || a.feedback() != "" {
		t.Fatal("not announced, or not quietly")
	}
	a.key("e") // Typing goes on while it is under way.
	rest.finish(t, a, "compose")
	a.key("y")
	if a.busy != "" || a.draft != "hey" {
		t.Fatal("announced again within nine seconds")
	}
	a.sharedTyping = time.Now().Add(-typingEvery)
	rest.steps = []authExchange{{path: "/channels/40/typing", status: 403, reply: `{}`}}
	a.key("!")
	rest.finish(t, a, "compose")
	if a.offline || a.notice != "" {
		t.Fatal("a failure was reported")
	}
	quiet := func(name string) {
		t.Helper()
		a.sharedTyping = time.Time{}
		a.key("x")
		if a.busy != "" {
			t.Fatal("announced " + name)
		}
	}
	a.db.QuietTyping = true
	quiet("although switched off")
	a.db.QuietTyping, a.draft, a.cmds = false, "/", map[string][]client.Command{"20": {}}
	quiet("a command")
	a.draft, a.editing = "", "205"
	quiet("an edit")
	a.editing, a.offline = "", true
	quiet("without a connection")
}

func TestPrivatePosts(t *testing.T) {
	a := club(t)
	a.db.Session = "synthetic"
	localLive(t, a)
	a.OnLive(client.LiveEvent{Kind: "CONNECTED", Session: "s"}, true)
	a.live.refresh = false
	event := func(kind, content string, flags uint64) client.LiveEvent {
		m := &client.Message{ID: "250", ChannelID: "40", Author: client.User{ID: "31", Username: "Sketch Club", Bot: true},
			Timestamp: a.book().Updated, Content: content, Flags: client.FlagEphemeral | flags}
		return client.LiveEvent{Kind: kind, GuildID: "20", ChannelID: "40", MessageID: "250", NewMessage: m}
	}
	if a.OnLive(event("MESSAGE_CREATE", "", client.FlagLoading), true) || !a.FlushLive() || a.busy != "" {
		t.Fatal("no single repaint, or a download")
	}
	h := a.book()
	a.paginate(h)
	if len(h.Messages) != 4 || len(h.view) != 5 || h.view[0].ID != "250" || messageText(h.view[0]) != trf("%s is thinking…", "Sketch Club") {
		t.Fatal("the private answer is not on display, or in the cache")
	}
	a.OnLive(event("MESSAGE_UPDATE", "All set.", 0), true)
	a.FlushLive()
	a.paginate(h)
	if len(h.view) != 5 || h.view[0].Content != "All set." || !h.cards[0].whisper {
		t.Fatal("the answer did not replace the placeholder")
	}
	stored, err := json.Marshal(a.db)
	if err != nil || strings.Contains(string(stored), "All set.") {
		t.Fatal("a private post reached the saved copy")
	}
	a.openPost(h.view[0])
	a.Render()
	a.openOptions(a.selected)
	a.Render()
	for _, m := range h.Messages {
		if m.ID == "250" {
			t.Fatal("cached after all")
		}
	}
	// Older pages still open at the right post with one more on display.
	a.move("messages")
	if a.pageContaining(h, 3) != len(a.paginate(h))-1 {
		t.Fatal("the page of the oldest post moved")
	}
	a.dismiss("250")
	if a.paginate(h); len(h.view) != 4 {
		t.Fatal("not dismissed")
	}
	a.OnLive(event("MESSAGE_CREATE", "again", 0), true)
	a.enter(a.db.Rooms["20"][1])
	if h.private != nil {
		t.Fatal("kept after leaving the channel")
	}
}

func TestCommandFlow(t *testing.T) {
	a := club(t)
	rest := social(a)
	localLive(t, a)
	a.OnLive(client.LiveEvent{Kind: "CONNECTED", Session: "window"}, true)
	a.live.refresh = false
	rest.steps = []authExchange{{path: "/guilds/20/application-command-index", status: 200, reply: `{"applications":[{"id":"31","name":"Weather"}],"application_commands":[
		{"id":"1","application_id":"31","version":"11","name":"weather","description":"Forecast","options":[{"type":3,"name":"city","required":true,"autocomplete":true},{"type":6,"name":"for"},{"type":5,"name":"wind"}]},
		{"id":"2","application_id":"31","version":"12","name":"wave"},{"id":"3","application_id":"31","version":"13","type":3,"name":"Translate"}]}`}}
	a.writeNew("")
	a.key("/")
	if a.busy == "" || a.picks() != nil {
		t.Fatal("the commands were not asked for")
	}
	rest.finish(t, a, "compose")
	typeKeys(a, "we")
	if p := a.picks(); len(p) != 1 || p[0].title != "/weather" || a.busy != "" {
		t.Fatalf("offered %v", p)
	}
	a.Render()
	a.Tap(300, 190)
	if a.screen != "command" || a.draft != "" {
		t.Fatal("the command did not open")
	}
	a.Render()
	a.Tap(780, 1350)
	if a.busy != "" || a.notice == "" {
		t.Fatal("ran without a required value")
	}
	a.Tap(400, 380)
	if a.screen != "argument" {
		t.Fatal("the option did not open")
	}
	typeKeys(a, "tai")
	var asked map[string]any
	rest.steps = []authExchange{{path: "/interactions", status: 204, check: func(r *http.Request) bool {
		return json.NewDecoder(r.Body).Decode(&asked) == nil && asked["type"] == 4.0 && asked["session_id"] == "window"
	}}}
	a.Render()
	a.Tap(536, 415)
	rest.finish(t, a, "argument")
	nonce, _ := asked["nonce"].(string)
	if a.OnLive(client.LiveEvent{Kind: "SUGGESTIONS", Nonce: "x", Choices: []client.Choice{{Title: "?"}}}, true) ||
		!a.OnLive(client.LiveEvent{Kind: "SUGGESTIONS", Nonce: nonce, Choices: []client.Choice{{Title: "台北市", Value: json.RawMessage(`"tpe"`)}}}, true) {
		t.Fatal("suggestions did not arrive")
	}
	a.Render()
	a.Tap(300, 370)
	if a.screen != "command" || string(a.command.values["city"]) != `"tpe"` || a.command.shown["city"] != "台北市" {
		t.Fatal("suggestion not taken")
	}
	a.Render()
	a.Tap(400, 380+116)
	typeKeys(a, "ri")
	a.Render()
	a.Tap(300, 370)
	if string(a.command.values["for"]) != `"42"` {
		t.Fatalf("picked %s", a.command.values["for"])
	}
	for _, want := range []string{"true", "false", "", "true"} {
		a.Render()
		a.Tap(400, 380+2*116)
		if string(a.command.values["wind"]) != want {
			t.Fatalf("switch shows %q, want %q", a.command.values["wind"], want)
		}
	}
	var ran map[string]any
	rest.steps = []authExchange{{path: "/interactions", status: 204, check: func(r *http.Request) bool {
		if json.NewDecoder(r.Body).Decode(&ran) != nil {
			return false
		}
		data, _ := ran["data"].(map[string]any)
		want := `[{"type":3,"name":"city","value":"tpe"},{"type":6,"name":"for","value":"42"},{"type":5,"name":"wind","value":true}]`
		var options any
		json.Unmarshal([]byte(want), &options)
		return ran["type"] == 2.0 && ran["session_id"] == "window" && equalJSON(data["options"], options)
	}}}
	a.Render()
	a.Tap(780, 1350)
	rest.finish(t, a, "messages")
	if a.awaiting == nil || a.chatStatus(a.book(), 1) != trf("Waiting for %s…", "Weather") {
		t.Fatal("does not say what it waits for")
	}
	nonce, _ = ran["nonce"].(string)
	form := &client.Modal{ID: "9", ChannelID: "40", GuildID: "20", CustomID: "f", Title: "Where to?", Application: client.Item{ID: "31", Name: "Weather"},
		Components: []client.Component{{Type: 1, Components: []client.Component{{Type: 4, CustomID: "t", Style: 1, Label: "Town"}}}}}
	if !a.OnLive(client.LiveEvent{Kind: "INTERACTION_MODAL_CREATE", ChannelID: "40", Nonce: nonce, Form: form}, true) || a.screen != "modal" || a.awaiting != nil {
		t.Fatal("the form did not open")
	}
	a.answers["t"] = "台北"
	rest.steps = []authExchange{{path: "/interactions", status: 204, check: func(r *http.Request) bool {
		return json.NewDecoder(r.Body).Decode(&ran) == nil && ran["type"] == 5.0 && ran["session_id"] == "window"
	}}}
	a.sendForm()
	rest.finish(t, a, "messages")
	nonce, _ = ran["nonce"].(string)
	if !a.OnLive(client.LiveEvent{Kind: "INTERACTION_FAILURE", Nonce: nonce}, true) || a.notice != trf("%s did not respond.", "Weather") {
		t.Fatalf("failure reads %q", a.notice)
	}
	// Success needs no words: the answer itself is on its way.
	a.notice = ""
	a.expect("n", "31", "Weather")
	if !a.OnLive(client.LiveEvent{Kind: "INTERACTION_SUCCESS", Nonce: "n"}, true) || a.awaiting != nil || a.notice != "" || a.ChoreDue() != nil {
		t.Fatal("success left something behind")
	}
	a.expect("n", "31", "Weather")
	for i := range a.chores.list {
		a.chores.list[i].at = time.Now().Add(-time.Second)
	}
	if !a.RunChores() || a.awaiting != nil || a.notice == "" {
		t.Fatal("waits for ever")
	}
	// A menu command goes out for the post it was opened on.
	a.openPost(a.book().Messages[0])
	a.openApps(client.MessageCommand, a.selected.ID, "")
	a.Render()
	a.Tap(300, 290)
	rest.steps = []authExchange{{path: "/interactions", status: 204, check: func(r *http.Request) bool {
		ran = nil
		json.NewDecoder(r.Body).Decode(&ran)
		data, _ := ran["data"].(map[string]any)
		return data["target_id"] == "209" && data["name"] == "Translate"
	}}}
	a.runCommand()
	rest.finish(t, a, "messages")
	a.pauseLive()
	if a.live.session != "" {
		t.Fatal("a closed connection still has a session")
	}
}
