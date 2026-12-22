package client

import (
	"bytes"
	"encoding/json"
	"time"
)

// Wire structures keep Discord's integer discriminators, including unknown
// values. No response markup, links, or component identifiers are executable.
// https://docs.discord.com/developers/resources/message
const (
	FlagCrosspost      = 1 << 1
	FlagSuppressEmbeds = 1 << 2
	FlagEphemeral      = 1 << 6 // only this account sees it, and only until reload
	FlagLoading        = 1 << 7 // the app is still thinking
	FlagVoice          = 1 << 13
	FlagHasSnapshot    = 1 << 14
	FlagComponentsV2   = 1 << 15
)

type Member struct {
	Nick string `json:"nick,omitempty"`
}

// Activity is an invitation to join what someone is playing or hearing. The
// application beside it in the post says what that is.
type Activity struct {
	Type int    `json:"type,omitempty"`
	Name string `json:"name_override,omitempty"`
}

type Call struct {
	Participants []string   `json:"participants,omitempty"`
	Ended        *time.Time `json:"ended_timestamp,omitempty"`
}

// Interaction says which command an app is answering, and for whom.
type Interaction struct {
	Type    int    `json:"type,omitempty"`
	Name    string `json:"name,omitempty"`
	Command int    `json:"command_type,omitempty"` // 4 launches an Activity
	User    *User  `json:"user,omitempty"`
}

type Reference struct {
	Type      int    `json:"type,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	GuildID   string `json:"guild_id,omitempty"`
}

type Snapshot struct {
	Message Message `json:"message"`
}

type Resolved struct {
	Users       map[string]User       `json:"users,omitempty"`
	Members     map[string]Member     `json:"members,omitempty"`
	Roles       map[string]Item       `json:"roles,omitempty"`
	Channels    map[string]Item       `json:"channels,omitempty"`
	Attachments map[string]Attachment `json:"attachments,omitempty"`
}

type Sticker struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	FormatType int    `json:"format_type"`
}

type Media struct {
	URL          string        `json:"url,omitempty"`
	ProxyURL     string        `json:"proxy_url,omitempty"`
	ContentType  string        `json:"content_type,omitempty"`
	Description  string        `json:"description,omitempty"`
	AttachmentID string        `json:"attachment_id,omitempty"`
	Width        int           `json:"width,omitempty"`
	Height       int           `json:"height,omitempty"`
	Flags        uint64        `json:"flags,omitempty"`
	Scan         *ScanMetadata `json:"content_scan_metadata,omitempty"`
}
type ScanMetadata struct {
	Flags uint64 `json:"flags"`
}

type Embed struct {
	Type        string         `json:"type,omitempty"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	URL         string         `json:"url,omitempty"`
	Timestamp   *time.Time     `json:"timestamp,omitempty"`
	Color       int            `json:"color,omitempty"`
	Flags       uint64         `json:"flags,omitempty"`
	Author      *EmbedAuthor   `json:"author,omitempty"`
	Provider    *EmbedProvider `json:"provider,omitempty"`
	Image       *Media         `json:"image,omitempty"`
	Thumbnail   *Media         `json:"thumbnail,omitempty"`
	Video       *Media         `json:"video,omitempty"`
	Audio       *Media         `json:"audio,omitempty"`
	Footer      *EmbedFooter   `json:"footer,omitempty"`
	Fields      []EmbedField   `json:"fields,omitempty"`
	Components  []Component    `json:"components,omitempty"`
}
type EmbedAuthor struct {
	Name         string `json:"name"`
	URL          string `json:"url,omitempty"`
	IconURL      string `json:"icon_url,omitempty"`
	ProxyIconURL string `json:"proxy_icon_url,omitempty"`
}
type EmbedProvider struct {
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
}
type EmbedFooter struct {
	Text         string `json:"text"`
	IconURL      string `json:"icon_url,omitempty"`
	ProxyIconURL string `json:"proxy_icon_url,omitempty"`
}
type EmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

