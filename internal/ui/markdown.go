package ui

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"discodle/internal/client"
)

// Resolve only data actually present in this response. In particular a mention
// must never fan out into member/role requests or reveal a hidden spoiler.
var markup = regexp.MustCompile("`[^`\\n]+`|" + `<(@[!&]?|#)\d+>|<a?:[A-Za-z0-9_]+:\d+>|<t:\d+(:[a-zA-Z])?>|\[[^\]\n]+\]\(https?://[^)\s]+\)|https?://[^\s<>]+|\*\*|__|~~|\*|_`)

func conceal(s string, show bool) string {
	if !strings.Contains(s, "||") {
		return s
	}
	// Ambiguous or unbalanced markup must not invert all later masks. Code
	// fences and escapes may themselves contain literal double pipes.
	if !show && (strings.Count(s, "||")%2 != 0 || strings.ContainsAny(s, "`\\")) {
		return s[:strings.Index(s, "||")] + " [Spoiler]"
	}
	v := strings.Split(s, "||")
	for i := 1; i < len(v); i += 2 {
		if !show {
			v[i] = " [Spoiler] "
		}
	}
	return strings.Join(v, "")
}
func linkHost(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.Hostname()
}
func mention(m *client.Message, s string) string {
	id := strings.Trim(s, "<@!&#>")
	if strings.HasPrefix(s, "<@&") {
		if m.Resolved != nil {
			if r := m.Resolved.Roles[id]; r.Name != "" {
				return "@" + r.Name
			}
		}
		return "@role·" + tailID(id)
	}
	if s[1] == '#' {
		for _, c := range m.MentionChannels {
			if c.ID == id {
				return "#" + c.Name
			}
		}
		if m.Resolved != nil {
			if c := m.Resolved.Channels[id]; c.Name != "" {
				return "#" + c.Name
			}
		}
		return "#channel·" + tailID(id)
	}
	if m.Resolved != nil {
		if n := m.Resolved.Members[id].Nick; n != "" {
			return "@" + n
		}
		if u := m.Resolved.Users[id]; u.Username != "" {
			return "@" + u.Display()
		}
	}
	for _, u := range m.Mentions {
		if u.ID == id {
			return "@" + u.Display()
		}
	}
	if m.Author.ID == id {
		return "@" + m.Author.Display()
	}
	return "@user·" + tailID(id)
}
func tailID(id string) string { return id[max(0, len(id)-4):] }
func readableTime(raw string) string {
	v := strings.Split(strings.Trim(raw, "<>"), ":")
	n, e := strconv.ParseInt(v[1], 10, 64)
	if e != nil || n > 253402300799 {
		return raw
	}
	return time.Unix(n, 0).Local().Format("Jan 2, 2006 15:04")
}

