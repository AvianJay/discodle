package audio

import (
	"bytes"
	"encoding/hex"
	"errors"
	"net"
	"reflect"
	"slices"
	"testing"
	"time"
)

// phones play a pair of headphones that answers commands from a list.
type phones struct {
	t     *testing.T
	conn  net.Conn
	asked chan string // every command, without its header
	says  map[byte]func(data []byte) []string
	heard chan string // answers to what they ask themselves
}

func newPhones(t *testing.T, says map[byte]func([]byte) []string) (*tune, *phones) {
	near, far := net.Pipe()
	p := &phones{t: t, conn: far, asked: make(chan string, 64), heard: make(chan string, 64), says: map[byte]func([]byte) []string{
		// One end is busy, one is for video, one takes AAC, and one SBC.
		avDiscover:     func([]byte) []string { return []string{"2 01 0608 0418 0800 0c08 1008"} },
		avCapabilities: capabilities,
		avConfigure:    func([]byte) []string { return []string{"2 03"} },
		avOpen:         func([]byte) []string { return []string{"2 06"} },
		avStart:        func([]byte) []string { return []string{"2 07"} },
		avSuspend:      func([]byte) []string { return []string{"2 09"} },
		avClose:        func([]byte) []string { return []string{"2 08"} },
	}}
	for signal, say := range says {
		p.says[signal] = say
	}
	go p.run()
	s := newTune(near)
	s.limit = 2 * time.Second
	t.Cleanup(func() { s.close(); far.Close() })
	return s, p
}

func capabilities(end []byte) []string {
	if end[0] == 0x0c { // AAC
		return []string{"2 02 0100 0708 0002 80018c840000"}
	}
	return []string{"2 02 0100 0402 0200 0706 0000 ffff 0235"}
}

// run answers with "<kind of message> <signal> <data>", all in hexadecimal.
// Several answers are pieces of one.
func (p *phones) run() {
	b := make([]byte, 1000)
	for {
		n, err := p.conn.Read(b)
		if err != nil {
			close(p.asked)
			return
		}
		label, kind, signal, data := b[0]>>4, b[0]&15, b[1], append([]byte(nil), b[2:n]...)
		if kind != avCommand {
			p.heard <- hex.EncodeToString(b[:n])
			continue
		}
		p.asked <- hex.EncodeToString(b[1:n])
		say := p.says[signal]
		if say == nil {
			continue
		}
		for _, text := range say(data) {
			head := label << 4
			raw, err := hex.DecodeString("0" + string(bytes.ReplaceAll([]byte(text), []byte(" "), nil)))
			if err != nil {
				panic(text)
			}
			raw[0] |= head
			if _, err := p.conn.Write(raw); err != nil {
				return
			}
		}
	}
}

func (p *phones) commands() (out []string) {
	for {
		select {
		case c := <-p.asked:
			out = append(out, c)
		default:
			return out
		}
	}
}

func TestMusicSetUp(t *testing.T) {
	t.Parallel()
	s, p := newPhones(t, nil)
	if err := s.configure(); err != nil {
		t.Fatal(err)
	}
	if s.pool != highPool || s.ready() || s.lost() {
		t.Errorf("pool %d, ready %v, lost %v", s.pool, s.ready(), s.lost())
	}
	for range 2 {
		if err := s.start(); err != nil || !s.ready() {
			t.Fatalf("start: %v", err)
		}
		if err := s.start(); err != nil { // does not ask twice
			t.Fatal(err)
		}
		if err := s.suspend(); err != nil || s.ready() {
			t.Fatalf("suspend: %v", err)
		}
		if err := s.suspend(); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"01", "020c", "0210", "03" + "1004" + "0100" + "0706" + "0000" + "1115" + "0233", "0610", "0710", "0910", "0710", "0910"}
	if got := p.commands(); !reflect.DeepEqual(got, want) {
		t.Errorf("asked %q\nwant  %q", got, want)
	}
	// The end is announced, but only once.
	_ = s.start()
	s.finish()
	s.finish()
	if got := p.commands(); !reflect.DeepEqual(got, []string{"0710", "0810"}) || s.ready() || !s.lost() {
		t.Errorf("asked %q", got)
	}
	s.close()
	<-s.gone
	s.finish()
	if !s.lost() {
		t.Error("not lost")
	}
	if err := s.start(); err == nil {
		t.Error("started without a connection")
	}
}

