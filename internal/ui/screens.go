package ui

import (
	"image"
	"strings"
	"time"

	"discodle/internal/client"
)

func (a *App) Render() *image.Gray {
	if a.Gray == nil {
		a.Gray = image.NewGray(image.Rect(0, 0, Width, Height))
	}
	clear(a.buttons)
	a.buttons = a.buttons[:0]
	a.paging.left, a.paging.right, a.paging.bottom = nil, nil, 0
	a.pics.wanted = nil
	a.pics.visibleEmoji = 0
	a.fill(0, 0, Width, Height, white)
	switch a.screen {
	case "login", "code", "save", "unlock", "challenge", "remember":
		a.credentials()
	case "sessionCheck":
		a.checkScreen()
	case "guilds", "channels":
		a.directory()
	case "messages":
		a.messages()
	case "detail":
		a.detail()
	case "photo":
		a.preview()
	case "compose":
		a.compose()
	case "phrases":
		a.phrasesView()
	case "phraseEdit":
		a.phraseEdit()
	case "settings":
		a.settings()
	case "connection":
		a.connectionSettings()
	case "lists":
		a.listSettings()
	case "alerts":
		a.alertsView()
	case "notify":
		a.notifySettings()
	case "pictures":
		a.picturesView()
	case "picture":
		a.pictureView()
	case "remove":
		a.remove()
	case "actions", "poll", "modal", "modalEdit", "link":
		a.actions()
	case "post":
		a.optionsView()
	case "deletePost":
		a.deleteView()
	case "profile":
		a.profileView()
	case "info":
		a.infoView()
	case "pins":
		a.pinsView()
	case "command":
		a.commandView()
	case "argument":
		a.argumentView()
	case "choice":
		a.choiceView()
	case "apps":
		a.appsView()
	case "chat":
		a.chatSettings()
	case "reading":
		a.readingSettings()
	case "shelf":
		a.shelfView()
	case "excerpt":
		a.excerptView()
	case "reactions":
		a.reactionsView()
	case "place":
		a.placeSettings()
	case "zones":
		a.zonesView()
	case "call":
		a.callView()
	case "voiceSet":
		a.voiceSettingsView()
	case "headsets":
		a.headsetsView()
	}
	a.drawBanner()
	a.drawToast()
	a.fetchIcons()
	a.fetchRoles()
	a.voice.state, a.voice.people = a.voiceKeys()
	a.voice.painted, a.voice.due = time.Now(), nil
	return a.Gray
}

