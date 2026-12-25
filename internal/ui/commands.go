package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"discodle/internal/client"
)

// An app command goes out only from its own page, after a tap on Run. What
// the app answers arrives over Live: a post, one that only this account can
// see, or a form. Without Live the command still works, but the last two
// cannot be delivered here.
type commandState struct {
	cmd    client.Command
	target string // the post or person a menu command is used on
	about  string // the name of that person
	values map[string]json.RawMessage
	shown  map[string]string
	page   int
	arg    int    // the option being filled in
	text   string // what was typed for it
	advice []client.Choice
	asked  string // the nonce of the question to the app
}

// awaited is a request that Discord accepted and the app has yet to answer.
type awaited struct{ nonce, app, name string }

const (
	answerTime = 15 * time.Second
	argRows    = 7
)

// commandScope is what one list of commands is valid for.
func (a *App) commandScope() string {
	if guild := a.guildHere(); guild != "" {
		return guild
	}
	return a.room.ID
}

func (a *App) commands() []client.Command { return a.cmds[a.commandScope()] }

func (a *App) loadCommands() {
	scope, guild, room := a.commandScope(), a.server.ID, a.room.ID
	a.read("Loading commands…", func(_ context.Context, api *client.Client) func() {
		list, err := api.Commands(guild, room)
		return func() {
			if errors.Is(err, client.ErrDenied) {
				err, list = nil, nil // None here, as far as this account can see.
			}
			if err != nil {
				a.fail(err)
				return
			}
			a.offline = false
			if a.cmds == nil || len(a.cmds) > 3 {
				a.cmds = map[string][]client.Command{}
			}
			a.cmds[scope] = list
			if len(list) == 0 {
				a.notice = "No app commands here."
			}
		}
	})
}

// openApps lists the menu commands for one post or one person.
func (a *App) openApps(kind int, target, about string) {
	a.command = commandState{cmd: client.Command{Kind: kind}, target: target, about: about}
	a.appsFrom = a.screen
	a.pickPage = 0
	a.move("apps")
	if _, asked := a.cmds[a.commandScope()]; !asked {
		a.loadCommands()
	}
}

func (a *App) appsView() {
	s := &a.command
	a.top(tr("Apps"), "sync", func() { a.move(a.appsFrom) }, a.loadCommands)
	caption := tr("Commands for this post")
	if s.cmd.Kind == client.MemberCommand {
		caption = trf("Commands for %s", s.about)
	}
	a.label(margin, 214, 30, a.fit(caption, 30, space), secondary)
	var list []pick
	for i := range a.commands() {
		if c := &a.commands()[i]; c.Kind == s.cmd.Kind {
			list = append(list, commandPick(c))
		}
	}
	if len(list) > 0 {
		a.pickList(list, 250, 1230, func(p pick) { a.startCommand(*p.cmd, s.target, s.about) })
	} else if a.busy == "" && a.held == nil {
		a.icon("bolt", 536, 520, 104, secondary)
		a.center(536, 664, -42, tr("Nothing for this here"), black)
		a.center(536, 733, 31, tr("No app offers a command for it."), secondary)
	}
	a.noticeAt(536, 1300, space)
}

func (a *App) startCommand(cmd client.Command, target, about string) {
	a.clearDraft()
	a.command = commandState{cmd: cmd, target: target, about: about,
		values: map[string]json.RawMessage{}, shown: map[string]string{}}
	a.move("command")
}

func (a *App) closeCommand() {
	a.command = commandState{}
	a.move("messages")
}

