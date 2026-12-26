package ui

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"discodle/internal/client"
)

// Mixed-script posts, all synthetic. No account, disk cache or network.
func fillLibrary(a *App, n int) {
	a.screen = "messages"
	a.server = client.Item{ID: "20", Name: "Paper & Ink"}
	for i := range n {
		a.room = client.Item{ID: strconv.Itoa(40 + i), Name: "reading-room"}
		h := a.db.touch(a.room.ID)
		h.Updated = time.Date(2026, 6, 6, 15, 12, 0, 0, time.Local)
		for j := range maxMessages {
			h.Messages = append(h.Messages, client.Message{
				ID: strconv.Itoa(1000 - j), ChannelID: a.room.ID,
				Author:    client.User{ID: "5", Username: "Jules"},
				Content:   fmt.Sprintf("How about the little **café** by the station? 我們明天一起去看展覽吧！ %d", j),
				Timestamp: h.Updated.Add(-time.Duration(j) * time.Minute),
			})
		}
		a.paginate(h)
	}
}

func TestTrimFullLibrary(t *testing.T) {
	// With -v, report retained Go heap over the empty test. Only check
	// invariants, not a byte count that varies across builds and platforms.
	read := func() int64 {
		if !testing.Verbose() {
			return 0
		}
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	base := read()
	a := testApp(t)
	a.Render()
	login := read() - base
	fillLibrary(a, maxChannels)
	a.Render()
	chat := read() - base
	a.writeNew("")
	a.key("注音")
	a.key("ㄋ")
	a.Render()
	comp := read() - base
	a.key("ABC")
	a.Render()
	draft := a.draft
	if draft == "" || a.keyboard != "abc" {
		t.Fatal("expected a committed candidate")
	}
	warm := read() - base
	a.Hide(true)
	a.Trim()
	if len(a.db.Books) != maxChannels {
		t.Fatal("trim evicted a conversation")
	}
	for _, h := range a.db.Books {
		if len(h.Messages) != maxMessages || h.view != nil || h.cards != nil || h.pages != nil {
			t.Fatal("trim lost posts or kept derived layouts")
		}
	}
	hidden := read() - base
	a.Hide(false)
	a.Render()
	show := read() - base
	if a.draft != draft || a.screen != "compose" || a.ime != nil {
		t.Fatal("failed to restore the editor without the dictionary")
	}
	runtime.KeepAlive(a)
	if testing.Verbose() {
		t.Logf("heap over empty test (KiB): login=%d chat=%d zhuyin=%d latin=%d hidden=%d shown=%d",
			login>>10, chat>>10, comp>>10, warm>>10, hidden>>10, show>>10)
	}
}

func BenchmarkReaderStartup(b *testing.B) {
	path := filepath.Join(b.TempDir(), "reading.v1")
	b.ReportAllocs()
	for b.Loop() {
		a, err := New("../../assets", path)
		if err != nil {
			b.Fatal(err)
		}
		a.Render()
	}
}

func BenchmarkReaderPush(b *testing.B) {
	a, err := New("../../assets", filepath.Join(b.TempDir(), "reading.v1"))
	if err != nil {
		b.Fatal(err)
	}
	fillLibrary(a, 1)
	h := a.book()
	a.Render()
	m := h.Messages[0]
	id := 1001
	b.ReportAllocs()
	for b.Loop() {
		m.ID = strconv.Itoa(id)
		id++
		h.insert(m)
		a.Render()
	}
}
