package ui

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf16"

	"discodle/internal/client"
)

// This state lives only until dismissal. In particular, form responses and
// unsubmitted poll choices are not part of a library snapshot.
type interactionState struct {
	control      client.Component
	choices      map[int]bool
	actionPage   int
	expectForm   bool
	form         *client.Modal
	formFrom     string // where the page returns to
	inputs       []client.Component
	answers      map[string]string
	fieldIndex   int
	link, origin string
	opened       bool
}

func (a *App) actions() {
	switch a.screen {
	case "poll":
		a.pollView()
	case "actions":
		a.confirmControl()
	case "modal":
		a.formView()
	case "modalEdit":
		a.editInput()
	case "link":
		a.linkView()
	}
}
func controlName(c client.Component) string {
	s := c.Label
	if s == "" {
		s = c.Placeholder
	}
	if s == "" {
		s = map[int]string{2: tr("Button"), 3: tr("Select an option"), 5: tr("Select a user"), 6: tr("Select a role"),
			7: tr("Select a mention"), 8: tr("Select a channel")}[c.Type]
	}
	if c.Emoji.Name != "" {
		s = c.Emoji.Name + "   " + s
	}
	return conceal(s, false)
}
func (a *App) closeAction() {
	to := "detail"
	if a.formFrom != "" {
		to = a.formFrom
	}
	a.interactionState = interactionState{}
	a.modalValue = ""
	a.move(to)
}
func (a *App) inspectLink(url string) {
	if linkHost(url) == "" {
		return
	}
	a.interactionState = interactionState{origin: a.screen, link: url}
	a.move("link")
}
func (a *App) linkView() {
	a.top(tr("Link details"), "", func() { src := a.origin; a.interactionState = interactionState{}; a.move(src) }, nil)
	a.text(margin, 285, -41, a.fit(linkHost(a.link), -41, space))
	status := tr("This address has not been opened.")
	if a.opened {
		status = tr("Opened in the Kindle browser.")
	}
	a.label(margin, 371, 30, status, secondary)
	ls := a.lines(a.link, 32, space)
	for i, s := range ls[:min(len(ls), 15)] {
		a.text(margin, 475+i*49, 32, s)
	}
	if a.feedback() != "" {
		a.noticeAt(536, 1236, space)
	} else if len(ls) > 15 {
		a.label(margin, 1236, 30, tr("Long address truncated"), secondary)
	}
	if a.OpenLink != nil {
		a.pill(margin, 1301, space, 103, tr("Open in Kindle browser"), true, a.openLink)
	}
}

