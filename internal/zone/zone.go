// Package zone turns a written time zone into one Go can use. The time zone
// database is built in: a Kindle has none.
package zone

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// Parse reads the ways a zone is written down: a tz database name, an
// offset as people write it (GMT+8, UTC-03:30, east is positive), or a POSIX
// rule (CST-8, CET-1CEST,M3.5.0,M10.5.0/3, where east is negative).
func Parse(s string) *time.Location {
	if s == "" || len(s) > 80 || strings.ContainsAny(s, "\\\x00\n") {
		return nil
	}
	if s == "UTC" || s == "GMT" {
		return time.UTC
	}
	if rest, ok := strings.CutPrefix(strings.Replace(s, "GMT", "UTC", 1), "UTC"); ok && rest != "" && (rest[0] == '+' || rest[0] == '-') {
		if minutes, ok := parseOffset(rest); ok {
			return Fixed(minutes)
		}
		return nil
	}
	if strings.Contains(s, "/") && !strings.ContainsAny(s, ",<") {
		if loc, err := time.LoadLocation(s); err == nil {
			return loc
		}
		return nil
	}
	return posixZone(s)
}

// Fixed is named the way it is written, so that the name parses again.
func Fixed(minutes int) *time.Location {
	if minutes == 0 {
		return time.UTC
	}
	sign, m := "+", minutes
	if m < 0 {
		sign, m = "-", -m
	}
	name := "UTC" + sign + strconv.Itoa(m/60)
	if m%60 != 0 {
		name += ":" + strconv.Itoa(100 + m%60)[1:]
	}
	return time.FixedZone(name, minutes*60)
}

func parseOffset(s string) (int, bool) {
	sign := 1
	if s[0] == '-' {
		sign = -1
	}
	hours, rest, colon := strings.Cut(s[1:], ":")
	if !colon && len(hours) == 4 {
		hours, rest = hours[:2], hours[2:]
	}
	h, err := strconv.ParseUint(hours, 10, 8)
	m := uint64(0)
	if err == nil && rest != "" {
		m, err = strconv.ParseUint(rest, 10, 8)
	}
	if err != nil || h > 14 || m > 59 || colon && rest == "" {
		return 0, false
	}
	return sign * int(h*60+m), true
}

// posixZone lets the standard library read the rule: the last line of a TZif
// file is one, and applies from the last listed change on, so a file that
// lists no change at all is nothing but its rule.
func posixZone(rule string) *time.Location {
	if strings.IndexFunc(rule, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || strings.ContainsRune("<>+-:,./", r))
	}) >= 0 {
		return nil
	}
	var b bytes.Buffer
	for range 2 { // The old 32-bit block, then the one that counts.
		b.WriteString("TZif2")
		b.Write(make([]byte, 15))
		for _, n := range []uint32{0, 0, 0, 0, 1, 4} {
			binary.Write(&b, binary.BigEndian, n)
		}
		b.Write(make([]byte, 6)) // one type: UTC, no daylight saving
		b.WriteString("???\x00")
	}
	b.WriteString("\n" + rule + "\n")
	loc, err := time.LoadLocationFromTZData(rule, b.Bytes())
	if err != nil {
		return nil
	}
	// An unreadable rule leaves the placeholder type standing.
	if name, _ := time.Unix(1700000000, 0).In(loc).Zone(); name == "???" {
		return nil
	}
	return loc
}
