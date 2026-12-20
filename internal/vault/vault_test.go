package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPhrase = "fictional phrase for tests"

func readSnapshot(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "sample")
	type snapshot struct {
		Fixture string
		Text    string
		Minutes int
	}
	want := snapshot{"dummy-fixture-alphabet", "午安，閱讀愉快 📚", 5}
	if Exists(path) {
		t.Fatal("unexpected file")
	}
	v, err := Create(path, testPhrase, want)
	if err != nil || !Exists(path) {
		t.Fatalf("create: %v", err)
	}
	first := readSnapshot(t, path)
	for _, text := range []string{testPhrase, want.Fixture, want.Text, "Minutes"} {
		if bytes.Contains(first, []byte(text)) {
			t.Fatal("plaintext in snapshot")
		}
	}
	if err := v.Save(want); err != nil {
		t.Fatal(err)
	}
	second := readSnapshot(t, path)
	if !bytes.Equal(first[:headerSize], second[:headerSize]) || bytes.Equal(first, second) {
		t.Fatal("expected same header and new nonce")
	}
	var got snapshot
	v, err = Open(path, testPhrase, &got)
	if err != nil || got != want {
		t.Fatalf("open: %v", err)
	}
	want.Minutes = 15
	if err := v.Save(want); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, testPhrase, &got); err != nil || got != want {
		t.Fatalf("reopen: %v", err)
	}
	if _, err := Create(path, testPhrase, nil); !errors.Is(err, os.ErrExist) {
		t.Fatal("duplicate creation must fail")
	}
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(files) != 1 {
		t.Fatal("unexpected leftover files")
	}
	if err := Delete(path); err != nil || Exists(path) {
		t.Fatalf("delete: %v", err)
	}
	if err := v.Save(want); err == nil || Exists(path) {
		t.Fatal("deleted file was resurrected")
	}
	if err := Delete(path); err != nil {
		t.Fatal(err)
	}
}

func TestAuthentication(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample")
	if _, err := Create(path, testPhrase, "sample data"); err != nil {
		t.Fatal(err)
	}
	original := readSnapshot(t, path)
	checkRejected := func(phrase string) {
		t.Helper()
		got := "unchanged"
		if _, err := Open(path, phrase, &got); !errors.Is(err, errInvalid) || got != "unchanged" {
			t.Fatal("invalid snapshot accepted or destination modified")
		}
	}
	checkRejected("another fictional phrase")
	for _, i := range []int{0, len(magic), headerSize, len(original) - 1} {
		modified := bytes.Clone(original)
		modified[i] ^= 1
		if err := os.WriteFile(path, modified, 0600); err != nil {
			t.Fatal(err)
		}
		checkRejected(testPhrase)
	}
	if err := os.Truncate(path, int64(headerSize)); err != nil {
		t.Fatal(err)
	}
	checkRejected(testPhrase)
}

func TestBounds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample")
	if _, err := Create(path, strings.Repeat("字", 9), nil); err == nil || Exists(path) {
		t.Fatal("accepted fewer than ten characters")
	}
	v, err := Create(path, strings.Repeat("字", 10), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Two bytes for JSON quotes. The cap includes the authenticated envelope.
	limit := maxSize - headerSize - v.aead.Overhead() - 2
	if err := v.Save(strings.Repeat("x", limit)); err != nil {
		t.Fatal(err)
	}
	first := readSnapshot(t, path)
	if len(first) != maxSize {
		t.Fatal("wrong on-disk size")
	}
	if err := v.Save(strings.Repeat("x", limit+1)); !errors.Is(err, errLarge) {
		t.Fatal("oversized write not rejected")
	}
	if err := v.Save(make(chan int)); err == nil {
		t.Fatal("invalid JSON value accepted")
	}
	if !bytes.Equal(first, readSnapshot(t, path)) {
		t.Fatal("failed write damaged the previous snapshot")
	}
	if err := os.Truncate(path, maxSize+1); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, testPhrase, new(string)); !errors.Is(err, errLarge) {
		t.Fatal("oversized input not rejected")
	}
}
