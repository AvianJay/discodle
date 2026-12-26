package display

import (
	"bytes"
	"image"
	"image/color"
	"slices"
	"testing"
	"time"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
)

func TestDirtyBands(t *testing.T) {
	// Non-zero origin and extra stride, as in a sub-image.
	img := image.NewGray(image.Rect(0, 0, 80, 60)).SubImage(image.Rect(3, 5, 53, 55)).(*image.Gray)
	c := canvas{width: 50, height: 50, bpp: 1, pad: 4, scratch: make([]byte, 4096)}
	for i := range c.lut {
		c.lut[i] = uint32(i)
	}
	check := func(full bool, want ...image.Rectangle) {
		t.Helper()
		var got []image.Rectangle
		err := c.draw(img, full, func(rect image.Rectangle, data []byte) {
			got = append(got, rect)
			stride := (rect.Dx() + 3) &^ 3
			for y := 0; y < rect.Dy(); y++ {
				src := (y+rect.Min.Y)*img.Stride + rect.Min.X
				dst := data[y*stride : (y+1)*stride]
				if !bytes.Equal(img.Pix[src:src+rect.Dx()], dst[:rect.Dx()]) ||
					!bytes.Equal(dst[rect.Dx():], make([]byte, stride-rect.Dx())) {
					t.Fatal("incorrect 8-bit pixels or padding")
				}
			}
		})
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %v, err %v; want %v", got, err, want)
		}
	}
	screen := image.Rect(0, 0, 50, 50)
	check(false, screen)
	check(false)
	img.SetGray(3, 5, color.Gray{Y: 83})
	img.SetGray(5, 9, color.Gray{Y: 32})
	img.SetGray(52, 54, color.Gray{Y: 255})
	check(false, image.Rect(0, 0, 3, 5), image.Rect(49, 49, 50, 50))
	check(false)
	check(true, screen)
	if c.draw(image.NewGray(image.Rect(0, 0, 1, 1)), false, nil) == nil {
		t.Fatal("wrong-size image accepted")
	}
}

func TestSwipeEvents(t *testing.T) {
	paired := false
	w := Window{canvas: canvas{width: 1072, height: 1448}, ignore: func() bool { return paired }}
	press := func(x0, y0 int16) {
		t.Helper()
		if e := w.translate(x.ButtonPressEvent{Detail: 1, EventX: x0, EventY: y0}); e.Kind != "press" {
			t.Fatal("missing press")
		}
	}
	lift := func(x1, y1 int16, want string) {
		t.Helper()
		e := w.translate(x.ButtonReleaseEvent{Detail: 1, EventX: x1, EventY: y1})
		if e.Kind != want || w.pressed {
			t.Fatalf("lifted over %d,%d: got %q, want %q", x1, y1, e.Kind, want)
		}
	}
	press(710, 600)
	lift(130, 688, "left")
	press(150, 740)
	lift(820, 658, "right")
	press(310, 600)
	lift(450, 600, "release") // small movement, but too much for a tap
	press(700, 600)
	lift(300, 900, "release") // diagonal
	press(800, 600)
	lift(-1, 580, "release")
	press(-1, 600)
	lift(800, 600, "release")
	press(200, 500)
	w.pressAt = time.Now().Add(-2 * time.Second)
	lift(660, 500, "release")
	press(200, 500)
	w.visibility(true)
	w.visibility(false)
	lift(660, 500, "release")
	paired = true
	press(720, 500)
	lift(220, 500, "release")
	press(500, 300)
	lift(512, 1100, "release")
	paired = false
	press(722, 401)
	lift(718, 402, "tap")
}

