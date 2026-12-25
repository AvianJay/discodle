// Package ui draws on a PW4-sized gray canvas. All geometry, including hit
// regions, uses the same logical coordinate space regardless of X depth.
package ui

import (
	"image"
	"math"
	"os"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const Width = 1072
const Height = 1448
const margin = 42
const space = Width - margin*2
const black = 0
const white = 255

const (
	secondary = 85
	quiet     = 119
	faint     = 170
	line      = 204
	light     = 221
	mist      = 238
)

type target struct {
	r    image.Rectangle
	run  func()
	when uint8           // whether it works during a job; see task.go
	hold func(down bool) // instead of run, for as long as a finger is there
}
type style struct{ size, face int }
type paper struct {
	*image.Gray
	buttons []target
	fonts   [4]*opentype.Font
	faces   map[style]font.Face
	emoji   *emojiSet
	// names finds what a mention refers to when the post does not say. See
	// people.go; nil on a page without an account.
	names func(kind byte, guild, id string) string
	me    func() string                        // the reader's own account ID
	watch func(x, base, size int, text string) // sees every line drawn, in tests
}

// Where a face comes from. pictureSet is the emoji font again, by glyph.
const (
	regular = iota
	strong
	han
	emojis
	pictureSet
)

func newPaper(assets string) (*paper, error) {
	p := &paper{Gray: image.NewGray(image.Rect(0, 0, Width, Height)), faces: map[style]font.Face{}}

	for i, file := range []string{"Inter-Text.ttf", "Inter-Strong.ttf"} {
		b, err := os.ReadFile(assets + "/" + file)
		if err != nil {
			return nil, err
		}
		p.fonts[i], err = opentype.Parse(b)
		if err != nil {
			return nil, err
		}
	}
	// Read CJK glyphs on demand instead of pinning a second 7 MB buffer.
	for i, name := range []string{"TC-Medium.ttf", "Emoji.ttf"} {
		f, err := os.Open(assets + "/" + name)
		if err != nil {
			return nil, err
		}
		p.fonts[2+i], err = opentype.ParseReaderAt(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		if 2+i == emojis {
			p.emoji = openEmoji(p.fonts[emojis], f)
		}
	}
	return p, nil
}
func (p *paper) face(sz, index int) font.Face {
	k := style{sz, index}
	if f := p.faces[k]; f != nil {
		return f
	}
	if index == pictureSet {
		p.faces[k] = &pictureFace{Face: p.face(sz, emojis), set: p.emoji, size: sz}
		return p.faces[k]
	}
	f, err := opentype.NewFace(p.fonts[index], &opentype.FaceOptions{Size: float64(sz), DPI: 72})
	if err != nil {
		panic("invalid font")
	}
	p.faces[k] = f
	return f
}

// Negative font size denotes bold. Use the TC typeface for missing glyphs,
// and one visible substitution rather than omitting unsupported characters.
func (p *paper) glyph(c rune, size int) (font.Face, rune, fixed.Int26_6) {
	i := regular
	if size < 0 {
		i = strong
		size = -size
	}
	f := p.face(size, i)
	switch {
	case unicode.IsControl(c):
		c = ' '
	case unicode.Is(unicode.Cf, c):
		return f, ' ', 0 // Zero-width marks take no room and show nothing.
	case c >= pictures && p.emoji != nil:
		f := p.face(size, pictureSet)
		if d, ok := f.GlyphAdvance(c); ok {
			return f, c, d
		}
	}
	if d, ok := f.GlyphAdvance(c); ok {
		return f, c, d
	}
	tc := p.face(size, han)
	if d, ok := tc.GlyphAdvance(c); ok {
		return tc, c, d
	}
	emoji := p.face(size, emojis)
	if d, ok := emoji.GlyphAdvance(c); ok {
		return emoji, c, d
	}
	d, _ := f.GlyphAdvance('?')
	return f, '?', d
}
func (p *paper) width(s string, size int) int {
	var w fixed.Int26_6
	for _, c := range p.shape(s) {
		if c == '\ufe0f' {
			continue
		}
		_, _, d := p.glyph(c, size)
		w += d
	}
	return w.Ceil()
}
func (p *paper) fit(s string, size, maxw int) string {
	s = p.shape(s)
	w := fixed.Int26_6(0)
	ell := p.width("…", size)
	cut := -1
	for i, c := range s {
		if c == '\ufe0f' {
			continue
		}
		_, _, d := p.glyph(c, size)
		w += d
		if cut < 0 && w.Ceil() > maxw-ell {
			cut = i
		}
		if w.Ceil() > maxw {
			return s[:cut] + "…"
		}
	}
	return s
}

// ink draws one line. lean slants it: none of the fonts has an italic, and
// Han characters never had one.
func (p *paper) ink(x, base, size int, text string, tone uint8, lean bool) {
	if p.watch != nil {
		p.watch(x, base, size, text)
	}
	start := fixed.P(x, base)
	var plain font.Face
	grow := 0
	if size < 0 {
		plain, grow = p.face(-size, han), max(1, (13-size)/27)
	}
	for _, c := range p.shape(text) {
		if c == '\ufe0f' {
			continue
		}
		f, r, d := p.glyph(c, size)
		dr, mask, at, _, ok := f.Glyph(start, r)
		if alpha, _ := mask.(*image.Alpha); ok && alpha != nil {
			// The Han font has one weight. Bold is the same strokes, wider.
			if f == plain {
				p.stamp(dr, alpha, at, base, grow, lean, tone)
			} else {
				p.stamp(dr, alpha, at, base, 0, lean, tone)
			}
		}
		start.X += d
	}
}

// slant is the tangent of 12 degrees, in 1/256.
const slant = 54

// stamp inks a glyph through its coverage mask. grow widens every stroke by
// whole pixels, which stay sharp. The slant moves by fractions of one.
func (p *paper) stamp(dr image.Rectangle, mask *image.Alpha, at image.Point, base, grow int, lean bool, tone uint8) {
	w := dr.Dx()
	if w <= 0 {
		return
	}
	for y := max(dr.Min.Y, p.Rect.Min.Y); y < min(dr.Max.Y, p.Rect.Max.Y); y++ {
		src := mask.Pix[mask.PixOffset(at.X, at.Y+y-dr.Min.Y):][:w]
		dst := p.Pix[(y-p.Rect.Min.Y)*p.Stride:][:p.Rect.Dx()]
		shift := 0
		if lean {
			shift = (base - y) * slant
		}
		left, frac := dr.Min.X-p.Rect.Min.X-grow/2+shift>>8, shift&255
		if grow == 0 && frac == 0 {
			for i, c := range src {
				if x := left + i; c != 0 && x >= 0 && x < len(dst) {
					dst[x] = blend(dst[x], tone, int(c))
				}
			}
			continue
		}
		before := 0
		for i := 0; i <= w+grow; i++ {
			c := 0
			for k := max(0, i-grow); k <= min(i, w-1); k++ {
				c = max(c, int(src[k]))
			}
			v := (c*(256-frac) + before*frac) >> 8
			before = c
			if x := left + i; v != 0 && x >= 0 && x < len(dst) {
				dst[x] = blend(dst[x], tone, v)
			}
		}
	}
}
func blend(under, tone uint8, cover int) uint8 {
	return uint8((int(under)*(255-cover) + int(tone)*cover + 127) / 255)
}
func (p *paper) text(x, base, size int, s string)           { p.ink(x, base, size, s, black, false) }
func (p *paper) label(x, base, size int, s string, t uint8) { p.ink(x, base, size, s, t, false) }
func (p *paper) center(x, base, size int, s string, t uint8) {
	p.label(x-p.width(s, size)/2, base, size, s, t)
}

// paragraph centers text over as many lines as it needs.
func (p *paper) paragraph(cx, base, size, step, width int, s string, t uint8) {
	for i, l := range p.lines(s, size, width) {
		p.center(cx, base+i*step, size, l, t)
	}
}

// breaks reports whether a line may end between two characters: after a space
// or a hyphen and around Han, but never before a closing mark or after an
// opening one.
func breaks(before, c rune) bool {
	if strings.ContainsRune("，。、；：！？…」』）】》〉”’,.;:!?)]}%～", c) || strings.ContainsRune("「『（【《〈“‘([{", before) {
		return false
	}
	return unicode.IsSpace(before) || before == '-' || before >= 0x2e80 || c >= 0x2e80
}
func (p *paper) right(x, y, size int, s string) { p.text(x-p.width(s, size), y, size, s) }
func (p *paper) lines(s string, size, width int) []string {
	var lines []string
	for _, para := range strings.Split(strings.ReplaceAll(p.shape(s), "\r", ""), "\n") {
		if para == "" {
			lines = append(lines, "")
			continue
		}
		start, split := 0, -1
		var w, ws fixed.Int26_6
		var before rune
		for i, c := range para {
			if c == '\ufe0f' {
				continue
			}
			if i > start && breaks(before, c) {
				split, ws = i, w
			}
			before = c
			_, _, d := p.glyph(c, size)
			if w.Ceil()+d.Ceil() > width && i > start {
				at := i
				if split > start && ws.Ceil() > width/2 {
					at = split
					w -= ws
				} else {
					w = 0
				}
				lines = append(lines, strings.TrimRight(para[start:at], " \t"))
				start = at
				split = -1
			}
			w += d
		}
		lines = append(lines, para[start:])
	}
	return lines
}
func (p *paper) fill(x, y, w, h int, shade uint8) {
	// All fills are solid. Avoid a color conversion for every pixel of the
	// white background and each key on the software keyboard.
	r := image.Rect(x, y, x+w, y+h).Intersect(p.Rect)
	if r.Empty() {
		return
	}
	row := p.Pix[r.Min.Y*p.Stride+r.Min.X : r.Min.Y*p.Stride+r.Max.X]
	for i := range row {
		row[i] = shade
	}
	for j := r.Min.Y + 1; j < r.Max.Y; j++ {
		copy(p.Pix[j*p.Stride+r.Min.X:], row)
	}
}

// A rounded fill only touches the scanlines of its own visible shape.
func (p *paper) round(x, y, w, h, r int, t uint8) {
	r = min(r, w/2, h/2)
	p.fill(x, y+r, w, h-2*r, t)
	for dy := 0; dy < r; dy++ {
		d := float64(r-dy) - 0.5
		m := int(float64(r) + .5 - math.Sqrt(float64(r*r)-d*d))
		p.fill(x+m, y+dy, w-2*m, 1, t)
		p.fill(x+m, y+h-dy-1, w-2*m, 1, t)
	}
}
func (p *paper) hit(x, y, w, h int, run func()) {
	if run != nil {
		p.buttons = append(p.buttons, target{r: image.Rect(x, y, x+w, y+h), run: run})
	}
}
func (p *paper) tool(name string, cx, cy, size int, run func()) {
	t := uint8(black)
	if run == nil {
		t = faint
	}
	p.icon(name, cx, cy, size, t)
	p.hit(cx-51, cy-51, 102, 102, run)
}
func (p *paper) pill(x, y, w, h int, text string, active bool, run func()) {
	bg, fg := uint8(mist), uint8(black)
	if active {
		bg, fg = black, white
	}
	p.round(x, y, w, h, h/2, bg)
	p.center(x+w/2, y+h/2+12, -32, text, fg)
	p.hit(x, y, w, h, run)
}
