package main

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// monitor counts what passes between the kernel and the Bluetooth chip. It
// prints codes, sizes and times only, never an address, a name, a key or audio.
type monitor struct {
	fd    int
	mu    sync.Mutex
	began time.Time
	count map[string]int
	gaps  []float64
	last  time.Time
	trace func(string)
}

func startMonitor(trace func(string)) (*monitor, error) {
	fd, err := unix.Socket(unix.AF_BLUETOOTH, unix.SOCK_RAW|unix.SOCK_CLOEXEC, 1)
	if err != nil {
		return nil, err
	}
	if err := unix.Bind(fd, &unix.SockaddrHCI{Dev: 0xffff, Channel: 2}); err != nil {
		unix.Close(fd)
		return nil, err
	}
	m := &monitor{fd: fd, count: map[string]int{}, trace: trace}
	go m.run()
	return m, nil
}

func (m *monitor) run() {
	b := make([]byte, 4096)
	for {
		n, err := unix.Read(m.fd, b)
		if err != nil {
			return
		}
		if n < 6 {
			continue
		}
		kind, p := binary.LittleEndian.Uint16(b), b[6:n]
		m.mu.Lock()
		switch kind {
		case 2:
			if len(p) >= 3 {
				op := binary.LittleEndian.Uint16(p)
				extra := ""
				if op == 0x0428 && len(p) >= 20 { // set up synchronous connection, without the handle
					extra = fmt.Sprintf(" % x", p[5:])
				}
				if op == 0x0428 {
					m.trace(fmt.Sprintf("  command %04x%s", op, extra))
				}
			}
		case 3:
			if len(p) >= 2 && p[0] != 0x13 {
				extra := ""
				switch {
				case p[0] == 0x2c && len(p) >= 19: // synchronous connection complete
					extra = fmt.Sprintf(" status %02x type %d interval %d window %d rx %d tx %d air %d", p[2], p[11], p[12], p[13],
						binary.LittleEndian.Uint16(p[14:]), binary.LittleEndian.Uint16(p[16:]), p[18])
				case p[0] == 0x0e && len(p) >= 6:
					extra = fmt.Sprintf(" for %04x status %02x", binary.LittleEndian.Uint16(p[3:]), p[5])
				case p[0] == 0x0f && len(p) >= 6:
					extra = fmt.Sprintf(" for %04x status %02x", binary.LittleEndian.Uint16(p[4:]), p[2])
				case p[0] == 0x05 && len(p) >= 6:
					extra = fmt.Sprintf(" reason %02x", p[5])
				}
				if p[0] == 0x2c || p[0] == 0x05 {
					m.trace(fmt.Sprintf("  event %02x%s", p[0], extra))
				}
			}
		case 6, 7:
			if len(p) >= 3 {
				name := "sco tx"
				if kind == 7 {
					name = fmt.Sprintf("sco rx flag %d", p[1]>>4&3)
					now := time.Now()
					if m.began.IsZero() {
						m.began = now
					} else if len(m.gaps) < 20000 {
						m.gaps = append(m.gaps, now.Sub(m.last).Seconds()*1000)
					}
					m.last = now
				}
				m.count[fmt.Sprintf("%s len %d", name, p[2])]++
			}
		}
		m.mu.Unlock()
	}
}

func (m *monitor) report() {
	m.mu.Lock()
	defer m.mu.Unlock()
	var keys []string
	for k := range m.count {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	spent := m.last.Sub(m.began).Seconds()
	for _, k := range keys {
		m.trace(fmt.Sprintf("  %-24s %6d  %.1f/s", k, m.count[k], float64(m.count[k])/spent))
	}
	if n := len(m.gaps); n > 0 {
		var head []string
		for _, g := range m.gaps[:min(n, 24)] {
			head = append(head, fmt.Sprintf("%.1f", g))
		}
		sorted := append([]float64(nil), m.gaps...)
		sort.Float64s(sorted)
		m.trace(fmt.Sprintf("  gaps ms: first %s; median %.2f p90 %.2f p99 %.2f max %.1f", strings.Join(head, " "),
			sorted[n/2], sorted[n*9/10], sorted[n*99/100], sorted[n-1]))
	}
}
