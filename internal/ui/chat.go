package ui

import (
	"fmt"
	"image"
	"image/draw"
	"slices"
	"time"

	"discodle/internal/client"
	xdraw "golang.org/x/image/draw"
)

const (
	chatX    = 150
	chatW    = Width - chatX - margin
	textSize = 37
	chatTop  = 150
	chatEnd  = 1194
)

var reactions = []string{"👍", "❤️", "🎉", "👀", "✅"}

func sameDay(a, b time.Time) bool {
	y, m, d := here(a).Date()
	yy, mm, dd := here(b).Date()
	return y == yy && m == mm && d == dd
}
func joins(a, b client.Message) bool {
	delta := b.Timestamp.Sub(a.Timestamp)
	return b.Type == 0 && a.Type == 0 && b.Reply == nil && a.Author.ID != "" && a.Author.ID == b.Author.ID &&
		a.Author.Display() == b.Author.Display() && delta >= 0 && delta < 5*time.Minute && sameDay(a.Timestamp, b.Timestamp)
}

// invoked is true for the answer to a command. Discord names the person who
// used it above the post, where a reply shows its original.
func invoked(m *client.Message) bool {
	i := m.Interaction
	return m.Reply == nil && i != nil && i.User != nil && (i.Type == 2 || i.Command != 0)
}

const (
	dayGap   = 77 // the line with the date
	headGap  = 57 // the quoted post or command above
	nameGap  = 49
	barGap   = 82 // attachments and reactions
	whisperH = 47 // "Only you can see this"
)

// posts is what is on display: the cached messages, and among them the ones
// only this account got to see. Those are never part of the cache.
func (h *history) posts() []client.Message {
	if len(h.private) == 0 {
		return h.Messages
	}
	all := append(slices.Clone(h.private), h.Messages...)
	slices.SortStableFunc(all, func(a, b client.Message) int {
		switch {
		case newerID(a.ID, b.ID):
			return -1
		case newerID(b.ID, a.ID):
			return 1
		}
		return 0
	})
	return all
}

// Index ranges count from newest to oldest, while each page is painted in
// chronological order. The last row never vanishes beneath the composer.
type chatPage struct{ start, end int }

func (h *history) layout(start, end int, draw func(index, y int, stamp, header bool)) int {
	y := 0
	for i := end - 1; i >= start; i-- {
		m := h.view[i]
		first := i == end-1
		day := first || !sameDay(h.view[i+1].Timestamp, m.Timestamp)
		header := first || !joins(h.view[i+1], m)
		if !first && header && !day {
			y += 27
		}
		if draw != nil {
			draw(i, y, day, header)
		}
		if day {
			y += dayGap
		}
		if m.Reply != nil || invoked(&m) {
			y += headGap
		}
		if header {
			y += nameGap
		}
		y += h.cards[i].height() + 14
	}
	return y
}
func (a *App) paginate(h *history) []chatPage {
	floor := a.chatFloor()
	if h.pages != nil && h.floor == floor && len(h.cards) == len(h.view) && len(h.view) == len(h.Messages)+len(h.private) {
		return h.pages
	}
	h.floor = floor
	h.view = h.posts()
	h.cards = make([]chatLine, len(h.view))
	h.pages = nil
	for i, m := range h.view {
		h.cards[i] = a.snippet(m)
	}
	for start := 0; start < len(h.view); {
		end := start + 1
		for end < len(h.view) && h.layout(start, end+1, nil) <= floor-chatTop {
			end++
		}
		h.pages = append(h.pages, chatPage{start, end})
		start = end
	}
	if len(h.pages) == 0 {
		h.pages = []chatPage{{0, 0}}
	}
	return h.pages
}

// pageContaining finds a message by its place in the cache.
func (a *App) pageContaining(h *history, index int) int {
	pages := a.paginate(h)
	if index < len(h.Messages) {
		id := h.Messages[index].ID
		index = slices.IndexFunc(h.view, func(m client.Message) bool { return m.ID == id })
	}
	for i, page := range pages {
		if index < page.end {
			return i
		}
	}
	return len(pages) - 1
}

// relayout is for everything that changes how posts look: another language,
// another time zone, a name that became known.
func (a *App) relayout() {
	a.shelf.rows = nil
	for _, h := range a.db.Books {
		h.pages, h.cards = nil, nil
	}
	if a.archive != nil {
		a.archive.pages, a.archive.cards = nil, nil
	}
}

