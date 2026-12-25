package audio

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The request for full speed must be repeated, since it ends by itself, and
// must stop with the call.
func TestHurryUp(t *testing.T) {
	file := filepath.Join(t.TempDir(), "override")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	asked := func() bool {
		b, err := os.ReadFile(file)
		return err == nil && string(b) == "5"
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { hurryUp(ctx, file, time.Millisecond); close(done) }()
	for range 3 {
		for until := time.Now().Add(5 * time.Second); !asked(); time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				t.Fatal("full speed was not asked for again")
			}
		}
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it goes on after the call")
	}
}

// The file comes and goes with the firmware's Bluetooth service, and other
// Kindles have none. It must be found later, and never made here.
func TestHurryUpLater(t *testing.T) {
	file := filepath.Join(t.TempDir(), "override")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go hurryUp(ctx, file, time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("a file was made")
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if b, _ := os.ReadFile(file); string(b) == "5" {
			return
		}
		if time.Now().After(until) {
			t.Fatal("the file was not noticed")
		}
	}
}
