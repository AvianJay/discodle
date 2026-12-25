package voice

import (
	"bytes"
	"crypto/cipher"
	"sync"
	"time"

	"github.com/thomas-vilte/dave-go/frame"
	"github.com/thomas-vilte/dave-go/mediakeys"
)

// What is said in a call is encrypted once more inside of the packets, with
// keys that only the people in the channel have (DAVE). How they agree on these
// keys is in circle.go. This is what speaking and listening need of it.

const keepKeys = 10 * time.Second // of a past epoch, for sound that is still on its way

// keyring has the keys of everybody for the time between two changes of the
// group, and for the times right before and after that.
type keyring struct {
	mu      sync.Mutex
	epochs  []*epoch  // the newest first
	mouth   *mouth    // nil while nobody could decrypt what this account says
	speaks  uint64    // the number of the epoch that it speaks in
	plain   bool      // there is no encryption between the members
	lax     time.Time // until then sound without it is accepted as well
	company bool      // somebody else is in the channel
}

// epoch is the time between two changes of the group.
type epoch struct {
	number uint64
	voices map[string]*secret // by user
	until  time.Time          // when to forget it; zero while it is needed
}

// secret is what somebody's voice is decrypted with in one epoch.
type secret struct {
	ratchet *mediakeys.KeyRatchet
	count   *mediakeys.NonceExpander
	heard   window
}

// mouth encrypts what this account says in one epoch.
type mouth struct {
	ratchet    *mediakeys.KeyRatchet
	count      uint64 // of the frames, so that no two are encrypted alike
	generation uint32
	cipher     cipher.AEAD
}

// learn adds the keys of the next epoch. The others may use them at any time.
func (k *keyring) learn(e *epoch) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.epochs = append([]*epoch{e}, k.epochs...)
}

// begin makes this account speak with the keys of an epoch that was learned.
// Everything older is over.
func (k *keyring) begin(e *epoch, self string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.retire(e)
	if k.plain {
		k.plain, k.lax = false, time.Now().Add(keepKeys)
	}
	k.mouth, k.speaks = &mouth{ratchet: e.voices[self].ratchet}, e.number
}

// expose is for a call without encryption between its members, and for one that
// loses it because somebody came who cannot do it.
func (k *keyring) expose() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.retire(nil)
	k.plain, k.mouth = true, nil
}

// retire lets every epoch before this one end soon.
func (k *keyring) retire(e *epoch) {
	older := e == nil
	for _, o := range k.epochs {
		if older && o.until.IsZero() {
			o.until = time.Now().Add(keepKeys)
		}
		older = older || o == e
	}
}

// relax accepts sound without encryption for a moment.
func (k *keyring) relax() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.lax = time.Now().Add(keepKeys)
}

// hush is for when the group goes on without this account.
func (k *keyring) hush() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.mouth = nil
}

// meet notes whether anybody is there who could be heard.
func (k *keyring) meet(others bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.company = others
}

// state tells whether only the members can hear and say something, and whether
// they are there, but the keys to hear them are not.
func (k *keyring) state() (private, locked bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return !k.plain && k.mouth != nil && !time.Now().Before(k.lax), !k.plain && k.mouth == nil && k.company
}

// seal encrypts a frame of this account into dst and returns its length, or 0
// if it must not be sent now.
func (k *keyring) seal(dst, b []byte) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.plain {
		return copy(dst, b)
	}
	m := k.mouth
	if m == nil {
		return 0
	}
	m.count++
	if g := uint32(m.count >> 24); m.cipher == nil || g != m.generation {
		key, err := m.ratchet.GetKey(g)
		if err != nil {
			return 0
		}
		if m.cipher, err = frame.NewGCM8(key); err != nil {
			return 0
		}
		m.ratchet.Commit(g)
		m.generation = g
	}
	n, err := frame.EncryptWithCipherInto(dst, frame.EncryptWithCipherParams{Plaintext: b, Cipher: m.cipher, TruncatedNonce: uint32(m.count)})
	if err != nil {
		return 0
	}
	return n
}

// open decrypts a frame of a user into dst and returns its length, or 0 if it
// must not be heard.
func (k *keyring) open(user string, dst, b []byte) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	parsed, err := frame.Parse(b)
	if err != nil {
		// Not encrypted. The server may put in silence, but nothing else.
		if k.plain || now.Before(k.lax) || bytes.Equal(b, silence) {
			return copy(dst, b)
		}
		return 0
	}
	for i := 0; i < len(k.epochs); i++ {
		e := k.epochs[i]
		if !e.until.IsZero() && now.After(e.until) {
			k.epochs = k.epochs[:i] // All that follow are older.
			break
		}
		s := e.voices[user]
		if s == nil {
			continue
		}
		// Nothing changes before the frame has proved to be genuine.
		count := s.count.ExpandTentative(parsed.TruncatedNonce)
		generation := uint32(count >> 24)
		key, err := s.ratchet.GetKey(generation)
		if err != nil {
			continue
		}
		plain, _, err := frame.Decrypt(frame.DecryptParams{Ciphertext: b, Key: key})
		if err != nil {
			continue
		}
		if !s.heard.add(count) {
			return 0
		}
		s.count.Commit(count)
		s.ratchet.Commit(generation)
		return copy(dst, plain)
	}
	return 0
}

// window remembers which of the latest numbers were used. A frame that comes a
// second time is a copy that somebody made.
type window struct {
	top  uint64
	used [16]uint64 // a bit for each of the last 1024
	any  bool
}

func (w *window) add(n uint64) bool {
	const size = 64 * uint64(len(w.used))
	at, bit := n%size/64, uint64(1)<<(n%64)
	switch {
	case !w.any || n > w.top && n-w.top >= size:
		w.used = [len(w.used)]uint64{}
	case n > w.top:
		for i := w.top + 1; i <= n; i++ {
			w.used[i%size/64] &^= 1 << (i % 64)
		}
	case w.top-n >= size || w.used[at]&bit != 0:
		return false
	}
	w.any, w.top = true, max(w.top, n)
	w.used[at] |= bit
	return true
}
