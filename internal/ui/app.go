package ui

import (
	"errors"
	"image"
	"path/filepath"
	"reflect"
	"time"
	"unicode/utf8"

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
	h.pages = nil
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
	login, secret, code, pass, confirm string
	keyState
	interactionState
	modalValue                  string
	mediaTitle                  string
	revealed                    bool
	screen, returnTo            string
	server, room                client.Item
	index, page, detailPage     int
	archive                     *history
	cursors                     []string
	selected                    client.Message
	reply, draft                string
	photo                       *image.Gray
	imageFrom                   string
	notice, busy                string
	offline, hidden, quit, full bool
	turns                       int
	Ready                       chan func()
	// OpenLink shows an http(s) address in the device browser and returns
	// once it is in front. Nil where there is none; the button is not drawn.
	OpenLink func(string) error
	// Gesture is true when the touch panel can be read for the screenshot
	// gesture. It only changes what Settings and the picker say.
	Gesture bool
}

func New(assetDir, path string) (*App, error) {
	p, err := newPaper(assetDir)
	if err != nil {
		return nil, err
	}
	a := &App{paper: p, api: client.New(""), newClient: client.New, db: empty(), screen: "login", path: path, Ready: make(chan func(), 1)}
	a.startLive = func(c *client.Client) liveStream { return c.StartLive() }
	a.shots = shotState{dir: filepath.Join(filepath.Dir(path), "screenshots"), stale: true}
	if err := a.initKeyboard(assetDir); err != nil {
		return nil, err
	}
	if vault.Exists(path) {
		a.screen = "unlock"
	}
	return a, nil
}
func (a *App) Done() bool  { return a.quit }
func (a *App) Clean() bool { full := a.full; a.full = false; return full }
func (a *App) Hide(hide bool) {
	a.hidden = hide
	if hide {
		a.pauseLive()
		a.pics.cancel()
		a.secret, a.code, a.pass, a.confirm = "", "", "", ""
		if a.field == "login" {
			a.edit("")
		}
		a.full = true
	}
}
func (a *App) Interval() time.Duration {
	if a.hidden || a.busy != "" || a.screen != "messages" || a.page != 0 || a.archive != nil || a.offline || a.live.connected {
		return 0
	}
	return a.pollPeriod()
}
func (a *App) Tick() {
	if a.Interval() > 0 {
		a.load(false, true)
	}
}
func (a *App) Tap(x, y int) {
	if a.busy != "" || a.hidden {
		if a.busy == "auto" {
			a.notice = "Refreshing…  ·  Please wait"
		}
		return
	}
	if a.notice != "" && (a.screen == "messages" && y >= 1200 && y < 1300 || !a.searching && (a.screen == "guilds" || a.screen == "channels") && y >= 1312) {
		a.notice = ""
		return
	}
	for _, b := range a.buttons {
		if image.Pt(x, y).In(b.r) {
			a.notice = ""
			b.run()
			return
		}
	}
}
func (a *App) move(screen string) {
	a.pics.cancel()
	a.screen = screen
	a.notice = ""
	if screen == "messages" {
		a.clearAlert(a.room.ID) // On screen now; local only, nothing is acknowledged.
	}
	a.shots.confirm, a.shots.stale = false, true
	a.edit("")
	a.turns++
	if a.turns >= 8 {
		a.full = true
		a.turns = 0
	}
}

