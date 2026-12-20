// Package client speaks directly to Discord. Authenticated calls run on one
// worker so a 429 blocks subsequent API calls. Public CDN requests are separate.
package client

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	_ "golang.org/x/crypto/x509roots/fallback"
)

const api = "https://discord.com/api/v10"
const Batch = 20

var (
	ErrOffline   = errors.New("No connection. Check Wi-Fi and clock.")
	ErrExpired   = errors.New("Session expired. Sign in again.")
	ErrChallenge = errors.New("Verification required. Use Discord's app.")
	ErrDenied    = errors.New("Access denied or channel unavailable.")
	ErrInvalid   = errors.New("Unexpected Discord response.")
	ErrLarge     = errors.New("Response too large for this device.")
)

type Client struct {
	http      *http.Client
	token     string
	waitUntil time.Time
}

func New(token string) *Client {
	return &Client{token: token, http: &http.Client{Timeout: 15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			IdleConnTimeout: 20 * time.Second, MaxIdleConns: 2, MaxResponseHeaderBytes: 64 << 10}}}
}
func (c *Client) Close() { c.http.CloseIdleConnections(); c.token = "" }

// Never forward server, transport or parsing errors verbatim: those can contain
// credentials, server content, or signed attachment URLs.
func (c *Client) request(method, path string, body, result any, auth bool) error {
	if time.Now().Before(c.waitUntil) {
		return c.throttled()
	}
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return ErrInvalid
		}
		defer clear(data)
	}
	req, err := http.NewRequest(method, api+path, bytes.NewReader(data))
	if err != nil {
		return ErrInvalid
	}
	if auth {
		if c.token == "" {
			return ErrExpired
		}
		req.Header.Set("Authorization", c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "Discodle/0.3 (Kindle; unofficial personal client)")
	resp, err := c.http.Do(req)
	if err != nil {
		return ErrOffline
	}
	defer resp.Body.Close()
	const limit = 3 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return ErrOffline
	}
	defer clear(b)
	if len(b) > limit {
		return ErrLarge
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		c.cooldown(resp.Header.Get("X-RateLimit-Reset-After"))
	}
	if resp.StatusCode/100 != 2 {
		var problem struct {
			Captcha json.RawMessage `json:"captcha_key"`
			Retry   float64         `json:"retry_after"`
			Code    int             `json:"code"`
		}
		_ = json.Unmarshal(b, &problem)
		switch {
		case resp.StatusCode == 429:
			c.cooldown(resp.Header.Get("Retry-After"))
			if problem.Retry > 0 {
				c.cooldown(fmt.Sprint(problem.Retry))
			}
			if !c.waitUntil.After(time.Now()) {
				c.waitUntil = time.Now().Add(time.Minute)
			}
			return c.throttled()
		case problem.Captcha != nil || problem.Code == 40002 || problem.Code == 70007:
			return ErrChallenge
		case !auth:
			return errors.New("Sign-in failed. Check login or verification.")
		case resp.StatusCode == 401:
			return ErrExpired
		case resp.StatusCode == 403 || resp.StatusCode == 404:
			return ErrDenied
		default:
			return fmt.Errorf("Discord refused request (HTTP %d).", resp.StatusCode)
		}
	}
	if result != nil && json.Unmarshal(b, result) != nil {
		return ErrInvalid
	}
	return nil
}
func (c *Client) cooldown(value string) {
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || seconds <= 0 || math.IsNaN(seconds) {
		return
	}
	until := time.Now().Add(time.Duration(math.Ceil(min(seconds, 86400*365))) * time.Second)
	if until.After(c.waitUntil) {
		c.waitUntil = until
	}
}
func (c *Client) throttled() error {
	return fmt.Errorf("Rate limit. Wait %.0f s.", math.Ceil(time.Until(c.waitUntil).Seconds()))
}

type Login struct {
	Token     string
	MFA, TOTP bool
	Ticket    string
	Instance  string   `json:"login_instance_id"`
	Actions   []string `json:"required_actions"`
}

