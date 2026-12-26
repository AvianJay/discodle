// Package call runs one voice call from beginning to end. It asks the main
// gateway for a place in the channel, keeps up the connection to the voice
// server, and moves sound between that and a device. Whatever breaks
// underneath is repaired here if it can be; the display only reads a Status.
package call

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"discodle/internal/audio"
	"discodle/internal/client"
	"discodle/internal/voice"
)

// Gateway is what a call needs of the main gateway. See client.Voices.
type Gateway interface {
	Join(guild, channel string, mute, deaf bool)
	Follow(func(client.VoiceSignal))
}

// Outlet opens the sound devices of this machine, which can take seconds.
type Outlet interface {
	// Open takes headphones that are connected. With search it also calls
	// for those that are not, which costs power and disturbs the Wi-Fi.
	Open(ctx context.Context, microphone, search bool) (audio.Device, error)
	// Release is for the end of the call, when no device is open any more.
	// What was kept ready for the next one is given back to the machine.
	Release()
}

// Link is a connection to a voice server. See voice.Conn.
type Link interface {
	Send(packet []byte)
	Pause()
	Hush()
	Close()
	Done() <-chan struct{}
	Err() error
	Info() voice.Info
	Speaking() []string
}

type Phase int

const (
	Joining     Phase = iota // asking Discord for a place
	Connecting               // to the voice server
	Connected                // sound can flow
	Interrupted              // was connected, and is being repaired
	Ended                    // see Problem
)

// Problem is why a call ended although nobody wanted it to.
type Problem int

const (
	NoProblem   Problem = iota
	NoAnswer            // a full channel, or one this account may not enter
	Removed             // by a moderator or by Discord
	Elsewhere           // the account joined from another device
	Refused             // the voice server cannot work with this app
	Unreachable         // repairing it did not help
)

type Sound int

const (
	NoSound   Sound = iota
	Opening         // looking for headphones
	Playing         // can be heard, and nothing else
	WithVoice       // there is a microphone, too
	Broken          // see Trouble; another attempt follows
)

// Status is a snapshot for the display.
type Status struct {
	Guild, Channel string
	Phase          Phase
	Problem        Problem
	Since          time.Time // connected for the first time
	Sound          Sound
	Trouble        error // of the sound device, one of the errors in audio
	Muted, Deaf    bool
	// Silenced is true while a moderator or a stage keeps this account quiet.
	Silenced bool
	// Microphone is what was asked for. Without one, Muted does not matter.
	Microphone bool
	Talking    bool     // this account is being heard
	Speaking   []string // the others who are
	Private    bool     // encrypted from end to end
	Locked     bool     // others are there, but not yet the keys to hear them
	Ping       time.Duration
	Detail     string // the last technical trouble, for a report
}

// Settings can change during a call.
type Settings struct {
	Volume      int // in percent, up to 200
	Mode        audio.Mode
	Sensitivity int // of audio.Activity, 0 to 2
}

type Options struct {
	Agent  string // names this app to the server
	Outlet Outlet
	Settings
	// Awake keeps the device from falling asleep during the call.
	Awake func(on bool)
	Trace func(string)
	// Dial replaces the connection to a voice server in tests.
	Dial func(voice.Ticket, voice.Sink, voice.Options) Link
}

const (
	beat       = 250 * time.Millisecond
	joinLimit  = 12 * time.Second
	moveLimit  = time.Minute     // while Discord looks for another voice server
	pairLimit  = 5 * time.Second // between the two parts of one move
	mostTries  = 6
	mostAway   = 5 * time.Minute // without a connection, before the call ends
	steady     = time.Minute     // after which a connection counts as repaired
	shownEvery = 700 * time.Millisecond
	leaveLimit = 1500 * time.Millisecond
	mostCalls  = 3 // for lost headphones, before the call only waits for them
)

type Call struct {
	opt     Options
	mixer   *audio.Mixer
	ctx     context.Context
	cancel  context.CancelFunc
	left    chan struct{} // Discord was told
	done    chan struct{}
	changed chan struct{}
	signals chan client.VoiceSignal
	poke    chan struct{}
	link    atomic.Pointer[linkBox]

	// valve is held while the microphone is opened or closed, together with
	// the look at the status that decides it. The last one to change the
	// status therefore has the last word.
	valve sync.Mutex

	mu       sync.Mutex
	status   Status
	goal     *place  // where the listener wants to go, until that has begun
	gateway  Gateway // nil after the farewell
	seat     *string // the server where a place was asked for
	settings Settings
	device   audio.Device
	talker   *audio.Talker
	reopen   context.CancelFunc // ends the use of the open device
}

type place struct{ guild, channel string }

// linkBox lets the goroutine of the sound device look without a lock.
type linkBox struct {
	Link
	up atomic.Bool
}