// Only the event loop mutates UI state. While a request runs we still
// service exposures and WM close, but do not start another transaction.
func (a *App) work(label string, job func() func()) {
	a.busy = label
	go func() { done := job(); a.Ready <- func() { a.busy = ""; done() } }()
}
func (a *App) save() {
	a.live.saveDue = nil
	if a.vault != nil {
		if err := a.vault.Save(a.db); err != nil {
			a.notice = "Could not update offline copy."
		}
	}
}
func (a *App) fail(e error) {
	a.notice = e.Error()
	if errors.Is(e, client.ErrOffline) {
		a.offline = true
	}
	if errors.Is(e, client.ErrExpired) {
		a.expiredSession()
		return
	}
	if errors.Is(e, client.ErrDenied) {
		a.offline = true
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
	a.work("Opening secure storage…", func() func() {
		var v *vault.Vault
		var err error
		var data library
		if create {
			v, err = vault.Create(a.path, pass, a.db)
		} else {
			v, err = vault.Open(a.path, pass, &data)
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
				a.api = a.newClient(data.Session)
				a.offline = true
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
	a.api.Close()
	a.resetViews()
	a.api = a.newClient("")
	a.clearAuth()
	a.reauth = false
	a.db = empty()
	a.vault = nil
	a.move("login")
	if left {
		a.notice = "Some screenshots could not be deleted."
	}
	a.full = true
}
func (a *App) resetViews() {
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
	a.photo = nil
	a.archive, a.cursors = nil, nil
	a.draft = ""
	a.reply = ""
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
	a.pauseLive()
	a.work("Signing out…", func() func() {
		err := a.api.Logout()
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
	a.live.guilds = false
	a.work("Loading servers…", func() func() {
		var id string
		if bindAccount {
			var err error
			id, err = a.api.CheckSession()
			if err != nil {
				return func() { a.fail(err) }
			}
		}
		rows, err := a.api.OrderedGuilds(previous)
		return func() {
			if err != nil {
				a.fail(err)
				return
			}
			a.offline = false
			if bindAccount {
				a.db.AccountID = id
			}
			a.db.Servers = rows
			a.index, a.selectedServerPage = 0, 0
			a.save()
		}
	})
}
func (a *App) channels() {
	guild := a.server.ID
	if guild == "dm" {
		a.live.dms = false
	}
	a.work("Loading channels…", func() func() {
		rows, err := a.api.Channels(guild)
		return func() {
			if err != nil {
				if errors.Is(err, client.ErrDenied) {
					delete(a.db.Rooms, guild)
					a.save()
				}
				a.fail(err)
				return
			}
			a.offline = false
			a.index = 0
			a.db.directory(guild, rows)
			a.save()
		}
	})
}
func (a *App) choose(row client.Item) {
	if a.screen == "guilds" {
		a.openServer(row)
		return
	}
	a.enter(row)
}

// enter opens a conversation of the current server from any screen.
func (a *App) enter(row client.Item) {
	a.searching = false
	a.live.misses = 0
	a.live.readPaused = false
	if a.live.reason == "REST history" {
		a.live.reason = ""
	}
	a.live.clearRoom()
	a.room = row
	a.page = 0
	a.archive, a.cursors = nil, nil
	a.move("messages")
	h := a.db.touch(row.ID)
	if !a.offline || len(h.Messages) == 0 {
		a.load(false, false)
	}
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
	if !older {
		a.live.clearRoom()
	}
	before := ""
	if older && len(h.Messages) > 0 {
		before = h.Messages[len(h.Messages)-1].ID
	}
	label := "Refreshing…"
	if automatic {
		label = "auto"
	}
	a.work(label, func() func() {
		rows, err := a.api.History(id, before)
		return func() {
			if err != nil {
				if errors.Is(err, client.ErrDenied) {
					// Do not continue displaying history if Discord withdraws access.
					*h = history{}
					a.archive, a.cursors = nil, nil
					a.selected = client.Message{}
					a.save()
				}
				if !older || errors.Is(err, client.ErrDenied) {
					a.liveReadFailed(err)
				}
				a.fail(err)
				return
			}
			if !older {
				a.live.misses = 0
				a.live.readPaused = false
				if a.live.reason == "REST history" {
					a.live.reason = ""
				}
			}
			a.offline = false
			a.notice = ""
			if !older {
				a.page, a.archive, a.cursors = 0, nil, nil
			}
			if automatic && len(rows) == min(client.Batch, len(h.Messages)) && reflect.DeepEqual(rows, h.Messages[:len(rows)]) {
				return
			}
			previous := len(h.Messages)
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
	a.work("Loading history…", func() func() {
		rows, err := a.api.History(id, trail[len(trail)-1])
		return func() {
			if err != nil {
				a.fail(err)
				return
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

func (a *App) post() {
	text, id, reply := a.draft, a.room.ID, a.reply
	a.work("Sending…", func() func() {
		m, e := a.api.Send(id, text, reply)
		return func() {
			if e != nil {
				a.fail(e)
				if e == client.ErrOffline {
					a.notice = "Send uncertain. Check history before retry."
				}
				return
			}
			a.draft = ""
			a.reply = ""
			a.page, a.archive, a.cursors = 0, nil, nil
			a.offline = false
			a.move("messages")
			h := a.book()
			h.insert(m)
			if a.server.ID == "dm" {
				client.BumpDM(a.db.Rooms["dm"], id, m.ID)
			}
			a.save()
		}
	})
}
func (a *App) reaction(emoji string) {
	id := a.room.ID
	m := a.selected
	add := true
	for _, r := range m.Reactions {
		if r.Emoji.ID == "" && r.Emoji.Name == emoji {
			add = !r.Me
		}
	}
	a.work("Updating reaction…", func() func() {
		err := a.api.React(id, m.ID, emoji, add)
		return func() {
			if err != nil {
				a.fail(err)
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
			h := a.book()
			h.pages = nil
			for i := range h.Messages {
				if h.Messages[i].ID == m.ID {
					h.Messages[i] = m
				}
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
	a.previewMedia(attachment, attachment.Filename)
}
func (a *App) previewMedia(attachment client.Attachment, title string) {
	if !attachment.Allowed() {
		a.notice = "Preview unavailable. Open in Discord."
		return
	}
	a.imageFrom = a.screen
	a.work("Loading image…", func() func() {
		im, err := a.api.Preview(attachment)
		return func() {
			if err != nil {
				a.fail(err)
				return
			}
			a.photo = im
			a.pics.put("media:"+attachment.URL, smallImage(im, 128))
			a.mediaTitle = title
			a.move("photo")
			a.full = true
		}
	})
}
