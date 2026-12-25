// Package client speaks directly to Discord. Authenticated calls run on one
// worker so a 429 blocks subsequent API calls. Public CDN requests are separate.
package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	_ "golang.org/x/crypto/x509roots/fallback"
)

const api = "https://discord.com/api/v10"
const Batch = 20
const Version = "0.4.0"
const Agent = "Discodle/" + Version + " (Kindle; unofficial personal client)"

// Report this app's own Gateway identity throughout the anonymous sign-in
// transaction. Never borrow a browser identity, build number or device ID.
// This constant contains only public product metadata, not per-user state.
const clientIdentity = `{"os":"Linux","browser":"Discodle","device":"Kindle"}`

var loginProperties = base64.StdEncoding.EncodeToString([]byte(clientIdentity))

var (
	ErrOffline   = errors.New("No connection. Check Wi-Fi and clock.")
	ErrExpired   = errors.New("Session expired. Sign in again.")
	ErrChallenge = errors.New("Verification required. Use Discord's app.")
	ErrDenied    = errors.New("Access denied or channel unavailable.")
	ErrInvalid   = errors.New("Unexpected Discord response.")
	ErrLarge     = errors.New("Response too large for this device.")
	ErrService   = errors.New("Discord is temporarily unavailable.")
	// ErrNoNetwork is an ErrOffline that was known before anything was sent.
	ErrNoNetwork error = noNetwork{}
)

// WaitError and StatusError are the two errors with a number in them, which
// the interface needs to say the same in another language.
type WaitError struct{ Seconds int }

func (e WaitError) Error() string { return fmt.Sprintf("Rate limit. Wait %d s.", e.Seconds) }

type StatusError struct{ Code int }

func (e StatusError) Error() string {
	return fmt.Sprintf("Discord refused request (HTTP %d).", e.Code)
}

type noNetwork struct{}

func (noNetwork) Error() string        { return "No Wi-Fi connection. Nothing was sent." }
func (noNetwork) Is(target error) bool { return target == ErrOffline }

type Client struct {
	http         *http.Client
	token        string
	waitUntil    time.Time
	login        *loginAttempt
	authCooldown map[string]time.Time
	job          context.Context // see Attach
	// Online reports whether the device has a network at all, nil if that is
	// unknown. It is asked before every request: without Wi-Fi a request can
	// only fail slowly, and a write is then known not to have been sent.
	Online func() bool
}

// Attach ties every following request to one job of the worker that calls
// it. Cancelling ctx ends the request in progress at once. Only the worker
// may call this, and only one worker runs at a time.
func (c *Client) Attach(ctx context.Context) { c.job = ctx }

func (c *Client) jobContext() context.Context {
	if c.job != nil {
		return c.job
	}
	return context.Background()
}

func (c *Client) reachable() bool { return c.Online == nil || c.Online() }

// DropIdle closes kept connections. After the device slept, the other end has
// long forgotten them, and a request sent into one waits for its full limit.
func (c *Client) DropIdle() { c.http.CloseIdleConnections() }

func New(token string) *Client {
	return NewWithTransport(token, &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		IdleConnTimeout: 20 * time.Second, MaxIdleConns: 2, MaxResponseHeaderBytes: 64 << 10})
}

// NewWithTransport keeps the real API host and request policy in offline tests.
func NewWithTransport(token string, rt http.RoundTripper) *Client {
	return &Client{token: token, authCooldown: make(map[string]time.Time), http: &http.Client{
		Timeout: 15 * time.Second, Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}
func (c *Client) Close() { c.CancelLogin(); c.http.CloseIdleConnections(); c.token = "" }

// Never forward server, transport or parsing errors verbatim: those can contain
// credentials, server content, or signed attachment URLs.
func (c *Client) request(method, path string, body, result any, auth bool) error {
	var data []byte
	kind := ""
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return ErrInvalid
		}
		defer clear(data)
		kind = "application/json"
	}
	return c.exchange(method, path, kind, data, result, auth, 0)
}

