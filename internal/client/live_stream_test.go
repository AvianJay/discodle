package client

import (
	"io"
	"strconv"
	"strings"
	"testing"
)

func streamLiveJSON(r io.Reader, f *liveFrame) error {
	var decoder liveDecoder
	return decoder.readJSON(r, f)
}

// Supply many small fragments. None of the unselected strings or members
// need to be kept by either the generator or the parser.
type liveRepeat struct{ block string }

func (r liveRepeat) Read(b []byte) (int, error) {
	return copy(b, r.block), nil
}

func livePadded(n int, end string) io.Reader {
	return io.MultiReader(
		strings.NewReader(`{"d":{"ignored":"`),
		io.LimitReader(liveRepeat{strings.Repeat("x", 4096)}, int64(n)),
		strings.NewReader(`"`+end),
	)
}

func TestStreamBoundaries(t *testing.T) {
	for _, n := range []int{2047, 2048, 2049, 36<<10 - 1, 36 << 10, 36<<10 + 1} {
		if err := streamLiveJSON(strings.NewReader(testHello+strings.Repeat(" ", n-len(testHello))), &liveFrame{}); err != nil {
			t.Fatal("rejected a valid frame on a fast path boundary")
		}
	}
	// Every byte in the suffix can be a block boundary, including escapes,
	// numbers, the type and private-channel overrides. Exercise both the
	// initial prefix and the subsequent short reads.
	suffix := `, "data":[0,-123.4e-5,true,false,null,[],{"t":"\u4e2d\\\n\""}],` +
		`"\u0063hannel_id":"42","id":"77","user_guild_settings":[` +
		`{"guild_id":null,"channel_overrides":[{"channel_id":"82","flags":2048}]}]},` +
		`"t":"MESSAGE_CREATE","s":0,"op":0}`
	for i := 0; i < len(suffix); i++ {
		var f liveFrame
		r := livePadded((36<<10)-18-i, suffix+strings.Repeat(" ", 512))
		if streamLiveJSON(r, &f) != nil || f.Op != 0 || f.S == nil || *f.S != 0 || f.T != "MESSAGE_CREATE" ||
			f.D.Channel != "42" || f.D.ID != "77" || f.D.body != nil || len(f.D.Settings.favorites) != 1 || f.D.Settings.favorites[0] != "82" {
			t.Fatal("lost projected fields at a chunk boundary")
		}
	}
}

func TestStreamMalformedHiddenValues(t *testing.T) {
	for _, bad := range []string{
		`[}`, `[1,]`, `{"a":false,}`, `{"a" true}`, `[] []`, `{"x":01}`, `1.`, `-`, `1E-`,
		`"\u12"`, `"bad\z"`, "\"unescaped\nline\"", `falsee`, `{"t":"READY"`,
		strings.Repeat("[", 100) + strings.Repeat("]", 100),
	} {
		r := livePadded(40<<10, `,"array":`+bad+`},"op":0,"s":1,"t":"READY"}`)
		if streamLiveJSON(r, &liveFrame{}) != errLiveFrame {
			t.Fatal("malformed ignored field accepted")
		}
	}
	for _, end := range []string{`},"op":0,"op":0}`, `},"op":1}x`, `},"op":0} {}`, `},"op":0`, `},"t":"READY"}`} {
		if streamLiveJSON(livePadded(40<<10, end), &liveFrame{}) != errLiveFrame {
			t.Fatal("malformed envelope accepted")
		}
	}
}

func TestStreamLimitWithLateType(t *testing.T) {
	for _, end := range []string{`},"t":"MESSAGE_CREATE","op":0}`, `},"t":"READY","op":9}`} {
		if err := streamLiveJSON(livePadded(liveInflatedLimit, end), &liveFrame{}); err != errLiveInflatedLimit {
			t.Fatal("late envelope fields bypassed the ordinary event budget")
		}
	}
	var f liveFrame
	if err := streamLiveJSON(livePadded(liveStartupLimit, `},"t":"READY","op":0}`), &f); err != errLiveInflatedLimit {
		t.Fatal("excessive startup payload accepted")
	}
}

func BenchmarkLiveStreamReady(b *testing.B) {
	for _, mib := range []int{1, 17, 64} {
		b.Run(strconv.Itoa(mib)+"MiB", func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(mib) << 20)
			for b.Loop() {
				var f liveFrame
				if streamLiveJSON(livePadded(mib<<20, `},"s":0,"t":"READY","op":0}`), &f) != nil || f.T != "READY" {
					b.Fatal("startup projection failed")
				}
			}
		})
	}
}
