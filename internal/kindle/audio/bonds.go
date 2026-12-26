package audio

import (
	"encoding/hex"
	"errors"
	"slices"
	"strings"
)

// The firmware's Bluetooth service (btfd, btd and Broadcom's bsa_server)
// keeps its own address and the headsets it is paired with in two small XML
// files. They are read, never written: a call reuses the existing pairing, so
// the headset needs no second one and still knows the Kindle afterwards.

// address is a Bluetooth device address in wire order, last printed byte first.
type address [6]byte

func parseAddress(s string) (a address, ok bool) {
	b, err := hex.DecodeString(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
	if err != nil || len(b) != 6 {
		return a, false
	}
	for i := range a {
		a[i] = b[5-i]
	}
	return a, a != address{}
}

// printed returns the order in which an address is written. x/sys turns the
// address of an L2CAP socket around, but not that of an RFCOMM socket.
func (a address) printed() (out [6]byte) {
	for i := range a {
		out[i] = a[5-i]
	}
	return out
}

// bond is one paired headset.
type bond struct {
	addr   address
	name   string
	key    [16]byte // wire order
	kind   uint8    // link key type
	recent bool
}

// field returns the text of the first <name>…</name> in a fragment. The files
// are written by a fixed template, without escapes or nesting.
func field(xml, name string) string {
	_, rest, ok := strings.Cut(xml, "<"+name+">")
	if !ok {
		return ""
	}
	value, _, ok := strings.Cut(rest, "</"+name+">")
	if !ok {
		return ""
	}
	return strings.TrimSpace(value)
}

// favour orders the headsets by who is to be used first. If the first one is
// connected already, it is most likely on somebody's ears, and only stands
// back behind one that was asked for just now.
func favour(bonds []bond, choice address, only, connected bool) []bond {
	at := slices.IndexFunc(bonds, func(b bond) bool { return b.addr == choice })
	if at < 0 {
		return bonds
	}
	if only {
		return bonds[at : at+1]
	}
	out, place := slices.Delete(slices.Clone(bonds), at, at+1), 0
	if connected && at > 0 {
		place = 1
	}
	return slices.Insert(out, place, bonds[at])
}

var errNoHeadset = errors.New("audio: no paired headset")

func parseAdapter(config []byte) (address, bool) {
	return parseAddress(field(string(config), "bd_addr"))
}

func parseBonds(devices []byte) []bond {
	var out []bond
	for _, part := range strings.Split(string(devices), "<device ")[1:] {
		addr, ok := parseAddress(field(part, "bd_addr"))
		if !ok || field(part, "Link_key_present") == "0" {
			continue
		}
		raw, err := hex.DecodeString(strings.ReplaceAll(field(part, "link_key"), ":", ""))
		if err != nil || len(raw) != 16 {
			continue
		}
		b := bond{addr: addr, name: field(part, "device_name"), recent: field(part, "most_recent_used") == "1"}
		for i := range b.key { // Broadcom's stack stores it the other way round
			b.key[i] = raw[15-i]
		}
		for _, c := range field(part, "key_type") {
			if c >= '0' && c <= '9' {
				b.kind = b.kind*10 + uint8(c-'0')
			}
		}
		if b.recent {
			out = append([]bond{b}, out...)
		} else {
			out = append(out, b)
		}
		if len(out) == 16 {
			break
		}
	}
	return out
}
