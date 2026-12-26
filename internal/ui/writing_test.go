package ui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"discodle/internal/client"
	"discodle/internal/vault"
)

func TestDraftsStayWithTheirConversation(t *testing.T) {
	a := club(t)
	a.offline = true
	m := a.book().Messages[0]
	a.selected = m
	a.writeNew(m.ID)
	a.insertStand(personPick(m.Author).stand)
	a.add("先看後面")
	a.moveCaret(len("@凜 先看"))
	a.closeCompose()
	if a.screen != "messages" || a.draft != "" || !shows(a, tr("Draft")) {
		t.Fatal("closed editor didn't leave a draft")
	}
	// A session draft must not leak into an unrelated snapshot write.
	if data, err := json.Marshal(a.db); err != nil || strings.Contains(string(data), "先看") {
		t.Fatal("saved a draft without permission")
	}
	a.db.touch("42").Messages = []client.Message{{ID: "501"}}
	a.enter(a.db.Rooms["20"][2])
	a.writeNew("")
	if a.draft+a.tail != "" || a.reply != "" || a.labels != nil {
		t.Fatal("draft followed to another channel")
	}
	a.add("other")
	a.closeCompose()
	a.enter(a.db.Rooms["20"][0])
	a.writeNew("")
	text, pings := a.wire()
	if text != "<@42> 先看後面" || a.tail != "後面" || !slices.Equal(pings.Users, []string{"42"}) ||
		a.reply != m.ID || a.selected.Author.Display() != "凜" {
		t.Fatal("lost the reply, selection or caret")
	}
	a.closeCompose()
	// An edit has its own lifetime. Cancel doesn't modify the draft.
	a.editPost(client.Message{ID: "503", Content: "published", Author: client.User{ID: "5"}})
	a.add(" edit")
	a.closeCompose()
	a.selected = a.book().Messages[1]
	a.writeNew(a.selected.ID)
	if a.reply != "208" || a.draft != "@凜 先看" {
		t.Fatal("explicit reply failed to retarget a draft")
	}
	a.Render()
	a.Tap(620, 73)
	touch(t, a, tr("Keep writing"))
	if a.draft != "@凜 先看" || a.field != "draft" {
		t.Fatal("cancelled discard lost the editor")
	}
	a.Render()
	a.Tap(620, 73)
	a.Render()
	a.Tap(536, 947)
	if a.screen != "messages" || len(a.drafts()) != 1 || a.drafts()[0].Channel != "42" {
		t.Fatal("discarded the wrong draft")
	}
	a.forget()
	if len(a.drafts()) > 0 || a.draft != "" {
		t.Fatal("account switch retained unsent text")
	}
}

func TestDraftSendOutcomes(t *testing.T) {
	a := club(t)
	rest := social(a, authExchange{path: "/channels/40/messages", status: 403, reply: `{}`})
	a.writeNew("")
	a.add("Hello")
	a.closeCompose()
	a.writeNew("")
	a.post()
	rest.finish(t, a, "compose")
	if a.draft != "Hello" || a.draftFor("40") == nil {
		t.Fatal("refusal dropped the draft")
	}
	rest.steps = []authExchange{{path: "/channels/40/messages", status: 200, reply: `{"id":"601","content":"Hello"}`}}
	a.post()
	rest.finish(t, a, "messages")
	if a.draftFor("40") != nil || a.book().Messages[0].ID != "601" {
		t.Fatal("confirmed send didn't clear draft")
	}
}

func TestUnconfirmedDraft(t *testing.T) {
	a := sample(t)
	a.selected = a.book().Messages[0]
	a.writeNew(a.selected.ID)
	a.add("Maybe already sent")
	s := newStuck(a)
	a.post()
	s.expect(t, "POST /api/v10/channels/40/messages")
	a.stopWaiting()
	late(t, a)
	a.closeCompose()
	a.book().Messages = nil
	a.writeNew("")
	if a.notice != sendUncertain || a.reply != "101" || !a.noOriginal ||
		!shows(a, tr("The original message is not cached.")) {
		t.Fatal("an uncertain send looked safe to retry, or lost the reply target")
	}
	s.quiet(t)
}

