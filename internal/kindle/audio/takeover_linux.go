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
// record from them. For a call with a microphone it is switched off through
// its own property, as the Bluetooth switch in Settings does, and switched on
// again afterwards. No file of the system is changed.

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
	loan  *loan
	taken bool
	hw    hardware
	local address
	peer  bond
	port  *uart
	ctl   *control
	index uint16
	awake *os.File
	trace func(string)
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

var (
	errVoiceView = errors.New("audio: Bluetooth is in use by VoiceView")
	errAway      = errors.New("audio: headset not reachable")
)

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
	t.hw = hw
	config, err := os.ReadFile(filepath.Join(hw.state, "bt_config.xml"))
	if err != nil {
		return err
	}
	var ok bool
	if t.local, ok = parseAdapter(config); !ok {
		return errors.New("audio: no Bluetooth address")
	}
	devices, err := os.ReadFile(filepath.Join(hw.state, "bt_devices.xml"))
	if err != nil {
		return err
	}
	bonds := parseBonds(devices)
	if len(bonds) == 0 {
		return errNoHeadset
	}
	t.peer = bonds[0]
	patch, err := os.ReadFile(hw.patch)
	if err != nil {
		return err
	}
	t.step("switching the stock service off")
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
	if err := t.ctl.prepare(ctx, t.index, t.local, t.peer); err != nil {
		return err
	}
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

// services asks the headset how it can carry a call.
func (t *takeover) services(ctx context.Context) (handsFree, headset service, err error) {
	conn, err := dialL2CAP(ctx, t.peer.addr, 1)
	if err != nil {
		return handsFree, headset, fmt.Errorf("%w: %w", errAway, err)
	}
	defer conn.Close()
	ask := func(id, uuid uint16) (service, error) {
		var records, cont []byte
		for range 16 {
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := conn.Write(sdpQuery(id, uuid, cont)); err != nil {
				return service{}, err
			}
			b := make([]byte, 2048)
			n, err := conn.Read(b)
			if err != nil {
				return service{}, err
			}
			part, next, err := sdpAnswer(id, b[:n])
			if err != nil {
				return service{}, err
			}
			records = append(records, part...)
			if cont = append([]byte(nil), next...); len(cont) == 0 {
				break
			}
		}
		s, _ := findService(records)
		return s, nil
	}
	if handsFree, err = ask(1, uuidHandsFree); err != nil {
		return handsFree, headset, err
	}
	headset, err = ask(2, uuidHeadset)
	return handsFree, headset, err
}
