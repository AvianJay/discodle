package voice

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"

	"golang.org/x/crypto/chacha20poly1305"
)

// Every packet of sound is an RTP packet whose body is encrypted between this
// app and the voice server. The header stays readable, but is authenticated.

const (
	modeAES    = "aead_aes256_gcm_rtpsize"
	modeChaCha = "aead_xchacha20_poly1305_rtpsize"

	headerSize = 12
	opusType   = 0x78 // the payload type of Opus, when nothing else is agreed
	suffix     = 4    // bytes of the nonce that travel with a packet
	mostPacket = 1500
)

var errMode = errors.New("voice: no common encryption mode")

// pickMode returns the mode that Discord prefers and this app knows.
func pickMode(offered []string) (string, error) {
	for _, want := range [...]string{modeAES, modeChaCha} {
		for _, m := range offered {
			if m == want {
				return m, nil
			}
		}
	}
	return "", errMode
}

func newCipher(mode string, key []byte) (cipher.AEAD, error) {
	switch mode {
	case modeAES:
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(block)
	case modeChaCha:
		return chacha20poly1305.NewX(key)
	}
	return nil, errMode
}

// outgoing numbers and encrypts the packets of this app. The cipher must never
// see a nonce twice, so there is one of these for a key and it never goes back.
type outgoing struct {
	aead  cipher.AEAD
	nonce [chacha20poly1305.NonceSizeX]byte
	count uint32
	ssrc  uint32
	seq   uint16
	stamp uint32
}

// packet appends the encrypted packet for one coded frame to dst.
func (o *outgoing) packet(dst, frame []byte) []byte {
	start := len(dst)
	dst = append(dst, 0x80, opusType)
	dst = binary.BigEndian.AppendUint16(dst, o.seq)
	dst = binary.BigEndian.AppendUint32(dst, o.stamp)
	dst = binary.BigEndian.AppendUint32(dst, o.ssrc)
	o.count++
	binary.BigEndian.PutUint32(o.nonce[:], o.count)
	dst = o.aead.Seal(dst, o.nonce[:o.aead.NonceSize()], frame, dst[start:start+headerSize])
	return append(dst, o.nonce[:suffix]...)
}

type incoming struct {
	aead  cipher.AEAD
	nonce [chacha20poly1305.NonceSizeX]byte
}

type sound struct {
	ssrc  uint32
	seq   uint16
	frame []byte // empty in a packet that only tests how much gets through
}

// open decrypts a packet in place. It returns false for anything that is not
// sound, such as video or reports, and for a packet that somebody tampered with.
func (in *incoming) open(b []byte) (s sound, ok bool) {
	if len(b) < headerSize || b[0]>>6 != 2 || b[1]&0x7f != opusType {
		return s, false
	}
	open := headerSize + 4*int(b[0]&15) // with the contributing sources
	extended := b[0]&0x10 != 0
	if extended {
		open += 4
	}
	if len(b) < open+in.aead.Overhead()+suffix {
		return s, false
	}
	body := b[open : len(b)-suffix]
	copy(in.nonce[:suffix], b[len(b)-suffix:])
	plain, err := in.aead.Open(body[:0], in.nonce[:in.aead.NonceSize()], body, b[:open])
	if err != nil {
		return s, false
	}
	if extended {
		skip := 4 * int(binary.BigEndian.Uint16(b[open-2:]))
		if skip > len(plain) {
			return s, false
		}
		plain = plain[skip:]
	}
	if b[0]&0x20 != 0 && len(plain) > 0 {
		padding := int(plain[len(plain)-1])
		if padding == 0 || padding > len(plain) {
			return s, false
		}
		plain = plain[:len(plain)-padding]
	}
	return sound{binary.BigEndian.Uint32(b[8:]), binary.BigEndian.Uint16(b[2:]), plain}, true
}

const (
	discoverySize = 74
	pingSize      = 8
	pingAsk       = 0x1337cafe
	pingAnswer    = 0x1337f00d
)

// discovery asks the server from which address and port it sees this app.
func discovery(ssrc uint32) []byte {
	b := make([]byte, discoverySize)
	binary.BigEndian.PutUint16(b, 1)
	binary.BigEndian.PutUint16(b[2:], discoverySize-4)
	binary.BigEndian.PutUint32(b[4:], ssrc)
	return b
}

type place struct {
	address string
	port    uint16
}

func discovered(b []byte) (p place, ok bool) {
	if len(b) != discoverySize || binary.BigEndian.Uint16(b) != 2 {
		return p, false
	}
	text := b[8 : discoverySize-2]
	for i, c := range text {
		if c == 0 {
			text = text[:i]
			break
		}
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' || c == '.' || c == ':') {
			return p, false
		}
	}
	p = place{string(text), binary.BigEndian.Uint16(b[discoverySize-2:])}
	return p, p.address != "" && p.port != 0
}

func ping(n uint32) []byte {
	b := binary.BigEndian.AppendUint32(make([]byte, 0, pingSize), pingAsk)
	return binary.BigEndian.AppendUint32(b, n)
}

func pong(b []byte) (n uint32, ok bool) {
	if len(b) != pingSize || binary.BigEndian.Uint32(b) != pingAnswer {
		return 0, false
	}
	return binary.BigEndian.Uint32(b[4:]), true
}
