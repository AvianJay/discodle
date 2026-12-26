package audio

import (
	"encoding/binary"
	"errors"
)

// A minimal Service Discovery Protocol client: enough to ask a headset whether
// it plays music, and on which RFCOMM channel it offers hands-free or headset
// audio.

const (
	uuidHeadset   = 0x1108 // HSP, the side with the ears
	uuidSink      = 0x110b // A2DP, the same
	uuidHandsFree = 0x111e // HFP, the same
	uuidRFCOMM    = 0x0003
)

var errSDP = errors.New("audio: unexpected service record")

// sdpQuery asks for every attribute of the records that carry one service
// class. cont is the continuation state of the previous answer.
func sdpQuery(id uint16, uuid uint16, cont []byte) []byte {
	body := []byte{0x35, 3, 0x19, byte(uuid >> 8), byte(uuid), // search pattern
		0x02, 0x00, // at most 512 bytes at a time
		0x35, 5, 0x0a, 0, 0, 0xff, 0xff, // attributes 0x0000–0xffff
		byte(len(cont))}
	body = append(body, cont...)
	out := []byte{0x06, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(out[1:], id)
	binary.BigEndian.PutUint16(out[3:], uint16(len(body)))
	return append(out, body...)
}

// sdpAnswer splits one response into its share of the records and the
// continuation state, empty after the last part.
func sdpAnswer(id uint16, b []byte) (part, cont []byte, err error) {
	if len(b) < 7 || b[0] != 0x07 || binary.BigEndian.Uint16(b[1:]) != id || int(binary.BigEndian.Uint16(b[3:])) != len(b)-5 {
		return nil, nil, errSDP
	}
	n := int(binary.BigEndian.Uint16(b[5:]))
	if len(b) < 7+n+1 {
		return nil, nil, errSDP
	}
	part, rest := b[7:7+n], b[7+n:]
	if int(rest[0]) != len(rest)-1 || rest[0] > 16 {
		return nil, nil, errSDP
	}
	return part, rest[1:], nil
}

// element is one SDP data element. Sequences keep their members, everything
// else its raw value.
type element struct {
	kind  uint8 // 1 unsigned, 3 UUID, 6 sequence, 7 alternative, others
	value []byte
	list  []element
}

func (e element) uint() uint64 {
	var n uint64
	if len(e.value) > 8 {
		return 0
	}
	for _, b := range e.value {
		n = n<<8 | uint64(b)
	}
	return n
}

// uuid returns the short form, also of a full 128-bit UUID with the base.
func (e element) uuid() uint32 {
	if e.kind != 3 {
		return 0
	}
	if len(e.value) == 16 {
		return binary.BigEndian.Uint32(e.value)
	}
	return uint32(e.uint())
}

func parseElements(b []byte, depth int) ([]element, error) {
	var out []element
	for len(b) > 0 {
		if depth > 8 {
			return nil, errSDP
		}
		head := b[0]
		kind, size, n := head>>3, 0, 1
		switch s := head & 7; {
		case kind == 0:
		case s <= 4:
			size = 1 << s
		default:
			width := 1 << (s - 5)
			if len(b) < 1+width {
				return nil, errSDP
			}
			for _, c := range b[1 : 1+width] {
				size = size<<8 | int(c)
			}
			n += width
		}
		if size < 0 || size > len(b)-n {
			return nil, errSDP
		}
		e := element{kind: kind, value: b[n : n+size]}
		if kind == 6 || kind == 7 {
			var err error
			if e.list, err = parseElements(e.value, depth+1); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
		b = b[n+size:]
	}
	return out, nil
}

// anyRecord is true if an answer holds a record, even one that cannot be read.
func anyRecord(records []byte) bool {
	outer, err := parseElements(records, 0)
	return err != nil || len(outer) == 1 && len(outer[0].value) > 0
}

// service is what a record says about one way to reach the headset.
type service struct {
	channel  uint8 // RFCOMM
	version  uint16
	features uint16
}

// findService reads the records of an answer and returns the first one with
// an RFCOMM channel.
func findService(records []byte) (service, bool) {
	outer, err := parseElements(records, 0)
	if err != nil || len(outer) != 1 {
		return service{}, false
	}
	for _, record := range outer[0].list {
		var s service
		for i := 0; i+1 < len(record.list); i += 2 {
			value := record.list[i+1]
			switch record.list[i].uint() {
			case 0x0004: // protocol descriptor list
				for _, layer := range value.list {
					if len(layer.list) >= 2 && layer.list[0].uuid() == uuidRFCOMM {
						s.channel = uint8(layer.list[1].uint())
					}
				}
			case 0x0009: // profile descriptor list
				if len(value.list) > 0 && len(value.list[0].list) >= 2 {
					s.version = uint16(value.list[0].list[1].uint())
				}
			case 0x0311:
				s.features = uint16(value.uint())
			}
		}
		if s.channel >= 1 && s.channel <= 30 {
			return s, true
		}
	}
	return service{}, false
}