func (a *App) divider(y int, t time.Time) {
	s := date(t)
	w := a.width(s, -25) + 64
	a.fill(margin, y+34, (space-w)/2, 2, light)
	a.fill(536+w/2, y+34, (space-w)/2, 2, light)
	a.center(536, y+43, -25, s, secondary)
}
func (a *App) openPost(m client.Message) {
	a.selected = m
	a.detailPage = 0
	if a.screen == "messages" && len(a.searchTerms(m.ID)) != 0 {
		a.detailPage = -1 // The matching page is known only after layout.
	}
	a.revealed = false
	a.detailFrom = "messages"
	if a.screen == "pins" {
		a.detailFrom = "pins"
	}
	a.move("detail")
}
func (a *App) chip(x, y, w int, emoji string, n int, me bool, run func()) {
	bg, fg := uint8(mist), uint8(black)
	if me {
		bg, fg = black, white
	}
	a.round(x, y, w, 64, 28, bg)
	s := emoji
	if n > 0 {
		s += fmt.Sprintf("  %d", n)
	}
	a.center(x+w/2, y+43, -30, a.fit(s, -30, w-14), fg)
	a.hit(x-3, y-8, w+6, 80, run)
}

// hasFiles is false where a card or the components show the files already.
func hasFiles(m *client.Message) bool {
	return len(m.Attachments) > 0 && m.Flags&(client.FlagComponentsV2|client.FlagVoice) == 0
}
func (a *App) bar(y int, m client.Message) {
	x := chatX
	if _, ok := m.Image(); ok && hasFiles(&m) {
		label := tr("Image")
		w := a.width(label, -27) + 97
		a.round(x, y, w, 64, 26, mist)
		a.icon("image", x+38, y+32, 34, black)
		a.text(x+66, y+42, -27, label)
		a.hit(x, y-8, w, 80, func() { a.selected = m; a.detailPage = 0; a.imageFrom = "messages"; a.image() })
		x += w + 16
	} else if hasFiles(&m) {
		label := tr("File")
		a.icon("inbox", x+20, y+32, 38, secondary)
		a.label(x+59, y+43, 28, label, secondary)
		x += a.width(label, 28) + 92
	}
	for _, r := range m.Reactions {
		emoji := r.Emoji.Name
		if r.Emoji.ID != "" {
			emoji = ":" + emoji + ":"
		}
		w := max(113, min(218, a.width(fmt.Sprintf("%s  %d", emoji, r.Count), -30)+42))
		if x+w > 927 {
			break
		}
		if im := a.emojiImage(r.Emoji, false); im != nil {
			w = 137
			bg, fg := uint8(mist), uint8(black)
			if r.Me {
				bg, fg = black, white
			}
			a.round(x, y, w, 64, 28, bg)
			a.crop(im, x+13, y+10, 44, 8)
			a.label(x+69, y+42, -28, a.fit(fmt.Sprint(r.Count), -28, 63), fg)
			a.hit(x, y-8, w, 80, func() { a.openPost(m) })
			x += w + 13
			continue
		}
		a.chip(x, y, w, emoji, r.Count, r.Me, func() {
			if r.Emoji.ID != "" {
				a.openPost(m)
				return
			}
			a.selected = m
			a.reaction(emoji)
		})
		x += w + 13
	}
	a.icon("addReaction", x+40, y+32, 39, secondary)
	a.hit(x, y-8, 88, 80, func() { a.openPost(m) })
}
func (a *App) messages() {
	h := a.book()
	pages := a.paginate(h)
	if anchor := first(a.jump.id, a.resizeAnchor); anchor != "" {
		if i := slices.IndexFunc(h.Messages, func(m client.Message) bool { return m.ID == anchor }); i >= 0 {
			a.page = a.pageContaining(h, i)
		}
		a.resizeAnchor = ""
	}
	a.page = min(a.page, len(pages)-1)
	page := pages[a.page]
	back := a.backToRooms
	if a.jump.id != "" {
		back = a.returnJump
	}
	a.chatHeader(back)
	h.layout(page.start, page.end, func(i, y int, day, header bool) {
		m := h.view[i]
		row := h.cards[i]
		y += chatTop
		if day {
			a.divider(y, m.Timestamp)
			y += dayGap
		}
		top := y
		if m.Reply != nil {
			a.quote(y, &m)
			y += headGap
		} else if invoked(&m) {
			a.usedCommand(y, &m)
			y += headGap
		}
		if header {
			a.author(y, m, a.canReply(m), true)
			y += nameGap
		}
		terms := a.searchTerms(m.ID)
		for _, l := range row.body {
			a.drawRow(l, chatX, y, chatW, terms)
			y += l.height()
		}
		if row.card != nil {
			a.drawCard(y, m, row.card)
			y += row.card.height()
		}
		if row.hasBar {
			a.bar(y+10, m)
			y += barGap
		}
		if row.whisper {
			a.whisper(y, m)
			y += whisperH
		}
		if a.jump.id != "" && a.jump.id == m.ID {
			a.round(11, top+3, 10, y-top-2, 5, black)
		}
		if a.db.bookmark(a.room.ID, m.ID) >= 0 {
			a.icon("marked", 29, top+23, 25, black)
		}
		a.hit(25, top, Width-50, y-top+8, func() { a.openPost(m) })
	})
	if page.end == 0 && a.busy == "" {
		a.icon("chat", 536, 566, 92, secondary)
		a.center(536, 682, -42, tr("No messages here"), black)
		a.center(536, 751, 31, tr("Tap sync to check for new posts."), secondary)
	}
	var older, newer func()
	if a.page+1 < len(pages) {
		older = func() { a.page++; a.move("messages") }
	} else if h.More && len(h.Messages) > 0 {
		if a.archive != nil || len(h.Messages) >= maxMessages {
			older = func() { a.browse(true) }
		} else {
			older = func() { a.load(true, false) }
		}
	}
	if a.page > 0 {
		newer = func() { a.page--; a.move("messages") }
	} else if a.archive != nil {
		newer = func() { a.browse(false) }
	}
	// Explicit page navigation leaves the highlighted result.
	if a.jump.id != "" {
		turn := func(run func()) func() {
			if run == nil {
				return nil
			}
			return func() { a.clearJump(); run() }
		}
		older, newer = turn(older), turn(newer)
	}
	a.callBar(margin-7, chatEnd-barHeight-2, space+14)
	a.fill(margin, chatEnd+5, space, 2, light)
	if a.feedback() != "" {
		a.noticeAt(536, 1266, space)
	} else {
		a.pager(27, 1018, 1253, true, a.chatStatus(h, len(pages)), older, newer)
	}
	a.messageField()
}

