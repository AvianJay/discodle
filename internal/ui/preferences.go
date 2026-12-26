package ui

import (
	"time"

	"discodle/internal/client"
)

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
		a.noticeAt(536, 1393, space)
		return
	}
	info := tr("Changes last until you close the app.")
	if a.vault != nil {
		info = tr("Preferences saved on this Kindle.")
	}
	a.center(536, 1393, 28, "Discodle "+client.Version+"   ·   "+info, secondary)
}

func (a *App) settings() {
	a.top(tr("Settings"), "power", func() { a.move(a.returnTo) }, a.leave)
	row := func(y int, name, caption, icon, screen string) {
		a.settingRow(y, name, caption, icon, func() { a.move(screen) })
	}
	a.label(margin, 193, -27, tr("MESSAGING"), secondary)
	row(212, tr("Connection & updates"), a.liveStatus(), "bolt", "connection")
	servers, dms := tr("Discord order"), tr("Recent DMs")
	if a.db.AlphaGuilds {
		servers = tr("Servers A–Z")
	}
	if a.db.AlphaDMs {
		dms = tr("DMs A–Z")
	}
	row(328, tr("Servers & DMs"), servers+"  ·  "+dms, "server", "lists")
	a.settingRow(444, tr("Notifications"), a.alertSummary(), "bell", func() { a.openNotify("settings") })
	row(560, tr("Chat"), tr("Text size, drafts, typing and replies."), "chat", "chat")
	a.fill(margin, 688, space, 2, light)
	a.label(margin, 732, -27, tr("ON THIS KINDLE"), secondary)
	language := "English"
	if a.language() == "zh-TW" {
		language = "繁體中文"
	}
	row(751, tr("Language & time"), language+"  ·  "+clock(time.Now()), "globe", "place")
	if a.vault == nil {
		row(867, tr("Save offline"), tr("Encrypt this session and its messages."), "lock", "save")
	} else {
		a.settingRow(867, tr("Clear cached messages"), tr("Keep bookmarks, drafts and the encrypted session."), "trash", func() {
			a.db.Books = map[string]*history{}
			a.db.Recent = nil
			a.newest()
			a.selected = client.Message{}
			if a.returnTo == "messages" {
				a.returnTo = "channels"
			}
			a.notice = "Cached messages cleared."
			a.save()
		})
	}
	a.shotsRow(983)
	a.settingRow(1099, tr("Refresh display"), tr("Clear lingering marks with a full refresh."), "sync", func() { a.full = true })
	row(1215, tr("Sign out"), tr("Manage this session and local data."), "power", "remove")
	a.settingsFooter()
}

func (a *App) openReading() {
	a.readingFrom = a.screen
	a.move("reading")
}

func (a *App) messageSize() int {
	switch a.db.TextSize {
	case 31, 44, 51:
		return a.db.TextSize
	}
	return textSize
}

func (a *App) resizeMessages(size int) {
	if a.messageSize() == size {
		return
	}
	// Keep an older page anchored to a post, not its old page number.
	// The call bar may take space again when we return to the chat.
	if h := a.book(); h != nil && a.page > 0 && a.page < len(h.pages) {
		if end := h.pages[a.page].end; end > 0 && end <= len(h.view) {
			a.resizeAnchor = h.view[end-1].ID
		}
	}
	a.db.TextSize = size
	a.relayout()
	a.save()
}

