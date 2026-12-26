//go:build gatewayprobe

package client

import (
	"context"
	"testing"
	"time"
)

// Optional network smoke test: read Discord's public HELLO and disconnect.
// There is no account, IDENTIFY, or RESUME in this test, and no frame logging.
func TestPublicGatewayHello(t *testing.T) {
	conn, _, reason := dialGateway(context.Background(), gatewayAddress(""))
	if conn == nil {
		t.Fatal("Gateway upgrade: " + reason)
	}
	defer conn.Close()
	conn.SetReadLimit(64 << 10)
	conn.SetReadDeadline(time.Now().Add(12 * time.Second))
	var f liveFrame
	var decoder liveDecoder
	if err := decoder.readFrame(conn, &f); err != nil {
		t.Fatal(wireReason(err, "HELLO"))
	}
	if f.Op != 10 || f.D.Interval < 5000 || f.D.Interval > 300000 {
		t.Fatal("unexpected public greeting")
	}
}
