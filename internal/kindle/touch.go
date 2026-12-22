package kindle

import (
	"sync/atomic"
	"time"
)

// A double two-finger swipe down is the screenshot gesture. X delivers only
// one emulated pointer, so the contacts are read from the touch panel's own
// event device (multitouch protocol B). The device is opened read-only and
// never grabbed: the Kindle's window system keeps receiving every touch, and
// nothing is written back.
//
// A PW4 reports at most two contacts even though its driver advertises 16
// slots, so a third finger cannot be told apart and is not required.

// Touch delivers one value per completed gesture. Nil where there is no
// readable multitouch panel.
type Touch struct {
	swipes chan struct{}
	finder swipeFinder  // only the reading goroutine uses it
	paired atomic.Int64 // when a two-finger touch last reported; 0 after any other
	stop   func()
}

func newTouch(finder swipeFinder, stop func()) *Touch {
	return &Touch{swipes: make(chan struct{}, 1), finder: finder, stop: stop}
}

// take handles one event of the panel, in order.
func (t *Touch) take(e touchEvent) {
	if t.finder.feed(e) {
		select {
		case t.swipes <- struct{}{}:
		default: // One is already waiting for the event loop.
		}
	}
	if e.kind == evSyn {
		at := int64(0)
		if t.finder.pair && e.at-t.finder.began <= swipeLimit {
			at = int64(time.Since(epoch))
		}
		t.paired.Store(at)
	}
}

// Paired reports whether the touch that is ending began as two fingers
// together. X makes a pointer out of the first finger alone, so two fingers
// that only brush the panel would otherwise tap whatever is under one of
// them. The time limit keeps a stale answer from ever swallowing later taps.
func (t *Touch) Paired() bool {
	if t == nil {
		return false
	}
	at := t.paired.Load()
	return at != 0 && time.Since(epoch)-time.Duration(at) < 2*time.Second
}

var epoch = time.Now().Add(-time.Second) // monotonic, and never zero

func (t *Touch) Swipes() <-chan struct{} {
	if t == nil {
		return nil
	}
	return t.swipes
}

func (t *Touch) Close() {
	if t != nil && t.stop != nil {
		t.stop()
	}
}

const (
	evSyn, evAbs               = 0, 3
	synDropped                 = 3
	absSlot, absX, absY, absID = 0x2f, 0x35, 0x36, 0x39
	maxSlots                   = 16

	// Recorded on a PW4: swipes of 190 to 470 ms, a quarter second apart,
	// both fingers landing in the same report.
	swipeLimit = 1500 * time.Millisecond // one swipe, first touch to last lift
	swipeGap   = 1500 * time.Millisecond // between the two swipes
	swipeBrush = 60 * time.Millisecond   // two fingers bouncing before a swipe
	// Fast typing overlaps two fingers as well, but not this closely.
	pairLanding = 50 * time.Millisecond
)

type touchEvent struct {
	at         time.Duration // kernel timestamp; only differences matter
	kind, code uint16
	value      int32
}

type contact struct {
	down, fresh, used bool
	x, y, x0, y0      int32
}

// swipeFinder follows the contacts of one panel. It is fed from a single
// goroutine and keeps no history beyond the previous swipe's end time.
type swipeFinder struct {
	travel int32 // least downward movement of every finger
	slot   int
	slots  [maxSlots]contact
	lost   bool // inside a report the kernel could not deliver in full

	active bool
	began  time.Duration
	peak   int
	pair   bool          // two fingers landed together
	first  time.Duration // when the first of two swipes ended
	armed  bool
}

// feed returns true when the second of two swipes ends.
func (f *swipeFinder) feed(e touchEvent) bool {
	switch {
	case e.kind == evSyn && e.code == synDropped:
		// The kernel overran its buffer, so a lift may be missing. Forget the
		// contacts but not where the slots stand, and start with the next one.
		for i := range f.slots {
			c := &f.slots[i]
			c.down, c.fresh, c.used = false, false, false
		}
		f.lost, f.active, f.pair, f.armed = true, false, false, false
	case f.lost:
		f.lost = e.kind != evSyn
	case e.kind == evAbs && e.code == absSlot:
		// An out-of-range slot must not move the cursor onto a real one.
		f.slot = int(e.value)
	case e.kind == evAbs && f.slot >= 0 && f.slot < maxSlots:
		c := &f.slots[f.slot]
		switch e.code {
		case absID:
			c.down = e.value >= 0
			c.fresh = c.fresh || c.down
		case absX:
			c.x = e.value
		case absY:
			c.y = e.value
		}
	case e.kind == evSyn && e.code == 0:
		return f.frame(e.at)
	}
	return false
}

// frame closes one report. The kernel sends only axes that changed, so a
// finger's start is wherever its slot stands at the end of its first report.
func (f *swipeFinder) frame(at time.Duration) bool {
	down := 0
	for i := range f.slots {
		if f.slots[i].down {
			down++
		}
	}
	if down > 0 && !f.active {
		f.active, f.began, f.peak, f.pair = true, at, 0, false
		for i := range f.slots {
			f.slots[i].used = false
		}
	}
	for i := range f.slots {
		c := &f.slots[i]
		if c.fresh {
			if !c.used {
				c.x0, c.y0 = c.x, c.y
			}
			c.fresh, c.used = false, true
		}
	}
	f.peak = max(f.peak, down)
	if down > 1 && at-f.began <= pairLanding {
		f.pair = true
	}
	if down > 0 || !f.active {
		return false
	}
	f.active = false
	if !f.swipe(at) {
		// A tap or a scroll in between starts over. A brush does not.
		if !f.pair || at-f.began > swipeBrush {
			f.armed = false
		}
		return false
	}
	if f.armed && f.began-f.first <= swipeGap {
		f.armed = false
		return true
	}
	f.armed, f.first = true, at
	return false
}

func (f *swipeFinder) swipe(at time.Duration) bool {
	if f.peak < 2 || at-f.began > swipeLimit {
		return false
	}
	fingers := 0
	for i := range f.slots {
		c := &f.slots[i]
		if !c.used {
			continue
		}
		dx, dy := c.x-c.x0, c.y-c.y0
		if dx < 0 {
			dx = -dx
		}
		if dy < f.travel || dx*2 > dy {
			return false
		}
		fingers++
	}
	return fingers >= 2
}
