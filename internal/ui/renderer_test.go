package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"discodle/internal/client"
)

// DISCODLE_RENDER_LANG=zh-TW draws the previews of any surface test in Chinese.
func TestMain(m *testing.M) {
	if os.Getenv("DISCODLE_RENDER_LANG") == "zh-TW" {
		tongue.Store(&zhTW)
	}
	os.Exit(m.Run())
}

// renderFixture draws a page and checks its layout: no text may leave the
// page, and no two lines of text may touch.
func renderFixture(t *testing.T, a *App, name string) {
	t.Helper()
	type inked struct {
		box  image.Rectangle
		text string
	}
	var seen []inked
	a.watch = func(x, base, size int, text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		h := max(size, -size)
		// About the height of a Han character, without the line's leading.
		seen = append(seen, inked{image.Rect(x, base-h*4/5, x+a.width(text, size), base+h/20), text})
	}
	a.Render()
	a.watch = nil
	covered := a.BannerDue() != nil || a.ToastDue() != nil // over the header
	for i, s := range seen {
		if !s.box.In(a.Rect) {
			t.Errorf("%s: text outside display: %q %v", name, s.text, s.box)
		}
		for _, o := range seen[:i] {
			if s.box.Overlaps(o.box) && !covered {
				t.Errorf("%s: %q %v over %q %v", name, s.text, s.box, o.text, o.box)
			}
		}
	}
	for _, button := range a.buttons {
		if !button.r.In(a.Rect) {
			t.Errorf("%s control outside display: %v", name, button.r)
		}
	}
	if os.Getenv("DISCODLE_RENDER_TEST") != "1" {
		return
	}
	if e := os.MkdirAll("../../dist", 0755); e != nil {
		t.Fatal(e)
	}
	f, e := os.Create("../../dist/" + name + ".png")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = png.Encode(f, a.Gray); e != nil {
		t.Fatal(e)
	}
}
func readPost(t *testing.T, s string) client.Message {
	t.Helper()
	var m client.Message
	if e := json.Unmarshal([]byte(s), &m); e != nil || m.Truncated {
		t.Fatal("invalid fixture")
	}
	return m
}
func TestRichSurfaces(t *testing.T) {
	a := sample(t)
	a.db.Session = "" // Explicitly local. No identity or attachment requests.
	a.writeNew("")
	a.key("注音")
	for _, k := range "ㄋㄧˇㄏㄠˇ" {
		a.key(string(k))
	}
	renderFixture(t, a, "daqian")
	m := readPost(t, `{"id":"871","channel_id":"40","author":{"id":"4","username":"Robin"},"poll":{"question":{"text":"Where should we meet for the sketch walk?"},"allow_multiselect":true,"answers":[{"answer_id":4,"poll_media":{"text":"Dadaocheng Wharf  ·  大稻埕碼頭"}},{"answer_id":8,"poll_media":{"text":"Botanical Garden  ·  植物園"}},{"answer_id":11,"poll_media":{"text":"Treasure Hill  ·  寶藏巖"}},{"answer_id":23,"poll_media":{"text":"Songshan Cultural Park  ·  松菸"}}],"results":{"answer_counts":[{"id":4,"count":4},{"id":8,"count":9,"me_voted":true},{"id":11,"count":6},{"id":23,"count":2}]}}}`)
	m.Timestamp = time.Date(2026, 6, 6, 14, 30, 0, 0, time.Local)
	a.openPost(m)
	a.openPoll()
	renderFixture(t, a, "poll")
	a.Tap(78, 479)
	if !a.choices[4] || !a.choices[8] {
		t.Fatal("multiple choice")
	}
	a.Tap(75, 608)
	if a.choices[8] || !m.Poll.Count(8).MeVoted {
		t.Fatal("tally mutated before submit")
	}
	m.Poll.Results.IsFinalized = true
	renderFixture(t, a, "closed")
	a.Tap(78, 479)
	if !a.choices[4] {
		t.Fatal("closed poll still interactive")
	}
	m.Poll.Results.IsFinalized = false
	a.closeAction()
	c := readPost(t, `{"id":"872","channel_id":"40","application_id":"31","flags":32768,"author":{"id":"3","username":"Sketch Club"},"components":[{"type":17,"components":[{"type":10,"content":"# Weekend sketch walk\n**Sunday** at 10:00  ·  Bring a pencil and a small notebook."},{"type":14},{"type":9,"components":[{"type":10,"content":"Meet at the north gate.\n在北門入口集合。"}],"accessory":{"type":2,"style":1,"label":"Count me in","custom_id":"join"}},{"type":1,"components":[{"type":3,"custom_id":"group","placeholder":"Choose your group","options":[{"label":"Urban sketching","value":"urban"},{"label":"Watercolor","value":"paint"}]}]},{"type":12,"items":[{"description":"Portraits","media":{"url":"https://cdn.discordapp.com/attachments/1/2/pic.png"}},{"description":"Wildlife","media":{"url":"https://cdn.discordapp.com/attachments/1/3/pic.png"}}]}]}]}`)
	c.Timestamp = m.Timestamp.Add(time.Minute)
	a.pics.put("media:https://cdn.discordapp.com/attachments/1/2/pic.png", portrait("5"))
	a.pics.put("media:https://cdn.discordapp.com/attachments/1/3/pic.png", portrait("4"))
	a.openPost(c)
	renderFixture(t, a, "components")
	button := c.Components[0].Components[2].Accessory
	if !c.CanInteract(*button) {
		t.Fatal("v2 accessory missing")
	}
	a.startControl(*button)
	renderFixture(t, a, "confirmation")
	a.closeAction()
	a.startControl(c.Components[0].Components[3].Components[0])
	renderFixture(t, a, "select")
	a.Tap(440, 388)
	if !a.choices[0] {
		t.Fatal("select not actionable")
	}
	a.Tap(500, 513)
	if a.choices[0] || !a.choices[1] {
		t.Fatal("single choice constraint")
	}
	var form client.Modal
	if json.Unmarshal([]byte(`{"id":"123","application":{"id":"31","name":"Sketch Club"},"title":"Join the sketch walk","custom_id":"signup","channel_id":"40","components":[{"type":18,"label":"Name on your badge","component":{"type":4,"custom_id":"badge","style":1,"placeholder":"Your nickname"}},{"type":1,"components":[{"type":4,"label":"Materials","custom_id":"materials","style":2,"required":false}]}]}`), &form) != nil {
		t.Fatal("modal decode")
	}
	a.openForm(&form)
	if a.screen != "modal" {
		t.Fatal("modal did not open")
	}
	renderFixture(t, a, "modal")
	a.Tap(450, 447)
	a.key("注音")
	for _, k := range "ㄋㄧˇㄏㄠˇ" {
		a.key(string(k))
	}
	a.Render()
	a.Tap(1004, 75)
	if a.screen != "modal" || a.answers["badge"] != "你好" {
		t.Fatal("modal preedit not committed")
	}
	a.closeAction()
	if a.answers != nil || a.modalValue != "" {
		t.Fatal("form not cleared")
	}
	e := readPost(t, `{"id":"873","author":{"id":"6","username":"小雨"},"embeds":[{"author":{"name":"TAIPEI  /  FIELD NOTES"},"title":"A morning at the botanical garden","description":"A short walk through the **lotus pond** and the old greenhouse.\n> 記得帶一支鉛筆和速寫本。","fields":[{"name":"Distance","value":"2.4 km","inline":true},{"name":"Duration","value":"60 min","inline":true}],"thumbnail":{"url":"https://cdn.discordapp.com/attachments/1/2/pic.png"},"image":{"url":"https://cdn.discordapp.com/attachments/1/3/pic.png"},"footer":{"text":"Sketchbook Club  ·  Issue 04"},"url":"https://example.org/garden"}]}`)
	e.Timestamp = c.Timestamp.Add(time.Minute)
	a.openPost(e)
	renderFixture(t, a, "embed")
	a.move("messages")
	a.book().Messages = []client.Message{e, c, m}
	a.book().pages = nil
	renderFixture(t, a, "rich")
}
func TestMessageFallbackAndSpoilers(t *testing.T) {
	a := sample(t)
	m := readPost(t, `{"id":"1","type":990,"author":{"id":"5","username":"Jules"},"content":"Hi <@42> ||private text||","mentions":[{"id":"42","username":"Rin"}],"components":[{"type":990},{"type":17,"spoiler":true,"components":[{"type":10,"content":"private body"}]}]}`)
	if !strings.Contains(systemLabel(m), "990") || strings.Contains(messageText(m), "private") {
		t.Fatal("unknown or spoiler fallback")
	}
	rows := a.snippet(m).body
	var text string
	for _, r := range rows {
		for _, s := range r.runs {
			text += s.text
		}
	}
	if !strings.Contains(text, "@Rin") || strings.Contains(text, "private") {
		t.Fatal("bad feed markdown")
	}
	a.openPost(m)
	a.Render()
	first := bytes.Clone(a.Pix)
	a.toggleSpoilers()
	a.Render()
	if bytes.Equal(first, a.Pix) {
		t.Fatal("spoiler toggle did not repaint")
	}
	a.openPost(m)
	if a.revealed {
		t.Fatal("spoiler state leaked")
	}
	m.Content = strings.Repeat("line\n", 700)
	m.Components = nil
	d := a.document(&m)
	for i, page := range d.pages(760) {
		height := 0
		for _, b := range page {
			height += b.height
		}
		if height > 760 {
			t.Fatalf("page %d overlaps footer", i)
		}
	}
	m.Flags = client.FlagHasSnapshot
	m.Content = ""
	m.Snapshots = []client.Snapshot{{Message: client.Message{Content: "A forwarded message"}}}
	a.openPost(m)
	a.Render()
	if a.snippet(m).card.kind != tr("Forwarded") {
		t.Fatal("forwarding")
	}
	for _, typ := range []int{6, 7, 8, 9, 10, 11, 18, 21, 46, 997} {
		if systemLabel(client.Message{Type: typ}) == "" {
			t.Fatal(fmt.Sprint("missing system type ", typ))
		}
	}
}

