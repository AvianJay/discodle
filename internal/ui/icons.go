package ui

import (
	"math"
	"sync"
)

// Icons are centered in their own 24-unit square; the caller owns the larger
// touch target. Cache just coverage, so one mask works on both paper and ink.
func (p *paper) icon(name string, cx, cy, size int, tone uint8) {
	if size < 1 || size > 256 {
		return
	}
	mask := iconMask(name, size)
	left, top := cx-size/2, cy-size/2
	for y := max(p.Rect.Min.Y, top); y < min(p.Rect.Max.Y, top+size); y++ {
		dst := p.Pix[(y-p.Rect.Min.Y)*p.Stride:]
		alpha := mask[(y-top)*size:]
		for x := max(p.Rect.Min.X, left); x < min(p.Rect.Max.X, left+size); x++ {
			a := int(alpha[x-left])
			if a != 0 {
				i := x - p.Rect.Min.X
				dst[i] = uint8((a*int(tone) + (16-a)*int(dst[i]) + 8) >> 4)
			}
		}
	}
}

type iconKey struct {
	name string
	size int
}

var iconCache = struct {
	sync.Mutex
	masks map[iconKey][]uint8
	bytes int
}{masks: make(map[iconKey][]uint8)}

func iconMask(name string, size int) []uint8 {
	iconCache.Lock()
	defer iconCache.Unlock()
	k := iconKey{name, size}
	if m := iconCache.masks[k]; m != nil {
		return m
	}
	// Supersample a union of round strokes, not individual strokes. Otherwise
	// antialiased joins get darker where the segments overlap.
	n := size * 4
	b := iconBrush{n: n, dots: make([]uint8, n*n), radius: .96, value: 1}
	b.paint(name)
	m := make([]uint8, size*size)
	for y := 0; y < n; y++ {
		row := m[(y/4)*size:]
		for x, v := range b.dots[y*n : (y+1)*n] {
			row[x/4] += v
		}
	}
	if iconCache.bytes+len(m) > 384*1024 || len(iconCache.masks) >= 128 {
		clear(iconCache.masks)
		iconCache.bytes = 0
	}
	iconCache.masks[k] = m
	iconCache.bytes += len(m)
	return m
}

type iconBrush struct {
	n      int
	dots   []uint8
	radius float64
	value  uint8
}

// A line segment with circular end caps. A zero-length segment is a dot.
func (b *iconBrush) segment(x1, y1, x2, y2, radius float64) {
	s := float64(b.n) / 24
	x1, y1, x2, y2, radius = x1*s, y1*s, x2*s, y2*s, radius*s
	dx, dy := x2-x1, y2-y1
	inv := 1 / max(dx*dx+dy*dy, 1e-10)
	xl, xr := max(0, int(min(x1, x2)-radius)), min(b.n, int(max(x1, x2)+radius)+1)
	yt, yb := max(0, int(min(y1, y2)-radius)), min(b.n, int(max(y1, y2)+radius)+1)
	for y := yt; y < yb; y++ {
		for x := xl; x < xr; x++ {
			u, v := float64(x)+.5-x1, float64(y)+.5-y1
			t := min(1., max(0., (u*dx+v*dy)*inv))
			u, v = u-t*dx, v-t*dy
			if u*u+v*v <= radius*radius {
				b.dots[y*b.n+x] = b.value
			}
		}
	}
}

func (b *iconBrush) line(xy ...float64) {
	for i := 2; i < len(xy); i += 2 {
		b.segment(xy[i-2], xy[i-1], xy[i], xy[i+1], b.radius)
	}
}

func (b *iconBrush) arc(cx, cy, r, start, end float64) {
	steps := 1 + int(math.Abs(end-start)/8)
	var x, y float64
	for i := 0; i <= steps; i++ {
		s, c := math.Sincos((start + (end-start)*float64(i)/float64(steps)) * math.Pi / 180)
		nx, ny := cx+r*c, cy+r*s
		if i > 0 {
			b.line(x, y, nx, ny)
		}
		x, y = nx, ny
	}
}