// Only this explicit tap contacts the linked site, and it does so from the
// Kindle's browser: no Discord session, header or cookie goes with it.
func (a *App) openLink() {
	link, open := a.link, a.OpenLink
	if open == nil || linkHost(link) == "" {
		return
	}
	a.local("Opening Kindle browser…", func() func() {
		err := open(link)
		return func() {
			if a.screen != "link" || a.link != link {
				return
			}
			if err != nil {
				a.notice = "The Kindle browser did not open."
				return
			}
			a.opened = true
		}
	})
}
func (a *App) openPoll() {
	p := a.selected.Poll
	if p == nil {
		return
	}
	a.interactionState = interactionState{choices: map[int]bool{}}
	for _, o := range p.Answers {
		if p.Count(o.ID).MeVoted {
			a.choices[o.ID] = true
		}
	}
	a.move("poll")
}
func (a *App) choice(id, maximum int) {
	if a.choices[id] {
		delete(a.choices, id)
		return
	}
	if maximum == 1 {
		a.choices = map[int]bool{}
	} else if len(a.choices) >= maximum {
		a.notice = trf("Choose at most %d.", maximum)
		return
	}
	a.choices[id] = true
}
func (a *App) choiceRow(y int, selected bool, title, desc string, run func()) {
	if selected {
		a.round(margin, y, space, 104, 20, mist)
		a.round(65, y+27, 50, 50, 25, black)
		a.icon("check", 90, y+52, 34, white)
	} else {
		a.round(68, y+30, 44, 44, 22, quiet)
		a.round(71, y+33, 38, 38, 19, white)
	}
	baseline := y + 65
	if desc != "" {
		baseline = y + 42
		a.label(146, y+83, 27, a.fit(desc, 27, 844), secondary)
	}
	a.text(146, baseline, 33, a.fit(title, 33, 833))
	a.hit(margin, y, space, 104, run)
}
func (a *App) actionNav(pages, cy int) {
	if pages <= 1 {
		return
	}
	var prev, next func()
	if a.actionPage > 0 {
		prev = func() { a.actionPage-- }
	}
	if a.actionPage+1 < pages {
		next = func() { a.actionPage++ }
	}
	a.pager(margin, space, cy, false, fmtPages(a.actionPage, pages), prev, next)
}
func (a *App) pollView() {
	p := a.selected.Poll
	if p == nil {
		a.closeAction()
		return
	}
	a.top(tr("Poll"), "sync", a.closeAction, func() { a.reloadPost(nil) })
	lines := a.lines(conceal(p.Question.Text, a.revealed), -42, space)
	for i, l := range lines[:min(len(lines), 3)] {
		a.text(margin, 222+i*52, -42, l)
	}
	status := tr("Choose one")
	if p.AllowMultiselect {
		status = tr("Choose one or more")
	}
	if p.Closed() {
		status = tr("Poll closed")
	} else if p.Expiry != nil {
		status += "   ·   " + trf("Ends %s", shortDate(*p.Expiry)+"  "+clock(*p.Expiry))
	}
	if p.Results == nil {
		status += "   ·   " + tr("No tally yet")
	}
	a.label(margin, 392, 29, a.fit(status, 29, space), secondary)
	total := 0
	for _, ans := range p.Answers {
		total += max(0, p.Count(ans.ID).Count)
	}
	const count = 5
	pages := max(1, (len(p.Answers)+count-1)/count)
	a.actionPage = min(a.actionPage, pages-1)
	start := a.actionPage * count
	for i, ans := range p.Answers[start:min(start+count, len(p.Answers))] {
		y := 438 + i*127
		r := p.Count(ans.ID)
		checked := a.choices[ans.ID]
		if p.Closed() {
			checked = r.MeVoted
		}
		if checked {
			a.round(47, y+9, 45, 45, 23, black)
			a.icon("check", 70, y+31, 32, white)
		} else {
			a.round(48, y+10, 43, 43, 21, quiet)
			a.round(51, y+13, 37, 37, 19, white)
		}
		name := ans.Media.Text
		if ans.Media.Emoji.Name != "" {
			name = ans.Media.Emoji.Name + "  " + name
		}
		a.text(120, y+45, -33, a.fit(conceal(name, a.revealed), -33, 713))
		n := "—"
		if p.Results != nil {
			n = fmt.Sprint(r.Count)
		}
		a.right(1012, y+45, -33, n)
		a.round(120, y+77, 892, 13, 6, light)
		if total > 0 && r.Count > 0 {
			a.round(120, y+77, max(9, int(892*float64(r.Count)/float64(total))), 13, 6, black)
		}
		if !p.Closed() {
			a.hit(margin, y, space, 113, func() {
				limit := 1
				if p.AllowMultiselect {
					limit = 10
				}
				a.choice(ans.ID, limit)
			})
		}
	}
	a.actionNav(pages, 1128)
	a.noticeAt(536, 1244, space)
	if a.feedback() == "" && p.Results != nil {
		a.center(536, 1236, 29, trf("%d selections  ·  Bars show share of selections", total), secondary)
	}
	a.pill(margin, 1301, 459, 104, tr("Back"), false, a.closeAction)
	a.flag(leaves)
	if !p.Closed() && len(p.Answers) > 0 {
		name := tr("Submit vote")
		if len(a.choices) == 0 {
			name = tr("Remove vote")
		}
		a.pill(534, 1301, 496, 104, name, true, a.vote)
	}
}
func (a *App) vote() {
	p := a.selected.Poll
	if p == nil || p.Closed() {
		a.notice = "This poll is closed."
		return
	}
	var selected []int
	changed := false
	for _, o := range p.Answers {
		v := a.choices[o.ID]
		if v {
			selected = append(selected, o.ID)
		}
		if v != p.Count(o.ID).MeVoted {
			changed = true
		}
	}
	if !changed {
		a.notice = "Choose a different answer first."
		return
	}
	id, ch := a.selected.ID, a.room.ID
	a.reloadPost(func(api *client.Client) error { return api.Vote(ch, id, selected) })
}

