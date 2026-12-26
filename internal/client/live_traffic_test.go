package client

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

// Measure steady-state decode and filtering, without network timing or the
// cost of generating packets. None of this traffic should wake the UI.
func BenchmarkLiveTraffic(b *testing.B) {
	post := `{"op":0,"s":1,"t":"MESSAGE_CREATE","d":` +
		testPost("20", "14", "99", "8", `,"flags":0,"mentions":[],"mention_everyone":false`) + `}`
	for _, tc := range []struct {
		name, payload string
	}{
		{"Ack", `{"op":11,"d":null}`},
		{"OtherRoom", post},
		{"OtherRoomLong", strings.Replace(post, "paper", strings.Repeat("reading ", 400), 1)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			packet := compressedPacket(b, tc.payload, 0)
			l := &Live{self: "9", target: watchTarget{"14", "55"}, events: make(chan LiveEvent, 8)}
			var src bytes.Reader
			var decoder liveDecoder
			b.ReportAllocs()
			for b.Loop() {
				src.Reset(packet)
				var frame liveFrame
				if err := decoder.decode(websocket.BinaryMessage, &src, &frame); err != nil {
					b.Fatal(err)
				}
				if frame.Op == 0 {
					l.dispatch(frame.T, frame.D)
				}
			}
			if len(l.events) != 0 {
				b.Fatal("unrelated traffic reached UI")
			}
		})
	}
}
