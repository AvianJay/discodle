package client

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func voiceLine(states []VoiceState) string {
	var out []string
	for _, s := range states {
		mark := ""
		if s.Silent() {
			mark = "*"
		}
		out = append(out, s.User.Display()+mark+"@"+s.Channel)
	}
	return strings.Join(out, " ")
}

func awaitVoices(t *testing.T, v *Voices, guild, want string) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(2 * time.Millisecond) {
		if voiceLine(v.In(guild)) == want {
			return
		}
	}
	t.Fatalf("in voice: %q, want %q", voiceLine(v.In(guild)), want)
}

func awaitSignal(t *testing.T, c <-chan VoiceSignal) VoiceSignal {
	t.Helper()
	select {
	case s := <-c:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("no signal for the call")
		return VoiceSignal{}
	}
}

const readyAs = `{"op":0,"s":1,"t":"READY","d":{"session_id":"loopback","user":{"id":"9"},"resume_gateway_url":"wss://gateway-us-east1-a.discord.gg"}}`

func TestVoiceSignals(t *testing.T) {
	c, server := loopbackGateway(t)
	l := openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return c, false, "" })
	defer l.Close()
	v := l.Voices()
	signals := make(chan VoiceSignal, 16)
	v.Follow(func(s VoiceSignal) { signals <- s })
	v.Join("14", "33", true, false) // before there is a connection
	sendFrame(t, server, testHello)
	expectOp(t, server, 2)
	sendFrame(t, server, readyAs)
	expectLive(t, l, "CONNECTED")
	if s := awaitSignal(t, signals); s.Online != "loopback" {
		t.Fatalf("%+v", s)
	}
	// Joining also subscribes, or nobody would tell who comes and goes.
	seen := map[int]string{}
	for len(seen) < 2 {
		var f gatewayFrame
		if server.ReadJSON(&f) != nil {
			t.Fatal("no request to join")
		}
		if f.Op != 1 {
			seen[f.Op] = string(f.D)
		} else {
			sendFrame(t, server, `{"op":11,"d":null}`)
		}
	}
	var join struct {
		Guild   *string `json:"guild_id"`
		Channel *string `json:"channel_id"`
		Mute    *bool   `json:"self_mute"`
		Deaf    *bool   `json:"self_deaf"`
		Video   *bool   `json:"self_video"`
	}
	if json.Unmarshal([]byte(seen[4]), &join) != nil || join.Guild == nil || *join.Guild != "14" || join.Channel == nil || *join.Channel != "33" ||
		join.Mute == nil || !*join.Mute || join.Deaf == nil || *join.Deaf || join.Video == nil || *join.Video || !strings.Contains(seen[37], `"14"`) {
		t.Fatalf("%v", seen)
	}
	sendFrame(t, server, `{"op":0,"s":2,"t":"VOICE_STATE_UPDATE","d":{"guild_id":"14","channel_id":"33","user_id":"9","session_id":"mine",
		"self_mute":true,"self_deaf":false,"mute":false,"deaf":false,"suppress":false,"member":{"nick":"紙","user":{"id":"9","username":"me"}}}}`)
	sendFrame(t, server, `{"op":0,"s":3,"t":"VOICE_SERVER_UPDATE","d":{"guild_id":"14","token":"ticket","endpoint":"a.discord.media:443"}}`)
	if s := awaitSignal(t, signals); s.State == nil || s.State.Channel != "33" || s.State.Session != "mine" || !s.State.Silent() || s.State.Deafened() {
		t.Fatalf("%+v", s)
	}
	if s := awaitSignal(t, signals); s.Server == nil || *s.Server != (VoiceServer{Guild: "14", Token: "ticket", Endpoint: "a.discord.media:443"}) {
		t.Fatalf("%+v", s)
	}
	awaitVoices(t, v, "14", "紙*@33")
	// A server that is being replaced has no address yet.
	sendFrame(t, server, `{"op":0,"s":4,"t":"VOICE_SERVER_UPDATE","d":{"guild_id":"14","token":"next","endpoint":null}}`)
	if s := awaitSignal(t, signals); s.Server == nil || s.Server.Endpoint != "" || s.Server.Token != "next" {
		t.Fatalf("%+v", s)
	}
	// The others only show on the board.
	sendFrame(t, server, `{"op":0,"s":5,"t":"VOICE_STATE_UPDATE","d":{"guild_id":"14","channel_id":"33","user_id":"10","session_id":"x","self_mute":false,"member":{"user":{"id":"10","username":"b","global_name":"Bo"}}}}`)
	awaitVoices(t, v, "14", "Bo@33 紙*@33")
	sendFrame(t, server, `{"op":0,"s":6,"t":"VOICE_STATE_UPDATE","d":{"guild_id":"14","channel_id":"34","user_id":"10","session_id":"x","self_mute":true}}`)
	awaitVoices(t, v, "14", "Bo*@34 紙*@33")
	sendFrame(t, server, `{"op":0,"s":7,"t":"VOICE_STATE_UPDATE","d":{"guild_id":"14","channel_id":null,"user_id":"10","session_id":"x","self_mute":false}}`)
	awaitVoices(t, v, "14", "紙*@33")
	// Leaving, as somebody else decided.
	sendFrame(t, server, `{"op":0,"s":8,"t":"VOICE_STATE_UPDATE","d":{"guild_id":"14","channel_id":null,"user_id":"9","session_id":"mine","self_mute":false}}`)
	if s := awaitSignal(t, signals); s.State == nil || s.State.Channel != "" || s.State.Guild != "14" {
		t.Fatalf("%+v", s)
	}
	// And by itself.
	v.Join("14", "", false, false)
	var leave map[string]any
	if json.Unmarshal(expectOp(t, server, 4), &leave) != nil || leave["channel_id"] != nil || leave["guild_id"] != "14" {
		t.Fatalf("%v", leave)
	}
	v.Join("14 ", "33", false, false)
	v.Join("14", "x", false, false)
	if len(v.granted()) != 0 {
		t.Fatal("a malformed channel was asked for")
	}
	server.Close()
	if s := awaitSignal(t, signals); !s.Offline {
		t.Fatalf("%+v", s)
	}
}

