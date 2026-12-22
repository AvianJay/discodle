package ui

import (
	"sync/atomic"
	"time"
)

// All times are shown in one zone, which is not the program's own: a Kindle
// clock runs in UTC. See place.go for where the zone comes from.
var wallZone atomic.Pointer[time.Location] // nil for time.Local

func here(t time.Time) time.Time {
	if zone := wallZone.Load(); zone != nil {
		return t.In(zone)
	}
	return t.Local()
}

func clock(t time.Time) string { return here(t).Format("15:04") }

func chinese() bool { return tongue.Load() == &zhTW }

// date heads the posts of one day.
func date(t time.Time) string {
	if t = here(t); chinese() {
		return t.Format("1月2日 ") + tr(t.Format("Monday"))
	}
	return t.Format("Monday, Jan 2")
}

func shortDate(t time.Time) string {
	if t = here(t); chinese() {
		return t.Format("1月2日")
	}
	return t.Format("Jan 2")
}

func longDate(t time.Time) string {
	if t = here(t); chinese() {
		return t.Format("2006年1月2日")
	}
	return t.Format("Jan 2, 2006")
}
