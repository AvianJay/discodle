package ui

import (
	"context"
	"errors"
	"image"
	"path/filepath"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"

	"discodle/internal/call"
	"discodle/internal/client"
	"discodle/internal/vault"
)

// Cached messages are always newest first. A network window and an E-Ink
// page are different: reading never fetches unless we hit the older edge.
const maxChannels = 8
const maxMessages = 80

type history struct {
	Messages []client.Message
	More     bool
	Updated  time.Time
	// Layout is derived from the messages; never serialize it into the vault.
	cards []chatLine
	pages []chatPage
	floor int              // that the pages were made for; see chatFloor
	view  []client.Message // what cards and pages describe; see posts
	// Posts only this account can see. They exist for this visit alone.
	private []client.Message
}

// A merged view may also hold copies of old posts and private replies.
func (h *history) dropLayout() {
	h.pages, h.cards, h.view = nil, nil, nil
}

type library struct {
	Session   string
	AccountID string `json:",omitempty"`
	Servers   []client.Item
	Rooms     map[string][]client.Item
	Books     map[string]*history
	Recent    []string
	Minutes   int
	HideIcons bool `json:",omitempty"`
	// Negative booleans give existing encrypted snapshots the new defaults.
	NoLive        bool            `json:",omitempty"`
	UnlockOffline bool            `json:",omitempty"`
	HidePreviews  bool            `json:",omitempty"`
	AlphaGuilds   bool            `json:",omitempty"`
	AlphaDMs      bool            `json:",omitempty"`
	BatchMS       int             `json:",omitempty"`
	FavoriteDMs   map[string]bool `json:",omitempty"`
	// Notifications are on by default: DMs, mentions, the banner and its text.
	NoDMAlerts      bool `json:",omitempty"`
	NoMentionAlerts bool `json:",omitempty"`
	NoBanner        bool `json:",omitempty"`
	NoAlertText     bool `json:",omitempty"`
	// The typing line is shown and shared unless switched off. A reply
	// notifies its author only if switched on.
	NoTyping    bool `json:",omitempty"`
	QuietTyping bool `json:",omitempty"`
	PingReplies bool `json:",omitempty"`
	// Unsent text stays in App until the reader opts in separately.
	KeepDrafts bool         `json:",omitempty"`
	Drafts     []savedDraft `json:",omitempty"`
	Phrases    []string     `json:",omitempty"`
	TextSize   int          `json:",omitempty"`
	NoSwipes   bool         `json:",omitempty"`
	Bookmarks  []passage    `json:",omitempty"`
	Shortcuts  [5]string    `json:",omitzero"`
	// Zone is a time zone chosen by hand; Home is what the account uses.
	Zone  string            `json:",omitempty"`
	Home  home              `json:",omitzero"`
	Roles map[string]string `json:",omitempty"` // names of roles a post mentioned
	Voice voicePrefs        `json:",omitzero"`
}

type home struct {
	Locale string `json:",omitempty"`
	Zone   string `json:",omitempty"`
}

func empty() library { return library{Rooms: map[string][]client.Item{}, Books: map[string]*history{}} }

// Keep directories needed to reach offline conversations. Don't permanently
// retain every channel of every server the reader ever opened.
func (l *library) directory(guild string, rooms []client.Item) {
	l.Rooms[guild] = rooms
	for key, list := range l.Rooms {
		if key == guild {
			continue
		}
		keep := false
		for _, room := range list {
			if l.Books[room.ID] != nil {
				keep = true
				break
			}
		}
		if !keep {
			delete(l.Rooms, key)
		}
	}
}

