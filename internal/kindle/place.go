package kindle

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"discodle/internal/zone"
)

// The Kindle's own clock runs in UTC. The zone chosen under Settings → Device
// time is a TZif file without a name, and the UI keeps the choice again in a
// one-line file beside it. Until someone chooses, neither exists, and a
// program that asks the C library or Go for local time is told UTC.
var zoneFiles = []string{
	"/etc/localtime", // a link to the next one
	"/var/local/system/tz",
	"/var/base-local/metadata/system/tz",
}

const (
	zoneChoice = "/var/local/system/tzVar" // KINDLE_TZ=Asia/Tokyo, or GMT+9:00
	localeFile = "/var/local/system/locale"
)

// Zone is the time zone chosen on this Kindle, or nil if there is none.
func Zone() *time.Location { return findZone(os.Getenv("TZ"), "", time.Now()) }

func findZone(env, root string, now time.Time) *time.Location {
	var file *time.Location
	for _, name := range zoneFiles {
		if data := readSmall(filepath.Join(root, name)); data != nil {
			if loc, err := time.LoadLocationFromTZData("Kindle", data); err == nil && chosen(loc, now) {
				file = loc
				break
			}
		}
	}
	for _, line := range strings.Split(string(readSmall(filepath.Join(root, zoneChoice))), "\n") {
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "KINDLE_TZ=")
		if !ok {
			continue
		}
		// The name also knows next year's daylight saving, which the file may
		// not. If they disagree today, the file is what the Kindle shows.
		named := zone.Parse(strings.Trim(value, `"'`))
		if chosen(named, now) && (file == nil || offset(named, now) == offset(file, now)) {
			return named
		}
	}
	if file != nil {
		return file
	}
	if loc := zone.Parse(strings.TrimPrefix(env, ":")); chosen(loc, now) {
		return loc
	}
	return nil
}

func offset(loc *time.Location, at time.Time) int {
	_, seconds := at.In(loc).Zone()
	return seconds
}

// Plain UTC all year cannot be told apart from never having chosen.
func chosen(loc *time.Location, now time.Time) bool {
	return loc != nil && (offset(loc, now) != 0 || offset(loc, now.AddDate(0, 6, 0)) != 0)
}

func readSmall(path string) []byte {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return data
}

// Locale is the language chosen on this Kindle, such as zh_TW, or "".
func Locale() string { return findLocale("", os.Getenv) }

func findLocale(root string, env func(string) string) string {
	values := map[string]string{}
	for _, line := range strings.Split(string(readSmall(filepath.Join(root, localeFile))), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[k] = strings.Trim(v, `"'`)
		}
	}
	for _, v := range []string{values["LANG"], values["LC_ALL"], env("LC_ALL"), env("LC_MESSAGES"), env("LANG")} {
		v, _, _ = strings.Cut(v, ".")
		if v != "" && v != "C" && v != "POSIX" {
			return v
		}
	}
	return ""
}
