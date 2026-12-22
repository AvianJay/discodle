package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"discodle/internal/client"
)

// The gesture itself is tested in internal/kindle. Here the event loop's
// side: what one completed gesture saves, and how a saved page is sent.
func capture(t *testing.T, a *App) {
	t.Helper()
	if a.Screenshot() || !a.shots.saving {
		t.Fatal("capture did not start in the background")
	}
	select {
	case done := <-a.Ready:
		done()
	case <-time.After(60 * time.Second):
		t.Fatal("capture never finished")
	}
}

func readShot(t *testing.T, path string) *image.Gray {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal("screenshot missing")
	}
	defer f.Close()
	im, err := png.Decode(f)
	gray, ok := im.(*image.Gray)
	if err != nil || !ok {
		t.Fatal("screenshot is not a gray PNG")
	}
	return gray
}

func TestScreenshotSavesThePage(t *testing.T) {
	a := sample(t)
	a.db.HideIcons = true
	dir := filepath.Join(filepath.Dir(a.path), "screenshots")
	if a.shots.dir != dir || len(listShots(dir)) != 0 {
		t.Fatal("screenshots do not live beside the vault")
	}
	page := bytes.Clone(a.Render().Pix)
	capture(t, a)
	list := listShots(dir)
	if len(list) != 1 || !strings.HasPrefix(list[0].name, "Discodle-") || list[0].size > 400<<10 {
		t.Fatal("no screenshot, or an unexpectedly large one")
	}
	if got := readShot(t, filepath.Join(dir, list[0].name)); got.Rect != a.Rect || !bytes.Equal(got.Pix, page) {
		t.Fatal("saved picture differs from the page on the panel")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatal("temporary file left behind")
	}
	// The confirmation covers the header for three seconds and swallows taps.
	a.Render()
	if a.ToastDue() == nil || a.shots.toast != "Screenshot saved" {
		t.Fatal("no confirmation")
	}
	renderFixture(t, a, "shots-toast")
	a.Tap(62, 73)
	if a.screen != "messages" || a.shots.toast != "" || a.ToastDue() != nil {
		t.Fatal("tap on the confirmation reached the control underneath")
	}
	// A second capture while the first confirmation shows must not contain it.
	a.toast("Screenshot saved", "1 in the folder.")
	a.Render()
	a.shots.dir = filepath.Join(t.TempDir(), "second")
	capture(t, a)
	second := listShots(a.shots.dir)
	if len(second) != 1 || !bytes.Equal(readShot(t, filepath.Join(a.shots.dir, second[0].name)).Pix, page) {
		t.Fatal("the confirmation was saved as part of the page")
	}
	a.shots.dir = dir
	if !a.ExpireToast() || a.ExpireToast() || a.ToastDue() != nil {
		t.Fatal("confirmation did not expire once")
	}
	// Never a sign-in or passphrase screen, and never while out of sight.
	for _, screen := range []string{"login", "code", "challenge", "remember", "sessionCheck", "unlock", "save"} {
		a.screen = screen
		if !a.Screenshot() || a.shots.saving || a.shots.toast != "No screenshots here" {
			t.Fatal("capture allowed on " + screen)
		}
	}
	a.screen = "messages"
	a.Hide(true)
	if a.Screenshot() || a.shots.saving {
		t.Fatal("captured while hidden")
	}
	a.Hide(false)
	if len(listShots(dir)) != 1 {
		t.Fatal("a refused capture wrote a file")
	}
	// Two in the same second get different names.
	now := time.Date(2026, 6, 6, 15, 12, 0, 0, time.Local)
	for range 2 {
		if _, _, err := saveShot(dir, a.Gray, now); err != nil {
			t.Fatal("same-second capture failed")
		}
	}
	if len(listShots(dir)) != 3 {
		t.Fatal("same-second capture overwrote a file")
	}
	// A full folder refuses instead of growing without bound.
	for i := 3; i < maxShots; i++ {
		if os.WriteFile(filepath.Join(dir, fmt.Sprintf("fill-%03d.png", i)), []byte("\x89PNG\r\n\x1a\n-"), 0600) != nil {
			t.Fatal("could not fill folder")
		}
	}
	capture(t, a)
	if len(listShots(dir)) != maxShots || a.shots.toast != "Screenshot folder is full" {
		t.Fatal("folder bound not enforced")
	}
}

func fillShots(t *testing.T, a *App, n int) {
	t.Helper()
	base := time.Date(2026, 6, 6, 15, 12, 0, 0, time.Local)
	for i := range n {
		a.page = 0
		a.room.Name = fmt.Sprintf("reading-room-%d", i)
		a.Render()
		at := base.Add(time.Duration(i) * time.Minute)
		if _, _, err := saveShot(a.shots.dir, a.Gray, at); err != nil {
			t.Fatal("fixture screenshot failed")
		}
		name := "Discodle-" + at.Format("20060102-150405") + ".png"
		if os.Chtimes(filepath.Join(a.shots.dir, name), at, at) != nil {
			t.Fatal("fixture time not set")
		}
	}
	a.room.Name = "reading-room"
}