func (c *Client) Login(login, password string) (Login, error) {
	return c.authenticate("/auth/login", map[string]any{"login": login, "password": password, "undelete": false})
}
func (c *Client) Verify(prev Login, code string) (Login, error) {
	if prev.Ticket == "" || !prev.TOTP {
		return Login{}, ErrChallenge
	}
	body := map[string]string{"ticket": prev.Ticket, "code": code}
	if prev.Instance != "" {
		body["login_instance_id"] = prev.Instance
	}
	return c.authenticate("/auth/mfa/totp", body)
}
func (c *Client) authenticate(path string, body any) (Login, error) {
	var r Login
	if err := c.request("POST", path, body, &r, false); err != nil {
		return Login{}, err
	}
	if len(r.Actions) > 0 {
		return Login{}, ErrChallenge
	}
	if r.MFA && r.TOTP && r.Ticket != "" {
		return r, nil
	}
	if r.MFA || r.Token == "" {
		return Login{}, ErrChallenge
	}
	c.token = r.Token
	return r, nil
}
func (c *Client) Logout() error {
	return c.request("POST", "/auth/logout", map[string]any{"provider": nil, "voip_provider": nil}, nil, true)
}

type User struct {
	ID       string  `json:"id,omitempty"`
	Avatar   string  `json:"avatar,omitempty"`
	Member   *Member `json:"member,omitempty"`
	Bot      bool    `json:"bot,omitempty"`
	Username string
	Name     string `json:"global_name"`
}

func (u User) Display() string {
	if u.Member != nil && u.Member.Nick != "" {
		return u.Member.Nick
	}
	if u.Name != "" {
		return u.Name
	}
	return u.Username
}

type Item struct {
	ID, Name string
	Icon     string `json:"icon,omitempty"` // Raw Discord image hash, never a URL.
	OwnerID  string `json:",omitempty"`     // The recipient of a one-to-one DM.
	Group    bool   `json:",omitempty"`     // Group DM icons use a different CDN path.
	Category string `json:",omitempty"`     // Parent guild category, if visible.
}

func valid(id string) bool { n, e := strconv.ParseUint(id, 10, 64); return e == nil && n > 0 }
func (c *Client) Guilds() ([]Item, error) {
	var list []Item
	err := c.request("GET", "/users/@me/guilds?limit=200", nil, &list, true)
	if err != nil {
		return nil, err
	}
	return list, nil
}
func (c *Client) Channels(guild string) ([]Item, error) {
	if guild != "dm" && !valid(guild) {
		return nil, ErrInvalid
	}
	path := "/guilds/" + guild + "/channels"
	if guild == "dm" {
		path = "/users/@me/channels"
	}
	var list []struct {
		Item
		Type, Position int
		ParentID       string `json:"parent_id"`
		Recipients     []User
		NSFW           bool
	}
	if err := c.request("GET", path, nil, &list, true); err != nil {
		return nil, err
	}
	if guild != "dm" {
		// Discord tie-breaks equal positions by snowflake. Sorting by decimal
		// length before lexical order avoids floating-point precision loss.
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.Position != b.Position {
				return a.Position < b.Position
			}
			if len(a.ID) != len(b.ID) {
				return len(a.ID) < len(b.ID)
			}
			return a.ID < b.ID
		})
		// Group by the parent's rank while preserving channel order within it.
		// Missing/unknown parents get the zero rank (uncategorized, first).
		ranks, names := make(map[string]int), make(map[string]string)
		for i, ch := range list {
			if ch.Type == 4 && valid(ch.ID) && !ch.NSFW {
				ranks[ch.ID], names[ch.ID] = i+1, ch.Name
			}
		}
		sort.SliceStable(list, func(i, j int) bool {
			return ranks[list[i].ParentID] < ranks[list[j].ParentID]
		})
		for i := range list {
			list[i].Category = names[list[i].ParentID]
		}
	}
	out := []Item{}
	for _, ch := range list {
		if ch.NSFW || !valid(ch.ID) {
			continue
		}
		if guild == "dm" {
			if ch.Type != 1 && ch.Type != 3 {
				continue
			}
			ch.Group = ch.Type == 3
			if !ch.Group && len(ch.Recipients) > 0 {
				peer := ch.Recipients[0]
				ch.OwnerID, ch.Icon = peer.ID, peer.Avatar
			}
			if ch.Name == "" {
				var people []string
				for _, u := range ch.Recipients {
					people = append(people, u.Display())
				}
				ch.Name = strings.Join(people, ", ")
			}
		} else if ch.Type != 0 && ch.Type != 5 {
			continue
		}
		if ch.Name == "" {
			ch.Name = "Conversation"
		}
		out = append(out, ch.Item)
	}
	return out, nil
}

