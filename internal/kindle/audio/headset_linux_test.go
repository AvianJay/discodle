package audio

import (
	"errors"
	"net"
	"testing"

	"golang.org/x/sys/unix"

	sound "discodle/internal/audio"
)

// A headset that accepts the link and then keeps quiet has no microphone for
// us. One that fell silent is lost, and may come back.
func TestHeadsetSilence(t *testing.T) {
	for name, tc := range map[string]struct {
		packets int
		want    error
	}{"from the start": {0, sound.ErrNoMicrophone}, "later": {3, sound.ErrLost}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ends, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(ends[0])
			defer unix.Close(ends[1])
			near, far := net.Pipe()
			defer far.Close()
			l := newLine(near, false, nil)
			defer l.close()
			h := &headset{line: l, trace: func(string) {}, sco: ends[0], size: 48, codec: codecCVSD}
			h.Listen(true)
			for range tc.packets {
				if _, err := unix.Write(ends[1], make([]byte, 48)); err != nil {
					t.Fatal(err)
				}
			}
			heard := 0
			err = h.Run(t.Context(), func([]int16) {}, func(pcm []int16) { heard += len(pcm) })
			if !errors.Is(err, tc.want) || heard != 24*tc.packets {
				t.Errorf("%v after %d samples", err, heard)
			}
		})
	}
}
