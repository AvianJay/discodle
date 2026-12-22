package client

import (
	"bytes"
	"encoding/json"
	"strconv"
	"time"
)

// Notifications are decided on the connection worker, from the same bounded
// frame the reader already holds. A direct message from someone else and a
// server post that mentions this account are the only two kinds. Everything
// else outside the open channel is still dropped before it reaches the UI.
//
// The rules follow what Discord's own clients do with the account's settings:
// a muted conversation or a "Nothing" level is silent, a muted server still
// lets a mention through, and @everyone counts unless it is suppressed there.
// Role mentions, muted categories, blocked users and Do Not Disturb are not
// known here. Nothing is acknowledged or written back.

// liveUser is READY's own account ID. Other events reuse the key for other
// people; only READY is read.
type liveUser string

func (u *liveUser) UnmarshalJSON(b []byte) error {
	var v struct{ ID string }
	if len(b) <= 16<<10 && json.Unmarshal(b, &v) == nil && valid(v.ID) {
		*u = liveUser(v.ID)
	}
	return nil
}

const (
	levelNothing = 2
	levelInherit = 3
	// Overrides that change nothing are not kept. The rest are bounded
	// together, not per server; past the cap a conversation counts as unmuted.
	maxQuietChannels = 8192
)

type quietRule struct {
	level int8      // 0 all, 1 mentions, 2 nothing, 3 inherit
	muted bool      // until the time below, or until unmuted when it is zero
	until time.Time //
}

// One user_guild_settings row. The private row has an empty guild ID.
type alertRule struct {
	nothing    bool // message_notifications is "Nothing"
	noEveryone bool // suppress_everyone
	channels   map[string]quietRule
}

func (r *alertRule) silent(channel string, now time.Time) bool {
	if r == nil {
		return false
	}
	c, ok := r.channels[channel]
	if ok && c.muted && (c.until.IsZero() || now.Before(c.until)) {
		return true
	}
	if ok && c.level != levelInherit {
		return c.level == levelNothing
	}
	return r.nothing
}

// liveSettings projects READY's user_guild_settings, or one
// USER_GUILD_SETTINGS_UPDATE row, onto what the reader acts on: favorite DMs
// and the rules above. Names, flags and every other preference are skipped.
type liveSettings struct {
	favorites []string              // nil = unknown; empty = none
	rules     map[string]*alertRule // by guild ID, "" for DMs; nil = unknown
	partial   bool                  // rows to merge, not the whole table
}

func (s liveSettings) known() bool { return s.rules != nil }

