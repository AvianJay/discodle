package ui

import (
	"fmt"
	"image"
	"strings"

	"discodle/internal/client"
)

func (a *App) Render() *image.Gray {
	clear(a.buttons)
	a.buttons = a.buttons[:0]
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
	case "settings":
		a.settings()
	case "remove":
		a.remove()
	case "actions", "poll", "modal", "modalEdit", "link":
		a.actions()
	}
	a.fetchIcons()
	return a.Gray
}
func (a *App) feedback() string {
	if a.busy != "" && a.busy != "auto" {
		return a.busy
	}
	return a.notice
}
func (a *App) noticeAt(cx, base, width int) {
	if msg := a.feedback(); msg != "" {
		a.center(cx, base, 30, a.fit(msg, 30, width), secondary)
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
func (a *App) backToRooms() { a.move("channels") }
func (a *App) chatHeader(back func()) {
	a.tool("back", 62, 73, 56, back)
	if a.server.ID == "dm" {
		a.tile(a.room, 127, 34, 76, true)
	} else {
		a.icon("hash", 163, 72, 57, secondary)
	}
	a.text(226, 70, -41, a.fit(a.room.Name, -41, 590))
	sub := a.server.Name
	if a.server.ID == "dm" {
		sub = "Direct message"
		if a.room.Group {
			sub = "Group message"
		}
	}
	if a.offline {
		sub += "  ·  Offline"
	}
	a.label(227, 111, 27, a.fit(sub, 27, 602), secondary)
	if a.screen == "messages" {
		a.tool("sync", 895, 73, 45, func() { a.load(false, false) })
		a.tool("settings", 1005, 73, 48, a.options)
	}
	a.fill(0, 145, Width, 2, light)
}
func (a *App) top(title, action string, back, run func()) {
	a.tool("back", 64, 75, 56, back)
	a.text(141, 93, -46, a.fit(title, -46, 770))
	if run != nil {
		a.tool(action, 1002, 75, 46, run)
	}
	a.fill(0, 145, Width, 2, light)
}
func (a *App) pager(x, w, cy int, vertical bool, center string, prev, next func()) {
	left, right, first, last := "back", "forward", "Prev", "Next"
	if vertical {
		left, right, first, last = "up", "down", "Older", "Newer"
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
	}
	a.center(x+w/2, cy+10, 28, a.fit(center, 28, w-372), secondary)
}
func (a *App) settingRow(y int, name, caption, symbol string, run func()) {
	a.icon(symbol, 71, y+49, 46, black)
	a.text(136, y+47, -34, name)
	a.label(136, y+96, 29, a.fit(caption, 29, 790), secondary)
	a.icon("forward", 990, y+60, 40, secondary)
	a.hit(32, y-14, 1008, 141, run)
}
func (a *App) settings() {
	a.top("Settings", "power", func() { a.move(a.returnTo) }, a.leave)
	a.label(margin, 231, -27, "SYNC INTERVAL", secondary)
	for i, v := range []int{0, 1, 5, 15, 30} {
		s := fmt.Sprintf("%d min", v)
		if v == 0 {
			s = "Manual"
		}
		a.pill(margin+200*i, 273, 186, 88, s, a.db.Minutes == v, func() { a.db.Minutes = v; a.save() })
	}
	a.label(margin, 424, 29, "Only on the newest page while the app is visible.", secondary)
	a.fill(margin, 492, space, 2, light)
	a.label(margin, 564, -27, "ON THIS KINDLE", secondary)
	offline := "Use illustrated avatars and save data"
	if a.db.HideIcons {
		offline = "Download visible avatars and server icons"
	}
	title := "Profile pictures on"
	if a.db.HideIcons {
		title = "Profile pictures off"
	}
	a.settingRow(616, title, offline, "image", func() { a.db.HideIcons = !a.db.HideIcons; a.save() })
	if a.vault == nil {
		a.settingRow(776, "Save offline", "Encrypt this session and its messages.", "lock", func() { a.move("save") })
	} else {
		a.settingRow(776, "Clear cached messages", "Keep the encrypted session on this device.", "trash", func() {
			a.db.Books = map[string]*history{}
			a.db.Recent = nil
			a.archive, a.cursors = nil, nil
			a.selected = client.Message{}
			if a.returnTo == "messages" {
				a.returnTo = "channels"
			}
			a.notice = "Cached messages cleared."
			a.save()
		})
	}
	a.settingRow(936, "Refresh display", "Clear lingering marks with a full refresh.", "sync", func() { a.full = true })
	a.fill(margin, 1100, space, 2, light)
	a.settingRow(1142, "Sign out", "Manage this session and local data.", "power", func() { a.move("remove") })
	a.noticeAt(536, 1354, space)
}
func (a *App) remove() {
	a.top("Remove session", "", func() {
		if a.returnTo == "unlock" {
			a.move("unlock")
		} else {
			a.move("settings")
		}
	}, nil)
	a.icon("lock", 536, 382, 112, black)
	a.center(536, 569, -52, "Remove this session?", black)
	for i, s := range []string{"This deletes saved messages and your session", "from this Kindle. Removing only the local copy", "does not sign you out on Discord."} {
		a.center(536, 670+61*i, 36, s, secondary)
	}
	if a.db.Session != "" {
		a.pill(213, 948, 646, 102, "Sign out and erase", true, a.logout)
	}
	a.pill(213, 1088, 646, 102, "Erase local copy only", false, a.forget)
	a.noticeAt(536, 1298, space)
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
	a.hit(0, 12, railWidth, 130, func() { a.openServer(dmHome) })
	a.fill(34, 155, 74, 3, line)
	servers := a.db.Servers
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
	placeholder := "Find a channel"
	if guilds {
		title = "Servers"
		list = a.db.Servers
		sync = a.servers
		placeholder = "Find a server"
	} else if dm {
		placeholder = "Find a conversation"
	}
	a.rail()
	if guilds {
		a.icon("logo", 212, 81, 62, black)
	} else if dm {
		a.icon("chat", 211, 81, 53, black)
	} else {
		a.tile(a.server, 175, 44, 74, false)
	}
	a.text(270, 99, -46, a.fit(title, -46, 552))
	a.tool("sync", 887, 81, 44, sync)
	if guilds {
		a.tool("power", 1006, 81, 44, a.leave)
	} else {
		a.tool("grid", 1006, 81, 43, a.serverList)
	}
	const x = 179
	const w = 856
	a.round(x, 168, w, 93, 46, mist)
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
		a.text(304, 365, -37, dmHome.Name)
		a.icon("forward", 989, 350, 43, secondary)
		a.hit(x, 279, w, 125, func() { a.openServer(dmHome) })
		a.fill(x, 424, w, 2, light)
	}
	top := 296
	if guilds && a.filter == "" && !a.searching {
		top = 453
	}
	bottom := 1296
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
			if dm {
				if h := a.db.Books[row.ID]; h != nil && len(h.Messages) > 0 {
					m := h.Messages[0]
					baseline = cy - 8
					nameWidth = 530
					a.label(290, cy+39, 29, a.fit(messageText(m), 29, 716), secondary)
					a.label(933, cy-9, 25, m.Timestamp.Local().Format("15:04"), secondary)
				}
			}
			a.text(290, baseline, -35, a.fit(row.Name, -35, nameWidth))
			if guilds {
				a.icon("forward", 994, cy, 38, quiet)
			}
		} else {
			a.icon("hash", 222, cy, 44, secondary)
			a.text(277, cy+12, 36, a.fit(row.Name, 36, 624))
			if h := a.db.Books[row.ID]; h != nil && !h.Updated.IsZero() {
				a.label(926, cy+10, 26, h.Updated.Local().Format("15:04"), secondary)
			}
		}
		a.hit(x-10, y, w+20, height, func() { a.choose(row) })
		y += height
	}
	if len(list) == 0 && a.feedback() == "" {
		msg := "No matches"
		if a.filter == "" {
			msg = "Nothing here yet. Tap sync."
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
	info := fmt.Sprintf("%d / %d", a.index+1, len(starts)-1)
	if a.offline {
		info = "Offline   ·   " + info
	}
	if a.feedback() != "" {
		a.noticeAt(606, 1390, w)
		return
	}
	a.pager(x, w, 1374, false, info, prev, next)
}
