package client

import (
	"encoding/json"
	"reflect"
	"testing"
)

func checkDMOrder(t *testing.T, items []Item, expected ...string) {
	t.Helper()
	if len(items) != len(expected) {
		t.Fatal("DM directory lost or added a conversation")
	}
	for i := range expected {
		if items[i].ID != expected[i] {
			t.Fatalf("incorrect DM order at row %d", i)
		}
	}
}

func TestDMDirectoryActivity(t *testing.T) {
	c := scripted(t, session, exchange{
		method: "GET", url: base + "/users/@me/channels", status: 200,
		response: `[
			{"id":"5","type":1,"last_message_id":"9007199254740992","recipients":[{"id":"4","username":"A"}]},
			{"id":"6","type":1,"last_message_id":"18446744073709551615","is_spam":true},
			{"id":"7","type":3,"last_message_id":"9007199254740993","name":"Group"},
			{"id":"101","type":3,"last_message_id":null},
			{"id":"89","type":1,"last_message_id":"100"},
			{"id":"9","type":1,"last_message_id":"18446744073709551614","is_message_request":true},
			{"id":"99","type":1},
			{"id":"8","type":3,"last_message_id":"18446744073709551612"},
			{"id":"42","type":0,"last_message_id":"12345678"}
		]`,
	})
	rows, err := c.Channels("dm")
	if err != nil {
		t.Fatal("could not read DM directory")
	}
	checkDMOrder(t, rows, "8", "7", "5", "101", "89", "99", "9", "6")
	if !rows[1].Group || rows[2].OwnerID != "4" || !rows[6].MessageRequest || !rows[7].Spam {
		t.Fatal("sorting changed DM metadata")
	}
	// The same fields must survive the encrypted snapshot's JSON round trip.
	data, err := json.Marshal(rows)
	var snapshot []Item
	if err != nil || json.Unmarshal(data, &snapshot) != nil || !reflect.DeepEqual(rows, snapshot) {
		t.Fatal("DM snapshot lost ordering information")
	}
}

func TestDMStableAndFallback(t *testing.T) {
	items := []Item{
		{ID: "1", LastMessageID: "10"}, {ID: "2", LastMessageID: "10"},
		{ID: "9", LastMessageID: "18446744073709551616"},
		{ID: "11", LastMessageID: "bad"}, {ID: "12", LastMessageID: "0"},
	}
	SortDMs(items)
	checkDMOrder(t, items, "12", "11", "1", "2", "9")
}

func TestDMLiveActivity(t *testing.T) {
	rows := []Item{
		{ID: "1", LastMessageID: "100"}, {ID: "2", LastMessageID: "99"},
		{ID: "3", Group: true}, {ID: "4", MessageRequest: true},
		{ID: "5", MessageRequest: true}, {ID: "6", Spam: true},
	}
	SortDMs(rows)
	if !BumpDM(rows, "3", "101") || !rows[0].Group || rows[0].LastMessageID != "101" {
		t.Fatal("new message did not promote a known group DM")
	}
	checkDMOrder(t, rows, "3", "1", "2", "5", "4", "6")
	if !BumpDM(rows, "4", "102") || !BumpDM(rows, "6", "103") || !BumpDM(rows, "3", "104") {
		t.Fatal("DM activity not recorded")
	}
	checkDMOrder(t, rows, "3", "1", "2", "4", "5", "6")
	prior := append([]Item(nil), rows...)
	for _, invalid := range []string{"104", "103", "0", "bad", "", "18446744073709551616"} {
		if BumpDM(rows, "3", invalid) {
			t.Fatal("stale, duplicate or malformed activity applied")
		}
	}
	if BumpDM(rows, "999", "200") || !reflect.DeepEqual(rows, prior) {
		t.Fatal("unexpected DM directory mutation")
	}
}
