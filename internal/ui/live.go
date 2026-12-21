package ui

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"time"

	"discodle/internal/client"
)

// The socket owns no UI state. All state below belongs to the X event loop.
// Dropping the socket also drops its event channel, including queued events
// from the old account. Only the authenticated foreground loop starts one.
type liveStream interface {
	Events() <-chan client.LiveEvent
	Watch(string, string)
	Close()
}

type liveState struct {
	stream                                   liveStream
	connected, autoConnect, stopped, catchUp bool
	watchGuild, watchRoom                    string
	nextDial, nextPull                       time.Time
	wake, saveDue                            <-chan time.Time

	// Keep bursts bounded, and hold at most the active room's message data.
	guilds, dms, refresh bool
	misses               int
	incoming             []client.Message
	bumps                map[string]string
}

func (s *liveState) clearRoom() {
	s.refresh = false
	s.incoming = nil
}

func (a *App) liveStatus() string {
	switch {
	case a.db.NoLive:
		if a.offline {
			return "Offline"
		}
		if a.db.Minutes > 0 {
			return "Polling"
		}
		return "Manual"
	case a.live.connected:
		return "Live"
	case a.live.stopped:
		return "Live unavailable"
	case a.live.stream != nil || a.live.autoConnect:
		if a.live.catchUp {
			return "Reconnecting"
		}
		return "Connecting"
	case a.offline:
		return "Offline"
	default:
		return "Connecting"
	}
}

func (a *App) setLiveEnabled(on bool) {
	a.db.NoLive = !on
	if !on {
		a.pauseLive()
	}
	a.live.autoConnect, a.live.stopped = on, false
	a.save()
}

// Flush coalesced vault writes before hiding, exiting, or switching accounts.
func (a *App) PauseUpdates() { a.pauseLive() }

func (a *App) pauseLive() {
	s := &a.live
	if s.stream != nil {
		s.stream.Close()
		s.catchUp = true
	}
	s.stream, s.connected = nil, false
	s.watchGuild, s.watchRoom = "", ""
	s.wake, s.bumps = nil, nil
	s.clearRoom()
	if s.saveDue != nil {
		a.save()
	}
}

func (a *App) resetLive() {
	a.pauseLive()
	a.live = liveState{nextDial: a.live.nextDial}
}

func (a *App) LiveEvents() <-chan client.LiveEvent {
	s := &a.live
	if a.hidden || a.quit || a.db.NoLive || s.stopped || a.db.Session == "" || a.reauth {
		return nil
	}
	if s.stream == nil {
		if a.busy != "" {
			return nil
		}
		// Don't open a socket on a login, verification, or storage screen.
		switch a.screen {
		case "guilds", "channels", "messages", "settings", "connection", "lists", "compose", "detail":
		default:
			return nil
		}
		if a.offline && !s.autoConnect {
			return nil
		}
		if wait := time.Until(s.nextDial); wait > 0 {
			if s.wake == nil {
				s.wake = time.After(wait)
			}
			return nil
		}
		s.nextDial = time.Now().Add(6 * time.Second)
		s.stream = a.startLive(a.api)
	}
	guild, room := a.server.ID, a.room.ID
	if a.screen == "guilds" || a.screen == "channels" || room == "" {
		guild, room = "", ""
	}
	if guild != s.watchGuild || room != s.watchRoom {
		s.watchGuild, s.watchRoom = guild, room
		s.stream.Watch(guild, room)
	}
	// Switch the active watch immediately, even while the initial history
	// request runs. Leave incoming events queued until its result is applied.
	if a.busy != "" {
		return nil
	}
	return s.stream.Events()
}

func (a *App) catchUpLive() {
	s := &a.live
	s.guilds = true
	s.dms = true
	if a.room.ID != "" {
		s.clearRoom()
		s.refresh = true
	}
}

