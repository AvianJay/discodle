package ui

import (
	"strings"

	"discodle/internal/client"
)

func (a *App) shelfCaption() string {
	switch s := &a.shelf; {
	case s.tab == draftsTab:
		if a.db.KeepDrafts {
			return tr("Unsent text in your encrypted copy.")
		}
		return tr("Drafts last until you close the app.")
	case s.tab == savedTab:
		if a.vault == nil {
			return tr("Bookmarks last until you close the app.")
		}
		return tr("Text saved on this Kindle, not pinned on Discord.")
	case s.recent():
		return tr("Recently opened on this Kindle.")
	case s.tab == hereTab:
		return a.roomLabel() + "  ·  " + tr("Cached messages only")
	}
	return tr("Search only messages on this Kindle.")
}

func (a *App) shelfView() {
	s := &a.shelf
	typing := a.field == "find"
	a.exit("back", 64, 75, 56, a.closeShelf)
	a.text(141, 72, -43, tr("Chat library"))
	caption := a.shelfCaption()
	if a.feedback() != "" && typing {
		caption = a.feedback()
	}
	a.label(141, 116, 28, a.fit(caption, 28, 785), secondary)
	a.tool("settings", 1002, 75, 46, func() {
		if a.commitIME() {
			a.openReading()
		}
	})
	a.fill(0, 145, Width, 2, light)

	first := tr("This chat")
	if s.from != "messages" {
		first = tr("Recent")
	}
	a.round(margin, 169, space, 96, 37, mist)
	for i, label := range []string{first, tr("All chats"), tr("Bookmarks"), tr("Drafts")} {
		w := space / 4
		x := margin + i*w
		tone := uint8(black)
		if s.tab == shelfTab(i) {
			a.round(x+6, 175, w-12, 84, 32, black)
			tone = white
		}
		a.center(x+w/2, 228, -31, label, tone)
		a.hit(x, 166, w, 102, func() { a.shelfTab(shelfTab(i)) })
	}
	top, height, per := 283, 146, 7
	if !s.recent() && s.tab != draftsTab {
		a.findBar(typing)
		top, height, per = 486, 163, 5
		if typing {
			top, height, per = 450, 144, 2
		}
	}
	found := a.matches()
	pages := max(1, (len(found)+per-1)/per)
	s.page = min(s.page, pages-1)
	start := s.page * per
	terms := strings.Fields(strings.ToLower(s.query))
	for i, row := range found[start:min(len(found), start+per)] {
		a.drawShelfRow(row.passage, top+i*height, height, terms)
	}
	if len(found) == 0 {
		a.emptyShelf(typing)
	}
	if typing {
		a.keys()
		return
	}
	var prev, next func()
	if s.page > 0 {
		prev = func() { s.page-- }
	}
	if s.page+1 < pages {
		next = func() { s.page++ }
	}
	info := fmtPages(s.page, pages)
	if !s.recent() && s.tab != draftsTab {
		info = trf("Results: %d", len(found)) + "   ·   " + info
	}
	a.fill(margin, 1312, space, 2, light)
	a.pager(27, 1018, 1374, false, info, prev, next)
}

func (a *App) findBar(typing bool) {
	s := &a.shelf
	a.round(margin, 288, space, 92, 46, mist)
	a.icon("search", 97, 334, 40, secondary)
	query, shade := s.query, uint8(black)
	if typing {
		query += "|"
		for a.width(query, 33) > 763 {
			query = query[a.character(query):]
		}
	} else if query == "" {
		query, shade = tr("Find text, a name or a date"), secondary
	}
	a.label(146, 346, 33, a.fit(query, 33, 763), shade)
	a.hit(margin, 284, space-112, 100, func() {
		if !typing {
			s.before, s.page = s.query, 0
			a.edit("find")
		}
	})
	if typing {
		a.tool("check", 976, 334, 42, func() {
			if a.commitIME() {
				a.edit("")
			}
		})
		a.label(margin, 429, 28, tr("Try words, @name, #channel or YYYY-MM-DD."), secondary)
		return
	}
	if s.query != "" {
		a.tool("close", 976, 334, 41, func() { s.query, s.page = "", 0 })
	}
	for i, filter := range []struct {
		name string
		kind postKind
	}{
		{tr("All"), 0}, {tr("Links"), hasLink}, {tr("Files"), hasFile},
		{tr("Mentions"), mentionsMe}, {tr("Mine"), myPost},
	} {
		const step = 200
		x := margin + i*step
		tone := uint8(secondary)
		if s.kind == filter.kind {
			tone = black
			a.round(x+22, 466, 144, 5, 2, black)
		}
		a.center(x+94, 445, -30, filter.name, tone)
		a.hit(x-5, 389, step, 89, func() { s.kind, s.page = filter.kind, 0 })
	}
}

