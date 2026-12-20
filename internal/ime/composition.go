package ime

import "strings"

type choice struct {
	text  string
	score int
}
type ranked []choice

// Stable top-k selection; equal weights preserve McBopomofo dictionary order.
func (r *ranked) offer(c choice, limit int) {
	rows := *r
	if len(rows) == limit && rows[limit-1].score >= c.score {
		return
	}
	for i, old := range rows {
		if c.text == old.text {
			if old.score >= c.score {
				return
			}
			rows = append(rows[:i], rows[i+1:]...)
			break
		}
	}
	if len(rows) < limit {
		rows = append(rows, choice{})
	}
	i := len(rows) - 1
	for i > 0 && rows[i-1].score < c.score {
		rows[i] = rows[i-1]
		i--
	}
	rows[i] = c
	*r = rows
}

func (e *Engine) matches(w word, offset int, typed []syllable) bool {
	for i := 0; i < min(w.length()-offset, len(typed)); i++ {
		tag := w.tag(offset + i)
		id, tone := tag>>3, tag&7
		s := typed[i]
		if s.tone != 0 && s.tone != tone {
			return false
		}
		if s.base != 0 {
			if s.base != id {
				return false
			}
		} else if !strings.HasPrefix(e.lex.bases[id], s.letters) {
			return false
		}
	}
	return true
}

// Look for a phrase beginning with the longest suffix of the draft. A
// partially typed pronunciation filters that same set of possible endings.
func (e *Engine) continuations(ctx string) ranked {
	const limit = 24
	var result ranked
	for prefix := []rune(ctx); len(prefix) > 0; prefix = prefix[1:] {
		for _, id := range e.lex.starts[uint16(prefix[0])] {
			for w := word(e.lex.buckets[id]); len(w) > 0; w = w[2+4*w.length():] {
				if len(result) == limit && result[limit-1].score >= w.weight() {
					break // buckets are frequency ordered
				}
				n := w.length() - len(prefix)
				if n < 1 || n < len(e.input) || w.char(0) != uint16(prefix[0]) {
					continue
				}
				matched := true
				for i, c := range prefix {
					if w.char(i) != uint16(c) {
						matched = false
						break
					}
				}
				if matched && e.matches(w, len(prefix), e.input) {
					result.offer(choice{w.text(len(prefix)), w.weight()}, limit)
				}
			}
		}
		if len(result) > 0 {
			break
		}
	}
	return result
}

// Each segment is an edge between two syllable boundaries. Combine likely
// segmentations without taking the full Cartesian product of homophones.
func (e *Engine) compose(ctx string) []string {
	const beam = 12
	const wordCost = 220 // -log2 prior in tenths of a bit; favor known phrases
	n := len(e.input)
	var direct, partial, longer ranked
	var paths [maxSyllables + 1]ranked
	paths[0] = ranked{{}}
	for start, s := range e.input {
		if len(paths[start]) == 0 {
			continue
		}
		var edges [maxSyllables + 1]ranked
		// Only the last syllable can be incomplete. A complete first
		// syllable narrows the scan to one bucket, even for a long phrase.
		first, last := int(s.base), int(s.base)
		if s.base == 0 {
			first, last = 1, len(e.lex.bases)-1
		}
		for id := first; id <= last; id++ {
			if s.base == 0 && !strings.HasPrefix(e.lex.bases[id], s.letters) {
				continue
			}
			for w := word(e.lex.buckets[id]); len(w) > 0; w = w[2+4*w.length():] {
				end := start + w.length()
				if end > n && (start > 0 || s.base == 0 || len(longer) >= beam) {
					continue
				}
				if !e.matches(w, 0, e.input[start:]) {
					continue
				}
				c := choice{w.text(0), w.weight()}
				switch {
				case end > n:
					longer.offer(c, beam)
				case start == 0 && end == n:
					if e.input[n-1].base == 0 {
						partial.offer(c, 36)
					} else {
						// Keep all exact matches, including rare Hanzi,
						// available to the keyboard's page controls.
						direct = append(direct, c)
					}
				default:
					edges[end].offer(c, beam)
				}
			}
		}
		for end, options := range edges {
			for _, suffix := range options {
				for _, prefix := range paths[start] {
					paths[end].offer(choice{
						prefix.text + suffix.text,
						prefix.score + suffix.score - wordCost,
					}, beam)
				}
			}
		}
	}

	var result []string
	seen := make(map[string]bool)
	push := func(rows ranked) {
		for _, c := range rows {
			if c.text != "" && !seen[c.text] {
				result = append(result, c.text)
				seen[c.text] = true
			}
		}
	}
	predicted := e.continuations(ctx)
	if n == 0 {
		push(predicted)
		return result
	}
	push(direct[:min(3, len(direct))])
	push(predicted[:min(2, len(predicted))])
	push(partial)
	push(longer[:min(3, len(longer))])
	push(paths[n])
	push(direct)
	push(longer)
	push(predicted)
	return result
}
