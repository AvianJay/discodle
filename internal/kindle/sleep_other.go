//go:build !linux

package kindle

import "time"

// Suspended is only known on the device.
func Suspended() time.Duration { return 0 }
