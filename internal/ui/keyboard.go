package ui

import (
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"discodle/internal/client"
	"discodle/internal/ime"
)

const (
	keyTop    = 884
	keyHeight = 110
	keySide   = 12
	keyWidth  = Width - 2*keySide
)

type boardStyle struct {
	mode, field string
	shifted     bool
	emojiPage   int
}

type keyLayer struct {
	style   boardStyle
	pixels  []byte
	targets []target
}

func (a *App) keys() {
	if a.field == "" {
		return
	}
	if a.keyboard == "注音" && a.multilingual() {
		a.candidateStrip()
	}
	// Cache only the current, non-personalized keyboard, never a draft, password,
	// search string or candidate. This is under 740 KiB even on the largest layout.
	// With no key flashes or blinking caret the X11 adapter sees no differences
	// below this line unless the layout, shift state or editor type changes.
	style := boardStyle{a.keyboard, a.field, a.upper, a.emojiPage}
	top := keyTop
	if a.multilingual() && (a.keyboard == "abc" || a.keyboard == "emoji") {
		top = 744
	}
	pixels := a.Pix[top*a.Stride:]
	if a.layer.style == style && len(a.layer.pixels) == len(pixels) {
		copy(pixels, a.layer.pixels)
		a.buttons = append(a.buttons, a.layer.targets...)
		return
	}
	first := len(a.buttons)
	if top < keyTop {
		a.shortcutStrip(top)
	}
	a.fill(0, keyTop, Width, Height-keyTop, mist)
	switch {
	case a.field == "code":
		a.numberPad()
	case a.field == "backup":
		// Everything needed for a recovery code is on this one layer.
		// Never expose the IME, suggestions or other input methods here.
		a.qwerty()
		a.cap(keySide, keyTop+4*keyHeight, keyWidth, keyHeight, "Clear", "", true)
	case a.keyboard == "注音":
		a.daqian()
	case a.keyboard == "abc":
		a.qwerty()
	default:
		a.symbols()
	}
	if a.field != "code" && a.field != "backup" {
		a.controls()
	}
	a.layer.style = style
	a.layer.pixels = append(a.layer.pixels[:0], pixels...)
	a.layer.targets = append(a.layer.targets[:0], a.buttons[first:]...)
}

func (a *App) shortcutStrip(top int) {
	a.fill(0, top, Width, keyTop-top, white)
	a.fill(0, top, Width, 2, light)
	if a.keyboard == "emoji" {
		for i, title := range []string{"Popular", "Faces", "Nature", "Food"} {
			x := 16 + i*260
			if a.emojiPage == i {
				a.round(x+8, top+26, 244, 88, 44, mist)
			}
			a.center(x+130, top+80, -31, title, black)
			a.hit(x, top+10, 260, 120, func() { a.emojiPage = i })
		}
		return
	}
	// Frequent chat punctuation and Markdown shortcuts don't require
	// flipping the entire keyboard to the symbols layer.
	for i, k := range []string{"@", "#", ":", "/", "?", "!", "'", "*", "`", "||"} {
		x := 16 + i*104
		if i != 0 {
			a.fill(x, top+49, 2, 42, light)
		}
		a.center(x+52, top+83, 37, k, black)
		a.hit(x, top+10, 104, 120, func() { a.key(k) })
	}
}

// Font modifier glyphs have tiny accents and a large invisible advance.
// A custom mark gives each tone the same visual weight as a phonetic key.
func (a *App) toneMark(x, y int, k string) {
	switch k {
	case "ˉ":
		a.round(x-16, y-3, 32, 6, 3, black)
	case "ˊ", "ˋ":
		sign := 1
		if k == "ˊ" {
			sign = -1
		}
		for i := -10; i <= 10; i++ {
			a.round(x+i-3, y+i*sign-3, 7, 7, 3, black)
		}
	case "ˇ":
		for i := 0; i <= 13; i++ {
			py := y + 4 - i
			a.round(x-i-3, py, 7, 7, 3, black)
			a.round(x+i-3, py, 7, 7, 3, black)
		}
	case "˙":
		a.round(x-6, y-6, 12, 12, 6, black)
	}
}