// chatStatus is one line, and what someone is doing right now comes first.
func (a *App) chatStatus(h *history, pages int) string {
	if a.jump.id != "" {
		a.hit(226, 1205, 620, 97, a.returnJump)
		if a.jump.back == "shelf" {
			return tr("Back to results")
		}
		return tr("Back to reply")
	}
	if w := a.awaiting; w != nil {
		return trf("Waiting for %s…", w.name)
	}
	if !a.latest() && (a.live.refresh || len(a.live.incoming) != 0) {
		a.hit(280, 1205, 512, 97, func() { a.load(false, false) })
		return tr("New activity  ·  Jump to latest")
	}
	switch {
	case a.archive != nil:
		return tr("Earlier messages")
	case a.page != 0:
		return fmt.Sprintf("%d / %d", a.page+1, pages)
	}
	if s := a.typingLine(); s != "" {
		return s
	}
	status := tr("Latest")
	switch {
	case a.offline:
		return tr("Offline copy")
	case a.db.Session != "" && !a.db.NoLive:
		status = a.liveStatus()
	}
	if !h.Updated.IsZero() {
		status += "  ·  " + clock(h.Updated)
	}
	return status
}

// messageField is the row at the bottom: a picture, then the text. Where the
// server does not let this account post, it says so instead.
func (a *App) messageField() {
	if !a.canPost() {
		a.round(35, 1311, Width-70, 104, 52, mist)
		a.icon("lock", 94, 1362, 41, secondary)
		a.label(140, 1375, 33, a.fit(tr("You can read here, but not post."), 33, 860), secondary)
		return
	}
	x := 35
	if a.canAttach() {
		a.round(35, 1311, 104, 104, 52, mist)
		a.icon("image", 87, 1363, 46, secondary)
		a.hit(27, 1303, 120, 120, a.openPictures)
		x = 155
	}
	a.round(x, 1311, 1037-x, 104, 52, mist)
	a.icon("edit", x+61, 1363, 43, secondary)
	if d := a.draftFor(a.room.ID); d != nil {
		label := tr("Draft")
		w := a.width(label, -27) + 38
		a.round(x+102, 1336, w, 54, 16, black)
		a.label(x+121, 1373, -27, label, white)
		a.text(x+120+w, 1375, 32, a.fit(conceal(d.Before+d.After, false), 32, 775-x-w))
	} else {
		a.label(x+113, 1375, 34, a.fit(trf("Message %s", a.roomLabel()), 34, 767-x), secondary)
	}
	a.icon("smile", 968, 1363, 52, secondary)
	a.hit(917, 1303, 125, 120, func() { a.writeNew(""); a.keyboard = "emoji" })
	a.hit(x-8, 1303, 925-x, 120, func() { a.writeNew("") })
}
func (a *App) preview() {
	a.top(a.mediaTitle, "sync", func() { a.photo = nil; a.move(a.imageFrom); a.full = true }, func() { a.full = true })
	b := a.photo.Bounds()
	w, h := space, max(1, space*b.Dy()/b.Dx())
	if h > 1200 {
		w = max(1, 1200*b.Dx()/b.Dy())
		h = 1200
	}
	x, y := (Width-w)/2, 186+(1200-h)/2
	xdraw.NearestNeighbor.Scale(a.Gray, image.Rect(x, y, x+w, y+h), a.photo, b, draw.Src, nil)
}
