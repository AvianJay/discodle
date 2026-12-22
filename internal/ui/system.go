package ui

import (
	"strings"
	"time"

	"discodle/internal/client"
)

// systemLabel says what a post stands for when it is not something a person
// wrote. The author's name stands above it, so it starts with the verb.
// https://docs.discord.food/resources/message#message-type
func systemLabel(m client.Message) string {
	if label := knownSystem(&m); label != "" || ordinary(m.Type) {
		return label
	}
	return trf("Unsupported message type %d", m.Type)
}

// Posts with text of their own: written, a reply, or a command's answer.
func ordinary(kind int) bool { return kind == 0 || kind == 19 || kind == 20 || kind == 23 }

func knownSystem(m *client.Message) string {
	named := func(plain, with string) string {
		if s := strings.Join(strings.Fields(m.Content), " "); s != "" {
			return trf(with, s)
		}
		return tr(plain)
	}
	target := tr("a member")
	if len(m.Mentions) > 0 {
		target = m.Mentions[0].Display()
	}
	switch m.Type {
	case 1:
		return trf("Added %s", target)
	case 2:
		if len(m.Mentions) > 0 && m.Mentions[0].ID == m.Author.ID {
			return tr("Left the group")
		}
		return trf("Removed %s", target)
	case 3:
		return callLabel(m)
	case 4:
		return named("Removed the group name", "Changed the name to %s")
	case 5:
		return tr("Updated the channel icon")
	case 6:
		return tr("Pinned a message")
	case 7:
		return tr("Joined the server")
	case 8:
		return tr("Boosted the server")
	case 9, 10, 11:
		return trf("Boosted the server · Level %d", m.Type-8)
	case 12:
		return named("Following a channel", "Updates from %s will show up here")
	case 14, 15, 16, 17:
		return tr("Server discovery update")
	case 18:
		name := m.Content
		if m.Thread != nil && m.Thread.Name != "" {
			name = m.Thread.Name
		}
		if name == "" {
			return tr("Started a thread")
		}
		return trf("Started thread · %s", name)
	case 21:
		return tr("Thread starter")
	case 22:
		return tr("Invite reminder")
	case 24:
		return tr("Auto-moderation action")
	case 25, 26, 32:
		return tr("Subscription update")
	case 27:
		return named("Stage started", "Started the stage %s")
	case 28:
		return named("Stage ended", "Ended the stage %s")
	case 29:
		return tr("Is now a speaker")
	case 30:
		return tr("Asked to speak")
	case 31:
		return named("Stage topic changed", "Changed the stage topic to %s")
	case 36, 37, 38, 39:
		return tr("Server safety update")
	case 35, 41, 48, 64:
		return tr("Sent a gift")
	case 44:
		return tr("Purchase notification")
	case 46:
		return tr("Poll results")
	case 47:
		return tr("Discord changelog")
	case 52, 53, 54:
		return tr("Answered a request to join")
	case 58, 59, 60, 61, 62:
		return tr("Moderation action")
	case 65:
		return tr("Started a voice hangout")
	case 67:
		return tr("Accepted your friend request")
	}
	return ""
}

// systemDetail is the rest of such a post, unless the label contains it.
func systemDetail(m client.Message) string {
	switch m.Type {
	case 4, 8, 9, 10, 11, 12, 18, 27, 28, 31, 36, 52, 53, 54:
		return ""
	}
	return m.Content
}

func callLabel(m *client.Message) string {
	if m.Call == nil || m.Call.Ended == nil {
		return tr("Started a call")
	}
	took := lasting(m.Call.Ended.Sub(m.Timestamp))
	if len(m.Call.Participants) < 2 {
		return trf("Called, and nobody answered · %s", took)
	}
	return trf("Call ended · %s", took)
}

func lasting(d time.Duration) string {
	switch {
	case d < time.Minute:
		return trf("%d s", max(1, int(d.Seconds())))
	case d < time.Hour:
		return trf("%d min", int(d.Minutes()))
	}
	return trf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
}

// messageText is a post in one line: for lists, previews and quotations.
func messageText(m client.Message) string {
	if label := knownSystem(&m); label != "" {
		return label
	}
	if m.Content != "" && m.Flags&client.FlagComponentsV2 == 0 {
		return conceal(m.Content, false)
	}
	if m.Poll != nil {
		return trf("Poll · %s", conceal(m.Poll.Question.Text, false))
	}
	if m.Flags&client.FlagHasSnapshot != 0 || len(m.Snapshots) > 0 {
		return tr("Forwarded message")
	}
	if p := activity(&m); p != nil {
		return p.kind + " · " + p.title
	}
	if m.Flags&client.FlagLoading != 0 {
		return trf("%s is thinking…", m.Author.Display())
	}
	if len(m.Components) > 0 || m.Flags&client.FlagComponentsV2 != 0 {
		return tr("Interactive message")
	}
	if len(m.Embeds) > 0 && !m.Embeds[0].Sensitive() && !spoilerLink(m.Content) && m.Flags&client.FlagSuppressEmbeds == 0 {
		e := m.Embeds[0]
		for _, s := range []string{e.Title, e.Description, linkHost(e.URL)} {
			if s != "" {
				return trf("Preview · %s", conceal(s, false))
			}
		}
		return tr("Link preview")
	}
	if len(m.Attachments) > 0 {
		f := m.Attachments[0]
		switch {
		case m.Flags&client.FlagVoice != 0:
			return trf("Voice message · %s", seconds(f.Duration))
		case f.Hidden():
			return tr("Spoiler attachment")
		}
		return f.Filename
	}
	if len(m.Stickers) > 0 {
		return trf("Sticker · %s", m.Stickers[0].Name)
	}
	if label := systemLabel(m); label != "" {
		return label
	}
	return tr("Open this message in Discord")
}
