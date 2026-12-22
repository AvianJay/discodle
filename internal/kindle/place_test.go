package kindle

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

var winter = time.Date(2026, 12, 22, 13, 25, 0, 0, time.UTC)

func TestDeviceZone(t *testing.T) {
	root := t.TempDir()
	put := func(name string, data []byte) {
		t.Helper()
		path := filepath.Join(root, name)
		if os.MkdirAll(filepath.Dir(path), 0755) != nil || os.WriteFile(path, data, 0644) != nil {
			t.Fatal("cannot write fixture")
		}
	}
	at := func(env string) int {
		loc := findZone(env, root, winter)
		if loc == nil {
			return -9999
		}
		return offset(loc, winter) / 60
	}
	// Never chosen: the reported case, where the reader showed 13:25 at 21:25.
	if at("") != -9999 || at("UTC") != -9999 {
		t.Fatal("an unset clock was taken for a choice")
	}
	if at("CST-8") != 480 || at(":Asia/Taipei") != 480 {
		t.Fatal("TZ ignored")
	}
	put(zoneChoice, []byte("KINDLE_TZ=GMT+8:00\n"))
	if at("") != 480 {
		t.Fatal("offset written by the settings page not read")
	}
	put(zoneChoice, []byte("KINDLE_TZ=Asia/Tokyo\n"))
	if at("") != 540 {
		t.Fatal("zone name not read")
	}
	// The file is what the Kindle itself shows. A version 1 file, as firmware
	// 5.17 writes, has 32-bit times and no rule at the end.
	v1 := append([]byte("TZif"), make([]byte, 16)...)
	v1 = append(v1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 2, 0, 0, 0, 13)
	v1 = append(v1, 0x5e, 0, 0, 0) // one change, in 2019
	v1 = append(v1, 1)             // to the second type
	v1 = append(v1, 0, 0, 0, 0, 0, 0, 0, 0, 0x70, 0x80, 0, 4)
	v1 = append(v1, "UTC\x00GMT+8:00\x00"...)
	put(zoneFiles[1], v1)
	if at("") != 480 {
		t.Fatal("zone file not read, or overruled by a stale name")
	}
	put(zoneChoice, []byte("KINDLE_TZ=Asia/Taipei"))
	if loc := findZone("", root, winter); loc == nil || loc.String() != "Asia/Taipei" {
		t.Fatal("the name should win when both agree")
	}
	put(zoneFiles[1], []byte("not a zone"))
	put(zoneChoice, []byte("KINDLE_TZ=\n"))
	if at("") != -9999 {
		t.Fatal("damaged files were believed")
	}
}

func TestLocale(t *testing.T) {
	root := t.TempDir()
	env := map[string]string{}
	get := func() string { return findLocale(root, func(k string) string { return env[k] }) }
	if get() != "" {
		t.Fatal("made up a language")
	}
	env["LANG"] = "en_US.UTF-8"
	if get() != "en_US" {
		t.Fatal("environment ignored")
	}
	path := filepath.Join(root, localeFile)
	if os.MkdirAll(filepath.Dir(path), 0755) != nil || os.WriteFile(path, []byte("LANG=zh_TW.UTF-8\nLC_ALL=zh_TW.UTF-8\n"), 0644) != nil {
		t.Fatal("cannot write fixture")
	}
	if get() != "zh_TW" {
		t.Fatal("the Kindle's own setting must come first")
	}
	env["LC_ALL"] = "C"
	os.WriteFile(path, []byte("garbage"), 0644)
	if get() != "en_US" {
		t.Fatal("C is not a language")
	}
}