func (a *App) readingSettings() {
	a.top(tr("Reading & drafts"), "", func() { a.move(a.readingFrom) }, nil)
	a.text(margin, 239, -38, tr("Message text size"))
	a.label(margin, 298, 30, tr("Applies to conversations and full messages."), secondary)
	size := a.messageSize()
	for i, choice := range []updateChoice{{tr("Small"), 31}, {tr("Normal"), textSize}, {tr("Large"), 44}, {tr("Largest"), 51}} {
		a.pill(margin+i*250, 348, 238, 97, choice.label, size == choice.value, func() { a.resizeMessages(choice.value) })
	}
	a.round(margin, 495, space, 267, 30, mist)
	for i, row := range a.lines(tr("Shall we meet at the café by the station tomorrow?"), size, space-80) {
		a.text(margin+40, 578+i*(size+14), size, row)
	}
	a.fill(margin, 820, space, 2, light)
	caption := tr("Keep drafts after closing the app, in the encrypted copy.")
	if a.vault == nil {
		caption = tr("Requires Save offline in Settings.")
	}
	a.settingSwitch(845, tr("Swipe to turn pages"), tr("Swipe left for the next page or older messages."), "arrow", !a.db.NoSwipes, func() {
		a.db.NoSwipes = !a.db.NoSwipes
		a.save()
	})
	a.settingSwitch(997, tr("Save drafts offline"), caption, "lock", a.db.KeepDrafts, a.toggleDraftStorage)
	for i, line := range []string{
		tr("Back keeps one draft per conversation. The trash icon discards it."),
		tr("Drafts stay on this Kindle. They are never sent automatically."),
		tr("Tap the lightning bolt while writing for quick replies."),
	} {
		a.label(margin, 1185+i*54, 29, line, secondary)
	}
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
	a.top(tr("Connection & updates"), "sync", func() { a.move("settings") }, retry)
	status := a.liveStatus()
	if !a.db.NoLive && a.live.reason != "" {
		status += "   ·   " + a.live.reason
	}
	a.label(margin, 220, -29, a.fit(status, -29, space), secondary)
	a.settingSwitch(267, tr("Live updates"), tr("Receive messages while Discodle is open."), "bolt", !a.db.NoLive, func() {
		a.setLiveEnabled(a.db.NoLive)
	})
	a.settingSwitch(432, tr("Connect after unlock"), tr("Refresh after unlocking your offline copy."), "lock", !a.db.UnlockOffline, func() {
		a.db.UnlockOffline = !a.db.UnlockOffline
		a.save()
	})
	a.fill(margin, 603, space, 2, light)
	a.text(margin, 694, -37, tr("Group live updates"))
	a.label(margin, 750, 30, tr("Longer delays combine more changes in one E-Ink refresh."), secondary)
	a.updateChoices(797, &a.db.BatchMS,
		updateChoice{tr("Fast · 0.3 s"), 300}, updateChoice{tr("Balanced · 0.7 s"), 0}, updateChoice{tr("Quiet · 3 s"), 3000})
	a.text(margin, 1020, -37, tr("Sync without live updates"))
	minutes := []updateChoice{{tr("Manual"), 0}}
	caption := tr("Only on the newest page while Discodle is visible.")
	if !a.db.NoLive {
		minutes = []updateChoice{{trf("%d s", 15), 0}, {tr("Manual"), -1}}
		caption = tr("Only if Live disconnects, on the newest chat page.")
	}
	for _, n := range []int{1, 5, 15, 30} {
		minutes = append(minutes, updateChoice{trf("%d min", n), n})
	}
	a.label(margin, 1076, 30, caption, secondary)
	a.updateChoices(1123, &a.db.Minutes, minutes...)
	a.settingsFooter()
}

func (a *App) listSettings() {
	a.top(tr("Servers & DMs"), "", func() { a.move("settings") }, nil)
	a.text(margin, 258, -37, tr("Server order"))
	a.label(margin, 314, 30, tr("Discord order keeps servers from the same folder together."), secondary)
	const w = (space - 16) / 2
	for i, label := range []string{tr("Discord order"), "A–Z"} {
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
	a.text(margin, 585, -37, tr("Direct message order"))
	a.label(margin, 641, 30, tr("Recent activity puts the latest conversations first."), secondary)
	for i, label := range []string{tr("Recent activity"), "A–Z"} {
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
	a.settingSwitch(955, tr("DM previews"), tr("Show a snippet of the latest cached message."), "chat", !a.db.HidePreviews, func() {
		a.db.HidePreviews = !a.db.HidePreviews
		a.save()
	})
	a.label(margin, 1192, 30, tr("These choices do not change the order on other devices."), secondary)
	a.settingsFooter()
}
