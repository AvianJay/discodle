package client

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func connectedLive(t *testing.T) (*Live, *websocket.Conn) {
	t.Helper()
	client, server := loopbackGateway(t)
	l := openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return client, false, "" })
	t.Cleanup(l.Close)
	l.Watch("14", "55")
	sendFrame(t, server, testHello)
	expectOp(t, server, 2)
	sendFrame(t, server, strings.Replace(testReady, `"d":{`, `"d":{"user":{"id":"9"},`, 1))
	if expectLive(t, l, "CONNECTED").Session != "loopback" {
		t.Fatal("an interaction needs the session")
	}
	expectOp(t, server, 37)
	expectLive(t, l, "SUBSCRIBED")
	return l, server
}

func TestLiveTyping(t *testing.T) {
	l, server := connectedLive(t)
	typing := func(channel, guild, user, rest string) {
		sendFrame(t, server, `{"op":0,"s":2,"t":"TYPING_START","d":{"channel_id":"`+channel+`",`+guild+`"user_id":"`+user+`","timestamp":1`+rest+`}}`)
	}
	typing("56", `"guild_id":"14",`, "8", "") // another channel
	typing("55", "", "8", "")                 // a DM with the same ID cannot be
	typing("55", `"guild_id":"14",`, "9", "") // this account, elsewhere
	typing("55", `"guild_id":"14",`, "8", `,"member":{"nick":"小美","user":{"id":"8","username":"mei"}}`)
	e := expectLive(t, l, "TYPING_START")
	if len(e.People) != 1 || e.People[0].ID != "8" || e.People[0].Display() != "小美" {
		t.Fatal("who is typing was lost")
	}
	typing("55", `"guild_id":"14",`, "7", `,"member":{"user":{"id":"8"}}`)
	if e := expectLive(t, l, "TYPING_START"); e.People[0].ID != "7" || e.People[0].Username != "" {
		t.Fatal("named the wrong person")
	}
}

// Typing must neither push out a post nor call for a refresh.
func TestLiveTypingNeverCrowds(t *testing.T) {
	l := &Live{events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1), voices: newVoices()}
	l.Watch("14", "55")
	var d liveData
	if json.Unmarshal([]byte(`{"channel_id":"55","guild_id":"14","user_id":"8"}`), &d) != nil {
		t.Fatal("fixture")
	}
	for range 50 {
		l.dispatch("TYPING_START", d)
	}
	n := len(l.events)
	if n > cap(l.events)-3 {
		t.Fatal("no room left for a post")
	}
	for range n {
		if e := <-l.events; e.Kind != "TYPING_START" {
			t.Fatal("typing asked for a refresh")
		}
	}
}

func TestLiveEphemeral(t *testing.T) {
	l, server := connectedLive(t)
	post := func(kind, channel, content string, flags string) {
		sendFrame(t, server, `{"op":0,"s":2,"t":"`+kind+`","d":{"id":"20","channel_id":"`+channel+`","author":{"id":"79","bot":true},
			"timestamp":"2026-07-02T10:15:00Z","content":"`+content+`","flags":`+flags+`,"nonce":7}}`)
	}
	post("MESSAGE_CREATE", "56", "elsewhere", "64")
	post("MESSAGE_CREATE", "55", "", "192")
	e := expectLive(t, l, "MESSAGE_CREATE")
	if e.GuildID != "14" || e.NewMessage == nil || e.NewMessage.Flags&FlagLoading == 0 || e.Alert {
		t.Fatal("the private answer was not delivered")
	}
	post("MESSAGE_UPDATE", "55", "done", "64")
	if e := expectLive(t, l, "MESSAGE_UPDATE"); e.NewMessage == nil || e.NewMessage.Content != "done" {
		t.Fatal("the finished answer was not delivered")
	}
	// An ordinary edit still only says that there is one.
	sendFrame(t, server, `{"op":0,"s":3,"t":"MESSAGE_UPDATE","d":{"id":"21","guild_id":"14","channel_id":"55","author":{"id":"8"},"content":"x"}}`)
	if e := expectLive(t, l, "MESSAGE_UPDATE"); e.NewMessage != nil {
		t.Fatal("spliced a partial edit")
	}
}

