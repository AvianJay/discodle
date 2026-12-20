package ui

import (
	"fmt"
	"strings"

	"discodle/internal/client"
)

// The feed uses a short measured version of the detail document. A single
// large card cannot crowd out the navigation strip or be split mid-control.
type chatLine struct {
	body   []mdRow
	hasBar bool
	card   *peek
}
type peek struct {
	icon, kind, title, sub string
	poll                   *client.Poll
	sticker                *client.Sticker
}

func (p *peek) height() int {
	if p == nil {
		return 0
	}
	if p.poll != nil {
		return 303
	}
	return 177
}
func compact(m *client.Message) *peek {
	if m.Truncated {
		return &peek{icon: "inbox", kind: "Large message", title: "Open for available content"}
	}
	if m.Flags&client.FlagHasSnapshot != 0 || len(m.Snapshots) > 0 {
		s := "Original unavailable"
		if len(m.Snapshots) > 0 {
			s = messageText(m.Snapshots[0].Message)
		}
		return &peek{icon: "forward", kind: "Forwarded", title: s, sub: "View original content"}
	}
	if m.Flags&client.FlagComponentsV2 == 0 {
		if m.Poll != nil {
			return &peek{icon: "grid", kind: "Poll", title: m.Poll.Question.Text, poll: m.Poll}
		}
		if len(m.Embeds) > 0 && !spoilerLink(m.Content) && m.Flags&client.FlagSuppressEmbeds == 0 {
			e := &m.Embeds[0]
			if e.Sensitive() {
				return &peek{icon: "lock", kind: "Protected", title: "Open in Discord"}
			}
			label := linkHost(e.URL)
			if e.Author != nil {
				label = e.Author.Name
			} else if e.Provider != nil {
				label = e.Provider.Name
			}
			if label == "" {
				label = "Embed"
			}
			title, desc := e.Title, e.Description
			if title == "" {
				title, desc = desc, ""
			}
			if title == "" {
				title = "Link preview"
			}
			if desc == "" {
				desc = linkHost(e.URL)
			}
			icon := "inbox"
			if e.Image != nil || e.Thumbnail != nil {
				icon = "image"
			}
			return &peek{icon: icon, kind: label, title: title, sub: desc}
		}
		if len(m.Stickers) > 0 {
			return &peek{icon: "smile", kind: "Sticker", title: m.Stickers[0].Name, sub: "Tap to view", sticker: &m.Stickers[0]}
		}
	}
	if len(m.Components) > 0 || m.Flags&client.FlagComponentsV2 != 0 {
		p := &peek{icon: "grid", kind: "App message"}
		var controls []string
		var read func([]client.Component, int)
		read = func(cs []client.Component, depth int) {
			if depth > 6 {
				return
			}
			for _, c := range cs {
				if c.Spoiler {
					controls = append(controls, "Spoiler")
					continue
				}
				switch c.Type {
				case 1, 9, 17:
					read(c.Components, depth+1)
					if c.Accessory != nil {
						read([]client.Component{*c.Accessory}, depth+1)
					}
				case 10:
					s, tail, _ := strings.Cut(conceal(c.Content, false), "\n")
					if p.title == "" {
						p.title = strings.TrimLeft(s, "# ")
						p.sub = tail
					} else if p.sub == "" {
						p.sub = s
					}
				case 2, 3, 5, 6, 7, 8:
					controls = append(controls, controlName(c))
				case 12:
					controls = append(controls, fmt.Sprintf("Gallery · %d", len(c.Items)))
				case 11, 13:
					p.icon = "image"
				}
			}
		}
		read(m.Components, 0)
		if p.title == "" {
			p.title = "Message components"
		}
		if len(controls) > 0 {
			p.sub = strings.Join(controls, "   /   ")
		}
		if p.sub == "" {
			p.sub = "Open details"
		}
		return p
	}
	return nil
}
func (p *paper) snippet(m client.Message) chatLine {
	card := compact(&m)
	body := m.Content
	if m.Flags&client.FlagComponentsV2 != 0 {
		body = ""
	}
	if sys := systemLabel(m); sys != "" {
		body = "> " + sys + "\n" + body
		body = strings.TrimSpace(body)
	}
	if body == "" && card == nil {
		body = messageText(m)
	}
	rs := []rune(conceal(body, false))
	cut := len(rs) > 280
	if cut {
		rs = rs[:280]
	}
	rows := p.markdown(&m, string(rs), textSize, chatW, 5, false)
	if cut || len(rows) > 4 {
		if len(rows) > 4 {
			rows = rows[:4]
		}
		if len(rows) > 0 {
			r := &rows[len(rows)-1]
			w := 0
			for _, s := range r.runs {
				w += s.width
			}
			if w > chatW-73 && len(r.runs) > 0 {
				l := &r.runs[len(r.runs)-1]
				l.text = p.fit(l.text, r.font(l.style), max(35, l.width-60))
				l.width = p.width(l.text, r.font(l.style))
			}
			r.runs = append(r.runs, span{text: "…", width: 38})
		}
	}
	if len(rows) == 0 && card == nil {
		rows = []mdRow{{size: textSize, runs: []span{{text: "[Open message]"}}}}
	}
	return chatLine{body: rows, card: card, hasBar: len(m.Reactions) > 0 || len(m.Attachments) > 0 && m.Flags&client.FlagComponentsV2 == 0}
}
func (a *App) drawCard(y int, m client.Message, p *peek) {
	h := p.height()
	x, w := chatX, chatW
	a.round(x, y+6, w, h-15, 21, mist)
	a.round(x, y+19, 7, h-40, 3, secondary)
	a.icon(p.icon, x+49, y+44, 36, secondary)
	a.label(x+87, y+54, -26, a.fit(conceal(p.kind, false), -26, w-173), secondary)
	a.icon("forward", x+w-49, y+50, 36, secondary)
	clean := func(s string) string {
		var text strings.Builder
		for _, run := range a.inline(&m, conceal(s, false), 0) {
			text.WriteString(run.text)
		}
		return strings.TrimSpace(text.String())
	}
	a.text(x+34, y+103, -33, a.fit(clean(p.title), -33, w-66))
	if p.poll != nil {
		poll := p.poll
		maxVotes := 1
		for _, answer := range poll.Answers {
			maxVotes = max(maxVotes, poll.Count(answer.ID).Count)
		}
		for i, ans := range poll.Answers[:min(2, len(poll.Answers))] {
			yy := y + 128 + i*53
			n := poll.Count(ans.ID).Count
			bar := int(float64(w-78) * float64(max(0, n)) / float64(maxVotes))
			if bar > 0 {
				a.round(x+32, yy, bar, 44, 9, line)
			}
			a.text(x+48, yy+32, 28, a.fit(clean(ans.Media.Text), 28, w-242))
			if poll.Results != nil {
				a.right(x+w-56, yy+32, -28, fmt.Sprint(n))
			}
		}
		hint := "View choices & vote"
		if poll.Closed() {
			hint = "View final results"
		}
		a.label(x+35, y+265, -26, hint, secondary)
		a.hit(x, y, w, h, func() { a.openPost(m); a.openPoll() })
		return
	}
	a.label(x+34, y+144, 28, a.fit(clean(p.sub), 28, w-78), secondary)
	if p.sticker != nil {
		att := p.sticker.Attachment()
		if im := a.pics.cache["media:"+att.URL].img; im != nil && att.Allowed() {
			a.crop(im, x+w-196, y+22, 127, 12)
		}
		if att.Allowed() {
			a.hit(x, y, w, h, func() { a.previewMedia(att, p.title) })
		}
	}
}