func TestMusicRefusals(t *testing.T) {
	t.Parallel()
	always := func(answers ...string) func([]byte) []string { return func([]byte) []string { return answers } }
	for name, tc := range map[string]struct {
		says map[byte]func([]byte) []string
		want error
		pool int
	}{
		"in pieces":          {map[byte]func([]byte) []string{avCapabilities: always("6 03 02 0100 0402", "a 0200 0706", "e 0000 ffff 0223")}, nil, 0x23},
		"pieces of another":  {map[byte]func([]byte) []string{avCapabilities: always("a 0200", "6 02 02 0100", "2 02 0706 0000 ffff 0223", "e 0706")}, nil, 0x23},
		"no sound at all":    {map[byte]func([]byte) []string{avDiscover: always("2 01 0418")}, errNoMusic, 0},
		"cannot list":        {map[byte]func([]byte) []string{avDiscover: always("3 01 19")}, errRefusal, 0},
		"no SBC":             {map[byte]func([]byte) []string{avCapabilities: always("2 02 0100 0708 0002 80018c840000")}, errNoMusic, 0},
		"hides what it can":  {map[byte]func([]byte) []string{avCapabilities: always("3 02 12")}, errNoMusic, 0},
		"no joint stereo":    {map[byte]func([]byte) []string{avCapabilities: always("2 02 0706 0000 feff 0235")}, errNoMusic, 0},
		"too coarse":         {map[byte]func([]byte) []string{avCapabilities: always("2 02 0706 0000 ffff 020a")}, errNoMusic, 0},
		"damaged":            {map[byte]func([]byte) []string{avCapabilities: always("2 02 0100 07ff 0000")}, errNoMusic, 0},
		"wants another":      {map[byte]func([]byte) []string{avConfigure: always("3 03 07 29")}, errRefusal, 0},
		"does not open":      {map[byte]func([]byte) []string{avOpen: always("3 06 31")}, errRefusal, 0},
		"does not know that": {map[byte]func([]byte) []string{avOpen: always("1 06")}, errRefusal, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, _ := newPhones(t, tc.says)
			err := s.configure()
			if tc.want == nil && err != nil || !errors.Is(err, tc.want) || tc.want == nil && s.pool != tc.pool {
				t.Errorf("%v, pool %d", err, s.pool)
			}
		})
	}
	s, _ := newPhones(t, map[byte]func([]byte) []string{avDiscover: always()})
	s.limit = 50 * time.Millisecond
	if err := s.configure(); !errors.Is(err, errSilence) {
		t.Errorf("%v", err)
	}
	s, _ = newPhones(t, map[byte]func([]byte) []string{avStart: always("3 07 1031")})
	if err := s.configure(); err != nil {
		t.Fatal(err)
	}
	if err := s.start(); !errors.Is(err, errRefusal) || s.ready() || s.lost() {
		t.Errorf("%v, ready %v, lost %v", err, s.ready(), s.lost())
	}
}

// Headphones have a will of their own. They pause, go on and leave.
func TestMusicCommandsFromHeadphones(t *testing.T) {
	t.Parallel()
	s, p := newPhones(t, nil)
	tell := func(text, want string) {
		t.Helper()
		raw, _ := hex.DecodeString(text)
		if _, err := p.conn.Write(raw); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-p.heard:
			if got != want {
				t.Errorf("%s: %s, want %s", text, got, want)
			}
		case <-time.After(time.Second):
			t.Errorf("%s: no answer", text)
		}
	}
	tell("3001", "32010400")
	tell("400204", "42020100070600001115"+"0233")
	tell("500c08", "530c12")
	tell("600304080100", "63030013")
	tell("700404", "730431")
	tell("800704", "83070431")
	if err := s.configure(); err != nil {
		t.Fatal(err)
	}
	if err := s.start(); err != nil {
		t.Fatal(err)
	}
	tell("3001", "32010600")
	tell("700404", "72040100070600001115"+"0233")
	tell("900d0405dc", "920d")
	tell("a00904", "a209")
	if s.ready() || s.lost() {
		t.Error("goes on after a pause")
	}
	tell("b00704", "b207")
	if !s.ready() {
		t.Error("does not go on")
	}
	// They are asked to go on, but not when nobody wants to play any more.
	p.commands()
	tell("a00904", "a209")
	s.insist()
	if got := p.commands(); !s.ready() || !reflect.DeepEqual(got, []string{"0710"}) {
		t.Errorf("asked %q, ready %v", got, s.ready())
	}
	tell("a00904", "a209")
	if err := s.suspend(); err != nil {
		t.Fatal(err)
	}
	s.insist()
	if got := p.commands(); s.ready() || got != nil {
		t.Errorf("asked %q, ready %v", got, s.ready())
	}
	tell("c02f", "c12f")
	tell("d00804", "d208")
	if s.ready() || !s.lost() {
		t.Error("does not notice the end")
	}
	tell("e00704", "e3070431")
	// Nonsense is ignored, and not answered.
	for _, text := range []string{"", "00", "05", "0401", "08", "0c", "0a07", "1207"} {
		raw, _ := hex.DecodeString(text)
		if out := s.take(raw); out != nil {
			t.Errorf("%q: % x", text, out)
		}
	}
}

func TestMusicPacket(t *testing.T) {
	t.Parallel()
	if got := hex.EncodeToString(musicPacket(make([]byte, 3), 0x0102, 0x03040506, 5)); got != "80600102030405060000000105" {
		t.Error(got)
	}
	for _, tc := range [][3]int{{672, 115, 5}, {895, 115, 7}, {1021, 115, 8}, {4000, 115, 15}, {100, 115, 0}} {
		if got := framesIn(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%d frames in %d bytes", got, tc[0])
		}
	}
	// Every offer that can be read must lead to a setting that is part of it.
	for i := range 1 << 16 {
		offer := sbcRange{byte(i), byte(i >> 8), byte(i % 60), byte(i % 97)}
		if c, ok := offer.agree(); ok && (c.layout&^offer.layout != 0 || c.blocks&^offer.blocks != 0 || c.most > offer.most || c.least < offer.least || c.most < fairPool) {
			t.Fatalf("%+v became %+v", offer, c)
		}
	}
	if !slices.Equal(sbcOffer(ownRange), []byte{1, 0, 7, 6, 0, 0, 0x11, 0x15, 2, 51}) {
		t.Errorf("% x", sbcOffer(ownRange))
	}
}
