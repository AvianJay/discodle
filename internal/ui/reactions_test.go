package ui

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"discodle/internal/client"
)

func TestReactionPicker(t *testing.T) {
	a := club(t)
	rest := social(a)
	m := a.book().Messages[0]
	a.openPost(m)
	a.Render()
	a.Tap(978, 1248)
	if a.screen != "reactions" || a.picker.chosen != "" || a.busy != "" {
		t.Fatal("didn't open an idle picker")
	}
	touch(t, a, "🔥")
	if a.picker.chosen != "🔥" || a.busy != "" {
		t.Fatal("selecting a reaction should not send it")
	}
	// Set a shortcut, then exchange two slots. Both operations are local.
	a.Render()
	a.Tap(135, 1150)
	if a.reactionBar()[0] != "🔥" || a.picker.chosen != "" {
		t.Fatal("didn't update shortcut or reset selection")
	}
	touch(t, a, "🔥")
	a.Render()
	a.Tap(940, 1150)
	if bar := a.reactionBar(); bar[0] != "✅" || bar[4] != "🔥" || a.busy != "" || rest.fault {
		t.Fatal("shortcut swap sent something or left duplicates")
	}
	touch(t, a, "🔥")
	post := func(method string, status int) {
		t.Helper()
		rest.steps = []authExchange{{path: "/channels/40/messages/209/reactions/🔥/@me", status: status,
			check: func(r *http.Request) bool { return r.Method == method }}}
		a.Render()
		a.Tap(763, 1358)
		want := "detail"
		if status == 403 {
			want = "reactions"
		}
		rest.finish(t, a, want)
	}
	post("PUT", 403)
	if a.offline || a.picker.chosen != "🔥" || len(a.selected.Reactions) != 0 || a.notice == "" {
		t.Fatal("refusal changed count, selection or connection")
	}
	post("PUT", 204)
	if _, n, me := reactionCount(&a.book().Messages[0], "🔥"); n != 1 || !me || a.picker != (reactionPicker{}) {
		t.Fatal("reaction not applied once")
	}
	a.openReactions(a.selected)
	touch(t, a, "🔥")
	if !shows(a, trf("Remove %s", "🔥")) {
		t.Fatal("didn't offer removal")
	}
	post("DELETE", 204)
	if len(a.selected.Reactions) != 0 || len(a.book().Messages[0].Reactions) != 0 {
		t.Fatal("removed reaction still visible")
	}
	a.openReactions(a.selected)
	touch(t, a, tr("Reset shortcuts"))
	if a.reactionBar() != defaultReactions {
		t.Fatal("defaults not restored")
	}
	a.closeReactions()
	a.move("messages")
	m.Flags = client.FlagEphemeral
	a.openReactions(m)
	a.selected = m
	a.reaction("🔥")
	if a.screen != "messages" || a.busy != "" || rest.fault {
		t.Fatal("offered or sent a private response reaction")
	}
}

func TestReactionVariants(t *testing.T) {
	m := &client.Message{Reactions: []client.Reaction{
		{Emoji: client.Emoji{Name: "❤", ID: "18"}, Count: 9},
		{Emoji: client.Emoji{Name: "❤"}, Count: 2, Me: true},
	}}
	if raw, count, me := reactionCount(m, "❤️"); raw != "❤" || count != 2 || !me {
		t.Fatal("didn't distinguish custom emoji and Unicode variants")
	}
}

func TestReactionSurfaces(t *testing.T) {
	a := sample(t)
	a.offline = true
	a.openPost(a.book().Messages[3])
	renderFixture(t, a, "reactions-detail")
	a.openReactions(a.selected)
	seen := map[rune]bool{}
	for i, set := range emojiSets {
		a.Render()
		a.Tap(165+i*247, 325)
		if a.picker.tab != i || a.picker.chosen != "" {
			t.Fatal("wrong reaction tab")
		}
		renderFixture(t, a, fmt.Sprintf("reactions-%d", i))
		keys := []rune(strings.Join(set[:], ""))
		if len(keys) != 40 {
			t.Fatal("grid must contain 40 keys")
		}
		for j, c := range keys {
			if _, drawn, _ := a.glyph(c, 53); drawn != c || seen[c] {
				t.Errorf("duplicate or unavailable reaction %q", c)
			}
			seen[c] = true
			a.Tap(105+j%8*123, 447+j/8*112)
			if got := strings.TrimSuffix(a.picker.chosen, "\ufe0f"); got != string(c) {
				t.Fatalf("wrong key: %q, want %q", got, c)
			}
		}
	}
	touch(t, a, tr("Popular"))
	touch(t, a, "🔥")
	renderFixture(t, a, "reactions-fire")
	a.shortcut(4)
	renderFixture(t, a, "reactions-custom")
}
