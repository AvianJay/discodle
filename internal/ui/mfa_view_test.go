package ui

import (
	"bytes"
	"image"
	"testing"

	"discodle/internal/client"
)

// Exercise the touch code and framebuffer without submitting an auth request.
// Never print input, bitmap data or controller state, even on failure.
func paintAuth(t *testing.T, a *App) {
	t.Helper()
	a.buttons = a.buttons[:0]
	a.fill(0, 0, Width, Height, white)
	a.credentials()
	for i, b := range a.buttons {
		if !b.r.In(a.Rect) {
			t.Fatal("authentication target outside the display")
		}
		for _, earlier := range a.buttons[:i] {
			if b.r.Overlaps(earlier.r) {
				t.Fatal("overlapping authentication controls")
			}
		}
	}
}

func authTarget(a *App, x, y int) bool {
	for _, b := range a.buttons {
		if image.Pt(x, y).In(b.r) {
			return true
		}
	}
	return false
}

func TestAuthNumericPad(t *testing.T) {
	a := testApp(t)
	a.pending = client.Login{TOTP: true, Backup: true, SMS: true}
	a.method = client.TOTP
	a.move("code")
	a.edit("code")
	paintAuth(t, a)
	// Verify that every digit survives a real touchscreen event and cached
	// redraw; overtyping is blocked, and the leading zero is not dropped.
	for digit := 0; digit < 10; digit++ {
		index := digit - 1
		if digit == 0 {
			index = 10
		}
		a.Tap(186+349*(index%3), 953+138*(index/3))
		paintAuth(t, a)
		if len(a.code) != 1 || a.code[0] != byte('0'+digit) {
			t.Fatal("numeric keypad did not preserve the selected digit")
		}
		a.Tap(884, 1367)
		paintAuth(t, a)
		if a.code != "" {
			t.Fatal("numeric backspace failed")
		}
	}
	for range 6 {
		if authTarget(a, 536, 670) {
			t.Fatal("incomplete input enables verification")
		}
		a.Tap(536, 1367)
		paintAuth(t, a)
	}
	if !authTarget(a, 536, 670) || len(a.code) != 6 || a.busy != "" {
		t.Fatal("six digits should enable manual verification only")
	}
	pixels := bytes.Clone(a.Pix)
	a.Tap(186, 1367)
	if a.code != "" {
		t.Fatal("numeric clear failed")
	}
	for range 6 {
		a.Tap(186, 953)
		paintAuth(t, a)
	}
	if !bytes.Equal(pixels, a.Pix) {
		t.Fatal("different codes of equal length must render identically")
	}
	if a.add("X") || a.add("0") {
		t.Fatal("numeric field accepted an extra or non-numeric key")
	}
}

func TestAuthBackupPad(t *testing.T) {
	a := testApp(t)
	a.pending = client.Login{Backup: true, TOTP: true}
	a.method = client.Backup
	a.move("code")
	a.edit("backup")
	paintAuth(t, a)
	for _, pos := range [][2]int{{68, 940}, {68, 1045}, {80, 1270}, {68, 1045}} {
		a.Tap(pos[0], pos[1])
		paintAuth(t, a)
	}
	if len(a.code) != 3 || a.code[0] < '0' || a.code[0] > '9' ||
		a.code[1] < 'a' || a.code[1] > 'z' || a.code[2] < 'A' || a.code[2] > 'Z' {
		t.Fatal("recovery input lost digits or letters")
	}
	for _, s := range []string{"-", "Space", "注音", "!", "123", "ä"} {
		a.key(s)
	}
	if a.keyboard != "abc" || len(a.code) != 3 || a.ime.Preedit() != "" {
		t.Fatal("backup input must stay alphanumeric and outside prediction")
	}
	for range 5 {
		a.Tap(66, 1045)
		paintAuth(t, a)
	}
	if !authTarget(a, 536, 670) || len(a.code) != 8 || a.busy != "" {
		t.Fatal("backup input did not enable manual verification")
	}
	pixels := bytes.Clone(a.Pix)
	a.Tap(536, 1379)
	if a.code != "" {
		t.Fatal("backup clear failed")
	}
	for range 8 {
		a.Tap(68, 940)
		paintAuth(t, a)
	}
	if !bytes.Equal(pixels, a.Pix) || a.add("a") {
		t.Fatal("backup masking or length limit failed")
	}
}

func TestAuthScreens(t *testing.T) {
	a := testApp(t)
	a.pending = client.Login{SMS: true}
	a.method = client.SMS
	a.move("code")
	a.edit("code")
	paintAuth(t, a)
	if a.busy != "" || !authTarget(a, 536, 670) || authTarget(a, 186, 953) {
		t.Fatal("SMS needs a deliberate request before entering digits")
	}
	a.smsSent = true
	paintAuth(t, a)
	if !authTarget(a, 799, 670) || !authTarget(a, 186, 953) {
		t.Fatal("requested SMS needs resend and numeric input")
	}
	keyboard := bytes.Clone(a.Pix[keyTop*a.Stride:])
	a.diag = "MFA · test"
	a.notice = "This message is intended to wrap across two lines. The keyboard should stay unchanged."
	paintAuth(t, a)
	if !bytes.Equal(keyboard, a.Pix[keyTop*a.Stride:]) {
		t.Fatal("authentication diagnostics overlapped the keypad")
	}
	for _, screen := range []string{"challenge", "remember"} {
		a.move(screen)
		paintAuth(t, a)
		if !authTarget(a, 536, 1004) || !authTarget(a, 536, 1144) {
			t.Fatal("missing primary or secondary decision")
		}
	}
	a.reauth = true
	paintAuth(t, a)
	for _, origin := range []string{"remember", "guilds"} {
		a.returnTo = origin
		a.move("save")
		paintAuth(t, a)
		a.Tap(989, 84)
		if origin == "remember" && a.screen != "remember" || origin != "remember" && a.screen != "settings" {
			t.Fatal("save cancellation picked the wrong destination")
		}
	}
}