func systemLabel(m client.Message) string {
	switch m.Type {
	case 0, 19, 20, 23:
		return ""
	case 1, 2:
		target := "a member"
		if len(m.Mentions) > 0 {
			target = m.Mentions[0].Display()
		}
		if m.Type == 1 {
			return "Added " + target
		}
		return "Removed " + target
	case 3:
		return "Started a call"
	case 4:
		return "Changed the channel name"
	case 5:
		return "Updated the channel icon"
	case 6:
		return "Pinned a message"
	case 7:
		return "Joined the server"
	case 8:
		return "Boosted the server"
	case 9, 10, 11:
		return fmt.Sprintf("Boosted the server · Level %d", m.Type-8)
	case 12:
		return "Following a channel"
	case 14, 15, 16, 17:
		return "Server discovery update"
	case 18:
		if m.Thread != nil && m.Thread.Name != "" {
			return "Started thread · " + m.Thread.Name
		}
		return "Started a thread"
	case 21:
		return "Thread starter"
	case 22:
		return "Invite reminder"
	case 24:
		return "Auto-moderation action"
	case 25, 26, 32:
		return "Subscription update"
	case 27:
		return "Stage started"
	case 28:
		return "Stage ended"
	case 29:
		return "Stage speaker"
	case 31:
		return "Stage topic changed"
	case 36, 37, 38, 39:
		return "Server safety update"
	case 44:
		return "Purchase notification"
	case 46:
		return "Poll results"
	default:
		return fmt.Sprintf("Unsupported message type %d", m.Type)
	}
}
func messageText(m client.Message) string {
	if m.Content != "" && m.Flags&client.FlagComponentsV2 == 0 {
		return conceal(m.Content, false)
	}
	if m.Poll != nil {
		return "Poll · " + conceal(m.Poll.Question.Text, false)
	}
	if m.Flags&client.FlagHasSnapshot != 0 || len(m.Snapshots) > 0 {
		return "Forwarded message"
	}
	if len(m.Components) > 0 || m.Flags&client.FlagComponentsV2 != 0 {
		return "Interactive message"
	}
	if len(m.Embeds) > 0 && !m.Embeds[0].Sensitive() && !spoilerLink(m.Content) && m.Flags&client.FlagSuppressEmbeds == 0 {
		return "Preview · " + conceal(m.Embeds[0].Title, false)
	}
	if len(m.Attachments) > 0 {
		if m.Attachments[0].Hidden() {
			return "Spoiler attachment"
		}
		return m.Attachments[0].Filename
	}
	if len(m.Stickers) > 0 {
		return "Sticker · " + m.Stickers[0].Name
	}
	if label := systemLabel(m); label != "" {
		return label
	}
	return "[No text content]"
}
func spoilerLink(s string) bool {
	return strings.Contains(s, "||") && strings.Contains(s, "://")
}

type format byte

const (
	bold format = 1 << iota
	emphasis
	underline
	strike
	mono
	tag
)

type span struct {
	text, href, emoji string
	style             format
	width             int
}
type mdRow struct {
	runs        []span
	size        int
	quote, code bool
}

func (r mdRow) font(f format) int {
	if f&bold != 0 {
		return -r.size
	}
	return r.size
}
func (p *paper) inline(m *client.Message, s string, base format) []span {
	var parts []span
	add := func(t string, f format) {
		if t != "" {
			parts = append(parts, span{text: t, style: f})
		}
	}
	at := 0
	style := base
	for _, b := range markup.FindAllStringIndex(s, 256) {
		add(s[at:b[0]], style)
		raw := s[b[0]:b[1]]
		at = b[1]
		switch {
		case raw[0] == '`':
			add(raw[1:len(raw)-1], style|mono)
		case strings.HasPrefix(raw, "<t:"):
			add(readableTime(raw), style|tag)
		case strings.HasPrefix(raw, "<:") || strings.HasPrefix(raw, "<a:"):
			bits := strings.Split(strings.Trim(raw, "<>"), ":")
			parts = append(parts, span{text: ":" + bits[1] + ":", emoji: bits[2], style: style})
		case raw[0] == '<':
			add(mention(m, raw), style|tag)
		case raw[0] == '[' || strings.HasPrefix(raw, "http"):
			href, t := raw, raw
			if raw[0] == '[' {
				name, u, _ := strings.Cut(raw[1:len(raw)-1], "](")
				href, t = u, name
			}
			if linkHost(href) == "" {
				add(raw, style)
			} else {
				parts = append(parts, span{text: t, href: href, style: style | underline})
			}
		default:
			f := emphasis
			switch raw {
			case "**":
				f = bold
			case "__":
				f = underline
			case "~~":
				f = strike
			}
			if raw == "_" && b[0] > 0 && at < len(s) && s[b[0]-1] != ' ' && s[at] != ' ' {
				add(raw, style)
				continue
			}
			if style&f == 0 && !strings.Contains(s[at:], raw) {
				add(raw, style)
			} else {
				style ^= f
			}
		}
	}
	add(s[at:], style)
	return parts
}

