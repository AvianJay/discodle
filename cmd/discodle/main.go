// Discodle is a touch-first X11 client. There is no server, localhost web
// listener, command-line login, helper daemon or background sync task.
package main

import (
	"fmt"
	"image"
	"image/draw"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"discodle/internal/display"
	"discodle/internal/kindle"
	"discodle/internal/kindle/audio"
	"discodle/internal/ui"
	xdraw "golang.org/x/image/draw"
)

func main() {
	// Low-level HTTP diagnostics can contain remote input (e.g. cookies).
	// Only the fixed startup message and sanitized in-app errors are intended.
	log.SetOutput(io.Discard)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Discodle could not open the display or assets.")
		os.Exit(1)
	}
}
func run() error {
	dir := os.Getenv("DISCODLE_HOME")
	if dir == "" {
		dir = "discodle-data"
	}
	a, err := ui.New("assets", filepath.Join(dir, "reading.v1"))
	if err != nil {
		return err
	}
	a.SetNetwork(kindle.Online)
	a.SetDevice(kindle.Locale(), kindle.Zone())
	// Read-only, never grabbed. Nil where the panel cannot be read.
	touch := kindle.OpenTouch()
	defer touch.Close()
	a.Gesture = touch != nil
	// A headset can press its button at any time, on a goroutine of its own.
	button := make(chan struct{}, 1)
	if outlet := audio.New(); outlet != nil {
		outlet.Button = func() {
			select {
			case button <- struct{}{}:
			default:
			}
		}
		a.Outlet = outlet
	}
	w, err := display.Open(touch.Paired)
	if err != nil {
		return err
	}
	// After the window is gone, so that nobody has to watch it.
	defer a.AwaitCallEnd(12 * time.Second)
	defer w.Close()
	defer a.PauseUpdates()
	var browser *kindle.Browser
	if kindle.Supported() {
		browser = &kindle.Browser{Hide: w.Hide, Show: w.Show}
		a.OpenLink = browser.Open
	}
	// See parent_linux.go. Also a closed terminal after "kpm launch discodle".
	orphaned := make(chan os.Signal, 1)
	signal.Notify(orphaned, syscall.SIGHUP)
	width, height := w.Size()
	var scaled *image.Gray
	if width != ui.Width || height != ui.Height {
		scaled = image.NewGray(image.Rect(0, 0, width, height))
	}
	var alarm, pulse <-chan time.Time
	var period time.Duration
	hidden := false
	asleep := kindle.Suspended()
	for !a.Done() {
		paint := true
		select {
		case e, ok := <-w.Events():
			if !ok || e.Kind == "close" {
				return nil
			}
			switch e.Kind {
			case "tap":
				a.Tap(e.X*ui.Width/width, e.Y*ui.Height/height)
			case "press":
				paint = a.Press(e.X*ui.Width/width, e.Y*ui.Height/height)
			case "left", "right":
				paint = a.Swipe(e.Kind == "left")
			case "release":
				paint = a.Release()
			case "hide", "show":
				hidden = e.Kind == "hide"
				a.Hide(hidden)
				if !hidden {
					// Settings may have been open in between.
					a.SetDevice(kindle.Locale(), kindle.Zone())
				}
			case "expose":
			default:
				continue
			}
		case done := <-a.Ready:
			done()
		case event, ok := <-a.LiveEvents():
			paint = a.OnLive(event, ok)
		case <-a.LiveWake():
			paint = a.FlushLive()
		case <-a.CallChanged():
			paint = a.OnCall()
		case <-a.VoicesChanged():
			paint = a.OnVoices()
		case <-a.CallDue():
			paint = a.FlushCall()
		case <-button:
			paint = a.HeadsetButton()
		case <-a.SaveDue():
			a.SaveLive()
			paint = false
		case <-a.NetDue():
			paint = a.NetCheck()
		case <-pulse:
			pulse, paint = nil, false
		case <-a.BannerDue():
			paint = a.ExpireBanner()
		case <-a.ToastDue():
			paint = a.ExpireToast()
		case <-a.ChoreDue():
			paint = a.RunChores()
		case <-touch.Swipes():
			// The panel reports touches meant for whatever is in front.
			if hidden {
				continue
			}
			paint = a.Screenshot()
		case <-alarm:
			alarm = nil
			period = 0
			a.Tick()
		case <-orphaned:
			// Starting the browser unloads the Library launcher, which is
			// expected: stay and wait to be shown again. Any other loss of
			// the launcher ends the session as before, but saves first.
			if browser == nil || !browser.Active() {
				return nil
			}
			continue
		}
		if a.Done() {
			return nil
		}
		// Timers stand still while the device sleeps, so the first thing to
		// run afterwards finds out here. The pulse makes sure that something
		// does, soon, while a connection or a request could be left hanging.
		if total := kindle.Suspended(); total > asleep+time.Second {
			asleep = total
			paint = a.Woke() || paint
		}
		if pulse == nil && a.Connected() {
			pulse = time.After(4 * time.Second)
		}
		// No animation, idle redraw loop, or timer when not on the live page.
		if d := a.Interval(); d != period {
			period = d
			alarm = nil
			if d > 0 {
				alarm = time.After(d)
			}
		}
		if hidden || !paint {
			continue
		}
		page := a.Render()
		if scaled != nil {
			xdraw.NearestNeighbor.Scale(scaled, scaled.Rect, page, page.Rect, draw.Src, nil)
			page = scaled
		}
		if err = w.Draw(page, a.Clean()); err != nil {
			return err
		}
	}
	return nil
}