func (l *library) touch(id string) *history {
	for i, k := range l.Recent {
		if k == id {
			l.Recent = append(l.Recent[:i], l.Recent[i+1:]...)
			break
		}
	}
	l.Recent = append(l.Recent, id)
	if len(l.Recent) > maxChannels {
		delete(l.Books, l.Recent[0])
		l.Recent = l.Recent[1:]
	}
	if l.Books[id] == nil {
		l.Books[id] = &history{More: true}
	}
	return l.Books[id]
}
func (h *history) update(rows []client.Message, older bool) {
	h.dropLayout()
	// Never splice disconnected windows after a long gap. The intersection
	// anchors our new tail; edits and deletions in the refreshed range win.
	more := len(rows) == client.Batch
	if older {
		rows = append(h.Messages, rows...)
	} else if more {
		for i, m := range h.Messages {
			if m.ID == rows[len(rows)-1].ID {
				rows = append(rows, h.Messages[i+1:]...)
				more = h.More
				break
			}
		}
	}
	if len(rows) > maxMessages {
		// Clipping the slice alone would still pin the discarded posts'
		// attachments and embeds through its backing array.
		clear(rows[maxMessages:])
		rows = rows[:maxMessages:maxMessages]
		more = true
	}
	h.Messages = rows
	h.More = more
	if !older {
		h.Updated = time.Now()
	}
}

type App struct {
	*paper
	pics                               identityStore
	filter                             string
	searching                          bool
	folded                             map[string]bool
	selectedServerPage                 int
	db                                 library
	live                               liveState
	voice                              voiceState
	alerts                             alertState
	shots                              shotState
	api                                *client.Client
	vault                              *vault.Vault
	path                               string
	pending                            client.Login
	method                             client.Method
	smsSent, reauth                    bool
	challenge                          *client.AuthError
	diag                               string
	verifiedSession, verifiedID        string
	newClient                          func(string) *client.Client
	startLive                          func(*client.Client) liveStream
	startCall                          func(call.Gateway, string, string, call.Options) talk
	login, secret, code, pass, confirm string
	keyState
	interactionState
	composer
	sessionDrafts               []savedDraft
	phrases                     phraseState
	picker                      reactionPicker
	readingFrom, resizeAnchor   string
	shelf                       shelfState
	jump                        jump
	paging                      pageTurns
	sheet                       sheetState
	command                     commandState
	awaiting                    *awaited
	chores                      choreList
	typing                      []typist
	sharedTyping                time.Time
	place                       place
	zonePage                    int
	detailFrom, optionsFrom     string // where Back leads
	appsFrom                    string
	cmds                        map[string][]client.Command // see commandScope
	guilds                      map[string]*client.Guild    // nil for one that did not answer
	otherRooms                  map[string]string
	wantRoles                   string // a server whose role names a post needs
	unnamed                     []string
	tapped                      image.Point
	modalValue                  string
	mediaTitle                  string
	revealed                    bool
	screen, returnTo            string
	server, room                client.Item
	index, page, detailPage     int
	archive                     *history
	cursors                     []string
	selected                    client.Message
	photo                       *image.Gray
	zoom                        photoZoom
	imageFrom                   string
	notice, busy                string
	offline, hidden, quit, full bool
	lost                        bool // offline because a request got no answer
	turns                       int
	Ready                       chan func() bool // apply a result and report whether to repaint
	// See task.go. busy is the running task's label, "" for none.
	task, finishing *task
	ended           chan struct{} // closed when the latest job lets go of its client
	held            *held
	// Online reports whether the device has a network; nil if unknown.
	Online func() bool
	// OpenLink shows an http(s) address in the device browser and returns
	// once it is in front. Nil where there is none; the button is not drawn.
	OpenLink func(string) error
	// Outlet plays the sound of a call. Nil where there is no way to.
	Outlet Outlet
	// Gesture is true when the touch panel can be read for the screenshot
	// gesture. It only changes what Settings and the picker say.
	Gesture bool
}

