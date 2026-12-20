package client

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRichHistoryAndRoundTrip(t *testing.T) {
	const data = `[{
		"id":"100","channel_id":"2","guild_id":"3","type":19,"flags":0,
		"author":{"id":"10","username":"littlecat"},"member":{"nick":"小貓"},
		"content":"<@11> <@&12> <#13>",
		"mentions":[{"id":"11","global_name":"May","member":{"nick":"M"}}],
		"mention_roles":["12"],"mention_channels":[{"id":"13","name":"announcements"}],
		"resolved":{"roles":{"12":{"id":"12","name":"Board"}}},
		"message_reference":{"type":0,"message_id":"95","channel_id":"2"},
		"referenced_message":{"id":"95","content":"Hi"},
		"thread":{"id":"98","name":"Archive"},
		"embeds":[{"type":"rich","title":"Event","description":"**Today**","url":"https://example.invalid/",
			"author":{"name":"A","icon_url":"https://example.invalid/a","proxy_icon_url":"https://example.invalid/b"},
			"footer":{"text":"Thanks"},"color":100,"timestamp":"2026-01-05T00:00:00Z",
			"image":{"url":"https://example.invalid/pic.png","proxy_url":"https://media.discordapp.net/external/a/https/example.invalid/pic.png"},
			"thumbnail":{"url":"attachment://cover.jpg"},
			"fields":[{"name":"Where","value":"北部","inline":true}]}],
		"attachments":[{"id":"1","filename":"cover.jpg","size":42,"url":"https://cdn.discordapp.com/attachments/2/1/cover.jpg","content_type":"image/jpeg"}],
		"sticker_items":[{"id":"34","name":"Cat","format_type":2}]
	},{
		"id":"99","flags":32768,"application_id":"77","components":[
			{"type":17,"id":1,"accent_color":444,"components":[
				{"type":9,"components":[{"type":10,"content":"# News"}],"accessory":{"type":11,"media":{"url":"attachment://cover.jpg"}}},
				{"type":14},{"type":14,"divider":false,"spacing":2},
				{"type":12,"items":[{"media":{"url":"https://cdn.discordapp.com/attachments/2/1/cover.jpg"},"spoiler":true}]},
				{"type":13,"file":{"url":"attachment://guide.pdf"}},
				{"type":1,"components":[{"type":3,"custom_id":"time","options":[{"label":"AM","value":"am","default":true}]}]}
			]},{"type":987,"label":"Future"}]
	},{
		"id":"98","flags":16384,"message_reference":{"type":1,"message_id":"33"},"message_snapshots":[
			{"message":{"content":"Forward","stickers":[{"id":"2","name":"Star","format_type":1}]}}]
	},{"id":"97","type":304,"content":"future message"}]`
	c := scripted(t, session, exchange{method: "GET", url: base + "/channels/2/messages?limit=20", status: 200, response: data})
	rows, err := c.History("2", "")
	if err != nil || len(rows) != 4 {
		t.Fatal("failed to read rich history")
	}
	m := rows[0]
	if m.Type != 19 || m.Author.Display() != "小貓" || m.Mentions[0].Display() != "M" || m.MentionChannels[0].Name != "announcements" ||
		m.MentionRoles[0] != "12" || m.Resolved.Roles["12"].Name != "Board" || m.Reference.MessageID != "95" || m.Reply.ID != "95" || m.Thread.Name != "Archive" || m.Stickers[0].ID != "34" {
		t.Fatal("message identity, reference, mention, thread or sticker lost")
	}
	e := m.Embeds[0]
	if e.Author.Name != "A" || e.Footer.Text != "Thanks" || !e.Image.Attachment().Allowed() || !m.MediaAttachment(*e.Thumbnail).Allowed() || !e.Fields[0].Inline || e.Fields[0].Value != "北部" || e.Timestamp == nil {
		t.Fatal("embed data missing")
	}
	v2 := rows[1]
	children := v2.Components[0].Components
	if v2.Flags != FlagComponentsV2 || v2.Components[0].AccentColor != 444 || children[0].Components[0].Content != "# News" ||
		children[0].Accessory.Media.URL != "attachment://cover.jpg" || !children[1].Divider || children[1].Spacing != 1 || children[2].Divider ||
		!children[3].Items[0].Spoiler || children[4].File.URL != "attachment://guide.pdf" || v2.Components[1].Type != 987 {
		t.Fatal("nested component data missing")
	}
	menu := children[5].Components[0]
	if !menu.Options[0].Default || menu.MinValues != 1 || menu.MaxValues != 1 || !v2.CanInteract(menu) {
		t.Fatal("string select defaults not applied")
	}
	if rows[2].Flags != FlagHasSnapshot || rows[2].Snapshots[0].Message.Stickers[0].Name != "Star" || rows[3].Type != 304 {
		t.Fatal("forward or unknown type lost")
	}
	cache, err := json.Marshal(rows)
	var restored []Message
	if err != nil || json.Unmarshal(cache, &restored) != nil || !reflect.DeepEqual(restored, rows) {
		t.Fatal("cached messages changed on round trip")
	}
}