func TestPicturePickerAndSend(t *testing.T) {
	a := sample(t)
	var rest authScript
	rest.attach(a)
	a.db.Session, a.db.HideIcons, a.Gesture = t.Name(), true, true
	a.api = a.newClient(a.db.Session)
	a.Render()
	a.Tap(87, 1363)
	rest.finish(t, a, "pictures")
	if len(a.shots.list) != 0 {
		t.Fatal("empty folder listed something")
	}
	renderFixture(t, a, "shots-empty")
	a.Tap(64, 75)
	if a.screen != "messages" {
		t.Fatal("picker did not return to the chat")
	}
	fillShots(t, a, 8)
	dir := a.shots.dir
	// Not pictures this reader can send: wrong type, too large, not a PNG inside.
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0600)
	os.WriteFile(filepath.Join(dir, "huge.png"), make([]byte, client.MaxPicture+1), 0600)
	os.WriteFile(filepath.Join(dir, "My holiday (1).PNG"), []byte("\x89PNG\r\n\x1a\nnot really"), 0600)
	old := time.Date(2026, 6, 1, 9, 0, 0, 0, time.Local)
	os.Chtimes(filepath.Join(dir, "My holiday (1).PNG"), old, old)
	a.Render()
	a.Tap(87, 1363)
	rest.finish(t, a, "pictures")
	if len(a.shots.list) != 9 || a.shots.list[0].name != "Discodle-20260606-151900.png" || len(a.shots.thumbs) != 6 ||
		a.shots.thumbs[a.shots.list[0].name] == nil {
		t.Fatal("folder not listed newest first with one page of thumbnails")
	}
	renderFixture(t, a, "shots-picker")
	for i, b := range a.buttons {
		for _, prev := range a.buttons[:i] {
			if b.r.Overlaps(prev.r) {
				t.Fatal("overlapping controls on the picker")
			}
		}
	}
	a.Tap(950, 1374)
	rest.finish(t, a, "pictures")
	if a.shots.page != 1 || a.shots.thumbs["My holiday (1).PNG"] != nil || len(a.shots.thumbs) != 3 {
		t.Fatal("second page not loaded, or an unreadable file got a thumbnail")
	}
	targets := len(a.buttons)
	a.Tap(margin+2*(shotW+26)+100, 400)
	if a.screen != "pictures" || a.busy != "" || targets != 4 {
		t.Fatal("an unreadable file could be chosen")
	}
	a.Tap(120, 1374)
	rest.finish(t, a, "pictures")
	// Second thumbnail of the first row: the 15:18 capture.
	a.Tap(margin+shotW+26+100, 400)
	rest.finish(t, a, "picture")
	if a.shots.pick.name != "Discodle-20260606-151800.png" || a.shots.full == nil {
		t.Fatal("wrong picture opened")
	}
	renderFixture(t, a, "shots-send")
	want, _ := os.ReadFile(filepath.Join(dir, a.shots.pick.name))
	rest.steps = []authExchange{{path: "/channels/40/messages", status: 200,
		reply: `{"id":"990","channel_id":"40","author":{"id":"9","username":"reader"},"timestamp":"2026-06-06T15:20:00Z","attachments":[{"id":"7","filename":"Discodle-20260606-151800.png","url":"https://cdn.discordapp.com/attachments/40/7/Discodle-20260606-151800.png","content_type":"image/png","size":1}]}`,
		check: func(r *http.Request) bool {
			_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || r.Method != "POST" {
				return false
			}
			form := multipart.NewReader(r.Body, params["boundary"])
			if p, err := form.NextPart(); err != nil || p.FormName() != "payload_json" {
				return false
			}
			file, err := form.NextPart()
			if err != nil || file.FileName() != "Discodle-20260606-151800.png" {
				return false
			}
			sent, _ := io.ReadAll(file)
			return bytes.Equal(sent, want)
		}}}
	a.Tap(536, 1346)
	rest.finish(t, a, "messages")
	h := a.book()
	if h.Messages[0].ID != "990" || len(h.Messages[0].Attachments) != 1 || a.shots.full != nil || a.shots.thumbs != nil {
		t.Fatal("sent picture not shown in the chat, or picker state kept")
	}
	if _, err := os.Stat(filepath.Join(dir, "Discodle-20260606-151800.png")); err != nil {
		t.Fatal("sending removed the file")
	}
	// No permission: say so and stay, without marking the reader offline.
	a.Render()
	a.Tap(87, 1363)
	rest.finish(t, a, "pictures")
	a.Tap(margin+100, 400)
	rest.finish(t, a, "picture")
	rest.steps = []authExchange{{path: "/channels/40/messages", status: 403, reply: `{"code":50013}`}}
	a.Tap(536, 1346)
	rest.finish(t, a, "picture")
	if a.notice != "Pictures are not allowed in this channel." || a.offline || len(a.book().Messages) != 5 {
		t.Fatal("refused upload not reported in place")
	}
	// The trash removes just this one and goes back to the list.
	a.Tap(1002, 75)
	rest.finish(t, a, "pictures")
	if len(a.shots.list) != 8 || a.shots.list[0].name != "Discodle-20260606-151800.png" {
		t.Fatal("single delete removed the wrong files")
	}
	for local, wire := range map[string]string{
		"Discodle-20260606-151800.png":    "Discodle-20260606-151800.png",
		"My holiday (1).PNG":              "My_holiday__1_.png",
		"照片.png":                          "picture.png",
		"..hidden.png":                    "hidden.png",
		strings.Repeat("a", 200) + ".png": strings.Repeat("a", 60) + ".png",
	} {
		if uploadName(local) != wire {
			t.Fatal("unexpected upload name for " + local)
		}
	}
}