func New(assetDir, path string) (*App, error) {
	p, err := newPaper(assetDir)
	if err != nil {
		return nil, err
	}
	a := &App{paper: p, api: client.New(""), newClient: client.New, db: empty(), screen: "login", path: path, Ready: make(chan func() bool, 1)}
	p.names, p.me = a.nameOf, func() string { return a.db.AccountID }
	a.startLive = func(c *client.Client) liveStream { return liveConn{c.StartLive()} }
	a.startCall = func(g call.Gateway, guild, channel string, o call.Options) talk {
		return call.Start(g, guild, channel, o)
	}
	a.loadLanguage(filepath.Dir(path))
	a.shots = shotState{dir: filepath.Join(filepath.Dir(path), "screenshots"), stale: true}
	a.imeDir = assetDir
	if vault.Exists(path) {
		a.screen = "unlock"
	}
	return a, nil
}
func (a *App) Done() bool  { return a.quit }
func (a *App) Clean() bool { full := a.full; a.full = false; return full }
func (a *App) Hide(hide bool) {
	a.hidden = hide
	if !hide {
		// A covered page does not wake to erase an overlay. Consume
		// elapsed deadlines before the first redraw, not one frame later.
		select {
		case <-a.alerts.due:
			a.ExpireBanner()
		default:
		}
		select {
		case <-a.shots.toastDue:
			a.ExpireToast()
		default:
		}
		return
	}
	a.paging = pageTurns{}
	if a.voice.call != nil {
		a.hangUp()
		a.voice.over = "The call ended when Discodle was covered."
	}
	a.suspend()
	a.pauseLive()
	a.pics.cancel()
	a.secret, a.code, a.pass, a.confirm = "", "", "", ""
	if a.field == "login" {
		a.edit("")
	}
	a.full = true
}

// Trim releases work that can be rebuilt locally, only after a sustained
// hide. Keep the page position, draft (including phonetics), offline library
// and downloaded pictures: returning must not depend on a network request.
func (a *App) Trim() {
	if !a.hidden {
		return
	}
	a.api.DropIdle()
	a.Gray, a.buttons = nil, nil
	clear(a.faces)
	a.pics.wanted = nil
	a.layer = keyLayer{}
	if a.keyboard != "注音" {
		a.ime = nil
	}
	a.relayout()
}

func (a *App) Interval() time.Duration {
	if a.hidden || a.busy != "" || a.held != nil || !a.latest() || a.live.connected {
		return 0
	}
	// Without Live nothing else would notice that the connection is back.
	if a.offline && !(a.lost && a.db.NoLive) {
		return 0
	}
	return a.pollPeriod()
}

// A quiet poll has no progress indicator. Only repaint on completion,
// or once when the route disappears and no request can start.
func (a *App) Tick() bool {
	if a.Interval() == 0 {
		return false
	}
	stale := a.live.stale
	a.load(false, true)
	return a.task == nil && !stale
}

func (a *App) move(screen string) {
	a.paging = pageTurns{}
	a.pics.cancel()
	a.drop() // Only a read can still be running here; see Tap.
	a.held = nil
	a.screen = screen
	a.notice = ""
	if screen == "messages" {
		a.clearAlert(a.room.ID) // On screen now; local only, nothing is acknowledged.
	}
	if screen == "guilds" || screen == "channels" {
		a.clearJump()
	}
	a.shots.confirm, a.shots.stale = false, true
	a.edit("")
	a.turns++
	if a.turns >= 8 {
		a.full = true
		a.turns = 0
	}
}

func (a *App) save() bool {
	a.live.saveDue = nil
	if a.vault != nil {
		if err := a.vault.Save(a.db); err != nil {
			a.notice = "Could not update offline copy."
			return false
		}
	}
	return true
}

