package client

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// All exchanges are local. Never print request bodies, headers, or URLs in
// test failures: even a future test using a private fixture should be safe.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Apply the same contract to every real request path exercised by scripted,
// including bootstrap, password, all three factors, profile and CDN previews.
// Validate an allowlist rather than logging the header or its decoded contents.
func checkIdentity(t *testing.T, r *http.Request) {
	t.Helper()
	values := r.Header.Values("X-Super-Properties")
	if r.URL.Host != "discord.com" || !(r.URL.Path == "/api/v10/experiments" ||
		r.URL.Path == "/api/v10/auth/login" || strings.HasPrefix(r.URL.Path, "/api/v10/auth/mfa/")) {
		if len(values) != 0 {
			t.Error("login properties sent outside sign-in")
		}
		return
	}
	if len(values) != 1 {
		t.Error("expected one client properties header on the API request")
		return
	}
	data, err := base64.StdEncoding.DecodeString(values[0])
	var fields map[string]string
	if err != nil || json.Unmarshal(data, &fields) != nil {
		t.Error("invalid client properties encoding")
		return
	}
	want := map[string]string{"os": "Linux", "device": "Kindle", "browser": "Discodle"}
	if !reflect.DeepEqual(fields, want) || !strings.HasPrefix(r.UserAgent(), "Discodle/") {
		t.Error("inconsistent or unexpected client identity")
	}
}

type exchange struct {
	method, url string
	public      bool
	payload     string // JSON, or empty for a request without a body
	status      int
	response    string
	headers     http.Header
}

const session = "synthetic-session"

func scripted(t *testing.T, initial string, steps ...exchange) *Client {
	t.Helper()
	c := New(initial)
	n := 0
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			defer r.Body.Close()
		}
		if n >= len(steps) {
			t.Fatal("unexpected network attempt")
		}
		s := steps[n]
		n++
		checkIdentity(t, r)
		if r.Method != s.method || r.URL.String() != s.url {
			t.Errorf("request %d: wrong method, host, path or query", n)
		}
		if s.public {
			for _, key := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Referer"} {
				if r.Header.Values(key) != nil {
					t.Errorf("request %d: unexpected private header", n)
				}
			}
		} else if r.Header.Get("Authorization") != session {
			t.Errorf("request %d: missing or incorrect session", n)
		}
		if s.payload != "" {
			var got, want any
			if r.Header.Get("Content-Type") != "application/json" || r.Body == nil ||
				json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(s.payload), &want) != nil ||
				!reflect.DeepEqual(got, want) {
				t.Errorf("request %d: wrong JSON payload or content type", n)
			}
		} else if r.ContentLength != 0 {
			t.Errorf("request %d: unexpected body", n)
		}
		if s.status == 0 {
			return nil, errors.New("private-transport-diagnostic")
		}
		return &http.Response{StatusCode: s.status, Header: s.headers, Body: io.NopCloser(strings.NewReader(s.response))}, nil
	})
	t.Cleanup(func() {
		c.Close()
		if n != len(steps) {
			t.Errorf("got %d requests, want %d", n, len(steps))
		}
	})
	return c
}

const base = "https://discord.com/api/v10"
const guildList = base + "/users/@me/guilds?limit=200"

func signIn(status int, reply string) exchange {
	return exchange{method: "POST", url: base + "/auth/login", public: true, status: status,
		payload: `{"login":"fixture","password":"unused","undelete":false}`, response: reply}
}

func TestSignIn(t *testing.T) {
	for _, mode := range []string{"direct", "totp"} {
		t.Run(mode, func(t *testing.T) {
			const ok = `{"token":"synthetic-session"}`
			steps := []exchange{mfaBootstrap(), signIn(200, ok)}
			if mode == "totp" {
				steps = []exchange{
					mfaBootstrap(),
					signIn(200, `{"mfa":true,"totp":true,"ticket":"t","login_instance_id":"i"}`),
					{method: "POST", url: base + "/auth/mfa/totp", public: true, status: 200, response: ok,
						payload: `{"code":"001122","ticket":"t","login_instance_id":"i"}`},
				}
			}
			c := scripted(t, "", append(steps,
				mfaSessionCheck(),
				exchange{method: "GET", url: guildList, status: 200, response: `[{"id":"1234567890123456789","name":"臺灣","icon":"1234567890abcdef1234567890abcdef"}]`},
				exchange{method: "POST", url: base + "/auth/logout", status: 204, payload: `{"provider":null,"voip_provider":null}`},
			)...)
			result, err := c.Login("fixture", "unused")
			if err != nil {
				t.Fatal("login failed")
			}
			if mode == "totp" {
				if !result.MFA || !result.TOTP || c.token != "" {
					t.Fatal("expected pending second factor only")
				}
				result, err = c.VerifyMFA(result, TOTP, "001122")
			}
			if err != nil || result.Token != session || c.token != "" {
				t.Fatal("provisional sign-in failed")
			}
			if _, err = c.CheckSession(); err != nil || c.token != session {
				t.Fatal("session not established")
			}
			items, err := c.Guilds()
			if err != nil || !reflect.DeepEqual(items, []Item{{ID: "1234567890123456789", Name: "臺灣", Icon: "1234567890abcdef1234567890abcdef"}}) {
				t.Fatal("guilds did not round-trip")
			}
			if c.Logout() != nil {
				t.Fatal("logout failed")
			}
			c.Close()
			if _, err := c.Guilds(); err != ErrExpired {
				t.Fatal("closed client still usable")
			}
		})
	}
}

