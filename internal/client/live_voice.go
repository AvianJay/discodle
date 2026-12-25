package client

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Voice channels as the main gateway sees them: who is in which one, and the
// messages by which this account joins. The sound takes another way, for which
// the gateway only hands out a ticket; see the voice package.

// VoiceState is where one person is.
type VoiceState struct {
	Guild   string // "" for a private call
	Channel string // "" for somebody who left
	User    User   // with the ID alone where Discord said no more
	Session string // of the device that person uses
	// What people chose for themselves, and what a moderator did to them.
	// Suppressed is the audience of a stage.
	SelfMute, SelfDeaf, Mute, Deaf, Suppressed bool
}

// Silent is true for somebody who cannot be heard, for whatever reason.
func (s VoiceState) Silent() bool {
	return s.SelfMute || s.SelfDeaf || s.Mute || s.Deaf || s.Suppressed
}

// Deafened is true for somebody who does not hear the others.
func (s VoiceState) Deafened() bool { return s.SelfDeaf || s.Deaf }

// VoiceServer is where the sound of a call goes. The token is a credential.
type VoiceServer struct {
	Guild    string `json:"guild_id"`
	Channel  string `json:"channel_id"` // of a private call only
	Token    string `json:"token"`
	Endpoint string `json:"endpoint"` // "" while Discord looks for a server
}

// VoiceSignal is one of the few things that a call waits for.
type VoiceSignal struct {
	// Online names the gateway session that is up now. A session other than
	// before means that Discord has forgotten the call. Offline is the loss
	// of the gateway, which a call survives for a while.
	Online  string
	Offline bool
	State   *VoiceState // of this account
	Server  *VoiceServer
}

type voiceWish struct {
	guild, channel string
	mute, deaf     bool
	names          []string // instead: who are these people?
}

const (
	mostVoiceStates = 5000
	mostNames       = 100     // Discord answers for no more at once
	mostWishes      = 16      // kept while there is no connection
	voiceNonce      = "voice" // of the questions for names
)

// Voices is who is in which voice channel right now. The connection fills it
// and any goroutine may read it.
type Voices struct {
	mu      sync.Mutex
	guilds  map[string]map[string]VoiceState // by guild and user
	total   int
	self    string
	online  string // the session, while the gateway is up
	follow  func(VoiceSignal)
	changed chan struct{}
	wishes  []voiceWish
	wished  chan struct{}
	parting bool // out of a channel, and Discord does not know yet
}

func newVoices() *Voices {
	return &Voices{guilds: make(map[string]map[string]VoiceState), changed: make(chan struct{}, 1), wished: make(chan struct{}, 1)}
}

// Changed reports that something is different. Several changes count as one.
func (v *Voices) Changed() <-chan struct{} { return v.changed }

func (v *Voices) mark() {
	select {
	case v.changed <- struct{}{}:
	default:
	}
}

// Follow has fn called for everything that concerns a call of this account,
// beginning with the session if there is one. It must not block. Nil ends it.
func (v *Voices) Follow(fn func(VoiceSignal)) {
	v.mu.Lock()
	v.follow = fn
	online := v.online
	v.mu.Unlock()
	if fn != nil && online != "" {
		fn(VoiceSignal{Online: online})
	}
}

func (v *Voices) signal(s VoiceSignal) {
	v.mu.Lock()
	if s.Online != "" || s.Offline {
		v.online = s.Online
	}
	fn := v.follow
	v.mu.Unlock()
	if fn != nil {
		fn(s)
	}
}

// Join moves this account into a voice channel, changes how it is shown there
// or, without a channel, takes it out. The answer comes as signals.
func (v *Voices) Join(guild, channel string, mute, deaf bool) {
	if guild != "" && !valid(guild) || channel != "" && !valid(channel) {
		return
	}
	v.wish(voiceWish{guild: guild, channel: channel, mute: mute, deaf: deaf})
}

// Name asks for the names of people that Discord only gave a number for.
func (v *Voices) Name(guild string, users []string) {
	if valid(guild) && len(users) > 0 {
		v.wish(voiceWish{guild: guild, names: users[:min(len(users), mostNames)]})
	}
}