// explain words an error for the status line. The two with a number in them
// are put together here; the others are fixed text, translated when shown.
func explain(e error) string {
	var wait client.WaitError
	var status client.StatusError
	switch {
	case errors.As(e, &wait):
		return trf("Rate limit. Wait %d s.", wait.Seconds)
	case errors.As(e, &status):
		return trf("Discord refused request (HTTP %d).", status.Code)
	}
	return e.Error()
}
func (a *App) fail(e error) {
	a.notice = explain(e)
	if errors.Is(e, client.ErrOffline) {
		a.offline, a.lost = true, true
		if t := a.finishing; t != nil && t.kind == reads {
			switch {
			case t.quiet():
				a.notice = "" // The header and the status say it already.
			case !a.online():
				a.hold(t.again) // Wi-Fi went away underneath it.
			}
		}
	}
	if errors.Is(e, client.ErrExpired) {
		a.expiredSession()
		return
	}
	if errors.Is(e, client.ErrDenied) {
		a.offline, a.lost = true, false
	}
}
func (a *App) storage(create bool) {
	pass := a.pass
	if create && (utf8.RuneCountInString(pass) < 10 || a.confirm != pass) {
		a.notice = "Use 10+ characters and match both fields."
		return
	}
	if pass == "" {
		a.notice = "Enter your local passphrase."
		return
	}
	a.pass = ""
	a.confirm = ""
	a.edit("")
	path, db := a.path, a.db
	a.local("Opening secure storage…", func() func() {
		var v *vault.Vault
		var err error
		var data library
		if create {
			v, err = vault.Create(path, pass, db)
		} else {
			v, err = vault.Open(path, pass, &data)
		}
		return func() {
			if err != nil {
				if create {
					a.notice = "Could not create encrypted storage."
				} else {
					a.notice = "Wrong passphrase or damaged offline copy."
				}
				return
			}
			if !create {
				if data.Session == "" || data.Books == nil || data.Rooms == nil {
					a.notice = "Invalid offline copy."
					return
				}
				a.db = data
				// Older snapshots did not record DM activity. Use the cached
				// message ID until the first online directory refresh.
				inbox := a.db.Rooms["dm"]
				for i := range inbox {
					if h := a.db.Books[inbox[i].ID]; h != nil && len(h.Messages) > 0 && inbox[i].LastMessageID == "" {
						inbox[i].LastMessageID = h.Messages[0].ID
					}
				}
				client.SortDMs(inbox)
				a.settle()
				if a.Outlet != nil {
					a.Outlet.Choose(a.db.Voice.Headset, false)
				}
				a.api = a.newClient(data.Session)
				a.offline, a.lost = true, false
				a.move("guilds")
				if data.UnlockOffline {
					a.notice = "Local copy. Tap Sync to refresh."
				} else if !data.NoLive {
					a.live.autoConnect = true
				} else {
					a.vault = v
					a.servers()
					return
				}
			} else if a.returnTo == "remember" {
				a.vault = v
				a.startReading()
				return
			} else {
				a.move("settings")
				a.notice = "Encrypted offline storage enabled."
			}
			a.vault = v
		}
	})
}
func (a *App) forget() {
	if (a.vault != nil || a.returnTo == "unlock") && vault.Delete(a.path) != nil {
		a.notice = "Could not remove local file."
		return
	}
	// Screenshots are pictures of the same messages. They go with the copy,
	// but one that cannot be deleted must not keep the session in memory.
	left := clearShots(a.shots.dir) != nil
	a.shots.erased++
	a.closeClient()
	a.resetViews()
	a.api = a.newClient("")
	a.clearAuth()
	a.reauth = false
	a.db = empty()
	a.settle()
	a.vault = nil
	a.move("login")
	if left {
		a.notice = "Some screenshots could not be deleted."
	}
	a.full = true
}
func (a *App) resetViews() {
	a.hangUp()
	a.voice = voiceState{ending: a.voice.ending}
	a.resetLive()
	a.alerts = alertState{}
	a.shots = shotState{dir: a.shots.dir, stale: true, saving: a.shots.saving, erased: a.shots.erased}
	a.pics.cancel()
	a.pics = identityStore{}
	a.filter = ""
	a.searching = false
	a.folded = nil
	a.selectedServerPage = 0
	a.selected = client.Message{}
	a.interactionState = interactionState{}
	a.modalValue, a.mediaTitle = "", ""
	a.revealed = false
	a.photo, a.zoom = nil, photoZoom{}
	a.archive, a.cursors = nil, nil
	a.composer, a.sheet, a.command = composer{}, sheetState{}, commandState{}
	a.sessionDrafts, a.phrases = nil, phraseState{}
	a.picker = reactionPicker{}
	a.readingFrom, a.resizeAnchor = "", ""
	a.clearJump()
	a.awaiting, a.chores, a.typing = nil, choreList{}, nil
	a.cmds, a.guilds, a.otherRooms = nil, nil, nil
	a.wantRoles, a.unnamed = "", nil
	a.server = client.Item{}
	a.room = client.Item{}
	a.index = 0
	a.page = 0
	a.detailPage = 0
	a.imageFrom = ""
	a.offline = false
	a.returnTo = ""
}
func (a *App) logout() {
	a.hangUp()
	a.pauseLive()
	a.write("Signing out…", "Stopped waiting. Discord may have signed out this session.", func(_ context.Context, api *client.Client) func() {
		err := api.Logout()
		return func() {
			if err != nil && !errors.Is(err, client.ErrExpired) {
				a.fail(err)
				return
			}
			a.forget()
		}
	})
}
func (a *App) servers() {
	// Pre-0.3.2 vaults have no account ID. Bind them on an explicit Sync
	// while the stored session is still valid, never during offline unlock.
	bindAccount := a.vault != nil && a.db.AccountID == ""
	previous := a.db.Servers
	var place *client.Place
	if a.needsHome() {
		place = new(client.Place)
	}
	a.live.guilds = false
	owed := func() { a.live.guilds = true }
	a.fetch(task{label: "Loading servers…", owed: owed}, func(_ context.Context, api *client.Client) func() {
		var id string
		if bindAccount {
			var err error
			id, err = api.CheckSession()
			if err != nil {
				return func() { a.fail(err) }
			}
		}
		rows, err := api.OrderedGuilds(previous, place)
		return func() {
			if err != nil {
				a.fail(err)
				return
			}
			a.offline, a.live.guilds = false, false
			if bindAccount {
				a.db.AccountID = id
			}
			a.db.Servers = rows
			a.db.Bookmarks = slices.DeleteFunc(a.db.Bookmarks, func(p passage) bool {
				return p.Guild != "dm" && !slices.ContainsFunc(rows, func(g client.Item) bool { return g.ID == p.Guild })
			})
			if place != nil {
				a.learnHome(*place)
			}
			a.index, a.selectedServerPage = 0, 0
			a.save()
		}
	})
}
func (a *App) channels() {
	guild := a.server.ID
	var owed func()
	if guild == "dm" {
		a.live.dms = false
		owed = func() { a.live.dms = true }
	}
	a.fetch(task{label: "Loading channels…", owed: owed}, func(_ context.Context, api *client.Client) func() {
		rows, others, err := api.Rooms(guild)
		return func() {
			if err != nil {
				if errors.Is(err, client.ErrDenied) {
					delete(a.db.Rooms, guild)
					a.db.pruneBookmarks(guild, nil)
					a.save()
				}
				a.fail(err)
				return
			}
			a.offline = false
			if guild == "dm" {
				a.live.dms = false
			}
			a.index = 0
			a.learnRooms(guild, rows, others)
			a.save()
		}
	})
}
func (a *App) choose(row client.Item) {
	if a.screen == "guilds" {
		a.openServer(row)
		return
	}
	if row.Voice {
		a.openVoice(a.server, row)
		return
	}
	a.enter(row)
}

