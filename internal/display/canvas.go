package display

import (
	"bytes"
	"errors"
	"image"
	"math/bits"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
)

// Keep one byte per previous pixel, not a full second X-native surface.
type canvas struct {
	width, height int
	depth         byte
	bpp, pad      int // bytes per pixel, bytes of row alignment
	limit         int // maximum bytes per upload, even after trimming
	lut           [256]uint32
	prev, scratch []byte
}

func newCanvas(conn *xgb.Conn, info *x.SetupInfo, screen *x.ScreenInfo) (canvas, error) {
	c := canvas{
		width:  int(screen.WidthInPixels),
		height: int(screen.HeightInPixels),
		depth:  screen.RootDepth,
	}
	// X11 advertises request sizes in units of four bytes. PutImage has
	// a 24-byte header. Bound scratch space even when the server allows more.
	limit := min(128*1024, int(info.MaximumRequestLength)*4-24)
	for _, f := range info.PixmapFormats {
		if f.Depth == c.depth && f.BitsPerPixel%8 == 0 && f.ScanlinePad%8 == 0 {
			c.bpp = int(f.BitsPerPixel / 8)
			c.pad = int(f.ScanlinePad / 8)
			break
		}
	}
	if c.width == 0 || c.height == 0 || c.width > 4096 || c.height > 4096 ||
		c.bpp < 1 || c.bpp > 4 || (c.pad != 1 && c.pad != 2 && c.pad != 4) || limit < 4 {
		return c, errors.New("display: unsupported X screen or pixel format")
	}
	c.limit = limit
	for _, d := range screen.AllowedDepths {
		for _, v := range d.Visuals {
			if v.VisualId == screen.RootVisual {
				if v.Class == x.VisualClassTrueColor {
					c.trueColor(v, info.ImageByteOrder == x.ImageOrderMSBFirst)
				} else if c.bpp == 1 {
					c.indexed(conn, screen)
				} else {
					return c, errors.New("display: unsupported X visual")
				}
				return c, nil
			}
		}
	}
	return c, errors.New("display: no root visual")
}

func (c *canvas) trueColor(v x.VisualInfo, msb bool) {
	// Store pixels in wire order, least significant byte first. Respect
	// arbitrary channel masks (e.g. RGB565), not just 24-in-32 XRGB.
	for i := range c.lut {
		var p uint32
		for _, mask := range [...]uint32{v.RedMask, v.GreenMask, v.BlueMask} {
			shift := bits.TrailingZeros32(mask)
			p |= ((uint32(i)*(mask>>shift) + 127) / 255) << shift
		}
		if c.depth == 32 {
			p |= ^(v.RedMask | v.GreenMask | v.BlueMask)
		}
		if msb {
			p = bits.ReverseBytes32(p) >> (32 - 8*c.bpp)
		}
		c.lut[i] = p
	}
}

func (c *canvas) indexed(conn *xgb.Conn, s *x.ScreenInfo) {
	// An 8-bit pixel can be a palette index, not raw luminance. Ask for
	// 16 read-only grays; fall back to black/white if the map is full.
	var palette [16]uint32
	for i := range palette {
		level := uint16(i * 0x1111)
		reply, err := x.AllocColor(conn, s.DefaultColormap, level, level, level).Reply()
		if err == nil {
			palette[i] = reply.Pixel
		} else if i >= 8 {
			palette[i] = s.WhitePixel
		} else {
			palette[i] = s.BlackPixel
		}
	}
	for i := range c.lut {
		c.lut[i] = palette[(i+8)/17]
	}
}

type upload func(image.Rectangle, []byte)

func (c *canvas) draw(img *image.Gray, full bool, send upload) error {
	if img == nil || img.Rect.Dx() != c.width || img.Rect.Dy() != c.height {
		return errors.New("display: canvas does not match screen")
	}
	if c.prev == nil {
		c.prev = make([]byte, c.width*c.height)
		full = true
	}
	if c.scratch == nil {
		c.scratch = make([]byte, c.limit)
	}
	if full {
		c.stripes(img, image.Rect(0, 0, c.width, c.height), send)
		return nil
	}
	// Split distant changes (e.g. header and footer) into separate bands.
	// Bridge small gaps between text rows so one paragraph stays one upload.
	var band image.Rectangle
	for y := 0; y < c.height; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+c.width]
		old := c.prev[y*c.width : (y+1)*c.width]
		if bytes.Equal(row, old) {
			continue
		}
		if !band.Empty() && y-band.Max.Y > 8 {
			c.stripes(img, band, send)
			band = image.Rectangle{}
		}
		left, right := 0, c.width
		for row[left] == old[left] {
			left++
		}
		for row[right-1] == old[right-1] {
			right--
		}
		band = band.Union(image.Rect(left, y, right, y+1))
	}
	if !band.Empty() {
		c.stripes(img, band, send)
	}
	return nil
}

// XGB copies each request immediately; reuse scratch for the next stripe.
func (c *canvas) stripes(img *image.Gray, r image.Rectangle, send upload) {
	for left := r.Min.X; left < r.Max.X; {
		width := min(r.Max.X-left, len(c.scratch)/c.bpp)
		stride := (width*c.bpp + c.pad - 1) & -c.pad
		for top := r.Min.Y; top < r.Max.Y; {
			height := min(r.Max.Y-top, len(c.scratch)/stride)
			for y := 0; y < height; y++ {
				i := (top+y)*img.Stride + left
				row := img.Pix[i : i+width]
				copy(c.prev[(top+y)*c.width+left:], row)
				dest := c.scratch[y*stride : (y+1)*stride]
				for _, gray := range row {
					p := c.lut[gray]
					switch c.bpp {
					case 4:
						dest[3] = byte(p >> 24)
						fallthrough
					case 3:
						dest[2] = byte(p >> 16)
						fallthrough
					case 2:
						dest[1] = byte(p >> 8)
						fallthrough
					case 1:
						dest[0] = byte(p)
					}
					dest = dest[c.bpp:]
				}
				clear(dest) // row padding
			}
			send(image.Rect(left, top, left+width, top+height), c.scratch[:height*stride])
			top += height
		}
		left += width
	}
}