func (a *App) cap(x, y, w, h int, k, hint string, control bool) {
	bg, fg := uint8(white), uint8(black)
	tone := strings.Contains("ˉˇˋˊ˙", k)
	if control || tone {
		bg = light
	}
	if k == "Shift" && a.upper {
		bg, fg = black, white
	}
	a.round(x+5, y+5, w-10, h-10, 18, bg)
	cx, cy := x+w/2, y+h/2
	switch k {
	case "DEL":
		a.icon("delete", cx, cy, 43, fg)
	case "Shift":
		a.icon("shift", cx, cy, 43, fg)
	case "Enter":
		a.icon("return", cx, cy, 43, fg)
	case "emoji":
		a.icon("smile", cx, cy, 43, fg)
	case "Space":
		a.center(cx, cy+10, 29, "Space", fg)
	case "ˉ":
		a.toneMark(cx, cy-17, k)
		a.center(cx, cy+30, 23, "一聲", fg)
	default:
		size := 39
		if control {
			size = 31
		}
		base := cy + size*36/100
		if hint != "" {
			a.label(x+14, y+30, 20, hint, secondary)
			base += 9
		}
		if tone {
			a.toneMark(cx, cy+8, k)
		} else {
			a.center(cx, base, size, k, fg)
		}
	}
	a.hit(x, y, w, h, func() { a.key(k) })
}

// Physical stagger preserves the Taiwanese Standard (大千) key positions:
// 1/Q/A/Z are ㄅ/ㄆ/ㄇ/ㄈ. The four marked tones are 3,4,6,7. A dedicated
// first-tone key below the letter rows leaves Space available for selection.
func (a *App) daqian() {
	const step = 93
	physical := [4]string{"1234567890-", "QWERTYUIOP", "ASDFGHJKL;", "ZXCVBNM,./"}
	offsets := [4]int{0, step / 2, step * 3 / 4, step * 5 / 4}
	for i, row := range ime.Daqian {
		for j, r := range []rune(row) {
			x := keySide + offsets[i] + j*step
			a.cap(x, keyTop+i*keyHeight, step, keyHeight, string(r), string(physical[i][j]), false)
		}
	}
}

