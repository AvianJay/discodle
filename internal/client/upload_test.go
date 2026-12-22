package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

// A synthetic picture: the signature and a few bytes, never a real capture.
var testPicture = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{7}, 300)...)

func TestSendPicture(t *testing.T) {
	c := New(session)
	calls := 0
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		defer r.Body.Close()
		checkIdentity(t, r)
		kind, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if r.Method != "POST" || r.URL.String() != api+"/channels/55/messages" || r.Header.Get("Authorization") != session ||
			err != nil || kind != "multipart/form-data" {
			t.Fatal("picture not posted to the channel as a form")
		}
		form := multipart.NewReader(r.Body, params["boundary"])
		first, err := form.NextPart()
		if err != nil || first.FormName() != "payload_json" || first.Header.Get("Content-Type") != "application/json" {
			t.Fatal("missing JSON part")
		}
		var payload struct {
			Content     *string
			Attachments []struct {
				ID       int
				Filename string
			}
		}
		if json.NewDecoder(first).Decode(&payload) != nil || payload.Content != nil || len(payload.Attachments) != 1 ||
			payload.Attachments[0].ID != 0 || payload.Attachments[0].Filename != "Discodle-20260606-151200.png" {
			t.Fatal("attachment not declared, or text added")
		}
		file, err := form.NextPart()
		if err != nil || file.FormName() != "files[0]" || file.FileName() != "Discodle-20260606-151200.png" ||
			file.Header.Get("Content-Type") != "image/png" {
			t.Fatal("missing file part")
		}
		sent, _ := io.ReadAll(file)
		if _, err := form.NextPart(); err != io.EOF || !bytes.Equal(sent, testPicture) {
			t.Fatal("file bytes changed or extra parts sent")
		}
		reply := `{"id":"900","channel_id":"55","author":{"id":"9"},"attachments":[{"id":"7","filename":"Discodle-20260606-151200.png","url":"https://cdn.discordapp.com/attachments/55/7/x.png","content_type":"image/png","size":308}]}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	m, err := c.SendPicture("55", "Discodle-20260606-151200.png", testPicture)
	if err != nil || m.ID != "900" || len(m.Attachments) != 1 || calls != 1 {
		t.Fatal("picture message not returned")
	}
	// Rejected before any request: wrong type, a path, an oversize file.
	for _, bad := range []struct {
		channel, name string
		data          []byte
	}{
		{"x", "a.png", testPicture},
		{"55", "a.jpg", testPicture},
		{"55", "../a.png", testPicture},
		{"55", `a".png`, testPicture},
		{"55", "a b.png", testPicture},
		{"55", ".png", testPicture},
		{"55", "a.png", []byte("GIF89a")},
		{"55", "a.png", nil},
		{"55", "a.png", append(bytes.Clone(testPicture), make([]byte, MaxPicture)...)},
	} {
		if _, err := c.SendPicture(bad.channel, bad.name, bad.data); err == nil || calls != 1 {
			t.Fatal("invalid picture reached the network")
		}
	}
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		r.Body.Close()
		return &http.Response{StatusCode: 403, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"code":50013}`))}, nil
	})
	if _, err := c.SendPicture("55", "a.png", testPicture); !errors.Is(err, ErrDenied) {
		t.Fatal("missing permission not reported as denied")
	}
}
