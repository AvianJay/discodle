package ui

import (
	"context"
	"errors"
	"slices"

	"discodle/internal/client"
)

// What may be done with a post follows two questions: is it this account's
// own, and what did the server allow this account here. The channel list
// brings the second answer along, as Discord computed it. The controls only
// follow it; Discord decides every request again.

func (a *App) mine(m client.Message) bool {
	return a.db.AccountID != "" && m.Author.ID == a.db.AccountID && m.WebhookID == ""
}

func isPrivate(m client.Message) bool { return m.Flags&client.FlagEphemeral != 0 }

// allowed asks for one permission in the open channel. A list saved by an
// older version does not say; unknown is the answer for that case. Everyone
// in a DM may do what this asks about, apart from other people's posts.
func (a *App) allowed(bits uint64, unknown bool) bool {
	if a.server.ID == "dm" {
		return true
	}
	if !a.room.Known() {
		return unknown
	}
	return a.room.Can(bits)
}

func (a *App) canPost() bool    { return a.allowed(client.SendMessages, true) }
func (a *App) canAttach() bool  { return a.canPost() && a.allowed(client.AttachFiles, true) }
func (a *App) canCommand() bool { return a.canPost() && a.allowed(client.UseCommands, true) }
func (a *App) canReply(m client.Message) bool {
	return a.canPost() && ordinary(m.Type) && !isPrivate(m)
}
func (a *App) canEdit(m client.Message) bool {
	return a.mine(m) && (m.Type == 0 || m.Type == 19) && m.Poll == nil && !m.Truncated &&
		m.Flags&(client.FlagEphemeral|client.FlagVoice|client.FlagHasSnapshot|client.FlagComponentsV2) == 0
}
func (a *App) canPin(m client.Message) bool {
	return ordinary(m.Type) && !isPrivate(m) && a.allowed(client.PinMessages|client.ManageMessages, false)
}

// https://docs.discord.food/resources/message#message-type lists what cannot
// be deleted by anyone.
func (a *App) canDelete(m client.Message) bool {
	manage := a.server.ID != "dm" && a.room.Known() && a.room.Can(client.ManageMessages)
	switch m.Type {
	case 1, 2, 3, 4, 5, 21, 35, 64:
		return false
	case 24:
		return manage
	}
	return !isPrivate(m) && (a.mine(m) || manage)
}

func (a *App) openOptions(m client.Message) {
	a.selected = m
	a.optionsFrom = a.screen
	a.move("post")
}

// optionsView lists what can be done with one post, and why where that is
// not obvious: deleting works for one's own posts, or as a moderator.
func (a *App) optionsView() {
	m := a.selected
	back := func() { a.move(a.optionsFrom) }
	a.top(tr("Message options"), "", back, nil)
	a.author(172, m, false, false)
	rows := a.lines(a.plain(&m), 32, chatW)
	for i, line := range rows[:min(2, len(rows))] {
		if i == 1 && len(rows) > 2 {
			line = a.fit(line, 32, chatW-40) + "…"
		}
		a.label(chatX, 262+i*45, 32, line, secondary)
	}
	a.fill(margin, 338, space, 2, light)
	y := 362
	row := func(name, caption, icon string, run func()) {
		a.settingRow(y, name, caption, icon, run)
		y += 122
	}
	if a.canReply(m) {
		row(tr("Reply"), tr("Answer this post."), "reply", func() { a.writeNew(m.ID) })
	}
	if a.canEdit(m) {
		row(tr("Edit"), tr("Change the text of your post."), "edit", func() { a.editPost(m) })
	}
	if m.WebhookID == "" && m.Author.ID != "" {
		row(tr("View profile"), a.fit(m.Author.Display(), 29, 780), "user", func() { a.showProfile(m.Author) })
		if !a.mine(m) && a.canPost() && !m.Author.System {
			row(tr("Mention"), tr("Write a message that notifies this person."), "at", func() { a.mentionTo(m.Author) })
		}
	}
	if a.canPin(m) {
		name, caption := tr("Pin message"), tr("Keep it in the list of pinned messages.")
		if m.Pinned {
			name, caption = tr("Unpin message"), tr("Take it off the list of pinned messages.")
		}
		row(name, caption, "pin", func() { a.pinPost(m, !m.Pinned) })
	}
	if a.canCommand() && !isPrivate(m) && m.Type != 21 {
		row(tr("Apps"), tr("Use an app command on this post."), "bolt", func() { a.openApps(client.MessageCommand, m.ID, "") })
	}
	if a.canDelete(m) {
		caption := tr("This is your own post.")
		if !a.mine(m) {
			caption = tr("You can manage messages in this channel.")
		}
		row(tr("Delete message"), caption, "trash", func() { a.move("deletePost") })
	}
	if isPrivate(m) {
		row(tr("Dismiss"), tr("Only you can see this post."), "close", func() { a.dismiss(m.ID); a.move("messages") })
	}
	if canBookmark(&m, a.room.ID) {
		name := tr("Bookmark")
		if a.db.bookmark(a.room.ID, m.ID) >= 0 {
			name = tr("Remove bookmark")
		}
		row(name, tr("Only on this Kindle. Does not pin the message."), a.bookmarkIcon(a.room.ID, m.ID), func() { a.markPost(m) })
	}
	if a.feedback() != "" {
		a.noticeAt(536, 1392, space)
		return
	}
	a.center(536, 1392, 28, tr("Sent")+"  "+date(m.Timestamp)+"  "+clock(m.Timestamp), secondary)
}