func TestWireLimits(t *testing.T) {
	// String contents, even escaped delimiters, do not affect structural limits.
	b, err := json.Marshal(map[string]string{"id": "1", "content": strings.Repeat(`"{[,`, 7000)})
	var msg Message
	if err != nil || !fitsWireBudget(b) || json.Unmarshal(b, &msg) != nil || msg.Truncated {
		t.Fatal("ordinary quoted text treated as a structure")
	}
	for _, s := range []string{
		`{"id":"2","components":` + strings.Repeat("[", 32) + strings.Repeat("]", 32) + `}`,
		`{"id":"2","extra":[` + strings.Repeat("0,", 300) + `1]}`,
		`{"id":"2","content":"` + strings.Repeat("x", 257<<10) + `"}`,
	} {
		if fitsWireBudget([]byte(s)) || json.Unmarshal([]byte(s), &msg) != nil || !msg.Truncated || msg.ID != "2" || len(msg.Components) > 0 {
			t.Fatal("oversized post did not fall back cleanly")
		}
	}
	var menu Component
	if json.Unmarshal([]byte(`{"type":3,"options":[`+strings.Repeat(`{},`, 25)+`{}]}`), &menu) != nil || !menu.Disabled {
		t.Fatal("oversized string selection was not disabled")
	}
	var rows messageList
	if json.Unmarshal([]byte("["+strings.Repeat(`{"id":"1"},`, Batch)+`{}]`), &rows) == nil || json.Unmarshal([]byte(`null`), &rows) == nil {
		t.Fatal("accepted invalid top-level list")
	}
}

func TestPollSelectionAndRefresh(t *testing.T) {
	const poll = base + "/channels/8/polls/45/answers/@me"
	const read = base + "/channels/8/messages?around=45&limit=3"
	c := scripted(t, session,
		exchange{method: "PUT", url: poll, status: 204, payload: `{"answer_ids":[7,13]}`},
		exchange{method: "GET", url: read, status: 200, response: `[{"id":"46"},{"id":"45","poll":{
		"question":{"text":"When?"},"answers":[{"answer_id":7,"poll_media":{"text":"Now","emoji":{"name":"✅"}}},{"answer_id":13,"poll_media":{"text":"Later"}}],
		"expiry":null,"allow_multiselect":true,"layout_type":1,"results":{"is_finalized":false,"answer_counts":[{"id":13,"count":4,"me_voted":true}]}}},{"id":"44"}]`},
		exchange{method: "PUT", url: poll, status: 204, payload: `{"answer_ids":[]}`},
		exchange{method: "GET", url: read, status: 200, response: `[{"id":"46"},{"id":"44"}]`})
	if c.Vote("8", "45", []int{7, 13}) != nil {
		t.Fatal("multi-vote failed")
	}
	m, err := c.Message("8", "45")
	if err != nil || m.Poll == nil || m.Poll.Closed() || m.Poll.Question.Text != "When?" || m.Poll.Answers[0].Media.Emoji.Name != "✅" ||
		m.Poll.Count(7).Count != 0 || m.Poll.Count(13).Count != 4 || !m.Poll.Count(13).MeVoted || !m.Poll.AllowMultiselect {
		t.Fatal("poll results mismatched")
	}
	m.Poll.Results.IsFinalized = true
	if !m.Poll.Closed() {
		t.Fatal("finalized poll treated as open")
	}
	if c.Vote("8", "45", nil) != nil {
		t.Fatal("clear vote failed")
	}
	if _, err := c.Message("8", "45"); err != ErrDenied {
		t.Fatal("refetch returned a different message")
	}
	for _, bad := range [][]int{{0}, {-1}, {3, 3}, make([]int, 11)} {
		if c.Vote("8", "45", bad) == nil {
			t.Fatal("invalid vote accepted")
		}
	}
	if c.Vote("x", "45", []int{1}) == nil {
		t.Fatal("invalid path accepted")
	}
	if _, err := c.Message("8", "../"); err == nil {
		t.Fatal("invalid lookup accepted")
	}
}
