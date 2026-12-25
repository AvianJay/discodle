package client

import (
	"strconv"
	"time"
)

// Permission bits this reader acts on.
// https://docs.discord.food/topics/permissions
const (
	Administrator  = 1 << 3
	ViewChannel    = 1 << 10
	SendMessages   = 1 << 11
	ManageMessages = 1 << 13
	AttachFiles    = 1 << 15
	JoinVoice      = 1 << 20
	SpeakVoice     = 1 << 21
	SpeakFreely    = 1 << 25 // without holding a button
	UseCommands    = 1 << 31
	PinMessages    = 1 << 51
)

// Known is false for a DM, and for a list saved before 0.4.0.
func (i Item) Known() bool { return i.Permissions != "" || bool(i.Owner) }

// Can reports whether the account holds any of these permissions here. It
// decides which controls are offered; Discord decides whether they work.
func (i Item) Can(bits uint64) bool {
	held, err := strconv.ParseUint(i.Permissions, 10, 64)
	return bool(i.Owner) || err == nil && held&(bits|Administrator) != 0
}

// Edit replaces the text of the account's own post. People mentioned in the
// new text are not notified again.
func (c *Client) Edit(channel, message, text string, pings Pings) (Message, error) {
	if !valid(channel) || !valid(message) {
		return Message{}, ErrInvalid
	}
	if !fitsPost(text) {
		return Message{}, errLength
	}
	var m Message
	body := map[string]any{"content": text, "allowed_mentions": pings.wire()}
	if err := c.request("PATCH", "/channels/"+channel+"/messages/"+message, body, &m, true); err != nil {
		return Message{}, err
	}
	if m.ID != message {
		return Message{}, ErrInvalid
	}
	return m, nil
}

func (c *Client) Delete(channel, message string) error {
	if !valid(channel) || !valid(message) {
		return ErrInvalid
	}
	return c.request("DELETE", "/channels/"+channel+"/messages/"+message, nil, nil, true)
}

func (c *Client) Pin(channel, message string, on bool) error {
	if !valid(channel) || !valid(message) {
		return ErrInvalid
	}
	method := "PUT"
	if !on {
		method = "DELETE"
	}
	return c.request(method, "/channels/"+channel+"/messages/pins/"+message, nil, nil, true)
}

type Pinned struct {
	At      time.Time `json:"pinned_at"`
	Message Message   `json:"message"`
}

// Pins reads one batch, newest pin first. before is the time of the last pin
// already shown, or zero.
func (c *Client) Pins(channel string, before time.Time) (list []Pinned, more bool, err error) {
	if !valid(channel) {
		return nil, false, ErrInvalid
	}
	path := "/channels/" + channel + "/messages/pins?limit=" + strconv.Itoa(Batch)
	if !before.IsZero() {
		path += "&before=" + before.UTC().Format("2006-01-02T15:04:05.999999Z")
	}
	var reply struct {
		Items []Pinned `json:"items"`
		More  bool     `json:"has_more"`
	}
	if err := c.request("GET", path, nil, &reply, true); err != nil {
		return nil, false, err
	}
	if len(reply.Items) > Batch {
		return nil, false, ErrLarge
	}
	for i := range reply.Items {
		m := &reply.Items[i].Message
		if !valid(m.ID) || m.ChannelID != "" && m.ChannelID != channel {
			return nil, false, ErrInvalid
		}
		m.Pinned = true
	}
	return reply.Items, reply.More, nil
}

// Typing shows the account as typing for about ten seconds.
func (c *Client) Typing(channel string) error {
	if !valid(channel) {
		return ErrInvalid
	}
	return c.request("POST", "/channels/"+channel+"/typing", nil, nil, true)
}

// Created is when an account, channel, server or post came to be. Discord
// counts from 2015 in the upper bits of every ID.
func Created(id string) time.Time {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil || n < 1<<22 {
		return time.Time{}
	}
	return time.UnixMilli(int64(n>>22) + 1420070400000)
}
