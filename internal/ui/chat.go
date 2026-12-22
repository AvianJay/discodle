package ui

import (
	"fmt"
	"image"
	"image/draw"

	"time"

	"discodle/internal/client"
	xdraw "golang.org/x/image/draw"
)

const (
	chatX    = 150
	chatW    = Width - chatX - margin
	textSize = 37
	leading  = 51
	chatTop  = 150
	chatEnd  = 1194
)

var reactions = []string{"👍", "❤️", "🎉", "👀", "✅"}

func date(t time.Time) string { return t.Local().Format("Monday, Jan 2") }
func sameDay(a, b time.Time) bool {
	y, m, d := a.Local().Date()
	yy, mm, dd := b.Local().Date()
	return y == yy && m == mm && d == dd
}
func joins(a, b client.Message) bool {
	delta := b.Timestamp.Sub(a.Timestamp)
	return b.Type == 0 && a.Type == 0 && b.Reply == nil && a.Author.ID != "" && a.Author.ID == b.Author.ID && delta >= 0 && delta < 5*time.Minute && sameDay(a.Timestamp, b.Timestamp)
}

// Index ranges count from newest to oldest, while each page is painted in
// chronological order. The last row never vanishes beneath the composer.
type chatPage struct{ start, end int }

func (h *history) layout(start, end int, draw func(index, y int, stamp, header bool)) int {
	y := 0
	for i := end - 1; i >= start; i-- {
		m := h.Messages[i]
		first := i == end-1
		day := first || !sameDay(h.Messages[i+1].Timestamp, m.Timestamp)
		header := first || !joins(h.Messages[i+1], m)
		if !first && header && !day {
			y += 27
		}
		if draw != nil {
			draw(i, y, day, header)
		}
		if day {
			y += 77
		}
		if m.Reply != nil {
			y += 57
		}
		if header {
			y += 49
		}
		y += len(h.cards[i].body)*leading + h.cards[i].card.height()
		if h.cards[i].hasBar {
			y += 82
		}
		y += 14
	}
	return y
}
func (a *App) paginate(h *history) []chatPage {
	if len(h.cards) == len(h.Messages) && h.pages != nil {
		return h.pages
	}
	h.cards = make([]chatLine, len(h.Messages))
	h.pages = nil
	for i, m := range h.Messages {
		h.cards[i] = a.snippet(m)
	}
	for start := 0; start < len(h.Messages); {
		end := start + 1
		for end < len(h.Messages) && h.layout(start, end+1, nil) <= chatEnd-chatTop {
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
func (a *App) pageContaining(h *history, index int) int {
	pages := a.paginate(h)
	for i, page := range pages {
		if index < page.end {
			return i
		}
	}
	return len(pages) - 1
}
func (a *App) divider(y int, t time.Time) {
	s := date(t)
	w := a.width(s, -25) + 64
	a.fill(margin, y+34, (space-w)/2, 2, light)
	a.fill(536+w/2, y+34, (space-w)/2, 2, light)
	a.center(536, y+43, -25, s, secondary)
}
func (a *App) quote(y int, r *client.Quote) {
	// Follow the avatar gutter into the quoted author; no boxed blockquote.
	a.round(78, y+27, 35, 35, 14, faint)
	a.fill(83, y+32, 36, 33, white)
	a.fill(97, y+27, 36, 5, faint)
	a.avatar(r.Author, chatX, y+8, 41)
	who := a.fit(r.Author.Display(), -28, 238)
	a.label(207, y+39, -28, who, secondary)
	x := 225 + a.width(who, -28)
	s := conceal(r.Content, false)
	if s == "" {
		s = "Attachment"
	}
	a.label(x, y+39, 28, a.fit(s, 28, Width-x-margin), secondary)
}
func (a *App) author(y int, m client.Message, reply bool) {
	a.avatar(m.Author, margin, y+1, 83)
	who := a.fit(m.Author.Display(), -35, 520)
	a.text(chatX, y+34, -35, who)
	a.label(chatX+a.width(who, -35)+23, y+33, 26, m.Timestamp.Local().Format("15:04"), secondary)
	if reply {
		a.icon("reply", 987, y+26, 39, secondary)
		a.hit(921, y-10, 128, 91, func() { a.selected = m; a.writeNew(m.ID) })
	}
}
func (a *App) openPost(m client.Message) {
	a.selected = m
	a.detailPage = 0
	a.revealed = false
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
func (a *App) bar(y int, m client.Message) {
	x := chatX
	if _, ok := m.Image(); ok && m.Flags&client.FlagComponentsV2 == 0 {
		a.round(x, y, 174, 64, 26, mist)
		a.icon("image", x+38, y+32, 34, black)
		a.text(x+66, y+42, -27, "Image")
		a.hit(x, y-8, 174, 80, func() { a.selected = m; a.detailPage = 0; a.imageFrom = "messages"; a.image() })
		x += 190
	} else if len(m.Attachments) > 0 && m.Flags&client.FlagComponentsV2 == 0 {
		a.icon("inbox", x+20, y+32, 38, secondary)
		a.label(x+59, y+43, 28, "File", secondary)
		x += 140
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
		if im := a.emojiImage(r.Emoji); im != nil {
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
	a.page = min(a.page, len(pages)-1)
	page := pages[a.page]
	a.chatHeader(a.backToRooms)
	h.layout(page.start, page.end, func(i, y int, day, header bool) {
		m := h.Messages[i]
		row := h.cards[i]
		y += chatTop
		if day {
			a.divider(y, m.Timestamp)
			y += 77
		}
		top := y
		if m.Reply != nil {
			a.quote(y, m.Reply)
			y += 57
		}
		if header {
			a.author(y, m, true)
			y += 49
		}
		for _, l := range row.body {
			a.drawRow(l, chatX, y, chatW)
			y += leading
		}
		if row.card != nil {
			a.drawCard(y, m, row.card)
			y += row.card.height()
		}
		if row.hasBar {
			a.bar(y+10, m)
			y += 82
		}
		a.hit(25, top, Width-50, y-top+8, func() { a.openPost(m) })
	})
	if page.end == 0 && a.busy == "" {
		a.icon("chat", 536, 566, 92, secondary)
		a.center(536, 682, -42, "No messages here", black)
		a.center(536, 751, 31, "Tap sync to check for new posts.", secondary)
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
	status := "Latest"
	if a.db.Session != "" && !a.db.NoLive {
		status = a.liveStatus()
	}
	if !h.Updated.IsZero() {
		status += "  ·  " + h.Updated.Local().Format("15:04")
	}
	if a.archive != nil {
		status = "Earlier messages"
	} else if a.page != 0 {
		status = fmt.Sprintf("%d / %d", a.page+1, len(pages))
	} else if a.offline {
		status = "Offline copy"
	}
	if !a.latest() && (a.live.refresh || len(a.live.incoming) != 0) && a.feedback() == "" {
		status = "New activity  ·  Jump to latest"
		a.hit(280, 1205, 512, 97, func() { a.load(false, false) })
	}
	a.fill(margin, chatEnd+5, space, 2, light)
	if a.feedback() != "" {
		a.noticeAt(536, 1266, space)
	} else {
		a.pager(27, 1018, 1253, true, status, older, newer)
	}
	// The picture button, then the message field.
	a.round(35, 1311, 104, 104, 52, mist)
	a.icon("image", 87, 1363, 46, secondary)
	a.hit(27, 1303, 120, 120, a.openPictures)
	a.round(155, 1311, 882, 104, 52, mist)
	a.icon("edit", 216, 1363, 43, secondary)
	a.label(268, 1375, 34, a.fit("Message "+a.roomLabel(), 34, 612), secondary)
	a.icon("smile", 968, 1363, 52, secondary)
	a.hit(917, 1303, 125, 120, func() { a.writeNew(""); a.keyboard = "emoji" })
	a.hit(147, 1303, 770, 120, func() { a.writeNew("") })
}
func (a *App) writeNew(reply string) {
	a.draft = ""
	a.reply = reply
	a.move("compose")
	a.edit("draft")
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
