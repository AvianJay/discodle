// Package ui draws on a PW4-sized gray canvas. All geometry, including hit
// regions, uses the same logical coordinate space regardless of X depth.
package ui

import (
	"image"
	"image/color"
	"image/draw"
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

var tones [256]*image.Uniform

func init() {
	for i := range tones {
		tones[i] = image.NewUniform(color.Gray{Y: uint8(i)})
	}
}

type target struct {
	r   image.Rectangle
	run func()
}
type style struct{ size, face int }
type paper struct {
	*image.Gray
	buttons []target
	fonts   [4]*opentype.Font
	faces   map[style]font.Face
}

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
	}
	return p, nil
}
func (p *paper) face(sz, index int) font.Face {
	k := style{sz, index}
	if f := p.faces[k]; f != nil {
		return f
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
	i := 0
	if size < 0 {
		i = 1
		size = -size
	}
	f := p.face(size, i)
	if unicode.IsControl(c) {
		c = ' '
	}
	if d, ok := f.GlyphAdvance(c); ok {
		return f, c, d
	}
	tc := p.face(size, 2)
	if d, ok := tc.GlyphAdvance(c); ok {
		return tc, c, d
	}
	emoji := p.face(size, 3)
	if d, ok := emoji.GlyphAdvance(c); ok {
		return emoji, c, d
	}
	d, _ := f.GlyphAdvance('?')
	return f, '?', d
}
func (p *paper) width(s string, size int) int {
	var w fixed.Int26_6
	for _, c := range s {
		if c == '\ufe0f' {
			continue
		}
		_, _, d := p.glyph(c, size)
		w += d
	}
	return w.Ceil()
}
func (p *paper) fit(s string, size, maxw int) string {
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
func (p *paper) write(x, base, size int, text string, src image.Image) {
	start := fixed.P(x, base)
	for _, c := range text {
		if c == '\ufe0f' {
			continue
		}
		f, r, _ := p.glyph(c, size)
		dr, mask, at, adv, ok := f.Glyph(start, r)
		if ok {
			draw.DrawMask(p.Gray, dr, src, image.Point{}, mask, at, draw.Over)
		}
		start.X += adv
	}
}
func (p *paper) text(x, base, size int, s string)           { p.write(x, base, size, s, tones[black]) }
func (p *paper) label(x, base, size int, s string, t uint8) { p.write(x, base, size, s, tones[t]) }
func (p *paper) center(x, base, size int, s string, t uint8) {
	p.label(x-p.width(s, size)/2, base, size, s, t)
}
func (p *paper) right(x, y, size int, s string) { p.text(x-p.width(s, size), y, size, s) }
func (p *paper) lines(s string, size, width int) []string {
	var lines []string
	for _, para := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		if para == "" {
			lines = append(lines, "")
			continue
		}
		start, split := 0, -1
		var w, ws fixed.Int26_6
		for i, c := range para {
			if c == '\ufe0f' {
				continue
			}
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
			if unicode.IsSpace(c) || c == '-' || c >= 0x2e80 {
				split = i + len(string(c))
				ws = w
			}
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
		p.buttons = append(p.buttons, target{image.Rect(x, y, x+w, y+h), run})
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
