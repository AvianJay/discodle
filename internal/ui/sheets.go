package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"discodle/internal/client"
)

// A sheet is a page about one person or one channel. It opens at once with
// what is known here, asks Discord a single time for the rest, and can be
// left at any moment. Nothing on it is written to the encrypted copy.
type sheetState struct {
	who         client.User
	profile     *client.Profile
	room        *client.Channel
	page        int
	profileFrom string // where Back leads
	infoFrom    string
	pins        pinList
}

type pinList struct {
	rows []client.Pinned
	more bool
	page int
	from string
}

const (
	pinRows   = 7
	pinHeight = 146
	maxPins   = 120
)

// guildHere is the open server's ID, or empty in a DM.
func (a *App) guildHere() string {
	if a.server.ID == "dm" {
		return ""
	}
	return a.server.ID
}

func (a *App) showProfile(u client.User) {
	if u.ID == "" {
		return
	}
	if a.screen != "profile" {
		a.sheet.profileFrom = a.screen
	}
	a.sheet.who, a.sheet.profile, a.sheet.page = u, nil, 0
	a.move("profile")
	a.loadProfile()
}

func (a *App) loadProfile() {
	id, guild := a.sheet.who.ID, a.guildHere()
	known := a.guilds[guild] != nil
	a.read("Loading profile…", func(_ context.Context, api *client.Client) func() {
		p, err := api.Profile(id, guild)
		var g *client.Guild
		if err == nil && p.Member != nil && len(p.Member.Roles) > 0 && !known {
			g, _ = api.Guild(guild) // Without it the roles just have no names.
		}
		return func() {
			switch {
			case errors.Is(err, client.ErrDenied):
				a.notice = "Discord does not show you this profile."
				return
			case err != nil:
				a.fail(err)
				return
			}
			a.offline = false
			if g != nil {
				a.learnGuild(guild, g)
			}
			who := p.User.User
			if p.Member != nil && p.Member.Nick != "" {
				who.Member = &client.Member{Nick: p.Member.Nick}
			}
			a.sheet.who, a.sheet.profile = who, p
		}
	})
}

// fact is one labelled paragraph. An empty one is left out.
func (d *document) fact(label, text string) {
	if text != "" {
		d.gap(20)
		d.title(label, 26, true)
		d.words(text, 33)
	}
}

// words is plain text. Whatever looks like markup in it stays as it is.
func (d *document) words(s string, size int) {
	a := d.a
	for _, row := range a.lines(s, size, docWidth-32*min(3, d.indent)) {
		d.add(size+15, false, func(x, y, _ int) { a.text(x, y+size, size, row) })
	}
}

// sheetBody draws one page of facts below the head and the way to turn it.
func (a *App) sheetBody(d *document, top int) {
	const bottom = 1186
	pages := d.pages(bottom - top)
	a.sheet.page = min(a.sheet.page, len(pages)-1)
	y := top
	for _, b := range pages[a.sheet.page] {
		b.paint(margin+32*b.indent, y, docWidth-32*b.indent)
		y += b.height
	}
	var prev, next func()
	if a.sheet.page > 0 {
		prev = func() { a.sheet.page-- }
	}
	if a.sheet.page+1 < len(pages) {
		next = func() { a.sheet.page++ }
	}
	a.fill(margin, 1196, space, 2, light)
	if a.feedback() != "" {
		a.noticeAt(536, 1258, space)
	} else if len(pages) > 1 {
		a.pager(margin, space, 1247, false, fmtPages(a.sheet.page, len(pages)), prev, next)
	}
}

type button struct {
	label string
	run   func()
}

// buttonRow shares the width at the foot of a page. The first one stands out.
func (a *App) buttonRow(y int, list ...button) {
	const gap = 18
	step := (space + gap) / max(1, len(list))
	for i, b := range list {
		a.pill(margin+i*step, y, step-gap, 98, a.fit(b.label, -32, step-gap-40), i == 0, b.run)
	}
}

func (a *App) dmWith(id string) (client.Item, bool) {
	for _, row := range a.db.Rooms["dm"] {
		if row.OwnerID == id {
			return row, true
		}
	}
	return client.Item{}, false
}