func (s *liveSettings) UnmarshalJSON(b []byte) error {
	if len(b) > 2<<20 {
		return nil
	}
	partial := false
	if len(b) > 0 && b[0] == '{' {
		var v struct {
			Entries json.RawMessage
			Partial bool
		}
		if json.Unmarshal(b, &v) != nil {
			return nil
		}
		b, partial = v.Entries, v.Partial
	}
	if len(b) == 0 || b[0] != '[' {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if _, err := dec.Token(); err != nil {
		return nil
	}
	out := liveSettings{rules: make(map[string]*alertRule), partial: partial}
	budget := maxQuietChannels
	var row json.RawMessage
	for n := 0; n < 256 && dec.More(); n++ {
		if dec.Decode(&row) != nil {
			break
		}
		guild, rule, favorites, ok := settingsRow(row, &budget)
		if !ok {
			continue
		}
		out.rules[guild] = rule
		if guild == "" {
			out.favorites = favorites
		}
	}
	*s = out
	return nil
}

// settingsUpdate reads a single row, as sent when one server's settings or
// the private-channel overrides change.
func settingsUpdate(b []byte) liveSettings {
	budget := maxQuietChannels
	guild, rule, favorites, ok := settingsRow(b, &budget)
	if !ok {
		return liveSettings{}
	}
	return liveSettings{favorites: favorites, rules: map[string]*alertRule{guild: rule}, partial: true}
}

func settingsRow(b []byte, budget *int) (guild string, rule *alertRule, favorites []string, ok bool) {
	var row struct {
		Guild     json.RawMessage `json:"guild_id"`
		Level     json.RawMessage `json:"message_notifications"`
		Everyone  json.RawMessage `json:"suppress_everyone"`
		Overrides json.RawMessage `json:"channel_overrides"`
	}
	if len(b) > 512<<10 || json.Unmarshal(b, &row) != nil {
		return "", nil, nil, false
	}
	return settingsParts(row.Guild, row.Level, row.Everyone, row.Overrides, budget)
}

// settingsParts is shared with the streaming reader, which captures the same
// four members of an oversized row without decoding the rest.
func settingsParts(guildID, level, everyone, overrides []byte, budget *int) (guild string, rule *alertRule, favorites []string, ok bool) {
	private := string(guildID) == "null"
	if !private {
		guild = string(bytes.Trim(guildID, `"`))
		if !valid(guild) {
			return "", nil, nil, false
		}
	}
	if len(overrides) == 0 || overrides[0] != '[' {
		return "", nil, nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(overrides))
	if _, err := dec.Token(); err != nil {
		return "", nil, nil, false
	}
	rule = &alertRule{nothing: !private && string(level) == strconv.Itoa(levelNothing),
		noEveryone: string(everyone) == "true"}
	if private {
		favorites = make([]string, 0)
	}
	for n := 0; dec.More(); n++ {
		// The three notification members stay raw: an unexpected shape in one
		// of them must not discard the favorites decoded beside it.
		var o struct {
			Channel string `json:"channel_id"`
			Flags   uint32
			Muted   json.RawMessage `json:"muted"`
			Config  json.RawMessage `json:"mute_config"`
			Level   json.RawMessage `json:"message_notifications"`
		}
		if n >= 4096 || dec.Decode(&o) != nil {
			return "", nil, nil, false
		}
		if !valid(o.Channel) {
			continue
		}
		if private && o.Flags&(1<<11) != 0 {
			favorites = append(favorites, o.Channel)
		}
		q := quietRule{level: levelInherit, muted: string(o.Muted) == "true"}
		if v, err := strconv.Atoi(string(o.Level)); err == nil && v >= 0 && v < levelInherit {
			q.level = int8(v)
		}
		if q.muted {
			var config struct {
				End *time.Time `json:"end_time"`
			}
			if json.Unmarshal(o.Config, &config) == nil && config.End != nil {
				q.until = *config.End
			}
		}
		if (q.muted || q.level != levelInherit) && *budget > 0 {
			if rule.channels == nil {
				rule.channels = make(map[string]quietRule)
			}
			rule.channels[o.Channel] = q
			*budget--
		}
	}
	return guild, rule, favorites, true
}

// learn replaces the table from READY, or merges the rows of an update.
func (l *Live) learn(s liveSettings) {
	if !s.partial || l.rules == nil {
		l.rules = s.rules
		return
	}
	for guild, rule := range s.rules {
		l.rules[guild] = rule
	}
}

// alert reports whether a new post should interrupt the reader. It reads only
// identifiers and flags; the caller decodes the text if the answer is yes.
func (l *Live) alert(d *liveData, now time.Time) (notify, mention, group bool) {
	if l.self == "" || len(d.body) == 0 {
		return
	}
	var head struct {
		Author   struct{ ID string }   `json:"author"`
		Mentions []struct{ ID string } `json:"mentions"`
		Everyone bool                  `json:"mention_everyone"`
		Flags    uint64                `json:"flags"`
		Kind     *int                  `json:"channel_type"`
	}
	// An ephemeral reply arrives without a guild ID but is not a DM. A post
	// marked @silent asks not to notify anyone.
	const ephemeral, silent = 1 << 6, 1 << 12
	if json.Unmarshal(d.body, &head) != nil || !valid(head.Author.ID) || head.Author.ID == l.self ||
		head.Flags&(ephemeral|silent) != 0 {
		return
	}
	for _, u := range head.Mentions {
		mention = mention || u.ID == l.self
	}
	rule := l.rules[d.Guild]
	if d.Guild == "" {
		if head.Kind != nil && *head.Kind != 1 && *head.Kind != 3 {
			return false, false, false
		}
		group = head.Kind != nil && *head.Kind == 3
	} else {
		if !mention && head.Everyone && (rule == nil || !rule.noEveryone) {
			mention = true
		}
		if !mention {
			return false, false, false
		}
	}
	if rule.silent(d.Channel, now) {
		return false, false, false
	}
	return true, mention, group
}