func TestScreenshotSettingsAndErase(t *testing.T) {
	a := sample(t)
	a.db.HideIcons, a.Gesture = true, true
	a.options()
	renderFixture(t, a, "shots-settings-none")
	a.Tap(400, 1040)
	if a.busy != "" || a.shots.confirm || a.notice == "" {
		t.Fatal("empty folder offered a delete")
	}
	fillShots(t, a, 3)
	keep := filepath.Join(a.shots.dir, "notes.txt")
	os.WriteFile(keep, []byte("mine"), 0600)
	a.move("settings")
	a.Render()
	if n, size := a.shotStats(); n != 3 || size == 0 {
		t.Fatal("settings did not count the folder")
	}
	a.Tap(400, 1040)
	a.Render()
	if !a.shots.confirm || a.busy != "" || len(listShots(a.shots.dir)) != 3 {
		t.Fatal("first tap deleted or did not ask")
	}
	renderFixture(t, a, "shots-settings-confirm")
	// Leaving disarms it: the next visit asks again.
	a.move("connection")
	a.move("settings")
	a.Render()
	a.Tap(400, 1040)
	if !a.shots.confirm || len(listShots(a.shots.dir)) != 3 {
		t.Fatal("confirmation survived navigation")
	}
	a.Render()
	a.Tap(400, 1040)
	var rest authScript
	rest.finish(t, a, "settings")
	if len(listShots(a.shots.dir)) != 0 || a.notice != "Screenshots deleted." || a.shots.confirm {
		t.Fatal("second tap did not delete the pictures")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("deleted a file that is not a picture")
	}
	if n, _ := a.shotStats(); n != 0 {
		t.Fatal("stale count after delete")
	}
	// Erasing the local copy takes the screenshots with it.
	os.Remove(keep)
	fillShots(t, a, 2)
	a.forget()
	if a.screen != "login" || len(listShots(a.shots.dir)) != 0 {
		t.Fatal("erase left screenshots behind")
	}
	if _, err := os.Stat(a.shots.dir); !os.IsNotExist(err) {
		t.Fatal("empty screenshot folder left behind")
	}
}

// Erasing is about the session first: neither a capture still being written
// nor a file that refuses to go may leave a signed-in reader behind.
func TestEraseWithScreenshotTrouble(t *testing.T) {
	a := sample(t)
	a.Render()
	if a.Screenshot() || !a.shots.saving {
		t.Fatal("capture did not start in the background")
	}
	a.forget()
	select {
	case done := <-a.Ready:
		done()
	case <-time.After(60 * time.Second):
		t.Fatal("capture never finished")
	}
	if a.shots.saving || a.shots.toast != "" {
		t.Fatal("an erased capture was announced")
	}
	if _, err := os.Stat(a.shots.dir); !os.IsNotExist(err) {
		t.Fatal("a capture outlived the erase")
	}

	a = sample(t)
	a.db.Session = t.Name()
	fillShots(t, a, 2)
	stuck := listShots(a.shots.dir)[0].name
	// An open handle blocks deletion on Windows, a read-only folder elsewhere.
	f, err := os.Open(filepath.Join(a.shots.dir, stuck))
	if err != nil || os.Chmod(a.shots.dir, 0500) != nil {
		t.Fatal("could not pin a file")
	}
	defer f.Close()
	defer os.Chmod(a.shots.dir, 0700)
	a.forget()
	if a.screen != "login" || a.db.Session != "" || a.vault != nil || len(a.db.Books) != 0 {
		t.Fatal("a stuck screenshot kept the session")
	}
	if len(listShots(a.shots.dir)) == 0 {
		t.Skip("nothing here can make a file undeletable")
	}
	if a.notice != "Some screenshots could not be deleted." {
		t.Fatal("left-over screenshots not reported")
	}
	renderFixture(t, a, "shots-erase-left")
}
