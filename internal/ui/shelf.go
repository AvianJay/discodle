package ui

import (
	"slices"
	"strings"
	"unicode/utf8"

	"discodle/internal/client"
)

// The first tab is the current conversation, or the list of recent ones
// when opened from a directory. The other three are shared.
type shelfTab int

const (
	hereTab shelfTab = iota
	allTab
	savedTab
	draftsTab
)

type shelfState struct {
	from          string
	tab           shelfTab
	query, before string
	kind          postKind
	page          int
	rows          []shelfRow
	selected      passage
	leaf          int
	removing      bool
}

type shelfRow struct {
	passage
	words string // lazy, only while searching; never part of the library
}

// A jump holds the page still, even if it happens to be the newest one.
// Back restores the search or the reply, including an older cursor window.
type jump struct {
	id, back string
	page     int
	archive  *history
	cursors  []string
}

func (a *App) openShelf() {
	if a.jump.back == "shelf" {
		a.returnJump()
		return
	}
	a.searching = false
	a.jump = jump{}
	a.shelf = shelfState{from: a.screen}
	a.move("shelf")
}

func (a *App) closeShelf() {
	if a.field == "find" {
		a.shelf.query = a.shelf.before
		a.edit("")
		return
	}
	back := a.shelf.from
	a.shelf = shelfState{}
	a.move(back)
}

func (s *shelfState) recent() bool { return s.tab == hereTab && s.from != "messages" }

func (a *App) shelfTab(tab shelfTab) {
	s := &a.shelf
	if a.field == "find" && !a.commitIME() {
		return
	}
	s.tab, s.page, s.rows = tab, 0, nil
	s.selected, s.removing = passage{}, false
	if s.recent() || s.tab == draftsTab {
		s.query, s.kind = "", 0
	}
	a.edit("")
}

// Resolve an ID through the same directory the reader can actually open,
// never through a message's own channel or an old name saved with a draft.
func (a *App) listed(id string) (server, room client.Item, ok bool) {
	guild, room, ok := a.roomNamed(id)
	if !ok || !visibleRoom(guild, room) {
		return server, room, false
	}
	if guild == "dm" {
		return dmHome, room, true
	}
	for _, g := range a.db.Servers {
		if g.ID == guild {
			return g, room, true
		}
	}
	return server, room, false
}

// Build the projection just once per tab, not on every keypress or paint.
// Only the open archive window and already cached public posts are eligible.
func (a *App) shelfRows() []shelfRow {
	s := &a.shelf
	if s.rows != nil {
		return s.rows
	}
	s.rows = []shelfRow{}
	add := func(p passage) { s.rows = append(s.rows, shelfRow{passage: p}) }
	switch {
	case s.tab == savedTab:
		for _, p := range a.db.Bookmarks {
			add(p)
		}
	case s.tab == draftsTab:
		for _, d := range a.drafts() {
			add(passage{Channel: d.Channel, Place: d.Place, Author: d.Author, Text: d.Before + d.After, Posted: d.At})
		}
	case s.recent():
		for i := len(a.db.Recent) - 1; i >= 0; i-- {
			id := a.db.Recent[i]
			g, r, ok := a.listed(id)
			h := a.db.Books[id]
			if !ok || h == nil {
				continue
			}
			p := passage{Guild: g.ID, Channel: id, Place: chatName(g, r), Posted: h.Updated}
			if len(h.Messages) > 0 && !isPrivate(h.Messages[0]) && (g.ID != "dm" || !a.db.HidePreviews) {
				p.Text = messageText(h.Messages[0])
			}
			add(p)
		}
	default:
		count := 0
		for id, h := range a.db.Books {
			if h != nil && (s.tab == allTab || id == a.room.ID) {
				count += len(h.Messages)
			}
		}
		if s.from == "messages" && a.archive != nil {
			count += len(a.archive.Messages)
		}
		s.rows = make([]shelfRow, 0, count)
		for id, h := range a.db.Books {
			if s.tab == hereTab && id != a.room.ID {
				continue
			}
			g, r, ok := a.listed(id)
			if !ok || h == nil {
				continue
			}
			scan := func(rows []client.Message) {
				for i := range rows {
					if canBookmark(&rows[i], id) {
						add(a.excerpt(g, r, &rows[i]))
					}
				}
			}
			scan(h.Messages)
			if s.from == "messages" && id == a.room.ID && a.archive != nil {
				scan(a.archive.Messages)
			}
		}
		slices.SortFunc(s.rows, func(x, y shelfRow) int {
			if n := y.Posted.Compare(x.Posted); n != 0 {
				return n
			}
			if newerID(x.ID, y.ID) {
				return -1
			}
			if newerID(y.ID, x.ID) {
				return 1
			}
			return strings.Compare(x.Channel, y.Channel)
		})
	}
	return s.rows
}