func (b *iconBrush) rect(l, t, r, d, rad float64) {
	b.line(l+rad, t, r-rad, t)
	b.arc(r-rad, t+rad, rad, -90, 0)
	b.line(r, t+rad, r, d-rad)
	b.arc(r-rad, d-rad, rad, 0, 90)
	b.line(r-rad, d, l+rad, d)
	b.arc(l+rad, d-rad, rad, 90, 180)
	b.line(l, d-rad, l, t+rad)
	b.arc(l+rad, t+rad, rad, 180, 270)
}

// strike crosses an icon out, with a gap on both sides of the stroke.
func (b *iconBrush) strike() {
	b.value = 0
	b.segment(4, 3, 21.5, 20.5, 2.5)
	b.value = 1
	b.segment(3, 3, 21, 21, b.radius)
}

func (b *iconBrush) paint(name string) {
	line, arc, rect := b.line, b.arc, b.rect
	dot := func(x, y, r float64) { b.segment(x, y, x, y, r) }
	switch name {
	case "back":
		line(15.5, 5, 8.5, 12, 15.5, 19)
	case "forward":
		line(8.5, 5, 15.5, 12, 8.5, 19)
	case "up":
		line(5, 15.5, 12, 8.5, 19, 15.5)
	case "down":
		line(5, 8.5, 12, 15.5, 19, 8.5)
	case "close":
		line(5, 5, 19, 19)
		line(5, 19, 19, 5)
	case "arrow":
		line(3, 12, 21, 12)
		line(14, 5, 21, 12, 14, 19)
	case "settings":
		arc(12, 12, 3.25, 0, 360)
		var gear []float64
		for i := 0; i < 8; i++ {
			for j, a := range []float64{-13, -7, 7, 13} {
				s, c := math.Sincos((45*float64(i) + a) * math.Pi / 180)
				r := []float64{8, 10.4, 10.4, 8}[j]
				gear = append(gear, 12+r*c, 12+r*s)
			}
		}
		line(append(gear, gear[0], gear[1])...)
	case "sync":
		arc(12, 12, 8.75, 195, 336)
		line(20.5, 3, 20.5, 8.5, 15, 8.5)
		arc(12, 12, 8.75, 15, 156)
		line(3.5, 21, 3.5, 15.5, 9, 15.5)
	case "chat":
		line(2.5, 6.5, 2.5, 17, 6.5, 14, 13, 14)
		arc(13, 11, 3, 90, 0)
		line(16, 11, 16, 6.5)
		arc(13, 6.5, 3, 0, -90)
		line(13, 3.5, 5.5, 3.5)
		arc(5.5, 6.5, 3, 270, 180)
		arc(18.5, 11.5, 3, -83, 0)
		line(21.5, 11.5, 21.5, 21.5, 17, 18.5, 12, 18.5)
		arc(12, 15.5, 3, 90, 150)
	case "server":
		rect(2.5, 2.5, 16, 16, 3.7)
		arc(18.5, 10.5, 3, -86, 0)
		line(21.5, 10.5, 21.5, 18)
		arc(18, 18, 3.5, 0, 90)
		line(18, 21.5, 10.5, 21.5)
		arc(10.5, 18.5, 3, 90, 176)
		dot(7, 9.25, 1.3)
		dot(11.5, 9.25, 1.3)
	case "hash":
		line(10, 3, 6.5, 21)
		line(17.5, 3, 14, 21)
		line(4, 8.5, 21, 8.5)
		line(3, 15.5, 20, 15.5)
	case "at":
		arc(12, 12, 4.25, 0, 360)
		line(16.25, 8, 16.25, 13)
		arc(19, 13, 2.75, 180, 0)
		arc(12, 12, 9.75, 6, -298)
	case "send":
		line(2.3, 10, 21.5, 2.5, 14, 21.7, 10.4, 13.6, 2.3, 10)
		line(10.4, 13.6, 21.5, 2.5)
	case "smile", "addReaction":
		if name == "addReaction" {
			arc(11, 13, 9.25, -10, 277)
			line(16, 5, 22, 5)
			line(19, 2, 19, 8)
		} else {
			arc(12, 12, 9.75, 0, 360)
		}
		offset := 0.
		if name == "addReaction" {
			offset = 1
		}
		dot(8.7-offset, 10+offset, 1.2)
		dot(15.3-offset, 10+offset, 1.2)
		arc(12-offset, 12.25+offset, 4.35, 36, 144)
	case "image":
		rect(2.5, 3, 21.5, 21, 3.5)
		arc(8.3, 8.8, 1.65, 0, 360)
		line(4.25, 20, 9, 15.25, 11, 17.25, 17.5, 10.75, 21.5, 14.75)
	case "reply":
		line(10, 4, 2.5, 11, 10, 18, 10, 13.5, 13, 13.5)
		arc(13, 23, 9.5, -90, -24)
		line(21.68, 19.14, 21.68, 17)
		arc(12.68, 17, 9, 0, -90)
		line(12.68, 8, 10, 8, 10, 4)
	case "more":
		for _, x := range []float64{5, 12, 19} {
			dot(x, 12, 1.75)
		}
	case "edit":
		line(12, 4, 6, 4)
		arc(6, 7, 3, -90, -180)
		line(3, 7, 3, 18)
		arc(6, 18, 3, 180, 90)
		line(6, 21, 17, 21)
		arc(17, 18, 3, 90, 0)
		line(20, 18, 20, 12)
		line(9.5, 11.5, 18, 3, 21, 6, 12.5, 14.5, 8.5, 15.5, 9.5, 11.5)
	case "lock":
		rect(4, 10, 20, 21, 2.75)
		arc(12, 7, 4.75, 180, 360)
		line(7.25, 7, 7.25, 10)
		line(16.75, 7, 16.75, 10)
		line(12, 14.5, 12, 16.5)
	case "mail":
		rect(2, 4.5, 22, 19.5, 3)
		line(2.5, 6.5, 12, 13.5, 21.5, 6.5)
	case "power":
		arc(12, 12.7, 8.8, -55, 235)
		line(12, 2, 12, 12)
	case "check":
		line(3.5, 12, 9.5, 18, 20.5, 6)
	case "trash":
		line(3, 6, 21, 6)
		line(8.5, 6, 9, 2.5, 15, 2.5, 15.5, 6)
		line(5, 6, 6, 19.5, 7.5, 21, 16.5, 21, 18, 19.5, 19, 6)
		line(10, 10, 10, 17)
		line(14, 10, 14, 17)
	case "offline":
		line(3, 3, 21, 21)
		arc(12, 20, 15, -134, -117)
		arc(12, 20, 15, -91, -46)
		arc(12, 20, 10, -132, -93)
		arc(12, 20, 10, -74, -48)
		arc(12, 20, 5.2, -128, -54)
		dot(12, 20, 1.4)
	case "keyboard":
		rect(1.75, 4, 22.25, 20, 3)
		for _, x := range []float64{5.6, 8.8, 12, 15.2, 18.4} {
			dot(x, 8.5, .94)
			dot(x, 12, .94)
		}
		line(8, 15.75, 16, 15.75)
	case "delete":
		line(19, 4.5, 8, 4.5, 1.75, 12, 8, 19.5, 19, 19.5)
		arc(19, 16.5, 3, 90, 0)
		line(22, 16.5, 22, 7.5)
		arc(19, 7.5, 3, 0, -90)
		line(11, 9, 17, 15)
		line(11, 15, 17, 9)
	case "shift":
		line(12, 3, 2, 13, 7.5, 13, 7.5, 20, 16.5, 20, 16.5, 13, 22, 13, 12, 3)
	case "return":
		line(21, 5, 21, 11)
		arc(18, 11, 3, 0, 90)
		line(18, 14, 3, 14)
		line(8.5, 8.5, 3, 14, 8.5, 19.5)
	case "search":
		arc(10.5, 10.5, 7.7, 0, 360)
		line(16, 16, 21.5, 21.5)
	case "bookmark", "marked":
		line(5, 5, 5, 21, 12, 16, 19, 21, 19, 5)
		arc(17, 5, 2, 0, -90)
		line(17, 3, 7, 3)
		arc(7, 5, 2, -90, -180)
		if name == "marked" {
			for x := 6.; x <= 18; x++ {
				line(x, 4, x, 16+math.Abs(12-x)*5/7)
			}
		}
	case "grid":
		for _, x := range []float64{3, 13.75} {
			for _, y := range []float64{3, 13.75} {
				rect(x, y, x+7.25, y+7.25, 1.9)
			}
		}
	case "bolt":
		line(14, 2, 4, 14, 11, 14, 10, 22, 20, 10, 13, 10, 14, 2)
	case "bell":
		line(12, 2.4, 12, 4.2)
		arc(12, 10.6, 6.4, 180, 360)
		line(5.6, 10.6, 5.6, 14.6, 3.4, 18.2, 20.6, 18.2, 18.4, 14.6, 18.4, 10.6)
		arc(12, 19.2, 2.5, 15, 165)
	case "clock":
		arc(12, 12, 9.7, 0, 360)
		line(12, 6, 12, 12, 16, 14.5)
	case "globe":
		arc(12, 12, 9.7, 0, 360)
		line(2.3, 12, 21.7, 12)
		arc(18.5, 12, 11.7, 124, 236)
		arc(5.5, 12, 11.7, -56, 56)
	case "user":
		arc(12, 7.7, 4.6, 0, 360)
		arc(12, 22.5, 8.6, 190, 350)
		line(3.5, 21, 20.5, 21)
	case "pin":
		line(8, 3, 16, 3)
		line(9, 3, 9, 10, 5.5, 14.5, 18.5, 14.5, 15, 10, 15, 3)
		line(12, 14.5, 12, 21.5)
	case "play":
		line(6.5, 3.5, 20, 12, 6.5, 20.5, 6.5, 3.5)
	case "voice":
		rect(8.5, 2.3, 15.5, 14, 3.5)
		arc(12, 11, 7, 0, 180)
		line(12, 18, 12, 21.7)
		line(8, 21.7, 16, 21.7)
	case "voiceOff":
		b.paint("voice")
		b.strike()
	case "headphones":
		arc(12, 13, 9, 180, 360)
		line(3, 13, 3, 16)
		line(21, 13, 21, 16)
		rect(3, 13.8, 7.2, 20.6, 1.8)
		rect(16.8, 13.8, 21, 20.6, 1.8)
	case "headphonesOff":
		b.paint("headphones")
		b.strike()
	case "speaker":
		line(3, 9, 7, 9, 12.5, 4, 12.5, 20, 7, 15, 3, 15, 3, 9)
		arc(12.5, 12, 4, -50, 50)
		arc(12.5, 12, 8.6, -52, 52)
	case "phone":
		// A handset lying down: the end of a call.
		arc(12, 21, 11.5, 214, 326)
		arc(12, 21, 6.4, 222, 318)
		line(2.5, 14.6, 2.2, 17.6, 6.6, 18.2, 7.3, 16.7)
		line(21.5, 14.6, 21.8, 17.6, 17.4, 18.2, 16.7, 16.7)
	case "minus":
		line(4, 12, 20, 12)
	case "plus":
		line(4, 12, 20, 12)
		line(12, 4, 12, 20)
	case "inbox":
		line(2, 13, 6, 4, 18, 4, 22, 13, 22, 17)
		arc(19, 17, 3, 0, 90)
		line(19, 20, 5, 20)
		arc(5, 17, 3, 90, 180)
		line(2, 17, 2, 13, 8, 13, 10, 16, 14, 16, 16, 13, 22, 13)
	case "logo":
		// The silhouette is both a D and a speech bubble. Counter strokes
		// are transparent, so they work in reverse on selected destinations.
		b.segment(10, 11, 14, 11, 8.75)
		b.segment(5, 6, 5, 16, 3.75)
		b.segment(5, 6, 12, 6, 3.75)
		b.segment(5, 16, 12, 16, 3.75)
		for i := 0; i < 24; i++ {
			y := 16 + float64(i)*.25
			b.segment(2, y, 11.2-float64(i)*.4, y, .75)
		}
		b.value = 0
		b.segment(7, 8.75, 16, 8.75, 1.23)
		b.segment(7, 13.8, 12.5, 13.8, 1.23)
	}
}