// Return true only for a visible status change. Normal dispatches wait for a
// single coalesced redraw; heartbeats and unrelated traffic never paint.
func (a *App) OnLive(e client.LiveEvent, ok bool) bool {
	s := &a.live
	if s.stream == nil || a.hidden || a.db.NoLive {
		return false
	}
	if !ok || e.Kind == "STOPPED" {
		a.pauseLive()
		s.stopped = true
		if s.autoConnect && a.offline && a.busy == "" {
			// HTTPS can work on networks where the WebSocket cannot. Try
			// exactly one ordinary read; never repeat login or a user action.
			s.autoConnect = false
			switch {
			case a.listAtTop("guilds"):
				a.servers()
			case a.listAtTop("dm"):
				a.channels()
			case a.latest():
				a.load(false, true)
			}
		}
		return true
	}
	if e.FavoriteDMs != nil && (e.Kind == "CONNECTED" || e.Kind == "USER_GUILD_SETTINGS_UPDATE") {
		var favorites map[string]bool
		if len(e.FavoriteDMs) > 0 {
			favorites = make(map[string]bool, len(e.FavoriteDMs))
			for _, id := range e.FavoriteDMs {
				favorites[id] = true
			}
		}
		if !reflect.DeepEqual(a.db.FavoriteDMs, favorites) {
			a.db.FavoriteDMs = favorites
			a.planLiveSave()
			if e.Kind == "USER_GUILD_SETTINGS_UPDATE" {
				return a.screen == "channels" && a.server.ID == "dm"
			}
		}
	}
	switch e.Kind {
	case "CONNECTED":
		if a.offline || s.catchUp {
			a.catchUpLive()
		} else if a.screen == "messages" {
			s.refresh = true
		}
		s.connected, s.catchUp, a.offline = true, false, false
		s.autoConnect = false
		return true
	case "DISCONNECTED":
		s.connected, s.catchUp = false, true
		return true
	case "RESYNC":
		a.catchUpLive()
	case "SUBSCRIBED":
		if a.server.ID == e.GuildID && a.room.ID != "" && a.screen != "channels" && a.screen != "guilds" {
			s.refresh = true
		}
	case "USER_SETTINGS_PROTO_UPDATE", "USER_SETTINGS_UPDATE", "GUILD_DELETE", "GUILD_UPDATE":
		s.guilds = true
	case "GUILD_CREATE":
		for _, item := range a.db.Servers {
			if item.ID == e.GuildID {
				return false
			}
		}
		s.guilds = true
	case "CHANNEL_CREATE", "CHANNEL_DELETE", "CHANNEL_UPDATE", "CHANNEL_RECIPIENT_ADD", "CHANNEL_RECIPIENT_REMOVE":
		if e.GuildID == "" {
			s.dms = true
		}
		if e.Kind == "CHANNEL_DELETE" && e.ChannelID == a.room.ID {
			s.refresh = true
		}
	default:
		if e.ChannelID == "" || !strings.HasPrefix(e.Kind, "MESSAGE_") {
			return false
		}
		if e.GuildID == "" && a.db.Rooms["dm"] != nil {
			if e.Kind == "MESSAGE_CREATE" && e.MessageID != "" {
				if s.bumps == nil {
					s.bumps = make(map[string]string)
				}
				if len(s.bumps) < 64 {
					if newerID(e.MessageID, s.bumps[e.ChannelID]) {
						s.bumps[e.ChannelID] = e.MessageID
					}
				} else {
					s.dms = true
				}
			} else if e.Kind == "MESSAGE_DELETE" || e.Kind == "MESSAGE_DELETE_BULK" {
				s.dms = true
			}
		}
		if a.room.ID != e.ChannelID || a.screen == "channels" || a.screen == "guilds" ||
			(e.GuildID != "" && e.GuildID != a.server.ID) {
			return false
		}
		if s.refresh {
			return false
		}
		h := a.db.Books[a.room.ID]
		m := e.NewMessage
		if e.Kind == "MESSAGE_CREATE" && m != nil && m.ID == e.MessageID && m.ChannelID == e.ChannelID &&
			a.latest() && h != nil && !h.Updated.IsZero() && len(s.incoming) < 12 {
			s.incoming = append(s.incoming, *m)
		} else {
			// Partial edits, reactions, a paused page or a missed burst need
			// an authoritative window. Never splice incomplete gateway data.
			s.incoming, s.refresh = nil, true
			return a.screen == "messages" && !a.latest()
		}
	}
	return false
}

func (a *App) latest() bool { return a.screen == "messages" && a.page == 0 && a.archive == nil }

// An invalidated page must not accept pushes across a gap. Allow two
// delayed GETs for transport failures/throttling, never for access denial.
func (a *App) liveReadFailed(err error) {
	s := &a.live
	if s.stream == nil || errors.Is(err, client.ErrExpired) {
		return
	}
	until := a.api.RetryAt()
	if s.misses < 2 && !errors.Is(err, client.ErrDenied) && !errors.Is(err, client.ErrChallenge) &&
		!errors.Is(err, client.ErrStepUp) && (errors.Is(err, client.ErrOffline) || time.Now().Before(until)) {
		s.nextPull = time.Now().Add(5 * time.Second << s.misses)
		if until.After(s.nextPull) {
			s.nextPull = until
		}
		s.misses++
		s.refresh = true
		return
	}
	a.pauseLive()
	s.stopped = true
}

