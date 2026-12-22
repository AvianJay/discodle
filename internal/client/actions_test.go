package client

import (
	"encoding/json"
	"strings"
	"testing"
)

func interactionMessage() (Message, Component, Component) {
	button := Component{Type: 2, Style: 1, Label: "Show", CustomID: "open"}
	menu := Component{Type: 3, CustomID: "when", MinValues: 1, MaxValues: 2, Options: []Option{{Label: "Now", Value: "today"}, {Label: "Later", Value: "tomorrow"}}}
	m := Message{ID: "48", ChannelID: "7", GuildID: "3", ApplicationID: "79", Flags: FlagComponentsV2, Components: []Component{{Type: 17, Components: []Component{
		{Type: 9, Accessory: &button}, {Type: 1, Components: []Component{menu}},
	}}}}
	return m, button, menu
}

func TestClickAndSelect(t *testing.T) {
	m, button, menu := interactionMessage()
	const endpoint = base + "/interactions"
	c := scripted(t, session,
		exchange{method: "POST", url: endpoint, status: 204, payload: `{"type":3,"channel_id":"7","guild_id":"3","message_id":"48","message_flags":32768,"application_id":"79","data":{"component_type":2,"custom_id":"open"}}`},
		exchange{method: "POST", url: endpoint, status: 204, payload: `{"type":3,"channel_id":"7","message_id":"48","message_flags":32768,"application_id":"79","session_id":"window","nonce":"corr","data":{"component_type":3,"custom_id":"when","values":["tomorrow"]}}`})
	if c.Interact("3", "7", m, button, nil, "", "") != nil {
		t.Fatal("button failed")
	}
	m.GuildID = ""
	if c.Interact("dm", "7", m, menu, []string{"tomorrow"}, "window", "corr") != nil {
		t.Fatal("DM selection failed")
	}
}

func TestLocalActionChecks(t *testing.T) {
	m, button, menu := interactionMessage()
	c := scripted(t, session)
	for _, vals := range [][]string{nil, {"not_present"}, {"today", "today"}, {"tomorrow", "today", "today"}} {
		if c.Interact("3", "7", m, menu, vals, "", "") == nil {
			t.Fatal("invalid menu choice submitted")
		}
	}
	if c.Interact("3", "8", m, button, nil, "", "") == nil || c.Interact("3", "7", m, button, []string{"bad"}, "", "") == nil || c.Interact("4", "7", m, button, nil, "", "") == nil {
		t.Fatal("invalid interaction context accepted")
	}
	if m.CanInteract(Component{Type: 2, Style: 1, CustomID: "invented"}) {
		t.Fatal("unrelated control enabled")
	}
	for _, control := range []Component{
		{Type: 2, Style: 5, CustomID: "url", URL: "https://example.invalid"},
		{Type: 2, Style: 6, CustomID: "paid", SKU: "9"},
		{Type: 2, Style: 4, CustomID: "disabled", Disabled: true},
		{Type: 2, Style: 2, CustomID: strings.Repeat("x", 101)},
		{Type: 5, CustomID: "unsupported"}, {Type: 3, CustomID: "none"},
	} {
		m.Components = []Component{control}
		if m.CanInteract(control) {
			t.Fatal("invalid/unsupported control enabled")
		}
	}
	m.Components = []Component{button, button}
	if m.CanInteract(button) {
		t.Fatal("ambiguous action enabled")
	}
	m.Components = []Component{{Type: 1, Components: []Component{button}}}
	m.Flags = FlagHasSnapshot
	if m.CanInteract(button) {
		t.Fatal("forwarded action enabled")
	}
	m.Flags = 0
	m.ApplicationID = ""
	if m.CanInteract(button) {
		t.Fatal("no bot identity")
	}
	m.Author = User{Bot: true, ID: "79"}
	if !m.CanInteract(button) {
		t.Fatal("bot author application fallback lost")
	}
	m.WebhookID = "90"
	if m.CanInteract(button) {
		t.Fatal("assumed webhook ID was app ID")
	}
	m.Application = &Item{ID: "79"}
	m.ApplicationID = "10"
	if m.AppID() != "" {
		t.Fatal("accepted conflicting app IDs")
	}
}

const formJSON = `{"id":"9","channel_id":"7","guild_id":"3","custom_id":"signup","title":"Signup","application":{"id":"79","name":"Club"},"nonce":"match","components":[
	{"type":10,"content":"Reserve a seat"},
	{"type":18,"label":"Name","description":"Nickname","id":2,"component":{"type":4,"custom_id":"name","id":3,"style":1,"max_length":6}},
	{"type":1,"components":[{"type":4,"style":2,"required":false,"min_length":3,"label":"Notes","custom_id":"notes"}]}]}`

func TestModalSubmission(t *testing.T) {
	var modal Modal
	if json.Unmarshal([]byte(formJSON), &modal) != nil {
		t.Fatal("modal JSON")
	}
	in, err := modal.TextInputs()
	if err != nil || len(in) != 2 || in[0].Label != "Name" || in[0].Description != "Nickname" || !in[0].Required || in[1].Required {
		t.Fatal("modal field metadata")
	}
	c := scripted(t, session, exchange{method: "POST", url: base + "/interactions", status: 204, payload: `{
		"type":5,"application_id":"79","channel_id":"7","guild_id":"3",
		"data":{"id":"9","custom_id":"signup","components":[
			{"type":18,"id":2,"component":{"type":4,"id":3,"custom_id":"name","value":"小貓"}},
			{"type":1,"components":[{"type":4,"custom_id":"notes","value":""}]}
		]}}`})
	fields := map[string]string{"name": "小貓", "notes": ""}
	if c.SubmitForm("3", "7", "79", modal, fields, "", "") != nil {
		t.Fatal("submission failed")
	}
	for _, f := range []map[string]string{{"name": "A"}, {"name": "", "notes": ""}, {"name": "🐈🐈🐈🐈", "notes": ""}, {"name": "A", "notes": "ab"}} {
		if c.SubmitForm("3", "7", "79", modal, f, "", "") == nil {
			t.Fatal("invalid fields submitted")
		}
	}
	modal.Application.ID = "999"
	if c.SubmitForm("3", "7", "79", modal, fields, "", "") == nil {
		t.Fatal("different recipient")
	}
	modal.Components[1].Component.Type = 19
	if _, err := modal.TextInputs(); err == nil {
		t.Fatal("partial form accepted")
	}
}
