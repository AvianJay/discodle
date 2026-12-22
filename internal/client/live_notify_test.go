package client

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// Synthetic accounts and settings only. Account 9 is the reader.
const testAlertSettings = `[` +
	`{"guild_id":null,"channel_overrides":[` +
	`{"channel_id":"75","flags":2048,"muted":false,"mute_config":null,"message_notifications":3},` +
	`{"channel_id":"76","muted":true,"mute_config":null,"message_notifications":3},` +
	`{"channel_id":"77","muted":true,"mute_config":{"end_time":"2020-01-01T00:00:00+00:00","selected_time_window":3600}},` +
	`{"channel_id":"78","muted":true,"mute_config":{"end_time":"2999-01-01T00:00:00+00:00","selected_time_window":3600}}]},` +
	`{"guild_id":"14","muted":true,"suppress_everyone":true,"message_notifications":1,"channel_overrides":[` +
	`{"channel_id":"57","muted":true,"mute_config":{"end_time":null,"selected_time_window":-1},"message_notifications":3}]},` +
	`{"guild_id":"15","suppress_everyone":false,"message_notifications":2,"channel_overrides":[` +
	`{"channel_id":"58","muted":false,"message_notifications":1},{"channel_id":"60","collapsed":true,"muted":false,"message_notifications":3}]},` +
	`{"guild_id":"16","suppress_everyone":false,"message_notifications":0,"channel_overrides":[` +
	`{"channel_id":"61","muted":false,"message_notifications":2}]}]`

func testPost(id, guild, channel, author, extra string) string {
	s := `{"id":"` + id + `","channel_id":"` + channel + `","author":{"id":"` + author + `","username":"Robin"},` +
		`"timestamp":"2026-07-02T10:15:00Z","content":"paper"`
	if guild != "" {
		s += `,"guild_id":"` + guild + `"`
	}
	return s + extra + `}`
}

func TestLiveAlertRules(t *testing.T) {
	l := &Live{self: "9"}
	var settings liveSettings
	if json.Unmarshal([]byte(testAlertSettings), &settings) != nil || !settings.known() {
		t.Fatal("settings not projected")
	}
	l.learn(settings)
	if len(settings.favorites) != 1 || settings.favorites[0] != "75" || len(l.rules[""].channels) != 3 ||
		len(l.rules["15"].channels) != 1 {
		t.Fatal("kept an override that changes nothing, or lost one that does")
	}
	const me = `,"mentions":[{"id":"3"},{"id":"9"}]`
	now := time.Date(2026, 7, 2, 10, 15, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, guild, channel, author, extra string
		notify, mention, group              bool
	}{
		{"direct message", "", "74", "8", `,"channel_type":1`, true, false, false},
		{"group message", "", "74", "8", `,"channel_type":3` + me, true, true, true},
		{"no channel type", "", "74", "8", ``, true, false, false},
		{"own message from another device", "", "74", "9", ``, false, false, false},
		{"muted conversation", "", "76", "8", ``, false, false, false},
		{"expired mute", "", "77", "8", ``, true, false, false},
		{"timed mute", "", "78", "8", ``, false, false, false},
		{"silent post", "", "74", "8", `,"flags":4096`, false, false, false},
		{"ephemeral reply is not a DM", "", "74", "8", `,"flags":64`, false, false, false},
		{"ephemeral in a server channel type", "", "74", "8", `,"channel_type":0`, false, false, false},
		{"server post", "14", "56", "8", ``, false, false, false},
		{"mention in a muted server", "14", "56", "8", me, true, true, false},
		{"mention in a muted channel", "14", "57", "8", me, false, false, false},
		{"suppressed everyone", "14", "56", "8", `,"mention_everyone":true`, false, false, false},
		{"everyone", "17", "56", "8", `,"mention_everyone":true`, true, true, false},
		{"own mention", "17", "56", "9", me, false, false, false},
		{"someone else mentioned", "17", "56", "8", `,"mentions":[{"id":"3"}]`, false, false, false},
		{"server set to nothing", "15", "59", "8", me, false, false, false},
		{"inherits nothing", "15", "60", "8", me, false, false, false},
		{"channel overrides nothing", "15", "58", "8", me, true, true, false},
		{"channel set to nothing", "16", "61", "8", me, false, false, false},
		{"all messages still needs a mention", "16", "62", "8", ``, false, false, false},
	} {
		var d liveData
		if json.Unmarshal([]byte(testPost("21", tc.guild, tc.channel, tc.author, tc.extra)), &d) != nil || d.body == nil {
			t.Fatal("fixture not decoded")
		}
		notify, mention, group := l.alert(&d, now)
		if notify != tc.notify || mention != tc.mention || group != tc.group {
			t.Fatal("wrong notification decision: " + tc.name)
		}
	}
	// Without the account's own ID a post from another device would notify.
	var d liveData
	json.Unmarshal([]byte(testPost("21", "", "74", "8", "")), &d)
	if notify, _, _ := (&Live{}).alert(&d, now); notify {
		t.Fatal("notified without knowing the reader")
	}
	// One server's update replaces only that row.
	l.learn(settingsUpdate([]byte(`{"guild_id":"14","suppress_everyone":false,"message_notifications":1,"channel_overrides":[]}`)))
	json.Unmarshal([]byte(testPost("21", "14", "57", "8", `,"mention_everyone":true`)), &d)
	if notify, _, _ := l.alert(&d, now); !notify || l.rules["15"] == nil || !l.rules[""].silent("76", now) {
		t.Fatal("settings update not merged")
	}
	// The cap is shared: overrides past it are treated as not muted.
	var rows []string
	for i := range maxQuietChannels + 40 {
		rows = append(rows, fmt.Sprintf(`{"channel_id":"%d","muted":true}`, 1000+i))
	}
	var chunks []string
	for len(rows) > 0 {
		n := min(4000, len(rows))
		chunks = append(chunks, fmt.Sprintf(`{"guild_id":"%d","channel_overrides":[%s]}`, 20+len(chunks), strings.Join(rows[:n], ",")))
		rows = rows[n:]
	}
	var many liveSettings
	total := 0
	if json.Unmarshal([]byte("["+strings.Join(chunks, ",")+"]"), &many) != nil {
		t.Fatal("large settings rejected")
	}
	for _, rule := range many.rules {
		total += len(rule.channels)
	}
	if total != maxQuietChannels || len(many.rules) != 3 {
		t.Fatal("mute table not bounded")
	}
}