func TestStopAtChallenge(t *testing.T) {
	for _, step := range []exchange{
		signIn(400, `{"captcha_key":["required"]}`),
		signIn(403, `{"code":40002}`),
		signIn(200, `{"mfa":true,"ticket":"t","totp":false}`),
		signIn(200, `{"mfa":true,"totp":true}`),
		signIn(200, `{"token":"unexpected","required_actions":["verify"]}`),
	} {
		c := scripted(t, "", mfaBootstrap(), step)
		if r, err := c.Login("fixture", "unused"); !errors.Is(err, ErrChallenge) || r.Token != "" || c.token != "" {
			t.Error("challenge did not stop authentication")
		}
		if _, err := c.VerifyMFA(Login{}, TOTP, "fixture"); err != ErrChallenge {
			t.Error("accepted incomplete verification")
		}
	}
}

func TestChannelSelection(t *testing.T) {
	c := scripted(t, session,
		exchange{method: "GET", url: base + "/guilds/7/channels?permissions=true", status: 200, response: `[
			{"id":"1","type":0,"position":3,"name":"chat"},
			{"id":"2","type":5,"position":2,"name":"公告","permissions":"1024","rate_limit_per_user":5},
			{"id":"3","type":2,"position":0,"name":"voice","user_limit":12,"permissions":"1048576"},
			{"id":"5","type":13,"position":1,"name":"stage"},{"id":"6","type":15,"name":"forum"},
			{"id":"4","type":0,"nsfw":true},{"id":"bad","type":0,"name":"x"}]`},
		exchange{method: "GET", url: base + "/users/@me/channels", status: 200, response: `[
			{"id":"8","type":1,"recipients":[{"username":"a","global_name":"玲","id":"123","avatar":"abc"}]},
			{"id":"9","type":3,"icon":"def","owner_id":"345","recipients":[{"username":"a","avatar":"g"},{"username":"b"}]},
			{"id":"10","type":0}]`})
	for _, tc := range []struct {
		guild string
		want  []Item
	}{
		{"7", []Item{{ID: "2", Name: "公告", News: true, Permissions: "1024", Slow: 5}, {ID: "1", Name: "chat"},
			{ID: "3", Name: "voice", Voice: true, Limit: 12, Permissions: "1048576"}, {ID: "5", Name: "stage", Voice: true, Stage: true}}},
		{"dm", []Item{{ID: "9", Name: "a, b", Group: true, Icon: "def"}, {ID: "8", Name: "玲", OwnerID: "123", Icon: "abc"}}},
	} {
		got, others, err := c.Rooms(tc.guild)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Error("wrong channel type, order or display name")
		}
		// Channels this reader cannot open still have a name in a mention.
		if (tc.guild == "7") != reflect.DeepEqual(others, map[string]string{"6": "forum"}) {
			t.Error("wrong names of other channels")
		}
	}
}