func (a *App) matches() []*shelfRow {
	s := &a.shelf
	terms := strings.Fields(strings.ToLower(s.query))
	rows := a.shelfRows()
	found := make([]*shelfRow, 0, len(rows))
next:
	for i := range rows {
		p := &rows[i]
		if s.kind != 0 && p.Kind&s.kind == 0 {
			continue
		}
		if len(terms) != 0 && p.words == "" {
			p.words = strings.ToLower(p.Place + "\n@" + p.Handle + "\n@" + p.Author + "\n" +
				here(p.Posted).Format("2006-01-02 15:04") + "\n" + p.Text)
		}
		for _, term := range terms {
			if !strings.Contains(p.words, term) {
				continue next
			}
		}
		found = append(found, p)
	}
	return found
}

func (a *App) searchTerms(id string) []string {
	if a.jump.back == "shelf" && id == a.jump.id {
		return strings.Fields(strings.ToLower(a.shelf.query))
	}
	return nil
}

// matchSpan returns byte offsets in the original, not the folded string:
// Unicode case conversion can change the number of bytes in a character.
func matchSpan(text string, terms []string) (int, int) {
	if len(terms) == 0 {
		return -1, -1
	}
	lower := strings.ToLower(text)
	at, end := -1, -1
	for _, term := range terms {
		if i := strings.Index(lower, term); i >= 0 && (at < 0 || i < at) {
			at, end = i, i+len(term)
		}
	}
	if at < 0 || lower == text {
		return at, end
	}
	offset := func(n int) int {
		i := 0
		for range utf8.RuneCountInString(lower[:n]) {
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
		}
		return i
	}
	return offset(at), offset(end)
}

func (a *App) cachedPost(channel, id string) (*history, int) {
	find := func(h *history) int {
		if h == nil {
			return -1
		}
		return slices.IndexFunc(h.Messages, func(m client.Message) bool {
			return id == m.ID && canBookmark(&m, channel)
		})
	}
	h := a.db.Books[channel]
	if i := find(h); i >= 0 {
		return h, i
	}
	if channel == a.room.ID && (a.screen == "messages" || a.shelf.from == "messages") {
		if i := find(a.archive); i >= 0 {
			return a.archive, i
		}
	}
	return nil, -1
}

func (a *App) chooseLocal(g, r client.Item) {
	if a.server.ID != g.ID {
		a.folded, a.filter, a.index = nil, "", 0
	}
	a.server = g
	a.selected = client.Message{}
	a.interactionState = interactionState{}
	a.selectRoom(r)
}

func (a *App) openShelfRow(p passage) {
	s := &a.shelf
	if a.field == "find" && a.ime.Preedit() != "" {
		a.commitIME() // Don't follow a match from before the word was complete.
		return
	}
	if s.tab == savedTab || s.tab == draftsTab {
		s.selected, s.leaf, s.removing = p, 0, false
		if s.tab == savedTab && s.query != "" {
			s.leaf = -1 // Find the first matching line after wrapping.
		}
		a.move("excerpt")
		return
	}
	if s.recent() {
		if g, r, ok := a.listed(p.Channel); ok {
			a.chooseLocal(g, r)
			if !a.offline {
				a.load(false, false)
			}
			return
		}
	} else if a.jumpTo(p.Channel, p.ID, "shelf") {
		return
	}
	a.notice = "This message is no longer in the local copy."
	s.rows = nil
}

func (a *App) jumpTo(channel, id, back string) bool {
	g, r, listed := a.listed(channel)
	h, index := a.cachedPost(channel, id)
	if !listed || h == nil {
		return false
	}
	// Crossing channels ends the previous visit. Retain only the search
	// controls, not a second channel's history or its private answers.
	a.shelf.rows, a.shelf.selected = nil, passage{}
	if channel != a.room.ID || back == "shelf" && a.shelf.from != "messages" {
		state := a.shelf
		a.chooseLocal(g, r)
		a.shelf = state
	} else {
		a.move("messages")
	}
	if a.jump.id == "" {
		a.jump = jump{back: back, page: a.page, archive: a.archive, cursors: a.cursors}
	}
	if h != a.archive {
		a.archive, a.cursors = nil, nil
	}
	a.resizeAnchor, a.jump.id = "", id
	a.page = a.pageContaining(h, index)
	return true
}

func (a *App) returnJump() {
	j := a.jump
	a.jump = jump{}
	a.page, a.archive, a.cursors = j.page, j.archive, j.cursors
	a.move(j.back)
}

func (a *App) clearJump() {
	a.jump, a.shelf = jump{}, shelfState{}
}

func (a *App) newest() {
	a.clearJump()
	a.page, a.archive, a.cursors, a.resizeAnchor = 0, nil, nil, ""
}

func (a *App) jumpToQuote(m *client.Message) {
	id := m.Reply.ID
	if ref := m.Reference; ref != nil {
		if ref.ChannelID != "" && ref.ChannelID != a.room.ID || ref.GuildID != "" && ref.GuildID != a.guildHere() {
			a.notice = "This message is no longer in the local copy."
			return
		}
		id = first(id, ref.MessageID)
	}
	if !a.jumpTo(a.room.ID, id, "messages") {
		a.notice = "This message is no longer in the local copy."
	}
}
