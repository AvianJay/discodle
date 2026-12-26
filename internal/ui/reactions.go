package ui

import (
	"slices"
	"strings"

	"discodle/internal/client"
)

var defaultReactions = [5]string{"👍", "❤️", "🎉", "👀", "✅"}

type reactionPicker struct {
	from, chosen string
	tab          int
}

func (a *App) openReactions(m client.Message) {
	if isPrivate(m) || m.ID == "" || m.ChannelID != "" && m.ChannelID != a.room.ID {
		return
	}
	a.selected = m
	a.picker = reactionPicker{from: a.screen}
	a.move("reactions")
}

func (a *App) closeReactions() {
	back := a.picker.from
	a.picker = reactionPicker{}
	a.move(back)
}

// Use the post's exact spelling on the wire, including a possible emoji
// variation selector. A custom emoji with the same name is a different one.
func reactionCount(m *client.Message, emoji string) (string, int, bool) {
	name := strings.TrimSuffix(emoji, "\ufe0f")
	for _, r := range m.Reactions {
		if r.Emoji.ID == "" && strings.TrimSuffix(r.Emoji.Name, "\ufe0f") == name {
			return r.Emoji.Name, r.Count, r.Me
		}
	}
	return emoji, 0, false
}

func (a *App) reactionBar() [5]string {
	if a.db.Shortcuts[0] == "" {
		return defaultReactions
	}
	return a.db.Shortcuts
}

// Assigning a shortcut is local, never a reaction. Move a picture already
// on the bar by exchanging places rather than creating a duplicate.
func (a *App) shortcut(index int) {
	s := &a.picker
	bar := a.reactionBar()
	if s.chosen == "" {
		s.chosen = bar[index]
		return
	}
	if other := slices.Index(bar[:], s.chosen); other >= 0 {
		bar[other] = bar[index]
	}
	bar[index] = s.chosen
	a.db.Shortcuts = bar
	s.chosen = ""
	a.notice = "Shortcut updated. No reaction sent."
	a.save()
}

func (a *App) reactionsView() {
	s, m := &a.picker, &a.selected
	a.top(tr("Reactions"), "", a.closeReactions, nil)
	a.text(margin, 200, -33, a.fit(m.Author.Display(), -33, space))
	a.label(margin, 244, 29, a.fit(a.plain(m), 29, space), secondary)
	a.tabs(277, emojiLabels(), s.tab, func(i int) { s.tab, s.chosen = i, "" })
	set := emojiSets[s.tab]
	for i, c := range []rune(strings.Join(set[:], "")) {
		emoji := string(c)
		if emoji == "❤" {
			emoji = "❤️"
		}
		x, y := 44+(i%8)*123, 391+(i/8)*112
		ink := uint8(black)
		if s.chosen == emoji {
			a.round(x+7, y+5, 109, 102, 31, black)
			ink = white
		}
		a.center(x+61, y+74, 53, emoji, ink)
		if _, _, me := reactionCount(m, emoji); me {
			a.round(x+48, y+92, 26, 5, 2, ink)
		}
		a.hit(x, y, 123, 112, func() { s.chosen = emoji })
	}
	a.fill(margin, 965, space, 2, light)
	a.text(margin, 1025, -34, tr("Quick reactions"))
	if a.reactionBar() != defaultReactions {
		label := tr("Reset shortcuts")
		a.right(1024, 1023, -28, label)
		a.hit(669, 974, 371, 71, func() {
			a.db.Shortcuts = [5]string{}
			s.chosen = ""
			a.save()
		})
	}
	a.label(margin, 1077, 29, tr("Pick an emoji above, then tap a shortcut to replace it."), secondary)
	for i, e := range a.reactionBar() {
		a.pill(margin+i*201, 1106, 183, 91, e, s.chosen == e, func() { a.shortcut(i) })
	}
	if a.feedback() != "" {
		a.noticeAt(536, 1262, space)
	} else if s.chosen != "" {
		_, n, _ := reactionCount(m, s.chosen)
		a.center(536, 1262, 30, trf("Reactions with %s: %d", s.chosen, n), secondary)
	}
	a.pill(margin, 1312, 387, 100, tr("Back"), false, a.closeReactions)
	a.flag(leaves)
	if s.chosen != "" {
		label := trf("React with %s", s.chosen)
		if _, _, me := reactionCount(m, s.chosen); me {
			label = trf("Remove %s", s.chosen)
		}
		a.pill(447, 1312, 583, 100, label, true, func() { a.reaction(s.chosen) })
	} else {
		a.center(739, 1373, 30, tr("Underlined emoji are yours."), secondary)
	}
}
