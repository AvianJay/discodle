package ime

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func engine(t testing.TB) *Engine {
	t.Helper()
	e, err := Open("../../assets")
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func feed(t testing.TB, e *Engine, keys string) {
	t.Helper()
	for _, key := range keys {
		if !e.Feed(key) {
			t.Fatalf("rejected %q in %q", key, keys)
		}
	}
}

func TestDaqian(t *testing.T) {
	physical := []string{"1234567890-", "qwertyuiop", "asdfghjkl;", "zxcvbnm,./"}
	mapping := map[rune]rune{}
	for i, row := range Daqian {
		signs := []rune(row)
		if len(signs) != len(physical[i]) {
			t.Fatalf("unexpected layout width on row %d", i)
		}
		for j, key := range physical[i] {
			mapping[signs[j]] = key
		}
	}
	var keys strings.Builder
	for r := 'ㄅ'; r <= 'ㄩ'; r++ {
		keys.WriteRune(mapping[r])
	}
	for _, r := range "ˊˇˋ˙" {
		keys.WriteRune(mapping[r])
	}
	if keys.String() != "1qaz2wsxedcrfv5tgbyhn8ik,9ol.0p;/-ujm6347" {
		t.Fatal("missing or transposed key")
	}
}

func TestPhoneticCandidates(t *testing.T) {
	e := engine(t)
	for _, tc := range []struct {
		keys, expected string
	}{
		{"ㄋㄧ", "你"}, {"ㄏㄠ", "好"}, {"ㄉㄜ˙", "的"}, {"ㄇㄚˇ", "馬"},
		{"ㄋㄧˇㄏㄠˇ", "你好"}, {"ㄋㄧㄏㄠ", "你好"}, {"ㄒㄧㄝˋㄒㄧㄝ˙", "謝謝"},
		{"ㄨㄛˇㄇㄣ˙", "我們"}, {"ㄐㄧㄣ ㄊㄧㄢˉ", "今天"},
		{"ㄇㄧㄥˊㄊㄧㄢ", "明天"}, {"ㄓㄨㄥˉㄏㄨㄚˊㄇㄧㄣˊㄍㄨㄛˊ", "中華民國"},
	} {
		e.Reset()
		feed(t, e, tc.keys)
		got := e.Candidates("")
		if len(got) == 0 || got[0] != tc.expected {
			t.Errorf("%s: first candidates %v, want %s", tc.keys, got[:min(6, len(got))], tc.expected)
		}
	}
}

func TestTonesSelectionAndSegments(t *testing.T) {
	e := engine(t)
	feed(t, e, "ㄇㄚ")
	for _, pair := range []string{"ˉ媽", "ˊ麻", "ˇ馬", "ˋ罵", "˙嗎"} {
		p := []rune(pair)
		if !e.Feed(p[0]) || !slices.Contains(e.Candidates(""), string(p[1])) {
			t.Errorf("missing candidate for %s: %v", pair, e.Candidates(""))
		}
	}
	if slices.Contains(e.Candidates(""), "馬") {
		t.Fatal("explicit tone did not filter candidates")
	}
	e.Reset()
	feed(t, e, "ㄊㄞˊㄨㄢˉ")
	if !slices.Contains(e.Candidates(""), "臺灣") || !slices.Contains(e.Candidates(""), "台灣") {
		t.Fatal("Taiwan variants lost")
	}
	e.Reset()
	// Not one phrase in the lexicon: exercise the segmenter.
	feed(t, e, "ㄇㄧㄥˊㄊㄧㄢˉㄨㄢˇㄢˉ")
	if got := e.Candidates(""); !slices.Contains(got, "明天晚安") {
		t.Fatal("failed to join separate dictionary phrases", got)
	}
	e.Reset()
	feed(t, e, "ㄕ")
	if len(e.Candidates("")) < 30 {
		t.Fatal("homophones truncated before pagination")
	}
}

func TestEditing(t *testing.T) {
	e := engine(t)
	if e.Backspace() || e.Feed('!') || e.Feed('ˇ') {
		t.Fatal("unexpected acceptance of non-phonetic input")
	}
	feed(t, e, "ㄋ")
	if e.Feed('ˊ') || e.Feed('ㄏ') || e.Preedit() != "ㄋ" || len(e.Candidates("")) == 0 {
		t.Fatal("incomplete initial")
	}
	feed(t, e, "ㄧˇㄏㄠˇ")
	for _, want := range []string{"ㄋㄧˇ ㄏㄠˇ", "ㄋㄧˇ ㄏㄠ", "ㄋㄧˇ ㄏ", "ㄋㄧˇ", "ㄋㄧ", "ㄋ"} {
		if e.Preedit() != want || !e.Backspace() {
			t.Errorf("bad preedit; want %q", want)
		}
	}
	if e.Preedit() != "" || e.Backspace() {
		t.Fatal("backspace failed to clear the preedit")
	}
	feed(t, e, strings.Repeat("ㄋㄧˇ", maxSyllables))
	if e.Feed('ㄏ') {
		t.Fatal("unbounded input")
	}
}

func TestPrediction(t *testing.T) {
	e := engine(t)
	for _, tc := range []struct{ committed, suffix string }{
		{"明", "天"}, {"謝", "謝"}, {"我們說：好久", "不見"},
		{"剛到臺灣", "人"}, {"中華", "民國"}, {"我", "們"}, {"你", "好"},
	} {
		got := e.Candidates(tc.committed)
		if !slices.Contains(got, tc.suffix) {
			t.Errorf("missing %q after %q, got %v", tc.suffix, tc.committed, got)
		}
	}
	if len(e.Candidates("我。")) > 0 || len(e.Candidates("")) > 0 {
		t.Fatal("predicted across punctuation")
	}
	feed(t, e, "ㄏ")
	if !slices.Contains(e.Candidates("你"), "好") {
		t.Fatal("prediction did not match incomplete syllable")
	}
}

func TestRejectCorruption(t *testing.T) {
	data, err := os.ReadFile("../../assets/mandarin.bin")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{0, 4, 9, 11, 20, len(data) - 1} {
		if _, err := parse(data[:n]); err == nil {
			t.Fatalf("accepted truncated asset: %d", n)
		}
	}
	data[11], data[12], data[13], data[14] = 255, 255, 255, 255
	if _, err := parse(data); err == nil {
		t.Fatal("accepted malformed bucket size")
	}
}

func BenchmarkInput(b *testing.B) {
	e := engine(b)
	for b.Loop() {
		e.Reset()
		for _, c := range "ㄋㄧˇㄏㄠˇ" {
			e.Feed(c)
			e.Candidates("大家")
		}
	}
}
