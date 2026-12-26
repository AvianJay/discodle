package ui

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"discodle/internal/client"
)

// What is being written lives here until it is sent or given up. The caret
// stands between draft and tail, so everything that types or deletes works
// on the end of draft and needs to know nothing about the rest.
type composer struct {
	draft, tail string
	reply       string // the post being answered
	editing     string // the own post being changed
	labels      []stand
	pickPage    int
	scroll      int // first visible line of a long text
	found       memberSearch
	confirmDrop bool
	replaceOld  bool
	uncertain   bool // a previous send of this draft may have succeeded
	noOriginal  bool // the reply target is no longer in the local history
}

// stand is a readable name in the text and the mention it stands for. It
// counts for as long as the text still contains it. Only names from the list
// are ever turned into a mention that notifies someone.
type stand struct {
	Text, Wire string
	User       string `json:",omitempty"`
	Role       string `json:",omitempty"`
}

type memberSearch struct {
	name, nonce string
	people      []client.User
}

const (
	textLimit = 2000
	unsentRow = 49
	boxFoot   = 675 // the lower edge of the text box
	boxLines  = 8
)

func (a *App) clearDraft() {
	a.composer = composer{found: memberSearch{people: a.found.people}}
}

func (a *App) writeNew(reply string) {
	if !a.canPost() {
		a.notice = "You can read here, but not post."
		return
	}
	a.clearDraft()
	a.resumeDraft(reply)
	a.move("compose")
	a.edit("draft")
	if a.uncertain {
		a.notice = sendUncertain
	}
}

func (a *App) mentionTo(u client.User) {
	a.writeNew("")
	if a.screen == "compose" {
		a.insertStand(stand{Text: "@" + u.Display(), Wire: "<@" + u.ID + ">", User: u.ID})
	}
}

// editPost opens an own post in the same page. Mentions and emoji in it are
// shown by name; if that could not be undone exactly, the raw text is edited.
func (a *App) editPost(m client.Message) {
	if !a.canEdit(m) {
		return
	}
	a.clearDraft()
	a.selected, a.editing = m, m.ID
	a.draft = atomAnywhere.ReplaceAllStringFunc(m.Content, func(raw string) string {
		s := stand{Wire: raw}
		id := strings.Trim(raw, "<@!&#>")
		switch {
		case strings.HasPrefix(raw, "<@&"):
			s.Text, s.Role = a.mention(&m, raw), id
		case strings.HasPrefix(raw, "<@"):
			s.Text, s.User = a.mention(&m, raw), id
		case strings.HasPrefix(raw, "<#"):
			s.Text = a.mention(&m, raw)
		default:
			s.Text = ":" + strings.Split(raw, ":")[1] + ":"
		}
		if !slices.Contains(a.labels, s) {
			a.labels = append(a.labels, s)
		}
		return s.Text
	})
	if text, _ := a.wire(); text != m.Content {
		a.draft, a.labels = m.Content, nil
	}
	a.move("compose")
	a.edit("draft")
}

var atomAnywhere = regexp.MustCompile(`<(?:@[!&]?|#)\d+>|<a?:\w+:\d+>`)

// wire is the text as Discord reads it, with a mention for every name picked
// from the list, and the people and roles these notify.
func (a *App) wire() (string, client.Pings) {
	var out strings.Builder
	var pings client.Pings
	text, before := a.draft+a.tail, rune(0)
	for text != "" {
		var best stand
		for _, l := range a.labels {
			if len(l.Text) > len(best.Text) && strings.HasPrefix(text, l.Text) && apart(before, l.Text, text[len(l.Text):]) {
				best = l
			}
		}
		if best.Text == "" {
			c, n := utf8.DecodeRuneInString(text)
			out.WriteString(text[:n])
			text, before = text[n:], c
			continue
		}
		out.WriteString(best.Wire)
		text, before = text[len(best.Text):], '>'
		if best.User != "" {
			pings.Users = append(pings.Users, best.User)
		}
		if best.Role != "" {
			pings.Roles = append(pings.Roles, best.Role)
		}
	}
	return out.String(), pings
}

// apart is false where a name is only the start or the end of a longer word.
func apart(before rune, name, after string) bool {
	word := func(c rune) bool { return c < 0x80 && wordByte(byte(c)) }
	first, _ := utf8.DecodeRuneInString(name)
	last, _ := utf8.DecodeLastRuneInString(name)
	next, _ := utf8.DecodeRuneInString(after)
	return !(word(before) && (word(first) || first == '@' || first == '#')) && !(word(last) && after != "" && word(next))
}

func (a *App) insertStand(s stand) bool {
	before := a.labels
	if !slices.Contains(a.labels, s) {
		// Two people can go by one name. The one picked last is meant.
		a.labels = slices.DeleteFunc(slices.Clone(before), func(old stand) bool { return old.Text == s.Text })
		a.labels = append(a.labels, s)
	}
	if !a.add(s.Text + " ") {
		a.labels = before
		return false
	}
	return true
}

