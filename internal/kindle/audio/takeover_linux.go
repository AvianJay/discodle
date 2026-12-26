package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The firmware's Bluetooth service plays to headphones but has no way to
// record from them. For a call it is switched off through its own property, as
// the Bluetooth switch in Settings does, and switched on again afterwards. No
// file of the system is changed.

// toolPath is all of the environment that the firmware's tools get to see.
var toolPath = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}

func lipc(limit time.Duration, tool string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = toolPath
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// stockBluetooth works the service's switch. The second number is the user of
// Bluetooth that asks: 1 is the VoiceView screen reader, 2 is all other audio.
// The service remembers the last value for each of them.
func stockBluetooth(on bool) error {
	value := "0:2"
	if on {
		value = "1:2"
	}
	_, err := lipc(15*time.Second, setProp, btfd, "BTenable", value)
	return err
}

// borrow prepares a loan of the chip. Nothing happens before take.
func borrow() *loan {
	return &loan{
		set: stockBluetooth,
		running: func() bool {
			_, service := findHardware("/proc")
			return service.running()
		},
		free: func() bool {
			_, service := findHardware("/proc")
			power, err := os.ReadFile(btEnable)
			return !service.running() && err == nil && strings.TrimSpace(string(power)) == "0"
		},
		ready: func() bool {
			state, _ := lipc(patience, getProp, btfd, "BTstate")
			return state == "1" || state == "2"
		},
		cut: powerDown,
		protect: func() (func(), error) {
			g, err := newGuard(setProp + " " + btfd + " BTenable 1:2")
			if err != nil {
				return nil, err
			}
			return g.dismiss, nil
		},
		now:   time.Now,
		pause: time.Sleep,
	}
}

// takeover uses the chip while the firmware's service is off.
type takeover struct {
	loan   *loan
	taken  bool
	began  time.Time // when the service was told to go
	early  bool      // it was connected to headphones until then
	folder string    // of the firmware, with what it knows about headsets
	local  address
	bonds  []bond // the headsets that the Kindle is paired with, the latest first
	port   *uart
	ctl    *control
	index  uint16
	awake  *os.File
	trace  func(string)
}

func (t *takeover) step(format string, args ...any) { t.trace(fmt.Sprintf(format, args...)) }

// holdLatency keeps the processor out of its deepest idle state while the file
// is open. Waking from it takes 700 µs, but the serial port can only hold
// 32 bytes, or 160 µs, before it loses what the chip sends.
func holdLatency() (*os.File, error) {
	f, err := os.OpenFile("/dev/cpu_dma_latency", os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	const microseconds = 50
	if _, err := f.Write(binary.LittleEndian.AppendUint32(nil, microseconds)); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

var errVoiceView = errors.New("audio: Bluetooth is in use by VoiceView")

// pairings reads what the firmware's service knows: the address of the Kindle
// and its headsets, the latest first.
func pairings(folder string) (local address, bonds []bond, err error) {
	config, err := os.ReadFile(filepath.Join(folder, "bt_config.xml"))
	if err != nil {
		return local, nil, err
	}
	var ok bool
	if local, ok = parseAdapter(config); !ok {
		return local, nil, errors.New("audio: no Bluetooth address")
	}
	devices, err := os.ReadFile(filepath.Join(folder, "bt_devices.xml"))
	if err != nil {
		return local, nil, err
	}
	if bonds = parseBonds(devices); len(bonds) == 0 {
		return local, nil, errNoHeadset
	}
	return local, bonds, nil
}

// begin takes the chip over. On an error everything is already undone.
func (t *takeover) begin(ctx context.Context) (err error) {
	hw, service := findHardware("/proc")
	if !service.daemon || !service.server || hw.port == "" || hw.patch == "" || hw.state == "" {
		return errors.New("audio: Bluetooth is off, or not a Broadcom chip")
	}
	// 2 means that nothing but ordinary audio uses Bluetooth. The screen
	// reader would keep the service running and lose its voice.
	if mode, err := lipc(patience, getProp, btfd, "currentBTOperatingMode"); err != nil || mode != "2" {
		return errVoiceView
	}
	t.folder = hw.state
	if t.local, t.bonds, err = pairings(t.folder); err != nil {
		return err
	}
	patch, err := os.ReadFile(hw.patch)
	if err != nil {
		return err
	}
	t.early = outputReady()
	t.step("switching the stock service off; headphones were connected: %v", t.early)
	t.began = time.Now()
	if err := t.loan.take(ctx); err != nil {
		return err
	}
	t.taken = true
	defer func() {
		if err != nil {
			err = errors.Join(err, t.end())
		}
	}()
	t.step("stock service is off; powering the chip")
	if t.awake, err = holdLatency(); err != nil {
		return err
	}
	if err := hw.powerUp(ctx); err != nil {
		return err
	}
	if t.port, err = openUART(hw.port); err != nil {
		return err
	}
	if err := t.port.wake(ctx); err != nil {
		return err
	}
	t.step("the chip answers")
	if err := t.port.load(ctx, patch, t.local); err != nil {
		return err
	}
	t.step("firmware patch loaded")
	if t.ctl, err = openControl(); err != nil {
		return err
	}
	if t.index, err = t.port.attach(); err != nil {
		return err
	}
	if err := t.ctl.prepare(ctx, t.index, t.local, t.bonds); err != nil {
		return err
	}
	_ = lead(t.index)
	// Synchronous audio goes over the serial port instead of the chip's own
	// audio pins, which are not connected to anything here.
	if err := hciCommand(t.index, vscSCO, []byte{1, 2, 0, 1, 1}); err != nil {
		return err
	}
	t.step("kernel adapter is ready")
	return nil
}

// end gives the chip back. It can be called more than once.
func (t *takeover) end() error {
	if !t.taken {
		return nil
	}
	t.taken = false
	if t.ctl != nil {
		_, _ = t.ctl.call(t.index, mgPowered, 0)
		_ = t.ctl.close()
		t.ctl = nil
	}
	if t.port != nil {
		_ = t.port.close()
		t.port = nil
	}
	if t.awake != nil {
		_ = t.awake.Close()
		t.awake = nil
	}
	t.step("switching the stock service on")
	return t.loan.give()
}