func TestSpoilerAndCacheBoundaries(t *testing.T) {
	a := sample(t)
	m := readPost(t, `{"id":"1","content":"||https://example.org/hidden||","embeds":[{"title":"not for the feed"}]}`)
	if compact(&m) != nil || strings.Contains(messageText(m), "example.org") {
		t.Fatal("spoiler link leaked into a preview")
	}
	if strings.Contains(conceal("`||` and ||hidden||", false), "hidden") {
		t.Fatal("escaped spoilers reversed")
	}
	for i := 1; i <= 120; i++ {
		a.emojiImage(client.Emoji{ID: fmt.Sprint(i), Name: "ex"}, false)
	}
	if len(a.pics.wanted) != 20 {
		t.Fatal("unbounded automatic media loads")
	}
	m = readPost(t, `{"id":"2","flags":32768,"components":[{"type":17,"spoiler":true,"components":[{"type":10,"content":"hidden"}]}],"attachments":[{"filename":"x.png","url":"https://cdn.discordapp.com/attachments/1/2/x.png","content_type":"image/png"}],"reactions":[{"emoji":{"name":"🎉"},"count":4}]}`)
	if p := compact(&m); p == nil || strings.Contains(p.title+p.sub, "hidden") {
		t.Fatal("hidden container content leaked")
	}
	a.bar(700, m)
	if len(a.buttons) != 2 {
		t.Fatal("raw V2 attachment bypassed spoiler container")
	}
}