// learnRooms takes in a server's channel list, or that of the DMs.
func (a *App) learnRooms(guild string, rows []client.Item, others map[string]string) {
	a.db.pruneBookmarks(guild, rows)
	a.db.directory(guild, rows)
	if guild != "dm" {
		a.otherRooms = others
	}
	for _, row := range rows {
		if row.ID == a.room.ID {
			a.room = row // What this account may do there can have changed.
		}
		if row.ID == a.voice.room.ID {
			a.callIn(row)
		}
	}
}

// leaveRoom drops what belonged to one visit of a conversation.
func (a *App) leaveRoom() {
	if h := a.db.Books[a.room.ID]; h != nil && h.private != nil {
		h.private = nil
		h.dropLayout()
	}
	a.typing, a.awaiting = nil, nil
	a.never("typing")
	a.never("answer")
	a.never("advice")
	a.sharedTyping = time.Time{}
	a.composer, a.command = composer{}, commandState{}
}

// enter opens a conversation of the current server from any screen.
func (a *App) enter(row client.Item) {
	h := a.selectRoom(row)
	if !a.offline || len(h.Messages) == 0 {
		a.load(false, false)
	}
}

// selectRoom changes the visit without fetching the head. A search hit or
// unsent draft is already here and must not be displaced by a history read.
func (a *App) selectRoom(row client.Item) *history {
	if a.room.ID != row.ID {
		a.leaveRoom()
	}
	a.searching = false
	a.live.misses = 0
	a.live.readPaused = false
	if a.live.reason == "REST history" {
		a.live.reason = ""
	}
	a.live.clearRoom()
	a.room = row
	a.newest()
	a.move("messages")
	return a.db.touch(row.ID)
}
func (a *App) openServer(row client.Item) {
	a.live.clearRoom()
	if a.server.ID != row.ID {
		a.room = client.Item{}
	}
	if a.screen == "guilds" && a.filter == "" {
		a.selectedServerPage = a.index
	}
	a.index = 0
	a.filter = ""
	a.searching = false
	a.folded = nil
	a.server = row
	a.move("channels")
	if !a.offline || a.db.Rooms[row.ID] == nil {
		a.channels()
	}
}
func (a *App) load(older, automatic bool) {
	id := a.room.ID
	h := a.db.Books[id]
	// Identical content can still mean a visible recovery or a cleared
	// notice. Only an ordinary poll of an up-to-date page can stay quiet.
	quiet := automatic && a.latest() && !a.live.stale && !a.live.refresh &&
		!a.live.readPaused && !a.offline && a.notice == ""
	if !older {
		a.live.clearRoom()
	}
	before := ""
	if older && len(h.Messages) > 0 {
		before = h.Messages[len(h.Messages)-1].ID
	}
	t := task{label: "Refreshing…"}
	if !older {
		t.owed = func() { a.live.stale = true }
	}
	if automatic {
		t.label = "auto"
	}
	a.fetch(t, func(_ context.Context, api *client.Client) func() {
		rows, err := api.History(id, before)
		return func() {
			if err != nil {
				if errors.Is(err, client.ErrDenied) {
					a.historyDenied()
				}
				if !older || errors.Is(err, client.ErrDenied) {
					a.liveReadFailed(err)
				}
				a.fail(err)
				return
			}
			if !older {
				a.live.misses = 0
				a.live.readPaused, a.live.stale = false, false
				if a.live.reason == "REST history" {
					a.live.reason = ""
				}
			}
			a.offline = false
			a.notice = ""
			if !older {
				a.newest()
			}
			if automatic && len(rows) == min(client.Batch, len(h.Messages)) && reflect.DeepEqual(rows, h.Messages[:len(rows)]) {
				a.finishing.unchanged = quiet
				return
			}
			previous := len(h.Messages)
			a.reconcileBookmarks(rows, before)
			h.update(rows, older)
			if !older && a.server.ID == "dm" && len(rows) > 0 {
				client.BumpDM(a.db.Rooms["dm"], id, rows[0].ID)
			}
			if older && len(rows) > 0 {
				a.page = a.pageContaining(h, previous)
			}
			a.save()
		}
	})
}

