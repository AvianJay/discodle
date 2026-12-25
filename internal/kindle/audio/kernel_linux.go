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
	noDevice       = 0xffff

	solHCI       = 0
	solSCO       = 17
	solBluetooth = 274
	hciFilter    = 2
	btSecurity   = 4
	btVoice      = 11
	scoOptions   = 1

	voiceTransparent = 0x0003
	voiceCVSD        = 0x0060
)

// control is the kernel's Bluetooth management interface.
type control struct {
	fd     int
	index  uint16
	events []note
}

type note struct {
	code uint16
	data []byte
}

const (
	mgIndexList   = 0x0003
	mgInfo        = 0x0004
	mgPowered     = 0x0005
	mgBondable    = 0x0009
	mgSSP         = 0x000b
	mgLE          = 0x000d
	mgClass       = 0x000e
	mgName        = 0x000f
	mgLinkKeys    = 0x0012
	mgCapability  = 0x0018
	mgDone        = 0x0001
	mgStatus      = 0x0002
	mgAuthFailed  = 0x0011
	mgConnected   = 0x000b
	mgDisconnect  = 0x000c
	statusTimeout = 3 * time.Second
)

func openControl() (*control, error) {
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, protoHCI)
	if err != nil {
		return nil, err
	}
	if err := unix.Bind(fd, &unix.SockaddrHCI{Dev: noDevice, Channel: channelControl}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return &control{fd: fd, index: noDevice}, nil
}

func (c *control) close() error { return unix.Close(c.fd) }

// next waits for one message from the kernel.
func (c *control) next(until time.Time) (note, uint16, error) {
	for {
		left := time.Until(until)
		if left <= 0 {
			return note{}, 0, os.ErrDeadlineExceeded
		}
		p := []unix.PollFd{{Fd: int32(c.fd), Events: unix.POLLIN}}
		if n, err := unix.Poll(p, int(left/time.Millisecond)+1); err == unix.EINTR || err == nil && n == 0 {
			continue
		} else if err != nil {
			return note{}, 0, err
		}
		b := make([]byte, 1024)
		n, err := unix.Read(c.fd, b)
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil {
			return note{}, 0, err
		}
		if n < 6 {
			continue
		}
		return note{binary.LittleEndian.Uint16(b), b[6:n]}, binary.LittleEndian.Uint16(b[2:]), nil
	}
}

func (c *control) call(index, op uint16, params ...byte) ([]byte, error) {
	b := binary.LittleEndian.AppendUint16(nil, op)
	b = binary.LittleEndian.AppendUint16(b, index)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(params)))
	if _, err := unix.Write(c.fd, append(b, params...)); err != nil {
		return nil, fmt.Errorf("audio: management %04x: %w", op, err)
	}
	for until := time.Now().Add(statusTimeout); ; {
		n, _, err := c.next(until)
		if err != nil {
			return nil, fmt.Errorf("audio: management %04x: %w", op, err)
		}
		if (n.code == mgDone || n.code == mgStatus) && len(n.data) >= 3 && binary.LittleEndian.Uint16(n.data) == op {
			if n.data[2] != 0 {
				return nil, fmt.Errorf("audio: management %04x refused (%02x)", op, n.data[2])
			}
			return n.data[3:], nil
		}
		if len(c.events) < 64 {
			c.events = append(c.events, n)
		}
	}
}

// prepare waits for the new adapter, checks its address and teaches it the
// pairing that the firmware's service made.
func (c *control) prepare(ctx context.Context, index uint16, local address, peer bond) error {
	c.index = index
	for until := time.Now().Add(8 * time.Second); ; {
		list, err := c.call(noDevice, mgIndexList)
		if err != nil {
			return err
		}
		found := false
		for i := 2; i+1 < len(list); i += 2 {
			found = found || binary.LittleEndian.Uint16(list[i:]) == index
		}
		if found {
			break
		}
		if time.Now().After(until) {
			return errors.New("audio: the kernel did not start the Bluetooth adapter")
		}
		if err := rest(ctx, 100*time.Millisecond); err != nil {
			return err
		}
	}
	info, err := c.call(index, mgInfo)
	if err != nil {
		return err
	}
	if len(info) < 6 || address(info[:6]) != local {
		return errors.New("audio: the Bluetooth adapter has another address")
	}
	// Power first, or the kernel switches the adapter off again by itself.
	if _, err := c.call(index, mgPowered, 1); err != nil {
		return err
	}
	keys := []byte{0, 1, 0}
	keys = append(keys, peer.addr[:]...)
	keys = append(keys, 0, peer.kind)
	keys = append(keys, peer.key[:]...)
	keys = append(keys, 0)
	name := make([]byte, 260)
	copy(name, "Kindle")
	for _, step := range []struct {
		op     uint16
		params []byte
		must   bool
	}{
		{mgSSP, []byte{1}, false},
		{mgCapability, []byte{3}, false}, // no input, no output
		{mgLinkKeys, keys, true},
		{mgBondable, []byte{0}, false},      // nothing new is paired here
		{mgClass, []byte{2, 3 << 2}, false}, // a phone, for hands-free headsets
		{mgName, name, false},
	} {
		if _, err := c.call(index, step.op, step.params...); err != nil && step.must {
			return err
		}
	}
	return nil
}

// hciCommand sends one command to the running adapter past the stack. It is
// used for the one vendor setting the stack does not know.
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

func dialL2CAP(ctx context.Context, peer address, psm uint16) (*os.File, error) {
	return pollable(dialBluetooth(ctx, unix.SOCK_SEQPACKET, protoL2CAP, 12*time.Second, nil, func(fd int) error {
		return unix.Connect(fd, &unix.SockaddrL2{PSM: psm, Addr: peer.printed()})
	}))
}

func dialRFCOMM(ctx context.Context, peer address, channel uint8) (*os.File, error) {
	return pollable(dialBluetooth(ctx, unix.SOCK_STREAM, protoRFCOMM, 12*time.Second, func(fd int) error {
		// Hands-free audio is only allowed on an encrypted link.
		level := [2]uint8{2, 0}
		_, _, e := unix.Syscall6(unix.SYS_SETSOCKOPT, uintptr(fd), solBluetooth, btSecurity, uintptr(unsafe.Pointer(&level)), unsafe.Sizeof(level), 0)
		if e != 0 {
			return e
		}
		return nil
	}, func(fd int) error {
		return unix.Connect(fd, &unix.SockaddrRFCOMM{Addr: peer, Channel: channel})
	}))
}

// dialSCO opens the synchronous audio link and returns the size of the largest
// packet it takes.
func dialSCO(ctx context.Context, local, peer address, voice uint16) (int, int, error) {
	type sockaddr struct {
		family uint16
		addr   address
	}
	fd, err := dialBluetooth(ctx, unix.SOCK_SEQPACKET, protoSCO, 8*time.Second, func(fd int) error {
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
