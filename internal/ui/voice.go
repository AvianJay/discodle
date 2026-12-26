package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"discodle/internal/audio"
	"discodle/internal/call"
	"discodle/internal/client"
)

// Voice channels. The call package runs a call; this file starts it, shows
// its state and draws its controls. A call lives as long as the reader is on
// screen: covering or closing the window ends it, and with it the microphone.

// Outlet is what the device can do with sound; see kindle/audio.
type Outlet interface {
	call.Outlet
	Microphone() bool
	Awake(on bool)
	// Headsets lists what the device is paired with. Choose names the one to
	// use the next time, or the only one for the length of a call.
	Headsets() []audio.Headset
	Choose(id string, only bool)
}

// talk is a running call. See call.Call.
type talk interface {
	Attach(call.Gateway)
	Changed() <-chan struct{}
	Done() <-chan struct{}
	Status() call.Status
	Leave()
	Move(guild, channel string)
	Mute(bool)
	Deafen(bool)
	Microphone(bool)
	Hold(bool)
	Set(call.Settings)
	Retry()
	Reopen()
}

// roster is who is in which voice channel. See client.Voices.
type roster interface {
	call.Gateway
	In(guild string) []client.VoiceState
	Changed() <-chan struct{}
	Name(guild string, users []string)
}

// voicePrefs are saved. Their zero values are the defaults.
type voicePrefs struct {
	Volume  int    `json:",omitempty"` // in percent, 0 for 100
	Hold    bool   `json:",omitempty"` // talk only while a button is held
	Ear     int    `json:",omitempty"` // -1 to 1: how soft a voice may be
	Headset string `json:",omitempty"` // the favourite one
}

type voiceState struct {
	call         talk
	status       call.Status // the latest
	server, room client.Item // where the call is
	over         string      // how the last call ended, until that was read
	ending       <-chan struct{}

	// The page can show another channel than the one of the call.
	atServer, at client.Item
	back         string
	page         int

	headsets []audio.Headset // as they were when last looked at
	list     int             // the page of them on screen
	lister   string          // where it leads back to

	heard   map[string]time.Time // when somebody spoke last, "" for this account
	state   string               // what the screen shows; see voiceKeys
	people  string
	painted time.Time
	due     <-chan time.Time
	asked   map[string]time.Time // when somebody's name was asked for
	holding func(bool)           // the control under the finger
}

const (
	// A mark stays for a moment, and marks change together. Speech has many
	// short pauses, and every change is a flicker on E-Ink.
	markTime = 1500 * time.Millisecond
	markPace = 1200 * time.Millisecond
	// The list of channels is calmer still.
	listPace = 3 * time.Second
	askAgain = time.Minute // for a name that did not come

	barSpace  = 98 // taken from a page that shows the bar of the call
	barHeight = 84
	peopleTop = 356
	peopleRow = 104
	mostVoice = 200
	voiceStep = 20
)

func (p voicePrefs) volume() int {
	if p.Volume == 0 {
		return 100
	}
	return p.Volume
}

func (a *App) roster() roster {
	if a.live.stream == nil {
		return nil
	}
	return a.live.stream.Voices()
}

// calling is true if the account is in this channel through this device.
func (a *App) calling(channel string) bool {
	return a.voice.call != nil && a.voice.room.ID == channel
}

// voiceSettings follow the preferences and what the channel allows.
func (a *App) voiceSettings() call.Settings {
	p := a.db.Voice
	s := call.Settings{Volume: p.volume(), Sensitivity: 1 + p.Ear}
	if a.mustHold() {
		s.Mode = audio.Push
	}
	return s
}

func (a *App) mustHold() bool {
	room := a.voice.room
	return a.db.Voice.Hold || room.Known() && !room.Can(client.SpeakFreely)
}

func (a *App) applyVoice() {
	if a.voice.call != nil {
		a.voice.call.Set(a.voiceSettings())
	}
	a.planLiveSave()
}