func (a *App) commandView() {
	s := &a.command
	c := s.cmd
	a.top(c.Title, "", a.closeCommand, nil)
	line := trf("From %s", c.AppName)
	if s.target != "" {
		line += "   ·   " + tr("for this post")
		if c.Kind == client.MemberCommand {
			line = trf("From %s", c.AppName) + "   ·   " + trf("for %s", s.about)
		}
	}
	a.label(margin, 209, 30, a.fit(line, 30, space), secondary)
	about := a.lines(c.About, 32, space)
	for i, l := range about[:min(2, len(about))] {
		a.text(margin, 262+i*43, 32, l)
	}
	pages := max(1, (len(c.Options)+argRows-1)/argRows)
	s.page = min(s.page, pages-1)
	for i := s.page * argRows; i < min(len(c.Options), (s.page+1)*argRows); i++ {
		a.argumentRow(330+(i-s.page*argRows)*116, i)
	}
	if len(c.Options) == 0 {
		a.icon("bolt", 536, 563, 99, black)
		a.center(536, 707, 34, tr("This sends the command to the app above."), secondary)
	}
	var prev, next func()
	if s.page > 0 {
		prev = func() { s.page-- }
	}
	if s.page+1 < pages {
		next = func() { s.page++ }
	}
	if pages > 1 {
		a.pager(margin, space, 1180, false, fmtPages(s.page, pages), prev, next)
	}
	switch {
	case a.feedback() != "":
		a.noticeAt(536, 1262, space)
	case !c.Supported():
		a.center(536, 1262, 29, tr("This command needs a file. Use Discord for it."), secondary)
	case a.live.session == "":
		a.center(536, 1262, 29, tr("Live is off: private answers cannot be shown here."), secondary)
	}
	a.pill(margin, 1301, 458, 103, tr("Cancel"), false, a.closeCommand)
	a.flag(leaves)
	if c.Supported() {
		a.pill(539, 1301, 491, 103, tr("Run command"), true, a.runCommand)
	}
}

func (a *App) argumentRow(y, i int) {
	s := &a.command
	o := s.cmd.Options[i]
	name := o.Title
	if o.Required {
		name += " *"
	}
	value, set := s.shown[o.Name]
	tone := uint8(black)
	if !set {
		tone = secondary
		if value = o.About; value == "" {
			value = tr("Optional")
		}
	}
	a.round(margin, y, space, 104, 22, mist)
	a.text(margin+28, y+42, -30, a.fit(name, -30, space-140))
	a.label(margin+28, y+83, 29, a.fit(value, 29, space-140), tone)
	icon, run := "edit", func() { a.fillIn(i) }
	switch {
	case o.Type == client.OptFile:
		icon, run = "lock", nil
	case o.Type == client.OptBool:
		// Three taps go round: yes, no, not said.
		icon = map[string]string{"": "more", "true": "check", "false": "close"}[string(s.values[o.Name])]
		run = func() {
			switch string(s.values[o.Name]) {
			case "":
				s.values[o.Name], s.shown[o.Name] = json.RawMessage("true"), tr("Yes")
			case "true":
				s.values[o.Name], s.shown[o.Name] = json.RawMessage("false"), tr("No")
			default:
				delete(s.values, o.Name)
				delete(s.shown, o.Name)
			}
		}
	case len(o.Choices) > 0:
		icon = "down"
	}
	a.icon(icon, margin+space-52, y+52, 38, secondary)
	a.hit(margin, y-4, space, 112, run)
}

// fillIn opens the page for one option.
func (a *App) fillIn(i int) {
	s := &a.command
	o := s.cmd.Options[i]
	s.arg, s.text, s.advice, s.asked = i, "", nil, ""
	a.pickPage = 0
	if len(o.Choices) > 0 {
		a.move("choice")
		return
	}
	// Continue with what was typed before, but not with the title of a value
	// that came from the app's suggestions.
	if v, ok := o.Encode(s.shown[o.Name]); ok && !named(o) && string(v) == string(s.values[o.Name]) {
		s.text = s.shown[o.Name]
	}
	a.move("argument")
	a.edit("argument")
	if o.Type == client.OptInteger || o.Type == client.OptNumber {
		a.keyboard = "123"
	}
}

// named options take a person, channel or role: picked, never typed.
func named(o client.Param) bool { return o.Type >= client.OptUser && o.Type <= client.OptMention }

func (a *App) setArgument(value json.RawMessage, shown string) {
	s := &a.command
	name := s.cmd.Options[s.arg].Name
	if value == nil {
		delete(s.values, name)
		delete(s.shown, name)
	} else {
		s.values[name], s.shown[name] = value, shown
	}
	s.text, s.advice = "", nil
	a.move("command")
}