func (v *Voices) wish(w voiceWish) {
	v.mu.Lock()
	if len(v.wishes) >= mostWishes {
		v.wishes = v.wishes[1:] // The latest is the one that counts.
	}
	v.wishes = append(v.wishes, w)
	if w.names == nil {
		v.parting = w.channel == ""
	}
	v.mu.Unlock()
	select {
	case v.wished <- struct{}{}:
	default:
	}
}

// leaving is true while the connection still has to say so.
func (v *Voices) leaving() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.parting && v.online != ""
}

func (v *Voices) granted() []voiceWish {
	v.mu.Lock()
	defer v.mu.Unlock()
	w := v.wishes
	v.wishes = nil
	return w
}

// again puts back what could not be sent. The next connection does it.
func (v *Voices) again(w []voiceWish) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.wishes = append(w, v.wishes...)
}

// renew is for a new session. Discord has forgotten where this account was, and
// the call asks for its place again.
func (v *Voices) renew() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.wishes = slices.DeleteFunc(v.wishes, func(w voiceWish) bool { return w.names == nil })
}

// In lists the people in the voice channels of a server, by name.
func (v *Voices) In(guild string) []VoiceState {
	v.mu.Lock()
	defer v.mu.Unlock()
	list := make([]VoiceState, 0, len(v.guilds[guild]))
	for _, s := range v.guilds[guild] {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := strings.ToLower(list[i].User.Display()), strings.ToLower(list[j].User.Display())
		if a != b {
			return a < b
		}
		return list[i].User.ID < list[j].User.ID
	})
	return list
}

func (v *Voices) reset(self string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.guilds, v.total, v.self = make(map[string]map[string]VoiceState), 0, self
	v.mark()
}

// put needs the lock. A state without a name keeps the one known before.
func (v *Voices) put(s VoiceState, old map[string]VoiceState) {
	if s.User.Username == "" {
		if known := old[s.User.ID]; known.User.Username != "" {
			s.User = known.User
		}
	}
	list := v.guilds[s.Guild]
	if _, ok := list[s.User.ID]; !ok {
		if v.total >= mostVoiceStates {
			return
		}
		v.total++
	}
	if list == nil {
		list = make(map[string]VoiceState)
		v.guilds[s.Guild] = list
	}
	list[s.User.ID] = s
}

func (v *Voices) update(s VoiceState) (own bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	list := v.guilds[s.Guild]
	if s.Channel != "" {
		v.put(s, list)
	} else if _, ok := list[s.User.ID]; ok {
		delete(list, s.User.ID)
		v.total--
	}
	v.mark()
	return s.User.ID == v.self
}

func (v *Voices) replace(guild string, states []VoiceState) {
	v.mu.Lock()
	defer v.mu.Unlock()
	old := v.guilds[guild]
	if len(old) == 0 && len(states) == 0 {
		return
	}
	delete(v.guilds, guild)
	v.total -= len(old)
	for _, s := range states {
		if s.Guild = guild; s.Channel != "" {
			v.put(s, old)
		}
	}
	v.mark()
}

func (v *Voices) name(guild string, people []GuildMember) {
	v.mu.Lock()
	defer v.mu.Unlock()
	list := v.guilds[guild]
	for _, m := range people {
		if s, ok := list[m.User.ID]; ok {
			s.User = m.person()
			list[m.User.ID] = s
		}
	}
	v.mark()
}

// person is the user with the name used in this server.
func (m GuildMember) person() User {
	u := m.User
	if m.Nick != "" {
		u.Member = &Member{Nick: m.Nick}
	}
	return u
}

type wireVoice struct {
	Guild      string       `json:"guild_id"`
	Channel    string       `json:"channel_id"`
	User       string       `json:"user_id"`
	Session    string       `json:"session_id"`
	SelfMute   bool         `json:"self_mute"`
	SelfDeaf   bool         `json:"self_deaf"`
	Mute       bool         `json:"mute"`
	Deaf       bool         `json:"deaf"`
	Suppressed bool         `json:"suppress"`
	Member     *GuildMember `json:"member"`
}