func (a *App) row(i int, s string) {
	keys := []rune(s)
	w := keyWidth / len(keys)
	left := (Width - w*len(keys)) / 2
	for j, k := range keys {
		a.cap(left+j*w, keyTop+i*keyHeight, w, keyHeight, string(k), "", false)
	}
}
func (a *App) qwerty() {
	a.row(0, "1234567890")
	const step = 104
	for i, s := range []string{"qwertyuiop", "asdfghjkl", "zxcvbnm"} {
		if a.upper {
			s = strings.ToUpper(s)
		}
		x := (Width - len(s)*step) / 2
		y := keyTop + (i+1)*keyHeight
		for j, r := range s {
			a.cap(x+j*step, y, step, keyHeight, string(r), "", false)
		}
		if i == 2 {
			a.cap(keySide, y, x-keySide, keyHeight, "Shift", "", true)
			a.cap(Width-x, y, x-keySide, keyHeight, "DEL", "", true)
		}
	}
}
func (a *App) symbols() {
	rows := [4]string{"1234567890", "!@#$%^&*()", "-_=+[]{}:;", ".,?/|\\'\"`~<>"}
	switch a.keyboard {
	case "emoji":
		rows = [4][4]string{
			{"😀😂🙂😍🥰😅😉😎🤔😮", "😢😴🙃😭😆😬😇😋🥳😐", "👍👎👏🙌🙏👋💪🤝👀🤍", "❤💯✨🔥🎉🌙⭐✅🌿☕"},
			{"😃😄😁🤣😊😌😗😘😚😜", "🤗🤩😏😒😞😔😟😕😖😣", "😫🥺😤😡😳😱😨😓😪😷", "🤐😵🤯🤠👻💀🤖👽😺😹"},
			{"🐶🐱🐭🐹🐰🦊🐻🐼🐨🐯", "🦁🐮🐷🐸🐵🐔🐧🐥🐦🦉", "🐝🐛🦋🐌🐞🐢🐙🐬🐟🐳", "🌲🌵🌻🌷🌸🌼🍀🍂🍁🌈"},
			{"🍏🍎🍐🍊🍋🍌🍉🍇🍓🍒", "🍍🥝🍅🥑🥕🍞🥐🥨🍳🧀", "🍔🍟🍕🌮🍜🍣🍙🍛🍝🥟", "🍦🍩🍪🍰🍫🍭🍵🍺🍷🍹"},
		}[a.emojiPage]
	case "符":
		rows = [4]string{"，。！？、：；～…—", "「」『』（）【】《》", "〈〉“”‘’．·／＊", "＠＃％＆＋－＝＿×÷"}
	}
	for i, row := range rows {
		a.row(i, row)
	}
}
func (a *App) numberPad() {
	h := (Height - keyTop - 12) / 4
	w := keyWidth / 3
	for i, k := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "Clear", "0", "DEL"} {
		a.cap(keySide+(i%3)*w, keyTop+(i/3)*h, w, h, k, "", k == "DEL" || k == "Clear")
	}
}
func (a *App) controls() {
	var keys []string
	switch a.keyboard {
	case "abc":
		keys = []string{"123", "@", ".", "Space", "-", "_"}
		if a.multilingual() {
			keys = []string{"123", "注音", "emoji", ",", "Space", "."}
		}
	case "注音":
		keys = []string{"ABC", "123", "符", "emoji", "ˉ", "Space"}
	case "emoji":
		keys = []string{"ABC", "123", "注音", "Space"}
	case "符":
		keys = []string{"ABC", "123", "注音", "emoji", "Space"}
	default:
		keys = []string{"ABC", "Space"}
		if a.multilingual() {
			keys = []string{"ABC", "注音", "符", "emoji", "Space"}
		}
	}
	if a.multiline() {
		keys = append(keys, "Enter")
	}
	if a.keyboard != "abc" {
		keys = append(keys, "DEL")
	}
	weight := func(k string) int {
		switch k {
		case "Space":
			return 21
		case "ˉ":
			return 13
		case "ABC", "注音", "123", "DEL":
			return 12
		}
		return 10
	}
	total := 0
	for _, k := range keys {
		total += weight(k)
	}
	x := keySide
	used := 0
	for _, k := range keys {
		used += weight(k)
		next := keySide + used*keyWidth/total
		control := k != "Space" && !strings.Contains("@.,-_", k)
		a.cap(x, keyTop+4*keyHeight, next-x, keyHeight, k, "", control)
		x = next
	}
}