func (a *App) emptyShelf(typing bool) {
	s := &a.shelf
	icon, title, help := "search", tr("No matches"), tr("Try fewer words or another filter.")
	if s.query == "" && s.kind == 0 {
		switch s.tab {
		case draftsTab:
			icon, title, help = "edit", tr("No drafts"), tr("Write a message and tap Back to keep it here.")
		case savedTab:
			icon, title, help = "bookmark", tr("No bookmarks"), tr("Open a message and tap the bookmark to keep its text here.")
		default:
			icon, title, help = "chat", tr("No cached messages"), tr("Open a conversation first. This page never downloads history.")
		}
	}
	if typing {
		a.center(536, 589, -35, title, secondary)
		return
	}
	a.icon(icon, 536, 713, 91, secondary)
	a.center(536, 855, -43, title, black)
	a.paragraph(536, 933, 31, 48, 752, help, secondary)
}

func (a *App) drawShelfRow(p passage, y, h int, terms []string) {
	s := &a.shelf
	title, sub := p.Author, p.Place
	switch {
	case s.recent():
		ico := "hash"
		if p.Guild == "dm" {
			ico = "chat"
		}
		a.icon(ico, 82, y+h/2, 52, black)
		title = p.Place
		sub = trf("Cached messages: %d", len(a.db.Books[p.Channel].Messages))
		if a.draftFor(p.Channel) != nil {
			sub += "   ·   " + tr("Draft")
		}
	case s.tab == draftsTab:
		a.icon("edit", 82, y+h/2, 48, black)
		title, sub = p.Place, tr("Unsent message")
		if p.Author != "" {
			sub = trf("Replying to %s", p.Author)
		}
	default:
		// A local portrait, never a new CDN request while filtering.
		a.avatar(client.User{ID: p.UserID, Name: p.Author}, margin, y+19, 78)
	}
	if title == "" {
		title = tr("Unknown account")
	}
	if !p.Posted.IsZero() {
		stamp := shortDate(p.Posted) + "  " + clock(p.Posted)
		a.label(908-a.width(stamp, 26), y+44, 26, stamp, secondary)
	}
	a.fill(chatX, y, space-108, 2, light)
	a.text(chatX, y+46, -34, a.fit(title, -34, 524))
	a.label(chatX, y+87, 27, a.fit(sub, 27, 754), secondary)
	if p.Text != "" {
		a.matchLine(chatX, y+130, 32, a.searchPreview(p.Text, terms), terms)
	}
	w := space
	switch {
	case s.tab == savedTab:
		a.icon("marked", 978, y+h/2, 40, black)
	case s.recent() || s.tab == draftsTab:
		a.icon("forward", 978, y+h/2, 39, secondary)
	default:
		if a.field != "find" {
			w -= 114
			a.tool(a.bookmarkIcon(p.Channel, p.ID), 978, y+h/2, 43, func() { a.toggleBookmark(p) })
		}
	}
	a.hit(margin-12, y+2, w+12, h-4, func() { a.openShelfRow(p) })
}

// Keep short sentences intact. For a match past the end of the first line,
// show some preceding context, preferably starting at a whole word.
func (a *App) searchPreview(text string, terms []string) string {
	const size, width = 32, 753
	text = strings.Join(strings.Fields(conceal(text, false)), " ")
	line := a.fit(text, size, width)
	if at, _ := matchSpan(line, terms); at >= 0 || len(terms) == 0 {
		return line
	}
	i, _ := matchSpan(text, terms)
	if i < 0 {
		return line // Matched the sender, date or room instead.
	}
	suffix := a.fit(text[i:], size, width)
	left := max(width*2/5, width-a.width(suffix, size)-a.width("…", size)-6)
	start := i
	for n := 0; start > 0 && n < 64; n++ {
		prev := start - a.lastCharacter(text[:start])
		left -= a.width(text[prev:start], size)
		if left < 0 {
			break
		}
		start = prev
	}
	if start > 0 {
		if wordByte(text[start-1]) && wordByte(text[start]) {
			if gap := strings.IndexByte(text[start:i], ' '); gap >= 0 {
				start += gap + 1
			}
		}
		text = "…" + strings.TrimLeft(text[start:], " ")
	}
	return a.fit(text, size, width)
}