type Emoji struct {
	Name     string `json:"name,omitempty"`
	ID       string `json:"id,omitempty"`
	Animated bool   `json:"animated,omitempty"`
}
type Reaction struct {
	Emoji Emoji
	Count int
	Me    bool
}
type Attachment struct {
	URL, Filename string
	ID            string  `json:"id,omitempty"`
	Description   string  `json:"description,omitempty"`
	ProxyURL      string  `json:"proxy_url,omitempty"`
	Width         int     `json:"width,omitempty"`
	Height        int     `json:"height,omitempty"`
	Flags         uint64  `json:"flags,omitempty"`
	Duration      float64 `json:"duration_secs,omitempty"`
	Type          string  `json:"content_type"`
	Size          int
	Spoiler       bool `json:"is_spoiler"`
}
type Quote struct {
	ID      string `json:"id,omitempty"`
	Type    int    `json:"type,omitempty"`
	Author  User
	Content string
}
type Message struct {
	ID              string
	Author          User
	Content         string
	Timestamp       time.Time
	Reply           *Quote       `json:"referenced_message,omitempty"`
	Reactions       []Reaction   `json:",omitempty"`
	Attachments     []Attachment `json:",omitempty"`
	Type            int          `json:"type,omitempty"`
	Flags           uint64       `json:"flags,omitempty"`
	ChannelID       string       `json:"channel_id,omitempty"`
	GuildID         string       `json:"guild_id,omitempty"`
	ApplicationID   string       `json:"application_id,omitempty"`
	WebhookID       string       `json:"webhook_id,omitempty"`
	Application     *Item        `json:"application,omitempty"`
	Edited          *time.Time   `json:"edited_timestamp,omitempty"`
	Member          *Member      `json:"member,omitempty"`
	Mentions        []User       `json:"mentions,omitempty"`
	MentionRoles    []string     `json:"mention_roles,omitempty"`
	MentionChannels []Item       `json:"mention_channels,omitempty"`
	Resolved        *Resolved    `json:"resolved,omitempty"`
	Thread          *Item        `json:"thread,omitempty"`
	Reference       *Reference   `json:"message_reference,omitempty"`
	Snapshots       []Snapshot   `json:"message_snapshots,omitempty"`
	Stickers        []Sticker    `json:"sticker_items,omitempty"`
	Poll            *Poll        `json:"poll,omitempty"`
	Embeds          []Embed      `json:"embeds,omitempty"`
	Components      []Component  `json:"components,omitempty"`
	Truncated       bool         `json:"_truncated,omitempty"`
}

func (c *Client) History(channel, before string) ([]Message, error) {
	if !valid(channel) || before != "" && !valid(before) {
		return nil, ErrInvalid
	}
	path := "/channels/" + channel + "/messages?limit=" + strconv.Itoa(Batch)
	if before != "" {
		path += "&before=" + before
	}
	var list messageList
	if e := c.request("GET", path, nil, &list, true); e != nil {
		return nil, e
	}
	for _, m := range list {
		if !valid(m.ID) || m.ChannelID != "" && m.ChannelID != channel {
			return nil, ErrInvalid
		}
	}
	return list, nil // newest first
}
func (c *Client) Send(channel, text, reply string) (Message, error) {
	if !valid(channel) || reply != "" && !valid(reply) {
		return Message{}, ErrInvalid
	}
	if strings.TrimSpace(text) == "" || len(utf16.Encode([]rune(text))) > 2000 {
		return Message{}, errors.New("Message must be 1–2,000 characters.")
	}
	body := map[string]any{"content": text, "allowed_mentions": map[string]any{"parse": []string{}, "replied_user": false}}
	if reply != "" {
		body["message_reference"] = map[string]any{"channel_id": channel, "message_id": reply, "fail_if_not_exists": true}
	}
	var m Message
	if err := c.request("POST", "/channels/"+channel+"/messages", body, &m, true); err != nil {
		return Message{}, err
	}
	if !valid(m.ID) {
		return Message{}, ErrInvalid
	}
	return m, nil
}
func (c *Client) React(channel, message, emoji string, add bool) error {
	if !valid(channel) || !valid(message) || emoji == "" || strings.ContainsAny(emoji, "./?#") {
		return ErrInvalid
	}
	method := "PUT"
	if !add {
		method = "DELETE"
	}
	return c.request(method, "/channels/"+channel+"/messages/"+message+"/reactions/"+url.PathEscape(emoji)+"/@me", nil, nil, true)
}
