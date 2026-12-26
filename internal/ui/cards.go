package ui

import (
	"fmt"
	"strings"

	"discodle/internal/client"
)

// The feed uses a short measured version of the detail document. A single
// large card cannot crowd out the navigation strip or be split mid-control.
type chatLine struct {
	body     []mdRow
	card     *peek
	hasBar   bool
	whisper  bool // only this account can see the post
	reusable bool // another post cannot change how this one reads
}

func (l chatLine) height() int {
	y := l.card.height()
	for _, r := range l.body {
		y += r.height()
	}
	if l.hasBar {
		y += barGap
	}
	if l.whisper {
		y += whisperH
	}
	return y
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

// activity describes an invitation into something that only Discord's own
// apps can run: a game, an Activity, a listening party. The post itself has
// no text, but it names the application.
func activity(m *client.Message) *peek {
	launched := m.Interaction != nil && m.Interaction.Command == 4
	named := m.Application != nil && m.Application.Name != ""
	bare := m.Content == "" && len(m.Embeds)+len(m.Attachments)+len(m.Components)+len(m.Stickers)+len(m.Snapshots) == 0 &&
		m.Poll == nil && systemLabel(*m) == "" && m.Flags&client.FlagLoading == 0
	if m.Activity == nil && !(launched && bare) && !(named && bare) {
		return nil
	}
	p := &peek{icon: "play", kind: tr("Activity"), title: tr("An activity in Discord"), sub: tr("Open Discord to join")}
	if named {
		p.title = m.Application.Name
	} else if launched && m.Author.Bot {
		p.title = m.Author.Display()
	}
	if m.Activity != nil {
		if m.Activity.Name != "" {
			p.title = m.Activity.Name
		}
		switch m.Activity.Type {
		case 2:
			p.kind, p.sub = tr("Invitation to watch"), tr("Open Discord to watch")
		case 3:
			p.kind, p.sub = tr("Invitation to listen along"), tr("Open Discord to listen")
		case 5:
			p.kind, p.sub = tr("Asks to join your game"), tr("Open Discord to answer")
		default:
			p.kind = tr("Invitation to join")
		}
	}
	return p
}

func seconds(d float64) string {
	n := max(0, int(d+.5))
	return fmt.Sprintf("%d:%02d", n/60, n%60)
}

func compact(m *client.Message) *peek {
	if m.Truncated {
		return &peek{icon: "inbox", kind: tr("Large message"), title: tr("Open for available content")}
	}
	if m.Flags&client.FlagHasSnapshot != 0 || len(m.Snapshots) > 0 {
		s := tr("Original unavailable")
		if len(m.Snapshots) > 0 {
			s = messageText(m.Snapshots[0].Message)
		}
		return &peek{icon: "forward", kind: tr("Forwarded"), title: s, sub: tr("View original content")}
	}
	if p := activity(m); p != nil {
		return p
	}
	if m.Flags&client.FlagVoice != 0 && len(m.Attachments) > 0 {
		return &peek{icon: "voice", kind: tr("Voice message"), title: seconds(m.Attachments[0].Duration), sub: tr("Open Discord to listen")}
	}
	if m.Flags&client.FlagComponentsV2 == 0 {
		if m.Poll != nil {
			return &peek{icon: "grid", kind: tr("Poll"), title: m.Poll.Question.Text, poll: m.Poll}
		}
		if len(m.Embeds) > 0 && !spoilerLink(m.Content) && m.Flags&client.FlagSuppressEmbeds == 0 {
			e := &m.Embeds[0]
			if e.Sensitive() {
				return &peek{icon: "lock", kind: tr("Protected"), title: tr("Open in Discord")}
			}
			label := linkHost(e.URL)
			if e.Author != nil {
				label = e.Author.Name
			} else if e.Provider != nil {
				label = e.Provider.Name
			}
			if label == "" {
				label = tr("Embed")
			}
			title, desc := e.Title, e.Description
			if title == "" {
				title, desc = desc, ""
			}
			if title == "" {
				title = tr("Link preview")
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
			return &peek{icon: "smile", kind: tr("Sticker"), title: m.Stickers[0].Name, sub: tr("Tap to view"), sticker: &m.Stickers[0]}
		}
	}
	if len(m.Components) > 0 || m.Flags&client.FlagComponentsV2 != 0 {
		p := &peek{icon: "grid", kind: tr("App message")}
		var controls []string
		var read func([]client.Component, int)
		read = func(cs []client.Component, depth int) {
			if depth > 6 {
				return
			}
			for _, c := range cs {
				if c.Spoiler {
					controls = append(controls, tr("Spoiler"))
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
					controls = append(controls, trf("Gallery · %d", len(c.Items)))
				case 11, 13:
					p.icon = "image"
				}
			}
		}
		read(m.Components, 0)
		if p.title == "" {
			p.title = tr("Message components")
		}
		if len(controls) > 0 {
			p.sub = strings.Join(controls, "   /   ")
		}
		if p.sub == "" {
			p.sub = tr("Open details")
		}
		return p
	}
	return nil
}

// The start of a post, long enough for four lines of the narrowest text.
const snippetRunes = 1500

func (a *App) snippet(m client.Message) chatLine {
	card := compact(&m)
	body := m.Content
	if m.Flags&client.FlagComponentsV2 != 0 {
		body = ""
	}
	if sys := systemLabel(m); sys != "" {
		body = strings.TrimSpace("> " + sys + "\n" + systemDetail(m))
	}
	if body == "" && card == nil {
		body = messageText(m)
	}
	rs := []rune(conceal(body, false))
	cut := len(rs) > snippetRunes
	if cut {
		rs = rs[:snippetRunes]
	}
	size := a.messageSize()
	rows := a.markdown(&m, string(rs), size, chatW, 5, false)
	if len(rows) == 0 && card == nil {
		rows = []mdRow{{size: size, runs: []span{{text: tr("Open this message in Discord")}}}}
	}
	// Mentions can acquire names from the new post or lose them with an
	// evicted one. Re-resolve those even when the post itself is unchanged.
	line := chatLine{
		body: rows[:min(4, len(rows))], card: card,
		hasBar: len(m.Reactions) > 0 || hasFiles(&m), whisper: m.Flags&client.FlagEphemeral != 0,
		reusable: !strings.Contains(body, "<@") && !strings.Contains(body, "<#"),
	}
	// Even four rows of large emoji over a poll must fit on their own
	// page, including the date and the voice controls.
	room := a.chatFloor() - chatTop - dayGap - nameGap - 14
	if m.Reply != nil || invoked(&m) {
		room -= headGap
	}
	for len(line.body) > 1 && line.height() > room {
		line.body = line.body[:len(line.body)-1]
	}
	if n := len(line.body); n > 0 && (cut || n < len(rows)) {
		a.trail(&line.body[n-1], chatW-2*line.body[n-1].size)
	}
	return line
}

// trail ends a line with an ellipsis, after making room for it.
func (p *paper) trail(r *mdRow, width int) {
	used := r.indent
	for _, s := range r.runs {
		used += s.width
	}
	for n := len(r.runs) - 1; n >= 0 && used > width; n-- {
		l := &r.runs[n]
		used -= l.width
		if left := width - used; l.emoji == "" && left > 40 {
			l.text = strings.TrimSuffix(p.fit(l.text, r.font(l.style), left), "…")
			l.width = p.width(l.text, r.font(l.style))
			break
		}
		r.runs = r.runs[:n]
	}
	r.runs = append(r.runs, span{text: "…", width: r.size})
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
		hint := tr("View choices & vote")
		if poll.Closed() {
			hint = tr("View final results")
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
