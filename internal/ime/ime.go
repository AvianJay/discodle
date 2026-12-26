// Package ime implements an offline Traditional Chinese input method. The UI
// owns the committed string and pagination. Engine owns only the composing
// syllables, a read-only dictionary and the latest candidate list.
package ime

import (
	"strings"
	"unicode/utf8"
)

// Daqian follows the physical rows 1…-, Q…P, A…; and Z…/. Space (or an
// explicit ˉ key on a touch keyboard) completes a first-tone syllable.
var Daqian = [4]string{
	"ㄅㄉˇˋㄓˊ˙ㄚㄞㄢㄦ",
	"ㄆㄊㄍㄐㄔㄗㄧㄛㄟㄣ",
	"ㄇㄋㄎㄑㄕㄘㄨㄜㄠㄤ",
	"ㄈㄌㄏㄒㄖㄙㄩㄝㄡㄥ",
}

const maxSyllables = 8

var tones = [...]rune{0, 'ˉ', 'ˊ', 'ˇ', 'ˋ', '˙'}

type syllable struct {
	letters string
	base    uint16 // 1-based lexicon index; 0 while still a prefix
	tone    uint16 // 0 for unspecified, 1–5 for an explicit tone
}

type Engine struct {
	lex     dictionary
	input   []syllable
	ready   bool
	context string
	results []string
}

// Open loads the compact dictionary once. It does not open any user data.
func Open(assetDir string) (*Engine, error) {
	d, err := load(assetDir)
	if err != nil {
		return nil, err
	}
	return &Engine{lex: d}, nil
}

// Feed appends one Zhuyin key. A new phonetic symbol can start the next
// syllable automatically when no legal extension of the previous one exists.
// An explicit tone always terminates a syllable, and can be corrected in place.
// An invalid key changes nothing.
func (e *Engine) Feed(key rune) bool {
	if key == ' ' {
		key = 'ˉ'
	}
	var last *syllable
	if len(e.input) != 0 {
		last = &e.input[len(e.input)-1]
	}
	for i := 1; i < len(tones); i++ {
		if key == tones[i] {
			if last == nil || last.base == 0 {
				return false
			}
			last.tone = uint16(i)
			e.ready = false
			return true
		}
	}
	if key < 'ㄅ' || key > 'ㄩ' {
		return false
	}
	s := string(key)
	if last != nil && last.tone == 0 {
		if id, ok := e.lex.ids[last.letters+s]; ok {
			last.letters += s
			last.base = id
			e.ready = false
			return true
		}
		if last.base == 0 {
			return false
		}
	}
	id, ok := e.lex.ids[s]
	if !ok || len(e.input) == maxSyllables {
		return false
	}
	e.input = append(e.input, syllable{letters: s, base: id})
	e.ready = false
	return true
}

// Backspace returns false only if there was no composing key to erase.
func (e *Engine) Backspace() bool {
	if len(e.input) == 0 {
		return false
	}
	e.ready = false
	i := len(e.input) - 1
	last := &e.input[i]
	if last.tone != 0 {
		last.tone = 0
		return true
	}
	_, n := utf8.DecodeLastRuneInString(last.letters)
	last.letters = last.letters[:len(last.letters)-n]
	last.base = e.lex.ids[last.letters]
	if last.letters == "" {
		e.input = e.input[:i]
	}
	return true
}

func (e *Engine) Reset() {
	e.input = e.input[:0]
	e.ready = false
	e.results = nil
	e.context = ""
}

// Preedit is empty before the user has opened the input method.
func (e *Engine) Preedit() string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	for i, syll := range e.input {
		if i != 0 {
			b.WriteByte(' ')
		}
		b.WriteString(syll.letters)
		if syll.tone != 0 {
			b.WriteRune(tones[syll.tone])
		}
	}
	return b.String()
}

// Candidates returns the ranked strings to append on selection. Choosing one
// commits the entire preedit; the caller then calls Reset. With no preedit the
// strings are predicted suffixes, never repetitions of the committed prefix.
// The returned slice belongs to the engine and should not be modified.
func (e *Engine) Candidates(committed string) []string {
	ctx := tail(committed)
	if !e.ready || ctx != e.context {
		e.results = e.compose(ctx)
		e.context = strings.Clone(ctx)
		e.ready = true
	}
	return e.results
}

// Examine at most three trailing Hanzi. Never retain or index a private draft.
func tail(s string) string {
	end := len(s)
	for range 3 {
		c, n := utf8.DecodeLastRuneInString(s[:end])
		if c < '一' || c > '\u9fff' {
			break
		}
		end -= n
	}
	return s[end:]
}
