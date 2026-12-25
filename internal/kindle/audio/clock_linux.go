package audio

import (
	"context"
	"os"
	"time"
)

// The Kindle runs its processor at full speed only while there is hardly any
// idle time, and for a moment after a touch. Otherwise it drops to the lowest
// speed, and the memory to a small part of its own. A call needs a third of the
// processor at full speed, but more than all of it there: sound and Wi-Fi then
// stand still for many seconds at a time.
//
// The firmware knows this. As long as headphones are connected, btd forbids
// the lower speed. It stops doing so when it gives the chip to a call with a
// microphone, and has no reason to when there are no headphones.

// boost is Amazon's own way to ask for full speed. It takes a number of
// seconds and ends by itself, so nothing has to be put back, whatever happens
// to this program. The file is not there while btd forbids the lower speed,
// nor on a Kindle with another processor.
const boost = "/sys/devices/system/cpu/cpufreq/ondemand/override"

const (
	boostLasts = "5"
	boostEvery = time.Second
)

// hurryUp keeps the processor at full speed until the context ends.
func hurryUp(ctx context.Context, file string, every time.Duration) {
	for {
		if f, err := os.OpenFile(file, os.O_WRONLY, 0); err == nil {
			_, _ = f.WriteString(boostLasts)
			f.Close()
		}
		if rest(ctx, every) != nil {
			return
		}
	}
}
