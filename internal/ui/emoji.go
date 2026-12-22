package ui

import (
	"encoding/binary"
	"image"
	"image/draw"
	"io"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// One emoji is often several code points: a flag is two letters, a family is
// people with joiners between them, a thumb can carry a skin tone. The font
// has a picture for each, but only its ligature table says which, and the
// font package does not read that table. So it is read here once, and shape
// gives every such picture one private rune. Code that measures, wraps and
// draws text rune by rune then needs to know nothing about any of this.
const pictures rune = 0xF0000 // plus the glyph index in Emoji.ttf

const (
	joiner    = '\u200d'
	textStyle = '\ufe0e'
	pictStyle = '\ufe0f'
	keycap    = '\u20e3'
	handshake = '\U0001f91d'
	person    = '\U0001f9d1'
)

func skinTone(c rune) bool { return c >= 0x1F3FB && c <= 0x1F3FF }
func region(c rune) bool   { return c >= 0x1F1E6 && c <= 0x1F1FF }
func flagTag(c rune) bool  { return c >= 0xE0020 && c <= 0xE007F } // Scotland and England

type joined struct {
	rest []uint16 // glyphs after the first
	out  uint16
}

type emojiSet struct {
	font  *opentype.Font
	buf   sfnt.Buffer
	joins map[uint16][]joined // by first glyph, longest first
}

func (e *emojiSet) index(c rune) uint16 {
	i, err := e.font.GlyphIndex(&e.buf, c)
	if err != nil {
		return 0
	}
	return uint16(i)
}

func openEmoji(f *opentype.Font, r io.ReaderAt) *emojiSet {
	e := &emojiSet{font: f, joins: map[uint16][]joined{}}
	tones := map[uint16]bool{}
	for c := rune(0x1F3FB); c <= 0x1F3FF; c++ {
		tones[e.index(c)] = true
	}
	readJoins(r, func(first uint16, j joined) {
		for _, g := range append(j.rest, first) {
			if tones[g] {
				return // One gray picture serves all skin tones; shape drops them.
			}
		}
		e.joins[first] = append(e.joins[first], j)
	})
	for _, list := range e.joins {
		sort.SliceStable(list, func(i, j int) bool { return len(list[i].rest) > len(list[j].rest) })
	}
	return e
}

// readJoins visits the ligatures of a font's GSUB table. Anything unexpected
// ends the walk: emoji are then drawn in parts, as before.
func readJoins(r io.ReaderAt, visit func(first uint16, j joined)) {
	head := make([]byte, 12+16*64)
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	var table []byte
	for at := 12; at+16 <= len(head) && at < 12+16*int(binary.BigEndian.Uint16(head[4:])); at += 16 {
		if string(head[at:at+4]) == "GSUB" {
			size := binary.BigEndian.Uint32(head[at+12:])
			if size > 256<<10 {
				return
			}
			table = make([]byte, size)
			if _, err := r.ReadAt(table, int64(binary.BigEndian.Uint32(head[at+8:]))); err != nil && err != io.EOF {
				return
			}
		}
	}
	defer func() { _ = recover() }() // An offset outside the table.
	u16 := func(at int) int { return int(binary.BigEndian.Uint16(table[at:])) }
	if len(table) < 10 {
		return
	}
	lookups := u16(8)
	for i := range u16(lookups) {
		lookup := lookups + u16(lookups+2+2*i)
		for j := range u16(lookup + 4) {
			kind, sub := u16(lookup), lookup+u16(lookup+6+2*j)
			if kind == 7 { // The same thing behind a longer offset.
				kind, sub = u16(sub+2), sub+int(binary.BigEndian.Uint32(table[sub+4:]))
			}
			if kind != 4 {
				continue
			}
			for k, first := range coverage(table, sub+u16(sub+2)) {
				if k >= u16(sub+4) {
					break
				}
				set := sub + u16(sub+6+2*k)
				for l := range u16(set) {
					lig := set + u16(set+2+2*l)
					j := joined{out: uint16(u16(lig)), rest: make([]uint16, u16(lig+2)-1)}
					for m := range j.rest {
						j.rest[m] = uint16(u16(lig + 4 + 2*m))
					}
					visit(first, j)
				}
			}
		}
	}
}

func coverage(table []byte, at int) (glyphs []uint16) {
	u16 := func(at int) int { return int(binary.BigEndian.Uint16(table[at:])) }
	for i := range u16(at + 2) {
		if u16(at) == 1 {
			glyphs = append(glyphs, uint16(u16(at+4+2*i)))
			continue
		}
		for g := u16(at + 4 + 6*i); g <= u16(at+6+6*i); g++ {
			glyphs = append(glyphs, uint16(g))
		}
	}
	return glyphs
}

// composed is a quick look for anything shape could change. Most text has none.
func composed(s string) bool {
	for i := 0; i+2 < len(s); i++ {
		switch s[i] {
		case 0xE2: // U+200D, U+20E3
			if s[i+1] == 0x80 && s[i+2] == 0x8D || s[i+1] == 0x83 && s[i+2] == 0xA3 {
				return true
			}
		case 0xEF: // U+FE0E, U+FE0F
			if s[i+1] == 0xB8 && s[i+2]&^1 == 0x8E {
				return true
			}
		case 0xF0: // regional letters and skin tones
			if s[i+1] == 0x9F && i+3 < len(s) && (s[i+2] == 0x87 || s[i+2] == 0x8F && s[i+3] >= 0xBB) {
				return true
			}
		case 0xF3: // flag tags
			return true
		}
	}
	return false
}

// shape replaces each emoji made of parts with its one picture.
func (p *paper) shape(s string) string {
	if p.emoji == nil || !composed(s) {
		return s
	}
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); {
		out, n := p.emoji.join(rs[i:])
		if n == 0 {
			switch c := rs[i]; {
			case c == joiner || c == textStyle || c == pictStyle || flagTag(c) || skinTone(c) && i > 0 && rs[i-1] > 0x2000:
			case i+1 < len(rs) && rs[i+1] == pictStyle && c != '❤' && c < pictures && p.emoji.index(c) != 0:
				// The picture, not the text symbol. A red heart is the exception:
				// the font hatches it for its color, and solid black reads better.
				out = pictures + rune(p.emoji.index(c))
			default:
				out = c
			}
			n = 1
		}
		if out != 0 {
			b.WriteRune(out)
		}
		i += n
	}
	return b.String()
}

