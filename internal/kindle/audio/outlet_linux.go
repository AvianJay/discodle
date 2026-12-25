package audio

import (
	"context"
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

// Outlet is the way from a call to the ears. To listen, it feeds the Kindle's
// own player, like an audio book, and the firmware's Bluetooth service does
// the rest. That service cannot record. For a call with a microphone the
// Bluetooth chip is therefore taken over until the device is closed.
type Outlet struct {
	// Button is called when the button of a headset with an open microphone
	// link is pressed, from another goroutine.
	Button func()
	// Trace reports progress to a diagnostic tool. It never sees an address,
	// a name or a key.
	Trace func(string)

	microphone bool
	turn       chan struct{} // held by the open device
	chip       *loan         // only for whoever has the turn

	mu    sync.Mutex
	awake int // calls that keep the Kindle awake
	sleep context.CancelFunc
}

// New is nil on a Kindle that cannot play sound.
func New() *Outlet {
	for _, tool := range []string{launcher, mixerSink, setProp, getProp, waitEvent} {
		if info, err := os.Stat(tool); err != nil || info.IsDir() {
			return nil
		}
	}
	return &Outlet{microphone: ownChip(), turn: make(chan struct{}, 1), chip: borrow()}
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
func (o *Outlet) Microphone() bool { return o.microphone }

func (o *Outlet) trace(s string) {
	if o.Trace != nil {
		o.Trace(s)
	}
}

// Open takes the headphones into use, which needs several seconds with a
// microphone. Those that are not connected are only called with search: the
// chip has one antenna for that and for the Wi-Fi. One device can be open at a
// time; this waits for the last one to be closed.
func (o *Outlet) Open(ctx context.Context, microphone, search bool) (sound.Device, error) {
	select {
	case o.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	device, err := o.open(ctx, microphone, search)
	if err != nil {
		<-o.turn
		return nil, err
	}
	return device, nil
}

func (o *Outlet) open(ctx context.Context, microphone, search bool) (sound.Device, error) {
	done := func() { <-o.turn }
	if !microphone {
		if err := o.connected(ctx, search); err != nil {
			return nil, err
		}
		return openPlayer(o.trace, done)
	}
	if !o.microphone {
		return nil, sound.ErrNoMicrophone
	}
	if state, err := lipc(patience, getProp, btfd, "BTstate"); err == nil && state == "0" {
		return nil, sound.ErrOff
	}
	// Every attempt switches the firmware's Bluetooth off and on again.
	if !search && !outputReady() {
		return nil, sound.ErrNoDevice
	}
	h, err := openHeadset(ctx, o.chip, o.trace, o.Button, done)
	if err != nil {
		o.trace("no microphone: " + err.Error())
		return nil, verdict(err)
	}
	return h, nil
}

// verdict says what the listener can do about it.
func verdict(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return err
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
