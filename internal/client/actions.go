package client

import (
	"errors"
	"reflect"
	"unicode/utf16"
	"unicode/utf8"
)

// A successful vote is an acknowledgement, not a tally. Do not synthesize a
// vote count; call Message separately to read back the current state.
// https://docs.discord.food/resources/message#create-poll-vote
func (c *Client) Vote(channel, message string, ids []int) error {
	if !valid(channel) || !valid(message) || len(ids) > 10 {
		return ErrInvalid
	}
	path := "/channels/" + channel + "/polls/" + message + "/answers/@me"
	if ids == nil {
		ids = []int{}
	}
	seen := make(map[int]bool)
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return ErrInvalid
		}
		seen[id] = true
	}
	return c.request("PUT", path, map[string]any{"answer_ids": ids}, nil, true)
}

// The single-message GET is bot-only. A user can instead read the history
// window around an ID. If the target was deleted the server can still return
// its neighbors; never mistake a neighboring message for the requested one.
func (c *Client) Message(channel, message string) (Message, error) {
	if !valid(channel) || !valid(message) {
		return Message{}, ErrInvalid
	}
	var rows messageList
	if err := c.request("GET", "/channels/"+channel+"/messages?around="+message+"&limit=3", nil, &rows, true); err != nil {
		return Message{}, err
	}
	for _, m := range rows {
		if m.ID == message && (m.ChannelID == "" || m.ChannelID == channel) {
			return m, nil
		}
	}
	return Message{}, ErrDenied
}

var errControl = errors.New("This action is unavailable on Kindle.")

func (m Message) AppID() string {
	if m.Application != nil && m.Application.ID != "" {
		if m.ApplicationID != "" && m.ApplicationID != m.Application.ID {
			return ""
		}
		return m.Application.ID
	}
	if m.ApplicationID != "" {
		return m.ApplicationID
	}
	// Ordinary bot-authored messages may omit application_id. A webhook
	// author's ID, by contrast, is not a verified application identity.
	if m.Author.Bot && m.WebhookID == "" {
		return m.Author.ID
	}
	return ""
}

func controlID(s string) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 100
}

func (m Message) interactive() bool {
	return valid(m.ID) && valid(m.AppID()) && !m.Truncated && m.Flags&FlagHasSnapshot == 0 &&
		len(m.Snapshots) == 0 && (m.Reference == nil || m.Reference.Type == 0)
}

// Only enable a user-selected control from the original, current message.
// Unknown parent components and disabled ancestors are not actionable. An
// embedded URL, purchase SKU, forwarded snapshot or duplicated custom_id is
// never treated as a bot command.
func (m Message) CanInteract(control Component) bool {
	if !m.interactive() || !controlID(control.CustomID) || control.Disabled || control.URL != "" || control.SKU != "" {
		return false
	}
	switch control.Type {
	case 2:
		if control.Style < 1 || control.Style > 4 {
			return false
		}
	case 3:
		if len(control.Options) == 0 || len(control.Options) > 25 || control.MinValues < 0 || control.MinValues > max(control.MaxValues, 1) || control.MaxValues < 0 || control.MaxValues > 25 {
			return false
		}
	default:
		return false
	}
	matches := 0
	exact := false
	var walk func([]Component, int)
	walk = func(children []Component, depth int) {
		if depth > 8 {
			return
		}
		for _, node := range children {
			if node.CustomID == control.CustomID {
				matches++
				if reflect.DeepEqual(node, control) {
					exact = true
				}
			}
			if node.Disabled {
				continue
			}
			switch node.Type {
			case 1, 17:
				walk(node.Components, depth+1)
			case 9:
				if node.Accessory != nil {
					walk([]Component{*node.Accessory}, depth+1)
				}
			case 24:
				for _, item := range node.Items {
					walk(item.Components, depth+1)
				}
			}
		}
	}
	walk(m.Components, 0)
	return exact && matches == 1
}

// Interact submits the one control confirmed by the user. A 204 means only
// that Discord accepted the request, not that the app carried it out.
func (c *Client) Interact(guild, channel string, m Message, control Component, values []string) error {
	return c.interact(guild, channel, m, control, values, "", "")
}

