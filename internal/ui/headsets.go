package ui

import (
	"discodle/internal/audio"
	"discodle/internal/call"
)

// The headphones that the Kindle is paired with. Discodle connects one of them
// for a call, and the reader can say which. Pairing new ones is left to the
// Kindle's own settings.

const headsetRows = 7

// choosesHeadset is false where the Kindle decides which headphones play.
func (a *App) choosesHeadset() bool { return a.Outlet != nil && a.Outlet.Microphone() }

func (a *App) findHeadsets() {
	a.voice.headsets = nil
	if a.choosesHeadset() {
		a.voice.headsets = a.Outlet.Headsets()
	}
}

// headset is the one that is connected, or else the one that a call will use.
func (a *App) headset() (h audio.Headset, ok bool) {
	for _, h := range a.voice.headsets {
		if h.Connected {
			return h, true
		}
	}
	for _, h := range a.voice.headsets {
		if h.Chosen {
			return h, true
		}
	}
	return h, false
}

func (a *App) headsetLine() string {
	h, ok := a.headset()
	switch {
	case !ok:
		return tr("Bluetooth headphones")
	case h.Connected:
		return h.Name + "  ·  " + tr("Connected")
	}
	return h.Name
}

// headsetHint is the same for a page that says already what it is about.
func (a *App) headsetHint() string {
	if _, ok := a.headset(); ok {
		return a.headsetLine()
	}
	return tr("None yet")
}

func (a *App) openHeadsets() {
	a.voice.lister = a.screen
	a.voice.list = 0
	a.findHeadsets()
	a.move("headsets")
}

// useHeadset is also for the next calls, as long as nothing else is connected
// when they begin.
func (a *App) useHeadset(h audio.Headset) {
	v := &a.voice
	a.db.Voice.Headset = h.ID
	a.planLiveSave()
	a.Outlet.Choose(h.ID, true)
	if v.call != nil && !(h.Connected && v.status.Sound != call.Broken) {
		v.call.Reopen()
	}
	a.findHeadsets()
}

func (a *App) headsetState(h audio.Headset) string {
	switch {
	case h.Connected:
		return tr("Connected")
	case !h.Chosen:
		return tr("Tap to use")
	case a.voice.call == nil:
		return tr("For the next call")
	case a.voice.status.Sound == call.Broken:
		return a.soundLine()
	}
	return tr("Looking for it…")
}

func (a *App) headsetsView() {
	v := &a.voice
	a.top(tr("Bluetooth headphones"), "sync", func() { a.move(v.lister) }, a.findHeadsets)
	pages := max(1, (len(v.headsets)+headsetRows-1)/headsetRows)
	v.list = max(0, min(v.list, pages-1))
	y := 172
	for _, h := range v.headsets[v.list*headsetRows : min(len(v.headsets), (v.list+1)*headsetRows)] {
		weight := 34
		if h.Connected || h.Chosen {
			weight = -34
		}
		name := h.Name
		if name == "" {
			name = tr("Without a name")
		}
		a.icon("headphones", 71, y+49, 46, black)
		a.text(136, y+47, weight, a.fit(name, weight, 800))
		a.label(136, y+96, 29, a.fit(a.headsetState(h), 29, 800), secondary)
		if h.Connected {
			a.icon("check", 990, y+56, 44, black)
		}
		a.hit(32, y-3, 1008, 114, func() { a.useHeadset(h) })
		y += 116
	}
	if len(v.headsets) == 0 {
		a.icon("headphones", 536, 330, 96, secondary)
		a.paragraph(536, 470, 34, 52, 860, tr("Nothing is paired with this Kindle, or its Bluetooth is off."), black)
		y = 620
	}
	y += 22
	a.fill(margin, y, space, 2, light)
	a.explain(y+66, tr("New headphones are paired in the Kindle's own Bluetooth settings."),
		tr("In a call, Discodle connects them itself. The Kindle shows Bluetooth as off meanwhile, and gets it back afterwards."))
	if pages == 1 {
		a.settingsFooter()
		return
	}
	var prev, next func()
	if v.list > 0 {
		prev = func() { v.list-- }
	}
	if v.list+1 < pages {
		next = func() { v.list++ }
	}
	a.fill(margin, 1312, space, 2, light)
	a.pager(27, 1018, 1374, false, fmtPages(v.list, pages), prev, next)
}

// explain sets a few paragraphs of small print and returns where they end.
func (a *App) explain(y int, texts ...string) int {
	for _, text := range texts {
		for _, l := range a.lines(text, 30, space) {
			a.label(margin, y, 30, l, secondary)
			y += 46
		}
		y += 24
	}
	return y
}
