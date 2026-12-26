package ui

import (
	"bytes"
	"reflect"
	"strconv"
	"testing"
	"time"

	"discodle/internal/client"
)

func TestTrimRestoresReader(t *testing.T) {
	a := sample(t)
	h := a.book()
	page := bytes.Clone(a.Render().Pix)
	a.Trim()
	if a.Gray == nil || len(a.buttons) == 0 || h.pages == nil {
		t.Fatal("trimmed a visible page")
	}
	a.Hide(true)
	if a.Gray == nil {
		t.Fatal("a brief cover discarded the canvas")
	}
	a.Trim()
	a.Trim()
	if a.Gray != nil || len(a.faces) != 0 || a.buttons != nil || h.pages != nil || h.cards != nil || h.view != nil {
		t.Fatal("hidden page retained its render buffers")
	}
	if a.Screenshot() {
		t.Fatal("screenshot while trimmed")
	}
	a.Hide(false)
	if a.Screenshot() || a.shots.saving {
		t.Fatal("captured before the first repaint")
	}
	if !a.Clean() || !bytes.Equal(page, a.Render().Pix) || len(a.book().Messages) != 4 {
		t.Fatal("did not restore the same page")
	}
	a.Tap(400, 805)
	if a.screen != "detail" || a.selected.ID != "100" {
		t.Fatal("tap targets did not return")
	}
}

func TestHistoryDropsClippedReferences(t *testing.T) {
	var h history
	for i := range maxMessages {
		h.Messages = append(h.Messages, client.Message{ID: strconv.Itoa(1000 - i), Content: "older"})
	}
	// A REST head with ten new posts, then ten that overlap. Leave spare
	// capacity so the discarded suffix can be inspected after the merge.
	head := make([]client.Message, client.Batch, maxMessages+client.Batch)
	for i := range head {
		head[i].ID = strconv.Itoa(1010 - i)
	}
	h.update(head, false)
	if len(h.Messages) != maxMessages || !h.More || h.Messages[maxMessages-1].ID != "931" {
		t.Fatal("wrong window after clipping")
	}
	for _, m := range head[maxMessages:cap(head)] {
		if m.ID != "" || m.Content != "" {
			t.Fatal("clipped posts are still reachable")
		}
	}
}

func TestTrimKeepsComposition(t *testing.T) {
	a := sample(t)
	a.Render()
	a.writeNew("")
	a.key("x")
	if a.ime != nil {
		t.Fatal("ordinary reading or typing loaded the dictionary")
	}
	dir := a.imeDir
	a.imeDir = t.TempDir()
	a.key("注音")
	if a.keyboard != "abc" || a.draft != "x" || a.notice == "" {
		t.Fatal("missing dictionary broke the editor")
	}
	a.imeDir, a.notice = dir, ""
	a.key("注音")
	a.key("ㄧ")
	a.Render()
	a.Tap(1019, 831) // second page of candidates
	page := bytes.Clone(a.Render().Pix)
	if a.candidatePage != 1 || a.ime.Preedit() == "" {
		t.Fatal("no composition in progress")
	}
	selected := a.suggestions[a.candidatePages[1]]
	a.Hide(true)
	a.Trim()
	if a.layer.pixels != nil || a.layer.targets != nil {
		t.Fatal("kept the keyboard image")
	}
	a.Hide(false)
	if !bytes.Equal(a.Render().Pix, page) {
		t.Fatal("candidate page changed on return")
	}
	a.key("Space")
	a.key("ABC")
	a.Hide(true)
	a.Trim()
	if a.ime != nil || a.draft != "x"+selected {
		t.Fatal("kept an inactive dictionary or lost the draft")
	}
	a.Hide(false)
	a.key("注音")
	a.key("ㄋ")
	if a.ime.Preedit() != "ㄋ" {
		t.Fatal("could not reopen the dictionary")
	}
}

