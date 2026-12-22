package client

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

const guildSettingsURL = base + "/users/@me/settings-proto/1"

func TestOrderedGuilds(t *testing.T) {
	// A synthetic settings proto containing a multi-guild folder and a
	// standalone guild. The first two IDs differ below float64 precision.
	wire := []byte{
		0x08, 0xac, 0x02, // unrelated varint
		0x72, 0x2d, // guild_folders
		0x0a, 0x16, // folder 1
		0x0a, 0x10, // two packed fixed64 IDs
		1, 0, 0, 0, 0, 0, 0x20, 0,
		0, 0, 0, 0, 0, 0, 0x20, 0,
		0x12, 2, 8, 7, // folder ID wrapper, not a guild
		0x0a, 9, // singleton, unpacked
		0x09, 4, 0, 0, 0, 0, 0, 0, 0,
		0x12, 8, 4, 0, 0, 0, 0, 0, 0, 0, // conflicting legacy positions
		0x7d, 1, 0, 0, 0, // unrelated fixed32
	}
	c := scripted(t, session,
		exchange{method: "GET", url: guildList, status: 200, response: `[
			{"id":"4","name":"Renamed","icon":"new"},
			{"id":"9007199254740992","name":"B"},
			{"id":"9007199254740993","name":"A"}]`},
		exchange{method: "GET", url: guildSettingsURL, status: 200,
			response: `{"settings":"` + base64.StdEncoding.EncodeToString(wire) + `"}`})
	previous := []Item{{ID: "4", Name: "Old"}, {ID: "7"}}
	got, err := c.OrderedGuilds(previous, nil)
	want := []Item{{ID: "9007199254740993", Name: "A"}, {ID: "9007199254740992", Name: "B"}, {ID: "4", Name: "Renamed", Icon: "new"}}
	if err != nil || !reflect.DeepEqual(got, want) || previous[0].Name != "Old" {
		t.Fatal("expected folder order and fresh metadata, without mutating prior state")
	}
}

func TestGuildOrderMissingAndDuplicateReferences(t *testing.T) {
	guilds := []Item{{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}}
	prev := []Item{{ID: "2"}, {ID: "1"}, {ID: "9"}}
	for _, tc := range []struct {
		name  string
		order guildOrder
		want  string
	}{
		{"partial layout", guildOrder{folders: []uint64{9, 4, 4, 3}}, "2143"},
		{"empty", guildOrder{}, "2134"},
		{"stale layout", guildOrder{folders: []uint64{9}, positions: []uint64{3, 2, 4, 1}}, "3241"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ids string
			for _, item := range tc.order.apply(guilds, prev) {
				ids += item.ID
			}
			if ids != tc.want {
				t.Fatal("wrong fallback order or lost membership")
			}
		})
	}
}

func TestGuildSettingsUnavailable(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		fail   error
	}{
		{200, `{}`, nil},
		{200, `{"settings":"!"}`, nil},
		{200, `{"settings":"cgE="}`, nil},
		{403, `{}`, nil},
		{503, `{}`, nil},
		{429, `{"retry_after":60}`, nil},
		{401, `{}`, ErrExpired},
		{403, `{"code":40002}`, ErrChallenge},
		{403, `{"code":60003}`, ErrStepUp},
	} {
		c := scripted(t, session,
			exchange{method: "GET", url: guildList, status: 200, response: `[{"id":"1"},{"id":"2"},{"id":"3"}]`},
			exchange{method: "GET", url: guildSettingsURL, status: tc.status, response: tc.body})
		got, err := c.OrderedGuilds([]Item{{ID: "2"}, {ID: "1"}}, nil)
		if !errors.Is(err, tc.fail) {
			t.Fatal("settings failure not classified correctly")
		}
		if err == nil && !reflect.DeepEqual(got, []Item{{ID: "2"}, {ID: "1"}, {ID: "3"}}) {
			t.Fatal("optional settings failure changed membership or previous order")
		}
		if tc.status == 429 {
			if _, err := c.Guilds(); err == nil {
				t.Fatal("optional settings request did not respect cooldown")
			}
		}
	}
}

func TestGuildOrderSkipsUnnecessaryRequests(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   int
	}{
		{200, `[]`, 0}, {200, `[{"id":"3"}]`, 1}, {401, `{}`, 0},
	} {
		c := scripted(t, session, exchange{method: "GET", url: guildList, status: tc.status, response: tc.body})
		got, err := c.OrderedGuilds(nil, nil)
		if len(got) != tc.want || (tc.status == 401) != errors.Is(err, ErrExpired) {
			t.Fatal("unexpected guild response")
		}
	}
}

func TestGuildOrderWireBounds(t *testing.T) {
	legacy := []byte{0x72, 9, 0x11, 3, 0, 0, 0, 0, 0, 0, 0}
	if got := decodeGuildOrder(legacy); !reflect.DeepEqual(got.positions, []uint64{3}) {
		t.Fatal("unpacked legacy positions not read")
	}
	big := binary.AppendUvarint([]byte{0x12}, 513*8)
	big = append(big, make([]byte, 513*8)...)
	big = append(binary.AppendUvarint([]byte{0x72}, uint64(len(big))), big...)
	for _, b := range [][]byte{
		{0}, {8, 0x80}, {0x72, 0x80}, {0x72, 3, 0x0a, 0x02, 1},
		{0x72, 5, 0x0a, 3, 0x0a, 1, 1}, // partial fixed64
		{0x72, 1, 0x0b}, {0x72, 1, 0x11}, {0x70, 0},
		binary.AppendUvarint([]byte{0x72}, 1<<32+1), big,
	} {
		data := append(append([]byte{}, legacy...), b...)
		got := decodeGuildOrder(data)
		if len(got.positions)+len(got.folders) != 0 {
			t.Fatal("invalid wire data left an incomplete order")
		}
	}
}
