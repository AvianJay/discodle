// Package vault stores one encrypted JSON snapshot. The caller selects what is
// persisted; never include a login password, one-time code or vault passphrase.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"
)

// Format v1: magic/version || salt || random GCM nonce || ciphertext || tag.
// Authenticate the complete header as associated data. The KDF parameters are
// fixed by the version so a damaged file cannot request unbounded work.
const (
	magic      = "DSCDLV\x01"
	headerSize = len(magic) + 16
	iterations = 600_000
	maxSize    = 8 << 20 // bytes on disk, including all encryption overhead
)

var (
	errInvalid = errors.New("vault: incorrect passphrase or damaged file")
	errLarge   = errors.New("vault: snapshot exceeds 8 MiB")
	commitMu   sync.Mutex // serialize publication and deletion in this process
)

// Vault retains a derived cipher, not the passphrase. Drop it to lock the UI.
type Vault struct {
	path   string
	header [headerSize]byte
	aead   cipher.AEAD
}

// Exists reports whether the path is occupied. An inaccessible path is not
// considered safe to initialize.
func Exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}

func derive(path, passphrase string, header [headerSize]byte) (*Vault, error) {
	key, err := pbkdf2.Key(sha256.New, passphrase, header[len(magic):], iterations, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Vault{path: path, header: header, aead: aead}, nil
}

// Create initializes a new vault without replacing an existing file.
func Create(path, passphrase string, data any) (*Vault, error) {
	if !utf8.ValidString(passphrase) || utf8.RuneCountInString(passphrase) < 10 {
		return nil, errors.New("vault: passphrase needs at least 10 characters")
	}
	if Exists(path) {
		return nil, os.ErrExist
	}
	var header [headerSize]byte
	copy(header[:], magic)
	if _, err := rand.Read(header[len(magic):]); err != nil {
		return nil, err
	}
	v, err := derive(path, passphrase, header)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err := v.write(data, true); err != nil {
		return nil, err
	}
	return v, nil
}

// Open authenticates the snapshot before decoding into dst.
func Open(path, passphrase string, dst any) (*Vault, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxSize {
		return nil, errLarge
	}
	if !info.Mode().IsRegular() || info.Size() < int64(headerSize+28) {
		return nil, errInvalid
	}
	var header [headerSize]byte
	if _, err := io.ReadFull(f, header[:]); err != nil || string(header[:len(magic)]) != magic {
		return nil, errInvalid
	}
	body := make([]byte, int(info.Size())-headerSize)
	defer clear(body)
	if _, err := io.ReadFull(f, body); err != nil {
		return nil, errInvalid
	}
	v, err := derive(path, passphrase, header)
	if err != nil {
		return nil, err
	}
	plain, err := v.aead.Open(body[:0], nil, body, header[:])
	if err != nil {
		return nil, errInvalid
	}
	if err := json.Unmarshal(plain, dst); err != nil {
		return nil, errors.New("vault: incompatible snapshot")
	}
	return v, nil
}

// Save replaces this vault with a new authenticated snapshot and fresh nonce.
// It will not revive a deleted vault or replace one created under a new salt.
func (v *Vault) Save(data any) error {
	return v.write(data, false)
}

func (v *Vault) write(data any, create bool) error {
	plain, err := json.Marshal(data)
	if err != nil {
		return errors.New("vault: cannot encode snapshot")
	}
	if len(plain) > maxSize-headerSize-v.aead.Overhead() {
		clear(plain)
		return errLarge
	}
	body := v.aead.Seal(nil, nil, plain, v.header[:])
	clear(plain)

	commitMu.Lock()
	defer commitMu.Unlock()
	if !create {
		f, err := os.Open(v.path)
		if err != nil {
			return err
		}
		var old [headerSize]byte
		_, err = io.ReadFull(f, old[:])
		f.Close()
		if err != nil || old != v.header {
			return errors.New("vault: file changed; reopen before saving")
		}
	}

	dir := filepath.Dir(v.path)
	f, err := os.CreateTemp(dir, ".vault-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	// Only the public header and authenticated ciphertext reach disk.
	if _, err = f.Write(v.header[:]); err == nil {
		_, err = f.Write(body)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if create {
		err = installNew(tmp, v.path)
	} else {
		err = os.Rename(tmp, v.path)
	}
	if err == nil {
		syncDir(dir)
	}
	return err
}

// Some older Kindle kernels lack renameat2 and FAT does not support links.
// Reserve an empty destination exclusively before the atomic rename there.
func installFallback(tmp, path string) error {
	if err := os.Link(tmp, path); err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// Directory fsync is not supported by every Kindle filesystem.
func syncDir(path string) {
	if dir, err := os.Open(path); err == nil {
		dir.Sync()
		dir.Close()
	}
}

// Delete unlinks a vault. It cannot guarantee secure erasure on flash media.
func Delete(path string) error {
	commitMu.Lock()
	defer commitMu.Unlock()
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("vault: expected a regular file")
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}
