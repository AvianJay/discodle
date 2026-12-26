// Package display presents a grayscale canvas through the Kindle's own X server.
// It does not grab input, stop the framework or write the framebuffer directly.
package display

import (
	"context"
	"errors"
	"image"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
)

// Kindle's Awesome WM parses the title before mapping the window. Application
// layer, no persistent chrome, portrait. Remain below dialogs and screensavers.
const title = "L:A_N:application_PC:N_ID:org.discodle.app_O:U"

type Event struct {
	// press, then tap, left, right or release; expose, hide, show, close
	Kind string
	X, Y int
}

type Window struct {
	conn      *xgb.Conn
	id        x.Window
	gc        x.Gcontext
	protocols x.Atom
	deleteWin x.Atom
	events    chan Event
	stop      chan struct{}
	once      sync.Once
	hidden    atomic.Bool
	invalid   atomic.Bool
	canvas    canvas
	// Where the emulated pointer went down. Only the event goroutine uses it.
	pressed        bool
	pressX, pressY int
	pressAt        time.Time
	ignore         func() bool
}

// A finger that travels further than this between press and release was a
// drag, not a tap: 5 mm on a 300 ppi panel. Without it the first finger of
// the screenshot gesture would activate whatever it lifted over.
const tapSlop = 60

// Open maps a full-screen window. ignore, if not nil, is asked at the moment
// of each release, from the event goroutine, whether that touch was no tap.
func Open(ignore func() bool) (*Window, error) {
	display := os.Getenv("DISPLAY")
	if display == "" {
		display = ":0"
	}
	conn, err := xgb.NewConnDisplay(display)
	if err != nil {
		return nil, err
	}
	w := &Window{conn: conn, events: make(chan Event, 16), stop: make(chan struct{}), ignore: ignore}
	if err := w.setup(); err != nil {
		conn.Close()
		return nil, err
	}
	go w.listen()
	return w, nil
}

func (w *Window) setup() error {
	c := w.conn
	setup := x.Setup(c)
	if c.DefaultScreen < 0 || c.DefaultScreen >= len(setup.Roots) {
		return errors.New("display: no such X screen")
	}
	s := setup.DefaultScreen(c)
	var err error
	if w.canvas, err = newCanvas(c, setup, s); err != nil {
		return err
	}
	if w.id, err = x.NewWindowId(c); err != nil {
		return err
	}
	if w.gc, err = x.NewGcontextId(c); err != nil {
		return err
	}
	const mask = x.EventMaskExposure | x.EventMaskStructureNotify |
		x.EventMaskVisibilityChange | x.EventMaskButtonPress | x.EventMaskButtonRelease
	if err = x.CreateWindowChecked(c, s.RootDepth, w.id, s.Root, 0, 0,
		s.WidthInPixels, s.HeightInPixels, 0, x.WindowClassInputOutput,
		s.RootVisual, x.CwBackPixel|x.CwEventMask, []uint32{s.WhitePixel, mask}).Check(); err != nil {
		return err
	}
	if err = x.CreateGCChecked(c, w.gc, x.Drawable(w.id), 0, nil).Check(); err != nil {
		return err
	}
	atoms := make(map[string]x.Atom)
	for _, name := range []string{"WM_PROTOCOLS", "WM_DELETE_WINDOW", "_NET_WM_NAME", "UTF8_STRING"} {
		reply, err := x.InternAtom(c, false, uint16(len(name)), name).Reply()
		if err != nil {
			return err
		}
		atoms[name] = reply.Atom
	}
	w.protocols, w.deleteWin = atoms["WM_PROTOCOLS"], atoms["WM_DELETE_WINDOW"]
	prop := func(key, typ x.Atom, bits byte, data []byte) error {
		return x.ChangePropertyChecked(c, x.PropModeReplace, w.id, key, typ,
			bits, uint32(len(data)/(int(bits)/8)), data).Check()
	}
	if err = prop(x.AtomWmClass, x.AtomString, 8, []byte("discodle\x00Discodle\x00")); err != nil {
		return err
	}
	if err = prop(x.AtomWmName, x.AtomString, 8, []byte(title)); err != nil {
		return err
	}
	if err = prop(atoms["_NET_WM_NAME"], atoms["UTF8_STRING"], 8, []byte(title)); err != nil {
		return err
	}
	buf := make([]byte, 4)
	xgb.Put32(buf, uint32(w.deleteWin))
	if err = prop(w.protocols, x.AtomAtom, 32, buf); err != nil {
		return err
	}
	w.invalid.Store(true)
	return x.MapWindowChecked(c, w.id).Check()
}

func (w *Window) Size() (int, int)     { return w.canvas.width, w.canvas.height }
func (w *Window) Events() <-chan Event { return w.events }

// Trim runs on the same goroutine as Draw, not the X event reader. A missing
// previous image makes the next draw a full upload even without an expose.
func (w *Window) Trim() {
	if w.hidden.Load() {
		w.canvas.prev, w.canvas.scratch = nil, nil
	}
}

