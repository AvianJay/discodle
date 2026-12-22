package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"discodle/internal/client"
)

// Notifications exist only while the reader is open and Live is connected.
// The connection worker decides what notifies (see client/live_notify.go);
// this file keeps the short list, the banner and the badges. Nothing here is
// written to the vault except four preferences, and nothing is acknowledged
// on Discord: opening a conversation only clears the local entry.
const (
	maxAlerts    = 14 // two pages; one entry per conversation
	alertRows    = 7
	alertHeight  = 146
	bannerTime   = 12 * time.Second
	bannerFresh  = 2 * time.Minute // older than this is only a badge
	bannerHeight = 145             // the header it covers
	// The banner lands on the header's controls. A finger already on its way
	// to one of them must neither reach it nor open someone's conversation.
	bannerGuard = 900 * time.Millisecond
)

type alert struct {
	guild, channel, message string
	who                     client.User
	place, text             string
	posted, arrived         time.Time // the post's own time, and local receipt
	count                   int
	mention, group          bool
}

type alertState struct {
	list            []alert          // newest first
	banner          string           // conversation to announce, "" for none
	due             <-chan time.Time // armed when the banner is first painted
	ready           time.Time        // taps on the banner count from here
	page            int
	back, prefsBack string
}

// reading is true while that conversation is the one on screen, on any of its
// pages. Its own footer already says when there is new activity.
func (a *App) reading(channel string) bool {
	if a.room.ID != channel {
		return false
	}
	switch a.screen {
	case "messages", "compose", "detail", "photo", "actions", "poll", "modal", "modalEdit", "link", "pictures", "picture":
		return true
	}
	return false
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// One line of plain text: mentions and emoji resolved from the post itself,
// spoilers hidden, markup characters dropped.
func (a *App) plain(m *client.Message) string {
	s := clip(strings.Join(strings.Fields(messageText(*m)), " "), 480)
	var b strings.Builder
	for _, part := range a.inline(m, s, 0) {
		b.WriteString(part.text)
	}
	return clip(b.String(), 240)
}

func (a *App) placeName(al alert) string {
	if al.guild == "" {
		for _, row := range a.db.Rooms["dm"] {
			if row.ID == al.channel && row.Group {
				return row.Name
			}
		}
		if al.group {
			return "Group message"
		}
		return "Direct message"
	}
	place := ""
	for _, row := range a.db.Rooms[al.guild] {
		if row.ID == al.channel {
			place = "#" + row.Name
		}
	}
	for _, s := range a.db.Servers {
		if s.ID == al.guild {
			if place != "" {
				place += "  ·  "
			}
			place += s.Name
		}
	}
	if place == "" {
		return "Server mention"
	}
	return place
}

// noteAlert records a notification from the Live worker. It returns false
// when nothing changed: switched off, already on screen, or a replay.
func (a *App) noteAlert(e client.LiveEvent) bool {
	m := e.NewMessage
	if !e.Alert || m == nil || m.Author.ID == a.db.AccountID {
		return false
	}
	if e.GuildID == "" && a.db.NoDMAlerts || e.GuildID != "" && a.db.NoMentionAlerts || a.reading(e.ChannelID) {
		return false
	}
	s := &a.alerts
	al := alert{guild: e.GuildID, channel: e.ChannelID, message: m.ID, who: m.Author, text: a.plain(m),
		posted: m.Timestamp, arrived: time.Now(), count: 1, mention: e.Mention, group: e.Group}
	for i, old := range s.list {
		if old.channel != al.channel {
			continue
		}
		if !newerID(al.message, old.message) {
			return false
		}
		al.count += old.count
		al.mention = al.mention || old.mention
		s.list = append(s.list[:i], s.list[i+1:]...)
		break
	}
	al.place = a.placeName(al)
	s.list = append([]alert{al}, s.list...)
	if len(s.list) > maxAlerts {
		s.list = s.list[:maxAlerts]
	}
	if a.screen != "alerts" && !a.db.NoBanner {
		s.banner, s.due = al.channel, nil
	}
	return true
}

func (a *App) alertFor(channel string) *alert {
	for i := range a.alerts.list {
		if a.alerts.list[i].channel == channel {
			return &a.alerts.list[i]
		}
	}
	return nil
}

// alertsIn counts unread posts in one server, or in DMs for "dm".
func (a *App) alertsIn(guild string) int {
	if guild == "dm" {
		guild = ""
	}
	n := 0
	for _, al := range a.alerts.list {
		if al.guild == guild {
			n += al.count
		}
	}
	return n
}

func (a *App) alertTotal() int {
	n := 0
	for _, al := range a.alerts.list {
		n += al.count
	}
	return n
}

func (a *App) clearAlert(channel string) {
	s := &a.alerts
	for i, al := range s.list {
		if al.channel == channel {
			s.list = append(s.list[:i], s.list[i+1:]...)
			break
		}
	}
	if s.banner == channel {
		s.banner, s.due = "", nil
	}
}

func (a *App) clearAlerts() {
	a.alerts.list, a.alerts.page = nil, 0
	a.alerts.banner, a.alerts.due = "", nil
}

// dropAlerts removes one kind after its switch is turned off.
func (a *App) dropAlerts(dm bool) {
	kept := a.alerts.list[:0]
	for _, al := range a.alerts.list {
		if (al.guild == "") != dm {
			kept = append(kept, al)
		}
	}
	clear(a.alerts.list[len(kept):])
	a.alerts.list = kept
}

func (a *App) alertText(al alert, hide bool) string {
	if !hide && !a.db.NoAlertText && al.text != "" {
		return al.text
	}
	switch {
	case al.count > 1:
		return fmt.Sprintf("%d new messages", al.count)
	case al.mention && al.guild != "":
		return "Mentioned you"
	}
	return "New message"
}

// A count on a white halo, so it stays legible over artwork and gray tiles.
func (a *App) badge(cx, cy, n int) {
	label := strconv.Itoa(n)
	if n > 9 {
		label = "9+"
	}
	w := max(38, a.width(label, -24)+20)
	a.round(cx-w/2-4, cy-23, w+8, 46, 23, white)
	a.round(cx-w/2, cy-19, w, 38, 19, black)
	a.center(cx, cy+9, -24, label, white)
}

// The banner never appears over a keyboard, a form, a picture or the list
// that already shows it: a tap aimed at the header must not open something
// else, and nothing may move while the reader types.
func (a *App) bannerAlert() *alert {
	s := &a.alerts
	if s.banner == "" || a.db.NoBanner {
		return nil
	}
	switch a.screen {
	case "guilds", "channels", "messages", "detail", "settings", "connection", "lists", "notify":
	default:
		return nil
	}
	al := a.alertFor(s.banner)
	if al == nil || time.Since(al.arrived) > bannerFresh {
		s.banner, s.due = "", nil
		return nil
	}
	return al
}

func (a *App) drawBanner() {
	al := a.bannerAlert()
	if al == nil {
		return
	}
	if a.alerts.due == nil {
		a.alerts.due = time.After(bannerTime)
		a.alerts.ready = time.Now().Add(bannerGuard)
	}
	// White with a heavy outline: a solid black bar would ghost on the header
	// it uncovers twelve seconds later.
	a.fill(0, 0, Width, bannerHeight+2, white)
	a.round(14, 10, Width-28, 126, 36, black)
	a.round(18, 14, Width-36, 118, 32, white)
	a.avatar(al.who, 38, 31, 84)
	if al.count > 1 {
		a.badge(112, 41, al.count)
	}
	who := a.fit(al.who.Display(), -33, 380)
	a.text(146, 63, -33, who)
	x := 146 + a.width(who, -33) + 22
	kind := "chat"
	if al.guild != "" {
		kind = "at"
	}
	a.icon(kind, x+13, 52, 27, secondary)
	a.label(x+36, 62, 27, a.fit(al.place, 27, 930-x-36), secondary)
	a.label(146, 109, 31, a.fit(a.alertText(*al, false), 31, 784), black)
	a.icon("close", 1001, 73, 36, black)
	// Ahead of the header controls underneath, which Tap would reach first.
	open, under := *al, append([]target(nil), a.buttons...)
	a.buttons = a.buttons[:0]
	a.hit(946, 0, Width-946, bannerHeight, func() {
		if !time.Now().Before(a.alerts.ready) {
			a.alerts.banner, a.alerts.due = "", nil
		}
	})
	a.hit(0, 0, 946, bannerHeight, func() {
		if !time.Now().Before(a.alerts.ready) {
			a.openAlert(open)
		}
	})
	a.buttons = append(a.buttons, under...)
}

// BannerDue fires once, twelve seconds after a banner was first painted.
func (a *App) BannerDue() <-chan time.Time { return a.alerts.due }

// ExpireBanner reports whether the screen changed. The entry stays listed.
func (a *App) ExpireBanner() bool {
	shown := a.bannerAlert() != nil
	a.alerts.banner, a.alerts.due = "", nil
	return shown && !a.hidden
}

// openAlert goes straight to the conversation. An unknown channel needs its
// directory first, both for the name and because that list is what filters
// out threads and age-restricted channels.
func (a *App) openAlert(al alert) {
	a.alerts.banner, a.alerts.due = "", nil
	server := dmHome
	if al.guild != "" {
		server = client.Item{ID: al.guild, Name: "Server"}
		for _, s := range a.db.Servers {
			if s.ID == al.guild {
				server = s
			}
		}
	}
	enter := func(rows []client.Item) bool {
		for _, row := range rows {
			if row.ID != al.channel {
				continue
			}
			if a.server.ID != server.ID {
				a.folded = nil
			}
			a.server = server
			a.filter, a.index = "", 0
			a.selected = client.Message{}
			a.interactionState = interactionState{}
			a.modalValue, a.photo = "", nil
			a.draft, a.reply = "", ""
			a.enter(row)
			return true
		}
		return false
	}
	if enter(a.db.Rooms[server.ID]) {
		return
	}
	a.work("Opening…", func() func() {
		rows, err := a.api.Channels(server.ID)
		return func() {
			if err != nil {
				a.fail(err)
				return
			}
			a.offline = false
			a.db.directory(server.ID, rows)
			a.save()
			if !enter(rows) {
				a.clearAlert(al.channel)
				a.notice = "Not available here. Open it in Discord."
			}
		}
	})
}

func (a *App) openAlerts() {
	a.searching = false
	a.alerts.back, a.alerts.page = a.screen, 0
	a.alerts.banner, a.alerts.due = "", nil
	a.move("alerts")
}

func (a *App) openNotify(back string) {
	a.alerts.prefsBack = back
	a.move("notify")
}

func (a *App) alertsView() {
	s := &a.alerts
	a.top("Notifications", "settings", func() { a.move(s.back) }, func() { a.openNotify("alerts") })
	pages := max(1, (len(s.list)+alertRows-1)/alertRows)
	s.page = min(s.page, pages-1)
	rows := s.list[s.page*alertRows : min(len(s.list), (s.page+1)*alertRows)]
	for i, al := range rows {
		y := 168 + i*alertHeight
		a.avatar(al.who, margin, y+24, 92)
		if al.count > 1 {
			a.badge(margin+84, y+32, al.count)
		}
		stamp := al.posted.Local().Format("15:04")
		a.label(1030-a.width(stamp, 26), y+45, 26, stamp, secondary)
		a.text(158, y+47, -35, a.fit(al.who.Display(), -35, 760))
		kind := "chat"
		if al.guild != "" {
			kind = "at"
		}
		a.icon(kind, 172, y+79, 28, secondary)
		a.label(196, y+89, 28, a.fit(al.place, 28, 834), secondary)
		a.label(158, y+128, 31, a.fit(a.alertText(al, false), 31, 872), black)
		if i+1 < len(rows) {
			a.fill(158, y+alertHeight, Width-158-margin, 2, light)
		}
		a.hit(25, y+3, Width-50, alertHeight-4, func() { a.openAlert(al) })
	}
	if len(s.list) == 0 {
		a.icon("bell", 536, 520, 104, secondary)
		a.center(536, 664, -42, "No new notifications", black)
		caption := []string{"Direct messages and mentions appear here", "while Discodle is open."}
		switch {
		case a.db.NoLive:
			caption = []string{"Live updates are off. Turn them on under", "Settings → Connection & updates."}
		case a.db.NoDMAlerts && a.db.NoMentionAlerts:
			caption = []string{"Notifications are off.", "Tap the gear to choose what notifies you."}
		}
		for i, line := range caption {
			a.center(536, 733+i*48, 31, line, secondary)
		}
	} else {
		a.pill(283, 1204, 506, 92, "Clear all", false, a.clearAlerts)
	}
	var prev, next func()
	if s.page > 0 {
		prev = func() { s.page--; a.move("alerts") }
	}
	if s.page+1 < pages {
		next = func() { s.page++; a.move("alerts") }
	}
	a.fill(margin, 1312, space, 2, light)
	info := fmt.Sprintf("%d / %d", s.page+1, pages)
	if a.db.Session != "" {
		info = a.liveStatus() + "   ·   " + info
	}
	a.pager(27, 1018, 1374, false, info, prev, next)
}

func (a *App) alertSummary() string {
	var on []string
	if !a.db.NoDMAlerts {
		on = append(on, "Direct messages")
	}
	if !a.db.NoMentionAlerts {
		on = append(on, "Mentions")
	}
	switch {
	case len(on) == 0:
		return "Off"
	case a.db.NoLive:
		return "Needs Live updates"
	}
	return strings.Join(on, "  ·  ")
}

func (a *App) notifySettings() {
	a.top("Notification settings", "", func() { a.move(a.alerts.prefsBack) }, nil)
	status := "Notifying while Live is connected"
	switch {
	case a.db.NoLive:
		status = "Live updates are off  ·  nothing can notify"
	case !a.live.connected:
		status = a.liveStatus() + "  ·  waiting for Live"
	}
	a.label(margin, 220, -29, a.fit(status, -29, space), secondary)
	a.settingSwitch(267, "Direct messages", "New messages in DMs and group DMs.", "chat", !a.db.NoDMAlerts, func() {
		a.db.NoDMAlerts = !a.db.NoDMAlerts
		if a.db.NoDMAlerts {
			a.dropAlerts(true)
		}
		a.save()
	})
	a.settingSwitch(432, "Mentions", "Server posts that mention you or @everyone.", "at", !a.db.NoMentionAlerts, func() {
		a.db.NoMentionAlerts = !a.db.NoMentionAlerts
		if a.db.NoMentionAlerts {
			a.dropAlerts(false)
		}
		a.save()
	})
	a.fill(margin, 603, space, 2, light)
	a.settingSwitch(650, "Banner", "Show each one at the top for 12 seconds.", "bell", !a.db.NoBanner, func() {
		a.db.NoBanner = !a.db.NoBanner
		a.alerts.banner, a.alerts.due = "", nil
		a.save()
	})
	a.settingSwitch(815, "Message text", "Show what was said, not only who wrote.", "edit", !a.db.NoAlertText, func() {
		a.db.NoAlertText = !a.db.NoAlertText
		a.save()
	})
	a.fill(margin, 986, space, 2, light)
	for i, line := range []string{
		"Only while Discodle is open. Nothing arrives during sleep.",
		"Conversations muted on Discord stay silent here.",
		"Reading here does not mark anything as read on Discord.",
	} {
		a.label(margin, 1062+i*52, 30, line, secondary)
	}
	a.settingsFooter()
}
