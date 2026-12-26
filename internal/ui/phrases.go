package ui

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf16"
)

const (
	phraseRows  = 7
	maxPhrases  = 12
	phraseLimit = 240
)

type phraseState struct {
	page, index int
	text        string
	removing    bool
	keyboard    string
	emojiPage   int
}

func (a *App) openPhrases() {
	if a.commitIME() {
		a.phrases = phraseState{keyboard: a.keyboard, emojiPage: a.emojiPage}
		a.move("phrases")
	}
}

func (a *App) backToEditor() {
	a.move("compose")
	a.edit("draft")
	a.keyboard, a.emojiPage = a.phrases.keyboard, a.phrases.emojiPage
	a.phrases = phraseState{}
}

// Quick replies are literal insertions at the caret. An @name in a reusable
// phrase must not pick up a matching mention from another part of this draft.
func (a *App) insertPhrase(s string) {
	a.backToEditor()
	before := a.draft
	_, was := a.wire()
	if !a.add(s) {
		return
	}
	_, now := a.wire()
	if !slices.Equal(was.Users, now.Users) || !slices.Equal(was.Roles, now.Roles) {
		a.draft = before
		a.notice = "This would change a mention. Try another position."
		return
	}
	a.pickPage = 0
	a.shareTyping(strings.HasPrefix(a.draft, "/"))
}

func (a *App) editPhrase(index int) {
	s := &a.phrases
	s.text, s.index, s.removing = "", index, false
	if index >= 0 {
		s.text = a.db.Phrases[index]
	} else if len(a.db.Phrases) >= maxPhrases {
		a.notice = trf("Limit: %d quick replies. Edit or delete one first.", maxPhrases)
		return
	}
	a.move("phraseEdit")
	a.edit("phrase")
}

func (a *App) savePhrase() {
	if !a.commitIME() {
		return
	}
	s := &a.phrases
	text := strings.TrimSpace(s.text)
	if text == "" {
		a.notice = "Write a reply first."
		return
	}
	for i, other := range a.db.Phrases {
		if i != s.index && text == other {
			a.notice = "That reply is already on the list."
			return
		}
	}
	if s.index < 0 {
		a.db.Phrases = append([]string{text}, a.db.Phrases...)
		s.page = 0
	} else {
		a.db.Phrases[s.index] = text
	}
	s.text = ""
	a.move("phrases")
	a.save()
}

func (a *App) phrasesView() {
	s := &a.phrases
	a.top(tr("Quick replies"), "plus", a.backToEditor, func() { a.editPhrase(-1) })
	a.label(margin, 219, 31, tr("Tap to insert at the cursor. Nothing is sent yet."), secondary)
	list := slices.Concat(a.db.Phrases, []string{tr("Got it!"), tr("Thank you!"), tr("On my way."), tr("I’ll reply later.")})
	pages := (len(list) + phraseRows - 1) / phraseRows
	s.page = min(s.page, pages-1)
	start := s.page * phraseRows
	for i, text := range list[start:min(len(list), start+phraseRows)] {
		y := 261 + i*135
		index := start + i
		if i > 0 {
			a.fill(margin, y, space, 2, light)
		}
		a.icon("bolt", 81, y+67, 38, secondary)
		rows := a.lines(text, 34, 756)
		base := y + 79
		if len(rows) > 1 {
			base -= 24
		}
		for j, line := range rows[:min(2, len(rows))] {
			if j == 1 && len(rows) > 2 {
				line = a.fit(line, 34, 710) + "…"
			}
			a.text(136, base+j*48, 34, line)
		}
		width := space
		if index < len(a.db.Phrases) {
			a.tool("edit", 978, y+67, 42, func() { a.editPhrase(index) })
			width -= 120
		} else {
			a.icon("arrow", 978, y+67, 36, secondary)
		}
		a.hit(margin, y+4, width, 127, func() { a.insertPhrase(text) })
	}
	caption := tr("Use + to add a reply for this session.")
	if a.vault != nil {
		caption = tr("Use + to add a reply to your encrypted copy.")
	}
	a.center(536, 1262, 29, caption, secondary)
	var prev, next func()
	if s.page > 0 {
		prev = func() { s.page-- }
	}
	if s.page+1 < pages {
		next = func() { s.page++ }
	}
	a.fill(margin, 1312, space, 2, light)
	a.pager(27, 1018, 1374, false, fmtPages(s.page, pages), prev, next)
}

func (a *App) phraseEdit() {
	s := &a.phrases
	title := tr("New quick reply")
	if s.index >= 0 {
		title = tr("Edit quick reply")
	}
	a.top(title, "check", func() { s.text = ""; a.move("phrases") }, a.savePhrase)
	a.label(margin, 223, 31, tr("Plain text only. No reply or mention targets."), secondary)
	count := fmt.Sprintf("%d / %d", len(utf16.Encode([]rune(s.text))), phraseLimit)
	a.right(1030, 222, 27, count)
	a.round(margin, 261, space, 262, 29, mist)
	rows := a.lines(s.text+"|", 35, space-60)
	for i, row := range rows[max(0, len(rows)-4):] {
		a.text(margin+30, 322+i*52, 35, row)
	}
	if s.index >= 0 {
		label := tr("Delete")
		if s.removing {
			label = tr("Tap again to delete")
		}
		a.pill(278, 554, 516, 94, label, s.removing, func() {
			if !s.removing {
				s.removing = true
				return
			}
			a.db.Phrases = slices.Delete(a.db.Phrases, s.index, s.index+1)
			s.text = ""
			a.move("phrases")
			a.save()
		})
	} else if s.text == "" && a.ime.Preedit() == "" && strings.TrimSpace(a.draft+a.tail) != "" {
		a.pill(278, 554, 516, 94, tr("Use current text"), false, func() { a.add(a.draft + a.tail) })
	}
	a.noticeAt(536, 712, space)
	a.keys()
}