// join finds the longest picture that starts here, and how many runes it uses.
func (e *emojiSet) join(rs []rune) (rune, int) {
	first := e.index(rs[0])
	list := e.joins[first]
	if first == 0 || len(list) == 0 {
		return 0, 0
	}
	// Parts that matter, and where each one ends in rs.
	var parts, ends [12]int
	n := 0
	for i := 0; i < len(rs) && n < len(parts); i++ {
		switch c := rs[i]; {
		case i > 0 && (c == pictStyle || c == textStyle || skinTone(c)):
			ends[n-1] = i + 1
			continue
		case i > 0 && !(c == joiner || c == keycap || rs[i-1] == joiner || region(c) && n == 1 || flagTag(c)):
			i = len(rs)
		default:
			parts[n], ends[n] = int(c), i+1
			n++
		}
	}
	// Two people of different skin tones hold hands in a longer sequence than
	// two without. There is one picture for all of them.
	if n >= 5 && parts[2] == handshake {
		parts[0], parts[4] = person, person
		list = e.joins[e.index(person)]
	}
	for _, j := range list {
		if len(j.rest) >= n {
			continue
		}
		match := true
		for k, g := range j.rest {
			if e.index(rune(parts[k+1])) != g {
				match = false
				break
			}
		}
		if match {
			return pictures + rune(j.out), ends[len(j.rest)]
		}
	}
	return 0, 0
}

// pictograph reports whether a shaped rune is an emoji rather than text.
func (p *paper) pictograph(c rune) bool {
	switch {
	case c >= pictures:
		return true
	case c >= 0x1F000, c >= 0x2600 && c <= 0x27BF, c >= 0x2B00 && c <= 0x2BFF, c >= 0x231A && c <= 0x23FF,
		c == 0x3030, c == 0x303D, c == 0x3297, c == 0x3299:
		return p.emoji != nil && p.emoji.index(c) != 0
	}
	return false
}