func (a *App) listAtTop(key string) bool {
	if a.searching || a.filter != "" || a.index != 0 {
		return false
	}
	if key == "dm" {
		return a.screen == "channels" && a.server.ID == "dm"
	}
	return a.screen == "guilds"
}

func (a *App) livePullNeeded() bool {
	s := &a.live
	return s.refresh && a.latest() || s.guilds && a.listAtTop("guilds") || s.dms && a.listAtTop("dm")
}

// A single one-shot timer caps E-Ink redraw frequency even when dispatches
// arrive continuously. Waiting for the last event would starve busy channels.
func (a *App) LiveWake() <-chan time.Time {
	s := &a.live
	if a.busy != "" || a.hidden || a.db.NoLive {
		return nil
	}
	if s.wake == nil && s.connected {
		wait := 700 * time.Millisecond
		switch a.db.BatchMS {
		case 300, 3000:
			wait = time.Duration(a.db.BatchMS) * time.Millisecond
		}
		switch {
		case len(s.bumps) > 0 || a.latest() && len(s.incoming) > 0:
		case a.livePullNeeded():
			wait = max(wait, time.Until(s.nextPull))
		default:
			return nil
		}
		s.wake = time.After(wait)
	}
	return s.wake
}

func (a *App) SaveDue() <-chan time.Time {
	if a.busy != "" {
		return nil
	}
	return a.live.saveDue
}
func (a *App) SaveLive() { a.save() }

func (a *App) planLiveSave() {
	if a.vault != nil && a.live.saveDue == nil {
		a.live.saveDue = time.After(10 * time.Second)
	}
}

func (a *App) FlushLive() bool {
	s := &a.live
	s.wake = nil
	if !s.connected || a.hidden || a.busy != "" || a.db.NoLive {
		return false
	}
	changed, repaint := false, false
	for channel, id := range s.bumps {
		list := a.db.Rooms["dm"]
		if client.BumpDM(list, channel, id) {
			changed = true
			if a.screen == "channels" && a.server.ID == "dm" {
				repaint = true
			}
		} else {
			known := false
			for _, item := range list {
				if item.ID == channel {
					known = true
					break
				}
			}
			if !known {
				s.dms = true
			}
		}
	}
	s.bumps = nil
	if a.latest() {
		for _, m := range s.incoming {
			if m.ChannelID == a.room.ID && a.book().insert(m) {
				repaint, changed = true, true
			}
		}
		s.incoming = nil
	}
	if changed {
		a.planLiveSave()
	}
	if a.livePullNeeded() && !time.Now().Before(s.nextPull) {
		s.nextPull = time.Now().Add(3 * time.Second)
		switch {
		case a.latest():
			a.load(false, true)
		case a.listAtTop("dm"):
			a.channels()
		default:
			a.servers()
		}
		return true
	}
	return repaint
}

func newerID(a, b string) bool {
	if len(a) != len(b) {
		return len(a) > len(b)
	}
	return a > b
}

// Merge a push or send acknowledgement once, even if the other arrived first.
func (h *history) insert(m client.Message) bool {
	if m.ID == "" {
		return false
	}
	at := 0
	for at < len(h.Messages) && newerID(h.Messages[at].ID, m.ID) {
		at++
	}
	if at == maxMessages || at < len(h.Messages) && h.Messages[at].ID == m.ID {
		return false
	}
	if len(h.Messages) == maxMessages {
		h.More = true
	} else {
		h.Messages = append(h.Messages, client.Message{})
	}
	copy(h.Messages[at+1:], h.Messages[at:])
	h.Messages[at] = m
	h.pages, h.cards, h.Updated = nil, nil, time.Now()
	return true
}

// Optional local A–Z views must never overwrite the canonical server/DM order.
func displayOrder(items []client.Item, alphabetical bool) []client.Item {
	if !alphabetical {
		return items
	}
	out := append([]client.Item(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// The private channel list has no favorites metadata. Only use a favorite
// supplied by the account's private-channel overrides, not a favorite guild.
func (a *App) inboxOrder(list []client.Item) []client.Item {
	if a.db.AlphaDMs || len(a.db.FavoriteDMs) == 0 {
		return displayOrder(list, a.db.AlphaDMs)
	}
	out := make([]client.Item, 0, len(list))
	for _, favorites := range []bool{true, false} {
		for _, item := range list {
			pinned := !item.Spam && !item.MessageRequest && a.db.FavoriteDMs[item.ID]
			if pinned == favorites {
				out = append(out, item)
			}
		}
	}
	return out
}
