package client

import (
	"encoding/binary"
	"errors"
	"strconv"
	"unicode/utf8"
)

// Place is the language and tz database zone the account uses on Discord.
type Place struct{ Locale, Zone string }

// OrderedGuilds gets the current memberships, which are NOT in sidebar order.
// Settings are a read-only hint: never restore a departed guild from the cache
// or discard fresh memberships just because settings are unavailable. The same
// settings fill in place, for a caller that wants it; nil asks for none.
func (c *Client) OrderedGuilds(previous []Item, place *Place) ([]Item, error) {
	guilds, err := c.Guilds()
	if err != nil || len(guilds) < 2 && place == nil {
		return guilds, err
	}
	var reply struct {
		Settings []byte `json:"settings"` // JSON decodes Discord's base64 string
	}
	err = c.request("GET", "/users/@me/settings-proto/1", nil, &reply, true)
	defer clear(reply.Settings)
	if errors.Is(err, ErrExpired) || errors.Is(err, ErrChallenge) || errors.Is(err, ErrStepUp) {
		return nil, err
	}
	var order guildOrder
	if err == nil {
		order = decodeGuildOrder(reply.Settings)
		if place != nil {
			*place = decodePlace(reply.Settings)
		}
	}
	return order.apply(guilds, previous), nil
}

type guildOrder struct {
	folders, positions []uint64
}

func (o guildOrder) apply(guilds, previous []Item) []Item {
	remaining := make(map[string]Item, len(guilds))
	for _, g := range guilds {
		remaining[g.ID] = g
	}
	out := make([]Item, 0, len(guilds))
	take := func(id string) {
		if g, ok := remaining[id]; ok {
			out = append(out, g)
			delete(remaining, id)
		}
	}
	// Singletons and multi-guild folders share one ordered list. Only older
	// settings without a usable folder list need the deprecated positions.
	for _, id := range o.folders {
		take(strconv.FormatUint(id, 10))
	}
	if len(out) == 0 {
		for _, id := range o.positions {
			take(strconv.FormatUint(id, 10))
		}
	}
	listed := len(out)
	for _, g := range previous {
		take(g.ID)
	}
	for _, g := range guilds {
		take(g.ID)
	}
	// Newly joined guilds may not have positions yet. Keep them visible at
	// the top, before the first folder. With no layout, retain cached order.
	if listed != 0 && listed < len(out) {
		return append(out[listed:], out[:listed]...)
	}
	return out
}

// PreloadedUserSettings.guild_folders (14) -> folders (1) -> guild_ids (1).
// Read just those fields and legacy guild_positions (2). No protobuf graph,
// unrelated preferences or folder names are materialized or cached.
// https://docs.discord.food/resources/user-settings-proto#guild-folders-structure
func decodeGuildOrder(settings []byte) guildOrder {
	var order guildOrder
	folder := func(tag, wire int, field []byte) bool {
		return tag != 1 || appendGuildIDs(&order.folders, wire, field)
	}
	layout := func(tag, wire int, field []byte) bool {
		switch tag {
		case 1:
			return wire == 2 && settingsFields(field, folder)
		case 2:
			return appendGuildIDs(&order.positions, wire, field)
		}
		return true
	}
	if !settingsFields(settings, func(tag, wire int, field []byte) bool {
		return tag != 14 || wire == 2 && settingsFields(field, layout)
	}) {
		return guildOrder{} // never apply a partially parsed layout
	}
	return order
}

// PreloadedUserSettings.localization (12) -> locale (1) and timezone_name (3),
// each a StringValue. The numeric offset beside them is not used: it does not
// know about daylight saving.
func decodePlace(settings []byte) (p Place) {
	text := func(dst *string) func(tag, wire int, field []byte) bool {
		return func(tag, wire int, field []byte) bool {
			if tag == 1 && wire == 2 && len(field) <= 64 && utf8.Valid(field) {
				*dst = string(field)
			}
			return true
		}
	}
	if !settingsFields(settings, func(tag, wire int, field []byte) bool {
		return tag != 12 || wire == 2 && settingsFields(field, func(tag, wire int, field []byte) bool {
			switch tag {
			case 1:
				return wire == 2 && settingsFields(field, text(&p.Locale))
			case 3:
				return wire == 2 && settingsFields(field, text(&p.Zone))
			}
			return true
		})
	}) {
		return Place{}
	}
	return p
}

func appendGuildIDs(dst *[]uint64, wire int, field []byte) bool {
	// Repeated fixed64 can be unpacked (wire 1) or packed (wire 2).
	// Allow room for stale references beyond the 200-membership REST limit.
	if (wire != 1 && wire != 2) || len(field)%8 != 0 || len(*dst)+len(field)/8 > 512 {
		return false
	}
	for len(field) > 0 {
		*dst = append(*dst, binary.LittleEndian.Uint64(field))
		field = field[8:]
	}
	return true
}

// The HTTP response is already bounded. Visit slices in place at exactly
// three schema levels; skip unknown protobuf fields without recursing.
func settingsFields(b []byte, visit func(tag, wire int, value []byte) bool) bool {
	for len(b) != 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 || key < 8 || key>>3 >= 1<<29 {
			return false
		}
		b = b[n:]
		wire := int(key & 7)
		var size int
		switch wire {
		case 0:
			_, size = binary.Uvarint(b)
			if size <= 0 {
				return false
			}
		case 1:
			size = 8
		case 2:
			length, n := binary.Uvarint(b)
			if n <= 0 || length > uint64(len(b)-n) {
				return false // check before converting to a 32-bit ARM int
			}
			b = b[n:]
			size = int(length)
		case 5:
			size = 4
		default:
			return false // obsolete groups and invalid wire types
		}
		if size > len(b) || !visit(int(key>>3), wire, b[:size]) {
			return false
		}
		b = b[size:]
	}
	return true
}
