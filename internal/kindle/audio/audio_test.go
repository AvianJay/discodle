package audio

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPacer(t *testing.T) {
	t.Parallel()
	const packet = 7500 * time.Microsecond
	start := time.Unix(1000, 0)
	run := func(minutes int, drift float64, lost func(n int) bool, hiccup func(n int) int) (sent, made, most int, spent time.Duration) {
		p := pacer{packet: packet}
		waiting := 0
		for n := range minutes * 8000 {
			spent = time.Duration(float64(n) * float64(packet) * drift)
			if !lost(n) {
				waiting++
			}
			if hiccup(n) > 0 || waiting == 0 {
				continue
			}
			s, m := p.due(start.Add(spent), waiting)
			waiting, sent, made, most = 0, sent+s, made+m, max(most, s)
		}
		return sent, made, most, spent
	}
	never := func(int) bool { return false }
	smooth := func(int) int { return 0 }

	// A clock that is wrong by 100 ppm makes nothing up.
	for _, drift := range []float64{1, 1.0001, 0.9999} {
		if sent, made, most, _ := run(60, drift, never, smooth); made != 0 || most != 1 || sent != 60*8000 {
			t.Errorf("drift %v: sent %d, made up %d, at most %d at once", drift, sent, made, most)
		}
	}
	// One packet in sixteen is lost, as measured once.
	sent, made, most, _ := run(1, 1, func(n int) bool { return n%16 == 3 }, smooth)
	if made < 480 || made > 500 || sent < 7980 || sent > 8010 || most > 4 {
		t.Errorf("lossy: sent %d, made up %d, at most %d at once", sent, made, most)
	}
	// The processor was busy for 90 ms now and then. What waited in the
	// meantime comes at once, and nothing has to be made up for it.
	sent, made, most, _ = run(1, 1, never, func(n int) int {
		if n%400 < 12 {
			return 1
		}
		return 0
	})
	if made != 0 || most != 6 {
		t.Errorf("hiccup: sent %d, made up %d, at most %d at once", sent, made, most)
	}
	// Half a second without a radio must not end in a flood.
	p := pacer{packet: packet}
	p.due(start, 1)
	if n, _ := p.due(start.Add(500*time.Millisecond), 1); n != 6 {
		t.Errorf("%d packets after a break", n)
	}
	if n, made := p.due(start.Add(500*time.Millisecond+packet), 1); n != 1 || made != 0 {
		t.Errorf("%d packets, %d made up, after the flood", n, made)
	}
}

func TestBonds(t *testing.T) {
	t.Parallel()
	const devices = `<?xml version="1.0" encoding="utf-8" standalone="yes"?>
<broadcom><device index="1"><bd_addr>00:11:22:33:44:55</bd_addr><device_name>old</device_name>
<Link_key_present>1</Link_key_present><link_key>00:01:02:03:04:05:06:07:08:09:0a:0b:0c:0d:0e:0f</link_key><key_type>4</key_type></device>
<device index="2"><bd_addr>00:11:22:33:44:66</bd_addr><Link_key_present>0</Link_key_present><link_key>00</link_key></device>
<device index="3"><bd_addr>aa:bb:cc:dd:ee:ff</bd_addr><device_name>new</device_name><most_recent_used>1</most_recent_used>
<Link_key_present>1</Link_key_present><link_key>0f:0e:0d:0c:0b:0a:09:08:07:06:05:04:03:02:01:00</link_key><key_type>5</key_type></device></broadcom>`
	got := parseBonds([]byte(devices))
	if len(got) != 2 {
		t.Fatalf("%d bonds", len(got))
	}
	want := bond{addr: address{0xff, 0xee, 0xdd, 0xcc, 0xbb, 0xaa}, name: "new", kind: 5, recent: true}
	for i := range want.key {
		want.key[i] = byte(i)
	}
	if got[0] != want {
		t.Errorf("%+v", got[0])
	}
	if got[0].addr.printed() != [6]byte{0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff} || got[1].name != "old" || got[1].recent {
		t.Errorf("%+v", got)
	}
	for _, bad := range []string{"", "<device ", "<device ><bd_addr>zz</bd_addr>", "<device ><bd_addr>00:11:22:33:44:55</bd_addr><link_key>12</link_key>"} {
		if b := parseBonds([]byte(bad)); len(b) != 0 {
			t.Errorf("%q: %+v", bad, b)
		}
	}
	if a, ok := parseAdapter([]byte("<c><bd_addr>00:11:22:33:44:55</bd_addr></c>")); !ok || a != (address{0x55, 0x44, 0x33, 0x22, 0x11, 0}) {
		t.Errorf("%v %v", a, ok)
	}
	if _, ok := parseAdapter([]byte("<c><bd_addr>00:00:00:00:00:00</bd_addr></c>")); ok {
		t.Error("took an empty address")
	}
}

// talkTo plays a headset that sends each line and returns the answers.
func talkTo(g *gateway, sent *[]string, lines ...string) []string {
	*sent = nil
	for _, l := range lines {
		// Commands do not come in one piece.
		for _, c := range []byte(l + "\r") {
			if err := g.feed([]byte{c}); err != nil {
				panic(err)
			}
		}
	}
	return *sent
}