// callIn notes the channel of the call, and what this account may do there.
// The microphone never stays open where the page says that nobody can hear it.
func (a *App) callIn(room client.Item) {
	v := &a.voice
	if v.room = room; v.call == nil {
		return
	}
	v.call.Set(a.voiceSettings())
	if v.status.Microphone && !a.mayTalk() {
		v.call.Microphone(false)
	}
}

// openVoice shows a voice channel without joining it.
func (a *App) openVoice(server, room client.Item) {
	v := &a.voice
	switch {
	case a.screen == "call":
	case a.screen == "messages" && a.room.Voice:
		v.back = "channels" // Its posts lead back here; see backToRooms.
	default:
		v.back = a.screen
	}
	a.searching = false
	v.atServer, v.at, v.page = server, room, 0
	a.findHeadsets()
	a.move("call")
}

func (a *App) join() {
	v := &a.voice
	v.over = ""
	v.server, v.heard = v.atServer, map[string]time.Time{}
	a.callIn(v.at)
	if v.call != nil {
		v.call.Move(v.server.ID, v.room.ID)
		v.status = v.call.Status()
		return
	}
	// Without a connection the call waits for the next one; see LiveEvents.
	var gate call.Gateway
	if r := a.roster(); r != nil {
		gate = r
	} else {
		a.live.autoConnect, a.live.stopped = true, false
	}
	v.call = a.startCall(gate, v.server.ID, v.room.ID, call.Options{Agent: client.Agent, Outlet: a.Outlet,
		Awake: a.Outlet.Awake, Settings: a.voiceSettings()})
	v.status = v.call.Status()
}

// hangUp ends the call. The microphone is closed when it returns.
func (a *App) hangUp() {
	v := &a.voice
	if v.call == nil {
		return
	}
	v.call.Leave()
	v.ending = v.call.Done()
	v.call, v.status, v.holding = nil, call.Status{}, nil
}

// AwaitCallEnd is for the end of the program. It waits until the headphones
// were given back to the Kindle after the last call.
func (a *App) AwaitCallEnd(limit time.Duration) {
	if a.voice.ending == nil {
		return
	}
	select {
	case <-a.voice.ending:
	case <-time.After(limit):
	}
}

// HeadsetButton mutes, or opens the microphone again.
func (a *App) HeadsetButton() bool {
	v := &a.voice
	if v.call == nil || !v.status.Microphone {
		return false
	}
	v.call.Mute(!v.status.Muted)
	return a.OnCall()
}

// CallChanged, VoicesChanged and CallDue are what the event loop waits for.
func (a *App) CallChanged() <-chan struct{} {
	if a.voice.call == nil {
		return nil
	}
	return a.voice.call.Changed()
}

func (a *App) VoicesChanged() <-chan struct{} {
	if r := a.roster(); r != nil && !a.hidden {
		return r.Changed()
	}
	return nil
}

// OnCall takes in a new state of the call. It returns true if that has to be
// drawn now. Who speaks can wait for CallDue.
func (a *App) OnCall() bool {
	v := &a.voice
	if v.call == nil {
		return false
	}
	before, now := v.status, time.Now()
	v.status = v.call.Status()
	for _, id := range append(before.Speaking, v.status.Speaking...) {
		v.heard[id] = now
	}
	if before.Talking || v.status.Talking {
		v.heard[""] = now
	}
	if before.Sound != v.status.Sound {
		a.findHeadsets()
	}
	if v.status.Channel != v.room.ID {
		// Somebody moved this account.
		room := client.Item{ID: v.status.Channel, Name: tr("Voice channel"), Voice: true}
		if _, row, ok := a.roomNamed(v.status.Channel); ok {
			room = row
		}
		a.callIn(room)
		if a.screen == "call" {
			v.at = v.room
		}
	}
	if v.status.Phase == call.Ended {
		v.over = problemText(v.status.Problem)
		if d := v.status.Detail; d != "" && v.over != "" {
			v.over = tr(v.over) + "  ·  " + d
		}
		v.ending = v.call.Done()
		v.call, v.status, v.holding = nil, call.Status{}, nil
	}
	state, _ := a.voiceKeys()
	return !a.hidden && state != v.state
}

