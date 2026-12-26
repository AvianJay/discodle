package ui

import (
	"context"
	"image"
	"time"

	"discodle/internal/client"
)

// One job runs at a time, because every request of a session shares its rate
// limits. How much of the page it may hold up depends on what it does:
//
//   - A read holds up nothing. Every control keeps working, and leaving the
//     page or starting something else drops it.
//   - A write is never repeated and never silently forgotten. Other controls
//     wait, but Back, Close, Cancel and the status line end the wait and say
//     that the outcome is unknown.
//   - Local work (opening the encrypted copy, deleting files) finishes first.
//
// The power button works at any time.
type taskKind uint8

const (
	reads taskKind = iota
	writes
	locals
)

type task struct {
	kind      taskKind
	label     string // shown in the status line; "auto" shows nothing
	device    bool   // a read of this device's own files: needs no network
	doubt     string // what to say when the user stops waiting for a write
	owed      func() // notes that a dropped refresh is still wanted
	again     func() // starts the same read once more
	cancel    context.CancelFunc
	unchanged bool // completing this quiet job leaves the same page
}

func (t *task) quiet() bool { return t.label == "auto" }

// A job runs on the worker. It must use the client it is given, not a.api,
// which can change while a dropped job is still unwinding, and return the
// function that applies its result on the event loop.
type job func(ctx context.Context, api *client.Client) func()

func (a *App) online() bool { return a.Online == nil || a.Online() }

// SetNetwork tells the reader and every client it makes how to ask whether
// the device has a network. Without this, requests are simply tried.
func (a *App) SetNetwork(online func() bool) {
	a.Online, a.api.Online = online, online
	next := a.newClient
	a.newClient = func(session string) *client.Client {
		c := next(session)
		c.Online = online
		return c
	}
}

func (a *App) read(label string, run job) { a.fetch(task{label: label}, run) }

// peek reads local files off the event loop. It is dropped like a read.
func (a *App) peek(label string, run func() func()) {
	a.start(task{label: label, device: true}, func(context.Context, *client.Client) func() { return run() })
}
func (a *App) write(label, doubt string, run job) {
	a.start(task{kind: writes, label: label, doubt: doubt}, run)
}
func (a *App) local(label string, run func() func()) {
	a.start(task{kind: locals, label: label}, func(context.Context, *client.Client) func() { return run() })
}

// fetch checks the network first. Without one a request could only hang, so a
// read the user asked for waits for Wi-Fi instead and then runs by itself. An
// automatic refresh is just noted as owed.
func (a *App) fetch(t task, run job) {
	t.again = func() { a.fetch(t, run) }
	if a.online() {
		a.start(t, run)
		return
	}
	a.drop()
	if t.quiet() {
		if t.owed != nil {
			t.owed()
		}
		return
	}
	a.hold(t.again)
}

func (a *App) start(t task, run job) {
	a.drop()
	a.held = nil
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel = cancel
	current, api, before, ended := &t, a.api, a.ended, make(chan struct{})
	a.task, a.busy, a.ended = current, t.label, ended
	go func() {
		if before != nil {
			<-before // A dropped job may still be unwinding.
		}
		api.Attach(ctx)
		done := run(ctx, api)
		close(ended)
		a.Ready <- func() bool {
			cancel()
			if a.task != current {
				return false // Dropped. The page has moved on.
			}
			a.task, a.busy = nil, ""
			a.finishing = current
			done()
			a.finishing = nil
			// A repaint during the read may have deferred an icon batch.
			return !current.unchanged || len(a.pics.wanted) != 0
		}
	}()
}

// drop ends the wait for the running job and discards its result.
func (a *App) drop() {
	t := a.task
	if t == nil {
		return
	}
	t.cancel()
	a.task, a.busy = nil, ""
	if t.owed != nil {
		t.owed()
	}
}

// settled is false while a dropped job may still be using its client.
func (a *App) settled() bool {
	if a.ended == nil {
		return true
	}
	select {
	case <-a.ended:
		return true
	default:
		return false
	}
}

// closeClient forgets the session in memory. A job that is still unwinding
// keeps its own client until it ends, and that one is cleared then.
func (a *App) closeClient() {
	if a.settled() {
		a.api.Close()
		return
	}
	old, ended := a.api, a.ended
	a.api = a.newClient("")
	go func() { <-ended; old.Close() }()
}

// cancellable is true while the status line offers to end the wait.
func (a *App) cancellable() bool {
	return a.held != nil || a.task != nil && a.task.kind != locals && !a.task.quiet()
}