func TestGroupedChannels(t *testing.T) {
	c := scripted(t, session,
		exchange{method: "GET", url: base + "/guilds/1/channels?permissions=true", status: 200, response: `[
			{"id":"600","type":4,"name":"Studio","position":4},
			{"id":"20","type":0,"name":"general","position":1,"parent_id":"600"},
			{"id":"9","type":0,"name":"music","position":1,"parent_id":"600"},
			{"id":"22","type":0,"name":"books","position":12,"parent_id":"700"},
			{"id":"23","type":0,"name":"art","position":10,"parent_id":"700"},
			{"id":"31","type":0,"name":"lobby","position":100,"parent_id":null},
			{"id":"30","type":5,"name":"welcome","position":30,"parent_id":"888"},
			{"id":"700","type":4,"name":"學習","position":2}]`})
	got, err := c.Channels("1")
	want := []Item{
		{ID: "30", Name: "welcome", News: true}, {ID: "31", Name: "lobby"},
		{ID: "23", Name: "art", Category: "學習"}, {ID: "22", Name: "books", Category: "學習"},
		{ID: "9", Name: "music", Category: "Studio"}, {ID: "20", Name: "general", Category: "Studio"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Error("incorrect parent or ordering")
	}
}

func TestHistoryReplyAndReaction(t *testing.T) {
	const messages = base + "/channels/7/messages"
	const heart = messages + "/9/reactions/%E2%9D%A4%EF%B8%8F/@me"
	c := scripted(t, session,
		exchange{method: "GET", url: messages + "?limit=20", status: 200, response: `[
			{"id":"9","content":"哈囉","author":{"id":"19","avatar":"a_123"},"timestamp":"2026-01-01T00:00:00Z",
			"referenced_message":{"content":"earlier","author":{"username":"a"}},
			"reactions":[{"emoji":{"name":"❤️"},"count":2,"me":true}]},{"id":"8"}]`},
		exchange{method: "GET", url: messages + "?limit=20&before=8", status: 200, response: `[{"id":"6"}]`},
		exchange{method: "POST", url: messages, status: 200, response: `{"id":"10"}`, payload: `{
			"content":"@everyone 你好","allowed_mentions":{"parse":[],"replied_user":false},
			"message_reference":{"channel_id":"7","message_id":"9","fail_if_not_exists":true}}`},
		exchange{method: "PUT", url: heart, status: 204}, exchange{method: "DELETE", url: heart, status: 204})
	first, err := c.History("7", "")
	if err != nil || len(first) != 2 || first[0].ID != "9" || first[0].Author.ID != "19" || first[0].Author.Avatar != "a_123" || first[0].Content != "哈囉" || first[0].Reply == nil ||
		first[0].Reply.Author.Display() != "a" || len(first[0].Reactions) != 1 || !first[0].Reactions[0].Me {
		t.Fatal("invalid history page")
	}
	older, err := c.History("7", first[1].ID)
	if err != nil || len(older) != 1 || older[0].ID != "6" {
		t.Fatal("older page missing")
	}
	if m, err := c.Send("7", "@everyone 你好", "9", Pings{}); err != nil || m.ID != "10" {
		t.Fatal("reply failed")
	}
	for _, add := range []bool{true, false} {
		if err := c.React("7", "9", first[0].Reactions[0].Emoji.Name, add); err != nil {
			t.Fatal("reaction toggle failed")
		}
	}
}

func TestRejectInvalidInputLocally(t *testing.T) {
	c := scripted(t, session)
	if _, err := c.Channels("../"); err != ErrInvalid {
		t.Error("invalid guild")
	}
	if _, err := c.History("7", "8&limit=999"); err != ErrInvalid {
		t.Error("invalid cursor")
	}
	if _, err := c.Send("7", "x", "0", Pings{}); err != ErrInvalid {
		t.Error("invalid reply")
	}
	for _, text := range []string{"  \n", strings.Repeat("💬", 1001)} {
		if _, err := c.Send("7", text, "", Pings{}); err == nil {
			t.Error("invalid message length")
		}
	}
	if err := c.React("7", "9", "../", true); err != ErrInvalid {
		t.Error("invalid emoji")
	}
}

func TestAPIErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   error
	}{
		{0, "", ErrOffline}, {401, "", ErrExpired}, {403, "", ErrDenied}, {404, "", ErrDenied},
		{200, "not JSON", ErrInvalid}, {200, strings.Repeat("x", 3<<20+1), ErrLarge},
	} {
		c := scripted(t, session, exchange{method: "GET", url: guildList, status: tc.status, response: tc.body})
		if _, err := c.Guilds(); err != tc.want {
			t.Errorf("unexpected error classification for %d", tc.status)
		}
	}
}

func TestCooldownBlocksOtherCalls(t *testing.T) {
	for _, tc := range []struct {
		status  int
		headers http.Header
		body    string
		seconds int
	}{
		{429, http.Header{"Retry-After": {"2"}}, `{"retry_after":3.2}`, 4},
		{429, nil, `{}`, 60},
		{200, http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset-After": {"5.25"}}, `[]`, 6},
	} {
		c := scripted(t, session, exchange{method: "GET", url: guildList, status: tc.status, headers: tc.headers, response: tc.body})
		start := time.Now()
		_, err := c.Guilds()
		wait := time.Duration(tc.seconds) * time.Second
		if (err == nil) != (tc.status == 200) || c.waitUntil.Before(start.Add(wait)) || c.waitUntil.After(time.Now().Add(wait)) {
			t.Error("incorrect cooldown")
		}
		if _, err := c.Channels("7"); err == nil {
			t.Error("rate limit ignored")
		}
	}
}