func (c *Client) interact(guild, channel string, m Message, control Component, values []string, sessionID, nonce string) error {
	if !m.CanInteract(control) {
		return errControl
	}
	data := map[string]any{"component_type": control.Type, "custom_id": control.CustomID}
	if control.Type == 3 {
		if len(values) < control.MinValues || len(values) > max(control.MaxValues, 1) {
			return errControl
		}
		allowed := make(map[string]bool)
		for _, option := range control.Options {
			if !controlID(option.Value) || allowed[option.Value] {
				return errControl
			}
			allowed[option.Value] = true
		}
		for _, v := range values {
			if !allowed[v] {
				return errControl
			}
			delete(allowed, v)
		}
		if values == nil {
			values = []string{}
		}
		data["values"] = values
	} else if len(values) != 0 {
		return errControl
	}
	return c.interactionRequest(guild, channel, m, 3, data, sessionID, nonce)
}

// TextInputs supports text-only modal forms. It preserves the title of V2
// Label components and rejects partial submissions of unknown field types.
func (modal Modal) TextInputs() ([]Component, error) {
	if len(modal.Components) > 5 {
		return nil, errControl
	}
	var inputs []Component
	seen := make(map[string]bool)
	for _, row := range modal.Components {
		var in Component
		switch row.Type {
		case 1:
			if len(row.Components) != 1 {
				return nil, errControl
			}
			in = row.Components[0]
		case 18:
			if row.Component == nil {
				return nil, errControl
			}
			in = *row.Component
			if row.Label != "" {
				in.Label = row.Label
			}
			if row.Description != "" {
				in.Description = row.Description
			}
		case 10:
			continue
		default:
			return nil, errControl
		}
		if in.Type != 4 || row.Disabled || in.Disabled || in.Style < 1 || in.Style > 2 || !controlID(in.CustomID) || seen[in.CustomID] ||
			in.MinLength < 0 || in.MinLength > 4000 || in.MaxLength < 0 || in.MaxLength > 4000 || in.MaxLength > 0 && in.MinLength > in.MaxLength {
			return nil, errControl
		}
		seen[in.CustomID] = true
		inputs = append(inputs, in)
	}
	if len(inputs) == 0 {
		return nil, errControl
	}
	return inputs, nil
}

func (c *Client) SubmitModal(guild, channel string, m Message, modal Modal, fields map[string]string) error {
	return c.submitModal(guild, channel, m, modal, fields, "", "")
}

func (c *Client) submitModal(guild, channel string, m Message, modal Modal, fields map[string]string, sessionID, nonce string) error {
	if !m.interactive() || modal.ChannelID != channel || modal.GuildID != "" && modal.GuildID != guild ||
		modal.Application.ID != m.AppID() || !valid(modal.ID) || !controlID(modal.CustomID) {
		return errControl
	}
	inputs, err := modal.TextInputs()
	if err != nil || len(fields) != len(inputs) {
		return errControl
	}
	var rows []map[string]any
	for _, row := range modal.Components {
		if row.Type == 10 {
			continue
		}
		in := inputs[len(rows)]
		value, ok := fields[in.CustomID]
		if !ok || len(value) > 16000 || !utf8.ValidString(value) {
			return errControl
		}
		length := len(utf16.Encode([]rune(value)))
		if length == 0 && in.Required || length > 0 && length < in.MinLength || length > 4000 || in.MaxLength > 0 && length > in.MaxLength {
			return errControl
		}
		child := map[string]any{"type": 4, "custom_id": in.CustomID, "value": value}
		if in.ID > 0 {
			child["id"] = in.ID
		}
		entry := map[string]any{"type": row.Type}
		if row.ID > 0 {
			entry["id"] = row.ID
		}
		if row.Type == 1 {
			entry["components"] = []any{child}
		} else {
			entry["component"] = child
		}
		rows = append(rows, entry)
	}
	data := map[string]any{"id": modal.ID, "custom_id": modal.CustomID, "components": rows}
	return c.interactionRequest(guild, channel, m, 5, data, sessionID, nonce)
}

// https://docs.discord.food/interactions/receiving-and-responding#create-interaction
func (c *Client) interactionRequest(guild, channel string, m Message, kind int, data map[string]any, sessionID, nonce string) error {
	if guild == "dm" {
		guild = ""
	}
	if !valid(channel) || guild != "" && !valid(guild) || m.ChannelID != "" && channel != m.ChannelID || m.GuildID != "" && guild != m.GuildID {
		return errControl
	}
	body := map[string]any{"type": kind, "application_id": m.AppID(), "channel_id": channel, "data": data}
	if kind == 3 {
		body["message_id"] = m.ID
		body["message_flags"] = m.Flags
	}
	if guild != "" {
		body["guild_id"] = guild
	}
	if sessionID != "" {
		body["session_id"] = sessionID
	}
	if nonce != "" {
		body["nonce"] = nonce
	}
	return c.request("POST", "/interactions", body, nil, true)
}
