package ui

import (
	"fmt"

	"discodle/internal/client"
)

// These labels are local, allowlisted diagnostics supplied by the auth
// controller. No request or response data is used to draw the status area.
func (a *App) authFeedback(base int) {
	if message := a.feedback(); message != "" {
		size := 30
		lines := a.lines(message, size, space)
		for len(lines) > 2 && size > 25 {
			size--
			lines = a.lines(message, size, space)
		}
		for i, line := range lines[:min(2, len(lines))] {
			a.center(Width/2, base+i*37, size, line, black)
		}
		a.stopArea(margin, base-60, space, 110)
	}
	if a.diag != "" {
		a.center(Width/2, base+76, 25, a.fit(a.diag, 25, space), secondary)
	}
}

func (a *App) mfaView() {
	a.icon("lock", 83, 83, 59, black)
	a.text(146, 102, -47, tr("Two-factor sign-in"))
	a.exit("close", 989, 84, 45, a.cancelLogin)

	// Only show methods offered on this specific sign-in attempt. Choosing
	// SMS must never itself send a text, and a re-tap must not erase input.
	type choice struct {
		method  client.Method
		label   string
		offered bool
	}
	var options []choice
	for _, item := range []choice{
		{client.TOTP, tr("Authenticator"), a.pending.TOTP},
		{client.Backup, tr("Backup code"), a.pending.Backup},
		{client.SMS, tr("SMS"), a.pending.SMS},
	} {
		if item.offered {
			options = append(options, item)
		}
	}
	if len(options) == 0 {
		a.center(536, 350, 34, tr("This sign-in needs another verification method."), secondary)
		a.pill(252, 614, 568, 107, tr("Start again"), true, a.restartLogin)
		a.authFeedback(760)
		return
	}
	if len(options) > 1 {
		a.center(536, 199, 31, tr("Choose how to verify your identity."), secondary)
		step := 948 / len(options)
		for i, item := range options {
			selected := item.method == a.method
			a.pill(62+step*i+6, 246, step-12, 98, item.label, selected, func() {
				if !selected {
					a.selectMethod(item.method)
				}
			})
		}
	} else {
		a.center(536, 299, -40, options[0].label, black)
	}

	field, length := "code", 6
	hint := tr("Use a fresh code from your authenticator app.")
	waitingSMS := a.method == client.SMS && !a.smsSent
	switch a.method {
	case client.Backup:
		field, length = "backup", 8
		hint = tr("Enter an unused backup code without the hyphen.")
	case client.SMS:
		hint = tr("Enter the code from Discord’s text message.")
		if waitingSMS {
			hint = tr("Request a code on your registered phone.")
		}
	}
	if a.diag != "" && !waitingSMS && a.notice != "" && len(a.code) == 0 {
		// Avoid encouraging repeated attempts after a rejection or timeout.
		hint = tr("Pause before retrying. Check the account.")
		if a.method == client.Backup {
			hint = tr("Do not use another backup code just to test.")
		}
	}
	a.center(536, 422, 32, hint, secondary)
	if waitingSMS {
		a.icon("chat", 536, 531, 64, secondary)
		a.pill(265, 618, 542, 104, tr("Send SMS code"), true, a.sendSMS)
		a.authFeedback(770)
		return
	}

	// Draw only progress. Repeated digits, leading zeroes and backup letters
	// must be indistinguishable on the framebuffer and the cached keyboard.
	a.maskedProgress(len(a.code), length, field)
	x, w := 283, 506
	if a.method == client.SMS {
		x, w = 140, 500
		a.pill(659, 618, 280, 104, tr("Resend"), false, a.sendSMS)
	}
	if len(a.code) == length && a.busy == "" {
		a.pill(x, 618, w, 104, tr("Verify"), true, a.signIn)
	} else {
		a.round(x, 618, w, 104, 52, mist)
		a.center(x+w/2, 682, -32, fmt.Sprintf("%s  ·  %d / %d", tr("Verify"), len(a.code), length), secondary)
	}
	a.authFeedback(770)
	if a.field == field {
		a.keys()
	}
}

func (a *App) maskedProgress(entered, length int, field string) {
	const step, gap = 97, 34
	start := (Width - length*step - gap) / 2
	for i := range length {
		cx := start + step*i + step/2
		if i >= length/2 {
			cx += gap
		}
		if i < entered {
			a.round(cx-14, 506, 28, 28, 14, black)
		}
		tone := uint8(faint)
		if i <= entered {
			tone = black
		}
		a.round(cx-35, 558, 70, 5, 2, tone)
	}
	a.hit(100, 465, 872, 122, func() {
		if a.field != field {
			a.edit(field)
		}
	})
}

func (a *App) authDecision() {
	a.icon("logo", 89, 85, 76, black)
	a.text(150, 101, -46, "Discodle")
	title := tr("Stay signed in?")
	explanation := tr("Save this session and cached messages with a local passphrase. Your Discord password and verification code are never saved.")
	primary, secondaryLabel := tr("Save encrypted session"), tr("This session only")
	confirm, cancel := func() { a.remember(true) }, func() { a.remember(false) }
	ref := a.diag
	switch {
	case a.screen == "challenge":
		a.exit("close", 989, 84, 45, a.cancelLogin)
		title = tr("Verification required")
		explanation = tr("Complete verification in Discord, then start a new sign-in.")
		if c := a.challenge; c != nil {
			if c.Title != "" {
				title = tr(c.Title)
			}
			if c.Help != "" {
				explanation = tr(c.Help)
			}
			if c.Ref != "" {
				ref = c.Ref
			}
		}
		primary, secondaryLabel = tr("Start again"), tr("Cancel sign-in")
		confirm, cancel = a.restartLogin, a.cancelLogin
	case a.reauth && a.verifiedID != "" && a.db.AccountID == a.verifiedID:
		title = tr("Renew saved session?")
		explanation = tr("You signed in to the same account. Retry saving the new session without removing your offline messages.")
		primary, secondaryLabel = tr("Retry save"), tr("Keep previous copy")
	case a.reauth:
		title = tr("Replace saved session?")
		explanation = tr("This will erase the previous offline messages on this Kindle. Keep the previous copy to cancel this sign-in instead.")
		primary, secondaryLabel = tr("Replace saved session"), tr("Keep previous copy")
	}
	a.round(447, 241, 178, 178, 89, mist)
	a.icon("lock", 536, 330, 83, black)
	a.center(536, 542, -49, a.fit(title, -49, space), black)
	size := 35
	lines := a.lines(explanation, size, 878)
	for len(lines) > 5 && size > 27 {
		size--
		lines = a.lines(explanation, size, 878)
	}
	for i, line := range lines[:min(5, len(lines))] {
		a.center(536, 637+i*53, size, line, secondary)
	}
	if ref != "" {
		a.center(536, 912, 26, a.fit(ref, 26, space), secondary)
	}
	a.pill(204, 951, 664, 106, primary, true, confirm)
	a.pill(204, 1091, 664, 106, secondaryLabel, false, cancel)
	if feedback := a.feedback(); feedback != "" {
		lines := a.lines(feedback, 30, space)
		for i, line := range lines[:min(2, len(lines))] {
			a.center(536, 1295+i*42, 30, line, secondary)
		}
	}
}