func TestLiveAlertDispatch(t *testing.T) {
	c, server := loopbackGateway(t)
	l := openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return c, false, "" })
	defer l.Close()
	l.Watch("14", "55")
	sendFrame(t, server, testHello)
	expectOp(t, server, 2)
	ready := strings.TrimSuffix(testReady, "}}") + `,"user":{"id":"9","username":"reader"},"user_guild_settings":` + testAlertSettings + `}}`
	sendFrame(t, server, ready)
	if f := expectLive(t, l, "CONNECTED").FavoriteDMs; len(f) != 1 || f[0] != "75" {
		t.Fatal("favorites lost beside the mute rules")
	}
	expectOp(t, server, 37)
	expectLive(t, l, "SUBSCRIBED")
	seq := 1
	post := func(id, guild, channel, author, extra string) {
		t.Helper()
		seq++
		sendFrame(t, server, fmt.Sprintf(`{"op":0,"s":%d,"t":"MESSAGE_CREATE","d":%s}`, seq, testPost(id, guild, channel, author, extra)))
	}
	const me = `,"mentions":[{"id":"9","username":"reader"}]`
	// Nothing below reaches the UI until the mention in another channel.
	post("30", "14", "999", "8", "")
	post("31", "14", "57", "8", me)
	post("32", "15", "59", "8", me)
	post("33", "14", "56", "8", `,"mention_everyone":true`)
	post("34", "14", "56", "8", me)
	e := expectLive(t, l, "MESSAGE_CREATE")
	if e.MessageID != "34" || e.GuildID != "14" || e.ChannelID != "56" || !e.Alert || !e.Mention ||
		e.NewMessage == nil || e.NewMessage.Content != "paper" || e.NewMessage.Author.Username != "Robin" {
		t.Fatal("mention outside the open channel did not notify, or an earlier post leaked")
	}
	// The open channel still receives every post; only a mention is marked.
	post("35", "14", "55", "8", "")
	if e = expectLive(t, l, "MESSAGE_CREATE"); e.MessageID != "35" || e.Alert || e.NewMessage == nil {
		t.Fatal("ordinary post in the open channel marked as a notification")
	}
	post("36", "14", "55", "8", me)
	if e = expectLive(t, l, "MESSAGE_CREATE"); e.MessageID != "36" || !e.Alert || !e.Mention {
		t.Fatal("mention in the open channel not marked")
	}
	// A muted DM still moves in the inbox, without content or a notification.
	post("37", "", "76", "8", `,"channel_type":1`)
	if e = expectLive(t, l, "MESSAGE_CREATE"); e.MessageID != "37" || e.Alert || e.NewMessage != nil {
		t.Fatal("muted DM carried content")
	}
	post("38", "", "74", "8", `,"channel_type":3`)
	if e = expectLive(t, l, "MESSAGE_CREATE"); e.MessageID != "38" || !e.Alert || !e.Group || e.Mention ||
		e.NewMessage == nil || e.GuildID != "" {
		t.Fatal("group DM did not notify")
	}
	post("39", "", "74", "9", `,"channel_type":1`)
	if e = expectLive(t, l, "MESSAGE_CREATE"); e.MessageID != "39" || e.Alert || e.NewMessage != nil {
		t.Fatal("the reader's own message notified")
	}
	// Unmuting on another device applies to the next post, not after a restart.
	seq++
	sendFrame(t, server, fmt.Sprintf(`{"op":0,"s":%d,"t":"USER_GUILD_SETTINGS_UPDATE","d":{"guild_id":"14","suppress_everyone":true,"message_notifications":1,"channel_overrides":[]}}`, seq))
	post("40", "14", "57", "8", me)
	if e = expectLive(t, l, "MESSAGE_CREATE"); e.MessageID != "40" || !e.Alert {
		t.Fatal("server settings update ignored, or it reached the UI as an event")
	}
	seq++
	sendFrame(t, server, fmt.Sprintf(`{"op":0,"s":%d,"t":"USER_GUILD_SETTINGS_UPDATE","d":{"guild_id":null,"channel_overrides":[{"channel_id":"74","muted":true,"flags":2048}]}}`, seq))
	if f := expectLive(t, l, "USER_GUILD_SETTINGS_UPDATE").FavoriteDMs; len(f) != 1 || f[0] != "74" {
		t.Fatal("private settings update lost its favorites")
	}
	post("41", "", "74", "8", `,"channel_type":1`)
	post("42", "", "76", "8", `,"channel_type":1`)
	if e = expectLive(t, l, "MESSAGE_CREATE"); e.MessageID != "41" || e.Alert {
		t.Fatal("newly muted DM notified")
	}
	if e = expectLive(t, l, "MESSAGE_CREATE"); e.MessageID != "42" || !e.Alert {
		t.Fatal("DM unmuted by a full private row stayed silent")
	}
}

