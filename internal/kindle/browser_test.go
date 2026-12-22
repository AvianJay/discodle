package kindle

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAddress(t *testing.T) {
	const prefix = "app://com.lab126.browser?url="
	for link, want := range map[string]string{
		"https://example.org/garden":               "https://example.org/garden",
		"http://example.org":                       "http://example.org",
		"https://example.org/a?b=1&c=2#top":        "https://example.org/a?b=1&c=2#top",
		"https://example.org/?x=1&url=https://b.c": "https://example.org/?x=1&url=https://b.c",
		"https://example.org/p%20q?r=%26":          "https://example.org/p%20q?r=%26",
		"https://example.org/a b?c=d e":            "https://example.org/a%20b?c=d%20e",
		"https://例え.jp/路徑":                         "https://%E4%BE%8B%E3%81%88.jp/%E8%B7%AF%E5%BE%91",
	} {
		got, err := Address(link)
		if err != nil || got != prefix+want {
			t.Errorf("%q => %q, %v", link, got, err)
		}
	}
	for _, link := range []string{
		"", "example.org", "//example.org/", "ftp://example.org/", "file:///etc/passwd",
		"javascript:alert(1)", "app://com.lab126.store", "https://", "https:///path",
		"https://user:secret@example.org/", "https://example.org/\nnext",
		"https://example.org/" + strings.Repeat("a", maxAddress),
	} {
		if got, err := Address(link); !errors.Is(err, ErrAddress) || got != "" {
			t.Errorf("%q accepted as %q", link, got)
		}
	}
}

// device stands in for the LIPC tools and the Awesome window.
type device struct {
	sync.Mutex
	active   string
	onStart  string // application in front once the manager is asked
	startErr error
	log      []string
	hideErr  error
}

func (d *device) note(s string) {
	d.Lock()
	d.log = append(d.log, s)
	d.Unlock()
}

func (d *device) history() string {
	d.Lock()
	defer d.Unlock()
	return strings.Join(d.log, " ")
}

func (d *device) set(app string) {
	d.Lock()
	d.active = app
	d.Unlock()
}

func (d *device) browser() *Browser {
	return &Browser{
		Hide:   func() error { d.note("hide"); return d.hideErr },
		Show:   func() error { d.note("show"); return nil },
		start:  300 * time.Millisecond,
		settle: 5 * time.Millisecond,
		idle:   10 * time.Millisecond,
		run: func(ctx context.Context, name string, args ...string) (string, error) {
			d.Lock()
			defer d.Unlock()
			switch name {
			case setProp:
				d.log = append(d.log, "start:"+strings.Join(args, ","))
				if d.startErr != nil {
					return "", d.startErr
				}
				if d.onStart != "" {
					d.active = d.onStart
				}
				return "", nil
			case getProp:
				return d.active + "\n", nil
			case waitEvent:
				return "", errors.New("exit status 255")
			}
			return "", errors.New("unexpected tool " + name)
		},
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
	}
}

func TestOpenAndReturn(t *testing.T) {
	const home = "com.lab126.KPPMainApp"
	d := &device{active: home, onStart: browser}
	b := d.browser()
	if err := b.Open("https://example.org/a?b=1&c=2"); err != nil {
		t.Fatal(err)
	}
	// The window must be out of the way before the manager is asked.
	want := "hide start:" + manager + ",start,app://" + browser + "?url=https://example.org/a?b=1&c=2"
	if got := d.history(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if err := b.Open("https://example.org/again"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second session: %v", err)
	}
	time.Sleep(40 * time.Millisecond)
	if got := d.history(); got != want {
		t.Fatalf("returned while the browser was in front: %q", got)
	}
	d.set(home)
	eventually(t, "window restored", func() bool { return d.history() == want+" show" })
	eventually(t, "session released", func() bool { return !b.busy.Load() })
	if err := b.Open("https://example.org/again"); err != nil {
		t.Fatalf("reopen: %v", err)
	}
}

func TestOpenFailures(t *testing.T) {
	const home = "com.lab126.KPPMainApp"
	t.Run("address", func(t *testing.T) {
		d := &device{active: home}
		if err := d.browser().Open("file:///mnt/us/discodle/reading.v1"); !errors.Is(err, ErrAddress) || d.history() != "" {
			t.Fatalf("%v after %q", err, d.history())
		}
	})
	t.Run("window", func(t *testing.T) {
		d := &device{active: home, hideErr: errors.New("x11")}
		b := d.browser()
		if err := b.Open("https://example.org/"); err == nil || d.history() != "hide" || b.busy.Load() {
			t.Fatalf("%v after %q", err, d.history())
		}
	})
	t.Run("manager", func(t *testing.T) {
		d := &device{active: home, startErr: errors.New("exit status 1")}
		b := d.browser()
		err := b.Open("https://example.org/")
		if !errors.Is(err, ErrStart) || !strings.HasSuffix(d.history(), " show") || b.busy.Load() {
			t.Fatalf("%v after %q", err, d.history())
		}
	})
	t.Run("never in front", func(t *testing.T) {
		d := &device{active: home}
		b := d.browser()
		began := time.Now()
		err := b.Open("https://example.org/")
		if !errors.Is(err, ErrStart) || !strings.HasSuffix(d.history(), " show") || b.busy.Load() {
			t.Fatalf("%v after %q", err, d.history())
		}
		if spent := time.Since(began); spent < b.start || spent > 3*time.Second {
			t.Fatalf("gave up after %v", spent)
		}
	})
}

// A burst of manager events must lead to another look soon after, not to a
// full idle wait, and a failing wait tool must not spin.
func TestWaitPacing(t *testing.T) {
	var calls int
	b := &Browser{run: func(context.Context, string, ...string) (string, error) {
		calls++
		if calls == 1 {
			return "", nil
		}
		return "", errors.New("missing")
	}}
	if !b.wait(time.Second) {
		t.Fatal("event not reported")
	}
	began := time.Now()
	if b.wait(60 * time.Millisecond) {
		t.Fatal("failure reported as an event")
	}
	if spent := time.Since(began); spent < 50*time.Millisecond {
		t.Fatalf("failing tool returned after %v", spent)
	}
}
