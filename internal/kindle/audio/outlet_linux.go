package audio

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	sound "discodle/internal/audio"
)

const (
	btfd      = "com.lab126.btfd"
	powerd    = "com.lab126.powerd"
	audiomgrd = "com.lab126.audiomgrd"

	setProp   = "/usr/bin/lipc-set-prop"
	getProp   = "/usr/bin/lipc-get-prop"
	waitEvent = "/usr/bin/lipc-wait-event"
	launcher  = "/usr/bin/gst-launch-0.10"
	mixerSink = "/usr/lib/gstreamer-0.10/libgstmixersink.so"

	// askQuietly is <what to do on failure>:<user of Bluetooth>. 1 stands for
	// nothing, and 2 for ordinary audio, as in BTenable. Never swap the two:
	// 2:1 switches the screen reader's source on, which goes looking for new
	// devices and tries to pair with whatever is near for five minutes.
	askQuietly = "1:2"

	patience  = 5 * time.Second // with a tool that answers at once
	callLimit = 9 * time.Second // the service gives up on a headset after six
)

// Outlet is the way from a call to the ears. For the length of a call it takes
// the Bluetooth chip over, if it can, and connects the headphones itself; see
// radio. Otherwise it feeds the Kindle's own player, like an audio book. The
// firmware's Bluetooth service does the rest then, but it cannot record.
type Outlet struct {
	// Button is called when the button of a headset is pressed that is
	// connected for a call, from another goroutine.
	Button func()
	// Trace reports progress to a diagnostic tool. It never sees an address,
	// a name or a key.
	Trace func(string)

	own  bool          // the chip can be taken over
	turn chan struct{} // held by the open device

	// For whoever has the turn.
	chip   *loan
	taking *taking // or taken; nil while the firmware has the chip

	mu     sync.Mutex
	awake  int // calls that keep the Kindle awake
	sleep  context.CancelFunc
	stock  bool     // music has to go through the firmware in this call
	folder string   // of the firmware's pairings
	choice address  // the headset to use, if one was chosen
	only   bool     // and no other during this call
	peer   address  // the one that is connected without the firmware
	ctl    *control // knows whether it still is; nil if the firmware has the chip
}

// taking is a takeover of the chip. It does not end when the listener wants
// the microphone after all, or only wants to listen: that is only a matter of
// what to do with the chip.
type taking struct {
	enough context.CancelFunc
	done   chan struct{}
	radio  *radio
	err    error
}

// errSwitched is somebody else's wish to use Bluetooth in the ordinary way.
var errSwitched = errors.New("audio: the firmware has taken Bluetooth back")

// lost is true if the firmware took the chip away. That happens when Bluetooth
// is switched on in Quick Settings.
func (t *taking) lost() bool {
	select {
	case <-t.done:
		return t.err == nil && t.radio.t.ctl.over()
	default:
		return false
	}
}

// New is nil on a Kindle that cannot play sound.
func New() *Outlet {
	for _, tool := range []string{launcher, mixerSink, setProp, getProp, waitEvent} {
		if info, err := os.Stat(tool); err != nil || info.IsDir() {
			return nil
		}
	}
	return &Outlet{own: ownChip(), turn: make(chan struct{}, 1), chip: borrow()}
}

// ownChip is true for a Broadcom chip on a serial port together with a kernel
// that can drive it, which is what takeover needs.
func ownChip() bool {
	for _, file := range []string{btEnable, btClock} {
		if _, err := os.Stat(file); err != nil {
			return false
		}
	}
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_RAW|unix.SOCK_CLOEXEC, protoHCI)
	if err != nil {
		return false
	}
	unix.Close(fd)
	return true
}

// Microphone reports whether this Kindle can use the microphone of a headset.
// Whether the headset has one only shows when it is tried.
func (o *Outlet) Microphone() bool { return o.own }

func (o *Outlet) trace(s string) {
	if o.Trace != nil {
		o.Trace(s)
	}
}

// Open takes the headphones into use. That needs several seconds at the start
// of a call, and about one to change between listening and the microphone.
// Headphones that are not connected are only called with search: the chip has
// one antenna for that and for the Wi-Fi. Without, this waits until they
// connect by themselves. One device can be open at a time; this waits for the
// last one to be closed.
func (o *Outlet) Open(ctx context.Context, microphone, search bool) (sound.Device, error) {
	if err := o.enter(ctx); err != nil {
		return nil, err
	}
	device, err := o.open(ctx, microphone, search)
	if err != nil {
		o.leave()
		return nil, err
	}
	return device, nil
}

