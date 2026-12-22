package ui

import (
	"errors"
	"testing"
)

func TestOpenLink(t *testing.T) {
	const link = "https://example.org/garden?issue=4&page=2"
	a := sample(t)
	a.db.Session = "" // Explicitly local. No identity requests.
	a.openPost(readPost(t, `{"id":"875","author":{"id":"6","username":"小雨"},"content":"Field notes: `+link+`"}`))
	a.inspectLink(link)
	a.Render()
	if a.screen != "link" || len(a.buttons) != 1 {
		t.Fatalf("screen %q with %d controls; no browser means no button", a.screen, len(a.buttons))
	}
	a.Tap(536, 1352)
	if a.busy != "" {
		t.Fatal("opened without a browser")
	}

	var asked []string
	var result error
	a.OpenLink = func(s string) error { asked = append(asked, s); return result }
	renderFixture(t, a, "link")
	a.Tap(536, 1352)
	if a.busy == "" {
		t.Fatal("tap did not start the browser")
	}
	a.Tap(536, 1352) // No second launch while the first is outstanding.
	// The window is unmapped for the browser before the launch reports back.
	a.Hide(true)
	(<-a.Ready)()
	a.Hide(false)
	if len(asked) != 1 || asked[0] != link || !a.opened || a.busy != "" || a.notice != "" {
		t.Fatalf("asked %q, opened %v, busy %q, notice %q", asked, a.opened, a.busy, a.notice)
	}
	renderFixture(t, a, "linkOpened")

	result = errors.New("kindle: browser did not start")
	a.opened = false
	a.Tap(536, 1352)
	(<-a.Ready)()
	if a.opened || a.notice != "The Kindle browser did not open." {
		t.Fatalf("failure reported as opened=%v, %q", a.opened, a.notice)
	}
	a.Render()

	// A result that arrives after the reader has moved on changes nothing.
	release := make(chan struct{})
	a.OpenLink = func(string) error { <-release; return nil }
	a.Tap(536, 1352)
	a.screen, a.notice = "detail", ""
	close(release)
	(<-a.Ready)()
	if a.opened || a.notice != "" || a.screen != "detail" {
		t.Fatalf("stale result applied: opened=%v notice=%q", a.opened, a.notice)
	}

	a.screen = "link"
	a.Render()
	a.Tap(64, 75)
	if a.screen != "detail" || a.link != "" || a.opened {
		t.Fatalf("back left %q, link %q", a.screen, a.link)
	}
}