// feedback is the status line: what is going on, or the last outcome. While
// something can be stopped it says how, and stopArea makes that line a button.
func (a *App) feedback() string {
	switch {
	case a.held != nil:
		return tr("Waiting for Wi-Fi…") + "   ·   " + tr("Cancel")
	case a.busy != "" && a.busy != "auto":
		if a.task != nil && a.task.kind == writes {
			return tr(a.busy) + "   ·   " + tr("Stop waiting")
		}
		if a.cancellable() {
			return tr(a.busy) + "   ·   " + tr("Cancel")
		}
		return tr(a.busy)
	}
	return tr(a.notice)
}
func (a *App) stopArea(x, y, w, h int) {
	if a.cancellable() {
		a.hit(x, y, w, h, a.stopWaiting)
		a.flag(leaves)
	}
}
func (a *App) noticeAt(cx, base, width int) {
	if msg := a.feedback(); msg != "" {
		a.center(cx, base, 30, a.fit(msg, 30, width), secondary)
		a.stopArea(cx-width/2, base-60, width, 100)
	}
}
func (a *App) options() { a.searching = false; a.returnTo = a.screen; a.move("settings") }
func (a *App) leave()   { a.quit = true }
func (a *App) serverList() {
	a.searching = false
	a.filter = ""
	a.index = a.selectedServerPage
	a.move("guilds")
}
func (a *App) backToRooms() {
	if a.room.Voice {
		a.voice.atServer, a.voice.at, a.voice.back = a.server, a.room, "channels"
		a.move("call")
		return
	}
	a.move("channels")
}
func (a *App) chatHeader(back func()) {
	a.exit("back", 62, 73, 56, back)
	if a.server.ID == "dm" {
		a.tile(a.room, 127, 34, 76, true)
	} else {
		a.icon(roomIcon(a.room), 163, 72, 57, secondary)
	}
	open := a.screen == "messages"
	width := 326 // The editor also has Discard, Quick replies and a counter.
	if open {
		width = 443 // Leave room for the arrow after the name and Search.
	}
	name := a.fit(a.room.Name, -41, width)
	a.text(226, 70, -41, name)
	sub := a.server.Name
	if a.server.ID == "dm" {
		sub = tr("Direct message")
		if a.room.Group {
			sub = tr("Group message")
		}
	}
	if a.offline {
		sub += "  ·  " + tr("Offline")
	}
	a.label(227, 111, 27, a.fit(sub, 27, width+12), secondary)
	if open {
		a.icon("forward", 226+a.width(name, -41)+25, 57, 30, secondary)
		a.hit(118, 14, 610, 124, a.openInfo)
		a.tool("search", 781, 73, 45, a.openShelf)
		a.tool("sync", 895, 73, 45, func() { a.live.stopped = false; a.load(false, false) })
		a.tool("settings", 1005, 73, 48, a.options)
		// Waiting elsewhere. The lists behind the arrow say where.
		if n := a.alertTotal(); n > 0 {
			a.badge(101, 41, n)
		}
	}
	a.fill(0, 145, Width, 2, light)
}
func (a *App) top(title, action string, back, run func()) {
	a.exit("back", 64, 75, 56, back)
	a.text(141, 93, -46, a.fit(title, -46, 770))
	if run != nil {
		a.tool(action, 1002, 75, 46, run)
		if action == "power" {
			a.flag(quits)
		}
	}
	a.fill(0, 145, Width, 2, light)
}
func (a *App) tabs(y int, labels [4]string, current int, selectTab func(int)) {
	a.round(margin, y, space, 96, 37, mist)
	for i, label := range labels {
		w := space / len(labels)
		x := margin + i*w
		tone := uint8(black)
		if i == current {
			a.round(x+6, y+6, w-12, 84, 32, black)
			tone = white
		}
		a.center(x+w/2, y+59, -31, label, tone)
		a.hit(x, y-3, w, 102, func() { selectTab(i) })
	}
}

func (a *App) pager(x, w, cy int, vertical bool, center string, prev, next func()) {
	a.pageActions(cy, vertical, prev, next)
	left, right, first, last := "back", "forward", tr("Prev"), tr("Next")
	if vertical {
		left, right, first, last = "up", "down", tr("Older"), tr("Newer")
	}
	for i, run := range []func(){prev, next} {
		label, ico, xx := first, left, x
		if i == 1 {
			label, ico, xx = last, right, x+w-186
		}
		t := uint8(black)
		if run == nil {
			t = faint
		}
		if i == 0 {
			a.icon(ico, xx+38, cy, 40, t)
			a.label(xx+72, cy+11, -29, label, t)
		} else {
			a.label(xx+116-a.width(label, -29), cy+11, -29, label, t)
			a.icon(ico, xx+148, cy, 40, t)
		}
		a.hit(xx, cy-50, 186, 100, run)
	}
	if info := a.feedback(); info != "" {
		center = info
		a.stopArea(x+186, cy-50, w-372, 100)
	}
	a.center(x+w/2, cy+10, 28, a.fit(center, 28, w-372), secondary)
}
func (a *App) settingRow(y int, name, caption, symbol string, run func()) {
	a.icon(symbol, 71, y+49, 46, black)
	a.text(136, y+47, -34, name)
	a.label(136, y+96, 29, a.fit(caption, 29, 790), secondary)
	a.icon("forward", 990, y+60, 40, secondary)
	a.hit(32, y-3, 1008, 114, run)
}
func (a *App) remove() {
	a.top(tr("Remove session"), "", func() {
		if a.returnTo == "unlock" {
			a.move("unlock")
		} else {
			a.move("settings")
		}
	}, nil)
	a.icon("lock", 536, 382, 112, black)
	a.center(536, 569, -52, tr("Remove this session?"), black)
	a.paragraph(536, 670, 36, 61, 880, tr("This deletes saved messages, screenshots and your session from this Kindle. Removing only the local copy does not sign you out on Discord."), secondary)
	if a.db.Session != "" {
		a.pill(213, 948, 646, 102, tr("Sign out and erase"), true, a.logout)
	}
	a.pill(213, 1088, 646, 102, tr("Erase local copy only"), false, a.forget)
	a.noticeAt(536, 1298, space)
}