// Don't continue displaying history or excerpts if access is withdrawn.
func (a *App) historyDenied() {
	id := a.room.ID
	if h := a.db.Books[id]; h != nil {
		*h = history{}
	}
	a.db.Bookmarks = slices.DeleteFunc(a.db.Bookmarks, func(p passage) bool { return p.Channel == id })
	a.newest()
	a.selected, a.sheet.pins = client.Message{}, pinList{}
	a.save()
}

func (a *App) book() *history {
	if a.archive != nil {
		return a.archive
	}
	return a.db.Books[a.room.ID]
}

// Past the offline window, retain only one additional REST batch plus its
// cursor trail. Returning to a previous batch refetches it; Sync jumps home.
func (a *App) browse(older bool) {
	id := a.room.ID
	trail := a.cursors
	if older {
		ms := a.book().Messages
		trail = append(trail, ms[len(ms)-1].ID)
	} else {
		trail = trail[:len(trail)-1]
		if len(trail) == 0 {
			a.archive, a.cursors = nil, nil
			a.page = len(a.paginate(a.book())) - 1
			a.move("messages")
			return
		}
	}
	a.read("Loading history…", func(_ context.Context, api *client.Client) func() {
		rows, err := api.History(id, trail[len(trail)-1])
		return func() {
			if err != nil {
				if errors.Is(err, client.ErrDenied) {
					a.historyDenied()
					a.liveReadFailed(err)
				}
				a.fail(err)
				return
			}
			if a.reconcileBookmarks(rows, trail[len(trail)-1]) {
				a.planLiveSave()
			}
			if len(rows) == 0 {
				if older {
					a.book().More = false
				}
				a.notice = "No more messages. Sync for recent posts."
				return
			}
			a.archive = &history{Messages: rows, More: len(rows) == client.Batch}
			a.cursors = trail
			a.page = 0
			if !older {
				a.page = len(a.paginate(a.book())) - 1
			}
			a.offline = false
			a.move("messages")
		}
	})
}

