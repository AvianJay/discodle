package client

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"time"

	"github.com/gorilla/websocket"
)

// Form responses arrive as user Gateway events, not in the REST acknowledgement.
// This optional connection is deliberately shorter than one heartbeat period.
// It never runs in the background, reconnects, logs packets or replays actions.
type gatewayFrame struct {
	Op int
	T  string
	D  json.RawMessage
}

var errGateway = errors.New("Cannot listen for a form. Nothing sent.")
var errNoForm = errors.New("Action sent. No matching form received.")

func matchingModal(frame gatewayFrame, app, channel, guild, nonce string) (*Modal, bool) {
	if frame.Op != 0 || frame.T != "INTERACTION_MODAL_CREATE" || !fitsWireBudget(frame.D) {
		return nil, false
	}
	var m Modal
	if json.Unmarshal(frame.D, &m) != nil || m.Application.ID != app || m.ChannelID != channel || m.Nonce != nonce || nonce == "" || !valid(m.ID) || m.CustomID == "" || m.GuildID != "" && m.GuildID != guild {
		return nil, false
	}
	return &m, true
}

func (c *Client) InteractForForm(guild, channel string, m Message, control Component, values []string) (*Modal, error) {
	if c.token == "" {
		return nil, ErrExpired
	}
	if !m.CanInteract(control) {
		return nil, ErrDenied
	}
	if time.Now().Before(c.waitUntil) {
		return nil, c.throttled()
	}
	if !c.reachable() {
		return nil, ErrNoNetwork
	}
	ctx := c.jobContext()
	dial := websocket.Dialer{HandshakeTimeout: 6 * time.Second, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	conn, resp, err := dial.DialContext(ctx, "wss://gateway.discord.gg/?v=10&encoding=json", nil)
	if err != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		return nil, errGateway
	}
	defer conn.Close()
	// Closing the socket is the only way to end a read when the user leaves.
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	conn.SetReadLimit(3 << 20)
	deadline := time.Now().Add(7 * time.Second)
	conn.SetReadDeadline(deadline)
	conn.SetWriteDeadline(deadline)
	var frame gatewayFrame
	var hello struct {
		Interval int `json:"heartbeat_interval"`
	}
	if conn.ReadJSON(&frame) != nil || frame.Op != 10 || json.Unmarshal(frame.D, &hello) != nil || hello.Interval < 32000 {
		return nil, errGateway
	}
	identify := map[string]any{"op": 2, "d": map[string]any{"token": c.token, "properties": json.RawMessage(clientIdentity), "compress": false, "large_threshold": 50}}
	if conn.WriteJSON(identify) != nil {
		return nil, errGateway
	}
	var ready struct {
		Session string `json:"session_id"`
	}
	frame = gatewayFrame{}
	if conn.ReadJSON(&frame) != nil || frame.Op != 0 || frame.T != "READY" || json.Unmarshal(frame.D, &ready) != nil || ready.Session == "" {
		return nil, errGateway
	}
	frame = gatewayFrame{}
	nonce := Nonce()
	if err := c.Interact(guild, channel, m, control, values, ready.Session, nonce); err != nil {
		return nil, err
	}
	conn.SetReadDeadline(time.Now().Add(6 * time.Second))
	accepted := false
	for range 48 {
		var next gatewayFrame
		if conn.ReadJSON(&next) != nil || next.Op == 7 || next.Op == 9 {
			break
		}
		if form, ok := matchingModal(next, m.AppID(), channel, guild, nonce); ok {
			return form, nil
		}
		if next.T == "INTERACTION_SUCCESS" || next.T == "INTERACTION_FAILURE" {
			var event struct{ Nonce string }
			if json.Unmarshal(next.D, &event) == nil && event.Nonce == nonce {
				if next.T == "INTERACTION_FAILURE" {
					return nil, errors.New("The application rejected this action.")
				}
				// Delivery and modal creation are separate events. Keep the
				// original read deadline if their order is reversed.
				accepted = true
			}
		}
	}
	if accepted {
		return nil, nil
	}
	return nil, errNoForm
}
