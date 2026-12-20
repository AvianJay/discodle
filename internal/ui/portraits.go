package ui

import "image"

// Original, local-only fallback portraits. Keep the silhouette and eyes
// legible at thumbnail size; the caller crops the square to a circle.
func portrait(seed string) *image.Gray {
	h := uint32(2166136261)
	for i := 0; i < len(seed); i++ {
		h = (h ^ uint32(seed[i])) * 16777619
	}
	var p sticker
	draw := [...]func(*sticker){
		(*sticker).cat, (*sticker).panda, (*sticker).fox, (*sticker).penguin,
		(*sticker).frog, (*sticker).bear, (*sticker).bunny, (*sticker).koala,
	}
	draw[h%uint32(len(draw))](&p)
	dst := image.NewGray(image.Rect(0, 0, 96, 96))
	for y := range 96 {
		for x := range 96 {
			sum := 0
			for j := range 3 {
				r := &p[y*3+j]
				sum += int(r[x*3]) + int(r[x*3+1]) + int(r[x*3+2])
			}
			dst.Pix[y*96+x] = byte((sum + 4) / 9)
		}
	}
	return dst
}

// Integer-only, 3× supersampled fills. A path starts with x,y, followed
// by quadratic control point / endpoint pairs. Close with a straight edge.
type sticker [288][288]byte

const (
	coal = 17
	milk = 255
)

func (p *sticker) ground(v byte) {
	for i := range p[0] {
		p[0][i] = v
	}
	for y := 1; y < len(p); y++ {
		p[y] = p[0]
	}
}

func (p *sticker) oval(v byte, x, y, rx, ry int) {
	p.path(v, x-rx, y, x-rx, y-ry, x, y-ry, x+rx, y-ry, x+rx, y, x+rx, y+ry, x, y+ry, x-rx, y+ry, x-rx, y)
}

func (p *sticker) path(v byte, x, y int, points ...int) {
	// Rasterize edges into a fixed parity mask, then fill each occupied
	// scanline. No floating point or allocations per curve.
	var edges [288][5]uint64
	lo, hi := len(p), 0
	startX, startY := x*3, y*3
	u, w := startX, startY
	edge := func(a, b int) {
		minY, maxY := max(0, min(w, b)), min(len(p), max(w, b))
		lo, hi = min(lo, minY), max(hi, maxY)
		for j := minY; j < maxY; j++ {
			k := u + (2*(j-w)+1)*(a-u)/(2*(b-w))
			k = min(288, max(0, k))
			edges[j][k/64] ^= 1 << (k % 64)
		}
		u, w = a, b
	}
	for len(points) >= 4 {
		for t := 1; t <= 8; t++ {
			s := 8 - t
			a := s*s*x + 2*s*t*points[0] + t*t*points[2]
			b := s*s*y + 2*s*t*points[1] + t*t*points[3]
			edge((3*a+32)/64, (3*b+32)/64)
		}
		x, y = points[2], points[3]
		points = points[4:]
	}
	edge(startX, startY)
	for j := lo; j < hi; j++ {
		inside := false
		for i := range p[j] {
			if edges[j][i/64]&(1<<(i%64)) != 0 {
				inside = !inside
			}
			if inside {
				p[j][i] = v
			}
		}
	}
}

func (p *sticker) eyes(x, y int) {
	for _, cx := range []int{x, 96 - x} {
		p.oval(coal, cx, y, 5, 6)
		p.oval(milk, cx-1, y-2, 1, 1)
	}
}

func (p *sticker) muzzle(y int) {
	p.path(coal, 41, y, 48, y-3, 55, y, 54, y+5, 48, y+7, 42, y+5, 41, y)
	p.path(coal, 38, y+9, 44, y+12, 48, y+3, 52, y+12, 58, y+9, 54, y+16, 48, y+11, 42, y+16, 38, y+9)
}

func (p *sticker) cat() {
	p.ground(85)
	p.path(milk, 14, 52, 11, 32, 17, 16, 22, 16, 36, 29, 46, 26, 60, 29,
		72, 17, 79, 16, 85, 33, 82, 52, 100, 86, 48, 96, -4, 86, 14, 52)
	p.path(136, 40, 28, 49, 26, 60, 29, 72, 17, 79, 16, 85, 33, 82, 52, 49, 51, 40, 28)
	p.path(coal, 18, 39, 18, 31, 20, 25, 25, 28, 28, 32)
	p.path(coal, 78, 39, 78, 31, 76, 25, 71, 28, 68, 32)
	p.eyes(31, 56)
	p.muzzle(62)
	for _, x := range []int{13, 83} {
		p.oval(coal, x, 63, 10, 2)
		p.oval(coal, x, 70, 8, 2)
	}
}