// Leaving a channel is often the last thing before the app is covered or closed,
// and then the account must not seem to stay.
func TestVoiceGoodbye(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1)) // like a Kindle
	// voiceState waits for this account to say where it wants to be.
	voiceState := func(server *websocket.Conn) string {
		_ = server.SetReadDeadline(time.Now().Add(5 * time.Second))
		for {
			var f gatewayFrame
			if server.ReadJSON(&f) != nil {
				return ""
			}
			if f.Op == 4 {
				return string(f.D)
			}
		}
	}
	lost := 0
	for range 40 {
		c, server := loopbackGateway(t)
		l := openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return c, false, "" })
		sendFrame(t, server, testHello)
		expectOp(t, server, 2)
		sendFrame(t, server, readyAs)
		expectLive(t, l, "CONNECTED")
		l.Voices().Join("14", "33", true, false)
		if d := voiceState(server); !strings.Contains(d, `"channel_id":"33"`) {
			t.Fatalf("%q", d)
		}
		l.Voices().Join("14", "", false, false)
		l.Close()
		select {
		case <-l.ended: // The program may end now.
		default:
			t.Fatal("did not wait until Discord was told")
		}
		if d := voiceState(server); d == "" {
			lost++
		} else if !strings.Contains(d, `"channel_id":null`) || !strings.Contains(d, `"guild_id":"14"`) {
			t.Fatalf("%q", d)
		}
		server.Close()
	}
	if lost > 0 {
		t.Errorf("%d of 40 times the account seemed to stay in the channel", lost)
	}
}