// stopWaiting answers a tap on the status line, and Back or Close during a
// write. For a write it ends the wait, not the outcome: Discord may already
// have acted, so the page stays as it is and says so. A second tap leaves.
func (a *App) stopWaiting() {
	t := a.task
	switch {
	case t == nil:
		a.held, a.notice = nil, ""
	case t.kind == reads:
		a.drop()
		a.notice = "Stopped. Tap sync to try again."
	case t.kind == writes:
		a.drop()
		a.notice = t.doubt
		if a.screen == "compose" && a.editing == "" {
			a.uncertain = true
		}
	}
}

// held is one read waiting for the network. Leaving the page forgets it.
type held struct {
	run   func()
	since time.Time
	due   <-chan time.Time
}

func (a *App) hold(run func()) {
	a.held, a.notice = &held{run: run, since: time.Now()}, ""
}

// NetDue fires while a read waits for Wi-Fi, and never otherwise.
func (a *App) NetDue() <-chan time.Time {
	w := a.held
	if w == nil || a.hidden || a.quit {
		return nil
	}
	if w.due == nil {
		pause := 2 * time.Second
		if time.Since(w.since) > 2*time.Minute {
			pause = 10 * time.Second
		}
		w.due = time.After(pause)
	}
	return w.due
}

// NetCheck runs the waiting read once there is a network. It reports whether
// the page changed: looking again in vain does not redraw anything.
func (a *App) NetCheck() bool {
	w := a.held
	if w == nil || a.hidden {
		return false
	}
	w.due = nil
	if !a.online() {
		return false
	}
	a.held = nil
	w.run()
	return true
}

// suspend lets go of a read when the device sleeps or the window is covered.
// It runs again once the page is back and there is a network.
func (a *App) suspend() {
	if t := a.task; t != nil && t.kind == reads && !t.device {
		a.drop()
		if !t.quiet() {
			a.hold(t.again)
		}
	}
}

// Woke runs after the device slept. Every connection from before is dead, yet
// neither a socket nor a request would notice for many seconds. It reports
// whether the page changed.
func (a *App) Woke() bool {
	a.paging.armed = false
	a.pics.cancel()
	a.suspend()
	if t := a.task; t != nil && t.kind == writes {
		t.cancel() // Fails now, with the usual warning about a lost answer.
	}
	a.api.DropIdle()
	s := &a.live
	if s.stream != nil || s.stopped && !a.offline {
		a.pauseLive()
		s.stopped, s.catchUp, s.autoConnect = false, true, true
		s.nextDial, s.reason, s.misses = time.Time{}, "", 0
	}
	return !a.hidden
}

// Connected is true while something waits for an answer from the network, and
// would be left hanging if the device slept in between.
func (a *App) Connected() bool {
	// A local job cannot leave a connection hanging. When the Gateway
	// worker is waiting for a route it already has its own wake-up.
	request := a.task != nil && a.task.kind != locals && !a.task.device
	return !a.hidden && (request || a.live.stream != nil && a.live.reason != client.NoNetwork)
}

// Some controls keep working while a job holds up the rest.
const (
	leaves uint8 = 1 << iota // Back, Close, Cancel
	quits                    // the power button
	free                     // puts away something of its own
)

// flag marks the control that was registered last.
func (p *paper) flag(when uint8) {
	if n := len(p.buttons); n > 0 {
		p.buttons[n-1].when |= when
	}
}

// exit is a control that leaves the page or the program.
func (p *paper) exit(name string, cx, cy, size int, run func()) {
	p.tool(name, cx, cy, size, run)
	if run != nil {
		if name == "power" {
			p.flag(quits)
		} else {
			p.flag(leaves)
		}
	}
}

func (a *App) Tap(x, y int) {
	if a.hidden {
		return
	}
	at := image.Pt(x, y)
	a.tapped = at
	a.Release()
	if a.task != nil && a.task.kind != reads {
		for _, b := range a.buttons {
			if !at.In(b.r) {
				continue
			}
			if b.when&(quits|free) != 0 {
				b.run()
			} else if b.when&leaves != 0 {
				a.stopWaiting()
			}
			return
		}
		return
	}
	if a.notice != "" && !a.cancellable() && (a.screen == "messages" && y >= 1200 && y < 1300 ||
		!a.searching && (a.screen == "guilds" || a.screen == "channels") && y >= 1312) {
		a.notice = ""
		return
	}
	for _, b := range a.buttons {
		if at.In(b.r) {
			a.notice = ""
			b.run()
			return
		}
	}
}