func (a *App) profileView() {
	s := &a.sheet
	a.top(tr("Profile"), "sync", func() { a.move(s.profileFrom) }, a.loadProfile)
	u, p := s.who, s.profile
	img := a.headIcon(client.Item{OwnerID: u.ID, Icon: u.Avatar})
	if img != nil {
		a.crop(img, margin, 176, 156, 78)
	} else {
		a.avatar(client.User{ID: u.ID, Username: u.Username}, margin, 176, 156)
	}
	marks := a.marks(u, false)
	name := a.fit(u.Display(), -46, 1030-226-marksWidth(marks)-14)
	if u.Username+u.Name == "" {
		name = tr("Unknown account")
	}
	a.text(226, 232, -46, name)
	a.drawMarks(226+a.width(name, -46)+18, 230, marks)
	line := ""
	if u.Username != "" {
		line = "@" + u.Username
	}
	about := client.About{}
	if p != nil {
		about = p.About
		if p.Here != nil {
			about.Pronouns = first(p.Here.Pronouns, about.Pronouns)
			about.Bio = first(p.Here.Bio, about.Bio)
		}
		if about.Pronouns != "" {
			line += "   ·   " + about.Pronouns
		}
	}
	a.label(227, 284, 31, a.fit(line, 31, 803), secondary)
	if u.ID == a.db.AccountID {
		a.label(227, 327, 28, tr("This is you."), secondary)
	}
	d := &document{a: a, m: &client.Message{GuildID: a.guildHere()}, budget: 8000}
	if about.Bio != "" {
		d.markdown(about.Bio, 33)
	}
	if p != nil {
		if m := p.Member; m != nil {
			var here []string
			if m.Joined != nil {
				here = append(here, trf("Joined %s", longDate(*m.Joined)))
			}
			if m.Boosts != nil {
				here = append(here, trf("Boosting since %s", longDate(*m.Boosts)))
			}
			d.fact(a.server.Name, strings.Join(here, "\n"))
			d.fact(tr("Roles"), a.roleNames(a.guildHere(), m.Roles))
		}
	}
	if at := client.Created(u.ID); !at.IsZero() {
		d.fact(tr("On Discord since"), longDate(at))
	}
	if p != nil {
		var badges, servers, links []string
		for _, b := range p.Badges {
			badges = append(badges, b.Description)
		}
		for _, g := range p.Guilds {
			for _, s := range a.db.Servers {
				if s.ID == g.ID {
					servers = append(servers, s.Name)
				}
			}
		}
		for _, c := range p.Accounts {
			links = append(links, c.Type+": "+c.Name)
		}
		d.fact(tr("Badges"), strings.Join(badges, "   ·   "))
		d.fact(tr("Servers you share"), strings.Join(servers, "   ·   "))
		if p.Friends > 0 {
			d.fact(tr("Friends you share"), fmt.Sprint(p.Friends))
		}
		d.fact(tr("Connections"), strings.Join(links, "   ·   "))
	}
	a.sheetBody(d, 356)
	var row []button
	if u.ID != a.db.AccountID && !u.System {
		if a.room.ID != "" && a.canPost() {
			row = append(row, button{tr("Mention"), func() { a.mentionTo(u) }})
		}
		if dm, ok := a.dmWith(u.ID); ok && dm.ID != a.room.ID {
			row = append(row, button{tr("Message"), func() {
				a.server, a.folded, a.filter, a.index = dmHome, nil, "", 0
				a.enter(dm)
			}})
		}
		if a.canCommand() {
			row = append(row, button{tr("Apps"), func() { a.openApps(client.MemberCommand, u.ID, u.Display()) }})
		}
	}
	a.buttonRow(1316, row...)
}

func first(names ...string) string {
	for _, s := range names {
		if s != "" {
			return s
		}
	}
	return ""
}

