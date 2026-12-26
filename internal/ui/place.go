package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"

	"discodle/internal/client"
	"discodle/internal/zone"
)

// Where the reader is, in two respects. The time zone is the one chosen here,
// or else the Kindle's, or else the one the Discord account uses. Few Kindles
// have a zone: until someone picks one under Device time, their clock says
// UTC, and so did every message. The language follows the same order.
type place struct {
	known    bool // SetDevice was called; tests leave everything alone
	locale   string
	zone     *time.Location
	language string // chosen here: "en", "zh-TW", or "" for automatic
	file     string // remembers language for the pages before the vault opens
}

// SetDevice tells the reader what the Kindle itself is set to. It is called
// again whenever the window comes back, since either can have been changed.
func (a *App) SetDevice(locale string, zone *time.Location) {
	a.place.known, a.place.locale, a.place.zone = true, locale, zone
	a.settle()
}

func traditional(locale string) bool {
	l := strings.ToLower(strings.ReplaceAll(locale, "_", "-"))
	if !strings.HasPrefix(l, "zh") {
		return false
	}
	for _, region := range []string{"hant", "-tw", "-hk", "-mo"} {
		if strings.Contains(l, region) {
			return true
		}
	}
	return false
}

func (a *App) language() string {
	switch {
	case a.place.language != "":
		return a.place.language
	case traditional(a.place.locale), traditional(a.db.Home.Locale):
		return "zh-TW"
	}
	return "en"
}

// zoneSource also says where the zone comes from.
func (a *App) zoneSource() (*time.Location, string) {
	if loc := zone.Parse(a.db.Zone); loc != nil {
		return loc, tr("Chosen here")
	}
	if a.place.zone != nil {
		return a.place.zone, tr("From this Kindle")
	}
	if loc := zone.Parse(a.db.Home.Zone); loc != nil {
		return loc, tr("From your Discord account")
	}
	return nil, tr("Not known yet. Choose one below.")
}

// settle applies the language and the zone, and lays out again what was
// measured or worded with the old ones.
func (a *App) settle() {
	if !a.place.known {
		return
	}
	var words *catalog
	if a.language() == "zh-TW" {
		words = &zhTW
	}
	loc, _ := a.zoneSource()
	if tongue.Load() == words && sameZone(wallZone.Load(), loc) {
		return
	}
	tongue.Store(words)
	wallZone.Store(loc)
	a.layer = keyLayer{}
	a.relayout()
}

// sameZone compares what two zones say, today and half a year from now. A zone
// that is read again is another object with the same rules.
func sameZone(a, b *time.Location) bool {
	if a == nil || b == nil {
		return a == b
	}
	for _, t := range []time.Time{time.Now(), time.Now().AddDate(0, 6, 0)} {
		_, x := t.In(a).Zone()
		if _, y := t.In(b).Zone(); x != y {
			return false
		}
	}
	return a.String() == b.String()
}

// needsHome is true while the Discord account has a say in the zone or the
// language. Its settings are read together with the server order.
func (a *App) needsHome() bool {
	return a.place.known && (a.db.Zone == "" && a.place.zone == nil || a.place.language == "" && !traditional(a.place.locale))
}

func (a *App) learnHome(p client.Place) {
	if p.Zone != "" && zone.Parse(p.Zone) == nil {
		p.Zone = ""
	}
	if p != (client.Place{}) {
		a.db.Home = home{Locale: p.Locale, Zone: p.Zone}
		a.settle()
	}
}

const languageFile = "language"