// https://docs.discord.com/developers/components/reference
type Component struct {
	Type        int           `json:"type"`
	ID          int           `json:"id,omitempty"`
	Style       int           `json:"style,omitempty"`
	CustomID    string        `json:"custom_id,omitempty"`
	Label       string        `json:"label,omitempty"`
	Emoji       Emoji         `json:"emoji,omitzero"`
	URL         string        `json:"url,omitempty"`
	SKU         string        `json:"sku_id,omitempty"`
	Disabled    bool          `json:"disabled,omitempty"`
	Placeholder string        `json:"placeholder,omitempty"`
	Options     []Option      `json:"options,omitempty"`
	MinValues   int           `json:"min_values"`
	MaxValues   int           `json:"max_values,omitempty"`
	MinLength   int           `json:"min_length,omitempty"`
	MaxLength   int           `json:"max_length,omitempty"`
	Required    bool          `json:"required"`
	Value       string        `json:"value,omitempty"`
	Components  []Component   `json:"components,omitempty"`
	Accessory   *Component    `json:"accessory,omitempty"`
	Component   *Component    `json:"component,omitempty"`
	Content     string        `json:"content,omitempty"`
	Description string        `json:"description,omitempty"`
	Media       *Media        `json:"media,omitempty"`
	File        *Media        `json:"file,omitempty"`
	Name        string        `json:"name,omitempty"`
	Size        int           `json:"size,omitempty"`
	Items       []GalleryItem `json:"items,omitempty"`
	AccentColor int           `json:"accent_color,omitempty"`
	Spoiler     bool          `json:"spoiler,omitempty"`
	Divider     bool          `json:"divider"`
	Spacing     int           `json:"spacing,omitempty"`
}

type Option struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
	Emoji       Emoji  `json:"emoji,omitzero"`
	Default     bool   `json:"default,omitempty"`
}

type GalleryItem struct {
	Media       Media  `json:"media,omitzero"`
	Description string `json:"description,omitempty"`
	Spoiler     bool   `json:"spoiler,omitempty"`
	// Type 24 (collapsible) also uses items, with nested components.
	Label      string      `json:"label,omitempty"`
	Expanded   bool        `json:"expanded,omitempty"`
	Components []Component `json:"components,omitempty"`
}

type Modal struct {
	ID          string      `json:"id"`
	GuildID     string      `json:"guild_id,omitempty"`
	ChannelID   string      `json:"channel_id"`
	CustomID    string      `json:"custom_id"`
	Application Item        `json:"application"`
	Title       string      `json:"title"`
	Nonce       string      `json:"nonce,omitempty"`
	Components  []Component `json:"components"`
}

// https://docs.discord.com/developers/resources/poll
type Poll struct {
	Question         PollMedia    `json:"question"`
	Answers          []PollAnswer `json:"answers"`
	Expiry           *time.Time   `json:"expiry,omitempty"`
	AllowMultiselect bool         `json:"allow_multiselect,omitempty"`
	LayoutType       int          `json:"layout_type,omitempty"`
	Results          *PollResults `json:"results,omitempty"`
}
type PollMedia struct {
	Text  string `json:"text,omitempty"`
	Emoji Emoji  `json:"emoji,omitzero"`
}
type PollAnswer struct {
	ID    int       `json:"answer_id"`
	Media PollMedia `json:"poll_media"`
}
type PollResults struct {
	IsFinalized  bool          `json:"is_finalized"`
	AnswerCounts []AnswerCount `json:"answer_counts,omitempty"`
}
type AnswerCount struct {
	ID      int  `json:"id"`
	Count   int  `json:"count"`
	MeVoted bool `json:"me_voted,omitempty"`
}

func (p Poll) Closed() bool {
	return p.Results != nil && p.Results.IsFinalized || p.Expiry != nil && !time.Now().Before(*p.Expiry)
}

// A nil Results pointer means "unknown", not "zero votes". Within a known
// tally Discord omits zero-count answers. IDs need not be sequential.
func (p Poll) Count(id int) AnswerCount {
	if p.Results != nil {
		for _, c := range p.Results.AnswerCounts {
			if c.ID == id {
				return c
			}
		}
	}
	return AnswerCount{ID: id}
}

// Message JSON can carry recursive component trees. The enclosing API and
// vault are byte-limited; also bound shape before expanding slices of large
// Go structs. encoding/json has already syntax-checked b on this entry path.
func fitsWireBudget(b []byte) bool {
	if len(b) > 256<<10 {
		return false
	}
	var siblings [25]int
	depth, groups, entries := 0, 0, 0
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '"':
			for i++; i < len(b) && b[i] != '"'; i++ {
				if b[i] == '\\' {
					i++
				}
			}
		case '{', '[':
			depth++
			groups++
			if depth >= len(siblings) || groups > 1600 {
				return false
			}
			siblings[depth] = 1
		case '}', ']':
			depth--
			if depth < 0 {
				return false
			}
		case ',':
			siblings[depth]++
			entries++
			if siblings[depth] > 256 || entries > 4096 {
				return false
			}
		}
	}
	return depth == 0
}

