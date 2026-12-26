package ui

import (
	"slices"
	"strings"
	"time"

	"discodle/internal/client"
)

// A draft belongs to a conversation, not to its place in the history cache.
// Never put an editor, search results, an original message or phonetics here.
// Keeping the two halves separately also keeps the caret on a character edge.
type savedDraft struct {
	Channel, Place string
	Before, After  string
	At             time.Time
	Reply          string  `json:",omitempty"`
	Author         string  `json:",omitempty"`
	AuthorID       string  `json:",omitempty"`
	Labels         []stand `json:",omitempty"`
	Uncertain      bool    `json:",omitempty"`
}

const maxDrafts = 16

// Only the list in library can reach disk. Turning the switch off takes the
// drafts out of the next encrypted snapshot without losing this visit's work.
func (a *App) drafts() []savedDraft {
	if a.db.KeepDrafts {
		return a.db.Drafts
	}
	return a.sessionDrafts
}

func (a *App) setDrafts(list []savedDraft) {
	if a.db.KeepDrafts {
		a.db.Drafts = list
	} else {
		a.sessionDrafts = list
	}
}

func (a *App) toggleDraftStorage() {
	if a.vault == nil {
		a.notice = "Enable Save offline first."
		return
	}
	list := a.drafts()
	a.db.KeepDrafts = !a.db.KeepDrafts
	a.db.Drafts, a.sessionDrafts = nil, nil
	a.setDrafts(list)
	if !a.save() {
		a.db.KeepDrafts = !a.db.KeepDrafts
		a.db.Drafts, a.sessionDrafts = nil, nil
		a.setDrafts(list)
	}
}

func (a *App) draftFor(id string) *savedDraft {
	list := a.drafts()
	for i := range list {
		if list[i].Channel == id {
			return &list[i]
		}
	}
	return nil
}

func (a *App) removeDraft(id string) {
	a.setDrafts(slices.DeleteFunc(a.drafts(), func(d savedDraft) bool { return d.Channel == id }))
}

func chatName(server, room client.Item) string {
	if server.ID == "dm" {
		return "@" + room.Name
	}
	return "#" + room.Name + "  ·  " + server.Name
}

// putDraft runs on Back, not on every keystroke. An edit to a published
// message must never overwrite an unrelated draft in the same conversation.
func (a *App) putDraft(replace bool) bool {
	if a.editing != "" || a.room.ID == "" {
		return false
	}
	id, text := a.room.ID, a.draft+a.tail
	had := a.draftFor(id) != nil
	if strings.TrimSpace(text) == "" {
		a.removeDraft(id)
		return had
	}
	if !had && len(a.drafts()) >= maxDrafts && !replace {
		a.replaceOld = true
		return false
	}
	d := savedDraft{Channel: id, Place: clip(chatName(a.server, a.room), 300),
		Before: a.draft, After: a.tail, At: time.Now(), Reply: a.reply,
		Uncertain: a.uncertain || a.task != nil && a.task.kind == writes}
	if d.Reply != "" {
		d.Author, d.AuthorID = clip(a.selected.Author.Display(), 160), a.selected.Author.ID
	}
	for _, l := range a.labels {
		if l.Text != "" && strings.Contains(text, l.Text) {
			d.Labels = append(d.Labels, l)
		}
	}
	a.removeDraft(id)
	list := a.drafts()
	a.setDrafts(append([]savedDraft{d}, list[:min(len(list), maxDrafts-1)]...))
	return true
}

func (a *App) resumeDraft(reply string) {
	a.reply = reply
	d := a.draftFor(a.room.ID)
	if d == nil {
		return
	}
	a.draft, a.tail, a.labels = d.Before, d.After, slices.Clone(d.Labels)
	a.uncertain = d.Uncertain
	if reply != "" || d.Reply == "" {
		return // An explicit tap on a reply arrow chooses the new target.
	}
	a.reply = d.Reply
	for _, h := range []*history{a.db.Books[a.room.ID], a.archive} {
		if h != nil {
			for _, m := range h.Messages {
				if m.ID == d.Reply && !isPrivate(m) {
					a.selected = m
					return
				}
			}
		}
	}
	// Don't silently turn a reply into a stand-alone message. Sending still
	// requires the original to exist. The × beside the name removes the link.
	a.noOriginal = true
	a.selected = client.Message{ID: d.Reply, Author: client.User{ID: d.AuthorID, Username: d.Author}}
}

func (a *App) closeCompose() {
	changed := a.putDraft(a.replaceOld)
	if !changed && a.replaceOld {
		return
	}
	a.clearDraft()
	a.move("messages")
	if changed && a.db.KeepDrafts {
		a.save()
	}
}

func (a *App) draftDecision() {
	back := func() { a.confirmDrop, a.replaceOld = false, false }
	title, action := tr("Discard this draft?"), tr("Discard")
	desc := tr("Only the unsent text in this conversation will be removed.")
	run := func() {
		a.removeDraft(a.room.ID)
		a.clearDraft()
		a.move("messages")
		if a.db.KeepDrafts {
			a.save()
		}
	}
	if a.replaceOld {
		title, action, run = tr("Replace the oldest draft?"), tr("Replace"), a.closeCompose
		last := a.drafts()[len(a.drafts())-1]
		desc = trf("You have %d drafts. This replaces the one in %s.", maxDrafts, a.fit(last.Place, 33, 650))
	}
	a.top(tr("Drafts"), "", back, nil)
	a.icon("edit", 536, 363, 103, black)
	a.center(536, 523, -46, title, black)
	a.paragraph(536, 620, 33, 52, 825, desc, secondary)
	a.pill(213, 895, 646, 104, action, true, run)
	a.pill(213, 1029, 646, 104, tr("Keep writing"), false, back)
}
