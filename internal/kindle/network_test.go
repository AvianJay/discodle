package kindle

import "testing"

const routeHead = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"

func TestDefaultRoute(t *testing.T) {
	const local = "wlan0\t0002A8C0\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n"
	for name, tc := range map[string]struct {
		table string
		want  bool
	}{
		"empty":        {"", false},
		"no routes":    {routeHead, false},
		"local only":   {routeHead + local, false},
		"wifi":         {routeHead + "wlan0\t00000000\t0102A8C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n" + local, true},
		"without \\n":  {routeHead + "wlan0 00000000 0102A8C0 0003 0 0 0 00000000 0 0 0", true},
		"down":         {routeHead + "wlan0\t00000000\t0102A8C0\t0002\t0\t0\t0\t00000000\t0\t0\t0\n", false},
		"rejected":     {routeHead + "wlan0\t00000000\t0102A8C0\t0203\t0\t0\t0\t00000000\t0\t0\t0\n", false},
		"loopback":     {routeHead + "lo\t00000000\t00000000\t0001\t0\t0\t0\t00000000\t0\t0\t0\n", false},
		"usb cable":    {routeHead + "usb0\t000FA8C0\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n", false},
		"half a range": {routeHead + "tun0\t00000000\t0102A8C0\t0003\t0\t0\t0\t00000080\t0\t0\t0\n", false},
		"cut short":    {routeHead + "wlan0\t00000000\t0102A8C0\n", false},
	} {
		if got := defaultRoute([]byte(tc.table)); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestDefaultRoute6(t *testing.T) {
	const zero = "00000000000000000000000000000000"
	const router = "fe800000000000000000000000000001"
	unreachable := zero + " 00 " + zero + " 00 " + zero + " ffffffff 00000001 00000001 00200200       lo\n"
	if defaultRoute6([]byte(unreachable)) {
		t.Error("the kernel's own unreachable entry counted as a network")
	}
	if !defaultRoute6([]byte(unreachable + zero + " 00 " + zero + " 00 " + router + " 00000400 00000000 00000000 00450003    wlan0\n")) {
		t.Error("an IPv6-only network was missed")
	}
	if defaultRoute6([]byte("fe800000000000000000000000000000 40 " + zero + " 00 " + zero + " 00000100 00000000 00000000 00000001    wlan0\n")) {
		t.Error("a link-local prefix counted as a network")
	}
	if Suspended() < 0 {
		t.Error("negative time asleep")
	}
}
