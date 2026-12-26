package ui

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"discodle/internal/client"
)

func conceal(s string, show bool) string {
	if !strings.Contains(s, "||") {
		return s
	}
	// Ambiguous or unbalanced markup must not invert all later masks. Code
	// fences and escapes may themselves contain literal double pipes.
	if !show && (strings.Count(s, "||")%2 != 0 || strings.ContainsAny(s, "`\\")) {
		return s[:strings.Index(s, "||")] + " " + tr("[Spoiler]")
	}
	v := strings.Split(s, "||")
	for i := 1; i < len(v); i += 2 {
		if !show {
			v[i] = " " + tr("[Spoiler]") + " "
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

// A mention is named from the post itself, or else from what is already on
// this device: the channel list and role names. It never causes a request.
func (p *paper) mention(m *client.Message, s string) string {
	id := strings.Trim(s, "<@!&#>")
	known := func(kind byte) string {
		if p.names == nil {
			return ""
		}
		return p.names(kind, m.GuildID, id)
	}
	if strings.HasPrefix(s, "<@&") {
		if m.Resolved != nil {
			if r := m.Resolved.Roles[id]; r.Name != "" {
				return "@" + r.Name
			}
		}
		if name := known('&'); name != "" {
			return "@" + name
		}
		return "@" + tr("role") + "·" + tailID(id)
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
		if name := known('#'); name != "" {
			return "#" + name
		}
		return "#" + tr("channel") + "·" + tailID(id)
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
	if name := known('@'); name != "" {
		return "@" + name
	}
	return "@" + tr("user") + "·" + tailID(id)
}

func tailID(id string) string { return id[max(0, len(id)-4):] }

// readableTime shows a timestamp in the reader's zone. A page on paper does
// not count along, so relative ones are written out as well.
func readableTime(raw string) string {
	v := strings.Split(strings.Trim(raw, "<>"), ":")
	n, e := strconv.ParseInt(v[1], 10, 64)
	if e != nil || n > 253402300799 || n < -62135596800 {
		return raw
	}
	t := time.Unix(n, 0)
	if len(v) > 2 {
		switch v[2] {
		case "t":
			return clock(t)
		case "T":
			return here(t).Format("15:04:05")
		case "d", "D":
			return longDate(t)
		}
	}
	return longDate(t) + " " + clock(t)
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
	loud // mentions the reader
)

type span struct {
	text, href, emoji string
	who               string // the account a mention names
	room              string // the channel a mention names
	style             format
	width             int
}
type mdRow struct {
	runs        []span
	size        int
	indent      int    // where the text of a list starts
	mark        string // the bullet or number before it
	quote, code bool
	muted       bool
}

// height leaves the same air under every size, and more under a large one.
func (r mdRow) height() int { return r.size + max(14, r.size/4) }

func (r mdRow) font(f format) int {
	if f&bold != 0 {
		return -r.size
	}
	return r.size
}

// atom is a piece that is read as a whole. No style starts or ends inside.
var atom = regexp.MustCompile(`^(?:<(?:@[!&]?|#)\d+>|<a?:\w+:\d+>|<t:-?\d+(?::[A-Za-z])?>|</[^<>:\n]{1,100}:\d+>|<id:[a-z-]+(?::\d+)?>|<https?://[^\s<>]+>|@(?:everyone|here)\b|https?://[^\s<>]+)`)
var maskedLink = regexp.MustCompile(`^\[([^\]\n]+)\]\(<?(https?://[^)\s>]+)>?(?: +"[^"\n]*")?\)`)

// inline reads the styles inside one block, with Discord's rules rather than
// CommonMark's: a pair needs no space around it, which matters in Chinese,
// and __ underlines.
func (p *paper) inline(m *client.Message, s string, base format) []span {
	return p.styled(m, s, base, 0, 0)
}

func (p *paper) styled(m *client.Message, s string, style format, before byte, depth int) []span {
	var parts []span
	add := func(t span) {
		if t.text = p.shape(t.text); t.text == "" {
			return
		}
		if n := len(parts) - 1; n >= 0 && parts[n].style == t.style && parts[n].text != "" &&
			parts[n].href+parts[n].emoji+parts[n].who+parts[n].room+t.href+t.emoji+t.who+t.room == "" && t.style&tag == 0 {
			parts[n].text += t.text
			return
		}
		parts = append(parts, t)
	}
	at := 0 // of the text not yet added
	flush := func(end int) { add(span{text: s[at:end], style: style}) }
	for i := 0; i < len(s); {
		if i > 0 {
			before = s[i-1]
		}
		skip := 1
		switch s[i] {
		case '\\':
			if i+1 < len(s) && s[i+1] < 0x80 && !wordByte(s[i+1]) && s[i+1] > ' ' || i+1 < len(s) && s[i+1] == '_' {
				flush(i)
				at, skip = i+1, 2
			}
		case '`':
			n := run(s[i:], '`')
			skip = n
			if end := codeEnd(s[i+n:], n); end >= 0 {
				flush(i)
				text := s[i+n : i+n+end]
				if len(text) > 2 && text[0] == ' ' && text[len(text)-1] == ' ' {
					text = text[1 : len(text)-1]
				}
				add(span{text: text, style: style | mono})
				skip = 2*n + end
				at = i + skip
			}
		case '*', '_', '~':
			if f, mark, n := pair(s[i:], before); n > 0 && depth < 8 {
				flush(i)
				parts = append(parts, p.styled(m, s[i+mark:i+n-mark], style|f, s[i], depth+1)...)
				skip = n
				at = i + n
			}
		case '[':
			if b := maskedLink.FindStringSubmatch(s[i:]); b != nil && linkHost(b[2]) != "" {
				flush(i)
				for _, t := range p.styled(m, b[1], style|underline, 0, 8) {
					t.href, t.who, t.room = b[2], "", ""
					add(t)
				}
				skip = len(b[0])
				at = i + skip
			}
		case '<', '@', 'h':
			raw := ""
			if s[i] != 'h' || strings.HasPrefix(s[i:], "http") {
				raw = atom.FindString(s[i:])
			}
			if s[i] == 'h' {
				raw = trimURL(raw)
			}
			t := p.atom(m, raw, style)
			if t.text == "" {
				break
			}
			flush(i)
			add(t)
			skip = len(raw)
			at = i + skip
		}
		i += skip
	}
	flush(len(s))
	return parts
}

func (p *paper) atom(m *client.Message, raw string, style format) span {
	switch {
	case raw == "":
		return span{}
	case raw[0] == '@':
		if m.Everyone {
			return span{text: raw, style: style | tag | loud}
		}
		return span{text: raw, style: style}
	case raw[0] == 'h', strings.HasPrefix(raw, "<http"):
		href := strings.Trim(raw, "<>")
		if linkHost(href) == "" {
			return span{text: raw, style: style}
		}
		return span{text: href, href: href, style: style | underline}
	case strings.HasPrefix(raw, "<t:"):
		return span{text: readableTime(raw), style: style | tag}
	case strings.HasPrefix(raw, "<:"), strings.HasPrefix(raw, "<a:"):
		bits := strings.Split(strings.Trim(raw, "<>"), ":")
		return span{text: ":" + bits[1] + ":", emoji: bits[2], style: style}
	case strings.HasPrefix(raw, "</"):
		name, _, _ := strings.Cut(raw[1:], ":")
		return span{text: name, style: style | tag}
	case strings.HasPrefix(raw, "<id:"):
		name, _, _ := strings.Cut(strings.Trim(raw[4:], ">"), ":")
		switch name {
		case "customize":
			name = tr("Channels & Roles")
		case "browse":
			name = tr("Browse Channels")
		case "guide":
			name = tr("Server Guide")
		case "linked-roles":
			name = tr("Linked Roles")
		}
		return span{text: "# " + name, style: style | tag}
	}
	t := span{text: p.mention(m, raw), style: style | tag}
	id := strings.Trim(raw, "<@!&#>")
	switch {
	case raw[1] == '#':
		t.room = id
	case raw[2] != '&':
		t.who = id
		if p.me != nil && p.me() == id {
			t.style |= loud
		}
	}
	return t
}

// trimURL leaves out punctuation that belongs to the sentence, and a closing
// bracket that was opened before the address.
func trimURL(s string) string {
	for s != "" {
		switch s[len(s)-1] {
		case '.', ',', ':', ';', '"', '\'', ']':
		case ')':
			if strings.Count(s, "(") >= strings.Count(s, ")") {
				return s
			}
		default:
			return s
		}
		s = s[:len(s)-1]
	}
	return s
}

func wordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_'
}

func run(s string, c byte) (n int) {
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

// codeEnd finds a closing run of exactly n backticks.
func codeEnd(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		k := run(s[i:], '`')
		if k == n && i > 0 {
			return i
		}
		i += k
	}
	return -1
}

// pair matches a styled stretch at the start of s and returns its style, the
// length of the mark on each side and of the whole. n is 0 if there is none.
func pair(s string, before byte) (f format, mark, n int) {
	c := s[0]
	if len(s) > 2 && s[1] == c {
		// Two marks. The close must not be followed by a third of them, so
		// that the inner pair of three takes the first one.
		for i := 2; i+1 < len(s); i++ {
			if s[i] == '\\' && c != '~' {
				i++
			} else if i > 2 && s[i] == c && s[i+1] == c && (i+2 == len(s) || s[i+2] != c && !(c == '~' && s[i+2] == '_')) {
				f, mark, n = map[byte]format{'*': bold, '_': underline, '~': strike}[c], 2, i+2
				break
			}
		}
	}
	if c == '~' || c == '*' && (len(s) < 3 || s[1] <= ' ') || c == '_' && wordByte(before) {
		return f, mark, n
	}
	for i := 1; i < len(s); i++ {
		switch {
		case s[i] == '\\':
			i++
		case s[i] != c:
		case i+1 < len(s) && s[i+1] == c:
			i++ // A pair of its own, inside.
		case i == 1 || c == '*' && s[i-1] <= ' ' || c == '_' && i+1 < len(s) && wordByte(s[i+1]):
			return f, mark, n
		case i+1 >= n:
			return emphasis, 1, i + 1
		default:
			return f, mark, n
		}
	}
	return f, mark, n
}

// mdBlock is a paragraph, or one line that is something else.
type mdBlock struct {
	text        string
	size, level int
	style       format
	mark        string
	quote, code bool
	muted, open bool // open: the next plain line belongs to it
}

var listItem = regexp.MustCompile(`^( *)([-*+]|\d{1,9}\.) +(.*)$`)
var codeName = regexp.MustCompile(`^[A-Za-z0-9_+.#-]*\n`)

func blocks(text string, size int) []mdBlock {
	var out []mdBlock
	quoted := false
	line := func(s string) {
		b := mdBlock{size: size, quote: quoted}
		rest, more := strings.CutPrefix(s, ">>> ")
		if more {
			quoted, b.quote, s = true, true, rest
		} else if rest, ok := strings.CutPrefix(s, "> "); ok && !quoted {
			b.quote, s = true, rest
		}
		bare := strings.TrimLeft(s, " ")
		hashes := run(bare, '#')
		item := listItem.FindStringSubmatch(s)
		switch {
		case hashes > 0 && hashes < 4 && len(bare) > hashes+1 && bare[hashes] == ' ':
			// The proportions of Discord's own three sizes.
			b.size, b.style = []int{size * 3 / 2, size * 5 / 4, size * 11 / 10}[hashes-1], bold
			b.text = strings.TrimSpace(bare[hashes:])
		case strings.HasPrefix(bare, "-# ") && len(bare) > 3:
			b.size, b.muted, b.text = size*13/16, true, strings.TrimSpace(bare[3:])
		case item != nil:
			b.level, b.mark, b.text = 1+min(3, len(item[1])/2), item[2], item[3]
			if len(item[2]) == 1 {
				b.mark = []string{"•", "◦", "▪", "▪"}[b.level-1]
			}
		default:
			b.text, b.open = s, true
			if n := len(out) - 1; n >= 0 && out[n].open && out[n].quote == b.quote {
				out[n].text += "\n" + s
				return
			}
		}
		out = append(out, b)
	}
	for text != "" {
		before, rest, fence := strings.Cut(text, "```")
		body, after, closed := strings.Cut(rest, "```")
		if !fence || !closed || strings.TrimSpace(body) == "" {
			before, after, closed = text, "", false
		}
		// A fence starts its own block, also in the middle of a line.
		before = strings.TrimSuffix(before, "\n")
		if before != "" || !closed {
			for _, s := range strings.Split(before, "\n") {
				line(s)
			}
		}
		if !closed {
			break
		}
		if name := codeName.FindString(body); name != "" {
			body = body[len(name):]
		}
		body = strings.ReplaceAll(strings.TrimSuffix(body, "\n"), "\t", "    ")
		out = append(out, mdBlock{text: body, size: size, code: true, quote: quoted})
		text = strings.TrimPrefix(after, "\n")
	}
	return out
}

// Wrap styled runs using the same face metrics as rendering. Latin words move
// as a unit where possible; long tokens and Han text can wrap at any rune.
func (p *paper) markdown(m *client.Message, text string, size, width, limit int, show bool) []mdRow {
	if text == "" || limit < 1 {
		return nil
	}
	text = strings.ReplaceAll(conceal(text, show), "\r", "")
	var out []mdRow
	if big := p.jumbo(text, size); big > size {
		return p.wrap(out, m, mdBlock{text: strings.TrimSpace(text), size: big}, width, limit)
	}
	for _, b := range blocks(text, size) {
		if len(out) >= limit {
			break
		}
		out = p.wrap(out, m, b, width, limit)
	}
	return out
}

func (p *paper) wrap(out []mdRow, m *client.Message, b mdBlock, width, limit int) []mdRow {
	row := mdRow{size: b.size, quote: b.quote, code: b.code, muted: b.muted, mark: b.mark}
	available := width - 12
	if b.quote {
		available -= 30
	}
	if b.mark != "" {
		row.indent = 34*(b.level-1) + p.width(b.mark, b.size) + b.size/3
		available -= row.indent
	}
	used := 0
	flush := func() {
		if len(out) < limit {
			out = append(out, row)
		}
		row.runs, row.mark, used = nil, "", 0
	}
	var parts []span
	if b.code {
		parts = []span{{text: p.shape(b.text), style: mono}}
	} else {
		parts = p.inline(m, b.text, b.style)
	}
	for _, part := range parts {
		face := row.font(part.style)
		s := part.text
		for len(s) > 0 && len(out) < limit {
			if s[0] == '\n' {
				flush()
				s = s[1:]
				continue
			}
			spaceLeft := available - used
			at, cut, w := 0, 0, 0
			var before rune
			if part.emoji != "" {
				w = b.size + 7
				at = len(s)
			} else {
				for i, c := range s {
					if c == '\n' {
						break
					}
					if i > 0 && breaks(before, c) {
						cut = i
					}
					before = c
					_, _, d := p.glyph(c, face)
					if w+d.Ceil() > spaceLeft {
						break
					}
					at = i + len(string(c))
					w += d.Ceil()
				}
			}
			if at == 0 || w > spaceLeft {
				if used > 0 {
					flush()
					continue
				}
				break
			}
			if at < len(s) && s[at] != '\n' {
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
			if s = s[at:]; s != "" && s[0] != '\n' {
				flush()
			}
		}
	}
	flush()
	return out
}

// jumbo is the size for a post of nothing but emoji, as on Discord: up to 30
// of them are shown large. Any other text keeps its size.
func (p *paper) jumbo(text string, size int) int {
	if len(text) > 2400 {
		return size
	}
	n := 0
	for s := p.shape(strings.TrimSpace(text)); s != ""; {
		c, used := utf8.DecodeRuneInString(s)
		if c == '<' {
			raw := atom.FindString(s)
			if !strings.HasPrefix(raw, "<:") && !strings.HasPrefix(raw, "<a:") {
				return size
			}
			used = len(raw)
			n++
		} else if p.pictograph(c) {
			n++
		} else if !unicode.IsSpace(c) {
			return size
		}
		s = s[used:]
	}
	if n == 0 || n > 30 {
		return size
	}
	return size * 5 / 2
}

func (a *App) drawRow(r mdRow, x, y, w int, terms []string) {
	if r.quote {
		a.round(x, y+2, 6, r.height()-7, 3, quiet)
		x += 26
		w -= 26
	}
	if r.code {
		a.fill(x, y, w, r.height()-1, mist)
	}
	if r.mark != "" {
		a.label(x+r.indent-r.size/3-a.width(r.mark, r.size), y+r.size-1, r.size, r.mark, secondary)
	}
	x += r.indent
	deep := r.height() - 5
	for _, s := range r.runs {
		tone := uint8(black)
		if r.quote || r.muted {
			tone = secondary
		}
		switch {
		case s.style&loud != 0:
			a.round(x, y, s.width, deep, 7, black)
			tone = white
		case s.style&(tag|mono) != 0 && !r.code:
			a.round(x, y, s.width, deep, 7, mist)
		}
		if s.emoji != "" {
			e := client.Emoji{ID: s.emoji, Name: strings.Trim(s.text, ":")}
			if im := a.emojiImage(e, r.size > 64); im != nil {
				a.crop(im, x, y, r.size+3, 2)
			} else {
				a.icon("smile", x+r.size/2, y+r.size/2, r.size, secondary)
			}
		} else {
			if len(terms) != 0 && tone != white {
				a.highlight(x, y+r.size-1, r.font(s.style), s.text, terms)
			}
			a.ink(x, y+r.size-1, r.font(s.style), s.text, tone, s.style&emphasis != 0)
			if s.style&underline != 0 {
				a.fill(x, y+r.size+4, s.width, max(2, r.size/20), secondary)
			}
			if s.style&strike != 0 {
				a.fill(x, y+r.size*2/3, s.width, max(2, r.size/16), black)
			}
		}
		switch {
		case s.href != "":
			a.hit(x, y, s.width, deep, func() { a.inspectLink(s.href) })
		case s.emoji != "":
			a.hit(x, y, s.width, deep, func() { a.notice = s.text })
		case s.who != "":
			a.hit(x, y, s.width, deep, func() { a.openMember(s.who) })
		case s.room != "":
			a.hit(x, y, s.width, deep, func() { a.openRoom(s.room) })
		}
		x += s.width
	}
}
