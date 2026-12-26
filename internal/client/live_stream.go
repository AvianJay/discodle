package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
)

const liveStartupLimit = 128 << 20

var errLiveInflatedLimit = errors.New("Gateway decoded limit")

// Keep using encoding/json for ordinary messages, including their exact rich
// message body. Only large frames need projection. Decoder.Decode(RawMessage)
// and Decoder.Token on giant strings both buffer the value being skipped.
func (d *liveDecoder) readJSON(r io.Reader, f *liveFrame) error {
	const window = 36 << 10
	if d.prefix == nil {
		d.prefix = make([]byte, 2048)
	}
	start := 0
	for {
		n, err := io.ReadFull(r, d.prefix[start:])
		switch err {
		case io.EOF, io.ErrUnexpectedEOF:
			next := liveFrame{Op: -1}
			if json.Unmarshal(d.prefix[:start+n], &next) != nil || next.Op < 0 {
				return errLiveFrame
			}
			*f = next
			return nil
		case nil:
		default:
			return err
		}
		if len(d.prefix) == window {
			break
		}
		// Grow once, never in proportion to a large READY.
		b := make([]byte, window)
		start = copy(b, d.prefix)
		d.prefix = b
	}
	// Refill the same buffer in place, including for decompressed data.
	// The type can legally follow d. Don't decide the ordinary frame limit
	// until we know the opcode and event type.
	s := liveScanner{r: r, buf: d.prefix, total: len(d.prefix), limit: liveStartupLimit, mark: -1}
	next := liveFrame{Op: -1}
	ok := s.fields(&next, false)
	s.space()
	if s.err != nil && s.err != io.EOF {
		return s.err
	}
	if !ok || next.Op < 0 || s.err != io.EOF || s.i != len(s.buf) {
		return errLiveFrame
	}
	if s.total > liveInflatedLimit && !startupFrame(&next) {
		return errLiveInflatedLimit
	}
	if next.T != "GUILD_MEMBERS_CHUNK" {
		next.D.Nonce = "" // The other answers are worth nothing without a body.
	}
	*f = next
	return nil
}

// may is true for an event of one of these types, and as long as the type is
// not known. The scanner sees everything only once.
func (f *liveFrame) may(types ...string) bool {
	return f.T == "" || slices.Contains(types, f.T)
}

func startupFrame(f *liveFrame) bool {
	return f.Op == 0 && (f.T == "READY" || f.T == "READY_SUPPLEMENTAL")
}

type liveScanner struct {
	r               io.Reader
	buf             []byte
	i, total, limit int
	err             error

	// Only a selected field spanning a buffer boundary needs a copy.
	mark, budget int
	parts        []byte
}

func (s *liveScanner) refill() bool {
	if s.err != nil {
		return false
	}
	if s.mark >= 0 {
		if len(s.parts)+len(s.buf)-s.mark > s.budget {
			s.mark, s.parts = -1, nil
		} else {
			s.parts = append(s.parts, s.buf[s.mark:]...)
			s.mark = 0
		}
	}
	for attempts := 0; attempts < 100; attempts++ {
		if s.total > s.limit {
			s.err = errLiveInflatedLimit
			return false
		}
		n, err := s.r.Read(s.buf[:min(cap(s.buf), s.limit-s.total+1)])
		s.total += n
		s.i, s.buf, s.err = 0, s.buf[:n], err
		if s.total > s.limit {
			s.err, s.buf = errLiveInflatedLimit, s.buf[:0]
			return false
		}
		if n != 0 || err != nil {
			return n != 0
		}
	}
	s.err = io.ErrNoProgress
	return false
}

// Zero is neither a valid JSON delimiter nor an unescaped string byte.
func (s *liveScanner) peek() byte {
	if s.i == len(s.buf) && !s.refill() {
		return 0
	}
	return s.buf[s.i]
}
func (s *liveScanner) eat(b byte) bool {
	if s.peek() != b {
		return false
	}
	s.i++
	return true
}
func (s *liveScanner) space() {
	for {
		switch s.peek() {
		case ' ', '\r', '\t', '\n':
			s.i++
		default:
			return
		}
	}
}

// Capture is used only at envelope and direct d member boundaries. Never
// search the raw bytes for field names: nested objects can have the same keys.
func (s *liveScanner) begin(max int) {
	s.mark, s.budget, s.parts = s.i, max, nil
}

func (s *liveScanner) end() []byte {
	start := s.mark
	s.mark = -1
	if start < 0 || len(s.parts)+s.i-start > s.budget {
		return nil
	}
	if len(s.parts) == 0 {
		return s.buf[start:s.i]
	}
	return append(s.parts, s.buf[start:s.i]...)
}