// Highlight a word without changing the metrics used for wrapping it.
func (a *App) matchLine(x, base, size int, text string, terms []string) {
	a.highlight(x, base, size, text, terms)
	a.text(x, base, size, text)
}

func (a *App) highlight(x, base, size int, text string, terms []string) {
	if i, end := matchSpan(text, terms); i >= 0 {
		h := max(size, -size)
		left, w := x+a.width(text[:i], size), a.width(text[i:end], size)
		a.round(left-2, base-h, w+4, h+6, 6, line)
		a.fill(left, base+5, w, 3, black)
	}
}

// The saved text is inert. Operations such as replying, opening media and
// reacting require a jump to the actual post in a still-listed conversation.
func (a *App) excerptView() {
	s := &a.shelf
	p := s.selected
	draft := s.tab == draftsTab
	title, heading, remove := tr("Bookmark"), p.Author, tr("Remove bookmark")
	if draft {
		title, heading, remove = tr("Draft"), tr("Unsent message"), tr("Discard draft")
		if p.Author != "" {
			heading = trf("Replying to %s", p.Author)
		}
	}
	a.top(title, "", func() { s.selected = passage{}; a.move("shelf") }, nil)
	a.text(margin, 226, -38, a.fit(heading, -38, 647))
	stamp := longDate(p.Posted) + "  " + clock(p.Posted)
	a.label(1030-a.width(stamp, 27), 224, 27, stamp, secondary)
	a.label(margin, 285, 30, a.fit(p.Place, 30, space), secondary)
	a.fill(margin, 325, space, 2, light)
	size := a.messageSize()
	lines := a.lines(p.Text, size, space-8)
	per := 738 / (size + 17)
	pages := max(1, (len(lines)+per-1)/per)
	terms := strings.Fields(strings.ToLower(s.query))
	if s.leaf < 0 {
		s.leaf = 0
		for i, text := range lines {
			if at, _ := matchSpan(text, terms); at >= 0 {
				s.leaf = i / per
				break
			}
		}
	}
	s.leaf = min(s.leaf, pages-1)
	for i, text := range lines[s.leaf*per : min(len(lines), (s.leaf+1)*per)] {
		a.matchLine(margin, 355+size+i*(size+17), size, text, terms)
	}
	var prev, next func()
	if s.leaf > 0 {
		prev = func() { s.leaf--; s.removing = false }
	}
	if s.leaf+1 < pages {
		next = func() { s.leaf++; s.removing = false }
	}
	a.fill(margin, 1118, space, 2, light)
	a.pager(27, 1018, 1178, false, fmtPages(s.leaf, pages), prev, next)
	if s.removing {
		a.center(536, 1271, 29, tr("Remove this from your Kindle?"), secondary)
		a.buttonRow(1316, button{remove, a.removeExcerpt}, button{tr("Cancel"), func() { s.removing = false }})
		return
	}
	g, r, ok := a.listed(p.Channel)
	var actions []button
	switch {
	case draft && !ok:
		a.center(536, 1271, 29, tr("Reopen this conversation to resume writing."), secondary)
	case draft && g.ID != "dm" && r.Known() && !r.Can(client.SendMessages):
		a.center(536, 1271, 29, tr("You can read here, but not post."), secondary)
	case draft:
		actions = append(actions, button{tr("Keep writing"), func() {
			a.chooseLocal(g, r)
			a.writeNew("")
		}})
	default:
		if h, _ := a.cachedPost(p.Channel, p.ID); ok && h != nil {
			actions = append(actions, button{tr("Show in chat"), func() { a.jumpTo(p.Channel, p.ID, "shelf") }})
		} else {
			a.center(536, 1271, 29, tr("This message is no longer in the local copy."), secondary)
		}
	}
	actions = append(actions, button{remove, func() { s.removing = true }})
	a.buttonRow(1316, actions...)
}

func (a *App) removeExcerpt() {
	s := &a.shelf
	p := s.selected
	s.rows, s.selected, s.removing = nil, passage{}, false
	a.move("shelf")
	if s.tab == draftsTab {
		a.removeDraft(p.Channel)
		if a.db.KeepDrafts {
			a.save()
		}
	} else if a.db.bookmark(p.Channel, p.ID) >= 0 {
		a.toggleBookmark(p)
	}
}
