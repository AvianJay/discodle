package ui

import (
	"slices"
	"strings"
	"time"

	"discodle/internal/client"
)

// A bookmark is a small, read-only excerpt, not a second message cache.
// It can outlive the eight conversations in Books. No media URLs, controls,
// reply payloads, hidden content or app-only answers go into an excerpt.
const (
	maxBookmarks = 64
	excerptLimit = 8192 // UTF-8 bytes
)

type postKind uint8

const (
	hasLink postKind = 1 << iota
	hasFile
	mentionsMe
	myPost
)

type passage struct {
	Guild, Channel, ID    string
	Place, Author, UserID string
	Handle, Text          string
	Posted                time.Time
	Kind                  postKind
}

func canBookmark(m *client.Message, channel string) bool {
	return channel != "" && m.ID != "" && !isPrivate(*m) && (m.ChannelID == "" || m.ChannelID == channel)
}

// Use the inline parser without the display's glyph shaper or name resolver.
// This keeps emoji as Unicode on disk and never asks for a server's roles
// (or looks at a different conversation) while searching.
func (a *App) excerpt(server, room client.Item, m *client.Message) passage {
	if !canBookmark(m, room.ID) {
		return passage{}
	}
	p := passage{Guild: server.ID, Channel: room.ID, ID: m.ID, Posted: m.Timestamp,
		Place: clip(chatName(server, room), 300), Author: clip(m.Author.Display(), 160),
		UserID: clip(m.Author.ID, 32), Handle: clip(m.Author.Username, 128)}
	if a.mine(*m) {
		p.Kind |= myPost
	}
	if m.Everyone || a.db.AccountID != "" && slices.ContainsFunc(m.Mentions, func(u client.User) bool { return u.ID == a.db.AccountID }) {
		p.Kind |= mentionsMe
	}
	var out strings.Builder
	var plain paper
	short := false
	add := func(s string) {
		if s == "" || short {
			return
		}
		if out.Len() != 0 {
			out.WriteByte('\n')
		}
		if len(s) > excerptLimit {
			s, short = clip(s, excerptLimit), true
		}
		s = conceal(s, false)
		if !strings.ContainsAny(s, "*~_`[<\\") && !strings.Contains(s, "http") {
			out.WriteString(s)
		} else {
			for _, part := range plain.inline(m, s, 0) {
				if part.href != "" {
					p.Kind |= hasLink
				}
				out.WriteString(part.text)
			}
		}
		short = short || out.Len() > excerptLimit
	}
	if m.Flags&client.FlagComponentsV2 != 0 {
		if card := compact(m); card != nil {
			add(card.title)
			add(card.sub)
		}
	} else {
		if label := systemLabel(*m); label != "" {
			add(label)
			add(systemDetail(*m))
		} else {
			add(m.Content)
		}
		if m.Poll != nil {
			add(m.Poll.Question.Text)
			for _, answer := range m.Poll.Answers {
				add(answer.Media.Text)
			}
		}
		for _, f := range m.Attachments {
			if !f.Hidden() {
				p.Kind |= hasFile
				add(f.Filename)
				add(f.Description)
			}
		}
		if m.Flags&client.FlagSuppressEmbeds == 0 && !spoilerLink(m.Content) {
			for i := range m.Embeds {
				e := &m.Embeds[i]
				if e.Sensitive() {
					continue
				}
				if host := linkHost(e.URL); host != "" {
					p.Kind |= hasLink
					if !strings.Contains(m.Content, host) {
						add(host)
					}
				}
				add(e.Title)
				add(e.Description)
				for _, f := range e.Fields {
					add(f.Name)
					add(f.Value)
				}
			}
		}
	}
	if out.Len() == 0 {
		add(messageText(*m))
	}
	p.Text = strings.TrimSpace(out.String())
	if short {
		p.Text = clip(p.Text, excerptLimit-3) + "…"
	}
	return p
}

func (l *library) bookmark(channel, id string) int {
	return slices.IndexFunc(l.Bookmarks, func(p passage) bool { return p.Channel == channel && p.ID == id })
}

func (l *library) unmark(channel, id string) bool {
	i := l.bookmark(channel, id)
	if i < 0 {
		return false
	}
	l.Bookmarks = slices.Delete(l.Bookmarks, i, i+1)
	return true
}

func (a *App) bookmarkIcon(channel, id string) string {
	if a.db.bookmark(channel, id) >= 0 {
		return "marked"
	}
	return "bookmark"
}

func (a *App) markPost(m client.Message) {
	if canBookmark(&m, a.room.ID) {
		a.toggleBookmark(a.excerpt(a.server, a.room, &m))
	}
}

func (a *App) toggleBookmark(p passage) {
	if p.ID == "" || p.Channel == "" {
		return
	}
	switch {
	case a.db.unmark(p.Channel, p.ID):
		a.notice = "Bookmark removed."
	case len(a.db.Bookmarks) >= maxBookmarks:
		a.notice = trf("Limit: %d bookmarks. Remove one first.", maxBookmarks)
		return
	default:
		a.db.Bookmarks = append([]passage{p}, a.db.Bookmarks...)
		a.notice = "Bookmarked on this Kindle."
		if a.vault == nil {
			a.notice = "Bookmarked until you close the app."
		}
	}
	if a.shelf.tab == savedTab {
		a.shelf.rows = nil
	}
	a.save()
}

// A complete history response only speaks for its own range. A disjoint
// refresh or ordinary cache eviction is not evidence of a deletion.
func (a *App) reconcileBookmarks(rows []client.Message, before string) bool {
	count := len(a.db.Bookmarks)
	a.db.Bookmarks = slices.DeleteFunc(a.db.Bookmarks, func(p passage) bool {
		if p.Channel != a.room.ID || before != "" && !newerID(before, p.ID) {
			return false
		}
		if len(rows) == client.Batch && newerID(rows[len(rows)-1].ID, p.ID) {
			return false
		}
		return !slices.ContainsFunc(rows, func(m client.Message) bool { return m.ID == p.ID && !isPrivate(m) })
	})
	changed := len(a.db.Bookmarks) != count
	if len(a.db.Bookmarks) != 0 {
		for i := range rows {
			changed = a.updateBookmark(&rows[i]) || changed
		}
	}
	return changed
}

func (a *App) updateBookmark(m *client.Message) bool {
	if i := a.db.bookmark(a.room.ID, m.ID); i >= 0 && canBookmark(m, a.room.ID) {
		if next := a.excerpt(a.server, a.room, m); next != a.db.Bookmarks[i] {
			a.db.Bookmarks[i] = next
			return true
		}
	}
	return false
}

// When an authoritative directory changes, an unlisted room is no longer
// reachable. Evicting a directory locally, on the other hand, is harmless.
func (l *library) pruneBookmarks(guild string, rooms []client.Item) {
	l.Bookmarks = slices.DeleteFunc(l.Bookmarks, func(p passage) bool {
		return p.Guild == guild && !slices.ContainsFunc(rooms, func(r client.Item) bool {
			return p.Channel == r.ID && visibleRoom(guild, r)
		})
	})
}

func visibleRoom(guild string, room client.Item) bool {
	return guild == "dm" || !room.Known() || room.Can(client.ViewChannel)
}
