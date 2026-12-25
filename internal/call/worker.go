package call

import (
	"errors"
	"slices"
	"sync"
	"time"

	"discodle/internal/client"
	"discodle/internal/voice"
)

// worker is the state of the goroutine that keeps the call together. Times
// are looked at four times a second, which is often enough for all of them.
type worker struct {
	*Call
	guild, channel string // as last asked for

	session  string // of the main gateway; "" before the first one
	online   bool
	asked    bool
	state    *client.VoiceState // of this account
	server   *client.VoiceServer
	early    time.Time // when it came although there was a link already
	entered  bool      // Discord let this account in at least once
	leaving  bool      // it was this side that left, to come back
	deadline time.Time // for an answer
	again    time.Time // when to join once more
	tries    int
	up       time.Time // when the link first worked
	away     time.Time // since when there is none that works

	shownMute, shownDeaf bool // to the others
	shown                time.Time
	over                 bool
}

func (c *Call) run() {
	defer close(c.done)
	if c.opt.Awake != nil {
		c.opt.Awake(true)
		defer c.opt.Awake(false)
	}
	var sound sync.WaitGroup
	sound.Add(1)
	go func() {
		defer sound.Done()
		c.play()
	}()
	status := c.Status()
	w := &worker{Call: c, guild: status.Guild, channel: status.Channel}
	tick := time.NewTicker(beat)
	defer tick.Stop()
	for !w.over {
		var ended <-chan struct{}
		if l := c.link.Load(); l != nil {
			ended = l.Done()
		}
		select {
		case <-c.ctx.Done():
			w.over = true
		case s := <-c.signals:
			w.adopt()
			w.signal(s)
		case <-ended:
			if !w.adopt() {
				w.hungUp()
			}
		case <-c.poke:
			w.adopt()
			w.tick()
		case <-tick.C:
			w.adopt()
			w.tick()
		}
	}
	c.cancel()
	c.gate()
	c.farewell()
	close(c.left)
	c.update(func(s *Status) { s.Phase, s.Speaking = Ended, nil })
	w.unlink()
	sound.Wait()
}

// update shows how the call is doing. That is old news once the listener has
// asked for another channel, and must not hide the wish.
func (w *worker) update(change func(*Status)) {
	w.Call.update(func(s *Status) {
		if w.goal == nil {
			change(s)
		}
	})
}

func (w *worker) phase(p Phase) { w.update(func(s *Status) { s.Phase = p }) }

func (w *worker) end(p Problem) {
	w.over = true
	w.Call.update(func(s *Status) { s.Problem = p })
}

// mine is how this account appears to the others. Without a microphone it is
// muted, which is the truth.
func (w *worker) mine() (mute, deaf bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.status
	return s.Muted || s.Deaf || !s.Microphone, s.Deaf
}

func (w *worker) show() {
	w.shownMute, w.shownDeaf = w.mine()
	w.shown = time.Now()
	w.ask(w.guild, w.channel, w.shownMute, w.shownDeaf)
}

// request asks for a place in the channel. Discord answers with a state and a
// server, or does not answer at all.
func (w *worker) request() {
	w.unlink()
	w.state, w.server, w.asked = nil, nil, true
	w.early, w.again, w.deadline = time.Time{}, time.Time{}, time.Now().Add(joinLimit)
	w.show()
}

func (w *worker) unlink() {
	if l := w.link.Load(); l != nil {
		l.up.Store(false)
		l.Close()
		// Not earlier. Whoever mutes in the meantime has to reach it.
		w.link.Store(nil)
	}
	w.up = time.Time{}
}

func (w *worker) signal(s client.VoiceSignal) {
	switch {
	case s.Online != "":
		// Discord forgets the voice state along with the old session.
		fresh := s.Online != w.session
		w.session, w.online = s.Online, true
		if !w.asked || fresh {
			if w.entered {
				w.phase(Interrupted)
			}
			w.request()
		}
	case s.Offline:
		w.online = false
	case s.State != nil:
		w.placed(*s.State)
	case s.Server != nil && s.Server.Guild == w.guild:
		if s.Server.Endpoint == "" {
			// The voice server went away. Another one is being looked for.
			w.unlink()
			w.server, w.deadline = nil, time.Now().Add(moveLimit)
			w.phase(Interrupted)
			return
		}
		if w.server = s.Server; w.link.Load() != nil {
			w.early = time.Now()
		}
		w.connect()
	}
}

// placed is told where Discord has put this account.
func (w *worker) placed(s client.VoiceState) {
	if s.Session != "" && w.session != "" && s.Session != w.session {
		// Before that it is the call which this one takes over.
		if s.Channel != "" && w.entered {
			w.end(Elsewhere)
		}
		return
	}
	if s.Guild != w.guild {
		return // The end of the previous call.
	}
	if s.Channel == "" {
		if !w.leaving && w.state != nil {
			w.end(Removed)
		}
		return
	}
	if w.state == nil && s.Channel != w.channel {
		return // Not there yet.
	}
	moved := w.state != nil && s.Channel != w.state.Channel
	w.state, w.leaving, w.entered = &s, false, true
	w.channel = s.Channel
	w.update(func(st *Status) { st.Channel, st.Silenced = s.Channel, s.Mute || s.Suppressed })
	if moved {
		// Somebody moved this account. The new channel needs a new ticket,
		// which can come before or after this.
		w.unlink()
		if time.Since(w.early) > pairLimit {
			w.server = nil
		}
		w.early, w.deadline = time.Time{}, time.Now().Add(joinLimit)
		w.phase(Connecting)
	}
	// This also comes after every mute. The ticket is good for one session.
	if w.link.Load() == nil {
		w.connect()
	}
}

