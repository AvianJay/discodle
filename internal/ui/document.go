package ui

import (
	"image"
	"image/draw"
	"strings"

	"discodle/internal/client"
	xdraw "golang.org/x/image/draw"
)

// Documents are laid out before painting. Each slice is a visually atomic
// unit, so a touch target is never split between physical screens.
type block struct {
	height, indent int
	keep           bool
	paint          func(x, y, w int)
}
type document struct {
	a                *App
	m                *client.Message
	blocks           []block
	indent, budget   int
	locked, spoilers bool
	match            int // one-based block number of the first search hit
}

const docWidth = Width - 2*margin

func (d *document) add(h int, keep bool, paint func(x, y, w int)) {
	if len(d.blocks) >= 480 {
		return
	}
	d.blocks = append(d.blocks, block{h, min(d.indent, 3), keep, paint})
}
func (d *document) gap(h int) { d.add(h, false, func(int, int, int) {}) }
func (d *document) rule(divider bool, h int) {
	d.add(h, false, func(x, y, w int) {
		if divider {
			d.a.fill(x, y+h/2, w, 2, line)
		}
	})
}
func (d *document) title(text string, size int, muted bool) {
	if text == "" || len(d.blocks) >= 480 || d.budget <= 0 {
		return
	}
	if strings.Contains(text, "||") {
		d.spoilers = true
	}
	rs := []rune(text)
	if len(rs) > d.budget {
		text = string(rs[:d.budget]) + "…"
	}
	d.budget -= min(d.budget, len(rs))
	a := d.a
	t := uint8(black)
	if muted {
		t = secondary
	}
	for _, s := range a.lines(conceal(text, a.revealed), -size, docWidth-32*min(3, d.indent)-12) {
		d.add(size+17, true, func(x, y, w int) { a.label(x, y+size, -size, s, t) })
	}
}
func (d *document) markdown(s string, sz int) {
	if s == "" || d.budget <= 0 {
		return
	}
	a := d.a
	if strings.Contains(s, "||") {
		d.spoilers = true
	}
	rs := []rune(s)
	if len(rs) > d.budget {
		s = string(rs[:d.budget]) + "…"
	}
	d.budget -= min(d.budget, len(rs))
	terms := a.searchTerms(d.m.ID)
	for _, row := range a.markdown(d.m, s, sz, docWidth-32*min(3, d.indent), max(1, 480-len(d.blocks)), a.revealed) {
		if d.match == 0 && len(terms) != 0 {
			for _, r := range row.runs {
				if i, _ := matchSpan(r.text, terms); i >= 0 {
					d.match = len(d.blocks) + 1
					break
				}
			}
		}
		d.add(row.height()+2, false, func(x, y, w int) { a.drawRow(row, x, y, w, terms) })
	}
}
func (d *document) action(icon, label string, enabled bool, fn func()) {
	a := d.a
	d.add(101, false, func(x, y, w int) {
		fg := uint8(black)
		if !enabled {
			fg = quiet
		}
		a.round(x, y+6, w, 86, 22, mist)
		a.icon(icon, x+53, y+49, 41, fg)
		a.label(x+100, y+60, -31, a.fit(label, -31, w-195), fg)
		if enabled {
			a.icon("forward", x+w-46, y+49, 39, secondary)
			a.hit(x, y, w, 100, fn)
		} else {
			a.icon("lock", x+w-46, y+49, 30, quiet)
		}
	})
}
func (d *document) link(s string) {
	if host := linkHost(s); host != "" {
		d.action("arrow", host, true, func() { d.a.inspectLink(s) })
	}
}
func (d *document) summary(s string) { d.title(s, 27, true) }
func (d *document) hidden() {
	d.spoilers = true
	d.action("lock", tr("Spoiler · tap to reveal this message"), true, d.a.toggleSpoilers)
}
func (d *document) pages(height int) [][]block {
	var pages [][]block
	var page []block
	used := 0
	for i, b := range d.blocks {
		need := b.height
		if b.keep && i+1 < len(d.blocks) {
			need += d.blocks[i+1].height
		}
		if used+need > height && len(page) > 0 {
			pages = append(pages, page)
			used = 0
			page = nil
		}
		page = append(page, b)
		used += b.height
	}
	return append(pages, page)
}
func (a *App) toggleSpoilers() { a.revealed = !a.revealed; a.detailPage = 0 }
func (a *App) document(m *client.Message) *document {
	d := &document{a: a, m: m, budget: 26000}
	d.message(m, 0)
	if len(d.blocks) == 0 {
		d.summary(tr("No supported content in this message."))
	}
	if d.budget <= 0 || len(d.blocks) >= 480 || m.Truncated {
		d.blocks = d.blocks[:min(len(d.blocks), 479)]
		d.add(51, false, func(x, y, w int) {
			a.label(x, y+36, -26, tr("Large message shortened. Open in Discord for more."), secondary)
		})
	}
	return d
}
func (d *document) message(m *client.Message, depth int) {
	if depth > 2 || d.budget <= 0 || len(d.blocks) >= 480 {
		return
	}
	parent := d.m
	d.m = m
	defer func() { d.m = parent }()
	if s := systemLabel(*m); s != "" {
		d.summary(s)
	}
	if m.Type == 19 && m.Reply == nil {
		d.summary(tr("Reply · original unavailable"))
	}
	if m.Flags&client.FlagComponentsV2 == 0 {
		d.markdown(m.Content, d.a.messageSize()-1)
		if m.Flags&client.FlagSuppressEmbeds == 0 && (d.a.revealed || !spoilerLink(m.Content)) {
			for i := range m.Embeds {
				d.embed(&m.Embeds[i])
			}
		}
		for _, s := range m.Stickers {
			d.media([]tileData{{s.Attachment(), tr("Sticker") + " · " + s.Name}})
		}
		for _, f := range m.Attachments {
			if f.Hidden() {
				d.summary(tr("Protected attachment · open in Discord"))
				continue
			}
			name := f.Filename
			if f.Size > 0 {
				name += "  ·  " + shotSize(int64(f.Size))
			}
			d.media([]tileData{{f, name}})
			if f.Description != "" {
				d.markdown(f.Description, 29)
			}
		}
		if m.Poll != nil {
			d.poll(m.Poll)
		}
	}
	d.components(m.Components, 0)
	if len(m.Snapshots) > 0 {
		for i := range m.Snapshots {
			d.rule(true, 30)
			d.summary(tr("FORWARDED"))
			d.indent++
			was := d.locked
			d.locked = true
			d.message(&m.Snapshots[i].Message, depth+1)
			d.locked = was
			d.indent--
		}
	} else if m.Flags&client.FlagHasSnapshot != 0 {
		d.summary(tr("Forwarded message unavailable"))
	}
	if m.Edited != nil {
		d.summary(trf("Edited · %s", shortDate(*m.Edited)+"  "+clock(*m.Edited)))
	}
}
func (d *document) embed(e *client.Embed) {
	d.gap(21)
	d.indent++
	defer func() { d.indent-- }()
	if e.Sensitive() {
		d.summary(tr("Sensitive preview · open in Discord"))
		return
	}
	if e.Provider != nil {
		d.summary(e.Provider.Name)
	}
	if e.Author != nil {
		d.summary(e.Author.Name)
		if e.Author.URL != "" {
			d.link(e.Author.URL)
		}
	}
	d.title(e.Title, 39, false)
	d.markdown(e.Description, 33)
	for i := 0; i < len(e.Fields); i++ {
		f := e.Fields[i]
		d.gap(10)
		if i+1 < len(e.Fields) && f.Inline && e.Fields[i+1].Inline && shortField(f) && shortField(e.Fields[i+1]) {
			next := e.Fields[i+1]
			i++
			d.add(112, false, func(x, y, w int) {
				for j, pair := range []client.EmbedField{f, next} {
					left := x + j*w/2
					d.a.label(left, y+29, -27, pair.Name, secondary)
					d.a.text(left, y+81, -35, pair.Value)
				}
			})
			continue
		}
		d.title(f.Name, 30, false)
		d.markdown(f.Value, 32)
	}
	var tiles []tileData
	if e.Thumbnail != nil {
		tiles = append(tiles, tileData{d.resolve(*e.Thumbnail), tr("Thumbnail")})
	}
	if e.Image != nil {
		tiles = append(tiles, tileData{d.resolve(*e.Image), tr("Image")})
	}
	d.media(tiles)
	if e.Video != nil || e.Audio != nil {
		d.summary(tr("Media playback requires Discord"))
	}
	if e.URL != "" {
		d.link(e.URL)
	}
	if e.Footer != nil {
		d.summary(e.Footer.Text)
	}
	if e.Timestamp != nil {
		d.summary(longDate(*e.Timestamp) + "  ·  " + clock(*e.Timestamp))
	}
	if len(e.Components) > 0 {
		was := d.locked
		d.locked = true
		d.components(e.Components, 1)
		d.locked = was
	}
}
func shortField(f client.EmbedField) bool {
	return len(f.Name) <= 11 && len(f.Value) <= 11 && !strings.ContainsAny(f.Name+f.Value, "*_~`|<>\n[]")
}