// Reject a broad top-level list before allocating one Message per entry.
// The wire byte cap alone would admit hundreds of thousands of empty rows.
type messageList []Message

func (rows *messageList) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return ErrInvalid
	}
	list := make([]Message, 0, Batch)
	for dec.More() {
		if len(list) == Batch {
			return ErrLarge
		}
		var m Message
		if err := dec.Decode(&m); err != nil {
			return ErrInvalid
		}
		list = append(list, m)
	}
	*rows = list
	return nil
}

func (m *Message) UnmarshalJSON(b []byte) error {
	// A single oversized/unsupported post must not discard the whole page.
	type plain Message
	var value struct {
		plain
		Legacy []Sticker `json:"stickers"`
	}
	if fitsWireBudget(b) && json.Unmarshal(b, &value) == nil {
		*m = Message(value.plain)
		if m.Member != nil {
			m.Author.Member = m.Member
		}
		if len(m.Stickers) == 0 {
			m.Stickers = value.Legacy
		}
		if len(m.Snapshots) > 1 {
			m.Snapshots = m.Snapshots[:1:1]
			m.Truncated = true
		}
		for i := range m.Snapshots {
			s := &m.Snapshots[i].Message
			if len(s.Snapshots) > 0 {
				s.Snapshots = nil
				s.Truncated = true
			}
		}
		if len(m.Embeds) > 10 {
			m.Embeds = m.Embeds[:10:10]
			m.Truncated = true
		}
		if len(m.Components) > 40 {
			m.Components = m.Components[:40:40]
			m.Truncated = true
		}
		for i := range m.Embeds {
			e := &m.Embeds[i]
			if e.Sensitive() {
				for _, media := range []*Media{e.Image, e.Thumbnail, e.Video, e.Audio} {
					if media != nil {
						media.Flags |= e.Flags & sensitiveFlags
					}
				}
			}
			if len(e.Fields) > 25 {
				e.Fields = e.Fields[:25:25]
				m.Truncated = true
			}
		}
		if m.Poll != nil && len(m.Poll.Answers) > 10 {
			m.Poll = nil
			m.Truncated = true
		}
		return nil
	}
	var summary struct {
		ID        string
		ChannelID string `json:"channel_id"`
		Type      int
		Author    User
		Timestamp time.Time
	}
	if err := json.Unmarshal(b, &summary); err != nil {
		return ErrInvalid
	}
	*m = Message{ID: summary.ID, ChannelID: summary.ChannelID, Type: summary.Type, Author: summary.Author, Timestamp: summary.Timestamp, Truncated: true, Content: "[Message too large or unsupported]"}
	return nil
}

func (m *Modal) UnmarshalJSON(b []byte) error {
	type plain Modal
	if !fitsWireBudget(b) || json.Unmarshal(b, (*plain)(m)) != nil || len(m.Components) > 5 {
		return ErrInvalid
	}
	return nil
}

func (c *Component) UnmarshalJSON(b []byte) error {
	type plain Component
	var v struct {
		plain
		Min  *int  `json:"min_values"`
		Show *bool `json:"divider"`
		Must *bool `json:"required"`
	}
	if !fitsWireBudget(b) || json.Unmarshal(b, &v) != nil || len(v.Options) > 25 || len(v.Items) > 10 || len(v.Components) > 40 {
		*c = Component{Type: -1, Disabled: true}
		return nil
	}
	*c = Component(v.plain)
	if v.Min != nil {
		c.MinValues = *v.Min
	} else if c.Type == 3 || c.Type >= 5 && c.Type <= 8 {
		c.MinValues = 1
	}
	if c.Type == 3 || c.Type >= 5 && c.Type <= 8 {
		if c.MaxValues == 0 {
			c.MaxValues = 1
		}
	}
	if c.Type == 14 {
		c.Divider = v.Show == nil || *v.Show
		if c.Spacing == 0 {
			c.Spacing = 1
		}
	}
	c.Required = c.Type == 4
	if v.Must != nil {
		c.Required = *v.Must
	}
	return nil
}
