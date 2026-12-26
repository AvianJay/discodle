package ui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"discodle/internal/client"
)

// A pick is one line of the list above the text box: a person, role or
// channel while a mention is being written, or a command after a slash.
type pick struct {
	title, sub string
	user       *client.User
	icon       string
	stand      stand
	cmd        *client.Command
}

const (
	pickHeight = 84
	maxPicks   = 400
)

// token is the mention or command being written at the caret: its first
// character, and what follows it so far.
func (a *App) token() (kind byte, name string) {
	s := a.draft
	if s == "" || a.field != "draft" {
		return 0, ""
	}
	if s[0] == '/' && a.editing == "" && a.reply == "" && a.canCommand() && !strings.Contains(s, "\n") && len(s) < 80 {
		return '/', s[1:]
	}
	at := strings.LastIndexAny(s, "@#")
	if at < 0 || len(s)-at > 64 || strings.IndexFunc(s[at+1:], unicode.IsSpace) >= 0 {
		return 0, ""
	}
	if before, _ := utf8.DecodeLastRuneInString(s[:at]); at > 0 && before < 0x80 && (wordByte(byte(before)) || before == '<') {
		return 0, "" // An address, or a mention typed out by hand.
	}
	return s[at], s[at+1:]
}

// fits ranks a name against what was typed: 2 if it starts so, 1 if some
// word in it does or a longer piece appears anywhere, 0 if not at all.
func fits(name, typed string) int {
	name, typed = strings.ToLower(name), strings.ToLower(typed)
	switch at := strings.Index(name, typed); {
	case at == 0:
		return 2
	case at < 0:
		return 0
	case !wordByte(name[at-1]) || len(typed) > 2:
		return 1
	}
	return 0
}

func (a *App) picks() []pick {
	kind, name := a.token()
	var best, rest []pick
	offer := func(rank int, p pick) {
		switch rank {
		case 2:
			best = append(best, p)
		case 1:
			rest = append(rest, p)
		}
	}
	switch kind {
	case '@':
		for _, u := range a.whoIsHere() {
			offer(max(fits(u.Display(), name), fits(u.Username, name), fits(u.Name, name)), personPick(u))
		}
		if g := a.guilds[a.guildHere()]; g != nil && name != "" {
			for _, r := range g.Roles {
				if r.Mention && r.ID != g.ID {
					offer(fits(r.Name, name), rolePick(r))
				}
			}
		}
	case '#':
		if a.server.ID != "dm" {
			for _, r := range a.db.Rooms[a.server.ID] {
				offer(fits(r.Name, name), roomPick(r))
			}
		}
	case '/':
		for i := range a.commands() {
			c := &a.commands()[i]
			if c.Kind == client.SlashCommand {
				offer(fits(c.Title[1:], name), commandPick(c))
			}
		}
	}
	best = append(best, rest...)
	return best[:min(len(best), maxPicks)]
}

func personPick(u client.User) pick {
	return pick{title: u.Display(), sub: "@" + u.Username, user: &u,
		stand: stand{Text: "@" + u.Display(), Wire: "<@" + u.ID + ">", User: u.ID}}
}
func rolePick(r client.Role) pick {
	return pick{title: "@" + r.Name, sub: tr("Role"), icon: "at",
		stand: stand{Text: "@" + r.Name, Wire: "<@&" + r.ID + ">", Role: r.ID}}
}
func roomPick(r client.Item) pick {
	return pick{title: r.Name, sub: r.Category, icon: roomIcon(r), stand: stand{Text: "#" + r.Name, Wire: "<#" + r.ID + ">"}}
}
func commandPick(c *client.Command) pick {
	sub := c.AppName
	if c.About != "" {
		sub += "   ·   " + c.About
	}
	return pick{title: c.Title, sub: sub, icon: "bolt", cmd: c}
}

// whoIsHere is everyone worth offering, without this account itself.
func (a *App) whoIsHere() []client.User {
	list := a.people()
	if a.server.ID == "dm" && !a.room.Group && a.room.OwnerID != "" {
		list = append(list, a.person(a.room.OwnerID))
	}
	seen := map[string]bool{a.db.AccountID: true}
	return slices.DeleteFunc(list, func(u client.User) bool {
		again := seen[u.ID] || u.Username == ""
		seen[u.ID] = true
		return again
	})
}

