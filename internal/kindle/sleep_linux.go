package kindle

import (
	"time"

	"golang.org/x/sys/unix"
)

// Suspended is how long the device has been asleep since it started. The boot
// clock runs through a suspend and the monotonic clock, which every timer and
// timeout in this program uses, stands still. A growing difference is the
// only sign of a nap that needs no power manager, event or extra process.
func Suspended() time.Duration {
	var boot, awake unix.Timespec
	// In this order the time between the two calls counts as sleep, not as
	// its opposite. It is well under a microsecond either way.
	if unix.ClockGettime(unix.CLOCK_MONOTONIC, &awake) != nil || unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot) != nil {
		return 0
	}
	return time.Duration(boot.Nano() - awake.Nano())
}
