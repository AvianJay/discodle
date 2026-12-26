package ui

import (
	"strings"
	"testing"
)

func TestSwipeTurnsPages(t *testing.T) {
	a := shelfApp(t)
	a.book().More = false
	swipe := func(y int, left, want bool) {
		t.Helper()
		a.Render()
		if a.Press(419, y) || a.Swipe(left) != want {
			t.Fatalf("unexpected swipe on %s at y=%d, left=%v", a.screen, y, left)
		}
		if a.Swipe(left) || a.busy != "" || a.held != nil {
			t.Fatal("replayed a gesture or fetched uncached content")
		}
	}
	swipe(500, false, false)
	swipe(73, true, false)
	swipe(1365, true, false)
	swipe(680, true, true)
	if a.page != 1 || a.screen != "messages" {
		t.Fatal("did not advance to older history")
	}
	swipe(680, false, true)
	if !a.latest() {
		t.Fatal("did not return to newer history")
	}
	a.openShelf()
	swipe(668, true, true)
	if a.shelf.page != 1 {
		t.Fatal("didn't turn search page")
	}
	swipe(668, false, true)
	a.edit("find")
	swipe(668, true, false)
	a.closeShelf()
	a.closeShelf()
	a.writeNew("")
	a.add("not sent")
	swipe(602, true, false)
	if a.screen != "compose" || a.draft != "not sent" {
		t.Fatal("swipe activated the composer")
	}
	a.closeCompose()
	a.openReading()
	touch(t, a, tr("Swipe to turn pages"))
	if !a.db.NoSwipes {
		t.Fatal("swipes weren't disabled")
	}
	a.move("messages")
	swipe(680, true, false)
	a.db.NoSwipes = false
	m := a.book().Messages[0]
	m.Content = strings.Repeat("A long message.\n", 70)
	a.openPost(m)
	swipe(560, true, true)
	if a.detailPage != 1 {
		t.Fatal("didn't turn a full message page")
	}
	a.move("guilds")
	a.db.Servers = append(a.db.Servers, a.db.Servers[0])
	swipe(480, true, true)
	if a.index != 1 {
		t.Fatal("didn't turn directory page")
	}
}

func TestSwipeGuards(t *testing.T) {
	a := shelfApp(t)
	a.Render()
	a.Press(500, 620)
	a.openShelf()
	a.Render()
	if a.Swipe(true) || a.shelf.page != 0 {
		t.Fatal("swipe followed onto another screen")
	}
	a.Press(500, 620)
	a.Hide(true)
	a.Hide(false)
	a.Render()
	if a.Swipe(true) {
		t.Fatal("swipe bridged a hide")
	}
	a.Press(500, 620)
	a.Woke()
	if a.Swipe(true) {
		t.Fatal("swipe bridged sleep")
	}
	a.Press(500, 620)
	a.task = &task{kind: writes}
	if a.Swipe(true) {
		t.Fatal("swiped through a write")
	}
	a.task = nil
	a.Press(500, 620)
	released := false
	a.voice.holding = func(pressed bool) { released = !pressed }
	if !a.Swipe(true) || !released || a.shelf.page != 0 || a.voice.holding != nil {
		t.Fatal("dragging away did not just release push-to-talk")
	}
}
