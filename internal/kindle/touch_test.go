package kindle

import (
	"testing"
	"time"
)

// Synthetic reports shaped like the ones a PW4 produced for real swipes:
// two slots, about 500 rows in 300 ms, the second finger landing a frame late.
type panel struct {
	t   *Touch
	f   *swipeFinder
	now time.Duration
	hit int
}

func newPanel() *panel {
	t := newTouch(swipeFinder{travel: 217}, nil)
	return &panel{t: t, f: &t.finder, now: time.Hour}
}

func (p *panel) send(kind, code uint16, value int32) {
	p.t.take(touchEvent{at: p.now, kind: kind, code: code, value: value})
	select {
	case <-p.t.Swipes():
		p.hit++
	default:
	}
}

func (p *panel) frame(step time.Duration) {
	p.send(evSyn, 0, 0)
	p.now += step
}

// swipe moves every finger from its start by (dx, dy) over the duration.
func (p *panel) swipe(starts [][2]int32, dx, dy int32, d time.Duration) {
	const steps = 10
	for s := 0; s <= steps; s++ {
		for i, at := range starts {
			p.send(evAbs, absSlot, int32(i))
			if s == 0 {
				p.send(evAbs, absID, int32(40+i))
			}
			p.send(evAbs, absX, at[0]+dx*int32(s)/steps)
			p.send(evAbs, absY, at[1]+dy*int32(s)/steps)
		}
		p.frame(d / steps)
	}
	for i := range starts {
		p.send(evAbs, absSlot, int32(i))
		p.send(evAbs, absID, -1)
	}
	p.frame(0)
}

func (p *panel) wait(d time.Duration) { p.now += d }

var two = [][2]int32{{301, 612}, {872, 439}}

func TestDoubleSwipe(t *testing.T) {
	p := newPanel()
	p.swipe(two, -8, 560, 280*time.Millisecond)
	if p.hit != 0 || !p.f.armed {
		t.Fatal("one swipe is not the gesture")
	}
	p.wait(400 * time.Millisecond)
	p.swipe(two, 50, 500, 300*time.Millisecond)
	if p.hit != 1 || p.f.armed {
		t.Fatal("second swipe did not complete the gesture once")
	}
	// A third swipe starts a new pair. It does not fire with the second.
	p.wait(300 * time.Millisecond)
	p.swipe(two, 0, 500, 300*time.Millisecond)
	if p.hit != 1 {
		t.Fatal("three swipes counted as two gestures")
	}
	p.wait(300 * time.Millisecond)
	p.swipe(two, 0, 500, 300*time.Millisecond)
	if p.hit != 2 {
		t.Fatal("a later pair was lost")
	}
}

func TestSwipeRejections(t *testing.T) {
	for name, second := range map[string]func(p *panel){
		"too late":   func(p *panel) { p.wait(swipeGap + time.Millisecond); p.swipe(two, 0, 500, 300*time.Millisecond) },
		"one finger": func(p *panel) { p.swipe(two[:1], 0, 600, 300*time.Millisecond) },
		"upward":     func(p *panel) { p.swipe([][2]int32{{300, 1200}, {800, 1100}}, 0, -500, 300*time.Millisecond) },
		"sideways":   func(p *panel) { p.swipe(two, 400, 500, 300*time.Millisecond) },
		"too short":  func(p *panel) { p.swipe(two, 0, 216, 300*time.Millisecond) },
		"too slow":   func(p *panel) { p.swipe(two, 0, 500, swipeLimit+time.Millisecond) },
		"pinch":      func(p *panel) { p.swipe(two, 0, 0, 200*time.Millisecond) },
		"tap between": func(p *panel) {
			p.swipe(two[:1], 0, 0, 80*time.Millisecond)
			p.swipe(two, 0, 500, 300*time.Millisecond)
		},
		"two-finger tap": func(p *panel) {
			p.swipe([][2]int32{{300, 600}, {800, 1100}}, 0, 0, swipeBrush+10*time.Millisecond)
			p.swipe(two, 0, 500, 300*time.Millisecond)
		},
	} {
		p := newPanel()
		p.swipe(two, 0, 500, 300*time.Millisecond)
		p.wait(300 * time.Millisecond)
		second(p)
		if p.hit != 0 {
			t.Fatal("accepted: " + name)
		}
	}
}

func TestSwipeStartsWhereTheSlotStands(t *testing.T) {
	p := newPanel()
	// The kernel omits an axis that did not change since the slot's last
	// contact. Both fingers land where the previous two lifted.
	p.swipe(two, 0, 500, 300*time.Millisecond)
	p.wait(200 * time.Millisecond)
	for i := range two {
		p.send(evAbs, absSlot, int32(i))
		p.send(evAbs, absID, int32(60+i))
	}
	p.frame(20 * time.Millisecond)
	for i, at := range two {
		p.send(evAbs, absSlot, int32(i))
		p.send(evAbs, absY, at[1]+500+400)
	}
	p.frame(200 * time.Millisecond)
	for i := range two {
		p.send(evAbs, absSlot, int32(i))
		p.send(evAbs, absID, -1)
	}
	p.frame(0)
	if p.hit != 1 {
		t.Fatal("start position not taken from the slot's own state")
	}
	// A slot number from a damaged report must not index past the table.
	p.send(evAbs, absSlot, 99)
	p.send(evAbs, absID, 5)
	p.send(evAbs, absSlot, -3)
	p.send(evAbs, absY, 5)
	p.frame(0)
	var nobody *Touch
	if nobody.Swipes() != nil || nobody.Paired() {
		t.Fatal("a missing panel must never fire")
	}
	nobody.Close()
}