func (a *App) deleteView() {
	m := a.selected
	back := func() { a.move("post") }
	a.top(tr("Delete message"), "", back, nil)
	a.icon("trash", 536, 300, 96, black)
	a.center(536, 437, -46, tr("Delete this message?"), black)
	a.center(536, 497, 32, tr("It disappears for everyone. This cannot be undone."), secondary)
	a.round(margin, 562, space, 250, 26, mist)
	a.text(margin+34, 623, -33, a.fit(m.Author.Display(), -33, 700))
	stamp := shortDate(m.Timestamp) + "  " + clock(m.Timestamp)
	a.label(margin+space-34-a.width(stamp, 27), 621, 27, stamp, secondary)
	rows := a.lines(a.plain(&m), 33, space-68)
	for i, line := range rows[:min(3, len(rows))] {
		if i == 2 && len(rows) > 3 {
			line = a.fit(line, 33, space-108) + "…"
		}
		a.text(margin+34, 677+i*47, 33, line)
	}
	a.pill(213, 900, 646, 104, tr("Delete"), true, func() { a.deletePost(m) })
	a.pill(213, 1030, 646, 104, tr("Cancel"), false, back)
	a.flag(leaves)
	a.noticeAt(536, 1244, space)
}

// each visits every place that holds a copy of the open channel's posts.
func (a *App) each(visit func(list *[]client.Message)) {
	for _, h := range []*history{a.db.Books[a.room.ID], a.archive} {
		if h != nil {
			visit(&h.Messages)
			h.pages, h.cards = nil, nil
		}
	}
}

func (a *App) replacePost(m client.Message) {
	a.updateBookmark(&m)
	a.each(func(list *[]client.Message) {
		for i := range *list {
			if (*list)[i].ID == m.ID {
				(*list)[i] = m
			}
		}
	})
	for i := range a.sheet.pins.rows {
		if p := &a.sheet.pins.rows[i]; p.Message.ID == m.ID {
			p.Message = m
		}
	}
	if a.selected.ID == m.ID {
		a.selected = m
	}
}

func (a *App) removePost(id string) {
	gone := func(m client.Message) bool { return m.ID == id }
	a.each(func(list *[]client.Message) { *list = slices.DeleteFunc(*list, gone) })
	a.unlistPin(id)
	a.db.Bookmarks = slices.DeleteFunc(a.db.Bookmarks, func(p passage) bool { return p.Channel == a.room.ID && p.ID == id })
	if a.jump.id == id {
		a.clearJump()
	}
}

func (a *App) unlistPin(id string) {
	a.sheet.pins.rows = slices.DeleteFunc(a.sheet.pins.rows, func(p client.Pinned) bool { return p.Message.ID == id })
}

// refused explains a denial of one action. It says nothing about the
// connection or the session, so neither is given up over it.
func (a *App) refused(err error, notice string) {
	if errors.Is(err, client.ErrDenied) {
		a.notice = notice
		return
	}
	a.fail(err)
}

func (a *App) deletePost(m client.Message) {
	id := a.room.ID
	a.write("Deleting…", "Stopped waiting. The post may be deleted already.", func(_ context.Context, api *client.Client) func() {
		err := api.Delete(id, m.ID)
		return func() {
			if err != nil {
				a.refused(err, "Discord did not let you delete this post.")
				return
			}
			a.offline = false
			a.removePost(m.ID)
			a.selected = client.Message{}
			a.move("messages")
			a.notice = "Message deleted."
			a.save()
		}
	})
}

func (a *App) pinPost(m client.Message, on bool) {
	id := a.room.ID
	label := "Pinning…"
	if !on {
		label = "Unpinning…"
	}
	a.write(label, unconfirmed, func(_ context.Context, api *client.Client) func() {
		err := api.Pin(id, m.ID, on)
		return func() {
			if err != nil {
				a.refused(err, "Discord did not let you change this pin.")
				return
			}
			a.offline = false
			m.Pinned = on
			a.replacePost(m)
			a.notice = "Message pinned."
			if !on {
				a.unlistPin(m.ID)
				a.notice = "Message unpinned."
			}
			a.save()
		}
	})
}

// receive takes in a post only this account can see, or its next version. It
// is kept until the channel is left, and never reaches the encrypted copy.
func (a *App) receive(m client.Message) bool {
	h := a.db.Books[a.room.ID]
	if h == nil {
		return false
	}
	at := slices.IndexFunc(h.private, func(old client.Message) bool { return old.ID == m.ID })
	if at >= 0 {
		h.private[at] = m
	} else {
		h.private = append(h.private, m)
		if len(h.private) > 12 {
			h.private = h.private[1:]
		}
	}
	h.pages, h.cards = nil, nil
	if a.selected.ID == m.ID {
		a.selected = m
	}
	return true
}

func (a *App) dismiss(id string) {
	if h := a.db.Books[a.room.ID]; h != nil {
		h.private = slices.DeleteFunc(h.private, func(m client.Message) bool { return m.ID == id })
		h.pages, h.cards = nil, nil
	}
}