// written runs after every change of the text. It looks up what the list
// above it needs: people by name over Live, roles and commands once.
func (a *App) written() {
	a.pickPage = 0
	kind, name := a.token()
	switch kind {
	case '@':
		a.findPeople(name)
		if guild := a.guildHere(); guild != "" && a.guilds[guild] == nil {
			a.wantRoles = guild
		}
	case '/':
		if _, asked := a.cmds[a.commandScope()]; !asked && (a.task == nil || a.task.quiet()) && a.held == nil {
			a.loadCommands()
		}
	}
	a.shareTyping(kind == '/')
}

// findPeople asks the server for members by name. Without Live, those who
// wrote in the conversation are all there is to choose from.
func (a *App) findPeople(name string) {
	guild := a.guildHere()
	if guild == "" || name == "" || name == a.found.name || !a.live.connected || a.live.stream == nil {
		return
	}
	a.found.name, a.found.nonce = name, client.Nonce()
	a.live.stream.Search(guild, name, a.found.nonce)
}

// foundPeople takes the answer in. It reports whether a list on display can
// have changed.
func (a *App) foundPeople(e client.LiveEvent) bool {
	if e.Nonce == "" || e.Nonce != a.found.nonce {
		return false
	}
	for _, u := range e.People {
		if !slices.ContainsFunc(a.found.people, func(old client.User) bool { return old.ID == u.ID }) {
			a.found.people = append(a.found.people, u)
		}
	}
	if n := len(a.found.people); n > 60 {
		a.found.people = slices.Clone(a.found.people[n-60:])
	}
	if a.screen == "argument" {
		return len(e.People) > 0
	}
	kind, _ := a.token()
	return a.screen == "compose" && kind == '@' && len(e.People) > 0
}

// loadingPicks is true while a command list is on its way.
func (a *App) loadingPicks() bool {
	kind, _ := a.token()
	_, loaded := a.cmds[a.commandScope()]
	return kind == '/' && !loaded && a.busy != "" && a.busy != "auto"
}

// pickList draws as many as fit between two heights, with arrows beside them
// when there are more.
func (a *App) pickList(list []pick, top, bottom int, take func(pick)) {
	per := max(1, (bottom-top)/pickHeight)
	pages := (len(list) + per - 1) / per
	a.pickPage = max(0, min(a.pickPage, pages-1))
	width := space
	if pages > 1 {
		width -= 96
		var up, down func()
		if a.pickPage > 0 {
			up = func() { a.pickPage-- }
		}
		if a.pickPage+1 < pages {
			down = func() { a.pickPage++ }
		}
		a.tool("up", 984, top+48, 42, up)
		a.tool("down", 984, max(top+154, top+per*pickHeight-50), 42, down)
	}
	for i, p := range list[a.pickPage*per : min(len(list), (a.pickPage+1)*per)] {
		y := top + i*pickHeight
		if i > 0 {
			a.fill(margin+82, y, width-82, 2, light)
		}
		if p.user != nil {
			a.avatar(*p.user, margin+4, y+13, 60)
		} else {
			a.icon(p.icon, margin+34, y+43, 42, secondary)
		}
		if p.sub == "" {
			a.text(margin+84, y+54, -33, a.fit(p.title, -33, width-90))
		} else {
			a.text(margin+84, y+40, -32, a.fit(p.title, -32, width-90))
			a.label(margin+84, y+72, 25, a.fit(p.sub, 25, width-90), secondary)
		}
		a.hit(margin-10, y+2, width+10, pickHeight-4, func() { take(p) })
	}
}

// take puts a pick into the text, or opens the command it names.
func (a *App) take(p pick) {
	if p.cmd != nil {
		a.startCommand(*p.cmd, "", "")
		return
	}
	kind, name := a.token()
	if kind == 0 || !a.commitIME() {
		return
	}
	before := a.draft
	a.draft = a.draft[:len(a.draft)-len(name)-1]
	if !a.insertStand(p.stand) {
		a.draft = before
	}
}
