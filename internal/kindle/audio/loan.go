package audio

import (
	"context"
	"errors"
	"time"
)

// loan is the Bluetooth chip, borrowed from the firmware's service. The two
// must never use it at the same time, and whatever happens to a call, the
// service has to work again afterwards.
type loan struct {
	set     func(on bool) error             // the service's own switch
	running func() bool                     // the service is there
	free    func() bool                     // it is gone, and the chip has no power
	ready   func() bool                     // it is on and answers
	cut     func() error                    // takes the power from the chip
	protect func() (safe func(), err error) // see guard
	now     func() time.Time
	pause   func(time.Duration)

	safe func() // ends the protection; nil without one
}

var (
	errStock = errors.New("audio: the Kindle's Bluetooth service did not stop")
	errGone  = errors.New("audio: the Kindle's Bluetooth service did not come back")
)

const (
	stopLimit  = 12 * time.Second
	startLimit = 15 * time.Second
	loanPace   = 100 * time.Millisecond
)

// take has the service let go of the chip. On an error the service is on again.
func (l *loan) take(ctx context.Context) error {
	if l.safe == nil {
		safe, err := l.protect()
		if err != nil {
			return err
		}
		l.safe = safe
	}
	err := l.set(false)
	if err == nil {
		// Also when nobody wants the chip any more: switching the service on
		// while it is still stopping would confuse it.
		if !l.wait(stopLimit, l.free) {
			err = errStock
		} else {
			err = ctx.Err()
		}
	}
	if err != nil {
		return errors.Join(err, l.give())
	}
	return nil
}

// give puts the service back to work. If that fails, the protection stays: it
// tries once more when this program ends.
func (l *loan) give() error {
	if !l.running() { // Somebody can have switched it on in Quick Settings.
		_ = l.cut()
	}
	if err := l.set(true); err != nil {
		return err
	}
	// It starts slowly, and whoever asks next should not find it switched off.
	if !l.wait(startLimit, l.ready) {
		return errGone
	}
	l.safe()
	l.safe = nil
	return nil
}

func (l *loan) wait(limit time.Duration, done func() bool) bool {
	for until := l.now().Add(limit); !done(); l.pause(loanPace) {
		if l.now().After(until) {
			return false
		}
	}
	return true
}