func (a *App) choiceView() {
	s := &a.command
	o := s.cmd.Options[s.arg]
	back := func() { a.move("command") }
	a.top(o.Title, "", back, nil)
	a.label(margin, 214, 30, a.fit(o.About, 30, space), secondary)
	const per = 8
	pages := (len(o.Choices) + per - 1) / per
	a.pickPage = max(0, min(a.pickPage, pages-1))
	for i, c := range o.Choices[a.pickPage*per : min(len(o.Choices), (a.pickPage+1)*per)] {
		a.choiceRow(246+i*112, string(s.values[o.Name]) == string(c.Value), c.Title, "", func() { a.setArgument(c.Value, c.Title) })
	}
	var prev, next func()
	if a.pickPage > 0 {
		prev = func() { a.pickPage-- }
	}
	if a.pickPage+1 < pages {
		next = func() { a.pickPage++ }
	}
	if pages > 1 {
		a.pager(margin, space, 1202, false, fmtPages(a.pickPage, pages), prev, next)
	}
	if !o.Required {
		a.pill(margin, 1301, space, 103, tr("Leave empty"), false, func() { a.setArgument(nil, "") })
	}
}

// candidates are the people, channels or roles that fit an option.
func (a *App) candidates(o client.Param, name string) []pick {
	var out []pick
	keep := func(p pick, names ...string) {
		for _, n := range names {
			if name == "" || fits(n, name) > 0 {
				out = append(out, p)
				return
			}
		}
	}
	if o.Type == client.OptUser || o.Type == client.OptMention {
		for _, u := range a.people() {
			keep(personPick(u), u.Display(), u.Username, u.Name)
		}
	}
	if g := a.guilds[a.guildHere()]; g != nil && (o.Type == client.OptRole || o.Type == client.OptMention) {
		for _, r := range g.Roles {
			keep(rolePick(r), r.Name)
		}
	}
	if o.Type == client.OptChannel && a.server.ID != "dm" {
		for _, r := range a.db.Rooms[a.server.ID] {
			kind := 0
			switch {
			case r.News:
				kind = 5
			case r.Stage:
				kind = 13
			case r.Voice:
				kind = 2
			}
			if len(o.ChannelTypes) == 0 || slices.Contains(o.ChannelTypes, kind) {
				keep(roomPick(r), r.Name)
			}
		}
	}
	return out[:min(len(out), maxPicks)]
}

func (a *App) argumentView() {
	s := &a.command
	o := s.cmd.Options[s.arg]
	accept := a.acceptArgument
	if named(o) {
		accept = nil
	}
	a.top(o.Title, "check", func() { a.move("command") }, accept)
	a.label(margin, 200, 29, a.fit(o.About, 29, space), secondary)
	a.round(margin, 222, space, 92, 26, mist)
	placeholder := tr("Type a value")
	if named(o) {
		placeholder = tr("Type a name to search")
	}
	if s.text == "" {
		a.label(margin+28, 281, 35, placeholder, secondary)
	} else {
		text := s.text + "|"
		for a.width(text, 35) > space-56 {
			text = text[a.character(text):]
		}
		a.text(margin+28, 281, 35, text)
	}
	const top, bottom = 330, 680
	switch {
	case named(o):
		list := a.candidates(o, s.text)
		if len(list) == 0 {
			a.center(536, 480, 31, tr("No matches"), secondary)
		}
		a.pickList(list, top, bottom, func(p pick) {
			if v, ok := o.Encode(strings.Trim(p.stand.wire, "<@&#>")); ok {
				a.setArgument(v, p.stand.text)
			}
		})
	case len(s.advice) > 0:
		var list []pick
		for _, c := range s.advice {
			list = append(list, pick{title: c.Title, icon: "bolt"})
		}
		a.pickList(list, top, bottom, func(p pick) {
			for _, c := range s.advice {
				if c.Title == p.title {
					a.setArgument(c.Value, c.Title)
					return
				}
			}
		})
	case o.Complete && a.live.session != "":
		label := trf("Ask %s for suggestions", s.cmd.AppName)
		if s.asked != "" {
			label = tr("Waiting for suggestions…")
		}
		a.pill(margin, 372, space, 92, a.fit(label, -32, space-80), false, a.askApp)
	}
	a.noticeAt(536, 723, space)
	a.keys()
}

func (a *App) acceptArgument() {
	if !a.commitIME() {
		return
	}
	s := &a.command
	o := s.cmd.Options[s.arg]
	if s.text == "" && !o.Required {
		a.setArgument(nil, "")
		return
	}
	v, ok := o.Encode(s.text)
	if !ok {
		a.notice = a.wanted(o)
		return
	}
	a.setArgument(v, s.text)
}