// Never fabricate totals. A successful write and a failed read are different
// outcomes: show that distinction and never repeat the write automatically.
func (a *App) reloadPost(write func(*client.Client) error) {
	id, ch := a.selected.ID, a.room.ID
	run := func(_ context.Context, api *client.Client) func() {
		if write != nil {
			if err := write(api); err != nil {
				return func() { a.fail(err) }
			}
		}
		msg, err := api.Message(ch, id)
		return func() {
			if err != nil || msg.Poll == nil {
				if err != nil {
					a.fail(err)
				} else {
					a.notice = "Poll unavailable."
				}
				if write != nil {
					a.notice = "Vote accepted. Tap sync to refresh results."
				}
				return
			}
			a.replacePost(msg)
			a.selected = msg
			a.offline = false
			a.openPoll()
			a.save()
		}
	}
	if write == nil {
		a.read("Updating poll…", run)
	} else {
		a.write("Updating poll…", unconfirmed, run)
	}
}
func (a *App) startControl(c client.Component) {
	if !a.selected.CanInteract(c) {
		a.notice = "Unavailable action."
		return
	}
	a.interactionState = interactionState{control: c, choices: map[int]bool{}}
	for i, o := range c.Options {
		if o.Default {
			a.choices[i] = true
		}
	}
	a.move("actions")
}
func (a *App) confirmControl() {
	c := a.control
	a.top(tr("Confirm action"), "", a.closeAction, nil)
	a.label(margin, 222, 29, a.fit(tr("Application")+"  ·  "+a.selected.Author.Display()+"  /  "+a.selected.AppID(), 29, space), secondary)
	a.text(margin, 303, -43, a.fit(controlName(c), -43, space))
	if c.Type == 3 {
		const count = 5
		start := a.actionPage * count
		for j, o := range c.Options[start:min(start+count, len(c.Options))] {
			id := start + j
			a.choiceRow(355+114*j, a.choices[id], o.Label, o.Description, func() { a.choice(id, max(1, c.MaxValues)) })
		}
		a.actionNav((len(c.Options)+count-1)/count, 973)
	} else {
		a.icon("bolt", 536, 563, 99, black)
		a.center(536, 707, 34, tr("This sends an action to the application above."), secondary)
	}
	if a.live.session == "" {
		// Live brings a form by itself. Without it, one short connection can.
		a.choiceRow(1048, a.expectForm, tr("Listen for a form"), tr("Opens a short Discord connection for this action."), func() { a.expectForm = !a.expectForm })
	}
	a.noticeAt(536, 1236, space)
	a.pill(margin, 1301, 458, 103, tr("Cancel"), false, a.closeAction)
	a.flag(leaves)
	a.pill(539, 1301, 491, 103, tr("Send action"), true, a.submitAction)
}
func (a *App) submitAction() {
	c, app, ch, guild, listen := a.control, a.selected, a.room.ID, a.server.ID, a.expectForm
	var values []string
	for i, o := range c.Options {
		if a.choices[i] {
			values = append(values, o.Value)
		}
	}
	if c.Type == 3 && (len(values) < c.MinValues || len(values) > max(1, c.MaxValues)) {
		a.notice = trf("Select %d to %d options.", c.MinValues, max(1, c.MaxValues))
		return
	}
	nonce, session := client.Nonce(), a.live.session
	a.write("Contacting application…", unconfirmed, func(_ context.Context, api *client.Client) func() {
		var form *client.Modal
		var err error
		if listen && session == "" {
			form, err = api.InteractForForm(guild, ch, app, c, values)
		} else {
			err = api.Interact(guild, ch, app, c, values, session, nonce)
		}
		return func() {
			if err != nil {
				a.closeAction()
				a.fail(err)
				return
			}
			if session != "" {
				a.closeAction()
				a.expect(nonce, app.AppID(), app.Author.Display())
				return
			}
			if form == nil {
				a.closeAction()
				a.notice = "Action sent. Sync chat to see updates."
				return
			}
			a.openForm(form)
		}
	})
}
func (a *App) openForm(f *client.Modal) {
	inputs, e := f.TextInputs()
	if e != nil {
		a.closeAction()
		a.notice = "This form requires Discord."
		return
	}
	from := ""
	if a.screen == "messages" {
		from = a.screen
	}
	a.interactionState = interactionState{form: f, formFrom: from, inputs: inputs, answers: map[string]string{}}
	for _, in := range inputs {
		a.answers[in.CustomID] = in.Value
	}
	a.move("modal")
}
func (a *App) formView() {
	f := a.form
	a.top(tr("Application form"), "", a.closeAction, nil)
	a.text(margin, 240, -41, a.fit(f.Title, -41, space))
	a.label(margin, 292, 27, a.fit(trf("From %s", f.Application.Name)+"  ·  "+f.Application.ID, 27, space), secondary)
	a.text(margin, 334, -26, tr("Never enter passwords or login codes."))
	y := 352
	for _, block := range f.Components {
		if block.Type == 10 {
			a.label(margin, y+34, 29, a.fit(conceal(block.Content, false), 29, space), secondary)
			y += 65
		}
	}
	for i, in := range a.inputs {
		title := in.Label
		if in.Required {
			title += " *"
		}
		a.text(margin, y+34, -30, a.fit(title, -30, space))
		s := a.answers[in.CustomID]
		if s == "" {
			s = in.Placeholder
		}
		if s == "" {
			s = tr("Tap to edit")
		}
		a.round(margin, y+51, space, 88, 20, mist)
		a.label(margin+28, y+106, 31, a.fit(s, 31, space-121), secondary)
		a.icon("edit", 970, y+95, 39, secondary)
		a.hit(margin, y+36, space, 116, func() {
			a.fieldIndex = i
			a.modalValue = a.answers[in.CustomID]
			a.move("modalEdit")
			kind := "modal"
			if in.Style == 1 {
				kind = "modalLine"
			}
			a.edit(kind)
		})
		y += 159
	}
	a.noticeAt(536, 1226, space)
	a.pill(margin, 1301, 458, 103, tr("Cancel"), false, a.closeAction)
	a.flag(leaves)
	a.pill(539, 1301, 491, 103, tr("Submit form"), true, a.sendForm)
}
func (a *App) editInput() {
	in := a.inputs[a.fieldIndex]
	a.top(tr("Edit field"), "check", func() { a.modalValue = ""; a.move("modal") }, func() {
		if !a.commitIME() {
			return
		}
		a.answers[in.CustomID] = a.modalValue
		a.modalValue = ""
		a.move("modal")
	})
	a.text(margin, 239, -38, a.fit(in.Label, -38, space))
	a.label(margin, 306, 29, a.fit(in.Description, 29, space), secondary)
	a.round(margin, 364, space, 270, 26, mist)
	rows := a.lines(a.modalValue+"|", 35, space-50)
	for i, l := range rows[max(0, len(rows)-4):] {
		a.text(margin+23, 428+i*50, 35, l)
	}
	a.noticeAt(536, 700, space)
	a.keys()
}
func (a *App) sendForm() {
	for _, in := range a.inputs {
		n := len(utf16.Encode([]rune(a.answers[in.CustomID])))
		if n == 0 && in.Required || n > 0 && n < in.MinLength || in.MaxLength > 0 && n > in.MaxLength || in.Style == 1 && strings.Contains(a.answers[in.CustomID], "\n") {
			a.notice = trf("Check this field: %s", in.Label)
			return
		}
	}
	f, values, guild, ch := *a.form, a.answers, a.server.ID, a.room.ID
	nonce, session := client.Nonce(), a.live.session
	a.write("Submitting…", unconfirmed, func(_ context.Context, api *client.Client) func() {
		err := api.SubmitForm(guild, ch, f.Application.ID, f, values, session, nonce)
		return func() {
			a.closeAction()
			switch {
			case err != nil:
				a.fail(err)
			case session != "":
				a.expect(nonce, f.Application.ID, f.Application.Name)
			default:
				a.notice = "Form submitted."
			}
		}
	})
}
