package voice

import (
	"bufio"
	"encoding/hex"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestInterop lets Discodle talk to discord.js, whose voice package shares no
// code with this one: it is written in JavaScript, with OpenMLS in Rust for the
// end-to-end encryption. Both meet on the server of these tests. It needs Node
// 22 and the name of a folder in which this was run:
//
//	npm install @discordjs/voice @noble/ciphers@1
//	DISCODLE_INTEROP=<folder> go test -run TestInterop -v ./internal/voice
func TestInterop(t *testing.T) {
	if os.Getenv("DISCODLE_INTEROP") == "" {
		t.Skip("needs Node and @discordjs/voice")
	}
	t.Run("Discodle first", func(t *testing.T) {
		s := newServer(t, 1)
		s.modes = []string{modeAES, modeChaCha}
		a := s.join(t, "1001")
		b := s.invite(t, "1002", "1001", "1003")
		private(t, 1, a)
		a.tells(t, b, "hello from Discodle")
		b.tells(t, s, "hello from discord.js", a)
		// Another one joins, and the keys change during the call.
		c := s.join(t, "1003")
		private(t, 2, a, c)
		c.tells(t, b, "I am the third")
		c.say(t, s, "between two of us", a)
		b.tells(t, s, "welcome", a, c)
		a.tells(t, b, "still here")
		// And leaves.
		c.Close()
		s.leave("1003")
		private(t, 3, a)
		a.tells(t, b, "alone again")
		b.tells(t, s, "yes we are", a)
		s.kept(t)
	})
	// On a Kindle the others will usually be the first to change the group.
	t.Run("discord.js first and faster", func(t *testing.T) {
		s := newServer(t, 1)
		s.modes, s.slow = []string{modeChaCha}, "1001"
		b := s.invite(t, "1002", "1001")
		a := s.join(t, "1001")
		private(t, 1, a)
		b.tells(t, s, "I was here first", a)
		a.tells(t, b, "so you were")
		d := s.invite(t, "1004", "1001")
		private(t, 2, a)
		a.tells(t, b, "two of your kind")
		a.tells(t, d, "welcome to you too")
		d.tells(t, s, "thank you", a)
		// The gateway is lost and comes back in the middle of the call.
		s.drop("1001", 0)
		eventually(t, "it notices", func() bool { return a.Info().State == Interrupted })
		eventually(t, "it is back", func() bool { return a.Info().State == Connected })
		a.tells(t, b, "back again")
		b.tells(t, s, "were you away", a)
		s.kept(t)
	})
	// Two come in the same moment, and either side makes the keys for all four.
	for name, slow := range map[string]string{"Discodle lets two in": "1002", "discord.js lets two in": "1001"} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, 1)
			s.modes = []string{modeAES}
			a := s.join(t, "1001")
			b := s.invite(t, "1002", "1001", "1003")
			private(t, 1, a)
			s.with(func() { s.gather, s.slow = true, slow })
			c := s.enter(t, "1003")
			d := s.invite(t, "1004", "1001", "1003")
			eventually(t, "two want in", s.is(func() bool { return len(s.proposed) == 2 }))
			s.with(s.spread)
			private(t, 2, a, c)
			c.tells(t, b, "here we are")
			c.tells(t, d, "all at once")
			b.tells(t, s, "welcome", a, c)
			d.tells(t, s, "thank you", a, c)
			s.kept(t)
		})
	}
	t.Run("without DAVE", func(t *testing.T) {
		s := newServer(t, 0)
		s.modes = []string{modeAES}
		a := s.join(t, "1001")
		b := s.invite(t, "1002", "1001")
		a.tells(t, b, "on a stage")
		b.tells(t, s, "me too", a)
	})
}

// kept checks that everybody followed and that the server learned nothing.
func (s *server) kept(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.invalidated != 0 {
		t.Errorf("%d commits were refused", s.invalidated)
	}
	for _, body := range s.relayed {
		for _, word := range []string{"hello", "third", "between", "welcome", "still", "alone", "were", "first", "thank", "back"} {
			if strings.Contains(string(body), word) {
				t.Fatalf("the server can read %q", word)
			}
		}
	}
}

// guest is a member of the call that runs discord.js.
type guest struct {
	user  string
	stdin io.Writer
	mu    sync.Mutex
	lines []string
}

