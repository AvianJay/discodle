package ui

import (
	"context"
	"image"
	"slices"

	"discodle/internal/client"
)

// person is what is already known here about an account: from the open
// conversation, the DM list or an earlier search. At worst only its ID.
func (a *App) person(id string) client.User {
	best := client.User{ID: id}
	better := func(u client.User) bool {
		if u.ID == id && u.Username+u.Name != "" {
			best = u
			return true
		}
		return false
	}
	for _, p := range a.people() {
		if better(p) {
			return best
		}
	}
	for _, row := range a.db.Rooms["dm"] {
		if row.OwnerID == id {
			return client.User{ID: id, Username: row.Name, Avatar: row.Icon}
		}
	}
	for _, al := range a.alerts.list {
		if better(al.who) {
			return best
		}
	}
	return best
}

// people lists everyone who appears in the open conversation, most recent
// first, then whom a search found.
func (a *App) people() []client.User {
	var out []client.User
	seen := map[string]bool{}
	add := func(u client.User) {
		if u.ID != "" && !seen[u.ID] && u.Username+u.Name != "" {
			seen[u.ID] = true
			out = append(out, u)
		}
	}
	for _, h := range []*history{a.archive, a.db.Books[a.room.ID]} {
		if h == nil {
			continue
		}
		for i := range h.Messages {
			m := &h.Messages[i]
			if m.WebhookID == "" {
				add(m.Author)
			}
			for _, u := range m.Mentions {
				add(u)
			}
			if m.Reply != nil {
				add(m.Reply.Author)
			}
			if m.Interaction != nil && m.Interaction.User != nil {
				add(*m.Interaction.User)
			}
		}
	}
	for _, u := range a.found.people {
		add(u)
	}
	return out
}

func (a *App) roomNamed(id string) (guild string, row client.Item, ok bool) {
	guilds := []string{a.server.ID}
	for guild := range a.db.Rooms {
		guilds = append(guilds, guild)
	}
	for _, guild := range guilds {
		for _, row := range a.db.Rooms[guild] {
			if row.ID == id {
				return guild, row, true
			}
		}
	}
	return "", client.Item{}, false
}

// nameOf serves mentions that the post itself does not explain; see paper.
func (a *App) nameOf(kind byte, guild, id string) string {
	switch kind {
	case '#':
		if _, row, ok := a.roomNamed(id); ok {
			return row.Name
		}
		return a.otherRooms[id]
	case '@':
		if u := a.person(id); u.Username+u.Name != "" {
			return u.Display()
		}
		if id == a.db.AccountID {
			return tr("you")
		}
	case '&':
		if guild == "" {
			guild = a.server.ID
		}
		if g := a.guilds[guild]; g != nil {
			for _, r := range g.Roles {
				if r.ID == id {
					return r.Name
				}
			}
		} else if a.db.Roles[id] == "" && guild != "dm" && len(a.unnamed) < 50 {
			a.wantRoles = guild
			a.unnamed = append(a.unnamed, id)
		}
		return a.db.Roles[id]
	}
	return ""
}

const maxRoleNames = 200 // in the encrypted copy

// learnGuild keeps what a server says about itself for this visit. The names
// of its roles are kept in the encrypted copy too, once a post needs one.
func (a *App) learnGuild(id string, g *client.Guild) {
	if a.guilds == nil {
		a.guilds = map[string]*client.Guild{}
	}
	if len(a.guilds) >= 6 {
		clear(a.guilds)
	}
	a.guilds[id] = g
	if g == nil {
		return
	}
	for i := range a.db.Servers {
		if s := &a.db.Servers[i]; s.ID == id && g.Name != "" {
			s.Name, s.Icon = g.Name, g.Icon
		}
	}
}

// fetchRoles looks up role names once per server and visit, and only after a
// post on display mentioned a role that nothing here knows.
func (a *App) fetchRoles() {
	guild, missing := a.wantRoles, a.unnamed
	a.wantRoles, a.unnamed = "", nil
	if guild == "" || a.offline || a.hidden || a.db.Session == "" || a.busy != "" || a.held != nil || !a.online() {
		return
	}
	if _, asked := a.guilds[guild]; asked {
		return
	}
	a.start(task{label: "auto"}, func(_ context.Context, api *client.Client) func() {
		g, err := api.Guild(guild)
		return func() {
			a.learnGuild(guild, g)
			if err != nil {
				return // The mention keeps its number. Nothing else depends on it.
			}
			if a.db.Roles == nil || len(a.db.Roles) > maxRoleNames {
				a.db.Roles = map[string]string{}
			}
			for _, r := range g.Roles {
				if slices.Contains(missing, r.ID) {
					a.db.Roles[r.ID] = r.Name
				}
			}
			a.relayout()
			a.planLiveSave()
		}
	})
}

// mark is a small label after a name: the kind of account, or the server tag
// some people wear.
type mark struct {
	text  string
	badge *image.Gray
	solid bool
	check bool
	width int
}

func (a *App) marks(u client.User, hook bool) []mark {
	var out []mark
	if u.System {
		out = append(out, mark{text: tr("SYSTEM"), solid: true, check: true})
	} else if u.Bot || hook {
		out = append(out, mark{text: tr("BOT"), solid: true, check: u.Verified()})
	}
	if t, ok := u.Tag(); ok {
		out = append(out, mark{text: a.fit(t.Text, -22, 120), badge: a.tagImage(t)})
	}
	for i := range out {
		m := &out[i]
		m.width = a.width(m.text, -22) + 20
		if m.check || !m.solid {
			m.width += 26
		}
	}
	return out
}

func marksWidth(list []mark) (w int) {
	for _, m := range list {
		w += m.width + 10
	}
	return w
}