// wanted explains what an option accepts, after something else was typed.
func (a *App) wanted(o client.Param) string {
	number := func(f *float64) string { return strings.TrimSuffix(fmt.Sprintf("%.6g", *f), ".") }
	switch {
	case o.Type == client.OptString:
		if o.Length > 0 {
			return trf("Between %d and %d characters.", o.Short, o.Length)
		}
		return trf("At least %d characters.", max(1, o.Short))
	case o.Min != nil && o.Max != nil:
		return trf("A number from %s to %s.", number(o.Min), number(o.Max))
	case o.Type == client.OptInteger:
		return tr("A whole number.")
	}
	return tr("A number.")
}

// askApp requests suggestions for what was typed so far. Each request is one
// tap; typing alone asks nothing.
func (a *App) askApp() {
	s := &a.command
	if !a.commitIME() || s.asked != "" {
		return
	}
	nonce, session := client.Nonce(), a.live.session
	cmd, guild, room, text := s.cmd, a.server.ID, a.room.ID, s.text
	option := cmd.Options[s.arg].Name
	values := map[string]json.RawMessage{}
	for k, v := range s.values {
		values[k] = v
	}
	s.asked = nonce
	a.later("advice", answerTime, func() bool {
		if a.command.asked != nonce {
			return false
		}
		a.command.asked = ""
		a.notice = trf("%s did not answer.", cmd.AppName)
		return true
	})
	a.start(task{label: "auto"}, func(_ context.Context, api *client.Client) func() {
		err := api.Suggest(guild, room, cmd, values, option, text, session, nonce)
		return func() {
			if err != nil && a.command.asked == nonce {
				a.command.asked = ""
				a.refused(err, "Discord did not accept this.")
			}
		}
	})
}

func (a *App) runCommand() {
	s := a.command
	for i, o := range s.cmd.Options {
		if _, set := s.values[o.Name]; o.Required && !set {
			a.command.page = i / argRows
			a.notice = trf("%s is needed.", o.Title)
			return
		}
	}
	nonce, session, guild, room := client.Nonce(), a.live.session, a.server.ID, a.room.ID
	a.write("Sending command…", unconfirmed, func(_ context.Context, api *client.Client) func() {
		err := api.Invoke(guild, room, s.cmd, s.values, s.target, session, nonce)
		return func() {
			if err != nil {
				a.refused(err, "Discord did not accept this command.")
				return
			}
			a.offline = false
			a.page, a.archive, a.cursors = 0, nil, nil
			a.closeCommand()
			a.expect(nonce, s.cmd.App, s.cmd.AppName)
		}
	})
}

// expect waits for the app after Discord accepted a request. The result shows
// up in the conversation by itself; this only says that it is not there yet.
func (a *App) expect(nonce, app, name string) {
	if a.live.session == "" {
		a.notice = "Sent. Sync to see the answer."
		return
	}
	if name == "" {
		name = tr("the app")
	}
	a.awaiting = &awaited{nonce, app, name}
	a.later("answer", answerTime, func() bool {
		if a.awaiting == nil {
			return false
		}
		a.awaiting = nil
		a.notice = trf("%s did not answer yet.", name)
		return a.screen == "messages"
	})
}

// answered handles what comes back over Live. It reports a visible change.
func (a *App) answered(e client.LiveEvent) bool {
	if e.Kind == "SUGGESTIONS" {
		s := &a.command
		if s.asked == "" || e.Nonce != s.asked {
			return false
		}
		s.asked, s.advice, a.pickPage = "", e.Choices, 0
		a.never("advice")
		if len(e.Choices) == 0 {
			a.notice = "No suggestions for this."
		}
		return a.screen == "argument"
	}
	w := a.awaiting
	if w == nil || e.Nonce != w.nonce {
		return false
	}
	a.awaiting = nil
	a.never("answer")
	switch e.Kind {
	case "INTERACTION_FAILURE":
		a.notice = trf("%s did not respond.", w.name)
	case "INTERACTION_MODAL_CREATE":
		busy := a.screen != "messages" && a.screen != "detail"
		if e.Form == nil || busy || e.Form.Application.ID != w.app || e.ChannelID != a.room.ID {
			a.notice = trf("%s wants to show a form. Use Discord for it.", w.name)
			return true
		}
		a.openForm(e.Form)
	}
	return true
}
