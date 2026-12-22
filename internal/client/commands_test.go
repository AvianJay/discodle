package client

import (
	"encoding/json"
	"reflect"
	"testing"
)

const indexJSON = `{"version":"1","applications":[
	{"id":"79","name":"Weather","permissions":null},
	{"id":"80","name":"Closed","permissions":{"user":true,"channels":{"7":false}}}],
"application_commands":[
	{"id":"1","application_id":"79","version":"11","type":1,"name":"天氣","name_default":"weather","description":"預報","options":[
		{"type":3,"name":"city","description":"Where","required":true,"autocomplete":true},
		{"type":4,"name":"days","description":"How many","min_value":1,"max_value":7},
		{"type":3,"name":"unit","description":"","choices":[{"name":"攝氏","value":"c"},{"name":"F","value":"f"}]}]},
	{"id":"2","application_id":"79","version":"12","name":"alert","options":[
		{"type":2,"name":"rain","options":[{"type":1,"name":"on","description":"Start","options":[{"type":7,"name":"where","required":true}]},{"type":1,"name":"off"}]},
		{"type":1,"name":"list","description":"All"}]},
	{"id":"3","application_id":"80","version":"13","name":"hidden"},
	{"id":"4","application_id":"80","version":"14","name":"open","permissions":{"channels":{"7":true}}},
	{"id":"5","application_id":"79","version":"15","name":"adult","nsfw":true},
	{"id":"6","application_id":"79","version":"16","name":"private","contexts":[1,2]},
	{"id":"7","application_id":"79","version":"17","type":3,"name":"Translate"},
	{"id":"8","application_id":"79","version":"18","type":4,"name":"launch"},
	{"id":"9","application_id":"79","version":"19","name":"upload","options":[{"type":11,"name":"file","required":true}]}]}`

func TestCommandIndex(t *testing.T) {
	c := scripted(t, session,
		exchange{method: "GET", url: base + "/guilds/3/application-command-index", status: 200, response: indexJSON},
		exchange{method: "GET", url: base + "/channels/7/application-command-index", status: 200, response: indexJSON})
	list, err := c.Commands("3", "7")
	var titles []string
	for _, cmd := range list {
		titles = append(titles, cmd.Title)
	}
	want := []string{"/天氣", "/alert rain on", "/alert rain off", "/alert list", "/open", "Translate", "/upload"}
	if err != nil || !reflect.DeepEqual(titles, want) {
		t.Fatalf("got %q", titles)
	}
	if w := list[0]; w.Name != "weather" || w.AppName != "Weather" || w.About != "預報" || len(w.Options) != 3 || !w.Supported() ||
		w.Options[2].Choices[0].Title != "攝氏" || string(w.Options[2].Choices[0].Value) != `"c"` {
		t.Fatal("command did not decode")
	}
	if list[1].About != "Start" || len(list[1].Path) != 2 || list[6].Supported() {
		t.Fatal("subcommands or unsupported options")
	}
	list, err = c.Commands("dm", "7")
	if err != nil || len(list) != 8 {
		t.Fatal("private commands are missing")
	}
	if _, err := c.Commands("x", "7"); err != ErrInvalid {
		t.Fatal("invalid server")
	}
}

func TestInvoke(t *testing.T) {
	var index wireIndex
	if json.Unmarshal([]byte(indexJSON), &index) != nil {
		t.Fatal("index JSON")
	}
	list := index.list(false, "7")
	const endpoint = base + "/interactions"
	c := scripted(t, session,
		exchange{method: "POST", url: endpoint, status: 204, payload: `{"type":2,"application_id":"79","guild_id":"3","channel_id":"7","session_id":"s","nonce":"n",
			"data":{"id":"1","type":1,"name":"weather","version":"11","attachments":[],"options":[{"type":3,"name":"city","value":"台北"},{"type":4,"name":"days","value":3}]}}`},
		exchange{method: "POST", url: endpoint, status: 204, payload: `{"type":2,"application_id":"79","channel_id":"7",
			"data":{"id":"2","type":1,"name":"alert","version":"12","attachments":[],"options":[{"type":2,"name":"rain","options":[{"type":1,"name":"on","options":[{"type":7,"name":"where","value":"7"}]}]}]}}`},
		exchange{method: "POST", url: endpoint, status: 204, payload: `{"type":2,"application_id":"79","guild_id":"3","channel_id":"7",
			"data":{"id":"7","type":3,"name":"Translate","version":"17","attachments":[],"options":[],"target_id":"9"}}`},
		exchange{method: "POST", url: endpoint, status: 204, payload: `{"type":4,"application_id":"79","guild_id":"3","channel_id":"7","session_id":"s","nonce":"n",
			"data":{"id":"1","type":1,"name":"weather","version":"11","options":[{"type":3,"name":"city","value":"台","focused":true}]}}`})
	value := func(cmd Command, i int, text string) json.RawMessage {
		v, ok := cmd.Options[i].Encode(text)
		if !ok {
			t.Fatalf("%q refused", text)
		}
		return v
	}
	weather, rain, translate := list[0], list[1], list[5]
	values := map[string]json.RawMessage{"city": value(weather, 0, "台北"), "days": value(weather, 1, " 3")}
	if c.Invoke("3", "7", weather, values, "", "s", "n") != nil {
		t.Fatal("command failed")
	}
	if c.Invoke("dm", "7", rain, map[string]json.RawMessage{"where": value(rain, 0, "7")}, "", "", "") != nil {
		t.Fatal("subcommand failed")
	}
	if c.Invoke("3", "7", translate, nil, "9", "", "") != nil {
		t.Fatal("message command failed")
	}
	if c.Suggest("3", "7", weather, nil, "city", "台", "s", "n") != nil {
		t.Fatal("suggestions failed")
	}
	// Refused before anything is sent.
	for _, bad := range []map[string]json.RawMessage{nil, {"city": []byte(`"x"`), "other": []byte(`1`)}} {
		if c.Invoke("3", "7", weather, bad, "", "", "") == nil {
			t.Fatal("incomplete command sent")
		}
	}
	if c.Invoke("3", "7", weather, values, "9", "", "") == nil || c.Invoke("3", "7", translate, nil, "", "", "") == nil || c.Invoke("3", "7", list[6], nil, "", "", "") == nil {
		t.Fatal("wrong target or unsupported command sent")
	}
	for _, text := range []string{"0", "8", "2.5", "x", "", "99999999999999999999"} {
		if _, ok := weather.Options[1].Encode(text); ok {
			t.Fatalf("%q accepted as 1–7", text)
		}
	}
	if _, ok := rain.Options[0].Encode("general"); ok {
		t.Fatal("a channel needs an ID")
	}
	if _, ok := (Param{Type: OptString, Length: 2}).Encode("貓貓貓"); ok {
		t.Fatal("too long")
	}
	if v, ok := (Param{Type: OptBool}).Encode("true"); !ok || string(v) != "true" {
		t.Fatal("boolean")
	}
}