// Wrap styled runs using the same face metrics as rendering. Latin words move
// as a unit where possible; long tokens and Han text can wrap at any rune.
func (p *paper) markdown(m *client.Message, text string, size, width, limit int, show bool) []mdRow {
	if text == "" || limit < 1 {
		return nil
	}
	text = conceal(text, show)
	lines := strings.Split(strings.ReplaceAll(text, "\r", ""), "\n")
	var out []mdRow
	fenced := false
	for _, line := range lines {
		if len(out) >= limit {
			break
		}
		if strings.HasPrefix(line, "```") && strings.Count(line, "```") == 1 {
			fenced = !fenced
			continue
		}
		row := mdRow{size: size, code: fenced}
		style := format(0)
		available := width - 12
		if !fenced {
			switch {
			case strings.HasPrefix(line, "> "):
				row.quote = true
				line = line[2:]
				available -= 30
			case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* "):
				line = "•  " + line[2:]
			case strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### "):
				style |= bold
				line = strings.TrimLeft(line, "# ")
			}
		}
		used := 0
		flush := func() { out = append(out, row); row.runs = nil; used = 0 }
		var parts []span
		if fenced {
			parts = []span{{text: line, style: mono}}
		} else {
			parts = p.inline(m, line, style)
		}
		for _, part := range parts {
			face := row.font(part.style)
			s := part.text
			for len(s) > 0 && len(out) < limit {
				spaceLeft := available - used
				at, cut, w := 0, 0, 0
				if part.emoji != "" {
					w = size + 7
					at = len(s)
				} else {
					for i, c := range s {
						_, _, d := p.glyph(c, face)
						if c == '\ufe0f' {
							d = 0
						}
						if w+d.Ceil() > spaceLeft {
							break
						}
						at = i + len(string(c))
						w += d.Ceil()
						if unicode.IsSpace(c) || c > 0x2e80 {
							cut = at
						}
					}
				}
				if at == 0 || w > spaceLeft {
					if used > 0 {
						flush()
						continue
					}
					break
				}
				if at < len(s) {
					if cut > 0 {
						at = cut
					} else if used > available/2 {
						flush()
						continue
					}
				}
				r := part
				r.text = s[:at]
				r.width = p.width(r.text, face)
				if part.emoji != "" {
					r.width = w
				}
				row.runs = append(row.runs, r)
				used += r.width
				s = s[at:]
				if s != "" {
					flush()
				}
			}
		}
		if len(out) < limit {
			flush()
		}
	}
	return out
}
func (a *App) drawRow(r mdRow, x, y, w int) {
	if r.quote {
		a.round(x, y+2, 6, r.size+7, 3, quiet)
		x += 26
	}
	if r.code {
		a.fill(x, y, w, r.size+13, mist)
	}
	for _, s := range r.runs {
		tone := uint8(black)
		if r.quote {
			tone = secondary
		}
		if s.style&(tag|mono) != 0 {
			a.round(x, y, s.width, r.size+9, 7, mist)
		}
		if s.emoji != "" {
			e := client.Emoji{ID: s.emoji, Name: strings.Trim(s.text, ":")}
			if im := a.emojiImage(e); im != nil {
				a.crop(im, x, y, r.size+3, 2)
			} else {
				a.icon("smile", x+r.size/2, y+r.size/2, r.size, secondary)
			}
		} else {
			if s.style&emphasis != 0 {
				tone = secondary
			}
			a.label(x, y+r.size-1, r.font(s.style), s.text, tone)
			if s.style&underline != 0 {
				a.fill(x, y+r.size+4, s.width, 2, secondary)
			}
			if s.style&strike != 0 {
				a.fill(x, y+r.size*2/3, s.width, 2, black)
			}
		}
		if s.href != "" {
			a.hit(x, y, s.width, r.size+10, func() { a.inspectLink(s.href) })
		}
		if s.emoji != "" {
			a.hit(x, y, s.width, r.size+10, func() { a.notice = s.text })
		}
		x += s.width
	}
}