func (p *sticker) panda() {
	p.ground(170)
	for _, x := range []int{22, 74} {
		p.oval(coal, x, 28, 15, 16)
	}
	p.oval(milk, 48, 56, 42, 35)
	p.path(coal, 17, 58, 20, 36, 36, 40, 48, 46, 34, 61, 19, 73, 17, 58)
	p.path(coal, 79, 58, 76, 36, 60, 40, 48, 46, 62, 61, 77, 73, 79, 58)
	for _, x := range []int{31, 65} {
		p.oval(milk, x, 51, 3, 3)
	}
	p.muzzle(60)
}

func (p *sticker) fox() {
	p.ground(221)
	p.path(coal, 13, 51, 8, 27, 16, 11, 29, 12, 40, 31, 48, 29, 56, 31,
		67, 12, 80, 11, 88, 27, 83, 51, 95, 67, 48, 94, 1, 67, 13, 51)
	p.path(119, 13, 53, 12, 34, 15, 26, 26, 26, 35, 35, 48, 30, 61, 35,
		70, 26, 81, 26, 84, 34, 83, 53, 87, 74, 48, 87, 9, 74, 13, 53)
	p.path(milk, 5, 53, 35, 54, 48, 72, 61, 54, 91, 53, 81, 80, 48, 89, 15, 80, 5, 53)
	for _, x := range []int{31, 65} {
		p.path(coal, x-8, 54, x, 39, x+8, 54, x, 49, x-8, 54)
	}
	p.path(coal, 39, 68, 48, 64, 57, 68, 55, 75, 48, 76, 41, 75, 39, 68)
}

func (p *sticker) penguin() {
	p.ground(204)
	p.oval(coal, 48, 70, 42, 58)
	p.path(milk, 12, 96, 7, 17, 48, 39, 89, 17, 84, 96)
	p.path(102, 12, 81, 48, 92, 84, 81, 84, 97, 84, 97, 12, 97, 12, 97)
	p.eyes(32, 52)
	p.path(coal, 35, 63, 48, 50, 61, 63, 48, 80, 35, 63)
	p.path(187, 40, 62, 48, 56, 56, 62)
}

func (p *sticker) frog() {
	p.ground(68)
	p.oval(187, 48, 66, 45, 37)
	for _, x := range []int{26, 70} {
		p.oval(187, x, 36, 19, 21)
		p.oval(milk, x, 36, 13, 14)
		p.oval(coal, x+2, 37, 7, 8)
	}
	p.oval(238, 48, 94, 36, 19)
	p.path(coal, 23, 58, 48, 69, 73, 58, 48, 79, 23, 58)
	for _, x := range []int{44, 52} {
		p.oval(coal, x, 51, 2, 2)
	}
}

func (p *sticker) bear() {
	p.ground(221)
	for _, x := range []int{21, 75} {
		p.oval(coal, x, 28, 15, 16)
		p.oval(136, x, 28, 8, 8)
	}
	p.oval(coal, 48, 62, 41, 41)
	for _, x := range []int{29, 67} {
		p.oval(milk, x, 49, 4, 5)
	}
	p.oval(milk, 48, 66, 19, 16)
	p.muzzle(58)
}

func (p *sticker) bunny() {
	p.ground(102)
	for _, x := range []int{31, 65} {
		p.oval(milk, x, 31, 12, 29)
		p.oval(153, x, 31, 6, 20)
	}
	p.oval(milk, 48, 65, 39, 27)
	p.eyes(30, 60)
	p.oval(coal, 48, 66, 5, 3)
	p.path(coal, 38, 73, 43, 76, 48, 66, 53, 76, 58, 73, 56, 81, 48, 74, 40, 81, 38, 73)
	for _, x := range []int{24, 72} {
		p.oval(170, x, 70, 7, 4)
	}
}

func (p *sticker) koala() {
	p.ground(51)
	for _, x := range []int{16, 80} {
		p.oval(187, x, 41, 19, 23)
		p.oval(milk, x, 41, 12, 15)
	}
	p.oval(170, 48, 57, 33, 37)
	p.oval(milk, 48, 75, 19, 16)
	p.eyes(30, 50)
	p.oval(coal, 48, 57, 10, 15)
	p.oval(milk, 45, 50, 2, 3)
	p.path(coal, 40, 76, 48, 80, 56, 76, 48, 86, 40, 76)
}