// Start joins a voice channel to listen. The microphone stays off.
func Start(g Gateway, guild, channel string, opt Options) *Call {
	if opt.Dial == nil {
		opt.Dial = func(t voice.Ticket, s voice.Sink, o voice.Options) Link { return voice.Dial(t, s, o) }
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Call{opt: opt, mixer: audio.NewMixer(), ctx: ctx, cancel: cancel, left: make(chan struct{}), done: make(chan struct{}),
		changed: make(chan struct{}, 1), signals: make(chan client.VoiceSignal, 32), poke: make(chan struct{}, 1),
		status: Status{Guild: guild, Channel: channel}, settings: opt.Settings}
	c.mixer.Volume(opt.Volume)
	c.Attach(g)
	go c.run()
	return c
}

// Attach gives the call another main gateway, after the old one was closed.
func (c *Call) Attach(g Gateway) {
	if c.ctx.Err() != nil {
		return // The call is over, and has said so.
	}
	c.mu.Lock()
	old := c.gateway
	c.gateway = g
	c.mu.Unlock()
	if old != nil {
		old.Follow(nil)
		c.hear(client.VoiceSignal{Offline: true})
	}
	if g != nil {
		g.Follow(c.hear)
	}
}

func (c *Call) hear(s client.VoiceSignal) {
	select {
	case c.signals <- s:
	default: // Only if the call hangs, and then nothing helps any more.
	}
}

// Changed reports a new Status. Several changes count as one.
func (c *Call) Changed() <-chan struct{} { return c.changed }

// Done is closed when the call is over and its device has been given back.
func (c *Call) Done() <-chan struct{} { return c.done }

func (c *Call) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.status
	s.Speaking = slices.Clone(s.Speaking)
	return s
}

func (c *Call) update(change func(*Status)) {
	c.mu.Lock()
	before := c.status
	change(&c.status)
	same := reflect.DeepEqual(before, c.status)
	c.mu.Unlock()
	if !same {
		select {
		case c.changed <- struct{}{}:
		default:
		}
	}
}

func (c *Call) nudge() {
	select {
	case c.poke <- struct{}{}:
	default:
	}
}

// gate brings the microphone in line with the status. When it has closed it,
// nothing of this account goes out any more and nothing recorded is left.
func (c *Call) gate() {
	c.valve.Lock()
	defer c.valve.Unlock()
	c.mu.Lock()
	open := c.status.Microphone && !c.status.Muted && !c.status.Deaf && c.ctx.Err() == nil
	device := c.device
	c.mu.Unlock()
	if device != nil {
		device.Listen(open)
	}
	if !open {
		c.swallow()
	}
	c.nudge()
}

// swallow drops what was said but did not go out yet.
func (c *Call) swallow() {
	c.mu.Lock()
	talker := c.talker
	c.mu.Unlock()
	if talker != nil {
		talker.Close()
	}
	if l := c.link.Load(); l != nil {
		l.Hush()
	}
}

// Leave ends the call. When it returns, the microphone is off and the main
// gateway knows, so that it can be closed. The rest takes a moment longer;
// see Done.
func (c *Call) Leave() {
	c.cancel()
	c.gate()
	select {
	case <-c.left:
	case <-time.After(leaveLimit):
		c.farewell() // The worker is busy, perhaps with the keys of a crowd.
	}
}

// ask tells the main gateway where this account wants to be.
func (c *Call) ask(guild, channel string, mute, deaf bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gateway != nil {
		c.seat = &guild
		c.gateway.Join(guild, channel, mute, deaf)
	}
}

// farewell takes this account out of the channel. Nothing is asked for after
// it, since the gateway may belong to the next call by then.
func (c *Call) farewell() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gateway == nil {
		return
	}
	c.gateway.Follow(nil)
	if c.seat != nil && c.status.Problem != Elsewhere {
		c.gateway.Join(*c.seat, "", false, false)
	}
	c.gateway = nil
}

// Move goes to another channel without letting go of the sound device.
func (c *Call) Move(guild, channel string) {
	if l := c.link.Load(); l != nil {
		l.up.Store(false)
	}
	c.swallow()
	c.update(func(s *Status) {
		c.goal = &place{guild, channel}
		s.Guild, s.Channel, s.Phase, s.Problem = guild, channel, Joining, NoProblem
		s.Speaking, s.Since, s.Silenced = nil, time.Time{}, false
	})
	c.nudge()
}

// Mute closes or opens the microphone that Microphone asked for.
func (c *Call) Mute(on bool) {
	c.update(func(s *Status) { s.Muted = on })
	c.gate()
}

// Deafen stops everything there is to hear, and the microphone with it.
func (c *Call) Deafen(on bool) {
	c.update(func(s *Status) { s.Deaf = on })
	c.mixer.Deafen(on)
	c.gate()
}

// Microphone switches between a device that only plays and one with a
// microphone. Sound is interrupted meanwhile.
func (c *Call) Microphone(on bool) {
	c.mu.Lock()
	same := c.status.Microphone == on
	c.mu.Unlock()
	if same {
		return
	}
	c.update(func(s *Status) { s.Microphone, s.Muted, s.Trouble = on, false, nil })
	c.gate()
	c.mu.Lock()
	reopen := c.reopen
	c.mu.Unlock()
	if reopen != nil {
		reopen()
	}
}

