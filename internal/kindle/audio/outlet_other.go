//go:build !linux

package audio

import (
	"context"

	sound "discodle/internal/audio"
)

// Outlet only exists on a Kindle.
type Outlet struct {
	Button func()
	Trace  func(string)
}

func New() *Outlet { return nil }

func (*Outlet) Microphone() bool    { return false }
func (*Outlet) Awake(bool)          {}
func (*Outlet) Release()            {}
func (*Outlet) Choose(string, bool) {}

func (*Outlet) Headsets() []sound.Headset { return nil }
func (*Outlet) Open(context.Context, bool, bool) (sound.Device, error) {
	return nil, sound.ErrUnsupported
}