func (a *App) postLength() int {
	text, _ := a.wire()
	return len(utf16.Encode([]rune(text)))
}

func (a *App) post() {
	if a.editing != "" {
		a.saveEdit()
		return
	}
	text, pings := a.wire()
	id, reply := a.room.ID, a.reply
	pings.Reply = reply != "" && a.db.PingReplies
	a.write("Sending…", sendUncertain, func(_ context.Context, api *client.Client) func() {
		m, e := api.Send(id, text, reply, pings)
		return func() {
			if e != nil {
				a.fail(e)
				if e == client.ErrOffline {
					a.uncertain = true
					a.notice = sendUncertain
				}
				return
			}
			a.removeDraft(id)
			a.clearDraft()
			a.newest()
			a.offline = false
			a.move("messages")
			h := a.book()
			h.insert(m)
			if a.server.ID == "dm" {
				client.BumpDM(a.db.Rooms["dm"], id, m.ID)
			}
			a.save()
		}
	})
}

func (a *App) saveEdit() {
	text, pings := a.wire()
	id, m := a.room.ID, a.selected
	if text == m.Content {
		a.notice = "Nothing was changed."
		return
	}
	a.write("Saving…", "Stopped waiting. The change may have been saved.", func(_ context.Context, api *client.Client) func() {
		got, err := api.Edit(id, m.ID, text, pings)
		return func() {
			if err != nil {
				a.refused(err, "Discord did not let you edit this post.")
				return
			}
			a.offline = false
			// The answer is the whole post. Keep what it leaves out.
			if got.Reply == nil {
				got.Reply = m.Reply
			}
			if got.Reactions == nil {
				got.Reactions = m.Reactions
			}
			if got.Member == nil && m.Member != nil {
				got.Member, got.Author.Member = m.Member, m.Member
			}
			a.clearDraft()
			a.replacePost(got)
			a.move("messages")
			a.save()
		}
	})
}

// The text box measures its own lines. Unlike lines, it knows where each one
// starts in the text, which is what placing the caret by a tap needs.
type editRow struct{ start, end int }

func (p *paper) editRows(s string, size, width int) []editRow {
	var out []editRow
	start, split := 0, -1
	used, atSplit := 0, 0
	for i := 0; i < len(s); {
		if s[i] == '\n' {
			out = append(out, editRow{start, i})
			i++
			start, split, used = i, -1, 0
			continue
		}
		n := p.character(s[i:])
		if c, _ := utf8.DecodeRuneInString(s[i:]); i > start {
			if before, _ := utf8.DecodeLastRuneInString(s[:i]); breaks(before, c) {
				split, atSplit = i, used
			}
		}
		w := p.width(s[i:i+n], size)
		if used+w > width && i > start {
			at := i
			if split > start && atSplit > width/2 {
				at = split
				used -= atSplit
			} else {
				used = 0
			}
			out = append(out, editRow{start, at})
			start, split = at, -1
		}
		used += w
		i += n
	}
	return append(out, editRow{start, len(s)})
}

// moveCaret puts the caret at a byte offset of the whole text. A word still
// being composed is committed first, and pushes what comes after it along.
func (a *App) moveCaret(at int) {
	caret := len(a.draft)
	if !a.commitIME() {
		return
	}
	if at > caret {
		at += len(a.draft) - caret
	}
	s := a.draft + a.tail
	at = max(0, min(at, len(s)))
	a.draft, a.tail = s[:at], s[at:]
	a.resetComposition()
	a.pickPage = 0
}

// textBox draws the last lines around the caret, and lets a tap move it.
func (a *App) textBox(x, foot, width, limit int, placeholder string) (top int) {
	const size = 35
	s, caret := a.draft+a.tail, len(a.draft)
	rows := a.editRows(s, size, width)
	at := 0 // the row with the caret
	for i, r := range rows {
		if r.start <= caret {
			at = i
		}
	}
	n := max(2, min(limit, len(rows)))
	// One more line stays visible on either side, so that tapping it moves
	// on through a text longer than the box.
	a.scroll = min(a.scroll, max(0, at-min(1, n-2)))
	a.scroll = max(a.scroll, min(at+min(1, n-2), len(rows)-1)-n+1, 0)
	a.scroll = min(a.scroll, max(0, len(rows)-n))
	top = foot - 46 - unsentRow*n
	a.round(35, top, 881, foot-top, 47, mist)
	base := top + 83
	if len(rows) == 1 {
		base += 25
	}
	if s == "" {
		a.label(x+12, base-24, size, a.fit(placeholder, size, width-12), secondary)
	}
	for i, r := range rows[a.scroll:min(len(rows), a.scroll+n)] {
		y := base - 25 + i*unsentRow
		if len(rows) == 1 {
			y = base - 24
		}
		text := s[r.start:r.end]
		a.text(x, y, size, text)
		if a.scroll+i == at {
			cx := x + a.width(s[r.start:caret], size)
			a.fill(cx, y-33, 3, 42, black)
		}
	}
	first := a.scroll
	a.hit(x-14, top, width+34, foot-top, func() {
		r := rows[max(0, min(first+(a.tapped.Y-(base-25-size))/unsentRow, len(rows)-1))]
		pos, w := r.start, 0
		for pos < r.end {
			step := a.character(s[pos:r.end])
			d := a.width(s[pos:pos+step], size)
			if x+w+d/2 >= a.tapped.X {
				break
			}
			w += d
			pos += step
		}
		a.moveCaret(pos)
	})
	return top
}

