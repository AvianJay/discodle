package display

import (
	"bytes"
	"image"
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
)

// On an isolated Linux X server, e.g.:
// DISCODLE_X11_TEST=1 xvfb-run -a -s '-screen 0 1072x1448x24' go test -count=1 ./internal/display
func TestLiveX11(t *testing.T) {
	if os.Getenv("DISCODLE_X11_TEST") != "1" {
		t.Skip("set DISCODLE_X11_TEST=1 on a disposable X display")
	}
	w, err := Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	wait := func(kind string) Event {
		t.Helper()
		timeout := time.After(5 * time.Second)
		for {
			select {
			case e, ok := <-w.Events():
				if !ok {
					t.Fatalf("event channel closed before %s", kind)
				}
				if e.Kind == kind {
					return e
				}
			case <-timeout:
				t.Fatalf("no %s event", kind)
			}
		}
	}
	wait("expose")
	prop, err := x.GetProperty(w.conn, false, w.id, x.AtomWmName, x.AtomString, 0, 256).Reply()
	if err != nil || string(prop.Value) != title {
		t.Fatalf("WM_NAME mismatch: %v", err)
	}
	width, height := w.Size()
	img := image.NewGray(image.Rect(0, 0, width, height))
	if err := w.Draw(img, false); err != nil {
		t.Fatal(err)
	}
	// Delta is exactly one scanline, deliberately unaligned in width and X.
	copy(img.Pix[height/2*width+1:], []byte{255, 128, 255})
	if err := w.Draw(img, false); err != nil {
		t.Fatal(err)
	}
	reply, err := x.GetImage(w.conn, x.ImageFormatZPixmap, x.Drawable(w.id),
		0, int16(height/2), 5, 1, ^uint32(0)).Reply()
	if err != nil {
		t.Fatal(err)
	}
	for i, level := range []byte{0, 255, 128, 255, 0} {
		p := w.canvas.lut[level]
		for b := 0; b < w.canvas.bpp; b++ {
			if got := reply.Data[i*w.canvas.bpp+b]; got != byte(p>>(8*b)) {
				t.Fatalf("X pixel %d byte %d: got %x, want %x", i, b, got, byte(p>>(8*b)))
			}
		}
	}
	// Stepping aside for the Kindle browser and coming back.
	if err := w.Hide(); err != nil {
		t.Fatal(err)
	}
	wait("hide")
	w.Trim()
	if err := w.Show(); err != nil {
		t.Fatal(err)
	}
	wait("show")
	if err := w.Draw(img, false); err != nil {
		t.Fatal(err)
	}
	again, err := x.GetImage(w.conn, x.ImageFormatZPixmap, x.Drawable(w.id),
		0, int16(height/2), 5, 1, ^uint32(0)).Reply()
	if err != nil || !bytes.Equal(again.Data[:5*w.canvas.bpp], reply.Data[:5*w.canvas.bpp]) {
		t.Fatal("changed pixels after remapping the trimmed window")
	}
	send := func(mask uint32, raw xgb.Event) {
		t.Helper()
		if err := x.SendEventChecked(w.conn, false, w.id, mask, string(raw.Bytes())).Check(); err != nil {
			t.Fatal(err)
		}
	}
	send(x.EventMaskButtonRelease, x.ButtonReleaseEvent{Event: w.id, Detail: 1, EventX: 25, EventY: 40})
	if ev := wait("tap"); ev.X != 25 || ev.Y != 40 {
		t.Fatalf("wrong X tap: %v", ev)
	}
	if width >= 480 && height >= 500 {
		send(x.EventMaskButtonPress, x.ButtonPressEvent{Event: w.id, Detail: 1, EventX: int16(width - 80), EventY: 330})
		wait("press")
		send(x.EventMaskButtonRelease, x.ButtonReleaseEvent{Event: w.id, Detail: 1, EventX: 110, EventY: 345})
		wait("left")
	}
	send(0, x.ClientMessageEvent{Window: w.id, Type: w.protocols, Format: 32,
		Data: x.ClientMessageDataUnionData32New([]uint32{uint32(w.deleteWin), 0, 0, 0, 0})})
	wait("close")
}
