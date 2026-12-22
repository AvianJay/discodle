package ui

import "discodle/internal/client"

// The entire row is tappable. The thumb position and checkmark convey state
// without relying on a color change or a switch animation.
func (a *App) settingSwitch(y int, name, caption, symbol string, on bool, toggle func()) {
	a.icon(symbol, 71, y+49, 46, black)
	a.text(136, y+47, -34, name)
	a.label(136, y+96, 29, a.fit(caption, 29, 742), secondary)
	x, shade := 919, uint8(faint)
	if on {
		x, shade = 967, black
	}
	a.round(912, y+26, 112, 64, 32, shade)
	a.round(x, y+33, 50, 50, 25, white)
	if on {
		a.icon("check", x+25, y+58, 33, black)
	}
	a.hit(32, y-6, 1008, 120, toggle)
}

func (a *App) settingsFooter() {
	if a.feedback() != "" {
		a.noticeAt(536, 1368, space)
		return
	}
	info := "Changes last until you close the app."
	if a.vault != nil {
		info = "Preferences saved on this Kindle."
	}
	a.center(536, 1368, 28, "Discodle "+client.Version+"   ·   "+info, secondary)
}

func (a *App) settings() {
	a.top("Settings", "power", func() { a.move(a.returnTo) }, a.leave)
	a.label(margin, 201, -27, "MESSAGING", secondary)
	a.settingRow(228, "Connection & updates", a.liveStatus(), "bolt", func() { a.move("connection") })
	servers, dms := "Discord order", "Recent DMs"
	if a.db.AlphaGuilds {
		servers = "Servers A–Z"
	}
	if a.db.AlphaDMs {
		dms = "DMs A–Z"
	}
	a.settingRow(352, "Servers & DMs", servers+"  ·  "+dms, "server", func() { a.move("lists") })
	a.settingRow(476, "Notifications", a.alertSummary(), "bell", func() { a.openNotify("settings") })
	a.fill(margin, 603, space, 2, light)
	a.label(margin, 651, -27, "ON THIS KINDLE", secondary)
	a.settingSwitch(676, "Profile pictures", "Download visible avatars and server icons.", "image", !a.db.HideIcons, func() {
		a.db.HideIcons = !a.db.HideIcons
		a.save()
	})
	if a.vault == nil {
		a.settingRow(800, "Save offline", "Encrypt this session and its messages.", "lock", func() { a.move("save") })
	} else {
		a.settingRow(800, "Clear cached messages", "Keep the encrypted session on this device.", "trash", func() {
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
	a.shotsRow(924)
	a.settingRow(1048, "Refresh display", "Clear lingering marks with a full refresh.", "sync", func() { a.full = true })
	a.settingRow(1172, "Sign out", "Manage this session and local data.", "power", func() { a.move("remove") })
	a.settingsFooter()
}

type updateChoice struct {
	label string
	value int
}

func (a *App) updateChoices(y int, current *int, options ...updateChoice) {
	const gap = 14
	step := (space + gap) / len(options)
	for i, option := range options {
		a.pill(margin+i*step, y, step-gap, 100, option.label, option.value == *current, func() {
			if *current != option.value {
				*current = option.value
				a.save()
			}
		})
	}
}

func (a *App) connectionSettings() {
	var retry func()
	if !a.db.NoLive && !a.live.connected && (a.live.stopped || a.live.catchUp || a.offline) {
		retry = a.reconnect
	}
	a.top("Connection & updates", "sync", func() { a.move("settings") }, retry)
	status := a.liveStatus()
	if !a.db.NoLive && a.live.reason != "" {
		status += "   ·   " + a.live.reason
	}
	a.label(margin, 220, -29, a.fit(status, -29, space), secondary)
	a.settingSwitch(267, "Live updates", "Receive messages while Discodle is open.", "bolt", !a.db.NoLive, func() {
		a.setLiveEnabled(a.db.NoLive)
	})
	a.settingSwitch(432, "Connect after unlock", "Refresh after unlocking your offline copy.", "lock", !a.db.UnlockOffline, func() {
		a.db.UnlockOffline = !a.db.UnlockOffline
		a.save()
	})
	a.fill(margin, 603, space, 2, light)
	a.text(margin, 694, -37, "Group live updates")
	a.label(margin, 750, 30, "Longer delays combine more changes in one E-Ink refresh.", secondary)
	a.updateChoices(797, &a.db.BatchMS,
		updateChoice{"Fast · 0.3 s", 300}, updateChoice{"Balanced · 0.7 s", 0}, updateChoice{"Quiet · 3 s", 3000})
	a.text(margin, 1020, -37, "Sync without live updates")
	if a.db.NoLive {
		a.label(margin, 1076, 30, "Only on the newest page while Discodle is visible.", secondary)
		a.updateChoices(1123, &a.db.Minutes,
			updateChoice{"Manual", 0}, updateChoice{"1 min", 1}, updateChoice{"5 min", 5},
			updateChoice{"15 min", 15}, updateChoice{"30 min", 30})
	} else {
		a.label(margin, 1076, 30, "Only if Live disconnects, on the newest chat page.", secondary)
		a.updateChoices(1123, &a.db.Minutes, updateChoice{"15 sec", 0},
			updateChoice{"Manual", -1}, updateChoice{"1 min", 1}, updateChoice{"5 min", 5},
			updateChoice{"15 min", 15}, updateChoice{"30 min", 30})
	}
	a.settingsFooter()
}

func (a *App) listSettings() {
	a.top("Servers & DMs", "", func() { a.move("settings") }, nil)
	a.text(margin, 258, -37, "Server order")
	a.label(margin, 314, 30, "Discord order keeps servers from the same folder together.", secondary)
	const w = (space - 16) / 2
	for i, label := range []string{"Discord order", "A–Z"} {
		alpha := i == 1
		a.pill(margin+i*(w+16), 360, w, 100, label, a.db.AlphaGuilds == alpha, func() {
			if a.db.AlphaGuilds == alpha {
				return
			}
			a.db.AlphaGuilds, a.selectedServerPage = alpha, 0
			if a.returnTo == "guilds" {
				a.index = 0
			}
			a.save()
		})
	}
	a.text(margin, 585, -37, "Direct message order")
	a.label(margin, 641, 30, "Recent activity puts the latest conversations first.", secondary)
	for i, label := range []string{"Recent activity", "A–Z"} {
		alpha := i == 1
		a.pill(margin+i*(w+16), 687, w, 100, label, a.db.AlphaDMs == alpha, func() {
			if a.db.AlphaDMs == alpha {
				return
			}
			a.db.AlphaDMs = alpha
			if a.returnTo != "guilds" && a.server.ID == "dm" {
				a.index = 0
			}
			a.save()
		})
	}
	a.fill(margin, 882, space, 2, light)
	a.settingSwitch(955, "DM previews", "Show a snippet of the latest cached message.", "chat", !a.db.HidePreviews, func() {
		a.db.HidePreviews = !a.db.HidePreviews
		a.save()
	})
	a.label(margin, 1192, 30, "These choices do not change the order on other devices.", secondary)
	a.settingsFooter()
}
