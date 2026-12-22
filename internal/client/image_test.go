package client

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"testing"
)

const previewURL = "https://cdn.discordapp.com/attachments/7/9/test.png?example=fixture"

func pngBody(t *testing.T, im image.Image) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal("could not create image fixture")
	}
	return b.String()
}

func TestPreviewAnonymousQuantizedAndScaled(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0, 0, 1680, 2))
	for y := range 2 {
		for x := range 840 {
			im.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	c := scripted(t, session, exchange{
		method: "GET", url: previewURL, public: true, status: 200, response: pngBody(t, im),
	})
	a := Attachment{URL: previewURL, Type: "image/png", Size: 123}
	m := Message{Attachments: []Attachment{{Filename: "unsupported"}, a}}
	if first, ok := m.Image(); !ok || first != a {
		t.Fatal("wrong preview selection")
	}
	got, err := c.Preview(t.Context(), a)
	if err != nil || got.Rect != image.Rect(0, 0, 840, 1) {
		t.Fatal("expected aspect-preserving preview")
	}
	if got.Pix[0] == 0 || got.Pix[0] == 255 || got.Pix[839] != 255 {
		t.Error("colored or transparent pixels rendered incorrectly")
	}
	for _, y := range got.Pix {
		if y%17 != 0 {
			t.Fatal("preview not quantized to 16 levels")
		}
	}
}

func TestPreviewRejectsBeforeDownload(t *testing.T) {
	c := scripted(t, session)
	for _, a := range []Attachment{
		{URL: previewURL, Type: "image/gif"},
		{URL: previewURL, Type: "image/png", Spoiler: true},
		{URL: previewURL, Type: "image/png", Filename: "SPOILER_x.png"},
		{URL: previewURL, Type: "image/png", Size: maxBytes + 1},
		{URL: "https://cdn.discordapp.com.example.org/attachments/a", Type: "image/png"},
		{URL: "https://cdn.discordapp.com/other/a", Type: "image/png"},
		{URL: "http://cdn.discordapp.com/attachments/a", Type: "image/png"},
		{URL: "https://user@cdn.discordapp.com/attachments/a", Type: "image/png"},
	} {
		if _, err := c.Preview(t.Context(), a); err != errImage {
			t.Error("expected unsupported attachment")
		}
	}
}

func TestPreviewLimitsAndNoRedirect(t *testing.T) {
	a := Attachment{URL: previewURL, Type: "image/png", Size: 1}
	for _, tc := range []struct {
		status int
		body   string
		want   error
	}{
		{0, "", ErrOffline},
		{200, strings.Repeat("x", maxBytes+1), ErrLarge},
		{200, pngBody(t, image.NewGray(image.Rect(0, 0, 4097, 1))), ErrLarge},
		{200, pngBody(t, image.NewGray(image.Rect(0, 0, 2000, 1501))), ErrLarge},
		{200, "bad image", errImage},
		{302, "", nil}, // Any sanitized error, without following Location.
	} {
		s := exchange{method: "GET", url: previewURL, public: true, status: tc.status, response: tc.body}
		if tc.status == 302 {
			s.headers = http.Header{"Location": {"https://example.org/never"}}
		}
		c := scripted(t, session, s)
		im, err := c.Preview(t.Context(), a)
		if im != nil || err == nil || tc.want != nil && err != tc.want || strings.Contains(err.Error(), "fixture") {
			t.Error("unexpected image result or leaked URL")
		}
	}
}

const testImageHash = "1234567890abcdef1234567890abcdef"

func TestAnonymousIdentityImages(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 64 {
			im.SetNRGBA(x, y, color.NRGBA{G: 255, A: 255})
		}
	}
	body := pngBody(t, im)
	icon := func(path string) exchange {
		return exchange{method: "GET", url: "https://cdn.discordapp.com/" + path + testImageHash + ".png?size=64",
			public: true, status: 200, response: body}
	}
	c := scripted(t, session, icon("avatars/10/a_"), icon("icons/25/"), icon("avatars/11/"), icon("channel-icons/27/"))
	check := func(g *image.Gray, err error) {
		t.Helper()
		if err != nil || g == nil || g.Rect != image.Rect(0, 0, 64, 64) {
			t.Fatal("bad identity image bounds")
		}
		if g.Pix[0] == 255 || g.Pix[0] == 0 || g.Pix[63] != 255 {
			t.Error("opaque color or white background lost")
		}
		for _, y := range g.Pix {
			if y%17 != 0 {
				t.Fatal("non-E Ink shade")
			}
		}
	}
	check(c.Avatar(t.Context(), User{ID: "10", Avatar: "a_" + testImageHash}))
	check(c.Icon(t.Context(), Item{ID: "25", Icon: testImageHash}))
	check(c.Icon(t.Context(), Item{ID: "26", OwnerID: "11", Icon: testImageHash}))
	check(c.Icon(t.Context(), Item{ID: "27", Group: true, Icon: testImageHash}))
}

func TestIdentityImagesRejectBeforeDownload(t *testing.T) {
	c := scripted(t, session)
	for _, item := range []Item{
		{ID: "1"}, {ID: "dm", Icon: testImageHash}, {ID: "1", OwnerID: "../2", Icon: testImageHash},
		{ID: "3", Icon: "a_"}, {ID: "4", Icon: "a_/foo?bar"}, {ID: "5", Icon: "/" + testImageHash[1:]},
		{ID: "6", Icon: strings.Repeat("f", 33)},
	} {
		if im, err := c.Icon(t.Context(), item); im != nil || err != errImage {
			t.Error("invalid identity path accepted")
		}
	}
}