// pictureFace draws glyphs by index, for runes that only shape can produce.
type pictureFace struct {
	font.Face
	set  *emojiSet
	size int
	buf  sfnt.Buffer
	pen  vector.Rasterizer
	mask image.Alpha
}

func (f *pictureFace) GlyphAdvance(c rune) (fixed.Int26_6, bool) {
	d, err := f.set.font.GlyphAdvance(&f.buf, sfnt.GlyphIndex(c-pictures), fixed.I(f.size), font.HintingNone)
	return d, err == nil
}

func (f *pictureFace) Glyph(dot fixed.Point26_6, c rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	advance, ok := f.GlyphAdvance(c)
	segments, err := f.set.font.LoadGlyph(&f.buf, sfnt.GlyphIndex(c-pictures), fixed.I(f.size), nil)
	if !ok || err != nil {
		return image.Rectangle{}, nil, image.Point{}, 0, false
	}
	box := segments.Bounds().Add(dot)
	dr := image.Rect(box.Min.X.Floor(), box.Min.Y.Floor(), box.Max.X.Ceil(), box.Max.Y.Ceil())
	w, h := dr.Dx(), dr.Dy()
	if w <= 0 || h <= 0 || w > 512 || h > 512 {
		return dr, &f.mask, image.Point{}, advance, w <= 0 || h <= 0
	}
	if cap(f.mask.Pix) < w*h {
		f.mask.Pix = make([]uint8, w*h)
	}
	f.mask.Pix, f.mask.Stride, f.mask.Rect = f.mask.Pix[:w*h], w, image.Rect(0, 0, w, h)
	at := func(p fixed.Point26_6) (float32, float32) {
		return float32(p.X+dot.X-fixed.I(dr.Min.X)) / 64, float32(p.Y+dot.Y-fixed.I(dr.Min.Y)) / 64
	}
	f.pen.Reset(w, h)
	f.pen.DrawOp = draw.Src
	for _, s := range segments {
		x, y := at(s.Args[0])
		switch s.Op {
		case sfnt.SegmentOpMoveTo:
			f.pen.MoveTo(x, y)
		case sfnt.SegmentOpLineTo:
			f.pen.LineTo(x, y)
		case sfnt.SegmentOpQuadTo:
			u, v := at(s.Args[1])
			f.pen.QuadTo(x, y, u, v)
		case sfnt.SegmentOpCubeTo:
			u, v := at(s.Args[1])
			g, k := at(s.Args[2])
			f.pen.CubeTo(x, y, u, v, g, k)
		}
	}
	f.pen.Draw(&f.mask, f.mask.Rect, image.Opaque, image.Point{})
	return dr, &f.mask, image.Point{}, advance, true
}

// character is how many bytes of s the first thing on display takes: a whole
// emoji with its invisible parts, or one rune.
func (p *paper) character(s string) int {
	_, n := utf8.DecodeRuneInString(s)
	if p.emoji == nil || n < 3 && (len(s) == n || s[n] < 0xE2) {
		return n // Nothing that is put together starts with these.
	}
	rs := make([]rune, 0, 12)
	for at := 0; at < len(s) && len(rs) < cap(rs); {
		c, size := utf8.DecodeRuneInString(s[at:])
		rs = append(rs, c)
		at += size
	}
	if _, used := p.emoji.join(rs); used > 0 {
		n = 0
		for _, c := range rs[:used] {
			n += utf8.RuneLen(c)
		}
		return n
	}
	for n < len(s) {
		c, size := utf8.DecodeRuneInString(s[n:])
		if c != pictStyle && c != textStyle && c != joiner && !skinTone(c) {
			break
		}
		n += size
	}
	return n
}

// lastCharacter is the same from the end, so that one press of delete removes
// a whole emoji and not one of its parts.
func (p *paper) lastCharacter(s string) int {
	tail := s[max(0, len(s)-96):]
	for tail != "" && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	last := 0
	for tail != "" {
		last = p.character(tail)
		tail = tail[last:]
	}
	return last
}
