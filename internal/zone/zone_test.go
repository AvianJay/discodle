package zone

import (
	"testing"
	"time"
)

var winter = time.Date(2026, 12, 22, 13, 25, 0, 0, time.UTC)
var summer = time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

func offset(loc *time.Location, at time.Time) int {
	_, seconds := at.In(loc).Zone()
	return seconds
}

func TestParse(t *testing.T) {
	for s, want := range map[string][2]int{ // minutes in winter and summer
		"Asia/Taipei": {480, 480}, "Asia/Tokyo": {540, 540}, "Europe/Berlin": {60, 120},
		"GMT+8": {480, 480}, "GMT+8:00": {480, 480}, "UTC+08:00": {480, 480}, "UTC-03:30": {-210, -210}, "GMT+0545": {345, 345},
		"CST-8": {480, 480}, "<+08>-8": {480, 480}, "IST-5:30": {330, 330}, "EST5": {-300, -300},
		"CET-1CEST,M3.5.0,M10.5.0/3": {60, 120}, "EST5EDT,M3.2.0,M11.1.0": {-300, -240},
		"UTC": {0, 0}, "GMT": {0, 0},
	} {
		loc := Parse(s)
		if loc == nil {
			t.Errorf("%s: not understood", s)
			continue
		}
		if w, u := offset(loc, winter)/60, offset(loc, summer)/60; w != want[0] || u != want[1] {
			t.Errorf("%s: %d and %d minutes, want %v", s, w, u, want)
		}
	}
	for _, s := range []string{"", "Mars/Olympus", "../../etc/passwd", "/etc/passwd", "GMT+", "GMT+99", "GMT+8:", "UTC+8:75", "nonsense", "A", "CST-8\n", "Asia/Taipei\x00"} {
		if loc := Parse(s); loc != nil {
			t.Errorf("%q was accepted as %v", s, loc)
		}
	}
	for _, minutes := range []int{480, -210, 0, 345, -600, 840, 5} {
		loc := Fixed(minutes)
		if again := Parse(loc.String()); again == nil || offset(again, winter) != minutes*60 {
			t.Errorf("%s does not read back", loc)
		}
	}
}