func TestDraftCapacity(t *testing.T) {
	a := sample(t)
	for i := range maxDrafts + 1 {
		a.room.ID = fmt.Sprint(40 + i)
		a.writeNew("")
		a.add("still here")
		a.closeCompose()
	}
	if !a.replaceOld || a.screen != "compose" || a.draftFor("40") == nil {
		t.Fatal("silently replaced a draft")
	}
	renderFixture(t, a, "draft-full")
	a.Tap(536, 947)
	if len(a.drafts()) != maxDrafts || a.draftFor("40") != nil || a.draftFor(a.room.ID) == nil {
		t.Fatal("didn't replace just the oldest")
	}
}

func TestDraftPrivacyAndUnlock(t *testing.T) {
	a := club(t)
	a.db.Session, a.db.UnlockOffline = "fiction", true
	a.offline = true
	a.writeNew("")
	a.insertStand(personPick(a.book().Messages[0].Author).stand)
	a.add("明天見")
	a.closeCompose()
	a.toggleDraftStorage()
	if a.db.KeepDrafts {
		t.Fatal("offered persistence without a vault")
	}
	const phrase = "testing only local choice"
	a.pass, a.confirm = phrase, phrase
	a.storage(true)
	(<-a.Ready)()
	if a.vault == nil {
		t.Fatal("create offline copy")
	}
	disk := func(want int) {
		t.Helper()
		var data library
		if _, err := vault.Open(a.path, phrase, &data); err != nil || len(data.Drafts) != want {
			t.Fatal("unexpected offline draft count")
		}
	}
	disk(0)
	a.toggleDraftStorage()
	a.db.Phrases = []string{"my custom reply"}
	a.writeNew("")
	a.add("！")
	a.PauseUpdates()
	b, err := New("../../assets", a.path)
	if err != nil {
		t.Fatal(err)
	}
	b.pass = phrase
	b.storage(false)
	(<-b.Ready)()
	b.choose(b.db.Servers[0])
	b.choose(b.db.Rooms["20"][0])
	b.writeNew("")
	msg, pings := b.wire()
	if !b.db.KeepDrafts || msg != "<@42> 明天見！" || !slices.Equal(pings.Users, []string{"42"}) ||
		!slices.Equal(a.db.Phrases, b.db.Phrases) || b.busy != "" {
		t.Fatal("opted-in text or mention didn't survive offline unlock")
	}
	b.closeCompose()
	b.toggleDraftStorage()
	disk(0)
	if b.draftFor("40") == nil {
		t.Fatal("turning off persistence erased this session's draft")
	}
}

func TestQuickReplies(t *testing.T) {
	a := club(t)
	a.offline = true
	a.writeNew("")
	a.add("ab")
	a.moveCaret(1)
	a.Render()
	a.Tap(737, 73)
	if a.screen != "phrases" {
		t.Fatal("no quick reply shortcut")
	}
	touch(t, a, tr("Got it!"))
	if a.screen != "compose" || a.field != "draft" || a.draft != "a"+tr("Got it!") || a.tail != "b" || a.busy != "" {
		t.Fatal("not inserted at the caret")
	}
	a.openPhrases()
	a.Render()
	a.Tap(1002, 75)
	a.key("注音")
	for _, k := range "ㄋㄧˇㄏㄠˇ" {
		a.key(string(k))
	}
	a.Render()
	a.Tap(1002, 75)
	if !slices.Equal(a.db.Phrases, []string{"你好"}) || a.screen != "phrases" {
		t.Fatal("didn't commit Chinese phrase")
	}
	a.Render()
	a.Tap(978, 328)
	a.key("!")
	a.savePhrase()
	touch(t, a, "你好!")
	if !strings.HasSuffix(a.draft, "你好!") || a.tail != "b" {
		t.Fatal("missing edited phrase")
	}
	a.openPhrases()
	a.editPhrase(0)
	touch(t, a, tr("Delete"))
	if len(a.db.Phrases) != 1 {
		t.Fatal("didn't ask first")
	}
	touch(t, a, tr("Tap again to delete"))
	if len(a.db.Phrases) != 0 || a.screen != "phrases" {
		t.Fatal("didn't delete")
	}
	a.backToEditor()
	a.insertStand(personPick(a.book().Messages[0].Author).stand)
	before := a.draft
	a.openPhrases()
	a.insertPhrase(" @凜 ")
	if a.draft != before || a.notice == "" {
		t.Fatal("literal quick reply acquired a mention")
	}
	a.draft, a.tail = strings.Repeat("a", textLimit-2), "b"
	a.openPhrases()
	a.insertPhrase("🔥")
	if a.postLength() != textLimit-1 || a.notice == "" {
		t.Fatal("quick reply didn't respect the UTF-16 limit")
	}
}