func (w wireVoice) state() (s VoiceState, ok bool) {
	if !valid(w.User) || w.Guild != "" && !valid(w.Guild) || w.Channel != "" && !valid(w.Channel) {
		return s, false
	}
	s = VoiceState{Guild: w.Guild, Channel: w.Channel, User: User{ID: w.User}, Session: w.Session,
		SelfMute: w.SelfMute, SelfDeaf: w.SelfDeaf, Mute: w.Mute, Deaf: w.Deaf, Suppressed: w.Suppressed}
	if w.Member != nil && w.Member.User.ID == w.User {
		s.User = w.Member.person()
	}
	return s, true
}

// guildVoice is one server's part of a snapshot.
type guildVoice struct {
	guild  string
	states []VoiceState
}

func (g *guildVoice) add(raw []byte) {
	var w wireVoice
	if json.Unmarshal(raw, &w) == nil {
		if s, ok := w.state(); ok && len(g.states) < mostVoiceStates {
			g.states = append(g.states, s)
		}
	}
}

// voiceMatters picks the messages whose text is needed for the above. The
// words are only looked for in a message that is small enough to be kept.
func voiceMatters(b []byte) bool {
	return bytes.Contains(b, []byte(`"voice_states"`)) || bytes.Contains(b, []byte(`"endpoint"`)) ||
		bytes.Contains(b, []byte(`"self_mute"`))
}

// snapshot finds the voice states of one or many servers.
func (d *liveData) snapshot(kind string) []guildVoice {
	if d.body == nil {
		return d.voices // The scanner has read a large message already.
	}
	var w struct {
		Guilds []struct {
			ID     string            `json:"id"`
			States []json.RawMessage `json:"voice_states"`
		} `json:"guilds"`
		States  []json.RawMessage `json:"voice_states"`
		Members []GuildMember     `json:"members"`
	}
	// The text is known to be valid. A member of an unexpected type is left
	// out, and costs nothing but itself.
	_ = json.Unmarshal(d.body, &w)
	if kind == "READY_SUPPLEMENTAL" {
		out := make([]guildVoice, len(w.Guilds))
		for i, g := range w.Guilds {
			out[i].guild = g.ID
			for _, raw := range g.States {
				out[i].add(raw)
			}
		}
		return out
	}
	var g guildVoice
	for _, raw := range w.States {
		g.add(raw)
	}
	people := make(map[string]User, len(w.Members))
	for _, m := range w.Members {
		people[m.User.ID] = m.person()
	}
	for i, s := range g.states {
		if u, ok := people[s.User.ID]; ok && u.Username != "" {
			g.states[i].User = u
		}
	}
	return []guildVoice{g}
}

// voice takes the events of voice channels. It returns false for all others.
func (l *Live) voice(kind string, d *liveData) bool {
	switch kind {
	case "VOICE_STATE_UPDATE":
		var w wireVoice
		if json.Unmarshal(d.body, &w) != nil {
			return true
		}
		if s, ok := w.state(); ok && l.voices.update(s) {
			l.voices.signal(VoiceSignal{State: &s})
		}
	case "VOICE_SERVER_UPDATE":
		var s VoiceServer
		if json.Unmarshal(d.body, &s) == nil {
			l.voices.signal(VoiceSignal{Server: &s})
		}
	case "READY_SUPPLEMENTAL":
		for _, g := range d.snapshot(kind) {
			if valid(g.guild) {
				l.voices.replace(g.guild, g.states)
			}
		}
	case "PASSIVE_UPDATE_V1":
		// Without the list, or with an empty one, nobody is there.
		if valid(d.Guild) {
			var states []VoiceState
			for _, g := range d.snapshot(kind) {
				states = append(states, g.states...)
			}
			l.voices.replace(d.Guild, states)
		}
	case "GUILD_MEMBERS_CHUNK":
		if d.Nonce != voiceNonce {
			return false
		}
		l.voices.name(d.Guild, d.people)
	default:
		return false
	}
	return true
}

// grant sends what the call and the display asked for in the meantime.
func (l *Live) grant(s *liveSession, send func(op int, data any) bool) bool {
	wishes := l.voices.granted()
	for i, w := range wishes {
		if !w.send(s, send) {
			l.voices.again(wishes[i:])
			return false
		}
	}
	l.voices.mu.Lock()
	defer l.voices.mu.Unlock()
	l.voices.parting = l.voices.parting && len(l.voices.wishes) > 0
	return true
}