func (a *App) input(y int, field, placeholder string, masked bool) {
	const x = 105
	const w = 862
	s := *a.value(field)
	active := field == a.field
	if masked {
		s = strings.Repeat("•", utf8.RuneCountInString(s))
	}
	a.round(x, y, w, 109, 28, mist)
	if active {
		a.round(x, y, w, 109, 28, black)
		a.round(x+3, y+3, w-6, 103, 25, white)
	}
	ico := "lock"
	if field == "login" {
		ico = "mail"
	}
	if field == "code" {
		ico = "grid"
	}
	a.icon(ico, x+60, y+55, 42, secondary)
	t := uint8(black)
	if s == "" {
		s = placeholder
		t = secondary
	} else {
		if active {
			s += "|"
		}
		for a.width(s, 34) > w-146 {
			_, n := utf8.DecodeRuneInString(s)
			s = s[n:]
		}
	}
	a.label(x+115, y+66, 34, s, t)
	a.hit(x, y, w, 109, func() { a.edit(field) })
}
func (a *App) credentials() {
	switch a.screen {
	case "code":
		a.mfaView()
		return
	case "challenge", "remember":
		a.authDecision()
		return
	}
	a.icon("logo", 89, 85, 76, black)
	a.text(150, 101, -46, "Discodle")
	exit := a.leave
	icon := "power"
	switch a.screen {
	case "login":
		if a.reauth {
			exit, icon = a.cancelLogin, "close"
		}
	case "save":
		exit = func() {
			a.pass, a.confirm = "", ""
			if a.returnTo == "remember" {
				a.move("remember")
			} else {
				a.move("settings")
			}
		}
		icon = "close"
	}
	a.tool(icon, 989, 84, 45, exit)
	title, caption, action := "Welcome back", "Sign in to your Discord account.", "Sign in"
	run := a.signIn
	switch a.screen {
	case "login":
		if a.reauth {
			title, caption = "Sign in again", "Close to return to your offline copy."
		}
	case "unlock":
		title, caption, action = "Unlock Discodle", "Open your saved conversations on this Kindle.", "Unlock"
		run = func() { a.storage(false) }
	case "save":
		title, caption, action = "Save for offline use", "Use a local passphrase, not your Discord password.", "Save securely"
		run = func() { a.storage(true) }
	}
	top := 224
	if a.field == "" {
		top = 532
		// Same locally drawn portraits used when a member has no profile photo.
		for i, seed := range []string{"4", "3", "6"} {
			d, y := 132, 269
			if i == 2 {
				d, y = 164, 227
			}
			x := 536 + []int{-129, 129, 0}[i] - d/2
			a.round(x-9, y-9, d+18, d+18, d/2+9, white)
			a.crop(portrait(seed), x, y, d, d/2)
		}
	}
	a.center(536, top, -58, title, black)
	a.center(536, top+64, 32, caption, secondary)
	switch a.screen {
	case "login":
		a.input(top+125, "login", "Email or phone", a.field != "login")
		a.input(top+260, "password", "Password", true)
	case "unlock":
		a.input(top+186, "pass", "Local passphrase", true)
	case "save":
		a.input(top+125, "pass", "New passphrase · 10+ characters", true)
		a.input(top+260, "confirm", "Repeat passphrase", true)
	}
	a.pill(283, top+419, 506, 106, action, true, run)
	a.authFeedback(top + 565)
	if a.field == "" {
		switch a.screen {
		case "login":
			a.center(536, 1298, 29, "Unofficial client · Sign-in may risk your account.", secondary)
			a.center(536, 1351, 29, "Discodle "+client.Version+"  ·  Your password is never saved.", secondary)
		case "unlock":
			a.center(536, 1305, -30, "Remove saved session", black)
			a.hit(264, 1246, 544, 99, func() { a.returnTo = "unlock"; a.move("remove") })
		}
	}
	a.keys()
}
func (a *App) compose() {
	cancel := func() { a.draft = ""; a.reply = ""; a.move("messages") }
	a.chatHeader(cancel)
	a.label(853, 84, 27, fmt.Sprintf("%d / 2000", len(utf16.Encode([]rune(a.draft)))), secondary)
	h := a.book()
	if len(h.Messages) > 0 {
		m := h.Messages[0]
		if a.reply != "" {
			m = a.selected
		}
		a.author(205, m, false)
		ls := a.lines(messageText(m), 35, chatW)
		for i, s := range ls[:min(3, len(ls))] {
			if i == 2 && len(ls) > 3 {
				s = a.fit(s, 35, chatW-45) + "…"
			}
			a.text(chatX, 296+i*48, 35, s)
		}
	}
	if a.reply != "" {
		a.icon("reply", 73, 469, 37, secondary)
		a.text(117, 480, -29, a.fit("Replying to "+a.selected.Author.Display(), -29, 785))
		a.tool("close", 989, 465, 36, func() { a.reply = "" })
	}
	a.round(35, 531, 881, 144, 47, mist)
	a.icon("smile", 101, 602, 51, secondary)
	a.hit(41, 540, 110, 121, func() {
		if a.keyboard == "emoji" {
			a.key("ABC")
		} else {
			a.key("emoji")
		}
	})
	if a.draft == "" {
		a.label(159, 614, 35, "Write a message…", secondary)
	} else {
		lines := a.lines(a.draft+"|", 35, 711)
		visible := lines[max(0, len(lines)-2):]
		for i, l := range visible {
			a.text(159, 614-(len(visible)-1)*25+i*49, 35, l)
		}
	}
	tone := uint8(black)
	if strings.TrimSpace(a.draft) == "" && a.ime.Preedit() == "" {
		tone = quiet
	}
	a.round(940, 552, 103, 103, 52, tone)
	a.icon("send", 991, 603, 51, white)
	a.hit(932, 538, 123, 130, func() {
		if a.commitIME() {
			a.post()
		}
	})
	a.noticeAt(536, 723, space)
	a.keys()
}