// exchange sends one prepared body. Only an upload passes its own, longer
// limit; every other call keeps the client's 15 seconds.
func (c *Client) exchange(method, path, kind string, data []byte, result any, auth bool, patience time.Duration) error {
	if time.Now().Before(c.waitUntil) {
		return c.throttled()
	}
	if until := c.authCooldown[path]; time.Now().Before(until) {
		return rateError(until)
	}
	if !c.reachable() {
		return ErrNoNetwork
	}
	req, err := http.NewRequestWithContext(c.jobContext(), method, api+path, bytes.NewReader(data))
	if err != nil {
		return ErrInvalid
	}
	transport := c.http
	if patience > 0 {
		transport = &http.Client{Timeout: patience, Transport: c.http.Transport, CheckRedirect: c.http.CheckRedirect}
	}
	if auth {
		session := c.token
		if c.login != nil && path == "/users/@me" && method == "GET" {
			session = c.login.candidate
		}
		if session == "" {
			return ErrExpired
		}
		req.Header.Set("Authorization", session)
	} else if c.login != nil {
		// The cookie jar belongs only to this unauthenticated transaction.
		// It is never attached to c.http, which also services anonymous CDN reads.
		transport = c.login.http
		req.Header.Set("X-Super-Properties", loginProperties)
		if c.login.fingerprint != "" {
			req.Header.Set("X-Fingerprint", c.login.fingerprint)
		}
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	req.Header.Set("User-Agent", Agent)
	resp, err := transport.Do(req)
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
		delay := resp.Header.Get("X-RateLimit-Reset-After")
		if (!auth || path == "/users/@me") && resp.StatusCode != 429 {
			// A spent login bucket must not consume the user's short TOTP
			// window by blocking a different route, e.g. verification.
			c.authCooldown[path] = resetAt(delay)
		} else {
			c.cooldown(delay)
		}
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
		case !auth:
			return authProblem(path, resp.StatusCode, b)
		case problem.Code == 60003:
			return ErrStepUp
		case problem.Captcha != nil || problem.Code == 40002 || problem.Code == 70007:
			return ErrChallenge
		case resp.StatusCode == 401:
			return ErrExpired
		case resp.StatusCode == 403 || resp.StatusCode == 404:
			return ErrDenied
		case resp.StatusCode >= 500:
			return ErrService
		default:
			return StatusError{resp.StatusCode}
		}
	}
	if (!auth || path == "/users/@me") && len(b) > 0 {
		if problem := checkChallenge(path, b); problem != nil {
			return problem
		}
	}
	if result != nil && json.Unmarshal(b, result) != nil {
		return ErrInvalid
	}
	return nil
}
func resetAt(value string) time.Time {
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || seconds <= 0 || math.IsNaN(seconds) {
		return time.Time{}
	}
	return time.Now().Add(time.Duration(math.Ceil(min(seconds, 86400*365))) * time.Second)
}
func (c *Client) cooldown(value string) {
	until := resetAt(value)
	if until.After(c.waitUntil) {
		c.waitUntil = until
	}
}
func (c *Client) throttled() error {
	return rateError(c.waitUntil)
}

// RetryAt is read only when the serialized REST worker has returned.
func (c *Client) RetryAt() time.Time { return c.waitUntil }
func rateError(until time.Time) error {
	return WaitError{int(math.Ceil(time.Until(until).Seconds()))}
}

func (c *Client) Logout() error {
	return c.request("POST", "/auth/logout", map[string]any{"provider": nil, "voip_provider": nil}, nil, true)
}

type User struct {
	ID       string    `json:"id,omitempty"`
	Avatar   string    `json:"avatar,omitempty"`
	Member   *Member   `json:"member,omitempty"`
	Bot      bool      `json:"bot,omitempty"`
	System   bool      `json:"system,omitempty"`
	Flags    uint64    `json:"public_flags,omitempty"`
	Primary  *GuildTag `json:"primary_guild,omitempty"`
	Username string
	Name     string `json:"global_name"`
}

// GuildTag is the four-letter server tag some people wear beside their name.
type GuildTag struct {
	Guild   string `json:"identity_guild_id,omitempty"`
	Enabled bool   `json:"identity_enabled,omitempty"`
	Text    string `json:"tag,omitempty"`
	Badge   string `json:"badge,omitempty"`
}

// Tag is the server tag to show, if there is one.
func (u User) Tag() (GuildTag, bool) {
	if t := u.Primary; t != nil && t.Enabled && t.Text != "" && len(t.Text) <= 32 {
		return *t, true
	}
	return GuildTag{}, false
}

// Verified reports Discord's check mark on an app.
func (u User) Verified() bool { return u.Flags&(1<<16) != 0 }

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
	// What this account may do here, as Discord computed it: a decimal bit
	// set. For a server without the overrides of a single channel. See Can.
	Permissions string `json:"permissions,omitempty"`
	Owner       yes    `json:"owner,omitempty"`
	News        bool   `json:",omitempty"` // an announcement channel
	Voice       bool   `json:",omitempty"` // a channel to talk in
	Stage       bool   `json:",omitempty"` // one where most only listen
	Limit       int    `json:"user_limit,omitempty"`
	Slow        int    `json:"rate_limit_per_user,omitempty"`
	// Kept in the encrypted directory so returning offline retains inbox order.
	LastMessageID  string `json:"last_message_id,omitempty"`
	MessageRequest bool   `json:"is_message_request,omitempty"`
	Spam           bool   `json:"is_spam,omitempty"`
}