type tileData struct {
	att  client.Attachment
	name string
}

func (d *document) media(tiles []tileData) {
	a := d.a
	for i := 0; i < len(tiles); i += 2 {
		pair := tiles[i:min(i+2, len(tiles))]
		d.add(161, false, func(x, y, w int) {
			for j, tile := range pair {
				width := (w+14)/len(pair) - 14
				left := x + j*(width+14)
				top := y + 9
				name := tile.name
				if name == "" {
					name = tr("Media")
				}
				a.round(left, top, width, 142, 23, mist)
				can := tile.att.Allowed()
				sub := tr("Open in Discord")
				if can {
					sub = tr("View image")
				}
				im := a.pics.cache["media:"+tile.att.URL].img
				if im != nil && can {
					iw, ih := im.Rect.Dx(), im.Rect.Dy()
					side := max(iw, ih)
					iw, ih = max(1, 116*iw/side), max(1, 116*ih/side)
					px, py := left+76-iw/2, top+71-ih/2
					xdraw.ApproxBiLinear.Scale(a.Gray, image.Rect(px, py, px+iw, py+ih), im, im.Bounds(), draw.Src, nil)
				} else {
					icon := "image"
					if !can {
						icon = "inbox"
					}
					a.icon(icon, left+76, top+71, 60, secondary)
				}
				a.text(left+155, top+61, -29, a.fit(name, -29, width-173))
				a.label(left+155, top+106, 26, a.fit(sub, 26, width-173), secondary)
				if can {
					a.hit(left, top, width, 142, func() { a.previewMedia(tile.att, name) })
				}
			}
		})
	}
}
func (d *document) components(cs []client.Component, depth int) {
	if depth > 7 {
		d.summary(tr("Nested component limit"))
		return
	}
	for _, c := range cs {
		if len(d.blocks) >= 480 {
			return
		}
		if c.Spoiler {
			d.spoilers = true
			if !d.a.revealed {
				d.hidden()
				continue
			}
		}
		switch c.Type {
		case 1:
			d.components(c.Components, depth+1)
		case 2, 3, 5, 6, 7, 8:
			name := controlName(c)
			enabled := !d.locked && d.m.CanInteract(c)
			icon := "arrow"
			if c.Type != 2 {
				icon = "down"
			}
			if c.Type == 2 && c.Style == 5 && linkHost(c.URL) != "" && !c.Disabled {
				d.action(icon, name+"  ·  "+linkHost(c.URL), true, func() { d.a.inspectLink(c.URL) })
				continue
			}
			if !enabled && !c.Disabled {
				name += "  ·  " + tr("Discord only")
			}
			d.action(icon, name, enabled, func() { d.a.startControl(c) })
		case 9:
			d.components(c.Components, depth+1)
			if c.Accessory != nil {
				d.components([]client.Component{*c.Accessory}, depth+1)
			}
		case 10:
			d.markdown(c.Content, 34)
		case 11, 13:
			source := c.Media
			name := c.Description
			if c.Type == 13 {
				source = c.File
				name = c.Name
			}
			if name == "" {
				name = tr("Thumbnail")
				if c.Type == 13 {
					name = tr("File")
				}
			}
			if source != nil {
				d.media([]tileData{{d.resolve(*source), name}})
			} else {
				d.summary(tr("Unavailable media"))
			}
		case 12:
			var tiles []tileData
			for i, it := range c.Items {
				if it.Spoiler {
					d.spoilers = true
					if !d.a.revealed {
						d.media(tiles)
						tiles = nil
						d.hidden()
						continue
					}
				}
				name := it.Description
				if name == "" {
					name = trf("Photo %d", i+1)
				}
				tiles = append(tiles, tileData{d.resolve(it.Media), name})
			}
			d.media(tiles)
		case 14:
			h := 27
			if c.Spacing == 2 {
				h = 51
			}
			d.rule(c.Divider, h)
		case 17:
			d.gap(16)
			d.indent++
			d.components(c.Components, depth+1)
			d.indent--
			d.gap(12)
		case 18:
			d.title(c.Label, 28, true)
			if c.Component != nil {
				d.components([]client.Component{*c.Component}, depth+1)
			}
		case 24:
			for _, item := range c.Items {
				d.title(item.Label, 30, false)
				d.components(item.Components, depth+1)
			}
		default:
			d.summary(trf("Component %d · open in Discord", c.Type))
		}
	}
}
func (d *document) resolve(media client.Media) client.Attachment {
	return d.m.MediaAttachment(media)
}
func (d *document) poll(p *client.Poll) {
	d.gap(15)
	d.indent++
	d.summary(tr("POLL"))
	d.title(p.Question.Text, 37, false)
	if d.locked {
		for _, answer := range p.Answers {
			d.markdown("• "+answer.Media.Text, 31)
		}
	} else {
		d.action("grid", tr("View choices and results"), true, d.a.openPoll)
	}
	d.indent--
}