// What a dying connection did not send is said by the next one, unless Discord
// has forgotten the call along with the session.
func TestVoiceWishesSurvive(t *testing.T) {
	v := newVoices()
	v.Join("14", "33", true, false)
	v.Name("14", []string{"21"})
	l := &Live{voices: v}
	s := &liveSession{subscribed: map[string]bool{"14": true}}
	if l.grant(s, func(int, any) bool { return false }) {
		t.Fatal("nothing was sent")
	}
	v.Join("14", "33", false, false)
	var sent []string
	send := func(op int, data any) bool {
		b, _ := json.Marshal(data)
		sent = append(sent, fmt.Sprint(op, " ", string(b)))
		return true
	}
	if !l.grant(s, send) || len(sent) != 3 || !strings.Contains(sent[0], `"self_mute":true`) || !strings.HasPrefix(sent[1], "8 ") ||
		!strings.Contains(sent[2], `"self_mute":false`) {
		t.Fatalf("%q", sent)
	}
	v.Join("14", "33", true, false)
	v.Name("14", []string{"22"})
	v.renew()
	if sent = nil; !l.grant(s, send) || len(sent) != 1 || !strings.HasPrefix(sent[0], "8 ") {
		t.Fatalf("%q in a new session", sent)
	}
}

// supplement builds a READY_SUPPLEMENTAL of about this size.
func supplement(size int) string {
	var b strings.Builder
	b.WriteString(`{"t":"READY_SUPPLEMENTAL","s":2,"op":0,"d":{"merged_presences":{"friends":[{"voice_states":[{"user_id":"1"}]}]},"guilds":[`)
	b.WriteString(`{"voice_states":[{"channel_id":"33","user_id":"21","session_id":"a","self_mute":true,"self_deaf":true,"mute":false,"deaf":false,"suppress":false},`)
	b.WriteString(`{"channel_id":"34","user_id":"22","session_id":"b","self_mute":false,"extra":{"id":"77","voice_states":[1,[2]]}}],"id":"14","activity_instances":[{"id":"5"}]},`)
	b.WriteString(`{"id":"15","voice_states":[]},{"id":"16"},{"voice_states":null,"id":"17"},{},7,`)
	b.WriteString(`{"id":"18","voice_states":[{"channel_id":"40","user_id":"23"},{"user_id":"bad","channel_id":"40"},"junk",{"channel_id":"40","user_id":"24"}]}],"merged_members":[[`)
	for i := 0; b.Len() < size; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"user_id":"%d","nick":"\"voice_states\":[","roles":["%d"]}`, i+100, i)
	}
	b.WriteString(`]]}}`)
	return b.String()
}

func TestVoiceSnapshots(t *testing.T) {
	for _, size := range []int{0, 30 << 10, 37 << 10, 3 << 20} {
		c, server := loopbackGateway(t)
		l := openLive(t.Name(), nil, func(context.Context, string) (*websocket.Conn, bool, string) { return c, false, "" })
		sendFrame(t, server, testHello)
		expectOp(t, server, 2)
		sendFrame(t, server, readyAs)
		expectLive(t, l, "CONNECTED")
		if server.WriteMessage(websocket.BinaryMessage, compressedPacket(t, supplement(size), 0)) != nil {
			t.Fatal("could not send the snapshot")
		}
		v := l.Voices()
		for until := time.Now().Add(5 * time.Second); len(v.In("18")) == 0 && time.Now().Before(until); {
			time.Sleep(time.Millisecond)
		}
		var got []string
		for _, g := range []string{"14", "15", "16", "17", "18"} {
			for _, s := range v.In(g) {
				got = append(got, g+":"+s.User.ID+"@"+s.Channel)
			}
		}
		if want := []string{"14:21@33", "14:22@34", "18:23@40", "18:24@40"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%d bytes: %v", size, got)
		}
		// Names are asked for when they are needed.
		v.Name("14", []string{"21", "22"})
		var ask struct {
			Guild []string `json:"guild_id"`
			Users []string `json:"user_ids"`
			Nonce string
		}
		if json.Unmarshal(expectOp(t, server, 8), &ask) != nil || len(ask.Users) != 2 || ask.Guild[0] != "14" {
			t.Fatalf("%+v", ask)
		}
		sendFrame(t, server, `{"op":0,"s":3,"t":"GUILD_MEMBERS_CHUNK","d":{"guild_id":"14","nonce":"`+ask.Nonce+`","members":[
			{"nick":"Zoe","user":{"id":"21","username":"z"}},{"user":{"id":"22","username":"y","global_name":"Yu"}},{"user":{"id":"99","username":"q"}}]}}`)
		awaitVoices(t, v, "14", "Yu@34 Zoe*@33")
		// A passive update replaces the list of a server but keeps the names.
		sendFrame(t, server, `{"op":0,"s":4,"t":"PASSIVE_UPDATE_V1","d":{"guild_id":"14","channels":[{"id":"33"}],"voice_states":[
			{"channel_id":"35","user_id":"21","self_mute":false},{"channel_id":"35","user_id":"25"}],"members":[{"nick":"","user":{"id":"25","username":"al"}}]}}`)
		awaitVoices(t, v, "14", "al@35 Zoe@35")
		sendFrame(t, server, `{"op":0,"s":5,"t":"PASSIVE_UPDATE_V1","d":{"guild_id":"14","channels":[]}}`)
		awaitVoices(t, v, "14", "")
		sendFrame(t, server, `{"op":0,"s":6,"t":"GUILD_CREATE","d":{"id":"19","voice_states":[{"channel_id":"50","user_id":"31"}],"members":[{"user":{"id":"31","username":"new"}}]}}`)
		awaitVoices(t, v, "19", "new@50")
		sendFrame(t, server, `{"op":0,"s":7,"t":"GUILD_DELETE","d":{"id":"19"}}`)
		awaitVoices(t, v, "19", "")
		if v.total != len(v.In("18")) {
			t.Errorf("counted %d states", v.total)
		}
		l.Close()
	}
}

func TestVoiceLargeUpdates(t *testing.T) {
	// The same events beyond the size that is decoded in one go.
	filler := `"channels":[` + strings.Repeat(`{"id":"1","last_message_id":"2"},`, 2000) + `{}],`
	for _, tc := range []struct{ frame, guild string }{
		{`{"t":"PASSIVE_UPDATE_V1","s":4,"op":0,"d":{` + filler + `"voice_states":[{"channel_id":"35","user_id":"21"}],"guild_id":"14"}}`, "14"},
		{`{"t":"GUILD_CREATE","s":4,"op":0,"d":{"voice_states":[{"channel_id":"35","user_id":"21"}],` + filler + `"id":"14"}}`, "14"},
		// What it is about can come last.
		{`{"op":0,"d":{"voice_states":[{"channel_id":"35","user_id":"21"}],` + filler + `"guild_id":"14"},"s":4,"t":"PASSIVE_UPDATE_V1"}`, "14"},
		{`{"op":0,"d":{` + filler + `"id":"14","voice_states":[{"channel_id":"35","user_id":"21"}]},"s":4,"t":"GUILD_CREATE"}`, "14"},
		{`{"op":0,"d":{` + filler + `"guilds":[{"id":"13"},{"voice_states":[{"channel_id":"35","user_id":"21"}],"id":"14"}]},"s":4,"t":"READY_SUPPLEMENTAL"}`, "14"},
	} {
		f := liveFrame{Op: -1}
		if err := streamLiveJSON(strings.NewReader(tc.frame), &f); err != nil {
			t.Fatal(err)
		}
		l := &Live{events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1), voices: newVoices()}
		l.dispatch(f.T, f.D)
		if got := l.voices.In(tc.guild); len(got) != 1 || got[0].User.ID != "21" || got[0].Channel != "35" {
			t.Errorf("%s: %+v", f.T, got)
		}
	}
	// Broken in the middle of a state: refused as a whole.
	bad := strings.Replace(supplement(60<<10), `"user_id":"24"`, `"user_id" "24"`, 1)
	f := liveFrame{Op: -1}
	if err := streamLiveJSON(strings.NewReader(bad), &f); err == nil {
		t.Error("accepted a damaged frame")
	}
}

// Members with many roles make a long answer, and all of them have a name.
func TestLargeAnswers(t *testing.T) {
	answer := func(nonce string, people, roles int) string {
		var list []string
		for i := range people {
			list = append(list, fmt.Sprintf(`{"roles":[%s"1"],"nick":"N%d","user":{"username":"u","id":"%d"}}`, strings.Repeat(`"1000000000000000000",`, roles), i, 100+i))
		}
		return `"members":[` + strings.Join(list, ",") + `],"guild_id":"14","nonce":"` + nonce + `","chunk_index":0`
	}
	for _, roles := range []int{0, 12, 15, 40, 240} {
		data := answer(voiceNonce, 100, roles)
		for _, frame := range []string{`{"t":"GUILD_MEMBERS_CHUNK","s":4,"op":0,"d":{` + data + `}}`, `{"op":0,"d":{` + data + `},"s":4,"t":"GUILD_MEMBERS_CHUNK"}`} {
			f := liveFrame{Op: -1}
			if err := streamLiveJSON(strings.NewReader(frame), &f); err != nil {
				t.Fatal(err)
			}
			l := &Live{events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1), voices: newVoices()}
			for i := range 100 {
				l.voices.update(VoiceState{Guild: "14", Channel: "35", User: User{ID: fmt.Sprint(100 + i)}})
			}
			l.dispatch(f.T, f.D)
			for _, s := range l.voices.In("14") {
				if s.User.Display() == "" {
					t.Fatalf("%d bytes: nobody knows %s", len(frame), s.User.ID)
				}
			}
			if len(l.events) != 0 {
				t.Error("answers a question that nobody has asked")
			}
		}
	}
	// The same for a name in a post, which has another way to go.
	f := liveFrame{Op: -1}
	if err := streamLiveJSON(strings.NewReader(`{"t":"GUILD_MEMBERS_CHUNK","s":4,"op":0,"d":{`+answer("n-mei", 8, 249)+`}}`), &f); err != nil {
		t.Fatal(err)
	}
	l := &Live{events: make(chan LiveEvent, 8), changed: make(chan struct{}, 1), voices: newVoices()}
	l.dispatch(f.T, f.D)
	select {
	case e := <-l.events:
		if e.Kind != "MEMBERS" || e.Nonce != "n-mei" || len(e.People) != 8 || e.People[7].Display() != "N7" {
			t.Errorf("%+v", e)
		}
	default:
		t.Error("no answer")
	}
	// An endless answer costs no memory.
	f = liveFrame{Op: -1}
	if err := streamLiveJSON(strings.NewReader(`{"t":"GUILD_MEMBERS_CHUNK","s":4,"op":0,"d":{`+answer(voiceNonce, 5000, 1)+`}}`), &f); err != nil || len(f.D.people) != mostNames {
		t.Errorf("%v, %d people", err, len(f.D.people))
	}
}

func TestVoiceBoardIsBounded(t *testing.T) {
	v := newVoices()
	for i := range mostVoiceStates + 50 {
		v.update(VoiceState{Guild: "1", Channel: "2", User: User{ID: fmt.Sprint(i + 1)}})
	}
	if v.total != mostVoiceStates || len(v.In("1")) != mostVoiceStates {
		t.Errorf("%d states", v.total)
	}
	v.replace("1", nil)
	if v.total != 0 {
		t.Errorf("%d states left", v.total)
	}
	for range 40 {
		v.Join("1", "2", false, false)
	}
	v.Join("1", "", false, false)
	if w := v.granted(); len(w) != mostWishes || w[len(w)-1].channel != "" {
		t.Errorf("%d requests queued, the last one to %q", len(w), w[len(w)-1].channel)
	}
}

// The program waits a moment before it ends while Discord still thinks that
// this account is in a channel. A question about names does not change that.
func TestVoicesPart(t *testing.T) {
	v := newVoices()
	v.signal(VoiceSignal{Online: "main"})
	v.Join("20", "50", true, false)
	if v.leaving() {
		t.Error("leaves while it comes")
	}
	v.Join("20", "", false, false)
	v.Name("20", []string{"2"})
	if !v.leaving() {
		t.Error("forgot that it leaves")
	}
	v.Join("20", "51", true, false)
	if v.leaving() {
		t.Error("leaves although it goes somewhere else")
	}
}
