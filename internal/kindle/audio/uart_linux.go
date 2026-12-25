package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The Broadcom chip of an 8th to 10th generation Kindle hangs on a serial
// port. This file switches it on, loads the firmware's own patch file into it
// and hands the port to the kernel's Bluetooth stack. Nothing is written to
// flash; switching the chip off undoes all of it.

const (
	btEnable  = "/proc/bluetooth/btenable"
	btClock   = "/proc/bluetooth/sleep/uart_clk"
	btProto   = "/proc/bluetooth/sleep/proto"
	btWake    = "/proc/bluetooth/sleep/btwake"
	fastBaud  = 2000000 // what the firmware's own service uses
	resetBaud = 115200

	hciReset     = 0x0c03
	vscSetAddr   = 0xfc01
	vscBaud      = 0xfc18
	vscSCO       = 0xfc1c
	vscMini      = 0xfc2e
	vscLaunchRAM = 0xfc4e
)

func poke(path, value string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = f.WriteString(value)
	return errors.Join(err, f.Close())
}

func rest(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// hardware is where the firmware's service was told to find the chip, and the
// folder in which it keeps its pairings.
type hardware struct{ port, patch, state string }

// serialDevice names the port in its platform driver, such as 2034000.serial.
func (h hardware) serialDevice() (driver, device string, err error) {
	path, err := filepath.EvalSymlinks("/sys/class/tty/" + filepath.Base(h.port) + "/device")
	if err != nil {
		return "", "", err
	}
	driver, err = filepath.EvalSymlinks(filepath.Join(path, "driver"))
	return driver, filepath.Base(path), err
}

// powerUp follows the firmware's own order: fast clock for the port, bind it
// again so that the driver notices, then a clean power cycle of the chip.
func (h hardware) powerUp(ctx context.Context) error {
	driver, device, err := h.serialDevice()
	if err != nil {
		return err
	}
	if err := poke(btClock, "1"); err != nil {
		return err
	}
	if err := poke(filepath.Join(driver, "unbind"), device); err != nil {
		return err
	}
	// Bind again whatever happens: without the port nothing can use Bluetooth.
	time.Sleep(50 * time.Millisecond)
	if err := poke(filepath.Join(driver, "bind"), device); err != nil {
		return err
	}
	_ = poke(btProto, "0") // no sleeping during a call
	_ = poke(btWake, "0")  // active low: stay awake
	if err := poke(btEnable, "0"); err != nil {
		return err
	}
	if err := rest(ctx, 300*time.Millisecond); err != nil {
		return err
	}
	// Once more, in case a straggler of the firmware's service has asked for
	// the slow clock since. With that clock the kernel takes an interrupt from
	// this port without looking at its cause, so it never ends: the Kindle
	// stands still until its watchdog restarts it.
	if err := poke(btClock, "1"); err != nil {
		return err
	}
	if err := poke(btEnable, "1"); err != nil {
		return err
	}
	return rest(ctx, 300*time.Millisecond)
}

func powerDown() error {
	return errors.Join(poke(btEnable, "0"), poke(btClock, "0"))
}

// uart talks to the chip directly, before the kernel's stack takes over.
type uart struct {
	fd  int
	buf []byte
}

func openUART(path string) (*uart, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	u := &uart{fd: fd}
	if err := u.speed(resetBaud); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return u, nil
}

func (u *uart) speed(baud uint32) error {
	t, err := unix.IoctlGetTermios(u.fd, unix.TCGETS2)
	if err != nil {
		return err
	}
	t.Iflag, t.Oflag, t.Lflag = 0, 0, 0
	t.Cflag = unix.CS8 | unix.CREAD | unix.CLOCAL | unix.CRTSCTS | unix.BOTHER
	t.Ispeed, t.Ospeed = baud, baud
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	return unix.IoctlSetTermios(u.fd, unix.TCSETS2, t)
}

func (u *uart) flush() {
	_ = unix.IoctlSetInt(u.fd, unix.TCFLSH, unix.TCIOFLUSH)
	u.buf = nil
}

func (u *uart) wait(events int16, until time.Time) error {
	for {
		left := time.Until(until)
		if left <= 0 {
			return errChipSilent
		}
		p := []unix.PollFd{{Fd: int32(u.fd), Events: events}}
		n, err := unix.Poll(p, int(left/time.Millisecond)+1)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		if n > 0 {
			if p[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
				return errChipSilent
			}
			return nil
		}
	}
}

var errChipSilent = errors.New("audio: the Bluetooth chip does not answer")

func (u *uart) write(b []byte, until time.Time) error {
	for len(b) > 0 {
		n, err := unix.Write(u.fd, b)
		if n > 0 {
			b = b[n:]
			continue
		}
		if err != nil && err != unix.EAGAIN && err != unix.EINTR {
			return err
		}
		if err := u.wait(unix.POLLOUT, until); err != nil {
			return err
		}
	}
	return nil
}

func (u *uart) need(n int, until time.Time) error {
	for len(u.buf) < n {
		if err := u.wait(unix.POLLIN, until); err != nil {
			return err
		}
		var b [512]byte
		got, err := unix.Read(u.fd, b[:])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil {
			return err
		}
		u.buf = append(u.buf, b[:got]...)
	}
	return nil
}

// command sends one HCI command and returns the parameters of its answer.
func (u *uart) command(op uint16, params []byte, limit time.Duration) ([]byte, error) {
	until := time.Now().Add(limit)
	packet := append([]byte{1, byte(op), byte(op >> 8), byte(len(params))}, params...)
	if err := u.write(packet, until); err != nil {
		return nil, fmt.Errorf("%w (%04x)", err, op)
	}
	for {
		if err := u.need(3, until); err != nil {
			return nil, fmt.Errorf("%w (%04x)", err, op)
		}
		if u.buf[0] != 4 { // not an event: out of step, look at the next byte
			u.buf = u.buf[1:]
			continue
		}
		size := 3 + int(u.buf[2])
		if err := u.need(size, until); err != nil {
			return nil, fmt.Errorf("%w (%04x)", err, op)
		}
		event := u.buf[1:size:size]
		u.buf = u.buf[size:]
		if event[0] != 0x0e || len(event) < 6 || binary.LittleEndian.Uint16(event[3:]) != op {
			continue
		}
		if event[5] != 0 {
			return nil, fmt.Errorf("audio: the Bluetooth chip refused %04x (%02x)", op, event[5])
		}
		return event[6:], nil
	}
}

// load brings the chip from power-on to a patched, fast and addressed state.
func (u *uart) load(ctx context.Context, patch []byte, local address) error {
	u.flush()
	if _, err := u.command(hciReset, nil, time.Second); err != nil {
		// The first bytes after power-on may be lost.
		u.flush()
		if _, err = u.command(hciReset, nil, 2*time.Second); err != nil {
			return err
		}
	}
	rate := binary.LittleEndian.AppendUint32([]byte{0, 0}, fastBaud)
	faster := func() error {
		if _, err := u.command(vscBaud, rate, time.Second); err != nil {
			return err
		}
		if err := u.speed(fastBaud); err != nil {
			return err
		}
		return rest(ctx, 20*time.Millisecond)
	}
	if err := faster(); err != nil {
		return err
	}
	if _, err := u.command(vscMini, nil, time.Second); err != nil {
		return err
	}
	if err := rest(ctx, 50*time.Millisecond); err != nil {
		return err
	}
	for b := patch; len(b) > 0; {
		if len(b) < 3 || len(b) < 3+int(b[2]) {
			return errors.New("audio: damaged Bluetooth patch file")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		op, n := binary.LittleEndian.Uint16(b), 3+int(b[2])
		if _, err := u.command(op, b[3:n], time.Second); err != nil {
			return err
		}
		b = b[n:]
	}
	// The patched firmware starts at the speed of a fresh chip.
	if err := rest(ctx, 250*time.Millisecond); err != nil {
		return err
	}
	if err := u.speed(resetBaud); err != nil {
		return err
	}
	u.flush()
	if _, err := u.command(hciReset, nil, time.Second); err != nil {
		u.flush()
		if _, err = u.command(hciReset, nil, 2*time.Second); err != nil {
			return err
		}
	}
	if err := faster(); err != nil {
		return err
	}
	_, err := u.command(vscSetAddr, local[:], time.Second)
	return err
}

const (
	lineHCI      = 15         // N_HCI
	uartSetProto = 0x400455c8 // HCIUARTSETPROTO
	uartDevice   = 0x800455ca // HCIUARTGETDEVICE
)

// attach gives the port to the kernel and returns the number of the new
// Bluetooth adapter. It exists until the port is closed.
func (u *uart) attach() (uint16, error) {
	if err := unix.IoctlSetPointerInt(u.fd, unix.TIOCSETD, lineHCI); err != nil {
		return 0, fmt.Errorf("audio: line discipline: %w", err)
	}
	if err := unix.IoctlSetInt(u.fd, uartSetProto, 0); err != nil {
		return 0, fmt.Errorf("audio: HCI protocol: %w", err)
	}
	n, err := unix.IoctlRetInt(u.fd, uartDevice)
	if err != nil {
		return 0, fmt.Errorf("audio: HCI device: %w", err)
	}
	return uint16(n), nil
}

func (u *uart) close() error { return unix.Close(u.fd) }

// stock is what runs of the firmware's Bluetooth service. btd is the daemon,
// and bsa_server, which it starts, speaks to the chip.
type stock struct{ daemon, server bool }

// running is also true while the service starts or stops. On the way out btd
// ends the server, takes the power from the chip, asks for the slow clock of
// the port, and only then ends itself. Whoever uses the port before that gets
// the wrong clock; see powerUp.
func (s stock) running() bool { return s.daemon || s.server }

// findHardware reads the command line of the firmware's service, if that is
// running. The port and the patch file differ between models and versions.
func findHardware(proc string) (h hardware, s stock) {
	entries, err := os.ReadDir(proc)
	if err != nil {
		// Unknown, and nothing may be touched then.
		return h, stock{daemon: true}
	}
	for _, e := range entries {
		if e.Name()[0] < '1' || e.Name()[0] > '9' {
			continue
		}
		line, err := os.ReadFile(filepath.Join(proc, e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		args := strings.Split(strings.TrimRight(string(line), "\x00"), "\x00")
		switch filepath.Base(args[0]) {
		case "btd":
			s.daemon = true
		case "bsa_server":
			s.server = true
			for i := 1; i+1 < len(args); i++ {
				switch args[i] {
				case "-d":
					h.port = args[i+1]
				case "-p":
					h.patch = args[i+1]
				case "-u":
					h.state = args[i+1]
				}
			}
		}
	}
	return h, s
}