// OnVoices asks for the names of people that Discord only gave a number for.
func (a *App) OnVoices() bool {
	r, guild := a.roster(), a.voiceGuild()
	if r == nil || guild == "" {
		return false
	}
	var unknown []string
	now := time.Now()
	for _, s := range r.In(guild) {
		if id := s.User.ID; s.User.Display() == "" && now.Sub(a.voice.asked[id]) > askAgain && len(unknown) < 100 {
			if a.voice.asked == nil {
				a.voice.asked = map[string]time.Time{}
			}
			a.voice.asked[id] = now
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		r.Name(guild, unknown)
	}
	return false
}

// voiceGuild is the server whose voice channels are on screen.
func (a *App) voiceGuild() string {
	switch a.screen {
	case "call":
		return a.voice.atServer.ID
	case "channels":
		if slices.ContainsFunc(a.db.Rooms[a.server.ID], func(r client.Item) bool { return r.Voice }) {
			return a.server.ID
		}
	}
	return ""
}

func (a *App) speaks(id string, now time.Time) bool {
	v := &a.voice
	if id == a.db.AccountID {
		return v.status.Talking || now.Sub(v.heard[""]) < markTime
	}
	return slices.Contains(v.status.Speaking, id) || now.Sub(v.heard[id]) < markTime
}

// voiceKeys describe all that the page shows about calls. The page is drawn
// again when they change: at once for the state, a little later for people.
func (a *App) voiceKeys() (state, people string) {
	v, s := &a.voice, a.voice.status
	if a.barShown() {
		state = fmt.Sprint(a.barText(), s.Microphone, s.Muted)
	}
	switch a.screen {
	case "call":
		state = fmt.Sprint(v.over, a.calling(v.at.ID), a.live.connected, s.Phase, s.Sound, s.Trouble, s.Muted, s.Deaf, s.Silenced, s.Microphone, v.headsets)
		now := time.Now()
		var b strings.Builder
		for _, p := range a.peopleIn(v.atServer.ID, v.at.ID) {
			fmt.Fprint(&b, p.User.ID, p.User.Display(), p.Silent(), p.Deafened(), a.calling(v.at.ID) && a.speaks(p.User.ID, now), " ")
		}
		people = fmt.Sprint(b.String(), s.Private, s.Locked, s.Ping)
	case "headsets":
		state = fmt.Sprint(v.headsets, v.call != nil, s.Sound, s.Trouble)
	case "channels":
		var b strings.Builder
		if guild := a.voiceGuild(); guild != "" && !a.searching {
			for _, p := range a.peopleIn(guild, "") {
				fmt.Fprint(&b, p.Channel, p.User.Display(), " ")
			}
		}
		people = b.String()
	}
	return state, people
}

// peopleIn lists who is in one voice channel, or in any of a server.
func (a *App) peopleIn(guild, channel string) []client.VoiceState {
	r := a.roster()
	if r == nil {
		return nil
	}
	return slices.DeleteFunc(r.In(guild), func(s client.VoiceState) bool { return channel != "" && s.Channel != channel })
}

// CallDue fires when marks or lists have to be drawn again, and never while
// they are right.
func (a *App) CallDue() <-chan time.Time {
	v := &a.voice
	if a.hidden || a.screen != "call" && a.screen != "channels" {
		v.due = nil
		return nil
	}
	if v.due == nil {
		_, people := a.voiceKeys()
		pace, now := markPace, time.Now()
		if a.screen == "channels" {
			pace = listPace
		}
		wait := time.Duration(-1)
		if people != v.people {
			wait = 50 * time.Millisecond
		} else if a.screen == "call" && a.calling(v.at.ID) {
			for id, last := range v.heard {
				talking := id == "" && v.status.Talking || slices.Contains(v.status.Speaking, id)
				if left := markTime - now.Sub(last); !talking && left > 0 && (wait < 0 || left < wait) {
					wait = left + 10*time.Millisecond
				}
			}
		}
		if wait < 0 {
			return nil
		}
		v.due = time.After(max(wait, pace-now.Sub(v.painted)))
	}
	return v.due
}

func (a *App) FlushCall() bool {
	v := &a.voice
	v.due = nil
	state, people := a.voiceKeys()
	return state != v.state || people != v.people
}

// Press and Release serve held controls and mark the start and end of a drag.
func (a *App) Press(x, y int) bool {
	a.paging.armed = !a.hidden && a.task == nil && a.held == nil && a.field == "" && y >= 148 && y < a.paging.bottom &&
		(a.paging.left != nil || a.paging.right != nil)
	if a.hidden || a.task != nil && a.task.kind != reads {
		return false
	}
	for _, b := range a.buttons {
		if x >= b.r.Min.X && x < b.r.Max.X && y >= b.r.Min.Y && y < b.r.Max.Y {
			if b.hold == nil {
				return false
			}
			a.voice.holding = b.hold
			b.hold(true)
			return true
		}
	}
	return false
}

func (a *App) Release() bool {
	a.paging.armed = false
	hold := a.voice.holding
	a.voice.holding = nil
	if hold == nil {
		return false
	}
	hold(false)
	return true
}

// problemText is translated when it is shown.
func problemText(p call.Problem) string {
	switch p {
	case call.NoAnswer:
		return "Could not join. The channel may be full."
	case call.Removed:
		return "You were removed from the voice channel."
	case call.Elsewhere:
		return "Your account joined a call on another device."
	case call.Refused:
		return "The voice server refused the connection."
	case call.Unreachable:
		return "The voice server could not be reached."
	}
	return ""
}

func (a *App) connectionLine() string {
	s := a.voice.status
	switch s.Phase {
	case call.Joining:
		if !a.live.connected {
			return tr("Waiting for the connection to Discord…")
		}
		return tr("Asking Discord to join…")
	case call.Connecting:
		return tr("Connecting to the voice server…")
	case call.Interrupted:
		if s.Detail != "" {
			return tr("Connection lost. Trying again…") + "  ·  " + s.Detail
		}
		return tr("Connection lost. Trying again…")
	}
	line := tr("Connected")
	if s.Ping > 0 {
		line += fmt.Sprintf("  ·  %d ms", s.Ping.Milliseconds())
	}
	switch {
	case s.Private:
		line += "  ·  " + tr("End-to-end encrypted")
	case s.Locked:
		line += "  ·  " + tr("Setting up encryption…")
	}
	return line
}

func (a *App) soundLine() string {
	s := a.voice.status
	h, _ := a.headset()
	switch s.Sound {
	case call.Playing:
		if h.Connected {
			return h.Name + "  ·  " + tr("Connected")
		}
		return tr("Headphones connected")
	case call.WithVoice:
		if h.Connected {
			return h.Name + "  ·  " + tr("Telephone quality")
		}
		return tr("Headset connected, like for a phone call")
	case call.Broken:
		switch {
		case errors.Is(s.Trouble, audio.ErrOff):
			return tr("Bluetooth is off. Turn it on in Quick Settings.")
		case errors.Is(s.Trouble, audio.ErrLost):
			return tr("The headphones are gone. Looking for them…")
		case errors.Is(s.Trouble, audio.ErrUnsupported):
			return tr("This device cannot play the sound.")
		}
		return tr("No headphones found. Turn them on.")
	}
	switch {
	case h.Connected:
		return tr("Switching…")
	case a.choosesHeadset():
		return tr("Connecting the headphones. This takes some seconds…")
	}
	return tr("Looking for headphones…")
}

func (a *App) mayTalk() bool {
	room := a.voice.room
	return a.Outlet != nil && a.Outlet.Microphone() && (!room.Known() || room.Can(client.SpeakVoice))
}

func (a *App) microphoneLine() string {
	s := a.voice.status
	room := a.voice.room
	switch {
	case a.Outlet != nil && !a.Outlet.Microphone():
		return tr("Listening only. This Kindle cannot use a microphone.")
	case room.Known() && !room.Can(client.SpeakVoice):
		return tr("Listening only. You may not speak in this channel.")
	case !s.Microphone && errors.Is(s.Trouble, audio.ErrBusy):
		return tr("No microphone while VoiceView uses Bluetooth.")
	case !s.Microphone && errors.Is(s.Trouble, audio.ErrNoMicrophone):
		return tr("No microphone found on this headset.")
	case !s.Microphone:
		return tr("Microphone off")
	case s.Silenced && room.Stage:
		return tr("You are in the audience. Nobody hears you.")
	case s.Silenced:
		return tr("The server muted you.")
	case s.Deaf:
		return tr("Deafened. The microphone is closed.")
	case s.Muted:
		return tr("Muted. The microphone is closed.")
	case a.mustHold():
		return tr("Microphone ready. Hold the button to talk.")
	}
	return tr("Microphone on. Others hear you when you speak.")
}

func (a *App) callView() {
	v := &a.voice
	here := a.calling(v.at.ID)
	a.exit("back", 62, 73, 56, func() { a.move(v.back) })
	a.icon("speaker", 163, 73, 60, secondary)
	a.text(226, 70, -41, a.fit(v.at.Name, -41, 590))
	kind := tr("Voice channel")
	if v.at.Stage {
		kind = tr("Stage channel")
	}
	a.label(227, 111, 27, a.fit(v.atServer.Name+"  ·  "+kind, 27, 602), secondary)
	if _, _, listed := a.roomNamed(v.at.ID); listed {
		a.tool("chat", 895, 73, 47, a.openVoiceChat)
	}
	a.tool("settings", 1005, 73, 48, func() { a.move("voiceSet") })
	a.fill(0, 145, Width, 2, light)

	fact := func(y int, icon, text string) {
		a.icon(icon, 74, y+28, 40, black)
		a.label(120, y+39, 31, a.fit(text, 31, 890), black)
	}
	// The line about the headphones leads to the list of them.
	headphones := func(y int, text string, again func()) {
		a.icon("headphones", 74, y+28, 40, black)
		width, end := 890, 1040
		if again != nil {
			width, end = 780, 930
			a.icon("sync", 1002, y+28, 38, black)
			a.hit(end, y-10, 142, 76, again)
		}
		if a.choosesHeadset() {
			if again == nil {
				width = 830
				a.icon("forward", 1002, y+28, 34, secondary)
			}
			a.hit(32, y-10, end-32, 76, a.openHeadsets)
		}
		a.label(120, y+39, 31, a.fit(text, 31, width), black)
	}
	people := a.peopleIn(v.atServer.ID, v.at.ID)
	floor := 1226
	if here {
		var again func()
		if v.status.Sound == call.Broken {
			again = v.call.Retry
		}
		fact(161, "bolt", a.connectionLine())
		headphones(217, a.soundLine(), again)
		fact(273, "voice", a.microphoneLine())
		floor = a.callControls(floor)
	} else {
		count := tr("Nobody is here right now.")
		if n := len(people); n == 1 {
			count = tr("1 person is here.")
		} else if n > 1 {
			count = trf("%d people are here.", n)
		}
		if v.at.Limit > 0 {
			count += "  ·  " + trf("Room for %d", v.at.Limit)
		}
		fact(161, "user", count)
		if v.over != "" {
			fact(217, "phone", tr(v.over))
		} else {
			fact(217, "voice", tr("Your microphone stays off until you turn it on."))
		}
		if a.choosesHeadset() {
			headphones(273, a.headsetLine(), nil)
		}
		a.lobby()
	}
	a.fill(margin, 342, space, 2, light)
	a.drawPeople(people, here, floor)
}

// lobby is the way in, or the reason why there is none.
func (a *App) lobby() {
	v := &a.voice
	label, run := tr("Join and listen"), a.join
	if v.call != nil {
		label = tr("Move the call here")
	}
	hint := tr("Leaving this app ends the call.")
	switch {
	case a.Outlet == nil:
		run, hint = nil, tr("This device cannot play the sound.")
	case v.at.Known() && !v.at.Can(client.JoinVoice):
		run, hint = nil, tr("You may not join this channel.")
	case a.db.NoLive:
		label, run = tr("Turn on live updates"), func() { a.setLiveEnabled(true) }
		hint = tr("Voice channels need live updates.")
	}
	if run != nil {
		a.pill(margin, 1240, space, 110, label, true, run)
	}
	if a.feedback() != "" {
		a.noticeAt(536, 1402, space)
		return
	}
	a.center(536, 1402, 29, a.fit(hint, 29, space), secondary)
}

// callControls draws the lower part of the page and returns where it begins.
func (a *App) callControls(floor int) int {
	v, s := &a.voice, a.voice.status
	knob := func(cx int, icon, caption string, dark bool, run func()) {
		bg, fg := uint8(mist), uint8(black)
		switch {
		case dark:
			bg, fg = black, white
		case run == nil:
			fg = faint
		}
		a.round(cx-58, 1246, 116, 116, 58, bg)
		a.icon(icon, cx, 1304, 56, fg)
		a.center(cx, 1404, 27, a.fit(caption, 27, 240), secondary)
		a.hit(cx-118, 1236, 236, 190, run)
		if run != nil {
			a.flag(free)
		}
	}
	type control struct {
		icon, caption string
		dark          bool
		run           func()
	}
	row := []control{{"voiceOff", tr("Use microphone"), false, func() { v.call.Microphone(true) }}}
	switch {
	case !a.mayTalk():
		row[0].run = nil
	case s.Microphone && s.Muted:
		row[0] = control{"voiceOff", tr("Unmute"), false, func() { v.call.Mute(false) }}
	case s.Microphone:
		row[0] = control{"voice", tr("Mute"), true, func() { v.call.Mute(true) }}
	}
	if s.Microphone {
		row = append(row, control{"speaker", tr("Only listen"), false, func() { v.call.Microphone(false) }})
	}
	if s.Deaf {
		row = append(row, control{"headphonesOff", tr("Undeafen"), true, func() { v.call.Deafen(false) }})
	} else {
		row = append(row, control{"headphones", tr("Deafen"), false, func() { v.call.Deafen(true) }})
	}
	row = append(row, control{"phone", tr("Leave"), true, a.hangUp})
	for i, c := range row {
		run := c.run
		if run != nil {
			run = func() { c.run(); a.OnCall() }
		}
		knob(margin+(2*i+1)*space/(2*len(row)), c.icon, c.caption, c.dark, run)
	}

	if s.Microphone && a.mustHold() {
		held := v.holding != nil
		label, bg, fg := tr("Hold to talk"), uint8(mist), uint8(black)
		if held {
			label, bg, fg = tr("Talking"), black, white
		}
		a.round(margin, floor-116, space, 108, 54, bg)
		a.center(536, floor-50, -35, label, fg)
		a.holdable(margin, floor-120, space, 116, v.call.Hold)
		floor -= 128
	}

	// Ten steps, the fifth of them as loud as it was sent.
	volume := a.db.Voice.volume()
	step := func(by int) func() {
		to := min(max(volume+by, voiceStep), mostVoice)
		if to == volume {
			return nil
		}
		return func() {
			a.db.Voice.Volume = to
			a.applyVoice()
		}
	}
	cy := floor - 52
	a.icon("speaker", 74, cy, 44, black)
	a.tool("minus", 171, cy, 48, step(-voiceStep))
	for i := range mostVoice / voiceStep {
		tone := uint8(black)
		if (i+1)*voiceStep > volume {
			tone = light
		}
		h := 18 + 3*i
		a.round(240+i*62, cy-h/2, 50, h, 8, tone)
	}
	a.tool("plus", 912, cy, 48, step(voiceStep))
	label := fmt.Sprintf("%d%%", volume)
	a.label(1030-a.width(label, 27), cy+10, 27, label, secondary)
	return floor - 104
}

// holdable registers a control that works as long as a finger is on it.
func (a *App) holdable(x, y, w, h int, hold func(bool)) {
	a.hit(x, y, w, h, func() {})
	a.buttons[len(a.buttons)-1].hold = hold
}

func (a *App) drawPeople(people []client.VoiceState, here bool, floor int) {
	v := &a.voice
	const w = space / 2
	rows := (floor - peopleTop) / peopleRow
	if len(people) > 2*rows {
		rows = (floor - peopleTop - 100) / peopleRow
	}
	pages := max(1, (len(people)+2*rows-1)/(2*rows))
	v.page = min(v.page, pages-1)
	now := time.Now()
	for i, p := range people[v.page*2*rows : min(len(people), (v.page+1)*2*rows)] {
		x, y := margin+i%2*w, peopleTop+i/2*peopleRow
		size := 31
		if here && a.speaks(p.User.ID, now) {
			a.round(x-4, y+7, 90, 90, 45, black)
			a.round(x+2, y+13, 78, 78, 39, white)
			size = -31
		}
		a.avatar(p.User, x+7, y+18, 68)
		right := x + w - 14 - (1-i%2)*24
		mark := func(icon string) {
			a.icon(icon, right-19, y+52, 38, secondary)
			right -= 48
		}
		if p.Deafened() {
			mark("headphonesOff")
		} else if p.Silent() {
			mark("voiceOff")
		}
		name := p.User.Display()
		if name == "" {
			name = tr("Someone")
		}
		a.text(x+102, y+63, size, a.fit(name, size, right-x-112))
	}
	if pages > 1 {
		var prev, next func()
		if v.page > 0 {
			prev = func() { v.page--; a.move("call") }
		}
		if v.page+1 < pages {
			next = func() { v.page++; a.move("call") }
		}
		a.pager(margin, space, floor-50, false, fmtPages(v.page, pages), prev, next)
	}
}

// openVoiceChat shows the posts that belong to the voice channel.
func (a *App) openVoiceChat() {
	v := &a.voice
	if a.server.ID != v.atServer.ID {
		a.server, a.folded, a.filter, a.index = v.atServer, nil, "", 0
	}
	v.back = "channels"
	a.enter(v.at)
}

// barShown is true where a call has its controls below a page of text.
func (a *App) barShown() bool {
	if a.voice.call == nil && a.voice.over == "" {
		return false
	}
	return a.screen == "messages" || (a.screen == "channels" || a.screen == "guilds") && !a.searching
}

func (a *App) barText() string {
	v, s := &a.voice, a.voice.status
	if v.call == nil {
		return tr(v.over)
	}
	state := tr("Listening")
	switch {
	case s.Phase == call.Joining, s.Phase == call.Connecting:
		state = tr("Connecting")
	case s.Phase == call.Interrupted:
		state = tr("Reconnecting")
	case s.Sound == call.Broken:
		state = tr("No headphones")
	case s.Deaf:
		state = tr("Deafened")
	case s.Microphone && s.Muted:
		state = tr("Muted")
	case s.Microphone:
		state = tr("Microphone on")
	}
	return v.room.Name + "  ·  " + state
}

// callBar keeps the call within reach while something else is being read. It
// does not say who speaks: that would redraw the page all the time.
func (a *App) callBar(x, y, w int) {
	if !a.barShown() {
		return
	}
	v, s := &a.voice, a.voice.status
	a.round(x, y, w, barHeight, 34, mist)
	end := x + w
	button := func(icon string, size int, run func()) {
		end -= 104
		a.icon(icon, end+52, y+barHeight/2, size, black)
		a.hit(end, y-6, 104, barHeight+12, run)
		a.flag(free) // No request may stand between a finger and the microphone.
	}
	open := func() { a.openVoice(v.server, v.room) }
	if v.call == nil {
		a.icon("phone", x+50, y+barHeight/2, 42, secondary)
		button("close", 38, func() { v.over = "" })
	} else {
		a.icon("speaker", x+50, y+barHeight/2, 44, black)
		button("phone", 48, a.hangUp)
		switch {
		case !s.Microphone:
		case s.Muted:
			button("voiceOff", 46, func() { v.call.Mute(false); a.OnCall() })
		default:
			button("voice", 46, func() { v.call.Mute(true); a.OnCall() })
		}
	}
	a.text(x+92, y+barHeight/2+11, 31, a.fit(a.barText(), 31, end-x-104))
	a.hit(x, y-6, end-x, barHeight+12, open)
}

// chatFloor is where the posts end, above the bar if there is one.
func (a *App) chatFloor() int {
	if a.barShown() {
		return chatEnd - barSpace
	}
	return chatEnd
}

// voiceRow is a voice channel in the list, with the people in it.
func (a *App) voiceRow(row client.Item, people []client.VoiceState, cy int) {
	tone := uint8(secondary)
	if a.calling(row.ID) {
		a.round(190, cy-32, 64, 64, 22, black)
		tone = white
	}
	a.icon("speaker", 222, cy, 44, tone)
	if row.Known() && !row.Can(client.JoinVoice) {
		a.icon("lock", 994, cy, 34, quiet)
	}
	if len(people) == 0 {
		a.text(277, cy+12, 36, a.fit(row.Name, 36, 624))
		return
	}
	var names []string
	unknown := 0
	for _, p := range people {
		if n := p.User.Display(); n != "" {
			names = append(names, n)
		} else {
			unknown++
		}
	}
	line := strings.Join(names, tr(", "))
	if unknown > 0 {
		line = strings.TrimSpace(line + trf(" +%d", unknown))
	}
	count := fmt.Sprint(len(people))
	if row.Limit > 0 {
		count += fmt.Sprintf("/%d", row.Limit)
	}
	a.text(277, cy-6, 36, a.fit(row.Name, 36, 560))
	a.label(277, cy+38, 27, a.fit(line, 27, 690), secondary)
	a.icon("user", 890, cy-19, 30, secondary)
	a.label(914, cy-8, 27, count, secondary)
}

func (a *App) voiceSettingsView() {
	a.top(tr("Voice settings"), "", func() { a.move("call") }, nil)
	p := &a.db.Voice
	a.text(margin, 230, -37, tr("How to talk"))
	a.label(margin, 286, 30, tr("A channel can require the button."), secondary)
	const w = (space - 16) / 2
	for i, label := range []string{tr("When I speak"), tr("While I hold a button")} {
		hold := i == 1
		a.pill(margin+i*(w+16), 330, w, 100, label, p.Hold == hold, func() {
			p.Hold = hold
			a.applyVoice()
		})
	}
	a.text(margin, 540, -37, tr("Sensitivity"))
	a.label(margin, 596, 30, tr("How soft a voice may be to be sent."), secondary)
	const third = (space - 32) / 3
	for i, label := range []string{tr("Only loud"), tr("Normal"), tr("Also soft")} {
		a.pill(margin+i*(third+16), 640, third, 100, label, p.Ear == i-1, func() {
			p.Ear = i - 1
			a.applyVoice()
		})
	}
	a.fill(margin, 806, space, 2, light)
	y := 870
	if a.choosesHeadset() {
		a.settingRow(834, tr("Bluetooth headphones"), a.headsetHint(), "headphones", a.openHeadsets)
		a.fill(margin, 968, space, 2, light)
		y = a.explain(1032, tr("With the microphone on, headphones sound plainer, as in every phone call."))
	}
	a.explain(y, tr("Nothing that is said is stored. The microphone closes when you mute, leave, or cover this app, and it is off at the start of every call."))
	a.settingsFooter()
}