func TestHandsFree(t *testing.T) {
	t.Parallel()
	var sent []string
	record := func(s string) error { sent = append(sent, s); return nil }
	pressed := 0
	g := newGateway(true, record)
	g.button = func() { pressed++ }
	answers := talkTo(g, &sent, "AT+BRSF=671", "AT+BAC=1,2", "AT+CIND=?", "AT+CIND?")
	if len(answers) != 7 || answers[0] != "+BRSF: 512" || !strings.HasPrefix(answers[3], "+CIND: (\"service\"") || answers[5] != "+CIND: 1,0,0,0,5,0,5" {
		t.Errorf("%q", answers)
	}
	if g.ready {
		t.Error("ready too early")
	}
	if talkTo(g, &sent, "AT+CMER=3,0,0,1"); !g.ready || !g.negotiates() || g.prefer() != codecMSBC {
		t.Errorf("%+v", g)
	}
	sent = nil
	if err := g.propose(codecMSBC); err != nil || !reflect.DeepEqual(sent, []string{"+BCS: 2"}) || g.chosen != 0 {
		t.Errorf("%v %q", err, sent)
	}
	if talkTo(g, &sent, "AT+BCS=2"); g.chosen != codecMSBC {
		t.Errorf("chose %d", g.chosen)
	}
	if talkTo(g, &sent, "AT+VGS=9", "AT+VGM=15", "AT+VGM=99"); g.speaker != 9 || g.mic != 15 {
		t.Errorf("volumes %d %d", g.speaker, g.mic)
	}
	if got := talkTo(g, &sent, "ATD123;", "AT+BLDN", "AT+XAPL=1"); !reflect.DeepEqual(got, []string{"ERROR", "ERROR", "ERROR"}) {
		t.Errorf("%q", got)
	}
	if talkTo(g, &sent, "AT+CHUP", "ATA"); pressed != 2 {
		t.Errorf("pressed %d times", pressed)
	}
	if got := talkTo(g, &sent, strings.Repeat("A", 2000), "AT+CLCC"); len(got) != 3 || got[0] != "ERROR" {
		t.Errorf("%q", got)
	}

	// A headset without codec negotiation gets the old codec.
	g = newGateway(true, record)
	if got := talkTo(g, &sent, "AT+BRSF=31"); got[0] != "+BRSF: 0" || g.negotiates() || g.prefer() != codecCVSD {
		t.Errorf("%q %+v", got, g)
	}
	// One that can negotiate but only has the old codec, too.
	g = newGateway(true, record)
	if talkTo(g, &sent, "AT+BRSF=671", "AT+BAC=1"); !g.negotiates() || g.prefer() != codecCVSD {
		t.Errorf("%+v", g)
	}
}

func TestServiceDiscovery(t *testing.T) {
	t.Parallel()
	query := sdpQuery(7, uuidHandsFree, nil)
	if len(query) < 5 || query[0] != 0x06 || binary.BigEndian.Uint16(query[1:]) != 7 || int(binary.BigEndian.Uint16(query[3:])) != len(query)-5 {
		t.Fatalf("% x", query)
	}
	// One record: hands-free 1.8 on RFCOMM channel 4, with features.
	attribute := func(id uint16, value ...byte) []byte { return append([]byte{0x09, byte(id >> 8), byte(id)}, value...) }
	record := bytes.Join([][]byte{
		attribute(0x0001, 0x35, 0x06, 0x19, 0x11, 0x1e, 0x19, 0x12, 0x03),
		attribute(0x0004, 0x35, 0x0c, 0x35, 0x03, 0x19, 0x01, 0x00, 0x35, 0x05, 0x19, 0x00, 0x03, 0x08, 0x04),
		attribute(0x0009, 0x35, 0x08, 0x35, 0x06, 0x19, 0x11, 0x1e, 0x09, 0x01, 0x08),
		attribute(0x0311, 0x09, 0x00, 0x3f),
	}, nil)
	list := append([]byte{0x35, byte(len(record))}, record...)
	list = append([]byte{0x35, byte(len(list))}, list...)
	split := len(list) / 2
	answer := func(id uint16, part, cont []byte) []byte {
		b := binary.BigEndian.AppendUint16([]byte{0x07, byte(id >> 8), byte(id)}, uint16(2+len(part)+1+len(cont)))
		b = binary.BigEndian.AppendUint16(b, uint16(len(part)))
		b = append(append(b, part...), byte(len(cont)))
		return append(b, cont...)
	}
	part, cont, err := sdpAnswer(7, answer(7, list[:split], []byte{1, 2}))
	if err != nil || !bytes.Equal(cont, []byte{1, 2}) {
		t.Fatalf("% x %v", cont, err)
	}
	rest, cont, err := sdpAnswer(8, answer(8, list[split:], nil))
	if err != nil || len(cont) != 0 {
		t.Fatalf("% x %v", cont, err)
	}
	whole := append(append([]byte(nil), part...), rest...)
	if s, ok := findService(whole); !ok || s.channel != 4 || s.version != 0x0108 || s.features != 0x3f {
		t.Errorf("%+v %v", s, ok)
	}
	if _, ok := findService([]byte{0x35, 0x00}); ok {
		t.Error("found a service in nothing")
	}
	for _, empty := range [][]byte{nil, {0x35, 0x00}, {0x36, 0x00, 0x00}} {
		if anyRecord(empty) {
			t.Errorf("found a record in % x", empty)
		}
	}
	if !anyRecord(whole) || !anyRecord(whole[:len(whole)-1]) {
		t.Error("overlooked a record")
	}
	// Damaged answers must neither crash nor hang.
	for i := range whole {
		findService(whole[:i])
		broken := append([]byte(nil), whole...)
		broken[i] ^= 0xff
		findService(broken)
	}
	for _, bad := range [][]byte{nil, {7}, answer(9, list, nil), answer(7, list, nil)[:9], {0x01, 0, 7, 0, 2, 0, 3}} {
		if _, _, err := sdpAnswer(7, bad); err == nil {
			t.Errorf("took % x", bad)
		}
	}
}
