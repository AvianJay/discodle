package client

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestModalCorrelation(t *testing.T) {
	frame := gatewayFrame{T: "INTERACTION_MODAL_CREATE", D: json.RawMessage(formJSON)}
	if m, ok := matchingModal(frame, "79", "7", "3", "match"); !ok || m == nil || m.Title != "Signup" {
		t.Fatal("matching modal was ignored")
	}
	for _, args := range [][4]string{
		{"79", "7", "3", ""}, {"79", "7", "3", "unrelated"}, {"79", "7", "9", "match"}, {"79", "9", "3", "match"}, {"80", "7", "3", "match"},
	} {
		if m, ok := matchingModal(frame, args[0], args[1], args[2], args[3]); ok || m != nil {
			t.Fatal("unrelated event accepted")
		}
	}
	for _, other := range []gatewayFrame{
		{Op: 1, T: frame.T, D: frame.D},
		{T: "INTERACTION_IFRAME_MODAL_CREATE", D: frame.D},
		{T: frame.T, D: json.RawMessage(`{`)},
		{T: frame.T, D: json.RawMessage(strings.Repeat(" ", 257<<10))},
		{T: frame.T, D: json.RawMessage(strings.Replace(formJSON, `"id":"9"`, `"id":"false"`, 1))},
		{T: frame.T, D: json.RawMessage(strings.Replace(formJSON, `"nonce":"match"`, `"nonce":null`, 1))},
	} {
		if m, ok := matchingModal(other, "79", "7", "3", "match"); ok || m != nil {
			t.Fatal("unexpected modal accepted")
		}
	}
}