// yes is true for a JSON true and nothing else: a thread calls the member who
// started it "owner" too, and that must not spoil the post it hangs on.
type yes bool

func (y *yes) UnmarshalJSON(b []byte) error { *y = string(b) == "true"; return nil }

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
	list, _, err := c.Rooms(guild)
	return list, err
}

// voiceType is true for a voice channel and for a stage.
func voiceType(t int) bool { return t == 2 || t == 13 }

// Rooms lists what can be opened here, and beside it the names of the other
// channels by ID, for a post that mentions one.
func (c *Client) Rooms(guild string) ([]Item, map[string]string, error) {
	if guild != "dm" && !valid(guild) {
		return nil, nil, ErrInvalid
	}
	path := "/guilds/" + guild + "/channels?permissions=true"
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
		return nil, nil, err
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
		// Discord counts voice channels on their own and puts them last.
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if ranks[a.ParentID] != ranks[b.ParentID] {
				return ranks[a.ParentID] < ranks[b.ParentID]
			}
			return !voiceType(a.Type) && voiceType(b.Type)
		})
		for i := range list {
			list[i].Category = names[list[i].ParentID]
		}
	}
	out := []Item{}
	var others map[string]string
	for _, ch := range list {
		if !valid(ch.ID) {
			continue
		}
		if ch.NSFW || guild != "dm" && ch.Type != 0 && ch.Type != 5 && !voiceType(ch.Type) {
			if others == nil {
				others = make(map[string]string)
			}
			if guild != "dm" && ch.Type != 4 && ch.Name != "" {
				others[ch.ID] = ch.Name
			}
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
		}
		if ch.Name == "" {
			ch.Name = "Conversation"
		}
		ch.News = ch.Type == 5
		ch.Voice, ch.Stage = guild != "dm" && voiceType(ch.Type), ch.Type == 13
		out = append(out, ch.Item)
	}
	if guild == "dm" {
		SortDMs(out)
	}
	return out, others, nil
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
	ID       string `json:"id,omitempty"`
	Type     int    `json:"type,omitempty"`
	Author   User
	Content  string
	Mentions []User `json:"mentions,omitempty"`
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
	Pinned          bool         `json:"pinned,omitempty"`
	Everyone        bool         `json:"mention_everyone,omitempty"`
	Mentions        []User       `json:"mentions,omitempty"`
	MentionRoles    []string     `json:"mention_roles,omitempty"`
	MentionChannels []Item       `json:"mention_channels,omitempty"`
	Resolved        *Resolved    `json:"resolved,omitempty"`
	Thread          *Item        `json:"thread,omitempty"`
	Reference       *Reference   `json:"message_reference,omitempty"`
	Snapshots       []Snapshot   `json:"message_snapshots,omitempty"`
	Stickers        []Sticker    `json:"sticker_items,omitempty"`
	Poll            *Poll        `json:"poll,omitempty"`
	Activity        *Activity    `json:"activity,omitempty"`
	Call            *Call        `json:"call,omitempty"`
	Interaction     *Interaction `json:"interaction_metadata,omitempty"`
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

// Pings lists whom a post may notify. The zero value notifies nobody, also
// when the text contains a mention: only a person picked from the list, or a
// reply that says so, ever gets one. There is no way to ping @everyone.
type Pings struct {
	Users, Roles []string
	Reply        bool // the author of the post replied to
}

func (p Pings) wire() map[string]any {
	rules := map[string]any{"parse": []string{}, "replied_user": p.Reply}
	for key, list := range map[string][]string{"users": p.Users, "roles": p.Roles} {
		var ids []string
		for _, id := range list {
			if valid(id) && len(ids) < 100 && !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		if ids != nil {
			rules[key] = ids
		}
	}
	return rules
}

var errLength = errors.New("Message must be 1–2,000 characters.")

func fitsPost(text string) bool {
	return strings.TrimSpace(text) != "" && len(utf16.Encode([]rune(text))) <= 2000
}

func (c *Client) Send(channel, text, reply string, pings Pings) (Message, error) {
	if !valid(channel) || reply != "" && !valid(reply) {
		return Message{}, ErrInvalid
	}
	if !fitsPost(text) {
		return Message{}, errLength
	}
	body := map[string]any{"content": text, "allowed_mentions": pings.wire()}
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