func TestCoveredTimers(t *testing.T) {
	a := sample(t)
	a.db.Session = t.Name()
	localLive(t, a)
	a.OnLive(client.LiveEvent{Kind: "DISCONNECTED", Reason: client.NoNetwork}, true)
	if a.Connected() {
		t.Fatal("sleep watchdog duplicated the Gateway's network wait")
	}
	a.OnLive(client.LiveEvent{Kind: "CONNECTED"}, true)
	if !a.Connected() {
		t.Fatal("connected socket lost its sleep watchdog")
	}
	a.alerts.banner, a.shots.toast = "123", "saved"
	banner, toast := make(chan time.Time, 1), make(chan time.Time, 1)
	a.alerts.due, a.shots.toastDue = banner, toast
	a.Hide(true)
	if a.Connected() || a.BannerDue() != nil || a.ToastDue() != nil || a.ChoreDue() != nil ||
		a.NetDue() != nil || a.LiveEvents() != nil || a.LiveWake() != nil || a.Interval() != 0 {
		t.Fatal("covered UI still has work scheduled")
	}
	toast <- time.Now()
	a.Hide(false)
	if a.shots.toast != "" || a.ToastDue() != nil || a.BannerDue() != banner {
		t.Fatal("expired toast or unexpired banner mishandled on return")
	}
	a.Hide(true)
	banner <- time.Now()
	a.Hide(false)
	if a.BannerDue() != nil || a.alerts.banner != "" {
		t.Fatal("expired banner would be painted on return")
	}
}

func TestQuietPollPaintsOnlyChanges(t *testing.T) {
	a := sample(t)
	s := newStuck(a)
	a.db.Minutes = 1
	online := true
	a.SetNetwork(func() bool { return online })
	s.open = true
	s.reply = `[{"id":"110","channel_id":"40","content":"first"}]`
	poll := func(wantPaint bool) {
		t.Helper()
		if a.Tick() || a.task == nil || a.Interval() != 0 {
			t.Fatal("quiet poll repainted at start or did not run")
		}
		s.expect(t, "GET /api/v10/channels/40/messages")
		select {
		case done := <-a.Ready:
			if got := done(); got != wantPaint || a.Interval() != time.Minute {
				t.Fatalf("poll requested paint=%v, want %v, interval %v", got, wantPaint, a.Interval())
			}
			if wantPaint {
				a.Render()
			}
		case <-time.After(5 * time.Second):
			t.Fatal("poll did not finish")
		}
	}
	a.Render()
	poll(true)
	poll(false)
	a.notice = "earlier error"
	poll(true)
	online = false
	if !a.Tick() || a.Tick() || a.task != nil {
		t.Fatal("did not coalesce offline redraws")
	}
	s.quiet(t)
	online = true
	poll(true)
	poll(false)
	s.reply = `[{"id":"110","channel_id":"40","content":"edited"}]`
	poll(true)
	if a.book().Messages[0].Content != "edited" {
		t.Fatal("edited post was not shown")
	}
}

func TestPushLayoutMatchesRebuild(t *testing.T) {
	a := sample(t)
	h := a.book()
	h.Messages[0].Content = "A note for <@77>"
	a.paginate(h)
	kept := &h.cards[1].body[0]
	check := func() {
		t.Helper()
		a.paginate(h)
		fresh := history{Messages: h.Messages, private: h.private}
		a.paginate(&fresh)
		if !reflect.DeepEqual(h.cards, fresh.cards) || !reflect.DeepEqual(h.pages, fresh.pages) ||
			!reflect.DeepEqual(h.view, fresh.view) {
			t.Fatal("incremental view differs from a fresh layout")
		}
	}
	push := func(id int) {
		t.Helper()
		m := client.Message{ID: strconv.Itoa(id), Content: "**New** post " + strconv.Itoa(id),
			Timestamp: h.Updated, Author: client.User{ID: "77", Username: "Robin"}}
		if !h.insert(m) {
			t.Fatal("new post rejected")
		}
	}
	push(105)
	push(102)
	push(104)
	check()
	if kept != &h.cards[4].body[0] {
		t.Fatal("remeasured an unchanged snippet")
	}
	// A full window drops its oldest post. A REST edit must invalidate
	// even the same ID, and private answers have their own sort order.
	for id := 106; id < 190; id++ {
		push(id)
	}
	check()
	rows := append([]client.Message(nil), h.Messages...)
	rows[0].Content = "Edited in place."
	h.update(rows, false)
	check()
	a.receive(client.Message{ID: "200", Content: "private", Flags: client.FlagEphemeral})
	check()
	push(201)
	check()
	a.leaveRoom()
	if h.view != nil || h.cards != nil || h.private != nil {
		t.Fatal("left with a cached private reply")
	}
	check()
}
