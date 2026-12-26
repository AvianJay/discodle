package ui

// A swipe may only do what the current page's navigation arrows do. Never
// simulate a tap: the same coordinates on another screen could send a post.
type pageTurns struct {
	left, right func()
	bottom      int
	armed       bool
}

func (a *App) pageActions(cy int, vertical bool, prev, next func()) {
	if a.db.NoSwipes || a.field != "" || a.screen == "excerpt" && a.shelf.removing {
		return
	}
	switch a.screen {
	case "messages", "guilds", "channels", "detail", "pins", "profile", "info",
		"shelf", "excerpt", "alerts", "pictures", "phrases", "zones":
	default:
		return
	}
	p := &a.paging
	p.left, p.right, p.bottom = next, prev, cy-50
	if vertical {
		// A chat starts with its latest page. Reading onward goes back
		// through history; swipe the other way to return to newer posts.
		p.left, p.right, p.bottom = prev, next, a.chatFloor()
	} else if a.barShown() {
		p.bottom -= barSpace
	}
}

// Swipe ends the press, even when it began on the push-to-talk button.
// A screen change between press and release disarms the gesture in move.
func (a *App) Swipe(left bool) bool {
	armed := a.paging.armed
	if a.Release() {
		return true
	}
	if !armed || a.hidden || a.db.NoSwipes || a.field != "" || a.task != nil || a.held != nil {
		return false
	}
	run := a.paging.right
	if left {
		run = a.paging.left
	}
	if run == nil {
		return false
	}
	a.notice = ""
	run()
	return true
}