func (g *guest) count(line string) (n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, l := range g.lines {
		if l == line {
			n++
		}
	}
	return n
}

func (s *server) invite(t *testing.T, user string, peers ...string) *guest {
	t.Helper()
	// discord.js always asks for TLS.
	web := httptest.NewTLSServer(http.HandlerFunc(s.accept))
	t.Cleanup(func() { web.CloseClientConnections(); web.Close() })
	folder := t.TempDir()
	ca, script := filepath.Join(folder, "ca.pem"), filepath.Join(folder, "guest.js")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(guestScript), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", append([]string{script, web.Listener.Addr().String(), user}, peers...)...)
	cmd.Env = append(os.Environ(), "NODE_EXTRA_CA_CERTS="+ca, "NODE_PATH="+filepath.Join(os.Getenv("DISCODLE_INTEROP"), "node_modules"))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	g := &guest{user: user, stdin: in}
	read := make(chan struct{})
	go func() {
		defer close(read)
		for lines := bufio.NewScanner(out); lines.Scan(); {
			g.mu.Lock()
			g.lines = append(g.lines, lines.Text())
			g.mu.Unlock()
			if !strings.HasPrefix(lines.Text(), "heard ") {
				t.Log(user, lines.Text())
			}
		}
	}()
	t.Cleanup(func() { in.Close(); _ = cmd.Process.Kill(); <-read; _ = cmd.Wait() })
	eventually(t, user+" connects", func() bool { return g.count("state ready") > 0 })
	return g
}

// tells speaks until discord.js hands out the same bytes.
func (m *member) tells(t *testing.T, to *guest, text string) {
	t.Helper()
	frame := append([]byte{0xf8}, text...)
	eventually(t, to.user+" hears "+m.user+": "+text, func() bool {
		m.Send(frame)
		time.Sleep(20 * time.Millisecond)
		return to.count("heard "+m.user+" "+hex.EncodeToString(frame)) >= 10
	})
	m.Pause()
}

// tells has discord.js play one second of the same frame.
func (g *guest) tells(t *testing.T, s *server, text string, to ...*member) {
	t.Helper()
	const frames = 50
	_, _ = io.WriteString(g.stdin, text+"\n")
	id := s.ssrcOf(g.user)
	for _, m := range to {
		eventually(t, m.user+" hears "+g.user+": "+text, func() bool { return m.heard(id, "\xf8"+text) == frames })
		eventually(t, m.user+" notices the end", func() bool { return m.heard(id, string(silence)) > 0 && len(m.Speaking()) == 0 })
	}
}

const guestScript = `
const { joinVoiceChannel, createAudioPlayer, createAudioResource, StreamType, EndBehaviorType } = require('@discordjs/voice');
const { Readable } = require('node:stream');
const [endpoint, user, ...peers] = process.argv.slice(2);
const say = (...words) => process.stdout.write(words.join(' ') + '\n');
const guildId = '555', channelId = '987654321';
const connection = joinVoiceChannel({
  guildId, channelId, selfDeaf: false, selfMute: false, debug: true,
  adapterCreator: (gate) => ({
    sendPayload() {
      setImmediate(() => {
        gate.onVoiceStateUpdate({ guild_id: guildId, channel_id: channelId, user_id: user, session_id: 'session-' + user });
        gate.onVoiceServerUpdate({ guild_id: guildId, token: 'token-' + user, endpoint });
      });
      return true;
    },
    destroy() {},
  }),
});
connection.on('stateChange', (_, now) => say('state', now.status));
connection.on('debug', (text) => { if (text.includes('[DAVE]')) say(text.split('\n')[0]); });
connection.on('error', (e) => say('error', e.message));
for (const peer of peers) {
  const ear = connection.receiver.subscribe(peer, { end: { behavior: EndBehaviorType.Manual } });
  ear.on('data', (packet) => say('heard', peer, packet.toString('hex')));
  ear.on('error', (e) => say('error', e.message));
}
const player = createAudioPlayer();
player.on('error', (e) => say('error', e.message));
connection.subscribe(player);
require('node:readline').createInterface({ input: process.stdin }).on('line', (text) => {
  const frame = Buffer.concat([Buffer.from([0xf8]), Buffer.from(text)]);
  player.play(createAudioResource(Readable.from(Array(50).fill(frame)), { inputType: StreamType.Opus }));
}).on('close', () => process.exit(0));
`
