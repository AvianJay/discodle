package ui

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"discodle/internal/ime"
)

func paintKeys(t *testing.T, a *App) {
	t.Helper()
	a.buttons = a.buttons[:0]
	a.fill(0, 0, Width, Height, white)
	a.keys()
	for i, b := range a.buttons {
		if !b.r.In(a.Rect) || b.r.Min.Y < 740 {
			t.Fatalf("keyboard target out of bounds: %v", b.r)
		}
		for _, c := range a.buttons[:i] {
			if b.r.Overlaps(c.r) {
				t.Fatalf("overlapping keyboard targets: %v and %v", b.r, c.r)
			}
		}
	}
}

func TestDaqianTouchComposition(t *testing.T) {
	a := testApp(t)
	want := [4]string{"ㄅㄉˇˋㄓˊ˙ㄚㄞㄢㄦ", "ㄆㄊㄍㄐㄔㄗㄧㄛㄟㄣ", "ㄇㄋㄎㄑㄕㄘㄨㄜㄠㄤ", "ㄈㄌㄏㄒㄖㄙㄩㄝㄡㄥ"}
	if ime.Daqian != want {
		t.Fatal("standard Taiwanese layout changed")
	}
	a.edit("draft")
	a.key("注音")
	paintKeys(t, a)
	keyPixels := bytes.Clone(a.Pix[keyTop*a.Stride:])
	// S U 3 C L 3 on the physical Daqian rows: ㄋㄧˇ ㄏㄠˇ.
	for _, p := range [][2]int{{220, 1159}, {662, 1049}, {244, 939}, {360, 1269}, {871, 1159}, {244, 939}} {
		a.Tap(p[0], p[1])
		paintKeys(t, a)
		if !bytes.Equal(keyPixels, a.Pix[keyTop*a.Stride:]) {
			t.Fatal("typing a phoneme changed the static keyboard area")
		}
	}
	if a.draft != "" || len(a.suggestions) == 0 || a.suggestions[0] != "你好" {
		t.Fatal("multi-syllable conversion did not yield 你好 before committing")
	}
	a.Tap(210, 830)
	if a.draft != "你好" || a.ime.Preedit() != "" {
		t.Fatal("phrase selection did not commit")
	}
	// Explicit first tone below the four physical rows.
	paintKeys(t, a)
	a.Tap(57, 939)   // ㄅ
	a.Tap(710, 939)  // ㄚ
	a.Tap(537, 1374) // ˉ
	before := a.ime.Preedit()
	a.key("DEL")
	if a.draft != "你好" || a.ime.Preedit() != "ㄅㄚ" || a.ime.Preedit() == before {
		t.Fatal("first tone must be editable independently of its syllable")
	}
}

func TestCandidatePagingAndPrediction(t *testing.T) {
	a := testApp(t)
	a.edit("modalLine")
	a.key("注音")
	a.key("ㄧ")
	paintKeys(t, a)
	if len(a.candidatePages) < 3 {
		t.Fatal("expected more than one page")
	}
	second := a.suggestions[a.candidatePages[1]]
	a.Tap(1019, 831)
	paintKeys(t, a)
	if a.candidatePage != 1 {
		t.Fatal("next page")
	}
	a.Tap(53, 831)
	paintKeys(t, a)
	if a.candidatePage != 0 {
		t.Fatal("previous page")
	}
	a.Tap(1019, 831)
	paintKeys(t, a)
	a.key("Space")
	if a.modalValue != second || a.ime.Preedit() != "" {
		t.Fatal("wrong page committed")
	}
	a.key("Enter")
	if strings.Contains(a.modalValue, "\n") {
		t.Fatal("newline in single-line modal")
	}

	a.edit("draft")
	a.key("注音")
	a.add("謝")
	paintKeys(t, a)
	if !slices.Contains(a.suggestions, "謝") {
		t.Fatal("no continuation for 謝")
	}
	a.key("ㄋ")
	a.key("ㄧ")
	a.key("DEL")
	if a.draft != "謝" || a.ime.Preedit() != "ㄋ" {
		t.Fatal("backspace should undo preedit first")
	}
	a.key("DEL")
	a.key("DEL")
	if a.draft != "" {
		t.Fatal("committed text not deleted once preedit was empty")
	}
}

func TestKeyboardModesAndLimits(t *testing.T) {
	a := testApp(t)
	a.edit("modal")
	paintKeys(t, a)
	a.Tap(70, 1035) // QWERTY Q
	a.Tap(80, 1270) // shift
	paintKeys(t, a)
	a.Tap(70, 1035)
	a.key("123")
	paintKeys(t, a)
	a.Tap(70, 915)
	a.key("符")
	paintKeys(t, a)
	a.Tap(70, 915)
	a.key("emoji")
	paintKeys(t, a)
	a.Tap(70, 915)
	a.key("Enter")
	if a.modalValue != "qQ1，😀\n" {
		t.Fatal("mode switch or punctuation failed")
	}
	a.Tap(700, 815)
	paintKeys(t, a)
	a.Tap(77, 918)
	a.key("ABC")
	paintKeys(t, a)
	a.Tap(997, 815)
	if !strings.HasSuffix(a.modalValue, "🐶||") {
		t.Fatal("emoji tab or Markdown shortcut")
	}

	a.edit("draft")
	a.draft = strings.Repeat("a", 1999)
	a.key("emoji")
	a.key("😀")
	if len(a.draft) != 1999 {
		t.Fatal("exceeded UTF-16 limit")
	}
	a.key("注音")
	for _, key := range "ㄋㄧˇㄏㄠˇ" {
		a.key(string(key))
	}
	if a.commitIME() || a.ime.Preedit() == "" {
		t.Fatal("overlength IME conversion was silently dropped")
	}
	a.edit("code")
	paintKeys(t, a)
	a.key("注音")
	a.key("x")
	if a.keyboard != "123" || a.code != "" || a.ime.Preedit() != "" || a.suggestions != nil {
		t.Fatal("non-numeric input or IME state in code entry")
	}
	a.edit("")
	if a.layer.pixels != nil || a.layer.targets != nil {
		t.Fatal("keyboard storage retained after close")
	}
}