// drawMarks returns where it stopped.
func (a *App) drawMarks(x, base int, list []mark) int {
	const h = 34
	y := base - 27
	for _, m := range list {
		tone, left := uint8(black), x+10
		if m.solid {
			a.round(x, y, m.width, h, 9, secondary)
			tone = white
		} else {
			a.round(x, y, m.width, h, 9, faint)
			a.round(x+2, y+2, m.width-4, h-4, 7, white)
		}
		switch {
		case m.check:
			a.icon("check", left+9, y+h/2, 20, tone)
			left += 26
		case !m.solid && m.badge != nil:
			a.crop(m.badge, left-1, y+6, 22, 3)
			left += 26
		case !m.solid:
			a.icon("server", left+9, y+h/2, 20, secondary)
			left += 26
		}
		a.label(left, y+25, -22, m.text, tone)
		x += m.width + 10
	}
	return x
}

func (a *App) tagImage(t client.GuildTag) *image.Gray {
	if t.Badge == "" || t.Guild == "" {
		return nil
	}
	return a.picture(iconJob{key: "tag:" + t.Guild + ":" + t.Badge, tag: &t})
}

// author is the line above a post. reply adds the arrow at its end, profile
// lets the picture and the name lead to the person's page.
func (a *App) author(y int, m client.Message, reply, profile bool) {
	hook := m.WebhookID != ""
	a.avatar(m.Author, margin, y+1, 83)
	marks := a.marks(m.Author, hook)
	stamp := clock(m.Timestamp)
	who := a.fit(m.Author.Display(), -35, min(520, 920-chatX-marksWidth(marks)-a.width(stamp, 26)-37))
	a.text(chatX, y+34, -35, who)
	x := chatX + a.width(who, -35) + 14
	if len(marks) > 0 {
		x = a.drawMarks(x, y+34, marks) - 1
	}
	if reply {
		a.icon("reply", 987, y+26, 39, secondary)
		a.hit(921, y-10, 128, 91, func() { a.selected = m; a.writeNew(m.ID) })
	}
	if profile && !hook && m.Author.ID != "" {
		a.hit(margin-12, y-8, x-margin+12, 56, func() { a.showProfile(m.Author) })
		a.hit(margin-12, y+48, 100, 44, func() { a.showProfile(m.Author) })
	}
	a.label(x+9, y+33, 26, stamp, secondary)
}

// Follow the avatar gutter into the quoted author; no boxed blockquote.
func (a *App) elbow(y int, who client.User) {
	a.round(78, y+27, 35, 35, 14, faint)
	a.fill(83, y+32, 36, 33, white)
	a.fill(97, y+27, 36, 5, faint)
	a.avatar(who, chatX, y+8, 41)
}

func (a *App) quote(y int, m *client.Message) {
	r := m.Reply
	a.elbow(y, r.Author)
	who := a.fit(r.Author.Display(), -28, 238)
	a.label(207, y+39, -28, who, secondary)
	x := 225 + a.width(who, -28)
	s := tr("Attachment")
	if r.Content != "" || !ordinary(r.Type) {
		s = a.plain(&client.Message{Type: r.Type, Author: r.Author, Content: r.Content, Mentions: r.Mentions, GuildID: m.GuildID})
	}
	w := Width - x - margin
	if a.screen == "messages" && (r.ID != "" || m.Reference != nil && m.Reference.MessageID != "") {
		w -= 56
		a.icon("up", 995, y+28, 33, secondary)
		a.hit(126, y, Width-151, headGap-8, func() { a.jumpToQuote(m) })
	}
	a.label(x, y+39, 28, a.fit(s, 28, w), secondary)
}

// usedCommand says who used what, above the answer of the app.
func (a *App) usedCommand(y int, m *client.Message) {
	i := m.Interaction
	a.elbow(y, *i.User)
	who := a.fit(i.User.Display(), -28, 300)
	a.label(207, y+39, -28, who, secondary)
	x := 219 + a.width(who, -28)
	s := tr("used a command")
	switch {
	case i.Command == 4:
		s = tr("started an activity")
	case i.Name != "" && i.Command < 2:
		s = trf("used /%s", i.Name)
	case i.Name != "":
		s = trf("used %s", i.Name)
	}
	a.label(x, y+39, 28, a.fit(s, 28, Width-x-margin), secondary)
}

func (a *App) whisper(y int, m client.Message) {
	a.icon("lock", chatX+13, y+20, 25, secondary)
	s := tr("Only you can see this") + "   ·   "
	a.label(chatX+36, y+29, 26, s, secondary)
	x := chatX + 36 + a.width(s, 26)
	label := tr("Dismiss")
	a.text(x, y+29, -26, label)
	a.hit(x-20, y-8, a.width(label, -26)+40, 60, func() { a.dismiss(m.ID) })
}

// openRoom follows a channel mention, within what is listed here.
func (a *App) openRoom(id string) {
	guild, row, ok := a.roomNamed(id)
	if !ok {
		a.notice = "Not available here. Open it in Discord."
		return
	}
	if row.ID == a.room.ID && a.screen == "messages" {
		return
	}
	if guild != a.server.ID {
		a.server = a.serverNamed(guild)
		a.folded = nil
		a.filter, a.index = "", 0
	}
	a.selected = client.Message{}
	a.enter(row)
}

func (a *App) serverNamed(guild string) client.Item {
	if guild == "dm" || guild == "" {
		return dmHome
	}
	for _, s := range a.db.Servers {
		if s.ID == guild {
			return s
		}
	}
	return client.Item{ID: guild, Name: tr("Server")}
}

func (a *App) openMember(id string) { a.showProfile(a.person(id)) }