func (w *worker) connect() {
	if w.state == nil || w.server == nil {
		return
	}
	w.unlink()
	w.deadline, w.again = time.Time{}, time.Time{}
	if w.Status().Phase != Interrupted {
		w.phase(Connecting)
	}
	server := w.guild
	if server == "" {
		server = w.channel
	}
	box := &linkBox{}
	box.Link = w.opt.Dial(voice.Ticket{Endpoint: w.server.Endpoint, Token: w.server.Token, Session: w.session,
		User: w.state.User.ID, Channel: w.channel, Server: server}, w.mixer,
		voice.Options{Agent: w.opt.Agent, Changed: w.nudge, Trace: w.opt.Trace})
	w.link.Store(box)
}

func (w *worker) hungUp() {
	l := w.link.Load()
	err := l.Err()
	detail := l.Info().Detail
	w.unlink()
	w.server = nil
	w.update(func(s *Status) { s.Detail, s.Speaking = detail, nil })
	w.phase(Interrupted)
	switch {
	case errors.Is(err, voice.ErrRefused):
		w.end(Refused)
	case errors.Is(err, voice.ErrRemoved) && w.tries > 1:
		w.end(Removed)
	case errors.Is(err, voice.ErrRemoved):
		// The main gateway says in a moment whether somebody did that. If
		// it does not, Discord lost track of the call.
		w.retry(3 * time.Second)
	default:
		w.retry(0)
	}
}

func (w *worker) retry(least time.Duration) {
	if w.tries >= mostTries {
		w.end(Unreachable)
		return
	}
	wait := [mostTries]time.Duration{500 * time.Millisecond, 2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second}[w.tries]
	w.tries++
	w.deadline, w.again = time.Time{}, time.Now().Add(max(wait, least))
}

// adopt follows the listener to another channel. It returns true if there is
// one to go to, and then nothing of the old call is left.
func (w *worker) adopt() bool {
	w.mu.Lock()
	goal := w.goal
	w.goal = nil
	w.mu.Unlock()
	if goal == nil || *goal == (place{w.guild, w.channel}) {
		return false
	}
	w.guild, w.channel = goal.guild, goal.channel
	w.tries, w.entered, w.leaving, w.away = 0, false, false, time.Time{}
	w.unlink()
	w.state, w.server, w.asked = nil, nil, false
	if w.online {
		w.request()
	}
	return true
}

func (w *worker) tick() {
	now, up := time.Now(), false
	if l := w.link.Load(); l != nil {
		info := l.Info()
		up = info.State == voice.Connected
		l.up.Store(up)
		if up && !info.Locked {
			if w.up.IsZero() {
				w.up = now
			} else if now.Sub(w.up) > steady {
				w.tries = 0
			}
		}
		w.mu.Lock()
		talker := w.talker
		w.mu.Unlock()
		talking := up && talker != nil && talker.Talking()
		speaking := l.Speaking()
		slices.Sort(speaking)
		w.update(func(s *Status) {
			switch {
			case up:
				s.Phase, s.Detail = Connected, ""
				if s.Since.IsZero() {
					s.Since = now
				}
			case info.State == voice.Interrupted:
				s.Phase, s.Detail = Interrupted, info.Detail
			}
			s.Private, s.Locked, s.Talking, s.Speaking = info.Private, info.Locked, talking, speaking
			// Small changes are not worth a word.
			if d := info.Ping - s.Ping; s.Ping == 0 || d > s.Ping/2 || -d > s.Ping/3 {
				s.Ping = info.Ping
			}
		})
	}
	switch {
	case up:
		w.away = time.Time{}
	case w.away.IsZero():
		w.away = now
	case now.Sub(w.away) > mostAway:
		// The network may be gone for good, and a call keeps the device awake.
		w.end(Unreachable)
		return
	}
	if w.online && w.asked && w.state != nil && now.Sub(w.shown) > shownEvery {
		if mute, deaf := w.mine(); mute != w.shownMute || deaf != w.shownDeaf {
			w.show()
		}
	}
	if !w.deadline.IsZero() && now.After(w.deadline) {
		if !w.online {
			w.deadline = now.Add(joinLimit) // It cannot have answered.
		} else if !w.entered {
			w.end(NoAnswer)
		} else {
			w.phase(Interrupted)
			w.retry(0)
		}
	}
	if !w.again.IsZero() && now.After(w.again) && w.online {
		// Only a new entry brings a new ticket.
		w.leaving = true
		w.ask(w.guild, "", w.shownMute, w.shownDeaf)
		w.request()
	}
}