func (a *App) compose() {
	if a.confirmDrop || a.replaceOld {
		a.draftDecision()
		return
	}
	a.chatHeader(a.closeCompose)
	if a.editing == "" && (a.draft+a.tail != "" || a.ime.Preedit() != "" || a.draftFor(a.room.ID) != nil) {
		a.tool("trash", 620, 73, 42, func() { a.confirmDrop = true })
	}
	a.tool("bolt", 737, 73, 44, a.openPhrases)
	count := fmt.Sprintf("%d / %d", a.postLength(), textLimit)
	a.label(1027-a.width(count, 27), 84, 27, count, secondary)
	picks := a.picks()
	limit := boxLines
	if len(picks) > 0 || a.loadingPicks() {
		limit = 2
	}
	placeholder := tr("Write a message…")
	if a.canCommand() && a.reply == "" && a.editing == "" {
		placeholder = tr("Write a message, or / for commands")
	}
	top := a.textBox(159, boxFoot, 711, limit, placeholder)
	a.icon("smile", 101, 602, 51, secondary)
	a.hit(41, 540, 100, 121, func() {
		if a.keyboard == "emoji" {
			a.key("ABC")
		} else {
			a.key("emoji")
		}
	})
	tone, sign := uint8(black), "send"
	if a.editing != "" {
		sign = "check"
	}
	if strings.TrimSpace(a.draft+a.tail) == "" && a.ime.Preedit() == "" {
		tone = quiet
	}
	a.round(940, 552, 103, 103, 52, tone)
	a.icon(sign, 991, 603, 51, white)
	a.hit(932, 538, 123, 130, func() {
		if a.commitIME() {
			a.post()
		}
	})
	if a.reply != "" || a.editing != "" {
		top -= 66
		a.about(top)
	}
	switch {
	case len(picks) > 0:
		a.pickList(picks, 152, top-8, a.take)
	case a.loadingPicks():
	case top > 430:
		a.context()
	}
	a.noticeAt(536, 723, space)
	a.keys()
}

// about says what the text is for: an answer, and whether its author is told,
// or a change to an earlier post.
func (a *App) about(y int) {
	base := y + 43
	if a.editing != "" {
		a.icon("edit", 73, base-11, 37, secondary)
		a.text(117, base, -29, tr("Editing your message"))
		a.tool("close", 989, base-15, 36, a.closeCompose)
		a.flag(leaves)
		return
	}
	a.icon("reply", 73, base-11, 37, secondary)
	width := 785
	if a.server.ID != "dm" && !a.mine(a.selected) {
		label := tr("Notify: off")
		if a.db.PingReplies {
			label = tr("Notify: on")
		}
		w := a.width(label, -26) + 76
		a.round(924-w, base-38, w, 56, 28, mist)
		a.icon("bell", 924-w+32, base-11, 28, black)
		a.text(924-w+54, base-2, -26, label)
		a.hit(924-w-6, base-52, w+12, 82, func() {
			a.db.PingReplies = !a.db.PingReplies
			a.save()
		})
		width -= w + 8
	}
	a.text(117, base, -29, a.fit(trf("Replying to %s", a.selected.Author.Display()), -29, width))
	a.tool("close", 989, base-15, 36, func() { a.reply = "" })
}

// context shows the post that is answered or changed, or else the latest one.
func (a *App) context() {
	if a.reply != "" && a.noOriginal {
		a.center(536, 305, 31, tr("The original message is not cached."), secondary)
		return
	}
	h := a.book()
	if len(h.Messages) == 0 {
		return
	}
	m := h.Messages[0]
	if a.reply != "" || a.editing != "" {
		m = a.selected
	}
	a.author(178, m, false, false)
	ls := a.lines(a.plain(&m), 35, chatW)
	for i, s := range ls[:min(3, len(ls))] {
		if i == 2 && len(ls) > 3 {
			s = a.fit(s, 35, chatW-45) + "…"
		}
		a.text(chatX, 269+i*48, 35, s)
	}
}
