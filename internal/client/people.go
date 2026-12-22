package client

import (
	"encoding/json"
	"time"
)

// Profile is what Discord shows about one person or app. Only the fields the
// reader draws are kept, and none of it is written to the vault.
// https://docs.discord.food/resources/user#get-user-profile
type Profile struct {
	User struct {
		User
		Bio string `json:"bio"`
	} `json:"user"`
	About  About `json:"user_profile"`
	Member *struct {
		Nick   string     `json:"nick"`
		Joined *time.Time `json:"joined_at"`
		Boosts *time.Time `json:"premium_since"`
		Roles  []string   `json:"roles"`
	} `json:"guild_member"`
	Here   *About `json:"guild_member_profile"` // replaces About in this server
	Badges []struct {
		Description string `json:"description"`
	} `json:"badges"`
	Guilds []struct {
		ID   string `json:"id"`
		Nick string `json:"nick"`
	} `json:"mutual_guilds"`
	Friends  int        `json:"mutual_friends_count"`
	Nitro    *time.Time `json:"premium_since"`
	Accounts []struct {
		Type string `json:"type"`
		Name string `json:"name"`
	} `json:"connected_accounts"`
	Private bool `json:"private"`
}

type About struct {
	Pronouns string `json:"pronouns"`
	Bio      string `json:"bio"`
}

// Profile asks once, when the reader opens that page. guild adds the
// nickname, roles and join date there; it is empty in a DM.
func (c *Client) Profile(user, guild string) (*Profile, error) {
	if !valid(user) || guild != "" && !valid(guild) {
		return nil, ErrInvalid
	}
	path := "/users/" + user + "/profile?type=popout&with_mutual_guilds=true&with_mutual_friends=false&with_mutual_friends_count=true"
	if guild != "" {
		path += "&guild_id=" + guild
	}
	var p Profile
	if err := c.request("GET", path, nil, &p, true); err != nil {
		return nil, err
	}
	if p.User.ID != user {
		return nil, ErrInvalid
	}
	return &p, nil
}

type Role struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	Mention  bool   `json:"mentionable"`
	Managed  bool   `json:"managed"`
}

// Guild is a server beyond its name. Emoji, stickers and settings in the
// same reply are skipped.
type Guild struct {
	Item
	About   string `json:"description"`
	OwnerID string `json:"owner_id"`
	Roles   []Role `json:"roles"`
	Boosts  int    `json:"premium_subscription_count"`
	Level   int    `json:"premium_tier"`
	Members int    `json:"approximate_member_count"`
	Online  int    `json:"approximate_presence_count"`
}

func (c *Client) Guild(id string) (*Guild, error) {
	if !valid(id) {
		return nil, ErrInvalid
	}
	var g Guild
	if err := c.request("GET", "/guilds/"+id+"?with_counts=true", nil, &g, true); err != nil {
		return nil, err
	}
	if g.ID != id {
		return nil, ErrInvalid
	}
	return &g, nil
}

// Channel is a channel or DM beyond its row in the list.
type Channel struct {
	Item
	Type       int        `json:"type"`
	Topic      string     `json:"topic"`
	OwnerID    string     `json:"owner_id"`
	Recipients []User     `json:"recipients"`
	LastPin    *time.Time `json:"last_pin_timestamp"`
}

func (c *Client) Channel(id string) (*Channel, error) {
	if !valid(id) {
		return nil, ErrInvalid
	}
	var ch Channel
	if err := c.request("GET", "/channels/"+id, nil, &ch, true); err != nil {
		return nil, err
	}
	if ch.ID != id || len(ch.Recipients) > 64 {
		return nil, ErrInvalid
	}
	return &ch, nil
}

// GuildMember is one answer to a search by name.
type GuildMember struct {
	User User   `json:"user"`
	Nick string `json:"nick"`
}

func (m *GuildMember) UnmarshalJSON(b []byte) error {
	type plain GuildMember
	if json.Unmarshal(b, (*plain)(m)) != nil || !valid(m.User.ID) {
		*m = GuildMember{}
		return nil
	}
	if m.Nick != "" {
		m.User.Member = &Member{Nick: m.Nick}
	}
	return nil
}