func (w voiceWish) send(s *liveSession, send func(op int, data any) bool) bool {
	if w.names != nil {
		return send(8, map[string]any{"guild_id": []string{w.guild}, "user_ids": w.names, "presences": false, "nonce": voiceNonce})
	}
	var guild, channel any
	if w.guild != "" {
		guild = w.guild
	}
	if w.channel != "" {
		channel = w.channel
		// Who comes and goes is only told for a subscribed server.
		if w.guild != "" && !s.subscribed[w.guild] {
			if !send(37, subscription(w.guild)) {
				return false
			}
			s.subscribed[w.guild] = true
		}
	}
	return send(4, map[string]any{"guild_id": guild, "channel_id": channel, "self_mute": w.mute, "self_deaf": w.deaf, "self_video": false})
}

// goodbye takes this account out of a voice channel when the connection is
// closed right after the call. Without it, the account would seem to stay.
func (l *Live) goodbye(conn *websocket.Conn) {
	for _, w := range l.voices.granted() {
		if w.names == nil && w.channel == "" {
			var guild any
			if w.guild != "" {
				guild = w.guild
			}
			_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
			_ = conn.WriteJSON(map[string]any{"op": 4, "d": map[string]any{"guild_id": guild, "channel_id": nil,
				"self_mute": false, "self_deaf": false}})
		}
	}
}

// subscription asks for the events of one server. typing is the name of the
// basic subscription, not a typing action. No member ranges.
func subscription(guild string) map[string]any {
	return map[string]any{"subscriptions": map[string]any{guild: map[string]bool{"typing": true}}}
}

// voiceGuilds reads the servers of a large READY_SUPPLEMENTAL without keeping
// more than one voice state of it in memory.
func (s *liveScanner) voiceGuilds(f *liveFrame) bool {
	return s.elements(func() bool {
		var g guildVoice
		if s.peek() != '{' {
			return s.skip(1)
		}
		s.i++
		s.space()
		if s.eat('}') {
			return true
		}
		for {
			s.space()
			s.begin(64)
			if !s.quoted() {
				return false
			}
			name := string(s.end())
			s.space()
			if !s.eat(':') {
				return false
			}
			s.space()
			switch name {
			case `"id"`:
				s.begin(64)
				if !s.skip(2) {
					return false
				}
				_ = json.Unmarshal(s.end(), &g.guild)
			case `"voice_states"`:
				if !s.voiceStates(&g) {
					return false
				}
			default:
				if !s.skip(2) {
					return false
				}
			}
			s.space()
			if s.eat('}') {
				if len(g.states) > 0 {
					f.D.voices = append(f.D.voices, g)
				}
				return true
			}
			if !s.eat(',') {
				return false
			}
		}
	})
}

func (s *liveScanner) voiceStates(g *guildVoice) bool {
	return s.elements(func() bool {
		s.begin(8 << 10)
		if !s.skip(3) {
			return false
		}
		if raw := s.end(); raw != nil {
			g.add(raw)
		}
		return true
	})
}

// members reads the people in a large answer. One with many roles takes some
// kilobytes, and nothing but the name of it is kept.
func (s *liveScanner) members(f *liveFrame) bool {
	return s.elements(func() bool {
		if len(f.D.people) >= mostNames {
			return s.skip(3)
		}
		s.begin(16 << 10)
		if !s.skip(3) {
			return false
		}
		var m GuildMember
		if raw := s.end(); raw != nil && json.Unmarshal(raw, &m) == nil && m.User.ID != "" {
			f.D.people = append(f.D.people, m)
		}
		return true
	})
}

// elements calls each for every value of an array, or skips something else.
func (s *liveScanner) elements(each func() bool) bool {
	if s.peek() != '[' {
		return s.skip(1)
	}
	s.i++
	s.space()
	if s.eat(']') {
		return true
	}
	for {
		s.space()
		if !each() {
			return false
		}
		s.space()
		if s.eat(']') {
			return true
		}
		if !s.eat(',') {
			return false
		}
	}
}
