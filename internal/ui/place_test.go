package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"discodle/internal/client"
	"discodle/internal/zone"
)

// abroad lets a test change the language and the zone, which all share.
func abroad(t *testing.T) *App {
	t.Helper()
	words, loc := tongue.Load(), wallZone.Load()
	t.Cleanup(func() { tongue.Store(words); wallZone.Store(loc) })
	tongue.Store(nil)
	wallZone.Store(nil)
	return sample(t)
}

func TestZoneOrder(t *testing.T) {
	a := abroad(t)
	at := time.Date(2026, 6, 6, 13, 25, 0, 0, time.UTC)
	step := func(what, want string) {
		t.Helper()
		if got := clock(at); got != want {
			t.Fatalf("%s: %s, want %s", what, got, want)
		}
	}
	// The report that started this: a Kindle clock in UTC, a reader in Taipei.
	a.SetDevice("en-US", nil)
	if !a.needsHome() {
		t.Fatal("does not ask the account for its zone")
	}
	a.learnHome(client.Place{Locale: "en-US", Zone: "Asia/Taipei"})
	step("account", "21:25")
	a.SetDevice("en-US", zone.Parse("Asia/Tokyo"))
	step("Kindle over account", "22:25")
	a.db.Zone = "Europe/London"
	a.settle()
	step("chosen over Kindle", "14:25")
	a.db.Zone = "not/a zone"
	a.settle()
	step("unknown choice", "22:25")
	a.SetDevice("en-US", nil)
	a.db.Zone = ""
	a.learnHome(client.Place{Locale: "en-US", Zone: "Nowhere/Land"})
	if a.db.Home.Zone != "" {
		t.Fatal("kept a zone it cannot read")
	}
}

func TestLanguageChoice(t *testing.T) {
	a := abroad(t)
	a.loadLanguage(t.TempDir())
	a.SetDevice("en-US", time.UTC)
	if a.language() != "en" || !a.needsHome() {
		t.Fatal("not English to begin with")
	}
	a.learnHome(client.Place{Locale: "zh-TW"})
	if !chinese() {
		t.Fatal("does not follow the account")
	}
	a.learnHome(client.Place{Locale: "zh-CN"})
	if chinese() {
		t.Fatal("Simplified Chinese is another language")
	}
	a.SetDevice("zh_TW.utf8", time.UTC)
	if !chinese() || a.needsHome() {
		t.Fatal("does not follow the Kindle")
	}
	// A choice is known again before the encrypted copy is open.
	a.chooseLanguage("en")
	b := testApp(t)
	b.loadLanguage(filepath.Dir(a.place.file))
	if chinese() || b.place.language != "en" {
		t.Fatal("choice not remembered")
	}
	a.chooseLanguage("")
	if _, err := os.Stat(a.place.file); !os.IsNotExist(err) || !chinese() {
		t.Fatal("automatic left the choice behind")
	}
	if err := os.WriteFile(a.place.file, []byte("../../x"), 0600); err != nil {
		t.Fatal(err)
	}
	b.place.language = ""
	if b.loadLanguage(filepath.Dir(a.place.file)); b.place.language != "" {
		t.Fatal("accepted an unknown language")
	}
}

func TestLineBreaks(t *testing.T) {
	a := testApp(t)
	text := strings.Repeat("他說：「今天（星期六）去看展覽，好嗎？」我說好。 ", 6)
	check := func(what string, rows []string) {
		t.Helper()
		if len(rows) < 3 {
			t.Fatalf("%s: only %d lines", what, len(rows))
		}
		for i, r := range rows {
			r = strings.TrimSpace(r)
			first, last := []rune(r)[0], []rune(r)[len([]rune(r))-1]
			if i > 0 && strings.ContainsRune("，。：？」）", first) || i < len(rows)-1 && strings.ContainsRune("「（", last) {
				t.Errorf("%s: bad break in line %d: %s", what, i, r)
			}
		}
	}
	// Many widths, so that every mark gets its turn at the end of a line.
	for width := 300; width < 420; width += 7 {
		check("lines", a.lines(text, 33, width))
		var rows, posts []string
		for _, r := range a.editRows(text, 33, width) {
			rows = append(rows, text[r.start:r.end])
		}
		check("editor", rows)
		for _, r := range a.markdown(nil, text, 33, width+12, 99, false) {
			s := ""
			for _, part := range r.runs {
				s += part.text
			}
			posts = append(posts, s)
		}
		check("post", posts)
	}
	if got := strings.Join(a.lines("one two-three four", 33, 160), "|"); strings.Contains(got, "thr|") {
		t.Fatal("split a word: " + got)
	}
}

func TestMarkdownStyles(t *testing.T) {
	a := testApp(t)
	const size = 37
	rows := a.markdown(&client.Message{}, "# 大字\n## 中字\n### 小字\n-# 註解\n*斜體* **粗體** __底線__\n#不是標題\n1. 第一\n> 引用", size, 900, 99, false)
	if len(rows) != 8 {
		t.Fatalf("%d lines", len(rows))
	}
	if !(rows[0].size > rows[1].size && rows[1].size > rows[2].size && rows[2].size >= size && rows[3].size < size && rows[3].muted) {
		t.Fatal("headings do not differ in size")
	}
	style := func(text string) format {
		for _, r := range rows[4].runs {
			if strings.TrimSpace(r.text) == text {
				return r.style
			}
		}
		t.Fatal("lost " + text)
		return 0
	}
	if style("斜體") != emphasis || style("粗體") != bold || style("底線") != underline {
		t.Fatal("wrong style")
	}
	if rows[5].size != size || rows[6].mark != "1." || !rows[7].quote {
		t.Fatal("wrong block")
	}
	// Slanted and upright ink must differ, for Han as well as Latin.
	for _, s := range []string{"斜體", "italic"} {
		a.fill(0, 0, Width, 200, white)
		a.ink(40, 100, size, s, black, false)
		upright := slices.Clone(a.Pix[:200*a.Stride])
		a.fill(0, 0, Width, 200, white)
		a.ink(40, 100, size, s, black, true)
		if slices.Equal(upright, a.Pix[:200*a.Stride]) {
			t.Fatal(s + " is not slanted")
		}
	}
	for text, large := range map[string]bool{"😂": true, " 👍🏻 🇹🇼\n<:cat:123456789012345678>": true, "😂 ok": false, "1": false, "": false, strings.Repeat("😂", 31): false} {
		if got := a.jumbo(text, size) > size; got != large {
			t.Errorf("%q: large %v", text, got)
		}
	}
}

func TestPictureButtonNeedsPermission(t *testing.T) {
	a := club(t)
	count := func() int {
		a.buttons = nil
		a.messageField()
		return len(a.buttons)
	}
	with := count()
	a.room.Permissions = "68608" // View, send and history, but no files.
	if !a.canPost() || a.canAttach() || count() != with-1 {
		t.Fatal("offers a picture where none may be sent")
	}
}