// A settings row with hundreds of overrides and a READY of several megabytes
// both take the streaming path, which captures members instead of decoding.
func TestLiveAlertStreaming(t *testing.T) {
	var overrides []string
	for i := range 700 {
		overrides = append(overrides, fmt.Sprintf(`{"channel_id":"%d","collapsed":false,"flags":0,"message_notifications":3,"muted":%t,"mute_config":null}`, 5000+i, i%2 == 0))
	}
	list := strings.Join(overrides, ",")
	if len(list) < 40<<10 {
		t.Fatal("fixture takes the fast path")
	}
	for _, order := range []string{
		`{"op":0,"s":4,"t":"USER_GUILD_SETTINGS_UPDATE","d":{"guild_id":"14","suppress_everyone":true,"message_notifications":2,"channel_overrides":[` + list + `],"version":9}}`,
		`{"d":{"version":9,"channel_overrides":[` + list + `],"message_notifications":2,"suppress_everyone":true,"guild_id":"14"},"t":"USER_GUILD_SETTINGS_UPDATE","s":4,"op":0}`,
	} {
		var f liveFrame
		if streamLiveJSON(strings.NewReader(order), &f) != nil || !f.D.Settings.known() || !f.D.Settings.partial {
			t.Fatal("large settings row not projected")
		}
		rule := f.D.Settings.rules["14"]
		if rule == nil || !rule.nothing || !rule.noEveryone || len(rule.channels) != 350 ||
			!rule.channels["5000"].muted || f.D.Settings.favorites != nil {
			t.Fatal("large settings row lost a rule")
		}
	}
	var f liveFrame
	private := `{"op":0,"s":4,"t":"USER_GUILD_SETTINGS_UPDATE","d":{"guild_id":null,"channel_overrides":[` + list + `,{"channel_id":"75","flags":2048}]}}`
	if streamLiveJSON(strings.NewReader(private), &f) != nil || len(f.D.Settings.favorites) != 1 ||
		!f.D.Settings.rules[""].silent("5000", time.Now()) || f.D.Settings.rules[""].silent("5001", time.Now()) {
		t.Fatal("large private row lost favorites or mutes")
	}
	// A nested user object must not replace the account's own.
	ready := livePadded(64<<10, `,"guilds":[{"user":{"id":"3"}}],"user":{"id":"9","username":"reader"},"session_id":"s"},"t":"READY","s":1,"op":0}`)
	if streamLiveJSON(ready, &f) != nil || f.D.User != "9" {
		t.Fatal("large READY lost the account ID")
	}
}