func (o *Outlet) enter(ctx context.Context) error {
	select {
	case o.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (o *Outlet) leave() { <-o.turn }

func (o *Outlet) open(ctx context.Context, microphone, search bool) (sound.Device, error) {
	if microphone && !o.own {
		return nil, sound.ErrNoMicrophone
	}
	o.mu.Lock()
	stock := o.stock
	o.mu.Unlock()
	if o.own && (microphone || !stock) {
		device, err := o.direct(ctx, microphone, search)
		if err == nil {
			return device, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		o.trace("no sound without the firmware: " + err.Error())
		if err = verdict(err); microphone || errors.Is(err, sound.ErrNoDevice) || errors.Is(err, sound.ErrOff) {
			return nil, err
		}
		o.mu.Lock()
		o.stock = true
		o.mu.Unlock()
	}
	o.giveBack()
	if err := o.connected(ctx, search); err != nil {
		return nil, err
	}
	return openPlayer(o.trace, o.leave)
}

// direct plays without the firmware. What it takes over for that stays with
// this program until Release.
func (o *Outlet) direct(ctx context.Context, microphone, search bool) (sound.Device, error) {
	if t := o.taking; t != nil && t.lost() {
		o.trace("the firmware's Bluetooth was switched on")
		o.giveBack()
		if !microphone {
			return nil, errSwitched
		}
	}
	r, err := o.take(ctx)
	if err != nil {
		return nil, err
	}
	o.mu.Lock()
	wanted := favour(r.t.bonds, o.choice, o.only, r.t.early)
	o.folder, o.ctl = r.t.folder, r.t.ctl
	o.mu.Unlock()
	if err := r.connect(ctx, wanted, search); err != nil {
		return nil, err
	}
	o.mu.Lock()
	o.peer = r.peer.addr
	o.mu.Unlock()
	if !microphone {
		m, err := r.play(ctx, o.leave)
		if err == nil {
			return m, nil
		}
		// Some headsets are made for calls only. For all others the firmware
		// knows how to play, too.
		if r.sings {
			return nil, r.blame(ctx, err)
		}
	}
	h, err := r.talk(ctx, microphone, o.leave)
	if err != nil {
		return nil, r.blame(ctx, err)
	}
	return h, nil
}

// take waits until the chip is taken over, which begins with the first call.
func (o *Outlet) take(ctx context.Context) (*radio, error) {
	if o.taking == nil {
		if state, err := lipc(patience, getProp, btfd, "BTstate"); err == nil && state == "0" {
			return nil, sound.ErrOff
		}
		life, enough := context.WithCancel(context.Background())
		t := &taking{enough: enough, done: make(chan struct{})}
		o.taking = t
		go func() {
			defer close(t.done)
			t.radio, t.err = openRadio(life, o.chip, o.trace, o.Button)
		}()
	}
	select {
	case <-o.taking.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := o.taking.err; err != nil {
		o.giveBack()
		return nil, err
	}
	return o.taking.radio, nil
}

// giveBack returns the chip to the firmware, if this program has it.
func (o *Outlet) giveBack() {
	t := o.taking
	if t == nil {
		return
	}
	o.taking = nil
	t.enough()
	<-t.done
	o.mu.Lock()
	o.peer, o.ctl = address{}, nil
	o.mu.Unlock()
	if t.err == nil {
		if err := t.radio.close(); err != nil {
			o.trace("trouble at the end: " + err.Error())
			return
		}
	}
	if t.radio.t.early {
		// The firmware was connected to the headphones before. This only
		// asks for it and does not wait.
		_, _ = lipc(patience, setProp, btfd, "ensureBTconnection", askQuietly)
	}
}

// Release ends a call: Bluetooth belongs to the Kindle again. The last device
// must be closed by then.
func (o *Outlet) Release() {
	_ = o.enter(context.Background())
	defer o.leave()
	o.giveBack()
	o.mu.Lock()
	o.stock, o.only = false, false
	o.mu.Unlock()
}

// Headsets lists what the Kindle is paired with, the latest first. It is empty
// where only the firmware can decide which one plays.
func (o *Outlet) Headsets() []sound.Headset {
	if !o.own {
		return nil
	}
	o.mu.Lock()
	folder, choice, only, peer, ctl := o.folder, o.choice, o.only, o.peer, o.ctl
	o.mu.Unlock()
	if folder == "" {
		h, _ := findHardware("/proc")
		if folder = h.state; folder == "" {
			return nil
		}
		o.mu.Lock()
		o.folder = folder
		o.mu.Unlock()
	}
	_, bonds, _ := pairings(folder)
	if len(bonds) == 0 {
		return nil
	}
	switch {
	case ctl == nil && outputReady():
		peer = bonds[0].addr // The firmware notes it as the latest.
	case ctl == nil || !ctl.connected(peer):
		peer = address{}
	}
	chosen := peer // It stays, unless another one was asked for.
	if only || peer == (address{}) {
		chosen = favour(bonds, choice, only, false)[0].addr
	}
	var out []sound.Headset
	for _, b := range bonds {
		out = append(out, sound.Headset{ID: hex.EncodeToString(b.addr[:]), Name: b.name, Connected: b.addr == peer, Chosen: b.addr == chosen})
	}
	return out
}

// Choose names the headset to use from the next Open on. With only, no other
// may take its place until Release, not even the one that is connected.
func (o *Outlet) Choose(id string, only bool) {
	var a address
	if b, err := hex.DecodeString(id); err == nil && len(b) == len(a) {
		copy(a[:], b)
	}
	o.mu.Lock()
	o.choice, o.only = a, only
	if only {
		o.stock = false // The firmware takes no wishes.
	}
	o.mu.Unlock()
}

// verdict says what the listener can do about it.
func verdict(err error) error {
	switch {
	case errors.Is(err, sound.ErrOff):
		return sound.ErrOff
	case errors.Is(err, errVoiceView):
		return sound.ErrBusy
	case errors.Is(err, errNoHeadset), errors.Is(err, errAway):
		return sound.ErrNoDevice
	}
	return sound.ErrNoMicrophone
}

func outputReady() bool {
	v, _ := lipc(patience, getProp, audiomgrd, "audioOutputConnected")
	return v == "1"
}

// connected makes sure that the firmware's service has something to play to.
// With search, headphones that were not used for a while are asked to come back.
func (o *Outlet) connected(ctx context.Context, search bool) error {
	if outputReady() {
		return nil
	}
	state, err := lipc(patience, getProp, btfd, "BTstate")
	if err != nil {
		return sound.ErrUnsupported
	}
	if state == "0" {
		return sound.ErrOff
	}
	if !search {
		return sound.ErrNoDevice
	}
	if _, err := lipc(patience, setProp, btfd, "ensureBTconnection", askQuietly); err != nil {
		return sound.ErrNoDevice
	}
	for until := time.Now().Add(callLimit); time.Now().Before(until); {
		if err := rest(ctx, 500*time.Millisecond); err != nil {
			return err
		}
		if outputReady() {
			o.trace("the headphones came back")
			return nil
		}
	}
	return sound.ErrNoDevice
}

// Awake keeps the Kindle from falling asleep by itself during a call, the way
// a finger on the screen does, and at full speed. It changes no setting, so
// nothing has to be put back, and the power button still ends the call.
// (preventScreenSaver, the usual way, takes the power button away as well.)
func (o *Outlet) Awake(on bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !on {
		if o.awake--; o.awake == 0 {
			o.sleep()
		}
		return
	}
	if o.awake++; o.awake > 1 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	o.sleep = cancel
	go hurryUp(ctx, boost, boostEvery)
	go func() {
		pace := 2 * time.Minute
		if v, err := lipc(patience, getProp, powerd, "screenSaverTimeout"); err == nil {
			if n, _ := strconv.Atoi(v); n > 0 {
				pace = min(pace, max(time.Duration(n)*time.Second/3, 10*time.Second))
			}
		}
		for {
			_, _ = lipc(patience, setProp, "-i", powerd, "touchScreenSaverTimeout", "1")
			if rest(ctx, pace) != nil {
				return
			}
		}
	}()
}
