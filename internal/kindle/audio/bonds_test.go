package audio

import (
	"strings"
	"testing"
)

func TestFavour(t *testing.T) {
	var bonds []bond
	for i, name := range []string{"latest", "middle", "oldest"} {
		bonds = append(bonds, bond{addr: address{byte(i + 1)}, name: name})
	}
	for _, c := range []struct {
		choice          byte
		only, connected bool
		want            string
	}{
		{0, false, false, "latest middle oldest"},
		{0, true, true, "latest middle oldest"},
		{9, true, false, "latest middle oldest"}, // is not paired any more
		{3, false, false, "oldest latest middle"},
		{3, false, true, "latest oldest middle"},
		{3, true, false, "oldest"},
		{3, true, true, "oldest"}, // was asked for just now
		{1, false, true, "latest middle oldest"},
		{1, true, true, "latest"},
	} {
		var names []string
		for _, b := range favour(bonds, address{c.choice}, c.only, c.connected) {
			names = append(names, b.name)
		}
		if got := strings.Join(names, " "); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
	if bonds[0].name != "latest" || bonds[2].name != "oldest" {
		t.Error("the list itself was changed")
	}
	if favour(nil, address{1}, true, true) != nil {
		t.Error("somebody out of nowhere")
	}
}