// loadLanguage reads the one choice that has to be known before the encrypted
// copy is open. The file holds nothing else.
func (a *App) loadLanguage(dir string) {
	a.place.file = filepath.Join(dir, languageFile)
	info, err := os.Lstat(a.place.file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16 {
		return
	}
	data, _ := os.ReadFile(a.place.file)
	switch s := string(bytes.TrimSpace(data)); s {
	case "en", "zh-TW":
		a.place.language = s
	}
}

func (a *App) chooseLanguage(code string) {
	if a.place.language == code {
		return
	}
	a.place.language = code
	a.place.known = true
	a.settle()
	a.full = true
	var err error
	if code == "" {
		err = os.Remove(a.place.file)
		if os.IsNotExist(err) {
			err = nil
		}
	} else if err = os.MkdirAll(filepath.Dir(a.place.file), 0700); err == nil {
		err = os.WriteFile(a.place.file, []byte(code+"\n"), 0600)
	}
	if err != nil {
		a.notice = "Could not remember the language."
	}
}

// languageButton sits on the pages before the settings can be reached.
func (a *App) languageButton(cx, cy int) {
	name, code := "中文", "zh-TW"
	if a.language() == "zh-TW" {
		name, code = "English", "en"
	}
	w := a.width(name, -29) + 88
	a.round(cx-w/2, cy-34, w, 68, 34, mist)
	a.icon("globe", cx-w/2+36, cy, 32, black)
	a.text(cx-w/2+62, cy+11, -29, name)
	a.hit(cx-w/2-8, cy-44, w+16, 88, func() { a.chooseLanguage(code) })
}

// cities stand for their zones in the picker, from west to east.
var cities = []struct{ name, zone string }{
	{"Honolulu", "Pacific/Honolulu"}, {"Anchorage", "America/Anchorage"}, {"Los Angeles", "America/Los_Angeles"},
	{"Denver", "America/Denver"}, {"Chicago", "America/Chicago"}, {"New York", "America/New_York"},
	{"Halifax", "America/Halifax"}, {"São Paulo", "America/Sao_Paulo"}, {"Azores", "Atlantic/Azores"},
	{"London", "Europe/London"}, {"Lagos", "Africa/Lagos"}, {"Paris", "Europe/Paris"},
	{"Cairo", "Africa/Cairo"}, {"Helsinki", "Europe/Helsinki"},
	{"Istanbul", "Europe/Istanbul"}, {"Moscow", "Europe/Moscow"}, {"Dubai", "Asia/Dubai"},
	{"Karachi", "Asia/Karachi"}, {"New Delhi", "Asia/Kolkata"}, {"Dhaka", "Asia/Dhaka"},
	{"Yangon", "Asia/Yangon"}, {"Bangkok", "Asia/Bangkok"}, {"Jakarta", "Asia/Jakarta"},
	{"Taipei", "Asia/Taipei"}, {"Hong Kong", "Asia/Hong_Kong"}, {"Shanghai", "Asia/Shanghai"},
	{"Singapore", "Asia/Singapore"}, {"Manila", "Asia/Manila"},
	{"Perth", "Australia/Perth"}, {"Tokyo", "Asia/Tokyo"}, {"Seoul", "Asia/Seoul"},
	{"Adelaide", "Australia/Adelaide"}, {"Sydney", "Australia/Sydney"}, {"Auckland", "Pacific/Auckland"},
	{"UTC", "UTC"},
}

func zoneName(id string) string {
	for _, c := range cities {
		if c.zone == id {
			return tr(c.name)
		}
	}
	return strings.ReplaceAll(id[strings.LastIndexByte(id, '/')+1:], "_", " ")
}

func (a *App) placeSettings() {
	a.top(tr("Language & time"), "", func() { a.move("settings") }, nil)
	a.text(margin, 258, -37, tr("Language"))
	a.label(margin, 314, 30, tr("Automatic follows this Kindle, then your Discord account."), secondary)
	const w = (space - 32) / 3
	for i, c := range []struct{ label, code string }{{tr("Automatic"), ""}, {"English", "en"}, {"繁體中文", "zh-TW"}} {
		a.pill(margin+i*(w+16), 360, w, 100, c.label, a.place.language == c.code, func() { a.chooseLanguage(c.code) })
	}
	a.fill(margin, 545, space, 2, light)
	a.text(margin, 640, -37, tr("Time zone"))
	loc, source := a.zoneSource()
	now := time.Now()
	name, _ := now.Zone()
	if loc != nil {
		if name = zoneName(loc.String()); loc.String() == "Kindle" {
			_, offset := now.In(loc).Zone()
			name = zone.Fixed(offset / 60).String()
		}
	}
	a.label(margin, 696, 30, a.fit(source, 30, space), secondary)
	a.round(margin, 742, space, 176, 30, mist)
	a.icon("clock", margin+74, 830, 72, black)
	a.text(margin+142, 851, -58, clock(now))
	a.label(margin+142+a.width("00:00", -58)+38, 848, 34, a.fit(name+"   ·   "+date(now), 34, 600), secondary)
	a.pill(margin, 960, space, 102, tr("Choose a time zone"), true, func() { a.zonePage = a.zonePageOf(); a.move("zones") })
	for i, line := range []string{
		tr("This changes only the times shown in Discodle."),
		tr("The Kindle's own clock stays as it is."),
	} {
		a.label(margin, 1138+i*48, 30, line, secondary)
	}
	a.settingsFooter()
}

const zoneRows = 9

func (a *App) zonePageOf() int {
	for i, c := range cities {
		if c.zone == a.db.Zone {
			return (i + 1) / (2 * zoneRows)
		}
	}
	return 0
}

func (a *App) zonesView() {
	a.top(tr("Time zone"), "", func() { a.move("place") }, nil)
	now := time.Now()
	const w, h = (space - 20) / 2, 118
	per := 2 * zoneRows
	pages := (len(cities) + per) / per
	a.zonePage = max(0, min(a.zonePage, pages-1))
	for i := a.zonePage * per; i < min(len(cities)+1, (a.zonePage+1)*per); i++ {
		at := i - a.zonePage*per
		x, y := margin+at%2*(w+20), 172+at/2*h
		id, name, stamp := "", tr("Automatic"), ""
		if i > 0 {
			c := cities[i-1]
			id, name = c.zone, tr(c.name)
			if loc := zone.Parse(c.zone); loc != nil {
				stamp = now.In(loc).Format("15:04")
			}
		}
		bg, fg, dim := uint8(mist), uint8(black), uint8(secondary)
		if a.db.Zone == id {
			bg, fg, dim = black, white, light
		}
		a.round(x, y, w, h-16, 28, bg)
		a.label(x+30, y+63, -32, a.fit(name, -32, w-160), fg)
		a.label(x+w-30-a.width(stamp, 31), y+63, 31, stamp, dim)
		a.hit(x-6, y-6, w+12, h-4, func() {
			a.db.Zone = id
			a.settle()
			a.save()
			a.move("place")
		})
	}
	var prev, next func()
	if a.zonePage > 0 {
		prev = func() { a.zonePage-- }
	}
	if a.zonePage+1 < pages {
		next = func() { a.zonePage++ }
	}
	a.fill(margin, 1312, space, 2, light)
	a.pager(27, 1018, 1374, false, fmtPages(a.zonePage, pages), prev, next)
}

// chatSettings holds what concerns writing and reading in a conversation.
func (a *App) chatSettings() {
	a.top(tr("Chat"), "", func() { a.move("settings") }, nil)
	a.settingSwitch(190, tr("Show who is typing"), tr("Under the conversation you have open."), "chat", !a.db.NoTyping, func() {
		a.db.NoTyping = !a.db.NoTyping
		a.typing = nil
		a.save()
	})
	a.settingSwitch(345, tr("Show that I am typing"), tr("Others see it while you write, as in Discord."), "edit", !a.db.QuietTyping, func() {
		a.db.QuietTyping = !a.db.QuietTyping
		a.save()
	})
	a.settingSwitch(500, tr("Notify people I reply to"), tr("You can also change this while writing."), "bell", a.db.PingReplies, func() {
		a.db.PingReplies = !a.db.PingReplies
		a.save()
	})
	a.fill(margin, 662, space, 2, light)
	a.settingSwitch(706, tr("Profile pictures"), tr("Download visible avatars and server icons."), "image", !a.db.HideIcons, func() {
		a.db.HideIcons = !a.db.HideIcons
		a.save()
	})
	a.fill(margin, 868, space, 2, light)
	a.settingRow(912, tr("Reading & drafts"), tr("Message text size and offline drafts."), "edit", a.openReading)
	for i, line := range []string{
		tr("Only people you pick from the list after @ are notified."),
		tr("A name you type out by hand stays plain text."),
	} {
		a.label(margin, 1130+i*50, 30, line, secondary)
	}
	a.settingsFooter()
}
