package ui

import (
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"discodle/internal/client"
	"discodle/internal/ime"
)

// Only the editor owns uncommitted phonetics. The rest of the app always sees
// plain committed text, including in fields backed by the offline vault.
type keyState struct {
	field, keyboard string
	upper           bool
	imeDir          string
	ime             *ime.Engine
	suggestions     []string
	candidatePages  []int // candidate indices, plus a sentinel
	candidatePage   int
	emojiPage       int
	layer           keyLayer
}

func (a *App) edit(field string) {
	a.field = field
	a.upper = false
	a.emojiPage = 0
	a.resetComposition()
	a.keyboard = "abc"
	if field == "code" {
		a.keyboard = "123"
	}
	if field == "" {
		a.layer = keyLayer{}
	}
}

func (a *App) value(field string) *string {
	switch field {
	case "login":
		return &a.login
	case "password":
		return &a.secret
	case "code", "backup":
		return &a.code
	case "pass":
		return &a.pass
	case "confirm":
		return &a.confirm
	case "filter":
		return &a.filter
	case "find":
		return &a.shelf.query
	case "draft":
		return &a.draft
	case "phrase":
		return &a.phrases.text
	case "modal", "modalLine":
		return &a.modalValue
	case "argument":
		return &a.command.text
	}
	return nil
}

func (k *keyState) multilingual() bool {
	switch k.field {
	case "filter", "find", "draft", "phrase", "modal", "modalLine", "argument":
		return true
	}
	return false
}

func (k *keyState) multiline() bool {
	return k.field == "draft" || k.field == "modal" || k.field == "phrase"
}

func (k *keyState) invalidateCandidates() {
	k.candidatePage = 0
	k.suggestions = nil
	k.candidatePages = nil
}

func (k *keyState) resetComposition() {
	if k.ime != nil {
		k.ime.Reset()
	}
	k.invalidateCandidates()
}

func (a *App) key(s string) {
	v := a.value(a.field)
	if v == nil {
		return
	}
	before, phonetics := *v, a.ime.Preedit()
	defer func() {
		if v := a.value(a.field); v != nil && (*v != before || a.ime.Preedit() != phonetics) {
			a.changed()
		}
	}()
	switch s {
	case "Clear":
		if a.field == "code" || a.field == "backup" {
			a.code = ""
		}
	case "DEL":
		if a.keyboard == "注音" && a.ime.Backspace() {
			a.invalidateCandidates()
			return
		}
		*v = (*v)[:len(*v)-a.lastCharacter(*v)]
		a.invalidateCandidates()
		if a.field == "filter" {
			a.index = 0
		}
	case "Shift":
		a.upper = !a.upper
	case "ABC", "123", "注音", "符", "emoji":
		if a.field == "code" || a.field == "backup" || (!a.multilingual() && s != "ABC" && s != "123") {
			return
		}
		// Reading Chinese does not require the multi-megabyte input
		// dictionary. Only open and validate it on a switch to Zhuyin.
		if s == "注音" && a.ime == nil {
			dict, err := ime.Open(a.imeDir)
			if err != nil {
				a.notice = "Could not open the Zhuyin dictionary."
				return
			}
			a.ime = dict
		}
		if a.commitIME() {
			a.keyboard = strings.ToLower(s)
			a.upper = false
			a.emojiPage = 0
			a.resetComposition()
		}
	case "Space", "Enter":
		if a.keyboard == "注音" && a.ime.Preedit() != "" {
			a.commitIME()
		} else if s == "Space" {
			a.add(" ")
		} else if a.multiline() {
			a.add("\n")
		}
	default:
		if a.keyboard == "注音" {
			r, _ := utf8.DecodeRuneInString(s)
			if a.ime.Feed(r) {
				a.invalidateCandidates()
			} else {
				a.notice = "請先選字或修正注音"
			}
			return
		}
		a.add(s)
	}
}

func (a *App) add(s string) bool {
	v := a.value(a.field)
	if v == nil || s == "" {
		return false
	}
	limit := 256
	switch a.field {
	case "find":
		limit = 96
	case "phrase":
		limit = phraseLimit
	case "draft":
		// Measure the result, not the pieces: inserting at the caret can
		// turn a short name into a longer mention (or the reverse).
		before := *v
		*v += s
		n := a.postLength()
		*v = before
		if n > textLimit {
			a.notice = "Text limit reached."
			return false
		}
		limit = 2 * textLimit
	case "modal", "modalLine", "argument":
		limit = 4000
	case "code":
		limit = 6
		if len(s) != 1 || s[0] < '0' || s[0] > '9' {
			return false
		}
	case "backup":
		limit = 8
		if len(s) != 1 ||
			!(s[0] >= '0' && s[0] <= '9' || s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z') {
			return false // Excludes spaces and optional grouping hyphens.
		}
	}
	if a.field == "code" || a.field == "backup" {
		a.diag = ""
		// Do not silently submit a truncated code after an extra touch.
		// Repeated digits are valid; never use a timing-based debounce.
		if len(*v) >= limit {
			*v = ""
			a.notice = "Extra tap detected. Entry cleared. Re-enter the entire code."
			return false
		}
	}
	if len(utf16.Encode([]rune(*v+s))) > limit {
		a.notice = "Text limit reached."
		return false
	}
	*v += s
	if a.field == "filter" {
		a.index = 0
	}
	a.resetComposition()
	return true
}