func TestWirePixels(t *testing.T) {
	rgb565 := x.VisualInfo{RedMask: 0xf800, GreenMask: 0x07e0, BlueMask: 0x001f}
	rgb888 := x.VisualInfo{RedMask: 0xff0000, GreenMask: 0xff00, BlueMask: 0xff}
	for _, tc := range []struct {
		depth  byte
		bpp    int
		msb    bool
		visual x.VisualInfo
		want   []byte
	}{
		{16, 2, false, rgb565, []byte{0x10, 0x84, 0, 0}},
		{16, 2, true, rgb565, []byte{0x84, 0x10, 0, 0}},
		{24, 3, false, rgb888, []byte{128, 128, 128, 0}},
		{24, 4, false, rgb888, []byte{128, 128, 128, 0}},
		{24, 4, true, rgb888, []byte{0, 128, 128, 128}},
		{32, 4, false, rgb888, []byte{128, 128, 128, 255}},
	} {
		c := canvas{width: 1, height: 1, bpp: tc.bpp, depth: tc.depth, pad: 4, scratch: make([]byte, 4)}
		c.trueColor(tc.visual, tc.msb)
		img := image.NewGray(image.Rect(0, 0, 1, 1))
		img.Pix[0] = 128
		err := c.draw(img, false, func(_ image.Rectangle, data []byte) {
			if !bytes.Equal(data, tc.want) {
				t.Errorf("depth %d bpp %d MSB %v: got %x want %x", tc.depth, tc.bpp, tc.msb, data, tc.want)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestMaxRequestSize(t *testing.T) {
	const width, height = 1072, 1448
	screen := &x.ScreenInfo{WidthInPixels: width, HeightInPixels: height, RootDepth: 24,
		AllowedDepths: []x.DepthInfo{{Visuals: []x.VisualInfo{{Class: x.VisualClassTrueColor}}}}}
	for _, maxWords := range []uint16{64, 4096, 65535} {
		info := &x.SetupInfo{MaximumRequestLength: maxWords,
			PixmapFormats: []x.Format{{Depth: 24, BitsPerPixel: 32, ScanlinePad: 32}}}
		c, err := newCanvas(nil, info, screen)
		if err != nil {
			t.Fatal(err)
		}
		sent := 0
		img := image.NewGray(image.Rect(0, 0, width, height))
		err = c.draw(img, true, func(r image.Rectangle, buf []byte) {
			if len(buf)+24 > int(maxWords)*4 || len(buf) != r.Dx()*r.Dy()*4 || !r.In(img.Rect) {
				t.Fatalf("invalid request: %v, %d bytes", r, len(buf))
			}
			sent += r.Dx() * r.Dy()
		})
		if err != nil || sent != width*height {
			t.Fatalf("sent %d pixels, err %v", sent, err)
		}
	}
}

func TestTrimCanvas(t *testing.T) {
	const width, height = 55, 43
	screen := &x.ScreenInfo{WidthInPixels: width, HeightInPixels: height, RootDepth: 24,
		AllowedDepths: []x.DepthInfo{{Visuals: []x.VisualInfo{{Class: x.VisualClassTrueColor}}}}}
	info := &x.SetupInfo{MaximumRequestLength: 64,
		PixmapFormats: []x.Format{{Depth: 24, BitsPerPixel: 32, ScanlinePad: 32}}}
	c, err := newCanvas(nil, info, screen)
	if err != nil {
		t.Fatal(err)
	}
	w := &Window{canvas: c}
	img := image.NewGray(image.Rect(0, 0, width, height))
	draw := func(want int) {
		t.Helper()
		sent := 0
		err := w.canvas.draw(img, false, func(r image.Rectangle, b []byte) {
			if len(b)+24 > 4*int(info.MaximumRequestLength) {
				t.Fatal("forgot server request limit")
			}
			sent += r.Dx() * r.Dy()
		})
		if err != nil || sent != want {
			t.Fatalf("uploaded %d pixels, want %d; error %v", sent, want, err)
		}
	}
	draw(width * height)
	w.Trim()
	draw(0) // Not covered.
	for range 3 {
		w.visibility(true)
		w.Trim()
		if w.canvas.prev != nil || w.canvas.scratch != nil {
			t.Fatal("retained display surfaces while hidden")
		}
		w.visibility(false)
		draw(width * height)
		draw(0)
	}
}

func TestEvents(t *testing.T) {
	w := Window{id: 1, protocols: 2, deleteWin: 3, canvas: canvas{width: 50, height: 50}}
	check := func(raw xgb.Event, want string) {
		t.Helper()
		got := w.translate(raw)
		if got.Kind != want {
			t.Fatalf("%T => %v, want %q", raw, got, want)
		}
	}
	tap := x.ButtonReleaseEvent{Detail: 1, EventX: 23, EventY: 45}
	check(x.MapNotifyEvent{}, "")
	check(x.ExposeEvent{Count: 2}, "")
	check(x.ExposeEvent{}, "expose")
	if !w.invalid.Load() {
		t.Fatal("expose did not invalidate display")
	}
	check(x.ButtonPressEvent{Detail: 1}, "press")
	check(x.ButtonReleaseEvent{Detail: 1, EventX: -1}, "release")
	check(x.ButtonReleaseEvent{Detail: 3}, "")
	check(x.VisibilityNotifyEvent{State: x.VisibilityFullyObscured}, "hide")
	check(x.ButtonPressEvent{Detail: 1}, "")
	check(tap, "release")
	check(x.UnmapNotifyEvent{}, "")
	check(x.MapNotifyEvent{}, "show")
	if got := w.translate(tap); got != (Event{Kind: "tap", X: 23, Y: 45}) {
		t.Fatalf("wrong tap: %v", got)
	}
	check(x.ClientMessageEvent{Window: 1, Format: 32, Type: 2,
		Data: x.ClientMessageDataUnionData32New([]uint32{3, 0, 0, 0, 0})}, "close")
	check(x.DestroyNotifyEvent{}, "close")
	check(nil, "close")
	// A swipe is not a tap where the finger lifts. The second swipe of the
	// screenshot gesture must not inherit the first one's press either.
	w = Window{id: 1, canvas: canvas{width: 1072, height: 1448}}
	for _, tc := range []struct {
		x0, y0, x1, y1 int16
		want           string
	}{
		{300, 600, 300, 600, "tap"},
		{300, 600, 330, 640, "tap"},
		{300, 600, 292, 1204, "release"},
		{300, 600, 361, 600, "release"},
		{500, 500, 500, 500, "tap"},
	} {
		if got := w.translate(x.ButtonPressEvent{Detail: 1, EventX: tc.x0, EventY: tc.y0}); got != (Event{Kind: "press", X: int(tc.x0), Y: int(tc.y0)}) {
			t.Fatalf("wrong press: %v", got)
		}
		check(x.ButtonReleaseEvent{Detail: 1, EventX: tc.x1, EventY: tc.y1}, tc.want)
	}
	check(x.ButtonPressEvent{Detail: 3, EventX: 900, EventY: 900}, "")
	check(x.ButtonReleaseEvent{Detail: 1, EventX: 20, EventY: 20}, "tap")
	// Two fingers that only brush the panel look like a tap to X.
	two := true
	w.ignore = func() bool { return two }
	check(x.ButtonPressEvent{Detail: 1, EventX: 335, EventY: 500}, "press")
	check(x.ButtonReleaseEvent{Detail: 1, EventX: 335, EventY: 500}, "release")
	two = false
	check(x.ButtonPressEvent{Detail: 1, EventX: 74, EventY: 81}, "press")
	check(x.ButtonReleaseEvent{Detail: 1, EventX: 74, EventY: 81}, "tap")
}
