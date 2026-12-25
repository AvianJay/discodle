package audio

import (
	"fmt"
	"strconv"
	"strings"
)

// gateway is the phone's side of the Hands-Free Profile 1.7: the headset
// sends AT commands and this answers them. It is pure protocol, without a
// socket. A voice channel is presented as one call in progress, because many
// headsets keep their microphone off without one.
type gateway struct {
	send func(string) error // one result code, without line ends
	// wideband is whether this side can code mSBC.
	wideband bool

	features int    // of the headset
	codecs   []int  // it can decode; nil before AT+BAC
	ready    bool   // the service level connection is up
	chosen   int    // codec the headset confirmed: 1 CVSD, 2 mSBC
	speaker  int    // headset volume 0–15, -1 unknown
	mic      int    // microphone gain 0–15, -1 unknown
	button   func() // the headset's hook button
	line     []byte
}

const (
	codecCVSD = 1
	codecMSBC = 2

	hfCodecNegotiation = 1 << 7
	hfThreeWay         = 1 << 1
	agCodecNegotiation = 1 << 9
)

func newGateway(wideband bool, send func(string) error) *gateway {
	return &gateway{send: send, wideband: wideband, speaker: -1, mic: -1}
}

// feed takes bytes as they arrive and answers every complete command.
func (g *gateway) feed(b []byte) error {
	for _, c := range b {
		switch {
		case c == '\r' || c == '\n':
			if len(g.line) == 0 {
				continue
			}
			cmd := string(g.line)
			g.line = g.line[:0]
			if err := g.command(cmd); err != nil {
				return err
			}
		case len(g.line) < 512:
			g.line = append(g.line, c)
		}
	}
	return nil
}

func (g *gateway) reply(lines ...string) error {
	for _, l := range append(lines, "OK") {
		if err := g.send(l); err != nil {
			return err
		}
	}
	return nil
}

func (g *gateway) command(cmd string) error {
	name, value, _ := strings.Cut(strings.ToUpper(strings.TrimSpace(cmd)), "=")
	switch name {
	case "AT+BRSF":
		g.features, _ = strconv.Atoi(value)
		own := 0
		if g.wideband && g.features&hfCodecNegotiation != 0 {
			own |= agCodecNegotiation
		}
		return g.reply("+BRSF: " + strconv.Itoa(own))
	case "AT+BAC":
		g.codecs = nil
		for _, c := range strings.Split(value, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(c)); err == nil && len(g.codecs) < 8 {
				g.codecs = append(g.codecs, n)
			}
		}
		return g.reply()
	case "AT+CIND":
		if value == "?" {
			return g.reply(`+CIND: ("service",(0,1)),("call",(0,1)),("callsetup",(0-3)),("callheld",(0-2)),("signal",(0-5)),("roam",(0,1)),("battchg",(0-5))`)
		}
		return g.command("AT+CIND?")
	case "AT+CIND?":
		return g.reply("+CIND: 1,0,0,0,5,0,5")
	case "AT+CMER":
		err := g.reply()
		g.ready = true
		return err
	case "AT+CHLD":
		return g.reply("+CHLD: 0")
	case "AT+CLCC":
		return g.reply("+CLCC: 1,0,0,0,0")
	case "AT+BCS":
		n, _ := strconv.Atoi(value)
		g.chosen = n
		return g.reply()
	case "AT+VGS":
		g.speaker = level(value, g.speaker)
		return g.reply()
	case "AT+VGM":
		g.mic = level(value, g.mic)
		return g.reply()
	case "AT+CKPD": // the only command of the older Headset Profile
		if err := g.reply(); err != nil {
			return err
		}
		g.press()
		return nil
	case "AT+CHUP", "ATA":
		if err := g.reply(); err != nil {
			return err
		}
		g.press()
		return nil
	case "AT+COPS?":
		return g.reply("+COPS: 0,0,\"Discodle\"")
	case "AT+CLIP", "AT+CCWA", "AT+CMEE", "AT+NREC", "AT+BIA", "AT+COPS", "AT+CNUM", "AT+BIEV":
		return g.reply()
	}
	return g.send("ERROR") // e.g. voice dialling, redial, vendor extensions
}

func (g *gateway) press() {
	if g.button != nil {
		g.button()
	}
}

func level(value string, old int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n >= 0 && n <= 15 {
		return n
	}
	return old
}

// negotiates is true when a codec has to be agreed on before audio starts.
func (g *gateway) negotiates() bool {
	return g.wideband && g.features&hfCodecNegotiation != 0 && g.codecs != nil
}

// prefer returns the codec to propose.
func (g *gateway) prefer() int {
	if g.negotiates() {
		for _, c := range g.codecs {
			if c == codecMSBC {
				return codecMSBC
			}
		}
	}
	return codecCVSD
}

// callActive tells the headset that a call began or ended.
func (g *gateway) callActive(on bool) error {
	n := 0
	if on {
		n = 1
	}
	return g.send(fmt.Sprintf("+CIEV: 2,%d", n))
}

func (g *gateway) propose(codec int) error {
	g.chosen = 0
	return g.send("+BCS: " + strconv.Itoa(codec))
}
