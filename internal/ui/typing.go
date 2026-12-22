package ui

import (
	"context"
	"slices"
	"time"

	"discodle/internal/client"
)

// Chores are small things that happen once, some seconds from now: a line
// that goes away, a wait that ends. One timer serves them all, and it only
// exists while there is one, so an idle page never wakes the processor.
type chore struct {
	name string
	at   time.Time
	run  func() bool // reports a visible change
}

type choreList struct {
	list []chore
	at   time.Time
	due  <-chan time.Time
}

func (a *App) later(name string, wait time.Duration, run func() bool) {
	a.never(name)
	a.chores.list = append(a.chores.list, chore{name, time.Now().Add(wait), run})
}

func (a *App) never(name string) {
	a.chores.list = slices.DeleteFunc(a.chores.list, func(c chore) bool { return c.name == name })
}

func (a *App) awaits(name string) bool {
	return slices.ContainsFunc(a.chores.list, func(c chore) bool { return c.name == name })
}

// ChoreDue fires when the next chore is due.
func (a *App) ChoreDue() <-chan time.Time {
	s := &a.chores
	if len(s.list) == 0 || a.hidden || a.quit {
		return nil
	}
	next := s.list[0].at
	for _, c := range s.list {
		if c.at.Before(next) {
			next = c.at
		}
	}
	if s.due == nil || !next.Equal(s.at) {
		s.at, s.due = next, time.After(time.Until(next))
	}
	return s.due
}

func (a *App) RunChores() (paint bool) {
	s, now := &a.chores, time.Now()
	s.due = nil
	var ready []chore
	s.list = slices.DeleteFunc(s.list, func(c chore) bool {
		if c.at.After(now) {
			return false
		}
		ready = append(ready, c)
		return true
	})
	for _, c := range ready {
		paint = c.run() || paint
	}
	return paint && !a.hidden
}

// typist is someone writing in the open conversation. Discord repeats the
// event about every eight seconds, and it holds for ten.
type typist struct {
	who   client.User
	until time.Time
}

const (
	typingHolds = 10*time.Second + 500*time.Millisecond
	typingEvery = 9 * time.Second
)

// sawTyping reports whether the line on display changes. The page is not
// repainted for someone who simply goes on writing.
func (a *App) sawTyping(e client.LiveEvent) bool {
	if a.db.NoTyping || e.ChannelID != a.room.ID || len(e.People) != 1 || e.People[0].ID == a.db.AccountID {
		return false
	}
	u, until := e.People[0], time.Now().Add(typingHolds)
	if u.Username+u.Name == "" {
		member := u.Member
		u = a.person(u.ID)
		if member != nil {
			u.Member = member
		}
	}
	if !a.awaits("typing") {
		// One that runs already is never too late: it looks who is left.
		a.later("typing", typingHolds, a.expireTyping)
	}
	for i := range a.typing {
		if a.typing[i].who.ID == u.ID {
			a.typing[i].until = until
			return false
		}
	}
	if len(a.typing) >= 8 {
		return false
	}
	a.typing = append(a.typing, typist{u, until})
	return a.typingShown()
}

func (a *App) typingShown() bool { return a.latest() && a.awaiting == nil && a.feedback() == "" }

func (a *App) expireTyping() bool {
	now, before := time.Now(), len(a.typing)
	var next time.Time
	a.typing = slices.DeleteFunc(a.typing, func(t typist) bool { return !t.until.After(now) })
	for _, t := range a.typing {
		if next.IsZero() || t.until.Before(next) {
			next = t.until
		}
	}
	if !next.IsZero() {
		a.later("typing", time.Until(next), a.expireTyping)
	}
	return len(a.typing) != before && a.typingShown()
}

// stoppedTyping is called for a new post by the same person. Whoever draws
// that post shows the shorter line with it.
func (a *App) stoppedTyping(id string) {
	a.typing = slices.DeleteFunc(a.typing, func(t typist) bool { return t.who.ID == id })
}

func (a *App) typingLine() string {
	name := func(i int) string {
		if n := a.typing[i].who.Display(); n != "" {
			return n
		}
		return tr("Someone")
	}
	switch len(a.typing) {
	case 0:
		return ""
	case 1:
		return trf("%s is typing…", name(0))
	case 2:
		return trf("%s and %s are typing…", name(0), name(1))
	}
	return trf("%d people are typing…", len(a.typing))
}

// shareTyping tells the conversation that something is being written, as
// Discord's own apps do, and only after a key press that changed the text. It
// is the least important request there is: any other one replaces it, and its
// failure is not worth a word.
func (a *App) shareTyping(command bool) {
	if a.db.QuietTyping || command || a.editing != "" || a.offline || a.db.Session == "" || a.task != nil || a.held != nil ||
		a.draft+a.tail == "" && (a.ime == nil || a.ime.Preedit() == "") || time.Since(a.sharedTyping) < typingEvery || !a.online() {
		return
	}
	a.sharedTyping = time.Now()
	id := a.room.ID
	a.start(task{label: "auto"}, func(_ context.Context, api *client.Client) func() {
		_ = api.Typing(id)
		return func() {}
	})
}