// Positions and times of a person's touches on a PW4, 2026-12-22. The first
// attempt began with both fingers bouncing off the panel for 24 ms, which X
// reported as a tap and which opened the message under the first finger.
func TestRecordedTouches(t *testing.T) {
	p := newPanel()
	brush := func() { p.swipe([][2]int32{{335, 500}, {652, 379}}, 0, 0, 24*time.Millisecond) }
	first := func() { p.swipe([][2]int32{{293, 720}, {701, 658}}, 27, 358, 191*time.Millisecond) }
	second := func() { p.swipe([][2]int32{{321, 586}, {727, 508}}, 12, 526, 208*time.Millisecond) }
	brush()
	if !p.t.Paired() {
		t.Fatal("two fingers landing together would tap")
	}
	p.wait(180 * time.Millisecond)
	p.swipe([][2]int32{{369, 454}, {680, 343}}, 46, 532, 205*time.Millisecond)
	if p.hit != 0 || !p.t.Paired() {
		t.Fatal("a brush counted as a swipe")
	}
	// One finger, before and after: always a tap or nothing, never held back.
	for _, at := range [][2]int32{{60, 143}, {74, 81}} {
		p.wait(900 * time.Millisecond)
		p.swipe([][2]int32{at}, 0, 0, 23*time.Millisecond)
		if p.t.Paired() {
			t.Fatal("a single tap was held back")
		}
	}
	p.wait(1180 * time.Millisecond)
	first()
	p.wait(240 * time.Millisecond)
	second()
	if p.hit != 1 {
		t.Fatal("the recorded gesture was missed")
	}
	p.wait(5 * time.Second)
	p.swipe([][2]int32{{571, 532}}, -3, 463, 300*time.Millisecond)
	p.wait(300 * time.Millisecond)
	p.swipe([][2]int32{{483, 490}}, 40, 526, 269*time.Millisecond)
	if p.hit != 1 || p.t.Paired() {
		t.Fatal("one finger triggered the gesture")
	}
	// The same bounce in front of the second swipe must not cost the first.
	p.wait(5 * time.Second)
	first()
	p.wait(150 * time.Millisecond)
	brush()
	p.wait(180 * time.Millisecond)
	second()
	if p.hit != 2 {
		t.Fatal("a brush between the swipes started over")
	}
}

func TestPairedOnlyWhenLandingTogether(t *testing.T) {
	down := func(p *panel, slot int, id int32) {
		p.send(evAbs, absSlot, int32(slot))
		p.send(evAbs, absID, id)
	}
	// Two thumbs typing: the second key goes down before the first is up.
	p := newPanel()
	down(p, 0, 70)
	p.frame(80 * time.Millisecond)
	down(p, 1, 71)
	p.frame(30 * time.Millisecond)
	down(p, 0, -1)
	p.frame(60 * time.Millisecond)
	if p.t.Paired() {
		t.Fatal("overlapping keys were held back")
	}
	down(p, 1, -1)
	p.frame(0)
	if p.t.Paired() {
		t.Fatal("overlapping keys were held back")
	}
	// A lift the kernel never reported must not hold back taps for good.
	p = newPanel()
	down(p, 0, 80)
	down(p, 1, 81)
	p.frame(40 * time.Millisecond)
	down(p, 0, -1)
	p.frame(3 * time.Second)
	for id := int32(82); id < 85; id++ {
		down(p, 0, id)
		p.frame(40 * time.Millisecond)
		down(p, 0, -1)
		p.frame(400 * time.Millisecond)
		if p.t.Paired() {
			t.Fatal("a stuck contact blocks every tap")
		}
	}
	// Nor may an answer outlive the touch when the panel stops reporting.
	p.t.paired.Store(1)
	epochWas := epoch
	epoch = epoch.Add(-10 * time.Second)
	defer func() { epoch = epochWas }()
	if p.t.Paired() {
		t.Fatal("a stale answer still holds back taps")
	}
}

func TestDroppedEventsStartOver(t *testing.T) {
	p := newPanel()
	p.swipe(two, 0, 500, 300*time.Millisecond)
	p.wait(200 * time.Millisecond)
	// Two fingers land, then the buffer overruns and the lifts are lost.
	for i := range two {
		p.send(evAbs, absSlot, int32(i))
		p.send(evAbs, absID, int32(90+i))
	}
	p.frame(20 * time.Millisecond)
	p.send(evSyn, synDropped, 0)
	p.send(evAbs, absY, 1400) // Belongs to a report with a hole in it.
	p.frame(20 * time.Millisecond)
	if p.f.armed || p.f.active || p.t.Paired() {
		t.Fatal("state kept across lost events")
	}
	p.swipe(two, 0, 500, 300*time.Millisecond)
	if p.hit != 0 {
		t.Fatal("a swipe from before the loss was counted")
	}
	p.wait(300 * time.Millisecond)
	p.swipe(two, 0, 500, 300*time.Millisecond)
	if p.hit != 1 {
		t.Fatal("the gesture did not recover")
	}
}