// roomIcon tells a channel to read from one to talk in.
func roomIcon(r client.Item) string {
	if r.Voice {
		return "speaker"
	}
	return "hash"
}

var dmHome = client.Item{ID: "dm", Name: "Direct messages"}

const railWidth = 142

func (a *App) rail() {
	a.fill(0, 0, railWidth, Height, mist)
	active := func(cy int) { a.round(-7, cy-33, 17, 66, 8, black) }
	if a.screen == "channels" && a.server.ID == "dm" {
		active(79)
	}
	a.round(23, 31, 96, 96, 32, black)
	a.icon("chat", 71, 79, 52, white)
	if n := a.alertsIn("dm"); n > 0 {
		a.badge(110, 40, n)
	}
	a.hit(0, 12, railWidth, 130, func() { a.openServer(dmHome) })
	a.fill(34, 155, 74, 3, line)
	servers := displayOrder(a.db.Servers, a.db.AlphaGuilds)
	offset := a.index * 8
	if a.screen != "guilds" || a.filter != "" {
		offset = 0
		for i, row := range servers {
			if row.ID == a.server.ID {
				offset = i / 8 * 8
				break
			}
		}
	}
	offset = min(len(servers), offset)
	for i, s := range servers[offset:min(offset+8, len(servers))] {
		cy := 238 + i*125
		// Don't register hit regions behind the search keyboard.
		if a.searching && cy+60 > 743 {
			break
		}
		selected := a.screen == "channels" && s.ID == a.server.ID
		if selected {
			active(cy)
			a.round(17, cy-54, 108, 108, 38, black)
			a.round(21, cy-50, 100, 100, 34, white)
		}
		a.tile(s, 27, cy-44, 88, false)
		if n := a.alertsIn(s.ID); n > 0 {
			a.badge(110, cy-38, n)
		}
		a.hit(0, cy-60, railWidth, 120, func() { a.openServer(s) })
	}
	if a.searching {
		return
	}
	if a.screen == "guilds" {
		active(1243)
	}
	a.tool("grid", 71, 1243, 53, a.serverList)
	a.fill(34, 1309, 74, 3, line)
	a.tool("settings", 71, 1375, 52, a.options)
}
func (a *App) directory() {
	guilds := a.screen == "guilds"
	dm := !guilds && a.server.ID == "dm"
	list := a.db.Rooms[a.server.ID]
	title := a.server.Name
	sync := a.channels
	placeholder := tr("Find a channel")
	if guilds {
		title = tr("Servers")
		list = displayOrder(a.db.Servers, a.db.AlphaGuilds)
		sync = a.servers
		placeholder = tr("Find a server")
	} else if dm {
		title = tr("Direct messages")
		list = a.inboxOrder(list)
		placeholder = tr("Find a conversation")
	}
	a.rail()
	if guilds {
		a.icon("logo", 212, 81, 62, black)
	} else if dm {
		a.icon("chat", 211, 81, 53, black)
	} else {
		a.tile(a.server, 175, 44, 74, false)
	}
	a.text(270, 99, -46, a.fit(title, -46, 430))
	a.tool("bell", 768, 81, 46, a.openAlerts)
	if n := a.alertTotal(); n > 0 {
		a.badge(795, 55, n)
	}
	a.tool("sync", 887, 81, 44, func() { a.live.stopped = false; sync() })
	if guilds {
		a.exit("power", 1006, 81, 44, a.leave)
	} else {
		a.tool("grid", 1006, 81, 43, a.serverList)
	}
	const x = 179
	const w = 856
	searchW := w
	if !a.searching && a.filter == "" {
		searchW -= 112
		a.round(941, 168, 94, 93, 39, mist)
		a.tool("bookmark", 988, 214, 46, a.openShelf)
	}
	a.round(x, 168, searchW, 93, 46, mist)
	a.icon("search", 228, 214, 40, secondary)
	query := a.filter
	shade := uint8(black)
	if a.searching {
		query += "|"
	} else if query == "" {
		query = placeholder
		shade = secondary
	}
	a.label(273, 225, 32, a.fit(query, 32, 650), shade)
	a.hit(x, 159, w-106, 111, func() {
		if !a.searching {
			a.searching = true
			a.index = 0
			a.edit("filter")
		}
	})
	if a.searching || a.filter != "" {
		ico := "close"
		if a.searching {
			ico = "check"
		}
		a.tool(ico, 980, 214, 43, func() {
			if a.searching && !a.commitIME() {
				return
			}
			if !a.searching {
				a.filter = ""
			}
			a.searching = false
			a.index = 0
			a.edit("")
		})
	}
	if a.filter != "" {
		rows := make([]client.Item, 0)
		query := strings.ToLower(a.filter)
		for _, r := range list {
			if strings.Contains(strings.ToLower(r.Name+" "+r.Category), query) {
				rows = append(rows, r)
			}
		}
		list = rows
	}
	if guilds && a.filter == "" && !a.searching {
		a.icon("chat", 229, 350, 52, black)
		a.text(304, 365, -37, tr("Direct messages"))
		a.icon("forward", 989, 350, 43, secondary)
		a.hit(x, 279, w, 125, func() { a.openServer(dmHome) })
		a.fill(x, 424, w, 2, light)
	}
	top := 296
	if guilds && a.filter == "" && !a.searching {
		top = 453
	}
	bottom := 1296
	if a.barShown() {
		bottom -= barSpace
		a.callBar(x-10, 1304-barHeight-4, w+20)
	}
	if a.searching {
		bottom = 743
	}
	height := 126
	if guilds {
		height = 104
	} else if !dm {
		height = 111
	}
	// A folded group retains its first entry solely to anchor the header.
	folded := func(r client.Item) bool {
		return !a.searching && a.filter == "" && r.Category != "" && a.folded[r.Category]
	}
	if len(a.folded) > 0 && !guilds && !dm {
		rows := make([]client.Item, 0, len(list))
		for i, r := range list {
			if i == 0 || !folded(r) || r.Category != list[i-1].Category {
				rows = append(rows, r)
			}
		}
		list = rows
	}
	// Keep the category label with the first channel on each page.
	starts := []int{0}
	y := top
	category := ""
	for i, r := range list {
		gap := 0
		if r.Category != "" && category != r.Category {
			gap = 64
		}
		rowHeight := height
		if folded(r) {
			rowHeight = 0
			gap = 90
		}
		if y+rowHeight+gap > bottom {
			starts = append(starts, i)
			y = top
			if r.Category != "" && !folded(r) {
				gap = 64
			}
		}
		category = r.Category
		y += rowHeight + gap
	}
	a.index = min(a.index, len(starts)-1)
	starts = append(starts, len(list))
	category = ""
	y = top
	talking := map[string][]client.VoiceState{}
	if guild := a.voiceGuild(); guild != "" {
		for _, p := range a.peopleIn(guild, "") {
			talking[p.Channel] = append(talking[p.Channel], p)
		}
	}
	for _, row := range list[starts[a.index]:starts[a.index+1]] {
		if row.Category != "" && row.Category != category {
			ico, hh := "down", 64
			if folded(row) {
				ico, hh = "forward", 90
			}
			if !a.searching && a.filter == "" {
				a.icon(ico, 201, y+hh/2, 32, secondary)
				a.hit(x-10, y, w+20, hh, func() {
					if a.folded == nil {
						a.folded = map[string]bool{}
					}
					a.folded[row.Category] = !a.folded[row.Category]
				})
			}
			a.label(237, y+hh/2+11, -26, a.fit(strings.ToUpper(row.Category), -26, 760), secondary)
			y += hh
		}
		category = row.Category
		if folded(row) {
			continue
		}
		cy := y + height/2
		if !guilds && !dm && row.ID == a.room.ID {
			a.round(x-12, y+4, w+24, height-8, 26, mist)
		}
		if dm || guilds {
			d := 86
			if guilds {
				d = 75
			}
			a.tile(row, 220-d/2, cy-d/2, d, dm)
			baseline := cy + 12
			nameWidth := 687
			var unread *alert
			if dm {
				unread = a.alertFor(row.ID)
			} else if n := a.alertsIn(row.ID); n > 0 {
				a.badge(220+d/2-6, cy-d/2+8, n)
			}
			if unread != nil {
				baseline, nameWidth = cy-8, 530
				a.label(290, cy+39, -29, a.fit(a.alertText(*unread, a.db.HidePreviews), -29, 716), black)
				a.label(933, cy-9, 25, clock(unread.posted), secondary)
				a.badge(220+d/2-6, cy-d/2+8, unread.count)
			} else if dm && !a.db.HidePreviews {
				if h := a.db.Books[row.ID]; h != nil && len(h.Messages) > 0 {
					m := h.Messages[0]
					baseline = cy - 8
					nameWidth = 530
					if !a.offline && newerID(row.LastMessageID, m.ID) {
						a.label(290, cy+39, 29, tr("New activity"), secondary)
					} else {
						a.label(290, cy+39, 29, a.fit(messageText(m), 29, 716), secondary)
						a.label(933, cy-9, 25, clock(m.Timestamp), secondary)
					}
				}
			}
			if dm && a.draftFor(row.ID) != nil {
				nameWidth = min(nameWidth, 530)
				a.icon("edit", 865, baseline-12, 34, black)
			}
			a.text(290, baseline, -35, a.fit(row.Name, -35, nameWidth))
			if guilds {
				a.icon("forward", 994, cy, 38, quiet)
			}
		} else if row.Voice {
			a.voiceRow(row, talking[row.ID], cy)
		} else {
			a.icon("hash", 222, cy, 44, secondary)
			nameWidth := 624
			if a.draftFor(row.ID) != nil {
				nameWidth = 550
				a.icon("edit", 865, cy, 34, black)
			}
			a.text(277, cy+12, 36, a.fit(row.Name, 36, nameWidth))
			if unread := a.alertFor(row.ID); unread != nil {
				a.badge(962, cy, unread.count)
			} else if h := a.db.Books[row.ID]; h != nil && !h.Updated.IsZero() {
				a.label(926, cy+10, 26, clock(h.Updated), secondary)
			}
		}
		a.hit(x-10, y, w+20, height, func() { a.choose(row) })
		y += height
	}
	if len(list) == 0 && a.feedback() == "" {
		msg := tr("No matches")
		if a.filter == "" {
			msg = tr("Nothing here yet. Tap sync.")
		}
		a.center(604, top+139, 33, msg, secondary)
	}
	if a.searching {
		a.keys()
		return
	}
	var prev, next func()
	if a.index > 0 {
		prev = func() { a.index--; a.move(a.screen) }
	}
	if a.index+2 < len(starts) {
		next = func() { a.index++; a.move(a.screen) }
	}
	a.fill(x, 1312, w, 2, light)
	info := fmtPages(a.index, len(starts)-1)
	if a.db.Session != "" {
		info = a.liveStatus() + "   ·   " + info
	} else if a.offline {
		info = tr("Offline") + "   ·   " + info
	}
	if a.feedback() != "" {
		a.noticeAt(606, 1390, w)
		return
	}
	a.pager(x, w, 1374, false, info, prev, next)
}