func TestLiveInteractionAnswers(t *testing.T) {
	l, server := connectedLive(t)
	send := func(kind, d string) { sendFrame(t, server, `{"op":0,"s":2,"t":"`+kind+`","d":`+d+`}`) }
	send("INTERACTION_CREATE", `{"id":"1","nonce":"n"}`) // says nothing new
	send("INTERACTION_SUCCESS", `{"id":"1","nonce":null}`)
	send("INTERACTION_SUCCESS", `{"id":"1","nonce":"n"}`)
	if expectLive(t, l, "INTERACTION_SUCCESS").Nonce != "n" {
		t.Fatal("success lost")
	}
	send("INTERACTION_FAILURE", `{"id":"1","nonce":"m","reason_code":2}`)
	if expectLive(t, l, "INTERACTION_FAILURE").Nonce != "m" {
		t.Fatal("failure lost")
	}
	send("INTERACTION_MODAL_CREATE", strings.ReplaceAll(formJSON, "\n", ""))
	if e := expectLive(t, l, "INTERACTION_MODAL_CREATE"); e.Nonce != "match" || e.Form == nil || e.Form.Title != "Signup" || e.ChannelID != "7" {
		t.Fatal("form lost")
	}
	send("APPLICATION_COMMAND_AUTOCOMPLETE_RESPONSE", `{"nonce":"n","choices":[{"name":"Taipei","name_localized":"台北","value":"tpe"},{"name":"3","value":3}]}`)
	if e := expectLive(t, l, "SUGGESTIONS"); e.Nonce != "n" || len(e.Choices) != 2 || e.Choices[0].Title != "台北" || string(e.Choices[1].Value) != "3" {
		t.Fatal("suggestions lost")
	}
}

func TestLiveMemberSearch(t *testing.T) {
	l, server := connectedLive(t)
	for _, bad := range [][2]string{{"dm", "m"}, {"14", ""}, {"14", strings.Repeat("x", 101)}} {
		l.Search(bad[0], bad[1], "bad")
	}
	// Only the latest of a burst goes out.
	for _, name := range []string{"m", "me", "mei"} {
		l.Search("14", name, "n-"+name)
	}
	var ask struct {
		Guild        []string `json:"guild_id"`
		Query, Nonce string
		Limit        int
		Presences    bool
	}
	if json.Unmarshal(expectOp(t, server, 8), &ask) != nil || len(ask.Guild) != 1 || ask.Guild[0] != "14" || ask.Query != "mei" || ask.Nonce != "n-mei" || ask.Limit != searchLimit {
		t.Fatalf("wrong question %+v", ask)
	}
	members := `{"nick":"小美","user":{"id":"8","username":"mei"}},{"user":{"id":"bad"}},{"user":{"id":"7","username":"meimei"}}`
	sendFrame(t, server, `{"op":0,"s":2,"t":"GUILD_MEMBERS_CHUNK","d":{"guild_id":"14","members":[`+members+`],"chunk_index":0,"chunk_count":1}}`)
	sendFrame(t, server, `{"op":0,"s":3,"t":"GUILD_MEMBERS_CHUNK","d":{"guild_id":"14","members":[`+members+`],"chunk_index":0,"chunk_count":1,"nonce":"n-mei"}}`)
	e := expectLive(t, l, "MEMBERS")
	if e.Nonce != "n-mei" || len(e.People) != 2 || e.People[0].Display() != "小美" || e.People[1].Username != "meimei" {
		t.Fatalf("wrong answer %+v", e.People)
	}
	// A question about a server that is no longer open is dropped.
	l.Search("15", "x", "n")
	server.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
	for {
		var frame gatewayFrame
		if server.ReadJSON(&frame) != nil {
			break
		}
		if frame.Op == 8 {
			t.Fatal("asked about a server that is not open")
		}
	}
}

// A post may carry a number as its nonce, or nothing that makes sense.
func TestLiveNonceShapes(t *testing.T) {
	for raw, want := range map[string]string{`"a"`: "a", `12`: "", `null`: "", `{"x":1}`: "", `"` + strings.Repeat("x", 200) + `"`: ""} {
		var d liveData
		if json.Unmarshal([]byte(`{"id":"21","channel_id":"55","nonce":`+raw+`}`), &d) != nil || d.ID != "21" || string(d.Nonce) != want || d.body == nil {
			t.Fatalf("nonce %.20s spoiled the event", raw)
		}
	}
}
