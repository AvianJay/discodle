package kindle

import (
	"os"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Requests from linux/input.h. Each reads a fixed-size block into our buffer.
func evioc(nr, size uintptr) uintptr { return 2<<30 | size<<16 | 'E'<<8 | nr }

func evctl(f *os.File, req uintptr, p unsafe.Pointer) bool {
	// Fd would turn a pollable descriptor back into a blocking one. Keep
	// Read interruptible by Close even if nobody touches the panel again.
	raw, err := f.SyscallConn()
	if err != nil {
		return false
	}
	var ok bool
	err = raw.Control(func(fd uintptr) {
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(p))
		ok = errno == 0
	})
	return err == nil && ok
}

type absInfo struct{ Value, Min, Max, Fuzz, Flat, Res int32 }

// struct input_event: a timeval of two longs, so 16 bytes on a 32-bit Kindle.
type inputEvent struct {
	Time       unix.Timeval
	Type, Code uint16
	Value      int32
}

// OpenTouch returns the first event device that reports slotted contacts with
// a position, or nil. A launcher without the right to read input devices
// simply has no gesture.
func OpenTouch() *Touch {
	for n := 0; n < 16; n++ {
		f, err := os.OpenFile("/dev/input/event"+strconv.Itoa(n), os.O_RDONLY, 0)
		if err != nil {
			continue
		}
		if t := watchTouch(f); t != nil {
			return t
		}
		f.Close()
	}
	return nil
}

func watchTouch(f *os.File) *Touch {
	var bits [8]byte // EVIOCGBIT(EV_ABS): one bit per axis, 64 axes
	if !evctl(f, evioc(0x20+evAbs, uintptr(len(bits))), unsafe.Pointer(&bits[0])) {
		return nil
	}
	for _, axis := range []int{absSlot, absX, absY, absID} {
		if bits[axis/8]&(1<<(axis%8)) == 0 {
			return nil
		}
	}
	var height, slot absInfo
	if !evctl(f, evioc(0x40+absY, unsafe.Sizeof(height)), unsafe.Pointer(&height)) || height.Max <= height.Min ||
		!evctl(f, evioc(0x40+absSlot, unsafe.Sizeof(slot)), unsafe.Pointer(&slot)) {
		return nil
	}
	// Fifteen percent of the panel: 217 of a PW4's 1448 rows, about 18 mm.
	finder := swipeFinder{travel: (height.Max - height.Min) * 15 / 100, slot: int(slot.Value)}
	// Where each slot stands now, for a finger that lands exactly there.
	for _, axis := range []uint32{absX, absY} {
		var state struct {
			Code   uint32
			Values [maxSlots]int32
		}
		state.Code = axis
		if evctl(f, evioc(0x0a, unsafe.Sizeof(state)), unsafe.Pointer(&state)) {
			for i, v := range state.Values {
				if axis == absX {
					finder.slots[i].x = v
				} else {
					finder.slots[i].y = v
				}
			}
		}
	}
	t := newTouch(finder, func() { f.Close() })
	go func() {
		var e inputEvent
		size := int(unsafe.Sizeof(e))
		buf := make([]byte, size*64)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return // Closed, or the device went away. No retry loop.
			}
			for i := 0; i+size <= n; i += size {
				e = *(*inputEvent)(unsafe.Pointer(&buf[i]))
				at := time.Duration(int64(e.Time.Sec))*time.Second + time.Duration(int64(e.Time.Usec))*time.Microsecond
				t.take(touchEvent{at: at, kind: e.Type, code: e.Code, value: e.Value})
			}
		}
	}()
	return t
}
