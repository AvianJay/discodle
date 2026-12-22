package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/textproto"
	"regexp"
	"time"
)

// MaxPicture bounds one outgoing file. A full-screen capture is about a
// tenth of a megabyte; Discord documents a default limit of 20 MiB per file.
const MaxPicture = 4 << 20

var ErrPicture = errors.New("Not a PNG picture under 4 MB.")

var pictureName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}\.png$`)

// SendPicture posts one PNG as a message with no text. The bytes go to the
// API host in a single multipart request, as Discord documents for message
// attachments. No upload URL is requested and no other host is contacted.
// The caller chooses the file; nothing here reads the device.
func (c *Client) SendPicture(channel, name string, data []byte) (Message, error) {
	if !valid(channel) {
		return Message{}, ErrInvalid
	}
	if !pictureName.MatchString(name) || len(data) > MaxPicture || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return Message{}, ErrPicture
	}
	payload, err := json.Marshal(map[string]any{"attachments": []map[string]any{{"id": 0, "filename": name}}})
	if err != nil {
		return Message{}, ErrInvalid
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, part := range []struct {
		disposition, kind string
		data              []byte
	}{
		{`form-data; name="payload_json"`, "application/json", payload},
		{`form-data; name="files[0]"; filename="` + name + `"`, "image/png", data},
	} {
		w, err := form.CreatePart(textproto.MIMEHeader{"Content-Disposition": {part.disposition}, "Content-Type": {part.kind}})
		if err != nil {
			return Message{}, ErrInvalid
		}
		w.Write(part.data)
	}
	if form.Close() != nil {
		return Message{}, ErrInvalid
	}
	var m Message
	// A slow link needs longer than a JSON call, but still not forever.
	if err := c.exchange("POST", "/channels/"+channel+"/messages", form.FormDataContentType(), body.Bytes(), &m, true, 90*time.Second); err != nil {
		return Message{}, err
	}
	if !valid(m.ID) {
		return Message{}, ErrInvalid
	}
	return m, nil
}