// roleNames lists the roles from the highest down.
func (a *App) roleNames(guild string, ids []string) string {
	g := a.guilds[guild]
	if g == nil {
		return ""
	}
	var held []client.Role
	for _, r := range g.Roles {
		if slices.Contains(ids, r.ID) {
			held = append(held, r)
		}
	}
	slices.SortStableFunc(held, func(a, b client.Role) int { return b.Position - a.Position })
	names := make([]string, len(held))
	for i, r := range held {
		names[i] = r.Name
	}
	return strings.Join(names, "   ·   ")
}

func (a *App) openInfo() {
	if a.room.ID == "" {
		return
	}
	a.sheet.room, a.sheet.page, a.sheet.infoFrom = nil, 0, a.screen
	a.move("info")
	a.loadInfo()
}

func (a *App) loadInfo() {
	id, guild := a.room.ID, a.guildHere()
	a.read("Loading info…", func(_ context.Context, api *client.Client) func() {
		ch, err := api.Channel(id)
		var g *client.Guild
		if err == nil && guild != "" {
			g, err = api.Guild(guild)
		}
		return func() {
			if g != nil {
				a.learnGuild(guild, g)
			}
			if ch != nil {
				a.sheet.room = ch
			}
			switch {
			case errors.Is(err, client.ErrDenied):
				a.notice = "Discord does not show more about this."
			case err != nil:
				a.fail(err)
			default:
				a.offline = false
			}
		}
	})
}

// abilities says in words what the permissions here come down to.
func (a *App) abilities() string {
	r := a.room
	if !r.Known() {
		return ""
	}
	list := []string{tr("read")}
	for _, p := range []struct {
		bits uint64
		name string
	}{
		{client.SendMessages, tr("post")},
		{client.AttachFiles, tr("send files")},
		{client.UseCommands, tr("use app commands")},
		{client.PinMessages | client.ManageMessages, tr("pin messages")},
		{client.ManageMessages, tr("delete other people's messages")},
	} {
		if r.Can(p.bits) && (p.bits != client.AttachFiles || r.Can(client.SendMessages)) {
			list = append(list, p.name)
		}
	}
	return strings.Join(list, tr(", "))
}

func (a *App) infoView() {
	s := &a.sheet
	dm := a.server.ID == "dm"
	title := tr("Channel info")
	if dm {
		title = tr("Conversation info")
	}
	a.top(title, "sync", func() { a.move(s.infoFrom) }, a.loadInfo)
	r := a.room
	sub := a.server.Name
	switch {
	case dm:
		a.tile(r, margin, 176, 108, true)
		sub = tr("Direct message")
		if r.Group {
			sub = tr("Group message")
		}
	default:
		a.round(margin, 176, 108, 108, 34, mist)
		a.icon("hash", margin+54, 230, 62, black)
		if r.News {
			sub = trf("Announcements  ·  %s", sub)
		}
	}
	a.text(176, 229, -43, a.fit(r.Name, -43, 854))
	a.label(177, 273, 30, a.fit(sub, 30, 853), secondary)

	d := &document{a: a, m: &client.Message{GuildID: a.guildHere()}, budget: 8000}
	if s.room != nil && s.room.Topic != "" {
		d.title(tr("Topic"), 26, true)
		d.markdown(s.room.Topic, 33)
	}
	if !dm {
		d.fact(tr("Category"), r.Category)
		if r.Slow > 0 {
			d.fact(tr("Slow mode"), trf("One message every %s", lasting(time.Duration(r.Slow)*time.Second)))
		}
		d.fact(tr("You can"), a.abilities())
	}
	if s.room != nil && r.Group {
		d.gap(20)
		d.title(trf("Members · %d", len(s.room.Recipients)+1), 26, true)
		for _, u := range s.room.Recipients {
			d.add(78, false, func(x, y, w int) {
				a.avatar(u, x, y+8, 60)
				name := a.fit(u.Display(), -32, 600)
				a.text(x+80, y+49, -32, name)
				end := a.drawMarks(x+80+a.width(name, -32)+14, y+49, a.marks(u, false))
				if u.ID == s.room.OwnerID {
					a.label(end+4, y+48, 27, tr("Owner"), secondary)
				}
				a.icon("forward", x+w-34, y+38, 36, secondary)
				a.hit(x-10, y, w+20, 78, func() { a.showProfile(u) })
			})
		}
	}
	if at := client.Created(r.ID); !at.IsZero() {
		d.fact(tr("Created"), longDate(at))
	}
	if g := a.guilds[a.guildHere()]; g != nil && !dm {
		d.gap(18)
		d.rule(true, 22)
		d.title(g.Name, 34, false)
		if g.About != "" {
			d.words(g.About, 31)
		}
		if g.Members > 0 {
			d.fact(tr("Members"), trf("%d, about %d online", g.Members, g.Online))
		}
		if g.Boosts > 0 {
			d.fact(tr("Boosts"), trf("%d · Level %d", g.Boosts, g.Level))
		}
		if at := client.Created(g.ID); !at.IsZero() {
			d.fact(tr("Server created"), longDate(at))
		}
	}
	a.sheetBody(d, 320)
	row := []button{{tr("Pinned messages"), a.openPins}}
	if dm && !r.Group && r.OwnerID != "" {
		row = append(row, button{tr("View profile"), func() { a.openMember(r.OwnerID) }})
	}
	a.buttonRow(1316, row...)
}

