package audio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The daemon outlives its server for a moment, in which it
// still changes the clock of the port. A Kindle stood still and restarted when
// that was taken for the end of the service.
func TestStockService(t *testing.T) {
	const (
		daemon = "btd -f"
		server = "bsa_server -d /dev/ttymxc2 -u /var/local/zbluetooth/ -p /opt/chip.patch"
	)
	for name, tc := range map[string]struct {
		processes []string
		want      stock
	}{
		"at work":  {[]string{"init", "btfd -f", daemon, server}, stock{daemon: true, server: true}},
		"starting": {[]string{"init", "btfd -f", "/usr/bin/" + daemon}, stock{daemon: true}},
		"stopping": {[]string{"init", "btfd -f", daemon, "sh -c echo 0 > /proc/bluetooth/sleep/uart_clk"}, stock{daemon: true}},
		"gone":     {[]string{"init", "btfd -f", "vi btd", ""}, stock{}},
	} {
		t.Run(name, func(t *testing.T) {
			proc := t.TempDir()
			for i, line := range tc.processes {
				dir := filepath.Join(proc, string(rune('1'+i))+"00")
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(strings.ReplaceAll(line, " ", "\x00")+"\x00"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			h, got := findHardware(proc)
			if got != tc.want || got.running() != (name != "gone") {
				t.Errorf("%+v, want %+v", got, tc.want)
			}
			if want := (hardware{"/dev/ttymxc2", "/opt/chip.patch", "/var/local/zbluetooth/"}); got.server && h != want {
				t.Errorf("%+v", h)
			}
		})
	}
	if _, s := findHardware(filepath.Join(t.TempDir(), "none")); !s.running() {
		t.Error("nothing is known, but the chip counts as free")
	}
}