const (
	sendUncertain = "Send uncertain. Check history before retry."
	unconfirmed   = "Stopped waiting. It may still have gone through."
)

func (a *App) reaction(emoji string) {
	id := a.room.ID
	m := a.selected
	if isPrivate(m) || emoji == "" || m.ChannelID != "" && m.ChannelID != id {
		return
	}
	emoji, _, me := reactionCount(&m, emoji)
	add := !me
	a.write("Updating reaction…", unconfirmed, func(_ context.Context, api *client.Client) func() {
		err := api.React(id, m.ID, emoji, add)
		return func() {
			if err != nil {
				a.refused(err, "Discord did not let you change this reaction.")
				return
			}
			a.offline = false
			found := false
			var rr []client.Reaction
			for _, r := range m.Reactions {
				if r.Emoji.ID == "" && r.Emoji.Name == emoji {
					found = true
					r.Me = add
					if add {
						r.Count++
					} else {
						r.Count--
					}
				}
				if r.Count > 0 {
					rr = append(rr, r)
				}
			}
			if !found {
				rr = append(rr, client.Reaction{Emoji: client.Emoji{Name: emoji}, Count: 1, Me: true})
			}
			m.Reactions = rr
			a.selected = m
			a.replacePost(m)
			if a.screen == "reactions" {
				a.closeReactions()
			}
			a.save()
		}
	})
}
func (a *App) image() {
	attachment, ok := a.selected.Image()
	if !ok {
		return
	}
	title := attachment.Filename
	if title == "Image preview" { // The client's own name for one without.
		title = tr(title)
	}
	a.previewMedia(attachment, title)
}
func (a *App) previewMedia(attachment client.Attachment, title string) {
	if !attachment.Allowed() {
		a.notice = "Preview unavailable. Open in Discord."
		return
	}
	a.imageFrom = a.screen
	a.read("Loading image…", func(ctx context.Context, api *client.Client) func() {
		im, err := api.Preview(ctx, attachment)
		return func() {
			if err != nil {
				a.fail(err)
				return
			}
			a.photo, a.zoom = im, photoZoom{}
			a.pics.put("media:"+attachment.URL, smallImage(im, 128))
			a.mediaTitle = title
			a.move("photo")
			a.full = true
		}
	})
}