func (s *liveScanner) fields(f *liveFrame, data bool) bool {
	s.space()
	if !s.eat('{') {
		return false
	}
	s.space()
	if s.eat('}') {
		return true
	}
	seen := make(map[string]bool)
	// The four members of a settings row that is too large for the fast path.
	var guild, level, everyone, overrides []byte
	for {
		s.space()
		s.begin(256)
		if !s.quoted() {
			return false
		}
		var name string
		if raw := s.end(); raw != nil && json.Unmarshal(raw, &name) != nil {
			return false
		}
		s.space()
		if !s.eat(':') {
			return false
		}
		s.space()
		var dst any
		maxSize := 256
		if !data {
			switch name {
			case "op":
				dst = &f.Op
			case "s":
				dst = &f.S
			case "t":
				dst = &f.T
			case "d":
				dst = &f.D
			}
		} else {
			switch name {
			case "session_id":
				dst, maxSize = &f.D.Session, 8192
			case "resume_gateway_url":
				dst = &f.D.ResumeURL
			case "heartbeat_interval":
				dst = &f.D.Interval
			case "user":
				dst, maxSize = &f.D.User, 16<<10
			case "user_guild_settings":
				dst, maxSize = &f.D.Settings, 2<<20
			case "id":
				dst = &f.D.ID
			case "guild_id":
				dst = &f.D.Guild
			case "channel_id":
				dst = &f.D.Channel
			case "message_id":
				dst = &f.D.Message
			case "nonce":
				dst = &f.D.Nonce
			case "channel_overrides":
				dst, maxSize = &overrides, 512<<10
			case "message_notifications":
				dst = &level
			case "suppress_everyone":
				dst = &everyone
			}
		}
		if dst != nil {
			if seen[name] {
				return false
			}
			seen[name] = true
		}
		if !data && name == "d" && s.peek() == '{' {
			if !s.fields(f, true) {
				return false
			}
		} else if data && name == "guilds" && f.may("READY_SUPPLEMENTAL") {
			if !s.voiceGuilds(f) {
				return false
			}
		} else if data && name == "members" && f.may("GUILD_MEMBERS_CHUNK") {
			if !s.members(f) {
				return false
			}
		} else if data && name == "voice_states" && f.may("GUILD_CREATE", "PASSIVE_UPDATE_V1") {
			var g guildVoice
			if !s.voiceStates(&g) {
				return false
			}
			f.D.voices = append(f.D.voices, g)
		} else {
			if dst != nil {
				s.begin(maxSize)
			}
			if !s.skip(0) {
				return false
			}
			if dst != nil {
				raw := s.end()
				switch {
				case !data && name == "d":
					f.D.resumable = bytes.Equal(raw, []byte("true"))
				case data && name == "channel_overrides":
					overrides = append([]byte(nil), raw...)
				case data && name == "message_notifications":
					level = append([]byte(nil), raw...)
				case data && name == "suppress_everyone":
					everyone = append([]byte(nil), raw...)
				case data:
					if name == "guild_id" {
						guild = append([]byte(nil), raw...)
					}
					// Optional metadata with an unexpected shape must not
					// invalidate an otherwise usable session.
					if raw != nil {
						_ = json.Unmarshal(raw, dst)
					}
				default:
					if raw == nil || json.Unmarshal(raw, dst) != nil {
						return false
					}
					if (f.Op >= 0 && f.Op != 0) || (f.T != "" && f.T != "READY" && f.T != "READY_SUPPLEMENTAL") {
						s.limit = liveInflatedLimit
					}
				}
			}
		}
		s.space()
		if s.eat('}') {
			if data && len(overrides) > 0 && f.D.Session == "" {
				budget := maxQuietChannels
				if id, rule, favorites, ok := settingsParts(guild, level, everyone, overrides, &budget); ok {
					f.D.Settings = liveSettings{favorites: favorites, rules: map[string]*alertRule{id: rule}, partial: true}
				}
			}
			return true
		}
		if !s.eat(',') {
			return false
		}
	}
}

// Scan past a complete JSON value. No per-member allocations in ignored
// guilds, channels, presences, users or long strings. Limit parser stack use.
func (s *liveScanner) skip(depth int) bool {
	if depth > 96 {
		return false
	}
	switch c := s.peek(); c {
	case '{', '[':
		s.i++
		close := byte(']')
		if c == '{' {
			close = '}'
		}
		s.space()
		if s.eat(close) {
			return true
		}
		for {
			s.space()
			if c == '{' {
				if !s.quoted() {
					return false
				}
				s.space()
				if !s.eat(':') {
					return false
				}
				s.space()
			}
			if !s.skip(depth + 1) {
				return false
			}
			s.space()
			if s.eat(close) {
				return true
			}
			if !s.eat(',') {
				return false
			}
		}
	case '"':
		return s.quoted()
	case 't':
		return s.literal("true")
	case 'f':
		return s.literal("false")
	case 'n':
		return s.literal("null")
	default:
		s.eat('-')
		if !s.eat('0') && !s.digits() {
			return false
		}
		if s.eat('.') && !s.digits() {
			return false
		}
		if s.eat('e') || s.eat('E') {
			if !s.eat('-') {
				s.eat('+')
			}
			return s.digits()
		}
		return true
	}
}

func (s *liveScanner) literal(word string) bool {
	for i := range len(word) {
		if !s.eat(word[i]) {
			return false
		}
	}
	return true
}

func (s *liveScanner) digits() bool {
	anyDigit := false
	for {
		c := s.peek()
		if c < '0' || c > '9' {
			return anyDigit
		}
		anyDigit = true
		s.i++
	}
}

func (s *liveScanner) quoted() bool {
	if !s.eat('"') {
		return false
	}
	for {
		// Keep the common non-escape path in the current block.
		b, i := s.buf, s.i
		for i < len(b) && b[i] >= 0x20 && b[i] != '"' && b[i] != '\\' {
			i++
		}
		s.i = i
		if s.i == len(s.buf) {
			if !s.refill() {
				return false
			}
			continue
		}
		if s.eat('"') {
			return true
		}
		if !s.eat('\\') {
			return false
		}
		switch s.peek() {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			s.i++
		case 'u':
			s.i++
			for range 4 {
				c := s.peek()
				if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
					return false
				}
				s.i++
			}
		default:
			return false
		}
	}
}
