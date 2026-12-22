// Package kindle hands the screen to the stock browser and takes it back. It
// runs the firmware's own LIPC tools; it never starts Chromium directly, stops
// the framework or registers Discodle with the application manager.
package kindle

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	manager    = "com.lab126.appmgrd"
	browser    = "com.lab126.browser"
	setProp    = "/usr/bin/lipc-set-prop"
	getProp    = "/usr/bin/lipc-get-prop"
	waitEvent  = "/usr/bin/lipc-wait-event"
	maxAddress = 2000
)

var (
	ErrAddress = errors.New("kindle: unsupported address")
	ErrBusy    = errors.New("kindle: browser already open")
	ErrStart   = errors.New("kindle: browser did not start")
)

// Browser opens links in the Kindle's Chromium browser.
//
// The application manager only raises registered applications and Discodle
// is not one, so its window would stay above the browser. Hide therefore
// unmaps it first. The window manager then falls back to the application
// below, exactly as if the browser had been started from Home, which is what
// puts the browser's own address bar and close button on screen. Show maps
// the window again once another application replaces the browser.
type Browser struct {
	Hide, Show func() error

	busy atomic.Bool
	run  func(ctx context.Context, name string, args ...string) (string, error)
	// Zero selects the defaults below. Tests shorten them.
	start, settle, idle time.Duration
}

const (
	startLimit = 30 * time.Second // a cold start took four seconds on a PW4
	settleStep = time.Second      // re-check soon after a manager event
	idleStep   = 20 * time.Second // otherwise only catch a missed event
)

// Supported is true on firmware that ships the Chromium browser (5.16.4+).
// The older WebKit browser takes different launch parameters.
func Supported() bool {
	for _, tool := range []string{setProp, getProp, "/usr/bin/browser"} {
		if !regular(tool) {
			return false
		}
	}
	for _, payload := range []string{
		"/usr/bin/chromium/bin/kindle_browser",
		"/chroot/usr/bin/chromium/bin/kindle_browser",
		"/usr/bin/chromium/kindle_browser",
		"/usr/bin/chromium.sqsh",
	} {
		if regular(payload) {
			return true
		}
	}
	return false
}

func regular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Address returns the manager URI for an http(s) link. The browser loads
// everything after "url=" verbatim, including "&" and any later "url=", so a
// link cannot add a parameter of its own or redirect the request.
func Address(link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", ErrAddress
	}
	s := strings.ReplaceAll(u.String(), " ", "%20")
	if len(s) > maxAddress {
		return "", ErrAddress
	}
	return "app://" + browser + "?url=" + s, nil
}

// Open returns once the browser is in front, or with the window restored if
// it never appeared. Afterwards the window comes back by itself when the user
// leaves the browser. Safe to call from a worker goroutine.
func (b *Browser) Open(link string) error {
	target, err := Address(link)
	if err != nil {
		return err
	}
	if !b.busy.CompareAndSwap(false, true) {
		return ErrBusy
	}
	if err := b.Hide(); err != nil {
		b.busy.Store(false)
		return err
	}
	restore := func() {
		b.busy.Store(false)
		_ = b.Show()
	}
	if _, err := b.command(5*time.Second, setProp, manager, "start", target); err != nil {
		restore()
		return ErrStart
	}
	settle := pick(b.settle, settleStep)
	deadline := time.Now().Add(pick(b.start, startLimit))
	for !b.front() {
		if !time.Now().Before(deadline) {
			restore()
			return ErrStart
		}
		b.wait(settle)
	}
	go func() {
		defer restore()
		// A transition is a burst of events. Look again shortly after each
		// one, in case the last of them arrived between a check and a wait.
		idle := pick(b.idle, idleStep)
		step := idle
		for b.front() {
			if b.wait(step) {
				step = settle
			} else {
				step = idle
			}
		}
	}()
	return nil
}

// Active reports whether the window is currently handed over to the browser.
func (b *Browser) Active() bool { return b.busy.Load() }

func pick(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

func (b *Browser) front() bool {
	app, err := b.command(5*time.Second, getProp, manager, "activeApp")
	return err == nil && strings.TrimSpace(app) == browser
}

// wait blocks until the manager reports a state change, and returns false
// after d without one. Nothing polls while a page is being read.
func (b *Browser) wait(d time.Duration) bool {
	began := time.Now()
	seconds := max(1, int(d/time.Second))
	_, err := b.command(d+3*time.Second, waitEvent, "-s", strconv.Itoa(seconds), manager, "appStateChange")
	if err == nil {
		return true
	}
	// Timed out. A missing or failing tool must not become a busy loop.
	if pause := min(d, time.Second) - time.Since(began); pause > 0 {
		time.Sleep(pause)
	}
	return false
}

func (b *Browser) command(limit time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if b.run != nil {
		return b.run(ctx, name, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	out, err := cmd.Output()
	return string(out), err
}
