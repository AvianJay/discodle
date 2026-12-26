// Package audio is the half of a voice call that has to do with sound: Opus
// coding, a jitter buffer for every speaker, the mix, and the gate behind the
// microphone. It knows neither Discord nor the device that plays.
package audio

import (
	"context"
	"errors"
	"math"
	"time"
)

const (
	// Clock is the rate that lengths are counted in, whatever rate a device
	// uses. It is also the rate of the timestamps of Opus in RTP.
	Clock = 48000
	// FrameTime is how much sound a packet from this app carries.
	FrameTime = 20 * time.Millisecond

	second = int(time.Second / FrameTime) // in frames
	ms     = Clock / 1000
)

// Why a device cannot be used, as far as the listener can do something about it.
var (
	ErrOff          = errors.New("audio: Bluetooth is switched off")
	ErrNoDevice     = errors.New("audio: no headphones are connected")
	ErrBusy         = errors.New("audio: another program uses Bluetooth")
	ErrNoMicrophone = errors.New("audio: no microphone can be used")
	ErrLost         = errors.New("audio: the headphones are gone")
	ErrUnsupported  = errors.New("audio: this device cannot play sound")
)

// Format of the samples a device plays: signed, 16 bits, interleaved.
type Format struct{ Rate, Channels int }

// Headset is one that this machine is paired with.
type Headset struct {
	ID, Name  string // ID means nothing anywhere else
	Connected bool
	Chosen    bool // the one to use
}

// Device plays a call and, if it has a microphone, records for it. It is also
// the clock: nothing else in a call decides when the next samples are due.
type Device interface {
	Format() Format
	// Microphone is the rate of what is recorded, always mono. It is 0 for
	// a device that can only play.
	Microphone() int
	// Run moves sound until the context ends or the device is lost. It has
	// fill write the samples to play next. While the microphone is open,
	// heard gets what it picks up. Both are called from this goroutine.
	Run(ctx context.Context, fill, heard func(pcm []int16)) error
	// Listen opens or closes the microphone, which starts out closed. After
	// closing it, nothing that was recorded is left and heard gets no more.
	Listen(open bool)
	Close() error
}

// decibels is the loudness of samples, 0 for the loudest possible square wave.
func decibels(pcm []int16) float64 {
	if len(pcm) == 0 {
		return -100
	}
	var sum, square float64
	for _, v := range pcm {
		f := float64(v)
		sum += f
		square += f * f
	}
	n := float64(len(pcm))
	// Without the constant offset that cheap microphones add.
	power := square/n - sum/n*sum/n
	if power < 1e-1 {
		return -100
	}
	return 10 * math.Log10(power/(32768*32768))
}