// Hide and Show unmap and remap the window, the way stock applications leave
// and rejoin the Awesome application layer. The resulting hide and show
// events arrive through Events like any other visibility change. Both are
// safe to call from another goroutine.
func (w *Window) Hide() error { return x.UnmapWindowChecked(w.conn, w.id).Check() }
func (w *Window) Show() error { return x.MapWindowChecked(w.conn, w.id).Check() }

func (w *Window) Close() {
	w.once.Do(func() {
		close(w.stop)
		// Disconnect releases our window, GC and indexed colors together.
		w.conn.Close()
	})
}

func (w *Window) listen() {
	defer close(w.events)
	for {
		raw, _ := w.conn.WaitForEvent()
		ev := w.translate(raw)
		if ev.Kind == "" {
			continue
		}
		select {
		case <-w.stop:
			return
		case w.events <- ev:
		}
		if ev.Kind == "close" {
			return
		}
	}
}

func (w *Window) translate(raw xgb.Event) Event {
	switch e := raw.(type) {
	case nil, x.DestroyNotifyEvent:
		return Event{Kind: "close"}
	case x.ClientMessageEvent:
		if e.Window == w.id && e.Type == w.protocols && e.Format == 32 &&
			len(e.Data.Data32) > 0 && x.Atom(e.Data.Data32[0]) == w.deleteWin {
			return Event{Kind: "close"}
		}
	case x.ButtonPressEvent:
		if e.Detail == x.ButtonIndex1 {
			w.pressed, w.pressX, w.pressY = true, int(e.EventX), int(e.EventY)
			if !w.hidden.Load() {
				w.pressAt = time.Now()
				return Event{Kind: "press", X: w.pressX, Y: w.pressY}
			}
		}
	case x.ButtonReleaseEvent:
		// Kindle X emulates the primary pointer. Don't trigger twice on
		// down/up, or activate a target if the release landed off-screen.
		px, py := int(e.EventX), int(e.EventY)
		if e.Detail != x.ButtonIndex1 {
			break
		}
		// A release whose press went elsewhere still counts, as before.
		dx, dy := px-w.pressX, py-w.pressY
		moved := w.pressed && dx*dx+dy*dy > tapSlop*tapSlop
		w.pressed = false
		if (w.ignore == nil || !w.ignore()) && !w.hidden.Load() && px >= 0 && py >= 0 &&
			px < w.canvas.width && py < w.canvas.height {
			if !moved {
				return Event{Kind: "tap", X: px, Y: py}
			}
			// A deliberate horizontal swipe, with both ends on screen. No
			// motion events, additional panel reads or animation are needed.
			travel := max(dx, -dx)
			if travel >= max(2*tapSlop, w.canvas.width/6) && travel >= 2*max(dy, -dy) &&
				w.pressX >= 0 && w.pressX < w.canvas.width && w.pressY >= 0 && w.pressY < w.canvas.height &&
				time.Since(w.pressAt) < 1500*time.Millisecond {
				kind := "left"
				if dx > 0 {
					kind = "right"
				}
				return Event{Kind: kind, X: px, Y: py}
			}
		}
		return Event{Kind: "release", X: px, Y: py}
	case x.ExposeEvent:
		if e.Count == 0 && !w.hidden.Load() {
			w.invalid.Store(true)
			return Event{Kind: "expose"}
		}
	case x.UnmapNotifyEvent:
		return w.visibility(true)
	case x.MapNotifyEvent:
		return w.visibility(false)
	case x.VisibilityNotifyEvent:
		return w.visibility(e.State == x.VisibilityFullyObscured)
	}
	return Event{}
}

func (w *Window) visibility(hidden bool) Event {
	if w.hidden.Swap(hidden) == hidden {
		return Event{}
	}
	w.pressAt = time.Time{} // A drag must not bridge a hide or a sleep.
	w.invalid.Store(true)
	if hidden {
		return Event{Kind: "hide"}
	}
	return Event{Kind: "show"}
}

// Draw runs on the UI goroutine. Exposes invalidate the old pixels without
// requesting an E-Ink flash. Only an explicit full draw asks for a clean panel.
func (w *Window) Draw(img *image.Gray, full bool) error {
	if w.hidden.Load() {
		return nil
	}
	var pending []x.PutImageCookie
	err := w.canvas.draw(img, w.invalid.Swap(false) || full, func(r image.Rectangle, buf []byte) {
		pending = append(pending, x.PutImageChecked(w.conn, x.ImageFormatZPixmap,
			x.Drawable(w.id), w.gc, uint16(r.Dx()), uint16(r.Dy()),
			int16(r.Min.X), int16(r.Min.Y), 0, w.canvas.depth, buf))
	})
	if err != nil {
		w.invalid.Store(true)
		return err
	}
	if len(pending) == 0 {
		return nil
	}
	// Flush once for all stripes, not one round trip per PutImage request.
	w.conn.Sync()
	for _, cookie := range pending {
		if err := cookie.Check(); err != nil {
			w.invalid.Store(true)
			return err
		}
	}
	if full && !w.hidden.Load() {
		cleanPanel()
	}
	return nil
}

func cleanPanel() {
	const eips = "/usr/sbin/eips"
	if _, err := os.Stat(eips); err != nil {
		return
	}
	// Best effort only; X rendering still works on firmware without eips.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, eips, "-f")
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	_ = cmd.Run()
}