func (a *App) detail() {
	m := &a.selected
	back := func() { a.move(a.detailFrom) }
	var reply func()
	if a.canReply(*m) {
		reply = func() { a.writeNew(m.ID) }
	}
	a.top(tr("Message"), "reply", back, reply)
	more := 1002
	if reply != nil {
		more = 884
	}
	a.tool("more", more, 75, 48, func() { a.openOptions(*m) })
	if canBookmark(m, a.room.ID) {
		a.tool(a.bookmarkIcon(a.room.ID, m.ID), more-118, 75, 44, func() { a.markPost(*m) })
	}
	y := 178
	if m.Reply != nil {
		a.quote(y, m)
		y += 59
	} else if invoked(m) {
		a.usedCommand(y, m)
		y += 59
	}
	a.author(y, *m, false, true)
	y += 111
	d := a.document(m)
	pages := d.pages(1072 - y)
	if a.detailPage < 0 {
		a.detailPage = 0
		for i, page := range pages {
			d.match -= len(page)
			if d.match <= 0 {
				a.detailPage = i
				break
			}
		}
	}
	a.detailPage = min(a.detailPage, len(pages)-1)
	idx := a.detailPage
	for _, b := range pages[idx] {
		for i := 0; i < b.indent; i++ {
			a.fill(margin+32*i, y, 6, b.height, secondary)
		}
		b.paint(margin+32*b.indent, y, docWidth-32*b.indent)
		y += b.height
	}
	var prev, next func()
	if idx > 0 {
		prev = func() { a.detailPage--; a.move("detail") }
	}
	if idx+1 < len(pages) {
		next = func() { a.detailPage++; a.move("detail") }
	}
	if a.feedback() != "" {
		a.noticeAt(536, 1133, space)
		a.hit(margin, 1074, space, 103, func() { a.notice = "" })
	} else if len(pages) > 1 {
		a.pager(margin, space, 1128, false, fmtPages(idx, len(pages)), prev, next)
	}
	a.fill(margin, 1186, space, 2, light)
	if isPrivate(*m) {
		a.center(536, 1262, 31, tr("Only you can see this post."), secondary)
	} else {
		for i, e := range reactions {
			emoji, count, me := e, 0, false
			for _, r := range m.Reactions {
				if r.Emoji.ID == "" && strings.TrimSuffix(r.Emoji.Name, "\ufe0f") == strings.TrimSuffix(e, "\ufe0f") {
					emoji, count, me = r.Emoji.Name, r.Count, r.Me
					break
				}
			}
			a.chip(margin+i*201, 1216, 182, emoji, count, me, func() { a.reaction(emoji) })
		}
	}
	var row []button
	if reply != nil {
		row = append(row, button{tr("Reply"), reply})
	}
	switch {
	case d.spoilers:
		name := tr("Reveal spoilers")
		if a.revealed {
			name = tr("Hide spoilers")
		}
		row = append(row, button{name, a.toggleSpoilers})
	case m.Poll != nil:
		row = append(row, button{tr("Open poll"), a.openPoll})
	default:
		row = append(row, button{tr("Options"), func() { a.openOptions(*m) }})
	}
	a.buttonRow(1316, row...)
}