func (a *App) openPins() {
	a.sheet.pins = pinList{from: a.screen}
	a.move("pins")
	a.loadPins(false)
}

func (a *App) loadPins(more bool) {
	id := a.room.ID
	var before time.Time
	if rows := a.sheet.pins.rows; more && len(rows) > 0 {
		before = rows[len(rows)-1].At
	}
	a.read("Loading pinned messages…", func(_ context.Context, api *client.Client) func() {
		rows, left, err := api.Pins(id, before)
		return func() {
			s := &a.sheet.pins
			switch {
			case errors.Is(err, client.ErrDenied):
				a.notice = "Pinned messages are not visible to you."
				return
			case err != nil:
				a.fail(err)
				return
			}
			a.offline = false
			if !more {
				s.rows, s.page = nil, 0
			}
			had := len(s.rows)
			s.rows = append(s.rows, rows...)
			s.more = left && len(s.rows) < maxPins
			if more && len(s.rows) > had {
				s.page = had / pinRows
			}
		}
	})
}

func (a *App) pinsView() {
	s := &a.sheet.pins
	a.top(tr("Pinned messages"), "sync", func() { a.move(s.from) }, func() { a.loadPins(false) })
	pages := max(1, (len(s.rows)+pinRows-1)/pinRows)
	s.page = min(s.page, pages-1)
	for i, pin := range s.rows[s.page*pinRows : min(len(s.rows), (s.page+1)*pinRows)] {
		m := pin.Message
		y := 160 + i*pinHeight
		a.avatar(m.Author, margin, y+20, 84)
		stamp := shortDate(m.Timestamp)
		a.label(1030-a.width(stamp, 26), y+45, 26, stamp, secondary)
		a.text(chatX, y+46, -34, a.fit(m.Author.Display(), -34, 660))
		rows := a.lines(a.plain(&m), 31, chatW)
		for j, line := range rows[:min(2, len(rows))] {
			if j == 1 && len(rows) > 2 {
				line = a.fit(line, 31, chatW-40) + "…"
			}
			a.label(chatX, y+88+j*41, 31, line, secondary)
		}
		if i > 0 {
			a.fill(chatX, y, chatW, 2, light)
		}
		a.hit(25, y+3, Width-50, pinHeight-4, func() { a.openPost(m) })
	}
	if len(s.rows) == 0 && a.busy == "" && a.held == nil {
		a.icon("pin", 536, 520, 104, secondary)
		a.center(536, 664, -42, tr("Nothing pinned here"), black)
	}
	var prev, next func()
	if s.page > 0 {
		prev = func() { s.page--; a.move("pins") }
	}
	if s.page+1 < pages {
		next = func() { s.page++; a.move("pins") }
	} else if s.more {
		next = func() { a.loadPins(true) }
	}
	a.fill(margin, 1312, space, 2, light)
	info := fmtPages(s.page, pages)
	if s.more {
		info += "+"
	}
	a.pager(27, 1018, 1374, false, info, prev, next)
}
