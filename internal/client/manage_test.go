package client

import (
	"encoding/binary"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestManagePosts(t *testing.T) {
	const post = base + "/channels/7/messages/9"
	const pin = base + "/channels/7/messages/pins/9"
	c := scripted(t, session,
		exchange{method: "POST", url: base + "/channels/7/messages", status: 200, response: `{"id":"10"}`, payload: `{
			"content":"<@5> <@5> hi","allowed_mentions":{"parse":[],"users":["5"],"roles":["6"],"replied_user":true},
			"message_reference":{"channel_id":"7","message_id":"9","fail_if_not_exists":true}}`},
		exchange{method: "PATCH", url: post, status: 200, response: `{"id":"9","content":"fixed","edited_timestamp":"2026-01-02T00:00:00Z"}`,
			payload: `{"content":"fixed","allowed_mentions":{"parse":[],"replied_user":false}}`},
		exchange{method: "PATCH", url: post, status: 200, response: `{"id":"8"}`,
			payload: `{"content":"x","allowed_mentions":{"parse":[],"replied_user":false}}`},
		exchange{method: "PUT", url: pin, status: 204}, exchange{method: "DELETE", url: pin, status: 204},
		exchange{method: "GET", url: base + "/channels/7/messages/pins?limit=20", status: 200,
			response: `{"items":[{"pinned_at":"2026-01-02T03:04:05.123456Z","message":{"id":"9","channel_id":"7"}}],"has_more":true}`},
		exchange{method: "GET", url: base + "/channels/7/messages/pins?limit=20&before=2026-01-02T03:04:05.123456Z", status: 200, response: `{"items":[]}`},
		exchange{method: "POST", url: base + "/channels/7/typing", status: 204},
		exchange{method: "DELETE", url: post, status: 403, response: `{"code":50013}`},
		exchange{method: "DELETE", url: post, status: 204})
	if m, err := c.Send("7", "<@5> <@5> hi", "9", Pings{Users: []string{"5", "5", "bad"}, Roles: []string{"6"}, Reply: true}); err != nil || m.ID != "10" {
		t.Fatal("picked people were not named")
	}
	if m, err := c.Edit("7", "9", "fixed", Pings{}); err != nil || m.Edited == nil || m.Content != "fixed" {
		t.Fatal("edit failed")
	}
	if _, err := c.Edit("7", "9", "x", Pings{}); err != ErrInvalid {
		t.Fatal("accepted the answer for another post")
	}
	if c.Pin("7", "9", true) != nil || c.Pin("7", "9", false) != nil {
		t.Fatal("pin failed")
	}
	list, more, err := c.Pins("7", time.Time{})
	if err != nil || !more || len(list) != 1 || !list[0].Message.Pinned {
		t.Fatal("pins failed")
	}
	if list, more, err := c.Pins("7", list[0].At); err != nil || more || len(list) != 0 {
		t.Fatal("next batch of pins failed")
	}
	if c.Typing("7") != nil || c.Delete("7", "9") != ErrDenied || c.Delete("7", "9") != nil {
		t.Fatal("typing or delete failed")
	}
	// Nothing invalid leaves the device.
	if _, err := c.Edit("7", "9", " ", Pings{}); err != errLength {
		t.Fatal("empty edit")
	}
	if c.Delete("7", "../9") == nil || c.Pin("", "9", true) == nil || c.Typing("x") == nil {
		t.Fatal("invalid ID accepted")
	}
}

func TestPermissions(t *testing.T) {
	for _, tc := range []struct {
		item             Item
		known, send, pin bool
	}{
		{Item{}, false, false, false},
		{Item{Permissions: "3072"}, true, true, false},
		{Item{Permissions: "8"}, true, true, true}, // Administrator
		{Item{Permissions: "2251799813685248"}, true, false, true},
		{Item{Permissions: "0"}, true, false, false},
		{Item{Permissions: "0", Owner: true}, true, true, true},
		{Item{Permissions: "-1"}, true, false, false},
	} {
		if tc.item.Known() != tc.known || tc.item.Can(SendMessages) != tc.send || tc.item.Can(PinMessages|ManageMessages) != tc.pin {
			t.Errorf("wrong reading of %q", tc.item.Permissions)
		}
	}
	// A thread calls its first member "owner". The post must survive that.
	var m Message
	if json.Unmarshal([]byte(`{"id":"1","content":"x","thread":{"id":"2","name":"t","owner":{"user_id":"3"}}}`), &m) != nil ||
		m.Truncated || m.Thread == nil || bool(m.Thread.Owner) {
		t.Fatal("thread owner spoiled the post")
	}
}

func TestProfile(t *testing.T) {
	const query = "/profile?type=popout&with_mutual_guilds=true&with_mutual_friends=false&with_mutual_friends_count=true"
	c := scripted(t, session,
		exchange{method: "GET", url: base + "/users/5" + query + "&guild_id=3", status: 200, response: `{
			"user":{"id":"5","username":"mei","global_name":"美美","bio":"*hi*","public_flags":65536,"bot":true,
				"primary_guild":{"identity_guild_id":"3","identity_enabled":true,"tag":"CATS","badge":"abc"}},
			"user_profile":{"pronouns":"she/her","bio":"hello"},"guild_member":{"nick":"M","roles":["8"],"joined_at":"2025-05-06T00:00:00Z"},
			"guild_member_profile":{"pronouns":"","bio":""},"mutual_guilds":[{"id":"3","nick":null}],"mutual_friends_count":4,
			"badges":[{"id":"x","description":"HypeSquad"}],"premium_since":null,"unknown":{"a":[1]}}`},
		exchange{method: "GET", url: base + "/users/6" + query, status: 200, response: `{"user":{"id":"5"}}`},
		exchange{method: "GET", url: base + "/guilds/3?with_counts=true", status: 200, response: `{"id":"3","name":"Cats","owner_id":"5",
			"roles":[{"id":"8","name":"mod","mentionable":true}],"approximate_member_count":12,"premium_subscription_count":2,"emojis":[{"id":"1"}]}`},
		exchange{method: "GET", url: base + "/channels/7", status: 200, response: `{"id":"7","type":0,"topic":"news","last_pin_timestamp":"2026-01-01T00:00:00Z"}`})
	p, err := c.Profile("5", "3")
	if err != nil || p.User.Display() != "美美" || !p.User.Verified() || p.Member == nil || p.Member.Roles[0] != "8" || p.Friends != 4 ||
		p.About.Pronouns != "she/her" || p.Here == nil || len(p.Badges) != 1 {
		t.Fatal("profile did not decode")
	}
	if tag, ok := p.User.Tag(); !ok || tag.Text != "CATS" {
		t.Fatal("server tag lost")
	}
	if _, err := c.Profile("6", ""); err != ErrInvalid {
		t.Fatal("accepted another account")
	}
	if g, err := c.Guild("3"); err != nil || g.Name != "Cats" || g.OwnerID != "5" || g.Members != 12 || g.Boosts != 2 || len(g.Roles) != 1 {
		t.Fatal("server did not decode")
	}
	if ch, err := c.Channel("7"); err != nil || ch.Topic != "news" || ch.LastPin == nil {
		t.Fatal("channel did not decode")
	}
	if _, err := c.Profile("5/x", ""); err != ErrInvalid {
		t.Fatal("invalid ID accepted")
	}
	if at := Created("175928847299117063"); !at.Equal(time.Date(2016, 4, 30, 11, 18, 25, 796e6, time.UTC)) {
		t.Fatalf("wrong creation time %v", at.UTC())
	}
	if !Created("5").IsZero() || !Created("x").IsZero() {
		t.Fatal("made up a creation time")
	}
}

func protoField(tag, wire int, body []byte) []byte {
	b := binary.AppendUvarint(nil, uint64(tag<<3|wire))
	if wire == 2 {
		b = binary.AppendUvarint(b, uint64(len(body)))
	}
	return append(b, body...)
}

func TestAccountPlace(t *testing.T) {
	text := func(s string) []byte { return protoField(1, 2, []byte(s)) }
	local := append(protoField(1, 2, text("zh-TW")), protoField(2, 2, protoField(1, 0, []byte{0x10}))...)
	local = append(local, protoField(3, 2, text("Asia/Taipei"))...)
	settings := append(protoField(14, 2, nil), protoField(12, 2, local)...)
	if p := decodePlace(settings); p != (Place{"zh-TW", "Asia/Taipei"}) {
		t.Fatalf("got %+v", p)
	}
	for _, b := range [][]byte{nil, settings[:len(settings)-1], protoField(12, 0, []byte{1}), protoField(12, 2, protoField(3, 2, text(strings.Repeat("x", 65))))} {
		if p := decodePlace(b); p != (Place{}) {
			t.Fatalf("damaged settings gave %+v", p)
		}
	}
	reply, _ := json.Marshal(map[string][]byte{"settings": settings})
	// One server has no order to look up, but the place is still wanted.
	c := scripted(t, session,
		exchange{method: "GET", url: guildList, status: 200, response: `[{"id":"3"}]`},
		exchange{method: "GET", url: base + "/users/@me/settings-proto/1", status: 200, response: string(reply)},
		exchange{method: "GET", url: guildList, status: 200, response: `[{"id":"3"}]`})
	var p Place
	if got, err := c.OrderedGuilds(nil, &p); err != nil || !reflect.DeepEqual(got, []Item{{ID: "3"}}) || p.Zone != "Asia/Taipei" {
		t.Fatal("place was not read")
	}
	if _, err := c.OrderedGuilds(nil, nil); err != nil {
		t.Fatal("unwanted place was read")
	}
}
