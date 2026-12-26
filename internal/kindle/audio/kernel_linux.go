package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The kernel's own Bluetooth stack, through its management and data sockets.
// No daemon is involved.

const (
	protoL2CAP  = 0
	protoHCI    = 1
	protoSCO    = 2
	protoRFCOMM = 3

	channelRaw     = 0
	channelControl = 3

	solHCI       = 0
	solL2CAP     = 6
	solSCO       = 17
	solBluetooth = 274
	hciFilter    = 2
	hciLinkMode  = 0x400448e2 // HCISETLINKMODE
	l2capOptions = 1
	l2capInfo    = 2
	btSecurity   = 4
	btVoice      = 11
	scoOptions   = 1

	voiceTransparent = 0x0003
	voiceCVSD        = 0x0060
)

func openControl() (*control, error) {
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, protoHCI)
	if err != nil {
		return nil, err
	}
	if err := unix.Bind(fd, &unix.SockaddrHCI{Dev: noAdapter, Channel: channelControl}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return newControl(os.NewFile(uintptr(fd), "bluetooth management")), nil
}

// lead makes the Kindle set the pace also for a headset that calls by itself,
// as phones do. Whoever leads decides when a silent connection is lost.
func lead(index uint16) error {
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_RAW|unix.SOCK_CLOEXEC, protoHCI)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	const accept, central = 0x8000, 1
	req := struct {
		index, _ uint16
		mode     uint32
	}{index, 0, accept | central}
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), hciLinkMode, uintptr(unsafe.Pointer(&req))); e != 0 {
		return e
	}
	return nil
}

// hciCommand sends one command to the running adapter past the stack, for the
// few settings that the stack does not know.
func hciCommand(index, op uint16, params []byte) error {
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, protoHCI)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	// Events only, and of those only "command complete" for this command.
	filter := struct {
		types  uint32
		events [2]uint32
		op     uint16
		_      uint16
	}{1 << 4, [2]uint32{1 << 0x0e, 0}, op, 0}
	if _, _, e := unix.Syscall6(unix.SYS_SETSOCKOPT, uintptr(fd), solHCI, hciFilter, uintptr(unsafe.Pointer(&filter)), unsafe.Sizeof(filter), 0); e != 0 {
		return e
	}
	if err := unix.Bind(fd, &unix.SockaddrHCI{Dev: index, Channel: channelRaw}); err != nil {
		return err
	}
	if _, err := unix.Write(fd, append([]byte{1, byte(op), byte(op >> 8), byte(len(params))}, params...)); err != nil {
		return err
	}
	until := time.Now().Add(2 * time.Second)
	for {
		left := time.Until(until)
		if left <= 0 {
			return errChipSilent
		}
		p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		if n, err := unix.Poll(p, int(left/time.Millisecond)+1); err == unix.EINTR || err == nil && n == 0 {
			continue
		} else if err != nil {
			return err
		}
		var b [260]byte
		n, err := unix.Read(fd, b[:])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if n >= 7 && b[1] == 0x0e && binary.LittleEndian.Uint16(b[4:]) == op {
			if b[6] != 0 {
				return fmt.Errorf("audio: the Bluetooth chip refused %04x (%02x)", op, b[6])
			}
			return nil
		}
	}
}

// dialBluetooth connects one non-blocking socket.
func dialBluetooth(ctx context.Context, kind, proto int, limit time.Duration, setup func(fd int) error, connect func(fd int) error) (int, error) {
	fd, err := unix.Socket(unix.AF_BLUETOOTH, kind|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, proto)
	if err != nil {
		return -1, err
	}
	fail := func(err error) (int, error) { unix.Close(fd); return -1, err }
	if setup != nil {
		if err := setup(fd); err != nil {
			return fail(err)
		}
	}
	if err := connect(fd); err != nil && err != unix.EINPROGRESS && err != unix.EAGAIN {
		return fail(err)
	}
	for until := time.Now().Add(limit); ; {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		if time.Now().After(until) {
			return fail(os.ErrDeadlineExceeded)
		}
		p := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLOUT}}
		n, err := unix.Poll(p, 100)
		if err != nil && err != unix.EINTR {
			return fail(err)
		}
		if n <= 0 {
			continue
		}
		code, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ERROR)
		if err != nil {
			return fail(err)
		}
		if code != 0 {
			return fail(unix.Errno(code))
		}
		if p[0].Revents&unix.POLLOUT != 0 {
			break
		}
	}
	return fd, nil
}

// pollable lets deadlines and Close work on a blocked reader.
func pollable(fd int, err error) (*os.File, error) {
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "bluetooth"), nil
}

// secure asks for an encrypted link, which the existing pairing makes possible.
func secure(fd int) error {
	level := [2]uint8{2, 0}
	if _, _, e := unix.Syscall6(unix.SYS_SETSOCKOPT, uintptr(fd), solBluetooth, btSecurity, uintptr(unsafe.Pointer(&level)), unsafe.Sizeof(level), 0); e != 0 {
		return e
	}
	return nil
}

// A page takes at most five seconds, and all of the following ones less.
const dialLimit = 12 * time.Second