// Hold presses or releases the button of audio.Push.
func (c *Call) Hold(down bool) {
	c.mu.Lock()
	t := c.talker
	c.mu.Unlock()
	if t != nil {
		t.Hold(down)
	}
}

func (c *Call) Set(s Settings) {
	c.mu.Lock()
	c.settings = s
	t := c.talker
	c.mu.Unlock()
	c.mixer.Volume(s.Volume)
	if t != nil {
		t.Set(s.Mode, s.Sensitivity)
	}
}

// Retry looks for the headphones now rather than at the next attempt.
func (c *Call) Retry() {
	c.mu.Lock()
	broken := c.status.Sound == Broken
	c.mu.Unlock()
	if broken {
		c.Reopen()
	}
}

// Reopen lets go of the headphones in use, because others were chosen.
func (c *Call) Reopen() {
	c.mu.Lock()
	reopen := c.reopen
	c.mu.Unlock()
	if reopen != nil {
		reopen()
	}
}

// Trouble counts what went wrong with the sound of the others.
func (c *Call) Trouble() audio.Trouble { return c.mixer.Trouble() }

func (c *Call) trace(s string) {
	if c.opt.Trace != nil {
		c.opt.Trace(s)
	}
}

// pause is how long to wait after so many failures. Headphones that were
// switched on report by themselves, and looking whether they did is cheap.
// Anything else that goes wrong again and again is given more time.
func pause(failures int, err error) time.Duration {
	most := 30 * time.Second
	if errors.Is(err, audio.ErrNoDevice) || errors.Is(err, audio.ErrOff) {
		most = 5 * time.Second
	}
	return min(time.Second<<min(failures, 5), most)
}

// play keeps a sound device open for the length of the call.
func (c *Call) play() {
	defer c.opt.Outlet.Release()
	failures := 0
	for c.ctx.Err() == nil {
		ctx, cancel := context.WithCancel(c.ctx)
		c.mu.Lock()
		microphone := c.status.Microphone
		c.reopen = cancel
		c.mu.Unlock()
		c.update(func(s *Status) {
			if s.Sound != Broken {
				s.Sound = Opening
			}
		})
		device, err := c.opt.Outlet.Open(ctx, microphone, failures < mostCalls)
		if err == nil {
			began := time.Now()
			err = c.use(ctx, device)
			_ = device.Close()
			if time.Since(began) > steady/2 {
				failures = 0
			}
		}
		if err == nil {
			err = audio.ErrLost
		}
		switched := ctx.Err() != nil
		if c.ctx.Err() != nil {
			cancel()
			break
		}
		if switched {
			cancel()
			failures = 0
			c.update(func(s *Status) { s.Sound, s.Talking = Opening, false })
			continue
		}
		c.trace("sound: " + err.Error())
		if microphone && noMicrophone(err) {
			// Listening is better than nothing. The trouble stays on display.
			c.update(func(s *Status) { s.Microphone, s.Sound, s.Trouble, s.Talking = false, Opening, err, false })
			c.nudge()
			cancel()
			continue
		}
		c.update(func(s *Status) { s.Sound, s.Trouble, s.Talking = Broken, err, false })
		select {
		case <-ctx.Done():
		case <-time.After(pause(failures, err)):
		}
		if failures++; ctx.Err() != nil {
			failures = 0 // The listener does not want to wait.
		}
		cancel()
	}
	c.update(func(s *Status) { s.Sound, s.Talking = NoSound, false })
}

// noMicrophone is true for what trying again does not change.
func noMicrophone(err error) bool {
	return errors.Is(err, audio.ErrNoMicrophone) || errors.Is(err, audio.ErrBusy)
}

func (c *Call) use(ctx context.Context, device audio.Device) error {
	c.mixer.Use(device.Format())
	var talker *audio.Talker
	heard := func([]int16) {}
	if rate := device.Microphone(); rate > 0 {
		var err error
		if talker, err = audio.NewTalker(rate); err != nil {
			return err
		}
		talker.Send = func(packet []byte) {
			if l := c.link.Load(); l != nil && l.up.Load() {
				l.Send(packet)
			}
		}
		talker.Pause = func() {
			if l := c.link.Load(); l != nil {
				l.Pause()
			}
		}
		heard = talker.Hear
	}
	c.mu.Lock()
	c.device, c.talker = device, talker
	if talker != nil {
		talker.Set(c.settings.Mode, c.settings.Sensitivity)
	}
	c.mu.Unlock()
	c.update(func(s *Status) {
		if s.Sound = Playing; talker != nil {
			s.Sound, s.Trouble = WithVoice, nil
		} else if !noMicrophone(s.Trouble) {
			s.Trouble = nil
		}
	})
	c.gate()
	err := device.Run(ctx, c.mixer.Read, heard)
	c.valve.Lock()
	defer c.valve.Unlock()
	device.Listen(false)
	c.swallow()
	c.mu.Lock()
	c.device, c.talker = nil, nil
	c.mu.Unlock()
	return err
}
