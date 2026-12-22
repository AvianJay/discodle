package kindle

import (
	"bytes"
	"os"
	"strconv"
)

// Online reports whether the device has a default route. Without one no
// request can work; it would only take fifteen seconds to say so. Nothing is
// sent and Wi-Fi is not switched on. When the kernel's tables cannot be read
// the answer is yes, and the request itself will tell.
func Online() bool {
	v4, err := os.ReadFile("/proc/net/route")
	if err != nil || defaultRoute(v4) {
		return true
	}
	v6, err := os.ReadFile("/proc/net/ipv6_route")
	return err == nil && defaultRoute6(v6)
}

const (
	routeUp      = 1 << 0
	routeGateway = 1 << 1
	routeReject  = 1 << 9
)

func routeFlags(field []byte) uint64 {
	n, _ := strconv.ParseUint(string(field), 16, 64)
	return n
}

// Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT
func defaultRoute(table []byte) bool {
	for _, row := range bytes.Split(table, []byte("\n")) {
		f := bytes.Fields(row)
		if len(f) >= 8 && string(f[1]) == "00000000" && string(f[7]) == "00000000" && string(f[0]) != "lo" &&
			routeFlags(f[3])&(routeUp|routeReject) == routeUp {
			return true
		}
	}
	return false
}

// Destination length source length next-hop metric refcount use flags device.
// Every kernel lists an unreachable default on lo, which is not a network.
func defaultRoute6(table []byte) bool {
	for _, row := range bytes.Split(table, []byte("\n")) {
		f := bytes.Fields(row)
		if len(f) >= 10 && string(f[1]) == "00" && len(bytes.Trim(f[0], "0")) == 0 && string(f[9]) != "lo" &&
			routeFlags(f[8])&(routeUp|routeGateway|routeReject) == routeUp|routeGateway {
			return true
		}
	}
	return false
}