func TestReadingSizeAndLayout(t *testing.T) {
	a := sample(t)
	h := a.book()
	m := h.Messages[1]
	m.Poll = &client.Poll{}
	m.Flags = client.FlagEphemeral
	m.Content = strings.Repeat("🔥\n", 9)
	m.Reactions = []client.Reaction{{Emoji: client.Emoji{Name: "✅"}, Count: 1}}
	// A tall post that's already cached must still fit when the call
	// bar appears, and expand again when the bar goes away.
	for i := range 12 {
		m.ID = fmt.Sprint(95 - i)
		h.Messages = append(h.Messages, m)
	}
	for _, size := range []int{31, 37, 44, 51} {
		a.resizeMessages(size)
		if a.messageSize() != size {
			t.Fatal("wrong size")
		}
		for _, bar := range []string{"", "end", ""} {
			a.voice.over = bar
			for _, pg := range a.paginate(h) {
				if h.layout(pg.start, pg.end, nil) > a.chatFloor()-chatTop {
					t.Fatalf("large message overlaps controls: size %d, bar %q", size, bar)
				}
			}
			if len(h.cards[len(h.cards)-1].body) != len(a.snippet(m).body) {
				t.Fatalf("stale snippet height: size %d, bar %q", size, bar)
			}
		}
	}
	a.voice.over = "end"
	a.paginate(h)
	a.page = 2
	anchor := h.view[h.pages[a.page].end-1].ID
	a.options()
	a.move("chat")
	touch(t, a, tr("Reading & drafts"))
	touch(t, a, tr("Small"))
	a.move("messages")
	a.Render()
	pg := h.pages[a.page]
	if a.messageSize() != 31 || !slices.ContainsFunc(h.view[pg.start:pg.end], func(m client.Message) bool { return m.ID == anchor }) {
		t.Fatal("resize lost place")
	}
}

func TestWritingSurfaces(t *testing.T) {
	a := sample(t)
	a.offline = true
	a.writeNew("")
	a.add("明天在車站見，我會帶地圖。")
	renderFixture(t, a, "writing")
	a.openPhrases()
	a.db.Phrases = []string{"沒問題，我快到了！", "等我回家再傳照片給你。", "Let’s meet by the station."}
	renderFixture(t, a, "quick-replies")
	a.editPhrase(0)
	renderFixture(t, a, "quick-edit")
	a.backToEditor()
	a.confirmDrop = true
	renderFixture(t, a, "draft-discard")
	a.confirmDrop = false
	a.closeCompose()
	renderFixture(t, a, "draft-chat")
	a.openReading()
	for _, size := range []int{31, 37, 44, 51} {
		a.resizeMessages(size)
		renderFixture(t, a, fmt.Sprintf("reading-%d", size))
	}
	a.move("messages")
	renderFixture(t, a, "large-chat")
}