// dialL2CAP connects to a service of the headset. If there is no connection
// to the headset yet, the chip calls it.
func dialL2CAP(ctx context.Context, peer address, psm uint16, setup func(fd int) error) (int, error) {
	return dialBluetooth(ctx, unix.SOCK_SEQPACKET, protoL2CAP, dialLimit, setup, func(fd int) error {
		return unix.Connect(fd, &unix.SockaddrL2{PSM: psm, Addr: peer.printed()})
	})
}

// patiently repeats an attempt while the kernel is still closing an earlier
// connection of the same kind, which takes a moment. With refused, it also
// does if the headset says no. One that has called may be busy with its own
// attempt, and when both sides prove who they are at the same moment, that
// goes wrong.
func patiently(ctx context.Context, refused bool, dial func() (int, error)) (int, error) {
	for until := time.Now().Add(2 * time.Second); ; {
		fd, err := dial()
		pause := 50 * time.Millisecond
		switch {
		case refused && errors.Is(err, unix.ECONNREFUSED):
			pause = 300 * time.Millisecond
		case !errors.Is(err, unix.EBUSY) && !errors.Is(err, unix.ECONNRESET):
			return fd, err
		}
		if time.Now().After(until) || rest(ctx, pause) != nil {
			return fd, err
		}
	}
}

// dialTune connects to the part of the headset that takes commands for music.
func dialTune(ctx context.Context, peer address) (*os.File, error) {
	return pollable(patiently(ctx, true, func() (int, error) { return dialL2CAP(ctx, peer, psmMusic, secure) }))
}

// dialRFCOMM connects to the telephone part of the headset.
func dialRFCOMM(ctx context.Context, peer address, channel uint8) (*os.File, error) {
	return pollable(patiently(ctx, true, func() (int, error) {
		return dialBluetooth(ctx, unix.SOCK_STREAM, protoRFCOMM, dialLimit, secure, func(fd int) error {
			return unix.Connect(fd, &unix.SockaddrRFCOMM{Addr: peer, Channel: channel})
		})
	}))
}

// handleOf is the number of the connection below an L2CAP channel.
func handleOf(f *os.File) (handle uint16, err error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	var info struct {
		handle uint16
		_      [4]byte // what kind of device it is
	}
	n := uint32(unsafe.Sizeof(info))
	if e := raw.Control(func(fd uintptr) {
		if _, _, e := unix.Syscall6(unix.SYS_GETSOCKOPT, fd, solL2CAP, l2capInfo, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&n)), 0); e != 0 {
			err = e
		}
	}); e != nil {
		return 0, e
	}
	return info.handle, err
}

// dialMusic opens the channel for the sound itself and returns the size of the
// largest packet that the headphones take.
func dialMusic(ctx context.Context, peer address) (fd, size int, err error) {
	fd, err = dialBluetooth(ctx, unix.SOCK_SEQPACKET, protoL2CAP, dialLimit, func(fd int) error {
		// The kernel would keep seconds of sound for headphones that are out
		// of reach for a moment. This is about a tenth of one.
		_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_SNDBUF, 4096)
		return secure(fd)
	}, func(fd int) error {
		return unix.Connect(fd, &unix.SockaddrL2{PSM: psmMusic, Addr: peer.printed()})
	})
	if err != nil {
		return -1, 0, err
	}
	var o struct {
		out, in, flush     uint16
		mode, check, tries uint8
		window             uint16
	}
	n := uint32(unsafe.Sizeof(o))
	if _, _, e := unix.Syscall6(unix.SYS_GETSOCKOPT, uintptr(fd), solL2CAP, l2capOptions, uintptr(unsafe.Pointer(&o)), uintptr(unsafe.Pointer(&n)), 0); e != 0 {
		unix.Close(fd)
		return -1, 0, e
	}
	return fd, int(o.out), nil
}

// dialSCO opens the synchronous audio link and returns the size of the largest
// packet it takes.
func dialSCO(ctx context.Context, local, peer address, voice uint16) (int, int, error) {
	type sockaddr struct {
		family uint16
		addr   address
	}
	fd, err := patiently(ctx, false, func() (int, error) {
		return dialBluetooth(ctx, unix.SOCK_SEQPACKET, protoSCO, 8*time.Second, func(fd int) error {
			sa := sockaddr{unix.AF_BLUETOOTH, local}
			if _, _, e := unix.Syscall(unix.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(&sa)), unsafe.Sizeof(sa)); e != 0 {
				return e
			}
			_, _, e := unix.Syscall6(unix.SYS_SETSOCKOPT, uintptr(fd), solBluetooth, btVoice, uintptr(unsafe.Pointer(&voice)), unsafe.Sizeof(voice), 0)
			if e != 0 {
				return e
			}
			return nil
		}, func(fd int) error {
			sa := sockaddr{unix.AF_BLUETOOTH, peer}
			if _, _, e := unix.Syscall(unix.SYS_CONNECT, uintptr(fd), uintptr(unsafe.Pointer(&sa)), unsafe.Sizeof(sa)); e != 0 {
				return e
			}
			return nil
		})
	})
	if err != nil {
		return -1, 0, err
	}
	var mtu uint16
	size := uint32(unsafe.Sizeof(mtu))
	if _, _, e := unix.Syscall6(unix.SYS_GETSOCKOPT, uintptr(fd), solSCO, scoOptions, uintptr(unsafe.Pointer(&mtu)), uintptr(unsafe.Pointer(&size)), 0); e != 0 || mtu == 0 {
		mtu = 48
	}
	return fd, int(mtu), nil
}