// changed runs after a key or a candidate altered what is being typed.
func (a *App) changed() {
	switch a.field {
	case "phrase":
		a.phrases.removing = false
	case "draft":
		if a.draft+a.tail == "" {
			a.uncertain = false
		}
		a.written()
	case "argument":
		a.pickPage, a.command.advice = 0, nil
		if o := a.command.cmd.Options[a.command.arg]; o.Type == client.OptUser || o.Type == client.OptMention {
			a.findPeople(a.command.text)
		}
	}
}

func (a *App) commitIME() bool {
	if a.keyboard != "注音" || a.ime.Preedit() == "" {
		return true
	}
	a.lookupCandidates()
	if len(a.suggestions) == 0 {
		a.notice = "請先完成注音或退格修正"
		return false
	}
	// A deliberate confirmation always selects the highlighted, visible word,
	// not the invisible first candidate of page one.
	return a.add(a.suggestions[a.candidatePages[a.candidatePage]])
}

const candidateArea = Width - 208

func candidateWidth(word string) int {
	// McBopomofo candidates consist of full-width Han characters. Reserve a
	// comfortable minimum for one-character selections without truncating
	// multi-syllable phrases or doing a font lookup for every hidden page.
	return min(candidateArea, max(144, utf8.RuneCountInString(word)*40+44))
}

func (a *App) lookupCandidates() {
	if a.candidatePages != nil || !a.multilingual() {
		return
	}
	a.suggestions = a.ime.Candidates(*a.value(a.field))
	if len(a.suggestions) == 0 && a.ime.Preedit() == "" {
		a.suggestions = []string{"，", "。", "！", "？", "、"}
	}
	a.candidatePages = []int{0}
	used := 0
	for i, word := range a.suggestions {
		width := candidateWidth(word)
		if used+width > candidateArea {
			a.candidatePages = append(a.candidatePages, i)
			used = 0
		}
		used += width
	}
	a.candidatePages = append(a.candidatePages, len(a.suggestions))
}

func (a *App) candidateStrip() {
	a.lookupCandidates()
	a.fill(0, 744, Width, keyTop-744, white)
	a.fill(0, 744, Width, 2, light)
	reading := a.ime.Preedit()
	title := reading
	if reading == "" {
		title = "聯想詞"
		if len(a.suggestions) > 0 && a.suggestions[0] == "，" {
			title = "常用標點"
		}
	}
	// Long phonetic phrases keep the active syllable at the right in view.
	for a.width(title, 29) > 776 {
		_, n := utf8.DecodeRuneInString(title)
		title = title[n:]
	}
	if len(title) < len(reading) {
		title = "…" + title
	}
	a.label(32, 781, 29, title, secondary)
	if len(a.suggestions) == 0 {
		a.label(32, 844, 31, "繼續輸入注音，或退格修正", secondary)
		return
	}
	page, total := a.candidatePage, len(a.candidatePages)-1
	if total > 1 {
		s := fmt.Sprintf("%d / %d", page+1, total)
		a.label(Width-36-a.width(s, 26), 781, 26, s, secondary)
		var prev, next func()
		if page > 0 {
			prev = func() { a.candidatePage-- }
		}
		if page+1 < total {
			next = func() { a.candidatePage++ }
		}
		a.tool("back", 53, 831, 40, prev)
		a.tool("forward", Width-53, 831, 40, next)
	}
	words := a.suggestions[a.candidatePages[page]:a.candidatePages[page+1]]
	available := candidateArea
	for _, s := range words {
		available -= candidateWidth(s)
	}
	x := 104
	for i, word := range words {
		w := candidateWidth(word) + min(60, available/len(words))
		if i == 0 && reading != "" {
			a.round(x+5, 792, w-10, 80, 25, mist)
		}
		a.center(x+w/2, 846, 39, word, black)
		a.hit(x, 786, w, 96, func() {
			if a.add(word) {
				a.changed()
			}
		})
		x += w
	}
}