func TestIdentityImageLimits(t *testing.T) {
	for _, step := range []exchange{
		{status: 302, headers: http.Header{"Location": {"https://example.org/never"}}},
		{status: 200, response: strings.Repeat("x", maxIconBytes+1)},
		{status: 200, response: pngBody(t, image.NewGray(image.Rect(0, 0, 129, 129)))},
		{status: 200, response: "not a picture"},
	} {
		step.method = "GET"
		step.public = true
		step.url = "https://cdn.discordapp.com/avatars/12/" + testImageHash + ".png?size=64"
		c := scripted(t, session, step)
		if im, err := c.Avatar(t.Context(), User{ID: "12", Avatar: testImageHash}); im != nil || err == nil || strings.Contains(err.Error(), testImageHash) {
			t.Fatal("identity image limits or privacy not enforced")
		}
	}
}

func TestRichMediaSourcePolicy(t *testing.T) {
	const suffix = "/external/Abc_123-test/https/example.invalid/folder/image.jpg?size=50"
	art := pngBody(t, image.NewGray(image.Rect(0, 0, 4, 4)))
	for _, host := range []string{"media.discordapp.net", "images-ext-1.discordapp.net", "images-ext-2.discordapp.net"} {
		addr := "https://" + host + suffix
		c := scripted(t, session, exchange{method: "GET", url: addr, public: true, status: 200, response: art})
		meta := Media{URL: "https://example.invalid/image.jpg", ProxyURL: addr}
		a := meta.Attachment()
		if !a.Allowed() || a.Filename != "Image preview" || a.Type != "image/jpeg" {
			t.Fatal("unsupported safe proxy")
		}
		if _, err := c.Preview(t.Context(), a); err != nil {
			t.Fatal("preview download failed")
		}
	}
	c := scripted(t, session)
	for _, addr := range []string{
		"https://example.invalid/image.jpg",
		"https://cdn.discordapp.com" + suffix,
		"https://cdn.discordapp.com/attachments/2/4/SPOILER_case.png",
		"https://cdn.discordapp.com/attachments/2/4/%2e%2e/image.png",
		"https://images-ext-3.discordapp.net" + suffix,
		"https://images-ext-1.discordapp.net.example.invalid" + suffix,
		"https://images-ext-1.discordapp.net/attachments/1/2/file.png",
		"https://images-ext-2.discordapp.net/emojis/42.png",
		"https://images-ext-1.discordapp.net:443" + suffix,
		"https://images-ext-1.discordapp.net/external/ABC/file/example.invalid/photo.png",
		"https://media.discordapp.net/external/A/https/example.invalid/../image.jpg",
		"http://media.discordapp.net" + suffix,
		"https://user@media.discordapp.net" + suffix,
	} {
		if _, err := c.Preview(t.Context(), Attachment{URL: addr, Type: "image/jpeg"}); err == nil {
			t.Fatal("non-allowlisted media requested")
		}
	}
}

func TestSensitiveMediaNeverLoaded(t *testing.T) {
	for _, bit := range []int{3, 4, 6, 7} {
		a := Attachment{ID: "2", Filename: "preview.png", URL: previewURL, Type: "image/png", Flags: 1 << bit}
		if !a.Hidden() || a.Allowed() {
			t.Fatal("attachment restriction lost")
		}
		msg := Message{Attachments: []Attachment{a}}
		if msg.MediaAttachment(Media{AttachmentID: "2", URL: previewURL}).Allowed() {
			t.Fatal("attachment policy lost through a component reference")
		}
	}
	for _, bit := range []int{0, 1, 2} {
		m := Media{URL: previewURL, Scan: &ScanMetadata{Flags: 1 << bit}}
		if m.Attachment().Allowed() {
			t.Fatal("media scan flag ignored")
		}
	}
}

func TestEmojiAndStickerSources(t *testing.T) {
	art := pngBody(t, image.NewGray(image.Rect(0, 0, 3, 3)))
	c := scripted(t, session,
		exchange{method: "GET", url: "https://cdn.discordapp.com/emojis/7.png?size=128", public: true, status: 200, response: art},
		exchange{method: "GET", url: "https://cdn.discordapp.com/stickers/8.png", public: true, status: 200, response: art},
		exchange{method: "GET", url: "https://media.discordapp.net/stickers/9.gif", public: true, status: 200, response: art})
	for _, a := range []Attachment{
		(Emoji{ID: "7", Name: "heart", Animated: true}).Attachment(),
		(Sticker{ID: "8", Name: "cloud", FormatType: 2}).Attachment(),
		(Sticker{ID: "9", Name: "cloud", FormatType: 4}).Attachment(),
	} {
		if _, err := c.Preview(t.Context(), a); err != nil {
			t.Fatal("supported custom emoji or sticker failed")
		}
	}
	for _, a := range []Attachment{
		(Emoji{ID: "7/../8"}).Attachment(), (Emoji{Name: "😂"}).Attachment(),
		(Sticker{ID: "8", FormatType: 3}).Attachment(), (Sticker{ID: "../", FormatType: 1}).Attachment(),
	} {
		if _, err := c.Preview(t.Context(), a); err != errImage {
			t.Fatal("unknown custom emoji or sticker accepted")
		}
	}
}
